package agent

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/madkoding/motita/internal/config"
	"github.com/madkoding/motita/internal/task"
)

// TestAMalformedAnalysisIsAskedForOnceMore: one reply that is not the JSON object no longer ends
// the turn with "I could not read the request"; the second reply, told what was wrong, is used.
func TestAMalformedAnalysisIsAskedForOnceMore(t *testing.T) {
	var analyses atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case requestText(r, "Your last reply could not be used"):
			analyses.Add(1)
			fmt.Fprint(w, `{"choices":[{"message":{"content":"{\"kind\":\"chat\",\"understandable\":true,`+
				`\"reply\":\"hello there\"}"}}]}`)
		case requestText(r, "## ANALYSIS OF THE TASK"):
			analyses.Add(1)
			fmt.Fprint(w, `{"choices":[{"message":{"content":"Sure! Here is my analysis of the task."}}]}`)
		default:
			fmt.Fprint(w, `{"choices":[{"message":{"content":"{}"}}]}`)
		}
	}))
	defer srv.Close()

	e := mount(t, srv, config.Anchor{Kind: "command", Command: "true", Timeout: 5 * time.Second}, nil)
	e.agent.Interactive = true
	var got TaskResult
	e.agent.SetObserver(func(tr TaskResult) { got = tr })
	_ = e.agent.Run(context.Background())
	if n := analyses.Load(); n != 2 {
		t.Fatalf("the analysis was asked %d times, want the first try and one more", n)
	}
	if got.NeedsInput || got.Reply != "hello there" {
		t.Errorf("the second analysis should be the one used: %+v", got)
	}
}

// TestAMalformedPlanIsAskedForOnceMore: a plan that is not the JSON object used to come back as an
// empty Plan, dropping its subtasks; it gets the same second try as the analysis.
func TestAMalformedPlanIsAskedForOnceMore(t *testing.T) {
	var plans atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		plans.Add(1)
		if requestText(r, "Your last reply could not be used") {
			fmt.Fprint(w, `{"choices":[{"message":{"content":"{\"plan\":[{\"step\":1,\"action\":\"a\"}],`+
				`\"subtasks\":[\"b\"]}"}}]}`)
			return
		}
		fmt.Fprint(w, `{"choices":[{"message":{"content":"Here is the plan, in prose."}}]}`)
	}))
	defer srv.Close()

	e := mount(t, srv, config.Anchor{Kind: "command", Command: "true", Timeout: 5 * time.Second}, nil)
	plan := e.agent.planPhase(context.Background(), task.Task{Description: "x"}, Analysis{}, 0)
	if n := plans.Load(); n != 2 {
		t.Fatalf("the plan was asked %d times, want the first try and one more", n)
	}
	if len(plan.Steps) != 1 || len(plan.Subtasks) != 1 {
		t.Errorf("the second plan should be the one used: %+v", plan)
	}
}

// TestAPlanStillMalformedIsEmpty: a second bad plan gives up with an empty plan.
func TestAPlanStillMalformedIsEmpty(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"choices":[{"message":{"content":"still prose"}}]}`)
	}))
	defer srv.Close()

	e := mount(t, srv, config.Anchor{Kind: "command", Command: "true", Timeout: 5 * time.Second}, nil)
	plan := e.agent.planPhase(context.Background(), task.Task{Description: "x"}, Analysis{}, 0)
	if len(plan.Steps)+len(plan.Subtasks) != 0 {
		t.Errorf("a plan that never parsed should be empty: %+v", plan)
	}
}
