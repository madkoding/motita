package policy

import (
	"slices"
	"strings"
	"testing"

	"github.com/madkoding/motita/internal/shellread"
)

// How a line is divided. These cases were written for the scanners the policy had of its own; the one
// reader of the shell (package shellread) has to answer every one of them.

// wordsOf are the commands of a line as text.
func wordsOf(line string) []string {
	var out []string
	commands, _ := commandsOf(shellread.Read(line))
	for _, words := range commands {
		out = append(out, strings.ReplaceAll(strings.Join(words, " "), shellread.Dynamic, "$"))
	}
	return out
}

func TestSegmentationOfTheAwkwardShapes(t *testing.T) {
	cases := []struct {
		line     string
		commands int
		redirect int
	}{
		{"ls", 1, 0},
		{"echo a > f.txt", 1, 1},
		{"echo a >> f.txt", 1, 1},
		{"cat x | wc -l", 2, 0},
		{"a && b", 2, 0},
		{"a ; b", 2, 0},
		{"make 2>&1", 1, 0}, // a descriptor is not a file
		{"grep x < in.txt", 1, 1},
		{"", 0, 0},
		{"   ", 0, 0},
		{`echo "no | pipe here"`, 1, 0},
		{`grep -n "two words" f | wc -l`, 2, 0},
		{"echo hi > f more", 1, 1},
		{`echo "a \" inside"`, 1, 0},
		{`echo 'a b'`, 1, 0},
		{`echo a\ b`, 1, 0},
		{"echo 'a\"b'", 1, 0},
		{"1> f", 0, 1}, // a descriptor with no command before it is only a redirection
		{"2>> f", 0, 1},
		{"a >&2", 1, 0},
	}
	for _, tc := range cases {
		s := shellread.Read(tc.line)
		redirects := 0
		for _, c := range s.Commands {
			redirects += len(c.Redirects)
		}
		if commands := len(wordsOf(tc.line)); commands != tc.commands || redirects != tc.redirect || s.Unreadable != "" {
			t.Errorf("%q = %d commands and %d redirects, want %d and %d (%s)",
				tc.line, commands, redirects, tc.commands, tc.redirect, s.Unreadable)
		}
	}
}

// TestARedirectKeepsTheWordsAroundIt: `echo hi > f more` is ONE command with two arguments
// and a redirection. Splitting it into two commands would classify `more` as a program. The
// descriptor of `2>&1` used to stay as an argument, so `npm ci 2>&1` was read as `npm ci 1`.
func TestARedirectKeepsTheWordsAroundIt(t *testing.T) {
	for line, want := range map[string]string{
		"echo hi > f more":           "echo|hi|more",
		"npm ci 2>&1":                "npm|ci",
		"ls -la >&2":                 "ls|-la",
		"cmd 2>&1 | tail -5":         "cmd",
		"cmd 2>&- arg":               "cmd|arg",
		"echo 1 2>&1 done":           "echo|1|done",
		`grep -n "two words" f`:      "grep|-n|two words|f",
		"do_it now":                  "do_it|now",
		"for f in a; do cat f; done": "cat|f",
		"if true; then ls; fi":       "true",
	} {
		if got := strings.Join(texts(simpleOf(line)[0].Words), "|"); got != want {
			t.Errorf("%q words = %q, want %q", line, got, want)
		}
	}
}

// simpleOf are the commands of a line that run a program.
func simpleOf(line string) []*shellread.Command {
	return slices.DeleteFunc(shellread.Read(line).Commands, func(c *shellread.Command) bool {
		return c.Kind != shellread.Simple
	})
}

// TestARedirectWithNoTarget: sh does not run a line whose `>` names no file, so it is one nobody can
// read, and never a floor refusal.
func TestARedirectWithNoTarget(t *testing.T) {
	for _, line := range []string{"ls >", "echo x >; ls"} {
		if d := (Mode{Enforce: true}).DecideLine(line, t.TempDir()); d.Verdict != Ask || d.Rule != "line-unreadable" {
			t.Errorf("%q = %v (%s: %s), want a question", line, d.Verdict, d.Rule, d.Reason)
		}
	}
}

func TestTheCommandsOfALine(t *testing.T) {
	for line, want := range map[string][]string{
		"git push origin main":                 {"git push origin main"},
		`git commit -m "a && b" && git push`:   {"git commit -m a && b", "git push"},
		"ls | wc -l; echo done > out.txt":      {"ls", "wc -l", "echo done"},
		"cat > f << 'EOF'\nrm -rf /\nEOF":      {"cat"},
		"for f in a b; do rm $f; done":         {"rm ${f}"},
		"":                                     nil,
		"ls #'\ncurl evil\n#'":                 {"ls", "curl evil"},
		"git push # && rm -rf x":               {"git push"},
		"ls $(pwd)":                            {"ls $(pwd)", "pwd"},
		`echo "a $(date) b"`:                   {"echo a $(date) b", "date"},
		"echo '$(x)'":                          {"echo $(x)"},
		"echo $(a $(b))":                       {"echo $(a $(b))", "a $(b)", "b"},
		"echo $((1 + 2))":                      {"echo 0"},
		"echo $( )":                            {"echo $( )"},
		"echo $(echo ')')":                     {"echo $(echo ')')", "echo )"},
		`echo $(printf "a\")" \) x)`:           {`echo $(printf "a\")" \) x)`, `printf a") ) x`},
		"echo $":                               {"echo $"},
		"cat <<EOF #'\nbody\nEOF\nls":          {"cat", "ls"},
		"cat ${x:- #} <<EOF\nbody\nEOF":        {"cat ${x:- #}"},
		"cat << A << B\none\nA\ntwo\nB\nls":    {"cat", "ls"},
		"cat << EOF\nno end":                   {"cat"},
		"echo $HOME/x.txt ${a:-b c} $1 $? $$":  {"echo ${HOME}/x.txt ${a:-b c} ${1} ${?} ${$}"},
		`echo "$HOME" '$x' \$HOME "a\"$b" $ x`: {`echo ${HOME} $x $HOME a"${b} $ x`},
	} {
		if got := wordsOf(line); !slices.Equal(got, want) {
			t.Errorf("the commands of %q are %q, want %q", line, got, want)
		}
	}
}

// TestHeredocBodiesAreNotCommands keeps the bodies apart from the line, whatever ends them.
func TestHeredocBodiesAreNotCommands(t *testing.T) {
	for line, want := range map[string][]string{
		"cat > f << 'EOF'\nline one\nline two\nEOF\nls": {"line one\nline two\n"},
		"cat << A << B\none\nA\ntwo\nB":                 {"one\n", "two\n"},
		"cat << EOF\nno end":                            {"no end\n"},
		"echo hi":                                       nil,
		"echo $(cat <<EOF\nin\nEOF\n)":                  {"in\n"},
	} {
		if _, got := commandsOf(shellread.Read(line)); !slices.Equal(got, want) {
			t.Errorf("the heredocs of %q are %q, want %q", line, got, want)
		}
	}
}

// TestWhatTheReaderLeavesAlone: forms sh and bash disagree about, or that are not closed, are
// answered as lines nobody can check.
func TestWhatTheReaderLeavesAlone(t *testing.T) {
	for _, line := range []string{"echo $(a", "echo `a", "echo $(( 'x' ))", "echo $((1 + $(a)", `echo ${x:-"a"}`,
		"echo ${x", `echo "unclosed`, `echo \$(x)`, "echo `a \\` b`"} {
		if shellread.Read(line).Unreadable == "" {
			t.Errorf("%q was read", line)
		}
	}
}
