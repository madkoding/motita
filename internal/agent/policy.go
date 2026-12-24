package agent

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/madkoding/motita/internal/config"
	"github.com/madkoding/motita/internal/execx"
	"github.com/madkoding/motita/internal/policy"
	"github.com/madkoding/motita/internal/readonly"
	"github.com/madkoding/motita/internal/sandbox"
)

// forgeWaitTimeout is the timeout of a command that waits on a pull request. `motita forge pr
// watch` ends by itself a little before it, with a report.
const forgeWaitTimeout = time.Hour

// waitsOnForge reports whether a command waits on a pull request: `motita forge pr watch`, or
// `motita forge pr checks --wait`.
func waitsOnForge(command string) bool {
	return strings.Contains(command, "forge pr watch") ||
		(strings.Contains(command, "forge pr checks") && strings.Contains(command, "--wait"))
}

// RequestPlan is what may be done with a line the model proposed.
//
// It replaces the old (request, refusal string) pair because there are now three answers
// and not two. "Refused" covered both "never" and "not until somebody says yes", and
// collapsing those is how a policy ends up with no middle: everything either runs or is
// refused, and the honest answer for most consequential actions — ask — has nowhere to go.
type RequestPlan struct {
	// Request is what to run. It is filled in for Allow and for Ask (so an approval can
	// be executed without re-deriving it); it is meaningless for Deny.
	Request execx.Request
	// Verdict is the answer.
	Verdict policy.Verdict
	// Reason explains it, in a form the user or the model can act on.
	Reason string
	// Rule names the rule that produced the verdict, for the log and for tests.
	Rule string
	// Mandatory is true when no setting may relax this refusal.
	Mandatory bool
}

// ApprovalRequest is what a user is asked before a consequential command runs.
type ApprovalRequest struct {
	// Command is the line, exactly as it would run. It is the whole point of the
	// question: the user is approving THIS text, not a summary of it.
	Command string
	// Reason says why it is being asked about.
	Reason string
	// Rule names the policy rule, so a repeat complaint can be traced to a line of code.
	Rule string
	// Background is set when the question comes from a background agent (spawn_agent), named by
	// Agent. Nobody is watching that agent, and the interface has one question open at a time: an
	// approver answers it only from a standing decision ("allow all commands for this session")
	// and otherwise refuses without opening a question that would cover the main agent's.
	Background bool
	Agent      string
	// Batch, on a question about several lines of one round (Rule BatchRule), is each line with
	// the rule it falls under; Command then holds them one per line. See batchapproval.go.
	Batch []BatchItem
	// Session is the conversation the question belongs to, when the run is a gateway's: an answer
	// that covers the rest of the session has to reach that one, whichever is on screen.
	Session string
}

// Approver asks the user whether a command may run. It returns false to refuse.
//
// It is injected, and it is nil in a run with nobody at the other end. That absence is
// meaningful rather than a nuisance: a command that needs approval and has nobody to ask
// is REFUSED, because running it would be deciding on the user's behalf the one thing the
// policy deliberately does not decide.
type Approver func(ctx context.Context, req ApprovalRequest) (bool, error)

// SetApprover installs the channel a consequential command is confirmed through. It is
// the interface's job to provide one; a batch run leaves it nil.
func (a *Agent) SetApprover(fn Approver) { a.approver = fn }

// confinementAvailable reports whether this platform confines what a command reads (Linux with
// Landlock). A variable so the tests can stand on a platform without it.
var confinementAvailable = sandbox.ConfinementAvailable

// noNewPrivs says whether this process has NO_NEW_PRIVS set. A variable so the tests stand on a
// machine that has it, or does not, whatever runs them.
var noNewPrivs = sandbox.NoNewPrivs

// policyMode is the operator's policy configuration, as the agent applies it.
func (a *Agent) policyMode() policy.Mode {
	shell := shellFor(a.cfg)
	mode := policy.Mode{
		Enforce:    a.cfg.Agent.Policy.Enforce,
		Strict:     a.cfg.Agent.Policy.Strict,
		ApproveAll: a.approveAll(),
		PowerShell: execx.IsPowerShell(shell),
		Cmd:        execx.IsCmd(shell),
		// Where nothing confines a command (Windows, macOS, a kernel without Landlock) the
		// policy is the only thing between a reader and the user's keys.
		Unconfined:          !confinementAvailable(),
		TrustUnconfinedRuns: !a.cfg.Sandbox.AskUnconfinedRuns,
		// The whole disk allowed in the settings: leaving the workspace is the work, not a question.
		FullDisk: a.fullDisk(),
	}
	if a.sandbox != nil {
		mode.Have = a.sandbox.HasTool
		mode.AskFetch = !a.sandbox.ReachesRemotes()
	}
	return mode
}

// SetApproveAllSource makes the agent read agent.approve_all_commands from fn at each command
// instead of from the configuration it was built with, so a choice made in the settings while a
// turn runs reaches that turn's next command. Nil goes back to the configuration.
func (a *Agent) SetApproveAllSource(fn func() bool) { a.approveAllNow = fn }

// approveAll reports whether every command the policy asks about runs without asking, now.
func (a *Agent) approveAll() bool {
	if a.goalApprovesAll() {
		return true
	}
	if a.approveAllNow != nil {
		return a.approveAllNow()
	}
	return a.cfg.Agent.ApproveAllCommands
}

// policyDir is the directory the policy measures "inside" against: the workspace the
// commands actually run in.
//
// It is resolved to an absolute path HERE, in the parent, while the working directory the
// configuration was written for is still in effect. A relative path handed to a child is
// resolved twice, in two processes, and the comparison then measures the wrong directory —
// the same trap the sandbox documents.
func (a *Agent) policyDir() string {
	dir := strings.TrimSpace(a.cfg.Agent.WorkspaceDir)
	if dir == "" || dir == "." {
		if wd, err := filepath.Abs("."); err == nil {
			return wd
		}
		return "."
	}
	if abs, err := filepath.Abs(dir); err == nil {
		return abs
	}
	return dir
}

// planRequest turns a line written by the model into the request that will be executed,
// and reports what may be done with it.
//
// Three modes, and the differences matter:
//
//   - read-only (plan mode): the command is split with a shell-aware tokeniser and checked
//     against the reader allowlist. The request runs the program DIRECTLY, with no shell,
//     so `;`, `>`, `>>`, `&&` or `$(...)` are impossible: there is no interpreter to honour
//     them. A command that is not known to read is refused.
//
// otherwise, policy on: the mandatory floor is applied to the LINE first, the program is
// classified, and a consequential action comes back as Ask for the user to approve. The
// line still runs through the shell — pipes, redirections and globs are what let it do
// real work — but only after the verdict allowed it.
//   - otherwise, policy off: the line goes to the shell unchanged, which is the behaviour
//     this project had before the policy existed. The mandatory floor is applied even
//     here: an operator may choose to run without confirming, and nobody chooses `mkfs`
//     on their own filesystem.
func (a *Agent) planRequest(command string) RequestPlan {
	timeout := a.cfg.Sandbox.Timeout
	// A CHECK (a test runner, a linter, the project's gate) gets the check timeout. Reported
	// from a real session: `make check` outlived the 60 s command timeout, so the run put it in
	// the background and polled it across rounds - and the per-run TMPDIR, deleted when the
	// launching command returned, killed the background `go test` halfway through.
	if a.cfg.Sandbox.CheckTimeout > timeout && len(verificationKeys(command)) > 0 {
		timeout = a.cfg.Sandbox.CheckTimeout
	}
	// A command that waits on a pull request does its waiting without the model. Cut at the
	// command timeout, it would wake the model every few minutes only to be started again, and
	// each of those rounds is a whole prompt spent on "still running".
	if forgeWaitTimeout > timeout && waitsOnForge(command) {
		timeout = forgeWaitTimeout
	}

	if a.readOnly() {
		// The tokeniser is the SHARED one, in readonly, so that the mode that runs programs
		// directly and the mode that classifies them cannot drift into two different ideas
		// of where a line divides. It refuses shell metacharacters, which is what makes
		// read-only mode a guarantee rather than a request: there is no interpreter to
		// honour a pipe or a redirection, so a line containing one cannot run as written.
		name, args, err := readonly.SplitCommand(command)
		if err != nil {
			return RequestPlan{Verdict: policy.Deny, Reason: err.Error(), Rule: "readonly-split"}
		}
		decision := readonly.Check(name, args)
		if !decision.Allowed {
			return RequestPlan{Verdict: policy.Deny, Reason: decision.Reason, Rule: "readonly"}
		}
		return RequestPlan{
			Request: execx.Request{Command: name, Args: args, Timeout: timeout},
			Verdict: policy.Allow,
			Reason:  decision.Reason,
			Rule:    "readonly",
		}
	}

	dir := a.policyDir()
	mode := a.policyMode()
	shell := shellFor(a.cfg)

	// The line is analysed as a whole, in segments, because that is what a line is: `ls`
	// followed by `> file` is a reader and a write, and judging it by its first word would
	// let the second half run. The mandatory floor is applied inside, on the raw text,
	// before anything is classified.
	d := mode.DecideLine(command, dir)
	plan := RequestPlan{
		// With the policy off nobody is confirming anything, and confining would be a second
		// policy the operator switched off.
		Request: execx.Request{Command: shell, Args: execx.ShellArgs(shell, command), Timeout: timeout,
			Unconfined: !mode.Enforce},
		Verdict:   d.Verdict,
		Reason:    d.Reason,
		Rule:      d.Rule,
		Mandatory: d.Mandatory,
	}
	// "Allow all commands" is the person saying yes to every line beforehand, so a line that gains
	// privileges runs as an approved one would: confined, NO_NEW_PRIVS would stop sudo cold.
	// One that changes what git runs is undone after any other command (see sandbox.guardGit), and one
	// that talks to a git host has neither network nor keys in any other (see sandbox.ReachesRemotes).
	if mode.ApproveAll && d.Verdict == policy.Allow &&
		(policy.Elevates(command) || mode.ChangesGitInternals(command, dir) || mode.UsesRemote(command, dir)) {
		approveRequest(&plan.Request, command)
	}
	return plan
}

// approveRequest marks a request as one a person allowed by name. It writes anywhere and gets git's
// logins, but still runs confined away from motita's own keys (see execx.Request.Approved). A line
// that gains privileges - sudo and the other set-user-ID programs - runs unconfined as before:
// the confinement would take from it exactly what the person approved it for.
func approveRequest(req *execx.Request, command string) {
	req.Approved = true
	if policy.Elevates(command) {
		req.Unconfined = true
	}
}

// sudoNoTerminal are the ways sudo (and doas) say they have nowhere to ask for a password.
var sudoNoTerminal = []string{"a terminal is required", "a password is required", "no tty present"}

// withSudoHint explains a privileged command that failed because a command has no terminal to
// type a password in. Approving it lets it run; it cannot make sudo ask for a password, and the
// bare "terminal is required" reads as if the agent had refused.
func withSudoHint(command, output string, exit int) string {
	if exit == 0 || !policy.Elevates(command) {
		return output
	}
	low := strings.ToLower(output)
	if strings.Contains(low, "no new privileges") || noNewPrivs() {
		return output + "\n[hint: the command was approved and ran unconfined, but " + sandbox.NoNewPrivsHint +
			" Nothing in this session can change that: do not retry, and do not report the work as done. " +
			"Tell the user this exact fix and what is still unapplied]\n"
	}
	for _, m := range sudoNoTerminal {
		if strings.Contains(low, m) {
			return output + "\n[hint: the command was approved and ran, but sudo needs a password and a " +
				"command has no terminal to type it in. Passwordless sudo (NOPASSWD) for this command would " +
				"let it run; otherwise ask the user to run it themselves]\n"
		}
	}
	return output
}

// approve asks the user about a consequential command.
//
// It returns an error when there is nobody to ask, and the error is not a failure to
// report but the ANSWER: the request could not be approved because no approval was
// possible, and the action does not run. Saying that plainly is better than a silent
// refusal, which reads as "the agent decided not to".
func (a *Agent) approve(ctx context.Context, plan RequestPlan, command string) (bool, error) {
	if a.approver == nil {
		return false, fmt.Errorf("this action needs your approval and there is nobody to ask " +
			"(a run started from a script or a job has no user): set agent.policy.enforce=false " +
			"to run such actions without asking")
	}
	return a.approver(ctx, ApprovalRequest{
		Command: command,
		Reason:  plan.Reason,
		Rule:    plan.Rule,
	})
}

// readOnly reports whether the agent is in the mode that changes nothing.
func (a *Agent) readOnly() bool {
	return a.cfg.Agent.ReadOnly
}

// ShellFor is the interpreter cfg's command lines run through, for a caller that writes a line
// for it (the typed shell's folder prefix, see tui.AppRunner.RunShell).
func ShellFor(cfg config.Config) string { return shellFor(cfg) }

// shellFor returns the interpreter for the platform this binary runs on. It is a
// small indirection so the agent does not import the platform files of cmd/chat.
func shellFor(cfg config.Config) string {
	if cfg.Agent.Shell != "" {
		return cfg.Agent.Shell
	}
	return defaultShell()
}

// shellRequest is the request that runs line through the configured shell, handed to it the
// way that shell expects (see execx.ShellArgs).
func (a *Agent) shellRequest(line string) execx.Request {
	shell := shellFor(a.cfg)
	return execx.Request{Command: shell, Args: execx.ShellArgs(shell, line)}
}
