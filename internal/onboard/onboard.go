package onboard

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/madkoding/motita/internal/config"
	"github.com/madkoding/motita/internal/i18n"
	"github.com/madkoding/motita/internal/llm"
	"github.com/madkoding/motita/internal/oauth"
)

// errBack means the user pressed Escape: the question before this one is asked again.
var errBack = errors.New("back to the previous question")

// ErrCancelled means the user stopped the wizard: nothing was written.
var ErrCancelled = errors.New("cancelled: nothing was written")

// Answers is what the wizard collected. The zero value means "ask".
type Answers struct {
	Provider string
	Model    string
	BaseURL  string
	// AnchorCommand is the check that decides PASS. Empty means "always pass",
	// which is written explicitly.
	AnchorCommand string
	AnchorArgs    []string
	// APIKey is optional. When given it is written to a separate file with 0600
	// permissions, never into the configuration.
	APIKey string

	// Lang is the language the wizard speaks when it starts: the caller resolves ui.language
	// (auto follows the locale) before running it. The zero value is English. It is not an
	// answer: setting it does not make the run non-interactive.
	Lang i18n.Lang
	// LanguageSetting is the ui.language the configuration had, written back as it was unless
	// the user switches language during the setup. Empty means auto.
	LanguageSetting string
}

// Result reports what the wizard did.
type Result struct {
	ConfigPath      string
	CredentialsPath string // empty when no key was given
	// BackupPath is where the configuration the wizard replaced was kept, and empty when there
	// was none to replace.
	BackupPath string
	Provider   Provider
	Model      string
	// LoggedIn is true when a login (OAuth, device code) was stored instead of a key.
	LoggedIn bool
	// Keyless is true for a provider that takes no key here (a self-hosted Ollama).
	Keyless bool
	// Next is what the user chose to do once the setup is saved. The zero value is NextExit, so a
	// run that never asked (a preset, a script, no terminal) ends as it always has.
	Next Next
}

// Next is the final step of the interactive wizard: where to go from the saved setup.
type Next int

const (
	// NextExit leaves motita: the setup is saved and nothing else starts.
	NextExit Next = iota
	// NextTUI continues in the terminal interface.
	NextTUI
	// NextGateway starts the gateway, which serves the browser interface (WebUI).
	NextGateway
)

// modelLister is the function the wizard uses to fetch models from hosts that
// publish them. It is a package-level variable so tests can replace it with a
// stub that does not hit the network.
var modelLister = listOllamaModels

// listOllamaModels is the real implementation.
func listOllamaModels(ctx context.Context, baseURL, apiKey string) ([]string, error) {
	return llm.ListOllamaModels(ctx, baseURL, apiKey)
}

// isPresetEmpty reports whether the preset has no answers set at all, which is
// the interactive case where the banner and the review are shown.
func isPresetEmpty(a Answers) bool {
	return presetChoosesNoTarget(a) && presetChoosesNoCheckOrKey(a)
}

// presetChoosesNoTarget reports whether the preset names no provider, model or endpoint.
func presetChoosesNoTarget(a Answers) bool {
	return a.Provider == "" && a.Model == "" && a.BaseURL == ""
}

// presetChoosesNoCheckOrKey reports whether the preset names no check and no key.
func presetChoosesNoCheckOrKey(a Answers) bool {
	return a.AnchorCommand == "" && len(a.AnchorArgs) == 0 && a.APIKey == ""
}

// setup is everything one pass through the wizard decided, before anything is written.
//
// It is a value of its own so the review can show it and the user can throw it away: the
// wizard used to write as it went, and the only way to correct a wrong answer was to finish,
// read the file and run the whole thing again.
type setup struct {
	provider Provider
	baseURL  string
	keyless  bool
	key      string
	// keptKey records that the key is the one already saved, so the review says so instead of
	// presenting it as new.
	keptKey bool
	// keyOf is the provider the key was given for: it is offered again to that one alone.
	keyOf    string
	loggedIn bool
	model    string
	anchor   anchorChoice
}

// Run interviews the user, writes a working configuration and returns what it
// did. It reads answers from in and writes the conversation to out, so the whole
// flow can be tested without a terminal. Nothing is written if the user cancels:
// the file appears only once every answer is known and, when the wizard is
// interactive, once the user has reviewed and accepted them.
//
// The questions follow the order a newcomer thinks in: which service, how to reach
// it (endpoint and sign-in), which model, what proves a task is done, and a review.
// The sign-in comes BEFORE the model so a provider that publishes its catalogue can
// be asked for it with the key the user just gave.
func Run(
	ctx context.Context, in io.Reader, out io.Writer, configPath string, preset Answers, now time.Time,
) (Result, error) {
	return runSetup(ctx, in, out, configPath, preset, now, nil)
}

func runSetup(
	ctx context.Context, in io.Reader, out io.Writer, configPath string, preset Answers, now time.Time, keys KeyMode,
) (Result, error) {
	r := bufio.NewReader(in)
	w := &session{in: r, out: out, configPath: configPath, langSetting: preset.LanguageSetting}

	// The keyboard drives the menus only when the terminal can really be switched: it is tried
	// once here, and every question switches it again for as long as it asks. Between questions
	// the terminal is as the user left it, so a sign-in flow that reads a pasted URL is untouched.
	if keys != nil {
		if restore, ok := keys(); ok {
			restore()
			w.keys = keys
			w.lines = &lineCounter{w: out}
			w.out = w.lines
		}
	}
	// Outermost, so every line is still counted for the menus and written in the user's language.
	w.lw = &langWriter{w: w.out, lang: preset.Lang}
	w.out = w.lw

	// The banner and the review are shown only when the wizard is interactive (no preset). A
	// preset means the answers come from a script or a test, and both would be noise - or, for
	// the review, a question a script cannot answer.
	interactive := isPresetEmpty(preset)
	if interactive {
		printBanner(w.out, w.lines != nil)
	}

	st, err := w.collect(ctx, preset, setup{}, askAll)
	if errors.Is(err, errBack) {
		// There is nothing behind the first question: Escape there leaves.
		err = ErrCancelled
	}
	if err != nil {
		return Result{}, err
	}
	if interactive {
		if st, err = w.settle(ctx, st); err != nil {
			return Result{}, err
		}
	}
	res, err := w.save(st, now)
	if err != nil || !interactive {
		return res, err
	}
	// The setup is already on disk, so a failure to read the answer is not a cancellation:
	// it only means nobody is there to choose, and the run ends as it did before this step.
	res.Next = w.chooseNext(ctx)
	return res, nil
}

// settle shows the review until the setup is accepted, asking again whatever the user wants to
// change in between. Escape while changing something keeps the answers the review showed.
func (s *session) settle(ctx context.Context, st setup) (setup, error) {
	for {
		change, err := s.review(ctx, st)
		if err != nil || change == nil {
			return st, err
		}
		s.say("")
		if *change == askAll {
			printInfo(s.out, "No problem: let's go through it again. Nothing has been written.")
		}
		changed, err := s.collect(ctx, Answers{}, st, *change)
		switch {
		case err == nil:
			st = changed
		case !errors.Is(err, errBack):
			return st, err
		default:
			// Nothing changed: the review is shown again as it was.
		}
	}
}

// The questions of the setup, in the order they are asked.
const (
	askProvider = iota
	askEndpoint
	askSignIn
	askModel
	askCheck
)

// questions is a run of the setup's questions, first and last included. back starts it at the last
// one, for a user who is walking back through them.
type questions struct {
	first, last int
	back        bool
}

// askAll is every question, which is what a first pass asks.
var askAll = questions{first: askProvider, last: askCheck}

// collect asks a run of the setup's questions over the answers in st, skipping the ones the preset
// answers. Escape goes back to the question before, and out of the run, with errBack, from the
// first one.
func (s *session) collect(ctx context.Context, preset Answers, st setup, run questions) (setup, error) {
	s.connectShown = false
	i := run.first
	if run.back {
		i = run.last
	}
	for i <= run.last {
		s.asked, s.before = false, st
		err := s.askStep(ctx, preset, &st, i)
		s.waits[i] = s.asked
		switch {
		case err == nil:
			i++
		case !errors.Is(err, errBack):
			return setup{}, err
		default:
			// The question left without an answer keeps the one it had.
			st, s.connectShown = s.before, false
			for i--; i >= run.first && !s.waits[i]; i-- {
			}
			if i < run.first {
				return setup{}, errBack
			}
		}
	}
	return st, nil
}

// askStep asks one question of the setup and keeps its answer in st.
func (s *session) askStep(ctx context.Context, preset Answers, st *setup, question int) (err error) {
	switch question {
	case askProvider:
		st.provider, err = s.chooseProvider(ctx, preset.Provider)
	case askEndpoint:
		st.baseURL, err = s.chooseEndpoint(ctx, st.provider, preset.BaseURL)
		st.keyless = config.IsSelfHostedOllama(config.LLM{Provider: st.provider.ID, BaseURL: st.baseURL})
	case askSignIn:
		// Asked again, the sign-in starts from nothing: the key of the provider chosen before must
		// never be saved, or sent, for another one.
		st.key, st.loggedIn, st.keptKey = "", false, false
		err = s.connect(ctx, st, preset.APIKey)
	case askModel:
		// The host chosen above is where the live catalogue is read from.
		var listURL string
		if st.provider.FetchModels {
			listURL = st.baseURL
		}
		st.model, err = s.chooseModel(ctx, st.provider, preset.Model, listURL, st.key)
	default:
		st.anchor, err = s.chooseAnchor(ctx, preset.AnchorCommand, preset.AnchorArgs)
	}
	return err
}

// save writes the configuration (and the key, apart from it) and reports what it wrote.
func (s *session) save(st setup, now time.Time) (Result, error) {
	content := renderConfig(configValues{
		provider:      st.provider.ID,
		model:         st.model,
		baseURL:       st.baseURL,
		anchorCommand: st.anchor.command,
		anchorArgs:    st.anchor.args,
		anchorAuto:    st.anchor.auto,
		language:      s.languageToWrite(),
		generated:     now,
	})

	res := Result{
		ConfigPath: s.configPath, Provider: st.provider, Model: st.model, LoggedIn: st.loggedIn, Keyless: st.keyless,
	}

	// The configuration being replaced is kept beside it. Running the wizard again is how a user
	// changes the model, and a hand-tuned file (a sandbox limit, a schedule) lost to that would be
	// a punishment for using the tool the way it invites.
	if old, err := os.ReadFile(s.configPath); err == nil {
		backup := s.configPath + ".bak"
		if err := writeFileAtomicFn(backup, old); err != nil {
			return Result{}, fmt.Errorf("could not keep a copy of the current configuration: %w", err)
		}
		res.BackupPath = backup
	}

	if err := writeFileAtomicFn(s.configPath, content); err != nil {
		return Result{}, err
	}

	credPath := config.CredentialsPath(s.configPath)
	if st.key != "" {
		// The key goes to its own file with 0600 permissions: the configuration
		// stays shareable, and the secret is never in it.
		if err := writeFileAtomicFn(credPath, []byte(renderCredentials(st.provider.EnvKey, st.key))); err != nil {
			return Result{}, err
		}
		res.CredentialsPath = credPath
	} else if err := removeFile(credPath); err != nil && !os.IsNotExist(err) {
		// A key saved for the PREVIOUS setup would otherwise be read for this one: the loader
		// takes the generic variable for whichever provider the file names, and a key sent to
		// the wrong vendor is a leak. The user was offered to keep it and did not.
		printWarning(s.out, "The key of the previous setup could not be removed from %s: %v", credPath, err)
	} else {
		// No previous key on disk, or it was removed: nothing to report.
	}

	printSummary(s.out, res)
	return res, nil
}

// removeFile deletes the stale credentials file. A variable so the failure is testable.
var removeFile = os.Remove

// languageToWrite is the ui.language the new configuration records: the language the user picked
// during the setup, when they switched; otherwise the setting the configuration already had, so
// running the setup again to change the model does not undo a language chosen before. A setting
// that is not one motita accepts is written as auto rather than copied into a file that would then
// fail to load.
func (s *session) languageToWrite() string {
	if s.langChosen {
		return string(s.lw.lang)
	}
	setting := strings.ToLower(strings.TrimSpace(s.langSetting))
	if setting == "" || !i18n.Valid(setting) {
		return i18n.Auto
	}
	return setting
}

// languageAnswer reads a language from an answer to the first question: es or en, or the language's
// name in either of the two.
func languageAnswer(answer string) (i18n.Lang, bool) {
	switch strings.ToLower(answer) {
	case "es", "español", "espanol", "spanish": // spanish-fixture: the names a Spanish speaker types
		return i18n.ES, true
	case "en", "english", "inglés", "ingles": // spanish-fixture: the names a Spanish speaker types
		return i18n.EN, true
	default:
		// Not a language name: the answer is for the question itself.
	}
	return "", false
}

// review shows every answer of the pass and asks whether to save it. It returns the questions the
// user wants to answer again, or nil to save.
func (s *session) review(ctx context.Context, st setup) (*questions, error) {
	printStep(s.out, stepSave, "Review and save")
	s.say("")
	printField(s.out, "Provider", st.provider.Short)
	if st.baseURL != "" {
		printField(s.out, "Endpoint", st.baseURL)
	}
	printField(s.out, "Sign-in", signInDescription(s.out, st))
	printField(s.out, "Model", st.model)
	printField(s.out, "Check", st.anchor.describe(s.out))
	file := s.configPath
	if _, err := os.Stat(s.configPath); err == nil {
		file += colDim + "  " + tr(s.out, "(replaces the current one; a copy is kept as .bak)") + colReset
	}
	printField(s.out, "File", file)

	if s.lines != nil {
		return s.reviewMenu(ctx)
	}
	for attempt := 0; attempt < 3; attempt++ {
		answer, err := s.ask(ctx, "Save this setup? [Y/n]:")
		if err != nil {
			return nil, err
		}
		// The Spanish answers are accepted whatever the language: a Spanish typist reaches for
		// them, and they cannot mean anything else here.
		switch strings.ToLower(answer) {
		case "", "y", "yes", "s", "si", "sí": // spanish-fixture: accepted input
			return nil, nil
		case "n", "no":
			return &askAll, nil
		default:
			s.say("    Answer y to save, or n to change something.")
		}
	}
	return nil, errNoReview
}

// errNoReview is what a review nobody could answer ends with.
var errNoReview = errors.New("no answer to the review after three attempts")

// reviewMenu is the review's question as a list: save, change one answer, or leave. The words the
// line asked for are still taken.
func (s *session) reviewMenu(ctx context.Context) (*questions, error) {
	s.say("")
	choices := []struct {
		label, note string
		change      *questions
	}{
		{"Save this setup", "", nil},
		{"Change the provider", "asks for the sign-in and the model again", &questions{first: askProvider, last: askModel}},
		{"Change how to sign in", "", &questions{first: askEndpoint, last: askSignIn}},
		{"Change the model", "", &questions{first: askModel, last: askModel}},
		{"Change the check", "", &questions{first: askCheck, last: askCheck}},
		{"Leave without saving", "nothing is written", nil},
	}
	labels, notes := make([]string, len(choices)), make([]string, len(choices))
	for i, c := range choices {
		labels[i], notes[i] = c.label, c.note
	}
	m := s.showMenu(labels, notes)
	for attempt := 0; attempt < 3; attempt++ {
		answer, err := s.choose(ctx, "Review [1]:", m)
		if errors.Is(err, errBack) {
			// Escape goes back one question, as everywhere else: to the check, and on from there.
			return &questions{first: askProvider, last: askCheck, back: true}, nil
		}
		if err != nil {
			return nil, err
		}
		switch strings.ToLower(answer) {
		case "", "y", "yes", "s", "si", "sí": // spanish-fixture: accepted input
			return nil, nil
		case "n", "no":
			return &askAll, nil
		default:
			// A number, or nothing the review understands.
		}
		n, err := strconv.Atoi(answer)
		switch {
		case err != nil || n < 1 || n > len(choices):
			s.say("    Choose a number from 1 to %d.", len(choices))
		case n == len(choices):
			return nil, ErrCancelled
		default:
			return choices[n-1].change, nil
		}
	}
	return nil, errNoReview
}

// signInDescription says how the setup reaches the provider, for the review.
func signInDescription(out io.Writer, st setup) string {
	switch {
	case st.provider.Login != "":
		return fmt.Sprintf(tr(out, "your own login (%s)"), st.provider.Login)
	case st.loggedIn:
		return tr(out, "your account (stored login, renewed automatically)")
	case st.keyless:
		return tr(out, "none needed")
	case st.keptKey:
		return fmt.Sprintf(tr(out, "API key %s (the one already saved)"), maskKey(st.key))
	case st.key != "":
		return fmt.Sprintf(tr(out, "API key %s"), maskKey(st.key))
	default:
		return colYellow + tr(out, "no key yet: add it later") + colReset
	}
}

// session holds the conversation state.
type session struct {
	in         *bufio.Reader
	out        io.Writer
	configPath string
	// connectShown records that the "Connect" step's header was written in this pass, so the
	// endpoint and the sign-in questions share one header instead of each opening a step.
	connectShown bool
	// keys switches the terminal to character mode for a question, and lines counts what has been
	// written so a menu can be redrawn in place. Both are nil when answers are read as lines.
	keys  KeyMode
	lines *lineCounter
	// lw is the language the conversation is written in; it is also s.out. langChosen records
	// that the user switched it during the setup, and langSetting is the ui.language the
	// configuration had, written back unless they did.
	lw          *langWriter
	langChosen  bool
	langSetting string
	// asked records that a question waited for an answer since it was last cleared: going back
	// skips the steps that had nothing to ask.
	asked bool
	// waits says which questions waited for an answer the last time they came up: the ones a preset
	// or the provider settles by itself are not questions to go back to.
	waits [askCheck + 1]bool
	// before is the answers given so far, which a question asked again starts from.
	before setup
}

// say writes one line. Its format is translated without its leading spaces, which are layout and
// not part of the sentence the catalog knows.
func (s *session) say(format string, args ...any) {
	body := strings.TrimLeft(format, " ")
	lead := format[:len(format)-len(body)]
	fmt.Fprintf(s.out, lead+tr(s.out, body)+"\n", args...)
}

// ask reads one answer: a key at a time when the keyboard drives the setup, a line otherwise.
func (s *session) ask(ctx context.Context, prompt string) (string, error) {
	return s.question(ctx, prompt, nil, false)
}

// askLine reads one line. EOF and a lone "q" cancel the wizard; so does a cancelled
// context, which is how Ctrl+C during `motita config` is handled.
func (s *session) askLine(ctx context.Context, prompt string) (string, error) {
	s.say("")
	printPrompt(s.out, prompt)
	line, err := s.readLine(ctx)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return "", ErrCancelled
		}
		if errors.Is(err, io.EOF) {
			return "", ErrCancelled
		}
		return "", err
	}
	text := strings.TrimSpace(line)
	if strings.EqualFold(text, "q") || strings.EqualFold(text, "quit") {
		return "", ErrCancelled
	}
	return text, nil
}

// readLine reads a single line from the input. It returns when a line is
// available, the context is cancelled, or the input reaches EOF.
func (s *session) readLine(ctx context.Context) (string, error) {
	ch := make(chan lineResult, 1)
	go func() {
		l, err := s.in.ReadString('\n')
		ch <- lineResult{line: l, err: err}
	}()
	select {
	case r := <-ch:
		return r.line, r.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

type lineResult struct {
	line string
	err  error
}

// pick reads a choice from a numbered menu of n options: Enter takes the first and a number takes
// that option. It gives up after three answers it cannot use, saying what it was asking for.
func (s *session) pick(ctx context.Context, prompt string, m *menu, what string) (int, error) {
	n := len(m.labels)
	for attempt := 0; attempt < 3; attempt++ {
		answer, err := s.choose(ctx, prompt, m)
		if err != nil {
			return 0, err
		}
		if answer == "" {
			return 0, nil
		}
		if v, err := strconv.Atoi(answer); err == nil && v >= 1 && v <= n {
			return v - 1, nil
		}
		s.say("    Choose a number from 1 to %d.", n)
	}
	return 0, fmt.Errorf("no valid %s after three attempts", what)
}

func (s *session) chooseProvider(ctx context.Context, preset string) (Provider, error) {
	providers := WizardProviders()

	if preset != "" {
		p, ok := Lookup(preset)
		if !ok || p.WebOnly {
			return Provider{}, fmt.Errorf("unknown provider %q (use %s)", preset, Names())
		}
		return p, nil
	}

	ask := func() *menu {
		printStep(s.out, stepProvider, "Which AI provider do you want to use?")
		printInfo(s.out, "Pick the one you already have an account with. You can change it later.")
		s.say("")
		labels, notes := providerOptions(providers)
		answered := func(p Provider) bool { return p.ID == s.before.provider.ID }
		m := s.showMenuAt(labels, notes, slices.IndexFunc(providers, answered))
		m.language = true
		return m
	}
	m := ask()

	for attempt := 0; attempt < 3; attempt++ {
		answer, err := s.choose(ctx, "Provider [1]:", m)
		if err != nil {
			return Provider{}, err
		}
		if answer == "" {
			return providers[0], nil
		}
		// The language switch the banner announces: es or en changes the language of the rest of
		// the setup, and of motita once it is saved. The question is asked again in it, and the
		// switch is not a wrong answer, so it does not use up an attempt.
		if l, ok := languageAnswer(answer); ok {
			s.lw.lang, s.langChosen = l, true
			m = ask()
			attempt--
			continue
		}
		// A number, or the name itself.
		if n, err := strconv.Atoi(answer); err == nil {
			if n >= 1 && n <= len(providers) {
				return providers[n-1], nil
			}
			s.say("    There is no option %d.", n)
			continue
		}
		if p, ok := Lookup(answer); ok {
			return p, nil
		}
		s.say("    I do not know %q. Use a number, or one of: %s.", answer, Names())
	}
	return Provider{}, fmt.Errorf("no valid provider after three attempts")
}

// connectHeader opens the "Connect" step once per pass, whichever of its questions comes first.
func (s *session) connectHeader(p Provider) {
	if s.connectShown {
		return
	}
	s.connectShown = true
	printStep(s.out, stepConnect, fmt.Sprintf(tr(s.out, "Connect to %s"), p.Short))
}

// chooseEndpoint decides the API endpoint: asked where the protocol is spoken by many hosts
// (OpenAI-compatible) or where the server may be the user's own (Ollama), and the provider's own
// endpoint otherwise.
func (s *session) chooseEndpoint(ctx context.Context, p Provider, preset string) (string, error) {
	switch {
	case preset != "":
		return strings.TrimRight(preset, "/"), nil
	case strings.EqualFold(p.ID, "ollama"):
		// Ollama is either the user's own server (no key) or Ollama Cloud (a key): the host
		// decides everything that follows, so it is asked first.
		return s.chooseOllamaHost(ctx, p)
	case p.Login != "":
		// A login that names its own endpoint (the claude CLI): there is nothing to configure.
		return "", nil
	case p.AskBaseURL:
		return s.chooseBaseURL(ctx, p)
	default:
		return p.DefaultBaseURL, nil
	}
}

// connect settles how the setup authenticates: a login of the provider's own tool, nothing (a
// server of the user's own), a stored login, or a key.
func (s *session) connect(ctx context.Context, st *setup, presetKey string) error {
	p := st.provider
	switch {
	case presetKey != "":
		st.key = presetKey
		return nil
	case p.Login != "":
		s.connectHeader(p)
		printInfo(s.out, "No key is needed: motita uses your own %s login.", p.Short)
		printInfo(s.out, "If you have not logged in yet, run this after the setup:")
		printCommand(s.out, p.Login)
		return nil
	case st.keyless:
		printInfo(s.out, "No key is needed for an Ollama server of your own.")
		return nil
	default:
		// Every other provider is reached with a key, asked for below.
	}
	key, loggedIn, kept, err := s.askAPIKey(ctx, p)
	st.key, st.loggedIn, st.keptKey, st.keyOf = key, loggedIn, kept, p.ID
	return err
}

// storedKey is the key the credentials file beside the configuration already holds for this
// provider, so a user who runs the wizard again to change the model is not asked to paste it
// again.
//
// The generic variable is only offered back to the provider that wrote it (OpenAI): Codex has its
// own variable, and offering either one's key to the other would mix two providers.
func (s *session) storedKey(p Provider) string {
	if p.EnvKey == "" {
		return ""
	}
	key := config.StoredCredentials(s.configPath)[p.EnvKey]
	if key == "" || p.EnvKey != "MOTITA_LLM_API_KEY" {
		return key
	}
	old, err := config.LoadWithoutKey(s.configPath)
	if err != nil {
		return ""
	}
	switch strings.ToLower(old.LLM.Provider) {
	case "openai":
		return key
	default:
		// Another vendor's key: not offered back.
	}
	return ""
}

// authOption is one way to sign in that the wizard can offer.
type authOption struct {
	label, note string
	// signIn marks the account login: its failure is something to try again (a closed browser,
	// an expired code), while a failure of the others is a failure of the terminal itself.
	signIn bool
	run    func() (key string, loggedIn, kept bool, err error)
}

// askAPIKey asks how to authenticate and returns the key (empty for a login), whether a login
// was stored, and whether the key is the one already saved.
//
// The options are built from what is possible right now: keeping a login or a key that is already
// there comes first, because re-running the wizard to change one thing should not mean signing in
// again; then the account login, for the providers that have one; then pasting a key.
func (s *session) askAPIKey(ctx context.Context, p Provider) (string, bool, bool, error) {
	s.connectHeader(p)
	opts := s.waysIn(ctx, p)

	// One way in is not a choice: the key is asked for directly.
	if len(opts) == 1 {
		return opts[0].run()
	}

	labels := make([]string, len(opts))
	notes := make([]string, len(opts))
	for i, o := range opts {
		labels[i], notes[i] = o.label, o.note
	}
	ask := func() *menu {
		s.say("")
		s.say("%sHow do you want to sign in?", indent)
		return s.showMenu(labels, notes)
	}
	m := ask()

	// A failed sign-in is not the end of the setup: the browser may have been closed, the code
	// may have expired. The user is told what happened and asked again, with the other ways in
	// still on the menu.
	for attempt := 0; attempt < 3; attempt++ {
		i, err := s.pick(ctx, "Sign-in [1]:", m, "authentication choice")
		if err != nil {
			return "", false, false, err
		}
		key, loggedIn, kept, err := opts[i].run()
		if err == nil {
			return key, loggedIn, kept, nil
		}
		if ctx.Err() != nil {
			return "", false, false, ErrCancelled
		}
		if errors.Is(err, errBack) {
			// Escape while pasting the key goes back to the ways in, and uses up no attempt.
			m = ask()
			attempt--
			continue
		}
		if !opts[i].signIn {
			return "", false, false, err
		}
		s.say("")
		printWarning(s.out, "The sign-in did not finish: %v", err)
		printInfo(s.out, "Try again, or choose another option.")
	}
	return "", false, false, fmt.Errorf("no sign-in after three attempts")
}

// waysIn lists how the user can sign in to p, the ways that need nothing from them first.
func (s *session) waysIn(ctx context.Context, p Provider) []authOption {
	var opts []authOption
	if p.SupportsDirectAuth && oauth.HasCredential(authDir(), p.ID) {
		opts = append(opts, authOption{label: "Keep your current sign-in", note: "already signed in on this computer",
			run: func() (string, bool, bool, error) { return "", true, false, nil }})
	}
	if given := s.before; given.key != "" && given.keyOf == p.ID && !given.keptKey {
		opts = append(opts, authOption{label: "Keep the key you just gave", note: maskKey(given.key),
			run: func() (string, bool, bool, error) { return given.key, false, false, nil }})
	}
	if stored := s.storedKey(p); stored != "" {
		opts = append(opts, authOption{label: "Keep the saved API key", note: maskKey(stored),
			run: func() (string, bool, bool, error) { return stored, false, true, nil }})
	}
	if p.SupportsDirectAuth {
		opts = append(opts, authOption{label: "Sign in with your account", note: "opens a link in your browser", signIn: true,
			run: func() (string, bool, bool, error) {
				key, err := directAuthRunner(ctx, s.out, s.in, p)
				return key, err == nil && key == "", false, err
			}})
	}
	opts = append(opts, authOption{label: "Paste an API key", note: fmt.Sprintf(tr(s.out, "from %s"), p.ConsoleURL),
		run: func() (string, bool, bool, error) {
			key, err := s.askForAPIKey(ctx, p)
			return key, false, false, err
		}})
	return opts
}

// askForAPIKey is the paste-the-key path.
func (s *session) askForAPIKey(ctx context.Context, p Provider) (string, error) {
	s.say("")
	s.say("%sYour API key. Get one at:", indent)
	printLink(s.out, p.ConsoleURL)
	printInfo(s.out, "It is saved apart from the settings, in a private file (%s).", tr(s.out, credentialsProtection()))
	return s.question(ctx, "Paste the key, or press Enter to add it later:", nil, true)
}

// directAuthRunner runs the provider-specific OAuth/device-code flow. It shows the
// user a URL and a code, waits for them to authorise, and stores the login.
//
// It is a package variable so tests can replace it without a network.
var directAuthRunner = runDirectAuth

// chooseModel offers the models of the chosen provider and accepts any other name
// typed by hand: the catalogue is a convenience, not a limitation, and models are
// released faster than any list can follow. For providers that publish their own
// catalogue (Ollama), the list is fetched live.
func (s *session) chooseModel(ctx context.Context, p Provider, preset, listURL, apiKey string) (string, error) {
	if preset != "" {
		return preset, nil
	}

	printStep(s.out, stepModel, "Which model should motita use?")

	models := p.Models
	if p.FetchModels {
		models = s.liveModels(ctx, p, listURL, apiKey)
	}

	s.say("")
	if len(models) == 0 {
		printInfo(s.out, "no models were offered; type the model id you want")
	}
	var m *menu
	if len(models) > 0 {
		labels, notes := modelOptions(s.out, models)
		m = s.showMenuAt(labels, notes, slices.IndexFunc(models, func(m Model) bool { return m.ID == s.before.model }))
	}

	prompt := modelPrompt(len(models))
	for attempt := 0; attempt < 3; attempt++ {
		answer, err := s.choose(ctx, prompt, m)
		if err != nil {
			return "", err
		}
		if answer == "" {
			if len(models) == 0 {
				s.say("    You must type a model id.")
				continue
			}
			return models[0].ID, nil
		}
		if n, err := strconv.Atoi(answer); err == nil {
			if n >= 1 && n <= len(models) {
				return models[n-1].ID, nil
			}
			s.say("    There is no option %d.", n)
			continue
		}
		return answer, nil // a model id typed by hand
	}
	return "", fmt.Errorf("no valid model after three attempts")
}

// modelPrompt is the question chooseModel asks: with a menu, a number or any id; without one,
// only an id.
func modelPrompt(offered int) string {
	if offered == 0 {
		return "Model id:"
	}
	return "Model [1, or type any model id]:"
}

// liveModels fetches the provider's catalogue at listURL (its default endpoint when empty). It
// never leaves the user staring at an empty menu: when the catalogue cannot be read or is empty
// it falls back to the known one and says plainly that it is a fallback.
func (s *session) liveModels(ctx context.Context, p Provider, listURL, apiKey string) []Model {
	url := listURL
	if url == "" {
		url = p.DefaultBaseURL
	}
	fetched, err := modelLister(ctx, url, apiKey)
	switch {
	case err != nil:
		printWarning(s.out, "Could not read the models available at %s: %s", url, unreachable(s.out, err))
		printInfo(s.out, "Showing the built-in list instead; any model id can be typed by hand.")
		return p.Models
	case len(fetched) == 0:
		printWarning(s.out, "The catalogue at %s is empty; showing the built-in list.", url)
		return p.Models
	default:
		printInfo(s.out, "These are the models available at %s.", url)
		return modelsFromIDs(fetched)
	}
}

// modelsFromIDs lists the fetched model ids as models labelled by their own id.
func modelsFromIDs(ids []string) []Model {
	models := make([]Model, 0, len(ids))
	for _, id := range ids {
		models = append(models, Model{ID: id, Label: id})
	}
	return models
}

// unreachable says why a catalogue could not be read in the words a user acts on. A server that
// refuses the connection is, nearly always, an Ollama that has not been started yet: the raw
// "dial tcp 127.0.0.1:11434: connect: connection refused" is accurate and says neither.
func unreachable(out io.Writer, err error) string {
	if strings.Contains(err.Error(), "connection refused") {
		return tr(out, "nothing is answering there yet (for Ollama on this computer, start it with `ollama serve`)")
	}
	return err.Error()
}

// chooseAnchor asks what decides PASS. This is the question that makes the agent
// what it is: without a validator it refuses to run, so the wizard either takes a
// real command or records the explicit "no check yet".
func (s *session) chooseAnchor(ctx context.Context, preset string, presetArgs []string) (anchorChoice, error) {
	if preset != "" {
		return anchorChoice{command: preset, args: presetArgs}, nil
	}

	printStep(s.out, stepCheck, "How should motita check that a task is really done?")
	printInfo(s.out, "motita never takes the model's word for it: only this check can declare a task done.")
	ask := func() *menu {
		s.say("")
		return s.showMenu(
			[]string{"Detect it from the project", "A command I choose", "No check for now"},
			[]string{"recommended: make test, go test, npm test...", "for example: make test",
				"just trying it out: tasks are unverified"})
	}
	m := ask()

	for attempt := 0; attempt < 3; attempt++ {
		answer, err := s.choose(ctx, "Check [1]:", m)
		if err != nil {
			return anchorChoice{}, err
		}
		switch answer {
		case "", "1":
			// The detected gate: nothing is hardcoded, because the gate comes from
			// the project at run time. A project that wants to be explicit writes
			// .motita/anchor.
			return anchorChoice{auto: true}, nil
		case "2":
			a, err := s.askAnchorCommand(ctx)
			if !errors.Is(err, errBack) {
				return a, err
			}
			m = ask()
			attempt--
		case "3":
			// "Always pass" is recorded as NO anchor, not as a command that cannot fail.
			// The agent then refuses to declare PASS and says why, which is the honest
			// shape of "I am just trying this out" — see render.go for the measurement
			// that made this a defect rather than a preference.
			return anchorChoice{}, nil
		default:
			s.say(chooseOneTwoThree)
		}
	}
	return anchorChoice{}, fmt.Errorf("no valid check after three attempts")
}

// askAnchorCommand asks for the command that decides PASS; an empty answer takes make test.
func (s *session) askAnchorCommand(ctx context.Context) (anchorChoice, error) {
	cmd, err := s.ask(ctx, "Command to run as the check [make test]:")
	if err != nil {
		return anchorChoice{}, err
	}
	if cmd == "" {
		return anchorChoice{command: "make", args: []string{"test"}}, nil
	}
	parts := strings.Fields(cmd)
	return anchorChoice{command: parts[0], args: parts[1:]}, nil
}

// anchorChoice is what the wizard decided about the validator.
//
// Three outcomes, and they are not variations of one: a gate DISCOVERED from the
// project, a gate NAMED by the user, and NO gate at all. Modelling them as one makes
// "no gate" and "a gate I have not decided yet" the same value, which is exactly the
// confusion that let `command: "true"` be written as an anchor.
type anchorChoice struct {
	auto    bool
	command string
	args    []string
}

// describe says what the check is, for the review, in the language of out.
func (a anchorChoice) describe(out io.Writer) string {
	switch {
	case a.auto:
		return tr(out, "detected from each project")
	case a.command != "":
		return strings.Join(append([]string{a.command}, a.args...), " ")
	default:
		return colYellow + tr(out, "none yet: tasks are reported as unverified") + colReset
	}
}

// chooseOllamaHost asks whether Ollama runs on the user's own machine or is
// Ollama Cloud. Only the cloud needs a key: a local server takes none, and the
// wizard used to demand one anyway, so a local Ollama could not be configured.
func (s *session) chooseOllamaHost(ctx context.Context, p Provider) (string, error) {
	s.connectHeader(p)
	ask := func() *menu {
		s.say("%sWhere does Ollama run?", indent)
		return s.showMenu(
			[]string{"On this computer or my network", "Ollama Cloud", "Another address"},
			[]string{"http://localhost:11434 · free, no key", "https://ollama.com · needs a key", "a URL ending in /v1"})
	}
	m := ask()
	for attempt := 0; attempt < 3; attempt++ {
		answer, err := s.choose(ctx, "Ollama [1]:", m)
		if err != nil {
			return "", err
		}
		switch answer {
		case "", "1":
			return "http://localhost:11434/v1", nil
		case "2":
			return "https://ollama.com/v1", nil
		case "3":
			u, ok, err := s.askOllamaURL(ctx)
			if errors.Is(err, errBack) {
				s.say("")
				m = ask()
				attempt--
				continue
			}
			if err != nil || ok {
				return u, err
			}
		default:
			s.say(chooseOneTwoThree)
		}
	}
	return "", fmt.Errorf("no valid Ollama host after three attempts")
}

// askOllamaURL asks for the address of an Ollama server. ok is false, with a word to the user,
// when the answer is not an http(s) URL.
func (s *session) askOllamaURL(ctx context.Context) (u string, ok bool, err error) {
	u, err = s.ask(ctx, "Ollama base URL (ending in /v1):")
	if err != nil {
		return "", false, err
	}
	if strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") {
		return strings.TrimRight(u, "/"), true, nil
	}
	s.say("    A URL must start with http:// or https://.")
	return "", false, nil
}

// chooseBaseURL asks for the API endpoint. OpenAI-compatible providers need this
// because the same protocol is spoken by many hosts (OpenAI, Groq, OpenRouter,
// DeepSeek, LM Studio, etc.).
func (s *session) chooseBaseURL(ctx context.Context, p Provider) (string, error) {
	s.connectHeader(p)
	s.say("%sPress Enter to use %s itself, or paste the address of any compatible service:", indent, p.Short)
	examples := []string{"https://api.groq.com/openai/v1", "https://openrouter.ai/api/v1", "https://api.deepseek.com/v1"}
	for _, u := range examples {
		printInfo(s.out, "  %s", u)
	}

	defaultURL := p.DefaultBaseURL
	for attempt := 0; attempt < 3; attempt++ {
		answer, err := s.ask(ctx, fmt.Sprintf(tr(s.out, "API base URL [%s]:"), defaultURL))
		if err != nil {
			return "", err
		}
		if answer == "" {
			return defaultURL, nil
		}
		u := strings.ToLower(answer)
		if strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") {
			return strings.TrimRight(answer, "/"), nil
		}
		s.say("    A URL must start with http:// or https://.")
	}
	return "", fmt.Errorf("no valid API base URL after three attempts")
}

// credentialsPathFor returns the credentials file that goes next to a
// configuration: same directory, same base name, .env extension. It is the
// loader's own definition, so the file the wizard writes is the one it reads.
func credentialsPathFor(configPath string) string {
	return config.CredentialsPath(configPath)
}

// renderCredentials writes a file the user can source. It is a shell script so
// that sourcing it is the whole setup elsewhere; motita itself reads it on its own.
func renderCredentials(envKey, key string) string {
	return fmt.Sprintf(
		"# Generated by motita config. This file holds a secret: keep it\n"+
			"# out of the repository and out of any backup you share.\n"+
			"# motita reads it automatically. Other tools can load it with:  source %s\n"+
			"export %s=%s\n",
		"<this file>", envKey, shellQuote(key))
}

// shellQuote makes a value safe to put in an export line, so a key containing a
// space or a quote cannot break the file.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// The filesystem operations are indirected so their failure branches can be
// tested: filling a disk or winning a race inside a unit test is not reasonable,
// and an untested error path is where a half-written configuration would hide.
// Production uses the real functions.
var (
	createTemp = os.CreateTemp
	closeFile  = func(f *os.File) error { return f.Close() }
	chmodFile  = os.Chmod
	renameFile = os.Rename
)

// writeFileAtomicFn is the function used to write files atomically. It is a
// variable so tests can inject a failure to cover the error paths in Run.
var writeFileAtomicFn = writeFileAtomic

// writeFileAtomic writes to a temporary file in the same directory and renames it,
// so the destination is never half-written, and creates the directory if needed.
func writeFileAtomic(path string, content []byte) error {
	dir := filepath.Dir(path)
	// The directory holds the credentials and the log: owner only.
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("could not create %s: %w", dir, err)
	}
	tmp, err := createTemp(dir, ".motita-*.tmp")
	if err != nil {
		return fmt.Errorf("could not write in %s: %w", dir, err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // no-op after a successful rename

	if _, err := tmp.Write(content); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("could not write %s: %w", tmpName, err)
	}
	if err := closeFile(tmp); err != nil {
		return fmt.Errorf("could not close %s: %w", tmpName, err)
	}
	if err := chmodFile(tmpName, 0o600); err != nil {
		return fmt.Errorf("could not set the permissions of %s: %w", tmpName, err)
	}
	if err := renameFile(tmpName, path); err != nil {
		return fmt.Errorf("could not move %s into place: %w", tmpName, err)
	}
	return nil
}
