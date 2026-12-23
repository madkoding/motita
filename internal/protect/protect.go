// Package protect knows the files that are worth more than the project they lie in, and keeps them.
//
// Two kinds. The secrets are the keys and logins of the person (Secret). The controls of git
// (GitControl) are the files that say what git runs: its hooks and its configuration. A command
// nobody approved runs confined, but what it leaves in one of those files runs later, with
// everything the person has, inside the next git they approve or type themselves.
//
// The policy, the sandbox and the file actions all ask here, so a path one of them guards is not
// open through another.
package protect

import (
	"slices"
	"strings"
)

// secretDirs are the names, wherever they are, that hold a person's keys and logins. They are named
// so a workspace that contains one (a home directory opened as the workspace) does not make its keys
// part of the work.
var secretDirs = map[string]bool{
	".ssh": true, ".gnupg": true, ".aws": true, ".azure": true, ".kube": true, ".docker": true,
	".git-credentials": true, ".netrc": true, "_netrc": true,
}

// configSecrets are the ones under `.config`: what git and gh keep there. The rest is settings.
var configSecrets = [][]string{{"git", "credentials"}, {"gh"}}

// motitaSecrets are the entries of motita's own home (`~/.motita`) that hold its logins and keys, and
// what the person allowed it for good. A project's `.motita` directory (its anchor, its skills) is the
// project's and stays readable.
var motitaSecrets = map[string]bool{"auth": true, "motita.env": true, "motita.secrets.env": true,
	"motita.yaml": true, "gateway.token": true, "push": true, "sessions": true, "approvals.json": true}

// Secret reports whether p passes through a place that holds keys or logins.
func Secret(p string) bool {
	parts := split(p)
	for i, part := range parts {
		if secretDirs[part] {
			return true
		}
		if part == ".motita" && i+1 < len(parts) && motitaSecrets[parts[i+1]] {
			return true
		}
		if part == ".config" && slices.ContainsFunc(configSecrets, func(secret []string) bool {
			return len(parts) > i+len(secret) && slices.Equal(parts[i+1:i+1+len(secret)], secret)
		}) {
			return true
		}
	}
	return false
}

// GitControl reports whether p is, or is inside, something that says what git runs: the `.git` entry
// itself, its hooks, its configuration, its info directory, and the same files of the submodules and
// worktrees it keeps.
func GitControl(p string) bool {
	parts := split(p)
	for i, part := range parts {
		if part != gitDir {
			continue
		}
		rest := parts[i+1:]
		if len(rest) == 0 || rest[0] == "modules" || controls(rest) {
			return true
		}
	}
	return false
}

const gitDir = ".git"

// controls reports whether the path parts, inside a git directory, name one of its controls.
func controls(parts []string) bool {
	switch parts[0] {
	case "hooks", "config", worktreeConfig, commonDir:
		return true
	case "info":
		return len(parts) == 1 || parts[1] != "refs"
	case "worktrees":
		return len(parts) == 3 && (parts[2] == worktreeConfig || parts[2] == commonDir)
	default:
		return false
	}
}

const (
	worktreeConfig = "config.worktree"
	commonDir      = "commondir"
)

// split is the names a path goes through, in lower case: macOS and Windows find `.GIT/Hooks` too.
func split(p string) []string {
	return strings.FieldsFunc(strings.ToLower(p), func(r rune) bool { return r == '/' || r == '\\' })
}
