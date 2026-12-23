package agent

import "context"

// roundParts is where each action of a round starts in its output, and the error each gave.
type roundParts struct {
	start []int
	errs  []error
}

// begin marks where the i-th action's output starts, and returns the round's error before it.
func (rr *roundRun) begin(i int) error {
	if rr.parts != nil {
		rr.parts.start[i] = rr.sb.Len()
	}
	return rr.lastErr
}

// end keeps the error the i-th action gave, if it gave one.
func (rr *roundRun) end(i int, before error) {
	if rr.parts != nil && rr.lastErr != before {
		rr.parts.errs[i] = rr.lastErr
	}
}

// runEach runs actions as ONE round - reads side by side, the questions asked together - and
// returns what each one printed, with the error it gave, in the order given.
func (a *Agent) runEach(ctx context.Context, actions []Command, mem *workMemory, round int) []string {
	rr := &roundRun{a: a, ctx: ctx, mem: mem, round: round,
		parts: &roundParts{start: make([]int, len(actions)), errs: make([]error, len(actions))}}
	rr.runAll(actions)
	all := rr.sb.String()
	outs := make([]string, len(actions))
	for i := range actions {
		end := len(all)
		if i+1 < len(actions) {
			end = rr.parts.start[i+1]
		}
		outs[i] = all[rr.parts.start[i]:end]
		if err := rr.parts.errs[i]; err != nil {
			outs[i] += "\n" + err.Error()
		}
	}
	return outs
}
