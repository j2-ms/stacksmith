# Complete CLI sessions

[Coverage and trials](cli-audit.md) · [Update](#updating-stacksmith) · [Interruption](#interruption-and-restore) · [Removal](#permanent-removal) · [Setup](#installation-and-return) · [Apps and fleet](#workstation-and-fleet)

These are complete command captures for [#92](https://github.com/j2-ms/stacksmith/issues/92).
The [ARM64](https://github.com/j2-ms/stacksmith/actions/runs/53214143330/job/164789584770) and [x86-64](https://github.com/j2-ms/stacksmith/actions/runs/53214143330/job/164789584452) jobs
exercise the installed Linux CLI in fresh disposable containers. The
[terminal job](https://github.com/j2-ms/stacksmith/actions/runs/53214143330/job/164789584742) also exercises the workstation interface
and synthetic SSH peers. Search the job logs for `Stacksmith session`
for more runs, including the separate streams and escape sequences.

The examples below use ARM64 except where noted. A test version like
v1.2.4 is a build from [this change](https://github.com/j2-ms/stacksmith/commit/3bb8352957a7a66e9c904263cefd7f1505facc81).
The v0.7.0 to v0.7.1 comparison uses the original sources and release
digests on both sides. The earlier removal uses the same published
v0.7.1 build. Network-disabled fixtures substitute GitHub and
Cosign responses, Docker and service probes. These runs test the installed
program, private state, permissions, verification failures and file
replacement. They do not establish that a new release was signed.

Each capture includes the exit code and all nonempty streams. Standard
output includes terminal echoes. The two terminals are recorded separately,
so diagnostic lines are grouped, without implying an order between streams.
A bare `>` means Enter or an interruption. Hostnames, temporary paths,
commits, digests and IDs are normalized. The same placeholder can stand
for different values. The tests use the original IDs to check the match.
Terminal colors, carriage returns and trailing spaces are omitted.
Do not run the commands with placeholder values.

### How much the operator had to read

These counts include blank lines and echoed answers on both streams from
the ARM64 sessions, before copying them into Markdown. Long commands
and paths can occupy additional screen rows. The installation fixtures
already have administrator access. The separate sudo sessions below
show the extra interaction for an ordinary account.

| Task | Earlier client | This build | What still needs attention |
| --- | ---: | ---: | --- |
| Stable update with the recovery tool missing, 80 columns | 63 | 13 | One decision about adding the tool |
| Server erasure preview, 44 columns | 106 | 33 | Check losses, handoffs, backups and private inventory before approval |
| Server erasure with the reviewed ID and hostname, 44 columns | 63 | 11 | Check the receipt and outstanding external work |

## Updating Stacksmith

The starting sketch called for a version transition, service impact and
one result. Compare the earlier client with the next two runs. No input
was sent during the matching-tool update. On an ordinary account, sudo
adds one explanation of what needs access.

<details>
<summary>v0.7.0 installs v0.7.1 without an existing recovery tool · 80 columns · exit 0</summary>

Standard output

> ```text
> cedar: Stacksmith v0.7.0 to v0.7.1
> Finish pending work and check compatibility first.
> cedar: Review Stacksmith update
> Current CLI v0.7.0
> Finish any work in progress first. After this update, you will need new plans
> for other changes saved with this version.
> Saved a private plan. No change applied.
>
> Changes
> Replace v0.7.0 with v0.7.1 for Linux arm64
> /usr/local/bin/stacksmith
> Published stable. You trust the publisher to select this revision.
> Also install the offline recovery tool at
> /usr/local/bin/stacksmith-recover
> Recovery tool SHA-256
> <digest-or-id>
> Source commit
> <commit>
> Current SHA-256
> <digest-or-id>
> Proposed SHA-256
> <digest-or-id>
>
> Preserved
> All services, containers, configuration, data and timers
>
> Restarts
> None listed
> Downtime: None. Running processes keep their original executable.
> When you install the update, Stacksmith saves a copy of the current version
> first.
>
> Recovery
> Keep this full review privately off-host. The recovery tool can check this
> update after approval.
> Check offline after a disconnect
> sudo stacksmith-recover
> A separate decision can restore v0.7.0 from
> /usr/local/bin/stacksmith.previous-<digest-or-id>
>
> Verification
> Re-verify both binaries and the exact signed checksum list
> Check offline recovery and the previous CLI before replacement
> Confirm v0.7.1 at the installed path and review fresh plans for pending work
>
> Single-use plan ID
> <digest-or-id>
>
> Press Enter to decide later.
> Update Stacksmith to v0.7.1 on cedar? [y/N]
> > y
>
> cedar: Installed Stacksmith v0.7.1
> Previous executable
> /usr/local/bin/stacksmith.previous-<digest-or-id>
> Check which version your shell runs
> stacksmith --version
> If the CLI cannot start
> sudo stacksmith-recover
> ```

Standard error

> ```text
> Working: Checking the published stable version of Stacksmith
> Working: Downloading and verifying the CLI update
> Working: Verifying the release and preparing offline recovery
> Working: Saving the recovery copy before replacement
> ```

</details>

<details>
<summary>stacksmith update with a matching tool · 44 columns · exit 0</summary>

Standard output

> ```text
> Updating Stacksmith from v1.2.3 to v1.2.4.
> Services stay up.
> Stacksmith v1.2.4 installed.
> ```

</details>

<details>
<summary>Same request when already current · 80 columns · exit 0</summary>

Standard output

> ```text
> Stacksmith v1.2.4 is the latest stable version.
> ```

</details>

<details>
<summary>stacksmith update cli --verbose with a matching tool · 80 columns · exit 0</summary>

Standard output

> ```text
> Updating Stacksmith from v1.2.3 to v1.2.4. Services stay up.
> Stacksmith v1.2.4 installed.
> Version and file verified on cedar
> /usr/local/bin/stacksmith
> Offline recovery
> sudo stacksmith-recover
> ```

Standard error

> ```text
> Checking the latest stable version...
> Checking the signature and downloads for v1.2.4...
> Rechecking the selected release before installation...
> Checking that Stacksmith v1.2.4 starts...
> Verifying the previous version for offline recovery...
> ```

</details>

The ordinary account and protected process are captured separately.
The [sudo fixture](../tests/operator-session.py) records the exact request
as an unprivileged user. Its stand-in cannot change privileges or start
the command. A separate process in the same disposable installation
checks the independently reconstructed arguments and performs the change.
A successful handoff alone is insufficient evidence of installation.

<details>
<summary>Ordinary account, already current · 80 columns · exit 0</summary>

Standard output

> ```text
> Stacksmith v1.2.3 is the latest stable version.
> ```

</details>

<details>
<summary>Ordinary account with cached authorization · 80 columns · exit 0</summary>

Standard output

> ```text
> I need sudo on cedar to install Stacksmith v1.2.4.
> ```

</details>

<details>
<summary>Ordinary account with authentication · 80 columns · exit 0</summary>

Standard output

> ```text
> I need sudo on cedar to install Stacksmith v1.2.4.
> ```

Standard error

> ```text
> Simulated system sign-in
> ```

</details>

<details>
<summary>Protected process for the matching selection · 80 columns · exit 0</summary>

Standard output

> ```text
> Updating Stacksmith from v1.2.3 to v1.2.4. Services stay up.
> Stacksmith v1.2.4 installed.
> ```

</details>

<details>
<summary>Administrator access declined · 80 columns · exit 1</summary>

Standard output

> ```text
> I need sudo on cedar to install Stacksmith v1.2.4.
> ```

Standard error

> ```text
> Warning: Could not confirm administrator access or completion. If sudo refused,
> ask an administrator.
> If the update started, check offline before using the CLI
> sudo stacksmith-recover
> ```

</details>

A missing or earlier recovery tool adds one real decision. Enter
leaves the CLI and helper untouched. The second attempt with the earlier
tool sees the review retained by the first. The evidence remains on the
host in both cases.

<details>
<summary>Missing tool, defer · 44 columns · exit 0</summary>

Standard output

> ```text
> cedar: Stacksmith v1.2.3 to v1.2.4
> Also install stacksmith-recover for offline
> checks and rollback. Keeps the previous CLI.
> Services stay up. Settings and data stay in
> place.
> After a disconnect
> sudo stacksmith-recover
>
> Type details for the full review.
> Press Enter to decide later.
> Update Stacksmith to v1.2.4 on cedar?
> [y/N]
> >
> Saved the review for Stacksmith update on
> cedar. No change started.
> stacksmith resume
> ```

</details>

<details>
<summary>Missing tool, accept · 44 columns · exit 0</summary>

Standard output

> ```text
> cedar: Stacksmith v1.2.3 to v1.2.4
> Also install stacksmith-recover for offline
> checks and rollback. Keeps the previous CLI.
> Services stay up. Settings and data stay in
> place.
> After a disconnect
> sudo stacksmith-recover
>
> Type details for the full review.
> Press Enter to decide later.
> Update Stacksmith to v1.2.4 on cedar?
> [y/N]
> > y
>
> Stacksmith v1.2.4 installed. Offline
> recovery ready.
> ```

</details>

<details>
<summary>Missing tool, accept · 80 columns · exit 0</summary>

Standard output

> ```text
> cedar: Stacksmith v1.2.3 to v1.2.4
> Also install stacksmith-recover for offline checks and rollback. Keeps the
> previous CLI.
> Services stay up. Settings and data stay in place.
> After a disconnect
> sudo stacksmith-recover
>
> Type details for the full review.
> Press Enter to decide later.
> Update Stacksmith to v1.2.4 on cedar? [y/N]
> > y
>
> Stacksmith v1.2.4 installed. Offline recovery ready.
> ```

</details>

<details>
<summary>Missing tool, review details before accepting · 80 columns · exit 0</summary>

Standard output

> ```text
> cedar: Stacksmith v1.2.3 to v1.2.4
> Also install stacksmith-recover for offline checks and rollback. Keeps the
> previous CLI.
> Services stay up. Settings and data stay in place.
> After a disconnect
> sudo stacksmith-recover
>
> Type details for the full review.
> Press Enter to decide later.
> Update Stacksmith to v1.2.4 on cedar? [y/N]
> > details
> yes
> cedar: Review Stacksmith update
>
> Changes
> Replace v1.2.3 with v1.2.4 for Linux arm64
> /usr/local/bin/stacksmith
> Published stable. You trust the publisher to select this revision.
> Also install the offline recovery tool at
> /usr/local/bin/stacksmith-recover
> Recovery tool SHA-256
> <digest-or-id>
> Source commit
> <commit>
> Current SHA-256
> <digest-or-id>
> Proposed SHA-256
> <digest-or-id>
>
> Preserved
> All services, containers, configuration, data and timers
> Downtime: None. Running processes keep their original executable.
>
> Recovery
> A private copy of this review is saved separately. The recovery tool can check
> this update after installation.
> Check offline after a disconnect
> sudo stacksmith-recover
> A separate decision can restore v1.2.3 from
> /usr/local/bin/stacksmith.previous-<digest-or-id>
>
> Verification
> Re-verify both binaries and the exact signed checksum list
> Check offline recovery and the previous CLI before replacement
> Check the installed file and version v1.2.4. Starting this update retires
> earlier CLI previews.
>
> Single-use plan ID
> <digest-or-id>
>
> Press Enter to decide later.
> Update Stacksmith to v1.2.4 on cedar? [y/N]
> > yes
>
> Stacksmith v1.2.4 installed. Offline recovery ready.
> ```

</details>

<details>
<summary>Earlier trusted tool, defer · 44 columns · exit 0</summary>

Standard output

> ```text
> cedar: Stacksmith v1.2.3 to v1.2.4
> Also replace stacksmith-recover. Keeps both
> previous versions and can still check
> earlier updates.
> Services stay up. Settings and data stay in
> place.
> After a disconnect
> sudo stacksmith-recover
>
> Type details for the full review.
> Press Enter to decide later.
> Update Stacksmith to v1.2.4 on cedar?
> [y/N]
> >
> Saved the review for Stacksmith update on
> cedar. No change started.
> stacksmith resume
> ```

</details>

<details>
<summary>Earlier trusted tool, accept · 80 columns · exit 0</summary>

Standard output

> ```text
> cedar: Stacksmith v1.2.3 to v1.2.4
> Earlier reviews for v1.2.4 will no longer apply.
> Also replace stacksmith-recover. Keeps both previous versions and can still
> check earlier updates.
> Services stay up. Settings and data stay in place.
> After a disconnect
> sudo stacksmith-recover
>
> Type details for the full review.
> Press Enter to decide later.
> Update Stacksmith to v1.2.4 on cedar? [y/N]
> > yes
>
> Stacksmith v1.2.4 installed. Offline recovery ready.
> ```

</details>

<details>
<summary>Inspect the earlier recovery tool and defer · 80 columns · exit 0</summary>

Standard output

> ```text
> cedar: Stacksmith v1.2.4 to v1.2.5
> Also replace stacksmith-recover. Keeps both previous versions and can still
> check earlier updates.
> Services stay up. Settings and data stay in place.
> After a disconnect
> sudo stacksmith-recover
>
> Type details for the full review.
> Press Enter to decide later.
> Update Stacksmith to v1.2.5 on cedar? [y/N]
> > details
> cedar: Review Stacksmith update
>
> Changes
> Replace v1.2.4 with v1.2.5 for Linux arm64
> /usr/local/bin/stacksmith
> Published stable. You trust the publisher to select this revision.
> Replace the earlier offline recovery tool before the CLI
> /usr/local/bin/stacksmith-recover
> Keep the verified earlier tool at
> /usr/local/bin/stacksmith-recover.previous-<digest-or-id>
> The new tool can check earlier updates even if the CLI cannot start.
> Recovery tool SHA-256
> <digest-or-id>
> Source commit
> <commit>
> Current SHA-256
> <digest-or-id>
> Proposed SHA-256
> <digest-or-id>
>
> Preserved
> All services, containers, configuration, data and timers
> Downtime: None. Running processes keep their original executable.
>
> Recovery
> A private copy of this review is saved separately. The recovery tool can check
> this update after installation.
> Check offline after a disconnect
> sudo stacksmith-recover
> A separate decision can restore v1.2.4 from
> /usr/local/bin/stacksmith.previous-<digest-or-id>
>
> Verification
> Re-verify both binaries and the exact signed checksum list
> Check offline recovery and the previous CLI before replacement
> Check the installed file and version v1.2.5. Starting this update retires
> earlier CLI previews.
>
> Single-use plan ID
> <digest-or-id>
>
> Press Enter to decide later.
> Update Stacksmith to v1.2.5 on cedar? [y/N]
> >
> Saved the review for Stacksmith update on cedar. No change started.
> stacksmith resume
> ```

</details>

<details>
<summary>Unrecognized recovery tool · 44 columns · exit 1</summary>

Standard error

> ```text
> Cannot confirm offline recovery. Have the
> administrator check
> /usr/local/bin/stacksmith-recover before
> updating.
> ```

</details>

<details>
<summary>Saved review for the same version · 44 columns · exit 0</summary>

Standard output

> ```text
> cedar: Stacksmith v1.2.3 to v1.2.4
> Earlier reviews for v1.2.4 will no longer
> apply.
> Keeps the previous CLI for offline recovery.
> Services stay up. Settings and data stay in
> place.
> After a disconnect
> sudo stacksmith-recover
>
> Type details for the full review.
> Press Enter to decide later.
> Update Stacksmith to v1.2.4 on cedar?
> [y/N]
> >
> Saved the review for Stacksmith update on
> cedar. No change started.
> stacksmith resume
> ```

</details>

<details>
<summary>A new release appears during the check · 44 columns · exit 1</summary>

Standard output

> ```text
> Updating Stacksmith from v1.2.3 to v1.2.4.
> Services stay up.
> ```

Standard error

> ```text
> Change did not start. The installed copy or
> the published release changed. Review the
> new selection before updating.
> ```

</details>

<details>
<summary>Recovery tool disappears during the check · 44 columns · exit 1</summary>

Standard output

> ```text
> Updating Stacksmith from v1.2.3 to v1.2.4.
> Services stay up.
> ```

Standard error

> ```text
> Change did not start. This update now needs
> to install or replace stacksmith-recover.
> Review the change again before continuing.
> ```

</details>

<details>
<summary>Another release is saved while deciding · 44 columns · exit 1</summary>

Standard output

> ```text
> cedar: Stacksmith v1.2.3 to v1.2.4
> Also install stacksmith-recover for offline
> checks and rollback. Keeps the previous CLI.
> Services stay up. Settings and data stay in
> place.
> After a disconnect
> sudo stacksmith-recover
>
> Type details for the full review.
> Press Enter to decide later.
> Update Stacksmith to v1.2.4 on cedar?
> [y/N]
> > y
> ```

Standard error

> ```text
> Change did not start. This update now
> affects other saved work. Review the change
> again before continuing.
> sudo stacksmith work
> ```

</details>

<details>
<summary>Changed publication after checking details · 44 columns · exit 1</summary>

Standard output

> ```text
> cedar: Stacksmith v1.2.3 to v1.2.4
> Also install stacksmith-recover for offline
> checks and rollback. Keeps the previous CLI.
> Services stay up. Settings and data stay in
> place.
> After a disconnect
> sudo stacksmith-recover
>
> Type details for the full review.
> Press Enter to decide later.
> Update Stacksmith to v1.2.4 on cedar?
> [y/N]
> > details
> yes
> cedar: Review Stacksmith update
>
> Changes
> Replace v1.2.3 with v1.2.4 for Linux arm64
> /usr/local/bin/stacksmith
> Published stable. You trust the publisher to
> select this revision.
> Also install the offline recovery tool at
> /usr/local/bin/stacksmith-recover
> Recovery tool SHA-256
> <digest-or-id>
> Source commit
> <commit>
> Current SHA-256
> <digest-or-id>
> Proposed SHA-256
> <digest-or-id>
>
> Preserved
> All services, containers, configuration,
> data and timers
> Downtime: None. Running processes keep their
> original executable.
>
> Recovery
> A private copy of this review is saved
> separately. The recovery tool can check this
> update after installation.
> Check offline after a disconnect
> sudo stacksmith-recover
> A separate decision can restore v1.2.3 from
> /usr/local/bin/stacksmith.previous-<digest-or-id>
>
> Verification
> Re-verify both binaries and the exact signed
> checksum list
> Check offline recovery and the previous CLI
> before replacement
> Check the installed file and version v1.2.4.
> Starting this update retires earlier CLI
> previews.
>
> Single-use plan ID
> <digest-or-id>
>
> Press Enter to decide later.
> Update Stacksmith to v1.2.4 on cedar?
> [y/N]
> > y
> ```

Standard error

> ```text
> Change did not start. The installed copy or
> the published release changed. Review the
> new selection before updating.
> ```

</details>

<details>
<summary>Review a pinned downgrade to v0.7.1 · 44 columns · exit 0</summary>

Standard output

> ```text
> cedar: Stacksmith v1.2.3 to v0.7.1
> Strict downgrade. Confirm compatibility and
> independent approval for this older version.
> Source commit
> <commit>
> The Docker filter, observer and other jobs
> use this version on their next CLI call.
> v0.7.1 does not recognize this recovery
> tool. It will block future CLI updates and
> erasure. Keep the tool for offline restore.
> Check that both versions can read your
> settings and data.
> Rollback restores only the executable.
> Keeps the previous CLI for offline recovery.
> Services stay up. Settings and data stay in
> place.
> After a disconnect
> sudo stacksmith-recover
>
> Type details for the full review.
> Press Enter to decide later.
> Update Stacksmith to v0.7.1 on cedar?
> [y/N]
> > yes
>
> Stacksmith v0.7.1 installed.
> ```

</details>

<details>
<summary>Staged CLI reports the wrong version · 80 columns · exit 1</summary>

Standard output

> ```text
> Updating Stacksmith from v1.2.3 to v1.2.4. Services stay up.
> ```

Standard error

> ```text
> cedar: Stacksmith update stopped
> Verified CLI failed the version check before replacement. Stacksmith did not
> attempt to replace the CLI. A recovery copy may exist.
> Do not replay this change.
> sudo stacksmith-recover
> ```

</details>

For comparison, the older v0.6.0 updater needs a separate preparation
step. The current recovery tool can save a verified review for that
client. Installation is still a separate decision.

<details>
<summary>Cancel stacksmith-recover prepare · 20 columns · exit 0</summary>

Standard output

> ```text
> cedar  Stacksmith v0.6.0
> Save a recovery copy and check for a signed update?
> Services keep running. Installing the update needs separate approval.
> Type prepare to continue. Enter cancels.
> >
> Cancelled. CLI unchanged.
> ```

</details>

<details>
<summary>Prepare a first update from v0.6.0 · 44 columns · exit 0</summary>

Standard output

> ```text
> cedar  Stacksmith v0.6.0
> Save a recovery copy and check for a signed update?
> Services keep running. Installing the update needs separate approval.
> Type prepare to continue. Enter cancels.
> > prepare
> Checking release signatures...
> Recovery ready. No update started.
> cedar  Stacksmith v0.6.0 to v1.2.4
> <digest-or-id>
> Before approval, save the matching row privately off this host
> sudo stacksmith-recover export
> After a disconnect
> sudo stacksmith-recover
> Review this update before 2027-01-01T23:25:20.648858761Z
> stacksmith resume
> ```

</details>

## Interruption and restore

The first run loses its terminal before replacement. The following
independent scenario starts after a successful installation with an
unusable CLI. Inspection never starts either binary. Canceling a restore
leaves both versions available. Only the separate restore decision
changes the installed file.

<details>
<summary>Connection lost before replacement · 44 columns · exit 1</summary>

Standard output

> ```text
> Updating Stacksmith from v1.2.3 to v1.2.4.
> Services stay up.
> ```

Standard error

> ```text
> Update interrupted before replacement. Check
> the original host offline.
> sudo stacksmith-recover
> ```

</details>

<details>
<summary>sudo stacksmith-recover after installation · 80 columns · exit 0</summary>

Standard output

> ```text
> cedar  Stacksmith v1.2.3 to v1.2.4
> <digest-or-id>
> Installed file matches v1.2.4. Recovery copy matches v1.2.3.
> Applied receipt reports successful directory sync. No later operation recorded.
> Metadata unchanged for the settings checked. Contents and data unchecked.
> Signatures unavailable. CLI startup and service health unchecked.
>
> Match this host and full ID to the automatically saved review. For private paths and hashes
> sudo stacksmith-recover export
> After a match, check startup as your usual user
> stacksmith -v
> If startup fails, check v1.2.3 can read your settings and data before restoring
> sudo stacksmith-recover restore
> ```

</details>

<details>
<summary>Interrupt the restore decision · 44 columns · exit 1</summary>

Standard output

> ```text
> cedar  Stacksmith v1.2.3 to v1.2.4
> <digest-or-id>
> Installed file matches v1.2.4. Recovery copy matches v1.2.3.
> Applied receipt reports successful directory sync. No later operation recorded.
> Metadata unchanged for the settings checked. Contents and data unchecked.
> Signatures unavailable. CLI startup and service health unchecked.
>
> Services keep running. Settings, credentials, data and journals stay in place.
> Continue only if v1.2.3 can read the current settings and data.
> Type details for paths and checks.
> Restore only Stacksmith v1.2.3 on cedar?
> Type restore to continue. Enter cancels.
> >
> ```

Standard error

> ```text
>
> Restore interrupted. Check the result before acting again
> sudo stacksmith-recover
> ```

</details>

<details>
<summary>Restore the checked previous executable · 80 columns · exit 0</summary>

Standard output

> ```text
> cedar  Stacksmith v1.2.3 to v1.2.4
> <digest-or-id>
> Installed file matches v1.2.4. Recovery copy matches v1.2.3.
> Applied receipt reports successful directory sync. No later operation recorded.
> Metadata unchanged for the settings checked. Contents and data unchecked.
> Signatures unavailable. CLI startup and service health unchecked.
>
> Services keep running. Settings, credentials, data and journals stay in place.
> Continue only if v1.2.3 can read the current settings and data.
> Type details for paths and checks.
> Restore only Stacksmith v1.2.3 on cedar?
> Type restore to continue. Enter cancels.
> > restore
> Restored Stacksmith v1.2.3 on cedar
> Check the services on this host
> stacksmith status
> ```

</details>

<details>
<summary>Receipt disappears during a restore decision · 44 columns · exit 2</summary>

Standard output

> ```text
> cedar  Stacksmith v1.2.3 to v1.2.4
> <digest-or-id>
> Installed file matches v1.2.4. Recovery copy matches v1.2.3.
> Applied receipt reports successful directory sync. No later operation recorded.
> Metadata unchanged for the settings checked. Contents and data unchecked.
> Signatures unavailable. CLI startup and service health unchecked.
>
> Services keep running. Settings, credentials, data and journals stay in place.
> Continue only if v1.2.3 can read the current settings and data.
> Type details for paths and checks.
> Restore only Stacksmith v1.2.3 on cedar?
> Type restore to continue. Enter cancels.
> > restore
> ```

Standard error

> ```text
> Restore stopped. The update is no longer confirmed. Check again on this host
> sudo stacksmith-recover
> ```

</details>

<details>
<summary>An existing recovery tool cannot confirm the independent review · 44 columns · exit 1</summary>

Standard error

> ```text
> The CLI was not replaced. The recovery tool
> or its records may have changed. Check
> offline recovery against the private review.
> sudo stacksmith-recover
> ```

</details>

The update in this restore decision ran under v0.7.1. The subsequent recovery
tool replacement lost its reply after changing the file. Restoring
v0.7.1 at that point would leave an older CLI with the newer helper.

<details>
<summary>Restore decision after interrupted migration from v0.7.1 · 44 columns · exit 0</summary>

Standard output

> ```text
> cedar  Stacksmith v0.7.1 to v1.2.4
> <digest-or-id>
> Installed file matches v1.2.4. Recovery copy matches v0.7.1.
> Applied receipt reports successful directory sync. No later operation recorded.
> v0.7.1 does not recognize the installed recovery tool.
> That version blocks CLI updates and erasure. Keep the tool for offline recovery.
> Metadata unchanged for the settings checked. Contents and data unchecked.
> Signatures unavailable. CLI startup and service health unchecked.
>
> Services keep running. Settings, credentials, data and journals stay in place.
> Continue only if v0.7.1 can read the current settings and data.
> Type details for paths and checks.
> Restore only Stacksmith v0.7.1 on cedar?
> Type restore to continue. Enter cancels.
> >
> Cancelled. CLI unchanged.
> ```

</details>

<details>
<summary>Interrupt install.sh --offline · 20 columns · exit 130</summary>

Standard output

> ```text
> Offline evidence only. Signatures unavailable. No approval granted.
> ```

Standard error

> ```text
> Reviewed plan ID
> Offline check interrupted. Discard partial results and check again.
> ```

</details>

## Permanent removal

The Server runs start with `stacksmith uninstall all --purge --plan`.
Each run then uses `apply --plan ID --erase HOST` against the same
review. On the same synthetic Server, the v0.7.1 client printed 19
progress messages during apply, two success statements and the full
ID twice. The new client shows three phases, one outcome, the receipt
path and the outstanding owner action. The receipt survives clearing
the ordinary journal.

For both architectures, removing ANSI styling from the color runs gave
the same sanitized text on both streams as the plain runs at 44 and 80
columns. The [fixture](../tests/uninstall.py) also checks the unmasked
command, inventory, ownership, exact effects and receipt on disk.

<details>
<summary>v0.7.1 Server preview · 44 columns · exit 0</summary>

Standard output

> ```text
> cedar: Review CLI, service and
> permanent data removal
> Saved a private plan. No change applied.
>
> Changes
> Permanent loss. First save a private
> off-host copy of this review, the operation
> journal, recovery receipts and repository
> passwords.
> Stop and remove stacksmith_traefik
> Stop and remove stacksmith_portainer
> Remove the private network
> stacksmith_management
> Retire the Traefik discovery filter service
> and socket.
> Erase stacksmith_traefik-certificates
> including Traefik certificates and private
> keys.
> Erase stacksmith_portainer-data including
> Portainer accounts, settings and database.
> Erase setup settings and credentials needed
> to reuse this installation
> /etc/stacksmith/bootstrap.yml
> /etc/stacksmith/cloudflare-token
> /etc/stacksmith/status-url
> Erase the protected Compose project and
> local credentials
> /etc/stacksmith/core/.env
> /etc/stacksmith/core/admin-password
> /etc/stacksmith/core/docker-compose.yml
> /etc/stacksmith/core/stacksmith.svg
> /etc/stacksmith/core/traefik.yml
> Erase 2 files under
> /var/lib/stacksmith/plans,
> including earlier reviews and their markers.
> Erase this decision and
> /var/lib/stacksmith/operations.jsonl
> last. Local history and recovery evidence
> will be lost.
> Remove the CLI after services. Local and SSH
> callers will lose this command.
> /usr/local/bin/stacksmith
>
> Preserved
> Other applications, adopted resources,
> Docker images, separate restic repositories
> and independent backups
> The empty host lock, unrelated application
> files, external registrations, DNS, remote
> copies and system logs
>
> Restarts
> None listed
> Downtime: Management, routing and scheduled
> jobs listed above will stay off.
>
> Recovery
> No undo. An independent backup requires its
> own password. Save both separately before
> approval. Review DNS and revoke unused
> tokens with their providers.
>
> Verification
> Hand off external jobs, shared routes, fleet
> callers and observer readers before
> continuing.
> Check the reviewed units and containers,
> network and forwarding on this host. Check
> Portainer registration and DNS separately.
> Retirement inventory
> <digest-or-id>
> Installed CLI SHA-256
> <digest-or-id>
> Check the installed path separately from any
> other copies found by the shell.
>
> If the terminal disconnects
> Check the exact installed path, then look
> for other shell copies.
> ls -ld /usr/local/bin/stacksmith
> type -a stacksmith
> Keep the review privately off this host.
> Erasure removes local evidence last. Missing
> records alone cannot confirm completion.
> Single-use plan ID
> <digest-or-id>
> Look up this removal in the private journal.
> A start without a final result needs
> investigation.
> sudo grep -F <digest-or-id> /var/lib/stacksmith/operations.jsonl
> Check the reviewed containers, networks,
> volumes and systemd units independently.
> https://github.com/j2-ms/stacksmith/blob/main/docs/uninstall.md
> Warning: Permanent loss. Save independent
> backups and the review first. The next
> command authorizes erasure without another
> question.
> sudo stacksmith apply --plan <digest-or-id> --erase cedar
> ```

Standard error

> ```text
> Working: Checking for services that need the
> CLI
> Working: Checking service ownership,
> schedules and other consumers on
> cedar
> Working: Checking the private files, saved
> executables, recovery records and mounted
> volumes
> ```

</details>

<details>
<summary>v0.7.1 Server apply · 44 columns · exit 0</summary>

Standard output

> ```text
> cedar: CLI, service and permanent
> data removal applied
> <digest-or-id>
> cedar: Removed the CLI and erased the
> reviewed local data.
> Keep the private off-host review. The local
> journal has been erased.
> Confirmed retired
> stacksmith_traefik
> stacksmith_portainer
> stacksmith_management
> stacksmith-filter.socket
> stacksmith-filter.service
> Confirmed erased Docker volumes
> stacksmith_traefik-certificates
> stacksmith_portainer-data
> Applications, independent backups and
> external records remain. Review DNS,
> credentials, observer readers and Portainer
> registration with their owners.
> https://github.com/j2-ms/stacksmith/blob/main/docs/uninstall.md
> Check the installed path and other copies
> separately.
> ls -ld /usr/local/bin/stacksmith
> type -a stacksmith
> Removal ID
> <digest-or-id>
> ```

Standard error

> ```text
> Working: Rechecking uninstall on
> cedar
> Working: Checking service ownership,
> schedules and other consumers on
> cedar
> Working: Checking Docker, maintenance and
> Tailscale on cedar
> Working: Checking the private files, saved
> executables, recovery records and mounted
> volumes
> Working: Checking protected service settings
> and the Portainer status route
> Working: Applying uninstall on cedar
> Working: Checking Docker, maintenance and
> Tailscale on cedar
> Working: Checking protected service settings
> and the Portainer status route
> Working: removal of stacksmith_traefik
> Working: removal of stacksmith_portainer
> Working: removal of stacksmith_management
> Working: removal of the Docker filter and
> socket
> Working: service retirement and retained
> volumes
> Working: erasure of
> stacksmith_traefik-certificates
> Working: erasure of
> stacksmith_portainer-data
> Working: erasure of the reviewed private
> files
> Working: absence of the reviewed services
> and volumes
> Working: Checking remaining CLI dependencies
> before removing the executable
> Working: Checking the remaining recovery
> records before erasing local history
> ```

</details>

<details>
<summary>Server preview · 44 columns · exit 0</summary>

Standard output

> ```text
> cedar: Preview only. Erasure is
> permanent.
>
> Stops and removes
> Traefik routing, Portainer Server, private
> network, Stacksmith Docker filter and its
> socket, Stacksmith CLI.
>
> Permanent loss
> TLS certificates and private keys, Portainer
> accounts, settings and database, setup
> settings, Compose files and credentials,
> local work history.
>
> Keeps
> other apps, Docker images, independent
> backups, DNS and external registrations.
>
> Hand off first
> shared routes, SSH and fleet callers,
> external jobs.
>
> Save first
> Test the backup and store its password
> separately. Secure the journal, recovery
> receipts and this inventory off-host.
> Private inventory. Removal writes
> receipt.json in the same folder.
> /root/stacksmith-removal-<prefix>/review.json
>
> Warning: This command erases data
> immediately without another question.
> sudo stacksmith apply --plan <digest-or-id> --erase cedar
> ```

</details>

<details>
<summary>Server apply · 44 columns · exit 0</summary>

Standard output

> ```text
> cedar: Removed Stacksmith and erased
> the reviewed local data.
> Private receipt
> /root/stacksmith-removal-<prefix>/receipt.json
> Review unused DNS records and revoke unused
> credentials with their providers.
> ```

Standard error

> ```text
> Checking service ownership and dependencies
> on cedar...
> Stopping and removing the reviewed
> services...
> Erasing the reviewed data...
> ```

</details>

<details>
<summary>Server preview · 80 columns · exit 0</summary>

Standard output

> ```text
> cedar: Preview only. Erasure is permanent.
>
> Stops and removes
> Traefik routing, Portainer Server, private network, Stacksmith Docker filter and
> its socket, Stacksmith CLI.
>
> Permanent loss
> TLS certificates and private keys, Portainer accounts, settings and database,
> setup settings, Compose files and credentials, local work history.
>
> Keeps
> other apps, Docker images, independent backups, DNS and external registrations.
>
> Hand off first
> shared routes, SSH and fleet callers, external jobs.
>
> Save first
> Test the backup and store its password separately. Secure the journal, recovery
> receipts and this inventory off-host.
> Private inventory. Removal writes receipt.json in the same folder.
> /root/stacksmith-removal-<prefix>/review.json
>
> Warning: This command erases data immediately without another question.
> sudo stacksmith apply --plan <digest-or-id> --erase cedar
> ```

</details>

<details>
<summary>Server apply · 80 columns · exit 0</summary>

Standard output

> ```text
> cedar: Removed Stacksmith and erased the reviewed local data.
> Private receipt
> /root/stacksmith-removal-<prefix>/receipt.json
> Review unused DNS records and revoke unused credentials with their providers.
> ```

Standard error

> ```text
> Checking service ownership and dependencies on cedar...
> Stopping and removing the reviewed services...
> Erasing the reviewed data...
> ```

</details>

<details>
<summary>Server preview with redirected streams · pipe · exit 0</summary>

Standard output

> ```text
> cedar: Preview only. Erasure is permanent.
>
> Stops and removes
> Traefik routing, Portainer Server, private network, Stacksmith Docker filter and
> its socket, Stacksmith CLI.
>
> Permanent loss
> TLS certificates and private keys, Portainer accounts, settings and database,
> setup settings, Compose files and credentials, local work history.
>
> Keeps
> other apps, Docker images, independent backups, DNS and external registrations.
>
> Hand off first
> shared routes, SSH and fleet callers, external jobs.
>
> Save first
> Test the backup and store its password separately. Secure the journal, recovery
> receipts and this inventory off-host.
> Private inventory. Removal writes receipt.json in the same folder.
> /root/stacksmith-removal-<prefix>/review.json
>
> Warning: This command erases data immediately without another question.
> sudo stacksmith apply --plan <digest-or-id> --erase cedar
> ```

</details>

<details>
<summary>Server apply with redirected streams · pipe · exit 0</summary>

Standard output

> ```text
> cedar: Removed Stacksmith and erased the reviewed local data.
> Private receipt
> /root/stacksmith-removal-<prefix>/receipt.json
> Review unused DNS records and revoke unused credentials with their providers.
> ```

</details>

<details>
<summary>Server preview --verbose · 44 columns · exit 0</summary>

Standard output

> ```text
> cedar: Preview only. Erasure is
> permanent.
>
> Stops and removes
> Traefik routing, Portainer Server, private
> network, Stacksmith Docker filter and its
> socket, Stacksmith CLI.
>
> Permanent loss
> TLS certificates and private keys, Portainer
> accounts, settings and database, setup
> settings, Compose files and credentials,
> local work history.
>
> Keeps
> other apps, Docker images, independent
> backups, DNS and external registrations.
>
> Hand off first
> shared routes, SSH and fleet callers,
> external jobs.
>
> Save first
> Test the backup and store its password
> separately. Secure the journal, recovery
> receipts and this inventory off-host.
> Private inventory. Removal writes
> receipt.json in the same folder.
> /root/stacksmith-removal-<prefix>/review.json
> Checked local dependencies and saved work.
> /usr/local/bin/stacksmith
>
> Warning: This command erases data
> immediately without another question.
> sudo stacksmith apply --plan <digest-or-id> --erase cedar
> ```

Standard error

> ```text
> Checking service ownership and dependencies
> on cedar...
> Checking Docker, maintenance and Tailscale
> on cedar...
> Checking private files, recovery records and
> volumes...
> Checking protected service settings and the
> Portainer status route...
> ```

</details>

<details>
<summary>Server apply --verbose · 44 columns · exit 0</summary>

Standard output

> ```text
> cedar: Removed Stacksmith and erased
> the reviewed local data.
> Private receipt
> /root/stacksmith-removal-<prefix>/receipt.json
> Removed: stacksmith_traefik,
> stacksmith_portainer, stacksmith_management,
> stacksmith-filter.socket,
> stacksmith-filter.service
>
> Erased volumes
> stacksmith_traefik-certificates
> stacksmith_portainer-data
> Review unused DNS records and revoke unused
> credentials with their providers.
> ```

Standard error

> ```text
> Checking service ownership and dependencies
> on cedar...
> Checking Docker, maintenance and Tailscale
> on cedar...
> Checking private files, recovery records and
> volumes...
> Checking protected service settings and the
> Portainer status route...
> Stopping and removing the reviewed
> services...
> Erasing the reviewed data...
> Checking remaining CLI dependencies...
> Verifying removal before clearing local
> history...
> ```

</details>

The next two screens belong to a separate Agent installation. A hangup
arrives after stopping the container, before confirming its removal.
On the next Server only one volume deletion can be confirmed.
On the last, a new cron job blocks CLI removal after erasure.

<details>
<summary>Agent preview · 44 columns · exit 0</summary>

Standard output

> ```text
> cedar: Preview only. Erasure is
> permanent.
>
> Stops and removes
> Portainer Agent, private network, Stacksmith
> CLI.
>
> Permanent loss
> setup settings and credentials, local work
> history.
>
> Keeps
> other apps, Docker images, independent
> backups, DNS and external registrations.
>
> Hand off first
> SSH and fleet callers, external jobs, Agent
> registration and shared access with the
> Portainer administrator.
>
> Save first
> Test the backup and store its password
> separately. Secure the journal, recovery
> receipts and this inventory off-host.
> Private inventory. Removal writes
> receipt.json in the same folder.
> /root/stacksmith-removal-<prefix>/review.json
>
> Warning: This command erases data
> immediately without another question.
> sudo stacksmith apply --plan <digest-or-id> --erase cedar
> ```

</details>

<details>
<summary>Agent apply interrupted after stop · 44 columns · exit 1</summary>

Standard error

> ```text
> Checking service ownership and dependencies
> on cedar...
> Stopping and removing the reviewed
> services...
> cedar: Permanent removal stopped
> Could not confirm removal of
> portainer_agent. The container stopped.
> Check it and its volumes in Docker. Do not
> replay.
>
> Check the private removal record
> /root/stacksmith-removal-<prefix>
> Match receipt.json to review.json. Missing
> files cannot confirm erasure.
> ls -ld /usr/local/bin/stacksmith
> https://github.com/j2-ms/stacksmith/blob/main/docs/uninstall.md#check-a-disconnect-without-stacksmith
> ```

</details>

<details>
<summary>Server partial erasure · pipe · exit 1</summary>

Standard error

> ```text
> cedar: Permanent removal stopped
> Confirmed erasure of stacksmith_traefik-certificates. Could not confirm erasure
> of stacksmith_portainer-data. Ask the owner to check whether this volume still
> exists. Do not replay.
>
> Check the private removal record
> /root/stacksmith-removal-<prefix>
> Match receipt.json to review.json. Missing files cannot confirm erasure.
> ls -ld /usr/local/bin/stacksmith
> https://github.com/j2-ms/stacksmith/blob/main/docs/uninstall.md#check-a-disconnect-without-stacksmith
> ```

</details>

<details>
<summary>A new caller blocks CLI removal after data loss · pipe · exit 1</summary>

Standard error

> ```text
> cedar: Permanent removal stopped
> Removed the reviewed services. Erased the reviewed volumes and private files.
> CLI removal was not attempted. A local cron job references Stacksmith. Hand it
> off before removal. Stopped before clearing local history.
> Do not replay this change.
>
> Check the private removal record
> /root/stacksmith-removal-<prefix>
> Match receipt.json to review.json. Missing files cannot confirm erasure.
> ls -ld /usr/local/bin/stacksmith
> https://github.com/j2-ms/stacksmith/blob/main/docs/uninstall.md#check-a-disconnect-without-stacksmith
> ```

</details>

## CLI removal with retained data

The first two examples show a live dependency and a separate Agent
retirement review. For CLI-only removal, the operator asks for details
and defers. In a new session the operator
reopens the saved review. The [test](../tests/cli-release.py) then checks
the journal for this removal without using the removed CLI.

<details>
<summary>CLI removal with a dependency · 44 columns · exit 1</summary>

Standard error

> ```text
> Checking what depends on Stacksmith...
> stacksmith-filter.socket present. Hand off
> its consumers and retire the unit
> separately.
>
> Check removal without saving a plan
> sudo stacksmith work removal
> ```

</details>

<details>
<summary>Review Agent retirement and defer · 44 columns · exit 0</summary>

Standard output

> ```text
> cedar: Review managed service removal
>
> Stops and removes
> Portainer Agent, private network.
>
> Keeps
> Stacksmith CLI, settings, credentials,
> volumes and history, other apps, Docker
> images, independent backups, DNS and
> external registrations.
>
> Hand off first
> Agent registration and shared access with
> the Portainer administrator.
>
> Type details for the full review.
> Press Enter to decide later.
> Retire the reviewed services on cedar
> and keep the CLI?
> Type remove services to continue.
> > details
> cedar: Review managed service removal
>
> Changes
> Stop and remove portainer_agent
> Remove the private network stacksmith_agent
>
> Preserved
> Other applications, adopted resources,
> Docker images, separate restic repositories
> and independent backups
> Private settings, credentials, certificates,
> staged restores, backups, previous CLIs and
> journals
> /etc/stacksmith
> /var/lib/stacksmith
> The installed Stacksmith CLI
> Downtime: Management, routing and scheduled
> jobs listed above will stay off.
>
> Recovery
> Reinstall a compatible signed CLI if needed.
> Keep the private records and check the
> retained files and volumes with their owner
> before restarting anything.
>
> Verification
> Hand off external jobs, shared routes, fleet
> callers and observer readers before
> continuing.
> Check the reviewed units and containers,
> network and forwarding on this host. Check
> Portainer registration and DNS separately.
> Retirement inventory
> <digest-or-id>
> Have the Server owner remove this Agent
> registration and check which hosts still use
> the shared secret.
>
> Single-use plan ID
> <digest-or-id>
>
> Press Enter to decide later.
> Retire the reviewed services on cedar
> and keep the CLI?
> Type remove services to continue.
> >
> Saved the review for managed service removal
> on cedar. No change started.
> stacksmith resume
> ```

</details>

<details>
<summary>Defer CLI removal · 80 columns · exit 0</summary>

Standard output

> ```text
> cedar: Review Stacksmith removal
> Remove only this CLI path
> /usr/local/bin/stacksmith
> Hand off SSH and fleet callers, external jobs and custom services first.
> Services keep running. Settings, credentials, volumes and history stay here.
> Reinstall a compatible signed CLI to use the saved work again.
>
> After a disconnect, check removal in the private journal
> /var/lib/stacksmith/operations.jsonl
>
> Type details for the full review.
> Press Enter to decide later.
> Remove the Stacksmith CLI from cedar?
> Type remove to continue.
> > details
> yes
> cedar: Review Stacksmith removal
>
> Changes
> Remove only this CLI path
> /usr/local/bin/stacksmith
> Installed SHA-256
> <digest-or-id>
>
> Preserved
> Workloads, timers, configuration, credentials, volumes, backups, plans, journals
> and other files
> Downtime: No services stopped. Local and SSH calls to this path will stop
> working.
>
> Recovery
> Reinstall a compatible signed CLI against the retained private state. No service
> teardown or data deletion.
>
> Verification
> Checked the installed executable, outstanding work, filter and observer
> dependencies
> Before approval confirm fleet callers, external jobs and custom services have
> been handed off
> Check that the path is absent and review any other copies on PATH
>
> Single-use plan ID
> <digest-or-id>
>
> Press Enter to decide later.
> Remove the Stacksmith CLI from cedar?
> Type remove to continue.
> >
> Saved the review for Stacksmith removal on cedar. No change started.
> stacksmith resume
> ```

Standard error

> ```text
> Checking what depends on Stacksmith...
> ```

</details>

<details>
<summary>Resume and approve CLI removal · 80 columns · exit 0</summary>

Standard output

> ```text
> cedar: Saved work
>
> Ready to review
> Saved 1 Jan 2027 UTC
> 1. 23:10: Stacksmith removal
> Enter a record number to continue, or view NUMBER to inspect it. Enter stops.
> > 1
> cedar: Review Stacksmith removal
> Remove only this CLI path
> /usr/local/bin/stacksmith
> Hand off SSH and fleet callers, external jobs and custom services first.
> Services keep running. Settings, credentials, volumes and history stay here.
> Reinstall a compatible signed CLI to use the saved work again.
>
> After a disconnect, check removal in the private journal
> /var/lib/stacksmith/operations.jsonl
>
> Type details for the full review.
> Press Enter to decide later.
> Remove the Stacksmith CLI from cedar?
> Type remove to continue.
> > details
> yes
> cedar: Review Stacksmith removal
>
> Changes
> Remove only this CLI path
> /usr/local/bin/stacksmith
> Installed SHA-256
> <digest-or-id>
>
> Preserved
> Workloads, timers, configuration, credentials, volumes, backups, plans, journals
> and other files
> Downtime: No services stopped. Local and SSH calls to this path will stop
> working.
>
> Recovery
> Reinstall a compatible signed CLI against the retained private state. No service
> teardown or data deletion.
>
> Verification
> Checked the installed executable, outstanding work, filter and observer
> dependencies
> Before approval confirm fleet callers, external jobs and custom services have
> been handed off
> Check that the path is absent and review any other copies on PATH
>
> Single-use plan ID
> <digest-or-id>
>
> Press Enter to decide later.
> Remove the Stacksmith CLI from cedar?
> Type remove to continue.
> > remove
>
> cedar: Removed the CLI only.
> Services, settings, schedules, backups and history remain.
> ```

Standard error

> ```text
> Rechecking Stacksmith removal...
> ```

</details>

## Installation and return

The pinned launcher still supplies its own progress, first trust decision
and shell guidance. This change controls its signed child. The Server runs
include `details` before deferral. Both roles use synthetic input.
No real accounts, certificates or network routes are involved.

<details>
<summary>README installation with the new signed child · 44 columns · exit 0</summary>

Standard output

> ```text
> Published stable. You trust the Stacksmith publisher to select this revision.
> Stacksmith v1.2.4 for Linux arm64
> Source commit
> <commit>
> Root uses a trusted system Cosign or a pinned temporary copy to verify the installer.
> Root runs the verified installer and native version check, then creates
> /usr/local/bin/stacksmith
> No services start.
> Type install to continue. Enter cancels.
> install
> Check an interrupted update offline
> sudo stacksmith-recover
> Installed Stacksmith v1.2.4
> /usr/local/bin/stacksmith
>
> Check which copy your shell will run
> hash -r
> type -a stacksmith
> Continue only if the first result is this file
> /usr/local/bin/stacksmith
>
> Set up Portainer with HTTPS on a new host
> stacksmith setup
>
> Show the version and other tasks
> stacksmith
> ```

Standard error

> ```text
> Working - Checking the published stable release and exact Git tag
> Working - Downloading install.sh
> Working - Downloading install.sh.sigstore.json
> Working - Verifying install.sh
> Working - Rechecking the selected stable release
> Working - Checking the signed release for Linux amd64 and arm64
> Working - Checking the verified native CLI version
> Working - Installing the CLI without overwriting an existing path
> ```

</details>

<details>
<summary>Reinstall and decline the helper replacement · 44 columns · exit 1</summary>

Standard output

> ```text
> Published stable. You trust the Stacksmith publisher to select this revision.
> Stacksmith v1.2.3 for Linux arm64
> Source commit
> <commit>
> Root uses a trusted system Cosign or a pinned temporary copy to verify the installer.
> Root runs the verified installer and native version check, then creates
> /usr/local/bin/stacksmith
> No services start.
> Type install to continue. Enter cancels.
> install
> This installer includes a newer stacksmith-recover.
> Keep the earlier copy and access to past update records.
> Type details for paths and checks.
> Replace the recovery tool and continue installation?
> Type replace to continue. Enter cancels.
> > details
> replace
> Replace
> /usr/local/bin/stacksmith-recover
> Keep the verified previous copy at
> /usr/local/bin/stacksmith-recover.previous-<digest-or-id>
> New tool SHA-256
> <digest-or-id>
> Replace the recovery tool and continue installation?
> Type replace to continue. Enter cancels.
> >
> Cancelled. CLI unchanged.
> ```

Standard error

> ```text
> Working - Checking the published stable release and exact Git tag
> Working - Downloading install.sh
> Working - Downloading install.sh.sigstore.json
> Working - Verifying install.sh
> Working - Rechecking the selected stable release
> Working - Checking the signed release for Linux amd64 and arm64
> ```

</details>

<details>
<summary>Reinstall with a known older helper · 44 columns · exit 0</summary>

Standard output

> ```text
> Published stable. You trust the Stacksmith publisher to select this revision.
> Stacksmith v1.2.3 for Linux arm64
> Source commit
> <commit>
> Root uses a trusted system Cosign or a pinned temporary copy to verify the installer.
> Root runs the verified installer and native version check, then creates
> /usr/local/bin/stacksmith
> No services start.
> Type install to continue. Enter cancels.
> install
> This installer includes a newer stacksmith-recover.
> Keep the earlier copy and access to past update records.
> Type details for paths and checks.
> Replace the recovery tool and continue installation?
> Type replace to continue. Enter cancels.
> > replace
> Check an interrupted update offline
> sudo stacksmith-recover
> Installed Stacksmith v1.2.3
> /usr/local/bin/stacksmith
>
> Check which copy your shell will run
> hash -r
> type -a stacksmith
> Continue only if the first result is this file
> /usr/local/bin/stacksmith
>
> Set up Portainer with HTTPS on a new host
> stacksmith setup
>
> Show the version and other tasks
> stacksmith
> ```

Standard error

> ```text
> Working - Checking the published stable release and exact Git tag
> Working - Downloading install.sh
> Working - Downloading install.sh.sigstore.json
> Working - Verifying install.sh
> Working - Rechecking the selected stable release
> Working - Checking the signed release for Linux amd64 and arm64
> Working - Checking the verified native CLI version
> Working - Installing the CLI without overwriting an existing path
> ```

</details>

<details>
<summary>Ordinary account with no arguments · 80 columns · exit 0</summary>

Standard output

> ```text
> Stacksmith v1.2.3
> Get started
>   stacksmith setup    Start or continue setup on this host
>   stacksmith status   See what's running
>   stacksmith doctor   Check health and access
>
> Maintain this host
>   stacksmith upgrade --plan   Preview service restarts
>   stacksmith update           Install the latest stable CLI
>   stacksmith resume           Return to saved work
>   stacksmith uninstall        Review what to remove or keep
>
> All commands
>   stacksmith --help --verbose
> Help -h or --help. Version -v or --version.
> ```

</details>

<details>
<summary>Agent setup, change role and decline contact · 44 columns · exit 0</summary>

Standard output

> ```text
> How do you want to manage Docker on
> cedar?
>
> 1. Run Portainer here. Open it over HTTPS.
> 2. Connect to Portainer elsewhere. Install
> only the Agent here.
>
> Choose 1 or 2. Enter quits.
> > 1
> Checking this host for Portainer and
> Traefik.
> b goes back. q quits.
> Use an A record or CNAME that resolves to
> 100.64.0.1. Choose DNS only in Cloudflare.
> Portainer hostname
> > b
> 1
> Nothing saved. No services started.
> How do you want to manage Docker on
> cedar?
>
> 1. Run Portainer here. Open it over HTTPS.
> 2. Connect to Portainer elsewhere. Install
> only the Agent here.
>
> Choose 1 or 2. Enter quits.
> > 2
> Checking cedar for the Portainer
> Agent.
> b goes back. q quits.
> Use your existing Server's DNS name without
> https:// or a port. You'll decide when to
> contact it.
> Portainer hostname
> > remote.mydomain.test
> Confirm that 100.64.0.1 can read GET
> /api/status over HTTPS on
> remote.mydomain.test. Ask for status access
> only.
> Before registering the environment in
> Portainer, check the private route. Only
> this Server should reach the Agent on TCP
> 9001.
> Get AGENT_SECRET privately from that
> Server's administrator.
> Shared Agent secret or protected file path
> (hidden)
> >
>
> cedar: Agent settings
> Portainer Server: remote.mydomain.test
> The shared secret stays private. No Server
> contacted.
>
> To edit, type server, secret.
> Type details for file paths and permissions.
>
> Saving starts no services. Enter cancels.
> Save private settings on cedar? [y/N]
> > y
> Private settings saved. Services have not
> started.
> Connect cedar to Portainer
> The Agent would let this Server administer
> Docker on cedar.
> This checks HTTPS without credentials and
> can save a plan. Installation needs separate
> approval. No forwarding will be enabled.
>
> Press Enter to stop without contacting the
> Server.
> Check remote.mydomain.test? [y/N] >
>
> No Server contacted. No Agent installed.
> ```

</details>

The tests paste a second line after a typo in both runs. The echoed
`2` cannot choose a role and the queued `y` cannot save settings.
Each decision waits for fresh input. The second run uses
`stacksmith init server --setup` and asks to inspect file permissions
before editing one field.

<details>
<summary>Server setup, correct DNS, save and defer · 44 columns · exit 0</summary>

Standard output

> ```text
> How do you want to manage Docker on
> cedar?
>
> 1. Run Portainer here. Open it over HTTPS.
> 2. Connect to Portainer elsewhere. Install
> only the Agent here.
>
> Choose 1 or 2. Enter quits.
> > typo
> 2
> Choose 1 to run Portainer or 2 to connect
> this host. Enter quits.
> > 1
> Checking this host for Portainer and
> Traefik.
> b goes back. q quits.
> Use an A record or CNAME that resolves to
> 100.64.0.1. Choose DNS only in Cloudflare.
> Portainer hostname
> > wrong.mydomain.test
> Portainer hostname [Enter for
> wrong.mydomain.test]
> > admin.mydomain.test
> Certificate contact email
> > ops@mydomain.test
>
> Which devices can reach sign-in and the API?
> No verified device names available. Check
> your browser device's Tailscale IPv4 before
> entering it.
> For a restricted TCP forward, type loopback.
> Browser devices
> > 100.64.0.2
> Local backups and Server upgrades need the
> Portainer API.
>
> Press Enter to keep local access to status
> only.
> Let local processes reach sign-in and the
> API? [y/N] >
>
> Limit the Cloudflare token to your zone with
> Zone Read and DNS Edit.
> Cloudflare token or protected file path
> (hidden)
> >
>
> cedar: Server settings
> Certificate contact: ops@mydomain.test
> https://admin.mydomain.test
> Sign-in and API access by IP (fixed list)
> Manual 100.64.0.2
> Revoke IP access before replacing devices.
> This host has status access only.
> GET /api/status needs no sign-in.
> Administration requires authentication.
> Cloudflare permissions are still unchecked.
> Type peers for Agents that need only status.
>
> To edit, type hostname, email, access,
> token, backups.
> Type details for file paths and permissions.
>
> Saving starts no services. Enter cancels.
> Save private settings on cedar? [y/N]
> > y
> Private settings saved. Services have not
> started.
>
> cedar: Review installation
> Install the systemd Docker socket filter.
> Traefik uses 100.64.0.1 and loopback, with
> Cloudflare for HTTPS.
> Create a private network and credentials.
> Portainer will control Docker here.
> https://admin.mydomain.test
> Sign-in and API access by IP (fixed list)
> Manual 100.64.0.2
> Revoke IP access before replacing devices.
> This host has status access only.
> GET /api/status needs no sign-in.
> Administration requires authentication.
> Unchanged: existing apps, volumes,
> schedules, Tailscale policy and forwarding.
> No automatic cleanup. Inspect partial work.
>
> Type details for the full review.
> After yes, set a temporary admin password.
> Enter keeps the settings for later.
> Install Portainer and Traefik on
> cedar now? [y/N]
> > details
> cedar: Review setup for Portainer
> Server and Traefik
> Services have not started.
>
> Changes
> Install the systemd Docker socket filter.
> Traefik uses 100.64.0.1 and loopback, with
> Cloudflare for HTTPS.
> Create a private network and credentials.
> Portainer will control Docker here.
> https://admin.mydomain.test
> Sign-in and API access by IP (fixed list)
> Manual 100.64.0.2
> Revoke IP access before replacing devices.
> This host has status access only.
> GET /api/status
> needs no sign-in.
> Administration requires authentication.
>
> Preserved
> existing apps
> volumes
> schedules
> Tailscale policy and forwarding
> Downtime: None expected for new resources
>
> Recovery
> No automatic cleanup. Inspect partial work.
>
> Verification
> Confirm Docker negotiation through the
> filtered Unix socket
> Confirm Traefik HTTPS listener and private
> ping endpoint
> Check
> GET /api/status
> over HTTPS on admin.mydomain.test from this
> host without credentials. Test other devices
> separately.
>
> Single-use plan ID
> <digest-or-id>
>
> After yes, set a temporary admin password.
> Enter keeps the settings for later.
> Install Portainer and Traefik on
> cedar now? [y/N]
> >
> Settings saved on cedar. No services
> started.
> To continue setup on this host
> /usr/local/bin/stacksmith setup
> ```

Standard error

> ```text
> Warning: Check DNS. wrong.mydomain.test must
> resolve to 100.64.0.1 only.
> Correct the name or press Enter to retry.
> ```

</details>

<details>
<summary>Check file permissions and edit one answer · 44 columns · exit 0</summary>

Standard output

> ```text
> b goes back. q quits.
> Use an A record or CNAME that resolves to
> 100.64.0.1. Choose DNS only in Cloudflare.
> Portainer hostname
> > https://admin.mydomain.test
> Portainer hostname
> > admin.mydomain.test
> Certificate contact email
> > typo
> Certificate contact email
> > admin@mydomain.test
>
> Which devices can reach sign-in and the API?
> No verified device names available. Check
> your browser device's Tailscale IPv4 before
> entering it.
> For a restricted TCP forward, type loopback.
> Browser devices
> > 100.64.0.1
> Browser devices
> > 100.64.0.0/10
> Browser devices
> >
> Browser devices
> > 0.0.0.0
> Browser devices
> > 100.64.0.2, 100.64.0.3
> Local backups and Server upgrades need the
> Portainer API.
>
> Press Enter to keep local access to status
> only.
> Let local processes reach sign-in and the
> API? [y/N] > n
>
> Limit the Cloudflare token to your zone with
> Zone Read and DNS Edit.
> Cloudflare token or protected file path
> (hidden)
> >
> Cloudflare token or protected file path
> (hidden)
> >
>
> cedar: Server settings
> Certificate contact: admin@mydomain.test
> https://admin.mydomain.test
> Sign-in and API access by IP (fixed list)
> Manual 100.64.0.2
> Manual 100.64.0.3
> Revoke IP access before replacing devices.
> This host has status access only.
> GET /api/status needs no sign-in.
> Administration requires authentication.
> Cloudflare permissions are still unchecked.
> Type peers for Agents that need only status.
>
> To edit, type hostname, email, access,
> token, backups.
> Type details for file paths and permissions.
>
> Saving starts no services. Enter cancels.
> Save private settings on cedar? [y/N]
> > details
> Create (root, 0700)
> /etc/stacksmith
> Create (root, 0600)
> /etc/stacksmith/bootstrap.yml
> Create (root, 0600)
> /etc/stacksmith/cloudflare-token
>
> Saving starts no services. Enter cancels.
> Save private settings on cedar? [y/N]
> > peers
> Each joining Agent needs GET /api/status.
> This grants no sign-in access. Enter
> Tailscale IPv4 addresses separated by
> commas, or none.
> Status-only peers [Enter for none]
> > 100.64.0.3
> Status-only peers [Enter for none]
> >
>
> cedar: Server settings
> Certificate contact: admin@mydomain.test
> https://admin.mydomain.test
> Sign-in and API access by IP (fixed list)
> Manual 100.64.0.2
> Manual 100.64.0.3
> Revoke IP access before replacing devices.
> This host has status access only.
> GET /api/status needs no sign-in.
> Administration requires authentication.
> Cloudflare permissions are still unchecked.
> Type peers for Agents that need only status.
>
> To edit, type hostname, email, access,
> token, backups.
> Type details for file paths and permissions.
>
> Saving starts no services. Enter cancels.
> Save private settings on cedar? [y/N]
> > typo
> y
> Save private settings on cedar? [y/N]
> > email
> Certificate contact email [Enter for
> admin@mydomain.test]
> > ops@mydomain.test
>
> cedar: Server settings
> Certificate contact: ops@mydomain.test
> https://admin.mydomain.test
> Sign-in and API access by IP (fixed list)
> Manual 100.64.0.2
> Manual 100.64.0.3
> Revoke IP access before replacing devices.
> This host has status access only.
> GET /api/status needs no sign-in.
> Administration requires authentication.
> Cloudflare permissions are still unchecked.
> Type peers for Agents that need only status.
>
> To edit, type hostname, email, access,
> token, backups.
> Type details for file paths and permissions.
>
> Saving starts no services. Enter cancels.
> Save private settings on cedar? [y/N]
> > y
> Private settings saved. Services have not
> started.
>
> cedar: Review installation
> Install the systemd Docker socket filter.
> Traefik uses 100.64.0.1 and loopback, with
> Cloudflare for HTTPS.
> Create a private network and credentials.
> Portainer will control Docker here.
> https://admin.mydomain.test
> Sign-in and API access by IP (fixed list)
> Manual 100.64.0.2
> Manual 100.64.0.3
> Revoke IP access before replacing devices.
> This host has status access only.
> GET /api/status needs no sign-in.
> Administration requires authentication.
> Unchanged: existing apps, volumes,
> schedules, Tailscale policy and forwarding.
> No automatic cleanup. Inspect partial work.
>
> Type details for the full review.
> After yes, set a temporary admin password.
> Enter keeps the settings for later.
> Install Portainer and Traefik on
> cedar now? [y/N]
> > details
> cedar: Review setup for Portainer
> Server and Traefik
> Services have not started.
>
> Changes
> Install the systemd Docker socket filter.
> Traefik uses 100.64.0.1 and loopback, with
> Cloudflare for HTTPS.
> Create a private network and credentials.
> Portainer will control Docker here.
> https://admin.mydomain.test
> Sign-in and API access by IP (fixed list)
> Manual 100.64.0.2
> Manual 100.64.0.3
> Revoke IP access before replacing devices.
> This host has status access only.
> GET /api/status
> needs no sign-in.
> Administration requires authentication.
>
> Preserved
> existing apps
> volumes
> schedules
> Tailscale policy and forwarding
> Downtime: None expected for new resources
>
> Recovery
> No automatic cleanup. Inspect partial work.
>
> Verification
> Confirm Docker negotiation through the
> filtered Unix socket
> Confirm Traefik HTTPS listener and private
> ping endpoint
> Check
> GET /api/status
> over HTTPS on admin.mydomain.test from this
> host without credentials. Test other devices
> separately.
>
> Single-use plan ID
> <digest-or-id>
>
> After yes, set a temporary admin password.
> Enter keeps the settings for later.
> Install Portainer and Traefik on
> cedar now? [y/N]
> >
> Settings saved on cedar. No services
> started.
> To continue setup on this host
> /usr/local/bin/stacksmith setup
> ```

Standard error

> ```text
> Warning: Use the full lowercase name without
> https://, a path or a port.
> Warning: Use an email address at your real
> domain.
> Warning: Choose a different device. Local
> backups have a separate choice.
> Warning: Enter the device's Tailscale IPv4.
> No verified names are available.
> Warning: Enter the device's Tailscale IPv4.
> No verified names are available.
> Warning: Enter an individual Tailscale IPv4.
> Warning: Use a dedicated token of 32 to 256
> letters, digits, underscores or hyphens.
> Warning: Use distinct individual Tailscale
> IPv4 addresses for administrators and status
> peers.
> Warning: Type y, a listed field name,
> details or Enter to cancel.
> ```

</details>

<details>
<summary>Return to a saved Server setup, request details and defer · 44 columns · exit 0</summary>

Standard output

> ```text
> Server setup saved on cedar: 1 Jan
> 2026 00:00:00 UTC
> Installation hasn't started.
>
> cedar: Review installation
> Install the systemd Docker socket filter.
> Traefik uses 100.64.0.1 and loopback, with
> Cloudflare for HTTPS.
> Create a private network and credentials.
> Portainer will control Docker here.
> https://admin.mydomain.test
> Sign-in and API access by IP (fixed list)
> Manual 100.64.0.2
> Revoke IP access before replacing devices.
> This host has status access only.
> GET /api/status needs no sign-in.
> Administration requires authentication.
> Unchanged: existing apps, volumes,
> schedules, Tailscale policy and forwarding.
> No automatic cleanup. Inspect partial work.
>
> Type details for the full review.
> After yes, set a temporary admin password.
> Enter keeps the settings for later.
> Install Portainer and Traefik on
> cedar now? [y/N]
> > details
> cedar: Review setup for Portainer
> Server and Traefik
> Services have not started.
>
> Changes
> Install the systemd Docker socket filter.
> Traefik uses 100.64.0.1 and loopback, with
> Cloudflare for HTTPS.
> Create a private network and credentials.
> Portainer will control Docker here.
> https://admin.mydomain.test
> Sign-in and API access by IP (fixed list)
> Manual 100.64.0.2
> Revoke IP access before replacing devices.
> This host has status access only.
> GET /api/status
> needs no sign-in.
> Administration requires authentication.
>
> Preserved
> existing apps
> volumes
> schedules
> Tailscale policy and forwarding
> Downtime: None expected for new resources
>
> Recovery
> No automatic cleanup. Inspect partial work.
>
> Verification
> Confirm Docker negotiation through the
> filtered Unix socket
> Confirm Traefik HTTPS listener and private
> ping endpoint
> Check
> GET /api/status
> over HTTPS on admin.mydomain.test from this
> host without credentials. Test other devices
> separately.
>
> Single-use plan ID
> <digest-or-id>
>
> After yes, set a temporary admin password.
> Enter keeps the settings for later.
> Install Portainer and Traefik on
> cedar now? [y/N]
> >
> Settings saved on cedar. No services
> started.
> To continue setup on this host
> /usr/local/bin/stacksmith setup
> ```

Standard error

> ```text
> Checking saved work and local services.
> Rechecking setup for Portainer Server and
> Traefik...
> ```

</details>

## Workstation and fleet

These examples use the [terminal job](https://github.com/j2-ms/stacksmith/actions/runs/53214143330/job/164789584742) on x86-64.
The first corrects a bad number without losing the selected source.
The comparison uses the workstation test entry point on Linux. The final
`PASS` in that example comes from the Go test harness. The fleet preview
loses contact partway through `plan adopt --component maintenance --fleet`.

<details>
<summary>Select between two catalogue sources · 44 columns · exit 0</summary>

Standard output

> ```text
> 2 apps
> 1 demo (private)
> /tmp/lab/A
> 2 demo (private)
> /tmp/lab/O'Neil & Co
> App number or search term. Enter finishes.
> > 9
> Same list. App number or search term. *
> reloads all. Enter finishes.
> > 2
> 2 demo (private)
> No managed files declared.
> Source and Compose file
> /tmp/lab/O'Neil & Co
> demo/docker-compose.yml
> Supply privately in Portainer: SECOND_USER
> Deployment and runtime health unchecked.
> Same list. App number or search term. *
> reloads all. Enter finishes.
> >
> ```

Standard error

> ```text
> Warning: Choose a listed number or search
> again.
> ```

</details>

<details>
<summary>Compare a selected app with Linux · 44 columns · exit 0</summary>

Standard output

> ```text
> 2 apps
> 1 notes - Demo (private)
> 2 queue - Demo (private)
> App number or search term. Enter finishes.
> > 1
> 1 notes - Demo (private)
> Keep existing credentials and volumes.
> For earlier work on the original Linux host
> stacksmith resume
> To inspect a record, type view NUMBER.
> Catalogue only. Host files, deployment and
> runtime health unchecked.
> Source and Compose file
> /tmp/lab
> notes/docker-compose.yml
> Needs database
> Supply privately in Portainer: NOTES_USER
> Stacksmith generates: DB_PASSWORD
> Same list. ? for file comparison and Linux
> checks. * reloads all. Enter finishes.
> > 2
> 2 queue - Demo (private)
> Keep existing credentials and volumes.
> For earlier work on the original Linux host
> stacksmith resume
> To inspect a record, type view NUMBER.
> Catalogue only. Host files, deployment and
> runtime health unchecked.
> Source and Compose file
> /tmp/lab
> queue/docker-compose.yml
> Needs database
> Supply privately in Portainer: QUEUE_USER
> Stacksmith generates: DB_PASSWORD
> Same list. ? for file comparison and Linux
> checks. * reloads all. Enter finishes.
> > ?
> App file fingerprint for queue
> <digest-or-id>
>
> On the Linux Docker host
> Compare inputs and fingerprint in the same
> reviewed checkout. Stop if they differ.
> stacksmith secrets list queue --verbose
> Check existing files
> sudo stacksmith verify queue
> Missing files can mean another deployment.
> Preview files for a new app
> sudo stacksmith prepare queue --plan
> Same list. App number or search term. *
> reloads all. Enter finishes.
> >
> PASS
> ```

</details>

<details>
<summary>Mixed fleet health, including an unreachable host · 44 columns · exit 1</summary>

Standard output

> ```text
> Fleet: all 4 hosts
> Inventory: /tmp/lab/operators private.yml
> Requests: 1 failed, 3 partial, 0 succeeded
> Needs attention: urgent
>
> Warning: lost: Failed
> Could not confirm the SSH response. Check
> access and the installed CLI on this host.
>
> urgent: Health and access
> 3 failed, 1 unverified, 2 passed
>
> × Failed      Public Agent access
>   Check Tailscale Funnel on port 9001 now.
>   Restrict Agent access to the private
>   network.
>
> × Failed      Container health: web
>   Container is unhealthy. Check logs.
>
> × Failed      Container health: api
> ! Unverified  Maintenance journal
>   An update may be unfinished. Have an
>   administrator check the journal before
>   upgrading.
>
> ✓ Passed      Docker inventory
> ✓ Passed      Tailscale connection
>
> empty: Health and access
> 1 unverified
>
> ! Unverified
>   Authenticated Agent connection: worker
>   Verify access through Portainer.
> Warning: No Docker inventory evidence was
> reported. Check status on empty.
>
> compute: Health and access
> 1 unverified, 2 passed
>
> ! Unverified  Maintenance journal
>   An update may be unfinished. Have an
>   administrator check the journal before
>   upgrading.
>
> ✓ Passed      Docker inventory
> ✓ Passed      Tailscale connection
> Check browser sign-in and any authenticated
> Agent connection separately in Portainer.
> For details on one host, replace --fleet
> with --host NAME --verbose. This opens a new
> SSH connection.
> ```

</details>

<details>
<summary>Mixed fleet health --verbose · 44 columns · exit 1</summary>

Standard output

> ```text
> Fleet: all 4 hosts
> Inventory: /tmp/lab/operators private.yml
> Requests: 1 failed, 3 partial, 0 succeeded
> Needs attention: urgent
>
> Warning: lost: Failed
> Could not confirm the SSH response. Check
> access and the installed CLI on this host.
>
> urgent: Health and access
> 3 failed, 1 unverified, 2 passed
>
> Failed Public Agent access
> Check ID: network.agent.funnel (critical)
> Check Tailscale Funnel on port 9001 now.
> Restrict Agent access to the private
> network.
>
> Failed Container health: web
> Check ID: container.health
> Container is unhealthy. Check logs.
> Failed Container health: api
> Check ID: container.health
>
> Unverified Maintenance journal
> Check ID: maintenance.journal-unreadable
> An update may be unfinished. Have an
> administrator check the journal before
> upgrading.
>
> Passed Docker inventory
> Check ID: inventory.docker (info)
>
> Passed Tailscale connection
> Check ID: tailscale.connected (info)
> Connected.
>
> empty: Health and access
> 1 unverified
>
> Unverified Authenticated Agent connection:
> worker
> Check ID: agent.management-connectivity
> Verify access through Portainer.
> Warning: No Docker inventory evidence was
> reported. Check status on empty.
>
> compute: Health and access
> 1 unverified, 2 passed
>
> Unverified Maintenance journal
> Check ID: maintenance.journal-unreadable
> An update may be unfinished. Have an
> administrator check the journal before
> upgrading.
>
> Passed Docker inventory
> Check ID: inventory.docker (info)
>
> Passed Tailscale connection
> Check ID: tailscale.connected (info)
> Connected.
> Check browser sign-in and any authenticated
> Agent connection separately in Portainer.
> To recheck one host over SSH, replace
> --fleet with --host NAME.
> ```

Standard error

> ```text
> Inventory /tmp/lab/operators
> private.yml for all 4 hosts...
> Running doctor over SSH on compute...
> Running doctor over SSH on empty...
> Running doctor over SSH on lost...
> Running doctor over SSH on urgent...
> ```

</details>

<details>
<summary>Interrupted fleet preview · 44 columns · exit 1</summary>

Standard error

> ```text
> Preview interrupted. No changes requested.
> Review saved: compute
> Warning: Review unconfirmed: lost
> Not contacted: tail
> Check saved work on each contacted host
> before starting over
> sudo stacksmith work --verbose
> ```

</details>
