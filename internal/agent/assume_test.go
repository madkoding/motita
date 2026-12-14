package agent

import "testing"

// TestSeveralGapsWithDefaultsDoNotStopTheTurn: two questions that each say what will be done go
// on, and every default is the one reported; one question without a default is still asked.
func TestSeveralGapsWithDefaultsDoNotStopTheTurn(t *testing.T) {
	r := &taskRun{a: &Agent{}}
	r.a.cfg.Agent.AssumeFirst = true
	r.res.Assumption = "uso la carpeta actual"
	r.res.Questions = []AskItem{{Text: "¿Qué carpeta?", Assumption: "uso la carpeta actual"},
		{Text: "¿Con tests?", Assumption: "agrego tests"}}
	if !r.shouldAssume() {
		t.Fatal("every gap has a default: the turn must go on")
	}
	if got := r.assumed(); got != "uso la carpeta actual; agrego tests" {
		t.Errorf("assumed = %q", got)
	}
	r.res.Questions[1].Assumption = ""
	if r.shouldAssume() {
		t.Error("a gap with no default must be asked")
	}
	r.res.Questions = r.res.Questions[:1]
	if got := r.assumed(); got != "uso la carpeta actual" {
		t.Errorf("one gap: assumed = %q", got)
	}
	r.a.cfg.Agent.AssumeFirst = false
	if r.shouldAssume() {
		t.Error("assume_first off asks every time")
	}
}
