package gateway

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/madkoding/motita/internal/agent"
)

// queuedQuestions is a run with a question open, and the means to ask more and to answer.
type queuedQuestions struct {
	t    *testing.T
	srv  *Server
	conv *conversation
	rn   *run
	stop context.CancelFunc
}

func newQueuedQuestions(t *testing.T) *queuedQuestions {
	t.Helper()
	srv := newTestServer(t, &fakeService{})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	conv, rn := srv.sessions[DefaultSession], newRun("r-queue", ctx, cancel, "")
	conv.setCurrentRun(rn)
	return &queuedQuestions{t: t, srv: srv, conv: conv, rn: rn, stop: cancel}
}

// ask puts a question, waits until n are waiting, and returns where its answer arrives.
func (q *queuedQuestions) ask(ctx context.Context, command, rule string, n int) <-chan bool {
	q.t.Helper()
	got := make(chan bool, 1)
	go func() {
		ok, _ := q.srv.approverFor(q.conv, q.rn)(ctx, agent.ApprovalRequest{Command: command, Rule: rule})
		got <- ok
	}()
	q.eventually(func() bool {
		q.conv.stateMu.Lock()
		defer q.conv.stateMu.Unlock()
		return len(q.conv.pending) == n
	})
	return got
}

func (q *queuedQuestions) eventually(ok func() bool) {
	q.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !ok(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			q.t.Fatal("it never happened")
		}
	}
}

// events are the names and commands of the run's log, in order.
func (q *queuedQuestions) events() string {
	log, _ := q.rn.since(0)
	var sb strings.Builder
	for _, e := range log {
		sb.WriteString(e.Event + " " + string(e.Data) + "\n")
	}
	return sb.String()
}

// open waits until command is the question announced, and returns its id.
func (q *queuedQuestions) open(command string) string {
	q.t.Helper()
	q.eventually(func() bool {
		p := q.conv.pendingFor(q.rn)
		return p != nil && p.command == command && strings.Contains(q.events(), p.id)
	})
	return q.conv.pendingApprovalNow().id
}

func (q *queuedQuestions) answer(id, rest string) int {
	q.t.Helper()
	path := sessionPath(q.srv, DefaultSession, "/runs/approval")
	return post(q.t, q.srv, path, `{"id":"`+id+`",`+rest+`}`, testToken).Code
}

func received(t *testing.T, got <-chan bool) bool {
	t.Helper()
	select {
	case ok := <-got:
		return ok
	case <-time.After(10 * time.Second):
		t.Fatal("the question was never answered")
		return false
	}
}

func TestTwoQuestionsAreAskedOneAfterTheOther(t *testing.T) {
	q := newQueuedQuestions(t)
	ctx := context.Background()
	first := q.ask(ctx, "make deploy", "network", 1)
	id1 := q.open("make deploy")
	second := q.ask(ctx, "answer docs: {}", agent.MCPElicitRule, 2)
	if strings.Contains(q.events(), "answer docs") || !q.conv.status().AwaitingApproval {
		t.Fatalf("the second question was announced over the first:\n%s", q.events())
	}
	if code := q.answer(id1, `"approve":true`); code != http.StatusNoContent || !received(t, first) {
		t.Fatalf("first: %d", code)
	}
	id2 := q.open("answer docs: {}")
	if code := q.answer(id1, `"approve":true`); code != http.StatusConflict {
		t.Errorf("the first one's id answered the second: %d", code)
	}
	if code := q.answer(id2, `"approve":false`); code != http.StatusNoContent || received(t, second) {
		t.Errorf("second: %d", code)
	}
	if q.conv.pendingApprovalNow() != nil || q.conv.pendingFor(q.rn) != nil {
		t.Error("nothing is asked any more")
	}
}

func TestAllowingEverythingAnswersTheQuestionsThatWait(t *testing.T) {
	q := newQueuedQuestions(t)
	first := q.ask(context.Background(), "make a", "network", 1)
	id := q.open("make a")
	second := q.ask(context.Background(), "make b", "network", 2)
	q.answer(id, `"approve":true,"scope":"session"`)
	if !received(t, first) || !received(t, second) {
		t.Fatal("allow all did not answer both")
	}
	if strings.Count(q.events(), EventApproval+" ") != 1 {
		t.Errorf("the second was asked all the same:\n%s", q.events())
	}
}

// TestAQuestionThatIsOverLeavesTheOthersInPlace: what asked a question may stop (an MCP server) while
// the run goes on. One that waits leaves without a trace; the one on screen is said to be over, and the
// next takes its place.
func TestAQuestionThatIsOverLeavesTheOthersInPlace(t *testing.T) {
	q := newQueuedQuestions(t)
	gone, leave := context.WithCancel(context.Background())
	first := q.ask(gone, "answer a: {}", agent.MCPElicitRule, 1)
	q.open("answer a: {}")
	waiting, giveUp := context.WithCancel(context.Background())
	second := q.ask(waiting, "answer b: {}", agent.MCPElicitRule, 2)
	third := q.ask(context.Background(), "make c", "network", 3)
	giveUp()
	if received(t, second) || strings.Contains(q.events(), "answer b") {
		t.Fatalf("the one that waited:\n%s", q.events())
	}
	leave()
	if received(t, first) || !strings.Contains(q.events(), EventApprovalDenied+` {"command":"answer a: {}"`) {
		t.Fatalf("the one on screen is not said to be over:\n%s", q.events())
	}
	id := q.open("make c")
	q.stop()
	if q.answer(id, `"approve":true`) != http.StatusNoContent || !received(t, third) {
		t.Fatal("the last one was not asked")
	}
}

// TestAnAnswerToAQuestionThatIsOverKeepsTheStream: the terminal answers a question while it reads the
// run; the question being over by then is not the end of the run.
func TestAnAnswerToAQuestionThatIsOverKeepsTheStream(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/approval") {
			writeError(w, http.StatusConflict, "nothing is waiting for an approval right now")
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "event: approval\ndata: {\"id\":\"q\",\"command\":\"make\"}\n\n"+
			"event: done\ndata: {\"result\":\"finished\"}\n\n")
	}))
	t.Cleanup(srv.Close)
	out, err := NewClient(srv.URL, testToken).RunTask(context.Background(), "x", func(string, ...any) {})
	if err != nil || out != "finished" {
		t.Fatalf("%q %v", out, err)
	}
}
