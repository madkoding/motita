package gateway

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/madkoding/motita/internal/config"
	"github.com/madkoding/motita/internal/gitx"
)

// The branches of the pull request, deletion and local model code that no other test goes through.

func TestTheLocalModelLivesInMotitasFolder(t *testing.T) {
	if got := localDir(); got != filepath.Join(config.Dir(), "local") {
		t.Errorf("localDir = %q", got)
	}
}

// With no base told, it is the project's main branch; a checkout on another branch is left alone.
func TestSyncingLeavesACheckoutOnAnotherBranchAlone(t *testing.T) {
	srv, _, ss, c := connected(t)
	p := srv.projectOf(ss.ProjectID)
	mustRun(t, "git", "-C", p.Dir, "checkout", "-q", "-b", "somewhere-else")
	before := projectRev(context.Background(), p.Dir)
	srv.syncProject(context.Background(), c, "")
	if after := projectRev(context.Background(), p.Dir); after != before {
		t.Errorf("the checkout moved: %s to %s", before, after)
	}
}

// Work that cannot be read is never reported as none.
func TestWorkThatCannotBeReadIsAnError(t *testing.T) {
	old := worktreeInspectList
	defer func() { worktreeInspectList = old }()
	worktreeInspectList = func(context.Context, string) ([]gitx.Change, error) { return nil, errors.New("no") }
	release := worktreeRelease{Workspace: "/x", Repos: [][2]string{{"/x", "/x/y"}}}
	if lost, err := lostWithCheckout(context.Background(), release); err == nil {
		t.Errorf("lost = %v, and no error", lost)
	}

	worktreeInspectList = func(context.Context, string) ([]gitx.Change, error) { return nil, nil }
	t.Setenv("PATH", "") // no git to count the commits with
	if lost, err := lostIn(context.Background(), "/x", t.TempDir(), true); err == nil {
		t.Errorf("unpublished = %v, and no error", lost)
	}
}

func TestASessionInTheProjectsOwnFolderHasNothingLeftToIntegrate(t *testing.T) {
	srv, _, ss := prSessionOf(t, "", false)
	if !srv.nothingLeftToIntegrate(context.Background(), srv.sessions[ss.ID]) {
		t.Error("a session with no checkout of its own has something to integrate")
	}
}

// A worktree of the autopilot's that cannot be removed does not keep its session.
func TestAFixWhoseWorktreeStaysIsStillForgotten(t *testing.T) {
	srv, _, ss := isolatedPRSession(t, "")
	c, p := srv.sessions[ss.ID], srv.projectOf(ss.ProjectID)
	old := worktreeRemove
	worktreeRemove = func(context.Context, string, string, bool) error { return errors.New("git said no") }
	defer func() { worktreeRemove = old }()
	workspace := srv.opts.WorkspaceDir
	srv.opts.WorkspaceDir = "" // nothing may be removed as a directory either
	srv.discardFixSession(c, *p, sessionBranch(c.id))
	srv.opts.WorkspaceDir = workspace
	if _, ok := srv.lookup(ss.ID); ok {
		t.Error("the session was kept")
	}
}
