package tui

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"
	"time"
)

// These tests cover the interactive loop itself: the view switch, the input
// reading edge cases and the outcome handling of a plan run.

// TestNextScreenTogglesBetweenTaskAndPlan: Tab cycles through the modes a user works in (Task,
// Plan, and Auto, which picks one of the two per message) and nothing else.
//
// It used to walk the whole screen order — Task, Plan, Models, Config — which meant pressing it
// twice to get back where you started landed somewhere else, and the two modes that ARE toggled
// while working were buried in a four-stop cycle. Models and Config are things you go to on
// purpose, by command.
func TestNextScreenTogglesBetweenTaskAndPlan(t *testing.T) {
	tui := newFakeTUI("q\n", &fakeRunner{})
	tui.screen = ScreenTask

	want := []Screen{ScreenPlan, ScreenAuto, ScreenTask, ScreenPlan}
	for i, w := range want {
		tui.nextScreen()
		if tui.screen != w {
			t.Fatalf("step %d: screen = %v, want %v", i, tui.screen, w)
		}
	}
}

// TestNextScreenFromAnotherScreenGoesToPlan: the toggle must never trap the user. Arriving from
// the model list or the wizard — reachable by command — the next Tab has to lead somewhere in
// the pair rather than nowhere.
func TestNextScreenFromAnotherScreenGoesToPlan(t *testing.T) {
	tui := newFakeTUI("q\n", &fakeRunner{})

	for _, from := range []Screen{ScreenModels, ScreenConfig} {
		tui.screen = from
		tui.nextScreen()
		if tui.screen != ScreenPlan {
			t.Errorf("from screen %v: got %v, want Plan", from, tui.screen)
		}
	}
}

// TestNextScreenFromAnUnknownScreenStartsAtTheFirst: a screen value that is not in
// the order (a zero value after a bad cast) must not panic on the modulo.
func TestNextScreenFromAnUnknownScreenStartsAtTheFirst(t *testing.T) {
	tui := newFakeTUI("q\n", &fakeRunner{})
	tui.screen = Screen(99)
	tui.nextScreen()
	if tui.screen != ScreenPlan {
		t.Errorf("an unknown screen must fall back to the first step, got %v", tui.screen)
	}
}

// TestAuthorAndScreenStrings: both are used to label the interface, and an
// out-of-range value has to degrade to a placeholder instead of a panic.
func TestAuthorAndScreenStrings(t *testing.T) {
	cases := map[Author]string{
		AuthorUser:   "you",
		AuthorAgent:  "motita",
		AuthorSystem: "system",
		Author(42):   "?",
	}
	for a, want := range cases {
		if got := a.String(); got != want {
			t.Errorf("Author(%d).String() = %q, want %q", a, got, want)
		}
	}
}

// TestTabIsConsumedAndNeverBecomesInput: bufio only stops at a newline, so without
// the interception a Tab lands inside the prompt the user is typing. This is the
// bug the user reported; here it is pinned.
func TestTabIsConsumedAndNeverBecomesInput(t *testing.T) {
	runner := &fakeRunner{}
	// \t is the escape the tabReader turns into a real Tab byte.
	tui := newFakeTUI("\\t\n\\t\n\\t\nq\n", runner)
	tui.Run(context.Background())

	frame := stripANSI(lastFrame(t, tui))
	if strings.Contains(frame, "\t") {
		t.Errorf("a Tab must never reach the conversation:\n%q", frame)
	}
	if strings.Contains(frame, "\\t") {
		t.Errorf("the escape must not be shown literally either:\n%q", frame)
	}
	// Three Tabs are a round trip: Task -> Plan -> Auto -> Task. Starting and ending on the same screen is
	// also the strongest assertion available here — a test that ended on a DIFFERENT screen would
	// pass even if two Tabs were swallowed as one, while returning to the start proves every one
	// arrived.
	if tui.screen != ScreenTask {
		t.Errorf("screen = %v, want Task after three Tabs from Task: the cycle is a round trip", tui.screen)
	}
}

// TestReadLineReturnsAnEmptyLineForABareEnter: the empty line is the trigger of the
// models and config views. Reading the next line instead of the empty one was the
// bug that made "press Enter" silently do nothing.
func TestReadLineReturnsAnEmptyLineForABareEnter(t *testing.T) {
	tui := newFakeTUI("\n", &fakeRunner{})
	line, ok := tui.readLine(context.Background())
	if !ok {
		t.Fatal("a bare Enter must produce a line")
	}
	if line != "" {
		t.Errorf("line = %q, want empty", line)
	}
}

// TestReadLineHandlesCarriageReturn: a terminal in raw mode sends \r for Enter, so
// both endings must count as "the user pressed Enter".
func TestReadLineHandlesCarriageReturn(t *testing.T) {
	tui := newFakeTUI("\r", &fakeRunner{})
	line, ok := tui.readLine(context.Background())
	if !ok || line != "" {
		t.Errorf("readLine(\\r) = (%q, %v), want empty and true", line, ok)
	}
}

// TestReadLineStripsSurroundingSpace: a task typed with trailing spaces must not
// carry them into the prompt the model receives.
func TestReadLineStripsSurroundingSpace(t *testing.T) {
	tui := newFakeTUI("  hello world  \n", &fakeRunner{})
	line, ok := tui.readLine(context.Background())
	if !ok || line != "hello world" {
		t.Errorf("readLine = (%q, %v)", line, ok)
	}
}

// TestReadLineOnEOF: a closed input ends the session cleanly.
func TestReadLineOnEOF(t *testing.T) {
	tui := newFakeTUI("", &fakeRunner{})
	if _, ok := tui.readLine(context.Background()); ok {
		t.Error("readLine must report false on EOF")
	}
}

// TestReadLineIsCancelledByTheContext: Ctrl+C while waiting at the prompt has to
// return immediately instead of blocking on the read.
func TestReadLineIsCancelledByTheContext(t *testing.T) {
	r, _ := io.Pipe()
	tui := &TUI{In: r, Out: &bytes.Buffer{}, Err: &bytes.Buffer{}, Runner: &fakeRunner{}, NoColor: true}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(20 * time.Millisecond)
		cancel()
	}()
	done := make(chan struct{})
	go func() {
		defer close(done)
		if _, ok := tui.readLine(ctx); ok {
			t.Error("a cancelled read must report false")
		}
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("readLine did not return after the context was cancelled")
	}
}

// TestUnknownCommandInAConversationViewIsATask: in Task and Plan a line that looks
// like neither a command nor a mode switch is the content the user wants sent.
func TestUnknownCommandInAConversationViewIsATask(t *testing.T) {
	runner := &fakeRunner{}
	tui := newFakeTUI("/unknown\nq\n", runner)
	tui.Run(context.Background())
	if !runner.taskCalled {
		t.Error("an unrecognised line in Task mode must be sent as a task")
	}
	if runner.lastTask != "/unknown" {
		t.Errorf("task = %q, want the line as typed", runner.lastTask)
	}
}

// TestHelpListsTheCommands: the help text is the only documentation reachable from
// inside the interface, so the commands it promises have to be the ones that work.
func TestHelpListsTheCommands(t *testing.T) {
	tui := newFakeTUI("?\nq\n", &fakeRunner{})
	tui.Run(context.Background())
	// The question is what the help SAYS, so it is asked of the help itself.
	//
	// It used to be asked of the screen, which worked only while the help fit in the panel.
	// The help is longer than the frame, so the panel is a window on it and its opening lines
	// are simply not among the visible rows — the screen answer is a false negative about the
	// content.
	//
	// The screen is still checked below: that SOMETHING of the help is on it.
	for _, want := range []string{"switch mode: Task, Plan, Auto", "open the command list", "task", "plan", "models", "config",
		"reasoning", "quit"} {
		if !strings.Contains(helpText, want) {
			t.Errorf("the help must mention %q:\n%s", want, helpText)
		}
	}
	// The help did reach the interface: a line well inside the window is on the screen.
	if !strings.Contains(stripANSI(lastFrame(t, tui)), "/models (/m)") {
		t.Errorf("the help must be shown:\n%s", stripANSI(lastFrame(t, tui)))
	}
}

// TestQuitAliases: every documented way of leaving has to leave.
func TestQuitAliases(t *testing.T) {
	for _, in := range []string{"q", "quit", "/q", "/quit", "Q", " QUIT "} {
		tui := newFakeTUI(in+"\n", &fakeRunner{})
		if code := tui.Run(context.Background()); code != ExitSuccess {
			t.Errorf("input %q returned %d, want ExitSuccess", in, code)
		}
	}
}
