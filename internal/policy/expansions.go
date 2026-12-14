package policy

import "strings"

// commandOutput stands, in the line that is judged, where a command substitution was. It is a
// variable to the rules: a path made from it is a place nobody here can see (expandsVariable), so a
// write into it is still asked about, and a reader handed it reads as it always does.
const commandOutput = "${command_output}"

// liftSubstitutions takes the command substitutions out of a line: `$(…)` and backticks, at any
// depth, inside double quotes too. Each one comes back as a line of its own, to be judged as the
// command it is, and the line keeps commandOutput where it was. `$((…))` is arithmetic, not a
// command, and becomes a number.
//
// It used to be enough to see a `$(` for the whole line to be asked about, whatever it ran:
// `ls $(pwd)` and `echo "$(git rev-parse HEAD)"` waited for the user like `rm -rf $(…)` did. The
// guardrails now see what each part does. ok is false when a substitution is not closed, and the
// line is left to the unreadable answer it had before.
func liftSubstitutions(line string) (outer string, inner []string, ok bool) {
	if !strings.ContainsAny(line, "$`") {
		return line, nil, true
	}
	l := lifter{runes: []rune(line)}
	for l.i < len(l.runes) {
		if !l.step() {
			return line, nil, false
		}
	}
	return l.out.String(), l.inner, true
}

// lifter is the state of liftSubstitutions.
type lifter struct {
	runes []rune
	i     int
	out   strings.Builder
	inner []string
	quote rune
}

// step reads the character at i and reports false when a substitution opened there never closes.
func (l *lifter) step() bool {
	r := l.runes[l.i]
	switch {
	case l.quote == '\'':
		l.copyRune()
		if r == '\'' {
			l.quote = 0
		}
	case r == '\\':
		l.copyRune()
		l.copyRune()
	case r == '\'' && l.quote == 0, r == '"' && l.quote == 0:
		l.quote = r
		l.copyRune()
	case r == '"':
		l.quote = 0
		l.copyRune()
	case r == '`':
		return l.backtick()
	case r == '$' && l.at(1) == '(':
		return l.dollarParen()
	default:
		l.copyRune()
	}
	return true
}

// at is the character n places after i, or 0 past the end.
func (l *lifter) at(n int) rune {
	if l.i+n < len(l.runes) {
		return l.runes[l.i+n]
	}
	return 0
}

// copyRune keeps the character at i in the outer line.
func (l *lifter) copyRune() {
	if l.i < len(l.runes) {
		l.out.WriteRune(l.runes[l.i])
	}
	l.i++
}

// backtick lifts `…`. Inside it a backslash only escapes `\`, `$` and another backtick.
func (l *lifter) backtick() bool {
	var b strings.Builder
	for j := l.i + 1; j < len(l.runes); j++ {
		r := l.runes[j]
		if r == '\\' && j+1 < len(l.runes) && strings.ContainsRune("`$\\", l.runes[j+1]) {
			b.WriteRune(l.runes[j+1])
			j++
			continue
		}
		if r == '`' {
			l.lift(b.String(), j+1)
			return true
		}
		b.WriteRune(r)
	}
	return false
}

// dollarParen lifts `$(…)`, or turns `$((…))` into a number.
func (l *lifter) dollarParen() bool {
	end := closingParen(l.runes, l.i+2)
	if end < 0 {
		return false
	}
	body := string(l.runes[l.i+2 : end])
	if strings.HasPrefix(body, "(") && strings.HasSuffix(body, ")") {
		// Arithmetic: its value is a number. A substitution inside it is still a command.
		sub, inner, ok := liftSubstitutions(body[1 : len(body)-1])
		if !ok || strings.ContainsAny(sub, "\"'") {
			return false
		}
		l.inner = append(l.inner, inner...)
		l.out.WriteString("0")
		l.i = end + 1
		return true
	}
	l.lift(body, end+1)
	return true
}

// lift records body as a command of its own and leaves commandOutput in its place.
func (l *lifter) lift(body string, next int) {
	if strings.TrimSpace(body) != "" {
		l.inner = append(l.inner, body)
	}
	l.out.WriteString(commandOutput)
	l.i = next
}

// closingParen is the index of the `)` that closes the `(` before from, skipping quotes, escapes
// and nested parentheses, or -1.
func closingParen(runes []rune, from int) int {
	depth, quote := 1, rune(0)
	for j := from; j < len(runes); j++ {
		r := runes[j]
		switch {
		case quote == '\'':
			if r == '\'' {
				quote = 0
			}
		case r == '\\':
			j++
		case quote == '"':
			if r == '"' {
				quote = 0
			}
		case r == '\'' || r == '"':
			quote = r
		case r == '(':
			depth++
		case r == ')':
			depth--
			if depth == 0 {
				return j
			}
		}
	}
	return -1
}

// quoteExpansions puts double quotes around every unquoted parameter expansion: `$HOME`, `${x}`,
// `${x:-a b}`, `$1`, `$?`. Quoted, the shell still fills the value in, and the policy has always
// read `"$HOME"` as what it is: a value it cannot see, wherever a path is expected. Unquoted, the
// same `$` stopped the tokeniser and the line was asked about for its character alone - `echo $HOME`
// waited for the user while `echo "$HOME"` ran.
//
// Quoting also keeps the value one word, where the shell would split it; the words the shell would
// split it into are all the same unseen value, so the verdict does not change. An expansion that
// carries a quote of its own (`${x:-"a"}`) or `$'…'` is left as it is, to be asked about.
func quoteExpansions(line string) string {
	if !strings.Contains(line, "$") {
		return line
	}
	runes := []rune(line)
	var b strings.Builder
	quote := rune(0)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		switch {
		case quote != 0:
			if r == '\\' && quote == '"' && i+1 < len(runes) {
				b.WriteRune(r)
				i++
				r = runes[i]
			} else if r == quote {
				quote = 0
			}
		case r == '\\' && i+1 < len(runes):
			b.WriteRune(r)
			i++
			r = runes[i]
		case r == '\'' || r == '"':
			quote = r
		case r == '$':
			if end := expansionEnd(runes, i); end > i {
				b.WriteString(`"` + string(runes[i:end]) + `"`)
				i = end - 1
				continue
			}
		}
		b.WriteRune(r)
	}
	return b.String()
}

// expansionEnd is the index just past the parameter expansion that starts at the `$` at i, or i
// when what follows is not one this reading quotes.
func expansionEnd(runes []rune, i int) int {
	if i+1 >= len(runes) {
		return i
	}
	next := runes[i+1]
	switch {
	case next == '{':
		return braceEnd(runes, i)
	case nameRune(next) && (next < '0' || next > '9'):
		j := i + 1
		for j < len(runes) && nameRune(runes[j]) {
			j++
		}
		return j
	case strings.ContainsRune("0123456789@*#?!$-", next):
		return i + 2
	default:
		return i
	}
}

// nameRune says r can continue a variable's name: an ASCII letter, digit or underscore.
func nameRune(r rune) bool {
	return r == '_' || strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789", r)
}

// braceEnd is the index past the `}` that closes `${` at i, or i when it is not closed or holds
// a quote, a substitution or a newline.
func braceEnd(runes []rune, i int) int {
	depth := 0
	for j := i + 1; j < len(runes); j++ {
		switch r := runes[j]; {
		case strings.ContainsRune("'\"`\\\n", r):
			return i
		case r == '{':
			depth++
		case r == '}':
			depth--
			if depth == 0 {
				return j + 1
			}
		}
	}
	return i
}
