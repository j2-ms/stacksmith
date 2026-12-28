# Stacksmith Core releases

The [repository](https://github.com/j2-ms/stacksmith) and published release assets are **public**. Each release includes `install.sh`, `stacksmith-linux-amd64`, `stacksmith-linux-arm64`, `SHA256SUMS`, [LICENSE](../LICENSE) and [NOTICE](../NOTICE), each with its own `.sigstore.json` verification bundle. The checksum list covers exactly the two binaries in that order. Publication is manual and never deploys to hosts.

The signed `LICENSE` and `NOTICE` files let you review the Apache-2.0 license and third-party notices before installation. Both files are also embedded in each CLI. Run `stacksmith licenses` offline without root access to read them. With `--json`, the `license` and `notice` fields contain the full texts.

The [Sigstore signing service](https://docs.sigstore.dev/cosign/signing/signing_with_blobs/) records public evidence including workflow identity, source revision, ref, artifact digests and timestamps. Only dispatch after approving that disclosure. Signing uses GitHub Actions OIDC without a stored signing key. Evidence may persist even if publication fails.

## First install

Obtain the stable tag (`vX.Y.Z`) and full lowercase 40-character **commit SHA** from an independent approval record. A lightweight Git tag carries no signature. The installer and updater check Sigstore signatures against the approved tag, commit and release workflow. Never take the approval from the downloaded files, release notes, a moving branch or a tag lookup alone.

On Linux x86_64 or aarch64, provision trusted Bash, GNU coreutils, `cmp`, curl, CA certificates and [Cosign](https://docs.sigstore.dev/cosign/system_config/installation/) (tested with v3.1.7). Keep the tools root-owned under protected system paths, with Cosign a regular executable in `/usr/local/bin` or `/usr/bin`. Allow HTTPS access to GitHub release assets and Sigstore trust metadata. No GitHub login, Git, Go or source checkout is needed.

In a clean, authorized root Bash session, run this block and enter the approved values when prompted. It verifies the installer in a private directory **before** running it. Never pipe a download to a shell.

```bash
(
  set -euo pipefail
  umask 077
  export PATH=/usr/local/bin:/usr/bin:/bin LC_ALL=C
  read -r -p 'Approved release tag ' tag
  read -r -p 'Approved commit SHA ' commit
  [[ $tag =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]]
  [[ $commit =~ ^[0-9a-f]{40}$ ]]
  work=$(mktemp -d /root/stacksmith.XXXXXXXX)
  trap 'rm -rf -- "$work"' EXIT
  cd "$work"
  for item in install.sh install.sh.sigstore.json; do
    curl -q --proto '=https' --proto-redir '=https' --fail --silent --show-error --location \
      --connect-timeout 15 --max-time 90 --max-filesize 4194304 --output "$item" \
      "https://github.com/j2-ms/stacksmith/releases/download/$tag/$item"
  done
  cosign verify-blob --bundle install.sh.sigstore.json \
    --certificate-identity "https://github.com/j2-ms/stacksmith/.github/workflows/release.yml@refs/tags/$tag" \
    --certificate-oidc-issuer https://token.actions.githubusercontent.com \
    --certificate-github-workflow-sha "$commit" \
    --certificate-github-workflow-trigger workflow_dispatch install.sh
  /bin/bash -p ./install.sh --install "$tag" "$commit"
)
```

The installer verifies the bundles for both binaries and `SHA256SUMS` against the same policy, recomputes both hashes and compares the entire checksum list. It starts only the verified native binary with `--json --version`, checks the tag and installs it as root with mode 0755. It refuses an existing `/usr/local/bin/stacksmith`, including a symlink. Confirm the version at that path. Installation leaves Docker, services, timers and host configuration alone.

## Update the CLI

Use the installed executable on the target machine. Obtain **new** approved values for `tag` and `commit`. This example produces a reviewable 15-minute plan.

```bash
sudo /usr/local/bin/stacksmith update cli --tag "$tag" --commit "$commit"
```

Check the host, architecture, tag, revision, before and after hashes and recovery path. Only after approval, run the displayed `sudo /usr/local/bin/stacksmith apply --plan <full-id>`. Both steps support `--json`. The receipt includes `tag`, `commit` and `previous`. Confirm with `/usr/local/bin/stacksmith --json --version` and regenerate other pending plans, which bind to the executable.

Plan and apply each fetch and verify the two binaries and checksum list with the **installed** verifier. The plan binds the release, both digests, current CLI and machine identity. A changed release needs a fresh review. There is no automatic version selection or background check. An explicitly approved older release is possible. An identical binary is refused. Plain `update` and `update server` retain their separate service maintenance behavior.

## Interruption and rollback

Apply stages and syncs the verified candidate next to the live binary, probes its version, then saves the previous executable as a hard link named `/usr/local/bin/stacksmith.previous-<old-sha256>`. It syncs the directory before and after a single atomic rename. Use a local filesystem supporting these operations. A failed probe leaves the original in place. A lost receipt or a failure after rename can mean the new CLI is already active.

Stop other operations. Compare the live file's SHA-256 with the plan, inspect the saved copy and check `/var/lib/stacksmith/operations.jsonl`. A `started` entry alone is inconclusive. Do not replay a consumed plan. If still on the old version, resolve the problem before making a fresh plan. After a hard kill, inspect any abandoned `.release-*` directory under `/var/lib/stacksmith` and `.stacksmith-install.*` or `.stacksmith-update-*` entries under `/usr/local/bin`. Remove only confirmed leftovers.

Backups accumulate by digest. A repeat upgrade can reuse a protected matching backup. Investigate any conflicting file before proceeding. Retain the last known-good binary through the rollback window. Once the replacement is validated and older recovery points are retired, check each old backup against its recorded digest and remove only that named link. Never edit a backup in place.

If rollback is approved, use the **old** SHA-256 from the reviewed plan. In a trusted root Bash session with `flock` available, restore the saved inode without editing either executable in place.

```bash
(
  set -euo pipefail
  read -r -p 'Approved previous SHA-256 ' old
  [[ $old =~ ^[0-9a-f]{64}$ ]]
  exec 9<>/var/lib/stacksmith/lock
  flock -n 9
  cd /usr/local/bin
  saved="stacksmith.previous-$old"
  [[ -f $saved && ! -L $saved && -f stacksmith && ! -L stacksmith ]]
  printf '%s  %s\n' "$old" "$saved" | sha256sum -c -
  work=$(mktemp -d /usr/local/bin/.stacksmith-restore.XXXXXXXX)
  trap 'rm -rf -- "$work"' EXIT
  ln -T -- "$saved" "$work/restore"
  mv -fT -- "$work/restore" stacksmith
  sync /usr/local/bin
  ./stacksmith --json --version
)
```

## Operator verification

For a separate unprivileged check, use a verified copy of `install.sh` or the equivalent `scripts/verify-release.sh` from an approved checkout. With the approved `tag` and `commit` set, download to a fresh directory under a private parent.

```bash
set -euo pipefail
umask 077
assets="$(mktemp -d)/assets"
bash ./install.sh --download "$tag" "$commit" "$assets"
# Recheck existing files without downloading them again.
bash ./install.sh "$tag" "$commit" "$assets"
```

These modes check the [Cosign bundles](https://docs.sigstore.dev/cosign/verifying/verify/) and signed checksums without running either binary. A successful check authorizes no installation.

Installation and updates do not download the separate license files. To check those copies, download `LICENSE`, `NOTICE` and their bundles into a fresh directory. Repeat the `cosign verify-blob` command from [First install](#first-install) for each file, replacing both occurrences of `install.sh` with the file name. Keep the same approved tag and commit.

## Maintainer procedure

A maintainer may explicitly delegate tagging and publication for one named version and reviewed commit. Confirm both values and consent to public Sigstore logging before proceeding. A merge or a green CI run alone does not authorize publication. Keep the approval record independent of the release.

**Who can publish.** A repository writer who can create tags and dispatch workflows can publish the current green `main` commit. There is no second administrator approval or personal signing key requirement. The workflow checks the supplied values against GitHub but cannot establish who granted approval. A GitHub-verified signature on an annotated tag does not establish that its signer was authorized to release.

**Repository protections.** Restrict write access and review the workflow and verifier. Before the first release, check the effective [tag rules](https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/managing-rulesets/available-rules-for-rulesets) and [release immutability](https://docs.github.com/en/code-security/concepts/supply-chain-security/immutable-releases) in repository settings. Allow delegates to create `v*` tags while restricting updates, force pushes and deletion. Enable immutable releases where available. The workflow cannot prevent changes between checks or detect every deletion and recreation. It does not configure these protections.

1. Set `tag` and `commit` from the approval record. Confirm the full commit is still the tip of `main` and its **Core** push run passed. Check for an existing release or draft before tagging. Never move or reuse a release tag.
2. Create a lightweight tag on that exact commit. This Bash example uses GitHub CLI and jq. It stops on a conflicting branch or an existing tag. Creating the tag does not start publication.

```bash
(
  set -euo pipefail
  api=repos/j2-ms/stacksmith
  [[ "$tag" =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]]
  [[ "$commit" =~ ^[0-9a-f]{40}$ ]]
  gh api --paginate "$api/releases?per_page=100" |
    jq -se --arg tag "$tag" 'length > 0 and all(.[]; type == "array" and
      all(.[]; .tag_name | type == "string" and . != $tag))'
  gh api "$api/branches/main" | jq -e --arg sha "$commit" '.commit.sha == $sha'
  gh api "$api/actions/workflows/ci.yml/runs?branch=main&event=push&head_sha=$commit&per_page=1" |
    jq -e --arg sha "$commit" '.workflow_runs[0] | .head_sha == $sha and .conclusion == "success"'
  gh api "$api/git/matching-refs/heads/$tag" |
    jq -e --arg ref "refs/heads/$tag" 'type == "array" and all(.[]; .ref != $ref)'
  gh api --method POST "$api/git/refs" -f ref="refs/tags/$tag" -f sha="$commit" |
    jq -e --arg ref "refs/tags/$tag" --arg sha "$commit" \
      '.ref == $ref and .object.type == "commit" and .object.sha == $sha'
)
```

3. Stop if any check failed. A signed annotated tag is also supported when GitHub verifies the signature and the tag directly names the approved commit. Always supply the **commit SHA** as `reviewed_commit`. The workflow pins the exact Git object behind the tag and rechecks it and the current `main` tip before signing and again before publication.
4. Dispatch **Release Core** from the exact tag. The following command authorizes signing, public transparency logging and publication.

```bash
gh workflow run release.yml --repo j2-ms/stacksmith --ref "$tag" \
  -f reviewed_commit="$commit" -f publish="publish $tag with public Sigstore metadata"
```

5. Review all jobs and independently download and verify the release. Investigate any failed run before retrying. Signing can leave permanent public evidence even if publication subsequently fails. Inspect incomplete GitHub drafts separately. If the approved revision changes, obtain fresh approval for a new release.

The workflow builds on a read-only runner, signs on a separate OIDC-enabled runner, and grants release write access only in the final job. Each job refuses an existing release for the tag. [Drafts are visible only with push access](https://docs.github.com/en/rest/releases/releases#list-releases), so a draft can still block publication after signing. Signing and publication download the preceding job's exact artifact ID with digest verification enabled. Neither job checks out the project or executes the new binaries.

## Reproduction and tests

Use the clean tagged source on Linux with Go 1.27.5. The workflow rebuilds with a fresh compiler cache, compares binaries byte-for-byte and checks the amd64 CLI version and embedded license files. Compare the signed installer with `scripts/verify-release.sh` and the signed license files with `LICENSE` and `NOTICE` in the tagged source. Signatures include ephemeral credentials and timestamps.

```bash
export GOTOOLCHAIN=local GOFLAGS=-mod=readonly CGO_ENABLED=0 GOOS=linux
go mod download
go mod verify
python3 tests/verify-licenses.py
for arch in amd64 arm64; do
  GOARCH="$arch" go build -trimpath -buildvcs=false \
    -ldflags "-buildid= -X main.version=$tag" -o "$assets/rebuild-$arch" ./cmd/stacksmith
  cmp "$assets/rebuild-$arch" "$assets/stacksmith-linux-$arch"
done
```

When changing Go or dependencies, review the licenses and update `NOTICE` with the applicable texts and attributions. `tests/verify-licenses.py` checks the Apache text, Go and YAML notices and the external module list for both architectures.

Core CI runs actionlint and ShellCheck. `go test -count=1 ./tests` parses the release workflow and exercises its Bash checks with jq and simulated GitHub responses. `bash tests/verify-release.sh` exercises installer policy and tampering checks offline.

Core CI runs `tests/cli-release.py` in disposable, network-disabled containers on native AMD64 and ARM64 runners with real binaries and mock downloads and signatures. It checks the embedded license files after first install, update and rollback. Only an authorized release run exercises GitHub's execution of the shared steps, tag ID transfer between jobs, Stacksmith OIDC issuance, public log inclusion and publication.
