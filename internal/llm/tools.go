package llm

import (
	"encoding/json"
	"fmt"
)

// Tool calling: the model asks for a function to be run instead of writing JSON in
// its text. It is the difference between a request and a protocol — a model given
// `tools` answers with structured calls, and a model given only a prompt answers with
// text that has to be parsed and guessed at.
//
// This is additive on purpose: Complete (the text path) is untouched, so the agent's
// task mode keeps working exactly as it does today, and only the interactive mode
// uses what is declared here.

// Tool describes one function the model may call.
type Tool struct {
	Type     string      `json:"type"`
	Function FunctionDef `json:"function"`
}

// FunctionDef is the schema of a callable function.
type FunctionDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

// ToolCall is one function the model asked for.
type ToolCall struct {
	ID       string       `json:"id"`
	Type     string       `json:"type"`
	Function FunctionCall `json:"function"`
	// signature is Gemini's thought signature for this call, which Gemini 3 wants
	// echoed back with it. It is never serialised: no other provider knows it.
	signature string
	// slot is the provider's number of this call within the reply, from 1; 0 when it gave none.
	// The fragments of parallel calls may arrive interleaved, and only the number tells them apart.
	slot int
}

// FunctionCall carries the name and the arguments of a call.
//
// Arguments is a json.RawMessage because providers disagree: the specification says a
// string containing JSON, and several gateways send an object instead. Decoding is
// the caller's job (see DecodeArguments), which is where that difference is handled
// once instead of everywhere.
type FunctionCall struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
	// cut marks a call the output limit cut (see Reply.stopped).
	cut bool
}

// Cut is the error a call cut by the output limit is answered with, nil for a whole one.
func (fc FunctionCall) Cut() error {
	if fc.cut {
		return errCutCall
	}
	return nil
}

// DecodeArguments decodes the arguments of a function call into dest.
//
// It accepts two shapes returned by different providers and gateways:
//   - a JSON string containing an object ("{\"a\":1}"), which is the OpenAI spec;
//   - a JSON object directly ({"arguments":{"a":1}}), which some gateways emit.
//
// The arguments of a call that was cut are refused: half a file is not the file.
func (fc FunctionCall) DecodeArguments(dest any) error {
	if err := fc.Cut(); err != nil {
		return err
	}
	if len(fc.Arguments) == 0 {
		return nil
	}

	trimmed := trimSpace(fc.Arguments)
	if len(trimmed) == 0 {
		return nil
	}
	if trimmed[0] == '"' {
		var str string
		if err := json.Unmarshal(trimmed, &str); err != nil {
			return fmt.Errorf("could not decode stringified arguments: %w", err)
		}
		trimmed = trimSpace(json.RawMessage(str))
	}
	if len(trimmed) == 0 {
		return nil
	}
	if err := json.Unmarshal(trimmed, dest); err != nil {
		return fmt.Errorf("could not decode arguments object: %w", err)
	}
	return nil
}

// trimSpace returns a trimmed copy of the raw message.
func trimSpace(r json.RawMessage) json.RawMessage {
	start := 0
	for ; start < len(r); start++ {
		if r[start] != ' ' && r[start] != '\t' && r[start] != '\n' && r[start] != '\r' {
			break
		}
	}
	end := len(r)
	for ; end > start; end-- {
		if r[end-1] != ' ' && r[end-1] != '\t' && r[end-1] != '\n' && r[end-1] != '\r' {
			break
		}
	}
	return r[start:end]
}

// Reply is what a model answered: either text, or calls, or both.
type Reply struct {
	// Content is the text of the answer, empty when the model only asked for calls.
	Content string
	// Calls are the functions the model wants run, in the order it asked for them.
	Calls []ToolCall
	// Thinking is the model's reasoning before the answer, when the provider sent it apart.
	Thinking string
	// Signed are the content blocks of the turn in the order the model wrote them, when its thinking
	// is among them, signed: sent back whole, they let the model go on from that thinking after its
	// tools ran. Anthropic only.
	Signed []json.RawMessage
	// FinishReason is why the model stopped.
	FinishReason StopReason
	// Refusal is the provider's explanation of a refusal, when it gave one.
	Refusal string
	// Usage is what the call consumed, as the provider reported it; zero when it reported
	// nothing. The same figure is recorded in the Meter of the call's context (WithMeter).
	Usage Usage
}

// WantsTools reports whether the model is waiting for function results.
func (r Reply) WantsTools() bool { return len(r.Calls) > 0 }

// StreamEvent describes one chunk from a streaming completion.
type StreamEvent int

const (
	StreamText StreamEvent = iota
	StreamToolCall
	StreamError
	StreamDone
	// StreamThinking carries the model's own reasoning tokens, for a provider that streams
	// them apart from the answer (reasoning_content, reasoning). They are shown to the user
	// while the answer is being written, and are never part of the answer.
	StreamThinking
)

// StreamChunk is one piece of a streaming response. It carries either a text
// fragment, a tool call, an error, or a done signal.
type StreamChunk struct {
	Event StreamEvent
	Text  string    // for StreamText
	Call  *ToolCall // for StreamToolCall (may be partial/accumulated)
	Error error     // for StreamError
	Reply Reply     // final accumulated reply on StreamDone
}

func (sc StreamChunk) String() string {
	switch sc.Event {
	case StreamText:
		return sc.Text
	case StreamToolCall:
		if sc.Call != nil {
			return fmt.Sprintf("[tool call: %s]", sc.Call.Function.Name)
		}
		return "[tool call]"
	case StreamError:
		return fmt.Sprintf("[error: %v]", sc.Error)
	default:
		return ""
	}
}

// NewTool is a small helper for building the tool list.
func NewTool(name, description string, parameters map[string]any) Tool {
	return Tool{
		Type: "function",
		Function: FunctionDef{
			Name:        name,
			Description: description,
			Parameters:  parameters,
		},
	}
}

// ObjectSchema builds the JSON Schema of a function that takes the given properties.
// It exists so the tool definitions in the code read as data, not as nested maps.
//
// required names the properties that must be present; the rest are optional.
func ObjectSchema(properties map[string]any, required ...string) map[string]any {
	schema := map[string]any{
		"type":       "object",
		"properties": properties,
	}
	if len(required) > 0 {
		schema["required"] = required
	}
	return schema
}

// StringProperty describes a property of type string.
func StringProperty(description string) map[string]any {
	return map[string]any{"type": "string", "description": description}
}

// IntegerProperty describes a property of type integer.
func IntegerProperty(description string) map[string]any {
	return map[string]any{"type": "integer", "description": description}
}
