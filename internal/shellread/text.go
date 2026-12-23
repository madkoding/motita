package shellread

import (
	"regexp"
	"strings"
)

// Lookup answers what the shell fills in for an expansion: known is false when nobody can tell before
// the line runs.
type Lookup func(e *Expansion) (value string, known bool)

// OutputName is the name Fields writes for the output of a substitution, which has none.
const OutputName = "command_output"

// unseen is how Fields writes a value nobody can tell: Dynamic and the variable in braces.
func (e *Expansion) unseen() string {
	if e.Name == "" {
		return Dynamic + "{" + OutputName + "}"
	}
	return Dynamic + "{" + e.Name + "}"
}

// Text is the word with its quotes taken off and every value the shell fills in written after
// Dynamic.
func (w Word) Text() string {
	var b strings.Builder
	for _, g := range w {
		switch {
		case g.Exp != nil:
			b.WriteString(Dynamic + g.Exp.Raw)
		case g.Rune != 0:
			b.WriteRune(g.Rune)
		}
	}
	return b.String()
}

// Assignment reads the word as the `NAME=value` an argument of export or declare may be.
func (w Word) Assignment() (Assign, bool) {
	if w.assignedTo() == "" {
		return Assign{}, false
	}
	return w.assign(), true
}

// Value is the word as the value of an assignment, which the shell never divides.
func (w Word) Value(known Lookup) string {
	whole := make(Word, 0, len(w)+1)
	whole = append(whole, Glyph{Quoted: true})
	for _, g := range w {
		g.Quoted = true
		whole = append(whole, g)
	}
	return whole.split(known)[0]
}

// Expansions are the values the shell fills in in the word.
func (w Word) Expansions() []*Expansion {
	var out []*Expansion
	for _, g := range w {
		if g.Exp != nil {
			out = append(out, g.Exp)
		}
	}
	return out
}

// assignedTo is the variable a word of the form `NAME=…` sets, or "".
func (w Word) assignedTo() string {
	m := assignHead.FindStringSubmatch(w.unquotedHead())
	if m == nil {
		return ""
	}
	return m[1]
}

// unquotedHead is the word up to its first quoted character or value, with the brackets of an index
// read whatever they hold.
func (w Word) unquotedHead() string {
	var b strings.Builder
	index := false
	for _, g := range w {
		switch {
		case index && (g.Exp != nil || g.Quoted):
			b.WriteRune('0')
			continue
		case g.Exp != nil || g.Quoted:
			return b.String()
		case g.Rune == '[':
			index = true
		case g.Rune == ']':
			index = false
		}
		b.WriteRune(g.Rune)
	}
	return b.String()
}

// assign reads the word as the assignment assignedTo said it is.
func (w Word) assign() Assign {
	m := assignHead.FindStringSubmatch(w.unquotedHead())
	return Assign{Name: m[1], Plain: m[2] == "" && m[3] == "", Values: []Word{w[len([]rune(m[0])):]}}
}

// maxFields bounds the words one written word may become.
const maxFields = 512

// Fields are the words the shell makes of w: braces are multiplied out as bash does, a known value
// takes the place of its variable and is divided at its blanks when it is not quoted, and any other
// value is written as Dynamic and its name in braces. ok is false when there would be too many.
func (w Word) Fields(known Lookup) (fields []string, ok bool) {
	words, ok := w.braces(maxFields)
	for _, one := range words {
		fields = append(fields, one.split(known)...)
	}
	return fields, ok && len(fields) <= maxFields
}

// split is Fields for a word with no braces left.
func (w Word) split(known Lookup) []string {
	var out []string
	var b strings.Builder
	there := false
	for _, g := range w {
		if g.Exp == nil {
			there = true
			if g.Rune != 0 {
				b.WriteRune(g.Rune)
			}
			continue
		}
		value, ok := known(g.Exp)
		if !ok {
			value = g.Exp.unseen()
		}
		if g.Quoted || !ok {
			b.WriteString(value)
			there = true
			continue
		}
		parts := strings.FieldsFunc(" "+value+" ", isBlank)
		if value != "" && isBlank(rune(value[0])) && there {
			out, there = append(out, b.String()), false
			b.Reset()
		}
		for i, p := range parts {
			if i > 0 {
				out = append(out, b.String())
				b.Reset()
			}
			b.WriteString(p)
			there = true
		}
		if n := len(value); n > 0 && isBlank(rune(value[n-1])) && there {
			out, there = append(out, b.String()), false
			b.Reset()
		}
	}
	if there {
		out = append(out, b.String())
	}
	return out
}

// isBlank says the shell divides an unquoted value at r.
func isBlank(r rune) bool { return r == ' ' || r == '\t' || r == '\n' }

// sequence is what braces hold when they count: `1..9`, `a..f`, `0..10..2`.
var sequence = regexp.MustCompile(`^(-?[0-9]+|[A-Za-z])\.\.(-?[0-9]+|[A-Za-z])(\.\.-?[0-9]+)?$`)

// braces multiplies out the first `{a,b}` of the word and what is left of it. A sequence gives its two
// ends: where its words are is what matters, not how many there are.
func (w Word) braces(limit int) ([]Word, bool) {
	for open := range w {
		if !w.is(open, '{') {
			continue
		}
		choices, end := w.choices(open)
		if choices == nil {
			continue
		}
		var out []Word
		for _, choice := range choices {
			joined := append(append(append(Word{}, w[:open]...), choice...), w[end+1:]...)
			rest, ok := joined.braces(limit - len(out))
			if out = append(out, rest...); !ok || len(out) > limit {
				return out, false
			}
		}
		return out, true
	}
	return []Word{w}, true
}

// is says the glyph at i is the unquoted character c.
func (w Word) is(i int, c rune) bool { return w[i].Exp == nil && !w[i].Quoted && w[i].Rune == c }

// choices are the words between the brace at open and the one that closes it, and where that is; nil
// when they are not a list.
func (w Word) choices(open int) (choices []Word, end int) {
	depth, from := 0, open+1
	for i := open; i < len(w); i++ {
		switch {
		case w.is(i, '{'):
			depth++
		case w.is(i, ',') && depth == 1:
			choices, from = append(choices, w[from:i]), i+1
		case w.is(i, '}') && depth > 1:
			depth--
		case w.is(i, '}'):
			if choices != nil {
				return append(choices, w[from:i]), i
			}
			if m := sequence.FindStringSubmatch(w[from:i].Text()); m != nil {
				return []Word{plain(m[1]), plain(m[2])}, i
			}
			return nil, i
		}
	}
	return nil, 0
}

// plain is an unquoted text as a word.
func plain(text string) Word {
	w := Word{}
	for _, r := range text {
		w = append(w, Glyph{Rune: r})
	}
	return w
}
