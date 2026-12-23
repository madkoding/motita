package approvals

import (
	"slices"
	"strings"
	"testing"

	"github.com/madkoding/motita/internal/policy"
	"github.com/madkoding/motita/internal/shellread"
)

const work = "/work/tree"

// shapes are the programs of the keys of a line, with the rule of each one that is not rule.
func shapes(rule, line string) []string {
	keys, _ := KeysOf(rule, line, work)
	var out []string
	for _, k := range keys {
		if k.Rule != rule {
			k.Program = k.Rule + ": " + k.Program
		}
		out = append(out, k.Program)
	}
	return out
}

func TestShapeOfACommand(t *testing.T) {
	for line, want := range map[string]string{
		"git push origin main":      "git push",
		"npm install --save x":      "npm install",
		"/usr/bin/go test ./...":    "go test",
		"rm -rf build":              "rm",
		"python3 ./setup.py":        "",
		"docker-compose up":         "docker-compose up",
		"cat a.txt":                 "cat",
		"cp report /tmp/x":          "cp",
		"mkdir out":                 "mkdir",
		"uv pip install x":          "uv pip",
		"git -C repo status":        "",
		"git -c a.b=x fetch":        "",
		"docker --log-level info x": "",
		"./tools/git push":          "",
		"tools/git push":            "",
		`C:\tools\git.exe push`:     "",
		"/tmp/evil/git push":        "",
		"Git.exe --no-pager log":    "",
		"/usr/local/bin/git push":   "git push",
		"echo $HOME":                "echo",
		"git Push":                  "git",
		"git":                       "git",
		"":                          "",
		"$X push":                   "",
		"git $X":                    "",
		"npm run build":             "npm run build",
		"npm run $X":                "",
		"npm run":                   "npm run",
		"cd /tmp/a":                 "cd /tmp/a",
		"cd $X":                     "",
		"docker ps":                 "docker ps",
		"kubectl get pods":          "kubectl get",
		// What a push does to the remote, and where it goes, is part of its shape.
		"git push --force origin main":            "git push --force",
		"git push -uf origin main":                "git push --force",
		"git push --forc":                         "git push --force",
		"git push origin +main":                   "git push --force",
		"git push --force-with-lease origin main": "git push",
		"git push --mirror":                       "git push --mirror",
		"git push --delete origin a":              "git push --delete",
		"git push origin :a":                      "git push --delete",
		"git push -d -f origin a":                 "git push --delete --force",
		"git push --prune origin":                 "git push --delete",
		"git push https://host/r.git main":        "git push https://host/r.git",
		"git push --repo=https://host/r":          "git push https://host/r",
		"git push me@host:r.git":                  "git push me@host:r.git",
		"git push ../other":                       "git push ../other",
		"git push - main":                         "git push",
		"git pull https://host/r":                 "git pull https://host/r",
		"git commit --amend -f":                   "git commit",
		"git fetch origin $B":                     "git fetch",
		"git fetch $R":                            "",
		"git push origin $B":                      "",
		"git push --exec=x origin":                "",
		"git push --receive-pa=x origin":          "",
		"git push ext::x":                         "",
		"git rebase -x make main":                 "",
		"git rebase main":                         "git rebase",
		// A download is of the servers it names.
		"curl -s https://host/a?b=1":             "curl https://host",
		"curl -o x -H a:b https://b/ https://a/": "curl https://a https://b",
		"curl https://a/ https://a/b":            "curl https://a",
		"curl https://a/ evil.example":           "",
		"curl host/a":                            "",
		"curl https://$H/a":                      "",
		"curl $U":                                "",
		"curl -sx p https://a":                   "",
		"wget -i list https://a":                 "",
		"curl https://a%zz/":                     "",
		"wget https://a/x":                       "wget https://a",
	} {
		words := strings.Fields(line)
		for i, w := range words {
			words[i] = strings.ReplaceAll(w, "$", shellread.Dynamic)
		}
		if got, ok := shapeOf(words); got != want && ok || ok != (want != "") {
			t.Errorf("shapeOf(%q) = %q, %v; want %q", line, got, ok, want)
		}
	}
}

// TestAYesCoversOnlyThePartsItNamed (F141): what the policy lets through by itself needs no key, and
// everything else that stands beside a command the person always allows is asked about.
func TestAYesCoversOnlyThePartsItNamed(t *testing.T) {
	const out = "external-effect"
	for line, want := range map[string][]string{
		"git push origin main":                              {"git push"},
		`git add -A && git commit -m "fix: a" && git push`:  {"unconfined-run: git add", "unconfined-run: git commit", "git push"},
		"cat a.txt | grep x && git push && git push --tags": {"git push"},
		"CI=1 npm install x; npm test":                      {"npm install", "unconfined-run: npm test"},
		"git push && curl https://host/x":                   {"git push", "curl https://host"},
		"for f in a b; do git push $f; done":                {"git push"},
		"echo \"$(git push)\"":                              {"git push"},
		"echo $(npm publish) && git push":                   {"git push", "npm publish"},
		"f() { npm publish; }; f; git push":                 {"npm publish", "git push"},
		"git push && ./deploy.sh":                           nil,
		"git push && bash x.sh":                             nil,
		"git push && python3 x.py":                          nil,
		"git push && rm -rf ../x":                           {"git push", "write-outside-workspace: rm"},
		"git push > ../log":                                 nil,
		"git push > log":                                    {"git push"},
		"git push && echo 'a":                               nil,
		"PATH=x git push":                                   nil,
		"GIT_SSH_COMMAND=x git push":                        nil,
		"export PATH=x; git push":                           nil,
		"for PATH in x; do git push; done":                  nil,
		". ./env.sh; git push":                              nil,
		"source env.sh && git push":                         nil,
		"trap 'git push' EXIT":                              {"git push"},
		"alias git=x; git push":                             nil,
		"rm $X && git push":                                 {"unresolved-target: rm", "git push"},
		"git push && rm -rf /":                              nil,
		"X=/; git push && rm -rf $X":                        nil,
		"echo hi":                                           nil,
		"A=1":                                               nil,
		"   ":                                               nil,
		"python3 <<E\nx\nE\ngit push":                       nil,
		"cd /work/tree/a && git push origin HEAD":           {"git push"},
		"find . -name x -exec ./a {} + ; git push":          nil,
		"awk 'BEGIN{system(\"x\")}'; git push":              nil,
		"flock l ./x.sh; git push":                          nil,
		"tar -czf ../a.tgz . && git push":                   nil,
		"npx some-package && git push":                      nil,
		"git config core.pager x && git push":               nil,
	} {
		if got := shapes(out, line); !slices.Equal(got, want) {
			t.Errorf("the keys of %q are %q, want %q", line, got, want)
		}
	}
	if keys, ok := KeysOf("", "git push", work); ok || keys != nil {
		t.Errorf("no rule, no shape: %v %v", keys, ok)
	}
	if keys, ok := KeysOf("shell-line", "git push", work); ok || keys != nil {
		t.Errorf("a line another shell reads: %v %v", keys, ok)
	}
	if got := shapes("tool-missing", "frob x"); !slices.Equal(got, []string{"frob"}) {
		t.Errorf("a missing tool is remembered as one: %q", got)
	}
}

// TestLeavingTheWorkspaceIsAllowedByFolder: past a `cd` out of the workspace a path that reads as inside
// it is not, so what works on files there needs a yes of its own.
func TestLeavingTheWorkspaceIsAllowedByFolder(t *testing.T) {
	for line, want := range map[string][]string{
		"cd /tmp":                            {"cd /tmp"},
		"cd /tmp/other && ls && git push":    {"cd /tmp/other", "external-effect: git push"},
		"cd /tmp/other && rm -rf x":          {"cd /tmp/other", "rm"},
		"cd /tmp/other && rm -rf /else/x":    {"cd /tmp/other", "write-outside-workspace: rm"},
		"rm -rf x && cd /tmp/other":          {"cd /tmp/other"},
		"cd /tmp/other && echo a > x":        nil,
		"cd /tmp/other && X=1; echo $X | wc": {"cd /tmp/other"},
	} {
		if got := shapes("leaves-workspace", line); !slices.Equal(got, want) {
			t.Errorf("the keys of %q are %q, want %q", line, got, want)
		}
	}
}

// TestAnActionThatIsNotAShellLineHasAKeyOfItsOwn (F157): a call to an MCP server is remembered by its
// server and its tool, whatever its arguments look like to a shell, and what a server asks never is.
func TestAnActionThatIsNotAShellLineHasAKeyOfItsOwn(t *testing.T) {
	for _, c := range []struct{ rule, line, want string }{
		{"mcp", `mcp_call github create_issue {"title":"it's $(here); ` + "`x`" + `"}`, "mcp_call github create_issue"},
		{"mcp", "mcp_call github list", "mcp_call github list"},
		{"mcp", "mcp_call github", ""},
		{"mcp-elicit", "github asks: delete the repository", ""},
		{"box-up", "box_up image=x ports=80", "box_up"},
		{"desktop", "desktop_click 1 2", "desktop_click"},
		{"desktop", "", ""},
	} {
		keys, ok := KeysOf(c.rule, c.line, work)
		if ok != (c.want != "") || ok && (len(keys) != 1 || keys[0] != Key{c.rule, c.want}) {
			t.Errorf("KeysOf(%s, %q) = %v, %v; want %q", c.rule, c.line, keys, ok, c.want)
		}
	}
}

// TestNoYesCoversTheKeysNorWhatGitRuns: those two questions are asked every time, alone or in a line.
func TestNoYesCoversTheKeysNorWhatGitRuns(t *testing.T) {
	dir := t.TempDir()
	for _, line := range []string{"cp a .git/hooks/pre-push", "cp a /elsewhere/.ssh/config", "touch /elsewhere/x && cp a .git/config"} {
		for _, rule := range []string{policy.GitInternalsRule, policy.SecretsRule, "write-outside-workspace"} {
			if keys, ok := KeysOf(rule, line, dir); ok {
				t.Errorf("%s %q: %v", rule, line, keys)
			}
		}
	}
}
