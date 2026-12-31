package tui

import (
	"context"
	"os"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/madkoding/motita/internal/agent"
)

// openInput is a terminal nobody types on: its reads do not end until the test closes it.
func openInput(t *testing.T) *os.File {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = w.Close(); _ = r.Close() })
	return r
}

// hungUI is an interface on a gateway with a turn in flight, and the channel that hangs up its
// terminal.
func hungUI(t *testing.T) (*TUI, *creatorRunner, chan os.Signal) {
	t.Helper()
	r := &creatorRunner{
		switcherRunner: &switcherRunner{fakeRunner: &fakeRunner{}, current: "default"},
		taskStarted:    make(chan struct{}),
		taskEnded:      make(chan error, 1),
	}
	ui := newFakeTUI("", r)
	ui.In, ui.LiveInput, ui.Start = openInput(t), true, "/task a long one"
	gone := make(chan os.Signal, 1)
	ui.Hangup = gone
	return ui, r, gone
}

// TestATerminalThatGoesAwayDoesNotStopTheTurn is the reported failure: an ssh connection dropped and
// the work in progress went with it. The interface ends, lets go of the turn, and never asks the
// gateway to stop it.
func TestATerminalThatGoesAwayDoesNotStopTheTurn(t *testing.T) {
	ui, r, gone := hungUI(t)
	code := make(chan int, 1)
	go func() { code <- ui.Run(context.Background()) }()
	<-r.taskStarted
	gone <- syscall.SIGHUP
	select {
	case got := <-code:
		if got != ExitHungUp {
			t.Errorf("exit %d, want %d", got, ExitHungUp)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the interface did not end when its terminal went away")
	}
	if err := <-r.taskEnded; err != context.Canceled {
		t.Errorf("the local wait ended with %v, want it let go", err)
	}
	if n := r.stopRequests(); n != 0 {
		t.Errorf("the gateway was asked to stop the run %d time(s)", n)
	}
	if !ui.hungUp {
		t.Error("the interface forgot that its terminal is gone")
	}
	if _, ok := ui.readByteOrCancel(context.Background()); ok {
		t.Error("a terminal that is gone gave a key")
	}
}

// TestAnInputThatEndsWithItsTerminalInPlaceIsNotAHangup: a script that piped its task still gets the
// answer and exit code 0.
func TestAnInputThatEndsWithItsTerminalInPlaceIsNotAHangup(t *testing.T) {
	ui := newFakeTUI("my task\n", &fakeRunner{})
	ui.Hangup = make(chan os.Signal)
	if code := ui.Run(context.Background()); code != ExitSuccess {
		t.Errorf("exit %d", code)
	}
}

// TestWithoutAGatewayAHangupEndsTheTurn: the run is this process's own, so it is told to stop.
func TestWithoutAGatewayAHangupEndsTheTurn(t *testing.T) {
	ui := newFakeTUI("", &fakeRunner{})
	gone := make(chan os.Signal, 1)
	gone <- syscall.SIGHUP
	ui.Hangup = gone
	if code := ui.Run(context.Background()); code != ExitHungUp {
		t.Errorf("exit %d", code)
	}
}

// TestStartRunsACommandAsTheInterfaceOpens: `motita --resume` opens on the list of conversations.
func TestStartRunsACommandAsTheInterfaceOpens(t *testing.T) {
	ui := newFakeTUI("", &switcherRunner{fakeRunner: &fakeRunner{}, current: "sone",
		sessions: []SessionInfo{{ID: "sone"}, {ID: "stwo", Title: "Fix the parser", Folder: "/src/parser"}}})
	ui.Start = "/resume"
	ui.Run(context.Background())
	if got := messagesOf(ui); !strings.Contains(got, "stwo  Fix the parser") || !strings.Contains(got, "/src/parser") {
		t.Errorf("messages %q", got)
	}
	ui = newFakeTUI("task\n", &fakeRunner{})
	ui.Start = "/quit"
	if code := ui.Run(context.Background()); code != ExitSuccess || ui.Spoke() {
		t.Errorf("exit %d, spoke %v", code, ui.Spoke())
	}
}

// TestResumeStartsOnTheOtherConversation: Enter alone goes back to the most recent of the others,
// which the list names by its title.
func TestResumeStartsOnTheOtherConversation(t *testing.T) {
	now := time.Now()
	r := &switcherRunner{fakeRunner: &fakeRunner{}, current: "one", sessions: []SessionInfo{
		{ID: "one", LastUsed: now}, {ID: "two", Title: "Fix the parser", LastUsed: now.Add(-time.Hour)}},
		transcript: map[string][]Turn{"two": {{User: "hello again", Agent: "hi"}}}}
	tu := menuTUI(r)
	press(tu, "/resume"+enter)
	wantMenu(t, tu, "Fix the parser")
	press(tu, enter)
	if r.current != "two" || !tu.Spoke() {
		t.Errorf("current %q", r.current)
	}
	press(tu, "/resume one"+enter)
	if r.current != "one" {
		t.Errorf("/resume with an id left it on %q", r.current)
	}
	r.err = context.DeadlineExceeded
	press(tu, "/resume"+enter)
	if tu.menu != nil {
		t.Error("a list that could not be read was opened")
	}
}

// TestComingBackShowsWhatTheTurnWasAsked: the conversation holds a turn once it ends, so somebody who
// came back in the middle saw an answer being written and not their own message.
func TestComingBackShowsWhatTheTurnWasAsked(t *testing.T) {
	for name, tc := range map[string]struct {
		task  string
		turns []Turn
		want  int
	}{
		"not in the conversation yet": {"write the file", nil, 1},
		"asked before too":            {"write the file", []Turn{{User: "write the file", Agent: "done"}}, 2},
		"already there":               {"write the file", []Turn{{User: "write the file"}}, 1},
		"an older gateway":            {"", nil, 0},
	} {
		live := &liveRun{task: tc.task, release: make(chan struct{})}
		r := &switcherRunner{current: "default", liveRun: live, transcript: map[string][]Turn{"sabc": tc.turns}}
		ui := switcher(r)
		if err := ui.attachTo(context.Background(), "sabc"); err != nil {
			t.Fatal(err)
		}
		shown := 0
		for _, m := range ui.messagesSnapshot() {
			if m.Author == AuthorUser {
				shown++
			}
		}
		if shown != tc.want {
			t.Errorf("%s: the message is shown %d times, want %d", name, shown, tc.want)
		}
		if ui.viewContains("has no turns yet") {
			t.Errorf("%s: a session that is working is said to be empty", name)
		}
		close(live.release)
		waitForIdle(t, r, ui)
	}
}

// askingRunner is a gateway whose turn in flight waits for a yes: whoever follows it is asked, and
// nobody to ask is a no, as in gateway.Client.
type askingRunner struct {
	*switcherRunner
	approver agent.Approver
	answer   chan bool
	// followed closes once the turn looked for somebody to ask.
	followed chan struct{}
}

func (r *askingRunner) SetApprover(fn agent.Approver) { r.approver = fn }

func (r *askingRunner) FollowRun(ctx context.Context, _ func(string, ...any)) (string, error) {
	ask := r.approver
	close(r.followed)
	if ask == nil {
		r.answer <- false
		return "", nil
	}
	ok, err := ask(ctx, agent.ApprovalRequest{Command: "git push"})
	if err == nil {
		r.answer <- ok
	}
	return "", err
}

// drawnText is a screen that says when a text was drawn on it.
type drawnText struct {
	text string
	at   chan struct{}
	once sync.Once
}

func (s *drawnText) Write(p []byte) (int, error) {
	if strings.Contains(string(p), s.text) {
		s.once.Do(func() { close(s.at) })
	}
	return len(p), nil
}

// TestComingBackToAQuestionAsksIt: the connection dropped while the agent waited for a yes. The
// conversation is entered before the interface runs, and the question was refused right there, before
// the person who came back could see it.
func TestComingBackToAQuestionAsksIt(t *testing.T) {
	r := &askingRunner{
		switcherRunner: &switcherRunner{fakeRunner: &fakeRunner{}, current: "default", liveRun: &liveRun{}},
		answer:         make(chan bool, 1),
		followed:       make(chan struct{}),
	}
	ui := newFakeTUI("", r)
	in, keys, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = keys.Close(); _ = in.Close() }()
	asked := &drawnText{text: "git push", at: make(chan struct{})}
	ui.Out = asked
	ui.In, ui.LiveInput = in, true
	if err := ui.AttachTo(context.Background(), "s1"); err != nil {
		t.Fatal(err)
	}
	<-r.followed // the gateway answers before the interface runs, as it does for real
	code := make(chan int, 1)
	go func() { code <- ui.Run(context.Background()) }()
	select {
	case <-asked.at:
	case <-r.answer:
		t.Fatal("the question was refused without being asked")
	case <-time.After(10 * time.Second):
		t.Fatal("the question was never drawn")
	}
	if _, err := keys.WriteString("y\n"); err != nil {
		t.Fatal(err)
	}
	select {
	case yes := <-r.answer:
		if !yes {
			t.Error("a yes was delivered as a no")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the question was never answered")
	}
	_ = keys.Close()
	<-code
}

// TestAHangupThatArrivesAfterTheReadFailed: the read of a terminal that is gone can fail before the
// signal is looked at. It is a hangup all the same.
func TestAHangupThatArrivesAfterTheReadFailed(t *testing.T) {
	ui, _, gone := hungUI(t)
	if ui.terminalGone() {
		t.Fatal("the terminal is in place")
	}
	gone <- syscall.SIGHUP
	if !ui.terminalGone() {
		t.Error("the hangup was not seen")
	}
}

// TestAWaitForAKeyEndsWithItsContext: a shutdown ends the wait, and it is not a hangup.
func TestAWaitForAKeyEndsWithItsContext(t *testing.T) {
	ui, _, _ := hungUI(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, ok := ui.readByteOrCancel(ctx); ok || ui.hungUp {
		t.Errorf("key %v, hung up %v", ok, ui.hungUp)
	}
}
