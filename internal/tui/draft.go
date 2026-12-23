package tui

// Editing inside the draft: a caret that moves with the arrows and Ctrl+A/E, Ctrl+W, and the
// navigation keys that act on the screen while leaving what was typed where it is.

// caret is where typing goes in the draft, as a rune index. It belongs to the draft it was set
// for: when the draft is changed by anything other than the editing below (Enter, Esc, a
// completion), the caret is simply at its end again, without every one of those places having to
// remember to move it.
type caret struct {
	pos   int
	draft string
}

// Control keys that edit the line, as the readline convention every shell uses names them.
const (
	keyLineStart = 0x01 // Ctrl+A
	keyLineEnd   = 0x05 // Ctrl+E
	keyWordBack  = 0x17 // Ctrl+W
)

// draftCaret is the draft as runes and the caret's index in it.
func (t *TUI) draftCaret() ([]rune, int) {
	r := []rune(t.draft)
	if t.caret.draft != t.draft {
		return r, len(r)
	}
	return r, min(max(t.caret.pos, 0), len(r))
}

// setDraft replaces the draft and puts the caret at pos.
func (t *TUI) setDraft(r []rune, pos int) {
	t.draft = string(r)
	t.caret = caret{pos: pos, draft: t.draft}
}

// insertDraft types s at the caret.
func (t *TUI) insertDraft(s string) {
	r, pos := t.draftCaret()
	in := []rune(s)
	out := make([]rune, 0, len(r)+len(in))
	out = append(append(append(out, r[:pos]...), in...), r[pos:]...)
	t.setDraft(out, pos+len(in))
}

// deleteBack removes the n runes before the caret.
func (t *TUI) deleteBack(n int) {
	r, pos := t.draftCaret()
	n = min(n, pos)
	t.setDraft(append(r[:pos-n:pos-n], r[pos:]...), pos-n)
}

// wordBefore is how many runes Ctrl+W removes: the spaces before the caret and the word before
// them.
func wordBefore(r []rune, pos int) int {
	i := pos
	for i > 0 && r[i-1] == ' ' {
		i--
	}
	for i > 0 && r[i-1] != ' ' {
		i--
	}
	return pos - i
}

// editKey answers the control bytes that edit the line. It reports whether b was one of them.
func (t *TUI) editKey(b byte) bool {
	r, pos := t.draftCaret()
	switch b {
	case keyLineStart:
		t.setDraft(r, 0)
	case keyLineEnd:
		t.setDraft(r, len(r))
	case keyWordBack:
		t.deleteBack(wordBefore(r, pos))
		t.filterLive()
	case keyOlder:
		t.recall(+1)
	case keyNewer:
		t.recall(-1)
	default:
		return false
	}
	t.drawFrame()
	return true
}

// moveCaret answers ← and → inside a draft. ← is always taken while there is a draft; → only
// until the caret is at the end, where it keeps its meaning of accepting the completion.
func (t *TUI) moveCaret(seq string) bool {
	r, pos := t.draftCaret()
	switch {
	case len(r) == 0:
		return false
	case seq == keyLeft:
		t.setDraft(r, max(pos-1, 0))
	case seq == keyRight && pos < len(r):
		t.setDraft(r, pos+1)
	default:
		return false
	}
	t.drawFrame()
	return true
}

// keepsDraft reports whether a navigation key may act with the draft left in place: only while
// the input is a message being written. A window or the search reads the keys as answers.
func (t *TUI) keepsDraft() bool {
	return t.draft != "" && !t.answeringConfirm() && !t.asking() && !t.searching
}

// draftKeepingKeys are the keys that move around the conversation or switch the mode. With a
// draft they are acted on where they are pressed, and what was typed survives them.
var draftKeepingKeys = map[string]bool{
	keyUp: true, keyDown: true, keyPgUp: true, keyPgDn: true, keyHome: true, keyEnd: true,
	keyHalfUp: true, keyHalfDown: true, "\t": true, keyBackTab: true,
	keySideUp: true, keySideDown: true,
}

// keepDraftOn acts on a navigation key without leaving the line, and reports whether it did.
func (t *TUI) keepDraftOn(key string) bool {
	if !draftKeepingKeys[key] || !t.keepsDraft() {
		return false
	}
	t.handleRawKey(key)
	return true
}

// draftKey answers an escape sequence that acts inside a draft: a caret move, or a navigation
// key acted on in place. It reports whether it used the key.
func (t *TUI) draftKey(seq string) bool {
	return t.moveCaret(seq) || t.keepDraftOn(seq)
}

// holdDraft keeps the draft aside while the search takes the input, and restoreDraft gives it
// back, caret included, once the input is a message again.
func (t *TUI) holdDraft() {
	if t.keepsDraft() {
		t.setAside()
	}
}

// setAside keeps the draft and its caret; an empty one leaves what is already kept.
func (t *TUI) setAside() {
	if t.draft != "" {
		t.heldDraft, t.heldCaret = t.draft, t.caret
	}
}

func (t *TUI) restoreDraft() {
	if t.heldDraft == "" || t.answeringConfirm() || t.asking() || t.searching {
		return
	}
	t.draft, t.caret, t.heldDraft = t.heldDraft, t.heldCaret, ""
	t.drawFrame()
}

// inputView is the input box's text as wrapped rows, the rows the box shows, and the caret's row
// (within those shown) and column.
//
// The box shows the last rows, like a terminal, unless the caret is above them: then the rows
// start at the caret's, so the text being edited is always in view.
func (t *TUI) inputView() (rows []string, row, col int) {
	label, shown := t.composerLabel(), t.shownDraft()
	inner := t.inputWidth()
	full := wrapVisible(label+shown, inner)
	_, pos := t.draftCaret()
	before := wrapVisible(label+string([]rune(shown)[:pos]), inner)
	row = len(before) - 1
	col = visibleLen(before[row])
	if col >= inner && row+1 < len(full) {
		row, col = row+1, 0 // the caret sits on the first character of the next row
	}
	start := max(len(full)-inputRows, 0)
	start = min(start, row)
	return full[start:min(start+inputRows, len(full))], row - start, col
}

// controlToken answers Ctrl+D, Ctrl+F and Ctrl+U. They are TOKENS the interface acts on (half a
// page down, search, half a page up). The two scroll keys act in place and leave the draft; the
// search takes the input, so the draft is held aside until it closes.
func (t *TUI) controlToken(b byte) (line string, dispatch, handled bool) {
	key := string(b)
	if t.keepDraftOn(key) {
		return "", false, true
	}
	if key == keyFind {
		t.holdDraft()
	}
	t.draft = ""
	t.drawFrame()
	return key, true, true
}
