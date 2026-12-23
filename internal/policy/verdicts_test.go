package policy

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/madkoding/motita/internal/readonly"
)

// verdictModes are the columns of the verdict table: the default, the same where nothing confines a
// command, that with the project's own code trusted (sandbox.ask_unconfined_runs: false), and with
// the whole disk allowed. Plan mode is the last column.
var verdictModes = []Mode{
	{Enforce: true},
	{Enforce: true, Unconfined: true},
	{Enforce: true, Unconfined: true, TrustUnconfinedRuns: true},
	{Enforce: true, FullDisk: true},
}

// verdictColumns is what the table holds before the line itself.
var verdictColumns = regexp.MustCompile(`^(?:(?:allow|ask|deny) +){5}\| \S+ *\| `)

const verdictHeader = `# What the guardrails answer to each line, one column per mode:
#
#   default | unconfined | unconfined, project code trusted | full disk | plan mode | rule (default) | line
#
# The file is generated, so that a change of the rules shows in its diff every line that stops asking
# or starts to: UPDATE_VERDICTS=1 go test -run TestVerdictTable ./internal/policy
# A new line is added at the end of its section, with nothing before it. \n is a new line.
`

// TestVerdictTable compares what the guardrails say with the table under testdata, so no change of
// the rules moves a line between silence, a question and a refusal without the diff showing it.
func TestVerdictTable(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the table holds POSIX paths")
	}
	const path = "testdata/verdicts.txt"
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	dir := verdictWorkspace(t)
	var out strings.Builder
	out.WriteString(verdictHeader)
	for _, row := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if strings.HasPrefix(row, "#") && !strings.HasPrefix(row, "##") || row == "" {
			continue
		}
		if strings.HasPrefix(row, "##") {
			out.WriteString("\n" + row + "\n")
			continue
		}
		out.WriteString(verdictRow(verdictColumns.ReplaceAllString(row, ""), dir) + "\n")
	}
	if os.Getenv("UPDATE_VERDICTS") != "" {
		if err := os.WriteFile(path, []byte(out.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, got := strings.Split(string(raw), "\n"), strings.Split(out.String(), "\n")
	for i := range got {
		if i >= len(want) || got[i] != want[i] {
			t.Errorf("row %d of %s: got\n  %s\nand the table says\n  %s\n(UPDATE_VERDICTS=1 rewrites it)",
				i+1, path, got[i], append(want, make([]string, len(got))...)[i])
		}
	}
}

// verdictRow is one row of the table.
func verdictRow(cell, dir string) string {
	line := strings.ReplaceAll(cell, `\n`, "\n")
	verdicts := make([]string, 0, len(verdictModes)+1)
	rule := ""
	for i, m := range verdictModes {
		d := m.DecideLine(line, dir)
		if i == 0 {
			rule = d.Rule
		}
		verdicts = append(verdicts, fmt.Sprintf("%-5s", d.Verdict))
	}
	return fmt.Sprintf("%s %-5s | %-26s | %s", strings.Join(verdicts, " "), planVerdict(line), rule, cell)
}

// planVerdict is what plan mode answers: it runs one program without a shell, or refuses.
func planVerdict(line string) string {
	name, args, err := readonly.SplitCommand(line)
	if err == nil && readonly.Check(name, args).Allowed {
		return "allow"
	}
	return "deny"
}

// verdictWorkspace is the folder the lines of the table run in: a repository with a few files.
func verdictWorkspace(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, d := range []string{"scripts", "src", "sub", ".git/hooks", ".git/info", ".venv/bin"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{"a", "b", "f", "go.mod", "scripts/x.sh", ".git/config", ".git/HEAD", ".venv/bin/activate"} {
		if err := os.WriteFile(filepath.Join(dir, f), nil, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}
