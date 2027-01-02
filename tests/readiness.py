"""Server CLI in an empty, network-disabled disposable Linux container.

Docker, systemd, DNS and Tailscale are synthetic. The socket conflicts,
command-line parsing, private plans and pre-dispatch approval checks are real.
"""

from contextlib import contextmanager
import hashlib
from http.server import BaseHTTPRequestHandler
import json
import os
from pathlib import Path
import runpy
import shutil
import socket
from socketserver import UnixStreamServer
import subprocess
import threading
import unittest


CLI = Path("/usr/local/bin/stacksmith")
ROOT = Path("/etc/stacksmith")
STATE = Path("/var/lib/stacksmith")
HISTORY = Path("/var/lib/stacksmith-maintenance")
MOCK = Path("/run/fixture")
HOST = "admin.mydomain.test"
IP = "100.64.0.1"
PRIVATE = "fixture-private-output"
VOLUMES = ["stacksmith_traefik-certificates", "stacksmith_portainer-data"]
NETWORK = "stacksmith_management"


class Inventory(BaseHTTPRequestHandler):
    def do_GET(self):
        if self.path == "/version":
            (MOCK / "inventory-called").touch()
            data = {} if (MOCK / "inventory-unavailable").exists() else {"ApiVersion": "1.44"}
        elif self.path == "/v1.44/containers/json?all=1":
            data = []
        else:
            (MOCK / "unexpected").touch()
            self.send_error(404)
            return
        body = json.dumps(data).encode()
        self.send_response(200)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def log_message(self, *args):
        pass


class ServerFixture(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        sock = Path("/var/run/docker.sock")
        tools = [Path("/usr/bin") / name for name in ("docker", "tailscale", "systemctl")]
        if (Path(__file__).resolve() != Path("/fixture/readiness.py")
                or not Path("/.dockerenv").exists() or os.geteuid() != 0
                or set(os.listdir("/sys/class/net")) != {"lo"}
                or any(p.exists() or p.is_symlink() for p in [CLI, ROOT, STATE, HISTORY, MOCK, sock, *tools])):
            raise RuntimeError("requires the empty, network-disabled Server test container")
        shutil.copyfile("/fixture/stacksmith", CLI)
        CLI.chmod(0o755)
        Path("/etc/machine-id").write_text("a" * 32 + "\n")
        with Path("/etc/hosts").open("a") as hosts:
            print(f"{IP} {HOST}", file=hosts)
        # Only allow the expected read-only probes. Any attempted service
        # changes or unexpected commands fail the test even if the CLI fails.
        for path in tools:
            path.write_text(r"""#!/bin/sh
set -eu
cd /run/fixture
case "$0 $*" in
  "/usr/bin/systemctl show "*)
    printf 'LoadState=not-found\nActiveState=inactive\n' ;;
  "/usr/bin/tailscale status --json --peers=false") cat status ;;
  "/usr/bin/tailscale status --json") if [ -f peers ]; then cat peers; else cat status; fi ;;
  "/usr/bin/tailscale serve status --json") cat serve ;;
  "/usr/bin/docker compose version") test ! -f no-compose; echo "Docker Compose version v2.40.0" ;;
  "/usr/bin/docker ps -aq --filter label=traefik.enable") cat labels ;;
  "/usr/bin/docker volume ls --format {{.Name}}") cat volumes ;;
  "/usr/bin/docker network ls --format {{.Name}}") cat networks ;;
  "/usr/bin/docker version --format {{.Server.Version}}") echo 28.0.0 ;;
  "/usr/bin/docker info --format {{.DockerRootDir}}") echo /var/lib/docker ;;
  *) touch unexpected || echo unexpected >> unexpected-user; exit 1 ;;
esac
""")
            path.chmod(0o755)
        server = UnixStreamServer(str(sock), Inventory)
        cls.addClassCleanup(server.server_close)
        threading.Thread(target=server.serve_forever, daemon=True).start()
        cls.addClassCleanup(server.shutdown)

    def setUp(self):
        MOCK.mkdir()
        self.addCleanup(self.clean_fixture)
        (MOCK / "status").write_text(json.dumps({"BackendState": "Running", "TailscaleIPs": [IP]}))
        (MOCK / "serve").write_text("{}\n")
        (MOCK / "labels").touch()
        (MOCK / "volumes").touch()
        (MOCK / "networks").write_text("bridge\nnone\nhost\n")

    def clean_fixture(self):
        self.assertFalse((MOCK / "unexpected").exists(), "unexpected service command")
        self.assertFalse((ROOT / "core").exists() or (ROOT / "status-url").exists())
        self.assertFalse(any(Path("/etc/systemd/system").glob("stacksmith-filter.*")))
        self.assertFalse((STATE / "operations.jsonl").exists() or any((STATE / "plans").glob("*.used")))
        for path in (ROOT, STATE, HISTORY, MOCK):
            if path.is_symlink():
                path.unlink()
            elif path.exists():
                shutil.rmtree(path)

    def run_cli(self, *args, code=0):
        result = subprocess.run([CLI, *args], stdin=subprocess.DEVNULL, capture_output=True,
                                text=True, timeout=15)
        self.assertNotIn(PRIVATE, result.stdout + result.stderr)
        self.assertEqual(result.returncode, code, (result.stdout, result.stderr))
        if code != 1 or "--json" in args:
            self.assertEqual(result.stderr, "")
        if "--json" in args:
            self.assertEqual(result.stdout.count("\n"), 1)
            output = json.loads(result.stdout)
            if "request" in output and "impact" in output:
                self.assertEqual(output["schemaVersion"], 2)
                self.assertEqual(output["expires"], "0001-01-01T00:00:00Z")
            else:
                self.assertEqual(output["schemaVersion"], 1)
        return result

    def write_inputs(self):
        ROOT.mkdir(mode=0o700)
        config, token = ROOT / "bootstrap.yml", ROOT / "cloudflare-token"
        config.write_text(f"server: {HOST}\nemail: ops@mydomain.test\nadminIPs: [100.64.0.2]\n")
        token.write_text(PRIVATE * 2 + "\n")
        for path in (config, token):
            path.chmod(0o600)


@contextmanager
def listening(ip, port, *, v6only=None):
    family = socket.AF_INET if v6only is None else socket.AF_INET6
    with socket.socket(family, socket.SOCK_STREAM) as sock:
        if v6only is not None:
            sock.setsockopt(socket.IPPROTO_IPV6, socket.IPV6_V6ONLY, v6only)
        sock.bind((ip, port))
        sock.listen()
        yield
        if not sock.getsockopt(socket.SOL_SOCKET, socket.SO_ACCEPTCONN):
            raise AssertionError("listener changed")
        sock.setblocking(False)
        try:
            conn, _ = sock.accept()
        except BlockingIOError:
            return
        conn.close()
        raise AssertionError("readiness connected to a service")


class Readiness(ServerFixture):
    def test_setup_checks_before_access_and_keeps_the_selected_role(self):
        sudo = Path("/usr/bin/sudo")
        status = Path("/proc/self/status").read_text().splitlines()
        if sudo.exists() or sudo.is_symlink() or not any(line.split() == ["NoNewPrivs:", "1"] for line in status):
            raise RuntimeError("requires the isolated fixture without sudo or new privileges")
        terminal = runpy.run_path("/fixture/terminal.py")["Terminal"]
        env = {"TERM": "dumb", "PATH": "/usr/local/bin:/usr/bin:/bin"}
        uid = 65534
        sock = Path("/var/run/docker.sock")
        self.addCleanup(sock.chmod, sock.stat().st_mode & 0o777)
        sock.chmod(0o600)
        calls, unexpected = MOCK / "sudo-calls", MOCK / "unexpected-user"
        # The ordinary account cannot create files in the fixture directory.
        # Give it only these two logs, including a way to report unexpected probes.
        for log in (calls, unexpected):
            log.touch(mode=0o600)
            os.chown(log, uid, uid)
        sudo.write_text(r'''#!/usr/local/bin/python3 -IS
import json, os, sys
assert os.geteuid() == 65534 and all(os.isatty(fd) for fd in (0, 1, 2))
with open("/run/fixture/sudo-calls", "a") as log:
    print(json.dumps(sys.argv[1:]), file=log)
sys.exit(1)
''')
        self.addCleanup(sudo.unlink)
        sudo.chmod(0o755)

        def choose_server(term):
            menu = term.question()
            self.assertIn(socket.gethostname(), menu)
            self.assertRegex(menu, r"1\..*Portainer.*2\..*Agent")
            self.assertNotIn("sudo", menu)
            self.assertFalse((MOCK / "inventory-called").exists())
            term.send("1\n")

        def finish(term, code, prompts, dns):
            term.finish(code)
            stdout = term.transcript[term.stdout].decode()
            transcript = " ".join((stdout + " " + term.transcript[term.stderr].decode()).split())
            self.assertEqual(stdout.count("> "), prompts)
            self.assertEqual(transcript.count(IP), dns)
            self.assertNotRegex(transcript, r"(?i)server readiness|checks passed|\d+ clear|\bunchecked\b|checking reserved")
            self.assertNotIn(PRIVATE, transcript)
            self.assertNotIn("Cloudflare token", transcript)
            self.assertFalse(unexpected.read_bytes() or ROOT.exists() or STATE.exists())
            return transcript

        # An actual listener blocks setup before requesting any private access,
        # even when the ordinary account cannot read the Docker socket.
        with listening("127.0.0.2", 8082), terminal([CLI, "setup"], env, 80, uid=uid) as term:
            choose_server(term)
            failure = finish(term, 1, 1, 0)
            self.assertIn("127.0.0.2:8082", failure)
            self.assertNotIn("sudo", failure)
        self.assertFalse(calls.read_bytes())

        with terminal([CLI, "setup"], env, 80, uid=uid) as term:
            choose_server(term)
            failure = finish(term, 1, 1, 0)
            self.assertIn(b"sudo", term.transcript[term.stdout])
            self.assertIn("administrator", failure)
        self.assertFalse((MOCK / "inventory-called").exists())

        # The stand-in always denies access. Independently construct the fixed
        # Server task from this fixture's installed file. Never execute logged argv.
        info = CLI.stat()
        installation = dict(Digest=hashlib.sha256(CLI.read_bytes()).hexdigest(),
                            Device=info.st_dev, Inode=info.st_ino, Changed=info.st_ctime_ns)
        args = ["init", "server", "--setup", "--ascii"]
        binding = [socket.gethostname(), installation, "direct", "-", args]
        identity = hashlib.sha256(json.dumps(binding, separators=(",", ":")).encode()).hexdigest()
        protected = [str(CLI), "--local-task", "direct", identity, "-", *args]
        self.assertEqual([json.loads(line) for line in calls.read_text().splitlines()], [["--", *protected]])

        for already_root in (False, True):
            (MOCK / "inventory-called").unlink(missing_ok=True)
            with terminal([CLI, "setup"] if already_root else protected, env, 80) as term:
                if already_root:
                    choose_server(term)
                hostname = term.question()
                self.assertIn(IP, hostname)
                self.assertIn("CNAME", hostname)
                self.assertIn("hostname", hostname)
                self.assertTrue((MOCK / "inventory-called").exists())
                term.send("b\n")
                if already_root:
                    self.assertIn("Agent", term.question())
                    term.send("\n")
                # The protected task returns to its caller for a change of goal.
                text = finish(term, 0 if already_root else 72, 3 if already_root else 1, 1)
                self.assertNotIn("sudo", text)
        self.assertEqual(len(calls.read_text().splitlines()), 1)

        # On a return visit the operator already asked to find saved work.
        # Explain the local check and pass only setup to sudo. A refused
        # request must leave both private files and the service state alone.
        self.write_inputs()
        before = {path: path.stat().st_ino for path in ROOT.iterdir()}
        with terminal([CLI, "setup"], env, 44, uid=uid) as term:
            term.finish(1)
            text = " ".join(term.transcript[term.stdout].decode().split())
            for part in ("sudo", socket.gethostname(), "saved work"):
                self.assertIn(part, text)
            self.assertNotIn("> ", text)
            self.assertNotIn(PRIVATE, text)
        self.assertEqual(before, {path: path.stat().st_ino for path in ROOT.iterdir()})
        self.assertFalse(STATE.exists())
        args = ["setup", "--ascii"]
        binding = [socket.gethostname(), installation, "direct", "-", args]
        identity = hashlib.sha256(json.dumps(binding, separators=(",", ":")).encode()).hexdigest()
        check = [str(CLI), "--local-task", "direct", identity, "-", *args]
        self.assertEqual([json.loads(line) for line in calls.read_text().splitlines()],
                         [["--", *protected], ["--", *check]])

    def check(self, code=0):
        result = self.run_cli("init", "server", "--check", "--json", code=code)
        report = json.loads(result.stdout)
        self.assertEqual(report["host"], socket.gethostname())
        self.assertNotIn("id", report)
        checks = {c["id"]: c["status"] for c in report["checks"]}
        self.assertEqual(len(checks), len(report["checks"]))
        if code == 0:
            self.assertEqual(set(checks.values()), {"clear"})
            self.assertEqual(report["address"], IP)
        return checks

    def test_clean_no_inputs_or_plan(self):
        checks = self.check()
        self.assertEqual({k for k in checks if k.startswith("host.")}, {
            "host.tailscale.80", "host.tailscale.443", "host.secondary.80",
            "host.secondary.443", "host.health.8082"})
        record = runpy.run_path("/fixture/terminal.py")["record_session"]
        for flags in ((), ("--verbose",)):
            result = self.run_cli("init", "server", "--check", *flags)
            self.assertIn("No plan saved", result.stdout)
            self.assertIn("stacksmith init server --setup", result.stdout)
            self.assertNotIn("stacksmith setup", result.stdout)
            for name in [*VOLUMES, NETWORK, "127.0.0.2:8082", IP + ":443"]:
                self.assertEqual(name in result.stdout, bool(flags))
            record("init server --check, clear" + (" --verbose" if flags else ""), "pipe", 0,
                   result.stdout, result.stderr, PRIVATE)
        self.assertFalse(ROOT.exists() or STATE.exists())

    def test_all_name_and_listener_conflicts_without_containers(self):
        (MOCK / "volumes").write_text("\n".join(VOLUMES + [PRIVATE]))
        (MOCK / "networks").write_text(NETWORK + "\n")
        with listening("127.0.0.2", 8082), listening("0.0.0.0", 443), listening(IP, 80):
            checks = self.check(2)
            self.assertEqual({k for k, v in checks.items() if v == "blocked"}, {
                "docker.volume." + VOLUMES[0], "docker.volume." + VOLUMES[1],
                "docker.network." + NETWORK, "host.tailscale.80", "host.tailscale.443",
                "host.secondary.443", "host.health.8082"})
            helpers = runpy.run_path("/fixture/terminal.py")
            terminal = helpers["Terminal"]
            env = {"TERM": "dumb", "PATH": "/usr/local/bin:/usr/bin:/bin"}
            for flags in ((), ("--verbose",)):
                label = " --verbose" if flags else ""
                result = self.run_cli("init", "server", "--check", *flags, code=2)
                self.assertEqual("Docker container inventory" in result.stdout, bool(flags))
                self.assertNotIn("stacksmith setup", result.stdout)
                helpers["record_session"]("init server --check, conflicts" + label, "pipe", 2,
                                          result.stdout, result.stderr, PRIVATE)
                with terminal([CLI, "init", *flags], env, 44) as term:
                    first = term.question()
                    self.assertEqual("Type details" in first, not flags)
                    self.assertNotIn("Combined", first)
                    (MOCK / "inventory-called").unlink()
                    if flags:
                        all_findings = first
                    else:
                        term.send("details\n")
                        all_findings = term.question()
                    for text in (all_findings, " ".join(result.stdout.split())):
                        for name in [*VOLUMES, NETWORK, "127.0.0.2:8082", IP + ":443", IP + ":80",
                                     "Identify the owner", "Preserve it and confirm its owner"]:
                            self.assertEqual(text.count(name), 1, text)
                    self.assertNotIn("Combined", all_findings)
                    self.assertFalse((MOCK / "inventory-called").exists())
                    term.send("\n")
                    term.finish()
                    term.record("init, only the filter available" + label, PRIVATE)
            # Doctor remains a health check, without readiness conflicts.
            self.assertIn("init server --check", self.run_cli("doctor").stdout)
            self.assertFalse(ROOT.exists() or STATE.exists())
            refusal = self.run_cli("init", "server", "--plan", "--json", code=1)
            for name in [*VOLUMES, NETWORK, "127.0.0.2:8082"]:
                self.assertIn(name, refusal.stdout)
            self.assertFalse(any((STATE / "plans").glob("*.json")))

    def test_address_specific_and_dual_stack(self):
        with listening("127.0.0.1", 443), listening("127.0.0.1", 8082):
            self.check()
        with listening("::", 80, v6only=1):
            self.check()
        with listening("::", 80, v6only=0):
            checks = self.check(2)
            self.assertEqual(checks["host.secondary.80"], "blocked")
            self.assertEqual(checks["host.tailscale.80"], "blocked")

    def test_missing_evidence_does_not_mask_a_conflict(self):
        (MOCK / "volumes").unlink()
        (MOCK / "networks").write_text(NETWORK)
        (MOCK / "status").write_text(PRIVATE)
        with listening("127.0.0.2", 443):
            checks = self.check(2)
            for key in ["docker.volume." + name for name in VOLUMES] + [
                    "tailscale", "tailscale.serve", "host.tailscale.443", "host.tailscale.80"]:
                self.assertEqual(checks[key], "unchecked")
            self.assertEqual(checks["docker.network." + NETWORK], "blocked")
            self.assertEqual(checks["host.secondary.443"], "blocked")

    def test_serve_and_provider_labels(self):
        (MOCK / "serve").write_text("null\n")
        self.assertEqual(self.check(2)["tailscale.serve"], "unchecked")
        (MOCK / "serve").write_text('{"TCP":{"80":{},"443":{}}}')
        (MOCK / "labels").write_text(PRIVATE)
        checks = self.check(2)
        for key in ("serve.tailscale.80", "serve.tailscale.443", "docker.labels"):
            self.assertEqual(checks[key], "blocked")

    def test_incomplete_inventory_preserves_all_server_findings(self):
        self.write_inputs()
        (MOCK / "inventory-unavailable").touch()
        with listening("127.0.0.2", 8082):
            checks = self.check(2)
            self.assertEqual(checks["docker.inventory"], "unchecked")
            self.assertEqual(checks["host.health.8082"], "blocked")
            refusal = self.run_cli("init", "server", "--plan", "--json", code=1)
            self.assertIn("Docker containers and published ports unchecked", refusal.stdout)
            self.assertIn("127.0.0.2:8082 blocked", refusal.stdout)
        # Missing evidence alone still prevents saving a plan with valid inputs.
        refusal = self.run_cli("init", "server", "--plan", "--json", code=1)
        self.assertIn("Docker containers and published ports unchecked", refusal.stdout)
        self.assertFalse(any((STATE / "plans").glob("*.json")))

    def test_apply_rechecks_before_dispatch(self):
        self.write_inputs()
        before = {p: p.read_bytes() for p in ROOT.iterdir()}
        plan = json.loads(self.run_cli("init", "server", "--plan", "--json").stdout)
        with listening("127.0.0.2", 8082):
            refusal = self.run_cli("apply", "--plan", plan["id"], "--json", code=1)
            self.assertIn("before dispatch", refusal.stdout)
            self.assertIn("127.0.0.2:8082", refusal.stdout)
        self.assertEqual(before, {p: p.read_bytes() for p in ROOT.iterdir()})
        (MOCK / "volumes").write_text(VOLUMES[1])
        refusal = self.run_cli("apply", "--plan", plan["id"], "--json", code=1)
        self.assertIn(VOLUMES[1], refusal.stdout)

    def test_only_selected_policy_needs_management_port(self):
        self.write_inputs()
        config = ROOT / "bootstrap.yml"
        with listening("127.0.0.1", 9443):
            self.check()
            self.run_cli("init", "server", "--plan")
            config.write_text(config.read_text().replace("adminIPs: [100.64.0.2]", "adminAccess: loopback"))
            refusal = self.run_cli("init", "server", "--plan", "--json", code=1)
            self.assertIn("127.0.0.1:9443", refusal.stdout)
        (MOCK / "serve").write_text('{"TCP":{"9443":{"TCPForward":"127.0.0.1:9443"}}}')
        plan = json.loads(self.run_cli("init", "server", "--plan", "--json").stdout)
        self.assertIn("127.0.0.1:9443", str(plan["impact"]))

    def test_history_only_bootstrap_and_pending_recovery(self):
        self.write_inputs()
        HISTORY.mkdir(mode=0o700)
        journal = HISTORY / "agent.json"
        record = {"previous_image": "sha256:" + "a" * 64, "retired_images": []}
        journal.write_text(json.dumps(record))
        journal.chmod(0o600)
        m = json.loads(self.run_cli("status", "--json").stdout)["maintenance"]
        self.assertEqual((m["installed"], m["history"]), (False, ["agent"]))
        self.check()
        self.run_cli("init", "server", "--plan", "--json")
        self.assertEqual(journal.read_text(), json.dumps(record))
        record["pending"] = {"image": PRIVATE}
        journal.write_text(json.dumps(record))
        self.assertEqual(self.check(2)["maintenance"], "blocked")
        refusal = self.run_cli("init", "server", "--plan", "--json", code=1)
        self.assertIn("recovery", refusal.stdout)
        self.assertEqual(journal.read_text(), json.dumps(record))


if __name__ == "__main__":
    unittest.main(verbosity=2)
