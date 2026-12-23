package shellread

import (
	"fmt"
	"strings"
	"testing"
)

// dump writes a script on one line, so that a table can say what a line is read as.
func dump(s *Script) string {
	var out []string
	for _, c := range s.Commands {
		out = append(out, dumpCommand(c))
	}
	if s.Unreadable != "" {
		out = append(out, "?? "+s.Unreadable)
	}
	return strings.ReplaceAll(strings.Join(out, " / "), Dynamic, "$")
}

func dumpCommand(c *Command) string {
	names := map[Kind]string{Loop: "FOR ", Case: "CASE ", Arithmetic: "ARITH ", Test: "TEST ", Function: "FUNC "}
	b := &strings.Builder{}
	b.WriteString(strings.Repeat(">", c.Depth) + names[c.Kind] + c.Name)
	for _, a := range c.Assigns {
		fmt.Fprintf(b, "{%s", a.Name)
		if !a.Plain {
			b.WriteString("*")
		}
		for _, v := range a.Values {
			fmt.Fprintf(b, "=%s", v.Text())
		}
		b.WriteString("}")
	}
	for _, w := range c.Words {
		fmt.Fprintf(b, "[%s]", w.Text())
	}
	for _, r := range c.Redirects {
		fmt.Fprintf(b, "%s(%s)", r.Op, r.Target.Text())
	}
	for _, h := range c.Heredocs {
		fmt.Fprintf(b, "<<%q %v", h.Body, h.Literal)
	}
	for _, sub := range c.Subs {
		b.WriteString("<<" + dump(sub) + ">>")
	}
	if c.Evaluates {
		b.WriteString("#")
	}
	if !c.Always {
		b.WriteString("~")
	}
	return b.String() + c.Next
}

// TestReadFollowsTheShell is the grammar, a line at a time. `~` marks a command that may not run and
// `>` one level of nesting.
func TestReadFollowsTheShell(t *testing.T) {
	for line, want := range map[string]string{
		"":                          "",
		"# nothing here":            "",
		"ls -la":                    "[ls][-la]",
		"ls # not; this":            "[ls]",
		"a#b":                       "[a#b]",
		"ls; pwd\n\nid":             "[ls]; / [pwd]; / [id]",
		"a && b || c":               "[a]&& / [b]~|| / [c]~",
		"a | b |& c":                "[a]~| / [b]~| / [c]~",
		"a & b":                     "[a]~& / [b]",
		"! a":                       "[a]",
		"time -p a":                 "[a]",
		"time a":                    "[a]",
		`echo 'a b' "c d" e\ f ''`:  "[echo][a b][c d][e f][]",
		"echo a\\\nb":               "[echo][ab]",
		"r\\\nm x &\\\n& y":         "[rm][x]&& / [y]~",
		`echo "a\"b\n\$x"`:          `[echo][a"b\n$x]`,
		"echo $x ${y} \"$z\" $1 $?": "[echo][${x}][${y}][${z}][${1}][${?}]",
		"echo $ \"$\" $FO\\\nO":     "[echo][$][$][${FOO}]",
		`echo $"hi" "$'x'"`:         `[echo][hi][$'x']`,
		`echo $'a\nb\x41c\'`: "[echo][a\nb$'\\x'41c] / ?? a quote behind a backslash " +
			"ends the text for sh and not for bash",
		`echo $'a\tb'`:                        "[echo][a\tb]",
		"echo ${x:-a} ${#x} ${!x}":            "[echo][${x:-a}][${#x}][${!x}]",
		"echo ${x:-${y:-$(id)}}":              "[echo][${x:-${y:-$(id)}}]<<[id]>>",
		"echo ${x:-$y`id`}":                   "[echo][${x:-$y`id`}]<<[id]>>",
		"echo ${a[1]} ${a:2}":                 "[echo][${a[1]}][${a:2}]#",
		"echo $(ls; id)":                      "[echo][$(ls; id)]<<[ls]; / [id]>>",
		"echo \"$(echo \")\")\" b":            "[echo][$(echo \")\")][b]<<[echo][)]>>",
		"echo `ls \\`id\\``":                  "[echo][$(ls `id`)]<<[ls][$(id)]<<[id]>>>>",
		"echo \"`echo \\\"a b\\\"`\"":         "[echo][$(echo \"a b\")]<<[echo][a b]>>",
		"diff <(ls) >(cat)":                   "[diff][$(ls)][$(cat)]<<[ls]>><<[cat]>>",
		"echo $((1+$(id)*(2)+`pwd`))":         "[echo][0]<<[id]>><<[pwd]>>#",
		"(cd a && rm b)":                      ">[cd][a]~&& / >[rm][b]~",
		"( (ls) )":                            ">>[ls]~",
		"((ls -l) | cat)":                     ">>[ls][-l]~| / >[cat]~",
		"((i = 1 + 2)); ls":                   "ARITH #; / [ls]",
		"((x > 3)) && ls":                     "ARITH #&& / [ls]~",
		"((ls))":                              ">>[ls]~",
		"((ls; id))":                          ">>[ls]~; / >>[id]~",
		"((x > out))":                         ">>[x]>(out)~",
		"((x = $(id)))":                       ">>[x][=][$(id)]<<[id]>>~",
		"{ ls; } > out 2>&1":                  ">[ls]~; / >(out)",
		"if a; then b; else c; fi":            ">[a]~; / >[b]~; / >[c]~;",
		"while a\ndo b\ndone < in":            ">[a]~; / >[b]~; / <(in)",
		"for x in a b; do c $x; done":         "FOR x[a][b]~ / >[c][${x}]~;",
		"for x\ndo c; done":                   "FOR x~ / >[c]~;",
		"for x do c; done":                    "FOR x~ / >[c]~;",
		"for x in a\ndo c; done":              "FOR x[a]~ / >[c]~;",
		"for ((i=0;i<3;i++)); do c; done":     "ARITH #~ / >[c]~;",
		"select x in a; do c; done":           "FOR x[a]~ / >[c]~;",
		"case $x in a|b) ls;; (c) id;& esac":  "CASE [${x}][a][b][c] / >[ls]~ / >[id]~",
		"case x in *) ls\nesac; id":           "CASE [x][*] / >[ls]~; / [id]",
		"case x in a) ;;& b) id ;; esac > o":  "CASE [x][a][b] / >[id]~ / >(o)~",
		"f() { ls; }; f":                      "FUNC f~ / >[ls]~; / [f]",
		"f ( )\n(ls)":                         "FUNC f~ / >[ls]~",
		"function f { ls; }":                  "FUNC f~ / >[ls]~;",
		"function f() { ls; }":                "FUNC f~ / >[ls]~;",
		"A=1 B+=2 c[$i]=3 cmd D=4":            "{A=1}{B*=2}{c*=3}[cmd][D=4]",
		"A=(x\n $(id)) ; export B=(1)":        "{A*=x=$(id)}<<[id]>>; / {B*=1}[export]",
		`A= "B"=1`:                            "{A=}[B=1]",
		"A\\=1":                               "[A=1]",
		"cat <in >out 2>>err >|x <>y &>z":     "[cat]<(in)>(out)>>(err)>|(x)<>(y)&>(z)",
		"cat 2>&1 >&- >&2- >&f <<<word":       "[cat]>&(f)<<<(word)",
		"echo 2 >x a2>y":                      "[echo][2][a2]>(x)>(y)",
		"ls 2&>x":                             "[ls][2]&>(x)",
		"[[ -f a && ! -d b ]] && ls":          "TEST [-f][a][!][-d][b]&& / [ls]~",
		"[[ a == (x|y) || -z $v ]]":           "TEST [a][==][x][y][-z][${v}]",
		"[[ (a || b) && a < b ]]":             "TEST [a][b][a]<(b)",
		"cat <<EOF; id\na $x\nEOF\nls":        "[cat]<<\"a $x\\n\" false; / [id]; / [ls]",
		"cat <<'E'\n$(id)\nE":                 "[cat]<<\"$(id)\\n\" true;",
		"cat <<-E\n\tx $(id) `pwd` \\$y\n\tE": "[cat]<<\"x $(id) `pwd` \\\\$y\\n\" false<<[id]>><<[pwd]>>;",
		"cat <<A <<B\n1\nA\n2":                "[cat]<<\"1\\n\" true<<\"2\\n\" true;",
		"<<A\n1\nA":                           "<<\"1\\n\" true;",
		"{ cat; } <<A\n1\nA":                  ">[cat]~; / <<\"1\\n\" true;",
		"echo $(cat <<A\n1)\nA\n)":            "[echo][$(cat <<A\n1)\nA\n)]<<[cat]<<\"1)\\n\" true;>>",
		"cat <<A":                             `[cat]<<"" true`,
		"echo a \\\\\nid":                     `[echo][a][\]; / [id]`,
		"echo \"a\\\\\nb\"; id":               "[echo][a\\\nb]; / [id]",
		"ls\r\nid":                            "[ls]; / [id]",
		"{fd} x":                              "[{fd}][x]",
	} {
		got := dump(Read(line))
		if got != want {
			t.Errorf("Read(%q)\n got %s\nwant %s", line, got, want)
		}
	}
}

// TestReadSaysWhatItCannotRead: where sh and bash disagree, or the form is not followed, the caller is
// told, and never given half a line as if it were the whole.
func TestReadSaysWhatItCannotRead(t *testing.T) {
	deep := strings.Repeat("$(", maxNesting+1) + "id" + strings.Repeat(")", maxNesting+1)
	backquotes := "id"
	for range 7 {
		backquotes = "`" + strings.NewReplacer(`\`, `\\`, "`", "\\`").Replace(backquotes) + "`"
	}
	if s := Read("echo " + backquotes); s.Unreadable != "" {
		t.Errorf("seven levels of backquotes: %s", s.Unreadable)
	}
	inDeep := strings.Repeat("$(", maxNesting) + "`id`" + strings.Repeat(")", maxNesting)
	for _, line := range []string{
		"echo 'a", `echo "a`, `echo a\`, "echo `id", "echo $(id", "echo ${x", "echo $((1", "(ls", "ls)", "ls ;; id",
		"echo a\\\rb", "(( cat '$(id)' ))", "(( cat <<'E'\n$(id)\nE\n))", "echo a\\\r\nb", "echo a\r#; b",
		"cat <<E\r\nE\r\n", "echo \x00", "echo " + Dynamic, "echo $[1]", "echo ${x:-\"a\"}", "echo ${x:-<(id)}",
		"echo ${ id; }", "echo ${x@P}", "echo $(( \"$x\" ))", "echo $((ls) | cat)", "echo `# x`", "echo `(`",
		"echo $(cat <<A)\n1\nA\n", "cat <<A $(id\nls)\n1\nA", "cat <<A `id\nls`\n1\nA", "cat <<$x\n1",
		"cat <<A\n$x \\\nA\nA", "cat <<A\n`echo \\\"`\nA", "cat <<A\n${x\nA", "f(", "cat <", "echo `cat <<A`\n1\nA",
		"time -o f ls", "coproc ls", "fi", "done; ls", "{ ls; } ls", "for 1 in a; do b; done", "case x of a) b;; esac",
		"case x in ) b;; esac", "case x in a b) c;; esac", "case x in a) b", "ls (a)", "ls && (a", "f(x) { a; }",
		"function { a; }", "function $x { a; }", "ls a(b)", "f() ls", "ls &>x -la", "&& ls", "A=x(1)", "A=(1", "A=(1;2)",
		"{fd}>x ls",
		"[[ a", "[[ a ; b ]]", "[[ a || b ]]", "[[ a ]] b", deep, inDeep, strings.Repeat("(", 80) + "ls",
		"for x in $(ls", "[[ $x =~ `", "$(<&",
	} {
		if s := Read(line); s.Unreadable == "" {
			t.Errorf("Read(%q) says it was read: %s", line, dump(s))
		}
	}
}

// TestFieldsAreTheWordsTheShellMakes covers braces, known values and the ones nobody can tell.
func TestFieldsAreTheWordsTheShellMakes(t *testing.T) {
	known := map[string]string{"a": "one two", "b": " x ", "empty": "", "n": "7"}
	lookup := func(e *Expansion) (string, bool) {
		v, ok := known[e.Name]
		return v, ok && e.Whole
	}
	for word, want := range map[string]string{
		"plain":           "plain",
		"''":              "",
		`"$a"`:            "one two",
		"$a":              "one|two",
		"p$a.q":           "pone|two.q",
		"p${b}q":          "p|x|q",
		"$empty":          "<none>",
		`"$empty"`:        "",
		"x$n":             "x7",
		"$z/y":            "${z}/y",
		"${a:-3}$(id)":    "${a}${command_output}",
		"{a,b}c":          "ac|bc",
		"{a,{b,c}d}{e,f}": "ae|af|bde|bdf|cde|cdf",
		"{1..9}{a..c}":    "1a|1c|9a|9c",
		"{a}{b,c}":        "{a}b|{a}c",
		"'{a,b}'":         "{a,b}",
		"{a,b":            "{a,b",
		"x{,y}":           "x|xy",
		"${n}{a,b}":       "7a|7b",
	} {
		w := Read("echo " + word).Commands[0].Words[1]
		fields, ok := w.Fields(lookup)
		got := strings.ReplaceAll(strings.Join(fields, "|"), Dynamic, "$")
		if len(fields) == 0 {
			got = "<none>"
		}
		if got != want || !ok {
			t.Errorf("Fields(%s) = %q %v, want %q", word, got, ok, want)
		}
	}
	many := Read("echo " + strings.Repeat("{a,b}", 12)).Commands[0].Words[1]
	if _, ok := many.Fields(lookup); ok {
		t.Error("4096 words were made of one")
	}
}

// TestAssignmentsAndValues: an argument can be an assignment, and its value is one text whatever is in it.
func TestAssignmentsAndValues(t *testing.T) {
	c := Read("export A=\"$x\"y$z B ${C:-${D:=1}} ${E=2} <<X\n${F:=3}\nX").Commands[0]
	if got := strings.Join(c.Sets, ""); got != "DEF" {
		t.Errorf("Sets = %q", got)
	}
	a, ok := c.Words[1].Assignment()
	value := a.Values[0].Value(func(e *Expansion) (string, bool) { return "a b ", e.Name == "x" })
	if !ok || a.Name != "A" || value != "a b y"+Dynamic+"{z}" {
		t.Errorf("Assignment = %+v %v, value %q", a, ok, value)
	}
	if e := a.Values[0].Expansions(); len(e) != 2 || e[1].Name != "z" {
		t.Errorf("Expansions = %v", e)
	}
	if _, ok := c.Words[2].Assignment(); ok {
		t.Error("B alone sets nothing")
	}
}

// TestRedirectWrites tells the redirections that open a file to write from the ones that read it.
func TestRedirectWrites(t *testing.T) {
	for op, want := range map[string]bool{">": true, "&>>": true, "<>": true, "<": false, "<<<": false} {
		if (Redirect{Op: op}).Writes() != want {
			t.Errorf("Writes(%s) is not %v", op, want)
		}
	}
}
