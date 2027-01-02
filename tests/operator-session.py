"""Test both sides of the sudo handoff in the isolated release fixture.

The container keeps no-new-privileges. Its sudo stand-in never changes UID
or runs the command. An independent root process checks only fixed synthetic
requests with the expected installed file, selection, host and arguments.
"""

import hashlib
import json
import os
from pathlib import Path
import runpy
import shutil
import signal
import socket
import subprocess
import termios
import time


def checksum(value):
    return hashlib.sha256(json.dumps(value, separators=(",", ":")).encode()).hexdigest()


def run(case, old, new, *flags):
    suffix = " --verbose" if flags else ""
    sudo = Path("/usr/bin/sudo")
    live = Path("/usr/local/bin/stacksmith")
    state = Path("/var/lib/stacksmith")
    api = Path("/api")
    calls = api / "sessions"
    mode = api / "mode"
    env = {"TERM": "dumb", "PATH": "/usr/local/bin:/usr/bin:/bin"}
    terminal = runpy.run_path("/fixture/terminal.py")["Terminal"]
    if (not Path("/.dockerenv").is_file() or Path(__file__) != Path("/fixture/operator-session.py")
            or sudo.exists() or sudo.is_symlink() or os.geteuid() != 0 or state.exists()):
        raise RuntimeError("needs an empty, isolated release fixture")
    uid = 65534
    for path in [calls, api / "requests"]:
        path.touch()
        path.chmod(0o600)
        os.chown(path, uid, uid)
        case.addCleanup(path.unlink, missing_ok=True)
    with terminal([live, "update", "cli", "--tag", new, "--commit", "2"*40, *flags], env, 80, uid=uid) as term:
        term.finish(1)
        case.assertIn(b"sudo program is missing", term.transcript[term.stderr])
    sudo.write_text(r'''#!/usr/local/bin/python3 -I
import json, os, sys, termios
from pathlib import Path

assert os.geteuid() == 65534
assert all(os.isatty(fd) for fd in (0, 1, 2))
assert Path("/api/requests").stat().st_size > 0
with open("/api/sessions", "a") as log:
    print(json.dumps(sys.argv[1:]), file=log)
mode = Path("/api/mode").read_text()
if mode == "password":
    before = termios.tcgetattr(0)
    hidden = termios.tcgetattr(0)
    hidden[3] &= ~termios.ECHO
    termios.tcsetattr(0, termios.TCSAFLUSH, hidden)
    try:
        print("Simulated system sign-in", file=sys.stderr, flush=True)
        if sys.stdin.readline().strip() != "synthetic-answer":
            sys.exit(1)
    except (KeyboardInterrupt, OSError):
        sys.exit(1)
    finally:
        if os.isatty(0):
            termios.tcsetattr(0, termios.TCSANOW, before)
elif mode == "queued":
    print("Simulated denial", file=sys.stderr, flush=True)
    sys.stdin.buffer.raw.readline()
sys.exit(1 if mode in ("denied", "queued") else 0)
''')
    sudo.chmod(0o755)
    case.addCleanup(sudo.unlink)
    case.addCleanup(mode.unlink, missing_ok=True)
    # A bare invocation prints the version and command help, then exits.
    with terminal([live, *flags], env, 80, uid=uid) as term:
        term.finish()
        help_text = term.transcript[term.stdout].decode()
        case.assertIn(old, help_text)
        case.assertIn("update", help_text)
        case.assertNotIn("> ", help_text)
        term.record("ordinary account, no arguments" + suffix)
    case.assertFalse(calls.read_text() or (api / "requests").read_bytes() or state.exists())
    # Neither version equality nor public metadata errors need a private lock.
    case.publish(old)
    with terminal([live, "update", *flags], env, 80, uid=uid) as term:
        term.finish()
        answer = f"Stacksmith {old} is the latest stable version."
        if flags:
            answer += " Compared versions only. The installed file was not checked against the signed release."
        case.assertEqual(" ".join(term.transcript[term.stdout].decode().split()), answer)
        case.assertNotIn(b"Administrator access", term.transcript[term.stdout])
        term.record("ordinary account, already current" + suffix)
    # The old process must not report equality after a concurrent
    # replacement, even if the newly installed bytes match exactly.
    hold = api / "hold-check"
    case.addCleanup(hold.unlink, missing_ok=True)
    hold.touch()
    (api / "requests").write_text("")
    with terminal([live, "update", *flags], env, 80, uid=uid) as term:
        deadline = time.monotonic() + 5
        while not (api / "requests").stat().st_size and time.monotonic() < deadline:
            time.sleep(0.01)
        case.assertTrue((api / "requests").stat().st_size)
        # Hold the check until the slow-path message is visible. A second
        # timer around the same resolver used to announce this lookup twice.
        term.expect("Checking the latest stable version", error=True)
        replacement = live.with_suffix(".copy")
        shutil.copy(live, replacement)
        replacement.replace(live)
        hold.unlink()
        term.finish(1)
        case.assertIn(b"changed during the check", term.transcript[term.stderr])
        case.assertNotIn(b"latest stable version", term.transcript[term.stdout])
        case.assertNotIn(b"Checking for a newer Stacksmith release", term.transcript[term.stderr])
        case.assertEqual(term.transcript[term.stderr].count(b"Checking the latest stable version"), 1)
        term.record("ordinary account, copy replaced during version check" + suffix)
    case.publish("v0.4.0")
    with terminal([live, "update", *flags], env, 80, uid=uid) as term:
        term.finish(1)
        case.assertIn(b"Refusing a downgrade", term.transcript[term.stderr])
        term.record("ordinary account, stable older than installation" + suffix)
    (api / "latest").write_text("unreadable private metadata")
    with terminal([live, "update", *flags], env, 80, uid=uid) as term:
        term.finish(1)
        case.assertNotIn(b"private metadata", term.transcript[term.stderr])
        case.assertIn(b"stable release", term.transcript[term.stderr])
        term.record("ordinary account, unreadable release" + suffix, "private metadata")
    case.publish(new)
    # A different executable cannot silently hand off to the installation.
    other = Path("/tmp/other-copy")
    shutil.copy(live, other)
    case.addCleanup(other.unlink)
    with terminal([other, "upgrade", *flags], env, 80, uid=uid) as term:
        term.finish(1)
        message = b" ".join(term.transcript[term.stderr].split())
        case.assertIn(b"protected installation at /usr/local/bin/stacksmith", message)
        case.assertIn(b"parent directories must be owned by root", message)
        case.assertIn(b"type -a stacksmith", message)
        case.assertIn(b"ls -ld / /usr /usr/local /usr/local/bin /usr/local/bin/stacksmith", message)
        case.assertNotIn(bytes(other), message)
        term.record("ordinary account, wrong executable" + suffix)
    for args in (["update", "--json"], ["update", "cli", "--json"], ["upgrade", "--plan", "--json"]):
        result = subprocess.run([live, *args, *flags], capture_output=True, env=env, user=uid, group=uid, extra_groups=[])
        case.assertEqual(result.returncode, 1)
        case.assertEqual(json.loads(result.stdout)["error"]["code"], "operation.failed")
        case.assertFalse(result.stderr)
    for redirected in ("stdin", "stdout", "stderr"):
        out, slave = os.openpty()
        try:
            streams = {name: slave for name in ("stdin", "stdout", "stderr")}
            streams[redirected] = subprocess.DEVNULL
            result = subprocess.run([live, "update", *flags], env=env, timeout=10, user=uid, group=uid,
                                    extra_groups=[], **streams)
            case.assertEqual(result.returncode, 1)
        finally:
            os.close(slave)
            os.close(out)
    case.assertFalse(calls.read_text() or state.exists())
    for sign_in, code in (("denied", 1), ("cached", 0), ("password", 0)):
        mode.write_text(sign_in)
        with terminal([live, "update", *flags], env, 80, uid=uid) as term:
            notice = term.expect(f"to install Stacksmith {new}.")
            case.assertIn("sudo on " + socket.gethostname(), notice)
            case.assertNotIn("approval", notice)
            case.assertNotIn("plan", notice)
            if sign_in == "password":
                term.expect("Simulated system sign-in", error=True)
                case.assertFalse(termios.tcgetattr(term.stdout)[3] & termios.ECHO)
                term.send("synthetic-answer\n")
            term.finish(code)
            case.assertTrue(termios.tcgetattr(term.stdout)[3] & termios.ECHO)
            for stream in term.transcript.values():
                case.assertNotIn(b"synthetic-answer", stream)
                case.assertNotIn(b"Single-use plan ID", stream)
            if sign_in == "denied":
                case.assertIn(b"sudo stacksmith-recover", term.transcript[term.stderr])
                case.assertNotIn(b"work", term.transcript[term.stderr])
            term.record("ordinary account, " + sign_in + " sudo" + suffix)
    # Cancellation interrupts the sign-in, with no fallback or second request.
    with terminal([live, "update", *flags], env, 80, uid=uid) as term:
        term.expect("Simulated system sign-in", error=True)
        term.process.send_signal(signal.SIGINT)
        term.finish(1)
        case.assertTrue(termios.tcgetattr(term.stdout)[3] & termios.ECHO)
        term.record("ordinary account, interrupted sudo" + suffix)
    case.assertFalse(state.exists())
    active = hashlib.sha256(live.read_bytes()).hexdigest()
    binding = checksum(dict(Current=old, Tag=new, Commit="2"*40, ReleaseID="42", TagObject="2"*40,
                            Before=active, After="", Manifest=""))
    args = ["update", "cli", "--ascii", *flags]

    def handoff(kind, selection, argv):
        info = live.stat()
        installation = dict(Digest=active, Device=info.st_dev, Inode=info.st_ino, Changed=info.st_ctime_ns)
        identity = checksum([socket.gethostname(), installation, kind, selection, argv])
        return [str(live), "--local-task", kind, identity, selection, *argv]

    command = handoff("direct", binding, args)
    case.assertEqual([json.loads(line) for line in calls.read_text().splitlines()], [["--", *command]] * 4)
    mode.write_text("queued")
    # A denied request to inspect private records ends this task. Queued
    # terminal input must not trigger another attempt or select a record.
    requests = (api / "requests").read_bytes()
    with terminal([live, "resume", *flags], env, 80, uid=uid) as term:
        notice = term.expect("to read saved work and results.")
        case.assertIn("sudo on " + socket.gethostname(), notice)
        term.expect("Simulated denial", error=True)
        term.send("\n1\ny\ny\n")
        term.finish(1)
        failure = " ".join(term.transcript[term.stderr].decode().split())
        case.assertIn("Could not confirm administrator access", failure)
        case.assertIn("ask an administrator", failure)
        case.assertNotIn(b"> ", term.transcript[term.stdout])
        term.record("ordinary account, denied resume" + suffix)
    sessions = calls.read_text().splitlines()
    case.assertEqual(len(sessions), 5)
    expected = handoff("guided", "-", ["work", "--ascii", *flags])
    case.assertEqual(json.loads(sessions[-1]), ["--", *expected])
    case.assertEqual((api / "requests").read_bytes(), requests)
    case.assertFalse(state.exists())
    mode.write_text("password")
    with terminal([live, "update", *flags], env, 80, uid=uid) as term:
        term.expect("Simulated system sign-in", error=True)
        # Close the last master for stdin and stdout, keeping stderr usable.
        term.open_fds.remove(term.stdout)
        os.close(term.stdout)
        term.stdout = os.open(os.devnull, os.O_RDONLY)
        term.finish(1)
    case.assertEqual(len(calls.read_text().splitlines()), 6)
    case.assertFalse(state.exists())
    # A preview only asks for access to check the named selection. In
    # particular, neither a release pin nor a trial requests the latest
    # stable version or authorizes an installation.
    mode.write_text("denied")
    requests = (api / "requests").read_bytes()
    commit = "2" * 40
    server = "admin.mydomain.test"
    denied_previews = [
        (["update", "cli", "--tag", new, "--commit", commit], f"verify {new} against your chosen commit"),
        (["update", "cli", "--candidate", new], f"verify candidate {new} and the way back to stable"),
        (["uninstall", "cli"], "check what depends on Stacksmith"),
        (["upgrade"], "check for service updates"),
        (["join", server], "check the configured Portainer Server"),
    ]
    for task, reason in denied_previews:
        argv = [*task, "--plan"]
        with terminal([live, *argv, *flags], env, 44, uid=uid) as term:
            term.finish(1)
            notice = " ".join(term.transcript[term.stdout].decode().split())
            case.assertEqual(notice, f"I need sudo on {socket.gethostname()} to {reason}.")
            message = " ".join(term.transcript[term.stderr].decode().split())
            case.assertIn("Could not confirm the preview. No change started.", message)
            case.assertNotRegex(message, r"stacksmith-recover|apply --plan|If removal started")
            label = " ".join(argv).replace(commit, "<commit>").replace(server, "<server>")
            term.record("ordinary account, denied " + label + suffix, commit, server)
        expected = handoff("direct", "-", [*argv, "--ascii", *flags])
        case.assertEqual(json.loads(calls.read_text().splitlines()[-1]), ["--", *expected])
        case.assertEqual((api / "requests").read_bytes(), requests)
        case.assertFalse(state.exists())
    case.assertEqual(len(calls.read_text().splitlines()), 6 + len(denied_previews))
    for task in (["update", "cli"], ["uninstall", "all", "--purge"]):
        for argv in (["plan", *task], [*task, "--plan"]):
            for denied in (True, False):
                mode.write_text("denied" if denied else "password")
                with terminal([live, *argv, *flags], env, 80, uid=uid) as term:
                    if not denied:
                        term.expect("Simulated system sign-in", error=True)
                        term.process.send_signal(signal.SIGINT)
                    term.finish(1)
                    message = " ".join(term.transcript[term.stderr].decode().split())
                    case.assertIn("No change started.", message)
                    case.assertNotRegex(message, "stacksmith-recover|If removal started|Do not replay")
                    case.assertEqual("sudo stacksmith work" in message, not denied)
                    case.assertTrue(termios.tcgetattr(term.stdout)[3] & termios.ECHO)
                    phase = "denied" if denied else "interrupted"
                    term.record("ordinary account, " + phase + " " + " ".join(argv) + suffix)
    case.assertFalse(state.exists())
    mode.write_text("password")
    # Reject stale identity or release selection. Only an explicit routine
    # request with fresh matching evidence can continue without a question.
    changed = command.copy()
    changed[3] = "0"*64
    with terminal(changed, env, 80) as term:
        term.finish(71)
    case.assertFalse(state.exists())
    # Replace the installation while the stand-in is waiting for sign-in.
    # Only the independently constructed command runs in the privileged fixture.
    with terminal([live, "update", *flags], env, 80, uid=uid) as term:
        term.expect("Simulated system sign-in", error=True)
        original = live.stat()
        shutil.copy(live, replacement)
        replacement.replace(live)
        term.send("synthetic-answer\n")
        term.finish()
    case.assertEqual(json.loads(calls.read_text().splitlines()[-1]), ["--", *command])
    case.assertNotEqual(original.st_ino, live.stat().st_ino)
    case.assertEqual(hashlib.sha256(live.read_bytes()).hexdigest(), active)
    requests = (api / "requests").read_bytes()
    with terminal(command, env, 80) as term:
        term.finish(71)
        case.assertIn(b"Cannot confirm the original task", term.transcript[term.stderr])
    case.assertFalse(state.exists())
    case.assertEqual((api / "requests").read_bytes(), requests)
    command = handoff("direct", binding, args)
    case.publish(new, release_id=43)
    with terminal(command, env, 80) as term:
        term.finish(71)
        case.assertIn(b"published release changed", term.transcript[term.stderr])
    case.assertFalse(list(state.glob("plans/*.json")))
    case.publish(new)
    with terminal(command, env, 80) as term:
        term.finish()
        result = term.transcript[term.stdout].decode()
        case.assertIn(f"Stacksmith {new} installed.", result)
        case.assertNotIn("stacksmith --version", result)
        case.assertNotIn("> ", result)
        term.record("sudo child, matching helper" + suffix)
        plan, = [p.stem for p in state.glob("plans/*.json")]
    case.check_live(new)
    case.assertEqual([p.stem for p in state.glob("plans/*.used")], [plan])
