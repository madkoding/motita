package tui

import (
	"slices"
	"strings"
	"testing"
)

// An answer with code lost its indentation: every line was cut into words and joined again with
// single spaces, which makes Python wrong and a nested list flat.

func TestWrappingKeepsTheIndentation(t *testing.T) {
	for _, tc := range []struct {
		name, in string
		width    int
		want     []string
	}{
		{"code in a fence is kept as written",
			"Run:\n```py\ndef f(x):\n    if x:\n        return  1\n\n\n    return 2\n```\nDone.", 40,
			[]string{"Run:", "```py", "def f(x):", "    if x:", "        return  1", "", "", "    return 2", "```", "Done."}},
		{"a tab is four columns", "```\n\treturn 1\n```", 40, []string{"```", "    return 1", "```"}},
		{"a long line of code is cut, not lost", "```\n  abcdefgh ij\n```", 8,
			[]string{"```", "  abcdef", "gh ij", "```"}},
		{"a fence inside a list closes", "- a\n  ```\n  x  y\n  ```\n- b  c", 40,
			[]string{"- a", "  ```", "  x  y", "  ```", "- b c"}},
		{"a nested list stays nested", "- one\n  - two\n    - three", 40,
			[]string{"- one", "  - two", "    - three"}},
		{"a list item wraps under its text", "- one two three\n  1. four five six", 10,
			[]string{"- one two", "  three", "  1. four", "     five", "     six"}},
		{"a paragraph wraps under its indentation", "  one two three", 9, []string{"  one two", "  three"}},
		{"a deep indentation leaves room for the text", strings.Repeat(" ", 30) + "one two", 10,
			[]string{"     one", "     two"}},
		{"a word wider than the room is split under the marker", "- abcdefghij", 6,
			[]string{"-", "  abcd", "  efgh", "  ij"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := wordWrap(tc.in, tc.width); !slices.Equal(got, tc.want) {
				t.Errorf("got  %q\nwant %q", got, tc.want)
			}
		})
	}
}

func TestNoIndentedLineIsWiderThanAsked(t *testing.T) {
	text := "- one two three four\n      - five café \U0001F31F\U0001F31F six\n```\n\t\tx := \"\U0001F31F\U0001F31F\U0001F31F\" + y\n```"
	for width := 2; width <= 40; width++ {
		for _, l := range wordWrap(text, width) {
			if n := visibleLen(l); n > width {
				t.Fatalf("width %d: a line measured %d columns: %q", width, n, l)
			}
		}
	}
}

// An answer still being written may end inside a block of code: its last blank lines are not drawn.
func TestAnOpenFenceDoesNotLeaveBlankLinesAtTheEnd(t *testing.T) {
	if got := wordWrap("```\n  x\n\n\n", 20); !slices.Equal(got, []string{"```", "  x"}) {
		t.Errorf("got %q", got)
	}
}

func TestAnAnswerShowsItsCodeIndented(t *testing.T) {
	tu, _ := newKeyTUI("")
	tu.Width, tu.Height = 80, 24
	lines := tu.messageLines(Message{Author: AuthorAgent, Text: "```\nif x:\n    return 1\n```"}, 60)
	if text := stripANSI(strings.Join(lines, "\n")); !strings.Contains(text, "    return 1") ||
		!strings.Contains(text, "if x:") {
		t.Errorf("the code lost its indentation:\n%s", text)
	}
}
