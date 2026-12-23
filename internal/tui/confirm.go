package tui

import (
	"context"
	"errors"
	"strings"
	"time"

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
	// standing is the earlier decision that already answers yes, verdictRejected when there is none:
	// the loop records it and no window opens.
	standing verdict

	// The window scrolls when the command is taller than the room it has. offset is the first
	// row shown, page how many rows the last frame showed, width the width they were wrapped to,
	// and seen how far down the rows have been shown so far. A yes is refused until seen covers
	// every row: what is approved is the whole text, never the part that happened to fit.
	offset, page, seen, width int

	// choice is the highlighted answer (see confirmAnswers): the first, no, until the arrows move it.
	choice int

	// typedAt is the last key that went on with the message being written when the window opened,
	// and answering says the keys are the window's from now on (see typingOn).
	typedAt   time.Time
	answering bool
}

// confirmPause is how long the keyboard has to rest, once the window is open, before a key is read
// as its answer. The window opens on its own, often in the middle of a word: the rest of the phrase
// was read as an answer, and lost with it. A variable so a test need not wait.
var confirmPause = 600 * time.Millisecond

// typingOn takes a key as part of the message being written when the approval window opened, and
// reports whether it did. Without a pause since the last one it is typing, not an answer: text and
// edits go into the message, and Enter and Escape do nothing. The first key after a pause is the
// window's, and the message waits aside until it closes.
func (t *TUI) typingOn(b byte) bool {
	c := t.confirm
	if c == nil || c.answering {
		return false
	}
	if now := time.Now(); now.Sub(c.typedAt) < confirmPause {
		c.typedAt = now
		t.typeOn(b)
		return true
	}
	c.answering = true
	if !t.asking() && !t.searching {
		t.setAside()
	}
	t.draft = ""
	return false
}

// typeOn applies a key to the message and to nothing else.
func (t *TUI) typeOn(b byte) {
	switch b {
	case 0x1b:
		if s := t.readEscapeLive(); s == pasteStart {
			t.readPaste()
		} else {
			t.moveCaret(s)
		}
	case '\r', '\n', '\t', keyHalfUp[0], keyHalfDown[0], keyFind[0]:
		// Not text: each acts on more than the message.
	default:
		t.handleLiveKey(b)
	}
}

// refuseOpen closes a window nobody waits for any more with a no, and gives the message back to the
// input, which is being read.
func (t *TUI) refuseOpen() {
	c := t.confirm
	if c == nil {
		return
	}
	t.decideConfirm(false)
	if c.answering {
		t.draft = "" // half an answer
		t.restoreDraft()
	}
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
	return len(t.confirmBody()) + 1 + len(t.confirmAnswerRows(0, true))
}

// The answers of the window, in the order they are listed. No is first and highlighted when the
// window opens: a stray Enter is far more likely than a considered one, and it must run nothing.
const (
	answerNo = iota
	answerYes
	answerAlways
)

var confirmAnswers = [][2]string{
	{"No, don't run it", "n"},
	{"Yes, run it this once", "y"},
	{"Yes, and allow every command in this session", "a"},
}

// answers are the ones this question takes: "always" is about commands, and a question that is not
// about one has only yes and no.
func (t *TUI) answers() [][2]string {
	if notACommand(t.confirm.req) {
		return confirmAnswers[:answerAlways]
	}
	return confirmAnswers
}

// answerWord is the answer a typed word gives, and whether it is one.
//
// The Spanish spellings are tolerated as well as the advertised keys: a Spanish typist reaches for
// them, and accepting an answer the hint did not name costs nothing.
func answerWord(line string) (int, bool) {
	switch strings.ToLower(line) {
	case "s", "y", "si", "sí", "yes": // spanish-fixture: accepted input, a Spanish typist reaches for these
		return answerYes, true
	case "a", "always":
		return answerAlways, true
	case "n", "no":
		return answerNo, true
	default:
		return answerNo, false
	}
}

// confirmChoice is the answer Enter gives now: the one the typed word names, or the highlighted one.
func (t *TUI) confirmChoice() int {
	if !t.confirm.answering || t.draft == "" {
		return t.confirm.choice
	}
	choice, _ := answerWord(t.draft)
	return choice
}

// confirmListRows is the smallest window that lists the answers beside a command it cannot show
// whole; a shorter one shows only the highlighted answer, so the command keeps the room.
const confirmListRows = 8

// confirmAnswerRows is the foot of the window: the answers as a list the arrows move through, or
// the keys to type where whole lines are read. limit is the rows the window has, zero for no limit.
func (t *TUI) confirmAnswerRows(limit int, seenAll bool) []string {
	width := t.bodyWidth()
	if !t.charMode {
		return []string{t.confirmLine(t.muted(t.confirmKeys(seenAll)), width)}
	}
	chosen := t.confirmChoice()
	short := limit > 0 && limit < min(confirmListRows, len(t.confirmBody())+1+len(t.answers()))
	var out []string
	for i, a := range t.answers() {
		note := a[1]
		if i != answerNo && !seenAll {
			note = t.tr("read the whole command first: ↓")
		}
		row := t.pickRow(pickEntry{label: t.tr(a[0]), note: note}, i == chosen, 0, width-2)
		if short {
			if i == chosen {
				return []string{t.confirmLine(row, width)}
			}
			continue
		}
		out = append(out, t.confirmLine(row, width))
	}
	return out
}

// confirmBody is the window's scrollable part: the command, then the reason it is asked about.
//
// The command is WRAPPED rather than clipped: a long line is exactly the one worth reading to the
// end, and the user is approving this text and not a summary of it.
//
// Its control characters are drawn VISIBLY (ESC as ^[): obeyed, they could hide part of the
// command or redraw it as something else, and the user would approve text they never saw.
func (t *TUI) confirmBody() []string {
	width := t.bodyWidth()
	var out []string
	for _, l := range wrapVisible(EscapeControls(t.confirm.req.Command), width-4) {
		out = append(out, t.confirmLine("  "+l, width))
	}
	if t.confirm.req.Reason != "" {
		for _, l := range wrapVisible(EscapeControls(t.confirm.req.Reason), width-4) {
			out = append(out, t.confirmLine("  "+t.muted(l), width))
		}
	}
	return out
}

// confirmLines renders the window, capped to at most `limit` rows (zero meaning no limit).
//
// The line is drawn FIRST and in full when it fits, because it is the thing being decided. When
// it does not, the window shows a page of it with a row that says how much is above and below,
// and PgUp/PgDn move the page. Rows are never dropped silently: a command cut in the middle would
// ask the user to approve a tail they cannot read, which is worse than not asking at all.
func (t *TUI) confirmLines(limit int) []string {
	if !t.answeringConfirm() {
		return nil
	}
	c, width := t.confirm, t.bodyWidth()
	body := t.confirmBody()
	if c.width != width {
		// A new width wraps the text into different rows, so what was seen is counted again.
		c.width, c.offset, c.seen = width, 0, 0
	}
	page := len(body)
	foot := len(t.confirmAnswerRows(limit, true))
	if limit > 0 && len(body)+1+foot > limit {
		// The header and the row that counts what is hidden take two rows more than the answers.
		page = min(max(limit-2-foot, 0), len(body))
	}
	c.page = page
	c.offset = min(c.offset, len(body)-page)
	c.seen = max(c.seen, c.offset+page)

	out := []string{t.confirmLine(t.color(colAccent, colBase, t.tr("The agent wants to run:")), width)}
	out = append(out, body[c.offset:c.offset+page]...)
	if page < len(body) {
		out = append(out, t.confirmLine(t.color(colWarning, 0, t.trf(
			"… %d rows above, %d below · PgUp/PgDn scroll", c.offset, len(body)-c.offset-page)), width))
	}
	out = append(out, t.confirmAnswerRows(limit, c.seen >= len(body))...)
	if limit > 0 && len(out) > limit {
		// Too short even for a page: the header goes first, and the keys are always kept, so the
		// user can see how to get out of the window.
		out = out[len(out)-limit:]
	}
	return out
}

// confirmKeys is the window's last row. Until every row of the command has been on screen, it
// says that a yes is not taken yet and how to read the rest.
func (t *TUI) confirmKeys(seenAll bool) string {
	if !seenAll {
		return t.tr("PgDn = read the rest (y needs the whole command) · Enter or n = no")
	}
	if notACommand(t.confirm.req) {
		return t.tr("y = yes · Enter or n = no")
	}
	return t.tr("y = yes, run it · a = allow every command in this session · Enter or n = no")
}

// confirmSeen reports whether every row of the window has been shown. It is read under the lock
// the painter writes it under.
func (t *TUI) confirmSeen() bool {
	t.draw.Lock()
	defer t.draw.Unlock()
	return t.confirmShown()
}

// confirmShown is confirmSeen for a caller that already holds the lock: the painter.
func (t *TUI) confirmShown() bool {
	return t.confirm.seen >= len(t.confirmBody())
}

// scrollConfirm moves the window's page by delta rows; the next frame clamps it.
func (t *TUI) scrollConfirm(delta int) {
	t.draw.Lock()
	t.confirm.offset = max(t.confirm.offset+delta, 0)
	t.draw.Unlock()
	t.drawFrame()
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
	if req.Background && t.allowedNow(req) {
		return true, nil // "always" covers the whole session, its background agents included
	}
	if req.Background {
		// The window is the main agent's: a background agent's question would queue behind it, or
		// cover it, about a run the user is not looking at. It is refused, and the refusal says so.
		return false, errors.New("a background agent cannot ask for approval here; leave this step to the main agent")
	}
	// A command the person already said "always" to is still handed to the loop: the loop owns the
	// transcript, so the note that it ran without asking is written there and not from here.
	c := &confirmState{req: req, reply: make(chan bool, 1)}
	switch {
	case t.allowedNow(req):
		c.standing = verdictAllowedInSession
	case t.alwaysAllowed(req):
		c.standing = verdictAllowedEarlier
	default:
		// Nothing answers it: the window opens.
	}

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
	if c.standing != verdictRejected {
		t.recordConfirm(c.req, c.standing)
		c.reply <- true
		return
	}
	if t.linesApproved(c.req) {
		t.recordConfirm(c.req, verdictApprovedInSession)
		c.reply <- true
		return
	}
	c.typedAt = time.Now()
	t.confirm = c
	t.drawFrame()
}

// handleConfirmLine answers the open window with one key. It is the ONE place the keys are read
// as an answer, whether the window is answered where the turn is awaited (answerConfirm) or by the
// input loop while the turn runs beside it.
func (t *TUI) handleConfirmLine(line string) {
	// The arrows read the command until all of it has been on screen, and then choose the answer.
	if t.charMode && (line == keyUp || line == keyDown) && t.confirmSeen() {
		t.confirm.choice, _ = movePick(line, t.confirm.choice, len(t.answers()))
		t.drawFrame()
		return
	}
	switch line {
	case keyPgDn, keyDown:
		t.scrollConfirm(t.confirmStep(line))
	case keyPgUp, keyUp:
		t.scrollConfirm(-t.confirmStep(line))
	case keyEsc:
		t.decideConfirm(false)
	case keyEnter:
		t.answerWith(t.confirm.choice)
	default:
		if choice, ok := answerWord(line); ok {
			t.answerWith(choice)
			return
		}
		// Anything else is not an answer: it is redrawn away so the window stays on screen and
		// the keys hint stays visible.
		t.drawFrame()
	}
}

// answerWith gives one of the window's answers. A yes is only taken once the whole command has
// been on screen; before that it is redrawn away like any other key, and the window says why.
func (t *TUI) answerWith(choice int) {
	switch choice {
	case answerYes:
		t.decideIfSeen(t.decideConfirm)
	case answerAlways:
		t.decideIfSeen(func(bool) { t.decideAlways() })
	default:
		t.decideConfirm(false)
	}
}

// confirmStep is how far a scroll key moves the window: a page for the page keys, never less than
// a row, and one row for the arrows. A page is exactly what the last frame showed, so paging down
// never skips a row.
func (t *TUI) confirmStep(key string) int {
	if key == keyPgDn || key == keyPgUp {
		t.draw.Lock()
		defer t.draw.Unlock()
		return max(t.confirm.page, 1)
	}
	return 1
}

// decideIfSeen answers yes through decide when every row of the window has been shown, and only
// redraws otherwise.
func (t *TUI) decideIfSeen(decide func(bool)) {
	if !t.confirmSeen() {
		t.drawFrame()
		return
	}
	decide(true)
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

// decideAlways answers yes, and yes to every later command of the session. For a question that is
// not about a command, or when the gateway did not take it, it is a plain yes.
func (t *TUI) decideAlways() {
	v := verdictApproved
	if req := t.confirm.req; !notACommand(req) && t.setAllowAll(req.Session, true) {
		v = verdictAlways
	}
	t.closeConfirm(true, v)
}

// closeConfirm closes the window with its verdict: recorded, handed to the agent, and the keys go
// back to the input.
func (t *TUI) closeConfirm(approved bool, v verdict) {
	c := t.confirm
	t.confirm = nil
	if approved {
		t.rememberLines(c.req)
	}
	t.recordConfirm(c.req, v)
	c.reply <- approved
	t.drawFrame()
}

// verdict is how a command's question ended, which is what the transcript records.
type verdict int

const (
	verdictRejected          verdict = iota
	verdictApproved                  // yes, this once
	verdictAlways                    // yes, and every command of this session from now on
	verdictAllowedEarlier            // not asked: the person said "always" to this shape before
	verdictApprovedInSession         // not asked: the person said yes to this exact line in this session
	verdictAllowedInSession          // not asked: the person allowed every command in this session
)

// verdictText is the sentence the conversation keeps after a decision, so the transcript records
// what was approved, what was not, and what ran without asking.
func verdictText(lang i18n.Lang, req agent.ApprovalRequest, v verdict) string {
	var format string
	switch v {
	case verdictApproved:
		format = "[approved by the user] %s"
	case verdictAlways:
		format = "[approved by the user, every command allowed for the rest of this session] %s"
	case verdictAllowedEarlier:
		format = "[allowed earlier in this folder, ran without asking] %s"
	case verdictAllowedInSession:
		format = "[every command allowed in this session, ran without asking] %s"
	case verdictApprovedInSession:
		format = "[approved earlier in this session, ran without asking] %s"
	default:
		format = "[rejected by the user] %s"
	}
	return i18n.Tf(lang, format, strings.TrimSpace(req.Command))
}

// recordConfirm writes that sentence into the conversation: among the steps of the turn that asked,
// or as a message when no turn is keeping them.
//
// It is called from the ONE place a window closes, and from the loop that answers an allowed
// command, so no two paths record different things; it is a method on the TUI rather than a bare
// helper so the note lands in the transcript the user reads.
func (t *TUI) recordConfirm(req agent.ApprovalRequest, v verdict) {
	text := verdictText(t.Lang, req, v)
	t.draw.Lock()
	l := t.act.log
	if l != nil && t.busy {
		if s := l.running(); s != nil {
			s.started = t.timeNow() // it starts now: the time before was the person's
			if v == verdictRejected {
				t.settleStep(l, stepStopped)
			}
		}
		l.steps = append(l.steps, workStep{words: text, state: stepVerdict})
	}
	t.draw.Unlock()
	if l == nil || !t.busy {
		t.addMessage(AuthorAgent, text)
	}
}
