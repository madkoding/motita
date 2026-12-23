package shellread

import (
	"regexp"
	"strings"
)

var (
	nameOnly   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	assignHead = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*)(\[[^\]]*\])?(\+?)=`)
	// braceName is what `${` may hold: the variable, with `#` for its length or `!` for the one it names.
	braceName = regexp.MustCompile(`^([#!]?)([A-Za-z_][A-Za-z0-9_]*|[0-9]+|[@*#?$!-])`)
	// arithmeticText is an expression of names, numbers and operators.
	arithmeticText = regexp.MustCompile(`^[\sA-Za-z0-9_$+*%<>=!&|^~?:,()-]*$`)
	// likeCommand finds, in an expression, what sh would take for a program and act on: two names in a
	// row, a file to write, or a lower case name of its own.
	likeCommand = regexp.MustCompile(`[A-Za-z0-9_]\s+[A-Za-z0-9_$]|>\s*[A-Za-z_]|` +
		`(?:^|[&|()])[\s!]*(?:w|[a-z0-9]{2,})\s*(?:$|[&|()<>])`)
	descriptor = regexp.MustCompile(`^\{[A-Za-z_][A-Za-z0-9_]*\}$`)
	digitsOnly = regexp.MustCompile(`^[0-9]+$`)
)

// isName says s can be a variable's name.
func isName(s string) bool { return nameOnly.MatchString(s) }

// word reads one word, and gives c the scripts of the substitutions in it.
func (r *reader) word(c *Command) Word {
	var w Word
	for {
		n := r.peek()
		switch {
		case r.ahead("<("), r.ahead(">("):
			r.i++
			pipe := r.substitution(c, false)
			pipe.Exp.Pipe = true
			w = append(w, pipe)
		case n == 0, endsWord(n):
			return w
		case n == '\'':
			r.i++
			w = append(w, r.singleQuoted()...)
		case n == '"':
			r.i++
			w = append(w, r.doubleQuoted(c)...)
		case n == '\\':
			r.i++
			c := r.escaped()
			if c == 0 {
				r.fail("the line ends with a backslash")
				return w
			}
			w = append(w, Glyph{Rune: c, Quoted: true})
		case n == '$':
			w = append(w, r.dollar(c, false)...)
		case n == '`':
			w = append(w, r.backquoted(c, false))
		default:
			w = append(w, Glyph{Rune: r.take()})
		}
	}
}

// singleQuoted reads up to the closing quote, the opening one already read. An empty text leaves an
// empty quoted glyph, so that the word is there.
func (r *reader) singleQuoted() Word {
	w := Word{{Quoted: true}}
	for ; r.i < len(r.runes); r.i++ {
		if r.runes[r.i] == '\'' {
			r.i++
			return w
		}
		w = append(w, Glyph{Rune: r.runes[r.i], Quoted: true})
	}
	r.fail("a quote is not closed")
	return w
}

// doubleQuoted is singleQuoted for `"`, inside which the shell still fills values in.
func (r *reader) doubleQuoted(c *Command) Word {
	w := Word{{Quoted: true}}
	for {
		switch n := r.peek(); n {
		case 0:
			r.fail("a quote is not closed")
			return w
		case '"':
			r.i++
			return w
		case '$':
			w = append(w, r.dollar(c, true)...)
		case '`':
			w = append(w, r.backquoted(c, true))
		case '\\':
			r.i++
			c := r.escaped()
			if !strings.ContainsRune("$`\"\\", c) {
				w = append(w, Glyph{Rune: '\\', Quoted: true})
			}
			w = append(w, Glyph{Rune: c, Quoted: true})
		default:
			w = append(w, Glyph{Rune: r.take(), Quoted: true})
		}
	}
}

// dollar reads what starts at a `$`.
func (r *reader) dollar(c *Command, quoted bool) Word {
	r.i++
	n := r.peek()
	switch {
	case n == '(':
		return Word{r.dollarParen(c, quoted)}
	case n == '{':
		return Word{r.brace(c, quoted)}
	case n == '[':
		r.fail("`$[` is arithmetic for bash and text for sh")
		return nil
	case n == '\'' && !quoted:
		return r.escapes()
	case n == '"' && !quoted:
		r.i++
		return r.doubleQuoted(c)
	case strings.ContainsRune("0123456789@*#?!$-", n):
		r.i++
		return Word{variable(string(n), quoted)}
	}
	name := ""
	for isName(name + string(r.peek())) {
		name += string(r.take())
	}
	if name == "" {
		return Word{{Rune: '$', Quoted: quoted}}
	}
	return Word{variable(name, quoted)}
}

// variable is the glyph of `$name`.
func variable(name string, quoted bool) Glyph {
	return Glyph{Quoted: quoted, Exp: &Expansion{Raw: "{" + name + "}", Name: name, Whole: true}}
}

// escapes reads `$'…'`, whose escapes bash decodes. sh reads the same text as a `$` and a quoted
// string, so a quote behind a backslash, which ends it for one and not for the other, is not read.
func (r *reader) escapes() Word {
	r.i++
	w := r.singleQuoted()
	out := Word{{Quoted: true}}
	for i := 1; i < len(w); i++ {
		if w[i].Rune != '\\' {
			out = append(out, w[i])
			continue
		}
		i++
		if i == len(w) {
			r.fail("a quote behind a backslash ends the text for sh and not for bash")
			break
		}
		if decoded := strings.IndexRune("n\nt\tr\r\\\\\"\"", w[i].Rune); decoded >= 0 && decoded%2 == 0 {
			out = append(out, Glyph{Rune: rune("n\nt\tr\r\\\\\"\""[decoded+1]), Quoted: true})
			continue
		}
		// A character by its number: what it is does not show, so it is a value like any other.
		out = append(out, Glyph{Quoted: true, Exp: &Expansion{Raw: "'\\" + string(w[i].Rune) + "'"}})
	}
	return out
}

// dollarParen reads `$(…)` or `$((…))`.
func (r *reader) dollarParen(c *Command, quoted bool) Glyph {
	if !r.ahead("((") {
		return r.substitution(c, quoted)
	}
	r.i += len("((")
	r.expression(c, "))")
	return Glyph{Rune: '0', Quoted: true} // its value is a number
}

// quotedExpression is why an expression with a quote, a backslash or a comment is not read.
const quotedExpression = "an arithmetic expression holds a quote"

// expression reads arithmetic up to its closing brackets: names, numbers, operators, and the values
// and substitutions inside it.
func (r *reader) expression(c *Command, end string) {
	c.Evaluates = true
	for open := 0; ; {
		switch n := r.peek(); {
		case open == 0 && r.accept(end):
			return
		case n == 0:
			r.fail("an arithmetic expression is not closed")
			return
		case n == '$':
			r.dollar(c, true)
		case n == '`':
			r.backquoted(c, true)
		case strings.ContainsRune("'\"\\#", n):
			r.fail(quotedExpression)
			return
		default:
			if n == '(' {
				open++
			}
			if n == ')' {
				open--
			}
			if open < 0 {
				r.fail("an arithmetic expression ends too soon")
				return
			}
			r.i++
		}
	}
}

// substitution reads `(…)`, the parenthesis of a `$(`, a `<(` or a `>(`, as a script of its own.
func (r *reader) substitution(c *Command, quoted bool) Glyph {
	r.i++
	start := r.i
	sub := &Script{}
	outer, depth := r.pending, r.depth
	r.pending, r.depth = nil, 0
	r.nest(func() { r.list(sub, endOfParen) })
	if len(r.pending) > 0 {
		r.fail("a heredoc starts inside a substitution and its body is not there")
	}
	text := string(r.runes[start:max(start, r.i-1)])
	if len(outer) > 0 && strings.Contains(text, "\n") {
		r.fail("a heredoc waits for its body behind a substitution of several lines")
	}
	r.pending, r.depth = outer, depth
	c.Subs = append(c.Subs, sub)
	return Glyph{Quoted: quoted, Exp: &Expansion{Raw: "(" + text + ")", Sub: sub}}
}

// backquoted reads “ `…` “. Inside it a backslash escapes only `\`, `$`, another backquote and, in
// double quotes, a double quote.
func (r *reader) backquoted(c *Command, quoted bool) Glyph {
	r.i++
	var b strings.Builder
	for ; r.i < len(r.runes) && r.runes[r.i] != '`'; r.i++ {
		next := r.i + 1
		if r.runes[r.i] == '\\' && next < len(r.runes) &&
			(strings.ContainsRune("`$\\", r.runes[next]) || quoted && r.runes[next] == '"') {
			r.i = next
		}
		b.WriteRune(r.runes[r.i])
	}
	text := b.String()
	if r.i >= len(r.runes) {
		r.fail("a backquote is not closed")
	}
	r.i++
	if strings.HasPrefix(strings.TrimSpace(text), "#") {
		r.fail("a comment right after a backquote may hide what follows")
	}
	if len(r.pending) > 0 && strings.Contains(text, "\n") {
		r.fail("a heredoc waits for its body behind a substitution of several lines")
	}
	sub := &Script{Unreadable: "the line is nested too deep"}
	if r.level < maxNesting {
		sub = readNested(text, r.level+1)
	}
	if sub.Unreadable != "" {
		r.fail(sub.Unreadable)
	}
	c.Subs = append(c.Subs, sub)
	return Glyph{Quoted: quoted, Exp: &Expansion{Raw: "(" + text + ")", Sub: sub}}
}

// brace reads `${…}`.
func (r *reader) brace(c *Command, quoted bool) Glyph {
	r.i++
	start := r.i
	for n := r.peek(); n != '}'; n = r.peek() {
		switch {
		case n == 0:
			r.fail("a `${` is not closed")
			return Glyph{}
		case strings.ContainsRune("'\"\\\n", n), r.ahead("<("), r.ahead(">("):
			r.fail("a `${` holds a quote or a command")
			return Glyph{}
		case n == '`':
			r.backquoted(c, true)
		case n == '$':
			r.dollar(c, true)
		default:
			r.i++
		}
	}
	text := string(r.runes[start:r.i])
	r.i++
	e := &Expansion{Raw: "{" + text + "}"}
	m := braceName.FindStringSubmatch(text)
	if m == nil {
		r.fail("a `${` holds no variable")
		return Glyph{}
	}
	e.Name = m[2]
	rest := text[len(m[0]):]
	e.Whole = m[1] == "" && rest == ""
	if strings.HasPrefix(rest, ":=") || strings.HasPrefix(rest, "=") {
		c.Sets = append(c.Sets, e.Name)
	}
	// An index and an offset are expressions.
	c.Evaluates = c.Evaluates || strings.HasPrefix(rest, "[") ||
		len(rest) > 1 && rest[0] == ':' && !strings.ContainsRune("-=+?", rune(rest[1]))
	if strings.Contains(rest, "@P") {
		r.fail("`@P` runs what the variable holds")
	}
	return Glyph{Quoted: quoted, Exp: e}
}

// arithmetic reads `(( ))` when what comes next is one. sh takes it for two subshells, so only an
// expression that names no program with an argument is read as arithmetic; anything else is read
// as the commands sh would run.
func (r *reader) arithmetic(s *Script) bool {
	if !r.ahead("((") {
		return false
	}
	c := &Command{Kind: Arithmetic}
	probe := *r
	probe.i += len("((")
	from := probe.i
	probe.expression(c, "))")
	if probe.problem == quotedExpression {
		// The commands sh would run may hold a quoted text that bash, for which this is arithmetic, fills in.
		r.fail(quotedExpression)
	}
	if probe.problem != "" || len(c.Subs) > 0 {
		return false
	}
	text := string(r.runes[from : probe.i-len("))")])
	if !arithmeticText.MatchString(text) || likeCommand.MatchString(text) {
		return false
	}
	r.i = probe.i
	r.add(s, c)
	return true
}

// redirect reads one redirection into c, when one comes next.
func (r *reader) redirect(c *Command) bool {
	start := r.i
	number := r.keyword()
	arrow := (r.peek() == '<' || r.peek() == '>') && !r.ahead("<(") && !r.ahead(">(")
	if arrow && descriptor.MatchString(number) {
		r.fail("bash keeps the descriptor of a redirection in a variable")
		return false
	}
	if !(arrow && (number == "" || digitsOnly.MatchString(number)) || number == "" && r.ahead("&>")) {
		r.i = start
		return false
	}
	op := ""
	for _, o := range []string{"&>>", "&>", "<<<", "<<-", "<<", "<>", "<&", "<", ">>", ">|", ">&", ">"} {
		if r.accept(o) {
			op = o
			break
		}
	}
	r.blanks()
	if r.atEnd() {
		r.fail("a redirection names no file")
		return true
	}
	if op == "<<" || op == "<<-" {
		r.heredoc(c, op == "<<-")
		return true
	}
	target := r.word(c)
	if op == "<&" || op == ">&" {
		if text := target.Text(); digitsOnly.MatchString(strings.TrimSuffix(text, "-")) || text == "-" {
			return true // another descriptor, or none: no file
		}
	}
	c.Redirects = append(c.Redirects, Redirect{Op: op, Target: target})
	return true
}
