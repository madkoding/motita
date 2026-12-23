package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/madkoding/motita/internal/config"
	"github.com/madkoding/motita/internal/logx"
)

// anthropicCapture is a Messages API that keeps every request body and answers with refuse for
// the first `refusals` requests.
func anthropicCapture(t *testing.T, refusals int, refuse string) (*httptest.Server, *[]map[string]any) {
	t.Helper()
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := map[string]any{}
		_ = json.NewDecoder(r.Body).Decode(&body)
		bodies = append(bodies, body)
		if len(bodies) <= refusals {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, refuse)
			return
		}
		fmt.Fprint(w, `{"content":[{"type":"thinking","thinking":""},{"type":"text","text":"ok"}]}`)
	}))
	t.Cleanup(srv.Close)
	return srv, &bodies
}

// oneTool makes a call one with tools.
var oneTool = []Tool{NewTool("look", "looks", ObjectSchema(nil))}

func reasoningClient(t *testing.T, url, model, level string) *Client {
	t.Helper()
	c, err := New(config.LLM{Provider: "anthropic", Model: model, APIKey: "k", BaseURL: url,
		Reasoning: config.Reasoning{Enabled: level != "off", Level: level}}, logx.Global())
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// TestAnthropicSendsTheReasoningLevel: the level picked reaches the Messages API as the effort,
// a Claude 4.6-4.8 text turn is told to think, a tool turn and a Claude 5 model are not, and
// reasoning off or an older model sends nothing.
func TestAnthropicSendsTheReasoningLevel(t *testing.T) {
	msgs := []Message{{Role: "user", Content: "hi"}}
	for _, tc := range []struct {
		model, level, effort string
		thinks               bool
	}{
		{"claude-opus-5-5", "high", "high", false},
		{"anthropic/claude-sonnet-5-5", "low", "low", false},
		{"claude-opus-4-8", "medium", "medium", true},
		{"claude-sonnet-4-6", "high", "high", true},
		{"claude-opus-5-5", "off", "", false},
		{"claude-haiku-4-5", "high", "", false},
		{"claude-3-5-sonnet", "high", "", false},
		{"gpt-5", "high", "", false},
	} {
		srv, bodies := anthropicCapture(t, 0, "")
		c := reasoningClient(t, srv.URL, tc.model, tc.level)
		text, err := c.Complete(context.Background(), msgs)
		if err != nil || text != "ok" {
			t.Fatalf("%s: %q, %v", tc.model, text, err)
		}
		if _, err := c.CompleteTools(context.Background(), msgs, oneTool); err != nil {
			t.Fatal(err)
		}
		for i, body := range *bodies {
			got := ""
			if oc, ok := body["output_config"].(map[string]any); ok {
				got, _ = oc["effort"].(string)
			}
			if got != tc.effort {
				t.Errorf("%s %s request %d: effort %q, want %q", tc.model, tc.level, i, got, tc.effort)
			}
			_, thinks := body["thinking"]
			if want := tc.thinks && i == 0; thinks != want {
				t.Errorf("%s request %d: thinking sent = %v, want %v", tc.model, i, thinks, want)
			}
		}
	}
}

// TestAnthropicDropsAReasoningLevelTheModelRefuses: a 400 naming the effort is asked again without
// the reasoning fields, once, and they are not sent again; another 400 is returned as it is.
func TestAnthropicDropsAReasoningLevelTheModelRefuses(t *testing.T) {
	refusal := `{"type":"error","error":{"type":"invalid_request_error","message":"effort is not supported"}}`
	srv, bodies := anthropicCapture(t, 1, refusal)
	c := reasoningClient(t, srv.URL, "claude-opus-4-7", "high")
	msgs := []Message{{Role: "user", Content: "hi"}}
	if text, err := c.Complete(context.Background(), msgs); err != nil || text != "ok" {
		t.Fatalf("%q, %v", text, err)
	}
	if _, err := c.Complete(context.Background(), msgs); err != nil {
		t.Fatal(err)
	}
	if len(*bodies) != 3 {
		t.Fatalf("%d requests, want 3", len(*bodies))
	}
	for i, body := range (*bodies)[1:] {
		if _, has := body["output_config"]; has {
			t.Errorf("request %d after the refusal still carries the effort", i+2)
		}
		if _, has := body["thinking"]; has {
			t.Errorf("request %d after the refusal still asks for thinking", i+2)
		}
	}

	other := `{"type":"error","error":{"type":"invalid_request_error","message":"messages: bad"}}`
	srv2, bodies2 := anthropicCapture(t, 5, other)
	c2 := reasoningClient(t, srv2.URL, "claude-opus-5-5", "high")
	if _, err := c2.Complete(context.Background(), msgs); err == nil {
		t.Fatal("an unrelated refusal must come back as an error")
	}
	if _, has := (*bodies2)[len(*bodies2)-1]["output_config"]; !has {
		t.Error("an unrelated refusal must not drop the effort")
	}
}
