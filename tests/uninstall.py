"""Removal in readiness.py's empty, network-disabled container. No real services."""

import hashlib
import json
import os
from pathlib import Path
import shutil
import socket
import subprocess
import sys
import unittest
from unittest.mock import patch

sys.path.insert(0, "/fixture")
from readiness import CLI, HOST, MOCK, PRIVATE, ROOT, STATE, Inventory, ServerFixture
from terminal import Terminal


JOURNAL = STATE / "operations.jsonl"
PLANS = STATE / "plans"
PURGE = ("uninstall", "all", "--purge", "--plan")
AGENT_ID = "a" * 64
NETWORK_ID = "d" * 64


def private(path, text):
    path.touch(mode=0o600)
    path.write_text(text)


def agent_inventory(handler):
    # Both the Unix-socket discovery API and the fake Docker executable
    # see the same container, including its stopped and removed states.
    if handler.path == "/v1.44/containers/json?all=1":
        ids = (MOCK / "consumers").read_text().split()
        body = json.dumps([{"Id": identifier} for identifier in ids]).encode()
    elif handler.path == f"/v1.44/containers/{AGENT_ID}/json":
        body = (MOCK / "consumer.json").read_bytes()
    else:
        return original_inventory(handler)
    handler.send_response(200)
    handler.send_header("Content-Length", str(len(body)))
    handler.end_headers()
    handler.wfile.write(body)


original_inventory = Inventory.do_GET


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
  "/usr/bin/docker container inspect --format {{json .}} "*) cat consumer.json ;;
  "/usr/bin/docker network inspect --format {{json .}} stacksmith_agent") cat network.json ;;
  "/usr/bin/docker container stop AGENT_ID")
    mv stopped.json consumer.json
    echo stop >> actions ;;
  "/usr/bin/docker container rm AGENT_ID")
    test ! -e fail-removal || exit 1
    mv empty-network.json network.json
    : > consumers
    echo remove >> actions ;;
  "/usr/bin/docker ps --all --format {{.Names}}")
    if test -s consumers; then echo portainer_agent; fi ;;
  "/usr/bin/docker network rm NETWORK_ID")
    test ! -s consumers
    mv original-networks networks
    echo network >> actions ;;'''.replace("AGENT_ID", AGENT_ID).replace("NETWORK_ID", NETWORK_ID),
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

    def joined_agent(self):
        # A completed earlier join, as in the CLI rediscovery fixture.
        # Never run setup or contact a Server to obtain this record.
        self.enterContext(patch.object(Inventory, "do_GET", agent_inventory))
        ROOT.mkdir(mode=0o700)
        STATE.mkdir(mode=0o700)
        PLANS.mkdir(mode=0o700)
        private(ROOT / "bootstrap.yml", f"server: {HOST}\n")
        private(ROOT / "status-url", f"https://{HOST}/api/status\n")
        private(ROOT / "agent-secret", PRIVATE * 2 + "\n")
        plan = dict(schemaVersion=1, id="", request=dict(action="join", target=HOST),
                    host=socket.gethostname(), created="2026-01-01T00:00:00Z",
                    expires="2026-01-01T00:15:00Z", fingerprint="b" * 64,
                    impact=dict(changes=[], preserves=[], restarts=[], downtime="",
                                recovery="", backupRequired=False, verification=[]))
        plan["id"] = hashlib.sha256(json.dumps(plan, separators=(",", ":")).encode()).hexdigest()
        start = dict(schemaVersion=1, id=plan["id"], action="join", target=HOST, host=plan["host"],
                     status="started", time="2026-01-01T00:01:00Z")
        end = dict(start, status="applied", time="2026-01-01T00:02:00Z")
        private(PLANS / (plan["id"] + ".json"), json.dumps(plan))
        private(PLANS / (plan["id"] + ".used"), json.dumps(start))
        private(JOURNAL, json.dumps(start) + "\n" + json.dumps(end) + "\n")

        mounts = [dict(Type="bind", Source=path, Destination=path, RW=True)
                  for path in ("/var/run/docker.sock", "/var/lib/docker/volumes")]
        agent = dict(Id=AGENT_ID, Name="/portainer_agent", Image="sha256:" + "c" * 64,
                     State=dict(Status="running"), Mounts=mounts,
                     Config=dict(Image="portainer/agent:2.33.3", Env=["AGENT_SECRET=" + PRIVATE * 2],
                                 Labels={"io.stacksmith.managed": "true"}),
                     HostConfig=dict(NetworkMode="stacksmith_agent"),
                     NetworkSettings=dict(Networks={"stacksmith_agent": {}},
                                          Ports={"9001/tcp": [dict(HostIp="127.0.0.1", HostPort="9001")]}))
        private(MOCK / "consumer.json", json.dumps(agent))
        private(MOCK / "stopped.json", json.dumps(dict(agent, State=dict(Status="exited"))))
        (MOCK / "consumers").write_text(AGENT_ID + "\n")
        network = dict(Id=NETWORK_ID, Name="stacksmith_agent", Driver="bridge", Scope="local",
                       Labels={"io.stacksmith.managed": "true"}, Containers={AGENT_ID: {}})
        (MOCK / "network.json").write_text(json.dumps(network))
        (MOCK / "empty-network.json").write_text(json.dumps(dict(network, Containers={})))
        networks = (MOCK / "networks").read_text()
        (MOCK / "original-networks").write_text(networks)
        (MOCK / "networks").write_text(networks + "stacksmith_agent\n")
        return plan["id"]

    def test_retire_agent_then_erase_only_reviewed_data(self):
        setup_id = self.joined_agent()
        originals = {p: (p.stat().st_ino, p.read_bytes()) for p in ROOT.iterdir()}
        services = self.command("uninstall", "services", "--plan")
        self.assertFalse((MOCK / "actions").exists())
        network = MOCK / "network.json"
        original = network.read_bytes()
        shared = json.loads(original)
        shared["Containers"]["e" * 64] = {}
        network.write_text(json.dumps(shared))
        self.command("apply", "--plan", services["id"], code=1)
        self.assertFalse((PLANS / (services["id"] + ".used")).exists())
        self.assertFalse((MOCK / "actions").exists())
        network.write_bytes(original)
        receipt = self.command("apply", "--plan", services["id"])
        self.assertEqual(receipt["retirement"]["setupId"], setup_id)
        self.assertEqual(receipt["retirement"]["reviewed"], ["portainer_agent", "stacksmith_agent"])
        self.assertEqual((MOCK / "actions").read_text().splitlines(), ["stop", "remove", "network"])
        self.assertTrue(CLI.exists())
        for path, before in originals.items():
            self.assertEqual((path.stat().st_ino, path.read_bytes()), before)
        with Terminal([CLI, "setup"], {"PATH": "/usr/local/bin:/usr/bin:/bin", "TERM": "dumb"}, 44) as terminal:
            terminal.finish()
            result = " ".join(terminal.transcript[terminal.stdout].decode().split())
            self.assertIn("intentional service retirement", result)
            self.assertNotIn(PRIVATE, result)
        review = self.command(*PURGE)
        self.assertIn(str(ROOT / "agent-secret"), review["impact"]["changes"])
        result = self.command("apply", "--plan", review["id"], "--erase", review["host"])
        self.assertEqual(result["status"], "applied")
        self.assertFalse(CLI.exists() or JOURNAL.exists() or any(p.exists() for p in originals))
        self.assertFalse(list(PLANS.iterdir()))
        self.assertEqual((MOCK / "actions").read_text().splitlines(), ["stop", "remove", "network"])

    def test_agent_stop_without_confirmed_removal_keeps_evidence(self):
        self.joined_agent()
        review = self.command(*PURGE)
        (MOCK / "fail-removal").touch()
        args = ("apply", "--plan", review["id"], "--erase", review["host"])
        self.command(*args, code=1)
        entry = self.command("work", review["id"])["items"][0]
        self.assertEqual((entry["status"], entry["marker"]), ("failed", "present"))
        self.command(*args, code=1)
        self.command(*PURGE, code=1)
        self.assertTrue(CLI.exists() and JOURNAL.exists() and (ROOT / "agent-secret").exists())
        self.assertEqual((MOCK / "actions").read_text().splitlines(), ["stop"])

    def test_retired_agent_settings_still_checked_without_docker(self):
        self.joined_agent()
        review = self.command("uninstall", "services", "--plan")
        self.command("apply", "--plan", review["id"])
        history = JOURNAL.read_bytes()
        # Temporarily take only ServerFixture's synthetic listener offline.
        sock = Path("/var/run/docker.sock")
        offline = MOCK / "inventory.sock"
        self.assertTrue(sock.is_socket() and not sock.is_symlink())
        sock.rename(offline)
        self.addCleanup(offline.rename, sock)
        secret = ROOT / "agent-secret"
        original = secret.read_bytes()
        secret.write_text(PRIVATE * 3 + "\n")
        self.command(*PURGE, code=1)
        self.assertTrue(CLI.exists() and secret.exists())
        self.assertEqual(JOURNAL.read_bytes(), history)
        secret.write_bytes(original)
        plan = self.command(*PURGE)
        self.assertIn(str(secret), plan["impact"]["changes"])

    def test_purge_keeps_the_fleet_owners_private_files(self):
        self.write_inputs()
        kept = [ROOT / name for name in ("fleet.yml", "rollout.json", "rollout-key")]
        for path in kept:
            private(path, PRIVATE + "\n")
        review = self.command(*PURGE)
        for path in kept:
            self.assertIn(str(path), review["impact"]["preserves"])
            self.assertNotIn(str(path), review["impact"]["changes"])
        kept[2].write_text(PRIVATE * 2 + "\n")
        self.command("apply", "--plan", review["id"], "--erase", review["host"], code=1)
        self.assertFalse(JOURNAL.exists())
        self.assertTrue(CLI.exists() and (ROOT / "cloudflare-token").exists())
        before = {path: (path.stat().st_ino, path.read_bytes()) for path in kept}
        review = self.command(*PURGE)
        self.command("apply", "--plan", review["id"], "--erase", review["host"])
        self.assertFalse(CLI.exists() or JOURNAL.exists() or (ROOT / "cloudflare-token").exists())
        self.assertEqual({path: (path.stat().st_ino, path.read_bytes()) for path in kept}, before)

    def test_cli_dependencies_include_linked_jobs_and_custom_scheduler(self):
        self.write_inputs()
        units = Path("/etc/systemd/system")
        cron = Path("/etc/cron.d")
        units.mkdir(parents=True, exist_ok=True)
        cron.mkdir(exist_ok=True)
        masked = units / "fixture-masked.service"
        caller = units / "fixture-linked.service"
        timer_job = units / "stacksmith-maintenance.service"
        cron_job = cron / "fixture-linked"
        vendor = Path("/usr/lib/systemd/system/fixture-independent.service")
        vendor.parent.mkdir(parents=True, exist_ok=True)
        alias = units / "dbus-org.example.Fixture.service"
        enabled = units / "multi-user.target.wants" / vendor.name
        enabled.parent.mkdir(exist_ok=True)
        for path in (masked, caller, timer_job, cron_job, vendor, alias, enabled):
            self.assertFalse(path.exists() or path.is_symlink())
            self.addCleanup(path.unlink, missing_ok=True)
        vendor.write_text("[Service]\nExecStart=/usr/bin/true\n")
        alias.symlink_to(vendor)
        enabled.symlink_to(vendor)
        masked.symlink_to("/dev/null")
        private(timer_job, "[Service]\nExecStart=/usr/bin/python3 /usr/local/libexec/stacksmith-maintenance.py\n")
        self.assertTrue(self.command("uninstall")["localChecksPassed"])
        timer_job.write_text("[Service]\nExecStart=/usr/local/bin/stacksmith maintenance update\n")
        self.assertTrue(self.command("uninstall", code=2)["blockers"])
        timer_job.unlink()
        actual = ROOT / "fixture.service"
        private(actual, "[Service]\nExecStart=/usr/local/bin/stacksmith doctor\n")
        caller.symlink_to(actual)
        self.assertTrue(self.command("uninstall", code=2)["blockers"])
        caller.unlink()
        actual.write_text("@daily root /usr/local/bin/stacksmith status # " + PRIVATE + "\n")
        cron_job.symlink_to("../stacksmith/fixture.service")
        self.assertTrue(self.command("uninstall", code=2)["blockers"])
        actual.write_text("# independent task\n")
        review = self.command("uninstall", "cli", "--plan")
        actual.chmod(0o620)
        self.assertTrue(self.command("uninstall", code=2)["unavailable"])
        self.command("apply", "--plan", review["id"], code=1)
        self.assertTrue(CLI.exists())
        self.assertFalse(JOURNAL.exists())
        cron_job.unlink()
        other = MOCK / "outside"
        private(other, "@daily root /usr/local/bin/stacksmith status\n")
        cron_job.symlink_to(other)
        checks = self.command("uninstall", code=2)
        self.assertTrue(checks["unavailable"])
        self.assertFalse(checks["blockers"])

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
