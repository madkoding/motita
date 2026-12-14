package gateway

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/madkoding/motita/internal/agent"
)

// TestAYesToALocalLineAnswersTheSameLineLater: `go test ./...` asked about where nothing confines
// it is asked once in a session, not at every turn, and the run says so; `go test ./... -run X`
// runs the same tool and verb and is not asked either. A push said yes to is asked again, and so
// is another verb of the same tool.
func TestAYesToALocalLineAnswersTheSameLineLater(t *testing.T) {
	var answers []bool
	svc := &fakeService{}
	asks := []agent.ApprovalRequest{
		{Command: "go test ./...", Rule: "unconfined-run"},
		{Command: "git push", Rule: "external-effect"},
		{Command: "go test ./...", Rule: "unconfined-run"},
		{Command: "go test ./... -run X", Rule: "unconfined-run"},
		{Command: "go vet ./...", Rule: "unconfined-run"},
		{Command: "git push", Rule: "external-effect"},
		{Command: "x", Rule: agent.BatchRule, Batch: []agent.BatchItem{
			{Command: "go test ./...", Rule: "unconfined-run"}, {Command: "git push", Rule: "external-effect"}}},
	}
	svc.task = func(ctx context.Context, _ string, _ func(string, ...any)) (string, error) {
		for _, req := range asks {
			req.Reason = "r"
			ok, err := svc.approver(ctx, req)
			if err != nil {
				return "", err
			}
			answers = append(answers, ok)
		}
		return "ran", nil
	}
	srv := newTestServer(t, svc)
	br := startTask(t, srv)
	var said []string
	for _, want := range []string{"go test ./...", "git push", "go vet ./...", "git push", "x"} {
		before, ask := eventsUntilApproval(t, br)
		for _, e := range before {
			if e.Event == EventProgress && strings.Contains(e.Data, "already approved in this session") {
				said = append(said, e.Data)
			}
		}
		if ask.Command != want {
			t.Fatalf("asked about %q, want %q", ask.Command, want)
		}
		post(t, srv, sessionPath(srv, DefaultSession, "/runs/approval"),
			fmt.Sprintf(`{"id":%q,"approve":true}`, ask.ID), testToken)
	}
	readEvents(t, br)
	if len(said) != 2 || !strings.Contains(said[0], "go test ./...") || !strings.Contains(said[1], "-run X") {
		t.Errorf("said = %v", said)
	}
	if !slices.Equal(answers, []bool{true, true, true, true, true, true, true}) {
		t.Errorf("answers = %v", answers)
	}
}

// TestARefusedLineIsNotRemembered: a no keeps nothing, and an empty question is never answered
// by the memory.
func TestARefusedLineIsNotRemembered(t *testing.T) {
	c := &conversation{}
	c.rememberLines([]agent.BatchItem{{Command: "go build", Rule: "external-effect"}})
	if c.linesApproved([]agent.BatchItem{{Command: "go build", Rule: "external-effect"}}) || c.linesApproved(nil) {
		t.Error("an unrepeatable rule or an empty question must not be answered")
	}
	c.rememberLines([]agent.BatchItem{{Command: "go build", Rule: "shell"}})
	if !c.linesApproved([]agent.BatchItem{{Command: "go build", Rule: "shell"}}) {
		t.Error("the same line under a repeatable rule must be answered")
	}
}
