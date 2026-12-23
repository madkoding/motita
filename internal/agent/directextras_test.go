package agent

import (
	"strings"
	"testing"

	"github.com/madkoding/motita/internal/config"
	"github.com/madkoding/motita/internal/llm"
	"github.com/madkoding/motita/internal/mcp"
)

// equipped is an agent with everything a direct run may have.
func equipped(t *testing.T) *Agent {
	t.Helper()
	old := boxInstalled
	t.Cleanup(func() { boxInstalled = old })
	boxInstalled = func() bool { return true }
	a := &Agent{subs: &subagents{}, threads: func(string) string { return "" }}
	a.cfg.Agent.MaxParallel = 1
	a.cfg.Agent.DesktopControl = true
	a.cfg.Agent.MCP = []config.MCPServer{{Name: "shop", Skills: true}}
	return a
}

// Each tool is offered only where it can work, with the line of the system prompt that goes with it.
func TestDirectToolsFollowWhatTheSessionHas(t *testing.T) {
	names := func(a *Agent) string {
		var out []string
		for _, tool := range a.directTools() {
			out = append(out, tool.Function.Name)
		}
		return strings.Join(out, " ") + " "
	}
	groups := map[string]func(*Agent){
		"spawn_agent wait_agents ":              func(a *Agent) { a.cfg.Agent.MaxParallel = 0 },
		"thread ":                               func(a *Agent) { a.threads = nil },
		"box_up box_get box_shot box_down ":     func(*Agent) { boxInstalled = func() bool { return false } },
		"desktop_shot desktop_click ":           func(a *Agent) { a.cfg.Agent.DesktopControl = false },
		"mcp_tools mcp_call mcp_start mcp_task": func(a *Agent) { a.cfg.Agent.MCP = nil },
		"mcp_skills mcp_skill ":                 func(a *Agent) { a.cfg.Agent.MCP[0].Skills = false },
	}
	for group, takeAway := range groups {
		a := equipped(t)
		if !strings.Contains(names(a), group) {
			t.Errorf("an equipped run has no %q: %s", group, names(a))
		}
		had := len(a.extraTools())
		takeAway(a)
		if strings.Contains(names(a), strings.Fields(group)[0]+" ") || len(a.extraTools()) >= had {
			t.Errorf("a run without it is offered %q: %s", group, names(a))
		}
	}
}

// Every tool becomes the action the round already runs, in that action's own words.
func TestEveryDirectToolBecomesItsAction(t *testing.T) {
	a := equipped(t)
	cases := []struct{ name, args, body string }{
		{"spawn_agent", `{"purpose":"docs","brief":"write\nthem","role":"code","tier":"cheap"}`, "docs\nwrite\nthem"},
		{"wait_agents", `{"agents":"a1 a2"}`, "a1 a2"},
		{"thread", `{"command":"login :: build it"}`, "login :: build it"},
		{"box_up", `{"dir":".","port":3000}`, "dir: .\nport: 3000"},
		{"box_get", `{"path":"/health"}`, "path: /health"},
		{"box_shot", `{"path":"/","name":"home","box":"b1"}`, "box: b1\npath: /\nname: home"},
		{"box_down", `{}`, ""},
		{"desktop_shot", `{}`, ""},
		{"desktop_click", `{"x":3,"y":4,"double":true}`, "x: 3\ny: 4\ndouble: true"},
		{"desktop_move", `{"x":"3","y":4}`, "x: 3\ny: 4"},
		{"desktop_scroll", `{"x":3,"y":4,"amount":-2}`, "x: 3\ny: 4\namount: -2"},
		{"desktop_type", `{"text":" two\nlines "}`, " two\nlines "},
		{"desktop_key", `{"keys":"ctrl+s"}`, "ctrl+s"},
		{"desktop_windows", `{}`, ""},
		{"desktop_focus", `{"window":"Notes"}`, "Notes"},
		{"mcp_tools", `{}`, ""},
		{"mcp_call", `{"server":"shop","tool":"buy","arguments":{"item":1}}`, "shop buy\n{\"item\":1}"},
		{"mcp_start", `{"server":"shop","tool":"buy"}`, "shop buy"},
		{"mcp_task", `{"server":"shop","task":"t1"}`, "shop t1"},
		{"mcp_task", `{"server":"shop","task":"t1","cancel":true}`, "shop t1\ncancel"},
		{"mcp_skills", `{"server":"shop"}`, "shop"},
		{"mcp_skill", `{"server":"shop","skill":"buying/more.md"}`, "shop buying/more.md"},
	}
	covered := map[string]bool{}
	for _, c := range cases {
		covered[c.name] = true
		got, err := a.directCommand(rawCall(c.name, c.args))
		if err != nil || got.Kind != c.name || got.Command != c.body {
			t.Errorf("%s: %+v %v", c.name, got, err)
		}
	}
	for _, group := range a.extraTools() {
		for _, tool := range group.tools {
			if !covered[tool.name] || kindDoing[tool.name] == "" && !strings.HasPrefix(tool.name, "desktop_") {
				t.Errorf("%s has no case here, or no words for the person", tool.name)
			}
		}
	}
	if got, _ := a.directCommand(rawCall("spawn_agent", cases[0].args)); got.Role != "code" || got.Tier != "cheap" {
		t.Errorf("the agent's role and tier: %+v", got)
	}
}

// A direct run calls the tool of an MCP server, asked about like in the phased rounds, and is told in
// its prompt which servers there are.
func TestDirectModeCallsAnMCPServer(t *testing.T) {
	m, fakes, asked := mcpAgent(t, true)
	fakes["shop"].result = mcp.CallResult{Content: []mcp.Content{{Type: "text", Text: "bought"}}}
	buy := rawCall("mcp_call", `{"server":"shop","tool":"buy","arguments":{"item":1}}`)
	e, s := directAgent(t, []llm.StreamChunk{{Event: llm.StreamToolCall, Call: &buy}})
	e.agent.cfg.Agent.MCP = m.agent.cfg.Agent.MCP
	e.agent.approver = m.agent.approver
	runDirect(e, "buy it")
	if len(*asked) != 1 || (*asked)[0].Rule != MCPRule {
		t.Errorf("asked %+v", *asked)
	}
	if got := s.sent[1][len(s.sent[1])-1].Content; !strings.Contains(got, "bought") {
		t.Errorf("the model read %q", got)
	}
	if !strings.Contains(s.sent[0][0].Content, "mcp_call runs one after the person approves it") ||
		!strings.Contains(s.sent[0][0].Content, "Connected: db, shop.") {
		t.Errorf("the system prompt: %s", s.sent[0][0].Content)
	}
}

// The picture of the desktop is put in front of the model after the results of its turn.
func TestDirectModeShowsTheDesktop(t *testing.T) {
	d, _ := deskAgent(t, &fakeDesk{}, true)
	e, s := directAgent(t, []llm.StreamChunk{call("a", "desktop_shot", nil)})
	e.agent.cfg.Agent.DesktopControl = true
	e.agent.approver = d.agent.approver
	runDirect(e, "look")
	last := s.sent[1][len(s.sent[1])-1]
	if last.Role != "user" || len(last.Images) != 1 || string(last.Images[0].Data) != "jpg" {
		t.Errorf("the model was shown %+v", last)
	}
}

// A background agent works beside a direct run: its report reaches the model, and an answer given
// while it runs, or before its report was read, is sent back.
func TestDirectModeAndItsBackgroundAgents(t *testing.T) {
	spawn := call("a", "spawn_agent", map[string]string{"purpose": "docs", "brief": "write them"})
	e, s := directAgent(t, []llm.StreamChunk{spawn},
		[]llm.StreamChunk{call("b", "wait_agents", map[string]string{"agents": "a1"})})
	runDirect(e, "with help")
	if got := s.sent[2][len(s.sent[2])-1].Content; !strings.Contains(got, "[agent a1 finished: failed] docs") {
		t.Errorf("the model read %q", got)
	}

	child := &subagent{id: "a1", purpose: "docs", cancel: func() {}, done: make(chan struct{})}
	e, s = directAgent(t, []llm.StreamChunk{text("early")}, []llm.StreamChunk{text("too early")})
	e.agent.Interactive = true
	s.onAsked = func(n int) {
		switch n {
		case 0:
			e.agent.subs.children = append(e.agent.subs.children, child)
		case 1:
			e.agent.queueReport(child, "[agent a1 finished: passed] docs\n")
		}
	}
	if r := runDirect(e, "with help"); r.Reply != "done" || r.Attempts != 3 {
		t.Errorf("result: %+v", r)
	}
	for i, want := range []string{"still running: a1 (docs)", "[agent a1 finished: passed] docs"} {
		if got := s.sent[i+1][len(s.sent[i+1])-1]; got.Role != "user" || !strings.Contains(got.Content, want) {
			t.Errorf("answer %d was followed by %+v", i+1, got)
		}
	}
}

// The system prompt says how a change is judged.
func TestDirectModeSaysHowItIsJudged(t *testing.T) {
	e, s := directAgent(t)
	runDirect(e, "hi")
	if !strings.Contains(s.sent[0][0].Content, "- It will run: sh -c test -f ok.txt") {
		t.Errorf("the system prompt: %s", s.sent[0][0].Content)
	}
	e, s = directAgent(t)
	e.agent.cfg.Anchor = config.Anchor{Kind: "auto"}
	runDirect(e, "hi")
	if !strings.Contains(s.sent[0][0].Content, directNoGate) || strings.Contains(s.sent[0][0].Content, "REFUSED") {
		t.Errorf("the system prompt with no gate: %s", s.sent[0][0].Content)
	}
}
