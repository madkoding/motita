package llm

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
)

// anthropicResponse is a whole message.
type anthropicResponse struct {
	Content []anthropicContent `json:"content"`
	Usage   *anthropicUsage    `json:"usage"`
	Error   json.RawMessage    `json:"error"`
	anthropicStop
}

// anthropicStop says why a message ended, and explains a refusal.
type anthropicStop struct {
	StopReason  string `json:"stop_reason"`
	StopDetails struct {
		Explanation string `json:"explanation"`
	} `json:"stop_details"`
}

// anthropicContent is one content block of an Anthropic answer.
type anthropicContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
	// Thinking is what a thinking block says, when the API shows it.
	Thinking string `json:"thinking"`
	// Signature vouches for a thinking block, and Data is a whole one the API does not show.
	Signature string `json:"signature"`
	Data      string `json:"data"`
	ID        string `json:"id"`
	Name      string `json:"name"`
	// Input is the Anthropic function arguments object.
	Input map[string]any `json:"input"`
}

// joinSystem adds one more system message to the system prompt, a blank line apart.
// A blank message adds nothing: the API refuses empty text blocks, system prompt included.
func joinSystem(system, content string) string {
	if strings.TrimSpace(content) == "" {
		return system
	}
	if system != "" {
		system += "\n\n"
	}
	return system + content
}

// anthropicTextConversation converts a text-only conversation for the Messages API. Anthropic
// receives the system prompt separately and does not accept the "system" role inside the list.
func anthropicTextConversation(messages []Message) (string, []map[string]any) {
	var system string
	conversation := make([]map[string]any, 0, len(messages))
	for _, m := range messages {
		if m.Role == "system" {
			system = joinSystem(system, m.Content)
			continue
		}
		role := m.Role
		if role != "assistant" {
			role = "user"
		}
		blocks := anthropicBlocks(Message{Content: m.Content, Images: m.Images, Stable: m.Stable, RunStable: m.RunStable})
		conversation = append(conversation, map[string]any{"role": role, "content": blocks})
	}
	return system, conversation
}

// acceptsTemperature reports whether an Anthropic model still takes `temperature`. Current
// models (Claude 4 and later, including the Claude 5 family) answer HTTP 400 "`temperature`
// is deprecated for this model", so it is only sent to the legacy Claude 2 and 3 families;
// top_p and top_k are never sent.
func acceptsTemperature(model string) bool {
	m := bareModel(model) // "anthropic/claude-3-haiku" on a gateway
	for _, p := range []string{"claude-2", "claude-3", "claude-instant"} {
		if strings.HasPrefix(m, p) {
			return true
		}
	}
	return false
}

// defaultTemperature is what OpenAI-style and Gemini requests use when none is configured.
const defaultTemperature = 0.2

// setAnthropicSampling adds the temperature when the user set one, or when the model is a
// legacy one that still takes it. Otherwise the API default applies.
func (c *Client) setAnthropicSampling(body map[string]any) {
	switch {
	case c.noTemperature.Load():
		// The model already refused it.
	case c.cfg.Temperature != nil:
		body["temperature"] = *c.cfg.Temperature
	case acceptsTemperature(c.cfg.Model):
		body["temperature"] = defaultTemperature
	default:
		// A current model: the API default applies.
	}
}

// anthropicBody is the request of one message. A conversation without tools is sent as text alone.
func (c *Client) anthropicBody(ctx context.Context, messages []Message, tools []Tool) map[string]any {
	body := map[string]any{"model": c.cfg.Model, "max_tokens": maxInt(c.cfg.MaxTokens, 1), "stream": true}
	system, conversation := "", []map[string]any(nil)
	if len(tools) == 0 {
		system, conversation = anthropicTextConversation(messages)
	} else {
		system, conversation = toAnthropicMessages(messages)
		cacheConversation(conversation)
		body["tools"] = toAnthropicTools(tools)
	}
	body["messages"] = conversation
	if system != "" {
		body["system"] = system
	}
	c.setAnthropicSampling(body)
	c.setAnthropicReasoning(body)
	c.placeCacheMarks(body, messages)
	c.giveRoom(ctx, body)
	return body
}

// postAnthropic opens the stream of a Messages request. If the API refuses the temperature for this
// model (HTTP 400 naming it), the request is repeated once without it, so a model released after
// acceptsTemperature was written still works.
func (c *Client) postAnthropic(ctx context.Context, body map[string]any) (*http.Response, error) {
	post := func() (*http.Response, error) {
		resp, _, err := c.send(ctx, "/v1/messages", body, true)
		return resp, err
	}
	resp, err := post()
	if refusedThoughts(body, err) {
		c.log.Warn("the API refuses the model's own thinking back; asking again without it", "error", err)
		dropThoughts(body)
		resp, err = post()
	}
	if refusedReasoning(body, err) {
		c.log.Warn("the model refuses the reasoning level; asking again without it and not sending it again",
			"model", c.cfg.Model)
		c.noEffort.Store(true)
		delete(body, "output_config")
		delete(body, "thinking")
		resp, err = post()
	}
	var he *HTTPError
	if _, has := body["temperature"]; has && errors.As(err, &he) && he.Code == 400 &&
		strings.Contains(he.Body, "temperature") {
		c.log.Warn("the model refuses temperature; asking again without it and not sending it again"+
			" (remove llm.temperature from the configuration)", "model", c.cfg.Model)
		c.noTemperature.Store(true)
		delete(body, "temperature")
		return post()
	}
	return resp, err
}

func toAnthropicTools(tools []Tool) []map[string]any {
	out := make([]map[string]any, 0, len(tools))
	for _, t := range tools {
		out = append(out, map[string]any{
			"name":         t.Function.Name,
			"description":  t.Function.Description,
			"input_schema": toolSchema(t),
		})
	}
	return out
}

// toAnthropicMessages converts the conversation for the Messages API with tools.
//
// Three rules of that API shape it, and each one used to be broken:
//   - a tool result is a tool_result block in a USER turn, and nothing else: the
//     result text was also sent as a text block before it, and Anthropic refuses a
//     user turn whose text precedes its tool_result blocks;
//   - every tool_use must be answered in the very next turn, so the results of
//     parallel calls are merged into ONE user turn (consecutive turns of the same
//     role are merged in general);
//   - a tool_use input is an object, and a text block is never empty.
func toAnthropicMessages(messages []Message) (string, []map[string]any) {
	var system string
	var conversation []map[string]any
	for _, m := range messages {
		if m.Role == "system" {
			system = joinSystem(system, m.Content)
			continue
		}
		role := "user"
		if m.Role == "assistant" {
			role = "assistant"
		}
		blocks := anthropicBlocks(m)
		if n := len(conversation); n > 0 && conversation[n-1]["role"] == role {
			prev := conversation[n-1]["content"].([]map[string]any)
			conversation[n-1]["content"] = append(prev, blocks...)
			continue
		}
		conversation = append(conversation, map[string]any{"role": role, "content": blocks})
	}
	return system, conversation
}

// anthropicBlocks are the content blocks of one turn: a tool result, or the turn's text and tool
// calls. A turn with neither gets a placeholder, because a turn is never empty.
func anthropicBlocks(m Message) []map[string]any {
	var blocks []map[string]any
	if m.Role == "tool" || m.ToolCallID != "" {
		blocks = append(blocks, map[string]any{
			"type":        "tool_result",
			"tool_use_id": m.ToolCallID,
			"content":     nonEmpty(m.Content),
		})
	} else if len(m.Signed) > 0 {
		blocks = signedBlocks(m.Signed)
	} else {
		blocks = anthropicTurnBlocks(m)
	}
	if len(blocks) == 0 {
		blocks = append(blocks, map[string]any{"type": "text", "text": "(empty)"})
	}
	return blocks
}

// anthropicTurnBlocks are a turn's text block, when it has text, and one tool_use per call.
func anthropicTurnBlocks(m Message) []map[string]any {
	blocks := anthropicTextBlocks(m)
	blocks = append(blocks, anthropicImages(m.Images)...)
	for _, tc := range m.ToolCalls {
		blocks = append(blocks, toolUse(tc))
	}
	return blocks
}

// nonEmpty keeps a block's text from being empty, which the Messages API refuses.
func nonEmpty(s string) string {
	if strings.TrimSpace(s) == "" {
		return "(no output)"
	}
	return s
}
