package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
)

// ArtifactInfo is one file the agent saved for the person, as the interface lists it.
type ArtifactInfo struct {
	Name string
	Type string
	Size int64
}

// ArtifactBrowser is a Runner that can list the files the agent saved in the current
// conversation and read one. It is OPTIONAL for the same reason SessionSwitcher is: only a runner
// backed by a gateway keeps artifacts, and the others must not grow methods with nothing to say.
type ArtifactBrowser interface {
	ListArtifacts(ctx context.Context) ([]ArtifactInfo, error)
	ReadArtifact(ctx context.Context, name string) ([]byte, error)
}

// SessionInfo is one conversation, as an interface needs to draw it.
type SessionInfo struct {
	ID string
	// Title is the name of the conversation, empty while nothing has named it.
	Title string
	// Folder is where it works, empty when that is a folder the gateway made for it.
	Folder string
	// Running is true while a turn is in flight in that conversation. It matters to the user:
	// attaching to a conversation mid-run means a stream of work rather than a quiet prompt.
	Running bool
	// Current marks the one this interface is on, so the list can point at it.
	Current bool
	// AllowAll is true while every command of that conversation runs without asking.
	AllowAll bool
	// Branch is the git branch the session's workspace is on, or empty when
	// the workspace is not a git repository. It is drawn beside the session's
	// id so a user can tell two sessions in one project apart by where each
	// one is working.
	Branch string
	// PR is the state of the session's pull request while the gateway follows its CI
	// ("following", "fixing", "reviewing", "resolving", "passed", "gave_up", "no_ci", "base_red", "merged"),
	// and PRNumber its
	// number. Empty when there is no pull request being followed.
	PR         string
	PRNumber   int
	PRAttempts int
	PRMax      int
	// LastUsed is when the conversation was last touched, and it is what the list is ORDERED by:
	// someone opening it is asking "where was I?", and the answer is the most recent one.
	//
	// Zero means the gateway has no record of it being used, which the list reports as no age
	// rather than as an age computed from a zero time.
	LastUsed time.Time
	// Model is what the session's next turn runs with. Each session keeps its own.
	Model string
}

// SessionCeiling is a runner that knows how many sessions its gateway can hold, so /sessions can
// say how close to the limit it is before /new is refused.
type SessionCeiling interface {
	MaxSessions() int
}

// Turn is one turn of a conversation, as the interface draws it.
//
// It is the interface's own shape rather than the agent's DialogueTurn, because a front end must
// not depend on the wire type - the gateway declares its interfaces structurally precisely so the
// two packages never import each other, and this is the same rule seen from the other side.
type Turn struct {
	User  string
	Agent string
}

// SessionSwitcher is a Runner that can list conversations, move between them, and READ the one it
// moves to.
//
// It is OPTIONAL, and resolved with a type assertion, which is the pattern this package already
// uses for askSource and taskObserver. The reason is the same one: a front end that has no
// conversations to offer - the many small runners the tests build, an implementation backed by a
// single local session - must not be forced to grow methods that would have nothing to say.
//
// Reading is part of the same capability and not a separate one: switching to a conversation and
// showing nothing is not a half-feature, it is a broken feature. "Attach" means the user is back in
// that conversation, and a conversation the user cannot see is one they cannot be in.
//
// The gateway client implements it, so the text interface can be a remote of N conversations.
type SessionSwitcher interface {
	// ListSessions returns every conversation the gateway holds.
	ListSessions(ctx context.Context) ([]SessionInfo, error)
	// SwitchSession changes which conversation this front end speaks for.
	//
	// It is a MOVE and not a copy: a front end is on one conversation at a time, because that is
	// what the user is looking at. Two conversations side by side is a different interface.
	SwitchSession(ctx context.Context, id string) error
	// CurrentSession is the conversation this front end is on.
	CurrentSession() string
	// Conversation returns the turns of the current conversation, oldest first.
	Conversation(ctx context.Context) ([]Turn, error)
}

// RunController is a Runner that can ask the GATEWAY about the run in flight, follow it, and stop
// it.
//
// It is a separate OPTIONAL capability from SessionSwitcher, resolved with the same type assertion
// this package already uses for askSource and taskObserver. The reason is concrete: the interface
// drives a run through local state - t.cancelRun and t.runningCtx - and that state only exists for
// a run this interface STARTED. A run that outlived its client belongs to the gateway, so following
// it and stopping it are questions for the gateway, and a runner that is not backed by one has
// nothing to answer with.
type RunController interface {
	// LiveRun reports the run in flight in the current session, if there is one.
	//
	// Running is false with no error when the conversation is simply idle: that is an answer, and
	// the common one.
	LiveRun(ctx context.Context) (LiveRun, bool, error)
	// FollowRun attaches to that run and reports its progress through the callback until it ends.
	//
	// It returns an error when the run could not be followed: a session whose run ended between the
	// question and the attach, or a connection that could not hold. The caller reports it rather
	// than showing a turn that is not there.
	//
	// A cancelled context stops the follow AND asks the gateway to stop the run - cancelling only
	// locally would leave the gateway working while the interface stopped showing it.
	FollowRun(ctx context.Context, progress func(string, ...any)) (string, error)
	// CancelRun asks the gateway to stop the run in the current session, and reports whether there
	// was one to stop.
	CancelRun(ctx context.Context) (bool, error)
}

// SessionCreator is a Runner that can open a conversation of its own in the gateway.
//
// It is what makes /new a NEW session behind a gateway. Without it /new could only reset the
// conversation it was on - the same session id, its history wiped - which is not a second instance
// at all, and which a run in flight in that session made impossible. Optional, like the rest.
type SessionCreator interface {
	NewSession(ctx context.Context) (string, error)
}

// LiveRun describes a run in flight, as the interface draws it.
type LiveRun struct {
	RunID string
	// LastSeq is the newest event the gateway holds. It is what a client resumes from, and the
	// interface does not have to interpret it - it only has to be able to pass it back.
	LastSeq uint64
	// Task is what the run was asked, empty when the gateway does not say.
	Task string
}

// AttachTo moves the interface to another conversation and draws it, when its runner can.
//
// It is the EXPORTED entry point, and its only job is to be reachable from the package that wires
// the layers together: internal/app builds the interface and enters the session named by -session,
// while the command /attach enters one typed by the user. Both must go through THE SAME code - two
// implementations would be two places for "what entering a session means" to drift, and the flag is
// the one nobody would think to check.
//
// It is called before Run, and the turn it follows may be waiting for a yes: without the approver in
// place that question would be refused on arrival, with nobody having seen it.
func (t *TUI) AttachTo(ctx context.Context, id string) error {
	t.installApprover()
	return t.attachTo(ctx, id)
}

// attachTo moves the interface to another conversation, when its runner can, and DRAWS it.
//
// The order matters and is the whole point: the switch happens first, then the conversation is read
// from the gateway through the NEW session, then the view is replaced. Reading first would read the
// conversation being left behind; replacing the view without reading is the empty screen that made
// a bare switch useless.
//
// A turn in flight is followed rather than ignored, which is the case this design CREATED instead
// of an edge case - see followLiveRun.
func (t *TUI) attachTo(ctx context.Context, id string) error {
	sw, ok := t.Runner.(SessionSwitcher)
	if !ok {
		return errors.New(t.tr("this interface is not attached to a gateway that holds several sessions"))
	}
	left := sw.CurrentSession()
	if err := sw.SwitchSession(ctx, id); err != nil {
		return err
	}
	// The session left behind is where /back returns to. Entering the same session again is not a
	// move, and must not make /back point at the session the user is already in.
	if left != "" && left != id {
		t.prevSession = left
		t.forgetApprovals()
	}
	// The run this interface was showing belongs to the session being left. It keeps going in the
	// gateway; what ends here is this view of it, BEFORE the view is replaced, so none of its lines
	// or its answer can land in the conversation entered next.
	t.detachRun()

	turns, err := sw.Conversation(ctx)
	if err != nil {
		return fmt.Errorf(t.tr("attached to session %s, but its conversation could not be read: %w"), id, err)
	}

	// The view is REPLACED rather than appended: the lines on screen belong to the conversation
	// that was left, and keeping them next to the new conversation's status bar is a view that
	// lies about which conversation it is showing.
	t.resetView()
	t.draw.Lock()
	t.sent = history{}
	for _, turn := range turns {
		if turn.User != "" {
			if t.shownTurn(turn.User) == turn.User {
				t.sent.add(turn.User) // written by the person, not built from their answers
			}
			t.messages = append(t.messages, Message{Author: AuthorUser, Text: t.shownTurn(turn.User)})
		}
		if turn.Agent != "" {
			t.messages = append(t.messages, Message{Author: AuthorAgent, Text: turn.Agent})
		}
	}
	t.draw.Unlock()

	live, running := t.runInFlight(ctx)
	if len(turns) == 0 && running {
		t.addMessage(AuthorSystem, t.trf("attached to session %s.", id))
	} else if len(turns) == 0 {
		// An empty screen is ambiguous - a conversation with no turns and a view that never
		// loaded look identical - and one line removes the ambiguity.
		t.addMessage(AuthorSystem, t.trf("attached to session %s, which has no turns yet.", id))
	} else {
		t.addMessage(AuthorSystem, t.trf("attached to session %s.", id)+" "+t.turnCount(len(turns)))
	}

	if running {
		t.showAsked(live.Task, turns)
		t.watchRuns(ctx, t.Runner.(RunController), live, false)
	}
	t.refreshWorking(ctx, sw)
	t.drawFrame()
	return nil
}

// back returns to the session that was left last, which is the one a run is usually still working
// in: /new to ask something on the side, then /back to the work.
func (t *TUI) back(ctx context.Context) {
	if t.prevSession == "" {
		t.addMessage(AuthorSystem, t.tr("there is no session to go back to: /sessions lists them."))
		return
	}
	if err := t.attachTo(ctx, t.prevSession); err != nil {
		t.addMessage(AuthorSystem, err.Error())
	}
}

// refreshWorking asks the gateway which sessions are working and keeps the count of the OTHER ones
// for the status line. It is asked here and by the poll in watchPRs, never by the repaint: drawing
// a frame must not wait on the network.
func (t *TUI) refreshWorking(ctx context.Context, sw SessionSwitcher) {
	if all, err := sw.ListSessions(ctx); err == nil {
		t.noteWorking(all)
	}
}

// noteWorking keeps how many sessions other than this one have a run in flight, and whether this one
// runs every command without asking, and repaints when either changed. Called from the poll beside
// the input loop too, so the field is under the painter's lock.
func (t *TUI) noteWorking(all []SessionInfo) {
	n, allowAll := 0, false
	for _, s := range all {
		if s.Running && !s.Current {
			n++
		}
		allowAll = allowAll || s.Current && s.AllowAll
	}
	t.draw.Lock()
	changed := t.othersWorking != n
	t.othersWorking = n
	t.draw.Unlock()
	changed = t.allowAll.Swap(allowAll) != allowAll || changed
	if changed {
		t.drawFrame()
	}
}

// workingLabel is the status line's note that other sessions are working, "" when none are. The
// caller holds the painter's lock.
func (t *TUI) workingLabel() string {
	switch n := t.othersWorking; {
	case n == 1:
		return t.tr("1 other session working")
	case n > 1:
		return t.trf("%d other sessions working", n)
	default:
		return ""
	}
}

// runInFlight asks the gateway whether a turn is in flight in the session just entered.
//
// It REPORTS and does not fail: the conversation was read and the user is IN the session, so
// aborting the whole attach over the remaining question would send them back to the session they
// just left.
//
// The QUESTION is asked synchronously and the follow (watchRuns) is not, because a run CANNOT BLOCK
// THE KEY LOOP. This is reached from inside the key loop (someone typed /attach) and from before the
// interface is even running (-session at startup), and a run takes as long as it takes: blocking
// here would freeze the interface for the entire turn, with no keys read and no way out but killing
// the process. One round trip to a local gateway is bounded and quick, and it is what makes the
// behaviour observable: attachTo returns only once it is known whether a run is in flight, so a
// caller can rely on "the interface is now following that turn" the moment the call returns.
func (t *TUI) runInFlight(ctx context.Context) (LiveRun, bool) {
	rc, ok := t.Runner.(RunController)
	if !ok {
		// Not a runner backed by a gateway. It has nothing to say about a run, and saying nothing
		// is right: there is no run here that this interface did not start.
		return LiveRun{}, false
	}
	live, running, err := rc.LiveRun(ctx)
	if err != nil {
		// A gateway that cannot answer is worth saying out loud, and it is not a reason to undo the
		// attach: the user is in the conversation and can read it.
		t.addMessage(AuthorSystem, t.trf("the gateway could not be asked whether a turn is in flight: %s", err.Error()))
		return LiveRun{}, false
	}
	return live, running
}

// showAsked shows what the turn in flight was asked. The conversation holds a turn once it ends, so
// without this somebody who comes back to a working session sees the answer being written and not
// their own message.
func (t *TUI) showAsked(task string, turns []Turn) {
	if task == "" || len(turns) > 0 && turns[len(turns)-1].User == task && turns[len(turns)-1].Agent == "" {
		return
	}
	shown := t.shownTurn(task)
	if shown == task {
		t.sent.add(task)
	}
	t.addMessage(AuthorUser, shown)
}

// followLiveRun follows a run that this interface did NOT start, until it ends or the user stops it.
//
// It runs on ITS OWN goroutine - see runInFlight - and that is what keeps the keys alive while
// the turn runs. It is otherwise modelled on runTask, the path that already drives a turn this
// interface started: the same beginTurn/awaitRun/endTurn shape, the same pending block that the
// progress lines overwrite and the outcome settles, and the SAME cancelRun field that Escape reads.
// Sharing that field is what makes one key mean the same thing whether the run was started here or
// elsewhere.
//
// What it changes in the view it hands to the input loop, which owns it: painted from here, a line of
// the run was drawn while the loop was typing into the draft. ctx ends when the runs are left (see
// leaveRuns), and from then on nothing of this one may land in what the view shows next.
func (t *TUI) followLiveRun(ctx context.Context, rc RunController, live LiveRun) {
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	show := func(change func()) {
		t.post(func() {
			if ctx.Err() == nil {
				change()
			}
		})
	}

	// Installed where Escape and Ctrl+C look for it, so the key does what it says in both cases.
	// Without this, Escape during a followed run falls through to scrollToBottom and the turn keeps
	// going while the user believes they stopped it.
	//
	// Cancelling does TWO things, and the distinction is the whole meaning of the key: it ends the
	// local follow, and it ASKS THE GATEWAY to stop the run. Stopping only locally would leave the
	// gateway working while the interface stopped showing it - the worst of both, and the user would
	// believe a turn they can no longer see is over.
	//
	// The request is detached from the cancelled context, because a request made with a context
	// that is already done would never leave the client.
	t.setCancel(t.stopAndCancel(rc, cancel), runCtx)
	t.setFollowing(true)
	defer t.setFollowing(false)

	progress := make(chan string, 16)
	done := make(chan runOutcome, 1)
	go func() {
		res, err := rc.FollowRun(runCtx, progressSender(runCtx, progress))
		done <- runOutcome{result: res, err: err}
	}()

	// The block that fills as the run reports, exactly like a local turn: the turn is marked in
	// flight and its log keeps each step the run says it took. The user arrived in the middle of
	// this run, and the steps already taken are what they came back to read.
	show(func() {
		t.beginTurn()
		t.openWork()
		t.advance()
	})
	line := func(p string) { show(func() { t.addProgress(p) }) }

	// This is awaitRun for a run beside the input loop: the loop keeps the keys and the view, so a
	// question is opened there and answered by its next line. Read from this goroutine as well, a key
	// went to whichever of the two was faster. The follow ends when runCtx does, so done always comes.
	var outcome runOutcome
	for ended := false; !ended; {
		select {
		case p := <-progress:
			line(p)
		case c := <-t.approvalChannel():
			show(func() { t.openConfirm(c) })
		case outcome = <-done:
			ended = true
		}
	}

	// Whatever the run queued before it ended is still worth showing - the outcome can arrive while
	// lines are in flight, and a select that saw the run finish first would leave them unread. It is
	// the same drain runTask does, for the same reason.
	drainProgress(progress, line)

	// The run is followed until its end is on the screen, or the next line typed would start a turn
	// over it.
	shown := make(chan struct{})
	show(func() {
		defer close(shown)
		t.endFollowed(outcome)
	})
	select {
	case <-shown:
	case <-ctx.Done():
	}
}

// endFollowed settles a followed run that ended. A question still open is its own, for no turn runs
// beside it, and is closed: nobody waits for the answer any more.
func (t *TUI) endFollowed(outcome runOutcome) {
	t.refuseOpen()
	t.clearCancel()
	var text string
	switch {
	case errors.Is(outcome.err, context.Canceled):
		text = t.tr("cancelled.")
	case outcome.err != nil:
		text = t.trf("the turn could not be followed: %v", outcome.err)
	case outcome.result != "":
		text = outcome.result
	default:
		text = t.tr("the turn finished.")
	}
	t.draw.Lock()
	i := slices.IndexFunc(t.messages, isPending)
	t.draw.Unlock()
	if i < 0 {
		t.addMessage(AuthorAgent, text)
	} else {
		t.settleWork(i, text)
	}
	t.closeTurn(outcome.err)
	t.endTurn()
}

// follow is the goroutine that follows the runs of a session (watchRuns): how to end it, and when it
// has ended.
type follow struct {
	leave context.CancelFunc
	done  chan struct{}
}

// detachWait bounds how long leaving a session waits for a followed run's goroutine to let go of
// the view. The follow is a read that the cancellation ends at once; the bound is for a gateway that
// does not answer, so the user is never stuck in the session they are trying to leave.
var detachWait = 5 * time.Second

// detachRun lets go of the run this interface is showing, because the user is moving to another
// session. It does NOT stop the run: behind a gateway a run belongs to its session and keeps going
// while nobody watches (Escape is the key that stops one). What ends is this view of it - the turn
// the input loop was applying, or the run followed on its own goroutine - so the next conversation
// starts idle, can take a message at once, and receives nothing from the one that was left.
//
// A message queued for the run that was left goes back into the input instead of being sent to the
// new conversation, which is not where it was written.
func (t *TUI) detachRun() {
	if tr := t.current; tr != nil {
		tr.leave()
		if tr.tick != nil {
			tr.tick.Stop()
		}
		t.current = nil
		// The question belongs to the run that was left. It stays pending in the gateway, and
		// coming back to that session asks it again; answering no here would refuse it for them.
		t.confirm = nil
	}
	if t.queued != "" {
		t.giveBack(t.queued)
		t.queued = ""
	}
	if t.followingRun() {
		t.confirm = nil // as above: the question is the run's
	}
	t.leaveRuns()
	t.clearCancel()
	t.draw.Lock()
	t.busy = false
	t.draw.Unlock()
}

// gatewaySessions says whether this interface works on a gateway's sessions, where a run belongs to
// its session and outlives the view of it. Only then can the user leave a session that is working.
func (t *TUI) gatewaySessions() bool {
	_, ok := t.Runner.(SessionSwitcher)
	return ok
}

// newSession opens a conversation of its own in the gateway and enters it. A run in flight in the
// session being left keeps going there.
func (t *TUI) newSession(ctx context.Context, creator SessionCreator) {
	id, err := creator.NewSession(ctx)
	if err != nil {
		t.addMessage(AuthorSystem, t.trf("a new conversation could not be opened: %s", err.Error()))
		return
	}
	if err := t.attachTo(ctx, id); err != nil {
		t.addMessage(AuthorSystem, err.Error())
		return
	}
	t.Notice = t.tr("Started a new conversation: the next message begins fresh.")
	t.drawFrame()
}

// stopAndCancel returns a cancel that ends the local follow AND asks the gateway to stop the run.
//
// The request is made on its own goroutine with a context detached from the one being cancelled: a
// request built on a done context never leaves the client, and the gateway would keep working while
// the interface stopped showing it. The local cancel happens FIRST so the key feels immediate -
// the round trip is what the user should not have to wait for.
func (t *TUI) stopAndCancel(rc RunController, cancel context.CancelFunc) context.CancelFunc {
	return func() {
		cancel()
		go func() {
			_, _ = rc.CancelRun(context.WithoutCancel(context.Background()))
		}()
	}
}

// addProgress files one line the followed run emitted: the answer it is writing goes into its open
// block, and everything else into the turn's log. A run followed from here may be driven from
// somewhere else, so a line this interface has no place for is kept as it came.
func (t *TUI) addProgress(text string) {
	if t.takeAgents(text) {
		t.advance()
		return
	}
	t.noteActivity(text)
	if answer, ok := answerSnapshot(text); ok {
		t.showAnswer(answer)
	} else if !aboutWork(text) {
		t.noteWork(text)
	}
	t.advance()
}

// noteWork files in the running turn's log a line that says something no other part shows: what
// another client wrote to the run, a limit it met.
func (t *TUI) noteWork(text string) {
	t.draw.Lock()
	defer t.draw.Unlock()
	if t.act.log != nil {
		t.act.log.note(text)
	}
}

func isPending(m Message) bool { return m.Pending }

// showAnswer shows the answer a followed run is writing in its open block. Each snapshot replaces
// the one before, and one that only says the answer starts again leaves the words until new ones
// come, as in a turn started here.
func (t *TUI) showAnswer(answer string) {
	t.draw.Lock()
	defer t.draw.Unlock()
	if i := slices.IndexFunc(t.messages, isPending); i >= 0 && answer != "" {
		t.messages[i].Text = answer
	}
}

// dropAnswer takes out the block of a run that is not followed any more.
func (t *TUI) dropAnswer() {
	t.draw.Lock()
	defer t.draw.Unlock()
	t.messages = slices.DeleteFunc(t.messages, isPending)
}

// turnCount describes how much was read back, so the user can tell a conversation with three turns
// from one with thirty before scrolling.
func (t *TUI) turnCount(n int) string {
	if n == 1 {
		return t.tr("1 turn in the conversation.")
	}
	return t.trf("%d turns in the conversation.", n)
}

// resetView clears what is on screen because the CONVERSATION changed underneath it.
//
// It is not ResetConversation: nothing is cleared on the gateway, the view is simply moved to a
// different conversation's content. The distinction matters - using the reset path would DELETE the
// conversation the user just navigated away from, which is the opposite of what they asked for.
//
// The filter goes with it. A search left running would hide the conversation just entered behind a
// query the user typed about the one they left - indistinguishable, on screen, from a conversation
// with nothing in it.
func (t *TUI) resetView() {
	t.draw.Lock()
	defer t.draw.Unlock()
	t.messages = nil
	t.scroll = 0
	t.query = ""
	t.searching = false
	// The frame is marked unpainted so the next paint is written whole. The painter compares
	// against lastFrame, so a cleared conversation with a stale frame would leave the previous
	// conversation's lines on the terminal.
	t.paintedScreen = false
	t.lastFrame = nil
}

// printSessions shows the conversations the gateway holds.
//
// Everything the interface knows comes from the gateway: it does not remember which conversations
// exist, because a list it kept would be a list that drifts from the one that is real.
//
// The text is built by sessionsText and printed here. Splitting it is not tidiness: it is what lets
// the layout be ASSERTED directly, where reading it back off a rendered frame would test the
// terminal driver instead of the list.
func (t *TUI) printSessions(ctx context.Context) {
	out, err := t.sessionsText(ctx)
	if err != nil {
		t.addMessage(AuthorSystem, err.Error())
		return
	}
	t.addPreformatted(AuthorSystem, out)
}

// sessionsText renders the conversations the gateway holds, most recently used first.
//
// The order is the user's question: someone opening this list is asking "where was I?", and the
// answer is the conversation they were last in. Most recently used first means the answer is the
// first line, and the one they are already in is marked so /attach cannot send them where they
// already are.
//
// Everything comes from the gateway, including the order - a list kept locally would drift from the
// one that is real.
func (t *TUI) sessionsText(ctx context.Context) (string, error) {
	all, current, err := t.sessionList(ctx)
	if err != nil {
		return "", err
	}

	var b strings.Builder
	b.WriteString(t.tr("sessions (most recent first):") + "\n")
	if c, ok := t.Runner.(SessionCeiling); ok && c.MaxSessions() > 0 {
		b.WriteString(t.trf("%d of %d sessions in use", len(all), c.MaxSessions()) + "\n")
	}
	now := time.Now()
	for _, s := range all {
		marker := "  "
		// The current one is marked by IDENTITY, so a runner that does not fill in Current still
		// renders a list the user can read.
		if s.ID == current {
			marker = "* "
		}
		name := s.ID
		if s.Title != "" {
			name += "  " + EscapeControls(s.Title)
		}
		fmt.Fprintf(&b, "%s%s%s\n", marker, name, t.sessionDetail(s, now))
	}
	b.WriteString("\n" + t.tr("/resume <id> to go back to one."))
	return b.String(), nil
}

// sessionList is the conversations the gateway holds in the order they are shown, and the one this
// interface is on.
//
// Sorted here rather than by the gateway: the ordering rule is a property of how THIS interface
// presents a list - most recent first, because that is the question the user is asking - and a
// gateway sorting for every front end's idea of a list is a gateway guessing.
func (t *TUI) sessionList(ctx context.Context) ([]SessionInfo, string, error) {
	sw, ok := t.Runner.(SessionSwitcher)
	if !ok {
		return nil, "", errors.New(t.tr("this interface is not attached to a gateway that holds several sessions"))
	}
	all, err := sw.ListSessions(ctx)
	if err != nil {
		return nil, "", fmt.Errorf(t.tr("the gateway could not be asked which sessions it holds: %w"), err)
	}
	all = withCurrentSession(all, sw.CurrentSession())
	if len(all) == 0 {
		return nil, "", errors.New(t.tr("the gateway reports no sessions, which should not be possible"))
	}
	sort.Slice(all, func(i, j int) bool {
		// A session with a live run goes first whatever its clock says: it is the one with
		// something happening in it.
		if all[i].Running != all[j].Running {
			return all[i].Running
		}
		return all[i].LastUsed.After(all[j].LastUsed)
	})
	return all, sw.CurrentSession(), nil
}

// attachCommand is /attach. Without an id it opens the list to choose from, or says how it is
// typed where there is no list to move through.
func (t *TUI) attachCommand(ctx context.Context, id string) {
	if id == "" && t.charMode {
		t.sessionsMenu(ctx)
		return
	}
	if id == "" {
		t.addMessage(AuthorSystem, t.tr("usage: /attach <session id> — /sessions lists them."))
		return
	}
	if err := t.attachTo(ctx, id); err != nil {
		// Reported in the chat rather than swallowed: silence here would leave the user
		// typing into a conversation they did not choose.
		t.addMessage(AuthorSystem, err.Error())
	}
}

// withCurrentSession adds the session this interface is in to the gateway's list when the list
// leaves it out. The gateway leaves an empty default session out of its list - nobody created it -
// but this interface may be in it, and the list must still say where the user is.
func withCurrentSession(all []SessionInfo, cur string) []SessionInfo {
	if cur != "" && !slices.ContainsFunc(all, func(s SessionInfo) bool { return s.ID == cur }) {
		all = append(all, SessionInfo{ID: cur, Current: true})
	}
	return all
}

// sessionDetail is what the list says after a session's id: whether it is running or when it was
// last used, then its model, branch and pull request, each only when it has one.
func (t *TUI) sessionDetail(s SessionInfo, now time.Time) string {
	var detail string
	switch {
	case s.Running:
		detail = "  " + t.tr("(a run is in flight)")
	case !s.LastUsed.IsZero():
		detail = "  " + t.trf("(last used %s)", t.humanSince(now.Sub(s.LastUsed)))
	default:
		// Never used and not running: there is nothing to say about when.
	}
	if s.Folder != "" {
		detail += "  " + s.Folder
	}
	if s.Model != "" {
		detail += "  " + s.Model
	}
	if s.Branch != "" {
		detail += "  [" + s.Branch + "]"
	}
	if s.PR != "" {
		detail += "  " + t.prState(s.PR, s.PRNumber)
	}
	return detail
}

// prState says in a few words what the gateway is doing about a session's pull request, the one
// thing in the list that changes while nobody is looking at it: the CI passing is the cue to merge.
func (t *TUI) prState(state string, number int) string {
	var word string
	switch state {
	case "following":
		word = t.tr("CI running")
	case "fixing":
		word = t.tr("CI failed, being fixed")
	case "passed":
		word = t.tr("CI passed, ready to merge")
	case "reviewing":
		word = t.tr("new review, being answered")
	case "resolving":
		word = t.tr("conflict, being resolved")
	case "gave_up":
		word = t.tr("CI failed, needs you")
	case "no_ci":
		word = t.tr("no CI")
	case "base_red":
		word = t.tr("CI also red on the base branch")
	case "merged":
		word = t.tr("merged")
	case "closed":
		word = t.tr("closed")
	default:
		return ""
	}
	if number > 0 {
		return fmt.Sprintf("[PR #%d: %s]", number, word)
	}
	return "[PR: " + word + "]"
}

// humanSince describes an age in the words a person uses for one.
//
// It is coarse on purpose: "2 hours ago" is what the user needs to pick a conversation, and a
// timestamp to the second is a number they have to subtract from the current time themselves.
func (t *TUI) humanSince(d time.Duration) string {
	switch {
	case d < time.Minute:
		return t.tr("just now")
	case d < time.Hour:
		return t.trf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return t.trf("%dh ago", int(d.Hours()))
	default:
		return t.trf("%dd ago", int(d.Hours()/24))
	}
}

// modelSwitchWarning is what a model switch deserves to be told in THIS session. The model is the
// session's own, so the switch is never refused; it is worth a word when the conversation already
// has turns (the new model takes over a transcript another one wrote) or a turn is running (it
// finishes with the old one).
func (t *TUI) modelSwitchWarning(previous, next string) string {
	if previous == next {
		return ""
	}
	var lines []string
	for _, m := range t.messages {
		if m.Author == AuthorUser {
			lines = append(lines, t.trf("⚠ this conversation was written with %s; %s takes it over from the next "+
				"turn and may answer differently. /new keeps each model in its own session.", previous, next))
			break
		}
	}
	if t.busy {
		lines = append(lines, t.tr("⚠ the turn in progress finishes with the previous model."))
	}
	return strings.Join(lines, "\n")
}
