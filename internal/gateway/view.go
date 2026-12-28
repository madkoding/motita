package gateway

import (
	"net/url"
	"os/exec"
	"strings"

	"github.com/madkoding/motita/internal/config"
	"github.com/madkoding/motita/internal/onboard"
)

// RedactedKey is what a front end is given in place of a configured API key.
//
// It exists because Service.Config returns a config.Config, which HAS a key field, and the
// front end has to put something in it. Nothing is lost: the only question any front end asks
// of that field is whether it is EMPTY, which is what turns the status dot red in the terminal
// interface and what a client draws as "no key".
//
// Front ends must test emptiness only. Printing this value would be printing a lie.
const RedactedKey = "<set>"

// configView is what a front end is told about the configuration.
//
// config.Config itself is never serialised. It carries llm.api_key, and a struct that holds a
// secret must not be the thing handed to a network encoder, because the day somebody adds a
// field the encoder will carry that too. What is here is exactly what a front end draws, so
// adding to it is a decision rather than an accident.
//
// This is the ONE place the two rules meet, and it is why the type exists at all: the DTO
// cannot carry a field it does not declare, so the leak is prevented by construction instead
// of by remembering.
type configView struct {
	Provider      string `json:"provider"`
	Model         string `json:"model"`
	Reasoning     string `json:"reasoning"`
	ReasoningOn   bool   `json:"reasoning_enabled"`
	APIKeyPresent bool   `json:"api_key_present"`
	// Ultracode says the session works with ultracode (agent.ultracode).
	Ultracode bool `json:"ultracode"`
	// BaseURL is the endpoint, with any user:password part removed. A front end needs it to tell
	// a self-hosted Ollama (no key) from Ollama Cloud (a key): without it the terminal interface
	// marked every local Ollama as "no key", because the provider alone cannot say which one it is.
	BaseURL string `json:"base_url,omitempty"`
	// Workspace is the folder the session works in. The terminal interface remembers an "always
	// allow" per folder, and without it every session shared the default one.
	Workspace string `json:"workspace,omitempty"`
	// Warnings is set only on the answer to a model change, and names what the change means for
	// THIS session: "history" when the conversation so far was written with another model, and
	// "running" when a turn in flight finishes with the old one. They are codes and not sentences
	// so each front end says them in its own language. PreviousModel is the model replaced.
	Warnings      []string `json:"warnings,omitempty"`
	PreviousModel string   `json:"previous_model,omitempty"`
}

// viewOf reduces a configuration to what may leave the process.
//
// ReasoningOn is DERIVED from the level rather than copied from the flag, and that is deliberate: a
// config.Config on this side of the wire may have been built by hand with the pair out of step
// (configFromView, the onboarding wizard, a test), and a level other than "off" beside a false flag
// is read by config.normalize as "nobody applied this" - the level is then turned back into the
// default and the request builders send nothing at all. Deriving it here means a front end is told
// the truth about what the session will actually send, whatever shape the struct is in.
func viewOf(cfg config.Config) configView {
	level := cfg.LLM.Reasoning.Level
	return configView{
		Provider:      cfg.LLM.Provider,
		Model:         cfg.LLM.Model,
		Reasoning:     level,
		ReasoningOn:   level != "off",
		APIKeyPresent: cfg.LLM.APIKey != "",
		BaseURL:       publicURL(cfg.LLM.BaseURL),
		Workspace:     cfg.Agent.WorkspaceDir,
		Ultracode:     cfg.Agent.Ultracode,
	}
}

// publicURL is an endpoint without the credentials a URL can carry: the user:password part and
// the query string (where some proxies take a key). What is left names a host, which is what a
// front end needs, and nothing it must not see.
func publicURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return ""
	}
	u.User = nil
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}

// configFromView rebuilds the part of a configuration a front end reads.
//
// The rest of the configuration is the default, because a front end does not act on it: the
// agent that acts lives behind the gateway. Only the fields a front end draws are carried
// back, and only so that a client can answer Config() with something truthful.
func configFromView(v configView) config.Config {
	cfg := config.Default()
	cfg.LLM.Provider = v.Provider
	cfg.LLM.Model = v.Model
	cfg.LLM.Reasoning.Level = v.Reasoning
	cfg.LLM.Reasoning.Enabled = v.ReasoningOn
	cfg.LLM.BaseURL = v.BaseURL
	cfg.Agent.Ultracode = v.Ultracode
	if v.Workspace != "" {
		cfg.Agent.WorkspaceDir = v.Workspace
	}
	if v.APIKeyPresent {
		// The sentinel, never a key: this side of the wire has no key to carry.
		cfg.LLM.APIKey = RedactedKey
	}
	return cfg
}

// providerInfo is one entry in the providers list a front end draws.
type providerInfo struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Models      []string `json:"models"`
	FetchModels bool     `json:"fetch_models"`
	KeyPresent  bool     `json:"key_present"`
	IsCurrent   bool     `json:"is_current"`
}

// configuredProviders returns the providers a front end may switch to: those connected the way
// the settings' providers tab says so (a key, a login, or nothing needed), plus the current one
// even when its key is missing (so the user can see what is active).
func configuredProviders(configPath string, cfg config.Config) []providerInfo {
	providers := onboard.Providers()
	out := make([]providerInfo, 0, len(providers))
	for _, p := range providers {
		isCurrent := strings.EqualFold(cfg.LLM.Provider, p.ID)
		keyPresent := providerKeyPresent(configPath, cfg, p.ID) || (isCurrent && cfg.LLM.APIKey != "")
		if !keyPresent && !isCurrent {
			continue
		}
		models := make([]string, 0, len(p.Models))
		for _, m := range p.Models {
			models = append(models, m.ID)
		}
		out = append(out, providerInfo{
			ID:          p.ID,
			Name:        p.Name,
			Models:      models,
			FetchModels: p.FetchModels,
			KeyPresent:  keyPresent,
			IsCurrent:   isCurrent,
		})
	}
	return out
}

// lookPath finds a command on PATH; a variable so tests can say whether the claude CLI is there.
var lookPath = exec.LookPath

// providerKeyPresent reports whether a provider is connected, by the same rule as the settings'
// providers tab (config.KeySource): its own key in the environment or the credentials file, a
// stored login, or a self-hosted Ollama. The generic MOTITA_LLM_API_KEY belongs to the configured
// provider only, so it no longer lists every provider that would read it. Claude Code needs no
// key but does need its CLI, so it counts only when claude is on PATH.
func providerKeyPresent(configPath string, cfg config.Config, providerID string) bool {
	switch config.KeySource(configPath, cfg.LLM, providerID) {
	case config.KeyMissing:
		return false
	case config.KeyNotNeeded:
		if config.ProviderNeedsKey(providerID) {
			return true
		}
		_, err := lookPath("claude")
		return err == nil
	default:
		return true
	}
}
