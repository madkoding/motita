package agent

import (
	"fmt"
	"strings"
)

// workLog is what every round of a run printed, kept as the synthesis reads it: its first and
// last roundOutputChars bytes and its length. A long run of verbose commands used to hold every
// byte for the whole task, and the synthesis read only 16 KiB of it.
//
// Beside it the log keeps the EVIDENCE of the run: every write and edit with its result, and the
// same log without the output of its reads. Measured: in a 39 KB log of three `cat`, a write_file,
// an edit_file and `go test`, the middle cut dropped the writes, the criteria audit marked them
// "not met" and sent the run back, and the synthesis never named what had changed.
type workLog struct {
	head, tail []byte
	n          int
	// writes are the writes and edits of the run, one line each with its result, oldest first.
	writes []string
	// quiet is the tail of the log with the output of every read left out, and quietN its length.
	quiet  []byte
	quietN int
}

// Write adds p to the log; the tail is cut back to roundOutputChars when it doubles that.
func (l *workLog) Write(p []byte) (int, error) {
	l.n += len(p)
	l.head = append(l.head, p[:min(len(p), roundOutputChars-len(l.head))]...)
	l.tail = append(l.tail, p...)
	if len(l.tail) > 2*roundOutputChars {
		l.tail = append([]byte(nil), l.tail[len(l.tail)-roundOutputChars:]...)
	}
	return len(p), nil
}

// text is the log with extra after it, cut in its middle to roundOutputChars: the same text as
// truncateMiddle of the whole log and extra.
func (l *workLog) text(extra string) string {
	if l.n == len(l.tail) {
		return truncateMiddle(string(l.tail)+extra, roundOutputChars)
	}
	return cutMiddle(string(l.head), string(l.tail)+extra, l.n+len(extra), roundOutputChars)
}

// readLeftOut stands for the output of a read in the evidence.
const readLeftOut = "[output of a read left out]\n"

// noteRound adds one round to the log: what its actions printed (out) and the reports of the
// background agents that finished during it.
func (l *workLog) noteRound(round int, actions []Command, out, reports string) {
	if strings.TrimSpace(out+reports) == "" {
		return
	}
	fmt.Fprintf(l, "## Round %d\n%s\n", round, out+reports)
	var q strings.Builder
	fmt.Fprintf(&q, "## Round %d\n", round)
	for _, b := range actionBlocks(actions, out) {
		if b.action == nil {
			q.WriteString(b.text)
			continue
		}
		header, body, _ := strings.Cut(b.text, "\n")
		if isRead(*b.action) {
			q.WriteString(header + "\n" + readLeftOut)
			continue
		}
		q.WriteString(b.text)
		if writeEvidence(*b.action) {
			l.writes = append(l.writes, fmt.Sprintf("round %d: %s -> %s", round,
				truncate(collapse(header), 160), resultLine(body)))
		}
	}
	q.WriteString(reports + "\n")
	l.addQuiet(q.String())
}

// addQuiet adds s to the quiet log, cut back like the tail of the whole one.
func (l *workLog) addQuiet(s string) {
	l.quietN += len(s)
	l.quiet = append(l.quiet, s...)
	if len(l.quiet) > 2*roundOutputChars {
		l.quiet = append([]byte(nil), l.quiet[len(l.quiet)-roundOutputChars:]...)
	}
}

// actionBlock is the part of a round's output one action printed. action is nil for text that
// belongs to no action the round named.
type actionBlock struct {
	action *Command
	text   string
}

// actionBlocks cuts a round's output at the line each action starts its output with: `$ command`
// for a shell command and `[kind] description` for the others. An action whose line is not found
// (it printed nothing of its own) has no block.
func actionBlocks(actions []Command, out string) []actionBlock {
	var blocks []actionBlock
	var last *Command
	start, from := 0, 0
	for i := range actions {
		at := strings.Index(out[from:], actionHeader(actions[i]))
		if at < 0 {
			continue
		}
		at += from
		if at > start {
			blocks = append(blocks, actionBlock{action: last, text: out[start:at]})
		}
		last, start, from = &actions[i], at, at+1
	}
	if start < len(out) {
		blocks = append(blocks, actionBlock{action: last, text: out[start:]})
	}
	return blocks
}

// actionHeader is the line an action's output starts with in the round's output.
func actionHeader(c Command) string {
	kind := strings.ToLower(strings.TrimSpace(c.Kind))
	if kind == "" || kind == "command" {
		return "$ " + c.Command + "\n"
	}
	return "[" + kind + "] " + c.Description + "\n"
}

// writeEvidence reports whether an action is a write or an edit the evidence lists: a file action,
// or a shell command that may write and checks nothing (a check is listed with the checks).
func writeEvidence(c Command) bool {
	switch strings.ToLower(strings.TrimSpace(c.Kind)) {
	case "write_file", "edit_file":
		return true
	}
	return isWrite(c) && len(verificationKeys(c.Command)) == 0
}

// resultLine is the end of what an action printed, on one line: its result and exit status.
func resultLine(body string) string {
	lines := strings.Split(strings.TrimSpace(body), "\n")
	if len(lines) > 2 {
		lines = lines[len(lines)-2:]
	}
	if r := collapse(strings.Join(lines, " / ")); r != "" {
		return truncate(r, 240)
	}
	return "(no output)"
}

// Budgets of the evidence, in bytes. What is left of roundOutputChars goes to the log's tail.
const (
	evidenceWritesChars = 4 << 10
	evidenceChecksChars = 4 << 10
	evidenceDiffChars   = 2 << 10
	evidenceTailMin     = 2 << 10
	evidencePassTail    = 300
	evidenceFailTail    = 800
)

// evidence is what the criteria audit and the synthesis read: the writes with their results, the
// last run of every check, what changed since the task began (diffStat) and the tail of the log
// without the output of its reads, then extra. A run that wrote nothing has nothing but its reads
// to show (an investigation, a question), so it gets the log as it was, cut in its middle.
func (l *workLog) evidence(checks []verifRecord, diffStat, extra string) string {
	diffStat = strings.TrimSpace(diffStat)
	if len(l.writes) == 0 && diffStat == "" {
		return l.text(extra)
	}
	var b strings.Builder
	b.WriteString("## Files written or edited (oldest first)\n" + lastLines(l.writes, evidenceWritesChars))
	if len(checks) > 0 {
		b.WriteString("\n## Checks the run ran (last run of each)\n" + checkLines(checks))
	}
	if diffStat != "" {
		b.WriteString("\n## Changed since the task began (git diff --stat)\n" +
			truncateMiddle(diffStat, evidenceDiffChars) + "\n")
	}
	room := max(roundOutputChars-b.Len()-len(extra), evidenceTailMin)
	b.WriteString("\n## The end of the work log (read outputs left out)\n" + l.quietTail(room) + extra)
	return b.String()
}

// lastLines joins the newest lines that fit in max bytes, saying how many older ones were left out.
func lastLines(lines []string, max int) string {
	used, first := 0, len(lines)
	for first > 0 && used+len(lines[first-1])+3 <= max {
		first--
		used += len(lines[first]) + 3
	}
	var b strings.Builder
	if first > 0 {
		fmt.Fprintf(&b, "[%d earlier left out]\n", first)
	}
	for _, s := range lines[first:] {
		b.WriteString("- " + s + "\n")
	}
	return b.String()
}

// checkLines lists the checks, one entry per command and round, with the tail of their output.
func checkLines(checks []verifRecord) string {
	lines := make([]string, 0, len(checks))
	for _, c := range checks {
		verdict, tail := "passed", truncateTail(c.tail, evidencePassTail)
		if c.failed {
			verdict, tail = "FAILED", truncateTail(c.tail, evidenceFailTail)
		}
		lines = append(lines, fmt.Sprintf("`%s` (round %d): %s, exit %d\n%s", collapse(truncate(c.command, 200)),
			c.round, verdict, c.exit, indentLines(tail, "    ")))
	}
	return lastLines(lines, evidenceChecksChars)
}

// truncateTail keeps the last max bytes of s.
func truncateTail(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) <= max {
		return s
	}
	return "..." + strings.ToValidUTF8(s[len(s)-max:], "")
}

// quietTail is the last max bytes of the quiet log, saying how much came before.
func (l *workLog) quietTail(max int) string {
	if len(l.quiet) <= max && l.quietN == len(l.quiet) {
		return string(l.quiet)
	}
	tail := strings.ToValidUTF8(string(l.quiet[len(l.quiet)-min(max, len(l.quiet)):]), "")
	return fmt.Sprintf("[... the first %d of %d bytes left out ...]\n", l.quietN-len(tail), l.quietN) + tail
}
