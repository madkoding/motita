package tui

import (
	"strings"
	"testing"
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
