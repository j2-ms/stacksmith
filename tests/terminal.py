"""Linux terminal tests. Never contact a real host or change the local one."""

import errno
import fcntl
import json
import os
from pathlib import Path
import re
import select
import shlex
import shutil
import signal
import struct
import subprocess
import tempfile
import termios
import time
import unittest


class Terminal:
    """Separate PTYs let the test distinguish prompts/results from progress."""

    def __init__(self, argv, env, width, *, umask=-1):
        self.stdout, out = os.openpty()
        self.stderr, err = os.openpty()
        for fd in (out, err):
            fcntl.ioctl(fd, termios.TIOCSWINSZ, struct.pack("HHHH", 24, width, 0, 0))
        try:
            self.process = subprocess.Popen(argv, stdin=out, stdout=out, stderr=err, env=env, umask=umask)
        finally:
            os.close(out)
            os.close(err)
        self.buffers = {self.stdout: b"", self.stderr: b""}
        self.transcript = self.buffers.copy()
        self.open_fds = set(self.buffers)

    def expect(self, text, *, error=False, timeout=15):
        target = self.stderr if error else self.stdout
        deadline = time.monotonic() + timeout
        while text.encode() not in self.buffers[target]:
            remaining = deadline - time.monotonic()
            if remaining <= 0:
                raise AssertionError((text, self.transcript))
            ready, _, _ = select.select(self.open_fds, [], [], remaining)
            for fd in ready:
                try:
                    part = os.read(fd, 8192)
                except OSError as exc:
                    if exc.errno != errno.EIO:
                        raise
                    part = b""
                if not part:
                    self.open_fds.remove(fd)
                    if fd == target:
                        raise AssertionError((text, self.process.poll(), self.transcript))
                    continue
                self.buffers[fd] += part
                self.transcript[fd] += part
        before, _, self.buffers[target] = self.buffers[target].partition(text.encode())
        return before.decode().replace("\r", "")

    def send(self, text):
        os.write(self.stdout, text.encode())

    def finish(self, code=0):
        actual = self.process.wait(timeout=10)
        # Include the last lines on both channels in transcript checks, even
        # when a caller has already seen the expected prompt or result.
        for fd in list(self.open_fds):
            while select.select([fd], [], [], 0)[0]:
                try:
                    part = os.read(fd, 8192)
                except OSError as exc:
                    if exc.errno != errno.EIO:
                        raise
                    break
                if not part:
                    break
                self.transcript[fd] += part
        if actual != code:
            raise AssertionError((actual, code, self.transcript))

    def __enter__(self):
        return self

    def __exit__(self, *args):
        if self.process.poll() is None:
            self.process.kill()
        self.process.wait(timeout=5)
        os.close(self.stdout)
        os.close(self.stderr)


class Walkthrough(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.tmp = tempfile.TemporaryDirectory()
        cls.addClassCleanup(cls.tmp.cleanup)
        root = Path(cls.tmp.name)
        cls.cli = root / "stacksmith"
        cls.helper = root / "workstation.test"
        subprocess.run(["go", "build", "-o", cls.cli, "./cmd/stacksmith"], check=True)
        subprocess.run(["go", "test", "-c", "-o", cls.helper, "./cmd/stacksmith"], check=True)
        cls.log = root / "calls"
        cls.inv = root / "my fleet.yml"
        cls.inv.write_text("""schemaVersion: 1
hosts:
  compute: {address: operator@compute, role: agent}
  lost: {address: operator@lost, role: agent}
""")
        cls.env = {"PATH": f"{root}:/usr/bin:/bin", "TERM": "xterm-256color",
                   "LANG": "C.UTF-8", "HOME": str(root), "CALLS": str(cls.log)}
        for name in ("ssh", "tailscale"):
            tool = root / name
            tool.write_text(r'''#!/usr/bin/python3 -I
import json, os, sys, time
from pathlib import Path
args = sys.argv[1:]
with open(os.environ["CALLS"], "a") as log:
    print(args, file=log)
if Path(sys.argv[0]).name == "tailscale":
    assert args[0] == "ssh" and args[2:] == ["/usr/bin/python3 -I -B -"]
    assert "docker" in sys.stdin.read()
    if args[1] == "operator@busy":
        if os.fork() == 0:
            time.sleep(8)  # Hold the stdout pipe open after the helper exits.
            os._exit(0)
        Path(os.environ["CALLS"] + ".ready").touch()
        time.sleep(12)
    time.sleep(0.2)
    if args[1] == "operator@lost":
        print("private SSH error", file=sys.stderr)
        sys.exit(1)
    if args[1] == "operator@unreadable":
        print("private\x1b[32mremote output")
        print("private SSH error", file=sys.stderr)
        sys.exit(0)
    print(json.dumps(dict(host="compute", arch="amd64", os="linux", containers=[],
                          script="absent", absent=True, timer="LoadState=not-found",
                          service="LoadState=not-found")))
    sys.exit(0)
assert "-oStrictHostKeyChecking=yes" in args and "-oBatchMode=yes" in args
assert args[-1].startswith("/usr/local/bin/stacksmith ") and args[-1].endswith(" --json")
if args[-1].startswith("/usr/local/bin/stacksmith plan "):
    assert args[-2] == "operator@compute"
    assert args[-1] == "/usr/local/bin/stacksmith plan adopt --component maintenance --json"
    print(os.environ["SAVED_PLAN"])
    sys.exit(0)
if args[-2] == "operator@wrong":
    print(json.dumps(dict(schemaVersion=1, host="unrelated", findings=[])))
    sys.exit(0)
if args[-2] == "operator@lost" or " apply " in args[-1]:
    print("untrusted remote stderr", file=sys.stderr)
    sys.exit(255)
print(json.dumps(dict(schemaVersion=1, host="compute", findings=[
    dict(status="passed", id="known", resource="compute", message="Passed check"),
    dict(status="failed", id="urgent", resource="compute", message="Check\x1b[32m access now")])))
sys.exit(2)
''')
            tool.chmod(0o700)

    def setUp(self):
        self.log.write_text("")

    def test_workstation_and_linux(self):
        for workstation in (True, False):
            for width, settings, color, ascii_only in (
                (44, {"COLORFGBG": "0;15"}, True, False),
                (80, {"COLORFGBG": "15;0"}, True, False),
                (44, {"TERM": "dumb"}, False, True),
                (80, {"NO_COLOR": "1"}, False, False),
                (44, {"STACKSMITH_TEST_ASCII": "1"}, False, True),
            ):
                with self.subTest(workstation=workstation, width=width, settings=settings):
                    env = {**self.env, **settings}
                    if workstation:
                        argv = [self.helper, "-test.run=^TestWorkstationPTY$"]
                        env["STACKSMITH_TEST_WORKSTATION"] = "1"
                    else:
                        argv = [self.cli] + (["--ascii"] if "STACKSMITH_TEST_ASCII" in env else [])
                    self.log.write_text("")
                    with Terminal(argv, env, width) as term:
                        home = term.expect("> ")
                        location = "Operator workstation" if workstation else "Linux host"
                        separator = " - " if ascii_only else " · "
                        plain = re.sub(r"\033\[[0-9;]+m", "", home)
                        self.assertTrue(plain.startswith(f"\nStacksmith dev{separator}{location}\n1 "), home)
                        self.assertEqual("\033[" in home, color)
                        if ascii_only:
                            self.assertTrue(home.isascii())
                        for line in plain.splitlines():
                            self.assertLessEqual(len(line), width)
                        self.assertEqual(self.log.read_text(), "")
                        term.send("bad\n")
                        term.expect("Choose a listed", error=True)
                        term.expect("> ")
                        term.send("\n" if workstation else "10\n")
                        term.expect("> ")
                        term.send("-wrong\n")
                        term.expect("Try again", error=True)
                        term.expect("> ")
                        self.assertEqual(self.log.read_text(), "")
                        term.send("operator@alias\n")
                        term.expect("Inspecting", error=True)
                        self.assertIsNone(term.process.poll())
                        result = term.expect("> ")
                        self.assertIn("Partial inspection (exit 2)", result)
                        self.assertIn("0 containers seen", result)
                        self.assertIn("Tailscale status unknown", result)
                        self.assertIn("Review findings for operator@alias", result)
                        self.assertIn("d Show inventory details", result)
                        self.assertNotIn("shell command", result)
                        self.assertNotIn(" doctor ", result)
                        self.assertNotIn("Working", result)
                        self.assertEqual(len(self.log.read_text().splitlines()), 1)
                        term.send("d\n")
                        inventory = term.expect("> ")
                        self.assertIn("Inventory details", inventory)
                        self.assertIn("linux/amd64", inventory)
                        self.assertNotIn("d Show inventory details", inventory)
                        self.assertIn("Review findings for operator@alias", inventory)
                        term.send("r\n")
                        findings = term.expect("> ")
                        self.assertIn("Using the inspection received at", findings)
                        self.assertIn(f"operator@alias{separator}Health and access", findings)
                        self.assertIn("Reported hostname compute", findings)
                        self.assertIn("d Show all checks", findings)
                        self.assertNotIn("inventory.docker", findings)
                        term.send("d\n")
                        checks = term.expect("> ")
                        self.assertIn("inventory.docker", checks)
                        self.assertIn("remote.journals-unverified", checks)
                        self.assertNotIn("d Show all checks", checks)
                        for view in (inventory, findings, checks):
                            self.assertNotIn("Choose [1]", view)
                            self.assertNotIn(" doctor ", view)
                        term.send("\n")
                        menu = term.expect("Choose [1]")
                        self.assertNotIn("Stacksmith dev", menu)
                        if not workstation:
                            self.assertIn("Check local health and access", menu)
                        term.send("q\n")
                        term.finish()
                    calls = self.log.read_text().splitlines()
                    self.assertEqual(len(calls), 1)
                    self.assertIn("operator@alias", calls[0])

    def test_narrow_first_menu(self):
        for argv, location in (([self.cli], "Linux host"),
                               ([self.helper, "-test.run=^TestWorkstationPTY$"], "Operator workstation")):
            with Terminal(argv, {**self.env, "STACKSMITH_TEST_WORKSTATION": "1", "NO_COLOR": ""}, 20) as term:
                home = term.expect("> ")
                self.assertTrue(home.startswith(f"\nStacksmith dev\n{location}\n1 "), home)
                self.assertTrue(all(len(line) <= 20 for line in home.splitlines()))
                term.send("q\n")
                term.finish()

    def test_leaving_the_review_prompt_never_reconnects(self):
        for answer in ("b\n", "\n", "q\n", "\x04"):
            self.log.write_text("")
            with Terminal([self.cli], self.env, 44) as term:
                term.expect("> ")
                term.send("10\n")
                term.expect("> ")
                term.send("operator@alias\n")
                term.expect("Review findings for operator@alias")
                term.expect("> ")
                term.send(answer)
                if answer in ("b\n", "\n"):
                    term.expect("Choose [1]")
                    term.send("q\n")
                term.finish(1 if answer == "\x04" else 0)
            self.assertEqual(len(self.log.read_text().splitlines()), 1)

    def test_direct_inspection_finishes_without_a_menu(self):
        with tempfile.TemporaryDirectory() as tools:
            (Path(tools) / "stacksmith").symlink_to(self.cli)
            linked = {**self.env, "PATH": f"{tools}:{self.env['PATH']}"}
            for command, env, followup in (("inspect", self.env, "doctor operator@alias"),
                                           ("doctor", linked, "doctor operator@alias --verbose")):
                with Terminal([self.cli, command, "operator@alias"], env, 44) as term:
                    term.finish(2)
                    result = term.transcript[term.stdout].decode().replace("\r", "")
                    self.assertIn(f"\nstacksmith {followup}\n", result)
                    self.assertIn("Reported hostname compute", result)
                    self.assertNotIn(str(self.cli), result)
                    self.assertNotIn("Choose [1]", result)
                    self.assertNotIn("> ", result)
        self.assertEqual(len(self.log.read_text().splitlines()), 2)

    def test_menu_uses_the_selected_catalogue_without_preparing_files(self):
        with tempfile.TemporaryDirectory() as work:
            first, second = Path(work) / "A", Path(work) / "O'Neil & Co"
            for root, name in ((first, "FIRST_USER"), (second, "SECOND_USER")):
                app = root / "demo"
                app.mkdir(parents=True)
                (app / "stacksmith.yml").write_text(
                    "schemaVersion: 1\nname: Demo\naccess: private\nbackup: demo\n"
                    f"inputs: [{name}]\n")
                (app / ".env.example").write_text(f"{name}=PRIVATE_VALUE\n")
                (app / "docker-compose.yml").write_text(
                    'services:\n  demo:\n    environment: ["${' + name + '}"]\n')
            # Reverse the arguments so the selection must use the displayed rows.
            argv = [self.cli, "--catalog", second, "--catalog", first]
            with Terminal(argv, self.env, 44) as term:
                term.expect("> ")
                term.send("4\n")
                apps = term.expect("> ")
                self.assertIn("1 demo", apps)
                self.assertIn("2 demo", apps)
                self.assertLess(apps.index(str(first)), apps.index(str(second)))
                self.assertNotIn("stacksmith secrets", apps)
                term.send("9\n")
                term.expect("Choose a listed app", error=True)
                term.expect("> ")
                term.send("2\n")
                detail = term.expect("> ")
                self.assertIn(f"\n{second}\ndemo/docker-compose.yml\n", detail)
                self.assertIn("SECOND_USER", detail)
                for unexpected in ("FIRST_USER", "PRIVATE_VALUE", "Choose [1]", "Single-use plan ID"):
                    self.assertNotIn(unexpected, detail)
                term.send("b\n")
                term.expect("Choose [1]")
                term.send("q\n")
                term.finish()
        self.assertEqual(self.log.read_text(), "")

    def test_selected_executable_with_missing_or_conflicting_path(self):
        # Exercise a bare local build and paths containing shell punctuation.
        # Only run the exact checked argument list against synthetic clients.
        with tempfile.TemporaryDirectory() as work:
            root = Path(work)
            tools = root / "tools"
            tools.mkdir()
            shutil.copy(self.cli.parent / "tailscale", tools / "tailscale")
            env = {**self.env, "PATH": str(tools)}
            build = root / "O'Neil & Co"
            build.mkdir()
            shutil.copy(self.cli, build / "stacksmith")
            for conflicting in (False, True):
                if conflicting:
                    other = tools / "stacksmith"
                    other.write_text("#!/bin/sh\nexit 89\n")
                    other.chmod(0o700)
                for cwd, executable in ((build, "./stacksmith"), (root, "./O'Neil & Co/stacksmith"),
                                        (root, str(build / "stacksmith"))):
                    result = subprocess.run([executable, "inspect", "operator@alias"], env=env, cwd=cwd,
                                            capture_output=True, text=True, timeout=15)
                    self.assertEqual(result.returncode, 2)
                    self.assertEqual(result.stderr, "")
                    command = result.stdout.splitlines()[-1]
                    self.assertEqual(shlex.split(command), [executable, "doctor", "operator@alias"])
                    checked = subprocess.run(["/bin/bash", "--noprofile", "--norc", "-c", command],
                                             env=env, cwd=cwd, capture_output=True, text=True, timeout=15)
                    self.assertEqual(checked.returncode, 2, checked)
                    self.assertIn("Health and access", checked.stdout)
                    self.assertNotIn("Choose [1]", checked.stdout)
            self.assertEqual(len(self.log.read_text().splitlines()), 12)

            unsafe = root / "unsafe\nname"
            shutil.copy(self.cli, unsafe)
            result = subprocess.run([unsafe, "inspect", "operator@alias"], env=env,
                                    capture_output=True, text=True, timeout=15)
            self.assertEqual(result.returncode, 2)
            self.assertIn("Choose the trusted Stacksmith executable", result.stdout)
            self.assertNotIn("unsafe", result.stdout)
            self.assertNotIn("stacksmith doctor", result.stdout)

    def test_inspection_failure_distinguishes_connection_from_invalid_reply(self):
        for destination, step in (("operator@lost", "Tailscale SSH inspection failed"),
                                  ("operator@unreadable", "Could not read the remote observation")):
            for flags in ([], ["--json"]):
                result = subprocess.run([self.cli, "inspect", destination, *flags], env=self.env,
                                        capture_output=True, text=True, timeout=15)
                self.assertEqual(result.returncode, 1)
                if flags:
                    self.assertEqual(result.stderr, "")
                    self.assertEqual(json.loads(result.stdout)["error"]["code"], "operation.failed")
                else:
                    self.assertEqual(result.stdout, "")
                self.assertIn(step, result.stderr + result.stdout)
                self.assertNotIn("private", result.stderr + result.stdout)
                self.assertNotIn("\x1b", result.stderr + result.stdout)

    def test_signals_and_eof_never_choose_defaults(self):
        for signal_input in (False, True):
            with Terminal([self.cli], self.env, 44) as term:
                term.expect("> ")
                term.send("8\n")
                term.expect("> ")
                if signal_input:
                    term.process.send_signal(signal.SIGINT)
                else:
                    term.send("\x04")
                term.finish(1)
        self.assertEqual(self.log.read_text(), "")

    def test_interrupted_helper_cannot_hold_terminal_open(self):
        ready = Path(str(self.log) + ".ready")
        with Terminal([self.cli, "inspect", "operator@busy"], self.env, 44) as term:
            term.expect("Inspecting", error=True)
            deadline = time.monotonic() + 10
            while not ready.exists():
                self.assertLess(time.monotonic(), deadline)
                time.sleep(0.02)
            term.process.send_signal(signal.SIGINT)
            term.expect("Interrupted", error=True, timeout=4)
            term.finish(1)
        self.assertEqual(len(self.log.read_text().splitlines()), 1)

    def test_wrong_host_does_not_count_as_success(self):
        inventory = self.inv.with_name("wrong.yml")
        inventory.write_text(self.inv.read_text().replace("lost", "wrong"))
        args = [self.cli, "doctor", "--fleet", "--inventory", inventory]
        for as_json in (False, True):
            result = subprocess.run([*args, *(["--json"] if as_json else [])], env=self.env,
                                    capture_output=True, text=True, timeout=15)
            self.assertEqual(result.returncode, 1)
            self.assertEqual(result.stderr, "")
            if as_json:
                first, second = json.loads(result.stdout)
                self.assertEqual(first["output"]["host"], "compute")
                self.assertEqual(second["exitCode"], 1)
                self.assertIn("unexpected response", second["error"])
            else:
                self.assertIn("1 failed, 1 partial, 0 succeeded", result.stdout)
                self.assertIn("compute - Health", result.stdout)
                self.assertNotIn("unrelated", result.stdout)

    def test_help_and_version_skip_remote_apply(self):
        self.log.write_text("")
        args = [self.cli, "apply", "--plan", "a" * 64, "--host", "compute", "--inventory", self.inv]

        def output(flag):
            with Terminal([*args, flag], self.env, 44) as term:
                term.finish()
                self.assertEqual(term.transcript[term.stderr], b"")
                self.assertTrue(term.transcript[term.stdout])
            result = subprocess.run([*args, flag, "--json"], env=self.env,
                                    text=True, capture_output=True, check=True, timeout=15)
            self.assertEqual(result.stderr, "")
            return term.transcript[term.stdout], json.loads(result.stdout)

        version = output("-v")
        self.assertEqual(version, output("--version"))
        self.assertEqual(version[1], {"schemaVersion": 1, "version": "dev"})
        self.assertEqual(output("-h"), output("--help"))
        self.assertEqual(self.log.read_text(), "")

    def test_interactive_fleet_waits_and_unknown_apply(self):
        args = ["doctor", "--fleet", "--inventory", self.inv]
        with Terminal([self.cli, *args], self.env, 44) as term:
            term.expect("Running doctor", error=True)
            term.expect("lost")
            term.expect("Check[32m access now")
            term.finish(1)
        args = ["apply", "--plan", "a" * 64, "--host", "compute", "--inventory", self.inv]
        for flags in ([], ["--json"]):
            self.log.write_text("")
            result = subprocess.run([self.cli, *args, *flags], env=self.env,
                                    text=True, capture_output=True, timeout=15)
            self.assertEqual(result.returncode, 1)
            self.assertEqual(result.stderr, "")
            if flags:
                row, = json.loads(result.stdout)
                self.assertEqual(row["exitCode"], 1)
                self.assertNotIn("output", row)
            self.assertIn("outcome uncertain", result.stdout)
            self.assertIn("/var/lib/stacksmith/operations.jsonl", result.stdout)
            self.assertIn("Do not replay", result.stdout)
            self.assertNotIn("untrusted remote stderr", result.stdout)
            self.assertEqual(len(self.log.read_text().splitlines()), 1)

    def test_named_host_plan(self):
        fixture = subprocess.run([self.helper, "-test.run=^TestSavedPlanFixture$"],
                                 env={**self.env, "STACKSMITH_TEST_PLAN": "1"},
                                 text=True, capture_output=True, check=True, timeout=15)
        saved = json.loads(fixture.stdout.splitlines()[0])
        env = {**self.env, "SAVED_PLAN": json.dumps(saved)}
        request = [self.cli, "adopt", "--component", "maintenance", "--plan"]
        args = [*request, "--host", "compute", "--inventory", self.inv]
        command = f"stacksmith apply --plan {saved['id']} --host compute --inventory '{self.inv}'"
        with Terminal(args, env, 44) as term:
            term.expect("Running plan", error=True)
            review = term.expect(command)
            self.assertIn("Review adopt maintenance", review)
            self.assertIn(f"\n{saved['id']}\n", review)
            term.finish()
        plain = subprocess.run(args, env=env, text=True, capture_output=True, check=True, timeout=15)
        self.assertEqual(plain.stderr, "")
        self.assertIn(f"\n{command}\n", plain.stdout)
        result = subprocess.run([*args, "--json"], env=env, text=True, capture_output=True,
                                check=True, timeout=15)
        self.assertEqual(result.stderr, "")
        row, = json.loads(result.stdout)
        self.assertEqual(row["exitCode"], 0)
        self.assertEqual(row["output"], saved)
        self.assertEqual(len(self.log.read_text().splitlines()), 3)

        tampered = {**env, "SAVED_PLAN": json.dumps({**saved, "id": "a" * 64})}
        result = subprocess.run([*args, "--json"], env=tampered, capture_output=True, text=True, timeout=15)
        self.assertEqual(result.returncode, 1)
        row, = json.loads(result.stdout)
        self.assertEqual(row["exitCode"], 1)
        self.assertNotIn("output", row)

        # A valid document from a different host cannot authorize the next step.
        inventory = self.inv.with_name("other-host.yml")
        inventory.write_text(self.inv.read_text().replace("compute:", "other:"))
        other = [*request, "--host", "other", "--inventory", inventory]
        for flags in ([], ["--json"]):
            result = subprocess.run([*other, *flags], env=env, capture_output=True, text=True, timeout=15)
            self.assertEqual(result.returncode, 1)
            self.assertIn("unexpected plan", result.stdout)
            self.assertNotIn(saved["id"], result.stdout)
            if flags:
                row, = json.loads(result.stdout)
                self.assertEqual(row["exitCode"], 1)
                self.assertNotIn("output", row)

    def test_remote_preview_requires_explicit_scope(self):
        for args in (["adopt", "--host", "compute"], ["adopt", "--plan", "--fleet"],
                     ["uninstall", "cli", "--plan", "--host", "compute"]):
            result = subprocess.run([self.cli, *args, "--inventory", self.inv, "--json"],
                                    env=self.env, capture_output=True, text=True, timeout=15)
            self.assertEqual(result.returncode, 1)
            self.assertEqual(json.loads(result.stdout)["error"]["code"], "operation.failed")
        self.assertEqual(self.log.read_text(), "")

    def test_json_and_pipes(self):
        for args, code in [(["--version"], 0), (["inspect", "operator@compute"], 2),
                           (["inspect", "operator@lost"], 1),
                           (["doctor", "--fleet", "--inventory", self.inv], 1),
                           (["inspect", "--help"], 0), (["--unknown"], 1)]:
            result = subprocess.run([self.cli, *args, "--json"], env=self.env,
                                    capture_output=True, text=True, timeout=15)
            self.assertEqual(result.returncode, code, result)
            self.assertEqual(result.stderr, "")
            data = json.loads(result.stdout)
            self.assertNotIn("\033", result.stdout)
            self.assertNotIn("private SSH error", result.stdout)
            if args[0] == "doctor":
                self.assertEqual([r["exitCode"] for r in data], [2, 1])
            elif code == 1:
                self.assertEqual(data["error"]["code"], "operation.failed")
            elif code == 2:
                self.assertIn("remote.journals-unverified", data["issues"])
        result = subprocess.run([self.cli, "inspect", "operator@compute"], env=self.env,
                                capture_output=True, text=True, timeout=15)
        self.assertEqual(result.returncode, 2)
        self.assertEqual(result.stderr, "")
        self.assertNotIn("\033", result.stdout)
        self.assertNotIn("Working", result.stdout)
        self.assertIn("\nstacksmith doctor operator@compute\n", result.stdout)


if __name__ == "__main__":
    unittest.main(verbosity=2)
