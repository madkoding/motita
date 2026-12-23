package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/madkoding/motita/internal/config"
	"github.com/madkoding/motita/internal/mcp"
)

// countStarts replaces startMCP with one that counts and answers what start returns.
func countStarts(t *testing.T, start func(ctx context.Context) (mcpClient, error)) *atomic.Int32 {
	t.Helper()
	old := startMCP
	t.Cleanup(func() { startMCP = old })
	n := &atomic.Int32{}
	startMCP = func(ctx context.Context, _ mcp.Config, _ mcp.Handler) (mcpClient, error) {
		n.Add(1)
		return start(ctx)
	}
	return n
}

// TestAServerThatNeverAnswersDoesNotHoldTheRun: a real program that never says a word is given up on
// when the run is stopped, and when its time is up, and never keeps the run from ending.
func TestAServerThatNeverAnswersDoesNotHoldTheRun(t *testing.T) {
	e := fileAgent(t)
	t.Setenv("HOME", t.TempDir())
	e.agent.cfg.Agent.MCP = []config.MCPServer{{Name: "mute", Command: "sleep", Args: []string{"60"}}}
	old := mcpStartTimeout
	t.Cleanup(func() { mcpStartTimeout = old })

	stopped, stop := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer stop()
	out, _ := e.agent.mcpTools(stopped, "mute")
	if !strings.Contains(out, "[failed: ") || strings.Contains(out, "did not start within") {
		t.Errorf("stopped: %q", out)
	}
	mcpStartTimeout = 50 * time.Millisecond
	out, _ = e.agent.mcpTools(context.Background(), "mute")
	if !strings.Contains(out, "[failed: the server mute did not start within 50ms]") {
		t.Errorf("late: %q", out)
	}
	e.agent.closeMCP()
}

func TestAServerIsStartedOnceAndDoesNotHoldTheOthers(t *testing.T) {
	e := fileAgent(t)
	t.Setenv("HOME", t.TempDir())
	slow, quick := config.MCPServer{Name: "slow"}, config.MCPServer{Name: "quick"}
	release, client := make(chan struct{}), &fakeMCP{}
	n := countStarts(t, func(context.Context) (mcpClient, error) {
		<-release
		return client, nil
	})
	got := make(chan mcpClient, 2)
	for range 2 {
		go func() {
			c, _ := e.agent.mcpConnect(context.Background(), slow)
			got <- c
		}()
	}
	for n.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	// One that waits for the start of another call's is stopped with its own turn.
	stopped, stop := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer stop()
	if _, err := e.agent.mcpConnect(stopped, slow); err == nil {
		t.Error("a stopped wait for a start ends")
	}
	// Meanwhile the state is free, and another server can start.
	_ = e.agent.takeUnanswered()
	startMCP = func(context.Context, mcp.Config, mcp.Handler) (mcpClient, error) { return &fakeMCP{}, nil }
	if _, err := e.agent.mcpConnect(context.Background(), quick); err != nil {
		t.Fatal(err)
	}
	close(release)
	if a, b := <-got, <-got; a != client || b != client || n.Load() != 1 {
		t.Fatalf("%v %v, %d starts", a, b, n.Load())
	}
}

func TestAServerThatStoppedIsStartedAgain(t *testing.T) {
	e, fakes, _ := mcpAgent(t, true)
	shop := fakes["shop"]
	_, _ = box(e, "mcp_call", "shop buy")
	shop.dead = true
	countStarts(t, func(context.Context) (mcpClient, error) { return &fakeMCP{}, nil })
	if out, _ := box(e, "mcp_call", "shop buy"); strings.Contains(out, "failed") {
		t.Fatalf("%q", out)
	}
	if shop.closed != 1 || len(shop.calls) != 1 {
		t.Fatalf("the one that stopped: closed %d, calls %v", shop.closed, shop.calls)
	}
}

func TestTheQuestionSaysHowMuchOfTheArgumentsIsNotShown(t *testing.T) {
	e, _, asked := mcpAgent(t, true)
	long := `{"a": "` + strings.Repeat("ñ", mcpArgsShown) + `"}`
	_, _ = box(e, "mcp_call", "shop buy\n"+long)
	line := (*asked)[0].Command
	if !strings.HasSuffix(line, "ñ... [the last 1006 characters of the arguments are not shown]") {
		t.Fatalf("%q", line[len(line)-90:])
	}
}

// TestAServerDoesNotStartInTheRepository: what a launcher finds in the directory it starts in is what
// runs, so a repository is that directory only when the person says so.
func TestAServerDoesNotStartInTheRepository(t *testing.T) {
	e := fileAgent(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	old := startMCP
	t.Cleanup(func() { startMCP = old })
	in := ""
	startMCP = func(_ context.Context, cfg mcp.Config, _ mcp.Handler) (mcpClient, error) {
		in = cfg.Dir
		return &fakeMCP{}, nil
	}
	own := filepath.Join(home, ".motita", "mcp")
	for dir, want := range map[string]string{"": own, "workspace": e.agent.cfg.Agent.WorkspaceDir, "/srv": "/srv"} {
		if _, err := e.agent.mcpConnect(context.Background(), config.MCPServer{Name: "s" + dir, Dir: dir}); err != nil {
			t.Fatal(err)
		}
		if in != want {
			t.Errorf("dir %q starts in %q, want %q", dir, in, want)
		}
	}
	if st, err := os.Stat(own); err != nil || !st.IsDir() {
		t.Errorf("motita's own directory is there to start in: %v", err)
	}
	t.Setenv("HOME", "")
	_, err := e.agent.mcpConnect(context.Background(), config.MCPServer{Name: "x"})
	if err == nil || !strings.Contains(err.Error(), "set its dir") {
		t.Errorf("without a home: %v", err)
	}
}
