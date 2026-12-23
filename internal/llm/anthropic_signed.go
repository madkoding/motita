package llm

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
)

// SIGNED THINKING. A Claude model thinks before it calls a tool, and the API signs that thinking. Sent
// back as it was, with the results, the model goes on from it; without it, it starts over every round,
// and the models that keep their thinking need it whole: the same blocks, in the same order, with the
// same conversation before them. The thinking alone is not enough, since it can come between a text and
// a call, so the turn is kept as it was written.

// anthropicPart is one content block of a message and what has arrived of it: the text, the thinking,
// or the JSON of a call's input.
type anthropicPart struct {
	index int
	block anthropicContent
	body  strings.Builder
}

// call is the block as a tool call. Its input came in pieces, or whole in the block itself.
func (p *anthropicPart) call() ToolCall {
	args := json.RawMessage(p.body.String())
	if len(args) == 0 {
		args, _ = json.Marshal(p.block.Input)
	}
	return ToolCall{ID: p.block.ID, Type: "function", Function: FunctionCall{Name: p.block.Name, Arguments: args}}
}

// signedTurn is a message as it has to be sent back, or nil when it can go as plain text and calls:
// nothing in it is signed, or a thinking block was cut before its signature, which the API refuses.
func signedTurn(parts []*anthropicPart) []json.RawMessage {
	var blocks []map[string]any
	signed := false
	for _, p := range parts {
		switch p.block.Type {
		case "thinking":
			if p.block.Signature == "" {
				return nil
			}
			signed = true
			blocks = append(blocks, map[string]any{
				"type": "thinking", "thinking": p.body.String(), "signature": p.block.Signature,
			})
		case "redacted_thinking":
			signed = true
			blocks = append(blocks, map[string]any{"type": "redacted_thinking", "data": p.block.Data})
		case "tool_use":
			blocks = append(blocks, toolUse(p.call()))
		default:
			blocks = append(blocks, anthropicTextBlocks(Message{Content: p.body.String()})...)
		}
	}
	if !signed {
		return nil
	}
	turn := make([]json.RawMessage, len(blocks))
	for i, b := range blocks {
		turn[i], _ = json.Marshal(b)
	}
	return turn
}

// signedBlocks are the blocks of a signed turn, decoded anew for each request: a request adds its cache
// marks to them.
func signedBlocks(turn []json.RawMessage) []map[string]any {
	blocks := make([]map[string]any, len(turn))
	for i, raw := range turn {
		_ = json.Unmarshal(raw, &blocks[i])
	}
	return blocks
}

// toolUse is a tool call as a block of an assistant turn.
func toolUse(tc ToolCall) map[string]any {
	input := map[string]any{}
	_ = tc.Function.DecodeArguments(&input)
	return map[string]any{"type": "tool_use", "id": tc.ID, "name": tc.Function.Name, "input": input}
}

// isThought says whether a content block is the model's thinking.
func isThought(block map[string]any) bool {
	return block["type"] == "thinking" || block["type"] == "redacted_thinking"
}

// refusedThoughts reports whether err is the API refusing the thinking blocks that body carries: a
// gateway that does not know them, or a conversation that is no longer the one they were written in.
func refusedThoughts(body map[string]any, err error) bool {
	var he *HTTPError
	if !errors.As(err, &he) || he.Code != 400 {
		return false
	}
	low := strings.ToLower(he.Body)
	return (strings.Contains(low, "thinking") || strings.Contains(low, "bound to a different conversation")) &&
		slices.ContainsFunc(body["messages"].([]map[string]any), func(turn map[string]any) bool {
			return slices.ContainsFunc(turn["content"].([]map[string]any), isThought)
		})
}

// dropThoughts takes every thinking block out of a request. All of them or none: the API takes a
// conversation with no thinking in it, and refuses one with a part missing.
func dropThoughts(body map[string]any) {
	for _, turn := range body["messages"].([]map[string]any) {
		blocks := slices.DeleteFunc(turn["content"].([]map[string]any), isThought)
		if len(blocks) == 0 {
			blocks = append(blocks, map[string]any{"type": "text", "text": "(empty)"})
		}
		turn["content"] = blocks
	}
}
