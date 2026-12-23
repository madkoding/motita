package gateway

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/madkoding/motita/internal/config"
)

// listingService is a session that can name its provider's models itself.
type listingService struct {
	*fakeService
	names []string
	err   error
}

func (s *listingService) ListModels(context.Context) ([]string, error) { return s.names, s.err }

// claude-code publishes no list over HTTP: the session is asked for it, and its failure is the
// provider's.
func TestTheModelListOfClaudeCodeComesFromTheSession(t *testing.T) {
	cfg := config.Default()
	cfg.LLM.Provider = "claude-code"
	svc := &listingService{fakeService: &fakeService{cfg: cfg}, names: []string{"sonnet", "haiku"}}
	srv := newTestServer(t, svc)
	path := sessionPath(srv, DefaultSession, "/model-list")
	if w := get(t, srv, path, testToken); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `["sonnet","haiku"]`) {
		t.Errorf("status %d, body %q", w.Code, w.Body.String())
	}
	svc.err = errors.New("signed out")
	if w := get(t, srv, path, testToken); w.Code != http.StatusBadGateway || !strings.Contains(w.Body.String(), "signed out") {
		t.Errorf("status %d, body %q", w.Code, w.Body.String())
	}
}

func TestClientListModels(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/sessions/"+DefaultSession+"/model-list" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`{"models":["a","b"]}`))
	}))
	c := NewClient(srv.URL, testToken)
	if got, err := c.ListModels(context.Background()); err != nil || strings.Join(got, ",") != "a,b" {
		t.Errorf("models %q, %v", got, err)
	}
	srv.Close()
	if _, err := c.ListModels(context.Background()); err == nil {
		t.Error("an unreachable gateway has no list")
	}
}

// The "always" of a question goes to the session the question came from, or to the client's own.
func TestClientAllowAllCommands(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got = append(got, r.URL.Path+" "+strings.TrimSpace(string(body)))
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	c := NewClient(srv.URL, testToken)
	for _, sid := range []string{"other", ""} {
		if err := c.AllowAllCommands(context.Background(), sid, sid == "other"); err != nil {
			t.Fatal(err)
		}
	}
	want := `/v1/sessions/other/auto-approve {"enabled":true}|/v1/sessions/` + DefaultSession +
		`/auto-approve {"enabled":false}`
	if strings.Join(got, "|") != want {
		t.Errorf("sent %q, want %q", got, want)
	}
}
