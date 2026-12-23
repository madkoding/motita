package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/madkoding/motita/internal/gitx"
)

// previewOf is what the gateway says deleting the session would discard, and keep.
func lossPreviewOf(t *testing.T, srv *Server, id string) (p struct {
	Changes []gitx.Change `json:"changes"`
	Count   int           `json:"count"`
	Kept    []branchWork  `json:"kept_branches"`
}) {
	t.Helper()
	w := get(t, srv, "/v1/sessions/"+id+"/deletion-preview", testToken)
	if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil || w.Code != http.StatusOK {
		t.Fatalf("preview: %d %s", w.Code, w.Body)
	}
	return p
}

// plainSession is an isolated session of a plain folder holding the repositories api and web.
func plainSession(t *testing.T) (srv *Server, fs *fakeService, dir string, ss SessionStatus) {
	t.Helper()
	srv = newTestServer(t, &fakeService{})
	ws := t.TempDir()
	fs = withProjectsAndFake(t, srv, ws)
	pid, dir := plainProject(t, srv, ws, "services")
	for _, rel := range []string{"api", "group/web"} {
		d := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		gitInit(t, d)
	}
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	w := post(t, srv, "/v1/sessions", `{"project_id":"`+pid+`","isolate":true}`, testToken)
	if err := json.Unmarshal(w.Body.Bytes(), &ss); err != nil || w.Code != http.StatusCreated {
		t.Fatalf("create session: %d %s", w.Code, w.Body)
	}
	return srv, fs, dir, ss
}

// Commits made after the pull request was pushed are in no other place: the merge releases the
// checkout and the branch stays with them.
func TestAMergeKeepsTheBranchOfCommitsNobodyPushed(t *testing.T) {
	ctx := context.Background()
	srv, _, ss := isolatedPRSession(t, "")
	c, p := srv.sessions[ss.ID], srv.projectOf(ss.ProjectID)
	commitFile(t, ss.Workspace, "work.txt", "w\n", "feat: the work")
	commitFile(t, p.Dir, "work.txt", "w\n", "feat: the work (#7)")
	commitFile(t, ss.Workspace, "later.txt", "l\n", "feat: after the push")
	late := gitOut(t, ss.Workspace, "rev-parse", "HEAD")

	if kept := lossPreviewOf(t, srv, ss.ID).Kept; len(kept) != 1 || kept[0].Branch != sessionBranch(ss.ID) ||
		len(kept[0].Commits) != 2 || kept[0].Commits[0].Subject != "feat: after the push" {
		t.Errorf("the preview names the commits that stay on the branch: %+v", kept)
	}
	srv.finishMerge(ctx, c, "", 7, "sha", "main")
	if !c.status().WorktreeReleased {
		t.Fatal("the clean checkout is still given back")
	}
	if got := gitOut(t, p.Dir, "branch", "--format=%(refname:short)", "--contains", late); got != sessionBranch(ss.ID) {
		t.Errorf("the late commit is on %q, want the session's branch", got)
	}
}

// Integrating a plain folder's session moves one repository and leaves another behind (a conflict):
// the session goes on, and deleting it later takes the merged branch and keeps the other one.
func TestAnIntegrationThatLeavesARepositoryBehindIsNotDone(t *testing.T) {
	ctx := context.Background()
	srv, fs, dir, ss := plainSession(t)
	branch := sessionBranch(ss.ID)
	api, web := filepath.Join(dir, "api"), filepath.Join(dir, "group", "web")
	commitFile(t, filepath.Join(ss.Workspace, "api"), "a.txt", "a\n", "feat: api")
	commitFile(t, filepath.Join(ss.Workspace, "group", "web"), "w.txt", "w\n", "feat: web")
	fs.task = func(context.Context, string, func(string, ...any)) (string, error) {
		mustRun(t, "git", "-C", api, "merge", "--no-ff", "-qm", "integrate", branch)
		return "api merged; web met a conflict", nil
	}
	collect(t, srv, http.MethodPost, sessionPath(srv, ss.ID, "/merge"), "{}")
	waitForNoRun(t, srv)
	if st := statusOf(t, srv, ss.ID); st.Merged || !st.Mergeable {
		t.Fatalf("web is not integrated, so the session is not, and can be again: %+v", st)
	}
	if kept := lossPreviewOf(t, srv, ss.ID).Kept; len(kept) != 1 || kept[0].Repo != filepath.Join("group", "web") {
		t.Errorf("the preview names the repository whose branch stays: %+v", kept)
	}
	// Even marked as merged, by whatever path, the branch with work stays.
	srv.sessions[ss.ID].setMerged("sha")
	if rec := doDelete(t, srv, "/v1/sessions/"+ss.ID); rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body)
	}
	if gitx.BranchExists(ctx, api, branch) || !gitx.BranchExists(ctx, web, branch) {
		t.Error("the integrated branch goes and the one with work stays")
	}
}

// What a session leaves at the top of a plain folder's session is in no repository: it is listed,
// it refuses the deletion, and only the person's word discards it.
func TestLooseFilesAndNewRepositoriesOfASessionAreNotLostSilently(t *testing.T) {
	srv, _, dir, ss := plainSession(t)
	if p := lossPreviewOf(t, srv, ss.ID); p.Count != 0 {
		t.Fatalf("a fresh session holds nothing of its own (the links are the project's): %+v", p)
	}
	fresh := filepath.Join(ss.Workspace, "new-service")
	if err := os.MkdirAll(filepath.Join(ss.Workspace, ".npm"), 0o755); err != nil { // a tool's home, not work
		t.Fatal(err)
	}
	if err := os.MkdirAll(fresh, 0o755); err != nil {
		t.Fatal(err)
	}
	gitInit(t, fresh)
	for _, rel := range []string{"report.md", filepath.Join("group", "notes.txt")} {
		if err := os.WriteFile(filepath.Join(ss.Workspace, rel), []byte("hours\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{filepath.Join("group", "notes.txt"), "new-service" + string(filepath.Separator), "report.md"}
	p := lossPreviewOf(t, srv, ss.ID)
	var got []string
	for _, ch := range p.Changes {
		got = append(got, ch.Path)
	}
	if p.Count != 3 || strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("listed %v, want %v", got, want)
	}
	if rec := doDelete(t, srv, "/v1/sessions/"+ss.ID); rec.Code != http.StatusConflict {
		t.Fatalf("loose work must refuse the deletion: %d %s", rec.Code, rec.Body)
	}
	srv.sessions[ss.ID].setMerged("sha")
	srv.releaseMergedWorktree(srv.sessions[ss.ID])
	if _, err := os.Stat(filepath.Join(ss.Workspace, "report.md")); err != nil {
		t.Fatal("a merge must not take it either")
	}
	if rec := doDelete(t, srv, "/v1/sessions/"+ss.ID+"?force=1"); rec.Code != http.StatusNoContent {
		t.Fatalf("a confirmed discard: %d %s", rec.Code, rec.Body)
	}
	if _, err := os.Stat(filepath.Join(dir, "README.md")); err != nil {
		t.Error("the project's own loose file, linked in the session, must still be there")
	}
}

// A folder of the session that cannot be listed is not an empty one.
func TestLooseWorkReportsAFolderItCannotRead(t *testing.T) {
	ws := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "group"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	worktrees := [][2]string{{"/repo", filepath.Join(ws, "group", "web")}}
	if _, err := looseWork("/project", ws, worktrees); err == nil {
		t.Error("the folder that holds the repository is not a folder: an error is expected")
	}
}

// Deleting a plain project with its folder stops on the commits of a repository found in it that has
// a remote, and one that cannot be read is said instead of taken for empty.
func TestDeletingAPlainProjectNamesWhatItsRepositoriesHold(t *testing.T) {
	ctx := context.Background()
	srv := newTestServer(t, &fakeService{})
	ws := t.TempDir()
	withProjects(t, srv, ws)
	pid, dir := plainProject(t, srv, ws, "proj")
	api := filepath.Join(dir, "api")
	repoWithOrigin(t, ws, api)
	path := "/v1/projects/" + pid + "?folder=delete"
	commitFile(t, api, "later.txt", "l\n", "feat: not pushed")

	if lost := srv.lostWithProject(ctx, srv.projectOf(pid), false); len(lost) != 0 {
		t.Errorf("the folder stays, so nothing is lost: %v", lost)
	}
	lost := srv.lostWithProject(ctx, srv.projectOf(pid), true)["api"]
	if len(lost) != 1 || lost[0].Kind != "unpublished" || !strings.HasPrefix(lost[0].Path, "api: ") {
		t.Errorf("lost = %+v", lost)
	}
	if w := send(t, srv, http.MethodDelete, path, testToken, ""); w.Code != http.StatusConflict {
		t.Fatalf("an unpublished commit must stop the deletion: %d %s", w.Code, w.Body)
	}
	old := worktreeInspectList
	worktreeInspectList = func(context.Context, string) ([]gitx.Change, error) { return nil, errors.New("gone") }
	lost = srv.lostWithProject(ctx, srv.projectOf(pid), true)["api"]
	worktreeInspectList = old
	if len(lost) != 1 || lost[0].Kind != "unreadable" {
		t.Errorf("a repository that cannot be read: %+v", lost)
	}
	if w := send(t, srv, http.MethodDelete, path+"&force=1", testToken, ""); w.Code != http.StatusNoContent {
		t.Fatalf("a confirmed deletion: %d %s", w.Code, w.Body)
	}
	if srv.lostWithProject(ctx, nil, true) == nil {
		t.Error("no project loses nothing")
	}
}
