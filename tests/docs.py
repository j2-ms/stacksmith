"""Offline checks for the repository and release entry points."""

import hashlib
from pathlib import Path
import re
import shutil
import subprocess
import tempfile
import textwrap
import unittest


ROOT = Path(__file__).resolve().parents[1]
LINK = re.compile(r"\[[^\]]+\]\(([^)\s]+)\)")
BLOCK = re.compile(r"```(\w*)\n(.*?)\n```", re.DOTALL)


def markdown_files():
    return (path for path in ROOT.rglob("*.md") if ".git" not in path.parts)


def anchors(path):
    text = BLOCK.sub("", path.read_text(encoding="utf-8"))
    return {re.sub(r"[^\w -]", "", title.lower()).replace(" ", "-")
            for title in re.findall(r"^#+ (.+)$", text, re.MULTILINE)} | set(re.findall(r'<a id="([^"]+)"></a>', text))


class Docs(unittest.TestCase):
    def check_link(self, doc, url):
        if url.startswith(("https://", "http://")):
            return
        relative, _, anchor = url.partition("#")
        dest = (doc.parent / relative).resolve() if relative else doc
        self.assertTrue(dest.is_relative_to(ROOT) and dest.exists(), (doc, url))
        if anchor:
            self.assertIn(anchor, anchors(dest), (doc, url))

    def test_local_links(self):
        for path in markdown_files():
            for url in LINK.findall(BLOCK.sub("", path.read_text(encoding="utf-8"))):
                self.check_link(path, url)

    def check_command_names(self, text, source):
        # Keep file locations in prose, checksum arguments and recovery checks.
        # Match the executable in shell examples and inline commands only.
        for number, line in enumerate(text.splitlines(), 1):
            location = f"{source}:{number}"
            self.assertNotRegex(line, r"(?:^\s*|&&\s*|\bsudo\s+)/usr/local/bin/stacksmith(?=\s|`|$)", location)
            self.assertNotIn("`/usr/local/bin/stacksmith ", line, location)

    def test_installed_command_examples(self):
        for path in markdown_files():
            self.check_command_names(path.read_text(encoding="utf-8"), path)
        examples = BLOCK.findall((ROOT / "README.md").read_text(encoding="utf-8"))
        self.assertIn(("sh", "stacksmith status"), examples)
        self.assertIn(("sh", "sudo stacksmith"), examples)

    def test_first_session_goes_from_installer_to_portainer(self):
        readme = (ROOT / "README.md").read_text(encoding="utf-8")
        intro = readme.split("## Install the CLI", 1)[0]
        self.assertIn("# Stacksmith\n\n> [!WARNING]\n> Stacksmith is in v0. Expect breaking changes until v1.", intro)
        self.assertIn("(docs/release.md#before-upgrading)", intro)
        for word in ("Portainer", "Traefik", "Docker", "HTTPS"):
            self.assertIn(word, intro)
        # Keep publishing, build instructions and legacy menus off the path
        # between the installer and the first sign-in.
        first = readme.split("## Already running containers?", 1)[0]
        self.assertEqual([lang for lang, _ in BLOCK.findall(first)], ["bash", "sh"])
        self.assertEqual(BLOCK.findall(first)[1][1], "stacksmith setup")
        self.assertNotRegex(first, r"v\d+\.\d+\.\d+|(?i:menu|until publication)")
        for word in ("Cloudflare", "Tailscale", "systemd", "hidden prompt", "Sign in as `admin`", "Change the password"):
            self.assertIn(word, first)
        for document in ("VISION.md", "UBIQUITOUS_LANGUAGE.md"):
            self.assertIn(document, readme)

    def test_sudo_lookup_in_release_guide(self):
        guide = (ROOT / "docs/release.md").read_text(encoding="utf-8")
        active = guide.split("## Find the active copy\n", 1)[1].split("\n## ", 1)[0]
        self.assertIn(("sh", "sudo -l -- stacksmith"), BLOCK.findall(active))
        self.assertIn("`/usr/local/bin/stacksmith`", active.split("sudo -l -- stacksmith", 1)[1])

    def test_preserved_entry_points(self):
        for path, ids in {
            "README.md": ["stacksmith", "first-five-minutes", "where-things-live",
                          "prepare-an-application", "operator-guide", "build-and-test", "license"],
            "CONTRIBUTING.md": ["contributing-to-stacksmith", "build-and-test", "safe-tests", "integration-tests"],
            "docs/releasing.md": ["publishing-stacksmith"],
            "docs/release.md": ["stacksmith-releases", "first-install", "update-the-cli",
                                "interruption-and-rollback", "operator-verification",
                                "save-the-recovery-tool", "check-the-installed-file", "report-a-problem",
                                "maintainer-procedure", "reproduction-and-tests"],
            "docs/operators.md": ["first-look-before-installation", "agent-contract"],
        }.items():
            self.assertFalse(set(ids) - anchors(ROOT / path), path)

    def test_pause_guides_explain_both_timer_owner_labels(self):
        for path in ("docs/operators.md", "internal/maintenance/README.md"):
            text = (ROOT / path).read_text(encoding="utf-8")
            pause = text.split("sudo stacksmith maintenance disable --plan\n```", 1)[1].split("\n## ", 1)[0]
            for label in ("`Core`", "`legacy`"):
                self.assertIn(label, pause, path)

    def test_first_install_and_recovery_use_the_checked_launcher(self):
        readme = (ROOT / "README.md").read_text(encoding="utf-8")
        guide = (ROOT / "docs/release.md").read_text(encoding="utf-8")
        self.assertNotRegex(readme, r"\bgo (build|test|mod|vet)\b|## Build and test")
        self.assertNotIn("## Maintainer procedure", guide)
        command = BLOCK.findall(readme)[0][1]
        self.assertEqual(len(command.splitlines()), 1)
        self.assertEqual(BLOCK.findall(guide)[0][1], command)
        self.assertEqual(BLOCK.findall(guide)[1][1], command[:-1] + " --save'")
        self.assertEqual(BLOCK.findall(guide)[2][1], command[:-1] + " --strict'")
        self.assertIn(" https://raw.githubusercontent.com/j2-ms/stacksmith/main/scripts/start ", command)
        self.assertTrue(command.endswith(" --start'"))
        self.assertLessEqual((ROOT / "scripts/start").stat().st_size, 65536)
        self.assertNotIn("/latest", command)
        self.assertNotRegex(command, r"v[0-9]+\.[0-9]+\.[0-9]+")
        for doc in (readme, guide):
            self.assertNotRegex(doc, r"(?i)until (?:that release|publication)")
        pin = hashlib.sha256((ROOT / "scripts/start").read_bytes()).hexdigest()
        self.assertIn(pin, command)
        self.assertLess(command.index("sha256sum -c"), command.index('/bin/bash -p "$f"'))

    def test_readme_uses_shared_artwork(self):
        readme = (ROOT / "README.md").read_text(encoding="utf-8")
        brand = "https://raw.githubusercontent.com/j2-ms/brand/main"
        self.assertIn(f'src="{brand}/marks/stacksmith-lockup.svg"', readme)
        self.assertIn(f'srcset="{brand}/marks/stacksmith-lockup-on-dark.svg"', readme)
        self.assertIn(f'src="{brand}/covers/stacksmith.jpg"', readme)
        self.assertTrue((ROOT / "assets/brand/logo/stacksmith-lockup-on-dark.svg").is_file())

    def test_cosign_pins_match_the_legacy_instructions_and_signing_job(self):
        launcher = (ROOT / "scripts/start").read_text(encoding="utf-8")
        guide = (ROOT / "docs/release.md").read_text(encoding="utf-8")
        workflow = (ROOT / ".github/workflows/release.yml").read_text(encoding="utf-8")
        pins = dict(re.findall(r"(amd64|arm64)\) pin=([a-f0-9]{64}) ;;", launcher))
        self.assertEqual(set(pins), {"amd64", "arm64"})
        self.assertNotEqual(pins["amd64"], pins["arm64"])
        for arch, digest in pins.items():
            self.assertIn(f"arch={arch}\n    pin={digest} ;;", guide)
        self.assertIn(pins["amd64"] + "  cosign", workflow)
        self.assertIn("bash scripts/build-installer > dist/install.sh", workflow)
        self.assertIn('bash scripts/build-installer | cmp - "$assets/install.sh"', workflow)

    def test_recovery_precedes_the_first_update(self):
        readme = (ROOT / "README.md").read_text(encoding="utf-8")
        guide = (ROOT / "docs/release.md").read_text(encoding="utf-8")
        helper = (ROOT / "scripts/recover").read_bytes()
        self.assertLessEqual(len(helper), 65536)
        section = guide.split("## Prepare the first update\n")[1].split("\n## ", 1)[0]
        # This download predates automatic recovery. Keep the original
        # reviewed bytes available while newer installers migrate the tool.
        pin = "4e9b766893f7e73aa8f0e04e9d0124f636c4eb03b85f7fc6015d57971c75a520"
        revision = "08ab1d0d0c6b9709478d680a5a5edbefd9f06b90"
        self.assertNotEqual(hashlib.sha256(helper).hexdigest(), pin)
        self.assertIn(pin.encode(), helper)
        workflow = (ROOT / ".github/workflows/ci.yml").read_text(encoding="utf-8")
        self.assertIn("ref: " + revision, workflow)
        self.assertIn(pin + "  .recovery-v1/scripts/recover", workflow)
        command = BLOCK.findall(section)[0][1]
        self.assertRegex(command, r' -o "\$f" https://raw\.githubusercontent\.com/j2-ms/stacksmith/[0-9a-f]{40}/scripts/recover ')
        self.assertIn("/" + revision + "/scripts/recover ", command)
        self.assertIn(pin, command)
        self.assertLess(command.index("sha256sum -c"), command.index('/bin/bash -p "$f" prepare'))
        for tag in ("v0.5.0", "v0.6.0"):
            for line in (ROOT / "tests" / (tag + ".sha256")).read_text().splitlines():
                if "stacksmith-linux-" in line:
                    self.assertIn(f'"{line.split()[0]}": "{tag}"'.encode(), helper)
        for doc in (readme, guide):
            self.assertLess(doc.index("#prepare-the-first-update"), doc.index("`stacksmith update`"))
            self.assertIn("sudo stacksmith-recover", doc)
        recovery = guide.split("## Interruption and rollback\n")[1]
        self.assertEqual(BLOCK.findall(recovery)[:2], [("sh", "sudo stacksmith-recover"),
                                                       ("sh", "sudo stacksmith-recover restore")])

    def test_reporting_links(self):
        guide = (ROOT / "docs/release.md").read_text(encoding="utf-8")
        self.assertIn("https://github.com/j2-ms/stacksmith/issues/new?template=bug.yml", guide)
        self.assertTrue((ROOT / ".github/ISSUE_TEMPLATE/bug.yml").is_file())
        self.assertIn("https://github.com/j2-ms/stacksmith/security/advisories/new",
                      (ROOT / "SECURITY.md").read_text(encoding="utf-8"))

    def test_upgrade_distinguishes_the_old_prompt_from_the_approved_command(self):
        guide = (ROOT / "docs/release.md").read_text(encoding="utf-8")
        update = guide.split("## Update the CLI\n", 1)[1].split("## Check the installed file\n", 1)[0]
        self.assertIn("`[y/N]`", update)
        self.assertIn("v0.4.0", update)
        self.assertIn("v0.1.0", update)
        self.assertIn("`stacksmith apply --plan <id>`", update)
        self.assertIn("full 64-character ID", update)
        plan, apply = [script for lang, script in BLOCK.findall(update) if lang == "bash"]
        self.assertIn('sudo stacksmith update cli --tag "$tag" --commit "$commit" --plan', plan)
        self.assertNotIn("apply --plan", plan)
        self.assertIn('sudo stacksmith apply --plan "$id"', apply)

    @unittest.skipUnless(shutil.which("bash"), "Bash required to render the release introduction")
    def test_setup_highlights_only_on_v060(self):
        notes = self.render_introduction("v0.6.0")
        for expected in ("New in v0.6.0", "`stacksmith setup`", "guided-server-setup", "join-an-agent",
                         "Tailscale name", "Both default to no", "temporary password", "My account",
                         "Docker hostname", "verify-removal-and-reinstall", "browserDevices", "accessHost"):
            self.assertIn(expected, notes)
        self.assertNotIn("New in v0.5.0", notes)
        for other in ("v0.5.0", "v0.6.1"):
            self.assertNotIn("New in v0.6.0", self.render_introduction(other))

    @unittest.skipUnless(shutil.which("bash"), "Bash required to render the release introduction")
    def test_v070_upgrade_and_breaking_changes(self):
        notes = self.render_introduction("v0.7.0")
        self.assertIn("New in v0.7.0", notes)
        self.assertNotIn("New in v0.6.0", notes)
        self.assertNotIn("Pre-release", notes)
        steps = ("README.md#install-the-cli", "`stacksmith setup`", "README.md#sign-in-to-portainer",
                 "Updating from v0.5.0 or v0.6.0", "prepare-the-first-update", "Recovery ready",
                 "keep-an-independent-review", "`stacksmith resume`", "15 minutes", "`sudo stacksmith-recover`")
        remaining = notes
        for step in steps:
            self.assertIn(step, remaining)
            remaining = remaining.split(step, 1)[1]
        for expected in ("v0.6.0 and earlier cannot read v2 reviews", "discarded", "no decision deadline",
                         "`inspect`", "`doctor LOGIN`", "exit 1 before connecting", "migrate-pre-install-scripts",
                         "docs/work.md#scripts", "`stacksmith upgrade`", "upgrade-this-host", "Compose",
                         "`stacksmith uninstall`", "docs/uninstall.md"):
            self.assertIn(expected, notes)
        for other in ("v0.6.0", "v0.7.1"):
            other_notes = self.render_introduction(other)
            self.assertNotIn("New in v0.7.0", other_notes)
            self.assertNotIn("Recovery ready", other_notes)

    @unittest.skipUnless(shutil.which("bash"), "Bash required to render the release introduction")
    def test_v080_distinguishes_updating_to_it_from_using_it(self):
        notes = self.render_introduction("v0.8.0")
        self.assertIn("New in v0.8.0", notes)
        self.assertNotIn("Pre-release", notes)
        before, after = notes.split("With v0.8.0 installed")
        for text in ("v0.7.0 or v0.7.1", "`sudo stacksmith work`", "keep-an-independent-review",
                     "before approving", "before-upgrading", "interruption-and-rollback",
                     "block CLI updates and erasure"):
            self.assertIn(text, before)
        tasks = ["v0.7.0 or later", "`sudo stacksmith work`", "`stacksmith update cli --plan`",
                 "docs/work.md#continue-a-task", "`stacksmith update`", "before approving"]
        positions = [before.index(task) for task in tasks]
        self.assertEqual(positions, sorted(positions))
        self.assertLess(notes.index("`sudo stacksmith-recover`"), notes.index("`stacksmith status`"))
        for text in ("without another question", "recovery tool",
                     "docs/uninstall.md#save-an-independent-record"):
            self.assertIn(text, after)
        for other in ("v0.7.1", "v0.8.1"):
            self.assertNotIn("v0.8.0", self.render_introduction(other))

    def test_release_links_use_the_approved_commit(self):
        workflow = (ROOT / ".github/workflows/release.yml").read_text(encoding="utf-8")
        self.assertIn('source="https://github.com/$GITHUB_REPOSITORY/blob/$GITHUB_SHA"', workflow)
        self.assertIn('guide="$source/docs/release.md"', workflow)
        self.assertIn('gh release create "$GITHUB_REF_NAME" --repo "$GITHUB_REPOSITORY" --verify-tag', workflow)
        self.assertIn('--title "Stacksmith $GITHUB_REF_NAME"', workflow)
        self.assertIn('--generate-notes --notes-file "$RUNNER_TEMP/notes.md"', workflow)
        notes = workflow.split('cat > "$RUNNER_TEMP/notes.md" <<EOF\n')[1].split("\n          EOF")[0]
        self.assertNotRegex(notes, r"(?i)\bsince v\d+\.\d+\.\d+\b")
        links = LINK.findall(notes)
        for link in links:
            self.assertTrue(link.startswith(("$source/", "$guide#")), link)
            self.check_link(ROOT / "README.md",
                            link.replace("$guide", "docs/release.md").replace("$source/", ""))
        for anchor in ("first-install", "first-check", "update-the-cli", "interruption-and-rollback",
                       "uninstall-the-cli", "troubleshooting"):
            self.assertIn("$guide#" + anchor, links)

    def render_introduction(self, tag, operation="stable"):
        workflow = (ROOT / ".github/workflows/release.yml").read_text(encoding="utf-8")
        # Render only the introduction. Never invoke the publication command.
        start = workflow.index('          source="https://github.com/')
        script = textwrap.dedent(workflow[start:workflow.index("          gh release create", start)])
        commit = "a" * 40
        with tempfile.TemporaryDirectory() as work:
            # Git Bash can truncate a long -c argument before the closing EOF.
            result = subprocess.run(["bash", "-peu"], input=script.encode(), cwd=work, capture_output=True,
                                    env={"GITHUB_REPOSITORY": "j2-ms/stacksmith", "GITHUB_SHA": commit,
                                         "GITHUB_REF_NAME": tag, "RUNNER_TEMP": ".", "OPERATION": operation})
            self.assertEqual((result.returncode, result.stderr), (0, b""))
            notes = (Path(work) / "notes.md").read_text(encoding="utf-8")
        self.check_command_names(notes, tag)
        if operation == "stable":
            self.assertTrue(notes.startswith("Set up Portainer over HTTPS"))
        else:
            self.assertIn("first.\n\nSet up Portainer over HTTPS", notes)
        for example in ("`stacksmith doctor`", "`status --fleet`", "`discover --fleet`",
                        "exit 1", "exit 2", "unknown role", "Other hosts' results"):
            self.assertIn(example, notes)
        self.assertNotIn("stacksmith inspect", notes)
        for link in LINK.findall(notes):
            self.assertTrue(link.startswith(f"https://github.com/j2-ms/stacksmith/blob/{commit}/"), link)
            self.check_link(ROOT / "README.md", link.split(f"/blob/{commit}/", 1)[1])
        return notes

    @unittest.skipUnless(shutil.which("bash"), "Bash required to render the release introduction")
    def test_release_introduction(self):
        release = self.render_introduction("v0.6.0")
        for expected in ("save-the-recovery-tool", "`stacksmith update`", "before-upgrading",
                         "try-one-cli-candidate", "Ordinary updates skip prereleases"):
            self.assertIn(expected, release)
        self.assertNotIn("New in v0.5.0", release)
        self.assertNotIn("try-one-cli-candidate", self.render_introduction("v0.6.1"))
        current = self.render_introduction("v0.5.0")
        self.assertNotIn("try-one-cli-candidate", current)
        for expected in ("New in v0.5.0", "temporary Cosign", "Upgrading from v0.3.0",
                         "full plan ID", "save-the-recovery-tool", "Scripts", "guided-server-setup",
                         "`stacksmith setup`", "`stacksmith status`", "`stacksmith resume`", "`--verbose`",
                         "`stacksmith update`", "`stacksmith upgrade`", "`sudo stacksmith plan update`",
                         "`sudo stacksmith update cli --plan`", "migrate-service-commands-from-v040", "separate-management-access", "init server --check",
                         "check-the-installed-file", "docs/work.md", "CONTRIBUTING.md#build-and-test"):
            self.assertIn(expected, current)
        later = self.render_introduction("v0.5.1")
        self.assertNotIn("New in v0.5.0", later)
        self.assertNotIn("Upgrading from v0.3.0", later)
        self.assertNotIn("Pre-release", later)
        candidate = self.render_introduction("v1.2.4", "candidate")
        self.assertTrue(candidate.startswith("**While marked Pre-release**"))
        self.assertIn("one-time trial", candidate)
        self.assertNotIn("New in v0.7.0", candidate)
        for text in (candidate, self.render_introduction("v1.2.4")):
            self.assertIn("prepare-the-first-update", text)
            self.assertIn("sudo stacksmith-recover", text)
            self.assertIn("stacksmith resume", text)

    @unittest.skipUnless(shutil.which("bash"), "Bash required for syntax checks")
    def test_shell_examples_parse(self):
        for path in markdown_files():
            text = path.read_text(encoding="utf-8")
            for lang, script in BLOCK.findall(text):
                if lang in ("sh", "bash"):
                    result = subprocess.run(["bash", "-n"], input=script, text=True, capture_output=True)
                    self.assertEqual(result.returncode, 0, (path, result.stderr))


if __name__ == "__main__":
    unittest.main(verbosity=2)
