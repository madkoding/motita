package gateway

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// These tests hold how many git processes a question costs. The page asks how many runs are in
// flight every few seconds, and each session used to answer with a full reading of its checkout:
// several processes per session, for one number that is in memory.

// loggedGit puts a git in front of the real one that notes every command it is asked for, and
// returns how to read the notes.
func loggedGit(t *testing.T) func() []string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the git in front is a shell script")
	}
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is not installed")
	}
	dir := t.TempDir()
	log := filepath.Join(dir, "log")
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> '" + log + "'\nexec '" + git + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func() []string {
		out, _ := os.ReadFile(log)
		return strings.FieldsFunc(string(out), func(r rune) bool { return r == '\n' })
	}
}

// naming keeps the commands that hold what.
func naming(commands []string, what string) []string {
	var out []string
	for _, c := range commands {
		if strings.Contains(c, what) {
			out = append(out, c)
		}
	}
	return out
}

func repoWithACommit(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	gitInit(t, repo)
	return repo
}

func TestCountingTheRunsInFlightStartsNoGit(t *testing.T) {
	srv := newTestServer(t, &fakeService{})
	conv, _ := srv.lookup(DefaultSession)
	conv.stateMu.Lock()
	conv.workspace, conv.running = repoWithACommit(t), true
	conv.stateMu.Unlock()
	commands := loggedGit(t)
	if n := srv.runningHere(); n != 1 {
		t.Fatalf("running = %d, want 1", n)
	}
	// A person's terminal holds the run slot too, and it is not a run.
	conv.stateMu.Lock()
	conv.terminal = &terminalHold{}
	conv.stateMu.Unlock()
	n := srv.runningHere()
	conv.stateMu.Lock()
	conv.running, conv.terminal = false, nil
	conv.stateMu.Unlock()
	if n != 0 {
		t.Fatalf("running = %d with a terminal open, want 0", n)
	}
	if got := commands(); len(got) != 0 {
		t.Fatalf("counting started git %d times: %q", len(got), got)
	}
}

func TestAStatusReadsEachRepositoryOnce(t *testing.T) {
	c := &conversation{id: "s", workspace: repoWithACommit(t)}
	commands := loggedGit(t)
	if st := c.status(); st.Changes != 0 || st.PRReady || st.Branch != "main" {
		t.Fatalf("a clean repository on its default branch: %+v", st)
	}
	for _, question := range []string{"--show-toplevel", "status --porcelain"} {
		if got := naming(commands(), question); len(got) != 1 {
			t.Errorf("%q was asked %d times, want 1: %q", question, len(got), got)
		}
	}
}

// One session whose checkout is slow, or busy with something else, must not hold the others.
func TestTheSessionsOfTheListAreReadAtOnce(t *testing.T) {
	held := &conversation{id: "a", workspace: repoWithACommit(t)}
	free := &conversation{id: "b", workspace: repoWithACommit(t)}
	commands := loggedGit(t)
	held.stateMu.Lock()
	done := make(chan []SessionStatus, 1)
	go func() { done <- statusesOf([]*conversation{held, free}) }()
	deadline := time.Now().Add(10 * time.Second)
	for len(naming(commands(), free.workspace)) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	read := len(naming(commands(), free.workspace)) > 0
	held.stateMu.Unlock()
	if out := <-done; len(out) != 2 || out[0].ID != "a" || out[1].ID != "b" {
		t.Fatalf("statuses = %+v, want one per session in the order asked", out)
	}
	if !read {
		t.Fatal("the second session waited for the first")
	}
}

func TestATitleIsReadWithoutGit(t *testing.T) {
	srv := newTestServer(t, &fakeService{})
	conv, _ := srv.lookup(DefaultSession)
	conv.stateMu.Lock()
	conv.workspace, conv.title = repoWithACommit(t), "tidy up"
	conv.stateMu.Unlock()
	commands := loggedGit(t)
	if got := conv.titleNow(); got != "tidy up" {
		t.Fatalf("title = %q", got)
	}
	if got := commands(); len(got) != 0 {
		t.Fatalf("reading a title started git: %q", got)
	}
}
