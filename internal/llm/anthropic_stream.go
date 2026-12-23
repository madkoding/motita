package llm

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
)

// THE MESSAGES API, STREAMED. Every call used to ask for the whole message at once, which llm.timeout
// bounds as a whole: an answer that took longer than that, a long file or a hard thought, could never
// arrive, and each try was cut at the same point. A stream is bounded by its silences instead, and the
// API sends events all along, while the model thinks too.

// anthropicEvent is one server-sent event of a message.
type anthropicEvent struct {
	Type    string `json:"type"`
	Index   int    `json:"index"`
	Message struct {
		Usage *anthropicUsage `json:"usage"`
	} `json:"message"`
	ContentBlock anthropicContent `json:"content_block"`
	Delta        struct {
		Text        string `json:"text"`
		Thinking    string `json:"thinking"`
		PartialJSON string `json:"partial_json"`
		anthropicStop
	} `json:"delta"`
	Usage *anthropicUsage `json:"usage"`
	Error json.RawMessage `json:"error"`
}

// anthropicStream reads a message into chunks for the caller.
type anthropicStream struct {
	ctx   context.Context
	src   usageSource
	out   chan<- StreamChunk
	acc   StreamResult
	usage anthropicUsage
	stop  anthropicStop
	// calls are the message's tool_use blocks, whose input arrives in pieces.
	calls []anthropicCall
}

// anthropicCall is a tool_use block and the JSON text of its input so far.
type anthropicCall struct {
	index int
	block anthropicContent
	input strings.Builder
}

// callAnthropicStream opens a message as a stream.
func (c *Client) callAnthropicStream(
	ctx context.Context, messages []Message, tools []Tool,
) (<-chan StreamChunk, error) {
	resp, err := c.postAnthropic(ctx, c.anthropicBody(ctx, messages, tools))
	if err != nil {
		return nil, err
	}
	out := make(chan StreamChunk, 8)
	go func() {
		defer close(out)
		defer resp.Body.Close()
		s := &anthropicStream{ctx: ctx, src: c.source(), out: out}
		s.read(bufio.NewReader(resp.Body))
	}()
	return out, nil
}

// read forwards the message until it ends.
func (s *anthropicStream) read(reader *bufio.Reader) {
	if first, _ := reader.Peek(1); string(first) == "{" {
		s.whole(reader)
		return
	}
	for {
		line, err := readStreamLine(reader)
		if err != nil {
			s.end(err)
			return
		}
		var ev anthropicEvent
		if payload, ok := ssePayload(line); !ok || json.Unmarshal(payload, &ev) != nil {
			continue
		}
		if s.handle(ev) {
			return
		}
	}
}

// whole reads the plain JSON message of a gateway that ignores "stream": true.
func (s *anthropicStream) whole(body io.Reader) {
	var resp anthropicResponse
	if err := json.NewDecoder(body).Decode(&resp); err != nil {
		s.fail(fmt.Errorf("unreadable Anthropic response: %w", err))
		return
	}
	if len(resp.Error) > 0 {
		s.fail(streamedError(resp.Error))
		return
	}
	for i, block := range resp.Content {
		s.open(i, block)
	}
	s.count(resp.Usage)
	s.stop = resp.anthropicStop
	s.done()
}

// handle reads one event, and reports whether it ended the stream. An event this client does not know
// is skipped, as the API asks.
func (s *anthropicStream) handle(ev anthropicEvent) bool {
	switch ev.Type {
	case "message_start":
		s.count(ev.Message.Usage)
	case "content_block_start":
		s.open(ev.Index, ev.ContentBlock)
	case "content_block_delta":
		s.add(ev)
	case "message_delta":
		s.count(ev.Usage)
		if ev.Delta.StopReason != "" {
			s.stop = ev.Delta.anthropicStop
		}
	case "message_stop":
		s.done()
		return true
	case "error":
		s.fail(streamedError(ev.Error))
		return true
	default:
		// ping, content_block_stop and whatever comes later.
	}
	return false
}

// open starts a content block; the text of one that arrives whole is in it already.
func (s *anthropicStream) open(index int, block anthropicContent) {
	if block.Type == "tool_use" {
		s.calls = append(s.calls, anthropicCall{index: index, block: block})
		return
	}
	s.say(StreamThinking, block.Thinking)
	s.say(StreamText, block.Text)
}

// add continues a content block.
func (s *anthropicStream) add(ev anthropicEvent) {
	s.say(StreamThinking, ev.Delta.Thinking)
	s.say(StreamText, ev.Delta.Text)
	at := slices.IndexFunc(s.calls, func(call anthropicCall) bool { return call.index == ev.Index })
	if at >= 0 {
		s.calls[at].input.WriteString(ev.Delta.PartialJSON)
	}
}

// say forwards a piece of text or of thinking, and adds it to the reply.
func (s *anthropicStream) say(event StreamEvent, text string) {
	if text == "" {
		return
	}
	s.tell(StreamChunk{Event: event, Text: text})
}

// tell forwards a chunk and adds it to the reply.
func (s *anthropicStream) tell(chunk StreamChunk) {
	s.out <- chunk
	s.acc.Handle(chunk)
}

// count keeps what the message consumed. The counts of a later event are of the whole message so far,
// and it may leave out the ones that did not change.
func (s *anthropicStream) count(u *anthropicUsage) {
	if u == nil {
		return
	}
	s.usage.InputTokens = max(s.usage.InputTokens, u.InputTokens)
	s.usage.OutputTokens = max(s.usage.OutputTokens, u.OutputTokens)
	s.usage.CacheReadInputTokens = max(s.usage.CacheReadInputTokens, u.CacheReadInputTokens)
	s.usage.CacheCreationInputTokens = max(s.usage.CacheCreationInputTokens, u.CacheCreationInputTokens)
}

// end closes the stream on a read error. Once the message has said why it stopped, only the closing
// event is missing.
func (s *anthropicStream) end(err error) {
	switch {
	case s.stop.StopReason != "":
		s.done()
	case err == io.EOF:
		s.fail(ErrCut)
	default:
		s.fail(err)
	}
}

func (s *anthropicStream) fail(err error) { s.out <- StreamChunk{Event: StreamError, Error: err} }

// done sends the calls, whose input is whole only now, and the reply.
func (s *anthropicStream) done() {
	for i := range s.calls {
		call := s.calls[i].call()
		s.tell(StreamChunk{Event: StreamToolCall, Call: &call})
	}
	reply := s.acc.FinalReply()
	reply.Usage = s.usage.usage()
	reply.Refusal = s.stop.StopDetails.Explanation
	recordUsage(s.ctx, s.src, reply.Usage)
	s.out <- StreamChunk{Event: StreamDone, Reply: reply.stopped(s.stop.StopReason)}
}

// call is the block as a tool call. Its input came in pieces, or whole in the block itself.
func (a *anthropicCall) call() ToolCall {
	args := json.RawMessage(a.input.String())
	if len(args) == 0 {
		args, _ = json.Marshal(a.block.Input)
	}
	return ToolCall{ID: a.block.ID, Type: "function", Function: FunctionCall{Name: a.block.Name, Arguments: args}}
}

// anthropicReply makes one call and reads its stream to the end.
func (c *Client) anthropicReply(ctx context.Context, messages []Message, tools []Tool) (Reply, error) {
	chunks, err := c.callAnthropicStream(ctx, messages, tools)
	if err != nil {
		return Reply{}, err
	}
	var last StreamChunk
	for chunk := range chunks {
		last = chunk
	}
	return last.Reply, last.Error
}

// callAnthropic is a text-only call, which must answer with text.
func (c *Client) callAnthropic(ctx context.Context, messages []Message) (string, error) {
	reply, err := c.anthropicReply(ctx, messages, nil)
	if err == nil {
		err = reply.Failure()
	}
	if err == nil && reply.Content == "" {
		err = errors.New("anthropic returned a response with no text")
	}
	return reply.Content, err
}
