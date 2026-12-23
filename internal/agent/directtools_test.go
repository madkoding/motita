package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/madkoding/motita/internal/llm"
)

// rawCall is a tool call with exactly these arguments.
func rawCall(name, args string) llm.ToolCall {
	return llm.ToolCall{ID: "x", Type: "function",
		Function: llm.FunctionCall{Name: name, Arguments: json.RawMessage(args)}}
}

// A tool call becomes the action a round runs, with its arguments exactly as they came.
func TestDirectCommand(t *testing.T) {
	cases := []struct{ name, args, kind, body string }{
		{"shell", `{"command":"ls","description":"looking"}`, "command", "ls"},
		{"write_file", `{"path":" a ","content":"b"}`, "write_file", "a\nb"},
		{"write_file", `{"path":"a","content":""}`, "write_file", "a\n"},
		{"recall", `{"query":"q"}`, "recall", "q"},
		{"remember", `{"text":"e :: m","description":null}`, "remember", "e :: m"},
	}
	for _, c := range cases {
		got, err := new(Agent).directCommand(rawCall(c.name, c.args))
		if err != nil || got.Kind != c.kind || got.Command != c.body {
			t.Errorf("%s: %+v %v", c.name, got, err)
		}
	}
	got, err := new(Agent).directCommand(rawCall("edit_file", `{"path":"a","search":"x\n","replace":""}`))
	if err != nil || got.Command != "a" || *got.edit != (fileEdit{search: "x\n"}) {
		t.Errorf("edit_file: %+v %v", got, err)
	}
	// What is wrong with a call is said by name, and nothing runs.
	for _, c := range []struct{ name, args, says string }{
		{"rm", `{}`, "there is no tool"},
		{"shell", `[1]`, "could not be read"},
		{"shell", `{}`, `"command" is missing`},
		{"shell", `{"command":""}`, `"command" is empty`},
		{"shell", `{"command":7}`, `"command" must be a string`},
		{"write_file", `{"path":"a"}`, `"content" is missing`},
		{"write_file", `{"path":"a","content":null}`, `"content" is missing`},
		{"write_file", `{"path":"a\nb","content":"c"}`, `"path" must be one line`},
		{"edit_file", `{"path":"a","search":"x"}`, `"replace" is missing`},
		{"edit_file", `{"path":"a","search":"","replace":"y"}`, `"search" is empty`},
	} {
		if _, err := new(Agent).directCommand(rawCall(c.name, c.args)); err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s %s: %v, want %q", c.name, c.args, err, c.says)
		}
	}
}

// An argument that is not text is taken as its JSON.
func TestAnArgumentThatIsNotText(t *testing.T) {
	number := directArg{name: "x", kind: "integer"}
	for raw, want := range map[string]string{"3": "3", `"3"`: "3"} {
		if got, err := number.read(json.RawMessage(raw)); got != want || err != nil {
			t.Errorf("%s: %q %v", raw, got, err)
		}
	}
}

// The text of an edit is data: lines that look like the markers of the phased format are part of it.
func TestAnEditMayHoldMarkerLines(t *testing.T) {
	e, _ := directAgent(t)
	path := filepath.Join(e.dir, "notes.rst")
	before := "Title\n=======\nbody\n>>>>>>> REPLACE\nend\n"
	if err := os.WriteFile(path, []byte(before), 0o600); err != nil {
		t.Fatal(err)
	}
	e.agent.directRun(context.Background(), *call("x", "edit_file", map[string]string{"path": "notes.rst",
		"search": "Title\n=======\nbody", "replace": "New\n=======\ntext"}).Call)
	if got := readBack(t, path); got != "New\n=======\ntext\n>>>>>>> REPLACE\nend\n" {
		t.Errorf("the edit wrote %q", got)
	}
}

// A write that forgot its content leaves the file as it was, and the model is told.
func TestAWriteWithoutContentChangesNothing(t *testing.T) {
	e, _ := directAgent(t)
	path := filepath.Join(e.dir, "keep.txt")
	if err := os.WriteFile(path, []byte("keep me\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := e.agent.directRun(context.Background(), rawCall("write_file", `{"path":"keep.txt"}`))
	if got := readBack(t, path); got != "keep me\n" || !strings.Contains(out, `"content" is missing`) {
		t.Errorf("the file holds %q and the model read %q", got, out)
	}
}
