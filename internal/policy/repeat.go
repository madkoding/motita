package policy

// repeatable are the rules whose question, answered yes for one exact line, need not be asked
// again for that same line in the same session: the line runs code of the project or reads where
// the sandbox would have hidden it, and running it again does nothing the first yes did not
// already allow. What reaches outside (a push, a download, a post), writes outside the workspace,
// or is a program nobody classified is asked every time: running it twice is a second effect.
var repeatable = map[string]bool{
	"unconfined-run": true, "unconfined-read": true, "shell": true, "writer-unclassified": true,
}

// Repeatable says a yes to a line asked about under rule may answer the same exact line again
// later in the session.
func Repeatable(rule string) bool { return repeatable[rule] }
