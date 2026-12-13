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

// TestAFollowedRunDoesNotKeepAnswerSnapshots: a followed run writes every line as a frozen block,
// and a snapshot there would pile up a word at a time.
func TestAFollowedRunDoesNotKeepAnswerSnapshots(t *testing.T) {
	tu := newFakeTUI("", &fakeRunner{})
	tu.addProgress(agent.AnswerPrefix + "The ans")
	if len(tu.messages) != 0 {
		t.Errorf("the snapshot was kept: %+v", tu.messages)
	}
}
