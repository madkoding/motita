package agent

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/madkoding/motita/internal/anchor"
	"github.com/madkoding/motita/internal/config"
	"github.com/madkoding/motita/internal/gitx"
	"github.com/madkoding/motita/internal/llm"
	"github.com/madkoding/motita/internal/task"
)

// BACKGROUND AGENTS: work the run hands off and carries on beside.
//
// A request is often several pieces that do not depend on each other - the feature, its tests,
// its documentation, an investigation of how something else works - and one agent does them one
// after the other, each waiting for the last. spawn_agent starts a whole agent on one piece and
// returns at once; the run keeps working, and the piece's result arrives as a report in the round
// after it finishes (or when the run asks for it with wait_agents).
//
// Each agent that may write works in a git worktree of its own, on a branch of its own, started
// from the tree as the run has it right now - uncommitted work included, through a Snapshot - so
// two agents never write over each other and nothing lands in the run's checkout until the run
// merges the branch itself. In a directory that is not a repository there is no such place, so an
// agent there is READ-ONLY: it can investigate and answer, not change files.
//
// The limits are deliberate. Only the main agent may start agents (a tree of agents starting
// agents is a cost nobody decided to pay); agent.max_parallel bounds how many run at once; a
// background agent has nobody to ask, so a command that needs approval is refused for it; and a
// run never ends with an agent still running behind it - a claim of done is sent back once, and
// whatever is still running when the run ends is cancelled and cleaned up.

// subagentWaitDefault bounds wait_agents when no check timeout is configured.
const subagentWaitDefault = 15 * time.Minute

// The steps that touch the repository and the disk, as variables so a test can make each fail.
var (
	subagentSnapshot = gitx.Snapshot
	subagentWorktree = gitx.AddWorktreeAt
	subagentDetached = gitx.AddDetachedWorktree
	subagentTempDir  = os.MkdirTemp
	subagentCommit   = gitx.CommitAll
)

// subagents is the main agent's record of the agents it started.
type subagents struct {
	mu         sync.Mutex
	seq        int
	children   []*subagent
	challenged bool // a claim of done was already sent back over running agents
	wg         sync.WaitGroup
}

// subagent is one background agent.
type subagent struct {
	id, purpose string
	role        string // config.TaskCode, TaskReview or TaskResearch
	tier        string // TierCheap, TierStrong or "" (not routed)
	escalated   bool   // a cheap agent that did not pass was run again on the strong model
	branch      string // "" for a read-only agent
	cancel      context.CancelFunc
	done        chan struct{}
	report      string     // set once it has finished
	result      TaskResult // how its piece ended, set with the report
	delivered   bool
}

// running is how many started agents have not finished.
func (s *subagents) running() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, c := range s.children {
		if !c.finished() {
			n++
		}
	}
	return n
}

// finished reports whether the agent has ended (its report is ready).
func (c *subagent) finished() bool {
	select {
	case <-c.done:
		return true
	default:
		return false
	}
}

// startFleet begins a run's fleet: the main agent is its first member, and the run may start
// agents of its own. It runs for the outermost task only; a background agent runs as a nested task
// and is a member of its parent's fleet instead.
func (a *Agent) startFleet(t task.Task) {
	a.fleet = newFleet(func(line string) {
		if a.Progress != nil {
			a.Progress("%s", line)
		}
	})
	a.member = a.fleet.add("", "main", truncate(collapse(t.Description), 120), "")
	a.subs = &subagents{}
}

// endFleet ends a run's fleet: the agents still running are cancelled and cleaned up, the main
// agent's row records how the run ended, and the final snapshot is published.
func (a *Agent) endFleet(r TaskResult) {
	a.stopChildren()
	a.endBoxes()
	state := AgentFailed
	if r.Pass {
		state = AgentPassed
	}
	a.fleet.finish(a.member, state, "")
	a.fleet.close()
}

// stopChildren cancels every agent still running and waits for their cleanup.
func (a *Agent) stopChildren() {
	a.subs.mu.Lock()
	for _, c := range a.subs.children {
		c.cancel()
	}
	a.subs.mu.Unlock()
	a.subs.wg.Wait()
}

// noteRound tells the fleet which round this agent is on.
func (a *Agent) noteRound(round int) { a.fleet.setRound(a.member, round) }

// noteActivity tells the fleet what this agent is doing. Snapshots - of reasoning, of the
// answer, of the fleet itself, of what comes next - are not activities.
func (a *Agent) noteActivity(line string) {
	if a.member == nil || IsSnapshot(line) {
		return
	}
	a.fleet.setActivity(a.member, line)
}

// runAgentAction carries out spawn_agent and wait_agents. It reports whether the kind was one of
// them, what to show the model, and an error for a REFUSAL (the run's rules said no).
func (a *Agent) runAgentAction(ctx context.Context, kind string, action Command) (bool, string, error) {
	switch kind {
	case "spawn_agent":
		out, err := a.spawnAgent(ctx, action)
		return true, out, err
	case "wait_agents":
		return true, a.waitAgents(ctx, action.Command), nil
	default:
		return false, "", nil
	}
}

// refused is a refusal shown to the model and returned as the action's error.
func refused(format string, args ...any) (string, error) {
	err := fmt.Errorf(format, args...)
	return "[refused: " + err.Error() + "]", err
}

// The roles a background agent can be given. Only code writes; review and research read a copy of
// the tree as it is now and answer.
var agentRoles = map[string]bool{config.TaskCode: true, config.TaskReview: true, config.TaskResearch: true}

// roleOf is the role an action asks for, code when it names none.
func roleOf(action Command) (string, bool) {
	role := strings.ToLower(strings.TrimSpace(action.Role))
	if role == "" {
		return config.TaskCode, true
	}
	return role, agentRoles[role]
}

// The tiers of model a background agent can run on, named as the models block names them.
const (
	TierCheap  = config.TaskCheap
	TierStrong = config.TaskStrong
)

// tierFor is the tier a new agent runs on: "" when the run routes nothing (no cheap model is
// assigned), the one the action names, or else what the classifier makes of the piece. Only an
// agent that writes is classified; a reviewer or researcher follows its role unless told a tier.
func (a *Agent) tierFor(ctx context.Context, action Command, role, purpose, brief string) (string, bool) {
	tier := strings.ToLower(strings.TrimSpace(action.Tier))
	if tier != "" && tier != TierCheap && tier != TierStrong {
		return "", false
	}
	if a.tierEngines == nil || a.tierEngines(TierCheap) == nil {
		return "", true
	}
	if tier == "" && writes(role) && a.classify != nil {
		tier = a.classify(ctx, purpose, brief)
		if tier != TierCheap {
			tier = TierStrong
		}
	}
	return tier, true
}

// engineOf is the engine a background agent of a role and tier runs on: the tier's model when one
// is assigned, else the role's, else this agent's own.
func (a *Agent) engineOf(role, tier string) *llm.Client {
	if tier != "" && a.tierEngines != nil {
		if e := a.tierEngines(tier); e != nil {
			return e
		}
	}
	if a.roleEngines != nil {
		if e := a.roleEngines(role); e != nil {
			return e
		}
	}
	return a.engine
}

// roleTag is how a role is named beside an agent's id: nothing for code, the default.
func roleTag(role string) string {
	if role == config.TaskCode {
		return ""
	}
	return " (" + role + ")"
}

// writes reports whether an agent of the role may change files.
func writes(role string) bool { return role == config.TaskCode }

// spawnAgent starts one background agent. The command is the purpose on its first line and the
// brief after it; the role picks its model and whether it may write.
func (a *Agent) spawnAgent(ctx context.Context, action Command) (string, error) {
	command := action.Command
	if a.isChild {
		return refused("a background agent cannot start agents of its own; do this piece yourself")
	}
	if a.subs == nil {
		return refused("background agents are not available in this mode")
	}
	limit := a.cfg.Agent.MaxParallel
	if limit <= 0 {
		return refused("background agents are turned off (agent.max_parallel is 0)")
	}
	role, ok := roleOf(action)
	if !ok {
		return refused("spawn_agent role %q is not one of code, review, research", action.Role)
	}
	purpose, brief, _ := strings.Cut(command, "\n")
	purpose, brief = strings.TrimSpace(purpose), strings.TrimSpace(brief)
	if purpose == "" {
		return refused("spawn_agent needs the agent's purpose on the first line of \"command\" and its brief after it")
	}
	if brief == "" {
		brief = purpose
	}
	tier, ok := a.tierFor(ctx, action, role, purpose, brief)
	if !ok {
		return refused("spawn_agent tier %q is not one of cheap, strong", action.Tier)
	}
	if n := a.subs.running(); n >= limit {
		return refused("%d background agents are already running, the most this run allows (agent.max_parallel); "+
			"use wait_agents before starting another, or do this piece yourself", n)
	}

	c, place, err := a.launch(ctx, purpose, brief, role, tier)
	if err != nil {
		return refused("the background agent could not be given a place to work: %v", err)
	}

	where := "It is READ-ONLY (this directory is not a git repository): it investigates and answers, it changes no file."
	switch {
	case !writes(role):
		where = "It is READ-ONLY (role " + role + "): it reads a copy of your current tree and answers, it changes no file."
	case place.branch != "":
		where = fmt.Sprintf("It works in a worktree of its own on branch %s, started from your current tree; "+
			"nothing lands in your checkout until you merge that branch.", place.branch)
	default:
		// Not a repository: the read-only sentence above stands.
	}
	return fmt.Sprintf("[started background agent %s%s: %s]\n%s\nIts report arrives in the round after it "+
		"finishes; use wait_agents to wait for it.", c.id, roleTag(role), purpose, where), nil
}

// launch starts a background agent on a piece and returns it with the place it works in.
func (a *Agent) launch(ctx context.Context, purpose, brief, role, tier string) (*subagent, childPlace, error) {
	a.subs.mu.Lock()
	a.subs.seq++
	id := fmt.Sprintf("a%d", a.subs.seq)
	a.subs.mu.Unlock()

	place, err := a.childPlace(ctx, id, writes(role))
	if err != nil {
		return nil, place, err
	}
	team := a.teamRoster()
	child := a.newChild(place, role, tier)
	label := truncate(collapse(purpose), 120)
	if role != config.TaskCode {
		label = role + ": " + label
	}
	if tier != "" {
		label = tier + " · " + label
	}
	a.armChild(child, id, id, role, label, place.branch)

	cctx, cancel := context.WithCancel(ctx)
	c := &subagent{id: id, purpose: purpose, role: role, tier: tier, branch: place.branch,
		cancel: cancel, done: make(chan struct{})}
	a.subs.mu.Lock()
	a.subs.children = append(a.subs.children, c)
	a.subs.mu.Unlock()
	a.subs.wg.Add(1)
	go func() {
		defer a.subs.wg.Done()
		defer cancel()
		desc := childBrief(purpose, brief, role, place, team)
		child, r := a.runChild(cctx, c, child, place, desc)
		a.finishChild(c, child, place, r, cctx.Err() != nil)
	}()
	a.log.Info("background agent started", "id", id, "role", role, "purpose", truncate(purpose, 120),
		"workspace", place.dir, "branch", place.branch)
	return c, place, nil
}

// runChild runs a background agent's piece. A cheap agent that did not pass is not the end of the
// piece: the strong model takes it over in the same place, told what the first attempt left and why
// it stopped. It returns the agent that ended it and its result.
func (a *Agent) runChild(ctx context.Context, c *subagent, child *Agent, place childPlace,
	desc string) (*Agent, TaskResult) {
	origin := "spawn_agent " + c.id
	r := child.processTask(ctx, task.Task{Description: desc, Origin: origin}, 1)
	if c.tier != TierCheap || r.Pass || ctx.Err() != nil {
		return child, r
	}
	a.log.Info("a cheap background agent did not pass; escalating to the strong model", "id", c.id)
	a.fleet.finish(child.member, AgentFailed, "did not pass on the cheap model; escalated")
	a.subs.mu.Lock()
	c.escalated = true
	a.subs.mu.Unlock()
	strong := a.newChild(place, c.role, TierStrong)
	// Its own row id: the cheap attempt keeps its row (failed), and no two rows share an id.
	label := TierStrong + " · " + truncate(collapse(c.purpose), 120)
	a.armChild(strong, c.id, c.id+"/"+TierStrong, c.role, label, place.branch)
	why := truncate(collapse(r.Reason+" "+r.Summary), 300)
	desc += "\n\nA cheaper model already tried this piece and did not finish it (" + why + "). " +
		"What it left is in your directory; check it before building on it."
	return strong, strong.processTask(ctx, task.Task{Description: desc, Origin: origin}, 1)
}

// armChild gives a new background agent (id, on its own fleet row) its row in the fleet, its
// progress relay and the main agent's approver, marked: a session where the user allowed every
// command lets a background agent run what the main agent could, and any other question is refused
// instead of being asked about a run nobody is watching. With no approver at all, a child has none either.
func (a *Agent) armChild(child *Agent, id, row, role, label, branch string) {
	child.member = a.fleet.add(a.member.id, row, label, branch)
	child.Progress = a.relayProgress(id, role, child.Progress)
	if parent := a.approver; parent != nil {
		child.approver = func(ctx context.Context, req ApprovalRequest) (bool, error) {
			req.Background, req.Agent = true, id
			return parent(ctx, req)
		}
	}
}

// childPlace is where a background agent works and what it may do there.
type childPlace struct {
	dir    string // its working directory
	branch string // its branch, or "" for a read-only agent
	start  string // the commit its branch started from
	tmp    string // the directory to remove when it is done, "" when it works in the run's own
}

// childPlace prepares a background agent's working directory: when the workspace is the root of a
// repository with a commit, a worktree of the run's current tree - on a new branch for an agent that
// writes, detached for one that only reads - and the workspace itself (read-only) otherwise.
func (a *Agent) childPlace(ctx context.Context, id string, write bool) (childPlace, error) {
	dir := a.cfg.Agent.WorkspaceDir
	if !a.workspaceIsRepoRoot(ctx) {
		return childPlace{dir: dir}, nil
	}
	unique := fmt.Sprintf("%d-%d", os.Getpid(), fleetNow().UnixNano())
	ref := "refs/motita/sub/" + unique + "-" + id
	_, snap, err := subagentSnapshot(ctx, dir, ref)
	if err != nil {
		return childPlace{}, err
	}
	// The branch keeps the snapshot reachable once it exists; the reference was only its bridge.
	defer gitx.DropRef(ctx, dir, ref)
	parent := ""
	if tools := strings.TrimSpace(a.cfg.Sandbox.ToolsDir); tools != "" {
		parent = filepath.Join(tools, "worktrees")
		// #nosec G301 -- the parent of a subagent's working copy, inside the project the person opened.
		if err := os.MkdirAll(parent, 0o755); err != nil {
			return childPlace{}, err
		}
	}
	tmp, err := subagentTempDir(parent, "motita-sub-")
	if err != nil {
		return childPlace{}, err
	}
	place := childPlace{dir: filepath.Join(tmp, "tree"), start: snap, tmp: tmp}
	if write {
		place.branch = "motita/sub/" + unique + "-" + id
		err = subagentWorktree(ctx, dir, place.dir, place.branch, snap)
	} else {
		err = subagentDetached(ctx, dir, place.dir, snap)
	}
	if err != nil {
		_ = os.RemoveAll(tmp)
		return childPlace{}, err
	}
	gitx.LinkDependencyDirs(dir, place.dir)
	return place, nil
}

// newChild builds the background agent: the main agent's configuration, engine, sandbox rules and
// library, in its own directory, with nobody to ask and no final action of its own.
func (a *Agent) newChild(place childPlace, role, tier string) *Agent {
	cfg := a.cfg
	cfg.Agent.WorkspaceDir = place.dir
	cfg.Agent.ReadOnly = a.cfg.Agent.ReadOnly || place.branch == "" || !writes(role)
	cfg.FinalAction = config.FinalAction{Kind: "none"}
	cfg.Agent.OnFailure = config.OnFailure{}
	// Only the main agent spreads its work: a background agent is one piece of it.
	cfg.Agent.Ultracode = false
	// A background agent is judged by the PROJECT'S gate, never by a check the configuration
	// wrote. That check states what the whole task must achieve, and one piece of it cannot pass
	// it: measured on a real run, a child asked to write b.txt was held to `test -s a.txt && test -s
	// b.txt`, a file another agent was writing. The main agent's anchor still judges the merged
	// result.
	if !strings.EqualFold(cfg.Anchor.Kind, "auto") {
		cfg.Anchor = config.Anchor{Kind: "auto", Baseline: a.cfg.Anchor.Baseline}
	}
	box := a.sandbox
	if box != nil {
		box = box.WithDir(place.dir)
	}
	// The engine of its role, from the session that runs this agent; this agent's own otherwise.
	engine := a.engineOf(role, tier)
	child := New(cfg, a.log, engine, box, nil)
	if box == nil {
		child.ExecCommand = a.ExecCommand
	}
	child.library = a.library
	// The project the session works in: a background agent works in its own directory, but on
	// the same project and under the same scope as the agent that started it.
	child.projectNote = a.projectNote
	child.isChild = true
	// The settings' run-every-command choice as the main agent reads it: live, when it is, and
	// a goal launched with --all covers its background agents too.
	child.approveAllNow = a.approveAll
	child.research = place.branch == "" || !writes(role)
	// The gate the main agent's task started with: a background agent cannot pass a gate it or
	// the main agent rewrote any more than the main agent can.
	child.gate, child.gateTests = a.gate, a.gateTests
	child.fleet = a.fleet
	child.Progress = func(format string, args ...any) { child.noteActivity(fmt.Sprintf(format, args...)) }
	return child
}

// teamRoster is the run's other background agents still at work, one line each: the team a new
// agent joins. It holds this run's agents only - a session's team never sees another session's.
func (a *Agent) teamRoster() []string {
	a.subs.mu.Lock()
	defer a.subs.mu.Unlock()
	var out []string
	for _, c := range a.subs.children {
		if !c.finished() {
			out = append(out, fmt.Sprintf("%s (%s): %s", c.id, c.role, truncate(collapse(c.purpose), 100)))
		}
	}
	return out
}

// childBrief is the task a background agent is given: the brief, what it is, and who else is
// working beside it.
func childBrief(purpose, brief, role string, place childPlace, team []string) string {
	var b strings.Builder
	b.WriteString(brief)
	b.WriteString("\n\nYou are a background agent, started by another agent for ONE piece of a larger task: ")
	b.WriteString(purpose)
	b.WriteString(". Do that piece and only that piece; the other agent does the rest. Nobody can answer " +
		"questions: decide on the most reasonable reading and say what you assumed.")
	if len(team) > 0 {
		b.WriteString(" Other agents of the same team are working at the same time, each on its own piece: " +
			strings.Join(team, "; ") + ". Leave their pieces to them; if yours depends on one, say so in your report.")
	}
	switch {
	case role == config.TaskReview:
		b.WriteString(" Your role is REVIEW: you are READ-ONLY. Read the work in your directory (a copy of the " +
			"other agent's current tree), run its checks if that helps, and report what is wrong or missing, " +
			"most serious first, with the file and line; you cannot change files.")
	case role == config.TaskResearch || place.branch == "":
		b.WriteString(" You are READ-ONLY: investigate and answer in your final report; you cannot change files.")
	default:
		fmt.Fprintf(&b, " Your working directory is a git worktree of your own on branch %s, started from "+
			"the other agent's current tree. When your piece is written and checked, commit it on this branch "+
			"(git add -A && git commit -m \"...\"); the other agent merges the branch.", place.branch)
	}
	return b.String()
}

// finishChild records how a background agent ended, keeps its work on its branch, removes its
// worktree and queues its report for the main agent.
func (a *Agent) finishChild(c *subagent, child *Agent, place childPlace, r TaskResult, cancelled bool) {
	// Its context may be the reason it ended; the cleanup still has to happen.
	ctx, stop := context.WithTimeout(context.Background(), 2*time.Minute)
	defer stop()
	state := AgentFailed
	switch {
	case cancelled:
		state = AgentCancelled
	case r.Pass:
		state = AgentPassed
	default:
		// It ended without passing: AgentFailed stands.
	}
	summary := strings.TrimSpace(r.Summary)
	if summary == "" {
		summary = strings.TrimSpace(r.Reason)
	}

	var b strings.Builder
	fmt.Fprintf(&b, "[agent %s%s finished: %s] %s\n", c.id, roleTag(c.role), state, c.purpose)
	if c.tier != "" {
		a.subs.mu.Lock()
		escalated := c.escalated
		a.subs.mu.Unlock()
		ran := c.tier
		if escalated {
			ran = TierCheap + " → " + TierStrong
		}
		u := child.member.meter.Usage()
		fmt.Fprintf(&b, "model tier: %s; tokens of the last attempt: %d in, %d out\n", ran, u.Input, u.Output)
	}
	if place.branch != "" {
		// What it did not commit itself would go with the worktree.
		if _, err := subagentCommit(ctx, place.dir, "motita: work of background agent "+c.id+": "+
			truncate(collapse(c.purpose), 60)); err != nil {
			fmt.Fprintf(&b, "(its uncommitted work could not be committed: %v)\n", err)
			a.log.Warn("a background agent's work could not be committed", "id", c.id, "error", err)
		}
		changes, _ := gitx.ChangesSince(ctx, place.dir, place.start)
		fmt.Fprintf(&b, "branch %s: %d files changed\n", place.branch, len(changes))
		if len(changes) > 0 {
			b.WriteString("To bring it in: commit your own changes first, then git merge --no-edit " + place.branch + "\n")
		}
	}
	if place.tmp != "" {
		if err := gitx.RemoveWorktree(ctx, a.cfg.Agent.WorkspaceDir, place.dir, true); err != nil {
			a.log.Warn("a background agent's worktree could not be removed", "id", c.id, "error", err)
		}
		_ = os.RemoveAll(place.tmp)
	}
	if summary != "" {
		b.WriteString(summary + "\n")
	}
	a.fleet.finish(child.member, state, summary)
	if c.tier != "" {
		a.subs.mu.Lock()
		escalated := c.escalated
		a.subs.mu.Unlock()
		u := child.member.meter.Usage()
		a.log.Info("background agent tier outcome", "id", c.id, "tier", c.tier, "escalated", escalated,
			"state", state, "input_tokens", u.Input, "output_tokens", u.Output)
	}
	a.log.Info("background agent finished", "id", c.id, "state", state)
	a.subs.mu.Lock()
	c.result = r
	a.subs.mu.Unlock()
	a.queueReport(c, b.String())
}

// queueReport stores a finished agent's report for the main agent and marks it finished.
func (a *Agent) queueReport(c *subagent, report string) {
	a.subs.mu.Lock()
	c.report = report
	a.subs.mu.Unlock()
	close(c.done)
}

// takeReports returns the reports of the finished agents not yet shown to the model (only those
// named in ids, when ids is not empty), and marks them shown.
func (a *Agent) takeReports(ids map[string]bool) string {
	if a.subs == nil {
		return ""
	}
	a.subs.mu.Lock()
	defer a.subs.mu.Unlock()
	var b strings.Builder
	for _, c := range a.subs.children {
		if c.delivered || !c.finished() || (len(ids) > 0 && !ids[c.id]) {
			continue
		}
		c.delivered = true
		b.WriteString(c.report)
	}
	return b.String()
}

// agentWait is the longest one wait for background agents may take.
func (a *Agent) agentWait() time.Duration {
	if limit := a.cfg.Sandbox.CheckTimeout; limit > 0 {
		return limit
	}
	return subagentWaitDefault
}

// waitAgents waits for the named agents (every running one when none is named) and returns their
// reports. It is bounded: an agent that outlives the wait is named, and keeps running.
func (a *Agent) waitAgents(ctx context.Context, command string) string {
	if a.subs == nil {
		return "[no background agents in this run]"
	}
	want := map[string]bool{}
	for _, id := range strings.Fields(command) {
		want[id] = true
	}
	a.subs.mu.Lock()
	var waiting []*subagent
	known := map[string]bool{}
	for _, c := range a.subs.children {
		known[c.id] = true
		if len(want) == 0 || want[c.id] {
			waiting = append(waiting, c)
		}
	}
	a.subs.mu.Unlock()
	var unknown []string
	for id := range want {
		if !known[id] {
			unknown = append(unknown, id)
		}
	}
	sort.Strings(unknown)

	deadline := time.NewTimer(a.agentWait())
	defer deadline.Stop()
	a.report("waiting for %d background agent(s)...", len(waiting))
	var late []string
	for _, c := range waiting {
		select {
		case <-c.done:
		case <-ctx.Done():
			late = append(late, c.id)
		case <-deadline.C:
			late = append(late, c.id)
		}
	}

	var b strings.Builder
	if len(unknown) > 0 {
		fmt.Fprintf(&b, "[no background agent named %s]\n", strings.Join(unknown, ", "))
	}
	b.WriteString(a.takeReports(want))
	if len(late) > 0 {
		fmt.Fprintf(&b, "[still running after the wait: %s]\n", strings.Join(late, ", "))
	}
	if b.Len() == 0 {
		return "[no background agent had anything to report]"
	}
	return b.String()
}

// heldByChildren decides an end claimed while background agents are running: the first such claim is
// sent back, and the agents are named; a later one cancels them and lets the claim go on (nil).
func (a *Agent) heldByChildren() []string {
	if a.subs == nil {
		return nil
	}
	a.subs.mu.Lock()
	var running []string
	for _, c := range a.subs.children {
		if !c.finished() {
			running = append(running, c.id+" ("+truncate(collapse(c.purpose), 80)+")")
		}
	}
	first := !a.subs.challenged
	if len(running) > 0 {
		a.subs.challenged = true
	}
	a.subs.mu.Unlock()
	if len(running) == 0 {
		return nil
	}
	if first {
		a.report(childrenPrefix+"%d background agent(s) are still running; asking the model first", len(running))
		return running
	}
	a.report("cancelling %d background agent(s): the run is finishing without them", len(running))
	a.stopChildren()
	return nil
}

// holdForChildren is heldByChildren for the phased rounds: it reports whether the claim was sent
// back, with the reason in the journal.
func (a *Agent) holdForChildren(round int, commands string, journal *[]roundRecord) bool {
	running := a.heldByChildren()
	if running == nil {
		return false
	}
	*journal = append(*journal, roundRecord{
		round: round, kind: roundProgress, commands: commands,
		detail: fmt.Sprintf("You reported \"done\": true, but %d background agent(s) you started are still "+
			"running: %s. Finishing now cancels them and their work and reports are lost. Use wait_agents "+
			"to wait for them and bring in what they did, or report \"done\": true again to cancel them.",
			len(running), strings.Join(running, ", ")),
	})
	return true
}

// validateClaim is the verdict on a claim of done. A read-only background agent cannot change
// anything a check could see, so its answer is its result; every other agent goes to the anchor.
func (a *Agent) validateClaim(ctx context.Context, before *runBaseline) anchor.Result {
	if a.research {
		return anchor.Result{Pass: true, Checks: []anchor.CheckLog{},
			Reason: "read-only background agent: its answer is the result, and it changed nothing to validate"}
	}
	return a.judgeClaim(ctx, before, a.runGate(ctx))
}

// runGate runs the anchor's checks on the tree as it is. It reports nothing to the user, so it may
// run beside the criteria audit (see gateBesideAudit).
func (a *Agent) runGate(ctx context.Context) anchor.Result {
	started := time.Now()
	v := anchor.New(a.cfg.Anchor, a.cfg.Agent.WorkspaceDir, a.sandbox).
		WithTools(a.cfg.Sandbox.ToolsDir, a.cfg.Sandbox.CheckTimeout).Validate(ctx)
	a.clock.anchor.Add(int64(time.Since(started)))
	return v
}

// judgeClaim turns what the gate found into the verdict on a claim: the baseline, the guard on a
// rewritten gate, and the trees that have no gate.
func (a *Agent) judgeClaim(ctx context.Context, before *runBaseline, v anchor.Result) anchor.Result {
	// A background agent's tree with no gate to run has nothing to be measured against here; its
	// branch is measured when the main agent merges it and claims done.
	if a.isChild && !v.Pass && len(v.Checks) == 0 {
		return anchor.Result{Pass: true, Checks: []anchor.CheckLog{},
			Reason: "no project gate in the background agent's tree: " +
				"its branch is validated by the main agent's anchor once merged"}
	}
	// A directory that declares no gate (a free session folder with no Makefile, go.mod,
	// package.json...) cannot be fixed by trying again: the old behaviour spent every attempt and
	// reported the task as failed although nothing failed. The run ends as done but UNVERIFIED, and
	// the reason says how to get it verified. An explicit anchor.kind=none still fails. A gate the
	// run deleted also leaves no gate, so the result goes through guardGate like any other.
	if v.NoGate {
		return a.guardGate(ctx, anchor.Result{Pass: true, Unverified: true, NoGate: true, Checks: []anchor.CheckLog{},
			DurationMS: v.DurationMS,
			Reason:     "done, but NOT verified: " + v.Reason})
	}
	return a.guardGate(ctx, before.judge(ctx, v))
}

// gateFingerprint is the project's gate as it is defined now (empty unless anchor kind is auto).
func (a *Agent) gateFingerprint() string {
	return anchor.New(a.cfg.Anchor, a.cfg.Agent.WorkspaceDir, nil).GateFingerprint()
}

// testCount is how many tests the project declares now (0 unless anchor kind is auto).
func (a *Agent) testCount() int {
	if !strings.EqualFold(a.cfg.Anchor.Kind, "auto") {
		return 0
	}
	return anchor.New(a.cfg.Anchor, a.cfg.Agent.WorkspaceDir, nil).TestCount()
}

// guardGate refuses a PASS from a gate that changed during the task.
//
// With kind auto the gate is read from files the model can write: a run that rewrote its
// Makefile's check target, its package.json test script, or wrote a .motita/anchor of its own
// would otherwise be judged by the check it chose. Such a PASS is put to the user; with nobody to
// ask, or a no, it is a FAIL that says why. Once approved, the new gate is the one the task is
// held to, so the question is not asked again for the same gate.
func (a *Agent) guardGate(ctx context.Context, v anchor.Result) anchor.Result {
	if !v.Pass || a.gate == "" {
		return v
	}
	now, tests := a.gateFingerprint(), a.testCount()
	if now == a.gate && tests >= a.gateTests {
		return v
	}
	var lines []string
	for _, c := range anchor.New(a.cfg.Anchor, a.cfg.Agent.WorkspaceDir, nil).Planned() {
		lines = append(lines, strings.TrimSpace(c.Command+" "+strings.Join(c.Args, " ")))
	}
	gate := strings.Join(lines, " && ")
	approved, err := a.approve(ctx, RequestPlan{
		Reason: "the project's gate (.motita/anchor, Makefile, the scripts and config it runs, or the tests " +
			"themselves) changed during this run, and it passed; accept a PASS from the changed gate?",
		Rule: GateRule,
	}, "accept PASS from the changed gate: "+gate)
	if err == nil && approved {
		a.gate, a.gateTests = now, tests
		return v
	}
	why := "the user did not approve it"
	if err != nil {
		why = err.Error()
	}
	v.Pass = false
	v.Reason = "the project's gate changed during this run (.motita/anchor, the Makefile, package.json scripts, " +
		"the files they run, or fewer tests than the task started with), " +
		"and a PASS from a gate the run itself rewrote is not accepted: " + why +
		". Restore the gate as it was, or have the user approve the new one"
	a.log.Warn("a PASS from a changed gate was refused", "gate", gate, "reason", why)
	return v
}
