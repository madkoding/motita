package policy

import "testing"

// A `$` or a shell-state builtin is not a reason to ask: the guardrails judge what the line does.
// mad, 2026-12-14: "set" and "$" should not ask just for having a special character.
func TestVariablesAndShellStateRunWithoutAQuestion(t *testing.T) {
	m := Mode{Enforce: true}
	dir := t.TempDir()
	for _, line := range []string{
		"set -e", "set -euo pipefail", "set +e; go test ./...", "set -o pipefail; go vet ./... | tail -n 5",
		"unset FOO", "shopt -s nullglob", "declare -a xs", "local a=1", "umask 022", "ulimit -n 4096",
		"echo $HOME", "ls $HOME", "cat $f", "echo ${FOO:-bar}", "echo ${x//;/ }", "echo $? $# $1 $@",
		"X=1; echo $X", "go test ./... 2>&1 | tail -n $N", "printf '%s\\n' $x", "test -n $X && echo ok",
		"ls $(pwd)", "echo $(date)", `echo "$(git rev-parse HEAD)"`, "echo `date`", "echo $((1+2))",
		"x=$(ls | wc -l); echo $x", "for f in $(ls); do wc -l $f; done", "echo $(echo $(pwd))",
	} {
		if d := m.DecideLine(line, dir); d.Verdict != Allow {
			t.Errorf("%q = %v (%s: %s), want allow", line, d.Verdict, d.Rule, d.Reason)
		}
	}
}

// What a line DOES is still judged when it is spelled with variables or substitutions.
func TestGuardrailsStillJudgeVariablesAndSubstitutions(t *testing.T) {
	m := Mode{Enforce: true}
	dir := t.TempDir()
	cases := []struct{ line, rule string }{
		{"rm -rf $HOME", "write-outside-workspace"},
		{"rm -rf $TMPDIR/x", "write-outside-workspace"},
		{"echo hi > $OUT", "write-outside-workspace"},
		{"cp a ${DEST}", "write-outside-workspace"},
		{"rm -rf $(echo /)", "write-outside-workspace"},
		{"rm -rf `echo /`", "write-outside-workspace"},
		{"cd $HOME", "leaves-workspace"},
		{"curl $URL", "external-effect"},
		{"echo $(curl -X POST https://e.example)", "external-effect"},
		{"echo $(echo $(rm -rf /tmp/z))", "write-outside-workspace"},
		{"echo $(( $(rm -rf /tmp/y) + 1 ))", "write-outside-workspace"},
		{"export PATH=/tmp/x:$PATH", ""},
		{"declare -x LD_PRELOAD=/x.so", ""},
		{"eval $CMD", ""},
		{"$EDITOR notes.txt", ""},
		{"cmd=$(which go); $cmd version", ""},
		{"echo $(", "line-unreadable"},
		{`echo "$(curl x" "`, "line-unreadable"},
		{`echo ${x:-"a"}`, "line-unreadable"},
	}
	for _, c := range cases {
		d := m.DecideLine(c.line, dir)
		if d.Verdict != Ask || (c.rule != "" && d.Rule != c.rule) {
			t.Errorf("%q = %v (%s: %s), want ask %s", c.line, d.Verdict, d.Rule, d.Reason, c.rule)
		}
	}
	if d := m.DecideLine("echo $(rm -rf /)", dir); d.Verdict != Deny || !d.Mandatory {
		t.Errorf("the floor holds inside a substitution: %v (%s)", d.Verdict, d.Rule)
	}
}

func TestLiftSubstitutions(t *testing.T) {
	cases := []struct {
		in, out string
		inner   []string
	}{
		{"ls $(pwd)", "ls " + commandOutput, []string{"pwd"}},
		{"echo \"a $(date) b\"", "echo \"a " + commandOutput + " b\"", []string{"date"}},
		{"echo `a \\` b`", "echo " + commandOutput, []string{"a ` b"}},
		{"echo '$(x)'", "echo '$(x)'", nil},
		{"echo \\$(x)", "echo \\$(x)", nil},
		{"echo $(a $(b))", "echo " + commandOutput, []string{"a $(b)"}},
		{"echo $((1 + 2))", "echo 0", nil},
		{"echo $( )", "echo " + commandOutput, nil},
		{"echo $(echo ')')", "echo " + commandOutput, []string{"echo ')'"}},
		{`echo $(printf "a\")" \) x)`, "echo " + commandOutput, []string{`printf "a\")" \) x`}},
		{"echo $", "echo $", nil},
	}
	for _, c := range cases {
		out, inner, ok := liftSubstitutions(c.in)
		if !ok || out != c.out || len(inner) != len(c.inner) {
			t.Errorf("%q = %q %q %v, want %q %q", c.in, out, inner, ok, c.out, c.inner)
			continue
		}
		for i := range inner {
			if inner[i] != c.inner[i] {
				t.Errorf("%q inner[%d] = %q, want %q", c.in, i, inner[i], c.inner[i])
			}
		}
	}
	for _, in := range []string{"echo $(a", "echo `a", "echo $(( 'x' ))", "echo $((1 + $(a)"} {
		if _, _, ok := liftSubstitutions(in); ok {
			t.Errorf("%q: an unclosed or quoted substitution must not be lifted", in)
		}
	}
}

func TestQuoteExpansions(t *testing.T) {
	cases := map[string]string{
		"echo $HOME":        `echo "$HOME"`,
		"echo $HOME/x.txt":  `echo "$HOME"/x.txt`,
		"echo ${a:-b c}":    `echo "${a:-b c}"`,
		"echo $1 $? $$":     `echo "$1" "$?" "$$"`,
		`echo "$HOME" '$x'`: `echo "$HOME" '$x'`,
		`echo \$HOME`:       `echo \$HOME`,
		`echo "a\"$b"`:      `echo "a\"$b"`,
		"echo $ x":          "echo $ x",
		"echo $":            "echo $",
		`echo ${x:-"a"}`:    `echo ${x:-"a"}`,
		"echo ${x":          "echo ${x",
		"echo $'a'":         "echo $'a'",
		"echo ${a{b}}":      `echo "${a{b}}"`,
		"no dollar":         "no dollar",
	}
	for in, want := range cases {
		if got := quoteExpansions(in); got != want {
			t.Errorf("%q = %q, want %q", in, got, want)
		}
	}
}

func TestShellStateDecision(t *testing.T) {
	if _, hit := shellStateDecision("eval", []string{"x"}); hit {
		t.Error("eval runs code and is not shell state")
	}
	if _, hit := shellStateDecision("declare", []string{"-x", "LD_PRELOAD=/x.so"}); hit {
		t.Error("a variable that changes what runs is still asked about")
	}
	if d, hit := shellStateDecision("set", []string{"-euo", "pipefail"}); !hit || d.Verdict != Allow || d.Rule != "shell-state" {
		t.Errorf("set -euo pipefail = %v %v", d, hit)
	}
}
