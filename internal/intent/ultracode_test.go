package intent

import "testing"

// Ultracode asks for a task: what the rules guessed gives way to it, and what the person decided
// (a mode by name, a go-ahead to a plan) does not.
func TestForUltracode(t *testing.T) {
	for message, want := range map[string]Decision{
		"how does the cache work?":       {KindTask, "how does the cache work?", SourceExplicit, ReasonUltracode},
		"/plan how does the cache work?": {KindPlan, "how does the cache work?", SourceExplicit, ""},
		"go ahead":                       {KindTask, "go ahead", "", ReasonGoAhead},
		" ":                              {},
	} {
		d := Classify(message)
		got := ForUltracode(d)
		if want.Reason == "" {
			want = d
		}
		if want.Source == "" {
			want.Source = d.Source
		}
		if got != want {
			t.Errorf("%q: %+v, want %+v", message, got, want)
		}
	}
}
