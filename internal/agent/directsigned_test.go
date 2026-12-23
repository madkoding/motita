package agent

import (
	"encoding/json"
	"testing"

	"github.com/madkoding/motita/internal/llm"
)

// Every turn of the model goes back with its signed thinking: one that called tools, and one the
// output limit cut.
func TestDirectModeSendsTheSignedThinkingBack(t *testing.T) {
	end := func(why llm.StopReason, signed string) llm.StreamChunk {
		return llm.StreamChunk{Event: llm.StreamDone,
			Reply: llm.Reply{FinishReason: why, Signed: []json.RawMessage{json.RawMessage(signed)}}}
	}
	a, eng := directAgent(t,
		[]llm.StreamChunk{call("1", "shell", map[string]string{"command": "true"}), end(llm.StopTools, `"one"`)},
		[]llm.StreamChunk{{Event: llm.StreamText, Text: "half"}, end(llm.StopLength, `"two"`)})
	runDirect(a, "go")
	var got []string
	for _, m := range eng.sent[2] {
		for _, block := range m.Signed {
			got = append(got, m.Role+string(block))
		}
	}
	if len(got) != 2 || got[0] != `assistant"one"` || got[1] != `assistant"two"` {
		t.Errorf("sent back %q", got)
	}
}
