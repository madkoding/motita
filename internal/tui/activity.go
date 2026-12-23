package tui

import (
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/madkoding/motita/internal/agent"
)

// WHAT THE TURN IS DOING. The progress lines the agent sends say what the next action is for and
// the command it runs, the phase it is in, that it waits for an approval. turnActivity keeps the
// phase for the status row and counts the actions, so the turn can close with one line that says
// what it did; the actions themselves go to the turn's log (see worklog.go).

// turnActivity is the phase the running turn is in and what it has done so far, and, once it is
// over, how it ended. Guarded by draw.
type turnActivity struct {
	phase   string
	started time.Time
	actions int
	edits   int
	failed  int
	// named says the last line put the next action in words, and the line of its tool is still to come.
	named bool
	// ended is the line that says how the turn ended, and how is that in one word; ended is empty
	// while the turn runs.
	ended string
	how   stepState
	// log is where the turn's work is kept (see worklog.go), nil for one that keeps none.
	log *workLog
}

// activityWidth keeps a command shown in place of the words of a step short.
const activityWidth = 48

// exitCode reads the code of an "output (exit N):" line.
var exitCode = regexp.MustCompile(`^output \(exit (-?\d+)\)`)

// editing are the words of an action that changes the project's files.
var editing = map[string]bool{"Writing a file": true, "Editing a file": true, "Changing files": true}

// startActivity clears the account at the start of a turn.
func (t *TUI) startActivity() {
	t.act = turnActivity{started: t.timeNow()}
}

// noteActivity reads one progress line of the running turn: the phase it says the turn is in, the
// count of what was done, and the turn's log. A line that is none of them (the answer's text, a
// gateway message) changes nothing.
func (t *TUI) noteActivity(line string) {
	t.draw.Lock()
	defer t.draw.Unlock()
	a := &t.act
	if answer, ok := answerSnapshot(line); ok {
		if answer != "" {
			a.phase = "writing the answer"
		}
		return
	}
	if phase := a.count(line); phase != "" {
		a.phase = phase
	}
	if a.log == nil {
		return
	}
	if startsAction(line) {
		t.keepSaid(a.log)
	}
	t.noteLog(a.log, line)
}

// startsAction says line announces an action.
func startsAction(line string) bool {
	return strings.HasPrefix(line, agent.DoingPrefix) || strings.HasPrefix(line, "running: ") ||
		strings.HasPrefix(line, "[using tool:")
}

// count counts what a progress line says was done and returns the phase it puts the turn in, "" when
// it says neither.
func (a *turnActivity) count(line string) string {
	if startsAction(line) {
		words, how, ok := agent.SplitDoing(line)
		if again := a.named && strings.HasPrefix(line, "[using tool:"); !again {
			a.actions++
		}
		a.named = ok && how == ""
		if editing[words] {
			a.edits++
		}
		return "carrying out a step"
	}
	if m := exitCode.FindStringSubmatch(line); m != nil {
		if m[1] != "0" {
			a.failed++
		}
		return "deciding the next step..."
	}
	switch {
	case strings.HasPrefix(line, agent.ThinkingPrefix):
		return "thinking"
	case strings.HasPrefix(line, "asking you to approve: "):
		return "waiting for your approval"
	case activityFixed[line], activityForm(line):
		return line
	default:
		return ""
	}
}

// aboutWork says line is one the turn's log or the status row shows in its own way: a phase, an
// action, its output, a thought or what was understood.
func aboutWork(line string) bool {
	if _, isPhase := phaseLabel(line); isPhase || startsAction(line) || activityFixed[line] || activityForm(line) {
		return true
	}
	for _, p := range [...]string{"output (exit ", agent.ThinkingPrefix, "understood: ", "assuming: ",
		"asking you to approve: "} {
		if strings.HasPrefix(line, p) {
			return true
		}
	}
	return agent.IsRetryLine(line)
}

// keepSaid moves what the agent had written before an action from the open answer to the log: it
// was talking while it worked, and the answer starts again after it. Called with draw held.
func (t *TUI) keepSaid(l *workLog) {
	for i := range t.messages {
		if m := &t.messages[i]; m.Pending && m.Log == l && m.Text != "" {
			l.note(m.Text)
			// A plan reports its words as a thought too: they are said once, where they were read.
			said := thoughtLine(m.Text)
			l.thoughts = slices.DeleteFunc(l.thoughts, func(th string) bool { return th == said })
			m.Text = ""
		}
	}
}

// activityForm says line is one of the phase lines that carry a value.
func activityForm(line string) bool {
	for _, f := range activityForms {
		if f.re.MatchString(line) {
			return true
		}
	}
	return false
}

// shortCommand is a command on one line, cut to activityWidth columns.
func shortCommand(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if visibleLen(s) <= activityWidth {
		return s
	}
	cut, _ := splitAtWidth(s, activityWidth-1)
	return s[:cut] + "…"
}

// turnSummary is the line a turn closes with: how it ended, how long it took, and what it did.
func (t *TUI) turnSummary(err error) string {
	t.draw.Lock()
	a := t.act
	t.draw.Unlock()
	mark, how := glyphPassed, "done in %s"
	switch howEnded(err) {
	case stepDone:
	case stepStopped:
		mark, how = glyphCancelled, "stopped after %s"
	default:
		mark, how = glyphFailed, "failed after %s"
	}
	parts := []string{mark + " " + t.trf(how, durationText(t.timeNow().Sub(a.started)))}
	if a.actions > 0 {
		parts = append(parts, t.countText(a.actions, "1 action", "%d actions"))
	}
	if a.edits > 0 {
		parts = append(parts, t.countText(a.edits, "1 file change", "%d file changes"))
	}
	if a.failed > 0 {
		parts = append(parts, t.countText(a.failed, "1 command failed", "%d commands failed"))
	}
	return strings.Join(parts, " "+glyphMid+" ")
}

// countText is a count with its noun, one or many.
func (t *TUI) countText(n int, one, many string) string {
	if n == 1 {
		return t.tr(one)
	}
	return t.trf(many, n)
}

// endedWords is how a turn ended, for a status row whose figures are said in the conversation.
var endedWords = map[stepState]string{
	stepDone:    glyphPassed + " finished",
	stepFailed:  glyphFailed + " failed",
	stepStopped: glyphCancelled + " stopped",
}

// closeTurn settles the account of the turn: its log and the status row say how it ended, and a
// light in that colour crosses the header.
func (t *TUI) closeTurn(err error) {
	line := t.turnSummary(err)
	t.draw.Lock()
	defer t.draw.Unlock()
	a := &t.act
	a.ended, a.how = line, howEnded(err)
	if a.log != nil {
		t.closeLog(a.log, err, line)
		if len(a.log.steps) > 0 {
			// The figures are with the steps they count, in the conversation.
			a.ended = t.tr(endedWords[a.how])
		}
	}
	t.motion.end, t.motion.endInk = t.begin(endSweep), stateInk(a.how)
}
