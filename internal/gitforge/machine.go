package gitforge

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/madkoding/motita/internal/oauth"
)

// The computer motita runs on usually has git set up already: a credential helper (the system's
// keychain, git-credential-store, Git Credential Manager), a `gh auth login`, SSH keys. Connecting a
// host in motita is for a computer that has none of that, or for using another account. This file is
// how the logins that are already there are found. They are read when they are needed and never
// stored by motita.

// machineEnvPrefix carries, into the environment of a command whose HOME is not the user's, what the
// credential helper needs to reach the user's own helpers: MOTITA_GIT_HOME is the real home and the
// others are machineVars under this prefix, so nothing else the command runs changes behaviour.
const machineEnvPrefix = "MOTITA_GIT_"

// machineVars are where the user's helpers keep or look for their logins: the desktop keyring and
// the configuration of git and gh when it is not under the home. The last two name the ssh their git
// uses (see RunSSH).
var machineVars = []string{"DBUS_SESSION_BUS_ADDRESS", "XDG_RUNTIME_DIR", "XDG_CONFIG_HOME", "GH_CONFIG_DIR",
	"GIT_SSH_COMMAND", "GIT_SSH"}

// machineTimeout bounds one question to the user's helpers. machineFresh is how long an answer is
// used before asking again: following a pull request opens the host's API every few seconds.
const (
	machineTimeout = 10 * time.Second
	machineFresh   = time.Minute
)

// runMachine runs one program with env and stdin and returns what it printed; a test replaces it.
var runMachine = func(ctx context.Context, env []string, stdin, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...) // #nosec G204 -- git or gh, with arguments built in this file.
	cmd.Env = env
	cmd.Stdin = strings.NewReader(stdin)
	cmd.WaitDelay = time.Second // a helper's daemon may keep the output open
	var out bytes.Buffer
	cmd.Stdout = &out
	err := cmd.Run()
	return out.String(), err
}

// Machine finds the logins this computer's own git has. It is safe for concurrent use.
type Machine struct {
	mu   sync.Mutex
	seen map[string]machineAnswer
	now  func() time.Time

	kinds   memory[Kind]             // what each server said it is (see Resolve)
	clients memory[oauth.HTTPClient] // the transport of each server's API (see clientFor)
}

type machineAnswer struct {
	at   time.Time
	cred oauth.Credential
}

// NewMachine is a Machine with nothing asked yet.
func NewMachine() *Machine { return &Machine{seen: map[string]machineAnswer{}, now: time.Now} }

// Login is the login this computer has for a host, or oauth.ErrNoCredential. It asks git's own
// credential helpers first and, for GitHub, the gh command line after them: with SSH remotes git
// keeps no password, and gh is where the token is.
//
// Only the user's and the system's configuration is consulted, never a repository's: what is asked
// here runs outside the sandbox, and a repository's configuration can name a program to run.
func (m *Machine) Login(ctx context.Context, svc Service) (oauth.Credential, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.seen[svc.Address()]
	if !ok || m.now().Sub(a.at) > machineFresh {
		a = machineAnswer{at: m.now(), cred: askMachine(ctx, svc)}
		if ctx.Err() == nil {
			m.seen[svc.Address()] = a
		}
	}
	if a.cred.AccessToken == "" {
		return oauth.Credential{}, oauth.ErrNoCredential
	}
	// The answer may have been asked for before the server was recognised (see Resolve).
	a.cred.Provider = credentialPrefix + svc.ID
	return a.cred, nil
}

func askMachine(ctx context.Context, svc Service) oauth.Credential {
	env := append(MachineEnv(os.Environ()), "GIT_DIR="+noRepository)
	user, pass := fillCredential(ctx, env, map[string]string{"protocol": svc.protocol(), "host": svc.Host})
	if pass == "" && (svc.Kind == KindGitHub || svc.Kind == KindGit) {
		c, cancel := context.WithTimeout(ctx, machineTimeout)
		defer cancel()
		if out, err := runMachine(c, env, "", "gh", "auth", "token", "--hostname", svc.Host); err == nil {
			pass = strings.TrimSpace(out)
		}
	}
	if pass == "" {
		return oauth.Credential{}
	}
	return oauth.Credential{
		AccessToken: pass, Username: user, BaseURL: svc.Host,
		// Bitbucket takes an app password with the account it belongs to; what it calls
		// x-token-auth is an OAuth token.
		Basic: svc.Kind == KindBitbucket && user != "x-token-auth",
	}
}

// noRepository is a git directory that does not exist, so git reads no repository's configuration.
const noRepository = "/nonexistent/motita-no-repository"

// fillCredential asks git for the login of a request, without ever prompting. Both answers are
// empty when git has none.
func fillCredential(ctx context.Context, env []string, req map[string]string) (user, pass string) {
	var in strings.Builder
	for _, k := range []string{"protocol", "host", "path", "username"} {
		if v := req[k]; v != "" {
			in.WriteString(k + "=" + v + "\n")
		}
	}
	in.WriteString("\n")
	c, cancel := context.WithTimeout(ctx, machineTimeout)
	defer cancel()
	out, err := runMachine(c, env, in.String(), "git", "credential", "fill")
	if err != nil {
		return "", ""
	}
	for _, line := range strings.Split(out, "\n") {
		switch k, v, _ := strings.Cut(strings.TrimSuffix(line, "\r"), "="); k {
		case "username":
			user = v
		case "password":
			pass = v
		default:
			// The request echoed back, or an attribute motita has no use for.
		}
	}
	return user, pass
}

// MachineEnv is the environment the user's own git and gh run with, made from env: the real home
// back in place when the command runs with another (see machineEnvPrefix), without the inline
// configuration that names motita as a helper, which would have it ask itself, and without any way
// to prompt.
func MachineEnv(env []string) []string {
	carried := map[string]string{}
	var out []string
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		switch {
		case strings.HasPrefix(k, machineEnvPrefix):
			if v != "" {
				carried[strings.TrimPrefix(k, machineEnvPrefix)] = v
			}
		case k == "GIT_CONFIG_COUNT", strings.HasPrefix(k, "GIT_CONFIG_KEY_"), strings.HasPrefix(k, "GIT_CONFIG_VALUE_"),
			k == "GIT_TERMINAL_PROMPT", k == "GIT_ASKPASS", k == "GCM_INTERACTIVE":
		default:
			out = append(out, kv)
		}
	}
	if home := carried["HOME"]; home != "" {
		// With the real home git finds both of the user's files by itself.
		out = slices.DeleteFunc(out, func(kv string) bool {
			k, _, _ := strings.Cut(kv, "=")
			return k == "HOME" || k == "GIT_CONFIG_GLOBAL" || slices.Contains(machineVars, k) ||
				k == "USERPROFILE" || k == "APPDATA" || k == "LOCALAPPDATA"
		})
		out = append(out, "HOME="+home)
		if goos == "windows" {
			out = append(out, "USERPROFILE="+home, "APPDATA="+filepath.Join(home, "AppData", "Roaming"),
				"LOCALAPPDATA="+filepath.Join(home, "AppData", "Local"))
		}
		for _, k := range machineVars {
			if v := carried[k]; v != "" {
				out = append(out, k+"="+v)
			}
		}
	}
	// An empty GIT_ASKPASS turns every askpass program off, SSH_ASKPASS and core.askPass included.
	return append(out, "GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=", "GCM_INTERACTIVE=never")
}

// goos is the system motita runs on; a test pretends to be another.
var goos = runtime.GOOS

// carryMachine is what a command with a HOME of its own needs for MachineEnv to work inside it.
func carryMachine(realHome string) []string {
	env := []string{machineEnvPrefix + "HOME=" + realHome}
	for _, k := range machineVars {
		if v := os.Getenv(k); v != "" {
			env = append(env, machineEnvPrefix+k+"="+v)
		}
	}
	return env
}

// MachineReady reports whether git works on this computer without motita's help, as far as can be
// told without asking anybody: a credential helper configured, a login of gh, SSH keys or an agent
// holding them, or a repository in dir that already has a remote.
func MachineReady(ctx context.Context, dir, home string) bool {
	if os.Getenv("SSH_AUTH_SOCK") != "" {
		return true
	}
	if home != "" {
		for _, pattern := range []string{
			filepath.Join(home, ".ssh", "id_*"), filepath.Join(home, ".ssh", "config"),
			filepath.Join(home, ".config", "gh", "hosts.yml"),
		} {
			if found, _ := filepath.Glob(pattern); len(found) > 0 {
				return true
			}
		}
	}
	c, cancel := context.WithTimeout(ctx, machineTimeout)
	defer cancel()
	// Reading the configuration runs nothing it names.
	out, err := runMachine(c, os.Environ(), "", "git", "-C", dir, "config", "--get-regexp",
		`^(credential\.(.*\.)?helper|remote\..*\.url)$`)
	return err == nil && strings.TrimSpace(out) != ""
}
