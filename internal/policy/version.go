package policy

import "fmt"

// versionFlags are the options with which a tool only says what it is and how to call it.
var versionFlags = map[string]bool{"--version": true, "-V": true, "-version": true, "--help": true, "-h": true}

// versionQueryDecision allows a known tool asked only for its version or its usage (`node
// --version`, `cargo --version`, `java -version`, `go version`): it prints and exits, and runs
// none of the project's code, so it is a read even where nothing confines what runs.
func versionQueryDecision(name string, args []string) (Decision, bool) {
	if !localTools[name] || len(args) != 1 {
		return Decision{}, false
	}
	if !versionFlags[args[0]] && !(name == "go" && args[0] == "version") {
		return Decision{}, false
	}
	return Decision{Allow, fmt.Sprintf("%s %s only prints what the tool is", name, args[0]), "reader", false}, true
}
