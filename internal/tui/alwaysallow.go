package tui

import (
	"context"
	"path/filepath"
	"strings"
	"time"

	"github.com/madkoding/motita/internal/agent"
	"github.com/madkoding/motita/internal/approvals"
	"github.com/madkoding/motita/internal/config"
	"github.com/madkoding/motita/internal/policy"
)

// WHAT A YES COVERS BESIDES THE COMMAND IT ANSWERS.
//
// "Always" allows every later command of the session, and nothing outside it: another conversation
// asks again. What the policy forbids stays forbidden, because the policy never asks about it.

// commandAllower is a runner whose session lives in a gateway, which answers its later questions
// itself. session is the one a question came from, empty for the one on screen.
type commandAllower interface {
	AllowAllCommands(ctx context.Context, session string, on bool) error
}

// allowAllTimeout bounds how long an answer waits for the gateway to take it.
const allowAllTimeout = 5 * time.Second

// setAllowAll turns "every command of this session runs without asking" on or off, and says why when
// it could not. It is done before the answer that asked for it is delivered, so the very next
// question already finds it.
func (t *TUI) setAllowAll(session string, on bool) bool {
	if gw, ok := t.Runner.(commandAllower); ok {
		ctx, cancel := context.WithTimeout(context.Background(), allowAllTimeout)
		defer cancel()
		if err := gw.AllowAllCommands(ctx, session, on); err != nil {
			t.addMessage(AuthorSystem, t.trf("the gateway did not take the change: %s", err.Error()))
			return false
		}
	}
	if sw, ok := t.Runner.(SessionSwitcher); !ok || session == "" || session == sw.CurrentSession() {
		t.allowAll.Store(on)
	}
	return true
}

// forgetApprovals drops what was allowed for the conversation that was just left behind.
func (t *TUI) forgetApprovals() {
	t.approvedLines = nil
	t.allowAll.Store(false)
}

// approvalsCommand is /approvals: ask before the commands that need it, or run them all.
func (t *TUI) approvalsCommand(arg string) {
	switch strings.ToLower(strings.TrimSpace(arg)) {
	case "ask":
		t.chooseApprovals(false)
	case "all":
		t.chooseApprovals(true)
	case "":
		if t.charMode {
			t.approvalsMenu()
			return
		}
		t.addMessage(AuthorSystem, t.approvalsText(t.allowAll.Load())+" "+t.tr("usage: /approvals [ask | all]"))
	default:
		t.addMessage(AuthorSystem, t.tr("usage: /approvals [ask | all]"))
	}
}

// approvalsMenu is /approvals as a list.
func (t *TUI) approvalsMenu() {
	all := t.allowAll.Load()
	t.openMenu(&menuState{title: t.tr("Commands that need your approval"), items: []menuItem{
		{label: t.tr("Ask me about each one"), current: !all,
			run: func(t *TUI, _ context.Context) { t.chooseApprovals(false) }},
		{label: t.tr("Allow them all"), note: t.tr("every command, for the rest of this session"), current: all,
			run: func(t *TUI, _ context.Context) { t.chooseApprovals(true) }},
	}})
}

// chooseApprovals applies the choice and says what holds from now on.
func (t *TUI) chooseApprovals(all bool) {
	if t.setAllowAll("", all) {
		t.addMessage(AuthorSystem, t.approvalsText(all))
	}
}

func (t *TUI) approvalsText(all bool) string {
	if all {
		return t.tr("Every command runs without asking for the rest of this session.")
	}
	return t.tr("motita asks before the commands that need your approval.")
}

// allowedNow says a command runs without a window because the person said "always" in this session.
// With a gateway behind, the gateway decides: what still asks here is asked.
func (t *TUI) allowedNow(req agent.ApprovalRequest) bool {
	_, gateway := t.Runner.(commandAllower)
	return !gateway && !notACommand(req) && t.allowAll.Load()
}

// approvalsPath is where earlier versions kept the shapes of command the person said to always allow
// in a folder: beside the configuration, in the motita home. Those decisions still hold; none is
// added. A variable so a test has a file of its own; "" is no home at all.
var approvalsPath = func() string {
	if dir := config.Dir(); dir != "" {
		return filepath.Join(dir, "approvals.json")
	}
	return ""
}

// approvalStore opens the remembered decisions once. A file that cannot be read is an empty one: the
// commands are asked about.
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

// alwaysAllowed says whether the person said "always" to this shape of command here in an earlier
// version.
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
