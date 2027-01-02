# Remove Stacksmith on one Linux host

Start on the host you intend to change. Keep a second administrator session
open, especially if you normally connect through Portainer, SSH or Traefik.

```sh
stacksmith uninstall
```

Check the hostname first. The initial dependency report does not save a plan
or change the installation. Enter leaves it there. The report checks whether
the **CLI** can go now. A filter or observer that still needs the CLI can
make service removal the right first step. The menu omits choices blocked
by local scheduled jobs. For example, a cron job that runs `stacksmith status`
needs the CLI even after service removal. Each preview checks its own scope.

| What you want | Review | What stays |
| --- | --- | --- |
| Keep running services | `stacksmith uninstall cli` | Everything except the installed CLI. Local dependencies can block this choice. |
| Stop managing this host | `stacksmith uninstall services` | CLI, private files, volumes, certificates, backups and history |
| Retire the installation | `stacksmith uninstall all` | The same private data and history. The CLI goes after the services. |
| Permanently erase the reviewed data, credentials and local history | [`sudo stacksmith uninstall all --purge --plan`](#erase-reviewed-local-data) | A private removal record under `/root`, independent backups, other applications and external records |

**Lost the result?** [Check the removal without Stacksmith](#check-a-disconnect-without-stacksmith).
For erasure, use the [independent record](#save-an-independent-record).
The local journal can be gone even when the result is uncertain.

**Removing an Agent?** [Agree on detachment and shared access](#hand-off-dependencies)
with the Portainer administrator before stopping it.

If removal stops at **Check who installed the filter**, [check the setup
record](#check-who-installed-the-filter) before trying another command.
Erasure requires the same ownership checks.

**Before an erasure preview**, [back up Portainer](../internal/recovery/README.md#operation-and-verification)
and [rehearse the restore](../internal/recovery/README.md#stage-and-rehearse-a-restore).
Keep the encrypted repository, receipt and compatible image details
off-host and the password separately. Complete the rehearsal first.
Saving new work later changes the inventory. Portainer's archive
excludes your applications. Check each application's backup too.

You can add `--plan` to a scoped command for a separate preview. A preview
saves a private review. It never stops a service. In a terminal, review the
proposed resources on this host and press Enter to defer. Approval requires
the exact words shown for the selected scope. Administrator access alone
does not approve a change. Use `stacksmith resume` to revisit an ordinary
unused review. A changed installation, newer operation or discarded review
can require a fresh decision.

If the protected installation cannot be confirmed, [check which copy
runs](release.md#find-the-active-copy). Ask the administrator to check
`/usr/local/bin/stacksmith` and each directory in that path. Stacksmith
requires root ownership and rejects group or other write access. Keep
unrelated directories and other installed copies intact.

## Check who installed the filter

A blocked preview removes nothing. Keep the CLI, filter and setup records
in place. Traefik can still need the filter, and Stacksmith checks it
while identifying a running project. If you already approved a removal
and lost the reply, [check its outcome first](#check-a-disconnect-without-stacksmith).

On the original host, use the read-only `work` command printed with the
refusal. If you have no command or need earlier records, run these checks
in a private terminal.

```sh
stacksmith --version
sudo stacksmith work --verbose
```

Find the original Portainer setup, Agent connection or Docker socket
filter installation. Use `sudo stacksmith work ID` with its full ID.
Check the outcome and **Original plan** together.

| What you find | What to do |
| --- | --- |
| `applied` with a filter installation under **Changes** | v0.7.0 can miss the wording `Install systemd socket and Docker discovery filter` from v0.1.0 through v0.5.0. Check for a [signed CLI update](release.md#update-the-cli) that recognizes the original record. Leave the record intact. |
| Existing filter units under **Preserved** | That setup reused the filter. Look for an earlier completed installation on this host. Otherwise [arrange a handoff](release.md#uninstall-the-cli) with whoever manages the filter and its clients. |
| `failed` with a proposed filter installation | Setup can install the filter before starting containers or checking HTTPS. [Inspect partial setup](bootstrap.md#filter-only-and-partial-failures) with the service owner. The failed plan alone cannot tell which steps finished. |
| Missing or uncertain records, changed units or an incomplete check | Preserve the evidence. [Check the journal](work.md#read-the-evidence) and compare the host with the original approval before proceeding. |

Check both units and all containers, including stopped ones, without
starting the filter. Keep the output private.

```sh
sudo systemctl show --no-pager --property=Id,LoadState,ActiveState,UnitFileState stacksmith-filter.socket stacksmith-filter.service
sudo docker ps --all --format '{{.Names}} {{.Status}}'
```

Have the owner check which clients use `/run/stacksmith/docker.sock` and
compare any remaining containers, network and volumes with the original
installation. A matching name alone cannot establish ownership. Testing
the filter with `init filter` can start it and does not transfer ownership.
After resolving the discrepancy, [preview erasure](#erase-reviewed-local-data)
if you still want to start over. If ownership remains unclear,
[report the problem safely](release.md#report-a-problem) without sharing
the plan, journal or credentials.

## Hand off dependencies

- Move SSH and fleet callers, external jobs, monitoring readers and custom
  services to their new owner. Check wrappers, scripts and other accounts
  even if local systemd and cron checks pass. A remote caller can be
  invisible to this host.
- A customized maintenance unit might call the CLI directly. Check
  its command and any linked jobs. Stacksmith recognizes systemd masks
  pointing to `/dev/null`. Broken links, unsafe permissions or targets
  outside protected system locations can leave the check incomplete.
  Have the job owner verify the destination and arrange the handoff.
- Check which applications rely on the Server, its Agent, the private
  network, the Docker filter, shared volumes and Traefik routes. Move
  additional sites and their certificates first. Keep separate application
  data, mounted backup repositories and operator-managed files with their
  owners.
- Agree with the Portainer administrator when to detach this Agent. Check
  [Tailscale Serve](https://tailscale.com/docs/reference/tailscale-cli/serve)
  and Funnel before removing a private Agent forward. Keep other forwards
  and policy intact. Stacksmith never unregisters an Agent on the remote
  Server.
- Finish rollouts and wait for maintenance. Preserve any incomplete
  journals, rollback containers and images. Check `sudo stacksmith work`
  and [resolve incomplete operations](work.md#read-the-evidence) before
  trying another change.
- On a [fleet coordinator](../internal/rollout/README.md), arrange a
  handoff with the fleet owner before removing the CLI. Even erasure
  keeps the operator's private inventory `/etc/stacksmith/fleet.yml`,
  settings `/etc/stacksmith/rollout.json` and Portainer token
  `/etc/stacksmith/rollout-key`. Check the replacement coordinator and
  its access first. Revoke unused tokens in Portainer and have the owner
  secure or remove these files separately. The completed or discarded
  batch record under `/var/lib/stacksmith` is part of erasure.

Stacksmith checks original setup records, protected definitions and current
Docker resources together. Discovery labels, a familiar name or an adoption
baseline cannot establish ownership. If a resource is shared, has changed
or belongs to a different installation, work with its owner. Keep the
evidence intact. Never rename files or edit records to bypass a refusal.

The sequence retires verified schedules and observer jobs first. It checks
the private Agent forward, removes reviewed containers by ID, retires the
empty private network and then removes the filter and socket. Each step
checks its result. Ordinary removal keeps the named data volumes. Before
unlinking `/usr/local/bin/stacksmith`, the CLI checks its own identity and
remaining dependencies again.

## If the CLI stays after service retirement

A new scheduled job can block the final CLI removal. **If the review
included `--purge`, the volumes and private files may already be gone.**
[Check the independent removal record and surviving resources](#check-a-disconnect-without-stacksmith).
An installed CLI tells you nothing about what data survived.

For `uninstall all` **without** `--purge`, first
[check the host and installed path](#check-a-disconnect-without-stacksmith).
If the protected executable is still there, compare
`sha256sum /usr/local/bin/stacksmith` with the saved review. Stop on a mismatch.
With the verified CLI, run `sudo stacksmith work ID --verbose` using the
full ID of the `uninstall all` review.

If the report confirms service retirement and a stop before deleting the
CLI, Stacksmith left the settings, volumes and journal in place. Compare
the resources with your review. Run `sudo stacksmith work removal` to
identify remaining dependencies. Hand off the new caller and check again.
Never replay the failed removal ID.

To keep the data and remove only the CLI, request a fresh preview with
`sudo stacksmith uninstall cli --plan`. If you also intend to erase the
data, [save an independent record](#save-an-independent-record) and
[review erasure separately](#erase-reviewed-local-data). Stacksmith checks
the original retirement record and retained resources again.

If the result is missing or does not confirm retirement, preserve the
evidence and check the remaining resources with their owner. A failed
operation alone cannot establish what changed.

## Save an independent record

A service retirement or CLI removal leaves the local journal in place.
Keep a separate record of the host, scope, full removal ID, installed
digest and expected survivors. Use `sudo stacksmith work ID --json` with
the ID from the preview to export the original review privately.

**Erasure removes that journal.** On v0.8.0 or later, Stacksmith creates
a private directory outside the removal set before offering the decision,
including for a JSON preview. It is owned by root (0700) with private
files (0600). The preview shows its path. The first 16 characters of the
ID locate the directory. Only the full ID authorizes the reviewed scope.

| File under `/root/stacksmith-removal-<first 16 characters>` | What it establishes |
| --- | --- |
| `review.json` | Exact saved review, managed resources, Docker IDs, volumes and local paths. The CLI checks this record again before erasure. |
| `started.json` | The request was recorded before removal began. It says nothing about completion. |
| `receipt.json` | The recorded outcome. A successful receipt follows removal of the local history. A failed receipt can identify a partial change. |

Check the host and **full** ID in `review.json` and save the file and
relevant journal, backup and recovery records to approved encrypted
off-host storage. Verify those copies. You do not need a terminal
transcript. The inventory excludes credential contents. It cannot
restore a database or recover a repository password. Test recovery
and keep that password separately before removing its local copy.

Each preview creates a separate private inventory, including with `--json`.
Discarding the review, cancelling or completing erasure does not delete it.
While the CLI and history are available, open the record with
`sudo stacksmith work ID` on the original host to find where to look.
Earlier releases may not have written the file. Current previews
have no deadline. Expiry of a legacy review does not clean up any records.
For a recurring check, use `sudo stacksmith work removal --json` to inspect
CLI dependencies without creating a review. That check does not inventory
what erasure would delete. Keep removal records private under your retention
policy. Preserve the evidence for any pending or unconfirmed removal.
Local files cannot establish what an administrator may have changed.
Never post them or IDs in an issue.

If you already have a preview, `stacksmith resume --verbose` lets you
check it again. Creating another preview changes the erasure inventory
and can invalidate the first one.

## Erase reviewed local data

Use this preview **only** if you also intend to erase local data and
have not already saved an erasure plan.
It works after ordinary service retirement when the original evidence and
retained resources still match. If the CLI is already gone, first
[reinstall the signed CLI](release.md#verify-removal-and-reinstall).

```sh
sudo stacksmith uninstall all --purge --plan
```

Check what stops and what survives, then [secure the independent record and backups](#save-an-independent-record). Include anything another host or application still needs.

| Data in the review | What you lose |
| --- | --- |
| `stacksmith_portainer-data` and `stacksmith_traefik-certificates` when managed here | Accounts, configuration, Portainer database, certificates and private keys |
| Reviewed files under `/etc/stacksmith`, private Compose archives and retired maintenance settings | Bootstrap answers, credentials, device selections, project files and earlier definitions. The fleet owner's files stay on the host. |
| Managed `secrets.env` handoffs | Generated credentials that applications may still need. Move those dependencies first. Application data directories remain. |
| Recovery settings, receipts and verified staging files | Repository passwords, API keys, local evidence and staged plaintext. A separate restic repository may become inaccessible without its password. |
| Saved CLI copies and the offline recovery tool | Local rollback options and their evidence |
| Plans, consumed markers and `/var/lib/stacksmith/operations.jsonl` | Local history, including this approval and the evidence used to identify a previous installation |

An explicit terminal review with `stacksmith uninstall all --purge` asks
for `erase` followed by the exact local hostname. For a separate review,
the command printed with `--erase HOST` and the **full ID of that erasure
review** authorizes the operation immediately. Run it only after safeguarding
your copies. A plain apply, a generic yes or another hostname cannot approve
erasure. Any change to a reviewed file, resource or record can invalidate
the review. There is no automatic undo.

This removes the listed local objects. It does not overwrite storage media
or erase snapshots, independent exports, Docker images, shell history,
system logs, upstream accounts or copies on another machine. The empty
operation lock and some empty directories can remain. Check external DNS,
Portainer registration, Tailscale rules and service credentials with their
owners. Revoke unused access at its provider. Coordinate rotation of shared
Agent secrets across the remaining hosts.

## Check a disconnect without Stacksmith

If the terminal closes, **do not repeat the removal**. From an independent
shell, inspect the installed path separately from aliases and other copies.
**For erasure**, inspect the [independent files](#save-an-independent-record)
first. If you lost the terminal, a Linux administrator can list the private
directories under `/root` and match the host and full ID in `review.json`.
Never choose by modification time or the short suffix. Compare the
matching `receipt.json` with the host. A missing receipt leaves the result
unconfirmed even if the CLI and the journal are gone.

**For all other removals**, use the private journal. If you have no ID
after a guided removal or a lost session, list removal entries privately
on the original host.

```sh
sudo grep -F '"action":"uninstall"' /var/lib/stacksmith/operations.jsonl
```

Match the host, target (`cli`, `services` or `all`), start time and
reviewed resources with the owner. Compare the corresponding review in
`/var/lib/stacksmith/plans/` before relying on the full ID. If the match
is ambiguous or no entry was written, stop and inspect the host and
remaining evidence. Never assume the last line belongs to your request.

With a known ID, check the path and all entries for that review.

```bash
ls -ld /usr/local/bin/stacksmith
type -a stacksmith
read -r -p 'Full removal plan ID ' removal
if [[ $removal =~ ^[a-f0-9]{64}$ ]]; then
  sudo grep -F "$removal" /var/lib/stacksmith/operations.jsonl
fi
```

An absent file means the installed path is gone. A different file or a
shell alias might still run. A `started` record without a final result,
a missing journal or an unverified step leaves the overall outcome
unconfirmed. Compare against your private record.

If services were included, inspect only the relevant systems on this host.
Check that the reviewed units and network are gone. Compare the listed
containers and volumes with your review. Ordinary removal retains data
volumes. For erasure, verify each reviewed volume and file is absent.

```sh
sudo systemctl list-unit-files 'stacksmith-*'
sudo systemctl list-units --all 'stacksmith-*'
sudo docker ps --all --format '{{.Names}}'
sudo docker network ls --format '{{.Name}}'
sudo docker volume ls --format '{{.Name}}'
sudo tailscale serve status
```

If a check is unavailable, record that part as unknown. Ask the service
owner to inspect partial changes before requesting a fresh review. A CLI
rollback helper cannot verify removal or restore deleted service data.

For example, Docker can stop an Agent before the command to remove it
fails. Preserve the stopped container, network, credentials, saved review
and journal. Check the container ID, mounts and network members with the
owner. A stopped container can still hold a volume. If the installation
no longer matches its setup and removal records, Stacksmith can refuse
a new review. Have the owner reconcile the remaining resources manually.

If erasure stopped before CLI removal, keep `review.json`, `started.json`,
any `receipt.json` and any surviving journal private. Compare these with
your off-host copy. Have the service owner account for deleted data and
remaining files, including any local history. Hand off any new job with
its owner. Resolve the remaining work before considering a separate
CLI-only review. That review cannot finish erasure.

Neither a reinstall nor `--reconciled` resumes service removal or erasure.

For [independently reconciled CLI removal](release.md#reconcile-interrupted-work-before-removal),
keep the earlier interrupted ID separate from the **new removal ID**. If
you defer, `stacksmith resume` can still be blocked. Use
`sudo stacksmith work ID` with the new ID to review that removal with the
owner. Only after both of you confirm the earlier outcome and handoff,
`sudo stacksmith apply --plan ID` with the new ID starts removal without
another prompt. To abandon that unused review instead, use
`sudo stacksmith work discard ID`. Earlier interrupted records remain.

## Reuse retained data

After CLI-only removal, [reinstall the signed CLI](release.md#verify-removal-and-reinstall)
at the original path, check the active copy and inspect `sudo stacksmith work`.
Use `stacksmith setup` to reconnect to a verified running installation.

After service retirement, the receipt explains why the services are absent.
The installer does not restart them. Before restoring, inspect the retained
project in `/etc/stacksmith/core`, the original host settings and device
grants, existing Docker volumes, recovery receipts under
`/var/lib/stacksmith/recovery` and any
`/var/lib/stacksmith/retired-maintenance.json`. An Agent also needs the
correct Server, shared secret and registration. Have the service owner
confirm compatible images, credentials, network access and the intended
data before restoring onto a replacement host or reconnecting the project.
Never initialize over an existing volume or assume the temporary bootstrap
password still grants access.

After verified erasure, [install again](release.md#first-install) and
[check readiness](bootstrap.md#check-server-readiness) before new setup.
Confirm the new identity and access selections independently. Existing
application data and external registrations may still need attention.
