"""Compare both human modes of the installed CLI in a network-disabled fixture.

Use the same host as the removal tests, in a separate empty container.
A redirected change must stop at the preview. Only the explicitly selected
file preparation and baseline tests may apply a review here.
"""

import json
import re
import shlex
import socket
import subprocess
import sys
import unittest
from unittest.mock import patch

sys.path.insert(0, "/fixture")
from readiness import CLI, HOST, MOCK, PRIVATE, ROOT, STATE, Inventory
import terminal
from uninstall import InstalledHost, JOURNAL, SERVER_ID, docker_inventory


HOSTNAME = socket.gethostname()
ID = "a" * 64
ENV = {"PATH": "/usr/local/bin:/usr/bin:/bin", "TERM": "dumb", "LANG": "C.UTF-8"}
HIDDEN = (PRIVATE, "PRIVATE_VALUE", "EXISTING_VALUE")


class HumanCommands(InstalledHost):
    phase = ""

    def hidden(self):
        return HIDDEN

    def label(self, args):
        # Keep the fixture and option names in the index, never a real review ID.
        fixture = self._testMethodName.removeprefix("test_").removeprefix("verbose_").replace("_", " ")
        text = " ".join(map(str, args)).replace(HOSTNAME, "cedar")
        command = re.sub(r"[a-f0-9]{64}", "<id>", text) or "(no arguments)"
        return f"command {fixture} {self.phase}{command}"

    def run_human(self, args, codes=(0,), *, cwd=MOCK, host_report=False):
        p = subprocess.run([CLI, *args], cwd=cwd, env=ENV, stdin=subprocess.DEVNULL,
                           capture_output=True, text=True, timeout=20)
        text = p.stdout + p.stderr
        handoff = STATE / "services/notes/secrets.env"
        if handoff.exists() and handoff.read_text().strip().split("=")[-1] in text:
            self.fail("generated app value in command output")
        hidden = self.hidden()
        if any(value in text for value in hidden):
            self.fail("private fixture value in command output")
        self.assertIn(p.returncode, codes, (self.label(args), p.stdout, p.stderr))
        self.assertTrue(text.strip(), self.label(args))
        self.assertNotRegex(text, r"\x1b|(?m:^> )|\[y/N\]|Try again:|Choose \[1\]")
        if host_report:
            self.assertEqual(p.stderr, "", self.label(args))
            self.assertIn(HOSTNAME, p.stdout)
        elif p.returncode == 1:
            self.assertTrue(p.stderr.strip(), self.label(args))
        elif args and args[0] == "export":
            self.assertIn("schemaVersion", json.loads(p.stdout))
        else:
            self.assertEqual(p.stderr, "", self.label(args))
        if "licenses" not in args:
            terminal.record_session(self.label(args), "pipe", p.returncode, p.stdout, p.stderr, *hidden)
        return p

    def both(self, *args, codes=(0,), cwd=MOCK):
        plain = self.run_human(args, codes, cwd=cwd)
        extra = self.run_human((*args, "--verbose"), (plain.returncode,), cwd=cwd)
        return plain, extra

    def repeated_catalogue(self, *target):
        args = ("catalog", "search", "notes", "--catalog", MOCK, "--catalog", MOCK, *target)
        for run in self.both(*args):
            self.assertIn("path is repeated", run.stdout)
            self.assertIn("1 app", run.stdout)
            self.assertNotRegex(run.stdout, "2 apps|stacksmith catalog search")
            line, = [s for s in run.stdout.splitlines() if "stacksmith secrets list " in s]
            self.assertEqual(shlex.split(line)[1:], list(map(str, ("secrets", "list", "notes", *target, "--catalog", MOCK))))
        if not target:
            first, second = self.command(*args)
            self.assertEqual(first, second)


class Commands(HumanCommands):
    def test_output_flags(self):
        # Exercise the installed parser and renderer without a terminal.
        # Use only an empty inventory, an isolated app, and nonexistent IDs.
        # CLI replacement is covered with the release fixture's verifier.
        terminal.Walkthrough.catalogue_app(MOCK, "notes", "NOTES_USER")
        changes = [
            ("adopt",), *(("adopt", c) for c in ("agent", "all", "applications", "maintenance", "portainer", "traefik")),
            ("init", "server"), ("init", "combined"), ("init", "filter"), ("join", HOST),
            ("prepare", "notes"), ("update",), ("update", "server"), ("upgrade",),
            *(("maintenance", t) for t in ("install", "enable", "disable", "update", "update-server", "agent-v2.33.3")),
            ("backup", "portainer"), ("backup", "notes"), ("restore", "notes"), ("restore", "notes@" + ID),
            ("recover", "notes@" + ID), ("egress", "init"), ("egress", "verify"),
            ("uninstall", "cli"), ("uninstall", "services"), ("uninstall", "all"), ("uninstall", "all", "--purge"),
        ]
        other = [
            (), ("-v",), ("version",), ("--version",), ("licenses",), ("socket-filter",),
            ("status",), ("discover",), ("doctor",), ("brief",), ("export",), ("export", "--coverage"),
            ("inventory", "check"), ("setup",), ("init",), ("init", "server", "--check"), ("join",),
            ("init", "server", "--setup"), ("init", "combined", "--setup"),
            ("catalog",), ("catalog", "list"), ("catalog", "search", "notes"), ("secrets", "list", "notes"),
            ("verify",), ("verify", "notes"), ("maintenance",), ("uninstall",),
            *(("rollout", t) for t in ("next", "status", "resume", "start:cedar", "approve:" + ID, "discard:" + ID)),
            ("apply", "--plan", ID), ("apply", "--plan", ID, "--erase", HOSTNAME),
            ("resume",), ("work",), ("work", ID), ("work", "discard", ID), ("work", "removal"),
        ]
        for args in changes:
            # Both preview spellings together must still stop before dispatch.
            for run in self.both("plan", *args, "--plan", codes=(0, 1)):
                self.assertNotIn("applied (final receipt)", run.stdout)
        for args in [*other, *changes, *(("plan", *c) for c in changes)]:
            with self.subTest(task=args):
                plain, extra = self.both(*args, "--ascii", codes=(0, 1, 2))
                if args == ("licenses",):
                    original = self.run_human(args).stdout
                    self.assertEqual(plain.stdout, original)
                    self.assertEqual(extra.stdout, original)
                for run in (plain, extra):
                    if "licenses" not in args:
                        self.assertTrue((run.stdout + run.stderr).isascii(), self.label(args))
                # JSON without a command requests status. It has no human
                # startup equivalent. Neither presentation flag adds prose.
                for flags in ((), ("--verbose",), ("--ascii",), ("--verbose", "--ascii")):
                    cmd = [CLI, *args, "--json", *flags]
                    result = subprocess.run(cmd, cwd=MOCK, env=ENV, stdin=subprocess.DEVNULL,
                                            capture_output=True, text=True, timeout=20)
                    self.assertFalse(any(value in result.stdout + result.stderr for value in self.hidden()))
                    self.assertEqual(result.stderr, "")
                    self.assertEqual(result.stdout.count("\n"), 1)
                    json.loads(result.stdout)
                    if args:
                        self.assertEqual(result.returncode, plain.returncode, self.label(args))
                    else:
                        self.assertIn(result.returncode, (0, 2))
        self.assertFalse(JOURNAL.exists() or (MOCK / "actions").exists())

    def test_start_and_usage_errors(self):
        for args in ((), ("--ascii",), ("version",), ("-v",), ("--version",), ("licenses",)):
            plain, extra = self.both(*args)
            if args and args[0] != "--ascii":
                self.assertEqual(plain.stdout, extra.stdout)
        for args in (("inspect",), ("doctor", "operator@node"), ("socket-filter",),
                     ("inventory",), ("plan",), ("work", "discard"), ("apply",), ("apply", "--plan", "short"),
                     ("--host",), ("--check",), ("--config", ROOT / "bootstrap.yml"), ("--catalog", MOCK),
                     ("setup",), ("init", "server", "--setup"), ("init", "combined", "--setup"),
                     ("catalog",), ("resume",), ("join",), ("update",), ("update", "--plan"),
                     ("rollout",), ("egress",), ("secrets",), ("catalog", "search")):
            for run in self.both(*args, codes=(1,)):
                self.assertEqual(run.stdout, "")
                self.assertNotIn("apply --plan " + ID, run.stderr)
                if args[0] == "apply":
                    self.assertIn("starts the change immediately", run.stderr)
                if args[0].startswith("--"):
                    self.assertNotIn("See all commands", run.stderr)
        for args, message in (
                (("--component", "agent", "adopt"), "Use --component after adopt."),
                (("uninstall", "cli", "--reconciled", "short"), "Use --reconciled once per full plan ID."),
                (("uninstall", "cli", "--reconciled", ID, "--reconciled", ID), "Use --reconciled once per full plan ID.")):
            for run in self.both(*args, codes=(1,)):
                self.assertEqual((run.stdout, run.stderr), ("", message + "\n"))
        self.assertFalse(STATE.exists() or (MOCK / "inventory-called").exists())

    def installed_peer(self, role):
        # The simulated peer is a second process in this same closed fixture.
        # No shell, network or authentication. Never run an arbitrary request.
        ssh = CLI.with_name("ssh")
        self.assertFalse(ssh.exists())
        self.addCleanup(ssh.unlink, missing_ok=True)
        ssh.write_text("""#!/usr/local/bin/python3 -IS
import os, sys
args = sys.argv[-1].split()
assert sys.argv[-2] == "operator@fixture"
assert args[0] == "/usr/local/bin/stacksmith" and args[-1] == "--json"
assert args[1] in {"status", "discover", "doctor", "verify", "brief", "export", "catalog", "secrets", "plan", "apply"}
assert args[1] != "apply" or args[3] == open("/run/fixture/baseline").read()
assert not {"--host", "--fleet", "--inventory"}.intersection(args)
os.execv(args[0], args)
""")
        ssh.chmod(0o755)
        inv = MOCK / "selected.yml"
        inv.write_text(f"schemaVersion: 1\nhosts:\n  {HOSTNAME}: {{address: operator@fixture, role: {role}}}\n")
        (MOCK / "fleet.yml").write_bytes(inv.read_bytes())
        return inv

    def test_healthy_server(self):
        # A standalone Server on a bridge avoids the independent access
        # checks required for an Agent or a host-networked proxy.
        self.enterContext(patch.object(Inventory, "do_GET", docker_inventory))
        self.container(dict(Id=SERVER_ID, Name="/example_server", Image="sha256:" + ID,
                            State=dict(Status="running"), HostConfig=dict(NetworkMode="bridge"),
                            NetworkSettings=dict(Networks={"bridge": {}}),
                            Config=dict(Image="portainer/portainer-ce:latest", Env=["AGENT_SECRET=" + PRIVATE])))
        inv = self.installed_peer("server")
        for target in ((), ("--host", HOSTNAME), ("--fleet",),
                       ("--host", HOSTNAME, "--inventory", inv), ("--fleet", "--inventory", inv)):
            for task in ("brief", "doctor", "verify"):
                for verbose, run in enumerate(self.both(task, *target)):
                    self.assertEqual("2 passed" in run.stdout, task == "brief")
                    self.assertEqual(HOSTNAME in run.stdout, task != "brief" or bool(target))
                    self.assertNotRegex(run.stdout, r"(?i)partial|failed|unverified|new SSH connection|\nstacksmith ")
                    for check in ("inventory.docker", "tailscale.connected"):
                        self.assertEqual(run.stdout.count(check), verbose)
                    if task == "brief":
                        self.assertIn("1 container seen", run.stdout)
                        self.assertNotIn("example_server", run.stdout)
                        self.assertNotIn(str(inv), run.stdout)
                        self.assertEqual("Keep this report private" in run.stdout, bool(target))
                    else:
                        detail = " ".join(run.stdout.split())
                        if verbose:
                            self.assertIn("Passed Docker inventory", detail)
                            self.assertIn("Passed Tailscale connection", detail)
                        else:
                            self.assertIn("2 checks passed: Docker inventory and Tailscale connection", detail)
                            self.assertNotIn("Passed ", detail)
                        self.assertIn("browser sign-in", run.stdout)
                        self.assertEqual("Host checks only" in run.stdout, task == "verify")
        self.assertFalse(JOURNAL.exists() or (MOCK / "actions").exists())

    def test_host_and_fleet(self):
        self.joined_agent()
        inv = self.installed_peer("agent")
        self.both("inventory", "check")
        self.both("inventory", "check", "--inventory", inv)
        self.both("inventory", "check", "--inventory", "missing.yml", codes=(1,))
        terminal.Walkthrough.catalogue_app(MOCK, "notes", "NOTES_USER")
        single = ("--host", HOSTNAME, "--inventory", inv)
        fleet = ("--fleet", "--inventory", inv)
        for target in ((), single, fleet):
            for task in ("status", "discover", "doctor", "verify", "brief", "export"):
                self.both(task, *target, codes=(0, 2))
            self.both("export", "--coverage", *target, codes=(0, 2))
            self.both("verify", "notes", "--catalog", MOCK, *target)
            self.both("verify", "notes", *target)
            self.both("plan", "adopt", "--component", "agent", *target)
            self.both("plan", "prepare", "notes", "--catalog", MOCK, *target)
        for target in (("--host", HOSTNAME), ("--fleet",), single, fleet):
            self.both(*target, codes=(0, 2))
            # These parse as valid destinations. The selected task still
            # belongs on the original host or the rollout coordinator.
            for request in (("work",), ("work", ID), ("work", "discard", ID), ("work", "removal"),
                            *(("rollout", action) for action in ("status", "resume", "next", "start:cedar",
                                                                 "approve:" + ID, "discard:" + ID))):
                for run in self.both(*request, *target, codes=(1,)):
                    self.assertEqual(run.stdout, "")
                    self.assertIn("original Linux host" if request[0] == "work" else "coordinator", run.stderr)
                    self.assertNotRegex(run.stderr, r"SSH|approve:|discard:|apply --plan")
            for run in self.both("update", *target, codes=(1,)):
                self.assertIn("No remote update started.", run.stderr)
                scope = target if "--inventory" in target else (*target, "--inventory", "fleet.yml")
                self.assertIn("stacksmith plan update " + " ".join(map(str, scope)), run.stderr)
            if "--inventory" not in target:
                for task in ("status", "discover", "doctor", "verify", "brief", "export"):
                    self.both(task, *target, codes=(0, 2))
                self.both("export", "--coverage", *target, codes=(0, 2))
        for verbose, run in enumerate(self.both("catalog", "search", "Demo notes", "--catalog", MOCK, *single, codes=(1,))):
            self.assertIn("one word or an app ID", run.stderr)
            self.assertEqual("1,000" in run.stderr, bool(verbose))
            self.assertNotIn("Demo notes", run.stderr)
            line, = [s for s in run.stderr.splitlines() if "stacksmith catalog list " in s]
            self.assertEqual(shlex.split(line)[1:], list(map(str, ("catalog", "list", *single, "--catalog", MOCK))))
        for args in (("catalog", "list"), ("catalog", "search", "notes"), ("secrets", "list", "notes")):
            self.both(*args, "--host", HOSTNAME)
            for roots in ((), ("--catalog", MOCK)):
                for run in self.both(*args, *roots, *single):
                    if args[0] == "catalog":
                        line, = [s for s in run.stdout.splitlines() if "stacksmith secrets list " in s]
                        app = "notes" if args[1] == "search" else "APP"
                        self.assertEqual(shlex.split(line)[1:], list(map(str, ("secrets", "list", app, *single, *roots))))
        self.repeated_catalogue(*single)
        other = MOCK / "second"
        terminal.Walkthrough.catalogue_app(other, "notes", "ALT_USER")
        terminal.Walkthrough.catalogue_app(other, "queue", "QUEUE_USER", managed=True)
        roots = ("--catalog", MOCK, "--catalog", other)
        for run in self.both("catalog", "search", "notes", *roots, *single):
            commands = [shlex.split(s)[1:] for s in run.stdout.splitlines() if "stacksmith secrets list " in s]
            self.assertCountEqual(commands, [list(map(str, ("secrets", "list", "notes", "--catalog", root, *single)))
                                             for root in (MOCK, other)])
        for run in self.both("secrets", "list", "queue", *roots, *single):
            self.assertIn("QUEUE_USER", run.stdout)
            self.assertNotIn("ALT_USER", run.stdout)
            checks = [shlex.split(s)[1:] for s in run.stdout.splitlines() if "stacksmith verify " in s or "stacksmith prepare " in s]
            expected = [["verify", "queue"]]
            if "--verbose" in run.args:
                expected.append(["prepare", "queue", "--plan"])
            self.assertEqual(checks, [cmd + list(map(str, (*single, *roots))) for cmd in expected])
        for flags in ((), ("--verbose",)):
            check = self.run_human(("verify", "queue", *single, *roots, *flags), codes=(1,), host_report=True)
            self.assertIn("Application files unverified", check.stdout)
            self.assertNotIn("prepare ", check.stdout)
        for run in self.both("prepare", "queue", "--plan", *single, *roots):
            self.assertIn(f"Catalogues checked\n{MOCK}\n{other}\n", run.stdout)
            self.assertNotIn("Catalogue\n", run.stdout)
            self.assertEqual(run.stdout.count(str(STATE / "services/queue/secrets.env")), 1)
            self.assertIn("Save private settings (0600)", run.stdout)
        self.assertFalse((STATE / "services/queue/secrets.env").exists())
        self.both("prepare", "notes", "--catalog", MOCK, "--plan", *single)
        self.both("adopt", "agent", "--plan", *single)
        self.both("adopt", "agent")
        self.both("adopt", "--component", "agent", "--plan")
        self.remote_previews(single, fleet)
        self.both("status", "--host", "missing", "--inventory", inv, codes=(1,))
        self.both("status", "--host", HOSTNAME, "--fleet", codes=(1,))
        for task in ("status", "next", "resume", "start:" + HOSTNAME, "approve:" + ID, "discard:" + ID):
            self.both("rollout", task, codes=(0,) if task == "status" else (1,))
            self.both("rollout", task, "--inventory", inv, codes=(0,) if task == "status" else (1,))
        for target in (("--host", HOSTNAME), single):
            for flags in ((), ("--verbose",)):
                key = self.command("adopt", "agent", "--plan")["id"]
                (MOCK / "baseline").write_text(key)
                run = self.run_human(("apply", "--plan", key, *target, *flags))
                self.assertNotIn("apply --plan", run.stdout)
        self.assertFalse((MOCK / "actions").exists())

    def remote_previews(self, single, fleet):
        # One installed Agent is the full fleet here. The named-host
        # shorthand and both explicit previews must reach the same planner.
        config = ("--config", ROOT / "bootstrap.yml")
        before = JOURNAL.read_bytes()
        for selection in (("--host", HOSTNAME), ("--fleet",)):
            self.both("verify", "notes", *selection)
        for args in (("init", "server"), ("init", "server", *config), ("init", "combined"),
                     ("init", "combined", *config), ("init", "filter"), ("join", HOST), ("join", HOST, *config),
                     ("adopt",), ("adopt", "--component", "agent"),
                     *(("adopt", c) for c in ("all", "agent", "applications", "maintenance", "portainer", "traefik")),
                     ("prepare", "notes"),
                     ("maintenance", "install"), ("maintenance", "enable"), ("maintenance", "disable"),
                     ("maintenance", "update"), ("maintenance", "update-server"), ("maintenance", "agent-v2.33.3"),
                     ("update",), ("update", "server"), ("backup", "notes"), ("backup", "portainer"),
                     ("restore", "notes"), ("restore", "notes@" + ID), ("recover", "notes@" + ID),
                     ("recover", "notes"), ("egress", "init"), ("egress", "verify")):
            expected = None
            for command in (("plan", *args, *single), (*args, "--plan", *single), ("plan", *args, *fleet),
                            ("plan", *args, "--host", HOSTNAME), ("plan", *args, "--fleet")):
                for flags in ((), ("--verbose",)):
                    run = self.run_human((*command, *flags), codes=(0, 1), host_report=True)
                    if expected is None:
                        expected = run.returncode
                    self.assertEqual(run.returncode, expected)
                    self.assertNotIn("SSH response", run.stdout)
                    self.assertNotIn("unexpected plan", run.stdout)
                    if run.returncode:
                        self.assertIn("Preview blocked on", run.stdout)
                        self.assertNotIn("apply --plan", run.stdout)
                        if args[0] in ("backup", "recover", "restore"):
                            app = args[1].split("@")[0]
                            self.assertIn(f"/etc/stacksmith/recovery/{app}.json", run.stdout.splitlines())
                        if args == ("maintenance", "disable"):
                            self.assertIn("sudo stacksmith status", run.stdout.splitlines())
            if args[0] in ("backup", "recover", "restore", "update", "maintenance", "egress"):
                self.assertEqual(expected, 1, args)
            if args[0] == "prepare" or args in (("adopt",), ("adopt", "all"), ("adopt", "agent"), ("adopt", "--component", "agent")):
                self.assertEqual(expected, 0, args)
        self.assertEqual(before, JOURNAL.read_bytes())

    def test_default_catalogue_previews(self):
        terminal.Walkthrough.catalogue_app(MOCK, "notes", "NOTES_USER", managed=True)
        for flags in ((), ("--verbose",)):
            with terminal.Terminal([CLI, "catalog", *flags], ENV, 44, cwd=MOCK) as term:
                self.assertIn("1 notes", term.question())
                term.send("missing\n")
                self.assertIn("No matching apps", term.question())
                term.send("*\n")
                self.assertIn("1 notes", term.question())
                term.send("1\n")
                detail = term.question()
                self.assertIn("NOTES_USER", detail)
                self.assertIn("Review file preparation?", detail)
                term.send("y\n")
                review = term.question()
                self.assertIn("Press Enter to decide later.", review)
                self.assertNotIn("Review file preparation?", review)
                term.send("\n")
                term.finish()
                text = " ".join(term.transcript[term.stdout].decode().split())
                self.assertIn("No change started.", text)
                self.assertNotIn("Saved the review for file preparation for", text)
                self.assertNotIn(b"\r\n\r\n\r\n", term.transcript[term.stdout])
                term.record(self.label(("catalog", *flags)), *self.hidden())
        for args in (("prepare", "notes"), ("plan", "prepare", "notes"), ("prepare", "notes", "--plan")):
            for run in self.both(*args):
                self.assertIn(str(MOCK), run.stdout.splitlines())
                self.assertEqual(run.stdout.count("apply --plan "), 1)
        self.assertFalse(JOURNAL.exists() or (STATE / "services/notes/secrets.env").exists())

    def prepare_selected_app(self, app, *flags):
        key = self.command("prepare", app, "--catalog", MOCK, "--plan")["id"]
        self.phase = f"apply {app} | "
        run = self.run_human(("apply", "--plan", key, *flags))
        self.assertNotIn("apply --plan", run.stdout)
        self.assertEqual(self.command("work", key)["items"][0]["status"], "applied")
        return key

    def test_verbose_files_and_return(self):
        for app, variable in (("notes", "NOTES_USER"), ("public", "CONTACT")):
            terminal.Walkthrough.catalogue_app(MOCK, app, variable, managed=app == "notes")
            self.prepare_selected_app(app, "--verbose")

    def test_files_and_return(self):
        other = MOCK / "second"
        terminal.Walkthrough.catalogue_app(MOCK, "notes", "NOTES_USER", managed=True)
        terminal.Walkthrough.catalogue_app(MOCK, "public", "CONTACT")
        terminal.Walkthrough.catalogue_app(other, "notes", "ALT_USER")
        one = ("--catalog", MOCK)
        two = (*one, "--catalog", other)
        for roots in ((), one, two):
            self.both("catalog", "list", *roots)
            self.both("catalog", "search", "Demo", *roots)
            self.both("catalog", "search", "missing", *roots)
            self.both("secrets", "list", "notes", *roots, codes=(1,) if roots == two else (0,))
        self.repeated_catalogue()
        self.both("secrets", "list", "public", *two)
        self.both("prepare", "notes", *two, codes=(1,))
        self.both("verify", "notes", *two, codes=(1,))
        for run in self.both("verify", "notes", *one, codes=(1,)):
            self.assertIn("Managed files missing for notes", run.stderr)
            self.assertIn("/var/lib/stacksmith/services/notes", run.stderr)
            self.assertIn("stacksmith resume", run.stderr)
            self.assertNotRegex(run.stderr, "prepare notes|apply --plan")
        self.assertEqual(self.command("verify", "notes", *one, code=1)["error"]["message"],
                         "managed files missing for notes. Check the host and existing deployment before preparing anything")
        for args in (("prepare", "public"), ("prepare", "public", *two),
                     ("prepare", "notes", *one), ("prepare", "notes", "--plan", *one),
                     ("plan", "prepare", "notes", *one), ("plan", "prepare", "public", *two)):
            self.both(*args)
        self.assertFalse(JOURNAL.exists())
        for app in ("notes", "public"):
            key = self.prepare_selected_app(app)
            self.phase = "after preparation | "
            self.both("verify", app, *one)
            for row in self.both("work", key):
                self.assertEqual("Original plan" in row.stdout, "--verbose" in row.args)
                self.assertNotIn("Used marker", row.stdout.split("Operation history")[0])
                if app == "public":
                    self.assertRegex(row.stdout, "No managed files declared|No files to verify")
                    self.assertIn("CONTACT", row.stdout)
                    self.assertNotRegex(row.stdout, "verify public|Check the prepared files")
            for refused in self.both("apply", "--plan", key, codes=(1,)):
                self.assertIn("Do not replay.", " ".join(refused.stderr.split()))
                self.assertIn(f"sudo stacksmith work {key}", refused.stderr.splitlines())
        self.both("work")
        self.both("work", "removal")
        self.both("verify", "public", *two)
        for run in self.both("prepare", "notes", "--plan", *one):
            self.assertIn("Existing files and permissions verified", run.stdout)
            self.assertNotRegex(run.stdout, "Start now|apply --plan|resume")
        for run in self.both("work", "discard", ID, codes=(1,)):
            self.assertIn(f"sudo stacksmith work {ID}", run.stderr.splitlines())
        for run in self.both("work", ID, codes=(1,)):
            self.assertIn("No record for that ID", run.stderr)
            self.assertIn("sudo stacksmith work --verbose", run.stderr.splitlines())
            self.assertNotIn("plan", run.stderr)
        for run in self.both("work", "short", codes=(1,)):
            self.assertIn("full 64-character ID", run.stderr)
            self.assertIn("sudo stacksmith work --verbose", run.stderr.splitlines())
        self.assertEqual(self.command("work", ID, code=1)["error"]["message"],
                         "no record for that ID on this host. Use work to list saved plans")
        self.both("apply", "--plan", ID, "--erase", HOSTNAME, codes=(1,))
        for flags in ((), ("--verbose",)):
            with terminal.Terminal([CLI, "resume", *flags], ENV, 44) as term:
                listing = term.expect("> ")
                if not flags:
                    self.assertIn("History", term.last_rows(listing + "> ", 44))
                    self.assertIn("5-6. superseded: prepare public", listing)
                    self.assertIn("7-12. superseded: prepare notes", listing)
                    self.assertIn("1-2. prepare notes", listing)
                    self.assertIn("Latest first.", listing)
                else:
                    self.assertIn("5.", listing)
                term.send("view 1\n")
                detail = term.question()
                self.assertIn("Host not rechecked.", detail)
                self.assertIn("NOTES_USER", detail)
                self.assertIn("sudo stacksmith verify notes --catalog /run/fixture", detail)
                self.assertNotRegex(detail, "Used marker|Journal: absent|apply --plan")
                term.send("1\n")
                term.finish()
                self.assertEqual(term.transcript[term.stdout].count(b"Host not rechecked."), 2)
                term.record(self.label(["resume", *flags]) + " view", *HIDDEN)
            verified = self.run_human(("verify", "notes", "--catalog", MOCK, *flags))
            self.assertIn("secrets.env", verified.stdout)
            self.assertNotIn("apply --plan", verified.stdout)

    def test_direct_and_explicit_previews(self):
        self.write_inputs()
        config = ("--config", ROOT / "bootstrap.yml")
        self.both("init", "server", "--check", codes=(0, 2))
        for args in (("init", "filter"), ("init", "server"), ("init", "combined"),
                     ("init", "server", *config), ("init", "combined", *config),
                     ("uninstall", "cli"), ("uninstall", "services"), ("uninstall", "all"),
                     ("uninstall", "all", "--purge")):
            for command in (args, ("plan", *args), (*args, "--plan")):
                for run in self.both(*command):
                    if args == ("uninstall", "services"):
                        self.assertIn("No managed services need removal", run.stdout)
                        self.assertNotRegex(run.stdout, "Start now|apply --plan|resume")
                        continue
                    self.assertIn("Preview only", run.stdout)
                    self.assertEqual(run.stdout.count("apply --plan "), 1)
                    if args[0] == "uninstall" and args[1] == "all":
                        self.assertEqual("CLI to remove\n" + str(CLI) in run.stdout, "--verbose" in run.args)
        services = self.command("uninstall", "services", "--plan")["id"]
        for run in self.both("work", services):
            self.assertIn("Host not rechecked.", run.stdout)
            self.assertIn("No managed services needed removal.", run.stdout)
            self.assertNotRegex(run.stdout, "Start now|Original plan|apply --plan|work discard|stacksmith resume")
        self.both("uninstall")
        for args in (("join", HOST), ("join", HOST, *config), ("upgrade",), ("update", "server"),
                     ("maintenance", "install"), ("maintenance", "enable"), ("maintenance", "disable"),
                     ("maintenance", "update"), ("maintenance", "update-server"), ("maintenance", "agent-v2.33.3"),
                     ("backup", "portainer"), ("backup", "notes"), ("restore", "notes"),
                     ("restore", "notes@" + ID), ("recover", "notes@" + ID), ("recover", "notes"),
                     ("egress", "init"), ("egress", "verify"),
                     ("uninstall", "cli", "--reconciled", ID, "--reconciled", "b" * 64)):
            # No app backup, Iron account, updater or matching Agent settings
            # exist here. These are real planner refusals, not success cases.
            for command in (args, ("plan", *args), (*args, "--plan")):
                for run in self.both(*command, codes=(1,)):
                    self.assertNotIn("apply --plan", run.stdout + run.stderr)
                    if "--reconciled" in command:
                        self.assertIn("interrupted operation", " ".join(run.stderr.split()))
                        self.assertIn("sudo stacksmith work --verbose", run.stderr.splitlines())
                        self.assertNotIn("consumed marker", run.stderr)
        self.both("plan", "update", codes=(1,))
        self.assertFalse(JOURNAL.exists() or (MOCK / "actions").exists())

    def test_component_selection(self):
        self.installed_server()
        for part in ("all", "portainer", "agent", "traefik", "maintenance", "applications"):
            for selection in ((part,), ("--component", part)):
                codes = (0,) if part in ("all", "portainer", "traefik") else (1,)
                for args in (("adopt", *selection), ("adopt", *selection, "--plan"), ("plan", "adopt", *selection)):
                    self.both(*args, codes=codes)
        self.both("adopt")
        self.both("plan", "adopt")
        self.both("adopt", "--plan")
        self.assertFalse((MOCK / "actions").exists())

    def test_missing_docker_and_return(self):
        terminal.Walkthrough.catalogue_app(MOCK, "demo", "CONTACT")
        prepare = ("prepare", "demo", "--catalog", MOCK, "--plan")
        missing = MOCK / "inventory-unavailable"
        missing.touch()
        for args in (prepare, ("adopt", "--plan"), ("backup", "demo", "--plan"),
                     ("upgrade", "--plan"), ("init", "filter", "--plan"),
                     ("restore", "demo", "--plan"), ("recover", "demo@" + ID, "--plan"),
                     ("maintenance", "install", "--plan"), ("egress", "init", "--plan")):
            for verbose, run in enumerate(self.both(*args, codes=(1,))):
                self.assertEqual(run.stdout, "")
                self.assertIn("container list could not be read", run.stderr)
                self.assertIn("Check that Docker is running", run.stderr)
                self.assertIn("\nsudo stacksmith status\n", run.stderr)
                self.assertEqual("/var/run/docker.sock" in run.stderr, bool(verbose))
                self.assertNotIn("inventory required", run.stderr)
            self.assertEqual(self.command(*args, code=1)["error"]["message"],
                             "complete local Linux Docker inventory required")
        self.assertFalse(any(STATE.glob("plans/*.json")))
        for run in self.both("status", codes=(2,)):
            self.assertIn("Docker inventory unavailable", run.stdout)
        missing.unlink()
        self.phase = "after Docker recovery | "
        for run in self.both("status", codes=(0, 2)):
            self.assertNotIn("Docker inventory unavailable", run.stdout)
        for run in self.both(*prepare):
            self.assertIn("No file changes needed", run.stdout)
            self.assertNotRegex(run.stdout, "apply --plan|resume")
        self.assertFalse(JOURNAL.exists() or (MOCK / "actions").exists())


if __name__ == "__main__":
    unittest.main()
