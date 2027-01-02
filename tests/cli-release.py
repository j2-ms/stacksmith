"""Run only in the disposable, network-disabled CI container, without a checkout."""

import base64
import fcntl
import hashlib
import json
import os
from pathlib import Path
import platform
import re
import runpy
import shutil
import signal
import socket
from socketserver import UnixStreamServer
import subprocess
import threading
import time
import unittest


fixtures = Path("/fixture")
releases = Path("/releases")
live = Path("/usr/local/bin/stacksmith")
state = Path("/var/lib/stacksmith")
legacy, previous, recent, current, candidate = "v0.1.0", "v0.2.0", "v0.3.0", "v0.4.0", "v0.6.0"
v050 = "v0.5.0"
# Synthetic releases built from current source exercise feature and failure cases.
old, new, successor = "v1.2.3", "v1.2.4", "v1.2.5"
commits = {v050: "d983222b1b629685a3774759fdda77025118535e",
           old: "1" * 40, new: "2" * 40, successor: "3" * 40}
names = ["stacksmith-linux-amd64", "stacksmith-linux-arm64"]
native, other = names if platform.machine() == "x86_64" else names[::-1]
api = Path("/api")
cosign = live.with_name("cosign")
downloads = Path("/cosign-downloads")


def digest(path):
    with path.open("rb") as f:
        return hashlib.file_digest(f, "sha256").hexdigest()


def sign_fixture(tag):
    # Synthetic signatures bind the blob, filename, tag and approved revision.
    root = releases / tag
    (root / "SHA256SUMS").write_text("".join(f"{digest(root / n)}  {n}\n" for n in names))
    for n in [*names, "SHA256SUMS", "install.sh", "LICENSE", "NOTICE"]:
        (root / (n + ".sigstore.json")).write_text(f"{tag} {commits[tag]} {digest(root / n)} {n}")


def executable(path, source):
    path.write_text(source)
    path.chmod(0o755)


def setUpModule():
    prepare_releases((*commits, legacy, previous, recent, current, candidate, "v0.7.0", "v0.7.1"))


def prepare_releases(tags):
    """The isolated Portainer check needs two builds from this checkout."""
    if (not Path("/.dockerenv").exists() or Path(__file__) != fixtures / "cli-release.py"
            or live.exists() or state.exists() or os.geteuid() != 0):
        raise RuntimeError("requires the empty release-test container")
    Path("/etc/machine-id").write_text("0123456789abcdef" * 2 + "\n")
    api.mkdir()
    for tag in tags:
        if tag not in commits:
            commits[tag] = (fixtures / (tag + ".commit")).read_text().strip()
        shutil.copytree(fixtures / tag, releases / tag)
        sign_fixture(tag)
    # The release-test container already runs as root. Exercise the exact
    # README commands with a narrow stand-in for sudo and no network.
    executable(live.with_name("sudo"), r"""#!/bin/bash
set -eu
if [[ $1 == stacksmith ]]; then
  [[ $(type -P stacksmith) -ef /usr/local/bin/stacksmith ]]
  shift
  exec /usr/local/bin/stacksmith "$@"
fi
[[ $1 == /bin/bash ]]
exec "$@"
""")
    shutil.copyfile(fixtures / "start", releases / "start")
    # The pinned first command uses only the distribution's trusted PATH.
    curl = Path("/usr/bin/curl")
    if curl.exists() or curl.is_symlink():
        raise RuntimeError("the network-disabled test image must have no curl")
    executable(curl, r"""#!/bin/bash
set -euo pipefail
if [[ ${!#} == "https://raw.githubusercontent.com/j2-ms/stacksmith/main/scripts/start" ]]; then
  [[ $# == 6 && "$1 $2 $3 $4" == "-qfsm60 --max-filesize 65536 -o" && $5 == /root/ss.* ]]
  [[ -f /releases/start ]] || { echo 'https://example.invalid/private' >&2; exit 22; }
  cp /releases/start "$5"
  [[ ! -e /transfer-failed ]] || exit 18
  exit
fi
if [[ ${!#} == "https://raw.githubusercontent.com/j2-ms/stacksmith/08ab1d0d0c6b9709478d680a5a5edbefd9f06b90/scripts/recover" ]]; then
  [[ $# == 6 && "$1 $2 $3 $4" == "-qfsm60 --max-filesize 65536 -o" && $5 == /root/ss.* ]]
  cp /fixture/recover-v1 "$5"
  exit
fi
if [[ ${!#} == https://api.github.com/repos/j2-ms/stacksmith/* ]]; then
  [[ "$1 $2 $3" == "-q --proto =https" ]]
  if [[ -f /hold-api ]]; then
    touch /downloading
    while [[ -f /hold-api ]]; do sleep 0.05; done
    exit 18
  fi
  printf '%s\n' "${!#}" >>/api/requests
  while [[ -f /api/hold-check ]]; do sleep 0.05; done
  if [[ -f /api/hold-recheck ]] && compgen -G '/var/lib/stacksmith/plans/*.json' >/dev/null; then
    touch /api/rechecking
    while [[ -f /api/hold-recheck ]]; do sleep 0.05; done
  fi
  if [[ -f /api/rate-limited && ${!#} == */branches/main ]]; then
    printf '\n429'
    exit 22
  fi
  case ${!#} in
    */releases/latest) cat /api/latest ;;
    */releases/tags/*) url=${!#}; cat "/api/release-${url##*/}" ;;
    *'/releases?per_page=100&page=1') cat /api/list ;;
    */git/matching-refs/heads/*) url=${!#}; cat "/api/heads-${url##*/}" ;;
    */git/ref/tags/*) url=${!#}; cat "/api/ref-${url##*/}" ;;
    */git/tags/*) cat /api/annotation ;;
    */branches/main) cat /api/main ;;
    */contents/.github/trial-base?ref=*) cat /api/base ;;
    *) exit 22 ;;
  esac
  printf '\n200'
  exit
fi
[[ "$1 $2 $3 $4 $5" == "-q --proto =https --proto-redir =https" ]]
[[ "${@: -3:1}" == --output ]]
file=${@: -2:1}
if [[ ${!#} == https://github.com/sigstore/cosign/releases/download/v3.1.7/cosign-linux-* ]]; then
  arch=amd64
  if [[ $(uname -m) == aarch64 ]]; then arch=arm64; fi
  [[ "${!#}" == "https://github.com/sigstore/cosign/releases/download/v3.1.7/cosign-linux-$arch" ]]
  [[ $file == /root/.stacksmith-cosign.*/cosign || $file == /var/lib/stacksmith/.release-*/.stacksmith-cosign.*/cosign ]]
  [[ $(stat -c %a "${file%/*}") == 700 && ! -e $file ]]
  printf '%s\n' "$file" >>/cosign-downloads
  if [[ -f /corrupt ]]; then
    printf '#!/bin/sh\ntouch /executed\nexit 1\n' > "$file"
  elif [[ -f /interrupt ]]; then
    printf 'partial' > "$file"
    exit 18
  elif [[ -f /hold ]]; then
    touch /downloading
    while [[ -f /hold ]]; do sleep 0.05; done
    exit 18
  else
    cat /releases/cosign > "$file"
  fi
  exit
fi
[[ "${!#}" == "https://github.com/j2-ms/stacksmith/releases/download/"* ]]
part=${!#}
[[ "$part" == */"$file" && "$file" != */* ]]
cp -- "/releases/${part#*/releases/download/}" "$file"
""")
    executable(cosign, r"""#!/bin/bash
set -euo pipefail
if [[ $0 == */.stacksmith-cosign.*/cosign && ! -f $0.checked ]]; then touch /executed; exit 1; fi
if [[ "$*" == 'verify-blob --help' ]]; then
  # The actual v3.1.7 CLI prints defaults with "=". Its Markdown uses spaces.
  printf '      --%s=""\n' bundle certificate-identity certificate-oidc-issuer certificate-github-workflow-sha certificate-github-workflow-trigger
  echo '      --rekor-threshold=1'
  exit
fi
if [[ $0 == */.stacksmith-cosign.*/cosign ]]; then
  printf '%s %s\n' "$0" "${12}" >>/temporary-verifications
fi
printf 'untrusted tool output\033[31m https://example.invalid/private\n' >&2
[[ $# == 12 && $1 == verify-blob && $2 == --bundle && $3 == "${12}.sigstore.json" ]]
read -r tag commit checksum file < <(cat "$3"; echo)
[[ $4 == --certificate-identity && $5 == "https://github.com/j2-ms/stacksmith/.github/workflows/release.yml@refs/tags/$tag" ]]
[[ $6 == --certificate-oidc-issuer && $7 == https://token.actions.githubusercontent.com ]]
[[ $8 == --certificate-github-workflow-sha && $9 == "$commit" ]]
[[ ${10} == --certificate-github-workflow-trigger && ${11} == workflow_dispatch ]]
[[ "${12}" == "$file" && $(sha256sum "$file") == "$checksum  $file" ]]
""")
    shutil.copyfile(cosign, releases / "cosign")
    # Model the official digest only for the exact sentinel, before chmod.
    # A corrupted download and all other files use real coreutils hashes.
    executable(live.with_name("sha256sum"), r"""#!/bin/bash
set -euo pipefail
if [[ $# == 3 && $1 == -b && $2 == -- && $3 == */.stacksmith-cosign.*/cosign &&
      ! -x $3 && ! -L $3 ]] && cmp -s "$3" /releases/cosign; then
  case $(uname -m) in
    x86_64) pin=51c91de4d1a42872db0067b48518175e8cb08f6c1d53c21bdc8cb1c552f53afe ;;
    aarch64) pin=c84ae4e7cf6e53144927a255cc74f160d737d916332d2e78eec681ec33b90977 ;;
    *) exit 1 ;;
  esac
  touch "$3.checked"
  printf '%s *%s\n' "$pin" "$3"
  exit
fi
exec /usr/bin/sha256sum "$@"
""")
    for tool in ("docker", "systemctl", "tailscale", "ssh"):
        executable(live.with_name(tool), "#!/bin/sh\ntouch /service-access\nexit 1\n")


class Release(unittest.TestCase):
    def publish(self, tag, *, ref_sha=None, release_id=42):
        def save(name, value):
            (api / name).write_text(json.dumps(value))

        record = dict(tag_name=tag, id=release_id, target_commitish="main",
                      draft=False, prerelease=False, published_at="2026-12-30T00:00:00Z")
        save("release-" + tag, record)
        save("latest", record)
        save("list", [record, dict(record, tag_name="v2.0.0-rc.1", id=99, prerelease=True)])
        save("heads-" + tag, [{"ref": "refs/heads/" + tag + "0"}])
        obj = dict(type="commit", sha=commits[tag])
        if ref_sha:
            save("annotation", dict(tag=tag, sha=ref_sha, verification={"verified": True}, object=obj))
            obj = dict(type="tag", sha=ref_sha)
        save("ref-" + tag, dict(ref="refs/tags/" + tag, object=obj))

    def publish_trial(self, base=old):
        # Both tags and their matching branch prefixes remain independently
        # queryable before and after the prerelease becomes stable.
        self.publish(new, release_id=77)
        self.publish(base)
        stable = json.loads((api / "latest").read_bytes())
        stable["immutable"] = True
        (api / "latest").write_text(json.dumps(stable))
        files = [dict(id=i, name=p.name, digest="sha256:" + digest(p), size=p.stat().st_size,
                      state="uploaded") for i, p in enumerate(sorted((releases / new).iterdir()), 1)]
        trial = dict(stable, tag_name=new, id=77, prerelease=True, immutable=True, assets=files)
        (api / ("release-" + new)).write_text(json.dumps(trial))
        (api / "list").write_text(json.dumps([stable, trial]))
        (api / "main").write_text(json.dumps(dict(commit=dict(sha=commits[new]))))
        (api / "base").write_text(json.dumps(dict(path=".github/trial-base", type="file", encoding="base64",
                                                  content=base64.b64encode((base + "\n").encode()).decode())))
        return stable, trial

    def setUp(self):
        downloads.unlink(missing_ok=True)
        Path("/temporary-verifications").unlink(missing_ok=True)
        (api / "requests").unlink(missing_ok=True)
        self.publish(old, release_id=41)
        self.publish(new)
        # Exercise the actual operator instructions including installer verification.
        readme = (fixtures / "README.md").read_text()
        self.bootstrap = readme.split("```bash\n", 1)[1].split("```", 1)[0]
        self.legacy_menu = readme.split("### Update or remove the CLI\n")[1].split("```sh\n")[1].split("```")[0]
        guide = (fixtures / "release.md").read_text().split("## First install\n", 1)[1]
        self.assertEqual(self.bootstrap, guide.split("```bash\n", 1)[1].split("```", 1)[0])
        self.save = guide.split("## Save the recovery tool\n")[1].split("```bash\n")[1].split("```")[0]
        self.strict = guide.split("## Strict selection\n")[1].split("```bash\n")[1].split("```")[0]
        self.strict_save = self.save.rstrip()[:-1] + " --strict'"
        checks = guide.split("## Check the installed file\n")[1].split("## Interruption and rollback\n")[0]
        self.online, self.offline = (part.split("```", 1)[0] for part in checks.split("```bash\n")[1:])
        recovery = guide.split("## Interruption and rollback\n", 1)[1]
        self.rollback = recovery.split("```bash\n", 1)[1].split("```", 1)[0]
        update = guide.split("## Update the CLI\n", 1)[1].split("## Check the installed file\n", 1)[0]
        self.upgrade, self.approve = (part.split("```", 1)[0] for part in update.split("```bash\n")[1:])
        self.after_upgrade = update.rsplit("```sh\n", 1)[1].split("```", 1)[0]
        self.preview = guide.split("## Uninstall the CLI\n", 1)[1].split("```sh\n", 1)[1].split("```", 1)[0]
        self.reconcile = guide.split("## Reconcile interrupted work before removal\n", 1)[1].split("```bash\n", 1)[1].split("```", 1)[0]
        self.verify_removed = guide.split("## Verify removal and reinstall\n", 1)[1].split("```bash\n", 1)[1].split("```", 1)[0]
        self.assertFalse(state.exists())
        self.prev = live.with_name("stacksmith.previous-" + digest(fixtures / old / native))
        self.bundle = releases / new / (other + ".sigstore.json")
        self.args = ["update", "cli", "--tag", new, "--commit", commits[new]]

    def tearDown(self):
        self.assertFalse(Path("/service-access").exists())
        self.assertFalse(Path("/executed").exists())
        self.assertFalse(list(Path("/root").glob("ss.*")))
        self.assertFalse(list(Path("/root").glob(".stacksmith-cosign.*")))
        self.assertFalse(list(state.glob(".release-*")))
        self.assertFalse(list(live.parent.glob(".stacksmith-install.*")))
        self.assertFalse(list(live.parent.glob(".stacksmith-update-*")))
        live.unlink(missing_ok=True)
        live.with_name("stacksmith-recover").unlink(missing_ok=True)
        self.prev.unlink(missing_ok=True)
        if state.exists():
            # Keep evidence from each simulated host until the container exits.
            state.rename(Path("/root") / self._testMethodName)

    def run_installer(self, tag, sha):
        return subprocess.run(["/bin/bash", "-p", "-c", self.strict], text=True,
                              input=f"{tag}\n{sha}\ninstall\n", capture_output=True, timeout=30)

    def install(self, ok=True, sha=commits[old]):
        proc = self.run_installer(old, sha)
        self.assertEqual(proc.returncode == 0, ok, proc)
        self.assertNotIn("example.invalid", proc.stdout + proc.stderr)
        self.assertNotIn("Working -", proc.stderr)
        if ok:
            self.assertIn("\ntype -a stacksmith\n", proc.stdout)
            self.assertIn("\nhash -r\ntype -a stacksmith\n", proc.stdout)
            self.assertIn("\nstacksmith setup\n", proc.stdout)
            self.assertIn("\nstacksmith\n", proc.stdout)
            self.assertLess(proc.stdout.index("type -a stacksmith"), proc.stdout.index("stacksmith setup"))
            self.assertNotIn(str(live) + " ", proc.stdout)
            self.check_live(old)
        return proc

    def cli(self, *args, ok=True):
        proc = subprocess.run([live, "--json", *args], capture_output=True, text=True, timeout=30)
        self.assertEqual(proc.returncode, 0 if ok else 1, proc)
        self.assertEqual(proc.stderr, "")
        result = json.loads(proc.stdout)
        if "request" in result and "impact" in result:
            self.assertEqual(result["schemaVersion"], 2 if result["expires"] == "0001-01-01T00:00:00Z" else 1)
        else:
            self.assertEqual(result["schemaVersion"], 1)
        if not ok:
            self.assertEqual(result["error"]["code"], "operation.failed")
        return result

    def check_live(self, tag):
        self.assertEqual(digest(live), digest(fixtures / tag / native))
        self.assertEqual(live.stat().st_uid, 0)
        self.assertEqual(live.stat().st_mode & 0o7777, 0o755)
        self.assertEqual(self.cli("--version")["version"], tag)

    def check_licenses(self):
        metadata = self.cli("licenses")
        self.assertEqual(metadata["spdx"], "Apache-2.0")
        tag = self.cli("--version")["version"]
        if tag.startswith("v0."):
            # Published versions carry their own notices and dependencies.
            expected = "".join(f"{digest(fixtures / tag / name)}  {name}\n" for name in ("LICENSE", "NOTICE"))
        else:
            expected = (fixtures / "licenses.sha256").read_text()
        actual = "".join(f"{hashlib.sha256(metadata[k].encode()).hexdigest()}  {k.upper()}\n"
                         for k in ("license", "notice"))
        self.assertEqual(actual, expected)
        text = subprocess.check_output([live, "licenses"], timeout=10)
        self.assertEqual(text, (metadata["license"] + "\n" + metadata["notice"]).encode())

    def plan(self):
        result = self.cli(*self.args)
        self.assertEqual(result["request"], {"action": "update", "target": "cli",
                                             "tag": new, "commit": commits[new]})
        self.assertIn(str(self.prev), result["impact"]["recovery"])
        self.assertEqual(result["impact"]["restarts"], [])
        self.check_live(old)
        return result["id"]

    def test_rollout_status_with_bad_inventory_and_damaged_progress(self):
        self.install()
        state.mkdir(mode=0o700)
        inventory = state / "fleet.yml"
        progress = state / "rollout.json"
        args = ["rollout", "status", "--inventory", str(inventory)]
        idle = self.cli(*args, ok=False)["error"]["message"]
        self.assertIn("Inventory file not found", idle)
        self.assertNotIn("unreadable rollout state", idle)

        corrupt = '{"schemaVersion":0,"pending":"do-not-echo","next":"rollout approve:stale"}'
        progress.write_text(corrupt)
        progress.chmod(0o600)
        for problem in ("Inventory file not found", "Invalid v1 fleet inventory"):
            if problem.startswith("Invalid"):
                inventory.write_text("private: do-not-echo\n")
            human = subprocess.run([live, *args], capture_output=True, text=True, timeout=10)
            self.assertEqual((human.returncode, human.stdout), (1, ""), human)
            for message in (" ".join(human.stderr.split()), self.cli(*args, ok=False)["error"]["message"]):
                self.assertIn(problem, message)
                self.assertIn(str(inventory), message)
                self.assertIn("unreadable rollout state", message)
                self.assertIn("preserve it and review manually", message)
                self.assertNotIn("do-not-echo", message)
                self.assertNotIn("approve:", message)
            self.assertEqual(progress.read_text(), corrupt)

        progress.write_text('{"schemaVersion":1,"status":"verification-required","pending":"worker"}')
        pending = self.cli(*args)
        self.assertEqual((pending["pending"], pending["scope"], pending["next"]), ("worker", "unknown", ""))
        self.assertFalse((state / "lock").exists())

    def test_ordinary_operator_session(self):
        self.install()
        runpy.run_path(str(fixtures / "operator-session.py"))["run"](self, old, new)

    def test_verbose_operator_session(self):
        self.install()
        runpy.run_path(str(fixtures / "operator-session.py"))["run"](self, old, new, "--verbose")

    def test_agent_reinstall_and_rediscovery(self):
        runpy.run_path(str(fixtures / "rediscovery.py"))["run"](self)

    def test_work_history_and_removal_readiness(self):
        runpy.run_path(str(fixtures / "work.py"))["run"](self)

    def offline_case(self, scenario, *args):
        runpy.run_path(str(fixtures / "offline-recovery.py"))[scenario](self, *args)

    def test_offline_first_update_v050(self):
        self.offline_case("first_update", v050)

    def test_current_recovery_helper_prepares_v060(self):
        self.offline_case("current_prepare", candidate, new, commits[new])

    def test_current_recovery_helper_prepares_candidate_v060(self):
        self.offline_case("current_prepare", candidate, new, commits[new], "--candidate")

    def test_current_recovery_helper_prepares_pinned_v050(self):
        # Pin a different release from the published stable so ignoring the selection fails.
        self.offline_case("current_prepare", v050, old, commits[old], "--tag")

    def test_offline_first_update_v060(self):
        self.offline_case("first_update", candidate)

    def test_offline_first_candidate_v060(self):
        self.offline_case("first_candidate", candidate, new)

    def test_offline_update_migrates_the_earlier_helper_then_restores(self):
        self.offline_case("migrate_update", candidate, new, successor)

    def test_offline_migration_conflicts_and_lost_install_reply(self):
        self.offline_case("migrate_interrupted", candidate, new)

    def test_offline_restore_after_migrating_the_v071_helper(self):
        self.offline_case("migrate_published", "v0.7.1", native, new)

    def test_reinstall_retains_and_migrates_the_earlier_helper_only_on_approval(self):
        self.offline_case("migrate_reinstall", candidate, old)

    def test_offline_migration_for_a_candidate(self):
        self.offline_case("migrate_trial", old, new)

    def test_offline_service_metadata(self):
        self.offline_case("nested_settings", "core/.env")

    def test_offline_backup_metadata(self):
        self.offline_case("nested_settings", "recovery/portainer.json")

    def test_offline_first_update_with_saved_installer(self):
        self.offline_case("first_update", candidate, True)

    def test_offline_current_v050(self):
        self.offline_case("already_current", v050)

    def test_offline_current_v060(self):
        self.offline_case("already_current", candidate)

    def test_offline_first_update_cancelled_and_failed(self):
        self.offline_case("first_failures", v050)

    def test_offline_fresh_and_subsequent_update(self):
        self.offline_case("subsequent", old, new, successor)

    def test_offline_disconnected_trial(self):
        self.offline_case("trial", old, new)

    def test_offline_preparation_failure_keeps_active_cli(self):
        self.offline_case("failures", old)

    def test_offline_conflicts_compatibility_and_interrupted_restore(self):
        self.offline_case("conflicts", old, new)

    def test_bootstrap_pin_and_cancellation(self):
        launch = releases / "start"
        original = launch.read_bytes()
        try:
            # Even all the expected bytes do not excuse a transfer error.
            marker = Path("/transfer-failed")
            marker.touch()
            try:
                self.assertIn("Check curl and GitHub access", self.install(ok=False).stderr)
                self.assertFalse(live.exists())
            finally:
                marker.unlink()
            launch.unlink()
            self.assertIn("Check curl and GitHub access", self.install(ok=False).stderr)
            launch.write_text("touch /executed\n")
            self.assertIn("FAILED", self.install(ok=False).stdout)
            self.assertFalse(live.exists() or Path("/executed").exists())
        finally:
            launch.write_bytes(original)
        for answers in ("", old + "\n", old + "\n" + commits[old], "latest\n" + commits[old] + "\ninstall\n",
                        f"{old}\n{commits[old]}\ninstall", f"{old}\n{commits[old]}\n\n"):
            result = subprocess.run(["/bin/bash", "-p", "-c", self.strict], text=True,
                                    input=answers, capture_output=True, timeout=10)
            self.assertNotEqual(result.returncode, 0)
            self.assertFalse(live.exists() or state.exists())
        self.assertFalse((api / "requests").exists())
        self.assertIn("interactive terminal", self.guide_step(self.bootstrap, "install\n", ok=False).stderr)

    def test_save_refuses_legacy_installers_without_recovery_checks(self):
        for tag in (legacy, previous):
            result = self.guide_step(self.strict_save, f"{tag}\n{commits[tag]}\nsave\n", ok=False)
            self.assertIn("v0.3.0 or newer", result.stderr)
            self.assertFalse(live.exists() or state.exists())

    def test_first_install_guards_path_and_reports_a_failed_version_probe_privately(self):
        directory = Path("/root/untrusted")
        directory.mkdir()
        for tool in ("curl", "sha256sum", "mktemp", "rm"):
            executable(directory / tool, "#!/bin/sh\ntouch /executed\nexit 1\n")
        binary = releases / old / native
        try:
            binary.write_text("#!/bin/sh\necho https://example.invalid/private >&2\nexit 1\n")
            sign_fixture(old)
            proc = subprocess.run(["/bin/bash", "-p", "-c", self.strict], text=True,
                                  env=dict(os.environ, PATH=f"{directory}:{os.environ['PATH']}"),
                                  input=f"{old}\n{commits[old]}\ninstall\n", capture_output=True, timeout=30)
            self.assertEqual(proc.returncode, 1, proc)
            self.assertIn("release binary did not start", proc.stderr)
            self.assertIn("mount permissions", proc.stderr)
            self.assertNotIn("example.invalid", proc.stdout + proc.stderr)
            self.assertFalse(live.exists() or Path("/executed").exists())
        finally:
            shutil.copyfile(fixtures / old / native, binary)
            sign_fixture(old)

    def test_first_install_verifies_before_execution_and_never_overwrites(self):
        failed = self.install(ok=False, sha=commits[new])
        self.assertIn("cannot confirm signature for install.sh", failed.stderr)
        self.assertFalse(downloads.exists() or (api / "requests").exists())
        for item in ("install.sh", native, other, "SHA256SUMS"):
            path = releases / old / item
            path.write_text("#!/bin/sh\ntouch /executed\n")
            self.install(ok=False)
            self.assertFalse(live.exists() or Path("/executed").exists())
            if item != "SHA256SUMS":
                shutil.copyfile(fixtures / old / item, path)
            sign_fixture(old)
        live.symlink_to("/missing")
        self.install(ok=False)
        self.assertTrue(live.is_symlink())
        live.unlink()
        self.install()
        existing = self.install(ok=False)
        # The published launcher still has its original advice. A new
        # installer run directly must account for earlier installed versions.
        self.assertIn("installation already exists", existing.stderr)
        refused = subprocess.run(["/bin/bash", "-p", fixtures / new / "install.sh",
                                  "--install", new, commits[new]], text=True,
                                 capture_output=True, timeout=30)
        self.assertEqual(refused.returncode, 1, refused)
        self.assertFalse(refused.stdout)
        self.assertIn("Path already exists\n" + str(live) + "\n", refused.stderr)
        self.assertIn("docs/release.md#update-the-cli", refused.stderr)
        self.assertNotIn("Use update cli", refused.stderr)
        self.check_live(old)

    def test_first_install_missing_signature_bundle(self):
        bundle = releases / old / "install.sh.sigstore.json"
        bundle.unlink()
        try:
            self.assertIn("cannot download install.sh.sigstore.json", self.install(ok=False).stderr)
        finally:
            sign_fixture(old)
        self.assertFalse(live.exists())

    def without_system_cosign(self):
        saved = cosign.with_suffix(".saved")
        cosign.rename(saved)
        self.addCleanup(saved.replace, cosign)
        self.assertFalse(Path("/usr/bin/cosign").exists())

    def terminal(self, argv, *, width=44):
        terminal = runpy.run_path(str(fixtures / "terminal.py"))["Terminal"]
        env = {"TERM": "dumb", "PATH": "/usr/local/bin:/usr/bin:/bin"}
        return terminal(argv, env, width)

    def launcher(self, *, save=False):
        return self.terminal(["/bin/bash", "-p", "-c", self.save if save else self.bootstrap])

    def test_same_readme_command_follows_stable_across_the_release(self):
        # Same launcher before and after the signed installer adds recovery.
        helper = live.with_name("stacksmith-recover")
        for tag in (current, v050, candidate, new):
            with self.subTest(tag=tag):
                self.publish(tag)
                with self.launcher() as term:
                    self.assertIn(commits[tag], term.expect("Type install to continue. Enter cancels."))
                    term.send("install\n")
                    term.finish()
                    out = term.transcript[term.stdout].decode().replace("\r", "")
                    if tag == new:
                        term.record("README installer and new signed child")
                        err = term.transcript[term.stderr].decode()
                        self.assertEqual(err.count("Checking the signed release"), 1)
                        for noise in ("Signed files and bundles", "Exact SHA256SUMS", "Verified Stacksmith Core",
                                      "Downloading stacksmith-linux-", "Verifying stacksmith-linux-", "Downloading SHA256SUMS"):
                            self.assertNotIn(noise, out + err)
                self.assertIn(f"Installed Stacksmith {tag}\n{live}\n", out)
                self.assertIn("\nhash -r\ntype -a stacksmith\n", out)
                self.check_live(tag)
                if tag == new:
                    self.assertEqual(out.count("Offline recovery tool verified\n" + str(helper) + "\n"), 1)
                    self.assertNotIn("\nsudo stacksmith-recover\n", out)
                    self.assertEqual(digest(helper), digest(fixtures / "recover"))
                else:
                    self.assertFalse(helper.exists())
                if tag == current:
                    self.assertIn("\nstacksmith --version\nstacksmith status\n", out)
                    self.assertNotIn("stacksmith setup", out)
                else:
                    self.assertIn("\nstacksmith setup\n", out)
                    self.assertIn("\nstacksmith\n", out)
                    help_text = subprocess.check_output([live], text=True, timeout=10)
                    self.assertRegex(help_text, r"stacksmith setup\s")
                    self.assertIn("stacksmith --help --verbose\n", help_text)
                self.assertFalse(state.exists())
                live.unlink()

    def test_signed_installer_as_launcher_keeps_the_selected_release_in_charge(self):
        # The signed installer also understands --start. Its child may be
        # a release from before the recovery tool, or ship a different one.
        helper = live.with_name("stacksmith-recover")
        for tag in (v050, new):
            with self.subTest(tag=tag):
                self.publish(tag)
                with self.terminal(["/bin/bash", "-p", fixtures / new / "install.sh", "--start"]) as term:
                    self.assertIn(commits[tag], term.expect("Type install to continue. Enter cancels."))
                    self.assertFalse(live.exists() or helper.exists())
                    term.send("install\n")
                    term.finish()
                    output = term.transcript[term.stdout].decode().replace("\r", "")
                    self.assertEqual(output.count(f"Installed Stacksmith {tag}\n{live}\n"), 1)
                    self.assertEqual(output.count("Offline recovery tool verified"), int(tag == new))
                    term.record("signed launcher selecting " + tag)
                self.check_live(tag)
                if tag == new:
                    self.assertEqual(digest(helper), digest(fixtures / "recover"))
                else:
                    self.assertFalse(helper.exists())
                live.unlink()

    def test_readme_install_update_and_offline_recovery_without_system_cosign(self):
        self.without_system_cosign()
        self.publish(old)
        with self.launcher() as term:
            review = term.expect("Type install to continue. Enter cancels.")
            self.assertIn(f"Stacksmith {old} for Linux {native.split('-')[-1]}", review)
            self.assertIn(commits[old], review)
            self.assertIn("trust the Stacksmith publisher", review)
            self.assertIn(str(live), review)
            self.assertFalse(live.exists() or downloads.exists())
            term.send("install\n")
            term.expect("Installed Stacksmith " + old)
            term.expect("stacksmith setup")
            term.finish()
        self.check_live(old)
        verifier, = downloads.read_text().splitlines()
        self.assertEqual(Path("/temporary-verifications").read_text().splitlines(),
                         [f"{verifier} {item}" for item in ("install.sh", "SHA256SUMS", *names)])
        self.assertFalse(Path(verifier).parent.exists())
        self.publish(new, ref_sha="c" * 40)
        with self.launcher(save=True) as term:
            self.assertIn(new, term.expect("Type save to continue. Enter cancels."))
            term.send("save\n")
            term.expect("saved under")
            directory = Path(term.expect("No installation requested.").strip())
            term.finish()
        self.assertEqual(directory.parent, Path("/root"))
        self.assertEqual({p.name for p in directory.iterdir()}, {"install.sh", "install.sh.sigstore.json"})
        self.assertEqual(digest(directory / "install.sh"), digest(fixtures / new / "install.sh"))
        preview = self.cli("update", "cli", "--plan")
        self.assertEqual(preview["request"], {"action": "update", "target": "cli", "publishedStable": True,
                                               "tag": new, "commit": commits[new]})
        self.assertIn("publisher", " ".join(preview["impact"]["changes"]))
        self.check_live(old)
        result = self.cli("apply", "--plan", preview["id"])
        self.assertEqual((result["tag"], result["commit"]), (new, commits[new]))
        self.check_live(new)
        self.assertFalse(cosign.exists() or cosign.is_symlink())
        self.assertEqual(len(downloads.read_text().splitlines()), 4)
        # Fail every new verifier download. Saved evidence must still work.
        Path("/interrupt").touch()
        self.addCleanup(Path("/interrupt").unlink)
        self.check_evidence(directory, preview["id"], digest(self.prev), digest(live))
        self.assertEqual(len(downloads.read_text().splitlines()), 4)
        self.assertFalse(Path("/usr/bin/cosign").exists())

    def test_published_stable_requires_confirmation_and_rechecks_before_installer_execution(self):
        for decline in ("\n", "\x04"):
            with self.launcher() as term:
                term.expect("Type install to continue")
                term.send(decline)
                term.expect("cancelled before installation", error=True)
                term.finish(1)
        self.assertFalse(live.exists() or downloads.exists())
        with self.launcher() as term:
            term.expect("Type install to continue")
            self.publish(old)
            term.send("install\n")
            term.expect("published stable release changed", error=True)
            term.finish(1)
        self.assertFalse(live.exists() or state.exists() or downloads.exists())

    def test_published_selection_refuses_incomplete_ambiguous_or_stale_metadata(self):
        self.install()
        current = json.loads((api / "latest").read_text())
        obj = dict(type="commit", sha=commits[new])
        for name, invalid in (
            ("latest", "private-data\x1b[31m"),
            ("latest", json.dumps(current)[:-1] + ',"id":42}'),
            ("latest", dict(current, draft=True)), ("latest", dict(current, prerelease=True)),
            ("latest", dict(current, tag_name="v1.02.4")), ("latest", dict(current, tag_name="../wrong")),
            ("latest", dict(current, tag_name="v1.2.4-rc.1")), ("latest", dict(current, id=True)),
            ("latest", dict(current, published_at=None)), ("list", []), ("list", [current, current]),
            ("list", [current, dict(current, id=43, tag_name="v1.10.0")]),
            ("list", [dict(current, target_commitish="other")]),
            ("heads-" + new, [{"ref": "refs/heads/" + new}]), ("heads-" + new, {"ref": "unexpected"}),
            ("ref-" + new, dict(ref="refs/tags/" + old, object=obj)),
            ("ref-" + new, dict(ref="refs/tags/" + new, object=dict(type="tree", sha=commits[new]))),
            ("annotation", dict(tag=new, sha="c" * 40, verification={"verified": False}, object=obj)),
            ("annotation", dict(tag=old, sha="c" * 40, verification={"verified": True}, object=obj)),
        ):
            with self.subTest(endpoint=name, malformed=invalid):
                self.publish(new, ref_sha="c" * 40)
                (api / name).write_text(invalid if isinstance(invalid, str) else json.dumps(invalid))
                error = self.cli("update", "cli", ok=False)["error"]["message"]
                self.assertIn("cannot verify the stable release", error)
                self.assertNotIn("private-data", error)
        self.publish(candidate)
        self.assertIn("Refusing a downgrade", self.cli("update", "cli", ok=False)["error"]["message"])
        self.publish(old)
        self.assertIn("No newer version", self.cli("update", "cli", ok=False)["error"]["message"])
        for flags in ((), ("--verbose",)):
            # A script expecting a plan gets no approval when versions match.
            _, failure = self.update_output("update", "cli", "--plan", *flags, pipe=True, code=1)
            self.assertIn("No newer version", failure)
            self.assertNotIn("apply --plan", failure)
        self.assertFalse(list(state.glob("plans/*.json")))
        self.check_live(old)
        self.assertFalse(downloads.exists())

    def test_apply_rejects_changed_release_object_commit_or_target(self):
        self.install()
        plan = self.cli("update", "cli")["id"]
        for target in ({"tag": old}, {"tag": new, "release_id": 43}, {"tag": new, "ref_sha": "a" * 40},
                       {"tag": new, "changed_commit": True}):
            changed_commit = target.pop("changed_commit", False)
            self.publish(**target)
            if changed_commit:
                ref = dict(ref="refs/tags/" + new, object=dict(type="commit", sha="9" * 40))
                (api / ("ref-" + new)).write_text(json.dumps(ref))
            self.cli("apply", "--plan", plan, ok=False)
            self.assertFalse((state / "plans" / (plan + ".used")).exists())
            self.assertFalse(self.prev.exists())
            self.check_live(old)

    def test_untrusted_system_tools_remain_untouched(self):
        self.without_system_cosign()
        target = Path("/package-owned")
        executable(target, "#!/bin/sh\ntouch /executed\nexit 1\n")
        self.addCleanup(target.unlink)
        original = digest(target)
        cosign.symlink_to(target)
        self.install()
        self.assertEqual((cosign.readlink(), digest(target)), (target, original))
        live.unlink()
        cosign.unlink()
        shutil.copyfile(target, cosign)
        cosign.chmod(0o775)
        self.install()
        self.assertEqual((digest(cosign), cosign.stat().st_mode & 0o777), (original, 0o775))
        self.assertEqual(len(downloads.read_text().splitlines()), 2)

    def test_legacy_bundle_support_does_not_select_an_incompatible_verifier(self):
        self.without_system_cosign()
        executable(cosign, """#!/bin/bash
if [[ "$*" == 'verify-blob --help' ]]; then
  echo '--bundle FILE --certificate-identity NAME --certificate-oidc-issuer NAME --certificate-github-workflow-sha SHA --certificate-github-workflow-trigger EVENT'
  exit
fi
touch /executed
exit 1
""")
        original = digest(cosign)
        self.install()
        self.assertEqual(digest(cosign), original)
        self.assertEqual(len(downloads.read_text().splitlines()), 1)

    def test_corrupt_interrupted_and_failed_verification_leave_no_temporary_copy(self):
        self.without_system_cosign()
        for marker, message in (("/corrupt", "temporary Cosign checksum mismatch"),
                                ("/interrupt", "cannot download temporary Cosign")):
            Path(marker).touch()
            try:
                self.assertIn(message, self.install(ok=False).stderr)
                self.assertFalse(live.exists() or Path("/executed").exists())
                self.assertFalse(list(Path("/root").glob(".stacksmith-cosign.*")))
            finally:
                Path(marker).unlink()
        self.install()
        plan = self.plan()
        for marker in ("/corrupt", "/interrupt"):
            Path(marker).touch()
            try:
                self.assertIn("Cosign", self.cli("apply", "--plan", plan, ok=False)["error"]["message"])
                self.assertFalse(list(state.glob(".release-*")))
                self.check_live(old)
            finally:
                Path(marker).unlink()
        self.bundle.write_text("bad signature")
        try:
            count = len(downloads.read_text().splitlines())
            failed = self.cli("apply", "--plan", plan, ok=False)["error"]["message"]
            self.assertIn("cannot confirm signature", failed)
            self.assertEqual(len(downloads.read_text().splitlines()), count + 1)
        finally:
            sign_fixture(new)
        self.assertFalse((state / "plans" / (plan + ".used")).exists())
        self.check_live(old)
        self.assertFalse(cosign.exists())

    def check_interrupted_download(self, *flags):
        self.install()
        self.without_system_cosign()
        record = runpy.run_path(str(fixtures / "terminal.py"))["record_session"]
        for marker, interrupt in ((Path("/hold-api"), signal.SIGINT), (Path("/hold"), signal.SIGINT),
                                  (Path("/hold"), signal.SIGHUP), (Path("/hold"), signal.SIGTERM)):
            marker.touch()
            with subprocess.Popen([live, "update", "cli", *flags], text=True,
                                  stdout=subprocess.PIPE, stderr=subprocess.PIPE) as process:
                try:
                    for _ in range(200):
                        if Path("/downloading").exists() or process.poll() is not None:
                            break
                        time.sleep(0.05)
                    self.assertTrue(Path("/downloading").exists())
                    process.send_signal(interrupt)
                    out, err = process.communicate(timeout=5)
                    self.assertEqual((process.returncode, out), (1, ""))
                    self.assertIn("Interrupted.", err)
                    self.assertFalse(list(state.glob(".release-*")))
                    phase = "resolver" if marker.name == "hold-api" else "temporary Cosign"
                    task = f"update cli, {interrupt.name} during {phase}" + (" --verbose" if flags else "")
                    record(task, "pipe", process.returncode, out, err, "untrusted tool output")
                finally:
                    marker.unlink(missing_ok=True)
                    Path("/downloading").unlink(missing_ok=True)
        self.assertFalse(cosign.exists() or self.prev.exists() or list(state.glob("plans/*.json")))
        self.check_live(old)

    def test_interrupt_during_resolver_or_private_cosign_download(self):
        self.check_interrupted_download()

    def test_verbose_interrupt_during_download(self):
        self.check_interrupted_download("--verbose")

    def test_first_install_reports_linked_binary_when_directory_sync_fails(self):
        sync = live.with_name("sync")
        self.assertFalse(sync.exists())
        executable(sync, """#!/bin/sh
if [ "$1" = /usr/local/bin ]; then exit 1; fi
exec /usr/bin/sync "$@"
""")
        try:
            result = self.install(ok=False)
            self.assertIn(f"Installed {old} at {live}", result.stderr)
            self.assertIn("directory sync is unconfirmed", result.stderr)
            self.assertIn("Do not rerun", result.stderr)
            self.assertNotIn("Verification failed", result.stderr)
            self.check_live(old)
        finally:
            sync.unlink()

    def test_download_signature_and_plan_drift(self):
        self.install()
        error = self.cli(*self.args[:-1], commits[old], ok=False)["error"]
        self.assertIn(f"cannot verify {new}: cannot confirm signature for SHA256SUMS", error["message"])
        self.assertNotIn("example.invalid", error["message"])
        plan = self.plan()
        self.bundle.unlink()
        error = self.cli("apply", "--plan", plan, ok=False)["error"]
        self.assertIn(f"cannot verify {new}: cannot download {self.bundle.name}", error["message"])
        self.bundle.write_text("invalid")
        error = self.cli("apply", "--plan", plan, ok=False)["error"]
        self.assertIn(f"cannot verify {new}: cannot confirm signature for {other}", error["message"])
        # Even a newly signed change to just the other architecture invalidates approval.
        foreign = releases / new / other
        foreign.write_bytes(b"drift")
        sign_fixture(new)
        self.cli("apply", "--plan", plan, ok=False)
        shutil.copyfile(fixtures / new / other, foreign)
        sign_fixture(new)
        self.check_live(old)
        self.assertFalse(self.prev.exists())

    def check_stopped(self, plan, step, proposed):
        failure = self.cli("apply", "--plan", plan, ok=False)["error"]
        self.assertEqual(failure["stoppedBefore"], step)
        self.assertNotIn("may have changed", failure["message"])
        start, final = map(json.loads, (state / "operations.jsonl").read_bytes().splitlines())
        self.assertNotIn("stoppedBefore", start)
        self.assertEqual((final["id"], final["status"], final["stoppedBefore"]), (plan, "failed", step))
        item = self.cli("work", plan)["items"][0]
        self.assertEqual((item["status"], item["journal"], item["stoppedBefore"]), ("failed", "failed", step))
        report = self.guide_step(f"{live} work {plan}")
        text = " ".join((report.stdout + report.stderr).split())
        self.assertIn("did not attempt", text)
        self.assertIn("Do not replay", text)
        self.assertNotIn("may have changed", text)
        output = self.check_evidence(self.save_tool(old), plan, digest(live), proposed, 2,
                                     no_change=f"Stopped before {step}")
        self.assertIn("Do not replay", output)
        self.cli("apply", "--plan", plan, ok=False)
        return failure["message"]

    def test_failed_version_probe_and_conflicting_backup(self):
        self.install()
        candidate = releases / new / native
        shutil.copyfile(fixtures / old / other, candidate)
        sign_fixture(new)
        self.assertIn("version check", self.check_stopped(self.plan(), "rename", digest(candidate)))
        self.check_live(old)
        shutil.copyfile(fixtures / new / native, candidate)
        sign_fixture(new)
        self.prev.write_bytes(b"keep")
        failure = self.cli("apply", "--plan", self.plan(), ok=False)["error"]
        self.assertEqual(failure["stoppedBefore"], "rename")
        self.assertEqual(self.prev.read_bytes(), b"keep")
        self.check_live(old)

    def test_published_clients_and_first_install_ignore_numeric_prerelease(self):
        self.publish_trial()
        with self.launcher() as term:
            review = term.expect("Type install to continue")
            self.assertIn(f"Stacksmith {old} for Linux", review)
            self.assertNotIn(new, review)
            term.send("\n")
            term.finish(1)
        previous_clients = (current, v050)
        for tag in previous_clients:
            with self.subTest(tag=tag):
                self.assertEqual(self.run_installer(tag, commits[tag]).returncode, 0)
                self.check_live(tag)
                request = self.cli("update", "cli", "--plan")["request"]
                self.assertTrue(request["publishedStable"])
                self.assertEqual(request["tag"], old)
                self.cli("update", "cli", "--candidate", new, ok=False)
                self.check_live(tag)
                live.unlink()

    def defer_trial(self, *flags):
        with self.terminal([live, "update", "cli", "--candidate", new, *flags], width=80) as term:
            summary = term.question()
            for value in ("One-time prerelease", "Docker filter", "fail", "compatibility", commits[new],
                          "Rollback restores only the executable", "sudo stacksmith-recover"):
                self.assertIn(value, summary)
            self.assertNotIn("SHA-256", summary)
            self.assertEqual("Signed release verified" in summary, bool(flags))
            term.send("details\n")
            review = term.expect("> ")
            plan = review.split("Single-use plan ID\n")[1].splitlines()[0]
            for value in (commits[new], digest(live), digest(fixtures / new / native), str(self.prev)):
                self.assertIn("\n" + value + "\n", review)
            prompt = " ".join(review.split())
            self.assertIn(f"Try CLI candidate {new} on {socket.gethostname()}? [y/N]", prompt)
            self.assertIn("One-time prerelease", prompt)
            self.assertIn("Candidate inventory SHA-256", prompt)
            self.assertIn("offline rollback", prompt)
            self.assertIn("new CLI calls fail", prompt)
            self.assertIn("Docker filter, observer and other jobs use the candidate", term.last_rows(review, 80))
            self.assertEqual(prompt.count("Docker filter, observer and other jobs use the candidate"), 1)
            self.assertEqual(review.splitlines().count("sudo stacksmith-recover"), 1)
            term.send("\n")
            term.expect("Saved the review")
            term.finish()
            term.record("update cli --candidate, details and defer" + (" --verbose" if flags else ""))
        self.check_live(old)
        self.assertFalse(self.prev.exists())
        return plan

    def test_trial_review_defers_and_rechecks_the_same_publication(self):
        self.install()
        stable, trial = self.publish_trial()
        self.cli("work", "discard", self.defer_trial())
        plan = self.defer_trial("--verbose")
        marker = state / "plans" / (plan + ".used")
        limited = api / "rate-limited"
        limited.touch()
        try:
            failure = self.cli("apply", "--plan", plan, ok=False)
            self.assertIn("rate limits", failure["error"]["message"])
            self.assertFalse(marker.exists() or self.prev.exists())
            self.check_live(old)
        finally:
            limited.unlink()
        revised = [dict(row) for row in trial["assets"]]
        revised[-1]["id"] += 100
        for replacement in ([], [dict(trial, id=78)], [dict(trial, assets=revised)],
                            [dict(trial, prerelease=False)], [dict(trial, immutable=False)]):
            (api / "list").write_text(json.dumps([stable, *replacement]))
            self.cli("apply", "--plan", plan, ok=False)
            self.check_live(old)
            self.assertFalse(marker.exists() or self.prev.exists())
        (api / "list").write_text(json.dumps([stable, trial]))
        # A byte-identical reinstall is a different installation.
        live.unlink()
        self.install()
        self.cli("apply", "--plan", plan, ok=False)
        self.assertFalse(marker.exists() or self.prev.exists())
        self.check_live(old)

    def test_trial_requires_safe_recovery_and_every_signature(self):
        self.install()
        self.publish_trial()
        args = ("update", "cli", "--candidate", new)
        self.assertIn("Use --candidate", self.cli(*self.args, ok=False)["error"]["message"])
        self.cli("update", "cli", "--candidate", successor, ok=False)
        for failure in self.refused_release("--tag", new, "--commit", commits[new]):
            self.assertIn("Use --candidate", " ".join(failure.split()))
        for failure in self.refused_release("--candidate", successor):
            self.assertIn("Keep the stable CLI", " ".join(failure.split()))
        self.prev.write_bytes(b"conflict")
        self.assertIn("offline recovery", self.cli(*args, ok=False)["error"]["message"])
        self.assertEqual(self.prev.read_bytes(), b"conflict")
        self.prev.unlink()
        for tag, name in ((new, "NOTICE.sigstore.json"), (old, native + ".sigstore.json")):
            signature = releases / tag / name
            original = signature.read_bytes()
            try:
                signature.write_bytes(b"invalid")
                self.cli(*args, ok=False)
            finally:
                signature.write_bytes(original)
        stable = releases / old / native
        try:
            shutil.copyfile(fixtures / new / native, stable)
            sign_fixture(old)
            self.assertIn("signed stable recovery", self.cli(*args, ok=False)["error"]["message"])
        finally:
            shutil.copyfile(fixtures / old / native, stable)
            sign_fixture(old)
        self.assertFalse(list(state.glob("plans/*.json")))
        pending = self.cli("uninstall", "cli")["id"]
        self.assertTrue(self.cli(*args)["request"]["candidate"])
        self.assertEqual(self.cli("work", pending)["items"][0]["status"], "unused")
        # A discarded or idle preview is harmless. An ambiguous start is not.
        marker = state / "plans" / (pending + ".used")
        marker.write_text("{}")
        marker.chmod(0o600)
        self.assertIn("unfinished work", self.cli(*args, ok=False)["error"]["message"])
        self.check_live(old)

    def test_trial_cannot_launch_at_staging(self):
        self.install()
        binary = releases / new / native
        try:
            binary.write_text("#!/bin/sh\nexit 1\n")
            sign_fixture(new)
            self.publish_trial()
            plan = self.cli("update", "cli", "--candidate", new)["id"]
            self.assertIn("version check", self.check_stopped(plan, "rename", digest(binary)))
            self.assertFalse(self.prev.exists())
            self.check_live(old)
        finally:
            shutil.copyfile(fixtures / new / native, binary)
            sign_fixture(new)

    def check_trial_recovery(self, *, interrupted=False, withdrawn=False):
        self.install()
        stable, _ = self.publish_trial()
        tool = self.save_tool(old)
        setting = state / "services" / "trial" / "settings"
        setting.parent.mkdir(mode=0o700, parents=True)
        state.chmod(0o700)
        setting.write_text("synthetic setting")
        setting.chmod(0o600)
        retained = (setting.stat().st_ino, digest(setting))
        args = ("update", "cli", "--candidate", new, "--plan")
        review = self.cli(*args)
        plan = review["id"]
        # Lose the response. Recovery cannot rely on another download or on
        # invoking any command from the installed candidate.
        subprocess.run([live, "--json", "apply", "--plan", plan], stdout=subprocess.DEVNULL,
                       check=True, timeout=30)
        if withdrawn:
            (api / "list").write_text(json.dumps([stable]))
        requests = (api / "requests").read_bytes()
        live.chmod(0o644)
        with self.assertRaises(PermissionError):
            subprocess.run([live, "--version"], timeout=10)
        journal = state / "operations.jsonl"
        before, after = digest(self.prev), digest(live)
        if interrupted:
            start, _ = journal.read_bytes().splitlines(keepends=True)
            journal.write_bytes(start)
            self.check_evidence(tool, plan, before, after, 2)
            self.guide_step(self.rollback, self.rollback_inputs(plan), ok=False)
            self.assertEqual((api / "requests").read_bytes(), requests)
            self.assertEqual(digest(live), after)
            self.assertEqual((journal.read_bytes(), digest(self.prev)), (start, before))
            return
        evidence = journal.read_bytes()
        self.check_evidence(tool, plan, before, after)
        self.guide_step(self.rollback, self.rollback_inputs(plan))
        self.assertEqual((api / "requests").read_bytes(), requests)
        self.check_live(old)
        self.assertTrue(live.samefile(self.prev))
        self.assertEqual(self.cli("work", plan)["items"][0]["status"], "applied")
        if withdrawn:
            self.cli(*args, ok=False)
        else:
            fresh = self.cli(*args)
            self.assertNotEqual(fresh["id"], plan)
            self.assertEqual(fresh["request"], review["request"])
            self.assertEqual(fresh["impact"], review["impact"])
            self.assertEqual(self.cli("work", fresh["id"])["items"][0]["status"], "unused")
        refused = self.cli("apply", "--plan", plan, ok=False)
        self.assertIn("already consumed", refused["error"]["message"])
        self.check_live(old)
        self.assertTrue(live.samefile(self.prev))
        self.assertEqual((setting.stat().st_ino, digest(setting)), retained)
        self.assertEqual(journal.read_bytes(), evidence)

    def test_trial_interrupted_after_rename_needs_investigation(self):
        self.check_trial_recovery(interrupted=True, withdrawn=True)

    def test_trial_lost_reply_withdrawal_and_recovery_when_candidate_will_not_start(self):
        self.check_trial_recovery(withdrawn=True)

    def test_trial_review_after_rollback_requires_fresh_approval(self):
        self.check_trial_recovery()

    def test_trial_promotion_and_next_stable_without_a_subscription(self):
        self.install()
        stable, trial = self.publish_trial()
        with self.launcher(save=True) as term:
            self.assertIn(old, term.expect("Type save to continue. Enter cancels."))
            term.send("save\n")
            term.expect("No installation requested.")
            term.finish()
        preview = self.cli("update", "cli", "--candidate", new)
        self.assertEqual(preview["request"], dict(action="update", target="cli", candidate=True,
                                                  tag=new, commit=commits[new]))
        with self.terminal([live, "resume"], width=80) as term:
            self.assertNotIn(preview["id"], term.expect("> "))
            term.send("1\n")
            self.assertIn("Recheck on", term.expect("> "))
            term.send("y\n")
            review = term.question()
            self.assertNotIn(preview["id"], review)
            self.assertIn("One-time prerelease", review)
            self.assertIn(f"Try CLI candidate {new} on {socket.gethostname()}? [y/N]", review)
            term.send("y\n")
            term.expect(f"Stacksmith {new} installed.")
            term.finish()
        # Save, preview, recheck and apply with lightweight tags and one
        # release page fit within a single unauthenticated GitHub API window.
        calls = (api / "requests").read_text().splitlines()
        self.assertLessEqual(len(calls), 52)
        self.assertEqual(sum(url.endswith("/branches/main") for url in calls), 4)
        self.check_live(new)
        inode = live.stat().st_ino
        for records in ([stable, trial], [stable]):
            (api / "list").write_text(json.dumps(records))
            self.assertIn("Refusing a downgrade", self.cli("update", "cli", ok=False)["error"]["message"])
        promoted = dict(trial, prerelease=False)
        (api / "list").write_text(json.dumps([stable, promoted]))
        (api / "latest").write_text(json.dumps(promoted))
        with self.terminal([live, "update"]) as term:
            term.finish()
            self.assertEqual(" ".join(term.transcript[term.stdout].decode().split()),
                             f"Stacksmith {new} is the latest stable version.")
        self.assertEqual(live.stat().st_ino, inode)
        self.publish(successor, release_id=78)
        followup = self.cli("update", "cli")
        self.assertTrue(followup["request"]["publishedStable"])
        self.assertNotIn("candidate", followup["request"])
        self.assertEqual(followup["request"]["tag"], successor)
        result = self.cli("apply", "--plan", followup["id"])
        self.addCleanup(Path(result["previous"]).unlink)
        self.check_live(successor)
        self.assertEqual(self.cli("work", preview["id"])["items"][0]["status"], "applied")

    def test_successful_update_then_documented_rollback(self):
        self.install()
        self.check_licenses()
        original = live.stat().st_ino
        plan = self.plan()
        result = self.cli("apply", "--plan", plan)
        self.assertEqual(result["status"], "applied")
        self.assertEqual(result["previous"], str(self.prev))
        self.assertEqual(result["commit"], commits[new])
        self.assertEqual(self.prev.stat().st_ino, original)
        self.assertEqual(digest(self.prev), digest(fixtures / old / native))
        self.cli("apply", "--plan", plan, ok=False)
        self.cli(*self.args, ok=False)
        self.check_live(new)
        self.check_licenses()
        proc = subprocess.run(["/bin/bash", "-p", "-c", self.rollback], text=True,
                              input=self.rollback_inputs(plan), capture_output=True, timeout=30)
        self.assertEqual(proc.returncode, 0, proc)
        self.check_live(old)
        self.check_licenses()
        # Restoring the original binary must not make a consumed approval usable again.
        self.cli("apply", "--plan", plan, ok=False)
        self.check_live(old)

    def rollback_inputs(self, plan):
        return f"{digest(fixtures / old / native)}\n{digest(fixtures / new / native)}\n{plan}\n"

    def guide_step(self, script, answers="", ok=True):
        result = subprocess.run(["/bin/bash", "-p", "-c", script], input=answers, text=True,
                                capture_output=True, timeout=30)
        self.assertEqual(result.returncode == 0, ok, result)
        self.assertNotIn("\033", result.stdout + result.stderr)
        return result

    def install_previous(self, tag=previous):
        self.prev = live.with_name("stacksmith.previous-" + digest(fixtures / tag / native))
        # The older installer forwards tool diagnostics and predates the new
        # next-step text. Capture its output without relaying it to the CI log.
        installed = self.run_installer(tag, commits[tag])
        self.assertEqual(installed.returncode, 0)
        self.assertIn("Installed Stacksmith " + tag, installed.stdout)
        self.assertIn(str(live), installed.stdout)
        if tag in (v050, candidate):
            self.assertIn("\nstacksmith setup\n", installed.stdout)
        else:
            self.assertIn("\nstacksmith --version\nstacksmith status\n", installed.stdout)
            self.assertNotIn("stacksmith setup", installed.stdout)
        self.check_live(tag)

    def test_published_v020_rechecks_candidate_signature_on_apply(self):
        self.install_previous()
        plan = self.cli("update", "cli", "--tag", candidate, "--commit", commits[candidate])["id"]
        bundle = releases / candidate / "SHA256SUMS.sigstore.json"
        original = bundle.read_bytes()
        try:
            bundle.write_text("invalid")
            failed = self.guide_step(self.approve, plan + "\n", ok=False)
            self.assertIn("signature or workflow identity mismatch for SHA256SUMS", failed.stderr)
        finally:
            bundle.write_bytes(original)
        self.assertFalse((state / "plans" / (plan + ".used")).exists())
        self.assertFalse(self.prev.exists())
        self.check_live(previous)

    def test_upgrade_from_published_v010_to_v060_and_rollback(self):
        self.install_previous(legacy)
        before, after = (digest(fixtures / tag / native) for tag in (legacy, candidate))
        review = self.guide_step(self.upgrade, f"{candidate}\n{commits[candidate]}\n").stdout
        version, _ = json.JSONDecoder().raw_decode(review)
        self.assertEqual(version["version"], legacy)
        self.assertIn(f"Replace {live} with {candidate}", review)
        self.assertIn(commits[candidate], review)
        self.assertIn(f"SHA256 {before} -> {after}", review)
        self.assertIn(str(self.prev), review)
        # Use the exact ID the operator saw. A second JSON plan would have
        # a different ID and would not test the documented transition.
        command = review.splitlines()[-1].strip()
        self.assertRegex(command, r"^stacksmith apply --plan [0-9a-f]{64}$")
        plan = command.split()[-1]
        self.guide_step(self.approve, plan, ok=False)  # EOF before Enter
        short = self.guide_step(self.approve, plan[:-1] + "\n", ok=False)
        self.assertIn("apply requires a plan ID", short.stderr)
        marker = state / "plans" / (plan + ".used")
        self.assertFalse(marker.exists())
        self.check_live(legacy)

        receipt = self.guide_step(self.approve, plan + "\n").stdout
        self.assertIn(f"Confirm {candidate}", receipt)
        self.assertIn(str(self.prev), receipt)
        self.check_live(candidate)
        self.assertEqual(digest(self.prev), before)
        self.check_licenses()
        check = self.guide_step(self.after_upgrade, ok=False)
        self.assertEqual(check.returncode, 2)  # No Docker in this container.
        self.assertIn(f"Stacksmith {candidate}", check.stdout)
        self.assertIn("Partial inspection", check.stdout)

        journal = state / "operations.jsonl"
        audit = journal.read_bytes()
        entries = [json.loads(line) for line in audit.splitlines()]
        self.assertEqual([(r["id"], r["status"]) for r in entries], [(plan, "started"), (plan, "applied")])
        self.assertEqual(entries[-1]["commit"], commits[candidate])
        self.assertEqual(entries[-1]["previous"], str(self.prev))
        self.check_evidence(self.save_tool(), plan, before, after)
        self.guide_step(self.rollback, f"{before}\n{after}\n{plan}\n")
        self.check_live(legacy)
        refused = self.cli("apply", "--plan", plan, ok=False)
        self.assertIn("already consumed", refused["error"]["message"])
        self.assertTrue(marker.is_file())
        self.assertEqual(journal.read_bytes(), audit)
        self.check_live(legacy)

    def save_tool(self, tag=candidate):
        saved = self.guide_step(self.strict_save, f"{tag}\n{commits[tag]}\nsave\n")
        directory = Path(saved.stdout.split("saved under\n")[1].splitlines()[0])
        self.assertEqual(directory.parent, Path("/root"))
        self.assertEqual(directory.stat().st_mode & 0o777, 0o700)
        self.assertEqual({p.name for p in directory.iterdir()}, {"install.sh", "install.sh.sigstore.json"})
        self.assertEqual(digest(directory / "install.sh"), digest(fixtures / tag / "install.sh"))
        return directory

    def check_evidence(self, directory, plan, before, after, code=0, *, no_change=None):
        def snapshot():
            files = [live, self.prev, *directory.iterdir(), state / "operations.jsonl",
                     state / "lock", *(state / "plans").iterdir()]
            return {p: (p.lstat().st_ino, p.lstat().st_mtime_ns, p.lstat().st_mode,
                        os.readlink(p) if p.is_symlink() else digest(p))
                    for p in files if p.is_symlink() or p.exists()}
        original = snapshot()
        proc = subprocess.run(["/bin/bash", "-p", "-c", self.offline], cwd=directory,
                              input=f"{plan}\n{before}\n{after}\n", text=True, capture_output=True, timeout=15)
        self.assertEqual(proc.returncode, code, proc)
        self.assertIn("Signatures unavailable", proc.stdout)
        self.assertNotIn("Traceback", proc.stderr)
        self.assertNotIn("example.invalid", proc.stdout + proc.stderr)
        self.assertFalse(Path("/executed").exists())
        if code != 1:
            self.assertEqual(proc.stderr, "")
        if code == 0:
            self.assertIn("Applied receipt agrees", proc.stdout)
        elif no_change:
            self.assertEqual(code, 2)
            self.assertIn(no_change, proc.stdout)
            for warning in ("Durability unconfirmed", "reconcile", "Outcome:", "Journal:"):
                self.assertNotIn(warning, proc.stdout)
        elif code == 2:
            self.assertIn("Durability unconfirmed", proc.stdout)
        self.assertEqual(snapshot(), original)
        return proc.stdout + proc.stderr

    def test_upgrade_from_published_v020_using_readme_then_rollback(self):
        directory = self.save_tool()
        self.assertFalse(live.exists() or state.exists())
        self.install_previous()
        before, after = (digest(fixtures / t / native) for t in (previous, candidate))
        terminal = runpy.run_path(str(fixtures / "terminal.py"))["Terminal"]
        env = {"TERM": "dumb", "PATH": "/usr/local/bin:/usr/bin:/bin"}
        with terminal(["/bin/bash", "-p", "-c", self.legacy_menu], env, 80) as term:
            term.expect("> ")
            term.send("11\n")
            term.expect("> ")
            term.send(candidate + "\n")
            term.expect("> ")
            term.send(commits[candidate] + "\n")
            review = term.expect("Decision")
            for value in (before, after, commits[candidate], str(self.prev)):
                self.assertIn("\n" + value + "\n", review)
            plan = review.split("Single-use plan ID\n")[1].splitlines()[0]
            self.check_live(previous)
            term.send("apply " + plan + "\n")
            term.expect("applied")
            term.finish()
        self.check_live(candidate)
        self.check_licenses()
        self.check_evidence(directory, plan, before, after)
        self.assertEqual(self.cli("work", plan)["items"][0]["status"], "applied")
        self.guide_step(self.rollback, f"{before}\n{after}\n{plan}\n")
        self.check_live(previous)
        self.cli("apply", "--plan", plan, ok=False)
        self.check_live(previous)

    def test_published_v040_stable_update_and_rollback(self):
        self.install_previous(current)
        before, after = (digest(fixtures / t / native) for t in (current, candidate))
        self.publish(candidate)
        preview = self.cli("update", "cli", "--plan")
        request = preview["request"]
        self.assertEqual((request["action"], request["target"], request["tag"], request["commit"]),
                         ("update", "cli", candidate, commits[candidate]))
        self.assertTrue(request["publishedStable"])
        self.check_live(current)
        plan = preview["id"]
        receipt = self.cli("apply", "--plan", plan)
        self.assertEqual(receipt["previous"], str(self.prev))
        self.check_live(candidate)
        self.assertEqual(self.cli("work", plan)["items"][0]["status"], "applied")
        self.cli("apply", "--plan", plan, ok=False)
        self.guide_step(self.rollback, f"{before}\n{after}\n{plan}\n")
        self.check_live(current)
        self.cli("apply", "--plan", plan, ok=False)

    def test_published_v050_ordinary_update_ignores_prerelease_and_rolls_back(self):
        self.assertEqual((fixtures / (v050 + ".commit")).read_text().strip(), commits[v050])
        self.install_previous(v050)
        before, after = (digest(fixtures / tag / native) for tag in (v050, candidate))
        self.publish(candidate)
        stable = json.loads((api / "latest").read_bytes())
        trial = dict(stable, id=77, tag_name=new, prerelease=True)
        (api / "list").write_text(json.dumps([trial, stable]))
        with self.terminal([live, "update"], width=80) as term:
            # The published v0.5.0 updater still prints its full evidence.
            review = term.expect("> ")
            self.assertIn("Press Enter to decide later.", " ".join(review.split()))
            self.assertIn("[y/N]", review)
            self.assertNotIn("apply --plan", review)
            plan = review.split("Single-use plan ID\n")[1].splitlines()[0]
            self.assertRegex(plan, r"^[0-9a-f]{64}$")
            self.assertFalse((state / "plans" / (plan + ".used")).exists())
            for value in (before, after, commits[candidate], str(self.prev)):
                self.assertIn("\n" + value + "\n", review)
            self.assertNotIn(new, review)
            self.check_live(v050)
            term.send("y\n")
            term.expect("Installed Stacksmith " + candidate)
            term.finish()
        self.check_live(candidate)
        self.assertEqual(self.cli("work", plan)["items"][0]["status"], "applied")
        self.check_evidence(self.save_tool(), plan, before, after)
        self.guide_step(self.rollback, f"{before}\n{after}\n{plan}\n")
        self.check_live(v050)
        self.cli("apply", "--plan", plan, ok=False)

    def test_upgrade_from_published_v030_still_needs_its_system_verifier(self):
        self.install_previous(recent)
        before, after = (digest(fixtures / t / native) for t in (recent, candidate))
        self.without_system_cosign()
        answers = f"{candidate}\n{commits[candidate]}\n"
        failed = self.guide_step(self.upgrade, answers, ok=False)
        self.assertIn("Cosign", failed.stderr)
        self.assertFalse(downloads.exists())
        self.check_live(recent)
        # Model the trusted regular executable from the compatibility guide.
        shutil.copyfile(releases / "cosign", cosign)
        cosign.chmod(0o755)
        review = self.guide_step(self.upgrade, answers).stdout
        plan = review.split("Single-use plan ID\n")[1].splitlines()[0]
        for value in (before, after, commits[candidate], str(self.prev)):
            self.assertIn("\n" + value + "\n", review)
        self.guide_step(self.approve, plan + "\n")
        self.check_live(candidate)
        self.check_evidence(self.save_tool(), plan, before, after)
        self.guide_step(self.rollback, f"{before}\n{after}\n{plan}\n")
        self.check_live(recent)
        self.cli("apply", "--plan", plan, ok=False)
        self.check_live(recent)

    def test_online_check_compares_bytes_and_never_runs_an_installed_or_downloaded_file(self):
        directory = self.save_tool()

        def compare(tag, ok=False):
            proc = subprocess.run(["/bin/bash", "-p", "-c", self.online], cwd=directory,
                                  input=f"{tag}\n{commits[tag]}\n", text=True, capture_output=True, timeout=30)
            self.assertEqual(proc.returncode, 0 if ok else 1, proc)
            self.assertNotIn("example.invalid", proc.stdout + proc.stderr)
            self.assertFalse(Path("/executed").exists() or state.exists())
            return proc.stdout + proc.stderr

        self.assertIn("path absent", compare(old))
        self.install()
        live.chmod(0o644)  # Cannot start.
        self.assertIn(f"Installed bytes match {old}", compare(old, ok=True))
        self.assertEqual(live.stat().st_mode & 0o777, 0o644)
        self.assertIn("installed bytes differ", compare(new))
        # A working copy reporting the same version can still have different bytes.
        live.chmod(0o755)
        with live.open("ab") as f:
            f.write(b"other build")
        self.assertEqual(self.cli("--version")["version"], old)
        self.assertIn("installed bytes differ", compare(old))
        # Even two identical executable scripts must only be compared as files.
        payload = releases / old / native
        try:
            executable(live, "#!/bin/sh\ntouch /executed\n")
            shutil.copyfile(live, payload)
            sign_fixture(old)
            self.assertIn("Installed bytes match", compare(old, ok=True))
            self.assertEqual(digest(payload), digest(live))
            live.unlink()
            live.symlink_to(payload)
            self.assertIn("unsafe installed", compare(old))
            self.assertTrue(live.is_symlink())
        finally:
            shutil.copyfile(fixtures / old / native, payload)
            sign_fixture(old)

    def test_offline_interrupt_while_entering_the_review(self):
        directory = self.save_tool(old)
        with self.terminal(["/bin/bash", "-p", directory / "install.sh", "--offline"], width=20) as term:
            term.expect("Reviewed plan ID", error=True)
            term.process.send_signal(signal.SIGINT)
            term.expect("Offline check interrupted", error=True)
            term.finish(130)
            self.assertNotIn(b"Traceback", term.transcript[term.stderr])
            term.record("interrupt the signed offline check")
        self.assertFalse(live.exists() or state.exists())

    def test_offline_discarded_removal_still_checks_the_installed_file(self):
        directory = self.save_tool(old)
        self.install()
        before = digest(live)
        plan = self.cli("uninstall", "cli")["id"]
        self.assertEqual(self.cli("work", "discard", plan)["items"][0]["status"], "discarded")
        output = self.check_evidence(directory, plan, before, "-", 2, no_change="Review discarded. No start recorded.")
        self.assertIn("CLI removal", output)
        self.assertIn("Live file: old", output)
        live.unlink()  # A discarded review cannot explain a missing file.
        conflict = self.check_evidence(directory, plan, before, "-", 1)
        self.assertIn("Path changed without a consumed marker", conflict)
        self.assertNotIn("Review discarded", conflict)

    def test_offline_interrupted_rename_and_conflicting_evidence(self):
        directory = self.save_tool(old)
        self.install()
        plan = self.plan()
        before, after = (digest(fixtures / t / native) for t in (old, new))
        unused = self.check_evidence(directory, plan, before, after, 2, no_change="No start recorded for this review.")
        self.assertIn("CLI update", unused)
        self.assertIn("Live file: old", unused)
        self.assertNotIn("discarded", unused)
        self.assertNotIn(str(self.prev), unused)
        self.cli("apply", "--plan", plan)
        journal = state / "operations.jsonl"
        start, end = journal.read_bytes().splitlines(keepends=True)
        live.chmod(0o644)
        applied = self.check_evidence(directory, plan, before, after)
        self.assertIn("Live file: new", applied)
        self.assertNotIn("Journal: applied", applied)
        self.assertIn(str(live), applied.splitlines())
        self.assertIn(str(self.prev), applied.splitlines())
        journal.write_bytes(start)  # Lose the final receipt after rename.
        self.assertIn("Journal: started", self.check_evidence(directory, plan, before, after, 2))
        journal.write_bytes(b"")
        self.assertIn("marker only", self.check_evidence(directory, plan, before, after, 2))
        journal.write_bytes(start + end.replace(b'"applied"', b'"failed"'))  # Late directory sync failure.
        output = self.check_evidence(directory, plan, before, after, 2)
        self.assertIn("Live file: new", output)
        self.assertIn("Journal: failed", output)
        self.assertNotIn("Outcome:", output)
        self.assertIn("Do not replay", output)
        for invalid in (start + end[:-1], end, start + end + end, start + end.replace(b'"cli"', b'"other"')):
            journal.write_bytes(invalid)
            self.check_evidence(directory, plan, before, after, 1)
        journal.write_bytes(start + end)
        marker = state / "plans" / (plan + ".used")
        original = marker.read_bytes()
        marker.write_bytes(original.replace(b'"started"', b'"applied"'))
        self.check_evidence(directory, plan, before, after, 1)
        expires = json.loads(marker.with_suffix(".json").read_bytes())["expires"]

        def change(data, **fields):
            return json.dumps(dict(json.loads(data), **fields)).encode() + b"\n"

        for altered in (change(start, schemaVersion=True), change(start, time="yesterday"),
                        change(start, stoppedBefore="dispatch"),
                        change(start, time=expires)):
            marker.write_bytes(altered)
            journal.write_bytes(altered + end)
            self.check_evidence(directory, plan, before, after, 1)
        marker.write_bytes(original)
        for altered in (change(end, schemaVersion=1.0), change(end, time=True),
                        change(end, stoppedBefore="rename"),
                        change(end, status="failed", stoppedBefore="rename"),  # New bytes are live.
                        change(end, status="failed", stoppedBefore="unlink"),
                        change(end, time="2000-01-01T00:00:00Z")):
            journal.write_bytes(start + altered)
            self.check_evidence(directory, plan, before, after, 1)
        journal.write_bytes(start + end)
        self.check_evidence(directory, plan, "a" * 64, after, 1)
        with (state / "lock").open("rb") as lock:
            fcntl.flock(lock, fcntl.LOCK_EX)
            self.assertIn("active", self.check_evidence(directory, plan, before, after, 1))
        live.chmod(0o777)
        self.assertIn("Unsafe", self.check_evidence(directory, plan, before, after, 1))
        executable(live, "#!/bin/sh\ntouch /executed\n")
        self.assertIn("Live file: unknown", self.check_evidence(directory, plan, before, after, 1))
        shutil.copyfile(fixtures / new / native, live)
        self.prev.unlink()
        self.assertIn("missing", self.check_evidence(directory, plan, before, after, 1))
        self.prev.symlink_to(live)
        self.assertIn("Unsafe", self.check_evidence(directory, plan, before, after, 1))

    def test_offline_interrupted_unlink(self):
        directory = self.save_tool()
        self.install_previous()
        before = digest(live)
        plan = self.cli("uninstall", "cli")["id"]
        self.cli("apply", "--plan", plan)
        self.assertIn("Live file: absent", self.check_evidence(directory, plan, before, "-"))
        journal = state / "operations.jsonl"
        start, end = journal.read_bytes().splitlines(keepends=True)
        journal.write_bytes(start)
        self.assertIn("Live file: absent", self.check_evidence(directory, plan, before, "-", 2))
        journal.write_bytes(start + end.replace(b'"applied"', b'"failed"'))
        output = self.check_evidence(directory, plan, before, "-", 2)
        self.assertIn("Live file: absent", output)
        self.assertIn("Journal: failed", output)
        self.assertFalse(live.exists())

    def test_rollback_refuses_a_start_without_a_final_receipt(self):
        self.install()
        plan = self.plan()
        self.cli("apply", "--plan", plan)
        # Both hashes match but the final record did not survive the crash.
        journal = state / "operations.jsonl"
        first, _ = journal.read_bytes().splitlines(keepends=True)
        journal.write_bytes(first)
        live.chmod(0o644)
        result = self.guide_step(self.rollback, self.rollback_inputs(plan), ok=False)
        self.assertIn("Cannot confirm the applied update", result.stderr)
        self.assertEqual(digest(live), digest(fixtures / new / native))
        self.assertEqual(digest(self.prev), digest(fixtures / old / native))
        self.assertEqual(journal.read_bytes(), first)

    def test_rollback_rechecks_the_consumed_marker_under_lock(self):
        self.install()
        plan = self.plan()
        self.cli("apply", "--plan", plan)
        marker = state / "plans" / (plan + ".used")
        original = marker.read_bytes()
        marker.unlink()
        for content, mode in ((None, None), (original, 0o644),
                              (original.replace(b'"started"', b'"failed"'), 0o600)):
            if content:
                marker.write_bytes(content)
                marker.chmod(mode)
            self.guide_step(self.rollback, self.rollback_inputs(plan), ok=False)
            self.check_live(new)
            self.assertEqual(digest(self.prev), digest(fixtures / old / native))

    def test_guide_lost_receipt_broken_cli_rollback_removal_and_return(self):
        self.install()
        self.guide_step(self.upgrade, f"{new}\n{commits[new]}", ok=False)
        self.assertFalse(list(state.glob("plans/*.json")))
        preview = self.guide_step(self.upgrade, f"{new}\n{commits[new]}\n")
        self.assertIn(f"Stacksmith {old} to {new}", preview.stdout)
        self.assertIn(commits[new], preview.stdout)
        plan = self.preview_id(preview.stdout)
        evidence = (state / "cli-recovery" / (plan + ".v2")).read_text()
        for value in (digest(fixtures / old / native), digest(fixtures / new / native),
                      commits[new], str(self.prev)):
            self.assertIn(value, evidence)
        self.assertIn(f"\nsudo stacksmith apply --plan {plan}\n", preview.stdout)
        # Lose the response after commit. Establish the outcome without replay.
        subprocess.run([live, "--json", "apply", "--plan", plan], check=True,
                       stdout=subprocess.DEVNULL, timeout=30)
        self.assertEqual(digest(live), digest(fixtures / new / native))
        journal = state / "operations.jsonl"
        records = [json.loads(line) for line in journal.read_text().splitlines()]
        self.assertEqual([r["status"] for r in records if r["id"] == plan], ["started", "applied"])
        live.chmod(0o644)  # The new CLI cannot start, even for --version.
        with self.assertRaises(PermissionError):
            subprocess.run([live, "--version"], timeout=10)
        answers = self.rollback_inputs(plan)
        for bad in (answers.replace(plan, "0" * 64),
                    answers.replace(digest(live), "0" * 64),
                    answers.replace(digest(self.prev), "0" * 64)):
            self.guide_step(self.rollback, bad, ok=False)
            self.assertEqual(digest(live), digest(fixtures / new / native))
        # A real live hash and an applied ID with the same previous file
        # are insufficient when the replacement belongs to another update.
        replacement = live.read_bytes()
        live.write_bytes(replacement + b"other update")
        mismatch = answers.replace(digest(fixtures / new / native), digest(live))
        result = self.guide_step(self.rollback, mismatch, ok=False)
        self.assertIn("reviewed digests", result.stderr)
        self.assertEqual(live.read_bytes(), replacement + b"other update")
        live.write_bytes(replacement)
        self.guide_step(self.rollback, answers)
        self.check_live(old)
        status = subprocess.run([live, "status", "--json"], capture_output=True, text=True, timeout=10)
        self.assertEqual(status.returncode, 2, status)
        self.assertFalse(json.loads(status.stdout)["docker"])
        self.assertEqual(status.stderr, "")

        data = [state / "services/app/secrets.env", Path("/etc/stacksmith/config"),
                live.with_name("stacksmith-extra"), Path("/srv/test-volume/data")]
        for path in data:
            path.parent.mkdir(parents=True, exist_ok=True)
            self.assertFalse(path.exists() or path.is_symlink())
            path.write_text("unrelated-private-data")
            if not path.is_relative_to(state):
                # tearDown archives state. Keep unrelated fixture files
                # out of the next simulated host's removal inventory.
                self.addCleanup(path.unlink)
            path.chmod(0o600)
        retained = {p: (p.stat().st_ino, digest(p)) for p in [self.prev, *data]}
        audit = journal.read_bytes()
        self.assertIn("Path still present", self.guide_step(self.verify_removed, ok=False).stderr)
        output = self.guide_step(self.preview).stdout
        self.assertIn("fleet callers", output)
        self.assertIn("Services keep running", output)
        self.assertIn("\n" + str(live) + "\n", output)
        self.assertNotIn("unrelated-private-data", output)
        removal = self.preview_id(output)
        self.check_live(old)
        result = self.cli("apply", "--plan", removal)
        self.assertEqual((result["action"], result["status"]), ("uninstall", "applied"))
        self.assertFalse(live.exists() or live.is_symlink())
        self.assertIn("Installed path absent", self.guide_step(self.verify_removed).stdout)
        self.install()
        self.cli("apply", "--plan", removal, ok=False)
        self.check_live(old)
        self.assertTrue(journal.read_bytes().startswith(audit))
        for path, expected in retained.items():
            self.assertEqual((path.stat().st_ino, digest(path)), expected)

    def preview_id(self, output):
        # The one copyable authorization is enough. Do not print the ID
        # again as a separate lesson about how Stacksmith stores work.
        match = re.search(r"^sudo stacksmith apply --plan ([a-f0-9]{64})$", output, re.M)
        self.assertIsNotNone(match, output)
        key = match[1]
        self.assertEqual(output.count(key), 1)
        self.assertNotIn("Single-use plan ID", output)
        return key

    def update_output(self, *args, pipe=False, code=0, context=""):
        """Capture an installed command that should finish without a question."""
        task = "installed " + context + re.sub(r"\b[a-f0-9]{64}\b", "<id>", " ".join(args))
        task = re.sub(r"\b[a-f0-9]{40}\b", "<commit>", task)
        if pipe:
            proc = subprocess.run([live, *args], input="yes\n", capture_output=True, text=True, timeout=30)
            out, err = proc.stdout, proc.stderr
            self.assertEqual(proc.returncode, code, (task, out, err))
            if not code:
                self.assertEqual(err, "")
            record = runpy.run_path(str(fixtures / "terminal.py"))["record_session"]
            record(task, "pipe", code, out, err, "untrusted tool output")
        else:
            with self.terminal([live, *args]) as term:
                term.finish(code)
                out, err = (term.transcript[fd].decode().replace("\r", "") for fd in (term.stdout, term.stderr))
                term.record(task, "untrusted tool output")
        self.assertNotRegex(out + err, r"\x1b|> |\[y/N\]")
        if code:
            self.assertEqual(out, "")
        return out, err

    def refused_release(self, *options):
        for pipe in (False, True):
            for flags in ((), ("--verbose",)):
                _, err = self.update_output("update", "cli", *options, *flags, pipe=pipe, code=1)
                yield err

    def expect_decision(self, term, *, removal=False, version=new):
        summary = term.expect("> ")
        prompt = " ".join(summary.split())
        self.assertIn("Type details for the full review.", prompt)
        self.assertIn("Press Enter to decide later.", prompt)
        for hidden in ("apply --plan", "Single-use plan ID", "SHA-256", "stacksmith-recover export",
                       "Are external callers", str(self.prev), digest(live)):
            self.assertNotIn(hidden, prompt)
        if removal:
            self.assertIn("Hand off SSH and fleet callers", prompt)
            self.assertIn("\n/var/lib/stacksmith/operations.jsonl\n", summary)
        else:
            self.assertIn("\nsudo stacksmith-recover\n", summary)
            self.assertIn("Services stay up.", prompt)
        # A pasted approval after details cannot be carried over.
        term.send("details\nyes\n")
        review = term.expect("> ")
        self.assertNotIn("apply --plan", review)
        plan = review.split("Single-use plan ID\n")[1].splitlines()[0]
        self.assertRegex(plan, r"^[0-9a-f]{64}$")
        saved = json.loads((state / "plans" / (plan + ".json")).read_text())
        host = saved["host"]
        if removal:
            self.assertIn(digest(live), review)
            self.assertIn(f"Remove the Stacksmith CLI from {host}? Type remove to continue.", prompt)
            self.assertNotIn("[y/N]", prompt)
        else:
            self.assertIn(f"Update Stacksmith to {version} on {host}? [y/N]", prompt)
        self.assertFalse((state / "plans" / (plan + ".used")).exists())
        return plan, review

    def test_published_v070_still_drives_its_own_update_to_v071(self):
        self.published_update()

    def test_verbose_published_v070_update_to_v071(self):
        self.published_update("--verbose")

    def published_update(self, *flags):
        # Both sides are rebuilt from their published source and checked
        # byte for byte against GitHub release assets, not this PR.
        start, target = "v0.7.0", "v0.7.1"
        self.publish(target)
        shutil.copy(fixtures / start / native, live)
        self.prev = live.with_name("stacksmith.previous-" + digest(live))
        self.assertFalse(live.with_name("stacksmith-recover").exists())
        self.check_live(start)
        with self.terminal([live, "update", *flags], width=80) as term:
            before = term.expect("> ")
            self.assertIn("Single-use plan ID", before)
            self.assertIn("SHA-256", before)
            self.assertIn("recovery tool", before)
            self.assertIn("[y/N]", before)
            term.send("y\n")
            term.finish()
            self.assertIn(b"stacksmith --version", term.transcript[term.stdout])
            term.record("published v0.7.0 to v0.7.1, missing helper" + (" --verbose" if flags else ""))
        self.check_live(target)
        self.assertEqual(digest(live.with_name("stacksmith-recover")), digest(fixtures / "recover-v2"))

    def check_routine_update(self, *args):
        self.install()
        self.assertEqual(digest(live.with_name("stacksmith-recover")), digest(fixtures / "recover"))
        verbose = "--verbose" in args
        task = " ".join(args)
        with self.terminal([live, *args], width=80 if "cli" in args else 44) as term:
            term.finish()
            summary = " ".join(term.transcript[term.stdout].decode().split())
            result = f"Updating Stacksmith from {old} to {new}. Services stay up. Stacksmith {new} installed."
            if verbose:
                self.assertTrue(summary.startswith(result), summary)
                self.assertIn("sudo stacksmith-recover", summary)
                self.assertIn(b"Checking that Stacksmith", term.transcript[term.stderr])
                for noise in ("SHA-256", "plan", "apply", "approval", "--version", "> ", self.prev.name):
                    self.assertNotIn(noise, summary)
            else:
                self.assertEqual(summary, result)
            self.assertNotIn(b"plan", term.transcript[term.stderr].lower())
            term.record(task + ", matching helper")
        self.check_live(new)
        marker, = state.glob("plans/*.used")
        self.assertEqual([json.loads(line)["status"] for line in (state / "operations.jsonl").read_bytes().splitlines()],
                         ["started", "applied"])
        self.assertTrue((state / "cli-recovery" / (marker.stem + ".v2")).is_file())
        with self.terminal([live, *args], width=80) as term:
            term.finish()
            answer = f"Stacksmith {new} is the latest stable version."
            if verbose:
                answer += " Compared versions only. The installed file was not checked against the signed release."
                self.assertIn(b"Checking the latest stable version", term.transcript[term.stderr])
            self.assertEqual(" ".join(term.transcript[term.stdout].decode().split()), answer)
            term.record(task + ", already current")
        self.assertEqual(list(state.glob("plans/*.used")), [marker])
        self.assertEqual(list(state.glob("plans/*.json")), [marker.with_suffix(".json")])

    def test_routine_stable_is_a_request_not_a_second_question(self):
        self.check_routine_update("update")

    def test_verbose_routine_update(self):
        self.check_routine_update("update", "--verbose")

    def test_explicit_cli_request(self):
        self.check_routine_update("update", "cli")

    def test_explicit_cli_request_and_verbose_have_the_same_narrow_scope(self):
        self.check_routine_update("update", "cli", "--verbose")

    def check_app_return(self, condition, *flags):
        # Pass a real saved app preview through two separate visits, then
        # update after the catalogue and simulated Docker socket are gone.
        self.install()
        fixture = runpy.run_path(str(fixtures / "readiness.py"))
        sock = Path("/var/run/docker.sock")
        root = fixture["MOCK"]
        self.assertEqual(set(os.listdir("/sys/class/net")), {"lo"})
        self.assertFalse(sock.exists() or sock.is_symlink())
        root.mkdir()
        self.addCleanup(shutil.rmtree, root, ignore_errors=True)
        self.addCleanup(sock.unlink, missing_ok=True)
        make_app = runpy.run_path(str(fixtures / "terminal.py"))["Walkthrough"].catalogue_app
        make_app(root, "demo", "CONTACT", managed=condition == "pending")
        task = "app " + condition + (" verbose" if flags else "")
        with UnixStreamServer(str(sock), fixture["Inventory"]) as engine:
            worker = threading.Thread(target=engine.serve_forever, args=(0.02,))
            worker.start()
            try:
                args = ["prepare", "demo", "--catalog", root, "--plan"]
                with self.terminal([live, *args, *flags], width=44) as term:
                    term.finish()
                    preview = " ".join(term.transcript[term.stdout].decode().split())
                    pending = condition == "pending"
                    self.assertEqual("No file changes needed" in preview, not pending, preview)
                    for action in ("Start now", "apply --plan", "stacksmith resume"):
                        self.assertEqual(action in preview, pending, preview)
                    term.record(task + " preview", "PRIVATE_VALUE", "EXISTING_VALUE")
                review, = state.glob("plans/*.json")
                key = review.stem
                if not pending:
                    # Explicit machine previews retain the same approval
                    # contract and keep local navigation evidence private.
                    public = self.cli(*args, *flags)
                    self.assertNotIn("noChangeObservation", public)
                    self.assertEqual(self.cli("work", public["id"])["items"][0]["status"], "unused")
            finally:
                engine.shutdown()
                worker.join()
        self.assertTrue((root / "inventory-called").exists())
        self.assertFalse((root / "unexpected").exists())
        sock.unlink()
        shutil.rmtree(root)
        item, = self.cli("work", key)["items"]
        self.assertEqual((item["status"], item["marker"], item["journal"]), ("unused", "absent", "absent"))
        if condition == "uncertain":
            marker = review.with_suffix(".used")
            marker.write_text("{}")
            marker.chmod(0o600)

        def read_work(label, *selection):
            with self.terminal([live, "work", *selection, *flags], width=44) as term:
                term.finish(2 if condition == "uncertain" else 0)
                term.record(task + " " + label, "PRIVATE_VALUE", "EXISTING_VALUE")
                return " ".join(term.transcript[term.stdout].decode().split())

        def read_preview(label, selected, status):
            self.assertEqual(self.cli("work", selected)["items"][0]["status"], status)
            detail = read_work(label, selected)
            self.assertIn("no change needed at preview", detail.lower())
            self.assertEqual("superseded" in detail, status == "superseded")
            self.assertIn("Host not rechecked.", detail)
            self.assertIn("CONTACT", detail)
            self.assertNotRegex(detail, "apply --plan|Original plan|work discard|stacksmith resume|starting again")

        # A returning operator may go straight to the read-only list.
        # Follow both the interactive and machine-generated IDs without
        # bringing back the checkout or the Docker socket.
        listing = read_work("work")
        checked = condition in ("checked", "explicit")
        self.assertEqual(key in listing, bool(flags) or not checked)
        self.assertEqual("sudo stacksmith work --verbose" in listing, not flags and not pending)
        if checked:
            self.assertEqual(listing.count("no change needed at preview"), 2)
            self.assertNotRegex(listing, "unused|stacksmith resume|apply --plan")
            read_preview("work on terminal preview", key, "unused")
            read_preview("work on JSON preview", public["id"], "unused")
            if condition == "explicit":
                self.apply_stable_after_checks((key, public["id"]), *flags)
                return
        elif pending:
            self.assertIn("unused", listing)
        else:
            self.assertIn("uncertain", listing)
        for visit in range(2):
            with self.terminal([live, "resume", *flags], width=44) as term:
                listing = term.question()
                self.assertEqual("Ready to review" in listing, pending, listing)
                if condition == "uncertain":
                    self.assertIn("Check before continuing", listing)
                if condition == "checked":
                    self.assertIn("no change needed at preview", listing)
                    term.send("1\n")
                else:
                    term.send("\n")
                term.finish()
                self.assertNotIn(b"Recheck on", term.transcript[term.stdout])
                if visit == 0:
                    term.record(task + " return")
        self.assertFalse((state / "operations.jsonl").exists())
        with self.terminal([live, "update", *flags], width=44) as term:
            if condition != "checked":
                prompt = term.question()
                self.assertIn("Other saved changes" if pending else "Earlier work may be incomplete", prompt)
                if not pending:
                    self.assertIn(b"sudo stacksmith work", term.transcript[term.stdout].splitlines())
                self.assertIn("[y/N]", prompt)
                term.send("\n")
            term.finish()
            if condition == "checked":
                self.assertNotIn(b"> ", term.transcript[term.stdout])
                self.assertNotIn(b"Other saved changes", term.transcript[term.stdout])
            term.record(task + " then update")
        self.check_live(new if condition == "checked" else old)
        self.assertTrue(review.exists())
        self.assertEqual(review.with_suffix(".used").exists(), condition == "uncertain")
        self.assertEqual((state / "operations.jsonl").exists(), condition == "checked")
        if condition == "checked":
            read_preview("work after CLI update", key, "superseded")
            read_preview("work on JSON preview after CLI update", public["id"], "superseded")

    def apply_stable_after_checks(self, app_ids, *flags):
        # Take the command printed by the stable preview on a later visit.
        # Neither earlier app check should be consumed by the CLI update.
        def run(*args):
            return self.update_output(*args, *flags, context="after app check | ")[0]

        self.assertEqual(run("-v").strip(), f"Stacksmith {old}")
        preview = run("update", "cli", "--plan")
        selected = self.preview_id(preview)
        self.assertNotIn(selected, app_ids)
        saved = json.loads((state / "plans" / (selected + ".json")).read_bytes())
        self.assertEqual(saved["request"], dict(action="update", target="cli", tag=new,
                                                commit=commits[new], publishedStable=True))
        self.check_live(old)
        journal = state / "operations.jsonl"
        self.assertFalse(journal.exists())
        receipt = run("apply", "--plan", selected)
        self.assertIn(f"Stacksmith {new} installed.", receipt)
        self.check_live(new)
        records = [json.loads(line) for line in journal.read_bytes().splitlines()]
        self.assertEqual([(r["id"], r["status"]) for r in records], [(selected, "started"), (selected, "applied")])
        self.assertEqual([p.stem for p in state.glob("plans/*.used")], [selected])

    def test_stable_preview_after_completed_app_checks(self):
        self.check_app_return("explicit")

    def test_verbose_stable_preview_after_completed_app_checks(self):
        self.check_app_return("explicit", "--verbose")

    def test_update_after_completed_check(self):
        self.check_app_return("checked")

    def test_verbose_update_after_completed_check(self):
        self.check_app_return("checked", "--verbose")

    def test_update_after_pending_change(self):
        self.check_app_return("pending")

    def test_verbose_update_after_pending_change(self):
        self.check_app_return("pending", "--verbose")

    def test_update_after_uncertain_attempt(self):
        self.check_app_return("uncertain")

    def test_verbose_update_after_uncertain_attempt(self):
        self.check_app_return("uncertain", "--verbose")

    def check_direct_revalidation(self, change, *flags):
        self.install()
        hold, ready = api / "hold-recheck", api / "rechecking"
        hold.touch()
        self.addCleanup(hold.unlink, missing_ok=True)
        self.addCleanup(ready.unlink, missing_ok=True)
        with self.terminal([live, "update", *flags]) as term:
            term.expect(f"Updating Stacksmith from {old} to {new}.")
            for _ in range(200):
                if ready.exists() or term.process.poll() is not None:
                    break
                time.sleep(0.05)
            self.assertTrue(ready.exists())
            plan, = state.glob("plans/*.json")
            self.assertTrue((state / "cli-recovery" / (plan.stem + ".v2")).is_file())
            if change == "lost terminal":
                term.process.send_signal(signal.SIGHUP)
            else:
                if change == "lost helper":
                    live.with_name("stacksmith-recover").unlink()
                elif change == "new publication":
                    self.publish(new, release_id=43)
                hold.unlink()
            term.finish(1)
            self.assertNotIn(b"> ", term.transcript[term.stdout])
            self.assertNotIn(b" installed.", term.transcript[term.stdout])
            self.assertNotIn(b"SHA-256", term.transcript[term.stderr])
            self.assertNotIn(b"apply --plan", term.transcript[term.stderr])
            if change == "lost helper":
                self.assertIn("install or replace stacksmith-recover", " ".join(term.transcript[term.stderr].decode().split()))
            if change == "lost terminal":
                self.assertIn(b"sudo stacksmith-recover", term.transcript[term.stderr])
            term.record("routine update stopped before replacement, " + change + (" --verbose" if flags else ""))
        self.assertFalse(self.prev.exists() or (state / "operations.jsonl").exists())
        self.assertFalse(list(state.glob("plans/*.used")))
        self.check_live(old)
        if change == "lost helper":
            self.assertFalse(live.with_name("stacksmith-recover").exists())

    def test_direct_update_cannot_add_a_helper_during_revalidation(self):
        self.check_direct_revalidation("lost helper")

    def test_verbose_update_cannot_add_a_helper_during_revalidation(self):
        self.check_direct_revalidation("lost helper", "--verbose")

    def test_direct_update_cannot_follow_a_new_publication(self):
        self.check_direct_revalidation("new publication")

    def test_verbose_update_cannot_follow_a_new_publication(self):
        self.check_direct_revalidation("new publication", "--verbose")

    def test_direct_update_disconnect_under_lock(self):
        self.check_direct_revalidation("lost terminal")

    def test_verbose_update_disconnect_under_lock(self):
        self.check_direct_revalidation("lost terminal", "--verbose")

    def check_pin_to_v071(self, *flags):
        self.install()
        prior = "v0.7.1"
        self.publish(prior, release_id=40)
        self.publish(new)
        helper = live.with_name("stacksmith-recover")
        argv = [live, "update", "cli", "--tag", prior, "--commit", commits[prior], *flags]
        with self.terminal(argv, width=44) as term:
            review = term.question()
            self.assertIn("Strict downgrade", review)
            self.assertIn("block future CLI updates and erasure", review)
            self.assertIn("sudo stacksmith-recover", review)
            term.send("yes\n")
            term.finish()
            term.record("review a downgrade to the earlier updater" + (" --verbose" if flags else ""))
        self.check_live(prior)
        self.assertEqual(digest(helper), digest(fixtures / "recover"))
        self.assertIn("recovery", self.cli("update", "cli", ok=False)["error"]["message"])
        with self.terminal([helper, "restore"], width=80) as term:
            self.assertIn("Restore only Stacksmith", term.question())
            term.send("restore\n")
            term.finish()
        self.check_live(old)

    def test_pin_to_v071_warns_and_preserves_offline_restore(self):
        self.check_pin_to_v071()

    def test_verbose_pin_to_v071(self):
        self.check_pin_to_v071("--verbose")

    def check_failed_version(self, *flags):
        self.install()
        # Same architecture, correctly signed bytes, unexpected version.
        candidate = releases / new / native
        try:
            shutil.copyfile(fixtures / successor / native, candidate)
            sign_fixture(new)
            with self.terminal([live, "update", *flags], width=80) as term:
                term.finish(1)
                self.assertNotIn(b"> ", term.transcript[term.stdout])
                failure = " ".join(term.transcript[term.stderr].decode().split())
                for fact in ("version check", "did not attempt to replace", "Do not replay", "sudo stacksmith-recover"):
                    self.assertIn(fact, failure)
                self.assertNotIn("may have changed", failure)
                self.assertEqual(failure.count("sudo stacksmith-recover"), 1)
                term.record("routine update, unexpected version" + (" --verbose" if flags else ""))
        finally:
            shutil.copyfile(fixtures / new / native, candidate)
            sign_fixture(new)
        self.check_live(old)
        self.assertFalse(self.prev.exists())
        receipt = json.loads((state / "operations.jsonl").read_bytes().splitlines()[-1])
        self.assertEqual((receipt["status"], receipt["stoppedBefore"]), ("failed", "rename"))

    def test_direct_failed_version_check_explains_what_did_not_run(self):
        self.check_failed_version()

    def test_verbose_failed_version_check(self):
        self.check_failed_version("--verbose")

    def check_absent_tool(self, width, accept, *flags):
        self.install()
        helper = live.with_name("stacksmith-recover")
        helper.unlink()
        with self.terminal([live, "update", *flags], width=width) as term:
            question = term.question()
            self.assertIn("Also install stacksmith-recover", question)
            self.assertIn("Services stay up.", question)
            self.assertIn("sudo stacksmith-recover", question)
            self.assertIn("[y/N]", question)
            self.assertFalse(helper.exists())
            self.assertFalse(list(state.glob("plans/*.used")))
            self.assertFalse(self.prev.exists())
            for saved in state.glob("plans/*.json"):
                review = state / "cli-recovery" / (saved.stem + ".v2")
                self.assertEqual(saved.read_bytes(), review.read_bytes())
                self.assertEqual(review.stat().st_mode & 0o777, 0o600)
            term.send("y\n" if accept else "\n")
            term.finish()
            output = term.transcript[term.stdout].decode()
            self.assertEqual(output.count("> "), 1)
            for noise in ("SHA-256", "plan ID", "off-host", "apply --plan", "export", str(self.prev),
                          "Changes\n", "Restarts", digest(fixtures / old / native), "--version"):
                self.assertNotIn(noise, output)
            self.assertEqual("Offline recovery ready." in " ".join(output.split()), accept)
            task = "update, missing helper " + ("accepted" if accept else "deferred")
            term.record(task + (" --verbose" if flags else ""))
        self.assertEqual(helper.exists(), accept)
        self.check_live(new if accept else old)
        self.assertEqual(len(list(state.glob("plans/*.used"))), int(accept))

    def test_absent_tool_accept_narrow(self):
        self.check_absent_tool(44, True)

    def test_absent_tool_accept_ordinary(self):
        self.check_absent_tool(80, True)

    def test_absent_tool_defer(self):
        self.check_absent_tool(44, False)

    def test_verbose_absent_tool_accept(self):
        self.check_absent_tool(44, True, "--verbose")

    def test_verbose_absent_tool_accept_ordinary(self):
        self.check_absent_tool(80, True, "--verbose")

    def test_verbose_absent_tool_defer(self):
        self.check_absent_tool(44, False, "--verbose")

    def test_stable_protects_other_saved_work(self):
        self.check_outstanding_work()

    def test_verbose_outstanding_work(self):
        self.check_outstanding_work("--verbose")

    def check_outstanding_work(self, *flags):
        self.install()
        earlier = self.plan()
        with self.terminal([live, "update", *flags], width=44) as term:
            shown = term.question()
            self.assertIn(f"Earlier reviews for {new} will no longer apply.", " ".join(shown.split()))
            self.assertNotIn("Other saved changes", shown)
            self.assertNotIn(earlier, shown)
            term.send("\n")
            term.finish()
            term.record("update, outstanding work" + (" --verbose" if flags else ""))
        self.check_live(old)
        self.assertFalse(list(state.glob("plans/*.used")))

    def check_earlier_tool(self, *flags):
        # Start with the README launcher and both files shipped by v0.7.1.
        # The installed updater chooses the helper on each side of the upgrade.
        prior = "v0.7.1"
        self.publish(prior, release_id=40)
        with self.launcher() as term:
            self.assertIn(commits[prior], term.expect("Type install to continue. Enter cancels."))
            term.send("install\n")
            term.finish()
        self.check_live(prior)
        tool = live.with_name("stacksmith-recover")
        self.assertEqual(digest(tool), digest(fixtures / "recover-v2"))
        previous = live.with_name("stacksmith.previous-" + digest(live))
        self.addCleanup(previous.unlink, missing_ok=True)
        self.publish(old, release_id=41)
        with self.terminal([live, "update", *flags], width=80) as term:
            prompt = term.question()
            self.assertIn("[y/N]", prompt)
            self.assertIn("sudo stacksmith-recover export", prompt)
            first = json.loads(subprocess.check_output([tool, "export"], timeout=15))
            self.assertEqual((first["current"], first["tag"], first["previous"]), (prior, old, str(previous)))
            self.assertFalse(previous.exists())
            term.send("y\n")
            term.finish()
            term.record("published v0.7.1 update with its installed helper" + (" --verbose" if flags else ""))
        self.check_live(old)
        self.assertEqual(digest(previous), digest(fixtures / prior / native))
        self.assertEqual(digest(tool), digest(fixtures / "recover-v2"))

        self.publish(new)
        retained = live.with_name("stacksmith-recover.previous-" + digest(tool))
        self.addCleanup(retained.unlink, missing_ok=True)
        for accept, width in ((False, 44), (True, 80)):
            with self.terminal([live, "update", *flags], width=width) as term:
                prompt = term.question()
                self.assertIn("Also replace stacksmith-recover", prompt)
                self.assertIn("previous", prompt)
                self.assertIn("[y/N]", prompt)
                for noise in ("SHA-256", digest(tool), "Single-use plan ID", str(retained), "export"):
                    self.assertNotIn(noise, prompt)
                self.assertFalse(retained.exists())
                self.assertEqual(digest(tool), digest(fixtures / "recover-v2"))
                term.send("yes\n" if accept else "\n")
                term.finish()
                self.assertEqual("Offline recovery ready." in " ".join(term.transcript[term.stdout].decode().split()), accept)
                task = "update, earlier trusted helper" + (" accepted" if accept else " deferred")
                term.record(task + (" --verbose" if flags else ""))
            self.check_live(new if accept else old)
        self.assertEqual(digest(tool), digest(fixtures / "recover"))
        self.assertEqual(digest(retained), digest(fixtures / "recover-v2"))
        self.assertEqual(len(list(state.glob("plans/*.used"))), 2)
        self.assertEqual(self.cli("work", first["id"])["items"][0]["status"], "applied")
        history = subprocess.check_output([tool, "history", first["id"]], text=True, timeout=15)
        for fact in (first["id"], str(previous), "Update record: applied", "Later operations recorded: yes"):
            self.assertIn(fact, history)

    def test_update_from_v071_then_replace_its_helper_only_when_requested(self):
        self.check_earlier_tool()

    def test_verbose_replacement_of_earlier_tool(self):
        self.check_earlier_tool("--verbose")

    def test_update_does_not_silently_follow_the_wrong_tool(self):
        self.install()
        helper = live.with_name("stacksmith-recover")
        helper.write_bytes(b"#!/bin/sh\ntouch /executed\n")
        for flags in ((), ("--verbose",)):
            with self.terminal([live, "update", *flags]) as term:
                term.finish(1)
                self.assertIn(b"Cannot confirm offline recovery", term.transcript[term.stderr])
                self.assertFalse(term.transcript[term.stdout])
                term.record("update, untrusted tool" + (" --verbose" if flags else ""))
        for failure in self.refused_release():
            self.assertIn("Cannot confirm offline recovery", failure)
            self.assertIn(str(helper), failure)
        self.assertEqual(helper.read_bytes(), b"#!/bin/sh\ntouch /executed\n")
        self.assertFalse(list(state.glob("plans/*.json")))
        self.assertFalse(self.prev.exists() or (state / "operations.jsonl").exists())
        self.check_live(old)

    def test_direct_terminal_update_applies_only_the_reviewed_plan(self):
        self.check_reviewed_update()

    def test_verbose_reviewed_update(self):
        self.check_reviewed_update("--verbose")

    def check_reviewed_update(self, *flags):
        self.install()
        live.with_name("stacksmith-recover").unlink()
        with self.terminal(["stacksmith", "update", *flags], width=80) as term:
            plan, review = self.expect_decision(term)
            self.assertIn("Also install stacksmith-recover", term.transcript[term.stdout].decode())
            for value in (commits[new], digest(live), digest(fixtures / new / native), str(self.prev)):
                self.assertIn("\n" + value + "\n", review)
            # A second operator can stage another plan while we read.
            # Approve the one shown here, even when a newer one exists.
            self.assertNotEqual(self.plan(), plan)
            term.send("yes\n")
            term.expect(f"Stacksmith {new} installed.")
            term.finish()
            self.assertNotIn(b"stacksmith --version", term.transcript[term.stdout])
            term.record("update, missing helper, details and accept" + (" --verbose" if flags else ""))
        self.check_live(new)
        with self.terminal(["stacksmith", "--version", *flags]) as term:
            term.finish()
            self.assertEqual(term.transcript[term.stdout].decode().strip(), "Stacksmith " + new)
        self.assertEqual([p.stem for p in state.glob("plans/*.used")], [plan])
        records = [json.loads(line) for line in (state / "operations.jsonl").read_bytes().splitlines()]
        self.assertEqual([(r["id"], r["status"]) for r in records], [(plan, "started"), (plan, "applied")])

    def test_new_work_during_a_decision_protects_both_previews(self):
        self.check_concurrent_update()

    def test_verbose_concurrent_update(self):
        self.check_concurrent_update("--verbose")

    def check_concurrent_update(self, *flags):
        self.install()
        self.publish("v0.7.1", release_id=40)
        self.publish(new)
        helper = live.with_name("stacksmith-recover")
        helper.unlink()
        with self.terminal([live, "update", *flags], width=44) as term:
            self.assertIn("Also install stacksmith-recover", term.question())
            first, = state.glob("plans/*.json")
            other = self.cli("update", "cli", "--tag", "v0.7.1", "--commit", commits["v0.7.1"])["id"]
            term.send("y\n")
            term.finish(1)
            reason = " ".join(term.transcript[term.stderr].decode().split())
            self.assertIn("now affects other saved work", reason)
            self.assertIn("\nsudo stacksmith work\n", term.transcript[term.stderr].decode().replace("\r", ""))
            self.assertNotIn("effects or recovery requirements", reason)
            term.record("different saved release during a decision" + (" --verbose" if flags else ""))
        self.assertFalse(helper.exists() or self.prev.exists())
        self.assertFalse(list(state.glob("plans/*.used")))
        self.assertEqual({p.stem for p in state.glob("plans/*.json")}, {first.stem, other})
        self.check_live(old)

    def test_direct_terminal_refuses_changed_release_without_replanning(self):
        self.check_changed_publication()

    def test_verbose_changed_publication(self):
        self.check_changed_publication("--verbose")

    def check_changed_publication(self, *flags):
        self.install()
        live.with_name("stacksmith-recover").unlink()
        with self.terminal(["stacksmith", "update", "cli", *flags]) as term:
            plan, _ = self.expect_decision(term)
            self.publish(new, release_id=43)
            term.send("y\n")
            term.expect("Change did not start", error=True)
            term.finish(1)
            term.record("update, changed publication" + (" --verbose" if flags else ""))
        self.assertEqual([p.stem for p in state.glob("plans/*.json")], [plan])
        self.assertFalse(list(state.glob("plans/*.used")))
        self.assertFalse(self.prev.exists() or (state / "operations.jsonl").exists())
        self.check_live(old)

    def check_update_previews(self, *flags, pipe=False):
        self.install()
        plan = None
        for args, selection in ((["update", "cli"], {"publishedStable": True}),
                                (self.args, {}),
                                (["update", "cli", "--candidate", new], {"candidate": True})):
            if "--candidate" in args:
                self.publish_trial()
            previews = [["plan", *args], [*args, "--plan"]]
            if pipe:
                # Even an explicit release and a piped "yes" only save a review.
                previews.insert(0, args)
                previews.append(["plan", *args, "--plan"])
                previews.extend([*command, "--ascii"] for command in previews[:3])
            for command in previews:
                if plan:
                    # Compare each form without a warning about a pending review.
                    self.cli("work", "discard", plan)
                review, progress = self.update_output(*command, *flags, pipe=pipe)
                plan = self.preview_id(review)
                saved = json.loads((state / "plans" / (plan + ".json")).read_bytes())
                self.assertEqual(saved["request"], dict(action="update", target="cli", tag=new,
                                                        commit=commits[new], **selection))
                text = " ".join(review.split())
                self.assertIn("Preview only. Nothing started.", text)
                self.assertIn(f"Stacksmith {old} to {new}", text)
                self.assertIn("Services stay up.", text)
                self.assertEqual("Strict selection" in text, "--tag" in args)
                self.assertEqual("One-time prerelease" in text, "--candidate" in args)
                self.assertEqual("Signed release verified" in text, bool(flags))
                self.assertEqual(commits[new] in review, bool(flags) or "--tag" in args or "--candidate" in args)
                if flags and not pipe:
                    self.assertIn("Checking", progress)
                self.assertNotIn("SHA-256", review)
                self.assertIn("\nsudo stacksmith-recover\n", review)
                self.assertIn("\nstacksmith resume\n", review)
                self.assertIn(f"\nsudo stacksmith apply --plan {plan}\n", review)
        self.check_live(old)
        journal = state / "operations.jsonl"
        self.assertFalse(journal.exists() or self.prev.exists())
        self.assertFalse(list(state.glob("plans/*.used")))

        # Use the exact ID from the last candidate preview, then try it
        # again after the replacement. Only one attempt may reach the journal.
        approve = ["apply", "--plan", plan, *flags]
        receipt, _ = self.update_output(*approve, pipe=pipe)
        self.assertIn(f"Stacksmith {new} installed.", receipt)
        self.assertEqual("Version and file verified" in receipt, bool(flags))
        self.assertEqual("\nsudo stacksmith-recover\n" in receipt, bool(flags))
        self.check_live(new)
        self.assertEqual(digest(self.prev), digest(fixtures / old / native))
        before = journal.read_bytes()
        records = [json.loads(line) for line in before.splitlines()]
        self.assertEqual([(r["id"], r["status"]) for r in records], [(plan, "started"), (plan, "applied")])
        _, failure = self.update_output(*approve, pipe=pipe, code=1)
        self.assertIn("Do not replay.", " ".join(failure.split()))
        self.assertIn(f"sudo stacksmith work {plan}", failure.splitlines())
        self.assertEqual(journal.read_bytes(), before)
        self.check_live(new)

    def test_terminal_release_previews_and_explicit_apply(self):
        self.check_update_previews()

    def test_verbose_terminal_release_previews_and_explicit_apply(self):
        self.check_update_previews("--verbose")

    def test_redirected_release_previews_and_explicit_apply(self):
        self.check_update_previews(pipe=True)

    def test_verbose_redirected_release_previews_and_explicit_apply(self):
        self.check_update_previews("--verbose", pipe=True)

    def test_direct_terminal_defer_and_interrupt_never_apply(self):
        self.install()
        with self.terminal(["stacksmith", "uninstall", "cli"]) as term:
            self.expect_decision(term, removal=True)
            term.send("yes\n")
            self.assertIn("Type remove to continue.", term.expect("> "))
            term.send("\n")
            term.expect("Saved the review")
            term.finish()
        for flags in ((), ("--verbose",)):
            argv = ["stacksmith", *self.args, *flags]
            for interrupt in (None, signal.SIGINT, signal.SIGHUP):
                with self.subTest(flags=flags, interrupt=interrupt), self.terminal(argv) as term:
                    plan, _ = self.expect_decision(term)
                    if interrupt:
                        term.send("y")  # No Enter.
                        term.expect("y")  # Wait for the terminal to echo the partial answer.
                        term.process.send_signal(interrupt)
                    else:
                        term.send("N\n")
                    self.assertEqual(term.expect("Saved the review"), "\n" if interrupt else "N\n")
                    term.finish(1 if interrupt else 0)
                    name = interrupt.name if interrupt else "defer"
                    term.record("update cli --tag --commit, " + name + (" --verbose" if flags else ""))
                    self.assertEqual(self.cli("work", plan)["items"][0]["status"], "unused")
        self.check_live(old)
        self.assertFalse(self.prev.exists() or list(state.glob("plans/*.used")))
        self.assertFalse((state / "operations.jsonl").exists())

    def test_invalid_release_arguments_never_select_stable(self):
        self.install()
        for tag, commit in (("latest", commits[new]), (new, "short")):
            for failure in self.refused_release("--tag", tag, "--commit", commit):
                self.assertIn("independently approved 40-character commit", " ".join(failure.split()))
                selected = new if tag == new else "vX.Y.Z"
                self.assertIn(f"\nstacksmith update cli --tag {selected} --commit SHA --plan\n", failure)
                self.assertNotIn(commit, failure)
        for options in (("--candidate", "latest"), ("--candidate", new, "--tag", old)):
            for failure in self.refused_release(*options):
                self.assertIn("Name one published prerelease without --tag or --commit.", " ".join(failure.split()))
                self.assertIn("\nstacksmith update cli --candidate vX.Y.Z --plan\n", failure)
                self.assertNotIn(new, failure)
                self.assertNotIn(old, failure)
        self.assertFalse(state.exists() or (api / "requests").exists())
        self.check_live(old)

    def test_terminal_defer_then_reconnect_and_approve(self):
        self.check_reconnect_and_approve()

    def test_verbose_reconnect_and_approve(self):
        self.check_reconnect_and_approve("--verbose")

    def check_reconnect_and_approve(self, *flags):
        self.install()
        hold = api / "hold-check"
        hold.touch()
        self.addCleanup(hold.unlink, missing_ok=True)
        live.with_name("stacksmith-recover").unlink()
        with self.terminal([live, "update", *flags]) as term:
            # A pasted answer already queued during verification must not
            # count as approval. The same applies after an invalid answer.
            term.expect("Checking the latest stable version", error=True)
            term.send("y\n")
            hold.unlink()
            if flags:
                term.expect("Checking the signature", error=True)
            plan, review = self.expect_decision(term)
            self.assertIn("\n" + str(self.prev) + "\n", review)
            term.send("typo\nyes\n")
            retry = " ".join(term.expect("> ").split())
            self.assertIn(f"Update Stacksmith to {new} on {socket.gethostname()}? [y/N]", retry)
            term.send("\n")
            term.expect("Saved the review")
            term.finish()
            saved = " ".join(term.transcript[term.stdout].decode().split()).split("Saved the review", 1)[1]
            self.assertNotIn("UTC", saved)
            self.assertIn("No change started.", saved)
            self.assertIn("stacksmith resume", saved)
            self.assertNotIn("> ", saved)
            term.record("update, defer after correcting an answer" + (" --verbose" if flags else ""))
        self.check_live(old)
        self.assertFalse((state / "plans" / (plan + ".used")).exists())
        with self.terminal(["stacksmith", "apply", "--plan", plan, *flags]) as term:
            term.finish()
            receipt = term.transcript[term.stdout].decode().replace("\r", "")
            expected = f"Stacksmith {new} installed. Offline recovery ready."
            if flags:
                self.assertTrue(" ".join(receipt.split()).startswith(expected), receipt)
                self.assertIn("sudo stacksmith-recover", receipt.splitlines())
            else:
                self.assertEqual(" ".join(receipt.split()), expected)
            self.assertNotIn("> ", receipt)
            term.record("apply --plan after reconnecting, missing helper" + (" --verbose" if flags else ""))
        self.check_live(new)
        self.cli("apply", "--plan", plan, ok=False)
        self.check_live(new)

    def test_stale_resume_cannot_recheck_a_plan_for_a_replacement_cli(self):
        self.install()
        saved = self.plan()
        with self.terminal([live, "resume"], width=80) as term:
            self.assertNotIn(saved, term.expect("> "))
            term.send("1\n")
            self.assertIn("Recheck on", term.expect("> "))
            replacement = self.plan()
            self.cli("apply", "--plan", replacement)
            term.send("yes\n")
            term.expect("superseded", error=True)
            term.finish(1)
            self.assertNotIn(b"Single-use plan ID", term.transcript[term.stdout])
        self.assertEqual({p.stem for p in state.glob("plans/*.json")}, {saved, replacement})
        self.assertEqual([p.stem for p in state.glob("plans/*.used")], [replacement])
        self.check_live(new)

    def test_competing_resume_sessions_keep_the_original_selection_and_consume_it_once(self):
        self.install()
        with self.terminal([live, *self.args], width=80) as term:
            saved, _ = self.expect_decision(term)
            term.send("\n")
            term.finish()
            self.assertIn(b"stacksmith resume", term.transcript[term.stdout])
        with self.terminal([live, "resume"], width=80) as first, self.terminal([live, "resume"], width=80) as second:
            for session in (first, second):
                self.assertNotIn(saved, session.expect("> "))
            # The new preview is now row 1 on a fresh list. Neither session
            # may reinterpret its already displayed number against that list.
            later = self.plan()
            self.assertNotEqual(later, saved)
            self.assertEqual(self.cli("work")["items"][0]["id"], later)
            for session in (first, second):
                session.send("1\ny\n")
                detail = session.expect("> ")
                self.assertNotIn(saved, detail)
                self.assertIn("release and signatures from GitHub", detail)
                self.assertIn(f"Recheck on {socket.gethostname()}? [y/N]", detail)
                self.assertNotIn("Single-use plan ID", detail)
                session.send("details\nyes\n")
                full = session.expect("> ")
                self.assertIn(saved, full)
                self.assertNotIn(later, full)
                self.assertIn("Recheck on", full)
                session.send("yes\ny\n")
                selected, review = self.expect_decision(session)
                self.assertEqual(selected, saved)
                self.assertNotIn(later, review)
                self.assertIsNone(session.process.poll())
            first.send("y\n")
            first.expect(f"Stacksmith {new} installed.")
            first.finish()
            second.send("y\n")
            second.expect("Do not replay.", error=True)
            second.finish(1)
        self.assertEqual([p.stem for p in state.glob("plans/*.used")], [saved])
        self.assertEqual(self.cli("work", saved)["items"][0]["status"], "applied")
        self.check_live(new)

    def test_deferred_removal_rechecks_without_staging_another_plan(self):
        self.check_deferred_removal()

    def test_verbose_deferred_removal(self):
        self.check_deferred_removal("--verbose")

    def check_deferred_removal(self, *flags):
        self.install()
        with self.terminal([live, "uninstall", "cli", *flags], width=80) as term:
            saved, _ = self.expect_decision(term, removal=True)
            term.send("\n")
            term.expect("stacksmith resume")
            term.finish()
            term.record("defer CLI removal after details" + (" --verbose" if flags else ""))
        with self.terminal([live, "resume", *flags], width=80) as term:
            self.assertNotIn(saved, term.expect("> "))
            term.send("1\n")
            selected, _ = self.expect_decision(term, removal=True)
            self.assertEqual(selected, saved)
            term.send("remove\n")
            term.expect("Removed the CLI only.")
            term.finish()
            term.record("resume CLI removal and check details" + (" --verbose" if flags else ""))
        self.assertFalse(live.exists())
        self.assertEqual([p.stem for p in state.glob("plans/*.json")], [saved])
        # The journal search from the guide works without a CLI or a retained ID.
        lines = subprocess.check_output(["grep", "-F", '"action":"uninstall"', state / "operations.jsonl"])
        self.assertEqual([(r["id"], r["status"]) for r in map(json.loads, lines.splitlines())],
                         [(saved, "started"), (saved, "applied")])

    def test_commands_exit_after_changing_their_own_executable(self):
        self.install()
        for args, answer in ((self.args, "y"), (["uninstall", "cli"], "remove")):
            removal = args[0] == "uninstall"
            with self.terminal(["stacksmith", *args]) as term:
                plan, _ = self.expect_decision(term, removal=removal)
                term.send(answer + "\n")
                if removal:
                    term.expect("Removed the CLI only.")
                else:
                    term.expect(f"Stacksmith {new} installed.")
                term.finish()
                self.assertTrue((state / "plans" / (plan + ".used")).is_file())
            if not removal:
                self.check_live(new)
            else:
                self.assertFalse(live.exists())
                self.assertTrue(self.prev.is_file())

    def test_filter_socket_alone_blocks_preview_and_apply(self):
        self.install()
        path = Path("/run/stacksmith/docker.sock")
        path.parent.mkdir(parents=True, exist_ok=True)

        def assert_blocked(*args):
            with socket.socket(socket.AF_UNIX, socket.SOCK_STREAM) as sock:
                sock.bind(str(path))
                try:
                    response = self.cli(*args, ok=False)
                    self.assertIn("filter socket", response["error"]["message"])
                    self.assertTrue(path.is_socket())
                    self.check_live(old)
                finally:
                    path.unlink()

        assert_blocked("uninstall", "cli")
        plan = self.cli("uninstall", "cli")["id"]
        assert_blocked("apply", "--plan", plan)
        self.assertFalse((state / "plans" / (plan + ".used")).exists())

    def test_removal_checks_dependencies_at_preview_and_apply(self):
        self.install()
        units = Path("/etc/systemd/system")
        units.mkdir(parents=True, exist_ok=True)
        for unit in ("stacksmith-observer.timer", "stacksmith-observer.service",
                     "stacksmith-filter.socket", "stacksmith-filter.service"):
            path = units / unit
            path.write_text("preserve")
            self.assertIn(unit, self.cli("uninstall", "cli", ok=False)["error"]["message"])
            self.assertEqual(path.read_text(), "preserve")
            path.unlink()
        # A live manager can still have a loaded unit after removal on disk.
        plan = self.cli("uninstall", "cli")
        self.assertEqual(plan["request"], {"action": "uninstall", "target": "cli"})
        systemctl = Path("/usr/bin/systemctl")
        self.assertFalse(systemctl.exists())
        manager = Path("/run/systemd/system")
        manager.mkdir(parents=True)
        try:
            for reply in ("exit 1", "echo LoadState=not-found",
                          "printf 'LoadState=loaded\\nActiveState=active\\n'"):
                executable(systemctl, "#!/bin/sh\n" + reply + "\n")
                self.cli("apply", "--plan", plan["id"], ok=False)
                self.check_live(old)
            executable(systemctl, "#!/bin/sh\nprintf 'LoadState=not-found\\nActiveState=inactive\\n'\n")
            self.cli("apply", "--plan", plan["id"])
            self.assertFalse(live.exists())
        finally:
            systemctl.unlink(missing_ok=True)
            manager.rmdir()

    def test_removal_catches_work_started_during_final_service_probe(self):
        self.install()
        plan = self.cli("uninstall", "cli")["id"]
        systemctl = Path("/usr/bin/systemctl")
        self.assertFalse(systemctl.exists())
        manager = Path("/run/systemd/system")
        manager.mkdir(parents=True)
        journal = Path("/var/lib/stacksmith-maintenance/agent.json")
        journal.parent.mkdir(mode=0o700)
        self.addCleanup(journal.parent.rmdir)
        try:
            # Apply rebuilds the plan, then checks all four services once more.
            executable(systemctl, """#!/bin/sh
echo "$4" >>/run/probes
if [ "$(wc -l </run/probes)" -eq 8 ]; then
    umask 077
    echo '{"pending":{}}' >/var/lib/stacksmith-maintenance/agent.json
fi
printf 'LoadState=not-found\\nActiveState=inactive\\n'
""")
            self.assertIn("maintenance journal", self.check_stopped(plan, "unlink", "-"))
            self.assertTrue(journal.is_file())
            self.check_live(old)
        finally:
            systemctl.unlink(missing_ok=True)
            manager.rmdir()
            journal.unlink(missing_ok=True)
        self.assertTrue(self.cli("work", "removal")["localChecksPassed"])
        self.cli("uninstall", "cli", "--reconciled", plan, ok=False)

    def test_removal_refuses_unconfirmed_work_or_changed_install(self):
        self.install()
        live.chmod(0o775)
        self.cli("uninstall", "cli", ok=False)
        live.chmod(0o755)
        plan = self.cli("uninstall", "cli")["id"]
        used = state / "plans" / ("c" * 64 + ".used")
        maintenance = Path("/var/lib/stacksmith-maintenance")
        maintenance.mkdir(mode=0o700)
        self.addCleanup(maintenance.rmdir)
        lock = maintenance / "lock"
        with lock.open("w") as f:
            lock.chmod(0o600)
            fcntl.flock(f, fcntl.LOCK_EX | fcntl.LOCK_NB)
            response = self.cli("apply", "--plan", plan, ok=False)
            self.assertIn("maintenance lock busy", response["error"]["message"])
            self.check_live(old)
        lock.unlink()
        for path, content in (
            (state / "operations.jsonl", '{"schemaVersion":1,"action":"update","status":"started",'
             '"id":"' + "d" * 64 + '","host":"host"}\n'),
            (state / "operations.jsonl", "invalid\n"), (used, "{}"),
            (state / "rollout.json", '{"schemaVersion":1,"status":"approval-required"}'),
            (maintenance / "agent.json", '{"pending":{}}'),
            (maintenance / "portainer.json", "invalid"),
        ):
            path.write_text(content)
            path.chmod(0o600)
            self.cli("apply", "--plan", plan, ok=False)
            self.assertEqual(path.read_text(), content)
            path.unlink()
            self.check_live(old)
        # A new draft cannot force a wait. Keep it but withdraw its authority,
        # including if the same executable is subsequently reinstalled.
        other_plan = self.plan()
        self.assertEqual(self.cli("apply", "--plan", plan)["status"], "applied")
        self.assertTrue((state / "plans" / (other_plan + ".json")).exists())
        self.assertFalse(live.exists())
        self.install()
        self.check_live(old)
        self.assertEqual(self.cli("work", other_plan)["items"][0]["status"], "superseded")
        self.assertIn("superseded", self.cli("apply","--plan",other_plan,ok=False)["error"]["message"])

    def interrupted_removal(self, *, start_persisted=True):
        self.install()
        plan = self.cli("uninstall", "cli")["id"]
        self.cli("apply", "--plan", plan)
        # Model the durable state after unlink but before the final append.
        # For a marker-only crash, model the earlier cut before either append
        # or unlink by restoring the original installation as well.
        journal = state / "operations.jsonl"
        first, last = journal.read_bytes().splitlines(keepends=True)
        self.assertEqual([json.loads(row)["status"] for row in (first, last)], ["started", "applied"])
        if start_persisted:
            journal.write_bytes(first)
            self.guide_step(self.verify_removed)
        else:
            journal.unlink()
        self.install()
        self.cli("apply", "--plan", plan, ok=False)
        error = self.cli("uninstall", "cli", ok=False)["error"]["message"]
        self.assertIn(plan, error)
        return plan

    def test_reinstalled_cli_can_retire_after_interruption_review(self):
        interrupted = self.interrupted_removal()
        journal = state / "operations.jsonl"
        before = journal.read_bytes()
        marker = state / "plans" / (interrupted + ".used")
        original = marker.read_bytes()
        self.guide_step(self.reconcile, interrupted, ok=False)  # EOF does not confirm a full ID.
        self.cli("uninstall", "cli", "--reconciled", "a" * 64, ok=False)
        self.cli("uninstall", "cli", "--reconciled", interrupted, "--reconciled", interrupted, ok=False)
        for invalid in (b"{}", original.replace(b'"started"', b'"failed"'),
                        original.replace(b'"uninstall"', b'"update"')):
            marker.write_bytes(invalid)
            self.cli("uninstall", "cli", "--reconciled", interrupted, ok=False)
        marker.write_bytes(original)
        preview = self.guide_step(self.reconcile, interrupted + "\n").stdout
        self.assertIn("Interrupted uninstall cli", preview)
        self.assertIn("\n" + interrupted + "\n", preview)
        removal = self.preview_id(preview)
        self.assertNotEqual(removal, interrupted)
        saved = json.loads((state / "plans" / (removal + ".json")).read_text())
        self.assertEqual(saved["request"]["reconciled"], [interrupted])
        self.assertEqual(journal.read_bytes(), before)
        self.check_live(old)
        # Approval still cannot strand a dependent unit.
        unit = Path("/etc/systemd/system/stacksmith-filter.service")
        unit.parent.mkdir(parents=True, exist_ok=True)
        unit.write_text("preserve")
        try:
            self.assertIn(unit.name, self.cli("apply", "--plan", removal, ok=False)["error"]["message"])
            self.check_live(old)
        finally:
            unit.unlink()
        self.cli("apply", "--plan", removal)
        self.guide_step(self.verify_removed)
        self.assertEqual(marker.read_bytes(), original)
        self.assertTrue(journal.read_bytes().startswith(before))
        records = [json.loads(line) for line in journal.read_text().splitlines()]
        self.assertEqual([(r["id"], r["status"]) for r in records],
                         [(interrupted, "started"), (removal, "started"), (removal, "applied")])
        self.install()
        # Neither a fabricated final receipt nor a lasting exemption.
        self.cli("uninstall", "cli", ok=False)
        self.cli("uninstall", "cli", "--reconciled", interrupted, "--reconciled", removal, ok=False)
        self.cli("apply", "--plan", interrupted, ok=False)
        self.check_live(old)

    def test_defer_reconciled_removal_after_details(self):
        interrupted = self.interrupted_removal()
        journal = state / "operations.jsonl"
        marker = state / "plans" / (interrupted + ".used")
        before = journal.read_bytes()
        original = marker.read_bytes()
        installed = live.stat().st_ino
        for flags in ((), ("--verbose",)):
            existing = {path.stem for path in state.glob("plans/*.json")}
            with self.terminal([live, "uninstall", "cli", "--reconciled", interrupted, *flags], width=44) as term:
                summary = term.expect("> ")
                prompt = " ".join(summary.split())
                self.assertIn("Confirm the outcome of each interruption independently.", prompt)
                self.assertIn("Type details for the full review.", prompt)
                self.assertNotIn("Checked local dependencies and saved work.", prompt)
                term.send("details\n")
                review = term.expect("> ")
                self.assertIn(digest(live), review.splitlines())
                for view in (summary, review):
                    self.assertIn("Interrupted uninstall cli", view)
                    self.assertIn(interrupted, view.splitlines())
                    question = " ".join(view.split())
                    self.assertIn("Type remove to continue.", question)
                    self.assertIn("Press Enter to decide later.", question)
                    self.assertNotIn("apply --plan", view)
                term.send("\n")
                term.finish()
                out, err = (term.transcript[fd].decode().replace("\r", "") for fd in (term.stdout, term.stderr))
                saved = self.preview_id(out)
                self.assertNotIn(saved, existing)
                text = " ".join((out + "\n" + err).split())
                self.assertIn("No change started.", text)
                self.assertIn("Do not apply their IDs.", text.partition("apply --plan")[0])
                self.assertEqual(text.count("apply --plan"), 1)
                self.assertNotIn("stacksmith resume", text)
                plan = json.loads((state / "plans" / (saved + ".json")).read_bytes())
                self.assertEqual(plan["request"], dict(action="uninstall", target="cli", reconciled=[interrupted]))
                self.assertEqual(self.cli("work", saved)["items"][0]["status"], "unused")
                self.assertEqual(list(state.glob("plans/*.used")), [marker])
                self.assertEqual(journal.read_bytes(), before)
                self.assertEqual(marker.read_bytes(), original)
                self.assertEqual(live.stat().st_ino, installed)
                self.check_live(old)
                term.record("uninstall cli --reconciled, details and defer" + (" --verbose" if flags else ""))

    def test_reconciliation_requires_unchanged_history_and_marker(self):
        interrupted = self.interrupted_removal()
        journal = state / "operations.jsonl"
        before = journal.read_bytes()
        for flags in ((), ("--verbose",)):
            for prefix, suffix in (((), ()), (("plan",), ()), ((), ("--plan",))):
                out, err = self.update_output(*prefix, "uninstall", "cli", "--reconciled", interrupted,
                                              *suffix, *flags, pipe=True)
                self.assertFalse(err)
                self.assertIn("Interrupted uninstall cli", out)
                self.assertIn(interrupted, out.splitlines())
                saved = self.preview_id(out)
                self.assertNotEqual(saved, interrupted)
                self.assertEqual(self.cli("work", saved)["items"][0]["status"], "unused")
                self.assertEqual(journal.read_bytes(), before)
        removal = self.cli("uninstall", "cli", "--reconciled", interrupted)["id"]
        marker = state / "plans" / (interrupted + ".used")
        marker.rename(marker.with_suffix(".saved"))
        self.cli("apply", "--plan", removal, ok=False)
        marker.with_suffix(".saved").rename(marker)
        with journal.open("a") as f:
            f.write('{"action":"rollout","progress":{"schemaVersion":1,"status":"complete"}}\n')
        error = self.cli("apply", "--plan", removal, ok=False)["error"]["message"]
        self.assertIn("Review the change again before continuing.", error)
        self.assertFalse((state / "plans" / (removal + ".used")).exists())
        self.check_live(old)

    def test_reconciliation_accepts_only_a_valid_marker_before_first_append(self):
        interrupted = self.interrupted_removal(start_persisted=False)
        removal = self.cli("uninstall", "cli", "--reconciled", interrupted)["id"]
        self.cli("apply", "--plan", removal)
        self.assertFalse(live.exists())

    def test_removal_approval_does_not_follow_a_reinstall(self):
        self.install()
        plan = self.cli("uninstall", "cli")["id"]
        saved = live.with_name("old-installation")
        live.rename(saved)
        self.install()
        self.cli("apply", "--plan", plan, ok=False)
        self.check_live(old)
        self.assertEqual(digest(saved), digest(live))

    def test_revisit_release_with_existing_backup(self):
        self.install()
        live.chmod(0o775)
        self.cli(*self.args, ok=False)
        live.chmod(0o755)
        self.cli("apply", "--plan", self.plan())
        saved = self.prev.stat().st_ino
        older = self.cli("update", "cli", "--tag", old, "--commit", commits[old])
        result = self.cli("apply", "--plan", older["id"])
        self.addCleanup(Path(result["previous"]).unlink)
        self.check_live(old)
        self.assertNotEqual(live.stat().st_ino, saved)
        self.prev.chmod(0o777)
        self.cli("apply", "--plan", self.plan(), ok=False)
        self.check_live(old)
        self.prev.chmod(0o755)
        self.cli("apply", "--plan", self.plan())
        self.check_live(new)
        self.assertEqual(self.prev.stat().st_ino, saved)

    def test_killed_during_staged_probe_then_fresh_update(self):
        self.install()
        candidate = releases / new / native
        candidate.write_text("#!/bin/sh\ntouch /probing\nwhile test -e /probing; do sleep 0.1; done\n")
        sign_fixture(new)
        plan = self.plan()
        self.assertFalse(Path("/probing").exists())
        with subprocess.Popen([live, "apply", "--plan", plan]) as process:
            try:
                for _ in range(200):
                    if Path("/probing").exists() or process.poll() is not None:
                        break
                    time.sleep(0.05)
                self.assertTrue(Path("/probing").exists())
                self.cli(*self.args, ok=False)  # The operation lock is still held.
            finally:
                process.kill()
                process.wait(timeout=5)
                Path("/probing").unlink(missing_ok=True)
        self.assertEqual(process.returncode, -signal.SIGKILL)
        self.check_live(old)
        self.cli("apply", "--plan", plan, ok=False)
        records = [json.loads(line) for line in (state / "operations.jsonl").read_text().splitlines()]
        self.assertEqual([r["status"] for r in records if r["id"] == plan], ["started"])
        self.assertIn("outcome uncertain", self.cli("uninstall", "cli", ok=False)["error"]["message"])
        for leftover in live.parent.glob(".stacksmith-update-*"):
            leftover.unlink()
        shutil.copyfile(fixtures / new / native, candidate)
        sign_fixture(new)
        # Model a second interruption just after the old inode was saved.
        os.link(live, self.prev)
        self.cli("apply", "--plan", self.plan())
        self.check_live(new)
        self.assertEqual(digest(self.prev), digest(fixtures / old / native))
        # Reconcile the interrupted probe explicitly after checking the two
        # digests. Never reuse its approval, even after a successful update.
        self.cli("uninstall", "cli", ok=False)
        removal = self.cli("uninstall", "cli", "--reconciled", plan)["id"]
        self.cli("apply", "--plan", removal)
        self.assertFalse(live.exists())


if __name__ == "__main__":
    unittest.main(verbosity=2)
