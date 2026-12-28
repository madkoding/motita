package tui

import (
	"strings"

	"github.com/madkoding/motita/internal/agent"
)

// WHAT THE REVIEWS OF AN ULTRACODE RUN FOUND, in the agents panel: a row per finding with how it
// ended, under a row per review. The panel has room for a line of each; /agents review writes them
// whole in the conversation, where they can be scrolled and copied, and /agents a2 does the same
// with what one agent said.

// findingOutcome is how a finding's state reads, and its colour (0 is muted).
var findingOutcome = map[string]struct {
	words  string
	colour int
}{
	agent.FindingChecking:    {"being checked", 0},
	agent.FindingRefuted:     {"refuted", 0},
	agent.FindingNotPassedOn: {"not passed on", 0},
	agent.FindingSentBack:    {"sent back to be fixed", colAccent},
	agent.FindingFixed:       {"fixed", colSuccess},
	agent.FindingFoundAgain:  {"found again", colWarning},
	agent.FindingNotChecked:  {"not checked again", colWarning},
	agent.FindingOpen:        {"left open", colWarning},
}

// outcomeText is how a finding ended, in words. A state this version does not know, sent by a newer
// gateway, is shown as it came.
func (t *TUI) outcomeText(outcome string) string {
	if o, ok := findingOutcome[outcome]; ok {
		return t.tr(o.words)
	}
	return EscapeControls(outcome)
}

// dotted joins the parts of a row that say something.
func dotted(parts ...string) string { return strings.Join(nonEmpty(parts...), " "+glyphMid+" ") }

// lenses names reviewers by what they look for.
func (t *TUI) lenses(names []string) string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = t.tr(EscapeControls(n))
	}
	return strings.Join(out, ", ")
}

// reviewHead says how a review went. One that a reviewer did not finish never reads as clean.
func (t *TUI) reviewHead(r agent.ReviewInfo) string {
	missing := ""
	if len(r.Missing) > 0 {
		missing = t.trf("did not finish: %s", t.lenses(r.Missing))
	}
	found := ""
	switch n := len(r.Findings); {
	case n == 1:
		found = t.tr("1 finding")
	case n > 1:
		found = t.trf("%d findings", n)
	case !r.Done:
		found = t.tr("the reviewers are reading")
	case missing != "" && len(r.Missing) >= r.Reviewers:
		found, missing = t.tr("NOT reviewed: no reviewer finished"), ""
	case missing != "":
		found = t.tr("nothing found by the ones that finished")
	default:
		found = t.tr("nothing found")
	}
	edited := ""
	if r.Edited {
		edited = t.tr("the change was edited after it")
	}
	return dotted(t.trf("Review %d", r.Round), found, missing, edited)
}

// findingName is a finding in one line: what it is and where.
func findingName(f agent.FindingInfo) string {
	name := EscapeControls(f.Title)
	if f.File != "" {
		name += " (" + EscapeControls(f.File) + ")"
	}
	return name
}

// reviewLines is the reviews in the panel; none when the run has none.
func (t *TUI) reviewLines(width int) []string {
	var lines []string
	found := 0
	for _, a := range t.agents {
		for _, r := range a.Reviews {
			lines = append(lines, t.plainLine(clipLine(t.color(colAccent, 0, t.reviewHead(r)), width)))
			for _, f := range r.Findings {
				found++
				lines = append(lines, t.plainLine(t.findingLine(f, width)))
			}
		}
	}
	if found > 0 {
		lines = append(lines, t.plainLine(t.muted(clipLine("  "+t.tr("/agents review reads them in full"), width))))
	}
	return lines
}

// findingLine is a finding's row. How it ended is never cut: it is what the row is for.
func (t *TUI) findingLine(f agent.FindingInfo, width int) string {
	ended := t.outcomeText(f.Outcome)
	room := width - 3 - visibleLen(ended)
	name := clipLine(dotted(findingName(f), t.lenses(f.FoundBy)), room)
	gap := strings.Repeat(" ", max(room-visibleLen(name), 0))
	if colour := findingOutcome[f.Outcome].colour; colour != 0 {
		ended = t.color(colour, 0, ended)
	} else {
		ended = t.muted(ended)
	}
	return clipLine("  "+name+gap+" "+ended, width)
}

// agentsCommand is /agents: the panel without an argument, and in full in the conversation the
// reviews ("review") or what one agent said (its id).
func (t *TUI) agentsCommand(arg string) {
	arg = strings.ToLower(strings.TrimSpace(arg))
	switch arg {
	case "":
		t.toggleAgents()
		return
	case "review":
		t.addMessage(AuthorSystem, t.reviewText())
		return
	}
	ids := make([]string, len(t.agents))
	for i, a := range t.agents {
		if a.ID == arg {
			t.addMessage(AuthorSystem, t.agentText(a))
			return
		}
		ids[i] = a.ID
	}
	t.addMessage(AuthorSystem, t.trf("No agent is called %s here. They are: %s", arg, strings.Join(ids, ", ")))
}

// agentText is one agent with its whole account.
func (t *TUI) agentText(a agent.AgentInfo) string {
	head := dotted(a.ID, EscapeControls(a.Purpose), t.tr(a.State), elapsedText(a, t.timeNow()),
		humanTokens(a.Tokens.Total())+" tok")
	said := EscapeControls(strings.TrimSpace(a.Summary))
	if said == "" {
		said = t.tr("It has not said what it did yet.")
	}
	return strings.Join(nonEmpty(head, a.Branch), "\n") + "\n\n" + said
}

// reviewText is every review with its findings whole.
func (t *TUI) reviewText() string {
	var parts []string
	for _, a := range t.agents {
		for _, r := range a.Reviews {
			parts = append(parts, t.reviewHead(r))
			for i, f := range r.Findings {
				parts = append(parts, t.findingText(i+1, f))
			}
		}
	}
	if len(parts) == 0 {
		return t.tr("No review yet: with ultracode on, other agents review a change before it is done.")
	}
	return strings.Join(parts, "\n\n")
}

// findingText is a finding with everything the review says of it.
func (t *TUI) findingText(n int, f agent.FindingInfo) string {
	head := findingName(f)
	if f.Severity != "" {
		head += " [" + t.tr(EscapeControls(f.Severity)) + "]"
	}
	lines := []string{t.trf("%d. %s: %s", n, head, t.outcomeText(f.Outcome))}
	if len(f.FoundBy) > 0 {
		lines = append(lines, t.trf("found by: %s", t.lenses(f.FoundBy)))
	}
	if f.Unchecked {
		lines = append(lines, t.tr("no second agent confirmed it"))
	}
	if f.Detail != "" {
		lines = append(lines, EscapeControls(f.Detail))
	}
	if f.Why != "" {
		lines = append(lines, t.trf("why: %s", EscapeControls(f.Why)))
	}
	return strings.Join(lines, "\n")
}
