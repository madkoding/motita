package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/madkoding/motita/internal/anchor"
	"github.com/madkoding/motita/internal/llm"
	"github.com/madkoding/motita/internal/steer"
	"github.com/madkoding/motita/internal/task"
)

// DIRECT MODE (agent.direct). The phased loop answers each round with one JSON object (actions,
// final action, notes, done), rebuilt from a 20 KB prompt, between an analysis before it and a
// synthesis after it, with several layers that send a claim of "done" back. A strong model spends
// rounds fitting that protocol instead of doing the work. Direct mode is the loop a coding agent
// runs: one conversation, native tool calls (a shell, write a file, edit a file, recall, remember),
// and the turn ends when the model stops calling tools. Nothing safe is lost: every tool call runs
// through the same round as a phased action, so the policy, the approvals, the sandbox, the guards
// on fake checks and the write limits all apply. The project's gate runs once, when the model
// says it is finished and the tree changed; a red gate goes back into the same conversation.

// directAskAgain is how many replies in a row that say nothing usable (cut, empty or repeating
// themselves) are asked again, with a note, before the run ends on it.
const directAskAgain = 3

// directReconnects is how many replies in a row may break off half way before the run ends on it.
const directReconnects = 5

// directEmptyNote is what a reply with nothing in it is followed by.
const directEmptyNote = "Your last reply was empty. If the request is done, answer with what you did; " +
	"if not, continue with the tools."

// directRepeatNote is what a reply cut for repeating itself is followed by.
const directRepeatNote = "Your last reply was cut because it kept repeating the same text. " +
	"Continue from where you were, briefly, without repeating yourself."

// directNoGate is said of a project that declares no gate. The phased rules ask for one to be written;
// here a turn may be a question or a small errand, and that would be work nobody asked for.
const directNoGate = "- This project declares no check of its own (.motita/anchor, a Makefile with check or test, " +
	"go.mod, package.json...), so a change ends as done but NOT verified. Run what the project does have (README, " +
	"CI workflow, scripts) yourself and say what you ran.\n" +
	"- To have it checked from then on, its commands go in .motita/anchor, one per line; the person is asked before " +
	"a gate written during the run counts.\n"

// toolStreamer is what direct mode needs from an engine: a tool-calling stream. *llm.Client is one.
type toolStreamer interface {
	CompleteToolsStream(ctx context.Context, messages []llm.Message, tools []llm.Tool) <-chan llm.StreamChunk
}

// directPrompt opens the conversation. It states the job and the few rules the code does not
// enforce on its own; the machine's layout follows it.
const directPrompt = `You are Motita, a coding agent working in the person's project with real tools.

Keep going until the request is resolved, then answer. Work the way an experienced engineer does:
look at what you need, change it, run the project's checks and a test for what you changed, fix
what fails, and stop when it is done. Use what you already know; use the tools for facts about
this machine and this code.

- Tools: shell runs one command line in the working directory; write_file and edit_file change
  files exactly as given (prefer them to heredocs or sed); recall and remember reach the person's
  memory, the procedures and this project's lessons.
- Several independent calls can go in one turn; they run as one round, reads side by side.
- Stay in the working directory. A command the policy asks about waits for the person's approval;
  a refused or declined command is final: choose another way, do not repeat it.
- Never fake a check (no stand-in executables, no edited test scripts) and never say a check
  passed unless its output showed it. If something cannot run here, say so plainly.
- Commits and pull request titles are semantic: type(scope): description.
- When the work is done, stop calling tools and answer in the person's language: what you
  changed, how you checked it, and anything left or worth their decision. When the request only
  needed an answer, give it.
%s
A change is judged by the program once you answer (your answer is the claim of done):
%s
Working directory: %s
%s%s`

// directRun is one direct run: its conversation and what it has done so far.
type directRun struct {
	a    *Agent
	ctx  context.Context
	t    task.Task
	res  TaskResult
	msgs []llm.Message
	// from is what the run is judged against (see judge.go).
	from *startPoint
	// mem keeps the last run of each check the model ran, and nothing else: the conversation holds
	// every output already.
	mem *workMemory
	// used says the run called a tool at all.
	used bool
	// gateTry counts the answers the gate or the final action refused, and gateRound is the round
	// of the last one.
	gateTry, gateRound int
	// checkTries counts the answers sent back over a check of the run's own that still fails, and
	// checkRound is the round of the last one.
	checkTries, checkRound int
	// goalChecks counts the times a goal was asked to check its work before stopping, and
	// workedSinceCheck says it called tools after the last one. See goalCheck.
	goalChecks       int
	workedSinceCheck bool
	// again counts the replies in a row that said nothing usable (see askAgain).
	again int
	// partial is the answer so far when the output limit cut it, and cuts how many replies it cut:
	// the ones after are given more room.
	partial string
	cuts    int
	// broke counts the replies in a row that broke off half way (see reconnect).
	broke int
	// trail is what each round did, one line each, kept with the turn (see noteTrail).
	trail []string
	stallWatch
}

// direct runs a task in direct mode.
func (a *Agent) direct(ctx context.Context, t task.Task) TaskResult {
	start := time.Now()
	r := &directRun{a: a, ctx: ctx, t: t, res: TaskResult{Task: t.Description, Kind: KindTask},
		from: a.takeStart(ctx), mem: &workMemory{checksOnly: true}}
	defer r.from.before.close(ctx)
	a.holdTo(r.from)
	a.steer.Begin()
	defer a.steer.End()
	r.msgs = []llm.Message{
		{Role: "system", Content: a.directSystem(ctx, t)},
		{Role: "user", Content: t.Description + r.resumed(),
			Images: llm.AttachedImages(a.cfg.Agent.WorkspaceDir, t.Description)},
	}
	a.report("working directly...")
	defer func() { r.res.DurationMS = time.Since(start).Milliseconds() }()
	for {
		if why := a.spendBudget(ctx, r.res.Attempts, a.maxSteps(), ""); why != "" {
			return r.end(why)
		}
		r.res.Attempts++
		a.noteRound(r.res.Attempts)
		if done := r.step(); done {
			return r.res
		}
	}
}

// end closes a run that did not pass, and fires the escalation the configuration states for one. A
// person who cancelled knows already.
func (r *directRun) end(reason string) TaskResult {
	if r.ctx.Err() != nil {
		reason = "the run was cancelled"
	}
	r.res.Reason = reason
	r.a.report("%s", reason)
	if r.ctx.Err() == nil {
		r.a.escalate(r.ctx, "")
	}
	return r.res
}

// directSystem is the system prompt: the job, the machine's layout and what the turn knows.
func (a *Agent) directSystem(ctx context.Context, t task.Task) string {
	vars := a.baseVariables(t)
	machine := strings.TrimSpace(vars["project"] + vars["tools"])
	if machine != "" {
		machine += "\n"
	}
	known := "\n## Conversation so far\n" + a.dialogue() + "\n"
	if b := a.contextBrief(ctx, t, 0); b != "" {
		known += "\n" + b + "\n"
	}
	var notes strings.Builder
	for _, group := range a.extraTools() {
		notes.WriteString("- " + group.note + "\n")
	}
	rules := vars["rules"]
	if rules == noGateRules {
		rules = directNoGate
	}
	return fmt.Sprintf(directPrompt, notes.String(), rules, a.cfg.Agent.WorkspaceDir, machine, known)
}

// step asks the model for its next turn and acts on it. It reports whether the run ended.
func (r *directRun) step() bool {
	if notes := r.a.steer.Take(); len(notes) > 0 {
		for _, n := range notes {
			r.a.report("you: %s", n)
		}
		r.msgs = append(r.msgs, llm.Message{Role: "user", Content: steer.Note(notes)})
	}
	call, done := r.a.steer.Call(r.ctx)
	reply, err := r.a.directReply(llm.WithMoreOutput(call, r.cuts), r.msgs)
	// The person wrote while the model answered, or as it finished its answer: the reply is
	// dropped and the turn is asked again with the message in front of it.
	cut := steer.Interrupted(r.ctx, call) || (err == nil && !reply.WantsTools() && r.a.steer.Pending())
	done()
	if cut {
		return false
	}
	if why, note := r.unusable(reply, err); why != "" {
		return r.askAgain(why, note)
	}
	if err != nil {
		return !r.reconnect(err) && r.failed(err)
	}
	r.broke = 0
	r.msgs = append(r.msgs, llm.Message{
		Role: "assistant", Content: reply.Content, ToolCalls: reply.Calls, Thinking: reply.Thinking,
		Signed: reply.Signed,
	})
	if reply.WantsTools() {
		r.used, r.workedSinceCheck = true, true
		r.again, r.partial = 0, ""
		outs := r.a.directRunAll(r.ctx, reply.Calls, r.mem, r.res.Attempts)
		stalled := r.stalled(reply.Calls, outs)
		r.deliver(outs)
		for i, out := range outs {
			r.msgs = append(r.msgs, llm.Message{Role: "tool", Content: out, ToolCallID: reply.Calls[i].ID})
		}
		r.showScreen()
		r.noteTrail(reply)
		r.shrinkOutputs()
		// A change is noted when it happens: one put back later is still judged by the gate.
		r.a.unchanged(r.ctx, r.from)
		if stalled {
			r.end(r.stallReason())
		}
		return stalled
	}
	r.stallWatch = stallWatch{}
	return r.answer(strings.TrimSpace(r.partial + reply.Content))
}

// reconnect waits to ask again for a reply that broke off half way, and reports whether the run goes
// on. No tool of that reply ran, so asking again loses nothing; ending there lost the whole task.
func (r *directRun) reconnect(err error) bool {
	if r.broke >= directReconnects || !llm.BrokeOff(err) {
		return false
	}
	wait := min(r.a.cfg.LLM.BackoffInitial<<r.broke, r.a.cfg.LLM.BackoffMax)
	r.broke++
	r.a.report("the reply broke off half way (%s); asking again (%d/%d)", err, r.broke, directReconnects)
	r.a.log.Warn("the reply broke off; asking again", "try", r.broke, "wait", wait.String(), "error", err,
		"detail", llm.Detail(err))
	select {
	case <-r.ctx.Done():
		return false
	case <-time.After(wait):
		return true
	}
}

// directStallNote is what a round that repeats an earlier one is answered with.
const directStallNote = "\n\n[These calls repeated an earlier turn exactly: the same calls, the same output. " +
	"Repeating them again will not change anything. Do something different, or, if the request is done or " +
	"cannot go on, stop calling tools and answer.]"

// stalled notes a round that repeats an earlier one, tells the model when it keeps doing so, and
// reports whether the run has to end on it.
func (r *directRun) stalled(calls []llm.ToolCall, outs []string) bool {
	var signature strings.Builder
	for i, tc := range calls {
		fmt.Fprintf(&signature, "%s %s\x00%s\x00", tc.Function.Name, tc.Function.Arguments, stallOutput(outs[i]))
	}
	r.note(signature.String(), false)
	if r.repeats >= stallWarnAt {
		outs[len(outs)-1] += directStallNote
	}
	return r.repeats >= stallStopAt
}

// failed ends the run on an error of the engine.
func (r *directRun) failed(err error) bool {
	reason := "could not reach the reasoning engine: " + err.Error()
	if errors.Is(err, llm.ErrRefused) {
		reason = err.Error()
	}
	r.end(reason)
	return true
}

// unusable says why a reply cannot be acted on although the engine answered, and the note that asks
// for another: it was cut for repeating itself, it has nothing in it, or the output limit cut the
// answer. Each used to end the turn, and the last two as a finished task.
func (r *directRun) unusable(reply llm.Reply, err error) (why, note string) {
	cut := err == nil && reply.FinishReason == llm.StopLength
	if cut {
		r.cuts++
	}
	switch {
	case errors.Is(err, llm.ErrRepeating):
		return "it kept repeating the same text", directRepeatNote
	case err == nil && reply.Empty():
		return "its replies were empty", directEmptyNote
	case cut && !reply.WantsTools():
		r.partial += reply.Content
		r.msgs = append(r.msgs, llm.Message{Role: "assistant", Content: reply.Content, Signed: reply.Signed})
		return "the output limit kept cutting its answer", llm.ContinueNote
	default:
		return "", ""
	}
}

// askAgain follows a reply that cannot be used with a note and asks the turn again, at most
// directAskAgain times in a row. It reports whether the run ended.
func (r *directRun) askAgain(why, note string) bool {
	if r.again >= directAskAgain {
		r.res.Summary = strings.TrimSpace(r.partial)
		r.end(fmt.Sprintf("the model gave no usable answer %d times in a row: %s", r.again+1, why))
		return true
	}
	r.again++
	r.a.log.Warn("the reply could not be used; asking again", "reason", why, "try", r.again)
	r.msgs = append(r.msgs, llm.Message{Role: "user", Content: note})
	return false
}

// The tool outputs a direct run keeps: the newest few up to roundDetailOutput, the next ones
// up to roundDetailOlder, and every older one to a few lines. Nothing else trims the conversation
// of this mode, so a long run of big outputs would end in a "context length" error that cannot be
// retried and the work would be lost.
const (
	directWholeOutputs  = 4
	directOlderOutputs  = 24
	directOldestOutputs = 400
)

// shrinkOutputs cuts the tool outputs of the conversation by how old they are.
func (r *directRun) shrinkOutputs() {
	seen := 0
	for i := len(r.msgs) - 1; i >= 0; i-- {
		if r.msgs[i].Role != "tool" {
			continue
		}
		seen++
		var limit int
		switch {
		case seen > directOlderOutputs:
			limit = directOldestOutputs
		case seen > directWholeOutputs:
			limit = roundDetailOlder
		default:
			limit = roundDetailOutput
		}
		r.msgs[i].Content = truncateMiddle(r.msgs[i].Content, limit)
	}
}

// answer closes the run on the model's answer: a reply when nothing changed, the gate otherwise.
func (r *directRun) answer(text string) bool {
	a := r.a
	if r.waitsForAgents() || r.goalCheck() {
		return false
	}
	r.res.Summary = text
	if r.onlyAnswered() {
		return r.reply(text)
	}
	if r.openCheck() {
		return false
	}
	v := a.judge(r.ctx, r.from, nil)
	r.res.Validation = &v
	if !v.Pass {
		return r.refused(v.Reason, gateFeedback(v))
	}
	if !r.finalAction() {
		return r.refused(r.res.Reason, r.res.Reason+"\nFix what stopped it, then answer again.")
	}
	r.res.Pass, r.res.Reason = true, v.Reason+r.mem.unproven()
	a.report("task finished: %s", v.Reason)
	return true
}

// reply closes a turn that only needed an answer.
func (r *directRun) reply(text string) bool {
	// Work nobody watches ends with the final action even when it changed nothing (a nightly check
	// that notifies): only words, an answer somebody is reading, and a commit of nothing have none.
	unwatched := r.used && !r.a.Interactive && !strings.EqualFold(r.a.cfg.FinalAction.Kind, "git_commit")
	if unwatched && !r.finalAction() {
		return r.refused(r.res.Reason, r.res.Reason+"\nFix what stopped it, then answer again.")
	}
	r.res.Kind, r.res.Pass, r.res.Reply = KindChat, true, text
	r.res.Reason = "answered; no file changed"
	r.a.converse(r.t, text)
	return true
}

// finalAction runs the configured final action and reports whether it went well; when it did not, the
// result's reason says why.
func (r *directRun) finalAction() bool {
	did, err := r.a.runFinalAction(r.ctx, Command{Description: truncate(firstLineOf(r.t.Description), 200)}, "")
	r.res.FinalAction = did
	if err != nil {
		r.res.Reason = fmt.Sprintf("the final action failed: %v\nOutput: %s", err, did)
	}
	return err == nil
}

// refused hands an answer the gate or the final action refused back to the model, up to
// agent.max_retries times. The same answer given again with no work in between ends the run: it would
// only be refused again. It reports whether the run ended.
func (r *directRun) refused(reason, note string) bool {
	limit := r.a.directGateLimit()
	unmoved := r.gateTry > 0 && r.res.Attempts == r.gateRound+1 && !r.a.isGoal()
	if r.gateTry >= limit || unmoved || r.ctx.Err() != nil {
		r.end(reason)
		return true
	}
	r.gateTry, r.gateRound = r.gateTry+1, r.res.Attempts
	r.a.report(directGatePrefix+" (%d/%d)", r.gateTry, limit)
	r.msgs = append(r.msgs, llm.Message{Role: "user", Content: note})
	return false
}

// onlyAnswered reports a turn that needed no verdict: nothing was changed, and nothing the
// configuration states is left to check. A configured check (anchor kind command, or checks) says
// what a task must achieve, so it is not skipped for work done with tools, nor for a run nobody
// watches; a person who got words back for words can see for themselves.
func (r *directRun) onlyAnswered() bool {
	kind := strings.ToLower(r.a.cfg.Anchor.Kind)
	switch {
	case !r.used && (r.a.Interactive || kind == "auto"):
		return true
	case kind == "auto":
		return r.a.untouched(r.ctx, r.from)
	default:
		// With no anchor at all there is nothing to run, and an unchanged tree needs none.
		return anchor.None(kind) && r.a.unchanged(r.ctx, r.from)
	}
}

// openCheck sends the answer back while a check the run ran itself still fails, and reports whether
// it did: the anchor only runs what the project declares, so it can be green over it. An answer given
// again with no work in between is taken: the model has said what it will not or cannot fix, and the
// result names the check.
func (r *directRun) openCheck() bool {
	open := r.mem.openFailures()
	round := r.res.Attempts
	if len(open) == 0 || r.checkTries >= maxVerifyChallenges || (r.checkTries > 0 && round == r.checkRound+1) {
		return false
	}
	r.checkTries, r.checkRound = r.checkTries+1, round
	r.a.report(failingCheckPrefix+"; sending the run back to it (%d/%d)", r.checkTries, maxVerifyChallenges)
	r.msgs = append(r.msgs, llm.Message{Role: "user", Content: directOpenCheck(open)})
	return true
}

// directOpenCheck tells the model which of its own checks still fails.
func directOpenCheck(open []verifRecord) string {
	var b strings.Builder
	b.WriteString("You changed files and stopped, but a check you ran is still failing and no later run of it " +
		"passed:\n" + openCheckList(open))
	b.WriteString("Fix it and run it again. If it failed before your change, show it: run the same check on a clean " +
		"worktree of HEAD and compare. If it cannot run here, or the failure is not yours to fix, answer again and " +
		"say so plainly, naming the check. Never report it as passing.")
	return b.String()
}

// gateFeedback is what a red gate tells the model.
func gateFeedback(v anchor.Result) string {
	var b strings.Builder
	b.WriteString("The project's checks ran on your change and did not pass: " + v.Reason + "\n")
	for _, c := range v.Checks {
		if c.Pass {
			continue
		}
		fmt.Fprintf(&b, "\n$ %s (exit %d)\n%s\n", c.Command, c.Exit, truncateMiddle(c.Output+c.Error, 4000))
	}
	b.WriteString("\nFix what they name and run them again, or, if a failure is not yours and cannot be " +
		"fixed here, say so in your answer.")
	return b.String()
}

// directReply reads one streamed turn of the model.
func (a *Agent) directReply(ctx context.Context, msgs []llm.Message) (llm.Reply, error) {
	eng := a.toolEngine
	if eng == nil {
		eng = a.engine
	}
	var acc llm.StreamResult
	defer since(&a.clock.model, &a.clock.modelCalls, time.Now())
	for chunk := range eng.CompleteToolsStream(ctx, msgs, a.directTools()) {
		switch chunk.Event {
		case llm.StreamError:
			return llm.Reply{}, chunk.Error
		default:
			acc.Handle(chunk)
		}
	}
	return acc.FinalReply(), nil
}

// directRun runs one tool call as a round of one action and returns what it printed.
func (a *Agent) directRun(ctx context.Context, tc llm.ToolCall) string {
	return a.directRunAll(ctx, []llm.ToolCall{tc}, nil, 0)[0]
}

// directRunAll runs the tool calls of one reply as ONE round, so independent reads run side by
// side and the commands that need approval are asked together, and returns each call's output in
// the order of the calls. A call whose arguments cannot be read is answered without running.
func (a *Agent) directRunAll(ctx context.Context, calls []llm.ToolCall, mem *workMemory, round int) []string {
	outs := make([]string, len(calls))
	var actions []Command
	var at []int
	for i, tc := range calls {
		c, err := a.directCommand(tc)
		if err != nil {
			outs[i] = "Error: " + err.Error()
			continue
		}
		actions, at = append(actions, c), append(at, i)
	}
	if len(actions) == 0 {
		return outs
	}
	for j, out := range a.runEach(ctx, actions, mem, round) {
		outs[at[j]] = out
	}
	return outs
}
