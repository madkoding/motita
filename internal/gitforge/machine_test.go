package gitforge

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/madkoding/motita/internal/oauth"
)

// userHome is a home whose git keeps a login of github.com in git's own credential store, and the
// process environment that goes with it: none of the test machine's configuration.
func userHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	mustWrite(t, filepath.Join(home, ".gitconfig"), "[credential]\n\thelper = store\n")
	mustWrite(t, filepath.Join(home, ".git-credentials"), "https://ana:ghp_mine@github.com\n")
	for _, k := range append([]string{"SSH_AUTH_SOCK", "GIT_CONFIG_GLOBAL", "GIT_CONFIG_COUNT"}, machineVars...) {
		t.Setenv(k, "")
		_ = os.Unsetenv(k)
	}
	t.Setenv("HOME", home)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("PATH", gitOnly(t))
	return home
}

// gitOnly is a PATH with git and the system's shell tools but no gh: a developer's own would answer.
func gitOnly(t *testing.T) string {
	t.Helper()
	bin := t.TempDir()
	mustScript(t, filepath.Join(bin, "gh"), "exit 1")
	return bin + string(os.PathListSeparator) + os.Getenv("PATH")
}

func mustWrite(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func mustScript(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func skipOnWindows(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the stand-ins are shell scripts")
	}
}

// A host nobody connected in motita opens with the login the computer's git already has, and
// nothing of it is written down.
func TestAHostOpensWithTheComputersOwnLogin(t *testing.T) {
	skipOnWindows(t)
	userHome(t)
	s := Store{Dir: t.TempDir(), Env: noEnv, Machine: NewMachine()}
	api, err := s.Open(context.Background(), ghService())
	if err != nil || api.Cred.AccessToken != "ghp_mine" || api.Cred.Username != "ana" || api.Cred.Basic {
		t.Fatalf("api = %+v, %v", api.Cred, err)
	}
	if files, _ := os.ReadDir(s.Dir); len(files) != 0 {
		t.Errorf("the login was stored: %v", files)
	}
	if _, err := s.Open(context.Background(), Defaults(noEnv)[1]); !IsNotConnected(err) {
		t.Errorf("a host git has no login for: %v", err)
	}
	// The one connected in motita wins.
	_ = s.Save(ghService(), oauth.Token{AccessToken: "gho_connected"}, "octo", false)
	if c, _ := s.Credential(context.Background(), ghService()); c.AccessToken != "gho_connected" {
		t.Errorf("credential = %+v", c)
	}
}

func TestMachineAccounts(t *testing.T) {
	skipOnWindows(t)
	userHome(t)
	s := Store{Dir: t.TempDir(), Env: noEnv}
	for _, a := range s.MachineAccounts(context.Background()) {
		if a.Machine {
			t.Errorf("without a Machine nobody is asked: %+v", a)
		}
	}
	s.Machine = NewMachine()
	_ = s.Save(Defaults(noEnv)[1], oauth.Token{AccessToken: "t"}, "lab", false)
	got := s.MachineAccounts(context.Background())
	if a := got[0]; !a.Machine || a.Connected || a.Username != "ana" {
		t.Errorf("github = %+v", a)
	}
	if a := got[1]; a.Machine || !a.Connected || a.Username != "lab" {
		t.Errorf("gitlab = %+v", a)
	}
	if a := got[2]; a.Machine || a.Connected {
		t.Errorf("bitbucket = %+v", a)
	}
}

// With SSH remotes git keeps no password; gh has the token.
func TestGitHubFallsBackToTheGhLogin(t *testing.T) {
	var asked []string
	stubMachine(t, func(_ []string, stdin, name string, args ...string) (string, error) {
		asked = append(asked, name+" "+strings.Join(args, " ")+" "+strings.ReplaceAll(stdin, "\n", ";"))
		if name == "gh" {
			return "gho_cli\n", nil
		}
		return "", errors.New("exit status 128")
	})
	m := NewMachine()
	c, err := m.Login(context.Background(), ghService())
	if err != nil || c.AccessToken != "gho_cli" {
		t.Fatalf("login = %+v, %v", c, err)
	}
	want := []string{"git credential fill protocol=https;host=github.com;;", "gh auth token --hostname github.com "}
	if !slices.Equal(asked, want) {
		t.Errorf("asked %q", asked)
	}
	if _, err := m.Login(context.Background(), Defaults(noEnv)[1]); !IsNotConnected(err) || len(asked) != 3 {
		t.Errorf("gitlab must not ask gh: %v %q", err, asked)
	}
}

func stubMachine(t *testing.T, f func(env []string, stdin, name string, args ...string) (string, error)) {
	t.Helper()
	prev := runMachine
	t.Cleanup(func() { runMachine = prev })
	runMachine = func(_ context.Context, env []string, stdin, name string, args ...string) (string, error) {
		return f(env, stdin, name, args...)
	}
}

func TestTheAnswerIsKeptForAWhile(t *testing.T) {
	calls := 0
	stubMachine(t, func([]string, string, string, ...string) (string, error) {
		calls++
		return "username=u\r\npassword=p\r\n", nil
	})
	m := NewMachine()
	now := time.Now()
	m.now = func() time.Time { return now }
	bb := Defaults(noEnv)[2]
	for range 3 {
		if c, _ := m.Login(context.Background(), bb); c.AccessToken != "p" || c.Username != "u" || !c.Basic {
			t.Fatalf("login = %+v", c)
		}
	}
	now = now.Add(machineFresh + time.Second)
	_, _ = m.Login(context.Background(), bb)
	if calls != 2 {
		t.Errorf("asked %d times, want 2", calls)
	}
	// An answer cut short by the caller going away says nothing about the login.
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	_, _ = m.Login(gone, ghService())
	_, _ = m.Login(context.Background(), ghService())
	if calls != 4 {
		t.Errorf("asked %d times, want 4", calls)
	}
}

// The agent's git runs with a HOME of its own. Its credential helper, motita, answers with what the
// user's own helper has, and the login that worked is not written into the agent's home, where any
// later command could read it.
func TestTheAgentsGitUsesTheUsersHelper(t *testing.T) {
	skipOnWindows(t)
	home := userHome(t)
	agentHome := t.TempDir()
	// The test binary stands in for motita, through a script that runs it again.
	exe := filepath.Join(t.TempDir(), "motita")
	mustScript(t, exe, `GOCOVERDIR='`+t.TempDir()+`' MOTITA_TEST_HELPER="$2" exec '`+os.Args[0]+`' -test.run '^TestHelperProcess$'`)
	env := append([]string{"PATH=" + os.Getenv("PATH"), "HOME=" + agentHome, "GIT_CONFIG_NOSYSTEM=1"},
		GitEnv(exe, t.TempDir(), home)...)
	git := func(stdin string, args ...string) string {
		cmd := exec.Command("git", args...)
		cmd.Env, cmd.Stdin, cmd.Dir = env, strings.NewReader(stdin), agentHome
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	got := git("protocol=https\nhost=github.com\n\n", "credential", "fill")
	if !strings.Contains(got, "username=ana\npassword=ghp_mine\n") {
		t.Fatalf("fill = %q", got)
	}
	git(got, "credential", "approve")
	if files, _ := os.ReadDir(agentHome); len(files) != 0 {
		t.Errorf("the login reached the agent's home: %v", files)
	}
}

// The helper passes on to the user's git only from a command that runs with another HOME.
func TestTheHelperPassesOnWhatItHasNoLoginFor(t *testing.T) {
	var env []string
	stubMachine(t, func(e []string, stdin, _ string, _ ...string) (string, error) {
		env = e
		if !strings.Contains(stdin, "host=git.corp.io\npath=o/r\nusername=ana\n") {
			return "", errors.New("no login")
		}
		return "username=ana\npassword=p\n", nil
	})
	s := Store{Dir: t.TempDir(), Env: noEnv}
	const req = "protocol=https\nhost=git.corp.io\nusername=ana\npath=o/r\n\n"
	t.Setenv("MOTITA_GIT_HOME", "")
	if got := ask(t, s, "get", req); got != "" || env != nil {
		t.Errorf("with the user's own HOME git asks their helpers itself: %q", got)
	}
	t.Setenv("MOTITA_GIT_HOME", "/u")
	if got := ask(t, s, "get", req); got != "username=ana\npassword=p\n" || !slices.Contains(env, "HOME=/u") {
		t.Errorf("answer = %q, env = %q", got, env)
	}
	if got := ask(t, s, "get", "protocol=https\nhost=github.com\n"); got != "" {
		t.Errorf("no login anywhere: %q", got)
	}
}

// TestHelperProcess is `motita git-credential <action>` for the test above.
func TestHelperProcess(t *testing.T) {
	action := os.Getenv("MOTITA_TEST_HELPER")
	if action == "" {
		t.Skip("run by TestTheAgentsGitUsesTheUsersHelper")
	}
	Store{Dir: os.Getenv("MOTITA_AUTH_DIR"), Env: noEnv}.RunHelper(context.Background(), action, os.Stdin, os.Stdout)
	os.Exit(0)
}

func TestMachineEnv(t *testing.T) {
	in := []string{"HOME=/agent", "GIT_CONFIG_GLOBAL=/u/.gitconfig", "XDG_CONFIG_HOME=/agent/x", "KEEP=1",
		"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=k", "GIT_CONFIG_VALUE_0=v", "GIT_ASKPASS=/usr/bin/popup",
		"MOTITA_GIT_HOME=/u", "MOTITA_GIT_GH_CONFIG_DIR=/u/gh", "MOTITA_GIT_XDG_RUNTIME_DIR="}
	quiet := []string{"GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=", "GCM_INTERACTIVE=never"}
	want := append([]string{"KEEP=1", "HOME=/u", "GH_CONFIG_DIR=/u/gh"}, quiet...)
	setGOOS(t, "linux")
	if got := MachineEnv(in); !slices.Equal(got, want) {
		t.Errorf("env = %q", got)
	}
	setGOOS(t, "windows")
	if got := strings.Join(MachineEnv(append(in, "USERPROFILE=/agent")), "\n"); !strings.Contains(got, "USERPROFILE=/u\n") ||
		strings.Contains(got, "USERPROFILE=/agent") {
		t.Errorf("windows env = %q", got)
	}
	// With the user's own HOME in place nothing moves.
	if got := MachineEnv(in[:4]); !slices.Equal(got, append(slices.Clone(in[:4]), quiet...)) {
		t.Errorf("env = %q", got)
	}
}

func setGOOS(t *testing.T, v string) {
	t.Helper()
	prev := goos
	t.Cleanup(func() { goos = prev })
	goos = v
}

func TestGitEnvCarriesTheAgentsOfTheUser(t *testing.T) {
	t.Setenv("SSH_AUTH_SOCK", "/run/ssh")
	t.Setenv("GH_CONFIG_DIR", "/u/gh")
	got := GitEnv("m", "", "/u")
	for _, want := range []string{"SSH_AUTH_SOCK=/run/ssh", "MOTITA_GIT_GH_CONFIG_DIR=/u/gh", "MOTITA_GIT_HOME=/u"} {
		if !slices.Contains(got, want) {
			t.Errorf("missing %s in %q", want, got)
		}
	}
	// A command nobody approved gets neither.
	if got := strings.Join(GitEnv("", "", "/u"), "\n"); strings.Contains(got, "SSH_AUTH_SOCK") || strings.Contains(got, "MOTITA_GIT_") {
		t.Errorf("env = %q", got)
	}
}

func TestMachineReady(t *testing.T) {
	skipOnWindows(t)
	ctx := context.Background()
	home := userHome(t)
	dir := t.TempDir()
	if !MachineReady(ctx, dir, "") {
		t.Error("a credential helper is configured")
	}
	mustWrite(t, filepath.Join(home, ".gitconfig"), "[user]\n\tname = x\n")
	if MachineReady(ctx, dir, home) {
		t.Error("nothing is set up")
	}
	for _, args := range [][]string{{"init", "-q"}, {"remote", "add", "origin", "https://github.com/o/r"}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	if !MachineReady(ctx, dir, home) {
		t.Error("the folder has a remote")
	}
	mustWrite(t, filepath.Join(home, ".ssh", "id_ed25519"), "k")
	if !MachineReady(ctx, t.TempDir(), home) {
		t.Error("there is an SSH key")
	}
	t.Setenv("SSH_AUTH_SOCK", "/run/ssh")
	if !MachineReady(ctx, t.TempDir(), "") {
		t.Error("there is an SSH agent")
	}
}
