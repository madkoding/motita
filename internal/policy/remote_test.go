package policy

import (
	"strings"
	"testing"
)

func TestUsesRemote(t *testing.T) {
	dir := t.TempDir()
	for line, want := range map[string]bool{
		"git push origin main":                   true,
		"git add . && git commit -m x; git push": true,
		"git -C sub fetch":                       true,
		"git remote update":                      true,
		"git remote -v":                          false,
		"git remote":                             false,
		"git status":                             false,
		"git":                                    false,
		"gh pr view 3":                           true,
		"motita forge pr status":                 true,
		"motita --version":                       false,
		"echo git push":                          false,
		"rm -rf build":                           false,
		`x="$(git ls-remote origin)"; echo "$x"`: true,
	} {
		if got := testMode().UsesRemote(line, dir); got != want {
			t.Errorf("%q = %v, want %v", line, got, want)
		}
	}
}

// Where a command nobody approved reaches no remote, a fetch let through could only fail.
func TestFetchIsAskedAboutWhereItCannotWork(t *testing.T) {
	dir := t.TempDir()
	m := testMode()
	m.AskFetch = true
	for line, want := range map[string]Verdict{
		"git fetch origin": Ask, "git fetch && git log": Ask, "git status": Allow, "xargs --help": testMode().DecideLine("xargs --help", dir).Verdict,
	} {
		if d := m.DecideLine(line, dir); d.Verdict != want {
			t.Errorf("%q = %+v, want %v", line, d, want)
		}
	}
	if d := m.DecideLine("git fetch", dir); d.Rule != categoryExternalEffect || !strings.Contains(d.Reason, "network") {
		t.Errorf("the question must say why: %+v", d)
	}
	m.ApproveAll = true
	if d := m.DecideLine("git fetch", dir); d.Verdict != Allow {
		t.Errorf("every command allowed: %+v", d)
	}
}
