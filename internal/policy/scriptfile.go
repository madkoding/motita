package policy

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/madkoding/motita/internal/readonly"
	"github.com/madkoding/motita/internal/shellread"
)

// Two lines the policy used to ask about although it already allows what they do.

// posixShells are the shells that run a script file named as their first operand.
var posixShells = map[string]bool{"sh": true, "bash": true, "dash": true, "zsh": true, "ksh": true}

// shellScriptFlags are the options that change only how a script is traced or stopped on error
// (`bash -eu script.sh`, `sh -x script.sh`). Every other option is left to the question: `-c` and
// `-s` hand the shell a line instead of a file, and `-o`, `--rcfile` and `--init-file` take a
// value that is not the script.
var shellScriptFlags = regexp.MustCompile(`^-[euxvn]+$`)

// shellScriptDecision answers a shell handed a script file: `bash scripts/check.sh` runs exactly
// what `./scripts/check.sh` runs, which is allowed when the script is inside the workspace (see
// projectLocalDecision). Asked about, it was the same program behind a second question. A script
// outside the workspace, a line handed with `-c`, or a shell reading its standard input is not
// this rule's and is still asked about.
func (m Mode) shellScriptDecision(name string, args []string, dir string) (Decision, bool) {
	if !posixShells[name] && name != "source" && name != "." {
		return Decision{}, false
	}
	i := 0
	for i < len(args) && shellScriptFlags.MatchString(args[i]) {
		i++
	}
	if i >= len(args) || args[i] == "" || args[i][0] == '-' || strings.HasPrefix(args[i], tempMark) ||
		!m.isInsideWorkspace(args[i], dir) || m.maybeOnPath(args[i], dir) {
		return Decision{}, false
	}
	if outside := m.outside(rmTargets(args[i+1:]), dir); outside != "" {
		return Decision{Ask, fmt.Sprintf("%q takes %q, which is outside the directory this task "+
			worksInFormat, args[i], outside, dir), "project-script-arg-outside", false}, true
	}
	return Decision{Allow, fmt.Sprintf("%q runs the script %q, which is inside the workspace (%s), so "+
		"its work stays where the task is", name, args[i], dir), "project-script", false}, true
}

// maybeOnPath says a shell may take a script's name for a program of the PATH: bash looks there for a
// name without a folder that is not in the one it runs in. A name with an extension is a file of the
// project that is still to be written, more likely than not by this same line.
func (m Mode) maybeOnPath(script, dir string) bool {
	return !strings.ContainsAny(script, "/.") && !slices.ContainsFunc(m.places(script, dir), exists)
}

// gitFetchDecision answers `git fetch`, which plan mode - the mode that changes nothing - already
// runs (see readonly.PlanRead): it updates the remote-tracking references and never the working
// tree, the checked-out branch or the remote. Asked about here, the stricter mode allowed what
// this one stopped for. Whether it can reach the remote at all is the sandbox's to say (see
// fetchDecision).
func gitFetchDecision(name string, args []string) (Decision, bool) {
	if name != "git" {
		return Decision{}, false
	}
	allowed, reason, ok := readonly.PlanRead(name, args)
	if !ok || !allowed {
		return Decision{}, false
	}
	return Decision{Allow, reason, fetchRule, false}, true
}

// fetchRule names the decision about a `git fetch` that runs in silence.
const fetchRule = "git-fetch"

// fetchDecision asks about `git fetch` where a command that was not approved has no network or none
// of the user's keys and logins: let through, it failed on every remote, and the answer ("could not
// resolve host") sent the agent looking for a fault in the repository.
func (m Mode) fetchDecision(d Decision) Decision {
	if d.Rule != fetchRule || !m.AskFetch {
		return d
	}
	return Decision{Ask, "git fetch needs the network and your git login, which a command only gets when you approve it",
		categoryExternalEffect, false}
}

// xargsReaders are the readers xargs may hand its input to without a question: programs whose
// arguments can only name what they read, so a name that arrives on standard input - and might be
// spelled like an option (`-o/etc/passwd` to sort, `--pre` to rg, `-C` to file) - cannot make
// them write or run something.
var xargsReaders = map[string]bool{
	"grep": true, "egrep": true, "fgrep": true, "cat": true, "head": true, "tail": true, "wc": true,
	"ls": true, "stat": true, "du": true, "md5sum": true, "sha1sum": true, "sha256sum": true,
	"sha512sum": true,
}

// xargsValued are the xargs options that take a value, as their own argument or glued to them.
var xargsValued = map[string]bool{"-I": true, "-n": true, "-L": true, "-P": true, "-s": true, "-d": true,
	"-E": true, "-a": true}

// xargsFlags are the xargs options that take no value.
var xargsFlags = map[string]bool{"-0": true, "-r": true, "-t": true, "-x": true, "--null": true,
	"--no-run-if-empty": true, "--verbose": true, "--exit": true}

// xargsDecision answers `find . -name '*.go' | xargs grep foo`: xargs running one of xargsReaders
// is a reader, and was asked about only because the policy did not look past the name xargs. Any
// other program, or an option this does not know, is left to the question.
func xargsDecision(name string, args []string) (Decision, bool) {
	if name != "xargs" {
		return Decision{}, false
	}
	i := 0
	for i < len(args) {
		a := args[i]
		switch {
		case xargsFlags[a]:
			i++
		case xargsValued[a]:
			i += 2
		case len(a) > 2 && xargsValued[a[:2]]:
			i++ // the value is glued to the option
		default:
			return xargsProgram(args[i:])
		}
	}
	return Decision{}, false
}

// xargsProgram decides the program xargs runs, given as the first of rest.
func xargsProgram(rest []string) (Decision, bool) {
	if len(rest) == 0 || !(xargsReaders[baseName(rest[0])] || len(rest) == 2 && rest[0] == "gofmt" && rest[1] == "-l") {
		return Decision{}, false
	}
	return Decision{Allow, fmt.Sprintf("xargs hands its input to %q, which only reads", rest[0]),
		"xargs-reader", false}, true
}

// exportVar is a NAME or NAME=value an export sets.
var exportVar = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(=.*)?$`)

// exportDecision answers `export NAME=value`, which only sets a variable for the rest of the line
// - as the `NAME=value cmd` in front of a command already does without a question. A variable
// that changes which program runs or what one loads (readonly.RunnerVariable: PATH, the dynamic
// loader's LD_*/DYLD_*, the shell's start-up files, GIT_*, NODE_OPTIONS...) and an export with
// options are still asked about.
func (m Mode) exportDecision(name string, args []string, dir string) (Decision, bool) {
	if name != "export" || len(args) == 0 {
		return Decision{}, false
	}
	for _, a := range args {
		if !exportVar.MatchString(a) {
			return Decision{}, false
		}
		// `export NAME` alone publishes the value NAME already has; only `NAME=value` sets one.
		if _, _, set := strings.Cut(a, "="); set {
			if _, runs := m.runnerValue(a, dir); runs {
				return Decision{}, false
			}
		}
	}
	return Decision{Allow, "export only sets a variable for the commands after it", "export", false}, true
}

// shellLineFlags are the options a shell may carry beside -c without changing what the line
// does: stop on errors, trace, read the login profile. `-lc`, `-ec` and `-euxc` are the same
// options run together.
var (
	shellLineFlags  = regexp.MustCompile(`^-[eluxv]+$`)
	shellLineOption = regexp.MustCompile(`^-[eluxv]*c[eluxv]*$`)
)

// shellLineDecision answers a shell handed one line with -c (`bash -lc 'go test ./...'`) by
// judging that line, the way it is judged when the model writes it without the shell around it.
// Asked about as a whole, `sh -c 'ls'` was a question about a reader: models wrap ordinary
// commands in `bash -c` all the time, and every one of them stopped the run. The line inside is
// what runs, so it meets the same floor and the same rules, and a line that would be asked about
// on its own is still asked about here.
//
// It answers false - the shell stays a question - when the shell gets anything it cannot see
// through: an option it does not know, no line after -c, or arguments after the line. Those
// become $0, $1... inside it, so `sh -c 'rm -rf $1' _ /` names its target where no rule reads it.
// And where lines are read by PowerShell or cmd.exe, the line inside would be judged in their
// grammar instead of the shell's.
func (m Mode) shellLineDecision(name string, args []string, dir string) (Decision, bool) {
	if !posixShells[name] || m.PowerShell || m.Cmd {
		return Decision{}, false
	}
	i := 0
	for i < len(args) && shellLineFlags.MatchString(args[i]) {
		i++
	}
	if i >= len(args) || !shellLineOption.MatchString(args[i]) || len(args) != i+2 {
		return Decision{}, false
	}
	// A value of the outer line that nobody can see is a part of the code nobody can see either: the
	// rest is judged as it reads, and what is left is run as a script of the project would be.
	line := strings.ReplaceAll(args[i+1], shellread.Dynamic, "$")
	if strings.TrimSpace(line) == "" {
		return Decision{}, false
	}
	d := m.DecideLine(line, dir)
	d.Reason = fmt.Sprintf("the line %s runs is judged as written: %s", name, d.Reason)
	if line != args[i+1] && d.Verdict == Allow {
		d.Rule = "local-tool"
	}
	return d, true
}

// shellStateBuiltins change only the shell that runs the line: its options (`set -euo pipefail`,
// `shopt -s nullglob`), its variables (`unset`, `declare`, `local`, `readonly`, `typeset`) and the
// limits and mask of what it starts (`ulimit`, `umask`), and `:`, `exit`, `wait`, `read` and their
// kind, which only steer the line. They write no file, reach nothing and
// start no program, so the line is judged by the commands around them. `eval`, `exec`, `source`,
// `trap`, `alias` and `command` do run or rewire programs, and stay out of this table.
var shellStateBuiltins = map[string]bool{
	"set": true, "unset": true, "shopt": true, "declare": true, "typeset": true, "local": true,
	"readonly": true, "ulimit": true, "umask": true, ":": true, "exit": true, "return": true,
	"break": true, "continue": true, "shift": true, "wait": true, "times": true, "jobs": true,
	"read": true, "getopts": true, "let": true,
}

// shellStateDecision allows a shellStateBuiltins command. A variable it sets goes through the
// same table as export: `declare -x LD_PRELOAD=…` changes what runs next and is still asked about.
func shellStateDecision(name string, args []string) (Decision, bool) {
	if !shellStateBuiltins[name] {
		return Decision{}, false
	}
	for _, a := range args {
		if _, _, set := strings.Cut(a, "="); set && !strings.HasPrefix(a, "-") {
			if _, runs := readonly.RunnerAssignment(a); runs {
				return Decision{}, false
			}
		}
	}
	return Decision{Allow, fmt.Sprintf("%q only changes the state of the shell that runs the line", name),
		"shell-state", false}, true
}
