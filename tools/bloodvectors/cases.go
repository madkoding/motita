package main

import (
	"net/netip"
	"strconv"
	"strings"

	"github.com/madkoding/motita/internal/brief"
	"github.com/madkoding/motita/internal/httpbody"
	"github.com/madkoding/motita/internal/netrules"
	"github.com/madkoding/motita/internal/redact"
	"github.com/madkoding/motita/internal/repeats"
	"github.com/madkoding/motita/internal/semantic"
	"github.com/madkoding/motita/internal/template"
)

// modules is every ported package and its cases.
func modules() map[string][]Case {
	return map[string][]Case{
		"redact":   redactCases(),
		"template": templateCases(),
		"httpbody": httpbodyCases(),
		"brief":    briefCases(),
		"netrules": netrulesCases(),
		"repeats":  repeatsCases(),
		"semantic": semanticCases(),
	}
}

func redactCases() []Case {
	// Credential-shaped fixtures are split with "+" so secret scanners do not flag them.
	inputs := []string{
		"", "go test ./... passed", "héllo wörld — ñandú 日本語 🎉",
		`curl -H "Authorization: Bearer abc.def-123"`,
		"Authorization: Basic dXNlcjpwYXNz", "Authorization: short",
		"authorization=s3cr3tvalue0123456789", "AUTHORIZATION : 'bot   12345:abc'",
		"Authorization: [0123456789abcdefgh]",
		"token is Bearer eyJhbGciOiJIUzI1NiJ9.x", "ybearer abcdefghijkl", "ébearer abcdefghijkl",
		"OPENAI_API_KEY=sk-proj-abcdefghijklmnop1234", "key sk-ant-api03-abcdefghijklmnopqrst done",
		"the task-runner-abcdefghijklmnopqrstuvwxyz finished", "_sk-abcdefghijklmnopqrstuv",
		"ghp_" + "abcdefghijklmnopqrstuvwxyz0123456789", "using gho_abcdefghijklmnopqrstuvwx",
		"github_pat_11ABCDEFG0123456789_abcdefghij", "ghp_tooshort",
		"aws " + "AKIA" + "IOSFODNN7EXAMPLE ok", "AKIA" + "IOSFODNN7EXAMPLEX", "éAKIA" + "IOSFODNN7EXAMPLEñ",
		"AIza" + "SyA-abcdefghijklmnopqrstuvwxyz01234", "xoxb" + "-1234567890-abcdefghij",
		"cloning https://user:hunter2@github.com/o/r.git", "https://github.com/madkoding/motita",
		"git+ssh://me:pä$$@host/x and http://a:b@c http://d:e@f", "http://user@host:80/",
		"GET /x?a=1&access_token=abc&api_key=def&password=ghi#frag", "token=abc&state=xyz",
		"FOO=1\nOLLAMA_API_KEY=abcdef123456\n  DB_PASSWORD=hunter2hunter2\n",
		"export OPENAI_API_KEY=zzzzzzzzzzzzzzzz", "export OLLAMA_API_KEY='abc123'\nSECRET=\"xyz\"",
		"mysql --password=hunter2 db", "mysql -password=h\u00a0x db", "a\u00a0DB_PASSWORD=x", "a\vDB_PASSWORD=x",
		"monkey=banana sort=key", "basic usage of the bearer", "PATH=/usr/bin\nHOME=/home/u",
		"best = max(pixels, key=lambda p: p[1])\nrows = sorted(rows,\n    key=len)",
		`<g data-edge-key="a-b" key="x">`, "TO\u212aEN=1 to\u212aen=abc &to\u212aen=abc &\u017fecret=abc",
		`{"access_token": "eyJabc.def", "refresh_token":"1//0gabc", "client_secret": "GOCSPX-abc", ` +
			`"apiKey": "k1", "token_type": "Bearer"}`,
		`{"max_tokens": 4096, "key": "value", "token": "${TOKEN}", "input_tokens": "12"}`,
		"body := `{\"api_key\":\"` + key + `\"}`\nlog(`\"token\": \"`)\nx := 1 // \"",
		`curl -H "Authorization: Bearer ${TOKEN}" "https://x/?token=$(cat t)&key={{.Key}}"`,
		"before\n-----BEGIN RSA PRIVATE KEY-----\nMIIEow\nIBAAK\n-----END RSA PRIVATE KEY-----\nafter",
		"-----BEGIN PRIVATE KEY-----\nA\n-----END PRIVATE KEY-----mid-----BEGIN PRIVATE KEY-----\nB\n-----END PRIVATE KEY-----",
		"-----BEGIN PUBLIC KEY-----\nMIIB\n-----END PUBLIC KEY-----",
		"git push https://x:ghp_abcdefghijklmnopqrstuvwxyz0123@github.com && echo sk-abcdefghijklmnopqrstu",
	}
	var out []Case
	for _, in := range inputs {
		out = append(out, Case{Fn: "String", S: []string{in}, Want: []string{redact.String(in)}})
	}
	for _, c := range []struct {
		in     string
		values []string
	}{
		{"a=abcd b=abcdef", []string{"abcd", "", "abcdef"}},
		{"nothing here", nil},
		{"ababab", []string{"ab", "ba"}},
		{"ñañaña", []string{"aña"}},
	} {
		out = append(out, Case{Fn: "Values", S: []string{c.in}, L: [][]string{c.values},
			Want: []string{redact.Values(c.in, c.values)}})
	}
	return out
}

func templateCases() []Case {
	names, values := []string{"task", "workspace", "Tools_2"}, []string{"fix {{workspace}}", "/tmp/work", "ñ"}
	vars, stable := map[string]string{}, map[string]bool{}
	for i, n := range names {
		vars[n], stable[n] = values[i], true
	}
	var out []Case
	for _, text := range []string{
		"", "no variables", "Task: {{task}} in {{workspace}}", "{{ task }} and {{\ttask\n}}",
		"{{task}} -- {{unknown}} -- {{other}} -- {{unknown}}", "{{{task}}}", "{{task} }", "{{}} {{ }} {{a-b}}",
		"{{Tools_2}} é {{ñ}} {{task}}", "{{\u00a0task}} {{\vtask}}", "{{other}} first",
	} {
		got, missing := template.Render(text, vars)
		out = append(out,
			Case{Fn: "Render", S: []string{text}, L: [][]string{names, values}, Want: append([]string{got}, missing...)},
			Case{Fn: "StablePrefix", S: []string{text}, L: [][]string{names}, Want: []string{template.StablePrefix(text, stable)}})
	}
	for _, attempts := range [][]string{nil, {"test 1 failed"}, {"a\nb", "", "c"}} {
		out = append(out, Case{Fn: "History", L: [][]string{attempts}, Want: []string{template.History(attempts)}})
	}
	return out
}

func httpbodyCases() []Case {
	var out []Case
	for _, c := range []struct {
		in  string
		max int
	}{
		{`<!doctype html><html><head><script>var a = {appkey: "CF"}</script></head><body>blocked</body></html>`, 50},
		{"  <?xml version='1.0'?><e/>", 50}, {"oops:\n<html>", 50}, {"rate  limited\nretry later", 50},
		{`{"error":"bad key"}`, 50}, {"", 50}, {" \u00a0\u2003 x\u0085y \u3000", 50}, {strings.Repeat("é", 20), 5},
		{strings.Repeat("é", 5), 5}, {strings.Repeat("a", 20), 0}, {strings.Repeat("a", 600) + "<html>", 9},
		{strings.Repeat(" ", 10) + "text <HTML>" + strings.Repeat("a", 600), 9},
		{strings.Repeat("a", 507) + "<html>", 9}, {strings.Repeat("a", 506) + "<html>", 9},
		{strings.Repeat("é", 255) + "a<html>", 9},
	} {
		out = append(out, Case{Fn: "Note", S: []string{c.in}, N: c.max, Want: []string{httpbody.Note([]byte(c.in), c.max)}},
			Case{Fn: "IsPage", S: []string{c.in}, Want: []string{strconv.FormatBool(httpbody.IsPage(c.in))}})
	}
	return out
}

func briefCases() []Case {
	long := strings.Repeat("ñ", 3000) // two bytes a rune, so a cut can land inside one
	var out []Case
	for _, c := range []struct {
		budget         int
		titles, bodies []string
	}{
		{brief.Budget, []string{"Plan", "Empty", "Memory"}, []string{"1. a", "  ", " fact\n"}},
		{brief.Budget, []string{"Plan"}, []string{""}},
		{brief.Budget, nil, nil},
		{1000, []string{"Plan", "Archive", "Memory"}, []string{"the plan", long, "never reached"}},
		{1001, []string{"Plan", "Archive"}, []string{"the plan", long}},
		{300, []string{"Plan"}, []string{"no room"}},
	} {
		parts := make([]brief.Part, len(c.titles))
		for i := range parts {
			parts[i] = brief.Part{Title: c.titles[i], Body: c.bodies[i]}
		}
		out = append(out, Case{Fn: "Compose", N: c.budget, L: [][]string{c.titles, c.bodies},
			Want: []string{brief.Compose(c.budget, parts...)}})
	}
	for _, c := range []struct {
		s string
		n int
	}{{"short", 100}, {"exact", 5}, {strings.Repeat("ñ", 400), 300}, {strings.Repeat("ñ", 400), 301}, {"a" + strings.Repeat("ñ", 50), 30}} {
		out = append(out, Case{Fn: "Cut", S: []string{c.s}, N: c.n, Want: []string{brief.Cut(c.s, c.n)}})
	}
	return out
}

func netrulesCases() []Case {
	// 100.64/10 is left out: its answer depends on whether this machine is on a tailnet.
	origins := []string{
		"127.0.0.1", "127.0.0.53", "::1", "::ffff:127.0.0.1", "192.168.1.10", "192.168.1.11", "192.168.42.7",
		"::ffff:192.168.1.10", "192.169.0.1", "10.255.255.1", "11.0.0.1", "172.16.0.1", "172.31.255.254", "172.32.0.1",
		"169.254.10.20", "8.8.8.8", "::ffff:8.8.8.8", "fd00::1", "fc00::1", "fe80::1", "fe80::1%eth0", "fe80::2%eth0",
		"febf::1", "fec0::1", "2001:db8::1", "2001:db8::5", "2001:db9::5", "2606:4700::1111",
	}
	var out []Case
	for _, specs := range [][]string{
		nil, {"!any"}, {"192.168.1.10", "!any"}, {"!any", "192.168.1.10"}, {"!192.168.1.10"}, {"!lan"}, {"!LAN", "lan"},
		{" ! Local_Network "}, {"ALL"}, {"everyone"}, {"lan", "ip:10.0.0.5", "!any"}, {"!192.168.1.130/24"},
		{"!192.168.0.0/16"}, {"!10.0.0.0/8"}, {"!0.0.0.0/0"}, {"!::/0"}, {"!2001:db8::/32"}, {"!2001:DB8::1"},
		{"!fe80::1"}, {"!ip: 192.168.1.10"}, {"!127.0.0.1"}, {"!::ffff:192.168.1.10"}, {"!::ffff:192.168.1.0/120"}, {"!192.168.1.7/32"}, {"!2001:db8::/127"},
		{""}, {"   "}, {"!"}, {"!   "}, {"banana"}, {"ip:not-an-ip"}, {"300.1.1.1"}, {"lan", "", "!any"},
		{"192.168.1.0/99"}, {"x/8"}, {"1.2.3.4/"}, {"1.2.3.4/08"}, {"1.2.3.4/+8"}, {"fe80::1%eth0/64"}, {"01.2.3.4"},
	} {
		p, err := netrules.Parse(specs)
		if err != nil {
			// What follows "is not a network" is netip's own wording, which the port does not copy.
			msg := err.Error()
			if head, _, found := strings.Cut(msg, " is not a network"); found {
				msg = head + " is not a network"
			}
			out = append(out, Case{Fn: "Parse", L: [][]string{specs}, Want: []string{"error", msg}})
			continue
		}
		out = append(out, Case{Fn: "Parse", L: [][]string{specs},
			Want: []string{"ok", p.Describe(), strconv.FormatBool(p.Open())}})
		answers := make([]string, len(origins))
		for i, o := range origins {
			answers[i] = strconv.FormatBool(p.Allows(netip.MustParseAddr(o)))
		}
		out = append(out, Case{Fn: "Allows", L: [][]string{specs, origins}, Want: answers})
	}
	return out
}

func repeatsCases() []Case {
	long := []string{"npm run build", "npm run test", "git push", "gh pr", "echo done", "ls -l"}
	xy := []string{"x y", "z w"}
	var out []Case
	for _, c := range []struct {
		asks  []string
		steps [][]string
	}{
		{nil, nil},
		{[]string{"fix a", "fix b", "fix c"}, [][]string{{"git status", "go test ./a", "git add -A", "git commit -m a"},
			{"ls", "Go  TEST ./b", "git add -A", "git commit -m b"}, {"cat x"}}},
		{[]string{"one"}, [][]string{{"a b", "c d", "a b", "c d"}}},
		{[]string{"1", "2"}, [][]string{{"go test", "go test"}, {"go test", "go test"}}},
		{[]string{"1", "2"}, [][]string{{"a x", "b x"}, {"b x", "a x"}}},
		{[]string{"1", "2", "3", "4", "5"}, [][]string{long, long, long, xy, xy}},
		{[]string{"a", "b\nc", "", "d", "e"}, [][]string{xy, xy, xy, xy, xy}},
		{[]string{strings.Repeat("é", 300), "\n"}, [][]string{{"go test\nsecond", "", "make " + strings.Repeat("ñ", 201)},
			{"go test\nsecond", "", "make " + strings.Repeat("ñ", 201)}}},
	} {
		turns := make([]repeats.Turn, len(c.asks))
		for i := range turns {
			turns[i] = repeats.Turn{Ask: c.asks[i], Steps: c.steps[i]}
		}
		out = append(out, Case{Fn: "Summary", S: c.asks, L: c.steps, Want: []string{repeats.Summary(repeats.Detect(turns))}})
	}
	return out
}

func semanticCases() []Case {
	var out []Case
	for _, s := range []string{
		"feat: add the git connection", "fix(auth): refresh the token before it expires", "feat(gitforge)!: drop it",
		"chore(deps-dev): bump x", "revert: feat: x", "ci(release/v2): pin", "  docs: trimmed  ", "", "   ",
		"Update README", "feat add x", "feat:no space", "Feat: caps", "feature: x", "fix(): empty scope",
		"fix(Scope): caps scope", "feat: two\nlines", "feat: ", "feat:  x", "feat: \u00a0x", "feat: \"q\"",
		"bad \"quoted\" \t tab \\ ñ \u200b \x01 \u00a0 🎉", "feat: " + strings.Repeat("x", 94), "feat: " + strings.Repeat("x", 95),
	} {
		msg := ""
		if err := semantic.LintSubject(s); err != nil {
			msg = err.Error()
		}
		out = append(out, Case{Fn: "LintSubject", S: []string{s}, Want: []string{msg}})
	}
	for _, args := range [][]string{
		{"-m", "feat: x"}, {"-am", "fix: y"}, {"-sam", "fix: y"}, {"-mfeat: z"}, {"--message", "docs: w"}, {"--message=docs: v"},
		{"-m", "Subject\n\nbody"}, {"-m", "first", "-m", "second paragraph"}, {"--message=first", "-m", "second"},
		{"-m", "first", "--message=second"}, {"--no-verify", "-S", "src/a.go", "-m", "chore: q"}, {"-m", "  padded  "},
		nil, {"--amend"}, {"--amend", "--no-edit"}, {"-F", "msg.txt"}, {"-Fmsg.txt"}, {"--file", "msg.txt"}, {"--file=msg.txt"},
		{"-C", "HEAD"}, {"-c", "HEAD"}, {"--reuse-message=HEAD"}, {"--reuse-message", "HEAD"}, {"--reedit-message", "HEAD"},
		{"--fixup=abc123"}, {"--squash", "abc123"}, {"-m", "x", "-F", "f"}, {"-"}, {"-1x"}, {"-Am", "feat: x"}, {"-m"},
		{"--message"}, {"-m", ""}, {"--", "-m"}, {"", "-m", "a"}, {"-m", "-F"}, {"-Sm"},
	} {
		subject, ok := semantic.CommitSubject(args)
		out = append(out, Case{Fn: "CommitSubject", L: [][]string{args}, Want: []string{subject, strconv.FormatBool(ok)}})
	}
	for _, m := range []string{
		"", "   \n ", "fix(parser): handle empty input", "agent: fix the parser", "Fix the\nparser   now",
		"feat: " + strings.Repeat("word ", 30), strings.Repeat("x", 200), "feat: " + strings.Repeat("-", 200),
		"feat: " + strings.Repeat("ab, ", 40), "feat: " + strings.Repeat("ñ", 60),
	} {
		out = append(out, Case{Fn: "Coerce", S: []string{m, "agent"}, Want: []string{semantic.Coerce(m, "agent")}})
	}
	return out
}
