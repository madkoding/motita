package tui

import (
	"context"
	"errors"
	"strings"

	"github.com/madkoding/motita/internal/agent"
	"github.com/madkoding/motita/internal/i18n"
)

// confirmState is the window a consequential command is approved in.
//
// It is the second thing in the interface that CAPTURES the keys, after the questions window,
// and it exists because the alternative is worse in both directions: refusing silently makes the
// agent useless for the work it was pointed at, and running without asking is the behaviour this
// whole mechanism was built to stop.
//
// The window is drawn while a run is IN FLIGHT. That is the point of it: the command is proposed
// by the agent in the middle of a turn, and the user answers without ending the turn — which is
// why it is driven from the run loop (`awaitRun`) and not from the input loop.
type confirmState struct {
	// req is what the agent is asking to do, carrying the EXACT line. The user approves that
	// text, so that text is what the window shows — never a summary of it.
	req agent.ApprovalRequest
	// reply carries the answer back to the agent. It is buffered, so the interface never
	// blocks on a reader that has already been cancelled.
	reply chan bool
	// allowed marks a command whose shape the person already said "always" to here: the loop
	// answers yes and records it, and no window opens.
	allowed bool
}

// answering reports whether the confirmation window is open.
func (t *TUI) answeringConfirm() bool {
	return t.confirm != nil
}

// confirmRows is how many rows the window needs, which the layout reserves before drawing.
func (t *TUI) confirmRows() int {
	if !t.answeringConfirm() {
		return 0
	}
	return len(t.confirmLines(0))
}

// confirmLines renders the window, capped to at most `max` rows (zero meaning no limit).
//
// The line is drawn FIRST and in full, because it is the thing being decided. A window that
// showed a truncated command would be asking the user to approve something they cannot read,
// which is worse than not asking at all.
func (t *TUI) confirmLines(max int) []string {
	if !t.answeringConfirm() {
		return nil
	}
	width := t.bodyWidth()
	var out []string

	out = append(out, t.confirmLine(t.color(colAccent, colBase, t.tr("The agent wants to run:")), width))
	// The command is WRAPPED rather than clipped: a long line is exactly the one worth reading
	// to the end, and the user is approving this text and not a summary of it.
	//
	// Its control characters are drawn VISIBLY (ESC as ^[): obeyed, they could hide part of the
	// command or redraw it as something else, and the user would approve text they never saw.
	for _, l := range wrapVisible(EscapeControls(t.confirm.req.Command), width-4) {
		out = append(out, t.confirmLine("  "+l, width))
	}
	if t.confirm.req.Reason != "" {
		for _, l := range wrapVisible(EscapeControls(t.confirm.req.Reason), width-4) {
			out = append(out, t.confirmLine("  "+t.muted(l), width))
		}
	}
	out = append(out, t.confirmLine(t.muted(t.tr("y = yes, run it · a = always allow here · Enter or n = no")), width))

	if max > 0 && len(out) > max {
		// The cap keeps the LAST row, so the keys hint always survives the cut: the user has
		// to be able to see how to get out of the window.
		out = append(out[:max-1], out[len(out)-1])
	}
	return out
}

// confirmLine draws one window row with the interface margin.
func (t *TUI) confirmLine(s string, width int) string {
	return t.plainLine(clipStyled("│ "+s, width))
}

// askConfirm hands a command to the interface and waits for the answer.
//
// It is the Approver the agent is given for a run: the agent blocks here — it cannot continue
// without the answer — and the answer comes from the run loop, which is reading the keys while
// this is waiting.
//
// The context is watched on both sides of the handoff, so a cancelled run (Ctrl+C, a closed
// input, a shutdown) does not leave a goroutine parked forever on a window nobody will answer.
func (t *TUI) askConfirm(ctx context.Context, req agent.ApprovalRequest) (bool, error) {
	if req.Background {
		// The window is the main agent's: a background agent's question would queue behind it, or
		// cover it, about a run the user is not looking at. It is refused, and the refusal says so.
		return false, errors.New("a background agent cannot ask for approval here; leave this step to the main agent")
	}
	// A shape the person already said "always" to is still handed to the loop: the loop owns the
	// transcript, so the note that it ran without asking is written there and not from here.
	c := &confirmState{req: req, reply: make(chan bool, 1), allowed: t.alwaysAllowed(req)}

	select {
	case t.approvalChannel() <- c:
	case <-ctx.Done():
		return false, ctx.Err()
	}

	select {
	case approved := <-c.reply:
		return approved, nil
	case <-ctx.Done():
		// A cancelled run REFUSES the command. It is the cautious answer, and it is the honest
		// one: the user did not say yes, and silence is not consent for a consequential action.
		return false, ctx.Err()
	}
}

// approvalChannel returns the channel the run loop listens on, creating it exactly once.
//
// The Once is what makes it safe: this is called from the run loop AND from the agent's own
// goroutine, and a lazy `if nil` check between them is a data race whose worst outcome is each
// caller holding a different channel — the turn hangs with the window never opening.
func (t *TUI) approvalChannel() chan *confirmState {
	t.approvalsOnce.Do(func() { t.approvals = make(chan *confirmState) })
	return t.approvals
}

// approverFor returns the callback the runner installs on the agent for the next turn.
func (t *TUI) approverFor() agent.Approver {
	return t.askConfirm
}

// installApprover hands the runner the channel a consequential command is confirmed through,
// when the runner is one that accepts one.
//
// It is an optional interface rather than a method on Runner so the many small runners in the
// tests — which never run a real agent and therefore never ask anything — keep working unchanged.
func (t *TUI) installApprover() {
	if setter, ok := t.Runner.(interface{ SetApprover(agent.Approver) }); ok {
		setter.SetApprover(t.approverFor())
	}
}

// answerConfirm reads keys until the user answers, then hands the answer back to the agent.
//
// It runs in the RUN LOOP (the main goroutine), which is what makes it possible at all: the
// agent is blocked in a background goroutine waiting on the answer, and the keys are being read
// here. The window closes as soon as the answer is given, so the turn continues immediately.
func (t *TUI) answerConfirm(ctx context.Context, c *confirmState) {
	t.openConfirm(c)
	for t.confirm == c {
		line, ok := t.readLine(ctx)
		if !ok {
			// The input ended or the run was cancelled. The command is NOT approved: the user
			// did not say yes, and a consequential action must not run on a guess.
			t.decideConfirm(false)
			return
		}
		t.handleConfirmLine(line)
	}
}

// openConfirm shows the window for a command the agent is waiting on. A command the person
// already said "always" to here is answered on the spot, with a note, and no window opens.
func (t *TUI) openConfirm(c *confirmState) {
	if c.allowed {
		t.recordConfirm(c.req, verdictAllowedEarlier)
		c.reply <- true
		return
	}
	t.confirm = c
	t.drawFrame()
}

// handleConfirmLine answers the open window with one key. It is the ONE place the keys are read
// as an answer, whether the window is answered where the turn is awaited (answerConfirm) or by the
// input loop while the turn runs beside it.
func (t *TUI) handleConfirmLine(line string) {
	switch line {
	// The Spanish spellings are tolerated as well as the advertised keys: a Spanish typist
	// reaches for them, and accepting an answer the hint did not name costs nothing.
	case "s", "S", "y", "Y", "si", "sí", "yes": // spanish-fixture: accepted input, a Spanish typist reaches for these
		t.decideConfirm(true)
	case "a", "A", "always":
		t.decideAlways()
	case "n", "N", "no", keyEsc, keyEnter:
		// Enter is the CAUTIOUS answer, not the eager one. A stray Enter is far more likely
		// than a considered one, and the action behind this window is the one the user
		// should have to say yes to on purpose.
		t.decideConfirm(false)
	default:
		// Anything else is not an answer: it is redrawn away so the window stays on screen and
		// the keys hint stays visible.
		t.drawFrame()
	}
}

// decideConfirm closes the window with an answer: the decision is recorded in the conversation and
// handed to the agent waiting for it. The window is closed FIRST, so the frame that records the
// decision no longer shows it, and the keys go back to the input.
func (t *TUI) decideConfirm(approved bool) {
	v := verdictRejected
	if approved {
		v = verdictApproved
	}
	t.closeConfirm(approved, v)
}

// decideAlways answers yes and keeps this shape of command allowed here, so the next time, in
// this session or a later one in this folder, it runs without asking. A line with no shape to
// remember is a plain yes.
func (t *TUI) decideAlways() {
	v := verdictApproved
	if t.rememberApproval(t.confirm.req) {
		v = verdictAlways
	}
	t.closeConfirm(true, v)
}

// closeConfirm closes the window with its verdict: recorded, handed to the agent, and the keys go
// back to the input.
func (t *TUI) closeConfirm(approved bool, v verdict) {
	c := t.confirm
	t.confirm = nil
	t.recordConfirm(c.req, v)
	c.reply <- approved
	t.drawFrame()
}

// verdict is how a command's question ended, which is what the transcript records.
type verdict int

const (
	verdictRejected       verdict = iota
	verdictApproved               // yes, this once
	verdictAlways                 // yes, and this shape of command from now on here
	verdictAllowedEarlier         // not asked: the person said "always" to this shape before
)

// verdictText is the sentence the conversation keeps after a decision, so the transcript records
// what was approved, what was not, and what ran without asking.
func verdictText(lang i18n.Lang, req agent.ApprovalRequest, v verdict) string {
	var format string
	switch v {
	case verdictApproved:
		format = "[approved by the user] %s"
	case verdictAlways:
		format = "[approved by the user, always allowed here from now on] %s"
	case verdictAllowedEarlier:
		format = "[allowed earlier in this folder, ran without asking] %s"
	default:
		format = "[rejected by the user] %s"
	}
	return i18n.Tf(lang, format, strings.TrimSpace(req.Command))
}

// confirmHintText is verdictText for a plain yes or no.
func confirmHintText(lang i18n.Lang, req agent.ApprovalRequest, approved bool) string {
	if approved {
		return verdictText(lang, req, verdictApproved)
	}
	return verdictText(lang, req, verdictRejected)
}

// recordConfirm writes that sentence into the conversation.
//
// It is called from the ONE place a window closes, and from the loop that answers an allowed
// command, so no two paths record different things; it is a method on the TUI rather than a bare
// helper so the note lands in the transcript the user reads.
func (t *TUI) recordConfirm(req agent.ApprovalRequest, v verdict) {
	t.addMessage(AuthorAgent, verdictText(t.Lang, req, v))
}

// recordDecision records a plain yes or no.
func (t *TUI) recordDecision(req agent.ApprovalRequest, approved bool) {
	t.addMessage(AuthorAgent, confirmHintText(t.Lang, req, approved))
}
