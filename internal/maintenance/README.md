# Maintenance ownership

The original Python implementation, service and timer from catalogue commit
`1bb1153` are embedded as source in `assets/`. Core inserts a policy extension
before Python's main entry point. It uses the original lock, transaction
journal, per-container identity checks, health checks and scoped rollback.
A script checksum distinguishes Core installations from the original.
The script and unit files on existing hosts are never rewritten.

[Upgrade this host](#upgrade-this-host) · [Check scheduling](../../docs/operators.md#will-maintenance-run-again) · [Pause and resume](#pause-and-resume) · [Retire a legacy updater](#retire-a-legacy-updater)

## Upgrade this host

Run `stacksmith upgrade` on the installed Linux host. When the managed images
all match, the terminal shows their running versions and exits. Nothing
needs approval and no saved work is added. A matching version label alone
cannot establish that the image is current.

If services need changes, review the host, versions, restarts and recovery.
Type `details` for image identities and backup evidence or use `--verbose`
for every check. For a saved preview without image pulls or restarts, run
`sudo stacksmith upgrade --plan`. This always stops before approval.
`--host` and `--fleet` cannot select this task. `stacksmith update` checks the CLI.

| Installation | Services checked in order |
| --- | --- |
| Server | Portainer Server, Traefik |
| Combined | Portainer Server, local Agent, Traefik |
| Joined Agent with routing | Agent, local Traefik |
| Joined Agent without routing | Agent |

Keep the private settings from [setup](../../docs/bootstrap.md). Stacksmith
checks those files against running containers, Compose hashes, the Agent's
private listener and mounts, and the active discovery filter for local
routing. It verifies the writable `stacksmith_portainer-data` volume at
`/data` and `stacksmith_traefik-certificates` at `/letsencrypt` where
installed. The router's `/run/stacksmith`, `/dynamic` and `/certs` binds
must remain read-only. If a check fails, preserve the mounts and volumes
for review with the owner.

Stacksmith requires a stable numeric Portainer version over verified HTTPS.
The local Agent must match the verified running Server after any migration.
An Agent host reads remote status only. Local router checks use its own
listener on port 443 and its private Traefik ping.

The review uses [Docker manifest inspection](https://docs.docker.com/reference/cli/docker/manifest/inspect/)
for Linux amd64 or arm64. For a changed `:latest` image it also checks up to
100 [Docker Hub tags](https://docs.docker.com/reference/api/hub/latest/operations/ListRepositoryTags/)
for a unique release version with the same platform digest and verifies
that release tag. Check registry access, rate limits and published images
if the target cannot be established. Stacksmith stops for ambiguous ownership,
pinned projects, unsupported versions or downgrades.

Only a Server replacement needs a [verified backup](../recovery/README.md#operation-and-verification).
The upgrade leaves the CLI, apps, other machines and timers alone. It needs
no scheduler. Wait for competing work to finish and resolve pending recovery.
After approval it holds the host and updater locks, downloads images by
digest and rechecks the review and backup before restarting any service.
It updates the corresponding local tags and keeps older images for recovery.

If the backup expires during the final checks, Stacksmith stops before
replacing the Server. Once it confirms the services are unchanged, it
reports them as **skipped**. Downloaded images and local tags may remain.
[Review a new backup](../recovery/README.md#operation-and-verification)
and start a fresh upgrade review. The previous plan is consumed.

After any failure, check [saved work](../../docs/work.md) and `status`.
**Current** and **changed** identify verified services. **Restored** means
the original Agent or router image passed recovery checks. Verify any
**unconfirmed** service before trying again. **Skipped** steps did not run.
Earlier changes can remain in place. Preserve `/var/lib/stacksmith-maintenance`,
the original images and backup. Never downgrade a migrated Portainer database.
Check authenticated Agent connectivity separately in Portainer.

## Actions

- `install` requires the bootstrap endpoint in the private file
  `/etc/stacksmith/status-url`. It refuses existing jobs and installations.
  Only a verified private directory from one-time upgrades before the first
  scheduler installation can carry its completed history forward.
  It writes an isolated Python updater, systemd service,
  disabled timer and protected configuration. It runs preflight and never
  pulls or replaces an image. Failed installation may leave files for
  inspection. Resolve any partially installed files before retrying.
- `enable` is separate approval for the exact Core service and timer.
  It runs preflight before enabling the daily 04:00 UTC timer with up to
  15 minutes jitter. A missed persistent run may start immediately.
- `disable` pauses the recognized Core or legacy timer. It leaves any
  running service, failure evidence and recovery journals in place.
- `maintenance update` and the earlier `plan update` preview check the configured core Traefik project and/or standalone
  Portainer Agent. The agent follows the running server's stable numeric
  version. A server-only installation needs no local agent. The operation
  preserves Portainer Server even when an existing legacy timer allows
  automatic server upgrades. Legacy timers retain their independent policy.
- `update server` is a separate one-shot operation. It requires a matching
  verified backup from the recovery package. The plan binds to the receipt
  and running image. After the pull, the updater rechecks the image and
  requires a backup less than 24 hours old before recording a pending
  replacement and again just before starting Compose. If the backup
  expires between those checks, preserve the pending journal for review.
  Once replacement starts, health checks and journaling continue even if
  the backup reaches the age limit.
  No timer installed here can take that branch. A failed or interrupted
  server migration requires manual recovery. Never just remove the journal
  or downgrade a possibly migrated database. While a transaction is pending,
  restore and recover can still stage archives for isolated verification.
  Neither action clears the journal or replaces live data.

Bootstrap uses the moving `portainer/portainer-ce:latest` and `traefik:latest`
tags expected by the updater and Traefik rollback. A fresh install can pull
a different major version. Record the image digests and check compatibility
before bootstrap. Pinned Compose projects require manual image management.

Use the normal CLI plan and approval controls for all actions. Before
installing, check for custom schedulers under other names. Core cannot
identify arbitrary automation by intent. It does not synchronize unrelated
jobs or run a fleet rollout. A successful local agent health check is not
proof of an authenticated Portainer connection.

## Pause and resume

As an authorized Linux administrator, check the intended host and request
a timer-only plan.

```sh
sudo stacksmith status
sudo stacksmith maintenance disable --plan
```

Review the host, **Core** or **legacy** identity and the exact
`stacksmith-maintenance.timer`. Withhold approval to leave the timer alone.
Only after approval, run the displayed apply command with the full plan ID.
Apply rechecks the script, protected configuration, both unit files,
systemd's loaded definitions, dependencies and boot link. A modified unit,
drop-in, alias, runtime-only enablement or missing required systemd evidence
requires review by the installation owner. The timer-only path runs no
Python, Docker or updater preflight. It works even during pending recovery.
If the timer is already off, the interactive check confirms its boot state
and absence of a next run. It still shows running work, failures and pending
recovery. An explicit preview saves a verification-only plan.

After apply, expect the timer to be inactive and disabled with no next run.
Check `status` again on the next boot. Only this timer was paused. A service
already running can still change workloads. Check external schedulers with
their owners. If apply stops or the connection drops, inspect
[saved work](../../docs/work.md), `status` and the service journal first.
The timer might now be disabled but still active, or stopped but enabled.
Never replay the approval. Resolve the uncertainty before considering a
fresh plan.

To resume, wait for current work to finish, resolve pending recovery and
review the failure history. Check current backup and workload compatibility.
For Core, request a separate `maintenance enable --plan`. For a recognized
legacy job, only its owner should re-enable the original timer after
separate approval. Review its policy first, especially any automatic
Portainer upgrade without a backup. A [persistent timer](https://www.freedesktop.org/software/systemd/man/latest/systemd.timer.html#Persistent=)
can start a missed run immediately. Confirm the new next run and check for
an in-flight service afterward.

## Retire a legacy updater

For a former Agent becoming a fresh Server, keep the updater installed
until you have decided to retire it. Adoption only records a baseline.
Bootstrap never removes an updater or resumes an old transaction.

1. Use [pause and resume](#pause-and-resume) to confirm the exact legacy
   installation, even if already disabled. These steps apply only to the
   [original catalogue files](https://github.com/MichaelSchmidle/stacksmith/tree/2ca8cb90a731f41f7d9f12141332485fa525056d/_tools/maintenance).
   If ownership is unclear or an installation is incomplete, preserve both
   the live and archived files. Compare them privately with the owner.
2. Check privileged `status`. Wait for the service to finish. Investigate
   any failure before proceeding. Stop for pending recovery, a rollback
   container, an interrupted journal write or unavailable evidence. Preserve
   `/var/lib/stacksmith-maintenance`, previous images, backups, volumes and
   the service journal. Never remove a record to make setup pass.
3. Obtain **separate retirement approval** for this host and these four
   files. Pause other operators and schedulers. Recheck status. The
   original updater creates a root-owned lock with mode 0600 on its
   first invocation after configuration checks. A job that never reached
   that step may have no lock. If it is missing, unsafe or anything
   changed, stop and review with the owner. Never create a substitute.

During the approved window, move just the two units, updater and configuration
to a new root-private archive. Record its path privately. The nonblocking
lock protects against an updater still running by hand.

```sh
lock=/var/lib/stacksmith-maintenance/lock
sudo test -f "$lock" && sudo test ! -L "$lock" &&
  [ "$(sudo stat -c '%u:%a' "$lock")" = "0:600" ] &&
  archive=$(sudo mktemp -d /var/lib/stacksmith/retired-maintenance.XXXXXXXX) &&
  printf 'Retirement archive %s\n' "$archive" &&
  sudo flock -n "$lock" /usr/bin/mv -n -- \
    /etc/systemd/system/stacksmith-maintenance.timer \
    /etc/systemd/system/stacksmith-maintenance.service \
    /usr/local/libexec/stacksmith-maintenance.py \
    /etc/stacksmith-maintenance.json "$archive/" &&
  sudo systemctl daemon-reload
```

If interrupted or a check fails, keep the archive and pause setup. Never
rerun the whole sequence. Inspect each of the four original paths and its
archive destination. Each file should be complete in exactly one location.
A move across filesystems can leave a partial copy. If a file appears in
both places, is missing from both or differs from the approved installation,
stop and compare the evidence privately with the owner. Preserve all copies.

To finish a partial move or undo retirement before rebuilding, recheck the
lock, service and journal. Obtain fresh approval for the direction and exact
files. Under the same nonblocking lock, move only the files still needing
transfer. Check each destination is vacant, including dangling symlinks,
and use `mv -n` to avoid overwriting. Verify all four files at their intended
locations, reload systemd and check `status`. After a restore, confirm the
timer remains disabled and inactive. Resuming requires a separate decision.

After successful retirement, check again.

```sh
sudo stacksmith status
sudo stacksmith init server --check
```

Completed component records can remain in place as **Maintenance history
only**. Continue with [Server setup](../../docs/bootstrap.md) once readiness
is clear. Resolve unrelated conflicts separately. A later
`maintenance install` still refuses an existing updater state directory.
Preserve and review that history separately before planning any new updater.

## Prerequisites for installation and updates

Linux with systemd, root, Docker CLI and Engine, Python 3.10 or later and
a trusted nonredirecting HTTPS Portainer status endpoint. Agent updates
require the running standalone container named `portainer_agent`, a
`portainer/agent:X.Y.Z` image, bind mounts only, and TCP 9001 on IPv4
loopback. Preserve Tailscale forwarding and the same-host management network.
Core updates require a protected, root-owned Compose project, private
`.env`, matching service hashes and only Portainer and Traefik in that
project. An unrecognized or unsafe legacy installation remains observable
but cannot be mutated through this adapter.

Inspect service outcomes with `systemctl status stacksmith-maintenance.service`
and `journalctl -u stacksmith-maintenance.service`. For pending transactions,
retain `/var/lib/stacksmith-maintenance`, original images and stopped recovery
containers. Follow the installed updater's established recovery procedure.
The plan refuses to start new maintenance while a journal is pending.
