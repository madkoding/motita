package approvals

import (
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/madkoding/motita/internal/policy"
	"github.com/madkoding/motita/internal/shellread"
)

// The rules of the questions that are not about a command line. They are the agent's (agent.MCPRule and
// the others), spelled here because the agent imports the policy and not the other way round.
const (
	mcpRule       = "mcp"
	mcpElicitRule = "mcp-elicit"
	boxRule       = "box-up"
	desktopRule   = "desktop"
)

// strictest is the mode a line is read in to find what a yes to it has to cover. Nothing is confined in
// it, so the project's own code counts as a part of its own: a line the person allowed runs with more
// reach than one the policy lets through, and a yes to `git push` is not a yes to that for whatever
// script stands beside it.
var strictest = policy.Mode{Enforce: true, Unconfined: true, AskFetch: true}

// KeysOf reads what "always allow" has to cover for a line asked about under rule in the workspace dir,
// or false when no yes may cover it.
//
// A line is asked about as a whole, but a person who said "always" to `git add . && git push` meant
// "git push without asking", not "lines that start with git add", and never "whatever stands beside a
// git push". So every part of the line answers for itself, those inside a `$( )`, a loop or a function
// too: a part the policy lets through needs nothing, and any other part needs a key of its own, under
// the rule it is asked about by. A part no key can describe (see shapeOf) leaves the whole line without
// any, and it is asked about each time.
func KeysOf(rule, command, dir string) ([]Key, bool) {
	switch rule {
	case "", mcpElicitRule, "shell-line", policy.GitInternalsRule, policy.SecretsRule:
		// A question of a server is new each time, a line another shell reads cannot be taken apart, and
		// what git is told to run and the person's keys are worth reading every time.
		return nil, false
	case mcpRule:
		return mcpKeys(command)
	case boxRule, desktopRule:
		step, _, _ := strings.Cut(command, " ")
		return []Key{{rule, step}}, step != ""
	}
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs // the folder the agent compares against, when it is written relative to this process
	}
	parts, readable := strictest.Parts(command, dir)
	if _, floor := policy.MandatoryInLine(command, dir); floor || !readable {
		return nil, false
	}
	var keys []Key
	left := false
	for _, p := range parts {
		if p.Decision.Verdict == policy.Allow && (!left || p.Decision.Rule == "reader" || changesNothing[p.Decision.Rule]) {
			continue
		}
		program, ok := shapeOf(p.Words)
		if !ok || p.Decision.Verdict == policy.Deny || p.Decision.Rule == policy.GitInternalsRule ||
			p.Decision.Rule == policy.SecretsRule {
			return nil, false
		}
		k := Key{p.Decision.Rule, program}
		if k.Rule == "leaves-workspace" {
			left = true
		} else if p.Decision.Verdict == policy.Allow ||
			left && k.Rule == "write-outside-workspace" && !slices.ContainsFunc(p.Words[1:], goesElsewhere) {
			// Past a `cd` out of the workspace, a path that reads as inside it is not. The yes was to
			// this in that folder, and not in any other.
			k.Rule = "leaves-workspace"
		}
		if rule == "tool-missing" && k.Rule == "unclassified" {
			k.Rule = rule // the question was whether to install it
		}
		if !slices.Contains(keys, k) {
			keys = append(keys, k)
		}
	}
	return keys, len(keys) > 0
}

// goesElsewhere says a word may be a path that is not under the folder the line is in.
func goesElsewhere(w string) bool {
	return filepath.IsAbs(w) || strings.HasPrefix(w, "~") || strings.Contains(w, "..") || unseen(w)
}

// changesNothing are the rules whose Allow holds wherever the line is.
var changesNothing = map[string]bool{"shell-state": true, "assignment": true, "export": true, "function": true,
	"line-redirect-input": true, "line-redirect-devnull": true}

// mcpKeys is the key of a call to a tool of an MCP server, `mcp_call SERVER TOOL {arguments}`: the
// server and the tool, and nothing of the arguments.
func mcpKeys(line string) ([]Key, bool) {
	fields := strings.Fields(line)
	if len(fields) < 3 {
		return nil, false
	}
	return []Key{{mcpRule, strings.Join(fields[:3], " ")}}, true
}

// opaquePrograms run whatever they are handed: a shell or an interpreter runs the script or the
// code of its argument, a wrapper runs another command. The shape of such a line is only the
// program, so "always allow `python3 build.py`" would allow every later `python3` line, and
// `sudo` or `env` every command behind them. They are asked about each time.
var opaquePrograms = map[string]bool{
	"sh": true, "bash": true, "zsh": true, "dash": true, "ksh": true, "fish": true, "csh": true, "tcsh": true,
	"ash": true, "pwsh": true, "powershell": true, "cmd": true,
	"node": true, "ruby": true, "perl": true, "php": true, "deno": true, "ts-node": true, "tsx": true,
	"lua": true, "tclsh": true, "osascript": true, "java": true, "jshell": true, "gdb": true, "vim": true, "vi": true,
	"nvim": true, "emacs": true, "ed": true, "ex": true,
	"sudo": true, "doas": true, "su": true, "env": true, "nohup": true, "command": true, "nice": true,
	"ionice": true, "time": true, "stdbuf": true, "setsid": true, "exec": true, "eval": true,
	"builtin": true, "busybox": true, "xargs": true, "ssh": true, "watch": true, "timeout": true,
	"flock": true, "parallel": true, "chroot": true, "unshare": true, "nsenter": true, "setpriv": true,
	"runuser": true, "taskset": true, "chrt": true, "strace": true, "ltrace": true, "script": true, "expect": true,
	"screen": true, "tmux": true, "systemd-run": true, "at": true, "batch": true, "crontab": true, "entr": true,
	// They read a program out of their arguments, or run one their options name.
	"awk": true, "gawk": true, "mawk": true, "nawk": true, "sed": true, "gsed": true, "find": true, "fd": true,
	"tar": true, "zip": true, "rsync": true, "scp": true, "sftp": true, "less": true, "man": true, "split": true,
	"sort": true, "rg": true, "ag": true,
	// They fetch a package by its name and run it.
	"npx": true, "bunx": true, "uvx": true, "pnpx": true, "dlx": true,
	// They change what the words after them mean, so a key for them would be one for the rest of the line.
	"source": true, ".": true, "trap": true, "alias": true, "unalias": true, "export": true, "declare": true,
	"typeset": true, "local": true, "readonly": true, "hash": true, "enable": true, "shopt": true, "set": true,
	"mapfile": true, "readarray": true, "bind": true, "complete": true, "fc": true, "history": true,
	// Of a tool with subcommands, the ones that run a command, an image or a package of the caller's
	// choosing, or that change what the others run. The rest are kept by their name (withSubcommands).
	"docker exec": true, "docker run": true, "docker compose": true, "podman exec": true, "podman run": true,
	"kubectl exec": true, "kubectl run": true, "docker-compose exec": true, "docker-compose run": true,
	"npm exec": true, "npm x": true, "npm init": true, "npm create": true, "npm config": true, "npm set": true,
	"pnpm exec": true, "pnpm dlx": true, "pnpm create": true, "yarn exec": true, "yarn dlx": true, "yarn create": true,
	"bun x": true, "bun exec": true, "go run": true, "go generate": true, "go tool": true, "go env": true,
	"uv run": true, "uv tool": true, "poetry run": true, "pipx run": true, "bundle exec": true,
	"composer exec": true, "gem exec": true, "cargo install": true, "dotnet tool": true, "dotnet exec": true,
	"git config": true, "git submodule": true, "git bisect": true, "git filter-branch": true,
	"git difftool": true, "git mergetool": true, "git daemon": true, "git send-email": true, "git init": true,
}

// setsCode are the options that hand a git command a program to run, or rewrite what it asks about.
var setsCode = []string{"--exec", "--receive-pack", "--upload-pack", "--config", "--template", "--ext-diff",
	"--textconv", "--output"}

// withSubcommands are the programs whose second word names what they do (git push, npm install,
// go test). For any other program a lowercase second word is an operand (`cp report /tmp/x`,
// `mkdir out`), and keeping it in the shape made "always allow" cover that one file only: the
// next `cp` of another name was asked about again.
var withSubcommands = map[string]bool{
	"git": true, "gh": true, "npm": true, "yarn": true, "pnpm": true, "bun": true, "go": true,
	"cargo": true, "rustup": true, "docker": true, "docker-compose": true, "podman": true,
	"kubectl": true, "helm": true, "terraform": true, "pip": true, "pip3": true, "pipx": true,
	"uv": true, "poetry": true, "apt": true, "apt-get": true, "brew": true, "systemctl": true,
	"dotnet": true, "gradle": true, "mvn": true, "composer": true, "gem": true, "bundle": true,
	"flatpak": true, "snap": true, "winget": true, "choco": true,
}

// systemPrograms are the paths of a program in the directories the system installs its own into
// (`/usr/bin/go`), which is the same program as its base name on any machine a person set up.
var systemPrograms = regexp.MustCompile(`^(/usr(/local)?|/opt/homebrew)?/s?bin/[^/]+$`)

// shapeOf is what "always allow" remembers of one command: its program, with the subcommand when it
// has one and with the options and the address that make it another decision (`git push --force`, `curl
// https://host`). It is false for a command whose shape would hide what it does:
//
//   - the program runs whatever it is handed (opaquePrograms);
//   - it is named by a path outside the system's own directories (`./tools/git push`): the shape keeps
//     only the base name, so remembering it would cover the real `git push` and any file called git the
//     repository ships;
//   - a global option comes before the subcommand (`git -c core.sshCommand=x fetch`, `docker
//     --log-level info run`): the options of such a tool change what the subcommand does, and the
//     shape would be the bare program;
//   - a word that could be one of those options or addresses is a value nobody can see.
func shapeOf(words []string) (string, bool) {
	if len(words) == 0 || unseen(words[0]) {
		return "", false
	}
	program := filepath.Base(strings.ReplaceAll(words[0], `\`, "/"))
	name := strings.TrimSuffix(strings.ToLower(program), ".exe")
	if strings.ContainsAny(words[0], `/\`) && !systemPrograms.MatchString(words[0]) ||
		opaquePrograms[name] || strings.HasPrefix(name, "python") {
		return "", false
	}
	rest := words[1:]
	switch {
	case name == "cd" || name == "pushd":
		// One folder outside the workspace is not another.
		return strings.Join(words, " "), !slices.ContainsFunc(rest, unseen)
	case name == "curl" || name == "wget":
		return withOrigins(program, rest)
	case !withSubcommands[name] || len(rest) == 0:
		return program, true
	case strings.HasPrefix(rest[0], "-") || unseen(rest[0]):
		return "", false
	case !isSubcommand(rest[0]):
		return program, true
	}
	verb := name + " " + rest[0]
	program += " " + rest[0]
	rest = rest[1:]
	switch {
	case opaquePrograms[verb]:
		return "", false
	case (verb == "npm run" || verb == "pnpm run" || verb == "yarn run" || verb == "bun run") && len(rest) > 0:
		return program + " " + rest[0], !strings.HasPrefix(rest[0], "-") && !unseen(rest[0])
	case name == "git":
		return gitShape(program, rest)
	}
	return program, true
}

// unseen says a word holds a value nobody can see before the line runs.
func unseen(w string) bool { return strings.Contains(w, shellread.Dynamic) }

// isSubcommand says a second word names what the program does (git push, npm install, go test)
// rather than an option, a path or a value.
func isSubcommand(w string) bool {
	for _, r := range w {
		if (r < 'a' || r > 'z') && r != '-' && r != ':' {
			return false
		}
	}
	return true
}

// remoteAddress is a repository written out: a URL, `user@host:path`, `host:path` or a path. A name git
// has a remote for is none of them.
var remoteAddress = regexp.MustCompile(`^(?:[A-Za-z][A-Za-z0-9+.-]*://|[^:/@]+@[^:/]+:|/|\.\.?(?:/|$)|~)`)

// gitShape adds to a git command what makes it another decision: rewriting or deleting what the remote
// has, and an address that is not one of the project's remotes.
func gitShape(program string, args []string) (string, bool) {
	marks := map[string]bool{}
	push := program == "git push"
	network := push || program == "git fetch" || program == "git pull" || program == "git clone" ||
		program == "git remote" || program == "git ls-remote" || program == "git archive"
	for i, a := range args {
		option, value, _ := strings.Cut(a, "=")
		switch {
		case strings.Contains(a, "::") || slices.ContainsFunc(setsCode, func(o string) bool {
			return len(option) > 4 && strings.HasPrefix(o, option)
		}), program == "git rebase" && strings.HasPrefix(a, "-x"):
			return "", false
		case strings.HasPrefix(a, shellread.Dynamic) && (push || network && i == 0):
			return "", false // it may be any of the options below, or an address
		case network && remoteAddress.MatchString(a):
			marks[a] = true
		case network && option == "--repo":
			marks[value] = true
		case !push:
			// Only a push changes what others have.
		case strings.HasPrefix(a, "+"), a != "-" && len(a) > 1 && a[0] == '-' && a[1] != '-' && strings.Contains(a, "f"),
			len(option) > 3 && strings.HasPrefix("--force", option):
			marks["--force"] = true
		case strings.HasPrefix(a, ":"), len(a) > 1 && a[0] == '-' && a[1] != '-' && strings.Contains(a, "d"),
			len(option) > 3 && strings.HasPrefix("--delete", option), option == "--prune":
			marks["--delete"] = true
		case len(option) > 3 && strings.HasPrefix("--mirror", option):
			marks["--mirror"] = true
		}
	}
	found := make([]string, 0, len(marks))
	for mark := range marks {
		found = append(found, mark)
	}
	slices.Sort(found)
	return strings.Join(append([]string{program}, found...), " "), true
}

// downloadValued are the options of curl and wget whose value is neither an address nor a file of them.
var downloadValued = regexp.MustCompile(`^(?:-[A-Za-z]*[oHdXuAbceFmTwOPQUt]|--(?:output|header|data[a-z-]*|json|` +
	`request|user|user-agent|cookie|cookie-jar|referer|form|max-time|` +
	`connect-timeout|retry|write-out|upload-file|post-data|timeout|tries))$`)

// downloadElsewhere are the options that send a download through another server, or that take its
// addresses from a file.
var downloadElsewhere = regexp.MustCompile(`^(?:-[A-Za-z]*[xK]|-i|-e|--(?:config|proxy|` +
	`preproxy|socks|resolve|connect-to|input-file|execute|doh-url))`)

// withOrigins is the shape of a download: the program and the servers it talks to, or false when one
// of them cannot be read.
func withOrigins(program string, args []string) (string, bool) {
	var origins []string
	for i, a := range args {
		if downloadElsewhere.MatchString(a) || strings.HasPrefix(a, shellread.Dynamic) {
			return "", false
		}
		if strings.HasPrefix(a, "-") || i > 0 && downloadValued.MatchString(args[i-1]) {
			continue
		}
		u, err := url.Parse(a)
		if err != nil || u.Host == "" || unseen(u.Host) {
			return "", false
		}
		if origin := u.Scheme + "://" + u.Host; !slices.Contains(origins, origin) {
			origins = append(origins, origin)
		}
	}
	slices.Sort(origins)
	return strings.Join(append([]string{program}, origins...), " "), len(origins) > 0
}
