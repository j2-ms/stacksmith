# Applied only to a manual invocation. The installed timer remains unchanged.
# Emit one small, validated result per service while the updater lock is held.
from contextlib import suppress
import hashlib


def log(message):
    # Never mix child diagnostics into the result stream.
    pass


class ReportingUpdater(Updater):
    def run(self, *, check=False):
        raw = Path("/etc/stacksmith-maintenance.json").read_bytes()
        if (hashlib.sha256(raw).hexdigest() != SETTINGS_DIGEST or json.loads(raw) != self.config
                or any("pending" in self.state(name) or (self.root / (name + ".new")).exists()
                       for name in ("portainer", "traefik", "agent"))
                or self.docker.inspect(BACKUP, missing=True)):
            raise Error("maintenance settings or recovery state changed")
        super().run(check=check)

    def observe(self, name):
        c = self.docker.inspect(AGENT if name == "agent" else "stacksmith_" + name)
        if not c["State"]["Running"] or not c["Id"] or not c["Image"]:
            raise Error("service identity unavailable")
        ref = c["Config"]["Image"]
        if name == "agent":
            version = ref.removeprefix("portainer/agent:")
        elif name == "portainer":
            version = self.server_version()
        else:
            labels = c["Config"].get("Labels") or {}
            version = labels.get("org.opencontainers.image.version", "").removeprefix("v")
        if not isinstance(version, str) or not re.fullmatch(r"(0|[1-9][0-9]{0,7})([.](0|[1-9][0-9]{0,7})){2}", version):
            version = ""
        return c["Id"], c["Image"], c["State"]["StartedAt"], version, ref

    def settled_service(self, name):
        new = self.observe(name)
        if (not new[2] or "pending" in self.state(name)
                or (self.root / (name + ".new")).exists()):
            raise Error("service outcome not confirmed")
        return new

    def record(self, name, update):
        row = {"component": name, "status": "unconfirmed", "restart": "unknown"}
        try:
            old = self.observe(name)
            if (not old[2] or [old[0], old[1]] != EXPECTED_SERVICES.get(name)):
                raise Error("service changed since review")
            row["previousVersion"] = old[3]
            try:
                update()
            except BaseException:
                # Try to confirm a failed update without masking its cause,
                # including the dedicated backup-expiry exit.
                with suppress(Exception):
                    new = self.settled_service(name)
                    if old[1] == new[1] and old[3:] == new[3:]:
                        row.update(status="failed", restart="no" if old == new else "yes", version=new[3])
                raise
            new = self.settled_service(name)
            if self.docker.image(new[4])["Id"] == new[1]:
                if old == new:
                    row.update(status="current", restart="no", version=new[3])
                elif old[0] != new[0] and old[1] != new[1]:
                    row.update(status="changed", restart="yes", imageChanged=True, version=new[3])
            if row["status"] == "unconfirmed":
                raise Error("service outcome not confirmed")
        finally:
            print(json.dumps(row, separators=(",", ":")), flush=True)

    def core_update(self, service, *, check=False):
        update = super().core_update
        self.record(service, lambda: update(service, check=check))

    def agent(self, *, check=False):
        update = super().agent
        self.record("agent", lambda: update(check=check))


Updater = ReportingUpdater
