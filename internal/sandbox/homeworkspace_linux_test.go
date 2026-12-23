//go:build linux

package sandbox

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// homeAsWorkspace is a sandbox whose workspace is a home directory, with a key and a login in it.
func homeAsWorkspace(t *testing.T) (*Sandbox, string) {
	t.Helper()
	home := t.TempDir()
	for name, text := range map[string]string{
		".motita/auth/openai": "LOGIN", ".git-credentials": "LOGIN", ".gnupg/private-keys-v1.d/k": "LOGIN",
		".motita/tools/bin/git": "tool", "project/a.txt": "WORK", "notes.txt": "NOTES",
	} {
		full := filepath.Join(home, name)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s, err := New(Options{Dir: home, GitHome: home, ConfineWrites: true, ToolsDir: filepath.Join(home, ".motita", "tools"),
		HiddenPaths: []string{filepath.Join(home, ".motita", "auth")}})
	if err != nil {
		t.Fatal(err)
	}
	return s, home
}

// TestAHomeAsWorkspaceKeepsItsSecrets: choosing the home directory as the workspace opens what is in
// it, and not the keys: they can be neither read, nor changed, nor moved to where they could be.
func TestAHomeAsWorkspaceKeepsItsSecrets(t *testing.T) {
	needLandlock(t)
	s, home := homeAsWorkspace(t)
	for _, line := range []string{
		"cat .motita/auth/openai", "cat .git-credentials", "cat .gnupg/private-keys-v1.d/k",
		"mv .motita/auth project/auth; cat project/auth/openai", "mv .git-credentials project/c; cat project/c",
		"mv .motita project/m; cat project/m/auth/openai", "ln .git-credentials project/l; cat project/l",
	} {
		if out := run(t, s, line); strings.Contains(out, "LOGIN") {
			t.Errorf("%s: %q", line, out)
		}
	}
	run(t, s, "echo x > .motita/auth/openai; rm -rf .gnupg/private-keys-v1.d; echo x > .motita/tools/bin/git")
	for name, want := range map[string]string{
		".motita/auth/openai": "LOGIN", ".gnupg/private-keys-v1.d/k": "LOGIN", ".motita/tools/bin/git": "tool",
	} {
		if got, _ := os.ReadFile(filepath.Join(home, name)); string(got) != want {
			t.Errorf("%s holds %q", name, got)
		}
	}
	out := run(t, s, "cat project/a.txt notes.txt; ls; echo new > project/b.txt; "+
		"echo more >> notes.txt; cat project/b.txt")
	if !strings.Contains(out, "WORKNOTES") || !strings.Contains(out, "project\n") || !strings.HasSuffix(out, "new\n") {
		t.Errorf("the work itself is as open as in any workspace: %q", out)
	}
	if out := run(t, s, "echo x > new.txt"); !strings.Contains(out, "write_file") {
		t.Errorf("what cannot be done is explained: %q", out)
	}
	if s.Readable(filepath.Join(home, ".motita", "auth", "openai")) || !s.Readable(filepath.Join(home, "notes.txt")) {
		t.Error("the read tools follow the same rule")
	}
	if s.Writable(filepath.Join(home, ".git-credentials")) ||
		s.Writable(filepath.Join(home, ".motita", "tools", "bin", "x")) ||
		!s.Writable(filepath.Join(home, "new.txt")) {
		t.Error("the file actions follow the same rule")
	}
}

// TestASecretThatCannotBeLeftOutStopsTheCommand: the read side never falls back to granting it all.
func TestASecretThatCannotBeLeftOutStopsTheCommand(t *testing.T) {
	needLandlock(t)
	home := t.TempDir()
	key := filepath.Join(home, "key")
	spec := Spec{WriteRoots: []string{home}, HiddenPaths: []string{key}, PrivatePaths: []string{"/nowhere"}}
	real, realCall := readDir, landlockSyscall
	t.Cleanup(func() { readDir, landlockSyscall = real, realCall })
	readDir = func(dir string) ([]os.DirEntry, error) {
		if dir == home {
			return nil, syscall.EACCES
		}
		return real(dir)
	}
	if out, listed, err := readableRoots(spec.WriteRoots, spec.HiddenPaths); err == nil {
		t.Errorf("granted %q %q", out, listed)
	}
	failListed := false
	landlockSyscall = func(trap, a, b, c uintptr) (uintptr, uintptr, syscall.Errno) {
		if trap == sysLandlockAddRule && failListed {
			return 0, 0, syscall.EINVAL
		}
		return 7000, 0, 0 // nothing is confined, and no descriptor of ours is closed
	}
	spec.ReadableFD = leftFD(t, "[]")
	if err := confine(spec); err == nil || !strings.Contains(err.Error(), "stays readable in "+home) {
		t.Errorf("err = %v", err)
	}
	// The names of what the folder holds are one more grant, and it can fail too.
	readDir, failListed = real, true
	spec.ReadableFD = leftFD(t, "[]")
	if err := confine(spec); err == nil || !strings.Contains(err.Error(), "landlock_add_rule") {
		t.Errorf("err = %v", err)
	}
}
