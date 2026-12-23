package tui

import (
	"context"
	"io"
	"testing"
)

// TestWorkPostedBeforeTheLoopRunsAtOnce: a piece of the interface driven without its loop (the
// tests, and Run before it starts the loop) has nobody to hand work to.
func TestWorkPostedBeforeTheLoopRunsAtOnce(t *testing.T) {
	tu := newFakeTUI("", &fakeRunner{})
	ran := false
	tu.post(func() { ran = true })
	if !ran {
		t.Error("with no loop to own the view, the work must run at once")
	}
}

// TestTheLoopAppliesWhatWasPostedWhileALineIsTyped: the whole-line reader waits for the rest of
// a line, and what is posted meanwhile is applied there, by the goroutine that owns the view.
func TestTheLoopAppliesWhatWasPostedWhileALineIsTyped(t *testing.T) {
	r, w := io.Pipe()
	tu := newFakeTUI("", &fakeRunner{})
	tu.In = r
	tu.ownView()
	ran := make(chan struct{})
	go func() {
		w.Write([]byte("a"))
		tu.post(func() { close(ran) })
		<-ran
		w.Write([]byte("b\n"))
	}()
	line, ok := tu.readLine(context.Background())
	if !ok || line != "ab" {
		t.Errorf("readLine = %q, %v", line, ok)
	}
	select {
	case <-ran:
	default:
		t.Error("the posted work was not applied")
	}
}

// TestTheLoopAppliesWhatWasPostedWhileATurnIsAwaited: without character mode a turn is awaited in
// place, and that wait is where the loop sits while the agent works.
func TestTheLoopAppliesWhatWasPostedWhileATurnIsAwaited(t *testing.T) {
	lr := newLiveRunner()
	tu := newFakeTUI("", lr)
	tu.ownView()
	applied := make(chan struct{})
	go func() {
		<-lr.started
		tu.post(func() { close(applied) })
		<-applied
		lr.release <- runOutcome{result: "done"}
	}()
	tu.runTask(context.Background(), "do it")
	if got := messageTexts(tu); got != "do it\n\ndone\n" {
		t.Errorf("conversation = %q", got)
	}
}
