package agent

import (
	"fmt"
	"strings"

	"github.com/madkoding/motita/internal/llm"
)

// WHAT A DIRECT RUN LEAVES BEHIND WHILE IT WORKS. The conversation lives in memory only: a restart
// used to begin the request again from nothing, with the changes of the first life on disk and nobody
// to say why. One line per round goes to the pending turn, as the phased rounds do, and a run that
// finds such lines for its request starts from them.

// trailCall is how much of one call the trail keeps, and trailWords how much of the words before it.
const (
	trailCall  = 120
	trailWords = 160
)

// resumed is what the request is followed by when an earlier life of this run left a trail.
func (r *directRun) resumed() string {
	prior := r.a.workSoFar(r.t)
	if prior == "" {
		return ""
	}
	r.trail = []string{prior}
	return "\n\n---\n" + resumedNote(prior)
}

// noteTrail records what a round did: the model's words, which say why, and its calls.
func (r *directRun) noteTrail(reply llm.Reply) {
	calls := make([]string, 0, len(reply.Calls))
	for _, tc := range reply.Calls {
		calls = append(calls, r.a.callLine(tc))
	}
	line := fmt.Sprintf("round %d: %s", r.res.Attempts, strings.Join(calls, " | "))
	if words := truncate(collapse(reply.Content), trailWords); words != "" {
		line += " (" + words + ")"
	}
	r.trail = append(r.trail, line)
	r.a.trail(r.t, r.trail)
}

// callLine names a call in one line: a command line as it is, any other tool by its name and the
// first line of what it was given, which for a file is its path.
func (a *Agent) callLine(tc llm.ToolCall) string {
	c, err := a.directCommand(tc)
	if err != nil {
		return tc.Function.Name + " (not run)"
	}
	if c.Kind == "command" {
		return truncate(collapse(c.Command), trailCall)
	}
	return c.Kind + " " + truncate(firstLineOf(c.Command), trailCall)
}
