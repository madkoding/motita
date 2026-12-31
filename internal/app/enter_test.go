package app

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/madkoding/motita/internal/gateway"
	"github.com/madkoding/motita/internal/tui"
)

func TestTheFlagsThatGoBackToAConversation(t *testing.T) {
	last := flags{last: true, tui: true, goingBack: true}
	list := flags{resume: true, tui: true, goingBack: true}
	one := flags{session: "s1", tui: true, goingBack: true}
	for line, want := range map[string]flags{
		"-continue": last, "--continue": last, "-c": last,
		"-resume": list, "--resume": list, "-r": list,
		"-resume s1": one, "--resume=s1": one, "-r s1": one,
		// The word after the flag is the conversation's id, whatever it says.
		"--resume gateway":          {session: "gateway", tui: true, goingBack: true},
		"--resume -connect host":    {resume: true, connect: "host", tui: true, goingBack: true},
		"-config a.yaml --continue": {configPath: "a.yaml", last: true, tui: true, goingBack: true},
	} {
		if got, err := parse(strings.Fields(line)); err != nil || got != want {
			t.Errorf("%s: %+v, %v; want %+v", line, got, err, want)
		}
	}
	for _, line := range []string{"-c -p hello", "-r s1 -task x", "-c -task-file x", "-r -serve", "-c -r", "-c -session s1", "-c -r s1"} {
		if _, err := parse(strings.Fields(line)); err == nil {
			t.Errorf("%s was accepted", line)
		}
	}
}

// historyServer is a gateway with the given list of conversations. The folder of the terminal has one
// to go on with when resumed is true, and cannot be worked in when it is refused.
func historyServer(t *testing.T, sessions string, resumed, refused bool) tui.Runner {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/sessions", func(w http.ResponseWriter, _ *http.Request) {
		if sessions == "" {
			w.WriteHeader(http.StatusTeapot)
		}
		_, _ = io.WriteString(w, `{"sessions":[`+sessions+`]}`)
	})
	mux.HandleFunc("POST /v1/sessions/open-folder", func(w http.ResponseWriter, _ *http.Request) {
		if refused {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":"the home folder itself cannot be a project"}`)
			return
		}
		_, _ = io.WriteString(w, `{"session":{"id":"shere"},"resumed":`+map[bool]string{true: "true", false: "false"}[resumed]+`}`)
	})
	mux.HandleFunc("GET /v1/sessions/{id}/messages", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"messages":[{"User":"hello","Agent":"hi"}]}`)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return Options{}.newClient(srv.URL, testToken, "")
}

const someSessions = `{"id":"sold","last_used":"2026-01-01T10:00:00Z"},
	{"id":"slast","title":"Fix the parser","workspace":"/src/parser","last_used":"2026-01-03T10:00:00Z"},
	{"id":"smerged","merged":true,"last_used":"2026-01-04T10:00:00Z"}`

// TestContinueGoesOnWithTheLastConversation: after an ssh connection drops, the new one starts in the
// home folder, which has no conversation; --continue finds the work wherever it was.
func TestContinueGoesOnWithTheLastConversation(t *testing.T) {
	inFolder(t)
	for name, tc := range map[string]struct {
		sessions         string
		resumed, refused bool
		on, notice       string
	}{
		"this folder has one":          {someSessions, true, false, "shere", ""},
		"this folder has none":         {someSessions, false, false, "slast", ""},
		"nothing works in this folder": {someSessions, false, true, "slast", ""},
		"there is no other":            {`{"id":"smerged","merged":true}`, false, false, "shere", "no earlier conversation"},
		"the list cannot be read":      {"", false, false, "shere", "418"},
	} {
		client := historyServer(t, tc.sessions, tc.resumed, tc.refused)
		ui := folderUI(client)
		if err := (Options{BaseCtx: context.Background()}).enter(context.Background(), ui, client, flags{last: true}); err != nil {
			t.Fatal(err)
		}
		if got := client.(*folderSwitcher).CurrentSession(); got != tc.on {
			t.Errorf("%s: on %q, want %q", name, got, tc.on)
		}
		if (tc.notice == "") != (ui.Notice == "") || !strings.Contains(ui.Notice, tc.notice) {
			t.Errorf("%s: notice %q, want %q", name, ui.Notice, tc.notice)
		}
	}
	// A runner with no conversations has none to continue.
	ui := folderUI(noopRunner{})
	Options{}.continueLast(context.Background(), ui, noopRunner{})
	if ui.Notice != "" {
		t.Errorf("notice %q", ui.Notice)
	}
}

// TestResumeEntersTheConversationOrOpensTheList: with an id the conversation is drawn, with a wrong
// one nothing opens, and with none the interface starts on the list.
func TestResumeEntersTheConversationOrOpensTheList(t *testing.T) {
	inFolder(t)
	op := Options{BaseCtx: context.Background()}
	client := historyServer(t, someSessions, false, true)
	ui := folderUI(client)
	if err := op.enter(context.Background(), ui, client, flags{session: "sold"}); err != nil {
		t.Fatal(err)
	}
	if client.(*folderSwitcher).CurrentSession() != "sold" || !ui.Spoke() {
		t.Error("the conversation was not entered and drawn")
	}
	if err := op.enter(context.Background(), ui, client, flags{session: "snope"}); err == nil {
		t.Error("an unknown conversation was accepted")
	}
	if err := op.enter(context.Background(), ui, client, flags{resume: true}); err != nil || ui.Start != "/resume" {
		t.Errorf("starts with %q, %v", ui.Start, err)
	}
	if !strings.Contains(ui.Notice, "/resume") {
		t.Errorf("a folder nothing works in does not say how to go back: %q", ui.Notice)
	}
}

// TestTheListNamesAConversationByItsTitleAndFolder: an id says nothing to whoever is looking for
// their work.
func TestTheListNamesAConversationByItsTitleAndFolder(t *testing.T) {
	client := historyServer(t, someSessions+`,{"id":"sfree","title":"New session","workspace":"/w/sessions/sfree"},
		{"id":"sthread","workspace":"/w/wt/x","worktree":"x"}`, false, false)
	all, err := client.(tui.SessionSwitcher).ListSessions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range all {
		title, folder := "", ""
		if s.ID == "slast" {
			title, folder = "Fix the parser", "/src/parser"
		}
		if s.Title != title || s.Folder != folder {
			t.Errorf("%s: title %q, folder %q", s.ID, s.Title, s.Folder)
		}
	}
}

// TestGoingBackOnAnotherComputer: -connect with -continue enters the last conversation there, and with
// -resume opens its list.
func TestGoingBackOnAnotherComputer(t *testing.T) {
	for args, want := range map[string]string{"-continue": "attached to session slast", "-resume": "sessions (most recent first)",
		"-resume snope": "holds no session called"} {
		out := &syncBuffer{}
		op := tuiTestOptions(t, out)
		client := historyServer(t, someSessions, false, false)
		op.NewClient = func(_, _, session string) tui.Runner {
			_ = client.(tui.SessionSwitcher).SwitchSession(context.Background(), session)
			return client
		}
		dir := t.TempDir()
		mustWrite(t, filepath.Join(dir, "token"), testToken)
		mustWrite(t, filepath.Join(dir, "c.yaml"), "gateway:\n  token_file: "+filepath.Join(dir, "token")+"\n")
		op.ProbeGatewayHealth = func(context.Context, string) (gateway.Health, error) { return gateway.Health{}, nil }
		op.Args = append([]string{"-config", filepath.Join(dir, "c.yaml"), "-connect", "host:1"}, strings.Fields(args)...)
		Run(op)
		if !strings.Contains(out.String(), want) {
			t.Errorf("%s: the output does not say %q: %s", args, want, out.String())
		}
	}
}

// TestTheInterfaceSaysHowToComeBack: the id is needed after the screen is gone, so it is printed then.
func TestTheInterfaceSaysHowToComeBack(t *testing.T) {
	out := &syncBuffer{}
	client := historyServer(t, someSessions, false, false)
	ui := folderUI(client)
	op := Options{Out: out, BaseCtx: context.Background()}
	op.attach(ui, "slast")
	op.runInterface(context.Background(), ui)
	if !strings.Contains(out.String(), "motita --resume slast") {
		t.Errorf("output %q", out.String())
	}
}

// TestALostTerminalLeavesTheGatewayUp is the reported failure through the whole program: the terminal
// goes away, and its gateway still answers whoever comes back, until nobody does.
func TestALostTerminalLeavesTheGatewayUp(t *testing.T) {
	old := quietBeforeLeaving
	quietBeforeLeaving = 600 * time.Millisecond
	t.Cleanup(func() { quietBeforeLeaving = old })
	inFolder(t)
	out := &syncBuffer{}
	op := tuiTestOptions(t, out)
	op.ServiceFile = filepath.Join(t.TempDir(), "gateway.json")
	op.Args = []string{"-config", planConfig(t, planServer(t, nil)), "-tui"}
	// Both ends are held to the end of the test: a pipe whose writer is collected as garbage reads as
	// an input that ended, which is a person leaving and not a hangup.
	keys, typed, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = typed.Close(); _ = keys.Close() })
	op.Stdin = keys
	gone := make(chan os.Signal, 1)
	op.WatchHangup = func() (<-chan os.Signal, func()) { return gone, func() {} }

	code := make(chan int, 1)
	go func() { code <- Run(op) }()
	var found gateway.Found
	for until := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		var ok bool
		if found, ok, _ = gateway.Discover(context.Background(), op.ServiceFile, nil); ok {
			break
		}
		if time.Now().After(until) {
			t.Fatalf("no gateway came up: %s", out.String())
		}
	}
	gone <- syscall.SIGHUP
	client := gateway.NewClient(found.BaseURL, found.Token)
	for until := time.Now().Add(2 * quietBeforeLeaving); time.Now().Before(until); time.Sleep(50 * time.Millisecond) {
		if _, err := client.ListSessions(context.Background()); err != nil {
			t.Fatalf("the gateway went away under its client: %v", err)
		}
	}
	select {
	case got := <-code:
		if got != tui.ExitHungUp {
			t.Errorf("exit %d", got)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the process stayed with nobody using it")
	}
	if exists(op.ServiceFile) {
		t.Error("the gateway that left is still announced")
	}
}

// TestWithoutAGatewayThereIsNothingToGoBackTo: it is said, instead of opening a new one in silence.
func TestWithoutAGatewayThereIsNothingToGoBackTo(t *testing.T) {
	out := &syncBuffer{}
	op := tuiTestOptions(t, out)
	inFolder(t)
	op.Args = []string{"-config", planConfig(t, planServer(t, nil)), "-continue", "-gateway", "off"}
	Run(op)
	if !strings.Contains(out.String(), "no conversation is kept") {
		t.Errorf("output %s", out.String())
	}
}

// TestAnUnknownConversationOpensNothing, in the interface that brings up its own gateway.
func TestAnUnknownConversationOpensNothing(t *testing.T) {
	out := &syncBuffer{}
	op := tuiTestOptions(t, out)
	op.ServiceFile = filepath.Join(t.TempDir(), "gateway.json")
	op.Args = []string{"-config", planConfig(t, planServer(t, nil)), "-resume", "snope"}
	if code := Run(op); code != ConfigError || !strings.Contains(out.String(), "snope") {
		t.Errorf("exit %d: %s", code, out.String())
	}
}

func TestTheHangupIsWatched(t *testing.T) {
	gone, stop := WatchHangup()
	defer stop()
	self, err := os.FindProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	if err := self.Signal(syscall.SIGHUP); err != nil {
		t.Skip("this system has no hangup signal")
	}
	select {
	case <-gone:
	case <-time.After(10 * time.Second):
		t.Fatal("the signal was not reported")
	}
}
