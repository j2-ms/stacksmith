"""Return to an installed Server in the network-disabled Linux fixture.

Docker, systemd, the updater preflight and restic reads are simulated. The
CLI must stop at the unreachable Tailscale HTTPS route, including on backup.
Only the updater installation and isolated archive staging can be approved.
"""

import hashlib
from importlib import import_module
import io
import json
from pathlib import Path
import sys
import tarfile
import unittest

if sys.platform != "linux" or Path(__file__).resolve() != Path("/fixture/server-commands.py"):
    raise RuntimeError("requires the isolated Server fixture")

sys.path.insert(0, "/fixture")
from commands import ENV
from readiness import CLI, HOST, MOCK, PRIVATE, ROOT, STATE
from terminal import Terminal
from uninstall import CORE, JOURNAL, PLANS, private


# Reuse the service fixture's no-new-privileges check and exact command mocks.
service = import_module("service-commands")
HTTPS = "Could not verify the Server over HTTPS."
BACKUP = ("backup", "portainer")
UPDATES = (("update", "server"), ("maintenance", "update-server"))


class ServerCommands(service.ServiceCommands):
    def blocked(self, task, reason, *, path=None, wire=None):
        def saved():
            return {p: p.read_bytes() for p in (JOURNAL, *PLANS.iterdir())}

        before = saved()
        args = (*task, "--plan", *self.flags)
        result = self.run_human(args, (1,))
        self.assertEqual(result.stdout, "")
        if wire:
            self.assertEqual(self.command(*args, code=1)["error"], dict(code="operation.failed", message=wire))
        errors = [result.stderr]
        if path:
            for width in (20, 44, 80):
                with Terminal([CLI, *args], ENV, width, private=self.hidden()) as term:
                    term.finish(1)
                    self.assertFalse(term.transcript[term.stdout].strip())
                    errors.append(term.transcript[term.stderr].decode())
                    term.record(self.label(args), *self.hidden())
        for text in errors:
            self.assertIn(reason, " ".join(text.split()))
            self.assertNotRegex(text, "apply --plan|Type backup|stacksmith backup portainer|Start now")
            if path:
                self.assertEqual(text.splitlines().count(str(path)), 1)
                self.assertNotRegex(text, r"Check the protected\b|left by host setup|Check\r?\n/|app ID and\b")
        self.assertTrue(saved() == before, "blocked preview changed saved work")
        return result.stderr

    def test_server_changes(self):
        self.installed_server()
        self.maintenance_tools()
        self.phase = "missing status address | "
        status = ROOT / "status-url"
        original = status.read_bytes()
        status.unlink()
        self.blocked(("upgrade",), "Cannot read the Portainer status URL saved during setup.", path=status,
                     wire=f"Check the protected {status} left by host setup.")
        private(status, original.decode())

        self.phase = "local Compose change | "
        compose = CORE / "docker-compose.yml"
        shipped = compose.read_bytes()
        modified = shipped + b"\nx-local: true\n"
        compose.write_bytes(modified)
        self.blocked(("upgrade",), "Portainer Server has local changes")
        self.assertTrue(compose.read_bytes() == modified)
        compose.write_bytes(shipped)
        self.phase = "original Compose file | "
        self.blocked(("upgrade",), HTTPS)

        def check_updater(task):
            error = self.blocked(task, "Cannot verify the updater or its settings.",
                                 wire="expected a protected legacy or Core installation")
            self.assertIn("sudo stacksmith maintenance", error.splitlines())
            self.assertNotRegex(error, "stacksmith status|maintenance install|maintenance enable")
            for path in (service.CONFIG, service.UPDATER):
                self.assertEqual(str(path) in error.splitlines(), bool(self.flags))

        self.phase = "no installed updater | "
        for task in UPDATES:
            check_updater(task)
        self.assertFalse(service.ACTIONS.exists())
        with self.guided("maintenance") as term:
            choice = term.expect("sudo stacksmith maintenance install --plan")
            self.assertIn("No timer found.", " ".join(choice.split()))
        checks = ("Check Traefik's Compose project and files.",) if self.flags else ()
        key = self.previews("maintenance", "install", expect=("Scheduling stays off", *checks))
        self.apply(key, "Updater installed. Scheduling is off.")
        self.assertFalse(json.loads(service.CONFIG.read_text())["core"]["portainer_without_backup"])
        self.phase = "updater installed | "
        self.assertIn("No next run scheduled", self.human("status"))

        # The same refusal can mean that an existing file is no longer
        # trustworthy. Following the advice must not offer to reinstall.
        self.phase = "linked updater settings | "
        saved = service.CONFIG.with_suffix(".saved")
        self.assertFalse(saved.exists() or saved.is_symlink())
        service.CONFIG.rename(saved)
        service.CONFIG.symlink_to(saved)
        try:
            check_updater(UPDATES[0])
            with self.guided("maintenance") as term:
                term.expect(str(service.CONFIG))
            advice = " ".join(term.transcript[term.stdout].decode().split())
            self.assertIn("Check owner, permissions and symbolic links", advice)
            self.assertEqual(advice.count(str(service.CONFIG)), 1)
            self.assertNotIn(str(service.UPDATER), advice)
            self.assertNotRegex(advice, "maintenance install|Type resume|apply --plan|administrator")
            status_text = self.human("status", code=2)
            self.assertIn("Maintenance settings could not be read.", status_text)
            self.assertNotIn("installation", status_text)
            self.assertIn(str(service.CONFIG), status_text.splitlines())
            self.assertNotIn(str(service.UPDATER), status_text)
            self.assertEqual(service.CONFIG.readlink(), saved)
        finally:
            service.CONFIG.unlink()
            saved.rename(service.CONFIG)

        self.phase = "different Server in updater settings | "
        status.write_text("https://other.mydomain.test/api/status\n")
        for task in (("upgrade",), *UPDATES):
            self.blocked(task, "Both must identify the same Server.")
        status.write_bytes(original)
        self.phase = "Server settings match | "
        for task in (("upgrade",), *UPDATES):
            self.blocked(task, HTTPS)
        self.assertFalse(service.BOOT.is_symlink())
        self.assertEqual(service.ACTIONS.read_text().splitlines(), ["reload", "check"])

    def snapshots(self, repo, password, invalid, selected):
        # Prepare both archives off the configured path. No backup or
        # repository initialization is allowed during this rehearsal.
        offline = MOCK / "offline"
        offline.mkdir(mode=0o700)
        private(offline / "config", "fixture")
        payload = (PRIVATE + "-snapshot").encode()
        dumps = {}
        for snapshot, name in ((invalid, "notes.txt"), (selected, "portainer.db")):
            source = offline / snapshot
            source.touch(mode=0o600)
            with tarfile.open(source, "w:gz") as archive:
                item = tarfile.TarInfo(name)
                item.size = len(payload)
                archive.addfile(item, io.BytesIO(payload))
            args = f"--no-cache --repo {repo} --password-file {password} --no-lock dump {snapshot} /portainer.tar.gz"
            dumps[args] = f"echo read >> actions; cat {repo / snapshot}"
        self.fake_tool("restic", dumps)
        return offline

    def test_portainer_recovery(self):
        _, _, data = self.installed_server()
        database = Path(data["Source"]) / "portainer.db"
        config, repo = ROOT / "recovery", MOCK / "repository"
        settings, password = config / "portainer.json", config / "portainer.password"
        invalid, selected = "1" * 64, "2" * 64
        offline = self.snapshots(repo, password, invalid, selected)
        self.phase = "missing settings | "
        self.blocked(BACKUP, "Do not initialize a repository there.", path=settings,
                     wire=f"No recovery settings found. Check the app ID and {settings}. If backups should exist, "
                          "check the mount and restore the original settings and password. Do not initialize a "
                          "repository there. For a new repository only, see "
                          "https://github.com/j2-ms/stacksmith/blob/main/internal/recovery/README.md#provision-once")
        config.mkdir(mode=0o700)
        private(settings, json.dumps(dict(repository=str(repo), server="https://" + HOST)))
        self.phase = "missing mount | "
        self.blocked(BACKUP, "Do not initialize a repository.")
        self.assertFalse(repo.exists())
        offline.rename(repo)
        self.phase = "missing password | "
        self.blocked(BACKUP, "Keep the original password on one line. It must be at least 16 bytes.", path=password,
                     wire=f"Check {password} for a private, single-line restic password of at least 16 bytes.")
        private(password, PRIVATE)
        self.phase = "restored settings | "
        self.blocked(BACKUP, HTTPS)
        self.assertFalse((STATE / "recovery").exists() or service.ACTIONS.exists())
        error = self.blocked(("restore", "portainer"), "No local backup receipt")
        self.assertIn("sudo stacksmith recover portainer@SNAPSHOT --plan", error.splitlines())

        # An independent snapshot can still be staged while the Server is
        # unreachable. A valid tar of another app must fail the payload check.
        self.phase = "missing Portainer database | "
        failed = self.previews("recover", "portainer@" + invalid, expect=("Selected snapshot", invalid))
        failure = self.run_human(("apply", "--plan", failed, *self.flags), (1,))
        self.assertEqual(failure.stdout, "")
        self.assertIn("Incomplete recovery archive", " ".join(failure.stderr.split()))
        self.assertIn("Do not replay", " ".join(failure.stderr.split()))
        self.assertIn("sudo stacksmith work " + failed, failure.stderr.splitlines())
        incomplete = self.human("work", failed)
        self.assertIn("Incomplete staging attempt", incomplete)
        self.assertNotIn("A failed operation", " ".join(incomplete.split()))
        self.assertIn("Do not import", " ".join(incomplete.split()))
        self.assertNotIn("apply --plan", incomplete)

        self.phase = "independently selected Portainer backup | "
        key = self.previews("recover", "portainer@" + selected, expect=("Selected snapshot", selected))
        result = self.apply(key, "Private plaintext archive ready for portainer")
        folder = STATE / "recovery/portainer"
        marker, = folder.glob("restore-*/VERIFIED.json")
        staged = marker.with_name("portainer.tar.gz")
        source = (repo / selected).read_bytes()
        checksum = hashlib.sha256(source).hexdigest()
        self.assertTrue(staged.read_bytes() == source)
        self.assertEqual(staged.stat().st_mode & 0o777, 0o600)
        self.assertEqual(json.loads(marker.read_text()), dict(target="portainer", snapshot=selected, sha256=checksum))
        for text in (result, self.human("work", key)):
            for value in (str(staged), str(marker), checksum):
                self.assertIn(value, text.splitlines())
            self.assertIn("Import only in isolation.", " ".join(text.split()))
        self.assertTrue(database.read_text() == PRIVATE)
        self.assertFalse((folder / "latest.json").exists())
        self.assertEqual(service.ACTIONS.read_text().splitlines(), ["read", "read"])


def load_tests(loader, tests, pattern):
    suite = unittest.TestSuite()
    for name in ("test_server_changes", "test_portainer_recovery"):
        for flags in ((), ("--verbose",)):
            case = ServerCommands(name)
            case.flags = flags
            suite.addTest(case)
    return suite


if __name__ == "__main__":
    unittest.main()
