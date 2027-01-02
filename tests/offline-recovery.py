"""Only called by cli-release.py on disposable, network-disabled Linux."""

import fcntl
import hashlib
import json
import os
from pathlib import Path
import runpy
import shutil
import signal
import subprocess


fixture = Path("/fixture")
live = Path("/usr/local/bin/stacksmith")
helper = live.with_name("stacksmith-recover")
verified_tool = f"Offline recovery tool verified\n{helper}\n"
state = Path("/var/lib/stacksmith")
reviews = state / "cli-recovery"
journal = state / "operations.jsonl"
requests = Path("/api/requests")
original_tool = fixture / "recover-v1"
new_tool = fixture / "recover"
sync_result = "The update record confirms the CLI directory was saved to disk."
export_guide = ('Export the automatically saved reviews in a private terminal\n'
                'sudo stacksmith-recover export\n'
                'Match "host" and the full "id" above for the "previous" path and "before" hash.')


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def identity(path):
    s = path.stat()
    return s.st_ino, s.st_mode, s.st_mtime_ns, digest(path)


def bridge():
    guide = (fixture / "release.md").read_text()
    return guide.split("## Prepare the first update\n")[1].split("```bash\n")[1].split("```")[0]


def run(case, *args, code=0, stdin="", record=None):
    proc = subprocess.run([helper, *args], text=True, input=stdin, capture_output=True, timeout=15)
    case.assertEqual(proc.returncode, code, proc)
    case.assertNotIn("Traceback", proc.stderr)
    case.assertNotIn("fixture-private", proc.stdout + proc.stderr)
    case.assertNotIn("\033", proc.stdout + proc.stderr)
    if record:
        case.assertEqual(proc.stderr, "")
        record_session = runpy.run_path(str(fixture / "terminal.py"))["record_session"]
        record_session(record, "pipe", code, proc.stdout, proc.stderr, "fixture-private")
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
    copy = reviews / (key + (".json" if saved["schemaVersion"] == 1 else ".v2"))
    case.assertEqual(json.loads(copy.read_bytes()), saved)
    case.assertEqual(reviews.stat().st_mode & 0o777, 0o700)
    case.assertEqual(copy.stat().st_mode & 0o777, 0o600)
    return row


def broken_cli(case, row):
    # The response disappeared after replacement. Start without a session,
    # internet, history or permission to launch the replacement.
    modern = digest(helper) == digest(new_tool)
    if modern:
        # The startup suggestion must name the exact file that was checked,
        # even when another executable could come first on the user's PATH.
        with case.terminal([helper], width=44) as term:
            term.finish()
            executable = term.transcript[term.stdout].decode().replace("\r", "")
            case.assertEqual(term.transcript[term.stderr], b"")
            case.assertIn(sync_result, executable)
            case.assertIn(f"{export_guide}\nAfter a match, test as your usual user\n{live} -v\n", executable)
            case.assertEqual(executable.count("sudo stacksmith-recover export"), 1)
            if row["expires"] == "0001-01-01T00:00:00Z":
                # Earlier reviews add warnings about unchecked settings
                # and records the previous CLI cannot read.
                case.assertIn(row["id"], term.last_rows(executable, 44))
            case.assertLess(executable.index(f"{live} -v"), executable.index("sudo stacksmith-recover restore"))
            case.assertNotIn("\nstacksmith -v\n", executable)
            case.assertNotIn("check permissions", executable)
            term.record("offline check with executable replacement")
    live.chmod(0o644)
    case.assertFalse(os.access(live, os.X_OK))
    paths = (live, helper, Path(row["previous"]), journal, state / "lock", *reviews.iterdir(),
             *(state / "plans").iterdir())
    original = {path: identity(path) for path in paths}
    traffic = requests.read_bytes() if requests.exists() else None
    output = run(case)
    for expected in (row["host"], row["current"], row["tag"], row["id"], sync_result if modern else "Applied receipt",
                     "sudo stacksmith-recover restore", "Signatures unavailable"):
        case.assertIn(expected, output)
    if modern:
        for expected in ("Installed file matches " + row["tag"], "Recovery copy matches " + row["current"],
                         "Metadata unchanged", "No later operation recorded", "Contents and data unchecked",
                         "service health unchecked", "settings and data before restoring",
                         export_guide,
                         "Installed file is not executable", "Ask the administrator to check permissions"):
            case.assertIn(expected, output)
        # Multiple previews can name the same pair of versions. Keep the
        # selected ID on screen and the exact file evidence in its export.
        case.assertEqual(output.count(row["id"]), 1)
        case.assertLess(output.index("sudo stacksmith-recover export"), output.index("check permissions"))
        for instruction in ("stacksmith -v", "stacksmith --version", "test as your usual user"):
            case.assertNotIn(instruction, output)
        for private in (row["before"], row["after"], row["previous"], row["commit"]):
            case.assertNotIn(private, output)
        exported = [json.loads(line) for line in run(case, "export").splitlines()]
        case.assertEqual([entry for entry in exported if entry["id"] == row["id"]], [row])
        with case.terminal([helper], width=80) as term:
            term.finish()
            case.assertEqual(term.transcript[term.stderr], b"")
            case.assertEqual(term.transcript[term.stdout].decode().replace("\r", ""), output)
            case.assertIn(row["id"], term.last_rows(output, 80))
            term.record("offline check after an update with an unusable CLI")
        with case.terminal([helper, "restore"], width=44) as term:
            term.expect("> ")
            term.process.send_signal(signal.SIGINT)
            term.expect("sudo stacksmith-recover", error=True)
            term.finish(1)
            term.record("interrupt before approving restore")
    else:
        case.assertIn("Live file: new", output)
        case.assertIn("Recovery copy: old", output)
    case.assertIn("private terminal", run(case, "restore", code=1, stdin="restore\n"))
    for answer in ("\n", "yes\n", "wrong\nrestore\n", "\x04"):
        with case.terminal([helper, "restore"]) as term:
            prompt = term.expect("> ")
            case.assertIn(row["host"], prompt)
            case.assertIn("Type restore", prompt)
            case.assertIn("Services keep running", prompt)
            if modern:
                case.assertNotIn(row["previous"], prompt)
                case.assertIn("Type details", prompt)
                case.assertIn("Continue only if " + row["current"], prompt)
                case.assertIn("Restore only Stacksmith " + row["current"] + " on " + row["host"], prompt)
                case.assertIn("Contents and data unchecked.", prompt)
                case.assertNotIn("stacksmith-recover export", prompt)
                if answer == "\n":
                    term.send("details\nrestore\n")
                    detail = term.expect("> ")
                    case.assertIn(row["previous"], detail)
                    case.assertIn("Unchecked: settings contents", detail)
                    case.assertIn("Restore only Stacksmith " + row["current"], detail)
            term.send(answer)
            term.finish()
            if modern and answer == "\x04":
                case.assertIn("> \nCancelled. CLI unchanged.\n", term.transcript[term.stdout].decode().replace("\r", ""))
    case.assertEqual({path: identity(path) for path in paths}, original)
    with case.terminal([helper, "restore"], width=80) as term:
        term.expect("> ")
        if modern:
            # Another operator can still read the evidence during a pause.
            case.assertIn(sync_result, run(case))
        term.send("restore\n")
        term.expect("Restored Stacksmith " + row["current"])
        term.finish()
        if modern:
            output = term.transcript[term.stdout].decode().replace("\r", "")
            case.assertTrue(output.endswith(f"\n{live} status\n"), output)
            case.assertNotIn("\nstacksmith status\n", output)
            term.record("restore the checked previous CLI")
    case.assertEqual(requests.read_bytes() if requests.exists() else None, traffic)
    case.assertEqual(identity(journal), original[journal])
    case.assertEqual(digest(live), row["before"])
    case.assertTrue(live.samefile(row["previous"]))
    restored = run(case)
    case.assertIn("Previous CLI restored", restored)
    if modern:
        case.assertIn("Installed file and recovery copy match " + row["current"], restored)
        for irrelevant in (row["previous"], "Live file: old", "sudo stacksmith-recover restore", "check permissions",
                           sync_result):
            case.assertNotIn(irrelevant, restored)
    case.assertIn("cannot be replayed", run(case, "restore"))
    case.check_live(row["current"])
    case.cli("apply", "--plan", row["id"], ok=False)
    case.assertEqual(identity(journal), original[journal])


def cancel_prepare(case, tag):
    invalid = run(case, "prepare", "--candidate", "fixture-private", code=1)
    case.assertIn("--candidate TAG", invalid)
    case.assertNotIn("Never replay", invalid)
    for args, selected in (
            (["--candidate", "v1.2.3"], "Candidate v1.2.3"),
            (["--tag", "v1.2.3", "--commit", "a" * 40], "Version v1.2.3\nSource commit\n" + "a" * 40)):
        with case.terminal([helper, "prepare", *args], width=44) as term:
            prompt = term.expect("> ")
            case.assertIn(selected, prompt)
            case.assertLess(prompt.index(selected), prompt.index("Type prepare"))
            case.assertEqual("Source commit" in prompt, args[0] == "--tag")
            term.send("\n")
            term.finish()
            case.assertEqual(term.transcript[term.stderr], b"")
            term.record("cancel first update preparation with " + args[0])
    with case.terminal([helper, "prepare"], width=20) as term:
        prompt = term.question()
        for item in (tag, "separate approval", "Type prepare", "Enter cancels"):
            case.assertIn(item, prompt)
        term.send("\n")
        term.expect("Cancelled")
        term.finish()
        term.record("cancel first update preparation")
    case.assertFalse(case.prev.exists() or list(state.glob("plans/*.json")) or journal.exists())


def current_prepare(case, tag, target, commit, selection=None):
    # An administrator may already have the current verified helper before
    # doing the one-time preparation with a published CLI.
    case.install_previous(tag)
    case.assertFalse(helper.exists())
    shutil.copyfile(new_tool, helper)
    helper.chmod(0o755)
    original = identity(live), identity(helper)
    if selection == "--candidate":
        case.publish_trial(base=tag)
        args = ["--candidate", target]
        selected = "Candidate " + target
        task = "prepare a first update with --candidate TAG"
    elif selection == "--tag":
        args = ["--tag", target, "--commit", commit]
        selected = f"Version {target}\nSource commit\n{commit}"
        task = "prepare a first update with --tag TAG --commit SHA"
    else:
        cancel_prepare(case, tag)
        args = []
        selected = "Stacksmith " + tag
        task = "prepare a first update without installing it"
    with case.terminal([helper, "prepare", *args], width=44) as term:
        prompt = term.expect("> ")
        case.assertIn(selected, prompt)
        case.assertLess(prompt.index(selected), prompt.index("Type prepare"))
        case.assertIn("Installing the update needs separate approval.", prompt)
        term.send("prepare\n")
        term.finish()
        case.assertEqual(term.transcript[term.stderr], b"")
        output = term.transcript[term.stdout].decode().replace("\r", "")
        term.record(task, "fixture-private")
    traffic = identity(requests) if requests.exists() else None
    plan, = (state / "plans").glob("*.json")
    row = verify_review(case, plan.stem)
    case.assertEqual((row["current"], row["tag"], row["commit"]), (tag, target, commit))
    request = json.loads(plan.read_bytes())["request"]
    case.assertEqual(request.get("candidate", False), selection == "--candidate")
    for item in ("Recovery ready. No update started.", plan.stem, row["host"], row["current"], row["tag"],
                 "save the review with this ID privately off this host", "sudo stacksmith-recover export",
                 "sudo stacksmith-recover\n", row["expires"], "stacksmith resume"):
        case.assertIn(item, output)
    case.assertLess(output.index("sudo stacksmith-recover export"), output.index("stacksmith resume"))
    case.assertNotIn("apply --plan", output)
    case.assertEqual(digest(case.prev), row["before"])
    case.assertFalse(case.prev.samefile(live))
    # A fresh login can identify the same selection. Another preparation
    # must stop before a second decision or release lookup.
    fresh = run(case, code=2)
    for item in ("no start recorded", "Recovery ready", plan.stem, row["expires"], "privately off this host",
                 "sudo stacksmith-recover export", "stacksmith resume"):
        case.assertIn(item, fresh)
    case.assertLess(fresh.index("sudo stacksmith-recover export"), fresh.index("stacksmith resume"))
    case.assertNotIn("stacksmith-recover restore", fresh)
    earlier = run(case, "prepare", code=1)
    for item in ("No update prepared", "sudo stacksmith work", "sudo stacksmith-recover"):
        case.assertIn(item, earlier)
    case.assertNotIn("stacksmith resume", earlier)
    case.assertEqual(identity(requests) if requests.exists() else None, traffic)
    case.assertEqual((identity(live), identity(helper)), original)
    case.assertEqual(list(state.glob("plans/*.json")), [plan])
    case.assertFalse(list(state.glob("plans/*.used")) or journal.exists())


def prepare_first(case, tag, *, existing=False, candidate=None):
    case.install_previous(tag)
    if candidate:
        case.publish_trial(base=tag)
    original = identity(live)
    case.assertFalse(helper.exists())
    copies = {p: identity(p) for p in case.save_tool().iterdir()} if existing else {}
    if existing:
        shutil.copy2(live, case.prev)
        copies[case.prev] = identity(case.prev)
    command = bridge().rstrip()
    if candidate:
        case.assertTrue(command.endswith(" prepare'"))
        command = command[:-1] + " --candidate " + candidate + "'"
    with case.terminal(["/bin/bash", "-p", "-c", command]) as term:
        case.assertIn("Type prepare", term.expect("> "))
        term.send("prepare\n")
        term.expect("Recovery ready.")
        term.expect("stacksmith resume")
        term.finish()
    case.assertEqual(identity(live), original)
    case.assertFalse(journal.exists())
    case.assertEqual(digest(helper), digest(original_tool))
    plan, = (state / "plans").glob("*.json")
    key = plan.stem
    row = verify_review(case, key)
    case.assertEqual(row["current"], tag)
    if candidate:
        case.assertEqual(row["tag"], candidate)
        case.assertTrue(json.loads(plan.read_bytes())["request"]["candidate"])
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
        review = term.expect("> ")
        case.assertIn(key, review)
        if candidate:
            # v0.6.0 uses its original recovery wording. Check the exact
            # inventory and pre-trial guidance before the separate decision.
            for expected in ("Candidate inventory SHA-256", "Before approval, save the recovery tool",
                             "offline rollback", "Try CLI candidate " + candidate, row["previous"]):
                case.assertIn(expected, " ".join(review.split()))
            term.send("\n")
            term.finish()
            # A separately approved script loses its reply after dispatch.
            subprocess.run([live, "--json", "apply", "--plan", key], stdout=subprocess.DEVNULL,
                           check=True, timeout=45)
        else:
            term.send("y\n")
            term.expect("Installed Stacksmith " + row["tag"])
            term.finish()
    case.assertEqual({p: identity(p) for p in copies}, copies)
    return row


def first_update(case, tag, existing=False):
    row = prepare_first(case, tag, existing=existing)
    broken_cli(case, row)


def first_candidate(case, tag, candidate):
    row = prepare_first(case, tag, candidate=candidate)
    case.assertEqual(digest(live), row["after"])
    start, final = journal.read_bytes().splitlines(keepends=True)
    journal.write_bytes(start)
    case.assertIn("Durability unconfirmed", run(case, code=2))
    case.assertIn("Do not replay", run(case, "restore", code=2))
    case.assertEqual(digest(live), row["after"])
    # Simulate the alternate outcome, a lost reply but a complete receipt.
    journal.write_bytes(start + final)
    broken_cli(case, row)
    # No v2 work was saved during this trial. The actual released reader
    # must still understand the v1 operation after the separate restore.
    case.assertEqual(case.cli("work", row["id"])["items"][0]["status"], "applied")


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
    case.assertEqual(digest(helper), digest(original_tool))
    case.assertFalse(any(state.glob("plans/*.json")) or journal.exists() or case.prev.exists())


def retained_tool(case, previous=original_tool):
    target = helper.with_name(helper.name + ".previous-" + digest(previous))
    case.addCleanup(target.unlink, missing_ok=True)
    return target


def migrate_update(case, published, current, successor):
    # The released client invokes the original bridge. The installed
    # successor, rather than anything from the next download, migrates it.
    first = prepare_first(case, published)
    case.check_live(current)
    case.check_licenses()
    # Confirm the update receipt from the published client before saving v2 work.
    item, = case.cli("work", first["id"])["items"]
    case.assertEqual((item["id"], item["status"], item["expires"]),
                     (first["id"], "applied", first["expires"]))
    earlier = retained_tool(case)
    evidence = reviews / (first["id"] + ".json")
    original = {p: identity(p) for p in (case.prev, evidence)}
    case.publish(successor, release_id=78)
    with case.terminal([live, "update"], width=80) as term:
        question = term.question()
        case.assertIn("Also replace stacksmith-recover", question)
        case.assertIn("details", question)
        for item in (digest(new_tool), str(earlier), "stacksmith-recover export"):
            case.assertNotIn(item, question)
        term.send("details\n")
        preview = term.expect("> ")
        case.assertIn(str(earlier), preview)
        case.assertIn(digest(new_tool), preview)
        case.assertNotIn("stacksmith-recover export", preview)
        term.send("\n")
        term.finish()
        term.record("defer replacement of the original recovery tool after details")
    case.assertFalse(earlier.exists())
    case.assertEqual(digest(helper), digest(original_tool))
    review = case.cli("update", "cli", "--plan")
    case.assertEqual(review["schemaVersion"], 2)
    changes = review["impact"]["changes"]
    for item in (str(earlier), str(helper), digest(new_tool)):
        case.assertIn(item, changes)
    case.assertNotIn("stacksmith-recover export", review["impact"]["recovery"])
    case.assertEqual(digest(helper), digest(original_tool))
    case.assertFalse(earlier.exists())
    # A deferred preview must not break the older helper's export or
    # displace its prior selection, even across the v1/v2 transition.
    case.assertEqual(json.loads(run(case, "export")), first)
    case.assertIn(first["id"], run(case))
    receipt = case.cli("apply", "--plan", review["id"])
    case.addCleanup(Path(receipt["previous"]).unlink, missing_ok=True)
    case.check_live(successor)
    case.assertEqual(digest(helper), digest(new_tool))
    case.assertEqual(digest(earlier), digest(original_tool))
    case.assertEqual({p: identity(p) for p in original}, original)
    records = run(case, "export", record="offline check with stacksmith-recover export after migration")
    exported = {item["id"]: item for item in map(json.loads, records.splitlines())}
    case.assertEqual(exported[first["id"]], first)
    history = run(case, "history", first["id"],
                  record="offline check with stacksmith-recover history ID after migration")
    for expected in (first["id"], first["previous"], "Update record: applied", "Later operations recorded: yes",
                     "cannot restore", "Installed CLI, settings and signatures unchecked"):
        case.assertIn(expected, history)
    case.assertNotIn("stacksmith-recover restore", history)
    for invalid in ([], [first["id"][:10]], ["fixture-private"], [first["id"], "extra"]):
        message = run(case, "history", *invalid, code=2)
        case.assertIn("full update ID", message)
        case.assertIn("sudo stacksmith-recover export", message)
    # A clean start must account for both generations of the helper and
    # their records. Leaving the preview unapproved must preserve rollback.
    removal = case.cli("uninstall", "all", "--purge", "--plan")
    for path in (helper, earlier, first["previous"], receipt["previous"], *reviews.iterdir()):
        case.assertIn(str(path), removal["impact"]["changes"])
    broken_cli(case, exported[review["id"]])
    # A restored client can still discover an update. Never restore the
    # earlier helper or replay the consumed request on its behalf.
    case.assertEqual(case.cli("update", "cli", "--plan")["request"]["tag"], successor)


def interrupted_install(case, first, previous):
    earlier = retained_tool(case, previous)
    original = identity(live)
    traffic = identity(requests)
    # The fixture bind mount belongs to the CI runner. Stage exactly the
    # same bytes under the disposable container administrator's account.
    source = Path("/root/reviewed-helper")
    case.assertFalse(source.exists() or source.is_symlink())
    shutil.copyfile(new_tool, source)
    source.chmod(0o600)
    case.addCleanup(source.unlink)

    # Inject only the I/O failure. Keep the real old and new helper bytes,
    # root ownership, directory sync, PTY and command paths in the container.
    interruption = r"""
import os, sys
from pathlib import Path
source = Path(sys.argv[1])
point = sys.argv.pop()
os.dup2(0, 3)
replace = os.replace
def fail(src, dst):
    if str(dst) != "/usr/local/bin/stacksmith-recover":
        return replace(src, dst)
    if point == "after":
        replace(src, dst)
    raise OSError("simulated loss of the installation reply")
os.replace = fail
exec(compile(source.read_text().split("<<'PY'\n")[1].split("\nPY\n")[0], str(source), "exec"))
"""
    # A different file at either path remains untouched.
    earlier.write_text("fixture-private")
    earlier.chmod(0o755)
    with case.terminal(["/bin/bash", "-p", source, "--install"]) as term:
        term.expect("> ")
        term.send("replace\n")
        term.expect("Conflicting copy", error=True)
        term.finish(1)
    case.assertEqual(earlier.read_text(), "fixture-private")
    earlier.unlink()
    for point in ("before", "after"):
        with case.terminal(["python3", "-ISB", "-c", interruption, source, "--install", point]) as term:
            term.expect("> ")
            term.send("replace\n")
            term.finish(1)
        case.assertEqual(digest(earlier), digest(previous))
        case.assertEqual(digest(helper), digest(previous if point == "before" else new_tool))
        case.assertEqual(identity(live), original)
        case.assertEqual(json.loads(run(case, "export")), first)
        out = run(case)
        case.assertIn(sync_result if point == "after" else "Applied receipt", out)
        if point == "after":
            case.assertIn(first["previous"], run(case, "history", first["id"]))
            case.assertIn(first["id"], out)
            case.assertIn("sudo stacksmith-recover export", out)
            case.assertEqual("Earlier review" in out, previous == original_tool)
    case.assertEqual(identity(requests), traffic)
    return original


def migrate_published(case, published, native, current):
    # A v0.7.x updater installs its own helper. If the *next* migration
    # loses its reply, the old update can still be selected for rollback.
    previous = fixture / "recover-v2"
    shutil.copy(fixture / published / native, live)
    case.prev = live.with_name("stacksmith.previous-" + digest(live))
    case.check_live(published)
    with case.terminal([live, "update"]) as term:
        case.assertIn("[y/N]", term.question())
        term.send("y\n")
        term.finish()
    case.check_live(current)
    case.assertEqual(digest(helper), digest(previous))
    first = json.loads(run(case, "export"))
    original = interrupted_install(case, first, previous)
    warning = published + " does not recognize the installed recovery tool."
    case.assertIn(warning, run(case))
    with case.terminal([helper, "restore"]) as term:
        decision = term.question()
        case.assertIn(warning, decision)
        case.assertIn("blocks CLI updates and erasure", decision)
        term.send("\n")
        term.finish()
        term.record("restore after interrupted migration from v0.7.1, decline")
    case.assertEqual(identity(live), original)
    with case.terminal([helper, "restore"]) as term:
        case.assertIn(warning, term.question())
        term.send("restore\n")
        term.finish()
    case.check_live(published)
    case.assertEqual(digest(helper), digest(new_tool))
    case.assertIn(warning, run(case))
    case.assertIn("recovery", case.cli("update", "cli", ok=False)["error"]["message"])


def migrate_interrupted(case, published, current):
    first = prepare_first(case, published)
    original = interrupted_install(case, first, original_tool)
    case.check_live(current)
    # A new preview during the decision introduces a compatibility warning
    # for this earlier reader. Recheck without treating a draft as a start.
    with case.terminal([helper, "restore"]) as term:
        term.expect("> ")
        draft = case.cli("uninstall", "cli")["id"]
        term.send("restore\n")
        term.expect("newer work changed", error=True)
        term.finish(1)
    case.assertEqual(identity(live), original)
    case.assertIn("cannot read v2 reviews", run(case))
    case.assertEqual(case.cli("work", "discard", draft)["items"][0]["status"], "discarded")
    case.assertIn("discarded records", run(case))
    discard = state / "plans" / (draft + ".discarded")
    retained = identity(discard)
    broken_cli(case, first)
    case.assertEqual(identity(discard), retained)
    # The executable-only return deliberately keeps newer records. The
    # old reader must report uncertainty, never replay or delete a draft.
    result = subprocess.run([live, "--json", "work"], capture_output=True, text=True, timeout=15)
    case.assertEqual(result.returncode, 2, result)
    case.assertIn(draft, [r["id"] for r in json.loads(result.stdout)["items"] if r["status"] == "uncertain"])
    case.assertFalse(discard.with_suffix(".used").exists())


def migrate_reinstall(case, published, target):
    already_current(case, published)
    before = identity(helper)
    removal = case.cli("uninstall", "cli")["id"]
    case.cli("apply", "--plan", removal)
    case.assertFalse(live.exists())
    case.assertEqual(identity(helper), before)
    case.publish(target)
    earlier = retained_tool(case)
    for answer in ("\n", "yes\n", "replace\n"):
        with case.launcher() as term:
            term.expect("Type install")
            term.send("install\n")
            decision = term.expect("> ")
            for expected in ("newer stacksmith-recover", "installer keeps the earlier copy", "Replace the recovery tool",
                             "Type details", "Type replace"):
                case.assertIn(expected, decision)
            case.assertNotIn(digest(new_tool), decision)
            case.assertNotIn(str(earlier), decision)
            if answer == "\n":
                term.send("details\nreplace\n")
                details = term.expect("> ")
                for expected in (str(helper), str(earlier), digest(new_tool), "Type replace"):
                    case.assertIn(expected, details)
            term.send(answer)
            if answer != "replace\n":
                term.finish(1)
                case.assertIn("Cancelled. Recovery tool unchanged.", term.transcript[term.stdout].decode())
                case.assertNotIn("Offline recovery tool verified", term.transcript[term.stdout].decode())
                case.assertEqual(identity(helper), before)
                case.assertFalse(earlier.exists() or live.exists())
                if answer == "\n":
                    term.record("reinstall, inspect and decline recovery tool replacement")
            else:
                term.finish()
                output = term.transcript[term.stdout].decode().replace("\r", "")
                case.assertEqual(output.count(verified_tool), 1)
                case.assertNotIn("sudo stacksmith-recover", output)
                term.record("reinstall, accept recovery tool replacement")
    case.check_live(target)
    case.assertEqual(digest(earlier), digest(original_tool))
    case.assertEqual(digest(helper), digest(new_tool))
    case.assertIn("No update review", run(case, code=2))
    case.assertEqual(case.cli("work", removal)["items"][0]["status"], "applied")


def migrate_trial(case, current, candidate):
    case.install()
    shutil.copyfile(original_tool, helper)
    earlier = retained_tool(case)
    case.publish_trial()
    args = ("update", "cli", "--candidate", candidate)
    review = case.cli(*args, "--plan")
    case.assertIn(str(earlier), review["impact"]["changes"])
    # The helper independently changed to a recognized revision. That is
    # still a different change and cannot consume the original decision.
    shutil.copyfile(new_tool, helper)
    case.cli("apply", "--plan", review["id"], ok=False)
    case.assertFalse(earlier.exists() or journal.exists() or case.prev.exists())
    case.check_live(current)
    shutil.copyfile(original_tool, helper)
    case.cli("apply", "--plan", review["id"])
    case.assertEqual(digest(helper), digest(new_tool))
    case.assertEqual(digest(earlier), digest(original_tool))
    row = json.loads(run(case, "export"))
    case.assertEqual(row["tag"], candidate)
    broken_cli(case, row)


def nested_settings(case, changed):
    case.install()
    config = Path("/etc/stacksmith")
    config.mkdir(mode=0o700, exist_ok=True)
    for name, leaf in (("core", ".env"), ("recovery", "portainer.json")):
        folder = config / name
        folder.mkdir(mode=0o700)
        case.addCleanup(folder.rmdir)
        setting = folder / leaf
        setting.write_text("fixture-private")
        setting.chmod(0o600)
        case.addCleanup(setting.unlink)
    review = case.plan()
    case.cli("apply", "--plan", review)
    before = identity(live)
    out = run(case)
    case.assertIn("Metadata unchanged for the settings checked", out)
    case.assertIn("Contents and data unchecked", out)
    with case.terminal([helper, "restore"]) as term:
        prompt = term.expect("> ")
        case.assertIn("Contents and data unchecked", prompt)
        case.assertIn("Type details", prompt)
        term.send("details\n")
        review = term.expect("> ")
        case.assertIn("deeper folders, other paths, volumes and databases", review)
        for name in ("core", "recovery"):
            case.assertNotIn(str(config / name), out + prompt)
            case.assertIn(str(config / name), review)
        term.send("\n")
        term.finish()
    pointer = reviews / "current"
    case.assertNotIn("fixture-private", pointer.read_text())
    # In-place edits change neither parent directory's mtime. A metadata
    # comparison of just /etc/stacksmith cannot detect this change.
    (config / changed).write_text("fixture-private-edited")
    case.assertIn("backup settings changed", run(case, "restore", code=1))
    case.assertEqual(identity(live), before)


def first_failures(case, tag):
    case.install_previous(tag)
    previous = identity(live)
    with case.terminal(["/bin/bash", "-p", "-c", bridge()]) as term:
        term.expect("> ")
        term.send("\n")
        term.finish()
    case.assertFalse(helper.exists() or state.exists() or case.prev.exists())
    with case.terminal(["/bin/bash", "-p", "-c", bridge().replace(digest(original_tool), "f" * 64)]) as term:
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


def missing_selection(case, first, second):
    # A lost pointer must not let the next update hide an earlier attempt,
    # even when just the journal remains to identify the start.
    pointer = reviews / "current"
    marker = state / "plans" / (first + ".used")
    original = identity(live)
    receipts = journal.read_bytes()
    start, _ = receipts.splitlines(keepends=True)
    pointer.rename(reviews / "held")
    try:
        case.assertIn("recovery record is missing", run(case, code=1))
        journal.write_bytes(b"")
        case.assertIn("recovery record is missing", run(case, code=1))
        journal.write_bytes(start)
        for marker_present in (True, False):
            if not marker_present:
                marker.rename(reviews / "held-marker")
            case.assertIn("recovery record is missing", run(case, code=1))
            refusal = case.cli("apply", "--plan", second, ok=False)
            case.assertIn("offline recovery", refusal["error"]["message"])
            case.assertFalse(pointer.exists() or (state / "plans" / (second + ".used")).exists())
            case.assertEqual(journal.read_bytes(), start)
            case.assertEqual(identity(live), original)
    finally:
        if (reviews / "held-marker").exists():
            (reviews / "held-marker").rename(marker)
        journal.write_bytes(receipts)
        (reviews / "held").rename(pointer)


def subsequent(case, old, new, successor):
    result = case.install()
    case.assertEqual(result.stdout.count(verified_tool), 1)
    case.assertNotIn("sudo stacksmith-recover", result.stdout)
    case.assertEqual(result.stderr, "")
    case.assertEqual(digest(helper), digest(fixture / "recover"))
    case.assertEqual(helper.stat().st_mode & 0o777, 0o755)
    case.assertIn("No update review", run(case, code=2))
    for task in ("export", "restore"):
        empty = subprocess.run([helper, task], text=True, capture_output=True, timeout=10)
        case.assertEqual(empty.returncode, 1)
        case.assertEqual(empty.stdout, "")
        case.assertIn("No update review", empty.stderr)
        case.assertNotIn("Never replay", empty.stderr)
    for args, retry in (
            (["export"], "export"), (["restore"], "restore"), (["history", "a" * 64], "history ID"),
            (["prepare"], "prepare"),
            (["prepare", "--candidate", "v1.2.3"], "prepare --candidate TAG"),
            (["prepare", "--tag", "v1.2.3", "--commit", "a" * 40], "prepare --tag TAG --commit SHA")):
        denied = subprocess.run([helper, *args], user=65534, group=65534, text=True, capture_output=True, timeout=10)
        case.assertEqual(denied.returncode, 1)
        case.assertEqual(denied.stdout, "")
        case.assertEqual(denied.stderr.splitlines()[-1], "sudo stacksmith-recover " + retry)
        case.assertNotIn("a" * 40, denied.stderr)
        case.assertNotIn("v1.2.3", denied.stderr)
    for arg in ("--help", "-h", "help"):
        help_output = run(case, arg)
        for suggestion in ("sudo stacksmith-recover restore", "sudo stacksmith-recover prepare",
                           "--tag TAG --commit SHA", "on v0.6.0 add --candidate TAG instead"):
            case.assertIn(suggestion, help_output)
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
    first_copy = identity(case.prev)
    first_evidence = identity(reviews / (first + ".v2"))
    case.publish(successor, release_id=77)
    second = case.cli("update", "cli", "--plan")["id"]
    missing_selection(case, first, second)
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
        question = term.question()
        case.assertIn("Also install stacksmith-recover", question)
        case.assertIn("details", question)
        case.assertNotIn("sudo stacksmith-recover export", question)
        case.assertNotIn(digest(live), question)
        term.send("details\n")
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
    case.assertEqual(first_evidence, identity(reviews / (first + ".v2")))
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
    refused = case.install(ok=False)
    case.assertNotIn("Offline recovery tool verified", refused.stdout)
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
            (reviews / (key + ".v2")).unlink()
        else:
            refusal = case.cli("update", "cli", "--plan", ok=False)
            case.assertIn("offline recovery", refusal["error"]["message"])
            case.assertFalse(Path("/executed").exists())
        error = case.cli("apply", "--plan", key, ok=False)
        case.assertIn("offline recovery", error["error"]["message"])
        if mode == "missing review":
            case.assertIn("records may have changed", error["error"]["message"])
            with case.terminal([live, "apply", "--plan", key]) as term:
                term.finish(1)
                diagnostic = " ".join(term.transcript[term.stderr].decode().split())
                case.assertIn("CLI was not replaced", diagnostic)
                case.assertIn("records may have changed", diagnostic)
                case.assertIn("\nsudo stacksmith-recover\n", term.transcript[term.stderr].decode().replace("\r", ""))
                case.assertNotIn("Change did not start", diagnostic)
                term.record("existing recovery tool cannot confirm the review")
        case.assertEqual(before, identity(live))
        case.assertFalse(case.prev.exists() or list(state.glob("plans/*.used")) or journal.exists())
    case.check_live(old)


def conflicts(case, old, new):
    directory = case.save_tool(old)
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
    review = reviews / (key + ".v2")
    lock = state / "lock"
    machine = Path("/etc/machine-id")
    # A discard cannot coexist with a start or receipt, even when the
    # executable hashes and every other record match. Both readers stop.
    discard = marker.with_suffix(".discarded")
    discard.write_text(key + "\n")
    discard.chmod(0o600)
    for marker_present in (True, False):
        if not marker_present:
            marker.rename(marker.with_suffix(".held"))
        try:
            case.assertIn("discard conflicts", run(case, "restore", code=1))
            case.assertIn("Invalid discard", case.check_evidence(directory, key, row["before"], row["after"], 1))
            case.assertEqual(identity(live), before)
        finally:
            if not marker_present:
                marker.with_suffix(".held").rename(marker)
    discard.unlink()
    case.assertIn("Later operations recorded: no", run(case, "history", key))
    unjournalled = marker.with_name("a" * 64 + ".used")
    unjournalled.write_bytes(marker.read_bytes())
    history = run(case, "history", key, code=1)
    case.assertIn("start markers changed without a later journal entry", history)
    case.assertNotIn("Later operations recorded: no", history)
    case.assertNotIn("stacksmith-recover restore", history)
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
        for args in ((), ("restore",)):
            out = run(case, *args, code=2)
            for expected in ("Live file: new", str(live), row["previous"], "may not survive a restart",
                             "without an applied receipt",
                             "Restore and further CLI updates are blocked", "Keep both executables",
                             "check storage", "independent review", "--reconciled cannot clear",
                             "Do not replay"):
                case.assertIn(expected, out)
            for suggestion in ("stacksmith-recover restore", "Type restore", "stacksmith resume", sync_result):
                case.assertNotIn(suggestion, out)
        case.assertEqual(journal.read_bytes(), content)
        case.assertEqual(identity(live), before)
    journal.write_bytes(start + end)
    # A lost receipt before rename must report the old file, with no
    # permission to reuse the update or restore it.
    replacement = live.with_suffix(".fixture")
    live.rename(replacement)
    os.link(case.prev, live)
    journal.write_bytes(start)
    out = run(case, code=2)
    case.assertIn("Live file: old", out)
    case.assertIn("Cannot confirm which version would survive a restart", out)
    case.assertNotIn("The new file is present", out)
    case.assertIn("Do not replay", out)
    run(case, "restore", code=2)
    live.unlink()
    replacement.rename(live)
    journal.write_bytes(start + end)
    with case.terminal([helper, "restore"]) as term:
        term.expect("> ")
        journal.write_bytes(start)
        term.send("restore\n")
        term.finish(2)
        error = term.transcript[term.stderr].decode()
        case.assertIn("Restore stopped", error)
        case.assertIn("sudo stacksmith-recover", error)
        case.assertNotIn("Restored Stacksmith", term.transcript[term.stdout].decode())
        term.record("restore stopped when the applied receipt disappeared")
    case.assertEqual(identity(live), before)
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
