"""Installed coordinator in the empty, network-disabled Server container.

Only the coordinator is real. A local process answers fixed SSH requests.
The simulated Portainer API listens on loopback with a temporary certificate.
"""

from datetime import UTC, datetime
import hashlib
from http.server import HTTPServer
import json
import shutil
import ssl
import subprocess
import sys
import threading
import unittest
from unittest.mock import patch

sys.path.insert(0, "/fixture")
from commands import ENV, HumanCommands
from readiness import CLI, MOCK, PRIVATE, ROOT, STATE, Inventory
from terminal import Terminal
from uninstall import JOURNAL, private


HOSTS = {"spark": 3, "ash": 4}
VERSION = "2.33.3"
SELECTED = MOCK / "selected fleet.yml"
PROGRESS = STATE / "rollout.json"
CALLS = MOCK / "contacts"


def record(contact):
    with CALLS.open("a") as log:
        print(contact, file=log)


def container(host):
    version = VERSION if (MOCK / host).exists() else "2.33.2"
    return dict(kind="agent", name="portainer_agent", state="running", image="portainer/agent:" + version,
                id=hashlib.sha256((host + version).encode()).hexdigest(),
                imageId="sha256:" + hashlib.sha256(version.encode()).hexdigest())


class Portainer(Inventory):
    def do_GET(self):
        record("https")
        key = self.headers.get("X-API-Key")
        paths = {f"/api/endpoints/{i}/docker/containers/json": host for host, i in HOSTS.items()}
        if self.path == "/api/status" and key is None:
            data = {"Version": VERSION}
        elif self.path in paths and key == PRIVATE:
            data = [dict(container(paths[self.path]), Names=["/portainer_agent"])]
        else:
            (MOCK / "unexpected").touch()
            self.send_error(404)
            return
        body = json.dumps(data).encode()
        self.send_response(200)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)


def agent():
    # Never run the supplied command. Match only this fixture's two Agents.
    assert sys.argv[1:-2] == ["-T", "-oBatchMode=yes", "-oConnectTimeout=10", "-oClearAllForwardings=yes",
                              "-oForwardAgent=no", "-oStrictHostKeyChecking=yes", "--"]
    address, request = sys.argv[-2:]
    host = {f"operator@{name}": name for name in HOSTS}[address]
    record("ssh " + host)
    key = MOCK / (host + ".plan")
    target = "agent-v" + VERSION
    if request == f"{CLI} discover --json":
        origin = json.loads((ROOT / "rollout.json").read_text())["server"]
        policy = dict(installed=True, configKnown=True, timerKnown=True, statusUrl=origin + "/api/status")
        result = dict(schemaVersion=1, host=host, os="linux", docker=True, role="agent",
                      containers=[container(host)], maintenance=policy)
    elif request == f"{CLI} plan maintenance {target} --json":
        # Match the v2 field order and RFC3339 precision for the host review ID.
        stamp = datetime.now(UTC).strftime("%Y-%m-%dT%H:%M:%S.%f").rstrip("0").rstrip(".") + "Z"
        result = dict(schemaVersion=2, id="", request=dict(action="maintenance", target=target), host=host,
                      created=stamp, expires="0001-01-01T00:00:00Z", fingerprint="b" * 64,
                      impact=dict(changes=[], preserves=[], restarts=["portainer_agent"], downtime="",
                                  recovery="", backupRequired=False, verification=[]))
        result["id"] = hashlib.sha256(json.dumps(result, separators=(",", ":")).encode()).hexdigest()
        key.write_text(result["id"])
    else:
        review = key.read_text()
        assert request == f"{CLI} apply --plan {review} --json"
        (MOCK / host).touch(exist_ok=False)  # A second dispatch fails even after a lost reply.
        if host == "spark":
            sys.exit(255)
        result = dict(schemaVersion=1, id=review, host=host, action="maintenance", target=target, status="applied")
    print(json.dumps(result))


class RolloutCommands(HumanCommands):
    flags = ()
    selection = ("--inventory", SELECTED)

    def setUp(self):
        super().setUp()
        cert, key = MOCK / "server.crt", MOCK / "server.key"
        subprocess.run(["openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "1",
                        "-subj", "/CN=127.0.0.1", "-addext", "subjectAltName=IP:127.0.0.1",
                        "-keyout", key, "-out", cert], check=True, capture_output=True, timeout=10, env=ENV)
        tls = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        tls.load_cert_chain(cert, key)
        key.unlink()
        self.enterContext(patch.dict(ENV, SSL_CERT_FILE=str(cert)))
        server = HTTPServer(("127.0.0.1", 0), Portainer)
        self.addCleanup(server.server_close)
        server.socket = tls.wrap_socket(server.socket, server_side=True)
        threading.Thread(target=server.serve_forever, daemon=True).start()
        self.addCleanup(server.shutdown)
        ROOT.mkdir(mode=0o700)
        private(ROOT / "rollout-key", PRIVATE)
        private(ROOT / "rollout.json", json.dumps(dict(server=f"https://127.0.0.1:{server.server_port}",
                                                       batchSize=1, endpoints=HOSTS)))
        hosts = {name: dict(address="operator@" + name, role="agent") for name in HOSTS}
        private(SELECTED, json.dumps(dict(schemaVersion=1, hosts=hosts)))
        ssh = CLI.with_name("ssh")
        with ssh.open("x") as script:
            script.write("""#!/usr/local/bin/python3 -IS
import runpy
try:
    runpy.run_path("/fixture/rollout-commands.py")["agent"]()
except Exception:
    open("/run/fixture/unexpected", "a").close()
    raise
""")
        self.addCleanup(ssh.unlink)
        ssh.chmod(0o755)

    def step(self, task, *, code=0, omit_selection=False):
        selection = () if omit_selection else self.selection
        if task == "status":
            before = CALLS.read_bytes(), PROGRESS.read_bytes(), JOURNAL.read_bytes()
        run = self.run_human(("rollout", task, *selection, *self.flags), (code,))
        if task == "status":
            self.assertTrue(before == (CALLS.read_bytes(), PROGRESS.read_bytes(), JOURNAL.read_bytes()),
                            "status contacted a host or changed the saved rollout")
        if code:
            self.assertEqual(run.stdout, "")
            return run.stderr
        return run.stdout

    def check_command(self, text, task):
        path = f"'{SELECTED}'" if self.selection else "fleet.yml"
        self.assertIn(f"sudo stacksmith rollout {task} --inventory {path}", text.splitlines())

    def review(self, task, host):
        text = self.step(task)
        progress = json.loads(PROGRESS.read_text())
        entry, = progress["batch"]
        self.assertEqual((entry["host"], entry["endpoint"]), (host, HOSTS[host]))
        self.assertIn(f"environment {HOSTS[host]}", text)
        self.assertIn("portainer/agent:2.33.2", text)
        self.assertIn("without another prompt", " ".join(text.split()))
        self.assertEqual(entry["planId"] in text, bool(self.flags))
        for verb in ("approve", "discard"):
            self.check_command(text, verb + ":" + progress["approval"])
        return progress["approval"], entry["planId"]

    def test_agent_rollout(self):
        self.phase = "published v0.7.1 | "
        shutil.copyfile("/fixture/stacksmith-v0.7.1", CLI)
        try:
            old = self.step("start:spark")
            stale = json.loads(PROGRESS.read_text())["approval"]
            self.assertIn("approve:" + stale, old)
        finally:
            shutil.copyfile("/fixture/stacksmith", CLI)

        self.phase = "changed coordinator | "
        before = CALLS.read_bytes()
        saved = self.step("status")
        self.assertIn("coordinator changed", saved)
        self.assertNotIn(stale, saved)
        self.check_command(saved, "next")
        refused = self.step("approve:" + stale, code=1)
        self.assertNotIn(stale, refused)
        self.check_command(refused, "status")
        stop = self.command("rollout", "status", "--inventory", SELECTED)["discard"].removeprefix("rollout ")
        self.check_command(saved, stop)
        stopped = self.step(stop)
        self.assertIn("sudo stacksmith work --verbose", stopped.splitlines())
        self.assertNotIn("work discard", stopped)
        self.assertEqual(CALLS.read_bytes(), before)

        self.phase = "first Agent | "
        approval, review = self.review("start:spark", "spark")
        self.check_command(self.step("status"), "approve:" + approval)
        lost = self.step("approve:" + approval, code=1)
        self.assertIn("Do not replay", " ".join(lost.split()))
        self.check_command(lost, "status")
        self.phase = "lost reply | "
        # A return without the original --inventory must still expose the uncertain host.
        wrong = self.step("status", omit_selection=True)
        self.assertIn("Change unconfirmed on spark", wrong)
        self.assertIn("sudo stacksmith work " + review, wrong.splitlines())
        self.assertNotIn("stacksmith rollout", wrong)
        pending = self.step("status")
        self.assertIn("sudo stacksmith work " + review, pending.splitlines())
        self.assertIn(str(JOURNAL), pending.splitlines())
        self.assertNotRegex(pending, "approve:|discard:|rollout next")
        self.check_command(pending, "resume")
        self.check_command(self.step("resume"), "next")

        self.phase = "next Agent | "
        approval, _ = self.review("next", "ash")
        # A terminal gets progress on stderr. The earlier piped approval never prompts.
        args = ("rollout", "approve:" + approval, "--inventory", SELECTED, *self.flags)
        with Terminal([CLI, *args], ENV, 44, cwd=MOCK) as term:
            term.finish()
            term.record(self.label(args), *self.hidden())
            finished = term.transcript[term.stdout].decode()
            progress = " ".join(term.transcript[term.stderr].decode().split())
            self.assertEqual(progress.count("Running apply over SSH on ash"), 1)
            if self.flags:
                self.assertIn("Checking Agent access in Portainer environment 4", progress)
            self.assertNotIn("Running apply", finished)
        for text in (finished, self.step("status")):
            self.assertIn("rollout complete", text)
            self.assertIn("Confirm the environments in Portainer", text)
            self.assertNotIn("stacksmith rollout", text)
            self.assertEqual(review in text, bool(self.flags))
        history = [json.loads(line)["progress"]["status"] for line in JOURNAL.read_text().splitlines()]
        self.assertEqual(history, ["approval-required", "discarded", "approval-required", "verification-required",
                                   "verified", "approval-required", "verification-required", "complete"])
        self.assertFalse(PRIVATE in PROGRESS.read_text() + JOURNAL.read_text(), "token in coordinator records")

    def test_default_inventory(self):
        # No --inventory. The follow-up must still name the file that was
        # checked, including on return from an interrupted first batch.
        self.selection = ()
        SELECTED.rename(MOCK / "fleet.yml")
        approval, review = self.review("start:spark", "spark")
        lost = self.step("approve:" + approval, code=1)
        self.check_command(lost, "status")
        pending = self.step("status")
        self.assertIn("sudo stacksmith work " + review, pending.splitlines())
        self.check_command(pending, "resume")
        self.check_command(self.step("resume"), "next")
        approval, _ = self.review("next", "ash")
        before = CALLS.read_bytes()
        result = self.step("discard:" + approval)
        self.assertIn("Verified Agents stay in place.", " ".join(result.split()))
        self.assertIn("sudo stacksmith work --verbose", result.splitlines())
        self.assertEqual(CALLS.read_bytes(), before)
        self.assertTrue((MOCK / "spark").exists())
        self.assertFalse((MOCK / "ash").exists())


def load_tests(loader, tests, pattern):
    suite = unittest.TestSuite()
    for name in loader.getTestCaseNames(RolloutCommands):
        for flags in ((), ("--verbose",)):
            case = RolloutCommands(name)
            case.flags = flags
            suite.addTest(case)
    return suite


if __name__ == "__main__":
    unittest.main()
