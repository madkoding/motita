package app

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/madkoding/motita/internal/gateway"
	"github.com/madkoding/motita/internal/i18n"
	"github.com/madkoding/motita/internal/tui"
)

// WHICH CONVERSATION THE INTERFACE OPENS, AND WHAT IS LEFT WHEN ITS TERMINAL GOES AWAY.

// resumeCommand is what `motita --resume` with no id opens: the list of conversations.
const resumeCommand = "/resume"

// quietBeforeLeaving is how long a gateway that lost its terminal stays with nothing running and
// nobody asking. It is longer than the interval at which an idle interface asks for its sessions, so
// a person who came back is never left without it.
var quietBeforeLeaving = 2 * time.Minute

// WatchHangup reports the terminal going away: a dropped ssh connection, a closed window. stop ends
// the watch. A process started with nohup asked not to hear of it, and it is not told.
func WatchHangup() (gone <-chan os.Signal, stop func()) {
	ch := make(chan os.Signal, 1)
	if !signal.Ignored(syscall.SIGHUP) {
		signal.Notify(ch, syscall.SIGHUP)
	}
	return ch, func() { signal.Stop(ch) }
}

// runInterface runs the interface until the person leaves or the terminal goes away, which it tells
// apart by the code. On the way out it says how to come back to the conversation.
//
// The watch is not stopped: the shell passes on the hangup a second time as it ends, and the process
// may still have work to finish then.
func (op Options) runInterface(ctx context.Context, ui *tui.TUI) int {
	if op.WatchHangup != nil {
		ui.Hangup, _ = op.WatchHangup()
	}
	code := ui.Run(ctx)
	if s, ok := ui.Runner.(tui.SessionSwitcher); ok && code != tui.ExitHungUp && ui.Spoke() {
		fmt.Fprintln(op.Out, i18n.Tf(ui.Lang, "To go back to this conversation: motita --resume %s", s.CurrentSession()))
	}
	return code
}

// lastConversation is a client that knows which conversation was used last.
type lastConversation interface {
	LastConversation(ctx context.Context) (string, error)
}

// LastConversation is the conversation used last in any folder, "" when there is none. A merged one
// is read-only, so there is nothing to continue in it.
func (s sessionSwitcher) LastConversation(ctx context.Context) (string, error) {
	all, err := s.Client.ListSessions(ctx)
	var last gateway.SessionStatus
	for _, item := range all {
		if !item.Merged && item.LastUsed.After(last.LastUsed) {
			last = item
		}
	}
	return last.ID, err
}

// enter puts the interface on the conversation the command line asks for: the one it names, the last
// one, or the one of the folder it was launched in. It fails only for a name the gateway does not know.
func (op Options) enter(ctx context.Context, ui *tui.TUI, client tui.Runner, fl flags) error {
	if fl.session != "" {
		if err := checkSession(client, fl.session); err != nil {
			return err
		}
		op.attach(ui, fl.session)
		return nil
	}
	if fl.resume {
		ui.Start = resumeCommand
	}
	if resumed := op.openHere(ctx, ui, client); !resumed && fl.last {
		op.continueLast(ctx, ui, client)
	}
	return nil
}

// continueLast goes on with the conversation used last, wherever it works.
func (op Options) continueLast(ctx context.Context, ui *tui.TUI, client tui.Runner) {
	known, ok := client.(lastConversation)
	if !ok {
		return
	}
	id, err := known.LastConversation(ctx)
	switch {
	case err != nil:
		addNotice(ui, err.Error())
	case id == "":
		addNotice(ui, i18n.T(ui.Lang, "There is no earlier conversation to continue: this is a new one."))
	default:
		// Where the terminal is does not matter any more: the conversation has its own folder.
		ui.Notice = ""
		op.attach(ui, id)
	}
}

// attach enters a conversation and draws it. BaseCtx and not the interface's context, as in
// runClient: a turn it follows outlives the interface.
func (op Options) attach(ui *tui.TUI, id string) {
	if err := ui.AttachTo(op.BaseCtx, id); err != nil {
		addNotice(ui, err.Error())
	}
}
