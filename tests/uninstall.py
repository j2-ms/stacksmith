"""Removal in readiness.py's empty, network-disabled container. No real services."""

import json
import os
from pathlib import Path
import shutil
import socket
import subprocess
import sys
import unittest

sys.path.insert(0, "/fixture")
from readiness import CLI, MOCK, PRIVATE, ROOT, STATE, ServerFixture
from terminal import Terminal


JOURNAL = STATE / "operations.jsonl"
PLANS = STATE / "plans"
PURGE = ("uninstall", "all", "--purge", "--plan")


class Uninstall(ServerFixture):
    @classmethod
    def setUpClass(cls):
        # ServerFixture requires an empty network namespace, a disposable
        # filesystem and no existing installation, system tools or sockets.
        super().setUpClass()
        docker = Path("/usr/bin/docker")
        docker.write_text(docker.read_text().replace(
            'case "$0 $*" in',
            '''case "$0 $*" in
  "/usr/bin/docker ps --all --quiet --no-trunc") cat consumers ;;
  "/usr/bin/docker container inspect --format {{json .}} "*) cat consumer.json ;;''',
        ))

    def setUp(self):
        super().setUp()
        (MOCK / "consumers").touch()
        self.reinstall()

    def reinstall(self):
        if not CLI.exists():
            shutil.copyfile("/fixture/stacksmith", CLI)
            CLI.chmod(0o755)

    def clean_fixture(self):
        self.assertFalse((MOCK / "unexpected").exists(), "unexpected service command")
        for path in (ROOT, STATE, MOCK):
            if path.exists():
                shutil.rmtree(path)

    def command(self, *args, code=0):
        result = subprocess.run([CLI, *args, "--json"], stdin=subprocess.DEVNULL,
                                capture_output=True, text=True, timeout=20)
        self.assertNotIn(PRIVATE, result.stdout + result.stderr)
        self.assertEqual(result.returncode, code, (args, result.stdout, result.stderr))
        self.assertEqual(result.stderr, "")
        self.assertEqual(result.stdout.count("\n"), 1)
        return json.loads(result.stdout)

    def test_ordinary_removal_and_return(self):
        self.assertTrue(self.command("uninstall")["localChecksPassed"])
        self.assertFalse(STATE.exists())
        self.write_inputs()
        token = ROOT / "cloudflare-token"
        original = token.stat().st_ino, token.read_bytes()
        services = self.command("uninstall", "services", "--plan")
        self.assertEqual(services["impact"]["changes"], [])
        self.command("apply", "--plan", services["id"], "--erase", services["host"], code=1)
        self.assertFalse(JOURNAL.exists())
        self.assertEqual(self.command("apply", "--plan", services["id"])["status"], "applied")
        self.assertTrue(CLI.exists())
        all_services = self.command("uninstall", "all", "--plan")
        self.assertEqual(self.command("apply", "--plan", all_services["id"])["status"], "applied")
        self.assertFalse(CLI.exists())
        self.assertEqual((token.stat().st_ino, token.read_bytes()), original)
        self.assertEqual(json.loads(JOURNAL.read_text().splitlines()[-1])["id"], all_services["id"])
        self.reinstall()
        self.assertEqual(self.command("work", all_services["id"])["items"][0]["status"], "applied")
        self.command("apply", "--plan", all_services["id"], code=1)
        self.assertTrue(CLI.exists())

    def test_purge_is_exact_and_separate(self):
        self.write_inputs()
        host = socket.gethostname()
        token = ROOT / "cloudflare-token"
        env = {"PATH": "/usr/local/bin:/usr/bin:/bin", "TERM": "dumb", "LANG": "C.UTF-8"}
        with Terminal([CLI, "uninstall"], env, 40) as terminal:
            self.assertIn("services", terminal.question())
            terminal.send("\n")
            terminal.finish()
        self.assertFalse(STATE.exists())
        with Terminal([CLI, "uninstall", "all", "--purge"], env, 40) as terminal:
            review = " ".join(terminal.question().split())
            self.assertIn("erase " + host, review)
            self.assertIn(str(token), review)
            self.assertNotIn(PRIVATE, review)
            self.assertNotIn("apply --plan", review)
            terminal.send("yes\n")
            terminal.question()
            terminal.send("\n")
            terminal.finish()
        self.assertFalse(JOURNAL.exists())
        self.assertTrue(CLI.exists() and token.exists())
        draft, = PLANS.glob("*.json")
        self.command("work", "discard", draft.stem)
        app = STATE / "services/notes"
        app.mkdir(parents=True)
        data = app / "data"
        data.write_text(PRIVATE)
        review = self.command(*PURGE)
        self.assertIn(str(token), review["impact"]["changes"])
        decision = ("apply", "--plan", review["id"])
        self.command(*decision, code=1)
        self.command(*decision, "--erase", "different-host", code=1)
        token.write_text(PRIVATE * 3 + "\n")
        self.command(*decision, "--erase", host, code=1)
        self.assertFalse((PLANS / (review["id"] + ".used")).exists())
        self.assertFalse(JOURNAL.exists())
        self.assertTrue(CLI.exists() and token.exists())
        review = self.command(*PURGE)
        result = self.command("apply", "--plan", review["id"], "--erase", host)
        self.assertEqual((result["status"], result["target"]), ("applied", "purge"))
        self.assertFalse(CLI.exists() or token.exists() or JOURNAL.exists())
        self.assertFalse(list(PLANS.glob("*")))
        self.assertEqual(data.read_text(), PRIVATE)
        self.reinstall()
        self.assertTrue(self.command("uninstall")["localChecksPassed"])
        self.command("apply", "--plan", review["id"], "--erase", host, code=1)
        self.assertTrue(CLI.exists())

    def test_unknown_paths_links_consumers_and_scheduled_callers(self):
        self.write_inputs()
        token = ROOT / "cloudflare-token"
        token.chmod(0o644)
        self.command(*PURGE, code=1)
        token.chmod(0o600)
        mystery = ROOT / "unknown"
        mystery.touch(mode=0o600)
        self.command(*PURGE, code=1)
        mystery.unlink()
        secret = ROOT / "agent-secret"
        secret.symlink_to(token)
        self.command(*PURGE, code=1)
        secret.unlink()
        os.link(token, secret)
        self.command(*PURGE, code=1)
        secret.unlink()
        cron = Path("/etc/cron.d/fixture-stacksmith")
        cron.parent.mkdir(exist_ok=True)
        self.assertFalse(cron.exists())
        cron.write_text("@daily root /usr/local/bin/stacksmith doctor # " + PRIVATE + "\n")
        self.addCleanup(cron.unlink)
        self.assertFalse(self.command("uninstall", code=2)["localChecksPassed"])
        self.command(*PURGE, code=1)
        cron.write_text("# inactive\n")
        consumer = {"Id": "b" * 64, "Name": "/independent", "Image": "other",
                    "State": {"Status": "running"}, "Config": {"Image": "other", "Env": [PRIVATE]},
                    "HostConfig": {}, "NetworkSettings": {"Networks": {}},
                    "Mounts": [{"Type": "bind", "Source": str(token), "Destination": "/key"}]}
        (MOCK / "consumers").write_text(consumer["Id"] + "\n")
        (MOCK / "consumer.json").write_text(json.dumps(consumer))
        self.command(*PURGE, code=1)
        self.assertFalse(JOURNAL.exists())
        self.assertTrue(CLI.exists() and token.exists())


if __name__ == "__main__":
    unittest.main()
