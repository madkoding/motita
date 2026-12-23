package tui

import (
	"context"
	"strings"
	"testing"

	"github.com/madkoding/motita/internal/i18n"
)

// TestALaidOutConversationIsNotWrappedAgain: the rows of a message that did not change are
// kept, so a frame over a long conversation costs the copy and not the wrapping. Before the
// cache every frame wrapped every message again, which is what made typing slow.
func TestALaidOutConversationIsNotWrappedAgain(t *testing.T) {
	tu, _ := benchTUI(50)
	tu.chatLines(100)
	allocs := testing.AllocsPerRun(20, func() { tu.chatLines(100) })
	if allocs > 20 {
		t.Errorf("a frame over 100 unchanged messages allocated %.0f times: they were wrapped again", allocs)
	}
}

// TestTheKeptRowsFollowEverythingTheyAreMadeOf: a change to any part of the key is a new
// layout, never a stale one.
func TestTheKeptRowsFollowEverythingTheyAreMadeOf(t *testing.T) {
	tu, _ := newKeyTUI("", "hello **world** and more")
	tu.messages = append(tu.messages, Message{Author: AuthorUser, Text: "question"})
	first := strings.Join(tu.chatLines(60), "\n")
	if again := strings.Join(tu.chatLines(60), "\n"); again != first {
		t.Fatalf("the same key drew something else:\n%s\n%s", first, again)
	}
	changes := map[string]func(){
		"text":  func() { tu.messages[0].Text = "goodbye" },
		"width": func() {},
		"query": func() { tu.query = "question" },
		"lang":  func() { tu.Lang = i18n.ES },
		"color": func() { tu.NoColor = !tu.NoColor },
		"flags": func() { tu.messages[0].Log = &workLog{goal: "g"} },
	}
	for _, name := range []string{"text", "width", "lang", "color", "flags", "query"} {
		before := strings.Join(tu.chatLines(60), "\n")
		changes[name]()
		width := 60
		if name == "width" {
			width = 50
		}
		got := strings.Join(tu.chatLines(width), "\n")
		tu.wrapped = wrapCache{} // the uncached layout is the reference
		want := strings.Join(tu.chatLines(width), "\n")
		if got != want {
			t.Errorf("%s: the kept rows are stale:\n%s\nwant\n%s", name, got, want)
		}
		if got == before {
			t.Errorf("%s: the change did not change the layout, so the test proves nothing:\n%s", name, got)
		}
	}
}

// TestTheMessageBeingWrittenIsNeverKept: the pending block's spinner moves on every frame.
func TestTheMessageBeingWrittenIsNeverKept(t *testing.T) {
	tu, _ := newKeyTUI("")
	log := &workLog{steps: []workStep{{words: "Listing files"}}}
	tu.messages = []Message{{Author: AuthorAgent, Pending: true, Log: log}}
	a := strings.Join(tu.chatLines(60), "\n")
	tu.spin++
	if b := strings.Join(tu.chatLines(60), "\n"); a == b {
		t.Error("the spinner of the pending block did not move")
	}
	if len(tu.wrapped.rows) != 0 {
		t.Errorf("the pending block was kept: %d entries", len(tu.wrapped.rows))
	}
}

// TestTheCacheIsEmptiedWhenItOutgrowsTheConversation: edited messages leave entries behind,
// and the cache is bounded by the conversation rather than by its history.
func TestTheCacheIsEmptiedWhenItOutgrowsTheConversation(t *testing.T) {
	tu, _ := newKeyTUI("", "one")
	for i := 0; i < 2+wrapCacheSlack+5; i++ {
		tu.messages[0].Text = strings.Repeat("x", i+1)
		tu.chatLines(60)
	}
	if n := len(tu.wrapped.rows); n > 2+wrapCacheSlack+1 {
		t.Errorf("the cache holds %d entries for one message", n)
	}
}

// TestPlainTextSkipsTheMarkPass: most of an answer has no mark at all, and stripping marks from
// it was the largest single cost of a frame.
func TestPlainTextSkipsTheMarkPass(t *testing.T) {
	s := "a plain answer\nover two lines"
	if allocs := testing.AllocsPerRun(10, func() { plainInline(s) }); allocs != 0 {
		t.Errorf("plain text allocated %.0f times", allocs)
	}
	if got := plainInline(s); got != s {
		t.Errorf("plain text changed: %q", got)
	}
}

// frames counts the frames written: each one ends by showing the cursor.
func frames(out string) int { return strings.Count(out, "\x1b[?25h") }

// TestAWheelNotchIsOneFrame: the scroll painted, then the wheel handler painted again.
func TestAWheelNotchIsOneFrame(t *testing.T) {
	tu, out := benchTUI(20)
	tu.In = strings.NewReader("[<64;10;10M")
	tu.input().Peek(1)
	tu.handleEscapeLive()
	if n := frames(out.String()); n != 1 {
		t.Errorf("one wheel notch wrote %d frames", n)
	}
	if tu.scroll == 0 {
		t.Error("the wheel did not scroll")
	}
}

// TestStartingATaskIsOneFrame: the message, the open block and the spinner were three frames.
func TestStartingATaskIsOneFrame(t *testing.T) {
	tu, out := benchTUI(0)
	tu.charMode = true
	tu.runTask(context.Background(), "do it")
	if n := frames(out.String()); n != 1 {
		t.Errorf("starting a task wrote %d frames", n)
	}
	tu.endCurrent(context.Background(), <-tu.current.done)
}

// TestCoalescingNestsAndStaysQuietWhenNothingAsked: only the outermost call paints, and only
// when something inside asked for a frame.
func TestCoalescingNestsAndStaysQuietWhenNothingAsked(t *testing.T) {
	tu, out := benchTUI(0)
	tu.coalesce(func() {})
	if n := frames(out.String()); n != 0 {
		t.Errorf("nothing asked for a frame and %d were written", n)
	}
	tu.coalesce(func() {
		tu.coalesce(func() { tu.drawFrame() })
		if n := frames(out.String()); n != 0 {
			t.Errorf("the inner call painted %d frames before the outer one ended", n)
		}
		tu.drawFrame()
	})
	if n := frames(out.String()); n != 1 {
		t.Errorf("the nested calls wrote %d frames", n)
	}
}
