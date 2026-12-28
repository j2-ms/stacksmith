"""Check release inputs against the license and notices before packaging."""

import hashlib
import json
import os
from pathlib import Path
import subprocess


def go(*args, **env):
    return subprocess.check_output(["go", *args], env={**os.environ, **env}, text=True).strip()


notice = Path("NOTICE").read_bytes()


def require(text, source):
    if not text or text not in notice:
        raise SystemExit(f"Review NOTICE for {source}")


# https://www.apache.org/licenses/LICENSE-2.0.txt
apache_sha256 = "cfc7749b96f63bd31c3c42b5c471bf756814053e847c10f3eb003417bc523d30"
if hashlib.sha256(Path("LICENSE").read_bytes()).hexdigest() != apache_sha256:
    raise SystemExit("LICENSE differs from the Apache License, Version 2.0")

version = go("env", "GOVERSION").removeprefix("go")
require(f"(Go {version})".encode(), "the release Go toolchain")
root = Path(go("env", "GOROOT"))
for name in ("LICENSE", "PATENTS"):
    require((root / name).read_bytes(), f"Go {name}")

# Review new dependencies and their terms before adding them to this list.
module = "go.yaml.in/yaml/v3"
template = "{{with .Module}}{{if not .Main}}{{.Path}}{{end}}{{end}}"
for arch in ("amd64", "arm64"):
    deps = go("list", "-deps", "-f", template, "./cmd/stacksmith",
              GOOS="linux", GOARCH=arch, CGO_ENABLED="0")
    if set(deps.splitlines()) != {module}:
        raise SystemExit(f"Review third-party modules for linux/{arch}: {deps}")

yaml = json.loads(go("list", "-m", "-json", module))
if "Replace" in yaml:
    raise SystemExit("Review NOTICE for the replacement YAML module")
require(f"({module} {yaml['Version']})".encode(), module)
for name in ("LICENSE", "NOTICE"):
    require((Path(yaml["Dir"]) / name).read_bytes(), f"{module} {name}")
