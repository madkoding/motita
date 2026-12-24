package tui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/madkoding/motita/internal/agent"
	"github.com/madkoding/motita/internal/i18n"
	"github.com/madkoding/motita/internal/llm"
	"github.com/madkoding/motita/internal/localmodel"
	"github.com/madkoding/motita/internal/logx"
)

// The keys the lists are moved with.
const (
	enter = "\r"
	bsp   = "\x7f"
)

// press types keys into the interface the way its loop reads them, and reports whether they left it.
func press(tu *TUI, keys string) bool {
	ctx := context.Background()
	tu.charMode, tu.In = true, strings.NewReader(keys)
	tu.reader, tu.inbox, tu.reading = nil, nil, false
	for {
		line, ok := tu.readLine(ctx)
		if !ok {
			return false
		}
		if tu.dispatchLine(ctx, line) {
			return true
		}
	}
}

// screenOf is the frame as it is read, without colours.
func screenOf(tu *TUI) string {
	lines, _ := tu.layout(tu.Width, tu.Height)
	return stripANSI(strings.Join(lines, "\n"))
}

// chosen is the label of the row the open menu highlights.
func chosen(t *testing.T, tu *TUI) string {
	t.Helper()
	if tu.menu == nil {
		t.Fatalf("no menu is open:\n%s", screenOf(tu))
	}
	return tu.menuRows()[tu.menu.sel].label
}

// wantMenu fails unless the menu highlights the row want.
func wantMenu(t *testing.T, tu *TUI, want string) {
	t.Helper()
	if got := chosen(t, tu); got != want {
		t.Errorf("highlighted %q, want %q", got, want)
	}
}

// listerRunner is a runner that can name the provider's models.
type listerRunner struct {
	*fakeRunner
	names []string
	err   error
	wait  chan struct{}
}

func (r *listerRunner) ListModels(context.Context) ([]string, error) {
	if r.wait != nil {
		<-r.wait
	}
	return r.names, r.err
}

func menuTUI(r Runner) *TUI {
	tu := newFakeTUI("", r)
	tu.Width, tu.Height = 100, 30
	return tu
}

func TestReasoningIsChosenFromAList(t *testing.T) {
	r := &fakeRunner{}
	r.SetReasoning("medium")
	tu := menuTUI(r)
	press(tu, "/reasoning"+enter)
	wantMenu(t, tu, "medium")
	if s := screenOf(tu); !strings.Contains(s, "How hard should the model think?") || !strings.Contains(s, "↑↓ move") {
		t.Errorf("the list is not on screen:\n%s", s)
	}
	press(tu, down+enter)
	if got := r.Config().LLM.Reasoning.Level; got != "high" || tu.menu != nil {
		t.Errorf("level %q, menu %v", got, tu.menu)
	}

	press(tu, "/reasoning low"+enter+"/reasoning extreme"+enter)
	if got := r.Config().LLM.Reasoning.Level; got != "low" || !strings.Contains(messagesOf(tu), `unknown level "extreme"`) {
		t.Errorf("level %q, messages %q", got, messagesOf(tu))
	}

	r.SetReasoning("off")
	r.cfg.LLM.Reasoning.Level = ""
	press(tu, "/reasoning"+enter)
	wantMenu(t, tu, "off")

	// Where whole lines are read there is no list to move through: the next level is taken.
	tu.menu, tu.charMode = nil, false
	tu.reasoningCommand("")
	if tu.menu != nil {
		t.Error("a list nobody can move through was opened")
	}
}

const (
	up   = keyUp
	down = keyDown
)

func TestTheKeysOfAMenu(t *testing.T) {
	names := make([]string, 40)
	for i := range names {
		names[i] = "model-" + string(rune('a'+i/10)) + string(rune('0'+i%10))
	}
	r := &listerRunner{fakeRunner: &fakeRunner{cfg: configWithKey("k"), cfgSet: true}, names: names}
	r.cfg.LLM.Model = "model-a0"
	tu := menuTUI(r)
	press(tu, "/models"+enter)
	wantMenu(t, tu, "model-a0")

	for _, step := range []struct{ keys, want string }{
		{up, "Use another provider"}, // wraps
		{keyHome, "model-a0"},
		{keyPgDn, "model-a8"},
		{keyPgUp, "model-a0"},
		{"\t", "model-a1"},
		{"\x04", "model-a9"}, // Ctrl+D
		{"\x15", "model-a1"}, // Ctrl+U
		{"\x06", "model-a1"}, // Ctrl+F has no use here
		{keyLeft, "model-a1"},
		{keyEnd, "Use another provider"},
	} {
		press(tu, step.keys)
		if got := chosen(t, tu); got != step.want {
			t.Errorf("%q: highlighted %q, want %q", step.keys, got, step.want)
		}
	}
	if s := screenOf(tu); !strings.Contains(s, "42 of 42") || !strings.Contains(s, "above · ↓ 0 below") {
		t.Errorf("the end of the list is not on screen:\n%s", s)
	}

	// Escape clears the filter first, then closes.
	press(tu, "b7"+keyEsc)
	if tu.menu == nil {
		t.Fatal("Escape closed the list with a filter typed")
	}
	press(tu, "B7"+enter) // whatever the case
	if got := r.Config().LLM.Model; got != "model-b7" {
		t.Errorf("model %q", got)
	}
	press(tu, "/models"+enter+keyEsc)
	if tu.menu != nil {
		t.Error("Escape did not close the list")
	}
}

func TestAModelThatIsNotListedCanBeTyped(t *testing.T) {
	r := &listerRunner{fakeRunner: &fakeRunner{cfg: configWithKey("k"), cfgSet: true}, err: errors.New("no route")}
	r.cfg.LLM.Model = "mine"
	tu := menuTUI(r)
	press(tu, "/models"+enter)
	wantMenu(t, tu, "mine")
	if s := screenOf(tu); !strings.Contains(s, "The list could not be read") || !strings.Contains(s, "no route") {
		t.Errorf("the failure is not said:\n%s", s)
	}
	press(tu, enter)
	if tu.menu != nil || r.Config().LLM.Model != "mine" {
		t.Error("the model in use must stay in use")
	}
	press(tu, "/models"+enter+"brand-new"+enter)
	if got := r.Config().LLM.Model; got != "brand-new" {
		t.Errorf("model %q", got)
	}
	tu.screen = ScreenPlan
	press(tu, "/models"+enter+"another prov"+enter)
	if !r.configCalled || tu.screen != ScreenPlan {
		t.Errorf("setup run %v, back on screen %v", r.configCalled, tu.screen)
	}
	tu.screen = ScreenModels
	press(tu, "/config"+enter)
	if tu.screen != ScreenTask {
		t.Errorf("after the setup the interface is on screen %v", tu.screen)
	}

	asked, answer := make(chan struct{}), make(chan struct{})
	r.modelsStarted, r.modelsBlock = asked, answer
	press(tu, "/models"+enter+"connection"+enter)
	<-asked // the report is a turn of its own
	close(answer)
	tu.leaveTurn(context.Background())
}

// A slow provider does not hold the interface: the list opens at once and fills later, unless it
// was closed meanwhile.
func TestTheModelsArriveLater(t *testing.T) {
	fastOffLoop(t)
	r := &listerRunner{fakeRunner: &fakeRunner{cfg: configWithKey("k"), cfgSet: true}, names: []string{"late"},
		wait: make(chan struct{})}
	r.cfg.LLM.Model = ""
	tu := menuTUI(r)
	press(tu, "/models"+enter+enter) // the row that says it is asking only informs
	if s := screenOf(tu); !strings.Contains(s, "asking the provider for its catalogue...") {
		t.Errorf("the wait is not said:\n%s", s)
	}
	close(r.wait)
	(<-tu.postBox())()
	wantMenu(t, tu, "late")

	m := tu.menu
	tu.menu = nil
	tu.refillMenu(m, nil)
	if tu.menu != nil {
		t.Error("a closed list came back")
	}
}

func TestTheLanguageIsChosenFromAList(t *testing.T) {
	r := &langRunner{fakeRunner: &fakeRunner{}, setting: "EN"}
	tu := menuTUI(r)
	press(tu, "/language"+enter)
	wantMenu(t, tu, "en")
	press(tu, down+enter)
	if r.setting != "es" || tu.Lang != i18n.ES {
		t.Errorf("setting %q, language %q", r.setting, tu.Lang)
	}
	tu = menuTUI(&fakeRunner{})
	press(tu, "/language"+enter)
	wantMenu(t, tu, "auto")
}

func TestTheConversationsAreChosenFromAList(t *testing.T) {
	now := time.Now()
	r := &switcherRunner{fakeRunner: &fakeRunner{}, current: "one", sessions: []SessionInfo{
		{ID: "one", LastUsed: now}, {ID: "two", LastUsed: now.Add(-time.Hour)}},
		transcript: map[string][]Turn{"two": {{User: "hello again", Agent: "hi"}}}}
	tu := menuTUI(r)
	press(tu, "/sessions"+enter)
	wantMenu(t, tu, "one")
	press(tu, enter) // where the interface already is
	if r.current != "one" || tu.menu != nil {
		t.Errorf("current %q", r.current)
	}
	press(tu, "/attach"+enter+down+enter)
	if r.current != "two" || !strings.Contains(messagesOf(tu), "hello again") {
		t.Errorf("current %q, messages %q", r.current, messagesOf(tu))
	}

	// What was sent in that conversation comes back with Ctrl+P.
	tu.charMode = true
	tu.recall(1)
	if tu.draft != "hello again" {
		t.Errorf("recalled %q", tu.draft)
	}
	tu.draft = ""

	press(tu, "/sessions"+enter+keyEnd)
	wantMenu(t, tu, "New conversation")

	r.err = errors.New("gateway gone")
	tu.menu = nil
	press(tu, "/sessions"+enter)
	if tu.menu != nil || !strings.Contains(messagesOf(tu), "gateway gone") {
		t.Errorf("messages %q", messagesOf(tu))
	}
	tu.charMode = false
	tu.attachCommand(context.Background(), "")
	if !strings.Contains(messagesOf(tu), "usage: /attach") {
		t.Errorf("messages %q", messagesOf(tu))
	}
}

func TestTheGitHostsAreChosenFromAList(t *testing.T) {
	r := newGitRig(t, nil)
	r.tu.NoColor = true
	press(r.tu, "/git"+enter)
	wantMenu(t, r.tu, "GitHub")
	press(r.tu, enter)
	if !r.connected("github") {
		t.Fatalf("Enter on a host must sign in: %s", r.say())
	}

	press(r.tu, "/git"+enter+enter)
	wantMenu(t, r.tu, "See your repositories")
	press(r.tu, keyEsc)
	wantMenu(t, r.tu, "GitHub") // back to the list it was opened from
	press(r.tu, enter+enter)
	mustContain(t, r.say(), "octo")

	press(r.tu, "/git"+enter+enter+down+enter)
	if len(r.opened) != 2 {
		t.Errorf("signing in again opened %v", r.opened)
	}
	press(r.tu, "/git"+enter+enter+keyEnd+enter)
	wantMenu(t, r.tu, "No, leave it as it is")
	press(r.tu, enter)
	if !r.connected("github") || r.tu.menu != nil {
		t.Error("an Enter too many disconnected the host")
	}
	press(r.tu, "/git"+enter+enter+keyEnd+enter+down+enter)
	if r.connected("github") {
		t.Error("the host is still connected")
	}

	// A server of one's own needs its address: the command waits for it in the input box.
	press(r.tu, "/git"+enter+keyEnd+enter+"nowhere"+bsp+bsp)
	if got := r.tu.heldDraft; got != "" || r.tu.menu != nil {
		t.Errorf("held %q, menu %v", got, r.tu.menu)
	}
	r.tu.prefill("/git connect gitlab:")
	r.tu.restoreDraft()
	if r.tu.draft != "/git connect gitlab:" {
		t.Errorf("draft %q", r.tu.draft)
	}
	r.tu.draft = ""
	press(r.tu, "/git connect"+enter)
	wantMenu(t, r.tu, "GitHub")
}

func TestTheLocalModelOffersOnlyWhatItCanDo(t *testing.T) {
	installed := func(s *localmodel.Status) { s.ModelPresent, s.RuntimePresent = true, true }
	for _, c := range []struct {
		name string
		st   localmodel.Status
		want []string
	}{
		{"no gpu", ready(func(s *localmodel.Status) { s.Eligible = false }), []string{"See its state"}},
		{"not installed", ready(nil), []string{"See its state", "Install it"}},
		{"downloading", ready(func(s *localmodel.Status) { s.Task.Running = true }), []string{"See its state", "Stop the download"}},
		{"stopped", ready(installed), []string{"See its state", "Start it", "Delete it"}},
		{"starting", ready(func(s *localmodel.Status) { installed(s); s.Server.Starting = true }),
			[]string{"See its state", "Stop it", "Delete it"}},
		{"running", ready(func(s *localmodel.Status) { installed(s); s.Server.Running = true }),
			[]string{"See its state", "Use it in this conversation", "Stop it", "Delete it"}},
	} {
		tu := localTUI(&localRunner{fakeRunner: &fakeRunner{}, st: c.st})
		press(tu, "/local"+enter)
		var got []string
		for _, it := range tu.menu.items {
			got = append(got, it.label)
		}
		if strings.Join(got, "|") != strings.Join(c.want, "|") {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}

	r := &localRunner{fakeRunner: &fakeRunner{}, st: ready(func(s *localmodel.Status) { installed(s); s.Server.Running = true })}
	tu := localTUI(r)
	press(tu, "/local"+enter+"use it"+enter)
	if got := r.Config().LLM.Model; got != localmodel.ModelID {
		t.Errorf("model %q", got)
	}
	press(tu, "/local"+enter+"stop"+enter+"/local"+enter+"delete"+enter+down+enter)
	if got := strings.Join(r.actions, ","); got != ",,stop,,delete" {
		t.Errorf("actions %q", got)
	}
	r.err = errors.New("no runtime")
	press(tu, "/local"+enter)
	if tu.menu != nil || !strings.Contains(messagesOf(tu), "no runtime") {
		t.Errorf("messages %q", messagesOf(tu))
	}
}

func TestTheSavedFilesAreChosenFromAList(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	r := &artifactRunner{fakeRunner: &fakeRunner{}, list: []ArtifactInfo{{Name: "report.md", Type: "text/markdown", Size: 9}},
		files: map[string][]byte{"report.md": []byte("the report")}}
	tu := artifactTUI(r)
	press(tu, "/artifacts"+enter+enter)
	wantMenu(t, tu, "Show it here")
	press(tu, enter)
	if !strings.Contains(messagesOf(tu), "the report") {
		t.Errorf("messages %q", messagesOf(tu))
	}
	press(tu, "/artifacts"+enter+enter+down+enter)
	if b, err := os.ReadFile(filepath.Join(dir, "report.md")); err != nil || string(b) != "the report" {
		t.Errorf("saved %q, %v", b, err)
	}
}

// The help is a list too: a command runs from it, a key only says what it does, and the titles are
// never highlighted.
func TestTheHelpRunsWhatItNames(t *testing.T) {
	r := &fakeRunner{}
	tu := menuTUI(r)
	press(tu, "?")
	wantMenu(t, tu, "/task [text]")
	press(tu, up)
	wantMenu(t, tu, "Ctrl+C") // over the title, to the last key
	press(tu, enter)
	if tu.menu == nil {
		t.Error("a key's row must do nothing")
	}
	press(tu, "/plan"+enter)
	if tu.screen != ScreenPlan {
		t.Errorf("screen %v", tu.screen)
	}
	press(tu, "/help"+enter+"zzzz"+enter)
	if tu.menu == nil {
		t.Error("nothing matched, so there was nothing to run")
	}
	tu.draft = "zzzz"
	if s := screenOf(tu); !strings.Contains(s, "nothing matches") {
		t.Errorf("an empty list must say so:\n%s", s)
	}
	press(tu, keyUp+keyEsc)
	press(tu, "/help"+enter+"/goal"+enter+"ship it"+enter)
	if !strings.Contains(r.lastTask+r.lastPrompt+messagesOf(tu), "ship it") {
		t.Errorf("the goal was not taken: %q", messagesOf(tu))
	}
	if tu = menuTUI(&fakeRunner{}); !press(tu, "/help"+enter+"/quit"+enter+"never read") {
		t.Error("/quit chosen from the help must leave")
	}
	if !tu.quitting {
		t.Error("the interface does not know it is leaving")
	}
}

// A window with one row to spare shows the highlighted option rather than the title.
func TestAMenuInOneRow(t *testing.T) {
	tu := menuTUI(&fakeRunner{})
	press(tu, "/reasoning"+enter)
	if got := tu.menuLines(1); len(got) != 1 || !strings.Contains(stripANSI(got[0]), "high") {
		t.Errorf("rows %q", got)
	}
	if got := tu.menuLines(0); len(got) != len(reasoningLevels)+1 {
		t.Errorf("rows %q", got)
	}
	if _, ok := movePick(keyDown, 0, 0); ok {
		t.Error("an empty list has nowhere to go")
	}
}

func TestThePaletteFollowsTheHighlight(t *testing.T) {
	tu := menuTUI(&fakeRunner{})
	tu.charMode, tu.draft = true, "/"
	tu.completingIdx = len(completions("/")) - 1
	last := completions("/")[tu.completingIdx].Name
	if s := screenOf(tu); !strings.Contains(s, "› ") || !strings.Contains(s, last) || !strings.Contains(s, "above") {
		t.Errorf("the highlighted command is out of sight:\n%s", s)
	}
	if got := tu.paletteLines(completions("/"), 0); len(got) != len(completions("/")) {
		t.Errorf("%d rows with no limit", len(got))
	}
}

func TestTheFirstScreenIsAList(t *testing.T) {
	r := &switcherRunner{fakeRunner: &fakeRunner{}, sessions: []SessionInfo{{ID: "one"}}, current: "one"}
	tu := menuTUI(r)
	press(tu, down)
	if tu.home != 1 || !strings.Contains(screenOf(tu), "Plan mode: ask questions") {
		t.Errorf("home %d:\n%s", tu.home, screenOf(tu))
	}
	press(tu, enter) // the mode's row stays, to go on through them
	if tu.screen != ScreenPlan || tu.home != 1 || !strings.Contains(screenOf(tu), "Auto mode: picks") {
		t.Errorf("screen %v, home %d", tu.screen, tu.home)
	}
	press(tu, enter)
	if tu.screen != ScreenAuto || !strings.Contains(screenOf(tu), "Task mode: makes changes") {
		t.Errorf("screen %v", tu.screen)
	}
	press(tu, keyEsc)
	if tu.home != 0 {
		t.Error("Escape must take the highlight away")
	}
	press(tu, up)
	if tu.home != len(tu.homeRows()) {
		t.Errorf("up from nothing goes to the last row, got %d", tu.home)
	}
	press(tu, down+down+enter)
	wantMenu(t, tu, "one")
	if tu.home != 0 {
		t.Error("a row that opened something must let go of the highlight")
	}
	press(tu, keyEsc+keyBackTab)
	if tu.screen != ScreenPlan {
		t.Errorf("Shift+Tab: screen %v", tu.screen)
	}
	press(tu, keyBackTab+keyBackTab)
	if tu.screen != ScreenAuto {
		t.Errorf("Shift+Tab: screen %v", tu.screen)
	}
}

func TestWhatWasSentComesBack(t *testing.T) {
	r := &fakeRunner{}
	tu := menuTUI(r)
	for _, l := range []string{"first", "second", "second", ""} {
		tu.sent.add(l)
	}
	tu.charMode = true
	step := func(key byte, want string) {
		t.Helper()
		tu.handleLiveKey(key)
		if tu.draft != want {
			t.Errorf("draft %q, want %q", tu.draft, want)
		}
	}
	tu.draft = "half"
	step(keyOlder, "second")
	step(keyOlder, "first")
	step(keyOlder, "first") // nothing before it
	step(keyNewer, "second")
	step(keyNewer, "half") // the draft it left
	step(keyNewer, "half")

	for i := 0; i < historyLimit+5; i++ {
		tu.sent.add(strings.Repeat("x", i+1))
	}
	if len(tu.sent.lines) != historyLimit {
		t.Errorf("%d lines kept", len(tu.sent.lines))
	}
}

func TestTheSearchFiltersAsItIsTyped(t *testing.T) {
	tu := menuTUI(&fakeRunner{})
	tu.messages = []Message{{Author: AuthorUser, Text: "about apples"}, {Author: AuthorUser, Text: "about pears"}}
	tu.charMode = true
	tu.openSearch()
	tu.draft = "pear"
	tu.filterLive()
	if s := screenOf(tu); strings.Contains(s, "apples") || !strings.Contains(s, "keep the filter") {
		t.Errorf("the filter does not follow the typing:\n%s", s)
	}
	press(tu, "pears"+keyDown+enter)
	if tu.searching || tu.query != "pears" {
		t.Errorf("searching %v, query %q", tu.searching, tu.query)
	}
}

func TestTheApprovalIsAnsweredWithTheArrows(t *testing.T) {
	open := func() (*TUI, chan bool) {
		tu := menuTUI(&fakeRunner{})
		reply := make(chan bool, 1)
		tu.confirm = &confirmState{req: agent.ApprovalRequest{Command: "git push"}, reply: reply, answering: true}
		tu.charMode = true
		screenOf(tu)
		return tu, reply
	}
	tu, reply := open()
	if s := screenOf(tu); !strings.Contains(s, "› ") || !strings.Contains(s, "Yes, and allow every command in this session") ||
		!strings.Contains(s, "Enter answer") {
		t.Errorf("the answers are not listed:\n%s", s)
	}
	press(tu, enter)
	if <-reply {
		t.Error("the answer highlighted first must be no")
	}
	tu, reply = open()
	press(tu, down+enter)
	if !<-reply {
		t.Error("yes was not given")
	}
	tu, reply = open()
	tu.draft = "a"
	if tu.confirmChoice() != answerAlways {
		t.Error("a typed letter must move the highlight")
	}
	press(tu, up+enter)
	if !<-reply {
		t.Error("always is a yes")
	}

	// A command that does not fit is read first: the arrows scroll it, and only then choose.
	tu, _ = open()
	tu.Height = 18
	tu.confirm.req.Command = strings.Repeat("line\n", 40)
	if s := screenOf(tu); !strings.Contains(s, "No, don't run it") || strings.Contains(s, "Yes, run it this once") ||
		!strings.Contains(s, "read the rest") {
		t.Errorf("a short window shows the highlighted answer and how to read on:\n%s", s)
	}
	tu.confirm.choice = answerYes
	if s := screenOf(tu); strings.Contains(s, "No, don't run it") || !strings.Contains(s, "Yes, run it this once") {
		t.Errorf("a short window shows the highlighted answer alone:\n%s", s)
	}
	tu.confirm.choice = answerNo
	tu.Height = 24
	if s := screenOf(tu); !strings.Contains(s, "read the whole command first") {
		t.Errorf("why yes is not taken is not said:\n%s", s)
	}
	press(tu, down)
	if tu.confirm.choice != answerNo || tu.confirm.offset != 1 {
		t.Errorf("choice %d, offset %d", tu.confirm.choice, tu.confirm.offset)
	}
}

func TestTheQuestionsAreAnsweredWithTheArrows(t *testing.T) {
	tu := menuTUI(&recordingRunner{})
	tu.charMode = true
	tu.ask = newAsk(askItems(), "do it")
	if s := screenOf(tu); !strings.Contains(s, "motita decides the 3 without an answer") || !strings.Contains(s, "←→ question") {
		t.Errorf("the window:\n%s", s)
	}
	press(tu, down+enter) // the second option
	if tu.ask.answers[0] != "/tmp" || tu.ask.cur != 1 {
		t.Fatalf("answers %q on question %d", tu.ask.answers, tu.ask.cur)
	}
	press(tu, enter) // a question with no options waits for words
	if tu.ask.answers[1] != "" {
		t.Errorf("answers %q", tu.ask.answers)
	}
	tu.draft = "be"
	if tu.askSel() != tu.ask.ownRow() || !tu.askMove(keyDown) || tu.draft != "be" {
		t.Error("what is being typed is the answer, and the arrows leave it alone")
	}
	tu.draft = ""
	press(tu, keyRight+keyRight) // back on the first question, on what was answered
	if tu.ask.cur != 0 || tu.ask.sel != 1 {
		t.Errorf("question %d, row %d", tu.ask.cur, tu.ask.sel)
	}
	tu.ask.answers[0] = "my own words"
	press(tu, keyRight+keyLeft)
	if tu.ask.sel != tu.ask.ownRow() {
		t.Errorf("row %d for an answer in the person's words", tu.ask.sel)
	}
	press(tu, keyRight+"be free"+enter)
	if got := tu.askSendLabel(); got != "Send: motita decides the one without an answer" {
		t.Errorf("one question left: %q", got)
	}
	if s := screenOf(tu); tu.ask.cur != 2 || !strings.Contains(s, "do I delete it") {
		t.Errorf("not on the next question:\n%s", s)
	}
	press(tu, keyPgUp+"2"+enter)
	if s := screenOf(tu); tu.ask.answers[2] != "move it" || !strings.Contains(s, "›  Send your answers") {
		t.Errorf("answers %q:\n%s", tu.ask.answers, s)
	}
	press(tu, keyLeft)
	if s := screenOf(tu); !strings.Contains(s, "Your answer: be free") {
		t.Errorf("the typed answer is not shown:\n%s", s)
	}
	press(tu, up+enter)
	if tu.ask != nil {
		t.Error("the last row must send")
	}

	// More options than digits, in a window that cannot hold them.
	many := agent.AskItem{Text: "which?"}
	for i := 0; i < 14; i++ {
		many.Options = append(many.Options, "option "+string(rune('a'+i)))
	}
	tu.ask = newAsk([]agent.AskItem{many}, "do it")
	tu.Height = 20
	press(tu, strings.Repeat(down, 12))
	if s := screenOf(tu); !strings.Contains(s, "›  13) option m") || !strings.Contains(s, "more") ||
		strings.Contains(s, "←→ question") {
		t.Errorf("option 13 is out of reach:\n%s", s)
	}
	press(tu, enter)
	if tu.ask.answers[0] != "option m" {
		t.Errorf("answers %q", tu.ask.answers)
	}

	proposal := []agent.AskItem{{Text: "add it?", Options: []string{"yes", "no"}, Proposal: true}}
	tu.Height = 30
	tu.ask = newAsk(proposal, "do it")
	tu.ask.items = append(tu.ask.items, tu.ask.items[0])
	tu.ask.answers = append(tu.ask.answers, "")
	if got := tu.askSendLabel(); got != "Finish: 2 left without an answer are not applied" {
		t.Errorf("two proposals left: %q", got)
	}
	tu.ask.items, tu.ask.answers = tu.ask.items[:1], tu.ask.answers[:1]
	if s := screenOf(tu); !strings.Contains(s, "Finish: the one left without an answer is not applied") {
		t.Errorf("the window:\n%s", s)
	}
	press(tu, enter)
	if s := screenOf(tu); !strings.Contains(s, "Finish and apply what you accepted") {
		t.Errorf("the window:\n%s", s)
	}
}

func TestAppRunnerListModels(t *testing.T) {
	cfg := configWithKey("k")
	r := NewAppRunner(&strings.Builder{}, &strings.Builder{}, cfg, nil, nil, logx.Global())
	r.listModels = func(context.Context, string, string) ([]string, error) { return []string{"a", "b"}, nil }
	if got, err := r.ListModels(context.Background()); err != nil || len(got) != 2 {
		t.Errorf("models %q, %v", got, err)
	}
	r.listModels = nil
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := r.ListModels(ctx); err == nil {
		t.Error("the client's own failure must be reported")
	}
	r.Cfg.LLM.Provider = "nobody"
	if _, err := r.ListModels(ctx); err == nil {
		t.Error("a provider nobody knows has no catalogue")
	}

	r.Cfg.LLM.Provider = "claude-code"
	fail := errors.New("signed out")
	r.claudeModels = func(context.Context) (llm.ClaudeCodeCatalogue, error) {
		return llm.ClaudeCodeCatalogue{Models: []llm.ClaudeCodeModel{{Value: "sonnet"}}}, fail
	}
	if _, err := r.ListModels(ctx); !errors.Is(err, fail) {
		t.Errorf("err %v", err)
	}
	fail = nil
	if got, err := r.ListModels(ctx); err != nil || len(got) != 1 || got[0] != "sonnet" {
		t.Errorf("models %q, %v", got, err)
	}
}
