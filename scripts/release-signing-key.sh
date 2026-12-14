#!/bin/sh
# Generate the ed25519 key pair that signs every release's SHA256SUMS.
#
# Run it ONCE, by a maintainer, on a trusted machine (`make release-key`). It
# writes the pair OUTSIDE the repository and prints what to do with each half:
#
#   - the PRIVATE key becomes the RELEASE_SIGNING_KEY repository secret, which
#     the release job in .github/workflows/ci.yml signs SHA256SUMS with. It is
#     never committed (.gitignore also ignores *.pem and *.key);
#   - the PUBLIC key (one base64 line) is pasted into ReleasePublicKey in
#     internal/updater/updater.go, RELEASE_PUBLIC_KEY in scripts/install.sh and
#     $ReleasePublicKey in scripts/install.ps1 (then copied to site/).
#
# ROTATING an existing key: do NOT swap the secret and ReleasePublicKey at once.
# Installed copies only trust the keys they embed, so they would refuse every
# release signed with the new one (what happened at v5.26.0). Paste the new
# public key into NextReleasePublicKey first and release (still signed with the
# old secret); only later store the new secret and move the key into
# ReleasePublicKey and the installers. internal/updater/updater.go has the steps.
#
# Until the public key is embedded, the updater and the installers keep the
# checksum-only behaviour; once it is, an unsigned release is refused.
#
# Usage: scripts/release-signing-key.sh [output-directory]
# Needs OpenSSL 3 (ed25519). Exit codes: 0 generated · 1 failed.
set -eu

out="${1:-$(mktemp -d "${TMPDIR:-/tmp}/motita-release-key.XXXXXX")}"
repo="$(cd "$(dirname "$0")/.." && pwd)"
case "$(cd "$out" 2>/dev/null && pwd || echo "$out")/" in
	"$repo"/*) printf 'error: refusing to write a private key inside the repository (%s)\n' "$out" >&2; exit 1 ;;
esac

command -v openssl >/dev/null 2>&1 || { echo "error: openssl is not installed" >&2; exit 1; }
mkdir -p "$out"
umask 077
key="$out/release-signing-key.pem"
[ ! -e "$key" ] || { printf 'error: %s already exists; not overwriting a key\n' "$key" >&2; exit 1; }
openssl genpkey -algorithm ed25519 -out "$key"
pub="$(openssl pkey -in "$key" -pubout | sed '1d;$d' | tr -d '\n')"

cat <<EOF
Private key: $key
  Store it as the repository secret (now for a first key; only at step 2 of a
  rotation, so keep the file safe until then), then delete the file:
    gh secret set RELEASE_SIGNING_KEY < "$key"
    rm -f "$key"

First key? Paste the public key into the three files below, then commit.
Rotating? Paste it ONLY into NextReleasePublicKey in internal/updater/updater.go,
release, and keep the old secret until users have updated (see that file).

Public key:

  $pub

  internal/updater/updater.go   const ReleasePublicKey = "$pub"
  scripts/install.sh            RELEASE_PUBLIC_KEY="$pub"
  scripts/install.ps1           \$ReleasePublicKey = '$pub'
  cp scripts/install.sh site/install.sh && cp scripts/install.ps1 site/install.ps1
EOF
