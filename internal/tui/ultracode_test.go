package tui

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/madkoding/motita/internal/agent"
	"github.com/madkoding/motita/internal/config"
	"github.com/madkoding/motita/internal/llm"
	"github.com/madkoding/motita/internal/logx"
	"github.com/madkoding/motita/internal/sandbox"
	taskpkg "github.com/madkoding/motita/internal/task"
)

// ultraRunner remembers whether each task was asked for with ultracode.
type ultraRunner struct {
	fakeRunner
	ultra bool
}

func (u *ultraRunner) RunTask(ctx context.Context, task string, progress func(string, ...any)) (string, error) {
	u.ultra = agent.UltracodeAsked(ctx)
	return u.fakeRunner.RunTask(ctx, task, progress)
}

func ultraTUI(r *ultraRunner) *TUI {
	tu := newFakeTUI("", &r.fakeRunner)
	tu.Runner, tu.Width, tu.Height = r, 160, 30
	return tu
}

// On and off, the state is said in words, with what it costs, and stays on the bar while it is on.
func TestUltracodeCommandTurnsItOnAndOff(t *testing.T) {
	r := &ultraRunner{}
	tu := ultraTUI(r)
	on := func() bool { return r.Config().Agent.Ultracode }
	for _, step := range []struct {
		typed string
		on    bool
	}{
		{"/ultracode on", true}, {"/ultracode off", false}, {"/ultracode", true}, {"/ultracode", false},
		{"/effort ultracode", true}, {"/effort ultracode off", false}, {"/reasoning ultracode", true},
	} {
		press(tu, step.typed+enter)
		if on() != step.on {
			t.Errorf("after %q it is %v", step.typed, on())
		}
		if bar := strings.Contains(screenOf(tu), "(/ultracode off)"); bar != step.on {
			t.Errorf("after %q the bar shows it: %v", step.typed, bar)
		}
	}
	said := messagesOf(tu)
	if !strings.Contains(said, "uses many more tokens") || !strings.Contains(said, "ultracode is off") {
		t.Errorf("messages %q", said)
	}

	// In the list of levels it is one more row, which turns it the other way.
	press(tu, "/reasoning"+enter)
	if !strings.Contains(screenOf(tu), "Choose it to turn it off") {
		t.Errorf("the list:\n%s", screenOf(tu))
	}
	press(tu, down+enter)
	if on() {
		t.Error("chosen from the list it must turn off")
	}

	r.cfg.Agent.MaxParallel = 0
	press(tu, "/ultracode on"+enter)
	if !strings.Contains(messagesOf(tu), "agent.max_parallel is 0") {
		t.Error("nothing says that no agent can start")
	}
}

// One task: by the command or by the word, in every mode, and never the task after it.
func TestUltracodeForOneTask(t *testing.T) {
	for _, tc := range []struct {
		typed, task string
		ultra       bool
	}{
		{"/task\n/ultracode fix the login", "fix the login", true},
		{"/task\n/ultracode fix the login\n\nfix the logout", "fix the logout", false},
		{"/task\nfix it with ultracode", "fix it with ultracode", true},
		{"/plan\n/ultracode fix the login", "fix the login", true},
		{"/auto\nhow does the login work? ultracode", "how does the login work? ultracode", true},
		{"/goal /ultracode ship it", "/goal ship it", true},
		{"/goal ship it with ultracode", "/goal ship it with ultracode", true},
	} {
		r := &ultraRunner{}
		tu := newFakeTUI(tc.typed+"\n\nq\n", &r.fakeRunner)
		tu.Runner = r
		tu.Run(context.Background())
		if r.lastTask != tc.task || r.ultra != tc.ultra {
			t.Errorf("%q ran %q with ultracode %v", tc.typed, r.lastTask, r.ultra)
		}
	}
	r := &fakeRunner{planAnswer: "it is a login"}
	tu := newFakeTUI("/plan\nwhat is this? ultracode\n\nq\n", r)
	tu.Run(context.Background())
	if !r.planCalled || r.taskCalled || !strings.Contains(messagesOf(tu), "in Plan mode this is answered as usual") {
		t.Errorf("Plan mode: plan=%v task=%v, messages %q", r.planCalled, r.taskCalled, messagesOf(tu))
	}
}

// A turn with ultracode runs on engines raised above high, each raised once, and the short calls
// stay as they are.
func TestUltracodeRaisesTheEngines(t *testing.T) {
	cfg := config.Default()
	cfg.LLM.Provider, cfg.LLM.APIKey = "openai", "k"
	cfg.LLM.Reasoning = config.Reasoning{Enabled: true, Level: "high"}
	own, err := llm.New(cfg.LLM, logx.Global())
	if err != nil {
		t.Fatal(err)
	}
	r := NewAppRunner(&bytes.Buffer{}, &bytes.Buffer{}, cfg, own, nil, logx.Global())
	var ran config.Config
	var engine *llm.Client
	r.newAgent = func(c config.Config, _ *logx.Logger, e *llm.Client, _ *sandbox.Sandbox, _ taskpkg.Source, _ bool) AgentRunner {
		ran, engine = c, e
		return &fakeAgent{}
	}
	run := func(ctx context.Context) {
		t.Helper()
		if _, err := r.RunTask(ctx, "fix it", func(string, ...any) {}); err != nil {
			t.Fatal(err)
		}
	}
	run(context.Background())
	if ran.Agent.Ultracode || engine != own {
		t.Error("a plain turn runs with ultracode")
	}
	run(agent.WithUltracode(context.Background()))
	if !ran.Agent.Ultracode || engine == own || r.Config().Agent.Ultracode {
		t.Error("the turn that asked for it does not have it, or the session kept it")
	}
	r.SetUltracode(true)
	run(context.Background())
	if !ran.Agent.Ultracode || engine == own {
		t.Error("the session's setting does not reach the turn")
	}

	up := raised(func(string) *llm.Client { return own })
	if up(config.TaskReview) == own || up(config.TaskReview) != up(config.TaskResearch) || up(config.TaskSummary) != own {
		t.Error("the engines are not raised once each, or the short calls are raised too")
	}
	if none := raised(func(string) *llm.Client { return nil }); none(config.TaskReview) != nil {
		t.Error("no engine stays none")
	}
}
