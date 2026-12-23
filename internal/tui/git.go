package tui

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"

	"github.com/madkoding/motita/internal/config"
	"github.com/madkoding/motita/internal/gitforge"
)

// gitNudgeText is the one sentence shown when the interface opens on a computer whose git has no
// login or key of its own and no host is connected.
const gitNudgeText = "Git has no login or SSH key on this computer. /git connects GitHub, GitLab or Bitbucket so " +
	"motita can clone, push and open pull requests for you."

// gitReposPageLimit bounds how many repositories /git repos prints per host: it is a list to see
// what is reachable, not a browser, and a query narrows it.
const gitReposPageLimit = 30

// forge is the store of git logins: the injected one, or the real one on the auth directory.
func (t *TUI) forge() gitforge.Store {
	if t.gitStore != nil {
		return t.gitStore()
	}
	return gitforge.Store{Dir: config.AuthDir(), Machine: machineLogins}
}

// machineLogins finds the logins this computer's own git has; its answers are kept between uses.
var machineLogins = gitforge.NewMachine()

// gitReady reports whether git works here without motita's help. A variable, so a test does not
// depend on how the computer it runs on is set up.
var gitReady = func(ctx context.Context) bool {
	dir, _ := os.Getwd() // the folder motita was launched from; "" when it is gone
	return gitforge.MachineReady(ctx, dir, config.HomeDir())
}

// announceGit is the startup nudge. It reads local files only (no network), says nothing when any
// host is connected or the computer's own git is set up, and speaks once per interface.
//
// It is a line of the notice, not a message: a message would end the welcome screen, and with it
// the guide, the missing-key fix and any other notice the user opened the interface to.
func (t *TUI) announceGit(ctx context.Context) {
	if t.gitNudged {
		return
	}
	t.gitNudged = true
	for _, a := range t.forge().Accounts() {
		if a.Connected {
			return
		}
	}
	if gitReady(ctx) {
		return
	}
	nudge := t.tr(gitNudgeText)
	t.draw.Lock()
	if t.Notice != "" {
		nudge = t.Notice + "\n" + nudge
	}
	t.Notice = nudge
	t.draw.Unlock()
}

// runGit is /git: status, connect, disconnect and repos.
func (t *TUI) runGit(ctx context.Context, arg string) {
	fields := strings.Fields(arg)
	sub, rest := "status", ""
	if len(fields) > 0 {
		sub = strings.ToLower(fields[0])
		rest = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(arg), fields[0]))
	}
	switch sub {
	case "status", "list":
		t.gitStatus(ctx)
	case "connect", "login":
		t.gitConnect(ctx, rest)
	case "disconnect", "logout":
		t.gitDisconnect(rest)
	case "repos":
		t.gitRepos(ctx, rest)
	default:
		t.addMessage(AuthorSystem, t.tr("usage: /git [status | connect [host] [token] | disconnect <host> | repos [query]]"))
	}
}

// gitStatus lists every host and who the user is on it.
func (t *TUI) gitStatus(ctx context.Context) {
	var b strings.Builder
	accounts := t.forge().MachineAccounts(ctx)
	width := 0
	for _, a := range accounts {
		if n := len(a.Service.Name); n > width {
			width = n
		}
	}
	for _, a := range accounts {
		state := t.tr("not connected")
		if a.Connected {
			state = t.trf("connected as %s", a.Username)
		} else if a.Machine {
			state = t.tr("using this computer's git login")
		} else {
			// Neither: it says "not connected".
		}
		fmt.Fprintf(&b, "%-*s  %s\n", width, a.Service.Name, state)
	}
	b.WriteString("\n" + t.tr("motita uses this computer's git: its settings, logins and SSH keys.") + "\n")
	b.WriteString(t.tr("Connect a host only if git cannot sign in to it, or for another account.") + "\n")
	b.WriteString(t.tr("/git connect <host> signs in; your own server: /git connect git.example.com"))
	t.addPreformatted(AuthorSystem, b.String())
}

// gitHost resolves what the user typed into a service: an id or host of a known one
// ("github", "gitlab.com"), kind:host for a self-hosted server, or just the address of one, which is
// asked what it is when it is connected.
func (t *TUI) gitHost(arg string) (gitforge.Service, error) {
	st := t.forge()
	arg = strings.ToLower(strings.TrimSpace(arg))
	for _, svc := range st.All() {
		if arg == svc.ID || arg == svc.Address() || arg == strings.ToLower(svc.Name) {
			return svc, nil
		}
	}
	kind, host, ok := strings.Cut(arg, ":")
	switch kind {
	case "forgejo":
		kind = string(gitforge.KindGitea)
	case "github", "gitlab", "bitbucket", "gitea", "git":
	default:
		// No kind before the colon: the whole of it is an address, if it looks like one.
		kind, host, ok = string(gitforge.KindGit), arg, strings.ContainsAny(arg, ".:")
	}
	if ok {
		return gitforge.Custom(gitforge.Kind(kind), host, st.Env)
	}
	return gitforge.Service{}, fmt.Errorf("%s", t.trf(
		"unknown git host %q: use github, gitlab, bitbucket or the address of a server (git.example.com)", arg))
}

// gitDisconnect forgets a host's login.
func (t *TUI) gitDisconnect(arg string) {
	if strings.TrimSpace(arg) == "" {
		t.addMessage(AuthorSystem, t.tr("usage: /git disconnect <host>"))
		return
	}
	svc, err := t.gitHost(arg)
	if err != nil {
		t.addMessage(AuthorSystem, err.Error())
		return
	}
	st := t.forge()
	was := st.Connected(svc)
	if err := st.Remove(svc); err != nil {
		t.addMessage(AuthorSystem, t.trf("could not disconnect %s: %v", svc.Name, err))
		return
	}
	if !was {
		t.addMessage(AuthorSystem, t.trf("%s is not connected.", svc.Name))
		return
	}
	t.addMessage(AuthorSystem, t.trf("%s disconnected.", svc.Name))
}

// gitRepos lists the repositories the connected accounts can reach.
func (t *TUI) gitRepos(ctx context.Context, query string) {
	st := t.forge()
	var b strings.Builder
	n, connected := 0, 0
	for _, a := range st.MachineAccounts(ctx) {
		if !a.Connected && !a.Machine {
			continue
		}
		connected++
		if !a.Service.HasAPI() {
			fmt.Fprintf(&b, "%s (%s)\n  %s\n", a.Service.Name, a.Username,
				t.tr("this server cannot list its repositories: clone one by its address"))
			continue
		}
		t.writeRepos(ctx, &b, st, a, query, &n)
	}
	if connected == 0 {
		t.addMessage(AuthorSystem, t.tr("No git host is connected and this computer's git has no login for one. Type /git connect first."))
		return
	}
	t.addPreformatted(AuthorSystem, strings.TrimRight(b.String(), "\n"))
}

// writeRepos writes the repositories one connected account can reach, numbered on from *n.
func (t *TUI) writeRepos(ctx context.Context, b *strings.Builder, st gitforge.Store, a gitforge.Account,
	query string, n *int) {
	api, err := st.Open(ctx, a.Service)
	var repos []gitforge.Repo
	var more bool
	if err == nil {
		repos, more, err = api.ListRepos(ctx, query, 1)
	}
	fmt.Fprintf(b, "%s (%s)\n", a.Service.Name, a.Username)
	if err != nil {
		fmt.Fprintf(b, "  %s\n", t.trf("could not list the repositories: %v", err))
		return
	}
	if len(repos) == 0 {
		fmt.Fprintf(b, "  %s\n", t.tr("no repositories found"))
	}
	for i, r := range repos {
		if i == gitReposPageLimit {
			more = true
			break
		}
		*n++
		vis := ""
		if r.Private {
			vis = "  " + t.tr("private")
		}
		fmt.Fprintf(b, "  %2d. %s%s\n", *n, r.FullName, vis)
	}
	if more {
		fmt.Fprintf(b, "  %s\n", t.tr("… more: narrow the list with /git repos <query>"))
	}
}

// gitConnect signs in to a host, choosing the best way the host offers.
func (t *TUI) gitConnect(ctx context.Context, arg string) {
	var svc gitforge.Service
	var err error
	// "token" as the last word forces the token way, for a host whose one-click login is blocked.
	forceToken := false
	if f := strings.Fields(arg); len(f) > 0 && strings.EqualFold(f[len(f)-1], "token") {
		forceToken = true
		arg = strings.Join(f[:len(f)-1], " ")
	}
	if strings.TrimSpace(arg) == "" {
		var ok bool
		if svc, ok = t.gitPick(ctx); !ok {
			return
		}
	} else if svc, err = t.gitHost(arg); err != nil {
		t.addMessage(AuthorSystem, err.Error())
		return
	} else {
		// The host was named and found.
	}
	st := t.forge()
	method := svc.Methods()[0]
	if forceToken {
		method = gitforge.MethodToken
	} else if method == gitforge.MethodToken && !svc.HasAPI() {
		// There is no one-click login to speak of.
	} else if method == gitforge.MethodToken {
		t.addMessage(AuthorSystem, t.trf(
			"One-click login for %s needs %s_CLIENT_ID; connecting with a token instead.", svc.Name, svc.EnvPrefix))
	} else {
		// The host's one-click login is used.
	}
	var user string
	switch method {
	case gitforge.MethodDevice:
		user, err = t.gitDevice(ctx, st, svc)
	case gitforge.MethodCode:
		user, err = t.gitCode(ctx, st, svc)
	default:
		user, err = t.gitToken(ctx, st, svc)
	}
	switch {
	case err == errGitCancelled:
		t.addMessage(AuthorSystem, t.tr("git connect cancelled: nothing was stored."))
	case err != nil:
		msg := t.trf("could not connect %s: %v", svc.Name, err)
		if method != gitforge.MethodToken {
			msg += "\n" + t.trf("You can connect with a token instead: /git connect %s token", svc.ID)
		}
		t.addMessage(AuthorSystem, msg)
	default:
		t.addMessage(AuthorSystem, t.trf("%s: connected as %s.", svc.Name, user))
	}
}

// errGitCancelled marks a login the user abandoned.
var errGitCancelled = fmt.Errorf("cancelled")

// gitPick shows the numbered list of hosts and reads the choice.
func (t *TUI) gitPick(ctx context.Context) (gitforge.Service, bool) {
	accounts := t.forge().Accounts()
	var b strings.Builder
	b.WriteString(t.tr("Connect to which git host?") + "\n")
	for i, a := range accounts {
		fmt.Fprintf(&b, "  %d) %s\n", i+1, a.Service.Name)
	}
	b.WriteString(t.tr("Type a number, a name or the address of your own server (git.example.com); Esc cancels."))
	t.addPreformatted(AuthorSystem, b.String())
	for {
		line, ok := t.gitLineIn(ctx, false)
		if !ok || line == "" {
			t.addMessage(AuthorSystem, t.tr("git connect cancelled: nothing was stored."))
			return gitforge.Service{}, false
		}
		if i, err := strconv.Atoi(line); err == nil && i >= 1 && i <= len(accounts) {
			return accounts[i-1].Service, true
		}
		svc, err := t.gitHost(line)
		if err == nil {
			return svc, true
		}
		t.addMessage(AuthorSystem, err.Error())
	}
}

// gitDevice runs the device grant: show the URL and the code, open the browser, wait.
func (t *TUI) gitDevice(ctx context.Context, st gitforge.Store, svc gitforge.Service) (string, error) {
	flow, err := st.StartDevice(ctx, svc)
	if err != nil {
		return "", err
	}
	t.addPreformatted(AuthorSystem, t.trf("To connect %s:\n  1. Open  %s\n  2. Enter the code  %s\n"+
		"Waiting for you to approve it in the browser... (Esc cancels)", svc.Name, flow.URL, flow.Code))
	t.openBrowser(flow.URL)
	return t.gitAwait(ctx, func(c context.Context, _ <-chan string) (string, error) { return flow.Wait(c) })
}

// gitCode runs the authorisation-code grant, which also accepts a pasted code or URL.
func (t *TUI) gitCode(ctx context.Context, st gitforge.Store, svc gitforge.Service) (string, error) {
	flow, err := st.StartCode(svc)
	if err != nil {
		return "", err
	}
	t.addPreformatted(AuthorSystem, t.trf("To connect %s, open this address and approve:\n  %s\n"+
		"Waiting for the browser... If it runs on another machine, paste here the address it ends on. "+
		"(Esc cancels)", svc.Name, flow.URL))
	t.openBrowser(flow.URL)
	user, err := t.gitAwait(ctx, flow.Wait)
	if err == errGitCancelled {
		flow.Cancel()
	}
	return user, err
}

// gitToken connects with a token typed in without echo.
func (t *TUI) gitToken(ctx context.Context, st gitforge.Store, svc gitforge.Service) (string, error) {
	username, question := "", ""
	switch {
	case !svc.HasAPI():
		question = t.trf("Your user name on %s:", svc.Name)
	case svc.Kind == gitforge.KindBitbucket:
		question = t.tr("Your Bitbucket account name:")
	default:
		// The token says whose it is.
	}
	if svc.HasAPI() {
		t.addPreformatted(AuthorSystem, t.trf("Create a token for motita at:\n  %s", svc.TokenURL))
		t.openBrowser(svc.TokenURL)
	}
	if question != "" {
		t.addMessage(AuthorSystem, question)
		var ok bool
		if username, ok = t.gitLineIn(ctx, false); !ok {
			return "", errGitCancelled
		}
	}
	if svc.HasAPI() {
		t.addMessage(AuthorSystem, t.tr("Paste the token (it is not shown); Esc cancels:"))
	} else {
		t.addMessage(AuthorSystem, t.tr("Your password or access token (it is not shown); Esc cancels:"))
	}
	token, ok := t.gitLineIn(ctx, true)
	if !ok {
		return "", errGitCancelled
	}
	svc = st.Recognize(ctx, svc, token)
	return st.ConnectToken(ctx, svc, token, username)
}

// gitResult is what a login's wait produced.
type gitResult struct {
	user string
	err  error
}

// gitAwait waits for a login while reading the keyboard: a pasted line goes to the flow, Esc (or
// a closed input) abandons it. The messages are written before and after, never while the reader
// runs, so the reader is the only thing painting.
func (t *TUI) gitAwait(ctx context.Context, wait func(context.Context, <-chan string) (string, error)) (string, error) {
	wctx, cancel := context.WithCancel(ctx)
	defer cancel()
	paste := make(chan string, 1)
	readerDone := make(chan struct{})
	go func() {
		defer close(readerDone)
		for {
			line, ok := t.gitLineIn(wctx, false)
			if !ok {
				return
			}
			select {
			case paste <- line:
			default:
			}
		}
	}()
	done := make(chan gitResult, 1)
	go func() {
		user, err := wait(wctx, paste)
		done <- gitResult{user, err}
	}()
	t.beginTurn()
	var res gitResult
	select {
	case res = <-done:
		cancel()
		<-readerDone
	case <-readerDone:
		cancel()
		<-done
		res = gitResult{err: errGitCancelled}
	}
	t.endTurn()
	if ctx.Err() != nil {
		return "", errGitCancelled
	}
	return res.user, res.err
}

// gitLineIn reads one line from the user inside a git flow. ok is false when the flow is
// abandoned: Esc, a cancelled context, or a closed input.
func (t *TUI) gitLineIn(ctx context.Context, secret bool) (string, bool) {
	if t.gitLine != nil {
		return t.gitLine(ctx, secret)
	}
	t.draw.Lock()
	t.prompting, t.maskInput = true, secret
	t.draw.Unlock()
	defer func() {
		t.draw.Lock()
		t.prompting, t.maskInput = false, false
		t.draw.Unlock()
	}()
	for {
		line, ok := t.readLine(ctx)
		if !ok || line == keyEsc {
			return "", false
		}
		// A key (arrow, Tab, control byte) is not an answer.
		if line != "" && line[0] < 0x20 {
			continue
		}
		return strings.TrimSpace(line), true
	}
}

// openBrowser makes a best effort to open url; the address is always printed too, so a failure
// is silent.
func (t *TUI) openBrowser(url string) {
	open := t.openURL
	if open == nil {
		open = openInBrowser
	}
	_ = open(url)
}

// startProcess starts a command without waiting for it; a variable so a test can stand in. The
// process is reaped in the background, so a finished browser opener is not left a zombie.
var startProcess = func(name string, args ...string) error {
	cmd := exec.Command(name, args...) // #nosec G204 -- name is the system's browser opener (xdg-open, open), fixed by the callers.
	if err := cmd.Start(); err != nil {
		return err
	}
	go reap(cmd)
	return nil
}

// reap waits for a started command so the system can release it.
func reap(cmd *exec.Cmd) { _ = cmd.Wait() }

// openCommand is the command that opens a URL on an operating system.
func openCommand(goos, url string) (string, []string) {
	switch goos {
	case "darwin":
		return "open", []string{url}
	case "windows":
		return "rundll32", []string{"url.dll,FileProtocolHandler", url}
	case "android":
		// Termux has no xdg-open; its own opener hands the URL to the Android browser.
		return "termux-open-url", []string{url}
	default:
		return "xdg-open", []string{url}
	}
}

// openInBrowser opens url in the user's browser. A machine without a display has no browser to
// open and the user follows the printed address.
func openInBrowser(url string) error {
	if os.Getenv("MOTITA_NO_BROWSER") != "" {
		return nil
	}
	name, args := openCommand(runtime.GOOS, url)
	return startProcess(name, args...)
}

// shownDraft is the draft as it is drawn: bullets while a secret is typed.
func (t *TUI) shownDraft() string {
	if t.maskInput {
		return strings.Repeat("•", len([]rune(t.draft)))
	}
	return t.draft
}
