package tui

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/madkoding/motita/internal/gitforge"
	"github.com/madkoding/motita/internal/i18n"
	"github.com/madkoding/motita/internal/localmodel"
)

// What each command opens when it is given no argument and the keys are read one at a time: the
// list of what it can do or be set to. With an argument, or without character mode, the commands
// answer as text (see commandActions).

// modelLister is a runner that can name the models of the provider in use.
type modelLister interface {
	ListModels(ctx context.Context) ([]string, error)
}

// reasoningLevels are the levels /reasoning takes, with what each is for.
var reasoningLevels = [][2]string{
	{"off", "answers at once, without thinking first"},
	{"low", "quick changes and simple questions"},
	{"medium", "a balance of speed and care"},
	{"high", "hard problems: slower, and spends more tokens"},
}

// currentReasoning is the level in use.
func (t *TUI) currentReasoning() string {
	r := t.Runner.Config().LLM.Reasoning
	if !r.Enabled && r.Level == "" {
		return "off"
	}
	return strings.ToLower(r.Level)
}

func (t *TUI) reasoningMenu() {
	current := t.currentReasoning()
	m := &menuState{title: t.tr("How hard should the model think?")}
	for _, l := range reasoningLevels {
		level := l[0]
		m.items = append(m.items, menuItem{label: level, note: t.tr(l[1]), current: level == current,
			run: func(t *TUI, _ context.Context) { t.setReasoning(level) }})
	}
	// Not a level, so its state is in its note: the row the list opens on is the level in use.
	on := t.Runner.Config().Agent.Ultracode
	m.items = append(m.items, menuItem{label: "ultracode", note: t.tr(ultracodeNote(on)),
		run: func(t *TUI, _ context.Context) { t.setUltracode(!on) }})
	t.openMenu(m)
}

func (t *TUI) languageMenu() {
	current := i18n.Auto
	if lr, ok := t.Runner.(languageRunner); ok {
		if s := strings.ToLower(strings.TrimSpace(lr.UILanguage())); s != "" {
			current = s
		}
	}
	m := &menuState{title: t.tr("Which language should the interface use?")}
	for _, l := range [][2]string{
		{i18n.Auto, t.tr("the same as this terminal")}, {string(i18n.EN), "English"},
		{string(i18n.ES), "Español"}, // spanish-fixture: the language's own name
	} {
		setting := l[0]
		m.items = append(m.items, menuItem{label: setting, note: l[1], current: setting == current,
			run: func(t *TUI, _ context.Context) { t.runLanguage(setting) }})
	}
	t.openMenu(m)
}

// modelsMenu opens at once and fills when the provider answers: its catalogue can take seconds.
func (t *TUI) modelsMenu(ctx context.Context, lister modelLister) {
	model := t.Runner.Config().LLM.Model
	more := []menuItem{
		{label: t.tr("Check the connection"), note: t.tr("the provider, its address, your key and what it publishes"),
			run: func(t *TUI, ctx context.Context) { t.runModels(ctx) }},
		{label: t.tr("Use another provider"), note: t.tr("run the setup again: provider, key, model, check"),
			run: func(t *TUI, ctx context.Context) { t.configCommand(ctx) }},
	}
	m := &menuState{
		title: t.trf("Which model of %s?", providerName(t.Runner.Config().LLM.Provider)),
		items: append([]menuItem{{label: t.tr("asking the provider for its catalogue...")}}, more...),
		typed: func(text string) menuItem {
			return menuItem{label: text, note: t.tr("not in the list: use it as typed"),
				run: func(t *TUI, _ context.Context) { t.setModel(text) }}
		},
	}
	t.openMenu(m)
	t.offLoop(func() func() {
		c, cancel := context.WithTimeout(ctx, modelsTimeout)
		defer cancel()
		names, err := lister.ListModels(c)
		return func() { t.refillMenu(m, append(t.modelItems(names, model, err), more...)) }
	})
}

// modelItems is one row per model, the one in use first in line whether or not it is published.
func (t *TUI) modelItems(names []string, model string, err error) []menuItem {
	var items []menuItem
	listed := false
	for _, name := range names {
		listed = listed || name == model
		it := menuItem{label: name, current: name == model,
			run: func(t *TUI, _ context.Context) { t.setModel(name) }}
		if it.current {
			it.note = t.tr("in use now")
		}
		items = append(items, it)
	}
	if !listed && model != "" {
		items = append([]menuItem{{label: model, note: t.tr("in use now"), current: true,
			run: func(t *TUI, _ context.Context) { t.setModel(model) }}}, items...)
	}
	if err != nil {
		items = append(items, menuItem{label: t.tr("The list could not be read"), note: err.Error()})
	}
	return items
}

// sessionsMenu lists the conversations, the most recent first, with a new one at the top.
func (t *TUI) sessionsMenu(ctx context.Context) {
	all, current, err := t.sessionList(ctx)
	if err != nil {
		t.addMessage(AuthorSystem, err.Error())
		return
	}
	m := &menuState{title: t.tr("Go to which conversation?")}
	now := time.Now()
	for _, s := range all {
		id := s.ID
		label, note := id, strings.TrimSpace(t.sessionDetail(s, now))
		if s.Title != "" {
			label, note = s.Title, note+"  "+id
		}
		m.items = append(m.items, menuItem{label: label, note: note,
			current: id == current, run: func(t *TUI, ctx context.Context) {
				if id != current {
					t.attachCommand(ctx, id)
				}
			}})
	}
	m.items = append(m.items, menuItem{label: t.tr("New conversation"), note: t.tr("start a fresh conversation"),
		command: "/new"})
	t.openMenu(m)
}

// resumeCommand is /resume: the conversation with that id or, with none, the list to choose from. The
// highlight starts on the most recent of the others, because going to the one on screen is no move.
func (t *TUI) resumeCommand(ctx context.Context, id string) {
	if id != "" {
		t.attachCommand(ctx, id)
		return
	}
	if !t.charMode {
		t.printSessions(ctx)
		return
	}
	t.sessionsMenu(ctx)
	if m := t.menu; m != nil {
		m.sel = slices.IndexFunc(m.items, func(it menuItem) bool { return !it.current })
		t.drawFrame()
	}
}

// gitMenu lists the hosts. One that is not connected connects; one that is opens what can be done
// with it.
func (t *TUI) gitMenu(ctx context.Context) {
	m := &menuState{title: t.tr("Your git hosts")}
	for _, a := range t.forge().MachineAccounts(ctx) {
		svc := a.Service
		if !a.Connected {
			note := t.tr("not connected: Enter signs in")
			if a.Machine {
				note = t.tr("using this computer's git login: Enter signs in with another")
			}
			m.items = append(m.items, menuItem{label: svc.Name, note: note,
				run: func(t *TUI, ctx context.Context) { t.gitConnect(ctx, svc.ID) }})
			continue
		}
		m.items = append(m.items, menuItem{label: svc.Name, note: t.trf("connected as %s", a.Username), current: true,
			run: func(t *TUI, _ context.Context) { t.gitHostMenu(svc) }})
	}
	m.items = append(m.items, menuItem{label: t.tr("A server of your own"),
		note: t.tr("type its address, like git.example.com"),
		run:  func(t *TUI, _ context.Context) { t.prefill("/git connect ") }})
	t.openMenu(m)
	// The highlight starts on the first host, not on a connected one: the dots say which those are.
	m.sel = 0
	t.drawFrame()
}

func (t *TUI) gitHostMenu(svc gitforge.Service) {
	t.openMenu(&menuState{title: svc.Name, items: []menuItem{
		{label: t.tr("See your repositories"), run: func(t *TUI, ctx context.Context) { t.gitRepos(ctx, "") }},
		{label: t.tr("Sign in again"), note: t.tr("with another account, or when the login expired"),
			run: func(t *TUI, ctx context.Context) { t.gitConnect(ctx, svc.ID) }},
		{label: t.tr("Disconnect"), note: t.tr("motita forgets this login"),
			run: func(t *TUI, _ context.Context) {
				t.sureMenu(t.trf("Disconnect %s?", svc.Name), t.tr("Yes, disconnect it"),
					func(t *TUI, _ context.Context) { t.gitDisconnect(svc.ID) })
			}},
	}})
}

// sureMenu asks before something that is not easily undone. No is first, so an Enter too many
// changes nothing.
func (t *TUI) sureMenu(question, yes string, run func(t *TUI, ctx context.Context)) {
	t.openMenu(&menuState{title: question, items: []menuItem{
		{label: t.tr("No, leave it as it is"), run: func(*TUI, context.Context) {}},
		{label: yes, run: run},
	}})
}

// localMenu shows the local model's state with only the steps that make sense in it.
func (t *TUI) localMenu(ctx context.Context, lm localModelRunner) {
	st, err := lm.LocalModel(ctx, "")
	if err != nil {
		t.addMessage(AuthorSystem, t.trf("local: %s", err.Error()))
		return
	}
	step := func(label, note, action string) menuItem {
		return menuItem{label: t.tr(label), note: note,
			run: func(t *TUI, ctx context.Context) { t.runLocal(ctx, action) }}
	}
	items := []menuItem{step("See its state", "", "status")}
	installed := st.ModelPresent && st.RuntimePresent
	switch {
	case !st.Eligible:
		// Nothing can be done here: the report says why.
	case st.Task.Running:
		items = append(items, step("Stop the download", "", "cancel"))
	case !installed:
		items = append(items, step("Install it", t.trf("downloads %s", gigabytes(st.Size)), "install"))
	case st.Server.Running || st.Server.Starting:
		if st.Server.Running {
			items = append(items, menuItem{label: t.tr("Use it in this conversation"), note: st.ModelID,
				run: func(t *TUI, _ context.Context) { t.setModel(st.ModelID) }})
		}
		items = append(items, step("Stop it", t.tr("frees the GPU"), "stop"))
	default:
		items = append(items, step("Start it", "", "start"))
	}
	if installed && !st.Task.Running {
		items = append(items, menuItem{label: t.tr("Delete it"), note: t.trf("frees %s", gigabytes(localmodel.ModelSize)),
			run: func(t *TUI, _ context.Context) {
				t.sureMenu(t.tr("Delete the local model?"), t.tr("Yes, delete it"),
					func(t *TUI, ctx context.Context) { t.runLocal(ctx, "delete confirm") })
			}})
	}
	t.openMenu(&menuState{title: t.trf("Local model: %s", st.ModelName), items: items})
}

// artifactsMenu lists the files the agent saved, and what to do with the one chosen.
func (t *TUI) artifactsMenu(all []ArtifactInfo, b ArtifactBrowser) {
	m := &menuState{title: t.tr("Files the agent saved")}
	for _, a := range all {
		m.items = append(m.items, menuItem{label: a.Name, note: artifactNote(a),
			run: func(t *TUI, _ context.Context) {
				t.openMenu(&menuState{title: a.Name, items: []menuItem{
					{label: t.tr("Show it here"), run: func(t *TUI, ctx context.Context) { t.showArtifact(ctx, b, a.Name) }},
					{label: t.tr("Save it in this folder"), run: func(t *TUI, ctx context.Context) { t.saveArtifact(ctx, b, a.Name) }},
				}})
			}})
	}
	t.openMenu(m)
}

// helpMenu is the help as a list: a command runs with Enter, and a key only says what it does.
func (t *TUI) helpMenu() {
	m := &menuState{title: t.tr("Help: Enter runs the command")}
	for _, sec := range helpSections {
		m.items = append(m.items, menuItem{label: t.tr(sec[1]), heading: true})
		for _, c := range commands {
			if c.Group != sec[0] {
				continue
			}
			m.items = append(m.items, menuItem{label: t.commandLabel(c), note: t.tr(c.Help), command: c.Name})
		}
	}
	m.items = append(m.items, menuItem{label: t.tr("Keys (no Enter needed)"), heading: true})
	for _, k := range helpKeys {
		m.items = append(m.items, menuItem{label: k[0], note: t.tr(k[1])})
	}
	t.openMenu(m)
}

// needsText are the commands that do nothing without words of the person's: choosing one puts it
// in the input box and leaves the caret where the words go.
var needsText = map[string]bool{"/goal": true}

// chooseCommand does what a command chosen from a list means.
func (t *TUI) chooseCommand(ctx context.Context, name string) {
	if needsText[name] {
		t.prefill(name + " ")
		return
	}
	_, t.quitting = t.handleTypedCommand(ctx, name)
}

// setReasoning changes how hard the model thinks and says so.
func (t *TUI) setReasoning(level string) {
	t.Runner.SetReasoning(level)
	t.addMessage(AuthorSystem, t.trf("reasoning set to %s", level))
}

// setModel picks the model for this session, from the next turn on.
func (t *TUI) setModel(model string) {
	previous := t.Runner.Config().LLM.Model
	t.Runner.SetLLM("", model)
	t.addMessage(AuthorSystem, t.trf("model set to %s for this session", model))
	if warning := t.modelSwitchWarning(previous, model); warning != "" {
		t.addMessage(AuthorSystem, warning)
	}
}

// configCommand is /config. The setup is something done and finished, not a place to stay: the
// interface goes back to the mode it was in, so the next thing typed runs as it would have before.
func (t *TUI) configCommand(ctx context.Context) {
	back := t.screen
	if back == ScreenModels || back == ScreenConfig {
		back = ScreenTask
	}
	t.setScreen(ScreenConfig)
	t.runConfig(ctx)
	t.setScreen(back)
}
