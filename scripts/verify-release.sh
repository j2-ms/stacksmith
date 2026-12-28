#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Published as install.sh and embedded in the CLI. Verify this script first.
# Only --install executes a binary, after every signature and checksum passes.
set -euo pipefail
export LC_ALL=C
unset CDPATH
umask 077

die() { printf 'Verification failed: %s\n' "$*" >&2; exit 1; }
trusted() {
  local permissions
  [[ ! -L $1 && $(stat -c %u "$1") == 0 ]] || return 1
  permissions=$(stat -c %a "$1") || return 1
  (( (8#$permissions & $2) == 0 ))
}
mode=verify
case ${1:-} in
  --install) mode=install; shift ;;
  --download) mode=download; shift ;;
esac
if [[ $mode == install ]]; then
  [[ $# == 2 ]] || die 'usage: install.sh --install vX.Y.Z REVIEWED_COMMIT'
else
  [[ $# == 3 ]] || die 'usage: verify-release.sh [--download] vX.Y.Z REVIEWED_COMMIT DIRECTORY'
fi
tag=$1
commit=$2
directory=${3:-}
[[ "$tag" =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]] || die 'expected a stable vX.Y.Z tag'
[[ "$commit" =~ ^[0-9a-f]{40}$ ]] || die 'expected the full, independently reviewed commit SHA'
identity="https://github.com/j2-ms/stacksmith/.github/workflows/release.yml@refs/tags/$tag"
files=(SHA256SUMS stacksmith-linux-amd64 stacksmith-linux-arm64)
if [[ $mode == install ]]; then
  export PATH=/usr/bin:/bin
  [[ $EUID == 0 ]] || die 'first installation requires an authorized Linux administrator'
  case $(uname -sm) in
    'Linux x86_64') arch=amd64 ;;
    'Linux aarch64'|'Linux arm64') arch=arm64 ;;
    *) die 'only Linux amd64 and arm64 releases are supported' ;;
  esac
  for parent in / /usr /usr/local /usr/local/bin; do
    if [[ ! -d $parent ]] || ! trusted "$parent" 0022; then
      die "unsafe installation directory $parent"
    fi
  done
  destination=/usr/local/bin/stacksmith
  [[ ! -e $destination && ! -L $destination ]] || die 'installation already exists; use stacksmith update cli'
  export PATH=/usr/local/bin:/usr/bin:/bin
  directory=$(mktemp -d /usr/local/bin/.stacksmith-install.XXXXXXXX)
  trap 'rm -rf -- "$directory"' EXIT
elif [[ $mode == download ]]; then
  mkdir -m 0700 -- "$directory" || die 'choose a new download directory under a trusted parent'
fi
[[ -d "$directory" && ! -L "$directory" ]] || die 'use a real download directory'
cosign_path=$(type -P cosign) || die 'install and verify Cosign first'
[[ "$cosign_path" == /* ]] || die 'use a trusted absolute PATH for Cosign'
if [[ $mode != verify && $EUID == 0 ]]; then
  if [[ ! -f $cosign_path ]] || ! trusted "$cosign_path" 06022; then
    die 'expected a trusted root-owned Cosign executable'
  fi
fi
cd -- "$directory"
for file in "${files[@]}"; do
  for item in "$file" "$file.sigstore.json"; do
    if [[ $mode != verify ]]; then
      case $item in
        SHA256SUMS) limit=1024 ;;
        *.sigstore.json) limit=4194304 ;;
        *) limit=67108864 ;;
      esac
      curl -q --proto '=https' --proto-redir '=https' --fail --silent --show-error --location \
        --connect-timeout 15 --max-time 90 --max-filesize "$limit" --output "$item" \
        "https://github.com/j2-ms/stacksmith/releases/download/$tag/$item" || die "cannot download $item"
    fi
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
if [[ $mode == install ]]; then
  binary=./stacksmith-linux-$arch
  expected=$(sha256sum "$binary")
  chown 0:0 "$binary"
  chmod 0755 "$binary"
  version=$(timeout -k 5 15 "$binary" --json --version) || die 'release binary did not start'
  [[ "$version" == "{\"schemaVersion\":1,\"version\":\"$tag\"}" ]] || die 'unexpected release version'
  [[ -f $binary && ! -L $binary && $(sha256sum "$binary") == "$expected" ]] || die 'staged binary changed'
  # Same filesystem, no overwrite, even if another installation won the race.
  sync "$binary"
  ln -T -- "$binary" "$destination"
  sync /usr/local/bin
  printf 'Installed %s at %s.\n' "$tag" "$destination"
fi
