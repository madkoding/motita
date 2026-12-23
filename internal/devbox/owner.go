package devbox

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"strconv"
	"strings"
	"syscall"
)

// WHOSE BOX IT IS.
//
// Several motita processes share one container runtime: a gateway, a terminal, a second gateway. A
// box left by one that died is only told from a box another one is using by the process it belongs
// to, so everything of ours carries it.

// host is this machine's name: a process id means nothing on another one.
var host, _ = os.Hostname()

// process is this process, as ProcessLabel carries it: the machine, the process id, and a random part
// that tells it from an earlier one that had the same id.
var process = host + "/" + strconv.Itoa(os.Getpid()) + "/" + rand.Text()

// processGone says the process a label names is known to have ended. One of another machine, or a label
// that cannot be read, is not known to have.
func processGone(label string) bool {
	parts := strings.Split(label, "/")
	if len(parts) != 3 || parts[0] != host {
		return false
	}
	pid, err := strconv.Atoi(parts[1])
	switch {
	case err != nil || pid <= 0:
		return false
	case pid == os.Getpid():
		return label != process
	default:
		return !running(pid)
	}
}

// findProcess is a variable because only Windows fails here, for a process that is not there.
var findProcess = os.FindProcess

// running says whether a process with that id exists. Where the system cannot say, it does.
func running(pid int) bool {
	p, err := findProcess(pid)
	if err != nil {
		return false
	}
	defer func() { _ = p.Release() }()
	err = p.Signal(syscall.Signal(0))
	return !errors.Is(err, os.ErrProcessDone) && !errors.Is(err, syscall.ESRCH)
}

// SweepDead removes the containers of ours whose process ended without removing them (a crash, a
// kill), with their networks and images. The boxes of a motita that still runs are left alone, and so
// are those of a version that did not say whose they are: Sweep removes them. It returns how many
// containers it removed.
func SweepDead(ctx context.Context) int {
	bin, list, _ := Active(ctx)
	n, gone := 0, map[string]bool{}
	for _, c := range list {
		out, _ := runCmd(ctx, bin, "inspect", "--format", "{{json .Config.Labels}}", c.ID)
		var labels map[string]string
		_ = json.Unmarshal(out, &labels) // unreadable is a box whose process is not known
		owner := labels[ProcessLabel]
		if !processGone(owner) {
			continue
		}
		if _, err := runCmd(ctx, bin, "rm", "-f", c.ID); err == nil {
			n++
		}
		gone[owner] = true
	}
	for owner := range gone {
		tidy(ctx, bin, "label="+ProcessLabel+"="+owner)
	}
	return n
}
