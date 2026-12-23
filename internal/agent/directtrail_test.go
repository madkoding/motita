package agent

import (
	"strings"
	"testing"

	"github.com/madkoding/motita/internal/llm"
	"github.com/madkoding/motita/internal/task"
)

// What a direct run did is kept with the turn while it works, and a run of the same request that
// starts after an interruption begins from it.
func TestDirectModeResumesFromWhatItDid(t *testing.T) {
	const request = "write the notes"
	round := []llm.StreamChunk{text("The notes go first."),
		call("a", "shell", map[string]string{"command": "true  &&\ntrue"}),
		call("b", "write_file", map[string]string{"path": "ok.txt", "content": "the content"}),
		call("c", "write_file", map[string]string{"path": "bad.txt"})}
	e, s := directAgent(t, round)
	var kept string
	s.onAsked = func(n int) {
		if n == 1 {
			kept = e.agent.workSoFar(task.Task{Description: request})
		}
	}
	runDirect(e, request)
	want := "round 1: true && true | write_file ok.txt | write_file (not run) (The notes go first.)"
	if kept != want {
		t.Fatalf("kept %q, want %q", kept, want)
	}

	again, s := directAgent(t, []llm.StreamChunk{call("a", "shell", map[string]string{"command": "true"})})
	again.agent.SetTranscript([]DialogueTurn{{User: request, Agent: pendingText + workMarker + kept,
		Kind: KindTask, Pending: true}})
	s.onAsked = func(n int) {
		if n == 1 {
			kept = again.agent.workSoFar(task.Task{Description: request})
		}
	}
	runDirect(again, request)
	first := s.sent[0][1].Content
	if !strings.HasPrefix(first, request) || !strings.Contains(first, want) ||
		!strings.Contains(first, "do not start over") {
		t.Errorf("the resumed run was asked %q", first)
	}
	if kept != want+"\nround 1: true" {
		t.Errorf("the resumed run kept %q", kept)
	}
}
