# Pick up saved work

Lost the terminal after saving a plan? On the **original Linux host**, use an authorized root account and a trusted Stacksmith v0.3.0 or later.

```sh
sudo /usr/local/bin/stacksmith work
```

The newest plans appear first. The list includes every unused or uncertain item and up to ten completed or expired items. Add `--verbose` for older records. In the [Linux menu](../README.md#first-five-minutes), choose **13** and enter a listed number to read that exact plan. Enter goes back. Neither path asks for approval.

To see the original impact, expiry and receipt evidence directly, supply the full 64-character ID from the list. In Bash, read it into a variable to keep the ID out of the command history.

```bash
read -r -p 'Full saved plan ID ' id && sudo /usr/local/bin/stacksmith work "$id"
```

Keep this output private. The list and details can identify hosts, projects, local paths and real approvals. These commands read local records only. They create no state, extend no deadlines and never replay work.

## Read the evidence

Stacksmith compares the saved plan, its `.used` marker and the operation journal at `/var/lib/stacksmith/operations.jsonl`. The local record is writable by root. Compare it with your independent review and the host itself.

| Status | What to do |
| --- | --- |
| `unused` | No marker or journal entry was found for the intact, unexpired plan. Check the original host, executable, inputs and impact before [separate approval](operators.md#agent-contract). A CLI replacement or other change requires a fresh plan. |
| `expired` | The unused plan's 15-minute window ended. Review a fresh plan if the change is still wanted. |
| `applied` | The marker and both receipts agree. Verify the actual result on the host. |
| `failed` | The plan is consumed. If the report says no action started or no replacement or removal was attempted, resolve the cause before reviewing a fresh plan. Otherwise **the host may have changed**. Inspect the affected files or services. |
| `uncertain` | A record is missing, damaged or inconsistent, or a consumed plan has no final receipt. Stop, preserve the evidence and check the host and journal. Never replay the ID. |

An absent state directory can mean a fresh installation or moved or lost records. If you expected work here, locate that state before continuing. If an operation holds the lock, check who is working on this host. For an interrupted CLI replacement or removal, [check the installed file without running it](release.md#check-the-installed-file).

## Check removal without staging a plan

```sh
sudo /usr/local/bin/stacksmith work removal
```

In menu **13**, press **r**. The report separates known blockers, unavailable evidence and callers you must review with their owners. It checks saved work, rollout progress, the installed CLI, filter and observer dependencies, and maintenance journals. An unused plan can block removal until expiry, including a previously deferred removal. A missing receipt needs [independent reconciliation](release.md#reconcile-interrupted-work-before-removal).

Hand off fleet calls, external jobs and custom services even when local checks pass. A [removal preview and approval](release.md#uninstall-the-cli) still require their own checks.

## Scripts

Add `--json` for one private v1 document. Exit 1 means the request failed or was refused. Exit 2 means incomplete evidence or a removal blocker. Exit 0 reports a completed check. Inspect `items[].status` even on exit 0, since a confirmed `failed` receipt is a known outcome. The `state` field distinguishes `present`, `absent` and `unavailable` at the expected location.

On a failed receipt, `items[].stoppedBefore` can identify a step Stacksmith never attempted. `dispatch` means no host action started. `rename` means the CLI replacement stopped before swapping files. A recovery copy may exist. `unlink` means removal stopped before deleting the CLI. If the field is absent, including on older failures, check the outcome on the host. Never replay a consumed ID.

For removal, read `blockers`, `unavailable` and `externalReview`. The flag `localChecksPassed` covers local checks only. No result authorizes a change.
