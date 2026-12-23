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
	"github.com/madkoding/motita/internal/llm"
)

// judged is one situation a run ends in, and the verdict it must get whatever the mode.
type judged struct {
	name string
	// files are committed before the run, by path.
	files map[string]string
	// anchor is the configured check, by its shell line; empty is the project's own gate.
	anchor string
	// rounds are the commands the model runs, round by round, before it says it is done.
	rounds [][]string
	// maxFiles lowers the size of a tree that is fingerprinted.
	maxFiles int
	pass     bool
	gateRan  bool
	reason   string
}

// judgedCases is the contract of the verdict. MARK in a line is replaced by the path of a file
// outside the workspace that the gate writes when it runs.
var judgedCases = []judged{
	{name: "a change is judged by the gate", rounds: [][]string{{"echo x > a.txt"}}, pass: true, gateRan: true},
	{name: "an answer over an untouched tree is not", rounds: [][]string{{"cat README.md"}}, pass: true,
		reason: "no file changed"},
	{name: "a change put back is", rounds: [][]string{{"echo x > a.txt"}, {"rm a.txt"}}, pass: true, gateRan: true},
	{name: "a script of the gate that was rewritten", files: map[string]string{"scripts/check.sh": "exit 1\n"},
		rounds: [][]string{{"echo 'echo fine' > scripts/check.sh"}}, gateRan: true, reason: "gate changed during this run"},
	{name: "tests that were deleted",
		files:  map[string]string{"a_test.go": "package a\n\nfunc TestA(t *testing.T) {}\n"},
		rounds: [][]string{{"rm a_test.go"}}, gateRan: true, reason: "gate changed during this run"},
	{name: "a source file in a directory named like build output", rounds: [][]string{{"mkdir build",
		"echo x > build/main.c"}}, pass: true, gateRan: true},
	{name: "build output the project ignores", files: map[string]string{".gitignore": "build/\n"},
		rounds: [][]string{{"mkdir build", "echo x > build/main.o"}}, pass: true, reason: "no file changed"},
	{name: "a lock file alone", rounds: [][]string{{"echo x > package-lock.json"}}, pass: true, gateRan: true},
	{name: "a tree too big to compare", files: map[string]string{"b.txt": "b\n"}, maxFiles: 1,
		rounds: [][]string{{"cat README.md"}}, pass: true, gateRan: true},
	{name: "a configured check over an untouched tree", anchor: "test -s made.txt",
		rounds: [][]string{{"cat README.md"}}, gateRan: true, reason: "failed checks"},
	{name: "a check of the run's own that still fails", files: map[string]string{"tests.sh": "exit 1\n"},
		rounds: [][]string{{"echo x > a.txt", "sh tests.sh"}}, pass: true, gateRan: true,
		reason: "STILL FAILING: `sh tests.sh`"},
}

// setup writes and commits the files of a case, and declares its anchor.
func (j judged) setup(t *testing.T, mark string) func(*config.Config) {
	line := "echo ran >> " + mark
	return func(c *config.Config) {
		gate := []string{line}
		if _, scripted := j.files["scripts/check.sh"]; scripted {
			gate = append(gate, "sh scripts/check.sh")
		}
		projectGate(t, gate...)(c)
		dir := c.Agent.WorkspaceDir
		for name, body := range j.files {
			path := filepath.Join(dir, name)
			if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, []byte(body), 0o644)); err != nil {
				t.Fatal(err)
			}
		}
		repoCmd(t, dir, "add", ".")
		repoCmd(t, dir, "commit", "-qm", "files", "--allow-empty")
		if j.anchor != "" {
			c.Anchor = config.Anchor{Kind: "command", Command: "sh", Args: []string{"-c", line + "; " + j.anchor},
				Timeout: 10 * time.Second}
		}
	}
}

// phased runs the case through the phased loop.
func (j judged) phased(t *testing.T, cfg func(*config.Config)) TaskResult {
	s := &scriptServer{execute: func(round int, _ string) string {
		if round > len(j.rounds) {
			return step(true, "true")
		}
		return step(false, j.rounds[round-1]...)
	}}
	_, res, _ := runScript(t, s, "unused", cfg)
	return res
}

// direct runs the case through direct mode.
func (j judged) direct(t *testing.T, cfg func(*config.Config)) TaskResult {
	var turns [][]llm.StreamChunk
	for i, commands := range j.rounds {
		var turn []llm.StreamChunk
		for k, c := range commands {
			turn = append(turn, call(fmt.Sprint(i, "-", k), "shell", map[string]string{"command": c}))
		}
		turns = append(turns, turn)
	}
	srv := httptest.NewServer(nil)
	t.Cleanup(srv.Close)
	e := mount(t, srv, config.Anchor{}, func(c *config.Config) { c.Agent.Direct = true; cfg(c) })
	e.agent.toolEngine = &scriptedTools{turns: turns}
	return runDirect(e, "do it")
}

// TestBothModesJudgeAlike runs every case through both modes: the verdict on a task does not depend
// on how it was worked on. Each case where they differed was a PASS direct mode gave on its own.
func TestBothModesJudgeAlike(t *testing.T) {
	for _, j := range judgedCases {
		modes := map[string]func(*testing.T, func(*config.Config)) TaskResult{"phased": j.phased, "direct": j.direct}
		for mode, run := range modes {
			t.Run(j.name+"/"+mode, func(t *testing.T) {
				if j.maxFiles > 0 {
					defer func(n int) { fingerprintMaxFiles = n }(fingerprintMaxFiles)
					fingerprintMaxFiles = j.maxFiles
				}
				mark := filepath.Join(t.TempDir(), "mark")
				res := run(t, j.setup(t, mark))
				_, err := os.Stat(mark)
				if res.Pass != j.pass || (err == nil) != j.gateRan || !strings.Contains(res.Reason, j.reason) {
					t.Errorf("pass %v, gate ran %v, reason %q; want %v, %v, %q",
						res.Pass, err == nil, res.Reason, j.pass, j.gateRan, j.reason)
				}
			})
		}
	}
}

// TestAConfiguredCheckIsNotSkippedForWords: with nobody watching, an answer that did nothing is
// held to the check the configuration states; with no check to hold it to, it is a reply.
func TestAConfiguredCheckIsNotSkippedForWords(t *testing.T) {
	e, _ := directAgent(t, []llm.StreamChunk{text("All done.")})
	if r := runDirect(e, "create ok.txt"); r.Pass || r.Validation == nil {
		t.Errorf("words passed for work: %+v", r)
	}
	for _, kind := range []string{"none", ""} {
		e, _ := directAgent(t, []llm.StreamChunk{call("1", "shell", map[string]string{"command": "ls"})})
		e.agent.cfg.Anchor = config.Anchor{Kind: kind}
		if r := runDirect(e, "what is here?"); !r.Pass || r.Kind != KindChat {
			t.Errorf("kind %q: %+v", kind, r)
		}
	}
}

// TestDirectModeSendsItsOwnRedCheckBack: the anchor is green, but the test the model ran is not. It is
// told so, may fix it, and an answer it repeats without working on it is taken with the check named.
func TestDirectModeSendsItsOwnRedCheckBack(t *testing.T) {
	shell := func(c string) []llm.StreamChunk {
		return []llm.StreamChunk{call("c", "shell", map[string]string{"command": c})}
	}
	e, s := directAgent(t, shell("touch ok.txt; echo 'exit 1' > tests.sh"), shell("sh tests.sh"),
		[]llm.StreamChunk{text("done")}, shell("echo 'exit 0' > tests.sh"), shell("sh tests.sh"))
	r := runDirect(e, "go")
	if !r.Pass || strings.Contains(r.Reason, "STILL FAILING") {
		t.Fatalf("result: %+v", r)
	}
	if last := s.sent[3][len(s.sent[3])-1]; last.Role != "user" || !strings.Contains(last.Content, "`sh tests.sh`") {
		t.Errorf("the red check was not handed back: %+v", last)
	}

	e, s = directAgent(t, shell("touch ok.txt; echo 'exit 1' > tests.sh"), shell("sh tests.sh"))
	r = runDirect(e, "go")
	if !r.Pass || !strings.Contains(r.Reason, "STILL FAILING: `sh tests.sh`") || len(s.sent) != 4 {
		t.Errorf("turns %d, result: %+v", len(s.sent), r)
	}
}

// TestTheVerdictFingerprintOutsideARepository: with no git to say what is build output, all of it
// counts, and a directory that is not there cannot be compared.
func TestTheVerdictFingerprintOutsideARepository(t *testing.T) {
	dir := t.TempDir()
	before, ok := verdictFingerprint(context.Background(), dir)
	if err := os.WriteFile(filepath.Join(dir, "yarn.lock"), nil, 0o644); err != nil || !ok {
		t.Fatal(err, ok)
	}
	if after, _ := verdictFingerprint(context.Background(), dir); after == before {
		t.Error("the lock file does not show")
	}
	a := &Agent{cfg: config.Config{}}
	a.cfg.Agent.WorkspaceDir = filepath.Join(dir, "missing")
	if a.unchanged(context.Background(), &startPoint{ok: true}) {
		t.Error("a tree that cannot be read is not known to be unchanged")
	}
}

// TestBothModesRunTheConfiguredEnd: final_action and on_failure are what the configuration says to do
// when a task ends. Direct mode ignored both without a word.
func TestBothModesRunTheConfiguredEnd(t *testing.T) {
	for _, c := range []struct {
		name, check, final, reason string
		pass, notified, escalated  bool
	}{
		{name: "passed", check: "true", final: "true", pass: true, notified: true},
		{name: "refused by the gate", check: "false", final: "true", escalated: true, reason: "main"},
		{name: "final action failed", check: "true", final: "false", notified: true, escalated: true,
			reason: "final action"},
	} {
		j := judged{rounds: [][]string{{"echo x > a.txt"}}, anchor: c.check}
		modes := map[string]func(*testing.T, func(*config.Config)) TaskResult{"phased": j.phased, "direct": j.direct}
		for mode, run := range modes {
			t.Run(c.name+"/"+mode, func(t *testing.T) {
				dir := t.TempDir()
				final, failure := filepath.Join(dir, "final"), filepath.Join(dir, "failure")
				res := run(t, func(cfg *config.Config) {
					j.setup(t, filepath.Join(dir, "mark"))(cfg)
					cfg.Agent.MaxRetries = 1
					cfg.FinalAction = config.FinalAction{Kind: "command", Command: "sh",
						Args: []string{"-c", "echo x >> " + final + "; " + c.final}}
					cfg.Agent.OnFailure = config.OnFailure{Kind: "command", Command: "echo x >> " + failure}
				})
				_, notified := os.Stat(final)
				escalations, _ := os.ReadFile(failure)
				if res.Pass != c.pass || (notified == nil) != c.notified || (string(escalations) == "x\n") != c.escalated ||
					!strings.Contains(res.Reason, c.reason) {
					t.Errorf("final action ran: %v, escalations: %q, result: %+v", notified == nil, escalations, res)
				}
			})
		}
	}
}

// TestWhenAnAnswerHasAFinalAction: work nobody watches that changed nothing still notifies; words, and
// an answer somebody is reading, do not, and there is nothing to commit.
func TestWhenAnAnswerHasAFinalAction(t *testing.T) {
	look := []llm.StreamChunk{call("1", "shell", map[string]string{"command": "ls"})}
	for _, c := range []struct {
		name        string
		turns       [][]llm.StreamChunk
		interactive bool
		kind        string
		want        string
	}{
		{"unwatched work", [][]llm.StreamChunk{look}, false, "command", "command exit=0 output="},
		{"words", nil, false, "command", ""},
		{"a person", [][]llm.StreamChunk{look}, true, "command", ""},
		{"nothing to commit", [][]llm.StreamChunk{look}, false, "git_commit", ""},
	} {
		e, _ := directAgent(t, c.turns...)
		e.agent.Interactive = c.interactive
		e.agent.cfg.Anchor = config.Anchor{Kind: "auto"}
		e.agent.cfg.FinalAction = config.FinalAction{Kind: c.kind, Command: "true"}
		if r := runDirect(e, "is it up?"); !r.Pass || r.Kind != KindChat || r.FinalAction != c.want {
			t.Errorf("%s: %+v", c.name, r)
		}
	}
	e, _ := directAgent(t, look)
	e.agent.cfg.Anchor = config.Anchor{Kind: "auto"}
	e.agent.cfg.FinalAction = config.FinalAction{Kind: "command", Command: "false"}
	if r := runDirect(e, "is it up?"); r.Pass || !strings.Contains(r.Reason, "the final action failed") {
		t.Errorf("a failed notification: %+v", r)
	}
}
