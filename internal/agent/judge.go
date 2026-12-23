package agent

import (
	"context"
	"strings"

	"github.com/madkoding/motita/internal/anchor"
)

// WHAT DECIDES THAT A TASK PASSED, for both modes. Direct mode used to decide on its own, and the
// two drifted apart: it took a gate the run had rewritten, a tree too big to fingerprint and a
// configured check it never ran as passes. The start of a run and the verdict on its end are now
// taken here, and nowhere else; see TestBothModesJudgeAlike.

// startPoint is what a run is judged against: the tree, the project's gate and the tests as the run
// found them.
type startPoint struct {
	// sources is the fingerprint of the sources (see tree.go), and tree the one a verdict is
	// taken on (see verdictFingerprint). ok is false when they could not be taken.
	sources, tree string
	ok            bool
	// touched records that the tree differed from the start at some point of the run, even if it
	// was put back later: such a run is judged by the gate.
	touched bool
	// before is the same tree as a commit, for the anchor: a check that fails on a claim is run
	// again on it, to tell a failure the run caused from one that was already there.
	before    *runBaseline
	gate      string
	gateTests int
}

// takeStart records what a run starts from. The caller closes its before.
func (a *Agent) takeStart(ctx context.Context) *startPoint {
	p := &startPoint{before: a.startBaseline(ctx), gate: a.gate, gateTests: a.gateTests}
	dir := a.cfg.Agent.WorkspaceDir
	p.sources, _ = treeFingerprint(dir, true)
	p.tree, p.ok = verdictFingerprint(ctx, dir)
	// A background agent keeps the gate its main agent started with.
	if !a.isChild || a.gate == "" {
		p.gate, p.gateTests = a.gateFingerprint(), max(a.testCount(), a.gateTests)
	}
	return p
}

// holdTo makes p what the run in progress is judged against: a PASS from a gate the run itself
// rewrote is not taken without the user's word (see guardGate).
func (a *Agent) holdTo(p *startPoint) { a.gate, a.gateTests = p.gate, p.gateTests }

// untouchedReason is the verdict on a claim over a tree the run did not change, with the project's
// own gate as the judge.
const untouchedReason = "no file changed, so the project's checks were not run: they judge a change, and there is none"

// untouched reports a claim over a tree that is still the one the run found, judged by the
// project's own gate (anchor kind auto).
//
// Reported from real use: "it takes long and does nothing". A request that only needed an answer
// (an investigation, a question about the code) ran the project's whole gate before it answered -
// measured at ~45 s on a real project - for a tree nobody touched, where the gate can only repeat
// what it was before the turn. A check written into the configuration (kind command, or checks) is
// still run: it states what the task must achieve, and it may fail on the untouched tree BY DESIGN
// (see startBaseline).
//
// The tree must never have differed from the start during the run: a run that broke a check and
// then put the file back is judged by the gate, which says whether the check is green again. A tree
// that could not be compared is not known to be untouched. The gate itself must be the one the task
// began with too: it lives partly in files the fingerprint leaves out (.motita/anchor), and a gate
// the run rewrote is put to the user, never skipped. A read-only background agent has its own
// verdict (validateClaim).
func (a *Agent) untouched(ctx context.Context, p *startPoint) bool {
	if a.research || !strings.EqualFold(a.cfg.Anchor.Kind, "auto") {
		return false
	}
	return a.unchanged(ctx, p) && a.gateFingerprint() == a.gate
}

// unchanged reports whether the tree is known to be the one the run found. A tree that differs is
// remembered as touched, and not looked at again.
func (a *Agent) unchanged(ctx context.Context, p *startPoint) bool {
	if p.touched || !p.ok {
		return false
	}
	cur, ok := verdictFingerprint(ctx, a.cfg.Agent.WorkspaceDir)
	p.touched = ok && cur != p.tree
	return ok && !p.touched
}

// judge is the verdict on a claim of done: none over an untouched tree, what the gate already
// started beside the criteria audit found, or a gate run now.
func (a *Agent) judge(ctx context.Context, p *startPoint, started *pendingGate) anchor.Result {
	if started != nil {
		a.report("validating with anchor...")
		return a.judgeClaim(ctx, p.before, started.wait())
	}
	if a.untouched(ctx, p) {
		a.report("%s", untouchedReason)
		return anchor.Result{Pass: true, Checks: []anchor.CheckLog{}, Reason: untouchedReason}
	}
	a.report("validating with anchor...")
	return a.validateClaim(ctx, p.before)
}
