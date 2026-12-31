package tui

import "context"

// THE TERMINAL GOES AWAY.
//
// An ssh connection that drops, or a window that is closed, takes the terminal and not the work:
// nobody asked the agent to stop. The interface lets go of the turn it was showing, exactly as when
// it moves to another conversation, and says so to its caller with ExitHungUp.

// terminalGone reports whether the input ended because the terminal did. The signal says it, and so
// does a terminal that no longer answers: the read fails and the signal arrives at about the same
// time, in either order. An input that ends with its terminal in place is a script's, or a person
// leaving.
func (t *TUI) terminalGone() bool {
	select {
	case <-t.Hangup:
		t.hungUp = true
	default:
	}
	return t.hungUp || t.termMode.gone()
}

// leaveHungUp lets go of the turn in flight. Behind a gateway it goes on there, and a question it
// asked stays open for whoever comes back; without one it was this process's own and ends with it.
func (t *TUI) leaveHungUp(ctx context.Context) {
	if t.gatewaySessions() {
		t.detachRun()
		return
	}
	t.leaveTurn(ctx)
}

// Spoke reports whether the person said something in the conversation on screen, so there is one to
// come back to.
func (t *TUI) Spoke() bool {
	t.draw.Lock()
	defer t.draw.Unlock()
	for _, m := range t.messages {
		if m.Author == AuthorUser {
			return true
		}
	}
	return false
}
