package tui

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/madkoding/motita/internal/agent"
	"github.com/madkoding/motita/internal/intent"
)

// turn is a run in flight as the input loop sees it: the channels it reports through, and what to
// do with each report.
//
// It exists so a run does not have to own the loop. A turn used to be awaited in place - the input
// loop called the runner and blocked until it returned - so no key was read while the agent worked:
// Escape could not stop it, the conversation could not be scrolled, and the only way out of a turn
// that would not end was Ctrl+C, which closes the whole program. Measured on a real terminal:
// Escape pressed two seconds into a task did nothing, and the task ran its three attempts to the
// end.
//
// Now, with the terminal in character mode, the turn's reports are applied BY THE INPUT LOOP,
// between keystrokes (see readByteOrCancel). Every change to the view still happens on one
// goroutine, so the conversation is never written by two at once - the property the synchronous
// version had for free, and the reason this is a set of channels the loop selects on rather than a
// goroutine that writes into the view.
type turn struct {
	progress   <-chan string
	done       <-chan runOutcome
	onProgress func(string)
	onDone     func(runOutcome)
	// leave ends this interface's wait for the turn, and nothing else. It is NOT what Escape
	// calls: behind a gateway the run lives on, as it must when a client goes away, and stopping
	// it is the separate act Escape performs (see stopper).
	leave context.CancelFunc
	// tick animates the spinner while nothing is reported: a model that thinks for a minute before
	// its first word still has to look alive.
	tick *time.Ticker
	// more says a message of this turn is in the gateway, which may run it next (see expectRun).
	more bool
	// stopped says the turn ended because the user stopped it.
	stopped bool
}

// spinInterval is how often the spinner moves while a turn runs.
var spinInterval = 200 * time.Millisecond

// smoothSpinInterval is the beat of the braille spinner. It has ten frames to the ASCII one's four,
// so it moves faster for the turn to take about the same time; the repaint only rewrites the rows
// that changed, so the quicker beat costs a few bytes.
var smoothSpinInterval = 80 * time.Millisecond

// spinEvery is how often this interface's spinner moves.
func (t *TUI) spinEvery() time.Duration {
	if t.SmoothMotion {
		return smoothSpinInterval
	}
	return spinInterval
}

// startTurn hands a turn to whoever drives it.
//
// In character mode the input loop drives it, and this returns at once. Without character mode
// there is no key to read until a whole line is typed, so nothing would be gained by returning:
// the turn is awaited here, the way it always was.
func (t *TUI) startTurn(runCtx context.Context, tr *turn) {
	// A snapshot of the run's agents is view state, not a line of the turn: it is taken here, once,
	// for every kind of turn, before the turn's own handler can write it into the conversation.
	handle := tr.onProgress
	tr.onProgress = func(p string) {
		if t.takeAgents(p) {
			t.advance()
			return
		}
		t.noteActivity(p)
		handle(p)
	}
	if !t.charMode {
		tr.onDone(t.awaitRun(runCtx, tr.progress, tr.done, tr.onProgress))
		return
	}
	tr.tick = time.NewTicker(t.spinEvery())
	t.current = tr
}

// endCurrent settles the turn that just reported its outcome, and starts the message the user
// queued while it ran.
func (t *TUI) endCurrent(ctx context.Context, out runOutcome) {
	tr := t.current
	// Lines still queued when the outcome arrived belong to this turn; see awaitRun.
	drainProgress(tr.progress, tr.onProgress)
	t.current = nil
	tr.tick.Stop()
	// A confirmation still open belongs to a turn that is over: nobody is waiting for the answer,
	// and a window left open would capture the keys of the next message.
	t.refuseOpen()
	tr.onDone(out)
	tr.stopped = errors.Is(out.err, context.Canceled)
	if tr.more {
		t.watchNext(ctx, tr.stopped)
	}
	t.requeueUnread()
	q := t.queued
	if q == "" {
		return
	}
	t.queued = ""
	// A turn the user STOPPED does not start the next one on its own: Escape means "stop", not
	// "skip to the next". The message goes back into the input, where one Enter sends it, unless
	// the user has started typing something else there.
	if tr.stopped {
		t.notSent(q)
		return
	}
	t.submit(ctx, q)
}

// notSent gives back a message whose turn the user stopped.
func (t *TUI) notSent(line string) {
	t.giveBack(line)
	t.addMessage(AuthorSystem, t.tr("Stopped. Your queued message was not sent; it is in the input box if it was empty."))
}

// stopper is what Escape calls to stop a turn this interface started. Behind a gateway, stopping
// the local wait is not enough: the gateway keeps a run going when its client goes away (that is
// what lets a phone follow it), so the gateway is asked to stop it too - the same two moves a
// followed run makes (see stopAndCancel).
func (t *TUI) stopper(cancel context.CancelFunc) context.CancelFunc {
	if rc, ok := t.Runner.(RunController); ok {
		return t.stopAndCancel(rc, cancel)
	}
	return cancel
}

// finishTurn applies the reports of the turn in flight until it ends. It is the way out of the
// interface: the input is gone or the user asked to leave, and the turn is either let finish (a
// closed input, such as a script that piped one task) or has already been told to stop.
//
// Nothing queued is started on the way out, and a confirmation is refused: nobody is left to
// answer it.
func (t *TUI) finishTurn(ctx context.Context) {
	t.queued = ""
	approvals := t.approvalChannel()
	for t.current != nil {
		select {
		case p := <-t.current.progress:
			t.current.onProgress(p)
		case c := <-approvals:
			t.recordConfirm(c.req, verdictRejected)
			c.reply <- false
		case out := <-t.current.done:
			t.endCurrent(ctx, out)
		}
	}
}

// leaveTurn stops waiting for the turn in flight, if any, on the way out of the interface.
//
// Leaving is not stopping. Behind a gateway the run keeps going when its client goes away - that
// is what lets it be followed from the phone, or found again with /attach - and only Escape asks
// the gateway to stop it. Without a gateway the run belonged to this process and ends with it.
func (t *TUI) leaveTurn(ctx context.Context) {
	if t.current == nil {
		return
	}
	t.current.leave()
	t.finishTurn(ctx)
}

// requeueUnread queues what the ended turn accepted mid-turn and never read, ahead of a message
// queued after it: a message the conversation showed as added must not vanish.
func (t *TUI) requeueUnread() {
	u, ok := t.Runner.(interface{ UnreadSteering() []string })
	if !ok {
		return
	}
	notes := u.UnreadSteering()
	if len(notes) == 0 {
		return
	}
	if t.queued != "" {
		notes = append(notes, t.queued)
	}
	t.queued = strings.Join(notes, "\n\n")
}

// queue keeps a message typed while a turn runs, to send when it ends.
//
// One message, not a list: a second one replaces the first, and the conversation says so. A
// queue the user cannot see is a queue that sends things they forgot they typed.
func (t *TUI) queue(line string) {
	// The turn in flight (a plan or a task) reads the message at once: the model call it waits on is
	// cut and asked again with the message, which is what a person who keeps typing wants. A turn
	// that cannot be steered still queues.
	//
	// Steering can be a request to a gateway, so it is made off the input loop (see offLoop): the
	// spinner keeps turning and Escape is read while it is delivered. The gateway client bounds it.
	if d, ok := t.Runner.(deliverer); ok {
		t.deliver(d, line)
		return
	}
	if st, ok := t.Runner.(steerer); ok {
		tr := t.current
		t.offLoop(func() func() {
			taken := st.Steer(line)
			return func() { t.steered(tr, line, taken) }
		})
		return
	}
	t.queueLine(line)
}

// steered shows where a message typed during turn tr went: into the turn, into the queue, or, when
// tr ended before it could take it and nothing is left to send the queue, on as a turn of its own.
func (t *TUI) steered(tr *turn, line string, taken bool) {
	switch {
	case taken:
		t.addMessage(AuthorUser, line)
		t.addMessage(AuthorSystem, t.tr("Added to the turn in progress; it reads it now. Esc stops it."))
	case t.current != nil:
		t.queueLine(line)
	case tr != nil && tr.stopped:
		t.notSent(line)
	default:
		t.submit(t.loopCtxOr(context.Background()), line)
	}
}

// queueLine keeps line to send when the turn in flight ends.
func (t *TUI) queueLine(line string) {
	note := t.tr("Queued: it will be sent when the current task finishes. Esc stops the current one.")
	if t.queued != "" {
		note = t.tr("Queued, replacing the message queued before. Esc stops the current task.")
	}
	t.queued = line
	t.addMessage(AuthorSystem, note+"\n"+glyphPrompt+" "+line)
}

// submit sends a message in the current mode. The two screens that are not conversations turn a
// typed message into a task rather than refusing it: someone who just listed the models and then
// types what they want done meant a task, and "press Enter to refresh" would be a dead end.
//
// Auto mode classifies the message with the rules alone: a model call here would hold the input
// loop while it waits. The gateway's auto mode, which is not on the input loop, also asks the
// model when the rules have nothing.
func (t *TUI) submit(ctx context.Context, line string) {
	t.autoTurn = t.screen == ScreenAuto
	line, ultra := agent.UltracodeRequest(line)
	if ultra {
		ctx = agent.WithUltracode(ctx)
	}
	if t.autoTurn {
		d := intent.Classify(line)
		if ultra {
			d = intent.ForUltracode(d)
		}
		if strings.TrimSpace(d.Prompt) == "" {
			// Nothing was sent, so the plan on the table stays there.
			t.runTask(ctx, d.Prompt)
			return
		}
		t.addMessage(AuthorSystem, d.Note()+" · "+t.tr("Tab, /plan or /task to choose it yourself"))
		if d.Kind == intent.KindPlan {
			t.runPlan(ctx, d.Prompt)
			return
		}
		plan := t.lastPlan
		t.lastPlan = ""
		if plan != "" && d.Reason == intent.ReasonGoAhead {
			// The plan the person just read is the task; the plan phase takes it as it is.
			t.runTaskAs(ctx, agent.FollowPlanTask(d.Prompt, plan), d.Prompt)
			return
		}
		t.runTask(ctx, d.Prompt)
		return
	}
	t.lastPlan = ""
	if t.screen == ScreenPlan {
		if ultra {
			t.addMessage(AuthorSystem, t.tr("ultracode works on tasks: in Plan mode this is answered as usual. /ultracode <text> runs it as a task."))
		}
		t.runPlan(ctx, line)
		return
	}
	if t.screen != ScreenTask {
		t.setScreen(ScreenTask)
	}
	t.runTask(ctx, line)
}

// busyCommands are the commands that cannot run while a turn is in flight: they replace the
// conversation the turn is writing into or hand the terminal to the setup. Everything else -
// help, search, scrolling, switching the mode for the next message - works while the agent works.
var busyCommands = map[string]bool{
	"/models": true, "/config": true, "/new": true, "/attach": true, "/resume": true, "/update": true,
}

// refuseWhileBusy answers a command that has to wait for the turn to end.
//
// Behind a gateway, /new, /attach and /resume are not refused: they move to ANOTHER session, and the run in
// flight stays in the one it belongs to (see detachRun). Without a gateway the run is this process's
// own and the conversation is the one it writes into, so they still wait.
func (t *TUI) refuseWhileBusy(name string) bool {
	if t.current == nil || !busyCommands[name] {
		return false
	}
	if (name == "/new" || name == "/attach" || name == "/resume") && t.gatewaySessions() {
		return false
	}
	t.addMessage(AuthorSystem, t.trf("%s has to wait: motita is still working. Press Esc to stop it first.",
		strings.TrimPrefix(name, "/")))
	return true
}

// loopCtxOr is the context the input loop runs under, for a turn started outside a key press (the
// answers to the agent's questions), or the fallback when no loop is running.
func (t *TUI) loopCtxOr(fallback context.Context) context.Context {
	if t.loopCtx != nil {
		return t.loopCtx
	}
	return fallback
}
