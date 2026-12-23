package tui

import "context"

// THE FIRST SCREEN'S LIST: the few things a new conversation starts with, which ↑ ↓ and Enter
// choose without typing their name.

// homeRows is each row's key or command, which is also what choosing it runs, and what it does.
func (t *TUI) homeRows() [][2]string {
	rows := [][2]string{{"Tab", t.nextModeAbout()}}
	if t.gatewaySessions() {
		rows = append(rows, [2]string{"/sessions", "go back to an earlier conversation"})
	}
	return append(rows,
		[2]string{"/models", "choose another model"},
		[2]string{"/config", "change provider, key or check"},
		[2]string{"/git", "connect GitHub, GitLab or a git server of your own"},
		[2]string{"?", "every command and key"},
	)
}

// nextModeAbout is what Tab switches to from this screen, and what that mode is for.
func (t *TUI) nextModeAbout() string {
	switch t.screen {
	case ScreenPlan:
		return "Auto mode: picks plan or task from what you write"
	case ScreenAuto:
		return "Task mode: makes changes and proves them"
	default:
		return "Plan mode: ask questions, nothing is changed"
	}
}

// onHome reports whether the first screen's list is what the arrows move through.
func (t *TUI) onHome() bool {
	conversation := t.screen == ScreenTask || t.screen == ScreenPlan || t.screen == ScreenAuto
	return t.charMode && conversation && len(t.messages) == 0 && t.draft == "" && t.plainInput()
}

// homeKey moves the first screen's highlight, and Esc takes it away. It reports whether it used
// the key. The page keys are left alone: on a list this short they mean the conversation.
func (t *TUI) homeKey(seq string) bool {
	if !t.onHome() || seq == keyEsc && t.home == 0 {
		return false
	}
	n := len(t.homeRows())
	switch {
	case seq == keyEsc:
		t.home = 0
	case seq == keyDown:
		t.home = t.home%n + 1
	case seq == keyUp:
		t.home = (max(t.home, 1)+n-2)%n + 1
	default:
		return false
	}
	t.drawFrame()
	return true
}

// runHome runs the highlighted row. The mode's row stays highlighted, so Enter goes on through the
// modes. It reports whether the user asked to quit.
func (t *TUI) runHome(ctx context.Context) bool {
	row := t.homeRows()[t.home-1][0]
	if row != "Tab" {
		t.home = 0
	}
	_, quit := t.handleTypedCommand(ctx, row)
	return quit
}
