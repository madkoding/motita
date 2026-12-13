package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/madkoding/motita/internal/agent"
	"github.com/madkoding/motita/internal/config"
	"github.com/madkoding/motita/internal/llm"
	"github.com/madkoding/motita/internal/session"
)

// TestAPlanConversationSurvivesARestart: the summary, the pinned plan and the last turns come back
// in the session a restarted runner builds for the same conversation.
func TestAPlanConversationSurvivesARestart(t *testing.T) {
	cfg := config.Default()
	r := newContextRunner(t, cfg)
	r.SetContextID("conv-1")
	s := r.conversation(cfg, nil)
	s.Restore("the account", "1. a\n2. b\n3. c", true)
	r.saveCarry()

	// the same HOME, a new runner: what a restarted gateway builds
	again := NewAppRunner(nil, nil, cfg, nil, nil, r.Log)
	again.SetContextID("conv-1")
	again.RestoreTranscript([]agent.DialogueTurn{
		{Kind: "plan", User: "plan the trip", Agent: "1. a\n2. b\n3. c"},
		{Kind: agent.KindTask, User: "failed", Agent: ""},
		{Kind: agent.KindTask, User: "running", Agent: "…", Pending: true},
	})
	got := again.conversation(cfg, nil)
	sum, pin := got.Carried()
	if sum != "the account" || pin != "1. a\n2. b\n3. c" {
		t.Errorf("carried = %q %q", sum, pin)
	}
	if got.PinState() != session.PinProposed || again.PinnedPlanState() != session.PinProposed {
		t.Errorf("a proposed plan came back %q", got.PinState())
	}
	var users []string
	for _, m := range got.Messages() {
		if m.Role == "user" {
			users = append(users, m.Content)
		}
	}
	if strings.Join(users, "|") != "plan the trip" {
		t.Errorf("seeded turns = %v, want only the finished one", users)
	}

	// nothing to carry removes the file, so a dropped plan does not come back
	got.Restore("", "", false)
	again.saveCarry()
	if _, err := os.Stat(again.carryPath()); !os.IsNotExist(err) {
		t.Errorf("the empty carry was kept: %v", err)
	}
}

func TestSeedMessagesKeepsOnlyTheLastTurns(t *testing.T) {
	var turns []agent.DialogueTurn
	for i := 0; i < seedTurns+3; i++ {
		turns = append(turns, agent.DialogueTurn{User: "q", Agent: "a"})
	}
	if got := len(seedMessages(turns)); got != 2*seedTurns {
		t.Errorf("seeded %d messages, want %d", got, 2*seedTurns)
	}
}

// TestCarryIsSkippedWithoutAnArchiveOrASession: no archive, no session, no file; a broken file
// or one that cannot be written leaves the session as it was.
func TestCarryIsSkippedWithoutAnArchiveOrASession(t *testing.T) {
	off := config.Default()
	off.ContextMemory.Enabled = false
	r := newContextRunner(t, off)
	r.saveCarry()
	if r.carryPath() != "" {
		t.Error("a carry path without an archive")
	}
	r.conversation(off, nil)

	cfg := config.Default()
	on := newContextRunner(t, cfg)
	on.SetContextID("conv-2")
	on.saveCarry() // no session yet
	path := on.carryPath()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("a carry was written with no session: %v", err)
	}
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if sum, pin := on.conversation(cfg, nil).Carried(); sum != "" || pin != "" {
		t.Errorf("a broken file was read: %q %q", sum, pin)
	}
	// the path taken by a folder: the write fails and is only logged
	_ = os.Remove(path)
	if err := os.MkdirAll(filepath.Join(path, "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	on.session.Pin("1. a\n2. b\n3. c")
	on.saveCarry()
	on.Log = nil
	on.saveCarry()
}

// TestThePersonCanChangeAndDropThePlan: the plan read from disk before any turn, changed (which
// builds the session and keeps the change), and dropped.
func TestThePersonCanChangeAndDropThePlan(t *testing.T) {
	cfg := config.Default()
	r := newContextRunner(t, cfg)
	r.SetContextID("conv-3")
	if r.PinnedPlan() != "" {
		t.Error("a plan with nothing on disk")
	}
	if err := os.WriteFile(r.carryPath(), []byte(`{"pinned":"1. a\n2. b\n3. c"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := r.PinnedPlan(); got != "1. a\n2. b\n3. c" {
		t.Errorf("before a turn, read %q from disk", got)
	}
	r.SetPinnedPlan("1. x\n2. y\n3. z")
	if r.session == nil || r.PinnedPlan() != "1. x\n2. y\n3. z" {
		t.Errorf("the change was not kept: %q", r.PinnedPlan())
	}
	again := NewAppRunner(nil, nil, cfg, nil, nil, r.Log)
	again.SetContextID("conv-3")
	if got := again.PinnedPlan(); got != "1. x\n2. y\n3. z" {
		t.Errorf("the change was not on disk: %q", got)
	}
	r.SetPinnedPlan("  ")
	if r.PinnedPlan() != "" || again.PinnedPlan() != "" {
		t.Error("the plan was not dropped")
	}

	// a broken file reads as no plan, and so does a runner with no archive
	if err := os.WriteFile(again.carryPath(), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if again.PinnedPlan() != "" {
		t.Error("a broken file gave a plan")
	}
	off := config.Default()
	off.ContextMemory.Enabled = false
	if newContextRunner(t, off).PinnedPlan() != "" {
		t.Error("a plan without an archive")
	}
}

// TestAnApprovedPlanIsPinnedAndLetGoWhenDone: a go-ahead pins the plan it carries out as active,
// a task that passed lets it go, and a failed one or any other task keeps it.
func TestAnApprovedPlanIsPinnedAndLetGoWhenDone(t *testing.T) {
	cfg := config.Default()
	r := newContextRunner(t, cfg)
	r.SetContextID("conv-4")
	plan := "1. a\n2. b\n3. c"
	task := agent.FollowPlanTask("ok", plan)
	if r.releaseFollowedPlan(task, true) {
		t.Error("let go with no session")
	}
	r.pinFollowedPlan("just a task")
	if r.PinnedPlan() != "" {
		t.Error("a task that follows no plan pinned one")
	}
	r.conversation(cfg, nil).Propose(plan)
	if !strings.HasPrefix(r.briefPlan(), "(Proposed") {
		t.Errorf("a proposal reaches the task unframed: %q", r.briefPlan())
	}
	r.pinFollowedPlan(task)
	if r.PinnedPlanState() != session.PinActive || r.briefPlan() != plan {
		t.Errorf("the approved plan is %q %q", r.PinnedPlanState(), r.briefPlan())
	}
	if r.releaseFollowedPlan(task, false) || r.releaseFollowedPlan("other", true) || r.PinnedPlan() == "" {
		t.Error("a failed or unrelated task let the plan go")
	}
	if !r.releaseFollowedPlan(task, true) || r.PinnedPlan() != "" || r.PinnedPlanState() != "" {
		t.Errorf("the done plan was kept: %q", r.PinnedPlan())
	}
}

// TestThePlanStateIsReadFromDisk: before a session is built, the state comes from the file.
func TestThePlanStateIsReadFromDisk(t *testing.T) {
	cfg := config.Default()
	r := newContextRunner(t, cfg)
	r.SetContextID("conv-5")
	if r.PinnedPlanState() != "" {
		t.Error("a state with nothing on disk")
	}
	for raw, want := range map[string]string{
		`{"pinned":"1. a","proposed":true}`: session.PinProposed,
		`{"pinned":"1. a"}`:                 session.PinActive,
	} {
		if err := os.WriteFile(r.carryPath(), []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := r.PinnedPlanState(); got != want {
			t.Errorf("%s read as %q, want %q", raw, got, want)
		}
	}
}

// TestEditingThePlanKeepsTheSummariser: changing the pinned plan between turns asks for the session
// with no engine, and that left it without a summariser, so the next compaction failed with
// ErrNoSummariser (G11).
func TestEditingThePlanKeepsTheSummariser(t *testing.T) {
	cfg := config.Default()
	r := newContextRunner(t, cfg)
	r.SetContextID("conv-g11")
	engine := &llm.Client{}
	s := r.conversation(cfg, engine)
	r.SetPinnedPlan("1. x\n2. y\n3. z")
	if s.Summariser != engine {
		t.Errorf("the summariser after a plan edit = %v, want the turn's engine", s.Summariser)
	}
}
