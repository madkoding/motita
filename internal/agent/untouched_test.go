package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// gateMarker is a gate line that records, outside the workspace, that the gate ran: a file
// written inside would itself change the tree the test measures.
func gateMarker(t *testing.T) (line, path string) {
	t.Helper()
	path = filepath.Join(t.TempDir(), "gate-ran")
	return "echo ran >> " + path, path
}

// TestAnAnswerOverAnUntouchedTreeDoesNotRunTheProjectGate: reported from real use, "it takes long
// and does nothing". A request that only needed an answer read the code and claimed done, and the
// project's whole gate ran before the answer for a tree nobody touched. The claim is now accepted
// without it, and the verdict says why in words.
func TestAnAnswerOverAnUntouchedTreeDoesNotRunTheProjectGate(t *testing.T) {
	line, marker := gateMarker(t)
	s := &scriptServer{execute: func(round int, _ string) string {
		return step(true, "cat README.md")
	}}
	_, result, err := runScript(t, s, "unused", projectGate(t, line))
	if err != nil || !result.Pass {
		t.Fatalf("an answer must pass: err=%v reason=%s", err, result.Reason)
	}
	if _, statErr := os.Stat(marker); statErr == nil {
		t.Error("the project's gate ran over a tree nobody touched")
	}
	if result.Validation == nil || result.Validation.Reason != untouchedReason {
		t.Errorf("the verdict must say no file changed: %+v", result.Validation)
	}
}

// TestAChangeIsStillJudgedByTheProjectGate: the shortcut is for a tree the run never changed.
func TestAChangeIsStillJudgedByTheProjectGate(t *testing.T) {
	line, marker := gateMarker(t)
	s := &scriptServer{execute: func(round int, _ string) string {
		return step(true, "echo feature > feature.txt")
	}}
	_, result, err := runScript(t, s, "unused", projectGate(t, line))
	if err != nil || !result.Pass {
		t.Fatalf("err=%v reason=%s", err, result.Reason)
	}
	if _, statErr := os.Stat(marker); statErr != nil {
		t.Error("a change must be judged by the project's gate")
	}
}

// TestAChangePutBackIsStillJudgedByTheProjectGate: a run that changed a file in one round and
// put it back in the next ends on the starting tree, but it did change it: the gate judges it.
func TestAChangePutBackIsStillJudgedByTheProjectGate(t *testing.T) {
	line, marker := gateMarker(t)
	s := &scriptServer{execute: func(round int, _ string) string {
		if round == 1 {
			return step(false, "echo draft > draft.txt")
		}
		return step(true, "rm draft.txt")
	}}
	_, result, err := runScript(t, s, "unused", projectGate(t, line))
	if err != nil || !result.Pass {
		t.Fatalf("err=%v reason=%s", err, result.Reason)
	}
	if _, statErr := os.Stat(marker); statErr != nil {
		t.Error("a run that changed the tree must be judged by the gate, even with the change undone")
	}
}

// TestAConfiguredCheckRunsOverAnUntouchedTree: a check written into the configuration states what
// the task must achieve, and an untouched tree failing it is the point. It is never skipped.
func TestAConfiguredCheckRunsOverAnUntouchedTree(t *testing.T) {
	s := &scriptServer{execute: func(round int, _ string) string {
		if round == 1 {
			return step(true, "cat README.md")
		}
		return step(true, "echo done > result.txt")
	}}
	_, result, err := runScript(t, s, "test -s result.txt", inRepo(t))
	if err != nil || !result.Pass {
		t.Fatalf("err=%v reason=%s", err, result.Reason)
	}
	if len(s.executes) != 2 {
		t.Fatalf("the configured check must refuse the first claim: rounds = %d, want 2", len(s.executes))
	}
	if strings.Contains(result.Reason, untouchedReason) {
		t.Errorf("a configured check must not be skipped: %s", result.Reason)
	}
}
