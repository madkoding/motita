package gitx

import (
	"context"
	"slices"
	"strings"
)

// accessKeys are the config variables that say how git signs in to a remote. Their values are
// commands, so a repository's own are disarmed like every other command (see neutralize), but an
// empty value does more than that here: an empty core.sshCommand makes every SSH remote fail
// ("cannot run : No such file or directory") and an empty credential.helper forgets the helpers of
// the person's own configuration too. accessOverrides puts the right ones back.
const accessKeys = `^(core\.sshcommand|credential\.(.*\.)?helper)$`

func isAccessKey(name string) bool {
	lower := strings.ToLower(name)
	return lower == "core.sshcommand" || strings.HasPrefix(lower, "credential.") && strings.HasSuffix(lower, ".helper")
}

// accessSetting is one of accessKeys with the scope it was read from.
type accessSetting struct {
	name, value string
	trusted     bool // from the machine owner's configuration, not the repository's
}

// accessOverrides are the -c options that follow the ones that disarm the repository's accessKeys:
// the person's own settings again, and the repository's when they run nothing but ssh with a key or
// one of the helpers installed with git (see plainSSH and plainHelper), which is how a folder is set
// up to use an account of its own. names are the repository's variables; without an access key among
// them nothing was disarmed and there is nothing to put back.
func accessOverrides(ctx context.Context, dir string, names []string) []string {
	if !slices.ContainsFunc(names, isAccessKey) {
		return nil
	}
	ssh := "ssh"
	var over []string
	for _, s := range accessSettings(ctx, dir) {
		switch {
		case strings.ToLower(s.name) == "core.sshcommand":
			if s.trusted && s.value != "" || plainSSH(s.value) {
				ssh = s.value
			}
		case strings.Contains(s.name, "="):
			// It cannot be written as a -c option: git splits it at the first "=".
		case s.trusted || s.value == "" || plainHelper(s.value):
			over = append(over, "-c", s.name+"="+s.value)
		}
	}
	if slices.ContainsFunc(names, func(n string) bool { return strings.EqualFold(n, "core.sshcommand") }) {
		over = append(over, "-c", "core.sshCommand="+ssh)
	}
	return over
}

// accessSettings reads accessKeys in the order git applies them. A git that cannot say the scope of
// each (older than 2.26) gives none: the repository's stay disarmed and ssh is plain ssh.
func accessSettings(ctx context.Context, dir string) []accessSetting {
	c, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	args := append([]string{"-C", dir}, hardening...)
	out, err := execCommand(c, "git", append(args, "config", "--show-scope", "-z", "--get-regexp", accessKeys)...)
	if err != nil {
		return nil
	}
	fields := strings.Split(string(out), "\x00")
	var found []accessSetting
	for i := 0; i+1 < len(fields); i += 2 {
		name, value, _ := strings.Cut(fields[i+1], "\n")
		found = append(found, accessSetting{name: name, value: value,
			trusted: fields[i] != "local" && fields[i] != "worktree"})
	}
	return found
}

// plainHelpers are the credential helpers that come with git or are installed beside it. Named bare
// they are programs of the machine; with an argument, or as a path or a shell line, the repository
// would be choosing what runs or where the login is written.
var plainHelpers = []string{"cache", "store", "osxkeychain", "libsecret", "wincred", "manager", "manager-core"}

func plainHelper(v string) bool { return slices.Contains(plainHelpers, v) }

// plainSSH reports whether v is ssh told which key, port or user to use and nothing else. git hands
// the value to a shell, so a character the shell acts on is refused, and so is every option of ssh
// that can run a program (ProxyCommand, a configuration file, a PKCS#11 library) or that stops it
// from checking the host.
func plainSSH(v string) bool {
	if strings.ContainsFunc(v, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune(" ~/._-=@+:", r))
	}) {
		return false
	}
	words := strings.Fields(v)
	if len(words) == 0 || words[0] != "ssh" {
		return false
	}
	for i := 1; i < len(words); i++ {
		switch words[i] {
		case "-4", "-6":
			continue
		case "-i", "-p", "-l":
			i++
			if i == len(words) || strings.HasPrefix(words[i], "-") {
				return false
			}
		case "-o":
			i++
			if i == len(words) || !plainSSHOption(words[i]) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func plainSSHOption(o string) bool {
	k, v, ok := strings.Cut(o, "=")
	switch strings.ToLower(k) {
	case "identitiesonly", "identityfile", "port", "user", "batchmode", "addkeystoagent":
		return ok && v != ""
	default:
		return false
	}
}
