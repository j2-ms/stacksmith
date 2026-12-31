"""Only called by cli-release.py on disposable, network-disabled Linux."""

import fcntl
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess


fixture = Path("/fixture")
live = Path("/usr/local/bin/stacksmith")
helper = live.with_name("stacksmith-recover")
state = Path("/var/lib/stacksmith")
reviews = state / "cli-recovery"
journal = state / "operations.jsonl"
requests = Path("/api/requests")


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def identity(path):
    s = path.stat()
    return s.st_ino, s.st_mode, s.st_mtime_ns, digest(path)


def bridge():
    guide = (fixture / "release.md").read_text()
    return guide.split("## Prepare the first update\n")[1].split("```bash\n")[1].split("```")[0]


def run(case, *args, code=0, stdin=""):
    proc = subprocess.run([helper, *args], text=True, input=stdin, capture_output=True, timeout=15)
    case.assertEqual(proc.returncode, code, proc)
    case.assertNotIn("Traceback", proc.stderr)
    case.assertNotIn("fixture-private", proc.stdout + proc.stderr)
    case.assertNotIn("\033", proc.stdout + proc.stderr)
    return proc.stdout + proc.stderr


def verify_review(case, key):
    exported = [json.loads(line) for line in run(case, "export").splitlines()]
    row, = [entry for entry in exported if entry["id"] == key]
    saved = json.loads((state / "plans" / (key + ".json")).read_bytes())
    case.assertEqual(row["host"], saved["host"])
    case.assertEqual(row["before"], saved["impact"]["changes"][-3])
    case.assertEqual(row["after"], saved["impact"]["changes"][-1])
    case.assertEqual(row["tag"], saved["request"]["tag"])
    case.assertEqual(row["commit"], saved["request"]["commit"])
    case.assertEqual(row["previous"], str(live) + ".previous-" + row["before"])
    case.assertEqual(row["before"], digest(live))
    case.assertEqual(json.loads((reviews / (key + ".json")).read_bytes()), saved)
    case.assertEqual(reviews.stat().st_mode & 0o777, 0o700)
    case.assertEqual((reviews / (key + ".json")).stat().st_mode & 0o777, 0o600)
    return row


def broken_cli(case, row):
    # The response disappeared after replacement. Start without a session,
    # internet, history or permission to launch the replacement.
    live.chmod(0o644)
    case.assertFalse(os.access(live, os.X_OK))
    paths = (live, helper, Path(row["previous"]), journal, state / "lock", *reviews.iterdir(),
             *(state / "plans").iterdir())
    original = {path: identity(path) for path in paths}
    traffic = requests.read_bytes() if requests.exists() else None
    output = run(case)
    for expected in (row["host"], row["current"], row["tag"], row["id"], "Live file: new",
                     "Recovery copy: old", "Applied receipt", "sudo stacksmith-recover restore",
                     "Signatures unavailable"):
        case.assertIn(expected, output)
    case.assertIn("private terminal", run(case, "restore", code=1, stdin="restore\n"))
    for answer in ("\n", "yes\n", "wrong\nrestore\n", "\x04"):
        with case.terminal([helper, "restore"]) as term:
            prompt = term.expect("> ")
            case.assertIn(row["host"], prompt)
            case.assertIn("Type restore", prompt)
            case.assertIn("Services keep running", prompt)
            term.send(answer)
            term.finish()
    case.assertEqual({path: identity(path) for path in paths}, original)
    with case.terminal([helper, "restore"], width=80) as term:
        term.expect("> ")
        term.send("restore\n")
        term.expect("Restored Stacksmith " + row["current"])
        term.finish()
    case.assertEqual(requests.read_bytes() if requests.exists() else None, traffic)
    case.assertEqual(identity(journal), original[journal])
    case.assertEqual(digest(live), row["before"])
    case.assertTrue(live.samefile(row["previous"]))
    case.assertIn("Previous CLI restored", run(case))
    case.assertIn("cannot be replayed", run(case, "restore"))
    case.check_live(row["current"])
    case.cli("apply", "--plan", row["id"], ok=False)
    case.assertEqual(identity(journal), original[journal])


def first_update(case, tag, existing=False):
    case.install_previous(tag)
    original = identity(live)
    case.assertFalse(helper.exists())
    copies = {p: identity(p) for p in case.save_tool().iterdir()} if existing else {}
    if existing:
        shutil.copy2(live, case.prev)
        copies[case.prev] = identity(case.prev)
    with case.terminal(["/bin/bash", "-p", "-c", bridge()]) as term:
        case.assertIn("Type prepare", term.expect("> "))
        term.send("prepare\n")
        term.expect("Recovery ready.")
        term.expect("stacksmith resume")
        term.finish()
    case.assertEqual(identity(live), original)
    case.assertFalse(journal.exists())
    case.assertEqual(digest(helper), digest(fixture / "recover"))
    plan, = (state / "plans").glob("*.json")
    key = plan.stem
    row = verify_review(case, key)
    case.assertEqual(row["current"], tag)
    prepared = run(case, code=2)
    case.assertIn("no start recorded", prepared)
    case.assertIn("stacksmith resume", prepared)
    case.assertNotIn("replay", prepared)
    # An unreadable start is never evidence that the update is unused.
    marker = plan.with_suffix(".used")
    marker.write_text("{}\n")
    marker.chmod(0o600)
    try:
        refused = run(case, code=1)
        case.assertNotIn("Recovery ready", refused)
        case.assertNotIn("stacksmith resume", refused)
    finally:
        marker.unlink()
    with case.terminal([live, "resume"], width=80) as term:
        case.assertIn(key, term.expect("> "))
        term.send("1\n")
        case.assertIn("Recheck this plan", term.expect("> "))
        term.send("y\n")
        case.assertIn(key, term.expect("> "))
        term.send("y\n")
        term.expect("Installed Stacksmith " + row["tag"])
        term.finish()
    broken_cli(case, row)
    case.assertEqual({p: identity(p) for p in copies}, copies)


def already_current(case, tag):
    case.install_previous(tag)
    original = identity(live)
    case.publish(tag)
    with case.terminal(["/bin/bash", "-p", "-c", bridge()]) as term:
        term.expect("> ")
        term.send("prepare\n")
        term.expect(f"Stacksmith {tag} is up to date. No update saved.")
        term.expect("sudo stacksmith-recover prepare")
        term.finish()
    case.assertEqual(identity(live), original)
    case.assertEqual(digest(helper), digest(fixture / "recover"))
    case.assertFalse(any(state.glob("plans/*.json")) or journal.exists() or case.prev.exists())


def first_failures(case, tag):
    case.install_previous(tag)
    previous = identity(live)
    with case.terminal(["/bin/bash", "-p", "-c", bridge()]) as term:
        term.expect("> ")
        term.send("\n")
        term.finish()
    case.assertFalse(helper.exists() or state.exists() or case.prev.exists())
    with case.terminal(["/bin/bash", "-p", "-c", bridge().replace(digest(fixture / "recover"), "f" * 64)]) as term:
        term.expect("Could not verify the recovery tool. Stop and report this privately.", error=True)
        term.finish(1)
    case.assertFalse(helper.exists() or state.exists())
    case.prev.write_text("fixture-private")
    with case.terminal(["/bin/bash", "-p", "-c", bridge()]) as term:
        term.expect("> ")
        term.send("prepare\n")
        term.expect("recovery copy differs", error=True)
        term.finish(1)
    case.assertEqual(identity(live), previous)
    case.assertEqual(case.prev.read_text(), "fixture-private")
    case.assertFalse(list(state.glob("plans/*")) or journal.exists() or helper.exists())
    # An ordinary preview (or one left by a failed preparation) does not
    # prove recovery. Never direct the user straight to its approval.
    case.prev.unlink()
    unprepared = case.cli("update", "cli", "--plan")["id"]
    with case.terminal(["/bin/bash", "-p", "-c", bridge()]) as term:
        term.finish(1)
        warning = term.transcript[term.stderr].decode()
        case.assertIn("Let an unprepared update expire", warning)
        case.assertIn("sudo stacksmith work", warning)
        case.assertNotIn("stacksmith resume", warning)
    case.assertEqual([p.stem for p in state.glob("plans/*.json")], [unprepared])
    case.assertFalse(helper.exists() or journal.exists() or case.prev.exists())
    case.assertEqual(identity(live), previous)


def subsequent(case, old, new, successor):
    result = case.install()
    case.assertIn("sudo stacksmith-recover", result.stdout)
    case.assertEqual(digest(helper), digest(fixture / "recover"))
    case.assertEqual(helper.stat().st_mode & 0o777, 0o755)
    case.assertIn("No update review", run(case, code=2))
    for arg in ("--help", "-h", "help"):
        case.assertIn("sudo stacksmith-recover restore", run(case, arg))
    case.assertIn("stacksmith-recover --help", run(case, "resotre", code=2))
    help_text = subprocess.run([helper, "--help"], user=65534, group=65534, text=True, capture_output=True)
    case.assertEqual(help_text.returncode, 0, help_text)
    case.assertIn("application archives", help_text.stdout)
    case.assertFalse(state.exists())
    state.mkdir(mode=0o700)
    snapshots = state / "recovery"
    snapshots.mkdir(mode=0o700)
    app = snapshots / "current"
    app.mkdir(mode=0o700)
    record = app / ("f" * 64 + ".json")
    record.write_text("fixture-private")
    record.chmod(0o600)
    original = identity(record)
    case.assertIn("No update review", run(case, code=2))
    first = case.cli("update", "cli", "--plan")["id"]
    preview = verify_review(case, first)
    case.assertIn("No update selected", run(case, code=2))
    case.assertEqual(preview["current"], old)
    case.cli("apply", "--plan", first)
    case.check_live(new)
    pointer = reviews / "current"
    pointer.rename(reviews / "held")
    try:
        case.assertIn("recovery record is missing", run(case, code=1))
    finally:
        (reviews / "held").rename(pointer)
    first_copy = identity(case.prev)
    first_evidence = identity(reviews / (first + ".json"))
    case.publish(successor, release_id=77)
    second = case.cli("update", "cli", "--plan")["id"]
    row = verify_review(case, second)
    case.assertIn(first, run(case), "a new preview must not select a new recovery point")
    case.assertEqual(row["tag"], successor)
    case.assertEqual(row["current"], new)
    # Losing the helper after review is a different change. Do not silently
    # add a new executable, or advertise export until the tool exists.
    helper.unlink()
    case.cli("apply", "--plan", second, ok=False)
    case.assertFalse(helper.exists() or (state / "plans" / (second + ".used")).exists())
    case.check_live(new)
    with case.terminal([live, "update"], width=80) as term:
        shown = term.expect("> ")
        case.assertIn("install the offline recovery tool", " ".join(shown.split()))
        case.assertNotIn("sudo stacksmith-recover export", shown)
        case.assertIn(digest(live), shown)
        replacement = shown.split("Single-use plan ID\n")[1].splitlines()[0]
        term.send("\n")
        term.finish()
    case.assertFalse(helper.exists())
    receipt = case.cli("apply", "--plan", replacement)
    case.addCleanup(Path(receipt["previous"]).unlink, missing_ok=True)
    case.assertEqual(digest(helper), digest(fixture / "recover"))
    exported = [json.loads(line) for line in run(case, "export").splitlines()]
    row, = [entry for entry in exported if entry["id"] == replacement]
    broken_cli(case, row)
    case.assertEqual(first_copy, identity(case.prev))
    case.assertEqual(first_evidence, identity(reviews / (first + ".json")))
    case.assertEqual(identity(record), original)


def trial(case, old, new):
    case.install()
    case.publish_trial()
    key = case.cli("update", "cli", "--candidate", new, "--plan")["id"]
    row = verify_review(case, key)
    case.assertEqual(row["current"], old)
    case.cli("apply", "--plan", key)
    broken_cli(case, row)


def failures(case, old):
    helper.write_text("#!/bin/sh\ntouch /executed\n")
    helper.chmod(0o755)
    bad = identity(helper)
    case.install(ok=False)
    case.assertFalse(live.exists())
    case.assertEqual(bad, identity(helper))
    helper.unlink()
    case.install()
    before = identity(live)
    key = case.plan()
    trusted = helper.read_bytes()
    helper.write_text("#!/bin/sh\ntouch /executed\n")
    for mode in ("wrong", "symlink", "missing review"):
        if mode == "symlink":
            helper.unlink()
            helper.symlink_to("/missing")
        if mode == "missing review":
            helper.unlink()
            helper.write_bytes(trusted)
            helper.chmod(0o755)
            (reviews / (key + ".json")).unlink()
        else:
            refusal = case.cli("update", "cli", "--plan", ok=False)
            case.assertIn("offline recovery", refusal["error"]["message"])
            case.assertFalse(Path("/executed").exists())
        error = case.cli("apply", "--plan", key, ok=False)
        case.assertIn("offline recovery", error["error"]["message"])
        case.assertEqual(before, identity(live))
        case.assertFalse(case.prev.exists() or list(state.glob("plans/*.used")) or journal.exists())
    case.check_live(old)


def conflicts(case, old, new):
    case.install()
    settings = Path("/etc/stacksmith")
    settings.mkdir(exist_ok=True)
    config = settings / "bootstrap.yml"
    case.assertFalse(config.exists())
    config.write_text("fixture-private")
    config.chmod(0o600)
    case.addCleanup(config.unlink, missing_ok=True)
    key = case.plan()
    row = verify_review(case, key)
    case.assertEqual(row["tag"], new)
    case.cli("apply", "--plan", key)
    live.chmod(0o644)
    before = identity(live)
    start, end = journal.read_bytes().splitlines(keepends=True)
    marker = state / "plans" / (key + ".used")
    plan = marker.with_suffix(".json")
    review = reviews / (key + ".json")
    lock = state / "lock"
    machine = Path("/etc/machine-id")
    unjournalled = marker.with_name("a" * 64 + ".used")
    unjournalled.write_bytes(marker.read_bytes())
    case.assertIn("other operations changed", run(case, "restore", code=1))
    case.assertEqual(identity(live), before)
    unjournalled.unlink()
    with lock.open("rb") as held:
        fcntl.flock(held, fcntl.LOCK_EX)
        case.assertIn("active", run(case, code=1))
    for path in (machine, plan, review, marker, journal, reviews / "current"):
        original = path.read_bytes()
        try:
            path.write_bytes(b"fixture-private\n")
            run(case, code=1)
            run(case, "restore", code=1)
            case.assertEqual(identity(live), before)
        finally:
            path.write_bytes(original)
    for content in (b"", start, start + end.replace(b'"applied"', b'"failed"')):
        journal.write_bytes(content)
        case.assertIn("Durability unconfirmed", run(case, code=2))
        run(case, "restore", code=2)
        case.assertEqual(identity(live), before)
    journal.write_bytes(start + end)
    # A lost receipt before rename must report the old file, with no
    # permission to reuse the update or restore it.
    replacement = live.with_suffix(".fixture")
    live.rename(replacement)
    os.link(case.prev, live)
    journal.write_bytes(start)
    case.assertIn("Live file: old", run(case, code=2))
    run(case, "restore", code=2)
    live.unlink()
    replacement.rename(live)
    journal.write_bytes(start + end)
    with case.terminal([helper, "restore"]) as term:
        term.expect("> ")
        lock.rename(lock.with_suffix(".held"))
        lock.touch(mode=0o600)
        term.send("restore\n")
        term.expect("Host lock changed", error=True)
        term.finish(1)
    case.assertEqual(identity(live), before)
    with case.terminal([helper, "restore"]) as term:
        term.expect("> ")
        config.write_text("browserDevices: []\naccessHost: true\n")
        term.send("restore\n")
        term.expect("Settings changed", error=True)
        term.finish(1)
    case.assertIn("Settings changed", run(case, code=1))
    case.assertEqual(identity(live), before)
    case.assertEqual(journal.read_bytes(), start + end)
    case.assertEqual(digest(case.prev), row["before"])
    case.assertEqual(row["current"], old)
