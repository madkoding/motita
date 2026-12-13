package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/madkoding/motita/internal/config"
	"github.com/madkoding/motita/internal/logx"
)

// DeepSeek's V4 models think unless told not to, and want their thinking back in a conversation
// with tools. These tests pin what motita sends them.

// TestADeepSeekModelIsToldNotToThinkWhenReasoningIsOff: "off" used to send nothing, and a DeepSeek
// model then thought at high effort on every call that was meant to be quick.
func TestADeepSeekModelIsToldNotToThinkWhenReasoningIsOff(t *testing.T) {
	off := config.Reasoning{Enabled: false, Level: "off"}
	for _, tc := range []struct {
		name, model, base string
		reasoning         config.Reasoning
		effort            any
		thinking          any
	}{
		{"another host reads none", "deepseek-v4.1-flash", "https://ollama.com/v1", off, "none", nil},
		{"a vendor prefix is the same model", "deepseek-ai/DeepSeek-V4.1-Flash", "http://vllm:8000/v1", off, "none", nil},
		{"DeepSeek's own API has its own field", "deepseek-v4.1-flash", "https://api.deepseek.com", off,
			nil, map[string]any{"type": "disabled"}},
		{"an enabled level that is off is off", "deepseek-v4.1-flash", "https://ollama.com/v1",
			config.Reasoning{Enabled: true, Level: "off"}, "none", nil},
		{"medium is high to DeepSeek", "deepseek-v4.1-flash", "https://ollama.com/v1",
			config.Reasoning{Enabled: true, Level: "medium"}, "high", nil},
		{"low stays low", "deepseek-v4.1-flash", "https://api.deepseek.com",
			config.Reasoning{Enabled: true, Level: "low"}, "low", nil},
		{"another model is left alone", "qwen3-coder", "https://ollama.com/v1", off, nil, nil},
		{"another model keeps medium", "qwen3-coder", "https://ollama.com/v1",
			config.Reasoning{Enabled: true, Level: "medium"}, "medium", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := clientFor(t, tc.base, func(cfg *config.LLM) {
				cfg.Provider, cfg.Model, cfg.Reasoning = config.ProviderCustom, tc.model, tc.reasoning
			})
			body := c.openAIBody([]Message{{Role: "user", Content: "hi"}}, nil)
			if got := body["reasoning_effort"]; got != tc.effort {
				t.Errorf("reasoning_effort = %v, want %v", got, tc.effort)
			}
			if got := fmt.Sprint(body["thinking"]); got != fmt.Sprint(tc.thinking) {
				t.Errorf("thinking = %v, want %v", body["thinking"], tc.thinking)
			}
		})
	}
}

// TestAHostThatRefusesThinkingOffIsAskedAgainWithout: a host that does not know the field must still
// answer, and is not sent it again.
func TestAHostThatRefusesThinkingOffIsAskedAgainWithout(t *testing.T) {
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &b)
		bodies = append(bodies, b)
		if b["reasoning_effort"] == "none" {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"error":{"message":"invalid reasoning_effort: none"}}`)
			return
		}
		fmt.Fprint(w, `{"choices":[{"message":{"content":"ok"}}]}`)
	}))
	defer srv.Close()
	c := clientFor(t, srv.URL, func(cfg *config.LLM) {
		cfg.Provider, cfg.Model = config.ProviderCustom, "deepseek-v4.1-flash"
		cfg.Reasoning = config.Reasoning{Level: "off"}
	})
	for range 2 {
		if _, err := c.Complete(context.Background(), []Message{{Role: "user", Content: "hi"}}); err != nil {
			t.Fatalf("Complete: %v", err)
		}
	}
	if len(bodies) != 3 {
		t.Fatalf("requests = %d, want 3 (refused, asked again, then never sent)", len(bodies))
	}
	for i, b := range bodies[1:] {
		if _, sent := b["reasoning_effort"]; sent {
			t.Errorf("request %d still carries reasoning_effort", i+2)
		}
	}
}

// TestRefusedThinkingOffLeavesOtherRefusals: only a 400 about thinking, to a request that turned it
// off, counts.
func TestRefusedThinkingOffLeavesOtherRefusals(t *testing.T) {
	c := &Client{log: logx.Global()}
	none := []byte(`{"reasoning_effort":"none"}`)
	for name, tc := range map[string]struct {
		data   []byte
		status int
		answer string
	}{
		"not a 400":       {none, http.StatusInternalServerError, "reasoning"},
		"unreadable body": {[]byte("{"), http.StatusBadRequest, "reasoning"},
		"names nothing":   {none, http.StatusBadRequest, "model not found"},
		"nothing sent":    {[]byte(`{"reasoning_effort":"high"}`), http.StatusBadRequest, "reasoning"},
	} {
		data := tc.data
		if c.refusedThinkingOff(&data, tc.status, []byte(tc.answer)) || string(data) != string(tc.data) {
			t.Errorf("%s: treated as a refusal of thinking off", name)
		}
	}
	if c.noThinkingOff.Load() {
		t.Error("no refusal may be remembered")
	}
	data := []byte(`{"model":"deepseek-v4","thinking":{"type":"disabled"}}`)
	if !c.refusedThinkingOff(&data, http.StatusBadRequest, []byte("Unknown field: thinking")) {
		t.Fatal("a refusal that names thinking is one")
	}
	if string(data) != `{"model":"deepseek-v4"}` || !c.noThinkingOff.Load() {
		t.Errorf("data = %s, remembered = %v", data, c.noThinkingOff.Load())
	}
}

// TestDeepSeekGetsItsThinkingBack: in a conversation with tools, DeepSeek refuses an assistant turn
// that comes back without the thinking it had. The thinking is read from the stream and from a plain
// answer, and sent back to DeepSeek only.
func TestDeepSeekGetsItsThinkingBack(t *testing.T) {
	stream := "data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"look \"}}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{\"reasoning\":\"first\"}}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"id\":\"c1\",\"type\":\"function\"," +
		"\"function\":{\"name\":\"read\",\"arguments\":\"{}\"}}]},\"finish_reason\":\"tool_calls\"}]}\n\n" +
		"data: [DONE]\n\n"
	cap := &captureServer{}
	srv := cap.start(t, stream)
	c := clientFor(t, srv.URL, func(cfg *config.LLM) { cfg.Model = "deepseek-v4.1-flash" })
	var reply Reply
	for chunk := range c.CompleteToolsStream(context.Background(), []Message{{Role: "user", Content: "hi"}}, nil) {
		if chunk.Event == StreamDone {
			reply = chunk.Reply
		}
	}
	if reply.Thinking != "look first" {
		t.Fatalf("streamed thinking = %q, want %q", reply.Thinking, "look first")
	}

	plain := &captureServer{}
	psrv := plain.start(t, `{"choices":[{"message":{"content":"ok","reasoning_content":"so "}}]}`)
	for _, tc := range []struct {
		model string
		want  any
	}{
		{"deepseek-v4.1-flash", "look first"},
		{"qwen3-coder", nil},
	} {
		c := clientFor(t, psrv.URL, func(cfg *config.LLM) { cfg.Model = tc.model })
		msgs := []Message{
			{Role: "user", Content: "hi"},
			{Role: "assistant", ToolCalls: reply.Calls, Thinking: reply.Thinking},
			{Role: "tool", Content: "x", ToolCallID: "c1"},
		}
		got, err := c.CompleteTools(context.Background(), msgs, nil)
		if err != nil {
			t.Fatalf("CompleteTools: %v", err)
		}
		if got.Thinking != "so " {
			t.Errorf("%s: plain thinking = %q, want %q", tc.model, got.Thinking, "so ")
		}
		var sent struct {
			Messages []map[string]any `json:"messages"`
		}
		_ = json.Unmarshal(plain.body, &sent)
		if v := sent.Messages[1]["reasoning_content"]; v != tc.want {
			t.Errorf("%s: assistant reasoning_content = %v, want %v", tc.model, v, tc.want)
		}
		if strings.Contains(fmt.Sprint(sent.Messages[0]), "reasoning_content") {
			t.Errorf("%s: a user turn carries reasoning_content", tc.model)
		}
	}
}
