# Pick up saved work

Lost a terminal or deferred a decision? On the **original Linux host**, run `stacksmith` and choose **13 · Review saved work** on v0.5.0. System sudo may ask you to sign in to read private records. For a direct read-only check on v0.3.0 or later, use an administrator account.

```sh
sudo stacksmith work
```

The newest plans appear first. The list includes every unused or uncertain item and up to ten completed or expired items. Add `--verbose` for older records. In the [Linux menu](../README.md#first-five-minutes), choose a number on the displayed page to read that exact record. A later change to the list cannot redirect the choice. Use **n** and **p** for other pages when offered. **Enter** returns to your list. Reading never starts a change.

To see the original impact, expiry and receipt evidence directly, supply the full 64-character ID from the list. In Bash, read it into a variable to keep the ID out of the command history.

```bash
read -r -p 'Full saved plan ID ' id && sudo stacksmith work "$id"
```

Keep this output private. The list and details can identify hosts, projects, local paths and real approvals. These commands read local records only. They create no state, extend no deadlines and never replay work.

## Resume an unused plan

1. Confirm the host, task and original impact. Choose **c** from that record to recheck it. This can contact a service or download signed files. It cannot apply the change, create a replacement plan or extend the 15-minute window.
2. Check the fresh review and time left. Read details with **d**. If you have authorization and the effect is still wanted, answer the question on screen. That answer starts the operation after a final check under the host lock. You never need to retype the ID in this menu.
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

In menu **13**, press **r**. The report separates known blockers, unavailable evidence and callers you must review with their owners. It checks saved work, rollout progress, the installed CLI, filter and observer dependencies, and maintenance journals. An unused plan can block removal until expiry, including a previously deferred removal. A missing receipt needs [independent reconciliation](release.md#reconcile-interrupted-work-before-removal).

In v0.5.0, **12 · Remove Stacksmith** checks the same dependencies before offering a preview. If checks pass, type `plan` to save a proposal only. Confirm with `remove` after review or press Enter to defer it. Resume that removal from **13** instead of saving a second one.

Hand off fleet calls, external jobs and custom services even when local checks pass. A [removal preview and approval](release.md#uninstall-the-cli) still require their own checks.

## Scripts

Add `--json` for one private v1 document. Exit 1 means the request failed or was refused. Exit 2 means incomplete evidence or a removal blocker. Exit 0 reports a completed check. Inspect `items[].status` even on exit 0, since a confirmed `failed` receipt is a known outcome. The `state` field distinguishes `present`, `absent` and `unavailable` at the expected location.

On a failed receipt, `items[].stoppedBefore` can identify a step Stacksmith never attempted. `dispatch` means no host action started. `rename` means the CLI replacement stopped before swapping files. A recovery copy may exist. `unlink` means removal stopped before deleting the CLI. If the field is absent, including on older failures, check the outcome on the host. Never replay a consumed ID.

On a detailed `upgrade` record, `items[].components` lists each verified outcome in execution order. An earlier service can have changed even if a later one failed. Keep the originals and backup, check the service health and [follow the recovery guidance](../internal/maintenance/README.md#upgrade-this-host). Never infer that an absent component list means all services are current.

For removal, read `blockers`, `unavailable` and `externalReview`. The flag `localChecksPassed` covers local checks only. No result authorizes a change.
