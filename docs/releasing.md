# Publishing Stacksmith

For maintainers. For installation, upgrades, rollback and removal, use the [operator guide](release.md).

The [repository](https://github.com/j2-ms/stacksmith) and published release assets are **public**. Each release includes `install.sh`, `stacksmith-linux-amd64`, `stacksmith-linux-arm64`, `SHA256SUMS`, [LICENSE](../LICENSE) and [NOTICE](../NOTICE), each with its own `.sigstore.json` verification bundle. The checksum list covers exactly the two binaries in that order. Publication is manual and never deploys to hosts.

The [Sigstore signing service](https://docs.sigstore.dev/cosign/signing/signing_with_blobs/) records public evidence including workflow identity, source revision, ref, artifact digests and timestamps. Only dispatch after approving that disclosure. Signing uses GitHub Actions OIDC without a stored signing key. Evidence may persist even if publication fails.

Before requesting approval, review the operator introduction and compatibility guidance in the [release workflow](../.github/workflows/release.yml). Cover supported builds, important fixes, script and exit code changes, migrations and limits on plans or rollback. Check the example and verify that every operator link points to the reviewed commit. Include edits in the normal PR and run the [contributor checks](../CONTRIBUTING.md#safe-tests). Preserve public links to older instructions.

Keep highlights and upgrade advice for a specific release under its exact tag in the introduction. The build takes its version from the tag. Run `python3 tests/docs.py` with Bash to check the intended tag and confirm that a later tag omits that advice.

GitHub appends a change list for the selected release tag to this introduction using `--generate-notes`. Review the comparison with the previous release and the included pull request titles for accuracy and public disclosure before dispatch. Check the generated notes on the published release. The change list is informational. It cannot authorize an installation.

## Maintainer procedure

A maintainer may explicitly delegate tagging and publication for one named version and independently reviewed commit. Confirm both values, the channel and consent to public Sigstore logging before proceeding. A merge or a green CI run alone does not authorize publication. Keep the approval record independent of the release.

Ship trial support through a regular stable release first. A trial requires an immutable stable version for rollback. Confirm immutability **before publishing that stable release**. For a later [candidate and its promotion](#try-a-candidate-then-decide-on-promotion), use the same tagging checks but different dispatches. Each is a separate decision.

**Who can publish.** A repository writer who can create tags and dispatch workflows can publish the current green `main` commit. There is no second administrator approval or personal signing key requirement. The workflow checks the supplied values against GitHub but cannot establish who granted approval. A GitHub-verified signature on an annotated tag does not establish that its signer was authorized to release.

**Repository protections.** Restrict write access and review the workflow and verifier. Before the first release, check the effective [tag rules](https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/managing-rulesets/available-rules-for-rulesets) and [release immutability](https://docs.github.com/en/code-security/concepts/supply-chain-security/immutable-releases) in repository settings. Allow delegates to create `v*` tags while restricting updates, force pushes and deletion. Enable immutable releases where available. The workflow cannot prevent changes between checks or detect every deletion and recreation. It does not configure these protections.

1. Set `tag` and `commit` from the approval record. Confirm the full commit is still the tip of `main` and the [CI workflow](../.github/workflows/ci.yml) passed on that push. Check for an existing release or draft before tagging. Never move or reuse a release tag.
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
4. For a **new stable release**, dispatch [the release workflow](../.github/workflows/release.yml) from the exact tag. Before signing, the build fetches the launcher's public README URL and compares the bytes with `scripts/start` from the approved commit. CI checks that file against the pins in both guides. If the download fails or differs, stop and check the URL, tag and pins. The following command authorizes signing, public transparency logging and immediate stable publication.

```bash
gh workflow run release.yml --repo j2-ms/stacksmith --ref "$tag" \
  -f operation=stable -f reviewed_commit="$commit" -f publish="publish $tag with public Sigstore metadata"
```

5. Review all jobs and independently [download and verify the release](release.md#operator-verification) with `--download-all` and `--verify-all` using a trusted verifier. Check all six signed files and their bundles. Investigate any failed run before retrying. Signing can leave permanent public evidence even if publication subsequently fails. Inspect incomplete GitHub drafts separately. If the approved revision changes, obtain fresh approval for a new release.

The workflow builds on a read-only runner, signs on a separate OIDC-enabled runner and grants release write access only to publish or promote. Build, sign and publish each refuse an existing release for the tag. [Drafts are visible only with push access](https://docs.github.com/en/rest/releases/releases#list-releases), so a draft can still block publication after signing. Signing and publication download the preceding job's exact artifact ID with digest verification enabled. Neither job checks out the project or executes the new binaries.

## Try a candidate, then decide on promotion

Use one fresh numeric tag for the entire trial. For example, a candidate for the fictional version `v1.2.4` reports `v1.2.4` even before promotion. The public GitHub release shows **Pre-release**. The tag, release ID, embedded version, commit, signing workflow identity and twelve uploaded files stay the same on promotion. Any correction needs a higher version, a new tag, fresh approval and another trial.

### Before publishing

1. Check that the latest stable release is immutable, includes trial support and is at least v0.6.0. Demonstrate offline recovery to this stable version on a disposable installation. Include an interrupted replacement, an unusable candidate, deferred and discarded reviews, retained settings and journals. Confirm the restored CLI can read that work. Stop if the stable version cannot read the resulting state.
2. Include `.github/trial-base` in the candidate's reviewed source. Put the exact compatible stable tag followed by one LF in that file. It records the compatibility decision at the commit verified by every signature. It cannot prove compatibility by itself. Remove it in a reviewed change before a future direct stable release, or update it for the next trial.
3. Have a repository administrator confirm [immutable releases are enabled](https://docs.github.com/en/rest/repos/repos#check-if-immutable-releases-are-enabled-for-a-repository) before granting publication approval. The setting can change after a previous release. The workflow lacks administration access. It requires your confirmation and checks the published release itself. If immutability is missing, the prerelease can be public but verification, trial and promotion stop.
4. Review the public notes and notification impact. [Creating a release triggers notifications](https://docs.github.com/en/rest/releases/releases#create-a-release), including a public prerelease. Do not rely on a second announcement when its channel changes. Ordinary installs and updates ignore prereleases. Older strict verifiers accept independently specified numeric tags and commits without checking the channel. Never approve that override for a trial.

**When introducing v2 reviews**, ship a compatible reader on stable before offering a trial that writes them. The [compatibility test](../internal/cliupdate/release_test.go) rejects a `.github/trial-base` declaration for v0.6.0 or earlier while this source writes v2 reviews. Passing that check alone cannot establish compatibility with a later stable release. The [disposable fixture](../tests/offline-recovery.py) exercises the actual v0.6.0 client's preparation, a synthetic candidate and return with only v1 work. A separate case preserves a newer discarded draft and checks that the restored v0.6.0 reader reports uncertainty. Neither simulation authorizes publication or substitutes for a separately approved operator trial.

### Publish one candidate

With explicit candidate approval, follow [steps 1–3](#maintainer-procedure). Choose a tag higher than every published version. Dispatch from that tag.

```bash
gh workflow run release.yml --repo j2-ms/stacksmith --ref "$tag" \
  -f operation=candidate -f reviewed_commit="$commit" \
  -f publish="publish candidate $tag with public Sigstore metadata (immutable releases confirmed)"
```

`gh release create` [uploads the files to a draft before publication](https://cli.github.com/manual/gh_release_create). Wait for the read-only verification job. It downloads all six files and six verification bundles from the public release, checks every signature, compares both binaries with the signed checksums and records a candidate inventory. If anything fails, stop and inspect the draft or prerelease. Never recreate the tag.

The `verify` job uses the same public endpoints as ordinary clients. If a GitHub API rate limit interrupts verification **after candidate publication**, confirm that the prerelease and signed workflow artifact are intact. Wait for the limit to reset, then rerun only `verify` on that candidate run. Do not repeat signing or publication. On a promotion run, rerunning `verify` can also start the write job.

Independently [verify all downloads](release.md#operator-verification). From trusted source with trial support, set `assets` to the directory containing exactly the twelve verified files. Compute the same inventory with the [resolver used by the updater](../scripts/candidate.py).

```bash
(
  set -euo pipefail
  inventory=$(mktemp)
  bash -p scripts/start --resolve |
    python3 -ISB scripts/candidate.py --resolve "$tag" "$assets" > "$inventory"
  cat "$inventory"
  sha256sum "$inventory"
)
```

Compare that SHA-256 with the workflow result and the [one-installation trial](release.md#try-one-cli-candidate). Retain the exact JSON including the final LF. It binds both release IDs, versions, tag objects, commits, candidate publication time and each asset's ID, name, size and digest. Keep host details private. A returning operator's trial cannot establish unaided first use.

### Promote those files

Review the trial and recovery results before deciding. If approved, take `tag`, `commit` and `inventory_sha256` from the independent promotion approval. Use the existing tag.

```bash
gh workflow run release.yml --repo j2-ms/stacksmith --ref "$tag" \
  -f operation=promote -f reviewed_commit="$commit" \
  -f inventory_sha256="$inventory_sha256" -f publish="promote $tag to stable"
```

This dispatch skips build, signing and upload. It repeats the public verification and compares the approved inventory. A separate runner checks main, CI, both release identities and the complete asset list again. It stops if main has advanced, stable has changed, a higher release exists, or the candidate has changed or disappeared. GitHub [locks the assets and tag but allows channel changes](https://docs.github.com/en/code-security/concepts/supply-chain-security/immutable-releases). A single [update by release ID](https://docs.github.com/en/rest/releases/releases#update-a-release) clears the prerelease flag and marks the same release latest. Installation remains a separate choice.

Promotion leaves the notes unchanged. The **While marked Pre-release** notice applies only until promotion. If `releases/latest` still shows the previous stable release, the workflow checks again after 2, 4 and 8 seconds. It never repeats the promotion request.

**On interruption or unconfirmed discovery**, preserve the inventory and inspect the approved release ID and `releases/latest` before any further write. A lost response or stale result can mean promotion succeeded. Confirm the same twelve asset IDs, sizes and digests and run `bash -p scripts/start --resolve` to check what ordinary clients will see. If still a prerelease, investigate the failed check before another decision. If missing, inconsistent or superseded, stop. Never retry blindly, rebuild under that tag or move it. The workflow serializes its runs but cannot prevent a concurrent manual edit between API requests.

## Maintain the verifier pins

The [pinned launcher](../scripts/start) is also the verifier embedded in each CLI. Keep `main/scripts/start` and its SHA-256 digest fixed across routine releases. The launcher chooses the signed stable release at run time. This lets the same command work before and after publication. The pins in the installed binary remain authoritative for its update. A proposed update cannot authorize its own verifier.

[Build the signed installer](../scripts/build-installer) with the independent [recovery tool](../scripts/recover). The original launcher calls the signed installer in its private staging directories. The installer recognizes this call after signature and checksum verification and installs the helper before the launcher publishes the CLI. Regular downloads and verification must leave the host alone. The CLI embeds the identical helper for updates. A conflicting helper stops installation or update.

Keep the [first-update command](release.md#prepare-the-first-update) pinned to its [original source](https://github.com/j2-ms/stacksmith/blob/08ab1d0d0c6b9709478d680a5a5edbefd9f06b90/scripts/recover) and SHA-256. Never substitute a later file under that pin. The [updater](../internal/cliupdate/recovery_linux.go) recognizes only its embedded bytes and explicitly reviewed earlier digests. The signed installer uses the same rule. CLI-only removal retains both the active and saved recovery tools.

Before shipping a different helper, add the previous exact digest to both trust lists and keep its immutable source available. Check that the new tool reads all earlier plan, receipt and recovery formats. Exercise the previous first-update instructions, a trial, two successive updates and CLI-only removal followed by reinstall. Check that refusing migration preserves both files, and that an interruption on either side of the atomic replacement leaves a working tool. Recheck earlier history without starting the new CLI. A candidate that writes incompatible state cannot safely offer a trial to that stable version.

When changing the Cosign pins, follow these steps.

1. Review the chosen [official Cosign release](https://github.com/sigstore/cosign/releases/tag/v3.1.7), changes, security notices and [Sigstore verification instructions](https://docs.sigstore.dev/cosign/system_config/installation/). Obtain both standalone Linux files and check their provenance with already trusted tools. Never run a download to decide whether to trust it.
2. Compute `sha256sum cosign-linux-amd64 cosign-linux-arm64`. Compare both results independently with the upstream checksums and release asset digests. Include the version, source, both digests and verification evidence for independent PR review.
3. Change the release URL, progress message and **both** pins in `scripts/start`, the [v0.3.0 compatibility example](release.md#system-cosign-for-v030), signing job and network-disabled fixture together. Treat a change to the launcher as a separate trust decision. Preserve the existing launcher path and bytes for saved instructions when introducing a new one, unless it must be retired for safety. Check the new digest, the stable URL, strict selection and recovery together. Never tie the launcher URL to the new release tag.
4. Run both native CI jobs and review clean installs with and without a trusted system tool. Test cancellation, corruption and a failed signature. Check that failures preserve the old executable and no system-wide Cosign appears. Keep release authorization separate.

## Reproduction and tests

Use the clean tagged source on Linux with Go 1.27.5. The workflow rebuilds with a fresh compiler cache, compares binaries byte-for-byte and checks the amd64 CLI version and embedded license files. Compare the launcher pin with `sha256sum scripts/start` and each recovery pin with that revision's original file. Verify that the same launcher installs consecutive releases. Compare the signed installer with `bash scripts/build-installer | cmp - "$assets/install.sh"` and the signed license files with `LICENSE` and `NOTICE` in the tagged source. For v0.1.0 through v0.3.0, the installer was `scripts/verify-release.sh`. For v0.4.0 through v0.6.0, it was `scripts/start`. Signatures include ephemeral credentials and timestamps.

```bash
(
  set -euo pipefail
  : "${tag:?Set the approved release tag}" "${assets:?Set the verified downloads directory}"
  rebuild=$(mktemp -d)
  trap 'rm -rf -- "$rebuild"' EXIT
  export GOTOOLCHAIN=local GOFLAGS=-mod=readonly CGO_ENABLED=0 GOOS=linux
  go mod download
  go mod verify
  python3 tests/verify-licenses.py
  for arch in amd64 arm64; do
    GOARCH="$arch" go build -trimpath -buildvcs=false \
      -ldflags "-buildid= -X main.version=$tag" -o "$rebuild/stacksmith-linux-$arch" ./cmd/stacksmith
    cmp "$rebuild/stacksmith-linux-$arch" "$assets/stacksmith-linux-$arch"
  done
)
```

When changing Go or dependencies, review the licenses and update `NOTICE` with the applicable texts and attributions. [The license check](../tests/verify-licenses.py) covers the Apache text, the Go toolchain, YAML, [j2-ms/cli v0.1.1](https://github.com/j2-ms/cli/tree/dd36dd9acbd0a893b5abd8b73efeaf50f31ac9dd) and `golang.org/x/text` v0.37.0 for both architectures. The shared CLI uses the same Apache license text as Stacksmith. The check compares both files byte for byte and checks the attribution in `NOTICE`. Review the exact module revisions in [go.mod](../go.mod) and their checksums in [go.sum](../go.sum).

CI runs actionlint and ShellCheck. `python3 tests/docs.py` renders the operator introduction and checks links without publishing. `go test -count=1 ./tests` parses the release workflow and exercises its Bash checks with jq and simulated GitHub responses. `bash tests/verify-release.sh` exercises installer policy and tampering checks offline.

On native AMD64 and ARM64 runners, [the CI workflow](../.github/workflows/ci.yml) rebuilds each published release with Go 1.27.5. It compares the installer and both Linux executables with the published SHA-256 digests, plus LICENSE and NOTICE from v0.2.0 onward. Keep these builds on their original toolchain when updating Go. Verify the commit and asset digests independently before adding a release.

| Published source | Expected files |
| --- | --- |
| [v0.1.0](https://github.com/j2-ms/stacksmith/tree/f376d63f09375eca20c02c2e68dd4573dfea64ce) | [v0.1.0 digests](../tests/v0.1.0.sha256) |
| [v0.2.0](https://github.com/j2-ms/stacksmith/tree/99ece1bc6ac97f94bd927827b4d2157dea56422b) | [v0.2.0 digests](../tests/v0.2.0.sha256) |
| [v0.3.0](https://github.com/j2-ms/stacksmith/tree/0e948a9e6a46b6af091b187ab25b85f57ff8f98e) | [v0.3.0 digests](../tests/v0.3.0.sha256) |
| [v0.4.0](https://github.com/j2-ms/stacksmith/tree/8e2fbf80419a1ffeaa9243f0a4fd961e4de569b2) | [v0.4.0 digests](../tests/v0.4.0.sha256) |
| [v0.5.0](https://github.com/j2-ms/stacksmith/tree/d983222b1b629685a3774759fdda77025118535e) | [v0.5.0 digests](../tests/v0.5.0.sha256) |
| [v0.6.0](https://github.com/j2-ms/stacksmith/tree/161292abc812f1aff7195236452bce876136d31a) | [v0.6.0 digests](../tests/v0.6.0.sha256) |
| [v0.7.0](https://github.com/j2-ms/stacksmith/tree/c8f6150d65883b81775a0808bd6ee95ec6f83f83) | [v0.7.0 digests](../tests/v0.7.0.sha256) |
| [v0.7.1](https://github.com/j2-ms/stacksmith/tree/3254538145824e240c89efe9ff2003c73d18cbdf) | [v0.7.1 digests](../tests/v0.7.1.sha256) |

[The CLI fixture](../tests/cli-release.py) exercises the README commands in a network-disabled container with simulated GitHub responses, Cosign downloads and signatures. It upgrades the first five versions to v0.6.0 and exercises [first update recovery](../tests/offline-recovery.py) from v0.5.0 and v0.6.0 to synthetic releases built from this checkout. One run uses the published v0.7.0 updater to install v0.7.1 without an existing helper. Another starts with a full v0.7.1 installation, updates twice and checks the first update’s history after replacing the helper. Compare the prompts with a fresh installation. Checks include restored bytes, interrupted work, conflicting evidence, replay refusal, removal and reinstallation. A separate disposable Portainer session checks service continuity through update and restore.

On both architectures, separate online containers also use the pinned launcher to install the signed **v0.3.0 through v0.6.0** releases in strict mode. Each downloads real Cosign, exercises signature checks and verifies the installed digest, version and cleanup. If these checks fail, inspect the upstream availability, pins and verifier compatibility. Never bypass a failed signature.

The ordinary-account fixture runs with no new privileges. It models system sign-in, then verifies the protected request separately as the container administrator. Validate the actual sudo policy in the target environment before using the guided handoff. These scripted checks do not establish unaided first use. Give a new administrator the published instructions on a disposable host and record where they stop or need help. Only an authorized release run exercises GitHub's shared steps, tag ID transfer between jobs, OIDC issuance, public log inclusion, generated change list and publication.
