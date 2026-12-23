package policy

import (
	"fmt"

	"github.com/madkoding/motita/internal/protect"
)

// What changes when the person let the agent reach the whole disk (Mode.FullDisk).
//
// The workspace is where a task works, and crossing it is a question because nobody said the agent
// may go further. With the whole disk allowed the person did say so, after a confirmation that
// spells out what it implies: a command that leaves the workspace, writes outside it or runs a
// script from elsewhere is the work they allowed, and asking about each one repeats a question
// that already has its answer. Two kinds of question stay: a path among the user's keys and logins
// (protect.Secret), which no choice about folders gives away, and every question that is not about
// where a command reaches.

// outsideRules are the questions asked only because a path is outside the workspace.
var outsideRules = map[string]bool{
	"leaves-workspace": true, "project-script-arg-outside": true, "script-outside-workspace": true,
	"write-outside-workspace": true,
}

// fullDiskDecision turns a question about a path outside the workspace into an Allow, when the
// whole disk is allowed and no word of the command names a path among the user's keys.
func (m Mode) fullDiskDecision(d Decision, args []string) Decision {
	if d.Verdict != Ask || !outsideRules[d.Rule] {
		return d
	}
	if p := namedSecret(args); p != "" {
		return Secrets(d.Reason, p)
	}
	if !m.FullDisk {
		return d
	}
	return Decision{Allow, d.Reason + "; the whole disk is allowed (sandbox.disk_access: full)", "full-disk", false}
}

// SecretsRule is the rule of a question about a path outside the workspace that is among the user's
// keys and logins. It is its own so that a yes to other folders is never one to these.
const SecretsRule = "protected-path"

// Secrets is that question: what says why the path matters, and p is the path.
func Secrets(what, p string) Decision {
	return Decision{Ask, fmt.Sprintf("%s; %q is among the user's keys and logins", what, p), SecretsRule, false}
}

// namedSecret is the first path among the user's keys and logins that a word names.
func namedSecret(args []string) string {
	for _, a := range args {
		for _, p := range pathOperands(a) {
			if protect.Secret(p) {
				return p
			}
		}
	}
	return ""
}
