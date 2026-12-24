package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/madkoding/motita/internal/policy"
	"github.com/madkoding/motita/internal/sandbox"
)

// TestFileActionsKeepWhatCommandsKeep: with the whole disk allowed, a file action neither writes
// motita's own files, which no command can, nor the person's keys and git's hooks without asking.
func TestFileActionsKeepWhatCommandsKeep(t *testing.T) {
	e := fileAgent(t)
	home := t.TempDir()
	box, err := sandbox.New(sandbox.Options{Dir: e.dir, FullDisk: true,
		HiddenPaths: []string{filepath.Join(home, "motita.yaml")}})
	if err != nil {
		t.Fatal(err)
	}
	e.agent.sandbox = box
	var asked []ApprovalRequest
	answer, failure := false, error(nil)
	e.agent.SetApprover(func(_ context.Context, req ApprovalRequest) (bool, error) {
		asked = append(asked, req)
		return answer, failure
	})
	write := func(path string) error {
		asked = nil
		_, err := e.agent.runActions(context.Background(), []Command{{Kind: "write_file", Command: path + "\nx"}}, "")
		return err
	}
	if err := write(filepath.Join(home, "motita.yaml")); err == nil || len(asked) != 0 {
		t.Errorf("motita's configuration is refused and not asked about: %v %v", err, asked)
	}
	hook := filepath.Join(".git", "hooks", "pre-push")
	key := filepath.Join(home, ".ssh", "config")
	for path, rule := range map[string]string{hook: policy.GitInternalsRule, key: policy.SecretsRule} {
		answer, failure = false, nil
		if err := write(path); err == nil || !strings.Contains(err.Error(), "declined") || len(asked) != 1 ||
			asked[0].Rule != rule || asked[0].Command != "write_file "+path {
			t.Errorf("%s: err=%v asked=%+v", path, err, asked)
		}
		failure = errors.New("nobody there")
		if err := write(path); err == nil || !strings.Contains(err.Error(), "nobody there") {
			t.Errorf("%s: %v", path, err)
		}
		answer, failure = true, nil
		if err := write(path); err != nil {
			t.Errorf("%s: a yes writes it: %v", path, err)
		}
	}
	answer = false
	if err := write(".ssh/config"); err != nil || len(asked) != 0 {
		t.Errorf("a folder of the project with that name is the project's: %v %v", err, asked)
	}
	e.agent.SetApproveAllSource(func() bool { return true })
	if err := write(hook); err != nil || len(asked) != 0 {
		t.Errorf("every command was allowed beforehand: %v %v", err, asked)
	}
	if _, err := os.Stat(filepath.Join(home, "motita.yaml")); err == nil {
		t.Error("the refused file is there")
	}
}

// TestAllowingEveryCommandAllowsTheGitOnes: a line that names one of git's files runs as an approved
// one when the person allowed them all, so the sandbox does not undo it, and so does one that needs a
// git host.
func TestAllowingEveryCommandAllowsTheGitOnes(t *testing.T) {
	e := fileAgent(t)
	e.agent.SetApproveAllSource(func() bool { return true })
	for line, want := range map[string]bool{"mkdir x && echo x > .git/hooks/pre-push": true, "mkdir x": false,
		// Without the network and the user's keys these only fail.
		"git push origin main": true, "git fetch": true, `git commit -m "fix: x"`: false} {
		if plan := e.agent.planRequest(line); plan.Verdict != policy.Allow || plan.Request.Approved != want {
			t.Errorf("%q: %+v", line, plan)
		}
	}
}
