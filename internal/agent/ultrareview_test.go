package agent

import (
	"context"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/madkoding/motita/internal/config"
)

// reviewsShown are the reviews in the last list of agents a run published.
func reviewsShown(t *testing.T, sink *lineSink) []ReviewInfo {
	t.Helper()
	return sink.lastAgents(t)[0].Reviews
}

// appends is a run that changes the file again in every round.
func appends(round int) string { return step(true, fmt.Sprintf("echo %d >> made.txt", round)) }

// makesOnce is a run that writes the file and then leaves it as it is.
func makesOnce(round int) string {
	if round == 1 {
		return step(true, "echo made > made.txt")
	}
	return step(true)
}

const stands = `{"verdicts":[{"number":1,"stands":true,"why":"cat shows it"}]}`

// A finding is "fixed" only because the next review says so, and it keeps who found it.
func TestAFindingTheNextReviewFindsGoneIsFixed(t *testing.T) {
	s := ultraScript(appends)
	s.findings = func(n int) string {
		if n == 1 {
			return `{"findings":[{"title":"no newline","file":"made.txt:1","severity":"low","detail":"cat shows it",` +
				`"reviewers":["Safety","correctness","somebody else"]}]}`
		}
		return `{"findings":[],"earlier":[{"number":1,"fixed":true,"why":"it ends in one now"},{"number":9,"fixed":true}]}`
	}
	s.verdicts = func(string) string { return stands }
	_, r, sink := fleetRun(t, s, ultraOn(t), nil)
	if !r.Pass {
		t.Fatalf("result: %s", r.Reason)
	}
	want := []ReviewInfo{
		{Round: 1, Done: true, Reviewers: 3, Findings: []FindingInfo{{Title: "no newline", File: "made.txt:1", Severity: "low",
			Detail: "cat shows it", FoundBy: []string{"correctness", "safety"}, Outcome: FindingFixed, Why: "it ends in one now"}}},
		{Round: 2, Done: true, Reviewers: 3},
	}
	if got := reviewsShown(t, sink); !reflect.DeepEqual(got, want) {
		t.Errorf("reviews:\n%+v\nwant\n%+v", got, want)
	}
	if strings.Contains(s.reviews[0], "EARLIER FINDINGS") || !strings.Contains(s.reviews[1], "1. no newline (made.txt:1)") {
		t.Errorf("what the reports are sorted with:\n%q", s.reviews)
	}
	told := 0
	for _, p := range s.executes {
		if isChildPrompt(p) && strings.Contains(p, "An earlier review of this change found") && strings.Contains(p, "1. no newline") {
			told++
		}
	}
	if told != len(ultraLenses) {
		t.Errorf("%d reviewers were told what to check again", told)
	}
}

// What the next review does not call fixed is not: it was found again, or nobody said.
func TestAFindingThatIsNotShownFixedDoesNotReadAsFixed(t *testing.T) {
	for name, tc := range map[string]struct{ second, first string }{
		"still there":        {`{"findings":[],"earlier":[{"number":1,"fixed":false,"why":"same line"}]}`, FindingFoundAgain},
		"said to be both":    {`{"findings":[{"title":"The file has no NEWLINE"}],"earlier":[{"number":1,"fixed":true}]}`, FindingFoundAgain},
		"not mentioned":      {`{"findings":[]}`, FindingNotChecked},
		"reports not sorted": {`not json`, FindingNotChecked},
	} {
		t.Run(name, func(t *testing.T) {
			s := ultraScript(appends)
			s.findings = func(n int) string {
				if n == 1 {
					return oneFinding
				}
				return tc.second
			}
			s.verdicts = func(string) string { return stands }
			_, _, sink := fleetRun(t, s, ultraOn(t), nil)
			if got := reviewsShown(t, sink); len(got) != 2 || got[0].Findings[0].Outcome != tc.first {
				t.Errorf("reviews: %+v", got)
			}
		})
	}
}

// The run that leaves the change as it is leaves the finding open; the one that edits it after the
// last review leaves it unchecked, and the review says so.
func TestAFindingNobodyLookedAtAgain(t *testing.T) {
	s := ultraScript(makesOnce)
	s.findings, s.verdicts = func(int) string { return oneFinding }, func(string) string { return stands }
	_, _, sink := fleetRun(t, s, ultraOn(t), nil)
	got := reviewsShown(t, sink)
	if len(got) != 1 || got[0].Edited || got[0].Findings[0].Outcome != FindingOpen || got[0].Findings[0].Unchecked ||
		got[0].Findings[0].Why != "cat shows it" {
		t.Errorf("left as it is: %+v", got)
	}
	s = ultraScript(appends)
	s.findings = func(int) string { return oneFinding }
	_, _, sink = fleetRun(t, s, ultraOn(t), nil)
	got = reviewsShown(t, sink)
	if len(got) != 2 || got[0].Edited || !got[1].Edited || got[1].Findings[0].Outcome != FindingNotChecked ||
		!got[1].Findings[0].Unchecked {
		t.Errorf("edited after the last review: %+v", got)
	}
}

func TestARefutedFindingKeepsTheReason(t *testing.T) {
	s := ultraScript(makesOnce)
	s.findings = func(int) string { return oneFinding }
	s.verdicts = func(string) string { return `{"verdicts":[{"number":1,"stands":false,"why":"it has one"}]}` }
	_, _, sink := fleetRun(t, s, ultraOn(t), nil)
	got := reviewsShown(t, sink)
	if len(got) != 1 || got[0].Findings[0].Outcome != FindingRefuted || got[0].Findings[0].Why != "it has one" {
		t.Errorf("reviews: %+v", got)
	}
}

// A review one reviewer did not finish is not a clean one, anywhere it is told.
func TestAReviewerThatDidNotFinishIsNamed(t *testing.T) {
	s := &scriptServer{execute: func(_ int, prompt string) string {
		switch {
		case !isChildPrompt(prompt):
			return step(true, "echo made > made.txt")
		case strings.Contains(prompt, "Look ONLY for "+ultraLenses[2].looksFor):
			return step(false)
		default:
			return step(true)
		}
	}}
	_, r, sink := fleetRun(t, s, func(c *config.Config) { ultraOn(t)(c); c.Agent.MaxSteps = 2 }, nil)
	if !r.Pass || !strings.Contains(r.Reason, "ultracode: reviewed by 2 agents; did not finish: safety") {
		t.Errorf("result: pass=%v %s", r.Pass, r.Reason)
	}
	if !sink.has("the review found nothing to fix, but 1 of 3 reviewers did not finish") {
		t.Errorf("progress: %q", sink.lines)
	}
	got := reviewsShown(t, sink)
	if len(got) != 1 || !got[0].Done || !reflect.DeepEqual(got[0].Missing, []string{"safety"}) {
		t.Errorf("reviews: %+v", got)
	}
}

// Secrets a finding quotes are masked where a person reads it, and the text is bounded.
func TestAFindingIsShownWithoutSecrets(t *testing.T) {
	const key = "ghp_abcdefghijklmnopqrstuvwxyz0123"
	f := ultraFinding{Title: "the token\n" + key + " is committed", File: "a.env", Severity: "high",
		Detail: "TOKEN=" + key + "\n" + strings.Repeat("x", 5000)}
	got := f.shown()
	if strings.Contains(fmt.Sprint(got), key) || got.Title != "the token [REDACTED] is committed" ||
		!strings.Contains(got.Detail, "[REDACTED]\nxxx") || len(got.Detail) > shownDetailSize+3 {
		t.Errorf("shown: %+v", got)
	}
}

// Findings over the bound are not handed on, and the list says so instead of losing them.
func TestFindingsOverTheBoundAreShownAsNotPassedOn(t *testing.T) {
	s := &scriptServer{execute: func(int, string) string { return step(true) }}
	a := ultraBench(t, s)
	a.ultra.log = []ReviewInfo{{Round: 1}}
	s.findings = func(int) string {
		return `{"findings":[{"title":"x"}` + strings.Repeat(`,{"title":"x"}`, 3*maxUltraFindings) + `]}`
	}
	open := a.ultraStanding(context.Background(), "make it", []string{"r"})
	got := a.ultra.log[0].Findings
	if len(open) != maxUltraFindings || len(got) != 2*maxUltraFindings ||
		got[maxUltraFindings-1].Outcome != FindingSentBack || got[maxUltraFindings].Outcome != FindingNotPassedOn {
		t.Errorf("%d open, shown: %+v", len(open), got)
	}
}

// A run that ends without another claim of done says what became of what it was handed.
func TestARunThatStopsSettlesItsFindings(t *testing.T) {
	a := ultraBench(t, &scriptServer{execute: func(int, string) string { return step(true) }})
	ctx := context.Background()
	handed := func() {
		a.ultra = &ultraRun{log: []ReviewInfo{{Round: 1, Done: true, Findings: []FindingInfo{{Title: "x", Outcome: FindingSentBack}}}}}
		a.ultra.seen, _ = verdictFingerprint(ctx, a.cfg.Agent.WorkspaceDir)
	}
	state := func() (string, bool) { return a.ultra.log[0].Findings[0].Outcome, a.ultra.log[0].Edited }

	handed()
	a.ultraSettle(ctx, false)
	if o, edited := state(); o != FindingOpen || edited {
		t.Errorf("nothing was edited: %s, %v", o, edited)
	}
	handed()
	if err := os.WriteFile(a.cfg.Agent.WorkspaceDir+"/made.txt", []byte("made\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	a.ultraSettle(ctx, false)
	if o, edited := state(); o != FindingNotChecked || !edited {
		t.Errorf("edited, and no more reviews: %s, %v", o, edited)
	}
	// A run that passed was settled when it claimed to be done: what its final action writes is not
	// an edit nobody reviewed.
	a.ultra.log[0].Edited = false
	if a.ultraSettle(ctx, true); a.ultra.log[0].Edited {
		t.Error("a run that passed was settled again")
	}
	a.ultra = nil
	a.ultraSettle(ctx, false)
}
