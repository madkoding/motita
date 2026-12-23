package policy

import "testing"

// TestFewerQuestionsForWhatIsAlreadyAllowed: a workspace script handed to a shell, an in-place
// sed edit of a workspace file and `git fetch` run without a question, while the forms of the
// same programs that do more are still asked about.
func TestFewerQuestionsForWhatIsAlreadyAllowed(t *testing.T) {
	dir := t.TempDir()
	cases := []struct {
		line string
		want Verdict
		rule string
	}{
		{"bash scripts/check.sh", Allow, "project-script"},
		{"sh -ex ./run.sh arg", Allow, "project-script"},
		{"zsh -eu run.sh", Allow, "project-script"},
		{"bash scripts/check.sh /etc/hosts", Ask, "project-script-arg-outside"},
		{"bash ../elsewhere.sh", Ask, "shell"},
		{"bash -c 'ls'", Allow, "reader"},
		{"bash -lc 'go test ./...'", Allow, "local-tool"},
		{"sh -ec 'gofmt -l . && go vet ./...'", Allow, "local-tool"},
		{"sh -c 'git push'", Ask, categoryExternalEffect},
		{"sh -c 'echo $1' _ hi", Ask, "shell"},
		{"bash -o pipefail -c 'ls'", Ask, "shell"},
		{"bash -e -x -c 'ls'", Allow, "reader"},
		{"sh -c", Ask, "shell"},
		{"sh -c '  '", Ask, "shell"},
		{"fish run.fish", Ask, "shell"},
		{"sed -i 's/a/b/' main.go", Allow, "write-inside-workspace"},
		{"sed -i 's/a/b/' /etc/hosts", Ask, "write-outside-workspace"},
		{"sed -i 's/a/b/w /tmp/x' main.go", Ask, "writer-unclassified"},
		{"git fetch origin", Allow, "git-fetch"},
		{"git fetch --prune", Allow, "git-fetch"},
		{"git fetch origin main:main", Ask, categoryExternalEffect},
		{"git fetch --upload-pack=x origin", Ask, categoryExternalEffect},
		{"git pull", Ask, categoryExternalEffect},
		{"xargs -0 -n 5 -P4 grep -l TODO", Allow, "xargs-reader"},
		{"xargs -r wc -l", Allow, "xargs-reader"},
		{"xargs rm", Ask, "unclassified"},
		{"xargs sort", Ask, "unclassified"},
		{"xargs --max-args=2 grep x", Ask, "unclassified"},
		{"xargs -r", Ask, "unclassified"},
		{"xargs -n", Ask, "unclassified"},
		{"xargs grep -r x .", Allow, "xargs-reader"},
		{"export CI=1 GOFLAGS", Allow, "export"},
		{"export PATH=/tmp/bin", Ask, "unclassified"},
		{"export LD_PRELOAD=x.so", Ask, "unclassified"},
		{"export DYLD_INSERT_LIBRARIES=x", Ask, "unclassified"},
		{"export -n X", Ask, "unclassified"},
	}
	for _, c := range cases {
		d := testMode().DecideLine(c.line, dir)
		if d.Verdict != c.want || d.Rule != c.rule {
			t.Errorf("%q: got %s (%s), want %s (%s): %s", c.line, d.Verdict, d.Rule, c.want, c.rule, d.Reason)
		}
	}
}

// TestAShellLineIsJudgedInTheShellsGrammarOnly: where lines are read by PowerShell or cmd.exe, a
// POSIX shell's -c line is not judged as theirs, so it stays a question.
func TestAShellLineIsJudgedInTheShellsGrammarOnly(t *testing.T) {
	dir := t.TempDir()
	for _, m := range []Mode{{Enforce: true, PowerShell: true}, {Enforce: true, Cmd: true}} {
		if d := m.DecideLine("bash -c 'ls'", dir); d.Verdict == Allow {
			t.Errorf("%+v: bash -c 'ls' = %s (%s), want a question", m, d.Verdict, d.Reason)
		}
	}
}

// TestGhReadsRunAndItsWritesAreAsked: reading a pull request, its checks or an issue is the
// task's own reading; creating, merging, commenting, the API and --web are still asked about.
func TestGhReadsRunAndItsWritesAreAsked(t *testing.T) {
	dir := t.TempDir()
	m := Mode{Enforce: true}
	for _, line := range []string{"gh pr view 12", "gh pr checks", "gh pr diff 3", "gh issue list",
		"gh run view 99 --log", "gh repo view", "gh auth status", "gh release list"} {
		if d := m.DecideLine(line, dir); d.Verdict != Allow || d.Rule != "reader" {
			t.Errorf("%q = %s/%s (%s), want allow/reader", line, d.Verdict, d.Rule, d.Reason)
		}
	}
	for _, line := range []string{"gh pr create", "gh pr merge 3", "gh issue comment 1 -b x", "gh api /user",
		"gh pr view 12 --web", "gh pr view -w", "gh", "gh pr", "gh repo clone x",
		"gh auth status --show-token", "gh auth status --show-token=true", "gh auth status -at"} {
		if d := m.DecideLine(line, dir); d.Verdict == Allow {
			t.Errorf("%q = %s (%s), want a question", line, d.Verdict, d.Reason)
		}
	}
}
