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

// TestARunIsRememberedByToolAndVerb: a yes to `cargo test` answers `cargo test -p core`; it does not
// answer another verb, another script, a path outside, a line that is not plain words, or any rule
// but an unconfined run.
func TestARunIsRememberedByToolAndVerb(t *testing.T) {
	same := map[string]string{
		"cargo test":                  "cargo test -p core",
		"npm run build":               "npm run build -- --mode dev",
		"python3 -m pytest":           "python3 -m pytest -k login tests/test_api.py",
		"go test ./...":               "go test ./internal/x",
		"go run ./cmd/server":         "go run ./cmd/server --port 9",
		"python3 app.py":              "python3 app.py --port 8001",
		"make test":                   "make test V=1",
		"cargo test parser::tests":    "cargo test",
		"uv run pytest":               "uv run pytest -x",
		"node scripts/gen.js --out w": "node scripts/gen.js",
	}
	for a, b := range same {
		if RepeatKey("unconfined-run", a) != RepeatKey("unconfined-run", b) {
			t.Errorf("a yes to %q must answer %q", a, b)
		}
	}
	differ := map[string]string{
		"cargo test":          "cargo run",
		"npm run build":       "npm run deploy",
		"go run ./cmd/server": "go run ./cmd/other",
		"python3 app.py":      "python3 other.py",
		"python3 -m pytest":   "python3 -m mypy",
		"make":                "make clean",
	}
	for a, b := range differ {
		if RepeatKey("unconfined-run", a) == RepeatKey("unconfined-run", b) {
			t.Errorf("a yes to %q must not answer %q", a, b)
		}
	}
	for _, line := range []string{
		"cargo run -- /etc/passwd", "cargo run -- ../secret", "python3 app.py C:x", "cargo test; rm x",
		"FOO=1 cargo test", "npm --prefix web test", "npm run", "npm run --silent", "curl x y", "cargo",
		"python3 -m", "cargo run -- ~/.ssh/id_rsa",
	} {
		if got := RepeatKey("unconfined-run", line); got != "unconfined-run\x00"+line {
			t.Errorf("%q must be remembered as written, got %q", line, got)
		}
	}
	if RepeatKey("shell", "cargo test -p x") == RepeatKey("shell", "cargo test") {
		t.Error("only an unconfined run is remembered by its tool and verb")
	}
}
