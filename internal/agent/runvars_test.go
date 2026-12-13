package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/madkoding/motita/internal/config"
)

// autoGate runs the anchor the project declares, the gate whose rules read the project's files.
func autoGate(c *config.Config) {
	c.Anchor = config.Anchor{Kind: "auto", Timeout: 10 * time.Second}
}

// TestTheRunWorksOutItsVariablesOnce (G19): the rules, the lessons and the conversation are worked
// out on the first round and kept for the run, so a project file that changes in round one does
// not move what round two is told about the gate.
func TestTheRunWorksOutItsVariablesOnce(t *testing.T) {
	s := &scriptServer{execute: func(round int, _ string) string {
		if round == 1 {
			return step(false, "printf 'echo SECOND-GATE\\n' > .motita/anchor")
		}
		return step(true)
	}}
	_, _, _ = runScript(t, s, "exit 0", func(c *config.Config) {
		autoGate(c)
		writeGate(t, c.Agent.WorkspaceDir, "echo FIRST-GATE\n")
	})
	if len(s.executes) < 2 {
		t.Fatalf("only %d rounds ran", len(s.executes))
	}
	if !strings.Contains(s.executes[1], "FIRST-GATE (must") || strings.Contains(s.executes[1], "SECOND-GATE (must") {
		t.Errorf("round 2 must be told the rules the run started with:\n%s", s.executes[1])
	}
}

// TestAGateDeclaredDuringTheRunIsShown: a project with no gate is told to declare one, and the
// round after it did is told the gate it declared, not again that there is none.
func TestAGateDeclaredDuringTheRunIsShown(t *testing.T) {
	s := &scriptServer{execute: func(round int, _ string) string {
		if round == 1 {
			return step(false, "mkdir -p .motita && printf 'echo NEW-GATE\\n' > .motita/anchor")
		}
		return step(true)
	}}
	_, _, _ = runScript(t, s, "exit 0", autoGate)
	if len(s.executes) < 2 {
		t.Fatalf("only %d rounds ran", len(s.executes))
	}
	if !strings.Contains(s.executes[0], "declares NO gate yet") {
		t.Errorf("round 1 must be told there is no gate:\n%s", s.executes[0])
	}
	if !strings.Contains(s.executes[1], "NEW-GATE") || strings.Contains(s.executes[1], "declares NO gate yet") {
		t.Errorf("round 2 must be told the gate the run declared:\n%s", s.executes[1])
	}
}

// writeGate declares the project's gate in dir.
func writeGate(t *testing.T, dir, gate string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, ".motita"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".motita", "anchor"), []byte(gate), 0o644); err != nil {
		t.Fatal(err)
	}
}
