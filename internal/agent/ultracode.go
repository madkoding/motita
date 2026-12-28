package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/madkoding/motita/internal/config"
	"github.com/madkoding/motita/internal/llm"
)

// ULTRACODE (agent.ultracode, /ultracode, or the word in a request) trades tokens and time for a
// result more eyes have been on. It is a way of working, not a level of thinking: with it on, a
// task differs in two places.
//
//   - The run is told to plan the work as a workflow of background agents - some to understand,
//     some to change, some to verify - instead of doing it all in one conversation. How much a
//     request deserves is still the model's call: a question or a one-line edit is done directly.
//   - A change is not done when the project's checks pass. The PROGRAM then starts independent
//     reviewers, each looking for one kind of problem, and another agent that tries to refute what
//     they found. Only what stands goes back to the run, which fixes it or shows why it is wrong.
//
// It widens nothing the agent may do. The agents are the ones spawn_agent starts: the same policy,
// approvals and sandbox, at most agent.max_parallel at a time, and none at all where that is 0. It
// is for the main agent alone: a background agent is one piece of the work and spreads nothing.

// ultraReviewRounds bounds how many times one run's change is reviewed.
const ultraReviewRounds = 2

// maxUltraFindings bounds the findings one review hands on: past a few the run is reading a
// backlog, and the reviewers list the most serious first.
const maxUltraFindings = 8

// ultraReportSize is how much of each agent's report is read back.
const ultraReportSize = 6000

// ultraLens is one thing a reviewer looks for. Reviewers with one job each find what a single
// reader of everything passes over.
type ultraLens struct{ name, looksFor string }

var ultraLenses = []ultraLens{
	{"correctness", "bugs: wrong results, edge cases, errors that are ignored, races, and anything that worked before " +
		"and this change breaks. Follow the callers of what changed, not only the changed lines"},
	{"completeness", "what the request asked for and the change does not do: go through the request part by part, look for " +
		"placeholders and half-done pieces, and for behaviour no test covers"},
	{"safety", "what could hurt the person: security holes, secrets, data that can be lost or corrupted, commands or " +
		"input that are trusted without a check; and changes nobody asked for"},
}

// ultraNote is what the run is told, beside the project's own notes.
const ultraNote = "\n\n## ULTRACODE is on\n" +
	"The person chose a thorough result over speed and tokens. For every substantial request, plan the work as a " +
	"workflow of background agents (spawn_agent, wait_agents) instead of doing it all yourself, and choose its size:\n" +
	"- UNDERSTAND: several research agents side by side, one per area or angle (the code involved, its callers, its " +
	"tests, how the project does the same thing elsewhere). Weigh what they bring before you decide.\n" +
	"- CHANGE: split the work into pieces that touch different files and give each to a code agent, then merge their " +
	"branches. Do yourself what depends on another piece.\n" +
	"- VERIFY: have a review agent that did not write a piece check it, and a second one try to refute any serious " +
	"finding before you act on it. When the request is an investigation or an audit, check the findings this way too " +
	"before you report them, and leave out what does not survive.\n" +
	"At most %d agents run at once: start the next when one ends. A greeting, a question or a small edit needs none of " +
	"this: just do it. When a change is ready, the program starts reviewers of its own and hands you what they confirm.\n"

// ultraRun is what a run with ultracode on keeps.
type ultraRun struct {
	// start is the tree the task began with, which is what a reviewer compares with; nil outside a
	// repository.
	start *runBaseline
	// rounds counts the reviews of the change, and agents the background agents they used.
	rounds, agents int
	// open is what the last review confirmed and handed back, and tree the state it was found in.
	open []ultraFinding
	tree string
	// log is every review as a person sees it (ultrareview.go), and seen the tree the last one read.
	log  []ReviewInfo
	seen string
	// late says the change was edited after its last review, and missed that a review had no
	// reviewer who finished.
	late, missed bool
}

// ultraFinding is one problem a reviewer reported.
type ultraFinding struct {
	Title    string `json:"title"`
	File     string `json:"file"`
	Severity string `json:"severity"`
	Detail   string `json:"detail"`
	// Reviewers are the reviewers whose reports describe it, by their lens.
	Reviewers []string `json:"reviewers"`
	// unchecked says no second agent confirmed it, fell that one refuted it, and why what it said.
	unchecked, fell bool
	why             string
	// at is its place among the findings of its review in the log.
	at int
}

// line is the finding as an agent is given it.
func (f ultraFinding) line() string {
	var b strings.Builder
	b.WriteString(truncate(collapse(f.Title), 200))
	if where := collapse(f.File); where != "" {
		b.WriteString(" (" + truncate(where, 200) + ")")
	}
	if sev := collapse(f.Severity); sev != "" {
		b.WriteString(" [" + truncate(sev, 20) + "]")
	}
	if d := strings.TrimSpace(f.Detail); d != "" {
		b.WriteString(": " + truncate(d, 1200))
	}
	return b.String()
}

// ultraFindings are a review's findings, and ultraVerdicts what the agent that tried to refute them
// says of each, as the model returns them.
type (
	ultraFindings struct {
		Findings []ultraFinding `json:"findings"`
		// Earlier is what the reports say of the findings of the review before this one.
		Earlier []struct {
			Number int    `json:"number"`
			Fixed  bool   `json:"fixed"`
			Why    string `json:"why"`
		} `json:"earlier"`
	}
	ultraVerdicts struct {
		Verdicts []struct {
			Number int    `json:"number"`
			Stands bool   `json:"stands"`
			Why    string `json:"why"`
		} `json:"verdicts"`
	}
)

var (
	ultraFindingsSchema = json.RawMessage(`{"type":"object","properties":{"findings":{"type":"array","items":` +
		`{"type":"object","properties":{"title":{"type":"string"},"file":{"type":"string"},"severity":` +
		`{"type":"string"},"detail":{"type":"string"},"reviewers":{"type":"array","items":{"type":"string"}}},` +
		`"required":["title","detail"]}},"earlier":{"type":"array","items":{"type":"object","properties":` +
		`{"number":{"type":"integer"},"fixed":{"type":"boolean"},"why":{"type":"string"}},` +
		`"required":["number","fixed"]}}},"required":["findings"]}`)
	ultraVerdictsSchema = json.RawMessage(`{"type":"object","properties":{"verdicts":{"type":"array","items":` +
		`{"type":"object","properties":{"number":{"type":"integer"},"stands":{"type":"boolean"},"why":` +
		`{"type":"string"}},"required":["number","stands"]}}},"required":["verdicts"]}`)
)

// ultraFindingsPrompt sorts the reviewers' reports into findings, and ultraVerdictsPrompt reads the
// report of the agent that tried to refute them.
var (
	ultraFindingsPrompt = config.Template{User: "## REVIEW FINDINGS\n\n" +
		"Independent reviewers read the same change. List the defects their reports describe, most serious first, at " +
		"most " + fmt.Sprint(maxUltraFindings) + ". Merge the ones that are the same problem. Leave out praise, " +
		"summaries, matters of taste, and anything a report itself says is fine or could not be shown. Add nothing of " +
		"your own.\n\nReturn a JSON object with this exact shape, with an empty list when nothing is wrong:\n" +
		`{"findings": [{"title": "the defect in one line", "file": "path:line, when named", "severity": ` +
		`"high, medium or low", "detail": "how it fails and what shows it", "reviewers": ["the headings of the ` +
		`reports that describe it"]}]}` +
		"{{earlier}}\n\n## THE REPORTS\n{{reports}}\n"}
	ultraVerdictsPrompt = config.Template{User: "## REVIEW VERDICTS\n\n" +
		"An agent tried to refute the numbered findings below. For each number, say whether its report leaves the " +
		"finding standing. A finding falls only when the report shows why it is wrong; one the report does not " +
		"mention stands.\n\nReturn a JSON object with this exact shape:\n" +
		`{"verdicts": [{"number": 1, "stands": true, "why": "in one line"}]}` +
		"\n\n## THE FINDINGS\n{{findings}}\n\n## THE REPORT\n{{report}}\n"}
)

// ultraKey marks a context whose turn the person asked to run with ultracode.
type ultraKey struct{}

// WithUltracode marks ctx as a turn the person asked to run with ultracode, by writing the word.
func WithUltracode(ctx context.Context) context.Context {
	return context.WithValue(ctx, ultraKey{}, true)
}

// UltracodeAsked reports whether ctx was marked by WithUltracode.
func UltracodeAsked(ctx context.Context) bool {
	on, _ := ctx.Value(ultraKey{}).(bool)
	return on
}

// ultraWord is what a person writes in a request to run that one task with ultracode.
const ultraWord = "ultracode"

// UltracodeCommand opens a request to run with ultracode: "/ultracode <what you want>".
const UltracodeCommand = "/" + ultraWord

// UltracodeRequest reads a message a PERSON typed: the request it makes, without the command that
// opened it, and whether it asks for ultracode, by that command or by the word (see WantsUltracode).
// The command may follow one that names the mode: "/task /ultracode fix it" is "/task fix it".
func UltracodeRequest(message string) (request string, asked bool) {
	if m := ultraOpening.FindStringSubmatch(message); m != nil {
		return m[1] + m[2], true
	}
	return message, WantsUltracode(message)
}

// ultraOpening is a request opened with UltracodeCommand: the mode's command before it, if any, and
// what is asked for.
var ultraOpening = regexp.MustCompile(`(?is)^\s*(/[a-z]+\s+)?` + UltracodeCommand + `\s+(\S.*)$`)

// quotedCode is text in backticks: the word in it is being talked about, not used.
var quotedCode = regexp.MustCompile("(?s)```.*?(?:```|$)|`[^`\n]*`")

// WantsUltracode reports whether a message asks for ultracode by the word. It is for what a PERSON
// typed, and only the front end that took the message knows that: a scheduled task, a pull request's
// comment or another agent's brief is never put to it. The word in backticks, or inside a path, a
// command or a longer name, does not count; neither do the turns motita writes for the person
// (accepted suggestions, an approved plan), whose words are the model's.
func WantsUltracode(message string) bool {
	if _, following := FollowedPlan(message); following || IsApplyingTurn(message) {
		return false
	}
	text := strings.ToLower(quotedCode.ReplaceAllString(message, " "))
	for {
		before, after, found := strings.Cut(text, ultraWord)
		if !found {
			return false
		}
		if standsAlone(before, after) {
			return true
		}
		text = after
	}
}

// standsAlone reports whether the word between before and after is a word of its own.
func standsAlone(before, after string) bool {
	last, _ := utf8.DecodeLastRuneInString(before)
	if namePart(last) || strings.ContainsRune("/\\.-@#", last) {
		return false
	}
	next, size := utf8.DecodeRuneInString(after)
	if namePart(next) || strings.ContainsRune("/\\-(=", next) {
		return false
	}
	// A full stop ends a sentence; a dot followed by a letter is a file name.
	ext, _ := utf8.DecodeRuneInString(after[size:])
	return next != '.' || !namePart(ext)
}

// namePart reports whether a rune can be part of a name.
func namePart(r rune) bool {
	return r != utf8.RuneError && (r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r))
}

// startUltracode begins a task's ultracode, when it is on and the run may start agents.
func (a *Agent) startUltracode(ctx context.Context) {
	a.ultra = nil
	if !a.cfg.Agent.Ultracode || a.isChild {
		return
	}
	if a.cfg.Agent.MaxParallel <= 0 {
		a.report("ultracode needs background agents, and agent.max_parallel is 0: the task runs as usual")
		return
	}
	start, err := a.recordTree(ctx)
	if err != nil {
		a.log.Warn("ultracode: the tree could not be recorded; the reviewers are not told what changed", "error", err)
	}
	a.ultra = &ultraRun{start: start}
	a.report("ultracode: background agents share the work and review it, which uses more tokens")
}

// endUltracode lets go of what the task's ultracode held.
func (a *Agent) endUltracode(ctx context.Context) {
	if a.ultra != nil {
		a.ultra.start.close(context.WithoutCancel(ctx))
	}
}

// ultraInstructions is what the prompts say of ultracode, "" with it off.
func (a *Agent) ultraInstructions() string {
	if a.ultra == nil {
		return ""
	}
	return fmt.Sprintf(ultraNote, a.cfg.Agent.MaxParallel)
}

// ultraReview has the change of a claim that passed the project's checks reviewed by agents that did
// not write it. It returns what the run has to look at, or "" when the claim may stand: ultracode is
// off, nothing changed, nothing was found, or the reviews are spent. claim is the run's own account
// of its work.
func (a *Agent) ultraReview(ctx context.Context, request, claim string, from *startPoint) string {
	u := a.ultra
	if u == nil || ctx.Err() != nil || a.unchanged(ctx, from) {
		return ""
	}
	tree, _ := verdictFingerprint(ctx, a.cfg.Agent.WorkspaceDir)
	if u.rounds > 0 && tree != "" && tree == u.tree {
		// It was handed the findings and changed nothing: it has said why, and the result names them.
		a.ultraClose(FindingOpen, false)
		return ""
	}
	if u.rounds >= ultraReviewRounds {
		u.late, u.open = true, nil
		a.ultraClose(FindingNotChecked, true)
		return ""
	}
	u.rounds++
	u.seen, u.log = tree, append(u.log, ReviewInfo{Round: u.rounds, Reviewers: len(ultraLenses)})
	reports := a.ultraReviewers(ctx, request, claim)
	if len(reports) == 0 {
		u.missed, u.open = true, nil
		a.ultraReviewed()
		return ""
	}
	u.open, u.tree = a.ultraStanding(ctx, request, reports), tree
	a.ultraReviewed()
	if missing := len(u.log[len(u.log)-1].Missing); len(u.open) == 0 && missing > 0 {
		a.report("ultracode: the review found nothing to fix, but %d of %d reviewers did not finish", missing, len(ultraLenses))
		return ""
	}
	if len(u.open) == 0 {
		a.report("ultracode: the review found nothing to fix")
		return ""
	}
	a.report("ultracode: %d findings stand; sending the run back (%d/%d)", len(u.open), u.rounds, ultraReviewRounds)
	a.log.Info("ultracode: findings sent back", "count", len(u.open), "round", u.rounds)
	return ultraChallenge(u.open)
}

// ultraReviewers runs one reviewer per lens and returns the reports of those that finished.
func (a *Agent) ultraReviewers(ctx context.Context, request, claim string) []string {
	a.report("ultracode: %d reviewers are checking the change (%d/%d)", len(ultraLenses), a.ultra.rounds, ultraReviewRounds)
	pieces := make([]ultraPiece, 0, len(ultraLenses))
	for _, lens := range ultraLenses {
		pieces = append(pieces, ultraPiece{
			purpose: "review the change for " + lens.name,
			brief: "Review a change another agent made. Look ONLY for " + lens.looksFor + ".\n\n" +
				a.ultraChange(request, claim) + ultraEarlierBrief(a.ultra.open) +
				"\nReport each defect with its file and line, how it fails, and the code or output that shows it. A " +
				"defect you cannot show is not one: leave it out. When there is none, say that you found none.",
		})
	}
	var reports, missing []string
	for i, c := range a.ultraAgents(ctx, pieces) {
		if c == nil {
			missing = append(missing, ultraLenses[i].name)
			continue
		}
		reports = append(reports, "### "+ultraLenses[i].name+"\n"+ultraReport(c.result))
	}
	a.ultraLog(func(r *ReviewInfo) { r.Missing = missing })
	return reports
}

// ultraChange is the change as a reviewer is told about it.
func (a *Agent) ultraChange(request, claim string) string {
	var b strings.Builder
	b.WriteString("What the person asked for:\n" + truncate(strings.TrimSpace(request), 6000) + "\n")
	if c := strings.TrimSpace(claim); c != "" {
		b.WriteString("\nWhat the other agent says it did (its word, not a proof):\n" + truncate(c, 3000) + "\n")
	}
	if start := a.ultra.start; start != nil {
		fmt.Fprintf(&b, "\nThe change, in your copy of the tree: `git diff --stat %[1]s` lists its files and `git diff "+
			"%[1]s` shows it.\n", start.snap)
	}
	return b.String()
}

// ultraReport is what an agent found: its summary, and what its report lists apart from it.
func ultraReport(r TaskResult) string {
	var b strings.Builder
	b.WriteString(strings.TrimSpace(r.Summary) + "\n")
	if r.Report != nil {
		for _, risk := range r.Report.Risks {
			b.WriteString("- " + risk + "\n")
		}
		for _, s := range r.Report.Suggestions {
			b.WriteString("- " + s.Title + ": " + s.Detail + "\n")
		}
	}
	return truncate(b.String(), ultraReportSize)
}

// ultraPiece is what one agent of a review is given.
type ultraPiece struct{ purpose, brief string }

// ultraAgents runs review agents on pieces, at most agent.max_parallel at a time, and returns each
// piece's agent, nil for one that could not start or did not finish.
func (a *Agent) ultraAgents(ctx context.Context, pieces []ultraPiece) []*subagent {
	out := make([]*subagent, len(pieces))
	for first := 0; first < len(pieces); first += a.cfg.Agent.MaxParallel {
		last := min(first+a.cfg.Agent.MaxParallel, len(pieces))
		for i := first; i < last; i++ {
			// The strong tier: a review is not the place to save. Without tiers it changes nothing.
			tier, _ := a.tierFor(ctx, Command{Tier: TierStrong}, config.TaskReview, "", "")
			c, _, err := a.launch(ctx, pieces[i].purpose, pieces[i].brief, config.TaskReview, tier)
			if err != nil {
				a.log.Warn("ultracode: a reviewer could not be started", "purpose", pieces[i].purpose, "error", err)
				continue
			}
			out[i] = c
		}
		a.ultraWait(ctx, out[first:last])
		for _, c := range out[first:last] {
			if c != nil {
				a.ultra.agents++
			}
		}
	}
	return out
}

// ultraWait waits for the agents, as long as wait_agents would, and stops the ones that take longer.
// An agent that did not finish its piece is replaced by nil. Their reports are the review's: the run
// is not shown them as reports of agents it started.
func (a *Agent) ultraWait(ctx context.Context, agents []*subagent) {
	deadline := time.NewTimer(a.agentWait())
	defer deadline.Stop()
	expired := false
	for i, c := range agents {
		if c == nil {
			continue
		}
		if !expired {
			select {
			case <-c.done:
			case <-ctx.Done():
				expired = true
			case <-deadline.C:
				expired = true
			}
		}
		if expired {
			c.cancel()
			<-c.done
		}
		a.subs.mu.Lock()
		c.delivered = true
		passed := c.result.Pass
		a.subs.mu.Unlock()
		if !passed {
			agents[i] = nil
		}
	}
}

// ultraStanding sorts the reports into findings and keeps the ones a second agent could not refute.
// Where a reply cannot be read, what was reported goes on unchecked: a broken step must not hide a
// defect.
func (a *Agent) ultraStanding(ctx context.Context, request string, reports []string) []ultraFinding {
	var found ultraFindings
	text := strings.Join(reports, "\n")
	vars := map[string]string{"reports": text, "earlier": ultraEarlierAsk(a.ultra.open)}
	if err := a.ultraAsk(ctx, ultraFindingsPrompt, vars, ultraFindingsSchema, &found); err != nil {
		a.log.Warn("ultracode: the reviews could not be sorted; handing them on as written", "error", err)
		out := []ultraFinding{{Title: "the reviewers' reports, as written", Detail: text, unchecked: true}}
		a.ultraShow(out, nil)
		return out
	}
	var out, over []ultraFinding
	for _, f := range found.Findings {
		switch {
		case strings.TrimSpace(f.Title) == "":
		case len(out) < maxUltraFindings:
			f.at = len(out)
			out = append(out, f)
		case len(over) < maxUltraFindings:
			over = append(over, f)
		}
	}
	a.ultraEarlier(found)
	if len(out) == 0 {
		return nil
	}
	a.ultraShow(out, over)
	standing := a.ultraRefute(ctx, request, out)
	a.ultraRule(out)
	return standing
}

// ultraRefute has one more agent try to prove the findings wrong, and returns the ones that stand.
func (a *Agent) ultraRefute(ctx context.Context, request string, found []ultraFinding) []ultraFinding {
	a.report("ultracode: another agent is trying to refute %d findings", len(found))
	for i := range found {
		found[i].unchecked = true
	}
	list := ultraList(found)
	c := a.ultraAgents(ctx, []ultraPiece{{
		purpose: "try to refute the review's findings",
		brief: "Reviewers reported the findings below about a change another agent made. Try to prove each one WRONG: " +
			"read the code it names and what calls it, and run what shows it. Say, for every number, whether it stands " +
			"or falls and what shows it. A finding that is only possible in theory, that was there before the change, " +
			"or that the request asked for, falls.\n\n## Findings\n" + list + "\n" +
			a.ultraChange(request, ""),
	}})[0]
	if c == nil {
		return found
	}
	var said ultraVerdicts
	vars := map[string]string{"findings": list, "report": ultraReport(c.result)}
	if err := a.ultraAsk(ctx, ultraVerdictsPrompt, vars, ultraVerdictsSchema, &said); err != nil {
		a.log.Warn("ultracode: the verdicts could not be read; every finding stands", "error", err)
		return found
	}
	for _, v := range said.Verdicts {
		if v.Number < 1 || v.Number > len(found) {
			continue
		}
		f := &found[v.Number-1]
		f.unchecked, f.why = false, v.Why
		if !v.Stands {
			f.fell = true
			a.log.Info("ultracode: a finding was refuted", "finding", truncate(f.Title, 160),
				"why", truncate(v.Why, 160))
		}
	}
	var standing []ultraFinding
	for _, f := range found {
		if !f.fell {
			standing = append(standing, f)
		}
	}
	return standing
}

// ultraAsk makes one short call that answers with JSON, and reads it into out.
func (a *Agent) ultraAsk(
	ctx context.Context, p config.Template, vars map[string]string, schema json.RawMessage, out any,
) error {
	text, err := a.ask(llm.WithJSONSchema(ctx, schema), p, vars, "audit")
	if err != nil {
		return err
	}
	return llm.DecodeJSON(text, out)
}

// ultraChallenge is what a run is told of the findings that stand.
func ultraChallenge(open []ultraFinding) string {
	var b strings.Builder
	b.WriteString("The project's checks pass, but agents that did not write this change reviewed it and found:\n")
	for i, f := range open {
		note := ""
		if f.unchecked {
			note = " (no second agent confirmed this one: check it first)"
		}
		fmt.Fprintf(&b, "%d. %s%s\n", i+1, f.line(), note)
	}
	b.WriteString("Look at each one yourself. Fix what is real, with a test that would have caught it, and run the " +
		"checks again. What is wrong or outside the request, leave as it is and say why in your answer: the change is " +
		"reviewed again only if you change it.")
	return b.String()
}

// ultraVerdict is what the result says of the review, to go after the reason the run passed.
func (a *Agent) ultraVerdict() string {
	u := a.ultra
	if u == nil || u.rounds == 0 {
		return ""
	}
	if u.missed {
		return "; ultracode: NOT reviewed, no reviewer finished"
	}
	said := fmt.Sprintf("; ultracode: reviewed by %d agents", u.agents)
	switch {
	case len(u.open) > 0:
		said = fmt.Sprintf("; ultracode: %d review findings left open, the first: %s", len(u.open),
			truncate(collapse(u.open[0].Title), 120))
	case u.late:
		said += ", but not again after the last fixes"
	}
	// A review one of them did not finish is not a whole one.
	if missing := u.log[len(u.log)-1].Missing; len(missing) > 0 {
		said += "; did not finish: " + strings.Join(missing, ", ")
	}
	return said
}
