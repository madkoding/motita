package policy

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
)

// Work that is not kept anywhere else.
//
// A commit can be found again and a file under version control can be taken from the last commit. What
// nobody committed, a stash and a branch with work that was not merged cannot, so a command that throws
// one of them away whole is asked about, as `git reset --hard` is. One file is ordinary work: `git
// checkout -- f` and `rm f` stay silent.

// discardsWork asks about the git commands that throw away more than a file.
func discardsWork(name string, args []string, dir string) (Decision, bool) {
	if name != "git" {
		return Decision{}, false
	}
	sub, rest := gitSubcommand(args)
	what := gitDiscards(sub, rest, dir)
	if what == "" {
		return Decision{}, false
	}
	return lostWork(fmt.Sprintf("git %s %s", sub, what)), true
}

// lostWork is the question about what cannot be got back.
func lostWork(what string) Decision {
	return Decision{Ask, what + ", and that cannot be undone", "discards-work", false}
}

// gitDiscards says what a git subcommand throws away, or nothing.
func gitDiscards(sub string, rest []string, dir string) string {
	verb := firstNonFlag(rest)
	forced := gitForced(rest)
	switch {
	case (sub == "checkout" || sub == "switch") && (forced || gitOption(rest, "--discard-changes", "")):
		return "throws away the changes that are not committed"
	case (sub == "checkout" || sub == "restore" && !gitUnstages(rest) ||
		sub == "rm" && forced && !gitOption(rest, "--cached", "")) && namesTheWholeTree(rest, dir):
		return "throws away the changes of every file that are not committed"
	case sub == "stash" && (verb == "clear" || verb == "drop"):
		return "deletes stashed work"
	case sub == "branch" && (gitOption(rest, "", "D") || forced):
		return "drops commits that may be on no other branch"
	case sub == "worktree" && verb == "remove" && forced:
		return "deletes a working tree with what is not committed in it"
	case sub == "reflog" && (verb == "expire" || verb == "delete" || verb == "drop"):
		return "deletes the record that finds lost commits"
	default:
		return ""
	}
}

// gitForced reports `-f` or `--force`.
func gitForced(args []string) bool { return gitOption(args, "--force", "f") }

// gitOption reports whether an option is among the arguments: the long one, which git takes
// abbreviated, or one of the letters in a bundle.
func gitOption(args []string, long, letters string) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}
		short := a
		if i := strings.IndexAny(a, "bBcC"); i > 0 {
			short = a[:i] // `-b NAME` and `-c NAME` take the rest of the bundle
		}
		if long != "" && abbreviates(a, long, len("--c")) || letters != "" && shortBundleHas(short, letters) {
			return true
		}
	}
	return false
}

// gitUnstages reports a `git restore` that only takes changes out of the index.
func gitUnstages(rest []string) bool {
	return gitOption(rest, "--staged", "S") && !gitOption(rest, "--worktree", "W")
}

// namesTheWholeTree reports whether an operand of git is everything there is: `.`, the root (`:/`,
// `:(top)`), a pattern of only wildcards, or the workspace by its path.
func namesTheWholeTree(rest []string, dir string) bool {
	return slices.ContainsFunc(rmTargets(rest), func(p string) bool {
		if i := strings.LastIndex(p, ")"); strings.HasPrefix(p, ":(") && i > 0 {
			p = p[i+1:]
		}
		p = strings.TrimPrefix(strings.TrimPrefix(p, ":"), "/")
		return p == "" || filepath.Clean(everything(p)) == "." || filepath.Clean("/"+p) == filepath.Clean(dir)
	})
}

// everything is the folder a pattern of only wildcards takes whole (`src/*` is `src`), or the path as
// it is.
func everything(p string) string {
	parent, last := filepath.Split(p)
	if strings.Contains(last, "*") && strings.Trim(last, "*?.[]!^{},") == "" {
		return parent + "."
	}
	return p
}

// emptiesWorkspace asks about an `rm` of the workspace itself, or of all that is in it. A pattern
// after a `cd` that may not have happened is taken for the workspace's.
func (m Mode) emptiesWorkspace(name string, targets []string, dir string) (Decision, bool) {
	if name != "rm" || dir == "" {
		return Decision{}, false
	}
	at := place{dir: dir, certain: true}
	if m.at != nil {
		at = *m.at
	}
	root := resolveAsFarAsPossible(filepath.Clean(dir))
	for _, t := range targets {
		whole := everything(t)
		p := whole
		if !filepath.IsAbs(p) {
			p = filepath.Join(at.dir, p)
		}
		if resolveAsFarAsPossible(filepath.Clean(p)) == root || whole != t && !at.certain && !filepath.IsAbs(t) {
			return lostWork(fmt.Sprintf("rm deletes %q, everything in the directory the task works in", t)), true
		}
	}
	return Decision{}, false
}
