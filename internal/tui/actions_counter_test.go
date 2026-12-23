package tui

import (
	"fmt"
	"strings"
	"testing"
)

// TestPlanStepsAreReportedAsTaskLines: the runner turns a plan's steps into the lines the gateway
// already turns into the drawers' events.
func TestPlanStepsAreReportedAsTaskLines(t *testing.T) {
	var lines []string
	steps := planSteps(func(f string, a ...any) { lines = append(lines, fmt.Sprintf(f, a...)) })
	steps.Command("ls", "Listing files")
	steps.Output(2, "boom")
	steps.Thought("hm")
	steps.Live("hm so far")
	steps.Doing("Reading a file")
	want := []string{"doing: Listing files\nrunning: ls", "output (exit 2):\nboom", "thinking: hm", "live: hm so far",
		"doing: Reading a file"}
	if strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Errorf("lines = %q, want %q", lines, want)
	}
}
