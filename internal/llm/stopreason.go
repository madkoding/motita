package llm

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// StopReason is why a model stopped, in one vocabulary for every provider. A reply that ended because
// it was finished and one that was cut or refused look the same without it.
type StopReason string

const (
	// StopEnd is a finished answer.
	StopEnd StopReason = "stop"
	// StopTools is a reply that waits for the results of its calls.
	StopTools StopReason = "tool_calls"
	// StopLength is a reply cut by the output limit. Its last call may be incomplete even when its
	// arguments read well.
	StopLength StopReason = "length"
	// StopRefused is a request the model or the provider would not answer.
	StopRefused StopReason = "content_filter"
)

// stopReasons maps what each provider says, in lower case. A reason that is not here is kept as the
// provider wrote it.
var stopReasons = map[string]StopReason{
	"": StopEnd, "stop": StopEnd, "end_turn": StopEnd, "stop_sequence": StopEnd,
	"tool_calls": StopTools, "tool_use": StopTools, "function_call": StopTools,
	"length": StopLength, "max_tokens": StopLength, "max_output_tokens": StopLength,
	"model_context_window_exceeded": StopLength,
	"content_filter":                StopRefused, "refusal": StopRefused, "safety": StopRefused, "recitation": StopRefused,
	"blocklist": StopRefused, "prohibited_content": StopRefused, "spii": StopRefused,
}

// ContinueNote asks for the rest of an answer the output limit cut.
const ContinueNote = "Your answer was cut by the output limit. Continue exactly where it stopped, without " +
	"repeating any of it and without an introduction."

// errCutCall is what a call cut by the output limit is answered with.
var errCutCall = errors.New("the call was cut by the output limit, so it was not run: " +
	"make it again in smaller pieces (a long file in several edits)")

// stopped is r with the reason its provider gave for ending it. A finished reply with calls waits for
// them, whatever the provider called it; the last call of a reply that was cut may be half of what the
// model meant, even when its arguments read well, so it is marked and cannot be decoded.
func (r Reply) stopped(raw string) Reply {
	reason, known := stopReasons[strings.ToLower(raw)]
	if !known {
		reason = StopReason(raw)
	}
	if n := len(r.Calls); n > 0 {
		r.Calls[n-1].Function.cut = reason == StopLength
		if reason == StopEnd {
			reason = StopTools
		}
	}
	r.FinishReason = reason
	return r
}

// Empty reports a reply with nothing in it: no words and no calls.
func (r Reply) Empty() bool { return strings.TrimSpace(r.Content) == "" && len(r.Calls) == 0 }

// sentence is an error whose text is one of the sentences of friendly.go, so it can be translated
// wherever it ends up.
type sentence string

func (s sentence) Error() string { return string(s) }

const (
	// errNoRoom marks a reply that spent the whole output limit before it said anything, which is
	// what a model that thinks does when the limit is small. Asking again unchanged ends the same way.
	errNoRoom = sentence(msgNoRoom)
	// ErrRefused marks a request the model or the provider would not answer.
	ErrRefused = sentence(msgRefused)
	// ErrCut marks a stream that closed before the provider said the reply was over.
	ErrCut = sentence(msgCut)
)

// Refusal is the error of a refused reply, with the provider's explanation when it gave one.
func (r Reply) refusal() error {
	if r.Refusal == "" {
		return fatalError{ErrRefused}
	}
	return fatalError{fmt.Errorf("%w (%s)", ErrRefused, oneLine(r.Refusal, 300))}
}

// Failure is why a reply cannot be used, or nil: a refusal, or an output limit spent with nothing
// said. An empty reply for any other reason is the caller's to judge.
func (r Reply) Failure() error {
	switch {
	case r.FinishReason == StopRefused:
		return r.refusal()
	case r.FinishReason == StopLength && r.Empty():
		return fatalError{errNoRoom}
	default:
		return nil
	}
}

// moreOutputKey is how many times the output limit of a call was raised.
type moreOutputKey struct{}

// WithMoreOutput makes the calls of ctx ask for a larger output limit, four times as much for each of
// times, up to maxBudgetTokens and to what the model allows.
func WithMoreOutput(ctx context.Context, times int) context.Context {
	return context.WithValue(ctx, moreOutputKey{}, raises(ctx)+times)
}

func raises(ctx context.Context) int {
	n, _ := ctx.Value(moreOutputKey{}).(int)
	return n
}

// giveRoom raises the output limit of body as many times as ctx asks for.
func (c *Client) giveRoom(ctx context.Context, body map[string]any) {
	for range raises(ctx) {
		raiseBudget(body, int(c.outputCap.Load()))
	}
}

// maxRaises bounds how many times one call is asked again with a larger output limit.
const maxRaises = 2

// roomier is ctx with a larger output limit when err is a reply that ran out of it before saying
// anything, and whether the call is worth asking again that way.
func (c *Client) roomier(ctx context.Context, err error) (context.Context, bool) {
	if !errors.Is(err, errNoRoom) || raises(ctx) >= maxRaises {
		return ctx, false
	}
	c.log.Warn("the answer was cut off before any text; asking again with a larger output limit")
	return WithMoreOutput(ctx, 1), true
}
