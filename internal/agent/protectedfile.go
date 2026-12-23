package agent

import (
	"context"
	"errors"
	"fmt"

	"github.com/madkoding/motita/internal/policy"
	"github.com/madkoding/motita/internal/protect"
)

// mayWriteFile says whether a file action may write path, where rel (as the model named it) leads. The
// workspace is not the only boundary: a command that writes one of these files is refused by the kernel
// or put to the person, and a file action has no other way of knowing it.
//
//   - What the sandbox keeps from every command (motita's configuration, its logins, the keys) is
//     refused, wherever the workspace is.
//   - What says what git runs, and a file among the person's own keys outside the workspace, is a
//     question, as it is for a command.
func (a *Agent) mayWriteFile(ctx context.Context, kind, rel, path string) error {
	if a.sandbox != nil && !a.sandbox.Writable(path) {
		return fmt.Errorf("%s is kept from the agent, like it is from every command", rel)
	}
	var asked policy.Decision
	switch {
	case protect.GitControl(path):
		asked = policy.GitInternals(kind, rel)
	case protect.Secret(path) && !a.inWorkspace(path):
		asked = policy.Secrets(kind+" writes outside the working directory", rel)
	default:
		return nil
	}
	if !a.cfg.Agent.Policy.Enforce || a.approveAll() {
		return nil
	}
	plan := RequestPlan{Verdict: asked.Verdict, Rule: asked.Rule, Reason: asked.Reason}
	approved, err := a.approve(ctx, plan, kind+" "+rel)
	if err == nil && !approved {
		err = errors.New("the user declined to have " + rel + " written")
	}
	return err
}

// inWorkspace reports whether a resolved path is in the working directory.
func (a *Agent) inWorkspace(path string) bool {
	root, err := resolveExisting(a.policyDir())
	return err == nil && within(root, path)
}
