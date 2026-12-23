package agent

import (
	"fmt"
	"regexp"
	"slices"
)

// The parts of a command's output that change on every run while the run itself does not:
// timestamps, durations and long numbers (pids, ports, byte counts). `go test` printing 0.12s
// and then 0.14s is the same round. Small integers are kept, since "3 failed" turning into
// "2 failed" is progress.
var (
	stallDate     = regexp.MustCompile(`\d{4}-\d{2}-\d{2}([T ]\d{2}:\d{2}(:\d{2})?(\.\d+)?(Z|[+-]\d{2}:?\d{2})?)?`)
	stallClock    = regexp.MustCompile(`\b\d{1,2}:\d{2}(:\d{2})?(\.\d+)?\b`)
	stallDuration = regexp.MustCompile(`\b(\d+(\.\d+)?(ns|µs|us|ms|s|m|h))+\b`)
	stallNumber   = regexp.MustCompile(`\d+\.\d+|\d{5,}`)
)

// stallOutput is a round's output with what changes between identical rounds blanked, for the
// signature the stall check compares.
func stallOutput(out string) string {
	out = stallDate.ReplaceAllString(out, "<date>")
	out = stallClock.ReplaceAllString(out, "<time>")
	out = stallDuration.ReplaceAllString(out, "<dur>")
	return stallNumber.ReplaceAllString(out, "<n>")
}

// cycleWindow is how many earlier progress rounds a round is compared with to tell a cycle.
const cycleWindow = 4

// stallWatch counts the rounds that repeat an earlier one, in both modes.
type stallWatch struct {
	repeats int
	// recent are the signatures of the last cycleWindow rounds, oldest first.
	recent []string
}

// note takes the signature of a round, what it ran and printed. A round that is one of the last few
// again counts as a repeat: a run going A, B, A, B is as stuck as one going A, A, A, and used to
// spend the whole budget on it. idle says that the round did nothing, whatever it asked for.
func (w *stallWatch) note(signature string, idle bool) {
	if seen := slices.Contains(w.recent, signature); seen || idle {
		w.repeats++
	} else {
		w.repeats = 0
	}
	w.recent = append(w.recent, signature)
	if len(w.recent) > cycleWindow {
		w.recent = w.recent[1:]
	}
}

// stallReason is what a run that stalled ends with.
func (w *stallWatch) stallReason() string {
	return fmt.Sprintf("the run stalled: the same actions produced the same output %d rounds in a row "+
		"without the task being reported done. Rephrase the request, or split it into smaller tasks", w.repeats+1)
}
