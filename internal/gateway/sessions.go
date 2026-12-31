package gateway

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/madkoding/motita/internal/agent"
	"github.com/madkoding/motita/internal/gitx"
	"github.com/madkoding/motita/internal/intent"
	"github.com/madkoding/motita/internal/policy"
)

// deleteStopTimeout is how long a deletion waits for a cancelled run to finish
// unwinding before giving up and reporting it.
//
// It is a var rather than a const so a test can set it small: reaching the timeout
// with the real value would mean a ten-second test, and the branch would go
// unexercised. The repository already uses this shape for its other seams
// (launchCommand, listenAndServe).
//
// Generous on purpose: the wait is normally milliseconds, because the cancellation
// kills the sandbox's whole process group and there is no command left to wait for.
// Ten seconds is long enough that a slow-but-honest unwind is never mistaken for a
// stuck one, and short enough that a user pressing Delete is not left staring at a
// request that never returns.
var deleteStopTimeout = 10 * time.Second

// DefaultSession is the conversation every gateway has, and the one an embedded client uses.
//
// It exists because the common case is one conversation, not zero: the terminal that started this
// process talks to this id, and a client that only ever wanted to talk to "the agent" should not
// have to open a conversation first in order to do it.
const DefaultSession = "default"

// defaultMaxSessions bounds how many conversations one process holds IN MEMORY.
//
// A conversation that is idle costs very little by itself (measured: ~14 kB for the
// struct and its service shell), so the ceiling is NOT a memory-leak guard for the
// struct — it is a bound on how many TRANSCRIPTS are resident, because a transcript
// can be megabytes and the restore used to load every one on disk without checking.
// Sixty-four is far more than the handful of front ends this serves and costs under
// 1 MB of struct overhead, while keeping the recent conversations a user is likely
// to return to hot.
const defaultMaxSessions = 64

// conversation is ONE agent conversation: the service that speaks for it, the right to run in
// it, and the question waiting to be answered in it.
//
// The run slot and the approval slot live HERE rather than on the Server, and that move is the
// whole feature. They used to live on the Server, with a comment saying why: an agent has one
// conversation, so two runs at once would interleave two tasks into one transcript. That reason
// is about a CONVERSATION and not about a process - so with several conversations there are
// several slots, and two front ends can work at the same time without sharing a transcript.
type conversation struct {
	id  string
	svc Service

	// stateMu guards the three small facts the list endpoint reads and the run slot. One lock
	// for all of them because they are always read together, and a lock per field would be
	// three chances to forget one.
	stateMu  sync.Mutex
	created  time.Time
	lastUsed time.Time
	running  bool
	// rev counts the times the run slot was taken or let go: it moves whenever a turn starts or
	// ends (and with a reset or a restore), and never on a read. lastUsed moves on every request,
	// reads included, so it cannot tell a page that the conversation changed. See sessionfeed.go.
	rev uint64
	// terminal is the terminal holding the run slot, nil when none is open (see terminal.go).
	terminal *terminalHold
	// titling is set while a title is being generated for this conversation (see autoTitle).
	titling bool
	// prWatch is what the gateway is doing about the session's pull request, nil when nothing.
	prWatch    *PRWatchView
	prFixedKey string // the push whose failure was last handed to the agent
	// prSeen is the comment IDs the watch has already taken in (see prWatchRecord.Seen).
	prSeen []string
	// prRepoWatches are the watches of the pull requests of the session's other repositories, by the
	// name a request gives the repository (see repoName); prWatch is the first one's. Not saved.
	prRepoWatches map[string]*PRWatchView
	// ciRev is the push whose CI was last read, and ciRevAt when it was first seen (see awaitedCI).
	ciRev   string
	ciRevAt time.Time
	// lastTask is the most recent task or plan prompt submitted to this
	// conversation. It is saved so that a session interrupted by a gateway
	// restart (an upgrade) can be resumed automatically: the new process
	// reads it from the persisted record and re-submits it.
	lastTask string
	// lastKind is "task" or "plan", recording which mode the last run was
	// in. An interrupted plan and an interrupted task resume differently.
	lastKind string
	// lastAuto is how auto mode routed the last message it classified, so the next one can be
	// recognised as the person correcting it.
	lastAuto intent.Decision
	// agents is the latest snapshot of the agents of the run in flight, or of the last run. It is
	// kept here and not on the run so a session whose agents finished still says what they did.
	agents []agent.AgentInfo
	// title is the human-readable label a front end draws for this conversation. It is empty
	// until the first turn completes and an auto-title is derived from it, and it may be
	// changed by the user at any time through the rename endpoint.
	title string
	// projectID is the project this conversation belongs to, or empty when it
	// is a free-standing session. A session that belongs to a project runs
	// with its workspace set to the project's directory.
	projectID string
	// parentID is the main session of the project when this one is a thread of it, empty for a
	// main session or a free-standing one. See sessionthreads.go.
	parentID string
	// workspace is the directory the agent works in. It is empty for a
	// free-standing session. For a session in a git project it is the
	// session's OWN worktree, and projectDir below is the project it branches
	// from; for one that belongs to a non-git project the two are the same.
	// It is read to report the directory and the branch a session is on, so a
	// front end can show them without another round-trip.
	workspace string
	// projectDir is the project's own checkout, and it is what a session's
	// branch is compared against when deciding whether there is work to
	// integrate. Empty for a free-standing session.
	//
	// It is tracked separately from workspace because they differ exactly when
	// the feature is working: a session with its own worktree reports that
	// worktree as its workspace, and comparing its branch against ITSELF would
	// always report "nothing to merge".
	projectDir string
	// baseBranch is the project's main branch as decided when the session was placed: what its
	// work starts from and is compared with (see sessionbase.go).
	baseBranch string
	// worktreeReleased marks a merged session whose worktree was given back (see
	// releaseMergedWorktree): it runs in the project's folder now, and continues isolated.
	worktreeReleased bool

	// current is the run in flight, and nil when there is none.
	//
	// It replaces the loose context.CancelFunc the run used to be: a run is now an object that
	// owns its events, its subscribers and its pending approval, and the conversation only has
	// to know WHICH one is live so a client that reconnects can find it. Guarded by stateMu,
	// the same lock as `running`, because the two are read together: the run slot being taken
	// IS a run being current.
	current *run
	// lastRun is the run that ended last, kept so a client that lost its connection just before
	// the end and reattaches by the run's id is given its outcome instead of a 404. Guarded by
	// stateMu, like current.
	lastRun *run
	// pending are the approvals waiting to be answered, oldest first. Only the first is asked: the
	// others wait their turn, and are announced when it comes, so one never takes another's place
	// on a screen that shows one at a time.
	//
	// It lives on the CONVERSATION rather than inside the run so that a client which reconnects
	// can be told about it: the question was asked while it was away, and a client that is not
	// told will sit forever watching a run that is waiting for the answer it will never give.
	pending []*pendingApproval
	// autoApprove is the user's "allow all commands for this session": while it is set, every
	// command the policy would ASK about is approved without asking. It never reaches what the
	// policy DENIES - that is decided before any approver is consulted - nor the questions that
	// are not commands (agent.BudgetRule, agent.GateRule). It is saved with the
	// session (sessionRecord.AutoApprove), so a restart or an upgrade does not make the user
	// give the same answer again; the pill in the interface says it is on and takes it back.
	// Guarded by stateMu.
	autoApprove bool
	// approvedLines are the exact lines the person approved once in this session under a rule
	// whose yes may answer the same line again (policy.Repeatable): `go test ./...` on a platform
	// without Landlock is asked the first time, not at every turn. Kept in memory only, so a
	// restart asks again. Guarded by stateMu.
	approvedLines map[string]bool

	// merged marks a session whose work has already been integrated back into
	// the project. A merged session is read-only: it still appears in the list,
	// but tasks and plans are refused because continuing would write on a branch
	// whose history is already part of the project.
	merged bool
	// mergedSha is the commit produced by the integration, if any.
	mergedSha string

	// checkpoints is one record per user input, oldest first: where to go back to, and what
	// the agent did on the way. See checkpoints.go. Guarded by cpMu, a lock of its own because
	// a run appends a step for every progress line and must not contend with stateMu readers.
	cpMu        sync.Mutex
	checkpoints []*checkpoint

	// queue holds messages sent while a run was in flight, oldest first. Guarded by stateMu.
	// It is per conversation, so a busy session never holds back another one.
	queue []string
	// ultraAsked are the requests the person sent with ultracode and no run has taken yet, and
	// lastUltra says the last run took one. See ultracode.go. Guarded by stateMu.
	ultraAsked map[string]bool
	lastUltra  bool

	// closing is set while the conversation is being deleted (or reset, for the default one) and
	// stays set once it is gone: no run starts in it and no title is written to it. Guarded by
	// stateMu. epoch counts deletions and resets, so work begun before one (a title being
	// generated) can tell that the conversation it was for is no longer there.
	closing bool
	epoch   uint64

	// unlisted marks a conversation a terminal opened for the folder it was launched in. Like the
	// default one, it is left out of the list until something is said in it (see dormant), so
	// opening a terminal and closing it leaves no "New session" behind. Guarded by stateMu.
	unlisted bool
}

// setAutoApprove turns "allow all commands for this session" on or off.
func (c *conversation) setAutoApprove(on bool) {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	c.autoApprove = on
}

// autoApproving reports whether the user allowed every command in this session.
func (c *conversation) autoApproving() bool {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c.autoApprove
}

// rememberLines keeps the lines of an approved question that may be answered again by that yes.
func (c *conversation) rememberLines(items []agent.BatchItem) {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	for _, it := range items {
		if policy.Repeatable(it.Rule) {
			if c.approvedLines == nil {
				c.approvedLines = map[string]bool{}
			}
			c.approvedLines[policy.RepeatKey(it.Rule, it.Command)] = true
		}
	}
}

// linesApproved says every line of a question was approved, as written, earlier in this session.
func (c *conversation) linesApproved(items []agent.BatchItem) bool {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	for _, it := range items {
		if !policy.Repeatable(it.Rule) || !c.approvedLines[policy.RepeatKey(it.Rule, it.Command)] {
			return false
		}
	}
	return len(items) > 0
}

// pendingApproval is one question waiting for a human answer.
type pendingApproval struct {
	id      string
	ch      chan bool
	command string
	reason  string
	rule    string
	// items are the lines the question is about, with their rules: one, or a round's batch.
	items []agent.BatchItem
	// turn is closed when the questions before this one are over.
	turn chan struct{}
}

func newConversation(id string, svc Service) *conversation {
	now := time.Now()
	return &conversation{
		id:       id,
		svc:      svc,
		created:  now,
		lastUsed: now,
		title:    placeholderTitle,
	}
}

// placeholderTitle is the title a session carries until something better names
// it.
//
// It used to embed the creation time ("New session — 02/01 15:04:05"), and the
// time is not gone - it moved to the session's own metadata line, where every
// session shows when it was last used. Two places showing one timestamp meant
// the title was half date, and a title is for the name.
const placeholderTitle = "New session"

// legacyPlaceholderPrefix is the opening of the dated placeholder older builds
// wrote. Sessions persisted by one of those builds are still on disk and still
// unnamed, so they must still be recognised as placeholders - otherwise a
// session created before this change would keep its date forever instead of
// being auto-titled on its next turn.
const legacyPlaceholderPrefix = "New session — "

// isPlaceholderTitle reports whether a title is one nobody chose: the current
// placeholder, or the dated one an older build wrote.
//
// An exact match is required for the current placeholder. A prefix match would
// also swallow a title the user set themselves ("New session notes"), and
// overwriting a name the user typed is worse than leaving a session unnamed.
func isPlaceholderTitle(title string) bool {
	return title == placeholderTitle || strings.HasPrefix(title, legacyPlaceholderPrefix)
}

// touch records that this conversation was just spoken to.
func (c *conversation) touch() {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	c.lastUsed = time.Now()
}

// takeRunSlot reserves this conversation's one run slot, or reports that it is taken.
func (c *conversation) takeRunSlot() bool {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	if c.running || c.closing {
		return false
	}
	c.running = true
	c.rev++
	return true
}

// releaseRunSlot frees it. Called from a defer, so a failing or panicking run cannot leak the
// slot and leave this conversation refusing everybody forever.
func (c *conversation) releaseRunSlot() {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	c.running = false
	c.rev++
}

// isRunning reports whether a run is in flight here.
func (c *conversation) isRunning() bool {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c.running
}

// taskInFlight is what the last run of this conversation was asked.
func (c *conversation) taskInFlight() string {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c.lastTask
}

// currentRun returns the run in flight, if there is one.
//
// This is what a reconnecting client is answered with, and it is why the client keeps nothing: it
// asks the gateway which run is live instead of remembering one.
func (c *conversation) currentRun() (*run, bool) {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	if c.current == nil {
		return nil, false
	}
	return c.current, true
}

// setCurrentRun installs a run as the live one.
//
// The slot is taken by the caller first (takeRunSlot), so by the time this runs there is no other
// run to displace.
func (c *conversation) setCurrentRun(r *run) {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	c.current = r
}

// clearCurrentRun drops the live run, and is called from a defer so a failing or panicking run
// cannot leave a finished one looking live.
func (c *conversation) clearCurrentRun() {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	c.current = nil
}

// endRun gives back the run slot and drops rn as the live run, in one step under the lock that
// guards both.
//
// It acts only while rn IS the live run. A run calls it twice - once before its last event goes
// out (see closeRun) and once more from its defer, in case it never got that far - and by the
// second call the slot may already belong to the next run, which a plain release would free from
// under it.
func (c *conversation) endRun(rn *run) {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	if c.current != rn {
		return
	}
	c.current = nil
	c.lastRun = rn
	c.running = false
}

// runByID finds the run a reconnecting client names: the one in flight, or the last one to end.
// The status says why there is none: 409 when another run is in flight (attaching to it would show
// this client a turn it did not start, and its result as if it were its own), 410 when the run is
// gone and nothing replaced it.
func (c *conversation) runByID(id string) (*run, int) {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	switch {
	case c.current != nil && c.current.id == id:
		return c.current, http.StatusOK
	case c.lastRun != nil && c.lastRun.id == id:
		return c.lastRun, http.StatusOK
	case c.current != nil:
		return nil, http.StatusConflict
	default:
		return nil, http.StatusGone
	}
}

// pendingFor returns the question being asked, but only while rn is the run in flight: the
// question belongs to that run, and a client attached to the one before must not answer it.
func (c *conversation) pendingFor(rn *run) *pendingApproval {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	if c.current != rn {
		return nil
	}
	return c.firstPending()
}

// firstPending is the question being asked, if any. The caller holds stateMu.
func (c *conversation) firstPending() *pendingApproval {
	if len(c.pending) == 0 {
		return nil
	}
	return c.pending[0]
}

// setPendingApproval puts a question behind the ones already waiting, and says whether there are
// any: it is then asked once p.turn closes.
func (c *conversation) setPendingApproval(p *pendingApproval) (waits bool) {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	p.turn = make(chan struct{})
	c.pending = append(c.pending, p)
	return len(c.pending) > 1
}

// pendingApprovalNow returns the question being asked, if any.
func (c *conversation) pendingApprovalNow() *pendingApproval {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c.firstPending()
}

// clearPendingApproval drops the question p, and no other, and gives the next one its turn. It is
// called from a defer so a late answer cannot land on the next one.
func (c *conversation) clearPendingApproval(p *pendingApproval) {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	first := c.firstPending()
	c.pending = slices.DeleteFunc(c.pending, func(q *pendingApproval) bool { return q == p })
	if next := c.firstPending(); next != nil && next != first {
		close(next.turn)
	}
}

// cancelRun stops the run in flight and reports whether there was one to stop.
func (c *conversation) cancelRun() bool {
	rn, ok := c.currentRun()
	if !ok {
		return false
	}
	rn.cancel()
	return true
}

// stopRunForDeletion stops the run in flight and waits for the goroutine to
// finish, so that by the time this returns nothing is still executing on behalf
// of this conversation and nothing will write to it again.
//
// A plain cancellation is not enough for a DELETION. Cancelling only asks the run
// to stop: the goroutine then unwinds from wherever it was - killing the sandbox
// process group, reaching saveSession, and appending its final events (done is
// closed only after all of that; see closeRun) - and deleting underneath that leaves a conversation being torn
// down while a turn is still writing to it. Waiting for the run's own done channel
// is what makes "stop it and then delete it" true rather than two races that
// usually happen to be ordered.
//
// It reports whether there was a run to stop. The wait is bounded: a run that
// ignores its cancellation for longer than this is reported as stopped-on-paper
// rather than blocking the request forever, and the caller decides what to say.
func (c *conversation) stopRunForDeletion(timeout time.Duration) (bool, bool) {
	rn, ok := c.currentRun()
	if !ok {
		return c.stopTerminal(timeout)
	}
	rn.cancel()
	select {
	case <-rn.done:
		return true, true
	case <-time.After(timeout):
		return true, false
	}
}

// SessionStatus is what the list and create endpoints report about one conversation.
type SessionStatus struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	ProjectID string `json:"project_id,omitempty"`
	// ParentID is the id of the project's main session when this session is one of its threads.
	ParentID string `json:"parent_id,omitempty"`
	Branch   string `json:"branch,omitempty"`
	// BaseBranch is the project's main branch the session's work is compared with and proposed
	// into. Absent outside a project, or when its repository has no main branch yet.
	BaseBranch string    `json:"base_branch,omitempty"`
	Created    time.Time `json:"created"`
	LastUsed   time.Time `json:"last_used"`
	Running    bool      `json:"running"`
	// ModelUnserved says the session's model is the local one and its server is not answering: the
	// next message would fail. Only the list fills it in.
	ModelUnserved bool `json:"model_unserved,omitempty"`
	// Queued is how many messages wait behind the run in flight, oldest first: the position of the
	// last one is Queued. Absent when nothing waits.
	Queued int `json:"queued,omitempty"`
	// Rev moves when a turn starts or ends in the session (see conversation.rev): a page that
	// shows the session and did not start that turn reads the conversation again when it moves.
	Rev uint64 `json:"rev"`
	// Terminal reports a person's terminal open in the session: it holds the run slot, so the agent
	// waits for it, but it is not the agent working.
	Terminal bool `json:"terminal,omitempty"`
	// PRWatch is the state of the session's pull request while the gateway follows its CI.
	PRWatch *PRWatchView `json:"pr_watch,omitempty"`
	// Mergeable reports whether the session has work that can be integrated
	// back into the project's base branch. It is true when the session belongs
	// to a project, the session's branch (motita/<id>) exists, and it has
	// commits the base branch does not. A session that was never run in a
	// worktree, or whose work has already been merged, is not mergeable — and
	// the front end shows that as a disabled Integrate button rather than an
	// absent one, so the user knows the action exists even when it has nothing
	// to do yet.
	Mergeable bool `json:"mergeable"`
	// PRReady reports whether a repository of the session's folder has work a pull request could
	// carry. Unlike Mergeable it does not need a worktree of the session's own, so the project's
	// main session, which works in the project's folder, is offered the pull request too.
	PRReady bool `json:"pr_ready,omitempty"`
	// Merged marks a session whose work has already been integrated back into
	// the project. A merged session is read-only: it still appears in the list
	// so the user can see its commit and transcript, but it cannot be written to.
	Merged bool `json:"merged"`
	// MergedSHA is the commit the integration produced, if any. It is what the
	// front end shows when the user asks "which commit did this session make".
	MergedSHA string `json:"merged_sha,omitempty"`
	// Continuable is true when a merged session belongs to a project: the user
	// can open a fresh session from the project's up-to-date base branch.
	Continuable bool `json:"continuable"`
	// WorktreeReleased marks a merged session whose own checkout was given back once its pull
	// request was merged: the work is on the base branch, and nothing of it is left on disk.
	WorktreeReleased bool `json:"worktree_released,omitempty"`
	// Workspace is the directory this session actually runs in. For a session
	// in a git project that is its OWN worktree, not the project's checkout,
	// which is what lets two sessions work at once without editing each
	// other's files. It is empty for a free-standing session.
	Workspace string `json:"workspace,omitempty"`
	// Changes is how many uncommitted changes this session has in its own
	// working tree: modified, staged, deleted, renamed and untracked files,
	// each counted once. It is what the sidebar draws as a count, so a session
	// that has written something does not read as idle. Absent (0) for a
	// session with no workspace, or one that is not a repository.
	Changes int `json:"changes,omitempty"`
	// Worktree is the NAME of the session's worktree directory, which is its
	// id - the last path element rather than the whole path, because the path
	// is long, mostly identical between sessions, and would be truncated to
	// nothing useful in a narrow sidebar. It is what tells two sessions of one
	// project apart at a glance. Empty for a session without its own worktree.
	Worktree string `json:"worktree,omitempty"`
	// AutoApprove is set while the user has allowed every command in this session, so the
	// interface can say so - and offer to take it back.
	AutoApprove bool `json:"auto_approve,omitempty"`
	// AgentsRunning is how many agents the session's run has working in the background right
	// now, not counting the main one. It is what the sidebar draws, so a session whose main agent
	// is waiting on others does not read as stuck.
	AgentsRunning int `json:"agents_running,omitempty"`
	// AwaitingApproval is set while the session's run is blocked on a question about a command, so
	// the sidebar can tell a session that waits for the person from one that is working.
	AwaitingApproval bool `json:"awaiting_approval,omitempty"`
	// Provider and Model are what THIS session's next turn runs with. The model belongs to the
	// session, not to the gateway: each one keeps its own, and the list says which so two
	// sessions on two models can be told apart without opening them.
	Provider string `json:"provider,omitempty"`
	Model    string `json:"model,omitempty"`
}

// GivenTitle is the session's title, "" while nothing has named it.
func (st SessionStatus) GivenTitle() string {
	if st.Title == placeholderTitle {
		return ""
	}
	return st.Title
}

// setAgents keeps the latest snapshot of the run's agents.
func (c *conversation) setAgents(agents []agent.AgentInfo) {
	c.stateMu.Lock()
	c.agents = agents
	c.stateMu.Unlock()
}

// agentsNow is the latest snapshot of the run's agents, never nil: a JSON reader is given [] and
// not null for a session that has none.
func (c *conversation) agentsNow() []agent.AgentInfo {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return append([]agent.AgentInfo{}, c.agents...)
}

// runningSubagents counts the agents of a snapshot that are still working, the main one aside.
func runningSubagents(agents []agent.AgentInfo) int {
	n := 0
	for _, a := range agents {
		if a.Parent != "" && a.State == agent.AgentRunning {
			n++
		}
	}
	return n
}

func (c *conversation) status() SessionStatus {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	st := SessionStatus{ID: c.id, Title: c.title, ProjectID: c.projectID, ParentID: c.parentID,
		Created: c.created, LastUsed: c.lastUsed, Running: c.runningNow(), Rev: c.rev,
		Terminal: c.terminal != nil, AutoApprove: c.autoApprove, AgentsRunning: runningSubagents(c.agents),
		AwaitingApproval: len(c.pending) > 0, Queued: len(c.queue)}
	st.Workspace = c.workspace
	if c.svc != nil {
		cfg := c.svc.Config()
		st.Provider, st.Model = cfg.LLM.Provider, cfg.LLM.Model
	}
	if c.prWatch != nil {
		w := *c.prWatch
		st.PRWatch = &w
	}
	if c.workspace != "" {
		c.workspaceStatus(&st)
	}
	return st
}

// workspaceStatus fills in what a session's checkout says about it: its branch, its own worktree,
// its uncommitted changes and whether it has work to integrate. Called with stateMu held.
func (c *conversation) workspaceStatus(st *SessionStatus) {
	ctx := context.Background()
	st.Branch = gitx.Display(ctx, c.workspace)
	// The worktree is a session's OWN directory, and naming it here is what
	// tells two sessions of one project apart: they share a project, a
	// branch prefix and a title format, and the only thing that differs is
	// the directory each one runs in.
	//
	// Asked of git rather than compared with the project directory: a
	// session that fell back to the project's checkout has no worktree of
	// its own, and calling that directory one would be inventing a
	// distinction the filesystem does not make. The listing also settles
	// the symlinked and relative spellings of the same path, which a string
	// comparison does not.
	//
	// The project's own checkout IS a listed worktree of its repository, so
	// "git knows this path" is not the question - the question is whether
	// this path is somewhere OTHER than the project. Without that second
	// test a session that fell back to the project's checkout reports the
	// project's directory as its worktree, which is the one thing it is not.
	st.Worktree = c.ownWorktreeName(ctx)
	// Changes is read from the session's own tree, so the count is the work
	// this session has done. An unreadable tree reports 0 rather than an
	// error: the count decorates a badge, and a badge that cannot be
	// computed should be absent rather than break the sidebar.
	repos := repoDirsIn(ctx, c.workspace)
	st.Changes = changesAcross(ctx, repos)
	if !c.merged {
		// Something a pull request could carry: uncommitted changes, or commits on a work branch.
		// It does not need the session to have a worktree of its own: the project's main session
		// works in the project's folder, and its work is as proposable as an isolated session's.
		st.PRReady = st.Changes > 0 || slices.ContainsFunc(repos, func(dir string) bool { return hasOwnCommits(ctx, dir) })
	}
	// Mergeable compares the session's branch against the PROJECT's branch,
	// not against whatever the session's own checkout is on. A session with
	// its own worktree reports its own branch (motita/<id>), so comparing
	// the two would always say "nothing ahead" - the one answer that is
	// never useful here.
	base := st.Branch
	if c.projectDir != "" {
		base = gitx.Display(ctx, c.projectDir)
	}
	// The project's main branch, when it is known: the folder's own branch is only the fallback
	// for a repository without one. A folder sitting on a session's branch would otherwise be
	// the base every session is compared with.
	if c.baseBranch != "" && gitx.BranchExists(ctx, c.projectDir, c.baseBranch) {
		base = c.baseBranch
		st.BaseBranch = base
	}
	if c.merged {
		st.Merged = true
		st.MergedSHA = c.mergedSha
		st.Continuable = c.projectDir != "" && c.projectID != ""
		st.WorktreeReleased = c.worktreeReleased
		return
	}
	// Integrate: the session's branch exists and has commits the base
	// branch does not. A session that never ran in a worktree has no
	// branch, and one whose work was already merged has none ahead.
	mergeable := st.Worktree != "" && c.branchAhead(ctx, base)
	// Work the agent WROTE is integrable before anything has committed it. Nothing commits
	// what an agent writes (the default final action is none), so a session's branch sits
	// exactly where it branched and a rule that asks only for commits ahead left the button
	// disabled for every session that had done its job. Integrating commits the work first
	// (see handleMergeSession); this is what lets the user reach that action.
	if st.Worktree != "" && st.Changes > 0 {
		mergeable = true
	}
	// Expose mergeable through the renamed status fields so the front end still has a
	// single word to draw the menu item with. Merged sessions do not reach here.
	st.Mergeable = mergeable
}

// ownWorktreeName is the name of the session's own worktree, or "" when it runs in the project's
// checkout or in a folder git does not list as a worktree of the project.
func (c *conversation) ownWorktreeName(ctx context.Context) string {
	if c.projectDir == "" || gitx.SamePath(c.workspace, c.projectDir) {
		return ""
	}
	if _, ok, err := gitx.LiveWorktreeAt(ctx, c.projectDir, c.workspace); err == nil && ok {
		return filepath.Base(c.workspace)
	}
	// A plain project folder: the session's own folder holds a worktree of each repository.
	if len(nestedSessionRepos(ctx, c.projectDir, c.workspace)) > 0 {
		return filepath.Base(c.workspace)
	}
	return ""
}

// branchAhead reports whether the session's branch exists and has commits base does not.
func (c *conversation) branchAhead(ctx context.Context, base string) bool {
	branch := sessionBranch(c.id)
	if c.projectDir != "" && !projectIsRepo(ctx, c.projectDir) {
		// A plain project folder: ahead in any of its repositories, against the branch each has out.
		return len(nestedWork(ctx, c.projectDir, c.workspace, branch)) > 0
	}
	if !gitx.BranchExists(ctx, c.workspace, branch) {
		return false
	}
	ahead, _, err := gitx.CommitsBetween(ctx, c.workspace, base, branch)
	return err == nil && len(ahead) > 0
}

// scopeProceduresTo points a session's procedure library at its project, when the service
// behind it can carry a scope.
//
// It is an OPTIONAL interface and a type assertion rather than a method on Service, the same
// pattern SetLibrary, SetUsage and the approver already follow here: the many small services
// the tests build never run a turn and have no library to scope, and forcing every one of them
// to grow a no-op method would be noise in exchange for a guarantee they do not need. A
// service that cannot be scoped keeps the shared shelf, which is the behaviour that existed
// before this feature and is never wrong — only less specific.
//
// The directory passed is the PROJECT's checkout, never a session's worktree: a worktree is
// removed when its session ends, and a procedure written into one would go with it.
func scopeProceduresTo(svc Service, projectDir string) {
	if scoper, ok := svc.(interface{ SetProjectScope(string) }); ok {
		scoper.SetProjectScope(projectDir)
	}
}

// applyRuntimeTo tells a session which project it works in and where, when the service can
// take it. workspace is the directory the session runs in (its worktree of the project).
func applyRuntimeTo(svc Service, p *Project, workspace string) {
	// The project itself, and its other repositories, so the agent knows what it works on, where
	// that is, and that each repository is committed on its own.
	if setter, ok := svc.(interface{ SetTestsFloor(int) }); ok && p != nil {
		setter.SetTestsFloor(p.TestsFloor)
	}
	if setter, ok := svc.(interface{ SetMemoryProject(string, []string) }); ok && p != nil {
		setter.SetMemoryProject(memoryProjectName(p), projectRepoNames(p))
	}
	if setter, ok := svc.(interface{ SetProjectNote(string) }); ok {
		home, _ := os.UserHomeDir()
		ctx := context.Background()
		setter.SetProjectNote(projectScopeNote(p, workspace) + sessionBranchNote(ctx, workspace, projectBase(ctx, p)) +
			projectReposNote(p) + nestedReposNote(ctx, workspace) + dependenciesNote(p) +
			projectInstructionsNote(workspace, home))
	}
}

// setProjectID records which project this conversation belongs to, the project's
// own checkout, and the workspace the session actually runs in. The last two
// differ for a session with its own worktree, and both are needed: the workspace
// is where the agent writes, and the project directory is what its branch gets
// compared against.
func (c *conversation) setProjectID(pid, workspace, projectDir string) {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	c.projectID = pid
	c.workspace = workspace
	c.projectDir = projectDir
}

// setMerged marks the session as integrated and records the commit that did it.
// A blank SHA is treated as "not merged", which is the safe default for records
// that predate the field.
func (c *conversation) setMerged(sha string) {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	if sha == "" {
		return
	}
	c.merged = true
	c.mergedSha = sha
}

// isMerged reads the merged mark under its lock: the pull request watch and the end of a run read
// it from their own goroutines while setMerged may be writing it.
func (c *conversation) isMerged() bool {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c.merged
}

// setTitle sets the human-readable label for this conversation. Called after the first turn
// completes to derive an auto-title, and by the rename endpoint when the user edits one.
func (c *conversation) setTitle(t string) {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	c.title = t
}

// titleNow is the session's title alone: status also reads its checkout, which starts git.
func (c *conversation) titleNow() string {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c.title
}

// runInFlight reports whether a run is in flight, without reading the session's checkout.
func (c *conversation) runInFlight() bool {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c.runningNow()
}

// runningNow is runInFlight with stateMu held: a person's terminal holds the run slot as well, and
// it is not a run.
func (c *conversation) runningNow() bool { return c.running && c.terminal == nil }

// conversationKeyType is the context key the resolved conversation travels under. It is an
// unexported type so that nothing outside this package can collide with it.
type conversationKeyType struct{}

var conversationKey conversationKeyType

// convOf returns the conversation a request is about.
//
// It PANICS rather than falling back, and that is deliberate: a handler reached without a
// conversation is a programming error, and a fallback would answer about the DEFAULT conversation
// - which is the one failure this design exists to prevent. A loud panic in a test is worth more
// than a quiet answer about the wrong transcript.
//
// It can only be reached with a value because every scoped route goes through withConversation.
func convOf(r *http.Request) *conversation {
	c, ok := r.Context().Value(conversationKey).(*conversation)
	if !ok {
		panic("a gateway handler was reached without a conversation: it is not registered through withConversation")
	}
	return c
}

// conversationIfAny is convOf for a handler that is ALSO reachable without one.
//
// The skill endpoints are process-wide routes ("GET /v1/skills"), so most of their callers have
// no conversation in the context — but when one comes in under a session path it does, and that
// is the case that has to be answered from the session's own library rather than the shared one.
// A nil return is therefore a normal answer here, not a programming error, which is exactly what
// convOf's panic would turn it into.
func conversationIfAny(r *http.Request) *conversation {
	c, ok := r.Context().Value(conversationKey).(*conversation)
	if !ok {
		return nil
	}
	return c
}

// withConversation resolves the {id} in the path to a live conversation and puts it in the
// request context, so that no handler has to parse a path.
//
// A request for a conversation that does not exist is answered HERE and never reaches the
// handler: a check each handler made for itself is a check one of them would forget, and the one
// that forgot would answer about the wrong conversation.
func (s *Server) withConversation(h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		conv, ok := s.lookup(id)
		if !ok {
			writeError(w, http.StatusNotFound, fmt.Sprintf("there is no session %q", id))
			return
		}
		// Only a request that changes the session counts as using it (audit U8): opening it, or
		// polling it, reordered the sidebar under the user's finger.
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			conv.touch()
		}
		h(w, r.WithContext(context.WithValue(r.Context(), conversationKey, conv)))
	})
}

// lookup finds a live conversation by id.
//
// The registry lock is held for the lookup and released before any work happens, so a long run in
// one conversation never blocks a client asking for another one.
func (s *Server) lookup(id string) (*conversation, bool) {
	s.sessionsMu.Lock()
	defer s.sessionsMu.Unlock()
	c, ok := s.sessions[id]
	return c, ok
}

// snapshot copies the registry, so the list can be built without holding the lock every request
// needs in order to find its conversation.
func (s *Server) snapshot() []*conversation {
	s.sessionsMu.Lock()
	defer s.sessionsMu.Unlock()
	out := make([]*conversation, 0, len(s.sessions))
	for _, c := range s.sessions {
		out = append(out, c)
	}
	return out
}

// forget drops a conversation, and reports whether it was there.
func (s *Server) forget(id string) bool {
	s.sessionsMu.Lock()
	defer s.sessionsMu.Unlock()
	if _, ok := s.sessions[id]; !ok {
		return false
	}
	delete(s.sessions, id)
	return true
}

// sessionCount reports how many conversations the process is ACTUALLY holding in
// memory. It is what the ceiling message must report, not the configured ceiling:
// a gateway configured for 8 that restored 3 says "it holds 3", not "it holds 8".
func (s *Server) sessionCount() int {
	s.sessionsMu.Lock()
	defer s.sessionsMu.Unlock()
	return len(s.sessions)
}

// maxSessions is the ceiling in force, defaulted when none was configured.
func (s *Server) maxSessions() int {
	if s.opts.MaxSessions > 0 {
		return s.opts.MaxSessions
	}
	return defaultMaxSessions
}

// ErrCeilingReached is returned when the process is already holding as many conversations as it
// will. It is a SENTINEL rather than a message, because the status the caller answers with depends
// on which refusal this is: a gateway that cannot build conversations at all is a different thing
// from one that is full, and answering both with the same code would tell a client to give up when
// closing one session would have fixed it.
var ErrCeilingReached = errors.New("this gateway is at its ceiling of conversations")

// newSession mints one more conversation, or reports why it cannot.
//
// NewService is called while the registry lock is held. That is deliberate: the alternative is a
// capacity check that another request can invalidate between the check and the insert, and a
// factory that called back into the gateway would deadlock instead. Neither is worth the two
// lines it saves, so the contract is stated rather than worked around - NewService must not call
// back into the gateway.
func (s *Server) newSession(svc Service) (*conversation, error) {
	s.sessionsMu.Lock()
	defer s.sessionsMu.Unlock()
	held := len(s.sessions)
	if held >= s.maxSessions() {
		return nil, fmt.Errorf("%w: it holds %d, which is its ceiling, so close one first",
			ErrCeilingReached, held)
	}
	id, err := newSessionID()
	if err != nil {
		return nil, err
	}
	conv := newConversation(id, svc)
	s.bindContext(conv)
	s.sessions[id] = conv
	return conv, nil
}

// createSession mints a conversation through the configured factory.
func (s *Server) createSession() (*conversation, error) {
	if s.opts.NewService == nil {
		// Honest rather than clever: a gateway started without a way to build a conversation
		// serves one, and saying so beats minting a conversation whose service would be the
		// same one the first conversation already has - which would be two names for one
		// transcript.
		return nil, errors.New("this gateway serves one conversation: it was started without a way to build another")
	}
	svc, err := s.opts.NewService()
	if err != nil {
		return nil, fmt.Errorf("a conversation could not be started: %w", err)
	}
	s.startingLLM(svc)
	s.startingDiskAccess(svc)
	return s.newSession(svc)
}

// newSessionID returns an unguessable id for one conversation.
//
// Random rather than sequential, for the same reason the approval id is: a client that can guess
// another's id can address another's conversation. The token is what actually protects this
// gateway, so a guessable id would not be a hole - but the id is also how a client keeps itself
// from confusing two conversations, and a name that cannot collide by accident costs nothing.
func newSessionID() (string, error) {
	b := make([]byte, 12)
	if _, err := io.ReadFull(randReader, b); err != nil {
		return "", fmt.Errorf("could not form a session id: %w", err)
	}
	return "s" + hex.EncodeToString(b), nil
}

// handleCreateSession mints one more conversation and answers with it.
//
// 201 with the id, and the id is the only thing a client needs: every other endpoint is addressed
// by it, so a client that loses one opens another.
//
// The two refusals are told apart. A gateway that cannot build conversations at all is 501 - the
// capability is absent. A gateway that is full is 409 - the capability is there and the request is
// the one that cannot be served yet, and a client that reads 409 can close a session and retry
// where a 501 tells it to give up.
func (s *Server) handleCreateSession(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ProjectID string `json:"project_id"`
		// Git asks for a free-standing session's directory to be a git repository (true) or a
		// plain directory (false). Absent, the gateway's free_session_git setting decides.
		Git *bool `json:"git"`
		// Isolate gives a project session a worktree of its own instead of the project's folder,
		// for working in parallel on one repository.
		Isolate bool `json:"isolate"`
		// ParentID names the main session to open a thread of, in a worktree of its own. It is what
		// the agent of a project's main session asks for; absent, the session is a main one.
		ParentID string `json:"parent_id"`
	}
	// The body is optional: a client that sends no body gets a free-standing session.
	if r.ContentLength > 0 {
		if !s.decodeBody(w, r, &body) {
			return
		}
	}

	// When a project is named, the session runs in that project's workspace.
	// The project must exist: a session for a missing project would run in
	// the wrong directory, which is exactly what the project feature prevents.
	//
	// For a git project the session gets its OWN worktree rather than the
	// project's checkout: two sessions in one project would otherwise edit the
	// same files. The worktree is best-effort - see sessionWorktree - so a
	// project that is not a repository still gives a usable session.
	var project *Project
	if strings.TrimSpace(body.ProjectID) != "" {
		project = s.projectOf(body.ProjectID)
		if project == nil {
			writeError(w, http.StatusNotFound, ErrProjectNotFound.Error())
			return
		}
	}

	s.makeRoom()
	conv, err := s.createSession()
	if err != nil {
		refuseSession(w, err)
		return
	}
	isolate := s.joinThread(conv, body.ProjectID, body.ParentID, body.Isolate)
	s.placeAndSave(conv, body.ProjectID, project, body.Git, isolate)
	writeJSON(w, http.StatusCreated, conv.status())
}

// placeAndSave puts a new session where it runs - in the project when one was named, in a
// directory of its own otherwise - and only then saves it.
func (s *Server) placeAndSave(conv *conversation, projectID string, project *Project, git *bool, isolate bool) {
	if project != nil {
		s.placeInProject(conv, projectID, project, isolate)
	} else {
		s.placeFreeStanding(conv, s.wantsGit(git))
	}
	s.offerThreads(conv)
	s.saveSession(conv)
}

// placeInProject makes a new session run in the project's folder, the way Claude Code works in a
// project: one folder, whatever repositories it holds. Two sessions in a project share its files;
// a session that wants a branch of its own gets it when it proposes its work (see
// ensureProposalBranch).
//
// isolate is the opt-in for parallel work on one repository: the session then runs in a worktree of
// its own, made BEFORE the session is saved so a session that is registered is one that can actually
// run. A failure to branch falls back to the project's own directory.
func (s *Server) placeInProject(conv *conversation, projectID string, project *Project, isolate bool) {
	dir := project.Dir
	ctx := context.Background()
	conv.setBase(projectBase(ctx, project))
	if isolate {
		if wt, wtErr := s.sessionWorktree(ctx, project.Dir, conv.id, s.freshStart(ctx, project)); wtErr != nil {
			s.warn("the session will run in the project directory: its own worktree could not be created",
				"id", conv.id, "project", project.Dir, "error", wtErr.Error())
		} else {
			dir = wt
		}
		s.attachProjectRepos(ctx, project, dir, conv.id)
	}
	conv.setProjectID(projectID, dir, project.Dir)
	conv.svc.SetWorkspace(dir)
	scopeProceduresTo(conv.svc, project.Dir)
	applyRuntimeTo(conv.svc, project, dir)
}

// freeSessionDir is where a session that belongs to no project works: a directory of its own under
// the workspace root, named after the session.
//
// Free-standing sessions used to share the workspace root itself, so two of them working at once
// wrote into one directory - and the root is also where projects and worktrees live. A directory
// per session is the same isolation a project session gets from its worktree, without needing git.
func (s *Server) freeSessionDir(id string) string {
	root := strings.TrimSpace(s.opts.WorkspaceDir)
	if root == "" {
		return ""
	}
	return filepath.Join(root, "sessions", id)
}

// placeFreeStanding gives a new session that belongs to no project its own directory. Without a
// workspace root, or when the directory cannot be made, the session keeps the configured workspace,
// which is what it always had.
//
// withGit makes the directory a git repository too. A failed `git init` is reported and the session
// still runs in its plain directory: git was a convenience, not a condition.
func (s *Server) placeFreeStanding(conv *conversation, withGit bool) {
	dir := s.freeSessionDir(conv.id)
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		s.warn("the session will run in the shared workspace: its own directory could not be created",
			"id", conv.id, "dir", dir, "error", err.Error())
		return
	}
	if withGit {
		if err := gitx.Init(context.Background(), dir); err != nil {
			s.warn("the session's directory is not a git repository: git init failed",
				"id", conv.id, "dir", dir, "error", err.Error())
		}
	}
	conv.setProjectID("", dir, "")
	conv.svc.SetWorkspace(dir)
}

// releaseFreeSessionDir removes a deleted free-standing session's directory when nothing is left in
// it. A directory that still holds files is kept: they are the user's work, and nothing here can
// tell whether they are wanted.
func (s *Server) releaseFreeSessionDir(c *conversation) {
	c.stateMu.Lock()
	ws, projectDir := c.workspace, c.projectDir
	c.stateMu.Unlock()
	dir := s.freeSessionDir(c.id)
	if dir == "" || projectDir != "" || !gitx.SamePath(ws, dir) {
		return
	}
	removeIfUnused(dir)
}

// wantsGit is the request's answer when it gave one, and the gateway's setting otherwise.
func (s *Server) wantsGit(asked *bool) bool {
	if asked != nil {
		return *asked
	}
	return s.opts.FreeSessionGit
}

// removeIfUnused removes a free-standing session's directory when nothing of the user's is in it:
// an empty directory, or one holding only the repository free_session_git made and no commit was
// ever written to. Anything else is the user's work and stays.
func removeIfUnused(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	switch {
	case len(entries) == 0:
		_ = os.Remove(dir)
	case len(entries) == 1 && entries[0].Name() == ".git" && !gitx.HasCommits(context.Background(), dir):
		_ = os.RemoveAll(dir)
	default:
		// Anything else is the user's work, and it stays.
	}
}

// pruneFreeSessionDirs removes the directories under workspace/sessions that no session owns any
// more and that hold nothing of the user's (see removeIfUnused). They are left behind by a gateway
// stopped before a session's deletion finished, or by sessions deleted before directories were
// released at all. known is every session id the gateway still has a record of, loaded or not:
// a session past the restore ceiling is on disk, and its directory is still its own.
func (s *Server) pruneFreeSessionDirs(known map[string]bool) {
	root := s.freeSessionDir("")
	if root == "" {
		return
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() || known[e.Name()] {
			continue
		}
		removeIfUnused(filepath.Join(root, e.Name()))
	}
}

// handleListSessions answers what this gateway is holding.
//
// Sorted by id so that a client reading it twice sees the same order, and so does a test.
func (s *Server) handleListSessions(w http.ResponseWriter, r *http.Request) {
	all := s.snapshot()
	live := make([]*conversation, 0, len(all))
	for _, c := range all {
		if !c.dormant() {
			live = append(live, c)
		}
	}
	out := statusesOf(live)
	s.markUnserved(r.Context(), out)
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	// max_sessions is the ceiling, so a front end can say how close to it the gateway is before a
	// new session is refused with 409.
	writeJSON(w, http.StatusOK, map[string]any{"sessions": out, "max_sessions": s.maxSessions()})
}

// statusReaders is how many sessions are read at the same time: each one waits on git, and more
// than a few git at once only compete for the disk on a small machine.
const statusReaders = 8

// statusesOf reads the status of each session, in the order given. They are read side by side: a
// status is several git commands, and one after another the list took seconds with a few dozen
// sessions.
func statusesOf(all []*conversation) []SessionStatus {
	out := make([]SessionStatus, len(all))
	var wg sync.WaitGroup
	slots := make(chan struct{}, statusReaders)
	for i, c := range all {
		wg.Add(1)
		slots <- struct{}{}
		go func() {
			defer wg.Done()
			out[i] = c.status()
			<-slots
		}()
	}
	wg.Wait()
	return out
}

// dormant reports whether this is the default session, or one a terminal opened for its folder
// (see unlisted), with nothing in it: no turn, no checkpoint, no run and no name of its own.
//
// The default session always exists in memory, because the terminal that started the gateway
// and the scheduler talk to it. But a conversation the user never opened is not one they have,
// and listing it is what made a fresh gateway - or one whose sessions were all deleted - show a
// "New session" nobody created. So it is left out of the list until something is said in it,
// and a front end with an empty list waits for the user to create a session.
func (c *conversation) dormant() bool {
	if c.svc == nil || c.id != DefaultSession && !c.isUnlisted() {
		return false
	}
	c.stateMu.Lock()
	idle := !c.running && (c.title == "" || c.title == placeholderTitle)
	c.stateMu.Unlock()
	if !idle {
		return false
	}
	c.cpMu.Lock()
	marks := len(c.checkpoints)
	c.cpMu.Unlock()
	return marks == 0 && len(c.svc.Transcript()) == 0
}

// handleRenameSession changes the human-readable title of a conversation.
//
// 200 with the updated status rather than 204: a client that renamed a session draws the new
// title from the response, and a second round-trip to fetch it would be a race with any other
// client editing the same session.
func (s *Server) handleRenameSession(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Title string `json:"title"`
	}
	if !s.decodeBody(w, r, &body) {
		return
	}
	title := strings.TrimSpace(body.Title)
	if title == "" {
		writeError(w, http.StatusBadRequest, "the title cannot be empty")
		return
	}
	c := convOf(r)
	c.setTitle(title)
	s.saveSession(c)
	writeJSON(w, http.StatusOK, c.status())
}

// autoTitleTimeout bounds the model call that names a conversation. The services bound their own
// call more tightly; this is the gateway's guarantee that a title request never outlives it by much,
// whatever the service does.
const autoTitleTimeout = 30 * time.Second

// autoTitle names the conversation in the background, after a turn that answered.
//
// It is NOT part of the run, and that is the point. It used to be: the model call ran after the run
// had told its clients `done` but while it still held the run slot, so the first message a person
// sent after the first answer of every new session was refused with 409 for as long as the title
// took. It now runs on its own, after the slot is free, bounded by autoTitleTimeout and by the
// gateway's lifetime, so a shutdown stops it instead of waiting on a model.
//
// One title request at a time per conversation: a second turn that ends while the first title is
// still being asked for has nothing to add, and two answers racing to name one session would leave
// whichever landed last.
//
// A conversation being deleted is not titled, and a title asked for before a deletion or a reset
// is not written after it: the epoch it was asked in is carried to the write.
func (s *Server) autoTitle(c *conversation) {
	c.stateMu.Lock()
	if c.titling || c.closing {
		c.stateMu.Unlock()
		return
	}
	c.titling = true
	epoch := c.epoch
	c.stateMu.Unlock()

	go func() {
		defer func() {
			c.stateMu.Lock()
			c.titling = false
			c.stateMu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(s.baseCtx, autoTitleTimeout)
		defer cancel()
		s.maybeAutoTitle(ctx, c, epoch)
	}()
}

// maybeAutoTitle sets a title generated by the LLM when the conversation still
// has an unchosen placeholder title. It is called after a turn
// completes, so a session that was just created gets a human-readable label
// without the user naming it themselves.
//
// The model takes its time, and the conversation does not wait for it: by the time the title
// arrives the person may have renamed the session (their title wins), or deleted the default one,
// which empties it (a title for a conversation that is gone is not set). A gateway that is closing
// writes nothing either.
func (s *Server) maybeAutoTitle(ctx context.Context, c *conversation, epoch uint64) {
	// Only replace a placeholder title, never a user-set or already-generated one.
	if !c.hasPlaceholderTitle() {
		return
	}
	first := firstUserMessage(c.svc.Transcript())
	if first == "" {
		return
	}
	title := c.svc.GenerateTitle(ctx, first)
	if title == "" || s.baseCtx.Err() != nil || firstUserMessage(c.svc.Transcript()) != first {
		return
	}
	if c.setTitleIfPlaceholder(title, epoch) {
		s.saveSession(c)
	}
}

// firstUserMessage is what the person said first in a conversation, or "" when they have said
// nothing yet. It is what a title is generated from.
func firstUserMessage(turns []agent.DialogueTurn) string {
	for _, t := range turns {
		if t.User != "" {
			return t.User
		}
	}
	return ""
}

// hasPlaceholderTitle reports whether the conversation still has the title nobody chose.
func (c *conversation) hasPlaceholderTitle() bool {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return isPlaceholderTitle(c.title)
}

// setTitleIfPlaceholder sets a generated title, unless somebody named the conversation while it
// was being generated, or it was deleted or reset since the title was asked for (in epoch). The
// check and the write are one step under the lock, so a rename that lands between them cannot be
// overwritten.
func (c *conversation) setTitleIfPlaceholder(t string, epoch uint64) bool {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	if !isPlaceholderTitle(c.title) || c.closing || c.epoch != epoch {
		return false
	}
	c.title = t
	return true
}

// memoryProjectName is how the memory names a project: its title, its folder when it has none.
func memoryProjectName(p *Project) string {
	if name := strings.TrimSpace(p.Title); name != "" || p.Dir == "" {
		return name
	}
	return filepath.Base(p.Dir)
}

// projectRepoNames are the repositories a project works on, as the memory names them: owner/name
// from the address a repository was cloned from, its folder's name otherwise.
func projectRepoNames(p *Project) []string {
	var out []string
	add := func(url, name string) {
		if n := repoName(url); n != "" {
			name = n
		}
		if name != "" && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	add(p.GitURL, "")
	for _, r := range p.Repos {
		add(r.GitURL, r.Name)
	}
	return out
}

// repoName is "owner/name" of a git address (https://github.com/owner/name.git, git@host:owner/name).
func repoName(url string) string {
	url = strings.TrimSuffix(strings.TrimRight(strings.TrimSpace(url), "/"), ".git")
	url = strings.ReplaceAll(url, ":", "/")
	parts := strings.Split(url, "/")
	if len(parts) < 2 || parts[len(parts)-1] == "" || parts[len(parts)-2] == "" {
		return ""
	}
	return parts[len(parts)-2] + "/" + parts[len(parts)-1]
}
