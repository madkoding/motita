package onboard

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/madkoding/motita/internal/i18n"
)

// KeyMode puts the terminal into character-at-a-time input with no echo, and returns the function
// that puts it back. ok is false when it could not (no terminal, a platform without the mode): the
// setup then reads whole lines, the way it always has.
//
// It is a parameter rather than something this package does itself because the terminal belongs to
// the caller: the interface already knows how to switch modes, and a second implementation here
// would be a second place for a terminal to be left unusable.
type KeyMode func() (restore func(), ok bool)

// RunWithKeys is Run with the menus driven by the keyboard: ↑ and ↓ move a highlight, Enter takes
// the highlighted option, and anything typed is still read as before - a number, a name, a model id
// - so nothing a user could do with whole lines is lost. A key being pasted is masked as it is
// typed.
//
// With a nil keys, or one that cannot switch the terminal, it is exactly Run.
func RunWithKeys(
	ctx context.Context, in io.Reader, out io.Writer, configPath string, preset Answers, now time.Time, keys KeyMode,
) (Result, error) {
	return runSetup(ctx, in, out, configPath, preset, now, keys)
}

// menu is a numbered list on screen that the arrows move a highlight through.
type menu struct {
	labels, notes []string
	width         int
	// first is the line the first row was written on, counted by the session's lineCounter, so a
	// redraw knows how far above the prompt the rows are.
	first int
	sel   int
	// top is the first row shown when the list is longer than maxMenuRows and shows a window.
	top int
	// language lets ← and → switch the language of the setup: only the first question offers it.
	language bool
}

// maxMenuRows is how many rows of a list the arrows move through are on screen at once. A redraw
// moves the cursor up to the first of them, which only works while it has not scrolled away.
const maxMenuRows = 12

// windowed reports whether the list is longer than what is shown of it.
func (s *session) windowed(m *menu) bool { return s.lines != nil && len(m.labels) > maxMenuRows }

// menuRows are the rows of the menu as they are on screen: all of them, or the window around the
// highlighted one and a last row that says how many are out of it.
func (s *session) menuRows(m *menu) []string {
	from, to := 0, len(m.labels)
	if s.windowed(m) {
		m.top = min(max(m.top, m.sel-maxMenuRows+1), m.sel)
		from, to = m.top, m.top+maxMenuRows
	}
	var rows []string
	for i := from; i < to; i++ {
		rows = append(rows, s.menuRow(m, i))
	}
	if s.windowed(m) {
		rows = append(rows, clipRow(fmt.Sprintf("%s    %s%s%s", indent, colDim,
			fmt.Sprintf(tr(s.out, "↑ %d above · ↓ %d below"), from, len(m.labels)-to), colReset)))
	}
	return rows
}

// clipRow keeps a row the arrows redraw on one line of the screen: a row that wrapped would put
// every row below it one line further than the redraw counts. The erase takes the last column of a
// row that did not fit, where the terminal left the last character of it.
func clipRow(row string) string { return "\x1b[?7l" + row + "\x1b[K\x1b[?7h" }

// lineCounter counts the lines written through it. The menus are redrawn in place by moving the
// cursor up to their first row, and the distance is only known if every line since is counted.
type lineCounter struct {
	w io.Writer
	n int
}

func (c *lineCounter) Write(p []byte) (int, error) {
	c.n += bytes.Count(p, []byte{'\n'})
	return c.w.Write(p)
}

// showMenu writes a numbered list. With the keyboard driving it, the highlighted row carries the
// marker; without, the rows are written as they always were.
//
// The labels and notes are translated here, once, so the redraws (which write to the terminal
// directly) repeat the translated rows; the column is measured on what is actually shown.
func (s *session) showMenu(labels, notes []string) *menu { return s.showMenuAt(labels, notes, 0) }

// showMenuAt is showMenu with the highlight on row sel, the answer given before when a question is
// asked again. Where whole lines are read Enter takes the first row, whatever was answered.
func (s *session) showMenuAt(labels, notes []string, sel int) *menu {
	shownLabels := make([]string, len(labels))
	shownNotes := make([]string, len(notes))
	for i := range labels {
		shownLabels[i], shownNotes[i] = tr(s.out, labels[i]), tr(s.out, notes[i])
	}
	labels, notes = shownLabels, shownNotes
	m := &menu{labels: labels, notes: notes, width: labelWidth(labels)}
	if s.lines != nil {
		m.first, m.sel = s.lines.n, max(sel, 0)
	}
	for _, row := range s.menuRows(m) {
		fmt.Fprintln(s.out, row)
	}
	return m
}

// menuRow is one row of a menu, without its line break.
func (s *session) menuRow(m *menu, i int) string {
	row := optionRow(i+1, m.labels[i], m.width, m.notes[i], s.lines != nil && i == m.sel)
	if s.lines != nil {
		row = clipRow(row)
	}
	return row
}

// choose asks for an answer to a menu. With the keyboard it is the highlighted option unless
// something was typed; without, it is ask.
func (s *session) choose(ctx context.Context, prompt string, m *menu) (string, error) {
	return s.question(ctx, prompt, m, false)
}

// question is ask, with the menu it answers and whether the answer is a secret.
//
// Escape on an empty answer is errBack; with something typed it clears it.
func (s *session) question(ctx context.Context, prompt string, m *menu, secret bool) (string, error) {
	s.asked = true
	// Translated here, before the keyboard path writes it to the raw terminal; a translation keeps
	// the "[1" that withDefault rewrites.
	prompt = tr(s.out, prompt)
	if s.lines == nil {
		return s.askLine(ctx, prompt)
	}
	restore, ok := s.keys()
	if !ok {
		return s.askLine(ctx, prompt)
	}
	defer restore()
	s.say("")
	text, err := s.edit(ctx, prompt, m, secret)
	if err != nil {
		return "", err
	}
	text = strings.TrimSpace(text)
	if strings.EqualFold(text, "q") || strings.EqualFold(text, "quit") {
		return "", ErrCancelled
	}
	return text, nil
}

// edit reads one answer a key at a time, drawing the line itself (the terminal's echo is off).
func (s *session) edit(ctx context.Context, prompt string, m *menu, secret bool) (string, error) {
	e := &lineEditor{s: s, prompt: prompt, m: m, secret: secret}
	e.draw()
	for {
		b, err := s.readByte(ctx)
		if err != nil {
			return "", ErrCancelled
		}
		switch {
		case b == '\r' || b == '\n':
			return e.accept(), nil
		case b == 0x03 || (b == 0x04 && len(e.buf) == 0):
			// Ctrl+C reaches the read only if the terminal does not turn it into a signal, and
			// Ctrl+D on an empty line is the end of the input: both leave, as EOF always has.
			fmt.Fprintln(s.out)
			return "", ErrCancelled
		case b == 0x7f || b == 0x08:
			e.backspace()
		case b == 0x1b:
			if text, err := e.escape(); text != "" || err != nil {
				return text, err
			}
		case b < 0x20:
			// Any other control key is not text.
		default:
			e.buf = append(e.buf, s.readRune(b))
			e.draw()
		}
	}
}

// lineEditor is the line being typed in edit: what was typed so far and how to draw it.
type lineEditor struct {
	s      *session
	prompt string
	m      *menu
	secret bool
	buf    []rune
}

// draw rewrites the prompt line with what was typed, masked when it is a secret. It stays on one
// line of the screen: one that wrapped would be written again below itself at every key.
func (e *lineEditor) draw() {
	shown := string(e.buf)
	if e.secret {
		shown = strings.Repeat("•", len(e.buf))
	}
	fmt.Fprint(e.s.lines.w, "\r\x1b[2K\x1b[?7l")
	printPrompt(e.s.lines.w, withDefault(e.prompt, e.m))
	fmt.Fprint(e.s.lines.w, shown+"\x1b[?7h")
}

// accept ends the line on Enter. Enter on an empty line takes the highlighted option, and writes
// it on the line, so what was chosen stays readable above the next question.
func (e *lineEditor) accept() string {
	if len(e.buf) == 0 && e.m != nil {
		e.buf = []rune(strconv.Itoa(e.m.sel + 1))
		e.draw()
	}
	fmt.Fprintln(e.s.out)
	return string(e.buf)
}

// backspace removes the last rune typed, if any.
func (e *lineEditor) backspace() {
	if len(e.buf) > 0 {
		e.buf = e.buf[:len(e.buf)-1]
	}
	e.draw()
}

// escape reads an escape sequence: an arrow moves the menu's highlight, ← and → change the
// language where the question offers it, and Escape itself clears what was typed or, with nothing
// typed, goes back. It returns the answer the key gives, when it gives one.
func (e *lineEditor) escape() (string, error) {
	seq := e.s.readEscape()
	switch {
	case seq == "\x1b" && len(e.buf) == 0:
		fmt.Fprintln(e.s.out)
		return "", errBack
	case seq == "\x1b":
		e.buf = nil
		e.draw()
	case e.m == nil:
		// A line has no list to move through.
	case e.m.language && (seq == "\x1b[C" || seq == "\x1bOC" || seq == "\x1b[D" || seq == "\x1bOD"):
		fmt.Fprintln(e.s.out)
		return string(otherLanguage(e.s.lw.lang)), nil
	case e.s.moveSelection(e.m, seq):
		e.s.redrawMenu(e.m)
		e.draw()
	default:
		// Any other key does nothing.
	}
	return "", nil
}

// otherLanguage is the one of the two languages that is not l.
func otherLanguage(l i18n.Lang) i18n.Lang {
	if l == i18n.ES {
		return i18n.EN
	}
	return i18n.ES
}

// withDefault writes the highlighted option into a prompt's "[1" default, so the prompt names what
// Enter will take as the highlight moves.
func withDefault(prompt string, m *menu) string {
	if m == nil {
		return prompt
	}
	return strings.Replace(prompt, "[1", "["+strconv.Itoa(m.sel+1), 1)
}

// moveSelection applies an arrow to the highlight, wrapping at both ends, and reports whether it
// moved.
func (s *session) moveSelection(m *menu, seq string) bool {
	n := len(m.labels)
	switch seq {
	case "\x1b[A", "\x1bOA":
		m.sel = (m.sel - 1 + n) % n
	case "\x1b[B", "\x1bOB":
		m.sel = (m.sel + 1) % n
	default:
		return false
	}
	return true
}

// redrawMenu rewrites the rows of a menu in place: up to the first row, each row erased and
// written, and back down to the prompt. The moves go to the terminal directly, uncounted, because
// they add no line.
func (s *session) redrawMenu(m *menu) {
	up := s.lines.n - m.first
	w := s.lines.w
	fmt.Fprintf(w, "\r\x1b[%dA", up)
	rows := s.menuRows(m)
	for _, row := range rows {
		fmt.Fprintf(w, "\x1b[2K%s\r\x1b[1B", row)
	}
	if rest := up - len(rows); rest > 0 {
		fmt.Fprintf(w, "\x1b[%dB", rest)
	}
}

// readByte reads one key, giving up when the context is cancelled.
func (s *session) readByte(ctx context.Context) (byte, error) {
	ch := make(chan byteResult, 1)
	go func() {
		b, err := s.in.ReadByte()
		ch <- byteResult{b, err}
	}()
	select {
	case r := <-ch:
		return r.b, r.err
	case <-ctx.Done():
		return 0, ctx.Err()
	}
}

type byteResult struct {
	b   byte
	err error
}

// readEscape completes a key that started with ESC: the terminal sends a whole sequence in one
// write, so what is already buffered is the rest of it, and a bare Escape has nothing behind it.
func (s *session) readEscape() string {
	seq := []byte{0x1b}
	if s.in.Buffered() == 0 {
		return string(seq)
	}
	intro, _ := s.in.ReadByte()
	if intro != '[' && intro != 'O' {
		// Not a sequence: a bare Escape, and the key typed after it is put back to be read as
		// itself.
		_ = s.in.UnreadByte()
		return string(seq)
	}
	seq = append(seq, intro)
	for s.in.Buffered() > 0 && len(seq) < 16 {
		c, _ := s.in.ReadByte()
		seq = append(seq, c)
		if c >= 0x40 && c <= 0x7e {
			break
		}
	}
	return string(seq)
}

// readRune assembles one character from its first byte and the continuation bytes behind it. A
// broken sequence is kept as the replacement character rather than dropped silently.
func (s *session) readRune(first byte) rune {
	if first < utf8.RuneSelf {
		return rune(first)
	}
	buf := []byte{first}
	for !utf8.FullRune(buf) && s.in.Buffered() > 0 {
		c, _ := s.in.ReadByte()
		buf = append(buf, c)
	}
	r, _ := utf8.DecodeRune(buf)
	return r
}
