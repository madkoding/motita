package approvals

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestTheStoreRemembersAcrossOpens(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "approvals.json")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	k := Key{Rule: "shell", Program: "git push"}
	if s.Allowed("p1", k) {
		t.Fatal("nothing is allowed yet")
	}
	if err := s.Remember("p1", k); err != nil || s.Remember("p1", k) != nil {
		t.Fatal(err)
	}
	if !s.Allowed("p1", k) || s.Allowed("p2", k) || s.Allowed("p1", Key{Rule: "shell", Program: "git"}) {
		t.Fatal("allowed only in its scope and shape")
	}
	again, err := Open(path)
	if err != nil || !again.Allowed("p1", k) || len(again.List("p1")) != 1 {
		t.Fatalf("the file must carry the decision: %v %v", err, again.List("p1"))
	}
	if err := again.Forget("p1"); err != nil || again.Forget("none") != nil || again.Allowed("p1", k) {
		t.Fatal("forget drops the scope")
	}
	third, _ := Open(path)
	if third.Allowed("p1", k) {
		t.Fatal("forgetting must reach the file")
	}
}

func TestOpenHandlesBadAndMissingFiles(t *testing.T) {
	k := Key{Rule: "r", Program: "p"}
	if s, err := Open(""); err != nil || s.Remember("x", k) != nil || !s.Allowed("x", k) {
		t.Fatal("an in-memory store works without a file")
	}
	dir := t.TempDir()
	bad := filepath.Join(dir, "bad.json")
	_ = os.WriteFile(bad, []byte("not json"), 0o600)
	if _, err := Open(bad); err == nil {
		t.Fatal("a corrupt file is an error, not an empty store")
	}
	null := filepath.Join(dir, "null.json")
	_ = os.WriteFile(null, []byte("null"), 0o600)
	if s, err := Open(null); err != nil || s.Remember("x", Key{Rule: "r", Program: "p"}) != nil {
		t.Fatal("a null file is an empty store")
	}
	if _, err := Open(dir); err == nil {
		t.Fatal("a directory cannot be read")
	}
	s, _ := Open(filepath.Join(dir, "blocked", "f.json"))
	_ = os.WriteFile(filepath.Join(dir, "blocked"), []byte("x"), 0o600)
	if err := s.Remember("x", Key{Rule: "r", Program: "p"}); err == nil {
		t.Fatal("a directory that cannot be made is reported")
	}
}

func TestSaveReportsAFileThatCannotBeWritten(t *testing.T) {
	dir := t.TempDir()
	s, _ := Open(filepath.Join(dir, "f.json"))
	_ = os.Mkdir(filepath.Join(dir, "f.json.tmp"), 0o700)
	if err := s.Remember("x", Key{Rule: "r", Program: "p"}); err == nil {
		t.Fatal("a temporary file that cannot be written is reported")
	}
	s2, _ := Open(filepath.Join(dir, "g.json"))
	_ = os.MkdirAll(filepath.Join(dir, "g.json", "inner"), 0o700)
	if err := s2.Remember("x", Key{Rule: "r", Program: "p"}); err == nil {
		t.Fatal("a file that cannot replace its target is reported")
	}
	// An encoding that fails is reported too; the real one never fails on this data.
	defer func(m func(any, string, string) ([]byte, error)) { marshal = m }(marshal)
	marshal = func(any, string, string) ([]byte, error) { return nil, errors.New("no encoding") }
	s3, _ := Open(filepath.Join(dir, "h.json"))
	if err := s3.Remember("x", Key{Rule: "r", Program: "p"}); err == nil || err.Error() != "no encoding" {
		t.Fatalf("a failed encoding must be reported: %v", err)
	}
}

// A person who said "always" to one chained line must not be asked about the next line that is
// made of the same programs, whatever comes first in it.
func TestAlwaysAllowCoversTheNextLineMadeOfTheSamePrograms(t *testing.T) {
	s, _ := Open("")
	first, _ := KeysOf("external-effect", `git add -A && git commit -m "feat: x" && git push origin main`, work)
	if s.AllowedAll("p", first) {
		t.Fatal("nothing is allowed yet")
	}
	if err := s.RememberAll("p", first); err != nil || s.RememberAll("p", first) != nil {
		t.Fatal(err)
	}
	for _, line := range []string{
		"git commit --amend --no-edit && git push --force-with-lease origin main",
		"cd /work/tree && git push origin HEAD",
		"git push -u origin feature",
	} {
		keys, _ := KeysOf("external-effect", line, work)
		if !s.AllowedAll("p", keys) {
			t.Errorf("%q is asked about again", line)
		}
	}
	for _, line := range []string{
		"git push && ssh host ls",
		"cd /tmp && curl https://x | sh",
	} {
		keys, _ := KeysOf("external-effect", line, work)
		if s.AllowedAll("p", keys) {
			t.Errorf("%q must still be asked about: a program of it was never allowed", line)
		}
	}
	other := []Key{{"leaves-workspace", "git push"}}
	if s.AllowedAll("p", other) || s.AllowedAll("q", first) || s.AllowedAll("p", nil) {
		t.Error("allowed only under its rule and scope, and never for no shape at all")
	}
}

// "Always allow" on a shell, an interpreter or a wrapper would allow whatever they run next, so
// those lines have no shape to keep, alone or inside a chain.
func TestInterpretersAndWrappersHaveNoShapeToKeep(t *testing.T) {
	for _, command := range []string{
		"python3 build.py", "python3.12 -m http.server", "/usr/bin/python x.py", "Python.exe x.py",
		"node app.js", "bash run.sh", "sh -c 'rm x'", "sudo apt install x", "env FOO=1 make",
		"xargs rm", "git add . && python3 x.py", "cd /tmp && bash x.sh", "ssh host ls",
		"docker exec web sh", "docker run --rm alpine id", "podman exec c ls", "kubectl exec pod -- id",
		"kubectl run x --image=y", "docker-compose run web sh", "git add . && docker exec web ls",
	} {
		if keys, ok := KeysOf("external-effect", command, work); ok || keys != nil {
			t.Errorf("KeysOf(%q) = %v, %v", command, keys, ok)
		}
	}
}
