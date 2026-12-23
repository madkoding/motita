package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/madkoding/motita/internal/agent"
	"github.com/madkoding/motita/internal/approvals"
)

// withApprovalsFile keeps the terminal's remembered decisions in a file of this test's own.
func withApprovalsFile(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "approvals.json")
	old := approvalsPath
	approvalsPath = func() string { return path }
	t.Cleanup(func() { approvalsPath = old })
	return path
}

// askAndAnswer hands req to the TUI as the agent would, lets the loop answer it, and returns the
// answer the agent got.
func askAndAnswer(t *testing.T, tui *TUI, req agent.ApprovalRequest) bool {
	t.Helper()
	ctx := context.Background()
	approved := make(chan bool, 1)
	go func() {
		ok, _ := tui.askConfirm(ctx, req)
		approved <- ok
	}()
	tui.answerConfirm(ctx, <-tui.approvalChannel())
	return <-approved
}

func transcript(tui *TUI) string {
	var sb strings.Builder
	for _, m := range tui.messages {
		if m.Log != nil {
			sb.WriteString(logText(m.Log) + "\n")
		}
		sb.WriteString(m.Text + "\n")
	}
	return sb.String()
}

// rememberShape writes what an earlier version kept for "always": the shape of a command, allowed in
// the folder the TUI works in.
func rememberShape(t *testing.T, tui *TUI, rule, command string) {
	t.Helper()
	st, err := approvals.Open(approvalsPath())
	if err != nil {
		t.Fatal(err)
	}
	keys, ok := approvals.KeysOf(rule, command, tui.approvalDir())
	if !ok {
		t.Fatalf("%s has no shape", command)
	}
	if err := st.RememberAll(tui.approvalScope(), keys); err != nil {
		t.Fatal(err)
	}
}

// "Always" allows every later command of the session, whatever it is, and the transcript says each
// one ran without asking. What is not a command is still asked about, and a new conversation asks
// about everything again.
func TestAlwaysAllowsEveryCommandOfTheSession(t *testing.T) {
	path := withApprovalsFile(t)
	tui, _, _ := confirmTUI(t, "a\n", "git push")
	push := agent.ApprovalRequest{Command: "git push origin main", Reason: "pushes", Rule: "shell"}
	if !askAndAnswer(t, tui, push) {
		t.Fatal("a is a yes")
	}
	if !strings.Contains(transcript(tui), "every command allowed for the rest of this session] git push origin main") {
		t.Fatalf("the transcript must say what was allowed:\n%s", transcript(tui))
	}
	// Another command altogether: no key is read (the input is spent), and the answer is yes.
	npm := agent.ApprovalRequest{Command: "npm publish", Rule: "external-effect"}
	if !askAndAnswer(t, tui, npm) || tui.answeringConfirm() {
		t.Fatal("every later command runs without a window")
	}
	if !strings.Contains(transcript(tui), "allowed in this session, ran without asking] npm publish") {
		t.Fatalf("the transcript must say it ran without asking:\n%s", transcript(tui))
	}
	npm.Background, npm.Agent = true, "helper"
	if ok, err := tui.askConfirm(context.Background(), npm); !ok || err != nil {
		t.Errorf("a background agent's command: %v, %v", ok, err)
	}
	tui.Width, tui.Height = 120, 30
	if !strings.Contains(screenOf(tui), "every command allowed (/approvals)") {
		t.Errorf("the top bar must say it for as long as it holds:\n%s", screenOf(tui))
	}
	for _, rule := range []string{agent.GateRule, agent.BudgetRule, agent.MCPElicitRule} {
		if askAndAnswer(t, tui, agent.ApprovalRequest{Command: "go test ./...", Rule: rule}) {
			t.Errorf("%s: a question that is not about a command was answered by the always", rule)
		}
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("nothing outlives the session, but the file is there: %v", err)
	}
	commandActions["/new"](tui, context.Background(), "")
	if askAndAnswer(t, tui, push) {
		t.Error("a new conversation must ask again")
	}
}

// A question that is not about a command offers no "always", and its letter is a plain yes.
func TestAlwaysIsNotOfferedForWhatIsNotACommand(t *testing.T) {
	withApprovalsFile(t)
	tui, _, _ := confirmTUI(t, "a\n", "budget")
	budget := agent.ApprovalRequest{Command: "20 more steps", Rule: agent.BudgetRule}
	tui.confirm = &confirmState{req: budget, reply: make(chan bool, 1)}
	if window := strings.Join(tui.confirmLines(0), "\n"); strings.Contains(window, "every command") {
		t.Errorf("window:\n%s", window)
	}
	tui.charMode = true
	if s := screenOf(tui); !strings.Contains(s, "Yes, run it this once") || strings.Contains(s, "allow every command") {
		t.Errorf("the answers:\n%s", s)
	}
	tui.confirm, tui.charMode = nil, false
	if !askAndAnswer(t, tui, budget) || tui.allowAll.Load() {
		t.Errorf("a yes to a budget allowed every command: %v", tui.allowAll.Load())
	}
	if got := lastMessage(tui); got != "[approved by the user] 20 more steps" {
		t.Errorf("recorded %q, want a plain yes", got)
	}
}

// allowerRunner is a runner whose session a gateway keeps: the gateway is told of the "always".
type allowerRunner struct {
	*switcherRunner
	told []string
	fail error
}

func (r *allowerRunner) AllowAllCommands(_ context.Context, session string, on bool) error {
	r.told = append(r.told, fmt.Sprint(session, "=", on))
	return r.fail
}

// With a gateway behind, the gateway keeps the "always" of the session the question came from, and
// decides what is asked: this side only shows it.
func TestAlwaysIsToldToTheGateway(t *testing.T) {
	withApprovalsFile(t)
	r := &allowerRunner{switcherRunner: &switcherRunner{fakeRunner: &fakeRunner{}, current: "one",
		sessions: []SessionInfo{{ID: "one", Current: true}, {ID: "two"}}}}
	answer := func(tu *TUI, session string) {
		tu.confirm = &confirmState{req: agent.ApprovalRequest{Command: "git push", Rule: "shell", Session: session},
			reply: make(chan bool, 1), answering: true}
		screenOf(tu)
		press(tu, up+enter)
	}
	tu := menuTUI(r)
	answer(tu, "two")
	if tu.allowAll.Load() {
		t.Error("the always of another session is not this one's")
	}
	answer(tu, "one")
	if got := strings.Join(r.told, " "); got != "two=true one=true" || !tu.allowAll.Load() {
		t.Errorf("told %q, allowed %v", got, tu.allowAll.Load())
	}
	if tu.allowedNow(agent.ApprovalRequest{Command: "git push", Rule: "shell"}) {
		t.Error("what the gateway still asks is asked")
	}

	// Leaving the session leaves it behind; coming back to one that has it shows it again.
	r.sessions = []SessionInfo{{ID: "one", AllowAll: true}, {ID: "two", Current: true}}
	press(tu, "/attach two"+enter)
	if tu.allowAll.Load() {
		t.Error("the session entered allowed nothing")
	}
	r.sessions = []SessionInfo{{ID: "one", AllowAll: true, Current: true}, {ID: "two"}}
	press(tu, "/attach one"+enter)
	if !tu.allowAll.Load() {
		t.Error("the session entered allows every command")
	}

	r.fail = errors.New("offline")
	tu = menuTUI(r)
	answer(tu, "one")
	if tu.allowAll.Load() || !strings.Contains(messagesOf(tu), "did not take the change: offline") ||
		!strings.Contains(lastMessage(tu), "[approved by the user] git push") {
		t.Errorf("messages %q", messagesOf(tu))
	}
}

func TestTheApprovalsCommand(t *testing.T) {
	tu := menuTUI(&fakeRunner{})
	press(tu, "/approvals"+enter)
	wantMenu(t, tu, "Ask me about each one")
	press(tu, down+enter)
	if !tu.allowAll.Load() || !strings.Contains(messagesOf(tu), "Every command runs without asking") {
		t.Errorf("messages %q", messagesOf(tu))
	}
	press(tu, "/approvals"+enter)
	wantMenu(t, tu, "Allow them all")
	press(tu, up+enter)
	if tu.allowAll.Load() {
		t.Error("asking again was not taken")
	}
	press(tu, "/approvals all"+enter)
	if !tu.allowAll.Load() {
		t.Error("/approvals all")
	}
	press(tu, "/approvals ask"+enter+"/approvals never"+enter)
	if tu.allowAll.Load() || !strings.Contains(lastMessage(tu), "usage: /approvals") {
		t.Errorf("messages %q", messagesOf(tu))
	}
	tu.charMode = false
	tu.approvalsCommand("")
	if got := lastMessage(tu); !strings.Contains(got, "motita asks before") || !strings.Contains(got, "usage: /approvals") {
		t.Errorf("message %q", got)
	}
}

// What an earlier version kept for a shape of command in this folder still holds; another shape
// asks, and a file that cannot be read is an empty one.
func TestTheShapesKeptByAnEarlierVersionStillHold(t *testing.T) {
	path := withApprovalsFile(t)
	tui, _, _ := confirmTUI(t, "", "git push")
	rememberShape(t, tui, "shell", "git push")
	if !askAndAnswer(t, tui, agent.ApprovalRequest{Command: "git push --tags", Rule: "shell"}) || tui.answeringConfirm() {
		t.Fatal("the same shape runs without a window")
	}
	if !strings.Contains(transcript(tui), "allowed earlier in this folder, ran without asking] git push --tags") {
		t.Fatalf("the transcript must say it ran without asking:\n%s", transcript(tui))
	}
	if askAndAnswer(t, tui, agent.ApprovalRequest{Command: "npm test", Rule: "shell"}) {
		t.Fatal("another shape still asks")
	}
	if tui.alwaysAllowed(agent.ApprovalRequest{Command: "git push", Rule: agent.GateRule}) {
		t.Error("a gate question is not a command")
	}
	if err := os.WriteFile(path, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	later, _, _ := confirmTUI(t, "", "git push")
	if later.alwaysAllowed(agent.ApprovalRequest{Command: "git push", Rule: "shell"}) {
		t.Error("nothing can be read from that file")
	}
}

// The file lives in the motita home; with no home at all the decisions last for the process.
func TestTheApprovalsFileLivesInTheMotitaHome(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if got, want := approvalsPath(), filepath.Join(os.Getenv("HOME"), ".motita", "approvals.json"); got != want {
		t.Errorf("path = %q, want %q", got, want)
	}
	t.Setenv("HOME", "")
	t.Setenv("USERPROFILE", "")
	if got := approvalsPath(); got != "" {
		t.Errorf("without a home the path is empty, got %q", got)
	}
}

// TestAYesToALocalLineIsNotAskedAgainThisSession: `go test ./...` said yes to once, where nothing
// confines it, runs again in the same session without a window and the transcript says so. A push
// said yes to, a different line, a budget question and a refused line are asked again.
func TestAYesToALocalLineIsNotAskedAgainThisSession(t *testing.T) {
	withApprovalsFile(t)
	tui, _, _ := confirmTUI(t, "y\ny\nn\n", "go test")
	test := agent.ApprovalRequest{Command: "go test ./...", Rule: "unconfined-run"}
	if !askAndAnswer(t, tui, test) {
		t.Fatal("y is a yes")
	}
	if !askAndAnswer(t, tui, agent.ApprovalRequest{Command: "git push", Rule: "external-effect"}) {
		t.Fatal("y is a yes")
	}
	if !askAndAnswer(t, tui, test) {
		t.Fatal("the same line runs without a window")
	}
	if !strings.Contains(transcript(tui), "approved earlier in this session, ran without asking] go test ./...") {
		t.Fatalf("the transcript must say it ran without asking:\n%s", transcript(tui))
	}
	// The push is asked again, and this time refused.
	if askAndAnswer(t, tui, agent.ApprovalRequest{Command: "git push", Rule: "external-effect"}) {
		t.Fatal("a push is asked every time")
	}
	if tui.linesApproved(agent.ApprovalRequest{Command: "go test ./...", Rule: agent.BudgetRule}) {
		t.Error("a budget question is never answered by the memory")
	}
	tui.rememberLines(agent.ApprovalRequest{Command: "x", Rule: agent.GateRule})
	if tui.approvedLines["x"] {
		t.Error("a gate question is never remembered")
	}
}
