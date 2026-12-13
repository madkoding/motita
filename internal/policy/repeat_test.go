package policy

import "testing"

// TestOnlyLocalQuestionsAreRepeatable: a yes to a build run on an unconfined platform answers the
// same line again; a yes to a push, a download or an unknown program does not.
func TestOnlyLocalQuestionsAreRepeatable(t *testing.T) {
	for _, r := range []string{"unconfined-run", "unconfined-read", "shell", "writer-unclassified"} {
		if !Repeatable(r) {
			t.Errorf("%s must be repeatable", r)
		}
	}
	for _, r := range []string{categoryExternalEffect, "unclassified", "write-outside-workspace", "leaves-workspace",
		"environment-runs-code", "tool-missing", "mandatory", ""} {
		if Repeatable(r) {
			t.Errorf("%s must be asked every time", r)
		}
	}
}
