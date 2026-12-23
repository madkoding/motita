package tui

// WHAT THE PERSON SENT, brought back with Ctrl+P and Ctrl+N as a shell does. The arrows stay with
// the conversation and the lists.

// Control keys that walk what was sent.
const (
	keyOlder = 0x10 // Ctrl+P
	keyNewer = 0x0e // Ctrl+N
)

// historyLimit bounds how many messages are kept to bring back.
const historyLimit = 200

// history is what was sent, oldest first. back is how far from the newest the one in the input box
// is, zero while it is the person's own draft, which is kept in draft.
type history struct {
	lines []string
	back  int
	draft string
}

// add keeps a line that was sent, once when it repeats the last.
func (h *history) add(line string) {
	h.back, h.draft = 0, ""
	if n := len(h.lines); line == "" || n > 0 && h.lines[n-1] == line {
		return
	}
	h.lines = append(h.lines, line)
	if len(h.lines) > historyLimit {
		h.lines = h.lines[len(h.lines)-historyLimit:]
	}
}

// recall moves step messages back (negative: forward) and puts that one in the input box. Going
// forward past the newest gives the draft back.
func (t *TUI) recall(step int) {
	h := &t.sent
	to := min(max(h.back+step, 0), len(h.lines))
	if to == h.back || !t.plainInput() {
		return
	}
	if h.back == 0 {
		h.draft = t.draft
	}
	h.back = to
	line := h.draft
	if to > 0 {
		line = h.lines[len(h.lines)-to]
	}
	r := []rune(line)
	t.setDraft(r, len(r))
}

// plainInput reports whether what is typed is a message: no window, list or search has the keys.
func (t *TUI) plainInput() bool {
	return t.menu == nil && !t.answeringConfirm() && !t.asking() && !t.searching && !t.prompting
}
