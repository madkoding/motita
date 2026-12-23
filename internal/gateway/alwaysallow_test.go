package gateway

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/madkoding/motita/internal/agent"
)

// askingService asks the gateway about every command of cmds and records the answers.
func approvalAskingService(cmds []string, answers *[]bool) *fakeService {
	svc := &fakeService{}
	svc.task = func(ctx context.Context, _ string, _ func(string, ...any)) (string, error) {
		for _, cmd := range cmds {
			ok, err := svc.approver(ctx, agent.ApprovalRequest{Command: cmd, Reason: "r", Rule: "shell"})
			if err != nil {
				return "", err
			}
			*answers = append(*answers, ok)
		}
		return "ran", nil
	}
	return svc
}

func startTask(t *testing.T, srv *Server) *bufio.Reader {
	t.Helper()
	url := srv.BaseURL() + sessionPath(srv, DefaultSession, "/task")
	req, _ := http.NewRequest(http.MethodPost, url, strings.NewReader(`{"task":"x"}`))
	req.Header.Set("Authorization", "Bearer "+testToken)
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return bufio.NewReader(resp.Body)
}

// eventsUntilApproval reads the stream up to the next approval question, keeping what came
// before it.
func eventsUntilApproval(t *testing.T, br *bufio.Reader) ([]event, approvalEvent) {
	t.Helper()
	var seen []event
	name := ""
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			t.Fatalf("the stream ended before an approval was asked: %v", err)
		}
		line = strings.TrimRight(line, "\n")
		if strings.HasPrefix(line, "event: ") {
			name = strings.TrimPrefix(line, "event: ")
			continue
		}
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		data := strings.TrimPrefix(line, "data: ")
		if name != EventApproval {
			seen = append(seen, event{Event: name, Data: data})
			continue
		}
		var ask approvalEvent
		if err := json.Unmarshal([]byte(data), &ask); err != nil {
			t.Fatalf("approval payload = %q: %v", line, err)
		}
		return seen, ask
	}
}

// TestAlwaysAllowingAShapeAnswersItInLaterRuns: "always allow this here" answers the same shape
// of command without asking, in this run and in a later one, and says so; another shape is
// still asked about. The decision survives a restart of the gateway.
func TestAlwaysAllowingAShapeAnswersItInLaterRuns(t *testing.T) {
	dir := t.TempDir()
	var answers []bool
	svc := approvalAskingService([]string{"npm install left-pad", "npm install --save x", "npm test"}, &answers)
	srv := newTestServer(t, svc, func(o *Options) { o.SessionDir = dir })

	br := startTask(t, srv)
	ask := waitForApproval(t, br)
	if ask.Command != "npm install left-pad" {
		t.Fatalf("asked about %q first", ask.Command)
	}
	w := post(t, srv, sessionPath(srv, DefaultSession, "/runs/approval"),
		fmt.Sprintf(`{"id":%q,"approve":true,"scope":"project"}`, ask.ID), testToken)
	if w.Code != http.StatusNoContent {
		t.Fatalf("answer = %d %s", w.Code, w.Body.String())
	}
	if got := w.Header().Get(headerAlwaysAllow); got != "kept" {
		t.Errorf("header = %q, want kept", got)
	}
	before, second := eventsUntilApproval(t, br)
	if second.Command != "npm test" {
		t.Fatalf("the second question must be about the other shape, got %q", second.Command)
	}
	post(t, srv, sessionPath(srv, DefaultSession, "/runs/approval"),
		fmt.Sprintf(`{"id":%q,"approve":false}`, second.ID), testToken)
	readEvents(t, br)
	said := false
	for _, e := range before {
		said = said || (e.Event == EventProgress && strings.Contains(string(e.Data), "always allowed in this project") &&
			strings.Contains(string(e.Data), "npm install --save x"))
	}
	if !said || !slices.Equal(answers, []bool{true, true, false}) {
		t.Fatalf("said=%v answers=%v", said, answers)
	}
	if srv.sessions[DefaultSession].status().AutoApprove {
		t.Error("always allowing one shape is not allowing every command in the session")
	}
	if _, err := os.Stat(filepath.Join(dir, approvalsFile)); err != nil {
		t.Fatalf("the decision must be written: %v", err)
	}

	// A new gateway over the same directory, and a typed shell line of that shape, needs no yes.
	answers = nil
	again := newTestServer(t, approvalAskingService([]string{"npm install y"}, &answers),
		func(o *Options) { o.SessionDir = dir })
	br = startTask(t, again)
	for _, e := range readEvents(t, br) {
		if e.Event == EventApproval {
			t.Fatalf("asked again after a restart: %s", e.Data)
		}
	}
	if len(answers) != 1 || !answers[0] {
		t.Fatalf("answers = %v", answers)
	}
}

// TestAlwaysAllowCoversChainedLinesThatShareTheirPrograms: a model rarely writes the same line
// twice, it writes `git add && git commit && git push`, then `cd dir && git push`. Answering
// "always" to the first must stop the questions about the next ones; a line with a program that
// was never allowed is still asked about.
func TestAlwaysAllowCoversChainedLinesThatShareTheirPrograms(t *testing.T) {
	var answers []bool
	svc := approvalAskingService([]string{
		`git add -A && git commit -m "feat: x" && git push origin main`,
		"git commit --amend --no-edit && git push --force-with-lease origin main",
		"cd . && git push origin HEAD",
		"git push origin main && ssh host ls",
	}, &answers)
	srv := newTestServer(t, svc, func(o *Options) { o.SessionDir = t.TempDir() })
	br := startTask(t, srv)
	ask := waitForApproval(t, br)
	post(t, srv, sessionPath(srv, DefaultSession, "/runs/approval"),
		fmt.Sprintf(`{"id":%q,"approve":true,"scope":"project"}`, ask.ID), testToken)
	before, last := eventsUntilApproval(t, br)
	if last.Command != "git push origin main && ssh host ls" {
		t.Fatalf("only the line with a program never allowed is asked about, got %q", last.Command)
	}
	post(t, srv, sessionPath(srv, DefaultSession, "/runs/approval"),
		fmt.Sprintf(`{"id":%q,"approve":false}`, last.ID), testToken)
	readEvents(t, br)
	auto := 0
	for _, e := range before {
		if e.Event == EventProgress && strings.Contains(string(e.Data), "always allowed in this project") {
			auto++
		}
	}
	if auto != 2 || !slices.Equal(answers, []bool{true, true, true, false}) {
		t.Fatalf("auto=%d answers=%v", auto, answers)
	}
}

// askingShell asks about every typed line and records it.
type askingShell struct {
	fakeService
	asked []string
}

func (p *askingShell) RunShell(ctx context.Context, cmd string, approve agent.Approver) (string, int, error) {
	p.asked = append(p.asked, cmd)
	ok, _ := approve(ctx, agent.ApprovalRequest{Command: cmd, Reason: "r", Rule: "shell"})
	if !ok {
		return "", 0, nil
	}
	return "ran " + cmd, 0, nil
}

// The typed shell line keeps and honours the decision as the agent's commands do.
func TestAShellLineCanBeAlwaysAllowedToo(t *testing.T) {
	svc := &askingShell{}
	srv := newTestServer(t, svc)
	path := sessionPath(srv, DefaultSession, "/shell")
	w := post(t, srv, path, `{"command":"git push"}`, testToken)
	if !strings.Contains(w.Body.String(), `"needs_approval":true`) {
		t.Fatalf("first: %s", w.Body.String())
	}
	w = post(t, srv, path, `{"command":"git push","approved":true,"scope":"project"}`, testToken)
	if !strings.Contains(w.Body.String(), "ran git push") {
		t.Fatalf("approved: %s", w.Body.String())
	}
	if got := w.Header().Get(headerAlwaysAllow); got != "kept" {
		t.Errorf("header = %q, want kept", got)
	}
	w = post(t, srv, path, `{"command":"git push --tags"}`, testToken)
	if got := w.Header().Get(headerAlwaysAllow); got != "" {
		t.Errorf("a plain run says nothing about always allow: %q", got)
	}
	if !strings.Contains(w.Body.String(), "ran git push --tags") {
		t.Fatalf("the same shape must run without a yes: %s", w.Body.String())
	}
	if len(svc.asked) != 3 {
		t.Errorf("asked %v", svc.asked)
	}
}

// A store that cannot be read is replaced by an empty one, with a warning, and the gateway
// still answers; a session outside a project is scoped by its workspace.
func TestABadApprovalFileStartsEmpty(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, approvalsFile), []byte("not json"), 0o600)
	srv := newTestServer(t, &fakeService{}, func(o *Options) { o.SessionDir = dir })
	c := srv.sessions[DefaultSession]
	if srv.alwaysAllowed(c, "shell", "git push") {
		t.Fatal("an empty store allows nothing")
	}
	if !strings.HasPrefix(approvalScope(c), "workspace:") {
		t.Errorf("scope = %q", approvalScope(c))
	}
	c.projectID = "p1"
	if approvalScope(c) != "project:p1" {
		t.Errorf("scope = %q", approvalScope(c))
	}
	// Nothing to remember in a blank line, and a store that cannot write is only warned about.
	if got := srv.rememberApproval(c, "shell", "   "); got != "none" {
		t.Errorf("a blank line has no shape to keep: %q", got)
	}

	// The store above fell back to memory after the corrupt file, which never writes. A store
	// backed by its file is what a gateway normally has, and it is the one whose write can fail.
	backed := t.TempDir()
	if err := os.WriteFile(filepath.Join(backed, approvalsFile), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	srv = newTestServer(t, &fakeService{}, func(o *Options) { o.SessionDir = backed })
	c = srv.sessions[DefaultSession]
	_ = os.Remove(filepath.Join(backed, approvalsFile))
	_ = os.Mkdir(filepath.Join(backed, approvalsFile+".tmp"), 0o700)
	if got := srv.rememberApproval(c, "shell", "git push"); got != "kept" {
		t.Errorf("always allow on a store that cannot write = %q, want kept", got)
	}
	if !srv.alwaysAllowed(c, "shell", "git push --tags") {
		t.Fatal("remembered in memory even when the file could not be written")
	}
	if srv.alwaysAllowed(c, "shell", "git push --force") || srv.alwaysAllowed(c, "shell", "git push && ./x.sh") {
		t.Error("an always for a push covers neither a forced one nor what stands beside it")
	}
}

// The remembered approvals share the session directory and are not a session: loading it must not
// bring back an empty one, nor set the file aside.
func TestTheApprovalFileIsNotLoadedAsASession(t *testing.T) {
	dir := t.TempDir()
	st, err := newSessionStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	body := `{"project:p1":[{"rule":"external-effect","program":"git push"}]}`
	if err := os.WriteFile(filepath.Join(dir, approvalsFile), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	// What an older gateway saved from it as a session.
	if err := os.WriteFile(filepath.Join(dir, ".json"), []byte(`{"title":""}`), 0o600); err != nil {
		t.Fatal(err)
	}
	recs, err := st.loadAll()
	if err != nil || len(recs) != 0 {
		t.Fatalf("sessions = %+v, %v", recs, err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, approvalsFile)); string(got) != body {
		t.Fatalf("the approvals file must stay as it is: %q", got)
	}
}

// "Always" for a typed line covers the session, as it does for the agent's commands: any later line
// runs without a yes, in this session and in no other.
func TestAShellLineCanAllowTheWholeSession(t *testing.T) {
	srv := newTestServer(t, &askingShell{})
	path := sessionPath(srv, DefaultSession, "/shell")
	// Without the yes there is nothing to keep.
	w := post(t, srv, path, `{"command":"git push","scope":"session"}`, testToken)
	if !strings.Contains(w.Body.String(), `"needs_approval":true`) || w.Header().Get(headerAlwaysAllow) != "" {
		t.Fatalf("no yes: %s", w.Body.String())
	}
	w = post(t, srv, path, `{"command":"git push","approved":true,"scope":"session"}`, testToken)
	if got := w.Header().Get(headerAlwaysAllow); got != "kept" || !strings.Contains(w.Body.String(), "ran git push") {
		t.Fatalf("header %q, body %s", got, w.Body.String())
	}
	if w = post(t, srv, path, `{"command":"npm publish"}`, testToken); !strings.Contains(w.Body.String(), "ran npm publish") {
		t.Errorf("another command of the session must run without a yes: %s", w.Body.String())
	}
	if !srv.sessions[DefaultSession].status().AutoApprove {
		t.Error("the session status must say it")
	}
}
