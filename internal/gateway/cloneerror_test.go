package gateway

import (
	"errors"
	"io"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/madkoding/motita/internal/gitforge"
)

// Each failure the person can put right says which it is, about which server, and with what command.
func TestCloneErrorsSayWhatToDo(t *testing.T) {
	srv, _ := gitServer(t)
	for _, c := range []struct{ url, git, code, host, command string }{
		{"https://git.corp:8443/a.git", "fatal: Authentication failed", errGitAuthRequired, "git.corp:8443", ""},
		{"http://10.0.0.5:3000/a.git", "fatal: could not read Username", errGitAuthRequired, "http://10.0.0.5:3000", ""},
		{"git@git.corp:a.git", "git@git.corp: Permission denied (publickey,password).", errGitSSHKey, "git.corp", ""},
		{"ssh://git@git.corp:2222/a.git", "Host key verification failed.", errGitHostKey, "git.corp", "ssh -p 2222 git@git.corp"},
		{"git@git.corp:a.git", "Host key verification failed.", errGitHostKey, "git.corp", "ssh git@git.corp"},
		{"ssh://git.corp/a.git", "Host key verification failed.", errGitHostKey, "git.corp", "ssh git.corp"},
		{"$(id)@git.corp:a.git", "Host key verification failed.", errGitHostKey, "git.corp", "ssh user@host"},
		{"ssh://git@git.corp:2222/a.git",
			"WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED!\nHost key verification failed.",
			errGitHostKeyChanged, "git.corp", "ssh-keygen -R '[git.corp]:2222'"},
		{"git@git.corp:a.git", "Remote host identification has changed", errGitHostKeyChanged, "git.corp", "ssh-keygen -R git.corp"},
		{"https://git.corp/a.git", "SSL certificate problem: self-signed certificate", errGitCertificate, "git.corp",
			"git config --global http.https://git.corp/.sslCAInfo /path/to/ca.pem"},
	} {
		w := httptest.NewRecorder()
		srv.writeCloneError(w, c.url, errors.New(c.git))
		m := decode(t, w)
		command, _ := m["command"].(string)
		if w.Code != http.StatusConflict || m["code"] != c.code || m["host"] != c.host || command != c.command || m["error"] == "" {
			t.Errorf("%s, %q: %d %s", c.url, c.git, w.Code, w.Body.String())
		}
		if kind := m["kind"]; (c.code == errGitAuthRequired) != (kind == "git") {
			t.Errorf("%s: kind %v", c.url, kind)
		}
	}
	// A folder git may not read has no server to connect.
	w := httptest.NewRecorder()
	srv.writeCloneError(w, "/srv/a.git", errors.New("fatal: could not read Username"))
	if m := decode(t, w); m["code"] != errGitAuthRequired || m["kind"] != nil || m["service"] != nil {
		t.Errorf("%s", w.Body.String())
	}
}

// privateGit is a git server at an address of its own that wants the login ana / secret, with the
// repository app.git in its root.
func privateGit(t *testing.T) string {
	t.Helper()
	path, err := exec.Command("git", "--exec-path").Output()
	backend := filepath.Join(strings.TrimSpace(string(path)), "git-http-backend")
	if _, serr := os.Stat(backend); err != nil || serr != nil || runtime.GOOS == "windows" {
		t.Skip("this git cannot serve repositories")
	}
	root := t.TempDir()
	mustRun(t, "git", "clone", "-q", "--bare", sourceRepo(t), filepath.Join(root, "app.git"))
	h := &cgi.Handler{Path: backend, Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1"}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, pass, _ := r.BasicAuth(); user != "ana" || pass != "secret" {
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// A private repository on a server nobody told motita about: the refusal names the server, a user name
// and a password connect it, and the same request then clones.
func TestAPrivateRepositoryOnAnyServerIsCloned(t *testing.T) {
	addr := privateGit(t)
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	exe := filepath.Join(t.TempDir(), "motita")
	script := "#!/bin/sh\nGOCOVERDIR='" + t.TempDir() + "' MOTITA_TEST_CREDENTIAL=\"$2\" exec '" + os.Args[0] +
		"' -test.run '^TestCredentialHelperProcess$'\n"
	if err := os.WriteFile(exe, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	srv := newTestServer(t, &fakeService{}, func(o *Options) { o.ExePath, o.GitAuthDir = exe, t.TempDir() })
	withProjectsAndFake(t, srv, t.TempDir())
	create := `{"title":"app","dir":"app","git_url":"` + addr + `/app.git"}`

	w := postJSON(t, srv, "/v1/projects", testToken, create)
	m := decode(t, w)
	if w.Code != http.StatusConflict || m["code"] != errGitAuthRequired || m["kind"] != "git" || m["host"] != addr {
		t.Fatalf("no login: %d %s", w.Code, w.Body.String())
	}
	if w = postJSON(t, srv, "/v1/git/connect", testToken,
		`{"kind":"git","host":"`+addr+`","username":"ana","token":"secret"}`); w.Code != http.StatusOK {
		t.Fatalf("connect: %d %s", w.Code, w.Body.String())
	}
	id, _ := decode(t, w)["service"].(string)
	if w = postJSON(t, srv, "/v1/projects", testToken, create); w.Code != http.StatusCreated {
		t.Fatalf("connected: %d %s", w.Code, w.Body.String())
	}
	// The list shows it by its address, with nothing to set up, and it has no repositories to offer.
	list := get(t, srv, "/v1/git/accounts", testToken).Body.String()
	if !strings.Contains(list, `"host":"`+addr+`"`) || strings.Contains(list, "MOTITA_GIT_CLIENT_ID") {
		t.Errorf("accounts: %s", list)
	}
	if w = get(t, srv, "/v1/git/repos?service="+id, testToken); w.Code != http.StatusOK ||
		!strings.Contains(w.Body.String(), `"repos":[]`) {
		t.Errorf("repos: %d %s", w.Code, w.Body.String())
	}
}

// TestCredentialHelperProcess is `motita git-credential <action>` for the test above.
func TestCredentialHelperProcess(t *testing.T) {
	action := os.Getenv("MOTITA_TEST_CREDENTIAL")
	if action == "" {
		t.Skip("only run by git")
	}
	gitforge.Store{Dir: os.Getenv("MOTITA_AUTH_DIR")}.RunHelper(t.Context(), action, os.Stdin, os.Stdout)
	_, _ = io.Copy(io.Discard, os.Stdin)
	os.Exit(0)
}
