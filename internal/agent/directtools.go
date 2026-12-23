package agent

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/madkoding/motita/internal/llm"
)

// THE TOOLS OF DIRECT MODE. Each is a native function whose call becomes one action of a round, so
// everything a phased action goes through (policy, approvals, sandbox, guards) applies to it. A call
// is checked here first: an argument the model left out is said by name and nothing runs, because
// taking it as empty text is how a file is emptied by a call that forgot its content.

// directTool is one function direct mode offers.
type directTool struct {
	name, desc string
	args       []directArg
	// action turns the arguments, checked already, into what the round runs; the kind and the
	// description are filled in by directCommand.
	action func(in map[string]string) Command
}

// directArg is one argument of a tool.
type directArg struct {
	name, desc string
	// kind is its JSON type; empty is string.
	kind string
	// blank says an empty text means something (an empty file, a deletion), and optional that the
	// argument may be left out.
	blank, optional bool
	// line says it is one line of the action's text, so it cannot hold a line break.
	line bool
}

// pathArg is the file a file tool writes.
var pathArg = directArg{name: "path", desc: "relative to the working directory", line: true}

// commandOf makes an action of the argument that is its whole command.
func commandOf(name string) func(map[string]string) Command {
	return func(in map[string]string) Command { return Command{Command: in[name]} }
}

// baseTools are the tools of every direct run.
var baseTools = []directTool{
	{name: "shell", desc: "Run one command line in the working directory and get its output and exit status.",
		args: []directArg{{name: "command", desc: "the exact command line"}},
		action: func(in map[string]string) Command {
			return Command{Kind: "command", Command: in["command"]}
		}},
	{name: "write_file", desc: "Create or replace a file with exactly this content.",
		args: []directArg{pathArg, {name: "content", desc: "the whole file", blank: true}},
		action: func(in map[string]string) Command {
			return Command{Command: in["path"] + "\n" + in["content"]}
		}},
	{name: "edit_file", desc: "Replace text that appears exactly once in a file.",
		args: []directArg{pathArg, {name: "search", desc: "the exact current text, indentation included"},
			{name: "replace", desc: "the new text", blank: true}},
		action: func(in map[string]string) Command {
			return Command{Command: in["path"], edit: &fileEdit{search: in["search"], replace: in["replace"]}}
		}},
	{name: "recall", desc: "Look up the person's memory, the procedures, this project's lessons or earlier turns. " +
		"Start with in:memory, in:procedures, in:project or in:conversation to look in one place, " +
		"and open: <name> to read one in full.",
		args: []directArg{{name: "query", desc: "what to look for"}}, action: commandOf("query")},
	{name: "remember", desc: "Keep something a later session needs: 'entry :: markdown' in the memory, " +
		"'in:procedures name :: the procedure', or 'in:project the fact'.",
		args: []directArg{{name: "text", desc: "what to keep, in the forms above"}}, action: commandOf("text")},
}

// describeArg is what every tool takes besides its own arguments.
var describeArg = directArg{name: "description", optional: true,
	desc: "3 to 8 words in the person's language: what this call is for"}

// directSet is every tool this run has.
func (a *Agent) directSet() []directTool {
	set := slices.Clone(baseTools)
	for _, group := range a.extraTools() {
		set = append(set, group.tools...)
	}
	return set
}

// directTools are the run's tools as the engine is told of them.
func (a *Agent) directTools() []llm.Tool {
	set := a.directSet()
	tools := make([]llm.Tool, 0, len(set))
	for _, t := range set {
		tools = append(tools, t.schema())
	}
	return tools
}

// schema is the tool as a function definition.
func (t directTool) schema() llm.Tool {
	props, required := map[string]any{}, []string{}
	for _, arg := range append([]directArg{describeArg}, t.args...) {
		kind := arg.kind
		if kind == "" {
			kind = "string"
		}
		props[arg.name] = map[string]any{"type": kind, "description": arg.desc}
		if !arg.optional {
			required = append(required, arg.name)
		}
	}
	return llm.Tool{Type: "function", Function: llm.FunctionDef{Name: t.name, Description: t.desc,
		Parameters: map[string]any{"type": "object", "properties": props, "required": required}}}
}

// directCommand turns a tool call into the action a round runs.
func (a *Agent) directCommand(tc llm.ToolCall) (Command, error) {
	set := a.directSet()
	names := make([]string, 0, len(set))
	for _, t := range set {
		if t.name == tc.Function.Name {
			return t.command(tc.Function)
		}
		names = append(names, t.name)
	}
	return Command{}, fmt.Errorf("there is no tool %q: use %s", tc.Function.Name, strings.Join(names, ", "))
}

// command reads the arguments of a call and makes the action of them.
func (t directTool) command(call llm.FunctionCall) (Command, error) {
	var raw map[string]json.RawMessage
	if err := call.DecodeArguments(&raw); err != nil {
		return Command{}, fmt.Errorf("the arguments could not be read, so nothing ran: %w", err)
	}
	in := map[string]string{}
	for _, arg := range append([]directArg{describeArg}, t.args...) {
		value, err := arg.read(raw[arg.name])
		if err != nil {
			return Command{}, fmt.Errorf("%s: %w; nothing ran", t.name, err)
		}
		in[arg.name] = value
	}
	c := t.action(in)
	if c.Kind == "" {
		c.Kind = t.name
	}
	c.Description = in[describeArg.name]
	return c, nil
}

// read is the argument's value as text: a string as it is, any other type as its JSON.
func (arg directArg) read(raw json.RawMessage) (string, error) {
	var text *string
	switch err := json.Unmarshal(raw, &text); {
	case len(raw) == 0 || (err == nil && text == nil):
		if arg.optional {
			return "", nil
		}
		return "", fmt.Errorf("the argument %q is missing", arg.name)
	case err != nil && arg.kind == "":
		return "", fmt.Errorf("the argument %q must be a string", arg.name)
	case err != nil:
		return string(raw), nil
	case *text == "" && !arg.blank && !arg.optional:
		return "", fmt.Errorf("the argument %q is empty", arg.name)
	case arg.line && strings.Contains(strings.TrimSpace(*text), "\n"):
		return "", fmt.Errorf("the argument %q must be one line", arg.name)
	case arg.line:
		return strings.TrimSpace(*text), nil
	default:
		return *text, nil
	}
}
