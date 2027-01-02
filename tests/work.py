"""Exercise read-only work checks inside cli-release.py's disposable container."""

import fcntl
import hashlib
from itertools import product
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
        installed = live.lstat()
        files = {live: (installed.st_ino, installed.st_mode, installed.st_ctime_ns, installed.st_size)}
        for root in (state, maintenance, Path("/api/requests")):
            if not root.exists():
                continue
            for path in (root, *root.rglob("*")):
                info = path.lstat()
                files[path] = (info.st_ino, info.st_mode, info.st_uid, info.st_gid, info.st_mtime_ns,
                               hashlib.sha256(path.read_bytes()).digest()
                               if path.is_file() and not path.is_symlink() else None)
        return files

    def work(*args, code=0):
        p = subprocess.run([live, "work", *args], capture_output=True, text=True,
                           stdin=subprocess.DEVNULL, timeout=15)
        if any(value in p.stdout + p.stderr for value in ("private-fixture", "example.invalid")):
            case.fail("private fixture value in saved work output")
        case.assertEqual(p.returncode, code, p)
        case.assertNotRegex(p.stdout + p.stderr, r"\x1b|(?m:^> )|\[y/N\]")
        if "--json" in args:
            case.assertEqual(p.stderr, "")
            data = json.loads(p.stdout)
            case.assertEqual(data["schemaVersion"], 1)
            if code == 1:
                case.assertEqual(data["error"]["code"], "operation.failed")
            return data
        case.assertEqual(p.stdout if code == 1 else p.stderr, "")
        text = p.stderr if code == 1 else p.stdout
        case.assertTrue(text.strip())
        case.assertNotIn("apply --plan", text)
        return text

    def read(*args, code=0):
        before = snapshot()
        data = work(*args, "--json", code=code)
        case.assertEqual(data, work(*args, "--json", "--verbose", code=code))
        text = work(*args, code=code)
        case.assertEqual(text, work(*args, code=code))
        full = work(*args, "--verbose", code=code)
        case.assertEqual(before, snapshot())
        if code == 1 or args == ("removal",) or not data["items"]:
            case.assertEqual(text, full)
        elif args:
            item, = data["items"]
            active = item["status"] == "unused"
            for verbose, report in ((False, text), (True, full)):
                outcome, proposal, _ = report.partition("Original plan")
                case.assertIn(item["status"], outcome)
                case.assertEqual(bool(proposal), active or verbose)
                case.assertEqual("work discard" in report, active)
                case.assertEqual("stacksmith resume" in report, active)
                if item["status"] in ("failed", "uncertain"):
                    case.assertIn("Do not replay", " ".join(outcome.split()))
                    case.assertIn("sudo stacksmith-recover", outcome.splitlines())
                    case.assertEqual(report.splitlines().count("sudo stacksmith-recover"), 1)
                    case.assertNotIn("stacksmith doctor", report)
        return data, text

    def private(path, contents):
        path.write_text(contents)
        path.chmod(0o600)

    case.install()
    initial, _ = read()
    case.assertEqual((initial["items"], initial["state"]), ([], "absent"))
    case.assertTrue(read("removal")[0]["localChecksPassed"])
    case.assertFalse(state.exists(), "a first read must not create private state")

    # Start with a genuine, otherwise applicable removal plan. Readers and
    # writers must reject an unsafe lock before touching the saved work.
    removal = case.cli("uninstall", "cli")["id"]
    lock_path = state / "lock"
    for kind in ("visible", "read-only", "owner", "fifo", "link"):
        with case.subTest(lock=kind):
            if kind == "visible":
                lock_path.chmod(0o644)
            elif kind == "read-only":
                lock_path.chmod(0o400)
            elif kind == "owner":
                os.chown(lock_path, 65534, 65534)
            else:
                lock_path.unlink()
                if kind == "fifo":
                    os.mkfifo(lock_path, 0o600)
                else:
                    lock_path.symlink_to(plans / (removal + ".json"))
            try:
                before = snapshot()
                case.assertEqual(read(code=2)[0]["state"], "unavailable")
                checks, _ = read("removal", code=2)
                case.assertFalse(checks["localChecksPassed"])
                case.assertIn("mode 0600", " ".join(checks["unavailable"]))
                for args in (("uninstall", "cli"), ("apply", "--plan", removal)):
                    failure = case.cli(*args, ok=False)
                    case.assertIn("private lock", failure["error"]["message"])
                    case.assertEqual(before, snapshot())
            finally:
                lock_path.unlink()
                private(lock_path, "")
    (plans / (removal + ".json")).unlink()

    # Simulate a coordinator persisting progress during a slow service
    # probe. The final snapshot must include the new blocker.
    systemctl = Path("/usr/bin/systemctl")
    manager = Path("/run/systemd/system")
    rollout = state / "rollout.json"
    case.assertFalse(systemctl.exists() or rollout.exists())
    manager.mkdir(parents=True)
    try:
        systemctl.write_text("""#!/bin/sh
umask 077
test -e /var/lib/stacksmith/rollout.json || echo '{"schemaVersion":1,"status":"approval-required"}' >/var/lib/stacksmith/rollout.json
printf 'LoadState=not-found\\nActiveState=inactive\\n'
""")
        systemctl.chmod(0o755)
        case.assertIn("unfinished rollout", " ".join(work("removal", "--json", code=2)["blockers"]))
        checks, text = read("removal", code=2)
        case.assertNotIn("servicesBlocked", checks)
        case.assertIn("rollout status", " ".join(text.split()))
        case.assertNotIn("uninstall services", text)
    finally:
        systemctl.unlink(missing_ok=True)
        manager.rmdir()
        rollout.unlink(missing_ok=True)

    # Start over with only the host name. No ID or previous transcript.
    original = case.plan()
    summary, text = read()
    item, = summary["items"]
    case.assertEqual((item["id"], item["status"]), (original, "unused"))
    case.assertNotIn("impact", item)
    for field in ("tag", "candidate", "publishedStable"):
        case.assertNotIn(field, item)
    case.assertIn("\n" + original + "\n", text)
    saved = json.loads((plans / (original + ".json")).read_text())
    case.assertIn(saved["request"]["tag"], text)
    detail, text = read(item["id"])
    case.assertEqual(detail["items"][0]["impact"], saved["impact"])
    case.assertEqual(saved["schemaVersion"], 2)
    case.assertEqual(saved["expires"], "0001-01-01T00:00:00Z")
    case.assertNotIn("expires", detail["items"][0])
    case.assertIn("Apply rechecks the host, executable and inputs", " ".join(text.split()))
    case.assertIn("sudo stacksmith work discard " + original, text)
    case.assertIn("stacksmith resume", text)
    case.assertNotIn("Decision", text)
    missing = "b" * 64
    failure, text = read(missing, code=1)
    case.assertIn("no record", failure["error"]["message"])
    case.assertNotIn(missing, text)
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
    env = {"TERM": "dumb", "PATH": "/usr/local/bin:/usr/bin:/bin"}
    with terminal([live, "resume"], env, 80) as term:
        case.assertNotIn(original, term.expect("> "))
        term.send("\n")
        term.finish()
        case.assertNotIn(b"Single-use plan ID", term.transcript[term.stdout])
    for width, flags in product((20, 44, 80), ((), ("--verbose",))):
        with terminal([live, "resume", *flags], env, width) as term:
            choices = term.question()
            case.assertIn("Ready to review", choices)
            case.assertNotIn(original, choices)
            term.send("1\nyes\n")
            review = term.question()
            case.assertIn("Type details for the saved review.", review)
            case.assertIn(saved["request"]["tag"], review)
            case.assertIn("release and signatures from GitHub", review)
            case.assertNotIn("Original plan", review)
            case.assertNotIn(original, review)
            case.assertIn("Enter or n stops here.", review)
            case.assertIn("Recheck on " + saved["host"] + "? [y/N]", review)
            case.assertNotIn("Single-use plan ID", review)
            # The queued yes after either answer must never start a recheck.
            term.send("details\nyes\n")
            detail = term.question()
            case.assertEqual(detail.count("Original plan"), 1)
            case.assertNotIn("Type details for the saved review.", detail)
            case.assertIn(original, detail)
            case.assertNotIn("Approval expiry", detail)
            case.assertNotIn("work discard", detail)
            case.assertIn("Recheck on " + saved["host"] + "? [y/N]", detail)
            case.assertNotIn("Single-use plan ID", detail)
            term.send("\n")
            term.finish()
            case.assertIn("No recheck or change started.", " ".join(term.transcript[term.stdout].decode().split()))
            progress = " ".join(term.transcript[term.stderr].decode().split())
            for phase in ("Checking earlier tasks on", "Reading the saved record on"):
                case.assertEqual(progress.count(phase), int(bool(flags)), progress)
        with terminal([live, "work", "removal", *flags], env, width) as term:
            term.finish()
            checks = " ".join(term.transcript[term.stdout].decode().split())
            case.assertIn("No local blockers", checks)
            case.assertNotIn("Are external callers", checks)
            case.assertNotIn("> ", checks)
    case.assertEqual(before, snapshot())

    def expired_plan(day):
        date = f"2020-01-{day:02d}"
        entry = dict(saved, schemaVersion=1, id="", created=date+"T00:00:00Z", expires=date+"T00:15:00Z")
        canonical = json.dumps(entry, separators=(",", ":"), ensure_ascii=False)
        for ch in "<>&":
            canonical = canonical.replace(ch, f"\\u{ord(ch):04x}")
        entry["id"] = hashlib.sha256(canonical.encode()).hexdigest()
        private(plans / (entry["id"] + ".json"), json.dumps(entry))
        return entry

    # Eleven expired records exceed the recent limit. The active plan
    # stays first, even when the complete report includes older records.
    expired = expired_plan(1)
    extra = [expired_plan(day) for day in range(2, 12)]
    before = snapshot()
    recent = work("--json")
    expanded = work("--json", "--verbose")
    case.assertEqual(len(expanded["items"]), 12)
    case.assertEqual(expanded["items"][-1]["id"], expired["id"])
    case.assertNotIn("omitted", expanded)
    case.assertEqual(recent, dict(expanded, items=expanded["items"][:-1], omitted=1))
    case.assertEqual(recent["items"][0]["id"], original)
    text, full = work(), work("--verbose")
    case.assertIn("1 older record omitted.", text)
    case.assertNotIn(expired["id"], text)
    case.assertIn(expired["id"], full.splitlines())
    case.assertNotIn("older record omitted", full)
    with terminal([live, "resume"], env, 80) as term:
        summary = term.expect("> ")
        case.assertNotIn(original, summary)
        case.assertIn(saved["request"]["tag"], summary)
        case.assertNotIn(expired["id"], summary)
        case.assertNotIn(extra[-1]["id"], summary)
        case.assertEqual(summary.count("expired"), 10)
        case.assertIn("stacksmith resume --verbose", summary)
        term.send("\n")
        term.finish()
    with terminal([live, "resume", "--verbose"], env, 80) as term:
        summary = term.expect("> ")
        case.assertIn("Approval expiry", summary)
        case.assertNotIn(expired["id"], summary)
        case.assertNotIn(original, summary)
        case.assertIn("12. 00:00:00 expired", summary)
        term.send("view 12\n")
        evidence = term.expect("> ")
        case.assertIn(expired["id"], evidence)
        case.assertIn("Original plan", evidence)
        case.assertNotIn("work discard", evidence)
        case.assertNotIn("Ready to review", evidence)
        term.send("list\n")
        case.assertEqual(term.expect("> ").count("expired"), 11)
        term.send("12\n")
        term.finish()
        output = term.transcript[term.stdout].decode()
        case.assertIn("For a fresh review", output)
        case.assertNotIn("Recheck on", output)
        progress = " ".join(term.transcript[term.stderr].decode().split())
        case.assertEqual(progress.count("Checking earlier tasks on"), 1, progress)
        case.assertEqual(progress.count("Reading the saved record on"), 2, progress)
    case.assertEqual(before, snapshot())
    for entry in extra:
        (plans / (entry["id"] + ".json")).unlink()
    detail, text = read(expired["id"])
    case.assertEqual(detail["items"][0]["status"], "expired")
    case.assertIn("For a fresh review", text)
    # A lost session may be older than the approval window. Preserve the
    # warning about earlier attempts even when only one record survived.
    prior = dict(schemaVersion=1, id=expired["id"], host=expired["host"],
                 action="update", target="cli", status="started", time="2020-01-01T00:01:00Z",
                 tag=expired["request"]["tag"], commit=expired["request"]["commit"],
                 previous=expired["impact"]["recovery"].split()[-1])
    for artifact, warning in ((plans / (expired["id"] + ".used"), "already consumed"),
                              (journal, "already recorded")):
        private(artifact, json.dumps(prior) + "\n")
        before = snapshot()
        message = case.cli("apply", "--plan", expired["id"], ok=False)["error"]["message"]
        case.assertIn(warning, message)
        case.assertIn("Do not replay", message)
        case.assertNotIn("fresh plan", message)
        case.assertEqual(before, snapshot())
        artifact.unlink()
    case.assertIn("expired", case.cli("apply", "--plan", expired["id"], ok=False)["error"]["message"])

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
            for wanted in (unit.name, "filter socket", "unfinished rollout", "agent maintenance journal"):
                case.assertIn(wanted, " ".join(checks["blockers"]))
                case.assertIn(wanted, text)
            blocked = case.cli("uninstall", "cli", ok=False)["error"]["message"]
            for wanted in (unit.name, "filter socket", "unfinished rollout", "agent maintenance journal"):
                case.assertIn(wanted, blocked)
            case.assertNotIn(original, blocked)
            case.assertNotIn(original, text)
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

    # Withdrawing an unused review takes the same lock as approval and
    # cannot manufacture operation evidence, overwrite a marker or be replayed.
    unused = case.plan()
    with (state / "lock").open("rb") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        read("discard", unused, code=1)
    case.assertEqual(read(unused)[0]["items"][0]["status"], "unused")
    for flags in ((), ("--verbose",), ("--json",), ("--json", "--verbose")):
        # Each successful discard needs a different, still-unused review.
        key = case.plan() if flags else unused
        result = work("discard", key, *flags)
        if "--json" in flags:
            item, = result["items"]
            case.assertEqual((item["id"], item["status"]), (key, "discarded"))
        else:
            case.assertIn("Review discarded", result)
            case.assertIn("Nothing started.", result)
            case.assertNotIn(key, result)
        case.assertFalse(journal.exists() or (plans / (key + ".used")).exists())
        case.assertTrue((plans / (key + ".json")).exists())
    case.assertEqual(read(unused)[0]["items"][0]["status"], "discarded")
    case.assertIn("discarded", case.cli("apply", "--plan", unused, ok=False)["error"]["message"])
    _, refused = read("discard", unused, code=1)
    case.assertIn("sudo stacksmith work " + unused, refused.splitlines())
    case.assertTrue(read("removal")[0]["localChecksPassed"])

    # Lose the receipt after a real fixture update. A new process must
    # distinguish saved completion, a failed receipt and both crash windows.
    stale = case.plan()
    case.assertEqual(case.cli("apply", "--plan", original)["status"], "applied")
    details, _ = read(stale)
    case.assertEqual(details["items"][0]["status"], "superseded")
    case.assertIn("superseded", case.cli("apply", "--plan", stale, ok=False)["error"]["message"])
    read("discard", original, code=1)
    details, text = read(original)
    case.assertEqual(details["items"][0]["status"], "applied")
    case.assertIn("stacksmith -v", text)
    first, final = journal.read_bytes().splitlines(keepends=True)
    journal.write_bytes(first + final.replace(b'"applied"', b'"failed"'))
    details, text = read(original)
    case.assertEqual(details["items"][0]["status"], "failed")
    case.assertIn("may have changed", text)
    journal.write_bytes(first)
    details, text = read(original, code=2)
    case.assertEqual(details["items"][0]["journal"], "started")
    case.assertIn("journal confirms a start", text)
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
    checks, _ = read("removal")
    case.assertEqual(checks["blockers"], [])
    case.assertEqual(checks["unavailable"], [])
