package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/madkoding/motita/internal/agent"
)

// shownWhileRunning waits for the open block of a turn awaited in place to show want, reading it
// on the loop (through post) so the read is not a race with the turn writing it. It then ends the
// turn with the answer.
func shownWhileRunning(t *testing.T, tu *TUI, lr *liveRunner, want string) {
	t.Helper()
	<-lr.started
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		seen := make(chan string, 1)
		tu.post(func() { seen <- tu.messages[len(tu.messages)-1].Text })
		if got := <-seen; got == want {
			lr.release <- runOutcome{result: "The answer is final."}
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Errorf("the open block never showed %q", want)
	lr.release <- runOutcome{result: "The answer is final."}
}

// TestTheAnswerIsShownWhileItIsWritten: the snapshots of the answer used to be dropped, and the
// open block showed only the spinner until the turn ended. Each one now replaces the block's text;
// a snapshot that only says the answer starts again leaves the words on screen until new ones come.
func TestTheAnswerIsShownWhileItIsWritten(t *testing.T) {
	for name, run := range map[string]func(*TUI, context.Context, string){
		"plan": (*TUI).runPlan,
		"task": (*TUI).runTask,
	} {
		t.Run(name, func(t *testing.T) {
			lr := newLiveRunner()
			lr.progress = []string{
				agent.AnswerPrefix + "The ans",
				agent.AnswerPrefix + "The answer is",
				agent.AnswerPrefix,
			}
			tu := newFakeTUI("", lr)
			tu.ownView()
			go shownWhileRunning(t, tu, lr, "The answer is")
			run(tu, context.Background(), "explain")
			if got := tu.messages[len(tu.messages)-1]; got.Text != "The answer is final." || got.Pending {
				t.Errorf("the settled block = %+v", got)
			}
			if strings.Contains(messageTexts(tu), "The ans\n") {
				t.Errorf("a snapshot was kept as a line of its own:\n%s", messageTexts(tu))
			}
		})
	}
}

// TestAFollowedRunShowsTheAnswerBeingWritten: the snapshots grow in the run's one block, what was
// written before a tool goes with the steps, and the outcome settles the block.
func TestAFollowedRunShowsTheAnswerBeingWritten(t *testing.T) {
	tu := newFakeTUI("", &fakeRunner{})
	tu.beginTurn()
	tu.openWork()
	for _, line := range []string{"Let me", "Let me look", ""} {
		tu.addProgress(agent.AnswerPrefix + line)
	}
	if len(tu.messages) != 1 || tu.messages[0].Text != "Let me look" {
		t.Fatalf("messages = %+v", tu.messages)
	}
	tu.addProgress("[using tool: grep]")
	tu.addProgress(agent.AnswerPrefix + "The answer is")
	log := tu.messages[0].Log
	if got := logText(log); tu.messages[0].Text != "The answer is" || got != "> Let me look\nusing grep" {
		t.Fatalf("text %q, log %q", tu.messages[0].Text, got)
	}
	tu.endFollowed(runOutcome{result: "The answer is final."})
	if last := tu.messages[0]; len(tu.messages) != 1 || last.Text != "The answer is final." || last.Pending {
		t.Errorf("messages = %+v", tu.messages)
	}
	if !strings.Contains(log.summary, "1 action") || tu.busy {
		t.Errorf("summary = %q, busy = %v", log.summary, tu.busy)
	}

	// With no block of its own, the outcome is a message.
	tu.endFollowed(runOutcome{result: "alone"})
	if last := tu.messages[len(tu.messages)-1]; last.Text != "alone" {
		t.Errorf("last = %+v", last)
	}

	// Left before it ended: nothing keeps spinning.
	tu.openWork()
	tu.addProgress(agent.AnswerPrefix + "Half")
	tu.watching = &follow{leave: func() {}, done: make(chan struct{})}
	close(tu.watching.done)
	tu.leaveRuns()
	if len(tu.messages) != 2 {
		t.Errorf("messages = %+v", tu.messages)
	}
}

// logText is a turn's log as a reader of a test wants it: one line per step, "> " before what was
// said rather than done, "$ " before the command.
func logText(l *workLog) string {
	var lines []string
	for _, s := range l.steps {
		line := s.words
		if !s.action() {
			line = "> " + line
		}
		if s.command != "" {
			line = strings.TrimSpace(line + " $ " + s.command)
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}
