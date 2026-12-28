package agent

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/madkoding/motita/internal/config"
	"github.com/madkoding/motita/internal/llm"
)

// oneFinding is a review that found one defect.
const oneFinding = `{"findings":[{"title":"the file has no newline","file":"made.txt:1","severity":"low","detail":"cat shows it"}]}`

// ultraOn turns ultracode on in a repository of its own.
func ultraOn(t *testing.T) func(*config.Config) {
	return func(c *config.Config) {
		inRepo(t)(c)
		c.Agent.Ultracode = true
	}
}

// ultraScript is a script whose main run follows main and whose background agents finish at once,
// saying what they were given to do.
func ultraScript(main func(round int) string) *scriptServer {
	rounds := 0
	return &scriptServer{execute: func(_ int, prompt string) string {
		if isChildPrompt(prompt) {
			return step(true)
		}
		rounds++
		return main(rounds)
	}}
}

// has reports whether a progress line holds text.
func (s *lineSink) has(text string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, l := range s.lines {
		if strings.Contains(l, text) {
			return true
		}
	}
	return false
}

func TestWantsUltracode(t *testing.T) {
	for message, want := range map[string]bool{
		"ultracode: rewrite the parser":              true,
		"fix the login, ULTRACODE":                   true,
		"please use ultracode.":                      true,
		"ultracode":                                  true,
		"what does `ultracode` do?":                  false,
		"```\nultracode\n``` explain this":           false,
		"```\nultracode, left open":                  false,
		"open internal/agent/ultracode.go":           false,
		"rename ultracode_test to x":                 false,
		"set --ultracode and agent.ultracode=true":   false,
		"rename myultracode":                         false,
		"ultracode.go is long; clean it, ultracode.": true,
		"fix the login":                              false,
		FollowPlanTask("go ahead", "1. ultracode"):   false,
	} {
		if got := WantsUltracode(message); got != want {
			t.Errorf("WantsUltracode(%q) = %v", message, got)
		}
	}
}

func TestUltracodeRequest(t *testing.T) {
	for _, tc := range []struct {
		message, request string
		asked            bool
	}{
		{"/ultracode fix the login", "fix the login", true},
		{"/ULTRACODE\nfix\nthe login", "fix\nthe login", true},
		{"/goal /ultracode ship it", "/goal ship it", true},
		{"fix the login with ultracode", "fix the login with ultracode", true},
		{"/ultracode", "/ultracode", false},
		{"fix the login", "fix the login", false},
	} {
		request, asked := UltracodeRequest(tc.message)
		if request != tc.request || asked != tc.asked {
			t.Errorf("UltracodeRequest(%q) = %q, %v", tc.message, request, asked)
		}
	}
	if ctx := context.Background(); UltracodeAsked(ctx) || !UltracodeAsked(WithUltracode(ctx)) {
		t.Error("the mark of a turn is not read back")
	}
}

// With ultracode on the run is told to work with agents, and a change that passed the checks is
// reviewed by three agents of the program before it counts as done.
func TestUltracodeReviewsAChange(t *testing.T) {
	s := ultraScript(func(int) string { return step(true, "echo made > made.txt") })
	_, r, sink := fleetRun(t, s, ultraOn(t), nil)
	if !r.Pass || !strings.Contains(r.Reason, "ultracode: reviewed by 3 agents") {
		t.Fatalf("result: pass=%v %s", r.Pass, r.Reason)
	}
	if !strings.Contains(s.analyses[0], "## ULTRACODE is on") {
		t.Error("the run was not told how to work")
	}
	briefs := 0
	for _, p := range s.executes {
		if isChildPrompt(p) {
			briefs++
			if strings.Contains(p, "## ULTRACODE is on") || !strings.Contains(p, "Review a change another agent made") ||
				!strings.Contains(p, "`git diff --stat ") {
				t.Errorf("a reviewer's brief:\n%s", p)
			}
		}
	}
	if briefs != 3 || len(s.reviews) != 1 || !strings.Contains(s.reviews[0], "### correctness") {
		t.Errorf("%d reviewers, reviews %q", briefs, s.reviews)
	}
	if !sink.has("background agents share the work") || !sink.has("3 reviewers are checking the change (1/2)") ||
		!sink.has("found nothing to fix") {
		t.Errorf("progress: %q", sink.lines)
	}
}

// A finding that a second agent could not refute goes back to the run; its fix is reviewed again.
func TestUltracodeSendsWhatStandsBack(t *testing.T) {
	s := ultraScript(func(round int) string { return step(true, fmt.Sprintf("echo %d >> made.txt", round)) })
	s.findings = func(n int) string {
		if n == 1 {
			return oneFinding
		}
		return `{"findings":[]}`
	}
	s.verdicts = func(string) string { return `{"verdicts":[{"number":1,"stands":true},{"number":7,"stands":false}]}` }
	_, r, sink := fleetRun(t, s, ultraOn(t), nil)
	if !r.Pass || !strings.Contains(r.Reason, "ultracode: reviewed by 7 agents") {
		t.Fatalf("result: pass=%v %s", r.Pass, r.Reason)
	}
	told := false
	for _, p := range s.executes {
		told = told || !isChildPrompt(p) && strings.Contains(p, "the file has no newline (made.txt:1) [low]: cat shows it")
		if strings.Contains(p, "no second agent confirmed") {
			t.Error("a confirmed finding was handed on as unchecked")
		}
	}
	if !told || !sink.has("1 findings stand; sending the run back (1/2)") {
		t.Errorf("told=%v progress: %q", told, sink.lines)
	}
}

// The run has the last word: a finding it leaves as it is does not hold it, and the result names it.
func TestUltracodeNamesWhatTheRunLeftOpen(t *testing.T) {
	s := ultraScript(func(round int) string {
		if round == 1 {
			return step(true, "echo made > made.txt")
		}
		return step(true)
	})
	s.findings = func(int) string { return oneFinding }
	s.verdicts = func(string) string { return `{"verdicts":[{"number":1,"stands":true}]}` }
	_, r, _ := fleetRun(t, s, ultraOn(t), nil)
	if !r.Pass || !strings.Contains(r.Reason, "1 review findings left open, the first: the file has no newline") {
		t.Fatalf("result: pass=%v %s", r.Pass, r.Reason)
	}
	if len(s.reviews) != 1 {
		t.Errorf("%d reviews of the same change", len(s.reviews))
	}
}

// The reviews are bounded: after the last one the run's fixes stand, and the result says that nobody
// looked at them.
func TestUltracodeStopsReviewing(t *testing.T) {
	s := ultraScript(func(round int) string { return step(true, fmt.Sprintf("echo %d >> made.txt", round)) })
	s.findings = func(int) string { return oneFinding }
	_, r, _ := fleetRun(t, s, ultraOn(t), nil)
	if !r.Pass || len(s.reviews) != ultraReviewRounds || !strings.Contains(r.Reason, "but not again after the last fixes") {
		t.Fatalf("%d reviews; result: pass=%v %s", len(s.reviews), r.Pass, r.Reason)
	}
}

// A finding the second agent refuted is dropped.
func TestUltracodeDropsWhatWasRefuted(t *testing.T) {
	s := ultraScript(func(int) string { return step(true, "echo made > made.txt") })
	s.findings = func(int) string { return oneFinding }
	s.verdicts = func(p string) string {
		if !strings.Contains(p, "1. the file has no newline") {
			t.Errorf("the findings are not in the prompt:\n%s", p)
		}
		return `{"verdicts":[{"number":1,"stands":false,"why":"it has one"}]}`
	}
	_, r, _ := fleetRun(t, s, ultraOn(t), nil)
	if !r.Pass || !strings.Contains(r.Reason, "ultracode: reviewed by 4 agents") {
		t.Fatalf("result: pass=%v %s", r.Pass, r.Reason)
	}
}

// Subtasks are pieces of one change: the review is of the whole, once they ran.
func TestUltracodeReviewsTheSubtasksTogether(t *testing.T) {
	s := ultraScript(func(int) string { return step(true, "echo piece >> made.txt") })
	s.plan = func(p string) string {
		if isChildPrompt(p) || strings.Contains(p, "PART OF A LARGER TASK") {
			return `{"plan":[{"step":1,"action":"do it"}],"subtasks":[]}`
		}
		return `{"plan":[{"step":1,"action":"do it"}],"subtasks":["the first half","the second half"]}`
	}
	_, r, _ := fleetRun(t, s, ultraOn(t), nil)
	if !r.Pass || len(s.reviews) != 1 || strings.Count(r.Reason, "ultracode: reviewed by") != 1 {
		t.Fatalf("%d reviews; result: pass=%v %s", len(s.reviews), r.Pass, r.Reason)
	}
}

// Where agents cannot start the task runs as usual, and says so; nothing is reviewed when nothing
// changed.
func TestUltracodeWithoutAgentsOrChanges(t *testing.T) {
	s := ultraScript(func(int) string { return step(true, "echo made > made.txt") })
	_, r, sink := fleetRun(t, s, func(c *config.Config) { ultraOn(t)(c); c.Agent.MaxParallel = 0 }, nil)
	if !r.Pass || strings.Contains(r.Reason, "ultracode") || len(s.reviews) != 0 || !sink.has("agent.max_parallel is 0") {
		t.Fatalf("result: %s; progress %q", r.Reason, sink.lines)
	}
	s = ultraScript(func(int) string { return step(true, "cat README.md") })
	_, r, _ = fleetRun(t, s, ultraOn(t), nil)
	if len(s.reviews) != 0 || strings.Contains(r.Reason, "ultracode") {
		t.Fatalf("a change that was not made was reviewed: %s", r.Reason)
	}
}

// A tree that cannot be recorded costs the reviewers the diff, never the review.
func TestUltracodeWithoutASnapshot(t *testing.T) {
	old := baselineSnapshot
	t.Cleanup(func() { baselineSnapshot = old })
	baselineSnapshot = func(context.Context, string, string) (string, string, error) {
		return "", "", errors.New("a locked index")
	}
	s := ultraScript(func(int) string { return step(true, "echo made > made.txt") })
	_, r, _ := fleetRun(t, s, ultraOn(t), nil)
	if !r.Pass || !strings.Contains(r.Reason, "ultracode: reviewed by 3 agents") {
		t.Fatalf("result: pass=%v %s", r.Pass, r.Reason)
	}
}

// Direct mode is reviewed the same way, by agents that run one at a time when that is the limit.
func TestUltracodeInDirectMode(t *testing.T) {
	write := func(id, content string) []llm.StreamChunk {
		return []llm.StreamChunk{call(id, "write_file",
			map[string]string{"path": "ok.txt", "content": content, "description": "Writing"})}
	}
	model := &scriptServer{findings: func(int) string { return oneFinding },
		execute: func(int, string) string { return step(true) }}
	srv := httptest.NewServer(model.handler(t))
	t.Cleanup(srv.Close)
	e := mount(t, srv, config.Anchor{Kind: "command", Command: "sh", Args: []string{"-c", "test -f ok.txt"},
		Timeout: 10 * time.Second}, func(c *config.Config) {
		c.Agent.Direct, c.Agent.Ultracode, c.Agent.MaxParallel = true, true, 1
	})
	s := &scriptedTools{turns: [][]llm.StreamChunk{write("c1", "yes\n"), {text("Created it.")},
		{text("It is fine as it is.")}}}
	e.agent.toolEngine = s
	r := runDirect(e, "create ok.txt")
	if !r.Pass || r.Summary != "It is fine as it is." || !strings.Contains(r.Reason, "review findings left open") {
		t.Fatalf("result: %+v", r)
	}
	last := s.sent[2][len(s.sent[2])-1]
	if last.Role != "user" || !strings.Contains(last.Content, "no second agent confirmed this one") {
		t.Errorf("the run was told: %+v", last)
	}
	if !strings.Contains(s.sent[0][0].Content, "## ULTRACODE is on") {
		t.Error("the system prompt does not say how to work")
	}
}

// ultraBench is an agent with ultracode on over a script, for the parts of a review one by one.
func ultraBench(t *testing.T, s *scriptServer) *Agent {
	t.Helper()
	e, _, _ := fleetRun(t, s, func(c *config.Config) { inRepo(t)(c); c.Agent.OnFailure = config.OnFailure{} }, nil)
	e.agent.ultra = &ultraRun{}
	e.agent.startFleet(taskOf("make it"))
	t.Cleanup(func() { e.agent.endFleet(TaskResult{}) })
	return e.agent
}

// A broken step of the review never hides a defect, and never fails the run.
func TestUltracodeSurvivesABrokenReview(t *testing.T) {
	broken := false
	s := &scriptServer{execute: func(int, string) string {
		if broken {
			return step(false)
		}
		return step(true)
	}}
	a := ultraBench(t, s)
	ctx, from := context.Background(), &startPoint{}

	s.findings = func(int) string { return "not json" }
	open := a.ultraStanding(ctx, "make it", []string{"### safety\nit deletes the disk"})
	if len(open) != 1 || !open[0].unchecked || !strings.Contains(open[0].Detail, "it deletes the disk") {
		t.Errorf("unsorted reports: %+v", open)
	}
	s.findings = func(int) string { return oneFinding }
	s.verdicts = func(string) string { return "not json" }
	if open = a.ultraStanding(ctx, "make it", []string{"r"}); len(open) != 1 || !open[0].unchecked {
		t.Errorf("unread verdicts: %+v", open)
	}
	gone, cancel := context.WithCancel(ctx)
	cancel()
	if open = a.ultraStanding(gone, "make it", []string{"r"}); len(open) != 1 || !open[0].unchecked {
		t.Errorf("a call that failed: %+v", open)
	}
	// Only so many are handed on, and one with no title is not one.
	s.findings = func(int) string {
		return `{"findings":[{"title":" "}` + strings.Repeat(`,{"title":"x"}`, 2*maxUltraFindings) + `]}`
	}
	if open = a.ultraStanding(ctx, "make it", []string{"r"}); len(open) != maxUltraFindings {
		t.Errorf("%d findings", len(open))
	}

	// No agent finishes: the findings stand, and a change is not said to be reviewed.
	a.ultra.agents, broken = 0, true
	if open = a.ultraRefute(ctx, "make it", []ultraFinding{{Title: "x"}}); len(open) != 1 || !open[0].unchecked {
		t.Errorf("with no agent to refute it: %+v", open)
	}
	if err := os.WriteFile(a.cfg.Agent.WorkspaceDir+"/made.txt", []byte("made\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if note := a.ultraReview(ctx, "make it", "made it", from); note != "" || !a.ultra.missed {
		t.Errorf("note %q, state %+v", note, a.ultra)
	}
	if v := a.ultraVerdict(); !strings.Contains(v, "NOT reviewed") {
		t.Errorf("verdict %q", v)
	}
}

// An agent that cannot start, or takes longer than a wait may, is left out.
func TestUltracodeLeavesOutTheAgentsThatFail(t *testing.T) {
	a := ultraBench(t, &scriptServer{execute: func(int, string) string { return step(true) }})
	a.cfg.Sandbox.CheckTimeout = 10 * time.Millisecond
	slow := func() *subagent {
		c := &subagent{done: make(chan struct{})}
		c.cancel = func() { close(c.done) }
		return c
	}
	ended := &subagent{done: make(chan struct{}), result: TaskResult{Pass: true}}
	close(ended.done)
	agents := []*subagent{nil, ended, slow(), slow()}
	a.ultraWait(context.Background(), agents)
	if agents[1] != ended || agents[2] != nil || agents[3] != nil {
		t.Errorf("after the wait: %v", agents)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	a.cfg.Sandbox.CheckTimeout = time.Hour
	agents = []*subagent{slow()}
	a.ultraWait(cancelled, agents)
	if agents[0] != nil {
		t.Error("a cancelled run kept waiting")
	}

	old := subagentDetached
	t.Cleanup(func() { subagentDetached = old })
	subagentDetached = func(context.Context, string, string, string) error { return errors.New("no room") }
	if out := a.ultraAgents(context.Background(), []ultraPiece{{"review", "look"}}); out[0] != nil {
		t.Errorf("started: %+v", out[0])
	}
}

func TestUltraReportCarriesWhatIsListedApart(t *testing.T) {
	got := ultraReport(TaskResult{Summary: "looked", Report: &Report{
		Risks: []string{"it can lose data"}, Suggestions: []ReportSuggestion{{Title: "close it", Detail: "the file"}}}})
	if got != "looked\n- it can lose data\n- close it: the file\n" {
		t.Errorf("report %q", got)
	}
	if (&Agent{}).ultraVerdict() != "" || (&Agent{ultra: &ultraRun{}}).ultraVerdict() != "" {
		t.Error("a run with no review says nothing of one")
	}
}
