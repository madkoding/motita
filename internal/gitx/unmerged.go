package gitx

import (
	"context"
	"strings"
)

// UnmergedCommits lists the commits that would exist nowhere else once the local branch is deleted:
// the ones no other local branch, no remote-tracking branch and not the checkout at dir can reach.
// It is the proof ForceDeleteBranch asks its caller for.
//
// A squash or a rebase leaves the branch's own commits unreachable although every line of them is on
// the base. squashed says the caller knows the branch's work was integrated somewhere, and then a
// branch that would change nothing if it were merged into the checkout at dir has none either.
func UnmergedCommits(ctx context.Context, dir, branch string, squashed bool) ([]Commit, error) {
	if err := refName(branch); err != nil {
		return nil, err
	}
	ref := "refs/heads/" + branch
	out, err := noGitOr(ctx, "could not read the branch's own commits", dir, "log", "--format=%h\t%s",
		ref, "--not", "HEAD", "--exclude="+branch, "--branches", "--remotes")
	if err != nil {
		return nil, err
	}
	if squashed && changesNothing(ctx, dir, ref) {
		return nil, nil
	}
	return parseCommits(out), nil
}

// changesNothing says merging ref into the checkout's HEAD would leave its tree as it is: every
// change ref carries is already there. A conflict, or a git too old to try, proves nothing.
func changesNothing(ctx context.Context, dir, ref string) bool {
	merged, err := execute(ctx, dir, "merge-tree", "--write-tree", "HEAD", ref)
	if err != nil {
		return false
	}
	tree, _ := execute(ctx, dir, gitRevParse, "HEAD^{tree}")
	return tree != "" && strings.TrimSpace(merged) == tree
}
