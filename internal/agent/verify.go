package agent

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// THE CHECKS THE RUN RAN ITSELF, and whether it is allowed to walk away from one that failed.
//
// Reported from a real session: a run added an endpoint and its screen, ran the server's tests,
// saw 22 of 45 fail, decided the failures were "pre-existing" without comparing, never tested the
// endpoint it had written, and claimed done. Every check in that run was piped into `| tail`, so
// the exit status the loop saw was tail's; and the anchor, which only runs what the project
// declares, was green. Nothing in the loop knew a check had failed and stayed failed.
//
// A failing check is information, not a stopping point. This file lets the loop know which checks
// the run executed, which of them last failed, and so ask - before a claim of done is taken to the
// anchor - what the run did about it.

const (
	// maxVerifyChallenges bounds how many times a claim of done is sent back over a failed check
	// in one run. A run that really cannot fix one (a service that is not here) still ends: the
	// fourth claim goes through, and what was left unproven is in the final report.
	maxVerifyChallenges = 4
	// verifyTailChars is how much of a failing check's output is handed back to the model.
	verifyTailChars = 1500
)

// verifyPhrases are the commands that CHECK something, whatever the project: a test runner, a
// linter, a type checker, a build. They are matched on the start of one shell segment, after the
// wrappers (`npx`, `pnpm exec`, `time`, `VAR=x`) are removed.
var verifyPhrases = []*regexp.Regexp{
	regexp.MustCompile(`^(npm|yarn|pnpm|bun)( run| run-script)? (test|lint|typecheck|type-check|check|build|e2e|` +
		`verify)(:\S+)?\b`),
	regexp.MustCompile(`^(vitest|jest|mocha|ava|tap|playwright test|cypress run|tsc|eslint|biome (check|lint|ci)|` +
		`prettier (--check|-c)|svelte-check|vue-tsc|next (build|lint)|vite build|nuxt (build|typecheck)|` +
		`ng (test|lint|build)|stylelint|knip)\b`),
	regexp.MustCompile(`^(go (test|vet|build)|cargo (test|check|clippy|build|nextest)|dotnet (test|build)|` +
		`deno (test|lint|check)|mvn (-\S+ )*(test|verify|package)|(\./)?gradlew? (test|check|build)|ctest|` +
		`zig (build|test))\b`),
	regexp.MustCompile(`^(pytest|py\.test|tox|nox|mypy|ruff( check)?|flake8|pylint|pyright|black --check|` +
		`python3? -m (pytest|unittest|mypy|ruff)|uv run (pytest|mypy|ruff)|poetry run (pytest|mypy|ruff))\b`),
	regexp.MustCompile(`^(make|gmake|ninja|cmake --build) ?(test|tests|check|lint|build|verify|ci|all)?\b`),
	regexp.MustCompile(`^(node|bun|deno) --test\b`),
	regexp.MustCompile(`^(bundle exec )?(rspec|rake (test|spec))\b`),
	regexp.MustCompile(`^(php )?(\./)?(phpunit|pest|artisan test|vendor/bin/(phpunit|pest|phpstan|pint))\b|` +
		`^composer (run(-script)? )?(test|check|lint|analy[sz]e)\b`),
	regexp.MustCompile(`^(sh|bash) \S*(test|check|verify|lint)\S*\.sh\b`),
}

// verifyWrappers are dropped from the front of a segment to reach the command itself.
var verifyWrappers = regexp.MustCompile(`^((npx|pnpm exec|pnpm dlx|yarn dlx|bunx|time|env|nice|` +
	`timeout \d+\S*)( --no-install| -y| --yes)? +|[A-Za-z_][A-Za-z0-9_]*=\S* +)+`)

// verifyFailure is what a failing check prints, in the runners that print one. It is read from the
// OUTPUT because the exit status cannot be trusted: a check piped into `tail` exits with tail's
// status. It asks for a NON-ZERO count, so "0 failed" and "Found 0 errors" do not match.
var verifyFailure = regexp.MustCompile(`(?im)(^\s*(not ok\b|FAIL\b|FAILED\b|✗|✖|×)|^--- FAIL|` +
	`\b[1-9]\d*\s+(failed|failing|errors?)\b|#\s*fail\s+[1-9]|npm ERR!|error TS\d+|` +
	`Test Files\s+.*\b[1-9]\d*\s+failed|^panic:|Traceback \(most recent call last\)|AssertionError|` +
	`Assertion failed|^E\s{2,}|Cannot find module|command not found|^\S+: \d+: \S+: not found)`)

// verifRecord is the last run of one check.
type verifRecord struct {
	command string
	round   int
	failed  bool
	// masked is set when the output says it failed but the exit status says it did not: the status
	// was a pipe's, not the check's.
	masked bool
	exit   int
	tail   string
	// scope is the check this record is the last run of (see checkScope).
	scope checkScope
}

// checkScope is one check a command line runs and how much of the project it covers: the
// directory, the check's own words, the targets it names (packages, paths, `file::test`) and the
// filters that narrow it (`-run`, `-k`, `-t`, ...).
type checkScope struct {
	base    string // "dir|phrase"
	goStyle bool   // `go ...`: no target means the current package, not the whole project
	targets []string
	filters []string
}

// key is the scope as the map key of its record.
func (c checkScope) key() string {
	return c.base + "|" + strings.Join(c.targets, " ") + "|" + strings.Join(c.filters, " ")
}

// verificationKeys returns one key per check a command line runs: the directory it runs in, the
// check's own words and its scope (`server|npm test||`). A line that checks nothing returns
// nothing. The directory is part of the key because `cd server && npm test` and `npm test` are two
// checks, and a pass of one must not close the failure of the other.
func verificationKeys(command string) []string {
	var keys []string
	for _, sc := range verificationScopes(command) {
		keys = append(keys, sc.key())
	}
	return keys
}

// verificationScopes returns the checks a command line runs, once each.
func verificationScopes(command string) []checkScope {
	var out []checkScope
	cwd := ""
	seen := map[string]bool{}
	for _, seg := range splitSegments(command) {
		seg = strings.TrimSpace(strings.Trim(strings.TrimSpace(seg), "()"))
		if seg == "" {
			continue
		}
		if rest, ok := strings.CutPrefix(seg, "cd "); ok {
			cwd = strings.Trim(strings.TrimSpace(rest), `'"`)
			continue
		}
		check, args, ok := matchedCheck(seg)
		if !ok {
			continue
		}
		sc := checkScope{base: cwd + "|" + check, goStyle: strings.HasPrefix(check, "go ")}
		sc.targets, sc.filters = scopeOf(args)
		if k := sc.key(); !seen[k] {
			seen[k] = true
			out = append(out, sc)
		}
	}
	return out
}

// matchedCheck is the check one segment runs, in its own words, what follows those words, and
// whether it runs one.
func matchedCheck(seg string) (check, args string, ok bool) {
	seg = strings.ToLower(seg)
	seg = verifyWrappers.ReplaceAllString(seg, "")
	for _, re := range verifyPhrases {
		if m := re.FindString(seg); m != "" {
			return withoutRunWords(m), seg[len(m):], true
		}
	}
	return "", "", false
}

// scopeFilters are the flags whose value narrows a run to some of its tests.
var scopeFilters = map[string]bool{
	"-run": true, "-skip": true, "-k": true, "-m": true, "-t": true, "--testnamepattern": true,
	"--test-name-pattern": true, "--grep": true, "-g": true, "--filter": true, "--test": true,
	"--testpathpattern": true, "-bench": true,
}

// scopeValueFlags are flags that take a value which neither targets nor filters anything.
var scopeValueFlags = map[string]bool{
	"-timeout": true, "-count": true, "-p": true, "-parallel": true, "-coverprofile": true, "-covermode": true,
	"-coverpkg": true, "-tags": true, "-o": true, "-cpu": true, "-exec": true, "-shuffle": true,
	"--reporter": true, "--config": true, "-c": true, "--maxfail": true, "-n": true, "--workers": true,
	"--max-workers": true, "--maxworkers": true, "-j": true, "--jobs": true, "--features": true,
	"--project": true, "--profile": true, "--manifest-path": true,
}

// scopeNoise are positional words and redirections that say nothing about the scope: a count or a
// duration given to a flag, and the `run` mode word of vitest.
var scopeNoise = regexp.MustCompile(`^(\d+[a-z]*|run|--)$`)

// scopeRedirect is a shell redirection; alone it takes the next word as its file.
var scopeRedirect = regexp.MustCompile(`^\d*(>>?|<|&>)(&\d+)?`)

// scopeOf reads the targets and filters out of the words after a check, both sorted.
func scopeOf(args string) (targets, filters []string) {
	words := strings.Fields(args)
	for i := 0; i < len(words); i++ {
		w := strings.Trim(words[i], `'"`)
		name, value, hasValue := strings.Cut(w, "=")
		switch {
		case scopeRedirect.MatchString(w):
			if scopeRedirect.FindString(w) == w {
				i++
			}
		case scopeFilters[name] && hasValue:
			filters = append(filters, name+"="+strings.Trim(value, `'"`))
		case scopeFilters[w] && i+1 < len(words):
			i++
			filters = append(filters, w+"="+strings.Trim(words[i], `'"`))
		case scopeValueFlags[w]:
			i++
		case strings.HasPrefix(w, "-") || scopeNoise.MatchString(w):
		default:
			targets = append(targets, w)
		}
	}
	sort.Strings(targets)
	sort.Strings(filters)
	return targets, filters
}

// covers reports whether a pass of c proves at least what a run of f proved: the same check in
// the same directory, with no filter or the same filters, and targets that include f's.
func (c checkScope) covers(f checkScope) bool {
	if c.base != f.base {
		return false
	}
	if len(c.filters) > 0 && strings.Join(c.filters, " ") != strings.Join(f.filters, " ") {
		return false
	}
	for _, ft := range f.normTargets() {
		if !c.coversTarget(ft) {
			return false
		}
	}
	return true
}

// normTargets are the targets without `./` and trailing slashes. No target is the current package
// for `go` and the whole suite for every other runner, which is written `...`.
func (c checkScope) normTargets() []string {
	if len(c.targets) == 0 {
		if c.goStyle {
			return []string{"."}
		}
		return []string{"..."}
	}
	out := make([]string, 0, len(c.targets))
	for _, t := range c.targets {
		t = strings.TrimRight(strings.TrimPrefix(t, "./"), "/")
		if t == "" {
			t = "."
		}
		out = append(out, t)
	}
	return out
}

// coversTarget reports whether one of c's targets includes the target ft.
func (c checkScope) coversTarget(ft string) bool {
	for _, ct := range c.normTargets() {
		if targetCovers(ct, ft, c.goStyle) {
			return true
		}
	}
	return false
}

// targetCovers reports whether running target ct also runs ft. `...` is everything; `x/...` is x
// and all below it; for any runner but `go` a path also covers the paths and `::` tests under it.
func targetCovers(ct, ft string, goStyle bool) bool {
	if ct == ft || ct == "..." {
		return true
	}
	root, recursive := strings.CutSuffix(ct, "/...")
	if !recursive && goStyle {
		return false
	}
	ft = strings.TrimSuffix(ft, "/...")
	return ft == root || strings.HasPrefix(ft, root+"/") || strings.HasPrefix(ft, root+"::")
}

// withoutRunWords drops the script-runner words: `npm run lint` and `npm lint` are the same
// check. They are dropped only as a whole word, so `run-tests.sh` keeps its name.
func withoutRunWords(m string) string {
	words := strings.Fields(m)
	kept := words[:0]
	for _, w := range words {
		if w != "run" && w != "run-script" {
			kept = append(kept, w)
		}
	}
	return strings.Join(kept, " ")
}

// splitSegments cuts a command line at the separators of the shell: `&&`, `||`, `;`, `|` and
// newlines - but only where the shell itself would. A separator inside single or double quotes is
// part of a word, and the body of a heredoc is data, not commands.
//
// Quotes used to be ignored, on the theory that a separator inside a quoted word only yields a
// segment that matches no check. Reported from a real session: the search
// `grep -n '"test\|vitest\|testing-library' web/package.json` was cut at the `|` of the pattern,
// the piece `vitest\` matched the vitest runner, and grep's exit 1 (no match) was recorded as a
// FAILING vitest check. No vitest run ever closed it (they ran from another directory), and three
// claims of done were sent back over a check that had never run. A heredoc that writes a Makefile
// or a README has the same shape: its `make test` line is text being written, not a test that ran.
func splitSegments(command string) []string {
	sp := &segmentSplitter{s: command}
	for ; sp.i < len(command); sp.i++ {
		sp.step()
	}
	sp.cut()
	return sp.segs
}

// segmentSplitter is one pass of splitSegments over a command line.
type segmentSplitter struct {
	s        string
	i        int
	segs     []string
	cur      strings.Builder
	heredocs []string // terminators of the heredocs opened on the current line
}

// cut ends the current segment.
func (sp *segmentSplitter) cut() {
	sp.segs = append(sp.segs, sp.cur.String())
	sp.cur.Reset()
}

// step reads the byte at sp.i, and whatever that byte starts.
func (sp *segmentSplitter) step() {
	s, i := sp.s, sp.i
	ch := s[i]
	switch {
	case ch == '\'':
		sp.singleQuoted()
	case ch == '"':
		sp.doubleQuoted()
	case ch == '\\' && i+1 < len(s):
		sp.cur.WriteString(s[i : i+2])
		sp.i++
	case strings.HasPrefix(s[i:], "<<<"):
		// A here-string: its word is on the same line, and no body follows.
		sp.cur.WriteString("<<<")
		sp.i += 2
	case strings.HasPrefix(s[i:], "<<"):
		sp.heredocStart()
	case ch == '\n':
		sp.cut()
		sp.skipHeredocBodies()
	case ch == ';':
		sp.cut()
	case ch == '&' && i+1 < len(s) && s[i+1] == '&':
		sp.cut()
		sp.i++
	case ch == '|':
		sp.cut()
		if i+1 < len(s) && s[i+1] == '|' {
			sp.i++
		}
	default:
		sp.cur.WriteByte(ch)
	}
}

// singleQuoted reads a single-quoted word. Nothing is special inside single quotes, not even a
// backslash. An unclosed quote runs to the end of the line, which is what the shell would complain
// about anyway.
func (sp *segmentSplitter) singleQuoted() {
	s, i := sp.s, sp.i
	end := strings.IndexByte(s[i+1:], '\'')
	if end < 0 {
		sp.cur.WriteString(s[i:])
		sp.i = len(s)
		return
	}
	sp.cur.WriteString(s[i : i+end+2])
	sp.i += end + 1
}

// doubleQuoted reads a double-quoted word, where a backslash escapes the next byte.
func (sp *segmentSplitter) doubleQuoted() {
	s, i := sp.s, sp.i
	j := i + 1
	for ; j < len(s) && s[j] != '"'; j++ {
		if s[j] == '\\' {
			j++
		}
	}
	if j >= len(s) {
		sp.cur.WriteString(s[i:])
		sp.i = len(s)
		return
	}
	sp.cur.WriteString(s[i : j+1])
	sp.i = j
}

// heredocStart reads `<<` and the word after it.
func (sp *segmentSplitter) heredocStart() {
	s, i := sp.s, sp.i
	word, n := heredocWord(s[i+2:])
	// A number is a shift in arithmetic (`$((1 << 2))`), not the start of a heredoc.
	if strings.Trim(word, "0123456789") != "" {
		sp.heredocs = append(sp.heredocs, word)
	}
	sp.cur.WriteString(s[i : i+2+n])
	sp.i += 1 + n
}

// skipHeredocBodies skips the lines after a heredoc's opening line, up to its terminator: they
// are its body.
func (sp *segmentSplitter) skipHeredocBodies() {
	for _, word := range sp.heredocs {
		sp.skipBody(word)
	}
	sp.heredocs = nil
}

// skipBody skips the lines of one heredoc body, up to and including its terminator.
func (sp *segmentSplitter) skipBody(word string) {
	s := sp.s
	for sp.i+1 < len(s) {
		end := strings.IndexByte(s[sp.i+1:], '\n')
		line := s[sp.i+1:]
		if end >= 0 {
			line = s[sp.i+1 : sp.i+1+end]
		}
		sp.i += len(line) + 1
		if strings.TrimLeft(line, "\t") == word {
			break
		}
	}
}

// heredocWord reads the terminator of a heredoc from what follows `<<`: an optional `-`, blanks,
// then the word, bare or quoted. It returns the word without its quotes and how many bytes it used.
func heredocWord(s string) (string, int) {
	n := 0
	if n < len(s) && s[n] == '-' {
		n++
	}
	for n < len(s) && (s[n] == ' ' || s[n] == '\t') {
		n++
	}
	if n < len(s) && (s[n] == '\'' || s[n] == '"') {
		q := s[n]
		end := strings.IndexByte(s[n+1:], q)
		if end < 0 {
			return "", n
		}
		return s[n+1 : n+1+end], n + end + 2
	}
	start := n
	for n < len(s) && !strings.ContainsRune(" \t\n;&|<>()", rune(s[n])) {
		n++
	}
	return s[start:n], n
}

// checkFailed decides whether one execution of a check failed: a non-zero status, a run that could
// not start, or an output that reports a failure. The last is what sees through `| tail`.
func checkFailed(exit int, runErr error, output string) (failed, masked bool) {
	if exit != 0 || runErr != nil {
		return true, false
	}
	if verifyFailure.MatchString(output) {
		return true, true
	}
	return false, false
}

// noteVerification records one execution. A later run of the same check replaces the earlier one,
// so a pass closes a failure and a new failure reopens it. A pass also closes the failures of the
// checks it covers (the same check over a scope no wider), and never those of a wider one: `go
// test -run TestFoo` passing says nothing about the `go test ./...` that failed before it.
func (m *workMemory) noteVerification(command string, round, exit int, runErr error, output string) {
	m.noteInstall(command, round, exit, runErr, output)
	scopes := verificationScopes(command)
	if len(scopes) == 0 {
		return
	}
	failed, masked := checkFailed(exit, runErr, output)
	if m.verif == nil {
		m.verif = map[string]verifRecord{}
	}
	tail := strings.TrimSpace(output)
	if len(tail) > verifyTailChars {
		tail = "..." + tail[len(tail)-verifyTailChars:]
	}
	for _, sc := range scopes {
		if !failed {
			m.closeCovered(sc)
		}
		m.verif[sc.key()] = verifRecord{command: command, round: round, failed: failed, masked: masked, exit: exit,
			tail: tail, scope: sc}
	}
}

// closeCovered forgets the failures that a pass of sc proves fixed.
func (m *workMemory) closeCovered(sc checkScope) {
	for k, r := range m.verif {
		if r.failed && sc.covers(r.scope) {
			delete(m.verif, k)
		}
	}
}

// openFailures are the checks whose LAST run failed, oldest first, one record per command.
func (m *workMemory) openFailures() []verifRecord {
	var out []verifRecord
	seen := map[string]bool{}
	keys := make([]string, 0, len(m.verif))
	for k := range m.verif {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		ri, rj := m.verif[keys[i]].round, m.verif[keys[j]].round
		return ri < rj || (ri == rj && keys[i] < keys[j])
	})
	for _, k := range keys {
		r := m.verif[k]
		if r.failed && !seen[r.command] {
			seen[r.command] = true
			out = append(out, r)
		}
	}
	return out
}

// checkRecords are the last runs of the checks, oldest first, one record per command and round.
func (m *workMemory) checkRecords() []verifRecord {
	var out []verifRecord
	seen := map[string]bool{}
	for _, r := range m.verif {
		k := fmt.Sprintf("%d\x00%s", r.round, r.command)
		if !seen[k] {
			seen[k] = true
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].round < out[j].round || (out[i].round == out[j].round && out[i].command < out[j].command)
	})
	return out
}

// failedInRound are the checks that failed in this very round, for the note the model reads next.
func (m *workMemory) failedInRound(round int) []verifRecord {
	var out []verifRecord
	for _, r := range m.openFailures() {
		if r.round == round {
			out = append(out, r)
		}
	}
	return out
}

// maskedHint tells the model its exit status was not the check's, and how to get one that is.
const maskedHint = "Its exit status was the PIPE's, not the check's (`| tail` and `| head` report their own). " +
	"Run it as `CMD > /tmp/check.out 2>&1; echo \"exit=$?\"; tail -40 /tmp/check.out` to see both."

// failedCheckNote is appended to a round in which a check failed and the run is going on: it says
// what the failure means and what to do, so the next round starts from the failure and not from a
// new idea.
func failedCheckNote(failed []verifRecord) string {
	var b strings.Builder
	for _, r := range failed {
		fmt.Fprintf(&b, "\n!! A CHECK FAILED: `%s`.", collapse(truncate(r.command, 160)))
		if r.masked {
			b.WriteString(" " + maskedHint)
		}
	}
	b.WriteString("\nA failing check is information, not a stopping point. Read the failure above, find its cause " +
		"(your change, or the environment) and fix it, then run the same check again. Do not move on to something " +
		"else, and do not call a failure \"pre-existing\" until you have run the same check WITHOUT your change and " +
		"compared the counts.")
	return b.String()
}

// unresolvedCheckChallenge is what a claim of done is answered with while a check the run itself
// ran is still failing. It is firmer the second time, and never charges the anchor or max_retries.
func unresolvedCheckChallenge(open []verifRecord, attempt int) string {
	var b strings.Builder
	if attempt == 1 {
		b.WriteString("You reported \"done\": true, but a check you ran yourself is STILL FAILING " +
			"and no later run of it passed:\n")
	} else {
		b.WriteString("You reported \"done\": true AGAIN, and the same kind of check is still failing " +
			"with nothing shown about it:\n")
	}
	b.WriteString(openCheckList(open))
	b.WriteString(blockedNote(blockedOf(open)))
	b.WriteString("\nDo ONE of these in this round, then claim done again:\n" +
		"1. FIX it: read the failure, change what it names, run the check again until it passes.\n" +
		"2. PROVE it is not yours: run the SAME check with your change set aside (git stash, or a clean `git worktree` " +
		"of HEAD) and put both failure counts in \"notes\". Then verify YOUR change by a way the broken part cannot " +
		"affect (a test that does not need it, a direct call of the function or endpoint you wrote) and run that.\n" +
		"3. CHANGE the way you check. If this way fails for reasons unrelated to your code, find another way to the same " +
		"proof (a smaller test, an in-memory fake, a script that calls the code). Only after two different ways have " +
		"failed, say in \"notes\" exactly what is unproven and why.\n" +
		"\"It was already failing\" is a claim to demonstrate, not to assume.")
	return b.String()
}

// openCheckList is one entry per failing check: the command, how it ended and the end of its output.
func openCheckList(open []verifRecord) string {
	var b strings.Builder
	for _, r := range open {
		fmt.Fprintf(&b, "- `%s` (round %d, exit %d)", collapse(truncate(r.command, 200)), r.round, r.exit)
		if r.masked {
			b.WriteString(" - " + maskedHint)
		}
		b.WriteString("\n  last output:\n" + indentLines(truncate(r.tail, verifyTailChars), "    ") + "\n")
	}
	return b.String()
}

// unproven is what a verdict's reason adds about the run's own checks: the one that could not run,
// or the one that still fails.
func (m *workMemory) unproven() string {
	if blocked := m.blockedChecks(); len(blocked) > 0 {
		return "; NOT VALIDATED: `" + collapse(truncate(blocked[0].command, 80)) + "` could not run (" +
			blockedCause(blocked[0]) + ")"
	}
	if open := m.openFailures(); len(open) > 0 {
		return "; STILL FAILING: `" + collapse(truncate(open[0].command, 80)) + "`"
	}
	return ""
}

// indentLines prefixes every line of s.
func indentLines(s, prefix string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = prefix + l
	}
	return strings.Join(lines, "\n")
}
