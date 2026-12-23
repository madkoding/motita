package onboard

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/madkoding/motita/internal/i18n"
)

// setupKeys runs the setup with the keyboard and fails the test when it does not finish.
func setupKeys(t *testing.T, keys string) (string, Result) {
	t.Helper()
	out, res, err := runKeys(context.Background(), t, keys, &fakeKeys{})
	if err != nil {
		t.Fatalf("Run: %v\n%s", err, stripANSI(out))
	}
	return stripANSI(out), res
}

// savedConfig is the configuration a finished setup wrote.
func savedConfig(t *testing.T, res Result) string {
	t.Helper()
	b, err := os.ReadFile(res.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Escape goes back one question, over the ones that had nothing to ask, and out of the first one.
func TestEscapeGoesBackOneQuestion(t *testing.T) {
	out, res := setupKeys(t, "anthropic\rsk-ant-0123456789\r"+
		esc+esc+ // from the model to the key, and over the endpoint to the provider
		"openai\r\rsk-1\r"+ // another one, at its own address
		"\r\r\r")
	if res.Provider.ID != "openai" || strings.Count(out, "Which AI provider") != 2 {
		t.Errorf("provider %q\n%s", res.Provider.ID, out)
	}

	if _, _, err := runKeys(context.Background(), t, "\x1b", &fakeKeys{}); !errors.Is(err, ErrCancelled) {
		t.Errorf("Escape at the first question: %v", err)
	}
}

// A key typed for one provider is not kept when the user goes back and picks another.
func TestAKeyDoesNotFollowToAnotherProvider(t *testing.T) {
	_, res := setupKeys(t, "anthropic\rsk-ant-0123456789\r"+esc+esc+"claude-code\r\r\r\r")
	if res.Provider.ID != "claude-code" || res.CredentialsPath != "" {
		t.Errorf("res = %+v", res)
	}
}

// Escape from a question inside a choice goes back to the choice.
func TestEscapeFromTheSecondHalfOfAChoice(t *testing.T) {
	stubDirectAuth(t, "")
	stubModels(t, nil, errors.New("down"))
	out, res := setupKeys(t, "codex\r2\r"+esc+"1\r"+ // paste a key, no: sign in
		"\r"+ // the model
		"2\r"+esc+"3\r"+ // a command, no: no check
		"\r")
	if !res.LoggedIn || strings.Count(out, "How do you want to sign in?") != 2 ||
		!strings.Contains(savedConfig(t, res), "kind: none") {
		t.Errorf("res = %+v\n%s", res, out)
	}

	out, res = setupKeys(t, "ollama\r3\r"+esc+"1\r\r\r\r")
	if !res.Keyless || strings.Count(out, "Where does Ollama run?") != 2 {
		t.Errorf("res = %+v\n%s", res, out)
	}
	if _, _, err := runKeys(context.Background(), t, "ollama\r3\r\x03", &fakeKeys{}); !errors.Is(err, ErrCancelled) {
		t.Errorf("leaving from the address: %v", err)
	}
}

// The review lists what to change, and only that is asked again.
func TestTheReviewChangesOneAnswer(t *testing.T) {
	first := "anthropic\rsk-ant-0123456789\r\r\r"

	out, res := setupKeys(t, first+down+down+down+"\rmy-model\r\r")
	if res.Model != "my-model" || strings.Count(out, "Which AI provider") != 1 || strings.Count(out, "check that a task") != 1 {
		t.Errorf("model %q\n%s", res.Model, out)
	}

	// Escape in the middle of a change leaves the answers as the review showed them.
	_, res = setupKeys(t, first+"2\ropenai\r"+esc+esc+"\r")
	if res.Provider.ID != "anthropic" || res.CredentialsPath == "" {
		t.Errorf("res = %+v", res)
	}

	// Escape in the review is one question back: the check.
	_, res = setupKeys(t, first+esc+"3\ry\r")
	if !strings.Contains(savedConfig(t, res), "kind: none") {
		t.Error("the check was not changed")
	}

	// The words of the old question still work, and n goes through all of it.
	// The key given the first time is offered again, so it is not pasted twice.
	out, res = setupKeys(t, first+"n\r"+"anthropic\r\r\r\r"+"\r")
	if !strings.Contains(out, "go through it again") || !strings.Contains(out, "Keep the key you just gave") || res.CredentialsPath == "" {
		t.Errorf("no second pass:\n%s", out)
	}
}

// Leaving from the review, or giving it nothing it understands, writes nothing.
func TestLeavingFromTheReview(t *testing.T) {
	first := "anthropic\rsk-ant-0123456789\r\r\r"
	for keys, want := range map[string]error{
		"6\r":            ErrCancelled,
		"\x03":           ErrCancelled,
		"x\r9\r0\r":      errNoReview,
		"2\r\x03":        ErrCancelled,
		"4\r" + "\x03":   ErrCancelled,
		esc + "q" + "\r": ErrCancelled,
	} {
		_, res, err := runKeys(context.Background(), t, first+keys, &fakeKeys{})
		if !errors.Is(err, want) || res.ConfigPath != "" {
			t.Errorf("%q: res %+v, err %v", keys, res, err)
		}
	}
}

// The arrows to the sides change the language of the setup, at the first question only.
func TestTheArrowsChangeTheLanguage(t *testing.T) {
	out, res := setupKeys(t, "\x1b[C"+"anthropic\rsk-ant-0123456789\r\x1b[C\r\r\r")
	if !strings.Contains(out, "¿Qué proveedor") || !strings.Contains(savedConfig(t, res), "language: es") { // spanish-fixture: shown
		t.Errorf("not in the other language:\n%s", out)
	}
	_, res = setupKeys(t, "\x1b[C\x1bOD"+"anthropic\rsk-ant-0123456789\r\r\r\r")
	if !strings.Contains(savedConfig(t, res), "language: en") {
		t.Error("the second arrow must change it back")
	}
}

// A list longer than the screen shows a window that follows the highlight, and says what is out.
func TestALongListShowsAWindow(t *testing.T) {
	ids := make([]string, 20)
	for i := range ids {
		ids[i] = "model-" + string(rune('a'+i))
	}
	stubModels(t, ids, nil)
	out, res := setupKeys(t, "ollama\r1\r"+strings.Repeat(down, 14)+"\r\r\r")
	if res.Model != "model-o" {
		t.Errorf("model %q", res.Model)
	}
	for _, want := range []string{"↑ 0 above · ↓ 8 below", "↑ 3 above · ↓ 5 below"} {
		if !strings.Contains(out, want) {
			t.Errorf("the list lacks %q", want)
		}
	}
}

// Every way to connect is said in Spanish too.
func TestTheProvidersAreTranslated(t *testing.T) {
	for _, p := range WizardProviders() {
		if i18n.T(i18n.ES, p.Access) == p.Access {
			t.Errorf("%s: %q has no translation", p.ID, p.Access)
		}
	}
}

// stubModels answers the live catalogue with ids, or with err.
func stubModels(t *testing.T, ids []string, err error) {
	t.Helper()
	old := modelLister
	modelLister = func(context.Context, string, string) ([]string, error) { return ids, err }
	t.Cleanup(func() { modelLister = old })
}

// A question asked again starts on the answer it had, so Enter keeps it.
func TestAQuestionAskedAgainStartsOnItsAnswer(t *testing.T) {
	anthropic, _ := Lookup("anthropic")
	first := "anthropic\rsk-ant-0123456789\r" + down + "\r\r"
	_, res := setupKeys(t, first+"2\r"+"\r"+"\r"+"\r"+"\r") // the provider again: Enter all the way
	if res.Provider.ID != "anthropic" || res.Model != anthropic.Models[1].ID || res.CredentialsPath == "" {
		t.Errorf("provider %q, model %q", res.Provider.ID, res.Model)
	}
}

// Everything the lists of the setup say about a provider or a model has its Spanish.
func TestTheNotesOfTheCatalogueAreTranslated(t *testing.T) {
	providers := WizardProviders()
	_, notes := providerOptions(providers)
	for _, p := range providers {
		for _, m := range p.Models {
			notes = append(notes, m.Note)
		}
	}
	for _, note := range notes {
		if note != "" && i18n.T(i18n.ES, note) == note {
			t.Errorf("no Spanish for %q", note)
		}
	}
}

// Escape in the review walks back through every question that waited, and the answers are kept.
func TestEscapeWalksBackFromTheReview(t *testing.T) {
	first := "anthropic\rsk-ant-0123456789\r\r\r"
	out, res := setupKeys(t, first+esc+esc+esc+esc+"\r\r\r\r\r")
	if strings.Count(out, "Which AI provider") != 2 || !strings.Contains(out, "Keep the key you just gave") {
		t.Errorf("did not walk back to the first question:\n%s", out)
	}
	if res.Provider.ID != "anthropic" || res.CredentialsPath == "" {
		t.Errorf("res = %+v", res)
	}

	// Before the first question is the review again, not the way out.
	if _, res = setupKeys(t, first+esc+esc+esc+esc+esc+"\r"); res.ConfigPath == "" {
		t.Error("nothing was saved")
	}
}

// Long texts break between words, and a word that fits no line has its own.
func TestInformationIsWrappedBetweenWords(t *testing.T) {
	got := strings.Join(wrapWords("one two /a/very/long/path three", 8), "|")
	if got != "one two|/a/very/long/path|three" {
		t.Errorf("wrapWords = %q", got)
	}
}
