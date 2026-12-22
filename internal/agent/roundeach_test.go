package agent

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/madkoding/motita/internal/execx"
	"github.com/madkoding/motita/internal/llm"
)

// TestDirectCallsOfOneReplyAreOneRound: the calls of one reply are asked about together, and each
// output goes back to the call that made it, a bad call answered in its own place.
func TestDirectCallsOfOneReplyAreOneRound(t *testing.T) {
	a, asked, ran := roundAsking(t, true, nil)
	lines := outsideLines(a)
	calls := []llm.ToolCall{
		*call("c1", "shell", map[string]string{"command": lines[0].Command}).Call,
		*call("c2", "nope", nil).Call,
		*call("c3", "shell", map[string]string{"command": lines[2].Command}).Call,
	}
	outs := a.directRunAll(context.Background(), calls, nil, 0)
	if len(*asked) != 1 || (*asked)[0].Rule != BatchRule || *ran != 2 {
		t.Fatalf("the two lines must be one question: asked %+v, ran %d", *asked, *ran)
	}
	if !strings.Contains(outs[0], "/../one") || strings.Contains(outs[0], "/../two") {
		t.Errorf("the first output: %q", outs[0])
	}
	if !strings.HasPrefix(outs[1], "Error:") {
		t.Errorf("the bad call: %q", outs[1])
	}
	if !strings.Contains(outs[2], "/../two") || strings.Contains(outs[2], "/../one") {
		t.Errorf("the third output: %q", outs[2])
	}

	if outs := a.directRunAll(context.Background(), calls[1:2], nil, 0); !strings.HasPrefix(outs[0], "Error:") {
		t.Errorf("a reply of only bad calls: %q", outs)
	}
}

// TestDirectReadsOfOneReplyRunSideBySide: reads of one reply run at the same time, and an error
// stays with the call that gave it.
func TestDirectReadsOfOneReplyRunSideBySide(t *testing.T) {
	a := agentWith(t, false)
	var mu sync.Mutex
	running, most := 0, 0
	a.ExecCommand = func(_ context.Context, r execx.Request) (string, bool, int, error) {
		mu.Lock()
		running++
		most = max(most, running)
		mu.Unlock()
		time.Sleep(30 * time.Millisecond)
		mu.Lock()
		running--
		mu.Unlock()
		if strings.Contains(strings.Join(r.Args, " "), "b.txt") {
			return "", false, 1, context.DeadlineExceeded
		}
		return "read " + strings.Join(r.Args, " "), false, 0, nil
	}
	calls := []llm.ToolCall{
		*call("r1", "shell", map[string]string{"command": "cat a.txt"}).Call,
		*call("r2", "shell", map[string]string{"command": "cat b.txt"}).Call,
	}
	outs := a.directRunAll(context.Background(), calls, nil, 0)
	if most < 2 {
		t.Errorf("the reads ran one by one")
	}
	if !strings.Contains(outs[0], "a.txt") || strings.Contains(outs[0], "could not run") {
		t.Errorf("the first read: %q", outs[0])
	}
	if !strings.Contains(outs[1], "b.txt") || !strings.Contains(outs[1], "could not run") {
		t.Errorf("the second read keeps its error: %q", outs[1])
	}
}

// A cancel stops the round where it is: what the same reply asked for after it is not carried out,
// in the phased rounds and in direct mode.
func TestACancelledRoundWritesNothingMore(t *testing.T) {
	actions := []Command{{Command: "make cancel"}, {Kind: "write_file", Command: "late.txt\nlate"}, {Command: "date"}}
	for name, run := range map[string]func(*Agent, context.Context) string{
		"phased": func(a *Agent, ctx context.Context) string {
			out, err := a.runRound(ctx, actions, "", nil, 1)
			return fmt.Sprint(out, err)
		},
		"direct": func(a *Agent, ctx context.Context) string {
			return strings.Join(a.runEach(ctx, actions, nil, 1), "")
		},
	} {
		e, _ := directAgent(t)
		ctx, cancel := context.WithCancel(context.Background())
		ran := 0
		e.agent.ExecCommand = func(context.Context, execx.Request) (string, bool, int, error) {
			ran++
			cancel()
			return "stopped", false, 1, nil
		}
		out := run(e.agent, ctx)
		if _, err := os.Stat(filepath.Join(e.dir, "late.txt")); err == nil || ran != 1 {
			t.Errorf("%s: the round went on after the cancel (%d commands)", name, ran)
		}
		if strings.Count(out, "[not run:") != 2 || !strings.Contains(out, "context canceled") {
			t.Errorf("%s: the round reads %q", name, out)
		}
	}
}
