package gateway

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/madkoding/motita/internal/gitx"
)

// WHAT WOULD BE LOST. One answer, asked by every deletion: the previews of a session and of a
// project, the deletions themselves and the release of a merged session's checkout. A preview and a
// removal that each looked for themselves is how work was deleted without a word: a file at the top
// of a plain folder's session, commits made after the pull request was pushed.

// lostIn is what removing the checkout at dir takes with it: its uncommitted changes and, when the
// repository goes too (whole), the commits no remote has. The paths are relative to root.
func lostIn(ctx context.Context, root, dir string, whole bool) ([]gitx.Change, error) {
	changes, err := worktreeInspectList(ctx, dir)
	if err != nil {
		return nil, err
	}
	rel, _ := filepath.Rel(root, dir)
	for i := range changes {
		changes[i].Path = filepath.Join(rel, changes[i].Path)
	}
	if !whole {
		return changes, nil
	}
	n, err := gitx.UnpublishedCommits(ctx, dir)
	if err != nil {
		return nil, err
	}
	if n > 0 {
		changes = append(changes, gitx.Change{Kind: "unpublished",
			Path: fmt.Sprintf("%s: %d commit(s) no remote has", rel, n)})
	}
	return changes, nil
}

// looseWork is what a session of a plain project folder holds outside the worktrees in it: the files,
// folders and new repositories made there. They are in no repository of the project, so they go with
// the folder. The links to the project's own loose files are not the session's.
func looseWork(projectDir, workspace string, worktrees [][2]string) ([]gitx.Change, error) {
	var repos []string
	for _, wt := range worktrees {
		rel, _ := filepath.Rel(workspace, wt[1])
		repos = append(repos, rel)
	}
	var loose []gitx.Change
	err := walkLoose(workspace, repos, func(rel string, e os.DirEntry) {
		target, _ := os.Readlink(filepath.Join(workspace, rel))
		if target == filepath.Join(projectDir, rel) || gitx.IsToolHome(rel) {
			return
		}
		if e.IsDir() {
			rel += string(filepath.Separator)
		}
		loose = append(loose, gitx.Change{Path: rel, Kind: "untracked", Code: "??"})
	})
	return loose, err
}

// branchWork is a session's branch in one repository, and the commits that are nowhere but on it.
type branchWork struct {
	// Repo is the repository's folder inside the session's checkout, empty for the checkout itself.
	Repo    string        `json:"repo,omitempty"`
	Branch  string        `json:"branch"`
	Commits []branchEntry `json:"commits"`

	dir string
	err error
}

// branchEntry is one commit, as the preview lists it.
type branchEntry struct {
	SHA     string `json:"sha"`
	Subject string `json:"subject"`
}

// loose says deleting the branch loses nothing: every commit of it was read and is somewhere else.
func (b branchWork) loose() bool { return b.err == nil && len(b.Commits) == 0 }

// branchWorkOf is what the session's branch holds in the repository at dir, whose worktree is at path
// inside workspace. integrated says the session's work was merged, so a squash counts as merged too.
func branchWorkOf(ctx context.Context, dir, workspace, path, branch string, integrated bool) branchWork {
	b := branchWork{Branch: branch, dir: dir}
	if path != workspace {
		b.Repo, _ = filepath.Rel(workspace, path)
	}
	commits, err := gitx.UnmergedCommits(ctx, dir, branch, integrated)
	for _, c := range commits {
		b.Commits = append(b.Commits, branchEntry(c))
	}
	b.err = err
	return b
}

// branchesOf is what the session's branch holds in every repository of its checkout.
func branchesOf(ctx context.Context, release worktreeRelease, branch string, integrated bool) []branchWork {
	worktrees := release.Repos
	if !release.Nested {
		worktrees = append([][2]string{{release.ProjectDir, release.Workspace}}, worktrees...)
	}
	var out []branchWork
	for _, wt := range worktrees {
		out = append(out, branchWorkOf(ctx, wt[0], release.Workspace, wt[1], branch, integrated))
	}
	return out
}

// nothingLeftToIntegrate says no repository of the session's checkout has a commit of the session
// that is not integrated.
func (s *Server) nothingLeftToIntegrate(ctx context.Context, c *conversation) bool {
	release := s.inspectWorktree(c)
	if release.Workspace == "" {
		return true // the session works in the project's own folder
	}
	return !slices.ContainsFunc(branchesOf(ctx, release, sessionBranch(c.id), true),
		func(b branchWork) bool { return len(b.Commits) > 0 })
}

// lostWithProject is what deleting p takes with it in each of its repositories, by the repository's
// folder: the worktrees of the shared ones always go; a clone, and a repository found in a plain
// folder, only with the folder (wipe), and then the commits no remote has go too. One that never had
// a remote had nowhere to publish them: the folder's own confirmation covers it. The project's own
// folder is asked about apart (wipeProblem).
func (s *Server) lostWithProject(ctx context.Context, p *Project, wipe bool) map[string][]gitx.Change {
	out := map[string][]gitx.Change{}
	if p == nil {
		return out
	}
	note := func(rel, dir string, whole bool) {
		lost, err := lostIn(ctx, p.Dir, dir, whole)
		if err != nil {
			// Not proven to be empty: said, so the deletion waits for the person's word.
			lost = []gitx.Change{{Kind: "unreadable", Path: rel + ": " + err.Error()}}
		}
		if len(lost) > 0 {
			out[rel] = lost
		}
	}
	for _, repo := range p.Repos {
		if repo.Shared {
			note(repo.relPath(p.Dir), p.repoPath(repo), false)
		} else if s.goesWithProject(p, repo, wipe) {
			note(repo.relPath(p.Dir), repo.Dir, true)
		}
	}
	if wipe {
		for _, f := range foundRepos(ctx, p) {
			note(f.rel, f.dir, gitx.HasRemote(ctx, f.dir))
		}
	}
	return out
}
