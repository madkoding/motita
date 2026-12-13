package tui

import (
	"context"
	"strings"
	"testing"

	"github.com/madkoding/motita/internal/agent"
)

// TestNavigationKeysKeepTheDraft: scrolling or switching the mode while writing must not throw
// away what was typed.
func TestNavigationKeysKeepTheDraft(t *testing.T) {
	for name, key := range map[string]string{
		"up": keyUp, "down": keyDown, "PgUp": keyPgUp, "PgDn": keyPgDn, "Home": keyHome, "End": keyEnd,
		"Ctrl+U": keyHalfUp, "Ctrl+D": keyHalfDown, "Tab": "\t", "left": keyLeft,
	} {
		tu, _ := liveTUI("hello"+key+"\n", strings.Repeat("a long answer\n", 80))
		line, ok := tu.readLine(context.Background())
		if !ok || line != "hello" {
			t.Errorf("%s: line = %q, want the draft kept", name, line)
		}
	}

	tu, _ := liveTUI("hello"+keyPgUp+"\n", strings.Repeat("a long answer\n", 80))
	tu.readLine(context.Background())
	if tu.scroll == 0 {
		t.Error("PgUp with a draft must still scroll")
	}
}

// TestTheCaretEditsInsideTheDraft: the arrows, Ctrl+A/E/W and backspace act at the caret.
func TestTheCaretEditsInsideTheDraft(t *testing.T) {
	for in, want := range map[string]string{
		"helo" + keyLeft + "l\n":                    "hello",
		"world\x01hello \n":                         "hello world",
		"ab\x01\x05c\n":                             "abc",
		"ab" + keyLeft + keyLeft + keyRight + "X\n": "aXb",
		"abc" + keyLeft + "\x7f\n":                  "ac",
		"ab\x01\x7f\n":                              "ab",
		"git commit -m  \x17\n":                     "git commit ",
		"one two" + keyLeft + keyLeft + "\x17\n":    "one wo",
		"x" + keyLeft + keyLeft + "y\n":             "yx",
	} {
		tu, _ := liveTUI(in)
		if line, _ := tu.readLine(context.Background()); line != want {
			t.Errorf("%q: line = %q, want %q", in, line, want)
		}
	}
}

// TestTheCaretIsWhereTheEditIs: the terminal's cursor is drawn at the caret, and the box shows
// the caret's row even when the text runs past the box.
func TestTheCaretIsWhereTheEditIs(t *testing.T) {
	tu, _ := liveTUI("")
	tu.draft = "abcdef"
	tu.caret = caret{pos: 2, draft: tu.draft}
	if _, row, col := tu.inputView(); row != 0 || col != visibleLen(tu.composerLabel())+2 {
		t.Errorf("caret at row %d col %d", row, col)
	}

	long := []rune(strings.Repeat("0123456789", 60))
	tu.setDraft(long, 0)
	rows, row, col := tu.inputView()
	if row != 0 || col != visibleLen(tu.composerLabel()) || !strings.Contains(rows[0], "0123") {
		t.Errorf("a caret at the start must show the first row: row %d col %d %q", row, col, rows)
	}
	if !strings.Contains(strings.Join(tu.inputBoxLines(), "\n"), "0123") {
		t.Error("the box must draw the caret's rows")
	}

	// A caret right after a full row is drawn at the start of the next one.
	inner := tu.inputWidth()
	tu.setDraft(long[:2*inner], inner-visibleLen(tu.composerLabel()))
	if _, row, col := tu.inputView(); row != 1 || col != 0 {
		t.Errorf("caret at a row boundary: row %d col %d", row, col)
	}
	if p := tu.composerPrompt(3); !strings.HasSuffix(p, "G") {
		t.Errorf("prompt = %q", p)
	}
}

// TestTheSearchHoldsTheDraft: Ctrl+F gives the input to the search; the draft comes back when the
// search closes, and not before.
func TestTheSearchHoldsTheDraft(t *testing.T) {
	tu, _ := liveTUI("hello\x06")
	ctx := context.Background()
	line, _ := tu.readLine(ctx)
	tu.dispatchLine(ctx, line)
	if !tu.searching || tu.heldDraft != "hello" {
		t.Fatalf("searching = %v, held = %q", tu.searching, tu.heldDraft)
	}

	tu.In, tu.reader = strings.NewReader("query\n"), nil
	if line, _ := tu.readLine(ctx); line != "query" {
		t.Errorf("the search reads its own query, got %q", line)
	}
	tu.closeSearch()
	tu.In, tu.reader = strings.NewReader(" again\n"), nil
	if line, _ := tu.readLine(ctx); line != "hello again" || tu.heldDraft != "" {
		t.Errorf("line = %q, held = %q: the draft must come back after the search", line, tu.heldDraft)
	}

	// Ctrl+F on an empty line holds nothing.
	tu, _ = liveTUI("\x06")
	tu.readLine(ctx)
	if tu.heldDraft != "" {
		t.Errorf("held = %q", tu.heldDraft)
	}
}

// TestAWindowStillTakesTheKeys: with the approval window open the navigation keys are its own,
// even when a draft is in the box.
func TestAWindowStillTakesTheKeys(t *testing.T) {
	tu, _ := liveTUI("ab" + keyPgDn)
	tu.confirm = &confirmState{req: agent.ApprovalRequest{Command: "ls"}, reply: make(chan bool, 1)}
	if line, _ := tu.readLine(context.Background()); line != keyPgDn {
		t.Errorf("line = %q, want the key handed to the window", line)
	}
	tu.heldDraft = "kept"
	tu.restoreDraft()
	if tu.draft != "" || tu.heldDraft != "kept" {
		t.Error("a held draft waits while a window is open")
	}
}
