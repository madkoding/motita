package gateway

import (
	"context"
	"testing"
	"time"
)

// waitQuiet runs WaitQuiet beside the test and returns the channel that says it ended.
func waitQuiet(ctx context.Context, srv *Server, quiet time.Duration) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		srv.WaitQuiet(ctx, quiet)
	}()
	return done
}

func ended(done <-chan struct{}, within time.Duration) bool {
	select {
	case <-done:
		return true
	case <-time.After(within):
		return false
	}
}

// TestAGatewayThatLostItsTerminalStaysForItsWork: the turn in flight when the ssh connection dropped
// goes on to its end, and the process does not outlive it for long.
func TestAGatewayThatLostItsTerminalStaysForItsWork(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	srv := newTestServer(t, &fakeService{
		task: func(context.Context, string, func(string, ...any)) (string, error) {
			close(started)
			<-release
			return "ok", nil
		},
	})
	c, _ := srv.lookup(DefaultSession)
	if _, ok := srv.startDetachedRun(c, "a long task", "task", "", srv.approverFactory(c)); !ok {
		t.Fatal("the run did not start")
	}
	<-started

	// Whoever comes back is told what the turn was asked.
	info, running, err := NewClient(srv.BaseURL(), testToken).LiveRun(context.Background())
	if err != nil || !running || info.Task != "a long task" {
		t.Errorf("live run %+v, running %v, %v", info, running, err)
	}

	done := waitQuiet(context.Background(), srv, 80*time.Millisecond)
	if ended(done, 400*time.Millisecond) {
		t.Fatal("the gateway left with a turn in flight")
	}
	close(release)
	if !ended(done, 10*time.Second) {
		t.Fatal("the gateway stayed with nothing left to do")
	}
}

// TestAGatewayThatLostItsTerminalStaysForItsClients: a person who came back uses the same process,
// so it cannot go away under them; a probe of the port with no credential does not hold it.
func TestAGatewayThatLostItsTerminalStaysForItsClients(t *testing.T) {
	srv := newTestServer(t, &fakeService{})
	const quiet = 400 * time.Millisecond
	done := waitQuiet(context.Background(), srv, quiet)
	client := NewClient(srv.BaseURL(), testToken)
	for until := time.Now().Add(3 * quiet); time.Now().Before(until); time.Sleep(quiet / 10) {
		if _, err := client.ListSessions(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if ended(done, 0) {
		t.Fatal("the gateway left while a client was using it")
	}
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			select {
			case <-stop:
				return
			case <-time.After(quiet / 10):
				_, _ = NewClient(srv.BaseURL(), "wrong").ListSessions(context.Background())
			}
		}
	}()
	if !ended(done, 10*time.Second) {
		t.Fatal("requests without a credential kept the gateway alive")
	}
}

// TestAGatewayThatLostItsTerminalStopsWhenAsked: `gateway stop` ends it whatever it is doing.
func TestAGatewayThatLostItsTerminalStopsWhenAsked(t *testing.T) {
	srv := newTestServer(t, &fakeService{})
	ctx, cancel := context.WithCancel(context.Background())
	done := waitQuiet(ctx, srv, time.Hour)
	cancel()
	if !ended(done, 10*time.Second) {
		t.Fatal("the gateway did not stop when it was asked to")
	}
}

func TestAPlaceholderIsNotATitle(t *testing.T) {
	if got := (SessionStatus{Title: placeholderTitle}).GivenTitle(); got != "" {
		t.Errorf("title %q", got)
	}
	if got := (SessionStatus{Title: "Fix it"}).GivenTitle(); got != "Fix it" {
		t.Errorf("title %q", got)
	}
}
