package agent

import (
	"fmt"
	"strings"
)

// THE TURN ANCHOR. The request, what done means and the plan sit near the top of a round's prompt,
// and by the middle of a long task up to 200 KB of history comes after them: the model reads its
// latest output and has to reach back over all of it for what it was asked. The anchor repeats
// the three in a few lines at the very end, where the next decision is made.

// Caps of the anchor's lines: it reminds, the whole text is above.
const (
	anchorRequest  = 300
	anchorCriteria = 600
)

// turnAnchor is the closing reminder of a round's prompt: the request in one line, the success
// criteria, and the plan step the run is on.
func (r *taskRun) turnAnchor() string {
	var b strings.Builder
	fmt.Fprintf(&b, "- Request: %s\n", truncate(collapse(r.t.Description), anchorRequest))
	if crit := nonBlank(r.analysis.SuccessCrit); len(crit) > 0 {
		fmt.Fprintf(&b, "- Done means: %s\n", truncate(collapse(strings.Join(crit, "; ")), anchorCriteria))
	}
	if n := len(r.plan.Steps); n > 0 {
		cur := max(r.planStep, 1)
		s := r.plan.Steps[cur-1]
		fmt.Fprintf(&b, "- Plan step %d of %d: %s\n", cur, n, truncate(collapse(s.Action), anchorRequest))
	}
	return b.String()
}

// notePlanStep records the plan step a reply said it works on, by its number in the plan. A number
// the plan does not have changes nothing.
func (r *taskRun) notePlanStep(number int) {
	for i, s := range r.plan.Steps {
		if number != 0 && s.Number == number {
			r.planStep = i + 1
			return
		}
	}
}
