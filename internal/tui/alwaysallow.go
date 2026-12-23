package tui

import (
	"path/filepath"

	"github.com/madkoding/motita/internal/agent"
	"github.com/madkoding/motita/internal/approvals"
	"github.com/madkoding/motita/internal/config"
	"github.com/madkoding/motita/internal/policy"
)

// approvalsPath is where the terminal keeps the shapes of command the person said to always
// allow: beside the configuration, in the motita home. A variable so a test keeps its decisions
// in a directory of its own; "" (no home at all) keeps them for this process only.
var approvalsPath = func() string {
	if dir := config.Dir(); dir != "" {
		return filepath.Join(dir, "approvals.json")
	}
	return ""
}

// approvalStore opens the remembered decisions once. A file that cannot be read starts empty, so
// one bad file never makes every command ask again forever: the person says "always" once more
// and the file is written afresh.
func (t *TUI) approvalStore() *approvals.Store {
	t.rememberedOnce.Do(func() {
		st, err := approvals.Open(approvalsPath())
		if err != nil {
			st, _ = approvals.Open("")
		}
		t.remembered = st
	})
	return t.remembered
}

// approvalScope is what an "always allow" covers in the terminal: the folder the commands run in,
// which is the same scope the gateway gives a session outside any project on that folder.
func (t *TUI) approvalScope() string { return "workspace:" + t.approvalDir() }

// approvalDir is the folder the commands run in.
func (t *TUI) approvalDir() string {
	dir := t.Runner.Config().Agent.WorkspaceDir
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	return dir
}

// alwaysAllowed says whether the person already said "always" to this shape of command here.
func (t *TUI) alwaysAllowed(req agent.ApprovalRequest) bool {
	if notACommand(req) {
		return false
	}
	for _, it := range req.Items() {
		keys, ok := approvals.KeysOf(it.Rule, it.Command, t.approvalDir())
		if !ok || !t.approvalStore().AllowedAll(t.approvalScope(), keys) {
			return false
		}
	}
	return true
}

// rememberApproval keeps this shape of command allowed here from now on, and says whether there
// was a shape to remember: a line with no program, or no rule, is approved once as a plain yes.
// A file that cannot be written still remembers for this process.
func (t *TUI) rememberApproval(req agent.ApprovalRequest) bool {
	if notACommand(req) {
		return false
	}
	kept := false
	for _, it := range req.Items() {
		if keys, ok := approvals.KeysOf(it.Rule, it.Command, t.approvalDir()); ok {
			_ = t.approvalStore().RememberAll(t.approvalScope(), keys)
			kept = true
		}
	}
	return kept
}

// rememberLines keeps the exact lines of an approved question whose yes may answer them again in
// this session (policy.Repeatable): a build where nothing confines it is asked once, not at every
// turn. The run loop is the only reader and writer, so it needs no lock; it is not written to disk.
func (t *TUI) rememberLines(req agent.ApprovalRequest) {
	if notACommand(req) {
		return
	}
	for _, it := range req.Items() {
		if policy.Repeatable(it.Rule) {
			if t.approvedLines == nil {
				t.approvedLines = map[string]bool{}
			}
			t.approvedLines[policy.RepeatKey(it.Rule, it.Command)] = true
		}
	}
}

// linesApproved says every line of a question was said yes to, as written, earlier in this session.
func (t *TUI) linesApproved(req agent.ApprovalRequest) bool {
	if notACommand(req) {
		return false
	}
	for _, it := range req.Items() {
		if !policy.Repeatable(it.Rule) || !t.approvedLines[policy.RepeatKey(it.Rule, it.Command)] {
			return false
		}
	}
	return true
}

// notACommand says whether a question is not about running a command: spending another step
// budget, accepting a PASS from a gate the run rewrote, or answering an MCP server. "Always" never
// covers these, as in the gateway: a yes to one of them must not become a standing yes to every later
// one.
func notACommand(req agent.ApprovalRequest) bool {
	return req.Rule == agent.BudgetRule || req.Rule == agent.GateRule || req.Rule == agent.MCPElicitRule
}
