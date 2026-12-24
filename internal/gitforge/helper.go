package gitforge

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// HelperCommand is the argument that makes the motita binary act as a git
// credential helper: git runs `motita git-credential get`.
const HelperCommand = "git-credential"

// RunHelper implements git's credential protocol for the logins motita holds.
//
// `get` answers with the stored token for the host git is asking about. For a host
// that is not connected it answers with what the user's own helpers have, when the
// command runs with another HOME and so git could not reach them itself (see GitEnv),
// and says nothing otherwise: git asks the next helper. `store` and `erase` are
// accepted and ignored: the logins are managed by the user, never rewritten by a git
// command that had a wrong password once.
func (s Store) RunHelper(ctx context.Context, action string, in io.Reader, out io.Writer) {
	if action != "get" {
		// Drain the request: git writes it before it reads, and closing early is a
		// broken pipe in its output.
		_, _ = io.Copy(io.Discard, in)
		return
	}
	req := map[string]string{}
	sc := bufio.NewScanner(in)
	for sc.Scan() {
		line := sc.Text()
		if line == "" {
			break
		}
		if k, v, ok := strings.Cut(line, "="); ok {
			req[k] = v
		}
	}
	if req["host"] == "" {
		return
	}
	if svc, ok := s.forQuestion(req["protocol"], req["host"]); ok {
		if cred, err := s.stored(ctx, svc); err == nil && cred.AccessToken != "" {
			fmt.Fprintf(out, "username=%s\npassword=%s\n", GitUser(svc, cred), cred.AccessToken)
			return
		}
	}
	// Any host and any protocol git asks about: which ones the user has a login for is theirs to say.
	if os.Getenv(machineEnvPrefix+"HOME") == "" {
		return
	}
	if user, pass := fillCredential(ctx, MachineEnv(os.Environ()), req); pass != "" {
		fmt.Fprintf(out, "username=%s\npassword=%s\n", user, pass)
	}
}

// forQuestion is the service of a host git asks about. Its login only goes where it was connected:
// one for an https server is never sent over http. A server connected without a port is the same one
// on another https port.
func (s Store) forQuestion(protocol, host string) (Service, bool) {
	insecure := protocol == "http"
	if !insecure && protocol != "https" {
		return Service{}, false
	}
	if svc, ok := s.at(strings.ToLower(host), insecure, true); ok && svc.Insecure == insecure {
		return svc, true
	}
	if insecure {
		return Service{}, false
	}
	svc, ok := s.at(strings.ToLower(hostOnly(host)), false, true)
	return svc, ok && !svc.Insecure
}

// hostOnly drops the port git appends to a host that is not on 443.
func hostOnly(h string) string {
	host, _, _ := strings.Cut(h, ":")
	return host
}

// GitEnv is the environment that lets a `git` command run for the agent see
// what the user's terminal sees: it names motita as a credential helper, makes git
// fail instead of prompting for a password nobody can type, and points at the
// user's own git configuration.
//
// It exists because the agent's shell runs with a HOME of its own, so a
// worktree's git found neither the user's ~/.gitconfig (their identity, their
// credential helpers) nor any login: the credentials the user had configured
// globally were invisible exactly where they were needed.
//
// exe is the motita binary and authDir the directory of the logins. realHome is
// the user's real home; its .gitconfig, when there is one, is passed as the
// global configuration.
//
// With both exe and realHome, motita is the only helper of the command and passes on to
// the user's own the questions it has no login for. Left in the list they would run with
// the wrong HOME: they find no login there, and git-credential-store would write the one
// that worked into it, where every later command of the agent could read it.
func GitEnv(exe, authDir, realHome string) []string {
	var env []string
	if authDir != "" {
		env = append(env, "MOTITA_AUTH_DIR="+authDir)
	}
	env = append(env, "GIT_TERMINAL_PROMPT=0", noSSHPrompt)
	if realHome != "" {
		if cfg := filepath.Join(realHome, ".gitconfig"); fileExists(cfg) {
			env = append(env, "GIT_CONFIG_GLOBAL="+cfg)
		} else if xdg := filepath.Join(realHome, ".config", "git", "config"); fileExists(xdg) {
			env = append(env, "GIT_CONFIG_GLOBAL="+xdg)
		} else {
			// No global git configuration: git runs with none.
		}
	}
	if exe == "" {
		return env
	}
	helpers := []string{"!" + shellQuote(exe) + " " + HelperCommand}
	if realHome != "" {
		helpers = append([]string{""}, helpers...) // an empty helper forgets the ones before it
		env = append(env, carryMachine(realHome)...)
		env = append(env, "GIT_SSH_COMMAND="+shellQuote(exe)+" "+SSHCommand)
		// The keys of an SSH remote, when they are in an agent. ssh finds the files by itself.
		if sock := os.Getenv("SSH_AUTH_SOCK"); sock != "" {
			env = append(env, "SSH_AUTH_SOCK="+sock)
		}
	}
	env = append(env, "GIT_CONFIG_COUNT="+strconv.Itoa(len(helpers)))
	for i, h := range helpers {
		n := strconv.Itoa(i)
		env = append(env, "GIT_CONFIG_KEY_"+n+"=credential.helper", "GIT_CONFIG_VALUE_"+n+"="+h)
	}
	return env
}

// CloneEnv is GitEnv for a command motita runs itself (the clone of a new
// project): it inherits the process environment, so only what is missing is added.
func CloneEnv(exe, authDir string) []string {
	return append(os.Environ(), GitEnv(exe, authDir, "")...)
}

func fileExists(p string) bool {
	info, err := os.Stat(p)
	return err == nil && !info.IsDir()
}

// shellQuote wraps a path for the `!` form of credential.helper, which git hands
// to a shell.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
