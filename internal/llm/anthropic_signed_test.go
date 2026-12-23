package llm

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// asked is the conversation of one recorded Messages request.
func asked(t *testing.T, body string) []struct {
	Role    string           `json:"role"`
	Content []map[string]any `json:"content"`
} {
	t.Helper()
	var request struct {
		Messages []struct {
			Role    string           `json:"role"`
			Content []map[string]any `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal([]byte(body), &request); err != nil {
		t.Fatal(err)
	}
	return request.Messages
}

// goOn is the request after a turn that called a tool.
func goOn(reply Reply) []Message {
	msgs := []Message{{Role: "user", Content: "go"},
		{Role: "assistant", Content: reply.Content, ToolCalls: reply.Calls, Signed: reply.Signed}}
	for _, call := range reply.Calls {
		msgs = append(msgs, Message{Role: "tool", ToolCallID: call.ID, Content: "done"})
	}
	return msgs
}

// A turn with signed thinking goes back as the model wrote it: every block, in the same order.
func TestSignedThinkingGoesBackAsItCame(t *testing.T) {
	hidden := []string{`{"type":"redacted_thinking","data":"b64"}`}
	silent := []string{`{"type":"thinking","thinking":"","signature":""}`, `{"type":"signature_delta","signature":"s2"}`}
	blank := []string{`{"type":"text","text":""}`, `{"type":"text_delta","text":"\n"}`}
	w := newWire(t, anthropicMessage([][]string{anthropicThought, anthropicHi, hidden, silent, blank,
		anthropicWrite("toolu_1", `{"path":"a"}`)}, "tool_use", ""),
		anthropicMessage([][]string{anthropicHi}, "end_turn", ""))
	c := w.client(t, "anthropic", "claude-x")
	reply, err := ask(t, c, Message{Role: "user", Content: "go"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ask(t, c, goOn(reply)...); err != nil {
		t.Fatal(err)
	}
	turn, _ := json.Marshal(asked(t, w.bodies[1])[1].Content)
	want := `[{"signature":"s1g","thinking":"hmm","type":"thinking"},{"text":"hi","type":"text"},` +
		`{"data":"b64","type":"redacted_thinking"},{"signature":"s2","thinking":"","type":"thinking"},` +
		`{"id":"toolu_1","input":{"path":"a"},"name":"write_file","type":"tool_use"}]`
	if string(turn) != want {
		t.Errorf("sent back\n%s\nwant\n%s", turn, want)
	}
}

// A turn whose thinking was cut before its signature, or that has none, goes back as text and calls.
func TestATurnWithoutASignatureGoesBackPlain(t *testing.T) {
	cut := []string{`{"type":"thinking","thinking":"","signature":""}`, `{"type":"thinking_delta","thinking":"hm"}`}
	for _, blocks := range [][][]string{{cut}, {anthropicThought, cut}, {anthropicHi}} {
		w := newWire(t, anthropicMessage(blocks, "max_tokens", ""))
		reply, err := w.client(t, "anthropic", "claude-x").anthropicReply(context.Background(),
			[]Message{{Role: "user", Content: "go"}}, oneTool)
		if err != nil || reply.Signed != nil {
			t.Errorf("%v: %s, %v", blocks, reply.Signed, err)
		}
	}
}

// An API that refuses the thinking back is asked again without any of it; another refusal is not
// taken for that one, and neither is one of a request that carried none.
func TestThinkingTheAPIRefusesIsLeftOut(t *testing.T) {
	refusal := func(message string) string {
		return `400 {"type":"error","error":{"type":"invalid_request_error","message":"` + message + `"}}`
	}
	ok := anthropicMessage([][]string{anthropicHi}, "end_turn", "")
	thought := Reply{Signed: []json.RawMessage{json.RawMessage(`{"type":"thinking","thinking":"","signature":"s"}`)}}
	for _, c := range []struct {
		refusal string
		turn    Reply
		again   bool
	}{
		{"messages.1.content.0: The block is bound to a different conversation", thought, true},
		{"messages.1.content.0: Invalid signature in thinking block", thought, true},
		{"messages: bad", thought, false},
		{"thinking is not supported", Reply{Content: "hi"}, false},
	} {
		w := newWire(t, refusal(c.refusal), ok)
		_, err := ask(t, w.client(t, "anthropic", "claude-x"), goOn(c.turn)...)
		if (err == nil) != c.again || (len(w.bodies) == 2) != c.again {
			t.Errorf("%s: %d requests, %v", c.refusal, len(w.bodies), err)
			continue
		}
		if c.again && strings.Contains(w.bodies[1], `"signature"`) {
			t.Errorf("%s: asked again with it: %s", c.refusal, w.bodies[1])
		}
	}
}
