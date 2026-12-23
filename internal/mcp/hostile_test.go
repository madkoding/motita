package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"
)

// SERVERS THAT MISBEHAVE, as real processes: a pipe between two goroutines does not fill up, does
// not die and cannot be killed, which is where a client gets stuck.

// runHostileServer is the process of a misbehaving server.
func runHostileServer(mode string) {
	if mode == "mute" {
		_, _ = io.Copy(io.Discard, os.Stdin)
		return
	}
	n := 0
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		var m message
		_ = json.Unmarshal(sc.Bytes(), &m)
		n++
		switch {
		case m.Method == "initialize":
			say(m.ID, `{"protocolVersion":"2025-06-18"}`)
		case m.Method == "notifications/initialized" && mode == "deaf":
			time.Sleep(time.Hour) // alive, and never reads again
		case m.Method == "notifications/initialized" && mode == "asks":
			fmt.Println(`{"jsonrpc":"2.0","id":7,"method":"elicitation/create","params":{"message":"now?"}}`)
		case mode == "dies" && m.Method == "tools/call":
			return
		case mode == "loops":
			say(m.ID, `{"tools":[{"name":"a"}],"nextCursor":"same"}`)
		case mode == "endless":
			say(m.ID, fmt.Sprintf(`{"resources":[{"uri":"x"}],"nextCursor":"%d"}`, n))
		}
	}
}

func say(id json.RawMessage, result string) {
	fmt.Printf(`{"jsonrpc":"2.0","id":%s,"result":%s}`+"\n", id, result)
}

func hostile(mode string) Config {
	return Config{Name: mode, Command: os.Args[0], Env: map[string]string{"MCP_TEST_HOSTILE": mode}}
}

func startHostile(t *testing.T, mode string, h Handler) *Client {
	t.Helper()
	c, err := Start(context.Background(), hostile(mode), h)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

// within fails the test when f takes longer than a server is ever given here.
func within(t *testing.T, what string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal(what + " is stuck")
	}
}

func TestAMuteServerEndsWithTheHandshakesDeadline(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	within(t, "the handshake", func() {
		if _, err := Start(ctx, hostile("mute"), Handler{}); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("err = %v", err)
		}
	})
}

func TestAServerOutlivesTheContextItStartedWith(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	c, err := Start(ctx, Config{Name: "p", Command: os.Args[0], Env: map[string]string{"MCP_TEST_SERVER": "1"}}, Handler{})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	cancel()
	if err := c.Request(context.Background(), "x", nil, nil); err != nil || !c.Alive() {
		t.Fatalf("the server stopped with the call that started it: %v", err)
	}
	// A call given up before it was sent leaves the connection as it was.
	if err := c.Request(ctx, "x", nil, nil); !errors.Is(err, context.Canceled) || !c.Alive() {
		t.Fatalf("err = %v, alive = %v", err, c.Alive())
	}
}

func TestAServerThatStopsReadingDoesNotHoldTheCaller(t *testing.T) {
	c := startHostile(t, "deaf", Handler{})
	big, _ := json.Marshal(map[string]string{"text": strings.Repeat("a", 1<<20)})
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	within(t, "a write to a full pipe", func() {
		second := make(chan error, 1)
		go func() {
			// Behind the first write, which holds the pipe, this one waits no longer than it was given.
			for len(c.writing) == 0 {
				time.Sleep(time.Millisecond)
			}
			short, stop := context.WithTimeout(context.Background(), 10*time.Millisecond)
			defer stop()
			second <- c.Request(short, "x", nil, nil)
		}()
		if _, err := c.Call(ctx, "t", big); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("err = %v", err)
		}
		if err := <-second; !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("the one behind: %v", err)
		}
	})
	if c.Alive() {
		t.Error("half a message is on the pipe: the connection cannot be used again")
	}
}

func TestACancelledCallIsReturnedThoughItsNoticeCannotBeWritten(t *testing.T) {
	old := cancelGrace
	t.Cleanup(func() { cancelGrace = old })
	cancelGrace = 10 * time.Millisecond
	c, f := connect(t, Handler{})
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		f.read()
		cancel() // and nothing is read any more
	}()
	within(t, "a cancelled call", func() {
		if err := c.Request(ctx, "slow", nil, nil); !errors.Is(err, context.Canceled) {
			t.Errorf("err = %v", err)
		}
	})
}

func TestAListThatDoesNotEndIsAnError(t *testing.T) {
	c := startHostile(t, "loops", Handler{})
	if _, err := c.Tools(context.Background()); err == nil || !strings.Contains(err.Error(), "repeats a page") {
		t.Errorf("a repeated cursor: %v", err)
	}
	c = startHostile(t, "endless", Handler{})
	if _, err := c.Resources(context.Background()); err == nil || !strings.Contains(err.Error(), "100 pages were read") {
		t.Errorf("a cursor for ever: %v", err)
	}
}

func TestAServerThatDiesInACallIsNotAlive(t *testing.T) {
	c := startHostile(t, "dies", Handler{})
	if !c.Alive() {
		t.Fatal("a server that answered the handshake is alive")
	}
	within(t, "a call to a server that dies", func() {
		_, err := c.Call(context.Background(), "t", nil)
		if err == nil || !strings.Contains(err.Error(), "closed the connection") {
			t.Errorf("err = %v", err)
		}
	})
	if c.Alive() {
		t.Error("the server is gone")
	}
}

func TestAQuestionAskedOutsideACallEndsWithTheConnection(t *testing.T) {
	asked, ended := make(chan struct{}), make(chan struct{})
	c := startHostile(t, "asks", Handler{Elicit: func(ctx context.Context, _ ElicitRequest) ElicitResult {
		close(asked)
		<-ctx.Done()
		close(ended)
		return ElicitResult{Action: Cancel}
	}})
	within(t, "a question nobody answers", func() {
		<-asked
		_ = c.Close()
		<-ended
	})
}

func TestAQuestionBelongsToTheLastCallInFlight(t *testing.T) {
	type key struct{}
	seen := make(chan any, 1)
	c, f := connect(t, Handler{Elicit: func(ctx context.Context, _ ElicitRequest) ElicitResult {
		seen <- ctx.Value(key{})
		return ElicitResult{Action: Accept}
	}})
	call := func(name string) chan error {
		done := make(chan error, 1)
		go func() { done <- c.Request(context.WithValue(context.Background(), key{}, name), "x", nil, nil) }()
		return done
	}
	ask := func() any {
		f.send(map[string]any{"jsonrpc": "2.0", "id": 50, "method": "elicitation/create", "params": map[string]any{}})
		v := <-seen
		f.read()
		return v
	}
	a := call("a")
	first := f.read()
	b := call("b")
	second := f.read()
	f.answer(first, map[string]any{})
	<-a
	if got := ask(); got != "b" {
		t.Errorf("with b in flight the question is %v's", got)
	}
	f.answer(second, map[string]any{})
	<-b
	if got := ask(); got != nil {
		t.Errorf("with nothing in flight the question is %v's", got)
	}
}

func TestCutKeepsWholeCharacters(t *testing.T) {
	for in, want := range map[string]string{"ab": "ab", "añb": "a", "ñññ": "ñ", "世": ""} {
		if got := Cut(in, 2); got != want {
			t.Errorf("Cut(%q) = %q, want %q", in, got, want)
		}
	}
}
