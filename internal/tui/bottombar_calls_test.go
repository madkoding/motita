package tui

import (
	"testing"

	"github.com/madkoding/motita/internal/session"
)

// summaryCounter counts how often the footer asks for the conversation's figures.
type summaryCounter struct {
	*fakeRunner
	calls int
}

func (s *summaryCounter) ConversationSummary() session.Snapshot {
	s.calls++
	return s.fakeRunner.ConversationSummary()
}

// TestTheFooterAsksForTheFiguresOnce: a gateway client may answer ConversationSummary over the
// network, and fitting the footer to a narrow terminal used to ask again on every attempt (T2).
func TestTheFooterAsksForTheFiguresOnce(t *testing.T) {
	r := &summaryCounter{fakeRunner: &fakeRunner{cfg: configWithKey("k")}}
	tu := New(r)
	tu.Width, tu.Height = minWidth, 24
	_ = tu.bottomBar(minWidth)
	if r.calls != 1 {
		t.Errorf("one footer asked for the figures %d times, want 1", r.calls)
	}
}
