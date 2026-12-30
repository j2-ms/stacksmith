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
    def terminal(self, *, menu=False, width=44, umask=-1):
        args = [CLI] if menu else [CLI, *SETUP]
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

    def config(self, term, devices="100.64.0.2", peers=""):
        self.prompt(term, "Management hostname", HOST)
        self.prompt(term, "ACME contact email", "ops@mydomain.test")
        self.prompt(term, "Admin device addresses", devices)
        self.prompt(term, "Status-only peers", peers)

    def menu_setup(self, term):
        self.prompt(term, "Choose [1]", "6")
        self.prompt(term, "guided Server settings", "setup")

    def expect_plan(self, term, *, defer=True):
        review, label, decision = term.expect("> ").partition("Single-use plan ID\n")
        output = " ".join(review.split())
        self.assertIn("Review init server", output)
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
        if defer:
            term.send("\n")
        return plan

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
            self.prompt(term, "Status-only peers", "100.64.0.3")
            term.expect("Try again", error=True)
            self.prompt(term, "Status-only peers", "")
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

    def test_menu_offers_setup_and_defers_separate_apply(self):
        with self.terminal(menu=True, width=80) as term:
            self.menu_setup(term)
            self.config(term, "loopback", "100.64.0.3")
            self.prompt(term, ASK_TOKEN, SECRET)
            review = self.prompt(term, "127.0.0.1:9443", "save")
            self.assertIn("cannot verify", review)
            plan = self.expect_plan(term)
            changes = " ".join(plan["impact"]["changes"])
            for item in ("127.0.0.1:9443", HOST + ":9443", "GET /api/status", "100.64.0.3"):
                self.assertIn(item, changes)
            deferred = self.prompt(term, "Plan saved.", "q")
            self.assertIn("Choose [1]", deferred)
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
            self.prompt(term, "Admin device addresses", "100.64.0.2")
            self.prompt(term, "Status-only peers")
            attrs = termios.tcgetattr(term.stdout)
            attrs[3] &= ~termios.ICANON
            termios.tcsetattr(term.stdout, termios.TCSANOW, attrs)
            term.send("\n")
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
        for menu in (False, True):
            for answer in ("eof", signal.SIGINT):
                with self.subTest(menu=menu, answer=answer), self.terminal(menu=menu) as term:
                    if menu:
                        self.menu_setup(term)
                    if CONFIG.exists():
                        term.expect("Both private inputs")
                    else:
                        self.config(term)
                        self.prompt(term, ASK_TOKEN, SECRET)
                        self.prompt(term, "Type save", "save")
                    plan = self.expect_plan(term, defer=False)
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
        with self.terminal() as term:
            text = self.prompt(term, ASK_TOKEN, str(source))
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
            term.expect("changed during", error=True)
            term.finish(1)
        self.assertFalse(CONFIG.exists())
        self.assertEqual(TOKEN.read_bytes(), saved + b" ")

    def test_automation_and_missing_inputs(self):
        result = self.run_cli("init", "server", "--plan", code=1)
        self.assertIn("sudo stacksmith init server --setup\n", result.stderr)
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
        with self.terminal() as term:
            term.expect("stacksmith_portainer-data", error=True)
            term.finish(1)
            self.assertNotIn(b"(hidden)", term.transcript[term.stdout])
        with self.terminal(menu=True) as term:
            self.menu_setup(term)
            term.expect("stacksmith_portainer-data", error=True)
            pending = self.prompt(term, "Enter", "q")
            self.assertNotIn("Choose [1]", pending)
            term.finish()
            self.assertNotIn(b"(hidden)", term.transcript[term.stdout])
        self.assertFalse(ROOT.exists() or STATE.exists())


if __name__ == "__main__":
    unittest.main(verbosity=2)
