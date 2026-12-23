package llm

import (
	"bytes"
	"encoding/json"
	"strings"
)

// StreamResult collects the pieces of a streaming reply.
type StreamResult struct {
	Content  strings.Builder
	Thinking strings.Builder
	calls    []callPieces
	// end is the reply the provider closed the stream with, for what only its end says.
	end Reply
}

// callPieces is one tool call while its fragments arrive.
type callPieces struct {
	call ToolCall
	// text is the arguments received so far, as the JSON text they spell out.
	text []byte
	// quoted is set when the provider sent them inside JSON strings (the specification's shape),
	// so they are given back the same way.
	quoted bool
}

// Handle adds a chunk to the accumulator and returns true when the stream ended.
func (sr *StreamResult) Handle(chunk StreamChunk) bool {
	switch chunk.Event {
	case StreamDone:
		sr.end = chunk.Reply
		return true
	case StreamError:
		return true
	case StreamText:
		sr.Content.WriteString(chunk.Text)
	case StreamThinking:
		// Kept apart from the answer: it is never part of what the reply says.
		sr.Thinking.WriteString(chunk.Text)
	case StreamToolCall:
		if chunk.Call != nil {
			sr.handleCall(chunk.Call)
		}
	}
	return false
}

// handleCall adds one tool-call fragment to the reply: a new call, or a piece of one it has.
//
// The first fragment of a call carries its id, its name and the start of the arguments; a
// continuation carries more arguments and, by the specification, the call's index and nothing
// else. Gateways differ: some repeat the id or the name on every fragment, some send no index, and
// some number every call 0. So an id decides first, then the index, and a fragment with neither
// continues the last call.
func (sr *StreamResult) handleCall(c *ToolCall) {
	i := sr.find(c)
	if i < 0 {
		sr.calls = append(sr.calls, callPieces{call: *c})
		i = len(sr.calls) - 1
	}
	sr.calls[i].add(c)
}

// find is the call fragment c belongs to, or -1 when it starts a new one.
func (sr *StreamResult) find(c *ToolCall) int {
	for i := len(sr.calls) - 1; i >= 0; i-- {
		have := sr.calls[i].call
		if c.ID != "" && have.ID == c.ID || c.ID == "" && have.slot == c.slot {
			return i
		}
	}
	if c.ID != "" || c.slot > 0 {
		return -1
	}
	return len(sr.calls) - 1
}

// add merges a fragment into the call: what it names replaces what was known, and its arguments
// continue the ones received, unless the fragment restates the call.
func (p *callPieces) add(c *ToolCall) {
	if c.Type != "" {
		p.call.Type = c.Type
	}
	if c.Function.Name != "" {
		p.call.Function.Name = c.Function.Name
	}
	piece, quoted := argumentsPiece(c.Function.Arguments)
	if len(piece) == 0 {
		return
	}
	if c.ID != "" && restates(p.text, piece) {
		p.text = nil
	}
	p.text = append(p.text, piece...)
	p.quoted = p.quoted || quoted
}

// restates reports whether a fragment that repeats the call's id brings its arguments whole again,
// rather than one more piece of them: the ones received are complete, or the fragment starts with
// them. Joining those would put two JSON documents back to back.
func restates(have, piece []byte) bool {
	return bytes.HasPrefix(piece, have) || bytes.HasSuffix(have, []byte("}")) && json.Valid(have)
}

// argumentsPiece is the text a fragment's arguments spell out, and whether it came inside a JSON
// string. A gateway that sends the object itself gives its text as it is.
func argumentsPiece(raw json.RawMessage) ([]byte, bool) {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || string(t) == "null" {
		return nil, false
	}
	var s string
	if t[0] == '"' && json.Unmarshal(t, &s) == nil {
		return []byte(s), true
	}
	return raw, false
}

// done is the finished call.
func (p callPieces) done() ToolCall {
	call := p.call
	call.Function.Arguments = p.text
	if p.quoted {
		call.Function.Arguments, _ = json.Marshal(string(p.text))
	}
	return call
}

// FinalReply builds the accumulated Reply from the stream.
func (sr *StreamResult) FinalReply() Reply {
	var calls []ToolCall
	for _, p := range sr.calls {
		calls = append(calls, p.done())
	}
	r := Reply{Content: sr.Content.String(), Thinking: sr.Thinking.String(), Calls: calls,
		Refusal: sr.end.Refusal, Usage: sr.end.Usage, Signed: sr.end.Signed}
	return r.stopped(string(sr.end.FinishReason))
}

// sendableArguments are a call's arguments as the JSON text a request can carry back. Arguments that
// are not JSON (a reply cut in the middle of them) go as an empty object: the provider would refuse
// the whole request otherwise, and the call's result already says they could not be read.
func sendableArguments(raw json.RawMessage) string {
	if s := argumentsString(raw); json.Valid([]byte(s)) {
		return s
	}
	return "{}"
}

// sendableCalls are the calls of an earlier turn with their arguments as a JSON string, the shape
// /chat/completions specifies.
func sendableCalls(calls []ToolCall) []ToolCall {
	var out []ToolCall
	for _, c := range calls {
		c.Function.Arguments, _ = json.Marshal(sendableArguments(c.Function.Arguments))
		out = append(out, c)
	}
	return out
}
