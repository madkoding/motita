#!/bin/sh
# Run the Windows installer END TO END against a simulated release.
#
# Why a real execution and not a parse: the installer's whole job is a network round
# trip, a checksum, a file move and a PATH edit, and every one of those is invisible to a
# syntax check. The measured failure mode this exists for is `exit` inside `irm | iex`,
# which ends the CALLER's PowerShell session - a failed download would close the user's
# window - plus the ordinary ones: a wrong asset name, a checksum compared against the
# wrong file, an install that leaves a half-installed binary behind.
#
# The release is served over HTTP from a directory this script builds, so nothing is
# downloaded from GitHub and no release has to exist. pwsh is what GitHub's ubuntu-latest
# image already ships (PowerShell 7.6.6), which is why this runs on the same runner as
# everything else instead of needing a Windows job.
#
# PROCESSOR_ARCHITECTURE is set to AMD64 below ON PURPOSE: this script runs on Linux,
# where the variable does not exist, and the installer refuses to guess an architecture.
# Setting it is what makes the amd64 path - the one almost every Windows user takes -
# the path under test. The arm64 and 386 branches are covered by the same mechanism and
# are exercised by hand; see the comment on the amd64 assertion.
#
# Exit codes: 0 the installer installed the right file and refused a corrupt one
#             1 a check failed
#             2 cannot run here (no pwsh) - a skip, not a defect.
set -eu

REPO="$(cd "$(dirname "$0")/.." && pwd)"
PWSH="${PWSH:-$(command -v pwsh || true)}"
[ -n "$PWSH" ] || PWSH="$(command -v powershell || true)"

# An explicit PWSH that is not there is a SKIP, not a failure: the usual reason is a
# machine without PowerShell, and reporting that as a broken installer would be a gate
# that lies about what it checked.
if [ -z "$PWSH" ] || ! command -v "$PWSH" >/dev/null 2>&1; then
  echo "SKIP: no pwsh (set PWSH=... to the one on this machine)"
  exit 2
fi

# --- 0. the static rules, FIRST ----------------------------------------------
# These run before anything else so that a violation names itself. The `exit` rule in
# particular is caught by the end-to-end run too - an exiting installer fails the happy
# path - but that reports "the installer failed on a good release", which sends the reader
# looking for a download problem instead of at the one line that is wrong.
#
# `exit` inside `irm | iex` ends the CALLER's session. Measured: the caller never regains
# control and its remaining lines never run. A failed download would close the user's
# window.
if grep -qE '^[[:space:]]*exit\b|\bexit [0-9]' "$REPO/scripts/install.ps1"; then
  echo "error: install.ps1 uses exit; under 'irm | iex' that closes the user's window"
  exit 1
fi
# ASCII only: it is fetched and evaluated in one process, and a non-ASCII byte is how a
# pipe-to-interpreter fails for the people who cannot debug it.
if LC_ALL=C grep -qP '[^\x00-\x7F]' "$REPO/scripts/install.ps1"; then
  echo "error: install.ps1 contains non-ASCII characters"
  exit 1
fi

PORT="${PS1_PORT:-8899}"
WORK="$(mktemp -d "${TMPDIR:-/tmp}/motita-ps1.XXXXXX")"
SRV_PID=""
cleanup() {
  rm -rf "$WORK"
  [ -n "$SRV_PID" ] && kill "$SRV_PID" 2>/dev/null || true
}
trap cleanup EXIT INT TERM

# --- 1. a release shaped exactly like the real one ---------------------------
mkdir -p "$WORK/rel"
for arch in 386 amd64 arm64; do
  printf 'MZ motita windows %s\n' "$arch" > "$WORK/rel/motita-windows-$arch.exe"
done
# Sorted by name, the way ci.yml builds it: the installer has to find its entry wherever
# in the file it sits.
(cd "$WORK/rel" && sha256sum * | sort -k2 > SHA256SUMS)
# "latest" is the release the API names, v9.9.9. Both URL shapes serve the same files.
printf '{\n  "tag_name": "v9.9.9"\n}\n' > "$WORK/rel/latest.json"
ln -s . "$WORK/rel/v9.9.9"
ln -s . "$WORK/rel/latest"

(cd "$WORK/rel" && exec python3 -m http.server "$PORT" --bind 127.0.0.1) \
  >"$WORK/httpd.log" 2>&1 &
SRV_PID=$!
for _ in $(seq 1 40); do
  curl -sf -o /dev/null "http://127.0.0.1:$PORT/SHA256SUMS" && break
  sleep 0.25
done
curl -sf -o /dev/null "http://127.0.0.1:$PORT/SHA256SUMS" || {
  echo "error: the mock release is not being served on $PORT"
  exit 1
}

# --- 2. the installer, with only its release base redirected -----------------
# The ONLY edits are the base URL and the embedded release key, blanked because the mock
# release cannot be signed by it. Everything else - the asset name it builds, the checksum
# it compares, the directory it writes - is the script that ships.
sed "s#https://github.com/\$Repo/releases/latest/download#http://127.0.0.1:$PORT/latest#; \
     s#https://github.com/\$Repo/releases/download/\$Version#http://127.0.0.1:$PORT/\$Version#; \
     s#https://api.github.com/repos/\$Repo/releases/latest#http://127.0.0.1:$PORT/latest.json#; \
     s#^\$ReleasePublicKey = '.*'#\$ReleasePublicKey = ''#" \
  "$REPO/scripts/install.ps1" > "$WORK/install-mock.ps1"
if ! grep -q "^\$ReleasePublicKey = ''" "$WORK/install-mock.ps1"; then
  echo "error: the embedded release key was not blanked; this check is not testing what it says"
  exit 1
fi
if [ "$(grep -c "http://127.0.0.1:$PORT" "$WORK/install-mock.ps1")" -ne 3 ]; then
  echo "error: the release base was not redirected; this check is not testing what it says"
  exit 1
fi

# --- 3. the happy path -------------------------------------------------------
export MOTITA_INSTALL_DIR="$WORK/dest"
export PROCESSOR_ARCHITECTURE=AMD64
if ! out="$("$PWSH" -NoProfile -File "$WORK/install-mock.ps1" 2>&1)"; then
  echo "error: the installer failed on a good release:"
  printf '%s\n' "$out" | sed 's/^/    /'
  exit 1
fi
printf '%s\n' "$out" | grep -q 'checksum: ok' || {
  echo "error: the installer did not report a verified checksum:"
  printf '%s\n' "$out" | sed 's/^/    /'
  exit 1
}
# The RIGHT binary, not merely a binary: the mock files differ, so a wrong architecture is
# a wrong file. This is the assertion that the ARCHITEW6432 rule and the asset name are
# both right, and it is the reason a plausible-looking install counts for nothing.
if ! cmp -s "$WORK/rel/motita-windows-amd64.exe" "$WORK/dest/motita.exe"; then
  echo "error: the installed binary is not the amd64 asset the release carries"
  exit 1
fi
echo "the installer downloads, verifies and installs the amd64 asset"

# --- 3a. "latest" is pinned to one tag for every file ------------------------
# GitHub resolves releases/latest/download on each request, so a release published
# mid-install mixed two releases and read as a corrupt download.
printf '%s\n' "$out" | grep -q 'from:   v9.9.9' || {
  echo "error: latest was not resolved to the API's tag:"
  printf '%s\n' "$out" | sed 's/^/    /'
  exit 1
}
if grep -q 'GET /latest/' "$WORK/httpd.log" || ! grep -q 'GET /v9.9.9/SHA256SUMS ' "$WORK/httpd.log"; then
  echo "error: the files did not all come from the pinned tag:"
  sed 's/^/    /' "$WORK/httpd.log"
  exit 1
fi
echo "the installer takes every file from one tag"

# --- 3b. the 32-bit-PowerShell-on-64-bit-Windows case ------------------------
# 32-bit PowerShell reports x86 and the REAL architecture in ARCHITEW6432. Without that
# rule a 64-bit machine is handed the 32-bit binary, which RUNS - so the mistake is
# invisible until something needs the address space. Asserted because this is a rule that
# cannot be reasoned about from reading the code on Linux.
rm -rf "$WORK/dest"
if ! out="$(PROCESSOR_ARCHITECTURE=x86 PROCESSOR_ARCHITEW6432=AMD64 \
      "$PWSH" -NoProfile -File "$WORK/install-mock.ps1" 2>&1)"; then
  echo "error: the installer failed when a 32-bit PowerShell reports the real architecture:"
  printf '%s\n' "$out" | sed 's/^/    /'
  exit 1
fi
if ! cmp -s "$WORK/rel/motita-windows-amd64.exe" "$WORK/dest/motita.exe"; then
  echo "error: 32-bit PowerShell on 64-bit Windows got the WRONG binary (expected amd64)"
  exit 1
fi
echo "the installer prefers ARCHITEW6432, so a 32-bit shell still gets the 64-bit binary"

# --- 3c. a failed copy puts the previous binary back -------------------------
# The old motita.exe is moved aside before the copy. A copy that fails (a full disk, an
# antivirus lock) used to leave only motita.exe.old. A Copy-Item function in the caller
# shadows the cmdlet, which is how the failure is played here.
printf 'MZ old build\n' > "$WORK/dest/motita.exe"
if out="$("$PWSH" -NoProfile -Command 'function Copy-Item { throw "simulated: disk full" }; & "'"$WORK/install-mock.ps1"'"' 2>&1)"; then
  echo "error: the installer SUCCEEDED although the copy failed"
  exit 1
fi
printf '%s\n' "$out" | grep -q 'simulated: disk full' || {
  echo "error: the installer failed, but not on the copy:"
  printf '%s\n' "$out" | sed 's/^/    /'
  exit 1
}
if [ "$(cat "$WORK/dest/motita.exe" 2>/dev/null)" != "MZ old build" ] || [ -e "$WORK/dest/motita.exe.old" ]; then
  echo "error: a failed copy did not put the previous binary back:"
  ls -la "$WORK/dest" | sed 's/^/    /'
  printf '%s\n' "$out" | sed 's/^/    /'
  exit 1
fi
echo "a failed copy puts the previous binary back"

# --- 4. the failure path, and that it leaves nothing behind ------------------
rm -rf "$WORK/dest"
sed -i 's/^[0-9a-f]\{64\}  motita-windows-amd64.exe/deadbeef00000000000000000000000000000000000000000000000000000000  motita-windows-amd64.exe/' \
  "$WORK/rel/SHA256SUMS"
grep -q '^deadbeef' "$WORK/rel/SHA256SUMS" || {
  echo "error: the corrupt checksum fixture did not land; the failure path is not being tested"
  exit 1
}
if out="$("$PWSH" -NoProfile -File "$WORK/install-mock.ps1" 2>&1)"; then
  echo "error: the installer SUCCEEDED on a corrupt checksum"
  exit 1
fi
printf '%s\n' "$out" | grep -q 'checksum mismatch' || {
  echo "error: the installer failed, but not because of the checksum:"
  printf '%s\n' "$out" | sed 's/^/    /'
  exit 1
}
if [ -e "$WORK/dest/motita.exe" ]; then
  echo "error: a failed install left a binary behind"
  exit 1
fi
echo "the installer refuses a corrupt download and installs nothing"

# --- 4b. a release WITHOUT checksums is refused, unless overridden ------------
# It used to warn and install anyway: an unverifiable download went on the PATH.
rm -rf "$WORK/dest"
rm -f "$WORK/rel/SHA256SUMS"
if out="$("$PWSH" -NoProfile -File "$WORK/install-mock.ps1" 2>&1)"; then
  echo "error: the installer SUCCEEDED on a release without SHA256SUMS"
  exit 1
fi
printf '%s\n' "$out" | grep -q 'cannot be verified' || {
  echo "error: the installer failed, but not because the release is unverifiable:"
  printf '%s\n' "$out" | sed 's/^/    /'
  exit 1
}
if [ -e "$WORK/dest/motita.exe" ]; then
  echo "error: a refused install left a binary behind"
  exit 1
fi
if ! out="$(MOTITA_INSECURE_SKIP_VERIFY=1 "$PWSH" -NoProfile -File "$WORK/install-mock.ps1" 2>&1)"; then
  echo "error: MOTITA_INSECURE_SKIP_VERIFY=1 did not let the install through:"
  printf '%s\n' "$out" | sed 's/^/    /'
  exit 1
fi
printf '%s\n' "$out" | grep -q 'UNVERIFIED' || {
  echo "error: the override installed without saying the download is unverified"
  exit 1
}
echo "the installer refuses an unverifiable release unless MOTITA_INSECURE_SKIP_VERIFY=1"

# --- 4c. with a key but no OpenSSL 3, fail closed unless overridden ----------
# It used to skip the signature and install on the checksum alone, which is what nearly
# every Windows machine (no OpenSSL on the PATH) got. The PATH is cut down to pwsh's own
# directory so no openssl is found; Program Files and LOCALAPPDATA do not exist here.
(cd "$WORK/rel" && sha256sum motita-* | sort -k2 > SHA256SUMS)
rm -rf "$WORK/dest"
sed "s#^\$ReleasePublicKey = ''#\$ReleasePublicKey = 'placeholder-key'#" \
  "$WORK/install-mock.ps1" > "$WORK/install-keyed.ps1"
PWSH_REAL="$(readlink -f "$(command -v "$PWSH")")"
nossl() {
  env PATH="$(dirname "$PWSH_REAL")" "$PWSH_REAL" -NoProfile -File "$WORK/install-keyed.ps1" 2>&1
}
if out="$(nossl)"; then
  echo "error: the installer SUCCEEDED without OpenSSL 3 while a key is set"
  exit 1
fi
printf '%s\n' "$out" | grep -q 'no OpenSSL 3' || {
  echo "error: the refusal does not name OpenSSL:"
  printf '%s\n' "$out" | sed 's/^/    /'
  exit 1
}
if [ -e "$WORK/dest/motita.exe" ]; then
  echo "error: a refused install left a binary behind"
  exit 1
fi
if ! out="$(MOTITA_INSECURE_SKIP_VERIFY=1 nossl)"; then
  echo "error: MOTITA_INSECURE_SKIP_VERIFY=1 did not let the install through without OpenSSL:"
  printf '%s\n' "$out" | sed 's/^/    /'
  exit 1
fi
printf '%s\n' "$out" | grep -q 'UNVERIFIED' || {
  echo "error: the override installed without saying the download is unverified"
  exit 1
}
echo "without OpenSSL 3 the installer refuses a keyed release unless MOTITA_INSECURE_SKIP_VERIFY=1"
# With an OpenSSL 3 on the PATH it is found and used: the mock release has no signature, so
# the refusal moves on to SHA256SUMS.sig.
if command -v openssl >/dev/null 2>&1 && openssl pkeyutl -help 2>&1 | grep -q -- -rawin; then
  rm -rf "$WORK/dest"
  if out="$("$PWSH" -NoProfile -File "$WORK/install-keyed.ps1" 2>&1)"; then
    echo "error: the installer SUCCEEDED on an unsigned release while a key is set"
    exit 1
  fi
  printf '%s\n' "$out" | grep -q 'SHA256SUMS.sig is not available' || {
    echo "error: the OpenSSL on the PATH was not used:"
    printf '%s\n' "$out" | sed 's/^/    /'
    exit 1
  }
  echo "the installer uses the OpenSSL 3 on the PATH and refuses an unsigned release"

  # Signed by a key of our own, the version in what is signed must be the one asked for.
  openssl genpkey -algorithm ed25519 -out "$WORK/key.pem" 2>/dev/null
  pub="$(openssl pkey -in "$WORK/key.pem" -pubout | sed '1d;$d' | tr -d '\n')"
  sed "s#^\$ReleasePublicKey = ''#\$ReleasePublicKey = '$pub'#" "$WORK/install-mock.ps1" > "$WORK/install-signed.ps1"
  for named in v9.9.9 v1.0.0; do
    (cd "$WORK/rel" && { echo "# motita $named"; sha256sum motita-* | sort -k2; } > SHA256SUMS)
    openssl pkeyutl -sign -inkey "$WORK/key.pem" -rawin -in "$WORK/rel/SHA256SUMS" -out "$WORK/rel/SHA256SUMS.sig"
    rm -rf "$WORK/dest"
    out="$("$PWSH" -NoProfile -File "$WORK/install-signed.ps1" 2>&1)" && ended=yes || ended=no
    case "$named $ended" in
      "v9.9.9 yes") printf '%s\n' "$out" | grep -q 'signature: ok (v9.9.9)' ;;
      "v1.0.0 no") printf '%s\n' "$out" | grep -q 'signed for v1.0.0, not for v9.9.9' ;;
      *) false ;;
    esac || {
      echo "error: a release signed for $named, asked for v9.9.9:"
      printf '%s\n' "$out" | sed 's/^/    /'
      exit 1
    }
  done
  rm -f "$WORK/rel/SHA256SUMS.sig"
  echo "the installer refuses a signed release that is not the one asked for"
fi

# --- 5. and it stays runnable under irm | iex ---------------------------------
# The static rules ran at the top (step 0). This asserts the thing they cannot: that the
# SHIPPED script, invoked the way the site tells people to invoke it, installs the right
# file and leaves the caller's session alive afterwards.
#
# The checksums are rebuilt first: step 4 deliberately corrupted them, and running this
# against a corrupt release would test the failure path a second time.
(cd "$WORK/rel" && sha256sum motita-* | sort -k2 > SHA256SUMS)
rm -rf "$WORK/dest"
cp "$WORK/install-mock.ps1" "$WORK/rel/payload.ps1"
if ! out="$(PROCESSOR_ARCHITECTURE=AMD64 "$PWSH" -NoProfile -Command '
      Write-Host "caller: BEFORE"
      irm "http://127.0.0.1:'"$PORT"'/payload.ps1" | iex
      Write-Host "caller: AFTER"
      Write-Host "caller: preference=$ErrorActionPreference"
      $Leaked = @(Get-Command Say, Fail, Find-OpenSsl -ErrorAction SilentlyContinue) +
                @(Get-Variable Target, Asset, OnPath -ErrorAction SilentlyContinue)
      Write-Host "caller: leaked=$($Leaked.Name -join ",")"' 2>&1)"; then
  echo "error: 'irm | iex' failed:"
  printf '%s\n' "$out" | sed 's/^/    /'
  exit 1
fi
printf '%s\n' "$out" | grep -q 'caller: AFTER' || {
  echo "error: the caller's session did NOT survive 'irm | iex'; the installer ended it"
  printf '%s\n' "$out" | sed 's/^/    /'
  exit 1
}
# Serving it as application/octet-stream is what GitHub Pages does for .ps1 (ps1 is absent
# from mime-db), so the pipe-to-interpreter path is exercised under the content type the
# real URL will use.
if ! cmp -s "$WORK/rel/motita-windows-amd64.exe" "$WORK/dest/motita.exe"; then
  echo "error: 'irm | iex' did not install the amd64 asset"
  exit 1
fi
echo "the installer works through 'irm | iex' and leaves the caller's session alive"
# Invoke-Expression runs text in the caller's scope. The installer's 'Stop' preference
# turned every later error in that window into a terminating one, and its functions and
# variables shadowed the user's own.
printf '%s\n' "$out" | grep -qx 'caller: preference=Continue' && printf '%s\n' "$out" | grep -qx 'caller: leaked=' || {
  echo "error: 'irm | iex' left the installer's preference, functions or variables in the session:"
  printf '%s\n' "$out" | grep '^caller:' | sed 's/^/    /'
  exit 1
}
echo "the installer leaves the caller's session as it was"

echo "VERDICT: the Windows installer works end to end against a simulated release"
