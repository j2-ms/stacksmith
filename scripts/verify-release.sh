#!/usr/bin/env bash
# Run from a trusted checkout. Never source or execute files from the download.
set -euo pipefail
export LC_ALL=C
unset CDPATH

die() { printf 'Verification failed: %s\n' "$*" >&2; exit 1; }
[[ $# == 3 ]] || die 'usage: verify-release.sh vX.Y.Z REVIEWED_COMMIT DOWNLOAD_DIRECTORY'
tag=$1
commit=$2
directory=$3
[[ "$tag" =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]] || die 'expected a stable vX.Y.Z tag'
[[ "$commit" =~ ^[0-9a-f]{40}$ ]] || die 'expected the full, independently reviewed commit SHA'
[[ -d "$directory" && ! -L "$directory" ]] || die 'use a real download directory'
identity="https://github.com/MichaelSchmidle/stacksmith-core/.github/workflows/release.yml@refs/tags/$tag"
cosign_path=$(type -P cosign) || die 'install and verify Cosign first'
[[ "$cosign_path" == /* ]] || die 'use a trusted absolute PATH for Cosign'
cd -- "$directory"
for file in SHA256SUMS stacksmith-linux-amd64 stacksmith-linux-arm64; do
  for item in "$file" "$file.sigstore.json"; do
    [[ -f "$item" && ! -L "$item" && -s "$item" ]] || die "missing or unsafe file $item"
  done
  "$cosign_path" verify-blob --bundle "$file.sigstore.json" \
    --certificate-identity "$identity" \
    --certificate-oidc-issuer https://token.actions.githubusercontent.com \
    --certificate-github-workflow-sha "$commit" \
    --certificate-github-workflow-trigger workflow_dispatch "$file" ||
    die "signature or workflow identity mismatch for $file"
done
# Compare against a fixed list. Never interpret arbitrary paths in a checksum file.
sha256sum stacksmith-linux-amd64 stacksmith-linux-arm64 | cmp - SHA256SUMS ||
  die 'unexpected file list or checksum mismatch'
printf 'Verified Stacksmith Core %s, commit %s, Linux amd64 and arm64.\n' "$tag" "$commit"
