// Package execx holds the process execution primitives shared by the anchor
// (Layer A) and the sandbox (Layer C).
//
// This is where the blood was spilled: really killing a command that expires.
// `exec.CommandContext` only kills the direct process; its children (`sleep`, a
// script with pipes) stay alive holding the output pipe open and `Wait` keeps
// waiting well past the deadline. Verified: a `sleep 30` with a 1 s timeout
// used to take 5 s. The fix is a process group of its own, SIGKILL to the
// group and a bounded WaitDelay.
package execx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// Request describes a command to run.
type Request struct {
	Command     string
	Args        []string
	Dir         string
	Environment []string // nil = inherit the process' own
	Timeout     time.Duration
	MaxOutput   int64 // bytes of combined output (0 = 256 KiB)
	Stdin       []byte
	// Unconfined exempts the command from the sandbox's confinement altogether. It is set when the
	// policy is off, and for an approved command that needs privileges the confinement would take
	// from it (sudo and the other set-user-ID programs).
	Unconfined bool
	// Approved marks a command the policy asked about and a person allowed by name. It may write
	// anywhere and is given git's logins, but still cannot read motita's configuration, stored
	// keys and model logins: the user approved the command, not handing those to it.
	Approved bool
	// SystemToolsFirst puts the system's directories ahead of the tools directory on PATH. The
	// anchor sets it: the tools directory is written by the agent, and the programs a gate runs
	// (make, go, npm...) must be the system's, not a stand-in the run left there.
	SystemToolsFirst bool
}

// limitedBuffer accumulates up to max bytes and marks whether anything was cut,
// without making the writing process fail.
type limitedBuffer struct {
	buf       bytes.Buffer
	max       int64
	truncated bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	space := b.max - int64(b.buf.Len())
	if space <= 0 {
		b.truncated = true
		return len(p), nil
	}
	if space < int64(len(p)) {
		b.buf.Write(p[:space])
		b.truncated = true
		return len(p), nil
	}
	b.buf.Write(p)
	return len(p), nil
}

// Run executes the command with a process group and a real timeout. It returns
// the combined output (stdout+stderr), the exit code and an explicit error if
// the command could not be launched, expired or finished with a non-zero code.
func Run(ctx context.Context, p Request) (string, bool, int, error) {
	if strings.TrimSpace(p.Command) == "" {
		return "", false, -1, fmt.Errorf("empty command")
	}

	timeout := p.Timeout
	if timeout <= 0 {
		timeout = 120 * time.Second
	}
	max := p.MaxOutput
	if max <= 0 {
		max = 256 << 10
	}

	childCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// #nosec G204 -- running the command the agent asked for is the purpose of this package; the sandbox limits it.
	cmd := exec.CommandContext(childCtx, p.Command, p.Args...)
	cmd.Dir = p.Dir
	if p.Environment != nil {
		cmd.Env = p.Environment
	}
	if p.Stdin != nil {
		cmd.Stdin = bytes.NewReader(p.Stdin)
	}

	configureGroup(cmd)
	cmd.Cancel = func() error { return killGroup(cmd) }
	cmd.WaitDelay = 2 * time.Second

	output := &limitedBuffer{max: max}
	cmd.Stdout = output
	cmd.Stderr = output

	start := time.Now()
	err := cmd.Run()
	// What the command left running in the background (`cmd &`) goes with it, not only on a
	// timeout: an anchor check that starts a server would otherwise leak it past the run.
	killLeftovers(cmd)
	duration := time.Since(start)
	text := output.buf.String()

	if childCtx.Err() == context.DeadlineExceeded {
		return text, output.truncated, -1, fmt.Errorf(
			"the command exceeded the limit of %s and was terminated (process group sent SIGKILL)", timeout)
	}
	if errors.Is(err, exec.ErrWaitDelay) {
		// The command exited 0, and only a child it left behind held the output open past
		// WaitDelay. The run succeeded.
		err = nil
	}

	exit := 0
	if err != nil {
		var ee *exec.ExitError
		if ok := asExitError(err, &ee); ok {
			exit = ee.ExitCode()
			if exit < 0 {
				// Terminated by a signal (e.g. SIGKILL from the sandbox).
				return text, output.truncated, exit, fmt.Errorf(
					"the command was terminated by a signal (exit=%d) after %s", exit, duration.Round(time.Millisecond))
			}
			return text, output.truncated, exit, nil
		}
		return text, output.truncated, -1, fmt.Errorf("could not run %q: %w", p.Command, err)
	}
	_ = duration
	return text, output.truncated, exit, nil
}
