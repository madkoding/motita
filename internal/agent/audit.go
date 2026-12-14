package agent

import (
	"context"
	"fmt"
	"strings"

	"github.com/madkoding/motita/internal/anchor"
	"github.com/madkoding/motita/internal/gitx"
	"github.com/madkoding/motita/internal/llm"
)

// THE CRITERIA AUDIT: a claim of "done" read against what the request was said to need.
//
// The anchor runs what the PROJECT declares, so a criterion nobody tests (a behaviour the request
// asked for, a file no check opens) passes it untouched, and the user finds the gap afterwards in
// a second request. The analysis already wrote those criteria down; this puts them back in front
// of the run once, at the claim, while fixing them costs one more round instead of one more turn.
//
// It never decides on its own: an unmet criterion is SENT BACK like a failing check, bounded by
// maxAuditChallenges, and a reply that cannot be read counts as met - a broken audit must not
// become a reason the run cannot finish.

// maxAuditChallenges bounds how many times one run is sent back over its criteria.
const maxAuditChallenges = 2

// auditCriterion is one criterion and what the run shows about it.
type auditCriterion struct {
	Criterion string `json:"criterion"`
	Met       bool   `json:"met"`
	Evidence  string `json:"evidence"`
}

// auditReply is the audit as the model returns it.
type auditReply struct {
	Criteria []auditCriterion `json:"criteria"`
}

// unmet returns the criteria the audit says are not shown.
func (ar auditReply) unmet() []auditCriterion {
	var out []auditCriterion
	for _, c := range ar.Criteria {
		if !c.Met && strings.TrimSpace(c.Criterion) != "" {
			out = append(out, c)
		}
	}
	return out
}

// auditChallenge is the note a claim sent back over unmet criteria carries into the next round.
func auditChallenge(unmet []auditCriterion) string {
	var b strings.Builder
	b.WriteString("You reported \"done\": true, but these success criteria are not shown to be met " +
		"by anything the run printed or wrote:\n")
	for _, c := range unmet {
		fmt.Fprintf(&b, "- %s", strings.TrimSpace(c.Criterion))
		if e := strings.TrimSpace(c.Evidence); e != "" {
			fmt.Fprintf(&b, " (%s)", truncate(collapse(e), 300))
		}
		b.WriteString("\n")
	}
	b.WriteString("Do the work each one needs and PROVE it in this round: run the command that shows it " +
		"or open the file that holds it. If a criterion really does not apply, say why in \"notes\" and " +
		"report \"done\": true again.")
	return b.String()
}

// auditDue says the audit is still to be spent on this run.
func (r *taskRun) auditDue() bool {
	if !r.a.cfg.Agent.CriteriaAudit || r.auditPassed || r.auditChallenges >= r.a.auditLimit() {
		return false
	}
	return len(r.analysis.SuccessCrit) >= r.a.auditMin() && r.ctx.Err() == nil
}

// gitDiffStat is gitx.DiffStat, as a variable so a test can make it fail.
var gitDiffStat = gitx.DiffStat

// evidence is what the run shows for itself, for the criteria audit and the synthesis: see
// workLog.evidence. What changed since the task began is read from the baseline snapshot when the
// run took one; without it the writes the run made are the record.
func (r *taskRun) evidence(extra string) string {
	diff := ""
	if r.before != nil {
		if out, err := gitDiffStat(r.ctx, r.before.dir, r.before.snap); err == nil {
			diff = out
		}
	}
	return r.workLog.evidence(r.mem.checkRecords(), diff, extra)
}

// auditClaim reads a claim of "done" against the success criteria and reports whether it was sent
// back. It is spent at most maxAuditChallenges times per run, and not again once it passed.
func (r *taskRun) auditClaim(action Action) bool {
	a := r.a
	if !r.auditDue() {
		return false
	}
	vars := r.baseVars()
	vars["criteria"] = "- " + strings.Join(r.analysis.SuccessCrit, "\n- ")
	notes := ""
	if strings.TrimSpace(r.mem.notes) != "" {
		notes = "## Notes the agent kept while working\n" + r.mem.notes + "\n"
	}
	// A check that could not run is put in front of the audit by name: a criterion about tests or a
	// build is not met by a run whose check never ran.
	vars["output"] = r.evidence(notes + unvalidatedBlock(r.mem.blockedChecks()))

	a.report("checking the result against what was asked...")
	text, err := a.ask(r.ctx, a.cfg.Prompts.Audit, vars, "audit")
	var reply auditReply
	if err == nil {
		err = llm.DecodeJSON(text, &reply)
	}
	if err != nil {
		a.log.Warn(r.prefix+"the criteria audit could not be read; taking the claim as it is", "error", err)
		r.auditPassed, r.unmet = true, nil
		return false
	}
	unmet := reply.unmet()
	if len(unmet) == 0 {
		r.auditPassed, r.unmet = true, nil
		r.noteCriteriaState(nil)
		return false
	}
	r.auditChallenges++
	r.noteCriteriaState(unmet)
	r.unmet = unmet
	a.report(criteriaPrefix+"%d criteria not shown; sending the run back (%d/%d)",
		len(unmet), r.auditChallenges, a.auditLimit())
	a.log.Warn(r.prefix+"done claimed over unmet criteria", "round", r.round,
		"unmet", truncate(unmet[0].Criterion, 160), "challenge", r.auditChallenges)
	r.journal = append(r.journal, roundRecord{
		round: r.round, kind: roundProgress, commands: proposedCommands(action),
		detail: auditChallenge(unmet),
	})
	return true
}

// pendingGate is the project's gate running beside the criteria audit. The audit is a model call
// of 3 to 15 seconds and the gate does not depend on it, so a claim used to pay both in a row.
type pendingGate struct {
	cancel context.CancelFunc
	done   chan struct{}
	v      anchor.Result
}

// startGate runs the gate in the background.
func (r *taskRun) startGate() *pendingGate {
	ctx, cancel := context.WithCancel(r.ctx)
	g := &pendingGate{cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(g.done)
		g.v = r.a.runGate(ctx)
	}()
	return g
}

// wait is the gate's result, once it has finished.
func (g *pendingGate) wait() anchor.Result {
	<-g.done
	g.cancel()
	return g.v
}

// discard stops the gate and waits for it to end, so nothing it started outlives the claim.
func (g *pendingGate) discard() {
	g.cancel()
	<-g.done
}

// gateBesideAudit runs the criteria audit with the gate running beside it, and reports whether the
// claim was sent back. A claim the audit sends back discards the gate: its verdict was never asked
// for. Only the gate's checks run in parallel; everything the user sees (the audit's lines, then
// "validating with anchor...", then the baseline and the gate guard) keeps the order it had.
func (r *taskRun) gateBesideAudit(action Action) bool {
	if r.a.research || !r.auditDue() || r.untouched() {
		return r.auditClaim(action)
	}
	gate := r.startGate()
	if r.auditClaim(action) {
		gate.discard()
		return true
	}
	r.gateRun = gate
	return false
}

// untouchedReason is the verdict on a claim over a tree the run did not change, with the project's
// own gate as the judge.
const untouchedReason = "no file changed, so the project's checks were not run: they judge a change, and there is none"

// untouched reports a claim over a tree whose sources are still the ones the run found, judged by
// the project's own gate (anchor kind auto).
//
// Reported from real use: "it takes long and does nothing". A request that only needed an answer
// (an investigation, a question about the code) ran the project's whole gate before it answered -
// measured at ~45 s on a real project - for a tree nobody touched, where the gate can only repeat
// what it was before the turn. Direct mode already answers such a claim without the gate (see
// directRun.answer); the phased loop now does the same. A check written into the configuration
// (kind command, or checks) is still run: it states what the task must achieve, and it may fail
// on the untouched tree BY DESIGN (see startBaseline).
//
// The sources must never have differed from the baseline during the run: a run that broke a check
// and then put the file back is judged by the gate, which says whether the check is green again.
// The gate itself must be the one the task began with too: it lives partly in files the
// fingerprint leaves out (.motita/anchor), and a gate the run rewrote is put to the user
// (see guardGate), never skipped. A read-only background agent has its own verdict (validateClaim).
func (r *taskRun) untouched() bool {
	if r.a.research || r.touched || !r.baselineOK || !strings.EqualFold(r.a.cfg.Anchor.Kind, "auto") {
		return false
	}
	if cur, ok := r.mem.sources(r.a.cfg.Agent.WorkspaceDir); !ok || cur != r.baseline {
		r.touched = ok
		return false
	}
	return r.a.gate == "" || r.a.gateFingerprint() == r.a.gate
}

// validate is the anchor's verdict on a claim: none over an untouched tree (see untouched), the
// gate started beside the audit when there is one, or a gate run now.
func (r *taskRun) validate() anchor.Result {
	// gateBesideAudit starts no gate over an untouched tree, so there is none to stop here.
	if r.untouched() {
		return anchor.Result{Pass: true, Checks: []anchor.CheckLog{}, Reason: untouchedReason}
	}
	g := r.gateRun
	if g == nil {
		return r.a.validateClaim(r.ctx, r.before)
	}
	r.gateRun = nil
	return r.a.judgeClaim(r.ctx, r.before, g.wait())
}
