package sandbox

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/madkoding/motita/internal/execx"
)

// gitProject is a checkout on main that follows a remote, in the sandbox a session in it gets.
func gitProject(t *testing.T) (*Sandbox, string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh is not installed")
	}
	root := t.TempDir()
	work := filepath.Join(root, "work")
	script := `git init -q --bare -b main far.git && git init -q -b main work && cd work &&
		git config user.name t && git config user.email t@example.invalid &&
		git commit -q --allow-empty -m one && git remote add origin ../far.git && git push -q -u origin main`
	cmd := exec.Command("sh", "-c", script)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	s, err := New(Options{Dir: work, ConfineWrites: true, ToolsDir: filepath.Join(root, "tools")})
	if err != nil {
		t.Fatal(err)
	}
	return s, work
}

// shell runs a line in the sandbox and returns what it printed.
func shell(t *testing.T, s *Sandbox, line string, how execx.Request) string {
	t.Helper()
	how.Command, how.Args = "sh", []string{"-c", line}
	out, _, exit, err := s.Run(context.Background(), how)
	if err != nil || exit != 0 {
		t.Fatalf("%s: exit=%d err=%v\n%s", line, exit, err, out)
	}
	return out
}

// TestOrdinaryGitWorksWithoutApproval: what an agent does with git all day changes the repository's
// configuration on the way, and none of it is undone.
func TestOrdinaryGitWorksWithoutApproval(t *testing.T) {
	s, work := gitProject(t)
	for _, line := range []string{
		"echo a > a && git add a && git commit -q -m two",
		"git checkout -q -b feat/x --track origin/main && git status -sb",
		"git branch -q other && git branch -q -u origin/main other && git branch -q -m other renamed",
		"git config user.name me && git config branch.main.description text",
		"git remote add up https://example.invalid/r && git remote rename up upstream",
		"git stash list && git merge -q main && git rebase -q main && git tag v1",
		"git worktree add -q tree && git -C tree commit -q --allow-empty -m three && git worktree remove tree",
		"git init -q sub && git -C sub -c user.name=t -c user.email=t@t commit -q --allow-empty -m one",
		"git clone -q . copy && git -C copy log --oneline",
	} {
		if out := shell(t, s, line, execx.Request{}); strings.Contains(out, "undone") {
			t.Errorf("%s:\n%s", line, out)
		}
	}
	cmd := exec.Command("git", "rev-parse", "--abbrev-ref", "feat/x@{upstream}", "renamed@{upstream}")
	cmd.Dir = work
	if out, err := cmd.CombinedOutput(); err != nil || string(out) != "origin/main\norigin/main\n" {
		t.Errorf("the branches follow %q (%v)", out, err)
	}
}

// TestWhatGitRunsIsChangedOnlyWithApproval: a command nobody approved leaves the hooks and the
// configuration as they were and is told so; an approved one changes them.
func TestWhatGitRunsIsChangedOnlyWithApproval(t *testing.T) {
	s, work := gitProject(t)
	hook := filepath.Join(work, ".git", "hooks", "pre-push")
	line := "mkdir -p .git/hooks && echo text > .git/hooks/pre-push && git config core.pager cat; echo done"
	out := shell(t, s, line, execx.Request{})
	if !strings.HasPrefix(out, "done\nmotita: undone: ") || !strings.Contains(out, hook) {
		t.Errorf("the model is told %q", out)
	}
	config, err := os.ReadFile(filepath.Join(work, ".git", "config"))
	if _, there := os.Lstat(hook); there == nil || err != nil || strings.Contains(string(config), "pager") {
		t.Errorf("the hook or the setting stayed: %v %s", err, config)
	}
	if out := shell(t, s, `git config --file "$HOME/.gitconfig" core.pager cat`, execx.Request{}); !strings.Contains(out, "undone") {
		t.Errorf("the settings in the sandbox's home are git's too: %q", out)
	}

	for name, how := range map[string]execx.Request{"approved": {Approved: true}, "policy off": {Unconfined: true}} {
		if out := shell(t, s, line, how); out != "done\n" {
			t.Errorf("%s: %q", name, out)
		}
		if err := os.Remove(hook); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestTheNoteOfWhatWasUndoneIsShort(t *testing.T) {
	out := withUndone("text", strings.Fields("a b c d e f g"))
	if !strings.HasPrefix(out, "text\nmotita: undone: a, b, c, d, e and 2 more. ") {
		t.Errorf("%q", out)
	}
	if out := withUndone("text", nil); out != "text" {
		t.Errorf("%q", out)
	}
}
