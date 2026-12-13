package agent

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/madkoding/motita/internal/config"
)

// TestSubtasksInheritTheParentsBrief: the brief is looked up once, for the request, and every
// subtask's analysis is given that same brief instead of a lookup of its own.
func TestSubtasksInheritTheParentsBrief(t *testing.T) {
	var analyses, briefed atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case requestText(r, "## ANALYSIS OF THE TASK"):
			if requestText(r, "PARENT-BRIEF") {
				briefed.Add(1)
			}
			split := analyses.Add(1) == 1
			fmt.Fprintf(w, `{"choices":[{"message":{"content":"{\"understandable\":true,\"summary\":\"s\",`+
				`\"success_criteria\":[],\"risks\":[],\"needs_subtasks\":%t}"}}]}`, split)
		case requestText(r, "## ACTION PLAN") && analyses.Load() == 1:
			fmt.Fprint(w, `{"choices":[{"message":{"content":"{\"plan\":[],\"subtasks\":[\"subtask A\",`+
				`\"subtask B\"],\"expected_result\":\"x\"}"}}]}`)
		case requestText(r, "## ACTION PLAN"):
			fmt.Fprint(w, `{"choices":[{"message":{"content":"{\"plan\":[],\"subtasks\":[]}"}}]}`)
		default:
			fmt.Fprint(w, `{"choices":[{"message":{"content":"{\"reasoning\":\"r\",\"actions\":[{\"kind\":`+
				`\"command\",\"command\":\"echo sub > sub.txt\"}],\"done\":true,\"final_action\":{\"command\":\"\"}}"}}]}`)
		}
	}))
	defer srv.Close()

	e := mount(t, srv, config.Anchor{Kind: "command", Command: "sh", Args: []string{"-c", "test -s sub.txt"},
		Timeout: 10 * time.Second}, func(c *config.Config) { c.Agent.SubtaskDepth = 1 })
	var lookups atomic.Int32
	e.agent.SetRecall(func(context.Context, string, int) (string, int) {
		lookups.Add(1)
		return "PARENT-BRIEF", 1
	})
	var result TaskResult
	e.agent.Observer = func(r TaskResult) { result = r }
	if err := e.agent.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if result.Subtasks != 2 || analyses.Load() != 3 {
		t.Fatalf("want a parent and two subtasks analysed: %+v, %d analyses", result, analyses.Load())
	}
	if n := lookups.Load(); n != 1 {
		t.Errorf("the brief was looked up %d times, want once for the whole turn", n)
	}
	if n := briefed.Load(); n != 3 {
		t.Errorf("%d analyses carried the brief, want all 3", n)
	}
}

// TestATopLevelTaskIgnoresAnInheritedBrief: only a subtask takes a brief from its context.
func TestATopLevelTaskIgnoresAnInheritedBrief(t *testing.T) {
	a := agentWith(t, false)
	ctx := withParentBrief(context.Background(), "INHERITED")
	if got := a.contextBrief(ctx, textTask("x"), 0); strings.Contains(got, "INHERITED") {
		t.Errorf("a top-level task used an inherited brief: %q", got)
	}
	if got := a.contextBrief(ctx, textTask("x"), 1); got != "INHERITED" {
		t.Errorf("a subtask did not inherit the brief: %q", got)
	}
}
