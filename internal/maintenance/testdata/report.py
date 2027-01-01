"""Exercise the embedded manual updater with synthetic Docker and journals."""
import contextlib
import hashlib
import io
import json
import sys
from types import ModuleType
from unittest.mock import Mock, patch

if sys.platform == "win32":
    sys.modules["fcntl"] = ModuleType("fcntl")
p = ModuleType("report")
exec(compile(sys.stdin.read(), "report", "exec"), vars(p))
assert p.Updater is p.ReportingUpdater
service = "portainer" if p.BACKED_UP_IMAGE else "traefik"
names = ["portainer"] if p.BACKED_UP_IMAGE else ["traefik", "agent"]
assert set(p.EXPECTED_SERVICES) == set(names)


def run(changes, *, expected_error=None):
    docker = Mock()
    records = {}
    journal = {}
    versions = {}
    started = []
    for name in names:
        ident, image = p.EXPECTED_SERVICES[name]
        versions[name] = "1.2.3"
        records[name] = {"Id": ident, "Image": image, "State": {"Running": True, "StartedAt": "original"},
                         "Config": {"Image": name + ":latest", "Env": ["AGENT_SECRET=hidden"],
                                    "Labels": {"org.opencontainers.image.version": "v1.2.3"}}}
        if name == "agent":
            records[name]["Config"]["Image"] = "portainer/agent:1.2.3"
    docker.inspect.side_effect = lambda name, **kwargs: (
        None if name == p.BACKUP else records["agent" if name == p.AGENT else name.removeprefix("stacksmith_")])
    docker.image.side_effect = lambda ref: next({"Id": r["Image"]} for r in records.values() if r["Config"]["Image"] == ref)
    u = object.__new__(p.Updater)
    u.docker = docker
    u.state = lambda name: journal.get(name, {})
    u.server_version = lambda: versions["portainer"]
    u.root = Mock()
    u.root.__truediv__ = lambda _, name: Mock(exists=Mock(return_value=False))

    def execute(name, **kwargs):
        started.append(name)
        change = changes.get(name, "")
        c = records[name]
        if change == "error":
            raise p.Error("not for display")
        if change in ("expired-offline", "error-offline", "offline"):
            u.server_version = Mock(side_effect=OSError("not for display"))
            if change == "expired-offline":
                with patch.object(p.time, "time_ns", return_value=2**63):
                    u.require_backup()
            if change == "error-offline":
                raise p.Error("not for display")
            return
        if change == "unchanged":
            return
        if change in ("restart", "lost-start"):
            c["State"]["StartedAt"] = "external" if change == "restart" else ""
            return
        if change == "private":
            c["Config"]["Labels"]["org.opencontainers.image.version"] = "hidden"
            return
        if change == "pending":
            journal[name] = {"pending": {"private": "hidden"}}
            raise p.Error("not for display")
        c["Id"] = "new"
        c["Image"] = "new-image"
        if change != "same-version":
            versions[name] = "1.2.4"
            if name == "agent":
                c["Config"]["Image"] = "portainer/agent:1.2.4"
            else:
                c["Config"]["Labels"]["org.opencontainers.image.version"] = "v1.2.4"
        if change == "lost":
            raise p.Error("not for display")

    if changes.get(service) == "drift":
        records[service]["Id"] = "foreign"
    if changes.get(service) == "missing-start":
        records[service]["State"]["StartedAt"] = ""
    if changes.get(service) == "pending-before":
        journal[service] = {"pending": {"private": "hidden"}}
    u.config = {"status_url": "https://admin.example.test/api/status", "core": {}}
    raw = json.dumps(u.config).encode()
    digest = hashlib.sha256(raw).hexdigest()
    if changes.get(service) == "settings":
        raw += b" "
    result = io.StringIO()
    failure = None
    with (patch.object(p.CoreUpdater, "core_update", side_effect=execute),
          patch.object(p.CoreUpdater, "agent", side_effect=lambda **kw: execute("agent")),
          patch.object(p, "SETTINGS_DIGEST", digest),
          patch.object(p.Path, "read_bytes", return_value=raw),
          contextlib.redirect_stdout(result)):
        try:
            u.run()
        except (p.Error, SystemExit, OSError) as exc:
            failure = exc
    if expected_error:
        u.server_version.assert_called_once_with()
        assert isinstance(failure, expected_error), failure
        if expected_error is SystemExit:
            assert failure.code == 79
    else:
        assert failure is None or isinstance(failure, p.Error), failure
    text = result.getvalue()
    assert "hidden" not in text and "not for display" not in text
    assert all(c[0] not in text and c[1] not in text for c in p.EXPECTED_SERVICES.values())
    return [json.loads(line) for line in text.splitlines()], started


rows, calls = run({service: "unchanged"})
assert calls == names and rows[0]["status"] == "current" and rows[0]["restart"] == "no"
assert all(r["previousVersion"] == "1.2.3" for r in rows)
if service == "portainer":
    for change, error in (("expired-offline", SystemExit), ("error-offline", p.Error), ("offline", OSError)):
        rows, calls = run({service: change}, expected_error=error)
        assert calls == [service]
        assert rows == [{"component": service, "status": "unconfirmed", "restart": "unknown",
                         "previousVersion": "1.2.3"}]
if "agent" in names:
    assert rows[1]["status"] == "changed" and rows[1]["version"] == "1.2.4"
    rows, _ = run({"agent": "lost"})
    assert [r["status"] for r in rows] == ["changed", "unconfirmed"]
    rows, _ = run({service: "private"})
    assert rows[0]["status"] == "unconfirmed"
rows, _ = run({service: "same-version"})
assert rows[0]["status"] == "changed" and rows[0]["restart"] == "yes" and rows[0]["imageChanged"]
assert rows[0]["version"] == "1.2.3"
rows, _ = run({})
assert all(r["version"] == "1.2.4" for r in rows)
rows, _ = run({service: "error"})
assert len(rows) == 1 and rows[0]["status"] == "failed" and rows[0]["restart"] == "no"
for change in ("drift", "missing-start", "restart", "lost-start", "pending", "lost"):
    rows, calls = run({service: change})
    assert len(rows) == 1 and rows[0]["status"] == "unconfirmed" and rows[0]["restart"] == "unknown"
    assert calls == ([] if change in ("drift", "missing-start") else [service])
for change in ("settings", "pending-before"):
    rows, calls = run({service: change})
    assert not rows and not calls
