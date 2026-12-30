"""One read-only observation over Tailscale SSH. No remote installation.
Emit a minimal projection. Do not read application env files, container
environments, command lines, credentials, log bodies, or raw inspection JSON.
"""
import hashlib
import json
import os
import platform
import posixpath
import stat
import subprocess

ENV = {"PATH": "/usr/sbin:/usr/bin:/sbin:/bin", "LC_ALL": "C", "TZ": "UTC", "SYSTEMD_COLORS": "0",
       "DOCKER_HOST": "unix:///var/run/docker.sock", "DOCKER_CONFIG": "/nonexistent"}


def run(name, *args):
    p = subprocess.run(["/usr/bin/" + name, *args], env=ENV, cwd="/",
                       stdin=subprocess.DEVNULL, capture_output=True, timeout=12)
    if p.returncode or len(p.stdout) > 4 * 1024 * 1024:
        raise ValueError
    return p.stdout.decode().strip()


def read(path):
    with os.fdopen(os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK), "rb") as f:
        s = os.fstat(f.fileno())
        if not stat.S_ISREG(s.st_mode) or s.st_mode & 0o022 or s.st_uid or s.st_size > 2 << 20:
            raise ValueError
        return f.read(2 << 20)


def rows():
    ids = sorted(run("docker", "ps", "-aq", "--no-trunc").splitlines())
    if len(ids) > 1024 or not all(len(i) == 64 and i.isalnum() for i in ids):
        raise ValueError
    return ids


# The Docker client renders only the selected attributes. Inspecting all
# labels or returning .Config or .State would include unrelated private data.
template = '{"Id":{{json .Id}},"Name":{{json .Name}},"Image":{{json .Image}},' + \
    '"State":{"Status":{{json .State.Status}}{{with index .State "Health"}},"Health":{"Status":{{json .Status}}}{{end}}},' + \
    '"HostConfig":{"NetworkMode":{{json .HostConfig.NetworkMode}},"CapAdd":{{json .HostConfig.CapAdd}},' + \
    '"ReadonlyRootfs":{{json .HostConfig.ReadonlyRootfs}},"Privileged":{{json .HostConfig.Privileged}},' + \
    '"PortBindings":{{json .HostConfig.PortBindings}}},' + \
    '"NetworkSettings":{"Ports":{{json .NetworkSettings.Ports}},"Networks":{ ' + \
    '{{range $k,$v := .NetworkSettings.Networks}}{{json $k}}:{},{{end}}"_":{}}},' + \
    '"Mounts":[{{range .Mounts}}{"Type":{{json .Type}},"Name":{{json (index . "Name")}},"RW":{{json .RW}},' + \
    '"Source":{{json .Source}},"Destination":{{json .Destination}}},{{end}}{}],' + \
    '"Config":{"Image":{{json .Config.Image}},"Labels":{'
for key in ["com.docker.compose.project", "com.docker.compose.service", "com.docker.compose.config-hash",
            "io.stacksmith.managed", "traefik.http.routers.traefik-dashboard.service",
            "traefik.http.routers.traefik-dashboard.middlewares"]:
    template += json.dumps(key) + ':{{json (index .Config.Labels "' + key + '")}},'
template += '"com.docker.compose.project.working_dir":{{json (index .Config.Labels "com.docker.compose.project.working_dir")}}}}}'

out = {"host": platform.node(), "arch": platform.machine(), "os": platform.system().lower()}
try:
    ids = rows()
    containers = []
    for start in range(0, len(ids), 32):
        lines = run("docker", "inspect", "--type", "container", "--format", template, *ids[start:start+32])
        for line in lines.splitlines():
            item = json.loads(line)
            item["NetworkSettings"]["Networks"].pop("_")
            for m in item["Mounts"]:
                # Export only canonical risk markers, never arbitrary host paths.
                source = posixpath.normpath(m.pop("Source", ""))
                if source in ("/", "/run", "/var", "/var/run"):
                    m["Source"] = source
                elif source.endswith("/docker.sock"):
                    m["Source"] = "/docker.sock"
                if posixpath.normpath(m.pop("Destination", "")).endswith("/docker.sock"):
                    m["Destination"] = "/docker.sock"
            labels = item["Config"]["Labels"]
            k = "com.docker.compose.project.working_dir"
            labels[k] = "/data/compose/" if (labels[k] or "").startswith("/data/compose/") else ""
            containers.append(item)
    if sorted(i["Id"] for i in containers) == rows() == ids:
        out["containers"] = containers
except (ValueError, OSError, subprocess.SubprocessError, KeyError):
    pass

for unit, fields in [("timer", "LoadState,UnitFileState,ActiveState,TimersCalendar,RandomizedDelayUSec,"
                               "NextElapseUSecRealtime,NextElapseUSecMonotonic"),
                     ("service", "LoadState,ActiveState,Result,ExecMainExitTimestampMonotonic")]:
    try:
        out[unit] = run("systemctl", "show", "--no-pager", "--all", "--property=" + fields,
                        "stacksmith-maintenance." + unit)
    except (ValueError, OSError, subprocess.SubprocessError):
        pass
try:
    out["script"] = hashlib.sha256(read("/usr/local/libexec/stacksmith-maintenance.py")).hexdigest()
except FileNotFoundError:
    out["script"] = "absent"
except (ValueError, OSError):
    pass
try:
    from urllib.parse import urlsplit
    cfg = json.loads(read("/etc/stacksmith-maintenance.json"))
    u = urlsplit(cfg["status_url"])
    if u.scheme == "https" and u.path == "/api/status" and u.hostname and not (u.query or u.fragment or u.username or u.password):
        out["config"] = {"status_url": u.geturl()}
        if "core" in cfg:
            c = cfg["core"]
            out["config"]["core"] = {"project": c["project"], "directory": "/redacted",
                                     "files": ["/redacted"], "portainer_without_backup": c.get("portainer_without_backup", False)}
            paths = [c["directory"], *c["files"]]
            out["protected"] = all(not ((s := os.lstat(p)).st_mode & 0o022 or s.st_uid or stat.S_ISLNK(s.st_mode)) for p in paths)
except FileNotFoundError:
    if "config" not in out:
        out["absent"] = True
except (KeyError, ValueError, OSError):
    pass
try:
    status = json.loads(run("tailscale", "status", "--json", "--peers=false"))
    out["tailscale"] = {k: status[k] for k in ("BackendState", "TailscaleIPs")}
    serve = json.loads(run("tailscale", "serve", "status", "--json"))
    if not isinstance(serve, dict) or serve.keys() - {"TCP", "AllowFunnel", "Web"}:
        raise ValueError
    out["serve"] = {"TCP": {k: {"TCPForward": "127.0.0.1:9001" if v.get("TCPForward") == "127.0.0.1:9001" else "",
                               "TerminateTLS": "on" if v.get("TerminateTLS") else ""} for k, v in serve.get("TCP", {}).items()},
                    "AllowFunnel": {"local:9001": any(v for k, v in serve.get("AllowFunnel", {}).items() if k.endswith(":9001"))}}
except (KeyError, ValueError, OSError, subprocess.SubprocessError, AttributeError, TypeError):
    pass
print(json.dumps(out, separators=(",", ":")))
