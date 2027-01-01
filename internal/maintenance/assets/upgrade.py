# Appended to the original updater only for a one-time service upgrade.
# This policy is never installed as a timer.
import base64
import hashlib
import stat
import tempfile


def private_file(path, digest):
    with os.fdopen(os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK), "rb") as f:
        info = os.fstat(f.fileno())
        if (not stat.S_ISREG(info.st_mode) or info.st_uid != os.geteuid()
                or info.st_mode & 0o077 or info.st_nlink != 1 or not 0 < info.st_size <= 1 << 20
                or hashlib.sha256(f.read((1 << 20) + 1)).hexdigest() != digest):
            raise Error("Private file changed")


def publish(path, payload, previous=None):
    # Same directory as the destination. Sync the complete private file
    # before publishing and the directory before proceeding to Compose.
    fd, tmp = tempfile.mkstemp(dir=path.parent, prefix=".upgrade-")
    try:
        with os.fdopen(fd, "wb") as f:
            os.fchmod(f.fileno(), 0o600)
            f.write(payload)
            f.flush()
            os.fsync(f.fileno())
        if previous:
            private_file(path, previous)
            os.replace(tmp, path)
        else:
            os.link(tmp, path)
    finally:
        Path(tmp).unlink(missing_ok=True)
    fd = os.open(path.parent, os.O_DIRECTORY | os.O_RDONLY | os.O_NOFOLLOW)
    try:
        os.fsync(fd)
    finally:
        os.close(fd)


def log(message):
    # The parent accepts a single fixed result code, never child diagnostics.
    pass


class BackupExpired(BaseException):
    """Bypass core_update's catch-all migration failure handler before Compose starts."""


class PinnedDocker(Docker):
    """The parent has already downloaded every reviewed image by digest."""

    def pull(self, image):
        if image != self.ref or self.image(image)["Id"] != self.expected:
            raise Error("Agent image changed after review")

    def create(self, name, payload):
        self.pull(payload["Image"])
        return super().create(name, payload)


class LocalUpgrade(Updater):
    def __init__(self, spec, root, *, docker=None):
        super().__init__(spec["Config"], root, docker=docker or PinnedDocker())
        self.spec = spec
        self.services = {s["Name"]: s for s in spec["Services"]}
        self.step = ""
        self.replacing = self.rollback = False
        self.editing = self.published = False
        self.server_pending = None

    def check_files(self):
        if "core" not in self.config:
            return
        directory = Path(self.config["core"]["directory"])
        info = directory.lstat()
        if not stat.S_ISDIR(info.st_mode) or info.st_uid != os.geteuid() or info.st_mode & 0o077:
            raise Error("Unsafe Compose directory")
        private_file(directory / ".env", self.spec["EnvDigest"])
        if "portainer" in self.services:
            private_file(directory / "admin-password", self.spec["PasswordDigest"])
            if self.spec["Logo"]:
                private_file(directory / "stacksmith.svg", self.spec["LogoDigest"])
        for name, row in self.services.items():
            if name == "agent":
                continue
            path = directory / ("traefik.yml" if name == "traefik" else "docker-compose.yml")
            if self.published and name == self.step:
                definition = row["Definition"]
                private_file(path, definition["Hash"])
                if definition["Logo"]:
                    logo = base64.b64decode(definition["Logo"], validate=True)
                    private_file(directory / "stacksmith.svg", hashlib.sha256(logo).hexdigest())
            else:
                private_file(path, row["FileHash"])
                if row.get("Definition", {}).get("Logo") and os.path.lexists(directory / "stacksmith.svg"):
                    raise Error("The logo destination is occupied")

    def probe(self, ip, port, path, expected):
        # Pin the approved address without changing the TLS name or Host.
        # No forwarding, redirects, proxies or administrative credentials.
        host = self.spec["Server"]["Host"]
        context = ssl.create_default_context()
        conn = http.client.HTTPSConnection(host, port, timeout=5, context=context)
        try:
            with socket.create_connection((ip, port), timeout=5) as sock:
                conn.sock = context.wrap_socket(sock, server_hostname=host)
                conn.request("GET", path)
                response = conn.getresponse()
                body = response.read(65537)
                if response.status != 200 or len(body) > 65536:
                    raise Error("Portainer route unavailable")
                data = json.loads(body)
                if (data["Version"] != expected
                        or data["InstanceID"] != self.spec["Server"]["InstanceID"]):
                    raise Error("Portainer instance or version changed")
        finally:
            conn.close()

    def server_version(self, expected=None):
        server = self.spec["Server"]
        expected = expected or server["Version"]
        self.probe(server["Address"], 443, "/api/status", expected)
        if self.spec["Backup"]["Digest"]:
            ip, port = self.spec["Backup"]["Listener"].split(":")
            self.probe(ip, int(port), "/api/system/status", expected)
        return expected

    def router_health(self):
        # On a joined host, a remote Server cannot prove local routing works.
        with socket.create_connection((self.spec["RouterAddress"], 443), timeout=2):
            pass
        conn = http.client.HTTPConnection("127.0.0.2", 8082, timeout=2)
        try:
            conn.request("GET", "/ping")
            response = conn.getresponse()
            if response.status != 200 or response.read(16).strip() != b"OK":
                raise Error("Local Traefik ping failed")
        finally:
            conn.close()

    def agent_health(self, version):
        # The original updater removes the saved container only after this
        # check. Confirm the replacement retained the private setup first.
        current = self.docker.inspect(AGENT)
        self.check_agent_settings(current)
        return current["State"]["Running"] and self.probe_agent(version)

    def probe_agent(self, version):
        # The self-signed Agent probe is confined to this one loopback
        # address. Never follow redirects or send management credentials.
        context = ssl._create_unverified_context()
        for _ in range(20):
            conn = http.client.HTTPSConnection("127.0.0.1", 9001, context=context, timeout=2)
            try:
                conn.request("GET", "/ping")
                reply = conn.getresponse()
                if reply.status == 204 and reply.getheader("Portainer-Agent") == version:
                    return True
            except (OSError, http.client.HTTPException):
                pass
            finally:
                conn.close()
            time.sleep(1)
        return False

    def require_backup(self):
        if not self.spec["Backup"]["Digest"]:
            raise Error("Missing backup")
        if time.time_ns() >= self.spec["ExpiresNS"]:
            raise BackupExpired

    def save(self, component, state):
        if component == "portainer" and not self.replacing and self.server_pending is None and "pending" in state:
            # The ownership and HTTPS probes can outlast the backup.
            self.require_backup()
            self.server_pending = copy.deepcopy(state)
        super().save(component, state)

    def cancel_server_start(self):
        # The deadline can also pass during fsync or the final tag check.
        # Under the updater lock, undo only our own unstarted record.
        if self.editing:
            return False
        if self.server_pending is None:
            return True
        state = self.state("portainer")
        if state != self.server_pending or (self.root / "portainer.new").exists():
            return False
        del state["pending"]
        if state:
            super().save("portainer", state)
        else:
            # An empty Portainer journal is not valid recovery history.
            (self.root / "portainer.json").unlink()
            fd = os.open(self.root, os.O_RDONLY | os.O_DIRECTORY)
            try:
                os.fsync(fd)
            finally:
                os.close(fd)
        return True

    def compose(self, *args):
        if args[0] == "pull":
            self.check_tag()
            return
        if args[0] == "up":
            self.check_files()
            self.check_tag()
            if self.step == "portainer":
                self.require_backup()
            args = ("up", "--no-build", *args[1:])
            self.replacing = True
        return super().compose(*args)

    def check_tag(self):
        row = self.services[self.step]
        expected = row["ImageID"] if self.rollback else self.docker.expected
        if self.docker.image(self.docker.ref)["Id"] != expected:
            raise Error("Local image tag changed")

    def core_container(self, service, *, missing=False):
        c = super().core_container(service, missing=missing)
        if c:
            row = self.services[service]
            labels = c["Config"]["Labels"]
            expected = row["Definition"] if self.published and service == self.step else row
            if labels["com.docker.compose.config-hash"] != expected["ConfigHash"]:
                raise Error("Service settings changed")
            self.check_core_settings(service, c)
            if not self.replacing and not self.rollback:
                self.identity(row, c)
        return c

    def identity(self, row, c):
        if (c["Id"] != row["ContainerID"] or c["Image"] != row["ImageID"]
                or c["Config"]["Image"] != row["Reference"] or not c["State"]["Running"]
                or c["State"]["StartedAt"] != row["StartedAt"]
                or c["Config"]["Labels"].get("io.stacksmith.managed") != "true"):
            raise Error("The running service changed")
        self.check_secret(row["Name"], c)

    def check_secret(self, name, c):
        field, digest = "AGENT_SECRET=", self.spec["SecretDigest"]
        if name == "traefik":
            field, digest = "CLOUDFLARE_DNS_API_TOKEN=", self.spec["RouterSecretDigest"]
        keys = [item.removeprefix(field) for item in c["Config"]["Env"] if item.startswith(field)]
        if len(keys) != 1 or hashlib.sha256(keys[0].encode()).hexdigest() != digest:
            raise Error("Service credential differs from private settings")

    def check_access(self, c, mounts, ports):
        # Inspect both configured and effective bindings. A runtime list can
        # conceal a second configured port that would reopen on recreation.
        host = c["HostConfig"]
        if (host["Privileged"] is not False or host["CapAdd"] or host["PublishAllPorts"] is not False
                or c["Config"]["Labels"].get("io.stacksmith.managed") != "true"):
            raise Error("Service privileges or ownership changed")
        for bindings in (host["PortBindings"], c["NetworkSettings"]["Ports"]):
            if bindings is None:
                bindings = {}
            if {key: value for key, value in bindings.items() if value is not None} != ports:
                raise Error("Published service ports changed")
        # Compose ownership labels do not prove that /data or /letsencrypt
        # still points to the original writable volume. Reject extra mounts,
        # duplicate destinations, missing flags and writable private binds.
        for m in c["Mounts"]:
            expected = mounts.pop(m["Destination"], None)
            if expected is None:
                raise Error("Unexpected service mount")
            kind, source, writable = expected
            field = "Name" if kind == "volume" else "Source"
            if m["Type"] != kind or m[field] != source or m["RW"] is not writable:
                raise Error("Managed service mount changed")
        if mounts:
            raise Error("Missing managed service mount")

    def check_portainer_routes(self, labels):
        # An allowlist label does not establish that a router uses it.
        # Match all Traefik labels, including any extra routes or case
        # variants, independently of the advertised Compose hash.
        routes = {key: value for key, value in labels.items() if key.lower().startswith("traefik.")}
        grants = [routes.pop("traefik.http.routers.portainer.entrypoints", ""),
                  routes.pop("traefik.http.middlewares.admin-access.ipallowlist.sourcerange", ""),
                  routes.pop("traefik.http.middlewares.status-access.ipallowlist.sourcerange", "")]
        host = "Host(`" + self.spec["Server"]["Host"] + "`)"
        expected = {
            "traefik.enable": "true",
            "traefik.docker.network": "stacksmith_management",
            "traefik.http.routers.portainer.rule": host,
            "traefik.http.routers.portainer.tls.certresolver": "stacksmith",
            "traefik.http.routers.portainer.middlewares": "admin-access@docker,secure-headers@docker",
            "traefik.http.services.portainer.loadbalancer.server.port": "9000",
            "traefik.http.routers.portainer-status.rule": host + " && Path(`/api/status`) && Method(`GET`)",
            "traefik.http.routers.portainer-status.entrypoints": "websecure-tailscale",
            "traefik.http.routers.portainer-status.tls.certresolver": "stacksmith",
            "traefik.http.routers.portainer-status.service": "portainer",
            "traefik.http.routers.portainer-status.middlewares": "status-access@docker,secure-headers@docker",
        }
        if (routes != expected or any(not v or "\0" in v for v in grants)
                or hashlib.sha256("\0".join(grants).encode()).hexdigest() != self.spec["AccessDigest"]):
            raise Error("Portainer access differs from the installed project")

    def check_core_settings(self, service, c):
        root = self.config["core"]["directory"]
        if service == "portainer":
            self.check_portainer_routes(c["Config"]["Labels"])
            mounts = {
                "/data": ("volume", "stacksmith_portainer-data", True),
                "/run/secrets/bootstrap": ("bind", root + "/admin-password", False),
            }
            if self.spec["Logo"] or self.published and self.step == service and self.services[service]["Definition"]["Logo"]:
                mounts["/public/stacksmith.svg"] = ("bind", root + "/stacksmith.svg", False)
            if self.spec["Role"] == "server":
                mounts["/var/run/docker.sock"] = ("bind", "/var/run/docker.sock", True)
        else:
            mounts = {
                "/letsencrypt": ("volume", "stacksmith_traefik-certificates", True),
                "/run/stacksmith": ("bind", "/run/stacksmith", False),
                "/dynamic": ("bind", root + "/dynamic", False),
                "/certs": ("bind", root + "/certs", False),
            }
        self.check_access(c, mounts, {})

    def check_agent_settings(self, c):
        self.check_secret("agent", c)
        mounts = {path: ("bind", path, True) for path in ("/var/run/docker.sock", "/var/lib/docker/volumes")}
        self.check_access(c, mounts, {"9001/tcp": [{"HostIp": "127.0.0.1", "HostPort": "9001"}]})
        network = "stacksmith_management" if self.spec["Role"] == "combined" else "stacksmith_agent"
        if set(c["NetworkSettings"]["Networks"]) != {network}:
            raise Error("Agent private network changed")

    def check_service(self, row):
        name = row["Name"]
        if name == "agent":
            old = self.docker.inspect(AGENT)
            self.identity(row, old)
            self.agent(check=True)
        else:
            self.core_container(name)
            if name == "traefik":
                self.router_health()
            else:
                self.server_version()

    def wait_core(self, image, service="traefik"):
        for _ in range(30):
            try:
                c = self.core_container(service)
                if c["State"]["Running"] and c["Image"] == image:
                    self.check_secret(service, c)
                    if service == "traefik":
                        self.router_health()
                        if self.spec["Role"] != "agent":
                            self.server_version()
                    else:
                        self.server_version(self.services["portainer"]["Target"])
                    return True
            except (Error, OSError, ValueError, KeyError, http.client.HTTPException):
                pass
            time.sleep(2)
        return False

    def recover_agent(self):
        pending = self.state("agent").get("pending")
        if not pending or pending["old_id"] != self.services["agent"]["ContainerID"]:
            raise Error("Unrecognized Agent transaction")
        self.rollback = pending["phase"] != "committed"
        return super().recover_agent()

    def rollback_traefik(self, state):
        self.rollback = True
        return super().rollback_traefik(state)

    def clean_images(self, component, repository, current):
        # Keep every image for recovery. Cleanup belongs to the scheduler.
        pass

    def local_image(self, row):
        target = row["Reference"]
        if row["Name"] not in self.spec["Downloads"]:
            # Only a Compose definition changes. Never pull or retag an
            # image just to recreate this one service.
            if not row.get("Definition") or self.docker.image(target)["Id"] != row["ImageID"]:
                raise Error("Current image tag changed after review")
            return target, None, row["ImageID"]
        if row["Name"] == "agent":
            target = "portainer/agent:" + row["Target"]
        reviewed = row["Proposed"]
        pinned = target.split(":", 1)[0] + "@" + reviewed["Manifest"]
        actual = self.docker.image(pinned)["Id"]
        if actual not in (reviewed["Config"], reviewed["Manifest"]):
            raise Error("Downloaded image differs from the reviewed manifest")
        tagged = self.docker.image(target)
        if tagged and tagged["Id"] not in (row["ImageID"], actual):
            raise Error("Another image is using the managed local tag")
        return target, pinned, actual

    def replace_definition(self, row):
        name = row["Name"]
        definition = row["Definition"]
        body = base64.b64decode(definition["Body"], validate=True)
        if hashlib.sha256(body).hexdigest() != definition["Hash"]:
            raise Error("Bundled definition changed")
        directory = Path(self.config["core"]["directory"])
        path = directory / ("traefik.yml" if name == "traefik" else "docker-compose.yml")
        self.check_files()
        old = self.core_container(name)
        self.server_version()
        state = self.state(name)
        # A scheduler can roll back an image only if config_hash matches.
        # No single hash is safe for an interrupted definition migration.
        state["pending"] = {"phase": "definition", "config_hash": None,
                            "old_file": row["FileHash"], "new_file": definition["Hash"],
                            "old_image": old["Image"], "new_image": self.docker.expected}
        self.save(name, state)
        self.check_files()
        self.core_container(name)
        self.check_tag()
        if name == "portainer":
            self.require_backup()
        self.editing = True
        if definition["Logo"]:
            publish(directory / "stacksmith.svg", base64.b64decode(definition["Logo"], validate=True))
        publish(path, body, row["FileHash"])
        self.published = True
        self.check_files()
        if self.core_hash(name) != definition["ConfigHash"]:
            raise Error("Published settings differ from the review")
        self.identity(row, self.docker.inspect("stacksmith_" + name))
        self.compose("up", "-d", "--no-deps", "--pull", "never", name)
        if (not self.wait_core(self.docker.expected, name)
                or self.core_container(name)["Id"] == old["Id"]):
            raise Error("Service replacement unconfirmed")
        self.check_files()
        if self.docker.expected != old["Image"] or not state.get("previous_image"):
            self.remember_previous(name, old["Image"])
        state = self.state(name)
        state.pop("pending")
        self.save(name, state)

    def replace(self, row):
        if self.step == "agent" and self.server_version() != row["Target"]:
            raise Error("The Server is not at the reviewed Agent version")
        if self.step == "portainer":
            self.require_backup()
        target, pinned, actual = self.local_image(row)
        self.docker.ref, self.docker.expected = target, actual
        # Preserve Compose's managed tag and service hash. Only the reviewed
        # local digest is tagged. Compose cannot pull or build another image.
        if pinned:
            command(["docker", "image", "tag", pinned, target])
        self.check_tag()
        if self.step == "agent":
            self.agent()
        elif row.get("Definition"):
            self.replace_definition(row)
        else:
            self.core_update(self.step)
        if self.state(self.step).get("pending"):
            raise Error("Recovery pending")

    def execute(self, step):
        for name in ("portainer", "agent", "traefik"):
            if "pending" in self.state(name) or (self.root / (name + ".new")).exists():
                return "blocked"
        if self.docker.inspect(BACKUP, missing=True):
            return "blocked"
        if step in ("check", "prepared"):
            try:
                self.check_files()
            except Exception:
                return "settings"
            for row in self.services.values():
                try:
                    self.check_service(row)
                    if step == "prepared" and (row["Name"] in self.spec["Downloads"] or row.get("Definition")):
                        self.local_image(row)
                except Exception:
                    return row["Name"]
            try:
                self.check_files()
            except Exception:
                return "settings"
            return "ready"
        self.step = step
        row = self.services[step]
        try:
            self.check_files()
            for checked in self.services.values():
                self.check_service(checked)
                if checked["Name"] == step:
                    break
            self.replace(row)
        except BackupExpired:
            if step == "portainer" and not self.replacing and self.cancel_server_start():
                return "backup-expired"
            return "unconfirmed"
        except Exception:
            if self.rollback and "pending" not in self.state(step):
                # The original updater raises even after a verified rollback.
                # The parent also checks the original image before reporting it.
                return "restored"
            return "unconfirmed"
        return "changed"


def run_upgrade(spec, step, root):
    def interrupt(signum, frame):
        raise Error("Upgrade interrupted")
    signal.signal(signal.SIGTERM, interrupt)
    os.umask(0o077)
    if sys.version_info < (3, 10) or os.geteuid() != 0:
        raise SystemExit(1)
    try:
        print(LocalUpgrade(spec, root).execute(step), flush=True)
    except Exception:
        # Never expose a credential, Docker configuration or raw traceback.
        raise SystemExit(1) from None
