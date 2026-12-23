package agent

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/madkoding/motita/internal/config"
	"github.com/madkoding/motita/internal/knowledge"
	"github.com/madkoding/motita/internal/llm"
)

// A change that passed ends with a report, as in the phased loop: its lessons reach the next task and
// its suggestions the person. It is written from what the run did, and the answer stays the model's.
func TestADirectRunLeavesItsReport(t *testing.T) {
	const written = `{"status":"done","summary":"other words","lessons":["the gate is test -f ok.txt"],` +
		`"suggestions":[{"title":"Rename ok.txt","detail":"it says nothing"}],` +
		`"verification":[{"check":"phpunit","result":"pass"}]}`
	turns := func() [][]llm.StreamChunk {
		return [][]llm.StreamChunk{
			{call("1", "write_file", map[string]string{"path": "ok.txt", "content": "yes\n"}),
				call("2", "no_such_tool", nil)},
			{text("Created ok.txt.")},
		}
	}
	e, _ := directAgent(t, turns()...)
	e.agent.cfg.Agent.AutoApplySuggestions = true
	asked := summarisedBy(t, e, http.StatusOK, written)
	r := runDirect(e, "create ok.txt")
	if !r.Pass || r.Summary != "Created ok.txt." || r.Report == nil {
		t.Fatalf("result: %+v", r)
	}
	if rep := r.Report; rep.Summary != r.Summary || len(rep.Suggestions) != 1 || !rep.AutoApply {
		t.Errorf("report: %+v", rep)
	}
	kept, _ := os.ReadFile(filepath.Join(e.agent.cfg.Agent.WorkspaceDir, knowledge.LessonsFile))
	if !strings.Contains(string(kept), "the gate is test -f ok.txt") {
		t.Errorf("lessons kept: %q", kept)
	}
	if len(*asked) != 1 || !strings.Contains((*asked)[0], "[write_file]") ||
		!strings.Contains((*asked)[0], "Created ok.txt.") {
		t.Errorf("the report was asked for with %.600q", *asked)
	}

	for name, set := range map[string]func(*fixture){
		"no synthesis prompt":  func(e *fixture) { e.agent.cfg.Prompts.Synthesize = config.Template{} },
		"a summary that fails": func(e *fixture) { summarisedBy(t, e, http.StatusBadRequest, "") },
	} {
		e, _ := directAgent(t, turns()...)
		summarisedBy(t, e, http.StatusOK, written)
		set(e)
		if r := runDirect(e, "create ok.txt"); !r.Pass || r.Report != nil || r.Summary != "Created ok.txt." {
			t.Errorf("%s: %+v", name, r)
		}
	}
}

// A long run reads the request again now and then, after its newest output, and says where it is; one
// that follows a plan says the step.
func TestADirectRunIsRemindedOfTheRequest(t *testing.T) {
	for request, want := range map[string]string{
		"count the lines": "what of it is done",
		FollowPlanTask("do it", "1. count the lines"): "which step of the approved plan",
	} {
		e, s := directAgent(t, loud(directRemindEvery+1, 10)...)
		runDirect(e, request)
		for i := 1; i <= directRemindEvery+1; i++ {
			last := s.sent[i][len(s.sent[i])-1].Content
			reminded := strings.Contains(last, "count the lines") && strings.Contains(last, want)
			if reminded != (i == directRemindEvery) {
				t.Errorf("round %d of %q ended with %q", i, request, last)
			}
		}
	}
}
