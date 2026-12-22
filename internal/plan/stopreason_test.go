package plan

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/madkoding/motita/internal/llm"
)

// TestAPlanAnswerCutByTheLimitIsFinished: an answer the output limit cut was delivered as it was, half
// a plan. The rest is asked for and joined; a call that was cut is not run.
func TestAPlanAnswerCutByTheLimitIsFinished(t *testing.T) {
	a, _ := makeAgent(t, true)
	cut := llm.StreamChunk{Event: llm.StreamDone, Reply: llm.Reply{FinishReason: llm.StopLength}}
	call := &llm.ToolCall{ID: "c1", Function: llm.FunctionCall{Name: "save_skill",
		Arguments: json.RawMessage(`{"name":"x","body":"half"}`)}}
	e := &roundsEngine{rounds: [][]llm.StreamChunk{
		{{Event: llm.StreamToolCall, Call: call}, cut},
		{{Event: llm.StreamText, Text: "1. first\n2. sec"}, cut},
		{{Event: llm.StreamText, Text: "ond"}, {Event: llm.StreamDone}},
	}}
	out, err := New(e, a).Run(context.Background(), "plan it")
	if err != nil || out != "1. first\n2. second" {
		t.Fatalf("out = %q, %v", out, err)
	}
	if last := e.sent[1][len(e.sent[1])-1]; !strings.Contains(last.Content, "cut by the output limit") {
		t.Errorf("the cut call was run: %+v", last)
	}
	if last := e.sent[2][len(e.sent[2])-1]; last.Content != llm.ContinueNote {
		t.Errorf("the rest was not asked for: %+v", last)
	}
}
