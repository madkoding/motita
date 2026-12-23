package policy

import (
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/madkoding/motita/internal/readonly"
	"github.com/madkoding/motita/internal/shellread"
)

// Part is one thing a line does, with what the guardrails answer to it on its own: a command, a file
// it writes to, a variable it sets.
type Part struct {
	Decision Decision
	// Words are the program and its arguments as they will run, a value nobody can see written after
	// shellread.Dynamic. They are empty for a redirection and for an assignment.
	Words []string
}

// judge reads a line and answers each of its parts. DecideLine takes the worst of them, and the
// approvals (package approvals) what each one is, so the two cannot see different lines.
type judge struct {
	mode  Mode
	dir   string
	vars  *variables
	parts []Part
	// heredoc says some command of the line reads one: it may be an interpreter's program.
	heredoc bool
	// code says a variable of the line holds text with a substitution in it, which bash runs when it
	// evaluates the variable as an expression.
	code bool
	// trapped says the commands being judged are a trap's, which run nobody knows when nor where.
	trapped bool
	// serves says the line leaves a command running behind it, which may be a server.
	serves bool
}

// Parts answers every part of a line, in the order they are written, the substitutions last.
// readable is false when some of the line could not be read; the first part then says why.
func (m Mode) Parts(line, dir string) (parts []Part, readable bool) {
	script := shellread.Read(line)
	j := &judge{mode: m, dir: dir, vars: readVariables(m, script, dir)}
	j.look(script)
	j.script(script)
	if j.vars.tooMany && script.Unreadable == "" {
		script.Unreadable = "its variables have too many values to follow"
	}
	if script.Unreadable != "" {
		// It goes first: of two questions, this is the one that says why the line cannot be checked.
		read := j.parts
		j.parts = nil
		j.asks(script.Unreadable+", so the line", "line-unreadable")
		j.parts = append(j.parts, read...)
	}
	return j.parts, script.Unreadable == ""
}

// add records a part, with the marks of the reading written as a person would write them in its reason.
func (j *judge) add(d Decision, words []string) {
	d.Reason = asWritten.Replace(d.Reason)
	j.parts = append(j.parts, Part{Decision: d, Words: words})
}

// asWritten turns the marks of the reading back into what the line says, in the text of a word and
// in one a reason quotes.
var asWritten = strings.NewReplacer(shellread.Dynamic, "$", `\ue000`, "$",
	pipeFile, "<(…)", `\ue001/pipe`, "<(…)", tempFile, "$(mktemp)", `\ue001/mktemp`, "$(mktemp)", tempDir, "$TMPDIR",
	`\ue001/tmp`, "$TMPDIR")

// look goes over the line for what changes how its commands are judged.
func (j *judge) look(s *shellread.Script) {
	for _, c := range s.Commands {
		j.heredoc = j.heredoc || len(c.Heredocs) > 0
		j.serves = j.serves || c.Next == "&"
		for _, a := range c.Assigns {
			j.code = j.code || holdsCode(a.Values)
		}
		if c.Kind == shellread.Loop {
			j.code = j.code || holdsCode(c.Words)
		}
		for _, sub := range c.Subs {
			j.look(sub)
		}
	}
}

// holdsCode says a word is written with a substitution that the shell keeps as text.
func holdsCode(words []shellread.Word) bool {
	for _, w := range words {
		if text := w.Text(); strings.Contains(text, "$(") || strings.Contains(text, "`") {
			return true
		}
	}
	return false
}

// script judges the commands of a script, and then what their substitutions run.
func (j *judge) script(s *shellread.Script) {
	for _, c := range s.Commands {
		j.command(c)
	}
	for _, c := range s.Commands {
		for _, sub := range c.Subs {
			j.script(sub)
		}
		for _, h := range c.Heredocs {
			if !h.Literal && len(c.Subs) > 0 {
				j.asks("a heredoc with an unquoted delimiter runs the substitutions in its body, and what they write in it",
					"heredoc-substitution")
				break
			}
		}
	}
}

// command judges one command with every value its variables may have.
func (j *judge) command(c *shellread.Command) {
	j.names(c)
	switch c.Kind {
	case shellread.Function:
		if shellBuiltins[c.Name] || trustedOutput[c.Name] {
			j.asks(fmt.Sprintf("a function takes the name of %q, so what the commands after it run", c.Name),
				"line-unreadable")
		}
		return
	case shellread.Loop, shellread.Case:
		// The words of a loop and of a case are data.
		return
	case shellread.Arithmetic, shellread.Test:
		j.add(Decision{Allow, "this only compares or counts", "reader", false}, nil)
	}
	var expansions []*shellread.Expansion
	for _, w := range c.Words {
		expansions = append(expansions, w.Expansions()...)
	}
	for _, r := range c.Redirects {
		expansions = append(expansions, r.Target.Expansions()...)
	}
	for _, a := range c.Assigns {
		for _, w := range a.Values {
			expansions = append(expansions, w.Expansions()...)
		}
	}
	for _, lookup := range j.vars.lookups(expansions, j.vars.order[c]) {
		if c.Kind == shellread.Simple {
			j.simple(c, lookup, len(expansions) > 0)
		}
		j.redirects(c, lookup)
	}
}

// trustedOutput are the programs whose output variables.output takes for granted.
var trustedOutput = map[string]bool{"git": true, "mktemp": true, "cat": true, "wc": true, "date": true}

// names asks about a command that sets, by some other way than an assignment, a variable that changes
// what the commands after it run, and about one that evaluates text as an expression.
func (j *judge) names(c *shellread.Command) {
	set := append([]string{}, c.Sets...)
	evaluated := c.Evaluates && j.code
	switch c.Kind {
	case shellread.Loop:
		set = append(set, c.Name)
	case shellread.Test:
		evaluated = evaluated || comparesNumbers(texts(c.Words)) && (j.code || holdsCode(c.Words))
	case shellread.Simple:
		name, args := builtinOf(texts(c.Words))
		if name != "unset" {
			set = append(set, setByBuiltin(name, args)...)
		}
		if name != "export" && declaring[name] && anyBundleHas(args, "n") {
			j.asks(name+" -n makes a name stand for another variable, so what is set through it", "environment-runs-code")
		}
		evaluated = evaluated || evaluates(name, args) && (j.code || holdsCode(c.Words)) ||
			slices.ContainsFunc(args, func(a string) bool { return setsBuiltin[name] && indexWithCode.MatchString(a) })
	}
	for _, name := range set {
		reason, runs := readonly.RunnerAssignment(name + "=x")
		switch {
		case runs:
			j.asks(reason+", so the commands after it", "environment-runs-code")
		case strings.Contains(name, shellread.Dynamic):
			j.asks("the name of the variable is a value of its own, so what it changes", "environment-runs-code")
		}
	}
	if evaluated {
		j.asks("bash runs the substitutions in a value it evaluates, and one is written there, so the line",
			"line-unreadable")
	}
}

// asks records a question about something that cannot be checked.
func (j *judge) asks(what, rule string) {
	j.add(j.mode.unclassified(what+" cannot be checked", rule), nil)
}

// builtinOf is the program of a command and its arguments, behind `command` and `builtin`.
func builtinOf(words []string) (string, []string) {
	if len(words) == 0 {
		return "", nil
	}
	name, args, _ := readonly.Unwrap(words[0], words[1:])
	if name == "builtin" && len(args) > 0 {
		return args[0], args[1:]
	}
	return name, args
}

// setsBuiltin are the builtins that take the name of a variable, whose index bash evaluates.
var setsBuiltin = map[string]bool{"read": true, "printf": true, "unset": true, "declare": true, "typeset": true,
	"local": true, "readonly": true, "export": true, "mapfile": true, "readarray": true, "getopts": true, "wait": true}

// indexWithCode is an array element whose index holds a substitution.
var indexWithCode = regexp.MustCompile("^[A-Za-z_][A-Za-z0-9_]*\\[[^\\]]*(?:\\$\\(|`)")

// evaluates says a builtin works out the text it is given as an expression.
func evaluates(name string, args []string) bool {
	return name == "let" || (name == "[" || name == "test") && slices.Contains(args, "-v")
}

// comparesNumbers says a `[[ ]]` evaluates its operands.
func comparesNumbers(words []string) bool {
	return slices.ContainsFunc(words, func(w string) bool {
		return slices.Contains([]string{"-eq", "-ne", "-lt", "-le", "-gt", "-ge", "-v"}, w)
	})
}

// simple judges a program with its arguments, one way its variables may be filled in.
func (j *judge) simple(c *shellread.Command, lookup shellread.Lookup, filled bool) {
	var words []string
	for _, w := range c.Words {
		fields, ok := w.Fields(lookup)
		j.vars.tooMany = j.vars.tooMany || !ok
		words = append(words, fields...)
	}
	m := j.modeAt(c)
	for _, a := range c.Assigns {
		j.assignment(m, a, lookup, words)
	}
	if len(words) == 0 {
		return
	}
	name, args := words[0], words[1:]
	if name == "trap" {
		j.trap(c, args)
		return
	}
	if filled {
		if d, hit := mandatory(baseName(name), args, j.dir); hit {
			j.add(d, words)
			return
		}
	}
	if j.givenAsText(name, args) {
		j.asks(fmt.Sprintf("%q is given a program as a heredoc, and text that is run", baseName(name)), "heredoc-program")
		return
	}
	d, hit := m.missingTool(name)
	if !hit {
		d = m.dynamicDecision(name, args, j.dir)
	}
	if j.vars.functions[name] && (d.Rule == "unclassified" || d.Rule == "tool-missing") {
		d = Decision{Allow, fmt.Sprintf("%q is a function of the line, judged by the commands in it", name), "function",
			false}
	}
	if m.PowerShell {
		d = powerShellVerdict(d, words)
	}
	j.add(d, words)
}

// modeAt is the mode with where in the line's movements the command runs.
func (j *judge) modeAt(c *shellread.Command) Mode {
	here := j.vars.placeAt(j.vars.order[c])
	m := j.mode
	here.certain = here.certain && j.vars.stays(c) && !j.trapped
	here.serves = j.serves
	m.at = &here
	return m
}

// assignment judges one `NAME=value`: on its own, or in front of the program in words.
func (j *judge) assignment(m Mode, a shellread.Assign, lookup shellread.Lookup, words []string) {
	value := shellread.Dynamic // what NAME+= and NAME=(…) make of it is not worked out
	if a.Plain {
		value = a.Values[0].Value(lookup)
	}
	if a.Name == "IFS" && len(words) > 0 && words[0] == "read" {
		return // it only says where read divides its line
	}
	if reason, runs := m.runnerValue(a.Name+"="+value, j.dir); runs {
		j.asks(reason+", so the commands after it", "environment-runs-code")
		return
	}
	// On its own the shell sets the variable for the rest of the line, as export does. In front of a
	// program it is that program's environment, and the program is what is judged.
	if len(words) == 0 {
		j.add(Decision{Allow, "this only sets a variable for the commands after it", "assignment", false}, nil)
	}
}

// givenAsText says a program is an interpreter that takes what it runs from a heredoc of the line: it
// is given no script of its own.
func (j *judge) givenAsText(name string, args []string) bool {
	if !j.heredoc {
		return false
	}
	inner, innerArgs, _ := readonly.Unwrap(name, args)
	inner = baseName(inner)
	if inner == "eval" || inner == "source" || inner == "." {
		return true
	}
	if !interpreters[inner] && !isShellName(inner) {
		return false
	}
	operands := rmTargets(innerArgs)
	return len(operands) == 0 || operands[0] == "-" || operands[0] == "/dev/stdin" || operands[0] == pipeFile ||
		anyBundleHas(innerArgs, "s")
}

// anyBundleHas is shortBundleHas for the arguments before the first operand.
func anyBundleHas(args []string, letters string) bool {
	for _, a := range args {
		if !strings.HasPrefix(a, "-") {
			return false
		}
		if shortBundleHas(a, letters) {
			return true
		}
	}
	return false
}

// trap judges `trap 'COMMANDS' SIGNAL` by the commands, which run in this same shell.
func (j *judge) trap(c *shellread.Command, args []string) {
	operands := rmTargets(args)
	if len(args) == 0 || args[0] == "-p" || args[0] == "-l" || operands[0] == "-" || operands[0] == "" {
		j.add(Decision{Allow, "trap only sets what the shell does with a signal", "shell-state", false}, nil)
		return
	}
	if len(c.Words) < 2 || len(c.Words[1].Expansions()) > 0 {
		j.asks("trap runs a value that is not written in the line, which", "unclassified")
		return
	}
	action := shellread.Read(operands[0])
	if action.Unreadable != "" {
		j.asks(action.Unreadable+", so what trap runs", "line-unreadable")
	}
	j.vars.script(action, false)
	j.vars.number(action, j.vars.order[c])
	j.look(action)
	outside := j.trapped
	j.trapped = true
	j.script(action)
	j.trapped = outside
}

// redirects judges the files a command opens.
func (j *judge) redirects(c *shellread.Command, lookup shellread.Lookup) {
	for _, r := range c.Redirects {
		if r.Op == "<<<" {
			continue // a text, not a file
		}
		fields, ok := r.Target.Fields(lookup)
		j.vars.tooMany = j.vars.tooMany || !ok
		for _, target := range fields {
			d := j.modeAt(c).redirectTarget(r.Writes(), target, j.dir)
			if j.mode.PowerShell {
				d = powerShellVerdict(d, []string{target})
			}
			j.add(d, nil)
		}
	}
}

// isDirectory says p is a directory that exists.
func isDirectory(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

// exists says something has that name.
func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}
