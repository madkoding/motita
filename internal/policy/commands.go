package policy

import "github.com/madkoding/motita/internal/shellread"

// commandsOf are the words of every command of a script, those of its substitutions included, with
// the bodies of its heredocs.
func commandsOf(s *shellread.Script) (commands [][]string, bodies []string) {
	for _, c := range s.Commands {
		if words := texts(c.Words); c.Kind == shellread.Simple && len(words) > 0 {
			commands = append(commands, words)
		}
		for _, h := range c.Heredocs {
			bodies = append(bodies, h.Body)
		}
		for _, sub := range c.Subs {
			inner, docs := commandsOf(sub)
			commands, bodies = append(commands, inner...), append(bodies, docs...)
		}
	}
	return commands, bodies
}

// IsBuiltin says a word is run by the shell itself (cd, echo, export...) rather than being a
// program of its own, which is why saying yes to a line should not hang on it.
func IsBuiltin(word string) bool {
	return shellBuiltins[word]
}

// Commands are the words of each command of a line, in order, with a value nobody can see written as
// `${name}`.
func Commands(line string) [][]string {
	commands, _ := commandsOf(shellread.Read(line))
	for _, words := range commands {
		for i, w := range words {
			words[i] = asWritten.Replace(w)
		}
	}
	return commands
}
