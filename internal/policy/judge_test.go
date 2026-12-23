package policy

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// judged is a line and what the guardrails answer to it.
type judged struct {
	line string
	want Verdict
	rule string
}

// checkJudged decides every line in dir and compares.
func checkJudged(t *testing.T, m Mode, dir string, cases []judged) {
	t.Helper()
	for _, c := range cases {
		d := m.DecideLine(c.line, dir)
		if d.Verdict != c.want || c.rule != "" && d.Rule != c.rule {
			t.Errorf("%q = %v (%s: %s), want %v (%s)", c.line, d.Verdict, d.Rule, d.Reason, c.want, c.rule)
		}
	}
}

// project is a workspace with a repository, a folder and a script.
func project(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{".git", "sub/deep"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "t.py"), []byte("print(1)\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// TestAVariableIsJudgedByWhatTheLineGivesIt (F143, F162): a value the line writes is judged as if it were
// in place, whichever of several it is, and one from outside the line is a value nobody can see.
func TestAVariableIsJudgedByWhatTheLineGivesIt(t *testing.T) {
	dir := project(t)
	checkJudged(t, Mode{Enforce: true}, dir, []judged{
		{"D=build; rm -rf $D/x", Allow, "assignment"},
		{"D=build; D=../y; rm -rf $D", Ask, "write-outside-workspace"},
		{"D=sub E=$D/x; rm $E", Ask, "unresolved-target"}, // sh may work E out before D is set
		{"D=sub; E=$D/x; rm $E", Allow, "assignment"},
		{"D=$D/x; rm $D", Ask, "unresolved-target"},
		{"test -f a && D=build; rm $D", Ask, "unresolved-target"},
		{"D=build ls; rm $D", Ask, "unresolved-target"},
		{"D+=build; rm $D", Ask, "unresolved-target"},
		{"D=x; read D < f; rm $D", Ask, "unresolved-target"},
		{"D=x; read -r -d , D < f; rm $D", Ask, "unresolved-target"},
		{"D=x; printf -vD ../y; rm $D", Ask, "unresolved-target"},
		{"D=x; printf -v D ../y; rm $D", Ask, "unresolved-target"},
		{"D=x; unset D; rm $D/y", Ask, "unresolved-target"},
		{"D=x; local D; rm $D/y", Ask, "unresolved-target"},
		{"D=x; command local D; rm $D/y", Ask, "unresolved-target"},
		{"D=x; echo ${D:=../y}; rm $D", Ask, "unresolved-target"},
		{"D=x; . ./t.sh; rm $D", Ask, ""},
		{"export D=build; rm -rf $D", Allow, "export"},
		{"for i in 1 2 3; do echo > log.$i; done", Allow, "reader"},
		{"for i in a ../b; do rm $i; done", Ask, "write-outside-workspace"},
		{"for i in a b; do ls; done; rm $i", Ask, "unresolved-target"},
		{"x=$(echo a; D=sub; rm $D); rm $D", Ask, "unresolved-target"},
		{"x=$(cd sub; D=sub; rm $D; for f in a; do rm $f; done; $(cd deep; rm a))", Ask, ""},
		{"OUT=out; echo a > $OUT", Allow, "assignment"},
		{"X='a b'; rm $X", Allow, "assignment"},
		{"mv a b.$$", Allow, "write-inside-workspace"},
		{"n=$(ls | wc -l); echo a > f$n", Allow, "assignment"},
		{"cp a a.$(date +%Y%m%d)", Allow, "write-inside-workspace"},
		{"cp a a.$(date)", Ask, "unresolved-target"},
		{"cp a x$()", Allow, "write-inside-workspace"},
		{"cp a x$([[ a ]])", Ask, "unresolved-target"},
	})
}

// TestADotIsSource (F166): `. file` and `source file` are the same command, and run the file as `bash file`
// does.
func TestADotIsSource(t *testing.T) {
	dir := project(t)
	for _, dot := range []string{".", "source"} {
		checkJudged(t, Mode{Enforce: true}, dir, []judged{
			{dot + " ./env.sh", Allow, "project-script"},
			{dot + " sub/env.sh && ls", Allow, "project-script"},
			{dot + " ../env.sh", Ask, "unclassified"},
			{dot + " ~/env.sh", Ask, "unclassified"},
			{dot + ` "$F"`, Ask, "unclassified"},
			{dot + " <(cat env.sh)", Ask, "unclassified"},
		})
		checkJudged(t, Mode{Enforce: true, Unconfined: true}, dir, []judged{{dot + " ./env.sh", Ask, "unconfined-run"}})
	}
	checkJudged(t, Mode{Enforce: true}, dir, []judged{{".", Deny, "missing"}, {"# only a note", Deny, "missing"}})
}

// TestSetByBuiltin reads the names a builtin sets out of its arguments.
func TestSetByBuiltin(t *testing.T) {
	for line, want := range map[string]string{
		"read -r a b": "a b", "read -p x a": "a", "printf %s x": "", "printf -v": "", "getopts ab": "",
		"getopts ab o": "o", "wait -p P": "P", "mapfile -t L": "L", "ls a": "",
	} {
		words := strings.Fields(line)
		if got := strings.Join(setByBuiltin(words[0], words[1:]), " "); got != want {
			t.Errorf("setByBuiltin(%q) = %q, want %q", line, got, want)
		}
	}
}

// TestTheLineKnowsWhereItIs: `$PWD`, `$(pwd)` and the top of the repository are places the line can
// tell, until something moves it nobody knows where.
func TestTheLineKnowsWhereItIs(t *testing.T) {
	dir := project(t)
	checkJudged(t, Mode{Enforce: true}, dir, []judged{
		{"echo a > $PWD/x", Allow, ""},
		{"cd sub && echo a > $PWD/x", Allow, ""},
		{"cd sub && echo a > $PWD/../x", Allow, ""},
		{"cd sub && echo a > $PWD/../../x", Ask, "write-outside-workspace"},
		{"cd " + dir + "/sub && echo a > $PWD/../../x", Ask, "write-outside-workspace"},
		{"cd missing; echo a > $PWD/x", Ask, "unresolved-target"},
		{"(cd sub); echo a > $PWD/x", Ask, "unresolved-target"},
		{"cd sub; cd $X; echo a > $PWD/x", Ask, ""},
		{"for d in sub sub/deep; do :; done; cd $d; echo a > $PWD/x", Ask, ""},
		{"D=$PWD; cd $D/sub; rm $D/../a", Ask, "write-outside-workspace"},
		{"cd $PWD; echo a > $PWD/x", Allow, ""},
		{"echo a > $(git rev-parse --show-toplevel)/x", Allow, ""},
		{"cd sub/deep; echo a > $(git rev-parse --show-toplevel)/x", Allow, ""},
		{"cd missing; echo a > $(git rev-parse --show-toplevel)/x", Ask, "unresolved-target"},
		{"echo $(cd sub; pwd)", Allow, ""},
	})
	if d := (Mode{Enforce: true}).DecideLine("rm $(git rev-parse --show-toplevel)/x", t.TempDir()); d.Verdict != Ask {
		t.Errorf("outside a repository there is no top to be in: %v (%s)", d.Verdict, d.Reason)
	}
}

// TestTooManyValuesAreAQuestion: working the values of a line out has a limit, and what is past it is
// asked about.
func TestTooManyValuesAreAQuestion(t *testing.T) {
	var words, chain []string
	for i := range maxValues + 1 {
		words = append(words, fmt.Sprintf("f%d", i))
	}
	chain = append(chain, "x0=ab")
	for i := range 20 {
		chain = append(chain, fmt.Sprintf("x%d=$x%d$x%d", i+1, i, i))
	}
	for i := range 40 {
		chain = append(chain, fmt.Sprintf("y%d=$y%d$y%d", i, i+1, i+2))
	}
	list := strings.Join(words[:40], " ")
	for name, line := range map[string]string{
		"a long loop":      "for f in " + strings.Join(words, " ") + "; do cat $f; done",
		"a product":        "for a in " + list + "; do for b in " + list + "; do cat $a$b; done; done",
		"a doubling chain": strings.Join(chain, "; ") + "; cat $x20",
		"braces":           "cat " + strings.Repeat("{a,b}", 12),
	} {
		if d := (Mode{Enforce: true}).DecideLine(line, t.TempDir()); d.Rule != "line-unreadable" {
			t.Errorf("%s = %v (%s: %s), want a question", name, d.Verdict, d.Rule, d.Reason)
		}
	}
}

// TestARunnerVariableIsAQuestionHoweverItIsSet (F163): the variables that change what git, node or bash
// run are asked about in every form that sets one.
func TestARunnerVariableIsAQuestionHoweverItIsSet(t *testing.T) {
	const rule = "environment-runs-code"
	checkJudged(t, Mode{Enforce: true}, project(t), []judged{
		{"for GIT_PAGER in x; do git log; done", Ask, rule},
		{"select NODE_OPTIONS in x; do node t.js; done", Ask, rule},
		{"printf -v PATH x", Ask, rule},
		{"declare -n r=PATH", Ask, rule},
		{"typeset -xn r", Ask, rule},
		{"PATH+=:x ls", Ask, rule},
		{"BASH_ENV+=x", Ask, rule},
		{": ${PAGER:=x}", Ask, rule},
		{": ${y:-${PAGER=x}}", Ask, rule},
		{"read PATH < f", Ask, rule},
		{"builtin read PATH < f", Ask, rule},
		{"PATH=(x)", Ask, rule},
		{"PATH[0]=x", Ask, rule},
		{"declare PATH+=x", Ask, ""},
		{`read "$NAME" < f`, Ask, rule},
		{"while IFS=, read -r a b; do echo $a; done < f", Allow, ""},
		{"IFS=, ls", Ask, rule},
		{"export -n X", Ask, "unclassified"},
	})
}

// TestBashRunsTheSubstitutionsInAnExpression: a value with a substitution in it is text until bash
// evaluates it as a number or as the index of a variable.
func TestBashRunsTheSubstitutionsInAnExpression(t *testing.T) {
	const rule = "line-unreadable"
	checkJudged(t, Mode{Enforce: true}, project(t), []judged{
		{"x='a[$(id)]'; echo $((x))", Ask, rule},
		{"for x in 'a[`id`]'; do let x; done", Ask, rule},
		{"x='a[$(id)]'; [[ $x -eq 1 ]]", Ask, rule},
		{"x='a[$(id)]'; echo ${a[x]}", Ask, rule},
		{"x=$(y='a[$(id)]'; echo $((y)))", Ask, rule},
		{"test -v 'a[$(id)]'", Ask, rule},
		{"unset 'a[$(id)]'", Ask, rule},
		{"declare 'a[$(id)]=1'", Ask, rule},
		{"x='$(id)'; echo $x", Allow, ""},
		{"printf '`%s`\\n' x", Allow, ""},
		{"echo '$(id)' $((1+1))", Allow, ""},
		{"[ \"$a\" = '$(id)' ]", Allow, ""},
	})
}

// TestTrapIsJudgedByWhatItRuns: the commands of a trap are commands of the line that run later.
func TestTrapIsJudgedByWhatItRuns(t *testing.T) {
	checkJudged(t, Mode{Enforce: true}, project(t), []judged{
		{"trap 'rm -f out' EXIT", Allow, ""},
		{"trap", Allow, "shell-state"},
		{"trap - EXIT", Allow, "shell-state"},
		{"trap '' INT", Allow, "shell-state"},
		{"trap -p", Allow, "shell-state"},
		{"trap 'rm -rf ../x' EXIT", Ask, "write-outside-workspace"},
		{"D=a; trap 'rm $D' EXIT", Allow, ""},
		{"trap 'rm $D' EXIT; D=a", Ask, "unresolved-target"},
		{"trap 'echo $(rm ../x)' EXIT", Ask, "write-outside-workspace"},
		{"trap 'echo \"' EXIT", Ask, "line-unreadable"},
		{`trap "$X" EXIT`, Ask, "unclassified"},
	})
}

// TestAFunctionIsJudgedByItsBody: calling a function of the line is running the commands in it, and a
// function cannot take the name of a program the guardrails rely on.
func TestAFunctionIsJudgedByItsBody(t *testing.T) {
	checkJudged(t, Mode{Enforce: true}, project(t), []judged{
		{"f() { ls; }; f a", Allow, ""},
		{"f() { rm -rf ../x; }; f", Ask, "write-outside-workspace"},
		{`f() { rm -rf "$1"; }; f a`, Ask, "unresolved-target"},
		{"curl() { ls; }; curl x", Ask, "external-effect"}, // the function may not be the one that runs
		{"cd() { :; }; cd sub", Ask, "line-unreadable"},
		{"mktemp() { echo /; }; ls", Ask, "line-unreadable"},
	})
}

// TestAHeredocIsAProgramOnlyWhenNothingElseIs: an interpreter with a script of its own reads a heredoc
// as data.
func TestAHeredocIsAProgramOnlyWhenNothingElseIs(t *testing.T) {
	checkJudged(t, Mode{Enforce: true}, project(t), []judged{
		{"cat > a.py <<'E'\nprint(1)\nE\npython3 a.py", Allow, ""},
		{"python3 t.py <<E\nx\nE", Allow, ""},
		{"python3 <<E\nx\nE", Ask, "heredoc-program"},
		{"python3 -u - <<E\nx\nE", Ask, "heredoc-program"},
		{"cat <<E | nohup python3\nx\nE", Ask, "heredoc-program"},
		{"bash -s a <<E\nx\nE", Ask, "heredoc-program"},
		{"bash <(cat <<E\nx\nE\n)", Ask, "heredoc-program"},
		{". /dev/stdin <<E\nx\nE", Ask, ""},
		{"eval \"$(cat)\" <<E\nx\nE", Ask, "heredoc-program"},
		{"bash <(cat x)", Ask, "shell"},
	})
}

// TestACommitMessageFromAHeredocIsRead (F165): the message is the body of the heredoc, and one that a
// value of the line completes is not judged.
func TestACommitMessageFromAHeredocIsRead(t *testing.T) {
	checkJudged(t, Mode{Enforce: true}, project(t), []judged{
		{"git commit -m \"$(cat <<'EOF'\nfix: a thing\n\nThe body.\nEOF\n)\"", Allow, ""},
		{"git commit -m \"$(cat <<'EOF'\nchanged stuff\nEOF\n)\"", Deny, "semantic-commit"},
		{"git commit -m \"$(cat msg.txt)\"", Allow, ""},
		{"git commit -m \"$TITLE\"", Allow, ""},
		{"git commit -m \"fix: a thing in $NAME\"", Allow, ""},
		{"git commit -m \"changed $NAME\"", Allow, ""},
		{"git commit -m 'changed stuff'", Deny, "semantic-commit"},
	})
}

// TestAValueInTheCodeOfAProgramIsCodeNobodyRead: with nothing to confine it, code with a part the line
// does not show is asked about as a script is.
func TestAValueInTheCodeOfAProgramIsCodeNobodyRead(t *testing.T) {
	dir := project(t)
	lines := []string{
		`sed -n "$a,${b}p" t.py`, `sed -e "s/a/$x/" t.py`, `sed "-es/a/$x/" t.py`, `awk "NR==$n" t.py`,
		`awk -v x=1 "NR==$n" t.py`, `python3 -c "print($x)"`, `bash -c "echo $x"`, `sed -i -e "s/a/$x/" t.py`,
	}
	for _, line := range lines {
		checkJudged(t, Mode{Enforce: true}, dir, []judged{{line, Allow, "local-tool"}})
		checkJudged(t, Mode{Enforce: true, Unconfined: true}, dir, []judged{{line, Ask, ""}})
	}
	checkJudged(t, Mode{Enforce: true, Unconfined: true}, dir, []judged{
		{`awk -v x="$n" '{print x}' t.py`, Ask, "unconfined-read"},
		{"awk '{print $1}' t.py", Allow, "reader"},
		{"n=3; sed -n \"${n}p\" t.py", Allow, "assignment"},
		{"python3 -u t.py", Ask, "unconfined-run"},
	})
	checkJudged(t, Mode{Enforce: true}, dir, []judged{
		{`sed -e s/a/b/ "$F"`, Allow, "reader"},
		{`sed -i "s/a/$x/" "$F"`, Ask, "unresolved-target"},
		{`python3 -c "import os; os.remove($x)"`, Ask, ""},
	})
}

// TestTheTemporaryDirectoryIsTheRunsOwn: $TMPDIR and what mktemp makes are private to a confined run.
func TestTheTemporaryDirectoryIsTheRunsOwn(t *testing.T) {
	dir := project(t)
	cases := []judged{
		{"echo a > $TMPDIR/x", Allow, ""},
		{"echo a > $TMPDIR/../x", Ask, "write-outside-workspace"},
		{"rm -rf $TMPDIR/x", Ask, "unresolved-target"},
		{"cp a \"$TMPDIR\"", Allow, ""},
	}
	checkJudged(t, Mode{Enforce: true}, dir, cases)
	checkJudged(t, Mode{Enforce: true, Unconfined: true}, dir, []judged{{"echo a > $TMPDIR/x", Ask, "unresolved-target"}})
	for line, want := range map[string]bool{"mktemp": true, "mktemp -d": true, "mktemp -q -t x": true,
		"mktemp -t a/b": false, "mktemp ./x.XXX": false, "ls": false} {
		words := strings.Fields(line)
		if got := makesTemp(words[0], words[1:]); got != want {
			t.Errorf("makesTemp(%q) = %v", line, got)
		}
	}
}
