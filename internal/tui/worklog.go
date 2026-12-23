package tui

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/madkoding/motita/internal/agent"
)

// THE WORK OF A TURN: what it is going to do, what it did, what it thought and what it ran.
//
// A turn reports itself line by line (see noteActivity). The lines used to be spread over the
// interface as they came: the latest one beside two spinners, a counter of actions in the
// conversation, and the commands, their output and the reasoning nowhere. They are kept here
// instead, once, and drawn in two places that say different things: the conversation shows the plan
// and the steps in words, and the panel beside it (see sidebar.go) the thinking and the commands.
//
// A message holds its turn's log, so the account of a turn stays with its answer.

// workLog is what one turn has reported so far. Guarded by draw while the turn runs.
type workLog struct {
	// goal is what the agent understood it was asked, and plan the steps it means to take. A turn
	// that goes straight to work has neither. doneWhen is what it takes for the work to be finished.
	goal     string
	plan     []string
	doneWhen string

	steps []workStep
	// next is what the round under way has still to do.
	next []string
	// thoughts is a line for each thought that ended, and live the one being written.
	thoughts []string
	live     string

	// summary is how the turn ended, how long it took and what it did: empty while it runs.
	summary string
	// touched is when a step last ended, for the flash that says so.
	touched moment
}

// stepState is where a step is.
type stepState int

const (
	stepRunning stepState = iota
	stepDone
	stepFailed
	stepStopped
	// stepNote and stepVerdict are not actions: something the agent said between two of them, and
	// what the person answered when it asked to run one.
	stepNote
	stepVerdict
)

// workStep is one action of the turn: what it was for, the command it ran and how that went.
type workStep struct {
	words, command string
	output         []string // the last lines of what it printed
	exit           string   // the code of a command that failed
	state          stepState
	started, ended time.Time
	// born and settled are its two movements: it lights up when it starts, and flashes when it ends.
	born, settled moment
}

const (
	// outputKept is how many lines of a command's output are remembered: its end, where the result is.
	outputKept = 12
	// thoughtWidth bounds the one line a thought is remembered by.
	thoughtWidth = 160
	// thoughtsKept bounds how many are remembered.
	thoughtsKept = 60
	// stepsShown is how many steps the conversation lists when it was not asked for all of them.
	stepsShown = 6
)

// planItem reads one numbered step of a plan: "2. do this  ->  the command".
var planItem = regexp.MustCompile(`^\s*\d+[.)]\s+(.*?)(?:\s+->\s+.*)?$`)

// takePlan reads the plan the agent reported.
func (l *workLog) takePlan(text string) {
	l.plan = nil
	for _, line := range strings.Split(text, "\n") {
		if m := planItem.FindStringSubmatch(line); m != nil {
			l.plan = append(l.plan, m[1])
		}
	}
}

// think remembers a thought that ended, by one line of it.
func (l *workLog) think(text string) {
	l.live = ""
	line := thoughtLine(text)
	if line == "" || len(l.thoughts) > 0 && l.thoughts[len(l.thoughts)-1] == line {
		return
	}
	l.thoughts = append(l.thoughts, line)
	if len(l.thoughts) > thoughtsKept {
		l.thoughts = l.thoughts[len(l.thoughts)-thoughtsKept:]
	}
}

// boldHeading is a line that is nothing but a heading: the title some models give each thought.
var boldHeading = regexp.MustCompile(`(?m)^\s*(?:\*\*([^*\n]+)\*\*|#+\s+(.+?))\s*$`)

// sentenceEnd is where the first sentence of a thought ends.
var sentenceEnd = regexp.MustCompile(`[.!?…](?:\s|$)|\n`)

// thoughtLine sums up a thought in one line: the last heading the model gave it, or else its first
// sentence.
func thoughtLine(text string) string {
	text = strings.TrimSpace(withoutCommands(text))
	if all := boldHeading.FindAllStringSubmatch(text, -1); len(all) > 0 {
		last := all[len(all)-1]
		text = last[1] + last[2]
	} else if at := sentenceEnd.FindStringIndex(text); at != nil {
		text = text[:at[1]]
	}
	text = strings.Join(strings.Fields(plainInline(text)), " ")
	if visibleLen(text) > thoughtWidth {
		cut, _ := splitAtWidth(text, thoughtWidth-1)
		text = strings.TrimSpace(text[:cut]) + "…"
	}
	return text
}

// withoutCommands is a live snapshot without the commands the agent is writing in it: they are in
// the list of commands as soon as they run.
func withoutCommands(text string) string {
	if !strings.Contains(text, "$ ") {
		return text
	}
	var kept []string
	for _, l := range strings.Split(text, "\n") {
		if !strings.HasPrefix(l, "$ ") {
			kept = append(kept, l)
		}
	}
	return strings.Join(kept, "\n")
}

// startStep adds an action to the log. The one before it is over, whether or not it said so.
func (t *TUI) startStep(l *workLog, words, command string) {
	t.settleStep(l, stepDone)
	if l.live != "" {
		l.think(l.live)
	}
	if at := slices.Index(l.next, words); at >= 0 {
		l.next = l.next[at+1:]
	}
	l.steps = append(l.steps, workStep{words: words, command: command, started: t.timeNow(), born: t.begin(arriveFade)})
}

// running is the step under way, nil when there is none. Only the last action can be.
func (l *workLog) running() *workStep {
	for i := len(l.steps) - 1; i >= 0; i-- {
		if s := &l.steps[i]; s.action() {
			if s.state == stepRunning {
				return s
			}
			return nil
		}
	}
	return nil
}

// action reports whether the step is something the agent did.
func (s workStep) action() bool { return s.state < stepNote }

// settleStep ends the step still running, if there is one.
func (t *TUI) settleStep(l *workLog, how stepState) {
	if s := l.running(); s != nil {
		s.state, s.ended, s.settled = how, t.timeNow(), t.begin(flashFade)
		l.touched = s.settled
	}
}

// takeOutput gives a command's result to the step that ran it.
func (t *TUI) takeOutput(l *workLog, exit, output string) {
	s := l.running()
	if s == nil {
		return
	}
	how := stepDone
	if exit != "0" {
		how, s.exit = stepFailed, exit
	}
	lines := nonEmpty(strings.Split(EscapeControls(output), "\n")...)
	s.output = lines[max(len(lines)-outputKept, 0):]
	t.settleStep(l, how)
}

// note adds something the agent said between two actions.
func (l *workLog) note(text string) {
	if text = strings.TrimSpace(text); text != "" {
		l.steps = append(l.steps, workStep{words: text, state: stepNote})
	}
}

// closeLog ends the log with the turn: how it went, in a line.
func (t *TUI) closeLog(l *workLog, err error, summary string) {
	t.settleStep(l, howEnded(err))
	l.summary, l.next, l.live = summary, nil, ""
}

// actions is how many of the log's steps are actions.
func (l *workLog) actions() int {
	n := 0
	for _, s := range l.steps {
		if s.action() {
			n++
		}
	}
	return n
}

// noteLog files one line of the turn in its log. Called with draw held.
func (t *TUI) noteLog(l *workLog, line string) {
	if words, rest, ok := agent.SplitDoing(line); ok {
		command, _ := strings.CutPrefix(rest, "running: ")
		t.startStep(l, words, command)
		return
	}
	if m := exitCode.FindStringSubmatch(line); m != nil {
		_, output, _ := strings.Cut(line, "\n")
		t.takeOutput(l, m[1], output)
		return
	}
	if command, ok := strings.CutPrefix(line, "running: "); ok {
		t.startStep(l, "", command)
		return
	}
	if label, ok := toolLabel(line); ok {
		if s := l.running(); s != nil && s.words != "" && s.command == "" {
			// The tool of the step just announced in words: how it is done, not another step.
			s.command = strings.TrimPrefix(label, "using ")
			return
		}
		t.startStep(l, label, "")
		return
	}
	if thought, ok := strings.CutPrefix(line, agent.ThinkingPrefix); ok {
		if plan, ok := strings.CutPrefix(thought, "plan:\n"); ok {
			l.live = ""
			l.takePlan(plan)
			return
		}
		if criteria, ok := strings.CutPrefix(thought, "done means:\n- "); ok {
			l.live, l.doneWhen = "", strings.ReplaceAll(criteria, "\n- ", "; ")
			return
		}
		l.think(thought)
		return
	}
	if goal, ok := strings.CutPrefix(line, "understood: "); ok {
		l.goal = strings.TrimSpace(goal)
		return
	}
	if assumed, ok := strings.CutPrefix(line, "assuming: "); ok {
		l.note(t.trf("assuming: %s", assumed))
		return
	}
	if agent.IsRetryLine(line) {
		t.settleStep(l, stepDone)
		l.note(t.tr("That did not pass; trying again."))
	}
}

// workLines draws the turn's plan and steps in the conversation.
func (t *TUI) workLines(l *workLog, inner int) []string {
	var lines []string
	head := func(i ink, title, note string) {
		if len(lines) > 0 {
			lines = append(lines, t.cell("", inner))
		}
		row := t.paintStrong(i, title)
		if note != "" {
			row += t.muted("  " + note)
		}
		lines = append(lines, t.cell(row, inner))
	}
	if l.goal != "" || len(l.plan) > 0 {
		head(inkThink, t.tr("What it will do"), "")
		lines = append(lines, t.planLines(l, inner)...)
	}
	title := t.tr("What it is doing")
	if l.summary != "" {
		title = t.tr("What it did")
	}
	if len(l.steps) > 0 {
		head(inkRun, title, l.summary)
		lines = append(lines, t.stepLines(l, inner)...)
	}
	if len(l.next) == 0 {
		return lines
	}
	if len(l.plan) == 0 {
		head(inkThink, t.tr("What it will do"), "")
	}
	return append(lines, t.nextLines(l, inner)...)
}

// nextLines is what the round under way has still to do.
func (t *TUI) nextLines(l *workLog, inner int) []string {
	lines := make([]string, 0, len(l.next))
	for _, words := range l.next {
		what := clipLine(EscapeControls(t.tr(words)), inner-leftMargin-4)
		lines = append(lines, t.cell("  "+t.paint(inkThink, glyphMissing)+" "+t.muted(what), inner))
	}
	return lines
}

// planLines is what the agent understood and the steps it means to take, numbered.
func (t *TUI) planLines(l *workLog, inner int) []string {
	var lines []string
	add := func(mark, text string) {
		room := inner - leftMargin - 2 - visibleLen(mark)
		for i, w := range wordWrap(EscapeControls(text), room) {
			if i > 0 {
				mark = strings.Repeat(" ", visibleLen(mark))
			}
			lines = append(lines, t.cell("  "+t.paint(inkThink, mark)+w, inner))
		}
	}
	if l.goal != "" {
		add("", l.goal)
	}
	for i, p := range l.plan {
		add(pad(strconv.Itoa(i+1), 3), p)
	}
	if l.doneWhen != "" {
		add("", t.trf("Done when: %s", l.doneWhen))
	}
	return lines
}

// stepLines is the steps, newest last: all of them when the person asked for every action, or else
// the last few after a line that counts the rest. What the agent said is never left out.
func (t *TUI) stepLines(l *workLog, inner int) []string {
	skip := 0
	if !t.ShowActions {
		skip = max(l.actions()-stepsShown, 0)
	}
	var lines []string
	if skip > 0 {
		lines = append(lines, t.cell(t.muted("  "+t.countText(skip, "… 1 earlier step", "… %d earlier steps")), inner))
	}
	for _, s := range l.steps {
		if !s.action() {
			lines = append(lines, t.noteLines(s, inner)...)
			continue
		}
		if skip > 0 {
			skip--
			continue
		}
		lines = append(lines, t.stepLine(s, inner))
	}
	return lines
}

// noteLines is something said between two steps: by the agent, why it takes the ones after it, or by
// the person, what they answered.
func (t *TUI) noteLines(s workStep, inner int) []string {
	var lines []string
	mark, fg := t.paint(inkThink, glyphPrompt), colBase
	if s.state == stepVerdict {
		mark, fg = t.paint(inkWarn, glyphDot), colMuted
	}
	for _, w := range wordWrap(plainInline(EscapeControls(s.words)), inner-leftMargin-4) {
		lines = append(lines, t.cell("  "+mark+" "+t.color(fg, 0, w), inner))
		mark = " "
	}
	return lines
}

// stepLine is one step: how it is going, what it is for and how long it took. The command goes with
// it only when there is no panel to show it.
func (t *TUI) stepLine(s workStep, inner int) string {
	words := EscapeControls(t.stepWords(s))
	command := EscapeControls(strings.Join(strings.Fields(s.command), " "))
	took := t.stepTime(s)
	room := inner - leftMargin - 4 - visibleLen(took) - 1
	left := clipLine(words, room)
	text := left
	switch k := s.settled.at(t.timeNow(), flashFade); {
	case s.state == stepRunning:
		text = t.shimmer(mix(inkFaint, t.accent(), s.born.at(t.timeNow(), arriveFade)), left)
	case s.settled.since.IsZero() || k >= 1:
		text = t.color(colBase, 0, left)
	default:
		text = t.paint(mix(stateInk(s.state), inkMuted, k), left)
	}
	if spare := room - visibleLen(left) - 3; t.sideWidth() == 0 && command != "" && command != words && spare > 8 {
		note := clipLine(command, spare)
		left += " " + glyphMid + " " + note
		text += t.muted(" " + glyphMid + " " + note)
	}
	gap := strings.Repeat(" ", max(room-visibleLen(left), 0)+1)
	return t.cell("  "+t.stepMark(s)+" "+text+gap+t.muted(took), inner)
}

// stepWords is what a step was for: the agent's words, a tool's label, or the command itself.
func (t *TUI) stepWords(s workStep) string {
	if s.words == "" {
		return shortCommand(s.command)
	}
	return t.eventLabel(t.tr(s.words))
}

// stateInk is the colour of how a step ended.
func stateInk(s stepState) ink {
	switch s {
	case stepDone:
		return inkOK
	case stepFailed:
		return inkFail
	default:
		return inkMuted
	}
}

// stepMark says how a step is going, by shape as well as by colour.
func (t *TUI) stepMark(s workStep) string {
	switch s.state {
	case stepRunning:
		return t.paint(t.accent(), t.spinFrame())
	case stepDone:
		return t.paint(inkOK, glyphPassed)
	case stepFailed:
		return t.paint(inkFail, glyphFailed)
	default:
		return t.muted(glyphCancelled)
	}
}

// stepTime is how long a step took, or has been running. Under a second it is not worth saying.
func (t *TUI) stepTime(s workStep) string {
	end := s.ended
	if s.state == stepRunning {
		end = t.timeNow()
	}
	if d := end.Sub(s.started); d >= time.Second {
		return durationText(d)
	}
	return ""
}
