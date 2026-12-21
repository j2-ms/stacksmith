# Stacksmith Core releases

Core publishes two Linux binaries, `stacksmith-linux-amd64` and `stacksmith-linux-arm64`, a fixed-order `SHA256SUMS`, and a separate `.sigstore.json` verification bundle for each of those three files. A release never deploys to hosts. Merging a PR, pushing a tag or running ordinary CI cannot trigger publication.

**Private repository, public signing metadata.** GitHub keeps private release assets behind repository access. The [Sigstore signing service](https://docs.sigstore.dev/cosign/signing/signing_with_blobs/) records public signing evidence, which can disclose repository and workflow identity, source revision, ref, artifact digests and timestamps. Only dispatch after approving that disclosure. If disclosure is unacceptable, leave the release workflow unused. Signing requires GitHub Actions OIDC and access to public Sigstore services. It requires no stored signing key or private GitHub artifact attestations.

## Operator verification

Use a trusted checkout of this repository at an independently approved commit. Obtain its full SHA and stable tag from your release approval record. Install a trusted version of [Cosign](https://docs.sigstore.dev/cosign/system_config/installation/) on the verifying machine. The workflow pins v3.1.7. Use Bash, GNU coreutils, `cmp` and authenticated `gh` from a trusted PATH. Run as an unprivileged user.

```bash
set -euo pipefail
umask 077
tag=v1.2.3  # Example only
commit="$(git rev-parse --verify HEAD)"
git verify-tag "$tag"
test "$(git rev-parse "$tag^{commit}")" = "$commit"
assets="$(mktemp -d)"
gh release download "$tag" --repo MichaelSchmidle/stacksmith-core --dir "$assets" \
  --pattern 'stacksmith-linux-*' --pattern 'SHA256SUMS*'
bash scripts/verify-release.sh "$tag" "$commit" "$assets"
```

Check that the tag signature belongs to the approved maintainer. The verifier checks all three [Cosign bundles](https://docs.sigstore.dev/cosign/verifying/verify/) against GitHub's issuer, the exact release workflow identity at the expected tag, the commit SHA and the manual dispatch trigger. It recomputes both digests and rejects extra or reordered checksum records. It never runs downloaded files. A successful check authorizes no installation. Select the binary for your architecture, preserve a known-good copy and replace an installed CLI only during an approved change. Existing plans bind to the executable and must be regenerated after replacement.

## Maintainer procedure

1. Review the release workflow and verifier themselves, including pinned tool and action identities. Restrict write access to trusted maintainers. Enable immutable releases and tag protection if available. Repository writers able to change this workflow can change its guards.
2. Select the current `main` commit after its **Core** push workflow succeeds. Confirm the commit against your approval record. Create and push a **signed annotated** tag of the form `vX.Y.Z`. GitHub must report a verified tag signature. Avoid a same-named branch.
3. Have a repository administrator verify the signer and set the repository Actions variable `STACKSMITH_RELEASE_TAG_OBJECT` to the full 40-character **tag object ID** from `git rev-parse "$tag^{tag}"`. This is a per-release allowlist. Do not use the commit ID in that variable.
4. Dispatch **Release Core** from the exact tag. Supply the reviewed commit ID and the acknowledgement `publish vX.Y.Z with public Sigstore metadata`, substituting the real tag. The following example is a publication command.

```bash
gh workflow run release.yml --repo MichaelSchmidle/stacksmith-core --ref "$tag" \
  -f reviewed_commit="$commit" -f publish="publish $tag with public Sigstore metadata"
```

5. Review all jobs, clear the approval variable and independently download and verify the release. Investigate any failed run before retrying. Signing can leave permanent public evidence even if publication subsequently fails. Inspect incomplete GitHub drafts separately. Never move an existing release tag to repair a build.

The workflow builds on a read-only runner, signs on a separate OIDC-enabled runner, and grants release write access only in the final job. Signing and publication download the preceding job's exact artifact ID with digest verification enabled. Neither job checks out the project or executes the new binaries.

## Reproduction and tests

Use the clean tagged source on Linux with Go 1.27.5. The workflow rebuilds with a fresh compiler cache, compares binaries byte-for-byte and checks the amd64 CLI version. Signatures include ephemeral credentials and timestamps, so only the binaries and checksum list are reproducible.

```bash
export GOTOOLCHAIN=local GOFLAGS=-mod=readonly CGO_ENABLED=0 GOOS=linux
go mod download
go mod verify
for arch in amd64 arm64; do
  GOARCH="$arch" go build -trimpath -buildvcs=false \
    -ldflags "-buildid= -X main.version=$tag" -o "$assets/rebuild-$arch" ./cmd/stacksmith
  cmp "$assets/rebuild-$arch" "$assets/stacksmith-linux-$arch"
done
```

`bash tests/verify-release.sh` exercises the verifier's policy and tampering checks offline with a mock verifier. Only a deliberately authorized workflow run tests real OIDC issuance, public log inclusion and release publication.
