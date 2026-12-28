# Stacksmith Core

Manage Portainer hosts one reviewed change at a time. Start by inspecting what is already there. Keep the existing controller, credentials, projects, volumes and updater while you decide what to bring under management.

**[Adopt a running installation](docs/operators.md)** · **[Start a new host](docs/bootstrap.md)** · **[Run as an agent](docs/operators.md#agent-contract)** · **[Rehearse recovery](internal/recovery/README.md)**

## First five minutes

On Linux AMD64 or ARM64, [verify and install a signed release](docs/release.md#first-install) with an independently approved tag and commit. No source checkout is needed. To replace an installed CLI, [plan a CLI update](docs/release.md#update-the-cli) with `stacksmith update cli --tag vX.Y.Z --commit <full-sha>`, review it and apply the returned ID. The previous executable remains available for rollback.

Use a trusted build on the operator's machine. These inspection commands require existing Tailscale SSH access and Python on the target. They install nothing there. A partial result exits with code 2 and explains what is unverified.

```sh
stacksmith inspect operator@compute
stacksmith doctor operator@compute
stacksmith inspect --fleet --inventory fleet.local.yml
```

Run `stacksmith` in a terminal for the guided menu. Windows and macOS offer inspection and catalogue browsing. Linux adds local host management. Scripts should pass an explicit command and `--json`. Both interfaces share the same checks. Use `stacksmith --help` for the short reference.

```sh
sudo stacksmith discover
sudo stacksmith plan adopt --component maintenance
```

Review the proposed changes and what stays untouched. With approval, use the displayed `sudo stacksmith apply --plan <id>` command. Apply only on the specified host, within 15 minutes. Verify with `sudo stacksmith doctor`. Repeating adoption preserves the original baseline. A single-use plan never grants privileges by itself.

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

Use a trusted checkout and a supported Go toolchain matching [CI](.github/workflows/ci.yml). For a local development binary run

```sh
go mod verify
go vet ./...
go test ./...
go build -trimpath -o stacksmith ./cmd/stacksmith
./stacksmith --version
```

Windows workstations can use `go build -o stacksmith.exe ./cmd/stacksmith` for inventory inspection and catalogue browsing. Host changes require Linux and authorized root access. Build from reviewed sources separately from the privilege needed to install. The release workflow is manual.

CI runs race tests, the updater's Python suite, Linux AMD64 and ARM64 builds, real Docker adoption and replay checks, encrypted recovery, Traefik routing through the filter, Portainer and timer preservation, and observer permissions on disposable runners. Do not run integration scripts against a workstation or live server. Authenticated fleet rollouts, public signing, production DNS, certificate issuance, tailnet authorization and recovery cutover require separate operator verification.

## License

Stacksmith Core is licensed under the [Apache License, Version 2.0](LICENSE). See [NOTICE](NOTICE) for third-party licenses and attribution. The separate application catalogue, container images and external tools retain their own terms.

Run `stacksmith licenses` to read both files offline, or `stacksmith licenses --json` for machine-readable output. Each [signed release](docs/release.md) also provides both files for review before installation.
