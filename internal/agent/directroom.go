package agent

import (
	"cmp"

	"github.com/madkoding/motita/internal/config"
	"github.com/madkoding/motita/internal/llm"
	"github.com/madkoding/motita/internal/session"
)

// THE ROOM A DIRECT RUN HAS. The conversation of a run used to be trimmed after every round, which
// changed what the provider had just cached, so each request paid for all of it again; and only outputs
// were trimmed, so a run that wrote big files still ended in a "context length" error with its work
// lost. Now it only grows, and near the model's limit the older rounds are folded, all at once, into an
// account of what they did. The request stays word for word.

// directWindow is the context window of a model nobody has heard of. The session's own floor for one
// (session.DefaultContextWindow) barely holds the instructions, and a wrong guess costs little here: a
// conversation the provider refuses as too long is folded then (see overflowed).
const directWindow = 128000

// directTalk is an empty conversation for a run, kept inside the window llm.session describes.
func (a *Agent) directTalk(system string) *session.Session {
	c := a.cfg.LLM
	window := cmp.Or(c.WindowOverride(), session.KnownWindow(c.Model), directWindow)
	s := session.New(c.Model, system, window)
	s.Reserve = cmp.Or(c.Session.Reserve, s.Reserve)
	s.CompactAt = cmp.Or(c.Session.CompactAt, s.CompactAt)
	s.KeepRecent = cmp.Or(c.Session.KeepRecent, s.KeepRecent)
	s.Summariser = a.engineOf(config.TaskSummary, "")
	return s
}

// makeRoom folds the older rounds when the conversation is close to the limit.
func (r *directRun) makeRoom() {
	if r.talk.NeedsCompaction() {
		r.folded(r.talk.Compact(r.ctx))
	}
}

// overflowed folds the older rounds of a conversation the provider refused as too long, and reports
// whether there is a shorter one to ask with.
func (r *directRun) overflowed(err error) bool {
	return llm.TooLong(err) && r.folded(r.talk.Overflowed(r.ctx))
}

// folded says how a compaction went. When it could not be done, the long outputs and arguments are cut
// instead; it reports whether the conversation is shorter in the end.
func (r *directRun) folded(err error) bool {
	if err == nil {
		r.a.report("the conversation was close to the model's limit: its older rounds were summarised")
		return true
	}
	r.a.log.Warn("the older rounds could not be summarised; cutting the long outputs instead", "error", err)
	return r.talk.CutLongParts(roundDetailOlder)
}
