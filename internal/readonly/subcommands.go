package readonly

// The rules for the programs whose SUBCOMMAND decides: git, go and sort's options. They are
// allowlists where the program can run something, because a list of the bad forms is a list
// of the forms somebody already thought of.

import (
	"fmt"
	"strings"
)

// Literals used more than once in this file.
const (
	flagOutput        = "--output"
	gitSparseCheckout = "sparse-checkout"
)

// gitReading are the git subcommands that inspect a repository. Anything else can write the
// index, the working tree or the remote, and is refused.
var gitReading = map[string]bool{
	"status": true, "log": true, "diff": true, "show": true, "branch": true,
	"remote": true, "tag": true, "describe": true, "rev-parse": true,
	"blame": true, "shortlog": true, "ls-files": true, "cat-file": true,
	"config": true, "grep": true, "whatchanged": true, "reflog": true,
	"show-ref": true, "for-each-ref": true, "count-objects": true,
	"ls-tree": true, "merge-base": true, "rev-list": true, "name-rev": true, "diff-tree": true,
	"diff-index": true, "diff-files": true, "show-branch": true, "cherry": true, "range-diff": true,
	"check-ignore": true, "check-attr": true, "var": true, "verify-commit": true, "verify-tag": true,
	"version": true, "symbolic-ref": true, "check-ref-format": true, "show-index": true,
	// These have a writing form too, so gitSubcommandRule keeps them to the listing one.
	"ls-remote": true, "worktree": true, "stash": true, "submodule": true,
	"notes": true, gitSparseCheckout: true, "rerere": true,
}

// gitListingVerbs are the only verbs of the subcommands that also change things.
var gitListingVerbs = map[string][]string{
	"worktree":        {"list"},
	"stash":           {"list", "show"},
	"submodule":       {"status"},
	"notes":           {"list", "show"},
	gitSparseCheckout: {"list"},
	"rerere":          {"status", "diff"},
}

// gitHarmless are the options before a git subcommand that change nothing it runs or where.
var gitHarmless = map[string]bool{
	"--no-pager": true, "-P": true, "--no-replace-objects": true, "--literal-pathspecs": true,
	"--glob-pathspecs": true, "--noglob-pathspecs": true, "--icase-pathspecs": true,
	"--no-optional-locks": true,
}

// gitRule allows read-only git: a reading subcommand, with the options before it limited to
// the ones that change nothing (`-c core.pager=…` changes what runs), `-C dir` only to read
// another working tree (the sandbox still decides what that tree may show), no `--output`
// file, and `branch`, `tag` and `remote` only in their listing forms.
func gitRule(args []string) (string, bool) {
	i, reason := gitGlobalOptions(args)
	if reason != "" {
		return reason, true
	}
	if i == len(args) {
		return "", false
	}
	sub, rest := args[i], args[i+1:]
	if !gitReading[sub] {
		return fmt.Sprintf("git %s can change the repository", sub), true
	}
	for _, a := range rest {
		if a == flagOutput || strings.HasPrefix(a, "--output=") {
			return fmt.Sprintf("git %s %s writes a file", sub, a), true
		}
		if gitRunsDriver(a) {
			return fmt.Sprintf("git %s %s runs the diff driver a configuration names", sub, a), true
		}
	}
	return gitSubcommandRule(sub, rest)
}

// gitRunsDriver reports whether a is `--ext-diff` or `--textconv`, which make git run the external
// diff program or the text conversion command the repository's configuration names: a command
// the repository chose, run on a line read-only mode was asked to only read. git accepts any
// unambiguous abbreviation of a long option (`--ext`, `--textc`).
func gitRunsDriver(a string) bool {
	name, _, _ := strings.Cut(a, "=")
	return longOptionAbbrev(name, "--ext-diff", len("--ext")) ||
		longOptionAbbrev(name, "--textconv", len("--textc"))
}

// longOptionAbbrev reports whether name is option or an abbreviation of it at least minLen long.
func longOptionAbbrev(name, option string, minLen int) bool {
	return len(name) >= minLen && strings.HasPrefix(option, name)
}

// gitSubcommandRule applies the rule of the reading subcommands that also have a writing form.
func gitSubcommandRule(sub string, rest []string) (string, bool) {
	switch sub {
	case "config":
		return gitConfigRule(rest)
	case "grep":
		return gitGrepRule(rest)
	case "branch", "tag":
		return gitListRule(sub, rest)
	case "remote":
		return gitRemoteRule(rest)
	case "reflog":
		return gitReflogRule(rest)
	case "worktree", "stash", "submodule", "notes", gitSparseCheckout, "rerere":
		return gitListingVerbRule(sub, rest)
	case "ls-remote":
		return gitLsRemoteRule(rest)
	case "symbolic-ref":
		return gitSymbolicRefRule(rest)
	default:
		return "", false
	}
}

// gitListingVerbRule allows `git worktree list`, `git stash list|show` and `git submodule status`:
// the first operand must be the listing verb (`git stash` alone is `stash push`, and `git
// submodule` alone is a listing but the verb form is the one that can be told from `update`).
func gitListingVerbRule(sub string, rest []string) (string, bool) {
	verb := firstNonFlag(rest)
	for _, ok := range gitListingVerbs[sub] {
		if verb == ok {
			return "", false
		}
	}
	return fmt.Sprintf("git %s can change the repository; only git %s %s is read-only",
		strings.TrimSpace(sub+" "+verb), sub, strings.Join(gitListingVerbs[sub], " or ")), true
}

// gitLsRemoteRule allows `git ls-remote` as a listing of a remote's references, which reads over
// the network (and fails where commands have none). `--upload-pack`/`--exec` name a program to run
// on the other side, and a `transport::address` operand picks a remote helper, which is a program
// too; git accepts abbreviated long options.
func gitLsRemoteRule(rest []string) (string, bool) {
	for _, a := range rest {
		name, _, _ := strings.Cut(a, "=")
		if longOptionAbbrev(name, "--upload-pack", len("--up")) || longOptionAbbrev(name, "--exec", len("--ex")) {
			return fmt.Sprintf("git ls-remote %s runs a program", name), true
		}
		if strings.Contains(a, "::") {
			return fmt.Sprintf("git ls-remote %s picks a remote helper, which is a program", a), true
		}
	}
	return "", false
}

// gitGrepRule refuses `-O CMD` / `--open-files-in-pager=CMD`, which runs CMD on the matching
// files. git accepts abbreviated long options, and the short one clusters (`-nOvim`).
func gitGrepRule(rest []string) (string, bool) {
	for _, a := range rest {
		name, _, _ := strings.Cut(a, "=")
		if shortClusterHas(a, "O") || (len(name) > 3 && strings.HasPrefix("--open-files-in-pager", name)) {
			return fmt.Sprintf("git grep %s runs a program on the matches", a), true
		}
	}
	return "", false
}

// shortClusterHas reports whether a is a cluster of short options that holds letter.
func shortClusterHas(a, letter string) bool {
	return !strings.HasPrefix(a, "--") && strings.HasPrefix(a, "-") && strings.Contains(a, letter)
}

// gitRemoteRule allows `git remote`, `git remote -v`, `git remote get-url NAME` and
// `git remote show NAME`.
func gitRemoteRule(rest []string) (string, bool) {
	verb := firstNonFlag(rest)
	if verb != "" && verb != "get-url" && verb != "show" {
		return fmt.Sprintf("git remote %s can change the repository", verb), true
	}
	for _, a := range rest {
		if verb == "" && a != "-v" && a != "--verbose" {
			return fmt.Sprintf("git remote %s is not a listing form", a), true
		}
	}
	return "", false
}

// gitReflogRule allows `git reflog`, on its own, of HEAD, or with the verbs that only read: `expire`,
// `delete` and `drop` erase the record that finds lost commits.
func gitReflogRule(rest []string) (string, bool) {
	switch verb := firstNonFlag(rest); verb {
	case "", "HEAD", "show", "list", "exists":
		return "", false
	default:
		return fmt.Sprintf("git reflog %s is not known to only read; git reflog show is", verb), true
	}
}

// gitConfigWriting are the subcommands of the newer `git config` forms that write or open an
// editor.
var gitConfigWriting = map[string]bool{
	"set": true, "unset": true, "edit": true, "rename-section": true, "remove-section": true,
}

// gitConfigRule: `git config` reads with no value and writes with one:
//
//	git config user.name           -> reads
//	git config user.name "Someone" -> writes
//
// A test found the plain writing form slipping through, which is why the positional arguments
// are counted instead of only looking at the flags. The newer subcommand forms (`git config
// set`, `git config edit`) write or open an editor.
func gitConfigRule(rest []string) (string, bool) {
	positional := 0
	for _, a := range rest {
		switch {
		case a == "--add", a == "--unset", a == "--unset-all", a == "--edit", a == "-e",
			a == "--replace-all", a == "--rename-section", a == "--remove-section":
			return fmt.Sprintf("git config %s writes the configuration", a), true
		case strings.HasPrefix(a, "-"):
			// Any other option only selects or formats what is read.
		case positional == 0 && gitConfigWriting[a]:
			return fmt.Sprintf("git config %s writes the configuration", a), true
		default:
			positional++
		}
	}
	if positional >= 2 {
		return "git config with a value writes the configuration", true
	}
	return "", false
}

// gitListValued are the listing options of `git branch` and `git tag` that take a value, and
// gitListAlone the ones that stand alone.
var (
	gitListValued = map[string]bool{"--contains": true, "--no-contains": true, "--merged": true,
		"--no-merged": true, "--points-at": true, "--sort": true, "--format": true}
	gitListAlone = map[string]bool{"--all": true, "--remotes": true, "--verbose": true,
		"--show-current": true, "--ignore-case": true, "--color": true, "--no-color": true,
		"--column": true, "--no-column": true, "--abbrev": true, "--no-abbrev": true,
		"--list": true, "--omit-empty": true}
)

// gitListRule allows `git branch` and `git tag` only as listings: the options that filter or
// format a list, and a pattern only after `-l`/`--list`. A name without `--list` creates a
// branch or a tag, and every other option renames, deletes, moves or verifies.
func gitListRule(sub string, rest []string) (string, bool) {
	shorts := "arvil" // branch: -a -r -v -i -l
	if sub == "tag" {
		shorts = "il"
	}
	list, named := false, false
	for i := 0; i < len(rest); i++ {
		a := rest[i]
		name, _, glued := strings.Cut(a, "=")
		switch {
		case a == "--":
			named = named || i+1 < len(rest)
			i = len(rest)
		case gitListValued[name]:
			if !glued {
				i++
			}
		case gitListAlone[name]:
			list = list || name == "--list"
		case sub == "tag" && strings.HasPrefix(a, "-n") && strings.Trim(a[2:], "0123456789") == "":
		case strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && len(a) > 1 &&
			strings.Trim(a[1:], shorts) == "":
			list = list || strings.Contains(a, "l")
		case strings.HasPrefix(a, "-"):
			return fmt.Sprintf("git %s %s is not a listing form", sub, a), true
		default:
			named = true
		}
	}
	if named && !list {
		return fmt.Sprintf("git %s with a name and no --list creates one", sub), true
	}
	return "", false
}

// goRule allows the go subcommands that only look: version, env, list, doc and vet. `go test`
// runs the package's own code and `go fmt` rewrites the files, so neither is a read; options
// that hand go a program to run (`-vettool`, `-toolexec`, `-exec`) or a file to write (`-o`,
// `-modfile`, `-mod=mod`, `go env -w`) are refused under any subcommand.
//
// `go vet` compiles into the build cache, and that is not "changing the system": it is what the
// check does, and refusing it would make plan mode useless for the case this project is about.
func goRule(args []string) (string, bool) {
	for i := range args {
		if reason, bad := goOption(args, i); bad {
			return reason, true
		}
	}
	sub := verbOf("go", args)
	switch sub {
	case "version", "list", "doc", "vet", "":
		return "", false
	case "mod":
		return goModRule(args)
	case "env":
		return goEnvRule(args)
	case "test":
		return "go test compiles and runs the package's code", true
	case "fmt":
		return "go fmt rewrites the files", true
	case "build":
		return "go build writes a binary", true
	default:
		return fmt.Sprintf("go %s can write to the module cache or the tree", sub), true
	}
}

// goModRule allows the `go mod` verbs that report: graph, why and verify.
func goModRule(args []string) (string, bool) {
	verb := ""
	for i, a := range args {
		if a == "mod" {
			verb = firstNonFlag(args[i+1:])
			break
		}
	}
	switch verb {
	case "graph", "why", "verify":
		return "", false
	default:
		return fmt.Sprintf("go mod %s can rewrite go.mod or go.sum; only graph, why and verify are read-only", verb), true
	}
}

// goOption refuses the option at args[i] when it hands go a program to run or a file to write.
func goOption(args []string, i int) (string, bool) {
	a := args[i]
	if !strings.HasPrefix(a, "-") {
		return "", false
	}
	name, value, glued := strings.Cut(strings.TrimLeft(a, "-"), "=")
	if !glued && i+1 < len(args) {
		value = args[i+1]
	}
	switch {
	case name == "vettool" || name == "toolexec" || name == "exec":
		return fmt.Sprintf("go %s runs a program of its choosing", a), true
	case name == "o" || name == "modfile" || (name == "mod" && value == "mod"):
		return fmt.Sprintf("go %s writes a file", a), true
	default:
		return "", false
	}
}

// goEnvRule refuses `go env -w` and `go env -u`, which write the go environment file.
func goEnvRule(args []string) (string, bool) {
	for _, a := range args {
		if a == "-w" || a == "-u" {
			return fmt.Sprintf("go env %s writes the go environment file", a), true
		}
	}
	return "", false
}

var sortLongOptions = []string{
	"--ignore-leading-blanks", "--dictionary-order", "--ignore-case", "--general-numeric-sort",
	"--ignore-nonprinting", "--month-sort", "--human-numeric-sort", "--numeric-sort",
	"--random-sort", "--random-source", "--reverse", "--sort", "--version-sort", "--batch-size",
	"--check", "--compress-program", "--debug", "--files0-from", "--key", "--merge", flagOutput,
	"--stable", "--buffer-size", "--field-separator", "--temporary-directory", "--parallel",
	"--unique", "--zero-terminated", "--help", "--version",
}

// sortRule refuses `-o FILE`, which writes, and `--compress-program=CMD`, which runs CMD on
// sort's temporary files. GNU sort accepts abbreviated long options (`--out=f`, `--comp=x`) and
// short clusters (`-uo f`), so both are resolved the way sort resolves them.
func sortRule(args []string) (string, bool) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			return "", false
		case strings.HasPrefix(a, "--"):
			if reason, bad := sortLong(a); bad {
				return reason, true
			}
		case strings.HasPrefix(a, "-"):
			if reason, bad := sortShort(a, &i); bad {
				return reason, true
			}
		default:
			// An operand: a file sort reads.
		}
	}
	return "", false
}

// sortLong refuses a long sort option that writes a file or runs a program.
func sortLong(a string) (string, bool) {
	name, _, _ := strings.Cut(a, "=")
	switch resolveLong(name, sortLongOptions) {
	case flagOutput:
		return fmt.Sprintf("sort %s writes a file", a), true
	case "--compress-program":
		return fmt.Sprintf("sort %s runs a program of its choosing", a), true
	default:
		return "", false
	}
}

// sortShort reads a cluster of short sort options: `-o` is refused, and *i moves past the next
// argument when it is the last option's value.
func sortShort(a string, i *int) (string, bool) {
	for j := 1; j < len(a); j++ {
		if a[j] == 'o' {
			return fmt.Sprintf("sort %s writes a file", a), true
		}
		if strings.IndexByte("ktST", a[j]) >= 0 {
			// The rest of the token, or the next one, is this option's value.
			if j == len(a)-1 {
				*i++
			}
			return "", false
		}
	}
	return "", false
}

// gitGlobalOptions skips the options before the subcommand and returns the index of the
// subcommand, or the reason one of them is refused. `-C dir` only moves where git reads; a
// missing directory is git's own error.
func gitGlobalOptions(args []string) (int, string) {
	i := 0
	for ; i < len(args) && strings.HasPrefix(args[i], "-"); i++ {
		switch {
		case args[i] == "-C" && i+1 == len(args):
			return i, "git -C needs a directory"
		case args[i] == "-C":
			i++
		case !gitHarmless[args[i]]:
			return i, fmt.Sprintf("git %s changes what git runs or where, and read-only mode cannot check it", args[i])
		default:
			// A harmless option: nothing to skip.
		}
	}
	return i, ""
}

// gitSymbolicRefRule allows `git symbolic-ref HEAD` (one name reads it); a second operand sets
// it, and `-d`/`--delete` removes it.
func gitSymbolicRefRule(rest []string) (string, bool) {
	operands := 0
	for _, a := range rest {
		switch {
		case a == "-d" || a == "--delete":
			return "git symbolic-ref " + a + " deletes a reference", true
		case !strings.HasPrefix(a, "-"):
			operands++
		default:
			// -q, --short, --recurse: they only format what is read.
		}
	}
	if operands > 1 {
		return "git symbolic-ref with a target sets the reference", true
	}
	return "", false
}
