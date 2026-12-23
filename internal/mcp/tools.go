package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Tool is one thing a server can do.
type Tool struct {
	Name        string          `json:"name"`
	Title       string          `json:"title,omitempty"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"inputSchema,omitempty"`
	// Execution says whether the tool may run as a background task (see tasks.go).
	Execution struct {
		TaskSupport string `json:"taskSupport,omitempty"`
	} `json:"execution,omitzero"`
}

// Background says whether the tool can run as a task: "optional" and "required" can, and a
// tool that says nothing cannot.
func (t Tool) Background() bool {
	return t.Execution.TaskSupport == "optional" || t.Execution.TaskSupport == "required"
}

// MustBackground says the tool can only run as a task.
func (t Tool) MustBackground() bool { return t.Execution.TaskSupport == "required" }

// Tools lists every tool of the server, following its pages.
func (c *Client) Tools(ctx context.Context) ([]Tool, error) {
	return pages[Tool](ctx, c, "tools/list")
}

// maxPages is how many pages of a list are followed: far more than a real server has, and an end to
// one that always announces another.
const maxPages = 100

// pages reads a list of the server page by page. A server that never stops, or that sends the reader
// back to a page it already gave, is an error: what it said so far is not its list.
func pages[T any](ctx context.Context, c *Client, method string) ([]T, error) {
	var all []T
	seen := map[string]bool{}
	params := map[string]any{}
	for range maxPages {
		// Each list names its items after what they are, and only one of the two comes.
		var page struct {
			Tools      []T    `json:"tools"`
			Resources  []T    `json:"resources"`
			NextCursor string `json:"nextCursor"`
		}
		if err := c.Request(ctx, method, params, &page); err != nil {
			return nil, err
		}
		all = append(append(all, page.Tools...), page.Resources...)
		if page.NextCursor == "" {
			return all, nil
		}
		if seen[page.NextCursor] {
			return nil, errors.New("the server repeats a page of its " + method + " answer")
		}
		seen[page.NextCursor] = true
		params["cursor"] = page.NextCursor
	}
	return nil, fmt.Errorf("the server's %s answer does not end: %d pages were read", method, maxPages)
}

// Content is one piece of a tool's answer.
type Content struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	MIMEType string `json:"mimeType,omitempty"`
	Data     string `json:"data,omitempty"`
	URI      string `json:"uri,omitempty"`
	Resource *struct {
		URI  string `json:"uri"`
		Text string `json:"text"`
	} `json:"resource,omitempty"`
}

// CallResult is what a tool answered. IsError is the tool saying it failed, which is an answer
// like any other and not a failure of the protocol.
type CallResult struct {
	Content           []Content       `json:"content"`
	StructuredContent json.RawMessage `json:"structuredContent,omitempty"`
	IsError           bool            `json:"isError,omitempty"`
}

// Call runs a tool with arguments (a JSON object, or empty for none).
func (c *Client) Call(ctx context.Context, name string, args json.RawMessage) (CallResult, error) {
	if len(args) == 0 {
		args = json.RawMessage("{}")
	}
	var res CallResult
	err := c.Request(ctx, "tools/call", map[string]any{"name": name, "arguments": args}, &res)
	return res, err
}

// Text is the answer as text for the model, cut to limit bytes. A picture or a file is named,
// not carried: the bytes of a binary would only spend the context.
func (r CallResult) Text(limit int) string {
	var parts []string
	for _, ct := range r.Content {
		switch {
		case ct.Type == "text":
			parts = append(parts, ct.Text)
		case ct.Resource != nil:
			parts = append(parts, ct.Resource.URI+"\n"+ct.Resource.Text)
		default:
			parts = append(parts, "["+ct.Type+" "+ct.MIMEType+" "+ct.URI+" not shown]")
		}
	}
	if len(parts) == 0 && len(r.StructuredContent) > 0 {
		parts = append(parts, string(r.StructuredContent))
	}
	out := strings.Join(parts, "\n")
	if len(out) > limit {
		out = Cut(out, limit) + "\n[cut: the answer is longer than " + strconv.Itoa(limit) + " bytes]"
	}
	return out
}

// Cut is the start of s, at most limit bytes of it, never ending inside a character.
func Cut(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return s[:limit]
}
