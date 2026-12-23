package devbox

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
)

// deadPid is the id of a process that has ended.
func deadPid(t *testing.T) int {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	return cmd.Process.Pid
}

func labelOf(pid int) string { return host + "/" + strconv.Itoa(pid) + "/other" }

func TestAProcessIsGoneOnlyWhenItIsKnownToBe(t *testing.T) {
	for label, want := range map[string]bool{
		process:                 false,
		labelOf(os.Getpid()):    true, // an earlier process that had this one's id
		labelOf(os.Getppid()):   false,
		labelOf(deadPid(t)):     true,
		labelOf(-1):             false,
		"":                      false,
		host + "/x/other":       false,
		"another-machine/1/two": false,
	} {
		if got := processGone(label); got != want {
			t.Errorf("processGone(%q) = %v, want %v", label, got, want)
		}
	}
	t.Cleanup(func() { findProcess = os.FindProcess })
	findProcess = func(int) (*os.Process, error) { return nil, errors.New("the parameter is incorrect") }
	if !processGone(labelOf(os.Getppid())) {
		t.Error("where asking for a process that is not there is an error, it is gone")
	}
}

// TestStartingLeavesTheBoxesOfAnotherMotitaAlone: a gateway that starts removes what a dead process
// left, and nothing of one that runs, says nothing or cannot be read.
func TestStartingLeavesTheBoxesOfAnotherMotitaAlone(t *testing.T) {
	dead := labelOf(deadPid(t))
	owners := map[string]string{"dead1": dead, "stuck": dead, "alive": labelOf(os.Getppid()), "older": ""}
	f := &fake{answer: func(a []string) ([]byte, error) {
		id := a[len(a)-1]
		switch {
		case a[0] == "ps":
			var sb strings.Builder
			for _, id := range []string{"dead1", "stuck", "alive", "older", "vanished"} {
				sb.WriteString(id + "|motita-box-" + id + "|img|Up|now\n")
			}
			return []byte(sb.String()), nil
		case a[0] == "inspect" && id == "vanished":
			return []byte("no such object"), errors.New("exit 1")
		case a[0] == "inspect":
			return []byte(`{"motita.box":"1","motita.process":"` + owners[id] + `"}`), nil
		case a[0] == "rm" && id == "stuck":
			return nil, errors.New("exit 1")
		default:
			return nil, nil
		}
	}}
	f.install(t)
	if n := SweepDead(context.Background()); n != 1 {
		t.Errorf("removed %d", n)
	}
	var removed, pruned []string
	for _, c := range f.calls {
		switch c[1] {
		case "rm":
			removed = append(removed, c[len(c)-1])
		case "network", "image":
			pruned = append(pruned, c[len(c)-1])
		}
	}
	if strings.Join(removed, " ") != "dead1 stuck" {
		t.Errorf("removed %v", removed)
	}
	test := "label=motita.process=" + dead
	if strings.Join(pruned, " ") != test+" "+test {
		t.Errorf("pruned %v, want what the dead process left and nothing else", pruned)
	}
	lookPath = func(string) (string, error) { return "", errors.New("none") }
	if n := SweepDead(context.Background()); n != 0 {
		t.Errorf("without a runtime: %d", n)
	}
}

func TestEverythingOfABoxSaysWhoseItIs(t *testing.T) {
	m := New(Runtime{Bin: "podman"}, "ab12")
	if got := strings.Join(m.labels(), " "); !strings.Contains(got, "--label motita.process="+process) {
		t.Errorf("labels = %q", got)
	}
	if got := m.composeOverride([]string{"web"}); strings.Count(got, `motita.process: "`+process+`"`) != 2 {
		t.Errorf("the service and the network are both ours:\n%s", got)
	}
}
