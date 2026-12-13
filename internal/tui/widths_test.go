package tui

import (
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"
)

// TestMaxScrollMeasuresAtTheDrawnWidth (T10): the scroll range must be counted in the same
// coordinate space the frame draws. Measuring at a narrower width wraps more lines than are
// drawn, so "go to top" overshoots into blank rows and "N lines up" exaggerates.
func TestMaxScrollMeasuresAtTheDrawnWidth(t *testing.T) {
	tu, _ := newKeyTUI("")
	padBody(tu, 30)
	// Long enough to wrap at either width, and to wrap one extra time at a narrower one.
	for i := 0; i < 20; i++ {
		tu.messages = append(tu.messages, Message{Author: AuthorAgent, Text: strings.Repeat("x", 72)})
	}
	drawn := len(tu.chatLines(tu.conversationWidth()))
	if got := len(tu.bodyLines()); got != drawn {
		t.Fatalf("bodyLines = %d rows, the frame draws %d", got, drawn)
	}
	if got, want := tu.maxScroll(), drawn-tu.chatRows(); got != want {
		t.Errorf("maxScroll = %d, want %d", got, want)
	}
}

// TestEmojiWidthsMatchTheTerminal (T11): emoji with default emoji presentation are drawn two
// columns wide; one with only text presentation is one column. Measuring any of them wrong
// makes the row overflow or leaves a gap.
func TestEmojiWidthsMatchTheTerminal(t *testing.T) {
	for _, c := range []struct {
		s    string
		want int
	}{
		{"✨", 2}, {"⚡", 2}, {"⏳", 2}, {"☕", 2}, {"🟢", 2}, {"🫠", 2},
		{"🛠", 1}, // U+1F6E0: Emoji_Presentation=No
		{"〿", 1}, // U+303F: inside the CJK range, but narrow
		{"中", 2}, {"\U0002ffff", 1}, {"\U0002fffd", 2}, {"a", 1}, {"é", 1},
	} {
		if got := visibleLen(c.s); got != c.want {
			t.Errorf("visibleLen(%q U+%04X) = %d, want %d", c.s, []rune(c.s)[0], got, c.want)
		}
	}
}

// TestWideTableIsSortedAndDisjoint: isWide searches the generated table by bisection, which is
// only correct on sorted, non-overlapping ranges.
func TestWideTableIsSortedAndDisjoint(t *testing.T) {
	for i, r := range wideTable {
		if r[0] > r[1] {
			t.Fatalf("range %d is inverted: %#x..%#x", i, r[0], r[1])
		}
		if i > 0 && r[0] <= wideTable[i-1][1] {
			t.Fatalf("range %d (%#x) overlaps the previous one (..%#x)", i, r[0], wideTable[i-1][1])
		}
	}
}

var sgrPattern = regexp.MustCompile("\x1b\\[[0-9;]*m")

// sgrClosed reports whether the last colour switch in s is a reset, so nothing drawn after the
// row inherits its colour.
func sgrClosed(s string) bool {
	all := sgrPattern.FindAllString(s, -1)
	return len(all) == 0 || all[len(all)-1] == "\x1b[0m"
}

// TestColouredRowsAreClippedByWhatIsVisible (T12): the conversation cell, the approval window
// and the question window clip text that carries colour. Clipping it as plain text counted the
// escape bytes as columns, cut early, and could leave the colour switched on past the row.
func TestColouredRowsAreClippedByWhatIsVisible(t *testing.T) {
	tu, _ := newKeyTUI("")
	tu.NoColor = false
	long := strings.Repeat("x", 200)
	const width = 40
	for name, row := range map[string]string{
		"cell":    tu.cell(tu.muted(long), width+leftMargin)[leftMargin:],
		"confirm": tu.confirmLine(tu.muted(long), width)[leftMargin:],
		"ask":     tu.askLine(tu.muted(long), width)[leftMargin:],
	} {
		if got := visibleLen(row); got != width {
			t.Errorf("%s: %d visible columns, want %d: %q", name, got, width, row)
		}
		if !strings.HasSuffix(stripANSI(row), "\u2026") {
			t.Errorf("%s: the cut is not marked with an ellipsis: %q", name, row)
		}
		if !sgrClosed(row) {
			t.Errorf("%s: the row leaves a colour switched on: %q", name, row)
		}
	}
}

// TestClipStyledEdges: the widths at which nothing, or only the ellipsis, fits; and a line that
// already fits is returned untouched, escapes included.
func TestClipStyledEdges(t *testing.T) {
	red := "\x1b[31mabcdef\x1b[0m"
	for _, c := range []struct {
		width int
		want  string
	}{
		{0, ""}, {-1, ""}, {1, "\u2026"}, {6, red}, {9, red},
		{4, "\x1b[31mabc\x1b[0m\u2026"},
	} {
		if got := clipStyled(red, c.width); got != c.want {
			t.Errorf("clipStyled(%q, %d) = %q, want %q", red, c.width, got, c.want)
		}
	}
	if got := clipStyled("ab   cdef", 6); got != "ab\u2026" {
		t.Errorf("plain text keeps clipLine's behaviour, got %q", got)
	}
}

// highlighted returns the pieces of out drawn in the match colour.
func highlighted(tu *TUI, out string) []string {
	mark := tu.color(0, colAccent, "X")
	open := mark[:strings.Index(mark, "X")]
	var got []string
	for {
		i := strings.Index(out, open)
		if i < 0 {
			return got
		}
		out = out[i+len(open):]
		end := strings.Index(out, "\x1b[0m")
		got = append(got, out[:end])
		out = out[end:]
	}
}

// TestHighlightFoldsRuneByRune (T15): the match is found on a case-folded copy, and its offsets
// must point into the ORIGINAL text. strings.ToLower changes the byte length of some runes (the
// Kelvin sign K is 3 bytes, its lower case k is 1; İ lowers to two runes), so its offsets cut the
// original mid-rune or mark the wrong letters.
func TestHighlightFoldsRuneByRune(t *testing.T) {
	tu, _ := newKeyTUI("")
	tu.NoColor = false
	for _, c := range []struct {
		line, query string
		want        []string
	}{
		{"\u212a then ok", "ok", []string{"ok"}},
		{"\u212aelvin ok", "k", []string{"\u212a", "k"}},
		{"\u0130stanbul is far", "is", []string{"\u0130s", "is"}},
		{"\u0130\u0130 then the end", "end", []string{"end"}},
		{"Mixed CASE case", "case", []string{"CASE", "case"}},
	} {
		tu.query = c.query
		out := tu.highlight(c.line, colMuted)
		if !utf8.ValidString(out) {
			t.Errorf("%q / %q: invalid UTF-8 in %q", c.line, c.query, out)
		}
		if got := stripANSI(out); got != c.line {
			t.Errorf("%q / %q: the text changed to %q", c.line, c.query, got)
		}
		if got := highlighted(tu, out); strings.Join(got, "|") != strings.Join(c.want, "|") {
			t.Errorf("%q / %q: highlighted %q, want %q", c.line, c.query, got, c.want)
		}
	}
}

// TestToolLabelCutsByColumns (T16): the arguments are shortened to 44 COLUMNS. Cutting at 44
// bytes split multi-byte runes into invalid UTF-8 and kept far fewer columns of wide text.
func TestToolLabelCutsByColumns(t *testing.T) {
	for _, c := range []struct{ args, want string }{
		{strings.Repeat("€", 80), strings.Repeat("€", 44)},
		{strings.Repeat("中", 80), strings.Repeat("中", 22)},
		{strings.Repeat("中", 22), strings.Repeat("中", 22)},
	} {
		got, ok := toolLabel("[using tool: " + c.args + "]")
		if !ok || !utf8.ValidString(got) {
			t.Fatalf("toolLabel(%q) = %q, %v", c.args, got, ok)
		}
		want := "using " + c.want
		if c.want != c.args {
			want += "..."
		}
		if got != want {
			t.Errorf("toolLabel(%q) = %q, want %q", c.args, got, want)
		}
	}
}
