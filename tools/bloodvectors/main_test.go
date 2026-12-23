package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// The committed vectors are what Go answers today. When this fails, a ported package changed:
// run `go run ./tools/bloodvectors blood/testdata` and bring the change to its Blood port.
func TestTheCommittedVectorsAreFresh(t *testing.T) {
	for name, want := range files() {
		got, err := os.ReadFile(filepath.Join("..", "..", "blood", "testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("blood/testdata/%s is stale: run go run ./tools/bloodvectors blood/testdata", name)
		}
	}
}

func TestRunWritesEveryModule(t *testing.T) {
	dir := t.TempDir()
	var errOut bytes.Buffer
	if code := run([]string{dir}, &errOut); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != len(modules()) {
		t.Errorf("wrote %d files, want %d (%v)", len(entries), len(modules()), err)
	}
}

func TestRunSaysWhatIsWrong(t *testing.T) {
	var errOut bytes.Buffer
	if code := run(nil, &errOut); code != 2 || errOut.Len() == 0 {
		t.Errorf("no directory: exit %d, %q", code, errOut.String())
	}
	errOut.Reset()
	if code := run([]string{filepath.Join(t.TempDir(), "missing")}, &errOut); code != 1 || errOut.Len() == 0 {
		t.Errorf("a directory that does not exist: exit %d, %q", code, errOut.String())
	}
}

func TestMainExitsWithTheCodeOfTheRun(t *testing.T) {
	args, code := os.Args, -1
	exit = func(c int) { code = c }
	t.Cleanup(func() { os.Args, exit = args, os.Exit })
	os.Args = []string{"bloodvectors", t.TempDir()}
	if main(); code != 0 {
		t.Errorf("exit %d", code)
	}
}
