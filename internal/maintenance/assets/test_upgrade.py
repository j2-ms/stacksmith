"""Exercise the exact embedded replacement policy with synthetic Docker."""
import base64
import contextlib
import copy
import hashlib
import json
from pathlib import Path
import re
import tempfile
import types
import unittest
from unittest.mock import patch

from test_maintain import FakeDocker, container

p = types.ModuleType("local_upgrade")
here = Path(__file__).parent
source = (here / "maintain.py").read_text().split('if __name__ == "__main__":')[0]
source += (here / "upgrade.py").read_text()
exec(compile(source, "one-time-upgrade", "exec"), vars(p))

SECRET = "synthetic-private-value"
SERVER = "admin.mydomain.test"
STATUS = "https://" + SERVER + "/api/status"
OLD, NEW = "2.45.2", "2.45.3"
DEADLINE = 4_000_000_000_123_456_789
TOKEN = "private-fixture-token"
ADMINS = "100.64.0.9,100.64.0.2"
STATUS_PEERS = "100.64.0.9,100.64.0.6"
ADMIN_LABEL = "traefik.http.middlewares.admin-access.ipallowlist.sourcerange"
STATUS_LABEL = "traefik.http.middlewares.status-access.ipallowlist.sourcerange"
STARTED = "2026-01-02T12:34:56.123456789Z"
RESTARTED = "2026-01-02T12:34:57Z"


def bind(source, dest, writable=False):
    return {"Type": "bind", "Source": source, "Destination": dest, "RW": writable}


def volume(name, dest):
    return {"Type": "volume", "Name": name, "Destination": dest, "RW": True, "Driver": "local"}


def portainer_routes(endpoint, admins, status, legacy):
    # Use the actual released label strings. Through v0.3 the template
    # prepended administrator addresses to the status clients itself.
    path = here.parent / "testdata/v0.1-compose.yml" if legacy else here.parents[1] / "base/assets/docker-compose.yml"
    values = {"PORTAINER_HOSTNAME": SERVER, "PORTAINER_ADMIN_ENTRYPOINT": endpoint,
              "PORTAINER_ADMIN_RANGES": admins, "PORTAINER_STATUS_RANGES": status}
    return {key: re.sub(r"\$\{(\w+)(?::\?[^}]*)?\}", lambda match: values[match[1]], value)
            for key, value in re.findall(r'- "(traefik\.[^="]+)=([^"]+)"', path.read_text())}


class Docker(FakeDocker):
    pull = p.PinnedDocker.pull
    damage = None

    def image(self, image):
        return self.images.get(image)

    def create(self, name, payload):
        self.pull(payload["Image"])
        ident = super().create(name, payload)
        self.containers[name]["Image"] = self.expected
        self.containers[name]["State"]["StartedAt"] = RESTARTED
        self.containers[name]["Mounts"] = self.inspect(p.BACKUP)["Mounts"]
        self.containers[name]["NetworkSettings"]["Ports"] = self.inspect(p.BACKUP)["NetworkSettings"]["Ports"]
        if self.damage:
            self.damage(self.containers[name])
        return ident


class LocalUpgradeTests(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)
        project = tempfile.TemporaryDirectory()
        self.addCleanup(project.cleanup)
        self.project = Path(project.name)
        self.addCleanup(patch.stopall)
        patch.object(p.time, "sleep").start()
        self.clock = patch.object(p.time, "time_ns", return_value=DEADLINE - 1).start()
        patch.object(p, "command", side_effect=self.command).start()
        patch.object(p.Updater, "compose", side_effect=self.compose).start()
        self.docker = Docker()
        old = self.docker.containers[p.AGENT]
        old["HostConfig"].update(CapAdd=None, Privileged=False, PublishAllPorts=False)
        old["Mounts"] = [bind(path, path, True) for path in ("/var/lib/docker/volumes", "/var/run/docker.sock")]
        old["NetworkSettings"]["Ports"] = copy.deepcopy(old["HostConfig"]["PortBindings"])
        old["Config"]["Labels"]["io.stacksmith.managed"] = "true"
        old["Config"]["Env"].append("AGENT_SECRET=" + SECRET)
        self.events = []
        self.fault = ""

    def file(self, name, data):
        path = self.project / name
        path.write_bytes(data)
        path.chmod(0o600)
        return hashlib.sha256(data).hexdigest()

    def setup_role(self, role, routing=True, loopback=False, logo=True):
        self.version = NEW if role == "agent" else OLD
        config = {"status_url": STATUS}
        endpoint = "portainer-local" if loopback else "websecure-tailscale"
        admins = "127.0.0.1" if loopback else ADMINS
        status = STATUS_PEERS if loopback or not logo else STATUS_PEERS + ",100.64.0.2"
        clients = status if logo else admins + "," + status
        if routing:
            root = self.project.as_posix()
            files = [] if role == "agent" else [root + "/docker-compose.yml"]
            config["core"] = {"directory": root, "project": "stacksmith",
                              "files": files + [root + "/traefik.yml"]}
        services = []
        if role != "agent":
            services.append("portainer")
        if role != "server":
            services.append("agent")
        else:
            del self.docker.containers[p.AGENT]
        if routing:
            services.append("traefik")
        self.rows = {}
        for name in services:
            if name == "agent":
                network = "stacksmith_management" if role == "combined" else "stacksmith_agent"
                self.docker.containers[p.AGENT]["NetworkSettings"]["Networks"] = {network: {}}
                current = self.docker.inspect(p.AGENT)
                repository = "portainer/agent"
            else:
                repository = "portainer/portainer-ce" if name == "portainer" else "traefik"
                current = container("stacksmith_" + name, repository + ":latest", "old-" + name)
                self.docker.containers["stacksmith_" + name] = current
                current["Config"]["Labels"] = {
                    "io.stacksmith.managed": "true",
                    "com.docker.compose.project": "stacksmith",
                    "com.docker.compose.service": name,
                    "com.docker.compose.project.working_dir": config["core"]["directory"],
                    "com.docker.compose.project.config_files": ",".join(config["core"]["files"]),
                    "com.docker.compose.config-hash": name + "-hash",
                }
                root = config["core"]["directory"]
                current["HostConfig"].update(PortBindings={}, CapAdd=None, Privileged=False, PublishAllPorts=False)
                current["NetworkSettings"]["Ports"] = {}
                if name == "portainer":
                    current["Config"]["Env"].append("AGENT_SECRET=" + SECRET)
                    current["Config"]["Labels"].update(portainer_routes(endpoint, admins, status, legacy=not logo))
                    current["NetworkSettings"]["Ports"] = {"9000/tcp": None, "9443/tcp": None}
                    current["Mounts"] = [
                        volume("stacksmith_portainer-data", "/data"),
                        bind(root + "/admin-password", "/run/secrets/bootstrap"),
                    ]
                    if logo:
                        current["Mounts"].append(bind(root + "/stacksmith.svg", "/public/stacksmith.svg"))
                    if role == "server":
                        current["Mounts"].append(bind("/var/run/docker.sock", "/var/run/docker.sock", True))
                else:
                    current["Config"]["Env"].append("CLOUDFLARE_DNS_API_TOKEN=" + TOKEN)
                    current["Mounts"] = [
                        volume("stacksmith_traefik-certificates", "/letsencrypt"),
                        bind("/run/stacksmith", "/run/stacksmith"),
                        bind(root + "/dynamic", "/dynamic"),
                        bind(root + "/certs", "/certs"),
                    ]
                self.docker.images[current["Image"]] = {"Id": current["Image"]}
                self.docker.images[repository + ":latest"] = self.docker.images[current["Image"]]
            self.docker.containers[p.AGENT if name == "agent" else "stacksmith_" + name]["State"]["StartedAt"] = STARTED
            row = {"Name": name, "ImageID": current["Image"], "Reference": current["Config"]["Image"], "StartedAt": STARTED,
                   "ContainerID": current["Id"], "ConfigHash": name + "-hash", "Current": OLD,
                   "Target": NEW, "Proposed": {"Manifest": "sha256:manifest-" + name,
                                              "Config": "sha256:new-" + name}}
            self.rows[name] = row
            if name != "agent":
                file = "docker-compose.yml" if name == "portainer" else "traefik.yml"
                row["FileHash"] = self.file(file, ("installed:" + name).encode())
            pinned = repository + "@" + row["Proposed"]["Manifest"]
            self.docker.images[pinned] = {"Id": row["Proposed"]["Config"], "Config": {}}
            self.docker.images[row["Proposed"]["Config"]] = self.docker.images[pinned]
        self.spec = {
            "Config": config, "Services": list(self.rows.values()), "Role": role, "Downloads": services, "Logo": logo,
            "Server": {"Host": SERVER, "Address": "100.64.0.9", "InstanceID": "server", "Version": self.version},
            "RouterAddress": ("100.64.0.8" if role == "agent" else "100.64.0.9") if routing else "",
            "Backup": {"Digest": "proof" if role != "agent" else "",
                       "Listener": "127.0.0.1:9443" if loopback else "100.64.0.9:443"},
            "ExpiresNS": DEADLINE, "SecretDigest": hashlib.sha256(SECRET.encode()).hexdigest(),
            "RouterSecretDigest": hashlib.sha256(TOKEN.encode()).hexdigest(),
            "AccessDigest": hashlib.sha256("\0".join([endpoint, admins, clients]).encode()).hexdigest(),
            "EnvDigest": self.file(".env", SECRET.encode()),
            "PasswordDigest": self.file("admin-password", b"synthetic"),
            "LogoDigest": self.file("stacksmith.svg", b"logo") if logo else "",
        }

    def invoke(self, step):
        u = p.LocalUpgrade(self.spec, self.root, docker=self.docker)
        u.probe = self.probe
        u.probe_agent = self.agent_health
        u.router_health = self.router_health
        return u.execute(step)

    def command(self, args, **kwargs):
        self.assertEqual(args[:3], ["docker", "image", "tag"])
        self.events.append(("tag", args[3], args[4]))
        self.docker.images[args[4]] = self.docker.image(args[3])
        if self.fault == "retag":
            self.docker.images[args[4]] = {"Id": "foreign"}

    def compose(self, *args):
        if args == ("config", "--services"):
            return "\n".join(name for name in self.rows if name != "agent")
        if args[:2] == ("config", "--hash"):
            name = args[2]
            file = "docker-compose.yml" if name == "portainer" else "traefik.yml"
            changed = (self.project / file).read_bytes() == ("new:" + name).encode()
            value = name + ("-new-hash" if changed else "-hash")
            return name + " " + ("foreign" if self.fault == "settings" else value)
        name = args[-1]
        self.assertEqual(args, ("up", "--no-build", "-d", "--no-deps", "--pull", "never", name))
        current = self.docker.containers["stacksmith_" + name]
        self.events.append(("up", name))
        current["Id"] = "replacement-" + name
        current["State"]["StartedAt"] = RESTARTED
        current["Image"] = self.docker.image(current["Config"]["Image"])["Id"]
        if "Definition" in self.rows[name]:
            settings = self.rows[name]["Definition"]
            current["Config"]["Labels"]["com.docker.compose.config-hash"] = settings["ConfigHash"]
            if settings["Logo"]:
                current["Mounts"].append(bind(self.project.as_posix() + "/stacksmith.svg", "/public/stacksmith.svg"))
        if self.docker.damage and current["Image"].startswith("sha256:new-"):
            self.docker.damage(current)
        if name == "portainer":
            self.version = self.rows[name]["Target"]
            if self.fault == "interrupted":
                raise p.Error("interrupted service change")

    def probe(self, ip, port, path, expected):
        self.events.append(("probe", ip, port, path, expected))
        if path == "/api/system/status" and self.fault == "admin" and self.version == NEW:
            raise p.Error("wrong Server")
        if self.version != expected:
            raise p.Error("Server version differs from review")

    def agent_health(self, version):
        a = self.docker.inspect(p.AGENT)
        return (a["State"]["Running"] and a["Config"]["Image"] == "portainer/agent:" + version
                and not (self.fault == "agent" and version == NEW))

    def router_health(self):
        self.events.append(("router", self.spec["RouterAddress"]))
        current = self.docker.inspect("stacksmith_traefik")
        if self.fault == "router" and current["Image"] == "sha256:new-traefik":
            raise p.Error("local router is down")
        if self.fault == "old-router":
            raise p.Error("old router is down")

    def complete(self, role, routing=True, loopback=False, logo=True):
        self.setup_role(role, routing, loopback, logo)
        self.assertEqual(self.invoke("check"), "ready")
        self.assertEqual(self.invoke("prepared"), "ready")
        self.assertFalse(self.docker.events)
        self.assertFalse(any(c[0] in ("tag", "up") for c in self.events))
        self.assertFalse(list(self.root.iterdir()))
        for name in self.rows:
            self.assertEqual(self.invoke(name), "changed", name)
            if name == "portainer":
                self.spec["Server"]["Version"] = NEW
            record = json.loads((self.root / (name + ".json")).read_text())
            self.assertNotIn("pending", record)
            self.assertEqual(record["previous_image"], self.rows[name]["ImageID"])
            self.assertNotIn(SECRET, str(record))
            current = self.docker.inspect(p.AGENT if name == "agent" else "stacksmith_" + name)
            self.assertEqual(current["Image"], self.rows[name]["Proposed"]["Config"])
            self.rows[name].update(ContainerID=current["Id"], ImageID=current["Image"],
                                   Reference=current["Config"]["Image"], Current=NEW, StartedAt=RESTARTED)
        self.assertFalse(any(c[0] in ("pull", "remove_image") for c in self.docker.events))
        if "agent" in self.rows:
            self.assertIsNone(self.docker.inspect(p.BACKUP, missing=True))
            self.assertIn("AGENT_SECRET=" + SECRET, self.docker.inspect(p.AGENT)["Config"]["Env"])
        if role == "agent":
            self.assertFalse(any(e[0] == "probe" and e[3] == "/api/system/status" for e in self.events))
        else:
            self.assertIn(("probe", "127.0.0.1" if loopback else "100.64.0.9", 9443 if loopback else 443,
                           "/api/system/status", NEW), self.events)
        self.assertEqual(routing, any(e[0] == "router" for e in self.events))

    def test_server(self):
        self.complete("server")

    def test_earlier_server_without_logo(self):
        self.complete("server", logo=False)

    def test_combined_loopback(self):
        self.complete("combined", loopback=True)

    def test_agent_only(self):
        self.complete("agent", routing=False)

    def test_agent_and_router(self):
        self.complete("agent")

    def definition(self, name, *, image=False, logo=False):
        row = self.rows[name]
        body = ("new:" + name).encode()
        row["Definition"] = {
            "Body": base64.b64encode(body).decode(),
            "Hash": hashlib.sha256(body).hexdigest(),
            "ConfigHash": name + "-new-hash",
            "Logo": base64.b64encode(b"new logo").decode() if logo else None,
        }
        if not image:
            row["Target"] = row["Current"]
            self.spec["Downloads"].remove(name)

    def test_definition_only_keeps_the_image_and_live_access_rules(self):
        self.setup_role("server", logo=False)
        self.definition("portainer", logo=True)
        path = self.project / "docker-compose.yml"
        self.assertEqual(self.invoke("check"), "ready")
        self.assertEqual(self.invoke("prepared"), "ready")
        self.assertEqual(path.read_bytes(), b"installed:portainer")
        self.assertFalse((self.project / "stacksmith.svg").exists())
        self.assertFalse(list(self.root.iterdir()))
        self.assertEqual(self.invoke("portainer"), "changed")
        self.assertEqual(path.read_bytes(), b"new:portainer")
        self.assertEqual((self.project / "stacksmith.svg").read_bytes(), b"new logo")
        self.assertEqual((self.project / ".env").read_bytes(), SECRET.encode())
        p.private_file(path, self.rows["portainer"]["Definition"]["Hash"])
        self.assertEqual([e for e in self.events if e[0] in ("up", "tag")], [("up", "portainer")])
        container = self.docker.inspect("stacksmith_portainer")
        self.assertEqual(container["Image"], self.rows["portainer"]["ImageID"])
        self.assertEqual(container["Config"]["Labels"][ADMIN_LABEL], ADMINS)
        self.assertEqual(container["Config"]["Labels"][STATUS_LABEL], ADMINS + "," + STATUS_PEERS)
        self.assertNotIn("pending", json.loads((self.root / "portainer.json").read_text()))
        self.assertIn(("probe", "100.64.0.9", 443, "/api/system/status", OLD), self.events)

    def test_update_image_and_definition_together_without_touching_agent(self):
        self.setup_role("combined", loopback=True)
        self.definition("portainer", image=True)
        agent = self.docker.inspect(p.AGENT)
        self.assertEqual(self.invoke("portainer"), "changed")
        current = self.docker.inspect("stacksmith_portainer")
        self.assertEqual(current["Image"], self.rows["portainer"]["Proposed"]["Config"])
        self.assertEqual(current["Config"]["Labels"][ADMIN_LABEL], "127.0.0.1")
        self.assertEqual([e for e in self.events if e[0] == "up"], [("up", "portainer")])
        self.assertEqual(self.docker.inspect(p.AGENT), agent)
        self.assertIn(("probe", "127.0.0.1", 9443, "/api/system/status", NEW), self.events)

    def test_routed_agent_definition_does_not_move_or_replace_the_agent(self):
        self.setup_role("agent")
        self.definition("traefik")
        agent = self.docker.inspect(p.AGENT)
        self.assertEqual(self.invoke("traefik"), "changed")
        self.assertEqual(self.docker.inspect(p.AGENT), agent)
        self.assertEqual([e for e in self.events if e[0] in ("up", "tag")], [("up", "traefik")])
        self.assertTrue(any(e[0] == "router" for e in self.events))
        self.assertFalse(any(e[0] == "probe" and e[3] == "/api/system/status" for e in self.events))

    def test_live_access_or_secret_drift_prevents_a_restart(self):
        self.setup_role("server")
        self.definition("portainer")
        labels = self.docker.containers["stacksmith_portainer"]["Config"]["Labels"]
        labels[ADMIN_LABEL] += ",100.64.0.5"
        self.assertEqual(self.invoke("prepared"), "portainer")
        self.assertEqual(self.invoke("portainer"), "unconfirmed")
        labels[ADMIN_LABEL] = ADMINS
        self.docker.containers["stacksmith_traefik"]["Config"]["Env"][-1] = "CLOUDFLARE_DNS_API_TOKEN=changed"
        self.assertEqual(self.invoke("check"), "traefik")
        self.assertFalse(list(self.root.iterdir()))
        self.assertFalse(any(e[0] in ("up", "tag") for e in self.events))

    def test_allowlists_must_be_bound_to_the_reviewed_routes(self):
        self.setup_role("server", logo=False)
        self.definition("portainer", logo=True)
        config = self.docker.containers["stacksmith_portainer"]["Config"]
        original = config["Labels"]
        for key, value in (
            ("portainer.rule", "Host(`other.mydomain.test`)"),
            ("portainer.middlewares", None),
            ("portainer.middlewares", "status-access@docker,secure-headers@docker"),
            ("portainer-status.rule", "Host(`" + SERVER + "`) && Path(`/api/status`)"),
            ("portainer-status.entrypoints", "portainer-local"),
            ("portainer-status.middlewares", "secure-headers@docker"),
            ("portainer-status.service", "other"),
            ("another.rule", "Host(`" + SERVER + "`)"),
        ):
            with self.subTest(key=key, value=value):
                labels = config["Labels"] = original.copy()
                label = "traefik.http.routers." + key
                if value is None:
                    del labels[label]
                else:
                    labels[label] = value
                self.assertEqual(self.invoke("check"), "portainer")
                self.assertEqual(self.invoke("prepared"), "portainer")
                self.assertEqual(self.invoke("portainer"), "unconfirmed")
        self.assertFalse(list(self.root.iterdir()))
        self.assertFalse(any(e[0] in ("up", "tag") for e in self.events))
        self.assertFalse((self.project / "stacksmith.svg").exists())

    def test_replacement_with_disconnected_access_rules_stays_pending(self):
        self.setup_role("combined", loopback=True)
        self.definition("portainer", image=True)
        self.docker.damage = lambda c: c["Config"]["Labels"].pop("traefik.http.routers.portainer.middlewares")
        self.assertEqual(self.invoke("portainer"), "unconfirmed")
        self.assertEqual(self.invoke("agent"), "blocked")
        self.assertEqual(self.events.count(("up", "portainer")), 1)
        journal = (self.root / "portainer.json").read_text()
        self.assertEqual(json.loads(journal)["pending"]["phase"], "definition")
        self.assertNotIn(STATUS_PEERS, journal)

    def test_configuration_only_never_takes_over_another_local_tag(self):
        self.setup_role("agent")
        self.definition("traefik")
        self.docker.images["traefik:latest"] = {"Id": "another-image"}
        self.assertEqual(self.invoke("prepared"), "traefik")
        self.assertEqual(self.invoke("traefik"), "unconfirmed")
        self.assertFalse(list(self.root.iterdir()))
        self.assertEqual((self.project / "traefik.yml").read_bytes(), b"installed:traefik")

    def test_changes_to_project_files_or_logo_destination_stop_before_the_first_write(self):
        self.setup_role("server", logo=False)
        self.definition("portainer", logo=True)
        for name in (".env", "docker-compose.yml", "traefik.yml", "admin-password", "stacksmith.svg"):
            with self.subTest(file=name):
                path = self.project / name
                before = path.read_bytes() if path.exists() else None
                self.file(name, b"operator edit")
                self.assertEqual(self.invoke("prepared"), "settings")
                self.assertEqual(self.invoke("portainer"), "unconfirmed")
                self.assertEqual(path.read_bytes(), b"operator edit")
                if before:
                    self.file(name, before)
                else:
                    path.unlink()
        self.assertFalse(list(self.root.iterdir()))
        self.assertFalse(any(e[0] in ("up", "tag") for e in self.events))

    def test_competing_edit_after_journal_save_survives(self):
        self.setup_role("agent")
        self.definition("traefik")
        save = p.Updater.save

        def change_after_save(updater, component, state):
            save(updater, component, state)
            self.file("traefik.yml", b"operator edit")

        with patch.object(p.Updater, "save", change_after_save):
            self.assertEqual(self.invoke("traefik"), "unconfirmed")
        self.assertFalse(any(e[0] in ("up", "tag") for e in self.events))
        self.assertEqual((self.project / "traefik.yml").read_bytes(), b"operator edit")
        pending = json.loads((self.root / "traefik.json").read_text())["pending"]
        self.assertEqual(pending["phase"], "definition")
        self.assertIsNone(pending["config_hash"])
        self.assertEqual(self.invoke("traefik"), "blocked")

    def test_backup_expires_after_definition_publication(self):
        self.setup_role("server")
        self.definition("portainer")
        publish = p.publish

        def expire(*args):
            publish(*args)
            self.clock.return_value = DEADLINE

        with patch.object(p, "publish", expire):
            self.assertEqual(self.invoke("portainer"), "unconfirmed")
        self.assertEqual((self.project / "docker-compose.yml").read_bytes(), b"new:portainer")
        self.assertFalse(any(e[0] in ("up", "tag") for e in self.events))
        self.assertEqual(self.invoke("check"), "blocked")

    def test_disconnect_during_configuration_change_preserves_exact_evidence(self):
        self.setup_role("server")
        self.definition("portainer", image=True)
        self.fault = "interrupted"
        self.assertEqual(self.invoke("portainer"), "unconfirmed")
        self.assertEqual(self.invoke("portainer"), "blocked")
        self.assertEqual(self.events.count(("up", "portainer")), 1)
        pending = json.loads((self.root / "portainer.json").read_text())["pending"]
        self.assertEqual(pending["old_file"], self.rows["portainer"]["FileHash"])
        self.assertEqual(pending["new_file"], self.rows["portainer"]["Definition"]["Hash"])
        self.assertNotIn(SECRET, str(pending))

    def test_refuses_an_unverified_agent_upgrade_after_server_change(self):
        self.setup_role("combined")
        self.assertEqual(self.invoke("agent"), "unconfirmed")
        self.assertFalse(self.docker.events)

    def test_rechecks_the_verified_server_identity_before_agent_replacement(self):
        self.setup_role("combined")
        self.assertEqual(self.invoke("portainer"), "changed")
        self.spec["Server"]["Version"] = NEW
        # Simulate a different container presenting the expected Server version.
        self.rows["portainer"]["ContainerID"] = "other"
        self.assertEqual(self.invoke("agent"), "unconfirmed")
        self.assertEqual(self.docker.inspect(p.AGENT)["Id"], "old")
        self.assertFalse(self.docker.events)

    def test_unreviewed_local_image_tag_is_preserved(self):
        self.setup_role("server")
        self.docker.images["portainer/portainer-ce:latest"] = {"Id": "other"}
        self.assertEqual(self.invoke("portainer"), "unconfirmed")
        self.assertFalse(any(e[0] in ("up", "tag") for e in self.events))

    def test_download_for_last_service_checked_before_first_replacement(self):
        self.setup_role("combined")
        self.docker.images["traefik:latest"] = {"Id": "foreign"}
        self.assertEqual(self.invoke("prepared"), "traefik")
        self.assertFalse(any(e[0] in ("up", "tag") for e in self.events))
        self.assertFalse(list(self.root.iterdir()))

    def test_old_unhealthy_router_stops_the_whole_job(self):
        self.setup_role("combined")
        self.fault = "old-router"
        self.assertEqual(self.invoke("check"), "traefik")
        self.assertFalse(self.docker.events)
        self.assertFalse(list(self.root.iterdir()))

    def test_same_container_restart_or_missing_start_time_stops_before_replacement(self):
        self.setup_role("server")
        state = self.docker.containers["stacksmith_portainer"]["State"]
        for stamp in (RESTARTED, None):
            if stamp:
                state["StartedAt"] = stamp
            else:
                del state["StartedAt"]
            self.assertEqual(self.invoke("prepared"), "portainer")
            self.assertEqual(self.invoke("portainer"), "unconfirmed")
        self.assertFalse(any(e[0] in ("up", "tag") for e in self.events))
        self.assertFalse(list(self.root.iterdir()))

    def test_volume_mount_and_access_drift_block_review(self):
        self.setup_role("combined")
        exposed = {"9443/tcp": [{"HostIp": "0.0.0.0", "HostPort": "9443"}]}
        for name, fault, damage in (
            ("portainer", "wrong data volume", lambda c: c["Mounts"][0].update(Name="other")),
            ("portainer", "read-only data", lambda c: c["Mounts"][0].update(RW=False)),
            ("portainer", "missing data", lambda c: c["Mounts"].pop(0)),
            ("portainer", "duplicate data", lambda c: c["Mounts"].append(c["Mounts"][0])),
            ("portainer", "writable bootstrap", lambda c: c["Mounts"][1].update(RW=True)),
            ("portainer", "other logo", lambda c: c["Mounts"][2].update(Source="/tmp/other")),
            ("portainer", "extra bind", lambda c: c["Mounts"].append(bind("/other", "/other"))),
            ("portainer", "configured port", lambda c: c["HostConfig"].update(PortBindings=exposed)),
            ("traefik", "wrong certificate volume", lambda c: c["Mounts"][0].update(Name="other")),
            ("traefik", "wrong certificate destination", lambda c: c["Mounts"][0].update(Destination="/other")),
            ("traefik", "missing provider", lambda c: c["Mounts"].pop(1)),
            ("traefik", "writable provider", lambda c: c["Mounts"][1].update(RW=True)),
            ("traefik", "other provider", lambda c: c["Mounts"][1].update(Source="/run/other")),
            ("traefik", "writable dynamic files", lambda c: c["Mounts"][2].update(RW=True)),
            ("traefik", "missing certs mode", lambda c: c["Mounts"][3].pop("RW")),
            ("traefik", "published port", lambda c: c["NetworkSettings"].update(Ports=exposed)),
            ("traefik", "added capability", lambda c: c["HostConfig"].update(CapAdd=["SYS_ADMIN"])),
            ("agent", "privileged", lambda c: c["HostConfig"].update(Privileged=True)),
            ("agent", "publish all", lambda c: c["HostConfig"].update(PublishAllPorts=True)),
            ("agent", "additional runtime port", lambda c: c["NetworkSettings"]["Ports"].update(exposed)),
            ("agent", "additional declared port", lambda c: c["HostConfig"]["PortBindings"].update(exposed)),
        ):
            with self.subTest(name=name, fault=fault):
                key = p.AGENT if name == "agent" else "stacksmith_" + name
                current = self.docker.inspect(key)
                damage(self.docker.containers[key])
                self.assertEqual(self.invoke("check"), name)
                self.assertEqual(self.invoke("prepared"), name)
                self.assertEqual(self.invoke(name), "unconfirmed")
                self.docker.containers[key] = current
        self.assertFalse(self.docker.events)
        self.assertFalse(any(e[0] in ("up", "tag") for e in self.events))
        self.assertFalse(list(self.root.iterdir()))

    def test_unrecognized_server_data_after_replacement_preserves_journal(self):
        self.setup_role("combined")
        self.docker.damage = lambda c: c["Mounts"][0].update(Name="anonymous-volume")
        self.assertEqual(self.invoke("portainer"), "unconfirmed")
        self.assertEqual(self.events.count(("up", "portainer")), 1)
        self.assertEqual(self.invoke("agent"), "blocked")
        self.assertIn("pending", json.loads((self.root / "portainer.json").read_text()))

    def test_router_with_unrecognized_provider_after_replacement_stays_pending(self):
        self.setup_role("agent")
        self.docker.damage = lambda c: c["Mounts"].pop(1)
        self.assertEqual(self.invoke("traefik"), "unconfirmed")
        self.assertEqual(self.events.count(("up", "traefik")), 1)
        self.assertIn("pending", json.loads((self.root / "traefik.json").read_text()))

    def test_config_hash_and_secret_must_match(self):
        self.setup_role("combined")
        self.fault = "settings"
        self.assertEqual(self.invoke("check"), "portainer")
        self.fault = ""
        self.docker.containers[p.AGENT]["Config"]["Env"][-1] = "AGENT_SECRET=changed"
        self.assertEqual(self.invoke("check"), "agent")
        self.assertFalse(self.docker.events)

    def test_recovery_never_replays(self):
        self.setup_role("combined")
        for filename in ("traefik.json", "portainer.new", "agent.json"):
            f = self.root / filename
            f.write_text('{"pending":{}}')
            self.assertEqual(self.invoke("check"), "blocked")
            self.assertEqual(self.invoke("portainer"), "blocked")
            f.unlink()
        self.assertFalse(self.docker.events)

    def test_missing_or_expired_backup_never_replaces_server(self):
        self.setup_role("server")
        self.spec["Backup"]["Digest"] = ""
        self.assertEqual(self.invoke("portainer"), "unconfirmed")
        self.spec["Backup"]["Digest"] = "proof"
        self.clock.return_value = DEADLINE
        self.assertEqual(self.invoke("portainer"), "backup-expired")
        self.assertFalse(any(e[0] in ("up", "tag") for e in self.events))
        self.assertFalse(list(self.root.iterdir()))

    def test_backup_expires_during_server_checks_before_pending_save(self):
        self.setup_role("combined")
        probe = self.probe

        def expire_after_tag(*args):
            probe(*args)
            if any(e[0] == "tag" for e in self.events):
                self.clock.return_value = DEADLINE

        self.probe = expire_after_tag
        with patch.object(p.Updater, "save", autospec=True) as save:
            self.assertEqual(self.invoke("portainer"), "backup-expired")
            save.assert_not_called()
        self.assertNotIn(("up", "portainer"), self.events)
        self.assertEqual(self.invoke("check"), "ready")

    def test_expiry_after_pending_save_restores_only_our_unstarted_record(self):
        self.setup_role("server")
        path = self.root / "portainer.json"
        history = {"previous_image": "sha256:" + "a" * 64, "retired_images": ["sha256:" + "b" * 64]}
        save = p.Updater.save

        def expire_after_save(updater, component, state):
            save(updater, component, state)
            if "pending" in state:
                self.clock.return_value = DEADLINE
                if changed:
                    path.with_suffix(changed).write_text('{"pending":{"phase":"other"}}')

        for prior, changed in ((None, ""), (history, ""), (history, ".json"), (history, ".new")):
            with self.subTest(prior=prior, changed=changed):
                self.clock.return_value = DEADLINE - 1
                if prior:
                    path.write_text(json.dumps(prior))
                with patch.object(p.Updater, "save", expire_after_save):
                    outcome = self.invoke("portainer")
                self.assertNotIn(("up", "portainer"), self.events)
                if changed:
                    self.assertEqual(outcome, "unconfirmed")
                    self.assertIn("pending", json.loads(path.read_text()))
                    self.assertEqual(json.loads(path.with_suffix(changed).read_text()), {"pending": {"phase": "other"}})
                    self.assertEqual(self.invoke("check"), "blocked")
                else:
                    self.assertEqual(outcome, "backup-expired")
                    self.assertEqual(json.loads(path.read_text()) if path.exists() else None, prior)
                    self.assertEqual(self.invoke("check"), "ready")

    def expire_during_compose(self, container):
        self.clock.return_value = DEADLINE

    def test_expiry_during_replacement_still_records_success(self):
        self.setup_role("combined")
        self.docker.damage = self.expire_during_compose
        self.assertEqual(self.invoke("portainer"), "changed")
        record = json.loads((self.root / "portainer.json").read_text())
        self.assertNotIn("pending", record)
        self.assertEqual(record["previous_image"], self.rows["portainer"]["ImageID"])

    def test_retagged_candidate_never_runs(self):
        self.setup_role("combined")
        self.fault = "retag"
        self.assertEqual(self.invoke("portainer"), "unconfirmed")
        self.assertNotIn(("up", "portainer"), self.events)
        self.assertFalse(self.docker.events)

    def test_interrupted_server_preserves_evidence_without_automatic_database_downgrade(self):
        self.setup_role("combined")
        self.fault = "interrupted"
        self.docker.damage = self.expire_during_compose
        self.assertEqual(self.invoke("portainer"), "unconfirmed")
        self.assertEqual(self.invoke("agent"), "blocked")
        self.assertEqual(self.events.count(("up", "portainer")), 1)
        self.assertEqual(json.loads((self.root / "portainer.json").read_text())["pending"]["phase"], "failed")
        self.assertFalse(self.docker.events)

    def test_admin_identity_must_still_match_after_replacement(self):
        self.setup_role("server", loopback=True)
        self.fault = "admin"
        self.assertEqual(self.invoke("portainer"), "unconfirmed")
        self.assertEqual(self.events.count(("up", "portainer")), 1)
        self.assertEqual(self.invoke("traefik"), "blocked")

    def test_agent_health_failure_restores_only_original_agent(self):
        self.setup_role("agent")
        self.fault = "agent"
        self.assertEqual(self.invoke("agent"), "restored")
        self.assertEqual(self.docker.inspect(p.AGENT)["Id"], "old")
        self.assertNotIn(("up", "traefik"), self.events)

    def test_agent_settings_verified_before_removing_saved_container(self):
        self.setup_role("agent")
        for damage in (
            lambda c: c["Config"].update(Env=[]),
            lambda c: c["HostConfig"].update(PortBindings={}),
            lambda c: c["HostConfig"].update(CapAdd=["SYS_ADMIN"]),
            lambda c: c["NetworkSettings"].update(Ports={}),
            lambda c: c["NetworkSettings"].update(Networks={"bridge": {}}),
            lambda c: c["Mounts"][0].update(RW=False),
            lambda c: c.update(Mounts=[]),
        ):
            with self.subTest(damage=damage):
                self.docker.damage = damage
                self.assertEqual(self.invoke("agent"), "restored")
                self.assertEqual(self.docker.inspect(p.AGENT)["Id"], "old")
                self.assertNotIn(("remove", "old"), self.docker.events)

    def test_remote_server_health_cannot_pass_a_failed_local_router(self):
        self.setup_role("agent")
        self.fault = "router"
        self.assertEqual(self.invoke("traefik"), "restored")
        self.assertEqual(self.docker.inspect("stacksmith_traefik")["Image"], "sha256:old-traefik")
        self.assertEqual(self.events.count(("up", "traefik")), 2)

    def test_local_router_probe_needs_both_listener_and_ping(self):
        self.setup_role("agent")
        u = p.LocalUpgrade(self.spec, self.root, docker=self.docker)
        with patch.object(p.socket, "create_connection") as dial, patch.object(p.http.client, "HTTPConnection") as client:
            dial.return_value = contextlib.nullcontext()
            response = client.return_value.getresponse.return_value
            response.status, response.read.return_value = 200, b"OK\n"
            u.router_health()
            dial.assert_called_once_with(("100.64.0.8", 443), timeout=2)
            client.assert_called_once_with("127.0.0.2", 8082, timeout=2)
            client.return_value.request.assert_called_once_with("GET", "/ping")
            response.status = 302
            with self.assertRaises(p.Error):
                u.router_health()
            dial.side_effect = OSError
            with self.assertRaises(OSError):
                u.router_health()


if __name__ == "__main__":
    unittest.main()
