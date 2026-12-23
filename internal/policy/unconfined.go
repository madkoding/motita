package policy

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/madkoding/motita/internal/protect"
	"github.com/madkoding/motita/internal/readonly"
)

// What changes when nothing confines a command (Mode.Unconfined).
//
// On Linux with Landlock a command the policy lets through still cannot read the user's keys, the
// logins motita keeps or another project's files: the sandbox hides them, whatever the command
// does. That is what lets a reader run in silence wherever its file is, and the project's own
// tools run in silence whatever code the project holds. Where there is no such confinement
// (Windows, macOS, a kernel without Landlock) both promises rest on the policy alone, so two kinds
// of Allow become questions:
//
//   - a command that runs code the policy cannot see (unconfinedRuns): `python t.py`, `./x.ps1`,
//     `make`, `npm test`. The script, the Makefile or the test was written by the model, or by
//     whoever wrote the repository, and it can read `~/.motita/auth` as easily as `cat` can.
//     The operator may keep these silent (Mode.TrustUnconfinedRuns);
//   - a command that names a path outside the workspace or among the user's keys
//     (protect.Secret): `Get-Content ~/.motita/auth/x`, `Select-String -Path ~/.ssh/*`,
//     `cp ../../.ssh/id_rsa .`, `git log --output=../../x`.
//
// What stays inside the workspace is still silent: reading and writing the project is the work.

// unconfinedRuns are the rules whose Allow runs code the policy did not read.
var unconfinedRuns = map[string]bool{
	"local-tool": true, "project-local": true, "project-tooling": true,
	// `bash evil.sh` runs the same file `./evil.sh` does (project-local), so it is asked about the same way.
	"project-script": true,
}

// systemPrograms are the folders whose programs are the system's, however a line names them.
var systemPrograms = []string{"/bin", "/sbin", "/usr/bin", "/usr/sbin", "/usr/local/bin", "/opt/homebrew/bin"}

// namedByPath takes a program that is only known by its name (`./cat x`, `../tools/git status`) for the
// project's own code, unless it is the one of the system or of the PATH: that name says nothing about a
// file somewhere else.
func namedByPath(d Decision, command string, args []string) Decision {
	program, _, _ := readonly.Unwrap(command, args)
	folder := filepath.Dir(program)
	if d.Verdict != Allow || unconfinedRuns[d.Rule] || d.Rule == "full-disk" || !strings.Contains(program, "/") ||
		slices.Contains(systemPrograms, folder) || slices.Contains(filepath.SplitList(os.Getenv("PATH")), folder) {
		return d
	}
	d.Rule = "project-local"
	return d
}

// printing are the programs that only repeat what they are given: a value in it is a text, not a file
// they would open.
var printing = map[string]bool{"echo": true, "printf": true, ":": true, "true": true, "false": true, "exit": true}

// unconfinedDecision turns an Allow that only the sandbox kept small into a question, when
// nothing confines the command. Any other verdict, and every verdict under confinement, is
// returned as it is.
func (m Mode) unconfinedDecision(d Decision, args []string, dir string) Decision {
	if !m.Unconfined || d.Verdict != Allow {
		return d
	}
	if unconfinedRuns[d.Rule] && !m.TrustUnconfinedRuns {
		return Decision{Ask, d.Reason + "; nothing on this platform confines what it runs, so code it " +
			"starts could read the user's keys and logins, and it is confirmed", "unconfined-run", false}
	}
	for _, a := range args {
		for _, p := range pathOperands(a) {
			if m.unconfinedOutside(p, dir) {
				return m.unconfinedRead(d.Reason, p, dir)
			}
		}
	}
	return d
}

// unconfinedRead is the question about a command that reaches p while nothing confines it.
func (m Mode) unconfinedRead(reason, p, dir string) Decision {
	return Decision{Ask, fmt.Sprintf("%s; it reaches %q, which is outside the directory this task works "+
		"in (%s) or among the user's keys, and nothing on this platform confines what it reads, so it "+
		"is confirmed", reason, p, dir), "unconfined-read", false}
}

// pathOperand is the path a word may name: the word itself, or the value of an option written
// with it (`--output=x`, `-Path:x`). An option without a value names no path.
func pathOperand(word string) (string, bool) {
	w := unquote(word)
	if strings.HasPrefix(w, "-") {
		i := strings.IndexAny(w, "=:")
		if i < 0 {
			return "", false
		}
		w = w[i+1:]
	}
	return w, w != ""
}

// pathOperands are the paths a word may name: pathOperand's, and for a short option written
// with its value glued on (`-f../../.ssh/id_rsa`, `-f~/.ssh/id_rsa`) the value after the letter,
// which pathOperand cannot see because the word has no `=` or `:`.
func pathOperands(word string) []string {
	var paths []string
	if p, ok := pathOperand(word); ok {
		paths = append(paths, p)
	}
	if w := unquote(word); len(w) > 2 && w[0] == '-' && w[1] != '-' {
		paths = append(paths, w[2:])
	}
	return paths
}

// unconfinedOutside reports whether p, a path a command was handed, is outside dir or among the
// user's keys. A URL is not a path: what it reaches is judged by the program that requests it.
func (m Mode) unconfinedOutside(p, dir string) bool {
	if strings.Contains(p, "://") || isHarmlessDevice(p) {
		return false
	}
	if m.FullDisk {
		// The whole disk is the work: only the user's keys stay a question.
		return protect.Secret(p)
	}
	if m.PowerShell && windowsPath(p) {
		return true
	}
	return firstOutside([]string{p}, dir) != "" || protect.Secret(p)
}
