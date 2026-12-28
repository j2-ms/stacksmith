#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
# Published as install.sh and embedded in the CLI. Verify this script first.
# Only --install executes a binary, after every signature and checksum passes.
set -euo pipefail
export LC_ALL=C
unset CDPATH
umask 077

phase() {
  if [[ -t 1 && -t 2 ]]; then printf 'Working - %s\n' "$*" >&2; fi
}
die() {
  # The embedded verifier reads only this last, bounded diagnostic.
  if [[ $# == 2 ]]; then printf '%s\n' "$2" >&2; fi
  printf 'Verification failed: %s\n' "$1" >&2
  exit 1
}
need() {
  local tool
  for tool in "$@"; do
    type -P "$tool" >/dev/null || die "missing tool $tool" 'Ask an administrator to provision it from a trusted source.'
  done
}
trusted() {
  local permissions
  [[ ! -L $1 && $(stat -c %u "$1") == 0 ]] || return 1
  permissions=$(stat -c %a "$1") || return 1
  (( (8#$permissions & $2) == 0 ))
}

# Keep recovery inside the signed installer. No working Stacksmith binary,
# verifier, network or checkout is needed after saving this file.
offline() {
  [[ $# == 0 ]] || die 'use --offline and enter the retained review details when prompted'
  [[ $EUID == 0 ]] || die 'private evidence requires an authorized Linux administrator'
  export PATH=/usr/bin:/bin:/usr/local/bin
  need python3
  python3 -ISB - 3<&0 <<'PY'
from datetime import datetime, timedelta
import fcntl
import hashlib
import json
import os
from pathlib import Path
import re
import stat
import sys

live = Path("/usr/local/bin/stacksmith")
state = Path("/var/lib/stacksmith")
plans = state / "plans"
limit = 8 << 20


def stop(reason):
    sys.exit("Stop. " + reason + " Preserve the files and journal. Never replay a plan.")


def check(condition, reason="Conflicting review, plan, marker or journal evidence."):
    if not condition:
        stop(reason)


def protected(path, *, directory=False, private=True, optional=False):
    try:
        info = path.lstat()
    except FileNotFoundError:
        if optional:
            return False
        stop("Required evidence is missing.")
    kind = stat.S_ISDIR if directory else stat.S_ISREG
    mask = 0o6077 if private else 0o6022
    check(kind(info.st_mode) and info.st_uid == 0 and not info.st_mode & mask,
          "Unsafe ownership, permissions or file type.")
    return True


def digest(path):
    if not protected(path, private=False, optional=True):
        return None
    h = hashlib.sha256()
    with path.open("rb") as f:
        for chunk in iter(lambda: f.read(1 << 20), b""):
            h.update(chunk)
    return h.hexdigest()


def unique(pairs):
    obj = dict(pairs)
    check(len(obj) == len(pairs), "Duplicate fields in private evidence.")
    return obj


def document(data):
    check(len(data) <= limit and data.endswith(b"\n"), "Incomplete or oversized private record.")
    obj = json.loads(data, object_pairs_hook=unique)
    check(isinstance(obj, dict))
    return obj


def read(path):
    with path.open("rb") as f:
        return document(f.read(limit + 1))


def version_one(record):
    # JSON true and 1.0 also compare equal to Python's integer 1.
    return type(record["schemaVersion"]) is int and record["schemaVersion"] == 1


def instant(value):
    # Stacksmith writes UTC RFC3339. Keep all nine Go fractional digits
    # when checking the approval boundary and the order of the receipts.
    stamp = re.fullmatch(r"([0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2})(?:\.([0-9]{1,9}))?Z", value)
    check(stamp)
    return datetime.fromisoformat(stamp[1]), (stamp[2] or "").ljust(9, "0")


def evidence(plan_id, old, new):
    path = plans / (plan_id + ".json")
    protected(path)
    plan = read(path)
    check(plan["id"] == plan_id and version_one(plan) and plan["host"] == os.uname().nodename)
    created, expires = instant(plan["created"]), instant(plan["expires"])
    check(expires == (created[0] + timedelta(minutes=15), created[1]))
    # Recreate plan.Digest using the key order written by state.WriteJSON.
    # Go escapes HTML and the two JavaScript line separators in JSON strings.
    plan["id"] = ""
    encoded = json.dumps(plan, ensure_ascii=False, separators=(",", ":"), allow_nan=False)
    for c in "<>&\u2028\u2029":
        encoded = encoded.replace(c, "\\u%04x" % ord(c))
    check(hashlib.sha256(encoded.encode()).hexdigest() == plan_id, "Saved plan differs from its reviewed ID.")
    request = plan["request"]
    changes = plan["impact"]["changes"]
    action = "uninstall" if new == "-" else "update"
    check(request["target"] == "cli" and request["action"] == action)
    expected = dict(schemaVersion=1, id=plan_id, host=plan["host"], action=action, target="cli")
    previous = live.with_name("stacksmith.previous-" + old)
    if action == "update":
        check(changes[-4:] == ["Current SHA-256", old, "Proposed SHA-256", new]
              or changes[-1] == "SHA256 " + old + " -> " + new, "Check the two reviewed digests.")
        check(plan["impact"]["recovery"].endswith(str(previous)))
        expected.update(tag=request["tag"], commit=request["commit"], previous=str(previous))
    else:
        check(changes[-3:] == [str(live), "Installed SHA-256", old], "Check the reviewed removal digest.")

    marker_path = path.with_suffix(".used")
    marker = read(marker_path) if protected(marker_path, optional=True) else None
    if marker is not None:
        check(version_one(marker) and marker == dict(expected, time=marker["time"], status="started"))
        check(created <= instant(marker["time"]) < expires, "Start outside the approval window.")
    records = []
    stopped = None
    journal = state / "operations.jsonl"
    if protected(journal, optional=True):
        with journal.open("rb") as f:
            while line := f.readline(limit + 1):
                rec = document(line)
                if rec.get("action") == "rollout" and "id" not in rec:
                    check(version_one(rec["progress"]) and rec["progress"]["status"])
                    continue
                check(re.fullmatch("[a-f0-9]{64}", rec["id"]))
                if rec["id"] == plan_id:
                    if "stoppedBefore" in rec:
                        stopped = rec.pop("stoppedBefore")
                        check(len(records) == 1 and rec["status"] == "failed" and
                              stopped in ("dispatch", "rename" if action == "update" else "unlink"))
                    check(len(records) < 2 and version_one(rec) and
                          rec == dict(expected, time=rec["time"], status=rec["status"]))
                    records.append(rec)
    if records:
        check(records[0] == marker)
    if len(records) == 2:
        check(records[1]["status"] in ("applied", "failed") and
              instant(records[1]["time"]) >= instant(marker["time"]))
    result = records[-1]["status"] if records else "marker only" if marker else "no marker or receipt"
    print("Reviewed plan and host match. Operation:", action, "cli")
    print("Consumed marker:", "present" if marker else "absent")
    print("Journal:", result if records else "no receipt for this ID")
    current = digest(live)
    label = {old: "old", new: "new", None: "absent"}.get(current, "unknown")
    print("Live file:", label, "-", live)
    if action == "update":
        saved = digest(previous)
        print("Recovery copy:", "absent" if saved is None else "old" if saved == old else "unknown", "-", previous)
        check(saved in (None, old), "Recovery copy differs from the reviewed file.")
        check(saved == old or label != "new", "Recovery copy is missing after replacement.")
    else:
        print("Removal creates no recovery copy. Earlier backups were not checked.")
    check(label != "unknown", "Live bytes match neither reviewed file.")
    check(action != "update" or label != "absent", "The installed path is unexpectedly absent.")
    changed = label == ("absent" if action == "uninstall" else "new")
    if result == "applied":
        check(changed, "Live file disagrees with the applied receipt. Check for later changes.")
        print("Applied receipt agrees with disk. Directory sync reported successful.")
        return
    check(marker is not None or not changed, "Path changed without a consumed marker.")
    print("Outcome:", result)
    if stopped:
        check(not changed, "Live file disagrees with the recorded stop. Check for later changes.")
        print("Stopped before", stopped + ". The original file is live. Plan consumed. Do not replay.")
        print("Durability unconfirmed. No change to the live path was attempted by this operation.")
        raise SystemExit(2)
    if result == "failed":
        print("A failed operation can still change the path.")
    print("Durability unconfirmed. Check the filesystem and reconcile privately before further work.")
    raise SystemExit(2)


def main():
    print("Offline evidence only. Signatures unavailable. No approval granted.")
    answers = os.fdopen(3)
    def ask(label):
        if answers.isatty():
            print(label, end=" ", flush=True, file=sys.stderr)
        value = answers.readline(67)
        check(value.endswith("\n"), "Incomplete review input.")
        return value[:-1]
    plan_id = ask("Reviewed plan ID")
    old = ask("Original SHA-256")
    new = ask("Replacement SHA-256 or - for removal")
    check(all(re.fullmatch("[a-f0-9]{64}", v) for v in (plan_id, old)) and
          (new == "-" or re.fullmatch("[a-f0-9]{64}", new)) and old != new,
          "Use the full independently retained ID and SHA-256 values.")
    for parent in (Path("/"), Path("/var"), Path("/var/lib"), Path("/usr"), Path("/usr/local"), live.parent):
        protected(parent, directory=True, private=False)
    protected(state, directory=True)
    protected(plans, directory=True)
    protected(state / "lock")
    with (state / "lock").open("rb") as lock:
        fcntl.flock(lock, fcntl.LOCK_SH | fcntl.LOCK_NB)
        evidence(plan_id, old, new)


try:
    main()
except BlockingIOError:
    stop("Another operation is active.")
except (OSError, ValueError, KeyError, IndexError, TypeError, AttributeError, RecursionError, OverflowError):
    stop("Cannot confirm the private evidence.")
PY
}
if [[ ${1:-} == --offline ]]; then
  shift
  offline "$@"
  exit
fi
mode=verify
all=false
case ${1:-} in
  --install) mode=install; shift ;;
  --check-installed) mode=check; shift ;;
  --download) mode=download; shift ;;
  --download-all) mode=download; all=true; shift ;;
  --verify-all) all=true; shift ;;
esac
if [[ $mode == install || $mode == check ]]; then
  [[ $# == 2 ]] || die 'usage: install.sh --install|--check-installed vX.Y.Z REVIEWED_COMMIT'
else
  [[ $# == 3 ]] || die 'usage: install.sh [--download|--download-all|--verify-all] vX.Y.Z REVIEWED_COMMIT DIRECTORY'
fi
tag=$1
commit=$2
directory=${3:-}
[[ "$tag" =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]] || die 'expected a stable vX.Y.Z tag'
[[ "$commit" =~ ^[0-9a-f]{40}$ ]] || die 'expected the full, independently reviewed commit SHA'
identity="https://github.com/j2-ms/stacksmith/.github/workflows/release.yml@refs/tags/$tag"
files=(SHA256SUMS stacksmith-linux-amd64 stacksmith-linux-arm64)
if $all; then files+=(install.sh LICENSE NOTICE); fi
if [[ $mode == install || $mode == check ]]; then
  export PATH=/usr/bin:/bin
  need stat uname mktemp timeout rm
  case $(uname -sm) in
    'Linux x86_64') arch=amd64 ;;
    'Linux aarch64'|'Linux arm64') arch=arm64 ;;
    *) die 'only Linux amd64 and arm64 releases are supported' ;;
  esac
  for parent in / /usr /usr/local /usr/local/bin; do
    if [[ ! -d $parent || ! -x $parent ]] || ! trusted "$parent" 0022; then
      die "unsafe installation directory $parent" 'Have an administrator check ownership and write access. Do not relax permissions.'
    fi
  done
  destination=/usr/local/bin/stacksmith
  export PATH=/usr/local/bin:/usr/bin:/bin
fi
if [[ $mode == install ]]; then
  [[ $EUID == 0 ]] || die 'first installation requires an authorized Linux administrator'
  need chown chmod sync ln
  [[ ! -e $destination && ! -L $destination ]] ||
    die 'installation already exists at /usr/local/bin/stacksmith' 'Check ownership and the active version. Use update cli for a trusted installation.'
  directory=$(mktemp -d /usr/local/bin/.stacksmith-install.XXXXXXXX) ||
    die 'cannot stage the CLI' 'Check free space and write access to /usr/local/bin.'
  trap 'rm -rf -- "$directory"' EXIT
elif [[ $mode == check ]]; then
  directory=$(mktemp -d /tmp/stacksmith.XXXXXXXX) || die 'cannot create a private verification directory'
  trap 'rm -rf -- "$directory"' EXIT
elif [[ $mode == download ]]; then
  mkdir -m 0700 -- "$directory" || die 'choose a new download directory under a trusted parent'
fi
[[ -d "$directory" && ! -L "$directory" ]] || die 'use a real download directory'
need sha256sum cmp timeout
if [[ $mode != verify ]]; then need curl; fi
cosign_path=$(type -P cosign) || die 'install and verify Cosign first'
[[ "$cosign_path" == /* ]] || die 'use a trusted absolute PATH for Cosign'
if [[ $EUID == 0 ]]; then
  if [[ ! -f $cosign_path ]] || ! trusted "$cosign_path" 06022; then
    die 'expected a trusted root-owned Cosign executable'
  fi
fi
cd -- "$directory"
for file in "${files[@]}"; do
  for item in "$file" "$file.sigstore.json"; do
    if [[ $mode != verify ]]; then
      case $item in
        SHA256SUMS) limit=1024 ;;
        *.sigstore.json|install.sh|LICENSE|NOTICE) limit=4194304 ;;
        *) limit=67108864 ;;
      esac
      phase "Downloading $item"
      curl -q --proto '=https' --proto-redir '=https' --fail --silent --location \
        --connect-timeout 15 --max-time 90 --max-filesize "$limit" --output "$item" \
        "https://github.com/j2-ms/stacksmith/releases/download/$tag/$item" 2>/dev/null || {
          [[ $? != 28 ]] || die "download timed out for $item" 'Check HTTPS access and the network.'
          die "cannot download $item" 'Check the approved tag, HTTPS access, CA certificates and free space.'
        }
    fi
    [[ -f "$item" && ! -L "$item" && -s "$item" ]] || die "missing or unsafe file $item"
  done
  phase "Verifying $file"
  timeout -k 5 90 "$cosign_path" verify-blob --bundle "$file.sigstore.json" \
    --certificate-identity "$identity" \
    --certificate-oidc-issuer https://token.actions.githubusercontent.com \
    --certificate-github-workflow-sha "$commit" \
    --certificate-github-workflow-trigger workflow_dispatch "$file" >/dev/null 2>&1 || {
      [[ $? != 124 ]] || die "signature check timed out for $file" 'Stop and check Sigstore access.'
      die "cannot confirm signature for $file" 'Stop. Recheck approval and Sigstore access. Never skip verification.'
    }
done
# Hash bytes in binary mode, even on a workstation where sha256sum defaults
# to a '*' marker. Rebuild exactly the two Linux lines, including separators.
phase 'Comparing both binaries with the signed checksum list'
for binary in stacksmith-linux-amd64 stacksmith-linux-arm64; do
  sum=$(sha256sum -b "$binary") || exit 1
  printf '%s  %s\n' "${sum%% *}" "$binary"
done | cmp -s - SHA256SUMS ||
  die 'unexpected file list or checksum mismatch' 'Stop. Keep the current CLI and report the discrepancy privately.'
printf 'Verified Stacksmith Core %s, commit %s.\n' "$tag" "$commit"
printf 'Signed files and bundles: %s\n' "${files[*]}"
printf 'Exact SHA256SUMS match for Linux amd64 and arm64.\n'
if [[ $mode == check ]]; then
  printf 'Comparing %s with %s without running either file.\n' "$destination" "stacksmith-linux-$arch"
  [[ -e $destination || -L $destination ]] || die 'installed path absent' 'Check the operation journal before reinstalling.'
  if [[ ! -f $destination ]] || ! trusted "$destination" 06022; then
    die 'unsafe installed file' 'Stop and check the path and permissions.'
  fi
  cmp -s -- "stacksmith-linux-$arch" "$destination" ||
    die 'installed bytes differ or cannot be read' 'Stop and check the reviewed hashes and operation journal.'
  printf 'Installed bytes match %s for Linux %s. Startup and durability remain unchecked.\n' "$tag" "$arch"
fi
if [[ $mode == install ]]; then
  binary=./stacksmith-linux-$arch
  phase 'Checking the verified native CLI version'
  expected=$(sha256sum "$binary")
  chown 0:0 "$binary"
  chmod 0755 "$binary"
  version=$(timeout -k 5 15 "$binary" --json --version 2>/dev/null) || {
    [[ $? != 124 ]] || die 'release version check timed out' 'Stop and check host health.'
    die 'release binary did not start' 'Check the architecture and executable mount permissions.'
  }
  [[ "$version" == "{\"schemaVersion\":1,\"version\":\"$tag\"}" ]] ||
    die 'unexpected release version' 'Stop and check the approved build privately.'
  [[ -f $binary && ! -L $binary && $(sha256sum "$binary") == "$expected" ]] || die 'staged binary changed'
  # Same filesystem, no overwrite, even if another installation won the race.
  sync "$binary"
  phase 'Installing the CLI without overwriting an existing path'
  ln -T -- "$binary" "$destination" ||
    die 'cannot install without overwriting' 'Check the destination, permissions and hard link support.'
  if ! sync /usr/local/bin; then
    printf 'Installed %s at %s, but directory sync is unconfirmed.\n' "$tag" "$destination" >&2
    printf 'Check the filesystem and installed digest before continuing. Do not rerun the installer.\n' >&2
    exit 1
  fi
  printf 'Installed %s\n%s\n\nConfirm the version\n%s --version\n' "$tag" "$destination" "$destination"
  printf '\nRead this Linux host without changing it\n%s status\n' "$destination"
fi
