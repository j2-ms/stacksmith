# Stacksmith releases

| Task | Instructions |
| --- | --- |
| Manage a Linux host | [Windows, macOS or Linux](../README.md#manage-a-linux-host-from-your-workstation) · [Migrate older commands](operators.md#first-look-before-installation) |
| Install a Linux build | [First install](#first-install) · [Find the active copy](#find-the-active-copy) · [First check](#first-check) |
| Replace an installed CLI | [Before upgrading](#before-upgrading) · [Update the CLI](#update-the-cli) · [Try one candidate](#try-one-cli-candidate) |
| Connection lost or new CLI broken | [Check offline and recover](#interruption-and-rollback) · [Check the files manually](#check-the-installed-file) |
| Retire or return | [Uninstall the CLI](#uninstall-the-cli) · [Interrupted work](#reconcile-interrupted-work-before-removal) · [Verify removal and reinstall](#verify-removal-and-reinstall) |
| Review assets or ask for help | [Operator verification](#operator-verification) · [Troubleshooting](#troubleshooting) · [Report a problem](#report-a-problem) |

Use the instructions linked from the [release page](https://github.com/j2-ms/stacksmith/releases) for your version. Keep this guide and your review record somewhere available **without the installed CLI**.

## First install

On the **Linux machine that will run the CLI**, use an authorized administrator account with sudo. Installation adds `/usr/local/bin/stacksmith` (root-owned, 0755). Releases with offline recovery also install `/usr/local/bin/stacksmith-recover` from the verified installer. This separate command works after a disconnect without the internet or a working CLI. Installation starts no services and leaves Docker, workloads, timers, credentials and configuration alone. An existing CLI path, even a broken symlink, blocks installation. [Check which copy runs](#find-the-active-copy) before considering an update.

Have trusted Bash, GNU coreutils, `cmp`, `/usr/bin/curl`, CA certificates and Python 3.10+ on Linux x86_64 or aarch64. Use protected system paths and a local filesystem with free space, hard links and directory sync. Allow HTTPS to GitHub's public API, raw files, release assets and Sigstore trust metadata. The installer needs no login, Git, Go, checkout or system-wide Cosign. For the older updater see [system Cosign for v0.3.0](#system-cosign-for-v030).

From a trusted copy of these instructions, run this [README command](../README.md#install-the-cli) in a terminal.

```bash
sudo /bin/bash -pec 'PATH=/usr/bin:/bin; f=$(mktemp /root/ss.XXXXXXXX); trap "rm -f $f" EXIT; curl -qfsm60 --max-filesize 65536 -o "$f" https://raw.githubusercontent.com/j2-ms/stacksmith/main/scripts/start 2>/dev/null || { echo "Check curl and GitHub access" >&2; exit 1; }; echo "3dbcf68579315df79baeb2c27624ccb001beaf41be4edef37e82ec1a02eed68e  $f" | sha256sum -c --quiet -; /bin/bash -p "$f" --start'
```

**Published stable** trusts the Stacksmith publisher to select the release. The launcher cross-checks GitHub's latest full release against the published list and resolves its exact tag to a full commit. It rejects ambiguous refs, conflicting records and a selection below v0.4.0. It cannot detect a consistent replay of all public history above that floor. The workflow signature identifies a build. It cannot tell you who authorized publication. Use [strict selection](#strict-selection) if your organization approves each revision independently.

1. The command checks the [launcher](../scripts/start) against a SHA-256 digest **before it runs**. This fixed launcher selects the published stable release each time. A new release needs no change to the command. Get the command from a trusted source. Someone who can replace both the instructions and the digest could replace the launcher.
2. Check the version, Linux architecture, commit and destination. Type `install` once to continue. Enter or EOF cancels. A change to the stable selection at recheck stops this run.
3. The launcher checks for a suitable, protected system [Cosign](https://docs.sigstore.dev/cosign/system_config/installation/). Otherwise it downloads the official Linux binary for this architecture (about 150 MB) into a private temporary directory under `/root`. It checks a SHA-256 pin from the launcher before making the file executable. No system tool or package changes. The temporary binary is removed on completion, a handled interruption or failure.
4. Cosign verifies `install.sh` and its bundle against GitHub's OIDC issuer, Stacksmith's release workflow, the manual trigger, selected tag and exact commit **before the installer executes**. The signed installer verifies both Linux binaries and `SHA256SUMS` against that revision. It recomputes and compares the entire list before the launcher runs the native version probe. Failed verification stops the installation.
5. The installer tests the offline recovery tool before installing the CLI. Releases through v0.6.0 lack this step. On reinstall it reuses an identical protected tool. If it recognizes an [earlier tool](#keep-an-independent-review), type `details` to check the proposed replacement, digest and retained path. Type `replace` to approve that change or press Enter to stop installation. An unknown or unsafe file stops the installer.
6. Expect the selected version, installed path and a [first check](#first-check). A failure can leave the verified recovery tool in place. If directory sync fails, the CLI may also be present. [Compare it without running it](#check-the-installed-file) before continuing.

## Save the recovery tool

Use this manual check for **v0.4.0 or earlier**, removal or independent verification. For updates from **v0.5.0 and v0.6.0**, [prepare the first update](#prepare-the-first-update) instead. Later updaters prepare recovery automatically.

Save this guide privately off-host. Run the following on the target. Review the selected stable installer and type `save`. This verifies and saves only `install.sh` and its bundle under a new private directory in `/root`. It leaves the installed CLI alone.

```bash
sudo /bin/bash -pec 'PATH=/usr/bin:/bin; f=$(mktemp /root/ss.XXXXXXXX); trap "rm -f $f" EXIT; curl -qfsm60 --max-filesize 65536 -o "$f" https://raw.githubusercontent.com/j2-ms/stacksmith/main/scripts/start 2>/dev/null || { echo "Check curl and GitHub access" >&2; exit 1; }; echo "3dbcf68579315df79baeb2c27624ccb001beaf41be4edef37e82ec1a02eed68e  $f" | sha256sum -c --quiet -; /bin/bash -p "$f" --start --save'
```

For an independently approved release add `--strict` after `--save` inside the final quote. Recovery requires a v0.3.0 or newer installer. A v0.4.0 verifier can check earlier releases and plans. Keep the printed directory and a protected copy of its contents. At review, save the host, tag, commit, full plan ID, original SHA-256, proposed SHA-256 for updates and recovery path independently. The [offline check](#check-the-installed-file) needs neither network access, Cosign nor a working CLI.

## Strict selection

Use an **independently approved** `vX.Y.Z` tag and full lowercase 40-character commit SHA. Copying both from the same release page provides no independent approval. Obtain the pair from your organization's trusted review record, separately from the download. Strict selection skips automatic discovery and binds every signature check to exactly those values. A missing input or mismatch stops the operation.

```bash
sudo /bin/bash -pec 'PATH=/usr/bin:/bin; f=$(mktemp /root/ss.XXXXXXXX); trap "rm -f $f" EXIT; curl -qfsm60 --max-filesize 65536 -o "$f" https://raw.githubusercontent.com/j2-ms/stacksmith/main/scripts/start 2>/dev/null || { echo "Check curl and GitHub access" >&2; exit 1; }; echo "3dbcf68579315df79baeb2c27624ccb001beaf41be4edef37e82ec1a02eed68e  $f" | sha256sum -c --quiet -; /bin/bash -p "$f" --start --strict'
```

Enter the tag and commit, review the exact target and type `install`. This path supports earlier releases as well. A signature from a different commit never counts as a match.

## Prepare the first update

**Start here if the installed CLI is v0.5.0 or v0.6.0.** Read the [compatibility notes](#before-upgrading) and keep any installer you already saved. The installed CLI controls replacement. Prepare recovery while it still works.

In a private terminal on the original Linux host, run `sudo stacksmith work`.
Preparation stops for any unused review or uncertain outcome. Finish authorized
work or let unused reviews expire after 15 minutes. Investigate uncertain
outcomes on the host before proceeding. Waiting cannot resolve a missing receipt.

If you already have a verified `stacksmith-recover` from a previous installation, use `sudo stacksmith-recover prepare` instead of downloading it again. Otherwise run the following once from a trusted copy of the instructions. The command downloads the original recovery tool from a fixed commit and checks its SHA-256 before running it. If verification fails, stop and [report the problem privately](../SECURITY.md). Never bypass the check or replace a newer tool with an older download.

The tool checks the installed executable against the published Linux digests. It uses the **installed** updater to check the release, signatures and checksums. It saves the review and tests a protected copy of the previous CLI. Existing backups, services and setup stay in place.

```bash
sudo /bin/bash -pec 'PATH=/usr/bin:/bin; f=$(mktemp /root/ss.XXXXXXXX); trap "rm -f $f" EXIT; curl -qfsm60 --max-filesize 65536 -o "$f" https://raw.githubusercontent.com/j2-ms/stacksmith/08ab1d0d0c6b9709478d680a5a5edbefd9f06b90/scripts/recover 2>/dev/null || { echo "Check curl and GitHub access" >&2; exit 1; }; echo "4e9b766893f7e73aa8f0e04e9d0124f636c4eb03b85f7fc6015d57971c75a520  $f" | sha256sum -c --quiet - || { echo "Could not verify the recovery tool. Stop and report this privately." >&2; exit 1; }; /bin/bash -p "$f" prepare'
```

1. Type `prepare` to save recovery and check for an update. Enter cancels. If already current, stop here and use `sudo stacksmith-recover prepare` when a newer version is available. Otherwise wait for **Recovery ready**. A failed preparation leaves the installed CLI in place. Check `sudo stacksmith work` and resolve the cause. An unused review alone does not prove recovery. If you cannot confirm **Recovery ready** for its exact ID, let it expire and prepare again.
2. Run `sudo stacksmith-recover export` privately. [Save the row matching the full update ID off-host](#keep-an-independent-review) before approval.
3. Run **`stacksmith resume`** and choose that exact update. Allow the recheck, then decide separately whether to replace the CLI. Enter defers. The update plan expires 15 minutes after creation. If it expires, prepare again.
4. After a disconnect, start with **`sudo stacksmith-recover`**. [Check the result](#interruption-and-rollback) even if the new version cannot start. After a confirmed update, check `stacksmith --version` and repeat `stacksmith status` on the same host.

For strict selection append `--tag TAG --commit SHA` after `prepare` inside the last quote. For an approved trial from v0.6.0 use `--candidate TAG` there instead. For an installed recovery tool, append the same arguments to `sudo stacksmith-recover prepare`. Use only an independently approved stable revision or a specific eligible trial. Earlier versions need [manual recovery](#save-the-recovery-tool) and their [original update instructions](#update-the-cli).

## Keep an independent review

**On v0.7.0 or v0.7.1**, save the review privately off-host before
approving. If the updater offers to install or replace the recovery tool,
save the full review shown, including the tool’s SHA-256. Otherwise use
`sudo stacksmith-recover export` in another terminal and save the matching
row. Type `details` at the update prompt if you need the full ID.

**On v0.8.0 or later**, Stacksmith saves the exact review automatically,
even when the offline tool is missing. The protected copy is independent
of the saved task and journal. No transcript is needed. Find it in
`/var/lib/stacksmith/cli-recovery/ID.v2` using the full 64-character
review ID. Older v1 reviews use `.json`. Leave the originals in place.

If you need a separate off-host record **before** installation, start
with `stacksmith update cli --plan`. Use the full ID in the apply command
to locate the matching file. Secure it in approved private storage. It
includes both CLI hashes, the previous path and any recovery tool change.
Local files cannot prove what someone with root access may have changed.

**If the recovery tool changes**, check the proposed installation or
replacement. This updater recognizes the exact protected
[original download](#prepare-the-first-update) and the tool shipped in
v0.7.0 and v0.7.1. It saves the approved predecessor under
`/usr/local/bin/stacksmith-recover.previous-<digest>` and tests the new
tool before replacing the CLI. An unexpected file, conflicting saved
copy or changed installation stops the update. If an older helper cannot
export a newer review, use the saved review file.

**After a disconnect**, the tool may have changed while the old CLI is
still active. Use [the offline check](#interruption-and-rollback). If the
selected ID belongs to an earlier update, compare the new review with the
private journal and [saved installer](#check-the-installed-file). Never
infer success from the tool's presence or run a retained helper in place
of the installed one.

**With the current tool installed**, `sudo stacksmith-recover export`
prints one JSON line per update with the host, versions, source commit,
full ID, both CLI digests and previous path. From a trusted workstation
with authorized noninteractive sudo, replace the fictional SSH destination.

```sh
(
  umask 077
  copy=$(mktemp ./stacksmith-reviews.XXXXXXXX) &&
    ssh operator@compute 'sudo -n /usr/local/bin/stacksmith-recover export' > "$copy" &&
    printf 'Saved reviews in %s\n' "$copy"
)
```

Check for successful completion and a row matching the full ID. If sudo
needs a terminal, have the administrator transfer the saved file privately.
For older reviews use the [manual procedure](#check-the-installed-file).
Stop on a discrepancy.

## Find the active copy

On Linux, these examples assume `stacksmith` runs the verified, root-owned file at `/usr/local/bin/stacksmith`. If you are unsure which copy Bash will run, clear its cached paths and check the search order.

```bash
hash -r
type -a stacksmith
```

The installed file should appear first. Resolve unexpected aliases, functions or PATH entries before running the CLI. Once you recognize the file, use `stacksmith -v` to identify a recent version. Older clients also accept `stacksmith --version`. Never overwrite an unexplained installation.

**Sudo can use a different search path.** If you are unsure which copy `sudo stacksmith` would run, [ask sudo to list the command](https://man7.org/linux/man-pages/man8/sudo.8.html) without starting Stacksmith.

```sh
sudo -l -- stacksmith
```

Expect `/usr/local/bin/stacksmith`. Use `sudo stacksmith` only if sudo searches trusted directories and selects that verified file. If the path differs, no command appears or sudo denies the check, ask the host administrator to check `secure_path` and your permissions before continuing. Check scheduled jobs separately.

## First check

**Disconnected during an update?** [Check the installed file offline](#interruption-and-rollback)
before starting Stacksmith. For an interrupted removal, [check the removal
record](uninstall.md#check-a-disconnect-without-stacksmith).

Run `stacksmith` to see the installed version and common tasks. On a new
host or to continue setup, use [`stacksmith setup`](bootstrap.md#guided-server-setup).
After a [CLI reinstall](#verify-removal-and-reinstall), use `stacksmith resume`
to find earlier work. For a read-only inspection, start as your usual user.

```sh
stacksmith status
```

Look for the hostname and inventory coverage. **Exit 2** can mean your account could not read Docker or private journals. Ask the host operator to check locally. Avoid granting Docker access just to complete the report.

From a workstation, sign in to the target Linux host as usual and run
`stacksmith doctor` there. To check several installed hosts, use an
[SSH inventory](operators.md#inspect-a-fleet). See the [migration guide](operators.md#first-look-before-installation)
for retired commands and their exit codes.

## System Cosign for v0.3.0

The [v0.3.0 launcher](https://github.com/j2-ms/stacksmith/blob/v0.3.0/scripts/start) and **installed v0.3.0 updater** still require a system copy. The older updater cannot use a pin shipped inside a proposed update. Keep its trusted copy for both plan and apply. After upgrading to v0.4.0, you can leave it in place.

A successful `cosign version` in your ordinary shell can be misleading. A Go install usually puts a user-owned executable under `~/go/bin`. The v3.1.7 ARM64 Debian package can put a symlink at `/usr/bin/cosign`. The v0.3.0 launcher resets PATH and requires a protected, root-owned **regular executable**. Changing your personal PATH cannot fix either case. Check the actual path and permissions before acting.

```bash
type -a cosign
sudo /bin/bash -pc '
  PATH=/usr/local/bin:/usr/bin:/bin
  tool=$(type -P cosign) || { echo "No system Cosign found"; exit 1; }
  stat -c "%n %F uid=%u mode=%a" "$tool"
  mode=$(stat -c %a "$tool") || exit 1
  [[ -x $tool && -f $tool && ! -L $tool && $(stat -c %u "$tool") == 0 ]] &&
    (( (8#$mode & 06022) == 0 )) || { echo "Unsuitable system executable"; exit 1; }
'
```

If a suitable tool is absent, ask the authorized system administrator to review the following standalone example for [Cosign v3.1.7](https://github.com/sigstore/cosign/releases/tag/v3.1.7). Use the pins from this trusted guide. The example checks the architecture and digest before creating a new root-owned executable under `/usr/local/bin`. It leaves package files under `/usr/bin` alone. A local executable there can take precedence over a packaged one. Check for other callers before proceeding. If the local name is taken, stop and consult its owner.

```bash
sudo /bin/bash -p <<'BASH'
set -euo pipefail
export PATH=/usr/bin:/bin
umask 077
for parent in / /usr /usr/local /usr/local/bin; do
  [[ -d $parent && ! -L $parent && $(stat -c %u "$parent") == 0 ]]
  mode=$(stat -c %a "$parent")
  (( (8#$mode & 0022) == 0 ))
done
destination=/usr/local/bin/cosign
[[ ! -e $destination && ! -L $destination ]] || { echo "Local name already in use"; exit 1; }
case $(uname -sm) in
  'Linux x86_64')
    arch=amd64
    pin=51c91de4d1a42872db0067b48518175e8cb08f6c1d53c21bdc8cb1c552f53afe ;;
  'Linux aarch64'|'Linux arm64')
    arch=arm64
    pin=c84ae4e7cf6e53144927a255cc74f160d737d916332d2e78eec681ec33b90977 ;;
  *) echo "Unsupported platform"; exit 1 ;;
esac
stage=$(mktemp -d /usr/local/bin/.cosign.XXXXXXXX)
trap 'rm -rf -- "$stage"' EXIT
curl -q --proto '=https' --proto-redir '=https' --fail --silent --location \
  --connect-timeout 15 --max-time 180 --max-filesize 201326592 \
  --output "$stage/cosign" "https://github.com/sigstore/cosign/releases/download/v3.1.7/cosign-linux-$arch"
printf '%s  %s\n' "$pin" "$stage/cosign" | sha256sum -c -
chown 0:0 "$stage/cosign"
chmod 0755 "$stage/cosign"
sync "$stage/cosign"
ln -T -- "$stage/cosign" "$destination"
sync /usr/local/bin
BASH
```

Repeat the path check. Expect `/usr/local/bin/cosign`, a regular file owned by UID 0 with mode 755. Confirm the version with `/usr/local/bin/cosign version`. If the link or sync fails, check the destination before acting again. Do not overwrite an existing path or a package-managed tool.

## Before upgrading

**Lost the connection during a CLI update?** Run `sudo stacksmith-recover`
on the original host and [check the result offline](#interruption-and-rollback)
before starting Stacksmith.

Check the installed version with `stacksmith -v` (`stacksmith --version` on
older clients). Read the proposed version’s compatibility notes. On v0.3.0
and newer, `sudo stacksmith work` shows [recent and unfinished work](work.md).
Finish approved work, check outstanding plans, the private operation journal,
maintenance transactions and any [rollout](../internal/rollout/README.md#recovery).
Pause competing operators and reconcile missing receipts first. Confirm space
and hard-link support on the installation filesystem. Keep the last known-good
executable through your rollback window and until the replacement has passed
a meaningful check.

Use [one-time preparation](#prepare-the-first-update) on v0.5.0 and v0.6.0, [manual recovery](#save-the-recovery-tool) on earlier versions and [automatic recovery](#update-the-cli) on later versions. Check how your version [keeps a separate review](#keep-an-independent-review).

On v0.7.0 or later, run `stacksmith update cli --plan` to preview without
installing. Starting a CLI update invalidates earlier previews. Request
fresh ones for any changes you still need.

**On v0.7.0 or v0.7.1**, the installed updater asks before replacing the
CLI. [Save the review](#keep-an-independent-review) before approving.
The updater keeps its own recovery tool. If the tool is missing or is the
[original download](#prepare-the-first-update), the review includes
installing the updater’s copy.

**With v0.8.0 or later installed**, `stacksmith update` in a local terminal
can [install a routine stable update](#update-the-cli) without another
question. Stacksmith asks before replacing an older recovery tool and
keeps the old copy. New installations already include the current tool.

**Scripts moving to v0.8.0 or later.** Use [`--json`](operators.md#agent-contract)
instead of matching prompts or progress text. Plans remain v2 and receipts
remain v1. A [saved check](work.md#scripts) that found no change can appear
in History while its ID is still `unused`. Every erasure preview, including
with `--json`, leaves a [private inventory](uninstall.md#save-an-independent-record)
even after discard. Interrupting the signed installer’s `--offline` check
with Ctrl+C exits 130.

**Crossing v0.7.0 from an earlier version.** [Replace pre-install SSH probes](operators.md#migrate-pre-install-scripts)
in scripts before the update. Finish any Agent rollout first. Update workstations,
rollout coordinators and scripts before requesting [v2 plans](work.md#scripts)
from upgraded hosts. Older clients reject those plans. After the update,
check earlier work with `sudo stacksmith work` and request fresh plans for
any changes you still need.

**Before rolling back from v0.6.0.** Guided setup can save `browserDevices` and `accessHost` in `bootstrap.yml`. Earlier CLIs cannot read a file containing these fields. Preserve the file and use a compatible CLI. Never discard device checks to make an older version read the file. Replacing the executable leaves installed access rules in place.

**Before returning to v0.6.0 or earlier.** These versions cannot read v2 reviews or discard records. Even an unused or discarded preview saved by another operator can make `work` report uncertainty and stop first-update preparation. Check for newer reviews before deciding. An executable-only restore keeps the records. If you need to manage that work, use a compatible CLI. Never remove evidence to make an older reader proceed.

**A strict downgrade from a CLI that writes v2 reviews** saves a v2 review for the downgrade itself. Even on a host with no other saved work, v0.5.0 and v0.6.0 will report uncertainty in `stacksmith work` and block `sudo stacksmith-recover prepare`. Use a compatible CLI to manage saved work and review updates. If you already downgraded, [check the update offline](#interruption-and-rollback) before considering a separate restore of the previous CLI.

**Before returning to v0.7.0 or v0.7.1**, account for the newer recovery
tool. Both versions refuse to update the CLI or erase data with an
unrecognized helper. Keep the newer tool and previous executable for an
[offline restore](#interruption-and-rollback). Never downgrade a
verification tool to bypass its checks.

### Migrate service commands from v0.4.0

Running `stacksmith` by itself now prints the version and common tasks, even when you redirect its output. If a script relied on the old implicit host check, name it explicitly with `stacksmith status`. For structured results, use `stacksmith status --json`. Existing `stacksmith --json` calls still return status.

In **v0.5.0**, bare `stacksmith update` means the installed CLI in a local Linux terminal. An ambiguous local `update --plan`, redirected `update` or `update --json` stops with migration help. Update scripts before changing the executable.

| Intended change | Preview as an administrator |
| --- | --- |
| Previous routine Traefik or Agent maintenance | `sudo stacksmith plan update` |
| Portainer Server only | `sudo stacksmith update server --plan` |
| One-time upgrade of managed services on this host | `sudo stacksmith upgrade --plan` |
| Installed CLI only | `sudo stacksmith update cli --plan` |

Named-host routine previews retain their service target. A one-time [service upgrade](../internal/maintenance/README.md#actions) accepts no remote or fleet selection. Leave rollout coordination on its coordinator. A Server upgrade requires a [backup receipt with the matching Portainer instance ID](../internal/recovery/README.md#operation-and-verification). Keep v0.4.0 receipts for recovery and make a separately reviewed backup with v0.5.0 before replacing that Server. Newer service and backup records may contain evidence older CLIs cannot interpret. Keep compatible tools and the original receipts for recovery. Replacing the CLI never rolls back service images or a database.

## Try one CLI candidate

Start from an existing installation of the **latest signed stable CLI** with trial support (v0.6.0 or later). Both the stable release and the candidate must be immutable. Use the [ordinary update](#update-the-cli) to get that support first. A trial needs its own authorization for this host. It replaces only the CLI. No subscription, extra host or source checkout is needed.

**Check who else runs this CLI.** While the candidate is installed, every new call to `/usr/local/bin/stacksmith` uses it. Choose a host where a failed [Docker filter](bootstrap.md#filter-only-and-partial-failures) start, missed [observer report](../contrib/observer/README.md) or failed scheduled job is acceptable. Check those callers after installation and again after any rollback. Neither change restarts a running process, so a filter already running the candidate can keep using it after rollback.

[Finish pending work](#before-upgrading). Keep this guide available offline. Check that the proposed release explicitly preserves compatibility with your stable version, including settings, plans and journals. If that is uncertain, skip the trial.

**On a slow connection**, a trusted [system Cosign](#system-cosign-for-v030) saves two large downloads per check. Otherwise the updater can download temporary Cosign once for stable and once for the candidate, then repeat both at apply. Each trial check allows up to seven minutes. New reviews have no decision deadline. A v0.6.0 review still expires after 15 minutes including checks. Prepare again if it expires.

**From v0.6.0**, use the [one-time preparation](#prepare-the-first-update) with `--candidate TAG`. Check for **Recovery ready**, export the matching review and keep it privately with this guide. Run `stacksmith resume`, select the exact saved update and allow its recheck. The older CLI tells you to save the recovery tool and an offline guide. Keep any installer you saved. The separate preparation already tested your protected copy of v0.6.0. Before approving, compare the candidate inventory, both hashes and previous path with your records. Stop if they differ.

Choose only a candidate whose saved work remains readable on your stable CLI. The old client can run the trial procedure and still be unable to read a newer review saved during the trial. A release that writes v2 reviews cannot make that compatibility promise to v0.6.0.

**With automatic recovery**, replace this fictional version with the exact prerelease tag in your usual local terminal.

```sh
stacksmith update cli --candidate v1.2.4
```

1. Check the host, versions, commit and compatibility warning. Type `details` for the hashes, release ID and candidate inventory. The [private review](#keep-an-independent-review) retains the evidence. Enter defers the change. Use [resume](work.md) to check it again. Answer **y** only when ready. For a separate preview use `--plan`. The saved request includes `candidate: true`.
2. After success, [check the active copy](#find-the-active-copy), run `stacksmith status` and `sudo stacksmith work`, and confirm the same services, settings and receipts are usable. Record any problem privately. This checks a returning operator's experience. First use needs [a separate trial](../CONTRIBUTING.md#try-it-with-a-new-operator).

The installed verifier checks the stable binary against the signed release, then all six candidate files and their bundles. The [candidate check](../scripts/candidate.py) requires the newest published version, a [GitHub immutable prerelease](https://docs.github.com/en/code-security/concepts/supply-chain-security/immutable-releases) on the current main commit, and a compatibility declaration in that exact revision. The declaration is the publisher's promise that the stable CLI can still read the data. It cannot prove how new code behaves. No candidate runs during review. Approval rechecks the installation, publication and inventory under the host lock. Before replacement the updater syncs the recovery copy and checks that it starts.

**If the connection drops, the release is withdrawn or the CLI won't start**, [check this host offline](#interruption-and-rollback). For an earlier update without the standalone tool, use the [saved, verified installer](#check-the-installed-file). Never replay the plan.

- **If you lost the SSH reply** but the `applied` receipt agrees with the files, a [separate restore](#interruption-and-rollback) can bring back the verified stable binary without starting the candidate or using the network. After confirming the rollback, you can review a still-available candidate again. It needs a new plan and approval.
- **If the final receipt is missing** and you find only a consumed marker or a `started` entry, stop. Even if the candidate is live, the rollback check refuses the change and another trial stays blocked. Preserve both executables and the journal, then [seek help](#report-a-problem). `--reconciled` applies only to removal.

GitHub [allows 60 anonymous API requests per hour per source IP](https://docs.github.com/en/rest/using-the-rest-api/rate-limits-for-the-rest-api). **After stable support is installed**, the [scripted test](../tests/cli-release.py) allows up to 52 requests to save the recovery tool, preview a candidate, resume and apply. That budget assumes lightweight tags and one page of releases. A stable install or upgrade can use part of the same quota. Annotated tags, extra pages, retries and others sharing your IP can use more. If a lookup fails, verification stops before replacement. If rate limited, wait for the reset and review a fresh plan if the previous one expired.

Ordinary installs and updates ignore prereleases. While the installed candidate is ahead of stable, `stacksmith update` refuses a downgrade, even after withdrawal. Promotion keeps the same files and numeric version, so the next check reports a match. A newer stable version follows the installed updater's rules. A correction needs a new version. The version string alone cannot tell you publication status.

**Strict pins and older clients.** From v0.6.0 the installed updater also checks GitHub's published status for a pinned target **newer than v0.6.0**. Missing metadata or a prerelease blocks that update. The tag and commit still come from your independent approval. Earlier targets keep the original checks. v0.4.0 and v0.5.0 skip prereleases during automatic selection and lack the trial checks. Older clients and the fixed first-install launcher can take numeric prereleases through [strict selection](#strict-selection). Never use those paths to start a trial.

## Update the CLI

**On v0.5.0 or v0.6.0**, [prepare the first update](#prepare-the-first-update) and use `stacksmith resume`. The installed version controls this step. **On v0.4.0 or earlier**, [save the recovery tool](#save-the-recovery-tool) first and use the instructions for your version below.

**With v0.7.0 or later installed**, use a private Linux terminal. For
a preview only, run `stacksmith update cli --plan`. Choose a saved preview
in [`stacksmith resume`](work.md#continue-a-task) or start a new update
with the command below. v0.7.0 and v0.7.1 still ask before every replacement.
[Save the review](#keep-an-independent-review) before approving on those versions.

```sh
stacksmith update
```

This checks the installed path and compares the published version before asking for administrator access. A version match ends the check without downloading binaries or saving a plan. It cannot establish the provenance of the installed bytes. Use the [file checks](#check-the-installed-file) if you are unsure. A newer local version, unknown build or unavailable metadata stops the stable update. Check the selected copy and the published release before trying again.

**With v0.8.0 or later installed**, the interactive request authorizes one
routine stable replacement. Sudo may ask for access. Authentication
grants no additional permission. Stacksmith rechecks the release, host,
installed executable and recovery tool under the host lock. A different
selection stops the operation. Services stay up.

Stacksmith [keeps a separate review](#keep-an-independent-review), verifies
the signed binaries, checks that the new CLI reports the selected version
and tests the previous copy for recovery. It confirms the installed file
matches the tested one before reporting success. A failure can leave the
recovery tool in place.

**When a choice remains**, check what else would change. Adding or
replacing the recovery tool, affecting saved work, pinning a release and
trying a candidate need a separate decision. Type `details` to inspect the
full evidence. Use `--verbose` for progress and troubleshooting. Answer
`y` at `[y/N]` only if ready. Enter or `n` leaves the review for
[`stacksmith resume`](work.md). Never reuse a consumed ID.

Starting the update retires earlier previews. Finish other work first.
If someone saves a different change during your review, this updater
stops before preparing recovery. A second preview of the same release
cannot redirect an explicit choice to a different ID.

**On v0.4.0**, run `sudo stacksmith` and choose **11**. Enter selects stable. Choose `strict` to supply an independently approved tag and commit. The menu asks for `apply`, a space and the full plan ID. A direct `sudo stacksmith update cli` stops after the preview. The installed version determines which verifier and approval prompt you use.

For the same published stable preview directly, run

```sh
sudo stacksmith update cli --plan
```

Stable selection trusts the publisher. It refuses an older or identical version. The private plan records `publishedStable: true`, the exact tag and commit. Apply rechecks the public release, Git object, revision, bytes, host and installed executable. A changed selection requires a new review. If GitHub's public API is unavailable or rate limited, stop and check connectivity or wait for the limit to reset.

**From v0.3.0 and earlier**, use the [system Cosign check](#system-cosign-for-v030) first. These versions require the separately approved tag and full 40-character commit. On v0.2.0 and v0.3.0 you can use administrator menu **11** with those values. Enter `apply` followed by a space and the separate **full 64-character ID** only after review. For a separate **strict preview** on any version use the following. Both arguments are required together. The first command checks the current copy. The last writes a private plan and leaves the live executable in place.

```bash
(
  set -euo pipefail
  stacksmith --version
  read -r -p 'Approved release tag ' tag
  read -r -p 'Approved commit SHA ' commit
  sudo stacksmith update cli --tag "$tag" --commit "$commit" --plan
)
```

Compare host, current and proposed versions, architecture, source commit, hashes and recovery path. Both planning and apply use the **installed** verifier to fetch and verify the signed binaries and complete checksum list. An installed v0.4.0 verifier uses the same Cosign policy as the launcher. A temporary verifier runs inside the private staging directory under `/var/lib/stacksmith`. Identical bytes are refused. Strict selection can target an older release only with its own approval and compatibility check.

**Upgrading from v0.1.0?** The version check prints JSON. The plan ends with `stacksmith apply --plan <id>`. Copy just the **full 64-character ID** from that line. If v0.1.0 reports `apply requires a plan ID`, check for missing characters or extra text against the approved plan.

**If you stopped at a preview**, review the plan and follow your team's approval process. Stacksmith does not check external approvals. Running the command below starts the change immediately, without a second prompt. Use the same [verified installation](#find-the-active-copy) on the same Linux host. Approvals are single-use. Older v1 plans retain their 15-minute limit. A changed input requires new review.

```bash
(
  set -euo pipefail
  read -r -p 'Approved plan ID ' id
  sudo stacksmith apply --plan "$id"
)
```

A successful update names the installed version. The JSON receipt also
names the previous executable. Both preview and apply support `--json`.
After a lost reply, [check the host offline](#interruption-and-rollback)
before acting. On earlier clients that still need a manual check, use

```sh
stacksmith --version
stacksmith status
```

Plans bind the executable. Discard outstanding approvals made with another binary, including remote plans for a replaced host. Review fresh plans and batch approvals as needed. A rollback never reauthorizes a consumed ID.

## Check the installed file

Stop competing work. Use the [saved, verified installer](#save-the-recovery-tool) from its protected directory in a trusted root Bash session. Neither check starts the installed or downloaded Stacksmith binaries. The online check can download and run pinned Cosign. These checks grant no approval.

**Online**. Enter the independently approved tag and commit for the version you believe is live.

```bash
(
  set -eu
  read -r -p 'Approved release tag ' tag
  read -r -p 'Approved commit SHA ' commit
  /bin/bash -p ./install.sh --check-installed "$tag" "$commit"
)
```

This verifies both signed binaries and the exact signed checksum list, then compares the native file with `/usr/local/bin/stacksmith` byte for byte. A version string alone cannot establish identity. A match leaves startup and filesystem durability unchecked. Check [all six release assets](#operator-verification) separately if needed.

**Offline**. With trusted system Python 3.10 or newer, use the full reviewed plan ID, original digest and replacement digest (or `-` for CLI-only removal).

```bash
/bin/bash -p ./install.sh --offline
```

The offline check takes a shared, nonblocking host lock and compares the live file, recovery copy for an update, saved plan, consumed marker and operation journal. Use a signed installer that supports the review's format. Installers through v0.6.0 can only check earlier v1 reviews. The current signed installer supports v1 and v2 CLI updates and CLI-only removals. It cannot check signatures. Keep the output private.

| Result | Next step |
| --- | --- |
| Applied receipt agrees with the new file or removed path (exit 0) | Confirm this is the intended host and review the service impact. |
| Stopped before dispatch, rename or unlink and the original file is live (exit 2) | The plan is consumed. No interruption needs reconciliation for this ID. Resolve the cause before reviewing a fresh plan. A recovery copy may exist after a stopped update. |
| Review discarded or no start recorded, with the original file still installed (exit 2) | No change is recorded from this review. A discarded review cannot be used again. If you expected an update, confirm the host and ID before acting. |
| Other failed or incomplete operation (exit 2) | The observed old, new or absent path and crash durability are separate facts. A directory sync can fail after rename or unlink. Check the filesystem and [reconcile any interruption](#reconcile-interrupted-work-before-removal). |
| Unknown bytes, unsafe path, conflicting evidence or unavailable check (exit 1) | Stop and preserve the evidence. [Ask for help privately](../SECURITY.md) if needed. |

## Interruption and rollback

**After a disconnect**, return to the original host. Stop competing work and run this read-only check from a fresh terminal.

```sh
sudo stacksmith-recover
```

This works offline even if neither CLI starts. Check that sudo finds `/usr/local/bin/stacksmith-recover`. Compare the host, versions and full ID with your [independent review](#keep-an-independent-review). The tool checks the live file against the reviewed hashes without running either CLI. It cannot verify signatures offline.

**Find the previous executable.** Run `sudo stacksmith-recover export`
privately and match the full `id` to the check. The `previous` field gives
the path and `before` the expected digest. Some older helpers print the
path and hash during the check. A review cannot prove the file exists.
Never choose by date or a short hash.

| What you see | What to do |
| --- | --- |
| No update review after a first install | There is no previous CLI to restore. If the first install failed, [check the installed file](#check-the-installed-file). |
| No start recorded, old file live | Use `sudo stacksmith work` to check the saved review. A preview alone grants no approval. |
| New file live, applied receipt and old recovery copy agree | Check the version and host. If the new CLI cannot start, review a restore below. |
| Marker only, started, failed or sync uncertain | Stop. A changed path does not establish a completed update. Inspect the host and journal privately. Never replay the ID. |
| Missing or conflicting evidence, changed settings, later work or unknown bytes | Preserve the files and [get help](#report-a-problem). Confirm data compatibility independently. |

**New file present without an applied receipt.** A directory sync or journal write can fail after Stacksmith replaces the executable. The current recovery tool blocks both restore and further CLI updates in this state. Keep both executables, the private review and the journal. Ask the host owner to check storage and compare both SHA-256 values with the [independent review](#keep-an-independent-review). [Get help](#report-a-problem) before making changes. The `--reconciled` option applies only to removal and cannot clear this update.

**What the tool checked.** It compares the host identity, saved plan and independent local review. It checks the earlier journal prefix, start markers, matching receipts and later operations. The settings check compares filesystem metadata for bootstrap, status, rollout and maintenance settings. New reviews also cover the Agent secret and Cloudflare token files and immediate entries in `/etc/stacksmith/core` and `/etc/stacksmith/recovery`. The original tool has no evidence for these nested files.

The newer tool warns when it finds v2 reviews or discard records before a return to v0.6.0 or earlier. The original pinned tool cannot detect those drafts. Check [reader compatibility](#before-upgrading) independently, even after a clean result. A discarded review alone starts nothing. A discard and a start or receipt for the same ID conflict. Stop and reconcile those records before any restore.

**What you still need to confirm.** No metadata check establishes compatibility. Check deeper folders, custom settings, newer saved work, service data, volumes, databases and external backup repositories separately. The tool never reads credential contents or checks service health. A newer CLI may have written data the previous one cannot read. Restoring the executable leaves that data in place. If uncertain, stop.

**To go back**, confirm the applied update and get separate permission to restore this host. Then run

```sh
sudo stacksmith-recover restore
```

Expect the host and previous version. With the current helper, type `details` for the recovery path and the limits of the settings checks. Type `restore` to replace only the CLI, or press Enter to cancel. The tool rechecks the evidence under the host lock. It keeps the recovery tool, prior link, services, credentials, data, settings and journal. Check the restored host with `stacksmith status`. If shell selection is uncertain, [identify the active copy](#find-the-active-copy) first. Confirm Portainer access from the intended devices and check any Docker filter, observer and scheduled jobs that use the CLI. After an interruption during restore, repeat the read-only check and investigate any uncertain outcome before acting again.

**If the restored CLI cannot confirm offline recovery**, it may not recognize the newer `stacksmith-recover` left in place. Keep the tool and its saved evidence. Have the administrator check both versions against the independent review and [confirm compatibility](#before-upgrading) before another update. Never replace the tool with an older copy to bypass this check.

**Check an earlier update.** After another update, use `sudo stacksmith-recover history ID` with the full ID from the private export. This read-only check compares a retained selection with its saved plan, recovery copy and receipts. It cannot select that version for restore. The original tool can export its reviews but lacks the history command. If a selection predates retained history, use a [compatible saved installer](#check-the-installed-file) and your independent record.

### Manual recovery for earlier updates

For an update without automatic preparation, use the [saved recovery tool](#save-the-recovery-tool), this guide and your independent record. An earlier `install.sh` and its signature bundle remain usable. Do not use the procedure below to bypass a failed recovery check.

Start with the [read-only file checks](#check-the-installed-file). You can do the following without a working CLI. Apply probes the candidate, saves or reuses the protected old executable at `/usr/local/bin/stacksmith.previous-<old-sha256>`, syncs the directory and atomically renames the candidate. A lost receipt or a sync failure can leave the new CLI active.

1. In a trusted root Bash session on the target, compare `sha256sum /usr/local/bin/stacksmith` with the two hashes retained at review. Check `/var/lib/stacksmith/operations.jsonl` privately for your full plan ID. Compare the saved file's SHA-256 with the **old** digest. A `started` entry alone leaves the outcome uncertain. Never replay.
2. If the old digest is live, inspect the failure and resolve any pending work before reviewing a new plan. If the new digest is live and healthy, verify the version and repeat the read-only check. If it will not start, the shell procedure below can restore the old copy without running the new one.
3. Stop and [seek help](#report-a-problem) for an unknown digest, missing or conflicting evidence, an unfinished operation, an unsafe path or uncertain data compatibility. Preserve journals and files. Review abandoned `.release-*` directories under `/var/lib/stacksmith` and `.stacksmith-install.*`, `.stacksmith-update-*` or `.stacksmith-restore.*` entries under `/usr/local/bin`. Remove only confirmed leftovers after separate review.
4. Reverting the executable leaves services, databases, configuration, backups, journals and completed changes in place. An older CLI might not understand newer state. Confirm compatibility independently. Never use binary rollback to undo a database migration.

After explicit rollback approval for this host and a confirmed applied update, run the following in **root Bash** with `flock`, GNU coreutils and a trusted system Python 3. Use the old and new digests and full ID from the reviewed update. This checks the live file, saved copy, private plan, consumed marker and both journal entries again under the host lock. It leaves the recovery link intact.

```bash
(
  set -euo pipefail
  umask 077
  export PATH=/usr/bin:/bin LC_ALL=C
  [[ $EUID == 0 ]]
  read -r -p 'Approved previous SHA-256 ' old
  read -r -p 'Reviewed replacement SHA-256 ' new
  read -r -p 'Applied plan ID ' id
  [[ $old =~ ^[0-9a-f]{64}$ && $new =~ ^[0-9a-f]{64}$ && $id =~ ^[0-9a-f]{64}$ && $old != "$new" ]]
  protected() {
    local mode
    [[ ! -L $1 && $(stat -c %u "$1") == 0 ]] || return 1
    mode=$(stat -c %a "$1") || return 1
    (( (8#$mode & ${2:-06022}) == 0 ))
  }
  state=/var/lib/stacksmith
  for dir in / /var /var/lib /usr /usr/local /usr/local/bin; do
    [[ -d $dir ]] && protected "$dir" || exit 1
  done
  [[ -d $state ]] && protected "$state" 06077 || exit 1
  [[ -f $state/lock ]] && protected "$state/lock" 06077 || exit 1
  exec 9<"$state/lock"
  flock -n 9
  [[ $state/lock -ef /proc/self/fd/9 ]]
  [[ -d $state/plans ]] && protected "$state/plans" 06077 || exit 1
  for file in "$state/operations.jsonl" "$state/plans/$id.json" "$state/plans/$id.used"; do
    [[ -f $file ]] && protected "$file" 06077 || exit 1
  done
  cd /usr/local/bin
  saved="stacksmith.previous-$old"
  [[ -f $saved && -x $saved && -f stacksmith ]]
  protected "$saved"
  protected stacksmith
  PATH=/usr/bin:/bin:/usr/local/bin python3 -ISB - "$state" "$id" "$old" "$new" <<'PY'
from datetime import datetime, timedelta
import hashlib, json, os, re, sys
state, plan_id, old, new = sys.argv[1:]
with open(state + "/plans/" + plan_id + ".json") as f:
    plan = json.load(f)
with open(state + "/plans/" + plan_id + ".used") as f:
    marker = json.load(f)
encoded = json.dumps(dict(plan, id=""), ensure_ascii=False, separators=(",", ":"), allow_nan=False)
for c in "<>&\u2028\u2029":
    encoded = encoded.replace(c, "\\u%04x" % ord(c))
if hashlib.sha256(encoded.encode()).hexdigest() != plan_id:
    sys.exit("Stop. Saved plan differs from the reviewed ID.")
changes = plan["impact"]["changes"]
if (plan["id"] != plan_id or type(plan["schemaVersion"]) is not int or plan["schemaVersion"] not in (1, 2)
        or plan["host"] != os.uname().nodename
        or plan["request"]["action"] != "update" or plan["request"]["target"] != "cli"
        or (changes[-4:] != ["Current SHA-256", old, "Proposed SHA-256", new]
            and changes[-1] != "SHA256 " + old + " -> " + new)):
    sys.exit("Stop. Check the host, saved plan and reviewed digests.")
expected = dict(schemaVersion=1, id=plan_id, host=plan["host"], previous="/usr/local/bin/stacksmith.previous-" + old)
for key in ("action", "target", "tag", "commit"):
    expected[key] = plan["request"][key]
records = []
with open(state + "/operations.jsonl") as journal:
    for line in journal:
        record = json.loads(line)
        if not line.endswith("\n"):
            sys.exit("Stop. Incomplete operation journal.")
        if record.get("id") == plan_id:
            if (len(records) == 2 or type(record.get("schemaVersion")) is not int or not record.get("time")
                    or record != dict(expected, status=record["status"], time=record["time"])):
                sys.exit("Stop. Journal and plan disagree.")
            records.append(record)
if ([r["status"] for r in records] != ["started", "applied"]
        or type(marker.get("schemaVersion")) is not int or marker != records[0]):
    sys.exit("Stop. Cannot confirm the applied update.")
def instant(text):
    match = re.fullmatch(r"([0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2})(?:\.([0-9]{1,9}))?Z", text)
    if not match:
        sys.exit("Stop. Invalid timestamp.")
    return datetime.fromisoformat(match[1]), (match[2] or "").ljust(9, "0")
created, started = instant(plan["created"]), instant(marker["time"])
if not created <= started <= instant(records[-1]["time"]):
    sys.exit("Stop. Check the order of the review and receipts.")
if plan["schemaVersion"] == 1:
    expires = instant(plan["expires"])
    if expires != (created[0] + timedelta(minutes=15), created[1]) or started >= expires:
        sys.exit("Stop. Check the original approval window.")
elif plan["expires"] != "0001-01-01T00:00:00Z":
    sys.exit("Stop. Check the review format.")
PY
  printf '%s  %s\n' "$old" "$saved" "$new" stacksmith | sha256sum -c -
  work=$(mktemp -d /usr/local/bin/.stacksmith-restore.XXXXXXXX)
  trap 'rm -rf -- "$work"' EXIT
  ln -T -- "$saved" "$work/restore"
  mv -fT -- "$work/restore" stacksmith
  sync /usr/local/bin
  printf '%s  stacksmith\n' "$old" | sha256sum -c -
  ./stacksmith --json --version
)
```

Expect the old version. Back as your ordinary user, repeat [the read-only check](#first-check) and confirm the original host and expected coverage. If the block stops, recheck the live hash and journal before acting. Record the manual restoration separately. Keep the last good copy through the rollback window. Once older recovery points are retired, check each against its recorded digest and remove only that approved link. Never edit a hard link in place.

## Uninstall the CLI

To retire managed services or remove both, start with [`stacksmith uninstall`](uninstall.md).
It keeps data by default. Review any irreversible erasure separately.

Removing the CLI leaves your services, settings, access rules, data and
offline recovery tool in place. If Traefik still uses Stacksmith’s Docker filter, **keep the CLI**.
The filter runs this executable. For a replacement version, use
[`stacksmith update`](#update-the-cli) instead of removing it first.

First [save the recovery tool](#save-the-recovery-tool). On v0.3.0 and newer, `sudo stacksmith work removal` lists [blockers and unknowns](work.md) without staging a plan. Hand off external callers separately.

In a Linux terminal, run `stacksmith uninstall cli`. On v0.8.0 or later,
Stacksmith checks dependencies and shows the consequences before asking
once. Move external callers first. Type `remove` only if authorized and
ready. Enter defers removal.

On v0.7.0 and v0.7.1, answer **y** at the earlier handoff question to
save the review. On v0.5.0 and v0.6.0, type `plan` there instead. Those
earlier releases can block another removal for 15 minutes. On v0.2.0
through v0.4.0, administrator menu **12** goes directly to a preview.
Those menus ask for `apply` followed by a space and the full plan ID.

For a separate preview, use the active, trusted installation. For an older version without `uninstall cli`, first review a [compatible update](#update-the-cli). If the executable is broken, use [rollback](#interruption-and-rollback) or ask for help. Workstation builds are separate files. Check their callers before retiring only the copy you built.

```sh
sudo stacksmith uninstall cli --plan
```

This previews removal of **only** `/usr/local/bin/stacksmith` and saves a private plan. Nothing stops automatically. All calls to that path will fail after removal. Docker workloads, Portainer deployments, independent maintenance timers, configuration, credentials, volumes, previous binaries, recovery data, private plans and journals stay in place. Service teardown and erasing data are separate decisions.

Before approval, resolve any blocker and review callers that this machine cannot discover.

- **Filter service or socket** — keep the CLI while Traefik uses the filtered endpoint. Arrange another least-privilege discovery path, verify routing and access controls and hand off the socket and service under separate authorization. Avoid exposing the raw Docker socket.
- **Observer timer or service** — move consumers to a verified replacement health feed. Separately retire the schedule and service after any running job finishes. Both installed and active units can block removal, even when a timer is currently idle. Have the service owner retire the old unit files and reload the manager after handoff.
- **Fleet and external jobs** — review coordinator inventories, SSH commands, cron, custom units, scripts and monitoring with their owners. Move or retire every caller and verify the replacement. Local checks cannot establish this. Approval confirms you completed this review.
- **Pending work** — inspect active locks, saved plans, rollout status, updater journals and operation receipts. Finish approved work. Ordinary unused reviews do not block removal. Before removing or updating the CLI, finish any Agent rollout or withdraw it on the coordinator and discard its unused host reviews. A successful removal requires fresh reviews if you reinstall. [Reconcile interrupted operations](#reconcile-interrupted-work-before-removal) with the responsible operator. Keep the evidence. A blocked preview or changed dependency requires another check, never a force flag.

Compare the host, removal path and retained resources. Use `details` or `sudo stacksmith work ID` to check the digest before a separate approval. Only after independent approval use the displayed apply command and its full single-use ID. Apply rechecks the installation and dependencies. Save the receipt off-host.

## Reconcile interrupted work before removal

A **missing receipt** blocks ordinary removal, even after reinstall or plan expiry. Waiting cannot establish the outcome. The host writes a private `.used` marker before the `started` journal entry, then performs the action and appends `applied` or `failed`. A crash can leave just the marker or a start without a final entry. Never edit the records or replay the ID.

1. Stop competing work. On the same host, have the authorized operator compare the full ID, host, action, target and timing in `/var/lib/stacksmith/plans/<id>.json`, `<id>.used` and `/var/lib/stacksmith/operations.jsonl` with the independent approval record. Inspect them privately. Confirm that the operation has stopped.
2. Establish the actual state and finish any recovery separately. For an update, [compare the live and saved digests](#interruption-and-rollback). For removal, [check the exact path](#verify-removal-and-reinstall). If it is absent, there is nothing more to remove. For service work, check the service, its own journals and any pending rollout. A missing receipt alone proves neither success nor failure.
3. **Stop and [seek help](#report-a-problem)** for a missing plan or marker, conflicting evidence, a damaged journal or an outcome you cannot establish. Otherwise record the evidence and reconciliation decision independently. Keep the original journal, plans and markers.

Only if the CLI is installed and removal is still intended, request a **new preview** on that Linux host. Use the interrupted operation's full ID below. Repeat `--reconciled` once for each independently checked interruption, including any from an older installation.

```bash
(
  set -euo pipefail
  read -r -p 'Independently reconciled plan ID ' interrupted
  sudo stacksmith uninstall cli --reconciled "$interrupted" --plan
)
```

Review every listed interruption and the normal removal checks. Approval of the **new** plan records your confirmation only for this removal. The private plan binds the reviewed IDs and journal to that approval. A changed journal requires fresh review. All service, pending work and installation checks still apply. The CLI leaves the old outcomes unconfirmed and the old IDs consumed. Any later removal requires a fresh decision.

## Verify removal and reinstall

After success or interruption, use Bash on the same Linux host. Clear cached commands and check both the installed path and the shell lookup. Inspect the operation journal privately for the plan ID even if the command is gone.

```bash
hash -r
(
  set -euo pipefail
  if [[ ! -d /usr/local/bin || ! -x /usr/local/bin ]]; then
    printf 'Cannot check /usr/local/bin. Ask the host operator.\n' >&2
    exit 1
  fi
  if [[ -e /usr/local/bin/stacksmith || -L /usr/local/bin/stacksmith ]]; then
    printf 'Path still present. Check its identity before acting.\n' >&2
    exit 1
  fi
  printf 'Installed path absent\n'
  type -a stacksmith 2>/dev/null || printf 'No stacksmith on this shell path.\n'
)
```

An absent path and matching applied receipt confirm removal. `type -a` can report no command or reveal another copy. Leave unrelated files alone. If the path remains, confirm the original digest, review dependencies and resolve the outcome before a fresh plan. If the evidence disagrees, stop and ask for help. For a lone `started` entry or consumed marker, [reconcile the interruption](#reconcile-interrupted-work-before-removal) before further changes. Never replay the ID.

To return, check compatibility with retained `/etc/stacksmith`,
`/var/lib/stacksmith` and maintenance state. Repeat [first install](#first-install)
for the approved build and [confirm the path and version](#find-the-active-copy).
On the same host, use your usual login in a private terminal.

```sh
stacksmith setup
```

If Stacksmith finds earlier work, it offers to check the private records
with sudo. Press Enter to leave them unchecked. What you see next depends
on the saved records and the state of this host.

- **Services already running.** Check the host and Server name. Press
  Enter to leave them alone. If you choose to resume, Stacksmith checks
  the same installation again, then checks that Server over HTTPS without
  credentials. This decision lasts for the current check. It grants no new
  access, takes no ownership and restarts nothing. Sign in with your
  existing account. If you disconnected before [first sign-in](bootstrap.md#complete-sign-in),
  finish that step. Check the existing Docker environment and workloads.
  If you know [Agent registration](bootstrap.md#register-the-agent) never
  happened, verify the private route and register the running Agent once.
  If an expected environment is missing, stop and investigate.
- **Setup in progress.** Keep the protected settings and supply only
  missing inputs. An unused Server plan can take you straight back to
  the installation decision. Check the Server name before allowing an
  Agent plan to contact it. Choose a plan if more than one is available.
  For an older expired review, check the retained settings and review again.
- **Maintenance only.** Stacksmith may have a `status-url` file for
  maintenance without a setup record. Keep the file and inspect the
  existing deployment with `stacksmith status`.
- **Unconfirmed work or incompatible files.** Preserve the services,
  files and journal. Use [`sudo stacksmith work`](work.md) for unfinished
  changes and `sudo stacksmith doctor` for local health. Resolve missing
  evidence before proceeding. Never replay an interrupted change.

If no setup records or settings remain where expected, stop and locate
the original state before treating this as a new installation.
Use `stacksmith status` to inspect a deployment owned by another tool.

## Troubleshooting

| Symptom | Safe next step |
| --- | --- |
| Missing command or unsupported platform | Have an administrator provision the trusted prerequisites, or use a [workstation build](../CONTRIBUTING.md#build-and-test). |
| Permission denied or unsafe directory | Check the authorized account, owner, parent directories, mount options and space. Keep protections in place. |
| Installed but directory sync unconfirmed | Check disk health and the installed digest against the verified build. Recheck the path after a restart before acting. |
| Stable selection unavailable | Check the public GitHub API, rate limit and Python 3. Conflicting or stale metadata requires checking the publication before continuing. |
| Download failed | Check the selected tag, HTTPS, CA trust and available space. Use a fresh private directory. |
| Temporary Cosign fails to start | Check executable mount permissions under `/root` and the CLI's private staging directory. A trusted system copy can be used on hosts with no-exec storage. |
| Signature check inconclusive | Stop. Confirm the selected revision, trusted verifier and Sigstore connectivity. A failed check alone cannot identify the cause. |
| Signature discrepancy or checksum mismatch | Keep the current copy and [report privately](../SECURITY.md). |
| Already installed or old command found | [Identify the copy](#find-the-active-copy) and use a reviewed update for trusted installations. |
| Apply failed or disconnected | [Check the live evidence](#interruption-and-rollback) before acting. A missing receipt never authorizes a retry. |

## Report a problem

**For a security concern or suspected signature or checksum discrepancy, [contact the maintainers privately](../SECURITY.md).** For an ordinary problem, [open a public bug report](https://github.com/j2-ms/stacksmith/issues/new?template=bug.yml). You can report a failed first install or removal with no working CLI.

Describe the intended release or build, OS, architecture, account type, task, last confirmed step, expectation and outcome in your own words. Include the exit code if known. Use fictional names even in the title. Raw commands, screenshots, JSON, logs, private URLs, operation journals and real IDs can identify people, infrastructure or approvals. Even `brief --fleet` includes inventory names. Skip uploads, elevated diagnostics and attempts to rerun a change for a missing receipt.

> For example, “v0.4.0 on Linux AMD64, ordinary account. I inspected two hosts. I expected both inventories. One replied but its Docker inventory was unavailable. The check exited 2.”

## Operator verification

The [repository](https://github.com/j2-ms/stacksmith) and published release assets are **public**. Each release includes `install.sh`, `stacksmith-linux-amd64`, `stacksmith-linux-arm64`, `SHA256SUMS`, [LICENSE](../LICENSE) and [NOTICE](../NOTICE), each with its own `.sigstore.json` verification bundle. The checksum list covers exactly the two binaries in that order. Publication is manual and never deploys to hosts.

The signed `LICENSE` and `NOTICE` files let you review the Apache-2.0 license and third-party notices before installation. Both files are also embedded in each CLI. Run `stacksmith licenses` offline without root access to read them. With `--json`, the `license` and `notice` fields contain the full texts.

With a verified v0.3.0 or newer `install.sh` or the equivalent [verifier](../scripts/start) from an approved checkout, use an ordinary account with trusted tools on PATH and a private directory. Enter the tag and commit from the independent record.

```bash
(
  set -euo pipefail
  umask 077
  read -r -p 'Approved release tag ' tag
  read -r -p 'Approved commit SHA ' commit
  assets="$(mktemp -d)/assets"
  /bin/bash -p ./install.sh --download-all "$tag" "$commit" "$assets"
  printf 'Verified assets in %s\n' "$assets"
  /bin/bash -p ./install.sh --verify-all "$tag" "$commit" "$assets"
)
```

`--download-all` verifies all six files with their own [Cosign bundles](https://docs.sigstore.dev/cosign/verifying/verify/). `--verify-all` rechecks those downloads. Both compare the exact signed binary checksum list without executing any of the six files. For just the binaries, checksum list and those three bundles, use `--download` or omit the mode to verify existing files. These checks can download and run pinned Cosign, which can need access to trust metadata.

<a id="maintainer-procedure"></a>
<a id="reproduction-and-tests"></a>

Maintainer instructions have moved to [publishing and reproducing releases](releasing.md).
