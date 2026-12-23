package agent

import (
	"strings"
	"time"

	"github.com/madkoding/motita/internal/llm"
)

// WHAT A DIRECT RUN SHOWS WHILE THE MODEL ANSWERS. The phased loop always reported the model's
// reasoning; a direct run read it and said nothing, so whoever was watching saw a spinner until the
// first tool ran, and never why it ran. The reasoning is shown growing while it is written and kept
// as a thought once it is whole, and the words are shown where the answer goes.

// directLive reports one streamed reply as it is written. Its zero value reports nothing, which is
// what a run nobody watches gets.
type directLive struct {
	view *liveView
	said strings.Builder
	last time.Time
}

// watchReply is the live report of the reply about to be read.
func (a *Agent) watchReply() *directLive {
	if !a.streamThoughts || a.Progress == nil {
		return &directLive{}
	}
	return &directLive{view: &liveView{a: a}}
}

// take reads one piece of the reply.
func (l *directLive) take(chunk llm.StreamChunk) {
	if l.view == nil {
		return
	}
	switch chunk.Event {
	case llm.StreamThinking:
		l.view.add(chunk.Text, true)
	case llm.StreamText:
		l.said.WriteString(chunk.Text)
		if time.Since(l.last) >= liveInterval {
			l.last = time.Now()
			l.view.a.report("%s%s", AnswerPrefix, l.said.String())
		}
	default:
		// The rest of a reply is its tool calls, which report themselves when they run.
	}
}

// keepThought reports the reasoning of a reply that is whole. The words of one that goes on to use
// tools were not the answer, so the answer starts again after it.
func (a *Agent) keepThought(reply llm.Reply) {
	if thought := strings.TrimSpace(reply.Thinking); thought != "" {
		a.report("%s%s", ThinkingPrefix, thought)
	}
	if a.streamThoughts && reply.WantsTools() && reply.Content != "" {
		// The whole of them first: the last snapshot may have stopped short.
		a.report("%s%s", AnswerPrefix, reply.Content)
		a.report("%s", AnswerPrefix)
	}
}
