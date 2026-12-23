package agent

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/madkoding/motita/internal/policy"
)

func (a *Agent) runActions(ctx context.Context, actions []Command, prefix string) (string, error) {
	return a.runRound(ctx, actions, prefix, nil, 0)
}

// roundRun is one round of actions being executed: where the output of each is collected, and the
// last error any of them gave.
type roundRun struct {
	a       *Agent
	ctx     context.Context
	prefix  string
	mem     *workMemory
	round   int
	sb      strings.Builder
	lastErr error
	// told is set once the action being run has announced itself with its words (see announce).
	told bool
	// declined are the lines the person declined with the rest of the round (see askRound).
	declined []string
	// parts, when set, keeps where each action's output starts and the error it gave (see runEach).
	parts *roundParts
}

// runRound is runActions with the run's working memory. A read the run already holds, and
// that nothing has invalidated, is answered from memory instead of being executed; a read
// that ran is kept; a write forgets the kept reads it may have changed. mem == nil is the plain
// behaviour.
func (a *Agent) runRound(
	ctx context.Context, actions []Command, prefix string, mem *workMemory, round int,
) (string, error) {
	rr := &roundRun{a: a, ctx: ctx, prefix: prefix, mem: mem, round: round}
	rr.runAll(actions)
	return rr.sb.String(), rr.lastErr
}

// runAll runs the actions of the round in order, the reads that may side by side.
func (rr *roundRun) runAll(actions []Command) {
	// The tree as this round finds it. Anything that changed it since the last look (the
	// anchor ran a build, a test wrote a file) makes the kept reads untrustworthy.
	if rr.mem != nil {
		rr.mem.sync(rr.a.cfg.Agent.WorkspaceDir)
	}

	rr.a.reportNext(actions)
	rr.askRound(actions)
	for i := 0; i < len(actions); {
		if rr.ctx.Err() != nil {
			rr.notRun(i, len(actions))
			return
		}
		if n := rr.readBatch(actions[i:]); n > 1 {
			rr.runReads(i, actions[i:i+n])
			i += n
			continue
		}
		before := rr.begin(i)
		rr.run(i, actions[i])
		rr.end(i, before)
		i++
	}
}

// notRun answers the actions left when the person cancelled: only a command is stopped by the
// cancelled context itself, so a file named later in the same reply was still written.
func (rr *roundRun) notRun(from, to int) {
	for i := from; i < to; i++ {
		before := rr.begin(i)
		rr.sb.WriteString("[not run: the run was cancelled]\n")
		rr.lastErr = fmt.Errorf("action %d was not run: %w", i+1, rr.ctx.Err())
		rr.end(i, before)
	}
}

// run executes the i-th action of the round.
func (rr *roundRun) run(i int, action Command) {
	rr.told = false // what the last action, or a batch of parallel reads, announced is not this one's
	// A library action is not a shell command: it is answered from the procedure library and
	// its result goes back to the model as the output of this step. It is dispatched by
	// kind, because that is how this mode names things — the same four operations the
	// planner exposes as tools, reachable from here too.
	if kind := strings.ToLower(strings.TrimSpace(action.Kind)); kind != "" && kind != "command" {
		if rr.mem != nil {
			// An agent, a box or the desktop may change the tree with no sync after it; a file
			// action syncs, which takes this back.
			rr.mem.unsynced = true
		}
		if rr.kindAction(i, kind, action) {
			if !rr.told {
				// A read answered from the library, the memory or the session announces no
				// command: its words stand alone.
				rr.a.report("%s%s", DoingPrefix, action.doing())
			}
			return
		}
	}
	if strings.TrimSpace(action.Command) == "" {
		rr.a.log.Debug(rr.prefix+"action with no command (descriptive)", "description", action.Description)
		return
	}
	if rr.recalled(action) {
		return
	}
	rr.shell(i, action)
}

// announce reports the line that says an action is running: the words that say what it is for,
// then the command on the line after, in the same report. An interface shows the words in the
// conversation and keeps the command in its actions tab; one that knows nothing of the words reads
// the "running:" line as it always did.
func (rr *roundRun) announce(action Command, format string, args ...any) {
	rr.told = true
	rr.a.report("%s%s\n%s", DoingPrefix, action.doing(), fmt.Sprintf(format, args...))
}

// runningFmt is the line announced before an action runs.
const runningFmt = "running: %s %s"

// kindAction runs an action that names a kind other than a shell command, and reports whether
// it was handled.
func (rr *roundRun) kindAction(i int, kind string, action Command) bool {
	return rr.workAction(i, kind, action) || rr.readAction(kind, action) || rr.unknownKind(i, kind, action)
}

// workAction is an action that starts agents, writes files, runs a service in a box or uses the
// desktop.
func (rr *roundRun) workAction(i int, kind string, action Command) bool {
	return rr.agentAction(i, kind, action) || rr.fileAction(i, kind, action) || rr.boxAction(i, kind, action) ||
		rr.serviceAction(i, kind, action)
}

// readAction is an action answered from the library, the memory or the session, which change nothing.
func (rr *roundRun) readAction(kind string, action Command) bool {
	return rr.libraryAction(kind, action) || rr.memoryAction(kind, action) ||
		rr.threadAction(kind, action)
}

// agentAction is a background agent started or waited for (see subagents.go).
func (rr *roundRun) agentAction(i int, kind string, action Command) bool {
	a := rr.a
	if kind != "spawn_agent" && kind != "wait_agents" {
		return false
	}
	// Announced BEFORE it runs: a wait lasts as long as the agents work, and the terminal must show
	// what the run is waiting for while it waits, not after.
	rr.announce(action, runningFmt, kind, firstLineOf(action.Command))
	_, out, refusal := a.runAgentAction(rr.ctx, kind, action)
	fmt.Fprintf(&rr.sb, "[%s] %s\n%s\n", kind, action.Description, out)
	rr.reportResult(out, refusal)
	a.log.Info(rr.prefix+"agent action", "kind", kind, "command", truncate(firstLineOf(action.Command), 120))
	if refusal != nil {
		rr.lastErr = fmt.Errorf("action %d (%s) was refused: %w", i+1, kind, refusal)
	}
	return true
}

// reportResult closes the command an action announced with "running:", the way a shell command's
// output does. Without it the terminal showed the action as still running for ever, and the next
// command's result landed on the wrong line.
func (rr *roundRun) reportResult(out string, refusal error) {
	exit := 0
	if refusal != nil {
		exit = 1
	}
	rr.a.report("output (exit %d):\n%s", exit, truncateMiddle(strings.TrimSpace(out), terminalOutputChars))
}

// fileAction is a file written by the program itself (see fileactions.go). It is a write, so
// the kept reads are checked against the tree exactly as after a shell write.
func (rr *roundRun) fileAction(i int, kind string, action Command) bool {
	a := rr.a
	handled, out, refusal := a.runFileAction(rr.ctx, kind, action)
	if !handled {
		return false
	}
	fmt.Fprintf(&rr.sb, "[%s] %s\n%s\n", kind, action.Description, out)
	rr.announce(action, runningFmt, kind, firstLineOf(action.Command))
	rr.reportResult(out, refusal)
	a.log.Info(rr.prefix+"file action", "kind", kind, "path", firstLineOf(action.Command), "result", out)
	if refusal != nil {
		rr.lastErr = fmt.Errorf("action %d (%s) was refused: %w", i+1, kind, refusal)
	}
	if rr.mem != nil {
		rr.mem.executed++
		rr.mem.sync(a.cfg.Agent.WorkspaceDir)
	}
	return true
}

// boxAction is a service started, read, photographed or taken down in its private container.
func (rr *roundRun) boxAction(i int, kind string, action Command) bool {
	a := rr.a
	if !isBoxKind(kind) {
		return false
	}
	rr.announce(action, runningFmt, kind, firstLineOf(action.Command))
	_, out, refusal := a.runBoxAction(rr.ctx, kind, action)
	fmt.Fprintf(&rr.sb, "[%s] %s\n%s\n", kind, action.Description, out)
	rr.reportResult(out, refusal)
	a.log.Info(rr.prefix+"box action", "kind", kind, "command", truncate(firstLineOf(action.Command), 120))
	if refusal != nil {
		rr.lastErr = fmt.Errorf("action %d (%s) was refused: %w", i+1, kind, refusal)
	}
	return true
}

// desktopAction is a step on this computer's desktop (see desktopaction.go).
func (rr *roundRun) desktopAction(i int, kind string, action Command) bool {
	a := rr.a
	step, ok := desktopKinds[kind]
	if !ok {
		return false
	}
	rr.announce(action, runningFmt, kind, firstLineOf(action.Command))
	out, refusal := a.desktopStep(rr.ctx, kind, step, action)
	fmt.Fprintf(&rr.sb, "[%s] %s\n%s\n", kind, action.Description, out)
	rr.reportResult(out, refusal)
	a.log.Info(rr.prefix+"desktop action", "kind", kind)
	if refusal != nil {
		rr.lastErr = fmt.Errorf("action %d (%s) was refused: %w", i+1, kind, refusal)
	}
	return true
}

// serviceAction is a step on this computer's desktop or a call to an MCP server.
func (rr *roundRun) serviceAction(i int, kind string, action Command) bool {
	return rr.desktopAction(i, kind, action) || rr.mcpAction(i, kind, action)
}

// mcpAction is a call to an MCP server (see mcpaction.go).
func (rr *roundRun) mcpAction(i int, kind string, action Command) bool {
	a := rr.a
	if !isMCPKind(kind) {
		return false
	}
	rr.announce(action, runningFmt, kind, firstLineOf(action.Command))
	out, refusal := a.mcpStep(rr.ctx, kind, action)
	fmt.Fprintf(&rr.sb, "[%s] %s\n%s\n", kind, action.Description, out)
	rr.reportResult(out, refusal)
	a.log.Info(rr.prefix+"mcp action", "kind", kind)
	if refusal != nil {
		rr.lastErr = fmt.Errorf("action %d (%s) was refused: %w", i+1, kind, refusal)
	}
	return true
}

// libraryAction is an operation on the procedure library.
func (rr *roundRun) libraryAction(kind string, action Command) bool {
	handled, out := rr.a.runLibraryAction(kind, action)
	if !handled {
		return false
	}
	fmt.Fprintf(&rr.sb, "[%s] %s\n%s\n", kind, action.Description, out)
	rr.a.log.Info(rr.prefix+"library action", "kind", kind, "description",
		truncate(action.Description, 80))
	return true
}

// unknownKind is a kind this mode does not know, carrying text the model meant as ARGUMENTS.
//
// Falling through to the command path treats that text as a program name and runs
// it: a model that asks for plan mode's `read_file` arrives here with a path, and
// the path is executed as a shell command — `/etc/hostname: Permission denied` is
// the shape of it. It is refused by name instead, because guessing which part is a
// program and which is an argument is exactly the mistake: the model named an
// operation that does not exist, and saying so is what lets it choose one that does.
//
// The refusal is not an error of the run: the turn continues, the model reads this
// and answers with a kind that exists.
func (rr *roundRun) unknownKind(i int, kind string, action Command) bool {
	if strings.TrimSpace(action.Command) == "" && strings.TrimSpace(action.Description) == "" {
		return false
	}
	fmt.Fprintf(&rr.sb, "[%s] %s\n[refused: %q is not an action this mode has. "+
		"Available: command, write_file, edit_file, spawn_agent, wait_agents, "+
		"thread, recall, remember, "+
		"box_up, box_get, box_shot, box_down, "+
		"desktop_shot, desktop_click, desktop_move, desktop_scroll, desktop_type, desktop_key, "+
		"desktop_windows, desktop_focus (when the person turned desktop control on), "+
		"mcp_tools, mcp_call, mcp_start, mcp_task, mcp_skills, mcp_skill (when the person connected MCP servers). "+
		"To run a shell command, use kind \"command\".]\n",
		kind, action.Description, kind)
	rr.a.log.Warn(rr.prefix+"action with an unknown kind",
		"kind", kind, "command", truncate(action.Command, 80))
	rr.lastErr = fmt.Errorf("action %d names the unknown kind %q", i+1, kind)
	return true
}

// recalled answers a read from the working memory when the run already holds it, and reports
// whether it did.
func (rr *roundRun) recalled(action Command) bool {
	if rr.mem == nil || !isRead(action) {
		return false
	}
	rec, ok := rr.mem.recall(action.Command)
	if !ok {
		return false
	}
	fmt.Fprintf(&rr.sb, "$ %s\n[not run again: the same read was made in round %d and nothing has "+
		"changed since. Its full output is under \"WHAT YOU HAVE ALREADY READ\" in this prompt]\n",
		action.Command, rec.round)
	rr.a.log.Info(rr.prefix+"read answered from memory", "command", truncate(action.Command, 120),
		"round", rec.round)
	rr.mem.recalled++
	return true
}

// shell runs an action as a command line, once the policy has had its say.
func (rr *roundRun) shell(i int, action Command) {
	a := rr.a
	rr.announce(action, "running: %s", action.Command)
	a.log.Info(rr.prefix+"running in sandbox", "n", i+1, "command", action.Command,
		"description", truncate(action.Description, 120))

	// How the action is executed depends on the mode, and it is the difference
	// between a request and a guarantee:
	//
	//  - read-only (plan mode): the line is split into program and arguments, the
	//    policy checks the program, and NO shell runs. Without a shell there is no
	//    `>`, `>>`, `;`, `&&` or `$(...)`: redirection cannot happen because
	//    nothing interprets it.
	//  - otherwise: the line goes to the shell, because that is what lets the
	//    model use pipes, redirections and globs to do real work — but only once the
	//    policy has had its say. A consequential action is put in front of the user
	//    here, mid-run, because this is the moment it is about to happen.
	if why := fakeCheckCommand(action.Command); why != "" {
		fmt.Fprintf(&rr.sb, "$ %s\n[refused: %s]\n", action.Command, why)
		a.log.Warn(rr.prefix+"action refused: it fabricates a check", "command", truncate(action.Command, 160))
		rr.lastErr = fmt.Errorf("action %d (%s) was refused: %s", i+1, truncate(action.Command, 80), why)
		return
	}
	plan := a.planRequest(action.Command)
	if plan.Verdict == policy.Deny {
		fmt.Fprintf(&rr.sb, "$ %s\n[refused: %s]\n", action.Command, plan.Reason)
		a.log.Warn(rr.prefix+"action refused by the policy",
			"command", action.Command, "rule", plan.Rule, "mandatory", plan.Mandatory, "reason", plan.Reason)
		rr.lastErr = fmt.Errorf("action %d (%s) was refused: %s", i+1, action.Command, plan.Reason)
		return
	}
	if plan.Verdict == policy.Ask && !rr.approved(i, action, &plan) {
		return
	}

	started := time.Now()
	output, truncated, exit, err := a.exec(rr.ctx, plan.Request)
	since(&a.clock.commands, &a.clock.commandRuns, started)
	output = withSudoHint(action.Command, output, exit)
	rr.record(action, output, truncated, exit, err)
	if err != nil {
		rr.lastErr = errRun(i, action.Command, err)
	}
}

// approved puts an action the policy asks about in front of the user, and reports whether it
// may run; an approved one runs unconfined.
func (rr *roundRun) approved(i int, action Command, plan *RequestPlan) bool {
	a := rr.a
	if a.approvedInTurn.has(action.Command) {
		a.clock.reusedAsked.Add(1)
		a.report("approved earlier in this turn: %s", action.Command)
		a.log.Info(rr.prefix+"action approved earlier in this turn", "command", action.Command, "rule", plan.Rule)
		approveRequest(&plan.Request, action.Command)
		return true
	}
	approved, err := false, error(nil)
	if rr.declinedInRound(action.Command) {
		a.report("declined with the rest of the round: %s", action.Command)
	} else {
		a.report("asking you to approve: %s", action.Command)
		asked := time.Now()
		approved, err = a.approve(rr.ctx, *plan, action.Command)
		since(&a.clock.approvals, &a.clock.asked, asked)
	}
	if err != nil {
		// There is nobody to ask. This is not a failure of the command, it is the
		// absence of the only thing that could authorise it, and the output says
		// so in those words so the model does not retry the same line.
		fmt.Fprintf(&rr.sb, "$ %s\n[not approved: %s]\n", action.Command, err)
		a.log.Warn(rr.prefix+"action needs approval and there is nobody to ask",
			"command", action.Command, "rule", plan.Rule)
		rr.lastErr = fmt.Errorf("action %d (%s) needs approval and there is nobody to ask: %w",
			i+1, action.Command, err)
		return false
	}
	if !approved {
		fmt.Fprintf(&rr.sb, "$ %s\n[not approved: the user declined this command]\n", action.Command)
		a.log.Info(rr.prefix+"action declined by the user",
			"command", action.Command, "rule", plan.Rule)
		rr.lastErr = fmt.Errorf("action %d (%s) was declined by the user", i+1, action.Command)
		return false
	}
	a.log.Info(rr.prefix+"action approved by the user", "command", action.Command)
	a.approvedInTurn.keep(action.Command)
	approveRequest(&plan.Request, action.Command)
	return true
}

// record reports what a command printed, adds it to the round's output and lets the working
// memory learn from it.
func (rr *roundRun) record(action Command, output string, truncated bool, exit int, err error) {
	// What the command printed, so the user sees what the agent is looking at, not only
	// that it ran something.
	//
	// It is reported even when the command printed nothing: the exit code is what tells
	// the reader whether it worked, and a silent success (`printf > file`) would
	// otherwise never be marked as finished.
	// What the reader and the terminal see is what the command actually printed, up to a cap
	// that is generous on purpose: a `grep` of a large tree is exactly the output a person
	// asks for, and cutting it to a handful of lines made the terminal useless as a record.
	// What is kept is the whole result of a normal command; only an enormous one is cut, and
	// then the cut says so, with how much was left out.
	rr.a.report("output (exit %d):\n%s", exit,
		truncateMiddle(strings.TrimSpace(output), terminalOutputChars))

	sb := &rr.sb
	fmt.Fprintf(sb, "$ %s\n", action.Command)
	if output != "" {
		sb.WriteString(output)
		if !strings.HasSuffix(output, "\n") {
			sb.WriteString("\n")
		}
	}
	if truncated {
		sb.WriteString("[output truncated by the sandbox limit]\n")
	}
	fmt.Fprintf(sb, "[exit=%d]\n", exit)

	if rr.mem != nil {
		rr.remember(action, output, truncated, exit, err)
	}
}

// remember lets the working memory learn from a command that ran.
func (rr *roundRun) remember(action Command, output string, truncated bool, exit int, err error) {
	mem := rr.mem
	mem.executed++
	mem.noteVerification(action.Command, rr.round, exit, err, output)
	switch {
	case mem.checksOnly:
	case isWrite(action):
		// It looks like it could write; whether it DID is a question about the files.
		mem.sync(rr.a.cfg.Agent.WorkspaceDir)
	case isRead(action) && err == nil && exit == 0 && !truncated:
		mem.remember(action.Command, rr.round, output)
	default:
		// Neither a write nor a clean read: nothing to keep.
	}
}

// errRun is the error of the i-th action of a round, which could not run.
func errRun(i int, command string, err error) error {
	return fmt.Errorf("action %d (%s) could not run: %w", i+1, command, err)
}
