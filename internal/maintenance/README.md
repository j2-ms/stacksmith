# Maintenance ownership

The original Python implementation, service and timer from catalogue commit
`1bb1153` are embedded as source in `assets/`. Stacksmith inserts a policy extension
before Python's main entry point. It uses the original lock, transaction
journal, per-container identity checks, health checks and scoped rollback.
A script checksum distinguishes Stacksmith installations from the original.
The script and unit files on existing hosts are never rewritten.

[Upgrade this host](#upgrade-this-host) · [Check scheduling](../../docs/operators.md#will-maintenance-run-again) · [Pause and resume](#pause-and-resume) · [Retire a legacy updater](#retire-a-legacy-updater)

## Upgrade this host

To see which services would restart, run this in a terminal on the
installed Linux host.

```sh
stacksmith upgrade --plan
```

This saves a preview and stops before approval. No images are downloaded,
files replaced or services restarted. Stacksmith may ask for sudo.
For scripts, run `sudo stacksmith upgrade --plan --json`.

To decide in the same session, run `stacksmith upgrade`. Stacksmith
checks managed images and the Compose settings shipped with the CLI.
When both match, it shows the running versions and exits without asking
for approval or saving work. A matching version label alone cannot
establish that the image is current.

If services need changes, review the host, versions, settings, restarts
and recovery. Use `--verbose` for the checks. At the decision, type
`details` for the full plan, including any image identities, saved file
paths and backup evidence. Press Enter to decide later. On the same
host, run `stacksmith resume` to recheck saved work.

A blocked backup check still shows which services would restart and why.
No upgrade plan is saved. A missing or expired backup needs a separate
review and approval. If verification fails, preserve the original receipt
and snapshot for investigation. `--host` and `--fleet` cannot select this
task. Use `stacksmith update` to update the CLI itself.

| Installation | Services checked in order |
| --- | --- |
| Server | Portainer Server, Traefik |
| Combined | Portainer Server, local Agent, Traefik |
| Joined Agent with routing | Agent, local Traefik |
| Joined Agent without routing | Agent |

### Review a Compose change

Stacksmith recognizes the released Portainer and Traefik files under
`/etc/stacksmith/core` and compares the effective Compose settings for
each service. A change to comments, quoting or key order alone leaves the
file and container in place. A recognized change lists the affected
service, what changes and whether its image changes too. For example, on a
v0.1 or v0.2 Server the review can add the read-only Portainer sign-in
logo while keeping the current image. This still restarts the Server and
requires a matching backup. The standalone Agent remains outside Compose.

**Local changes** mean the installed definition differs from the supported
release files or the running service. **Cannot compare** means Stacksmith
could not establish a safe comparison, for example after a parsing error
or an unavailable Compose check. Stop in either case. Preserve the files,
compare them privately with the release used for setup and check with the
owner before changing anything. The review never prints an expanded
Compose file. It uses the installed credentials, management listener and
device grants. Old setup answers cannot reinstate a revoked device.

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
After approval it holds the host and updater locks, downloads any changed
images by digest and checks the project and running identities again.
Unchanged images need no downloads or local tag changes. Changed images
keep their previous versions locally for recovery.

The backup checks have separate purposes. Creating a backup reads back
the new encrypted archive before saving its receipt. The upgrade review
checks it against the running Server. Approval rechecks that binding,
then Stacksmith checks it again after any downloads, before replacement.
An Agent-only upgrade needs none of these backup checks.

Before replacing settings, Stacksmith saves the previous file privately
at `/var/lib/stacksmith/compose/<original SHA-256>/docker-compose.yml` or
`/var/lib/stacksmith/compose/<original SHA-256>/traefik.yml`. It recreates
only affected services, then checks the file and container identities,
mounts, access rules and local health. A pending `definition` entry in
`/var/lib/stacksmith-maintenance/<service>.json` records the previous and
proposed file hashes in `old_file` and `new_file`. After interruption,
keep both files and this record. Check which file is installed, which
image and volume are active and whether the expected routes work. No
automatic settings rollback is attempted. Involve the owner in recovery.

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

### Check what restarted

For `stacksmith maintenance update`, `stacksmith update server` and
`stacksmith upgrade`, read each service result. A different image can
restart a service even when the version stays the same. **Current** means
no replacement was needed at the time of the check. Manual updates record
each service as soon as its step finishes. A Traefik result cannot tell you
whether it restarted later while the Agent was updating. During `upgrade`,
Stacksmith also compares Docker start times across steps and stops if
another service restarted unexpectedly, even with the same container ID. **Failed** means the updater stopped and the
original image was observed again. Check the restart information even on
failure. **Unconfirmed** means the available evidence cannot establish
the outcome. Do not infer a restart from a successful process exit.

After disconnecting, run `stacksmith resume` on the same host and open
the operation. To read the history directly, use `sudo stacksmith work`
and then `sudo stacksmith work ID` with the full ID. Compare the result
with `sudo stacksmith status` and preserve the private service journals.
A missing final receipt cannot confirm a change. Never replay an
interrupted operation.

In JSON the receipt's `components` array gives `component` and `status`,
with `previousVersion` and `version` when known. The `restart` field can
be `yes`, `no` or `unknown`. The flags `imageChanged` and
`definitionChanged` identify confirmed changes. A failed command can
return component evidence alongside its error. Skipped steps and older
receipts may lack details. Missing evidence cannot establish that a
service stayed up.

## Actions

- `install` requires the bootstrap endpoint in the private file
  `/etc/stacksmith/status-url`. It refuses existing jobs and installations.
  Only a verified private directory from one-time upgrades before the first
  scheduler installation can carry its completed history forward.
  It writes an isolated Python updater, systemd service,
  disabled timer and protected configuration. It runs preflight and never
  pulls or replaces an image. Failed installation may leave files for
  inspection. Resolve any partially installed files before retrying.
- `enable` is separate approval for the exact Stacksmith service and timer.
  It runs preflight before enabling the daily 04:00 UTC timer with up to
  15 minutes jitter. A missed persistent run may start immediately.
- `disable` pauses the recognized Stacksmith or legacy timer. It leaves any
  running service, failure evidence and recovery journals in place.
- `maintenance update` and the earlier `plan update` preview check the configured Traefik project and/or standalone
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
installing, check for custom schedulers under other names. Stacksmith cannot
identify arbitrary automation by intent. It does not synchronize unrelated
jobs or run a fleet rollout. A successful local agent health check is not
proof of an authenticated Portainer connection.

## Pause and resume

Open `stacksmith maintenance` on the host. Check the timer, next run and
last service result. If available, type `pause` or `resume` to review
that change. Enter leaves the schedule as it is. If no timer is installed,
the command may suggest an installation preview. Installation leaves the
schedule off.

A failed timer or runtime-only enablement needs inspection in systemd.
A running or failed **service** can still have an active timer. You can
review pausing that timer while work or recovery is pending. A paused
schedule needs a clean recovery check before resuming. If there is pending
work without a timer, preserve the journals and settle recovery before
considering installation. Have an administrator recheck private settings
when the current account cannot read them.

As an authorized Linux administrator, check the intended host and request
a timer-only plan.

```sh
sudo stacksmith status
sudo stacksmith maintenance disable --plan
```

Check the host and the label before `stacksmith-maintenance.timer` in
the plan. `Core` means Stacksmith installed the timer. `legacy` identifies
the original updater. If the owner is unclear, withhold approval and
check with the host owner.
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
For a verified Stacksmith installation, request a separate
`maintenance enable --plan`. For a job marked `legacy`, only its
owner should re-enable the original timer after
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
Updates to Portainer Server and Traefik require a protected, root-owned
Compose project with a private `.env` and matching service hashes. Only
Portainer and Traefik may be in that project.
An unrecognized or unsafe legacy installation remains observable
but cannot be mutated through this adapter.

Inspect service outcomes with `systemctl status stacksmith-maintenance.service`
and `journalctl -u stacksmith-maintenance.service`. For pending transactions,
retain `/var/lib/stacksmith-maintenance`, original images and stopped recovery
containers. Follow the installed updater's established recovery procedure.
The plan refuses to start new maintenance while a journal is pending.
