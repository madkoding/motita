package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestMain lets the test binary act as the tool itself when the marker is set:
// main() parses the flags and blocks on ListenAndServe, which only makes sense in
// a process of its own.
func TestMain(m *testing.M) {
	if os.Getenv("MOCKLLM_TEST_MAIN") == "1" {
		main()
		return
	}
	os.Exit(m.Run())
}

// TestPhaseDetectsEachStep: the simulated model must recognise which phase of the
// flow the agent is in from the prompt, because that is what makes it answer with
// the right JSON.
func TestPhaseDetectsEachStep(t *testing.T) {
	cases := map[string]string{
		"## ANALYSIS OF THE TASK\n...": "analyze",
		"success_criteria appears":     "analyze",
		"## ACTION PLAN\n...":          "plan",
		"expected_result appears":      "plan",
		"## ACTION\n...":               "execute",
		"reasoning appears":            "execute",
		"## FINAL ANSWER\n...":         "synthesize",
		"## CRITERIA AUDIT\n...":       "audit",
		"something else entirely":      "unknown",
	}
	for prompt, want := range cases {
		if got := phase(prompt); got != want {
			t.Errorf("phase(%q) = %q, expected %q", prompt, got, want)
		}
	}
}

// TestContentJSONGetsItWrongThenRight: the script is the point of this mock: the
// first execution attempt must write contents the anchor rejects and the second
// one the contents it accepts.
func TestContentJSONGetsItWrongThenRight(t *testing.T) {
	first := contentJSON("execute", 1)
	second := contentJSON("execute", 2)

	if !strings.Contains(first, "content-invalid") {
		t.Errorf("the first attempt must write invalid contents: %s", first)
	}
	if !strings.Contains(second, "content-valid") || strings.Contains(second, "content-invalid") {
		t.Errorf("the second attempt must write valid contents: %s", second)
	}

	// The answers must be valid JSON: the agent decodes them.
	for _, text := range []string{contentJSON("analyze", 1), contentJSON("plan", 1), first, second} {
		var decoded map[string]any
		if err := json.Unmarshal([]byte(text), &decoded); err != nil {
			t.Errorf("the answer must be JSON: %v (%s)", err, text)
		}
	}
}

// TestContentJSONForTheUnknownPhase: an unrecognised prompt still gets a usable
// answer (the execution one), so the run does not stall.
func TestContentJSONForTheUnknownPhase(t *testing.T) {
	text := contentJSON("unknown", 1)
	if !strings.Contains(text, "actions") {
		t.Errorf("the fallback must be an execution answer: %s", text)
	}
}

// TestContentJSONProposesTheBigOutputCommandWhenAsked: with MOCK_BIG_OUTPUT set the mock proposes a
// command whose output is far larger than any cap on the way to the interface. It exists so a check
// can drive that path in a real browser, and without this test the branch is only ever reached from
// a shell script - which the coverage gate does not run.
func TestContentJSONProposesTheBigOutputCommandWhenAsked(t *testing.T) {
	t.Setenv("MOCK_BIG_OUTPUT", "1")

	text := contentJSON("execute", 1)
	var decoded struct {
		Actions []struct {
			Command string `json:"command"`
		} `json:"actions"`
		Done bool `json:"done"`
	}
	if err := json.Unmarshal([]byte(text), &decoded); err != nil {
		t.Fatalf("the answer must be JSON: %v (%s)", err, text)
	}
	// Compared DECODED: in the JSON the quotes inside the command are escaped, so a raw
	// strings.Contains against bigOutputCommand would never match.
	if len(decoded.Actions) != 1 || decoded.Actions[0].Command != bigOutputCommand {
		t.Errorf("actions = %+v, want the big-output command", decoded.Actions)
	}
	// The phases that DECIDE what to do keep their own answer: replacing the analysis with a
	// command would make the run act before it has understood the task.
	for _, phase := range []string{"analyze", "plan"} {
		if got := contentJSON(phase, 1); strings.Contains(got, "grep the tree") {
			t.Errorf("%s must keep its own answer with MOCK_BIG_OUTPUT set: %s", phase, got)
		}
	}
}

// TestRespondInEveryDialect: the mock offers the three dialects so any provider
// can be exercised; each one must produce the shape that provider expects.
func TestRespondInEveryDialect(t *testing.T) {
	for dialect, marker := range map[string]string{
		"openai":    `"choices"`,
		"anthropic": `"content"`,
		"gemini":    `"candidates"`,
	} {
		t.Run(dialect, func(t *testing.T) {
			rec := httptest.NewRecorder()
			respond(rec, dialect, "the payload")

			if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
				t.Errorf("Content-Type = %q", ct)
			}
			body := rec.Body.String()
			if !strings.Contains(body, marker) {
				t.Errorf("the %s answer must carry %s: %s", dialect, marker, body)
			}
			if !strings.Contains(body, "the payload") {
				t.Errorf("the payload must travel: %s", body)
			}
		})
	}
}

// TestHealthzAnswersOK: the readiness endpoint is what the container waits for.
func TestHealthzAnswersOK(t *testing.T) {
	rec := httptest.NewRecorder()
	handle(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))

	if rec.Code != http.StatusOK {
		t.Errorf("code = %d", rec.Code)
	}
	if rec.Body.String() != "ok" {
		t.Errorf("body = %q", rec.Body.String())
	}
}

// TestSpeechAnswersAPlayableSilence: the gateway's voice has something to play in the e2e.
func TestSpeechAnswersAPlayableSilence(t *testing.T) {
	rec := httptest.NewRecorder()
	handle(rec, httptest.NewRequest(http.MethodPost, "/v1/audio/speech", strings.NewReader(`{"input":"hi"}`)))
	body := rec.Body.Bytes()
	playable := len(body) == 44+2400 && string(body[:4]) == "RIFF" && string(body[8:12]) == "WAVE" && body[44] == 128
	if rec.Header().Get("Content-Type") != "audio/wav" || !playable {
		t.Errorf("speech = %s %d %q", rec.Header().Get("Content-Type"), len(body), body[:12])
	}
}

// TestHandleAnswersWithJSONPerRequest: the handler must recognise the phase from
// the request body and count the execution attempts, which is what drives the
// "wrong then right" script.
func TestHandleAnswersWithJSONPerRequest(t *testing.T) {
	atomic.StoreInt32(&executionAttempts, 0)

	// First: the analysis phase.
	rec := httptest.NewRecorder()
	handle(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/completions",
		strings.NewReader(`{"messages":[{"role":"user","content":"## ANALYSIS OF THE TASK"}]}`)))
	if !strings.Contains(rec.Body.String(), "understandable") {
		t.Errorf("the analysis answer = %s", rec.Body.String())
	}

	// Then: the execution phase, twice, to see the script change.
	var bodies []string
	for i := 0; i < 2; i++ {
		rec = httptest.NewRecorder()
		handle(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/completions",
			strings.NewReader(`{"messages":[{"role":"user","content":"## ACTION"}]}`)))
		bodies = append(bodies, rec.Body.String())
	}
	if !strings.Contains(bodies[0], "content-invalid") {
		t.Errorf("the first attempt = %s", bodies[0])
	}
	if !strings.Contains(bodies[1], "content-valid") {
		t.Errorf("the second attempt = %s", bodies[1])
	}
}

// TestHandleDetectsTheDialectFromThePath: the mock is mounted on the path each
// provider uses, and the answer shape follows from it.
func TestHandleDetectsTheDialectFromThePath(t *testing.T) {
	atomic.StoreInt32(&executionAttempts, 0)

	rec := httptest.NewRecorder()
	handle(rec, httptest.NewRequest(http.MethodPost, "/v1/messages",
		strings.NewReader(`{"messages":[{"role":"user","content":"## ACTION PLAN"}]}`)))
	if !strings.Contains(rec.Body.String(), `"content"`) {
		t.Errorf("the Anthropic shape was expected: %s", rec.Body.String())
	}

	rec = httptest.NewRecorder()
	handle(rec, httptest.NewRequest(http.MethodPost, "/v1beta/models/x:generateContent",
		strings.NewReader(`{"messages":[{"role":"user","content":"## ACTION PLAN"}]}`)))
	if !strings.Contains(rec.Body.String(), `"candidates"`) {
		t.Errorf("the Gemini shape was expected: %s", rec.Body.String())
	}
}

// TestScriptedReply: a prompt carrying the marker gets the fixed answer, which is
// how a test can steer the simulated model.
func TestScriptedReply(t *testing.T) {
	if got := scriptedReply("please RESPOND_WITH:   the exact text  "); got != "the exact text" {
		t.Errorf("scriptedReply = %q", got)
	}
	if got := scriptedReply("no marker here"); got != "" {
		t.Errorf("scriptedReply = %q, expected empty", got)
	}
	// The marker wins over the phase detection.
	rec := httptest.NewRecorder()
	handle(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/completions",
		strings.NewReader(`{"messages":[{"role":"user","content":"## ACTION\nRESPOND_WITH: fixed answer"}]}`)))
	if !strings.Contains(rec.Body.String(), "fixed answer") {
		t.Errorf("the fixed answer must be used: %s", rec.Body.String())
	}
}

// TestHandleWithAnUnreadableBody: a body that cannot be read must not panic; the
// phase simply comes out as unknown.
func TestHandleWithAnUnreadableBody(t *testing.T) {
	atomic.StoreInt32(&executionAttempts, 0)
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", io.NopCloser(brokenReader{}))
	req.ContentLength = -1

	rec := httptest.NewRecorder()
	handle(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("code = %d", rec.Code)
	}
}

// brokenReader fails on every read, to exercise the error paths.
type brokenReader struct{}

func (brokenReader) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

// TestTheReplyDelayIsOptionalAndDefaultsToOff: the delay exists so a run can be observed in
// flight, and it must change NOTHING for every other caller. A mock that silently slowed down
// would make every e2e run slower for no reason, and the default is what keeps that from
// happening.
func TestTheReplyDelayIsOptionalAndDefaultsToOff(t *testing.T) {
	if got := envDelayMS(); got != 0 {
		t.Fatalf("with no environment set the delay is %d, want 0", got)
	}
	t.Setenv("MOCKLLM_DELAY_MS", "25")
	if got := envDelayMS(); got != 25 {
		t.Errorf("MOCKLLM_DELAY_MS=25 read back as %d", got)
	}
	// A malformed or negative value is treated as off rather than as a huge sleep, which would
	// look like a hung gateway.
	for _, bad := range []string{"", "soon", "-5"} {
		t.Setenv("MOCKLLM_DELAY_MS", bad)
		if got := envDelayMS(); got != 0 {
			t.Errorf("MOCKLLM_DELAY_MS=%q read back as %d, want 0", bad, got)
		}
	}
}

// TestAConfiguredDelayActuallySlowsAReply: the flag is only useful if it reaches the handler, so
// this measures the wall clock rather than trusting the wiring.
func TestAConfiguredDelayActuallySlowsAReply(t *testing.T) {
	atomic.StoreInt64(&replyDelayMS, 30)
	t.Cleanup(func() { atomic.StoreInt64(&replyDelayMS, 0) })

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions",
		strings.NewReader("## ANALYSIS OF THE TASK"))

	started := time.Now()
	handle(rec, req)
	if elapsed := time.Since(started); elapsed < 25*time.Millisecond {
		t.Fatalf("the reply took %v with a 30ms delay configured, so the delay is not applied", elapsed)
	}
}

// TestAStreamedRequestIsAnsweredAsAStream: the agent streams its phases so the user can watch
// the model think, and the mock answers the way a real provider does - reasoning tokens first,
// then the reply in fragments that add up to exactly the non-streamed reply.
func TestAStreamedRequestIsAnsweredAsAStream(t *testing.T) {
	atomic.StoreInt32(&executionAttempts, 0)
	old := atomic.LoadInt64(&replyDelayMS)
	atomic.StoreInt64(&replyDelayMS, 20)
	defer atomic.StoreInt64(&replyDelayMS, old)

	rec := httptest.NewRecorder()
	body := `{"stream":true,"messages":[{"role":"user","content":"## ANALYSIS OF THE TASK"}]}`
	handle(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body)))

	if ct := rec.Header().Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content type = %q", ct)
	}
	var thought, content strings.Builder
	for _, line := range strings.Split(rec.Body.String(), "\n") {
		payload, ok := strings.CutPrefix(line, "data: ")
		if !ok || payload == "[DONE]" {
			continue
		}
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content          string `json:"content"`
					ReasoningContent string `json:"reasoning_content"`
				} `json:"delta"`
			} `json:"choices"`
		}
		if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
			t.Fatalf("bad frame %q: %v", payload, err)
		}
		thought.WriteString(chunk.Choices[0].Delta.ReasoningContent)
		content.WriteString(chunk.Choices[0].Delta.Content)
	}
	if !strings.Contains(rec.Body.String(), "data: [DONE]") {
		t.Error("the stream must end with [DONE]")
	}
	if thought.Len() == 0 {
		t.Error("the stream must carry reasoning tokens")
	}
	if content.String() != contentJSON("analyze", 0) {
		t.Errorf("the fragments must add up to the reply: %q", content.String())
	}

	// A scripted reply streams too, and a non-openai dialect never does.
	rec = httptest.NewRecorder()
	handle(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/completions",
		strings.NewReader(`{"stream":true,"messages":[{"content":"RESPOND_WITH: fixed"}]}`)))
	if !strings.Contains(rec.Body.String(), `"content":"fixed`) {
		t.Errorf("scripted reply not streamed: %s", rec.Body.String())
	}
	rec = httptest.NewRecorder()
	handle(rec, httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(`{"stream":true}`)))
	if strings.Contains(rec.Body.String(), "data: ") {
		t.Error("the anthropic dialect is not streamed")
	}
}

// TestTheSynthesisReplyIsAFullStructuredReport: the final answer is a report with every section,
// so a front end can be driven against the whole shape and not just the sentence.
func TestTheSynthesisReplyIsAFullStructuredReport(t *testing.T) {
	var rep struct {
		Status       string           `json:"status"`
		Summary      string           `json:"summary"`
		Changes      []map[string]any `json:"changes"`
		Verification []map[string]any `json:"verification"`
		Risks        []string         `json:"risks"`
		NextSteps    []string         `json:"next_steps"`
	}
	if err := json.Unmarshal([]byte(contentJSON("synthesize", 1)), &rep); err != nil {
		t.Fatalf("the synthesis reply is not JSON: %v", err)
	}
	missing := rep.Status != "done" || rep.Summary == "" || len(rep.Changes) == 0
	if missing || len(rep.Verification) < 2 || len(rep.Risks) == 0 || len(rep.NextSteps) == 0 {
		t.Errorf("the report is missing a section: %+v", rep)
	}
}

// With MOCK_SUGGESTIONS set the report proposes follow-ups, and stays valid JSON; without it the
// report has none, so the other checks keep the answer they were written against.
func TestSynthesizeProposesSuggestionsWhenAsked(t *testing.T) {
	var plain struct {
		Suggestions []any `json:"suggestions"`
	}
	if err := json.Unmarshal([]byte(contentJSON("synthesize", 1)), &plain); err != nil || plain.Suggestions != nil {
		t.Fatalf("by default the report proposes nothing: %v %+v", err, plain)
	}
	t.Setenv("MOCK_SUGGESTIONS", "1")
	var with struct {
		Summary     string `json:"summary"`
		Suggestions []struct {
			Title string `json:"title"`
		} `json:"suggestions"`
	}
	if err := json.Unmarshal([]byte(contentJSON("synthesize", 1)), &with); err != nil {
		t.Fatalf("the report must stay JSON: %v", err)
	}
	if with.Summary == "" || len(with.Suggestions) != 2 || with.Suggestions[0].Title != "test the empty report" {
		t.Fatalf("report = %+v", with)
	}
}

// TestPlanModeIsAskedToRunACommandThenAnswers: plan mode offers execute_command, and the mock
// reasons, says what it will do and calls it once; with the result in the conversation it answers.
func TestPlanModeIsAskedToRunACommandThenAnswers(t *testing.T) {
	tools := `"tools":[{"function":{"name":"execute_command"}}]`
	ask := func(body string) string {
		rec := httptest.NewRecorder()
		handle(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body)))
		return rec.Body.String()
	}
	first := ask(`{"stream":true,` + tools + `,"messages":[{"role":"user","content":"hi"}]}`)
	wants := []string{"reasoning_content", "Let me look", `"name":"execute_command"`, "tool_calls", "[DONE]"}
	if args := argumentsIn(t, first); args != `{"command":"ls -la"}` {
		t.Errorf("the pieces of the arguments join as %s", args)
	}
	for _, want := range wants {
		if !strings.Contains(first, want) {
			t.Errorf("first round lacks %q: %s", want, first)
		}
	}
	second := ask(`{"stream":true,` + tools + `,"messages":[{"role":"tool","content":"x"}]}`)
	if !strings.Contains(second, "The workspac") || strings.Contains(second, "tool_calls") {
		t.Errorf("second round must answer: %s", second)
	}
}

// argumentsIn joins the pieces of the arguments of a streamed call.
func argumentsIn(t *testing.T, stream string) string {
	t.Helper()
	var joined strings.Builder
	for _, line := range strings.Split(stream, "\n") {
		var chunk struct {
			Choices []struct {
				Delta struct {
					ToolCalls []struct {
						Function struct {
							Arguments string `json:"arguments"`
						} `json:"function"`
					} `json:"tool_calls"`
				} `json:"delta"`
			} `json:"choices"`
		}
		if json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &chunk) != nil {
			continue
		}
		for _, call := range chunk.Choices[0].Delta.ToolCalls {
			joined.WriteString(call.Function.Arguments)
		}
	}
	return joined.String()
}

// TestDirectModeGetsItWrongThenRight: offered write_file, the mock writes the wrong content, answers
// that it is done, and writes the right one when it is sent back; its arguments arrive in pieces unless
// they are asked for whole.
func TestDirectModeGetsItWrongThenRight(t *testing.T) {
	defer func(old int) { argumentPiece = old }(argumentPiece)
	ask := func(messages string) string {
		rec := httptest.NewRecorder()
		handle(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(
			`{"stream":true,"tools":[{"function":{"name":"write_file"}}],"messages":[{"role":"user"}`+messages+`]}`)))
		return rec.Body.String()
	}
	const wrote = `,{"role":"assistant"},{"role":"tool"}`
	for _, piece := range []int{9, 0} {
		argumentPiece = piece
		first, again := ask(""), ask(wrote+`,{"role":"assistant"},{"role":"user"}`)
		if got := argumentsIn(t, first); got != `{"content":"content-invalid","path":"report.txt"}` {
			t.Errorf("first: %s", got)
		}
		if got := argumentsIn(t, again); got != `{"content":"content-valid","path":"report.txt"}` {
			t.Errorf("sent back: %s", got)
		}
		if whole := strings.Contains(first, "content-invalid"); whole != (piece == 0) {
			t.Errorf("pieces of %d: whole = %v", piece, whole)
		}
	}
	if done := ask(wrote); !strings.Contains(done, "I wrote repo") || strings.Contains(done, "tool_calls") {
		t.Errorf("with the file written it answers: %s", done)
	}
}

// TestAuditReplyMeetsItsCriterion: the audit of a claim answers that the criterion is met, so a
// run driven against this mock is never sent back by it.
func TestAuditReplyMeetsItsCriterion(t *testing.T) {
	var rep struct {
		Criteria []struct {
			Met bool `json:"met"`
		} `json:"criteria"`
	}
	if err := json.Unmarshal([]byte(contentJSON("audit", 1)), &rep); err != nil ||
		len(rep.Criteria) != 1 || !rep.Criteria[0].Met {
		t.Fatalf("audit reply = %+v, %v", rep, err)
	}
}

// TestEvalCommandSolvesTheModelChecksTasksOnRequest: with MOCK_EVAL the mock does the fixed tasks of
// the model check right, or (regress) gets two of them wrong; unset, it answers as it always did.
func TestEvalCommandSolvesTheModelChecksTasksOnRequest(t *testing.T) {
	prompt := "Fix it. The file letter.txt has a misspelled word."
	t.Setenv("MOCK_EVAL", "")
	if got := evalCommand(prompt); got != "" {
		t.Errorf("unset: %q", got)
	}
	t.Setenv("MOCK_EVAL", "solve")
	if got := evalCommand(prompt); !strings.Contains(got, "letter.txt") {
		t.Errorf("solve: %q", got)
	}
	if got := evalCommand("Rename old.txt to new.txt"); got != "mv old.txt new.txt" {
		t.Errorf("solve: %q", got)
	}
	if got := evalCommand("something else"); got != "" {
		t.Errorf("a prompt that is not a task: %q", got)
	}
	t.Setenv("MOCK_EVAL", "regress")
	if got := evalCommand(prompt); got != "" {
		t.Errorf("regress should get it wrong: %q", got)
	}
	if got := evalCommand("Rename old.txt to new.txt"); got == "" {
		t.Error("regress still does the others")
	}

	atomic.StoreInt32(&executionAttempts, 0)
	rec := httptest.NewRecorder()
	handle(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/completions",
		strings.NewReader(`{"messages":[{"role":"user","content":"## ACTION Rename old.txt to new.txt"}]}`)))
	if !strings.Contains(rec.Body.String(), "mv old.txt new.txt") {
		t.Errorf("the execution reply = %s", rec.Body.String())
	}
}

// TestEvalMockReportsTokensOnlyWhenAsked: the model check measures spending, so its mock says how
// many tokens a reply took; every other caller gets the reply it always got.
func TestEvalMockReportsTokensOnlyWhenAsked(t *testing.T) {
	t.Setenv("MOCK_EVAL", "")
	if _, ok := openAIBody("x")["usage"]; ok {
		t.Error("no usage unless asked")
	}
	t.Setenv("MOCK_EVAL", "solve")
	if _, ok := openAIBody("x")["usage"]; !ok {
		t.Error("usage expected with MOCK_EVAL")
	}
}
