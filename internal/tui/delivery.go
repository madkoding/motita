package tui

import (
	"context"
	"time"

	"github.com/madkoding/motita/internal/steer"
)

// Where a message typed during a turn ends up when the turn runs in a gateway.
//
// The gateway does something with every message it receives: the turn reads it, or it is queued
// there, or it starts a turn of its own. This interface used to hear only "not taken", queued the
// message here as well, and sent it when the turn ended: it ran twice. Now a message the gateway has
// is the gateway's, and what is left to do here is to show the run it becomes.

// deliverer is a runner behind a gateway: it says what the gateway did with a message.
type deliverer interface {
	Steer(text string) steer.Outcome
}

// deliveryNotes says where a message the gateway has went.
var deliveryNotes = map[steer.Outcome]string{
	steer.Taken:   "Added to the turn in progress; it reads it now. Esc stops it.",
	steer.Queued:  "Queued in the gateway: it runs when the current turn ends.",
	steer.Started: "The turn had already ended: this message started a new one.",
}

// deliver hands a message to the gateway off the input loop, and shows what became of it.
func (t *TUI) deliver(d deliverer, line string) {
	sid := t.sessionID()
	t.offLoop(func() func() {
		out := d.Steer(line)
		return func() {
			// The user moved to another session meanwhile: the message is in the one it was
			// written in, and says nothing in this one.
			if out == steer.Failed || t.sessionID() == sid {
				t.delivered(line, out)
			}
		}
	})
}

// delivered shows where a message went. One the gateway did not confirm goes back to the user: it
// may have arrived before the connection failed, so sending it again is their decision.
func (t *TUI) delivered(line string, out steer.Outcome) {
	if out == steer.Failed {
		t.giveBack(line)
		t.addMessage(AuthorSystem, t.tr("The gateway did not confirm this message. It is in the input box if it was empty.")+
			"\n"+glyphPrompt+" "+line)
		return
	}
	t.addMessage(AuthorUser, line)
	t.addMessage(AuthorSystem, t.tr(deliveryNotes[out]))
	t.expectRun()
}

// sessionID is the gateway session this interface is in, "" without one.
func (t *TUI) sessionID() string {
	if sw, ok := t.Runner.(SessionSwitcher); ok {
		return sw.CurrentSession()
	}
	return ""
}

// giveBack returns to the input a message that was not sent, unless something else is being written
// there. Between two lines the reader clears the input, so the message waits aside for it.
func (t *TUI) giveBack(line string) {
	if t.draft != "" || t.heldDraft != "" {
		return
	}
	t.heldDraft = line
	if t.reading {
		t.restoreDraft()
	}
}

// expectRun has the next run of this session shown: the message the gateway holds becomes one that
// nobody here started. A turn or a followed run in flight looks for it when it ends.
func (t *TUI) expectRun() {
	if t.current != nil {
		t.current.more = true
		return
	}
	if !t.followingRun() {
		t.watchNext(t.loopCtxOr(context.Background()), false)
	}
}

// watchNext looks for the run after the turn that ended. stopped says the user stopped that turn.
func (t *TUI) watchNext(ctx context.Context, stopped bool) {
	if rc, ok := t.Runner.(RunController); ok {
		t.watchRuns(ctx, rc, LiveRun{}, stopped)
	}
}

// followingRun reports whether a run this interface did not start is being shown.
func (t *TUI) followingRun() bool {
	t.draw.Lock()
	defer t.draw.Unlock()
	return t.following
}

func (t *TUI) setFollowing(on bool) {
	t.draw.Lock()
	defer t.draw.Unlock()
	t.following = on
}

// runSearch is how the gateway is asked for the next run: every so often, and for how long once
// nothing runs. It starts what it has queued as soon as the run before lets go.
type runSearch struct {
	every, wait time.Duration
}

// nextRunSearch is the search of an interface that states none of its own.
var nextRunSearch = runSearch{every: 200 * time.Millisecond, wait: 3 * time.Second}

// watchRuns follows live on a goroutine of its own, and after it every run the gateway starts next.
// Without a live run it begins by looking for one; stopped says a run is being stopped, which is
// then not the one to look for.
func (t *TUI) watchRuns(ctx context.Context, rc RunController, live LiveRun, stopped bool) {
	t.leaveRuns()
	ctx, leave := context.WithCancel(ctx)
	search := t.search
	if search == (runSearch{}) {
		search = nextRunSearch
	}
	w := &follow{leave: leave, done: make(chan struct{})}
	t.draw.Lock()
	t.watching = w
	t.draw.Unlock()
	go func() {
		defer close(w.done)
		defer leave()
		last := ""
		if stopped {
			ending, _, _ := rc.LiveRun(ctx)
			last = ending.RunID
		}
		for {
			if live.RunID == "" {
				live = search.next(ctx, rc, last)
			}
			if live.RunID == "" {
				return
			}
			t.followLiveRun(ctx, rc, live)
			last, live = live.RunID, LiveRun{}
		}
	}()
}

// next waits for a run other than last. It gives up, with no run, s.wait after last ended.
func (s runSearch) next(ctx context.Context, rc RunController, last string) LiveRun {
	deadline := time.Now().Add(s.wait)
	for ctx.Err() == nil && time.Now().Before(deadline) {
		live, running, _ := rc.LiveRun(ctx)
		if running && live.RunID != last {
			return live
		}
		if running {
			deadline = time.Now().Add(s.wait)
		}
		select {
		case <-ctx.Done():
		case <-time.After(s.every):
		}
	}
	return LiveRun{}
}

// leaveRuns stops following the gateway's runs, and waits for the goroutine that does to let go of
// the view. The run itself goes on.
func (t *TUI) leaveRuns() {
	t.draw.Lock()
	w := t.watching
	t.watching = nil
	t.draw.Unlock()
	if w == nil {
		return
	}
	w.leave()
	select {
	case <-w.done:
	case <-time.After(detachWait):
	}
	t.dropAnswer()
}

// takeOver ends the run being followed, which a new turn replaces.
func (t *TUI) takeOver() {
	if cancel := t.currentCancel(); cancel != nil {
		cancel()
	}
	t.leaveRuns()
}
