package shellread

import "strings"

// ending says what closes the list being read.
type ending int

const (
	endOfText ending = iota
	endOfParen
	endOfBranch
)

// keywordsBefore are followed by a command; keywordsAfter close a construct, and only a redirection
// or an operator may follow them. The number is how the word changes Command.Depth.
var (
	keywordsBefore = map[string]int{"if": 1, "while": 1, "until": 1, "{": 1, "then": 0, "elif": 0, "else": 0,
		"do": 0, "!": 0, "time": 0}
	keywordsAfter = map[string]bool{"fi": true, "done": true, "}": true}
)

// list reads commands into s until what ends it, which it moves past.
func (r *reader) list(s *Script, end ending) {
	before := ""
	for r.lines(); r.problem == ""; r.lines() {
		if r.ends(end) {
			return
		}
		first := len(s.Commands)
		if headed := r.command(s); headed {
			continue // a keyword or a header: the command it belongs to is what comes next
		}
		after := r.operator(end)
		if first < len(s.Commands) {
			s.join(first, before, after)
		}
		before = after
	}
}

// ends says the list is over, and moves past what ended it.
func (r *reader) ends(end ending) bool {
	switch {
	case r.peek() == 0:
		if end != endOfText {
			r.fail("a part of the line is not closed")
		}
		if r.level > 0 && len(r.pending) > 0 {
			r.fail("a heredoc starts inside a substitution and its body is not there")
		}
		r.newline() // a heredoc with no line after it is empty
		return true
	case end == endOfParen:
		return r.accept(")")
	case end == endOfBranch:
		return r.branchEnds()
	default:
		return false
	}
}

// branchEnds moves past the `;;`, `;&` or `;;&` that ends a branch of a case. An `esac` ends it too,
// and is left for whoever reads the case.
func (r *reader) branchEnds() bool {
	if r.accept(";;&") || r.accept(";;") || r.accept(";&") {
		return true
	}
	return r.keywordIs("esac", false)
}

// keywordIs says the word that comes next is exactly want, and moves past it when move is set.
func (r *reader) keywordIs(want string, move bool) bool {
	start := r.i
	is := r.keyword() == want
	if !is || !move {
		r.i = start
	}
	return is
}

// join records how the commands read since first are joined to what is around them: before is the
// operator in front of them and after the one behind.
func (s *Script) join(first int, before, after string) {
	s.Commands[len(s.Commands)-1].Next = after
	c := s.Commands[first]
	c.Always = c.Depth == 0 && before != "|" && before != "&&" && before != "||" && after != "|" && after != "&"
}

// operator reads what joins a command to the next one. The end of a list is left where it is.
func (r *reader) operator(end ending) string {
	r.blanks()
	switch c := r.peek(); {
	case c == 0, c == ')' && end == endOfParen, end == endOfBranch && (r.ahead(";;") || r.ahead(";&")):
		return ""
	case c == '\n', r.accept(";"):
		return ";"
	case r.accept("&&"):
		return "&&"
	case r.accept("||"):
		return "||"
	case r.accept("|&"), r.accept("|"):
		return "|"
	case r.accept("&"):
		return "&"
	default:
		r.fail("sh cannot read the line past " + string(c))
		return ""
	}
}

// ahead says whether text comes next, without moving.
func (r *reader) ahead(text string) bool {
	start := r.i
	ok := r.accept(text)
	r.i = start
	return ok
}

// keyword reads the unquoted plain word that comes next, or nothing.
func (r *reader) keyword() string {
	start := r.i
	var b strings.Builder
	for c := r.peek(); c != 0 && !endsWord(c); c = r.peek() {
		if strings.ContainsRune("'\"\\$`", c) {
			r.i = start
			return ""
		}
		b.WriteRune(c)
		r.i++
	}
	return b.String()
}

// command reads one command, or one keyword or header of a compound one, and says whether the
// command that belongs to it is still to come.
func (r *reader) command(s *Script) (headed bool) {
	if r.peek() == '(' {
		r.parenthesis(s)
		return false
	}
	start := r.i
	word := r.keyword()
	step, before := keywordsBefore[word]
	switch {
	case before:
		r.depth += step
		r.timeOptions(word)
		return true
	case keywordsAfter[word]:
		r.close(s)
	case word == "for", word == "select":
		r.loop(s)
		return true
	case word == "case":
		r.branches(s)
	case word == "function":
		r.blanks()
		r.function(s, r.keyword())
		return true
	case word == "[[":
		r.test(s)
	case word == "coproc":
		r.fail("coproc starts a command of its own")
	default:
		r.i = start
		return r.simple(s)
	}
	return false
}

// timeOptions checks what follows `time`, a keyword for bash and a program for sh: only `-p` means the
// same to both.
func (r *reader) timeOptions(word string) {
	r.blanks()
	if word != "time" || !r.ahead("-") {
		return
	}
	if r.keyword() != "-p" {
		r.fail("time is given options of its own")
	}
}

// close ends a loop, a branch or a group.
func (r *reader) close(s *Script) {
	r.depth--
	if r.depth < 0 {
		r.fail("a loop, a branch or a group is closed that was not open")
	}
	r.redirections(s)
}

// add appends a command to the script.
func (r *reader) add(s *Script, c *Command) {
	c.Depth = r.depth
	s.Commands = append(s.Commands, c)
}

// parenthesis reads `(( ))` or `( )`.
func (r *reader) parenthesis(s *Script) {
	if !r.arithmetic(s) {
		r.i++
		depth := r.depth
		r.depth++
		r.nest(func() { r.list(s, endOfParen) })
		r.depth = depth
	}
	r.redirections(s)
}

// nest runs read one level deeper, up to maxNesting.
func (r *reader) nest(read func()) {
	r.level++
	if r.level > maxNesting {
		r.fail("the line is nested too deep")
	} else {
		read()
	}
	r.level--
}

// redirections reads the redirections of a construct that has just closed.
func (r *reader) redirections(s *Script) {
	c := &Command{}
	docs := len(r.pending)
	for r.blanks(); r.redirect(c); r.blanks() {
	}
	if len(c.Redirects) > 0 || len(r.pending) > docs {
		r.add(s, c)
	}
	if !r.atEnd() {
		r.fail("a word follows the end of a group or a loop")
	}
}

// loop reads the header of `for NAME in WORDS`, `for NAME` or `for (( ))`, up to its `do`.
func (r *reader) loop(s *Script) {
	r.blanks()
	c := &Command{Kind: Loop, Name: r.keyword()}
	switch {
	case r.accept("(("): // for ((i=0; i<3; i++)), which sh cannot read at all
		c.Kind = Arithmetic
		r.expression(c, "))")
		r.add(s, c)
	case !isName(c.Name):
		r.fail("a for loop has no variable")
	default:
		r.lines()
		if r.keywordIs("in", true) {
			r.words(c)
		}
		r.add(s, c)
	}
	r.blanks()
	r.accept(";")
	r.depth++
}

// words reads words into c up to the end of its command.
func (r *reader) words(c *Command) {
	for r.blanks(); !r.atEnd(); r.blanks() {
		c.Words = append(c.Words, r.word(c))
	}
}

// atEnd says no word comes next: an operator, a new line or the end of the text does.
func (r *reader) atEnd() bool {
	c := r.peek()
	return c == 0 || endsWord(c) && !r.ahead("<(") && !r.ahead(">(")
}

// endsWord says a character outside quotes ends the word before it.
func endsWord(c rune) bool { return strings.ContainsRune(" \t\n;&|()<>", c) }

// branches reads a whole `case`: its subject, then the patterns and the commands of each branch.
func (r *reader) branches(s *Script) {
	c := &Command{Kind: Case}
	r.blanks()
	c.Words = append(c.Words, r.word(c))
	r.lines()
	if !r.keywordIs("in", true) {
		r.fail("a case has no `in`")
	}
	r.add(s, c)
	depth := r.depth
	for r.lines(); r.problem == "" && !r.keywordIs("esac", true); r.lines() {
		r.patterns(c)
		r.depth = depth + 1
		r.nest(func() { r.list(s, endOfBranch) })
	}
	r.depth = depth
	r.redirections(s)
}

// patterns reads `a|b)`, or `(a|b)`.
func (r *reader) patterns(c *Command) {
	r.accept("(")
	for more := true; more; more = r.accept("|") {
		r.blanks()
		if r.atEnd() {
			r.fail("a case has a branch with no pattern")
		}
		c.Words = append(c.Words, r.word(c))
		r.blanks()
	}
	if !r.accept(")") {
		r.fail("a case has a pattern that is not closed")
	}
}

// function reads the `()` of a function's header, which `function NAME` may leave out. The body is
// the command that follows.
func (r *reader) function(s *Script, name string) {
	r.blanks()
	if r.accept("(") {
		r.blanks()
		if !r.accept(")") {
			r.fail("a parenthesis follows a word")
		}
	}
	if name == "" {
		r.fail("a function has no name")
	}
	r.add(s, &Command{Kind: Function, Name: name})
	r.lines()
	if !r.ahead("{") && !r.ahead("(") {
		r.fail("the body of a function is not a group")
	}
}

// declares are the builtins whose arguments are assignments, arrays among them.
var declares = map[string]bool{"declare": true, "typeset": true, "local": true, "readonly": true, "export": true}

// simple reads a program with its arguments and redirections, or a function's header.
func (r *reader) simple(s *Script) (headed bool) {
	c := &Command{}
	docs, start := len(r.pending), r.i
	aside := false // sh runs `&> x` as a command in the background and what follows as another
	for r.blanks(); ; r.blanks() {
		if r.redirect(c) {
			aside = aside || strings.HasPrefix(c.lastOperator(), "&>")
			continue
		}
		if r.atEnd() {
			break
		}
		if aside {
			r.fail("sh and bash read what follows `&>` differently")
			break
		}
		w := r.word(c)
		if len(c.Words) == 0 && w.assignedTo() == "" {
			r.blanks()
		}
		if r.peek() == '(' {
			if w.assignedTo() != "" && (len(c.Words) == 0 || declares[c.Words[0].Text()]) {
				r.array(c, w)
				continue
			}
			if len(c.Words)+len(c.Assigns)+len(c.Redirects) == 0 {
				r.function(s, w.Text())
				return true
			}
			r.fail("a parenthesis follows a word")
		}
		if len(c.Words) == 0 && w.assignedTo() != "" {
			c.Assigns = append(c.Assigns, w.assign())
			continue
		}
		c.Words = append(c.Words, w)
	}
	if r.i == start {
		r.fail("an operator has no command before it")
	}
	if len(c.Words)+len(c.Assigns)+len(c.Redirects) > 0 || len(r.pending) > docs {
		r.add(s, c)
	}
	return false
}

// lastOperator is the operator of the redirection read last.
func (c *Command) lastOperator() string {
	if len(c.Redirects) == 0 {
		return ""
	}
	return c.Redirects[len(c.Redirects)-1].Op
}

// array reads the values of `NAME=( )`.
func (r *reader) array(c *Command, name Word) {
	r.i++
	a := name.assign()
	if len(a.Values[0]) > 0 {
		r.fail("a parenthesis follows a value")
	}
	a.Values, a.Plain = nil, false
	for r.lines(); !r.accept(")"); r.lines() {
		if r.atEnd() {
			r.fail("an array is not closed")
			return
		}
		a.Values = append(a.Values, r.word(c))
	}
	c.Assigns = append(c.Assigns, a)
}

// test reads `[[ ]]` up to its brackets. sh has no such keyword: it looks for a program called `[[`,
// does not find one, and goes on with whatever follows an `||` or a `|`, so a test that would
// make it run something is not read.
func (r *reader) test(s *Script) {
	c := &Command{Kind: Test}
	open := 0
	for r.blanks(); r.problem == ""; r.blanks() {
		switch {
		case r.keywordIs("]]", true):
			r.add(s, c)
			r.redirections(s)
			return
		case r.accept("&&"):
		case r.accept("||"):
			r.blanks()
			if !r.ahead("-") && !r.ahead("! -") && open == 0 {
				r.fail("sh runs what follows `||` in this test")
			}
		case r.accept("("):
			open++
		case open > 0 && (r.accept(")") || r.accept("|")):
		case r.redirect(c):
		case r.atEnd():
			r.fail("a test is not closed")
		default:
			c.Words = append(c.Words, r.word(c))
		}
	}
}
