package policy

import "slices"

// remoteGit are git's subcommands that talk to another repository.
var remoteGit = map[string]bool{
	"clone": true, "fetch": true, "ls-remote": true, "pull": true, "push": true, "submodule": true,
}

// UsesRemote reports whether some command of a line talks to a git host: git with a remote, gh, or
// `motita forge`. None of them works without the network and the user's keys and logins, which a
// command only gets when it is approved.
func (m Mode) UsesRemote(line, dir string) bool {
	parts, _ := m.Parts(line, dir)
	return slices.ContainsFunc(parts, func(p Part) bool {
		if len(p.Words) < 2 {
			return false
		}
		switch args := p.Words[1:]; baseName(p.Words[0]) {
		case "git":
			sub, rest := gitSubcommand(args)
			return remoteGit[sub] || sub == "remote" && len(rest) > 0 && rest[0] == "update"
		case "gh":
			return true
		case "motita":
			return args[0] == "forge"
		default:
			return false
		}
	})
}
