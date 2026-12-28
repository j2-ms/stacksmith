# Stacksmith Core releases

| Task | Instructions |
| --- | --- |
| Inspect from a workstation | [Windows, macOS or Linux](../README.md#first-five-minutes) · [What remote checks miss](operators.md#first-look-before-installation) |
| Install a Linux build | [First install](#first-install) · [Find the active copy](#find-the-active-copy) · [First check](#first-check) |
| Replace an installed CLI | [Before upgrading](#before-upgrading) · [Update the CLI](#update-the-cli) |
| Connection lost or new CLI broken | [Save checks in advance](#save-the-recovery-tool) · [Check the files](#check-the-installed-file) · [Interruption and rollback](#interruption-and-rollback) |
| Retire or return | [Uninstall the CLI](#uninstall-the-cli) · [Interrupted work](#reconcile-interrupted-work-before-removal) · [Verify removal and reinstall](#verify-removal-and-reinstall) |
| Review assets or ask for help | [Operator verification](#operator-verification) · [Troubleshooting](#troubleshooting) · [Report a problem](#report-a-problem) |

Use the instructions linked from the [release page](https://github.com/j2-ms/stacksmith/releases) for your version. Keep this guide and the approval record somewhere available **without the installed CLI**. Release notes and a tag lookup alone cannot authorize a download.

## First install

On the **Linux machine that will run the CLI**, use an authorized administrator account. Installation adds one root-owned executable, `/usr/local/bin/stacksmith` (0755). It starts no services and leaves Docker, workloads, timers, credentials and configuration alone. The installer refuses any existing path, including a broken symlink. For an existing installation, [check which copy runs](#find-the-active-copy) before considering an update.

Obtain the stable tag (`vX.Y.Z`) and full lowercase 40-character **commit SHA** from an independent approval record. A lightweight Git tag carries no signature. The installer and updater check Sigstore signatures against the approved tag, commit and release workflow. Never take the approval from the downloaded files, release notes, a moving branch or a tag lookup alone.

On Linux x86_64 or aarch64, provision trusted Bash, GNU coreutils, `cmp`, system curl (`/usr/bin/curl`), CA certificates and [Cosign](https://docs.sigstore.dev/cosign/system_config/installation/) (tested with v3.1.7). Keep the tools root-owned under protected system paths, with Cosign a regular executable in `/usr/local/bin` or `/usr/bin`. Allow HTTPS access to GitHub release assets and Sigstore trust metadata. No GitHub login, Git, Go or source checkout is needed.

Use a local filesystem with free space, hard links and directory sync. Confirm the command and launcher digest against a trusted copy of these instructions. With sudo and a protected `/root`, run the [README command](../README.md#stacksmith-core).

```bash
sudo /bin/bash -pec 'PATH=/usr/bin:/bin; f=$(mktemp /root/ss.XXXXXXXX); trap "rm -f $f" EXIT; curl -qfsm60 --max-filesize 8192 -o "$f" https://raw.githubusercontent.com/j2-ms/stacksmith/v0.3.0/scripts/start 2>/dev/null || { echo "Check curl and GitHub access" >&2; exit 1; }; echo "9a942973a7721b088e6b3ce55ca009e0dc449bbbefff3d1e0c20789ca2b41dc7  $f" | sha256sum -c --quiet -; /bin/bash -p "$f"'
```

The first download is the small [v0.3.0 launcher](../scripts/start). Bash stops on a download error or if GNU `sha256sum` finds a single different byte. Only a matching file runs, from a private temporary path. The pin comes from the trusted instructions. An attacker able to replace both the command and the pin could replace the launcher. Never copy a command from an untrusted page.

1. Enter the approved tag and commit at the prompts. The launcher version identifies the helper only. No release is selected for you.
2. The launcher downloads `install.sh` and its bundle. Cosign checks GitHub's OIDC issuer, Stacksmith's release workflow, the approved tag and revision, and the manual workflow trigger **before the installer runs**.
3. The signed installer checks both binaries and `SHA256SUMS` against the same policy. It recomputes both digests and compares the entire list before running the native version probe.
4. Expect the approved version, installed path and a [first check](#first-check). If directory sync fails after installation, the path may already exist. [Compare it without running it](#check-the-installed-file) before continuing. Avoid repeating the installer.

## Save the recovery tool

Before upgrading or removing the CLI, save this guide privately off-host. With independently approved values for **v0.3.0 or newer**, use this variation of the first command on the target. It verifies the installer and saves it with its bundle under a new private directory in `/root`. It leaves the installed path alone.

```bash
sudo /bin/bash -pec 'PATH=/usr/bin:/bin; f=$(mktemp /root/ss.XXXXXXXX); trap "rm -f $f" EXIT; curl -qfsm60 --max-filesize 8192 -o "$f" https://raw.githubusercontent.com/j2-ms/stacksmith/v0.3.0/scripts/start 2>/dev/null || { echo "Check curl and GitHub access" >&2; exit 1; }; echo "9a942973a7721b088e6b3ce55ca009e0dc449bbbefff3d1e0c20789ca2b41dc7  $f" | sha256sum -c --quiet -; /bin/bash -p "$f" --save'
```

Keep the printed directory and a protected copy of its contents. Save the host, tag, commit, full plan ID, original SHA-256, proposed SHA-256 for updates and recovery path independently at review. A v0.3.0 verifier can check earlier releases and plans. Keep using the same trusted verifier if the CLI stops working.

## Find the active copy

Back in your ordinary Linux shell, compare the installed version with the one your shell finds.

```bash
/usr/local/bin/stacksmith --version
type -a stacksmith
```

Expect the approved tag at the absolute path. Once you recognize the first result from `type -a` as the intended installation, check that `stacksmith --version` agrees. If Bash reports **command not found** or an older copy, run `hash -r` and check `type -a stacksmith` again. Check aliases, wrappers and PATH order. Use the absolute path until you have verified the intended copy. Check scheduled jobs and sudo separately. Never overwrite an unexplained installation.

## First check

As your usual user on Linux, read local evidence. No adoption is needed.

```sh
/usr/local/bin/stacksmith status
```

Look for the hostname and inventory coverage. **Exit 2** can mean your account could not read Docker or private journals. Ask the host operator to check locally. Avoid granting Docker access just to complete the report.

From a workstation that already has Tailscale SSH access, try the following with your own destination.

```sh
stacksmith inspect operator@compute
stacksmith doctor operator@compute
```

Both commands use the target's existing Python 3, install nothing there and leave credentials and journals unchecked. A useful result still exits 2. [Interpret the evidence](operators.md#first-look-before-installation) before choosing any changes.

## Before upgrading

Read the proposed version's compatibility notes. [Save the recovery tool](#save-the-recovery-tool). On v0.3.0, `sudo /usr/local/bin/stacksmith work` shows [recent and unfinished work](work.md). Finish approved work, check outstanding plans, the private operation journal, maintenance transactions and any [rollout](../internal/rollout/README.md#recovery). Pause competing operators and reconcile missing receipts first. Keep an independent record of the **host**, active version, approved release, full plan ID, both hashes and recovery path. Confirm space and hard-link support on the installation filesystem. Keep the last known-good executable through your rollback window and until the replacement has passed a meaningful check.

- `update` plans routine Traefik or Agent maintenance. `update server` plans a separately backed-up Portainer upgrade. See [service maintenance](../internal/maintenance/README.md#actions).
- `update cli` changes only the installed CLI. Services keep running, including processes already using the old executable. Future invocations use the new copy. No automatic version selection or background update occurs.

## Update the CLI

On v0.2.0 and newer, run `sudo /usr/local/bin/stacksmith` in a terminal and choose **11**. Enter the new independently approved tag and commit. Compare the review below. After approval type `apply`, a space and the full plan ID at the decision prompt. Enter defers. The menu exits after replacing its own executable.

For a separate preview or v0.1.0, use the following instead. The first command checks the current copy. The last writes a private plan and leaves the live executable in place.

```bash
(
  set -euo pipefail
  /usr/local/bin/stacksmith --version
  read -r -p 'Approved release tag ' tag
  read -r -p 'Approved commit SHA ' commit
  sudo /usr/local/bin/stacksmith update cli --tag "$tag" --commit "$commit"
)
```

Compare host, current and proposed versions, architecture, approved commit, hashes and recovery path. Both planning and apply use the **installed** verifier to fetch and verify the signed binaries and complete checksum list. Identical bytes are refused. An older release requires its own approval and compatibility check.

**Upgrading from v0.1.0?** The version check prints JSON. The plan ends with `stacksmith apply --plan <id>`. Copy just the **full 64-character ID** from that line. If v0.1.0 reports `apply requires a plan ID`, check for missing characters or extra text against the approved plan. Newer versions also show the ID under `Single-use plan ID`.

Only after fresh approval, use the installed path on the same Linux host. The plan is single-use and expires after 15 minutes. A changed input requires new review.

```bash
(
  set -euo pipefail
  read -r -p 'Approved plan ID ' id
  sudo /usr/local/bin/stacksmith apply --plan "$id"
)
```

A successful receipt names the tag and previous executable. Both planning and apply support `--json`. If the receipt is missing, [check the host and journal](#interruption-and-rollback) before acting. Otherwise confirm the active copy and repeat the first check.

```sh
/usr/local/bin/stacksmith --version
/usr/local/bin/stacksmith status
```

Plans bind the executable. Discard outstanding approvals made with another binary, including remote plans for a replaced host. Review fresh plans and batch approvals as needed. A rollback never reauthorizes a consumed ID.

## Check the installed file

Stop competing work. Use the [saved, verified installer](#save-the-recovery-tool) from its protected directory in a trusted root Bash session. Neither check starts the installed file or a downloaded binary. These checks grant no approval.

**Online** · Enter the independently approved tag and commit for the version you believe is live.

```bash
(
  set -eu
  read -r -p 'Approved release tag ' tag
  read -r -p 'Approved commit SHA ' commit
  /bin/bash -p ./install.sh --check-installed "$tag" "$commit"
)
```

This verifies both signed binaries and the exact signed checksum list, then compares the native file with `/usr/local/bin/stacksmith` byte for byte. A version string alone cannot establish identity. A match leaves startup and filesystem durability unchecked. Check [all six release assets](#operator-verification) separately if needed.

**Offline** · With trusted system Python 3.10 or newer, use the full reviewed plan ID, original digest and replacement digest (or `-` for removal).

```bash
/bin/bash -p ./install.sh --offline
```

The offline check takes a shared, nonblocking host lock and compares the live file, recovery copy for an update, saved plan, consumed marker and operation journal. It understands v0.1.0 and v0.2.0 update plans and v0.2.0 or newer removals. It cannot check signatures. Keep the output private.

| Result | Next step |
| --- | --- |
| Applied receipt agrees with the new file or removed path (exit 0) | Confirm this is the intended host and review the service impact. |
| Stopped before dispatch, rename or unlink and the original file is live (exit 2) | The plan is consumed. No interruption needs reconciliation for this ID. Resolve the cause before reviewing a fresh plan. A recovery copy may exist after a stopped update. |
| Other failed, unused or incomplete operation (exit 2) | The observed old, new or absent path and crash durability are separate facts. A directory sync can fail after rename or unlink. Check the filesystem and [reconcile any interruption](#reconcile-interrupted-work-before-removal). |
| Unknown bytes, unsafe path, conflicting evidence or unavailable check (exit 1) | Stop and preserve the evidence. [Ask for help privately](../SECURITY.md) if needed. |

## Interruption and rollback

**Stop competing work and identify the host.** Start with the [read-only file checks](#check-the-installed-file). You can do the following without a working CLI. Apply probes the candidate, saves the old executable as a hard link at `/usr/local/bin/stacksmith.previous-<old-sha256>`, syncs the directory and atomically renames the candidate. A lost receipt or a sync failure can leave the new CLI active.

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
import hashlib, json, os, sys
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
if (plan["id"] != plan_id or plan["schemaVersion"] != 1 or plan["host"] != os.uname().nodename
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

First [save the recovery tool](#save-the-recovery-tool). On v0.3.0, `sudo /usr/local/bin/stacksmith work removal` lists [blockers and unknowns](work.md) without staging a plan. Hand off external callers separately.

On v0.2.0 and newer, run `sudo /usr/local/bin/stacksmith` in a terminal and choose **12**. After review and approval, type `apply` followed by a space and the full plan ID. Enter saves the preview for later.

For a separate preview, use the active, trusted installation. For an older version without `uninstall cli`, first review a [compatible update](#update-the-cli). If the executable is broken, use [rollback](#interruption-and-rollback) or ask for help. Workstation builds are separate files. Check their callers before retiring only the copy you built.

```sh
sudo /usr/local/bin/stacksmith uninstall cli
```

This previews removal of **only** `/usr/local/bin/stacksmith` and saves a private plan. Nothing stops automatically. All calls to that path will fail after removal. Docker workloads, Portainer deployments, independent maintenance timers, configuration, credentials, volumes, previous binaries, recovery data, private plans and journals stay in place. Service teardown and erasing data are separate decisions.

Before approval, resolve any blocker and review callers that this machine cannot discover.

- **Filter service or socket** — keep the CLI while Traefik uses the filtered endpoint. Arrange another least-privilege discovery path, verify routing and access controls and hand off the socket and service under separate authorization. Avoid exposing the raw Docker socket.
- **Observer timer or service** — move consumers to a verified replacement health feed. Separately retire the schedule and service after any running job finishes. Both installed and active units can block removal, even when a timer is currently idle. Have the service owner retire the old unit files and reload the manager after handoff.
- **Fleet and external jobs** — review coordinator inventories, SSH commands, cron, custom units, scripts and monitoring with their owners. Move or retire every caller and verify the replacement. Local checks cannot establish this. Approval confirms you completed this review.
- **Pending work** — inspect active locks, saved plans, rollout status, updater journals and operation receipts. Finish approved work or let unused plans expire. [Reconcile interrupted operations](#reconcile-interrupted-work-before-removal) with the responsible operator. Keep the evidence. A blocked preview or changed dependency requires another check, never a force flag.

Compare the host, digest, removal path and retained resources. Only after independent approval use the displayed apply command and its full ID within 15 minutes. Apply rechecks the installation and dependencies. Save the receipt off-host.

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
  sudo /usr/local/bin/stacksmith uninstall cli --reconciled "$interrupted"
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

To return, check compatibility with retained `/etc/stacksmith`, `/var/lib/stacksmith` and maintenance state. Repeat [first install](#first-install) for the approved build, confirm the path and version, then use `status` and `doctor` before resuming any caller. Existing data stays in place. Avoid reinitializing an existing host.

## Troubleshooting

| Symptom | Safe next step |
| --- | --- |
| Missing command or unsupported platform | Have an administrator provision the trusted prerequisites, or use a [workstation build](../CONTRIBUTING.md#build-and-test). |
| Permission denied or unsafe directory | Check the authorized account, owner, parent directories, mount options and space. Keep protections in place. |
| Installed but directory sync unconfirmed | Check disk health and the installed digest against the verified build. Recheck the path after a restart before acting. |
| Download failed | Check the exact approved tag, HTTPS and CA trust. Use a fresh private directory. |
| Signature check inconclusive | Stop. Confirm the independent record, trusted verifier and Sigstore connectivity. A failed check alone cannot identify the cause. |
| Signature discrepancy or checksum mismatch | Keep the current copy and [report privately](../SECURITY.md). |
| Already installed or old command found | [Identify the copy](#find-the-active-copy) and use a reviewed update for trusted installations. |
| Apply failed or disconnected | [Check the live evidence](#interruption-and-rollback) before acting. A missing receipt never authorizes a retry. |

## Report a problem

**For a security concern or suspected signature or checksum discrepancy, [contact the maintainers privately](../SECURITY.md).** For an ordinary problem, [open a public bug report](https://github.com/j2-ms/stacksmith/issues/new?template=bug.yml). You can report a failed first install or removal with no working CLI.

Describe the intended release or build, OS, architecture, account type, task, last confirmed step, expectation and outcome in your own words. Include the exit code if known. Use fictional names even in the title. Raw commands, screenshots, JSON, logs, private URLs, operation journals and real IDs can identify people, infrastructure or approvals. Even `brief --fleet` includes inventory names. Skip uploads, elevated diagnostics and attempts to rerun a change for a missing receipt.

> For example, “v0.3.0 on Linux AMD64, ordinary account. I inspected two hosts. I expected both inventories. One replied but its Docker inventory was unavailable. The check exited 2.”

## Operator verification

The [repository](https://github.com/j2-ms/stacksmith) and published release assets are **public**. Each release includes `install.sh`, `stacksmith-linux-amd64`, `stacksmith-linux-arm64`, `SHA256SUMS`, [LICENSE](../LICENSE) and [NOTICE](../NOTICE), each with its own `.sigstore.json` verification bundle. The checksum list covers exactly the two binaries in that order. Publication is manual and never deploys to hosts.

The signed `LICENSE` and `NOTICE` files let you review the Apache-2.0 license and third-party notices before installation. Both files are also embedded in each CLI. Run `stacksmith licenses` offline without root access to read them. With `--json`, the `license` and `notice` fields contain the full texts.

With a verified v0.3.0 or newer `install.sh` or the equivalent [verifier](../scripts/verify-release.sh) from an approved checkout, use an ordinary account and a private directory. Enter the tag and commit from the independent record.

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

`--download-all` verifies all six files with their own [Cosign bundles](https://docs.sigstore.dev/cosign/verifying/verify/). `--verify-all` rechecks those downloads. Both compare the exact signed binary checksum list. Neither executes downloaded code. For just the binaries, checksum list and those three bundles, use `--download` or omit the mode to verify existing files. Cosign can still need access to trust metadata.

<a id="maintainer-procedure"></a>
<a id="reproduction-and-tests"></a>

Maintainer instructions have moved to [publishing and reproducing releases](releasing.md).
