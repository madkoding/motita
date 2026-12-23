package tui

import (
	"testing"

	"github.com/madkoding/motita/internal/session"
)

// summaryCounter counts how often the status row asks for the conversation's figures.
type summaryCounter struct {
	*fakeRunner
	calls int
}

func (s *summaryCounter) ConversationSummary() session.Snapshot {
	s.calls++
	return s.fakeRunner.ConversationSummary()
}

// TestTheStatusRowAsksForTheFiguresOnce: a gateway client may answer ConversationSummary over the
// network, and fitting the row to a narrow terminal used to ask again on every attempt (T2).
func TestTheStatusRowAsksForTheFiguresOnce(t *testing.T) {
	r := &summaryCounter{fakeRunner: &fakeRunner{cfg: configWithKey("k")}}
	tu := New(r)
	tu.Width, tu.Height = minWidth, 24
	_ = tu.statusRow(minWidth)
	if r.calls != 1 {
		t.Errorf("one row asked for the figures %d times, want 1", r.calls)
	}
}
