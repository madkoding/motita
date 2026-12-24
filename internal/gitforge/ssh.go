package gitforge

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
)

// SSHCommand is the argument that makes the motita binary run ssh for git the way the user's own
// git would: git runs `motita git-ssh <ssh arguments>`.
const SSHCommand = "git-ssh"

// noSSHPrompt keeps ssh from asking on the terminal. ssh opens it by itself, past every
// redirection, so a passphrase or a password asked there was drawn over motita's screen and took
// what the user typed into it. ssh still asks through the user's askpass program when there is one.
const noSSHPrompt = "SSH_ASKPASS_REQUIRE=force"

// RunSSH runs the user's ssh with args and returns its exit code.
//
// A command of the agent has a HOME of its own (see GitEnv). ssh finds ~/.ssh regardless, but the
// command git runs in its place, `core.sshCommand = ssh -i ~/.ssh/work`, is a shell line and was
// given the wrong home, as were the files a `~/` include names. Here both are read with the real one.
func RunSSH(ctx context.Context, args []string, in io.Reader, out, errOut io.Writer) int {
	env := MachineEnv(os.Environ())
	line := userSSH(ctx, env)
	// The line goes to a shell with the arguments after it, which is how git runs it.
	cmd := exec.CommandContext(ctx, "sh", append([]string{"-c", line + ` "$@"`, line}, args...)...) // #nosec G204 -- the ssh command of the user's own git configuration, as git runs it.
	cmd.Env, cmd.Stdin, cmd.Stdout, cmd.Stderr = env, in, out, errOut
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &exit) && exit.ExitCode() > 0:
		return exit.ExitCode()
	default:
		return 255 // what ssh itself answers when it could not connect
	}
}

// userSSH is the ssh command git would use here, in git's own order of precedence.
func userSSH(ctx context.Context, env []string) string {
	program := "ssh"
	for _, kv := range env {
		switch k, v, _ := strings.Cut(kv, "="); k {
		case "GIT_SSH_COMMAND":
			// This program itself, when nobody carried the user's: it would run itself for ever.
			if !strings.HasSuffix(v, " "+SSHCommand) {
				return v
			}
		case "GIT_SSH":
			program = shellQuote(v)
		default:
			// Nothing to do with ssh.
		}
	}
	c, cancel := context.WithTimeout(ctx, machineTimeout)
	defer cancel()
	if line, err := runMachine(c, env, "", "git", "config", "--get", "core.sshCommand"); err == nil && strings.TrimSpace(line) != "" {
		return strings.TrimSpace(line)
	}
	return program
}
