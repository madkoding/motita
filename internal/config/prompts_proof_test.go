package config

import (
	"strings"
	"testing"
)

// TestThePromptsDemandProofOfNewBehaviour: an agent that writes a component and stops has done
// half the work. The execute prompt must make a test part of the change and forbid "done" before
// it was seen passing; the analysis must make the proof a success criterion, and the shipped
// procedure it points at must say the same.
func TestThePromptsDemandProofOfNewBehaviour(t *testing.T) {
	for name, tc := range map[string]struct{ text, want string }{
		"execute leaves a test": {BaseExecuteTemplate.User, "LEAVE THE CHANGE PROVEN"},
		"execute runs it before done": {BaseExecuteTemplate.User,
			"Only report \"done\": true after you have seen the new test pass"},
		"execute points at the skill":  {BaseExecuteTemplate.User, "verifying-a-change"},
		"execute points at the audit":  {BaseExecuteTemplate.User, "auditing-code"},
		"execute points at the vulns":  {BaseExecuteTemplate.User, "finding-vulnerabilities"},
		"execute points at the design": {BaseExecuteTemplate.User, "designing-a-change"},
		"execute points at the review": {BaseExecuteTemplate.User, "reviewing-a-design"},
		"execute commits are semantic": {BaseExecuteTemplate.User, "type(scope): description"},
		"execute links the pr":         {BaseExecuteTemplate.User, "[owner/repo#12](url)"},
		"execute watches the ci":       {BaseExecuteTemplate.User, "motita forge pr watch"},
		"execute never polls the pr":   {BaseExecuteTemplate.User, "Never poll the pull request"},
		"analysis has a proof section": {BaseAnalyzeTemplate.User, "SUCCESS CRITERIA MUST BE PROVABLE"},
	} {
		if !strings.Contains(tc.text, tc.want) {
			t.Errorf("%s: the prompt must contain %q", name, tc.want)
		}
	}
}

// TestTheSynthesisPromptAsksForTheReportShape: the final answer is data a front end draws, so the
// prompt has to name every field the program decodes (see agent.Report).
func TestTheSynthesisPromptAsksForTheReportShape(t *testing.T) {
	for _, key := range []string{`"status"`, `"summary"`, `"changes"`, `"verification"`, `"risks"`, `"next_steps"`,
		`"evidence"`} {
		if !strings.Contains(BaseSynthesizeTemplate.User, key) {
			t.Errorf("the synthesis prompt must ask for %s", key)
		}
	}
}

// TestTheExecutePromptTellsTheAgentHowToGetToTheWriting: reported from a real session that read
// for thirteen rounds and wrote nothing. The prompt has to say that a change ends in files, that
// exploring is one round and not one file per round, and how to write.
func TestTheExecutePromptTellsTheAgentHowToGetToTheWriting(t *testing.T) {
	for _, want := range []string{
		"HOW A ROUND OF WORK GOES",
		"LOOK before you change, and batch it",
		"in ONE round's \"actions\"",
		"you are avoiding the writing",
		"WRITE in the same round as the last thing you needed to read",
		"heredoc",
		"every layer is done",
		"Reading is not progress by itself",
	} {
		if !strings.Contains(BaseExecuteTemplate.User, want) {
			t.Errorf("the execute prompt must contain %q", want)
		}
	}
}

// TestTheExecutePromptPutsTheGoalAboveThePlan: a person felt the agent carried out its plan "dumbly":
// the plan and the criteria are written before the code is read, and a run that follows them to the
// letter keeps a step the code showed to be wrong. The prompt has to say they are a first guess,
// that the run changes course and says why, and that scope stays the person's.
func TestTheExecutePromptPutsTheGoalAboveThePlan(t *testing.T) {
	for _, want := range []string{
		"WORK FROM WHAT THE PERSON WANTS, NOT FROM THE LETTER",
		"written BEFORE anyone read the code",
		"CHANGE COURSE",
		"Following a step you know is wrong is a failure",
		"Scope stays the person's",
	} {
		if !strings.Contains(BaseExecuteTemplate.User, want) {
			t.Errorf("the execute prompt must contain %q", want)
		}
	}
	for _, want := range []string{"about the OUTCOME the person wants", "the work adapts them"} {
		if !strings.Contains(BaseAnalyzeTemplate.User, want) {
			t.Errorf("the analysis prompt must contain %q", want)
		}
	}
}

// TestTheExecutePromptTeachesGettingToTheFinish: a real run read for thirteen rounds and wrote
// nothing. The prompt has to say what order the work goes in, on any project, and when to stop.
func TestTheExecutePromptTeachesGettingToTheFinish(t *testing.T) {
	for _, want := range []string{
		"LOOK before you change",
		"Create files with \"write_file\" and change them with \"edit_file\"",
		"no node_modules, no venv, no vendor",
		"RUN the project's own checks",
		"Then stop: do not re-read what you just wrote",
		"skip recall, threads and background agents",
		"say in \"notes\" exactly what is left",
	} {
		if !strings.Contains(BaseExecuteTemplate.User, want) {
			t.Errorf("the execute prompt must contain %q", want)
		}
	}
}

// TestTheExecutePromptTeachesHowToCheck: a real run saw 22 server tests fail, called them
// pre-existing without comparing, and never tested the endpoint it had written. The prompt has to
// say how to test, how to read a failure, and what to do when the environment is what is broken.
func TestTheExecutePromptTeachesHowToCheck(t *testing.T) {
	for _, want := range []string{
		"HOW TO CHECK WHAT YOU WROTE, AND WHAT TO DO WHEN A CHECK FAILS",
		"copy its shape",
		"Run your test by itself first",
		"the exit status you see is tail's",
		"echo \"exit=$?\"",
		"is the next piece of work",
		"PROVE it: run the same check",
		"git stash",
		"Never leave new code untested because the old tests are red",
		"do not retry the same way more than twice",
		"a component test instead of a screenshot",
	} {
		if !strings.Contains(BaseExecuteTemplate.User, want) {
			t.Errorf("the execute prompt must contain %q", want)
		}
	}
}

// TestThePromptsForbidFakeChecks: reported from a Laravel session where a missing phpunit became an
// executable that exits 0 behind a composer script, and `composer test` reported a pass with no
// test run. The execute prompt forbids the stand-in and names the three outcomes of a check, the
// audit refuses simulated evidence, and the synthesis keeps "could not run" apart from "pass".
func TestThePromptsForbidFakeChecks(t *testing.T) {
	for name, tc := range map[string]struct{ text, want string }{
		"execute forbids a stand-in":   {BaseExecuteTemplate.User, "Never write a stand-in for a tool or a check"},
		"execute names three states":   {BaseExecuteTemplate.User, "THREE states"},
		"execute stops on a blocker":   {BaseExecuteTemplate.User, "NOT VALIDATED:"},
		"execute uses the native tool": {BaseExecuteTemplate.User, "php artisan test"},
		"execute looks before it says": {BaseExecuteTemplate.User, "git worktree list"},
		"audit refuses simulations":    {BaseAuditTemplate.User, "Evidence that is simulated does not count"},
		"synthesis has a third state":  {BaseSynthesizeTemplate.User, "A check has THREE outcomes"},
	} {
		if !strings.Contains(tc.text, tc.want) {
			t.Errorf("%s: the prompt must contain %q", name, tc.want)
		}
	}
}
