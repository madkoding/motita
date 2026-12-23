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
		{"rm -rf $HOME", "unresolved-target"},
		{"rm -rf $TMPDIR/x", "unresolved-target"},
		{"echo hi > $OUT", "unresolved-target"},
		{"cp a ${DEST}", "unresolved-target"},
		{"rm -rf $(echo /)", "unresolved-target"},
		{"rm -rf `echo /`", "unresolved-target"},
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

func TestShellStateDecision(t *testing.T) {
	if _, hit := shellStateDecision("eval", []string{"x"}); hit {
		t.Error("eval runs code and is not shell state")
	}
	if _, hit := shellStateDecision("declare", []string{"-x", "LD_PRELOAD=/x.so"}); hit {
		t.Error("a variable that changes what runs is still asked about")
	}
	if d, hit := shellStateDecision("set", []string{"-euo",
		"pipefail"}); !hit || d.Verdict != Allow || d.Rule != "shell-state" {
		t.Errorf("set -euo pipefail = %v %v", d, hit)
	}
}
