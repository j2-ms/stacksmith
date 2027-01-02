# Contributing to Stacksmith

[Install and use the CLI](docs/release.md) · [Plan a change](#plan-a-change) · [Build and test](#build-and-test) · [Find the code](#code-map) · [Run safe tests](#safe-tests) · [Check a disposable system](#integration-tests) · [Prepare a release](docs/releasing.md)

## Report a problem

Check the [troubleshooting guide](docs/release.md#troubleshooting) and [report a problem safely](docs/release.md#report-a-problem). Use [private reporting](SECURITY.md) for sensitive details or a possible signature discrepancy.

## Plan a change

Use the [j2-ms engineering principles](https://github.com/j2-ms/handbook/blob/main/PRINCIPLES.md)
when planning, implementing and reviewing changes. Start with the operator's
goal. For installation, updates, recovery or removal, follow the
[installed software guide](https://github.com/j2-ms/handbook/blob/main/experiences/installed-software.md)
and check what happens to an existing installation.

### Add or change a command

1. Follow the [CLI guidance](https://github.com/j2-ms/handbook/blob/main/experiences/cli.md).
   Sketch the first useful result, one mistake and a return after interruption.
   Compare complete runs including the previous client. Check what each line
   helps the operator decide, verify or recover. Keep private evidence even
   when the task needs only a short answer. See the [CLI review](docs/cli-audit.md)
   for examples of decisions, negative assertions and independent trials.
2. Check [command routing](cmd/stacksmith/main.go). For routine changes,
   use Stacksmith's existing [help](cmd/stacksmith/help.go),
   [result renderer](cmd/stacksmith/render.go) and
   [terminal helpers](cmd/stacksmith/terminal.go).
3. Keep checks, permissions and actions in Stacksmith. Use the
   [help and redirection tests](cmd/stacksmith/experience_test.go) to check
   the [automation contract](docs/operators.md#agent-contract). With `--json`,
   expect one JSON value on stdout and empty stderr even on a handled error.

Use the [shared Go components](https://github.com/j2-ms/cli/blob/main/USAGE.md)
for human output. Stacksmith chooses the tasks, checks, evidence and safe
actions. The library lays them out. Keep commands and paths literal, protect
credentials, and keep machine documents and license bytes out of the
renderer. When updating the [reviewed revision](https://github.com/j2-ms/cli/blob/main/USAGE.md#ship-a-reviewed-revision),
check `go.mod`, `go.sum`, [notices](NOTICE) and [the dependency check](tests/verify-licenses.py).

## Build and test

From a reviewed checkout with a supported Go toolchain matching [CI](.github/workflows/ci.yml), as your usual user, verify dependencies and build for your workstation.

```sh
go mod verify &&
  go build -trimpath -o stacksmith ./cmd/stacksmith &&
  ./stacksmith --version &&
  ./stacksmith setup --help
```

On Windows, use PowerShell instead.

```powershell
go mod verify
if ($LASTEXITCODE -ne 0) { throw "Check the dependencies." }
go build -trimpath -o stacksmith.exe ./cmd/stacksmith
if ($LASTEXITCODE -ne 0) { throw "Build failed." }
.\stacksmith.exe --version
.\stacksmith.exe setup --help
```

Expect `dev` for a local build. Use `./stacksmith` or `.\stacksmith.exe` in place of `stacksmith` until it is on your PATH.

## Code map

| Task | Start here | Focused check |
| --- | --- | --- |
| Commands, help, prompts and reports | [CLI](cmd/stacksmith) | `go test ./cmd/stacksmith` |
| Docker inventory, Tailscale and health checks | [Discovery](internal/discovery) | `go test ./internal/discovery` |
| SSH, inventory and canary batches | [Fleet](internal/fleet) and [rollout](internal/rollout) | `go test ./internal/fleet ./internal/rollout` |
| Approval, journal or host lock | [Control](internal/control), [plan](internal/plan) and [state](internal/state) | `go test ./internal/plan ./internal/control` |
| Bootstrap, adoption and socket access | [Base](internal/base), [adoption](internal/adopt), [filter](internal/filter) | `go test ./internal/base ./internal/adopt ./internal/filter` |
| Local descriptors and private preparation | [Catalogue](internal/catalog) | `go test ./internal/catalog` |
| Backups, updates or egress | [Recovery](internal/recovery), [maintenance](internal/maintenance), [Iron](internal/egress) | `go test ./internal/recovery ./internal/maintenance ./internal/egress` |
| Installer, CLI replacement and removal | [Launcher](scripts/start), [signed installer builder](scripts/build-installer), [offline recovery](scripts/recover), [CLI lifecycle](internal/cliupdate), [release fixtures](tests/cli-release.py) | `bash tests/verify-release.sh` and `go test ./internal/cliupdate ./tests` |

## Safe tests

Start with an ordinary account, a reviewed checkout and a dedicated branch. Use [CI's toolchain](.github/workflows/ci.yml) for reproducibility and the [workstation build](#build-and-test) for your OS. Avoid installing a development build over a signed executable.

Use the [vision](VISION.md) and [shared vocabulary](UBIQUITOUS_LANGUAGE.md) when changing a task. Check that `stacksmith` shows the version and help and exits without starting an inspection. Check `--verbose` and plain output at 20, 44 and 80 columns.

For [artwork](assets/brand/README.md) changes, check [the Portainer SVG](brand.go) in light and dark themes. Check the visible path bounds against the sidebar viewBox at 155 × 55. Portainer supplies the surrounding space. At 240 pixels wide, sign-in keeps the original dark tile. Recheck both sizes if Portainer changes its layout.

Keep the [install command](README.md#install-the-cli) stable across releases. Review [launcher trust and verifier changes](docs/releasing.md#maintain-the-verifier-pins) separately.

For a small help change, edit [the command topics](cmd/stacksmith/help.go), add a transcript expectation and run the focused CLI tests. Inspect the result with `./stacksmith setup --help`. No Docker, SSH or credentials are needed.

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
python3 -m unittest discover -s internal/maintenance/assets -v
bash tests/verify-release.sh
shellcheck scripts/start scripts/build-installer scripts/recover tests/verify-release.sh
bash scripts/build-installer | shellcheck -
```

## Integration tests

A reviewed catalogue can be checked with `STACKSMITH_TEST_CATALOG=/absolute/checkout go test -count=1 ./internal/catalog`. This reads descriptors and templates and uses temporary test resources. It never runs Compose or reads deployment environment files.

`go test ./internal/rollout` exercises a synthetic coordinator. `go test -count=1 -run TestRestic ./internal/recovery` uses a temporary repository to check encrypted backup, exact readback, invalid payloads and passwords. The discovery and maintenance fixtures run without a Docker socket, real services or privileged access.

Use a **disposable Linux runner** for [the CI workflow](.github/workflows/ci.yml). Never run live scripts with access to a workstation, production Docker socket, real tailnet, production credentials or existing service state. Use only synthetic inventories, identities and data. Destroy the isolated environment after collecting sanitized results.

- The Linux job checks privileged catalogue ownership, Docker adoption, refusal on drift and replay, encrypted recovery, Traefik routing, timer preservation and [observer access](tests/observer.sh) on real systemd. Some scripts create services, bind ports, manipulate accounts or start containers. [Portainer access](internal/base/access_linux_test.go) uses disposable TLS, local addresses and a simulated operator-controlled forward. A [separate namespace](internal/base/ports_linux_test.go) checks that a nonroot process without capabilities cannot bind a free low port, then connects to Traefik on 80 and 443 on both aliases and forces a known collision. It publishes no ports and changes no host settings. The [image check](internal/maintenance/registry_linux_test.go) compares current public Docker manifests and version tags with local Docker metadata without starting the containers.
- [Maintenance](tests/live-maintenance.sh) checks real systemd timers, including a pause while an updater is running. A [separate boot test](tests/boot-maintenance.sh) starts a network-isolated systemd guest with a protected copy of the CLI. It verifies observer retirement, then installs and removes a socket-activated filter with a simulated Docker inventory. Two more boots check that a timer paused through the CLI stays disabled. The runner itself never reboots.
- The native AMD64 and ARM64 jobs [rebuild v0.1.0 through v0.7.1](docs/releasing.md#reproduction-and-tests) and exercise the README installer, upgrades, offline recovery and rollback. Three synthetic versions cover a stable installation, a one-time CLI trial and a later stable update. [First update and interruption tests](tests/offline-recovery.py) exercise the actual older updaters. `tests/cli-release.py` writes system paths inside a network-disabled disposable container with simulated downloads and signatures. Run it through the job, never directly on a host. The [operator session test](tests/operator-session.py) simulates sign-in under an ordinary UID. A separate administrator process checks the exact request. Neither modifies sudo policy.
- Both architectures run [readiness](tests/readiness.py), [guided setup](tests/setup.py) and [removal](tests/uninstall.py) with the release candidate in network-disabled containers. These tests use synthetic inventories, real socket binds and pseudoterminals. Removal uses simulated Docker and systemd responses. It covers the Server, Agent, Traefik, filter, retained volumes and interrupted erasure. Check that the token never appears on either output stream and that signals during hidden input restore terminal echo.
- Fresh containers on each architecture download and verify signed v0.3.0 through v0.6.0 in strict mode, compare installed bytes with the recorded digests and check temporary Cosign cleanup. Each needs public HTTPS access to GitHub and Sigstore and the distribution's curl package. It has no credentials, writable host paths or Docker socket.
- For changes to the operator path, check the [terminal walkthrough](tests/terminal.py) and [documentation tests](tests/docs.py). Feedback from operators and contributors after release informs subsequent versions. Public signing, real DNS, tailnet access, authenticated Portainer rollout and recovery cutover remain separate operator decisions.

CI pairs recorded CLI sessions in each test step. A missing mode or
different exit code fails the check. To inspect the actual conversations,
save one complete CI log per job.
Run `python3 tests/check-sessions.py arm64.log amd64.log linux.log` to
match concise and verbose cases within each job by task, width and exit
code. Use `--index` to locate the original lines. Read both streams and
follow the next step. Matching labels alone cannot establish the quality
of the output. Keep labels free of credentials, IDs and private paths.

## Try it with a new operator

Give someone unfamiliar with Stacksmith a disposable host and the README.
Use a separate test environment with no production data, accounts or
access. Let them work from their usual terminal. Give them one goal at a
time without naming a command.

| Goal for the participant | What to watch for |
| --- | --- |
| Sign in to Portainer on this host over HTTPS. | Can they distinguish installing the CLI, saving settings and starting services? Can they find the sign-in address and identify the right Docker host? |
| Manage this Docker host from the Portainer Server you already use. | Can they keep the existing Server, check private access, register this host and recognize its workloads? |
| Keep a record of what’s running without changing who manages it. | Can they see which components were detected and correct a choice? |
| Find out which services would restart. Leave them running. | Can they stop after review and confirm the schedule stayed in place? |
| Update the CLI without interrupting services. | Do they recognize routine success and identify an extra installation when a recovery tool is missing? |
| Review a CLI update without installing it. Return to it later. | Can they find the saved review and tell whether it is still usable? |
| Retire a test installation and check the outcome after losing the terminal. | Can they distinguish retained data from permanent loss and check the result without the CLI? |

Start each goal from a known state. Supply test-only DNS, credentials
and devices for sign-in. For the second goal, provide a separate test
Server and authorization for a restricted private connection. Give the
two setup goals to different newcomers. Stop at a missing prerequisite
or uncertain result. Pause observation during private input.

After sign-in, ask which host and workloads they can see. Record whether
Portainer opened on Home or the Environment Wizard and whether they could
return using the existing account. Check access from an [allowed and a
denied or revoked test device](docs/bootstrap.md#check-access-from-another-device).
Record only the access role and the outcome. A successful HTTPS check
does not demonstrate a browser sign-in.

Keep the goal, first hesitation, counts of lookups, repeated decisions
and interruptions, and whether the person finished, stopped safely or
needed help. Exclude names, commands containing private data, IDs and
recordings. Fix the first confusing step and repeat with someone new.

Record returning operators separately. After a disconnect or an eligible
CLI reinstall, can they recognize their saved work, decline management
and confirm the same services and settings remain? Keep scripted
checks separate from both kinds of operator experience.

For an [authorized candidate trial](docs/release.md#try-one-cli-candidate),
use a disposable installation with running services and a compatible stable
reader. Have a returning operator check an ordinary task, its data and
history before the trial. From a fresh session, ask them to locate the
previous executable, explain what the offline check established and decide
whether it is safe to return. Repeat the checks on the candidate and after
returning to stable. Record where help was needed or why the trial stopped.
Leave this exercise open when a compatible candidate or permission is missing.

## Submit a pull request

Keep human and automated paths on the same checks. Include a regression test for changed behavior, expected stdout, stderr and exit codes. Explain the operator impact, recovery after interruption, checks you ran and what remains unverified. Link the issue and request independent review. Address findings and request another review after changes.

Tagging, signing, publication and reproducible release builds belong to the [maintainer procedure](docs/releasing.md#maintainer-procedure). A merged PR or passing test run alone does not authorize publication.
