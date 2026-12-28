package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/madkoding/motita/internal/config"
)

// isReasoningModel reports whether an OpenAI model id is one of the reasoning
// families (o1, o3, o4, gpt-5 and its codex variants). They refuse what the older
// chat models took: `max_tokens` (it is `max_completion_tokens`) and any
// temperature other than the default.
func isReasoningModel(model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	if i := strings.LastIndex(m, "/"); i >= 0 {
		m = m[i+1:] // "openai/gpt-5" on a gateway
	}
	for _, p := range []string{"o1", "o3", "o4", "gpt-5"} {
		if m == p || strings.HasPrefix(m, p+"-") || strings.HasPrefix(m, p+".") {
			return true
		}
	}
	return false
}

// isOfficialOpenAI reports whether a base URL is OpenAI's own API, which
// deprecated `max_tokens` for every model.
func isOfficialOpenAI(base string) bool {
	u, err := url.Parse(base)
	return err == nil && strings.EqualFold(u.Hostname(), "api.openai.com")
}

// openAIBody builds a /chat/completions request with the parameters the target
// actually accepts. Sending `max_tokens` and a temperature to a reasoning model
// is a 400 ("Unsupported parameter"), which used to make every o-series and
// gpt-5 model unusable through the openai provider.
func (c *Client) openAIBody(messages []Message, tools []Tool) map[string]any {
	body := map[string]any{
		"model":    c.cfg.Model,
		"messages": c.cachedOpenAIMessages(messages),
	}
	c.addCacheKey(body, messages)
	if len(tools) > 0 {
		body["tools"] = tools
	}
	reasoning := isReasoningModel(c.cfg.Model)
	if c.cfg.MaxTokens > 0 {
		if reasoning || isOfficialOpenAI(c.baseURL(DefaultBaseURL(c.cfg.Provider))) {
			body["max_completion_tokens"] = c.cfg.MaxTokens
		} else {
			body["max_tokens"] = c.cfg.MaxTokens
		}
	}
	if !reasoning || (strings.EqualFold(c.cfg.Provider, config.ProviderCustom) && c.cfg.Temperature != nil) {
		// A custom model's temperature was asked for by name: it is sent whatever the id looks like.
		s := c.sampling()
		body["temperature"] = *s.Temperature
		c.addOpenAISampling(body, s)
	}
	if c.cfg.Reasoning.Enabled && c.cfg.Reasoning.Level != "off" && c.cfg.Reasoning.Level != "" {
		// OpenAI's own chat models reject reasoning_effort; every other host (Ollama,
		// DeepSeek, OpenRouter, Copilot, Qwen) either uses it or ignores it.
		if reasoning || !isOfficialOpenAI(c.baseURL(DefaultBaseURL(c.cfg.Provider))) {
			body["reasoning_effort"] = c.effort()
		}
	} else if isDeepSeekModel(c.cfg.Model) && !c.noThinkingOff.Load() {
		c.thinkingOff(body)
	}
	return body
}

// isDeepSeekModel reports whether a model id is one of DeepSeek's, on any host ("deepseek-v4.1-flash",
// "deepseek-ai/DeepSeek-V4.1-Flash", "deepseek-chat").
func isDeepSeekModel(model string) bool {
	return strings.Contains(bareModel(model), "deepseek")
}

// isDeepSeekAPI reports whether a base URL is DeepSeek's own API.
func isDeepSeekAPI(base string) bool {
	u, err := url.Parse(base)
	return err == nil && strings.EqualFold(u.Hostname(), "api.deepseek.com")
}

// effort is the reasoning_effort sent for the configured level. DeepSeek's levels are low, high and
// max: its own API reads medium as high, and the servers that host its open weights (vLLM) refuse
// medium outright, so a DeepSeek model is asked for high by name.
func (c *Client) effort() string {
	level := c.level()
	if !isDeepSeekModel(c.cfg.Model) {
		return level
	}
	switch level {
	case "medium":
		return levelHigh
	case levelTop:
		return "max"
	default:
		return level
	}
}

// thinkingOff tells a DeepSeek model not to think. Its V4 models think by default, at high effort,
// when the request says nothing: reasoning "off" used to send nothing, so every call that was
// meant to be quick (the criteria audit, the summary, the turn's kind) waited for a full chain of
// thought it never used. DeepSeek's own API turns thinking off with its thinking field; the other
// hosts (Ollama, vLLM, OpenRouter) read reasoning_effort "none".
func (c *Client) thinkingOff(body map[string]any) {
	if isDeepSeekAPI(c.baseURL(DefaultBaseURL(c.cfg.Provider))) {
		body["thinking"] = map[string]any{"type": "disabled"}
		return
	}
	body["reasoning_effort"] = "none"
}

// refusedThinkingOff reports whether a refusal is about the field that turned thinking off (see
// thinkingOff), and if so stops sending it: data is then asked once more without it, and the model
// thinks as its host decides.
func (c *Client) refusedThinkingOff(data *[]byte, status int, answer []byte) bool {
	if status != http.StatusBadRequest {
		return false
	}
	var body map[string]any
	if json.Unmarshal(*data, &body) != nil {
		return false
	}
	_, thinking := body["thinking"]
	none := body["reasoning_effort"] == "none"
	lower := bytes.ToLower(answer)
	if !thinking && !none || !bytes.Contains(lower, []byte("thinking")) && !bytes.Contains(lower, []byte("reasoning")) {
		return false
	}
	delete(body, "thinking")
	if none {
		delete(body, "reasoning_effort")
	}
	stripped, _ := json.Marshal(body)
	*data = stripped
	c.noThinkingOff.Store(true)
	c.log.Warn("the provider refused the field that turns thinking off; asking again without it",
		"model", c.cfg.Model)
	return true
}

// addResponseFormat asks a /chat/completions server for a reply that follows the schema of ctx,
// when there is one (schemaFor). strict is off: OpenAI's strict mode refuses a schema whose
// objects do not list every property as required, and final_action is optional.
func (c *Client) addResponseFormat(ctx context.Context, body map[string]any, tools []Tool) {
	if schema := c.schemaFor(ctx, tools); schema != nil {
		body["response_format"] = map[string]any{
			"type":        "json_schema",
			"json_schema": map[string]any{"name": "reply", "schema": schema, "strict": false},
		}
	}
}

// maxBudgetTokens caps how far an answer cut off by the token budget is retried with a larger one.
const maxBudgetTokens = 65536

// raiseBudget multiplies the output-token limit of a request body by four, up to
// maxBudgetTokens, and reports whether it changed anything.
//
// It exists for reasoning models: their hidden thinking is billed against the same limit as
// the answer, so a modest max_tokens can be spent entirely on thinking and leave 0 bytes of
// text (finish_reason="length"). Repeating that request unchanged truncates again.
func raiseBudget(body map[string]any, learnedCap int) bool {
	for _, key := range []string{"max_completion_tokens", "max_tokens", "max_output_tokens", "maxOutputTokens"} {
		cur, ok := body[key].(int)
		ceiling := maxBudgetTokens
		if learnedCap > 0 {
			ceiling = min(ceiling, learnedCap)
		}
		if !ok || cur >= ceiling {
			continue
		}
		body[key] = min(cur*4, ceiling)
		return true
	}
	return false
}

// openAIChoice posts a /chat/completions request and returns its first choice.
//
// An answer that is empty because the token budget ran out is asked again with a larger
// budget (see raiseBudget) before it is reported as a failure.
func (c *Client) openAIChoice(
	ctx context.Context, messages []Message, tools []Tool,
) (openAIChoice, *openAIUsage, error) {
	body := c.openAIBody(messages, tools)
	c.addResponseFormat(ctx, body, tools)
	c.giveRoom(ctx, body)
	for {
		data, err := c.post(ctx, "/chat/completions", body)
		if err != nil {
			return openAIChoice{}, nil, err
		}
		var resp openAIResponse
		if err := json.Unmarshal(data, &resp); err != nil {
			return openAIChoice{}, nil, fmt.Errorf("unreadable OpenAI response: %w", err)
		}
		// Recorded before anything is judged: a reply that is then refused was still billed.
		recordUsage(ctx, c.source(), resp.Usage.usage())
		if resp.Error != nil && resp.Error.Message != "" {
			return openAIChoice{}, nil, &HTTPError{Code: 400, Body: resp.Error.Message}
		}
		if len(resp.Choices) == 0 {
			return openAIChoice{}, nil, errors.New("OpenAI returned empty choices")
		}
		choice := resp.Choices[0]
		if choice.FinishReason == "length" && strings.TrimSpace(choice.Message.Content) == "" &&
			len(choice.Message.ToolCalls) == 0 && raiseBudget(body, int(c.outputCap.Load())) {
			c.log.Warn("the answer was cut off before any text; asking again with a larger token budget")
			continue
		}
		return choice, resp.Usage, nil
	}
}

// geminiPath is the generateContent path of the configured model. The model id
// may be written with or without the "models/" prefix the API lists it with.
func (c *Client) geminiPath() string {
	model := strings.TrimPrefix(strings.TrimSpace(c.cfg.Model), "models/")
	return "/v1beta/models/" + url.PathEscape(model) + ":generateContent"
}

// toolSchema returns a tool's parameters as a complete JSON Schema object.
//
// Parameters already IS the schema ({"type":"object","properties":...,
// "required":[...]}, see ObjectSchema). The Anthropic and Gemini paths used to
// wrap it again as the "properties" of a new object, so every tool was declared
// with three parameters literally named "type", "properties" and "required" —
// which both APIs reject, and which made tool calling unusable on them.
func toolSchema(t Tool) map[string]any {
	p := t.Function.Parameters
	if p == nil {
		return map[string]any{"type": "object", "properties": map[string]any{}}
	}
	if _, ok := p["type"]; ok {
		return p
	}
	// A bare map of properties, as some callers write it.
	return map[string]any{"type": "object", "properties": p}
}
