package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// The committed vectors are what Go answers today. When this fails, a ported package changed:
// run `go run ./tools/bloodvectors` and bring the change to its Blood port.
func TestTheCommittedVectorsAreFresh(t *testing.T) {
	for name, want := range files() {
		got, err := os.ReadFile(filepath.Join("..", "..", "blood", "testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("blood/testdata/%s is stale: run go run ./tools/bloodvectors", name)
		}
	}
}

// inFreshRoot moves the test to an empty repository root with a folder for the vectors.
func inFreshRoot(t *testing.T) {
	t.Helper()
	t.Chdir(t.TempDir())
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
}

func TestRunWritesEveryModule(t *testing.T) {
	inFreshRoot(t)
	var errOut bytes.Buffer
	if code := run(&errOut); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != len(modules()) {
		t.Errorf("wrote %d files, want %d (%v)", len(entries), len(modules()), err)
	}
}

func TestRunSaysWhatIsWrong(t *testing.T) {
	t.Chdir(t.TempDir())
	var errOut bytes.Buffer
	if code := run(&errOut); code != 1 || errOut.Len() == 0 {
		t.Errorf("outside the repository: exit %d, %q", code, errOut.String())
	}
}

func TestMainExitsWithTheCodeOfTheRun(t *testing.T) {
	inFreshRoot(t)
	code := -1
	exit = func(c int) { code = c }
	t.Cleanup(func() { exit = os.Exit })
	if main(); code != 0 {
		t.Errorf("exit %d", code)
	}
}
