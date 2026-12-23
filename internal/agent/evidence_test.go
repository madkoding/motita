package agent

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/madkoding/motita/internal/config"
)

// TestTheAuditAndTheSynthesisSeeTheWritesOfTheRun (G3): in a long log of reads, the middle cut
// dropped the writes, so the audit marked them "not met" and the synthesis never named them.
func TestTheAuditAndTheSynthesisSeeTheWritesOfTheRun(t *testing.T) {
	var seen string
	s := &scriptServer{
		execute: func(round int, _ string) string {
			if round > 1 {
				return step(true, "sh check.sh")
			}
			return mustJSON(map[string]any{
				"reasoning": "write, then read", "done": false, "final_action": map[string]string{"command": ""},
				"actions": []map[string]string{
					{"kind": "write_file", "description": "add it", "command": "new.txt\nwritten-marker\n"},
					{"kind": "edit_file", "description": "fix it", "command": "new.txt\n<<<<<<< SEARCH\n" +
						"written-marker\n=======\nedited-marker\n>>>>>>> REPLACE"},
					{"kind": "command", "description": "read", "command": "cat big1.txt"},
					{"kind": "command", "description": "read", "command": "cat big2.txt"},
					{"kind": "command", "description": "read", "command": "cat big3.txt"},
				},
			})
		},
		audit: func(prompt string) string {
			seen = prompt
			return `{"criteria":[{"criterion":"it is done","met":true,"evidence":"shown"}]}`
		},
	}
	_, result, err := runScript(t, s, "exit 0", func(c *config.Config) {
		for _, name := range []string{"big1.txt", "big2.txt", "big3.txt"} {
			writeFixture(t, filepath.Join(c.Agent.WorkspaceDir, name), strings.Repeat(name+" read-marker\n", 1000))
		}
		writeFixture(t, filepath.Join(c.Agent.WorkspaceDir, "check.sh"), "echo all-green\n")
	})
	if err != nil || !result.Pass {
		t.Fatalf("err=%v reason=%s", err, result.Reason)
	}
	for _, want := range []string{"[write_file] add it", "wrote new.txt", "[edit_file] fix it",
		"`sh check.sh` (round 2): passed, exit 0", "all-green", "$ cat big2.txt\n" + readLeftOut} {
		if !strings.Contains(seen, want) {
			t.Errorf("the audit must see %q:\n%s", want, seen)
		}
	}
	if strings.Contains(seen, "read-marker") {
		t.Error("the output of the reads must be left out of the evidence")
	}
	if len(s.synth) == 0 || !strings.Contains(s.synth[len(s.synth)-1], "wrote new.txt") {
		t.Error("the synthesis must see the writes")
	}
}

func writeFixture(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestEvidenceOfAReadOnlyRunIsTheLog(t *testing.T) {
	var l workLog
	l.noteRound(1, []Command{{Command: "cat a"}}, "$ cat a\nfound-it\n[exit=0]\n", "")
	l.noteRound(2, nil, " \n", "")
	if got := l.evidence(nil, " ", "\nnotes"); got != l.text("\nnotes") || !strings.Contains(got, "found-it") {
		t.Errorf("a run that only read must keep its reads: %q", got)
	}
}

func TestEvidenceListsWritesChecksTheDiffAndTheQuietTail(t *testing.T) {
	var l workLog
	actions := []Command{
		{Command: "echo x > a.txt"},
		{Kind: "spawn_agent", Description: "helper"},
		{Command: "go test ./..."},
		{Command: "missing from the output"},
		{Command: "sed -n 1,5p a.txt"},
	}
	out := "preamble\n$ echo x > a.txt\n[exit=0]\n[spawn_agent] helper\nstarted\n" +
		"$ go test ./...\nok\n[exit=0]\n$ sed -n 1,5p a.txt\nsecret-read\n[exit=0]\n"
	l.noteRound(3, actions, out, "[agent report]\n")
	l.noteRound(4, []Command{{Kind: "write_file", Description: "w", Command: "b.txt\n"}}, "[write_file] w\n\n", "")
	checks := []verifRecord{
		{command: "go test ./...", round: 3, tail: strings.Repeat("p", 2000)},
		{command: "npm test", round: 4, failed: true, exit: 1, tail: "1 failed"},
	}
	got := l.evidence(checks, " a.txt | 1 +\n", "## Notes\n")
	for _, want := range []string{
		"- round 3: $ echo x > a.txt -> [exit=0]", "- round 4: [write_file] w -> (no output)",
		"`go test ./...` (round 3): passed, exit 0", "`npm test` (round 4): FAILED, exit 1", "a.txt | 1 +",
		"preamble\n", "[spawn_agent] helper\nstarted", "$ sed -n 1,5p a.txt\n" + readLeftOut, "[agent report]",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("evidence lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "secret-read") || strings.Contains(got, "go test ./... ->") ||
		strings.Contains(got, strings.Repeat("p", evidencePassTail+1)) || !strings.HasSuffix(got, "## Notes\n") {
		t.Errorf("evidence:\n%s", got)
	}
	// No check and no diff: only the writes and the tail.
	if got := l.evidence(nil, "", ""); strings.Contains(got, "## Checks") || strings.Contains(got, "git diff") {
		t.Errorf("empty sections must be left out:\n%s", got)
	}
}

func TestEvidenceStaysBounded(t *testing.T) {
	var l workLog
	for i := range 400 {
		l.noteRound(i, []Command{{Command: "echo 日本 > f"}}, "$ echo 日本 > f\n"+strings.Repeat("日本", 400)+"\n", "")
	}
	got := l.evidence(nil, "x", "")
	if len(got) > roundOutputChars+evidenceWritesChars || !strings.Contains(got, "earlier left out]") ||
		!strings.Contains(got, "bytes left out ...]") || len(l.quiet) > 2*roundOutputChars {
		t.Errorf("evidence of %d bytes, quiet %d:\n%s", len(got), len(l.quiet), got[:400])
	}
	if lastLines(nil, 10) != "" || truncateTail(" ab ", 5) != "ab" || truncateTail("abcdef", 3) != "...def" {
		t.Error("helpers")
	}
	short := workLog{quiet: []byte("ab"), quietN: 10}
	if got := short.quietTail(100); got != "[... the first 8 of 10 bytes left out ...]\nab" {
		t.Errorf("quietTail = %q", got)
	}
}

func TestTheRunEvidenceReadsTheDiffFromTheBaseline(t *testing.T) {
	r := &taskRun{ctx: context.Background(), mem: &workMemory{}, from: &startPoint{}}
	r.workLog.writes = []string{"w"}
	defer func(f func(context.Context, string, string) (string, error)) { gitDiffStat = f }(gitDiffStat)
	gitDiffStat = func(_ context.Context, dir, commit string) (string, error) { return dir + "@" + commit, nil }
	if got := r.evidence(""); strings.Contains(got, "git diff") {
		t.Errorf("no baseline, no diff:\n%s", got)
	}
	r.from.before = &runBaseline{dir: "/w", snap: "abc"}
	if got := r.evidence(""); !strings.Contains(got, "/w@abc") {
		t.Errorf("the diff must come from the baseline:\n%s", got)
	}
	gitDiffStat = func(context.Context, string, string) (string, error) { return "x", errors.New("no git") }
	if got := r.evidence(""); strings.Contains(got, "git diff") {
		t.Errorf("a failed diff is left out:\n%s", got)
	}
}

func TestCheckRecordsAreOnePerCommandAndRound(t *testing.T) {
	m := &workMemory{}
	m.noteVerification("npm run lint && npm test", 2, 0, nil, "ok")
	m.noteVerification("go test ./...", 1, 1, nil, "x")
	m.noteVerification("go vet ./... && go build ./...", 1, 0, nil, "x")
	got := m.checkRecords()
	if len(got) != 3 || got[0].command != "go test ./..." || got[2].round != 2 {
		t.Errorf("checkRecords = %+v", got)
	}
}

// TestTheGateRunsBesideTheAudit (G14): the audit no longer waits for nothing; the gate is already
// running while the model reads the claim.
func TestTheGateRunsBesideTheAudit(t *testing.T) {
	var dir string
	s := &scriptServer{
		execute: func(int, string) string { return step(true, "echo r > r.txt") },
		audit: func(string) string {
			for range 100 {
				if _, err := os.Stat(filepath.Join(dir, "gate-started")); err == nil {
					return `{"criteria":[{"criterion":"it is done","met":true,"evidence":"shown"}]}`
				}
				time.Sleep(50 * time.Millisecond)
			}
			return `{"criteria":[{"criterion":"the gate never started","met":false}]}`
		},
	}
	srv := httptest.NewServer(s.handler(t))
	defer srv.Close()
	e := mount(t, srv, config.Anchor{Kind: "command", Command: "sh", Args: []string{"-c", "touch gate-started"},
		Timeout: 10 * time.Second}, func(c *config.Config) { c.Agent.MaxRetries = 0 })
	dir = e.agent.cfg.Agent.WorkspaceDir
	var lines []string
	e.agent.Progress = func(f string, a ...any) { lines = append(lines, fmt.Sprintf(f, a...)) }
	var result TaskResult
	e.agent.Observer = func(r TaskResult) { result = r }
	err := e.agent.Run(context.Background())
	if err != nil || !result.Pass || s.audits != 1 || result.Attempts != 1 {
		t.Fatalf("err=%v pass=%v audits=%d rounds=%d: %s", err, result.Pass, s.audits, result.Attempts, result.Reason)
	}
	// What the user sees keeps its order: the audit's line, then the anchor's.
	events := strings.Join(lines, "\n")
	audit, anchor := strings.Index(events, "checking the result against"), strings.Index(events, "validating with anchor")
	if audit < 0 || anchor < audit {
		t.Errorf("events out of order:\n%s", events)
	}
}

// TestAClaimTheAuditSendsBackDiscardsItsGate: the gate started beside an audit that sends the run
// back is cancelled, and its verdict charges nothing.
func TestAClaimTheAuditSendsBackDiscardsItsGate(t *testing.T) {
	calls := 0
	s := &scriptServer{
		execute: func(round int, _ string) string {
			if round > 1 {
				return step(true, "touch second")
			}
			return step(true, "echo r > r.txt")
		},
		audit: func(string) string {
			calls++
			if calls == 1 {
				return unmetAudit
			}
			return `{"criteria":[{"criterion":"it is done","met":true,"evidence":"shown"}]}`
		},
	}
	start := time.Now()
	_, result, err := runScript(t, s, "test -f second || exec sleep 30", func(c *config.Config) {
		c.Agent.MaxRetries = 0
	})
	if err != nil || !result.Pass || s.audits != 2 || result.Attempts != 2 {
		t.Fatalf("err=%v pass=%v audits=%d rounds=%d: %s", err, result.Pass, s.audits, result.Attempts, result.Reason)
	}
	if d := time.Since(start); d > 15*time.Second {
		t.Errorf("the discarded gate was waited for: %v", d)
	}
}
