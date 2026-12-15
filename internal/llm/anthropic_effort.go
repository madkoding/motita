package llm

import (
	"errors"
	"strings"
)

// REASONING ON ANTHROPIC'S MESSAGES API. llm.reasoning reached Claude only through the claude CLI
// (--effort); a key on the Messages API sent nothing, so the level a person picked in the model
// switcher never reached the model, and an Opus 5.5 ran at its own default, medium. The level now
// goes out as output_config.effort, and the models that think only when told to (Claude 4.6 to
// 4.8) get adaptive thinking on text turns.

// anthropicNoEffort are the model families that refuse output_config.effort. Anything newer takes
// it; a model this list misses is caught by the refusal in postAnthropic.
var anthropicNoEffort = []string{
	"claude-2", "claude-3", "claude-instant", "claude-haiku-4-5", "claude-sonnet-4-5",
	"claude-opus-4-0", "claude-opus-4-1", "claude-sonnet-4-0", "claude-opus-4-2025", "claude-sonnet-4-2025",
}

// anthropicThinksWhenTold are the families that run without thinking unless the request asks for
// it. The Claude 5 family thinks adaptively on its own.
var anthropicThinksWhenTold = []string{"claude-opus-4-6", "claude-opus-4-7", "claude-opus-4-8", "claude-sonnet-4-6"}

// hasPrefixIn reports whether the bare model name starts with one of prefixes.
func hasPrefixIn(model string, prefixes []string) bool {
	m := bareModel(model)
	for _, p := range prefixes {
		if strings.HasPrefix(m, p) {
			return true
		}
	}
	return false
}

// anthropicEffort is the effort to send, or "" for none: reasoning off, a model that refuses it,
// or a model that already refused it in this run.
func (c *Client) anthropicEffort() string {
	r := c.cfg.Reasoning
	if !r.Enabled || r.Level == "" || r.Level == "off" || c.noEffort.Load() {
		return ""
	}
	if !strings.HasPrefix(bareModel(c.cfg.Model), "claude-") || hasPrefixIn(c.cfg.Model, anthropicNoEffort) {
		return ""
	}
	return r.Level
}

// setAnthropicReasoning adds the effort, and on a text turn adaptive thinking for a model that does
// not think on its own. A tool turn gets no thinking switch: its replies drop the thinking blocks,
// and a model told to think wants them back on the next call.
func (c *Client) setAnthropicReasoning(body map[string]any, tools bool) {
	effort := c.anthropicEffort()
	if effort == "" {
		return
	}
	body["output_config"] = map[string]any{"effort": effort}
	if !tools && hasPrefixIn(c.cfg.Model, anthropicThinksWhenTold) {
		body["thinking"] = map[string]any{"type": "adaptive"}
	}
}

// refusedReasoning reports whether err is the API refusing the reasoning fields of body.
func refusedReasoning(body map[string]any, err error) bool {
	if _, has := body["output_config"]; !has {
		return false
	}
	var he *HTTPError
	if !errors.As(err, &he) || he.Code != 400 {
		return false
	}
	low := strings.ToLower(he.Body)
	return strings.Contains(low, "effort") || strings.Contains(low, "output_config") ||
		strings.Contains(low, "thinking")
}
