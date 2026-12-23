package policy

import "testing"

func TestIsBuiltinNamesTheWordsTheShellRunsItself(t *testing.T) {
	if !IsBuiltin("cd") || !IsBuiltin("echo") || IsBuiltin("git") {
		t.Error("cd and echo are builtins, git is a program")
	}
}

func TestCommandsShowsWhatAValueIs(t *testing.T) {
	if got := Commands("ls | cp a $D"); len(got) != 2 || got[1][2] != "${D}" {
		t.Errorf("Commands = %q", got)
	}
}
