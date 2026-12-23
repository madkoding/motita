package policy

import (
	"math"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/madkoding/motita/internal/shellread"
)

// What the variables of a line hold.
//
// `for f in a b; do rm "$f"; done` removes a and b, and `D=build; rm -rf $D` removes build: whoever
// reads the line sees it, so the guardrails judge the value and not the `$`. Only what the line
// itself says is used. A variable that comes from outside the line, or that a command fills in, is a
// value nobody here can see, and it stays one.

const (
	// tempMark opens a path inside the temporary directory of the run ($TMPDIR), which is private to
	// it and deleted after it. It is a private character, so no path the line writes is taken for one.
	tempMark = "\uE001"
	tempDir  = tempMark + "/tmp"
	tempFile = tempMark + "/mktemp"
	// pipeFile is the file of a `<(…)`: the shell makes it for the command and nobody else has it.
	pipeFile = tempMark + "/pipe"
	// The most values one variable, and one command, are judged with, the longest value followed and
	// the most steps spent working values out. Past them the line is one nobody can check.
	maxValues     = 256
	maxValueBytes = 64 << 10
	maxValueSteps = 20000
)

// choice is one thing an expansion may be; known is false for a value nobody can see.
type choice struct {
	value string
	known bool
}

// setting is one place of the line that gives a variable a value.
type setting struct {
	// at is the command that does it, and from and until the commands that surely come after it.
	at, from, until int
	// words are the values, or none when they are not written in the line; divided says the shell
	// makes several words of each (a loop) and not one (an assignment).
	words   []shellread.Word
	divided bool
}

// move is a `cd` of the line.
type move struct {
	at, until int
	target    shellread.Word
	always    bool
}

// variables is what a line does to its variables and its directory.
type variables struct {
	mode  Mode
	dir   string
	order map[*shellread.Command]int
	next  int
	sets  map[string][]setting
	moves []move
	// lost says the line runs text of its own (source, eval), which may set any variable.
	lost bool
	// functions are the names the line defines.
	functions map[string]bool
	busy      map[string]bool
	steps     int
	// tooMany says there was more to work out than the limits allow.
	tooMany bool
}

// readVariables goes over the whole line before any of it is judged.
func readVariables(m Mode, s *shellread.Script, dir string) *variables {
	v := &variables{mode: m, dir: dir, order: map[*shellread.Command]int{}, sets: map[string][]setting{},
		functions: map[string]bool{}, busy: map[string]bool{}}
	v.script(s, true)
	return v
}

// script numbers the commands of s, those of its substitutions before the command they are in, and
// records what each one sets. What a substitution sets is only sure inside it.
func (v *variables) script(s *shellread.Script, whole bool) {
	from := v.next
	for i, c := range s.Commands {
		for _, sub := range c.Subs {
			v.script(sub, false)
		}
		v.order[c] = v.next
		v.next++
		v.command(c, loopLength(s.Commands[i:]))
	}
	if whole {
		return
	}
	for name, all := range v.sets {
		for i := range all {
			if all[i].at >= from {
				v.sets[name][i].until = min(all[i].until, v.next)
			}
		}
	}
	for i := range v.moves {
		if v.moves[i].at >= from {
			v.moves[i].until = min(v.moves[i].until, v.next)
		}
	}
}

// number gives every command of s the same place in the order.
func (v *variables) number(s *shellread.Script, at int) {
	for _, c := range s.Commands {
		v.order[c] = at
		for _, sub := range c.Subs {
			v.number(sub, at)
		}
	}
}

// loopLength is how many commands follow the first one inside it.
func loopLength(commands []*shellread.Command) int {
	n := 1
	for n < len(commands) && commands[n].Depth > commands[0].Depth {
		n++
	}
	return n - 1
}

// set records one setting.
func (v *variables) set(name string, c *shellread.Command, sure bool, words ...shellread.Word) {
	s := setting{at: v.order[c], words: words, from: math.MaxInt, until: math.MaxInt}
	if sure {
		s.from = s.at + 1
	}
	v.sets[name] = append(v.sets[name], s)
}

// command records what one command sets.
func (v *variables) command(c *shellread.Command, inside int) {
	for _, name := range c.Sets {
		v.set(name, c, false)
	}
	switch c.Kind {
	case shellread.Loop:
		v.set(c.Name, c, true, c.Words...)
		last := &v.sets[c.Name][len(v.sets[c.Name])-1]
		last.divided, last.until = true, v.order[c]+inside+1
	case shellread.Function:
		v.functions[c.Name] = true
	case shellread.Simple:
		for _, a := range c.Assigns {
			v.assign(a, c, c.Always && len(c.Words) == 0)
		}
		if len(c.Words) > 0 {
			v.builtin(c)
		}
	}
}

// assign records `NAME=value`.
func (v *variables) assign(a shellread.Assign, c *shellread.Command, sure bool) {
	if a.Plain {
		v.set(a.Name, c, sure, a.Values...)
		return
	}
	v.set(a.Name, c, false)
}

// declaring are the builtins whose arguments are variables, with a value or without one.
var declaring = map[string]bool{
	"export": true, "declare": true, "typeset": true, "local": true, "readonly": true,
}

// builtin records what a builtin sets.
func (v *variables) builtin(c *shellread.Command) {
	words := c.Words
	for len(words) > 1 && (words[0].Text() == "command" || words[0].Text() == "builtin") {
		words = words[1:]
	}
	name := words[0].Text()
	switch {
	case declaring[name]:
		for _, w := range words[1:] {
			if a, ok := w.Assignment(); ok {
				v.assign(a, c, c.Always)
			} else if name != "export" && name != "readonly" {
				v.set(w.Text(), c, false) // `local D` starts again with no value
			}
		}
	case name == "cd" || name == "pushd" || name == "popd":
		m := move{at: v.order[c], until: math.MaxInt, always: c.Always && len(words) == 2 && name == "cd"}
		if len(words) == 2 {
			m.target = words[1]
		}
		v.moves = append(v.moves, m)
	case name == "source" || name == "." || name == "eval":
		v.lost = true
	default:
		for _, set := range setByBuiltin(name, texts(words[1:])) {
			v.set(set, c, false)
		}
	}
}

// texts are the words as text.
func texts(words []shellread.Word) []string {
	out := make([]string, 0, len(words))
	for _, w := range words {
		out = append(out, w.Text())
	}
	return out
}

// readValued are the options of read, and of mapfile, that take the next argument.
var readValued = map[string]map[string]bool{
	"read":      {"-d": true, "-i": true, "-n": true, "-N": true, "-p": true, "-t": true, "-u": true},
	"mapfile":   {"-d": true, "-n": true, "-O": true, "-s": true, "-u": true, "-c": true, "-C": true},
	"readarray": {"-d": true, "-n": true, "-O": true, "-s": true, "-u": true, "-c": true, "-C": true},
}

// setByBuiltin are the variables a builtin sets from what it reads: `read NAME`, `printf -v NAME`,
// `mapfile NAME`, `getopts OPTS NAME`, `wait -p NAME`, `unset NAME`.
func setByBuiltin(name string, args []string) []string {
	switch name {
	case "read", "mapfile", "readarray", "unset":
		var out []string
		for i := 0; i < len(args); i++ {
			switch {
			case readValued[name][args[i]]:
				i++
			case !strings.HasPrefix(args[i], "-"):
				out = append(out, args[i])
			}
		}
		return out
	case "printf", "wait":
		option := map[string]string{"printf": "-v", "wait": "-p"}[name]
		for i, a := range args {
			if a == option && i+1 < len(args) {
				return args[i+1 : i+2]
			}
			if glued, ok := strings.CutPrefix(a, option); ok && glued != "" {
				return []string{glued}
			}
		}
	case "getopts":
		if len(args) > 1 {
			return args[1:2]
		}
	}
	return nil
}

// step counts one step of the work, and says whether there is any left.
func (v *variables) step() bool {
	v.steps++
	v.tooMany = v.tooMany || v.steps > maxValueSteps
	return !v.tooMany
}

// unseenValue is the only choice for a value nobody can see.
var unseenValue = []choice{{}}

// numbers are the parameters that are always a number: the process, the last status, how many
// arguments there are. As a part of a path, one number is like any other.
var numbers = map[string]bool{"$": true, "?": true, "#": true}

// choices are the things an expansion may be when the command numbered at runs.
func (v *variables) choices(e *shellread.Expansion, at int) []choice {
	switch {
	case !v.step():
		return unseenValue
	case e.Pipe:
		return []choice{{pipeFile, true}}
	case e.Sub != nil:
		return v.output(e.Sub, at)
	case !e.Whole || v.lost:
		return unseenValue
	case numbers[e.Name]:
		return []choice{{"0", true}}
	case len(v.sets[e.Name]) == 0:
		return v.inherited(e.Name, at)
	case v.busy[e.Name]:
		return unseenValue
	}
	v.busy[e.Name] = true
	defer delete(v.busy, e.Name)
	return v.named(e.Name, at)
}

// named is choices for a variable.
func (v *variables) named(name string, at int) []choice {
	var out []choice
	sure := false
	for _, s := range v.sets[name] {
		sure = sure || at >= s.from && at < s.until
		out = append(out, v.valuesOf(s)...)
	}
	if !sure {
		out = append(out, choice{})
	}
	return v.distinct(out)
}

// distinct drops the repeated choices and holds what is left to maxValues.
func (v *variables) distinct(all []choice) []choice {
	var out []choice
	seen := map[choice]bool{}
	for _, c := range all {
		if !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	if len(out) > maxValues {
		v.tooMany = true
		return unseenValue
	}
	return out
}

// inherited is a variable the line does not set. Only two are known: the directory the line is in
// and the run's own temporary directory.
func (v *variables) inherited(name string, at int) []choice {
	switch name {
	case "PWD":
		return v.whereItIs(at)
	case "TMPDIR":
		return v.temporary(tempDir)
	default:
		return unseenValue
	}
}

// temporary is a path in the run's own temporary directory, which only exists where the sandbox
// confines the run.
func (v *variables) temporary(value string) []choice {
	if v.mode.Unconfined {
		return unseenValue
	}
	return []choice{{value, true}}
}

// valuesOf are the values of one setting.
func (v *variables) valuesOf(s setting) []choice {
	if len(s.words) == 0 {
		return unseenValue
	}
	var out []choice
	for _, w := range s.words {
		for _, lookup := range v.lookups(w.Expansions(), s.at) {
			values := []string{w.Value(lookup)}
			if s.divided {
				fields, ok := w.Fields(lookup)
				v.tooMany = v.tooMany || !ok
				values = fields
			}
			for _, value := range values {
				v.tooMany = v.tooMany || len(value) > maxValueBytes
				if strings.Contains(value, shellread.Dynamic) || v.tooMany {
					out = append(out, choice{})
					continue
				}
				out = append(out, choice{value, true})
			}
		}
	}
	return out
}

// lookups are the ways to fill in the expansions of a command: one for each combination of what
// they may be.
func (v *variables) lookups(expansions []*shellread.Expansion, at int) []shellread.Lookup {
	ways := []map[string]choice{{}}
	for _, e := range expansions {
		if _, done := ways[0][e.Raw]; done {
			continue
		}
		var more []map[string]choice
		for _, c := range v.choices(e, at) {
			for _, way := range ways {
				next := map[string]choice{e.Raw: c}
				for raw, chosen := range way {
					next[raw] = chosen
				}
				more = append(more, next)
			}
			if len(more) > maxValues {
				v.tooMany = true
				return []shellread.Lookup{func(*shellread.Expansion) (string, bool) { return "", false }}
			}
		}
		ways = more
	}
	out := make([]shellread.Lookup, 0, len(ways))
	for _, way := range ways {
		out = append(out, func(e *shellread.Expansion) (string, bool) { return way[e.Raw].value, way[e.Raw].known })
	}
	return out
}

// place is a directory of the line; certain is false when nobody can tell which one it is.
type place struct {
	dir     string
	certain bool
	// unseen says a `cd` led to a folder that is a value nobody can see.
	unseen bool
	// back is the folder `cd -` returns to, when it is sure.
	back string
	// serves is judge.serves.
	serves bool
}

// placeAt is where the command numbered at runs. A `cd` counts when it surely ran and its folder is
// there: after one that may fail, the line is still where it was.
func (v *variables) placeAt(at int) place {
	here := place{dir: v.dir, certain: v.dir != ""}
	for _, m := range v.moves {
		if m.at >= at || at >= m.until {
			continue
		}
		here = v.moved(here, m)
	}
	return here
}

// moved is where a move leads from here.
func (v *variables) moved(here place, m move) place {
	target := ""
	if m.always {
		ways := v.lookups(m.target.Expansions(), m.at)
		target = m.target.Value(ways[0])
		if len(ways) > 1 {
			target = ""
		}
	}
	if target == "-" && here.back != "" {
		target = here.back
	}
	if target == "" || strings.HasPrefix(target, "-") || strings.HasPrefix(target, "~") || expandsVariable(target) {
		return place{dir: here.dir, unseen: here.unseen || expandsVariable(target)}
	}
	next := place{dir: filepath.Clean(target), certain: true}
	if !filepath.IsAbs(target) {
		next = place{dir: filepath.Join(here.dir, target), certain: here.certain, unseen: here.unseen}
	}
	next.certain = next.certain && isDirectory(next.dir)
	if here.certain && next.certain {
		next.back = here.dir
	}
	return next
}

// stays says no `cd` later in the line can bring it back to the command numbered at, as one in a loop
// or after a function's definition does.
func (v *variables) stays(c *shellread.Command) bool {
	if c.Depth == 0 {
		return true
	}
	for _, m := range v.moves {
		if m.at > v.order[c] {
			return false
		}
	}
	return true
}

// whereItIs is the directory as a value.
func (v *variables) whereItIs(at int) []choice {
	if here := v.placeAt(at); here.certain {
		return []choice{{here.dir, true}}
	}
	return unseenValue
}

// dateFormat is a `date` format that prints letters, digits and marks no path is made of.
var dateFormat = regexp.MustCompile(`^\+(?:%[YymdHMSsjNaAbBFTuVI]|[A-Za-z0-9_.:-])+$`)

// output is what a substitution prints, for the few commands whose output the line itself decides.
func (v *variables) output(s *shellread.Script, at int) []choice {
	if len(s.Commands) == 0 {
		return []choice{{"", true}}
	}
	// A number, a commit, a date and the name of a branch are all a word that is not a path and not an
	// option: which one makes no difference to what is judged.
	last := s.Commands[len(s.Commands)-1]
	words := texts(last.Words)
	if last.Kind != shellread.Simple || len(words) == 0 || len(last.Assigns) > 0 ||
		len(last.Redirects) > 0 && words[0] != "wc" {
		return unseenValue
	}
	counts := words[0] == "wc" && len(rmTargets(words[1:])) == 0 && last.Depth == 0
	line := strings.Join(words, " ")
	switch {
	case counts:
		return []choice{{"0", true}}
	case len(s.Commands) > 1:
		return unseenValue
	case line == "cat" && len(last.Heredocs) == 1 && last.Heredocs[0].Literal:
		return []choice{{strings.TrimRight(last.Heredocs[0].Body, "\n"), true}}
	case line == "pwd":
		return v.whereItIs(at)
	case line == "git rev-parse --show-toplevel":
		return v.repository(at)
	case line == "git rev-parse HEAD", line == "git rev-parse --short HEAD",
		line == "git rev-parse --abbrev-ref HEAD", line == "git branch --show-current",
		words[0] == "date" && len(words) == 2 && dateFormat.MatchString(words[1]):
		return []choice{{"0", true}}
	case makesTemp(words[0], words[1:]):
		return v.temporary(tempFile)
	default:
		return unseenValue
	}
}

// repository is the top of the repository the line is in.
func (v *variables) repository(at int) []choice {
	here := v.whereItIs(at)[0]
	if !here.known {
		return unseenValue
	}
	for dir := here.value; ; dir = path.Dir(dir) {
		if exists(filepath.Join(dir, ".git")) {
			return []choice{{dir, true}}
		}
		if dir == path.Dir(dir) {
			return unseenValue
		}
	}
}

// makesTemp says a command is a mktemp that makes its file in the run's temporary directory.
func makesTemp(name string, args []string) bool {
	if name != "mktemp" {
		return false
	}
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "-d", a == "-q", a == "-dq", a == "-qd", a == "--directory", a == "--quiet":
		case a == "-t" && i+1 < len(args) && !strings.ContainsAny(args[i+1], "/"+shellread.Dynamic):
			i++
		default:
			return false
		}
	}
	return true
}
