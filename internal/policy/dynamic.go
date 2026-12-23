package policy

import (
	"regexp"
	"slices"
	"strings"

	"github.com/madkoding/motita/internal/shellread"
)

// Code with a value in it that nobody can see.
//
// `sed -n "${from},${to}p" f` and `awk "NR==$n" f` hand a program its code with a part the shell
// fills in. The part that is written is judged as it always is, with a number where the value goes. If
// that is allowed the rest is code the line does not show, as the script in `python3 t.py` is, and it is
// answered the same way: silent where the sandbox confines it, asked about where nothing does.

// unseen is a value of the line as shellread writes it in a word.
var unseen = regexp.MustCompile(shellread.Dynamic + `\{[^{}]*\}`)

// codeOptions are, for the programs that take their code as an argument, the options that carry it and
// the ones whose value is not it.
var codeOptions = map[string]struct{ code, valued []string }{
	"sed":     {[]string{"-e", "--expression"}, []string{"-f", "--file", "-l", "-E -i"}},
	"gsed":    {[]string{"-e", "--expression"}, []string{"-f", "--file", "-l"}},
	"awk":     {nil, []string{"-f", "-v", "-F", "--file", "--assign", "--field-separator"}},
	"gawk":    {nil, []string{"-f", "-v", "-F", "--file", "--assign", "--field-separator"}},
	"mawk":    {nil, []string{"-f", "-v", "-F"}},
	"nawk":    {nil, []string{"-f", "-v", "-F"}},
	"python":  {[]string{"-c"}, nil},
	"python3": {[]string{"-c"}, nil},
}

// codeArguments are the places of args that hold the program's code.
func codeArguments(name string, args []string) []int {
	options, ok := codeOptions[name]
	if !ok {
		return nil
	}
	var out []int
	for i := 0; i < len(args); i++ {
		switch {
		case slices.Contains(options.code, args[i]) && i+1 < len(args):
			i++
			out = append(out, i)
		case slices.Contains(options.valued, args[i]):
			i++
		case strings.HasPrefix(args[i], "-") && len(args[i]) > 1:
			// An option with its code glued to it (`-es/a/b/`, `--expression=…`), or one of its own.
			out = append(out, i)
		case len(options.code) > 0 && len(out) > 0 && slices.Contains(options.code, args[max(0, out[0]-1)]):
			return out // the code came with an option, so this is a file
		case strings.HasPrefix(name, "python"):
			return out
		default:
			return append(out, i)
		}
	}
	return out
}

// dynamicDecision is DecisionFor for a command whose code may hold a value nobody can see.
func (m Mode) dynamicDecision(name string, args []string, dir string) Decision {
	filled := slices.Clone(args)
	dynamic := false
	for _, i := range codeArguments(baseName(name), args) {
		filled[i] = unseen.ReplaceAllString(args[i], "0")
		dynamic = dynamic || filled[i] != args[i]
	}
	d := m.DecisionFor(name, filled, dir)
	if !dynamic || d.Verdict != Allow {
		return d
	}
	d.Rule, d.Reason = "local-tool", d.Reason+", and a part of its code is a value of the line"
	return m.unconfinedDecision(d, nil, dir)
}
