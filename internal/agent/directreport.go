package agent

import (
	"strings"

	"github.com/madkoding/motita/internal/anchor"
	"github.com/madkoding/motita/internal/llm"
)

// THE REPORT OF A DIRECT RUN. A run ended with the model's words and nothing else, so what feeds on the
// report of a task stood idle in this mode: the lessons kept for the next task, the suggestions the
// person is asked about, auto_apply_suggestions. After a change that passed, the summary model writes it
// from what the run did. The answer stays the one the model gave.

// logRound adds a round to the log the report is written from.
func (r *directRun) logRound(calls []llm.ToolCall, outs []string) {
	var actions []Command
	for _, tc := range calls {
		if c, err := r.a.directCommand(tc); err == nil {
			actions = append(actions, c)
		}
	}
	r.log.noteRound(r.res.Attempts, actions, strings.Join(outs, "\n"), "")
}

// account writes the report of a run that passed. A configuration that blanks the synthesis prompt has
// none.
func (r *directRun) account(v anchor.Result) {
	prompt := r.a.cfg.Prompts.Synthesize
	if prompt.System == "" || prompt.User == "" {
		return
	}
	r.a.report("synthesizing answer...")
	blocked := r.mem.blockedChecks()
	answer := "\n## What the agent answered\n" + r.res.Summary + "\n" + unvalidatedBlock(blocked)
	did := r.log.evidence(r.mem.checkRecords(), r.from.diffStat(r.ctx), answer)
	if rep := r.a.synthesizePhase(r.ctx, r.t, did, v); rep != nil {
		rep.markUnvalidated(blocked)
		rep.Summary = r.res.Summary
		r.res.Report = rep
	}
}
