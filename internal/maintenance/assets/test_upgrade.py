"""Exercise the exact embedded replacement policy with synthetic Docker."""
import contextlib
import hashlib
import json
from pathlib import Path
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


class Docker(FakeDocker):
    pull = p.PinnedDocker.pull
    damage = None

    def image(self, image):
        return self.images.get(image)

    def create(self, name, payload):
        self.pull(payload["Image"])
        ident = super().create(name, payload)
        self.containers[name]["Image"] = self.expected
        self.containers[name]["Mounts"] = self.inspect(p.BACKUP)["Mounts"]
        if self.damage:
            self.damage(self.containers[name])
        return ident


class LocalUpgradeTests(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)
        self.addCleanup(patch.stopall)
        patch.object(p.time, "sleep").start()
        patch.object(p, "command", side_effect=self.command).start()
        patch.object(p.Updater, "compose", side_effect=self.compose).start()
        self.docker = Docker()
        old = self.docker.containers[p.AGENT]
        old["Mounts"].append({"Type": "bind", "Source": "/var/lib/docker/volumes",
                              "Destination": "/var/lib/docker/volumes"})
        old["Config"]["Labels"]["io.stacksmith.managed"] = "true"
        old["Config"]["Env"].append("AGENT_SECRET=" + SECRET)
        self.events = []
        self.fault = ""

    def setup_role(self, role, routing=True, loopback=False):
        self.version = NEW if role == "agent" else OLD
        config = {"status_url": STATUS}
        if routing:
            files = [] if role == "agent" else ["/etc/stacksmith/core/docker-compose.yml"]
            config["core"] = {"directory": "/etc/stacksmith/core", "project": "stacksmith",
                              "files": files + ["/etc/stacksmith/core/traefik.yml"]}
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
                if name == "portainer":
                    current["Config"]["Env"].append("AGENT_SECRET=" + SECRET)
                self.docker.images[current["Image"]] = {"Id": current["Image"]}
                self.docker.images[repository + ":latest"] = self.docker.images[current["Image"]]
            row = {"Name": name, "ImageID": current["Image"], "Reference": current["Config"]["Image"],
                   "ContainerID": current["Id"], "ConfigHash": name + "-hash", "Current": OLD,
                   "Target": NEW, "Proposed": {"Manifest": "sha256:manifest-" + name,
                                              "Config": "sha256:new-" + name}}
            self.rows[name] = row
            pinned = repository + "@" + row["Proposed"]["Manifest"]
            self.docker.images[pinned] = {"Id": row["Proposed"]["Config"], "Config": {}}
            self.docker.images[row["Proposed"]["Config"]] = self.docker.images[pinned]
        self.spec = {
            "Config": config, "Services": list(self.rows.values()), "Role": role, "Downloads": services,
            "Server": {"Host": SERVER, "Address": "100.64.0.9", "InstanceID": "server", "Version": self.version},
            "RouterAddress": "100.64.0.8" if role == "agent" else "100.64.0.9",
            "Backup": {"Digest": "proof" if role != "agent" else "",
                       "Listener": "127.0.0.1:9443" if loopback else "100.64.0.9:443"},
            "Expires": 2**40, "SecretDigest": hashlib.sha256(SECRET.encode()).hexdigest(),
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
            return name + " " + ("foreign" if self.fault == "settings" else name + "-hash")
        name = args[-1]
        self.assertEqual(args, ("up", "--no-build", "-d", "--no-deps", "--pull", "never", name))
        current = self.docker.containers["stacksmith_" + name]
        self.events.append(("up", name))
        current["Id"] = "replacement-" + name
        current["Image"] = self.docker.image(current["Config"]["Image"])["Id"]
        if name == "portainer":
            self.version = NEW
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

    def complete(self, role, routing=True, loopback=False):
        self.setup_role(role, routing, loopback)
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
                                   Reference=current["Config"]["Image"], Current=NEW)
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

    def test_combined_loopback(self):
        self.complete("combined", loopback=True)

    def test_agent_only(self):
        self.complete("agent", routing=False)

    def test_agent_and_router(self):
        self.complete("agent")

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
        self.spec["Expires"] = 0
        self.assertEqual(self.invoke("portainer"), "unconfirmed")
        self.assertFalse(any(e[0] in ("up", "tag") for e in self.events))

    def test_retagged_candidate_never_runs(self):
        self.setup_role("combined")
        self.fault = "retag"
        self.assertEqual(self.invoke("portainer"), "unconfirmed")
        self.assertNotIn(("up", "portainer"), self.events)
        self.assertFalse(self.docker.events)

    def test_interrupted_server_preserves_evidence_without_automatic_database_downgrade(self):
        self.setup_role("combined")
        self.fault = "interrupted"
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
            lambda c: c["NetworkSettings"].update(Networks={"bridge": {}}),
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
