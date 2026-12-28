package llm

import (
	"bytes"
	"encoding/json"
	"net/http"
)

// THE LEVEL ABOVE HIGH. A session picks off, low, medium or high, which every provider takes. A
// turn with ultracode on whose level is high asks for the one above it, as `claude --effort
// ultracode` does, and only some models have it: a provider that refuses it is asked again at high,
// and at high from then on, so the turn never fails for having asked for more.

const (
	levelHigh = "high"
	levelTop  = "xhigh"
)

// Raised is the client a turn with ultracode on runs with: this one at the level above high. A
// session that chose a lower level, or none, keeps it, and so does a client that cannot be built
// again.
func (c *Client) Raised() *Client {
	if c == nil || !c.cfg.Reasoning.Enabled || c.cfg.Reasoning.Level != levelHigh {
		return c
	}
	cfg := c.cfg
	cfg.Reasoning.Level = levelTop
	up, err := New(cfg, c.log)
	if err != nil {
		return c
	}
	return up
}

// level is the reasoning level to ask for: the configured one, or high once the provider has
// refused the one above it.
func (c *Client) level() string {
	if c.cfg.Reasoning.Level == levelTop && c.noTop.Load() {
		return levelHigh
	}
	return c.cfg.Reasoning.Level
}

// effortFields are the request fields that carry the reasoning level, by path:
// /chat/completions, /responses and Anthropic's /v1/messages.
var effortFields = [][2]string{{"", "reasoning_effort"}, {"reasoning", "effort"}, {"output_config", "effort"}}

// refusedTop reports whether a refusal is about the raised level, and if so lowers it in data and
// for every request after it.
func (c *Client) refusedTop(data *[]byte, status int, answer []byte) bool {
	if status != http.StatusBadRequest || c.level() != levelTop {
		return false
	}
	lower := bytes.ToLower(answer)
	if !bytes.Contains(lower, []byte("effort")) && !bytes.Contains(lower, []byte("reasoning")) &&
		!bytes.Contains(lower, []byte("think")) && !bytes.Contains(lower, []byte(levelTop)) {
		return false
	}
	var body map[string]any
	if json.Unmarshal(*data, &body) != nil {
		return false
	}
	lowered := false
	for _, f := range effortFields {
		parent := body
		if f[0] != "" {
			parent, _ = body[f[0]].(map[string]any)
		}
		if _, has := parent[f[1]]; has {
			parent[f[1]] = levelHigh
			lowered = true
		}
	}
	if !lowered {
		return false
	}
	*data, _ = json.Marshal(body)
	c.noTop.Store(true)
	c.log.Warn("the model does not take the raised reasoning level; asking again at high", "model", c.cfg.Model)
	return true
}
