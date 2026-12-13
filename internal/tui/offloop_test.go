package tui

import (
	"context"
	"strings"
	"testing"
	"time"
)

// slowRunner is a liveRunner whose catalogue, report and steering wait until the test lets them
// answer, the way a gateway that is slow to reply does.
type slowRunner struct {
	*liveRunner
	modelsAsked, reportAsked, steerAsked chan struct{}
	answer                               chan struct{}
}

func newSlowRunner() *slowRunner {
	return &slowRunner{
		liveRunner:  newLiveRunner(),
		modelsAsked: make(chan struct{}, 1),
		reportAsked: make(chan struct{}, 1),
		steerAsked:  make(chan struct{}, 1),
		answer:      make(chan struct{}),
	}
}

func (r *slowRunner) RunModels(ctx context.Context) (string, error) {
	r.modelsAsked <- struct{}{}
	select {
	case <-r.answer:
		return "slow-model-1", nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func (r *slowRunner) ConversationReport() string {
	r.reportAsked <- struct{}{}
	<-r.answer
	return "slow report"
}

func (r *slowRunner) Steer(string) bool {
	r.steerAsked <- struct{}{}
	<-r.answer
	return true
}

// waitView waits until the conversation shows s.
func waitView(t *testing.T, tu *TUI, s string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !tu.viewContains(s) {
		if time.Now().After(deadline) {
			t.Fatalf("%q never appeared: %+v", s, tu.messagesSnapshot())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// fastOffLoop makes offLoop hand a slow answer to the loop at once instead of after a wait.
func fastOffLoop(t *testing.T) {
	t.Helper()
	prev := offLoopWait
	offLoopWait = time.Millisecond
	t.Cleanup(func() { offLoopWait = prev })
}

// /models with no turn in flight is a turn of its own: the keys are read while the catalogue is
// asked for, and Escape stops it (T13).
func TestEscapeStopsASlowCatalogue(t *testing.T) {
	r := newSlowRunner()
	tu, keys := newLiveTUI(r)
	done := runLive(context.Background(), tu)

	keys.Write([]byte("/models\n"))
	waitOn(t, r.modelsAsked, "the catalogue to be asked for")
	keys.Write([]byte{0x1b})
	waitView(t, tu, "the catalogue could not be read")
	keys.Close()
	waitOn(t, done, "the interface to exit")
}

// The catalogue is bounded: a provider that never answers ends in a reason, not a frozen turn.
func TestASlowCatalogueTimesOut(t *testing.T) {
	prev := modelsTimeout
	modelsTimeout = 20 * time.Millisecond
	t.Cleanup(func() { modelsTimeout = prev })

	r := newSlowRunner()
	tu, keys := newLiveTUI(r)
	done := runLive(context.Background(), tu)
	keys.Write([]byte("/models\n"))
	waitView(t, tu, "deadline exceeded")
	keys.Close()
	waitOn(t, done, "the interface to exit")
}

// During a turn, steering, the catalogue and the report are answered beside it: each call returns
// while the runner still waits, and the answers are applied by the loop when they arrive (T13).
func TestSlowCallsDuringATurnDoNotHoldTheLoop(t *testing.T) {
	fastOffLoop(t)
	r := newSlowRunner()
	tu, keys := newLiveTUI(r)
	tu.charMode = true
	ctx := context.Background()

	tu.runTask(ctx, "first")
	waitOn(t, r.started, "the task")
	returned := make(chan struct{})
	go func() {
		tu.queue("also this")
		tu.runModels(ctx)
		tu.sessionReport()
		close(returned)
	}()
	waitOn(t, returned, "the three calls to return while the runner waits")
	waitOn(t, r.steerAsked, "the steering")
	waitOn(t, r.modelsAsked, "the catalogue")
	waitOn(t, r.reportAsked, "the report")

	close(r.answer)
	deadline := time.Now().Add(5 * time.Second)
	want := []string{"Added to the turn in progress", "slow-model-1", "slow report"}
	for !allShown(tu, want) && time.Now().Before(deadline) {
		got := driveLoop(ctx, tu)
		time.Sleep(time.Millisecond)
		keys.Write([]byte("x"))
		waitOn(t, got, "the loop to return")
	}
	if !allShown(tu, want) {
		t.Fatalf("the late answers were not applied: %+v", tu.messagesSnapshot())
	}
	go func() { r.release <- runOutcome{result: "one"} }()
	settle(t, tu, keys)
}

func allShown(tu *TUI, texts []string) bool {
	for _, s := range texts {
		if !tu.viewContains(s) {
			return false
		}
	}
	return true
}

// Without character mode there is no loop to hand a late answer to, so it is awaited in place.
func TestWithoutCharacterModeTheReportIsAwaited(t *testing.T) {
	fastOffLoop(t)
	r := newSlowRunner()
	tu, _ := newLiveTUI(r)
	go func() { <-r.reportAsked; close(r.answer) }()
	tu.sessionReport()
	if !tu.viewContains("slow report") {
		t.Errorf("the report was not shown: %+v", tu.messagesSnapshot())
	}
}

// /session with no turn: the report is read beside the loop, which keeps reading keys (T13).
func TestASlowReportDoesNotHoldTheKeys(t *testing.T) {
	fastOffLoop(t)
	r := newSlowRunner()
	tu, keys := newLiveTUI(r)
	done := runLive(context.Background(), tu)

	keys.Write([]byte("/session\n"))
	waitOn(t, r.reportAsked, "the report to be asked for")
	keys.Write([]byte("a task meanwhile\n"))
	if got := waitOn(t, r.started, "the task typed while the report waited"); got != "a task meanwhile" {
		t.Fatalf("started %q", got)
	}
	close(r.answer)
	waitView(t, tu, "slow report")
	r.release <- runOutcome{result: "ok"}
	keys.Close()
	waitOn(t, done, "the interface to exit")
	if !strings.Contains(messageTexts(tu), "slow report") {
		t.Error("the report was lost")
	}
}
