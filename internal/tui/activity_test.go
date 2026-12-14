package tui

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/madkoding/motita/internal/i18n"
)

// pinnedTUI is a TUI whose clock moves only when the test says.
func pinnedTUI(lang i18n.Lang) (*TUI, *time.Time) {
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	tui := &TUI{Lang: lang}
	tui.clock = func() time.Time { return now }
	return tui, &now
}

// TestTheSpinnerSaysWhatTheTurnIsDoing: the line beside the spinner follows the turn: what the
// action is for and its command, the phase, the approval it waits on, the answer being written.
func TestTheSpinnerSaysWhatTheTurnIsDoing(t *testing.T) {
	tui, _ := pinnedTUI(i18n.EN)
	tui.startActivity()
	steps := []struct{ line, want string }{
		{"", "working"},
		{"analysing the task...", "analysing the task..."},
		{"doing: Reading a file\nrunning: cat main.go", "Reading a file · cat main.go"},
		{"doing: Writing a file", "Writing a file"},
		{"running: go test ./...", "running go test ./..."},
		{"output (exit 1):\nFAIL", "running go test ./..."},
		{"[using tool: execute_command ls]", "using execute_command ls"},
		{"thinking: the test needs a fixture", "thinking"},
		{"asking you to approve: git push", "waiting for your approval"},
		{"assuming: the current folder", "assuming: the current folder"},
		{"plan ready: 3 steps", "plan ready: 3 steps"},
		{"something the gateway said", "plan ready: 3 steps"},
		{"live answer: Done", "writing the answer"},
		{"deciding the next step after: Reading a file", "deciding the next step after: Reading a file"},
	}
	for _, s := range steps {
		if s.line != "" {
			tui.noteActivity(s.line)
		}
		if got := tui.activityLabel(); got != s.want {
			t.Errorf("after %q the spinner says %q, want %q", s.line, got, s.want)
		}
	}
	if tui.act.actions != 4 || tui.act.edits != 1 || tui.act.failed != 1 {
		t.Errorf("counted %+v", tui.act)
	}
	tui.noteActivity("running: " + strings.Repeat("x", 80))
	if got := tui.activityLabel(); visibleLen(got) > len("running ")+activityWidth || !strings.HasSuffix(got, "…") {
		t.Errorf("a long command is cut: %q", got)
	}
	// In Spanish.
	tui.Lang = i18n.ES
	tui.noteActivity("doing: Reading a file\nrunning: cat main.go")
	if got := tui.activityLabel(); got != "Leyendo un archivo · cat main.go" {
		t.Errorf("es: %q", got)
	}
}

// TestATurnClosesWithWhatItDid: a turn that ran actions ends with one line: how it ended, how long
// it took, how many actions, file changes and failures. A turn with no action has no such line.
func TestATurnClosesWithWhatItDid(t *testing.T) {
	tui, now := pinnedTUI(i18n.EN)
	tui.startActivity()
	if got := tui.turnSummary(nil); got != "" {
		t.Errorf("a turn with no action has no summary, got %q", got)
	}
	tui.noteActivity("doing: Editing a file")
	*now = now.Add(42 * time.Second)
	if got := tui.turnSummary(nil); got != "√ done in 42s · 1 action · 1 file change" {
		t.Errorf("summary = %q", got)
	}
	for _, l := range []string{"running: go vet", "output (exit 2):", "doing: Changing files", "running: x",
		"output (exit 1):", "output (exit 0):"} {
		tui.noteActivity(l)
	}
	*now = now.Add(time.Minute)
	if got := tui.turnSummary(errors.New("boom")); got != "x failed after 1m42s · 4 actions · 2 file changes · 2 commands failed" {
		t.Errorf("summary = %q", got)
	}
	if got := tui.turnSummary(context.Canceled); !strings.HasPrefix(got, "- stopped after 1m42s") {
		t.Errorf("summary = %q", got)
	}
	tui.act.failed = 1
	tui.Lang = i18n.ES
	if got := tui.turnSummary(nil); got != "√ listo en 1m42s · 4 acciones · 2 cambios de archivo · 1 comando falló" {
		t.Errorf("es summary = %q", got)
	}
}

// TestATaskShowsItsActivityAndItsSummary: in task mode the phases are not written into the answer
// block, and the turn ends with its summary line under the answer.
func TestATaskShowsItsActivityAndItsSummary(t *testing.T) {
	runner := &fakeRunner{taskProgress: []string{"analysing the task...", "doing: Reading a file\nrunning: cat x",
		"output (exit 0):\nhi", "live answer: partial"}}
	tui := newFakeTUI("/t\nread x\n\nq\n", runner)
	tui.Width, tui.Height = 100, 40
	tui.Run(context.Background())
	text := transcript(tui)
	if strings.Contains(text, "analysing the task") || strings.Contains(text, "running: cat x") {
		t.Errorf("phases and commands must not be written into the answer:\n%s", text)
	}
	if !strings.Contains(text, "completed: mock result") || !strings.Contains(text, "done in") ||
		!strings.Contains(text, "1 action") {
		t.Errorf("the answer and its summary must be shown:\n%s", text)
	}
}
