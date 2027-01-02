# Complete CLI sessions

[Coverage and trials](cli-audit.md) · [Update](#updating-stacksmith) · [Interruption](#interruption-and-restore) · [Removal](#permanent-removal)

[Setup](#installation-and-return) · [Blocked setup](#blocked-setup-and-retry) · [Docker](#missing-docker-access) · [Apps](#app-checks-and-later-updates) · [Fleet](#workstation-and-fleet) · [Services](#existing-services-and-prerequisites) · [Backup](#backup-and-staging) · [Rollout](#agent-rollout-after-a-lost-reply)

These are complete command captures for [#92](https://github.com/j2-ms/stacksmith/issues/92).
The [ARM64](https://github.com/j2-ms/stacksmith/actions/runs/53245022063/job/164888904913) and [x86-64](https://github.com/j2-ms/stacksmith/actions/runs/53245022063/job/164888904691) jobs
exercise the installed Linux CLI in fresh disposable containers. The
[terminal job](https://github.com/j2-ms/stacksmith/actions/runs/53245022063/job/164888904987) also exercises the workstation interface
and synthetic SSH peers. Search the job logs for `Stacksmith session`
for more runs, including the separate streams and escape sequences.
Use [check-sessions.py](../tests/check-sessions.py) with `--index` on a
saved job log to find both modes by task and source line.

The examples below use ARM64 except where noted. A test version like
v1.2.4 is a build from [this change](https://github.com/j2-ms/stacksmith/commit/e5d0dd6401ccf067e9f81016baaed9b428070c7b).
The v0.7.0 to v0.7.1 comparison uses the original sources and release
digests on both sides. The earlier removal uses the same published
v0.7.1 build. Network-disabled fixtures substitute GitHub and
Cosign responses, Docker, restic and service probes. These runs test the installed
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
| [Blocked `setup --verbose`](#blocked-setup-and-retry), 44 columns | 69 | 49 | Find what’s using port 8082 and recheck Docker and Tailscale |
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

<details>
<summary>Decline access for a candidate preview · 44 columns · exit 1</summary>

Standard output

> ```text
> I need sudo on cedar to verify
> candidate v1.2.4 and the way back to stable.
> ```

Standard error

> ```text
> Warning: Could not confirm the preview. No
> change started. If sudo refused, ask an
> administrator.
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
> Saved the review. No change started.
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
<summary>Missing tool, accept --verbose · 80 columns · exit 0</summary>

Standard output

> ```text
> cedar: Stacksmith v1.2.3 to v1.2.4
> Also install stacksmith-recover for offline checks and rollback. Keeps the
> previous CLI.
> Services stay up. Settings and data stay in place.
> After a disconnect
> sudo stacksmith-recover
> Signed release verified for the installed platform.
> /usr/local/bin/stacksmith
> Published commit
> <commit>
>
> Type details for the full review.
> Press Enter to decide later.
> Update Stacksmith to v1.2.4 on cedar? [y/N]
> > y
>
> Stacksmith v1.2.4 installed. Offline recovery ready.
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
> Saved the review. No change started.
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
<summary>Earlier trusted tool, accept --verbose · 80 columns · exit 0</summary>

Standard output

> ```text
> cedar: Stacksmith v1.2.3 to v1.2.4
> Earlier reviews for v1.2.4 will no longer apply.
> Also replace stacksmith-recover. Keeps both previous versions and can still
> check earlier updates.
> Services stay up. Settings and data stay in place.
> After a disconnect
> sudo stacksmith-recover
> Signed release verified for the installed platform.
> /usr/local/bin/stacksmith
> Published commit
> <commit>
>
> Type details for the full review.
> Press Enter to decide later.
> Update Stacksmith to v1.2.4 on cedar? [y/N]
> > yes
>
> Stacksmith v1.2.4 installed. Offline recovery ready.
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
> Saved the review. No change started.
> stacksmith resume
> ```

</details>

<details>
<summary>Unrecognized recovery tool · 44 columns · exit 1</summary>

Standard error

> ```text
> Cannot confirm offline recovery. Have the
> administrator check
> /usr/local/bin/stacksmith-recover
> before updating.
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
> Saved the review. No change started.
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
> Before approval, save the review with this ID privately off this host
> sudo stacksmith-recover export
> After a disconnect
> sudo stacksmith-recover
> Review this update before 2027-01-02T04:13:28.479680893Z
> stacksmith resume
> ```

</details>

<details>
<summary>Prepare a candidate from v0.6.0 · 44 columns · exit 0</summary>

Standard output

> ```text
> cedar  Stacksmith v0.6.0
> Candidate v1.2.4
> Save a recovery copy and check for a signed update?
> Services keep running. Installing the update needs separate approval.
> Type prepare to continue. Enter cancels.
> > prepare
> Checking release signatures...
> Recovery ready. No update started.
> cedar  Stacksmith v0.6.0 to v1.2.4
> <digest-or-id>
> Before approval, save the review with this ID privately off this host
> sudo stacksmith-recover export
> After a disconnect
> sudo stacksmith-recover
> Review this update before 2027-01-02T04:13:26.056994887Z
> stacksmith resume
> ```

</details>

<details>
<summary>Prepare a pinned release from v0.5.0 · 44 columns · exit 0</summary>

Standard output

> ```text
> cedar  Stacksmith v0.5.0
> Version v1.2.3
> Source commit
> <commit>
> Save a recovery copy and check for a signed update?
> Services keep running. Installing the update needs separate approval.
> Type prepare to continue. Enter cancels.
> > prepare
> Checking release signatures...
> Recovery ready. No update started.
> cedar  Stacksmith v0.5.0 to v1.2.3
> <digest-or-id>
> Before approval, save the review with this ID privately off this host
> sudo stacksmith-recover export
> After a disconnect
> sudo stacksmith-recover
> Review this update before 2027-01-02T04:13:27.310511589Z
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
> The update record confirms the CLI directory was saved to disk.
> No later operation recorded.
> Metadata unchanged for the settings checked. Contents and data unchecked.
> Signatures unavailable. CLI startup and service health unchecked.
>
> Export the automatically saved reviews in a private terminal
> sudo stacksmith-recover export
> Match "host" and the full "id" above for the "previous" path and "before" hash.
> Installed file is not executable. Ask the administrator to check permissions.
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
> The update record confirms the CLI directory was saved to disk.
> No later operation recorded.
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
> The update record confirms the CLI directory was saved to disk.
> No later operation recorded.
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
> /usr/local/bin/stacksmith status
> ```

</details>

<details>
<summary>Receipt disappears during a restore decision · 44 columns · exit 2</summary>

Standard output

> ```text
> cedar  Stacksmith v1.2.3 to v1.2.4
> <digest-or-id>
> Installed file matches v1.2.4. Recovery copy matches v1.2.3.
> The update record confirms the CLI directory was saved to disk.
> No later operation recorded.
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
> The update record confirms the CLI directory was saved to disk.
> No later operation recorded.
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

<details>
<summary>Read an individual record after a later update · pipe · exit 0</summary>

Standard output

> ```text
> cedar  Stacksmith v0.6.0 to v1.2.4
> <digest-or-id>
> Update record: applied
> Recovery copy matches v0.6.0
> /usr/local/bin/stacksmith.previous-<digest-or-id>
> History only. Installed CLI, settings and signatures unchecked.
> Later operations recorded: yes
> History cannot restore or repeat an update.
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
>
> CLI to remove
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
> stacksmith-filter.socket present.
> Hand off its consumers and retire the unit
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
> Saved the review. No change started.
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
> Saved the review. No change started.
> stacksmith resume
> ```

</details>

<details>
<summary>Resume and approve CLI removal · 80 columns · exit 0</summary>

Standard output

> ```text
> cedar: Saved work
>
> Ready to review
> Saved 2 Jan 2027 UTC
> 1. 03:58: Stacksmith removal
> Enter a record number to continue, or view NUMBER for details. Enter stops.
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

Each erasure preview also writes a private inventory, including
machine previews. Discard does not delete it. A separate [set of
runs](../tests/uninstall.py) checks the available scopes when a scheduled
caller blocks CLI removal, service removal or both. Enter cancels. None
of the menus authorizes removal.

<details>
<summary>Find the inventory after discarding an erasure preview · pipe · exit 0</summary>

Standard output

> ```text
> cedar: Saved record (read only)
> discarded: Permanent removal
> Saved 2027-01-02T04:02:07.982Z
> Nothing started from this review. Settings were kept.
> Check for the retained private inventory
> /root/stacksmith-removal-<prefix>/review.json
> Add --verbose for the original review.
> ```

</details>

<details>
<summary>Only services available for review · 44 columns · exit 0</summary>

Standard output

> ```text
> cedar: CLI removal is blocked
> A local cron job references Stacksmith. Hand
> it off before removal.
>
> Stop and remove managed services and
> schedules. Keep the CLI.
> Settings, credentials, volumes, backups and
> history stay here.
> Type services to review. Enter cancels.
> > all
> >
> ```

Standard error

> ```text
> Warning: Type services to review. Enter
> cancels.
> ```

</details>

<details>
<summary>Only the CLI available for review · 44 columns · exit 0</summary>

Standard output

> ```text
> cedar: Service removal is blocked
> A local cron job references Stacksmith. Hand
> it off before removal.
>
> Remove just the command. Keep services
> running.
> Settings, credentials, volumes, backups and
> history stay here.
> Type cli to review. Enter cancels.
> > all
> >
> ```

Standard error

> ```text
> Warning: Type cli to review. Enter cancels.
> ```

</details>

<details>
<summary>Both scopes blocked · 44 columns · exit 1</summary>

Standard error

> ```text
> Removal blocked on cedar
> A local cron job references Stacksmith. Hand
> it off before removal.
> ```

</details>

The next two runs select the remaining scope. With neither dependency
present, `all` is available as well. Enter at the review saves that
choice without stopping a service or changing the journal. The last
example reviews [interrupted work](uninstall.md) with `--reconciled`.

<details>
<summary>Select services and defer · 44 columns · exit 0</summary>

Standard output

> ```text
> cedar: CLI removal is blocked
> A local cron job references Stacksmith. Hand
> it off before removal.
>
> Stop and remove managed services and
> schedules. Keep the CLI.
> Settings, credentials, volumes, backups and
> history stay here.
> Type services to review. Enter cancels.
> > services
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
> >
> Saved the review. No change started.
> stacksmith resume
> ```

</details>

<details>
<summary>Select cli and defer · 44 columns · exit 0</summary>

Standard output

> ```text
> cedar: Service removal is blocked
> A local cron job references Stacksmith. Hand
> it off before removal.
>
> Remove just the command. Keep services
> running.
> Settings, credentials, volumes, backups and
> history stay here.
> Type cli to review. Enter cancels.
> > cli
> cedar: Review Stacksmith removal
> Remove only this CLI path
> /usr/local/bin/stacksmith
> Hand off SSH and fleet callers, external
> jobs and custom services first.
> Services keep running. Settings,
> credentials, volumes and history stay here.
> Reinstall a compatible signed CLI to use the
> saved work again.
>
> After a disconnect, check removal in the
> private journal
> /var/lib/stacksmith/operations.jsonl
>
> Type details for the full review.
> Press Enter to decide later.
> Remove the Stacksmith CLI from cedar?
> Type remove to continue.
> >
> Saved the review. No change started.
> stacksmith resume
> ```

</details>

<details>
<summary>Select all and defer · 44 columns · exit 0</summary>

Standard output

> ```text
> What do you want to review on cedar?
>   cli
>     Remove just the command. Keep services
>     running.
>   services
>     Stop and remove managed services and
>     schedules. Keep the CLI.
>   all
>     Remove those services, schedules and the
>     CLI.
> All choices keep settings, credentials,
> volumes, backups and history.
> For an erasure preview, cancel here and run
> stacksmith uninstall all --purge --plan
> Type a choice. Enter cancels.
> > all
> cedar: Review CLI and managed service
> removal
>
> Stops and removes
> Portainer Agent, private network, Stacksmith
> CLI.
>
> Keeps
> settings, credentials, volumes and history,
> other apps, Docker images, independent
> backups, DNS and external registrations.
>
> Hand off first
> SSH and fleet callers, external jobs, Agent
> registration and shared access with the
> Portainer administrator.
>
> After a disconnect, check removal in the
> private journal
> /var/lib/stacksmith/operations.jsonl
>
> Type details for the full review.
> Press Enter to decide later.
> Retire the reviewed services and remove the
> CLI from cedar?
> Type remove all to continue.
> >
> Saved the review. No change started.
> stacksmith resume
> ```

</details>

<details>
<summary>Reconcile one interruption, inspect details and defer · 44 columns · exit 0</summary>

Standard output

> ```text
> cedar: Review Stacksmith removal
> Remove only this CLI path
> /usr/local/bin/stacksmith
> Hand off SSH and fleet callers, external
> jobs and custom services first.
> Services keep running. Settings,
> credentials, volumes and history stay here.
> Reinstall a compatible signed CLI to use the
> saved work again.
>
> Check first
> Confirm the outcome of each interruption
> independently. Removal leaves the journal
> unconfirmed.
> Interrupted uninstall cli on cedar at
> 2027-01-02T03:58:29Z
> <digest-or-id>
>
> After a disconnect, check removal in the
> private journal
> /var/lib/stacksmith/operations.jsonl
>
> Type details for the full review.
> Press Enter to decide later.
> Remove the Stacksmith CLI from cedar?
> Type remove to continue.
> > details
> cedar: Review Stacksmith removal
>
> Changes
> Remove only this CLI path
> /usr/local/bin/stacksmith
> Installed SHA-256
> <digest-or-id>
>
> Preserved
> Workloads, timers, configuration,
> credentials, volumes, backups, plans,
> journals and other files
> Downtime: No services stopped. Local and SSH
> calls to this path will stop working.
>
> Recovery
> Reinstall a compatible signed CLI against
> the retained private state. No service
> teardown or data deletion.
>
> Verification
> Checked the installed executable,
> outstanding work, filter and observer
> dependencies
> Before approval confirm fleet callers,
> external jobs and custom services have been
> handed off
> Check that the path is absent and review any
> other copies on PATH
> Approval confirms independent reconciliation
> for this removal only. Earlier outcomes
> remain unconfirmed in the journal.
> Interrupted uninstall cli on cedar at
> 2027-01-02T03:58:29Z
> <digest-or-id>
>
> Press Enter to decide later.
> Remove the Stacksmith CLI from cedar?
> Type remove to continue.
> >
> Saved the review. No change started.
> Review the interruptions with the owner. Do
> not apply their IDs.
> Only after confirming the handoff, this
> starts removal without another question
> sudo stacksmith apply --plan <digest-or-id>
> Use the new ID above with work ID to inspect
> it or work discard ID to abandon it.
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
> Offline recovery tool verified
> /usr/local/bin/stacksmith-recover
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
> The installer keeps the earlier copy. The new tool can check past updates.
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
> Cancelled. Recovery tool unchanged.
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
> The installer keeps the earlier copy. The new tool can check past updates.
> Type details for paths and checks.
> Replace the recovery tool and continue installation?
> Type replace to continue. Enter cancels.
> > replace
> Offline recovery tool verified
> /usr/local/bin/stacksmith-recover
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
> Use the Server's full lowercase DNS name.
> Omit https:// and the port. You'll decide
> when to contact it.
> Portainer hostname
> > remote.mydomain.test
> Ask for status access only. Verify that
> remote.mydomain.test allows GET /api/status
> over HTTPS from 100.64.0.1.
> Check the private route now. Only this
> Server should reach the Agent on TCP 9001.
> Get AGENT_SECRET privately from that
> Server's administrator.
> Shared Agent secret or protected file path
> (hidden)
> >
>
> cedar: Agent settings
> Portainer Server: remote.mydomain.test
> Saving keeps the secret local. No Server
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
> Review Agent access
> The Agent would let this Server administer
> Docker on cedar.
> Check HTTPS without credentials and save a
> review. Installation needs separate
> approval. No forwarding changes.
>
> Press Enter to skip Server contact.
> Check remote.mydomain.test? [y/N] >
>
> No Server contacted. No Agent installed.
>
> To review Agent access later
> /usr/local/bin/stacksmith join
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
> No verified names. Enter each device's
> Tailscale IPv4, separated by commas.
> Verify manual IPs yourself. Stacksmith
> cannot identify those devices.
> For a restricted TCP forward, type loopback.
> Browser devices
> > 100.64.0.2
> Local backups and Server upgrades need the
> Portainer API.
>
> Press Enter to limit local access to status.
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
> Cloudflare token permissions are unchecked.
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
> Enter keeps the review for later.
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
> GET /api/status needs no sign-in.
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
> Check GET /api/status over HTTPS on
> admin.mydomain.test from this host without
> credentials. Test other devices separately.
>
> Single-use plan ID
> <digest-or-id>
>
> After yes, set a temporary admin password.
> Enter keeps the review for later.
> Install Portainer and Traefik on
> cedar now? [y/N]
> >
> Kept the review on cedar. No services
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
> No verified names. Enter each device's
> Tailscale IPv4, separated by commas.
> Verify manual IPs yourself. Stacksmith
> cannot identify those devices.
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
> Press Enter to limit local access to status.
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
> Cloudflare token permissions are unchecked.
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
> Cloudflare token permissions are unchecked.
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
> Cloudflare token permissions are unchecked.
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
> Enter keeps the review for later.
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
> GET /api/status needs no sign-in.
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
> Check GET /api/status over HTTPS on
> admin.mydomain.test from this host without
> credentials. Test other devices separately.
>
> Single-use plan ID
> <digest-or-id>
>
> After yes, set a temporary admin password.
> Enter keeps the review for later.
> Install Portainer and Traefik on
> cedar now? [y/N]
> >
> Kept the review on cedar. No services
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
> Warning: Enter the device's Tailscale IPv4
> without a network prefix.
> Warning: Enter the device's Tailscale IPv4.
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
> Enter keeps the review for later.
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
> GET /api/status needs no sign-in.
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
> Check GET /api/status over HTTPS on
> admin.mydomain.test from this host without
> credentials. Test other devices separately.
>
> Single-use plan ID
> <digest-or-id>
>
> After yes, set a temporary admin password.
> Enter keeps the review for later.
> Install Portainer and Traefik on
> cedar now? [y/N]
> >
> Kept the review on cedar. No services
> started.
> To continue setup on this host
> /usr/local/bin/stacksmith setup
> ```

Standard error

> ```text
> Rechecking setup for Portainer Server and
> Traefik...
> ```

</details>

An expired review can lead back to its settings. Selecting it gives
the command to make a new review. With two current files the operator
can inspect one in full and choose the other for a fresh check.

<details>
<summary>Select an expired Combined setup with a custom file, verbose · 20 columns · exit 0</summary>

Standard output

> ```text
> Earlier setup
> choices on
> cedar
> No services started.
> Select a file to see
> its review command.
> 1. setup for
> Portainer Server,
> Agent and Traefik
> Private bootstrap
> settings
> /run/fixture/selected settings.yml
>
> Choose a number or
> type default for the
> usual settings.
> Enter stops.
> > 1
> cedar: Saved
> record (read only)
> expired: setup for
> Portainer Server,
> Agent and Traefik
> Private bootstrap
> settings
> /run/fixture/selected settings.yml
> Saved
> 2026-01-01T00:00:00Z
> No services started
> from this review.
> Check the original
> settings before
> continuing.
> sudo stacksmith init combined --config '/run/fixture/selected settings.yml' --plan
> ```

</details>

<details>
<summary>Inspect one set of Server settings, recheck another and defer · 44 columns · exit 0</summary>

Standard output

> ```text
> cedar: Saved work
>
> Ready to review
> Saved 1 Jan 2026 UTC
> 1. 00:00:11: Server setup
> Private bootstrap settings
> /run/fixture/south settings.yml
> 2. 00:00:10: Server setup
> Private bootstrap settings
> /run/fixture/north settings.yml
> Enter a record number to continue, or view
> NUMBER for details. Enter stops.
> > view 1
> cedar: Saved record (read only)
> unused: setup for Portainer Server and
> Traefik
> <digest-or-id>
> Saved 2026-01-01T00:00:11Z
> Apply rechecks the host, executable and
> inputs. If any have changed, review a fresh
> plan.
>
> Original plan
> Private bootstrap settings
> /run/fixture/south settings.yml
>
> Changes
> Install the systemd Docker socket filter.
> Traefik uses 100.64.0.1 and loopback, with
> Cloudflare for HTTPS.
> Create a private network and credentials.
> Portainer will control Docker here.
> https://admin.mydomain.test
> Sign-in and API access by IP (fixed list)
> Manual 100.64.0.3
> Revoke IP access before replacing devices.
> This host has status access only.
> GET /api/status needs no sign-in.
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
> Check GET /api/status over HTTPS on
> admin.mydomain.test from this host without
> credentials. Test other devices separately.
> Enter a record number, view NUMBER or list.
> Enter stops.
> > 2
> Selected: setup for Portainer Server and
> Traefik
> Private bootstrap settings
> /run/fixture/north settings.yml
> I'll check the saved Server settings and
> look up its DNS address.
> The change needs separate approval.
> Type details for the saved review.
> Enter or n stops here. Type back for the
> list.
> Recheck on cedar? [y/N]
> > y
> Installation hasn't started.
>
> cedar: Review installation
> Private bootstrap settings
> /run/fixture/north settings.yml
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
> Enter keeps the review for later.
> Install Portainer and Traefik on
> cedar now? [y/N]
> > details
> cedar: Review setup for Portainer
> Server and Traefik
> Services have not started.
> Private bootstrap settings
> /run/fixture/north settings.yml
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
> GET /api/status needs no sign-in.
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
> Check GET /api/status over HTTPS on
> admin.mydomain.test from this host without
> credentials. Test other devices separately.
>
> Single-use plan ID
> <digest-or-id>
>
> After yes, set a temporary admin password.
> Enter keeps the review for later.
> Install Portainer and Traefik on
> cedar now? [y/N]
> >
> Kept the review on cedar. No services
> started.
> /usr/local/bin/stacksmith resume
> ```

Standard error

> ```text
> Rechecking setup for Portainer Server and
> Traefik...
> ```

</details>

The Server and Combined reviews use the same settings. The numbered
choices say which service gets Docker access. In the separate Agent
runs, a Server name points back to this host or the HTTPS check fails.
Both stop before installation.

<details>
<summary>setup with two saved roles · 44 columns · exit 0</summary>

Standard output

> ```text
> cedar: Saved work
>
> Ready to review
> Saved 1 Jan 2026 UTC
> 1. 00:00: Combined setup (a local Agent gets
> Docker access)
> 2. 00:00: Server setup (Portainer gets
> direct Docker access)
> Enter a record number to continue, or view
> NUMBER for details. Enter stops.
> >
> ```

</details>

<details>
<summary>join with a name pointing at this host · 44 columns · exit 1</summary>

Standard output

> ```text
> Review Agent access
> The Agent would let this Server administer
> Docker on cedar.
> Check HTTPS without credentials and save a
> review. Installation needs separate
> approval. No forwarding changes.
>
> Press Enter to skip Server contact.
> Check admin.mydomain.test? [y/N] > y
> ```

Standard error

> ```text
> The configured Server name points to this
> machine. Check DNS and choose a remote
> Server for the Agent.
> ```

</details>

<details>
<summary>join --config with unreachable Portainer --verbose · 44 columns · exit 1</summary>

Standard output

> ```text
> Review Agent access
> The Agent would let this Server administer
> Docker on cedar.
> Check HTTPS without credentials and save a
> review. Installation needs separate
> approval. No forwarding changes.
>
> Selected Agent settings
>   /run/fixture/selected agent.yml
>
> Press Enter to skip Server contact.
> Check admin.mydomain.test? [y/N] > y
> ```

Standard error

> ```text
> Checking Docker, maintenance and Tailscale
> on cedar...
> Checking reserved Docker resources and local
> ports on cedar...
> Checking DNS for admin.mydomain.test...
> Checking Portainer status on
> admin.mydomain.test without credentials...
> Could not verify Portainer status over
> HTTPS. Check the Server name, certificate
> and Tailscale access.
> ```

</details>

## Blocked setup and retry

One port really is busy. Docker and several other checks cannot be
completed. The first screen names the listener check. The [setup
tests](../tests/setup.py) check the text of that command and run both
forms of the Server check. They release the port and restore the
prerequisites before the retry. The operator reaches the DNS question
without another role choice and cancels.

<details>
<summary>v0.7.1 setup · 44 columns · exit 1</summary>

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
> ```

Standard error

> ```text
> Warning: Docker containers and published
> ports unchecked. Check local Docker
> inventory access. Tailscale unchecked. Check
> local Tailscale status and access. Tailscale
> Serve unchecked. Confirm Serve status on
> this host. Docker Compose unchecked. Check
> that Compose v2 is available. Traefik
> provider unchecked. Check access to
> container labels. volume
> stacksmith_traefik-certificates unchecked.
> Check access to the Docker volume list.
> volume stacksmith_portainer-data unchecked.
> Check access to the Docker volume list.
> network stacksmith_management unchecked.
> Check access to the Docker network list.
> Host Tailscale TCP 80 unchecked. Confirm the
> intended IPv4 address first. Host Tailscale
> TCP 443 unchecked. Confirm the intended IPv4
> address first. Host TCP 127.0.0.2:8082
> blocked. Address in use. Identify the owner
> before changing any listener.
> After resolving this, continue with
> /usr/local/bin/stacksmith setup
> ```

</details>

<details>
<summary>v0.7.1 setup --verbose · 44 columns · exit 1</summary>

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
> ```

Standard error

> ```text
> Working: Checking Docker, maintenance and
> Tailscale on cedar
> Working: Checking reserved Docker resources
> and local ports on cedar
> cedar: Server readiness
> 1 blocked, 10 unchecked, 6 clear
>
> Warning: blocked: Host TCP 127.0.0.2:8082
> Address in use. Identify the owner before
> changing any listener.
>
> Warning: unchecked: Docker containers and
> published ports
> Check local Docker inventory access.
>
> Warning: unchecked: Tailscale
> Check local Tailscale status and access.
>
> Warning: unchecked: Tailscale Serve
> Confirm Serve status on this host.
>
> Warning: unchecked: Docker Compose
> Check that Compose v2 is available.
>
> Warning: unchecked: Traefik provider
> Check access to container labels.
>
> Warning: unchecked: volume
> stacksmith_traefik-certificates
> Check access to the Docker volume list.
>
> Warning: unchecked: volume
> stacksmith_portainer-data
> Check access to the Docker volume list.
>
> Warning: unchecked: network
> stacksmith_management
> Check access to the Docker network list.
>
> Warning: unchecked: Host Tailscale TCP 80
> Confirm the intended IPv4 address first.
>
> Warning: unchecked: Host Tailscale TCP 443
> Confirm the intended IPv4 address first.
> Clear: Maintenance
> Clear: /etc/stacksmith/status-url
> Clear: /etc/stacksmith/core
> Clear: /etc/stacksmith/docker
> Clear: Host TCP 127.0.0.2:80
> Clear: Host TCP 127.0.0.2:443
>
> Preserve existing resources. Resolve the
> findings before setup.
> No plan saved. No services started.
>
> If you already run Portainer, inspect this
> host
> /usr/local/bin/stacksmith status
> ```

</details>

<details>
<summary>setup · 44 columns · exit 1</summary>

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
> ```

Standard error

> ```text
> cedar: Setup stopped
>
> Blocked
> TCP 127.0.0.2:8082 for Traefik health checks
> Address in use. Identify the owner before
> changing any listener.
> ss -ltnp 'sport = :8082'
>
> Could not verify
> Check that Docker is running and its local
> socket is accessible.
> Check Tailscale access and its IPv4 address.
> Check Tailscale Serve on this host.
> Check that Compose v2 is available.
>
> Review local Server checks without setup
> /usr/local/bin/stacksmith init server --check --verbose
>
> No settings changed. No services started.
> After resolving this, continue with
> /usr/local/bin/stacksmith init server --setup
> ```

</details>

<details>
<summary>setup --verbose · 44 columns · exit 1</summary>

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
> ```

Standard error

> ```text
> Checking Docker, maintenance and Tailscale
> on cedar...
> Checking reserved Docker resources and local
> ports on cedar...
> cedar: Setup stopped
>
> Blocked
> TCP 127.0.0.2:8082 for Traefik health checks
> Address in use. Identify the owner before
> changing any listener.
>
> Could not verify
> Docker containers and published ports
> Traefik provider (container labels)
> volume stacksmith_traefik-certificates
> volume stacksmith_portainer-data
> network stacksmith_management
> Check that Docker is running and its local
> socket is accessible.
>
> Tailscale
> Host Tailscale TCP 80
> Host Tailscale TCP 443
> Check Tailscale access and its IPv4 address.
>
> Check Tailscale Serve on this host.
> tailscale serve status
>
> Docker Compose
> Check that Compose v2 is available.
>
> Find what blocks the Traefik health check
> ss -ltnp 'sport = :8082'
> Look for 127.0.0.2 or a wildcard address. If
> the owner is unclear, ask the host
> administrator.
>
> No settings changed. No services started.
> After resolving this, continue with
> /usr/local/bin/stacksmith init server --setup
> ```

</details>

<details>
<summary>init server --check · 44 columns · exit 2</summary>

Standard output

> ```text
> cedar: Server readiness
> 1 blocked, 10 unchecked, 6 clear
>
> Blocked
> TCP 127.0.0.2:8082 for Traefik health checks
> Address in use. Identify the owner before
> changing any listener.
> ss -ltnp 'sport = :8082'
>
> Could not verify
> Check that Docker is running and its local
> socket is accessible.
> Check Tailscale access and its IPv4 address.
> Check Tailscale Serve on this host.
> Check that Compose v2 is available.
>
> Review local Server checks without setup
> /usr/local/bin/stacksmith init server --check --verbose
>
> No plan saved. No services started.
> Preserve existing resources. Resolve these
> issues before setup.
> ```

</details>

<details>
<summary>init server --check --verbose · 44 columns · exit 2</summary>

Standard output

> ```text
> cedar: Server readiness
> 1 blocked, 10 unchecked, 6 clear
>
> Blocked
> TCP 127.0.0.2:8082 for Traefik health checks
> Address in use. Identify the owner before
> changing any listener.
>
> Could not verify
> Docker containers and published ports
> Traefik provider (container labels)
> volume stacksmith_traefik-certificates
> volume stacksmith_portainer-data
> network stacksmith_management
> Check that Docker is running and its local
> socket is accessible.
>
> Tailscale
> Host Tailscale TCP 80
> Host Tailscale TCP 443
> Check Tailscale access and its IPv4 address.
>
> Check Tailscale Serve on this host.
> tailscale serve status
>
> Docker Compose
> Check that Compose v2 is available.
>
> Find what blocks the Traefik health check
> ss -ltnp 'sport = :8082'
> Look for 127.0.0.2 or a wildcard address. If
> the owner is unclear, ask the host
> administrator.
>
> Clear
> Maintenance
> /etc/stacksmith/status-url
> /etc/stacksmith/core
> /etc/stacksmith/docker
> Host TCP 127.0.0.2:80
> Host TCP 127.0.0.2:443
>
> No plan saved. No services started.
> Preserve existing resources. Resolve these
> issues before setup.
> ```

Standard error

> ```text
> Checking Docker, maintenance and Tailscale
> on cedar...
> Checking reserved Docker resources and local
> ports on cedar...
> ```

</details>

<details>
<summary>init server --setup after resolving the blockers · 44 columns · exit 1</summary>

Standard output

> ```text
> b goes back. q quits.
> Use an A record or CNAME that resolves to
> 100.64.0.1. Choose DNS only in Cloudflare.
> Portainer hostname
> > b
> Setup cancelled. No services started.
> ```

</details>

## Missing Docker access

The [same fixture](../tests/commands.py) refuses nine different changes
before a complete check. These are three examples. The status report
distinguishes unavailable inventory from a confirmed empty result.
After restoring the Docker fixture, the same app needs no private files.

<details>
<summary>prepare demo --catalog /run/fixture --plan · pipe · exit 1</summary>

Standard error

> ```text
> cedar: Docker check incomplete
> The Docker container list could not be read.
> Check that Docker is running and its local socket is accessible.
>
> Recheck the host
> sudo stacksmith status
> ```

</details>

<details>
<summary>prepare demo --catalog /run/fixture --plan --verbose · pipe · exit 1</summary>

Standard error

> ```text
> cedar: Docker check incomplete
> The Docker container list could not be read.
> Check that Docker is running and its local socket is accessible.
> /var/run/docker.sock
>
> Recheck the host
> sudo stacksmith status
> ```

</details>

<details>
<summary>adopt --plan · pipe · exit 1</summary>

Standard error

> ```text
> cedar: Docker check incomplete
> The Docker container list could not be read.
> Check that Docker is running and its local socket is accessible.
>
> Recheck the host
> sudo stacksmith status
> ```

</details>

<details>
<summary>backup demo --plan · pipe · exit 1</summary>

Standard error

> ```text
> cedar: Docker check incomplete
> The Docker container list could not be read.
> Check that Docker is running and its local socket is accessible.
>
> Recheck the host
> sudo stacksmith status
> ```

</details>

<details>
<summary>status · pipe · exit 2</summary>

Standard output

> ```text
> cedar: Partial inspection (exit 2)
> Warning: Docker inventory unavailable. The number of containers is unknown.
> Check the local Docker service and socket.
> Tailscale connected
>
> Check health and access
> stacksmith doctor
> ```

</details>

<details>
<summary>After restoring access, status · pipe · exit 0</summary>

Standard output

> ```text
> cedar: Inventory read
> 0 containers seen
> Tailscale connected
> ```

</details>

<details>
<summary>After restoring access, prepare demo --catalog /run/fixture --plan · pipe · exit 0</summary>

Standard output

> ```text
> cedar: No file changes needed for demo
> Catalogue
> /run/fixture
> No managed files declared.
> Supply privately in Portainer: CONTACT
> Deployment and runtime health unchecked.
> ```

</details>

## App checks and later updates

Each [installed run](../tests/cli-release.py) starts on v1.2.3 with
a matching recovery tool. The test previews `prepare demo` through
`--plan`. When no files are needed it also records a machine preview,
so two entries appear in history. The operator reads `work` and visits
`resume` twice after removing the checkout and the Docker socket. The
result describes the earlier check. It cannot attest to the current host.

The next update installs v1.2.4 without asking again. The old IDs
are superseded. Their original results are still readable. In separate
installations, a file still needs creating or an unreadable use record
makes an earlier attempt uncertain. In both cases the operator defers
the update. The test checks the installed file, saved reviews and
journal at the end.

<details>
<summary>prepare demo --catalog /run/fixture --plan · 44 columns · exit 0</summary>

Standard output

> ```text
> cedar: No file changes needed for
> demo
> Catalogue
> /run/fixture
> No managed files declared.
> Supply privately in Portainer: CONTACT
> Deployment and runtime health unchecked.
> ```

</details>

<details>
<summary>work before updating · 44 columns · exit 0</summary>

Standard output

> ```text
> cedar: Saved work (read only)
>
> Saved 2 Jan 2027 UTC
> Catalogue for the next 2 records
> /run/fixture
> 04:01:01.905 no change needed at preview:
> prepare demo
> 04:01:01.883 no change needed at preview:
> prepare demo
>
> Show all records with full IDs and times
> sudo stacksmith work --verbose
> Check one review and its outcome
> sudo stacksmith work ID
> ```

</details>

<details>
<summary>work ID for the machine preview · 44 columns · exit 0</summary>

Standard output

> ```text
> cedar: Saved record (read only)
> no change needed at preview: prepare demo
> Catalogue
> /run/fixture
> Saved 2027-01-02T04:01:01.905Z
> Host not rechecked.
> No managed files declared.
> Supply privately in Portainer: CONTACT
> Check deployment and runtime health
> separately.
> ```

</details>

<details>
<summary>resume · 44 columns · exit 0</summary>

Standard output

> ```text
> cedar: Saved work
>
> History
> Saved 2 Jan 2027 UTC
> Catalogue for records 1 to 2
> /run/fixture
> 1-2. prepare demo: no change needed at
> preview. Latest first.
> Enter a number for the result or view NUMBER
> for details. Enter stops.
> > 1
> cedar: Saved record (read only)
> no change needed at preview: prepare demo
> Catalogue
> /run/fixture
> Saved 2027-01-02T04:01:01.905Z
> Host not rechecked.
> No managed files declared.
> Supply privately in Portainer: CONTACT
> Check deployment and runtime health
> separately.
> ```

</details>

<details>
<summary>update · 44 columns · exit 0</summary>

Standard output

> ```text
> Updating Stacksmith from v1.2.3 to v1.2.4.
> Services stay up.
> Stacksmith v1.2.4 installed.
> ```

</details>

<details>
<summary>work ID after updating Stacksmith · 44 columns · exit 0</summary>

Standard output

> ```text
> cedar: Saved record (read only)
> superseded: prepare demo
> Catalogue
> /run/fixture
> Saved 2027-01-02T04:01:01.883Z
> No change needed at preview.
> Host not rechecked.
> No managed files declared.
> Supply privately in Portainer: CONTACT
> Check deployment and runtime health
> separately.
> ```

</details>

<details>
<summary>prepare demo --catalog /run/fixture --plan --verbose · 44 columns · exit 0</summary>

Standard output

> ```text
> cedar: No file changes needed for
> demo
> Catalogue
> /run/fixture
> No managed files declared.
> Supply privately in Portainer: CONTACT
> Deployment and runtime health unchecked.
> Checked the app descriptor, Compose file and
> input template.
> ```

Standard error

> ```text
> Checking Docker, maintenance and Tailscale
> on cedar...
> ```

</details>

<details>
<summary>work before updating --verbose · 44 columns · exit 0</summary>

Standard output

> ```text
> cedar: Saved work (read only)
>
> Saved 2 Jan 2027 UTC
> Catalogue for the next 2 records
> /run/fixture
> 04:01:45.278 no change needed at preview:
> prepare demo
> <digest-or-id>
> 04:01:45.257 no change needed at preview:
> prepare demo
> <digest-or-id>
>
> Check one review and its outcome
> sudo stacksmith work ID
> ```

</details>

<details>
<summary>work ID for the machine preview --verbose · 44 columns · exit 0</summary>

Standard output

> ```text
> cedar: Saved record (read only)
> no change needed at preview: prepare demo
> <digest-or-id>
> Catalogue
> /run/fixture
> Saved 2027-01-02T04:01:45.278Z
> Host not rechecked.
> No managed files declared.
> Supply privately in Portainer: CONTACT
> Check deployment and runtime health
> separately.
> ```

</details>

<details>
<summary>resume --verbose · 44 columns · exit 0</summary>

Standard output

> ```text
> cedar: Saved work
>
> History
> Saved 2 Jan 2027 UTC
> Catalogue for records 1 to 2
> /run/fixture
> 1. 04:01:45.278 no change needed at preview:
> prepare demo
> 2. 04:01:45.257 no change needed at preview:
> prepare demo
> Enter a number for the result or view NUMBER
> for details. Enter stops.
> > 1
> cedar: Saved record (read only)
> no change needed at preview: prepare demo
> <digest-or-id>
> Catalogue
> /run/fixture
> Saved 2027-01-02T04:01:45.278Z
> Host not rechecked.
> No managed files declared.
> Supply privately in Portainer: CONTACT
> Check deployment and runtime health
> separately.
> ```

</details>

<details>
<summary>update --verbose · 44 columns · exit 0</summary>

Standard output

> ```text
> Updating Stacksmith from v1.2.3 to v1.2.4.
> Services stay up.
> Stacksmith v1.2.4 installed.
> Version and file verified on cedar
> /usr/local/bin/stacksmith
> Offline recovery
> sudo stacksmith-recover
> ```

Standard error

> ```text
> Checking the latest stable version...
> Checking the signature and downloads for
> v1.2.4...
> Rechecking the selected release before
> installation...
> Checking that Stacksmith v1.2.4 starts...
> Verifying the previous version for offline
> recovery...
> ```

</details>

<details>
<summary>work ID after updating Stacksmith --verbose · 44 columns · exit 0</summary>

Standard output

> ```text
> cedar: Saved record (read only)
> superseded: prepare demo
> <digest-or-id>
> Catalogue
> /run/fixture
> Saved 2027-01-02T04:01:45.257Z
> No change needed at preview.
> Host not rechecked.
> No managed files declared.
> Supply privately in Portainer: CONTACT
> Check deployment and runtime health
> separately.
> ```

</details>

A separate return uses the installed version to decide whether
to inspect the stable release. This operator asks for a preview, then
runs its exact command. The test checks that only the selected update
reached the journal and neither app check was used.

<details>
<summary>Check the installed version · 44 columns · exit 0</summary>

Standard output

> ```text
> Stacksmith v1.2.3
> ```

</details>

<details>
<summary>Preview the stable CLI update · 44 columns · exit 0</summary>

Standard output

> ```text
> Preview only. Nothing started.
>
> cedar: Stacksmith v1.2.3 to v1.2.4
> Keeps the previous CLI for offline recovery.
> Services stay up. Settings and data stay in
> place.
> After a disconnect
> sudo stacksmith-recover
>
> Review again or decide later
> stacksmith resume
>
> Start now on cedar without another
> question
> sudo stacksmith apply --plan <digest-or-id>
> ```

</details>

<details>
<summary>Use that exact update ID · 44 columns · exit 0</summary>

Standard output

> ```text
> Stacksmith v1.2.4 installed.
> ```

</details>

<details>
<summary>Private file still needed, work · 44 columns · exit 0</summary>

Standard output

> ```text
> cedar: Saved work (read only)
>
> Saved 2 Jan 2027 UTC
> 04:01 unused: prepare demo
> <digest-or-id>
> Catalogue
> /run/fixture
>
> Check one review and its outcome
> sudo stacksmith work ID
> ```

</details>

<details>
<summary>Private file still needed, resume · 44 columns · exit 0</summary>

Standard output

> ```text
> cedar: Saved work
>
> Ready to review
> Saved 2 Jan 2027 UTC
> 1. 04:01: prepare demo
> Catalogue
> /run/fixture
> Enter a record number to continue, or view
> NUMBER for details. Enter stops.
> >
> ```

</details>

<details>
<summary>Private file still needed, update · 44 columns · exit 0</summary>

Standard output

> ```text
> cedar: Stacksmith v1.2.3 to v1.2.4
> Other saved changes will need a new review
> after this update.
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
> Saved the review. No change started.
> stacksmith resume
> ```

</details>

<details>
<summary>Uncertain earlier use, work · 44 columns · exit 2</summary>

Standard output

> ```text
> cedar: Saved work (read only)
>
> Saved 2 Jan 2027 UTC
> Warning: 04:01 uncertain: prepare demo
> <digest-or-id>
> Catalogue
> /run/fixture
> Warning: Cannot confirm whether this review
> was used.
> 04:01 no change needed at preview: prepare
> demo
> Catalogue
> /run/fixture
> Warning: Check the host and operation
> journal. Do not replay uncertain work.
> /var/lib/stacksmith/operations.jsonl
>
> Show all records with full IDs and times
> sudo stacksmith work --verbose
> Check one review and its outcome
> sudo stacksmith work ID
> ```

</details>

<details>
<summary>Uncertain earlier use, resume · 44 columns · exit 0</summary>

Standard output

> ```text
> cedar: Saved work
>
> Check before continuing
> Saved 2 Jan 2027 UTC
> Warning: 1. 04:01 uncertain: prepare demo
> Catalogue
> /run/fixture
> Warning: Cannot confirm whether this review
> was used.
>
> History
> Saved 2 Jan 2027 UTC
> 2. 04:01 no change needed at preview:
> prepare demo
> Catalogue
> /run/fixture
> Warning: Check the host and operation
> journal. Do not replay uncertain work.
> /var/lib/stacksmith/operations.jsonl
> Enter a number for the result or view NUMBER
> for details. Enter stops.
> >
> ```

</details>

<details>
<summary>Uncertain earlier use, update · 44 columns · exit 0</summary>

Standard output

> ```text
> cedar: Stacksmith v1.2.3 to v1.2.4
> Earlier work may be incomplete. Check before
> updating
> sudo stacksmith work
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
> Saved the review. No change started.
> stacksmith resume
> ```

</details>

A different app **already has** a private file. In [this
return](../tests/commands.py) the operator requests the original details
with `view 1`, then the short result with `1`, then checks the file
against the selected catalogue. These checks cannot establish which app
is deployed.

<details>
<summary>Preview an existing app · pipe · exit 0</summary>

Standard output

> ```text
> cedar: No file changes needed for notes
> Catalogue
> /run/fixture
> Existing files and permissions verified.
> /var/lib/stacksmith/services/notes/secrets.env
> For an existing app, keep its current credentials and volumes.
> For a new app, load this file privately in Portainer.
> Supply privately in Portainer: NOTES_USER
> Deployment and runtime health unchecked.
> ```

</details>

<details>
<summary>Read a saved preview in two ways · 44 columns · exit 0</summary>

Standard output

> ```text
> cedar: Saved work
>
> History
> Saved 2 Jan 2027 UTC
> Catalogue for records 1 to 4
> /run/fixture
> 1-2. prepare notes: no change needed at
> preview. Latest first.
> 3. 04:02 applied: prepare public
> 4. 04:02 applied: prepare notes
> Catalogues for records 5 to 6
> /run/fixture
> /run/fixture/second
> 5-6. superseded: prepare public
> Catalogue for records 7 to 12
> /run/fixture
> 7-12. superseded: prepare notes
> 4 older records omitted.
> stacksmith resume --verbose
> Enter a number for the result or view NUMBER
> for details. Enter stops.
> > view 1
> cedar: Saved record (read only)
> no change needed at preview: prepare notes
> <digest-or-id>
> Catalogue
> /run/fixture
> Saved 2027-01-02T04:02:40.937Z
> Host not rechecked.
> Existing private settings file verified
> /var/lib/stacksmith/services/notes/secrets.env
> Supply privately in Portainer: NOTES_USER
> Check deployment and runtime health
> separately.
> To check the files against the current
> catalogue
> sudo stacksmith verify notes --catalog /run/fixture
> Enter a record number, view NUMBER or list.
> Enter stops.
> > 1
> cedar: Saved record (read only)
> no change needed at preview: prepare notes
> Catalogue
> /run/fixture
> Saved 2027-01-02T04:02:40.937Z
> Host not rechecked.
> Existing private settings file verified
> /var/lib/stacksmith/services/notes/secrets.env
> Supply privately in Portainer: NOTES_USER
> Check deployment and runtime health
> separately.
> To check the files against the current
> catalogue
> sudo stacksmith verify notes --catalog /run/fixture
> ```

</details>

<details>
<summary>Check the current file · pipe · exit 0</summary>

Standard output

> ```text
> notes - Demo (private)
> Verified private settings file (0600)
> /var/lib/stacksmith/services/notes/secrets.env
> Secret names: DB_PASSWORD
> Inputs unchecked: NOTES_USER
> Catalogue
> /run/fixture
> Deployment and runtime health unchecked.
> ```

</details>

In the catalogue, a search misses. The operator returns to the
list, chooses the app and defers file creation. The separate narrow
terminal shows an app that needs no files.

<details>
<summary>catalog after a failed search · 44 columns · exit 0</summary>

Standard output

> ```text
> 1 app
> 1 notes - Demo (private)
> App number or search term. Enter finishes.
> > missing
> No matching apps.
> Search or type * to reload. Enter finishes.
> > *
> 1 app
> 1 notes - Demo (private)
> App number or search term. Enter finishes.
> > 1
> 1 notes - Demo (private)
> Catalogue only. Host files, deployment and
> runtime health unchecked.
> Source and Compose file
> /run/fixture
> notes/docker-compose.yml
> Needs database
> Supply privately in Portainer: NOTES_USER
> Stacksmith generates: DB_PASSWORD
> Keep existing credentials and volumes.
> Check app files
> sudo stacksmith verify notes --catalog /run/fixture
> For saved work
> stacksmith resume
> New apps only. Deploy later in Portainer.
>
> Press Enter to keep browsing.
> Review file preparation? [y/N] > y
>
> cedar: Review file preparation for
> notes
> Catalogue
> /run/fixture
> New apps only. Keep existing credentials and
> volumes.
> Create private directory (0700)
> /var/lib/stacksmith/services/notes
> Generate DB_PASSWORD once
> Save and check private settings (0600)
> /var/lib/stacksmith/services/notes/secrets.env
> Supply privately in Portainer: NOTES_USER
> No app starts. Deploy and check runtime
> health in Portainer.
>
> Type details for the full review.
> Press Enter to decide later.
> Prepare files for notes on cedar?
> [y/N]
> >
> Saved the review. No change started.
> stacksmith resume
> ```

</details>

<details>
<summary>prepare demo --catalog with no files needed --verbose · 20 columns · exit 0</summary>

Standard output

> ```text
> cedar: No
> file changes needed
> for demo
> Catalogue
> /run/fixture/catalogue
> No managed files
> declared.
> Supply privately in
> Portainer: DEMO_USER
> Deployment and
> runtime health
> unchecked.
> Checked the app
> descriptor, Compose
> file and input
> template.
> ```

Standard error

> ```text
> Checking Docker,
> maintenance and
> Tailscale on
> cedar...
> ```

</details>

## Workstation and fleet

These examples use the [terminal job](https://github.com/j2-ms/stacksmith/actions/runs/53245022063/job/164888904987) on x86-64.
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
> Same list. Number or search. ? for file
> comparison and Linux checks. * reloads all.
> Enter finishes.
> > 2
> 2 queue - Demo (private)
> Keep existing credentials and volumes.
> Catalogue only. Host files, deployment and
> runtime health unchecked.
> Source and Compose file
> /tmp/lab
> queue/docker-compose.yml
> Needs database
> Supply privately in Portainer: QUEUE_USER
> Stacksmith generates: DB_PASSWORD
> Same list. Number or search. ? for file
> comparison and Linux checks. * reloads all.
> Enter finishes.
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
> Fleet: 4 hosts
> Inventory: /tmp/lab/operators private.yml
> Requests: 1 failed, 3 partial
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
> Also check browser sign-in and any
> authenticated Agent connection in Portainer.
> For details on one host, replace --fleet
> with --host NAME --verbose. This opens a new
> SSH connection.
> ```

</details>

<details>
<summary>Mixed fleet health --verbose · 44 columns · exit 1</summary>

Standard output

> ```text
> Fleet: 4 hosts
> Inventory: /tmp/lab/operators private.yml
> Requests: 1 failed, 3 partial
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
> Also check browser sign-in and any
> authenticated Agent connection in Portainer.
> To recheck one host over SSH, replace
> --fleet with --host NAME.
> ```

Standard error

> ```text
> Checking inventory for all 4 hosts...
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

## Existing services and prerequisites

The [service tests](../tests/service-commands.py) compare a recorded
baseline with a changed image, check a paused timer again and distinguish
an existing Iron Proxy certificate authority from permission to send
requests. These examples stop before the network test.

<details>
<summary>doctor on a healthy Server · pipe · exit 0</summary>

Standard output

> ```text
> cedar: Health and access
> 2 checks passed: Docker inventory and Tailscale connection
> 1 container seen
> Observed role: server
> Check Portainer browser sign-in separately.
> ```

</details>

<details>
<summary>doctor on a healthy Server --verbose · pipe · exit 0</summary>

Standard output

> ```text
> cedar: Health and access
> Passed Docker inventory
> Check ID: inventory.docker (info)
>
> Passed Tailscale connection
> Check ID: tailscale.connected (info)
> Tailscale is running with an assigned address.
> 1 container seen
> Observed role: server
> Check Portainer browser sign-in separately.
> ```

</details>

<details>
<summary>adopt all --plan with matching records · pipe · exit 0</summary>

Standard output

> ```text
> cedar: Existing setup
> Saved baselines match for agent and applications.
> ```

</details>

<details>
<summary>adopt all --plan after image drift · pipe · exit 1</summary>

Standard error

> ```text
> The saved applications baseline differs from this host. Review the changes with
> its owner. Nothing was overwritten.
> ```

</details>

<details>
<summary>maintenance disable --plan after a pause · pipe · exit 0</summary>

Standard output

> ```text
> cedar: Scheduled maintenance is paused.
> No next run. The timer stays off at boot.
> ```

</details>

<details>
<summary>Read the result of checking a paused timer · pipe · exit 0</summary>

Standard output

> ```text
> cedar: Saved record (read only)
> no change needed at preview: scheduled maintenance pause
> Saved 2027-01-02T04:03:23.658Z
> Host not rechecked.
> The timer was inactive and disabled at boot, with no next run.
> ```

</details>

<details>
<summary>Resume scheduling during an Agent rollout · pipe · exit 1</summary>

Standard error

> ```text
> An Agent rollout is open on this host.
> Check the Agent rollout on its coordinator.
> Use the original inventory. Include the same --inventory path if you used one.
> sudo stacksmith rollout status
> Once the rollout ends, check unused reviews on this Agent
> sudo stacksmith work --verbose
> Match the host and full plan ID to the coordinator journal. Leave unmatched
> reviews alone.
> ```

</details>

<details>
<summary>egress init with verified existing files · pipe · exit 0</summary>

Standard output

> ```text
> cedar: Iron Proxy files verified. Certificate authority and policy
> unchanged.
> Check the container user and group before deploying in Portainer.
> IRON_PROXY_CONFIG_DIR=/srv/iron-proxy
> IRON_PROXY_UID=31027
> IRON_PROXY_GID=31027
> When the proxy is healthy, review the test destinations
> sudo stacksmith egress verify --plan
> ```

</details>

<details>
<summary>egress verify --plan before contacting either destination · pipe · exit 0</summary>

Standard output

> ```text
> Preview only. Nothing started.
>
> cedar: Review Iron Proxy connection test
> Send two HTTPS GET requests through Iron Proxy. The proxy or destination may log
> them.
> Expect HTTP 200 from
> https://example.com/
> Expect HTTP 403 from
> https://example.com/blocked
> No policy or trust changes. Client isolation needs a separate test.
>
> Review again or decide later
> stacksmith resume
>
> Start now on cedar without another question
> sudo stacksmith apply --plan <digest-or-id>
> ```

</details>

The [Server tests](../tests/server-commands.py) remove the saved
status address. A separate run checks the advice for an absent updater.
If its settings are a symbolic link, the same inspection stops without
offering to install over them.

<details>
<summary>upgrade --plan without a status address · 20 columns · exit 1</summary>

Standard error

> ```text
> Checking managed
> services for
> updates...
> Cannot read the
> Portainer status URL
> saved during setup.
> Check this private
> file
> /etc/stacksmith/status-url
> ```

</details>

<details>
<summary>update server --plan with no updater · pipe · exit 1</summary>

Standard error

> ```text
> Cannot verify the updater or its settings. Check for missing files, incorrect
> ownership or unsafe permissions.
>
> Check maintenance in a terminal on the affected host
> sudo stacksmith maintenance
> ```

</details>

<details>
<summary>Follow the maintenance advice on the Server · 44 columns · exit 0</summary>

Standard output

> ```text
> cedar: Scheduled maintenance
> No timer found. A one-time service upgrade
> does not need a schedule.
>
> Preview installing the updater with
> scheduling off
> sudo stacksmith maintenance install --plan
> ```

</details>

<details>
<summary>Follow the same advice with untrusted settings · 44 columns · exit 0</summary>

Standard output

> ```text
> cedar: Scheduled maintenance
> Maintenance timer at boot: disabled
> Timer now: inactive
> No next run scheduled
> Configured schedule: daily at 04:00 UTC
> Random delay up to 15 minutes
> Maintenance service now: inactive
> Last maintenance service result: unknown
> Cannot verify the updater files.
> Check owner, permissions and symbolic links
> /etc/stacksmith-maintenance.json
> ```

</details>

<details>
<summary>Check the affected path in the full report · pipe · exit 2</summary>

Standard output

> ```text
> cedar: Partial inspection (exit 2)
> 2 containers seen
> Tailscale connected
> Warning: Maintenance settings could not be read.
> Observed role: server
> Maintenance timer at boot: disabled
> Timer now: inactive
> No next run scheduled
> Configured schedule: daily at 04:00 UTC
> Random delay up to 15 minutes
> Maintenance service now: inactive
> Last maintenance service result: unknown
>
> Inventory details
> linux/arm64
> Unchecked
> maintenance.config-unreadable
> maintenance.partial
> stacksmith_portainer: running: owner stacksmith: project stacksmith: service
> portainer
> Image: portainer/portainer-ce:latest
> Container ID: <digest-or-id>
> Image ID: sha256:<digest-or-id>
> stacksmith_traefik: running: owner stacksmith: project stacksmith: service
> traefik
> Image: traefik:latest
> Container ID: <digest-or-id>
> Image ID: sha256:<digest-or-id>
> Check owner, permissions and symbolic links
> /etc/stacksmith-maintenance.json
>
> Check health and access
> stacksmith doctor
> ```

</details>

## Backup and staging

The [fixture](../tests/service-commands.py) creates two separate private
plaintext copies of one synthetic archive. After staging the first it
removes the latest local backup receipt. The operator then uses an explicit
snapshot for the second copy. The repository responses are simulated.
The test checks the archive bytes and permissions on disk. Removing the first verification file must
leave that attempt visibly incomplete even with a good second copy.
No live import was attempted.

<details>
<summary>Back up notes with simulated repository responses · pipe · exit 0</summary>

Standard output

> ```text
> cedar: Backup verified for notes
> Snapshot ID
> <digest-or-id>
> Save this receipt off-host. Keep the repository password separately.
> /var/lib/stacksmith/recovery/notes/<digest-or-id>.json
>
> Preview a restore rehearsal
> sudo stacksmith restore notes@<digest-or-id> --plan
> ```

</details>

<details>
<summary>Stage the latest local backup · pipe · exit 0</summary>

Standard output

> ```text
> cedar: Private plaintext archive ready for notes
> Live data is unchanged.
> /var/lib/stacksmith/recovery/notes/restore-111111111111-<stage-1>/notes.tar.gz
> Compare VERIFIED.json with your independent backup receipt
> /var/lib/stacksmith/recovery/notes/restore-111111111111-<stage-1>/VERIFIED.json
> Snapshot ID
> <digest-or-id>
> Archive SHA-256
> <digest-or-id>
> Stop on any mismatch. Import only in isolation. Check the restored data and
> permissions before removing the plaintext copy.
> ```

</details>

<details>
<summary>restore notes --plan without the local receipt · pipe · exit 1</summary>

Standard error

> ```text
> No local backup receipt found for notes. Check the app and host.
> On a replacement host, replace SNAPSHOT with the full Snapshot ID from the
> independent receipt.
> sudo stacksmith recover notes@SNAPSHOT --plan
> ```

</details>

<details>
<summary>recover notes@SNAPSHOT --plan using a separate receipt · pipe · exit 0</summary>

Standard output

> ```text
> Preview only. Nothing started.
>
> cedar: Review recovery on a replacement host for notes
> Selected snapshot
> <digest-or-id>
> Read the encrypted backup from
> /run/fixture/repository
> Write a private plaintext archive in a new directory under
> /var/lib/stacksmith/recovery/notes
> Live services and data stay in place. Import separately in isolation.
> Compare the snapshot with your independent receipt before proceeding.
>
> Review again or decide later
> stacksmith resume
>
> Start now on cedar without another question
> sudo stacksmith apply --plan <digest-or-id>
> ```

</details>

<details>
<summary>Stage the selected backup · pipe · exit 0</summary>

Standard output

> ```text
> cedar: Private plaintext archive ready for notes
> Live data is unchanged.
> /var/lib/stacksmith/recovery/notes/restore-111111111111-<stage-2>/notes.tar.gz
> Compare VERIFIED.json with your independent backup receipt
> /var/lib/stacksmith/recovery/notes/restore-111111111111-<stage-2>/VERIFIED.json
> Snapshot ID
> <digest-or-id>
> Archive SHA-256
> <digest-or-id>
> Stop on any mismatch. Import only in isolation. Check the restored data and
> permissions before removing the plaintext copy.
> ```

</details>

<details>
<summary>Read the first result after losing VERIFIED.json · pipe · exit 0</summary>

Standard output

> ```text
> cedar: Saved record (read only)
> applied (final receipt): restore rehearsal for notes (latest local receipt at
> review)
> Final receipt 2027-01-02T04:03:19Z
>
> Warning: Incomplete staging attempt
> Plaintext present without VERIFIED.json. Writing or verification may have
> stopped.
> Snapshot ID
> <digest-or-id>
> Recorded plaintext path
> /var/lib/stacksmith/recovery/notes/restore-111111111111-<stage-1>/notes.tar.gz
> Expected verification file
> /var/lib/stacksmith/recovery/notes/restore-111111111111-<stage-1>/VERIFIED.json
> Warning: Preserve the evidence. Do not import or delete files from this attempt.
> Add --verbose for the original review.
> ```

</details>

<details>
<summary>Read the intact second result · pipe · exit 0</summary>

Standard output

> ```text
> cedar: Saved record (read only)
> applied (final receipt): recovery on a replacement host for notes
> Snapshot ID
> <digest-or-id>
> Final receipt 2027-01-02T04:03:19Z
>
> Complete plaintext archive
> The archive checksum matches VERIFIED.json.
> Archive SHA-256
> <digest-or-id>
> Recorded plaintext path
> /var/lib/stacksmith/recovery/notes/restore-111111111111-<stage-2>/notes.tar.gz
> Verification file
> /var/lib/stacksmith/recovery/notes/restore-111111111111-<stage-2>/VERIFIED.json
> Compare the app, snapshot and checksum with the independent backup receipt. Stop
> on any mismatch.
> Import only in isolation. Check the restored data and permissions before
> removing the private plaintext copy.
> Add --verbose for the original review.
> ```

</details>

In a [separate Portainer recovery](../tests/server-commands.py),
the first archive lacks a Portainer database. The operator checks
the failed attempt, then stages a different snapshot. Both runs use
a substitute backup repository. Neither imports data.

<details>
<summary>backup portainer --plan with missing settings · 44 columns · exit 1</summary>

Standard error

> ```text
> No recovery settings. Check the app ID.
> Expected file
> /etc/stacksmith/recovery/portainer.json
> If backups should exist, check the mount and
> restore the original settings and password.
> Do not initialize a repository there.
> For a new repository only
> https://github.com/j2-ms/stacksmith/blob/main/internal/recovery/README.md#provision-once
> ```

</details>

<details>
<summary>Attempt to stage an incomplete Portainer archive · pipe · exit 1</summary>

Standard error

> ```text
> cedar: recovery on a replacement host for portainer stopped
> Incomplete recovery archive. Do not use without VERIFIED.json.
> Do not replay this change.
> sudo stacksmith work <digest-or-id>
> ```

</details>

<details>
<summary>Read the failed Portainer attempt · pipe · exit 0</summary>

Standard output

> ```text
> cedar: Saved record (read only)
> Warning: failed: recovery on a replacement host for portainer
> <digest-or-id>
> Snapshot ID
> <digest-or-id>
> Final receipt 2027-01-02T04:03:29Z
>
> Warning: Incomplete staging attempt
> Plaintext present without VERIFIED.json. Writing or verification may have
> stopped.
> Recorded plaintext path
> /var/lib/stacksmith/recovery/portainer/restore-111111111111-<stage>/portainer.tar.gz
> Expected verification file
> /var/lib/stacksmith/recovery/portainer/restore-111111111111-<stage>/VERIFIED.json
> Warning: The operation remains unresolved. Compare the journal and private files
> with the independent backup receipt. Do not replay it.
> Warning: Do not import or delete files from this attempt.
> Add --verbose for the original review.
> ```

</details>

<details>
<summary>Stage the independently selected Portainer archive · pipe · exit 0</summary>

Standard output

> ```text
> cedar: Private plaintext archive ready for portainer
> Live data is unchanged.
> /var/lib/stacksmith/recovery/portainer/restore-222222222222-<stage>/portainer.tar.gz
> Compare VERIFIED.json with your independent backup receipt
> /var/lib/stacksmith/recovery/portainer/restore-222222222222-<stage>/VERIFIED.json
> Snapshot ID
> <digest-or-id>
> Archive SHA-256
> <digest-or-id>
> Stop on any mismatch. Import only in isolation. Check the restored data and
> permissions before removing the plaintext copy.
> ```

</details>

<details>
<summary>Check the completed Portainer attempt · pipe · exit 0</summary>

Standard output

> ```text
> cedar: Saved record (read only)
> applied (final receipt): recovery on a replacement host for portainer
> Snapshot ID
> <digest-or-id>
> Final receipt 2027-01-02T04:03:29Z
>
> Complete plaintext archive
> The archive checksum matches VERIFIED.json.
> Archive SHA-256
> <digest-or-id>
> Recorded plaintext path
> /var/lib/stacksmith/recovery/portainer/restore-222222222222-<stage>/portainer.tar.gz
> Verification file
> /var/lib/stacksmith/recovery/portainer/restore-222222222222-<stage>/VERIFIED.json
> Compare the app, snapshot and checksum with the independent backup receipt. Stop
> on any mismatch.
> Import only in isolation. Check the restored data and permissions before
> removing the private plaintext copy.
> Add --verbose for the original review.
> ```

</details>

## Agent rollout after a lost reply

The [coordinator test](../tests/rollout-commands.py) uses a loopback
Portainer fixture and simulated SSH. The first Agent changes in the simulation,
but the reply is lost. The operator checks the saved state, verifies that Agent
without repeating the change, then reviews and approves the next one.
The final status command reads the saved result without contacting hosts.

<details>
<summary>Check the lost reply · pipe · exit 0</summary>

Standard output

> ```text
> Saved Agent rollout: check before continuing
> Warning: Change unconfirmed on spark. Do not repeat it.
> Check saved work and the journal on the original Agent host first.
> sudo stacksmith work <digest-or-id>
> /var/lib/stacksmith/operations.jsonl
> Selected inventory
> /run/fixture/selected fleet.yml
> Inventory and settings match. No hosts contacted.
> Portainer Server version: 2.33.3
>
> spark (first Agent), environment 3
> Previous image: portainer/agent:2.33.2
>
> On the coordinator, verify without repeating the change
> sudo stacksmith rollout resume --inventory '/run/fixture/selected fleet.yml'
> ```

</details>

<details>
<summary>Verify the first Agent · pipe · exit 0</summary>

Standard output

> ```text
> Agent rollout: ready for the next review
> Portainer Server version: 2.33.3
> 1 verified: spark
>
> After checking Portainer, review the next batch
> sudo stacksmith rollout next --inventory '/run/fixture/selected fleet.yml'
>
> To stop here, check the saved rollout
> sudo stacksmith rollout status --inventory '/run/fixture/selected fleet.yml'
> ```

</details>

<details>
<summary>Verify the first Agent --verbose · pipe · exit 0</summary>

Standard output

> ```text
> Agent rollout: ready for the next review
> Portainer Server version: 2.33.3
>
> Verified spark
> 2 Jan 2027, 04:03:35 UTC
> Container ID: <digest-or-id>
> Host plan ID: <digest-or-id>
>
> After checking Portainer, review the next batch
> sudo stacksmith rollout next --inventory '/run/fixture/selected fleet.yml'
>
> To stop here, check the saved rollout
> sudo stacksmith rollout status --inventory '/run/fixture/selected fleet.yml'
> ```

</details>

<details>
<summary>Review the next Agent · pipe · exit 0</summary>

Standard output

> ```text
> Agent rollout: review this batch
> Match Agents to Server version: 2.33.3
> Agent replacement may briefly interrupt management. Applications and timers
> remain untouched. Verify each agent from Portainer before advancing.
>
> ash, environment 4
> Previous image: portainer/agent:2.33.2
> 1 verified: spark
>
> After independent approval, start replacements now without another prompt
> sudo stacksmith rollout approve:<digest-or-id> --inventory '/run/fixture/selected fleet.yml'
>
> Or stop this rollout without contacting Agents. Unused reviews stay on the Agent
> hosts
> sudo stacksmith rollout discard:<digest-or-id> --inventory '/run/fixture/selected fleet.yml'
> ```

</details>

<details>
<summary>Approve the next Agent · 44 columns · exit 0</summary>

Standard output

> ```text
> Agent rollout complete
> Portainer Server version: 2.33.3
> 2 verified: spark, ash
> Confirm the environments in Portainer.
> ```

Standard error

> ```text
> Running apply over SSH on ash...
> ```

</details>

<details>
<summary>Check the saved outcome · pipe · exit 0</summary>

Standard output

> ```text
> Saved Agent rollout complete
> Selected inventory
> /run/fixture/selected fleet.yml
> Inventory and settings match. No hosts contacted.
> Portainer Server version: 2.33.3
> 2 verified: spark, ash
> Confirm the environments in Portainer.
> ```

</details>
