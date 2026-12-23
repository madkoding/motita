package tui

import (
	"sync"

	"github.com/madkoding/motita/internal/i18n"
)

// Wrapping a message is the expensive part of a frame: the words are measured rune by rune, the
// inline marks are stripped and every row is coloured. A conversation of a hundred turns did all
// of it again on every keystroke, for rows that had not changed since they were first drawn.
//
// The rows of a message are therefore kept, keyed by everything they are made from. A key that
// differs in any of those - the text, the flags, the width, the search, the language, colour on or
// off - is a different entry, so a stale row can never be shown. The message being written (the
// pending one) is never kept, nor one whose last step has just ended: they move on every frame.

// wrapKey is everything a message's rows depend on.
type wrapKey struct {
	m       Message
	width   int
	query   string
	lang    i18n.Lang
	noColor bool
	accent  ink  // the mode's colour, which the rows are drawn in
	panel   bool // the panel is open, so the steps leave their commands to it
}

// wrapCache holds the rows of the messages already laid out. It has a lock of its own because the
// rows are asked for both while painting (under draw) and from the scroll clamp (outside it).
type wrapCache struct {
	mu   sync.Mutex
	rows map[wrapKey][]string
}

// wrapCacheSlack is how many entries the cache may hold beyond two per message (the layout and
// the scroll clamp measure at different widths) before it is emptied: edited and deleted messages
// leave entries behind, and emptying now and then is simpler than tracking each one.
const wrapCacheSlack = 64

// cachedMessageLines is messageLines, remembered. The slice returned is shared with the cache, so
// the caller copies from it and never writes into it.
func (t *TUI) cachedMessageLines(m Message, inner, messages int) []string {
	if m.Pending || m.Log != nil && m.Log.touched.at(t.timeNow(), flashFade) < 1 {
		return t.messageLines(m, inner)
	}
	key := wrapKey{m: m, width: inner, query: t.query, lang: t.Lang, noColor: t.NoColor,
		accent: t.accent(), panel: t.sideWidth() > 0}
	c := &t.wrapped
	c.mu.Lock()
	defer c.mu.Unlock()
	if rows, ok := c.rows[key]; ok {
		return rows
	}
	if c.rows == nil || len(c.rows) > 2*messages+wrapCacheSlack {
		c.rows = map[wrapKey][]string{}
	}
	rows := t.messageLines(m, inner)
	c.rows[key] = rows
	return rows
}
