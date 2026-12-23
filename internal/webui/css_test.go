package webui

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// pageCSS is the page's own stylesheet as one text: index.css is the list of its parts, in order.
func pageCSS(t *testing.T) string {
	t.Helper()
	read := func(name string) string {
		b, err := os.ReadFile("../../web/src/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	return regexp.MustCompile(`@import "\./(styles/[\w-]+\.css)";`).ReplaceAllStringFunc(read("index.css"),
		func(line string) string { return read(strings.Split(line, `"`)[1]) })
}

// The pinned input's text (.turn-text, under the card's bar) scrolls on its own, held to a share of
// the screen, so a long message never covers the conversation and its menu is never clipped.
func TestPinnedMessageHeightLimit(t *testing.T) {
	css := pageCSS(t)
	if !regexp.MustCompile(`(?s)\.turn-text\s*\{[^}]*max-height:[^}]*overflow-y:\s*auto`).MatchString(css) {
		t.Error("pinned message lacks max-height + overflow-y: auto")
	}
	i := strings.Index(css, "@media (max-width: 640px) {\n  .msg {")
	if i < 0 || !strings.Contains(css[i:], ".turn-text { max-height: 14vh") {
		t.Error("mobile media query lacks the compact pinned limit")
	}
}
