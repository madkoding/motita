package tui

import "sync"

// termSize is the terminal driver's last answer, kept so a frame never asks it.
//
// Asking costs a fork and an exec of `stty` on Unix (measured at 1.36 ms each), and
// size() is consulted several times per frame: six times per key, about thirty times a
// second while the spinner turns. The size only changes when the terminal says so, so
// it is asked once at the start and again on each resize notification (refreshSize),
// and every other read is served from here.
type termSize struct {
	mu     sync.Mutex
	probed bool
	w, h   int
	ok     bool
}

// cachedTTYSize returns the remembered answer, asking the driver only the first time.
func (t *TUI) cachedTTYSize() (int, int, bool) {
	t.term.mu.Lock()
	defer t.term.mu.Unlock()
	if !t.term.probed {
		t.term.w, t.term.h, t.term.ok = ttySize()
		t.term.probed = true
	}
	return t.term.w, t.term.h, t.term.ok
}

// refreshSize asks the driver again. It is called when the terminal reports a resize.
func (t *TUI) refreshSize() {
	w, h, ok := ttySize()
	t.term.mu.Lock()
	t.term.w, t.term.h, t.term.ok, t.term.probed = w, h, ok, true
	t.term.mu.Unlock()
}
