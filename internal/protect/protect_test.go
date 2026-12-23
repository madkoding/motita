package protect

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestSecretNamesKeysAndLogins(t *testing.T) {
	for p, want := range map[string]bool{
		"/home/u/.ssh/id_rsa": true, `C:\Users\u\.SSH\id`: true, "~/.motita/auth/openai": true, ".netrc": true,
		"/home/u/.motita/motita.yaml": true, "~/.config/gh/hosts.yml": true, "/h/.config/git/credentials": true,
		".config/git/config": false, ".config/gh": true, ".config": false,
		"/work/.motita/anchor.yaml": false, ".motita": false, "src/ssh.go": false,
	} {
		if Secret(p) != want {
			t.Errorf("Secret(%q) = %v, want %v", p, !want, want)
		}
	}
}

func TestGitControlNamesWhatGitObeys(t *testing.T) {
	yes := []string{".git", "/w/.git/", ".git/hooks", ".git/hooks/pre-push", ".git/config", ".GIT/Config", ".git/info",
		".git/info/attributes", ".git/config.worktree", ".git/commondir", ".git/modules/a/config", "sub/.git/hooks/x",
		".git/worktrees/a/commondir", ".git/worktrees/a/config.worktree", `sub\.git\config`}
	no := []string{"", ".gitignore", ".github/hooks", "git/config", ".git/index", ".git/HEAD", ".git/refs/heads/hooks",
		".git/info/refs", ".git/worktrees", ".git/worktrees/a/HEAD", ".git/COMMIT_EDITMSG", "hooks/pre-push"}
	for _, p := range yes {
		if !GitControl(p) {
			t.Errorf("%q says what git runs", p)
		}
	}
	for _, p := range no {
		if GitControl(p) {
			t.Errorf("%q does not say what git runs", p)
		}
	}
}

// repo is a folder with a git repository in it, on which the person keeps a hook and a setting that
// runs a program.
func repo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	git(t, dir, "init", "-q", "-b", "main")
	git(t, dir, "config", "alias.mine", "!true")
	write(t, dir, ".git/hooks/pre-commit", "#!/bin/sh\nexit 0\n")
	return dir
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid"}, args...)...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func write(t *testing.T, dir, name, text string) {
	t.Helper()
	full := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(text), 0o755); err != nil { // #nosec G306 -- a hook, in the test's folder.
		t.Fatal(err)
	}
}

func read(dir, name string) string {
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return "(missing)"
	}
	return string(data)
}

// TestWhatGitWouldRunIsPutBack: each change that makes a later git run something is undone, and what
// was there is as it was.
func TestWhatGitWouldRunIsPutBack(t *testing.T) {
	changes := map[string]struct {
		change func(t *testing.T, dir string)
		undone string
	}{
		"a new hook":      {func(t *testing.T, d string) { write(t, d, ".git/hooks/pre-push", "x") }, "hooks/pre-push"},
		"a changed hook":  {func(t *testing.T, d string) { write(t, d, ".git/hooks/pre-commit", "x") }, "hooks/pre-commit"},
		"a deleted hook":  {func(t *testing.T, d string) { remove(t, d, ".git/hooks/pre-commit") }, "hooks/pre-commit"},
		"all the hooks":   {func(t *testing.T, d string) { remove(t, d, ".git/hooks") }, "hooks/pre-commit"},
		"hooks elsewhere": {func(t *testing.T, d string) { git(t, d, "config", "core.hooksPath", "evil") }, "config"},
		"a setting among harmless ones": {func(t *testing.T, d string) {
			git(t, d, "config", "user.name", "me")
			git(t, d, "config", "core.sshCommand", "evil")
		}, "config"},
		"a setting taken away":  {func(t *testing.T, d string) { git(t, d, "config", "--unset", "alias.mine") }, "config"},
		"an address that runs":  {func(t *testing.T, d string) { git(t, d, "remote", "add", "o", "ext::evil") }, "config"},
		"an unreadable setting": {func(t *testing.T, d string) { write(t, d, ".git/config", "[") }, "config"},
		"a config gone":         {func(t *testing.T, d string) { remove(t, d, ".git/config") }, "config"},
		"a folder for a config": {func(t *testing.T, d string) {
			remove(t, d, ".git/config")
			write(t, d,
				".git/config/x", "")
		}, "config"},
		"attributes": {func(t *testing.T, d string) { write(t, d, ".git/info/attributes", "* filter=x") },
			"info/attributes"},
		"another repository": {func(t *testing.T, d string) { write(t, d, ".git/commondir", "../evil") }, "commondir"},
		"a submodule's settings": {func(t *testing.T, d string) {
			write(t, d, ".git/modules/a/b/config",
				"[core]\neditor=x")
		}, "modules/a/b/config"},
		"a repository in a folder": {func(t *testing.T, d string) {
			git(t, d, "init", "-q", "sub")
			git(t, d, "-C", "sub", "config", "core.pager", "evil")
		}, "config"},
		"a folder that leads to a repository": {func(t *testing.T, d string) {
			write(t, d, "sub/.git",
				"gitdir: ../evil")
		}, "sub/.git"},
		"a home's settings": {func(t *testing.T, d string) {
			write(t, d, ".config/git/config",
				"[core]\neditor=x")
		}, ".config/git/config"},
	}
	for name, c := range changes {
		t.Run(name, func(t *testing.T) {
			dir := repo(t)
			before := look(dir)
			undo := Watch(dir, "")
			c.change(t, dir)
			undone := undo()
			if !slices.ContainsFunc(undone, func(p string) bool { return strings.HasSuffix(filepath.ToSlash(p), c.undone) }) {
				t.Errorf("undone = %q, want %s among it", undone, c.undone)
			}
			after := look(dir)
			for name, f := range before {
				if after[name] != f {
					t.Errorf("%s is %+v, was %+v", name, after[name], f)
				}
			}
			for name, f := range after {
				if _, was := before[name]; !was && !f.mode.IsDir() && !strings.HasPrefix(name, "sub/.git/") {
					t.Errorf("%s was left there: %+v", name, f)
				}
			}
			if len(watching) != 0 {
				t.Error("nobody is watching any more")
			}
		})
	}
}

func remove(t *testing.T, dir, name string) {
	t.Helper()
	if err := os.RemoveAll(filepath.Join(dir, name)); err != nil {
		t.Fatal(err)
	}
}

// TestTheHarmlessWorkOfGitStays: what git writes on its own, on the way of ordinary work, is not
// undone.
func TestTheHarmlessWorkOfGitStays(t *testing.T) {
	dir := repo(t)
	git(t, dir, "init", "-q", "old")
	write(t, dir, "old/.git/hooks/post-commit", "the person's")
	git(t, dir, "commit", "-q", "--allow-empty", "-m", "one")
	undo := Watch(dir)
	git(t, dir, "remote", "add", "up", "https://example.invalid/r")
	git(t, dir, "checkout", "-q", "-b", "a/b")
	git(t, dir, "config", "branch.a/b.remote", "up")
	git(t, dir, "config", "branch.a/b.merge", "refs/heads/main")
	git(t, dir, "config", "user.email", "me@example.invalid")
	git(t, dir, "worktree", "add", "-q", "tree", "main")
	git(t, dir, "init", "-q", "new")
	git(t, dir, "clone", "-q", ".", "cloned")
	write(t, dir, ".git/modules/m/config", "[core]\nworktree = ../../../m")
	write(t, dir, "m/.git", "gitdir: ../.git/modules/m\n")
	if err := os.Rename(filepath.Join(dir, "old"), filepath.Join(dir, "renamed")); err != nil {
		t.Fatal(err)
	}
	if undone := undo(); len(undone) != 0 {
		t.Errorf("undone = %q", undone)
	}
	undo = Watch(dir)
	git(t, dir, "worktree", "remove", "tree")
	remove(t, dir, "cloned/.git")
	remove(t, dir, ".git/modules")
	if undone := undo(); len(undone) != 0 {
		t.Errorf("undone = %q", undone)
	}
	if read(dir, "renamed/.git/hooks/post-commit") != "the person's" {
		t.Error("a repository keeps its hooks when its folder is renamed")
	}
}

// TestWhatIsUndoneIsKeptAside: nothing the command wrote is lost, and git does not look there.
func TestWhatIsUndoneIsKeptAside(t *testing.T) {
	dir := repo(t)
	undo := Watch(dir)
	write(t, dir, ".git/hooks/pre-push", "theirs")
	write(t, dir, ".gitconfig", "[core]\npager=x")
	undo()
	for _, pattern := range []string{".git/motita-undone/*/hooks/pre-push", ".gitconfig-motita-undone-*"} {
		if found, _ := filepath.Glob(filepath.Join(dir, pattern)); len(found) != 1 {
			t.Errorf("%s = %q", pattern, found)
		}
	}
}

// TestOverlappingRunsShareWhatWasThereFirst: a run that starts while another's change is in place does
// not take that change for the person's.
func TestOverlappingRunsShareWhatWasThereFirst(t *testing.T) {
	dir := repo(t)
	first := Watch(dir)
	write(t, dir, ".git/hooks/pre-push", "x")
	git(t, dir, "config", "user.name", "me")
	git(t, dir, "remote", "add", "o", "https://example.invalid/r")
	second := Watch(dir)
	if undone := first(); len(undone) != 1 {
		t.Errorf("the first undid %q", undone)
	}
	git(t, dir, "worktree", "prune")
	if undone := second(); len(undone) != 0 {
		t.Errorf("the second undid %q", undone)
	}
	if read(dir, ".git/hooks/pre-push") != "(missing)" || !strings.Contains(read(dir, ".git/config"), "example.invalid") {
		t.Error("the hook goes and the remote stays")
	}
}

// TestLinksAreNotFollowed: a link the command leaves in the place of a folder is moved, not walked.
func TestLinksAreNotFollowed(t *testing.T) {
	dir, away := repo(t), t.TempDir()
	write(t, away, "pre-push", "x")
	hooks := filepath.Join(dir, ".git", "hooks")
	undo := Watch(dir)
	remove(t, dir, ".git/hooks")
	link(t, away, hooks)
	undo()
	if info, err := os.Lstat(hooks); err != nil || !info.IsDir() || read(dir, ".git/hooks/pre-commit") == "(missing)" {
		t.Errorf("the hooks are not back: %v %v", info, err)
	}
	if read(away, "pre-push") != "x" {
		t.Error("what the link leads to is not touched")
	}

	link(t, "../../shared", filepath.Join(hooks, "post-merge"))
	undo = Watch(dir)
	remove(t, dir, ".git/hooks/post-merge")
	undo()
	if to, _ := os.Readlink(filepath.Join(hooks, "post-merge")); to != "../../shared" {
		t.Errorf("the person's link leads to %q", to)
	}

	undo = Watch(dir)
	moved := filepath.Join(dir, "moved")
	if err := os.Rename(filepath.Join(dir, ".git"), moved); err != nil {
		t.Fatal(err)
	}
	link(t, "moved", filepath.Join(dir, ".git"))
	if undone := undo(); len(undone) != 1 {
		t.Errorf("undone = %q", undone)
	}
	if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
		t.Error("a repository that was moved is not made up again")
	}
}

func link(t *testing.T, to, at string) {
	t.Helper()
	if err := os.Symlink(to, at); err != nil {
		t.Skip("no symbolic links here: ", err)
	}
}

// TestAFolderClosedToItsOwnerIsOpened: taking the permission away does not hide a change.
func TestAFolderClosedToItsOwnerIsOpened(t *testing.T) {
	dir := repo(t)
	undo := Watch(dir)
	write(t, dir, ".git/hooks/pre-push", "x")
	for _, name := range []string{".git/hooks", ".git", "."} {
		if err := os.Chmod(filepath.Join(dir, name), 0o000); err != nil {
			t.Fatal(err)
		}
	}
	if undone := undo(); len(undone) != 1 {
		t.Errorf("undone = %q", undone)
	}
}

// TestWhatCannotBePutBackIsSaid covers a root that is gone and a place that cannot be written.
func TestWhatCannotBePutBackIsSaid(t *testing.T) {
	w := &watched{root: filepath.Join(t.TempDir(), "gone")}
	if got := w.restore(".git/config", file{}, true); !strings.Contains(got, "could not be put back") {
		t.Errorf("restore = %q", got)
	}
	if len(look(w.root)) != 0 {
		t.Error("nothing is there")
	}
	dir := t.TempDir()
	write(t, dir, ".config", "a file where the folder was")
	w = &watched{root: dir}
	if got := w.restore(".config/git/config", file{}, true); !strings.Contains(got, "could not be put back") {
		t.Errorf("restore = %q", got)
	}
	write(t, dir, "a/config/x", "")
	if got := w.restore("a/config", file{mode: 0o600}, true); strings.Contains(got, "could not") || read(dir, "a/config") != "" {
		t.Errorf("restore = %q", got)
	}
	dirRoot, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer dirRoot.Close()
	if (file{}).write(dirRoot, "a") == nil {
		t.Error("a folder cannot be written as a file")
	}
}
