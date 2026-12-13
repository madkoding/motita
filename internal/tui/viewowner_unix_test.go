//go:build unix

package tui

import (
	"context"
	"os"
	"syscall"
	"testing"
	"time"
)

// typeWhile types into a live interface while poke disturbs it from outside, then quits. Run with
// -race: a painter beside the input loop reads the draft, the conversation and the scroll while
// the loop writes them, and the detector reports it.
func typeWhile(t *testing.T, r Runner, poke func()) {
	t.Helper()
	tu, keys := newLiveTUI(r)
	done := runLive(context.Background(), tu)
	stop := make(chan struct{})
	poked := make(chan struct{})
	go func() {
		defer close(poked)
		for {
			select {
			case <-stop:
				return
			default:
			}
			poke()
			time.Sleep(time.Millisecond)
		}
	}()
	for i := 0; i < 200; i++ {
		if _, err := keys.Write([]byte("x")); err != nil {
			t.Fatal(err)
		}
		if i%40 == 39 {
			keys.Write([]byte("\x7f\x7f"))
		}
	}
	close(stop)
	<-poked
	keys.Close() // the input ends, and so does the interface
	waitOn(t, done, "the interface to quit")
}

// TestResizingWhileTypingIsNotARace: the resize used to be painted from its own goroutine while
// the input loop wrote the draft.
func TestResizingWhileTypingIsNotARace(t *testing.T) {
	typeWhile(t, &fakeRunner{cfg: configWithKey("k")}, func() {
		if err := syscall.Kill(os.Getpid(), syscall.SIGWINCH); err != nil {
			t.Errorf("cannot raise SIGWINCH: %v", err)
		}
	})
}

// TestANoticeWhileTypingIsNotARace: the pull request notices were painted from the poll and from
// their timers while the input loop wrote the draft.
func TestANoticeWhileTypingIsNotARace(t *testing.T) {
	faster(t, time.Millisecond, 2*time.Millisecond)
	g := &guardedSwitcher{switcherRunner: &switcherRunner{fakeRunner: &fakeRunner{cfg: configWithKey("k")}}}
	states := [2]string{"following", "passed"}
	n := 0
	typeWhile(t, g, func() {
		n++
		g.set([]SessionInfo{{ID: "s", PR: states[n%2], PRNumber: 7}}, nil)
	})
}
