package tui

import (
	"context"
	"strings"
	"testing"
	"time"
)

// "/plan look at the login" switched the mode and dropped the request: the text after the name of a
// mode is a message for that mode.

// ranWith waits until the runner was given a prompt, and returns it with the kind of turn it got.
func ranWith(t *testing.T, runner *fakeRunner) (task, plan string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		runner.mu.Lock()
		task, plan = runner.lastTask, runner.lastPrompt
		runner.mu.Unlock()
		if task != "" || plan != "" {
			return task, plan
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("nothing was sent")
	return "", ""
}

func TestTheTextAfterAModeIsSentInThatMode(t *testing.T) {
	for _, tc := range []struct {
		line       string
		from, want Screen
		task, plan string
	}{
		{"/plan Look at the Login", ScreenTask, ScreenPlan, "", "Look at the Login"},
		{"/p Look at the Login", ScreenTask, ScreenPlan, "", "Look at the Login"},
		{"/task  how does it work ", ScreenPlan, ScreenTask, "how does it work", ""},
		{"/auto fix the login", ScreenPlan, ScreenAuto, "fix the login", ""},
		{"/auto how does the login work?", ScreenTask, ScreenAuto, "", "how does the login work?"},
	} {
		t.Run(tc.line, func(t *testing.T) {
			tu, runner, _ := goalTUI(t)
			tu.setScreen(tc.from)
			if handled, quit := tu.handleShortcut(context.Background(), tc.line); !handled || quit {
				t.Fatalf("handled = %v, quit = %v", handled, quit)
			}
			if tu.screen != tc.want {
				t.Errorf("screen = %v, want %v", tu.screen, tc.want)
			}
			if task, plan := ranWith(t, runner); task != tc.task || plan != tc.plan {
				t.Errorf("task = %q, plan = %q; want %q and %q", task, plan, tc.task, tc.plan)
			}
		})
	}
}

func TestAModeAloneOnlySwitches(t *testing.T) {
	for line, want := range map[string]Screen{"/plan": ScreenPlan, "/task ": ScreenTask, "/auto": ScreenAuto} {
		tu, runner, _ := goalTUI(t)
		tu.handleShortcut(context.Background(), line)
		if tu.screen != want || len(tu.messages) != 0 || runner.taskCalled || runner.planCalled {
			t.Errorf("%q: screen = %v, messages = %v", line, tu.screen, tu.messages)
		}
	}
}

// While a turn runs the text goes where any other message goes: to that turn, or to the queue. It
// must not start a second turn over the first.
func TestTheTextAfterAModeWaitsForTheTurnInFlight(t *testing.T) {
	tu, runner, _ := goalTUI(t)
	inFlight := &turn{}
	tu.current = inFlight
	tu.handleShortcut(context.Background(), "/plan and the tests")
	if tu.current != inFlight || tu.queued != "and the tests" || runner.planCalled {
		t.Errorf("queued = %q, plan started = %v", tu.queued, runner.planCalled)
	}
	if !strings.Contains(lastMessage(tu), "and the tests") {
		t.Errorf("the conversation must say what waits, got %q", lastMessage(tu))
	}
}

// The popup teaches the form, and Enter on the bare command still only switches.
func TestTheModesOfferTheirText(t *testing.T) {
	for _, c := range commands {
		if c.Name == "/plan" || c.Name == "/task" || c.Name == "/auto" {
			if c.Arg != "[text]" {
				t.Errorf("%s shows %q, want its optional text", c.Name, c.Arg)
			}
		}
	}
	if _, line, _ := tu_caller("/pla\n"); strings.TrimSpace(line) != "/plan" {
		t.Errorf("line = %q, want the bare command sent", line)
	}
}
