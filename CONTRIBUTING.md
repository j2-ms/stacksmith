# Contributing to Stacksmith Core

[Install and use the CLI](docs/release.md) · [Find the code](#code-map) · [Run safe tests](#safe-tests) · [Check a disposable system](#integration-tests) · [Prepare a release](docs/releasing.md)

## Report a problem

Check [common fixes](docs/release.md#troubleshooting) first. For a reproducible bug, [open an issue](https://github.com/j2-ms/stacksmith/issues/new) with the build version, OS, architecture, account type, terminal width, sanitized steps, expected result and actual exit code. Substitute fictional hosts and app names. Never post inventories, journals, environment files, private URLs, keys, tokens, raw logs or real approval IDs.

For a sensitive problem, use [private vulnerability reporting](https://github.com/j2-ms/stacksmith/security) if available. Otherwise request a private contact from the maintainers without describing the finding in public. Share reproduction details only over that private channel. Keep them out of public PRs, issues and CI logs.

## Code map

| Task | Start here | Focused check |
| --- | --- | --- |
| Commands, help, menus and reports | [CLI](cmd/stacksmith) | `go test ./cmd/stacksmith` |
| Docker, Tailscale and pre-install probes | [Discovery](internal/discovery) | `go test ./internal/discovery` |
| SSH, inventory and canary batches | [Fleet](internal/fleet) and [rollout](internal/rollout) | `go test ./internal/fleet ./internal/rollout` |
| Approval, journal or host lock | [Control](internal/control), [plan](internal/plan) and [state](internal/state) | `go test ./internal/plan ./internal/control` |
| Bootstrap, adoption and socket access | [Base](internal/base), [adoption](internal/adopt), [filter](internal/filter) | `go test ./internal/base ./internal/adopt ./internal/filter` |
| Local descriptors and private preparation | [Catalogue](internal/catalog) | `go test ./internal/catalog` |
| Backups, updates or egress | [Recovery](internal/recovery), [maintenance](internal/maintenance), [Iron](internal/egress) | `go test ./internal/recovery ./internal/maintenance ./internal/egress` |
| Installer, CLI replacement and removal | [Verifier](scripts/verify-release.sh), [CLI lifecycle](internal/cliupdate), [release fixtures](tests/cli-release.py) | `bash tests/verify-release.sh` and `go test ./internal/cliupdate ./tests` |

## Safe tests

Start with an ordinary account, a reviewed checkout and a dedicated branch. Use [CI's toolchain](.github/workflows/ci.yml) for reproducibility and follow the [workstation build](README.md#build-and-test) for your OS. A local binary reports `dev`. Avoid installing a development build over a signed executable.

For a small help change, edit [the command topics](cmd/stacksmith/help.go), add a transcript expectation and run the focused CLI tests. Inspect the result with `./stacksmith inspect --help`. No Docker, SSH or credentials are needed.

```sh
go mod verify
go test -count=1 ./cmd/stacksmith
go vet ./...
go test ./...
git diff --check
```

Format changed Go files with `gofmt`. On Linux, run the following as an ordinary user. The terminal walkthrough uses a pseudoterminal, temporary files and synthetic remote commands. Bash and jq enable workflow guard tests. The release script tests use mock downloads and signatures. The restic test uses a temporary repository when the tool is available.

```sh
go test -race -count=1 ./...
python3 tests/terminal.py
python3 tests/docs.py
python3 -m unittest discover -s internal/discovery -v
python3 -m unittest discover -s internal/maintenance/assets -v
bash tests/verify-release.sh
```

## Integration tests

Use a **disposable Linux runner** for [Core CI](.github/workflows/ci.yml). Never run live scripts with access to a workstation, production Docker socket, real tailnet, production credentials or existing service state. Use only synthetic inventories, identities and data. Destroy the isolated environment after collecting sanitized results.

- The Linux job checks privileged catalogue ownership, Docker adoption, refusal on drift and replay, encrypted recovery, Traefik routing, timer preservation and observer permissions. Some scripts create services, bind ports, manipulate accounts or start containers.
- The native AMD64 and ARM64 jobs [rebuild v0.1.0](docs/releasing.md#reproduction-and-tests) and run the documented upgrade to the v0.2.0 candidate and rollback. Two additional builds from the current checkout cover interruption, refusal, removal and reinstall. `tests/cli-release.py` writes system paths inside a network-disabled disposable container with simulated downloads and signatures. Run it through the job, never directly on a host.
- For changes to the operator path, check the [terminal walkthrough](tests/terminal.py) and [documentation tests](tests/docs.py). Feedback from operators and contributors after release informs subsequent versions. Public signing, real DNS, tailnet access, authenticated Portainer rollout and recovery cutover remain separate operator decisions.

## Submit a pull request

Read the [engineering principles](https://github.com/j2-ms/handbook/blob/main/PRINCIPLES.md) and [CLI guidance](https://github.com/j2-ms/handbook/blob/main/experiences/cli.md). Keep human and automated paths on the same checks. Include a regression test for changed behavior, expected stdout, stderr and exit codes. Explain the operator impact, recovery after interruption, checks you ran and what remains unverified. Link the issue and request independent review. Address findings and request another review after changes.

Tagging, signing, publication and reproducible release builds belong to the [maintainer procedure](docs/releasing.md#maintainer-procedure). A merged PR or passing test run alone does not authorize publication.
