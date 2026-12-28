package agent

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/madkoding/motita/internal/redact"
)

// WHAT BECAME OF EACH FINDING OF AN ULTRACODE REVIEW, as the interfaces show it.
//
// A review that only says how many agents looked cannot be checked by the person who pays for it.
// So the main agent's row carries every review of the change (AgentInfo.Reviews): which reviewers
// did not finish, what the others found, who found it, and how each finding ended.
//
// An outcome says only what the program knows. A finding is "fixed" when the NEXT review read the
// change again and reported it gone, never because the run said so; one edited after the last review
// is "not checked again". What a finding quotes is masked before it is shown; the run that has to fix
// it gets it whole.

// What became of a finding.
const (
	FindingChecking    = "checking"          // another agent is trying to refute it
	FindingRefuted     = "refuted"           // that agent showed it is wrong: it was dropped
	FindingNotPassedOn = "not_passed_on"     // over the most one review hands on
	FindingSentBack    = "sent_back"         // it stands, and the run is dealing with it
	FindingFixed       = "fixed"             // the next review found it gone
	FindingFoundAgain  = "found_again"       // the next review found it still there
	FindingNotChecked  = "not_checked_again" // no review says what became of it after the edits
	FindingOpen        = "open"              // it stands, and the run left the change as it was
)

// ReviewInfo is one review of a run's change.
type ReviewInfo struct {
	Round int  `json:"round"`
	Done  bool `json:"done"`
	// Reviewers is how many were asked to read it.
	Reviewers int `json:"reviewers"`
	// Missing are the reviewers that did not finish, by their lens: with any here, a review that
	// found nothing is not a clean one.
	Missing []string `json:"missing,omitempty"`
	// Edited says the change was edited after this review and nobody reviewed it again.
	Edited   bool          `json:"edited,omitempty"`
	Findings []FindingInfo `json:"findings,omitempty"`
}

// FindingInfo is one problem a review found.
type FindingInfo struct {
	Title    string `json:"title"`
	File     string `json:"file,omitempty"`
	Severity string `json:"severity,omitempty"`
	Detail   string `json:"detail,omitempty"`
	// FoundBy are the reviewers that reported it, by their lens; none when it is not known.
	FoundBy []string `json:"found_by,omitempty"`
	Outcome string   `json:"outcome"`
	// Why is what the agent that ruled on it said.
	Why string `json:"why,omitempty"`
	// Unchecked says no second agent confirmed it.
	Unchecked bool `json:"unchecked,omitempty"`
}

// shownDetailSize bounds a finding's detail: the list of agents is sent whole at every change.
const shownDetailSize = 800

// shownLine is a line an agent wrote as a person is shown it. Secrets are masked before the lines
// are joined: some are only recognised at the start of one.
func shownLine(s string, n int) string { return truncate(collapse(redact.String(s)), n) }

// shown is the finding as a person sees it.
func (f ultraFinding) shown() FindingInfo {
	return FindingInfo{Title: shownLine(f.Title, 200), File: shownLine(f.File, 200), Severity: shownLine(f.Severity, 20),
		Detail: truncate(redact.String(strings.TrimSpace(f.Detail)), shownDetailSize), Unchecked: f.unchecked}
}

// ultraLog changes the review under way in the log, and shows it.
func (a *Agent) ultraLog(change func(r *ReviewInfo)) {
	if n := len(a.ultra.log); n > 0 {
		change(&a.ultra.log[n-1])
		a.ultraPublish()
	}
}

// ultraPublish puts the log on the main agent's row.
func (a *Agent) ultraPublish() {
	log := slices.Clone(a.ultra.log)
	for i := range log {
		log[i].Findings = slices.Clone(log[i].Findings)
	}
	a.fleet.update(a.member, func(m *fleetMember) { m.reviews = log })
}

// ultraShow puts what a review found in the log: found is checked next, and over goes no further.
func (a *Agent) ultraShow(found, over []ultraFinding) {
	a.ultraLog(func(r *ReviewInfo) {
		add := func(list []ultraFinding, outcome string) {
			for _, f := range list {
				info := f.shown()
				info.Outcome = outcome
				for _, lens := range ultraLenses {
					named := func(s string) bool { return strings.EqualFold(strings.TrimSpace(s), lens.name) }
					if slices.ContainsFunc(f.Reviewers, named) && !slices.Contains(r.Missing, lens.name) {
						info.FoundBy = append(info.FoundBy, lens.name)
					}
				}
				r.Findings = append(r.Findings, info)
			}
		}
		add(found, FindingChecking)
		add(over, FindingNotPassedOn)
	})
}

// ultraRule writes in the log what the agent that tried to refute the findings left of them.
func (a *Agent) ultraRule(found []ultraFinding) {
	a.ultraLog(func(r *ReviewInfo) {
		for _, f := range found {
			info := &r.Findings[f.at]
			info.Outcome, info.Why, info.Unchecked = FindingSentBack, shownLine(f.why, 300), f.unchecked
			if f.fell {
				info.Outcome = FindingRefuted
			}
		}
	})
}

// ultraEarlier writes in the log what this review says of the findings the one before it handed back.
func (a *Agent) ultraEarlier(found ultraFindings) {
	u := a.ultra
	if len(u.open) == 0 || len(u.log) < 2 {
		return
	}
	before := u.log[len(u.log)-2].Findings
	for _, v := range found.Earlier {
		if v.Number < 1 || v.Number > len(u.open) {
			continue
		}
		f := u.open[v.Number-1]
		listed := func(n ultraFinding) bool { return strings.EqualFold(collapse(n.Title), collapse(f.Title)) }
		info := &before[f.at]
		switch {
		case !v.Fixed:
			info.Outcome, info.Why = FindingFoundAgain, shownLine(v.Why, 300)
		case slices.ContainsFunc(found.Findings, listed):
			// A reply that calls it fixed and lists it again does not show it fixed.
			info.Outcome, info.Why = FindingFoundAgain, ""
		default:
			info.Outcome, info.Why = FindingFixed, shownLine(v.Why, 300)
		}
	}
	a.ultraPublish()
}

// ultraReviewed closes the review under way. What the one before it handed back and this one did not
// rule on was not checked again.
func (a *Agent) ultraReviewed() {
	log := a.ultra.log
	for i := range log[:len(log)-1] {
		log[i].settle(FindingNotChecked)
	}
	a.ultraLog(func(r *ReviewInfo) {
		r.Done = true
		// Reports handed on as written had nobody to refute them.
		for i := range r.Findings {
			if r.Findings[i].Outcome == FindingChecking {
				r.Findings[i].Outcome = FindingSentBack
			}
		}
	})
}

// settle gives the findings still being dealt with their last outcome.
func (r *ReviewInfo) settle(outcome string) {
	for i := range r.Findings {
		if r.Findings[i].Outcome == FindingSentBack {
			r.Findings[i].Outcome = outcome
		}
	}
}

// ultraClose records how the last review was left once no other follows it.
func (a *Agent) ultraClose(outcome string, edited bool) {
	a.ultraLog(func(r *ReviewInfo) {
		r.settle(outcome)
		r.Edited = edited
	})
}

// ultraSettle closes the log of a run that ended without another claim of done: out of rounds,
// cancelled, or stopped by an error. A run that passed was settled when it claimed to be done.
func (a *Agent) ultraSettle(ctx context.Context, passed bool) {
	if a.ultra == nil || len(a.ultra.log) == 0 || passed {
		return
	}
	outcome, edited := FindingOpen, false
	tree, ok := verdictFingerprint(context.WithoutCancel(ctx), a.cfg.Agent.WorkspaceDir)
	if ok && tree != a.ultra.seen {
		outcome, edited = FindingNotChecked, true
	}
	a.ultraClose(outcome, edited)
}

// ultraList numbers findings, one to a line.
func ultraList(found []ultraFinding) string {
	var b strings.Builder
	for i, f := range found {
		fmt.Fprintf(&b, "%d. %s\n", i+1, f.line())
	}
	return b.String()
}

// ultraEarlierBrief is what a reviewer is told of the findings the last review handed back, "" when
// there are none.
func ultraEarlierBrief(earlier []ultraFinding) string {
	if len(earlier) == 0 {
		return ""
	}
	return "\nAn earlier review of this change found the problems below, and the change was edited since. Look at each " +
		"one too, whatever else you look for, and say by its number whether it is fixed or still there and what shows it:\n" +
		ultraList(earlier)
}

// ultraEarlierAsk is what the call that sorts the reports is asked of those findings.
func ultraEarlierAsk(earlier []ultraFinding) string {
	if len(earlier) == 0 {
		return ""
	}
	return "\n\nThe reviewers were also told to look again at the EARLIER FINDINGS below. Add to the object what the " +
		"reports say of each:\n" + `"earlier": [{"number": 1, "fixed": true, "why": "in one line"}]` +
		"\nOne is fixed only when a report shows that it is gone and none says it is still there. One that is still there " +
		"also goes in \"findings\". Leave out a number no report speaks of.\n\n## EARLIER FINDINGS\n" + ultraList(earlier)
}
