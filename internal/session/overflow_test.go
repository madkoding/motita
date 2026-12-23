package session

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/madkoding/motita/internal/llm"
)

// calling is a turn that calls one tool with these arguments.
func calling(args string) llm.Message {
	m := assistant("")
	m.ToolCalls = []llm.ToolCall{{ID: "c1",
		Function: llm.FunctionCall{Name: "write_file", Arguments: json.RawMessage(args)}}}
	return m
}

// A conversation the provider refused as too long is compacted although it looked short, and the window
// is known to be no larger from then on.
func TestARefusedConversationIsCompacted(t *testing.T) {
	s := New("some-model", "system", 100000)
	s.KeepRecent, s.Summariser = 2, &stubSummariser{out: "the account"}
	toolTurn(s, "the request", 5)
	if s.NeedsCompaction() {
		t.Fatal("the session is full already")
	}
	held := s.Tokens()
	if err := s.Overflowed(context.Background()); err != nil || s.Window != held {
		t.Fatalf("window %d of %d tokens, %v", s.Window, held, err)
	}
	if s.Len() != 3 || s.Summary() != "the account" {
		t.Errorf("%d messages, summary %q", s.Len(), s.Summary())
	}
	// The request and the last round are all that is left: there is nothing to summarise again.
	if err := s.Overflowed(context.Background()); err == nil || s.Compactions() != 1 {
		t.Errorf("compacted %d times, %v", s.Compactions(), err)
	}
}

// A round of more calls than the tail is long is kept whole: it was summarised with the rest, before
// the model had read any of its results.
func TestALongRoundIsNotSummarisedUnread(t *testing.T) {
	s := New("some-model", "system", 100000)
	s.KeepRecent, s.Summariser = 2, &stubSummariser{out: "the account"}
	toolTurn(s, "the request", 1)
	s.AppendAll(calling("{}"), toolResult("one"), toolResult("two"), toolResult("three"))
	if err := s.Overflowed(context.Background()); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, m := range s.Messages()[2:] {
		got = append(got, m.Role+" "+m.Content)
	}
	if want := "user the request|assistant |tool one|tool two|tool three"; strings.Join(got, "|") != want {
		t.Errorf("kept %q", got)
	}
}

// What no summary can shorten is cut: the results and the arguments that are long, and only those.
func TestLongPartsAreCut(t *testing.T) {
	long := strings.Repeat("x", 5000)
	s := New("some-model", "system", 100000)
	sent := calling(`{"path":"a.txt","n":1,"content":"` + long + `"}`)
	sent.Signed = []json.RawMessage{json.RawMessage(`"s"`)}
	odd := calling(`["` + long + `"]`)
	s.AppendAll(user(long), sent, toolResult(long), calling(`{"path":"b"}`), odd)
	if !s.CutLongParts(1000) || s.CutLongParts(1100) {
		t.Error("cut once, and never again")
	}
	got := s.Messages()[1:]
	args := map[string]any{}
	if err := got[1].ToolCalls[0].Function.DecodeArguments(&args); err != nil || args["path"] != "a.txt" ||
		args["n"] != 1.0 || len(args["content"].(string)) > 1100 {
		t.Errorf("the arguments: %.80v, %v", args, err)
	}
	if len(got[2].Content) > 1100 || len(got[0].Content) != len(long) || got[1].Signed != nil {
		t.Errorf("result %d bytes, request %d, signed %s", len(got[2].Content), len(got[0].Content), got[1].Signed)
	}
	if string(got[3].ToolCalls[0].Function.Arguments) != `{"path":"b"}` ||
		string(got[4].ToolCalls[0].Function.Arguments) != string(odd.ToolCalls[0].Function.Arguments) {
		t.Error("short arguments, and what is not an object, stay as they are")
	}
	if !strings.Contains(string(sent.ToolCalls[0].Function.Arguments), long) {
		t.Error("the caller's own message was changed")
	}
}

// A picture takes room.
func TestAPictureTakesRoom(t *testing.T) {
	m := user("look")
	before := EstimateTokens([]llm.Message{m})
	m.Images = []llm.Image{{}, {}}
	if got := EstimateTokens([]llm.Message{m}) - before; got != 2*imageTokens {
		t.Errorf("two pictures take %d tokens", got)
	}
}
