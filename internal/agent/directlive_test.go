package agent

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/madkoding/motita/internal/llm"
)

// TestADirectRunSaysWhatItThinksAndWhatComesNext: a direct run used to read the model's reasoning and
// say nothing, so whoever watched saw a spinner until a tool ran. The reasoning is reported while it
// is written and once it is whole, the words go where the answer does and start again when a tool is
// used, and a round of several actions says which ones are ahead.
func TestADirectRunSaysWhatItThinksAndWhatComesNext(t *testing.T) {
	old := liveInterval
	liveInterval = 0
	t.Cleanup(func() { liveInterval = old })
	e, _ := directAgent(t,
		[]llm.StreamChunk{text("Let me "), text("look."),
			call("c1", "write_file", map[string]string{"path": "ok.txt", "content": "yes\n", "description": "Writing"}),
			call("c2", "shell", map[string]string{"command": "cat ok.txt"})},
		[]llm.StreamChunk{text("Done.")},
	)
	var lines []string
	e.agent.Progress = func(format string, args ...any) { lines = append(lines, fmt.Sprintf(format, args...)) }
	e.agent.SetLiveThinking(true)
	if r := runDirect(e, "create ok.txt"); !r.Pass {
		t.Fatalf("result: %+v", r)
	}
	at := 0
	for _, want := range []string{
		LivePrefix + "hmm", AnswerPrefix + "Let me ", AnswerPrefix + "Let me look.", ThinkingPrefix + "hmm",
		AnswerPrefix + "Let me look.", AnswerPrefix, NextPrefix, DoingPrefix, AnswerPrefix + "Done.",
	} {
		i := slices.IndexFunc(lines[at:], func(l string) bool {
			return l == want || (want == NextPrefix || want == DoingPrefix) && strings.HasPrefix(l, want)
		})
		if i < 0 {
			t.Fatalf("no %q after line %d of:\n%s", want, at, strings.Join(lines, "\n"))
		}
		at += i + 1
	}
	next := slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, NextPrefix) })
	if words, ok := ParseNextLine(lines[next]); !ok || len(words) != 2 || words[0] != "Writing" {
		t.Errorf("next = %q", words)
	}
}

// TestADirectRunNobodyWatchesKeepsOnlyTheThought: with nobody watching there are no snapshots, and
// the thought is still a line of the run.
func TestADirectRunNobodyWatchesKeepsOnlyTheThought(t *testing.T) {
	e, _ := directAgent(t,
		[]llm.StreamChunk{text("Let me look."),
			call("c1", "write_file", map[string]string{"path": "ok.txt", "content": "yes\n", "description": "Writing"}),
			call("c2", "shell", map[string]string{"command": "cat ok.txt"})},
		[]llm.StreamChunk{text("Done.")},
	)
	var lines []string
	e.agent.Progress = func(format string, args ...any) { lines = append(lines, fmt.Sprintf(format, args...)) }
	runDirect(e, "create ok.txt")
	if i := slices.IndexFunc(lines, IsSnapshot); i >= 0 {
		t.Errorf("a snapshot nobody asked for: %q", lines[i])
	}
	if !slices.Contains(lines, ThinkingPrefix+"hmm") {
		t.Errorf("the thought must be reported:\n%s", strings.Join(lines, "\n"))
	}
}

// TestTheNextLineIsReadBack: what is not one is told apart.
func TestTheNextLineIsReadBack(t *testing.T) {
	for _, line := range []string{"running: ls", NextPrefix + "{", NextPrefix + `{"a":1}`} {
		if words, ok := ParseNextLine(line); ok || words != nil {
			t.Errorf("%q = %q, %v", line, words, ok)
		}
	}
	if words, ok := ParseNextLine(NextLine([]string{"a", "b"})); !ok || !slices.Equal(words, []string{"a", "b"}) {
		t.Errorf("words = %q", words)
	}
}
