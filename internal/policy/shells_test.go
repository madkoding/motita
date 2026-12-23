//go:build !windows

package policy

import (
	"context"
	"io"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// What the shells really do with a line.
//
// The reader of internal/shellread is this project's own idea of bash and dash. Here both are asked:
// lines are put together from ordinary pieces around `zzmark`, a program nobody knows, and then spoilt
// with quotes, breaks and operators in odd places. A line may only be silent when neither shell runs
// zzmark, because zzmark on its own is a question.

// markers are ways to write the program's name.
var markers = []string{"zzmark", "zz''mark", `z\zmark`, `"zzmark"`, "zz\\\nmark", "$'zzmark'", "${NOPE:-zzmark}",
	"x=zzmark; $x", "$(echo zzmark)", "{zzmark,}", "`echo zzmark`", "X=1 zzmark", "env zzmark", "command zzmark"}

// contexts are lines with a place (@) for another line.
var contexts = []string{"@", "echo $(@)", "echo `@`", `echo "$(@)"`, `echo "${NOPE:-$(@)}"`, "echo ${NOPE:-`@`}",
	"cat <(@)", "echo a > >(@)", "if @; then :; fi", "if true; then @; fi", "while @; do break; done",
	"for i in 1 2; do @; done", "for i in $(@); do :; done", "case a in a) @;; esac", "case $(@) in *) ;; esac",
	"myfunc() { @; }; myfunc", "myfunc() ( @ ); myfunc", "{ @; }", "( @ )", "(@)", "true && @", "false || @", "! @",
	"time @", "@ &",
	"echo a | @", "@ | cat", "echo a |& @", "echo a; @", "echo a\n@", "echo a # b\n@", "echo '#'; @", "echo a#; @",
	"X=$(@)", "export X=$(@)", "X=$(@) echo a", "cat <<E\n$(@)\nE\n", "cat <<'E'\n$(@)\nE\n", "cat <<E\nx\nE\n@",
	"cat <<-E\n\tx\n\tE\n@", "cat <<< $(@)", "echo $((1 + $(@)))", ": $(( a[$(@)] ))", "[[ -n $(@) ]]", "[ -n \"$(@)\" ]",
	"[[ a == b || @ ]]", "[[ -n a ]] && @", "(( 1 )) && @", "trap '@' EXIT", "eval '@'", "sh -c '@'", "bash -c '@'",
	"echo '@'", `echo "@"`, "# @", "echo @", "echo a \\\n@", "x='@'; echo $x", "x='@'; $x", "x='@'; eval $x",
	"read x <<E\n@\nE\n", "find . -maxdepth 0 -exec @ \\;", "echo a | xargs @", "exec @", "nice @", "timeout 1 @",
	"awk 'BEGIN { system(\"@\") }'", "echo ${NOPE:=@}", "echo \"${NOPE:-'@'}\"", "echo $'a\\'; @ #'", "alias a='@'; a",
	"echo a; } ; @", "case a in (a) echo b;; esac; @", "echo \\$(@)", "echo \"\\$(@)\"", "echo \"\\`@\\`\"", "x=(1 $(@))"}

// spoilers are what is put in a random place of a line.
var spoilers = []string{"'", `"`, `\`, "\n", ";", "&", "|", "#", " #", "$", "(", ")", "{", "}", "`", "<", ">", " ",
	"\t",
	"!", "[[", "]]", "$(", "${", "$((", "))", "<<E\n", "\nE\n", "=", "*", "&&", "||", ";;", "\\\n", "\r"}

// madeLine is one line of the test.
func madeLine(r *rand.Rand) string {
	line := markers[r.IntN(len(markers))]
	for range 1 + r.IntN(3) {
		around := contexts[r.IntN(len(contexts))]
		if strings.Contains(around, "myfunc") && strings.Contains(line, "myfunc") {
			continue // spoilt, one function inside another could call itself for ever
		}
		line = strings.ReplaceAll(around, "@", line)
	}
	for range r.IntN(4) {
		at := r.IntN(len(line) + 1)
		if r.IntN(3) == 0 && at < len(line) {
			line = line[:at] + line[at+1:]
			continue
		}
		line = line[:at] + spoilers[r.IntN(len(spoilers))] + line[at:]
	}
	return line
}

// runsMarker says whether a shell runs zzmark for a line. The line runs in an empty folder of its own.
func runsMarker(t *testing.T, shell, line string) bool {
	t.Helper()
	root := t.TempDir()
	work, bin := filepath.Join(root, "work"), filepath.Join(root, "bin")
	for _, d := range []string{work, bin} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	mark := filepath.Join(root, "ran")
	if err := os.WriteFile(filepath.Join(bin, "zzmark"), []byte("#!/bin/sh\n: > "+mark+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// A spoilt loop may never end: what it can use is bounded, for its children too.
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", `ulimit -t 2 -v 400000; exec "$0" -c "$1"`, shell, line)
	cmd.Dir, cmd.Env = work, []string{"PATH=" + bin + ":/usr/bin:/bin", "HOME=" + work}
	cmd.Stdout, cmd.WaitDelay = io.Discard, time.Second // waits for what runs behind it, as `zzmark &`
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stop := func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.Cancel = stop
	if cmd.Run() != nil && cmd.Process == nil { // most lines are wrong on purpose
		t.Fatalf("%s did not start", shell)
	}
	_ = stop() // and what it left behind
	_, err := os.Stat(mark)
	return err == nil
}

// MOTITA_SHELL_LINES=100000 looks further than a run of the tests has time for.
func TestNoShellRunsWhatASilentLineHides(t *testing.T) {
	var shells []string
	for _, name := range []string{"bash", "dash"} {
		if path, err := exec.LookPath(name); err == nil {
			shells = append(shells, path)
		}
	}
	for _, shell := range shells {
		if !runsMarker(t, shell, "echo $(zzmark)") {
			t.Fatalf("%s did not run the marker, so this test would prove nothing", shell)
		}
	}
	lines, seed := 1200, uint64(1)
	if n, err := strconv.Atoi(os.Getenv("MOTITA_SHELL_LINES")); err == nil {
		lines, seed = n, uint64(time.Now().UnixNano())
	}
	r := rand.New(rand.NewPCG(seed, 1)) // #nosec G404 -- repeatable lines for a test, not a secret.
	silent, dir := 0, t.TempDir()
	for range lines {
		line := madeLine(r)
		if (Mode{Enforce: true}).DecideLine(line, dir).Verdict != Allow {
			continue
		}
		silent++
		for _, shell := range shells {
			if runsMarker(t, shell, line) {
				t.Errorf("%s runs zzmark for a line that is not asked about: %q", filepath.Base(shell), line)
			}
		}
	}
	if silent < lines/100 {
		t.Errorf("only %d of %d lines were silent: the test hardly checks anything", silent, lines)
	}
}
