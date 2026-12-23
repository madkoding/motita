package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/madkoding/motita/internal/agent"
)

// folderGateway is a gateway with a workspace of its own and a home beside it, and a folder of the
// user's outside both. mutators change its options.
func folderGateway(t *testing.T, mutators ...func(*Options)) (srv *Server, folder string) {
	t.Helper()
	base := realPath(t.TempDir())
	t.Setenv("HOME", filepath.Join(base, "home"))
	t.Setenv("USERPROFILE", filepath.Join(base, "home"))
	folder = filepath.Join(base, "code")
	for _, dir := range []string{filepath.Join(base, "home", ".motita", "workspace"), folder} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	srv = newTestServer(t, &fakeService{}, append([]func(*Options){func(o *Options) {
		o.WorkspaceDir = filepath.Join(base, "home", ".motita", "workspace")
		o.SessionDir = filepath.Join(base, "sessions")
		o.NewService = func() (Service, error) { return &fakeService{}, nil }
	}}, mutators...)...)
	return srv, folder
}

// openFolderAs opens a folder over the wire and returns the answer, checking its status.
func openFolderAs(t *testing.T, srv *Server, path string, fresh bool, want int) OpenedFolder {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"path": path, "fresh": fresh})
	w := post(t, srv, openFolderPath, string(body), testToken)
	if w.Code != want {
		t.Fatalf("opening %s answered %d, want %d: %s", path, w.Code, want, w.Body.String())
	}
	var out OpenedFolder
	if want < 300 {
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatalf("decoding the answer: %v", err)
		}
	}
	return out
}

// say gives a conversation one turn, which is what makes it one to go back to.
func say(t *testing.T, srv *Server, id string) {
	t.Helper()
	c, ok := srv.lookup(id)
	if !ok {
		t.Fatalf("no session %s", id)
	}
	c.svc.RestoreTranscript([]agent.DialogueTurn{{User: "hello", Agent: "hi"}})
	c.setTitle("Hello")
}

// TestOpeningAFolderWorksInThatFolder: the conversation works where the terminal is, and a second
// terminal in the same folder gets the same one. Another folder gets another.
func TestOpeningAFolderWorksInThatFolder(t *testing.T) {
	srv, folder := folderGateway(t)
	first := openFolderAs(t, srv, folder, false, http.StatusCreated)
	if first.Resumed || first.Session.Workspace != folder {
		t.Fatalf("opened %+v, want a new conversation in %s", first, folder)
	}
	c, _ := srv.lookup(first.Session.ID)
	if got := c.svc.Config().Agent.WorkspaceDir; got != folder {
		t.Fatalf("its agent works in %q, want %q", got, folder)
	}

	again := openFolderAs(t, srv, folder, false, http.StatusOK)
	if again.Session.ID != first.Session.ID || again.Resumed {
		t.Fatalf("the same folder opened %+v, want %s with nothing to resume", again, first.Session.ID)
	}
	say(t, srv, first.Session.ID)
	if again = openFolderAs(t, srv, folder, false, http.StatusOK); !again.Resumed {
		t.Fatal("a conversation with a turn in it was not reported as resumed")
	}

	other := filepath.Join(folder, "nested")
	if err := os.Mkdir(other, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := openFolderAs(t, srv, other, false, http.StatusCreated); got.Session.Workspace != other {
		t.Fatalf("the other folder opened %+v", got)
	}
}

// TestAFreshFolderConversationIsTheOneGoneBackTo: /new opens another conversation in the folder,
// listed and saved like any the user asks for, and it is the last used one that comes back.
func TestAFreshFolderConversationIsTheOneGoneBackTo(t *testing.T) {
	srv, folder := folderGateway(t)
	first := openFolderAs(t, srv, folder, false, http.StatusCreated).Session.ID
	time.Sleep(2 * time.Millisecond)
	fresh := openFolderAs(t, srv, folder, true, http.StatusCreated).Session.ID
	if fresh == first {
		t.Fatal("a fresh conversation is the one that was there")
	}
	if _, err := os.Stat(srv.store.path(fresh)); err != nil {
		t.Fatalf("the conversation asked for was not saved: %v", err)
	}
	if got := openFolderAs(t, srv, folder, false, http.StatusOK).Session.ID; got != fresh {
		t.Fatalf("went back to %s, want the last used %s", got, fresh)
	}
}

// TestAnUnusedFolderConversationIsNotListed: opening a terminal and closing it must not leave a
// "New session" in the browser, now or after a restart, nor one that prune-blank reports.
func TestAnUnusedFolderConversationIsNotListed(t *testing.T) {
	srv, folder := folderGateway(t)
	id := openFolderAs(t, srv, folder, false, http.StatusCreated).Session.ID
	listed := func(s *Server) bool {
		return strings.Contains(get(t, s, "/v1/sessions", testToken).Body.String(), id)
	}
	if listed(srv) {
		t.Fatal("a conversation nobody spoke in is listed")
	}
	if got := srv.pruneBlankSessions(); len(got) != 0 {
		t.Fatalf("prune-blank removed %v from under the terminal", got)
	}

	srv.saveAllSessions()
	next := newTestServer(t, &fakeService{}, func(o *Options) {
		o.WorkspaceDir, o.SessionDir, o.NewService = srv.opts.WorkspaceDir, srv.opts.SessionDir, srv.opts.NewService
	})
	if _, ok := next.lookup(id); !ok {
		t.Fatal("the terminal's conversation was lost by a restart")
	}
	if listed(next) {
		t.Fatal("the restart listed a conversation nobody spoke in")
	}

	say(t, srv, id)
	if !listed(srv) {
		t.Fatal("a conversation with a turn in it is not listed")
	}
}

// TestDeletingAFolderConversationKeepsTheFolder: the folder is the user's, empty or not.
func TestDeletingAFolderConversationKeepsTheFolder(t *testing.T) {
	srv, folder := folderGateway(t)
	id := openFolderAs(t, srv, folder, false, http.StatusCreated).Session.ID
	if w := del(t, srv, "/v1/sessions/"+id, testToken); w.Code != http.StatusNoContent {
		t.Fatalf("deleting answered %d: %s", w.Code, w.Body.String())
	}
	if !isDir(folder) {
		t.Fatal("the user's folder was removed with the conversation")
	}
}

// TestOpeningAProjectsFolderJoinsTheProject: the folder of a project is that project.
func TestOpeningAProjectsFolderJoinsTheProject(t *testing.T) {
	srv, folder := folderGateway(t, func(o *Options) { o.ProjectDir = filepath.Join(o.SessionDir, "..", "projects") })
	p := Project{ID: "p1", Title: "Code", Dir: folder}
	if err := srv.projects.save(p); err != nil {
		t.Fatal(err)
	}
	got := openFolderAs(t, srv, folder, false, http.StatusCreated).Session
	if got.ProjectID != "p1" || got.Workspace != folder {
		t.Fatalf("opened %+v, want a session of the project in its folder", got)
	}
}

// TestFoldersNothingMayWorkIn: where confining the commands to the folder would confine nothing.
func TestFoldersNothingMayWorkIn(t *testing.T) {
	srv, folder := folderGateway(t)
	home, _ := os.UserHomeDir()
	file := filepath.Join(folder, "a.txt")
	auth := filepath.Join(home, ".motita", "auth")
	inside := filepath.Join(srv.opts.WorkspaceDir, "thing")
	for _, dir := range []string{auth, inside} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{
		"code":                          "absolute path",
		filepath.Join(folder, "gone"):   errNoFolder,
		file:                            errNoFolder,
		home:                            "home folder",
		filepath.VolumeName(home) + "/": "root of the disk",
		filepath.Join(home, ".motita"):  "workspace itself",
		auth:                            "motita's own folder",
	} {
		if _, problem := WorkFolder(srv.opts.WorkspaceDir, path); !strings.Contains(problem, want) {
			t.Errorf("%s: %q, want it to say %q", path, problem, want)
		}
	}
	if _, problem := WorkFolder(srv.opts.WorkspaceDir, inside); problem != "" {
		t.Errorf("a folder of the workspace was refused: %s", problem)
	}
	// A path with ".." in it is judged by where it leads, and a name with dots in it is only a name.
	if _, problem := WorkFolder(srv.opts.WorkspaceDir, folder+"/../"+filepath.Base(folder)+"/.."); problem == "" {
		t.Error("the folder around the workspace was accepted through a path with \"..\"")
	}
	dotted := filepath.Join(folder, "v1..v2")
	if err := os.Mkdir(dotted, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{dotted, folder + "/v1..v2/../v1..v2/"} {
		if dir, problem := WorkFolder(srv.opts.WorkspaceDir, path); problem != "" || dir != dotted {
			t.Errorf("%s: %q, %q, want %s", path, dir, problem, dotted)
		}
	}
	openFolderAs(t, srv, home, false, http.StatusBadRequest)
	if w := post(t, srv, openFolderPath, `{`, testToken); w.Code != http.StatusBadRequest {
		t.Errorf("a broken body answered %d", w.Code)
	}
}

// TestALinkedFolderIsTheFolderItLeadsTo: a link to the home folder is the home folder.
func TestALinkedFolderIsTheFolderItLeadsTo(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("making a link needs a privilege there")
	}
	srv, folder := folderGateway(t)
	home, _ := os.UserHomeDir()
	toHome, toFolder := filepath.Join(folder, "h"), filepath.Join(filepath.Dir(folder), "link")
	if err := errors.Join(os.Symlink(home, toHome), os.Symlink(folder, toFolder)); err != nil {
		t.Fatal(err)
	}
	openFolderAs(t, srv, toHome, false, http.StatusBadRequest)
	if got := openFolderAs(t, srv, toFolder, false, http.StatusCreated); got.Session.Workspace != folder {
		t.Fatalf("the link opened %q, want %q", got.Session.Workspace, folder)
	}
}

// TestOnlyTheBearerTokenOpensAFolder: a page may not use it to get around the disk setting, on this
// computer or on a connected one.
func TestOnlyTheBearerTokenOpensAFolder(t *testing.T) {
	srv, folder := folderGateway(t, func(o *Options) { o.WebUI = true })
	r := httptest.NewRequest(http.MethodPost, openFolderPath, strings.NewReader(`{"path":"`+filepath.ToSlash(folder)+`"}`))
	r.AddCookie(&http.Cookie{Name: webuiCookie, Value: cookieValue(testToken)})
	w := httptest.NewRecorder()
	srv.server.Handler.ServeHTTP(w, r)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("without the bearer token it answered %d", w.Code)
	}
	if got := peerPath(strings.TrimPrefix(openFolderPath, "/")); got != "" {
		t.Fatalf("the request is forwarded to another computer as %q", got)
	}
}

// TestAFullGatewayMakesRoomFromUnusedTerminals: a conversation nobody can see must not be what
// keeps the gateway full. The one unused the longest goes; one in use never does.
func TestAFullGatewayMakesRoomFromUnusedTerminals(t *testing.T) {
	srv, folder := folderGateway(t, func(o *Options) { o.MaxSessions = 3 })
	sub := func(name string) string {
		dir := filepath.Join(folder, name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	oldest := openFolderAs(t, srv, sub("a"), false, http.StatusCreated).Session.ID
	time.Sleep(2 * time.Millisecond)
	newer := openFolderAs(t, srv, sub("b"), false, http.StatusCreated).Session.ID
	third := openFolderAs(t, srv, sub("c"), false, http.StatusCreated).Session.ID
	if _, ok := srv.lookup(oldest); ok {
		t.Fatal("the longest unused conversation was kept")
	}
	if _, ok := srv.lookup(newer); !ok {
		t.Fatal("the newer one was closed instead")
	}
	say(t, srv, newer)
	say(t, srv, third)
	openFolderAs(t, srv, sub("d"), false, http.StatusConflict)
}

// TestAGatewayOfOneConversationOpensNoFolder: it says so with 501, as creating a session does.
func TestAGatewayOfOneConversationOpensNoFolder(t *testing.T) {
	srv, folder := folderGateway(t, func(o *Options) { o.NewService = nil })
	openFolderAs(t, srv, folder, false, http.StatusNotImplemented)
}

// TestTheClientOpensAFolder: the client's half, and what it says of a gateway without the route.
func TestTheClientOpensAFolder(t *testing.T) {
	srv, folder := folderGateway(t)
	c := NewClient(srv.BaseURL(), testToken)
	got, err := c.OpenFolder(context.Background(), folder, false)
	if err != nil || got.Session.Workspace != folder {
		t.Fatalf("OpenFolder = %+v, %v", got, err)
	}
	if c.Session() != DefaultSession {
		t.Fatal("opening a folder moved the client by itself")
	}
	// The interface reads the folder from the configuration, to remember an approval for it alone.
	inFolder := NewClientForSession(srv.BaseURL(), testToken, got.Session.ID)
	if ws := inFolder.Config().Agent.WorkspaceDir; ws != folder {
		t.Fatalf("the client says the session works in %q, want %q", ws, folder)
	}
	// The top bar names it, and follows the client to another conversation.
	if inFolder.Folder() != folder {
		t.Fatalf("Folder = %q, want %q", inFolder.Folder(), folder)
	}
	if err := inFolder.SwitchSession(context.Background(), DefaultSession); err != nil {
		t.Fatal(err)
	}
	if got := inFolder.Folder(); got == "" || got == folder {
		t.Fatalf("after switching, Folder = %q", got)
	}

	old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
	}))
	defer old.Close()
	if _, err := NewClient(old.URL, testToken).OpenFolder(context.Background(), folder, false); !errors.Is(err, ErrNoOpenFolder) {
		t.Fatalf("an older gateway gave %v", err)
	}
	// It cannot be asked where it works, and no folder is made up for it.
	if got := NewClient(old.URL, testToken).Folder(); got != "" {
		t.Fatalf("a gateway that did not say its folder: Folder = %q", got)
	}
}
