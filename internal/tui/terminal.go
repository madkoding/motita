package tui

import (
	"os"
	"strings"

	"github.com/madkoding/motita/internal/onboard"
	"github.com/madkoding/motita/internal/termcap"
)

// IsTerminal reports whether a writer is a terminal.
//
// The answer is termcap's, which also sees through the ASCII filter the interface may be writing
// through: the caller that decides about colour and the mouse code have to agree, and two
// implementations of one question is how they end up disagreeing.
func IsTerminal(w interface{ Write([]byte) (int, error) }) bool { return termcap.IsTerminal(w) }

// isTerminalOut is the internal spelling used by the mouse code.
func isTerminalOut(w interface{ Write([]byte) (int, error) }) bool { return IsTerminal(w) }

// takesModes reports whether the terminal modes (bracketed paste, mouse reports) may be asked
// of w: a terminal that interprets escapes, which a pipe, a file and TERM=dumb are not.
//
// It is NOT the colour decision. NO_COLOR asks for no colour, and a terminal without colour still
// marks pastes and reports the wheel: deciding by colour turned a multi-line paste into several
// messages for everyone who set NO_COLOR.
func takesModes(w interface{ Write([]byte) (int, error) }) bool {
	return termcap.Detect(os.LookupEnv, w).Escapes
}

// parseSmallInt reads a non-negative decimal without pulling in strconv on a hot path,
// and without accepting signs or spaces that would let a malformed report through.
func parseSmallInt(s string) (int, bool) {
	if s == "" || len(s) > 4 {
		return 0, false
	}
	n := 0
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
		n = n*10 + int(s[i]-'0')
	}
	return n, true
}

// isMouseReport reports whether a line is an SGR mouse report of ANY kind.
//
// A report that is not a wheel event — a click, a drag, a release, a move — used to fall through
// every handler and land in the chat as typed text, so moving the trackpad injected escape
// sequences into the input. The wheel is the only gesture the interface acts on, but every report
// has to be CONSUMED: the terminal was asked to send them, and an unhandled one is not text.
func isMouseReport(seq string) bool {
	return len(seq) >= 6 && seq[0] == 0x1b && seq[1] == '[' && seq[2] == '<'
}

// mouseScroll decodes an SGR mouse report and returns how many lines to scroll:
// positive for the wheel up, negative for the wheel down. ok=false means the sequence is
// not a wheel event (a click, a drag, a plain key) and the caller ignores it.
//
// It lives here, with no build tag, because it is pure string parsing: a second
// implementation for another platform would mean the parser under test is not the parser
// that ships.
//
// The SGR form is `ESC [ < b ; x ; y M` for a press and `m` for a release, with b as
// button + modifier bits. On xterm the wheel is buttons 64 (up) and 65 (down), and a
// modifier adds 4 (shift), 8 (meta) or 16 (ctrl).
func mouseScroll(seq string) (int, bool) {
	if len(seq) < 6 || seq[0] != 0x1b || seq[1] != '[' || seq[2] != '<' {
		return 0, false
	}
	// The final byte must be M (press) — a wheel release carries no movement.
	if seq[len(seq)-1] != 'M' {
		return 0, false
	}
	body := seq[3 : len(seq)-1]

	// b is the first field, up to the first ';'.
	semi := -1
	for i := 0; i < len(body); i++ {
		if body[i] == ';' {
			semi = i
			break
		}
	}
	if semi <= 0 {
		return 0, false
	}
	button, ok := parseSmallInt(body[:semi])
	if !ok {
		return 0, false
	}

	// Strip the modifier bits so a wheel with Shift held is still a wheel.
	switch button &^ (4 | 8 | 16) {
	case 64:
		return 1, true // wheel up: go back in the conversation
	case 65:
		return -1, true // wheel down: towards the newest line
	default:
		return 0, false
	}
}

// mouseColumn is the column of the screen a mouse report happened on, counted from one; zero when
// the report does not say.
func mouseColumn(seq string) int {
	fields := strings.Split(seq, ";")
	if len(fields) != 3 {
		return 0
	}
	col, _ := parseSmallInt(fields[1])
	return col
}

// KeyModeFor is the setup wizard's switch into character-at-a-time input, for an input that is a
// terminal, and nil for anything else (a pipe, a file, a test's reader): the wizard then reads
// whole lines, which is what a script feeding it answers needs.
//
// The terminal is switched with the same code the interface uses, so the two cannot disagree about
// how to put it back.
func KeyModeFor(in any) onboard.KeyMode {
	f, ok := in.(*os.File)
	if !ok || !IsTerminal(f) {
		return nil
	}
	return func() (func(), bool) {
		m := enterRaw()
		return m.restore, m.active
	}
}
