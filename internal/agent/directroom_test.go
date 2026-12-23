package agent

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/madkoding/motita/internal/config"
	"github.com/madkoding/motita/internal/llm"
)

// loud is n rounds that print bytes characters each.
func loud(n, bytes int) [][]llm.StreamChunk {
	turns := make([][]llm.StreamChunk, n)
	for i := range turns {
		command := fmt.Sprintf("echo round %d; head -c %d /dev/zero | tr '\\0' x", i, bytes)
		turns[i] = []llm.StreamChunk{call(fmt.Sprint("c", i), "shell", map[string]string{"command": command})}
	}
	return turns
}

// summarisedBy makes the runs of e summarise with a model that gives this answer, a status and a body,
// and returns what that model is asked.
func summarisedBy(t *testing.T, e *fixture, status int, account string) *[]string {
	t.Helper()
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		asked = append(asked, string(body))
		w.WriteHeader(status)
		fmt.Fprintf(w, `{"choices":[{"message":{"content":%q}}]}`, account)
	}))
	t.Cleanup(srv.Close)
	engine, err := llm.New(config.LLM{Provider: "openai", Model: "small", APIKey: "k", BaseURL: srv.URL}, nil)
	if err != nil {
		t.Fatal(err)
	}
	e.agent.SetRoleEngines(func(role string) *llm.Client {
		if role == config.TaskSummary {
			return engine
		}
		return nil
	})
	return &asked
}

// tooLong is a provider refusing the conversation for its length.
var tooLong = []llm.StreamChunk{{Event: llm.StreamError, Error: &llm.HTTPError{Code: 400,
	Body: `{"error":{"message":"prompt is too long: 210000 tokens > 200000 maximum"}}`}}}

// Each request of a run repeats the one before it to the letter, so the provider reads it from its
// cache: the outputs of older rounds were cut again on every round.
func TestDirectModeOnlyAddsToTheConversation(t *testing.T) {
	e, s := directAgent(t, loud(7, 2*roundDetailOutput)...)
	runDirect(e, "go")
	for i := 1; i < len(s.sent); i++ {
		if before := s.sent[i-1]; !reflect.DeepEqual(before, s.sent[i][:len(before)]) {
			t.Fatalf("request %d does not start with the one before it", i)
		}
	}
	if last := s.sent[7][len(s.sent[7])-1].Content; len(last) > roundDetailOutput+100 || len(last) < roundDetailOutput/2 {
		t.Errorf("an output of %d bytes", len(last))
	}
}

// Near the model's limit the older rounds become an account of them, once; the request stays as the
// person wrote it.
func TestDirectModeSummarisesNearTheLimit(t *testing.T) {
	e, s := directAgent(t, loud(6, 8000)...)
	e.agent.cfg.LLM.Session = config.Session{ContextWindow: 16000, Reserve: 1000, CompactAt: 0.7, KeepRecent: 2}
	summarisedBy(t, e, http.StatusOK, "the account of the older rounds")
	runDirect(e, "the request")
	short := 0
	for i, msgs := range s.sent {
		if i == 0 || len(msgs) >= len(s.sent[i-1]) {
			continue
		}
		short++
		if !strings.Contains(msgs[1].Content, "the account of the older rounds") || msgs[2].Content != "the request" ||
			!strings.Contains(msgs[len(msgs)-1].Content, fmt.Sprint("round ", i-1)) {
			t.Errorf("request %d: %.300v", i, msgs[1:])
		}
	}
	if short != 1 {
		t.Errorf("summarised %d times in %d requests", short, len(s.sent))
	}
}

// A conversation the provider refuses as too long is not the end of the run: it is summarised, or its
// long parts are cut when no summary can be had. Only one that nothing shortens ends it.
func TestDirectModeGoesOnFromATooLongConversation(t *testing.T) {
	for _, c := range []struct {
		name   string
		status int
		turns  [][]llm.StreamChunk
	}{
		{"summarised", http.StatusOK, append(loud(5, 9000), tooLong)},
		{"cut", http.StatusBadRequest, append(loud(5, 9000), tooLong)},
		{"refused again", http.StatusBadRequest, append(loud(5, 9000), tooLong, tooLong)},
	} {
		e, s := directAgent(t, c.turns...)
		summarisedBy(t, e, c.status, "the account")
		r := runDirect(e, "the request")
		if len(s.sent) < 7 {
			t.Fatalf("%s: %d requests: %s", c.name, len(s.sent), r.Reason)
		}
		size := func(msgs []llm.Message) (n int) {
			for _, m := range msgs {
				n += len(m.Content)
			}
			return n
		}
		if size(s.sent[6]) > size(s.sent[5])-20000 {
			t.Errorf("%s: %d bytes were refused and %d sent", c.name, size(s.sent[5]), size(s.sent[6]))
		}
		if gaveUp := strings.Contains(r.Reason, "too long"); gaveUp != (c.name == "refused again") {
			t.Errorf("%s: %s", c.name, r.Reason)
		}
	}
}

// The window comes from the configuration, then from the model; a model nobody has heard of is not
// taken for a tiny one.
func TestTheWindowOfADirectRun(t *testing.T) {
	e, _ := directAgent(t)
	for _, c := range []struct {
		model  string
		config int
		want   int
	}{{"gpt-4o", 5000, 5000}, {"gpt-4o", 0, 128000}, {"claude-opus-5-5", 0, 200000}, {"new-model", 0, directWindow}} {
		e.agent.cfg.LLM.Model, e.agent.cfg.LLM.Session.ContextWindow = c.model, c.config
		if got := e.agent.directTalk("").Window; got != c.want {
			t.Errorf("%s with %d: %d, want %d", c.model, c.config, got, c.want)
		}
	}
}
