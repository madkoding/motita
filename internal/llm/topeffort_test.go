package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/madkoding/motita/internal/config"
	"github.com/madkoding/motita/internal/logx"
)

// effortSent is the level a request body asks for, wherever its API puts it.
func effortSent(body map[string]any) any {
	for _, f := range effortFields {
		parent := body
		if f[0] != "" {
			parent, _ = body[f[0]].(map[string]any)
		}
		if v, has := parent[f[1]]; has {
			return v
		}
	}
	return nil
}

// A turn with ultracode asks for the level above high; a model that does not have it is asked again
// at high, once, and at high from then on. The session's own client is not touched.
func TestTheRaisedLevelFallsBackToHigh(t *testing.T) {
	for name, tc := range map[string]struct {
		provider, model, top, reply string
	}{
		"chat completions": {config.ProviderCustom, "gpt-5", "xhigh", `{"choices":[{"message":{"content":"ok"}}]}`},
		"deepseek":         {config.ProviderCustom, "deepseek-v4", "max", `{"choices":[{"message":{"content":"ok"}}]}`},
		"anthropic":        {"anthropic", "claude-opus-4-8", "xhigh", `{"content":[{"type":"text","text":"ok"}]}`},
		"responses": {"codex", "gpt-5.5-codex", "xhigh", `data: {"type":"response.output_text.delta","delta":"ok"}` +
			"\n" + `data: {"type":"response.completed","response":{}}` + "\n"},
	} {
		t.Run(name, func(t *testing.T) {
			var sent []any
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]any
				raw, _ := io.ReadAll(r.Body)
				_ = json.Unmarshal(raw, &body)
				level := effortSent(body)
				sent = append(sent, level)
				if level == tc.top {
					w.WriteHeader(http.StatusBadRequest)
					fmt.Fprint(w, `{"error":{"message":"unsupported effort for this model"}}`)
					return
				}
				fmt.Fprint(w, tc.reply)
			}))
			defer srv.Close()
			c := clientFor(t, srv.URL, func(cfg *config.LLM) {
				cfg.Provider, cfg.Model = tc.provider, tc.model
				cfg.Reasoning = config.Reasoning{Enabled: true, Level: "high"}
			})
			up := c.Raised()
			if up == c {
				t.Fatal("the client was not raised")
			}
			ask := func(c *Client) {
				t.Helper()
				if _, err := c.Complete(context.Background(), []Message{{Role: "user", Content: "hi"}}); err != nil {
					t.Fatalf("Complete: %v", err)
				}
			}
			ask(up)
			ask(up)
			ask(c)
			if got, want := fmt.Sprint(sent), fmt.Sprintf("[%s high high high]", tc.top); got != want {
				t.Errorf("levels sent %s, want %s", got, want)
			}
		})
	}
}

// Only high is raised: a session that chose less, or no thinking, keeps it.
func TestRaisedKeepsALowerLevel(t *testing.T) {
	for _, r := range []config.Reasoning{{Enabled: true, Level: "medium"}, {Enabled: false, Level: "high"}} {
		if c := clientFor(t, "http://127.0.0.1", func(cfg *config.LLM) { cfg.Reasoning = r }); c.Raised() != c {
			t.Errorf("%+v was raised", r)
		}
	}
	var none *Client
	if none.Raised() != nil {
		t.Error("no client has nothing to raise")
	}
	broken := &Client{cfg: config.LLM{Provider: "nope", Reasoning: config.Reasoning{Enabled: true, Level: "high"}}}
	if broken.Raised() != broken {
		t.Error("a client that cannot be built again stays as it is")
	}
}

// Only a 400 about the level, to a request that carried the raised one, lowers it.
func TestRefusedTopLeavesOtherRefusals(t *testing.T) {
	c := &Client{log: logx.Global(), cfg: config.LLM{Reasoning: config.Reasoning{Enabled: true, Level: levelTop}}}
	raised := `{"reasoning_effort":"xhigh"}`
	for name, tc := range map[string]struct {
		data   string
		status int
		answer string
	}{
		"not a 400":       {raised, http.StatusInternalServerError, "effort"},
		"names nothing":   {raised, http.StatusBadRequest, "model not found"},
		"unreadable body": {"{", http.StatusBadRequest, "effort"},
		"nothing sent":    {`{"model":"x"}`, http.StatusBadRequest, "effort"},
	} {
		data := []byte(tc.data)
		if c.refusedTop(&data, tc.status, []byte(tc.answer)) || string(data) != tc.data {
			t.Errorf("%s: treated as a refusal of the level", name)
		}
	}
	if c.level() != levelTop {
		t.Error("no refusal may be remembered")
	}
}
