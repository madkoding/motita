package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/madkoding/motita/internal/agent"
	"github.com/madkoding/motita/internal/i18n"
)

// chatText is the conversation as text.
func chatText(tu *TUI) string {
	rows := tu.chatLines(tu.conversationWidth())
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = strings.TrimRight(stripANSI(r), " ")
	}
	return strings.Join(out, "\n")
}

// TestTheWorkIsToldInTheConversation: what the agent will do, with its plan and what is left of the
// round, and what it is doing, each step with how it went and how long it took. When it ends the
// same block says what it did.
func TestTheWorkIsToldInTheConversation(t *testing.T) {
	tu, now := workingTUI(120,
		"understood: fix the failing test",
		"thinking: plan:\n1. read the test  ->  cat x_test.go\n2) fix it "+strings.Repeat("and check ", 12)+"\nnot a step",
		"thinking: done means:\n- the tests pass\n- nothing else changed",
		"assuming: the test is right",
		"doing: Reading a file\nrunning: cat x_test.go",
	)
	tu.takeAgents(agent.NextLine([]string{"Editing a file", "Running the tests"}))
	*now = now.Add(2 * time.Second)
	got := chatText(tu)
	for _, want := range []string{
		"What it will do", "fix the failing test", "1  read the test\n", "2  fix it",
		"Done when: the tests pass; nothing else changed",
		"What it is doing", "assuming: the test is right", "Reading a file", " 2s",
		"° Editing a file", "° Running the tests",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("must say %q:\n%s", want, got)
		}
	}
	if strings.Count(got, "What it will do") != 1 {
		t.Errorf("one title for the plan and the round:\n%s", got)
	}
	tu.noteActivity("output (exit 0):\nok")
	tu.noteActivity("doing: Editing a file\nrunning: sed -i s/a/b/ x.go")
	if next := tu.act.log.next; !slices.Equal(next, []string{"Running the tests"}) {
		t.Errorf("what started is not ahead any more: %q", next)
	}
	tu.noteActivity("output (exit 2):\nno")
	tu.noteActivity(retryLine(t))
	tu.noteActivity("running: go test ./...")
	tu.closeTurn(context.Canceled)
	got = chatText(tu)
	for _, want := range []string{"What it did  - stopped after 2s · 3 actions", "√ Reading a file", "x Editing a file",
		"That did not pass; trying again.", "- go test ./..."} {
		if !strings.Contains(got, want) {
			t.Errorf("must say %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "° ") {
		t.Errorf("nothing is ahead of a turn that ended:\n%s", got)
	}
}

// retryLine is a line the agent sends when a step did not pass and is tried again.
func retryLine(t *testing.T) string {
	t.Helper()
	for _, l := range []string{"attempt 1 did not pass: x", "retrying: x", "attempt 1 failed: x",
		"the anchor did not pass; trying again"} {
		if agent.IsRetryLine(l) {
			return l
		}
	}
	t.Fatal("no retry line is known")
	return ""
}

// TestWithoutAPlanTheRoundIsWhatItWillDo: a turn that goes straight to work says what is ahead of
// it in the round.
func TestWithoutAPlanTheRoundIsWhatItWillDo(t *testing.T) {
	tu, _ := workingTUI(80, "doing: Reading a file\nrunning: cat a")
	tu.takeAgents(agent.NextLine([]string{"Reading a file", "Editing a file"}))
	got := chatText(tu)
	if strings.Index(got, "What it is doing") > strings.Index(got, "What it will do") ||
		!strings.Contains(got, "° Editing a file") {
		t.Errorf("conversation:\n%s", got)
	}
	// In a narrow window, which has no panel, the step carries its command.
	if !strings.Contains(got, "Reading a file · cat a") {
		t.Errorf("the command must be beside its step:\n%s", got)
	}
	// A line of a run that keeps no log changes nothing.
	tu.act.log = nil
	if !tu.takeAgents(agent.LivePrefix+"x") || !tu.takeAgents(agent.NextLine([]string{"y"})) {
		t.Error("a snapshot is consumed all the same")
	}
	tu.noteWork("you: hello")
}

// TestALongTurnShowsItsLastSteps: the older steps are counted, unless every action was asked for;
// what the agent said is always there.
func TestALongTurnShowsItsLastSteps(t *testing.T) {
	tu, _ := workingTUI(120)
	tu.act.log.note("First I look around.")
	for i := range 9 {
		tu.noteActivity(fmt.Sprintf("doing: step %d\nrunning: echo %d", i, i))
	}
	got := chatText(tu)
	if !strings.Contains(got, "… 3 earlier steps") || strings.Contains(got, "step 2") ||
		!strings.Contains(got, "step 3") || !strings.Contains(got, "First I look around.") {
		t.Errorf("the last steps:\n%s", got)
	}
	tu.ShowActions = true
	if got := chatText(tu); strings.Contains(got, "earlier") || !strings.Contains(got, "step 0") {
		t.Errorf("all of them:\n%s", got)
	}
}

// TestAThoughtIsSummedUpInALine: its last heading, or its first sentence, bounded, and never twice.
func TestAThoughtIsSummedUpInALine(t *testing.T) {
	for in, want := range map[string]string{
		"**Reading**\nblah\n\n**Fixing the cause**\nmore": "Fixing the cause",
		"## A heading\ntext":                              "A heading",
		"I look at `main.go` first. Then the tests.":      "I look at main.go first.",
		"one line\nanother":                               "one line",
		"no end at all":                                   "no end at all",
		"$ cat x\n$ cat y":                                "",
		"Words first.\n$ cat x":                           "Words first.",
	} {
		if got := thoughtLine(in); got != want {
			t.Errorf("thoughtLine(%q) = %q, want %q", in, got, want)
		}
	}
	if got := thoughtLine(strings.Repeat("word ", 90)); visibleLen(got) > thoughtWidth || !strings.HasSuffix(got, "…") {
		t.Errorf("a long one = %q", got)
	}
	var l workLog
	l.think("")
	for i := range thoughtsKept + 5 {
		l.think(fmt.Sprintf("thought %d", i))
		l.think(fmt.Sprintf("thought %d", i))
	}
	if len(l.thoughts) != thoughtsKept || l.thoughts[0] != "thought 5" {
		t.Errorf("%d thoughts kept, from %q", len(l.thoughts), l.thoughts[0])
	}
}

// TestAResultWithNoStepIsNobodys: output that comes when no step runs is not given to another one,
// and an empty note is not a note.
func TestAResultWithNoStepIsNobodys(t *testing.T) {
	tu, _ := workingTUI(120, "output (exit 0):\nx", "running: true", "output (exit 0):\n", "output (exit 1):\nlate")
	tu.act.log.note("  ")
	if l := tu.act.log; len(l.steps) != 1 || l.steps[0].state != stepDone || l.steps[0].output != nil {
		t.Errorf("steps = %+v", l.steps)
	}
	if got := shortCommand("echo   a\n  b " + strings.Repeat("x", 80)); visibleLen(got) != activityWidth ||
		!strings.HasPrefix(got, "echo a b xx") || !strings.HasSuffix(got, "…") {
		t.Errorf("a long command = %q", got)
	}
}

// TestAToolSaidInWordsIsOneStep: a plan says what a tool is for and then names it. That is one step,
// with the tool as how it is done.
func TestAToolSaidInWordsIsOneStep(t *testing.T) {
	tu, _ := workingTUI(120, "doing: Reading the parser", "[using tool: read_file path=parser.go]",
		"[using tool: list_directory path=.]", "doing: Writing a file", "running: ls")
	if got := logText(tu.act.log); got != "Reading the parser $ read_file path=parser.go\nusing list_directory path=.\n"+
		"Writing a file\n$ ls" || tu.act.actions != 4 {
		t.Errorf("%d actions:\n%s", tu.act.actions, got)
	}
}

// TestWhatWasSaidIsNotAlsoAThought: a plan reports the words it says before a tool as a thought as
// well, and they are on screen once.
func TestWhatWasSaidIsNotAlsoAThought(t *testing.T) {
	tu, _ := workingTUI(120, "thinking: The cause is upstream. More.")
	tu.messages[len(tu.messages)-1].Text = "Let me look. Now."
	tu.noteActivity("thinking: Let me look. Now.")
	tu.noteActivity("doing: Reading a file\nrunning: cat x")
	l := tu.act.log
	if !slices.Equal(l.thoughts, []string{"The cause is upstream."}) || l.steps[0].words != "Let me look. Now." {
		t.Errorf("thoughts %q, steps %+v", l.thoughts, l.steps)
	}
}

// TestAnAnswerIsFiledUnderItsCommand: the wait for the person is not the command's time, and one that
// was refused did not run, so it is not said to have gone well.
func TestAnAnswerIsFiledUnderItsCommand(t *testing.T) {
	for v, want := range map[verdict]string{verdictApproved: "√ Cleaning up", verdictRejected: "- Cleaning up"} {
		tu, now := workingTUI(120, "doing: Cleaning up\nrunning: rm -rf x")
		*now = now.Add(time.Minute)
		tu.recordConfirm(agent.ApprovalRequest{Command: "rm -rf x"}, v)
		tu.noteActivity("doing: Looking around\nrunning: ls")
		got := chatText(tu)
		if !strings.Contains(got, want) || !strings.Contains(got, "by the user] rm -rf x") || strings.Contains(got, "1m") {
			t.Errorf("want %q:\n%s", want, got)
		}
	}
}

// TestALineAboutTheWorkIsNotTheAnswer: what a plan's run reports goes to the log, and what is left
// is the answer's text.
func TestALineAboutTheWorkIsNotTheAnswer(t *testing.T) {
	tu, _ := workingTUI(120)
	i := len(tu.messages) - 1
	for _, line := range []string{"[thinking...]", "planning...", "deciding action (round 1/20)...", "running: ls",
		"output (exit 0):\nx", "thinking: hm", "assuming: x", retryLine(t), "The ", "answer", agent.AnswerPrefix} {
		tu.planLine(i, line)
	}
	if got := tu.messages[i].Text; got != "The answer" {
		t.Errorf("the block says %q", got)
	}
	tu.planLine(i, agent.AnswerPrefix+"The whole answer")
	if got := tu.messages[i].Text; got != "The whole answer" {
		t.Errorf("the block says %q", got)
	}
	for _, c := range []struct {
		out           runOutcome
		written, want string
	}{
		{runOutcome{err: context.Canceled}, "", "cancelled."},
		{runOutcome{err: errors.New("boom")}, "", "error: boom"},
		{runOutcome{result: "42"}, "partial", "42"},
		{runOutcome{}, "streamed", "streamed"},
		{runOutcome{}, " ", "nothing to show"},
	} {
		if got := tu.planAnswer(c.out, c.written); !strings.Contains(got, c.want) {
			t.Errorf("%+v with %q = %q, want %q", c.out, c.written, got, c.want)
		}
	}
}

// TestTheNameIsDrawnWhereThereIsRoom: the first screen carries the program's name, except in a
// window with no rows for it.
func TestTheNameIsDrawnWhereThereIsRoom(t *testing.T) {
	tu, _ := pinnedTUI(i18n.EN)
	tu.Runner = &fakeRunner{cfg: configWithKey("k")}
	tu.NoColor = true
	tu.charMode, tu.home = true, 2
	for h, want := range map[int]bool{40: true, minHeight: false} {
		tu.Width, tu.Height = 80, h
		text := chatText(tu)
		if got := strings.Contains(text, wordmark[1]); got != want {
			t.Errorf("%d rows: drawn %v, want %v", h, got, want)
		}
		if row := strings.Split(text, "\n")[tu.homeRow]; !strings.Contains(row, tu.homeRows()[1][0]) {
			t.Errorf("%d rows: the highlighted row is said to be %q", h, row)
		}
	}
}
