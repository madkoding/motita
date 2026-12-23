package policy

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/madkoding/motita/internal/protect"
)

// GitInternalsRule is the rule of a change to a file that says what git runs.
const GitInternalsRule = "git-internals"

// GitInternals is the question about changing p, one of the hooks or the settings of git
// (protect.GitControl): the next git the user approves, or types, runs what they say with everything
// the user has. It is asked on the whole disk too.
func GitInternals(what, p string) Decision {
	return Decision{Ask, fmt.Sprintf("%s changes %q, which says what git runs, also when the user runs it", what, p),
		GitInternalsRule, false}
}

// ChangesGitInternals reports whether some command of a line changes one of those files by name.
func (m Mode) ChangesGitInternals(line, dir string) bool {
	parts, _ := m.Parts(line, dir)
	return slices.ContainsFunc(parts, func(p Part) bool { return p.Decision.Rule == GitInternalsRule })
}

// gitInternals is GitInternals for the first of the targets a command writes that is one of those files.
func (m Mode) gitInternals(what string, targets []string, dir string) (Decision, bool) {
	for _, t := range targets {
		if strings.HasPrefix(t, tempMark) {
			continue // a repository of the run's own, deleted with it
		}
		for _, p := range m.places(t, dir) {
			if protect.GitControl(p) || protect.GitControl(resolveAsFarAsPossible(p)) {
				return GitInternals(what, t), true
			}
		}
	}
	return Decision{}, false
}

// places are the paths a target may be: from the workspace, and from where a `cd` of the line leads.
func (m Mode) places(t, dir string) []string {
	if filepath.IsAbs(t) {
		return []string{t}
	}
	places := []string{filepath.Join(dir, t)}
	if m.at != nil && m.at.dir != dir {
		places = append(places, filepath.Join(m.at.dir, t))
	}
	return places
}

// codeOnGit asks about the project's own code, or one of its tools, when it is handed one of those
// files: whether it writes there cannot be seen from the line. Git itself is judged by its verbs.
func (m Mode) codeOnGit(d Decision, name string, args []string, dir string) Decision {
	if d.Verdict != Allow || !unconfinedRuns[d.Rule] || name == "git" {
		return d
	}
	var named []string
	for _, a := range args {
		for _, p := range pathOperands(a) {
			if filepath.Base(p) != ".git" {
				named = append(named, p)
			}
		}
	}
	if asked, hit := m.gitInternals(fmt.Sprintf("%q may change what it is given, and that", name), named, dir); hit {
		return asked
	}
	return d
}
