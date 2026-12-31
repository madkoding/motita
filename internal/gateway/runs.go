package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/madkoding/motita/internal/agent"
	"github.com/madkoding/motita/internal/friction"
	"github.com/madkoding/motita/internal/gitx"
	"github.com/madkoding/motita/internal/intent"
	"github.com/madkoding/motita/internal/schedule"
	"github.com/madkoding/motita/internal/session"
)

// runIntentMerge marks a run whose purpose is to integrate the session's work
// back into its project. When such a run finishes successfully and the project's
// HEAD has moved, the session is marked as merged.
const runIntentMerge = "merge"

// handleTask runs a task and streams the turn.
//
// The caller becomes the run's FIRST subscriber, and that is the difference from what this used to
// be: the handler is no longer the run's destination. A client that goes away stops READING; it
// does not stop the turn, and a later client can attach and be told everything that happened in
// the meantime.
func (s *Server) handleTask(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Task string `json:"task"`
	}
	if !s.decodeBody(w, r, &body) {
		return
	}
	if strings.TrimSpace(body.Task) == "" {
		writeError(w, http.StatusBadRequest, "the task is empty")
		return
	}
	c := convOf(r)
	if c.isMerged() {
		writeError(w, http.StatusConflict, msgSessionIntegrated)
		return
	}
	s.startRun(w, r, c, c.typed(body.Task), schedule.KindTask)
}

// handlePlan is the same shape for the read-only planner.
func (s *Server) handlePlan(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Prompt string `json:"prompt"`
	}
	if !s.decodeBody(w, r, &body) {
		return
	}
	if strings.TrimSpace(body.Prompt) == "" {
		writeError(w, http.StatusBadRequest, "the prompt is empty")
		return
	}
	c := convOf(r)
	if c.isMerged() {
		writeError(w, http.StatusConflict, msgSessionIntegrated)
		return
	}
	s.startRun(w, r, c, body.Prompt, schedule.KindPlan)
}

// handleRun is auto mode: it asks the summary model whether the message wants plan or task
// (intent.Refine, with intent.Classify's rules as the fallback), and runs it as the matching
// endpoint would. The first line of the stream says which mode was
// picked and why, so the person can send it again with /plan or /task when the guess is wrong.
func (s *Server) handleRun(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Task string `json:"task"`
	}
	if !s.decodeBody(w, r, &body) {
		return
	}
	request, ultra := agent.UltracodeRequest(body.Task)
	d := intent.Classify(request)
	if ultra {
		d = intent.ForUltracode(d)
	}
	if strings.TrimSpace(d.Prompt) == "" {
		writeError(w, http.StatusBadRequest, "the task is empty")
		return
	}
	c := convOf(r)
	if c.isMerged() {
		writeError(w, http.StatusConflict, msgSessionIntegrated)
		return
	}
	d = intent.Refine(r.Context(), d, s.completerOf(c.svc))
	d, _ = followPlan(c.svc.Transcript(), d)
	if ultra {
		c.askUltracode(d.Prompt)
	}
	c.stateMu.Lock()
	prev := c.lastAuto
	c.lastAuto = d
	c.stateMu.Unlock()
	if intent.Corrects(prev, d) {
		s.info("auto mode corrected", "from", prev.Kind, "to", d.Kind,
			"source", prev.Source, "reason", prev.Reason)
	}
	rn, started := s.startNotedRun(c, d.Prompt, d.Kind, "", d.Note(), s.approverFactory(c))
	if !started {
		c.forgetUltracode(d.Prompt)
		writeError(w, http.StatusConflict, c.refusalOfRun())
		return
	}
	s.attach(w, r, c, rn, 0)
}

// modelGate is the server's intent.Gate for auto mode's model call.
type modelGate = intent.Gate

// intentModel is a Service that can answer auto mode's question with a model. It is a
// separate interface so a service without a model (a test's fake) simply keeps the rules' answer.
type intentModel interface {
	CompleteIntent(ctx context.Context, system, user string) (string, error)
}

// completerOf is the service's model call for auto mode, or nil when it has none or the
// configuration keeps auto mode to its rules (agent.auto_mode_rules_only). It goes through the
// server's gate, and a failure is logged: the turn itself only says the model did not answer.
func (s *Server) completerOf(svc Service) intent.Completer {
	if svc.Config().Agent.AutoModeRulesOnly {
		return nil
	}
	m, ok := svc.(intentModel)
	if !ok {
		return nil
	}
	return s.intentGate.Wrap(func(ctx context.Context, system, user string) (string, error) {
		out, err := m.CompleteIntent(ctx, system, user)
		if err != nil {
			s.info("auto mode: the model did not answer; rules only for a while",
				"err", err.Error(), "rest", intent.ModelRest.String())
		}
		return out, err
	})
}

// startRun begins a turn and streams it to the caller.
//
// The slot is taken BEFORE the headers are written, so a refused second client gets a 409
// it can read instead of a stream that never starts. That ordering is the whole reason
// this is one function and not two, and it is preserved here by taking the slot inside
// startDetachedRun and answering 409 when it comes back refused - attach() writes the
// headers, and it runs only after the slot is ours.
func (s *Server) startRun(w http.ResponseWriter, r *http.Request, c *conversation, task, kind string) {
	s.startRunWithIntent(w, r, c, task, kind, "")
}

// msgRunBusy is the refusal of a run while another is going: clients recognise it by its words.
const msgRunBusy = "a run is already in progress in this session; a conversation is served one run at a time"

// msgSessionClosing is the refusal of a run in a session that is being closed.
const msgSessionClosing = "this session is being closed: nothing can start in it"

// refusalOfRun says why a run could not start here: the session was integrated or is closing, or,
// the usual case, another run holds it.
func (c *conversation) refusalOfRun() string {
	c.stateMu.Lock()
	closing := c.closing
	c.stateMu.Unlock()
	switch {
	case c.isMerged():
		return msgSessionIntegrated
	case closing:
		return msgSessionClosing
	case c.hasTerminal():
		return msgTerminalOpen
	default:
		return msgRunBusy
	}
}

// msgSessionIntegrated is the refusal of new work in a session already integrated into its project.
const msgSessionIntegrated = "this session has already been integrated into the project; " +
	"continue in a new session to keep working"

// startRunWithIntent is the same as startRun, but it records why the turn was started so the
// gateway can perform post-run bookkeeping (for example, marking a session as merged).
func (s *Server) startRunWithIntent(
	w http.ResponseWriter, r *http.Request, c *conversation, task, kind, intent string,
) {
	rn, started := s.startDetachedRun(c, task, kind, intent, s.approverFactory(c))
	if !started {
		c.forgetUltracode(task)
		writeError(w, http.StatusConflict, c.refusalOfRun())
		return
	}
	s.attach(w, r, c, rn, 0)
}

// startDetachedRun begins a turn in a conversation with NO client attached, and returns
// the run so a caller can wait for it.
//
// It exists because two paths need exactly this and a third needs it now: the scheduler,
// the resume after a gateway restart, and - since a scheduled run can have a client
// watching the same conversation - the slot must be taken through the SAME guard the HTTP
// path uses. The version in resumeInterruptedSessions set c.running directly "because
// there is no concurrent client", and that assumption stops being true the moment a task
// fires into a conversation somebody is looking at.
//
// It reports false when the slot is taken, and the CALLER decides how to say so: the HTTP
// path answers 409, the scheduler records "skipped" on the record.
func (s *Server) startDetachedRun(
	c *conversation, task, kind, intent string, approverFor func(*run) agent.Approver,
) (*run, bool) {
	return s.startNotedRun(c, task, kind, intent, "", approverFor)
}

// startNotedRun is startDetachedRun with a first progress line, written before the agent says
// anything: auto mode uses it to tell the person which mode it picked. It is written from the
// run's own goroutine (see executeTurn), so it cannot land after a line of the agent's.
func (s *Server) startNotedRun(
	c *conversation, task, kind, intent, note string, approverFor func(*run) agent.Approver,
) (*run, bool) {
	if !runnable(c) || !c.takeRunSlot() {
		return nil, false
	}
	return s.launchRun(c, task, kind, intent, note, approverFor), true
}

// runnable reports whether a conversation can run at all. An integrated session is read-only on
// every path, not only the ones a person types into: a schedule or a resumed run would otherwise
// keep writing on a branch whose work is already in the project.
func runnable(c *conversation) bool {
	return c != nil && c.svc != nil && !c.isMerged()
}

// launchRun starts a run on a slot the caller has ALREADY taken (takeRunSlot, takeSlotOrEnqueue or
// takeQueued), so the decision to run and the reservation are one step of the caller's.
func (s *Server) launchRun(
	c *conversation, task, kind, intent, note string, approverFor func(*run) agent.Approver,
) *run {

	// The run derives its context from the PROCESS, not from any request: that is what
	// lets a turn outlive the client that asked for it, and it is also what a gateway
	// shutdown uses to end everything cleanly.
	runCtx, cancel := context.WithCancel(s.baseCtx)
	rn := newRun(newRunID(), runCtx, cancel, intent)
	turns := c.svc.Transcript()
	rn.turn = turnFor(turns, task)
	resumed := rn.turn < len(turns)
	rn.onLine = func(text string) { c.recordStep(rn.turn, text) }
	rn.note = note
	rn.goal = isGoalTask(task)
	// The last run's agents are not this one's: the list starts over with the run.
	c.setAgents(nil)
	rn.onAgents = c.setAgents
	c.setCurrentRun(rn)
	c.svc.SetApprover(approverFor(rn))

	// The session is written NOW, with the run in flight and the task it is doing. A gateway
	// that dies without a chance to say so (a kill, a crash, the machine going down) would
	// otherwise leave a record that says "idle", and the work would never be resumed: the
	// only record of it was in memory.
	c.stateMu.Lock()
	c.lastTask, c.lastKind = task, kind
	c.lastUltra = c.ultraAsked[task]
	rn.ultra = c.lastUltra
	delete(c.ultraAsked, task)
	c.stateMu.Unlock()
	s.saveSession(c)

	// The mark the run's changes are measured against, and a clean folder for its screenshots
	// so a picture from an earlier run is never shown as this one's result.
	startRev := gitx.HeadRev(runCtx, c.workspace)
	// For merge runs we also record the project's HEAD before the agent acts. Integration is
	// successful when the project's HEAD moves: the agent used git to merge the session's
	// branch into the project's base branch. This is recorded AFTER the run finishes.
	var projectStartRev string
	if rn.intent == runIntentMerge && c.projectDir != "" {
		projectStartRev = projectRev(runCtx, c.projectDir)
	}
	clearPreviews(c.workspace)

	go func() {
		defer s.drainQueue(c)
		// The slot is normally given back by closeRun, BEFORE the run's last event goes out. This
		// is the net under it: a run that panics before getting there still frees the slot, or the
		// conversation would refuse everybody forever. endRun acts only while rn is the live run,
		// so it cannot free a slot the next run has already taken.
		defer c.endRun(rn)
		result, err := s.executeTurn(runCtx, c, rn, task, kind, resumed)

		// A merge run that succeeded may have moved the project's HEAD. We check this AFTER
		// the agent reported a result, because the LLM is the one that used the git skill to
		// integrate; the gateway only records the outcome.
		if err == nil {
			s.recordIntegration(runCtx, c, rn, projectStartRev)
		}

		// Whatever the agent left as artifacts is copied out now, success or not: a run that
		// failed late can still have produced the report the person wants to read.
		madeArtifacts := s.collectArtifacts(c)

		switch {
		case errors.Is(err, context.Canceled):
			s.reportFailed(c, rn, "cancelled", "the run was cancelled")
		case err != nil:
			s.noteFriction(c, rn.turn, friction.KindError, err.Error())
			s.reportFailed(c, rn, "error", err.Error())
		case result == "":
			// A run that returns nothing and no error is reported as the failure it is:
			// an empty answer rendered as success is the interface lying.
			s.noteFriction(c, rn.turn, friction.KindError, "the run finished without reporting a result")
			s.reportFailed(c, rn, "error", "the run finished without reporting a result")
		default:
			s.reportDone(c, rn, kind, startRev, s.localizeLLM(result), madeArtifacts)
		}
		if s.baseCtx.Err() == nil {
			go s.followOpenedPR(c)
		}
	}()
	return rn
}

// closeRun ends a run in the order its clients depend on: the session is written, the slot is
// given back, and only THEN does the run's last event go out and its done channel close.
//
// The order is the fix for a refusal every new session met. A client that reads `done` treats the
// conversation as idle and lets the person send the next message; the slot used to be given back
// only after the auto-title's model call and the final save, so that message was answered 409 "a
// run is already in progress". With the slot free before the event, whoever sees the end of a run
// can start the next one.
func (s *Server) closeRun(c *conversation, rn *run, end runEnd) {
	// The record says whether this run was INTERRUPTED or ENDED, and getting that wrong
	// is what lost sessions. The slot is still held here, so a plain save writes
	// running=true - which is right when the gateway is closing (the run did not end,
	// it was cut, and the next start must resume it) and wrong in every other case: this
	// save used to run before the deferred release, so every run that FINISHED was
	// persisted as still running and launched again on the next start (measured: one
	// finished session relaunched 25 times).
	if s.baseCtx.Err() == nil {
		s.saveEndedSession(c)
	} else {
		s.saveSession(c)
	}
	c.endRun(rn)
	rn.append(end.event, end.payload)
	rn.finish(end.outcome, end.result, end.errText, end.snap)
}

// runEnd is how a run ended: the last event its clients get, and what its done channel reports.
type runEnd struct {
	event   string
	payload any
	outcome string
	result  string
	errText string
	snap    session.Snapshot
}

// executeTurn runs the turn's task, or plan, in the conversation. The checkpoint is taken BEFORE
// the agent does anything: it is the state this input found, which is what going back has to
// return to.
func (s *Server) executeTurn(
	ctx context.Context, c *conversation, rn *run, task, kind string, resumed bool,
) (string, error) {
	if c.openCheckpoint(rn.turn, task, kind, resumed) {
		s.takeSnapshot(c, rn.turn)
	}
	// The note goes out after the checkpoint is open, so it is recorded as the turn's first step
	// and a client that reloads the conversation still sees which mode the turn ran in.
	if rn.note != "" {
		rn.progress()("%s", rn.note)
	}
	rn.onDenied = func(command string) {
		s.recordFriction(friction.Entry{Kind: friction.KindDenied, Why: friction.WhyNobody, Session: c.id,
			Project: c.projectID, Turn: rn.turn, Text: command})
	}
	progress := s.watchRetries(c, rn, rn.progress())
	if rn.quiet {
		// A scheduled run has nobody to answer a question: it proceeds on its stated assumption.
		ctx = agent.WithUnattended(ctx)
	}
	if rn.ultra {
		ctx = agent.WithUltracode(ctx)
	}
	if kind == schedule.KindPlan {
		return c.svc.RunPlan(ctx, task, progress)
	}
	return c.svc.RunTask(ctx, task, progress)
}

// recordIntegration marks the session merged when a merge run moved the project's HEAD from
// projectStartRev and left no commit of the session behind: HEAD also moves when somebody else
// commits meanwhile, or when one of several repositories was merged and another met a conflict. The
// session then goes on, and can be integrated again.
func (s *Server) recordIntegration(ctx context.Context, c *conversation, rn *run, projectStartRev string) {
	if rn.intent != runIntentMerge || c.projectDir == "" || projectStartRev == "" {
		return
	}
	projectHead := movedRev(projectStartRev, projectRev(ctx, c.projectDir))
	if projectHead != "" && s.nothingLeftToIntegrate(ctx, c) {
		c.setMerged(projectHead)
		if s.baseCtx.Err() == nil {
			s.saveSession(c)
		}
		s.syncSharedRepos(ctx, s.projectOf(c.projectID))
	}
}

// reportDone ends a run that answered: the answer with the conversation's figures, the agent's
// report, what the run changed and the artifacts it left.
func (s *Server) reportDone(c *conversation, rn *run, kind, startRev, result string, made []Artifact) {
	snap := c.svc.ConversationSummary()
	done := doneEvent{Result: result, Session: snap}
	if src, ok := c.svc.(interface{ TakeReport() *agent.Report }); ok && kind != schedule.KindPlan {
		done.Report = src.TakeReport()
	}
	if src, ok := c.svc.(interface{ TakeQuestions() []agent.AskItem }); ok && kind != schedule.KindPlan {
		done.Questions = src.TakeQuestions()
	}
	if src, ok := c.svc.(interface{ TakeTimings() *agent.TurnTimings }); ok && kind != schedule.KindPlan {
		done.Timings = src.TakeTimings()
	}
	if rep := buildChangeReport(s.baseCtx, c.workspace, startRev); len(rep.Files) > 0 || len(rep.Previews) > 0 {
		done.Changes = &rep
	}
	done.Artifacts = made
	out := turnOutcome{Result: result, Report: done.Report, Artifacts: made, Questions: done.Questions,
		Timings: done.Timings}
	if done.Changes != nil {
		out.Files = done.Changes.Files
	}
	c.recordOutcome(rn.turn, out)
	s.pushUnwatched(c, rn, "done", "")
	s.closeRun(c, rn, runEnd{event: EventDone, payload: done, outcome: "done", result: result, snap: snap})
	s.autoTitle(c)
}

// reportFailed ends a run that did not answer, and keeps the error with its turn so the
// conversation opened again still says why it stopped.
func (s *Server) reportFailed(c *conversation, rn *run, outcome, msg string) {
	msg = s.localizeLLM(msg)
	c.recordOutcome(rn.turn, turnOutcome{Error: msg})
	if outcome != "cancelled" {
		s.pushUnwatched(c, rn, "error", msg)
	}
	s.closeRun(c, rn, runEnd{event: EventError, payload: map[string]string{"error": msg}, outcome: outcome, errText: msg})
}

// approverFactory adapts approverFor to the factory startDetachedRun takes.
//
// The run does not exist until it is created, and the approver needs it to announce a
// question, so the approver cannot be built before then: a factory is the shape that
// says so.
func (s *Server) approverFactory(c *conversation) func(*run) agent.Approver {
	return func(rn *run) agent.Approver { return s.approverFor(c, rn) }
}

// unattendedApprover is who a run with NOBODY at the keyboard asks.
//
// It REFUSES, with an error, and the error is the answer rather than a failure to report:
// the agent already has a correct behaviour for "this needs approval and there is nobody
// to ask" - refuse the action, keep going, and tell the operator how to run such work
// deliberately (see agent.policy's approve). What this function must NOT do is reuse
// approverFor, which BLOCKS waiting for an answer that can never arrive: a scheduled run
// would hold its conversation's only run slot for the life of the process.
func (s *Server) unattendedApprover(scheduleID string) func(*run) agent.Approver {
	return func(rn *run) agent.Approver {
		// A scheduled run has its own report; a phone notification for each would be noise.
		rn.quiet = true
		return func(_ context.Context, req agent.ApprovalRequest) (bool, error) {
			err := fmt.Errorf("this run was started by the scheduled task %s and has nobody to ask: "+
				"set agent.policy.enforce=false to run such actions unattended, or run the task by hand",
				scheduleID)
			rn.deny(req, err)
			return false, err
		}
	}
}

// conversationOf finds a live conversation by id, or nil.
func (s *Server) conversationOf(id string) *conversation {
	c, _ := s.lookup(id)
	return c
}

// attach streams one run to one client, from the given sequence number onwards.
//
// It is the ONLY place that writes to a client during a run, which is what settles the
// two-writers problem: the run appends to its own log, and every attached handler writes to its own
// socket. One writer per connection - and the socket a client left behind stops being written to
// the moment its handler returns.
func (s *Server) attach(w http.ResponseWriter, r *http.Request, c *conversation, rn *run, from uint64) {
	rc := http.NewResponseController(w)
	if err := startStream(w, rc); err != nil {
		// The client is gone before anything was written. The RUN KEEPS GOING: there is nobody to
		// tell and nothing to undo - the events are in the log, waiting for whoever attaches next.
		return
	}

	// The subscription is taken FIRST, so nothing that is appended from here on can be missed. The
	// replay is then read, and the queue is drained of anything it already carried: an event
	// appended between the two is in BOTH, and sending it twice under two frames would make a
	// client render the same line twice.
	sub := rn.subscribe()
	defer rn.unsubscribe(sub)
	replay, info := rn.since(from)

	// The preamble first: what the run is, what the log can still give, and the question that is
	// pending RIGHT NOW. A client that reconnects while the run is blocked on an approval has to be
	// told about it, or it waits forever for a run that is waiting for it.
	var pending *approvalEvent
	if p := c.pendingFor(rn); p != nil {
		pending = &approvalEvent{ID: p.id, Command: p.command, Reason: p.reason, Rule: p.rule}
	}
	outcome, _, _, _ := rn.outcomeOf()
	if err := writeEvent(w, rc, 0, EventAttached, attachedEvent{
		RunID: rn.id, FirstSeq: info.FirstSeq, LastSeq: info.LastSeq,
		Dropped: info.Dropped, PendingApproval: pending, Outcome: outcome, Turn: rn.turn,
		Agents: c.agentsNow(),
	}); err != nil {
		return
	}
	for _, e := range replay {
		if answeredApproval(e, pending) {
			continue
		}
		if err := writeRaw(w, rc, e); err != nil {
			return
		}
	}

	// Everything else comes from the queue, and there is deliberately NO early return for a run
	// that has already finished. Two bugs came from having one, and both were the same mistake in
	// different clothes: an event appended between two of these steps lives ONLY in the queue, and
	// returning early threw away the event that ends the turn. The client then saw a preamble and
	// nothing else, concluded the connection had dropped, reattached, and was told there was no run
	// to attach to.
	//
	// A finished run needs no special case here: `done` is closed after the last append, so the
	// select below fires on it immediately, drains what is left and returns. The early return
	// bought one skipped loop iteration in exchange for a race.
	// A comment line is written on a timer so a middlebox between here and a phone does not
	// conclude the connection is dead and cut it.
	//
	// The interval is well under the shortest idle timeout in common use (a mobile carrier NAT
	// commonly drops a connection idle for 30 to 60 seconds), because the failure it prevents is
	// silent and looks like the RUN died: the client sees a closed stream, reattaches, and the
	// user loses the tail of a turn that was still running.
	//
	// It is a COMMENT and not an event: a comment carries no data, so a client that does not
	// understand it cannot mis-render it, and no sequence number is consumed - the numbering
	// belongs to the run's log, and a keepalive is not part of the log.
	// s.heartbeat is resolved at construction (see Options.Heartbeat), and zero means off. A nil
	// channel never fires in the select, which is what off is; time.NewTicker(0) would panic.
	var beat <-chan time.Time
	if s.heartbeat > 0 {
		t := time.NewTicker(s.heartbeat)
		defer t.Stop()
		beat = t.C
	}

	for {
		select {
		case <-r.Context().Done():
			// This client is gone. Only this reader is affected; the run keeps its log.
			return
		case <-beat:
			// Written from THIS goroutine, the only one that writes to this connection - see the
			// note at the top of this function. A heartbeat goroutine of its own would be a second
			// writer on the same ResponseWriter, which is the one hazard a keepalive introduces.
			if _, err := io.WriteString(w, ": keepalive\n\n"); err != nil {
				return
			}
			if err := rc.Flush(); err != nil {
				return
			}
		case <-rn.done:
			// The run ended, so nothing more will be appended and the queue holds the rest. The
			// drain is what makes a run that finished WHILE this client was joining still reach it.
			_ = rn.drainFrom(w, rc, sub, info.LastSeq)
			return
		case e := <-sub.ch:
			if err := rn.writeIfNew(w, rc, e, info.LastSeq); err != nil {
				return
			}
		case <-sub.lost:
			// This reader could not keep up and was cut off rather than fed events with holes. It
			// is TOLD, so it can reconnect from its last sequence number and be given the rest.
			_ = writeEvent(w, rc, 0, EventError, map[string]string{
				"error": "this reader fell behind the run and was detached; reconnect with the last sequence number you saw",
			})
			return
		}
	}
}

// answeredApproval says a replayed event is a question the run no longer waits on: an approval
// that is not the one pending right now. The log keeps every question the turn asked, but a client
// that reattaches (a reload) draws the last approval it reads as open, so an answered one came back
// on screen as if it had never been answered, and answering it again was refused.
func answeredApproval(e loggedEvent, pending *approvalEvent) bool {
	if e.Event != EventApproval {
		return false
	}
	if pending == nil {
		return true
	}
	var a approvalEvent
	if err := json.Unmarshal(e.Data, &a); err != nil {
		return true
	}
	return a.ID != pending.ID
}

// writeIfNew writes one queued event, unless the replay already carried it.
//
// The event can be in BOTH: it was appended after this subscriber attached (so it is in the queue)
// and before the log was read (so it is in the replay). Writing it twice would make the client
// render the same line twice, and the sequence number is what tells the two cases apart.
//
// It is a method of its own rather than an inline branch because the window it covers is a few
// nanoseconds wide: driven from attach it is unreachable on demand, and an untested branch in the
// middle of the write path is one that rots.
func (r *run) writeIfNew(w http.ResponseWriter, rc *http.ResponseController, e loggedEvent, replayLast uint64) error {
	// Sequence 0 is an ephemeral event (see flash): never in the replay, always new.
	if e.Seq != 0 && e.Seq <= replayLast {
		return nil
	}
	return writeRaw(w, rc, e)
}

// drainFrom writes whatever is queued for a subscriber beyond the given sequence number.
//
// It exists because a run ending and its last event being read are two different moments: a select
// that saw `done` first would leave the final event in the channel, and the client would be told
// the turn ended without ever being shown how. Anything at or below `after` is already in the replay
// the caller just wrote, and sending it again would make the client render the same line twice.
//
// The reads are non-blocking, so a subscriber with an empty queue costs nothing.
func (r *run) drainFrom(w http.ResponseWriter, rc *http.ResponseController, sub *subscriber, after uint64) error {
	for {
		select {
		case e := <-sub.ch:
			if e.Seq == 0 || e.Seq <= after {
				// Already sent in the replay - or an ephemeral snapshot of a run that has
				// ended, which describes nothing any more.
				continue
			}
			if err := writeRaw(w, rc, e); err != nil {
				return err
			}
		default:
			return nil
		}
	}
}

// progress returns the callback the agent reports through.
//
// The line is forwarded VERBATIM - the plan view parses prefixes out of it, so reformatting it here
// would break the view - and it goes into the run's LOG rather than to a socket, which is what
// makes it available to a client that was not there when it was emitted.
func (r *run) progress() func(string, ...any) {
	return func(format string, args ...any) {
		text := fmt.Sprintf(format, args...)
		// A live snapshot of the model's reasoning is flashed, not logged: see EventThinking.
		if live, ok := strings.CutPrefix(text, agent.LivePrefix); ok {
			r.flash(EventThinking, progressEvent{Text: live})
			return
		}
		if next, ok := strings.CutPrefix(text, agent.NextPrefix); ok {
			r.flash(EventNext, progressEvent{Text: next})
			return
		}
		// So is the answer being written: the page shows it growing where the answer will be.
		if answer, ok := strings.CutPrefix(text, agent.AnswerPrefix); ok {
			r.flashAnswer(answer)
			return
		}
		// So is the list of the run's agents. It is not a step: written into the checkpoint it
		// would come back as a line of JSON in the transcript, once per change of every agent.
		if agents, ok := agent.ParseAgentsLine(text); ok {
			if r.onAgents != nil {
				r.onAgents(agents)
			}
			r.flash(EventAgents, agentsEvent{Agents: agents})
			return
		}
		// A command or a thought of a background agent is a step like any other: it is kept with
		// the turn (onLine files it as the step it is) and sent as the line it arrived as.
		if r.onLine != nil {
			r.onLine(text)
		}
		r.append(EventProgress, progressEvent{Text: text})
	}
}

// approverFor returns the approver for one run.
//
// It records the question on the CONVERSATION before announcing it, so a client that attaches while
// the run is blocked is told about it in its preamble - and it blocks until the answer arrives on
// POST /v1/sessions/{id}/runs/approval. A question asked while another is open waits for its turn
// first. Every path that cannot get an answer returns false: a run that was cancelled, and a
// question that cannot be formed. Silence is not consent for an action the policy deliberately
// refused to decide on its own.
func (s *Server) approverFor(c *conversation, rn *run) agent.Approver {
	return func(ctx context.Context, req agent.ApprovalRequest) (bool, error) {
		if s.alreadyAnswered(c, rn, req) {
			return true, nil
		}
		if req.Background {
			// One question is open at a time, and it belongs to the agent the user is watching.
			return false, errors.New("a background agent cannot ask for approval: allow all commands for this " +
				"session to let it run this, or leave this step to the main agent")
		}
		id, err := newApprovalID()
		if err != nil {
			// Without an id the question cannot be asked safely: a predictable one would let one
			// client answer a question another client was asked. "I cannot form the question
			// safely" already means no in this design.
			return false, err
		}
		p := &pendingApproval{id: id, ch: make(chan bool, 1), command: req.Command, reason: req.Reason, rule: req.Rule,
			items: req.Items()}
		waits := c.setPendingApproval(p)
		// Cleared on the way out whatever happened, so a late answer cannot land on the next one.
		defer c.clearPendingApproval(p)
		if waits {
			select {
			case <-p.turn:
			case <-ctx.Done():
				return false, ctx.Err()
			}
			// The answer to the question before may have been "allow all", which answers this one too.
			if s.alreadyAnswered(c, rn, req) {
				return true, nil
			}
		}

		rn.append(EventApproval, approvalEvent{ID: id, Command: req.Command, Reason: req.Reason, Rule: req.Rule})
		s.pushUnwatched(c, rn, "approval", req.Command)

		return s.awaitAnswer(ctx, rn, p, req, s.approvalTimeout(c))
	}
}

// alreadyAnswered says a yes the person gave before answers the question too, and announces it in the
// run, so what ran on that answer is still visible.
func (s *Server) alreadyAnswered(c *conversation, rn *run, req agent.ApprovalRequest) bool {
	// "Allow all commands for this session". Said once, it answers every later command question. The
	// questions of spending another step budget, of accepting a PASS from a gate the run rewrote
	// and of an MCP server to the person are not commands and are still asked.
	notCommand := req.Rule == agent.BudgetRule || req.Rule == agent.GateRule || req.Rule == agent.MCPElicitRule
	if !notCommand && c.autoApproving() {
		who := ""
		if req.Background {
			who = "background agent " + req.Agent + ": "
		}
		rn.append(EventProgress,
			progressEvent{Text: "approved (all commands allowed in this session): " + who + req.Command})
		return true
	}
	// "Always allow this here", said in an earlier session of the project: answered the same
	// way, and announced the same way.
	if !notCommand && s.allAlwaysAllowed(c, req.Items()) {
		rn.append(EventProgress, progressEvent{Text: "approved (always allowed in this project): " + req.Command})
		return true
	}
	// The same line, said yes to earlier in this session, under a rule whose yes answers it
	// again: a build or test run where nothing confines it, a shell line.
	if !notCommand && c.linesApproved(req.Items()) {
		rn.append(EventProgress, progressEvent{Text: "approved (already approved in this session): " + req.Command})
		return true
	}
	return false
}

// awaitAnswer blocks until the open question is answered, the run is cancelled, or wait has passed
// (0 waits for as long as it takes): an unanswered question is refused, so the run goes on without
// that command.
func (s *Server) awaitAnswer(
	ctx context.Context, rn *run, p *pendingApproval, req agent.ApprovalRequest, wait time.Duration,
) (bool, error) {
	// A nil channel never fires, which is what "no timeout" is.
	var expired <-chan time.Time
	if wait > 0 {
		timer := time.NewTimer(wait)
		defer timer.Stop()
		expired = timer.C
	}
	select {
	case ok := <-p.ch:
		return ok, nil
	case <-expired:
		err := fmt.Errorf("nobody answered within %s: the command was refused", wait)
		rn.deny(req, err)
		return false, err
	case <-ctx.Done():
		if rn.ctx.Err() == nil {
			// Not the run but what asked is gone (an MCP server that stopped): the run goes on, and
			// whoever is looking at the question must know it is over.
			rn.append(EventApprovalDenied, approvalDeniedEvent{Command: req.Command, Reason: req.Reason, Rule: req.Rule,
				Error: "the question was withdrawn: what asked it has stopped"})
		}
		return false, ctx.Err()
	}
}

// deny records a refused question in the run's friction record and its log.
func (r *run) deny(req agent.ApprovalRequest, err error) {
	if r.onDenied != nil {
		r.onDenied(req.Command)
	}
	r.append(EventApprovalDenied, approvalDeniedEvent{
		Command: req.Command, Reason: req.Reason, Rule: req.Rule, Error: err.Error(),
	})
}

// approvalTimeout is how long a question of c waits for its answer, 0 for as long as it takes. The
// settings page changes it in the file, so the file is asked first: a run already in flight
// follows the change at its next question.
func (s *Server) approvalTimeout(c *conversation) time.Duration {
	if s.opts.ConfigPath != "" {
		if wait, ok := s.approvalWait.read(s.opts.ConfigPath); ok {
			return wait
		}
	}
	return c.svc.Config().Agent.ApprovalTimeout
}

// fileTimeout is agent.approval_timeout as the configuration file last said it, kept with the
// file's size and modification time: a question asked while the file is unchanged does not parse
// it again, and a change made in the settings is read at the next question as before.
type fileTimeout struct {
	mu    sync.Mutex
	stamp string
	wait  time.Duration
}

// read is the timeout path holds, and false when the file cannot be read.
func (f *fileTimeout) read(path string) (time.Duration, bool) {
	st, err := os.Stat(path)
	if err != nil {
		return 0, false
	}
	stamp := fmt.Sprint(st.Size(), st.ModTime().UnixNano())
	f.mu.Lock()
	defer f.mu.Unlock()
	if stamp == f.stamp {
		return f.wait, true
	}
	cfg, err := loadConfig(path)
	if err != nil {
		return 0, false
	}
	f.stamp, f.wait = stamp, cfg.Agent.ApprovalTimeout
	return f.wait, true
}

// handleApproval answers the question of the run in progress IN THIS conversation.
func (s *Server) handleApproval(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID      string `json:"id"`
		Approve bool   `json:"approve"`
		// Scope "session" is what the interfaces call "always": it approves this command AND every
		// later one in this session. "project" approves it and every later command of the same shape
		// in this project, for good; the interfaces no longer offer it.
		Scope string `json:"scope"`
	}
	if !s.decodeBody(w, r, &body) {
		return
	}

	c := convOf(r)
	p := c.pendingApprovalNow()
	switch {
	case p == nil:
		writeError(w, http.StatusConflict, "nothing is waiting for an approval right now")
	case body.ID != p.id:
		// An answer to a question nobody asked. Accepting it would let a stale client approve the
		// NEXT command, which is the one thing this channel exists to prevent. It matters MORE now
		// that a client can reconnect: a client that comes back and answers a question from an
		// EARLIER run must not approve the current one, and the id is what makes that impossible.
		writeError(w, http.StatusConflict, "that approval id does not match the command being asked about")
	default:
		if kept := s.deliverApproval(c, p, body.Approve, body.Scope); kept != "" {
			w.Header().Set(headerAlwaysAllow, kept)
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// deliverApproval hands the user's answer to the run's open question, and returns what became of an
// "always allow" in it ("" when the answer was not one).
func (s *Server) deliverApproval(c *conversation, p *pendingApproval, approve bool, scope string) (kept string) {
	// Set BEFORE the answer is delivered, so the run's very next question already sees it.
	if approve && scope == "session" {
		c.setAutoApprove(true)
		// Written now: the answer is the user's decision, and a gateway that is stopped a
		// moment later must still know it.
		s.saveSession(c)
	}
	if approve && scope == "project" {
		kept = s.rememberApprovals(c, p.items)
	}
	if approve {
		c.rememberLines(p.items)
	}
	if !approve {
		turn := 0
		if rn, ok := c.currentRun(); ok {
			turn = rn.turn
		}
		s.recordFriction(friction.Entry{Kind: friction.KindDenied, Why: friction.WhyPerson, Session: c.id,
			Project: c.projectID, Turn: turn, Text: p.command})
	}
	// Buffered with room for one, so this never blocks even if the run has already moved on or
	// already been cancelled. A blocking send here would hang the answering client on a
	// question that no longer exists.
	select {
	case p.ch <- approve:
	default:
	}
	return kept
}

// handleAutoApprove turns "allow all commands for this session" on or off, and answers the
// session's status. Taking it back is the reason this exists: the approval panel is where it
// is turned on, and this is where the interface turns it off.
func (s *Server) handleAutoApprove(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Enabled bool `json:"enabled"`
	}
	if !s.decodeBody(w, r, &body) {
		return
	}
	c := convOf(r)
	c.setAutoApprove(body.Enabled)
	s.saveSession(c)
	writeJSON(w, http.StatusOK, c.status())
}

// handleAttach lets a client join a run already in flight, from where it left off.
//
// This is the reconnect half of the design, and it exists because the run is not a connection: the
// gateway holds the events, so a client that went away asks for what follows the last one it saw.
// It keeps nothing and reconstructs nothing - which is what it means for a client to be a remote
// control.
//
// A client that reconnects to a run it was following names it with ?run=<id> (the run_id of the
// attached event). Without it, the client would be attached to whatever run is current - another
// client's turn, started after its own ended - and shown that turn's result as its own. With it,
// the run is found even after it ended (see conversation.lastRun), and a run that is no longer
// there is refused with 409 (another run is in flight) or 410 (nothing is) instead.
func (s *Server) handleAttach(w http.ResponseWriter, r *http.Request) {
	c := convOf(r)
	id := strings.TrimSpace(r.URL.Query().Get("run"))
	if id == "" {
		rn, ok := c.currentRun()
		if !ok {
			writeError(w, http.StatusNotFound, "there is no run in progress in this session to attach to")
			return
		}
		s.attach(w, r, c, rn, fromParam(r))
		return
	}
	rn, status := c.runByID(id)
	switch status {
	case http.StatusConflict:
		writeError(w, status, fmt.Sprintf("the run %q is over and another run is in progress in this session", id))
	case http.StatusGone:
		writeError(w, status, fmt.Sprintf("the run %q is no longer available in this session", id))
	default:
		s.attach(w, r, c, rn, fromParam(r))
	}
}

// handleRunStatus answers what is running, without opening a stream.
//
// A client uses it to decide whether to attach at all, and to show the user that a turn is in
// flight - which it can know from the gateway instead of remembering it. Same rule as everything
// else here: the gateway is the source of truth.
func (s *Server) handleRunStatus(w http.ResponseWriter, r *http.Request) {
	rn, ok := convOf(r).currentRun()
	if !ok {
		writeError(w, http.StatusNotFound, "there is no run in progress in this session")
		return
	}
	outcome, _, _, _ := rn.outcomeOf()
	_, info := rn.since(0)
	writeJSON(w, http.StatusOK, map[string]any{
		"run_id": rn.id, "outcome": outcome, "first_seq": info.FirstSeq,
		"last_seq": info.LastSeq, "dropped": info.Dropped, "subscribers": rn.subscriberCount(),
		"task": convOf(r).taskInFlight(),
	})
}

// handleAgents reports the agents of the run in flight, or of the last one when the session is
// idle: a front end that opens a session after its agents finished can still show what they did,
// what they cost and where their work is. A session that never ran any reports [].
func (s *Server) handleAgents(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, agentsEvent{Agents: convOf(r).agentsNow()})
}

// handleCancelRun stops the run in flight in this conversation.
//
// Cancelling is addressed to the CONVERSATION rather than to a run id: there is one run per
// conversation by construction, so a run id would be a second name for the same thing - and a
// client that reconnected and remembered a stale id would cancel the wrong run, or nothing.
func (s *Server) handleCancelRun(w http.ResponseWriter, r *http.Request) {
	if !convOf(r).cancelRun() {
		writeError(w, http.StatusConflict, "there is no run in progress in this session to stop")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// fromParam reads the sequence number a client asks to resume from.
//
// A missing or unreadable value means "from the beginning", which is the safe reading: a client
// that cannot say where it got to is given everything the log still holds, and the preamble tells
// it whether that is all of it. An error would leave it with nothing at all.
func fromParam(r *http.Request) uint64 {
	v, err := strconv.ParseUint(strings.TrimSpace(r.URL.Query().Get("from")), 10, 64)
	if err != nil {
		return 0
	}
	return v
}

// newRunID returns an unguessable id for one run.
func newRunID() string {
	b := make([]byte, 12)
	if _, err := io.ReadFull(randReader, b); err != nil {
		// A run without an id cannot be distinguished from another one, but refusing to start the
		// turn over it would be worse: the id is for the client to keep track, and the TOKEN is
		// what protects this gateway.
		return fmt.Sprintf("run-%d", time.Now().UnixNano())
	}
	return fmt.Sprintf("%x", b)
}

// newApprovalID returns an unguessable id for one question.
//
// A failing source of randomness is an ERROR and not a fallback id: a predictable id would let one
// client answer a question another client was asked, and there is already a correct behaviour for
// "I cannot form the question safely" - refuse.
func newApprovalID() (string, error) {
	b := make([]byte, 16)
	if _, err := io.ReadFull(randReader, b); err != nil {
		return "", fmt.Errorf("could not form an approval id: %w", err)
	}
	return fmt.Sprintf("%x", b), nil
}
