package tui

import (
	"context"
	"errors"
	"strings"

	"github.com/madkoding/motita/internal/session"
)

// THE STATUS ROW, right above the input: the one place that says what is going on. While a turn
// runs, the phase it is in, how long it has been and how many actions it took; at rest, how the last
// one ended. On the right, the run's agents, what each provider has used, and the context gauge.
//
// The phase is all it says of the work. What the agent is doing, in words, is the last step of the
// conversation, and the command is in the panel beside it: each fact is on screen once.

// gaugeCells is how long the context gauge is.
const gaugeCells = 10

// statusRow draws the row in w columns.
func (t *TUI) statusRow(w int) string {
	room := w - leftMargin - 1
	left := t.statusParts()
	// The gauges are read once: they do not change while the line is fitted, and the context one
	// asks the runner, which a gateway client may answer over the network.
	used := t.Runner.ConversationSummary()
	agents, gauge := t.agentsLabel(), t.contextLabel(used)
	bar := t.gaugeBar(used)
	sep := "  " + glyphMid + "  "
	fits := func(l []string, r string) bool {
		return visibleLen(strings.Join(l, sep))+2+visibleLen(r) <= room
	}
	join := func(bar string, parts ...string) string {
		return bar + t.muted(strings.Join(nonEmpty(parts...), sep))
	}
	// The right side is shed first, from what is only nice to know: the providers' shares, one at a
	// time, then the drawing of the gauge, then the agents. The left side loses its figures next.
	rights := []string{}
	for n := maxUsageProviders; n >= 0; n-- {
		rights = append(rights, join(bar, gauge, agents, t.usageLabel(n)))
	}
	rights = append(rights, join("", gauge, agents), join("", gauge))
	right := ""
	for _, r := range rights {
		if fits(left, r) {
			right = r
			break
		}
	}
	for len(left) > 1 && !fits(left, right) {
		left = left[:len(left)-1]
	}
	line := clipStyled(strings.Join(left, t.muted(sep)), room)
	gap := max(room-visibleLen(line)-visibleLen(right), 0)
	return t.plainLine(line + strings.Repeat(" ", gap) + right)
}

// statusParts is the left side, most urgent first: a notice that just came in, where the view is
// when it was moved, and the turn.
func (t *TUI) statusParts() []string {
	var parts []string
	if t.liveNotice != "" {
		parts = append(parts, t.color(colSuccess, 0, glyphDot+" "+t.liveNotice))
	}
	if t.scroll > 0 {
		parts = append(parts, t.color(colWarning, 0, t.trf("%s %d lines up", glyphDot, t.scroll)))
	}
	a := t.act
	switch {
	case t.answeringConfirm() || t.busy && t.asking():
		parts = append(parts, t.shimmer(inkWarn, glyphDot+" "+t.tr("waiting for your approval")))
	case t.busy:
		parts = append(parts, t.paint(t.accent(), t.spinFrame())+" "+t.shimmer(t.accent(), t.phaseText()))
	case a.ended != "":
		return append(parts, t.paint(stateInk(a.how), a.ended))
	default:
		return append(parts, t.stateGlyph()+" "+t.muted(t.readyText()))
	}
	parts = append(parts, t.muted(durationText(t.timeNow().Sub(a.started))))
	if a.actions > 0 {
		parts = append(parts, t.muted(t.countText(a.actions, "1 action", "%d actions")))
	}
	return parts
}

// readyText is what the row says before the first turn.
func (t *TUI) readyText() string {
	if t.needsKey() {
		return t.tr("needs a key to start")
	}
	return t.tr("ready")
}

// phaseText is the phase the running turn is in.
func (t *TUI) phaseText() string {
	if t.act.phase == "" {
		return t.tr("working")
	}
	return t.activityText(t.act.phase)
}

// gaugeBar draws how much of the model's context is in use, easing to its new value when it
// changes, in the colour of how much is left. Nothing before the first message.
func (t *TUI) gaugeBar(s session.Snapshot) string {
	if s.Window <= 0 {
		return ""
	}
	m := &t.motion
	if used := min(max(s.Used, 0), 1); used != m.gaugeTo {
		m.gaugeFrom, m.gaugeTo = t.gaugeNow(), used
		m.gauge = t.begin(gaugeEase)
	}
	now := t.gaugeNow()
	i := inkOK
	switch {
	case now >= 0.85:
		i = inkFail
	case now >= 0.6:
		i = inkWarn
	}
	full, empty := "\u2588", glyphMid // █ and ·
	if t.SmoothMotion && !t.NoColor {
		full, empty = "\u2501", "\u2501" // ━, told apart by colour: a terminal with smooth motion has it
	}
	n := int(now*gaugeCells + 0.5)
	if now > 0 {
		n = max(n, 1)
	}
	return t.paint(i, strings.Repeat(full, n)) + t.paint(inkFaint, strings.Repeat(empty, gaugeCells-n)) + " "
}

// gaugeNow is what the gauge shows at this moment.
func (t *TUI) gaugeNow() float64 {
	m := &t.motion
	return m.gaugeFrom + (m.gaugeTo-m.gaugeFrom)*ease(m.gauge.at(t.timeNow(), gaugeEase))
}

// howEnded is the state a turn that returned err ended in.
func howEnded(err error) stepState {
	switch {
	case err == nil:
		return stepDone
	case errors.Is(err, context.Canceled):
		return stepStopped
	default:
		return stepFailed
	}
}
