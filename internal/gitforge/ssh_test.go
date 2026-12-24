package gitforge

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The agent's git runs with a HOME of its own, and the user's configuration names its key as
// `ssh -i ~/.ssh/work`, in a file a `~/` include brings in. Both homes are the user's.
func TestTheAgentsGitUsesTheUsersSSHCommand(t *testing.T) {
	skipOnWindows(t)
	home := userHome(t)
	seen := filepath.Join(t.TempDir(), "seen")
	mustScript(t, filepath.Join(home, "fake-ssh"), `echo "$HOME $*" >> '`+seen+`'; echo refused >&2; exit 7`)
	mustWrite(t, filepath.Join(home, ".gitconfig"), "[include]\n\tpath = ~/.gitconfig-work\n")
	mustWrite(t, filepath.Join(home, ".gitconfig-work"), "[core]\n\tsshCommand = ~/fake-ssh -i ~/.ssh/work\n")
	agentHome := t.TempDir()
	exe := filepath.Join(t.TempDir(), "motita")
	mustScript(t, exe, `shift; GOCOVERDIR='`+t.TempDir()+`' MOTITA_TEST_SSH="$*" exec '`+os.Args[0]+`' -test.run '^TestSSHProcess$'`)
	cmd := exec.Command("git", "ls-remote", "ssh://git@git.corp.io:2222/o/r.git")
	cmd.Dir = agentHome
	cmd.Env = append([]string{"PATH=" + os.Getenv("PATH"), "HOME=" + agentHome, "GIT_CONFIG_NOSYSTEM=1", "GIT_SSH_VARIANT=ssh"},
		GitEnv(exe, t.TempDir(), home)...)
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "refused") {
		t.Errorf("what ssh says must reach git's output: %v %s", err, out)
	}
	got, _ := os.ReadFile(seen)
	if want := home + " -i " + home + "/.ssh/work"; !strings.HasPrefix(string(got), want) || !strings.Contains(string(got), "-p 2222 git@git.corp.io") {
		t.Errorf("ssh ran as %q, want %q first", got, want)
	}
}

// TestSSHProcess is `motita git-ssh <arguments>` for the test above.
func TestSSHProcess(t *testing.T) {
	args := os.Getenv("MOTITA_TEST_SSH")
	if args == "" {
		t.Skip("run by TestTheAgentsGitUsesTheUsersSSHCommand")
	}
	os.Exit(RunSSH(context.Background(), strings.Fields(args), os.Stdin, os.Stdout, os.Stderr))
}

func TestRunSSHAnswersWithTheExitCode(t *testing.T) {
	skipOnWindows(t)
	userHome(t)
	t.Setenv("MOTITA_GIT_HOME", os.Getenv("HOME"))
	for line, want := range map[string]int{"true": 0, "exit 3;": 3, "kill -9 $$;": 255} {
		t.Setenv("MOTITA_GIT_GIT_SSH_COMMAND", line)
		var out bytes.Buffer
		if got := RunSSH(context.Background(), []string{"host"}, strings.NewReader(""), &out, &out); got != want {
			t.Errorf("%s: exit %d, want %d (%s)", line, got, want, &out)
		}
	}
	t.Setenv("PATH", t.TempDir())
	if got := RunSSH(context.Background(), nil, strings.NewReader(""), &bytes.Buffer{}, &bytes.Buffer{}); got != 255 {
		t.Errorf("with no shell to run it: exit %d", got)
	}
}

func TestUserSSHFollowsGitsOrder(t *testing.T) {
	configured := ""
	stubMachine(t, func(_ []string, _, name string, args ...string) (string, error) {
		if name+" "+strings.Join(args, " ") != "git config --get core.sshCommand" {
			t.Errorf("asked %s %q", name, args)
		}
		if configured == "" {
			return "", errors.New("exit status 1")
		}
		return configured + "\n", nil
	})
	ctx := context.Background()
	env := []string{"GIT_SSH=/opt/my ssh"}
	if got := userSSH(ctx, nil); got != "ssh" {
		t.Errorf("nothing set = %q", got)
	}
	if got := userSSH(ctx, env); got != "'/opt/my ssh'" {
		t.Errorf("GIT_SSH = %q", got)
	}
	configured = "ssh -i ~/k"
	if got := userSSH(ctx, env); got != configured {
		t.Errorf("core.sshCommand = %q", got)
	}
	if got := userSSH(ctx, append(env, "GIT_SSH_COMMAND=ssh -v")); got != "ssh -v" {
		t.Errorf("GIT_SSH_COMMAND = %q", got)
	}
	// motita run from motita's own shell inherits the variable that names it.
	if got := userSSH(ctx, []string{"GIT_SSH_COMMAND='/opt/motita' git-ssh"}); got != configured {
		t.Errorf("it would run itself for ever: %q", got)
	}
}

func TestHostOf(t *testing.T) {
	for raw, want := range map[string]string{"git@git.corp.io:o/r.git": "git.corp.io", "https://git.corp.io:8443/o/r": "git.corp.io:8443", "/srv/r.git": ""} {
		if got := HostOf(raw); got != want {
			t.Errorf("%s = %q, want %q", raw, got, want)
		}
	}
}
