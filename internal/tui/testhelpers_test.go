package tui

import (
	"strings"

	"github.com/madkoding/motita/internal/i18n"
)

// Helpers only the tests use: the product never needs them, so they live here instead of in
// the package's compiled code.

// stripANSI removes every escape sequence, so a test can read the text of a coloured frame.
//
// A line with no ESC byte is already stripped, so it is returned as-is instead of being copied
// rune by rune through the state machine.
func stripANSI(s string) string {
	if strings.IndexByte(s, 0x1b) < 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	scanEscapes(s, func(r rune, isEscape bool) {
		if !isEscape {
			b.WriteRune(r)
		}
	})
	return b.String()
}

// helpText is the help screen, generated from the command catalogue.
//
// It is built rather than written so the screen cannot drift from what the handler accepts:
// the previous version was a second copy of the same list, and it had already gone out of
// step — it advertised "/t task" while the handler and the popup knew "/task". A help screen
// that documents a spelling nothing accepts is worse than no help at all.
var helpText = buildHelp(i18n.EN)

// screenOrder is every screen a test walks, in declaration order (Auto excluded).
var screenOrder = []Screen{ScreenTask, ScreenPlan, ScreenModels, ScreenConfig}
