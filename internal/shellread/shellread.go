// Package shellread reads a command line the way sh and bash read it, for a program that has to
// know what the line will run before it runs.
//
// It is the one reader the guardrails and the remembered approvals share. Each used to have
// its own scanner for quotes, for heredocs, for substitutions and for the words of a loop, and a
// line one of them misread was a command nobody judged. Here a line becomes the list of its
// commands, those inside `$( )`, groups, loops and function bodies included, each with its words,
// the variables it sets and the files it redirects to.
//
// Nothing is run and nothing is guessed. Where sh and bash disagree about a line, or where it uses
// a form this package does not follow, the script says it could not be read (Script.Unreadable) and
// the caller treats the line as one nobody can check.
package shellread

import "strings"

// Dynamic opens, in the text of a word, a value the shell fills in when it runs: `$HOME/x` is
// Dynamic + "{HOME}/x". It is a private character, so the `$` of `awk '{print $1}'`, which is
// text, is never taken for one.
const Dynamic = "\uE000"

// Script is a line, or what a substitution runs.
type Script struct {
	// Commands are the commands of the script in the order they are written, those of its groups,
	// loops, branches and functions among them. The ones inside a substitution belong to the script
	// of that substitution (Command.Subs).
	Commands []*Command
	// Unreadable says why the script could not be read to its end, or is empty. Commands then holds
	// what was read before that point.
	Unreadable string
}

// Kind says what a Command is.
type Kind int

const (
	// Simple is a program with its arguments, a group's redirections, or assignments alone.
	Simple Kind = iota
	// Loop is the header of a `for` or a `select`: Name takes each of Words.
	Loop
	// Case is the header of a `case`: Words are its subject and its patterns.
	Case
	// Arithmetic is `(( ))`, or the header of `for (( ))`.
	Arithmetic
	// Test is `[[ ]]`: Words are what is between the brackets.
	Test
	// Function is `Name()`: the commands of its body follow, one level deeper.
	Function
)

// Command is one command of a script.
type Command struct {
	Kind Kind
	// Name is the variable of a Loop or the name of a Function.
	Name string
	// Assigns are the `NAME=value` in front of the program, or on their own.
	Assigns []Assign
	Words   []Word
	// Redirects are the files the command opens, heredocs excluded.
	Redirects []Redirect
	// Heredocs are the bodies the command reads as its input.
	Heredocs []Heredoc
	// Subs are the scripts of the substitutions in the command, wherever they are in it.
	Subs []*Script
	// Sets are the variables that expansions of the command give a value to (`${x:=a}`).
	Sets []string
	// Evaluates says the command works out an arithmetic expression, in which bash also runs the
	// substitutions that the values of its variables hold.
	Evaluates bool
	// Next is what joins the command to the one after it: ";", "&", "&&", "||", "|" or "".
	Next string
	// Depth counts the groups, loops, branches and functions around the command.
	Depth int
	// Always says the command runs whenever the line reaches it: it is at Depth 0, it is not joined
	// to the one before it by `&&` or `||`, and it is in no pipe and not in the background.
	Always bool
}

// Assign is one `NAME=value`, `NAME+=value`, `NAME[i]=value` or `NAME=(value value)`.
type Assign struct {
	Name string
	// Values is the value, or the values of an array.
	Values []Word
	// Plain is true for `NAME=value`, the one form that gives NAME exactly that value.
	Plain bool
}

// Redirect is one `>`, `>>`, `<`... with the file it names. A file descriptor (`2>&1`) names none and
// is not recorded.
type Redirect struct {
	// Op is the operator without the descriptor in front of it: ">", ">>", ">|", "<", "<>", "<<<",
	// "&>", "&>>", ">&".
	Op     string
	Target Word
}

// Writes says the redirection opens its file to write.
func (r Redirect) Writes() bool { return strings.Contains(r.Op, ">") }

// Heredoc is the body of one `<<`.
type Heredoc struct {
	Body string
	// Literal is true when the shell fills nothing in: the delimiter was quoted, or the body holds
	// no expansion.
	Literal bool
}

// Glyph is one character of a word, or one expansion in it.
type Glyph struct {
	Rune   rune
	Quoted bool
	Exp    *Expansion
}

// Expansion is a value the shell fills in.
type Expansion struct {
	// Raw is the expansion as the word's text shows it, without its `$`: "{HOME}", "{x:-a}", "(…)".
	Raw string
	// Name is the variable, and Whole says the expansion is its value and nothing else (`$x`,
	// `${x}`). Name is empty for a substitution.
	Name  string
	Whole bool
	// Sub is what a substitution runs, and Pipe says the value is the file its output is read from, or
	// its input written to (`<(…)`, `>(…)`), and not the output itself.
	Sub  *Script
	Pipe bool
}

// Word is one word of a command.
type Word []Glyph

// maxNesting is how deep substitutions and groups may go before the line is left unread.
const maxNesting = 60

// Read reads a line.
func Read(line string) *Script {
	// A carriage return ends a line for whoever wrote it on Windows and is a character like any other
	// for sh: part of the word before it, and of the word that ends a heredoc. Before a new line it is
	// dropped, which shows the same commands; anywhere else sh reads another line than a person does.
	windows := strings.ReplaceAll(line, "\r\n", "\n")
	if strings.Contains(windows, "\r") || windows != line && (strings.Contains(line, "<<") || strings.Contains(line,
		"\\\r")) {
		return &Script{Unreadable: "a carriage return inside a line"}
	}
	if strings.ContainsAny(line, "\x00"+Dynamic) {
		return &Script{Unreadable: "a character no command line holds"}
	}
	return readNested(windows, 0)
}

// readNested reads a text that is already level substitutions deep.
func readNested(text string, level int) *Script {
	r := &reader{runes: []rune(text), level: level}
	s := &Script{}
	r.list(s, endOfText)
	s.Unreadable = r.problem
	return s
}

// reader is the state of Read.
type reader struct {
	runes []rune
	i     int
	level int
	// problem is the first reason the text cannot be read; once it is set every step stops.
	problem string
	// pending are the heredocs whose bodies start at the next line.
	pending []*pendingHeredoc
	// depth is Command.Depth for the command being read.
	depth int
}

// fail records why the text cannot be read and stops the reading.
func (r *reader) fail(reason string) {
	if r.problem == "" {
		r.problem = reason
	}
	r.i = len(r.runes)
}

// peek is the character at the reading position, or 0 at the end. A backslash before a new line
// joins two lines: sh drops both characters wherever they are, even inside an operator.
func (r *reader) peek() rune {
	for r.i+1 < len(r.runes) && r.runes[r.i] == '\\' && r.runes[r.i+1] == '\n' {
		r.i += 2
	}
	if r.i >= len(r.runes) {
		return 0
	}
	return r.runes[r.i]
}

// take returns the character at the reading position and moves past it.
func (r *reader) take() rune {
	c := r.peek()
	r.i++
	return c
}

// escaped is take for the character after a backslash, or 0 at the end. It is that one whatever comes
// after it: a second backslash is a backslash, and the new line behind it ends the line.
func (r *reader) escaped() rune {
	c := rune(0)
	if r.i < len(r.runes) {
		c = r.runes[r.i]
	}
	r.i++
	return c
}

// accept moves past text when it is what comes next, and says whether it was.
func (r *reader) accept(text string) bool {
	start := r.i
	for _, want := range text {
		if r.peek() != want {
			r.i = start
			return false
		}
		r.i++
	}
	return true
}

// blanks moves past spaces and tabs, and past the comment that may follow them.
func (r *reader) blanks() {
	for c := r.peek(); c == ' ' || c == '\t'; c = r.peek() {
		r.i++
	}
	if r.peek() == '#' {
		for r.i < len(r.runes) && r.runes[r.i] != '\n' {
			r.i++
		}
	}
}

// lines moves past blanks, comments and new lines, reading the heredocs that start there.
func (r *reader) lines() {
	for r.blanks(); r.peek() == '\n'; r.blanks() {
		r.newline()
	}
}
