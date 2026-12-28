"""Exercise read-only work checks inside cli-release.py's disposable container."""

import fcntl
import hashlib
import json
import os
from pathlib import Path
import runpy
import socket
import subprocess


def run(case):
    if (Path(__file__) != Path("/fixture/work.py") or not Path("/.dockerenv").exists()
            or os.geteuid() != 0):
        raise RuntimeError("requires the empty release-test container")
    live = Path("/usr/local/bin/stacksmith")
    state = Path("/var/lib/stacksmith")
    maintenance = Path("/var/lib/stacksmith-maintenance")
    plans = state / "plans"
    journal = state / "operations.jsonl"

    def snapshot():
        files = {}
        for root in (state, maintenance):
            if not root.exists():
                continue
            for path in (root, *root.rglob("*")):
                info = path.lstat()
                files[path] = (info.st_ino, info.st_mode, info.st_mtime_ns,
                               path.read_bytes() if path.is_file() and not path.is_symlink() else None)
        return files

    def read(*args, code=0):
        before = snapshot()
        results = []
        for mode in (["--json"], []):
            def once():
                p = subprocess.run([live, *mode, "work", *args], capture_output=True, text=True,
                                   stdin=subprocess.DEVNULL, timeout=15)
                case.assertEqual((p.returncode, p.stderr), (code, ""), p)
                case.assertNotIn("private-fixture", p.stdout)
                case.assertNotIn("\x1b", p.stdout)
                return p.stdout
            output = once()
            case.assertEqual(output, once())
            results.append(output)
        case.assertEqual(before, snapshot())
        data = json.loads(results[0])
        case.assertEqual(data["schemaVersion"], 1)
        return data, results[1]

    def private(path, contents):
        path.write_text(contents)
        path.chmod(0o600)

    case.install()
    initial, _ = read()
    case.assertEqual((initial["items"], initial["state"]), ([], "absent"))
    case.assertTrue(read("removal")[0]["localChecksPassed"])
    case.assertFalse(state.exists(), "a first read must not create private state")

    # Start over with only the host name. No ID or previous transcript.
    original = case.plan()
    summary, text = read()
    item, = summary["items"]
    case.assertEqual((item["id"], item["status"]), (original, "unused"))
    case.assertNotIn("impact", item)
    case.assertIn("\n" + original + "\n", text)
    saved = json.loads((plans / (original + ".json")).read_text())
    detail, text = read(item["id"])
    case.assertEqual(detail["items"][0]["impact"], saved["impact"])
    case.assertEqual(detail["items"][0]["expires"], saved["expires"])
    case.assertNotIn("apply --plan", text)
    case.assertNotIn("Decision", text)
    missing = "b" * 64
    case.assertNotIn(missing, case.cli("apply", "--plan", missing, ok=False)["error"]["message"])

    # A moved state directory is indistinguishable from a fresh host at
    # this location. Unsafe permissions or a link are different evidence.
    moved = state.with_name("stacksmith-work-fixture")
    state.rename(moved)
    try:
        detail, text = read()
        case.assertEqual(detail["state"], "absent")
        case.assertIn("locate the original state", " ".join(text.split()))
        state.symlink_to(moved, target_is_directory=True)
        detail, text = read(code=2)
        case.assertEqual(detail["state"], "unavailable")
        case.assertNotIn(original, text)
        case.assertFalse(read("removal", code=2)[0]["localChecksPassed"])
    finally:
        if state.is_symlink():
            state.unlink()
        moved.rename(state)
    state.chmod(0o755)
    try:
        case.assertEqual(read(code=2)[0]["state"], "unavailable")
    finally:
        state.chmod(0o700)

    terminal = runpy.run_path("/fixture/terminal.py")["Terminal"]
    before = snapshot()
    for width in (44, 80):
        with terminal([live], {"TERM": "dumb", "PATH": "/usr/local/bin:/usr/bin:/bin"}, width) as term:
            term.expect("> ")
            term.send("13\n")
            case.assertIn(original, term.expect("> "))
            term.send("1\n")
            review = term.expect("Choose [1]")
            case.assertIn("Original plan", review)
            case.assertIn(original, review)
            case.assertNotIn("Decision", review)
            term.send("13\n")
            term.expect("> ")
            term.send("r\n")
            case.assertIn("Confirmed blockers", term.expect("Choose [1]"))
            term.send("q\n")
            term.finish()
    case.assertEqual(before, snapshot())

    # A valid older plan expires without editing or deleting the live plan.
    expired = dict(saved, id="", created="2020-01-01T00:00:00Z", expires="2020-01-01T00:15:00Z")
    canonical = json.dumps(expired, separators=(",", ":"), ensure_ascii=False)
    for ch in "<>&":
        canonical = canonical.replace(ch, f"\\u{ord(ch):04x}")
    expired["id"] = hashlib.sha256(canonical.encode()).hexdigest()
    private(plans / (expired["id"] + ".json"), json.dumps(expired))
    detail, text = read(expired["id"])
    case.assertEqual(detail["items"][0]["status"], "expired")
    case.assertNotIn("apply --plan", text)

    # A pending plan must not hide a service dependency or missing evidence.
    unit = Path("/etc/systemd/system/stacksmith-observer.timer")
    sock = Path("/run/stacksmith/docker.sock")
    unit.parent.mkdir(parents=True, exist_ok=True)
    sock.parent.mkdir(parents=True, exist_ok=True)
    maintenance.mkdir(exist_ok=True)
    extras = {
        unit: "private-fixture",
        state / "rollout.json": '{"schemaVersion":1,"status":"approval-required"}',
        maintenance / "agent.json": '{"pending":{"private-fixture":true}}',
        maintenance / "traefik.json": "invalid private-fixture",
    }
    with socket.socket(socket.AF_UNIX, socket.SOCK_STREAM) as listener:
        listener.bind(str(sock))
        try:
            for path, content in extras.items():
                case.assertFalse(path.exists())
                private(path, content)
            checks, text = read("removal", code=2)
            case.assertFalse(checks["localChecksPassed"])
            for wanted in (original, unit.name, "filter socket", "unfinished rollout", "agent maintenance journal"):
                case.assertIn(wanted, " ".join(checks["blockers"]))
                case.assertIn(wanted, text)
            blocked = case.cli("uninstall", "cli", ok=False)["error"]["message"]
            for wanted in (original, unit.name, "filter socket", "unfinished rollout", "agent maintenance journal"):
                case.assertIn(wanted, blocked)
            case.assertIn("traefik maintenance journal", " ".join(checks["unavailable"]))
            case.assertIn("fleet callers", " ".join(checks["externalReview"]))
            case.assertNotIn(expired["id"], text)
            with (state / "lock").open("rb") as lock:
                fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
                checks, _ = read("removal", code=2)
                case.assertIn("busy", " ".join(checks["unavailable"]))
                case.assertIn(unit.name, " ".join(checks["blockers"]))
        finally:
            sock.unlink()
            for path in extras:
                path.unlink(missing_ok=True)

    # Lose the receipt after a real fixture update. A new process must
    # distinguish saved completion, a failed receipt and both crash windows.
    stale = case.plan()
    case.assertEqual(case.cli("apply", "--plan", original)["status"], "applied")
    details, text = read(stale)
    case.assertEqual(details["items"][0]["status"], "unused")
    case.assertNotIn("apply --plan", text)
    details, text = read(original)
    case.assertEqual(details["items"][0]["status"], "applied")
    case.assertNotIn("apply --plan", text)
    first, final = journal.read_bytes().splitlines(keepends=True)
    journal.write_bytes(first + final.replace(b'"applied"', b'"failed"'))
    details, text = read(original)
    case.assertEqual(details["items"][0]["status"], "failed")
    case.assertIn("may have changed", text)
    journal.write_bytes(first)
    details, text = read(original, code=2)
    case.assertEqual(details["items"][0]["journal"], "started")
    case.assertNotIn("apply --plan", text)
    journal.unlink()
    details, _ = read(original, code=2)
    case.assertEqual((details["items"][0]["status"], details["items"][0]["journal"]),
                     ("uncertain", "absent"))
    private(journal, (first + final + final).decode())
    details, _ = read(original, code=2)
    case.assertEqual(details["items"][0]["journal"], "conflict")
    case.cli("uninstall", "cli", "--reconciled", original, ok=False)
    journal.write_bytes(first + final)
    marker = plans / (original + ".used")
    marker.rename(marker.with_suffix(".saved"))
    details, _ = read(original, code=2)
    case.assertEqual(details["items"][0]["marker"], "absent")
    case.assertIn("already recorded", case.cli("apply", "--plan", original, ok=False)["error"]["message"])
    case.assertFalse(read("removal", code=2)[0]["localChecksPassed"])
    marker.with_suffix(".saved").rename(marker)
    checks, _ = read("removal", code=2)
    case.assertEqual(len(checks["blockers"]), 1)
    case.assertIn(stale, checks["blockers"][0])
    case.assertEqual(checks["unavailable"], [])
