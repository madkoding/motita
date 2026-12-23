# Motita in Blood

The migration of Motita from Go to [Blood](https://github.com/anomalyco/blood). It lives beside the
Go code until it can replace it: the Go version is what ships, and nothing here is built into it.

Blood is pinned to **0.0.19** (`package.blood`). It is early pre-alpha: no compatibility before 1.0,
an ownership checker with known gaps, and unaudited TLS and cryptography that its own authors ask not
to use in production.

## Work on it

```sh
cd blood
blood pkg fetch   # once
blood check && blood test
```

Each Go package becomes one namespace: `internal/redact` is `motita.redact`, in `redact/`.

A port is right when it answers what Go answers. `tools/bloodvectors` runs the Go packages over a
fixed set of inputs and writes `testdata/*.json`; the Blood tests check against those files, and a Go
test fails when they are stale. To port a package: add its cases to `tools/bloodvectors/cases.go`, run
`go run ./tools/bloodvectors blood/testdata`, write the port, run `blood test`.

## State

| Phase | Packages | State |
|---|---|---|
| 1. Pure text and rules | `redact` `template` `httpbody` `brief` `netrules` `repeats` `semantic` | ported |
| 2. The rest with no dependencies | `intent` `shellread` `readonly` `protect` `skills` `termcap` `usage` `i18n` `knowledge` `memory` `steer` | next |
| 3. Policy, configuration, storage | `policy` `approvals` `logx` `config` `session` `task` `schedule` `contextmem` `friction` | |
| 4. Processes and sandbox | `execx` `gitx` `gitforge` `gpgagent` `sandbox` `anchor` `devbox` `desktop` | needs C through FFI |
| 5. Models | `oauth` `llm` `mcp` `inference` `localmodel` `procedures` `projectskills` `review` `curator` `plan` `agent` `evals` | needs an HTTP proxy tunnel |
| 6. Gateway and interfaces | `gateway` `webui` `webpush` `voice` `peers` `tailscale` `webfetch` `tui` `onboard` `updater` `doctor` `dnsfix` `app` | blocked in part, see below |

The web interface (`web/`, TypeScript) is served by the gateway and does not depend on its language: it
stays as it is.

## What cannot be ported today

Checked against Blood 0.0.19 on 2026-12-23, by running it or in its documentation.

| Motita has | In Blood | How it was checked |
|---|---|---|
| Builds for `linux/386`, `linux/arm`, `windows/386` | No 32-bit native target exists | `blood build --target` refuses them; `docs/targets.md` |
| Remote computers that prove who they are with a client certificate (`peers`) | TLS has no client certificates | `pkg/tls` README |
| Model providers and proxies that only speak TLS 1.2, and browsers on it | TLS 1.3 only | A request to a TLS 1.2 server ends in alert 70; the same server on 1.3 answers |
| Requests to IPv6 addresses | The HTTP client dials IPv4 only | A request to `[::1]` fails with "address family not supported" |

## What can be ported, at a cost

| Motita has | In Blood |
|---|---|
| `windows/amd64` | Experimental, and 0.0.19 publishes no Windows compiler: it has to be bootstrapped |
| `windows/arm64`, `darwin/amd64` | Cross-compile only; Blood's authors do not run them |
| `android/arm64` | Cross-compile with the Android NDK |
| One static binary for any Linux | glibc 2.27 and an AVX2 processor by default; older ones with `BLOOD_CPU=generic`, static with a musl sysroot |
| A request that panics answers 500 and the gateway goes on | A trap (index out of range, overflow) ends the whole process: it needs a supervisor |
| `HTTPS_PROXY` | Nothing in the HTTP client: a `CONNECT` tunnel has to be written |
| Landlock, namespaces, `prctl`, cgroups | Through a small C file. Landlock's version, `no_new_privs` and a new network namespace were called this way and work |
| Embedded web assets and prompts (`go:embed`) | No equivalent found: generated source, or a C object |
| Goroutines that outlive the request that started them | Tasks belong to a scope that waits for them: turns, watchers and tickers need an owner at the root |
| The memory index cache, in `gob` | Another format; the cache is rebuilt once |

## Before it can replace Go

- Every phase ported, with its vectors, and the end-to-end suites (`scripts/e2e*.sh`) passing against the
  Blood binary.
- A decision on each row of "What cannot be ported today".
- Blood's TLS audited, or an audited library linked in its place: provider keys travel over it.
