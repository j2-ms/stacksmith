# Stacksmith Core

Inspect Linux Docker hosts and review one change at a time. Stacksmith can record baselines, prepare private application files, maintain Portainer infrastructure and rehearse recovery. **Portainer keeps deploying your application stacks.** Existing credentials, projects, volumes and update schedules stay with their current owners until you explicitly approve a change.

[Install](docs/release.md#first-install) · [Update](docs/release.md#update-the-cli) · [Roll back](docs/release.md#interruption-and-rollback) · [Uninstall or reinstall](docs/release.md#uninstall-the-cli) · [Get help](docs/release.md#troubleshooting) · [Contribute](CONTRIBUTING.md)

## First five minutes

| Where you are | What to use |
| --- | --- |
| Windows or macOS workstation | [Build a reviewed checkout](#build-and-test) as your usual user for inspection and catalogue browsing. There are no signed desktop binaries. |
| Linux workstation | [Verify and install a signed AMD64 or ARM64 build](docs/release.md#first-install) with an authorized administrator, or [build locally](#build-and-test). Use your ordinary account to inspect. |
| Linux host you manage | [Install the verified CLI](docs/release.md#first-install) at `/usr/local/bin/stacksmith`. No checkout is required. Local changes require authorized root access. |

Use the [release page](https://github.com/j2-ms/stacksmith/releases) for instructions matching your version. Obtain the tag and full commit from an independent approval record. Verify the installer before running it.

### Inspect from your workstation

Use an existing Tailscale SSH login. Replace `operator@compute` with your destination. The Linux target needs Python 3 and access to Docker for a complete container inventory. This read-only probe installs nothing there.

```sh
stacksmith inspect operator@compute
```

For example, a partial observation might show

```text
compute · Partial inspection (exit 2)
12 containers seen
Tailscale status unknown
Credentials and journals unchecked
Check journals directly on compute

Review remote findings
stacksmith doctor operator@compute
```

**Exit 2 means there is more to check.** Remote doctor uses the same limited evidence. Unavailable Docker inventory is different from a confirmed empty list. Check private state on the host. [Inspect a fleet](docs/operators.md#first-look-before-installation) with the same read-only probe or use `--verbose` for detail.

### On the Linux host

Start with `/usr/local/bin/stacksmith status`. No adoption is required. Run `stacksmith` in an interactive terminal for the platform's guided menu. Use `stacksmith inspect --help` for one task, or [explicit commands with `--json`](docs/operators.md#agent-contract) for automation.

If you have authorized root access and want to [record an existing installation](docs/operators.md#baseline-a-host), inspect first and save a plan.

```sh
sudo stacksmith discover
sudo stacksmith plan adopt --component maintenance
```

Review the host, impact, recovery and expiry. Enter in the menu defers the plan. Only after approval use the displayed apply command with its full ID on that host within 15 minutes. Check `sudo stacksmith doctor` afterward. A lost receipt calls for a host and journal check before any further action. For a new deployment, follow [bootstrap](docs/bootstrap.md).

## Where things live

| Component | Responsibility |
| --- | --- |
| This repository | CLI, embedded base Compose, filtered Docker discovery, updater compatibility and recovery |
| [Application catalogue](https://github.com/MichaelSchmidle/stacksmith) | Independent Portainer Git or Docker Compose deployments and service descriptors |
| [Optional private inventory](https://github.com/MichaelSchmidle/stacksmith-infrastructure) | Hostnames, roles and approved project names. No credentials or deployment hooks. |
| Host or secret manager | Configuration, generated secrets, endpoint keys, recovery passwords and approval state |

### Prepare an application

Use a reviewed checkout of the catalogue at a revision with [service descriptors](internal/catalog/README.md). The CLI reads local files and never runs catalogue hooks. Repeat `--catalog` to search multiple sources. Use one source when an app ID is ambiguous.

```sh
stacksmith catalog search paper --catalog /srv/catalogue
stacksmith secrets list paperless --catalog /srv/catalogue
sudo stacksmith prepare paperless --catalog /srv/catalogue --plan
```

For a fresh application, review and apply the plan, then run `sudo stacksmith verify paperless --catalog /srv/catalogue`. Pass the private handoff and remaining settings to Portainer securely. Stacksmith leaves application deployment to Portainer. Preserve existing credentials when adopting applications.

### Operator guide

| Task | Start here |
| --- | --- |
| Inspect Docker, Tailscale, ownership and incomplete evidence | [Discovery](internal/discovery/README.md) |
| Prepare a server, combined host, Agent or standalone filter | [Bootstrap](docs/bootstrap.md) |
| Allow a co-located agent to read health without administrative access | [Observer timer](contrib/observer/README.md) |
| Check the existing updater or opt into a new timer | [Maintenance](internal/maintenance/README.md) |
| Back up Portainer, validate application exports or stage an isolated restore | [Recovery](internal/recovery/README.md) |
| Coordinate version-matched Agents after the server upgrade | [Canary and batch approvals](internal/rollout/README.md) |
| Prepare and check controlled egress | [Iron Proxy](docs/iron-proxy.md) |
| Install, update or recover the Linux CLI | [Signed releases and rollback](docs/release.md) |

## Build and test

From a reviewed checkout with a supported Go toolchain matching [CI](.github/workflows/ci.yml), as your usual user, verify dependencies and build for your workstation.

```sh
go mod verify &&
  go build -trimpath -o stacksmith ./cmd/stacksmith &&
  ./stacksmith --version &&
  ./stacksmith inspect --help
```

On Windows, use PowerShell instead.

```powershell
go mod verify
if ($LASTEXITCODE -ne 0) { throw "Check the dependencies." }
go build -trimpath -o stacksmith.exe ./cmd/stacksmith
if ($LASTEXITCODE -ne 0) { throw "Build failed." }
.\stacksmith.exe --version
.\stacksmith.exe inspect --help
```

Expect `dev` for a local build. Use `./stacksmith` or `.\stacksmith.exe` in place of `stacksmith` until it is on your PATH. See the [contributor guide](CONTRIBUTING.md) for focused tests, disposable integration environments, private reporting and pull requests.

## License

Stacksmith Core is licensed under the [Apache License, Version 2.0](LICENSE). See [NOTICE](NOTICE) for third-party licenses and attribution. The separate application catalogue, container images and external tools retain their own terms.

Run `stacksmith licenses` to read both files offline, or `stacksmith licenses --json` for machine-readable output. Each [signed release](docs/release.md) also provides both files for review before installation.
