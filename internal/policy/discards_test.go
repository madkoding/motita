package policy

import (
	"os"
	"path/filepath"
	"testing"
)

// TestThrowingWorkAwayIsAQuestion: what nobody committed, a stash, a branch with commits of its own and
// the whole workspace are asked about, on the whole disk too; one file, and what git keeps, is not.
func TestThrowingWorkAwayIsAQuestion(t *testing.T) {
	dir := verdictWorkspace(t)
	if err := os.MkdirAll(filepath.Join(dir, "web", "dist"), 0o755); err != nil {
		t.Fatal(err)
	}
	asked := []string{
		"git checkout .", "git checkout -- :/", "git checkout HEAD -- ':(top)'", "git checkout -- '*'",
		"git checkout -qf main",
		"git restore .", "git restore -SW .", "git restore " + dir, "git switch --discard main", "git switch -f main",
		"git stash clear", "git stash drop", "git branch -D x", "git branch -d --force x", "git worktree remove -f x",
		"git reflog expire --all", "git reflog delete HEAD@{1}", "git rm -rf .", "git -C sub checkout .",
		"rm -rf *", "rm -rf ./*", "rm -r .", `rm -rf "$PWD"/*`, "rm -rf " + dir, "rm -f *", "cd sub && rm -rf ../*",
		"cd nowhere; rm -rf *", "cd sub; cd ..; rm -rf *", `find . ; trap 'rm -rf *' EXIT; cd sub`,
	}
	silent := []string{
		"git checkout main", "git checkout -b fix", "git checkout -bfix", "git switch -cfix", "git checkout -- f",
		"git restore a b",
		"git restore --staged .", "git restore -S .", "git checkout -b x -- ", "git stash", "git stash pop",
		"git branch -d x",
		"git worktree remove x", "git reflog", "git reflog show main", "git rm -r --cached .", "git rm f", "git rm -r sub",
		"rm -rf sub", "rm -rf sub/*", "rm f", "rm *.o", "cd sub && rm -rf *", "cd web/dist && rm -rf ./*",
	}
	for _, m := range []Mode{{Enforce: true}, {Enforce: true, FullDisk: true}} {
		for _, line := range asked {
			if d := m.DecideLine(line, dir); d.Verdict != Ask || d.Rule != "discards-work" {
				t.Errorf("%q: %s (%s), want a question about lost work", line, d.Verdict, d.Rule)
			}
		}
		for _, line := range silent {
			if d := m.DecideLine(line, dir); d.Verdict != Allow {
				t.Errorf("%q: %s (%s: %s), want silence", line, d.Verdict, d.Rule, d.Reason)
			}
		}
	}
	if d := (Mode{Enforce: true}).DecisionFor("rm", []string{"*"}, ""); d.Rule == "discards-work" {
		t.Error("with no workspace there is none to empty")
	}
}

// TestPathsAreTakenFromWhereTheLineIs: after a `cd` a relative path is the folder's, and only when it is
// not sure that the line got there is it the workspace's as well.
func TestPathsAreTakenFromWhereTheLineIs(t *testing.T) {
	dir := verdictWorkspace(t)
	if err := os.Symlink(t.TempDir(), filepath.Join(dir, "sub", "away")); err != nil {
		t.Skip("no symbolic links here: ", err)
	}
	m := Mode{Enforce: true}
	for _, line := range []string{
		"cd sub && cp x ../y", "cd sub && ls && cd ..", "cd sub && ../scripts/x.sh ../a", "cd sub; bash ../scripts/x.sh",
		"cd sub && ls && cd - && ls", "cd sub && echo x > ../y", "cd sub && git -C .. status", "cd sub && make -C ..",
	} {
		if d := m.DecideLine(line, dir); d.Verdict != Allow {
			t.Errorf("%q: %s (%s: %s), want silence", line, d.Verdict, d.Rule, d.Reason)
		}
	}
	for _, line := range []string{
		"cd sub && cp x away/y", "cd sub && echo x > away/y", "cd sub && cp x ../../y", "cd sub && cd ../..",
		"cd nowhere; cp x ../y", "cd nowhere; cd -", "cd -", "cd sub || true; cd - ; cd ..",
	} {
		if d := m.DecideLine(line, dir); d.Verdict != Ask {
			t.Errorf("%q: %s (%s), want a question", line, d.Verdict, d.Rule)
		}
	}
}

// TestAFolderNobodyCanSee: on the whole disk a line may go anywhere, and what it deletes or writes
// after going to a folder that is a value is still asked about.
func TestAFolderNobodyCanSee(t *testing.T) {
	dir := verdictWorkspace(t)
	full := Mode{Enforce: true, FullDisk: true}
	for line, want := range map[string]Verdict{
		`cd "$D" && rm -rf src`: Ask, `cd "$D"; echo x > y`: Ask, `cd "$D"/a && cd b && cp x y`: Ask,
		`cd "$D" && ls`: Allow, `cd "$D" && rm /elsewhere/x`: Allow, `cd "$D" && cp /a $TMPDIR/x`: Allow,
		`cd "$D"; cd /tmp; rm x`: Allow,
	} {
		if d := full.DecideLine(line, dir); d.Verdict != want {
			t.Errorf("%q: %s (%s), want %s", line, d.Verdict, d.Rule, want)
		}
	}
}

// TestWhereACopyLands: the folder may be an option, and what is moved leaves its place.
func TestWhereACopyLands(t *testing.T) {
	dir := verdictWorkspace(t)
	m := Mode{Enforce: true}
	for line, want := range map[string]Verdict{
		"cp -t ../x a": Ask, "cp -rt../x a": Ask, "mv -vt ../x a": Ask, "cp --target-directory=../x a": Ask,
		"cp --target ../x a": Ask, "ln -s -t ../x a": Ask, "install -m 755 -t ../x a": Ask, "install -d sub/n ../x": Ask,
		"install -d ../x sub/n": Ask, "mv ../x .": Ask, "mv ../x -t sub": Ask, "mv a -- ../x": Ask,
		"cp -t sub a b": Allow, "cp ../x -t sub": Allow, "cp -St ../x a": Allow, "install -mt ../x a": Allow,
		"cp a - -t":   Allow,
		"mv a -t sub": Allow, "cp ../x a": Allow, "mv a b": Allow, "install -m 755 a b": Allow, "cp a -- b": Allow,
	} {
		if d := m.DecideLine(line, dir); d.Verdict != want {
			t.Errorf("%q: %s (%s: %s), want %s", line, d.Verdict, d.Rule, d.Reason, want)
		}
	}
}
