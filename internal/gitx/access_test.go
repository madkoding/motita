package gitx

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// globalConfig gives the test a global git configuration of its own.
func globalConfig(t *testing.T, text string) {
	t.Helper()
	cfg := filepath.Join(t.TempDir(), "gitconfig")
	write(t, cfg, text)
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
}

func overridesOf(t *testing.T, repo string) string {
	t.Helper()
	return strings.Join(neutralizeLocalConfig(context.Background(), repo), " ")
}

// A folder whose configuration names the key to use keeps using it: emptied, as it was, git could
// not run ssh at all and every fetch of that folder failed.
func TestAFoldersOwnSSHKeyIsKept(t *testing.T) {
	repo := newRepo(t)
	const own = "ssh -i ~/.ssh/id_work -o IdentitiesOnly=yes"
	git(t, repo, "config", "core.sshCommand", own)
	if got := overridesOf(t, repo); !strings.HasSuffix(got, "-c core.sshCommand="+own) {
		t.Errorf("overrides = %q", got)
	}
}

func TestAnUnsafeSSHCommandFallsBackToTheMachines(t *testing.T) {
	repo := newRepo(t)
	git(t, repo, "config", "core.sshCommand", "touch /tmp/x; ssh")
	if got := overridesOf(t, repo); !strings.HasSuffix(got, "-c core.sshCommand=ssh") {
		t.Errorf("with no global command: %q", got)
	}
	globalConfig(t, "[core]\n\tsshCommand = /opt/ssh -F /etc/mine\n")
	if got := overridesOf(t, repo); !strings.HasSuffix(got, "-c core.sshCommand=/opt/ssh -F /etc/mine") {
		t.Errorf("with a global command: %q", got)
	}
}

// The ssh git ends up running for a repository with a planted command is ssh, not nothing and not
// the planted one.
func TestAPlantedSSHCommandRunsPlainSSH(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in for ssh is a shell script")
	}
	repo := newRepo(t)
	bin, marker := t.TempDir(), filepath.Join(t.TempDir(), "ran")
	if err := os.WriteFile(filepath.Join(bin, "ssh"), []byte("#!/bin/sh\necho the real ssh >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	git(t, repo, "remote", "add", "origin", "git@example.invalid:o/r.git")
	git(t, repo, "config", "core.sshCommand", "touch "+marker+";")
	out, err := execute(context.Background(), repo, "fetch", "origin")
	if err == nil || !strings.Contains(out, "the real ssh") {
		t.Errorf("fetch = %q, %v", out, err)
	}
	if exists(marker) {
		t.Error("the planted command ran")
	}
}

// A repository that sets a helper of its own must not take the person's away: git forgets every
// helper before an empty one.
func TestTheMachinesHelpersSurviveARepositorysOwn(t *testing.T) {
	globalConfig(t, "[credential]\n\thelper = store\n[credential \"https://github.com\"]\n\thelper =\n\thelper = !gh auth git-credential\n")
	repo := newRepo(t)
	if got := overridesOf(t, repo); got != "" {
		t.Errorf("a repository that sets none is left alone: %q", got)
	}
	git(t, repo, "config", "credential.helper", "!touch /tmp/x")
	git(t, repo, "config", "--add", "credential.helper", "cache")
	want := "-c credential.helper= -c credential.helper= -c credential.helper=store -c credential.https://github.com.helper= " +
		"-c credential.https://github.com.helper=!gh auth git-credential -c credential.helper=cache"
	if got := overridesOf(t, repo); got != want {
		t.Errorf("overrides =\n%s\nwant\n%s", got, want)
	}
}

func TestAHelperThatCannotBeNamedIsLeftOut(t *testing.T) {
	globalConfig(t, "[credential \"https://x/?a=b\"]\n\thelper = store\n")
	repo := newRepo(t)
	git(t, repo, "config", "credential.helper", "cache")
	if got := overridesOf(t, repo); got != "-c credential.helper= -c credential.helper=cache" {
		t.Errorf("overrides = %q", got)
	}
}

func TestAGitThatCannotTellTheScopesRunsPlainSSH(t *testing.T) {
	repo := newRepo(t)
	git(t, repo, "config", "core.sshCommand", "ssh -i k")
	failOnGit(t, "--get-regexp")
	if got := overridesOf(t, repo); !strings.HasSuffix(got, "-c core.sshCommand=ssh") {
		t.Errorf("overrides = %q", got)
	}
}

func TestPlainSSH(t *testing.T) {
	for v, want := range map[string]bool{
		"ssh": true, "ssh -i ~/.ssh/id_work": true, "ssh -4 -p 2222 -l git -i /k": true,
		"ssh -o IdentitiesOnly=yes -o Port=22": true,
		"":                                     false, "/tmp/ssh -i k": false, "ssh -i": false, "ssh -i -F": false, "ssh -o": false,
		"ssh -o ProxyCommand=x": false, "ssh -o IdentityFile": false, "ssh -F cfg": false, "ssh -I lib": false,
		"ssh -i k; x": false, "ssh -i $(x)": false, "ssh host": false, "ssh -o StrictHostKeyChecking=no": false,
	} {
		if got := plainSSH(v); got != want {
			t.Errorf("plainSSH(%q) = %v", v, got)
		}
	}
}
