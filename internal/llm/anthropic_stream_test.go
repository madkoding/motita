package llm

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// anthropicWrite is a call to write_file whose input arrives in these pieces.
func anthropicWrite(id string, pieces ...string) []string {
	block := []string{fmt.Sprintf(`{"type":"tool_use","id":%q,"name":"write_file","input":{}}`, id)}
	for _, p := range pieces {
		block = append(block, fmt.Sprintf(`{"type":"input_json_delta","partial_json":%q}`, p))
	}
	return block
}

// A message is delivered as it arrives: thinking, text, and its calls with their input put together.
func TestTheMessagesAPIIsStreamed(t *testing.T) {
	w := newWire(t, anthropicMessage([][]string{anthropicThought, anthropicHi,
		anthropicWrite("toolu_1", "", `{"pa`, `th":"a \"b\""}`), anthropicWrite("toolu_2")}, "tool_use", ""))
	var events []string
	var reply Reply
	c := w.client(t, "anthropic", "claude-x")
	for chunk := range c.CompleteToolsStream(context.Background(), []Message{{Role: "user", Content: "go"}}, oneTool) {
		events = append(events, chunk.String())
		reply = chunk.Reply
	}
	if len(events) != 6 || reply.Content != "hi" || reply.Thinking != "hmm" || reply.FinishReason != StopTools {
		t.Fatalf("events %q ended in %+v", events, reply)
	}
	if len(reply.Calls) != 2 || argument(t, reply.Calls[0], "path") != `a "b"` ||
		string(reply.Calls[1].Function.Arguments) != "{}" || reply.Calls[1].ID != "toolu_2" {
		t.Errorf("calls = %+v", reply.Calls)
	}
	if want := (Usage{Input: 3, Output: 20, CacheRead: 7}); reply.Usage != want {
		t.Errorf("usage = %+v, want %+v", reply.Usage, want)
	}
	if !strings.Contains(w.bodies[0], `"stream":true`) {
		t.Errorf("the request: %s", w.bodies[0])
	}
}

// How a message can end badly, and what is said of each. A closing event that never comes after the
// reason it stopped loses nothing.
func TestHowAMessageEnds(t *testing.T) {
	whole := anthropicMessage([][]string{anthropicHi}, "end_turn", "")
	unclosed := strings.Replace(whole, `{"type":"message_stop"}`, `{"type":"ping"}`, 1)
	half := whole[:strings.Index(whole, `data: {"type":"content_block_stop"`)]
	overloaded := `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`
	for _, c := range []struct {
		name, recording string
		is              func(error) bool
	}{
		{"no closing event", unclosed, func(err error) bool { return err == nil }},
		{"cut", half, func(err error) bool { return errors.Is(err, ErrCut) && BrokeOff(err) }},
		{"overloaded half way", half + sse(overloaded), func(err error) bool {
			var he *HTTPError
			return errors.As(err, &he) && he.Code == 529 && transient(err)
		}},
		{"refused by a gateway with a 200", `{"type":"error","error":{"type":"invalid_request_error","message":"no"}}`,
			func(err error) bool {
				var he *HTTPError
				return errors.As(err, &he) && he.Code == 400
			}},
		{"half a plain body", `{"content":[`, func(err error) bool {
			return err != nil && strings.Contains(err.Error(), "unreadable Anthropic response")
		}},
		{"a plain body", `{"content":[{"type":"text","text":"hi"}],"stop_reason":"end_turn"}`,
			func(err error) bool { return err == nil }},
	} {
		reply, err := ask(t, newWire(t, c.recording).client(t, "anthropic", "claude-x"), Message{Role: "user", Content: "go"})
		if !c.is(err) || err == nil && reply.Content != "hi" {
			t.Errorf("%s: %+v, %v", c.name, reply, err)
		}
	}
	s := &anthropicStream{out: make(chan StreamChunk, 1)}
	s.end(io.ErrUnexpectedEOF)
}

// An answer that takes longer than llm.timeout arrives, as long as the API keeps sending; the pings
// it sends while the model thinks are enough.
func TestALongMessageIsNotCutByTheTimeout(t *testing.T) {
	const timeout = 200 * time.Millisecond
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for range 8 {
			fmt.Fprint(w, sse(`{"type":"ping"}`))
			w.(http.Flusher).Flush()
			time.Sleep(timeout / 4)
		}
		fmt.Fprint(w, anthropicMessage([][]string{anthropicHi}, "end_turn", ""))
	}))
	defer srv.Close()
	c := (&wire{Server: srv}).client(t, "anthropic", "claude-x")
	c.cfg.Timeout, c.http.Timeout = timeout, timeout
	if got, err := c.Complete(context.Background(), []Message{{Role: "user", Content: "go"}}); err != nil || got != "hi" {
		t.Errorf("%q, %v", got, err)
	}
}

// The time a provider takes to say nothing counts against llm.transient_budget, not only the pauses.
func TestSilentAttemptsSpendTheTransientBudget(t *testing.T) {
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		_, _ = io.Copy(io.Discard, r.Body)
		<-r.Context().Done()
	}))
	defer srv.Close()
	c := (&wire{Server: srv}).client(t, "anthropic", "claude-x")
	c.cfg.Timeout, c.cfg.TransientBudget = 100*time.Millisecond, 250*time.Millisecond
	_, err := c.Complete(context.Background(), []Message{{Role: "user", Content: "go"}})
	if n := asked.Load(); err == nil || n < 2 || n > 3 {
		t.Errorf("%d requests, %v", n, err)
	}
}

// Gemini is still asked for a whole answer; its calls are delivered like a stream's.
func TestAWholeAnswerIsDeliveredAsAStream(t *testing.T) {
	w := newWire(t, geminiAnswer(`{"text":"hi"},{"functionCall":{"name":"look","args":{"path":"a"}}}`, "STOP"))
	r, err := ask(t, w.client(t, "gemini", "gemini-3"), Message{Role: "user", Content: "go"})
	if err != nil || r.Content != "hi" || len(r.Calls) != 1 || argument(t, r.Calls[0], "path") != "a" {
		t.Errorf("reply = %+v, %v", r, err)
	}
}
