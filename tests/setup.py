"""Guided Server setup in the isolated image from readiness.py, never a live host."""

from contextlib import contextmanager
import json
import os
import signal
import stat
import sys
import termios
import unittest

sys.path.insert(0, "/fixture")
from readiness import CLI, HOST, IP, MOCK, ROOT, STATE, ServerFixture, listening
from terminal import Terminal


CONFIG = ROOT / "bootstrap.yml"
TOKEN = ROOT / "cloudflare-token"
SECRET = "SyntheticSetupCredential_NeverPrint_123456"
SETUP = ("init", "server", "--setup")
ASK_TOKEN = "protected file path (hidden)"


class Setup(ServerFixture):
    @contextmanager
    def terminal(self, *, width=44, umask=-1, config=None, command=SETUP):
        args = [CLI, *command]
        if config:
            args += ["--config", config]
        env = {"PATH": "/usr/bin:/bin", "TERM": "xterm", "NO_COLOR": "1", "LANG": "C.UTF-8"}
        with Terminal(args, env, width, umask=umask) as term:
            yield term
            for channel in term.transcript.values():
                self.assertNotIn(SECRET.encode(), channel)
                self.assertNotIn(b"apply --plan", channel)
        for path in (STATE / "plans").glob("*"):
            self.assertNotIn(SECRET.encode(), path.read_bytes())

    def prompt(self, term, expected, answer=None):
        text = " ".join(term.expect("> ").split())
        self.assertIn(expected, text)
        if answer is not None:
            term.send(answer + "\n")
        return text

    def config(self, term, devices="100.64.0.2"):
        self.prompt(term, "Management hostname", HOST)
        self.prompt(term, "ACME contact email", "ops@mydomain.test")
        self.prompt(term, "Admin device addresses", devices)

    def choose_role(self, term, role="server"):
        ready = self.prompt(term, "Server readiness", role)
        self.assertIn("Local checks passed", ready)
        self.assertIn("No plan saved", ready)
        self.assertIn("Combined", ready)

    def expect_plan(self, term, *, defer=True, role="server"):
        review, label, decision = term.expect("> ").partition("Single-use plan ID\n")
        output = " ".join(review.split())
        services = {"server": "Portainer Server and Traefik", "combined": "Portainer Server, Agent and Traefik"}
        self.assertIn(f"Review setup for {services[role]}", output)
        self.assertIn("Services have not started.", output)
        self.assertNotIn("No change applied", output)
        self.assertTrue(label, "missing plan ID")
        plan_id = decision.partition("\n")[0]
        self.assertRegex(plan_id, r"^[0-9a-f]{64}$")
        prompt = " ".join(decision.split())
        self.assertIn("Type install to continue.", prompt)
        self.assertIn("Press Enter to decide later.", prompt)
        plan = json.loads((STATE / "plans" / f"{plan_id}.json").read_text())
        self.assertEqual(plan["id"], plan_id)
        self.assertEqual(plan["request"]["target"], role)
        if defer:
            term.send("\n")
        return plan

    def test_first_host_needs_no_role_selection(self):
        with self.terminal(command=("setup",)) as term:
            first = self.prompt(term, "Management hostname", HOST)
            self.assertIn("Set up Portainer with HTTPS", first)
            self.assertIn("Server readiness", first)
            self.assertIn("DNS-only A record pointing to " + IP, first)
            self.assertNotIn("Combined", first)
            self.prompt(term, "ACME contact email", "ops@mydomain.test")
            self.prompt(term, "Admin device addresses", "100.64.0.2")
            token = self.prompt(term, ASK_TOKEN, SECRET)
            self.assertNotIn("Status-only peers", token)
            self.prompt(term, "Type save", "save")
            self.expect_plan(term)
            term.finish()
            self.assertIn(b"stacksmith resume", term.transcript[term.stdout])
        self.assertEqual(TOKEN.read_text(), SECRET + "\n")
        self.assertIn(HOST, CONFIG.read_text())

    def test_first_plan_corrections_and_hidden_entry(self):
        with self.terminal() as term:
            self.prompt(term, "Management hostname", "https://" + HOST)
            term.expect("Try again", error=True)
            self.prompt(term, "Management hostname", HOST)
            self.prompt(term, "ACME contact email", "typo")
            term.expect("Try again", error=True)
            self.prompt(term, "ACME contact email", "admin@mydomain.test")
            for invalid in (IP, "100.64.0.0/10", "", "0.0.0.0"):
                self.prompt(term, "Admin device addresses", invalid)
                term.expect("Try again", error=True)
            self.prompt(term, "Admin device addresses", "100.64.0.2, 100.64.0.3")
            self.prompt(term, ASK_TOKEN)
            self.assertFalse(termios.tcgetattr(term.stdout)[3] & termios.ECHO)
            term.send(SECRET + "!\n")
            term.expect("Try again", error=True)
            self.prompt(term, ASK_TOKEN, SECRET)
            review = self.prompt(term, "Type save to write")
            for item in (HOST, "100.64.0.2, 100.64.0.3", str(ROOT), str(CONFIG), str(TOKEN), "0700", "0600"):
                self.assertIn(item, review)
            self.assertTrue(termios.tcgetattr(term.stdout)[3] & termios.ECHO)
            self.assertFalse(ROOT.exists() or STATE.exists())
            # Optional peer access stays off unless chosen during review.
            term.send("peers\n")
            self.prompt(term, "Status-only peers", "100.64.0.3")
            term.expect("Try again", error=True)
            self.prompt(term, "Status-only peers", "")
            self.prompt(term, "Type save to write")
            # A pasted second line must not save settings after a typo.
            term.send("yes\nsave\n")
            term.expect("listed field", error=True)
            self.prompt(term, "Type save to write")
            self.assertFalse(ROOT.exists() or STATE.exists())
            term.send("email\n")
            self.prompt(term, "ACME contact email", "ops@mydomain.test")
            self.prompt(term, "ops@mydomain.test", "save")
            saved = self.expect_plan(term)
            term.finish()
            text = " ".join(term.transcript[term.stdout].decode().split())
            self.assertIn("Private settings saved. Services have not started.", text)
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
        with self.terminal() as term:
            term.expect("Both private inputs")
            self.expect_plan(term)
            term.finish()
        self.assertEqual([p.stat().st_ino for p in (CONFIG, TOKEN)], identities)

    def test_init_offers_setup_and_defers_separate_apply(self):
        with self.terminal(command=("init",), width=80) as term:
            self.choose_role(term)
            self.config(term, "loopback")
            self.prompt(term, ASK_TOKEN, SECRET)
            self.prompt(term, "Type save to write", "peers")
            self.prompt(term, "Status-only peers", "100.64.0.3")
            review = self.prompt(term, "127.0.0.1:9443", "save")
            self.assertIn("cannot verify", review)
            plan = self.expect_plan(term)
            changes = " ".join(plan["impact"]["changes"])
            for item in ("127.0.0.1:9443", HOST + ":9443", "GET /api/status", "100.64.0.3"):
                self.assertIn(item, changes)
            term.expect("Plan saved.")
            term.expect("stacksmith resume")
            term.finish()
        self.assertIn("adminAccess: loopback", CONFIG.read_text())
        self.assertNotIn("adminIPs", CONFIG.read_text())
        with listening("127.0.0.1", 9443):
            failed = self.run_cli("apply", "--plan", plan["id"], "--json", code=1)
            self.assertIn("9443", failed.stdout)
        CONFIG.write_text(CONFIG.read_text().replace("adminAccess: loopback", "adminIPs: [100.64.0.2]"))
        failed = self.run_cli("apply", "--plan", plan["id"], "--json", code=1)
        self.assertIn("approval does not match", failed.stdout)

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
                    self.prompt(term, "Type save", answer)
                term.finish(1)
                self.assertFalse(ROOT.exists() or STATE.exists())
                self.assertTrue(termios.tcgetattr(term.stdout)[3] & termios.ECHO)

    def test_restrictive_umask_only_changes_new_files(self):
        with self.terminal(umask=0o777) as term:
            self.config(term)
            self.prompt(term, ASK_TOKEN, SECRET)
            self.prompt(term, "Type save", "save")
            self.expect_plan(term)
            term.finish()
        for path, mode in [(ROOT, 0o700), (CONFIG, 0o600), (TOKEN, 0o600),
                           (STATE, 0o700), (STATE / "lock", 0o600)]:
            self.assertEqual(stat.S_IMODE(path.stat().st_mode), mode)

    def test_refuses_unsupported_terminal_without_requesting_a_token(self):
        with self.terminal() as term:
            self.prompt(term, "Management hostname", HOST)
            self.prompt(term, "ACME contact email", "ops@mydomain.test")
            self.prompt(term, "Admin device addresses")
            attrs = termios.tcgetattr(term.stdout)
            attrs[3] &= ~termios.ICANON
            termios.tcsetattr(term.stdout, termios.TCSANOW, attrs)
            term.send("100.64.0.2\n")
            term.expect("hidden terminal", error=True)
            term.finish(1)
            self.assertNotIn(b"(hidden)", term.transcript[term.stdout])
            self.assertFalse(ROOT.exists() or STATE.exists())

    def test_paste_cannot_approve_the_review(self):
        with self.terminal() as term:
            self.config(term)
            self.prompt(term, ASK_TOKEN)
            term.send(SECRET + "\nsave\n")
            self.prompt(term, "Type save")
            term.send("\n")
            term.finish(1)
            self.assertFalse(ROOT.exists() or STATE.exists())

    def test_pasted_install_cannot_approve_service_start(self):
        with self.terminal() as term:
            self.config(term)
            self.prompt(term, ASK_TOKEN, SECRET)
            self.prompt(term, "Type save")
            term.send("save\ninstall\n")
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
                    if command == ("setup",) and CONFIG.exists():
                        term.expect("Settings saved.")
                    elif CONFIG.exists():
                        term.expect("Both private inputs")
                    else:
                        self.config(term)
                        self.prompt(term, ASK_TOKEN, SECRET)
                        self.prompt(term, "Type save", "save")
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
            text = self.prompt(term, ASK_TOKEN, str(source))
            self.assertIn("Found private Server settings.", text)
            self.assertNotIn("Management hostname", text)
            term.expect("Try again", error=True)
            source.chmod(0o600)
            self.prompt(term, ASK_TOKEN, str(source))
            self.prompt(term, "Keep (root, 0600)", "save")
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
            text = self.prompt(term, "Type save", "save")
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
                        term.expect("Request failed", error=True)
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
            self.prompt(term, "Type save")
            TOKEN.write_bytes(saved + b" ")
            term.send("save\n")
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
            self.assertIn("Single-use plan ID\n", output)
            plan_id = output.split("Single-use plan ID\n")[1].splitlines()[0]
            self.assertRegex(plan_id, r"^[0-9a-f]{64}$")
            self.assertIn(f"\nsudo stacksmith apply --plan {plan_id}\n", output)
            self.assertNotIn("Type install", output)
            self.assertNotIn("> ", output)

    def test_local_blockers_precede_token(self):
        (MOCK / "volumes").write_text("stacksmith_portainer-data")
        for command in (SETUP, ("setup",)):
            with self.terminal(command=command) as term:
                term.expect("stacksmith_portainer-data", error=True)
                term.finish(1)
                self.assertNotIn(b"(hidden)", term.transcript[term.stdout])
                self.assertNotIn(b"> ", term.transcript[term.stdout])
        with self.terminal(command=("init",)) as term:
            pending = self.prompt(term, "stacksmith_portainer-data", "q")
            self.assertNotIn("Combined", pending)
            self.assertNotIn("Choose [1]", pending)
            term.finish()
            self.assertNotIn(b"(hidden)", term.transcript[term.stdout])
        self.assertFalse(ROOT.exists() or STATE.exists())

    def test_combined_checks_agent_before_saving_and_preserves_explicit_access(self):
        combined = ("init", "combined", "--setup")
        with listening("127.0.0.1", 9001), self.terminal(command=combined) as term:
            term.expect("9001", error=True)
            term.finish(1)
            self.assertNotIn(b"(hidden)", term.transcript[term.stdout])
        self.assertFalse(ROOT.exists() or STATE.exists())
        with self.terminal(command=("init",), width=20) as term:
            self.choose_role(term, "combined")
            self.config(term, "100.64.0.2, local")
            self.prompt(term, ASK_TOKEN, SECRET)
            review = self.prompt(term, "local backups", "save")
            self.assertIn("100.64.0.2, " + IP, review)
            plan = self.expect_plan(term, role="combined")
            self.assertIn("portainer_agent:9001", str(plan["impact"]))
            term.expect("Plan saved.")
            term.finish()
        self.assertIn(IP, CONFIG.read_text())
        with self.terminal(command=combined) as term:
            term.expect("Both private inputs")
            self.expect_plan(term, role="combined")
            term.finish()
            self.assertNotIn(b"(hidden)", term.transcript[term.stdout])

    def test_init_keeps_custom_config_and_never_offers_filter(self):
        self.write_inputs()
        settings = MOCK / "chosen settings.yml"
        CONFIG.rename(settings)
        before = settings.read_bytes(), settings.stat().st_ino
        with self.terminal(command=("init",), config=settings) as term:
            choices = self.prompt(term, str(settings), "filter")
            self.assertNotIn("Filter (f)", choices)
            self.prompt(term, "Combined", "combined")
            plan = self.expect_plan(term, role="combined")
            self.assertEqual(plan["request"]["config"], str(settings))
            term.expect("Plan saved.")
            term.finish()
            self.assertNotIn(b"(hidden)", term.transcript[term.stdout])
        self.assertFalse(CONFIG.exists())
        self.assertEqual(before, (settings.read_bytes(), settings.stat().st_ino))

    def test_readiness_details_do_not_repeat_inventory_or_save_anything(self):
        with self.terminal(command=("init", "--verbose"), width=44) as term:
            details = self.prompt(term, "No plan saved.")
            self.assertIn("Clear", details)
            (MOCK / "inventory-called").unlink()
            term.send("\n")
            term.finish()
        self.assertFalse((MOCK / "inventory-called").exists() or STATE.exists() or ROOT.exists())

    def test_join_decline_and_drift_precede_even_local_docker(self):
        self.write_inputs()
        other = "other.mydomain.test"
        settings = MOCK / "agent settings.yml"
        settings.write_text(f"server: {other}\n")
        settings.chmod(0o600)
        with self.terminal(command=("join",), config=settings) as term:
            review = self.prompt(term, f"Check {other}? [y/N]", "typo\ny")
            self.assertIn(str(settings), review)
            self.assertIn("administer Docker", review)
            self.assertNotIn(HOST, review)
            self.prompt(term, f"Check {other}? [y/N]", "")
            term.expect("No Server contacted.")
            term.finish()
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

    def test_join_interruptions_do_not_grant_contact(self):
        self.write_inputs()
        CONFIG.write_text(f"server: {HOST}\n")
        for answer in ("eof", signal.SIGINT, signal.SIGHUP):
            with self.subTest(answer=answer), self.terminal(command=("join",)) as term:
                self.prompt(term, f"Check {HOST}? [y/N]")
                if answer == "eof":
                    term.send("\x04")
                else:
                    term.process.send_signal(answer)
                term.finish(1)
            self.assertFalse((MOCK / "inventory-called").exists() or STATE.exists())

    def test_join_never_contacts_an_untrusted_destination(self):
        self.write_inputs()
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


if __name__ == "__main__":
    unittest.main(verbosity=2)
