package gitforge

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/madkoding/motita/internal/oauth"
)

// privateServer is a git server on this machine, of the kind its answers say, that knows one token.
// calls counts what it was asked.
func privateServer(t *testing.T, version map[string]http.HandlerFunc, token string) (addr string, calls *atomic.Int32) {
	t.Helper()
	calls = &atomic.Int32{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if h := version[r.URL.Path]; h != nil {
			h(w, r)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/user") && strings.HasSuffix(r.Header.Get("Authorization"), " "+token) {
			_, _ = w.Write([]byte(`{"login":"ana"}`))
			return
		}
		w.WriteHeader(http.StatusUnauthorized) // what a server that wants a login says to everything
	}))
	t.Cleanup(srv.Close)
	return srv.URL, calls
}

func says(status int, body string, header ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		if len(header) == 2 {
			w.Header().Set(header[0], header[1])
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}
}

func TestCustomAddresses(t *testing.T) {
	for in, want := range map[string]struct{ id, host, api, address string }{
		"git.corp:8443":                       {"gitea@git.corp_8443", "git.corp:8443", "https://git.corp:8443/api/v1", "git.corp:8443"},
		"https://git.corp:443/":               {"gitea@git.corp", "git.corp", "https://git.corp/api/v1", "git.corp"},
		"http://git.corp:80":                  {"gitea@git.corp_http", "git.corp", "http://git.corp/api/v1", "http://git.corp"},
		"http://ana:pw@10.0.0.5:3000/t/a.git": {"gitea@10.0.0.5_3000_http", "10.0.0.5:3000", "http://10.0.0.5:3000/api/v1", "http://10.0.0.5:3000"},
	} {
		s, err := Custom(KindGitea, in, nil)
		if err != nil || s.ID != want.id || s.Host != want.host || s.APIBase != want.api || s.Address() != want.address {
			t.Errorf("%s = %+v, %v", in, s, err)
		}
		// The ID is all that is kept on disk: it gives the same service back.
		_, rest, _ := strings.Cut(s.ID, "@")
		if back, err := Custom(KindGitea, addressOfID(rest), nil); err != nil || back != s {
			t.Errorf("%s came back as %+v, %v", s.ID, back, err)
		}
	}
}

// A server motita speaks no API with is connected with a user name and a password, which git gets
// back for that server and that scheme alone.
func TestAPlainServerSignsGitIn(t *testing.T) {
	s := Store{Dir: t.TempDir(), Env: noEnv}
	svc, err := Custom(KindGit, "http://10.0.0.5:3000", noEnv)
	if err != nil || svc.HasAPI() || svc.OAuthReady() || svc.Name != "10.0.0.5:3000" {
		t.Fatalf("%+v, %v", svc, err)
	}
	ctx := context.Background()
	if _, err := s.ConnectToken(ctx, svc, "pw", " "); err == nil {
		t.Error("a user name is needed")
	}
	if who, err := s.ConnectToken(ctx, svc, "pw", "ana"); err != nil || who != "ana" {
		t.Fatalf("who = %q, %v", who, err)
	}
	if got := ask(t, s, "get", "protocol=http\nhost=10.0.0.5:3000\n\n"); got != "username=ana\npassword=pw\n" {
		t.Errorf("git got %q", got)
	}
	for _, q := range []string{"protocol=https\nhost=10.0.0.5:3000\n\n", "protocol=http\nhost=10.0.0.5\n\n",
		"protocol=ssh\nhost=10.0.0.5:3000\n\n"} {
		if got := ask(t, s, "get", q); got != "" {
			t.Errorf("%q got %q", q, got)
		}
	}
	if _, err := s.Open(ctx, svc); err != ErrNoService {
		t.Errorf("Open = %v", err)
	}
	if got, r, err := s.ForRemote("http://10.0.0.5:3000/app.git"); err != ErrNoService || got.ID != svc.ID || r.Host != svc.Host {
		t.Errorf("ForRemote = %+v %+v %v", got, r, err)
	}
	if got, err := s.ForClone("http://10.0.0.5:3000/app.git"); err != nil || got.ID != svc.ID {
		t.Errorf("ForClone = %+v, %v", got, err)
	}
	if got, err := s.ForClone("http://git.corp/app.git"); err != nil || got.ID != "git@git.corp_http" {
		t.Errorf("ForClone = %+v, %v", got, err)
	}
}

// A login connected over https is never sent over http, and a port does not hide it.
func TestALoginStaysOnItsScheme(t *testing.T) {
	s := Store{Dir: t.TempDir(), Env: noEnv}
	corp, _ := Custom(KindGitLab, "git.corp", noEnv)
	if err := s.Save(corp, oauth.Token{AccessToken: "tok"}, "ana", false); err != nil {
		t.Fatal(err)
	}
	if got := ask(t, s, "get", "protocol=http\nhost=git.corp\n\n"); got != "" {
		t.Errorf("sent over http: %q", got)
	}
	if got := ask(t, s, "get", "protocol=https\nhost=git.corp:8443\n\n"); !strings.Contains(got, "password=tok") {
		t.Errorf("another port got %q", got)
	}
}

// Several logins for one server: the scheme decides first, then having an API.
func TestTheBestServiceOfAHost(t *testing.T) {
	s := Store{Dir: t.TempDir(), Env: noEnv}
	for _, c := range []struct {
		kind Kind
		addr string
	}{{KindGit, "git.corp:8443"}, {KindGitLab, "git.corp:8443"}, {KindGitea, "http://git.corp:8443"}} {
		svc, _ := Custom(c.kind, c.addr, noEnv)
		if err := s.Save(svc, oauth.Token{AccessToken: "tok"}, "ana", false); err != nil {
			t.Fatal(err)
		}
	}
	for raw, want := range map[string]string{
		"https://git.corp:8443/t/a":      "gitlab@git.corp_8443",
		"http://git.corp:8443/t/a":       "gitea@git.corp_8443_http",
		"ssh://git@git.corp:2222/t/a":    "gitlab@git.corp_8443",
		"git@git.corp:t/a.git":           "gitlab@git.corp_8443",
		"https://git.corp:9000/t/a":      "",
		"https://git.corp.evil:8443/t/a": "",
	} {
		if svc, _, _ := s.ForRemote(raw); svc.ID != want {
			t.Errorf("%s is on %q", raw, svc.ID)
		}
	}
}

func TestRecognize(t *testing.T) {
	gitlab := map[string]http.HandlerFunc{"/api/v4/version": says(401, `{"message":"401 Unauthorized"}`)}
	for name, c := range map[string]struct {
		version map[string]http.HandlerFunc
		token   string
		want    Kind
	}{
		"gitlab": {gitlab, "good", KindGitLab},
		"gitea":  {map[string]http.HandlerFunc{"/api/v1/version": says(200, `{"version":"1.22"}`)}, "good", KindGitea},
		"closed gitea": {map[string]http.HandlerFunc{
			"/api/v1/version": says(403, `{"message":"Only signed in user is allowed to call APIs."}`)}, "good", KindGitea},
		"github enterprise": {map[string]http.HandlerFunc{
			"/api/v3/meta": says(200, `{}`, "X-GitHub-Enterprise-Version", "3.14")}, "good", KindGitHub},
		"a password git takes and the API does not": {gitlab, "password", KindGit},
		"any other server":                          {nil, "good", KindGit},
		"no token":                                  {gitlab, "", KindGit},
	} {
		addr, _ := privateServer(t, c.version, "good")
		svc, _ := Custom(KindGit, addr, noEnv)
		if got := (Store{Env: noEnv}).Recognize(context.Background(), svc, c.token); got.Kind != c.want || got.Address() != addr {
			t.Errorf("%s: %+v", name, got)
		}
	}
	// A kind the user chose is not second-guessed, and a server that is not there is what they said.
	chosen, _ := Custom(KindGitea, "http://127.0.0.1:1", noEnv)
	if got := (Store{}).Recognize(context.Background(), chosen, "t"); got != chosen {
		t.Errorf("chosen = %+v", got)
	}
	gone, _ := Custom(KindGit, "http://127.0.0.1:1", noEnv)
	if got := (Store{}).Recognize(context.Background(), gone, "t"); got != gone {
		t.Errorf("gone = %+v", got)
	}
}

// A private server the computer's git signs in to needs no connecting: motita asks it what it is and
// uses the login git has. One git has no login for is never called.
func TestResolveAPrivateServerGitAlreadyUses(t *testing.T) {
	skipOnWindows(t)
	home := userHome(t)
	addr, calls := privateServer(t, map[string]http.HandlerFunc{"/api/v1/version": says(200, `{"version":"1"}`)}, "good")
	host := strings.TrimPrefix(addr, "http://")
	s := Store{Dir: t.TempDir(), Env: noEnv, Machine: NewMachine()}
	ctx := context.Background()

	if svc, r, err := s.Resolve(ctx, addr+"/team/app.git"); err != ErrNoService || svc.ID != "" || r.Host != host {
		t.Fatalf("no login: %+v %+v %v", svc, r, err)
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("a server with no login was asked %d times", n)
	}

	mustWrite(t, filepath.Join(home, ".git-credentials"),
		"http://ana:good@"+strings.Replace(host, ":", "%3a", 1)+"\n")
	s.Machine = NewMachine()
	for range 2 {
		svc, r, err := s.Resolve(ctx, addr+"/team/app.git")
		if err != nil || svc.Kind != KindGitea || r.Path != "team/app" {
			t.Fatalf("%+v %+v %v", svc, r, err)
		}
		api, err := s.Open(ctx, svc)
		if err != nil || api.Cred.AccessToken != "good" || api.Cred.Provider != "git-"+svc.ID {
			t.Fatalf("api = %+v, %v", api.Cred, err)
		}
	}
	if n := calls.Load(); n != 2 { // GitLab's question and Gitea's, once
		t.Errorf("the server was asked %d times", n)
	}
	// An address with no owner cannot be on an API, a known host is not asked and a plain one stays so.
	if _, _, err := s.Resolve(ctx, addr+"/app.git"); err != ErrNoService {
		t.Errorf("err = %v", err)
	}
	if svc, _, err := s.Resolve(ctx, "https://github.com/a/b"); err != nil || svc.ID != "github" {
		t.Errorf("%+v %v", svc, err)
	}

	other, _ := privateServer(t, nil, "good")
	mustWrite(t, filepath.Join(home, ".git-credentials"),
		"http://ana:good@"+strings.Replace(strings.TrimPrefix(other, "http://"), ":", "%3a", 1)+"\n")
	if _, _, err := s.Resolve(ctx, other+"/team/app.git"); err != ErrNoService {
		t.Errorf("err = %v", err)
	}
}

func TestMemoryForgets(t *testing.T) {
	var m memory[int]
	n := 0
	ask := func() (int, time.Duration) { n++; return n, time.Minute }
	now := time.Now()
	for _, c := range []struct {
		at   time.Time
		want int
	}{{now, 1}, {now.Add(time.Second), 1}, {now.Add(time.Hour), 2}} {
		if got := m.get("a", c.at, ask); got != c.want {
			t.Errorf("after %v: answer %d, want %d", c.at.Sub(now), got, c.want)
		}
	}
}

// The API of a server with a certificate of its own is reached the way git reaches it.
func TestTheAPITrustsWhatGitTrusts(t *testing.T) {
	skipOnWindows(t)
	for _, noSystem := range []bool{false, true} {
		home := userHome(t)
		t.Setenv("GIT_SSL_CAINFO", "")
		srv := httptest.NewTLSServer(says(200, `{"login":"ana"}`))
		defer srv.Close()
		svc, err := Custom(KindGitea, srv.URL, noEnv)
		if err != nil {
			t.Fatal(err)
		}
		if noSystem {
			real := systemCerts
			systemCerts = func() (*x509.CertPool, error) { return nil, errors.New("none") }
			defer func() { systemCerts = real }()
		}
		who := func() error {
			s := Store{Dir: t.TempDir(), Env: noEnv, Machine: NewMachine()}
			_, err := s.ConnectToken(context.Background(), svc, "tok", "")
			return err
		}
		if err := who(); err == nil || !strings.Contains(err.Error(), "certificate") {
			t.Fatalf("a certificate nobody vouches for: %v", err)
		}
		ca := filepath.Join(home, "ca.pem")
		mustWrite(t, ca, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})))
		mustWrite(t, filepath.Join(home, ".gitconfig"), "[http \""+srv.URL+"\"]\n\tsslCAInfo = ~/ca.pem\n")
		if err := who(); err != nil {
			t.Errorf("git's authority is not trusted: %v", err)
		}
		mustWrite(t, filepath.Join(home, ".gitconfig"), "")
		t.Setenv("GIT_SSL_CAINFO", ca)
		if err := who(); err != nil {
			t.Errorf("GIT_SSL_CAINFO is not honoured: %v", err)
		}
	}
}
