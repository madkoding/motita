package policy

import (
	"path/filepath"
	"testing"
)

// TestPythonModulesAreJudgedAsWhatTheyRun: `python3 -m pytest` is pytest and runs, `python3 -m pip
// install` is pip and is asked about, a standard module that works on the workspace runs, and a
// module nobody listed (http.server opens a port) is asked about as before.
func TestPythonModulesAreJudgedAsWhatTheyRun(t *testing.T) {
	dir := t.TempDir()
	m := Mode{Enforce: true}
	for line, rule := range map[string]string{
		"python3 -m pytest":                 "local-tool",
		"python3 -u -m pytest -q tests/":    "local-tool",
		"python -m unittest":                "local-tool",
		"python3 -m venv .venv":             "local-tool",
		"python3 -m pip list":               "reader",
		"python3 -m json.tool data.json":    "reader",
		"python3 -m mypy src":               "local-tool",
		"python3 -m compileall -q src":      "local-tool",
		"python3 -m coverage run -m pytest": "local-tool",
	} {
		if d := m.DecideLine(line, dir); d.Verdict != Allow || d.Rule != rule {
			t.Errorf("%q = %s/%s (%s), want allow/%s", line, d.Verdict, d.Rule, d.Reason, rule)
		}
	}
	for line, rule := range map[string]string{
		"python3 -m pip install requests": categoryExternalEffect,
		"python3 -m venv /tmp/elsewhere":  "script-outside-workspace",
		"python3 -m http.server":          "writer-unclassified",
		"python3 -X dev -m pytest":        "writer-unclassified",
		"python3 -m":                      "writer-unclassified",
	} {
		if d := m.DecideLine(line, dir); d.Verdict != Ask || d.Rule != rule {
			t.Errorf("%q = %s/%s (%s), want ask/%s", line, d.Verdict, d.Rule, d.Reason, rule)
		}
	}
	if d := (Mode{Enforce: true, Unconfined: true}).DecideLine("python3 -m json.tool a.json", dir); d.Verdict != Allow {
		t.Errorf("a pretty-printed read must not need a sandbox: %s (%s)", d.Verdict, d.Reason)
	}
}

// TestInlinePythonThatOnlyComputesRuns: code that computes, reads its input or reads a file of the
// workspace by name runs; code that imports anything else, writes, reaches Python's ways round
// (dunders, getattr, sys.modules) or names a path outside is asked about as before.
func TestInlinePythonThatOnlyComputesRuns(t *testing.T) {
	dir := t.TempDir()
	for _, m := range []Mode{{Enforce: true}, {Enforce: true, Unconfined: true}} {
		for _, code := range []string{
			`print(1+1)`,
			`import json, sys; print(json.load(sys.stdin)["name"])`,
			`import json as j
print(j.dumps({"a": 1}, indent=2))`,
			`from collections import Counter; print(Counter("abca"))`,
			`print(open("package.json").read())`,
			`import json; print(json.load(open('data/a.json', 'r', encoding='utf-8'))["v"])`,
			`import sys; print(sys.version_info, sys.platform)`,
			`print("\n".join(["a", "b"]))`,
		} {
			if d := m.Decide("python3", []string{"-c", code}, dir); d.Verdict != Allow || d.Rule != "inline-read" {
				t.Errorf("unconfined=%v %q = %s/%s (%s), want allow/inline-read", m.Unconfined, code, d.Verdict, d.Rule, d.Reason)
			}
		}
	}
	m := Mode{Enforce: true}
	for _, code := range []string{
		``, `  `,
		`import shutil; shutil.rmtree("/")`,
		`import os; os.system("ls")`,
		`import requests; requests.get("https://x")`,
		`if 1: import zipfile`,
		`import json, tempfile`,
		`from os import system`,
		`from sys import modules`,
		`from tarfile import open`,
		`import sys; sys.modules["os"]`,
		`import sys; sys.remote_exec(1, "x")`,
		`().__class__.__bases__`,
		`getattr(print, "x")`,
		`eval("1")`,
		`import random; random._os`,
		`open("out.txt", "w").write("x")`,
		`open(name)`,
		`print(open("` + filepath.Join(filepath.Dir(dir), "other.txt") + `").read())`,
		`print(open("../x").read())`,
		`print(open(".ssh/id_rsa").read())`,
		`print("import")`,
	} {
		if d := m.Decide("python3", []string{"-c", code}, dir); d.Verdict == Allow {
			t.Errorf("%q = %s/%s (%s), want a question", code, d.Verdict, d.Rule, d.Reason)
		}
	}
	if d := m.Decide("python3", []string{"-c", "print(1)", "/etc/passwd"}, dir); d.Verdict == Allow {
		t.Errorf("an argument outside the workspace must be asked about: %s", d.Reason)
	}
	if d := m.Decide("python3", []string{"-W", "error", "-c", "print(1)"}, dir); d.Verdict == Allow {
		t.Errorf("an option this rule does not read must leave the line to the rules after it: %s", d.Reason)
	}
}

// TestAVersionQueryIsARead: a tool asked only what it is runs, also where nothing confines it.
func TestAVersionQueryIsARead(t *testing.T) {
	dir := t.TempDir()
	m := Mode{Enforce: true, Unconfined: true}
	for _, line := range []string{"python3 --version", "python3 -V", "node --version", "java -version",
		"cargo --version", "go version", "npm -h", "pytest --help"} {
		if d := m.DecideLine(line, dir); d.Verdict != Allow || d.Rule != "reader" {
			t.Errorf("%q = %s/%s (%s), want allow/reader", line, d.Verdict, d.Rule, d.Reason)
		}
	}
	for _, line := range []string{"python3 -v", "node --version extra", "cargo version", "unknowntool --version"} {
		if d := m.DecideLine(line, dir); d.Verdict == Allow && d.Rule == "reader" {
			t.Errorf("%q must not be read as a version query (%s)", line, d.Reason)
		}
	}
}

// TestPnpmLocalVerbsAreLocal: pnpm's test, run and listing verbs are local work, as npm's are; its
// installs and publishing still reach outside.
func TestPnpmLocalVerbsAreLocal(t *testing.T) {
	dir := t.TempDir()
	m := Mode{Enforce: true}
	for _, line := range []string{"pnpm test", "pnpm run build", "pnpm ls", "pnpm why react"} {
		if d := m.DecideLine(line, dir); d.Verdict != Allow {
			t.Errorf("%q = %s/%s (%s), want allow", line, d.Verdict, d.Rule, d.Reason)
		}
	}
	for _, line := range []string{"pnpm add lodash", "pnpm publish", "pnpm dlx cowsay"} {
		if d := m.DecideLine(line, dir); d.Verdict != Ask || d.Rule != categoryExternalEffect {
			t.Errorf("%q = %s/%s (%s), want ask/%s", line, d.Verdict, d.Rule, d.Reason, categoryExternalEffect)
		}
	}
}
