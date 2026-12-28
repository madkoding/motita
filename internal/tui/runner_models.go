package tui

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"sync"

	"github.com/madkoding/motita/internal/config"
	"github.com/madkoding/motita/internal/llm"
	"github.com/madkoding/motita/internal/onboard"
)

// THE MODEL OF EACH KIND OF WORK, for this session.
//
// The configuration's models block may give a kind of work (plan, code, review, research, summary)
// a model of its own; every kind it leaves empty runs on the session's model. The engines built
// for those entries live on this runner, so they belong to ONE session: two sessions never share
// one, and a background agent is handed an engine of the session that started it.

// dropEngines forgets every engine built from the settings, so the next call builds them again
// from the settings as they are now. Called with cfgMu held.
func (r *AppRunner) dropEngines() {
	r.Engine = nil
	r.taskEngines = nil
}

// SetTaskModels replaces the models block this session runs with. The engines built from the old
// one are dropped; a turn already running keeps the ones it was handed.
func (r *AppRunner) SetTaskModels(m config.Models) {
	r.cfgMu.Lock()
	defer r.cfgMu.Unlock()
	r.Cfg.Models = m
	r.taskEngines = nil
}

// SetCustomModel replaces the custom model this session runs with. Every engine is dropped: the
// session's own may be running that model.
func (r *AppRunner) SetCustomModel(m config.CustomModel) {
	r.cfgMu.Lock()
	defer r.cfgMu.Unlock()
	r.Cfg.CustomModel, r.Cfg.LLM.Custom = m, m
	r.dropEngines()
}

// SetTaskThinking replaces the thinking block this session runs with. The engines built from the
// old one are dropped, as with the models block.
func (r *AppRunner) SetTaskThinking(t config.Thinking) {
	r.cfgMu.Lock()
	defer r.cfgMu.Unlock()
	r.Cfg.Thinking = t
	r.taskEngines = nil
}

// endpointOf is the base URL and key a provider runs with in this session: the ones it was last
// used with, else the endpoint saved from the settings (or its default) and the key its own
// variable holds. Called with cfgMu held.
func (r *AppRunner) endpointOf(provider string) llmEndpoint {
	next := strings.ToLower(provider)
	if strings.EqualFold(next, r.Cfg.LLM.Provider) {
		return llmEndpoint{baseURL: r.Cfg.LLM.BaseURL, apiKey: r.Cfg.LLM.APIKey}
	}
	ep, ok := r.endpoints[next]
	if !ok {
		ep = llmEndpoint{baseURL: config.StoredBaseURL(next), apiKey: config.ProviderKeyFromEnv(next)}
		if ep.baseURL == "" {
			ep.baseURL = onboard.DefaultBaseURL(next)
			if next == "ollama" {
				ep.baseURL = config.OllamaLocalURL // Ollama Cloud is its own provider
			}
		}
	}
	ep.apiKey = config.KeyForEndpoint(next, ep.baseURL, ep.apiKey)
	// openai and codex are the same account: the key carries over between them.
	if ep.apiKey == "" && sameOpenAIAccount(strings.ToLower(r.Cfg.LLM.Provider), next) {
		ep.apiKey = r.Cfg.LLM.APIKey
	}
	return ep
}

// engineFor is the configuration and engine a kind of work runs with: the session's own when the
// models block leaves the kind to the default (or names the model the session already runs), the
// assigned model otherwise. An assigned model that cannot be built - its provider lost its key -
// falls back to the session's model, and the log says so: the work still runs.
func (r *AppRunner) engineFor(kind string) (config.Config, *llm.Client, error) {
	r.cfgMu.Lock()
	choice := r.Cfg.Models.For(kind)
	level := r.Cfg.Thinking.For(kind)
	ownModel := !choice.Empty() &&
		!(strings.EqualFold(choice.Provider, r.Cfg.LLM.Provider) && choice.Model == r.Cfg.LLM.Model)
	if !ownModel && level == "" {
		r.cfgMu.Unlock()
		return r.engine()
	}
	cfg := r.Cfg
	if ownModel {
		ep := r.endpointOf(choice.Provider)
		cfg.LLM.Provider, cfg.LLM.Model = choice.Provider, choice.Model
		cfg.LLM.BaseURL, cfg.LLM.APIKey = ep.baseURL, ep.apiKey
	}
	if level != "" {
		cfg.LLM.Reasoning = config.Reasoning{Enabled: level != "off", Level: level}
	}
	if e := r.taskEngines[kind]; e != nil {
		r.cfgMu.Unlock()
		return cfg, e, nil
	}
	e, err := llm.New(cfg.LLM, r.Log)
	if err == nil {
		if r.taskEngines == nil {
			r.taskEngines = map[string]*llm.Client{}
		}
		r.taskEngines[kind] = e
	}
	r.cfgMu.Unlock()
	if err != nil {
		if r.Log != nil {
			r.Log.Warn("the model assigned to this kind of work cannot run; using the session's model",
				"kind", kind, "model", choice.String(), "error", err)
		}
		return r.engine()
	}
	return cfg, e, nil
}

// roleEngine is the engine a background agent of a role runs on, nil for the session's own.
func (r *AppRunner) roleEngine(role string) *llm.Client {
	_, e, err := r.engineFor(role)
	if err != nil {
		return nil
	}
	return e
}

// raised is roleEngine or tierEngine for a turn with ultracode on: every engine but the one of the
// short calls (summary) thinks at the level above high, when it was at high. Each engine is raised
// once, so what one learns of its provider holds for the turn.
func raised(engineOf func(string) *llm.Client) func(string) *llm.Client {
	var mu sync.Mutex
	made := map[*llm.Client]*llm.Client{}
	return func(name string) *llm.Client {
		e := engineOf(name)
		if e == nil || name == config.TaskSummary {
			return e
		}
		mu.Lock()
		defer mu.Unlock()
		if made[e] == nil {
			made[e] = e.Raised()
		}
		return made[e]
	}
}

// tierEngine is the engine of a model tier (cheap or strong), nil when the models block assigns
// none: the agents are then not routed by difficulty.
func (r *AppRunner) tierEngine(tier string) *llm.Client {
	r.cfgMu.Lock()
	assigned := !r.Cfg.Models.For(tier).Empty()
	r.cfgMu.Unlock()
	if !assigned {
		return nil
	}
	return r.roleEngine(tier)
}

// manyFiles is how many files a brief may name before the piece is no longer an easy one.
const manyFiles = 4

var filePath = regexp.MustCompile(`[\w./-]+\.[A-Za-z0-9]{1,5}\b`)

// pieceSignals are what a brief shows without asking a model: how many different files it names
// and whether tests are part of the piece.
func pieceSignals(text string) (files int, tests bool) {
	seen := map[string]bool{}
	for _, f := range filePath.FindAllString(text, -1) {
		seen[f] = true
	}
	lower := strings.ToLower(text)
	return len(seen), strings.Contains(lower, "test") || strings.Contains(lower, "prueba")
}

// classifyPiece asks the summary model (a cheap one when the models block assigns it) whether a
// piece of work is easy enough for the cheap tier. Any doubt, or any failure, is "strong": a hard
// piece must never be sent to the weak model because the judge was unreachable.
func (r *AppRunner) classifyPiece(ctx context.Context, purpose, brief string) string {
	files, tests := pieceSignals(purpose + "\n" + brief)
	if files >= manyFiles {
		return config.TaskStrong
	}
	_, own, err := r.engine()
	if err != nil {
		return config.TaskStrong
	}
	e := r.summaryEngine(own)
	out, err := e.Complete(ctx, []llm.Message{
		{Role: "system", Content: "You route programming work to a model. Answer with ONE word: EASY when the " +
			"piece is small, mechanical and well specified (a rename, a doc or comment edit, a config or " +
			"test-data change, formatting, a lookup, a single-file change with no design choices), HARD " +
			"otherwise (design, debugging, several files that interact, anything ambiguous or risky)."},
		{Role: "user", Content: fmt.Sprintf("Purpose: %s\n\nBrief:\n%s\n\nSignals: the brief names %d different files; "+
			"tests are part of the piece: %t.", purpose, brief, files, tests)},
	})
	if err != nil || !strings.HasPrefix(strings.ToUpper(strings.TrimSpace(out)), "EASY") {
		return config.TaskStrong
	}
	return config.TaskCheap
}

// summaryEngine is the engine a conversation compacts with: the summary model when one is
// assigned and can run, else the turn's own engine.
func (r *AppRunner) summaryEngine(turn *llm.Client) *llm.Client {
	r.cfgMu.Lock()
	assigned := !r.Cfg.Models.For(config.TaskSummary).Empty() || r.Cfg.Thinking.For(config.TaskSummary) != ""
	r.cfgMu.Unlock()
	if !assigned {
		return turn
	}
	if _, e, err := r.engineFor(config.TaskSummary); err == nil && e != nil {
		return e
	}
	return turn
}
