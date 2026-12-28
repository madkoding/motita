package config

import (
	"os"
	"strings"
	"testing"
)

// agent.ultracode is off unless the file or the environment turns it on, and the settings write it
// in place.
func TestUltracode(t *testing.T) {
	t.Setenv("MOTITA_AGENT_ULTRACODE", "")
	path := diskFile(t, "agent:\n  max_retries: 2 # keep\n")
	if cfg, err := LoadWithoutKey(path); err != nil || cfg.Agent.Ultracode {
		t.Fatalf("default = %v, %v", cfg.Agent.Ultracode, err)
	}
	if err := (Tx{path}).SetUltracode(true); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(path)
	if want := "agent:\n  ultracode: true\n  max_retries: 2 # keep\n"; string(got) != want {
		t.Errorf("file = %q, want %q", got, want)
	}
	if cfg, err := LoadWithoutKey(path); err != nil || !cfg.Agent.Ultracode {
		t.Fatalf("after turning it on = %v, %v", cfg.Agent.Ultracode, err)
	}
	t.Setenv("MOTITA_AGENT_ULTRACODE", "true")
	if err := (Tx{path}).SetUltracode(false); err == nil || !strings.Contains(err.Error(), "MOTITA_AGENT_ULTRACODE") {
		t.Errorf("an overridden value must be refused: %v", err)
	}
}
