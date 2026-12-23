package tui

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/madkoding/motita/internal/agent"
	"github.com/madkoding/motita/internal/steer"
)

// gatewayRunner is a runner behind a gateway: its turns are a liveRunner's, and the test says what
// the gateway does with a message and which runs it has in flight.
type gatewayRunner struct {
	*liveRunner
	mu       sync.Mutex
	outcome  steer.Outcome
	sent     []string
	session  string
	live     string
	stops    int
	followed chan string
	finish   chan runOutcome
	ask      agent.Approver
}

func newGatewayRunner(outcome steer.Outcome) *gatewayRunner {
	return &gatewayRunner{liveRunner: newLiveRunner(), outcome: outcome, session: "default",
		followed: make(chan string, 4), finish: make(chan runOutcome)}
}

func (r *gatewayRunner) Steer(text string) steer.Outcome {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sent = append(r.sent, text)
	return r.outcome
}

func (r *gatewayRunner) messages() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.sent...)
}

func (r *gatewayRunner) runs(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.live = id
}

func (r *gatewayRunner) LiveRun(context.Context) (LiveRun, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return LiveRun{RunID: r.live}, r.live != "", nil
}

func (r *gatewayRunner) FollowRun(ctx context.Context, progress func(string, ...any)) (string, error) {
	r.mu.Lock()
	id, ask := r.live, r.ask
	r.mu.Unlock()
	r.followed <- id
	if ask != nil {
		_, _ = ask(ctx, agent.ApprovalRequest{Command: "make deploy"})
	}
	select {
	case out := <-r.finish:
		r.runs("")
		return out.result, out.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func (r *gatewayRunner) CancelRun(context.Context) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stops++
	return true, nil
}

func (r *gatewayRunner) CurrentSession() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.session
}

func (r *gatewayRunner) SwitchSession(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.session = id
	return nil
}

func (r *gatewayRunner) ListSessions(context.Context) ([]SessionInfo, error) { return nil, nil }
func (r *gatewayRunner) Conversation(context.Context) ([]Turn, error)        { return nil, nil }

// TestAMessageTheGatewayQueuedIsNotSentAgain: "not taken" was all the interface heard, so it queued
// the message here too, and it ran twice: once from the gateway's queue, once from this one (F184).
// The run it becomes in the gateway is shown instead.
func TestAMessageTheGatewayQueuedIsNotSentAgain(t *testing.T) {
	for outcome, note := range map[steer.Outcome]string{
		steer.Queued: "Queued in the gateway", steer.Started: "started a new one", steer.Taken: "Added to the turn",
	} {
		r := newGatewayRunner(outcome)
		tu, keys := newLiveTUI(r)
		tu.search = runSearch{every: time.Millisecond, wait: 5 * time.Second}
		done := runLive(context.Background(), tu)
		keys.Write([]byte("first\n"))
		waitOn(t, r.started, "the first turn")
		keys.Write([]byte("second\n"))
		waitView(t, tu, note)
		r.release <- runOutcome{result: "one"}
		waitView(t, tu, "one")
		r.runs("run-2")
		if id := waitOn(t, r.followed, "the gateway's next run to be followed"); id != "run-2" {
			t.Errorf("followed %q", id)
		}
		// A message typed while it is shown goes to it, and does not replace it.
		keys.Write([]byte("third\n"))
		waitUntil(t, func() bool { return len(r.messages()) == 2 }, "the third message never reached the gateway")
		r.finish <- runOutcome{result: "two"}
		waitView(t, tu, "two")
		keys.Close()
		waitOn(t, done, "the interface to exit")
		if len(r.started) != 0 || r.stops != 0 {
			t.Errorf("%v: a message was sent twice, or stopped the run it joined (stops %d)", outcome, r.stops)
		}
	}
}

// TestAMessageTheGatewayDidNotConfirmComesBack: it may or may not have arrived, so it is neither
// queued nor sent again: it is back in the input, for the user to decide.
func TestAMessageTheGatewayDidNotConfirmComesBack(t *testing.T) {
	r := newGatewayRunner(steer.Failed)
	tu, keys := newLiveTUI(r)
	tu.charMode = true
	tu.runTask(context.Background(), "first")
	waitOn(t, r.started, "the first turn")
	tu.queue("second")
	if tu.queued != "" || tu.heldDraft != "second" || !tu.viewContains("did not confirm") {
		t.Errorf("queued = %q, held = %q", tu.queued, tu.heldDraft)
	}
	tu.giveBack("third")
	if tu.heldDraft != "second" {
		t.Errorf("held = %q: a second message must not replace the first", tu.heldDraft)
	}
	go func() { r.release <- runOutcome{result: "one"} }()
	settle(t, tu, keys)
}

// TestAnAnswerForAnotherSessionIsNotShown: the user moved on while the message was delivered.
func TestAnAnswerForAnotherSessionIsNotShown(t *testing.T) {
	r := newGatewayRunner(steer.Queued)
	tu := newFakeTUI("", r)
	tu.deliver(movingRunner{r}, "second")
	if len(tu.messages) != 0 {
		t.Errorf("the other session shows %+v", tu.messages)
	}
	if id := newFakeTUI("", &fakeRunner{}).sessionID(); id != "" {
		t.Errorf("session %q without a gateway", id)
	}
}

// movingRunner delivers a message while the user moves to another session.
type movingRunner struct{ *gatewayRunner }

func (r movingRunner) Steer(text string) steer.Outcome {
	_ = r.SwitchSession(context.Background(), "other")
	return r.gatewayRunner.Steer(text)
}

// TestTheRunBeingStoppedIsNotTheNextOne: stopping is asked for, not done, when the turn ends here,
// so the gateway still reports the run being stopped. The next one is what is followed.
func TestTheRunBeingStoppedIsNotTheNextOne(t *testing.T) {
	r := newGatewayRunner(steer.Queued)
	r.runs("run-1")
	tu := newFakeTUI("", r)
	tu.search = runSearch{every: time.Millisecond, wait: 50 * time.Millisecond}
	tu.current = &turn{onDone: func(runOutcome) {}, tick: time.NewTicker(time.Hour), more: true}
	tu.endCurrent(context.Background(), runOutcome{err: context.Canceled})
	time.Sleep(80 * time.Millisecond) // longer than the wait: a run that is still ending extends it
	if len(r.followed) != 0 {
		t.Fatal("the run being stopped was followed")
	}
	r.runs("run-2")
	if id := waitOn(t, r.followed, "the next run"); id != "run-2" {
		t.Errorf("followed %q", id)
	}
	tu.leaveRuns()
	if tu.followingRun() {
		t.Error("the run is still followed after it was left")
	}
	// With nothing more to run, the search ends on its own.
	r.runs("")
	tu.expectRun()
	waitOn(t, tu.watching.done, "the search to give up")
}

// TestLeavingRunsIsBounded: a gateway that does not let go does not hold the interface.
func TestLeavingRunsIsBounded(t *testing.T) {
	prev := detachWait
	detachWait = time.Millisecond
	t.Cleanup(func() { detachWait = prev })
	tu := newFakeTUI("", &fakeRunner{})
	left := false
	tu.watching = &follow{leave: func() { left = true }, done: make(chan struct{})}
	tu.leaveRuns()
	if !left || tu.watching != nil {
		t.Error("the runs were not left")
	}
}

// TestAFollowedRunAsksOnTheInputLoop: the goroutine that followed a run read the keys too, beside
// the input loop, and an answer went to whichever was faster. The window opens on the loop, and a
// question whose run ended is closed with a no.
func TestAFollowedRunAsksOnTheInputLoop(t *testing.T) {
	r := newGatewayRunner(steer.Taken)
	answers := make(chan bool, 2)
	tu, keys := newLiveTUI(r)
	r.ask = func(ctx context.Context, req agent.ApprovalRequest) (bool, error) {
		ok, err := tu.askConfirm(ctx, req)
		answers <- ok
		return ok, err
	}
	done := runLive(context.Background(), tu)
	r.runs("run-1")
	keys.Write([]byte("/attach default\n"))
	waitOn(t, r.followed, "the run to be followed")
	waitView(t, tu, "attached to session")
	waitScreen(t, tu, "make deploy")
	keys.Write([]byte("y\n"))
	if !waitOn(t, answers, "the answer") {
		t.Error("y must approve")
	}
	r.finish <- runOutcome{result: "deployed"}
	waitView(t, tu, "deployed")

	// The next run of the session is shown without being asked for.
	r.runs("run-2")
	waitOn(t, r.followed, "the second run to be followed")
	waitScreen(t, tu, "make deploy")
	tu.currentCancel()()
	if waitOn(t, answers, "the refusal") {
		t.Error("a run that ended approved nothing")
	}
	waitView(t, tu, "[rejected by the user] make deploy")
	keys.Close()
	waitOn(t, done, "the interface to exit")
}

// waitScreen waits until the approval window shows s, reading it on the input loop.
func waitScreen(t *testing.T, tu *TUI, s string) {
	t.Helper()
	waitUntil(t, func() bool {
		open := make(chan bool, 1)
		tu.post(func() { open <- tu.confirm != nil && strings.Contains(tu.confirm.req.Command, s) })
		return <-open
	}, "the window never opened for "+s)
}

// TestAMessageThatFindsTheTurnOverIsSent: the turn ended while the message was on its way to it, so
// it was queued with nothing left to send the queue, and stayed "queued" for ever (F184).
func TestAMessageThatFindsTheTurnOverIsSent(t *testing.T) {
	runner := &fakeRunner{}
	tu := newFakeTUI("", runner)
	tu.screen = ScreenTask
	tu.steered(&turn{}, "late", false)
	if tu.queued != "" || runner.lastTask != "late" {
		t.Errorf("queued = %q, ran %q: the message must be sent", tu.queued, runner.lastTask)
	}
	// Unless the user stopped that turn: Escape means stop.
	runner.lastTask = ""
	tu.steered(&turn{stopped: true}, "later", false)
	if runner.lastTask != "" || tu.heldDraft != "later" {
		t.Errorf("ran %q, held %q: the message must be back in the input", runner.lastTask, tu.heldDraft)
	}
}
