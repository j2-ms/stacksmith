"""Installed service tasks in the empty, network-disabled Server container.

Use a fresh installation for each human mode. Only the CLI writes real
reviews, receipts, private archives, updater files and Iron Proxy settings.
The Docker inventory, restic, systemd and updater responses are synthetic.
No images, HTTPS requests, real backups or service processes are involved.
"""

from contextlib import contextmanager
import hashlib
import io
import json
from pathlib import Path
import re
import shlex
import sys
import tarfile
import unittest
from unittest.mock import patch

if (sys.platform != "linux" or Path(__file__).resolve() != Path("/fixture/service-commands.py")
        or not any(line.split() == ["NoNewPrivs:", "1"]
                   for line in Path("/proc/self/status").read_text().splitlines())):
    raise RuntimeError("requires the isolated Server fixture with no new privileges")

sys.path.insert(0, "/fixture")
from commands import ENV, HumanCommands
from readiness import CLI, MOCK, PRIVATE, ROOT, STATE, Inventory
from terminal import Terminal
from uninstall import JOURNAL, PLANS, UNITS, docker_inventory, private


ACTIONS = MOCK / "actions"
IRON = Path("/srv/iron-proxy")
NOTES = "e" * 64
IMAGE = "sha256:" + "f" * 64
SNAPSHOT = "1" * 64
TIMER = UNITS / "stacksmith-maintenance.timer"
SERVICE = UNITS / "stacksmith-maintenance.service"
BOOT = UNITS / "timers.target.wants" / TIMER.name
UPDATER = Path("/usr/local/libexec/stacksmith-maintenance.py")
CONFIG = Path("/etc/stacksmith-maintenance.json")


class ServiceCommands(HumanCommands):
    flags = ()
    key = None

    def hidden(self):
        # Include newly created material before asserting on or logging output.
        lines = self.key.read_text().splitlines() if self.key and self.key.exists() else []
        return (*super().hidden(), "PRIVATE KEY", *lines)

    def fake_tool(self, tool, commands):
        path = Path("/usr/bin") / tool
        with path.open("x") as script:
            script.write("""#!/bin/sh
set -eu
cd /run/fixture
case "$0 $*" in
  *) touch unexpected; exit 1 ;;
esac
""")
        self.addCleanup(path.unlink)
        path.chmod(0o755)
        self.respond(tool, commands)

    def human(self, *args, code=0):
        result = self.run_human((*args, *self.flags), (code,))
        return result.stderr if code == 1 else result.stdout

    @contextmanager
    def guided(self, task):
        args = (task, *self.flags)
        with Terminal([CLI, *args], ENV, 44) as term:
            try:
                yield term
                term.finish()
            finally:
                # A failed expectation can include the captured streams too.
                if any(s.encode() in raw for raw in term.transcript.values() for s in self.hidden()):
                    raise AssertionError("private fixture data in terminal output") from None
            term.record(self.label(args), *self.hidden())

    def previews(self, *args, expect, unchanged=False):
        # Follow the displayed ID only after matching it to the intended task.
        before = JOURNAL.read_bytes() if JOURNAL.exists() else None
        commands = (args, ("plan", *args), (*args, "--plan"))
        if args == ("update",):
            commands = (("plan", "update"),)  # Bare update has a different meaning.
        key = None
        saved = set(PLANS.glob("*.json"))
        for command in commands:
            text = self.human(*command)
            flat = " ".join(text.split())
            for phrase in expect:
                self.assertIn(phrase, flat)
            if args[0] == "backup":
                self.assertEqual("configured app version" in flat, bool(self.flags))
                self.assertNotIn("running version", flat)
            if args[0] in ("restore", "recover") and self.flags:
                self.assertIn("if a local receipt matches" if "@" in args[1] else "latest local receipt", flat)
            self.assertEqual("Checks" in text.splitlines(), bool(self.flags))
            if unchanged:
                self.assertNotRegex(text, "Start now|apply --plan|stacksmith resume")
                continue
            self.assertIn("Preview only. Nothing started.", text)
            ids = re.findall(r"^sudo stacksmith apply --plan ([a-f0-9]{64})$", text, re.M)
            self.assertEqual(len(ids), 1)
            key, = ids
            review = json.loads((PLANS / (key + ".json")).read_text())
            request = review["request"]
            self.assertEqual((request["action"], request.get("target", "")),
                             (args[0], args[-1] if len(args) > 1 else ""))
            self.assertFalse((PLANS / (key + ".used")).exists())
        if unchanged:
            records = set(PLANS.glob("*.json")) - saved
            self.assertEqual(len(records), len(commands))
            key = sorted(records)[0].stem
            detail = self.human("work", key)
            self.assertIn("no change needed at preview", detail)
            self.assertIn("Host not rechecked.", detail)
            self.assertIn({
                "adopt": "Matched baselines: agent, applications",
                "maintenance": "inactive and disabled at boot, with no next run",
                "egress": "Iron Proxy certificate, signing key, policy and file permissions",
            }[args[0]], " ".join(detail.split()))
            if args[0] == "egress":
                self.assertEqual("IRON_PROXY_CONFIG_DIR=" in detail, bool(self.flags))
            self.assertNotRegex(detail, "Start now|apply --plan|stacksmith resume|work discard|Original plan|Apply only|Core ")
            self.assertEqual(self.command("work", key)["items"][0]["status"], "unused")
        self.assertTrue(before == (JOURNAL.read_bytes() if JOURNAL.exists() else None))
        return key

    def apply(self, key, outcome):
        text = self.human("apply", "--plan", key)
        self.assertIn(outcome, " ".join(text.split()))
        self.assertNotIn("apply --plan", text)
        receipt = json.loads(JOURNAL.read_text().splitlines()[-1])
        self.assertEqual((receipt["id"], receipt["status"]), (key, "applied"))
        return text

    def notes(self):
        self.container(dict(Id=NOTES, Name="/notes", Image=IMAGE, State=dict(Status="running"),
                            Config=dict(Image="fixture/notes:1.0", Env=["TOKEN=" + PRIVATE]),
                            HostConfig=dict(NetworkMode="bridge"), NetworkSettings=dict(Networks={"bridge": {}})))

    def test_record_and_compare(self):
        self.joined_agent()
        self.notes()
        self.previews("adopt", "--component", "agent", expect=("agent baseline", "Existing owners keep control"))
        for selected in (("applications",), ("--component", "applications")):
            self.previews("adopt", *selected, expect=("applications baseline", "Existing owners keep control"))
        with self.guided("adopt") as term:
            self.assertIn("agent, applications", term.question())
            term.send("portainer\n")
            self.assertNotIn("Choose what to save", term.question())
            term.send("applications\n")
            self.assertIn("Record a baseline for applications", term.question())
            term.send("details\n")
            self.assertIn("Record applications baseline", term.question())
            term.send("yes\n")
        self.assertIn("Choose a listed component", " ".join(term.transcript[term.stderr].decode().split()))
        baseline = STATE / "baseline/applications.json"
        original = baseline.read_bytes()
        self.assertFalse(PRIVATE.encode() in original)
        self.phase = "one recorded | "
        key = self.previews("adopt", "all", expect=("Record agent for comparison", "applications baseline matches"))
        self.apply(key, "Saved and verified baselines")
        self.phase = "both recorded | "
        self.previews("adopt", "all", expect=("Saved baselines match for agent and applications",), unchanged=True)
        self.phase = "changed image | "
        file = MOCK / (NOTES + ".json")
        data = json.loads(file.read_text())
        data["Image"] = "sha256:" + "2" * 64
        file.write_text(json.dumps(data))
        refusal = self.human("adopt", "all", "--plan", code=1)
        self.assertIn("Nothing was overwritten", " ".join(refusal.split()))
        self.assertTrue(original == baseline.read_bytes())
        self.assertFalse(ACTIONS.exists())

    def maintenance_tools(self):
        for path in (TIMER, SERVICE, BOOT, UPDATER, CONFIG):
            self.assertFalse(path.exists() or path.is_symlink())
            self.addCleanup(path.unlink, missing_ok=True)
        BOOT.parent.mkdir(parents=True, exist_ok=True)
        # Consume the embedded policy as data. Never run the Python updater.
        current = json.dumps(dict(component="agent", status="current", restart="no",
                                  previousVersion="2.33.3", version="2.33.3"))
        self.fake_tool("python3", {
            "-I -B -c import sys; sys.exit(sys.version_info < (3, 10))": ":",
            "-I -B - --check": "cat >/dev/null; echo check >> actions",
            "-I -B -": f"cat >/dev/null; echo update >> actions; echo '{current}'",
        })
        self.fake_tool("systemd-analyze", {f"verify {SERVICE} {TIMER}": f"test -f {SERVICE}; test -f {TIMER}"})
        control = {
            "daemon-reload": "echo reload >> actions",
            f"enable --now {TIMER.name}": f"ln -s {TIMER} {BOOT}; echo enable >> actions",
            f"is-active {TIMER.name}": f"test -L {BOOT}",
            f"is-enabled {TIMER.name}": f"test -L {BOOT}",
            f"disable --now --job-mode=fail {TIMER.name}": f"unlink {BOOT}; echo disable >> actions",
        }

        def properties(fields):
            return "printf '%s\\n' " + shlex.join(f"{key}={value}" for key, value in fields.items())

        def show(unit, fields, enabled=None, *, discovery=False):
            # Observations follow installation and the synthetic boot link.
            values = properties(fields)
            if enabled:
                values = f"if test -L {BOOT}; then {properties(fields | enabled)}; else {values}; fi"
            if discovery:
                absent = properties(dict(LoadState="not-found", ActiveState="inactive"))
                values = f"if test -f {unit}; then {values}; else {absent}; fi"
            names = ",".join(fields if discovery else sorted(fields))
            control[f"show --no-pager --all --property={names} {unit.name}"] = values

        for unit in (SERVICE, TIMER):
            show(unit, dict(LoadState="not-found", DropInPaths=""))
            identity = dict(Id=unit.name, Names=unit.name, LoadState="loaded", FragmentPath=unit,
                            DropInPaths="", NeedDaemonReload="no")
            show(unit, identity)
            if unit == SERVICE:
                show(unit, dict(identity, ActiveState="inactive", UnitFileState="static"))
            else:
                show(unit, dict(identity, ActiveState="inactive", UnitFileState="disabled", Unit=SERVICE.name,
                                Job="", RequiredBy="", RequisiteOf="", BoundBy="", ConsistsOf="",
                                PropagatesStopTo="", UpheldBy="", TriggeredBy="", WantedBy=""),
                     dict(ActiveState="active", UnitFileState="enabled", WantedBy="timers.target"))
        show(SERVICE, dict(LoadState="loaded", ActiveState="inactive", Result="success",
                           ExecMainExitTimestampMonotonic="0"), discovery=True)
        show(TIMER, dict(LoadState="loaded", UnitFileState="disabled", ActiveState="inactive",
                         TimersCalendar="OnCalendar=*-*-* 04:00:00 UTC;", RandomizedDelayUSec="15min",
                         NextElapseUSecRealtime="", NextElapseUSecMonotonic="0"),
             dict(ActiveState="active", UnitFileState="enabled", NextElapseUSecRealtime="Mon 2030-01-07 04:05:00 UTC"),
             discovery=True)
        self.respond("systemctl", control)

    def test_schedule_and_manual_updates(self):
        self.joined_agent()
        self.maintenance_tools()
        agent_checks = ("Server version over HTTPS", "Agent's health and version") if self.flags else ()
        self.phase = "installation | "
        install = self.previews("maintenance", "install", expect=("Scheduling stays off", "Portainer Server", *agent_checks))
        self.assertFalse(CONFIG.exists() or TIMER.exists() or ACTIONS.exists())
        self.apply(install, "Updater installed. Scheduling is off.")
        self.assertFalse(BOOT.is_symlink())
        self.phase = "installed | "
        # The installed Agent has a private Server address. A Server update
        # must stop here, before running the updater or saving a proposal.
        saved = set(PLANS.iterdir())
        for args in (("update", "server", "--plan"), ("maintenance", "update-server", "--plan")):
            result = self.run_human((*args, *self.flags), (1,))
            self.assertEqual(result.stdout, "")
            self.assertIn("This host runs a Portainer Agent", " ".join(result.stderr.split()))
            self.assertIn("host running Portainer Server", " ".join(result.stderr.split()))
            self.assertIn("sudo stacksmith update server --plan", result.stderr.splitlines())
            self.assertNotRegex(result.stderr, "Compose|apply --plan|--host")
            error = self.command(*args, *self.flags, code=1)["error"]
            self.assertEqual(error["message"], "Cannot confirm the Portainer Server image and Compose project. Check the running service.")
        self.assertEqual(set(PLANS.iterdir()), saved)
        self.assertEqual(ACTIONS.read_text().splitlines(), ["reload", "check"])
        self.previews("adopt", "maintenance", expect=("maintenance baseline", "Existing owners keep control"))
        self.previews("adopt", "--component", "maintenance", expect=("maintenance baseline",))
        self.previews("update", expect=("Run maintenance once using saved settings", *agent_checks))
        update = self.previews("maintenance", "update", expect=("Scheduling stays unchanged", "No downgrades", *agent_checks))
        self.apply(update, "current at 2.33.3. No restart during this check.")
        self.assertFalse(BOOT.is_symlink())
        self.phase = "activation | "
        enable = self.previews("maintenance", "enable", expect=("04:00 UTC", "A missed run may start immediately", *agent_checks))
        self.apply(enable, "Scheduled maintenance enabled")
        self.assertEqual(BOOT.readlink(), TIMER)
        self.phase = "scheduled | "
        with self.guided("maintenance") as term:
            choice = term.question()
            self.assertIn("2030-01-07 04:05:00 UTC", choice)
            self.assertIn("Configured schedule: daily at 04:00 UTC", choice)
            self.assertIn("Random delay up to 15 minutes", choice)
            self.assertNotIn("*-*-*", choice)
            self.assertIn("Last maintenance service result: unknown", choice)
            self.assertIn("Type pause", choice)
            term.send("stop\n")
            self.assertNotIn("Maintenance timer at boot", term.question())
            term.send("pause\n")
            review = term.question()
            self.assertIn("Pause scheduled maintenance", review)
            self.assertEqual(" ".join(review.split()).count("Stacksmith timer: stacksmith-maintenance.timer"), 1)
            self.assertIn("Any update in progress can finish", review)
            self.assertIn("Resuming can start a missed run immediately", review)
            term.send("\n")
        self.assertIn("Choose pause to review", " ".join(term.transcript[term.stderr].decode().split()))
        self.assertEqual(BOOT.readlink(), TIMER)
        disable = self.previews("maintenance", "disable", expect=("Stop the active timer", "No other schedules"))
        self.apply(disable, "Disabled at boot with no next run")
        self.assertFalse(BOOT.is_symlink())
        self.phase = "after pause | "
        verified = ("Verified the timer owner",) if self.flags else ()
        self.previews("maintenance", "disable", expect=("No next run", "off at boot", *verified), unchanged=True)
        with self.guided("maintenance") as term:
            choice = term.question()
            self.assertIn("No next run scheduled", choice)
            self.assertIn("Type resume", choice)
            term.send("resume\n")
            review = term.question()
            self.assertIn("Enable scheduled maintenance", review)
            self.assertIn("A missed run may start immediately", review)
            self.assertEqual("Agent's health and version" in review, bool(self.flags))
            self.assertNotIn("Compose", review)
            term.send("\n")
        self.assertFalse(BOOT.is_symlink())
        self.previews("maintenance", "agent-v2.33.3", expect=("Match the Agent", "The timer stays off", *agent_checks))
        self.phase = "open rollout | "
        blocked = self.human("maintenance", "enable", "--plan", code=1)
        self.assertIn("Agent rollout is open", " ".join(blocked.split()))
        self.assertNotIn("apply --plan", blocked)
        self.assertEqual(ACTIONS.read_text().splitlines(), ["reload", "check", "update", "check", "enable", "disable"])

    def test_backup_and_staging(self):
        self.enterContext(patch.object(Inventory, "do_GET", docker_inventory))
        self.notes()
        config, repo, source = ROOT / "recovery", MOCK / "repository", MOCK / "notes.tar.gz"
        config.mkdir(parents=True, mode=0o700)
        repo.mkdir(mode=0o700)
        private(repo / "config", "fixture")
        private(config / "notes.password", PRIVATE)
        private(config / "notes.json", json.dumps(dict(repository=str(repo), export=str(source),
                                                       container="notes", version="1.0")))
        source.touch(mode=0o600)
        with tarfile.open(source, "w:gz") as archive:
            item = tarfile.TarInfo("notes.txt")
            item.size = len(PRIVATE.encode())
            archive.addfile(item, io.BytesIO(PRIVATE.encode()))
        checksum = hashlib.sha256(source.read_bytes()).hexdigest()
        self.respond("docker", {"image inspect --format {{json .RepoDigests}} " + IMAGE:
                                f"""echo '["fixture/notes@{IMAGE}"]'"""})
        # Only a byte-for-byte round trip. The actual CLI reads the full tar,
        # checks its digest and links each attempt to its private evidence.
        flags = f"--no-cache --repo {repo} --password-file {config}/notes.password "
        summary = json.dumps(dict(message_type="summary", snapshot_id=SNAPSHOT))
        self.fake_tool("restic", {
            flags + "backup --json --stdin --stdin-filename notes.tar.gz --tag service=notes "
            f"--tag version=1.0 --tag image={IMAGE}":
                f"umask 077; cat > repository/data; echo backup >> actions; echo '{summary}'",
            flags + f"--no-lock dump {SNAPSHOT} /notes.tar.gz": "echo read >> actions; cat repository/data",
        })
        folder = STATE / "recovery/notes"
        latest, receipt = folder / "latest.json", folder / (SNAPSHOT + ".json")
        selected = "notes@" + SNAPSHOT
        key = self.previews("backup", "notes", expect=("Only the prepared export", str(source), str(repo)))
        self.assertFalse(folder.exists() or ACTIONS.exists())
        result = self.apply(key, "Backup verified for notes")
        self.assertIn(f"sudo stacksmith restore {selected} --plan", result.splitlines())
        self.assertEqual(checksum in result, bool(self.flags))
        self.assertTrue(latest.read_bytes() == receipt.read_bytes())
        self.assertEqual(json.loads(receipt.read_text())["Checksum"], checksum)
        self.assertIn(str(receipt), self.human("work", key).splitlines())
        self.previews("restore", selected, expect=("Selected snapshot", SNAPSHOT))
        self.previews("recover", "notes", expect=("Using the latest local backup receipt", SNAPSHOT))
        # The historical shorthand is for scripts only. In a terminal a
        # replacement host always needs an independently selected snapshot.
        saved = set(PLANS.iterdir())
        for command in (("recover", "notes"), ("plan", "recover", "notes"), ("recover", "notes", "--plan")):
            args = (*command, *self.flags)
            with Terminal([CLI, *args], ENV, 44) as term:
                term.finish(1)
                self.assertFalse(term.transcript[term.stdout])
                self.assertIn("recover APP@SNAPSHOT", " ".join(term.transcript[term.stderr].decode().split()))
                term.record(self.label(args), *self.hidden())
        self.assertEqual(set(PLANS.iterdir()), saved)
        restore = self.previews("restore", "notes", expect=("Using the latest local backup receipt", SNAPSHOT))
        self.assertEqual(ACTIONS.read_text().splitlines(), ["backup", "read"])

        def stage(key):
            pending = self.human("work", key)
            self.assertEqual(pending.splitlines().count(SNAPSHOT), 1)
            self.assertIn("Write a private plaintext archive", pending)
            text = self.apply(key, "Private plaintext archive ready for notes")
            attempt = json.loads((folder / f"attempts/{key}.json").read_text())
            archive = folder / attempt["stage"] / "notes.tar.gz"
            marker = archive.with_name("VERIFIED.json")
            for value in (str(archive), str(marker), SNAPSHOT, checksum):
                self.assertIn(value, text.splitlines())
            self.assertEqual(archive.stat().st_mode & 0o777, 0o600)
            self.assertTrue(archive.read_bytes() == source.read_bytes())
            self.assertEqual(json.loads(marker.read_text()), dict(target="notes", snapshot=SNAPSHOT, sha256=checksum))
            return marker

        self.phase = "latest local receipt | "
        first = stage(restore)
        latest.unlink()
        self.phase = "without latest receipt | "
        self.assertIn("No local backup receipt", self.human("restore", "notes", "--plan", code=1))
        recover = self.previews("recover", selected, expect=("Selected snapshot", SNAPSHOT, "Import separately"))
        second = stage(recover)
        self.assertNotEqual(first, second)
        first.unlink()
        self.phase = "first marker missing | "
        incomplete = self.human("work", restore)
        self.assertIn("Incomplete staging attempt", incomplete)
        self.assertIn("Do not import", " ".join(incomplete.split()))
        self.assertNotIn(str(second), incomplete)
        self.assertNotIn("apply --plan", incomplete)
        self.phase = "second marker intact | "
        complete = self.human("work", recover)
        self.assertIn("Complete plaintext archive", complete)
        self.assertIn(str(second), complete.splitlines())
        self.assertNotIn(str(first), complete)
        for report in (complete, incomplete):
            self.assertEqual(report.splitlines().count(SNAPSHOT), 1)
            self.assertNotIn("snapshot starting", report)
        self.assertEqual(ACTIONS.read_text().splitlines(), ["backup", "read", "read", "read"])

    def test_iron_files_and_probe_review(self):
        # The workflow supplies a synthetic account and group, both read-only.
        self.assertFalse(IRON.exists() or IRON.is_symlink())
        self.key = IRON / "ca.key"
        review = self.previews("egress", "init", expect=(str(IRON), "GID 31027", "client trust stay unchanged"))
        self.assertFalse(IRON.exists())
        result = self.apply(review, "Created the Iron Proxy files")
        self.addCleanup(IRON.rmdir)
        for name in ("ca.key", "ca.crt", "proxy.yaml", "probes.json"):
            self.addCleanup((IRON / name).unlink)
        for line in ("IRON_PROXY_UID=31027", "IRON_PROXY_GID=31027", "sudo stacksmith egress verify --plan"):
            self.assertIn(line, result.splitlines())
        original = {p: p.read_bytes() for p in IRON.iterdir()}
        self.phase = "existing CA | "
        self.previews("egress", "init", expect=("Certificate authority and policy unchanged",), unchanged=True)
        self.enterContext(patch.object(Inventory, "do_GET", docker_inventory))
        self.container(dict(Id=NOTES, Name="/stacksmith_iron_proxy", Image=IMAGE,
                            State=dict(Status="running", Health=dict(Status="healthy")),
                            Config=dict(Image="fixture/iron:1", Labels={"com.docker.compose.project": "iron",
                                                                     "com.docker.compose.service": "iron-proxy"}),
                            HostConfig=dict(ReadonlyRootfs=True),
                            NetworkSettings=dict(Networks={"stacksmith_iron_clients": {}, "outbound": {}})))
        # Review destinations only. Never approve an outbound test here.
        self.previews("egress", "verify", expect=("Expect HTTP 200 from https://example.com/",
                                                   "Expect HTTP 403 from https://example.com/blocked",
                                                   "Client isolation needs a separate test"))
        self.assertTrue(original == {p: p.read_bytes() for p in IRON.iterdir()})
        self.assertFalse(ACTIONS.exists())


def load_tests(loader, tests, pattern):
    """Repeat the whole task from the same starting point, including apply."""
    suite = unittest.TestSuite()
    for name in loader.getTestCaseNames(ServiceCommands):
        for flags in ((), ("--verbose",)):
            case = ServiceCommands(name)
            case.flags = flags
            suite.addTest(case)
    return suite


if __name__ == "__main__":
    unittest.main()
