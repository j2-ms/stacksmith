"""Resolve one immutable CLI prerelease. Read scripts/start --resolve on stdin.

Discovery never executes downloaded code. After --download-all has checked
every signature, repeat with that directory to bind the actual files.
"""

import base64
import hashlib
import json
from pathlib import Path
import re
import subprocess
import sys


API = "https://api.github.com/repos/j2-ms/stacksmith/"
VERSION = re.compile(r"v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)")
SHA = re.compile("[0-9a-f]{40}")
FILES = {"LICENSE", "NOTICE", "install.sh", "SHA256SUMS",
         "stacksmith-linux-amd64", "stacksmith-linux-arm64"}
ASSETS = FILES | {name + ".sigstore.json" for name in FILES}


def require(condition):
    if not condition:
        raise ValueError


def unique(pairs):
    fields = dict(pairs)
    require(len(fields) == len(pairs))
    return fields


def get(path):
    result = subprocess.run([
        "curl", "-q", "--proto", "=https", "--fail", "--silent",
        "--connect-timeout", "10", "--max-time", "20", "--max-filesize", "8388608",
        "--header", "Accept: application/vnd.github+json", "--header", "Cache-Control: no-cache",
        "--write-out", "\n%{http_code}", API + path,
    ], check=True, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL)
    body, _, status = result.stdout.rpartition(b"\n")
    require(status == b"200" and len(body) <= 8388608)
    return json.loads(body.decode("utf-8"), object_pairs_hook=unique)


def version(tag):
    match = VERSION.fullmatch(tag)
    require(match and len(tag) <= 64)
    return tuple(map(int, match.groups()))


def positive(number):
    return type(number) is int and 0 < number < 10**20


def published(tag, commit):
    # A strict pin selects its own revision. Never let a numeric prerelease
    # use this route to skip the trial and recovery checks.
    version(tag)
    require(SHA.fullmatch(commit))
    row = get("releases/tags/" + tag)
    require(row["tag_name"] == tag and row["target_commitish"] in ("main", commit))
    require(row["draft"] is False and row["prerelease"] is False and positive(row["id"]))
    require(re.fullmatch(r"[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z", row["published_at"]))
    return row["id"]


def releases(tag, stable, stable_id):
    # A newer published prerelease supersedes this trial too. Never select
    # another tag automatically, even if the requested one was withdrawn.
    seen, ids = {}, set()
    for page in range(1, 11):
        rows = get("releases?per_page=100&page=" + str(page))
        require(type(rows) is list and len(rows) <= 100)
        for row in rows:
            if row["draft"] is True:
                continue
            require(row["draft"] is False and type(row["prerelease"]) is bool)
            name, key = row["tag_name"], row["id"]
            require(positive(key) and name not in seen and key not in ids)
            require(version(name) <= version(tag if row["prerelease"] else stable))
            seen[name] = row
            ids.add(key)
        if len(rows) < 100:
            break
    else:
        raise ValueError
    require(seen[stable]["id"] == stable_id and not seen[stable]["prerelease"] and
            seen[stable]["immutable"] is True)
    release = seen[tag]
    require(release["prerelease"] and release["immutable"] is True)
    require(re.fullmatch(r"[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z", release["published_at"]))
    return release


def source(tag, stable):
    heads = get("git/matching-refs/heads/" + tag)
    branch = "refs/heads/" + tag
    require(type(heads) is list and all(h["ref"].startswith(branch) and h["ref"] != branch for h in heads))
    ref = get("git/ref/tags/" + tag)
    require(ref["ref"] == "refs/tags/" + tag)
    obj = ref["object"]
    tag_object = obj["sha"]
    require(SHA.fullmatch(tag_object))
    if obj["type"] == "tag":
        annotation = get("git/tags/" + tag_object)
        require(annotation["sha"] == tag_object and annotation["tag"] == tag and
                annotation["verification"]["verified"] is True)
        obj = annotation["object"]
    commit = obj["sha"]
    require(obj["type"] == "commit" and SHA.fullmatch(commit))
    require(get("branches/main")["commit"]["sha"] == commit)
    # The signed workflow revision names the compatibility declaration.
    # Mutable release notes cannot promise a safe rollback.
    path = ".github/trial-base"
    base = get("contents/" + path + "?ref=" + commit)
    require(base["type"] == "file" and base["path"] == path and base["encoding"] == "base64")
    require(base64.b64decode(base["content"].replace("\n", ""), validate=True) == (stable + "\n").encode())
    return commit, tag_object


def assets(rows, directory):
    require(type(rows) is list and len(rows) == len(ASSETS) and {row["name"] for row in rows} == ASSETS)
    require(len({row["id"] for row in rows}) == len(rows))
    if directory is not None:
        require(not directory.is_symlink() and {path.name for path in directory.iterdir()} == ASSETS)
    result = []
    for row in sorted(rows, key=lambda item: item["name"]):
        require(row["state"] == "uploaded" and positive(row["id"]) and positive(row["size"]))
        require(re.fullmatch("sha256:[0-9a-f]{64}", row["digest"]))
        if directory is not None:
            path = directory / row["name"]
            require(not path.is_symlink() and path.is_file() and path.stat().st_size == row["size"])
            digest = hashlib.sha256()
            with path.open("rb") as stream:
                for block in iter(lambda: stream.read(1 << 20), b""):
                    digest.update(block)
            require("sha256:" + digest.hexdigest() == row["digest"])
        result.append({key: row[key] for key in ("id", "name", "size", "digest")})
    return result


def resolve(tag, selection, directory=None):
    match = re.fullmatch(r"([0-9v.]{1,64}) ([0-9a-f]{40}) ([1-9][0-9]{0,19}) ([0-9a-f]{40})\n", selection)
    require(match)
    stable, stable_commit, stable_id, stable_object = match.groups()
    require(version(tag) > version(stable) >= (0, 6, 0))
    row = releases(tag, stable, int(stable_id))
    commit, tag_object = source(tag, stable)
    require(row["target_commitish"] in ("main", commit))
    return dict(tag=tag, commit=commit, releaseID=row["id"], tagObject=tag_object,
                publishedAt=row["published_at"], assets=assets(row["assets"], directory),
                stable=stable, stableCommit=stable_commit, stableReleaseID=int(stable_id),
                stableTagObject=stable_object)


if __name__ == "__main__":
    try:
        if len(sys.argv) == 4 and sys.argv[1] == "--published":
            print(published(sys.argv[2], sys.argv[3]))
        else:
            require(len(sys.argv) in (3, 4) and sys.argv[1] == "--resolve")
            record = resolve(sys.argv[2], sys.stdin.read(256), Path(sys.argv[3]) if len(sys.argv) == 4 else None)
            print(json.dumps(record, sort_keys=True, separators=(",", ":")))
    except (OSError, subprocess.SubprocessError):
        sys.exit("Cannot read the candidate. Check the files, GitHub API access and rate limits.")
    except (ValueError, KeyError, TypeError, AttributeError, RecursionError, OverflowError):
        sys.exit("Cannot confirm one compatible, current, immutable candidate and all its assets.")
