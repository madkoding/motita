package gateway

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/madkoding/motita/internal/agent"
)

// shellRunner is what a session's service offers to run a line a person typed. It is optional:
// a service that cannot (a client of another gateway) is answered with "not implemented" rather
// than every Service having to carry a method most never use.
type shellRunner interface {
	RunShell(ctx context.Context, command string, approver agent.Approver) (string, int, error)
}

// shellTimeout bounds one typed command, whatever the sandbox's own limit is.
const shellTimeout = 5 * time.Minute

// shellResult is the answer to a typed command.
type shellResult struct {
	Command string `json:"command"`
	Output  string `json:"output"`
	Exit    int    `json:"exit"`
	// Error is why the command did not run or did not succeed: refused by the policy, declined,
	// or failed to start. It is empty for a command that ran, whatever its exit code.
	Error string `json:"error,omitempty"`
	// NeedsApproval means the policy would ask before running this line. Nothing ran: the client
	// shows the question and, when the person says yes, sends the same line with approved set.
	NeedsApproval bool   `json:"needs_approval,omitempty"`
	Reason        string `json:"reason,omitempty"`
}

// shellRefusal words why a typed command cannot start now, from the reason a run could not.
func shellRefusal(reason string) string {
	if reason == msgRunBusy {
		return "the agent is working in this session: stop it or wait for it to finish before running a command"
	}
	return reason
}

// allowSession lets every later command of the session run without asking when always is set, and
// returns what the answer's header says about it.
func (s *Server) allowSession(c *conversation, always bool) string {
	if !always {
		return ""
	}
	c.setAutoApprove(true)
	s.saveSession(c)
	return "kept"
}

// handleShell runs a command line typed by the user, in the session's workspace, under the
// policy the agent's own commands obey: what the policy forbids stays forbidden, what it would
// ask about comes back as needs_approval, and approved=true (or "allow all commands for this
// session") is the person saying yes. It does not run while the agent is working: the two would
// be writing into the same workspace.
func (s *Server) handleShell(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Command  string `json:"command"`
		Approved bool   `json:"approved"`
		// Scope is what a yes covers besides this command, as in handleApproval: "session" every
		// later command of the session, "project" this shape of command in the project.
		Scope string `json:"scope"`
	}
	if !s.decodeBody(w, r, &body) {
		return
	}
	command := strings.TrimSpace(body.Command)
	if command == "" {
		writeError(w, http.StatusBadRequest, "the command is empty")
		return
	}
	c := convOf(r)
	if c.isMerged() {
		writeError(w, http.StatusConflict, msgSessionIntegrated)
		return
	}
	sh, ok := c.svc.(shellRunner)
	if !ok {
		writeError(w, http.StatusNotImplemented, "this session cannot run shell commands")
		return
	}
	// The command HOLDS the run slot while it runs, rather than only checking it is free: a check
	// let a scheduled run, a pull request fix or a queued message start in the same workspace while
	// the command was still writing to it. What was queued meanwhile starts when it lets go.
	if !c.takeRunSlot() {
		writeError(w, http.StatusConflict, shellRefusal(c.refusalOfRun()))
		return
	}
	defer s.releaseAndDrain(c)

	res := shellResult{Command: command}
	kept := s.allowSession(c, body.Approved && body.Scope == "session")
	approver := func(_ context.Context, req agent.ApprovalRequest) (bool, error) {
		if body.Approved && body.Scope == "project" {
			kept = s.rememberApproval(c, req.Rule, req.Command)
		}
		if body.Approved || c.autoApproving() || s.alwaysAllowed(c, req.Rule, req.Command) {
			return true, nil
		}
		res.NeedsApproval = true
		res.Reason = req.Reason
		return false, nil
	}
	ctx, cancel := context.WithTimeout(r.Context(), shellTimeout)
	defer cancel()
	out, exit, err := sh.RunShell(ctx, command, approver)
	if kept != "" {
		w.Header().Set(headerAlwaysAllow, kept)
	}
	if res.NeedsApproval {
		writeJSON(w, http.StatusOK, res)
		return
	}
	res.Output, res.Exit = out, exit
	if err != nil {
		res.Error = err.Error()
	}
	writeJSON(w, http.StatusOK, res)
}
