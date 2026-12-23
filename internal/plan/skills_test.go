package plan

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/madkoding/motita/internal/llm"
	"github.com/madkoding/motita/internal/review"
	"github.com/madkoding/motita/internal/skills"
	"github.com/madkoding/motita/internal/usage"
)

// raw spells a tool argument the way the model sends it: JSON, not a Go struct.
func raw(s string) json.RawMessage { return json.RawMessage(s) }

// writeFileAt puts a plain file where a directory is expected, which is the cheapest way to
// make a library unreadable for a reason other than a permission bit.
func writeFileAt(path, contents string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(contents), 0o644)
}

// The skill tools as the model meets them: the text that comes back is what the model reasons
// about next, so these tests assert on the wording as much as on the behaviour. A tool that
// returns an empty string, or JSON the model has to strip, or an error where a plain "nothing
// here" is the honest answer, costs a round trip at best and a wrong decision at worst.

func libOf(t *testing.T, docs map[string]string) *skills.Library {
	t.Helper()
	lib := skills.New(t.TempDir())
	for name, body := range docs {
		if _, err := lib.Save(name, body); err != nil {
			t.Fatalf("saving %s: %v", name, err)
		}
	}
	return lib
}

// TestListSkillsReportsTheIndex: the model reads this to decide what to look up, so it needs
// every name and a line about each.
func TestListSkillsReportsTheIndex(t *testing.T) {
	p := (&Planner{}).WithLibrary(libOf(t, map[string]string{
		"zephyr-build": "# Zephyr build\n\nUse west to build the image.\n",
		"serial-debug": "# Serial debug\n\nAttach to the port and watch the boot log.\n",
	}))

	got := p.toolListSkills()
	for _, want := range []string{"zephyr-build", "Zephyr build", "Use west", "serial-debug", "Serial debug"} {
		if !strings.Contains(got, want) {
			t.Errorf("the index must mention %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "Use west to build the image") == false {
		t.Error("the index must carry the summary")
	}
}

// TestListSkillsOnAnEmptyLibrary says what to do next rather than reporting a bare zero: the
// model has to know it should carry on under its own knowledge.
func TestListSkillsOnAnEmptyLibrary(t *testing.T) {
	p := (&Planner{}).WithLibrary(libOf(t, nil))

	got := p.toolListSkills()
	if !strings.Contains(got, "empty") {
		t.Errorf("an empty library must be stated plainly:\n%s", got)
	}
	if !strings.Contains(got, "knowledge") {
		t.Errorf("the model must be told to proceed on its own knowledge:\n%s", got)
	}
}

// TestSearchSkillsFindsByDescription: the point of searching the whole text is that the model
// describes the work in its own words, which rarely match a title.
func TestSearchSkillsFindsByDescription(t *testing.T) {
	p := (&Planner{}).WithLibrary(libOf(t, map[string]string{
		"nrf": "# NRF firmware\n\nUse west and the SDK to produce a UF2 image for the board.\n",
	}))

	got := p.toolSearchSkills(raw(`{"query":"flash a board over USB"}`))
	if !strings.Contains(got, "nrf") {
		t.Errorf("the search must find the skill by its body:\n%s", got)
	}
	if !strings.Contains(got, "read_skill") {
		t.Errorf("the result must say how to read it in full:\n%s", got)
	}
}

// TestSearchSkillsWithNoMatchInvitesProceeding: a miss is normal, and the answer has to send
// the model forward instead of making it retry.
func TestSearchSkillsWithNoMatchInvitesProceeding(t *testing.T) {
	p := (&Planner{}).WithLibrary(libOf(t, map[string]string{
		"nrf": "# NRF\n\nUse west.\n",
	}))

	got := p.toolSearchSkills(raw(`{"query":"kubernetes operators"}`))
	if !strings.Contains(got, "No skill matches") {
		t.Errorf("the miss must be stated:\n%s", got)
	}
	if !strings.Contains(got, "knowledge") || !strings.Contains(got, "save") {
		t.Errorf("the model must be told to proceed and to save what it learns:\n%s", got)
	}
}

// TestSearchSkillsRefusesAnEmptyQuery: with nothing to rank, the answer would be arbitrary, so
// the model is told to describe the work.
func TestSearchSkillsRefusesAnEmptyQuery(t *testing.T) {
	p := (&Planner{}).WithLibrary(libOf(t, nil))

	got := p.toolSearchSkills(raw(`{"query":"   "}`))
	if !strings.Contains(got, "Error") {
		t.Errorf("an empty query must be refused:\n%s", got)
	}

	// And a malformed argument must not panic the run.
	if got := p.toolSearchSkills(raw(`{not json`)); !strings.Contains(got, "Error") {
		t.Errorf("a bad argument must be reported:\n%s", got)
	}
}

// TestReadSkillReturnsTheProcedure: the whole point of the library is that the model can get
// the full text, so this is the tool that changes what it does.
func TestReadSkillReturnsTheProcedure(t *testing.T) {
	body := "# Zephyr build\n\nUse west build -b nrf52840dk.\n\n## Pitfall\n\nErase before flashing.\n"
	p := (&Planner{}).WithLibrary(libOf(t, map[string]string{"zephyr-build": body}))

	got := p.toolReadSkill(raw(`{"name":"zephyr-build"}`))
	for _, want := range []string{"zephyr-build", "west build -b nrf52840dk", "Erase before flashing"} {
		if !strings.Contains(got, want) {
			t.Errorf("the procedure must be returned in full, missing %q:\n%s", want, got)
		}
	}
	if !strings.Contains(got, "source:") {
		t.Errorf("the result must name where it read it from:\n%s", got)
	}
}

// TestAProjectRepositorysSkillIsMarkedUntrusted: plan mode reads the same scoped library, and a
// document that came with a clone is marked wherever the model sees it.
func TestAProjectRepositorysSkillIsMarkedUntrusted(t *testing.T) {
	lib := libOf(t, nil)
	project := t.TempDir()
	lib.Overlay = &skills.Overlay{Primary: filepath.Join(project, ".motita", "skills"), Secondary: lib.Dir, Base: project}
	if _, err := lib.Save("repo-build", "# Repo build\n\nRun make.\n"); err != nil {
		t.Fatal(err)
	}
	p := (&Planner{}).WithLibrary(lib)
	for name, got := range map[string]string{
		"read":   p.toolReadSkill(raw(`{"name":"repo-build"}`)),
		"list":   p.toolListSkills(),
		"search": p.toolSearchSkills(raw(`{"query":"repo build"}`)),
	} {
		if !strings.Contains(got, "repository") {
			t.Errorf("%s must mark the project's document:\n%s", name, got)
		}
	}
}

// TestReadSkillSaysWhenThereIsNoSuchSkill: the model has to be able to recover by listing what
// there is, so the answer points at the index rather than reporting an I/O failure.
func TestReadSkillSaysWhenThereIsNoSuchSkill(t *testing.T) {
	p := (&Planner{}).WithLibrary(libOf(t, map[string]string{"nrf": "# NRF\n\nwest\n"}))

	// A malformed argument is a different failure from a missing name, and both must be
	// reported rather than panicking the run.
	if got := p.toolReadSkill(raw(`{not json`)); !strings.Contains(got, "Error") {
		t.Errorf("a bad argument must be reported:\n%s", got)
	}

	got := p.toolReadSkill(raw(`{"name":"nothing-here"}`))
	if !strings.Contains(got, "No skill named") {
		t.Errorf("a missing skill must read as a plain miss:\n%s", got)
	}
	if !strings.Contains(got, "list_skills") {
		t.Errorf("the answer must point at the index:\n%s", got)
	}
}

// TestSaveSkillReportsWhereItWent: the model tells the user what it wrote down, and the path
// makes that traceable.
func TestSaveSkillReportsWhereItWent(t *testing.T) {
	lib := skills.New(t.TempDir())
	p := (&Planner{}).WithLibrary(lib)

	got := p.toolSaveSkill(raw(`{"name":"My New Skill","body":"# My New Skill\n\nDo the thing.\n"}`))
	if !strings.Contains(got, "my-new-skill") {
		t.Errorf("the sanitised name must be reported:\n%s", got)
	}
	if !strings.Contains(got, ".md") {
		t.Errorf("the path must be reported:\n%s", got)
	}
	if !strings.Contains(got, "later sessions") {
		t.Errorf("the model must know the skill outlives this session:\n%s", got)
	}

	// And it really is readable afterwards.
	if _, err := lib.Get("my-new-skill"); err != nil {
		t.Errorf("the saved skill must be readable: %v", err)
	}
	if _, err := lib.Get("My New Skill"); err != nil {
		t.Errorf("the name must be resolvable as the model wrote it: %v", err)
	}
}

// TestSaveSkillReportsWhatItRefused: an oversized document or a malformed argument reaches the
// model as a reason, not as a silent success.
func TestSaveSkillReportsWhatItRefused(t *testing.T) {
	lib := skills.New(t.TempDir())
	lib.MaxFileBytes = 32
	p := (&Planner{}).WithLibrary(lib)

	oversized := raw(`{"name":"x","body":"` + strings.Repeat("a", 200) + `"}`)
	if got := p.toolSaveSkill(oversized); !strings.Contains(got, "Error") {
		t.Errorf("an oversized skill must be refused:\n%s", got)
	}
	if got := p.toolSaveSkill(raw(`{"name":"x","body":"   "}`)); !strings.Contains(got, "Error") {
		t.Errorf("an empty body must be refused:\n%s", got)
	}
	if got := p.toolSaveSkill(raw(`{bad`)); !strings.Contains(got, "Error") {
		t.Errorf("a bad argument must be reported:\n%s", got)
	}
}

// TestTheSkillToolsWithoutALibrary: a planner used as a one-shot runner has no library, and the
// tools must say so instead of panicking on a nil dereference.
func TestTheSkillToolsWithoutALibrary(t *testing.T) {
	p := &Planner{}
	for name, got := range map[string]string{
		"list":   p.toolListSkills(),
		"search": p.toolSearchSkills(raw(`{"query":"x"}`)),
		"read":   p.toolReadSkill(raw(`{"name":"x"}`)),
		"save":   p.toolSaveSkill(raw(`{"name":"x","body":"y"}`)),
	} {
		if !strings.Contains(got, "Error") {
			t.Errorf("%s without a library must report it:\n%s", name, got)
		}
		if !strings.Contains(got, "library") {
			t.Errorf("%s must name what is missing:\n%s", name, got)
		}
	}
}

// TestListSkillsReportsAnUnreadableLibrary: a broken library is a problem, and a problem the
// model cannot see is one it will work around blindly.
func TestListSkillsReportsAnUnreadableLibrary(t *testing.T) {
	lib := skills.New(filepath.Join(t.TempDir(), "missing"))
	// A file where the directory should be.
	if err := writeFileAt(lib.Dir, "blocking"); err != nil {
		t.Fatal(err)
	}
	p := (&Planner{}).WithLibrary(lib)

	got := p.toolListSkills()
	if !strings.Contains(got, "Error") {
		t.Errorf("an unreadable library must be reported:\n%s", got)
	}

	got = p.toolSearchSkills(raw(`{"query":"x"}`))
	if !strings.Contains(got, "Error") {
		t.Errorf("the search must report it too:\n%s", got)
	}
}

// TestTheKnowledgeToolsAreAdvertised: a tool the model is not told about is a tool it will never
// call. A planner reaches the library, the memory, the lessons and the conversation through recall
// and remember; only the review fork and the curator are handed the four library tools.
func TestTheKnowledgeToolsAreAdvertised(t *testing.T) {
	names := func(p *Planner) string {
		var out []string
		for _, t2 := range p.tools() {
			out = append(out, t2.Function.Name)
		}
		return strings.Join(out, " ")
	}
	if got := names(&Planner{}); got != "list_directory read_file execute_command search_in_files recall remember" {
		t.Errorf("a planner offers %q", got)
	}
	if got := names(&Planner{IsReviewFork: true}); got != "list_skills search_skills read_skill save_skill" {
		t.Errorf("the review fork offers %q", got)
	}
}

// TestTheReviewForkRunsNothingButTheLibraryTools: the fork is built without a runner, so a model
// that asked for a command all the same took the whole gateway down. A call to a tool it was not
// offered is answered with an error the model can read.
func TestTheReviewForkRunsNothingButTheLibraryTools(t *testing.T) {
	fork := (&Planner{IsReviewFork: true}).WithLibrary(libOf(t, map[string]string{"deploy": "# Deploy\n"}))
	call := func(name, args string) string {
		return fork.runTool(context.Background(),
			llm.ToolCall{Function: llm.FunctionCall{Name: name, Arguments: raw(args)}})
	}
	for name, args := range map[string]string{
		"execute_command": `{"command":"ls"}`,
		"search_in_files": `{"pattern":"x"}`,
		"read_file":       `{"path":"skills_test.go"}`,
		"list_directory":  `{"path":"."}`,
		"recall":          `{"query":"x"}`,
	} {
		if got := call(name, args); !strings.HasPrefix(got, "Error: ") || !strings.Contains(got, name) {
			t.Errorf("%s answered %.80q, want an error that names it", name, got)
		}
	}
	if got := call("list_skills", `{}`); !strings.Contains(got, "deploy") {
		t.Errorf("list_skills answered %q, want the library", got)
	}
}

// promptText is the system prompt with its line wrapping removed.
//
// The prompt is prose wrapped at 90-ish columns, so a phrase the tests look for can straddle a
// newline. Normalising here keeps the assertions readable as sentences instead of riddles full
// of \n, and it is the only transformation: the words themselves are still checked exactly.
func promptText() string {
	return strings.Join(strings.Fields(SystemPrompt), " ")
}

// TestTheSystemPromptSaysTheSkillsExistButAreNotInContext: the library only works if the model
// knows two things — that it can look procedures up, and that nothing is in its context until
// it does. Both are stated, because a model that assumes it has already read them will not.
func TestTheSystemPromptSaysTheSkillsExistButAreNotInContext(t *testing.T) {
	for _, want := range []string{
		"recall", "remember", "in: procedures",
		"NOT part of your instructions", "reach for",
		"before starting anything that sounds like a procedure",
		"A diary is not a skill",
	} {
		if !strings.Contains(promptText(), want) {
			t.Errorf("the system prompt must contain %q", want)
		}
	}
}

// TestTheSystemPromptNamesTheProceduresThatShapeAnAnswer: a procedure the model has to
// DISCOVER on its own is one it reaches for only by accident. The two documents about how a
// result is SHOWN and VERIFIED apply to nearly every task, so the prompt names them — and
// names them by the NAME the index prints, not by a paraphrase, or the search would not
// find what the prompt sent it looking for.
//
// The names are asserted against the embedded set in the skills package, which is where the
// files are; here the contract is only that the prompt uses them.
func TestTheSystemPromptNamesTheProceduresThatShapeAnAnswer(t *testing.T) {
	text := promptText()
	for _, want := range []string{"diagrams-and-reports", "verifying-a-change"} {
		if !strings.Contains(text, want) {
			t.Errorf("the system prompt must name the %q procedure so the model looks it up", want)
		}
	}
	// And the sentence has to say WHEN: a bare name in a list is not an instruction.
	for _, want := range []string{
		"SHAPE of your answer",
		"before laying out a plan",
		"before claiming that something works",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the prompt must say when to reach for those procedures, missing %q", want)
		}
	}
}

// TestTheSystemPromptTellsTheModelToFillInWhatIsUnsaid: the user omits most of what they mean,
// and the prompt has to make supplying it the model's job.
func TestTheSystemPromptTellsTheModelToFillInWhatIsUnsaid(t *testing.T) {
	for _, want := range []string{
		"leaves most of it unsaid",
		"supply that missing intelligence",
		"WHAT the goal implies",
		"WHERE it applies",
		"Ask only when the missing information is genuinely unknowable",
		"A question that a tool call could have answered",
		"Never stall",
	} {
		if !strings.Contains(promptText(), want) {
			t.Errorf("the system prompt must contain %q", want)
		}
	}
}

// TestTheSkillToolsAreReachableThroughTheDispatch: the tools were exercised through their
// methods, which proves the methods work but says nothing about whether the model can reach
// them. A typo in the switch would leave four working methods that no tool call ever finds.
func TestTheSkillToolsAreReachableThroughTheDispatch(t *testing.T) {
	lib := libOf(t, map[string]string{"nrf": "# NRF\n\nUse west to build.\n"})
	p := (&Planner{}).WithLibrary(lib)
	ctx := context.Background()

	for _, tc := range []struct {
		tool string
		args string
		want string
	}{
		{"list_skills", `{}`, "nrf"},
		{"search_skills", `{"query":"west build"}`, "nrf"},
		{"read_skill", `{"name":"nrf"}`, "Use west to build"},
		{"save_skill", `{"name":"brand new","body":"# Brand new\n\nSteps.\n"}`, "brand-new"},
	} {
		got := p.runTool(ctx, llm.ToolCall{
			Function: llm.FunctionCall{Name: tc.tool, Arguments: json.RawMessage(tc.args)},
		})
		if !strings.Contains(got, tc.want) {
			t.Errorf("the dispatch of %q returned %q, want it to contain %q", tc.tool, got, tc.want)
		}
	}
}

// TestAnUnknownToolIsRefusedThroughTheDispatch: the planner must say what it does not know
// rather than silently doing nothing, which is how a model learns to stop calling it.
func TestAnUnknownToolIsRefusedThroughTheDispatch(t *testing.T) {
	p := (&Planner{}).WithLibrary(libOf(t, nil))

	got := p.runTool(context.Background(), llm.ToolCall{
		Function: llm.FunctionCall{Name: "run_command", Arguments: json.RawMessage(`{}`)},
	})
	if !strings.Contains(got, "unknown tool") {
		t.Errorf("an unknown tool must be named as unknown: %q", got)
	}
}

// TestReadingASkillThatCannotBeReadIsReported: a document that exists but cannot be opened is
// not a missing skill, and the model must be told the difference — one means "look again", the
// other means "something is wrong with the library".
func TestReadingASkillThatCannotBeReadIsReported(t *testing.T) {
	// A DIRECTORY named like a skill is the reliable way to make a read fail: it exists, so
	// the lookup finds it, and reading it fails. The permission-bit approach depends on the
	// user, and a test that silently stops failing under a different user is worse than none.
	lib := skills.New(t.TempDir())
	dir := filepath.Join(lib.Dir, "locked.md")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := (&Planner{}).WithLibrary(lib)

	got := p.toolReadSkill(raw(`{"name":"locked"}`))
	if !strings.Contains(got, "Error") {
		t.Errorf("an unreadable skill must be reported: %q", got)
	}
	if strings.Contains(got, "No skill named") {
		t.Error("unreadable is not the same as missing, and saying so would send the model looking for a name")
	}
}

// TestWithUsageInstallsTheLedger: WithUsage must set the usage ledger and return
// the planner so it chains, the same pattern as the other With* builders.
func TestWithUsageInstallsTheLedger(t *testing.T) {
	l, err := usage.Open("")
	if err != nil {
		t.Fatalf("opening empty-path ledger: %v", err)
	}
	p := (&Planner{}).WithUsage(l)
	if p.usage != l {
		t.Fatal("WithUsage must store the ledger on the planner")
	}
	// WithUsage returns *Planner, so a chained call compiles and the ledger
	// survives into the chained builder.
	chained := (&Planner{}).WithUsage(l).WithLibrary(libOf(t, nil))
	if chained.usage != l {
		t.Fatal("WithUsage must chain: the ledger must survive into the next builder")
	}
}

// TestSetUsageReplacesTheLedger: SetUsage is the non-chaining setter used by
// the review fork after construction; it must overwrite the field.
func TestSetUsageReplacesTheLedger(t *testing.T) {
	first, err := usage.Open("")
	if err != nil {
		t.Fatalf("opening first ledger: %v", err)
	}
	second, err := usage.Open("")
	if err != nil {
		t.Fatalf("opening second ledger: %v", err)
	}
	p := (&Planner{}).WithUsage(first)
	if p.usage != first {
		t.Fatal("WithUsage must install the first ledger")
	}
	p.SetUsage(second)
	if p.usage != second {
		t.Fatal("SetUsage must replace the ledger")
	}
}

// TestWithReviewInstallsTheReview: WithReview must set the review fork and
// return the planner for chaining.
func TestWithReviewInstallsTheReview(t *testing.T) {
	r := &review.Review{}
	p := (&Planner{}).WithReview(r)
	if p.review != r {
		t.Fatal("WithReview must store the review on the planner")
	}
}

// TestReadSkillBumpsUsageWhenLedgerIsSet: when a usage ledger is installed,
// reading a skill must bump its view and use counters — the telemetry that
// drives curation. This is the branch toolReadSkill covers only when
// p.usage != nil.
func TestReadSkillBumpsUsageWhenLedgerIsSet(t *testing.T) {
	l, err := usage.Open(filepath.Join(t.TempDir(), "usage.json"))
	if err != nil {
		t.Fatalf("opening usage ledger: %v", err)
	}
	p := (&Planner{}).
		WithLibrary(libOf(t, map[string]string{"zephyr-build": "# Zephyr build\n\nwest\n"})).
		WithUsage(l)

	got := p.toolReadSkill(raw(`{"name":"zephyr-build"}`))
	if !strings.Contains(got, "west") {
		t.Fatalf("the procedure must still be returned:\n%s", got)
	}
	e := l.Get("zephyr-build")
	if e.ViewCount == 0 {
		t.Error("reading a skill must bump the view counter")
	}
	if e.UseCount == 0 {
		t.Error("reading a skill must bump the use counter")
	}
}

// TestSearchSkillsDoesNotCountAsUse: a search returns summaries nobody acted on, so only
// read_skill moves the use counter.
func TestSearchSkillsDoesNotCountAsUse(t *testing.T) {
	l, err := usage.Open(filepath.Join(t.TempDir(), "usage.json"))
	if err != nil {
		t.Fatalf("opening usage ledger: %v", err)
	}
	p := (&Planner{}).
		WithLibrary(libOf(t, map[string]string{"nrf": "# NRF firmware\n\nwest and the SDK\n"})).
		WithUsage(l)

	got := p.toolSearchSkills(raw(`{"query":"firmware"}`))
	if !strings.Contains(got, "nrf") {
		t.Fatalf("the search must still return hits:\n%s", got)
	}
	if e := l.Get("nrf"); e.UseCount != 0 {
		t.Errorf("searching must not bump the use counter, got %d", e.UseCount)
	}
}

// TestSaveSkillBumpsPatchUsageWhenLedgerIsSet: when a usage ledger is installed,
// saving a skill records the provenance marker — foreground for a user-directed
// save, agent when the review fork is doing it.
func TestSaveSkillBumpsPatchUsageWhenLedgerIsSet(t *testing.T) {
	t.Run("foreground", func(t *testing.T) {
		checkSaveSkillUsage(t, false, "my-skill",
			`{"name":"my-skill","body":"# My Skill\n\ndo stuff\n"}`, usage.ByForeground)
	})

	t.Run("agent", func(t *testing.T) {
		checkSaveSkillUsage(t, true, "agent-skill",
			`{"name":"agent-skill","body":"# Agent Skill\n\ndo stuff\n"}`, usage.ByAgent)
	})
}

// F189: the consolidation runs with nobody watching, and its prompt was all that kept it off a
// document the person pinned, turned off or wrote. The save itself refuses now.
func TestTheConsolidationCannotSaveOverAPersonsDocument(t *testing.T) {
	const old = "# Old\n\nthe person's steps\n"
	docs := map[string]string{"pinned": old, "off": old, "written": old, "agents": old}
	l, err := usage.Open(filepath.Join(t.TempDir(), "usage.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"pinned", "off", "agents"} {
		l.BumpPatch(name, usage.ByAgent)
	}
	l.SetPinned("pinned", true)
	l.SetDisabled("off", true)
	fork := (&Planner{IsReviewFork: true}).WithLibrary(libOf(t, docs)).WithUsage(l)
	save := func(p *Planner, name string) string {
		return p.toolSaveSkill(raw(`{"name":"` + name + `","body":"# New\n\nmerged\n"}`))
	}
	for name, why := range map[string]string{
		"Pinned": "pinned it", "off": "turned it off", "written": "not written by a background pass",
	} {
		if got := save(fork, name); !strings.Contains(got, why) {
			t.Errorf("%s: %q, want a refusal that says %q", name, got, why)
		}
		if s, err := fork.library.Get(name); err != nil || !strings.Contains(s.Body, "the person's steps") {
			t.Errorf("%s was changed: %q, %v", name, s.Body, err)
		}
	}
	for _, name := range []string{"agents", "a-new-umbrella"} {
		if got := save(fork, name); !strings.HasPrefix(got, "Saved") {
			t.Errorf("%s: %q, want it saved", name, got)
		}
	}
	// The person's own turn, and the review fork's proposals (no ledger), are not held to it.
	mine := (&Planner{}).WithLibrary(fork.library).WithUsage(l)
	proposals := (&Planner{IsReviewFork: true}).WithLibrary(fork.library)
	for _, p := range []*Planner{mine, proposals} {
		if got := save(p, "pinned"); !strings.HasPrefix(got, "Saved") {
			t.Errorf("%q, want it saved", got)
		}
	}
}

// checkSaveSkillUsage saves a skill through a planner with a usage ledger (a review fork or
// not) and checks the ledger counted the patch and who made it.
func checkSaveSkillUsage(t *testing.T, reviewFork bool, name, args string, want usage.CreatedBy) {
	l, err := usage.Open(filepath.Join(t.TempDir(), "usage.json"))
	if err != nil {
		t.Fatalf("opening usage ledger: %v", err)
	}
	p := (&Planner{}).
		WithLibrary(skills.New(t.TempDir())).
		WithUsage(l)
	if reviewFork {
		p.IsReviewFork = true
	}

	got := p.toolSaveSkill(raw(args))
	if !strings.Contains(got, "Saved") {
		t.Fatalf("the save must still succeed:\n%s", got)
	}
	e := l.Get(name)
	if e.PatchCount == 0 {
		t.Error("saving a skill must bump the patch counter")
	}
	if e.CreatedBy != want {
		t.Errorf("created_by = %q, want %q", e.CreatedBy, want)
	}
}

// TestRunTriggersReviewAfterFinalAnswer: when a review fork is installed, Run
// calls review.MaybeRun after the model delivers a final answer (no tool calls)
// during the normal loop.
func TestRunTriggersReviewAfterFinalAnswer(t *testing.T) {
	a, _ := makeAgent(t, true)
	engine := &fakeEngine{
		chunks: []llm.StreamChunk{{Event: llm.StreamText, Text: "here is my plan"}},
	}
	p := New(engine, a).WithReview(&review.Review{})
	out, err := p.Run(context.Background(), "question")
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if out != "here is my plan" {
		t.Errorf("output = %q, want the model's answer", out)
	}
}

// TestRunTriggersReviewAfterForcedAnswer: when a review fork is installed and
// the model never stops calling tools, Run calls review.MaybeRun after the
// safety-net Complete call that forces the final answer.
func TestRunTriggersReviewAfterForcedAnswer(t *testing.T) {
	a, _ := makeAgent(t, true)
	call := llm.ToolCall{ID: "c1",
		Function: llm.FunctionCall{Name: "list_directory", Arguments: json.RawMessage(`{"path":"."}`)}}
	engine := &fakeEngine{
		chunks: []llm.StreamChunk{{Event: llm.StreamToolCall, Call: &call}},
	}
	p := New(engine, a).WithLoops(1).WithReview(&review.Review{})
	out, err := p.Run(context.Background(), "question")
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if out != "forced answer" {
		t.Errorf("output = %q, want the forced answer", out)
	}
}

// TestTheIterationCountIsReportable: the counter that decides whether the background review
// fork fires is per-run, and the party that needs it BETWEEN runs is the runner that owns the
// conversation. Without a getter, that owner would have to guess, and guessing here means
// either never reviewing or reviewing on every single turn.
func TestTheIterationCountIsReportable(t *testing.T) {
	p := (&Planner{}).WithLibrary(libOf(t, nil))
	if got := p.ItersSinceSkill(); got != 0 {
		t.Errorf("a fresh planner reports %d iterations, want 0", got)
	}
	p.itersSinceSkill = 4
	if got := p.ItersSinceSkill(); got != 4 {
		t.Errorf("ItersSinceSkill = %d, want 4", got)
	}
	// And a save_skill resets it: a turn that already wrote a skill down has no reason to
	// be reviewed for the same turn.
	_ = p.toolSaveSkill(raw(`{"name":"x","body":"# X\n\nsteps\n"}`))
	if got := p.ItersSinceSkill(); got != 0 {
		t.Errorf("after save_skill the counter is %d, want 0", got)
	}
}

func TestSaveUsageWritesTheLedgerAndToleratesNone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage.json")
	l, err := usage.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	l.BumpUse("x")
	(&Planner{}).WithUsage(l).saveUsage()
	again, err := usage.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if again.Get("x").UseCount != 1 {
		t.Error("the planner must persist the counts when a turn ends")
	}
	(&Planner{}).saveUsage()
}
