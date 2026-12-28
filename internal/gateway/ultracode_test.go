package gateway

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/madkoding/motita/internal/agent"
)

// ultraRec records which tasks ran, and with ultracode or not.
type ultraRec struct {
	mu   sync.Mutex
	runs map[string]bool
}

func (u *ultraRec) task(ctx context.Context, task string, _ func(string, ...any)) (string, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.runs[task] = agent.UltracodeAsked(ctx)
	return "done", nil
}

// want waits for a task to run and fails unless it ran with ultracode as told.
func (u *ultraRec) want(t *testing.T, task string, ultra bool) {
	t.Helper()
	ran := func() bool { u.mu.Lock(); defer u.mu.Unlock(); _, ok := u.runs[task]; return ok }
	waitUntil(t, "the task "+task, ran)
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.runs[task] != ultra {
		t.Errorf("%q ran with ultracode = %v, want %v", task, u.runs[task], ultra)
	}
}

// Ultracode is turned on for one session, by the endpoint or with the model, shows in its
// configuration and is written with it.
func TestUltracodeOfASession(t *testing.T) {
	dir := t.TempDir()
	srv := newTestServer(t, &fakeService{}, func(o *Options) { o.SessionDir = dir })
	path := sessionPath(srv, DefaultSession, "/ultracode")
	if w := post(t, srv, path, `{"enabled":true}`, testToken); w.Code != http.StatusNoContent {
		t.Fatalf("on: %d %s", w.Code, w.Body.String())
	}
	if w := get(t, srv, sessionPath(srv, DefaultSession, "/config"), testToken); !strings.Contains(w.Body.String(), `"ultracode":true`) {
		t.Errorf("config: %s", w.Body.String())
	}
	if rec := readRecordOnDisk(t, dir, DefaultSession); rec.Ultracode == nil || !*rec.Ultracode {
		t.Errorf("the record says %v", rec.Ultracode)
	}
	if w := post(t, srv, path, `not json`, testToken); w.Code != http.StatusBadRequest {
		t.Errorf("a broken body: %d", w.Code)
	}
	w := sendNetwork(t, srv, http.MethodPatch, sessionPath(srv, DefaultSession, "/config"), `{"ultracode":false}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"ultracode":false`) {
		t.Errorf("off with the model: %d %s", w.Code, w.Body.String())
	}
}

// Asked for in a request a person typed, ultracode is that run's alone, whichever way the request
// came in.
func TestUltracodeOfOneRequest(t *testing.T) {
	rec := &ultraRec{runs: map[string]bool{}}
	srv := newTestServer(t, &fakeService{task: rec.task})
	c, _ := srv.lookup(DefaultSession)
	send := func(endpoint, task string) {
		t.Helper()
		if w := post(t, srv, sessionPath(srv, DefaultSession, endpoint), `{"task":"`+task+`"}`, testToken); w.Code/100 != 2 {
			t.Fatalf("%s %q: %d %s", endpoint, task, w.Code, w.Body.String())
		}
		waitIdle(t, c)
	}
	send("/task", "/ultracode fix one")
	rec.want(t, "fix one", true)
	send("/task", "fix one")
	rec.want(t, "fix one", false)
	send("/run", "why does two fail? ultracode")
	rec.want(t, "why does two fail? ultracode", true)
	send("/queue", "/ultracode fix three")
	rec.want(t, "fix three", true)
	send("/steer", "/ultracode fix four")
	rec.want(t, "fix four", true)

	// What did not start is not remembered.
	c.takeRunSlot()
	for _, endpoint := range []string{"/task", "/run"} {
		if w := post(t, srv, sessionPath(srv, DefaultSession, endpoint), `{"task":"/ultracode fix five"}`, testToken); w.Code != http.StatusConflict {
			t.Fatalf("%s while busy: %d", endpoint, w.Code)
		}
	}
	c.releaseRunSlot()
	post(t, srv, sessionPath(srv, DefaultSession, "/interrupt"), `{"task":"/ultracode fix five"}`, testToken)
	if c.ultracodeAsked("fix five") {
		t.Error("a refused request is remembered")
	}
}

// Go ahead with a plan: the plan is the task, and the word beside the go-ahead still counts.
func TestUltracodeWithAGoAhead(t *testing.T) {
	rec := &ultraRec{runs: map[string]bool{}}
	svc := &fakeService{task: rec.task, transcript: []agent.DialogueTurn{{User: "how?", Agent: "1. do it", Kind: "plan"}}}
	srv := newTestServer(t, svc)
	c, _ := srv.lookup(DefaultSession)
	post(t, srv, sessionPath(srv, DefaultSession, "/run"), `{"task":"/ultracode go ahead"}`, testToken)
	waitIdle(t, c)
	rec.want(t, agent.FollowPlanTask("go ahead", "1. do it"), true)
}

// The queue and a run cut off by a restart keep what was asked for, on both paths a session is
// restored by, and so does the session's own setting.
func TestUltracodeSurvivesARestart(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sessions")
	rec := &ultraRec{runs: map[string]bool{}}
	opts := func() Options {
		return Options{Token: testToken, WorkspaceDir: t.TempDir(), SessionDir: dir,
			ProjectDir: filepath.Join(t.TempDir(), "projects"), Service: &fakeService{task: rec.task},
			NewService: func() (Service, error) { return &fakeService{task: rec.task}, nil }}
	}
	first, _ := startServer(t, opts())
	ids := []string{DefaultSession, seedConversationOn(t, first, "s-other")}
	for _, id := range ids {
		c, _ := first.lookup(id)
		c.svc.SetUltracode(true)
		c.takeRunSlot()
		post(t, first, sessionPath(first, id, "/queue"), `{"task":"plain `+id+`"}`, testToken)
		post(t, first, sessionPath(first, id, "/queue"), `{"task":"/ultracode ultra `+id+`"}`, testToken)
	}
	_ = first.Close(context.Background())
	second, _ := startServer(t, opts())
	for _, id := range ids {
		rec.want(t, "plain "+id, false)
		rec.want(t, "ultra "+id, true)
		c, _ := second.lookup(id)
		waitIdle(t, c)
		if !c.svc.Config().Agent.Ultracode {
			t.Errorf("%s: the setting was lost", id)
		}
	}
	c := newConversation("s-cut", &fakeService{})
	c.restoreUltracode(sessionRecord{Running: true, LastTask: "cut off", LastUltra: true})
	if !c.ultracodeAsked("cut off") {
		t.Error("the run that was cut off lost it")
	}
}

// The settings say whether new sessions start with it. The open ones keep what they had.
func TestUltracodeInNewSessions(t *testing.T) {
	withConfinement(t, false)
	path := networkConfig(t, "sandbox:\n  kind: none\n")
	svc := &fakeService{}
	srv := newTestServer(t, svc, func(o *Options) { o.ConfigPath = path })
	if v := decodeSecurity(t, get(t, srv, "/v1/security", testToken)); v.Ultracode {
		t.Fatalf("GET = %+v, want off", v)
	}
	v := decodeSecurity(t, sendNetwork(t, srv, http.MethodPut, "/v1/security", `{"ultracode":true}`))
	if !v.Ultracode || !mustLoad(t, path).Agent.Ultracode || svc.Config().Agent.Ultracode {
		t.Fatalf("PUT on = %+v; the open session has it %v", v, svc.Config().Agent.Ultracode)
	}
	fresh := &fakeService{}
	srv.startingDiskAccess(fresh)
	if !fresh.Config().Agent.Ultracode {
		t.Error("a new session starts without it")
	}
}

// The client sets it on the gateway, reads it back, and hands on a turn that asked for it.
func TestTheClientCarriesUltracode(t *testing.T) {
	rec := &ultraRec{runs: map[string]bool{}}
	svc := &reasoningService{}
	svc.task = rec.task
	c, _, _ := clientFor(t, svc)
	if c.Config().Agent.Ultracode {
		t.Fatal("on before anything was set")
	}
	c.SetUltracode(true)
	if !c.Config().Agent.Ultracode {
		t.Error("the cached configuration was not dropped")
	}
	if _, err := c.RunTask(agent.WithUltracode(context.Background()), "fix it", func(string, ...any) {}); err != nil {
		t.Fatal(err)
	}
	rec.want(t, "fix it", true)
}
