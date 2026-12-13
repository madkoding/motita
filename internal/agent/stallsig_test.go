package agent

import "testing"

// TestStallOutputIgnoresTimings: two runs of the same command that differ only in timings, dates
// and long numbers have the same signature; a changed count does not.
func TestStallOutputIgnoresTimings(t *testing.T) {
	same := [][2]string{
		{"ok  \tpkg\t0.12s", "ok  \tpkg\t0.31s"},
		{"done in 120ms", "done in 98ms"},
		{"took 1m2.5s", "took 1m7s"},
		{"2026-12-13T10:00:01Z started", "2026-12-14T11:22:33Z started"},
		{"at 10:00:01 ok", "at 11:59:59 ok"},
		{"pid 123456 listening", "pid 654321 listening"},
	}
	for _, c := range same {
		if stallOutput(c[0]) != stallOutput(c[1]) {
			t.Errorf("%q and %q should share a signature: %q vs %q",
				c[0], c[1], stallOutput(c[0]), stallOutput(c[1]))
		}
	}
	if stallOutput("3 failed") == stallOutput("2 failed") {
		t.Error("a changed small count is progress and must not be blanked")
	}
}

// TestAStallWithChangingTimingsIsCounted: rounds that repeat the same command and differ only in
// the time the output reports count as repeats.
func TestAStallWithChangingTimingsIsCounted(t *testing.T) {
	r := &taskRun{a: &Agent{}, mem: &workMemory{}}
	action := Action{Actions: []Command{{Kind: "shell", Command: "go test ./..."}}}
	if r.stalled(action, "ok  \tpkg\t0.12s") {
		t.Fatal("the first round cannot be a stall")
	}
	r.stalled(action, "ok  \tpkg\t0.15s")
	if r.repeats != 1 {
		t.Errorf("repeats = %d, want the second round with a different timing counted", r.repeats)
	}
}
