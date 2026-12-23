package app

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/madkoding/motita/internal/config"
	"github.com/madkoding/motita/internal/termcap"
	"github.com/madkoding/motita/internal/tui"
)

// Colour is only sent where something can interpret it. The rules themselves are termcap's and are
// tested there; these tests pin that the interface is handed the decision for the output it
// actually writes to.

// nullDevice is a character device standing in for a terminal.
func nullDevice(t *testing.T) *os.File {
	t.Helper()
	f, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Skipf("no character device: %v", err)
	}
	t.Cleanup(func() { f.Close() })
	if info, err := f.Stat(); err != nil || info.Mode()&os.ModeCharDevice == 0 {
		t.Skip("the null device is not a character device here")
	}
	return f
}

// TestNoColourHonoursTheVariable: NO_COLOR is the cross-tool convention, and some tools set it to
// "0" and mean it.
func TestNoColourHonoursTheVariable(t *testing.T) {
	t.Setenv("NO_COLOR", "0")
	t.Setenv("TERM", "xterm-256color")
	if outputProfile(nullDevice(t)).Color() {
		t.Error("NO_COLOR must disable colour even when it is set to a false-looking value")
	}
}

// TestNoColourWhenTheOutputIsNotATerminal: a pipe, a file or a buffer has nobody watching who can
// interpret the escapes, so they would end up as noise in a log.
func TestNoColourWhenTheOutputIsNotATerminal(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	os.Unsetenv("NO_COLOR")
	os.Unsetenv("FORCE_COLOR")
	os.Unsetenv("MOTITA_COLOR")
	if outputProfile(&bytes.Buffer{}).Color() {
		t.Error("a non-file writer must not receive colour")
	}
	f, err := os.Create(filepath.Join(t.TempDir(), "plain.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if outputProfile(f).Color() {
		t.Error("a regular file must not receive colour")
	}
}

// TestColourReachesTheInterface: a colour terminal with nothing against it keeps its colour, and
// the interface writes straight to it.
func TestColourReachesTheInterface(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	os.Unsetenv("NO_COLOR")
	os.Unsetenv("FORCE_COLOR")
	os.Unsetenv("MOTITA_COLOR")
	os.Unsetenv("MOTITA_ASCII")
	tty := nullDevice(t)
	ui := tui.New(nil)
	ui.NoColor = true
	ui.Out = tty
	applyProfile(ui, tty, "")
	if ui.NoColor || ui.Out != tty {
		t.Errorf("a colour terminal: NoColor=%v, Out replaced=%v", ui.NoColor, ui.Out != tty)
	}
	if ui.Depth != termcap.ANSI256 || !ui.Animate {
		t.Errorf("a terminal of 256 colours: Depth=%v, Animate=%v", ui.Depth, ui.Animate)
	}
	// Asked for less motion, it keeps its glyphs and its colours and stays still.
	applyProfile(ui, tty, config.MotionReduced)
	if ui.Animate || !ui.SmoothMotion || ui.NoColor {
		t.Errorf("reduced motion: Animate=%v, SmoothMotion=%v, NoColor=%v", ui.Animate, ui.SmoothMotion, ui.NoColor)
	}
}

// TestTheASCIIFilterReachesTheInterface: when the glyphs cannot be trusted the interface writes
// through the filter, which still counts as the terminal behind it.
func TestTheASCIIFilterReachesTheInterface(t *testing.T) {
	t.Setenv("TERM", "xterm")
	t.Setenv("MOTITA_ASCII", "1")
	os.Unsetenv("NO_COLOR")
	tty := nullDevice(t)
	ui := tui.New(nil)
	ui.Out = tty
	applyProfile(ui, tty, "")
	if ui.Out == tty {
		t.Fatal("the interface must write through the ASCII filter")
	}
	if !termcap.IsTerminal(ui.Out) {
		t.Error("the filter must not hide the terminal from the mouse code")
	}
}

// TestSmoothMotionOnlyOnAModernTerminal: the braille spinner is handed to a terminal that reports
// 256 colours, and kept from the Linux console and from a console on ASCII stand-ins, whose fonts
// would draw every frame as a blank box.
func TestSmoothMotionOnlyOnAModernTerminal(t *testing.T) {
	os.Unsetenv("NO_COLOR")
	os.Unsetenv("FORCE_COLOR")
	os.Unsetenv("MOTITA_COLOR")
	t.Setenv("COLORTERM", "")
	for _, c := range []struct {
		term, ascii string
		want        bool
	}{
		{"xterm-256color", "", true},
		{"linux", "", false},
		{"xterm", "", false},
		{"xterm-256color", "1", false},
	} {
		t.Setenv("TERM", c.term)
		if c.ascii == "" {
			os.Unsetenv("MOTITA_ASCII")
		} else {
			t.Setenv("MOTITA_ASCII", c.ascii)
		}
		tty := nullDevice(t)
		ui := tui.New(nil)
		ui.Out = tty
		applyProfile(ui, tty, "")
		if ui.SmoothMotion != c.want {
			t.Errorf("TERM=%s MOTITA_ASCII=%q: SmoothMotion=%v, want %v", c.term, c.ascii, ui.SmoothMotion, c.want)
		}
	}
}
