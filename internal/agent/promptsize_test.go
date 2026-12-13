package agent

import (
	"context"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/madkoding/motita/internal/config"
)

// promptSizeRounds is how many rounds the prompt-size measurement runs, each reading a new file of
// promptSizeRead bytes: the shape of a long task that explores before it writes.
const (
	promptSizeRounds = 12
	promptSizeRead   = 13000
)

// measureRoundPrompts runs promptSizeRounds rounds that each read one new file and returns the
// execute prompt of every round.
func measureRoundPrompts(t *testing.T) []string {
	t.Helper()
	var script [][]string
	var done []bool
	for i := 1; i <= promptSizeRounds; i++ {
		script = append(script, []string{fmt.Sprintf("cat f%02d.txt", i)})
		done = append(done, i == promptSizeRounds)
	}
	fake := &fakeLLMServer{actionsPerAttempt: script, donePerAttempt: done}
	srv := httptest.NewServer(fake.handler(t))
	defer srv.Close()
	e := mount(t, srv, config.Anchor{Kind: "command", Command: "true", Timeout: 10 * time.Second},
		func(c *config.Config) { c.Agent.MaxSteps = promptSizeRounds + 4 })
	for i := 1; i <= promptSizeRounds; i++ {
		var b strings.Builder
		for line := 0; b.Len() < promptSizeRead; line++ {
			fmt.Fprintf(&b, "file %02d line %04d: some source text that does not repeat itself\n", i, line)
		}
		if err := os.WriteFile(filepath.Join(e.dir, fmt.Sprintf("f%02d.txt", i)), []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.agent.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(fake.prompts) < promptSizeRounds {
		t.Fatalf("only %d rounds ran", len(fake.prompts))
	}
	return fake.prompts[:promptSizeRounds]
}

// commonPrefix is how many leading bytes a and b share: what a provider's implicit prefix cache
// can read again from the round before.
func commonPrefix(a, b string) int {
	n := min(len(a), len(b))
	for i := range n {
		if a[i] != b[i] {
			return i
		}
	}
	return n
}

// TestRoundPromptSize measures the execute prompt of a long task that reads a new 13 KB file each
// round: its size, and how much of it the round before already sent (the prefix a cache keeps).
// A read is in the prompt once, under WHAT YOU HAVE ALREADY READ, not again in the round log.
func TestRoundPromptSize(t *testing.T) {
	prompts := measureRoundPrompts(t)
	for i, p := range prompts {
		shared := 0
		if i > 0 {
			shared = commonPrefix(prompts[i-1], p)
		}
		t.Logf("round %2d: prompt %6d bytes, shared with the round before %6d bytes", i+1, len(p), shared)
	}
	last := prompts[promptSizeRounds-1]
	if n := strings.Count(last, "file 11 line 0000:"); n != 1 {
		t.Errorf("the read of round 11 is in the last prompt %d times, want once", n)
	}
	// The marks a provider with an explicit cache is given: the instructions, up to the task, and
	// the run's part, up to the history.
	instructions := strings.Index(last, "## TASK\n")
	run := strings.Index(last, "## WHAT YOU HAVE ALREADY READ")
	t.Logf("explicit marks: instructions %d bytes, run %d bytes", instructions, run)
	if shared := commonPrefix(prompts[promptSizeRounds-2], last); shared < len(last)*4/5 || shared < run {
		t.Errorf("round %d shares %d of %d bytes with the round before", promptSizeRounds, shared, len(last))
	}
}
