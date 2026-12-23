package gateway

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/madkoding/motita/internal/schedule"
)

// The endpoints that answer about the tasks which fire on their own.
//
// They are PROCESS-wide rather than scoped to a conversation, and the reason is that a
// schedule is not a property of one: it exists whether or not a client is connected, and
// the conversation it fires into is a FIELD of its record. That is the same split
// /v1/projects already uses, and keeping the rule is worth more than shortening the URL.

// scheduleView is what a front end is told about one task.
//
// It is a DTO of its own rather than the record itself, for the reason configView exists:
// what goes on the wire is a decision, and a struct that is serialised by accident is a
// struct whose next field leaks. Here nothing is secret, so the two happen to have the
// same fields - but the decision stays explicit so that adding a field to the record does
// not publish it.
type scheduleView struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Task      string `json:"task"`
	Kind      string `json:"kind"`
	SessionID string `json:"session_id"`
	// RunSessionID is where the firings run, when that is a conversation of the task's own (see
	// firingConversation); empty while they run in SessionID.
	RunSessionID string `json:"run_session_id,omitempty"`
	Every        string `json:"every"`
	Enabled      bool   `json:"enabled"`
	Created      string `json:"created"`
	LastRun      string `json:"last_run,omitempty"`
	LastOutcome  string `json:"last_outcome,omitempty"`
	RunCount     int    `json:"run_count"`
	// NextRun is computed HERE so a front end can say "next at 14:00" without a second
	// implementation of the cadence arithmetic, which is how two answers to the same
	// question start disagreeing.
	NextRun string `json:"next_run"`
}

// viewOfSchedule reduces one record to what may leave the process.
func viewOfSchedule(s schedule.Schedule, now time.Time) scheduleView {
	v := scheduleView{
		ID:           s.ID,
		Title:        s.Title,
		Task:         s.Task,
		Kind:         s.Kind,
		SessionID:    s.SessionID,
		RunSessionID: s.RunSessionID,
		Every:        time.Duration(s.Every).String(),
		Enabled:      s.Enabled,
		Created:      s.Created.Format(time.RFC3339),
		LastOutcome:  s.LastOutcome,
		RunCount:     s.RunCount,
		NextRun:      s.Next(now).Format(time.RFC3339),
	}
	if !s.LastRun.IsZero() {
		v.LastRun = s.LastRun.Format(time.RFC3339)
	}
	return v
}

// scheduleList is the shared body of every endpoint that answers with the whole set:
// list, create, update and delete all return it, so a client never has to reconcile a
// response with a second round trip.
func (s *Server) scheduleList() []scheduleView {
	out := []scheduleView{}
	if s.schedules == nil {
		return out
	}
	all, err := s.schedules.LoadAll()
	if err != nil {
		return out
	}
	now := time.Now()
	for _, sc := range all {
		out = append(out, viewOfSchedule(sc, now))
	}
	return out
}

// handleListSchedules answers every task this gateway knows about.
func (s *Server) handleListSchedules(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"schedules": s.scheduleList()})
}

// scheduleRequest is what a client may send to create or change a task.
//
// Every field is optional on PATCH and required on POST, and that asymmetry is
// deliberate: a PATCH that had to carry the whole record would make "pause this" a
// request that can silently rewrite the task.
type scheduleRequest struct {
	Title     string `json:"title"`
	Task      string `json:"task"`
	Kind      string `json:"kind"`
	SessionID string `json:"session_id"`
	// Every is a DURATION STRING ("30m"). It is not a time.Duration, because that type
	// marshals to an integer of nanoseconds: a request that reads `"every":1800000000000`
	// is a request nobody can write by hand or review in a log.
	Every   string `json:"every"`
	Enabled *bool  `json:"enabled"`
}

// minEvery is the floor in force, defaulted when nothing was configured.
func (s *Server) minEvery() time.Duration {
	if s.opts.ScheduleMinEvery > 0 {
		return s.opts.ScheduleMinEvery
	}
	return time.Minute
}

// parseEvery reads the cadence and enforces the floor.
//
// The floor is enforced HERE and not only in the configuration, because a request body
// is a second way in: a cadence that the configuration refuses must not be reachable by
// typing it into a form.
func (s *Server) parseEvery(text string) (schedule.Duration, error) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return 0, errors.New("the request needs 'every': a task with no cadence would never fire")
	}
	d, err := time.ParseDuration(trimmed)
	if err != nil {
		return 0, fmt.Errorf("could not read 'every' as a duration (use \"30m\", \"1h\", \"1d\" is NOT valid): %w", err)
	}
	if d < s.minEvery() {
		return 0, fmt.Errorf("'every' is %s, which is below the minimum of %s: "+
			"a tighter cadence starts a task faster than an agent turn can finish", d, s.minEvery())
	}
	return schedule.Duration(d), nil
}

// handleCreateSchedule mints a task that fires on its own.
func (s *Server) handleCreateSchedule(w http.ResponseWriter, r *http.Request) {
	if s.schedules == nil {
		writeError(w, http.StatusNotImplemented, "this gateway was started without a schedule directory")
		return
	}
	var body scheduleRequest
	if !s.decodeBody(w, r, &body) {
		return
	}
	title := strings.TrimSpace(body.Title)
	if title == "" {
		writeError(w, http.StatusBadRequest, "the request needs 'title': it is the only field a person reads")
		return
	}
	task := strings.TrimSpace(body.Task)
	if task == "" {
		writeError(w, http.StatusBadRequest, "the request needs 'task': it is the text the agent will run")
		return
	}
	kind := strings.TrimSpace(body.Kind)
	switch kind {
	case "":
		kind = schedule.KindTask
	case schedule.KindTask, schedule.KindPlan:
	default:
		writeError(w, http.StatusBadRequest,
			fmt.Sprintf("unknown 'kind': %q (use %q or %q)", kind, schedule.KindTask, schedule.KindPlan))
		return
	}
	every, err := s.parseEvery(body.Every)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	// A task fires INTO a conversation that already exists. Creating one here would make
	// a scheduled run appear in a conversation the user never opened, and the sessions
	// the gateway holds are the only place a run can be watched.
	sessionID := strings.TrimSpace(body.SessionID)
	if sessionID == "" {
		sessionID = schedule.DefaultSessionID
	}
	if _, ok := s.lookup(sessionID); !ok {
		writeError(w, http.StatusNotFound, fmt.Sprintf("there is no session %q to fire into", sessionID))
		return
	}

	id, err := newSessionID()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	rec := schedule.Schedule{
		ID:        id,
		Title:     title,
		Task:      task,
		Kind:      kind,
		SessionID: sessionID,
		Every:     every,
		Enabled:   true,
		Created:   time.Now(),
	}
	if err := s.schedules.Save(rec); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"schedule": viewOfSchedule(rec, time.Now())})
}

// scheduleEdit is the part of a PATCH that was found valid: what it does to the record.
type scheduleEdit []func(*schedule.Schedule)

// handleUpdateSchedule changes one task. It is PATCH semantics: only what the body
// carries is applied, so "pause this" cannot rewrite the task by accident.
//
// The body is checked first and applied inside the store's Update, onto the record as it is by then:
// the watcher writes a firing on it meanwhile, and saving an older copy would undo that (the task
// would fire again at once), or bring back a task deleted in between.
func (s *Server) handleUpdateSchedule(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.scheduleOf(w, r)
	if !ok {
		return
	}
	var body scheduleRequest
	if !s.decodeBody(w, r, &body) {
		return
	}
	work, ok := scheduleWorkEdit(w, body)
	if !ok {
		return
	}
	timing, ok := s.scheduleTimingEdit(w, body)
	if !ok {
		return
	}
	found, err := s.schedules.Update(rec.ID, func(now *schedule.Schedule) {
		for _, apply := range append(work, timing...) {
			apply(now)
		}
		*rec = *now
	})
	switch {
	case err != nil:
		writeError(w, http.StatusInternalServerError, err.Error())
	case !found:
		writeError(w, http.StatusNotFound, noSchedule(rec.ID))
	default:
		writeJSON(w, http.StatusOK, map[string]any{"schedule": viewOfSchedule(*rec, time.Now())})
	}
}

// noSchedule is the answer about a task that is not there.
func noSchedule(id string) string { return fmt.Sprintf("there is no scheduled task %q", id) }

// scheduleWorkEdit is the change to what a scheduled task does: its title, task and kind. It answers
// the request itself, and returns false, when one is not valid.
func scheduleWorkEdit(w http.ResponseWriter, body scheduleRequest) (edit scheduleEdit, ok bool) {
	if body.Title != "" {
		title := strings.TrimSpace(body.Title)
		if title == "" {
			writeError(w, http.StatusBadRequest, "the title cannot be blank")
			return nil, false
		}
		edit = append(edit, func(rec *schedule.Schedule) { rec.Title = title })
	}
	if body.Task != "" {
		task := strings.TrimSpace(body.Task)
		if task == "" {
			writeError(w, http.StatusBadRequest, "the task cannot be blank")
			return nil, false
		}
		edit = append(edit, func(rec *schedule.Schedule) { rec.Task = task })
	}
	if body.Kind != "" {
		switch body.Kind {
		case schedule.KindTask, schedule.KindPlan:
			edit = append(edit, func(rec *schedule.Schedule) { rec.Kind = body.Kind })
		default:
			writeError(w, http.StatusBadRequest,
				fmt.Sprintf("unknown 'kind': %q (use %q or %q)", body.Kind, schedule.KindTask, schedule.KindPlan))
			return nil, false
		}
	}
	return edit, true
}

// scheduleTimingEdit is the change to when and where a scheduled task fires: its cadence, its session
// and whether it is enabled. It answers the request itself, and returns false, when one is not valid.
func (s *Server) scheduleTimingEdit(w http.ResponseWriter, body scheduleRequest) (edit scheduleEdit, ok bool) {
	if body.Every != "" {
		every, err := s.parseEvery(body.Every)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return nil, false
		}
		edit = append(edit, func(rec *schedule.Schedule) { rec.Every = every })
	}
	if body.SessionID != "" {
		if _, ok := s.lookup(body.SessionID); !ok {
			writeError(w, http.StatusNotFound, fmt.Sprintf("there is no session %q to fire into", body.SessionID))
			return nil, false
		}
		edit = append(edit, func(rec *schedule.Schedule) {
			if body.SessionID != rec.SessionID {
				// The thread the firings ran in belongs to the old session's project.
				rec.RunSessionID = ""
			}
			rec.SessionID = body.SessionID
		})
	}
	if body.Enabled != nil {
		edit = append(edit, func(rec *schedule.Schedule) { rec.Enabled = *body.Enabled })
	}
	return edit, true
}

// scheduleOf resolves the {id} in the path, answering for a missing one HERE so no
// handler forgets to.
//
// A gateway with no store answers 501 rather than 404: the capability is ABSENT, not the
// record, and a client that reads 404 would go looking for a task that could never exist.
func (s *Server) scheduleOf(w http.ResponseWriter, r *http.Request) (*schedule.Schedule, bool) {
	if s.schedules == nil {
		writeError(w, http.StatusNotImplemented, "this gateway was started without a schedule directory")
		return nil, false
	}
	id := r.PathValue("id")
	rec, err := s.schedules.Load(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return nil, false
	}
	if rec == nil {
		writeError(w, http.StatusNotFound, noSchedule(id))
		return nil, false
	}
	return rec, true
}

// handleDeleteSchedule removes one task.
func (s *Server) handleDeleteSchedule(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.scheduleOf(w, r); !ok {
		return
	}
	if err := s.schedules.Delete(r.PathValue("id")); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleRunScheduleNow starts the task immediately.
//
// 202 and not 200: a run is STARTED, not finished, and the same is true of a scheduled
// firing. Once it ends, the run is counted (RunCount) and its outcome kept (LastOutcome): a
// task a person ran by hand has run, and a record that said otherwise would show nothing
// next to a result the person just read. LastRun is deliberately left alone: it is the
// origin of the cadence, and "run it now" is a person overriding the clock once, not a
// decision to move the schedule.
//
// A task whose session no longer exists is 404, not 409: nothing is busy, the place it
// fires into is gone, and the fix is to edit the task.
//
// An optional body may carry {"wait": true}, which blocks until the run ends and answers
// with its outcome. It exists for a script that wants the result; the browser does not use
// it, because blocking an HTTP request on an agent turn is what the SSE stream is for.
func (s *Server) handleRunScheduleNow(w http.ResponseWriter, r *http.Request) {
	rec, ok := s.scheduleOf(w, r)
	if !ok {
		return
	}
	var body struct {
		Wait bool `json:"wait"`
	}
	if r.ContentLength > 0 {
		if !s.decodeBody(w, r, &body) {
			return
		}
	}
	if isAutopilotID(rec.ID) {
		if code, why := s.launchAutopilot(rec.ID); code != 0 {
			writeError(w, code, why)
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]any{"schedule": viewOfSchedule(*rec, time.Now())})
		return
	}
	// Where a firing of the clock would run, so a task has one conversation however it is started.
	c := s.firingConversation(*rec)
	if c == nil {
		writeError(w, http.StatusNotFound, fmt.Sprintf(
			"there is no session %q to run this task in: edit the task or create the session again", rec.SessionID))
		return
	}

	rn, started := s.startDetachedRun(c, rec.Task, rec.Kind, "", s.unattendedApprover(rec.ID))
	if !started {
		writeError(w, http.StatusConflict, fmt.Sprintf("%s (session %q, which is where this task fires)",
			c.refusalOfRun(), c.id))
		return
	}
	if c.id != rec.SessionID {
		rec.RunSessionID = c.id // for the answer: a first run opened the thread just now
	}
	if !body.Wait {
		s.scheduleWG.Go(func() { s.recordManualRun(rec.ID, rn) })
		writeJSON(w, http.StatusAccepted, map[string]any{"schedule": viewOfSchedule(*rec, time.Now()), "run_id": rn.id})
		return
	}
	s.recordManualRun(rec.ID, rn)
	outcome, result, errText, _ := rn.outcomeOf()
	writeJSON(w, http.StatusOK, map[string]any{"outcome": outcome, "result": result, "error": errText})
}

// recordManualRun waits for a run started by hand and writes it onto the task's record the way
// the watcher writes a firing - through Update, onto the record as it is now, so a task deleted
// while it ran stays deleted - except for LastRun, which would move the cadence (see
// handleRunScheduleNow).
func (s *Server) recordManualRun(id string, rn *run) {
	<-rn.done
	outcome, err := describeRun(rn)
	if err != nil {
		outcome = err.Error()
	}
	found, err := s.schedules.Update(id, func(rec *schedule.Schedule) {
		rec.RunCount++
		rec.LastOutcome = outcome
	})
	if msg := recordProblem(found, err); msg != "" && s.opts.Log != nil {
		s.opts.Log.Warn(msg, "id", id)
	}
}

// recordProblem says why a run could not be written onto its task's record, or "" when it was:
// the store failed, or the task was deleted while it ran (then nothing is written).
func recordProblem(found bool, err error) string {
	switch {
	case err != nil:
		return "could not record the run of a scheduled task: " + err.Error()
	case !found:
		return "a scheduled task was deleted while it ran; its run is not recorded"
	default:
		return ""
	}
}

// describeRun says how a finished run ended, in the sentence a schedule's record carries.
func describeRun(rn *run) (string, error) {
	outcome, result, errText, _ := rn.outcomeOf()
	switch outcome {
	case "done":
		return fmt.Sprintf("the run finished: %s", firstLine(result)), nil
	case "cancelled":
		return "the run was cancelled", nil
	default:
		return "", fmt.Errorf("the run failed: %s", errText)
	}
}

// startScheduler runs the watcher that fires what is due, in the background, for the
// life of the gateway.
//
// It mirrors startUpdateChecker: one goroutine, cancelled with the process, and a no-op
// when the feature has no store. The firer BLOCKS until the run ends, which is what makes
// LastOutcome a fact instead of a hope; a firing that is still in flight is not joined by
// the next pass (see schedule.Watcher's overlap guard).
func (s *Server) startScheduler() {
	if s.schedules == nil {
		return
	}
	// The tick is handed on as configured, including a zero or negative one: schedule.Watcher
	// replaces a non-positive resolution with its own default, and normalising it here too would be
	// a second copy of one clamp that can drift from the first.
	w := schedule.NewWatcher(s.schedules, s.schedulerFirer(), s.opts.Log)
	w.SetTick(s.opts.ScheduleTick)
	go w.Run(s.baseCtx)
}

// schedulerFirer is what a scheduled firing MEANS on a gateway: one agent turn in the task's
// conversation (see firingConversation), joined to its end so the record can carry the outcome.
//
// It is a method rather than a closure inside startScheduler so a test can drive one pass with
// schedule.Watcher.FireDue and no ticker at all - the arithmetic of WHAT is due belongs to the
// schedule package, and only the meaning of firing lives here.
func (s *Server) schedulerFirer() schedule.Firer {
	return func(ctx context.Context, sc schedule.Schedule) (string, error) {
		if isAutopilotID(sc.ID) {
			return s.runAutopilot(ctx, sc.ID)
		}
		c := s.firingConversation(sc)
		if c == nil {
			// Recorded rather than repaired: creating a conversation for a task whose
			// session was deleted would put a run in a place the user never opened. The
			// front end shows the outcome, and the fix is to edit the task.
			return "", fmt.Errorf("there is no session %q to fire into: edit the task or create the session again", sc.SessionID)
		}
		rn, ok := s.startDetachedRun(c, sc.Task, sc.Kind, "", s.unattendedApprover(sc.ID))
		if !ok {
			return "", fmt.Errorf("%s (session %q)", c.refusalOfRun(), c.id)
		}
		<-rn.done
		return describeRun(rn)
	}
}

// firingConversation is the conversation a firing of sc runs in, nil when the task's session is
// gone.
//
// Every firing used to land in the task's session: an hourly task piled its turns into the
// conversation the person works in, found it busy whenever they were typing, and filled its
// context with reports nobody asked it to keep. A task of a project's session now runs in a thread
// of its own, opened on its first firing like any thread (a session of the project, in a worktree
// of its own where there is a repository) and found again by the id kept on the record, so its
// firings stay together under the task's title, one after another, out of the person's way. A
// thread that was integrated is done with, so the next firing opens another. A session that is
// no project's has no threads, and a gateway that cannot make sessions has only the one: their
// firings still run in the task's session.
//
// One firing at a time asks, with the record as it is then: the clock and a person's "run now" would
// otherwise open a thread each.
func (s *Server) firingConversation(sc schedule.Schedule) *conversation {
	s.firingMu.Lock()
	defer s.firingMu.Unlock()
	if now, err := s.schedules.Load(sc.ID); err == nil && now != nil {
		sc = *now
	}
	if c := s.conversationOf(sc.RunSessionID); c != nil && !c.isMerged() {
		return c
	}
	home := s.conversationOf(sc.SessionID)
	if home == nil {
		return nil
	}
	if th := s.scheduleThread(home, sc); th != nil {
		return th
	}
	return home
}

// scheduleThread opens the thread a task's firings run in, as a thread of home's project, and
// keeps its id on the task's record. It answers nil when home is no project's or no session can be
// made.
func (s *Server) scheduleThread(home *conversation, sc schedule.Schedule) *conversation {
	home.stateMu.Lock()
	pid := home.projectID
	home.stateMu.Unlock()
	project := s.projectOf(pid)
	if project == nil {
		return nil
	}
	th, err := s.createSession()
	if err != nil {
		return nil
	}
	th.setTitle(ScheduledThreadPrefix + sc.Title)
	s.placeAndSave(th, pid, project, nil, s.joinThread(th, pid, home.id, true))
	// A task deleted meanwhile has nothing to keep it on; a store that failed costs the next firing
	// a new thread, which is logged.
	if _, err := s.schedules.Update(sc.ID, func(rec *schedule.Schedule) { rec.RunSessionID = th.id }); err != nil {
		s.warn("could not keep the thread a scheduled task runs in", "id", sc.ID, "error", err.Error())
	}
	return th
}

// ScheduledThreadPrefix opens the title of the thread a scheduled task runs in, so it reads as
// the task's and not as one the person opened.
const ScheduledThreadPrefix = "Scheduled: "

// firstLine keeps one line of a run's result for the record. A whole transcript in a
// JSON field is a field nobody reads.
func firstLine(text string) string {
	if i := strings.IndexByte(text, '\n'); i >= 0 {
		text = text[:i]
	}
	const max = 200
	if len(text) > max {
		text = text[:max] + "…"
	}
	return strings.TrimSpace(text)
}
