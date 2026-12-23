package policy

import (
	"os"
	"path/filepath"
	"testing"
)

// verdictsOf checks the verdict of every line in a workspace that holds a repository and a folder.
func verdictsOf(t *testing.T, m Mode, want Verdict, lines ...string) {
	t.Helper()
	dir := t.TempDir()
	for _, d := range []string{"sub", filepath.Join(".git", "hooks")} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, line := range lines {
		if d := m.DecideLine(line, dir); d.Verdict != want {
			t.Errorf("%q = %s/%s (%s), want %s", line, d.Verdict, d.Rule, d.Reason, want)
		}
	}
}

// Lines of everyday work are silent when all they do is what a silent command does already.
func TestEverydayLinesAreSilent(t *testing.T) {
	verdictsOf(t, Mode{Enforce: true}, Allow,
		"mktemp", "mktemp -d", "mktemp -dq", "mktemp sub/x.XXXX", `T=$(mktemp -d) && tar xzf x.tgz -C "$T" && ls "$T"`,
		"tar tf x.tar", "tar -tvzf x.tgz", "tar xzf x.tgz --strip-components=1 -C sub", "tar xf x.tar a/b c",
		"unzip -l x.zip", "unzip -p x.zip a.txt", "unzip -qo x.zip -d sub", "cd sub && unzip x.zip",
		`find . -name '*.go' -exec grep -n "a b" {} + -print`, `find . -exec file {} \; -exec wc -l {} \;`,
		"go tool cover -func=c.out", "go tool cover -func c.out",
		"PYTHONPATH=. pytest", "PYTHONPATH=src:$PWD/sub pytest", "PYTHONPATH= pytest", "export PYTHONPATH=src && pytest",
		"GOFLAGS='-mod=mod -count=1' go test ./...", "GOFLAGS= go build", "export GOFLAGS=-tags=a,b",
		"git reset", "git reset -q", "git reset HEAD", "git reset HEAD -- f", "git reset -- f g", "git reset HEAD f --quiet",
		"git cherry-pick abc", "git revert --no-edit abc", "git apply --3way x.patch",
		"npm start", "pnpm build", "pnpm lint", "yarn build", "yarn lint", "git ls-files | xargs gofmt -l")
}

// One word more, and the same programs run something, write elsewhere or reach another machine.
func TestWhatIsNotEverydayIsStillAsked(t *testing.T) {
	verdictsOf(t, Mode{Enforce: true}, Ask,
		"mktemp ../x.XXXX", "mktemp -p .. x.XXXX", "mktemp a b", "mktemp .git/hooks/x.XXXX", `cd "$D" && mktemp x.XXXX`,
		"tar", "tar tf", "tar cf x.tar a", "tar xzf x.tgz -C ..", "tar xzf x.tgz -C .git/hooks", "tar xPf x.tar",
		"tar tf host:x.tar", "tar -xf x.tar --to-command=./a", "tar xf x.tar -C sub -C ..", "tar xf *.tar", "tar xtf x.tar",
		"tar xf x.tar -C", "TAR_OPTIONS=--to-command=./a tar xf x.tar", "../tar tf x.tar", `tar tf "$X"`,
		`tar xf x.tar -C "$D"`,
		"unzip", "unzip -: x.zip", "unzip x.zip -d ../y", "UNZIP=-: unzip x.zip",
		`find . -exec rm {} +`, `find . -exec awk {} \;`, `find . -exec grep x {}`, `find . -exec \;`, `find . -exec`,
		`find . -exec cat {} + -delete`, `find . -execdir cat {} +`, `find . -exec sh -c 'cat "$1"' _ {} \;`,
		"go tool cover -html=c.out", "go tool cover -func=c.out -o x", "go tool pprof -func=x", "go tool cover",
		"PYTHONPATH=/tmp/x pytest", "PYTHONPATH=.. pytest", "PYTHONPATH=$X pytest", "PYTHONPATH=$TMPDIR/x pytest",
		"cd .. && PYTHONPATH=. pytest", "export PYTHONPATH=../x", "PYTHONPATH+=:. pytest", "PYTHONPATH=(../x) pytest",
		"GOFLAGS+=x go build", "PYTHONPATH=~/x pytest",
		"GOFLAGS=-toolexec=./a go build", "GOFLAGS='-mod=mod -exec=./a' go test", "GOFLAGS=-modfile=../x go build",
		"git reset HEAD~1", "git reset --hard", "git reset HEAD --hard", "git reset abc", "git -c a=b reset",
		"git reset --soft HEAD",
		"git apply --unsafe-paths x", "git apply --directory=.. x", "git apply --build-fake-ancestor=../x x",
		"npm publish", "pnpm add x", "yarn add x", "xargs gofmt -w", "xargs gofmt -l -w", "bash npmlike")
}

// A line that starts a server may ask it for something. On its own the request is a question: without
// approval it would only find a loopback of its own.
func TestALineMayAskTheServerItStarts(t *testing.T) {
	m := Mode{Enforce: true}
	for _, request := range []string{"localhost:3000", "-sS -m 5 -H 'Accept: x' http://127.0.0.1:80/a?b=1 http://[::1]/",
		"-s -o /dev/null -w '%{http_code}' https://localhost/x", "--silent --fail http://localhost"} {
		verdictsOf(t, m, Allow, "npm start & sleep 2; curl "+request)
		verdictsOf(t, m, Ask, "curl "+request)
	}
	for _, request := range []string{"", "-s", "-L localhost", "localhost https://example.com",
		"http://localhost@example.com/",
		"http://localhost.example.com", "-d a=1 localhost", "-X DELETE localhost/x", "-o x localhost", "-H @f localhost",
		"-w '%output{f}' localhost", "-x http://example.com localhost", "localhost -m", "http://localhost/$X"} {
		verdictsOf(t, m, Ask, "npm start & sleep 2; curl "+request)
	}
}

// Where nothing confines a command, an archive is not extracted and a module is not looked for in
// silence: a link may lead the first out, and the second is the project's code.
func TestEverydayLinesWithoutConfinement(t *testing.T) {
	m := Mode{Enforce: true, Unconfined: true}
	verdictsOf(t, m, Ask, "tar xzf x.tgz", "unzip x.zip", "PYTHONPATH=. python3 -c 'print(1)'", "tar tzf ../x.tgz")
	verdictsOf(t, m, Allow, "tar tzf x.tgz", "unzip -l x.zip", "mktemp", "sleep 1 & curl localhost:3000")
	m.TrustUnconfinedRuns = true
	verdictsOf(t, m, Allow, "PYTHONPATH=. pytest")
}

// A program named by its path is not the one of that name: where nothing confines it, it is code like
// any other script.
func TestAProgramNamedByItsPathIsCode(t *testing.T) {
	t.Setenv("PATH", "/usr/bin:/opt/tools")
	m := Mode{Enforce: true, Unconfined: true}
	verdictsOf(t, m, Ask, "./cat x", "sub/git status", "/opt/other/ls", "env ./cat x")
	verdictsOf(t, m, Allow, "/bin/cat x", "/opt/tools/ls", "cat x")
	verdictsOf(t, Mode{Enforce: true}, Allow, "./cat x")
}

// A name without a folder is a script of the workspace only when it is there: bash looks for it in the
// PATH too.
func TestAShellMayFindAScriptInThePath(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "check"), []byte("ls\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for line, want := range map[string]Verdict{"bash check": Allow, "bash other": Ask, "source other": Ask,
		"bash ./other": Allow, "bash other.sh": Allow} {
		if d := (Mode{Enforce: true}).DecideLine(line, dir); d.Verdict != want {
			t.Errorf("%q = %s/%s, want %s", line, d.Verdict, d.Rule, want)
		}
	}
}
