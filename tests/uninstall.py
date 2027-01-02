"""Removal in readiness.py's empty, network-disabled container. No real services."""

import hashlib
import json
import os
from datetime import UTC, datetime, timedelta
from pathlib import Path
import re
import shutil
import signal
import socket
from socketserver import UnixStreamServer
import subprocess
import sys
import threading
import time
import unittest
from unittest.mock import patch

sys.path.insert(0, "/fixture")
from readiness import CLI, HISTORY, HOST, IP, MOCK, NETWORK, PRIVATE, ROOT, STATE, VOLUMES, Inventory, ServerFixture
from terminal import Terminal, record_session


JOURNAL = STATE / "operations.jsonl"
PLANS = STATE / "plans"
PURGE = ("uninstall", "all", "--purge", "--plan")
AGENT_ID = "a" * 64
ROUTER_ID = "b" * 64
SERVER_ID = "c" * 64
NETWORK_ID = "d" * 64
ASSETS = Path("/fixture/assets")
CORE = ROOT / "core"
UNITS = Path("/etc/systemd/system")
FILTER = Path("/run/stacksmith/docker.sock")
DOCKER = Path("/var/lib/docker")


def private(path, text):
    path.touch(mode=0o600)
    path.write_text(text)


def docker_inventory(handler):
    # Both the Unix-socket discovery API and the fake Docker executable
    # see the same containers, including their stopped and removed states.
    ids = (MOCK / "consumers").read_text().split()
    inspections = {f"/v1.44/containers/{i}/json": MOCK / (i + ".json") for i in ids}
    if handler.path == "/v1.44/containers/json?all=1":
        body = json.dumps([{"Id": identifier} for identifier in ids]).encode()
    elif handler.path in inspections:
        body = inspections[handler.path].read_bytes()
    else:
        return original_inventory(handler)
    handler.send_response(200)
    handler.send_header("Content-Length", str(len(body)))
    handler.end_headers()
    handler.wfile.write(body)


original_inventory = Inventory.do_GET


class Filter(Inventory):
    def do_GET(self):
        if self.path != "/_ping":
            (MOCK / "unexpected").touch()
            self.send_error(404)
            return
        self.send_response(200)
        self.send_header("API-Version", "1.44")
        self.end_headers()
        self.wfile.write(b"OK")


class InstalledHost(ServerFixture):
    def respond(self, tool, commands):
        # Extend only ServerFixture's fake binaries. Unlisted actions still
        # fail the test, including removal by name or with extra flags.
        path = Path("/usr/bin") / tool
        before = path.read_text()
        self.addCleanup(path.write_text, before)
        dispatch = 'case "$0 $*" in\n'
        self.assertIn(dispatch, before)
        cases = "".join(f'  "{path} {args}") {reply} ;;\n' for args, reply in commands.items())
        path.write_text(before.replace(dispatch, dispatch + cases))

    def setUp(self):
        super().setUp()
        (MOCK / "consumers").touch()
        (MOCK / "names").touch()
        self.respond("docker", {"ps --all --quiet --no-trunc": "cat consumers",
                                "ps --all --format {{.Names}}": "cat names"})
        self.reinstall()

    def reinstall(self):
        if not CLI.exists():
            shutil.copyfile("/fixture/stacksmith", CLI)
            CLI.chmod(0o755)

    def clean_fixture(self):
        self.assertFalse((MOCK / "unexpected").exists(), "unexpected service command")
        for path in (ROOT, STATE, HISTORY, MOCK):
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

    def removal_record(self, key, name="review"):
        directory = Path("/root/stacksmith-removal-" + key[:16])
        file = directory / (name + ".json")
        for path, mode in ((directory, 0o700), (file, 0o600)):
            info = path.lstat()
            self.assertEqual((info.st_uid, info.st_mode & 0o7777), (0, mode))
            self.assertFalse(path.is_symlink())
        body = file.read_text()
        self.assertNotIn(PRIVATE, body)
        record = json.loads(body)
        self.assertEqual(record.get("review", record)["id"], key)
        return record

    def saved_review(self, request, changes=(), preserves=(), recovery=""):
        # Match the original field order and Go's RFC3339 timestamp precision.
        def stamp(when):
            return when.strftime("%Y-%m-%dT%H:%M:%S.%f").rstrip("0").rstrip(".") + "Z"

        created = datetime.now(UTC)
        if request["action"] in ("init", "join"):
            # Completed work remains evidence after the original approval expires.
            created -= timedelta(days=1)
        plan = dict(schemaVersion=1, id="", request=request, host=socket.gethostname(),
                    created=stamp(created), expires=stamp(created + timedelta(minutes=15)), fingerprint="b" * 64,
                    impact=dict(changes=changes, preserves=preserves, restarts=[], downtime="",
                                recovery=recovery, backupRequired=False, verification=[]))
        plan["id"] = hashlib.sha256(json.dumps(plan, separators=(",", ":")).encode()).hexdigest()
        private(PLANS / (plan["id"] + ".json"), json.dumps(plan))
        return plan

    def record_outcome(self, plan, status="applied", *, previous=None, components=None):
        # Simulate the consumed marker and both receipts, never real provisioning.
        request = plan["request"]
        start = dict(schemaVersion=1, id=plan["id"], action=request["action"], host=plan["host"],
                     status="started", time=plan["created"])
        for key in ("target", "tag", "commit"):
            if key in request:
                start[key] = request[key]
        if previous:
            start["previous"] = str(previous)
        end = dict(start, status=status)
        if components:
            end["components"] = components
        private(PLANS / (plan["id"] + ".used"), json.dumps(start))
        JOURNAL.touch(mode=0o600)
        with JOURNAL.open("a") as journal:
            print(json.dumps(start), json.dumps(end), sep="\n", file=journal)
        return plan["id"]

    def setup_record(self, action, target, changes, *, preserves=(), status="applied", published=False):
        self.enterContext(patch.object(Inventory, "do_GET", docker_inventory))
        if published:
            # Use the checksum-verified v0.5.0 planner in the isolated container.
            # Keep the exact saved bytes, including the historical filter wording.
            shutil.copyfile("/fixture/stacksmith-v0.5.0", CLI)
            try:
                plan = self.command(action, target, "--plan")
            finally:
                shutil.copyfile("/fixture/stacksmith", CLI)
            self.assertEqual(plan["schemaVersion"], 1)
            self.assertIn("Install systemd socket and Docker discovery filter", plan["impact"]["changes"])
        else:
            STATE.mkdir(mode=0o700)
            PLANS.mkdir(mode=0o700)
            plan = self.saved_review(dict(action=action, target=target), changes, preserves)
        if target != "filter" and status == "applied":
            private(ROOT / "status-url", f"https://{HOST}/api/status\n")
        return self.record_outcome(plan, status)

    def cli_update(self, before, after):
        source = Path("/fixture/stacksmith-" + before)
        digest = hashlib.sha256(source.read_bytes()).hexdigest()
        previous = CLI.with_name("stacksmith.previous-" + digest)
        self.assertFalse(previous.exists() or previous.is_symlink())
        shutil.copyfile(source, previous)
        previous.chmod(0o755)
        self.addCleanup(previous.unlink, missing_ok=True)
        request = dict(action="update", target="cli", tag=after, commit="a" * 40, publishedStable=True)
        plan = self.saved_review(request, [f"Replace {before} with {after}"], recovery="Restore from " + str(previous))
        self.record_outcome(plan, previous=previous)
        return previous

    def container(self, data, *, managed=False):
        identifier, name = data["Id"], data["Name"].removeprefix("/")
        private(MOCK / (identifier + ".json"), json.dumps(data))
        for filename, value in (("consumers", identifier), ("names", name)):
            with (MOCK / filename).open("a") as stream:
                print(value, file=stream)
        self.respond("docker", {"container inspect --format {{json .}} " + identifier: f"cat {identifier}.json"})
        if managed:
            private(MOCK / (identifier + ".stopped"), json.dumps(dict(data, State=dict(Status="exited"))))
            self.respond("docker", {
                "container stop " + identifier:
                    f"mv {identifier}.stopped {identifier}.json; echo stop {name} >> actions",
                "container rm " + identifier:
                    f"test ! -e fail-removal; test ! -e {identifier}.stopped; "
                    f"sed -i '/^{identifier}$/d' consumers; sed -i '/^{name}$/d' names; echo remove {name} >> actions",
            })

    def bridge(self, name, endpoint, labels):
        network = dict(Id=NETWORK_ID, Name=name, Driver="bridge", Scope="local",
                       Labels=labels, Containers={endpoint: {}})
        (MOCK / "network.json").write_text(json.dumps(network))
        (MOCK / "empty-network.json").write_text(json.dumps(dict(network, Containers={})))
        with (MOCK / "networks").open("a") as stream:
            print(name, file=stream)
        self.respond("docker", {
            "network inspect --format {{json .}} " + name:
                f"if grep -qx {endpoint} consumers; then cat network.json; else cat empty-network.json; fi",
            "network rm " + NETWORK_ID:
                f"test ! -s consumers; sed -i '/^{name}$/d' networks; echo network >> actions",
        })

    def joined_agent(self):
        ROOT.mkdir(mode=0o700)
        private(ROOT / "bootstrap.yml", f"server: {HOST}\n")
        private(ROOT / "agent-secret", PRIVATE * 2 + "\n")
        setup_id = self.setup_record("join", HOST, [])
        mounts = [dict(Type="bind", Source=path, Destination=path, RW=True)
                  for path in ("/var/run/docker.sock", "/var/lib/docker/volumes")]
        agent = dict(Id=AGENT_ID, Name="/portainer_agent", Image="sha256:" + "c" * 64,
                     State=dict(Status="running"), Mounts=mounts,
                     Config=dict(Image="portainer/agent:2.33.3", Env=["AGENT_SECRET=" + PRIVATE * 2],
                                 Labels={"io.stacksmith.managed": "true"}),
                     HostConfig=dict(NetworkMode="stacksmith_agent"),
                     NetworkSettings=dict(Networks={"stacksmith_agent": {}},
                                          Ports={"9001/tcp": [dict(HostIp="127.0.0.1", HostPort="9001")]}))
        self.container(agent, managed=True)
        self.bridge("stacksmith_agent", AGENT_ID, {"io.stacksmith.managed": "true"})
        return setup_id

    def installed_filter(self):
        # Match the shipped units and socket activation link. Only the
        # isolated mock socket responds to the CLI's read-only Docker ping.
        manager = Path("/run/systemd/system")
        manager.mkdir(parents=True)
        self.addCleanup(manager.rmdir)
        FILTER.parent.mkdir(mode=0o700)
        self.addCleanup(FILTER.parent.rmdir)
        server = self.enterContext(UnixStreamServer(str(FILTER), Filter))
        FILTER.chmod(0o600)
        self.addCleanup(FILTER.unlink, missing_ok=True)
        threading.Thread(target=server.serve_forever, daemon=True).start()
        self.addCleanup(server.shutdown)
        trigger, service = "stacksmith-filter.socket", "stacksmith-filter.service"
        link = UNITS / "sockets.target.wants" / trigger
        link.parent.mkdir(parents=True, exist_ok=True)
        link.symlink_to(UNITS / trigger)
        self.addCleanup(link.unlink, missing_ok=True)
        for name in (trigger, service):
            path = UNITS / name
            self.assertFalse(path.exists() or path.is_symlink())
            private(path, (ASSETS / name).read_text())
            self.addCleanup(path.unlink, missing_ok=True)
            socket_unit = name == trigger
            props = dict(Id=name, Names=name, LoadState="loaded", FragmentPath=path,
                         DropInPaths="", NeedDaemonReload="no", UnitFileState="enabled" if socket_unit else "static",
                         ActiveState="active", Job="", RequiredBy="", RequisiteOf="", BoundBy="", ConsistsOf="",
                         PropagatesStopTo="", UpheldBy="", WantedBy="sockets.target" if socket_unit else "",
                         TriggeredBy="" if socket_unit else trigger, Triggers=service if socket_unit else "")
            (MOCK / name).write_text("".join(f"{key}={value}\n" for key, value in props.items()))
            stop = f"test ! -L {link}; mv {name} {name}.stopped; echo stop {name} >> actions"
            if socket_unit:
                stop += f"; unlink {FILTER}"
            self.respond("systemctl", {
                "show --no-pager --property=FragmentPath,DropInPaths,LoadState,NeedDaemonReload " + name: "cat " + name,
                "show --all --no-pager --property=" + ",".join(props) + " " + name: "cat " + name,
                "is-active --quiet " + name: "test -f " + name,
                "stop --job-mode=fail " + name: stop,
                "show --no-pager --property=ActiveState,Job --all " + name:
                    f"test -f {name}.stopped; printf 'ActiveState=inactive\\nJob=\\n'",
            })
        self.respond("systemctl", {"daemon-reload": f"test ! -e {UNITS / trigger}; test ! -e {UNITS / service}; "
                                                    "echo reload >> actions"})
        return [link, UNITS / trigger, UNITS / service, FILTER]

    def volume(self, name, target, filename):
        directory = DOCKER / "volumes" / name
        data = directory / "_data"
        data.mkdir(parents=True, mode=0o700)
        self.addCleanup(shutil.rmtree, directory, ignore_errors=True)
        private(data / filename, PRIVATE)
        metadata = dict(Name=name, CreatedAt="2026-01-01T00:01:00Z", Mountpoint=str(data),
                        Scope="local", Driver="local", Options=None,
                        Labels={"com.docker.compose.project": "stacksmith",
                                "com.docker.compose.volume": name.removeprefix("stacksmith_")})
        (MOCK / (name + ".json")).write_text(json.dumps(metadata))
        with (MOCK / "volumes").open("a") as stream:
            print(name, file=stream)
        self.respond("docker", {
            "volume inspect --format {{json .}} " + name: f"test -d {directory}; cat {name}.json",
            "volume rm " + name:
                f"mv {directory} {name}.removed; sed -i '/^{name}$/d' volumes; echo erase {name} >> actions",
        })
        return dict(Type="volume", Name=name, Source=str(data), Destination=target, RW=True)

    def installed_server(self, *, published=False):
        self.write_inputs()
        setup_id = self.setup_record("init", "server", ["Install the systemd Docker socket filter."], published=published)
        units = self.installed_filter()
        for path in (CORE, CORE / "dynamic", CORE / "certs"):
            path.mkdir(mode=0o700)
        for name in ("docker-compose.yml", "traefik.yml"):
            private(CORE / name, (ASSETS / name).read_text())
        private(CORE / "admin-password", PRIVATE)
        private(CORE / "stacksmith.svg", "<svg/>")
        key, token = "AGENT_SECRET=" + PRIVATE * 3, "CLOUDFLARE_DNS_API_TOKEN=" + PRIVATE * 2
        private(CORE / ".env", "\n".join([
            f"TRAEFIK_TAILSCALE_IP={IP}", "TRAEFIK_SECONDARY_IP=127.0.0.2", "ACME_EMAIL=ops@mydomain.test",
            f"TRAEFIK_DYNAMIC_CONFIG_DIR={CORE}/dynamic", f"TRAEFIK_CERTS_DIR={CORE}/certs", token, key,
            f"PORTAINER_HOSTNAME={HOST}", f"PORTAINER_ADMIN_AUTHORITY={HOST}",
            "PORTAINER_ADMIN_ENTRYPOINT=websecure-tailscale", "PORTAINER_ADMIN_RANGES=100.64.0.2",
            f"PORTAINER_STATUS_RANGES={IP},100.64.0.2", "",
        ]))
        for path in (DOCKER, DOCKER / "volumes"):
            path.mkdir(mode=0o700)
            self.addCleanup(path.rmdir)
        certs = self.volume(VOLUMES[0], "/letsencrypt", "acme.json")
        data = self.volume(VOLUMES[1], "/data", "portainer.db")

        def bind(source, destination, writable=False):
            return dict(Type="bind", Source=str(source), Destination=destination, RW=writable)

        def compose(identifier, name, image, network, setting, mounts):
            config = hashlib.sha256(name.encode()).hexdigest()
            labels = {"io.stacksmith.managed": "true", "traefik.enable": "true",
                      "com.docker.compose.project": "stacksmith", "com.docker.compose.service": name,
                      "com.docker.compose.config-hash": config, "com.docker.compose.project.working_dir": str(CORE),
                      "com.docker.compose.project.config_files": f"{CORE}/docker-compose.yml,{CORE}/traefik.yml"}
            self.container(dict(Id=identifier, Name="/stacksmith_" + name, Image="sha256:" + identifier,
                                State=dict(Status="running"), Mounts=mounts,
                                Config=dict(Image=image, Env=[setting], Labels=labels),
                                HostConfig=dict(NetworkMode=network), NetworkSettings=dict(Networks={network: {}})),
                           managed=True)
            args = (f"compose --project-directory {CORE} --env-file {CORE}/.env -p stacksmith "
                    f"-f {CORE}/docker-compose.yml -f {CORE}/traefik.yml config --hash {name}")
            self.respond("docker", {args: f"echo {name} {config}"})

        compose(ROUTER_ID, "traefik", "traefik:latest", "host", token, [
            certs, bind(FILTER.parent, str(FILTER.parent)), bind(CORE / "dynamic", "/dynamic"),
            bind(CORE / "certs", "/certs")])
        compose(SERVER_ID, "portainer", "portainer/portainer-ce:latest", NETWORK, key, [
            data, bind("/var/run/docker.sock", "/var/run/docker.sock", True),
            bind(CORE / "admin-password", "/run/secrets/bootstrap"),
            bind(CORE / "stacksmith.svg", "/public/stacksmith.svg")])
        self.bridge(NETWORK, SERVER_ID, {"com.docker.compose.project": "stacksmith",
                                         "com.docker.compose.network": "management-web"})
        return setup_id, units, data


class Uninstall(InstalledHost):
    def check_blocked_filter(self, units, reason, lookup):
        originals = {p: p.read_bytes() for p in PLANS.glob("*")}
        journal = JOURNAL.read_bytes() if JOURNAL.exists() else None
        for args in (("uninstall", "all", "--plan"), PURGE):
            error = self.command(*args, code=1)["error"]
            self.assertEqual(error["code"], "operation.failed")
            self.assertIn(reason, error["message"])
            self.assertNotIn(lookup, error["message"])
            for flags in ((), ("--verbose",)):
                result = self.run_cli(*args, *flags, code=1)
                self.assertEqual(result.stdout, "")
                self.assertIn("This request removed nothing.", result.stderr)
                self.assertIn("sudo stacksmith work " + lookup, result.stderr.splitlines())
                self.assertNotIn("apply --plan", result.stderr)
                task = " ".join((*args, *flags)) + ", filter blocked, " + reason
                record_session(task, "pipe", result.returncode, result.stdout, result.stderr, PRIVATE)
        self.assertTrue(CLI.exists() and all(p.exists() for p in units))
        self.assertFalse((MOCK / "actions").exists())
        self.assertEqual({p: p.read_bytes() for p in PLANS.glob("*")}, originals)
        self.assertEqual(JOURNAL.read_bytes() if JOURNAL.exists() else None, journal)

    def test_failed_setup_is_not_proof_of_filter_installation(self):
        self.write_inputs()
        identifier = self.setup_record("init", "server", ["Install the systemd Docker socket filter."], status="failed")
        self.check_blocked_filter(self.installed_filter(), "but failed", identifier)
        self.assertFalse((ROOT / "status-url").exists())
        self.assertEqual(self.command("work", identifier)["items"][0]["status"], "failed")

    def test_reused_filter_is_not_a_new_installation(self):
        identifier = self.setup_record("init", "filter", [], preserves=["Existing Stacksmith filter units"])
        self.check_blocked_filter(self.installed_filter(), "reused", identifier)
        env = {"PATH": "/usr/local/bin:/usr/bin:/bin", "TERM": "dumb", "LANG": "C.UTF-8"}
        for width in (20, 44, 80):
            for flags in ([], ["--verbose"]):
                with Terminal([CLI, "uninstall", "all", *flags], env, width) as terminal:
                    terminal.finish(1)
                    error = terminal.transcript[terminal.stderr].decode()
                    self.assertIn("reused", error)
                    self.assertIn("sudo stacksmith work " + identifier, error.splitlines())
                    self.assertNotIn(PRIVATE, error)
                    self.assertNotIn("apply --plan", error)
                    terminal.record("uninstall all, reused filter" + (" --verbose" if flags else ""), PRIVATE)
        self.assertFalse((MOCK / "actions").exists())

    def test_no_installation_record_and_incomplete_filter(self):
        units = self.installed_filter()
        self.check_blocked_filter(units, "No completed setup record", "--verbose")
        service = UNITS / "stacksmith-filter.service"
        service.unlink()
        units.remove(service)
        self.check_blocked_filter(units, "Cannot verify the Docker socket filter", "--verbose")
        self.assertFalse(service.exists())

    def test_erase_earlier_server_after_cli_and_service_upgrades(self):
        setup_id, units, _ = self.installed_server(published=True)
        first = self.cli_update("v0.5.0", "v0.6.0")
        self.record_outcome(self.saved_review(dict(action="upgrade")), components=[
            dict(component="portainer", status="current"), dict(component="traefik", status="changed")])
        HISTORY.mkdir(mode=0o700)
        private(HISTORY / "one-time", "Stacksmith one-time service upgrades v1\n")
        private(HISTORY / "lock", "")
        private(HISTORY / "traefik.json", json.dumps(dict(previous_image="sha256:" + "e" * 64, retired_images=[])))
        second = self.cli_update("v0.6.0", "v0.7.0")
        self.assertEqual(self.command("work", setup_id)["items"][0]["status"], "applied")
        ordinary = self.command("uninstall", "all", "--plan")
        self.assertIn("Retire the Traefik discovery filter service and socket.", ordinary["impact"]["changes"])
        for name in VOLUMES:
            self.assertIn("Docker volume " + name, ordinary["impact"]["preserves"])
        review = self.command(*PURGE)
        for path in (first, second, HISTORY / "traefik.json"):
            self.assertIn(str(path), review["impact"]["changes"])
        saved = self.command("work", review["id"])["items"][0]
        self.assertEqual((saved["id"], saved["status"], saved["impact"]),
                         (review["id"], "unused", review["impact"]))
        # Return after saving the review off-host. Recheck that exact ID
        # and decline erasure before making a separate explicit decision.
        env = {"PATH": "/usr/local/bin:/usr/bin:/bin", "TERM": "dumb", "LANG": "C.UTF-8"}
        for flags in ((), ("--verbose",)):
            with Terminal([CLI, "resume", *flags], env, 44) as terminal:
                choices = terminal.question()
                self.assertNotIn(review["id"], choices)
                self.assertNotIn(ordinary["id"], choices)
                terminal.send("view 1\n")
                self.assertIn(review["id"], terminal.question())
                terminal.send("1\n")
                decision = terminal.question()
                self.assertIn("erase " + review["host"], decision)
                self.assertNotIn(PRIVATE, decision)
                terminal.send("\n")
                terminal.finish()
                terminal.record("resume, decline erasure" + (" --verbose" if flags else ""), PRIVATE)
            self.assertFalse((MOCK / "actions").exists() or (PLANS / (review["id"] + ".used")).exists())
        result = self.command("apply", "--plan", review["id"], "--erase", review["host"])
        self.assertEqual(result["retirement"]["setupId"], setup_id)
        self.assertEqual([v["name"] for v in result["retirement"]["volumes"]], VOLUMES)
        self.assertEqual((MOCK / "volumes").read_text(), "")
        self.assertFalse(any(p.exists() or p.is_symlink() for p in
                             [CLI, first, second, JOURNAL, HISTORY, CORE, ROOT / "cloudflare-token", *units]))
        self.assertFalse(list(PLANS.iterdir()))
        self.reinstall()
        self.assertTrue(self.command("uninstall")["localChecksPassed"])
        self.assertEqual(self.command("work")["items"], [])

    def test_retire_server_and_filter_before_separate_volume_erasure(self):
        setup_id, units, data = self.installed_server()
        actions = MOCK / "actions"
        files = [p for root in (ROOT, DOCKER) for p in root.rglob("*") if p.is_file()]
        originals = {p: (p.stat().st_ino, p.read_bytes()) for p in files}
        self.assertTrue(self.command("uninstall", code=2)["blockers"])
        review = self.command("uninstall", "services", "--plan")
        for name in VOLUMES:
            self.assertIn("Docker volume " + name, review["impact"]["preserves"])
        self.assertFalse(actions.exists())
        # A hidden vendor unit would take effect after removing the
        # reviewed one. Refuse both preview and recheck before any stops.
        vendor = Path("/usr/lib/systemd/system/stacksmith-filter.service")
        vendor.parent.mkdir(parents=True, exist_ok=True)
        self.assertFalse(vendor.exists() or vendor.is_symlink())
        self.addCleanup(vendor.unlink, missing_ok=True)
        vendor.write_text("[Service]\nExecStart=/usr/bin/true\n")
        refusal = self.command("uninstall", "services", "--plan", code=1)
        self.assertIn(str(vendor.parent), refusal["error"]["message"])
        self.command("apply", "--plan", review["id"], code=1)
        self.assertFalse(actions.exists() or (PLANS / (review["id"] + ".used")).exists())
        self.assertTrue(all(p.exists() for p in units) and vendor.exists())
        vendor.unlink()
        # A managed label alone cannot authorize removing a container
        # started from somebody else's Compose project.
        portainer = MOCK / (SERVER_ID + ".json")
        raw = portainer.read_bytes()
        changed = json.loads(raw)
        changed["Config"]["Labels"]["com.docker.compose.project.config_files"] = "/other/compose.yml"
        portainer.write_text(json.dumps(changed))
        self.command("uninstall", "services", "--plan", code=1)
        self.command("apply", "--plan", review["id"], code=1)
        self.assertFalse(actions.exists() or (PLANS / (review["id"] + ".used")).exists())
        self.assertTrue(all(p.exists() for p in units))
        portainer.write_bytes(raw)
        result = self.command("apply", "--plan", review["id"])["retirement"]
        self.assertEqual((result["role"], result["setupId"]), ("server", setup_id))
        self.assertEqual([v["name"] for v in result["volumes"]], VOLUMES)
        retired = ["stop stacksmith_traefik", "remove stacksmith_traefik", "stop stacksmith_portainer",
                   "remove stacksmith_portainer", "network", "stop stacksmith-filter.socket",
                   "stop stacksmith-filter.service", "reload"]
        self.assertEqual(actions.read_text().splitlines(), retired)
        self.assertFalse(any(p.exists() or p.is_symlink() for p in units))
        self.assertEqual((MOCK / "consumers").read_text(), "")
        self.assertNotIn(NETWORK, (MOCK / "networks").read_text().split())
        self.assertTrue(CLI.exists() and JOURNAL.exists())
        self.assertEqual({p: (p.stat().st_ino, p.read_bytes()) for p in files}, originals)

        purge = self.command(*PURGE)
        for name in VOLUMES:
            self.assertIn(name, " ".join(purge["impact"]["changes"]))
        erase = ("apply", "--plan", purge["id"], "--erase", purge["host"])
        self.command("apply", "--plan", purge["id"], code=1)
        # Even a stopped, read-only consumer can need the database again.
        self.container(dict(Id="e" * 64, Name="/other", Image="sha256:" + "f" * 64, State=dict(Status="exited"),
                            Config=dict(Image="other:latest"), HostConfig={}, NetworkSettings=dict(Networks={}),
                            Mounts=[dict(data, RW=False)]))
        self.command(*PURGE, code=1)
        self.command(*erase, code=1)
        self.assertEqual(actions.read_text().splitlines(), retired)
        for path in ("consumers", "names"):
            (MOCK / path).write_text("")
        # The retained volume name has been reused since the review.
        volume = MOCK / (data["Name"] + ".json")
        raw = volume.read_bytes()
        volume.write_text(json.dumps(dict(json.loads(raw), CreatedAt="2026-05-01T00:00:00Z")))
        self.command(*PURGE, code=1)
        self.command(*erase, code=1)
        self.assertFalse((PLANS / (purge["id"] + ".used")).exists())
        self.assertEqual(actions.read_text().splitlines(), retired)
        self.assertEqual({p: (p.stat().st_ino, p.read_bytes()) for p in files}, originals)
        volume.write_bytes(raw)
        self.assertEqual(self.command(*erase)["status"], "applied")
        self.assertEqual(actions.read_text().splitlines(), retired + ["erase " + name for name in VOLUMES])
        self.assertEqual((MOCK / "volumes").read_text(), "")
        self.assertFalse(CLI.exists() or JOURNAL.exists() or any(p.exists() for p in files))

    def test_cli_caller_after_retirement_keeps_proof_for_a_fresh_review(self):
        _, units, data = self.installed_server()
        job = Path("/etc/cron.d/fixture-late")
        job.parent.mkdir(exist_ok=True)
        self.assertFalse(job.exists() or job.is_symlink())
        self.addCleanup(job.unlink, missing_ok=True)
        # A new caller appears after preflight, during filter retirement.
        self.respond("systemctl", {
            "daemon-reload": f"echo '@daily root /usr/local/bin/stacksmith doctor' > {job}; echo reload >> actions",
        })
        review = self.command("uninstall", "all", "--plan")
        args = ("apply", "--plan", review["id"])
        failure = self.command(*args, code=1)["error"]
        self.assertEqual(failure["stoppedBefore"], "unlink")
        self.assertIn("cron", failure["message"])
        self.assertFalse(any(p.exists() or p.is_symlink() for p in units))
        entry = self.command("work", review["id"])["items"][0]
        self.assertEqual((entry["status"], entry["stoppedBefore"]), ("failed", "unlink"))
        self.assertIn("retired the reviewed services", entry["explanation"])
        actions = (MOCK / "actions").read_bytes()
        self.command(*PURGE, code=1)
        job.unlink()
        self.command(*args, code=1)
        self.command("uninstall", "cli", "--plan")
        volume = MOCK / (data["Name"] + ".json")
        original = volume.read_bytes()
        volume.write_text(json.dumps(dict(json.loads(original), CreatedAt="2026-05-01T00:00:00Z")))
        self.command(*PURGE, code=1)
        volume.write_bytes(original)
        fresh = self.command(*PURGE)
        for name in VOLUMES:
            self.assertIn(name, " ".join(fresh["impact"]["changes"]))
        self.command("apply", "--plan", fresh["id"], code=1)
        self.assertEqual((MOCK / "actions").read_bytes(), actions)
        self.assertEqual((Path(data["Source"]) / "portainer.db").read_text(), PRIVATE)
        self.assertTrue(CLI.exists() and JOURNAL.exists() and (CORE / ".env").exists())

    def test_late_caller_after_erasure_preserves_confirmed_losses(self):
        self.check_late_caller_after_erasure()

    def test_verbose_late_caller_after_erasure_preserves_confirmed_losses(self):
        self.check_late_caller_after_erasure("--verbose")

    def check_late_caller_after_erasure(self, *flags):
        self.installed_server()
        job = Path("/etc/cron.d/fixture-purge")
        job.parent.mkdir(exist_ok=True)
        self.assertFalse(job.exists() or job.is_symlink())
        self.addCleanup(job.unlink, missing_ok=True)
        self.respond("systemctl", {
            "daemon-reload": f"echo '@daily root /usr/local/bin/stacksmith doctor' > {job}; echo reload >> actions",
        })
        review = self.command(*PURGE)
        args = ("apply", "--plan", review["id"], "--erase", review["host"])
        failure = self.run_cli(*args, *flags, code=1)
        self.assertFalse(failure.stdout)
        receipt = self.removal_record(review["id"], "receipt")
        self.assertEqual(receipt["status"], "failed")
        for text in (receipt["detail"], " ".join(failure.stderr.split())):
            for fact in ("Erased the reviewed volumes and private files", "CLI removal was not attempted",
                         "cron", "Stopped before clearing local history"):
                self.assertIn(fact, text)
            self.assertNotIn("data retained", text)
        self.assertEqual((MOCK / "volumes").read_text(), "")
        self.assertFalse((CORE / ".env").exists())
        self.assertTrue(CLI.exists() and JOURNAL.exists())
        self.assertEqual(json.loads(JOURNAL.read_text().splitlines()[-1])["status"], "failed")
        task = "purge stopped before CLI removal after data loss" + (" --verbose" if flags else "")
        record_session(task, "pipe", failure.returncode, failure.stdout, failure.stderr, PRIVATE)
        actions = (MOCK / "actions").read_bytes()
        self.command(*args, code=1)
        self.assertEqual((MOCK / "actions").read_bytes(), actions)

    def test_unconfirmed_second_volume_erasure_preserves_settings_and_evidence(self):
        self.check_unconfirmed_second_volume()

    def test_verbose_unconfirmed_second_volume_erasure_preserves_settings_and_evidence(self):
        self.check_unconfirmed_second_volume("--verbose")

    def check_unconfirmed_second_volume(self, *flags):
        _, _, data = self.installed_server()
        review = self.command(*PURGE)
        # Simulate a successful Docker exit with the volume still listed.
        self.respond("docker", {"volume rm " + data["Name"]: "echo unconfirmed >> actions"})
        args = ("apply", "--plan", review["id"], "--erase", review["host"])
        failure = self.run_cli(*args, *flags, code=1)
        self.assertFalse(failure.stdout)
        self.assertIn("Confirmed erasure of " + VOLUMES[0], " ".join(failure.stderr.split()))
        self.assertIn("Could not confirm erasure of " + data["Name"], " ".join(failure.stderr.split()))
        self.assertEqual(failure.stderr.count(data["Name"]), 1)
        self.assertNotIn("stacksmith work ", failure.stderr)
        self.assertIn("/root/stacksmith-removal-" + review["id"][:16], failure.stderr)
        partial = self.removal_record(review["id"], "receipt")
        self.assertEqual(partial["status"], "failed")
        self.assertIn("Confirmed erasure of " + VOLUMES[0], partial["detail"])
        task = "purge, partial erasure" + (" --verbose" if flags else "")
        record_session(task, "pipe", failure.returncode, failure.stdout, failure.stderr, PRIVATE)
        actions = (MOCK / "actions").read_text().splitlines()
        self.assertEqual(actions[-2:], ["erase " + VOLUMES[0], "unconfirmed"])
        self.assertEqual((MOCK / "volumes").read_text().split(), [data["Name"]])
        self.assertEqual((Path(data["Source"]) / "portainer.db").read_text(), PRIVATE)
        self.assertTrue(CLI.exists() and JOURNAL.exists() and (CORE / ".env").exists())
        entry = self.command("work", review["id"])["items"][0]
        self.assertEqual((entry["status"], entry["marker"]), ("failed", "present"))
        self.command(*args, code=1)
        self.assertEqual((MOCK / "actions").read_text().splitlines(), actions)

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
        actions = ["stop portainer_agent", "remove portainer_agent", "network"]
        self.assertEqual((MOCK / "actions").read_text().splitlines(), actions)
        self.assertTrue(CLI.exists())
        for path, before in originals.items():
            self.assertEqual((path.stat().st_ino, path.read_bytes()), before)
        env = {"PATH": "/usr/local/bin:/usr/bin:/bin", "TERM": "dumb"}
        for flags in ((), ("--verbose",)):
            with Terminal([CLI, "setup", *flags], env, 44) as terminal:
                terminal.finish()
                result = " ".join(terminal.transcript[terminal.stdout].decode().split())
                self.assertIn("intentional service retirement", result)
                self.assertNotIn(PRIVATE, result)
                terminal.record("setup, after Agent retirement" + (" --verbose" if flags else ""), PRIVATE)
        review = self.command(*PURGE)
        self.assertIn(str(ROOT / "agent-secret"), review["impact"]["changes"])
        result = self.command("apply", "--plan", review["id"], "--erase", review["host"])
        self.assertEqual(result["status"], "applied")
        self.assertFalse(CLI.exists() or JOURNAL.exists() or any(p.exists() for p in originals))
        self.assertFalse(list(PLANS.iterdir()))
        self.assertEqual((MOCK / "actions").read_text().splitlines(), actions)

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
        self.assertEqual((MOCK / "actions").read_text().splitlines(), ["stop portainer_agent"])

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

    def test_picker_distinguishes_filter_dependency_from_shared_blocker(self):
        self.installed_server()
        env = {"PATH": "/usr/local/bin:/usr/bin:/bin", "TERM": "dumb"}
        rollout = STATE / "rollout.json"
        units = ("stacksmith-filter.socket", "stacksmith-filter.service")
        handoff = "Hand off its consumers and retire the unit separately"
        filter_socket = "filter socket present. Hand off Traefik discovery before CLI removal"

        def check_handoffs(output, blocked):
            text = " ".join(output.split())
            self.assertEqual(text.count(filter_socket), 1)
            self.assertEqual(text.count("Retire each unit separately."), 1)
            self.assertNotIn(handoff, text)
            for unit in units:
                self.assertEqual(output.splitlines().count(unit), 1)
            self.assertEqual("sudo stacksmith rollout status" in output.splitlines(), blocked)
            self.assertNotIn("apply --plan", text)
            self.assertNotIn("--erase", text)

        # The filter needs the executable, but retiring it with its owner
        # is a valid option. An unreadable rollout blocks both scopes.
        for blocked in (False, True):
            if blocked:
                private(rollout, "{")
            checks = self.command("work", "removal", code=2)
            self.assertNotIn("servicesBlocked", checks)
            self.assertIn(filter_socket, checks["blockers"])
            for unit in units:
                self.assertIn(f"{unit} present. {handoff}", checks["blockers"])
            before = set(PLANS.iterdir())
            for flags in ([], ["--verbose"]):
                suffix = " verbose" if flags else ""
                for width in (20, 44, 80):
                    with Terminal([CLI, "uninstall", *flags], env, width) as term:
                        if blocked:
                            term.finish(1)
                            self.assertEqual(term.transcript[term.stdout], b"")
                        else:
                            view = term.question()
                            self.assertNotIn("Remove just the command", view)
                            self.assertIn("Keep the CLI", view)
                            term.send("\n")
                            term.finish()
                        output = term.transcript[term.stderr if blocked else term.stdout].decode()
                        check_handoffs(output, blocked)
                        if not blocked and width >= 44:
                            self.assertIn("CLI-only removal is blocked", term.last_rows(output, width))
                        self.assertEqual(output.splitlines().count("stacksmith uninstall all --purge --plan"),
                                         0 if blocked else 1)
                        term.record(("shared removal blocker" if blocked else "service removal available")
                                    + suffix, PRIVATE)
                    with Terminal([CLI, "uninstall", "cli", *flags], env, width) as term:
                        term.finish(1)
                        self.assertEqual(term.transcript[term.stdout], b"")
                        output = term.transcript[term.stderr].decode()
                        check_handoffs(output, blocked)
                        self.assertNotIn("--purge", output)
                        self.assertEqual(output.splitlines().count("sudo stacksmith work removal"), 0 if blocked else 1)
                        term.record(("CLI blocked by rollout and filter" if blocked else "CLI blocked by filter units")
                                    + suffix, PRIVATE)
            self.assertEqual(set(PLANS.iterdir()), before)
            for scope in ("cli", "services", "all"):
                self.command("uninstall", scope, "--plan", code=1 if blocked or scope == "cli" else 0)
        self.assertFalse((MOCK / "actions").exists())

    def test_picker_respects_each_scheduled_caller(self):
        self.joined_agent()
        env = {"PATH": "/usr/local/bin:/usr/bin:/bin", "TERM": "dumb"}
        jobs = [Path("/etc", folder, "fixture-choices") for folder in ("cron.d", "cron.daily")]
        for job in jobs:
            job.parent.mkdir(exist_ok=True)
            self.assertFalse(job.exists())
            self.addCleanup(job.unlink, missing_ok=True)
        cli = "/usr/local/bin/stacksmith status"
        services = "docker inspect portainer_agent"
        for caller, allowed in ((cli, "services"), (services, "cli"), (cli + " && " + services, "")):
            for job in jobs:
                job.write_text("@daily root " + caller + " # " + PRIVATE + "\n")
            # Scripts get the same CLI-only report, without picker state.
            check = self.command("work", "removal", code=0 if allowed == "cli" else 2)
            self.assertEqual(check["localChecksPassed"], allowed == "cli")
            self.assertEqual(sum("local cron job" in s for s in check["blockers"]), 0 if allowed == "cli" else 2)
            self.assertTrue({"allBlocked", "servicesBlocked", "serviceJobs"}.isdisjoint(check))
            before = set(PLANS.iterdir())
            for flags in ([], ["--verbose"]):
                if not allowed:
                    for args in (("work", "removal"), ("uninstall", "cli", "--plan"),
                                 ("uninstall", "services", "--plan"), ("uninstall", "all", "--plan")):
                        code = 2 if args[0] == "work" else 1
                        run = self.run_cli(*args, *flags, code=code)
                        text = run.stdout + run.stderr
                        self.assertEqual(text.count("A local cron job references Stacksmith"), 1)
                        self.assertEqual("sudo stacksmith work removal" in text, "cli" in args)
                        self.assertNotRegex(text, "apply --plan|docker inspect|fixture-choices")
                        task = "multiple scheduled callers, " + " ".join((*args, *flags))
                        record_session(task, "pipe", code, run.stdout, run.stderr, PRIVATE)
                for width in (20, 44, 80):
                    with Terminal([CLI, "uninstall", *flags], env, width) as term:
                        if allowed:
                            display = term.question()
                            self.assertIn("Type " + allowed + " to review.", display)
                            self.assertNotIn("What do you want", display)
                            self.assertIn(socket.gethostname(), display)
                            self.assertEqual("Remove just the command" in display, allowed == "cli")
                            self.assertEqual("Keep the CLI." in display, allowed == "services")
                            term.send("all\n")
                            term.question()
                            term.send("\n")
                        term.finish(0 if allowed else 1)
                        text = " ".join((term.transcript[term.stdout] + term.transcript[term.stderr]).decode().split())
                        self.assertEqual(text.count("A local cron job references Stacksmith"), 1)
                        self.assertNotRegex(text, r"--purge|Remove those services|apply --plan|docker inspect")
                        if not allowed:
                            self.assertNotIn("> ", text)
                        term.record("scheduled caller, removal choices " + (allowed or "none")
                                    + (" verbose" if flags else ""), PRIVATE)
            self.assertEqual(set(PLANS.iterdir()), before)
            for scope in ("cli", "services", "all"):
                self.command("uninstall", scope, "--plan", code=0 if scope == allowed else 1)
            self.command(*PURGE, code=1)
            if allowed:
                self.choose_and_defer(allowed)
        self.assertFalse((MOCK / "actions").exists())

    def test_choose_all_keeps_the_erasure_decision_separate(self):
        self.joined_agent()
        self.choose_and_defer("all")

    def choose_and_defer(self, scope):
        env = {"PATH": "/usr/local/bin:/usr/bin:/bin", "TERM": "dumb"}
        word = "remove" if scope == "cli" else "remove " + scope
        journal = JOURNAL.read_bytes()
        for flags in ([], ["--verbose"]):
            before = set(PLANS.iterdir())
            with Terminal([CLI, "uninstall", *flags], env, 44) as term:
                choices = term.question()
                self.assertEqual("--purge" in choices, scope == "all")
                term.send(scope + "\n")
                review = term.question()
                self.assertIn(f"Type {word} to continue.", review)
                self.assertNotIn("--purge", review)
                term.send("\n")
                term.finish()
                progress = " ".join(term.transcript[term.stderr].decode().split())
                self.assertNotRegex(progress, "Checking outstanding work|Checking the installed CLI|Checking what depends")
                term.record(f"uninstall, select {scope} and defer" + (" --verbose" if flags else ""), PRIVATE)
            path, = set(PLANS.iterdir()) - before
            request = json.loads(path.read_bytes())["request"]
            self.assertEqual((request["action"], request["target"]), ("uninstall", scope))
            self.assertEqual(JOURNAL.read_bytes(), journal)
            self.assertTrue(CLI.exists())
            self.assertFalse((MOCK / "actions").exists())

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

    def test_retire_agent_then_cli(self):
        self.check_retained_settings(("services", "cli"))

    def test_verbose_retire_agent_then_cli(self):
        self.check_retained_settings(("services", "cli"), "--verbose")

    def test_retire_agent_and_cli_together(self):
        self.check_retained_settings(("all",))

    def test_verbose_retire_agent_and_cli_together(self):
        self.check_retained_settings(("all",), "--verbose")

    def check_retained_settings(self, scopes, *flags):
        self.joined_agent()
        originals = {p: (p.stat().st_ino, p.read_bytes()) for p in ROOT.iterdir()}
        env = {"PATH": "/usr/local/bin:/usr/bin:/bin", "TERM": "dumb"}
        decisions = {
            "services": ("remove services", "Removed the reviewed services. The CLI remains."),
            "cli": ("remove", "Removed the CLI only."),
            "all": ("remove all", "Removed the reviewed services and CLI."),
        }
        ids = []
        for scope in scopes:
            word, result = decisions[scope]
            before = JOURNAL.read_bytes()
            with Terminal([CLI, "uninstall", scope, *flags], env, 44) as term:
                review = term.question()
                self.assertIn(f"Type {word} to continue.", review)
                self.assertIn("settings, credentials, volumes and history", review.lower())
                if scope != "cli":
                    self.assertIn("Portainer Agent", review)
                    self.assertFalse((MOCK / "actions").exists())
                self.assertTrue(CLI.exists())
                self.assertEqual(JOURNAL.read_bytes(), before)
                term.send(word + "\n")
                term.finish()
                term.record(f"uninstall {scope}, retain Agent settings" + (" --verbose" if flags else ""), PRIVATE)
                text = " ".join(term.transcript[term.stdout].decode().split())
                self.assertIn(result, text)
                self.assertEqual("Removal ID" in text, bool(flags))
            self.assertEqual(CLI.exists(), scope == "services")
            self.assertEqual((MOCK / "actions").read_text().splitlines(),
                             ["stop portainer_agent", "remove portainer_agent", "network"])
            for path, original in originals.items():
                self.assertTrue((path.stat().st_ino, path.read_bytes()) == original, path)
            after = JOURNAL.read_bytes()
            self.assertTrue(after.startswith(before))
            started, receipt = map(json.loads, after[len(before):].splitlines())
            self.assertEqual((started["status"], receipt["status"]), ("started", "applied"))
            self.assertEqual((receipt["id"], receipt["target"]), (started["id"], scope))
            self.assertEqual(receipt["id"] in text, bool(flags))
            ids.append(receipt["id"])
        self.reinstall()
        for key in ids:
            self.assertEqual(self.command("work", key)["items"][0]["status"], "applied")

    def check_purge_conversation(self, width, color=False, verbose=False, pipe=False):
        # Each test starts with a fresh Server. Comparing modes must never
        # reuse an erasure approval or inspect an already removed installation.
        setup_id, units, _ = self.installed_server()
        env = {"PATH": "/usr/local/bin:/usr/bin:/bin", "TERM": "xterm-256color", "LANG": "C.UTF-8"}
        if not color:
            env["NO_COLOR"] = ""
        flags = ["--verbose"] if verbose else []
        suffix = " verbose" if verbose else ""

        def run(*args):
            task = "purge " + ("preview" if args == PURGE else "apply")
            if pipe:
                response = self.run_cli(*args, *flags)
                self.assertFalse(response.stderr)
                record_session(task + suffix, "pipe", response.returncode, response.stdout, response.stderr, PRIVATE)
                return response.stdout, ""
            with Terminal([CLI, *args, *flags], env, width) as terminal:
                terminal.finish()
                out, err = (s.decode().replace("\r", "") for s in terminal.transcript.values())
                self.assertEqual("\x1b[" in out, color)
                self.assertNotIn("> ", out)
                self.assertNotIn(PRIVATE, out + err)
                terminal.record(task + (" color" if color else " plain") + suffix, PRIVATE)
                return tuple(re.sub(r"\x1b\[[0-9;]*m", "", s) for s in (out, err))

        before, _ = run(*PURGE)
        self.assertFalse((MOCK / "actions").exists())
        for title in ("Stops and removes", "Permanent loss", "Keeps", "Hand off first", "Save first", "Warning:"):
            self.assertIn("\n\n" + title, before)
        compact = " ".join(before.split())
        self.assertEqual(compact.count("Preview only."), 1)
        self.assertIn("Erasure is permanent.", compact)
        self.assertNotIn("Checked local dependencies and saved work.", compact)
        self.assertEqual(compact.count("credentials"), 1)
        for visible in ("Portainer Server", "Traefik routing", "accounts, settings and database",
                        "certificates and private keys", "local work history", "independent backups",
                        "password separately", "off-host", "receipt.json in the same folder", "without another question"):
            self.assertIn(visible, compact)
        for noise in ("SHA-256", "Single-use", "Restarts", str(CORE / ".env"), str(ROOT / "cloudflare-token"),
                      "stacksmith resume", setup_id):
            self.assertNotIn(noise, before)
        command = before.splitlines()[-1]
        self.assertRegex(command, r"^sudo stacksmith apply --plan [a-f0-9]{64} --erase " + re.escape(socket.gethostname()) + "$")
        key = command.split()[4]
        self.assertEqual(before.count(key), 1)
        self.assertEqual(before.count("apply --plan"), 1)
        self.assertIn("without another question.", " ".join(before.split("Warning:")[-1].split()))
        directory = Path("/root/stacksmith-removal-" + key[:16])
        self.assertIn(str(directory / "review.json"), before.splitlines())
        inventory = self.removal_record(key)
        self.assertEqual(inventory["review"], json.loads((PLANS / (key + ".json")).read_bytes()))
        self.assertEqual(inventory["resources"]["setupId"], setup_id)
        self.assertEqual(set(inventory["dockerIds"].values()), {SERVER_ID, ROUTER_ID, NETWORK_ID})
        self.assertEqual({r["name"] for r in inventory["resources"]["volumes"]}, set(VOLUMES))
        for path in (ROOT / "cloudflare-token", CORE / ".env", JOURNAL, PLANS / (setup_id + ".used"), CLI, *units):
            self.assertIn(str(path), inventory["paths"])
        self.assertEqual(list(directory.iterdir()), [directory / "review.json"])
        after, phases = run(*command.split()[2:])
        self.assertIn("Removed Stacksmith and erased the reviewed local data.", " ".join(after.split()))
        self.assertEqual(after.count("Removed Stacksmith"), 1)
        self.assertIn(str(directory / "receipt.json"), after.splitlines())
        self.assertEqual("Erased volumes" in after, verbose)
        for name in VOLUMES:
            self.assertEqual(name in after.splitlines(), verbose)
        self.assertNotIn(key, after + phases)
        self.assertNotIn("applied", after)
        self.assertNotIn("stacksmith work", after)
        self.assertFalse(CLI.exists() or JOURNAL.exists())
        self.assertFalse(list(PLANS.glob("*")))
        self.assertEqual(inventory, self.removal_record(key))
        self.assertEqual(self.removal_record(key, "started")["status"], "started")
        self.assertEqual(self.removal_record(key, "receipt")["status"], "applied")
        if not pipe:
            self.assertLessEqual(phases.count("..."), 8 if verbose else 3)
            for probe in ("Checking Docker", "Checking protected service settings"):
                self.assertEqual(phases.count(probe), 1 if verbose else 0)
            self.assertIn("Stopping and removing", phases)
            self.assertIn("Erasing the reviewed data", phases)

    def test_published_purge_conversation(self):
        self.check_published_purge()

    def test_verbose_published_purge_conversation(self):
        self.check_published_purge("--verbose")

    def check_published_purge(self, *flags):
        # Retain the complete earlier experience on the same fake Server,
        # including progress on stderr. Only the installed client changes.
        setup, _, _ = self.installed_server()
        self.addCleanup(CLI.unlink, missing_ok=True)
        shutil.copyfile("/fixture/stacksmith-v0.7.1", CLI)
        self.assertEqual(self.command("--version")["version"], "v0.7.1")
        env = {"PATH": "/usr/local/bin:/usr/bin:/bin", "TERM": "dumb"}
        suffix = " --verbose" if flags else ""
        with Terminal([CLI, *PURGE, *flags], env, 44) as term:
            term.finish()
            term.record("published v0.7.1 purge preview" + suffix, PRIVATE)
            preview = term.transcript[term.stdout].decode()
            self.assertFalse((MOCK / "actions").exists())
            saved, = [p for p in PLANS.glob("*.json") if p.stem != setup]
            review = json.loads(saved.read_bytes())
            self.assertEqual(review["host"], socket.gethostname())
            self.assertIn("apply --plan " + saved.stem + " --erase " + review["host"], preview)
        with Terminal([CLI, "apply", "--plan", saved.stem, "--erase", review["host"], *flags], env, 44) as term:
            term.finish()
            term.record("published v0.7.1 purge apply" + suffix, PRIVATE)
            self.assertIn(saved.stem, term.transcript[term.stdout].decode())
        self.assertFalse(CLI.exists() or JOURNAL.exists())

    def test_purge_conversation_narrow(self):
        self.check_purge_conversation(44)

    def test_purge_conversation_narrow_color(self):
        self.check_purge_conversation(44, color=True)

    def test_purge_conversation_ordinary(self):
        self.check_purge_conversation(80)

    def test_purge_conversation_ordinary_color(self):
        self.check_purge_conversation(80, color=True)

    def test_purge_conversation_verbose(self):
        self.check_purge_conversation(44, verbose=True)

    def test_purge_conversation_verbose_narrow_color(self):
        self.check_purge_conversation(44, color=True, verbose=True)

    def test_purge_conversation_verbose_ordinary(self):
        self.check_purge_conversation(80, verbose=True)

    def test_purge_conversation_verbose_ordinary_color(self):
        self.check_purge_conversation(80, color=True, verbose=True)

    def test_purge_conversation_pipe(self):
        self.check_purge_conversation(80, pipe=True)

    def test_purge_conversation_verbose_pipe(self):
        self.check_purge_conversation(80, verbose=True, pipe=True)

    def test_discard_closes_only_the_review_and_preserves_private_evidence(self):
        self.joined_agent()
        kept = {}
        for flags in ([], ["--verbose"]):
            review = self.command(*PURGE, *flags)
            key = review["id"]
            directory = Path("/root/stacksmith-removal-" + key[:16])
            kept[key] = self.removal_record(key)
            result = subprocess.run([CLI, "work", "discard", key, *flags], stdin=subprocess.DEVNULL,
                                    text=True, capture_output=True, timeout=15)
            self.assertEqual((result.returncode, result.stderr), (0, ""))
            self.assertIn("Review discarded", result.stdout)
            self.assertIn("No data erased", result.stdout)
            self.assertIn(str(directory / "review.json"), result.stdout.splitlines())
            self.assertNotIn(key, result.stdout)
            self.assertNotIn("apply --plan", result.stdout)
            record_session("discard erasure preview" + (" verbose" if flags else ""), "pipe",
                           result.returncode, result.stdout, result.stderr, PRIVATE)
            self.assertIn("discarded", self.command("apply", "--plan", key, "--erase", review["host"],
                                                    code=1)["error"]["message"])
            self.assertEqual(list(directory.iterdir()), [directory / "review.json"])
            found = subprocess.run([CLI, "work", key, *flags], stdin=subprocess.DEVNULL,
                                   text=True, capture_output=True, timeout=15)
            self.assertEqual((found.returncode, found.stderr), (0, ""))
            self.assertIn("discarded", found.stdout)
            self.assertEqual(found.stdout.splitlines().count(str(directory / "review.json")), 1)
            self.assertNotRegex(found.stdout, "apply --plan|work discard|stacksmith resume")
            record_session("find discarded erasure inventory" + (" verbose" if flags else ""), "pipe",
                           found.returncode, found.stdout, found.stderr, PRIVATE)
        self.assertEqual(len(kept), 2)
        for key, original in kept.items():
            self.assertEqual(self.removal_record(key), original)
        self.assertFalse((MOCK / "actions").exists())

    def test_purge_refuses_changed_or_incomplete_inventory(self):
        self.joined_agent()
        review = self.command(*PURGE)
        key = review["id"]
        directory = Path("/root/stacksmith-removal-" + key[:16])
        saved = directory / "review.json"
        original = saved.read_bytes()
        args = ("apply", "--plan", key, "--erase", review["host"])
        for change in ("permissions", "changed", "started", "receipt", "missing"):
            with self.subTest(change=change):
                if change == "permissions":
                    saved.chmod(0o644)
                elif change == "changed":
                    saved.write_bytes(original.replace(b"agent-secret", b"other-file"))
                elif change == "missing":
                    saved.unlink()
                else:
                    private(directory / (change + ".json"), "{}")
                failure = self.command(*args, code=1)
                self.assertIn("private removal record", failure["error"]["message"])
                self.assertFalse((MOCK / "actions").exists() or (PLANS / (key + ".used")).exists())
                saved.touch(mode=0o600)
                saved.chmod(0o600)
                saved.write_bytes(original)
                if change in ("started", "receipt"):
                    (directory / (change + ".json")).unlink()
        self.assertEqual(self.command(*args)["status"], "applied")

    def test_interrupted_purge_has_independent_evidence_and_no_replay(self):
        self.check_interrupted_purge()

    def test_verbose_interrupted_purge_has_independent_evidence_and_no_replay(self):
        self.check_interrupted_purge("--verbose")

    def check_interrupted_purge(self, *flags):
        self.joined_agent()
        env = {"PATH": "/usr/local/bin:/usr/bin:/bin", "TERM": "dumb"}
        suffix = " --verbose" if flags else ""
        with Terminal([CLI, *PURGE, *flags], env, 44) as term:
            term.finish()
            term.record("Agent erasure preview before disconnect" + suffix, PRIVATE)
            preview = term.transcript[term.stdout].decode()
            self.assertIn("Agent registration and shared access with the Portainer administrator", " ".join(preview.split()))
            command = preview.splitlines()[-1]
            self.assertRegex(command, r"^sudo stacksmith apply --plan [a-f0-9]{64} --erase " + re.escape(socket.gethostname()) + "$")
            args = command.split()[2:]
        key = args[2]
        self.assertIn("review.json", preview)
        self.respond("docker", {"container rm " + AGENT_ID: "touch removing; exec sleep 30"})
        with Terminal([CLI, *args, *flags], env, 44) as term:
            deadline = time.monotonic() + 10
            while not (MOCK / "removing").exists() and time.monotonic() < deadline:
                time.sleep(0.02)
            self.assertTrue((MOCK / "removing").exists())
            self.assertEqual(self.removal_record(key, "started")["status"], "started")
            term.process.send_signal(signal.SIGHUP)
            term.finish(1)
            term.record("purge interrupted after stop" + suffix, PRIVATE)
            text = " ".join(term.transcript[term.stderr].decode().split())
            self.assertIn("Could not confirm removal of portainer_agent", text)
            self.assertIn("The container stopped.", text)
            self.assertIn("Match receipt.json to review.json.", text)
            self.assertEqual(text.count("Do not replay"), 1)
            self.assertEqual(text.count("portainer_agent"), 1)
            self.assertIn("/root/stacksmith-removal-" + key[:16], text)
            self.assertNotIn("erased the reviewed", text)
        self.assertEqual(self.removal_record(key, "receipt")["status"], "failed")
        self.assertTrue((ROOT / "agent-secret").exists())
        self.command(*args, code=1)
        self.assertEqual((MOCK / "actions").read_text().splitlines(), ["stop portainer_agent"])

    def check_lost_removal_record(self, filename, *, human=None):
        self.joined_agent()
        review = self.command(*PURGE)
        key = review["id"]
        path = Path("/root/stacksmith-removal-" + key[:16]) / filename
        self.respond("docker", {"network rm " + NETWORK_ID:
                                f"test ! -s consumers; : > '{path}'; : > networks; echo network >> actions"})
        args = ("apply", "--plan", key, "--erase", review["host"])
        if human is None:
            result = self.command(*args, code=1)
            self.assertIn("Stopped before clearing local history", result["error"]["message"])
        else:
            result = self.run_cli(*args, *human, code=1)
            self.assertEqual(result.stdout, "")
            message = " ".join(result.stderr.split())
            self.assertIn("Stopped before clearing local history", message)
            self.assertIn("Do not replay", message)
            self.assertIn(str(path.parent), result.stderr.splitlines())
            self.assertIn("ls -ld " + str(CLI), result.stderr.splitlines())
            self.assertNotRegex(result.stderr, "stacksmith work|apply --plan")
            task = "purge, lost " + filename + (" --verbose" if human else "")
            record_session(task, "pipe", result.returncode, result.stdout, result.stderr, PRIVATE)
        self.assertFalse(CLI.exists())
        self.assertTrue((PLANS / (key + ".used")).exists())
        self.assertEqual(json.loads(JOURNAL.read_text().splitlines()[-1])["status"], "failed")
        self.assertEqual(self.removal_record(key, "receipt")["status"], "failed")

    def test_erasure_inventory_lost_during_removal_preserves_history(self):
        self.check_lost_removal_record("review.json")

    def test_erasure_start_lost_during_removal_preserves_history(self):
        self.check_lost_removal_record("started.json")

    def test_lost_erasure_inventory_after_cli_removal(self):
        self.check_lost_removal_record("review.json", human=())

    def test_verbose_lost_erasure_inventory_after_cli_removal(self):
        self.check_lost_removal_record("review.json", human=("--verbose",))

    def test_lost_erasure_start_after_cli_removal(self):
        self.check_lost_removal_record("started.json", human=())

    def test_verbose_lost_erasure_start_after_cli_removal(self):
        self.check_lost_removal_record("started.json", human=("--verbose",))

    def test_confirm_erasure_at_the_terminal(self):
        self.check_terminal_erasure()

    def test_verbose_confirm_erasure_at_the_terminal(self):
        self.check_terminal_erasure("--verbose")

    def check_terminal_erasure(self, *flags):
        setup = self.joined_agent()
        host = socket.gethostname()
        env = {"PATH": "/usr/local/bin:/usr/bin:/bin", "TERM": "dumb"}
        with Terminal([CLI, "uninstall", "all", "--purge", *flags], env, 44) as term:
            review = term.question()
            self.assertIn("Permanent removal. No undo.", review)
            self.assertIn(f"Type erase {host} to continue.", review)
            self.assertNotIn("apply --plan", review)
            key, = [p.stem for p in PLANS.glob("*.json") if p.stem != setup]
            directory = Path("/root/stacksmith-removal-" + key[:16])
            self.assertIn(str(directory / "review.json"), review)
            self.assertEqual(self.removal_record(key)["resources"]["setupId"], setup)
            self.assertFalse((MOCK / "actions").exists() or (directory / "started.json").exists())
            term.send("erase " + host + "\n")
            term.finish()
            term.record("uninstall all --purge, confirm host" + (" --verbose" if flags else ""), PRIVATE)
            result = term.transcript[term.stdout].decode()
            self.assertIn("Removed Stacksmith and erased the reviewed local data.", " ".join(result.split()))
            self.assertIn(str(directory / "receipt.json"), result.splitlines())
        self.assertFalse(CLI.exists() or JOURNAL.exists() or (ROOT / "agent-secret").exists())
        self.assertEqual(self.removal_record(key, "started")["status"], "started")
        self.assertEqual(self.removal_record(key, "receipt")["status"], "applied")
        self.assertEqual((MOCK / "actions").read_text().splitlines(),
                         ["stop portainer_agent", "remove portainer_agent", "network"])

    def test_purge_is_exact_and_separate(self):
        self.check_exact_erasure_decision()

    def test_verbose_purge_is_exact_and_separate(self):
        self.check_exact_erasure_decision("--verbose")

    def check_exact_erasure_decision(self, *flags):
        self.write_inputs()
        host = socket.gethostname()
        token = ROOT / "cloudflare-token"
        env = {"PATH": "/usr/local/bin:/usr/bin:/bin", "TERM": "dumb", "LANG": "C.UTF-8"}
        suffix = " --verbose" if flags else ""
        with Terminal([CLI, "uninstall", *flags], env, 40) as terminal:
            self.assertIn("services", terminal.question())
            terminal.send("\n")
            terminal.finish()
            self.assertIn("stacksmith uninstall all --purge --plan", terminal.transcript[terminal.stdout].decode().splitlines())
            terminal.record("uninstall, keep everything" + suffix, PRIVATE)
        self.assertFalse(STATE.exists())
        with Terminal([CLI, "uninstall", "all", "--purge", *flags], env, 40) as terminal:
            review = " ".join(terminal.question().split())
            self.assertIn("erase " + host, review)
            self.assertIn("settings and credentials", review)
            self.assertNotIn("Checked local dependencies and saved work.", review)
            self.assertNotIn(str(token), review)
            self.assertIn("/root/stacksmith-removal-", review)
            self.assertNotIn(PRIVATE, review)
            self.assertNotIn("apply --plan", review)
            terminal.send("yes\n")
            self.assertIn("erase " + host, terminal.question())
            terminal.send("\n")
            terminal.finish()
            terminal.record("uninstall all --purge, incorrect confirmation and defer" + suffix, PRIVATE)
        self.assertFalse(JOURNAL.exists())
        self.assertTrue(CLI.exists() and token.exists())
        draft, = PLANS.glob("*.json")
        self.assertIn(str(token), self.removal_record(draft.stem)["paths"])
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
        self.container(consumer)
        self.command(*PURGE, code=1)
        self.assertFalse(JOURNAL.exists())
        self.assertTrue(CLI.exists() and token.exists())


if __name__ == "__main__":
    unittest.main()
