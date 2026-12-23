package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/madkoding/motita/internal/llm"
)

// Summariser turns a block of conversation into a short account of it.
//
// It is the llm client in production, and a one-method interface here because the
// compaction path — what happens when the context is about to overflow — is exactly the
// path that must be testable without a provider. Leaving it concrete would make the most
// delicate logic in this package reachable only through the network.
type Summariser interface {
	Complete(ctx context.Context, messages []llm.Message) (string, error)
}

// Session is one conversation: the history the model sees, plus the rules that keep it
// inside the window.
//
// The invariant that matters is that the history is never silently shortened. Dropping
// the oldest messages is how an agent forgets the task it was given and starts answering
// the wrong question; when this session runs out of room it SUMMARISES what it is about
// to remove and carries the summary forward as a message of its own.
type Session struct {
	// System is the instruction that opens every request. It is never summarised and
	// never dropped: it is the contract, not the conversation.
	System string
	// Window is the model's context length in tokens, and Reserve is the room kept for
	// the answer and the next tool round — without it the session compacts at exactly the
	// point where the model still needs space to reply.
	Window  int
	Reserve int
	// CompactAt is the fraction of the usable window at which compaction is triggered.
	// A fraction rather than a hard edge, so the session compacts once with room to spare
	// instead of fighting the limit on every turn.
	CompactAt float64

	// KeepRecent is how many of the most recent messages are always preserved verbatim.
	// A summary of the last exchange is useless: the user is still talking about it.
	KeepRecent int

	// Summariser performs the compaction, and Model is what the provider is told. Set it before
	// the session is shared; once it is, use SetSummariser, which takes the lock.
	Summariser Summariser
	Model      string

	// mu guards everything below it.
	//
	// The session is read by the interface on every repaint — the status bar asks for the
	// token count — while the planner appends the tool results from the goroutine running the
	// turn. That is two goroutines on one slice, and the race detector flagged exactly that:
	// Snapshot() walking the messages while Append() extended them. A mutex is the whole fix;
	// the alternative, a copy for the reader, is the same lock with more allocation.
	mu sync.Mutex
	// messages is everything after the system prompt, oldest first.
	messages []llm.Message
	// summary is the accumulated account of what compaction removed. It is carried as
	// the first message of every request, so nothing that was summarised is lost.
	summary string
	// pinned is the active plan, carried verbatim and never compacted (see pin.go).
	pinned string
	// proposed marks a pinned plan the person has not approved yet (see Propose).
	proposed bool
	// turnAt is one more than the index in messages of the request the current turn opened
	// with, or 0 when no turn was begun (see BeginTurn).
	turnAt int
	// compactions counts them, for the report and for tests.
	compactions int
	// lastErr is why the last compaction could not be done, if it could not.
	lastErr error
}

// Defaults for a session built without explicit numbers.
const (
	// DefaultReserve leaves room for the answer and one round of tool calls.
	DefaultReserve = 4096
	// DefaultCompactAt triggers at 80% of the usable window.
	DefaultCompactAt = 0.8
	// DefaultKeepRecent is the tail that is never summarised.
	DefaultKeepRecent = 6
)

// ErrNoSummariser is returned when compaction is needed and none is configured. It is a
// real error rather than a silent truncation: the caller asked for a session that keeps
// its context, and quietly losing it instead is the failure being prevented.
var ErrNoSummariser = errors.New("the context must be compacted but no summariser is configured")

// New builds a session for a model, deriving the window when one is not given.
func New(model, system string, window int) *Session {
	if window <= 0 {
		window = ContextWindow(model)
	}
	return &Session{
		System:     system,
		Window:     window,
		Reserve:    DefaultReserve,
		CompactAt:  DefaultCompactAt,
		KeepRecent: DefaultKeepRecent,
		Model:      model,
	}
}

// Messages is the history as the model should see it: the system prompt, then the
// summary of what was compacted, then the conversation itself.
func (s *Session) Messages() []llm.Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.messagesLocked()
}

// messagesLocked builds the history. The caller holds the lock.
func (s *Session) messagesLocked() []llm.Message {
	out := make([]llm.Message, 0, len(s.messages)+3)
	if s.System != "" {
		out = append(out, llm.Message{Role: "system", Content: s.System})
	}
	if s.summary != "" {
		out = append(out, llm.Message{Role: "system", Content: s.summaryNote()})
	}
	if s.pinned != "" && !s.pinShownLocked() {
		out = append(out, s.pinnedNote())
	}
	return append(out, s.messages...)
}

// Append adds a message to the conversation.
func (s *Session) Append(m llm.Message) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.messages = append(s.messages, m)
}

// BeginTurn appends the message a turn opens with: the person's request. A compaction in the
// middle of the turn keeps it verbatim (see Compact).
//
// What is said before the conversation (the recall, the pinned plan) is another one from here on, so
// the model's signed thinking of earlier turns no longer matches it and is not sent again.
func (s *Session) BeginTurn(m llm.Message) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.forgetThoughtsLocked()
	s.messages = append(s.messages, m)
	s.turnAt = len(s.messages)
}

// AppendAll adds several messages, which is what a turn produces.
func (s *Session) AppendAll(msgs ...llm.Message) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.messages = append(s.messages, msgs...)
}

// Len is how many messages the conversation holds, excluding the system prompt.
func (s *Session) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.messages)
}

// Compactions is how many times this session has compacted its context.
func (s *Session) Compactions() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.compactions
}

// Summary is the account carried forward from earlier compactions, empty when none.
func (s *Session) Summary() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.summary
}

// LastError is why the most recent compaction failed, if it did. The caller reports it
// rather than the session pretending the context is intact.
func (s *Session) LastError() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastErr
}

// Usable is the number of tokens available to the conversation: the window minus the
// reserve kept for the answer.
func (s *Session) Usable() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.usableLocked()
}

// usableLocked is Usable without the lock, for callers that already hold it.
func (s *Session) usableLocked() int {
	// The reserve is sized for an ordinary window. Taken whole from a small one (phi3's
	// 4096) it left nothing, and the session asked to compact before the first request, so
	// a small window keeps at most a quarter of itself back.
	usable := s.Window - min(s.Reserve, s.Window/4)
	if usable < 1 {
		// A window smaller than the reserve is a misconfiguration, and the honest answer
		// is a small but positive budget rather than a negative one that would make the
		// trigger arithmetic meaningless.
		return 1
	}
	return usable
}

// Window is the model's context length, and Used is the fraction of the usable budget in
// use. They are the two numbers a status bar needs; the formatted report lives in the
// interface, because how to write a figure is a presentation decision and the session has
// no business making it.
//
// Both are exposed as fields on the snapshot below rather than as extra methods, so a caller
// reads them in one lock-free step.
//
// Tokens is the estimated size of what the model would receive right now.
func (s *Session) Tokens() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	// messagesLocked, not Messages: Messages takes the same lock, and this is called from
	// Snapshot which already holds it. Go's mutex is not reentrant, so the obvious version
	// deadlocks the first time the interface asks for the token count.
	return EstimateTokens(s.messagesLocked())
}

// Used is the fraction of the usable window in use.
func (s *Session) Used() float64 { return float64(s.Tokens()) / float64(s.Usable()) }

// Snapshot is what a status bar needs: the window, the usage, and where compaction sits.
// It is a copy, so a caller can read it while a turn is appending to the conversation.
type Snapshot struct {
	Model      string
	Window     int
	Tokens     int
	Used       float64
	CompactAt  float64
	KeepRecent int
	Messages   int
	Folds      int
	Summary    string
}

// Snapshot returns the current figures. It is the only way a concurrent reader should look
// at a session: the fields above are rewritten by compaction, and reading them directly
// from another goroutine is a race.
func (s *Session) Snapshot() Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	tokens := EstimateTokens(s.messagesLocked())
	used := float64(tokens) / float64(s.usableLocked())
	return Snapshot{
		Model:      s.Model,
		Window:     s.Window,
		Tokens:     tokens,
		Used:       used,
		CompactAt:  s.CompactAt,
		KeepRecent: s.KeepRecent,
		Messages:   len(s.messages),
		Folds:      s.compactions,
		Summary:    s.summary,
	}
}

// NeedsCompaction reports whether the context has grown past the trigger.
func (s *Session) NeedsCompaction() bool {
	at := s.CompactAt
	if at <= 0 || at > 1 {
		at = DefaultCompactAt
	}
	return s.Used() >= at
}

// Compact frees room before the next request, without losing what it removes.
//
// The work is done in three steps, and the middle one is the whole point:
//
//  1. keep the tail verbatim — the user is still talking about it;
//  2. ask the model to summarise the rest, together with any summary already carried, so
//     the account is cumulative rather than a series of disconnected notes;
//  3. replace the removed messages with that summary, as its own message, and record the
//     fact so the interface can say what happened.
//
// Nothing is dropped without being summarised. If the summary cannot be produced — no
// summariser, a provider failure — the session reports the failure and leaves the history
// ALONE: an over-long context is a provider error the caller can act on, while a silently
// truncated one is a wrong answer nobody can trace.
//
// The summary is a model call that can take many seconds, and the turn keeps appending to the
// session meanwhile. So the part to summarise is copied under the lock, summarised without it,
// and only that prefix is replaced under the lock again: a message appended during the call
// stays, where replacing the whole history with the tail read before the call lost it.
func (s *Session) Compact(ctx context.Context) error {
	if !s.NeedsCompaction() {
		return nil
	}
	return s.fold(ctx)
}

// Overflowed compacts a conversation the provider refused as too long, whatever the figures say: the
// window of a model nobody has heard of is a guess, and what was refused is a better one.
func (s *Session) Overflowed(ctx context.Context) error {
	s.mu.Lock()
	s.Window = min(s.Window, EstimateTokens(s.messagesLocked()))
	s.mu.Unlock()
	return s.Fold(ctx)
}

// Fold compacts now, for a caller that has another way to make room when this one makes none
// (CutLongParts): it fails when only the request could be folded, because that one stays.
func (s *Session) Fold(ctx context.Context) error {
	s.mu.Lock()
	onlyRequest := s.turnAt == 1 && s.cutLocked() == 1
	s.mu.Unlock()
	if onlyRequest {
		return errors.New("only the request and the messages kept verbatim are left")
	}
	return s.fold(ctx)
}

// fold is the compaction itself (see Compact).
func (s *Session) fold(ctx context.Context) error {
	removed, carried, gen, sum, err := s.compactionInput()
	if err != nil {
		return err
	}
	summary, err := summarise(ctx, sum, carried, removed, s.Usable())

	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		s.lastErr = err
		return err
	}
	if s.compactions != gen {
		// Another compaction finished while this one was summarising: the prefix this one read
		// is already gone from the history, folded into that one's summary. Installing this
		// summary over it would drop the other's account, so this one is discarded instead.
		return nil
	}
	// Appends only extend the history, so its first len(removed) messages are still the ones
	// that were summarised. The rest is copied out so the removed prefix is not kept alive.
	s.summary = summary
	s.messages = append(s.keptRequest(len(removed)), s.messages[len(removed):]...)
	s.forgetThoughtsLocked()
	s.compactions++
	s.lastErr = nil
	return nil
}

// forgetThoughtsLocked clears the signed thinking of the history, for when what comes before it is
// about to change (see llm.Message.Signed). The caller holds the lock.
func (s *Session) forgetThoughtsLocked() {
	for i := range s.messages {
		s.messages[i].Signed = nil
	}
}

// keptRequest is what a compaction that folds the first n messages keeps in front of the rest:
// the current turn's request when it is among them, and nothing otherwise.
//
// Reported as the agent "forgetting what it was asked": a turn with a few rounds of tools grows
// past the verbatim tail on its own, and the request that opened it was folded into the summary,
// so the rounds after the compaction worked from a paraphrase. A summary is fine for earlier
// turns; the request being answered is kept word for word, as the user wrote it.
func (s *Session) keptRequest(n int) []llm.Message {
	if s.turnAt == 0 {
		return nil
	}
	if at := s.turnAt - 1; at >= n {
		s.turnAt -= n
		return nil
	}
	request := s.messages[s.turnAt-1]
	s.turnAt = 1
	return []llm.Message{request}
}

// SetSummariser replaces the summariser under the lock, so a compaction running on another
// goroutine reads either the old one or the new one. A nil one (or a nil pointer in the
// interface) is ignored: a caller that only wants the session, such as an edit of the pinned
// plan, left it without a summariser and every later compaction failed with ErrNoSummariser.
func (s *Session) SetSummariser(sum Summariser) {
	if isNil(sum) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Summariser = sum
}

// isNil says whether sum holds nothing, including a nil pointer of a concrete type.
func isNil(sum Summariser) bool {
	if sum == nil {
		return true
	}
	v := reflect.ValueOf(sum)
	return v.Kind() == reflect.Pointer && v.IsNil()
}

// compactionInput copies, under the lock, what a compaction summarises: the messages before the
// verbatim tail, the account already carried, the compaction count it was read at and the
// summariser to ask.
func (s *Session) compactionInput() ([]llm.Message, string, int, Summariser, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cut := s.cutLocked()
	if cut < 1 {
		// Nothing to summarise yet: the window is smaller than the tail that must stay
		// verbatim, which no amount of summarising can fix. Reporting it is better than
		// looping.
		return nil, "", 0, nil, fmt.Errorf(
			"the context is full but only %d messages are held, fewer than the %d kept verbatim",
			len(s.messages), s.keepLocked())
	}
	if s.Summariser == nil {
		s.lastErr = ErrNoSummariser
		return nil, "", 0, nil, s.lastErr
	}
	return append([]llm.Message(nil), s.messages[:cut]...), s.summary, s.compactions, s.Summariser, nil
}

// keepLocked is how many of the newest messages stay verbatim.
func (s *Session) keepLocked() int {
	if s.KeepRecent < 1 {
		return DefaultKeepRecent
	}
	return s.KeepRecent
}

// cutLocked is how many of the first messages a compaction folds, zero or less when there are none.
// A tool result whose assistant call is being removed goes too, or the remaining history would start
// with an orphan the provider rejects. When that would take every message, a round of more calls than
// the tail is long, that round is kept whole instead: its results are the ones the model has not read
// yet. The caller holds the lock.
func (s *Session) cutLocked() int {
	cut := len(s.messages) - s.keepLocked()
	if cut < 1 {
		return cut
	}
	isResult := func(m llm.Message) bool { return m.Role == "tool" }
	if on := slices.IndexFunc(s.messages[cut:], func(m llm.Message) bool { return !isResult(m) }); on >= 0 {
		return cut + on
	}
	for cut > 0 && isResult(s.messages[cut]) {
		cut--
	}
	if len(s.messages[cut].ToolCalls) == 0 {
		return len(s.messages) // results that answer no call
	}
	return cut
}

// CutLongParts is what is left when a compaction cannot make room: it cuts the middle out of every tool
// result, and every argument of a call, longer than limit bytes. It reports whether it cut any.
func (s *Session) CutLongParts(limit int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	before := EstimateTokens(s.messages)
	for i := range s.messages {
		m := &s.messages[i]
		if m.Role == "tool" {
			m.Content = cutMiddle(m.Content, limit)
		}
		// The calls are copied: the slice is the one the caller appended.
		m.ToolCalls = slices.Clone(m.ToolCalls)
		for j := range m.ToolCalls {
			m.ToolCalls[j].Function.Arguments = cutArguments(m.ToolCalls[j].Function, limit)
		}
	}
	s.forgetThoughtsLocked()
	return EstimateTokens(s.messages) < before
}

// cutArguments are the arguments of a call with every text in them cut to limit bytes. Short ones, and
// any that are not an object, stay as they are.
func cutArguments(call llm.FunctionCall, limit int) json.RawMessage {
	args := map[string]any{}
	if len(call.Arguments) <= limit || call.DecodeArguments(&args) != nil {
		return call.Arguments
	}
	for name, value := range args {
		if text, ok := value.(string); ok {
			args[name] = cutMiddle(text, limit)
		}
	}
	data, _ := json.Marshal(args)
	return data
}

// compactPrompt is what the summariser is asked. It is written as an instruction to a
// careful colleague rather than as "summarise this", because the value of the summary is
// entirely in what it preserves: the task, the decisions already made, and the facts
// discovered — the three things whose loss makes an agent repeat work or contradict
// itself.
const compactPrompt = `You are maintaining the working memory of an autonomous agent.

Below is part of a conversation that must be removed to free space in the context window.
Write a compact account that lets the agent continue the task without repeating work.

Preserve, in this order of importance:
1. What the user asked for, in their own terms, including constraints and corrections.
2. Decisions already taken and the reason for each, so they are not revisited.
3. Facts discovered from tools: file paths, command results, versions, counts, errors.
4. What was tried and failed, so it is not tried again.
5. What remains to be done.

THE ACTIVE PLAN: if the conversation holds a plan the user is following or approved, copy it
into a "Plan" section with every step and its state (done, in progress, pending) and any
change the user asked for. Never shorten it to "a plan was made". When the account carried from
earlier already has a Plan section, update it and keep it, do not drop it.

Omit: pleasantries, and tool output that carried no conclusion.
Write in the third person, as notes to be read before continuing. Be specific: names,
paths and numbers, never "some files" or "the version". Do not invent anything that is
not in the conversation.`

// maxToolText is how much of one tool result, or of one call's arguments, the summariser reads:
// the start and the end, with the middle cut. A file read or a test log of a megabyte went whole
// into the summary request, which overflowed the very window the compaction was freeing.
const maxToolText = 4 << 10

// minChunk is the fewest tokens a chunk of transcript is given, however small the window: below
// it the instruction alone fills the request, and chunking would only multiply the calls.
const minChunk = 2048

// summarise asks for the account. The messages being removed are handed over as a
// transcript, which is what the model can read without ambiguity. A request larger than usable
// tokens (the instruction, the account carried and the transcript) is split: the transcript is
// folded in chunks, each one into the account the chunk before it produced, so no request is
// larger than the window it is meant to relieve. An ordinary compaction fits in one.
//
// sum and carried are the summariser and the account already held, passed in rather than read:
// this runs without the lock.
func summarise(ctx context.Context, sum Summariser, carried string, removed []llm.Message, usable int) (string, error) {
	limit := max(usable-estimateText(compactPrompt)-estimateText(carried), minChunk)
	account := carried
	for _, chunk := range chunkTranscript(removed, limit) {
		out, err := summariseChunk(ctx, sum, account, chunk)
		if err != nil {
			return "", err
		}
		account = out
	}
	return account, nil
}

// chunkTranscript renders the messages and groups them, in order, into chunks of at most limit
// estimated tokens. A message larger than limit alone is a chunk of its own.
func chunkTranscript(removed []llm.Message, limit int) []string {
	var chunks []string
	var b strings.Builder
	size := 0
	for _, m := range removed {
		text := renderMessage(m)
		n := estimateText(text)
		if size > 0 && size+n > limit {
			chunks = append(chunks, b.String())
			b.Reset()
			size = 0
		}
		b.WriteString(text)
		size += n
	}
	return append(chunks, b.String())
}

// summariseChunk asks for the account of one chunk of transcript, folded into the account
// carried so far.
func summariseChunk(ctx context.Context, sum Summariser, carried, transcript string) (string, error) {
	var b strings.Builder
	if carried != "" {
		// The account already carried is compacted together with what is being removed,
		// so the summary stays a single document instead of a growing stack of them.
		b.WriteString("## Account carried from earlier\n\n")
		b.WriteString(carried)
		b.WriteString("\n\n")
	}
	b.WriteString("## Conversation to fold in\n\n")
	b.WriteString(transcript)

	req := []llm.Message{
		{Role: "system", Content: compactPrompt},
		{Role: "user", Content: b.String()},
	}
	out, err := sum.Complete(ctx, req)
	if err != nil {
		return "", fmt.Errorf("could not compact the context: %w", err)
	}
	out = strings.TrimSpace(out)
	if out == "" {
		// An empty summary would lose the history it was meant to preserve, so it is
		// treated as a failure rather than installed.
		return "", errors.New("the summariser returned nothing, so the context was left alone")
	}
	return out, nil
}

// cutMiddle keeps the first and last max/2 bytes of text, on rune boundaries, and says how much
// was cut between them.
func cutMiddle(text string, max int) string {
	if len(text) <= max {
		return text
	}
	head, tail := max/2, len(text)-max/2
	for head > 0 && !utf8.RuneStart(text[head]) {
		head--
	}
	for tail < len(text) && !utf8.RuneStart(text[tail]) {
		tail++
	}
	return fmt.Sprintf("%s\n[... %d bytes cut ...]\n%s", text[:head], tail-head, text[tail:])
}

// renderMessage writes one message as a transcript line. Tool calls and their results are
// rendered explicitly: they are where the discovered facts live, and a transcript that
// flattens them to their text loses the very thing being preserved.
func renderMessage(m llm.Message) string {
	var b strings.Builder
	switch m.Role {
	case "user":
		b.WriteString("user: ")
	case "assistant":
		b.WriteString("agent: ")
	case "tool":
		b.WriteString("tool result: ")
	default:
		b.WriteString(m.Role + ": ")
	}
	if text := strings.TrimSpace(m.Content); text != "" {
		if m.Role == "tool" {
			text = cutMiddle(text, maxToolText)
		}
		b.WriteString(text)
	}
	for _, call := range m.ToolCalls {
		args := cutMiddle(strings.TrimSpace(string(call.Function.Arguments)), maxToolText)
		fmt.Fprintf(&b, "\n  [called %s with %s]", call.Function.Name, args)
	}
	b.WriteString("\n\n")
	return b.String()
}

// summaryNote frames the carried account so the model treats it as established fact
// rather than as something the user just said.
func (s *Session) summaryNote() string {
	return "## Context carried from earlier in this session\n\n" +
		"The following is an account of the conversation that came before, kept because the " +
		"full exchanges no longer fit in the context window. Treat it as established: it " +
		"records what was asked, decided and discovered.\n\n" + s.summary
}
