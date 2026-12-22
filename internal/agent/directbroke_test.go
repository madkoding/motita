package agent

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/madkoding/motita/internal/config"
	"github.com/madkoding/motita/internal/task"
)

// brokenEngine is a direct agent on the real client, whose server drops the connection in the middle
// of the first drops replies and answers the ones after.
func brokenEngine(t *testing.T, drops int) (*fixture, *int) {
	t.Helper()
	asked := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked++
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"half an ans"}}]}`+"\n\n")
		w.(http.Flusher).Flush()
		if asked <= drops {
			panic(http.ErrAbortHandler)
		}
		fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"wer"},"finish_reason":"stop"}]}`+"\n\ndata: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)
	return mount(t, srv, config.Anchor{Kind: "auto"}, func(c *config.Config) { c.Agent.Direct = true }), &asked
}

// A connection that drops in the middle of a reply is asked again, without the half that arrived; one
// that keeps dropping ends the run.
func TestDirectModeAsksAgainForABrokenReply(t *testing.T) {
	e, asked := brokenEngine(t, 2)
	if r := runDirect(e, "say it"); !r.Pass || r.Reply != "half an answer" || *asked != 3 {
		t.Errorf("after %d requests: %+v", *asked, r)
	}
	e, asked = brokenEngine(t, 100)
	if r := runDirect(e, "say it"); r.Pass || *asked != directReconnects+1 ||
		!strings.Contains(r.Reason, "could not reach the reasoning engine") {
		t.Errorf("after %d requests: %+v", *asked, r)
	}
}

// A cancel during the wait ends it at once.
func TestDirectModeStopsWaitingWhenCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	e, asked := brokenEngine(t, 100)
	e.agent.cfg.LLM.BackoffInitial, e.agent.cfg.LLM.BackoffMax = time.Hour, time.Hour
	e.agent.Progress = func(format string, _ ...any) {
		if strings.HasPrefix(format, "the reply broke off") {
			cancel()
		}
	}
	if r := e.agent.processTask(ctx, task.Task{Description: "say it"}, 0); r.Reason != "the run was cancelled" ||
		*asked != 1 {
		t.Errorf("after %d requests: %+v", *asked, r)
	}
}
