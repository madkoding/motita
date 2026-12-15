package agent

import (
	"fmt"
	"os"
	"testing"

	"github.com/madkoding/motita/internal/config"
	"github.com/madkoding/motita/internal/logx"
	"github.com/madkoding/motita/internal/sandbox"
)

// TestMain lets the test binary act as the sandbox's child process when it is
// invoked with the matching marker. Without this, the sandbox would re-execute
// the test binary, which would launch the whole suite again.
func TestMain(m *testing.M) {
	if sandbox.IsChildExecution(os.Args[1:]) {
		if err := sandbox.RunAsChild(os.Args[1:]); err != nil {
			fmt.Fprintf(os.Stderr, "agent[tests]: %v\n", err)
			os.Exit(126)
		}
		return
	}
	l, _ := logx.New(logx.Options{Level: logx.Error, Console: false})
	logx.Install(l)
	// The suite measures the policy as Linux with Landlock applies it, whatever kernel runs the
	// tests; what changes without confinement has its own tests (unconfined_test.go).
	confinementAvailable = func() bool { return true }
	noNewPrivs = func() bool { return false }
	os.Exit(m.Run())
}

// phasedDefault is config.Default() for a test of the phased loop: direct mode is the default, and
// these tests drive the analysis, the JSON rounds and the synthesis with a scripted model.
func phasedDefault() config.Config {
	c := config.Default()
	c.Agent.Direct = false
	return c
}
