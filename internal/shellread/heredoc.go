package shellread

import "strings"

// pendingHeredoc is a `<<` whose body starts at the next line.
type pendingHeredoc struct {
	of            *Command
	delimiter     string
	quoted, strip bool
}

// heredoc reads the delimiter of a `<<` and leaves its body for the next line.
func (r *reader) heredoc(c *Command, strip bool) {
	d := r.word(c)
	h := &pendingHeredoc{of: c, strip: strip}
	for _, g := range d {
		if g.Exp != nil {
			r.fail("the delimiter of a heredoc holds a value")
			return
		}
		h.quoted = h.quoted || g.Quoted
	}
	h.delimiter = d.Text()
	r.pending = append(r.pending, h)
}

// newline moves past a new line and reads the bodies of the heredocs that start there.
func (r *reader) newline() {
	r.i++
	waiting := r.pending
	r.pending = nil
	for _, h := range waiting {
		r.body(h)
	}
}

// body reads one heredoc up to its delimiter, or to the end of the text when it is not there.
func (r *reader) body(h *pendingHeredoc) {
	var b strings.Builder
	for r.i < len(r.runes) {
		end := r.i
		for end < len(r.runes) && r.runes[end] != '\n' {
			end++
		}
		line := string(r.runes[r.i:end])
		r.i = min(end+1, len(r.runes))
		if h.strip {
			line = strings.TrimLeft(line, "\t")
		}
		if line == h.delimiter {
			break
		}
		b.WriteString(line + "\n")
	}
	doc := Heredoc{Body: b.String(), Literal: true}
	if !h.quoted && strings.ContainsAny(doc.Body, "$`\\") {
		doc.Literal = false
		r.fillIn(h.of, doc.Body)
	}
	h.of.Heredocs = append(h.of.Heredocs, doc)
}

// fillIn reads the expansions of a heredoc's body, whose substitutions are commands like any other.
// A backslash that joins two lines may move where the body ends, so a body that holds one there is
// not read.
func (r *reader) fillIn(c *Command, body string) {
	if strings.Contains(body, "\\\n") {
		r.fail("a heredoc joins two lines with a backslash")
		return
	}
	if strings.Contains(body, "`") && strings.Contains(body, "\\\"") {
		r.fail("a heredoc holds a backquote and an escaped quote")
		return
	}
	in := &reader{runes: []rune(body), level: r.level + 1}
	for in.problem == "" && in.i < len(in.runes) {
		switch in.peek() {
		case '\\':
			in.i += 2
		case '$':
			in.dollar(c, true)
		case '`':
			in.backquoted(c, false)
		default:
			in.i++
		}
	}
	if in.problem != "" {
		r.fail(in.problem)
	}
}
