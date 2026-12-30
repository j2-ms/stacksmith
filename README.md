<picture>
  <source media="(prefers-color-scheme: dark)" srcset="assets/brand/logo/stacksmith-lockup-on-dark.svg">
  <img alt="Stacksmith" src="assets/brand/logo/stacksmith-lockup.svg" height="56">
</picture>

# Stacksmith Core

> [!WARNING]
> Stacksmith Core is in v0. Expect breaking changes until v1.
> [Check what to do before upgrading](docs/release.md#before-upgrading).

Inspect Linux Docker hosts, spot gaps in their setup and review one change at a time. Stacksmith can prepare a new host or help look after an existing one. **Portainer keeps deploying your applications.**

The commands below target **v0.5.0**. Until that release is published, use the [v0.4.0 installation instructions](https://github.com/j2-ms/stacksmith/blob/v0.4.0/README.md#stacksmith-core) and its [pinned recovery tool](https://github.com/j2-ms/stacksmith/blob/v0.4.0/docs/release.md#save-the-recovery-tool).

**First install on Linux AMD64 or ARM64** · Use a trusted copy of this README and an administrator account with sudo, Bash, GNU coreutils, system curl, `cmp`, CA certificates and Python 3.10+. No Go or system Cosign required. In a terminal, review the version, architecture and commit, then type `install` once to create `/usr/local/bin/stacksmith`. Enter cancels.

```bash
sudo /bin/bash -pec 'PATH=/usr/bin:/bin; f=$(mktemp /root/ss.XXXXXXXX); trap "rm -f $f" EXIT; curl -qfsm60 --max-filesize 65536 -o "$f" https://raw.githubusercontent.com/j2-ms/stacksmith/v0.5.0/scripts/start 2>/dev/null || { echo "Check curl and GitHub access" >&2; exit 1; }; echo "db7fccf5b0c8d1cc8beb51076186dcca45bf3a34a66b1ce5efacfdf7c1bb5326  $f" | sha256sum -c --quiet -; /bin/bash -p "$f" --start'
```

**Published stable** trusts the Stacksmith publisher to choose the latest release. For **[strict selection](docs/release.md#strict-selection)**, add `--strict` after `--start` inside the final quote and enter an independently approved tag and full commit. Both paths check the pinned launcher, verify the installer before execution, then verify both signed binaries and the exact checksum list. A [temporary pinned Cosign](docs/release.md#first-install) is used if needed. No services start.

**Already on v0.3.0?** The installed verifier needs [system Cosign](docs/release.md#system-cosign-for-v030) and an independently approved tag and full 40-character commit. A user Go install or package symlink can fail its checks. Choose **11** in the administrator menu or follow the [strict preview and approval steps](docs/release.md#update-the-cli). The separate **64-character plan ID** approves only the reviewed plan. On v0.4.0, menu 11 can select stable and still uses the full plan ID.

## First five minutes

On Linux, make sure your shell finds the verified installation. Before using `sudo stacksmith`, [check that sudo finds the same copy](docs/release.md#find-the-active-copy).

As your usual user, try a read-only check.

```sh
stacksmith status
```

Look for the host name and what Stacksmith could read. **Exit 2** means some evidence is missing. You can start here without adopting anything. Run `stacksmith` in a terminal for the menu, `stacksmith inspect --help` for one task or use [`--json` for scripts](docs/operators.md#agent-contract).

### Update or remove the CLI

[Save the recovery tool](docs/release.md#save-the-recovery-tool) and finish pending work. On **v0.5.0**, start with `stacksmith` as your usual user. For an older version, open its administrator menu.

```sh
sudo stacksmith
```

Choose **11** to [update Stacksmith](docs/release.md#update-the-cli) or **12** to [check removal](docs/release.md#uninstall-the-cli). Choice **13** shows [saved work](docs/work.md). In v0.5.0, you can recheck a deferred change and decide from there. Opening a record starts nothing.

| Goal on v0.5.0 | Run in a Linux terminal | What stays in place |
| --- | --- | --- |
| Check for and install the signed stable CLI | `stacksmith update` | Services, timers and data |
| Review managed services on this host | `stacksmith upgrade` | The CLI, applications, other hosts and schedules |
| Review the previous routine service update | `sudo stacksmith plan update` | Portainer Server and the CLI |

The terminal can ask for administrator access through sudo. Signing in grants access. You decide whether to start a change after reviewing the host, effects and recovery. Answer **y** at `[y/N]` or type the requested word for a higher-impact change. **Enter** leaves the plan for later. Review it within 15 minutes. For [scripts](docs/operators.md#agent-contract), use explicit previews and a separate full-ID command. Bare `update` on v0.4.0 meant service maintenance.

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

Check findings over a new SSH connection
stacksmith doctor operator@compute
```

**Exit 2 means there is more to check.** Remote doctor uses the same limited evidence. Unavailable Docker inventory is different from a confirmed empty list. Check private state on the host. [Inspect a fleet](docs/operators.md#first-look-before-installation) with the same read-only probe or use `--verbose` for detail.

### On the Linux host

For a new Server, [check reserved names and ports](docs/bootstrap.md#check-server-readiness) before configuring DNS. Once you have the management hostname and a dedicated Cloudflare token, [guided setup](docs/bootstrap.md#guided-server-setup) can save private settings. You decide whether to start services after reviewing the installation.

```sh
stacksmith init server --check
stacksmith init server --setup
```

If you have authorized root access and want to [record an existing installation](docs/operators.md#baseline-a-host), inspect first and save a plan.

```sh
sudo stacksmith discover
sudo stacksmith plan adopt --component maintenance
```

Review the host, impact, recovery and expiry. If authorized, run the displayed apply command within 15 minutes. It starts the change without another prompt. Check `sudo stacksmith doctor` afterward. If you lose the result, check the host and journal before doing anything else. For a new deployment, follow [bootstrap](docs/bootstrap.md).

## Where things live

| Component | Responsibility |
| --- | --- |
| This repository | CLI, embedded base Compose, filtered Docker discovery, updater compatibility and recovery |
| Your application catalogue | Independent Portainer Git or Docker Compose deployments and service descriptors |
| Optional private inventory | Hostnames, roles and approved project names. No credentials or deployment hooks. |
| Host or secret manager | Configuration, generated secrets, endpoint keys, recovery passwords and approval state |

### Prepare an application

Use a reviewed checkout of the catalogue at a revision with [service descriptors](internal/catalog/README.md). The CLI reads local files and never runs catalogue hooks. In the menu, choose **4** to search, then select the displayed number to see required inputs. On Linux, **f** reviews private file preparation for a new deployment. Repeat `--catalog` to search multiple sources. Use one source when an app ID is ambiguous.

```sh
stacksmith catalog search paper --catalog /srv/catalogue
stacksmith secrets list paperless --catalog /srv/catalogue
sudo stacksmith prepare paperless --catalog /srv/catalogue --plan
```

For an existing project, [record a baseline](docs/operators.md#baseline-a-host) and preserve credentials and volumes during migration. For a fresh application, review and apply the plan, then run `sudo stacksmith verify paperless --catalog /srv/catalogue`. Pass the private handoff and remaining settings to Portainer securely. Stacksmith leaves application deployment to Portainer.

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
