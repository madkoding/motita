package app

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/madkoding/motita/internal/config"
	"github.com/madkoding/motita/internal/gateway"
	"github.com/madkoding/motita/internal/i18n"
	"github.com/madkoding/motita/internal/tui"
)

// inFolder makes the process stand in a new folder, outside the home the tests use, and returns
// its real path.
func inFolder(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	return dir
}

// folderInterface runs the whole program up to the interface against its own in-process gateway,
// and returns the client it was handed once the interface has ended.
func folderInterface(t *testing.T, args ...string) (*folderSwitcher, string) {
	t.Helper()
	out := &syncBuffer{}
	op := tuiTestOptions(t, out)
	op.ServiceFile = filepath.Join(t.TempDir(), "gateway.json")
	op.Args = append([]string{"-tui", "-gateway", "127.0.0.1:0"}, args...)
	var client *folderSwitcher
	op.NewClient = func(baseURL, token, session string) tui.Runner {
		op := op
		op.NewClient = nil
		client = op.newClient(baseURL, token, session).(*folderSwitcher)
		return client
	}
	if code := Run(op); code != Success {
		t.Fatalf("exit %d (output: %s)", code, out.String())
	}
	return client, out.String()
}

// TestTheInterfaceWorksWhereItWasLaunched is the request: the conversation of `motita` works in
// the folder of the shell that ran it, not in the workspace of the configuration.
func TestTheInterfaceWorksWhereItWasLaunched(t *testing.T) {
	dir := inFolder(t)
	client, _ := folderInterface(t)
	if client.folder != dir || client.CurrentSession() == gateway.DefaultSession {
		t.Fatalf("the interface is on session %q in %q, want one of its own in %q", client.CurrentSession(), client.folder, dir)
	}
}

// TestANamedSessionKeepsItsFolder: -session asks for a conversation, wherever it works.
func TestANamedSessionKeepsItsFolder(t *testing.T) {
	inFolder(t)
	client, _ := folderInterface(t, "-session", gateway.DefaultSession)
	if client.folder != "" || client.CurrentSession() != gateway.DefaultSession {
		t.Fatalf("-session default went to %q in %q", client.CurrentSession(), client.folder)
	}
}

// folderServer answers like a gateway whose folder conversation is "sfolder", resumed or not, and
// counts the ones asked to be fresh.
func folderServer(t *testing.T, resumed bool, conversation int) (*folderSwitcher, *int) {
	t.Helper()
	fresh := 0
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/sessions/open-folder", func(w http.ResponseWriter, r *http.Request) {
		body := new(strings.Builder)
		_ = r.Write(body)
		id := "sfolder"
		if strings.Contains(body.String(), `"fresh":true`) {
			fresh++
			id = "sfresh"
		}
		_, _ = w.Write([]byte(`{"session":{"id":"` + id + `"},"resumed":` + map[bool]string{true: "true", false: "false"}[resumed] + `}`))
	})
	mux.HandleFunc("POST /v1/sessions", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"id":"splain"}`))
	})
	mux.HandleFunc("GET /v1/sessions/sfolder/messages", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(conversation)
		_, _ = w.Write([]byte(`{"messages":[]}`))
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return Options{}.newClient(srv.URL, testToken, "").(*folderSwitcher), &fresh
}

// folderUI is an interface nobody looks at, on the given client.
func folderUI(client tui.Runner) *tui.TUI {
	ui := tui.New(client)
	ui.Out, ui.Err, ui.In = &syncBuffer{}, &syncBuffer{}, strings.NewReader("")
	return ui
}

// TestANewConversationOpensInTheFolderToo: /new after launching in a folder stays in it, and a
// client that works in none asks for a plain conversation.
func TestANewConversationOpensInTheFolderToo(t *testing.T) {
	client, fresh := folderServer(t, false, http.StatusOK)
	if id, err := client.NewSession(context.Background()); err != nil || id != "splain" {
		t.Fatalf("with no folder: %q, %v", id, err)
	}
	inFolder(t)
	op := Options{BaseCtx: context.Background()}
	ui := folderUI(client)
	op.openHere(context.Background(), ui, client)
	if client.CurrentSession() != "sfolder" || ui.Notice != "" {
		t.Fatalf("on session %q, notice %q", client.CurrentSession(), ui.Notice)
	}
	if id, err := client.NewSession(context.Background()); err != nil || id != "sfresh" || *fresh != 1 {
		t.Fatalf("in a folder: %q, %v, %d fresh", id, err, *fresh)
	}
}

// TestAFoldersConversationIsDrawnWhenItGoesOn: the model still has what was said there, so the
// person must see it; and one that cannot be read is said instead of a blank screen.
func TestAFoldersConversationIsDrawnWhenItGoesOn(t *testing.T) {
	inFolder(t)
	op := Options{BaseCtx: context.Background()}
	for status, notice := range map[int]string{http.StatusOK: "", http.StatusTeapot: "could not be read"} {
		client, _ := folderServer(t, true, status)
		ui := folderUI(client)
		op.openHere(context.Background(), ui, client)
		if (notice == "") != (ui.Notice == "") || !strings.Contains(ui.Notice, notice) {
			t.Errorf("status %d: notice %q, want %q", status, ui.Notice, notice)
		}
		drawn := ui.Out.(*syncBuffer).String()
		if status == http.StatusOK && !strings.Contains(drawn, "sfolder") {
			t.Errorf("the conversation was not drawn: %q", drawn)
		}
	}
}

// TestAFolderNothingCanWorkInIsSaid: launched in the home folder, or in one that is gone, the
// interface still opens and its first screen says where it is not working, and why.
func TestAFolderNothingCanWorkInIsSaid(t *testing.T) {
	home := inFolder(t)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	client, _ := folderServer(t, false, http.StatusOK)
	cfg := config.Default()
	runner := tui.NewAppRunner(&syncBuffer{}, &syncBuffer{}, cfg, nil, nil, nil)
	op := Options{BaseCtx: context.Background()}

	ui := folderUI(runner)
	ui.Notice = "Setup complete."
	workHere(ui, runner, cfg)
	if !strings.HasPrefix(ui.Notice, "Setup complete. Not working in "+home) || !strings.Contains(ui.Notice, "home folder") {
		t.Errorf("notice %q", ui.Notice)
	}
	if got := runner.Config().Agent.WorkspaceDir; got != cfg.Agent.WorkspaceDir {
		t.Errorf("the runner moved to %q", got)
	}

	spanish := folderUI(runner)
	spanish.Lang = i18n.ES
	workHere(spanish, runner, cfg)
	if !strings.Contains(spanish.Notice, "la carpeta personal no puede ser un proyecto") { // spanish-fixture: shown
		t.Errorf("notice %q", spanish.Notice)
	}

	refused := httptest.NewServer(http.NotFoundHandler())
	defer refused.Close()
	ui = folderUI(client)
	op.openHere(context.Background(), ui, Options{}.newClient(refused.URL, testToken, ""))
	if !strings.Contains(ui.Notice, "older than this motita") {
		t.Errorf("an older gateway: notice %q", ui.Notice)
	}

	getwd = func() (string, error) { return "", errors.New("it is gone") }
	t.Cleanup(func() { getwd = os.Getwd })
	for name, enter := range map[string]func(*tui.TUI){
		"gateway": func(ui *tui.TUI) { op.openHere(context.Background(), ui, client) },
		"direct":  func(ui *tui.TUI) { workHere(ui, runner, cfg) },
	} {
		ui := folderUI(client)
		enter(ui)
		if !strings.Contains(ui.Notice, "it is gone") {
			t.Errorf("%s: notice %q", name, ui.Notice)
		}
	}
}

// TestWithoutAGatewayTheInterfaceWorksWhereItWasLaunchedToo: -gateway off runs the same way.
func TestWithoutAGatewayTheInterfaceWorksWhereItWasLaunchedToo(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := inFolder(t)
	cfg := config.Default()
	runner := tui.NewAppRunner(&syncBuffer{}, &syncBuffer{}, cfg, nil, nil, nil)
	ui := folderUI(runner)
	workHere(ui, runner, cfg)
	if got := runner.Config().Agent.WorkspaceDir; got != dir || ui.Notice != "" {
		t.Fatalf("works in %q, want %q (notice %q)", got, dir, ui.Notice)
	}
	if got := runner.Folder(); got != dir {
		t.Fatalf("the top bar is told %q, want %q", got, dir)
	}
}
