package gateway

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"github.com/madkoding/motita/internal/agent"
	"github.com/madkoding/motita/internal/session"
)

// Event names on the run stream. They are constants because the client switches on them: a
// literal typed on both sides is a stream that stops being understood after one rename.
const (
	// EventProgress carries one progress line, verbatim from the agent.
	EventProgress = "progress"
	// EventApproval asks the client to confirm a consequential command. The run is BLOCKED
	// until the client answers on POST /v1/runs/approval.
	EventApproval = "approval"
	// EventDone carries the turn's result and the session figures that go with it.
	EventDone = "done"
	// EventError carries a failure that ended the run.
	//
	// A failure AFTER the first byte cannot be a status code - the 200 and the headers are
	// already on the wire - so it belongs here, where the client is reading.
	EventError = "error"
	// EventAttached opens a stream that joined a run already in flight.
	//
	// It comes FIRST, before the replay, and it carries what a client cannot learn from the
	// events themselves: the sequence range the log can still serve, whether anything was
	// evicted, and the approval that is pending RIGHT NOW. A client that reconnects while the
	// run is blocked on a question has to be told about it, or it waits forever for a run that
	// is waiting for it.
	EventAttached = "attached"
	// EventApprovalDenied reports that a question was asked and REFUSED without a human
	// answering, which is what a run with nobody at the keyboard does. It is a distinct
	// event rather than an EventError because the user's next move is different: nothing
	// broke, and the fix is either to run the task by hand or to configure unattended
	// execution.
	EventApprovalDenied = "approval_denied"
	// EventThinking is a SNAPSHOT of the model's reasoning while it is being written. It is
	// EPHEMERAL: it carries no sequence number (its id is 0), it is not kept in the run's log,
	// and a reader that reconnects is not given it again - each one replaces the one before,
	// and the phase's finished reasoning arrives as an ordinary progress line.
	EventThinking = "thinking"
	// EventAgents is a SNAPSHOT of the run's agents: the main one and every agent it started in
	// the background, each with its purpose, state, time and tokens. Like EventThinking it is
	// ephemeral - each one replaces the one before - and a client that (re)attaches gets the
	// latest in the preamble instead of a replay.
	EventAgents = "agents"
	// EventAnswer is a SNAPSHOT of the answer while it is being written, everything so far. Like
	// EventThinking it is ephemeral; the answer arrives whole in EventDone.
	EventAnswer = "answer"
	// EventNext is a SNAPSHOT of what the round about to run will do: the words of its actions, as a
	// JSON list in the text. Like EventThinking it is ephemeral; each action reports itself as an
	// ordinary progress line when it runs.
	EventNext = "next"
)

// progressEvent is one line of the agent's output.
type progressEvent struct {
	Text string `json:"text"`
}

// answerEvent is a piece of the answer being written. Without At it is the whole text so far;
// with it, the text to append to what the client holds, which is At UTF-16 units long (the
// length of a string in the page).
type answerEvent struct {
	Text string `json:"text"`
	At   *int   `json:"at,omitempty"`
}

// agentsEvent is the run's list of agents. The list is never null: an empty run is [].
type agentsEvent struct {
	Agents []agent.AgentInfo `json:"agents"`
}

// approvalEvent is a command waiting for a human answer.
type approvalEvent struct {
	// ID identifies this one question, so an answer cannot be replayed onto the next one.
	ID string `json:"id"`
	// Command is the line exactly as it would run. The user approves THIS text, so it is
	// never summarised on the way here.
	Command string `json:"command"`
	// Reason says why it is being asked about.
	Reason string `json:"reason"`
	// Rule names the policy rule, so a repeat complaint can be traced to a line of code.
	Rule string `json:"rule"`
}

// doneEvent ends a turn.
type doneEvent struct {
	Result  string           `json:"result"`
	Session session.Snapshot `json:"session"`
	// Changes is what the run changed, as pictures and a file summary. It is omitted when
	// the run changed nothing, so a plain answer costs nothing extra.
	Changes *changeReport `json:"changes,omitempty"`
	// Report is the answer as structure (status, changes, verification, risks, next steps), for
	// a front end that lays it out itself. Result stays the flat text every client can show; the
	// report is omitted when the turn produced none (a chat reply, a plan, a failure).
	Report *agent.Report `json:"report,omitempty"`
	// Artifacts are the files this run saved or changed for the person, so a client can offer
	// them without asking. Omitted when the run saved none.
	Artifacts []Artifact `json:"artifacts,omitempty"`
	// Questions are what the turn asked, when it stopped to ask: every question with its options
	// and its assumption, so a client can offer them as answers to pick instead of Result's text,
	// which carries only the first. Omitted when the turn asked nothing.
	Questions []agent.AskItem `json:"questions,omitempty"`
	// Timings is how the turn divided its time (model, commands, waiting for approval, checks),
	// for a client to show next to the answer. Omitted for a plan, which has none.
	Timings *agent.TurnTimings `json:"timings,omitempty"`
}

// approvalDeniedEvent is a command that was asked about and refused because there was
// nobody to ask.
type approvalDeniedEvent struct {
	Command string `json:"command"`
	Reason  string `json:"reason"`
	Rule    string `json:"rule"`
	// Error is the refusal text, which names the setting that changes the outcome.
	Error string `json:"error"`
}

// attachedEvent is the preamble of a stream that joined a run in flight.
//
// It is a SNAPSHOT and not a replay: the events after it are the run's own, and this says what
// state they are arriving into. Every field here answers a question the events cannot: where the
// log starts (so a client can tell it lost lines), what the newest sequence is (so it can tell it
// is current), whether a question is open (so it can answer it), and how the run ended if it
// already has (so it does not wait on a stream that will never produce anything).
type attachedEvent struct {
	RunID string `json:"run_id"`
	// FirstSeq is the oldest event the log still holds. A client that asked to resume from an
	// older one has lost events, and this is the number that says so.
	FirstSeq uint64 `json:"first_seq"`
	// LastSeq is the newest event in the log.
	LastSeq uint64 `json:"last_seq"`
	// Dropped is how many events were evicted before this client arrived. It is what turns
	// "there is a hole" into "there is a hole of this size".
	Dropped uint64 `json:"dropped"`
	// PendingApproval is the question waiting for an answer, if the run is blocked on one.
	//
	// Omitted when nothing is being asked, rather than sent as null: a client switching on the
	// field's presence should not have to also test for null.
	PendingApproval *approvalEvent `json:"pending_approval,omitempty"`
	// Outcome is empty while the run is in flight, and "done", "error" or "cancelled" after it
	// ends. A client that attaches to a finished run is TOLD, instead of waiting on a stream
	// that will never produce anything.
	Outcome string `json:"outcome,omitempty"`
	// Turn is the conversation turn (and checkpoint) this run belongs to, so a client that
	// joins mid-run knows where the steps it is about to receive go.
	Turn int `json:"turn"`
	// Agents is the latest snapshot of the run's agents, so a client that joins while agents run
	// in the background sees them at once instead of after the next change. Omitted when there is
	// none.
	Agents []agent.AgentInfo `json:"agents,omitempty"`
}

// startStream writes the headers a long-lived stream needs, and gets them on the wire before
// the first event so a client is not left guessing whether the request was even accepted.
//
// The initial comment line is deliberate: it is a valid server-sent event that carries no data,
// and it is what makes the headers arrive at a client that is waiting for its first byte.
func startStream(w http.ResponseWriter, rc *http.ResponseController) error {
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	// A proxy that buffers would hold the whole run until it ended, which turns a stream into a
	// hang. This asks it not to.
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	if _, err := io.WriteString(w, ": connected\n\n"); err != nil {
		return err
	}
	return rc.Flush()
}

// writeEvent frames one server-sent event and flushes it.
//
// The framing is a WIRE CONTRACT: exactly one data line per event, and the payload is JSON so
// it can never contain a raw newline (JSON escapes them). That invariant is what lets the
// client dispatch on the data line instead of buffering multi-line events, and it is asserted
// on both ends - see streamEvents in client.go.
//
// The `id:` line is what makes reconnection possible: SSE defines it so a client can remember
// where it got to and ask for the rest, and without it an interrupted stream has to be
// reconciled instead of resumed. It carries the SEQUENCE NUMBER from the run's log, so it means
// the same thing across connections - a client that saw id 42 reconnects and asks for what
// follows 42. A frame that is not part of the numbering (the preamble, a refusal) passes 0.
func writeEvent(w http.ResponseWriter, rc *http.ResponseController, seq uint64, event string, payload any) error {
	data, err := marshalEvent(payload)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", seq, event, data); err != nil {
		return err
	}
	return rc.Flush()
}

// writeRaw writes an event that came out of the log.
//
// The payload is written AS IT WAS STORED rather than re-encoded. Re-encoding would be a second
// encoding of the same value and the two could differ - a replay that is not byte-identical to
// the original is a replay a client can tell apart from the live stream, which breaks the one
// property reconnection is supposed to have: that the client cannot tell it was away.
func writeRaw(w http.ResponseWriter, rc *http.ResponseController, e loggedEvent) error {
	if _, err := fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", e.Seq, e.Event, e.Data); err != nil {
		return err
	}
	return rc.Flush()
}

// marshalEvent encodes one event payload.
//
// It is separate from the writing so the failure has a test. json.Marshal cannot fail for the
// structs this package emits, so a test drives it with a value that genuinely cannot be
// encoded (a channel). Keeping the branch reachable is the same rule the rest of the repository
// follows: an error path nothing can provoke is an error path that rots.
func marshalEvent(v any) ([]byte, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("could not encode the event: %w", err)
	}
	return data, nil
}
