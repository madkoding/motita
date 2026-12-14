package policy

import (
	"regexp"
	"slices"
	"strings"
)

// repeatable are the rules whose question, answered yes for one exact line, need not be asked
// again for that same line in the same session: the line runs code of the project or reads where
// the sandbox would have hidden it, and running it again does nothing the first yes did not
// already allow. What reaches outside (a push, a download, a post), writes outside the workspace,
// or is a program nobody classified is asked every time: running it twice is a second effect.
var repeatable = map[string]bool{
	"unconfined-run": true, "unconfined-read": true, "shell": true, "writer-unclassified": true,
}

// Repeatable says a yes to a line asked about under rule may answer the same exact line again
// later in the session.
func Repeatable(rule string) bool { return repeatable[rule] }

// namedScripts are the tools whose verb is followed by the name of what it runs: `npm run build`
// runs the build script, which `npm run lint` does not.
var namedScripts = map[string]bool{
	"npm": true, "pnpm": true, "yarn": true, "bun": true, "uv": true, "poetry": true, "deno": true,
	"go": true, "cargo": true,
}

// plainLine is a line of plain words: no quoting, expansion, redirection or chaining, so its
// words are exactly what runs.
var plainLine = regexp.MustCompile(`^[\w./+=:@,%-]+(?: [\w./+=:@,%-]+)*$`)

// RepeatKey is what a yes to a line under rule is remembered by for the rest of the session.
//
// For a local tool that runs where nothing confines it (`cargo test`, `npm run build`, `python3
// -m pytest`), the yes is to the tool and what it runs (`cargo test`, `npm run build`, `python3
// -m pytest`), so `cargo test -p core` later is not asked again: it runs the same project code the
// first yes allowed. Any other line, and any line that is not plain words, names a path outside
// the workspace or passes options before its verb, is remembered as written.
func RepeatKey(rule, line string) string {
	exact := rule + "\x00" + line
	if rule != "unconfined-run" || !plainLine.MatchString(line) {
		return exact
	}
	words := strings.Fields(line)
	tool := words[0]
	if len(words) > 2 && pythons[tool] && words[1] == "-m" {
		words = append([]string{tool + " -m"}, words[2:]...)
	}
	if !localTools[tool] || len(words) < 2 || strings.HasPrefix(words[1], "-") {
		return exact
	}
	for _, w := range words[1:] {
		if strings.HasPrefix(w, "/") || slices.Contains(strings.Split(w, "/"), "..") ||
			(len(w) > 1 && w[1] == ':' && strings.ContainsAny(w[:1], "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz")) {
			return exact
		}
	}
	n := 2
	if namedScripts[tool] && (words[1] == "run" || words[1] == "run-script") {
		if len(words) < 3 || strings.HasPrefix(words[2], "-") {
			return exact
		}
		n = 3
	}
	return rule + "\x00" + strings.Join(words[:n], " ")
}
