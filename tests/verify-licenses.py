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
modules = {
    "go.yaml.in/yaml/v3": ("LICENSE", "NOTICE"),
    "golang.org/x/text": ("LICENSE", "PATENTS"),
    "github.com/j2-ms/cli": (),
}
template = "{{with .Module}}{{if not .Main}}{{.Path}}{{end}}{{end}}"
for arch in ("amd64", "arm64"):
    deps = go("list", "-deps", "-f", template, "./cmd/stacksmith",
              GOOS="linux", GOARCH=arch, CGO_ENABLED="0")
    if set(deps.splitlines()) != set(modules):
        raise SystemExit(f"Review third-party modules for linux/{arch}: {deps}")

for module, names in modules.items():
    info = json.loads(go("list", "-m", "-json", module))
    if "Replace" in info:
        raise SystemExit(f"Review NOTICE for the replacement of {module}")
    require(f"({module} {info['Version']})".encode(), module)
    directory = Path(info["Dir"])
    for name in names:
        require((directory / name).read_bytes(), f"{module} {name}")
    if module == "github.com/j2-ms/cli":
        # The reviewed release has no separate license or notice files.
        # Recheck the source and terms before adopting another revision.
        if info["Version"] != "v0.1.0" or any(directory.glob("LICENSE*")) or any(directory.glob("NOTICE*")):
            raise SystemExit("Review shared CLI sources and notices before updating the pin")
        require(b"https://github.com/j2-ms/cli/tree/6a688eef0b12f0db40d58f7c10e37f4f5bae815b", module)
