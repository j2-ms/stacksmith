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

    def __init__(self, argv, env, width, *, umask=-1, uid=None, cwd=None):
        self.width = width
        self.stdout, out = os.openpty()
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

    def screen(self):
        """Last 24 physical rows of this plain-text view, including the cursor."""
        view = self.expect("> ") + "> "
        if "\x1b" in view:
            raise AssertionError(("unexpected terminal control", view))
        rows = []
        for line in view.split("\n"):
            rows.append("\n" + line[:self.width])
            # A long identifier may wrap on the terminal without a newline.
            for start in range(self.width, len(line), self.width):
                rows.append(line[start:start + self.width])
        return " ".join("".join(rows[-24:]).split())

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
    host, containers = "compute", []
    if args[1] in ("operator@server", "operator@alias2", "operator@zeta"):
        host = "zeta" if args[1] == "operator@zeta" else "server"
        refreshed = "REFRESHED" in os.environ and Path(os.environ["REFRESHED"]).exists()
        health = "healthy" if host == "zeta" or refreshed else "unhealthy"
        containers.append(dict(Id="a"*64, Name="/web", Image="sha256:"+"b"*64,
                               State=dict(Status="running", Health=dict(Status=health)),
                               Config=dict(Image="portainer/portainer-ce", Env=["PRIVATE=secret"]),
                               HostConfig={}, NetworkSettings={}))
    print(json.dumps(dict(host=host, arch="amd64", os="linux", containers=containers,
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

    def assert_inspections(self, *destinations):
        self.assertEqual(self.log.read_text().splitlines(),
                         [repr(["ssh", dest, "/usr/bin/python3 -I -B -"]) for dest in destinations])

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
                        self.assertTrue(plain.startswith(f"\nStacksmith dev{separator}{location}\n"), home)
                        self.assertIn(os.uname().nodename, plain)
                        self.assertIn("Read only" if workstation else "Standard user", plain)
                        self.assertIn("\n1 ", plain)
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
                self.assertTrue(home.startswith(f"\nStacksmith dev\n{location}\n"), home)
                self.assertIn(os.uname().nodename, home)
                self.assertIn("\n1 ", home)
                self.assertTrue(all(len(line) <= 20 for line in home.splitlines()))
                term.send("q\n")
                term.finish()

    def test_inspection_views_and_a_fresh_check(self):
        for width in (20, 44, 80):
            with self.subTest(width=width), tempfile.TemporaryDirectory() as work:
                refreshed = Path(work) / "refreshed"
                env = {**self.env, "TERM": "dumb", "REFRESHED": str(refreshed)}
                self.log.write_text("")
                with Terminal([self.cli], env, width) as term:
                    self.assertIn("Choose [1]", term.screen())
                    term.send("h 10\n")
                    help_view = term.screen()
                    self.assertIn("inspect", help_view)
                    self.assertIn("Enter back.", help_view)
                    term.send("b\n")
                    self.assertIn("Choose [1]", term.screen())
                    self.assert_inspections()

                    term.send("10\n")
                    self.assertIn("destination", term.screen())
                    term.send("operator@alias2\n")
                    summary = term.screen()
                    for part in ("operator@alias2", "Reported hostname server", "web - unhealthy",
                                 "Credentials and journals unchecked", "Enter goes back.", "r ", "d "):
                        self.assertIn(part, summary)
                    received = re.search(r"\d\d:\d\d:\d\d UTC", summary).group()
                    self.assert_inspections("operator@alias2")

                    # The next observation will be different. A review must
                    # still report what was true at the time of inspection.
                    refreshed.touch()
                    term.send("r\n")
                    findings = term.screen()
                    for part in ("operator@alias2", "Health and access", "web - unhealthy",
                                 received, "Enter goes back.", "d "):
                        self.assertIn(part, findings)
                    term.send("d\n")
                    pages = [term.screen()]
                    while "n next." in pages[-1]:
                        self.assertLess(len(pages), 8)
                        term.send("n\n")
                        pages.append(term.screen())
                    for view in pages:
                        self.assertIn("Enter goes back.", view)
                        self.assertNotIn("Choose [1]", view)
                    for part in ("container.health", "remote.journals-unverified", received):
                        self.assertIn(part, " ".join(pages))
                    if width == 20:
                        self.assertIn("p previous.", pages[-1])
                        term.send("p\n")
                        self.assertIn("n next.", term.screen())
                    term.send("b\n")
                    self.assertIn("Choose [1]", term.screen())
                    self.assert_inspections("operator@alias2")

                    term.send("10\n")
                    term.screen()
                    term.send("operator@alias2\n")
                    fresh = term.screen()
                    self.assertIn("1 container seen", fresh)
                    self.assertNotIn("unhealthy", fresh)
                    term.send("q\n")
                    term.finish()
                    self.assert_inspections("operator@alias2", "operator@alias2")
                    self.assertNotIn(b"PRIVATE", term.transcript[term.stdout])

    def test_fleet_selection_and_review(self):
        for width in (20, 44, 80):
            with self.subTest(width=width), tempfile.TemporaryDirectory() as work:
                inv = Path(work) / "fleet.yml"
                inv.write_text("""schemaVersion: 1
hosts:
  server: {address: operator@server, role: server}
  zeta: {address: operator@zeta, role: server}
  lost: {address: operator@lost, role: agent}
""")
                (Path(work) / "fleet.local.yml").write_text(self.inv.read_text())
                self.log.write_text("")
                env = {**self.env, "STACKSMITH_TEST_WORKSTATION": "1", "TERM": "dumb"}
                with Terminal([self.helper, "-test.run=^TestWorkstationPTY$"], env, width, cwd=work) as term:
                    term.screen()
                    term.send("3\n")
                    self.assertIn("fleet.yml", term.screen())
                    term.send("\n")
                    selection = term.screen()
                    for part in ("fleet.yml", "operator@server", "operator@lost", "operator@zeta",
                                 "Type all or a host number to connect."):
                        self.assertIn(part, selection)
                    self.assert_inspections()
                    term.send("all\n")
                    results = term.screen()
                    for part in ("fleet.yml", "all 3 hosts", "1 failed, 2 partial, 0 succeeded",
                                 "1 lost - Failed", "2 server - Partial. web - unhealthy",
                                 "3 zeta - Partial", "No new connection.", "Host number"):
                        self.assertIn(part, results)
                    self.assert_inspections("operator@lost", "operator@server", "operator@zeta")
                    inv.unlink()
                    term.send("1\n")
                    self.assertIn("Tailscale SSH inspection failed", term.screen())
                    term.send("\n")
                    self.assertIn("2 server - Partial", term.screen())
                    term.send("2\n")
                    summary = term.screen()
                    for part in ("fleet.yml", "Selected operator@server", "web - unhealthy", "r ", "d "):
                        self.assertIn(part, summary)
                    term.send("r\n")
                    self.assertIn("web - unhealthy", term.screen())
                    term.send("d\n")
                    self.assertIn("container.health", term.screen())
                    term.send("\n")
                    again = term.screen()
                    for part in ("fleet.yml", "all 3 hosts", "2 server - Partial", "Host number"):
                        self.assertIn(part, again)
                    term.send("q\n")
                    term.finish()
                    for hidden in (b"private SSH error", b"PRIVATE", b"operator@compute", b"sudo "):
                        self.assertNotIn(hidden, term.transcript[term.stdout] + term.transcript[term.stderr])
                    self.assert_inspections("operator@lost", "operator@server", "operator@zeta")

    def test_fleet_correct_file_and_review_an_unconfirmed_alias(self):
        with tempfile.TemporaryDirectory() as work:
            inv = Path(work) / "fleet.yml"
            inv.write_text(self.inv.read_text())
            (Path(work) / "bad.yml").write_text("private: PRIVATE\n")
            chosen = Path(work) / "my fleet.yml"
            chosen.write_text("""schemaVersion: 1
hosts:
  a: {address: operator@server, role: server}
  alias2: {address: operator@alias2, role: server}
""")
            env = {**self.env, "STACKSMITH_TEST_WORKSTATION": "1", "TERM": "dumb"}
            with Terminal([self.helper, "-test.run=^TestWorkstationPTY$"], env, 44, cwd=work) as term:
                term.screen()
                term.send("3\n")
                term.screen()
                for name, problem in (("missing.yml", "Inventory file not found"),
                                      ("bad.yml", "Invalid v1 fleet inventory")):
                    term.send(name + "\n")
                    term.expect(problem, error=True)
                    self.assertIn("Inventory path", term.screen())
                term.send("\n")
                self.assertIn("operator@compute", term.screen())
                inv.write_text(chosen.read_text())
                term.send("all\n")
                term.expect("inventory changed", error=True)
                self.assertIn("Choose the inventory and scope again", term.screen())
                term.send("i\n")
                term.screen()
                term.send("my fleet.yml\n")
                self.assertIn("2 alias2 - operator@alias2", term.screen())
                self.assert_inspections()
                term.send("2\n")
                results = term.screen()
                for part in ("Fleet - host alias2", "my fleet.yml", "1 alias2 - Identity unconfirmed"):
                    self.assertIn(part, results)
                chosen.write_text(self.inv.read_text())
                term.send("1\n")
                summary = term.screen()
                for part in ("my fleet.yml", "Selected operator@alias2", "Reported hostname server",
                             "Identity unconfirmed", "r Review findings for alias2"):
                    self.assertIn(part, summary)
                term.send("r\n")
                findings = term.screen()
                self.assertIn("alias2 - Health and access", findings)
                self.assertIn("Selected operator@alias2", findings)
                term.send("b\n")
                self.assertIn("Fleet - host alias2", term.screen())
                term.send("q\n")
                term.finish()
                self.assertNotIn(b"PRIVATE", term.transcript[term.stdout] + term.transcript[term.stderr])
                self.assert_inspections("operator@alias2")

    def test_fleet_never_connects_when_leaving_the_scope_prompt(self):
        env = {**self.env, "STACKSMITH_TEST_WORKSTATION": "1", "NO_COLOR": ""}
        for answer in ("\n", "b\n", "q\n", "\x04"):
            with self.subTest(answer=answer), Terminal([self.helper, "-test.run=^TestWorkstationPTY$"],
                                                       env, 44) as term:
                term.screen()
                term.send("3\n")
                term.screen()
                term.send(str(self.inv) + "\n")
                self.assertIn("Type all or a host number", term.screen())
                term.send(answer)
                if answer in ("\n", "b\n"):
                    self.assertIn("Inventory path", term.screen())
                    term.send("q\n")
                term.finish(1 if answer == "\x04" else 0)
                self.assert_inspections()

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
                    plain = re.sub(r"\033\[[0-9;]+m", "", result)
                    self.assertIn("new SSH connection", " ".join(plain.split()))
                    self.assertIn("Reported hostname compute", result)
                    self.assertNotIn(str(self.cli), result)
                    self.assertNotIn("Choose [1]", result)
                    self.assertNotIn("> ", result)
        self.assert_inspections("operator@alias", "operator@alias")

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
        for hidden in (b"PRIVATE_VALUE", b"EXISTING_VALUE", b"Single-use plan ID", b"Administrator access",
                       b"sudo ", b"stacksmith secrets", b"apply --plan"):
            self.assertNotIn(hidden, output)

    def read_app_inputs(self, term):
        pages = []
        while True:
            page = term.screen()
            self.assertIn("Enter goes back.", page)
            self.assertNotIn("Choose [1]", page)
            pages.append(page)
            if "n next." not in page:
                return " ".join(pages)
            self.assertLess(len(pages), 8)
            term.send("n\n")

    def test_menu_uses_the_selected_catalogue_without_preparing_files(self):
        with tempfile.TemporaryDirectory() as work:
            first, second = Path(work) / "A", Path(work) / "O'Neil & Co"
            for root, name in ((first, "FIRST_USER"), (second, "SECOND_USER")):
                self.catalogue_app(root, "demo", name)
            before = self.catalogue_state(Path(work))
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
                term.expect("Choose a listed", error=True)
                term.expect("> ")
                term.send("2\n")
                detail = term.expect("> ")
                self.assertIn(f"\n{second}\ndemo/docker-compose.yml\n", detail)
                self.assertIn("SECOND_USER", detail)
                for unexpected in ("FIRST_USER", "f reviews", "Choose [1]"):
                    self.assertNotIn(unexpected, detail)
                term.send("b\n")
                again = term.expect("> ")
                self.assertIn("2 demo", again)
                self.assertNotIn("Choose [1]", again)
                term.send("\n")
                term.expect("Choose [1]")
                term.send("q\n")
                term.finish()
                self.check_catalogue_read_only(term, Path(work), before)

    def test_workstation_catalogue_search_keeps_page_and_inputs_read_only(self):
        env = {**self.env, "TERM": "dumb", "STACKSMITH_TEST_WORKSTATION": "1"}
        for width in (20, 44, 80):
            with self.subTest(width=width), tempfile.TemporaryDirectory() as work:
                root = Path(work)
                with Terminal([self.helper, "-test.run=^TestWorkstationPTY$"], env, width, cwd=work) as term:
                    term.screen()
                    term.send("4\n")
                    self.assertIn("Absolute catalogue path", term.screen())
                    term.send("\n")
                    self.assertIn("No matching apps", term.screen())
                    self.catalogue_app(root, "archive", "ARCHIVE_USER")
                    for n in range(1, 25):
                        self.catalogue_app(root, f"tool{n:02}", f"USER_{n:02}", managed=True)
                    before = self.catalogue_state(root)
                    # The original empty result stays empty until explicit reload.
                    term.send("s\n")
                    term.screen()
                    term.send("DaTaBaSe\n")
                    self.assertIn("0 apps - DaTaBaSe", term.screen())
                    term.send("r\n")
                    first = term.screen()
                    self.assertIn("24 apps - DaTaBaSe", first)
                    self.assertIn("1 tool01", first)
                    self.assertNotIn("archive", first)
                    term.send("n\n")
                    second = term.screen()
                    self.assertIn("Page 2/", second)
                    selected = re.search(r"\b(\d+) tool(\d\d)\b", second)
                    self.assertIsNotNone(selected, second)
                    row, number = selected.groups()
                    self.assertEqual(int(row), int(number))
                    term.send("1\n")
                    term.expect("Choose a listed", error=True)
                    self.assertIn("Page 2/", term.screen())
                    term.send(row + "\n")
                    inputs = self.read_app_inputs(term)
                    for part in (str(root), f"tool{number}/docker-compose.yml", f"USER_{number}",
                                 "Catalogue only. Host files unchecked.", "DB_PASSWORD"):
                        self.assertIn(part, inputs)
                    self.assertNotIn("f reviews", inputs)
                    term.send("f\n")
                    term.expect("Choose a listed key", error=True)
                    term.screen()
                    term.send("\n")
                    returned = term.screen()
                    for part in ("24 apps - DaTaBaSe", "Page 2/", f"{row} tool{number}"):
                        self.assertIn(part, returned)
                    term.send("s\n")
                    term.screen()
                    term.send("typo\n")
                    self.assertIn("No matching apps", term.screen())
                    term.send("b\n")
                    self.assertIn("1 archive", term.screen())
                    term.send("q\n")
                    term.finish()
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
                with Terminal([self.cli, "--catalog", second, "--catalog", first], env, width, cwd=work) as term:
                    term.screen()
                    term.send("5\n")
                    self.assertIn("3 apps", term.screen())
                    term.send("s\n")
                    term.screen()
                    term.send("database\n")
                    filtered = term.screen()
                    self.assertIn("2 apps - database", filtered)
                    self.assertIn(str(first), filtered)
                    if "n next." in filtered:
                        term.send("n\n")
                        filtered = term.screen()
                    self.assertIn(f"2 demo - Demo - private {second}", filtered)
                    term.send("2\n")
                    inputs = self.read_app_inputs(term)
                    for part in (str(second), "SECOND_USER", "DB_PASSWORD", "f reviews private files for demo.",
                                 "For new apps only.", "Portainer deploys the app separately."):
                        self.assertIn(part, inputs)
                    self.assertNotIn("FIRST_USER", inputs)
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
                    for key in ("f", "2"):
                        term.send(key + "\n")
                        term.expect("disappeared", error=True)
                        unchanged = term.screen()
                        self.assertIn("2 apps - database", unchanged)
                        self.assertIn("2 demo - Demo", unchanged)
                        self.assertIn(str(second), unchanged)
                    term.send("r\n")
                    if change == "removed checkout":
                        term.expect("Cannot reload", error=True)
                    reloaded = term.screen()
                    if "n next." in reloaded:
                        term.send("n\n")
                        reloaded = term.screen()
                    if change == "edit":
                        self.assertIn("2 demo - Revised", reloaded)
                        term.send("2\n")
                        self.assertIn("SECOND_USER", self.read_app_inputs(term))
                    elif change == "missing":
                        self.assertIn("1 demo", reloaded)
                        self.assertNotIn("2 demo", reloaded)
                    else:
                        self.assertIn(str(second), reloaded)
                    term.send("\x04")
                    term.finish(1)
                    self.assertNotIn(b"FIRST_USER", term.transcript[term.stdout])
                    self.check_catalogue_read_only(term, root, after)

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
