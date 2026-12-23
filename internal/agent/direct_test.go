package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/madkoding/motita/internal/anchor"
	"github.com/madkoding/motita/internal/config"
	"github.com/madkoding/motita/internal/llm"
	"github.com/madkoding/motita/internal/task"
)

// scriptedTools answers each turn with the next reply of its script and keeps what it was sent.
type scriptedTools struct {
	mu      sync.Mutex
	turns   [][]llm.StreamChunk
	sent    [][]llm.Message
	tools   []llm.Tool
	onAsked func(int)
}

func (s *scriptedTools) CompleteToolsStream(
	_ context.Context, msgs []llm.Message, tools []llm.Tool,
) <-chan llm.StreamChunk {
	s.mu.Lock()
	n := len(s.sent)
	s.sent = append(s.sent, append([]llm.Message(nil), msgs...))
	s.tools = tools
	var turn []llm.StreamChunk
	if n < len(s.turns) {
		turn = s.turns[n]
	} else {
		turn = []llm.StreamChunk{{Event: llm.StreamText, Text: "done"}}
	}
	s.mu.Unlock()
	if s.onAsked != nil {
		s.onAsked(n)
	}
	ch := make(chan llm.StreamChunk, len(turn)+2)
	ch <- llm.StreamChunk{Event: llm.StreamThinking, Text: "hmm"}
	for _, c := range turn {
		ch <- c
	}
	if n := len(turn); n == 0 || turn[n-1].Event != llm.StreamDone {
		ch <- llm.StreamChunk{Event: llm.StreamDone}
	}
	close(ch)
	return ch
}

// call is a tool-call chunk.
func call(id, name string, args map[string]string) llm.StreamChunk {
	b, _ := json.Marshal(args)
	return llm.StreamChunk{Event: llm.StreamToolCall,
		Call: &llm.ToolCall{ID: id, Type: "function", Function: llm.FunctionCall{Name: name, Arguments: b}}}
}

func text(s string) llm.StreamChunk { return llm.StreamChunk{Event: llm.StreamText, Text: s} }

// directAgent is an agent in direct mode whose engine follows the script, over a gate that passes
// when ok.txt exists.
func directAgent(t *testing.T, turns ...[]llm.StreamChunk) (*fixture, *scriptedTools) {
	t.Helper()
	srv := httptest.NewServer(nil)
	t.Cleanup(srv.Close)
	e := mount(t, srv, config.Anchor{Kind: "command", Command: "sh", Args: []string{"-c", "test -f ok.txt"},
		Timeout: 10 * time.Second}, func(c *config.Config) { c.Agent.Direct = true })
	s := &scriptedTools{turns: turns}
	e.agent.toolEngine = s
	// Whether this machine has a container runtime must not decide what a test reads.
	old := boxInstalled
	t.Cleanup(func() { boxInstalled = old })
	boxInstalled = func() bool { return false }
	return e, s
}

func runDirect(e *fixture, request string) TaskResult {
	return e.agent.processTask(context.Background(), task.Task{Description: request, Origin: "test"}, 0)
}

// A change is made with the tools, the gate passes, and the answer is the model's own words.
func TestDirectModeChangesAndPassesTheGate(t *testing.T) {
	e, s := directAgent(t,
		[]llm.StreamChunk{text("writing it"),
			call("c1", "write_file", map[string]string{"path": "ok.txt", "content": "yes\n", "description": "Writing"}),
			call("c2", "shell", map[string]string{"command": "cat ok.txt"})},
		[]llm.StreamChunk{text("Created ok.txt and checked it.")},
	)
	r := runDirect(e, "create ok.txt")
	if !r.Pass || r.Kind != KindTask || r.Summary != "Created ok.txt and checked it." || r.Validation == nil {
		t.Fatalf("result: %+v", r)
	}
	if b, err := os.ReadFile(filepath.Join(e.dir, "ok.txt")); err != nil || string(b) != "yes\n" {
		t.Fatalf("ok.txt: %q %v", b, err)
	}
	second := s.sent[1]
	if got := second[len(second)-1]; got.Role != "tool" || !strings.Contains(got.Content, "yes") {
		t.Fatalf("the shell output did not reach the model: %+v", got)
	}
	// The turn that asked for the tools goes back with its thinking (DeepSeek refuses it otherwise).
	if got := second[len(second)-3]; got.Role != "assistant" || got.Thinking != "hmm" {
		t.Errorf("the assistant turn sent back: %+v", got)
	}
	if !strings.Contains(second[0].Content, e.dir) || !strings.Contains(second[0].Content, "Conversation so far") {
		t.Errorf("the system prompt: %q", second[0].Content)
	}
	names := []string{}
	for _, tool := range s.tools {
		names = append(names, tool.Function.Name)
	}
	if strings.Join(names, ",") != "shell,write_file,edit_file,recall,remember,spawn_agent,wait_agents" {
		t.Errorf("tools: %v", names)
	}
}

// A person who writes and gets words back is not sent through a check: nothing changed, no gate. The
// configured check is only skipped because somebody is there; see TestBothModesJudgeAlike.
func TestDirectModeAnswerIsAReply(t *testing.T) {
	e, _ := directAgent(t, []llm.StreamChunk{text("Hello!")})
	e.agent.Interactive = true
	r := runDirect(e, "hi")
	if !r.Pass || r.Kind != KindChat || r.Reply != "Hello!" || r.Validation != nil {
		t.Fatalf("result: %+v", r)
	}
	if tr := e.agent.Transcript(); len(tr) == 0 || tr[len(tr)-1].Agent != "Hello!" {
		t.Errorf("the reply is not in the conversation: %+v", tr)
	}
}

// A red gate goes back into the conversation, at most agent.max_retries times, and once when the
// model answers again without having worked on it.
func TestDirectModeHandsARedGateBack(t *testing.T) {
	write := []llm.StreamChunk{call("c1", "write_file", map[string]string{"path": "other.txt", "content": "x"})}
	answer := []llm.StreamChunk{text("done")}
	e, s := directAgent(t, write, answer, write, answer, write, answer, write, answer)
	e.agent.cfg.Agent.MaxRetries = 2
	r := runDirect(e, "make it")
	if r.Pass || r.Validation == nil || r.Summary != "done" || len(s.sent) != 6 {
		t.Fatalf("turns %d, result: %+v", len(s.sent), r)
	}
	last := s.sent[2]
	fb := last[len(last)-1].Content
	if !strings.Contains(fb, "did not pass") || !strings.Contains(fb, "test -f ok.txt") {
		t.Errorf("gate feedback: %q", fb)
	}

	e, s = directAgent(t, write, answer, []llm.StreamChunk{text("it is not mine to fix")})
	e.agent.cfg.Agent.MaxRetries = 8
	if r := runDirect(e, "make it"); r.Pass || r.Summary != "it is not mine to fix" || len(s.sent) != 3 {
		t.Errorf("turns %d, result: %+v", len(s.sent), r)
	}
}

// A bad tool call, a command with no output and a refused one are answered in words.
func TestDirectRunAnswersInWords(t *testing.T) {
	e, _ := directAgent(t)
	if got := e.agent.directRun(context.Background(), *call("x", "nope", nil).Call); !strings.HasPrefix(got, "Error:") {
		t.Errorf("unknown tool: %q", got)
	}
	if got := e.agent.directRun(context.Background(),
		*call("x", "shell", map[string]string{"command": "true"}).Call); !strings.Contains(got, "true") {
		t.Errorf("a quiet command: %q", got)
	}
	e.agent.ExecCommand = nil
	if got := e.agent.directRun(context.Background(),
		*call("x", "shell", map[string]string{"command": "true"}).Call); !strings.Contains(got, "no command executor") {
		t.Errorf("a command that could not run: %q", got)
	}
	if got := e.agent.directRun(context.Background(),
		*call("x", "edit_file", map[string]string{"path": "missing", "search": "a", "replace": "b"}).Call); got == "" {
		t.Error("a failed edit said nothing")
	}
}

// What the person types while it works reaches the next turn; an engine error ends the run.
func TestDirectModeSteeringAndEngineError(t *testing.T) {
	e, s := directAgent(t, []llm.StreamChunk{call("c1", "shell", map[string]string{"command": "true"})})
	s.onAsked = func(n int) {
		if n == 0 {
			e.agent.Steer("also say hi")
		}
	}
	runDirect(e, "go")
	found := false
	for _, m := range s.sent[1] {
		found = found || strings.Contains(m.Content, "also say hi")
	}
	if !found {
		t.Error("the steering message did not reach the model")
	}

	e2, s2 := directAgent(t, []llm.StreamChunk{{Event: llm.StreamError, Error: errors.New("down")}})
	r := runDirect(e2, "go")
	if r.Pass || !strings.Contains(r.Reason, "down") || len(s2.sent) != 1 {
		t.Fatalf("result: %+v", r)
	}
}

// The real engine is used when none was set.
func TestDirectModeUsesTheAgentsEngine(t *testing.T) {
	e, _ := directAgent(t)
	e.agent.toolEngine = nil
	if _, err := e.agent.directReply(context.Background(), nil); err == nil {
		t.Error("the default engine (no server behind it) answered")
	}
}

// numbered are n turns that each run a command of their own.
func numbered(n int) [][]llm.StreamChunk {
	turns := make([][]llm.StreamChunk, n)
	for i := range turns {
		turns[i] = []llm.StreamChunk{call("c", "shell", map[string]string{"command": fmt.Sprintf("echo r%c", 'a'+i)})}
	}
	return turns
}

// A run that used its rounds asks before it takes as many again, and one nobody can answer ends there.
func TestDirectModeAsksForMoreRounds(t *testing.T) {
	for _, c := range []struct {
		name            string
		approver        Approver
		attempts, asked int
		pass            bool
	}{
		{"nobody to ask", nil, 2, 0, false},
		{"no", func(context.Context, ApprovalRequest) (bool, error) { return false, nil }, 2, 1, false},
		{"yes", func(context.Context, ApprovalRequest) (bool, error) { return true, nil }, 6, 2, true},
	} {
		e, _ := directAgent(t, append(append(numbered(4),
			[]llm.StreamChunk{call("w", "write_file", map[string]string{"path": "ok.txt", "content": "x"})}),
			[]llm.StreamChunk{text("done")})...)
		e.agent.cfg.Agent.MaxSteps = 2
		asked := 0
		e.agent.approver = nil
		if c.approver != nil {
			e.agent.approver = func(ctx context.Context, req ApprovalRequest) (bool, error) {
				if req.Rule == BudgetRule {
					asked++
				}
				return c.approver(ctx, req)
			}
		}
		r := runDirect(e, "count")
		if r.Attempts != c.attempts || asked != c.asked || r.Pass != c.pass {
			t.Errorf("%s: asked %d times: %+v", c.name, asked, r)
		}
		if !c.pass && !strings.Contains(r.Reason, "2 rounds were used") {
			t.Errorf("%s: %q", c.name, r.Reason)
		}
	}
}

// Calls repeated with the same result are pointed out to the model, then end the run.
func TestDirectModeStopsARunThatRepeatsItself(t *testing.T) {
	same := []llm.StreamChunk{call("c", "shell", map[string]string{"command": "echo same"})}
	e, s := directAgent(t, same, same, same, same, same, same)
	r := runDirect(e, "spin")
	if r.Pass || r.Attempts != stallStopAt+1 || !strings.Contains(r.Reason, "the run stalled") {
		t.Fatalf("result: %+v", r)
	}
	last := func(n int) string { return s.sent[n][len(s.sent[n])-1].Content }
	if strings.Contains(last(stallWarnAt), directStallNote) || !strings.HasSuffix(last(stallWarnAt+1), directStallNote) {
		t.Errorf("the model read %q, then %q", last(stallWarnAt), last(stallWarnAt+1))
	}
}

// The system prompt carries the brief when the turn has one, and a red gate names only the checks
// that failed.
func TestDirectSystemAndGateFeedback(t *testing.T) {
	e, _ := directAgent(t)
	e.agent.SetPinnedPlan(func() string { return "1. the pinned step" })
	if got := e.agent.directSystem(context.Background(), task.Task{Description: "go"}); !strings.Contains(got,
		"the pinned step") {
		t.Errorf("the brief is missing: %q", got)
	}
	fb := gateFeedback(anchor.Result{Reason: "1 of 2 failed", Checks: []anchor.CheckLog{
		{Command: "make lint", Pass: true, Output: "clean"},
		{Command: "make test", Exit: 2, Output: "FAIL x"},
	}})
	if strings.Contains(fb, "make lint") || !strings.Contains(fb, "make test (exit 2)") {
		t.Errorf("feedback: %q", fb)
	}
}

// F99: a direct run keeps the newest tool outputs whole and shrinks the older ones, so a long run
// of big outputs does not end in a context-length error.
func TestDirectRunShrinksOlderToolOutputs(t *testing.T) {
	big := strings.Repeat("x", 3*roundDetailOutput)
	r := &directRun{}
	r.msgs = append(r.msgs, llm.Message{Role: "system", Content: big}, llm.Message{Role: "user", Content: big})
	for i := 0; i < directOlderOutputs+3; i++ {
		r.msgs = append(r.msgs, llm.Message{Role: "assistant", Content: "go"},
			llm.Message{Role: "tool", Content: big})
		r.shrinkOutputs()
	}
	var tools []int
	for _, m := range r.msgs {
		if m.Role == "tool" {
			tools = append(tools, len(m.Content))
		}
	}
	last := len(tools) - 1
	if tools[last] > roundDetailOutput+100 || tools[last] < roundDetailOutput/2 {
		t.Errorf("the newest output is cut to the round limit: %d", tools[last])
	}
	if got := tools[last-directWholeOutputs]; got > roundDetailOlder+100 {
		t.Errorf("an older output is cut to %d, got %d", roundDetailOlder, got)
	}
	if got := tools[0]; got > directOldestOutputs+100 {
		t.Errorf("the oldest output is cut to a few lines, got %d", got)
	}
	if len(r.msgs[0].Content) != len(big) || len(r.msgs[1].Content) != len(big) {
		t.Error("only tool outputs are cut, not the task or the system prompt")
	}
}

// A reply cut for repeating itself is asked again with a note, a bounded number of times, instead
// of ending the turn as an engine that could not be reached.
func TestDirectModeRetriesARepeatingReply(t *testing.T) {
	cut := []llm.StreamChunk{{Event: llm.StreamError, Error: llm.ErrRepeating}}
	e, s := directAgent(t, cut, []llm.StreamChunk{text("Hello!")})
	e.agent.Interactive = true
	r := runDirect(e, "hi")
	if !r.Pass || r.Reply != "Hello!" || len(s.sent) != 2 {
		t.Fatalf("result: %+v, turns %d", r, len(s.sent))
	}
	if last := s.sent[1][len(s.sent[1])-1]; last.Role != "user" || last.Content != directRepeatNote {
		t.Errorf("the retry did not carry the note: %+v", last)
	}

	turns := make([][]llm.StreamChunk, directAskAgain+1)
	for i := range turns {
		turns[i] = cut
	}
	e2, s2 := directAgent(t, turns...)
	r = runDirect(e2, "hi")
	if r.Pass || !strings.Contains(r.Reason, "repeating") || len(s2.sent) != directAskAgain+1 {
		t.Fatalf("result: %+v, turns %d", r, len(s2.sent))
	}
}

// stopped is the end of a reply that stopped for a reason.
func stopped(why llm.StopReason) llm.StreamChunk {
	return llm.StreamChunk{Event: llm.StreamDone, Reply: llm.Reply{FinishReason: why}}
}

// A reply with nothing in it is not an answer: it used to end the task as done, with an empty result.
func TestDirectModeAsksAnEmptyReplyAgain(t *testing.T) {
	e, s := directAgent(t, []llm.StreamChunk{}, []llm.StreamChunk{text("Hello!")})
	e.agent.Interactive = true
	if r := runDirect(e, "hi"); !r.Pass || r.Reply != "Hello!" || len(s.sent) != 2 {
		t.Fatalf("result: %+v, turns %d", r, len(s.sent))
	}
	if last := s.sent[1][len(s.sent[1])-1]; last.Content != directEmptyNote {
		t.Errorf("the note: %+v", last)
	}
	e, s = directAgent(t, make([][]llm.StreamChunk, directAskAgain+1)...)
	e.agent.Interactive = true
	if r := runDirect(e, "hi"); r.Pass || !strings.Contains(r.Reason, "empty") || len(s.sent) != directAskAgain+1 {
		t.Fatalf("result: %+v, turns %d", r, len(s.sent))
	}
}

// An answer the output limit cut is finished and joined, and a call it cut is not run.
func TestDirectModeFinishesACutReply(t *testing.T) {
	e, s := directAgent(t,
		[]llm.StreamChunk{call("1", "write_file", map[string]string{"path": "a.txt", "content": "ha"}),
			stopped(llm.StopLength)},
		[]llm.StreamChunk{text("The answer is fo"), stopped(llm.StopLength)}, []llm.StreamChunk{text("rty-two.")})
	e.agent.cfg.Anchor = config.Anchor{Kind: "auto"}
	if r := runDirect(e, "hi"); !r.Pass || r.Reply != "The answer is forty-two." {
		t.Fatalf("result: %+v", r)
	}
	if _, err := os.Stat(filepath.Join(e.dir, "a.txt")); err == nil {
		t.Error("half a file was written")
	}
	if last := s.sent[1][len(s.sent[1])-1]; !strings.Contains(last.Content, "cut by the output limit") {
		t.Errorf("the model was not told: %+v", last)
	}
}

// A refusal and a cancel say what they are, instead of an engine that could not be reached.
func TestDirectModeSaysWhyItEnded(t *testing.T) {
	e, _ := directAgent(t, []llm.StreamChunk{{Event: llm.StreamError, Error: llm.ErrRefused}})
	if r := runDirect(e, "hi"); r.Pass || r.Reason != llm.ErrRefused.Error() {
		t.Errorf("refused: %+v", r)
	}
	e, s := directAgent(t, []llm.StreamChunk{{Event: llm.StreamError, Error: context.Canceled}})
	ctx, cancel := context.WithCancel(context.Background())
	s.onAsked = func(int) { cancel() }
	if r := e.agent.processTask(ctx, task.Task{Description: "hi"}, 0); r.Reason != "the run was cancelled" {
		t.Errorf("cancelled: %+v", r)
	}
}
