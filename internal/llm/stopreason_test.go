package llm

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/madkoding/motita/internal/config"
)

// stopWire is how one provider says that a reply was cut, refused or is empty. The recordings follow
// the shape each provider documents.
type stopWire struct {
	provider string
	// ok, cut, spent, refused and empty are one whole reply each: finished, cut after some text,
	// cut before any, refused, and finished with nothing in it.
	ok, cut, spent, refused, empty string
	// limit names the output limit in a request.
	limit string
}

// anthropicMessage is a message as the Messages API streams it. Each block is given as its start,
// then its deltas.
func anthropicMessage(blocks [][]string, stop, details string) string {
	events := []string{`{"type":"message_start","message":{"content":[],"stop_reason":null,` +
		`"usage":{"input_tokens":3,"cache_read_input_tokens":7,"output_tokens":1}}}`, `{"type":"ping"}`}
	for i, block := range blocks {
		events = append(events, fmt.Sprintf(`{"type":"content_block_start","index":%d,"content_block":%s}`, i, block[0]))
		for _, delta := range block[1:] {
			events = append(events, fmt.Sprintf(`{"type":"content_block_delta","index":%d,"delta":%s}`, i, delta))
		}
		events = append(events, fmt.Sprintf(`{"type":"content_block_stop","index":%d}`, i))
	}
	return sse(append(events, fmt.Sprintf(`{"type":"message_delta","delta":{"stop_reason":%q%s},`+
		`"usage":{"output_tokens":20}}`, stop, details), `{"type":"message_stop"}`)...)
}

// The blocks the recordings of the Messages API are made of.
var (
	anthropicHi = []string{`{"type":"text","text":""}`, `{"type":"text_delta","text":"h"}`,
		`{"type":"text_delta","text":"i"}`}
	anthropicThought = []string{`{"type":"thinking","thinking":"","signature":""}`,
		`{"type":"thinking_delta","thinking":"hmm"}`, `{"type":"signature_delta","signature":"s1g"}`}
)

func geminiAnswer(parts, reason string) string {
	return `{"candidates":[{"content":{"role":"model","parts":[` + parts + `]},"finishReason":"` + reason + `"}]}`
}

func responsesEnd(kind, details string) string {
	return `{"type":"response.` + kind + `","response":{"status":"` + kind + `"` + details + `}}`
}

var stopWires = []stopWire{
	{provider: "openai", limit: `"max_tokens":%d`,
		ok:      sse(openAIDelta(`{"content":"hi"}`), openAIEnd("stop"), "[DONE]"),
		cut:     sse(openAIDelta(`{"content":"hi"}`), openAIEnd("length"), "[DONE]"),
		spent:   sse(openAIDelta(`{"reasoning_content":"hmm"}`), openAIEnd("length"), "[DONE]"),
		refused: sse(openAIDelta(`{"refusal":"I cannot "}`), openAIDelta(`{"refusal":"help"}`), openAIEnd("stop"), "[DONE]"),
		empty:   sse(openAIEnd("stop"), "[DONE]")},
	{provider: "codex", limit: `"max_output_tokens":%d`,
		ok: sse(`{"type":"response.output_text.delta","delta":"hi"}`, responsesEnd("completed", "")),
		cut: sse(`{"type":"response.output_text.delta","delta":"hi"}`,
			responsesEnd("incomplete", `,"incomplete_details":{"reason":"max_output_tokens"}`)),
		spent: sse(responsesEnd("incomplete", `,"incomplete_details":{"reason":"max_output_tokens"}`)),
		refused: sse(`{"type":"response.refusal.delta","delta":"I cannot help"}`,
			responsesEnd("completed", "")),
		empty: sse(responsesEnd("completed", ""))},
	{provider: "anthropic", limit: `"max_tokens":%d`,
		ok:      anthropicMessage([][]string{anthropicHi}, "end_turn", ""),
		cut:     anthropicMessage([][]string{anthropicHi}, "max_tokens", ""),
		spent:   anthropicMessage([][]string{anthropicThought}, "max_tokens", ""),
		refused: anthropicMessage(nil, "refusal", `,"stop_details":{"type":"refusal","explanation":"I cannot help"}`),
		empty:   anthropicMessage(nil, "end_turn", "")},
	{provider: "gemini", limit: `"maxOutputTokens":%d`,
		ok:      geminiAnswer(`{"text":"hi"}`, "STOP"),
		cut:     geminiAnswer(`{"text":"hi"}`, "MAX_TOKENS"),
		spent:   geminiAnswer(``, "MAX_TOKENS"),
		refused: geminiAnswer(``, "PROHIBITED_CONTENT"),
		empty:   geminiAnswer(``, "STOP")},
}

// TestEveryProviderSaysWhyItStopped: a cut, a refusal and an empty reply reached the caller as a
// finished one, and a run ended on them as done.
func TestEveryProviderSaysWhyItStopped(t *testing.T) {
	user := Message{Role: "user", Content: "go"}
	for _, w := range stopWires {
		t.Run(w.provider, func(t *testing.T) {
			client := func(recordings ...string) (*wire, *Client) {
				srv := newWire(t, recordings...)
				return srv, srv.client(t, w.provider, "claude-x")
			}
			_, c := client(w.ok)
			if r, err := ask(t, c, user); err != nil || r.Content != "hi" || r.FinishReason != StopEnd {
				t.Errorf("finished: %+v, %v", r, err)
			}
			_, c = client(w.cut)
			if r, err := ask(t, c, user); err != nil || r.Content != "hi" || r.FinishReason != StopLength {
				t.Errorf("cut: %+v, %v", r, err)
			}
			_, c = client(w.empty)
			if r, err := ask(t, c, user); err != nil || !r.Empty() || r.FinishReason != StopEnd {
				t.Errorf("empty: %+v, %v", r, err)
			}

			// A refusal is final: it is not asked again, streamed or not.
			srv, c := client(w.refused)
			_, err := ask(t, c, user)
			if !errors.Is(err, ErrRefused) || len(srv.bodies) != 1 {
				t.Errorf("refused: %v after %d requests", err, len(srv.bodies))
			}
			if want := map[string]string{"gemini": "PROHIBITED_CONTENT"}[w.provider]; !strings.Contains(err.Error(), want) {
				t.Errorf("the refusal must say %q: %v", want, err)
			}

			// A limit spent before the first word is raised, a bounded number of times.
			srv, c = client(w.spent, w.ok)
			if r, err := ask(t, c, user); err != nil || r.Content != "hi" || len(srv.bodies) != 2 {
				t.Fatalf("spent then finished: %+v, %v after %d requests", r, err, len(srv.bodies))
			}
			for i, limit := range []int{1000, 4000} {
				if want := fmt.Sprintf(w.limit, limit); !strings.Contains(srv.bodies[i], want) {
					t.Errorf("request %d lacks %s: %s", i, want, srv.bodies[i])
				}
			}
			srv, c = client(w.spent)
			if _, err := ask(t, c, user); !errors.Is(err, errNoRoom) || len(srv.bodies) != 1+maxRaises {
				t.Errorf("always spent: %v after %d requests", err, len(srv.bodies))
			}
		})
	}
}

// TestTextCallsReadTheStopReason: the calls that answer in text alone follow the same rules.
func TestTextCallsReadTheStopReason(t *testing.T) {
	user := []Message{{Role: "user", Content: "go"}}
	for _, w := range stopWires[1:] {
		srv := newWire(t, w.spent, w.ok)
		if got, err := srv.client(t, w.provider, "claude-x").Complete(context.Background(), user); err != nil ||
			got != "hi" || len(srv.bodies) != 2 {
			t.Errorf("%s: %q, %v after %d requests", w.provider, got, err, len(srv.bodies))
		}
		srv = newWire(t, w.refused)
		_, err := srv.client(t, w.provider, "claude-x").CompleteStream(context.Background(), user, func(string, bool) {})
		if !errors.Is(err, ErrRefused) || len(srv.bodies) != 1 {
			t.Errorf("%s refused: %v after %d requests", w.provider, err, len(srv.bodies))
		}
		srv = newWire(t, w.spent, w.ok)
		r, err := srv.client(t, w.provider, "claude-x").CompleteTools(context.Background(), user,
			[]Tool{NewTool("f", "", nil)})
		if err != nil || r.Content != "hi" || len(srv.bodies) != 2 {
			t.Errorf("%s with tools: %+v, %v after %d requests", w.provider, r, err, len(srv.bodies))
		}
		srv = newWire(t, w.empty)
		if _, err := srv.client(t, w.provider, "claude-x").Complete(context.Background(), user); err == nil {
			t.Errorf("%s: an empty text was taken for an answer", w.provider)
		}
		_, err = srv.client(t, w.provider, "claude-x").CompleteStream(context.Background(), user, func(string, bool) {})
		if err == nil {
			t.Errorf("%s: an empty stream was taken for an answer", w.provider)
		}
	}
}

// TestAStreamThatClosesEarlyWasCut: a body that ends with no finish_reason and no [DONE] is not an
// answer, and neither is one whose provider reports a failure in the middle.
func TestAStreamThatClosesEarlyWasCut(t *testing.T) {
	half := openAIDelta(`{"content":"half"}`)
	for recording, want := range map[string]string{
		sse(half): msgCut,
		sse(half, `{"error":{"message":"upstream died","code":502}}`): "HTTP 502",
		sse(half, `{"error":"no code"}`):                              "HTTP 500",
	} {
		r, err := ask(t, newWire(t, recording).client(t, "openai", "m"), Message{Role: "user", Content: "go"})
		if err == nil || !strings.Contains(err.Error(), want) || r.Content != "half" {
			t.Errorf("want %q: %+v, %v", want, r, err)
		}
	}
	// A stream with nothing in it is asked again like one that never opened.
	srv := newWire(t, "", stopWires[0].ok)
	if r, err := ask(t, srv.client(t, "openai", "m"), Message{Role: "user", Content: "go"}); err != nil ||
		r.Content != "hi" {
		t.Errorf("empty then finished: %+v, %v", r, err)
	}
	// One that finished before the usage it was asked for did arrive whole.
	s := &openAIStream{ctx: context.Background(), out: make(chan StreamChunk, 1), finished: true}
	s.end(io.EOF)
}

// TestAServerThatDoesNotStreamStillAnswers: some gateways ignore "stream": true and send the plain
// body. It was read as a stream with nothing in it, and so as an empty answer.
func TestAServerThatDoesNotStreamStillAnswers(t *testing.T) {
	user := Message{Role: "user", Content: "go"}
	body := `{"choices":[{"message":{"content":"hi",` +
		`"tool_calls":[{"id":"1","function":{"name":"f","arguments":"{}"}}]}}]}`
	r, err := ask(t, newWire(t, body).client(t, "openai", "m"), user)
	if err != nil || r.Content != "hi" || len(r.Calls) != 1 || r.FinishReason != StopTools {
		t.Errorf("reply = %+v, %v", r, err)
	}
	if _, err := ask(t, newWire(t, `{"choices":[`).client(t, "openai", "m"), user); err == nil {
		t.Error("half a body was taken for an answer")
	}
}

func TestAnUnknownStopReasonIsKept(t *testing.T) {
	if got := (Reply{}).stopped("MALFORMED_FUNCTION_CALL").FinishReason; got != "MALFORMED_FUNCTION_CALL" {
		t.Errorf("got %q", got)
	}
}

// TestTheLastCallOfACutReplyIsNotRun: arguments cut by the output limit can still be valid JSON (a
// provider that closes them), and half a file is not the file.
func TestTheLastCallOfACutReplyIsNotRun(t *testing.T) {
	w := newWire(t, sse(callDelta(0, "a", "write_file", `{"path":"whole"}`),
		callDelta(1, "b", "write_file", `{"path":"half"}`), openAIEnd("length")))
	r, err := ask(t, w.client(t, "openai", "m"), Message{Role: "user", Content: "go"})
	if err != nil || len(r.Calls) != 2 || argument(t, r.Calls[0], "path") != "whole" {
		t.Fatalf("reply = %+v, %v", r, err)
	}
	if err := r.Calls[1].Function.DecodeArguments(&map[string]any{}); !errors.Is(err, errCutCall) {
		t.Errorf("err = %v", err)
	}
}

func TestARefusalWithoutAnExplanation(t *testing.T) {
	if err := (Reply{FinishReason: StopRefused}).Failure(); err == nil || err.Error() != msgRefused {
		t.Errorf("err = %v", err)
	}
}

// A stream that fails after part of the reply was delivered says so, unless asking again cannot help.
func TestBrokeOff(t *testing.T) {
	for _, c := range []struct {
		name   string
		chunks []StreamChunk
		want   bool
	}{
		{"half way", []StreamChunk{{Event: StreamText, Text: "half"}, {Event: StreamError, Error: ErrCut}}, true},
		{"before it began", []StreamChunk{{Event: StreamError, Error: ErrCut}}, false},
		{"half way, over the request", []StreamChunk{{Event: StreamText, Text: "half"},
			{Event: StreamError, Error: &HTTPError{Code: 400}}}, false},
	} {
		cl := clientFor(t, "http://127.0.0.1:1", func(cfg *config.LLM) { cfg.MaxAttempts = 1 })
		cl.openStream = func(context.Context, []Message, []Tool) (<-chan StreamChunk, error) {
			ch := make(chan StreamChunk, len(c.chunks))
			for _, chunk := range c.chunks {
				ch <- chunk
			}
			close(ch)
			return ch, nil
		}
		var err error
		for chunk := range cl.CompleteToolsStream(context.Background(), nil, nil) {
			err = chunk.Error
		}
		if err == nil || BrokeOff(err) != c.want {
			t.Errorf("%s: %v broke off = %v", c.name, err, BrokeOff(err))
		}
	}
}
