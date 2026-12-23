package policy

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/madkoding/motita/internal/readonly"
)

// Everyday lines of programs that can also do much more.
//
// `tar`, `find -exec`, `curl` and `mktemp` are asked about as programs nobody can check, and most of the
// time they do what a silent command does already: read, write in the workspace, or call the server the
// line has just started. Each rule here is a list of what is known to do only that. One option that is
// not on it, or a value only the shell knows, and the line is asked about as before.

// ordinary are those rules by program. The program has to be named without a path.
var ordinary = map[string]func(m Mode, args []string, dir string) (Decision, bool){
	"mktemp": Mode.mktempDecision,
	"tar":    Mode.tarDecision,
	"unzip":  Mode.unzipDecision,
	"find":   Mode.findDecision,
	"go":     Mode.coverDecision,
	"curl":   Mode.localRequestDecision,
}

// ordinaryDecision is the answer of the rule of a program, when it has one and knows every word.
func (m Mode) ordinaryDecision(command string, args []string, dir string) (Decision, bool) {
	rule, ok := ordinary[command]
	if !ok || slices.ContainsFunc(args, expandsVariable) {
		return Decision{}, false
	}
	return rule(m, args, dir)
}

// mktempDecision answers mktemp: in the run's own temporary directory, or by a template that is a write
// like any other.
func (m Mode) mktempDecision(args []string, dir string) (Decision, bool) {
	if makesTemp("mktemp", args) {
		return Decision{Allow, "mktemp makes a file in the temporary directory of the run", "temp-file", false}, true
	}
	operands := rmTargets(args)
	if len(operands) != 1 || slices.ContainsFunc(args, func(a string) bool {
		return a != operands[0] && !makesTemp("mktemp", []string{a})
	}) {
		return Decision{}, false
	}
	return m.landing("mktemp", operands[0], dir)
}

// landing answers a program that makes its files at a place of the line.
func (m Mode) landing(name, place, dir string) (Decision, bool) {
	if m.at != nil && m.at.unseen && isRelative(place) {
		return Decision{}, false
	}
	if d, hit := m.gitInternals(fmt.Sprintf("%q", name), []string{place}, dir); hit {
		return d, true
	}
	if m.outside([]string{place}, dir) != "" {
		return Decision{Ask, fmt.Sprintf("%q writes to %q, which is outside the directory this task "+
			worksInFormat, name, place, dir), "write-outside-workspace", false}, true
	}
	return Decision{Allow, fmt.Sprintf("%q writes inside the workspace (%s)", name, dir),
		"write-inside-workspace", false}, true
}

// tarLetters are the options of tar that only say how to read an archive. The first word may carry them
// without a dash.
var tarLetters = regexp.MustCompile(`^-?[txzjJvkpa]*f$`)

// plainName is a file name that no program takes for an option, a pattern or another machine's.
var plainName = regexp.MustCompile(`^[\pL\pN_./@+,=%~ -]+$`)

// tarDecision answers `tar tzf x.tgz`, which lists, and `tar xzf x.tgz -C sub`, which writes there: tar
// itself keeps the names of an archive below the folder it extracts to.
func (m Mode) tarDecision(args []string, dir string) (Decision, bool) {
	if len(args) < 2 || !tarLetters.MatchString(args[0]) {
		return Decision{}, false
	}
	return m.archive("tar", archiveLine{
		lists:    strings.Contains(args[0], "t"),
		extracts: strings.Contains(args[0], "x"),
		into:     "-C",
		plain:    regexp.MustCompile(`^--strip-components=\d+$`),
		names:    args[1:],
	}, dir)
}

// unzipLetters are the options of unzip that only say what to print and whether to replace a file.
var unzipLetters = regexp.MustCompile(`^-[ltvpqonj]+$`)

// unzipDecision answers `unzip -l x.zip` and `unzip -o x.zip -d sub` the same way.
func (m Mode) unzipDecision(args []string, dir string) (Decision, bool) {
	lists := slices.ContainsFunc(args, func(a string) bool {
		return unzipLetters.MatchString(a) && strings.ContainsAny(a, "ltvp")
	})
	return m.archive("unzip", archiveLine{lists: lists, extracts: !lists, into: "-d", plain: unzipLetters,
		names: args}, dir)
}

// archiveLine is what tar and unzip are told: to list or to extract, the option that names the folder,
// the options that change nothing, and the rest of the line.
type archiveLine struct {
	lists, extracts bool
	into            string
	plain           *regexp.Regexp
	names           []string
}

// archive answers a line that lists or extracts an archive.
func (m Mode) archive(name string, line archiveLine, dir string) (Decision, bool) {
	folder, archives := ".", 0
	for i := 0; i < len(line.names); i++ {
		a := line.names[i]
		switch {
		case a == line.into && i+1 < len(line.names) && folder == ".":
			i++
			folder = line.names[i]
		case line.plain.MatchString(a):
		case strings.HasPrefix(a, tempMark), !strings.HasPrefix(a, "-") && plainName.MatchString(a):
			archives++
		default:
			return Decision{}, false
		}
	}
	switch {
	case archives == 0 || line.lists == line.extracts:
		return Decision{}, false
	case line.lists:
		return Decision{Allow, name + " only lists what is in the archive", "reader", false}, true
	case m.Unconfined:
		// A link an archive made before may lead the next one out, and nothing stops it here.
		return Decision{}, false
	default:
		return m.landing(name, folder, dir)
	}
}

// findReaders are the readers find may hand the files it finds: xargsReaders, and what names a file.
func findReaders(name string) bool {
	return xargsReaders[name] || name == "file" || name == "echo" || name == "basename" || name == "dirname"
}

// findDecision answers `find … -exec grep -n x {} +`, whose program only reads: a find that runs one of
// findReaders is the reader it is without it.
func (m Mode) findDecision(args []string, _ string) (Decision, bool) {
	var rest []string
	for i := 0; i < len(args); i++ {
		if args[i] != "-exec" {
			rest = append(rest, args[i])
			continue
		}
		size := slices.IndexFunc(args[i+1:], func(a string) bool { return a == ";" || a == "+" })
		if size < 1 || !findReaders(args[i+1]) || !readonly.Check(args[i+1], args[i+2:i+1+size]).Allowed {
			return Decision{}, false
		}
		i += size + 1
	}
	if len(rest) == len(args) || !readonly.Check("find", rest).Allowed {
		return Decision{}, false
	}
	return Decision{Allow, "find hands what it finds to a program that only reads", "reader", false}, true
}

// coverDecision answers `go tool cover -func=c.out`, which prints a coverage profile. Any other tool,
// and the page that -html opens, are asked about.
func (m Mode) coverDecision(args []string, _ string) (Decision, bool) {
	if len(args) == 4 && args[2] == "-func" {
		args = []string{args[0], args[1], args[2] + "=" + args[3]}
	}
	if len(args) != 3 || args[0] != "tool" || args[1] != "cover" || !strings.HasPrefix(args[2], "-func=") {
		return Decision{}, false
	}
	return Decision{Allow, "go tool cover -func only prints a coverage profile", "reader", false}, true
}

// curlLetters are the options of curl without a value that change neither where it goes nor what it
// writes, and curlValued the ones whose value is a number or a text to print.
var (
	curlLetters = regexp.MustCompile(`^-[sSfvikIgN#]+$`)
	curlFlags   = map[string]bool{"--silent": true, "--show-error": true, "--fail": true, "--verbose": true,
		"--include": true, "--insecure": true, "--head": true, "--globoff": true, "--no-buffer": true,
		"--retry-connrefused": true, "--fail-with-body": true, "--compressed": true, "--no-progress-meter": true}
	curlValued = map[string]bool{"-m": true, "--max-time": true, "--connect-timeout": true, "--retry": true,
		"--retry-delay": true, "--retry-max-time": true, "-H": true, "--header": true, "-w": true, "--write-out": true}
	thisMachine = regexp.MustCompile(`^(https?://)?(localhost|127\.0\.0\.1|\[::1\])(:\d+)?(/[^\\@]*)?$`)
)

// localRequestDecision answers a curl that only asks this machine for something, in a line that starts
// the server: `npm start & sleep 2; curl localhost:3000`. It is a GET or a HEAD, printed. Sending data,
// another method, a file to write, a redirect to follow and any other host are asked about. So is the
// request on its own: a command nobody approved has a loopback of its own (sandbox.isolate_network), and
// one that ran in silence would find nothing there of the server that is running outside.
func (m Mode) localRequestDecision(args []string, _ string) (Decision, bool) {
	if m.at == nil || !m.at.serves {
		return Decision{}, false
	}
	urls := 0
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case curlLetters.MatchString(a), curlFlags[a]:
		case i+1 < len(args) && (a == "-o" || a == "--output") && args[i+1] == "/dev/null":
			i++
		case i+1 < len(args) && curlValued[a] && !strings.HasPrefix(args[i+1], "@") && !strings.Contains(args[i+1],
			"%output"):
			i++
		case thisMachine.MatchString(a):
			urls++
		default:
			return Decision{}, false
		}
	}
	return Decision{Allow, "curl only asks a server of this machine for an answer to print", "local-request", false},
		urls > 0
}

// harmlessGoFlags are the values of GOFLAGS that name no program and no other file: go takes them the
// same on its command line, where they are silent.
var harmlessGoFlags = regexp.MustCompile(`^(?:-(?:mod=(?:mod|vendor|readonly)|count=\d+|race|v|short|trimpath|` +
	`tags=[\w.,]+|buildvcs=(?:true|false|auto)|p=\d+|timeout=[\dhms.]+)(?: +|$))*$`)

// harmlessValue says a variable that can change what the next commands run or load has a value here that
// does not: GOFLAGS with ordinary options, and PYTHONPATH with folders of the workspace, whose code runs
// in silence already. Where nothing confines that code it is asked about, and so is the variable.
func (m Mode) harmlessValue(assignment, dir string) bool {
	name, value, _ := strings.Cut(assignment, "=")
	switch {
	case name == "GOFLAGS":
		return harmlessGoFlags.MatchString(value)
	case name != "PYTHONPATH" || expandsVariable(value) || strings.Contains(value, tempMark),
		m.Unconfined && !m.TrustUnconfinedRuns:
		return false
	}
	return m.outside(filepath.SplitList(value), dir) == ""
}

// runnerValue is readonly.RunnerAssignment without the values harmlessValue knows.
func (m Mode) runnerValue(assignment, dir string) (string, bool) {
	if m.harmlessValue(assignment, dir) {
		return "", false
	}
	return readonly.RunnerAssignment(assignment)
}
