package tui

import (
	"context"
	"strings"
)

// THE LISTS THE ARROWS MOVE THROUGH.
//
// Everything in the interface that is chosen from a set is chosen the same way: ↑ and ↓ move a
// highlight, Enter takes it, Esc goes back, and typing narrows the list. The models, the
// conversations, the git hosts and the rest used to be printed as text, and picking one meant
// reading its name and typing it back after a command.
//
// A menu needs keys read one at a time. Without character mode the commands keep printing their
// text, which is still the only thing a whole-line terminal can use.

// keyBackTab is Shift+Tab.
const keyBackTab = "\x1b[Z"

// menuItem is one row of a menu. Its texts are already in the interface's language.
type menuItem struct {
	label, note string
	// current marks the value in use now.
	current bool
	// heading titles the rows under it: the highlight skips it, and a filter hides it.
	heading bool
	// run is what choosing the row does, or command the slash command it stands for; a row with
	// neither only informs. The command is a name and not a call because the commands open menus:
	// a call here would make their table depend on itself.
	run     func(t *TUI, ctx context.Context)
	command string
}

// menuState is an open menu. The filter is the draft, so typing, pasting and the caret work in it
// as they do in a message.
type menuState struct {
	title string
	items []menuItem
	// sel is the highlighted row among the ones the filter leaves.
	sel int
	// filter is the draft sel was set for: another one starts again on the first match.
	filter string
	// typed builds the row offered when what was typed matches nothing, for a menu whose list may
	// be incomplete (a model id the provider does not publish). Nil offers nothing.
	typed func(text string) menuItem
	// picked is the row Enter took, kept because the draft that filtered the list is gone by the
	// time the choice is acted on.
	picked *menuItem
	// parent is the menu this one was opened from, where Esc returns.
	parent *menuState
}

// openMenu shows m with its highlight on the value in use, or on the first row.
func (t *TUI) openMenu(m *menuState) {
	m.sel = 0
	for i, it := range m.items {
		if it.current {
			m.sel = i
		}
	}
	m.skipHeading(m.items, +1)
	t.menu = m
	t.drawFrame()
}

// refillMenu replaces the rows of a menu that was opened before its list was known, if the user is
// still in it.
func (t *TUI) refillMenu(m *menuState, items []menuItem) {
	m.items = items
	if t.menu == m {
		t.openMenu(m)
	}
}

// menuOpen reports whether a menu has the keys. An approval goes before it: the agent is waiting.
func (t *TUI) menuOpen() bool { return t.menu != nil && !t.answeringConfirm() }

// rows is what the filter leaves of the menu.
func (m *menuState) rows(filter string) []menuItem {
	filter = strings.TrimSpace(filter)
	if filter == "" {
		return m.items
	}
	var out []menuItem
	for _, it := range m.items {
		if !it.heading && strings.Contains(strings.ToLower(it.label+" "+it.note), strings.ToLower(filter)) {
			out = append(out, it)
		}
	}
	if len(out) == 0 && m.typed != nil {
		out = append(out, m.typed(filter))
	}
	return out
}

// skipHeading moves the highlight off a heading, in the direction it was going.
func (m *menuState) skipHeading(rows []menuItem, step int) {
	for n := 0; n < len(rows) && rows[m.sel].heading; n++ {
		m.sel = (m.sel + step + len(rows)) % len(rows)
	}
}

// menuRows is the rows on screen, with the highlight on one of them: a changed filter puts it back
// on the first.
func (t *TUI) menuRows() []menuItem {
	m := t.menu
	rows := m.rows(t.draft)
	if m.filter != t.draft {
		m.filter, m.sel = t.draft, 0
	}
	if m.sel >= len(rows) {
		m.sel = 0
	}
	return rows
}

// menuKey answers the keys that move inside an open menu, in place: what was typed to filter it
// stays. It reports whether it used the key.
func (t *TUI) menuKey(seq string) bool {
	rows, m := t.menuRows(), t.menu
	sel, ok := movePick(seq, m.sel, len(rows))
	if !ok {
		return false
	}
	step := +1
	if seq == keyUp || seq == keyPgUp || seq == keyEnd {
		step = -1
	}
	m.sel = sel
	m.skipHeading(rows, step)
	t.drawFrame()
	return true
}

// pageRows is how far PgUp and PgDn move a highlight.
const pageRows = 8

// movePick is where a key takes the highlight of a list of n rows: the arrows wrap, as every menu
// here does, and the page keys stop at the ends. ok is false for any other key.
func movePick(seq string, sel, n int) (int, bool) {
	if n == 0 {
		return sel, false
	}
	switch seq {
	case keyUp:
		return (sel - 1 + n) % n, true
	case keyDown:
		return (sel + 1) % n, true
	case keyPgUp:
		return max(sel-pageRows, 0), true
	case keyPgDn:
		return min(sel+pageRows, n-1), true
	case keyHome:
		return 0, true
	case keyEnd:
		return n - 1, true
	default:
		return sel, false
	}
}

// pickMenu keeps the highlighted row for handleMenuLine, before the line ends and takes the filter
// with it.
func (t *TUI) pickMenu() {
	rows := t.menuRows()
	t.menu.picked = nil
	if len(rows) > 0 {
		t.menu.picked = &rows[t.menu.sel]
	}
}

// handleMenuLine acts on the key that ended the line while a menu was open: Enter takes the
// highlighted row, Esc goes back to the menu before, or closes.
func (t *TUI) handleMenuLine(ctx context.Context, line string) {
	m := t.menu
	switch {
	case line == keyEsc:
		t.menu = m.parent
	case m.picked != nil && (m.picked.run != nil || m.picked.command != ""):
		it := *m.picked
		m.picked, t.menu = nil, nil
		if it.run != nil {
			it.run(t, ctx)
		} else {
			t.chooseCommand(ctx, it.command)
		}
		if t.menu != nil {
			t.menu.parent = m
		}
	default:
		// A row that only informs, or a key the menu has no use for.
	}
	t.drawFrame()
}

// menuLines draws the open menu in at most limit rows (zero meaning no limit): its title and where
// the highlight is, then the rows around it.
func (t *TUI) menuLines(limit int) []string {
	rows, m := t.menuRows(), t.menu
	width := t.bodyWidth()
	head := t.strong(m.title)
	if len(rows) > 0 {
		head += t.muted(t.trf("  %d of %d", m.sel+1, len(rows)))
	}
	lines := []string{t.plainLine(clipStyled(head, width))}
	if len(rows) == 0 {
		empty := "  " + t.tr("nothing matches: delete what you typed to see the list")
		return append(lines, t.plainLine(t.muted(clipLine(empty, width))))
	}
	entries := make([]pickEntry, len(rows))
	for i, it := range rows {
		// Names come from outside (a branch, a file, a provider): their control characters are shown.
		entries[i] = pickEntry{label: EscapeControls(it.label), note: EscapeControls(it.note),
			current: it.current, heading: it.heading}
	}
	room := len(entries)
	if limit > 0 {
		room = max(limit-1, 1)
	}
	lines = append(lines, t.pickLines(entries, m.sel, room)...)
	if limit == 1 {
		// One row is all there is: the highlighted option says more than the title.
		return lines[1:2]
	}
	return lines
}

// pickEntry is one row of a list as it is drawn.
type pickEntry struct {
	label, note      string
	current, heading bool
}

// pickLines draws a list in at most room rows, keeping the highlighted one in view: when the list
// is longer, the last row says how many are above and below.
func (t *TUI) pickLines(entries []pickEntry, sel, room int) []string {
	width := t.bodyWidth()
	from, to := 0, len(entries)
	if len(entries) > room {
		if room > 1 {
			room--
		}
		from = min(max(sel-room/2, 0), len(entries)-room)
		to = from + room
	}
	out := make([]string, 0, room+1)
	for _, row := range t.pickRows(entries, sel, width)[from:to] {
		out = append(out, t.plainLine(row))
	}
	if len(out) < len(entries) && room > 1 {
		out = append(out, t.plainLine(t.muted(t.trf("  ↑ %d above · ↓ %d below", from, len(entries)-to))))
	}
	return out
}

// pickRows draws every row of a list, with the descriptions in one column: measured on all of them,
// so it does not move while the list scrolls, and never past the middle of the window.
func (t *TUI) pickRows(entries []pickEntry, sel, width int) []string {
	col := 0
	for _, e := range entries {
		if !e.heading {
			col = max(col, visibleLen(e.label))
		}
	}
	col = min(col, width/2)
	out := make([]string, len(entries))
	for i, e := range entries {
		out[i] = t.pickRow(e, i == sel, col, width)
	}
	return out
}

// pickRow is one row: a marker, a dot on the value in use, the label, and as much of the
// description as fits. The highlighted row is a solid bar, so it is found at a glance; without
// colour the marker is what says it.
func (t *TUI) pickRow(e pickEntry, selected bool, col, width int) string {
	if e.heading {
		return t.color(colAccent, 0, clipLine(e.label, width))
	}
	mark := " "
	if e.current {
		mark = glyphReady
	}
	label := clipLine(e.label, width-4)
	head := mark + " " + label
	note := ""
	if e.note != "" {
		gap := strings.Repeat(" ", max(col-visibleLen(label), 0)+2)
		if room := width - 2 - visibleLen(head) - len(gap); room > 8 {
			note = gap + clipLine(e.note, room)
		}
	}
	if !selected {
		return "  " + t.color(colAccent, 0, head) + t.muted(note)
	}
	row := pickMarker(true) + " " + head + note
	return t.color(0, colAccent, row+strings.Repeat(" ", max(width-visibleLen(row), 0)))
}

// prefill puts text in the input box for the next line, for a choice that needs words only the
// person has: the goal, the address of their own server.
func (t *TUI) prefill(text string) { t.heldDraft, t.heldCaret = text, caret{} }
