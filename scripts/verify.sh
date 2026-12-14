#!/usr/bin/env bash
# Full verification of the repository, in the exact order a reviewer would run it.
#
#   ./scripts/verify.sh
#
# Checks, in order:
#   1. gofmt         — no unformatted file
#   2. go build      — everything compiles
#   3. go vet        — no static-analysis findings
#   4. go test -race — every test green, with the race detector
#   5. coverage      — per package and aggregate, against a minimum
#   6. English check — no user-visible Spanish left in code, configs or scripts
#   7. i386 E2E      — both end-to-end tests in real 32-bit containers
#
# It mirrors the CI's `verify` job, and the two must agree: a step CI enforces and this
# script skips is a step that reports green on a red branch. staticcheck was the one that
# did exactly that - the CI failed on an SA4006 while this gate passed the same commit.
set -uo pipefail

cd "$(dirname "$0")/.."

# Use the Go on PATH, and only fall back to a cached install when there is none. Pinning
# GOCACHE/GOPATH to one machine's layout is what broke every e2e check on a host where
# that layout does not exist: they pointed at /opt/data/cache/..., a directory that
# belongs to a different installation and another user, so all ten e2e checks died with
# "could not create module cache: mkdir /opt/data/cache/gopath: permission denied" -
# which reads like a broken repository and is nothing of the sort. Go's own defaults
# ($HOME/.cache/go-build, $HOME/go) are correct everywhere, so they are left alone unless
# the caller sets GOCACHE/GOPATH deliberately.
if ! command -v go >/dev/null 2>&1; then
  for candidate in /opt/data/cache/go/bin "$HOME/.hermes/cache/go/bin"; do
    if [ -x "$candidate/go" ]; then
      export PATH="$candidate:$PATH"
      break
    fi
  done
fi

# Scratch space. Logs and coverage profiles live under the (gitignored) dist/ and NOT in
# /tmp: /tmp is a small tmpfs on many machines and shared with other sessions, and when it
# fills every e2e log fails to open, so the gate reports nine failures that say nothing
# about the code.
VERIFY_WORK="${VERIFY_WORK:-$PWD/dist/.verify}"
# TMPDIR (go test's t.TempDir, the verify-*.sh helpers) goes on the same disk but OUTSIDE
# the repository: a temp dir inside the work tree is inside a git repo, so every test that
# needs "a directory that is not a repository" finds this one instead and fails.
VERIFY_TMP="${VERIFY_TMP:-${XDG_CACHE_HOME:-$HOME/.cache}/motita-verify}"
mkdir -p "$VERIFY_WORK" "$VERIFY_TMP" || { echo "verify: cannot create $VERIFY_WORK or $VERIFY_TMP" >&2; exit 2; }
export TMPDIR="$VERIFY_TMP"

MIN_COVERAGE=${MIN_COVERAGE:-100}
failures=0
step() { printf '\n=== %s ===\n' "$1"; }
ok()   { printf '  ok   %s\n' "$1"; }
bad()  { printf '  FAIL %s\n' "$1"; failures=$((failures+1)); }

step "1. gofmt"
unformatted="$(gofmt -l . | grep -v '^$' || true)"
if [ -z "$unformatted" ]; then ok "all files formatted"; else bad "unformatted: $unformatted"; fi

step "2. go build"
if go build ./... 2>&1 | head -20; then ok "builds"; else bad "build failed"; fi

step "3. go vet"
if output=$(go vet ./... 2>&1); then ok "vet clean"; else bad "vet: $output"; fi

step "4. go test -race"
if output=$(go test -count=1 -race -timeout 300s ./... 2>&1); then
  ok "all tests pass"
  echo "$output" | grep -E '^(ok|FAIL)' | sed 's/^/    /'
else
  # The FAILURE is shown, not the tail. `tail -30` looked reasonable and was not: a
  # suite of 30+ packages prints one `ok` line each, so the window landed entirely on
  # passing packages and the reason was cut off the top — measured on a real failure,
  # where the report named no test at all and the cause had to be found by re-running
  # the command by hand. What a reader needs is the package that broke and the lines
  # around it.
  bad "tests failed"
  echo "$output" | grep -E '^(FAIL|---) ' | sed 's/^/    /' | head -40
  # The detail of the failing tests, which is where the assertion message is.
  echo "$output" | grep -E '^\s+---|_test\.go:[0-9]+:' | sed 's/^/    /' | head -40
  # Nothing matched means the failure was not a test assertion (a build error, a
  # timeout, a panic). Saying so beats printing an empty block.
  if ! echo "$output" | grep -qE '^(FAIL|---) |_test\.go:'; then
    echo "$output" | tail -40 | sed 's/^/    /'
  fi
fi

step "4c. the workflow files are valid"
# A malformed workflow does not fail a step: it fails the WHOLE run in zero
# seconds with "workflow file issue", no job and no log, and nothing in the file
# pointing at the line. Measured here - a `tags:` trigger was written as a
# sibling of `push:` instead of nested inside it, and the pages workflow went
# from green on main to failing every run on the branch that carried it. There
# was no log to read, and `gh workflow view` listed it as healthy.
#
# Exit 2 is "skipped" (PyYAML absent), the convention verify-spinner.sh uses for
# a missing tool.
workflow_out="$(./scripts/check-workflows.sh 2>&1)"
workflow_rc=$?
case "$workflow_rc" in
  0) ok "$(printf '%s\n' "$workflow_out" | tr '\n' ' ' | sed 's/  ok  */ /g; s/ *$//')" ;;
  2) printf '  skip  %s\n' "$(printf '%s\n' "$workflow_out" | grep '^SKIP' || echo 'skipped: PyYAML unavailable')" ;;
  *) bad "$(printf '%s\n' "$workflow_out" | grep '^FAIL' | head -5)" ;;
esac

step "4b. staticcheck (the CI pins v0.6.1)"
# The CI has run this since it was added there and this script did not, which is how a
# branch passed here and failed there on an SA4006 the same commit. It is the step that
# catches the tautological assertions go vet is happy with, so the gap was not cosmetic.
#
# The version is PINNED and must match .github/workflows/ci.yml: an unpinned @latest turns
# a green build red the day upstream adds a check, with no change in this repository.
# `go run pkg@version` builds the tool without touching go.mod, so the zero-dependency
# property is preserved (no require line, no go.sum).
#
# It must run on the go.mod TOOLCHAIN: a toolchain OLDER than the module makes staticcheck
# fail to read the export data ("module requires at least go1.26, but Staticcheck was built
# with go1.24.4"), which reads like a finding and is the tool being unable to parse the
# compiler's output. The toolchain name has to be a PATCH release (`go1.26.0`): the `go 1.26`
# directive is a language version, and GOTOOLCHAIN rejects it with "go1.26 is a language
# version but not a toolchain version". The latest patch is resolved rather than guessed,
# because the stdlib vulnerabilities govulncheck reports are only fixed in a .x release.
statictoolchain() {
  local minor patch
  minor="$(sed -n 's/^go \([0-9][0-9]*\.[0-9][0-9]*\).*$/\1/p' go.mod | head -1)"
  [ -n "$minor" ] || return 1
  # GOTOOLCHAIN needs the `go` prefix and a PATCH release: `go 1.26` is a language version
  # and is rejected with "go1.26 is a language version but not a toolchain version".
  patch="$(GOTOOLCHAIN="go$minor.0" go version 2>/dev/null | sed -n 's/.*go\([0-9][0-9]*\.[0-9][0-9]*\.[0-9][0-9]*\).*/\1/p')"
  [ -n "$patch" ] || return 1
  printf 'go%s' "$patch"
}
STATICCHECK_PIN="honnef.co/go/tools/cmd/staticcheck@v0.6.1"
statictc="$(statictoolchain)" || statictc=""
if [ -z "$statictc" ]; then
  printf '  ..   staticcheck skipped: go.mod declares no usable go directive for a toolchain\n'
else
  printf '     toolchain %s, pin %s\n' "$statictc" "$STATICCHECK_PIN"
  if output=$(GOTOOLCHAIN="$statictc" go run "$STATICCHECK_PIN" ./... 2>&1); then
    ok "staticcheck clean"
  else
    bad "staticcheck reported findings"
    echo "$output" | head -20 | sed 's/^/    /'
  fi
fi

step "4c. govulncheck (the CI pins v1.8.0)"
# Against the standard library and the module. With no external dependencies the reachable
# surface is stdlib CVEs, and this is what says the pinned toolchain has no known
# vulnerability reachable from the code. Same pin, same toolchain rule as above.
#
# A finding here is a property of the TOOLCHAIN PATCH, not of this repository: `go 1.26` in go.mod
# is a language version that resolves to whatever patch happens to be installed, while CI's
# setup-go installs the current one. Scanning a fixed `go1.26.0` would therefore report the same
# advisories on every run forever - a step that has stopped being a check and become a banner.
#
# So the patch that carries the fixes is DERIVED from the tool rather than guessed: govulncheck
# names it itself ("Fixed in: net/http@go1.26.6"), and the newest one it names is what CI
# effectively runs. A finding that survives that retry is actionable, and fails.
GOVULNCHECK_PIN="golang.org/x/vuln/cmd/govulncheck@v1.8.0"
if [ -z "$statictc" ]; then
  printf '  ..   govulncheck skipped: go.mod declares no usable go directive for a toolchain\n'
elif ! command -v go >/dev/null 2>&1; then
  printf '  ..   govulncheck skipped: no go on PATH\n'
elif [ "${SKIP_GOVULNCHECK:-0}" = "1" ]; then
  # It reaches out to vuln.go.dev, so an offline host would fail on the network rather than
  # on the code. The CI has connectivity and always runs it; here it can be skipped
  # deliberately, and never silently.
  printf '  ..   govulncheck skipped (SKIP_GOVULNCHECK=1)\n'
else
  # The newest toolchain any advisory says it is fixed in, e.g. `go1.26.6`. Reads govulncheck's
  # output on stdin. `printf | fn` rather than a herestring: this script keeps parsing as POSIX
  # sh, which step 7 verifies. The FULL name is returned so it can be handed to GOTOOLCHAIN as
  # it stands - stripping the prefix and reassembling it gave `go1.26.1.26.6`.
  newest_fixed_toolchain() {
    grep -oE 'Fixed in: [a-z0-9/]+@go[0-9]+\.[0-9]+\.[0-9]+' \
      | sed 's/.*@//' | sort -t. -k1,1n -k2,2n -k3,3n | tail -1
  }
  govuln_found() { grep -qE 'Your code is affected|Vulnerability #'; }
  govuln_found_in() { printf '%s\n' "$1" | govuln_found; }

  if output="$(GOTOOLCHAIN="$statictc" go run "$GOVULNCHECK_PIN" ./... 2>&1)"; then
    ok "govulncheck clean"
  elif govuln_found_in "$output"; then
    fix_toolchain="$(printf '%s\n' "$output" | newest_fixed_toolchain)"
    # Same MINOR: a fix in a different line of Go is not something this repository can adopt by
    # changing a toolchain, and jumping minors is a change nobody asked this gate to make.
    if [ -n "$fix_toolchain" ] && [ "$fix_toolchain" != "$statictc" ] \
       && [ "${fix_toolchain%.*}" = "${statictc%.*}" ]; then
      # Retry on the toolchain that carries the fixes, which is what CI runs. It is downloaded on
      # first use and cached by Go; a host with no network lands in the branch below and says so
      # rather than reporting a vulnerability it could not check.
      printf '     advisories found on %s; retrying on %s\n' "$statictc" "$fix_toolchain"
      if output="$(GOTOOLCHAIN="$fix_toolchain" go run "$GOVULNCHECK_PIN" ./... 2>&1)"; then
        ok "govulncheck clean on $fix_toolchain (the toolchain that carries the fixes)"
      elif govuln_found_in "$output"; then
        bad "govulncheck reports a reachable vulnerability even on $fix_toolchain"
        printf '%s\n' "$output" | grep -E 'Vulnerability #|Found in|Fixed in|Your code' | head -12 | sed 's/^/    /'
      else
        printf '  ..   govulncheck could not run on %s (network or toolchain): %s\n' \
          "$fix_toolchain" "$(printf '%s\n' "$output" | tail -1)"
      fi
    else
      bad "govulncheck reports a reachable vulnerability with no ${statictc%.*}.x fix named"
      printf '%s\n' "$output" | grep -E 'Vulnerability #|Found in|Fixed in|Your code' | head -12 | sed 's/^/    /'
    fi
  else
    printf '  ..   govulncheck could not run (network or toolchain): %s\n' "$(printf '%s\n' "$output" | tail -1)"
  fi
fi

step "5. coverage (gate: ${MIN_COVERAGE}% per package)"
# Root ignores file permissions, and the tests that cause a permission error to cover a failure
# branch skip themselves under it. A package can therefore read LOWER here than it does for a
# normal user, which is the figure CI reports: say so before the numbers, so a gap that is only
# an artifact of the account is not chased as a missing test.
if [ "$(id -u)" = "0" ]; then
  echo "  note: running as root, so tests that need a permission error skip themselves and a"
  echo "        package may read below ${MIN_COVERAGE}% here; run as a normal user for the real figure"
fi
# Checked package by package: a gap must not hide behind the aggregate.
#
# tools/ is exempt, and the exemption is STATED rather than left to the accident of a
# package having no test files. These are test harnesses and development servers: what is
# uncovered in them is their own assertion-failure and skip branches, which only run when a
# test has already failed. Holding a harness to the same bar as the program would mean
# writing tests for the tests, and the branches that would be covered are the ones that fire
# on failure — so the coverage number would go up without a single new check.
# Whether a package has tests is a property of the PACKAGE: go list answers it, while go
# test's report does not survive a toolchain change. Go 1.26 stopped printing "no test
# files", so the string match this loop used to do silently stopped skipping the test-less
# packages and started gating them at 0.0% — internal/review was reported at 0% on a tree
# the CI (fixed for exactly this reason) calls clean. Same question, same answer, both loops.
has_tests() {
  [ "$(go list -f '{{len .TestGoFiles}}{{len .XTestGoFiles}}' "$1" 2>/dev/null)" != "00" ]
}
below=0
for pkg in $(go list ./internal/... ./cmd/... 2>/dev/null); do
  result="$(go test -count=1 -cover "$pkg" 2>/dev/null)"
  if ! has_tests "$pkg"; then
    printf '    %-52s (no test files)\n' "$pkg"
    continue
  fi
  cov="$(echo "$result" | grep -oE 'coverage: [0-9.]+' | grep -oE '[0-9.]+')"
  cov="${cov:-0}"
  printf '    %-52s %s%%\n' "$pkg" "$cov"
  if awk -v c="$cov" -v m="$MIN_COVERAGE" 'BEGIN { if (c < m) exit 1 }'; then
    :
  else
    bad "$pkg coverage $cov% is below ${MIN_COVERAGE}%"
    below=$((below+1))
  fi
done
# tools/ holds CI harnesses and test-support libraries, not shipped programs, so the
# 100% bar is not applied to them — but they are MEASURED and printed, because a package
# whose coverage collapses silently is how a suite stops testing what it says.
#
# The one that gets an exemption is the one that CANNOT reach 100%: a test-support
# package's remaining statements are its own failure and skip branches, which run when a
# test has already failed. Asking for those is asking for tests of the tests. The
# property is the presence of "testing" in non-test source, not a list of names, so this
# cannot be widened by adding an entry.
supported_by_name() {
  dir="$(go list -f '{{.Dir}}' "$1" 2>/dev/null)" || return 1
  [ -n "$(grep -l '"testing"' "$dir"/*.go 2>/dev/null | grep -v '_test.go')" ]
}
# Whether a package has tests is a property of the package: go list answers it, while
# go test's report does not survive a toolchain change. Go 1.26 stopped printing "no test
# files", so a string match on it silently stopped skipping the test-less harnesses and
# started gating them at 0.0%  (has_tests is defined with the loop above).
for pkg in $(go list ./tools/... 2>/dev/null); do
  result="$(go test -count=1 -cover "$pkg" 2>/dev/null)"
  cov="$(echo "$result" | grep -oE 'coverage: [0-9.]+' | grep -oE '[0-9.]+')"
  if ! has_tests "$pkg"; then
    printf '    %-52s (harness, no tests of its own)\n' "$pkg"
  elif supported_by_name "$pkg"; then
    printf '    %-52s %s%% (test-support: its own failure branches)\n' "$pkg" "${cov:-0}"
  else
    printf '    %-52s %s%% (harness)\n' "$pkg" "${cov:-0}"
    # A harness that is NOT a support library is held to the bar like any other package:
    # that is what the CI does, and the two must not disagree.
    awk -v c="${cov:-0}" -v m="$MIN_COVERAGE" 'BEGIN { exit !(c < m) }' && \
      bad "$pkg coverage ${cov:-0}% is below ${MIN_COVERAGE}%"
  fi
done
[ "$below" -eq 0 ] && ok "every package at ${MIN_COVERAGE}% or above"
go test -coverpkg=./... -coverprofile=$VERIFY_WORK/verify_cov.out -covermode=atomic ./... >/dev/null 2>&1
total=$(go tool cover -func=$VERIFY_WORK/verify_cov.out | tail -1 | awk '{print $3}' | tr -d '%')
printf '    %-52s %s%%\n' "aggregate" "$total"

step "6. no Spanish left in code, configs or scripts"
# This check looks for Spanish words that must not survive the translation. It is
# deliberately narrow: only words that are unambiguously Spanish, so it does not
# trip over English words. The script itself is excluded, because it necessarily
# contains those words in the pattern below.
#
# Only GIT-TRACKED files are searched. An earlier version walked the whole tree and
# therefore flagged the generated .motita/README.md — a file written by a local install,
# listed in .gitignore, and never committed. A check that fails on something the repo does
# not carry is a check that fails on every machine for a different reason, and the real
# finding it was written for hides among the noise. Searching what is tracked also makes
# the result the same everywhere, which is what a gate has to be.
#
# TEST FILES ARE INCLUDED. They were excluded at first, on the argument that several suites feed
# Spanish in on purpose, and that argument then hid the largest single body of Spanish in the
# repository: an audit found ~200 lines of it across 30 test files, in fixtures that had nothing
# to do with the language behaviour ("una tarea", "rm -rf fuera", "cuenta los archivos") beside
# assertions that pinned them. Excluding a directory because SOME of its content is legitimate
# exempts the rest of it too, and the rest was most of it.
#
# The two legitimate uses are exempt by LINE and by STATEMENT instead, which is narrower than
# excluding the file:
#
#   - the cleanAssumption cases, where the Spanish lead IS the feature;
#   - non-ASCII test data (café, áéíóú, ñ, 日本) whose whole purpose is the bytes;
#   - a comment citing the Spanish a production path handles, or the Spanish answer keys the
#     confirmation window accepts, marked with `spanish-fixture:` on the line itself.
#
# The marker is required and it is per line: it makes the exemption a deliberate statement by the
# author rather than something the gate guessed at, and a multi-line quotation has to say so on
# every line, which shows up in the diff instead of hiding in a block.
# Two independent detectors, because one word list was not enough.
#
# A hand-kept list of Spanish words was the original approach, and a full audit found twelve
# production lines carrying Spanish that it had never flagged: strings like "¿Puedes decirme,
# en una frase, qué quieres que haga?" contain no word from any list of common words, because
# an interrogative sentence is built from verbs and pronouns the list did not have. A list can
# only ever contain what somebody remembered to add.
#
# The first detector is CHARACTER-based and needs no list: Spanish is the only reason these
# characters appear at all (á é í ó ú ñ ¿ ¡ ü). It is what a stale translation actually leaves
# behind, and it cannot be forgotten.
#
# The second is the word list, kept for what the characters miss: unaccented Spanish words
# (salida, tarea, comando) look like ordinary English text to a character test.
#
# The Spanish catalog the interfaces are translated with (internal/i18n/es_*.go) is the one
# place Spanish is the content, not a leftover, and it is exempt by NAME: one directory, one file
# pattern, so a Spanish string anywhere else still fails. The English it translates stays in the
# code, which is why the rest of the gate is unchanged.
pattern='\b(función|también|todavía|además|así|está|están|desde|hacia|según|mientras|porque|cuando|entonces|siempre|nunca|nada|pero|sólo|debe|puede|hace|hacer|tiene|tienen|usar|usando|valores|opciones|campo|nombre|ruta|salida|entrada|comando|resultado|ejemplo|archivo|fichero|cola|tarea|tareas|ancla|peligro|aviso|no se|sin embargo)\b'
accents='[áéíóúüñÁÉÍÓÚÜÑ¿¡]'
# The exempt lines are stated once, here, as the set of things this check agrees to ignore, so
# that reading the gate tells you its scope without reading every test file.
EXEMPT='spanish-fixture:|accented latin|multi-byte|"café|"áéíóú|"ñ"|"á"|"aá"|señal|año 2026|日本|→ ok|café ☕|café con leche|word with accents café|café \\\\x1b'
found=$(
  {
    git ls-files -z 2>/dev/null \
      | grep -zE '\.(go|ya?ml|sh|ps1|md)$|(^|/)Makefile$' \
      | xargs -0 -r grep -lE "$accents" 2>/dev/null
    git ls-files -z 2>/dev/null \
      | grep -zE '\.(go|ya?ml|sh|ps1|md)$|(^|/)Makefile$' \
      | xargs -0 -r grep -liE "$pattern" 2>/dev/null
  } | sort -u | grep -vE '^scripts/verify\.sh$|^internal/i18n/es_[a-z0-9_]+\.go$' | xargs -r grep -niE "$accents|$pattern" 2>/dev/null \
  | grep -vE "$EXEMPT" || true
)
if [ -z "$found" ]; then
  ok "no Spanish found"
else
  bad "Spanish still present:"
  echo "$found" | head -25 | sed 's/^/    /'
  echo "    (total: $(echo "$found" | wc -l) line(s))"
fi

step "7. the installer script is valid POSIX sh"
# It is piped to `sh` on systems whose /bin/sh is dash or busybox ash, so a bash
# construct would break it exactly where nobody can debug it. Parsed here, not
# run: running it would download a release, which a verification run must not do.
if dash -n scripts/install.sh 2>/dev/null; then
  ok "parses as POSIX sh (dash)"
elif command -v dash >/dev/null 2>&1; then
  bad "scripts/install.sh is not valid dash syntax"
else
  sh -n scripts/install.sh && ok "parses as sh" || bad "scripts/install.sh does not parse"
fi

step "7a. the POSIX installer works end to end"
# Runs install.sh against a simulated release: it must refuse an unverifiable or
# forged release, honour the explicit override, and run nothing when truncated.
if sh_out="$(./scripts/verify-install-sh.sh 2>&1)"; then
  ok "$(printf '%s\n' "$sh_out" | tail -1)"
else
  bad "$(printf '%s\n' "$sh_out" | grep -E '^error' | head -3)"
fi

step "7b. the Windows installer works end to end"
# A different question from step 7: that one asks whether install.sh PARSES as POSIX sh,
# and this one RUNS install.ps1 against a simulated release and checks what it installed.
# A parse check cannot see a wrong asset name, a checksum compared against the wrong file,
# or - the failure this exists for - an `exit` that would close the caller's window under
# `irm | iex`.
set +e
ps1_out="$(./scripts/verify-install-ps1.sh 2>&1)"
ps1_rc=$?
set -e
case "$ps1_rc" in
  0) ok "$(printf '%s\n' "$ps1_out" | tail -1)" ;;
  2) printf '  skip  %s\n' "$(printf '%s\n' "$ps1_out" | grep '^SKIP' || echo 'skipped: no pwsh')" ;;
  *) bad "$(printf '%s\n' "$ps1_out" | grep -E '^error' | head -3)" ;;
esac

step "7c. the e2e scripts cannot overwrite a released artifact"
# This is a regression guard, not a style check. Both e2e scripts used to build
# their test binary straight into dist/motita-linux-<arch>, which is the path
# the CI uploads as the release asset — so every published binary was the test
# build, stamped version "e2e" instead of the tag. Nothing in the published
# names may be written by a test.
leak=0
for script in scripts/e2e.sh scripts/e2e-agent.sh; do
  # The guard checks the DESTINATION, not the spelling of the variable holding it.
  #
  # It used to flag any `-o "$SOMETHING"`, which failed both scripts on every run even
  # though both build under dist/.e2e/ and e2e-agent.sh even asserts it. A gate that cries
  # wolf is worse than no gate: it trains the reader to skip the line, and then it cannot
  # warn about the regression it was written for. What matters is where the variable
  # actually points, so that is what is resolved here.
  #
  # The variables that hold the safe directory, so a destination may be built from one of
  # them: e2e.sh spells it E2E_DIST and composes TEST_BINARY from it.
  safe="$(grep -oE '^[[:space:]]*[A-Z_][A-Z0-9_]*="?dist/\.e2e' "$script" | grep -oE '^[[:space:]]*[A-Z_][A-Z0-9_]*' | tr -d '[:space:]' | sort -u)"
  dests="$(grep -oE '\-o "\$[A-Z_][A-Z0-9_]*"' "$script" | grep -oE '\$[A-Z_][A-Z0-9_]*' | tr -d '$' | sort -u)"
  for v in $dests; do
    asg="$(grep -E "^[[:space:]]*$v=" "$script" | head -1)"
    under=0
    case "$asg" in *dist/.e2e*) under=1 ;; esac
    for s in $safe; do
      case "$asg" in *"\$$s"*|*"\${$s}"*) under=1 ;; esac
    done
    if [ "$under" -eq 0 ]; then
      bad "$script: -o \"\$$v\" is not assigned under dist/.e2e/ ($asg)"
      leak=$((leak+1))
    fi
  done
  # A literal destination may never name a published artifact.
  if grep -qE '\-o "?dist/(motita|mock)[^"]*"' "$script"; then
    bad "$script builds directly into a published path"
    leak=$((leak+1))
  fi
done
[ "$leak" -eq 0 ] && ok "both e2e scripts build only under dist/.e2e/"

step "7c. the Go floor is still a supported release"
# The logic lives in scripts/check-go-floor.sh, and the CI calls the same script: one
# implementation, two callers. Duplicating it here is how the two drift apart, and the
# version that matters (the one that fails the merge) is CI's.
if floor_out="$(sh scripts/check-go-floor.sh 2>&1)"; then
  ok "$floor_out"
else
  case "$?" in
    2) printf '  ..   %s: the support check did not run\n' "$floor_out" ;;
    *) bad "$floor_out" ;;
  esac
fi

# The same script as CI's hygiene job: the Node that release.yml sets up must satisfy the
# engines of every package in package-lock.json, or no release is ever published.
if ! command -v node >/dev/null 2>&1; then
  printf '  ..   the release Node check did not run: node is not installed\n'
elif rel_out="$(node scripts/check-release-node.mjs 2>&1)"; then
  ok "$rel_out"
else
  case "$?" in
    2) printf '  ..   %s: the release Node check did not run\n' "$rel_out" ;;
    *) bad "$rel_out" ;;
  esac
fi

step "8. end-to-end tests on linux"
# Every linux architecture the project publishes is exercised.
for arch in 386 amd64 arm arm64; do
  if ./scripts/e2e-agent.sh "$arch" >"$VERIFY_WORK/verify_e2e_agent_$arch.log" 2>&1; then
    ok "agent E2E on linux/$arch"
  else
    bad "agent E2E failed on linux/$arch (see $VERIFY_WORK/verify_e2e_agent_$arch.log)"
    tail -15 "$VERIFY_WORK/verify_e2e_agent_$arch.log" | sed 's/^/    /'
  fi
  if ./scripts/e2e.sh "$arch" >"$VERIFY_WORK/verify_e2e_$arch.log" 2>&1; then
    ok "E2E on linux/$arch"
  else
    bad "E2E failed on linux/$arch (see $VERIFY_WORK/verify_e2e_$arch.log)"
    tail -15 "$VERIFY_WORK/verify_e2e_$arch.log" | sed 's/^/    /'
  fi
done

step "8b. end-to-end test of the browser interface"
# Unlike the gateway's own e2e, this one runs in the gate: it needs no architecture matrix (the
# page is the same bytes everywhere and the HTTP surface does not vary), it uses a port of its
# own, and it is the only check that proves the DERIVED cookie authorises the API - which is the
# property the whole interface design rests on.
if ./scripts/e2e-webui.sh amd64 >$VERIFY_WORK/verify_e2e_webui.log 2>&1; then
  ok "web interface E2E on linux/amd64"
else
  bad "web interface E2E failed (see $VERIFY_WORK/verify_e2e_webui.log)"
  tail -20 $VERIFY_WORK/verify_e2e_webui.log | sed 's/^/    /'
fi

step "8c. the built binary stays under the ceiling"
# The ceiling was checked in CI only, and that gap hid a real regression: the binary
# crossed 10 MB with the web interface and the sidebar work merged, while this gate kept
# reporting a clean repository because nothing here measured it. CI still checks it per
# platform in the build matrix; this is the local half, so the failure shows up before the
# push rather than after it.
#
# It measures the HOST build (dist/motita), which is the one a contributor installs and
# runs. Cross-compiled binaries differ by a few hundred KB and CI covers those.
if [ ! -f dist/motita ]; then
  printf '  ..   dist/motita is not built yet (run: make build)\n'
  printf '       the ceiling is still checked in CI, per platform\n'
elif size_out="$(sh scripts/check-binary-size.sh dist/motita 2>&1)"; then
  ok "$size_out"
else
  case "$?" in
    2) printf '  ..   %s\n' "$size_out" ;;
    *) bad "$size_out" ;;
  esac
fi

step "8d. the sidebar's activity spinner, in a real browser"
# Four separate defects lived in this one element, and every one of them was invisible to a
# check that reads the markup: a class that emits no rule in this build (so the ring never
# turned), an in-flow element that pushed the row it sat on, an absolutely positioned element
# resolving against the sidebar instead of its own row, and a flag that outlived its turn.
# They are properties of the RENDERED page over TIME, so this drives a real browser, starts a
# run it can watch, and measures. It brings up its own gateway under its own HOME, so it never
# touches the conversations of whoever is running the gate.
./scripts/verify-spinner.sh >$VERIFY_WORK/verify_spinner.log 2>&1
spinner_rc=$?
if [ "$spinner_rc" -eq 0 ]; then
  ok "the spinner appears, turns and clears"
elif [ "$spinner_rc" -eq 2 ]; then
  # Exit 2 is "the tool this needs is not here", not "the feature is broken":
  # a machine without the browser must not report a red gate over a spinner.
  printf '  ..   skipped: %s\n' "$(head -1 $VERIFY_WORK/verify_spinner.log)"
else
  bad "the spinner check failed (see $VERIFY_WORK/verify_spinner.log)"
  tail -25 $VERIFY_WORK/verify_spinner.log | sed 's/^/    /'
fi

step "8d2. thinking drawer, kept steps, pinned inputs and checkpoints, in a real browser"
# The reasoning goes to the orange THINK drawer and never into the chat; the steps stay under
# their input after the answer and after a reload; the input of the turn on screen is pinned
# and hands over to the previous one; the ⋯ menu goes back, files included. Same harness and
# the same "exit 2 is skipped" convention as the spinner check.
./scripts/verify-checkpoints.sh >$VERIFY_WORK/verify_checkpoints.log 2>&1
cp_rc=$?
if [ "$cp_rc" -eq 0 ]; then
  ok "thinking in its drawer, steps kept, inputs pinned, checkpoints restore"
elif [ "$cp_rc" -eq 2 ]; then
  printf '  ..   skipped: %s\n' "$(head -1 $VERIFY_WORK/verify_checkpoints.log)"
else
  bad "the checkpoints check failed (see $VERIFY_WORK/verify_checkpoints.log)"
  tail -25 $VERIFY_WORK/verify_checkpoints.log | sed 's/^/    /'
fi

step "8d3. a big command output reaches the terminal whole, in a real browser"
# The agent reported a command's output through truncateMiddle(output, 800): a `grep` over a tree
# arrived in the chat and in the drawer as ~9 lines and a bare "[... middle omitted ...]", which
# reads as the command's whole output. Measured on the reader's own sessions: 49 kept steps carried
# that mark at exactly 829 bytes each.
./scripts/verify-grep-output.sh >$VERIFY_WORK/verify_grep_output.log 2>&1
go_rc=$?
if [ "$go_rc" -eq 0 ]; then
  ok "a 700-line command output arrives whole in the terminal drawer"
elif [ "$go_rc" -eq 2 ]; then
  printf '  ..   skipped: %s\n' "$(head -1 $VERIFY_WORK/verify_grep_output.log)"
else
  bad "the grep-output check failed (see $VERIFY_WORK/verify_grep_output.log)"
  tail -25 $VERIFY_WORK/verify_grep_output.log | sed 's/^/    /'
fi

step "8e. the published site resolves, installer included"
# The site is uploaded ON ITS OWN, so a reference that resolves because docs/ or
# web/public/ happens to sit beside the page is dead in production while looking
# perfect in a checkout. The pages workflow checks this before uploading, and this
# is the same check locally — the gate that runs on every commit should be the one
# that notices, not the deploy.
#
# The same script also holds the two halves of the install command together: that
# site/install.sh is shipped at all, and that it is byte-identical to
# scripts/install.sh. A reader copies that URL into their shell, so a copy that
# quietly diverged is a defect they experience first.
if site_out="$(./scripts/verify-site.sh site 2>&1)"; then
  ok "$site_out"
else
  bad "$site_out"
fi

step "8f. the site's text is legible over its own background image"
# A different question from every check above, and the one they all miss: an
# ancestor-walking contrast check stops at body's #0a0a0f, a colour the fixed
# illustration paints over, so it reports a comfortable pass against pixels
# nobody sees. Measured: the muted text read fine by that route and 2.05:1
# against the real background.
#
# Exit 2 is "skipped" (no browser, no probe venv), the same convention
# verify-spinner.sh uses - a contributor without a browser gets an honest skip
# instead of a red gate about a feature that is fine.
set +e
contrast_out="$(./scripts/verify-site-contrast.sh 2>&1)"
contrast_rc=$?
case "$contrast_rc" in
  0) ok "$(printf '%s\n' "$contrast_out" | grep 'worst ratio' || echo 'measured')" ;;
  2) printf '  skip  %s\n' "$(printf '%s\n' "$contrast_out" | grep '^SKIP' || echo 'skipped: no browser or probe venv')" ;;
  *) bad "$(printf '%s\n' "$contrast_out" | grep -E 'FAIL|VERDICT' | head -5)" ;;
esac

step "8g. the Markdown an answer is rendered with, in a real browser"
# Every defect this covers is invisible in the markup: a diagram whose source attribute
# was emptied by the sanitizer (its source contained `-->`, which SAFE_FOR_XML reacts
# to), a diagram whose labels never reached the SVG while its boxes and arrows did, and
# a formula whose raw LaTeX was printed under the typeset one. Each of those renders
# shapes that read as correct, so the check drives a browser and measures the page.
#
# It brings up its own gateway under its own HOME and seeds the conversation itself, so
# it never touches the conversations of whoever is running the gate.
#
# Exit 2 is "skipped" (no browser, no probe venv), the same convention the spinner and
# modal-blur checks use - a contributor without a browser gets an honest skip instead of
# a red gate about a feature that is fine.
set +e
markdown_out="$(./scripts/verify-markdown.sh 2>&1)"
markdown_rc=$?
set -e
case "$markdown_rc" in
  0) ok "$(printf '%s\n' "$markdown_out" | grep '^VERDICT:' | tail -1 | sed 's/^VERDICT: //')" ;;
  2) printf '  skip  %s\n' "$(printf '%s\n' "$markdown_out" | grep '^SKIP' || echo 'skipped: no browser or probe venv')" ;;
  *) bad "the Markdown rendering check failed (see the run above)"
     printf '%s\n' "$markdown_out" | grep -E '^  FAIL|^    FAIL' | head -8 | sed 's/^/    /' ;;
esac

step "8h. the audit-report anchor catches a fabricated or incomplete report"
# Case 4 (configs/cases/4-audit.yaml) lets scripts/verify-audit-report.sh decide that an audit
# is done. An anchor that accepts everything is the failure this architecture exists to prevent,
# so the script proves its own checks bite: one good report passes, and each defect is rejected.
if audit_out="$(sh scripts/verify-audit-report.sh --selftest 2>&1)"; then
  ok "$(printf '%s\n' "$audit_out" | grep '^SELFTEST OK')"
else
  bad "the audit-report anchor failed its self-test"
  printf '%s\n' "$audit_out" | grep 'SELFTEST FAIL' | head -5 | sed 's/^/    /'
fi

printf '\n========================================\n'
if [ "$failures" -eq 0 ]; then
  echo "VERIFICATION PASSED: the repository is clean, tested and functional."
else
  echo "VERIFICATION FAILED: $failures check(s) did not pass."
fi
exit "$failures"
