<picture>
  <source media="(prefers-color-scheme: dark)" srcset="https://raw.githubusercontent.com/j2-ms/brand/main/marks/stacksmith-lockup-on-dark.svg">
  <img alt="" src="https://raw.githubusercontent.com/j2-ms/brand/main/marks/stacksmith-lockup.svg" height="56">
</picture>

# Stacksmith

> [!WARNING]
> Stacksmith is in v0. Expect breaking changes until v1.
> [Check what to do before upgrading](docs/release.md#before-upgrading).

Stacksmith helps you run Docker apps on your own Linux host. It sets up
**Portainer** so you can deploy and manage apps in a browser, and **Traefik**
so you can reach them over HTTPS. The CLI handles the Docker network,
Compose files and service checks. Later you can use it to back up Portainer,
upgrade services or connect another host.

[Install the CLI](#install-the-cli) · [Set up Portainer](#sign-in-to-portainer) ·
[Resume setup or inspect a host](#already-running-containers)

<a id="first-five-minutes"></a>

## Install the CLI

On the Linux host, use your usual login with sudo. You’ll need AMD64 or
ARM64, Bash, curl, Python 3.10+ and [standard system tools](docs/release.md#first-install).
Already have Stacksmith? [Check before updating](#update-or-remove-the-cli).

Use the same command for every stable release. It checks the launcher,
shows the version and asks before installing the CLI. No services start.
Releases with offline recovery also install `stacksmith-recover` so you
can check an interrupted update even if Stacksmith cannot start.

```bash
sudo /bin/bash -pec 'PATH=/usr/bin:/bin; f=$(mktemp /root/ss.XXXXXXXX); trap "rm -f $f" EXIT; curl -qfsm60 --max-filesize 65536 -o "$f" https://raw.githubusercontent.com/j2-ms/stacksmith/main/scripts/start 2>/dev/null || { echo "Check curl and GitHub access" >&2; exit 1; }; echo "3dbcf68579315df79baeb2c27624ccb001beaf41be4edef37e82ec1a02eed68e  $f" | sha256sum -c --quiet -; /bin/bash -p "$f" --start'
```

Review the [signed release](docs/release.md#first-install) and type
`install`. Enter cancels. Follow the installer’s instructions to
[check which copy runs](docs/release.md#find-the-active-copy).
If `setup` is missing or goes straight to Server setup on a new host,
see [earlier versions](docs/bootstrap.md#earlier-versions).

## Sign in to Portainer

On the Docker host, run this from your usual login in a private terminal.

```sh
stacksmith setup
```

**Run Portainer here.** Choose the first option. Have Docker Engine with Compose, systemd and
Tailscale ready. Connect your browser device to Tailscale too.
Setup checks the host and shows its Tailscale address before asking for
private settings. For a separate [Server readiness report](docs/bootstrap.md#check-server-readiness)
before setup, run `stacksmith init server --check`. It needs no credentials.

1. Point the [Portainer hostname](docs/bootstrap.md#management-dns-and-credentials)
   at the Tailscale address shown. An A record or CNAME works. Turn off
   Cloudflare proxying.
2. Enter the certificate contact email. Choose your devices by name.
   Decide whether local processes may use the API for backups and
   upgrades. Enter keeps local access to status only.
   Give the Cloudflare token only at the hidden prompt.
3. Review who gets access. Type **y** to save private settings.
   To install, answer **y** and enter a unique temporary password at the
   hidden prompt. Enter without a password keeps the settings for later.
4. In your browser on an allowed device, open the printed HTTPS address.
   Sign in as `admin` with the temporary password. If Portainer shows the
   **Environment Wizard**, wait for Docker to connect and choose **Get Started**.
   If you're on **Home** already, skip that step.
5. Change the password under **My account**. Sign in again. On **Home**,
   open **local** and [verify the Docker hostname and workloads](docs/bootstrap.md#complete-sign-in).
   A successful HTTPS check alone cannot confirm sign-in.

**Already use Portainer elsewhere?** Choose the second option. Arrange a
[private route from the Server to the Agent](docs/bootstrap.md#register-the-agent)
on TCP 9001. Allow this host to read Server status over HTTPS. Confirm the
destination before entering the shared secret privately. Only the Agent
runs here. Check **Home** for an existing environment before registering
it separately in Portainer.

[Walk through setup](docs/bootstrap.md#guided-server-setup) ·
[Connect to an existing Portainer](docs/bootstrap.md#join-an-agent)

<p align="center">
  <img src="https://raw.githubusercontent.com/j2-ms/brand/main/covers/stacksmith.jpg" width="576" alt="Stacksmith by j2.ms. Run Docker apps on your own Linux server. At dusk a ginger cat inspects three small computers stacked by the window.">
</p>

## Already running containers?

Disconnected while updating the CLI? [Check the installed file offline](docs/release.md#interruption-and-rollback) first with `sudo stacksmith-recover`.

After a setup disconnect or [CLI reinstall](docs/release.md#verify-removal-and-reinstall),
run `stacksmith setup` on the same host. It looks for saved settings and
unfinished work, then asks before checking existing services. Sign in with
your existing account. For other tasks, use [`stacksmith resume`](docs/work.md).
You can come back tomorrow. Stacksmith checks for changes before starting.

Inspect this host without changing it.

```sh
stacksmith status
```

Look for the hostname and what Stacksmith could read. Exit 2 means there’s
more to check. You can [record a baseline](docs/operators.md#baseline-a-host)
and keep managing your services as you do now.

### Find a task

Run `stacksmith` for the version and common tasks. Add `--help` to a
command for examples. Use `--verbose` to see checks and troubleshooting details.

```sh
stacksmith setup --help
stacksmith --help --verbose
```

[Commands for scripts](docs/operators.md#agent-contract) · [Get help](docs/release.md#troubleshooting)

### Manage a Linux host from your workstation

Sign in to the Linux host as usual, for example over SSH. Check that
you reached the intended machine. Run the installed CLI **there**.

```sh
stacksmith status
stacksmith doctor
```

For several installed hosts, a [workstation build](CONTRIBUTING.md#build-and-test)
can use ordinary SSH and a [private inventory](docs/operators.md#inspect-a-fleet).
[Move older scripts to installed checks](docs/operators.md#first-look-before-installation).
Tailscale networking can still provide private browser and Agent access.

### Update or remove the CLI

**Disconnected during a CLI update?** Run **`sudo stacksmith-recover`**
on the original host before starting the CLI. [Check the files and
journal offline](docs/release.md#interruption-and-rollback). Restoring
the previous version is a separate decision.

If you’re unsure which version is installed, run `stacksmith -v` on the
Linux host (`stacksmith --version` on clients without `-v`).
**On v0.4.0 or earlier, bare `update` runs service
maintenance.** Use the [older instructions](docs/release.md#update-the-cli).

**On v0.5.0 or v0.6.0**, [prepare the first update](docs/release.md#prepare-the-first-update)
even if you saved an installer. Wait for **Recovery ready** and save the
review privately. Select that update in `stacksmith resume` before its
15-minute deadline.

**On v0.7.0 or later**, [check for breaking changes](docs/release.md#before-upgrading)
and finish pending work first. To preview without installing, run
`stacksmith update cli --plan`.

**On v0.7.0 and v0.7.1**, `stacksmith update` asks before replacing
the CLI. [Save the review privately](docs/release.md#keep-an-independent-review)
before approving.

**On v0.8.0 or later**, `stacksmith update` in a local terminal installs
a routine signed stable update without another question. Stacksmith
checks the new version and keeps the previous copy. It asks before
adding or replacing the recovery tool or invalidating saved work.

| Goal | Command or guide |
| --- | --- |
| Update the CLI | [`stacksmith update`](docs/release.md#update-the-cli) |
| Upgrade services on this host | [`stacksmith upgrade`](internal/maintenance/README.md) |
| Continue a review | [`stacksmith resume`](docs/work.md) |
| Remove services, the CLI or both | [`stacksmith uninstall`](docs/uninstall.md) keeps data by default |
| Recover or remove the CLI | [Rollback](docs/release.md#interruption-and-rollback) · [Removal](docs/release.md#uninstall-the-cli) · [Reinstall](docs/release.md#verify-removal-and-reinstall) |

If the CLI or managed services are current, the interactive check ends
there. Type `details` where offered for the full evidence. For a saved
preview of service restarts, use `stacksmith upgrade --plan`.

**On v0.4.0 or earlier**, [save the recovery tool](docs/release.md#save-the-recovery-tool)
and the review details first. Bare `update` meant service maintenance.
[Migrate existing scripts](docs/release.md#migrate-service-commands-from-v040).
Check [sudo’s search path](docs/release.md#find-the-active-copy) before
opening the administrator menu.

```sh
sudo stacksmith
```

Choose **11** to update the CLI or **12** to review removal.
**On v0.3.0**, install [system Cosign](docs/release.md#system-cosign-for-v030)
and use menu **11** or the [strict preview](docs/release.md#update-the-cli)
with an independently approved tag and full commit. The separate
**64-character plan ID** approves the reviewed change.

## Where things live

| Component | Responsibility |
| --- | --- |
| This repository | CLI, embedded base Compose, filtered Docker discovery, updater compatibility and recovery |
| Your application catalogue | Independent Portainer Git or Docker Compose deployments and service descriptors |
| Optional private inventory | Hostnames, roles and approved project names. No credentials or deployment hooks. |
| Host or secret manager | Configuration, generated secrets, endpoint keys, recovery passwords and approval state |

### Prepare an application

Run `stacksmith catalog` in a reviewed checkout with [service descriptors](internal/catalog/README.md). Search and choose an app number to see its inputs. The CLI reads files without running catalogue hooks. Outside the checkout, use an absolute path. Repeat `--catalog` to search multiple sources, then choose one if the app ID is ambiguous.

```sh
stacksmith catalog search paper --catalog /srv/catalogue
stacksmith secrets list paperless --catalog /srv/catalogue
```

**Existing installation** — Run the same `secrets list` check on Linux against the same revision. Compare the inputs, directories and requirements. If the older CLI cannot read them, stop. Check files already prepared on that host with `sudo stacksmith verify paperless --catalog /srv/catalogue`. Preserve existing credentials and volumes during migration.

**Preview preparation** — To see what files would be created, run `sudo stacksmith prepare paperless --catalog /srv/catalogue --plan`. The preview saves a record without changing app files. If no changes are needed, there is nothing to approve. If files are missing for an existing app, locate its original settings before proceeding.

**New app** — After approval, Stacksmith creates and verifies the files. Give Portainer the private settings and remaining inputs securely. Check deployment and runtime health in Portainer.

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

[Vision](VISION.md) · [Ubiquitous Language](UBIQUITOUS_LANGUAGE.md) · [Contributor guide](CONTRIBUTING.md) · [Report a problem safely](docs/release.md#report-a-problem)

## License

Stacksmith is licensed under the [Apache License, Version 2.0](LICENSE). See [NOTICE](NOTICE) for third-party licenses and attribution. The separate application catalogue, container images and external tools retain their own terms.

Run `stacksmith licenses` to read both files offline, or `stacksmith licenses --json` for machine-readable output. Each [signed release](docs/release.md) also provides both files for review before installation.
