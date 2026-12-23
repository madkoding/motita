package app

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/madkoding/motita/internal/gateway"
	"github.com/madkoding/motita/internal/sandbox"
)

// TestMain lets the test binary act as the sandbox's child process when it is
// invoked with the matching marker (the sandbox re-executes "its own
// executable", which in tests is this binary).
//
// For the suite itself it also installs a HOME of its own: the configuration defaults are
// computed from HOME, so a test that runs the real flow would otherwise write into the home of
// whoever runs the suite.
func TestMain(m *testing.M) {
	if sandbox.IsChildExecution(os.Args[1:]) {
		if err := sandbox.RunAsChild(os.Args[1:]); err != nil {
			fmt.Fprintf(os.Stderr, "app[tests]: %v\n", err)
			os.Exit(126)
		}
		return
	}
	// A home of its own for the suite. Installed here rather than per test because the defaults
	// are computed from HOME and every test that runs the real flow would otherwise write into
	// the home of whoever runs the suite.
	home, err := os.MkdirTemp("", "motita-app-home-")
	if err != nil {
		fmt.Fprintf(os.Stderr, "app[tests]: could not create a home: %v\n", err)
		os.Exit(1)
	}
	os.Setenv("HOME", home)
	// No gateway started by the suite asks the real release API: port 1 on the loopback refuses
	// at once, so an update check fails fast and offline, the same way on every machine.
	// Nor does one ask the machine's container runtime for orphan boxes: that would create its
	// storage inside the suite's home, and the sweep outlives the test that started the gateway.
	gateway.SweepBoxes = func(context.Context) int { return 0 }
	// Nor does one use the git logins of whoever runs the suite.
	forgeMachine = nil
	updateAPIURL = "http://127.0.0.1:1/releases/latest"
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}
