package agent

import (
	"strings"
	"testing"

	"github.com/madkoding/motita/internal/knowledge"
	"github.com/madkoding/motita/internal/memory"
	"github.com/madkoding/motita/internal/task"
)

// TestTheMemoryBriefLeavesOutTheLessonsMirror: the project's lessons reach the prompt through
// {{project}}; the copy mirrored into the memory is not quoted a second time in the brief.
func TestTheMemoryBriefLeavesOutTheLessonsMirror(t *testing.T) {
	a := agentWith(t, false)
	mem := memory.Open(t.TempDir())
	a.SetMemory(mem)
	if err := knowledge.KeepLessons(mem, a.cfg.Agent.WorkspaceDir, []string{"payroll runs need the vpn"}); err != nil {
		t.Fatal(err)
	}
	if r := mem.WriteText("Payroll", "Payroll closes on the 25th."); strings.HasPrefix(r, "Error") {
		t.Fatal(r)
	}
	entry, _ := knowledge.ProjectEntry(mem, a.cfg.Agent.WorkspaceDir)
	if all, _ := mem.Brief("payroll", 0); !strings.Contains(all, entry) {
		t.Fatalf("the mirror should answer the query on its own: %q", all)
	}
	got := a.remembered(task.Task{Description: "payroll"})
	if strings.Contains(got, entry) || !strings.Contains(got, "[[Payroll]]") {
		t.Errorf("the brief: %q", got)
	}
}
