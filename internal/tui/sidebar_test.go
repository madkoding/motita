package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/madkoding/motita/internal/agent"
	"github.com/madkoding/motita/internal/i18n"
)

// workingTUI is an interface in the middle of a turn that has reported lines, in a window of w
// columns whose clock moves only when the test says.
func workingTUI(w int, lines ...string) (*TUI, *time.Time) {
	tu, now := pinnedTUI(i18n.EN)
	tu.Runner = &fakeRunner{cfg: configWithKey("k")}
	tu.Width, tu.Height, tu.NoColor = w, 40, true
	tu.Out = &strings.Builder{}
	tu.busy = true
	tu.startActivity()
	tu.messages = []Message{{Author: AuthorUser, Text: "do it"}}
	tu.openWork()
	for _, l := range lines {
		if !tu.takeAgents(l) {
			tu.noteActivity(l)
		}
	}
	return tu, now
}

// panelText is the panel as text, h rows of it.
func panelText(tu *TUI, h int) string {
	rows := tu.sideLines(tu.sideWidth(), h)
	for i, r := range rows {
		rows[i] = strings.TrimRight(stripANSI(r), " ")
	}
	return strings.Join(rows, "\n")
}

// TestThePanelShowsTheThinkingAndTheCommands: a line for each thought that ended, the one being
// written, and every command with how it went and the end of what it printed.
func TestThePanelShowsTheThinkingAndTheCommands(t *testing.T) {
	tu, now := workingTUI(120)
	if got := panelText(tu, 20); !strings.Contains(got, "what the model is thinking shows here") ||
		!strings.Contains(got, "what it runs shows here") {
		t.Errorf("before anything happened:\n%s", got)
	}
	tu.noteActivity("thinking: **Reading the tests**\nFirst I look at them.")
	tu.noteActivity("[using tool: read_file x_test.go]")
	if got := panelText(tu, 20); !strings.Contains(got, "· Reading the tests\n") ||
		!strings.Contains(got, "what it runs shows here") {
		t.Errorf("a tool with no command is not listed as one:\n%s", got)
	}
	tu.noteActivity("doing: Running the tests\nrunning: go test ./...")
	*now = now.Add(3 * time.Second)
	tu.noteActivity("output (exit 1):\nline 1\nline 2\nline 3\nline 4\nline 5\n--- FAIL: TestX\n\tboom")
	tu.takeAgents(agent.LivePrefix + "The assertion is inverted.\n$ sed -n 1,20p x_test.go")
	tu.noteActivity("doing: Reading a file\nrunning: sed -n 1,20p x_test.go")
	tu.takeAgents(agent.LivePrefix + "Now I know the cause")
	got := panelText(tu, 24)
	for _, want := range []string{
		"THINKING", "· Reading the tests", "· The assertion is inverted.", "Now I know the cause",
		"COMMANDS  2", "x go test ./...", "exit 1  3s", "--- FAIL: TestX", "    boom",
		"sed -n 1,20p x_test.go",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the panel must say %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "line 2") || strings.Contains(got, "$ sed") {
		t.Errorf("an old failure shows only its end, and a command is not a thought:\n%s", got)
	}
	// The thinking and the commands are only there: the conversation has the steps in words.
	chat := stripANSI(strings.Join(tu.chatLines(tu.conversationWidth()), "\n"))
	if !strings.Contains(chat, "Running the tests") || strings.Contains(chat, "go test ./...") {
		t.Errorf("the conversation:\n%s", chat)
	}
}

// TestThePanelTakesRoomOnlyWhereThereIsSome: a narrow window has no panel, and its steps carry the
// command; a wide one bounds it.
func TestThePanelTakesRoomOnlyWhereThereIsSome(t *testing.T) {
	for w, want := range map[int]int{80: 0, 99: 0, 100: 36, 120: 43, 300: sideWidest} {
		tu, _ := workingTUI(w, "doing: Running the tests\nrunning: go test ./...")
		if got := tu.sideWidth(); got != want {
			t.Errorf("%d columns: a panel of %d, want %d", w, got, want)
		}
		lines, _ := tu.layout(w, 30)
		for i, l := range lines {
			if visibleLen(l) > w-1 {
				t.Errorf("%d columns: row %d is %d wide", w, i, visibleLen(l))
			}
		}
		if text := stripANSI(strings.Join(lines, "\n")); strings.Count(text, "go test ./...") != 1 {
			t.Errorf("%d columns: the command must be on screen once:\n%s", w, text)
		}
	}
	tu, _ := workingTUI(120)
	tu.messages = nil
	if tu.sideWidth() != 0 || tu.sideCols() != 0 {
		t.Error("a conversation with no work has no panel")
	}
}

// TestThePanelMovesOnItsOwn: Shift+arrows and the wheel over it move the panel and leave the
// conversation where it is; it says how much is above.
func TestThePanelMovesOnItsOwn(t *testing.T) {
	tu, _ := workingTUI(120)
	for i := range 30 {
		tu.noteActivity(fmt.Sprintf("doing: Running command %d\nrunning: echo %d", i, i))
		tu.noteActivity("output (exit 0):\n")
	}
	if got := panelText(tu, 20); !strings.Contains(got, "echo 29") || !strings.Contains(got, "above") {
		t.Fatalf("the newest is shown:\n%s", got)
	}
	tu.handleRawKey(keySideUp)
	if got := panelText(tu, 20); strings.Contains(got, "echo 29") || tu.scroll != 0 {
		t.Errorf("one row up (conversation at %d):\n%s", tu.scroll, got)
	}
	tu.handleRawKey(keySideDown)
	tu.handleRawKey(keySideDown)
	if tu.sideScroll != 0 {
		t.Errorf("it stops at the newest, at %d", tu.sideScroll)
	}
	tu.scrollSide(1000)
	if tu.sideScroll != 30 { // a row for each command
		t.Errorf("it stops at the oldest, at %d", tu.sideScroll)
	}
	if got := panelText(tu, 20); !strings.Contains(got, "echo 0") {
		t.Errorf("the oldest:\n%s", got)
	}
	tu.sideScroll = 0
	tu.wheel("\x1b[<64;110;5M", 3)
	if tu.sideScroll != 3 || tu.scroll != 0 {
		t.Errorf("the wheel over the panel moved it to %d and the conversation to %d", tu.sideScroll, tu.scroll)
	}
	padBody(tu, 80)
	tu.wheel("\x1b[<64;5;5M", 3)
	if tu.sideScroll != 3 || tu.scroll != 3 {
		t.Errorf("the wheel over the conversation: panel %d, conversation %d", tu.sideScroll, tu.scroll)
	}
	if got := mouseColumn("\x1b[<64M"); got != 0 {
		t.Errorf("a report without a column = %d", got)
	}
	tu.messages = nil
	tu.scrollSide(5)
	if tu.sideScroll != 0 {
		t.Errorf("no panel, nothing to move: %d", tu.sideScroll)
	}
}

// TestThePanelIsHiddenAndShown: Ctrl+B and /sidebar, with a word when the result cannot be seen.
func TestThePanelIsHiddenAndShown(t *testing.T) {
	last := func(tu *TUI) string { return tu.messages[len(tu.messages)-1].Text }
	tu, _ := workingTUI(120)
	tu.toggleSidebar()
	if tu.sideWidth() != 0 {
		t.Error("it must be hidden")
	}
	commandActions["/sidebar"](tu, t.Context(), "")
	if tu.sideWidth() == 0 || last(tu) != "" {
		t.Errorf("it must be back, with nothing to say: %q", last(tu))
	}
	tu.messages = nil
	tu.toggleSidebar()
	if got := last(tu); got != "The side panel is off." {
		t.Errorf("off: %q", got)
	}
	tu.toggleSidebar()
	if got := last(tu); !strings.Contains(got, "it opens with the next message") {
		t.Errorf("on: %q", got)
	}
	tu.Width = 80
	tu.toggleSidebar()
	if got := last(tu); !strings.Contains(got, "at least 100 columns; this one has 80") || tu.sideHidden {
		t.Errorf("no room: %q", got)
	}
}

// TestThePanelListsTheAgents: the run's background agents have a part of their own, until the
// panel that is all about them opens.
func TestThePanelListsTheAgents(t *testing.T) {
	tu, _ := workingTUI(120, agent.AgentsLine(sampleAgents()))
	got := panelText(tu, 30)
	if !strings.Contains(got, "AGENTS  1 running") || !strings.Contains(got, "update the docs") ||
		strings.Contains(got, "add the counter") {
		t.Errorf("the agents:\n%s", got)
	}
	if n := len(strings.Split(got, "\n")); n != 30 {
		t.Errorf("the panel is %d rows, want 30", n)
	}
	if rows := tu.sideAgents(40, 4); len(rows) != 4 {
		t.Errorf("capped to %d rows, want 4", len(rows))
	}
	tu.agentsOpen = true
	if rows := tu.sideAgents(40, 10); rows != nil {
		t.Errorf("with their panel open: %q", rows)
	}
}

// TestAStepLightsUpAndFlashes: a step starts in its colour, flashes in the one it ended with, and
// settles; the panel does the same with its command.
func TestAStepLightsUpAndFlashes(t *testing.T) {
	tu, _, now := movingTUI(120, 40)
	tu.busy = true
	tu.startActivity()
	tu.openWork()
	tu.noteActivity("doing: Reading a file\nrunning: cat x")
	*now = now.Add(arriveFade)
	s := &tu.act.log.steps[0]
	running, command := tu.stepLine(*s, 60), tu.commandLine(*s, 40)
	tu.noteActivity("output (exit 0):\nhi")
	*now = now.Add(flashFade / 3)
	flash, flashed := tu.stepLine(*s, 60), tu.commandLine(*s, 40)
	*now = now.Add(flashFade)
	quiet, quieter := tu.stepLine(*s, 60), tu.commandLine(*s, 40)
	if running == flash || flash == quiet || command == flashed || flashed == quieter {
		t.Error("each moment of a step must look its own way")
	}
	if stripANSI(flash) != stripANSI(quiet) {
		t.Errorf("only the colour moves: %q, %q", stripANSI(flash), stripANSI(quiet))
	}
}
