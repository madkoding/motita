package gitx

import (
	"context"
	"path/filepath"
	"testing"
)

// UnmergedCommits names only the commits that exist nowhere but on the branch.
func TestUnmergedCommitsNamesWhatOnlyTheBranchHolds(t *testing.T) {
	ctx := context.Background()
	repo := newRepo(t)
	want := func(what string, squashed bool, subjects ...string) {
		t.Helper()
		got, err := UnmergedCommits(ctx, repo, "work", squashed)
		if err != nil || len(got) != len(subjects) {
			t.Fatalf("%s: %v %v, want %v", what, got, err, subjects)
		}
		for i := range got {
			if got[i].Subject != subjects[i] || got[i].SHA == "" {
				t.Errorf("%s: %v, want %v", what, got, subjects)
			}
		}
	}
	main := Display(ctx, repo)
	git(t, repo, "branch", "work")
	want("a branch with no commit of its own", false)

	git(t, repo, "switch", "-q", "work")
	write(t, filepath.Join(repo, "a.txt"), "a\n")
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-qm", "one")
	write(t, filepath.Join(repo, "b.txt"), "b\n")
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-qm", "two")
	git(t, repo, "switch", "-q", main)
	want("two commits of its own", false, "two", "one")
	want("integrated by word, not in fact", true, "two", "one")

	// Pushed: the remote-tracking branch reaches the first one.
	git(t, repo, "update-ref", "refs/remotes/origin/work", "work~1")
	want("one of them pushed", false, "two")

	// Squashed into the base: the commits stay unreachable, their content does not.
	git(t, repo, "merge", "-q", "--squash", "work")
	git(t, repo, "commit", "-qm", "one and two")
	want("squashed, nobody said so", false, "two")
	want("squashed", true)

	if _, err := UnmergedCommits(ctx, repo, "-bad", false); err == nil {
		t.Error("a name that is not a branch must be refused")
	}
	if _, err := UnmergedCommits(ctx, repo, "absent", false); err == nil {
		t.Error("a branch the repository has not must be an error, not an empty list")
	}
}

// A conflict with the base proves nothing: the commits are still named.
func TestUnmergedCommitsKeepsWhatConflicts(t *testing.T) {
	ctx := context.Background()
	repo := newRepo(t)
	main := Display(ctx, repo)
	git(t, repo, "switch", "-qc", "work")
	write(t, filepath.Join(repo, "f.txt"), "theirs\n")
	git(t, repo, "commit", "-qam", "theirs")
	git(t, repo, "switch", "-q", main)
	write(t, filepath.Join(repo, "f.txt"), "ours\n")
	git(t, repo, "commit", "-qam", "ours")
	if got, err := UnmergedCommits(ctx, repo, "work", true); err != nil || len(got) != 1 {
		t.Errorf("got %v %v, want the one commit", got, err)
	}
}
