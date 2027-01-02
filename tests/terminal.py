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


def record_session(task, width, code, out, err, *private):
    """Write only expressly selected, synthetic runs with separate streams."""
    result = {"task": task, "width": width, "exit": code}
    for name, text in (("out", out), ("err", err)):
        text = text.replace("\r", "")
        if any(secret in text for secret in (*private, "example.invalid", "synthetic-answer")):
            raise AssertionError("private fixture data in terminal output")
        text = text.replace(os.uname().nodename, "cedar")
        text = re.sub(r"/tmp/tmp[\w-]+", "/tmp/lab", text)
        text = re.sub(r"stacksmith-removal-[a-f0-9]{16}\b", "stacksmith-removal-<prefix>", text)
        text = re.sub(r"\b[a-f0-9]{64}\b", "<digest-or-id>", text)
        result[name] = re.sub(r"\b[a-f0-9]{40}\b", "<commit>", text)
    # Keep all controls (including colour and newlines) escaped.
    print("Stacksmith session", json.dumps(result), flush=True)


class Terminal:
    """Separate PTYs let the test distinguish prompts/results from progress."""

    def __init__(self, argv, env, width, *, umask=-1, uid=None, cwd=None, private=()):
        self.width = width
        self.private = tuple(s.encode() for s in private)
        self.stdout, out = os.openpty()
        self.tty = os.ttyname(out)
        self.stderr, err = os.openpty()
        for fd in (out, err):
            fcntl.ioctl(fd, termios.TIOCSWINSZ, struct.pack("HHHH", 24, width, 0, 0))
        try:
            account = {} if uid is None else dict(user=uid, group=uid, extra_groups=[])
            self.process = subprocess.Popen(argv, stdin=out, stdout=out, stderr=err, env=env, cwd=cwd,
                                            umask=umask, **account)
        finally:
            os.close(out)
            os.close(err)
        self.buffers = {self.stdout: b"", self.stderr: b""}
        self.transcript = self.buffers.copy()
        self.open_fds = set(self.buffers)

    def receive(self, timeout):
        ready, _, _ = select.select(self.open_fds, [], [], timeout)
        for fd in ready:
            try:
                part = os.read(fd, 8192)
            except OSError as exc:
                if exc.errno != errno.EIO:
                    raise
                part = b""
            if not part:
                self.open_fds.remove(fd)
            self.buffers[fd] += part
            self.transcript[fd] += part
            # Fail before an expectation or exit-code error can print the
            # transcript. A value may span consecutive reads.
            if any(value in self.transcript[fd] for value in self.private):
                raise AssertionError("private fixture value appeared in a terminal stream")

    def expect(self, text, *, error=False, timeout=15):
        target = self.stderr if error else self.stdout
        deadline = time.monotonic() + timeout
        while text.encode() not in self.buffers[target]:
            remaining = deadline - time.monotonic()
            if remaining <= 0 or target not in self.open_fds:
                raise AssertionError((text, self.process.poll(), self.transcript))
            self.receive(remaining)
        before, _, self.buffers[target] = self.buffers[target].partition(text.encode())
        return before.decode().replace("\r", "")

    def send(self, text):
        os.write(self.stdout, text.encode())

    def question(self):
        return " ".join(self.expect("> ").split())

    @staticmethod
    def last_rows(view, width):
        """Last 24 physical rows of this plain-text view, including the cursor."""
        if "\x1b" in view:
            raise AssertionError(("unexpected terminal control", view))
        rows = []
        for line in view.split("\n"):
            rows.append("\n" + line[:width])
            # A long identifier may wrap on the terminal without a newline.
            for start in range(width, len(line), width):
                rows.append(line[start:start + width])
        return " ".join("".join(rows[-24:]).split())

    def finish(self, code=0):
        # Drain both channels while the command is still running. A verbose
        # fleet report can exceed a PTY buffer and block the writer.
        deadline = time.monotonic() + 15
        while self.open_fds:
            remaining = deadline - time.monotonic()
            if remaining <= 0:
                raise AssertionError(("terminal did not close", self.transcript))
            self.receive(remaining)
        actual = self.process.wait(timeout=5)
        if actual != code:
            raise AssertionError((actual, code, self.transcript))

    def record(self, task, *private):
        """Only opt-in synthetic sessions, after all safety assertions pass."""
        if self.process.poll() is None or self.open_fds:
            raise AssertionError("record only a completed fixture run")
        record_session(task, self.width, self.process.returncode,
                       self.transcript[self.stdout].decode(), self.transcript[self.stderr].decode(), *private)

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
    raise AssertionError("unexpected Tailscale request")
if args[-2] == "operator@busy":
    if os.fork() == 0:
        time.sleep(8)  # Hold the stdout pipe open after the helper exits.
        os._exit(0)
    Path(os.environ["CALLS"] + ".ready").touch()
    time.sleep(12)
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
host = args[-2].split("@")[-1]
task = args[-1].split()[1]
if task in ("status", "discover"):
    assert host == "compute"
    print(json.dumps(dict(schemaVersion=1, host=host, os="linux", arch="amd64", role="agent",
                          docker=False, containers=[], issues=["docker.unavailable"])))
    sys.exit(2)
if task == "brief":
    print(json.dumps(dict(schemaVersion=1, role="agent", observedAt="2026-12-25T00:00:00Z",
                          completeDockerInventory=True, containers=2,
                          checks={"passed":{"inventory.docker":1}, "failed":{"container.health":1}})))
    sys.exit(2)
assert task in ("doctor", "verify")
findings = [
    dict(status="passed", id="inventory.docker", severity="info", resource=host, message="Read Docker."),
    dict(status="passed", id="tailscale.connected", severity="info", resource=host, message="Connected."),
    dict(status="unverified", id="maintenance.journal-unreadable", resource=host, message="Not readable.")]
if host == "urgent":
    findings += [
        dict(status="failed", id="network.agent.funnel", severity="critical", resource=host,
             message="Check\x1b[32m access now"),
        dict(status="failed", id="container.health", resource="web", message="Container is unhealthy. Check logs."),
        dict(status="failed", id="container.health", resource="api", message="Container is unhealthy. Check logs.")]
if host == "empty":
    findings = [dict(status="unverified", id="agent.management-connectivity", resource="worker",
                     message="Verify access through Portainer.")]
print(json.dumps(dict(schemaVersion=1, host=host, findings=findings)))
sys.exit(2)
''')
            tool.chmod(0o700)

    def setUp(self):
        self.log.write_text("")

    def assert_offline(self):
        self.assertEqual(self.log.read_bytes(), b"")

    def one_shot(self, term, code=0):
        """Commands must finish with stdin still open and no keystrokes."""
        term.finish(code)
        result = term.transcript[term.stdout].decode().replace("\r", "")
        plain = re.sub(r"\033\[[0-9;]+m", "", result)
        self.assertNotIn("\x1b", plain)
        self.assertNotRegex(plain, r"(?m)^(?:> |Choose \[1\]|Page \d+/\d+|r Review findings|d Show )")
        for unexpected in ("Enter goes back.", "n next.", "p previous.", "Working"):
            self.assertNotIn(unexpected, plain)
        both = term.transcript[term.stdout] + term.transcript[term.stderr]
        for hidden in (b"PRIVATE", b"private SSH error", b"untrusted remote stderr"):
            self.assertNotIn(hidden, both)
        return plain

    def test_bare_cli_prints_version_then_help_and_exits(self):
        for width in (20, 44, 80):
            with self.subTest(width=width), tempfile.TemporaryDirectory() as work:
                env = {**self.env, "HOME": work}

                def output(*args):
                    with Terminal([self.cli, *args], env, width, cwd=work) as term:
                        plain = self.one_shot(term)
                        self.assertEqual(term.transcript[term.stderr], b"")
                        self.assert_offline()
                        self.assertEqual(list(Path(work).iterdir()), [])
                        return term.transcript[term.stdout], plain

                version, _ = output("--version")
                help_text, _ = output("--help")
                self.assertTrue(version.strip())
                bare, plain = output()
                self.assertEqual(bare, version + help_text)
                visible = Terminal.last_rows(plain, width)
                for command in ("stacksmith setup", "stacksmith status", "stacksmith --help --verbose"):
                    self.assertIn(command, visible)

                reference, full = output("--help", "--verbose")
                self.assertEqual(reference, output("--verbose", "--help")[0])
                self.assertNotEqual(reference, help_text)
                self.assertNotIn("stacksmith inspect", full)
                for name in ("setup", "doctor", "catalog", "maintenance", "backup", "rollout"):
                    self.assertIn(name, full)
                for obsolete in ("stacksmith menu", "--browse", "stacksmith help all"):
                    self.assertNotIn(obsolete, plain + full)

    def test_bare_pipe_prints_only_version_and_help(self):
        with tempfile.TemporaryDirectory() as work:
            def output(*args):
                result = subprocess.run([self.cli, *args], env={**self.env, "HOME": work}, cwd=work,
                                        input=b"1\noperator@alias\n", capture_output=True, timeout=10, check=True)
                self.assertEqual(result.stderr, b"")
                self.assertNotIn(b"\x1b", result.stdout)
                return result.stdout

            self.assertEqual(output(), output("--version") + output("--help"))
            self.assert_offline()
            self.assertEqual(list(Path(work).iterdir()), [])

    def test_invalid_task_or_destination_never_prompts_or_connects(self):
        with tempfile.TemporaryDirectory() as work:
            for args in (["menu"], ["--catalog", work], ["inspect"], ["inspect", "invalid destination"],
                         ["inspect", "operator@alias", "--browse"]):
                with self.subTest(args=args), Terminal([self.cli, *args], self.env, 44, cwd=work) as term:
                    self.assertEqual(self.one_shot(term, 1), "")
                    self.assertTrue(term.transcript[term.stderr])
                    self.assert_offline()
                    self.assertEqual(list(Path(work).iterdir()), [])

    def test_retired_probes_never_change_the_selected_host(self):
        for scope in ([], ["--host", "compute"], ["--fleet"], ["--host", "lost", "--fleet"]):
            for old in (["inspect"], ["inspect", "operator@compute"], ["doctor", "operator@compute"]):
                for flags in ([], ["--json"]):
                    args = [*old, *scope, *flags]
                    if scope:
                        args += ["--inventory", self.inv]
                    result = subprocess.run([self.cli, *args], env=self.env, text=True,
                                            capture_output=True, timeout=10)
                    self.assertEqual(result.returncode, 1, args)
                    if flags:
                        self.assertEqual(result.stderr, "")
                        self.assertEqual(json.loads(result.stdout)["error"]["code"], "operation.failed")
                    else:
                        self.assertEqual(result.stdout, "")
                    if "--host" not in scope or "--fleet" not in scope:
                        self.assertIn("retired", result.stdout + result.stderr)
                    self.assert_offline()

    def test_bad_scope_never_falls_back_to_the_local_host(self):
        for args in (["--host"], ["--host", "operator@compute"], ["--host", "absent"],
                     ["--host", "compute", "--fleet"], ["--fleet", "--config", "/fake/file"],
                     ["--host", "compute", "--catalog", "/fake/path"], ["status", "compute", "--fleet"],
                     ["--inventory", self.inv], ["--config", "/fake/file"], ["--catalog", "/fake/path"]):
            result = subprocess.run([self.cli, "--json", *args], env=self.env, text=True,
                                    capture_output=True, timeout=10, cwd=self.cli.parent)
            self.assertEqual(result.returncode, 1, args)
            self.assertEqual(json.loads(result.stdout)["error"]["code"], "operation.failed")
            self.assertEqual(result.stderr, "")
            self.assert_offline()

    def test_help_keeps_selected_scope_without_contact(self):
        scope = ["--host", "compute", "--inventory", self.inv]
        for args in (["help", "update", "--plan"], ["help", "plan", "update"]):
            for width in (20, 44, 80):
                with Terminal([self.cli, *args, *scope], self.env, width) as term:
                    output = self.one_shot(term)
                    self.assertIn(f"stacksmith plan update --host compute --inventory '{self.inv}'", output)
                    self.assertNotIn("stacksmith plan update\n", output)
                    self.assert_offline()

    def test_installed_health_names_every_check_and_respects_terminal_settings(self):
        scope = ["--host", "compute", "--inventory", self.inv]
        for width, settings, flags in ((20, {"TERM": "dumb"}, []), (44, {"NO_COLOR": ""}, []),
                                       (44, {}, ["--ascii"]), (80, {}, [])):
            for args in (["doctor"], ["doctor", "--verbose"], ["--verbose", "doctor"], ["verify"], ["verify", "--verbose"]):
                self.log.write_text("")
                with Terminal([self.cli, *args, *scope, *flags], {**self.env, **settings}, width) as term:
                    report = " ".join(self.one_shot(term, 2).split())
                    for part in ("Health and access", "1 unverified", "2 passed", "Maintenance journal",
                                 "Docker inventory", "Tailscale connection", "unfinished", "Portainer"):
                        self.assertIn(part, report)
                    self.assertEqual("Host checks only" in report, "verify" in args)
                    self.assertEqual("inventory.docker" in report, "--verbose" in args)
                    self.assertNotIn("Connected.", report)
                    if flags or settings:
                        self.assertNotIn(b"\x1b", term.transcript[term.stdout])
                    if flags:
                        self.assertTrue(term.transcript[term.stdout].isascii())
                        if args[0] != "--verbose":
                            term.record(" ".join([*args, "--ascii", "on UTF-8 terminal"]))
                    self.assertNotIn("·", report)
                    self.assertEqual(len(self.log.read_text().splitlines()), 1)
                    self.assertIn("operator@compute", self.log.read_text())
        for flags in (["--json"], ["--json", "--verbose"], ["--verbose", "--json"]):
            result = subprocess.run([self.cli, *flags, "doctor", *scope], env=self.env, text=True,
                                    capture_output=True, timeout=10)
            self.assertEqual(result.returncode, 2)
            self.assertEqual(result.stderr, "")
            row, = json.loads(result.stdout)
            self.assertEqual([f["id"] for f in row["output"]["findings"]],
                             ["inventory.docker", "tailscale.connected", "maintenance.journal-unreadable"])

    def test_mixed_fleet_keeps_all_problems_and_selection(self):
        inventory = self.inv.with_name("operators private.yml")
        inventory.write_text(self.inv.read_text() +
                             "  urgent: {address: operator@urgent, role: agent}\n"
                             "  empty: {address: operator@empty, role: agent}\n")
        for flags in ([], ["--verbose"]):
            self.log.write_text("")
            with Terminal([self.cli, "doctor", "--fleet", "--inventory", inventory, *flags], self.env, 44) as term:
                result = self.one_shot(term, 1)
                plain = " ".join(result.split())
                for part in ("lost", "empty", "compute", "urgent", "Public Agent access", "web", "api",
                             "Container is unhealthy", "Maintenance journal", "No Docker inventory evidence",
                             "1 failed, 3 partial"):
                    self.assertIn(part, plain)
                self.assertNotIn("0 succeeded", plain)
                self.assertIn(str(inventory), result)
                self.assertEqual(len(self.log.read_text().splitlines()), 4)
                self.assertNotIn("\x1b", result)
                self.assertNotIn("[32m", result)
                self.assertIn("Check Tailscale Funnel on port 9001 now.", plain)
                self.assertNotIn("Warning: Needs attention:", plain)
                self.assertEqual(term.transcript[term.stderr].count(b"Running doctor"), 4 if flags else 0)
                term.record("doctor, mixed fleet" + (" verbose" if flags else ""))

    def test_brief_keeps_inventory_paths_private(self):
        for flags in ([], ["--verbose"]):
            args = [self.cli, "brief", "--host", "compute", "--inventory", self.inv, *flags]
            with Terminal(args, self.env, 44) as term:
                report = self.one_shot(term, 2)
                self.assertNotIn(str(self.inv), report + term.transcript[term.stderr].decode())
                task = "doctor" if flags else "brief"
                self.assertIn(f"stacksmith {task} --verbose --host compute --inventory FILE", report)
                self.assertIn("new SSH connection", " ".join(report.split()))
                self.assertNotIn("web", report)

    def test_named_status_preserves_legacy_selection_and_unknown_counts(self):
        scope = ["--host", "compute", "--inventory", self.inv]
        for flags in ([], ["--verbose"]):
            with self.subTest(flags=flags):
                self.log.write_text("")
                with Terminal([self.cli, "status", *scope, *flags], self.env, 44) as term:
                    report = " ".join(self.one_shot(term, 2).split())
                    self.assertIn("compute", report)
                    self.assertIn("number of containers is unknown", report)
                    self.assertNotIn("0 containers seen", report)
                    self.assertEqual("Inventory details" in report, bool(flags))
                self.assertEqual(len(self.log.read_text().splitlines()), 1)

        self.log.write_text("")
        results = []
        for command in ([], ["status"], ["status", "--verbose"]):
            result = subprocess.run([self.cli, *command, *scope, "--json"], env=self.env, text=True,
                                    capture_output=True, timeout=10)
            self.assertEqual(result.returncode, 2)
            self.assertEqual(result.stderr, "")
            row, = json.loads(result.stdout)
            self.assertEqual((row["name"], row["exitCode"]), ("compute", 2))
            self.assertFalse(row["output"]["docker"])
            results.append(row)
        self.assertEqual(results[0], results[1])
        self.assertEqual(results[0], results[2])
        self.assertEqual(len(self.log.read_text().splitlines()), 3)

    @staticmethod
    def catalogue_app(root, app_id, variable, *, managed=False):
        app = root / app_id
        app.mkdir(parents=True)
        spec = f"schemaVersion: 1\nname: Demo\naccess: private\nbackup: demo\ninputs: [{variable}]\n"
        names = [variable]
        if managed:
            spec += "requires: [database]\nsecrets: [{variable: DB_PASSWORD, bytes: 32}]\n"
            names.append("DB_PASSWORD")
        (app / "stacksmith.yml").write_text(spec)
        (app / ".env.example").write_text("".join(f"{name}=PRIVATE_VALUE\n" for name in names))
        (app / ".env").write_text("DB_PASSWORD=EXISTING_VALUE\n")
        variables = {name: "${" + name + "}" for name in names}
        compose = {"services": {app_id: {"environment": variables}}}
        (app / "docker-compose.yml").write_text(json.dumps(compose))
        return app

    @staticmethod
    def catalogue_state(root):
        return {p.relative_to(root): p.read_bytes() if p.is_file() else None for p in root.rglob("*")}

    def check_catalogue_read_only(self, term, root, expected):
        self.assertEqual(self.catalogue_state(root), expected)
        self.assertEqual(self.log.read_text(), "")
        output = b" ".join((term.transcript[term.stdout] + term.transcript[term.stderr]).split())
        # Existing files have their own read-only check. Displaying
        # that command must not request access or launch it here.
        output = output.replace(b"sudo stacksmith verify ", b"")
        for hidden in (b"PRIVATE_VALUE", b"EXISTING_VALUE", b"Single-use plan ID", b"Administrator access",
                       b"sudo ", b"stacksmith secrets", b"apply --plan", b"Choose [1]", b"n next.", b"p previous."):
            self.assertNotIn(hidden, output)

    def test_catalog_list_and_search_remain_noninteractive(self):
        with tempfile.TemporaryDirectory() as work:
            root = Path(work)
            self.catalogue_app(root, "alpha", "ALPHA_USER")
            self.catalogue_app(root, "notes", "NOTES_USER", managed=True)
            before = self.catalogue_state(root)
            for args, ids in ((["list"], ["alpha", "notes"]), (["search", "database"], ["notes"]),
                              (["search", "typo"], [])):
                with self.subTest(args=args):
                    argv = [self.cli, "catalog", *args, "--catalog", root]
                    with Terminal(argv, self.env, 44) as term:
                        plain = self.one_shot(term)
                        if ids:
                            self.assertIn("1 app" if len(ids) == 1 else f"{len(ids)} apps", plain)
                        else:
                            self.assertIn("No matching apps.", plain)
                            self.assertNotIn("0 apps", plain)
                            self.assertIn(f"catalog list --catalog {root}", plain)
                        self.assertNotIn("1 apps", plain)
                        for app in ("alpha", "notes"):
                            self.assertEqual(app in plain, app in ids)
                        self.assertNotIn("Review file preparation", plain)
                    run = subprocess.run([*argv, "--json"], env=self.env, input="2\ny\n", capture_output=True,
                                         text=True, timeout=10, check=True)
                    self.assertEqual(run.stderr, "")
                    self.assertEqual([row["id"] for row in json.loads(run.stdout)], ids)
                    self.assertNotIn("PRIVATE_VALUE", run.stdout)
            run = subprocess.run([self.cli, "catalog", "--catalog", root], env=self.env, input="2\ny\n",
                                 capture_output=True, text=True, timeout=10)
            self.assertEqual(run.returncode, 1)
            self.assertEqual(run.stdout, "")
            self.assertIn("terminal", run.stderr.lower())
            self.assertEqual(self.catalogue_state(root), before)
            self.assert_offline()

    def test_catalog_uses_the_selected_source_without_preparing_files(self):
        self.select_source()

    def test_verbose_catalog_uses_the_selected_source(self):
        self.select_source("--verbose")

    def select_source(self, *flags):
        with tempfile.TemporaryDirectory() as work:
            first, second = Path(work) / "A", Path(work) / "O'Neil & Co"
            for root, name in ((first, "FIRST_USER"), (second, "SECOND_USER")):
                self.catalogue_app(root, "demo", name)
            before = self.catalogue_state(Path(work))
            # Reverse the arguments so the selection must use the displayed rows.
            argv = [self.cli, "catalog", "--catalog", second, "--catalog", first, *flags]
            with Terminal(argv, {**self.env, "TERM": "dumb"}, 44) as term:
                apps = term.question()
                for part in ("1 demo", "2 demo", "App number or search term"):
                    self.assertIn(part, apps)
                self.assertLess(apps.index(str(first)), apps.index(str(second)))
                self.assertNotIn("SECOND_USER", apps)
                term.send("9\n")
                term.expect("Choose a listed", error=True)
                retry = term.question()
                self.assertIn("Same list", retry)
                self.assertNotIn("2 demo", retry)
                term.send("2\n")
                detail = term.question()
                for part in (str(second), "demo/docker-compose.yml", "SECOND_USER", "2 demo"):
                    self.assertIn(part, detail)
                self.assertNotIn("FIRST_USER", detail)
                self.assertNotIn("Review file preparation", detail)
                term.send("\n")
                term.finish()
                self.check_catalogue_read_only(term, Path(work), before)
                term.record("app in one of two checkouts, correct selection" + (" --verbose" if flags else ""))

    def test_correct_empty_explicit_catalogue_without_losing_other_sources(self):
        env = {**self.env, "TERM": "dumb", "STACKSMITH_TEST_WORKSTATION": "1"}
        with tempfile.TemporaryDirectory() as work:
            first, second, apps = [Path(work) / part for part in ("first", "second", "team apps")]
            for folder in (first, second, apps):
                folder.mkdir()
            self.catalogue_app(apps, "notes", "NOTES_USER")
            before = self.catalogue_state(apps)
            argv = [self.helper, "-test.run=^TestWorkstationPTY$", "--", "catalog", "--catalog", first]
            with Terminal([*argv[:-1], apps / "notes"], env, 44, cwd=work) as term:
                correction = term.question()
                self.assertIn("reviewed catalogue", correction)
                self.assertIn(str(apps), correction)
                self.assertNotIn("1 notes", correction)
                term.send(str(apps) + "\n")
                self.assertIn("1 notes", term.question())
                term.send("\n")
                term.finish()
                self.check_catalogue_read_only(term, apps, before)
            with Terminal(argv, env, 44, cwd=work) as term:
                self.assertIn("Absolute catalogue path", term.question())
                term.send(str(apps) + "\n")
                self.assertIn("1 notes", term.question())
                term.send("1\n")
                detail = term.question()
                self.assertIn(str(apps), detail)
                self.assertIn("NOTES_USER", detail)
                term.send("\n")
                term.finish()
                self.check_catalogue_read_only(term, apps, before)
            with Terminal([*argv, "--catalog", second], env, 80, cwd=work) as term:
                self.assertIn("To change --catalog paths", term.question())
                term.send(str(apps) + "\n")
                term.expect("Use * or Enter", error=True)
                term.question()
                term.send("*\n")
                checked = term.question()
                self.assertIn(str(first), checked)
                self.assertIn(str(second), checked)
                self.assertNotIn("1 notes", checked)
                term.send("\n")
                term.finish()

    def test_workstation_catalogue_search_keeps_the_filter_and_never_offers_preparation(self):
        env = {**self.env, "TERM": "dumb", "STACKSMITH_TEST_WORKSTATION": "1"}
        for width in (20, 44, 80):
            with self.subTest(width=width), tempfile.TemporaryDirectory() as work:
                root = Path(work)
                flags = ["--catalog", root] if width == 80 else []
                argv = [self.helper, "-test.run=^TestWorkstationPTY$", "--", "catalog", *flags]
                with Terminal(argv, env, width, cwd=work) as term:
                    if not flags:
                        self.assertIn("Absolute catalogue path", term.question())
                        term.send("relative\n")
                        reason = " ".join(term.expect("path.", error=True).split())
                        self.assertIn("Use an absolute catalogue", reason)
                        self.assertIn("Absolute catalogue path", term.question())
                        term.send("*\n")
                    self.assertIn("No matching apps", term.question())
                    self.catalogue_app(root, "archive", "ARCHIVE_USER")
                    self.catalogue_app(root, "notes", "NOTES_USER", managed=True)
                    self.catalogue_app(root, "queue", "QUEUE_USER", managed=True)
                    before = self.catalogue_state(root)
                    term.send("*\n")
                    self.assertIn("3 apps", term.question())
                    term.send("DaTaBaSe\n")
                    matches = term.question()
                    for part in ("2 apps", "1 notes", "2 queue"):
                        self.assertIn(part, matches)
                    self.assertNotIn("archive", matches)
                    term.send("2\n")
                    detail = term.question()
                    for part in (str(root), "queue/docker-compose.yml", "QUEUE_USER", "DB_PASSWORD",
                                 "Catalogue only. Host files, deployment and runtime health unchecked.", "Same list.", "2 queue"):
                        self.assertIn(part, detail)
                    self.assertIn("? for file comparison and Linux checks", detail)
                    for hidden in ("Review file preparation", "NOTES_USER", "archive", "1 notes", "sudo ", "fingerprint"):
                        self.assertNotIn(hidden, detail)
                    term.send("1\n")
                    detail = term.question()
                    self.assertIn("1 notes", detail)
                    self.assertIn("NOTES_USER", detail)
                    self.assertNotIn("QUEUE_USER", detail)
                    term.send("q\n")
                    self.assertIn("1 queue", term.question())
                    term.send("b\n")
                    self.assertIn("2 queue", term.question())
                    term.send("typo\n")
                    self.assertIn("No matching apps", term.question())
                    term.send("*\n")
                    self.assertIn("1 archive", term.question())
                    term.send("\n")
                    term.finish()
                    self.check_catalogue_read_only(term, root, before)

    def test_workstation_linux_steps_belong_to_the_open_app(self):
        self.compare_app()

    def test_verbose_workstation_linux_steps_belong_to_the_open_app(self):
        self.compare_app("--verbose")

    def compare_app(self, *flags):
        env = {**self.env, "TERM": "dumb", "STACKSMITH_TEST_WORKSTATION": "1"}
        for width in (20, 44, 80):
            with self.subTest(width=width), tempfile.TemporaryDirectory() as work:
                root = Path(work)
                self.catalogue_app(root, "notes", "NOTES_USER", managed=True)
                self.catalogue_app(root, "queue", "QUEUE_USER", managed=True)
                before = self.catalogue_state(root)
                argv = [self.helper, "-test.run=^TestWorkstationPTY$", "--", "catalog", "--catalog", root, *flags]
                with Terminal(argv, env, width, cwd=work) as term:
                    term.question()
                    term.send("1\n")
                    first = term.question()
                    self.assertIn("NOTES_USER", first)
                    self.assertIn("stacksmith resume", first)
                    self.assertIn("type view NUMBER", " ".join(first.split()))
                    term.send("2\n")
                    detail = term.expect("> ")
                    self.assertIn("QUEUE_USER", detail)
                    if flags:
                        self.assertNotIn("? for file comparison", " ".join(detail.split()))
                        start = detail.index("On the Linux")
                        comparison, detail = detail[start:], detail[:start]
                    else:
                        self.assertIn("? for file comparison", " ".join(detail.split()))
                        self.assertNotIn("sudo ", detail)
                        term.send("?\n")
                        comparison = term.expect("> ")
                    steps = " ".join(comparison.split())
                    self.assertNotIn("stacksmith resume", detail)
                    self.assertNotIn("type view NUMBER", " ".join(detail.split()))
                    self.assertIn("Keep existing credentials and volumes.", " ".join(detail.split()))
                    self.assertNotIn("stacksmith resume", steps)
                    self.assertIn("Missing files", steps)
                    if width >= 44 and not flags:
                        visible = Terminal.last_rows(detail + comparison, width)
                        for fact in ("QUEUE_USER", "DB_PASSWORD", "fingerprint for queue",
                                     "stacksmith secrets list queue --verbose", "sudo stacksmith verify queue"):
                            self.assertIn(fact, visible)
                    self.assertIn("fingerprint for queue", " ".join((detail+comparison).split()))
                    for step in ("On the Linux Docker host", "stacksmith secrets list queue --verbose", "sudo stacksmith verify queue",
                                 "sudo stacksmith prepare queue --plan", "Stop if they differ."):
                        self.assertIn(step, steps)
                    for noise in ("notes", "NOTES_USER", "QUEUE_USER", "Review file preparation", str(root)):
                        self.assertNotIn(noise, steps)
                    term.send("\n")
                    term.finish()
                    if width == 44:
                        term.record("workstation, compare a selected app with Linux" + (" --verbose" if flags else ""))
                self.assertEqual(self.catalogue_state(root), before)
                self.assert_offline()

    def test_large_catalogue_leaves_selected_inputs_visible(self):
        env = {**self.env, "TERM": "dumb"}
        for width in (20, 44, 80):
            with self.subTest(width=width), tempfile.TemporaryDirectory() as work:
                root = Path(work)
                for index in range(30):
                    self.catalogue_app(root, f"demo{index:02}", f"USER_{index:02}")
                before = self.catalogue_state(root)
                with Terminal([self.cli, "catalog", "--catalog", root], env, width) as term:
                    self.assertIn("30 demo29", term.question())
                    term.send("2\n")
                    detail = term.expect("> ")
                    self.assertNotIn("30 demo29", detail)
                    visible = Terminal.last_rows(detail, width)
                    for part in ("USER_01", "Deployment and runtime health unchecked.", "App number or search term", "Enter finishes."):
                        self.assertIn(part, visible)
                    term.send("30\n")
                    self.assertIn("USER_29", term.question())
                    term.send("\n")
                    term.finish()
                    self.check_catalogue_read_only(term, root, before)

    def test_catalog_default_refusal_and_interruption_leave_files_alone(self):
        env = {**self.env, "TERM": "dumb"}
        for action in ("default", "no", "eof", "signal"):
            with self.subTest(action=action), tempfile.TemporaryDirectory() as work:
                root = Path(work)
                self.catalogue_app(root, "archive", "ARCHIVE_USER")
                self.catalogue_app(root, "notes", "NOTES_USER", managed=True)
                before = self.catalogue_state(root)
                with Terminal([self.cli, "catalog", "--catalog", root], env, 44, cwd=work) as term:
                    self.assertIn("2 notes", term.question())
                    term.send("database\n")
                    self.assertIn("1 notes", term.question())
                    term.send("1\n")
                    review = term.question()
                    for part in ("NOTES_USER", "DB_PASSWORD", "Review file preparation? [y/N]", "Portainer"):
                        self.assertIn(part, review)
                    if action in ("default", "no"):
                        term.send("\n" if action == "default" else "no\n")
                        listing = term.question()
                        self.assertIn("Same list.", listing)
                        self.assertNotIn("1 notes", listing)
                        self.assertNotIn("archive", listing)
                        term.send("1\n")
                        selected = term.question()
                        self.assertIn("1 notes", selected)
                        self.assertIn("NOTES_USER", selected)
                        self.assertNotIn("archive", selected)
                        term.send("\n")
                        self.assertIn("Same list.", term.question())
                        term.send("\n")
                        term.finish()
                    else:
                        if action == "signal":
                            term.process.send_signal(signal.SIGINT)
                        else:
                            term.send("\x04")
                        term.finish(1)
                    self.check_catalogue_read_only(term, root, before)

    def test_catalogue_changes_stop_file_preparation_before_access(self):
        env = {**self.env, "TERM": "dumb"}
        for width, change in ((20, "edit"), (44, "missing"), (80, "removed checkout"),
                              (44, "docker-compose.yml"), (44, ".env.example")):
            with self.subTest(width=width, change=change), tempfile.TemporaryDirectory() as work:
                root = Path(work)
                first, second = root / "A", root / "O'Neil & Co"
                self.catalogue_app(first, "archive", "ARCHIVE_USER")
                self.catalogue_app(first, "demo", "FIRST_USER", managed=True)
                selected = self.catalogue_app(second, "demo", "SECOND_USER", managed=True)
                before = self.catalogue_state(root)
                argv = [self.cli, "catalog", "--catalog", second, "--catalog", first]
                with Terminal(argv, env, width, cwd=work) as term:
                    self.assertIn("3 apps", term.question())
                    term.send("database\n")
                    filtered = term.question()
                    self.assertIn("2 apps: database", filtered)
                    self.assertIn(str(first), filtered)
                    self.assertIn(f"2 demo (private) {second}", filtered)
                    term.send("2\n")
                    review = term.question()
                    for part in (str(second), "SECOND_USER", "DB_PASSWORD", "Review file preparation? [y/N]",
                                 "New apps only.", "Deploy later in Portainer.",
                                 "sudo stacksmith verify demo --catalog "):
                        self.assertIn(part, review)
                    check = review.split("sudo stacksmith verify demo --catalog ", 1)[1]
                    self.assertEqual(shlex.split(check.split(" For saved work", 1)[0]), [str(second)])
                    self.assertIn("stacksmith resume", review)
                    self.assertNotIn("FIRST_USER", review)
                    self.check_catalogue_read_only(term, root, before)

                    # Only the fixture changes. The other source still has
                    # a valid app with the same ID and must never take over.
                    spec = selected / "stacksmith.yml"
                    if change == "edit":
                        spec.write_text(spec.read_text().replace("name: Demo", "name: Revised"))
                    elif change == "missing":
                        spec.unlink()
                    elif change == "removed checkout":
                        second.rename(root / "moved")
                    else:
                        with (selected / change).open("a") as f:
                            f.write("\n")
                    after = self.catalogue_state(root)
                    for answer in ("y", "2"):
                        term.send(answer + "\n")
                        term.expect("changed", error=True)
                        unchanged = term.question()
                        self.assertIn("2 apps: database", unchanged)
                        self.assertIn("2 demo (private)", unchanged)
                        self.assertIn(str(second), unchanged)
                    term.send("database\n")
                    if change == "removed checkout":
                        term.expect("Cannot reload", error=True)
                    reloaded = term.question()
                    if change == "edit":
                        self.assertIn("2 demo - Revised", reloaded)
                        term.send("2\n")
                        self.assertIn("SECOND_USER", term.question())
                        term.send("\n")
                        self.assertIn("Same list.", term.question())
                    elif change == "missing":
                        self.assertIn("1 demo", reloaded)
                        self.assertNotIn("2 demo", reloaded)
                    else:
                        self.assertIn(str(second), reloaded)
                    term.send("\n")
                    term.finish()
                    self.assertNotIn(b"FIRST_USER", term.transcript[term.stdout])
                    self.check_catalogue_read_only(term, root, after)

    def test_selected_executable_with_missing_or_conflicting_path(self):
        # Exercise a bare local build and paths containing shell punctuation.
        # Only run the exact checked argument list against synthetic clients.
        with tempfile.TemporaryDirectory() as work:
            root = Path(work)
            tools = root / "tools"
            tools.mkdir()
            shutil.copy(self.cli.parent / "ssh", tools / "ssh")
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
                    result = subprocess.run([executable, "status", "--host", "compute", "--inventory", self.inv], env=env, cwd=cwd,
                                            capture_output=True, text=True, timeout=15)
                    self.assertEqual(result.returncode, 2)
                    self.assertEqual(result.stderr, "")
                    command = result.stdout.splitlines()[-1]
                    self.assertEqual(shlex.split(command), [executable, "doctor", "--host", "compute", "--inventory", str(self.inv)])
                    checked = subprocess.run(["/bin/bash", "--noprofile", "--norc", "-c", command],
                                             env=env, cwd=cwd, capture_output=True, text=True, timeout=15)
                    self.assertEqual(checked.returncode, 2, checked)
                    self.assertIn("Health and access", checked.stdout)
                    self.assertNotIn("Choose [1]", checked.stdout)
            self.assertEqual(len(self.log.read_text().splitlines()), 12)

            unsafe = root / "unsafe\nname"
            shutil.copy(self.cli, unsafe)
            result = subprocess.run([unsafe, "status", "--host", "compute", "--inventory", self.inv], env=env,
                                    capture_output=True, text=True, timeout=15)
            self.assertEqual(result.returncode, 2)
            self.assertIn("Choose the trusted Stacksmith executable", result.stdout)
            self.assertNotIn("unsafe", result.stdout)
            self.assertNotIn("stacksmith doctor", result.stdout)

    def test_interrupting_catalogue_entry_never_selects_a_default(self):
        env = {**self.env, "TERM": "dumb"}
        for supplied in (False, True):
            for action in ("eof", "signal"):
                with self.subTest(supplied=supplied, action=action), tempfile.TemporaryDirectory() as work:
                    root = Path(work)
                    self.catalogue_app(root, "demo", "DEMO_USER", managed=True)
                    before = self.catalogue_state(root)
                    flags = ["--catalog", root] if supplied else []
                    with Terminal([self.cli, "catalog", *flags], env, 20, cwd=work) as term:
                        prompt = term.question()
                        self.assertIn("1 demo", prompt)
                        self.assertNotIn("Absolute catalogue path", prompt)
                        if action == "signal":
                            term.process.send_signal(signal.SIGINT)
                        else:
                            term.send("\x04")
                        term.finish(1)
                        self.assertNotIn(b"DEMO_USER", term.transcript[term.stdout])
                        self.check_catalogue_read_only(term, root, before)

    def test_interrupted_helper_cannot_hold_terminal_open(self):
        ready = Path(str(self.log) + ".ready")
        inventory = self.inv.with_name("busy.yml")
        inventory.write_text(self.inv.read_text().replace("lost", "busy"))
        with Terminal([self.cli, "doctor", "--host", "busy", "--inventory", inventory], self.env, 44) as term:
            term.expect("Running doctor", error=True)
            deadline = time.monotonic() + 10
            while not ready.exists():
                self.assertLess(time.monotonic(), deadline)
                time.sleep(0.02)
            term.process.send_signal(signal.SIGINT)
            # Installed SSH reports each host's outcome on stdout, including
            # interrupted rows. Progress stays on stderr.
            term.expect("Interrupted during SSH.", timeout=4)
            term.finish(1)
            self.assertIn(b"busy: Failed", term.transcript[term.stdout])
            self.assertNotIn(b"Requests:", term.transcript[term.stdout])
            self.assertNotIn(b"Interrupted", term.transcript[term.stderr])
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
                self.assertIn("1 failed, 1 partial", result.stdout)
                self.assertNotIn("0 succeeded", result.stdout)
                self.assertIn("compute: Health", result.stdout)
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
            term.expect("lost")
            term.expect("Docker inventory")
            term.finish(1)
            self.assertEqual(term.transcript[term.stderr], b"")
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
                self.assertNotIn("a" * 64, result.stdout)
            else:
                self.assertIn("\nsudo stacksmith work " + "a" * 64 + "\n", result.stdout)
                self.assertNotIn("apply --plan", result.stdout)
                self.assertNotIn("Requests:", result.stdout)
            self.assertIn("outcome uncertain", result.stdout)
            self.assertIn("/var/lib/stacksmith/operations.jsonl", result.stdout)
            self.assertIn("Do not replay", result.stdout)
            self.assertNotIn("untrusted remote stderr", result.stdout)
            self.assertEqual(len(self.log.read_text().splitlines()), 1)

    def test_remote_recovery_requires_the_receipt_before_ssh(self):
        for destination in (["--host", "compute"], ["--fleet"]):
            with Terminal([self.cli, "plan", "recover", "portainer", *destination, "--inventory", self.inv],
                          {**self.env, "TERM": "dumb"}, 44) as term:
                term.finish(1)
                error = " ".join(term.transcript[term.stderr].decode().split())
                self.assertIn("APP@SNAPSHOT", error)
                self.assertIn("independent backup receipt", error)
                self.assertFalse(term.transcript[term.stdout])
                self.assert_offline()

    def test_interrupted_fleet_preview_accounts_for_every_host(self):
        fixture = subprocess.run([self.helper, "-test.run=^TestSavedPlanFixture$"],
                                 env={**self.env, "STACKSMITH_TEST_PLAN": "1"},
                                 text=True, capture_output=True, check=True, timeout=15)
        saved = json.loads(fixture.stdout.splitlines()[0])
        calls = self.log.with_name("preview-calls")
        env = {**self.env, "SAVED_PLAN": json.dumps(saved), "CALLS": str(calls), "TERM": "dumb"}
        ready = Path(str(calls) + ".ready")
        inventory = self.inv.with_name("partial.yml")
        inventory.write_text(self.inv.read_text().replace("operator@lost", "operator@busy") +
                             "  tail: {address: operator@tail, role: agent}\n")
        for flags in ((), ("--verbose",), ("--json",), ("--json", "--verbose")):
            calls.write_text("")
            ready.unlink(missing_ok=True)
            machine = "--json" in flags
            args = [self.cli, "plan", "adopt", "--component", "maintenance", "--fleet", "--inventory", inventory, *flags]
            with Terminal(args, env, 44) as term:
                deadline = time.monotonic() + 10
                while not ready.exists():
                    self.assertLess(time.monotonic(), deadline)
                    time.sleep(0.02)
                term.process.send_signal(signal.SIGINT)
                term.finish(1)
                out, error = (s.decode() for s in term.transcript.values())
                self.assertEqual(len(calls.read_text().splitlines()), 2)
                self.assertNotIn(saved["id"], out + error)
                if machine:
                    self.assertIn("error", json.loads(out))
                    self.assertFalse(error)
                else:
                    self.assertFalse(out)
                    for fact in ("Review saved: compute", "Review unconfirmed: lost", "Not contacted: tail",
                                 "sudo stacksmith work --verbose"):
                        self.assertIn(fact, " ".join(error.split()))
                    self.assertNotIn("apply --plan", error)
                    term.record("fleet preview interrupted after one host" + (" --verbose" if flags else ""))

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
            review = term.expect(command)
            self.assertEqual(term.transcript[term.stderr], b"")
            self.assertIn("Review maintenance baseline", " ".join(review.split()))
            self.assertNotIn("stacksmith resume", review)
            visible = re.sub(r"\x1b\[[0-9;]*m", "", review)
            self.assertIn("without another question", " ".join(visible.split()))
            self.assertNotIn(saved["id"], review)
            term.finish()
            self.assertEqual(term.transcript[term.stdout].decode().count(saved["id"]), 1)
        plain = subprocess.run(args, env=env, text=True, capture_output=True, check=True, timeout=15)
        self.assertEqual(plain.stderr, "")
        self.assertIn(f"\n{command}\n", plain.stdout)
        self.assertEqual(plain.stdout.count(saved["id"]), 1)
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
            self.assertNotIn("apply --plan", result.stdout)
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
        for args, code in [(["--version"], 0), (["inspect", "operator@compute"], 1),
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
        result = subprocess.run([self.cli, "status", "--host", "compute", "--inventory", self.inv], env=self.env,
                                capture_output=True, text=True, timeout=15)
        self.assertEqual(result.returncode, 2)
        self.assertEqual(result.stderr, "")
        self.assertNotIn("\033", result.stdout)
        self.assertNotIn("Working", result.stdout)
        self.assertIn(f"\nstacksmith doctor --host compute --inventory '{self.inv}'\n", result.stdout)


if __name__ == "__main__":
    unittest.main(verbosity=2)
