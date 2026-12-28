package tui

import (
	"context"
	"strings"
	"testing"

	"github.com/madkoding/motita/internal/agent"
	"github.com/madkoding/motita/internal/i18n"
)

// reviewed is sampleAgents with the reviews of an ultracode run on the main agent's row.
func reviewed(reviews ...agent.ReviewInfo) []agent.AgentInfo {
	agents := sampleAgents()
	agents[0].Reviews = reviews
	return agents
}

// everyOutcome is a review with a finding in each state.
func everyOutcome() agent.ReviewInfo {
	r := agent.ReviewInfo{Round: 1, Done: true, Reviewers: 3, Missing: []string{"safety"}, Edited: true}
	for _, o := range []string{agent.FindingChecking, agent.FindingRefuted, agent.FindingNotPassedOn, agent.FindingSentBack,
		agent.FindingFixed, agent.FindingFoundAgain, agent.FindingNotChecked, agent.FindingOpen} {
		r.Findings = append(r.Findings, agent.FindingInfo{Title: "defect " + o, Outcome: o})
	}
	r.Findings[0].File, r.Findings[0].Severity, r.Findings[0].Detail = "a.go:3", "high", "it fails\non an empty list"
	r.Findings[0].FoundBy, r.Findings[0].Unchecked = []string{"correctness", "safety"}, true
	r.Findings[1].Why = "the list is never empty"
	return r
}

func TestThePanelSaysWhatBecameOfEachFinding(t *testing.T) {
	tui := agentsTUI(reviewed(everyOutcome()))
	text := strings.Join(tui.agentsLines(110), "\n")
	for _, want := range []string{
		"Review 1 " + glyphMid + " 8 findings " + glyphMid + " did not finish: safety " + glyphMid + " the change was edited after it",
		"defect checking (a.go:3) " + glyphMid + " correctness, safety",
		"being checked", "refuted", "not passed on", "sent back to be fixed", "fixed", "found again", "not checked again",
		"left open", "/agents review reads them in full",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the panel lacks %q:\n%s", want, text)
		}
	}
	for _, narrow := range []int{80, 30, 12} {
		for _, l := range tui.agentsLines(narrow) {
			if visibleLen(l) > narrow+leftMargin {
				t.Errorf("width %d: a row overflows (%d): %q", narrow, visibleLen(l), l)
			}
		}
	}
	// However narrow the panel, the row keeps how the finding ended.
	if narrow := strings.Join(tui.agentsLines(40), "\n"); !strings.Contains(narrow, "sent back to be fixed") {
		t.Errorf("the outcome was cut:\n%s", narrow)
	}
}

// A review that found nothing says so, and never looks clean when a reviewer did not finish.
func TestAReviewWithNoFindings(t *testing.T) {
	for want, r := range map[string]agent.ReviewInfo{
		"Review 2 " + glyphMid + " the reviewers are reading": {Round: 2, Reviewers: 3},
		"Review 1 " + glyphMid + " nothing found":             {Round: 1, Done: true, Reviewers: 3},
		"Review 1 " + glyphMid + " nothing found by the ones that finished " + glyphMid + " did not finish: safety": {
			Round: 1, Done: true, Reviewers: 3, Missing: []string{"safety"}},
		"Review 1 " + glyphMid + " NOT reviewed: no reviewer finished": {Round: 1, Done: true, Reviewers: 1,
			Missing: []string{"safety"}},
	} {
		tui := agentsTUI(reviewed(r))
		lines := tui.agentsLines(100)
		if last := lines[len(lines)-1]; !strings.HasSuffix(strings.TrimSpace(last), want) {
			t.Errorf("got %q, want %q", last, want)
		}
	}
}

func TestOneFindingIsCountedInTheSingular(t *testing.T) {
	tui := agentsTUI(reviewed(agent.ReviewInfo{Round: 1, Done: true, Reviewers: 3,
		Findings: []agent.FindingInfo{{Title: "x", Outcome: agent.FindingFixed}}}))
	if text := strings.Join(tui.agentsLines(100), "\n"); !strings.Contains(text, "1 finding\n") {
		t.Errorf("panel:\n%s", text)
	}
}

// The panel has room for one line of an agent's account: the rest is read with /agents and its name.
func TestAnAgentIsReadInFull(t *testing.T) {
	tui := agentsTUI(sampleAgents())
	if text := strings.Join(tui.agentsLines(100), "\n"); strings.Count(text, "/agents a") != 1 ||
		!strings.Contains(text, "/agents a2 reads it all") {
		t.Errorf("only an account longer than its line offers the rest:\n%s", text)
	}
	commandActions["/agents"](tui, context.Background(), " A2 ")
	want := "a2 " + glyphMid + " update the docs " + glyphMid + " passed " + glyphMid + " 1m23s " + glyphMid + " 900 tok\n" +
		"motita/sub/a2\n\nREADME and REFERENCE updated\nsecond line"
	if got := lastMessage(tui); got != want || tui.agentsOpen {
		t.Errorf("open=%v, got\n%s\nwant\n%s", tui.agentsOpen, got, want)
	}
	commandActions["/agents"](tui, context.Background(), "a1")
	if got := lastMessage(tui); !strings.HasSuffix(got, "It has not said what it did yet.") {
		t.Errorf("an agent at work: %q", got)
	}
	commandActions["/agents"](tui, context.Background(), "a9")
	if got := lastMessage(tui); got != "No agent is called a9 here. They are: main, a1, a2, a3, a4" {
		t.Errorf("an unknown one: %q", got)
	}
}

func TestTheReviewIsReadInFull(t *testing.T) {
	tui := agentsTUI(reviewed(everyOutcome(), agent.ReviewInfo{Round: 2, Done: true, Reviewers: 3}))
	commandActions["/agents"](tui, context.Background(), "review")
	got := lastMessage(tui)
	for _, want := range []string{
		"Review 1 " + glyphMid + " 8 findings",
		"1. defect checking (a.go:3) [high]: being checked\nfound by: correctness, safety\nno second agent confirmed it\nit fails\non an empty list",
		"2. defect refuted: refuted\nwhy: the list is never empty",
		"Review 2 " + glyphMid + " nothing found",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the review lacks %q:\n%s", want, got)
		}
	}
	tui = agentsTUI(sampleAgents())
	commandActions["/agents"](tui, context.Background(), "review")
	if got := lastMessage(tui); !strings.HasPrefix(got, "No review yet") {
		t.Errorf("with no review: %q", got)
	}
}

// What an agent wrote never reaches the terminal as an instruction.
func TestTheReviewEscapesControls(t *testing.T) {
	bad := agent.FindingInfo{Title: "t\x1b[2J", File: "f\x1b[2J", Detail: "d\x1b[2J", Why: "w\x1b[2J", Outcome: "new\x1b[2J"}
	agents := reviewed(agent.ReviewInfo{Round: 1, Done: true, Reviewers: 3, Findings: []agent.FindingInfo{bad}})
	agents[2].Summary = "s\x1b[2J\nmore"
	tui := agentsTUI(agents)
	text := strings.Join(tui.agentsLines(100), "\n")
	for _, what := range []string{"review", "a2"} {
		commandActions["/agents"](tui, context.Background(), what)
		text += lastMessage(tui)
	}
	if strings.Contains(text, "\x1b[2J") {
		t.Errorf("a control sequence got through: %q", text)
	}
}

func TestTheReviewIsInTheReadersLanguage(t *testing.T) {
	tui := agentsTUI(reviewed(everyOutcome(), agent.ReviewInfo{Round: 2}, agent.ReviewInfo{Round: 3, Done: true, Reviewers: 3},
		agent.ReviewInfo{Round: 4, Done: true, Reviewers: 3, Missing: []string{"correctness"}}))
	tui.Lang = i18n.ES
	commandActions["/agents"](tui, context.Background(), "review")
	text := strings.Join(tui.agentsLines(200), "\n") + lastMessage(tui)
	for _, want := range []string{
		"corregido", "refutado", "quedó abierto", "devuelto para corregir", "encontrado otra vez", // spanish-fixture: the outcomes
		"sin volver a comprobar", "no se envió", "en comprobación", // spanish-fixture: the outcomes
		"no terminó: seguridad", "por qué:", "encontrado por: corrección, seguridad", // spanish-fixture: the review's words
	} {
		if !strings.Contains(text, want) {
			t.Errorf("lacks %q:\n%s", want, text)
		}
	}
	for _, english := range []string{"Review", "finding", "finish", "reviewer"} {
		if strings.Contains(text, english) {
			t.Errorf("%q was left in English:\n%s", english, text)
		}
	}
}

func TestTheReviewIsColouredByOutcome(t *testing.T) {
	tui := agentsTUI(reviewed(everyOutcome()))
	tui.NoColor = false
	if text := strings.Join(tui.agentsLines(110), "\n"); !strings.Contains(text, tui.color(colWarning, 0, "left open")) ||
		!strings.Contains(text, tui.color(colSuccess, 0, "fixed")) {
		t.Errorf("panel: %q", text)
	}
}
