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
	"time"

	"github.com/madkoding/motita/internal/config"
)

// THE WIRE. These tests replay what each provider really puts on the wire, as recorded or as its
// documentation prints it, and look at what the client makes of it. A test that builds StreamChunk
// values by hand skips the decoder, which is where the fragments used to be joined with their
// quotes.

// wire is a server that answers each request with the next recording, and keeps the bodies it was
// sent. A recording that starts with "400 " is a refusal.
type wire struct {
	*httptest.Server
	bodies []string
}

func newWire(t *testing.T, recordings ...string) *wire {
	t.Helper()
	w := &wire{}
	w.Server = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		n := min(len(w.bodies), len(recordings)-1)
		w.bodies = append(w.bodies, string(data))
		rw.Header().Set("Content-Type", "text/event-stream")
		answer, refused := strings.CutPrefix(recordings[n], "400 ")
		if refused {
			rw.WriteHeader(http.StatusBadRequest)
		}
		_, _ = io.WriteString(rw, answer)
	}))
	t.Cleanup(w.Close)
	return w
}

// client is one client of the wire's server, with no waits between attempts.
func (w *wire) client(t *testing.T, provider, model string) *Client {
	t.Helper()
	c, err := New(config.LLM{Provider: provider, Model: model, BaseURL: w.URL, APIKey: "k", MaxTokens: 1000,
		Timeout: 5 * time.Second, MaxAttempts: 2, BackoffInitial: time.Millisecond}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// ask sends msgs with one tool and returns what a caller that accumulates the chunks gets.
func ask(t *testing.T, c *Client, msgs ...Message) (Reply, error) {
	t.Helper()
	var acc StreamResult
	var failed error
	tools := []Tool{NewTool("write_file", "writes", ObjectSchema(map[string]any{"path": StringProperty("p")}))}
	for chunk := range c.CompleteToolsStream(context.Background(), msgs, tools) {
		if chunk.Event == StreamError {
			failed = chunk.Error
		}
		acc.Handle(chunk)
	}
	return acc.FinalReply(), failed
}

// sse joins payloads as the data lines of a stream.
func sse(payloads ...string) string {
	var b strings.Builder
	for _, p := range payloads {
		fmt.Fprintf(&b, "data: %s\n\n", p)
	}
	return b.String()
}

// openAIDelta is one chunk of a chat-completions stream with this delta.
func openAIDelta(delta string) string { return `{"choices":[{"index":0,"delta":` + delta + `}]}` }

// openAIEnd is the chunk that closes one.
func openAIEnd(reason string) string {
	return `{"choices":[{"index":0,"delta":{},"finish_reason":"` + reason + `"}]}`
}

// callDelta is a fragment of the call numbered index: its id and name when id is given.
func callDelta(index int, id, name, args string) string {
	piece, _ := json.Marshal(args)
	head := ""
	if id != "" {
		head = fmt.Sprintf(`"id":%q,"type":"function",`, id)
		name = fmt.Sprintf(`"name":%q,`, name)
	}
	return openAIDelta(fmt.Sprintf(`{"tool_calls":[{"index":%d,%s"function":{%s"arguments":%s}}]}`,
		index, head, name, piece))
}

// argument reads one string argument of a call.
func argument(t *testing.T, c ToolCall, name string) string {
	t.Helper()
	args := map[string]string{}
	if err := c.Function.DecodeArguments(&args); err != nil {
		t.Fatalf("the arguments of %s could not be read: %v (%s)", c.Function.Name, err, c.Function.Arguments)
	}
	return args[name]
}

func TestTheWireJoinsArgumentsThatArriveInPieces(t *testing.T) {
	w := newWire(t, sse(
		callDelta(0, "call_1", "write_file", ""),
		callDelta(0, "", "", `{"pa`),
		callDelta(0, "", "", `th":"a \"b`),
		callDelta(0, "", "", `\".txt"}`),
		openAIEnd("tool_calls"), "[DONE]"), sse(openAIDelta(`{"content":"done"}`), openAIEnd("stop")))
	c := w.client(t, "openai", "gpt-4o")
	reply, err := ask(t, c, Message{Role: "user", Content: "go"})
	if err != nil || len(reply.Calls) != 1 {
		t.Fatalf("reply = %+v, %v", reply, err)
	}
	if got := argument(t, reply.Calls[0], "path"); got != `a "b".txt` {
		t.Errorf("path = %q", got)
	}
	// The next request carries the call back as the JSON string the specification asks for.
	if _, err := ask(t, c, Message{Role: "assistant", ToolCalls: reply.Calls},
		Message{Role: "tool", ToolCallID: "call_1", Content: "ok"}); err != nil {
		t.Fatalf("the call could not be sent back: %v", err)
	}
	if want := `"arguments":"{\"path\":\"a \\\"b\\\".txt\"}"`; !strings.Contains(w.bodies[1], want) {
		t.Errorf("the request must carry %s:\n%s", want, w.bodies[1])
	}
}

func TestTheWireKeepsInterleavedCallsApart(t *testing.T) {
	w := newWire(t, sse(
		callDelta(0, "call_a", "write_file", `{"path":`),
		callDelta(1, "call_b", "write_file", `{"path":`),
		callDelta(0, "", "", `"a"}`),
		callDelta(1, "", "", `"b"}`),
		openAIEnd("tool_calls")))
	reply, err := ask(t, w.client(t, "openai", "gpt-4o"), Message{Role: "user", Content: "go"})
	if err != nil || len(reply.Calls) != 2 {
		t.Fatalf("reply = %+v, %v", reply, err)
	}
	if a, b := argument(t, reply.Calls[0], "path"), argument(t, reply.Calls[1], "path"); a != "a" || b != "b" {
		t.Errorf("paths = %q and %q", a, b)
	}
}

func TestGatewaysThatNumberTheirCallsTheirOwnWay(t *testing.T) {
	noID := func(index int, args string) string {
		return openAIDelta(fmt.Sprintf(
			`{"tool_calls":[{"index":%d,"function":{"name":"write_file","arguments":%q}}]}`, index, args))
	}
	cases := map[string]string{
		"every call numbered 0": sse(callDelta(0, "x", "write_file", `{"path":"a"}`),
			callDelta(0, "y", "write_file", `{"path":`), callDelta(0, "", "", `"b"}`), openAIEnd("tool_calls")),
		"the id on every piece": sse(callDelta(0, "x", "write_file", `{"path":`),
			callDelta(0, "x", "write_file", `"a"}`), callDelta(1, "y", "write_file", `{"path":"b"}`),
			openAIEnd("tool_calls")),
		"no ids at all": sse(noID(0, `{"path":"a"}`), noID(1, `{"path":"b"}`), openAIEnd("tool_calls")),
	}
	for name, recording := range cases {
		reply, err := ask(t, newWire(t, recording).client(t, "openai", "gpt-4o"), Message{Role: "user", Content: "go"})
		if err != nil || len(reply.Calls) != 2 {
			t.Errorf("%s: reply = %+v, %v", name, reply, err)
			continue
		}
		if a, b := argument(t, reply.Calls[0], "path"), argument(t, reply.Calls[1], "path"); a != "a" || b != "b" {
			t.Errorf("%s: paths = %q and %q", name, a, b)
		}
	}
}

// TestArgumentsThatAreNotJSONDoNotBreakTheConversation: a reply cut in the middle of a call leaves
// arguments no request can carry; the call goes back with an empty object instead.
func TestArgumentsThatAreNotJSONDoNotBreakTheConversation(t *testing.T) {
	cut := []ToolCall{
		{ID: "1", Type: "function", Function: FunctionCall{Name: "f", Arguments: json.RawMessage(`{"a":`)}},
		{ID: "2", Type: "function", Function: FunctionCall{Name: "f", Arguments: json.RawMessage(`"{\"a\":"`)}},
		{ID: "3", Type: "function", Function: FunctionCall{Name: "f"}},
	}
	for _, provider := range []string{"openai", "codex"} {
		w := newWire(t, sse(openAIDelta(`{"content":"ok"}`), openAIEnd("stop")))
		c := w.client(t, provider, "m")
		_, err := ask(t, c, Message{Role: "assistant", ToolCalls: cut})
		if provider == "openai" && err != nil {
			t.Errorf("%s: %v", provider, err)
		}
		if n := strings.Count(w.bodies[0], `"arguments":"{}"`); n != 3 {
			t.Errorf("%s: want the 3 calls with an empty object:\n%s", provider, w.bodies[0])
		}
	}
}
