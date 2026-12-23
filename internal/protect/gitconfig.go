package protect

import (
	"os"
	"os/exec"
	"slices"
	"strings"
)

// harmlessKeys are the settings of git that change how it looks, stores or names things and never
// what it runs. `x.*` is every setting of the section x.
var harmlessKeys = map[string]bool{
	"user.name": true, "user.email": true,
	"core.repositoryformatversion": true, "core.filemode": true, "core.bare": true,
	"core.logallrefupdates": true, "core.ignorecase": true, "core.precomposeunicode": true,
	"core.symlinks": true, "core.autocrlf": true, "core.eol": true, "core.safecrlf": true,
	"core.quotepath": true, "core.longpaths": true, "core.abbrev": true,
	"core.sparsecheckout": true, "core.sparsecheckoutcone": true,
	"init.defaultbranch": true, "fetch.prune": true, "rerere.enabled": true,
	"pull.rebase": true, "pull.ff": true, "merge.ff": true, "merge.conflictstyle": true,
	"push.default": true, "push.autosetupremote": true, "push.followtags": true,
	"rebase.autostash": true, "rebase.autosquash": true, "rebase.updaterefs": true,
	"diff.algorithm": true, "diff.renames": true, "diff.colormoved": true,
	"gc.auto": true, "maintenance.auto": true, "submodule.active": true,
	"extensions.*": true, "color.*": true, "advice.*": true, "index.*": true, "column.*": true,
	"lfs.repositoryformatversion": true,
}

// harmlessOf are the settings of a named thing (a branch, a remote, a submodule) that are data:
// where it is and what follows what. The rest of a remote's names programs.
var harmlessOf = map[string]map[string]bool{
	"branch": {"remote": true, "merge": true, "rebase": true, "pushremote": true, "description": true,
		"gh-merge-base": true, "vscode-merge-base": true, "github-pr-owner-number": true},
	"remote": {"url": true, "pushurl": true, "fetch": true, "push": true, "tagopt": true, "prune": true,
		"promisor": true, "partialclonefilter": true, "gh-resolved": true},
	"submodule": {"url": true, "active": true},
	"lfs":       {"access": true},
}

// harmless reports whether giving the setting key these values changes nothing git runs. An address
// of the form `helper::rest` names the program git reaches it with, and one that starts with a dash
// is read as an option.
func harmless(key string, values []string) bool {
	section, rest, _ := strings.Cut(key, ".")
	i := strings.LastIndex(rest, ".")
	if i < 0 {
		return harmlessKeys[key] || harmlessKeys[section+".*"]
	}
	unsafe := func(v string) bool { return strings.Contains(v, "::") || strings.HasPrefix(v, "-") }
	return harmlessOf[section][rest[i+1:]] && !slices.ContainsFunc(values, unsafe)
}

// harmlessChange reports whether every setting that differs between two git configurations is
// harmless. A configuration git cannot read is not. The work tree of a submodule is written by git
// itself when it makes one.
func harmlessChange(before, after string, submodule bool) bool {
	old, okOld := settings(before)
	now, okNow := settings(after)
	if !okOld || !okNow {
		return false
	}
	for key := range old {
		if _, kept := now[key]; !kept {
			now[key] = nil
		}
	}
	for key, values := range now {
		if !slices.Equal(values, old[key]) && !harmless(key, values) && !(submodule && key == "core.worktree") {
			return false
		}
	}
	return true
}

// settings are the values of each setting in the text of a git configuration, read by git itself so
// it cannot be read in two ways. An `include` is a setting like any other and is not followed.
func settings(text string) (map[string][]string, bool) {
	cmd := exec.Command("git", "config", "--file", "-", "--no-includes", "-z", "--list")
	cmd.Dir = os.TempDir()
	cmd.Stdin = strings.NewReader(text)
	out, err := cmd.Output()
	if err != nil {
		return nil, false
	}
	found := map[string][]string{}
	for setting := range strings.SplitSeq(string(out), "\x00") {
		key, value, _ := strings.Cut(setting, "\n")
		found[key] = append(found[key], value)
	}
	delete(found, "") // after the last one
	return found, true
}
