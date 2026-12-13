package agent

import (
	"strings"
	"testing"
)

// stepReply is an execute reply that is not done and says which plan step it works on.
func stepReply(planStep int, commands ...string) string {
	actions := []map[string]string{}
	for _, c := range commands {
		actions = append(actions, map[string]string{"kind": "command", "description": "step", "command": c})
	}
	return mustJSON(map[string]any{"reasoning": "scripted", "actions": actions,
		"final_action": map[string]string{"command": ""}, "done": false, "step": planStep})
}

// anchorOf is the closing section of a round's prompt.
func anchorOf(t *testing.T, prompt string) string {
	t.Helper()
	i := strings.LastIndex(prompt, "## THIS ROUND")
	if i < 0 || i < strings.LastIndex(prompt, "## PREVIOUS ROUNDS") {
		t.Fatalf("the prompt does not close with the round's anchor:\n%s", prompt[max(0, len(prompt)-800):])
	}
	return prompt[i:]
}

// TestEveryRoundClosesWithTheTurnAnchor (G15): the prompt of every round ends, after the history,
// with the request, what done means and the plan step the run is on; the step a reply names is
// the one the next round is reminded of, and a step the plan does not have changes nothing.
func TestEveryRoundClosesWithTheTurnAnchor(t *testing.T) {
	s := &scriptServer{
		plan: func(string) string {
			return `{"plan":[{"step":1,"action":"read the code"},{"step":2,"action":"write the fix"},` +
				`{"step":3,"action":"run the tests"}],"subtasks":[]}`
		},
		execute: func(round int, _ string) string {
			switch round {
			case 1:
				return stepReply(2, "echo one")
			case 2:
				return stepReply(9, "echo two")
			default:
				return step(true)
			}
		},
	}
	_, _, _ = runScript(t, s, "exit 0", nil)
	if len(s.executes) < 3 {
		t.Fatalf("only %d rounds ran", len(s.executes))
	}
	first := anchorOf(t, s.executes[0])
	for _, want := range []string{"- Round: 1", "- Request: do the test task",
		"- Done means: it is done; it is checked", "- Plan step 1 of 3: read the code"} {
		if !strings.Contains(first, want) {
			t.Errorf("round 1 anchor lacks %q:\n%s", want, first)
		}
	}
	for i, want := range map[int]string{1: "- Plan step 2 of 3: write the fix", 2: "- Plan step 2 of 3: write the fix"} {
		if got := anchorOf(t, s.executes[i]); !strings.Contains(got, want) {
			t.Errorf("round %d anchor lacks %q:\n%s", i+1, want, got)
		}
	}
}

// TestTheTurnAnchorWithoutPlanOrCriteria: a run with no plan and no criteria is reminded of the
// request alone.
func TestTheTurnAnchorWithoutPlanOrCriteria(t *testing.T) {
	r := &taskRun{}
	r.t.Description = "fix\nthe   bug"
	r.analysis.SuccessCrit = []string{"  "}
	if got := r.turnAnchor(); got != "- Request: fix the bug\n" {
		t.Errorf("anchor = %q", got)
	}
	r.notePlanStep(0)
	if r.planStep != 0 {
		t.Error("a reply that names no step must not move it")
	}
}
