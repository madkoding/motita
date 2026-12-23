package policy

import "testing"

func TestIsBuiltinNamesTheWordsTheShellRunsItself(t *testing.T) {
	if !IsBuiltin("cd") || !IsBuiltin("echo") || IsBuiltin("git") {
		t.Error("cd and echo are builtins, git is a program")
	}
}
