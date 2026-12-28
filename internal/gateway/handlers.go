package gateway

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/madkoding/motita/internal/agent"
	"github.com/madkoding/motita/internal/config"
	"github.com/madkoding/motita/internal/llm"
)

// The endpoints that answer in one shot: they read or change a small thing and return. The
// streamed runs (task and plan) and the approval round trip share the streaming path and live in
// runs.go.
//
// Every one of them speaks about a CONVERSATION, so each starts by asking the request which one
// it is about. That is what makes two front ends independent: the figures, the configuration and
// the questions belong to a conversation, not to the process.

// handleSession answers the figures a status bar draws.
//
// session.Snapshot goes on the wire as it is, with no parallel DTO. Its fields are already
// exported and already have the shape the wire wants, and a second struct with the same fields
// is drift waiting to happen - which is exactly the mistake this repository already had to write
// a test to catch in its published documents.
//
// It is the opposite decision from configView, and for the opposite reason: there is a secret in
// the configuration and there is none here.
func (s *Server) handleSession(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, convOf(r).svc.ConversationSummary())
}

// handleMessages answers the conversation so far.
//
// The route did not exist until now, and that is worth saying: the plan that was supposed to add
// it (the remote-client plan) was never implemented, so a client could switch conversations but
// had nothing to draw. It is registered the same way every other conversation endpoint is, by
// session, and never by a second addressing scheme - one rule with no exceptions is what makes the
// table readable.
//
// agent.DialogueTurn goes on the wire as it is, with no parallel DTO, for the same reason
// session.Snapshot does in handleSession: its fields are already exported and already have the
// shape the wire wants, and a second struct with the same fields is drift waiting to happen.
//
// It is behind the token, like every other conversation endpoint: it is the most revealing thing
// this gateway holds - every task the user described and everything the agent answered.
//
// An empty LIST rather than null, always: a client that has to tell "nothing has been said" from
// "the field is missing" is a client with a bug waiting to happen, and the fix costs one line.
func (s *Server) handleMessages(w http.ResponseWriter, r *http.Request) {
	turns := convOf(r).svc.Transcript()
	if turns == nil {
		turns = []agent.DialogueTurn{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"messages": turns})
}

// handleSessionReport answers the human-readable report.
//
// The text is a rendered block, not a structure, because that is what the runner produces: it is
// the same block the /session command prints, and re-deriving it from the snapshot here would be
// a second implementation of the same report.
func (s *Server) handleSessionReport(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"text": convOf(r).svc.ConversationReport()})
}

// handleReset starts a new conversation IN THIS session.
//
// 204 rather than a body: there is nothing to say about it, and a client that gets an empty 200
// has to guess whether it worked.
//
// It takes the run slot, as a restore does: a reset under a running turn would drop that turn's open
// checkpoint, and the turn would end with no steps and no outcome. It is saved at once, because the
// snapshots of the old checkpoints are deleted at once too.
func (s *Server) handleReset(w http.ResponseWriter, r *http.Request) {
	c := convOf(r)
	if !c.takeRunSlot() {
		writeError(w, http.StatusConflict, "a run is in progress in this session: stop it before starting over")
		return
	}
	defer s.releaseAndDrain(c)
	c.svc.ResetConversation()
	s.forgetCheckpoints(c)
	s.saveSession(c)
	w.WriteHeader(http.StatusNoContent)
}

// handleModels answers the catalogue report.
func (s *Server) handleModels(w http.ResponseWriter, r *http.Request) {
	text, err := convOf(r).svc.RunModels(r.Context())
	if err != nil {
		// The runner's own report is NOT produced on this path - it returns the error instead -
		// so the failure is reported here. 502 and not 500: the agent is fine, the provider it
		// asked is what did not answer. A client can act on that difference (check the network,
		// check the key), which is why it is not flattened into "server error".
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"text": text})
}

// handleReasoning changes the reasoning level.
func (s *Server) handleReasoning(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Level string `json:"level"`
	}
	if !s.decodeBody(w, r, &body) {
		return
	}
	// Refused before anything is applied, like the reasoning field of PATCH /config: a level the
	// agent does not know would be saved and then sent upstream on every turn, where the provider
	// answers 400 to each one. The empty string is refused too - it would replace a chosen level
	// with nothing on the next restart, and no client sends it.
	if !validReasoning(body.Level) {
		writeError(w, http.StatusBadRequest,
			fmt.Sprintf("the reasoning level %q is not one of off, low, medium, high", body.Level))
		return
	}
	c := convOf(r)
	c.svc.SetReasoning(body.Level)
	// Written now, like the model and the "allow all commands" answer: the level is the user's
	// decision about this conversation, and a gateway stopped a moment later must still know it.
	s.saveSession(c)
	w.WriteHeader(http.StatusNoContent)
}

// validReasoning reports whether level is one the agent understands.
func validReasoning(level string) bool {
	switch level {
	case "off", "low", "medium", "high":
		return true
	default:
		return false
	}
}

// handleUpdateConfig changes the provider and/or model for a conversation.
//
// It is PATCH semantics: only the fields a client sends are applied, and the rest are
// left alone. The response carries the updated configView so a client can update its
// display without a second round-trip.
func (s *Server) handleUpdateConfig(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Provider string `json:"provider"`
		Model    string `json:"model"`
		// Reasoning is how hard the model thinks. Empty leaves it alone, like the other two
		// fields, so the model picker can save all three with the one Done.
		Reasoning string `json:"reasoning"`
		// Ultracode turns ultracode on or off; absent leaves it alone.
		Ultracode *bool `json:"ultracode"`
	}
	if !s.decodeBody(w, r, &body) {
		return
	}
	// Refused BEFORE anything is applied, like POST /reasoning: a half-applied change (model
	// switched, level refused) is worse than none.
	if body.Reasoning != "" && !validReasoning(body.Reasoning) {
		writeError(w, http.StatusBadRequest,
			fmt.Sprintf("the reasoning level %q is not one of off, low, medium, high", body.Reasoning))
		return
	}
	c := convOf(r)
	before := c.svc.Config()
	c.svc.SetLLM(body.Provider, body.Model)
	if body.Reasoning != "" {
		c.svc.SetReasoning(body.Reasoning)
	}
	if body.Ultracode != nil {
		c.svc.SetUltracode(*body.Ultracode)
	}
	s.saveSession(c)
	v := viewOf(c.svc.Config())
	v.Warnings = modelChangeWarnings(c, before, v)
	if len(v.Warnings) > 0 {
		v.PreviousModel = before.LLM.Model
	}
	writeJSON(w, http.StatusOK, v)
}

// modelChangeWarnings says what switching the model means for this session. The model belongs to
// the SESSION, so a switch is fine in a new one and worth a warning in one that already talked:
// the next turn hands a transcript written by one model to another, which may read it, and answer,
// differently. Nothing is refused; the warning is what the front end shows beside the new model.
func modelChangeWarnings(c *conversation, before config.Config, after configView) []string {
	if strings.EqualFold(before.LLM.Provider, after.Provider) && before.LLM.Model == after.Model {
		return nil
	}
	var out []string
	if len(c.svc.Transcript()) > 0 {
		out = append(out, "history")
	}
	c.stateMu.Lock()
	running := c.running
	c.stateMu.Unlock()
	if running {
		out = append(out, "running")
	}
	return out
}

// configReloader is a service that can re-read the configuration the setup wizard writes. It is
// an optional interface: a service without it answers 501, which tells a client the gateway it is
// talking to cannot do it, rather than pretending the new setup was applied.
type configReloader interface {
	ReloadConfig(ctx context.Context) error
}

// handleReloadConfig applies the configuration file as it is NOW to this conversation: it is what
// the terminal's /config calls once the wizard has written a new setup, so the next turn runs with
// it instead of with the one the gateway started with.
//
// The file is read on the gateway's side and nothing secret travels: the key is in the file (or
// beside it), and the request carries no body at all.
func (s *Server) handleReloadConfig(w http.ResponseWriter, r *http.Request) {
	c := convOf(r)
	rl, ok := c.svc.(configReloader)
	if !ok {
		writeError(w, http.StatusNotImplemented,
			"this gateway cannot reload its configuration: restart it to apply the new setup")
		return
	}
	if err := rl.ReloadConfig(r.Context()); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "the new configuration could not be applied: "+err.Error())
		return
	}
	s.saveSession(c)
	writeJSON(w, http.StatusOK, viewOf(c.svc.Config()))
}

// handleQuestions answers the questions of the last turn and clears them.
//
// An empty LIST rather than null, always. A client that has to tell "there are no questions"
// from "the field is missing" is a client with a bug waiting to happen, and the fix costs one
// line here.
func (s *Server) handleQuestions(w http.ResponseWriter, r *http.Request) {
	items, origin := convOf(r).svc.TakePendingQuestions()
	if items == nil {
		items = []agent.AskItem{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "origin": origin})
}

// handleProviders answers the providers a front end may switch to: those that are
// connected, plus the current one even when its key is missing.
func (s *Server) handleProviders(w http.ResponseWriter, r *http.Request) {
	cfg := convOf(r).svc.Config()
	providers := s.withListedModels(configuredProviders(s.opts.ConfigPath, cfg))
	writeJSON(w, http.StatusOK, map[string]any{"providers": providers})
}

// newModelClient builds the client handleModelList asks. A seam, so a test can route the request
// to a transport of its own instead of the provider's real endpoint.
var newModelClient = llm.New

// modelLister is a session that can name its provider's models itself.
type modelLister interface {
	ListModels(ctx context.Context) ([]string, error)
}

// handleModelList queries the provider's own API for the list of available
// models, rather than the static catalogue. A failure is a 502: the agent is
// fine, the provider is what did not answer.
func (s *Server) handleModelList(w http.ResponseWriter, r *http.Request) {
	cfg := convOf(r).svc.Config()
	// claude-code publishes no list over HTTP: the session asks the claude CLI for the account's.
	if l, ok := convOf(r).svc.(modelLister); ok && strings.EqualFold(cfg.LLM.Provider, "claude-code") {
		models, err := l.ListModels(r.Context())
		if err != nil {
			writeError(w, http.StatusBadGateway, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"models": models})
		return
	}
	// The provider's own client lists the models, authenticated the way its requests are:
	// a bare Bearer key was sent to every provider, which Anthropic and Gemini refuse and
	// which cannot express a stored login.
	client, err := newModelClient(cfg.LLM, nil)
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	models, err := client.ListModels(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"models": models})
}
