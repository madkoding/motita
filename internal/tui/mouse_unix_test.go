//go:build unix

package tui

import (
	"io"
	"strings"
	"testing"
)

// recordingTerminal is a character device whose writes are also recorded: IsTerminal sees the
// device through Unwrap, and the test reads what was asked of it.
type recordingTerminal struct {
	dev io.Writer
	got strings.Builder
}

func (r *recordingTerminal) Write(p []byte) (int, error) { r.got.Write(p); return len(p), nil }
func (r *recordingTerminal) Unwrap() io.Writer           { return r.dev }

// TestNoColourKeepsPasteAndMouse: NO_COLOR is about colour. A terminal that interprets escapes
// still gets bracketed paste and the mouse, and only TERM=dumb (or no terminal) goes without.
func TestNoColourKeepsPasteAndMouse(t *testing.T) {
	dev, cleanup, ok := openCharacterDevice(t)
	if !ok {
		t.Skip("no character device available to write to")
	}
	defer cleanup()
	t.Setenv("NO_COLOR", "1")
	t.Setenv("TERM", "xterm-256color")
	rec := &recordingTerminal{dev: dev}
	tu := &TUI{Out: rec, NoColor: true}
	tu.setPaste(true)
	tu.enableMouse()
	tu.disableMouse()
	if got := rec.got.String(); got != pasteOn+mouseOn+mouseOff {
		t.Errorf("a no-colour terminal must still get paste and mouse modes, got %q", got)
	}

	t.Setenv("TERM", "dumb")
	rec.got.Reset()
	tu.setPaste(true)
	tu.enableMouse()
	if got := rec.got.String(); got != "" {
		t.Errorf("TERM=dumb interprets no escapes and must get none, got %q", got)
	}
}
