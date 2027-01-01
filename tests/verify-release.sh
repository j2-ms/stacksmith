#!/usr/bin/env bash
# Offline tests for argument handling and identity policy. Only the release
# workflow exercises actual keyless signing with short-lived GitHub OIDC.
set -euo pipefail
export LC_ALL=C
umask 077
verify="$PWD/scripts/start"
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
if [[ "$*" == 'verify-blob --help' ]]; then
  echo '--bundle FILE --rekor-threshold int --certificate-identity NAME --certificate-oidc-issuer NAME --certificate-github-workflow-sha SHA --certificate-github-workflow-trigger EVENT'
  exit
fi
if [[ -f ../cosign-failure ]]; then
  printf 'untrusted tool stderr\033[31m https://example.invalid/private\n' >&2
  exit "$(cat ../cosign-failure)"
fi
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
  for name in stacksmith-linux-amd64 stacksmith-linux-arm64 SHA256SUMS install.sh LICENSE NOTICE; do
    printf '%s\n' "$name" > "$name"
    printf '%s\n' "$name" > "$name.sigstore.json"
  done
  sha256sum -t stacksmith-linux-amd64 stacksmith-linux-arm64 > SHA256SUMS
)
reject() {
  if bash "$verify" "$@" > /dev/null 2>&1; then echo 'accepted invalid input' >&2; exit 1; fi
}
diagnostic() {
  local expected=$1
  shift
  if bash "$verify" "$@" >"$work/result" 2>&1; then echo 'accepted failed check' >&2; exit 1; fi
  grep -Fq "$expected" "$work/result"
  if grep -Eq 'untrusted|example.invalid|mismatch for' "$work/result"; then exit 1; fi
}
bash "$verify" "$tag" "$sha" "$target"
bash "$verify" --verify-all "$tag" "$sha" "$target"
echo 1 > "$work/cosign-failure"
diagnostic 'cannot confirm signature for SHA256SUMS' "$tag" "$sha" "$target"
echo 124 > "$work/cosign-failure"
diagnostic 'signature check timed out for SHA256SUMS' "$tag" "$sha" "$target"
rm -- "$work/cosign-failure"
reject
reject v01.2.3 "$sha" "$target"
reject v1.2.4 "$sha" "$target"
reject v1.2.3-rc.1 "$sha" "$target"
reject "$tag" 1234 "$target"
reject "$tag" 0123456789012345678901234567890123456788 "$target"
reject "$tag" "$sha" "$target" unexpected
for name in SHA256SUMS stacksmith-linux-amd64 stacksmith-linux-arm64 install.sh LICENSE NOTICE; do
  printf 'tampered\n' > "$target/$name.sigstore.json"
  reject --verify-all "$tag" "$sha" "$target"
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
diagnostic 'checksum mismatch' "$tag" "$sha" "$target"
printf 'stacksmith-linux-arm64\n' > "$target/stacksmith-linux-arm64"
bash "$verify" "$tag" "$sha" "$target"
export FIXTURE="$target"
cat > "$work/curl" <<'MOCK'
#!/usr/bin/env bash
set -euo pipefail
if [[ -f ../curl-failure ]]; then
  printf 'untrusted download error\033[31m https://example.invalid/private\n' >&2
  exit "$(cat ../curl-failure)"
fi
[[ "$1 $2 $3 $4 $5" == "-q --proto =https --proto-redir =https" ]]
[[ "${@: -3:1}" == --output ]]
file=${@: -2:1}
[[ "${!#}" == "https://github.com/j2-ms/stacksmith/releases/download/v1.2.3/$file" ]]
cp -- "$FIXTURE/$file" "$file"
MOCK
chmod 700 "$work/curl"
echo 28 > "$work/curl-failure"
diagnostic 'download timed out for SHA256SUMS' --download "$tag" "$sha" "$work/timeout"
echo 22 > "$work/curl-failure"
diagnostic 'cannot download SHA256SUMS' --download "$tag" "$sha" "$work/unavailable"
rm -- "$work/curl-failure"
bash "$verify" --download "$tag" "$sha" "$work/new release"
bash "$verify" --download-all "$tag" "$sha" "$work/entire release"
bash "$verify" --verify-all "$tag" "$sha" "$work/entire release"
[[ $(find "$work/entire release" -type f | wc -l) == 12 ]]
# The signed child also serves operators who only want the release files.
# A redirected check names its scope and revision, with no install advice.
bash scripts/build-installer > "$work/install.sh"
check_summary() {
  local summary=$1
  shift
  bash "$work/install.sh" "$@" > "$work/out" 2> "$work/err"
  [[ ! -s "$work/err" ]]
  printf '%s\nSource commit\n%s\n' "$summary" "$sha" | cmp - "$work/out"
}
binaries="Verified Stacksmith $tag for Linux amd64 and arm64."
entire="Verified all signed assets for Stacksmith $tag."
check_summary "$binaries" --download "$tag" "$sha" "$work/binaries"
check_summary "$binaries" "$tag" "$sha" "$work/binaries"
check_summary "$entire" --download-all "$tag" "$sha" "$work/signed release"
check_summary "$entire" --verify-all "$tag" "$sha" "$work/signed release"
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
