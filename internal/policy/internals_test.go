package policy

import (
	"os"
	"path/filepath"
	"testing"
)

// TestWhatGitRunsIsAQuestion: changing git's hooks or settings is asked about however the line gets
// there, on the whole disk too, and the ordinary files of a repository are not.
func TestWhatGitRunsIsAQuestion(t *testing.T) {
	dir := verdictWorkspace(t)
	if err := os.Symlink(".git/hooks", filepath.Join(dir, "linked")); err != nil {
		t.Skip("no symbolic links here: ", err)
	}
	asked := []string{
		"echo x > .git/hooks/pre-push", "cp a .git/hooks/pre-push", "chmod +x .git/hooks/post-merge",
		"sed -i s/a/b/ .git/config", "tee -a .git/info/attributes", "rm .git/hooks/pre-commit", "ln -s ../../x .git/hooks/x",
		"cd .git && echo x > config", "cd .git && cp ../a hooks/pre-push", "cd sub; cp a ../.git/hooks/x",
		"echo x > linked/pre-push", "cp a linked/pre-push", "echo x > .GIT/config", "echo x > sub/.git/hooks/x",
		"go build -o .git/hooks/pre-push .", "./scripts/x.sh --to=.git/config", "echo x > .git",
		"echo x > .git/modules/m/config",
	}
	for _, m := range []Mode{{Enforce: true}, {Enforce: true, FullDisk: true}} {
		for _, line := range asked {
			if d := m.DecideLine(line, dir); d.Verdict != Ask || d.Rule != GitInternalsRule {
				t.Errorf("%q: %s (%s), want a question about git", line, d.Verdict, d.Rule)
			}
		}
		for _, line := range []string{
			"rm -f .git/index.lock", "cat .git/config", "ls .git/hooks", "echo x > .gitignore", "cp a .github/x",
			"cp .git/config a", "git -C .git/modules/m log", "touch $TMPDIR/r/.git/hooks/x", "make -C sub", "go build ./.git",
		} {
			if d := m.DecideLine(line, dir); d.Verdict != Allow {
				t.Errorf("%q: %s (%s: %s), want silence", line, d.Verdict, d.Rule, d.Reason)
			}
		}
	}
}

func TestALineSaysWhetherItChangesWhatGitRuns(t *testing.T) {
	dir := verdictWorkspace(t)
	m := Mode{Enforce: true, ApproveAll: true}
	if !m.ChangesGitInternals("mkdir x && (echo x > .git/hooks/a)", dir) || m.ChangesGitInternals("ls .git/hooks", dir) {
		t.Error("only a change to one of git's files counts")
	}
}
