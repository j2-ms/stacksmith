#!/usr/bin/env bash
# Offline tests for argument handling and identity policy. Only the release
# workflow exercises actual keyless signing with short-lived GitHub OIDC.
set -euo pipefail
export LC_ALL=C
umask 077
verify="$PWD/scripts/verify-release.sh"
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
target="$work/download space"
mkdir "$target"
sha=0123456789012345678901234567890123456789
tag=v1.2.3
export PATH="$work:$PATH"
cat > "$work/cosign" <<'MOCK'
#!/usr/bin/env bash
set -euo pipefail
[[ $# == 12 && "$1" == verify-blob && "$2" == --bundle && "$3" == "${12}.sigstore.json" ]]
[[ "$4" == --certificate-identity && "$5" == https://github.com/j2-ms/stacksmith/.github/workflows/release.yml@refs/tags/v1.2.3 ]]
[[ "$6" == --certificate-oidc-issuer && "$7" == https://token.actions.githubusercontent.com ]]
[[ "$8" == --certificate-github-workflow-sha && "$9" == 0123456789012345678901234567890123456789 ]]
[[ "${10}" == --certificate-github-workflow-trigger && "${11}" == workflow_dispatch ]]
[[ "$(cat -- "$3")" == "${12}" ]]
MOCK
chmod 700 "$work/cosign"
(
  cd "$target"
  for name in stacksmith-linux-amd64 stacksmith-linux-arm64 SHA256SUMS; do
    printf '%s\n' "$name" > "$name"
    printf '%s\n' "$name" > "$name.sigstore.json"
  done
  sha256sum stacksmith-linux-amd64 stacksmith-linux-arm64 > SHA256SUMS
)
reject() {
  if bash "$verify" "$@" > /dev/null 2>&1; then echo 'accepted invalid input' >&2; exit 1; fi
}
bash "$verify" "$tag" "$sha" "$target"
reject
reject v01.2.3 "$sha" "$target"
reject v1.2.4 "$sha" "$target"
reject v1.2.3-rc.1 "$sha" "$target"
reject "$tag" 1234 "$target"
reject "$tag" 0123456789012345678901234567890123456788 "$target"
reject "$tag" "$sha" "$target" unexpected
for name in SHA256SUMS stacksmith-linux-amd64 stacksmith-linux-arm64; do
  printf 'tampered\n' > "$target/$name.sigstore.json"
  reject "$tag" "$sha" "$target"
  printf '%s\n' "$name" > "$target/$name.sigstore.json"
done
cp "$target/SHA256SUMS" "$work/saved"
tac "$work/saved" > "$target/SHA256SUMS"
reject "$tag" "$sha" "$target"
cp "$work/saved" "$target/SHA256SUMS"
printf 'malicious checksum line\n' >> "$target/SHA256SUMS"
reject "$tag" "$sha" "$target"
cp "$work/saved" "$target/SHA256SUMS"
printf 'modified binary\n' >> "$target/stacksmith-linux-arm64"
reject "$tag" "$sha" "$target"
printf 'stacksmith-linux-arm64\n' > "$target/stacksmith-linux-arm64"
bash "$verify" "$tag" "$sha" "$target"
export FIXTURE="$target"
cat > "$work/curl" <<'MOCK'
#!/usr/bin/env bash
set -euo pipefail
[[ "$1 $2 $3 $4 $5" == "-q --proto =https --proto-redir =https" ]]
[[ "${@: -3:1}" == --output ]]
file=${@: -2:1}
[[ "${!#}" == "https://github.com/j2-ms/stacksmith/releases/download/v1.2.3/$file" ]]
cp -- "$FIXTURE/$file" "$file"
MOCK
chmod 700 "$work/curl"
bash "$verify" --download "$tag" "$sha" "$work/new release"
reject --download "$tag" "$sha" "$work/new release"
reject --download "$tag" "$sha" "$target"
reject --download 'v1.2.3/../other' "$sha" "$work/not-created"
[[ ! -e "$work/not-created" ]]
mv "$target/stacksmith-linux-amd64.sigstore.json" "$work/missing"
reject --download "$tag" "$sha" "$work/incomplete"
mv "$work/missing" "$target/stacksmith-linux-amd64.sigstore.json"
if [[ $(uname -s) == Linux ]]; then
  mv "$target/SHA256SUMS" "$work/original"
  ln -s "$work/original" "$target/SHA256SUMS"
  reject "$tag" "$sha" "$target"
fi
