package tui

import (
	"strings"
	"testing"
)

// countingProbe replaces the terminal probe with one that counts its calls.
func countingProbe(t *testing.T, w, h int) *int {
	t.Helper()
	calls := 0
	probeMu.Lock()
	prev := probeTTYSize
	probeTTYSize = func() (int, int, bool) {
		calls++
		return w, h, true
	}
	probeMu.Unlock()
	t.Cleanup(func() {
		probeMu.Lock()
		probeTTYSize = prev
		probeMu.Unlock()
	})
	return &calls
}

// TestFramesDoNotAskTheTerminalForItsSize: asking runs `stty` on Unix, so a frame must
// read the cached answer. Only a resize asks again (T1).
func TestFramesDoNotAskTheTerminalForItsSize(t *testing.T) {
	calls := countingProbe(t, 90, 30)
	tu := New(&fakeRunner{cfg: configWithKey("k")})
	tu.Out = &syncBuffer{}
	tu.Width, tu.Height = 0, 0

	for i := 0; i < 5; i++ {
		tu.drawFrame()
	}
	if *calls != 1 {
		t.Fatalf("five frames asked the terminal %d times, want 1", *calls)
	}

	tu.refreshSize()
	if w, h := tu.size(); w != 90 || h != 30 || *calls != 2 {
		t.Errorf("after a refresh: size %dx%d after %d probes, want 90x30 after 2", w, h, *calls)
	}
}

// TestAWidthChangeRepaintsTheWholeScreen: a narrower frame has the same row count, so the row
// diff alone would leave the wider frame's rows on screen. A geometry change wipes and writes
// every row; an unchanged one does not wipe (T9).
func TestAWidthChangeRepaintsTheWholeScreen(t *testing.T) {
	out := &syncBuffer{}
	tu := New(&fakeRunner{cfg: configWithKey("k")})
	tu.Out = out
	tu.Width, tu.Height = 100, 30
	tu.drawFrame()

	before := len(out.String())
	tu.drawFrame()
	if strings.Contains(out.String()[before:], "\x1b[2J") {
		t.Error("an unchanged size must not wipe the screen")
	}

	for _, size := range [][2]int{{80, 30}, {80, 24}} {
		before = len(out.String())
		tu.Width, tu.Height = size[0], size[1]
		tu.drawFrame()
		frame := out.String()[before:]
		if !strings.Contains(frame, "\x1b[2J") {
			t.Errorf("%dx%d: the resize did not clear the screen", size[0], size[1])
		}
		if got := strings.Count(frame, "\x1b[K"); got != size[1] {
			t.Errorf("%dx%d: %d rows written, want all %d", size[0], size[1], got, size[1])
		}
	}
}
