package gateway

// "Allow all commands for this session", and the live view of the model's reasoning.
//
// Requested from real use: being asked about every command, one after another, while working
// through a task the user had already decided to trust in this session.

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/madkoding/motita/internal/agent"
)

// TestAllowingAllCommandsAnswersTheRestOfTheSession: one "allow all" and the next command is
// not asked about - it runs, and the run says so.
func TestAllowingAllCommandsAnswersTheRestOfTheSession(t *testing.T) {
	var answers []bool
	svc := &fakeService{}
	svc.task = func(ctx context.Context, _ string, _ func(string, ...any)) (string, error) {
		for _, cmd := range []string{"npm install", "npm test"} {
			ok, err := svc.approver(ctx, agent.ApprovalRequest{Command: cmd, Reason: "r", Rule: "unclassified"})
			if err != nil {
				return "", err
			}
			answers = append(answers, ok)
		}
		return "both ran", nil
	}
	srv := newTestServer(t, svc)

	req, _ := http.NewRequest(
		http.MethodPost,
		srv.BaseURL()+sessionPath(srv, DefaultSession, "/task"),
		strings.NewReader(`{"task":"x"}`),
	)
	req.Header.Set("Authorization", "Bearer "+testToken)
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	br := bufio.NewReader(resp.Body)
	ask := waitForApproval(t, br)
	w := post(t, srv, sessionPath(srv, DefaultSession, "/runs/approval"),
		fmt.Sprintf(`{"id":%q,"approve":true,"scope":"session"}`, ask.ID), testToken)
	if w.Code != http.StatusNoContent {
		t.Fatalf("answer = %d %s", w.Code, w.Body.String())
	}
	checkRanOnTheStandingAnswer(t, readEvents(t, br))
	if len(answers) != 2 || !answers[0] || !answers[1] {
		t.Errorf("answers = %v", answers)
	}
	if !srv.sessions[DefaultSession].status().AutoApprove {
		t.Error("the session status must report the standing answer")
	}
}

// checkRanOnTheStandingAnswer checks the rest of an allow-all run: no further question is asked,
// and the run says which command ran on the standing answer.
func checkRanOnTheStandingAnswer(t *testing.T, events []event) {
	t.Helper()
	var said bool
	for _, e := range events {
		if e.Event == EventApproval {
			t.Errorf("the second command was asked about after allow-all: %s", e.Data)
		}
		if e.Event == EventProgress && strings.Contains(string(e.Data), "all commands allowed in this session") &&
			strings.Contains(string(e.Data), "npm test") {
			said = true
		}
	}
	if !said {
		t.Errorf("the run must say which command ran on the standing answer: %+v", events)
	}
}

// TestTheBudgetQuestionIsStillAsked: "allow all commands" is about commands; spending another
// step budget is a different question.
func TestTheBudgetQuestionIsStillAsked(t *testing.T) {
	srv := newTestServer(t, &fakeService{})
	conv := srv.sessions[DefaultSession]
	conv.setAutoApprove(true)
	ctx, cancel := context.WithCancel(context.Background())
	rn := newRun("r", ctx, cancel, "")
	var returned atomic.Bool
	go func() {
		srv.approverFor(conv, rn)(ctx, agent.ApprovalRequest{Command: "continue", Rule: agent.BudgetRule})
		returned.Store(true)
	}()
	deadline := time.Now().Add(5 * time.Second)
	for conv.pendingApprovalNow() == nil && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if conv.pendingApprovalNow() == nil || returned.Load() {
		t.Fatal("the budget question must be put to the user even with every command allowed")
	}
	cancel()
}

// TestWhatAnMCPServerAsksIsStillAsked (F157): "allow all commands" is consent to run commands. A server
// that asks the person to confirm something is asking them, and an "always" to one tool of a server is
// not one to another.
func TestWhatAnMCPServerAsksIsStillAsked(t *testing.T) {
	srv := newTestServer(t, &fakeService{})
	conv := srv.sessions[DefaultSession]
	conv.setAutoApprove(true)
	ask := agent.ApprovalRequest{Command: `answer shop: {"confirm":true}`, Rule: agent.MCPElicitRule, Background: true}
	if got := srv.rememberApproval(conv, ask.Rule, ask.Command); got != "none" {
		t.Errorf("an answer to a server was kept: %q", got)
	}
	if ok, err := srv.approverFor(conv, newRun("r", t.Context(), func() {}, ""))(t.Context(), ask); ok || err == nil {
		t.Fatalf("a server's question was answered by allowing every command: %v %v", ok, err)
	}
	if got := srv.rememberApproval(conv, agent.MCPRule, `mcp_call shop list {"q":"it's"}`); got != "kept" {
		t.Errorf("a call to a tool = %q, want kept", got)
	}
	if !srv.alwaysAllowed(conv, agent.MCPRule, "mcp_call shop list") ||
		srv.alwaysAllowed(conv, agent.MCPRule, `mcp_call shop buy {"q":"mcp_call shop list"}`) {
		t.Error("an always covers its tool, whatever the arguments, and no other")
	}
}

// TestTheChangedGateQuestionIsStillAsked: "allow all commands" is consent to run commands, not
// to let the run replace the check that judges it, and neither is an "always allow" kept in the
// project. A PASS from a gate the run rewrote is still put to the user, and a background agent
// cannot have it approved at all.
func TestTheChangedGateQuestionIsStillAsked(t *testing.T) {
	srv := newTestServer(t, &fakeService{})
	conv := srv.sessions[DefaultSession]
	conv.setAutoApprove(true)
	// An "always allow" kept in the project does not answer it either.
	srv.rememberApproval(conv, agent.GateRule, "accept PASS")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rn := newRun("r", ctx, cancel, "")
	ok, err := srv.approverFor(conv, rn)(ctx, agent.ApprovalRequest{Command: "accept PASS", Rule: agent.GateRule,
		Background: true, Agent: "a1"})
	if ok || err == nil {
		t.Fatalf("a background agent's changed gate must be refused, got %v %v", ok, err)
	}
	var returned atomic.Bool
	go func() {
		srv.approverFor(conv, rn)(ctx, agent.ApprovalRequest{Command: "accept PASS", Rule: agent.GateRule})
		returned.Store(true)
	}()
	deadline := time.Now().Add(5 * time.Second)
	for conv.pendingApprovalNow() == nil && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if conv.pendingApprovalNow() == nil || returned.Load() {
		t.Fatal("the changed-gate question must be put to the user even with every command allowed")
	}
}

// TestAllowAllCanBeTakenBack: the interface turns it off, and the next command is asked again.
func TestAllowAllCanBeTakenBack(t *testing.T) {
	srv := newTestServer(t, &fakeService{})
	srv.sessions[DefaultSession].setAutoApprove(true)
	w := post(t, srv, sessionPath(srv, DefaultSession, "/auto-approve"), `{"enabled":false}`, testToken)
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "auto_approve") {
		t.Fatalf("got %d %s", w.Code, w.Body.String())
	}
	if srv.sessions[DefaultSession].autoApproving() {
		t.Error("the standing answer must be gone")
	}
	w = post(t, srv, sessionPath(srv, DefaultSession, "/auto-approve"), `{"enabled":true}`, testToken)
	if !strings.Contains(w.Body.String(), `"auto_approve":true`) {
		t.Errorf("turning it on answers the new status: %s", w.Body.String())
	}
	if w := post(t, srv, sessionPath(srv, DefaultSession, "/auto-approve"), `not json`,
		testToken); w.Code != http.StatusBadRequest {
		t.Errorf("a malformed body = %d", w.Code)
	}
}

// TestLiveReasoningIsFlashedNotLogged: a snapshot reaches the reader attached now, and is
// neither kept in the log nor replayed; a reader whose queue is filling up skips it rather than
// being cut off.
func TestLiveReasoningIsFlashedNotLogged(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rn := newRun("r", ctx, cancel, "")
	sub := rn.subscribe()
	progress := rn.progress()
	progress("%sweighing the options", agent.LivePrefix)
	progress("running: ls")

	first := <-sub.ch
	if first.Event != EventThinking || first.Seq != 0 || !strings.Contains(string(first.Data), "weighing the options") {
		t.Errorf("first = %+v", first)
	}
	second := <-sub.ch
	if second.Event != EventProgress || second.Seq != 1 {
		t.Errorf("second = %+v", second)
	}
	if replay, _ := rn.since(0); len(replay) != 1 {
		t.Errorf("the log must hold the progress line only: %+v", replay)
	}

	// A reader half full is skipped, not cut off.
	for i := 0; i < subscriberBuffer/2; i++ {
		sub.ch <- loggedEvent{Seq: 99}
	}
	rn.flash(EventThinking, progressEvent{Text: "skipped"})
	if len(sub.ch) != subscriberBuffer/2 {
		t.Errorf("queue = %d, the snapshot must be skipped", len(sub.ch))
	}
	select {
	case <-sub.lost:
		t.Error("a reader must not be cut off over an ephemeral snapshot")
	default:
	}
	// A payload that cannot be encoded is dropped quietly.
	rn.flash(EventThinking, make(chan int))
}

// TestAnEphemeralEventIsWrittenLiveButNotAfterTheRun: through attach, an ephemeral event is
// always new; one still queued when the run has ended describes nothing and is not written.
func TestAnEphemeralEventIsWrittenLiveButNotAfterTheRun(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rn := newRun("r2", ctx, cancel, "")
	sub := rn.subscribe()
	rn.flash(EventThinking, progressEvent{Text: "stale"})
	rec := httptest.NewRecorder()
	if err := rn.drainFrom(rec, http.NewResponseController(rec), sub, 0); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(rec.Body.String(), "stale") {
		t.Errorf("a stale snapshot was written: %s", rec.Body.String())
	}
	if err := rn.writeIfNew(rec, http.NewResponseController(rec),
		loggedEvent{Event: EventThinking, Data: []byte(`{"text":"now"}`)}, 50); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(rec.Body.String(), "now") {
		t.Errorf("an ephemeral event must be written whatever the replay covered: %s", rec.Body.String())
	}
}

// TestABackgroundAgentIsAnsweredOnlyByAStandingDecision: a background agent's question is never
// opened as a window (there is one, and it is the main agent's); with "allow all" on it runs, and
// the run says which agent it was.
func TestABackgroundAgentIsAnsweredOnlyByAStandingDecision(t *testing.T) {
	var answers []bool
	var errs []error
	var conv *conversation
	svc := &fakeService{}
	svc.task = func(ctx context.Context, _ string, _ func(string, ...any)) (string, error) {
		req := agent.ApprovalRequest{Command: "npm test", Rule: "unclassified", Background: true, Agent: "a1"}
		ok, err := svc.approver(ctx, req) // nobody allowed all: refused, not asked
		answers, errs = append(answers, ok), append(errs, err)
		conv.setAutoApprove(true)
		ok, err = svc.approver(ctx, req)
		answers, errs = append(answers, ok), append(errs, err)
		return "done", nil
	}
	srv := newTestServer(t, svc)
	conv = srv.sessions[DefaultSession]

	req, _ := http.NewRequest(
		http.MethodPost,
		srv.BaseURL()+sessionPath(srv, DefaultSession, "/task"),
		strings.NewReader(`{"task":"x"}`),
	)
	req.Header.Set("Authorization", "Bearer "+testToken)
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	events := readEvents(t, bufio.NewReader(resp.Body))
	if len(answers) != 2 || answers[0] || errs[0] == nil ||
		!strings.Contains(errs[0].Error(), "background agent cannot ask") {
		t.Fatalf("without allow-all the question must be refused with a reason: %v %v", answers, errs)
	}
	if !answers[1] || errs[1] != nil {
		t.Fatalf("with allow-all the background agent's command must run: %v %v", answers, errs)
	}
	var said bool
	for _, e := range events {
		if e.Event == EventApproval {
			t.Errorf("a background agent's question must never be opened: %s", e.Data)
		}
		if e.Event == EventProgress && strings.Contains(string(e.Data), "background agent a1: npm test") {
			said = true
		}
	}
	if !said {
		t.Errorf("the run must say which agent ran on the standing answer: %+v", events)
	}
}

// TestTheAnswerBeingWrittenIsFlashedNotLogged: a snapshot of the answer reaches the reader as an
// answer event and is never a step of the run's log.
func TestTheAnswerBeingWrittenIsFlashedNotLogged(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rn := newRun("r", ctx, cancel, "")
	sub := rn.subscribe()
	rn.progress()("%sThe answer so far", agent.AnswerPrefix)
	got := <-sub.ch
	if got.Event != EventAnswer || got.Seq != 0 || !strings.Contains(string(got.Data), "The answer so far") {
		t.Errorf("got = %+v", got)
	}
	if replay, _ := rn.since(0); len(replay) != 0 {
		t.Errorf("the log must stay empty: %+v", replay)
	}
}

// The live answer goes to each subscriber as what it does not have yet, with the offset (in the
// page's UTF-16 units) it applies at; a subscriber that missed a snapshot gets a longer piece, a
// new one or an answer that started again gets the whole text.
func TestTheLiveAnswerIsSentAsWhatEachSubscriberLacks(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rn := newRun("r", ctx, cancel, "")
	a := rn.subscribe()
	say := rn.progress()
	next := func(s *subscriber) answerEvent {
		t.Helper()
		e := <-s.ch
		var ev answerEvent
		if err := json.Unmarshal(e.Data, &ev); err != nil || e.Event != EventAnswer {
			t.Fatalf("not an answer event: %+v (%v)", e, err)
		}
		return ev
	}
	say("%sHola ñ", agent.AnswerPrefix)
	if ev := next(a); ev.Text != "Hola ñ" || ev.At != nil {
		t.Fatalf("first snapshot must be whole: %+v", ev)
	}
	say("%sHola ñandú", agent.AnswerPrefix)
	if ev := next(a); ev.Text != "andú" || ev.At == nil || *ev.At != 6 {
		t.Fatalf("second snapshot must be the tail at 6 UTF-16 units: %+v", ev)
	}
	// A subscriber that joins now gets the whole text.
	b := rn.subscribe()
	say("%sHola ñandú!", agent.AnswerPrefix)
	if ev := next(a); ev.Text != "!" {
		t.Fatalf("a: %+v", ev)
	}
	if ev := next(b); ev.Text != "Hola ñandú!" || ev.At != nil {
		t.Fatalf("a new subscriber must get the whole text: %+v", ev)
	}
	// An answer that starts again (a tool was called) is sent whole, empty included.
	say("%s", agent.AnswerPrefix)
	if ev := next(a); ev.Text != "" || ev.At != nil {
		t.Fatalf("a reset must be whole: %+v", ev)
	}
	// A subscriber with no room misses a snapshot, and the next piece covers what it missed.
	for len(a.ch) < cap(a.ch)/2 {
		a.ch <- loggedEvent{Event: "filler"}
	}
	say("%sOtra", agent.AnswerPrefix)
	for len(a.ch) > 0 {
		<-a.ch
	}
	say("%sOtra vez", agent.AnswerPrefix)
	if ev := next(a); ev.Text != "Otra vez" || ev.At != nil {
		t.Fatalf("after a missed reset-and-start, want the whole text: %+v", ev)
	}
}

// TestTheClientHandsOnTheAnswerBeingWritten: the client left the answer events out, so an interface
// behind a gateway showed only a spinner until the turn ended. The pieces are put together into the
// line the agent writes in local mode, and one that does not fit what is held is left out.
func TestTheClientHandsOnTheAnswerBeingWritten(t *testing.T) {
	var lines []string
	rs := &runStreamReader{from: new(uint64), progress: func(format string, args ...any) {
		lines = append(lines, fmt.Sprintf(format, args...))
	}}
	for _, data := range []string{
		`{"text":"Hola 🎉"}`, `{"text":" ñandú","at":7}`, `{"text":"lost","at":3}`, `{"text":"!","at":13}`, `{"text":""}`,
	} {
		if err := rs.event(0, EventAnswer, []byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"Hola 🎉", "Hola 🎉 ñandú", "Hola 🎉 ñandú!", ""}
	for i := range want {
		want[i] = agent.AnswerPrefix + want[i]
	}
	if !slices.Equal(lines, want) {
		t.Errorf("lines = %q, want %q", lines, want)
	}
	if err := rs.event(0, EventAnswer, []byte("{")); err == nil {
		t.Error("a broken event must be reported")
	}
	rs.progress = nil
	if err := rs.event(0, EventAnswer, []byte(`{"text":"unseen"}`)); err != nil {
		t.Error(err)
	}
}

// TestWhatComesNextIsFlashedAndHandedOn: what a round will do, and the reasoning being written, go to
// whoever is attached and never to the log, and the client turns each back into the line the agent
// writes in local mode.
func TestWhatComesNextIsFlashedAndHandedOn(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rn := newRun("r", ctx, cancel, "")
	sub := rn.subscribe()
	said := []string{agent.NextLine([]string{"Reading a file", "Editing a file"}), agent.LivePrefix + "hm"}
	var lines []string
	rs := &runStreamReader{from: new(uint64), progress: func(format string, args ...any) {
		lines = append(lines, fmt.Sprintf(format, args...))
	}}
	for i, event := range []string{EventNext, EventThinking} {
		rn.progress()("%s", said[i])
		got := <-sub.ch
		if got.Event != event || got.Seq != 0 {
			t.Errorf("got = %+v", got)
		}
		if err := rs.event(0, got.Event, got.Data); err != nil {
			t.Error(err)
		}
		if err := rs.event(0, event, []byte("{")); err == nil {
			t.Error("a broken event must be reported")
		}
	}
	if replay, _ := rn.since(0); len(replay) != 0 {
		t.Errorf("the log must stay empty: %+v", replay)
	}
	if !slices.Equal(lines, said) {
		t.Errorf("lines = %q, want %q", lines, said)
	}
	rs.progress = nil
	if err := rs.event(0, EventNext, []byte(`{"text":"[]"}`)); err != nil {
		t.Error(err)
	}
}
