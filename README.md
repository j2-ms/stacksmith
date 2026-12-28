<picture>
  <source media="(prefers-color-scheme: dark)" srcset="assets/brand/logo/stacksmith-lockup-on-dark.svg">
  <img alt="Stacksmith" src="assets/brand/logo/stacksmith-lockup.svg" height="56">
</picture>

# Stacksmith Core

Inspect Linux Docker hosts, spot gaps in their setup and review one change at a time. Stacksmith can prepare a new host or help look after an existing one. **Portainer keeps deploying your applications.**

**First install on Linux AMD64 or ARM64** · An authorized administrator with sudo, Bash, GNU coreutils, system curl, `cmp`, CA certificates and [Cosign](docs/release.md#first-install) can install one executable at `/usr/local/bin/stacksmith`. Have the independently approved release tag and full commit ready.

```bash
sudo /bin/bash -pec 'PATH=/usr/bin:/bin; f=$(mktemp /root/ss.XXXXXXXX); trap "rm -f $f" EXIT; curl -qfsm60 --max-filesize 8192 -o "$f" https://raw.githubusercontent.com/j2-ms/stacksmith/v0.3.0/scripts/start 2>/dev/null || { echo "Check curl and GitHub access" >&2; exit 1; }; echo "9a942973a7721b088e6b3ce55ca009e0dc449bbbefff3d1e0c20789ca2b41dc7  $f" | sha256sum -c --quiet -; /bin/bash -p "$f"'
```

Use the command from a trusted copy of this README. Its SHA-256 pin checks the launcher before it runs. The launcher verifies the signed installer for the release you enter. The installer verifies both binaries and the exact checksum list, refuses an existing path and prints the installed version and first check. [Review the checks and save recovery instructions](docs/release.md#first-install).

## First five minutes

As your usual user, try a read-only check on the Linux host.

```sh
/usr/local/bin/stacksmith status
```

Look for the host name and what Stacksmith could read. **Exit 2** means some evidence is missing. You can start here without adopting anything. Run `stacksmith` in a terminal for the menu, `stacksmith inspect --help` for one task or use [`--json` for scripts](docs/operators.md#agent-contract).

### Update or remove the CLI

[Save the recovery tool](docs/release.md#save-the-recovery-tool) before changing the installation. On an installed Linux host, open the trusted copy in a terminal.

```sh
sudo /usr/local/bin/stacksmith
```

Choose **11** to [update the CLI](docs/release.md#update-the-cli) or **12** to [preview removal](docs/release.md#uninstall-the-cli). Review the target, impact and recovery. Enter defers the change. Only after approval type `apply` followed by a space and the full plan ID. Services, credentials and workloads stay in place. With v0.3.0, **13** shows [saved work and removal blockers](docs/work.md) without creating a plan.

[Find the active copy](docs/release.md#find-the-active-copy) · [Check after a disconnect](docs/release.md#check-the-installed-file) · [Roll back](docs/release.md#interruption-and-rollback) · [Reinstall](docs/release.md#verify-removal-and-reinstall) · [Get help](docs/release.md#troubleshooting)

### Inspect from your workstation

On Linux use a [signed release](https://github.com/j2-ms/stacksmith/releases). Windows and macOS support inspection and catalogue browsing with a [local workstation build](CONTRIBUTING.md#build-and-test).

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

Review remote findings (shell command)
stacksmith doctor operator@compute
```

**Exit 2 means there is more to check.** Remote doctor uses the same limited evidence. Unavailable Docker inventory is different from a confirmed empty list. Check private state on the host. [Inspect a fleet](docs/operators.md#first-look-before-installation) with the same read-only probe or use `--verbose` for detail.

### On the Linux host

If you have authorized root access and want to [record an existing installation](docs/operators.md#baseline-a-host), inspect first and save a plan.

```sh
sudo /usr/local/bin/stacksmith discover
sudo /usr/local/bin/stacksmith plan adopt --component maintenance
```

Review the host, impact, recovery and expiry. Enter in the menu defers the plan. Only after approval use the displayed apply command with its full ID on that host within 15 minutes. Check `sudo /usr/local/bin/stacksmith doctor` afterward. A lost receipt calls for a host and journal check before any further action. For a new deployment, follow [bootstrap](docs/bootstrap.md).

## Where things live

| Component | Responsibility |
| --- | --- |
| This repository | CLI, embedded base Compose, filtered Docker discovery, updater compatibility and recovery |
| Your application catalogue | Independent Portainer Git or Docker Compose deployments and service descriptors |
| Optional private inventory | Hostnames, roles and approved project names. No credentials or deployment hooks. |
| Host or secret manager | Configuration, generated secrets, endpoint keys, recovery passwords and approval state |

### Prepare an application

Use a reviewed checkout of the catalogue at a revision with [service descriptors](internal/catalog/README.md). The CLI reads local files and never runs catalogue hooks. Repeat `--catalog` to search multiple sources. Use one source when an app ID is ambiguous.

```sh
stacksmith catalog search paper --catalog /srv/catalogue
stacksmith secrets list paperless --catalog /srv/catalogue
sudo /usr/local/bin/stacksmith prepare paperless --catalog /srv/catalogue --plan
```

For an existing project, [record a baseline](docs/operators.md#baseline-a-host) and preserve credentials and volumes during migration. For a fresh application, review and apply the plan, then run `sudo /usr/local/bin/stacksmith verify paperless --catalog /srv/catalogue`. Pass the private handoff and remaining settings to Portainer securely. Stacksmith leaves application deployment to Portainer.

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

<a id="build-and-test"></a>

## Contribute

[Contributor guide](CONTRIBUTING.md#build-and-test) · [Report a problem safely](docs/release.md#report-a-problem)

## License

Stacksmith Core is licensed under the [Apache License, Version 2.0](LICENSE). See [NOTICE](NOTICE) for third-party licenses and attribution. The separate application catalogue, container images and external tools retain their own terms.

Run `stacksmith licenses` to read both files offline, or `stacksmith licenses --json` for machine-readable output. Each [signed release](docs/release.md) also provides both files for review before installation.
