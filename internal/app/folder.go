package app

import (
	"context"
	"os"
	"strings"

	"github.com/madkoding/motita/internal/config"
	"github.com/madkoding/motita/internal/gateway"
	"github.com/madkoding/motita/internal/i18n"
	"github.com/madkoding/motita/internal/tui"
)

// The interface works in the folder it was launched from, like any other program of a terminal.
//
// agent.workspace_dir is not that folder: it is where a gateway keeps the sessions and projects
// that have none of their own. With -session the conversation keeps the folder it has, and with
// -connect the gateway may be on another machine, where this one's folders mean nothing.

// getwd is os.Getwd, as a variable for the folder that was removed under the shell.
var getwd = os.Getwd

// folderOpener is a client that can move to the conversation of a folder of this machine.
type folderOpener interface {
	OpenFolder(ctx context.Context, dir string) (resumed bool, err error)
	CurrentSession() string
}

// folderSwitcher is a sessionSwitcher that remembers the folder the interface was launched in, so
// /new opens its conversation there too.
type folderSwitcher struct {
	sessionSwitcher
	folder string
}

// OpenFolder moves this client to the conversation that works in dir, and reports whether it
// already had something in it.
func (s *folderSwitcher) OpenFolder(ctx context.Context, dir string) (bool, error) {
	opened, err := s.Client.OpenFolder(ctx, dir, false)
	if err != nil {
		return false, err
	}
	s.folder = dir
	return opened.Resumed, s.SwitchSession(ctx, opened.Session.ID)
}

// NewSession opens one more conversation, in the folder the interface was launched in when it
// works in one.
func (s *folderSwitcher) NewSession(ctx context.Context) (string, error) {
	if s.folder == "" {
		return s.sessionSwitcher.NewSession(ctx)
	}
	opened, err := s.Client.OpenFolder(ctx, s.folder, true)
	return opened.Session.ID, err
}

// openHere puts the interface on the conversation of the folder it was launched in, and draws it
// when there is one to go on with. A folder nothing can work in is said on the first screen, and
// the interface stays on the gateway's default conversation. It reports whether it went on with one.
func (op Options) openHere(ctx context.Context, ui *tui.TUI, client tui.Runner) bool {
	opener, ok := client.(folderOpener)
	if !ok {
		return false
	}
	dir, err := getwd()
	if err != nil {
		notHere(ui, "this folder", err.Error())
		return false
	}
	resumed, err := opener.OpenFolder(ctx, dir)
	if err != nil {
		notHere(ui, dir, err.Error())
		addNotice(ui, i18n.T(ui.Lang, "/resume goes back to an earlier one."))
		return false
	}
	if resumed {
		op.attach(ui, opener.CurrentSession())
	}
	return resumed
}

// workHere is openHere for the interface with no gateway: its own runner moves to the folder.
func workHere(ui *tui.TUI, runner *tui.AppRunner, cfg config.Config) {
	dir, err := getwd()
	if err != nil {
		notHere(ui, "this folder", err.Error())
		return
	}
	work, problem := gateway.WorkFolder(cfg.Agent.WorkspaceDir, dir)
	if problem != "" {
		notHere(ui, dir, problem)
		return
	}
	runner.SetWorkspace(work)
}

// notHere says on the first screen that the conversation does not work where it was launched.
func notHere(ui *tui.TUI, dir, why string) {
	addNotice(ui, i18n.Tf(ui.Lang, "Not working in %s: %s. This conversation uses motita's own workspace instead.",
		i18n.T(ui.Lang, dir), i18n.T(ui.Lang, why)))
}

// addNotice adds to what the interface says first.
func addNotice(ui *tui.TUI, text string) {
	ui.Notice = strings.TrimSpace(ui.Notice + " " + text)
}
