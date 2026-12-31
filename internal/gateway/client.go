// The client half: a tui.Runner that reaches the agent through the gateway.
//
// It exists so the text interface can be a CLIENT of its own process's gateway instead of a
// second door into the agent. Two doors would be two places the conversation lives, and the phone
// and the terminal would then be talking to different agents.
//
// Two rules shape it, and both are tests in client_test.go:
//
//   - THE REPAINT PATH NEVER TOUCHES THE NETWORK. tui/render.go calls Config() and
//     ConversationSummary() on every frame - statusLines, stateGlyph, contextLabel - and a round
//     trip there is a stutter the user feels while typing. Both are cached.
//   - THE WIZARD IS A FRONT END CAPABILITY. It reads lines from the terminal it was launched
//     from (internal/onboard.Run takes its input as a reader), so it cannot travel over a socket.
//     Embedded, it is handed in; remote, it is refused with a reason.
package gateway

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/madkoding/motita/internal/agent"
	"github.com/madkoding/motita/internal/config"
	"github.com/madkoding/motita/internal/session"
	"github.com/madkoding/motita/internal/steer"
)

// Literals used more than once in this file.
const (
	errGatewayUnreachable = "the gateway could not be reached: "
	bearerPrefix          = "Bearer "
)

// Client speaks to a gateway.
type Client struct {
	baseURL string
	token   string

	// session is the conversation this client speaks for. Every scoped endpoint is addressed by
	// it, so the client never builds a path by hand and cannot address one conversation while
	// believing it is on another.
	//
	// It is set at construction and NOT changed from outside, which is the plan's rule for this
	// step: a client whose session moves under it is a client whose status bar can show one
	// conversation while its run lands in another. Moving between conversations is a capability
	// of its own and arrives later, with the interfaces that can use it.
	session string

	// http is the streaming client. Its Timeout is deliberately zero: a deadline on a response
	// is a deadline on the agent's work, and half of these responses are a run that streams until
	// it is done. Cancellation comes from the context, which is where a user's Ctrl+C arrives.
	http *http.Client

	mu     sync.Mutex
	cfg    config.Config
	hasCfg bool
	// cfgFailed says the cached configuration is the default served because the gateway could not
	// be read. It is kept like any other answer, so a gateway that is down is not asked again on
	// every frame, and dropped when a turn ends.
	cfgFailed bool
	// folder is the folder the conversation works in as the gateway said it with the cached
	// configuration, "" when it did not: an older one does not say it.
	folder string
	// maxSessions is the ceiling the last session list reported.
	maxSessions int
	snap        session.Snapshot
	// hasSnap says snap holds an answer, a zero one included: a conversation with no figures yet
	// is cached like any other, or a fresh session would be read again on every frame. It is
	// dropped when a turn ends without figures, on a reset and on a switch.
	hasSnap bool

	approverMu sync.Mutex
	approver   agent.Approver
	// answered remembers the approval questions this client already sent a verdict for.
	//
	// It exists because ONE question can arrive TWICE, and the gateway refuses the second answer
	// with a 409. A client that has just attached gets the pending question
	// in its PREAMBLE, while the same run's log - written a moment later - also carries the
	// approval event; whichever of the two arrives second is a duplicate, and the person must not
	// be asked it again.
	//
	// It records only what has been DELIVERED, not what has been seen. A reattaching client may
	// legitimately need to send the same id again, because its previous answer can have been lost
	// before it arrived - and a client that refused to ever resend would leave the run blocked on
	// a question it believes it has answered.
	answered map[string]bool

	// Wizard is the first-run configuration wizard, for a client running on the machine that
	// hosts the gateway. Nil means there is none, and RunConfig says so.
	Wizard func(ctx context.Context) error
}

// NewClient returns a client for the gateway at baseURL, speaking for the default conversation.
//
// The default is not a fallback: it is the conversation every gateway HAS, and the one an
// embedded client has always used. A remote client that wants another one says so with
// NewClientForSession, so the common case stays one argument shorter.
func NewClient(baseURL, token string) *Client {
	return NewClientForSession(baseURL, token, DefaultSession)
}

// NewClientForSession returns a client that speaks for one named conversation.
func NewClientForSession(baseURL, token, session string) *Client {
	id := strings.TrimSpace(session)
	if id == "" {
		id = DefaultSession
	}
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		token:   token,
		session: id,
		// No redirect following, explicitly. A 3xx here would be the gateway pointing elsewhere,
		// and a client that silently followed it would post a task - or answer an approval - to
		// whatever answered at the other end. A refusal the caller can read is worth more than a
		// request that quietly went somewhere else.
		http: &http.Client{
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}
}

// Session is the conversation this client speaks for.
//
// It is read under the lock because SwitchSession can change it, and every read of it - here and in
// scoped, which builds every path - must see one value rather than a half-updated one.
func (c *Client) Session() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.session
}

// CurrentSession is the same value under the name the interface's optional capability uses, so the
// adapter in internal/app needs no translation for it.
func (c *Client) CurrentSession() string { return c.Session() }

// SwitchSession changes which conversation this client speaks for.
//
// It replaces the cached figures and configuration rather than patching them: the gateway is the
// authority on what the new conversation contains, and a value carried over from the previous one
// would show in the status bar as THIS conversation's context being used. Dropping them in the same
// step as the session is what makes the change atomic from the caller's point of view.
//
// The session was made FIXED at construction on purpose, because a client whose session can move
// underneath it is a client whose status bar can show one conversation while its run lands in
// another. Both things are true, and this is the resolution: it moves only here, and the stale
// state goes with it.
func (c *Client) SwitchSession(_ context.Context, id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return errors.New("a session id is required")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.session = id
	c.snap, c.hasSnap = session.Snapshot{}, false
	c.cfg, c.hasCfg, c.cfgFailed, c.folder = config.Config{}, false, false, ""
	return nil
}

// scoped builds the path of one endpoint of this client's conversation.
//
// Every request goes through it, so there is ONE place that knows where sessions live in the URL
// - and no call site can address the wrong conversation by writing a path by hand.
func (c *Client) scoped(rest string) string {
	return scopedTo(c.Session(), rest)
}

// scopedTo builds the path of one endpoint of a NAMED conversation.
//
// A run is addressed through it rather than through scoped: the session a run belongs to is fixed
// when the run starts, and the interface may switch this client to another conversation while the
// run is still being read. A reconnection or an approval answer built from the client's CURRENT
// session would then land in the conversation the user moved to - which is how two sessions got
// mixed.
func scopedTo(sid, rest string) string {
	return "/v1/sessions/" + url.PathEscape(sid) + rest
}

// CreateSession opens one more conversation and returns it.
//
// The client that calls this does NOT adopt it. Its session was fixed at construction and nothing
// about a running client changes underneath it, so a caller that wants to drive the new
// conversation builds a second client with the id it gets back. That is the same rule seen from
// the other end, and it is what keeps a client's status bar and its runs talking about the same
// conversation.
func (c *Client) CreateSession(ctx context.Context) (SessionStatus, error) {
	var out SessionStatus
	// Not scoped: opening a conversation is how a client FINDS one, so it cannot name one.
	if err := c.do(ctx, http.MethodPost, "/v1/sessions", nil, &out); err != nil {
		return SessionStatus{}, err
	}
	return out, nil
}

// ListSessions answers what the gateway is holding.
func (c *Client) ListSessions(ctx context.Context) ([]SessionStatus, error) {
	var out struct {
		Sessions    []SessionStatus `json:"sessions"`
		MaxSessions int             `json:"max_sessions"`
	}
	// Not scoped, for the same reason as CreateSession.
	if err := c.do(ctx, http.MethodGet, "/v1/sessions", nil, &out); err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.maxSessions = out.MaxSessions
	c.mu.Unlock()
	if out.Sessions == nil {
		// An empty LIST rather than null: a caller that has to tell "none" from "the field is
		// missing" is a caller with a bug waiting to happen.
		out.Sessions = []SessionStatus{}
	}
	return out.Sessions, nil
}

// MaxSessions is the gateway's ceiling as the last ListSessions reported it, or 0 when no list was
// read yet or the gateway is older than the field.
func (c *Client) MaxSessions() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.maxSessions
}

// CloseSession drops one conversation. It is the other session's id that is named, never this
// client's: closing what you are speaking for would leave this client addressing nothing.
func (c *Client) CloseSession(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/v1/sessions/"+url.PathEscape(id), nil, nil)
}

// SetApprover installs the callback a consequential command is confirmed through.
//
// The interface installs one on every runner that accepts it (tui.Run calls installApprover), and
// this is where it lands: the approval arrives on the run's stream, this callback decides, and the
// answer goes back over POST /v1/runs/approval.
func (c *Client) SetApprover(fn agent.Approver) {
	c.approverMu.Lock()
	defer c.approverMu.Unlock()
	c.approver = fn
}

// AllowAllCommands turns "allow every command for the rest of the session" on or off in session sid
// (this client's own when empty): the gateway answers that session's later questions itself, whichever
// client is looking.
func (c *Client) AllowAllCommands(ctx context.Context, sid string, on bool) error {
	if sid == "" {
		sid = c.Session()
	}
	return c.postJSON(ctx, scopedTo(sid, "/auto-approve"), map[string]any{"enabled": on}, nil)
}

// Config returns the configuration, from the cache.
//
// See the package comment: the repaint path must not reach the network. tui.Runner declares that
// this cannot fail, so a gateway that cannot be reached answers with the default configuration
// rather than with a lie - the calls that CAN report a failure are the ones that do.
func (c *Client) Config() config.Config {
	c.mu.Lock()
	if c.hasCfg {
		cfg := c.cfg
		c.mu.Unlock()
		return cfg
	}
	c.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), repaintReadTimeout)
	defer cancel()
	var v configView
	cfg, failed := config.Default(), true
	if err := c.getJSON(ctx, c.scoped("/config"), &v); err == nil {
		cfg, failed = configFromView(v), false
	}
	c.mu.Lock()
	c.cfg, c.hasCfg, c.cfgFailed, c.folder = cfg, true, failed, v.Workspace
	c.mu.Unlock()
	return cfg
}

// Folder is the folder the conversation works in, on the gateway's machine, and "" when the gateway
// cannot be reached or does not say it. It is read with the configuration, from the same cache.
func (c *Client) Folder() string {
	c.Config()
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.folder
}

// repaintReadTimeout bounds the reads the repaint path can trigger (Config, ConversationSummary)
// on a cache miss: the frame is drawn while they wait, so a gateway that does not answer must
// not hang the interface. oneShotTimeout bounds the other context-free one-shot calls. Variables
// so a test does not have to wait for real.
var (
	repaintReadTimeout = 3 * time.Second
	oneShotTimeout     = 10 * time.Second
)

// oneShot is the context of a context-free one-shot call: bounded, so a gateway that stopped
// answering cannot block the caller forever.
func oneShot() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), oneShotTimeout)
}

// SetReasoning changes the level on the gateway and refreshes the cache, so /reasoning shows the
// level it just set instead of the one from before.
func (c *Client) SetReasoning(level string) {
	ctx, cancel := oneShot()
	defer cancel()
	_ = c.postJSON(ctx, c.scoped("/reasoning"), map[string]string{"level": level}, nil)
	// The cache is dropped rather than patched: the gateway is the authority on what the level
	// now is, and re-reading it is one request instead of a guess that can drift.
	c.mu.Lock()
	c.hasCfg = false
	c.mu.Unlock()
}

// SetUltracode turns ultracode on or off for this conversation on the gateway, and drops the cached
// configuration like SetReasoning.
func (c *Client) SetUltracode(on bool) {
	ctx, cancel := oneShot()
	defer cancel()
	_ = c.postJSON(ctx, c.scoped("/ultracode"), map[string]bool{"enabled": on}, nil)
	c.mu.Lock()
	c.hasCfg = false
	c.mu.Unlock()
}

// SetLLM changes the provider and/or model on the gateway and refreshes the cache.
// An empty argument means "leave unchanged" on the server side.
func (c *Client) SetLLM(provider, model string) {
	ctx, cancel := oneShot()
	defer cancel()
	_ = c.do(ctx, http.MethodPatch, c.scoped("/config"), map[string]string{
		"provider": provider,
		"model":    model,
	}, nil)
	c.mu.Lock()
	c.hasCfg = false
	c.mu.Unlock()
}

// ReloadConfig asks the gateway to apply its configuration file as it is now, after the setup
// wizard wrote a new one, and drops the cached view so the interface draws the new setup.
func (c *Client) ReloadConfig(ctx context.Context) error {
	err := c.do(ctx, http.MethodPost, c.scoped("/config/reload"), nil, nil)
	c.mu.Lock()
	c.hasCfg = false
	c.mu.Unlock()
	return err
}

// FetchUILanguage asks the gateway for the interface language: the setting (auto, en or es) and
// what it resolves to on the gateway's host.
func (c *Client) FetchUILanguage(ctx context.Context) (setting, resolved string, err error) {
	var v uiView
	if err := c.getJSON(ctx, "/v1/ui", &v); err != nil {
		return "", "", err
	}
	return v.Language, v.Resolved, nil
}

// SaveUILanguage sets the interface language on the gateway, which writes it into its
// configuration file so every interface started afterwards speaks it too.
func (c *Client) SaveUILanguage(ctx context.Context, lang string) error {
	return c.do(ctx, http.MethodPut, "/v1/ui", map[string]string{"language": lang}, nil)
}

// UILanguage is the interface language SETTING (auto, en or es), or "" when the gateway cannot
// be asked. It is the context-free form the terminal's runner interface uses.
func (c *Client) UILanguage() string {
	ctx, cancel := oneShot()
	defer cancel()
	setting, _, err := c.FetchUILanguage(ctx)
	if err != nil {
		return ""
	}
	return setting
}

// SetUILanguage is SaveUILanguage in the context-free form the terminal's runner interface uses.
func (c *Client) SetUILanguage(lang string) error {
	ctx, cancel := oneShot()
	defer cancel()
	return c.SaveUILanguage(ctx, lang)
}

// SetWorkspace is a no-op on the remote client: the workspace is set by the
// gateway when a session is created inside a project, and the client does not
// need to push it. The method exists to satisfy the Service interface.
func (c *Client) SetWorkspace(dir string) { _ = dir }

// GenerateTitle is a no-op on the remote client: the title is generated by
// the gateway's runner after the first turn. The method exists to satisfy
// the Service interface.
func (c *Client) GenerateTitle(_ context.Context, firstUserMessage string) string {
	return strings.Join(strings.Fields(firstUserMessage), " ")
}

// RestoreTranscript is a no-op on the remote client: the transcript is
// restored by the gateway when a persisted session is loaded. The method
// exists to satisfy the Service interface.
func (c *Client) RestoreTranscript(turns []agent.DialogueTurn) { _ = turns }

// ConversationSummary returns the session figures, from the cache when there is an answer.
//
// Every answer is cached, a zero Snapshot (no conversation yet) and a failed read included: the
// repaint path calls this on every frame, and re-reading a zero there was a request per frame.
// The figures only change with a turn, whose end replaces or drops them.
func (c *Client) ConversationSummary() session.Snapshot {
	c.mu.Lock()
	snap, ok := c.snap, c.hasSnap
	c.mu.Unlock()
	if ok {
		return snap
	}
	return c.fetchSummary()
}

// fetchSummary reads the figures once and caches them, a failure as a zero Snapshot.
func (c *Client) fetchSummary() session.Snapshot {
	ctx, cancel := context.WithTimeout(context.Background(), repaintReadTimeout)
	defer cancel()
	var snap session.Snapshot
	if err := c.getJSON(ctx, c.scoped(""), &snap); err != nil {
		snap = session.Snapshot{}
	}
	c.mu.Lock()
	c.snap, c.hasSnap = snap, true
	c.mu.Unlock()
	return snap
}

// endOfTurn drops what a finished turn may have made stale in conversation sid: the figures when
// the turn brought none (a failure or a stop), and a configuration that was only a fallback.
func (c *Client) endOfTurn(sid string, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.session != sid {
		return
	}
	if err != nil {
		c.snap, c.hasSnap = session.Snapshot{}, false
	}
	if c.cfgFailed {
		c.cfg, c.hasCfg, c.cfgFailed, c.folder = config.Config{}, false, false, ""
	}
}

// ConversationReport is a one-shot read, so it goes to the network.
//
// The failure is reported IN the text because tui.Runner says this cannot fail: a report that
// could not be read is the report, and "the gateway could not be reached" is what the user needs
// to see rather than an empty panel.
func (c *Client) ConversationReport() string {
	var out struct {
		Text string `json:"text"`
	}
	ctx, cancel := oneShot()
	defer cancel()
	if err := c.getJSON(ctx, c.scoped("/report"), &out); err != nil {
		return errGatewayUnreachable + err.Error()
	}
	return out.Text
}

// ResetConversation clears the conversation on the gateway and drops the cached figures with it.
func (c *Client) ResetConversation() {
	ctx, cancel := oneShot()
	defer cancel()
	_ = c.postJSON(ctx, c.scoped("/reset"), struct{}{}, nil)
	c.mu.Lock()
	c.snap, c.hasSnap = session.Snapshot{}, false
	c.mu.Unlock()
}

// RunModels asks the gateway for the catalogue report.
func (c *Client) RunModels(ctx context.Context) (string, error) {
	var out struct {
		Text string `json:"text"`
	}
	if err := c.do(ctx, http.MethodGet, c.scoped("/models"), nil, &out); err != nil {
		return "", err
	}
	return out.Text, nil
}

// ListModels names the models the session's provider publishes, for a list to choose from.
func (c *Client) ListModels(ctx context.Context) ([]string, error) {
	var out struct {
		Models []string `json:"models"`
	}
	err := c.getJSON(ctx, c.scoped("/model-list"), &out)
	return out.Models, err
}

// TakePendingQuestions returns the questions of the last turn and clears them on the gateway.
func (c *Client) TakePendingQuestions() ([]agent.AskItem, string) {
	var out struct {
		Items  []agent.AskItem `json:"items"`
		Origin string          `json:"origin"`
	}
	ctx, cancel := oneShot()
	defer cancel()
	if err := c.getJSON(ctx, c.scoped("/questions"), &out); err != nil {
		return nil, ""
	}
	return out.Items, out.Origin
}

// RunConfig runs the first-run wizard, when this client has one.
//
// It cannot be proxied, and that is not a missing feature: the wizard reads lines from a terminal,
// so the only machine that can run it is the one the user is sitting at. Embedded, that is the
// same machine as the gateway and the runner is handed over directly. Remote, there is nothing to
// hand over, and saying so is more useful than a wizard that cannot read its answers.
func (c *Client) RunConfig(ctx context.Context) error {
	if c.Wizard == nil {
		return errors.New("the configuration wizard runs on the machine hosting the gateway, " +
			"in the terminal it was started from; this client has no terminal to run it in")
	}
	return c.Wizard(ctx)
}

// RunPlan runs the planner and returns the answer, streaming the progress lines.
func (c *Client) RunPlan(ctx context.Context, prompt string, progress func(string, ...any)) (string, error) {
	return c.run(ctx, c.Session(), "/plan", map[string]any{"prompt": prompt}, progress)
}

// RunTask runs a task and returns the summary, streaming the progress lines.
func (c *Client) RunTask(ctx context.Context, task string, progress func(string, ...any)) (string, error) {
	if agent.UltracodeAsked(ctx) {
		// The gateway reads this from the request itself, like the page's.
		task = agent.UltracodeCommand + " " + task
	}
	return c.run(ctx, c.Session(), "/task", map[string]any{"task": task}, progress)
}

// run is the shared streaming path of both modes.
//
// A dropped connection does NOT end the turn: the run lives in the gateway, so it keeps going and
// holds its events. This method resumes from the last id it saw, which is the whole reason the
// server numbers its events - and it is what keeps a client thin, because it remembers a NUMBER
// instead of reconstructing a conversation.
//
// sid is the conversation the run belongs to, read once when it starts: every request the run makes
// - the POST, a reconnection, an approval answer - goes to that conversation, whatever the client
// is switched to meanwhile. rest is the endpoint within it ("/task" or "/plan").
func (c *Client) run(ctx context.Context, sid, rest string, body any, progress func(string, ...any)) (string, error) {
	result, err := c.followRun(ctx, sid, rest, body, progress)
	c.endOfTurn(sid, err)
	return result, err
}

// followRun starts the run and follows it to its end; run is its caller.
func (c *Client) followRun(
	ctx context.Context, sid, rest string, body any, progress func(string, ...any),
) (string, error) {
	var payload bytes.Buffer
	if err := json.NewEncoder(&payload).Encode(body); err != nil {
		return "", fmt.Errorf("could not encode the request: %w", err)
	}
	request := payload.Bytes()

	var result, runID string
	var last uint64
	// started is an EXPLICIT flag and not `last > 0`: a run that fails before emitting anything
	// leaves last at 0, and a retry keyed on that would POST the task again and start a SECOND
	// turn - the exact opposite of resuming.
	started := false
	var lastErr error

	follow := &runFollow{
		sid: sid, path: scopedTo(sid, rest), body: request, from: &last, result: &result, progress: progress,
		runID: &runID,
	}
	var waited time.Duration
	for attempt := 0; attempt < runAttempts; attempt++ {
		resumed, err := c.streamOnce(ctx, follow, started)
		if err == nil {
			return result, nil
		}
		// The conversation is still finishing the turn before this one - closing a stopped run,
		// or naming the conversation after its first answer. That is a matter of moments, and
		// refusing the message the user just typed for it would make them type it again: the
		// slot is waited for instead, for a bounded time, and the wait is said.
		if !started && slotTaken(err) && waited < slotWait {
			if waited == 0 && progress != nil {
				progress("%s", "waiting for the previous turn in this conversation to finish...")
			}
			select {
			case <-ctx.Done():
				return result, ctx.Err()
			case <-time.After(slotPoll):
			}
			waited += slotPoll
			attempt-- // waiting for the slot is not a failed attempt
			continue
		}
		lastErr = err
		// A cancelled context is the user saying stop, and it must never be read as "try again":
		// resuming here would turn "stop" into "keep going".
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		// Reaching the end of a stream means the attempt got as far as the gateway had to give,
		// so the next one must not POST the task again - unless the POST never reached the
		// gateway at all: a refused or unresolved connection started nothing, and reattaching
		// instead would join whatever run happens to be in flight, or find none.
		started = started || !notConnected(err)
		// The run is over on the gateway's side, or the request itself was refused. Retrying
		// either is pointless: the answer will be the same, and the user is owed the reason.
		if !resumed {
			return result, err
		}
	}
	return result, fmt.Errorf("the connection to the gateway kept dropping and the run could not be followed: %w", lastErr)
}

// notConnected reports whether err is a connection that could not be opened at all (dialling
// failed): the request was never sent, so the gateway did not see it.
func notConnected(err error) bool {
	var op *net.OpError
	return errors.As(err, &op) && op.Op == "dial"
}

// slotPoll and slotWait bound how long a new turn waits for the conversation's previous one to let
// go of it. Variables so a test does not have to wait for real.
var (
	slotPoll = 250 * time.Millisecond
	slotWait = 15 * time.Second
)

// slotTaken reports whether a refusal says the conversation is busy with another run - as opposed
// to the other refusals that share its status, which waiting will not change.
func slotTaken(err error) bool {
	return statusIs(err, http.StatusConflict) && strings.Contains(err.Error(), "already in progress")
}

// runAttempts is how many times a client will try to follow a run whose connection dropped.
//
// It is bounded on purpose. A gateway that is gone for good must produce an error rather than an
// endless reconnect, and the user has to be told - a client that retries forever looks exactly like
// a client that is working.
const runAttempts = 3

// runFollow is what every attempt at following one run shares: the conversation, the request that
// starts the run, and the caller's variables the attempts carry forward - the last event id seen
// and the answer so far - along with where progress lines go.
type runFollow struct {
	sid, path string
	body      []byte
	from      *uint64
	result    *string
	progress  func(string, ...any)
	// runID is the id of the run being followed, as its attached event gave it; empty until then.
	// A reattach names it, so the gateway attaches this client to ITS run and not to whichever one
	// is current (see handleAttach).
	runID *string
}

// eventsURL is where a reattach reads the run from: after the last event seen, and naming the run
// when its id is known.
func (f *runFollow) eventsURL(base string) string {
	u := fmt.Sprintf("%s%s?from=%d", base, scopedTo(f.sid, "/events"), *f.from)
	if f.runID != nil && *f.runID != "" {
		u += "&run=" + url.QueryEscape(*f.runID)
	}
	return u
}

// streamOnce makes one attempt, and reports whether the failure is one worth resuming from.
//
// The first attempt POSTs the task to start the run; every later one reattaches with
// /events?from=<last>. That difference is why `path` is only used when nothing has started yet: a
// retry that POSTed again would start a second turn.
func (c *Client) streamOnce(ctx context.Context, f *runFollow, started bool) (bool, error) {
	sid, path, body, from, result, progress := f.sid, f.path, f.body, f.from, f.result, f.progress
	var req *http.Request
	var err error
	if !started {
		// The path arrives ALREADY scoped: run()'s callers build it with c.scoped, and scoping it
		// again would address a conversation named after the whole path.
		req, err = http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, bytes.NewReader(body))
		if err == nil {
			req.Header.Set("Content-Type", "application/json")
		}
	} else {
		// from is the LAST ID this client saw, and it is the caller's variable: the retry has to
		// know where the previous attempt got to, and a copy taken here would always resume from
		// the beginning - re-reading the whole stream and duplicating every line.
		req, err = http.NewRequestWithContext(ctx, http.MethodGet, f.eventsURL(c.baseURL), nil)
	}
	if err != nil {
		return false, err
	}
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Authorization", bearerPrefix+c.token)

	resp, err := c.http.Do(req)
	if err != nil {
		// A transport failure is what a dropped connection looks like, and it is worth resuming:
		// the run did not stop.
		return true, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		// A refusal is the gateway answering, and the answer will not change by asking again. A
		// 409 or 410 on the reattach means this client's run is no longer there to follow (another
		// one took its place, or it is gone), which is a fact to report rather than to retry.
		return false, refusalError(resp)
	}

	// The reading half is SHARED with a client that joins a run it did not start: same wire
	// format, same events, one reader. Two readers would be two places for the client to
	// disagree with itself about what a stream means.
	rs := &runStreamReader{
		c: c, ctx: ctx, sid: sid, from: from, result: result, progress: progress, runID: f.runID,
	}
	err = streamEvents(ctx, resp.Body, rs.event)
	if !rs.answered {
		// The stream ended without a done or an error, so the gateway never said how the turn
		// finished - which means the connection dropped, whatever the transport reported. A body
		// that simply ends is exactly what a dropped socket looks like, and treating it as a
		// finished run is how a user gets an empty answer for a question the agent answered.
		if err == nil {
			err = errors.New("the connection to the gateway ended before the run reported how it finished")
		}
		return true, err
	}
	// A verdict arrived, so this attempt is the turn's end. Any transport failure after it is a
	// fact about a run that is already over, and asking again would make the agent answer a
	// question it has already answered.
	return false, err
}

// readRunStream reads a run's events and reports whether the gateway said how the turn finished.
//
// It is the shared body of both ways a client reads a run: the one that started it (streamOnce,
// which POSTs first) and the one that joined it (streamFollowing, which attaches to /events). The
// events are the same and the meaning of each is the same, so there is one switch - the two clients
// are unable to disagree about a stream they read here.
//
// `from` is the sequence number of the last event seen, updated as events arrive so a caller can
// resume from it. `result` receives the turn's answer when a `done` arrives.
func (c *Client) readRunStream(
	ctx context.Context, sid string, body io.Reader, from *uint64, result *string, progress func(string, ...any),
) (bool, error) {
	rs := &runStreamReader{c: c, ctx: ctx, sid: sid, from: from, result: result, progress: progress}
	err := streamEvents(ctx, body, rs.event)
	return rs.answered, err
}

// runStreamReader is readRunStream's reading of one stream.
type runStreamReader struct {
	c        *Client
	ctx      context.Context
	sid      string // the conversation the run belongs to
	from     *uint64
	result   *string
	progress func(string, ...any)
	// runID receives the run's id from the attached event, when the caller follows it across
	// reconnections; nil when nobody asks.
	runID *string
	// answered records that the stream delivered a VERDICT - a done or an error - so the difference
	// between "the gateway said how it ended" and "the socket died" survives the callback's error
	// return. Only the second is worth resuming.
	answered bool
	// answer is the answer being written, as far as this connection has been told it.
	answer string
}

// event reads one event of the stream.
func (rs *runStreamReader) event(seq uint64, event string, data []byte) error {
	if seq > 0 {
		*rs.from = seq
	}
	var err error
	switch event {
	case EventAttached:
		err = rs.attached(data)
	case EventAgents:
		err = rs.agents(data)
	case EventProgress:
		err = rs.progressLine(data)
	case EventThinking:
		err = rs.snapshot(agent.LivePrefix, data)
	case EventNext:
		err = rs.snapshot(agent.NextPrefix, data)
	case EventAnswer:
		err = rs.answerPiece(data)
	case EventApproval:
		err = rs.approval(data)
	case EventDone:
		err = rs.done(data)
	case EventError:
		err = rs.failed(data)
	default:
		// Any other event name is ignored and the stream keeps being read: a newer gateway may add
		// an event, and an older client must not break on it.
	}
	return err
}

// approval answers a question the run asks.
func (rs *runStreamReader) approval(data []byte) error {
	var ask approvalEvent
	if err := json.Unmarshal(data, &ask); err != nil {
		return err
	}
	return rs.c.answerApproval(rs.ctx, rs.sid, ask)
}

// attached reads the preamble. It is read for the pending approval, and arriving after a
// reconnection is normal - which is why anything that does not care about it ignores it rather
// than treating it as an unknown event.
func (rs *runStreamReader) attached(data []byte) error {
	var a attachedEvent
	if err := json.Unmarshal(data, &a); err != nil {
		return err
	}
	if rs.runID != nil && a.RunID != "" {
		*rs.runID = a.RunID
	}
	// The agents already working when this client joined. They are handed over as the same
	// line the agent writes in local mode, so a consumer has ONE format to understand
	// whichever way it is connected.
	if len(a.Agents) > 0 && rs.progress != nil {
		rs.progress("%s", agent.AgentsLine(a.Agents))
	}
	if a.PendingApproval != nil {
		return rs.c.answerApproval(rs.ctx, rs.sid, *a.PendingApproval)
	}
	return nil
}

// agents reads the list of agents working in the run.
func (rs *runStreamReader) agents(data []byte) error {
	var a agentsEvent
	if err := json.Unmarshal(data, &a); err != nil {
		return err
	}
	if rs.progress != nil {
		rs.progress("%s", agent.AgentsLine(a.Agents))
	}
	return nil
}

// progressLine reads one line of the run's progress.
func (rs *runStreamReader) progressLine(data []byte) error {
	var p struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(data, &p); err != nil {
		return err
	}
	if rs.progress != nil {
		rs.progress("%s", p.Text)
	}
	return nil
}

// snapshot reads an event that only says how something is right now - the reasoning the model is
// writing, what the round will do - and hands it over as the line the agent writes in local mode.
func (rs *runStreamReader) snapshot(prefix string, data []byte) error {
	var p progressEvent
	if err := json.Unmarshal(data, &p); err != nil {
		return err
	}
	if rs.progress != nil {
		rs.progress("%s%s", prefix, p.Text)
	}
	return nil
}

// answerPiece reads a piece of the answer being written, and hands over the answer so far as the
// line the agent writes in local mode. A piece that does not start where the text held here ends (a
// length in UTF-16 units, see answerEvent) is left out: the answer arrives whole at the end.
func (rs *runStreamReader) answerPiece(data []byte) error {
	var p answerEvent
	if err := json.Unmarshal(data, &p); err != nil {
		return err
	}
	if p.At != nil {
		if *p.At != len(utf16.Encode([]rune(rs.answer))) {
			return nil
		}
		p.Text = rs.answer + p.Text
	}
	rs.answer = p.Text
	if rs.progress != nil {
		rs.progress("%s%s", agent.AnswerPrefix, rs.answer)
	}
	return nil
}

// done reads the turn's answer.
func (rs *runStreamReader) done(data []byte) error {
	var d doneEvent
	if err := json.Unmarshal(data, &d); err != nil {
		return err
	}
	*rs.result = d.Result
	rs.answered = true
	// The figures that came WITH the answer replace the cache, so the status bar is right
	// the instant the turn ends instead of one request later - unless the client was switched
	// to another conversation meanwhile, whose status bar these figures are not.
	rs.c.mu.Lock()
	if rs.c.session == rs.sid {
		rs.c.snap, rs.c.hasSnap = d.Session, true
	}
	rs.c.mu.Unlock()
	return nil
}

// failed reads the run's error, which is its verdict.
func (rs *runStreamReader) failed(data []byte) error {
	var e struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(data, &e); err != nil {
		return err
	}
	rs.answered = true
	return errors.New(e.Error)
}

// RunStatus answers what is running in this client's session, without opening a stream.
//
// A client uses it after a reconnection to decide whether attaching is worth it, and to draw "a
// turn is in flight" from the GATEWAY's answer instead of from something it remembered - which is
// the same rule as everything else here.
func (c *Client) RunStatus(ctx context.Context) (RunInfo, error) {
	var out RunInfo
	if err := c.do(ctx, http.MethodGet, c.scoped("/run"), nil, &out); err != nil {
		return RunInfo{}, err
	}
	return out, nil
}

// Conversation returns the turns of the current conversation, oldest first.
//
// It is what makes attaching mean something: a client that switched conversations and showed an
// empty screen would be telling the user they are in a conversation while showing them none of it.
//
// The read goes to the gateway every time and is never cached - the interface's claim is that
// everything it shows comes from the gateway, and a cached conversation is one that can disagree
// with the live one.
//
// It returns a type of THIS package and not one of internal/tui: the two must not import each
// other, and internal/app is the only place that knows both sides. That is the same division the
// package comment describes for every other method here.
func (c *Client) Conversation(ctx context.Context) ([]Turn, error) {
	var out struct {
		Messages []Turn `json:"messages"`
	}
	if err := c.do(ctx, http.MethodGet, c.scoped("/messages"), nil, &out); err != nil {
		return nil, err
	}
	return out.Messages, nil
}

// ListArtifacts returns the files this conversation has saved, newest first.
func (c *Client) ListArtifacts(ctx context.Context) ([]Artifact, error) {
	var out struct {
		Artifacts []Artifact `json:"artifacts"`
	}
	if err := c.do(ctx, http.MethodGet, c.scoped("/artifacts"), nil, &out); err != nil {
		return nil, err
	}
	return out.Artifacts, nil
}

// ReadArtifact returns the content of one saved file. The gateway bounds a file's size, so
// reading it whole is safe.
func (c *Client) ReadArtifact(ctx context.Context, name string) ([]byte, error) {
	target := c.baseURL + c.scoped("/artifacts/"+url.PathEscape(name))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", bearerPrefix+c.token)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= http.StatusBadRequest {
		return nil, refusalError(resp)
	}
	return io.ReadAll(io.LimitReader(resp.Body, maxArtifactBytes+1))
}

// Turn is one turn of a conversation, as it arrives from the gateway.
//
// It is a type of this package and not of the interface, so that the wire shape can be described
// here without either package depending on the other. The fields are exported with the names the
// gateway's JSON already uses, so no translation table is needed on the way in.
type Turn struct {
	User  string `json:"User"`
	Agent string `json:"Agent"`
	// Kind records what the turn was, so a reader can tell a chat turn from a finished task. It is
	// carried rather than dropped because the wire has it and a front end may want it later; the
	// text interface ignores it today.
	Kind string `json:"Kind"`
}

// RunInfo is a run in flight, as the gateway reports it.
type RunInfo struct {
	RunID string `json:"run_id"`
	// FirstSeq is the oldest event the gateway can still serve. A client asking to resume from an
	// older one has lost events, and Dropped says how many.
	FirstSeq    uint64 `json:"first_seq"`
	LastSeq     uint64 `json:"last_seq"`
	Dropped     uint64 `json:"dropped"`
	Subscribers int    `json:"subscribers"`
	// Outcome is empty while the run is in flight, and "done", "error" or "cancelled" after it.
	Outcome string `json:"outcome"`
	// Task is what the run was asked. The conversation only holds it once the turn ends, so a client
	// that arrives in the middle reads it here. An older gateway leaves it empty.
	Task string `json:"task"`
}

// CancelRun stops the run in flight in this client's session.
//
// Addressed to the session and not to a run id: there is one run per conversation, and a client
// that reconnected and remembers a stale id would cancel the wrong run or nothing at all.
func (c *Client) CancelRun(ctx context.Context) error {
	return c.do(ctx, http.MethodPost, c.scoped("/cancel"), nil, nil)
}

// Steer hands a message to the task in flight in this session, without stopping it, and reports what
// the gateway did with it. A message that nothing took is not the caller's to send again: the
// gateway has already queued it, or started it.
func (c *Client) Steer(text string) steer.Outcome {
	var out struct {
		Steered bool `json:"steered"`
		Queued  bool `json:"queued"`
		Started bool `json:"started"`
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err := c.postJSON(ctx, c.scoped("/steer"), map[string]any{"task": text}, &out)
	switch {
	case err != nil:
		return steer.Failed
	case out.Steered:
		return steer.Taken
	case out.Started:
		return steer.Started
	case out.Queued:
		return steer.Queued
	default:
		return steer.Failed
	}
}

// StopRun asks the gateway to stop the run in this session, and reports whether there was one.
//
// "There was nothing running" is an ANSWER, not a failure: pressing Escape a moment after a turn
// ended on its own is the common case, and an error there would put a failure in the chat for
// something that worked. Every other failure is still reported - a gateway that could not be
// reached is not the same statement as a run that had already finished.
func (c *Client) StopRun(ctx context.Context) (bool, error) {
	if err := c.CancelRun(ctx); err != nil {
		if statusIs(err, http.StatusNotFound, http.StatusConflict) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// LiveRun reports the run in flight in this client's session, if there is one.
//
// It is a question for the GATEWAY and not a local flag: a run that outlived its client belongs to
// the gateway, and an interface that remembered "I started a run" would know nothing about the one
// another client started.
//
// A 404 is the honest answer to "is anything running" - nothing is - so it comes back as false and
// not as an error. Reporting it as a failure would put an error in the chat every time a user
// returns to a quiet conversation, which is most of the time.
func (c *Client) LiveRun(ctx context.Context) (RunInfo, bool, error) {
	info, err := c.RunStatus(ctx)
	if err != nil {
		if statusIs(err, http.StatusNotFound) {
			return RunInfo{}, false, nil
		}
		return RunInfo{}, false, err
	}
	return info, true, nil
}

// FollowRun attaches to the run in flight and reports its progress until it ends.
//
// The stream is read from `from=0` because THIS client has seen none of it: the gateway replays
// what its log still holds and then delivers live. That is exactly why a run had to keep a log for
// this to be possible at all, and why following a run is not merely watching one.
//
// Cancelling the follow asks the gateway to STOP the run. Cancelling only the local context would
// leave the gateway working while the interface stopped showing it - the worst of both.
func (c *Client) FollowRun(ctx context.Context, progress func(string, ...any)) (string, error) {
	sid := c.Session()
	return c.streamFollowing(ctx, sid, scopedTo(sid, "/events")+"?from=0", progress)
}

// streamFollowing reads a run's stream without starting one.
//
// It is the reading half of streamOnce, factored out so the client that STARTED a run and the one
// that joins it cannot drift apart: they read the same wire format and must be unable to disagree
// about it. The difference between them is one POST and one cancellation rule, and both live in
// their own method.
//
// Cancelling the follow stops READING and does NOT stop the run. That is the design, not an
// oversight: a turn outlives the client that was watching it, so closing the window - or the
// process going away - must leave the gateway working. Stopping the turn is an explicit act by the
// user, and it is what CancelRun is for.
func (c *Client) streamFollowing(ctx context.Context, sid, path string, progress func(string, ...any)) (string, error) {
	var result string
	var last uint64
	answered, err := c.streamEventsAt(ctx, sid, path, &last, &result, progress)
	if err != nil {
		return result, err
	}
	// The stream ended without saying how the turn finished, which means the connection dropped
	// rather than the run ending. It is the VERDICT that decides, not whether the text happens to
	// be empty: a followed run that stops being read must not look like one that finished.
	if !answered {
		return result, errors.New("the connection to the gateway ended before the run reported how it finished")
	}
	return result, nil
}

// answerApproval asks the installed approver and sends the answer back.
//
// With NO approver installed the answer is no. It is the same rule the agent already follows: a
// consequential command with nobody to ask is refused, and silence is not consent.
func (c *Client) answerApproval(ctx context.Context, sid string, ask approvalEvent) error {
	// A question that arrives twice is asked and answered once. See the `answered` field.
	c.approverMu.Lock()
	if c.answered != nil && c.answered[ask.ID] {
		c.approverMu.Unlock()
		return nil
	}
	fn := c.approver
	c.approverMu.Unlock()

	approve := false
	if fn != nil {
		ok, err := fn(ctx, agent.ApprovalRequest{Command: ask.Command, Reason: ask.Reason, Rule: ask.Rule,
			Session: sid})
		// An approver that fails is a refusal, for the same reason a cancelled one is.
		if err == nil {
			approve = ok
		}
	}

	answer := map[string]any{"id": ask.ID, "approve": approve}
	err := c.do(ctx, http.MethodPost, scopedTo(sid, "/runs/approval"), answer, nil)
	// A conflict is a question that is over: withdrawn, timed out or answered on another screen while
	// this person read it. The run goes on without this answer, so its stream must too.
	if err != nil && !statusIs(err, http.StatusConflict) {
		return fmt.Errorf("the approval could not be sent back: %w", err)
	}
	// Recorded only AFTER it was delivered, so a verdict that never reached the gateway can be
	// sent again - which is the difference between "already answered" and "already tried".
	c.approverMu.Lock()
	if c.answered == nil {
		c.answered = map[string]bool{}
	}
	c.answered[ask.ID] = true
	c.approverMu.Unlock()
	return nil
}

// streamEvents reads the wire format the server writes: one data line per event, the event name on
// the line before it, a blank line between events.
//
// streamEvents reads the wire format the server writes: one data line per event, the event name on
// the line before it, an id line before that, and a blank line between events.
//
// The payload is JSON, which never contains a raw newline (JSON escapes them), so one line per
// event is a real invariant and not a simplification - and it is what lets this dispatch on the
// data line instead of buffering multi-line events. The buffer is grown past the default 64 KB
// scanner limit because a progress line can carry a long tool result.
//
// The id line is reported to the caller so it can remember where it got to: without it, a dropped
// connection leaves nothing to resume FROM, and the only remaining option is to re-read the whole
// stream and duplicate whatever arrived twice.
func streamEvents(ctx context.Context, body io.Reader, fn func(seq uint64, event string, data []byte) error) error {
	sc := bufio.NewScanner(body)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	var seq uint64
	event := ""
	for sc.Scan() {
		// A cancelled context stops the read: the run is over and this goroutine must not sit on
		// a socket waiting for lines nobody will send.
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "id: "):
			// An id that cannot be read is IGNORED rather than fatal: a newer gateway may put
			// something else here, and an older client must not break on it. The cost is that this
			// client resumes from where it already was, which is safe - it re-reads, it does not
			// skip.
			if n, err := strconv.ParseUint(strings.TrimSpace(strings.TrimPrefix(line, "id: ")), 10, 64); err == nil {
				seq = n
			}
		case strings.HasPrefix(line, "event: "):
			event = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			if err := fn(seq, event, []byte(strings.TrimPrefix(line, "data: "))); err != nil {
				return err
			}
		default:
			// A blank line or a comment: nothing to read.
		}
	}
	return sc.Err()
}

// refusalError turns a non-200 answer into the message the interface will show.
//
// The gateway's refusals carry {"error": "..."}, and that reason is what a user can act on. A
// status code alone would leave them guessing, and a 409's explanation ("a run is already in
// progress") is the difference between a puzzle and a message.
//
// The error CARRIES the status as well as the reason, because some callers have to act on it: "is
// anything running" is answered by a 404 and means no, and "nothing was running to stop" is a 409
// the user does not need to hear about. Collapsing both into a bare error made that impossible, so
// the status travels with the message instead of being thrown away.
func refusalError(resp *http.Response) error {
	var e struct {
		Error string `json:"error"`
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<10))
	if json.Unmarshal(body, &e) == nil && e.Error != "" {
		return &refusal{status: resp.StatusCode, reason: e.Error}
	}
	return &refusal{status: resp.StatusCode}
}

// refusal is the gateway declining a request: the status it answered with, and the reason when it
// gave one.
//
// The message is the REASON when there is one, so every existing caller and every user-facing
// message keeps reading exactly as before. The status is there for the code that has to branch on
// it, and it is what makes "nothing is running" distinguishable from "the gateway is broken".
type refusal struct {
	status int
	reason string
}

func (e *refusal) Error() string {
	if e.reason != "" {
		return e.reason
	}
	return fmt.Sprintf("the gateway answered %d", e.status)
}

// statusIs reports whether err is a refusal with one of the given statuses.
//
// It is a helper rather than an exported type test because the caller's question is always "was it
// this status", never "what kind of error is this" - and a caller that reaches for the type would
// be re-deriving the same comparison.
func statusIs(err error, statuses ...int) bool {
	var r *refusal
	if !errors.As(err, &r) {
		return false
	}
	for _, want := range statuses {
		if r.status == want {
			return true
		}
	}
	return false
}

// streamEventsAt opens a run's event stream and reads it, keeping the caller's sequence number up
// to date so the caller can resume from where it got to.
//
// It is for a client that did NOT start the run: there is no body to POST, only a stream to read -
// which is what attaching to a run already in flight is.
func (c *Client) streamEventsAt(
	ctx context.Context, sid, path string, from *uint64, result *string, progress func(string, ...any),
) (bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return false, err
	}
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Authorization", bearerPrefix+c.token)

	resp, err := c.http.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		// A 404 here is the answer to "there is nothing to attach to": the run ended between the
		// question and the attach. It is reported as the failure it is - the caller asked to
		// follow a turn that is not there - and the gateway's own reason is what reaches the user.
		return false, refusalError(resp)
	}
	return c.readRunStream(ctx, sid, resp.Body, from, result, progress)
}

// getJSON performs an authenticated GET and decodes the answer.
func (c *Client) getJSON(ctx context.Context, path string, dst any) error {
	return c.do(ctx, http.MethodGet, path, nil, dst)
}

// postJSON performs an authenticated POST with a JSON body.
func (c *Client) postJSON(ctx context.Context, path string, body, dst any) error {
	return c.do(ctx, http.MethodPost, path, body, dst)
}

// do is the one-shot request path.
func (c *Client) do(ctx context.Context, method, path string, body, dst any) error {
	var payload io.Reader
	if body != nil {
		var buf bytes.Buffer
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			return fmt.Errorf("could not encode the request: %w", err)
		}
		payload = &buf
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, payload)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Authorization", bearerPrefix+c.token)

	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	// Every 4xx and 5xx carries a reason on this gateway, so one branch covers them all.
	if resp.StatusCode >= http.StatusBadRequest {
		return refusalError(resp)
	}
	if dst == nil || resp.StatusCode == http.StatusNoContent {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(dst)
}
