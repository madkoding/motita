package gateway

import (
	"net/http"

	"github.com/madkoding/motita/internal/agent"
)

// ULTRACODE (internal/agent ultracode.go) reaches a run in two ways: the session has it on, which
// its service keeps, or the person asked for it in one request, by the word or with /ultracode.
//
// The second counts only in what a person typed, and the gateway starts runs from much else: a
// schedule, a pull request's comments, the brief one session writes for another. So it is the
// handlers a person's message comes in through that read it, and nothing else does: a text that
// comes in any other way is just text.

// typed reads a message a person sent to the conversation, remembers when it asks for ultracode, and
// returns the request it makes. The request may start at once, wait in the queue or outlive a
// restart, so what was asked is kept beside it until a run takes it.
func (c *conversation) typed(message string) string {
	request, asked := agent.UltracodeRequest(message)
	if asked {
		c.askUltracode(request)
	}
	return request
}

// askUltracode remembers that a request was asked with ultracode.
func (c *conversation) askUltracode(request string) {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	if c.ultraAsked == nil {
		c.ultraAsked = map[string]bool{}
	}
	c.ultraAsked[request] = true
}

// ultracodeAsked reports whether a request was asked with ultracode and has not run yet.
func (c *conversation) ultracodeAsked(request string) bool {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c.ultraAsked[request]
}

// forgetUltracode forgets a request that was refused: the same words sent again say it again.
func (c *conversation) forgetUltracode(request string) {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	delete(c.ultraAsked, request)
}

// waitingUltracode are the queued requests that were asked with ultracode, for the session's record.
// Called with stateMu held.
func (c *conversation) waitingUltracode() []string {
	var out []string
	for _, task := range c.queue {
		if c.ultraAsked[task] {
			out = append(out, task)
		}
	}
	return out
}

// restoreUltracode puts back what a persisted session knew of ultracode: its own setting, the queued
// requests that asked for it, and the request that was running with it. A record from before the
// setting existed leaves the service as the configuration built it.
func (c *conversation) restoreUltracode(rec sessionRecord) {
	if rec.Ultracode != nil {
		c.svc.SetUltracode(*rec.Ultracode)
	}
	for _, task := range rec.UltraAsked {
		c.askUltracode(task)
	}
	if rec.Running && rec.LastUltra {
		c.askUltracode(rec.LastTask)
	}
}

// handleUltracode turns ultracode on or off for this session.
func (s *Server) handleUltracode(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Enabled bool `json:"enabled"`
	}
	if !s.decodeBody(w, r, &body) {
		return
	}
	c := convOf(r)
	c.svc.SetUltracode(body.Enabled)
	// Written now, like the reasoning level: it is the person's decision about this conversation.
	s.saveSession(c)
	w.WriteHeader(http.StatusNoContent)
}
