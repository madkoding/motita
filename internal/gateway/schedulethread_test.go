package gateway

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/madkoding/motita/internal/schedule"
)

// scheduleOn saves a due task of the given session in the store and returns it as stored.
func scheduleOn(t *testing.T, st *schedule.Store, sessionID string) schedule.Schedule {
	t.Helper()
	rec := schedule.Schedule{
		ID: "sched1", Title: "nightly audit", Task: "audit the logs", Kind: schedule.KindTask,
		SessionID: sessionID, Every: schedule.Duration(time.Hour), Enabled: true,
		Created: time.Now().Add(-2 * time.Hour),
	}
	if err := st.Save(rec); err != nil {
		t.Fatal(err)
	}
	return rec
}

// reload reads a task back from the store.
func reload(t *testing.T, st *schedule.Store, id string) schedule.Schedule {
	t.Helper()
	rec, err := st.Load(id)
	if err != nil || rec == nil {
		t.Fatalf("Load: (%v, %v)", rec, err)
	}
	return *rec
}

// TestAScheduledTaskOfAProjectRunsInAThreadOfItsOwn: the firings of a task used to pile into the
// conversation the person works in (M6). A task of a project's session opens a thread of its own on
// its first firing, keeps its id on the record, and reuses it; an integrated thread is replaced.
func TestAScheduledTaskOfAProjectRunsInAThreadOfItsOwn(t *testing.T) {
	g := newRouteRig(t)
	st := withScheduleStore(t, g.srv)
	main := convNamed(t, g.srv, g.main.ID)
	rec := scheduleOn(t, st, g.main.ID)

	th := g.srv.firingConversation(rec)
	if th == nil || th == main {
		t.Fatalf("the firing runs in %v, want a thread of its own", th)
	}
	if th.parent() != main.id || th.status().Title != ScheduledThreadPrefix+"nightly audit" {
		t.Errorf("thread parent %q, title %q", th.parent(), th.status().Title)
	}
	rec = reload(t, st, rec.ID)
	if rec.RunSessionID != th.id {
		t.Fatalf("RunSessionID = %q, want %q", rec.RunSessionID, th.id)
	}
	if view := viewOfSchedule(rec, time.Now()); view.RunSessionID != th.id {
		t.Errorf("the view does not say where the task runs: %+v", view)
	}
	if again := g.srv.firingConversation(rec); again != th {
		t.Error("the next firing must reuse the task's thread")
	}

	th.setMerged("abc")
	next := g.srv.firingConversation(rec)
	if next == nil || next == th || next == main {
		t.Fatalf("after the thread was integrated the firing runs in %v, want a new thread", next)
	}
}

// TestAScheduledFiringStartsInItsThreadNotInTheSession: the run itself is in the thread, so the
// person's session stays free.
func TestAScheduledFiringStartsInItsThreadNotInTheSession(t *testing.T) {
	g := newRouteRig(t)
	st := withScheduleStore(t, g.srv)
	main := convNamed(t, g.srv, g.main.ID)
	rec := scheduleOn(t, st, g.main.ID)

	fired := make(chan struct{})
	go func() {
		defer close(fired)
		_, _ = g.srv.schedulerFirer()(context.Background(), rec)
	}()
	t.Cleanup(func() {
		// Registered after the rig's cleanup, so it runs first: the run is stopped here.
		for _, c := range g.srv.snapshot() {
			c.cancelRun()
		}
		<-fired
	})
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && reload(t, st, rec.ID).RunSessionID == "" {
		time.Sleep(5 * time.Millisecond)
	}
	th := convNamed(t, g.srv, reload(t, st, rec.ID).RunSessionID)
	for time.Now().Before(deadline) && !th.isRunning() {
		time.Sleep(5 * time.Millisecond)
	}
	if !th.isRunning() || main.isRunning() {
		t.Errorf("thread running %v, session running %v: want the run in the thread only",
			th.isRunning(), main.isRunning())
	}
}

// TestRunNowUsesTheTasksOwnThread: a task started by hand runs where the clock would run it, so its
// reports stay together, and the answer says where that is.
func TestRunNowUsesTheTasksOwnThread(t *testing.T) {
	g := newRouteRig(t)
	st := withScheduleStore(t, g.srv)
	rec := scheduleOn(t, st, g.main.ID)
	t.Cleanup(func() {
		for _, c := range g.srv.snapshot() {
			c.cancelRun()
		}
	})
	w := postJSON(t, g.srv, "/v1/schedules/"+rec.ID+"/run", testToken, "")
	th := reload(t, st, rec.ID).RunSessionID
	if w.Code != http.StatusAccepted || th == "" || !strings.Contains(w.Body.String(), `"run_session_id":"`+th+`"`) {
		t.Fatalf("%d %s, the task's thread is %q", w.Code, w.Body, th)
	}
	if convNamed(t, g.srv, g.main.ID).isRunning() {
		t.Error("the run is in the person's session")
	}
	// The copy of the record a firing holds may be older than the thread.
	if c := g.srv.firingConversation(rec); c.id != th {
		t.Errorf("the next firing runs in %s, want %s", c.id, th)
	}
}

// TestAScheduledTaskWithoutAThreadFiresIntoItsSession: a session of no project has no threads, a
// gateway that cannot make sessions has only its own, and a gone session is reported.
func TestAScheduledTaskWithoutAThreadFiresIntoItsSession(t *testing.T) {
	g := newRouteRig(t)
	st := withScheduleStore(t, g.srv)
	main := convNamed(t, g.srv, g.main.ID)

	if c := g.srv.firingConversation(scheduleOn(t, st, DefaultSession)); c == nil || c.id != DefaultSession {
		t.Errorf("a session of no project: the firing runs in %v", c)
	}
	if c := g.srv.firingConversation(scheduleOn(t, st, "gone")); c != nil {
		t.Errorf("a gone session: the firing runs in %v, want none", c)
	}
	g.srv.opts.NewService = nil
	if c := g.srv.firingConversation(scheduleOn(t, st, g.main.ID)); c != main {
		t.Errorf("no sessions can be made: the firing runs in %v, want the session", c)
	}
}

// TestAThreadThatCannotBeKeptIsStillUsed: a store that fails to keep the thread's id is logged,
// and the firing still runs in the thread it opened.
func TestAThreadThatCannotBeKeptIsStillUsed(t *testing.T) {
	g := newRouteRig(t)
	dir := filepath.Join(t.TempDir(), "schedules")
	st, err := schedule.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	g.srv.schedules = st
	rec := scheduleOn(t, st, g.main.ID)
	blockStore(t, dir)
	if th := g.srv.firingConversation(rec); th == nil || th.id == g.main.ID {
		t.Errorf("the firing runs in %v, want the thread it opened", th)
	}
}

// TestMovingATaskForgetsItsThread: the thread a task ran in belongs to the session it was moved
// away from, so the next firing opens one where it now is; a PATCH naming the same session keeps it.
func TestMovingATaskForgetsItsThread(t *testing.T) {
	srv := newTestServer(t, &fakeService{}, func(o *Options) {
		o.NewService = func() (Service, error) { return &fakeService{}, nil }
	})
	withSchedules(t, srv, time.Minute)
	id := createSchedule(t, srv, `{"title":"t","task":"x","every":"30m"}`)
	if _, err := srv.schedules.Update(id, func(rec *schedule.Schedule) { rec.RunSessionID = "thread1" }); err != nil {
		t.Fatal(err)
	}
	patch := func(sessionID string) string {
		w := send(t, srv, http.MethodPatch, "/v1/schedules/"+id, testToken, `{"session_id":"`+sessionID+`"}`)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d: body = %s", w.Code, w.Body.String())
		}
		rec, err := srv.schedules.Load(id)
		if err != nil || rec == nil {
			t.Fatalf("Load: (%v, %v)", rec, err)
		}
		return rec.RunSessionID
	}
	if got := patch(DefaultSession); got != "thread1" {
		t.Errorf("the same session: RunSessionID = %q, want it kept", got)
	}
	if got := patch(createSessionIn(t, srv, "").ID); got != "" {
		t.Errorf("another session: RunSessionID = %q, want it forgotten", got)
	}
}
