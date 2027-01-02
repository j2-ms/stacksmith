# Pick up saved work

**Disconnected during a CLI update?** Start with the [offline check](release.md#interruption-and-rollback) on that host. It works even if Stacksmith cannot start.

```sh
sudo stacksmith-recover
```

## Continue a task

On the **original Linux host**, choose the task you were doing.

| Where you stopped | What to do next |
| --- | --- |
| Setting up Portainer or reconnecting after reinstall | Run `stacksmith setup`. Check the host and role. Saved settings can be reused. If services already exist, confirm them before signing in with your existing account. |
| Reviewing a change | Run `stacksmith resume`. Find the task under **Ready to review**. Check the settings path, catalogue or pinned commit where shown. |
| During a change or after losing the reply | Read **Check before continuing** or **History** in `stacksmith resume`. Inspect the result and journal before doing anything else. |
| Preparing application files | Open the completed task. When the original catalogue still matches, use the displayed `verify APP` command with the same paths. Check deployment and runtime health in Portainer separately. |
| Backing up or staging an archive | Open that attempt on the host where it ran. Compare the [exact files and independent backup receipt](../internal/recovery/README.md) before an isolated restore rehearsal. |

If you saved more than one review for the same role and destination with
the default settings, `setup` offers the latest one. Run `stacksmith resume`
to compare earlier choices or open a different review.

In `resume`, type `view 2` to inspect the second record without rechecking
it. Type `list` to see the same numbers again. Each number stays bound to
the original record. Enter stops. Use `stacksmith resume --verbose` to
include older records and times down to the second.

When a preview confirms that nothing needs changing, it appears in
**History**. Repeated checks of the same app and catalogue revision can
share a row. The lowest number in the row is the latest check. An older
**applied** entry records when a change actually ran.

Opening a check shows the earlier observation without reopening files,
contacting services or asking you to start work. For prepared files use
the displayed `verify APP` command to check the current catalogue. A
routine CLI update can proceed without asking about a completed check.
After the update, `work ID` still shows what the check found. The
earlier review is superseded and cannot be used to start a change.
Pending changes and uncertain outcomes still need attention.

Your system may ask for sudo access to read these private records.
Keep paths, identifiers and approvals private.

## Resume an unused plan

1. Check the host and task. Enter its number to recheck it. Local checks start immediately. Before checking another service, downloading signed files or reopening selected settings or catalogues, Stacksmith explains what it needs and asks first. At that question, `details` shows the saved review.
2. Review the current effects and recovery. Type `details` for the full plan. Only approve the change if authorized. Enter keeps your choices for later. A local Server installation asks for a temporary password in private. Enter without a password cancels.
3. Stacksmith checks the plan again under the host lock. A changed executable, device, input, host or effect can require a new review. An unavailable service can time out. A required backup still needs to match and be recent. Neither condition sets a time limit for your decision.

A **plan** records the proposed change and the original observations. It
gives no permission to act. **Approval** lets Stacksmith attempt that
exact change once. A **receipt** records what the host confirmed. Keep
independent evidence of both approval and outcome.

An administrator can read recent records with `sudo stacksmith work`.
The list includes all unused and uncertain items plus up to ten other
recent items. Use `--verbose` to include older history, times and full
IDs. Looking up one record shows the full effects before a pending
decision. For attempted changes it shows the outcome. Add `--verbose`
for the original review and recorded times. A check that found no change
shows what was verified at the time, even with `--verbose`. To inspect
all recorded effects for that check, use `sudo stacksmith work ID --json`
in private. To look up a record by its full ID in Bash, run

```bash
sudo stacksmith work --verbose
read -r -p 'Full review ID ' id && sudo stacksmith work "$id" --verbose
```

These reads never start a change. To abandon the selected unused review
while keeping the settings and original record, check the full ID first.
Then run this separate command on that host.

```bash
sudo stacksmith work discard "$id"
```

Stacksmith records the discard under the operation lock. It refuses to
discard a task that may have started. For a coordinated Agent batch,
use [the coordinator](../internal/rollout/README.md#read-saved-progress).
Never remove evidence to force a fresh start.

## Read the evidence

Stacksmith compares the saved plan, its `.used` marker and the operation journal at `/var/lib/stacksmith/operations.jsonl`. The local record is writable by root. Compare it with your independent review and the host itself.

| Status | What to do |
| --- | --- |
| `unused` | No marker or journal entry was found for the intact plan. Check the original host, executable, inputs, impact and [required authorization](operators.md#agent-contract) before starting the change. Reinstalling the CLI outside Stacksmith can leave an old review listed as `unused`. If the executable changed, recheck and apply refuse it. Review a fresh plan. |
| `expired` | A legacy v1 review passed its original 15-minute limit. Check the role and settings. For a custom setup, use the displayed `--config` path to preview the original role again. |
| `superseded` | The journal shows a new operation on these resources, a CLI update or a removal. An earlier review format can also require a fresh review. Check the latest outcome and review the task again. |
| `discarded` | This review was withdrawn without starting it. The original settings remain available. |
| `applied` | The marker and both receipts agree. Verify the actual result on the host. |
| `failed` | The plan is consumed. **The host may have changed.** Check which steps finished. If `uninstall all` stopped before deleting the CLI, [check what survived](uninstall.md#if-the-cli-stays-after-service-retirement). Erasure may already have removed data. Resolve the cause before reviewing a fresh plan. |
| `uncertain` | A record is missing, damaged or inconsistent, or a consumed plan has no final receipt. Stop, preserve the evidence and check the host and journal. Never replay the ID. |

An absent state directory can mean a fresh installation or moved or lost records. If you expected work here, locate that state before continuing. If an operation holds the lock, check who is working on this host. For an interrupted CLI replacement or removal, [check the installed file without running it](release.md#check-the-installed-file).

## Check removal without staging a plan

```sh
sudo stacksmith work removal
```

Run `sudo stacksmith work removal` for a read-only check. The report separates known blockers, unavailable evidence and callers you must review with their owners. It checks saved work, rollout progress, the installed CLI, filter and observer dependencies, and maintenance journals. An ordinary unused review does not block removal. An open Agent rollout review belongs to the coordinator. Finish or withdraw the batch there, then discard the unused host review before replacing or removing the CLI. Check [removal choices and retained data](uninstall.md) before proceeding. A missing receipt needs [independent reconciliation](release.md#reconcile-interrupted-work-before-removal).

`stacksmith uninstall cli` checks the same dependencies and saves a review.
Hand off external callers before removal. Type `details` to read the full
review and keep the digest and ID off-host. Type `remove` to remove the CLI
or press Enter to defer. In `stacksmith resume`, selecting that review checks
dependencies again before asking for `remove`. An unresolved earlier outcome
needs [independent reconciliation](release.md#reconcile-interrupted-work-before-removal)
and can block resumption.

Hand off fleet calls, external jobs and custom services even when local checks pass. A [removal preview and approval](release.md#uninstall-the-cli) still require their own checks.

## Scripts

New previews use `schemaVersion: 2`. Their `expires` value is exactly
`0001-01-01T00:00:00Z`. It means **no decision deadline** only for v2.
Where present, `history` binds the ID to prior relevant operation starts.
Retain the entire document including any catalogue digest. Older tools
that assume v1 must reject unknown versions. An earlier v1 review retains
its original 15-minute limit and is never converted into a v2 approval.
Read earlier evidence with `work` and obtain a fresh review with the current CLI.

Use the [explicit apply command](operators.md#agent-contract) only after
independent authorization. Applying consumes the ID before dispatch. Even
after a rollback, a later operation on the same resources or a CLI
replacement or removal invalidates earlier reviews. Check the result
before requesting a fresh decision. **Never auto-retry.**

An explicit preview still returns the complete v2 plan even when no change
was needed. Its status in `work --json` remains `unused` until it is used,
discarded or superseded. Only the private local copy can carry the extra
observation bound to the plan's fingerprint. It grants no permission.
Without that evidence, even a plan with an empty change list stays open.

For `work`, add `--json` for one private v1 document. The optional `items[].expires` is absent for v2 previews. Exit 1 means the request failed or was refused. Exit 2 means incomplete evidence or a removal blocker. Exit 0 reports a completed check. Inspect `items[].status` even on exit 0, since a confirmed `failed` receipt is a known outcome. The `state` field distinguishes `present`, `absent` and `unavailable` at the expected location.

On a failed receipt, `items[].stoppedBefore` can identify a step Stacksmith never attempted. `dispatch` means the reviewed operation did not start. For a CLI update, the recovery tool or its records may already have changed. [Check offline recovery](release.md#interruption-and-rollback) before continuing. `rename` means the CLI replacement stopped before swapping files. A recovery copy may exist. `unlink` means removal stopped before deleting the CLI. For `uninstall all` without `--purge`, that stop confirms service retirement with data retained. With `--purge`, [check the independent record and remaining resources](uninstall.md#check-a-disconnect-without-stacksmith) even if the CLI is still installed. If the field is absent, including on older failures, check the outcome on the host. Never replay a consumed ID.

On a detailed `upgrade` record, `items[].components` lists each verified outcome in execution order. An earlier service can have changed even if a later one failed. Keep the originals and backup, check the service health and [follow the recovery guidance](../internal/maintenance/README.md#upgrade-this-host). Never infer that an absent component list means all services are current.

For removal, read `blockers`, `unavailable` and `externalReview`. The flag `localChecksPassed` covers local checks only. No result authorizes a change.
