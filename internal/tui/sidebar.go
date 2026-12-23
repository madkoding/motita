package tui

import (
	"strings"

	"github.com/madkoding/motita/internal/agent"
)

// THE PANEL BESIDE THE WORK: what the model is thinking, summed up, and the commands it runs, with
// how each one went. The conversation says what is being done; this says how, to whoever wants to
// watch, without the two pushing each other off the screen.
//
// It shows the last turn's work, which is the one running while one runs. It takes a third of a
// window wide enough to spare it, and it is not drawn in a narrower one: the steps then carry their
// command in the conversation (see stepLine). Ctrl+B or /sidebar hides it.

const (
	// keySidebar is Ctrl+B.
	keySidebar = 0x02
	// The keys that move the panel's content, leaving the conversation where it is.
	keySideUp   = "\x1b[1;2A" // Shift+↑
	keySideDown = "\x1b[1;2B" // Shift+↓

	// sideFrom is the narrowest window the panel is drawn in, and the other two bound its width.
	sideFrom     = 100
	sideNarrow   = 34
	sideWidest   = 64
	sideRailCols = 3 // the rail and the space on each side of it
)

// sideLog is the work the panel shows: the last turn's, nil when the conversation has none.
func (t *TUI) sideLog() *workLog {
	for i := len(t.messages) - 1; i >= 0; i-- {
		if l := t.messages[i].Log; l != nil {
			return l
		}
	}
	return nil
}

// sideWidth is how many columns the panel's text has, zero when it is not drawn.
func (t *TUI) sideWidth() int {
	w, _ := t.size()
	if t.sideHidden || w < sideFrom || t.sideLog() == nil {
		return 0
	}
	return min(max(w*36/100, sideNarrow), sideWidest)
}

// sideCols is what the panel takes from the conversation, its rail included.
func (t *TUI) sideCols() int {
	if w := t.sideWidth(); w > 0 {
		return w + sideRailCols
	}
	return 0
}

// besideWork puts the panel at the right of the conversation's rows.
func (t *TUI) besideWork(body []string) []string {
	width := t.sideWidth()
	if shown := width > 0; shown != t.motion.sideShown {
		t.motion.sideShown = shown
		t.motion.side = t.begin(revealTime)
	}
	if width == 0 {
		return body
	}
	side := t.comingIn(t.sideLines(width, len(body)), t.motion.side, revealTime)
	left := t.conversationWidth()
	out := make([]string, len(body))
	for i, row := range body {
		row = clipStyled(row, left)
		out[i] = row + strings.Repeat(" ", max(left-visibleLen(row), 0)) + " " + t.paint(inkFaint, glyphRail) + " " + side[i]
	}
	return out
}

// sideLines is the panel, exactly h rows of at most width columns. The thinking is above and the
// commands below; what one of them does not need, the other has. Both show their newest rows,
// unless the person moved them.
func (t *TUI) sideLines(width, h int) []string {
	l := t.sideLog()
	agents := t.sideAgents(width, h/3)
	h -= len(agents)
	thinking := t.thinkingLines(l, width)
	commands := t.commandLines(l, width)

	half := h * 45 / 100
	top := max(half, h-1-len(commands)-1)
	thinking = t.sideWindow(thinking, max(min(len(thinking), top-1), 1))
	rows := append([]string{t.sideHead(inkThink, t.tr("THINKING"), "")}, thinking...)
	rows = append(rows, "", t.sideHead(inkRun, t.tr("COMMANDS"), countLabel(l.commands())))
	rows = append(rows, t.sideWindow(commands, max(h-len(rows), 0))...)
	for len(rows) < h {
		rows = append(rows, "")
	}
	return append(rows[:h], agents...)
}

// countLabel is a count, or nothing when there is none.
func countLabel(n int) string {
	if n == 0 {
		return ""
	}
	return humanTokens(int64(n))
}

// sideHead is the title of one of the panel's parts.
func (t *TUI) sideHead(i ink, title, note string) string {
	head := t.paintStrong(i, title)
	if note != "" {
		head += t.muted("  " + note)
	}
	return head
}

// sideWindow is the n rows of a part that are shown: the last ones, or the ones above them that the
// person moved to. When some are hidden, a row says how many.
func (t *TUI) sideWindow(rows []string, n int) []string {
	if len(rows) <= n || n < 1 {
		return rows[:min(len(rows), max(n, 0))]
	}
	up := min(t.sideScroll, len(rows)-n)
	from := len(rows) - n - up
	out := append([]string{}, rows[from:from+n]...)
	if from > 0 && n > 1 {
		out[0] = t.muted(t.trf("↑ %d above", from+1))
	}
	return out
}

// thinkingLines is the thoughts that ended, a line each, and the one being written, whole.
func (t *TUI) thinkingLines(l *workLog, width int) []string {
	if len(l.thoughts) == 0 && l.live == "" {
		return []string{t.muted(clipLine(t.tr("what the model is thinking shows here"), width))}
	}
	var rows []string
	for _, th := range l.thoughts {
		for i, w := range wordWrap(EscapeControls(th), width-2) {
			mark := "  "
			if i == 0 {
				mark = t.paint(inkThink, glyphMid) + " "
			}
			rows = append(rows, mark+t.muted(w))
		}
	}
	if l.live == "" {
		return rows
	}
	// The thought being written is lit from its newest line up.
	live := wordWrap(plainInline(EscapeControls(strings.TrimSpace(withoutCommands(l.live)))), width-2)
	for i, w := range live {
		k := float64(len(live)-1-i) / 5
		mark := "  "
		if i == len(live)-1 {
			mark = t.paint(inkThink, t.spinFrame()) + " "
		}
		rows = append(rows, mark+t.paint(mix(inkThink, inkMuted, k), w))
	}
	return rows
}

// commands is how many of the log's steps ran a command.
func (l *workLog) commands() int {
	n := 0
	for _, s := range l.steps {
		if s.command != "" {
			n++
		}
	}
	return n
}

// The lines of output shown under a command: the last one's, and one that failed before it.
const (
	lastOutput   = 8
	failedOutput = 5
)

// commandLines is the commands of the turn, oldest first, each with how it is going. The end of the
// output is shown under the newest one and under those that failed: it is what says why.
func (t *TUI) commandLines(l *workLog, width int) []string {
	left := l.commands()
	if left == 0 {
		return []string{t.muted(clipLine(t.tr("what it runs shows here"), width))}
	}
	var rows []string
	for _, s := range l.steps {
		if s.command == "" {
			continue
		}
		left--
		rows = append(rows, t.commandLine(s, width))
		n := 0
		switch {
		case left == 0:
			n = lastOutput
		case s.state == stepFailed:
			n = failedOutput
		}
		for _, o := range s.output[max(len(s.output)-n, 0):] {
			rows = append(rows, "  "+t.muted(clipLine(expandTabs(o), width-2)))
		}
	}
	return rows
}

// expandTabs makes a tab the spaces it stands for: a terminal would jump to its own stop.
func expandTabs(s string) string { return strings.ReplaceAll(s, "\t", "  ") }

// commandLine is one command: how it is going, what it is, and its time or the code it failed with.
func (t *TUI) commandLine(s workStep, width int) string {
	note, noteInk := t.stepTime(s), inkMuted
	if s.exit != "" {
		note, noteInk = strings.TrimSpace(t.trf("exit %s", s.exit)+"  "+note), inkFail
	}
	room := width - 2 - visibleLen(note) - 1
	text := clipLine(EscapeControls(strings.Join(strings.Fields(s.command), " ")), room)
	gap := strings.Repeat(" ", max(room-visibleLen(text), 0)+1)
	switch k := s.settled.at(t.timeNow(), flashFade); {
	case s.state == stepRunning:
		text = t.shimmer(mix(inkFaint, inkRun, s.born.at(t.timeNow(), arriveFade)), text)
	case s.settled.since.IsZero() || k >= 1:
		text = t.color(colBase, 0, text)
	default:
		text = t.paint(mix(stateInk(s.state), inkMuted, k), text)
	}
	return t.stepMark(s) + " " + text + gap + t.paint(noteInk, note)
}

// sideAgents is the background agents of the run, in at most limit rows with their title; nothing
// when there are none, or while their own panel is open.
func (t *TUI) sideAgents(width, limit int) []string {
	var rows []string
	now := t.timeNow()
	for _, a := range t.agents {
		if a.Parent != "" {
			rows = append(rows, t.agentLine(a, width, now))
		}
	}
	if len(rows) == 0 || t.agentsOpen || limit < 3 {
		return nil
	}
	head := []string{"", t.sideHead(inkAuto, t.tr("AGENTS"), t.runningCount())}
	return append(head, rows[max(len(rows)-limit+len(head), 0):]...)
}

// runningCount is how many background agents are still working.
func (t *TUI) runningCount() string {
	n := 0
	for _, a := range t.agents {
		if a.Parent != "" && a.State == agent.AgentRunning {
			n++
		}
	}
	return t.trf("%d running", n)
}

// toggleSidebar shows or hides the panel, and says so when the window has no room for it.
func (t *TUI) toggleSidebar() {
	if w, _ := t.size(); w < sideFrom {
		t.addMessage(AuthorSystem,
			t.trf("The side panel needs a window of at least %d columns; this one has %d.", sideFrom, w))
		return
	}
	t.draw.Lock()
	t.sideHidden = !t.sideHidden
	hidden, empty := t.sideHidden, t.sideLog() == nil
	t.draw.Unlock()
	switch {
	case hidden && empty:
		t.addMessage(AuthorSystem, t.tr("The side panel is off."))
	case empty:
		t.addMessage(AuthorSystem, t.tr("The side panel is on: it opens with the next message."))
	default:
		t.drawFrame()
	}
}

// scrollSide moves the panel's content by delta rows, towards the oldest when positive.
func (t *TUI) scrollSide(delta int) {
	t.draw.Lock()
	most := 0
	if width := t.sideWidth(); width > 0 {
		l := t.sideLog()
		most = max(len(t.thinkingLines(l, width)), len(t.commandLines(l, width)))
	}
	t.sideScroll = min(max(t.sideScroll+delta, 0), most)
	t.draw.Unlock()
	t.drawFrame()
}

// overSide reports whether a column of the screen, counted from one, is on the panel.
func (t *TUI) overSide(col int) bool {
	return t.sideWidth() > 0 && col > t.conversationWidth()
}
