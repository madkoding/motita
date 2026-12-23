package readonly

import (
	"fmt"
	"path/filepath"
	"strings"
)

// Kind is what a command does, as far as a name and its arguments can tell.
//
// It exists because two policies need the same knowledge and must not disagree. The
// read-only policy of plan mode asks "may this run at all?" and refuses everything that
// is not a reader. The wider policy of a mode where writing is the point asks "may this
// run silently, must the user be asked, or is it beyond asking?" — and it needs to know
// whether the command reads or writes to answer that. One table, one decision order, so
// a program added to the reader list does not become a writer in the other package.
type Kind int

const (
	// KindReader only observes. Running it changes nothing, anywhere, ever.
	KindReader Kind = iota
	// KindWriter changes something: a file, the index, the system. It may still be
	// ordinary work — where it writes is what decides that — but it is not a reader.
	KindWriter
	// KindShell is an interpreter that can do anything. A line handed to it cannot be
	// classified by looking at it, because the line is data until the shell interprets it.
	KindShell
	// KindUnknown is a program nobody has classified. It is NOT a reader: the default is
	// refusal, and a caller that prefers to ask instead of refuse can do that explicitly.
	KindUnknown
	// KindMissing is the empty command: there is nothing to run, which is a different
	// answer from "not on the list" and deserves a different message.
	KindMissing
)

// Classify reports what a command does, and why.
//
// command is the program as written (`grep` or `/usr/bin/grep`), args are its arguments.
// The returned reason is written for a person to read and, when the caller is relaying it
// to a model, to act on.
func Classify(command string, args []string) (Kind, string) {
	// A wrapper is judged by the program it runs: `env curl …` is `curl …`. A wrapper whose
	// options hide what runs cannot be judged at all, and is not the reader its name is.
	command, args, why := Unwrap(command, args)
	if why != "" {
		return KindUnknown, why
	}
	trimmed := strings.TrimSpace(command)
	// `. file` is `source file`; a `.` with nothing after it runs nothing.
	if trimmed == "" || trimmed == "." && len(args) == 0 || trimmed == "/" {
		return KindMissing, "there is no command to run"
	}
	name := strings.ToLower(filepath.Base(trimmed))

	// A shell is the biggest loophole there is: `sh -c 'rm -rf /'` would defeat any policy
	// that only looks at the program name, and deciding what a shell line does means
	// parsing shell. Classified as its own kind so each caller can answer it its own way.
	if isShell(name) {
		return KindShell, fmt.Sprintf("%q is a shell: a line can do anything, so it cannot be checked", name)
	}

	// Writing programs, refused by name even when an argument would make them read.
	// `git commit` is a writer whatever else it says, and one policy is easier to keep
	// honest than a table of exceptions.
	if _, bad := writers[name]; bad {
		return KindWriter, ""
	}

	// Commands whose arguments decide: the writing form is named explicitly. This runs
	// BEFORE the reader list, and that order is the whole point of the table: `sed` and
	// `sort` read with one argument list and write with another, so the name alone
	// cannot answer. A reader whose writing form were checked after the reader list was
	// found would be allowed to write in silence, which is the one failure this package
	// cannot have — see the note on KindReader.
	if rule, ok := argumentRules[name]; ok {
		if reason, bad := rule(args); bad {
			return KindWriter, reason
		}
	}

	if _, ok := readers[name]; ok {
		return KindReader, fmt.Sprintf("%q only reads", name)
	}

	return KindUnknown, fmt.Sprintf("%q is not on the list of known programs", name)
}
