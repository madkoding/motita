package tui

import (
	"context"
	"os"
	"testing"
)

// TestMain puts every test in this package under a HOME of its own.
//
// The configuration defaults are computed from HOME, so the wizard and every runner that writes
// state would otherwise write into the home of whoever runs the suite — the tests were leaving a
// real ~/.motita/motita.yaml and a workspace behind. A test must not touch the machine it
// runs on.
// realGitReady is gitReady before TestMain replaces it.
var realGitReady func(context.Context) bool

func TestMain(m *testing.M) {
	// The tests answer an approval window as soon as it opens; the pause it waits for has its own.
	confirmPause = 0
	home, err := os.MkdirTemp("", "motita-tui-home-")
	if err != nil {
		panic(err)
	}
	os.Setenv("HOME", home)
	// Nothing here depends on how git is set up on the computer that runs the suite.
	machineLogins = nil
	realGitReady = gitReady
	gitReady = func(context.Context) bool { return false }
	// The working directory as well, for the tests that write a configuration file by a relative
	// name: the repository must not collect them.
	wd, err := os.Getwd()
	if err == nil {
		scratch, err := os.MkdirTemp("", "motita-tui-wd-")
		if err == nil {
			os.Chdir(scratch)
			defer func() {
				os.Chdir(wd)
				os.RemoveAll(scratch)
			}()
		}
	}
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}
