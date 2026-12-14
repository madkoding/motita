package intent

import (
	"context"
	"errors"
	"testing"
	"time"
)

func answer(text string, err error) Completer {
	return func(context.Context, string, string) (string, error) { return text, err }
}

func TestRefineLetsTheModelDecideWhatTheRulesAlreadyGuessed(t *testing.T) {
	for _, tc := range []struct{ text, answer, kind string }{
		{"Check if the tests pass", `{"kind":"task"}`, KindTask},
		{"how does it work?", `{"kind":"task"}`, KindTask},
		{"the cache", `{"kind":"plan"}`, KindPlan},
	} {
		d := Refine(context.Background(), Classify(tc.text), answer(tc.answer, nil))
		if d.Kind != tc.kind || d.Source != SourceModel || d.Reason != "model" {
			t.Errorf("%q: Refine = %+v, want the model's %s", tc.text, d, tc.kind)
		}
	}
}

func TestRefineNeverAsksAboutAnExplicitModeOrNothing(t *testing.T) {
	called := false
	spy := func(context.Context, string, string) (string, error) {
		called = true
		return `{"kind":"task"}`, nil
	}
	for _, text := range []string{"/plan fix it", "/task how?", "", "   "} {
		if d := Refine(context.Background(), Classify(text), spy); d.Source == SourceModel {
			t.Errorf("%q: the model overrode it: %+v", text, d)
		}
	}
	if called {
		t.Error("the model was asked about an explicit mode or an empty message")
	}
	if d := Refine(context.Background(), Classify("hola"), nil); d.Source != SourceDefault {
		t.Errorf("without a model the rules' guess stays: %+v", d)
	}
}

func TestRefineTakesTheModelsKind(t *testing.T) {
	d := Refine(context.Background(), Classify("the cache"), answer("sure: {\"kind\": \"PLAN\"} done", nil))
	if d.Kind != KindPlan || d.Source != SourceModel || d.Prompt != "the cache" {
		t.Errorf("Refine = %+v", d)
	}
	if got := d.Note(); got != "mode: plan (model)" {
		t.Errorf("Note() = %q", got)
	}
}

// TestRefineDoesNotAskWhenTheRulesAreSure: a go-ahead, a problem report, a report that says it
// does not follow what happens, an order with a clear verb and an ask to look into something
// broken keep the rules' reading, and the model is not asked (G4): "dale" read as a plan by the
// model left the approved plan unrun, and asking about "fix the bug" only delayed the turn.
func TestRefineDoesNotAskWhenTheRulesAreSure(t *testing.T) {
	called := false
	spy := func(context.Context, string, string) (string, error) {
		called = true
		return `{"kind":"plan"}`, nil
	}
	for _, tc := range []struct{ text, reason string }{
		{"dale", ReasonGoAhead},
		{"ok, do it", ReasonGoAhead},
		{"the tests are failing", ReasonProblem},
		{"the build is broken and I don't understand", ReasonUnderstand},
		{"revisa por qué falla el build", ReasonLooksIntoProblem}, // spanish-fixture: classifier input
		{"Fix the bug in the login", `action "fix"`},
		{"Agrega tests y haz commit", `action "agrega"`}, // spanish-fixture: classifier input
		{"can you check the logs and fix the timeout?", `action "fix"`},
	} {
		rules := Classify(tc.text)
		if rules.Reason != tc.reason {
			t.Fatalf("%q: Classify = %+v, want reason %q", tc.text, rules, tc.reason)
		}
		if d := Refine(context.Background(), rules, spy); d != rules {
			t.Errorf("%q: Refine = %+v, want the rules' %+v", tc.text, d, rules)
		}
	}
	if called {
		t.Error("the model was asked about a message the rules were sure of")
	}
}

// TestRefineKeepsAGoAheadTheModelContradicts: a go-ahead that does reach the model (one not
// decided by the rules) stays a task whatever the model answers.
func TestRefineKeepsAGoAheadTheModelContradicts(t *testing.T) {
	in := Decision{KindTask, "dale", SourceDefault, ReasonGoAhead}
	for _, kind := range []string{KindPlan, KindTask} {
		d := Refine(context.Background(), in, answer(`{"kind":"`+kind+`"}`, nil))
		if d.Kind != KindTask || d.Source != SourceModel || d.Reason != ReasonGoAhead {
			t.Errorf("model %s: Refine = %+v", kind, d)
		}
	}
}

func TestRefineKeepsTheRulesGuessWhenTheModelFails(t *testing.T) {
	for name, c := range map[string]Completer{
		"error":      answer("", errors.New("down")),
		"error+json": answer(`{"kind":"plan"}`, errors.New("down")),
		"no json":    answer("plan", nil),
		"bad json":   answer("{kind}", nil),
		"other kind": answer(`{"kind":"chat"}`, nil),
		"reversed":   answer("} {", nil),
	} {
		t.Run(name, func(t *testing.T) {
			d := Refine(context.Background(), Classify("the cache"), c)
			if d.Source != SourceFallback || d.Kind != KindTask || d.Reason != "default" {
				t.Errorf("Refine = %+v", d)
			}
			if got := d.Note(); got != "mode: task (default; the model did not decide)" {
				t.Errorf("Note() = %q", got)
			}
			q := Refine(context.Background(), Classify("how does it work?"), c)
			if q.Kind != KindPlan || q.Reason != "question" || q.Source != SourceFallback {
				t.Errorf("a question the model failed on: %+v", q)
			}
		})
	}
}

// TestCorpusGoesThroughTheModel: every corpus message the rules are not sure of is the model's to
// decide (its answer is taken over theirs), the rest keep the rules' reading, and where the model
// fails the rules still place it right.
func TestCorpusGoesThroughTheModel(t *testing.T) {
	flip := map[string]string{KindPlan: KindTask, KindTask: KindPlan}
	for _, c := range readCorpus(t) {
		rules := Classify(c.text)
		d := Refine(context.Background(), rules, answer(`{"kind":"`+flip[c.kind]+`"}`, nil))
		if sure(rules) {
			if d != rules {
				t.Errorf("%q: the model overrode a sure rule: %+v", c.text, d)
			}
			continue
		}
		if d.Kind != flip[c.kind] || d.Source != SourceModel {
			t.Errorf("%q: the model did not decide: %+v", c.text, d)
		}
		d = Refine(context.Background(), rules, answer("", context.DeadlineExceeded))
		if d.Kind != c.kind || d.Source != SourceFallback {
			t.Errorf("%q: the fallback = %+v, want %s", c.text, d, c.kind)
		}
	}
}

func TestCorrectsCountsTheSameMessageSentToTheOtherMode(t *testing.T) {
	guess := Classify("how does the cache work?")
	for _, tc := range []struct {
		prev Decision
		next string
		want bool
	}{
		{guess, "/task how does the cache work?", true},
		{guess, "/plan how does the cache work?", false},
		{guess, "/task something else", false},
		{guess, "fix it", false},
		{Classify("/plan x"), "/task x", false},
		{Decision{}, "/task x", false},
	} {
		if got := Corrects(tc.prev, Classify(tc.next)); got != tc.want {
			t.Errorf("Corrects(%+v, %q) = %v, want %v", tc.prev, tc.next, got, tc.want)
		}
	}
}

// TestGateRestsTheModelAfterAFailure: a model that failed is not asked again for ModelRest, so a
// provider that times out holds one turn, not every turn; after the rest it is asked again.
func TestGateRestsTheModelAfterAFailure(t *testing.T) {
	now := time.Unix(1000, 0)
	g := &Gate{Now: func() time.Time { return now }}
	if g.Wrap(nil) != nil {
		t.Fatal("no model must stay no model")
	}
	calls, fail := 0, true
	c := g.Wrap(func(context.Context, string, string) (string, error) {
		calls++
		if fail {
			return "", context.DeadlineExceeded
		}
		return `{"kind":"plan"}`, nil
	})
	if _, err := c(context.Background(), "", ""); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("first call: %v", err)
	}
	fail = false
	now = now.Add(ModelRest / 2)
	if _, err := c(context.Background(), "", ""); !errors.Is(err, ErrResting) || calls != 1 {
		t.Fatalf("resting call: %v, %d calls", err, calls)
	}
	now = now.Add(ModelRest)
	if out, err := c(context.Background(), "", ""); err != nil || calls != 2 || out == "" {
		t.Fatalf("after the rest: %q %v, %d calls", out, err, calls)
	}
	if _, err := c(context.Background(), "", ""); err != nil || calls != 3 {
		t.Fatalf("a good answer does not rest the model: %v, %d calls", err, calls)
	}
}

// TestGateIsTheZeroValue: the zero Gate uses the wall clock and does not rest a model that
// answers.
func TestGateIsTheZeroValue(t *testing.T) {
	var g Gate
	c := g.Wrap(answer(`{"kind":"task"}`, nil))
	for range 2 {
		if _, err := c(context.Background(), "", ""); err != nil {
			t.Fatal(err)
		}
	}
}

// TestRefineStillAsksWhenTheRulesGuess: a message the rules read only from a sign of a plan, a
// question or nothing at all is still the model's to decide.
func TestRefineStillAsksWhenTheRulesGuess(t *testing.T) {
	for _, text := range []string{"Check if the tests pass", "how does it work?", "the cache", "revisa el PR 12"} {
		if d := Refine(context.Background(), Classify(text), answer(`{"kind":"task"}`, nil)); d.Source != SourceModel {
			t.Errorf("%q: the model was not asked: %+v", text, d)
		}
	}
}
