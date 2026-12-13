package session

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/madkoding/motita/internal/llm"
)

// TestTheSummariserReadsToolOutputCutInTheMiddle: a tool result or a call's arguments of a
// megabyte went whole into the summary request, which overflowed the window the compaction was
// freeing (G12, M7). Each is cut to its start and its end.
func TestTheSummariserReadsToolOutputCutInTheMiddle(t *testing.T) {
	sum := &stubSummariser{out: "the account"}
	s := New("gpt-4o", "system", 1_000_000)
	s.CompactAt = 0.000001
	s.KeepRecent = 1
	s.Summariser = sum
	huge := "START" + strings.Repeat("x", 1<<20) + "END"
	args, _ := json.Marshal(map[string]string{"content": huge})
	s.AppendAll(
		llm.Message{Role: "assistant", ToolCalls: []llm.ToolCall{{
			ID: "1", Function: llm.FunctionCall{Name: "write_file", Arguments: args},
		}}},
		toolResult(huge),
		user("next"),
	)
	if err := s.Compact(context.Background()); err != nil {
		t.Fatalf("compaction failed: %v", err)
	}
	in := sum.lastIn[1].Content
	if len(in) > 3*maxToolText {
		t.Errorf("the summary request holds %d bytes, want the tool output cut", len(in))
	}
	if strings.Count(in, "START") != 2 || strings.Count(in, "END") < 2 || !strings.Contains(in, "bytes cut") {
		t.Errorf("the cut lost an end or does not say so: %.200q", in)
	}
}

// TestAnOversizedTranscriptIsSummarisedInChunks: what does not fit in one request is folded in
// chunks, each into the account the one before produced.
func TestAnOversizedTranscriptIsSummarisedInChunks(t *testing.T) {
	var asked []string
	sum := funcSummariser(func(_ context.Context, m []llm.Message) (string, error) {
		asked = append(asked, m[1].Content)
		return "account " + strings.Repeat("i", len(asked)), nil
	})
	s := New("gpt-4o", "system", 8000)
	s.CompactAt = 0.5
	s.KeepRecent = 1
	s.Summariser = sum
	for i := 0; i < 12; i++ {
		s.Append(toolResult(strings.Repeat("word ", 800)))
	}
	if err := s.Compact(context.Background()); err != nil {
		t.Fatalf("compaction failed: %v", err)
	}
	if len(asked) < 2 {
		t.Fatalf("asked %d times, want the transcript in chunks", len(asked))
	}
	if !strings.Contains(asked[1], "account i\n") {
		t.Errorf("the second chunk does not carry the first one's account: %.120q", asked[1])
	}
	if want := "account " + strings.Repeat("i", len(asked)); s.Summary() != want {
		t.Errorf("summary = %q, want the last chunk's %q", s.Summary(), want)
	}
}

// TestAChunkThatFailsLeavesTheHistoryAlone: a failure in any chunk fails the compaction.
func TestAChunkThatFailsLeavesTheHistoryAlone(t *testing.T) {
	calls := 0
	sum := funcSummariser(func(context.Context, []llm.Message) (string, error) {
		calls++
		if calls == 2 {
			return " ", nil
		}
		return "account", nil
	})
	s := New("gpt-4o", "system", 8000)
	s.CompactAt = 0.5
	s.KeepRecent = 1
	s.Summariser = sum
	for i := 0; i < 12; i++ {
		s.Append(toolResult(strings.Repeat("word ", 800)))
	}
	if err := s.Compact(context.Background()); err == nil || s.Len() != 12 || s.Summary() != "" {
		t.Errorf("err %v, %d messages, summary %q: want the history untouched", err, s.Len(), s.Summary())
	}
}

func TestCutMiddleKeepsWholeRunes(t *testing.T) {
	if got := cutMiddle("short", 10); got != "short" {
		t.Errorf("cutMiddle(short) = %q", got)
	}
	text := strings.Repeat("ñ", 50) // spanish-fixture: a two-byte rune
	got := cutMiddle(text, 11)
	if !utf8.ValidString(got) || !strings.HasPrefix(got, "ññ") || !strings.HasSuffix(got, "ññ") { // spanish-fixture
		t.Errorf("cutMiddle = %q", got)
	}
}
