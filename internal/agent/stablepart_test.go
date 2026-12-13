package agent

import (
	"strings"
	"testing"

	"github.com/madkoding/motita/internal/config"
	"github.com/madkoding/motita/internal/template"
)

// TestTheRoundsMarkTheirStableStart: an execution round marks the instructions before the task as
// the part every run shares, which is most of the prompt, and everything before the history as the
// part every round of the run shares; other phases mark nothing, and a prefix that does not render
// to the start of the prompt is not marked.
func TestTheRoundsMarkTheirStableStart(t *testing.T) {
	vars := map[string]string{"tools": "TOOLS", "rules": "RULES", "desktop": "", "mcp": "MCP", "task": "the task",
		"workspace": "/w", "analysis": "", "plan": "", "dialogue": "", "recall": "", "project": "",
		"attempt": "3", "history": "H"}
	tpl := config.BaseExecuteTemplate.User
	user, _ := template.Render(tpl, vars)
	n, run := stablePart("execute", tpl, vars, user)
	if n == 0 || n > len(user) || user[n:] == "" {
		t.Fatalf("the round must mark a stable start shorter than the prompt: %d of %d", n, len(user))
	}
	if n < len(user)/2 {
		t.Errorf("the instructions are most of the prompt: only %d of %d bytes marked", n, len(user))
	}
	// G2: the MCP servers are part of what every run shares, and the round number comes after the
	// history, so only the history and the round are outside the run's stable start.
	if !strings.Contains(user[:n], "MCP") {
		t.Error("the MCP servers must be inside the stable start")
	}
	if run <= n || !strings.HasPrefix(user[run:], "H") || strings.Contains(user[:run], "Round: 3") {
		t.Errorf("the run's stable start must end at the history: %d (stable %d) %q", run, n, user[run:])
	}
	if s, r := stablePart("plan", tpl, vars, user); s != 0 || r != 0 {
		t.Error("the plan must not be marked")
	}
	if s, r := stablePart("execute", "{{tools}} x {{task}}", vars, "something else"); s != 0 || r != 0 {
		t.Error("a prefix that is not the start of the prompt must not be marked")
	}
}

// TestThePhasesThatRunOnceMarkTheirInstructions (G13): the analysis, the criteria audit and the
// synthesis mark the instructions they share with every run, which come before the task and the
// output, and nothing for the run.
func TestThePhasesThatRunOnceMarkTheirInstructions(t *testing.T) {
	vars := map[string]string{"rules": "RULES", "task": "THE-TASK", "output": "THE-OUTPUT", "criteria": "C",
		"validation": "V", "history": "", "recall": "", "workspace": "/w", "project": "", "attempt": "1",
		"max_attempts": "2"}
	for phase, tpl := range map[string]string{
		"analyze":    config.BaseAnalyzeTemplate.User,
		"audit":      config.BaseAuditTemplate.User,
		"synthesize": config.BaseSynthesizeTemplate.User,
	} {
		user, _ := template.Render(tpl, vars)
		n, run := stablePart(phase, tpl, vars, user)
		if n < len(user)/2 || run != 0 {
			t.Errorf("%s: %d of %d bytes marked (run %d): the instructions are most of it", phase, n, len(user), run)
		}
		if strings.Contains(user[:n], "THE-TASK") || strings.Contains(user[:n], "THE-OUTPUT") {
			t.Errorf("%s: the task or the output is inside the marked instructions", phase)
		}
	}
}
