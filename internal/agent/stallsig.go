package agent

import "regexp"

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
