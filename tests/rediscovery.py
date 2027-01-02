"""Exercise reinstall in the network-disabled release fixture.

Use the real launcher and CLI. Docker's read-only API, the prior Agent
installation and tailnet are synthetic. A loopback workload stays up.
The Linux adoption check also observes a real, independent Portainer
through an update and offline recovery with an unusable CLI.
"""

from concurrent.futures import ThreadPoolExecutor
import hashlib
from http.client import HTTPConnection
from http.server import BaseHTTPRequestHandler, HTTPServer
import json
import os
from pathlib import Path
import runpy
import shutil
import socket
from socketserver import UnixStreamServer
import threading
import unittest
from urllib.request import urlopen


def require_fixture():
    if (Path(__file__) != Path("/fixture/rediscovery.py") or not Path("/.dockerenv").is_file()
            or set(os.listdir("/sys/class/net")) != {"lo"} or os.geteuid() != 0):
        raise RuntimeError("needs an isolated release fixture")


def portainer_identity():
    # The release fixture shares only this disposable Server's isolated
    # loopback. Never follow links, use a proxy or print instance details.
    def get(path):
        client = HTTPConnection("127.0.0.1", 9000, timeout=3)
        try:
            client.request("GET", path)
            response = client.getresponse()
            data = response.read(1_048_577)
            if response.status != 200 or not data or len(data) > 1_048_576:
                raise AssertionError("the isolated Portainer workload is unavailable")
            return data
        finally:
            client.close()

    status = json.loads(get("/api/status"))
    public = json.loads(get("/api/settings/public"))
    fields = (status.get("InstanceID"), status.get("Version"), public.get("LogoURL"))
    if not all(isinstance(value, str) and value for value in fields):
        raise AssertionError("the isolated Portainer identity is incomplete")
    return fields, hashlib.sha256(get("/stacksmith.svg")).digest()


def update_and_recover(case, live, journal, check_retained):
    # Keep probing the same Server even while the CLI is being replaced.
    # Only the isolated fixture can enter here. It has no Docker access.
    require_fixture()
    old = case.cli("--version")["version"]
    original = hashlib.sha256(live.read_bytes()).hexdigest()
    previous = live.with_name("stacksmith.previous-" + original)
    recover = live.with_name("stacksmith-recover")
    history = journal.read_bytes()
    done = threading.Event()

    def observe():
        while not done.wait(0.25):
            check_retained()

    with ThreadPoolExecutor(max_workers=1) as pool:
        observer = pool.submit(observe)
        try:
            review = case.cli("update", "cli", "--plan")
            case.assertTrue(review["request"]["publishedStable"])
            case.assertEqual(review["impact"]["restarts"], [])
            check_retained()
            applied = case.cli("apply", "--plan", review["id"])
            case.assertEqual(applied["status"], "applied")
            case.assertEqual(applied["previous"], str(previous))
            case.assertEqual(applied["tag"], review["request"]["tag"])
            case.assertEqual(hashlib.sha256(previous.read_bytes()).hexdigest(), original)
            case.assertNotEqual(hashlib.sha256(live.read_bytes()).hexdigest(), original)
            receipts = journal.read_bytes()
            case.assertTrue(receipts.startswith(history))

            # No calls to the replacement. Diagnose from a new terminal and
            # require a separate decision before restoring the previous CLI.
            live.chmod(0o644)
            case.assertFalse(os.access(live, os.X_OK))
            with case.terminal([recover], width=80) as term:
                term.expect("The update record confirms the CLI directory was saved to disk.")
                term.finish()
            case.assertFalse(os.access(live, os.X_OK), "The read-only check changed the CLI")
            check_retained()
            with case.terminal([recover, "restore"], width=80) as term:
                term.expect("Type restore")
                term.send("restore\n")
                term.expect("Restored Stacksmith " + old)
                term.finish()
            case.check_live(old)
            case.assertTrue(journal.read_bytes() == receipts, "Recovery changed the operation journal")
            case.assertEqual(case.cli("work", review["id"])["items"][0]["status"], "applied")
            check_retained()
        finally:
            done.set()
        observer.result()


def retire_agent(case, live, agent, inventory, journal, check_workload):
    """Only exact inspection, stop and removal commands exist in this fake."""
    require_fixture()
    docker = Path("/usr/bin/docker")
    mock = Path("/run/stacksmith-agent-fixture")
    if docker.exists() or docker.is_symlink() or mock.exists() or mock.is_symlink():
        raise RuntimeError("needs an empty network-disabled Agent fixture")
    mock.mkdir(mode=0o700)
    case.addCleanup(shutil.rmtree, mock)
    network = dict(Name="stacksmith_agent", Id="d"*64, Driver="bridge", Scope="local",
                   Labels={"io.stacksmith.managed": "true"}, Containers={agent["Id"]: {}})
    (mock / "network-id").write_text(network["Id"])
    (mock / "id").write_text(agent["Id"])
    (mock / "running").write_text(json.dumps(agent))
    (mock / "stopped").write_text(json.dumps(dict(agent, State={"Status": "exited"})))
    (mock / "empty-network").write_text(json.dumps(dict(network, Containers={})))
    (mock / "network").write_text(json.dumps(dict(network, Containers={agent["Id"]: {}, "f"*64: {}})))
    log = mock / "actions"
    docker.write_text(r'''#!/bin/sh
set -eu
cd /run/stacksmith-agent-fixture
agent=$(cat id)
network=$(cat network-id)
case "$*" in
  "ps --all --quiet --no-trunc") if [ ! -f removed ]; then cat id; fi ;;
  "ps --all --format {{.Names}}") if [ ! -f removed ]; then echo portainer_agent; fi ;;
  "volume ls --format {{.Name}}") : ;;
  "network ls --format {{.Name}}") if [ ! -f retired ]; then echo stacksmith_agent; fi ;;
  "container inspect --format {{json .}} $agent")
    test ! -f removed
    if [ -f inactive ]; then cat stopped; else cat running; fi ;;
  "network inspect --format {{json .}} stacksmith_agent")
    test ! -f retired
    if [ -f removed ]; then cat empty-network; else cat network; fi ;;
  "container stop $agent")
    test ! -f removed
    test ! -f inactive
    if [ -f interrupted ]; then echo interrupted >>actions; exit 1; fi
    echo stop >>actions; touch inactive ;;
  "container rm $agent")
    test -f inactive; test ! -f removed
    echo remove >>actions; touch removed ;;
  "network rm $network")
    test -f removed; test ! -f retired
    echo network >>actions; touch retired ;;
  *) touch unexpected; exit 1 ;;
esac
''')
    docker.chmod(0o755)
    case.addCleanup(docker.unlink)
    # A second endpoint blocks even the preview. Ordinary services can
    # still be running, including our unrelated independent workload.
    before = journal.read_bytes()
    case.cli("uninstall", "services", "--plan", ok=False)
    case.assertFalse(log.exists())
    case.assertEqual(journal.read_bytes(), before)
    (mock / "network").write_text(json.dumps(network))
    for flags in ((), ("--verbose",)):
        with case.terminal([live, "uninstall", "services", *flags], width=44) as term:
            review = term.question()
            for part in ("Portainer Agent", "private network", "registration", "remove services"):
                case.assertIn(part, review)
            for name in ("portainer_agent", "stacksmith_agent"):
                case.assertNotIn(name, review)
            term.send("details\n")
            evidence = term.question()
            for name in ("portainer_agent", "stacksmith_agent"):
                case.assertIn(name, evidence)
            term.send("\n")
            term.finish()
            term.record("Agent retirement, inspect details and defer" + (" --verbose" if flags else ""))
    case.assertFalse(log.exists())
    review = case.cli("uninstall", "services", "--plan")
    (mock / "interrupted").touch()
    case.cli("apply", "--plan", review["id"], ok=False)
    case.assertEqual(log.read_text().splitlines(), ["interrupted"])
    case.assertEqual(case.cli("work", review["id"])["items"][0]["status"], "failed")
    case.cli("apply", "--plan", review["id"], ok=False)
    case.assertEqual(log.read_text().splitlines(), ["interrupted"])
    case.assertFalse((mock / "inactive").exists() or (mock / "removed").exists())
    check_workload()
    (mock / "interrupted").unlink()
    fresh = case.cli("uninstall", "services", "--plan")
    case.assertNotEqual(fresh["id"], review["id"])
    result = case.cli("apply", "--plan", fresh["id"])
    case.assertEqual(result["status"], "applied")
    case.assertEqual(result["retirement"]["reviewed"], ["portainer_agent", "stacksmith_agent"])
    case.assertEqual(log.read_text().splitlines(), ["interrupted", "stop", "remove", "network"])
    case.assertFalse((mock / "unexpected").exists())
    case.assertTrue(live.exists() and journal.exists() and Path("/etc/stacksmith/agent-secret").exists())
    inventory["/v1.44/containers/json?all=1"] = []
    with case.terminal([live, "setup"], width=44) as term:
        term.finish()
        text = " ".join(term.transcript[term.stdout].decode().split())
        case.assertIn("intentional service retirement", text)
        case.assertIn("#reuse-retained-data", text)
        case.assertNotIn("> ", text)
    check_workload()


def run(case, *, with_portainer=False):
    require_fixture()
    settings = Path("/etc/stacksmith")
    state = Path("/var/lib/stacksmith")
    sock = Path("/var/run/docker.sock")
    live = Path("/usr/local/bin/stacksmith")
    systemctl = Path("/usr/bin/systemctl")
    tailscale = Path("/usr/bin/tailscale")
    unit = Path("/etc/systemd/system/stacksmith-filter.socket")
    if any(p.exists() or p.is_symlink() for p in (settings, state, sock, live, systemctl, tailscale, unit)):
        raise RuntimeError("needs an empty, isolated release fixture")
    original_server = portainer_identity() if with_portainer else None

    host, name = socket.gethostname(), "admin.mydomain.test"
    secret = "private-fixture-never-print-this-value"
    calls = []
    agent = dict(Id="a"*64, Image="sha256:" + "b"*64, Name="/portainer_agent",
                 Config=dict(Image="portainer/agent:2.33.1", Env=["AGENT_SECRET=" + secret],
                             Labels={"io.stacksmith.managed": "true"}),
                 HostConfig={"NetworkMode": "stacksmith_agent"}, State={"Status": "running"},
                 NetworkSettings=dict(Networks={"stacksmith_agent": {}},
                                      Ports={"9001/tcp": [dict(HostIp="127.0.0.1", HostPort="9001")]}),
                 Mounts=[dict(Type="bind", Source=source, Destination=source, RW=True)
                         for source in (str(sock), "/var/lib/docker/volumes")])
    inventory = {
        "/version": {"ApiVersion": "1.44"},
        "/v1.44/containers/json?all=1": [{"Id": agent["Id"]}],
        "/v1.44/containers/" + agent["Id"] + "/json": agent,
    }

    class Local(BaseHTTPRequestHandler):
        def do_GET(self):
            if self.path == "/workload":
                value = "running"
            else:
                calls.append(self.path)
                value = inventory[self.path]
            body = json.dumps(value).encode()
            self.send_response(200)
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)

        def log_message(self, *args):
            pass

    case.addCleanup(sock.unlink, missing_ok=True)
    engine = UnixStreamServer(str(sock), Local)
    service = HTTPServer(("127.0.0.1", 0), Local)
    for instance in (engine, service):
        threading.Thread(target=instance.serve_forever, daemon=True).start()
        case.addCleanup(instance.server_close)
        case.addCleanup(instance.shutdown)

    def check_workload():
        with urlopen(f"http://127.0.0.1:{service.server_port}/workload", timeout=3) as r:
            case.assertEqual(json.load(r), "running")
        if with_portainer:
            case.assertTrue(portainer_identity() == original_server, "Portainer identity or served data changed")

    for path, command in (
        (systemctl, r'''[ "$1" = show ] || exit 1
printf 'LoadState=not-found\nActiveState=inactive\n'
'''),
        (tailscale, '''case "$*" in
  "status --json --peers=false") echo '{"BackendState":"Running","TailscaleIPs":["100.64.0.9"]}' ;;
  "serve status --json") echo '{}' ;;
  *) exit 1 ;;
esac
'''),
    ):
        path.write_text("#!/bin/sh\n" + command)
        path.chmod(0o755)
        case.addCleanup(path.unlink)

    def private(path, text):
        path.write_text(text)
        path.chmod(0o600)

    case.install()
    case.assertFalse(settings.exists() or state.exists(), "a fresh CLI install should leave no setup hints")
    settings.mkdir(mode=0o700)
    case.addCleanup(shutil.rmtree, settings)
    status = settings / "status-url"
    private(status, "https://" + name + "/api/status\n")
    # A maintenance endpoint alone says nothing about setup ownership.
    with case.terminal([live, "setup"], width=44) as term:
        term.finish(1)
        message = " ".join(term.transcript[term.stderr].decode().split())
        case.assertIn("stacksmith status", message)
        case.assertNotIn("journal", message)
        case.assertNotIn(b"> ", term.transcript[term.stdout])
    case.assertFalse(state.exists() or calls)
    private(settings / "bootstrap.yml", "server: " + name + "\n")
    private(settings / "agent-secret", secret + "\n")
    state.mkdir(mode=0o700)
    plans = state / "plans"
    plans.mkdir(mode=0o700)
    plan = dict(schemaVersion=1, id="", request=dict(action="join", target=name), host=host,
                created="2026-01-01T00:00:00Z", expires="2026-01-01T00:15:00Z", fingerprint="b"*64,
                impact=dict(changes=[], preserves=[], restarts=[], downtime="", recovery="", backupRequired=False,
                            verification=[]))
    plan["id"] = hashlib.sha256(json.dumps(plan, separators=(",", ":")).encode()).hexdigest()
    receipt = dict(schemaVersion=1, id=plan["id"], action="join", target=name,
                   host=host, status="started", time="2026-01-01T00:01:00Z")
    start = json.dumps(receipt) + "\n"
    end = json.dumps(dict(receipt, time="2026-01-01T00:02:00Z", status="applied")) + "\n"
    private(plans / (plan["id"] + ".json"), json.dumps(plan))
    private(plans / (plan["id"] + ".used"), start)
    journal = state / "operations.jsonl"
    private(journal, start + end)
    case.assertEqual(case.cli("work")["items"][0]["status"], "applied")

    def snapshot():
        paths = [*settings.iterdir(), *plans.glob(plan["id"] + ".*"), Path("/etc/machine-id")]
        return {p: (p.stat().st_ino, p.stat().st_mode, p.stat().st_uid,
                    hashlib.sha256(p.read_bytes()).hexdigest()) for p in paths}

    before = snapshot()
    check_workload()
    unit.parent.mkdir(parents=True, exist_ok=True)
    unit.touch()
    case.addCleanup(unit.unlink, missing_ok=True)
    for flags in ((), ("--verbose",)):
        with case.terminal([live, "uninstall", "cli", *flags]) as term:
            term.finish(1)
            case.assertFalse(term.transcript[term.stdout])
            view = " ".join(term.transcript[term.stderr].decode().split())
            for part in (unit.name, "Hand off its consumers", "sudo stacksmith work removal"):
                case.assertIn(part, view)
            case.assertNotIn("> ", view)
            term.record("CLI removal blocked by a live dependency" + (" --verbose" if flags else ""))
    case.cli("uninstall", "cli", ok=False)
    unit.unlink()
    removal = case.cli("uninstall", "cli")["id"]
    case.assertEqual(case.cli("apply", "--plan", removal)["status"], "applied")
    case.assertFalse(live.exists())
    check_workload()
    case.install()
    check_workload()
    for command in ([], ["setup", "--help"], ["--version"]):
        with case.terminal([live, *command]) as term:
            term.finish()
            case.assertNotIn(b"> ", term.transcript[term.stdout])
    terminal = runpy.run_path("/fixture/terminal.py")["Terminal"]
    env = {"PATH": "/usr/local/bin:/usr/bin:/bin", "TERM": "dumb"}
    # setup already requests the local check. Missing sudo must stop it
    # before a Server contact decision or any attempt to read private files.
    with terminal([live, "setup"], env, 44, uid=65534) as term:
        term.finish(1)
        case.assertNotIn(b"> ", term.transcript[term.stdout])
        case.assertIn("sudo program is missing", " ".join(term.transcript[term.stderr].decode().split()))
    case.assertEqual(calls, [])
    for width, flags in ((20, ()), (44, ()), (80, ()), (44, ("--verbose",))):
        with case.terminal([live, "setup", *flags], width=width) as term:
            prompt = term.question()
            for part in (host, "Agent is already running", "once over HTTPS", f"Check {name}? [y/N]"):
                case.assertIn(part, prompt)
            case.assertIn("without credentials", prompt)
            case.assertNotIn("Environment Wizard", prompt)
            case.assertNotIn("install the Agent", prompt)
            term.send("\n")
            term.finish()
            text = " ".join(term.transcript[term.stdout].decode().split())
            case.assertIn("No Server contacted. Nothing changed.", text)
            case.assertNotIn(secret, text)
            detail = " ".join(term.transcript[term.stderr].decode().split())
            case.assertEqual("Checking protected service settings" in detail, bool(flags))
            case.assertNotIn(secret, detail)
            if width == 44 and not with_portainer:
                term.record("setup, decline Server contact after Agent reinstall" + (" --verbose" if flags else ""), secret)
    case.assertTrue(calls)
    case.assertEqual(snapshot(), before)
    check_workload()
    case.assertTrue(journal.read_text().startswith(start + end))
    case.assertEqual(len(list(plans.glob("*.used"))), 2)
    if with_portainer:
        def check_retained():
            check_workload()
            case.assertTrue(snapshot() == before, "Settings, machine identity or saved Agent work changed")

        update_and_recover(case, live, journal, check_retained)

    # Mutate the fixture at the confirmation. The old answer cannot follow it.
    with case.terminal([live, "setup"]) as term:
        case.assertIn(name, term.question())
        private(status, "https://changed.mydomain.test/api/status\n")
        term.send("y\n")
        term.finish(1)
        case.assertIn("approved Agent destination", " ".join(term.transcript[term.stderr].decode().split()))
    private(status, "https://" + name + "/api/status\n")

    for path in (settings / "agent-secret", Path("/etc/machine-id")):
        original = path.read_bytes()
        try:
            with case.terminal([live, "setup"]) as term:
                case.assertIn(name, term.question())
                path.write_bytes(b"0123456789abcdef" * 3 + b"\n")
                term.send("y\n")
                term.finish(1)
                text = " ".join(term.transcript[term.stderr].decode().split())
                case.assertIn("installation changed during review", text)
                case.assertIn("No Server contacted.", text)
        finally:
            path.write_bytes(original)

    def blocked(expected):
        with case.terminal([live, "setup"]) as term:
            term.finish(1)
            case.assertNotIn(b"> ", term.transcript[term.stdout])
            case.assertIn(expected, " ".join(term.transcript[term.stderr].decode().split()))

    inventory["/version"] = {}
    blocked("Cannot verify Docker")
    inventory["/version"] = {"ApiVersion": "1.44"}
    agent["Config"]["Labels"] = {}
    blocked("ownership")
    agent["Config"]["Labels"] = {"io.stacksmith.managed": "true"}
    intact = journal.read_text()
    journal.write_text(start)
    blocked("sudo stacksmith work")
    journal.write_text('{"schemaVersion":999}\n')
    blocked("sudo stacksmith work")
    case.assertEqual(snapshot(), before)
    check_workload()
    if not with_portainer:
        # Restore only the synthetic journal altered by the two refusal cases.
        journal.write_text(intact)
        retire_agent(case, live, agent, inventory, journal, check_workload)
        case.assertEqual(snapshot(), before)


if __name__ == "__main__":
    require_fixture()
    launcher = runpy.run_path("/fixture/cli-release.py")
    launcher["prepare_releases"]((launcher["old"], launcher["new"]))

    class Portainer(launcher["Release"]):
        def test_portainer_through_cli_reinstall(self):
            run(self, with_portainer=True)

    result = unittest.TextTestRunner(verbosity=2).run(Portainer("test_portainer_through_cli_reinstall"))
    raise SystemExit(0 if result.wasSuccessful() else 1)
