# Pick up saved work

**Disconnected during a CLI update?** Start with the [offline check](release.md#interruption-and-rollback) on that host. It works even if Stacksmith cannot start.

```sh
sudo stacksmith-recover
```

Lost a terminal or deferred a decision? On the **original Linux host**, run `stacksmith resume` to choose a saved plan. System sudo may ask you to sign in to read private records. For a direct read-only check on v0.3.0 or later, use an administrator account.

```sh
sudo stacksmith work
```

The newest changes appear first. The list includes every unused or uncertain item and up to ten completed or expired items. Use `sudo stacksmith work --verbose` for all records with full IDs and times, including completed and expired work. In `stacksmith resume`, choose a record by number. A later change to the list cannot redirect your choice. Enter alone stops. Reading a record never starts a change.

To see the original impact, expiry and receipt evidence directly, supply the full 64-character ID from the list. In Bash, read it into a variable to keep the ID out of the command history.

```bash
read -r -p 'Full saved plan ID ' id && sudo stacksmith work "$id"
```

Keep this output private. The list and details can identify hosts, projects, local paths and real approvals. These commands read local records only. They create no state, extend no deadlines and never replay work.

## Resume an unused plan

1. Confirm the host and task. Type `details` to see the original impact and ID. Answer **y** to recheck the selection. This can contact a service or download signed files. Rechecking alone never applies a change or extends the 15-minute window. If the host or devices changed, [guided setup](bootstrap.md#guided-server-setup) can offer a separate review of corrected settings.
2. Review the current effect. Type `details` where offered to check the full ID and expiry. If authorized, answer the question on screen. A local Server or combined installation then asks for a temporary password in private. Enter without a password cancels. Stacksmith checks the reviewed plan again under the host lock before starting.
3. Enter leaves it for later. If another session acted first, the executable changed, evidence is missing or the time ran out, stop and [check the evidence](#read-the-evidence). Only a new review can authorize a different change. An Agent rollout belongs to its [coordinator](../internal/rollout/README.md#recovery).

The direct `work` commands stay read-only. For an approved script or a direct preview, use the full ID and [separate apply command](operators.md#agent-contract). It starts the change without a confirmation prompt.

## Read the evidence

Stacksmith compares the saved plan, its `.used` marker and the operation journal at `/var/lib/stacksmith/operations.jsonl`. The local record is writable by root. Compare it with your independent review and the host itself.

| Status | What to do |
| --- | --- |
| `unused` | No marker or journal entry was found for the intact, unexpired plan. Check the original host, executable, inputs, impact and [required authorization](operators.md#agent-contract) before starting the change. A CLI replacement or other change requires a fresh plan. |
| `expired` | The unused plan's 15-minute window ended. Review a fresh plan if the change is still wanted. |
| `applied` | The marker and both receipts agree. Verify the actual result on the host. |
| `failed` | The plan is consumed. If the report says no action started or no replacement or removal was attempted, resolve the cause before reviewing a fresh plan. Otherwise **the host may have changed**. Inspect the affected files or services. |
| `uncertain` | A record is missing, damaged or inconsistent, or a consumed plan has no final receipt. Stop, preserve the evidence and check the host and journal. Never replay the ID. |

An absent state directory can mean a fresh installation or moved or lost records. If you expected work here, locate that state before continuing. If an operation holds the lock, check who is working on this host. For an interrupted CLI replacement or removal, [check the installed file without running it](release.md#check-the-installed-file).

## Check removal without staging a plan

```sh
sudo stacksmith work removal
```

Run `sudo stacksmith work removal` for a read-only check. The report separates known blockers, unavailable evidence and callers you must review with their owners. It checks saved work, rollout progress, the installed CLI, filter and observer dependencies, and maintenance journals. An unused plan can block removal until expiry, including a previously deferred removal. A missing receipt needs [independent reconciliation](release.md#reconcile-interrupted-work-before-removal).

`stacksmith uninstall cli` checks the same dependencies. After moving any external callers, answer **y** to review removal. Enter at this first question exits without saving anything. Record the digest and ID off-host, then type `remove` to remove the CLI or press Enter to defer. Use `stacksmith resume` to return to an ordinary removal. An unresolved earlier outcome needs [independent reconciliation](release.md#reconcile-interrupted-work-before-removal) and can block resumption.

Hand off fleet calls, external jobs and custom services even when local checks pass. A [removal preview and approval](release.md#uninstall-the-cli) still require their own checks.

## Scripts

Add `--json` for one private v1 document. Exit 1 means the request failed or was refused. Exit 2 means incomplete evidence or a removal blocker. Exit 0 reports a completed check. Inspect `items[].status` even on exit 0, since a confirmed `failed` receipt is a known outcome. The `state` field distinguishes `present`, `absent` and `unavailable` at the expected location.

On a failed receipt, `items[].stoppedBefore` can identify a step Stacksmith never attempted. `dispatch` means no host action started. `rename` means the CLI replacement stopped before swapping files. A recovery copy may exist. `unlink` means removal stopped before deleting the CLI. If the field is absent, including on older failures, check the outcome on the host. Never replay a consumed ID.

On a detailed `upgrade` record, `items[].components` lists each verified outcome in execution order. An earlier service can have changed even if a later one failed. Keep the originals and backup, check the service health and [follow the recovery guidance](../internal/maintenance/README.md#upgrade-this-host). Never infer that an absent component list means all services are current.

For removal, read `blockers`, `unavailable` and `externalReview`. The flag `localChecksPassed` covers local checks only. No result authorizes a change.
