package tui

import (
	"context"
	"strings"

	"github.com/madkoding/motita/internal/agent"
)

// Ultracode in the terminal: a setting of the session, or one task's. What it does is in
// internal/agent (ultracode.go).

// ultracodeNote is what the list of levels says of ultracode.
func ultracodeNote(on bool) string {
	if on {
		return "on: background agents share the work and review it. Choose it to turn it off"
	}
	return "background agents share the work and review it: slower, and spends many more tokens"
}

// ultracodeCommand is /ultracode: on or off for this session, the other one without an argument, and
// anything else is a task to run with it.
func (t *TUI) ultracodeCommand(ctx context.Context, arg string) {
	arg = strings.TrimSpace(arg)
	switch strings.ToLower(arg) {
	case "on":
		t.setUltracode(true)
	case "off":
		t.setUltracode(false)
	case "":
		t.setUltracode(!t.Runner.Config().Agent.Ultracode)
	default:
		if t.screen == ScreenPlan {
			// Plan mode changes nothing, and what this asks for is work.
			t.setScreen(ScreenTask)
		}
		t.send(ctx, agent.UltracodeCommand+" "+arg)
	}
}

// setUltracode turns ultracode on or off for this session, and says what it costs.
func (t *TUI) setUltracode(on bool) {
	t.Runner.SetUltracode(on)
	if !on {
		t.addMessage(AuthorSystem, t.tr("ultracode is off: tasks run as usual."))
		return
	}
	t.addMessage(AuthorSystem, t.tr("ultracode is on for this session: background agents share each task and other agents "+
		"review the result before it is done. It is slower and uses many more tokens. /ultracode off turns it off."))
	if t.Runner.Config().Agent.MaxParallel <= 0 {
		t.addMessage(AuthorSystem, t.tr("agent.max_parallel is 0, so no agent can start and tasks run as usual until it is raised."))
	}
}
