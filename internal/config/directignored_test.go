package config

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSettingsThatDirectModeIgnoresAreNamed: a prompt or a phase setting that changes nothing is said
// at load, and only when it was changed and direct mode is on.
func TestSettingsThatDirectModeIgnoresAreNamed(t *testing.T) {
	var log bytes.Buffer
	defer slog.SetDefault(slog.Default())
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	load := func(yaml string) string {
		log.Reset()
		path := filepath.Join(t.TempDir(), "motita.yaml")
		if err := os.WriteFile(path, []byte(yaml), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadWithoutKey(path); err != nil {
			t.Fatal(err)
		}
		return log.String()
	}
	set := "agent:\n  quick_plan: false\n  subtask_retries: 5\nprompts:\n  plan:\n    user: mine\n"
	got := load(set)
	for _, key := range []string{"agent.quick_plan", "agent.subtask_retries", "prompts"} {
		if !strings.Contains(got, key) {
			t.Errorf("the warning lacks %s: %q", key, got)
		}
	}
	if strings.Contains(got, "criteria_audit") {
		t.Errorf("a setting left alone was named: %q", got)
	}
	if got := load("agent:\n  max_retries: 3\n"); got != "" {
		t.Errorf("a setting direct mode reads was named: %q", got)
	}
	if got := load("prompts:\n  synthesize:\n    user: mine\n"); got != "" {
		t.Errorf("the prompt of the report was named: %q", got)
	}
	if got := load(strings.Replace(set, "agent:\n", "agent:\n  direct: false\n", 1)); got != "" {
		t.Errorf("the phased loop reads them all: %q", got)
	}
}
