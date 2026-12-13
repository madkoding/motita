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
