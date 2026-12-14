package tui

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/madkoding/motita/internal/agent"
)

// WHAT THE TURN IS DOING. A turn used to show a spinner and the word "working" from its first
// second to its last, and the account of what it did only in the answer. The progress lines the
// agent already sends say more than that: what the next action is for and the command it runs,
// the phase it is in, that it waits for an approval. turnActivity keeps the latest of them for the
// spinner, and counts the actions, so the turn can close with one line that says what it did.

// turnActivity is the running turn's latest line and what it has done so far. Guarded by draw.
type turnActivity struct {
	now     string
	started time.Time
	actions int
	edits   int
	failed  int
}

// activityWidth keeps the command shown beside the spinner short: it is a hint, the actions are
// in the transcript.
const activityWidth = 48

// exitCode reads the code of an "output (exit N):" line.
var exitCode = regexp.MustCompile(`^output \(exit (-?\d+)\)`)

// editing are the words of an action that changes the project's files.
var editing = map[string]bool{"Writing a file": true, "Editing a file": true, "Changing files": true}

// startActivity clears the account at the start of a turn.
func (t *TUI) startActivity() {
	t.act = turnActivity{started: t.timeNow()}
}

// noteActivity reads one progress line of the running turn: the line the spinner shows next, and
// the count of what was done. A line that is neither (the answer's text, a gateway message) changes
// nothing.
func (t *TUI) noteActivity(line string) {
	t.draw.Lock()
	defer t.draw.Unlock()
	a := &t.act
	if _, ok := answerSnapshot(line); ok {
		a.now = "writing the answer"
		return
	}
	if words, _, ok := agent.SplitDoing(line); ok {
		a.actions++
		if editing[words] {
			a.edits++
		}
		a.now = line
		return
	}
	if m := exitCode.FindStringSubmatch(line); m != nil {
		if m[1] != "0" {
			a.failed++
		}
		return
	}
	switch {
	case strings.HasPrefix(line, "running: "):
		a.actions++
		a.now = line
	case strings.HasPrefix(line, "[using tool:"):
		a.actions++
		a.now = line
	case strings.HasPrefix(line, agent.ThinkingPrefix):
		a.now = "thinking"
	case strings.HasPrefix(line, "asking you to approve: "):
		a.now = "waiting for your approval"
	case strings.HasPrefix(line, "assuming: "), activityFixed[line], activityForm(line):
		a.now = line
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

// activityLabel is what the spinner says: the latest line in the reader's language, or "working"
// before the turn has said anything.
func (t *TUI) activityLabel() string {
	now := t.act.now
	words, rest, doing := agent.SplitDoing(now)
	switch {
	case now == "":
		return t.tr("working")
	case doing:
		label := t.tr(words)
		if command, ok := strings.CutPrefix(rest, "running: "); ok {
			label += " " + glyphMid + " " + shortCommand(command)
		}
		return label
	case strings.HasPrefix(now, "running: "):
		return t.trf("running %s", shortCommand(strings.TrimPrefix(now, "running: ")))
	case strings.HasPrefix(now, "assuming: "):
		return t.trf("assuming: %s", shortCommand(strings.TrimPrefix(now, "assuming: ")))
	}
	if label, ok := toolLabel(now); ok {
		return t.eventLabel(label)
	}
	return t.activityText(now)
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

// turnSummary is the line a turn that did something closes with: how it ended, how long it took,
// and what it did. A turn that ran no action (a chat answer, a question) has none: its answer is
// all there is to say.
func (t *TUI) turnSummary(err error) string {
	t.draw.Lock()
	a := t.act
	t.draw.Unlock()
	if a.actions == 0 {
		return ""
	}
	mark, how := glyphPassed, "done in %s"
	switch {
	case err == nil:
	case errors.Is(err, context.Canceled):
		mark, how = glyphCancelled, "stopped after %s"
	default:
		mark, how = glyphFailed, "failed after %s"
	}
	parts := []string{mark + " " + t.trf(how, durationText(t.timeNow().Sub(a.started)))}
	parts = append(parts, t.countText(a.actions, "1 action", "%d actions"))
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

// closeTurn writes the turn's summary line, when it has one.
func (t *TUI) closeTurn(err error) {
	if line := t.turnSummary(err); line != "" {
		t.addMessage(AuthorSystem, line)
	}
}
