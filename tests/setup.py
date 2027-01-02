"""Guided Server and Agent setup in the isolated image from readiness.py, never a live host."""

from contextlib import contextmanager
import hashlib
import json
import os
import select
import shlex
import shutil
import signal
import stat
import sys
import termios
import unittest

sys.path.insert(0, "/fixture")
from readiness import CLI, HOST, IP, MOCK, PRIVATE, ROOT, STATE, ServerFixture, listening
from terminal import Terminal


CONFIG = ROOT / "bootstrap.yml"
TOKEN = ROOT / "cloudflare-token"
SECRET = "SyntheticSetupCredential_NeverPrint_123456"
SETUP = ("init", "server", "--setup")
ASK_TOKEN = "Cloudflare token or protected file path (hidden)"
AGENT_SECRET = ROOT / "agent-secret"
SAVE = "Save private settings on"
FIRST_PASSWORD = "Temporary password for admin (hidden)"
PASSWORD = "Disposable_Test.Value-Only_1234"


def record_setup(term, task, flags=()):
    term.record(" ".join((task, *flags)), PRIVATE, SECRET, PASSWORD)


class Setup(ServerFixture):
    def test_no_files_needs_no_approval_or_record_but_explicit_preview_still_works(self):
        app = MOCK / "catalogue" / "demo"
        app.mkdir(parents=True)
        (app / "stacksmith.yml").write_text("schemaVersion: 1\nname: Demo\naccess: private\nbackup: demo\ninputs: [DEMO_USER]\n")
        (app / ".env.example").write_text("DEMO_USER=\n")
        (app / "docker-compose.yml").write_text('services:\n  demo:\n    environment: ["${DEMO_USER}"]\n')
        args = ("prepare", "demo", "--catalog", str(app.parent))
        for flags in ((), ("--verbose",)):
            for width in (20, 44, 80):
                with self.terminal(command=(*args, *flags), width=width) as term:
                    term.finish()
                    result = " ".join(term.transcript[term.stdout].decode().split())
                    self.assertIn("No file changes needed for demo", result)
                    self.assertIn("DEMO_USER", result)
                    for unwanted in ("plan ID", "applied", "[y/N]", "> ", "Expires", "Start now", "resume"):
                        self.assertNotIn(unwanted, result)
                    record_setup(term, "installed prepare demo --catalog /run/fixture/catalogue", flags)
                self.assertFalse(list((STATE / "plans").glob("*")) or (STATE / "operations.jsonl").exists())
        preview = json.loads(self.run_cli(*args, "--plan", "--json").stdout)
        self.assertTrue((STATE / "plans" / (preview["id"] + ".json")).is_file())
        self.assertFalse((STATE / "operations.jsonl").exists())

    @contextmanager
    def terminal(self, *, width=44, umask=-1, config=None, command=SETUP):
        args = [CLI, *command]
        if config:
            args += ["--config", config]
        env = {"PATH": "/usr/bin:/bin", "TERM": "xterm", "NO_COLOR": "1", "LANG": "C.UTF-8"}
        with Terminal(args, env, width, umask=umask, private=(PRIVATE, SECRET, PASSWORD)) as term:
            yield term
            for channel in term.transcript.values():
                self.assertNotIn(b"apply --plan", channel)
                self.assertNotIn(b"Saved until", channel)
                self.assertNotIn(b"to decide as of", channel)
                self.assertNotIn(b"\x1b[", channel)
        for path in (STATE / "plans").glob("*"):
                data = path.read_bytes()
                self.assertFalse(any(s.encode() in data for s in (PRIVATE, SECRET, PASSWORD)),
                                 "private fixture value appeared in saved work")

    def prompt(self, term, expected, answer=None):
        text = " ".join(term.expect("> ").split())
        self.assertIn(expected, text)
        if answer is not None:
            term.send(answer + "\n")
        return text

    def config(self, term, devices="100.64.0.2", backups=""):
        self.prompt(term, "Portainer hostname", HOST)
        self.prompt(term, "Certificate contact email", "ops@mydomain.test")
        self.prompt(term, "Browser devices", devices)
        if devices != "loopback":
            self.prompt(term, "local processes", backups)

    def choose_role(self, term, role="server"):
        ready = self.prompt(term, "Server readiness", role)
        self.assertIn("Local checks passed", ready)
        self.assertNotIn("No plan saved", ready)
        self.assertIn("Combined", ready)

    def expect_plan(self, term, *, defer=True, role="server", verbose=False):
        # The first view keeps the decision and effect together. Ask for
        # the audit trail without losing the plan, then defer that exact ID.
        review = self.prompt(term, "Enter keeps the review for later.", "details")
        self.assertIn("Review installation", review)
        self.assertIn("Install Portainer", review)
        self.assertIn("now? [y/N]", review)
        self.assertNotIn("Single-use plan ID", review)
        self.assertNotIn("Verification", review)
        self.assertEqual("Confirm Traefik HTTPS listener" in review, verbose)
        self.assertNotIn("No change applied", review)
        report, label, decision = term.expect("> ").partition("Single-use plan ID\n")
        self.assertIn("Verification", report)
        self.assertIn("Services have not started.", " ".join(report.split()))
        self.assertTrue(label, "missing plan ID")
        plan_id = decision.partition("\n")[0]
        self.assertRegex(plan_id, r"^[0-9a-f]{64}$")
        prompt = " ".join(decision.split())
        self.assertIn("now? [y/N]", prompt)
        self.assertIn("Enter keeps the review for later.", prompt)
        plan = json.loads((STATE / "plans" / f"{plan_id}.json").read_text())
        self.assertEqual(plan["id"], plan_id)
        self.assertEqual(plan["schemaVersion"], 2)
        self.assertEqual(plan["expires"], "0001-01-01T00:00:00Z")
        self.assertEqual(plan["request"]["target"], role)
        if defer:
            term.send("\n")
            term.expect("Kept the review on")
        return plan

    def test_first_host_asks_the_goal_before_checks_or_credentials(self):
        self.first_server(())

    def test_verbose_first_host_still_separates_saving_and_installation(self):
        self.first_server(("--verbose",))

    def first_server(self, flags):
        with self.terminal(command=("setup", *flags)) as term:
            opening = self.prompt(term, "Choose 1 or 2.")
            self.assertIn("Run Portainer here", opening)
            self.assertIn("Install only the Agent here", opening)
            self.assertFalse((MOCK / "inventory-called").exists())
            self.assertNotIn("Combined", opening)
            term.send("typo\n2\n")
            correction = self.prompt(term, "Choose 1 to run Portainer")
            self.assertNotIn("How do you want to manage Docker", correction)
            self.assertFalse((MOCK / "inventory-called").exists())
            term.send("1\n")
            first = self.prompt(term, "Portainer hostname", "wrong.mydomain.test")
            self.assertEqual("Server readiness" in first, bool(flags))
            self.assertIn("A record or CNAME that resolves to " + IP, first)
            term.expect("Check DNS", error=True)
            self.prompt(term, "Enter for wrong.mydomain.test", HOST)
            self.prompt(term, "Certificate contact email", "ops@mydomain.test")
            devices = self.prompt(term, "Browser devices", "100.64.0.2")
            self.assertIn("Verify manual IPs", devices)
            self.prompt(term, "local processes", "")
            # Preserve the existing token and file-path paste behavior.
            token = self.prompt(term, ASK_TOKEN, " " + SECRET + " ")
            self.assertNotIn("Status-only peers", token)
            settings = self.prompt(term, SAVE, "y")
            self.assertEqual(str(TOKEN) in settings, bool(flags))
            self.expect_plan(term, verbose=bool(flags))
            term.finish()
            self.assertIn(b"stacksmith setup", term.transcript[term.stdout])
            self.assertEqual(b"Checking reserved" in term.transcript[term.stderr], bool(flags))
            record_setup(term, "Server, correct DNS and save, details and defer", flags)
        self.assertEqual(TOKEN.read_text(), SECRET + "\n")
        self.assertIn(HOST, CONFIG.read_text())

    def test_agent_goal_can_go_back_and_decline_contact(self):
        self.change_to_agent(())

    def test_verbose_agent_goal_can_go_back_and_decline_contact(self):
        self.change_to_agent(("--verbose",))

    def change_to_agent(self, flags):
        with self.terminal(command=("setup", *flags)) as term:
            self.prompt(term, "Choose 1 or 2", "1")
            self.prompt(term, "Portainer hostname", "b\n1")
            self.prompt(term, "Choose 1 or 2")
            agent_start = len(term.transcript[term.stdout])
            term.send("2\n")
            self.prompt(term, "Portainer hostname", "remote.mydomain.test")
            before_secret = self.prompt(term, "Shared Agent secret", " " + SECRET + " ")
            for part in (IP, "remote.mydomain.test", "GET /api/status", "status access only", "TCP 9001",
                         "private route", "Only this Server should reach the Agent"):
                self.assertIn(part, before_secret)
            self.assertLess(before_secret.index("private route"), before_secret.index("AGENT_SECRET"))
            self.assertFalse(ROOT.exists() or STATE.exists())
            settings = self.prompt(term, SAVE, "y")
            self.assertEqual(str(AGENT_SECRET) in settings, bool(flags))
            contact = self.prompt(term, "Check remote.mydomain.test? [y/N]", "")
            self.assertEqual(str(CONFIG) in contact, bool(flags))
            for part in ("administer Docker", "without credentials", "separate approval", "No forwarding changes"):
                self.assertIn(part, contact)
            term.expect("No Server contacted.")
            term.finish()
            self.assertTrue(term.transcript[term.stdout].decode().strip().endswith("stacksmith join"))
            self.assertNotIn(b"Cloudflare", term.transcript[term.stdout][agent_start:])
            self.assertNotIn(b"Cloudflare token", term.transcript[term.stdout])
            record_setup(term, "Agent, change role and decline contact", flags)
        self.assertEqual(AGENT_SECRET.read_text(), SECRET + "\n")
        self.assertEqual(stat.S_IMODE(AGENT_SECRET.stat().st_mode), 0o600)
        self.assertFalse(TOKEN.exists())
        self.assertFalse(any((STATE / "plans").glob("*.json")))
        self.assertEqual(CONFIG.read_text().strip(), "server: remote.mydomain.test")
        # Restore just the missing input without rewriting the destination.
        original = CONFIG.stat().st_ino
        AGENT_SECRET.unlink()
        with self.terminal(command=("setup",)) as term:
            self.prompt(term, "Shared Agent secret", " b ")
            term.expect("Kept the saved settings.")
            term.finish()
            self.assertNotIn(b"Choose 1 or 2", term.transcript[term.stdout])
        self.assertFalse(AGENT_SECRET.exists())
        with self.terminal(command=("join", *flags)) as term:
            self.prompt(term, "Shared Agent secret", SECRET)
            self.prompt(term, SAVE, "y")
            self.prompt(term, "Check remote.mydomain.test? [y/N]", "")
            term.finish()
            self.assertTrue(term.transcript[term.stdout].decode().strip().endswith("stacksmith join"))
            record_setup(term, "join, restore missing Agent secret and decline contact", flags)
        self.assertEqual(CONFIG.stat().st_ino, original)

    def test_agent_secret_alone_only_needs_the_missing_hostname(self):
        ROOT.mkdir(mode=0o700)
        AGENT_SECRET.write_text(SECRET + "\n")
        AGENT_SECRET.chmod(0o600)
        original = AGENT_SECRET.stat().st_ino
        with self.terminal(command=("setup",)) as term:
            first = self.prompt(term, "Portainer hostname", "remote.mydomain.test")
            self.assertIn("The Agent settings file is missing.", first)
            self.prompt(term, SAVE, "y")
            self.prompt(term, "Check remote.mydomain.test? [y/N]", "")
            term.expect("No Server contacted.")
            term.finish()
            self.assertNotIn(b"(hidden)", term.transcript[term.stdout])
        self.assertEqual(AGENT_SECRET.stat().st_ino, original)
        self.assertEqual(AGENT_SECRET.read_text(), SECRET + "\n")
        self.assertEqual(CONFIG.read_text().strip(), "server: remote.mydomain.test")
        self.assertFalse(any((STATE / "plans").glob("*.json")))

    def test_credentials_alone_cannot_choose_routing_or_a_role(self):
        ROOT.mkdir(mode=0o700)
        for path in (AGENT_SECRET, TOKEN):
            path.write_text(SECRET + "\n")
            path.chmod(0o600)
        before = [(p.read_bytes(), p.stat().st_ino) for p in (AGENT_SECRET, TOKEN)]
        for command in (("setup",), ("join",), SETUP, ("init", "combined", "--setup")):
            with self.subTest(command=command), self.terminal(command=command) as term:
                term.finish(1)
                error = " ".join(term.transcript[term.stderr].decode().split())
                self.assertIn("Restore the intended settings", error)
                self.assertIn("local routing", error)
                self.assertNotIn(b"> ", term.transcript[term.stdout])
            self.assertFalse(CONFIG.exists() or (MOCK / "inventory-called").exists() or STATE.exists())
            self.assertEqual([(p.read_bytes(), p.stat().st_ino) for p in (AGENT_SECRET, TOKEN)], before)

    def test_join_rechecks_for_a_routing_token_before_saving(self):
        ROOT.mkdir(mode=0o700)
        AGENT_SECRET.write_text(SECRET + "\n")
        AGENT_SECRET.chmod(0o600)
        with self.terminal(command=("join",)) as term:
            self.prompt(term, "Portainer hostname", "remote.mydomain.test")
            self.prompt(term, SAVE)
            TOKEN.write_text(SECRET + "\n")
            TOKEN.chmod(0o600)
            before = [(p.read_bytes(), p.stat().st_ino) for p in (AGENT_SECRET, TOKEN)]
            term.send("y\n")
            term.finish(1)
            error = " ".join(term.transcript[term.stderr].decode().split())
            self.assertIn("Restore the intended settings", error)
            self.assertNotIn(b"Check remote.mydomain.test?", term.transcript[term.stdout])
        self.assertFalse(CONFIG.exists() or any((STATE / "plans").glob("*.json")))
        self.assertEqual([(p.read_bytes(), p.stat().st_ino) for p in (AGENT_SECRET, TOKEN)], before)

    def test_restored_agent_settings_decide_routing_with_both_credentials(self):
        ROOT.mkdir(mode=0o700)
        for path in (AGENT_SECRET, TOKEN):
            path.write_text(SECRET + "\n")
            path.chmod(0o600)
        custom = MOCK / "restored agent.yml"
        for path in (custom, CONFIG):
            with self.subTest(path=path):
                path.write_text("server: remote.mydomain.test\nrouting: true\nemail: ops@mydomain.test\n")
                path.chmod(0o600)
                before = [(p.read_bytes(), p.stat().st_ino) for p in (AGENT_SECRET, TOKEN, path)]
                with self.terminal(command=("join",), config=path if path == custom else None) as term:
                    review = self.prompt(term, "Check remote.mydomain.test? [y/N]", "")
                    self.assertIn("includes Traefik for local apps", review)
                    if path == custom:
                        self.assertIn(str(custom), review)
                        self.assertFalse(CONFIG.exists())
                    term.finish()
                self.assertFalse((MOCK / "inventory-called").exists() or STATE.exists())
                self.assertEqual([(p.read_bytes(), p.stat().st_ino) for p in (AGENT_SECRET, TOKEN, path)], before)

    def test_routed_agent_checks_local_requirements_before_collecting_a_missing_secret(self):
        self.write_inputs()
        CONFIG.write_text("server: remote.mydomain.test\nrouting: true\nemail: ops@mydomain.test\n")
        original = CONFIG.read_bytes(), CONFIG.stat().st_ino
        with listening("127.0.0.2", 443), self.terminal(command=("join",)) as term:
            term.finish(1)
            self.assertIn(b"127.0.0.2:443", term.transcript[term.stderr])
            self.assertNotIn(b"(hidden)", term.transcript[term.stdout])
        TOKEN.unlink()
        with self.terminal(command=("setup",)) as term:
            term.finish(1)
            error = " ".join(term.transcript[term.stderr].decode().split())
            self.assertIn("Routing needs a dedicated Cloudflare token", error)
            self.assertIn("stacksmith join", error)
            self.assertNotIn(b"(hidden)", term.transcript[term.stdout])
        self.assertFalse(AGENT_SECRET.exists())
        TOKEN.write_text(SECRET + "_routing\n")
        TOKEN.chmod(0o600)
        with self.terminal(command=("join",)) as term:
            before = self.prompt(term, "Shared Agent secret", SECRET)
            self.assertIn("Traefik for local apps", before)
            self.prompt(term, SAVE, "details")
            self.prompt(term, str(TOKEN))
            TOKEN.write_text(SECRET + "_changed\n")
            term.send("y\n")
            term.finish(1)
            self.assertIn("private inputs changed during review", " ".join(term.transcript[term.stderr].decode().split()))
        self.assertFalse(AGENT_SECRET.exists())
        with self.terminal(command=("join",)) as term:
            self.prompt(term, "Shared Agent secret", SECRET)
            self.prompt(term, SAVE, "y")
            contact = self.prompt(term, "Check remote.mydomain.test? [y/N]", "")
            self.assertIn("includes Traefik for local apps", contact)
            term.expect("No Server contacted.")
            term.finish()
        self.assertEqual(AGENT_SECRET.read_text(), SECRET + "\n")
        self.assertEqual(TOKEN.read_text(), SECRET + "_changed\n")
        self.assertEqual((CONFIG.read_bytes(), CONFIG.stat().st_ino), original)
        self.assertFalse(any((STATE / "plans").glob("*.json")))

    def test_token_alone_does_not_imply_a_settings_file(self):
        self.write_inputs()
        CONFIG.unlink()
        original = TOKEN.read_bytes(), TOKEN.stat().st_ino
        with self.terminal(command=("setup",)) as term:
            choices = self.prompt(term, "Which service should manage Docker", "")
            self.assertIn("Cloudflare token without a settings file", choices)
            self.assertIn("restore the Agent settings", choices)
            term.finish()
        self.assertFalse(CONFIG.exists() or (MOCK / "inventory-called").exists())
        self.assertEqual((TOKEN.read_bytes(), TOKEN.stat().st_ino), original)

    def test_agent_never_needs_a_free_server_port(self):
        with listening("127.0.0.2", 443), self.terminal(command=("setup",)) as term:
            self.prompt(term, "Choose 1 or 2", "2")
            self.prompt(term, "Portainer hostname", "q")
            term.finish()
        self.assertFalse(ROOT.exists() or STATE.exists())

    def test_back_from_direct_setup_cancels_without_saving(self):
        for role in ("server", "combined"):
            with self.subTest(role=role), self.terminal(command=("init", role, "--setup")) as term:
                self.prompt(term, "Portainer hostname", "b")
                term.expect("Setup cancelled.")
                term.finish(1)
                self.assertNotIn(b"Choose 1 or 2", term.transcript[term.stdout])
                self.assertFalse(ROOT.exists() or STATE.exists())

    def tailnet(self, *, second="kite", address="100.64.0.3", identity="private-kite", extra=0, online=True):
        def device(name, stable, ip, **flags):
            return dict(ID=stable, DNSName=name + ".orchard.ts.net.", TailscaleIPs=[ip],
                        Online=True, InNetworkMap=True, **flags)
        peers = dict(one=device("fern", "private-fern", "100.64.0.2"),
                     two=device(second, identity, address),
                     other=device("studio", "private-studio", "100.64.0.4"),
                     stale=device("retired", "private-retired", "100.64.0.5", Expired=True))
        peers["two"]["Online"] = online
        for n in range(extra):
            peers[str(n)] = device(f"workstation-{n:02d}", f"fixture-{n}", f"100.64.0.{n+10}")
        status = dict(BackendState="Running", CurrentTailnet=dict(MagicDNSSuffix="orchard.ts.net"),
                      Self=device("cedar", "private-self", IP), Peer=peers)
        (MOCK / "peers").write_text(json.dumps(status))

    def test_direct_apply_reports_a_sleeping_device_and_keeps_the_plan(self):
        self.tailnet()
        with self.terminal() as term:
            self.config(term, "fern,kite")
            self.prompt(term, ASK_TOKEN, SECRET)
            review = self.prompt(term, SAVE, "y")
            self.assertIn("GET /api/status needs no sign-in.", review)
            # The ordinary two-device review should fit a 44 x 24 terminal.
            visible = Terminal.last_rows(term.expect("> "), term.width)
            for text in ("Review installation", "Sign-in and API access by IP (fixed list)",
                         "fern 100.64.0.2", "kite 100.64.0.3", "Revoke IP access",
                         "GET /api/status needs no sign-in.", "Administration requires authentication.",
                         "No automatic cleanup", "Install Portainer", "now? [y/N]"):
                self.assertIn(text, visible)
            term.send("\n")
            term.finish()
        plan_path, = (STATE / "plans").glob("*.json")
        saved = CONFIG.read_bytes(), TOKEN.read_bytes()
        self.tailnet(online=False)
        with self.terminal(command=("apply", "--plan", plan_path.stem)) as term:
            term.finish(1)
            error = " ".join(term.transcript[term.stderr].decode().split())
            for expected in ("Change did not start.", "Wake sleeping devices", "stacksmith resume"):
                self.assertIn(expected, error)
            self.assertNotIn("review was interrupted", error)
            self.assertNotIn(b"> ", term.transcript[term.stdout])
        self.tailnet()
        with self.terminal(command=("setup",)) as term:
            self.assertEqual(self.expect_plan(term)["id"], plan_path.stem)
            term.finish()
            self.assertNotIn(b"(hidden)", term.transcript[term.stdout])
        self.assertEqual((CONFIG.read_bytes(), TOKEN.read_bytes()), saved)
        self.assertFalse(any((STATE / "plans").glob("*.used")))

    def test_device_selection_is_bound_to_what_the_operator_reviewed(self):
        self.tailnet()
        with self.terminal() as term:
            self.prompt(term, "Portainer hostname", HOST)
            self.prompt(term, "Certificate contact email", "ops@mydomain.test")
            choices = self.prompt(term, "Browser devices", "fern, 2")
            self.assertIn("1. fern 2. kite 3. studio", choices)
            self.assertNotIn("retired", choices)
            self.prompt(term, "local processes", "")
            self.prompt(term, ASK_TOKEN, SECRET)
            review = self.prompt(term, SAVE)
            for selected in ("fern 100.64.0.2", "kite 100.64.0.3", "status access only"):
                self.assertEqual(review.count(selected), 1)
            self.assertNotIn("100.64.0.4", review)
            # Same name and IP with a different stable identity is a new decision.
            self.tailnet(identity="private-replacement")
            term.send("y\n")
            term.expect("missing, offline", error=True)
            prompt = self.prompt(term, "Browser devices", "fern,kite")
            self.assertNotIn("Enter for", prompt)
            self.assertFalse(CONFIG.exists() or TOKEN.exists())
            self.prompt(term, SAVE, "y")
            plan = self.expect_plan(term)
            term.finish()
            self.assertNotIn(b"private-", term.transcript[term.stdout] + term.transcript[term.stderr])
            self.assertNotIn("private-", json.dumps(plan))
        self.assertIn("private-replacement", CONFIG.read_text())
        self.assertNotIn("private-studio", CONFIG.read_text())
        original = CONFIG.read_bytes()
        token = TOKEN.stat().st_ino, TOKEN.read_bytes()
        # A stale saved selection fails closed, even for a direct apply.
        self.tailnet(address="100.64.0.30", identity="private-replacement")
        failed = self.run_cli("apply", "--plan", plan["id"], "--json", code=1)
        self.assertIn("missing, offline", failed.stdout)
        self.assertFalse(any((STATE / "plans").glob("*.used")))
        with self.terminal(command=("setup",)) as term:
            self.prompt(term, "Browser devices", "fern,kite")
            declined = self.prompt(term, "Replace the saved device list", "")
            self.assertIn("kite 100.64.0.30", declined)
            term.finish(1)
            self.assertIn("No files changed.", " ".join(term.transcript[term.stdout].decode().split()))
        self.assertEqual(CONFIG.read_bytes(), original)
        with self.terminal(command=("setup",)) as term:
            self.prompt(term, "Browser devices", "fern,kite")
            self.prompt(term, "Replace the saved device list", "y")
            fresh = self.expect_plan(term)
            term.finish()
            self.assertNotIn(b"(hidden)", term.transcript[term.stdout])
        self.assertNotEqual(fresh["id"], plan["id"])
        self.assertEqual(token, (TOKEN.stat().st_ino, TOKEN.read_bytes()))
        self.assertEqual(CONFIG.read_bytes(), original.replace(b"100.64.0.3", b"100.64.0.30"))
        self.run_cli("apply", "--plan", plan["id"], "--json", code=1)
        # Returning again should find the newer review, not ask the operator
        # to distinguish two plans for the same settings file.
        with self.terminal(command=("setup",)) as term:
            again = self.expect_plan(term)
            self.assertEqual(again["id"], fresh["id"])
            term.finish()
        # Recreate a disconnect *between* saving the correction and staging
        # the new plan. Only the obsolete review would exist on that host.
        (STATE / "plans" / (fresh["id"] + ".json")).unlink()
        with self.terminal(command=("setup",)) as term:
            self.prompt(term, "Review a new installation", "")
            term.finish()
        self.assertEqual(len(list((STATE / "plans").glob("*.json"))), 1)
        with self.terminal(command=("setup",)) as term:
            self.prompt(term, "Review a new installation", "y")
            replacement = self.expect_plan(term)
            term.finish()
            self.assertNotIn(b"(hidden)", term.transcript[term.stdout])
        self.assertNotEqual(plan["id"], replacement["id"])
        self.assertFalse(any((STATE / "plans").glob("*.used")))

    def test_long_access_list_keeps_decisions_visible_without_color(self):
        self.tailnet(extra=25)
        for width in (44, 80):
            with self.subTest(width=width), self.terminal(width=width) as term:
                if not CONFIG.exists():
                    devices = ",".join(f"workstation-{n:02d}" for n in range(25))
                    self.prompt(term, "Portainer hostname", HOST)
                    self.prompt(term, "Certificate contact email", "ops@mydomain.test")
                    self.prompt(term, "Browser devices", devices.replace("workstation-24", "out-of-range"))
                    term.expect("Choice 25 of 25.", error=True)
                    self.prompt(term, "Replacement device", "workstation-24")
                    self.prompt(term, "local processes", "")
                    self.prompt(term, ASK_TOKEN, SECRET)
                    before = term.expect("> ")
                    self.assertLess(before.index("workstation-00"), before.index("workstation-24"))
                    self.assertIn("Save private settings", Terminal.last_rows(before, width))
                    term.send("access\n")
                    self.prompt(term, "Browser devices", devices + ",fern")
                    self.prompt(term, SAVE, "y")
                review = term.expect("> ")
                for ip in ["100.64.0.2", *(f"100.64.0.{n+10}" for n in range(25))]:
                    self.assertEqual(review.split().count(ip), 1, ip)
                last = Terminal.last_rows(review, width)
                for text in ("GET /api/status needs no sign-in.", "No automatic cleanup", "Enter keeps the review",
                             "Install Portainer", "now? [y/N]"):
                    self.assertIn(text, last)
                self.assertNotIn("Single-use plan ID", review)
                term.send("details\n")
                details = term.expect("> ")
                self.assertIn("GET /api/status", details)
                self.assertIn("Single-use plan ID", details)
                self.assertIn("now? [y/N]", Terminal.last_rows(details, width))
                term.send("\n")
                term.expect("Kept the review on")
                term.finish()
        self.assertTrue(CONFIG.is_file() and TOKEN.is_file())

    def test_first_plan_corrections_and_hidden_entry(self):
        self.correct_server_settings()

    def test_verbose_plan_corrections_and_hidden_entry(self):
        self.correct_server_settings("--verbose")

    def correct_server_settings(self, *flags):
        with self.terminal(command=(*SETUP, *flags)) as term:
            self.prompt(term, "Portainer hostname", "https://" + HOST)
            term.expect("Use the full lowercase", error=True)
            self.prompt(term, "Portainer hostname", HOST)
            self.prompt(term, "Certificate contact email", "typo")
            term.expect("Use an email address", error=True)
            self.prompt(term, "Certificate contact email", "admin@mydomain.test")
            for invalid, reason in ((IP, "Choose a different device"),
                                    ("100.64.0.0/10", "Enter the device's"),
                                    ("", "Enter the device's"),
                                    ("0.0.0.0", "Enter an individual")):
                self.prompt(term, "Browser devices", invalid)
                term.expect(reason, error=True)
            self.prompt(term, "Browser devices", "100.64.0.2, 100.64.0.3")
            self.prompt(term, "local processes", "n")
            self.prompt(term, ASK_TOKEN)
            self.assertFalse(termios.tcgetattr(term.stdout)[3] & termios.ECHO)
            term.send(SECRET + "!\n")
            term.expect("Use a dedicated token", error=True)
            self.prompt(term, ASK_TOKEN, SECRET)
            first = self.prompt(term, SAVE, None if flags else "details")
            self.assertEqual("0600" in first, bool(flags))
            review = first if flags else self.prompt(term, SAVE)
            for item in (HOST, "100.64.0.2", "100.64.0.3"):
                self.assertIn(item, first)
                self.assertEqual(first.count(item), 1)
                if not flags:
                    self.assertNotIn(item, review)
            for item in (str(ROOT), str(CONFIG), str(TOKEN), "0700", "0600"):
                self.assertIn(item, review)
            self.assertNotIn("Type details", review)
            self.assertTrue(termios.tcgetattr(term.stdout)[3] & termios.ECHO)
            self.assertFalse(ROOT.exists() or STATE.exists())
            # Optional peer access stays off unless chosen during review.
            term.send("peers\n")
            self.prompt(term, "Status-only peers", "100.64.0.3")
            term.expect("Use distinct individual", error=True)
            self.prompt(term, "Status-only peers", "")
            self.prompt(term, SAVE)
            # A pasted second line must not save settings after a typo.
            term.send("typo\ny\n")
            term.expect("listed field", error=True)
            retry = self.prompt(term, SAVE)
            for repeated in (HOST, "100.64.0.2", str(CONFIG), "Type details", "To edit"):
                self.assertNotIn(repeated, retry)
            self.assertFalse(ROOT.exists() or STATE.exists())
            term.send("email\n")
            self.prompt(term, "Certificate contact email", "ops@mydomain.test")
            self.prompt(term, "ops@mydomain.test", "y")
            saved = self.expect_plan(term, verbose=bool(flags))
            term.finish()
            text = " ".join(term.transcript[term.stdout].decode().split())
            self.assertIn("Private settings saved. Services have not started.", text)
            self.assertNotIn(b"Try again", term.transcript[term.stderr])
            record_setup(term, "Server settings, correct a field and inspect permissions", flags)
        for path, mode in [(ROOT, 0o700), (CONFIG, 0o600), (TOKEN, 0o600)]:
            info = path.lstat()
            self.assertEqual((info.st_uid, stat.S_IMODE(info.st_mode)), (0, mode))
        self.assertEqual(TOKEN.read_text(), SECRET + "\n")
        self.assertIn("ops@mydomain.test", CONFIG.read_text())
        self.assertNotIn("agentIPs", CONFIG.read_text())
        self.assertNotIn(SECRET, CONFIG.read_text())
        self.assertEqual(set(ROOT.iterdir()), {CONFIG, TOKEN})
        # Ordinary noninteractive planning sees the same inputs and impact.
        other = json.loads(self.run_cli("init", "server", "--plan", "--json").stdout)
        for key in ("request", "impact", "fingerprint"):
            self.assertEqual(saved[key], other[key])
        identities = [p.stat().st_ino for p in (CONFIG, TOKEN)]
        with self.terminal(command=(*SETUP, *flags)) as term:
            term.expect("Reusing the private settings")
            self.expect_plan(term, verbose=bool(flags))
            term.finish()
            record_setup(term, "init server --setup, reuse settings", flags)
        self.assertEqual([p.stat().st_ino for p in (CONFIG, TOKEN)], identities)

    def test_init_offers_setup_and_defers_separate_apply(self):
        with self.terminal(command=("init",), width=80) as term:
            self.choose_role(term)
            self.config(term, "loopback")
            self.prompt(term, ASK_TOKEN, SECRET)
            self.prompt(term, SAVE, "peers")
            self.prompt(term, "Status-only peers", "100.64.0.3")
            review = self.prompt(term, "127.0.0.1:9443", "y")
            self.assertIn("cannot verify", review)
            plan = self.expect_plan(term)
            changes = " ".join(plan["impact"]["changes"] + plan["impact"]["verification"])
            for item in ("127.0.0.1:9443", HOST + ":9443", "GET /api/status", "100.64.0.3"):
                self.assertIn(item, changes)
            term.expect("stacksmith setup")
            term.finish()
        self.assertIn("adminAccess: loopback", CONFIG.read_text())
        self.assertNotIn("adminIPs", CONFIG.read_text())
        with listening("127.0.0.1", 9443):
            failed = self.run_cli("apply", "--plan", plan["id"], "--json", code=1)
            self.assertIn("9443", failed.stdout)
        CONFIG.write_text(CONFIG.read_text().replace("adminAccess: loopback", "adminIPs: [100.64.0.2]"))
        failed = self.run_cli("apply", "--plan", plan["id"], "--json", code=1)
        self.assertIn("Review the change again", failed.stdout)
        self.assertFalse(any((STATE / "plans").glob("*.used")))

    def test_cancellation_and_disconnect_leave_no_inputs(self):
        for answer in ("", "q", "eof", signal.SIGINT, signal.SIGTERM, signal.SIGHUP, signal.SIGTSTP):
            with self.subTest(answer=answer), self.terminal() as term:
                self.config(term)
                self.prompt(term, ASK_TOKEN)
                if isinstance(answer, signal.Signals):
                    term.send(SECRET)
                    term.process.send_signal(answer)
                elif answer == "eof":
                    term.send("\x04")
                else:
                    term.send(SECRET + "\n")
                    self.prompt(term, SAVE, answer)
                term.finish(1)
                self.assertFalse(ROOT.exists() or STATE.exists())
                self.assertTrue(termios.tcgetattr(term.stdout)[3] & termios.ECHO)

    def test_hangup_during_a_paste_restores_echo_without_printing_pending_bytes(self):
        # Signal immediately after each write. Waiting to see the partial
        # line would miss the driver queue entirely.
        for flags in ((), ("--verbose",)):
            for size in (1, 32) * 4:
                with self.terminal(command=(*SETUP, *flags)) as term:
                    self.config(term)
                    self.prompt(term, ASK_TOKEN)
                    self.assertFalse(termios.tcgetattr(term.stdout)[3] & termios.ECHO)
                    start = len(term.transcript[term.stdout])
                    # Keep this PTY open like a returning shell. Verify that
                    # its next reader sees only a fresh Enter after exit.
                    reader = os.open(term.tty, os.O_RDONLY | os.O_NOCTTY | os.O_NONBLOCK)
                    try:
                        term.send(SECRET * size)
                        term.process.send_signal(signal.SIGHUP)
                        term.process.wait(timeout=5)
                        self.assertTrue(termios.tcgetattr(reader)[3] & termios.ECHO)
                        term.send("\n")
                        self.assertTrue(select.select([reader], [], [], 5)[0])
                        self.assertTrue(os.read(reader, 4096) == b"\n", "hidden input left for the next reader")
                    finally:
                        os.close(reader)
                    term.finish(1)
                    self.assertFalse(term.transcript[term.stdout][start:].strip(), "input echoed after hangup")
                    self.assertFalse(ROOT.exists() or STATE.exists())

    def test_restrictive_umask_only_changes_new_files(self):
        with self.terminal(umask=0o777) as term:
            self.config(term)
            self.prompt(term, ASK_TOKEN, SECRET)
            self.prompt(term, SAVE, "y")
            self.expect_plan(term)
            term.finish()
        for path, mode in [(ROOT, 0o700), (CONFIG, 0o600), (TOKEN, 0o600),
                           (STATE, 0o700), (STATE / "lock", 0o600)]:
            self.assertEqual(stat.S_IMODE(path.stat().st_mode), mode)

    def test_refuses_unsupported_terminal_without_requesting_a_token(self):
        with self.terminal() as term:
            self.prompt(term, "Portainer hostname", HOST)
            self.prompt(term, "Certificate contact email", "ops@mydomain.test")
            self.prompt(term, "Browser devices")
            attrs = termios.tcgetattr(term.stdout)
            attrs[3] &= ~termios.ICANON
            termios.tcsetattr(term.stdout, termios.TCSANOW, attrs)
            term.send("100.64.0.2\n")
            term.expect("fresh terminal", error=True)
            term.finish(1)
            self.assertNotIn(b"(hidden)", term.transcript[term.stdout])
            self.assertFalse(ROOT.exists() or STATE.exists())

    def test_paste_cannot_approve_the_review(self):
        with self.terminal() as term:
            self.config(term)
            self.prompt(term, ASK_TOKEN)
            term.send(SECRET + "\ny\n")
            self.prompt(term, SAVE)
            term.send("\n")
            term.finish(1)
            self.assertFalse(ROOT.exists() or STATE.exists())

    def test_pasted_install_cannot_approve_service_start(self):
        with self.terminal() as term:
            self.config(term)
            self.prompt(term, ASK_TOKEN, SECRET)
            self.prompt(term, SAVE)
            term.send("y\ny\n")
            try:
                self.expect_plan(term)
            except AssertionError:
                # A terminal unable to discard queued input must fail closed.
                # Never accept a timeout or a malformed confirmation prompt.
                if term.stdout in term.open_fds:
                    raise
                term.finish(1)
                error = " ".join(term.transcript[term.stderr].decode().split())
                self.assertRegex(error, r"fresh (?:terminal )?(?:decision|input|confirmation)")
            else:
                term.finish()
        self.assertIn(HOST, CONFIG.read_text())
        self.assertEqual(TOKEN.read_text(), SECRET + "\n")

    def test_interrupted_install_decision_keeps_saved_inputs_and_plan(self):
        for command in (("setup",), SETUP, ("init",)):
            for answer in ("eof", signal.SIGINT):
                with self.subTest(command=command, answer=answer), self.terminal(command=command) as term:
                    if command == ("init",):
                        self.choose_role(term)
                    if command == ("setup",) and not CONFIG.exists():
                        self.prompt(term, "Choose 1 or 2", "1")
                    if command == ("setup",) and CONFIG.exists():
                        returning = term.expect("Installation hasn't started.")
                        self.assertIn("Server setup saved on", " ".join(returning.split()))
                        self.assertNotIn("Settings saved.", returning)
                    elif CONFIG.exists():
                        term.expect("Reusing the private settings")
                    else:
                        self.config(term)
                        self.prompt(term, ASK_TOKEN, SECRET)
                        self.prompt(term, SAVE, "y")
                    plan = self.expect_plan(term, defer=False)
                    if command == ("setup",):
                        self.assertEqual(list((STATE / "plans").glob("*.json")),
                                         [STATE / "plans" / (plan["id"] + ".json")])
                    if answer == "eof":
                        term.send("\x04")
                    else:
                        term.process.send_signal(answer)
                    term.finish(1)
                    self.assertIn(HOST, CONFIG.read_text())
                    self.assertEqual(TOKEN.read_text(), SECRET + "\n")
                    self.assertTrue((STATE / "plans" / (plan["id"] + ".json")).is_file())

    def test_first_password_is_private_and_cancellable_before_consuming_a_plan(self):
        with self.terminal(command=("setup",)) as term:
            self.prompt(term, "Choose 1 or 2", "1")
            self.config(term)
            self.prompt(term, ASK_TOKEN, SECRET)
            self.prompt(term, SAVE, "y")
            original = self.expect_plan(term)
            term.finish()
            self.assertNotIn(FIRST_PASSWORD.encode(), term.transcript[term.stdout])
        settings = CONFIG.read_bytes(), TOKEN.read_bytes()
        for answer in ("", "q", "eof", signal.SIGINT, "same", "changed"):
            with self.subTest(answer=answer), self.terminal(command=("setup",)) as term:
                plan = self.expect_plan(term, defer=False)
                self.assertEqual(plan["id"], original["id"])
                term.send("y\n")
                self.prompt(term, FIRST_PASSWORD)
                self.assertFalse(termios.tcgetattr(term.stdout)[3] & termios.ECHO)
                term.send(" " + PASSWORD + "\n")
                term.expect("unique password", error=True)
                self.prompt(term, FIRST_PASSWORD)
                self.assertFalse(termios.tcgetattr(term.stdout)[3] & termios.ECHO)
                code = 1
                if answer == "eof":
                    term.send("\x04")
                elif answer == signal.SIGINT:
                    term.process.send_signal(answer)
                elif answer == "same":
                    term.send(SECRET + "\n")
                elif answer == "changed":
                    # Use a real occupied port in this offline fixture. Even
                    # after y, another check under the lock must precede use.
                    with listening("127.0.0.2", 8082):
                        term.send(PASSWORD + "\n")
                        term.finish(1)
                    code = None
                else:
                    term.send(answer + "\n")
                    code = 0
                if code is not None:
                    term.finish(code)
                if answer == "same":
                    failure = " ".join(term.transcript[term.stderr].decode().split())
                    self.assertIn("Choose a separate temporary password for Portainer.", failure)
                    self.assertEqual(failure.count("did not start"), 1)
                    self.assertNotIn("No installation started", failure)
                self.assertTrue(termios.tcgetattr(term.stdout)[3] & termios.ECHO)
                self.assertFalse((ROOT / "core").exists() or any((STATE / "plans").glob("*.used")))
                self.assertEqual((CONFIG.read_bytes(), TOKEN.read_bytes()), settings)
                self.assertNotIn(PASSWORD.encode(), self.run_cli("work", "--json").stdout.encode())

    def test_decline_completing_existing_settings_keeps_the_saved_file(self):
        self.write_inputs()
        TOKEN.unlink()
        original = CONFIG.read_bytes(), CONFIG.stat().st_ino
        with self.terminal(command=("setup",)) as term:
            self.prompt(term, "Which service should manage Docker", "server")
            self.prompt(term, ASK_TOKEN, SECRET)
            self.prompt(term, SAVE, "n")
            term.finish()
            text = " ".join(term.transcript[term.stdout].decode().split())
            self.assertIn("Setup cancelled. No files changed.", text)
        self.assertEqual(original, (CONFIG.read_bytes(), CONFIG.stat().st_ino))
        self.assertFalse(TOKEN.exists() or (ROOT / "core").exists())
        self.assertFalse(list((STATE / "plans").glob("*.json")))

    def test_reuse_interrupted_inputs_and_import_protected_token(self):
        self.write_inputs()
        TOKEN.unlink()
        original = CONFIG.read_bytes(), CONFIG.stat().st_ino
        pending = ROOT / ".pending-interrupted"
        pending.write_text("incomplete")
        pending.chmod(0o600)
        source = MOCK / "private-input"
        source.write_text(SECRET)
        source.chmod(0o644)
        with self.terminal(command=("setup",)) as term:
            text = self.prompt(term, "Which service should manage Docker", "server")
            self.assertIn("Found private Server settings.", text)
            text = self.prompt(term, ASK_TOKEN, str(source))
            self.assertNotIn("Portainer hostname", text)
            term.expect("Use an absolute path", error=True)
            source.chmod(0o600)
            self.prompt(term, ASK_TOKEN, " " + str(source) + " ")
            self.prompt(term, SAVE, "details")
            self.prompt(term, "Keep (root, 0600)", "y")
            self.expect_plan(term)
            term.finish()
            self.assertNotIn(str(source).encode(), term.transcript[term.stdout])
        self.assertEqual(TOKEN.read_text().strip(), SECRET)
        self.assertEqual(original, (CONFIG.read_bytes(), CONFIG.stat().st_ino))
        self.assertEqual(pending.read_text(), "incomplete")
        CONFIG.unlink()
        original = TOKEN.stat().st_ino
        with self.terminal() as term:
            self.config(term)
            text = self.prompt(term, SAVE, "y")
            self.assertNotIn(ASK_TOKEN, text)
            self.expect_plan(term)
            term.finish()
        self.assertEqual(original, TOKEN.stat().st_ino)

    def test_unsafe_paths_and_drift_refuse_writes(self):
        self.write_inputs()
        saved = TOKEN.read_bytes()
        for target in (TOKEN, CONFIG, ROOT):
            for fault in ("permissions", "owner", "link"):
                with self.subTest(target=target, fault=fault):
                    original = target.stat()
                    if fault == "permissions":
                        target.chmod(original.st_mode | 0o044)
                    elif fault == "owner":
                        os.chown(target, 1000, 1000)
                    else:
                        target.rename(MOCK / "original")
                        target.symlink_to(MOCK / "original")
                    with self.terminal() as term:
                        term.expect("After resolving this", error=True)
                        term.finish(1)
                        self.assertNotIn(b"(hidden)", term.transcript[term.stdout])
                    if fault == "link":
                        self.assertTrue(target.is_symlink())
                        target.unlink()
                        (MOCK / "original").rename(target)
                    else:
                        os.chown(target, 0, 0)
                        target.chmod(original.st_mode)
        CONFIG.unlink()
        with self.terminal() as term:
            self.config(term)
            self.prompt(term, SAVE)
            TOKEN.write_bytes(saved + b" ")
            term.send("y\n")
            term.finish(1)
            warning = " ".join(term.transcript[term.stderr].decode().split())
            self.assertIn("private inputs changed during review", warning)
            self.assertIn("No services started.", warning)
        self.assertFalse(CONFIG.exists())
        self.assertEqual(TOKEN.read_bytes(), saved + b" ")

    def test_automation_and_missing_inputs(self):
        for role in ("server", "combined"):
            result = self.run_cli("init", role, "--plan", code=1)
            self.assertIn(f"\nstacksmith init {role} --setup\n", result.stderr)
            self.assertEqual(result.stdout, "")
        for flags in ([], ["--json"], ["--check"], ["--plan"], ["--host", "other"], ["--config", "/tmp/file"]):
            result = self.run_cli(*SETUP, *flags, code=1)
            self.assertNotIn("> ", result.stdout + result.stderr)
        self.assertFalse(ROOT.exists())
        self.assertFalse(any((STATE / "plans").glob("*.json")))

    def test_plain_plan_keeps_the_separate_shell_command(self):
        self.write_inputs()
        args = ("init", "server", "--plan")
        redirected = self.run_cli(*args).stdout
        with Terminal([CLI, *args], {"PATH": "/usr/bin:/bin", "TERM": "dumb"}, 44) as term:
            term.finish()
            interactive = term.transcript[term.stdout].decode().replace("\r", "")
        for output in (redirected, interactive):
            self.assertIn("Review installation", output)
            self.assertNotIn("Single-use plan ID", output)
            line, = [line for line in output.splitlines() if "apply --plan" in line]
            plan_id = line.split()[-1]
            self.assertRegex(plan_id, r"^[0-9a-f]{64}$")
            self.assertIn(f"\nsudo stacksmith apply --plan {plan_id}\n", output)
            self.assertEqual(output.count(plan_id), 1)
            plan = json.loads((STATE / "plans" / f"{plan_id}.json").read_text())
            self.assertEqual(plan["request"]["target"], "server")
            self.assertFalse((STATE / "plans" / f"{plan_id}.used").exists())
            self.assertNotIn("Type install", output)
            self.assertNotIn("> ", output)

    def test_local_blockers_precede_token(self):
        (MOCK / "volumes").write_text("stacksmith_portainer-data")
        (MOCK / "networks").write_text("stacksmith_management")
        for command in (SETUP, ("setup",)):
            for flags in ((), ("--verbose",)):
                with self.terminal(command=(*command, *flags)) as term:
                    if command == ("setup",):
                        self.prompt(term, "Choose 1 or 2", "1")
                    term.finish(1)
                    self.assertNotIn(b"(hidden)", term.transcript[term.stdout])
                    self.assertEqual(term.transcript[term.stdout].count(b"> "), int(command == ("setup",)))
                    error = " ".join(term.transcript[term.stderr].decode().split())
                    for part in ("stacksmith_portainer-data", "stacksmith_management", "Preserve it and confirm its owner"):
                        self.assertEqual(error.count(part), 1, error)
                    self.assertIn("stacksmith init server --setup", error)
                    self.assertNotIn("stacksmith setup", error)
                    self.assertNotIn("Clear", error)
                    record_setup(term, " ".join(command) + ", blocked before credentials", flags)
        with self.terminal(command=("init",)) as term:
            pending = self.prompt(term, "stacksmith_portainer-data", "q")
            self.assertNotIn("Combined", pending)
            self.assertNotIn("Choose [1]", pending)
            term.finish()
            self.assertNotIn(b"(hidden)", term.transcript[term.stdout])
        self.assertFalse(ROOT.exists() or STATE.exists())

    def test_conflict_during_review_stops_before_saving(self):
        with self.terminal() as term:
            self.config(term)
            self.prompt(term, ASK_TOKEN, SECRET)
            self.prompt(term, SAVE)
            (MOCK / "volumes").write_text("stacksmith_portainer-data\nstacksmith_traefik-certificates")
            term.send("y\n")
            term.finish(1)
            error = " ".join(term.transcript[term.stderr].decode().split())
            for part in ("stacksmith_portainer-data", "stacksmith_traefik-certificates",
                         "Preserve it and confirm its owner", "No settings changed. No services started."):
                self.assertEqual(error.count(part), 1, error)
            self.assertNotIn("Could not confirm the save", error)
            self.assertEqual(error.count("stacksmith init server --setup"), 1, error)
        self.assertFalse(ROOT.exists() or any((STATE / "plans").glob("*.json")))

    def test_missing_dependencies_keep_an_independent_blocker_and_a_retry(self):
        saved = {name: (MOCK / name).read_bytes() for name in ("status", "labels", "volumes", "networks")}
        for name in saved:
            (MOCK / name).unlink()
        (MOCK / "inventory-unavailable").touch()
        (MOCK / "no-compose").touch()
        with listening("127.0.0.2", 8082):
            # Compare the same synthetic conflict with the checksum-verified
            # earlier build. Stop both clients before private input.
            shutil.copyfile("/fixture/stacksmith-v0.7.1", CLI)
            try:
                for flags in ((), ("--verbose",)):
                    with self.terminal(command=("setup", *flags)) as term:
                        self.prompt(term, "Choose 1 or 2", "1")
                        term.finish(1)
                        self.assertNotIn(b"(hidden)", term.transcript[term.stdout])
                        self.assertIn(b"8082", term.transcript[term.stderr])
                        record_setup(term, "published v0.7.1 setup, unavailable dependencies and busy port", flags)
            finally:
                shutil.copyfile("/fixture/stacksmith", CLI)
            self.assertFalse(ROOT.exists() or STATE.exists())
            check = ("init", "server", "--check", "--verbose")
            for flags in ((), ("--verbose",)):
                with self.terminal(command=("setup", *flags)) as term:
                    self.prompt(term, "Choose 1 or 2", "1")
                    term.finish(1)
                    self.assertNotIn(b"(hidden)", term.transcript[term.stdout])
                    screen = term.transcript[term.stderr].decode().replace("\r", "")
                    error = " ".join(screen.split())
                    for text in ("127.0.0.2:8082 for Traefik health checks", "Identify the owner", "Could not verify", "Check that Docker is running",
                                 "Check Tailscale access", "Check that Compose v2 is available",
                                 "stacksmith init server --setup"):
                        self.assertEqual(error.count(text), 1, error)
                    for text in ("stacksmith_portainer-data", "stacksmith_management", "Host Tailscale TCP 443"):
                        self.assertEqual(text in error, bool(flags), error)
                    self.assertLess(error.index("Identify the owner"), error.index("Check that Docker"))
                    self.assertEqual(screen.count("\nss -ltnp 'sport = :8082'\n"), 1)
                    self.assertEqual(error.count("Check Tailscale Serve on this host."), 1)
                    self.assertEqual("\ntailscale serve status\n" in screen, bool(flags))
                    if flags:
                        self.assertIn("Find what blocks the Traefik health check", Terminal.last_rows(screen, 44))
                        self.assertNotIn("Check access to the Docker volume list", error)
                    self.assertEqual(f"\n{CLI} {' '.join(check)}\n" in screen, not flags)
                    if not flags:
                        last = Terminal.last_rows(screen, 44)
                        self.assertLess(error.index("ss -ltnp"), error.index("Could not verify"))
                        for part in ("Setup stopped", "Traefik health checks", "ss -ltnp", "No settings changed. No services started.",
                                     "init server --check --verbose", "init server --setup"):
                            self.assertIn(part, last)
                    record_setup(term, "setup, unavailable dependencies and busy port", flags)
            # Follow the read-only suggestion with fixed arguments, never
            # execute text from a terminal transcript.
            for flags in ((), ("--verbose",)):
                with self.terminal(command=(*check[:3], *flags)) as term:
                    term.finish(2)
                    result = term.transcript[term.stdout].decode().replace("\r", "")
                    self.assertNotIn("> ", result)
                    self.assertEqual("stacksmith_portainer-data" in result, bool(flags))
                    self.assertIn("No plan saved.", result)
                    self.assertEqual(result.count("\nss -ltnp 'sport = :8082'\n"), 1)
                    self.assertNotIn("--setup", result)
                    record_setup(term, "init server --check, unavailable dependencies and busy port", flags)
            self.assertFalse(ROOT.exists() or STATE.exists())
        for name, data in saved.items():
            (MOCK / name).write_bytes(data)
        (MOCK / "inventory-unavailable").unlink()
        (MOCK / "no-compose").unlink()
        for flags in ((), ("--verbose",)):
            with self.terminal(command=(*SETUP, *flags)) as term:
                self.prompt(term, "Portainer hostname", "b")
                term.expect("Setup cancelled.")
                term.finish(1)
                self.assertNotIn(b"Choose 1 or 2", term.transcript[term.stdout])
                record_setup(term, "init server --setup, retry after resolving dependencies and cancel", flags)
        self.assertFalse(ROOT.exists() or STATE.exists())

    def test_saved_server_settings_before_first_plan_require_a_role(self):
        self.write_inputs()
        saved = CONFIG.read_bytes(), TOKEN.read_bytes()
        with self.terminal(command=("setup",)) as term:
            choices = self.prompt(term, "Which service should manage Docker", "")
            self.assertIn("Portainer gets direct Docker access", choices)
            self.assertIn("A local Agent gets Docker access", choices)
            term.finish()
        self.assertFalse(any((STATE / "plans").glob("*.json")))
        with self.terminal(command=("setup",)) as term:
            self.prompt(term, "Which service should manage Docker", "combined")
            self.expect_plan(term, role="combined")
            term.finish()
            self.assertNotIn(b"(hidden)", term.transcript[term.stdout])
        self.assertEqual(saved, (CONFIG.read_bytes(), TOKEN.read_bytes()))

    def test_combined_checks_agent_before_saving_and_preserves_explicit_access(self):
        combined = ("init", "combined", "--setup")
        with listening("127.0.0.1", 9001), self.terminal(command=combined) as term:
            term.expect("9001", error=True)
            term.finish(1)
            self.assertNotIn(b"(hidden)", term.transcript[term.stdout])
        self.assertFalse(ROOT.exists() or STATE.exists())
        with self.terminal(command=("init",), width=20) as term:
            self.choose_role(term, "combined")
            self.config(term, "100.64.0.2", "y")
            self.prompt(term, ASK_TOKEN, SECRET)
            review = self.prompt(term, "local backups", "y")
            self.assertIn("100.64.0.2", review)
            self.assertIn(IP, review)
            plan = self.expect_plan(term, role="combined")
            self.assertIn("portainer_agent:9001", str(plan["impact"]))
            term.finish()
        self.assertIn(IP, CONFIG.read_text())
        for flags in ((), ("--verbose",)):
            with self.terminal(command=(*combined, *flags)) as term:
                term.expect("Reusing the private settings")
                self.expect_plan(term, role="combined", verbose=bool(flags))
                term.finish()
                self.assertNotIn(b"(hidden)", term.transcript[term.stdout])
                record_setup(term, "init combined --setup, reuse settings", flags)

    def test_init_keeps_custom_config_and_never_offers_filter(self):
        self.write_inputs()
        settings = MOCK / "chosen settings.yml"
        CONFIG.rename(settings)
        before = settings.read_bytes(), settings.stat().st_ino
        for flags in ((), ("--verbose",)):
            with self.terminal(command=("init", *flags), config=settings) as term:
                choices = self.prompt(term, str(settings), "filter")
                self.assertNotIn("Filter (f)", choices)
                self.assertIn("Combined", choices)
                retry = self.prompt(term, "Role name or letter", "combined")
                self.assertNotIn(str(settings), retry)
                plan = self.expect_plan(term, role="combined", verbose=bool(flags))
                self.assertEqual(plan["request"]["config"], str(settings))
                term.finish()
                self.assertNotIn(b"(hidden)", term.transcript[term.stdout])
                self.assertNotIn(b"Settings saved on", term.transcript[term.stdout])
                self.assertIn(b"stacksmith resume", term.transcript[term.stdout])
                record_setup(term, "init --config, choose combined", flags)
        self.assertFalse(CONFIG.exists())
        self.assertEqual(before, (settings.read_bytes(), settings.stat().st_ino))

    def test_filter_review_defers_without_touching_traefik(self):
        for flags in ((), ("--verbose",)):
            with self.terminal(command=("init", "filter", *flags)) as term:
                review = self.prompt(term, "Type install to continue.", "")
                for item in ("Enable its socket now and at boot", "/run/stacksmith/docker.sock",
                             "Existing containers keep their mounts", "Switching Traefik is a separate step"):
                    self.assertIn(item, review)
                self.assertEqual("Confirm Docker negotiation" in review, bool(flags))
                term.finish()
                self.assertIn(b"stacksmith resume", term.transcript[term.stdout])
                self.assertNotIn(b"(hidden)", term.transcript[term.stdout])
                record_setup(term, "init filter, defer", flags)
        self.assertFalse(ROOT.exists() or any((STATE / "plans").glob("*.used")))

    def earlier_review(self, role, *, settings=None, legacy=False, second=0):
        """Reproduce an overnight return in this disposable filesystem only."""
        args = ["init", role, "--plan", "--json"]
        if settings:
            args.extend(["--config", str(settings)])
        saved = json.loads(self.run_cli(*args).stdout)
        plans = STATE / "plans"
        source = plans / (saved["id"] + ".json")
        self.assertFalse((plans / (saved["id"] + ".used")).exists())
        saved["created"] = f"2026-01-01T00:00:{second:02d}Z"
        if legacy:
            saved["schemaVersion"] = 1
            saved["expires"] = f"2026-01-01T00:15:{second:02d}Z"
        saved["id"] = ""
        # Match the canonical Go JSON used for saved review identities.
        body = json.dumps(saved, separators=(",", ":"), ensure_ascii=False)
        body = body.replace("<", r"\u003c").replace(">", r"\u003e").replace("&", r"\u0026")
        saved["id"] = hashlib.sha256(body.encode()).hexdigest()
        source.write_text(json.dumps(saved))
        source.rename(plans / (saved["id"] + ".json"))
        detail = json.loads(self.run_cli("work", saved["id"], "--json").stdout)
        self.assertEqual(detail["items"][0]["status"], "expired" if legacy else "unused")
        return saved["id"]

    def test_return_overnight_to_default_settings(self):
        self.write_inputs()
        original = [(p.stat().st_ino, p.read_bytes()) for p in (CONFIG, TOKEN)]
        selected = self.earlier_review("server")
        for width, flags in ((20, ()), (44, ()), (80, ()), (44, ("--verbose",))):
            with self.terminal(command=("setup", *flags), width=width) as term:
                self.assertEqual(self.expect_plan(term, verbose=bool(flags))["id"], selected)
                term.finish()
                result = " ".join(term.transcript[term.stdout].decode().split())
                self.assertIn("Installation hasn't started", result)
                self.assertIn("Server setup saved on", result)
                self.assertIn("Portainer will control Docker here.", result)
                self.assertNotIn("Server setup gives Portainer direct Docker access.", result)
                self.assertIn("stacksmith setup", result)
                self.assertNotIn("(hidden)", result)
                if width == 44:
                    record_setup(term, "return to saved Server setup, details and defer", flags)
        self.assertEqual(original, [(p.stat().st_ino, p.read_bytes()) for p in (CONFIG, TOKEN)])
        self.assertFalse(any((STATE / "plans").glob("*.used")))
        self.assertFalse((STATE / "operations.jsonl").exists())

    def test_expired_default_combined_setup_keeps_role_and_reviews_again(self):
        self.expired_default_setup(())

    def test_verbose_expired_default_combined_setup(self):
        self.expired_default_setup(("--verbose",))

    def expired_default_setup(self, flags):
        self.write_inputs()
        expired = self.earlier_review("combined", legacy=True)
        before = CONFIG.read_bytes(), TOKEN.read_bytes()
        self.run_cli("apply", "--plan", expired, "--json", code=1)
        with self.terminal(command=("setup", *flags)) as term:
            review = self.expect_plan(term, role="combined", verbose=bool(flags))
            self.assertNotEqual(review["id"], expired)
            term.finish()
            text = " ".join(term.transcript[term.stdout].decode().split())
            self.assertIn("local Agent", text)
            self.assertNotIn("(hidden)", text)
            progress = " ".join(term.transcript[term.stderr].decode().split())
            for phase in ("Checking reserved Docker", "Checking DNS for"):
                self.assertEqual(progress.count(phase), int(bool(flags)), progress)
            record_setup(term, "setup, renew expired combined review with default settings", flags)
        self.assertEqual(before, (CONFIG.read_bytes(), TOKEN.read_bytes()))
        self.assertFalse(any((STATE / "plans").glob("*.used")))

    def test_expired_custom_setup_offers_original_command_without_acting(self):
        self.expired_custom_setup(())

    def test_verbose_expired_custom_setup(self):
        self.expired_custom_setup(("--verbose",))

    def expired_custom_setup(self, flags):
        self.write_inputs()
        chosen = MOCK / "selected settings.yml"
        CONFIG.rename(chosen)
        expired = self.earlier_review("combined", settings=chosen, legacy=True)
        before = chosen.stat().st_ino, chosen.read_bytes(), TOKEN.read_bytes()
        with self.terminal(command=("setup", *flags), width=44) as term:
            self.prompt(term, "type default", "default")
            self.prompt(term, "Which service should manage Docker", "")
            term.finish()
            self.assertNotIn(b"(hidden)", term.transcript[term.stdout])
            record_setup(term, "setup, leave earlier custom settings and decline a new role", flags)
        with self.terminal(command=("setup", *flags), width=20) as term:
            self.prompt(term, str(chosen), "1")
            term.finish()
            text = term.transcript[term.stdout].decode().replace("\r", "")
            self.assertIn("Portainer Server, Agent and Traefik", " ".join(text.split()))
            self.assertIn("No services started", " ".join(text.split()))
            self.assertNotIn("Original plan", text)
            self.assertNotIn(expired, text)
            self.assertEqual(text.count("> "), 1)
            line, = [line for line in text.splitlines() if "--config" in line]
            offered = shlex.split(line)
            self.assertEqual(offered, ["sudo", "stacksmith", "init", "combined", "--config", str(chosen), "--plan"])
            record_setup(term, "setup, inspect expired combined review with custom settings", flags)
        self.assertEqual(list((STATE / "plans").glob("*.json")), [STATE / "plans" / (expired + ".json")])
        # Use only the validated arguments, never execute a rendered shell string.
        new = json.loads(self.run_cli(*offered[2:], "--json").stdout)
        self.assertNotEqual(new["id"], expired)
        self.assertEqual(new["request"]["config"], str(chosen))
        self.assertFalse(CONFIG.exists() or any((STATE / "plans").glob("*.used")))
        self.assertEqual(before, (chosen.stat().st_ino, chosen.read_bytes(), TOKEN.read_bytes()))

    def test_different_roles_need_a_docker_access_decision(self):
        self.write_inputs()
        self.earlier_review("server")
        self.earlier_review("combined", second=1)
        for flags in ((), ("--verbose",)):
            with self.terminal(command=("setup", *flags)) as term:
                choices = self.prompt(term, "view NUMBER", "")
                self.assertIn("1. 00:00", choices)
                self.assertLess(choices.index("Combined setup (a local Agent gets Docker access)"), choices.index("2. 00:00"))
                self.assertGreater(choices.index("Server setup (Portainer gets direct Docker access)"), choices.index("2. 00:00"))
                self.assertEqual(choices.count("Docker access"), 2)
                term.finish()
                record_setup(term, "setup, compare Server and Combined and leave both for later", flags)
        self.assertFalse(any((STATE / "plans").glob("*.used")) or (STATE / "operations.jsonl").exists())

    def test_two_custom_choices_in_one_minute_can_be_inspected_then_selected(self):
        self.choose_custom_settings(())

    def test_verbose_two_custom_choices_in_one_minute(self):
        self.choose_custom_settings(("--verbose",))

    def choose_custom_settings(self, flags):
        self.write_inputs()
        first, second = MOCK / "north settings.yml", MOCK / "south settings.yml"
        CONFIG.rename(first)
        second.write_text(first.read_text().replace("100.64.0.2", "100.64.0.3"))
        second.chmod(0o600)
        first_id = self.earlier_review("server", settings=first, second=10)
        second_id = self.earlier_review("server", settings=second, second=11)
        before = [(p.stat().st_ino, p.read_bytes()) for p in (first, second, TOKEN)]
        with self.terminal(command=("setup", *flags), width=44) as term:
            choices = self.prompt(term, "view NUMBER", "view 1")
            self.assertNotIn("Combined setup", choices)
            self.assertNotIn("Docker access", choices)
            self.assertLess(choices.index(str(second)), choices.index(str(first)))
            self.assertLess(choices.index("00:00:11"), choices.index("00:00:10"))
            self.assertNotIn(first_id, choices)
            self.assertNotIn(second_id, choices)
            detail = self.prompt(term, "view NUMBER", "2")
            self.assertIn(second_id, detail)
            self.assertIn(str(second), detail)
            self.assertNotIn(str(first), detail)
            self.assertIn("Original plan", detail)
            recheck = self.prompt(term, "Recheck on", "y")
            self.assertIn(str(first), recheck)
            self.assertNotIn(str(second), recheck)
            selected = self.expect_plan(term, verbose=bool(flags))
            self.assertEqual(selected["id"], first_id)
            self.assertEqual(selected["request"]["config"], str(first))
            term.finish()
            record_setup(term, "setup, inspect one custom file then recheck the other", flags)
        self.assertFalse(CONFIG.exists() or any((STATE / "plans").glob("*.used")))
        self.assertEqual(before, [(p.stat().st_ino, p.read_bytes()) for p in (first, second, TOKEN)])

    def test_readiness_details_do_not_repeat_inventory_or_save_anything(self):
        self.cancel_after_readiness(())

    def test_verbose_readiness_does_not_repeat_inventory(self):
        self.cancel_after_readiness(("--verbose",))

    def cancel_after_readiness(self, flags):
        with self.terminal(command=("init", *flags), width=44) as term:
            details = self.prompt(term, "Role name or letter.")
            self.assertNotIn("No plan saved.", details)
            self.assertIn("Local checks passed.", details)
            self.assertEqual("Clear" in details, bool(flags))
            (MOCK / "inventory-called").unlink()
            term.send("\n")
            term.finish()
            record_setup(term, "init, cancel after readiness checks", flags)
        self.assertFalse((MOCK / "inventory-called").exists() or STATE.exists() or ROOT.exists())

    def test_join_decline_and_drift_precede_even_local_docker(self):
        self.write_inputs()
        other = "other.mydomain.test"
        settings = MOCK / "agent's settings.yml"
        settings.write_text(f"server: {other}\n")
        settings.chmod(0o600)
        for flags in ((), ("--verbose",)):
            with self.terminal(command=("join", *flags), config=settings) as term:
                review = self.prompt(term, f"Check {other}? [y/N]", "typo\ny")
                self.assertIn(str(settings), review)
                self.assertIn("administer Docker", review)
                self.assertNotIn(HOST, review)
                self.prompt(term, f"Check {other}? [y/N]", "")
                term.expect("No Server contacted.")
                term.finish()
                text = term.transcript[term.stdout].decode()
                command, = [line for line in text.splitlines() if "stacksmith join" in line]
                self.assertEqual(shlex.split(command), [str(CLI), "join", "--config", str(settings)])
                self.assertEqual(text.count("> "), 2)
                record_setup(term, "join --config, typo and decline contact", flags)
        self.assertFalse(STATE.exists() or (MOCK / "inventory-called").exists())
        with self.terminal(command=("join",), config=settings) as term:
            self.prompt(term, f"Check {other}? [y/N]")
            settings.write_text(f"server: {HOST}\n")
            term.send("y\n")
            term.finish(1)
            self.assertIn("settings differ", " ".join(term.transcript[term.stderr].decode().split()))
        self.assertFalse((MOCK / "inventory-called").exists())
        result = self.run_cli("join", other, "--config", settings, "--plan", "--json", code=1)
        self.assertIn("settings differ", result.stdout)
        self.assertFalse((MOCK / "inventory-called").exists())
        self.assertFalse(any((STATE / "plans").glob("*.json")))

    def test_join_stops_when_the_server_points_here(self):
        self.check_join_failure(IP)

    def test_join_stops_when_portainer_status_is_unreachable(self):
        self.check_join_failure("100.64.0.2", MOCK / "selected agent.yml")

    def check_join_failure(self, address, settings=None):
        # HOST resolves to IP. A different synthetic Agent address passes
        # the DNS check, but the isolated container has no route to HOST.
        local = address == IP
        (MOCK / "status").write_text(json.dumps(dict(BackendState="Running", TailscaleIPs=[address])))
        ROOT.mkdir(mode=0o700)
        selected = settings or CONFIG
        selected.write_text(f"server: {HOST}\n")
        AGENT_SECRET.write_text(SECRET + "\n")
        for path in (selected, AGENT_SECRET):
            path.chmod(0o600)
        before = [(p.stat().st_ino, p.read_bytes()) for p in (selected, AGENT_SECRET)]
        inventory = MOCK / "inventory-called"
        for command, width in ((("join",), 44), (("join", HOST), 44),
                               (("join", HOST, "--plan"), 20), (("plan", "join", HOST), 80)):
            task = " ".join(command) + (" --config" if settings else "")
            task += ", Server points here" if local else ", HTTPS unavailable"
            for flags in ((), ("--verbose",)):
                inventory.unlink(missing_ok=True)
                with self.subTest(task=task, flags=flags), self.terminal(
                        command=(*command, *flags), config=settings, width=width) as term:
                    if command == ("join",):
                        review = self.prompt(term, f"Check {HOST}? [y/N]")
                        self.assertIn("Installation needs separate approval", review)
                        self.assertEqual(str(selected) in review, bool(settings or flags))
                        self.assertFalse(inventory.exists())
                        term.send("y\n")
                    term.finish(1)
                    self.assertTrue(inventory.exists())
                    self.assertEqual(term.transcript[term.stdout].count(b"> "), int(command == ("join",)))
                    error = " ".join(term.transcript[term.stderr].decode().split())
                    if local:
                        self.assertNotIn("Checking the connection to Portainer", error)
                    self.assertNotRegex(term.transcript[term.stderr], rb"(?m)^\.{1,3}\r?$")
                    self.assertEqual("Checking DNS for " + HOST in error, bool(flags))
                    self.assertEqual("Checking Portainer status" in error, bool(flags) and not local)
                    if local:
                        self.assertIn("points to this machine", error)
                        self.assertIn("Check DNS and choose a remote Server", error)
                    else:
                        self.assertIn("Could not verify Portainer status over HTTPS", error)
                        self.assertIn("Check the Server name, certificate and Tailscale access", error)
                    self.assertFalse(any((STATE / "plans").glob("*.json")))
                    record_setup(term, task, flags)
        self.assertTrue(before == [(p.stat().st_ino, p.read_bytes()) for p in (selected, AGENT_SECRET)])
        if settings:
            self.assertFalse(CONFIG.exists())

    def test_join_interruptions_do_not_grant_contact(self):
        self.write_inputs()
        AGENT_SECRET.write_text(SECRET + "\n")
        AGENT_SECRET.chmod(0o600)
        CONFIG.write_text(f"server: {HOST}\n")
        for answer in ("eof", signal.SIGINT, signal.SIGHUP):
            with self.subTest(answer=answer), self.terminal(command=("join",)) as term:
                self.prompt(term, f"Check {HOST}? [y/N]")
                if answer == "eof":
                    term.send("\x04")
                else:
                    term.process.send_signal(answer)
                term.finish(1)
                self.assertNotIn(b"stacksmith join", term.transcript[term.stdout])
            self.assertFalse((MOCK / "inventory-called").exists() or STATE.exists())

    def test_join_never_contacts_an_untrusted_destination(self):
        self.write_inputs()
        AGENT_SECRET.write_text(SECRET + "\n")
        AGENT_SECRET.chmod(0o600)
        for content, mode in [(f"server: {HOST}\n", 0o644), (f"server: {SECRET}\n", 0o600),
                              (f"server: {HOST}\nforwardAgent: true\n", 0o600)]:
            CONFIG.write_text(content)
            CONFIG.chmod(mode)
            with self.subTest(mode=mode), self.terminal(command=("join",)) as term:
                term.finish(1)
                self.assertNotIn(b"[y/N]", term.transcript[term.stdout])
            self.assertFalse((MOCK / "inventory-called").exists() or STATE.exists())
        CONFIG.write_text(f"server: {HOST}\n")
        for path in [MOCK / "missing.yml", MOCK / "alias.yml"]:
            if path.name == "alias.yml":
                path.symlink_to(CONFIG)
            with self.terminal(command=("join",), config=path) as term:
                term.finish(1)
                self.assertNotIn(b"[y/N]", term.transcript[term.stdout])
            self.assertFalse((MOCK / "inventory-called").exists() or STATE.exists())

    def test_agent_forwarding_does_not_collect_a_secret_or_recommend_a_bare_retry(self):
        self.write_inputs()
        CONFIG.write_text(f"server: {HOST}\nforwardAgent: true\n")
        with self.terminal(command=("join",)) as term:
            term.finish(1)
            self.assertNotIn(b"(hidden)", term.transcript[term.stdout])
            error = " ".join(term.transcript[term.stderr].decode().split())
            for part in ("No Server contacted", "TCP 9001", "--plan", "#join-an-agent"):
                self.assertIn(part, error)
            self.assertNotIn("After resolving this", error)
        self.assertFalse(AGENT_SECRET.exists() or STATE.exists())


if __name__ == "__main__":
    unittest.main(verbosity=2)
