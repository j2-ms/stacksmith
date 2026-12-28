"""Offline checks for the repository and release entry points."""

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


def anchors(path):
    text = BLOCK.sub("", path.read_text(encoding="utf-8"))
    return {re.sub(r"[^\w -]", "", title.lower()).replace(" ", "-")
            for title in re.findall(r"^#+ (.+)$", text, re.MULTILINE)}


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
        for path in ROOT.rglob("*.md"):
            if ".git" in path.parts:
                continue
            for url in LINK.findall(BLOCK.sub("", path.read_text(encoding="utf-8"))):
                self.check_link(path, url)

    def test_preserved_entry_points(self):
        for path, ids in {
            "README.md": ["stacksmith-core", "first-five-minutes", "where-things-live",
                          "prepare-an-application", "operator-guide", "build-and-test", "license"],
            "docs/release.md": ["stacksmith-core-releases", "first-install", "update-the-cli",
                                "interruption-and-rollback", "operator-verification",
                                "maintainer-procedure", "reproduction-and-tests"],
            "docs/operators.md": ["first-look-before-installation", "agent-contract"],
        }.items():
            self.assertFalse(set(ids) - anchors(ROOT / path), path)

    def test_release_links_use_the_approved_commit(self):
        workflow = (ROOT / ".github/workflows/release.yml").read_text(encoding="utf-8")
        self.assertIn('source="https://github.com/$GITHUB_REPOSITORY/blob/$GITHUB_SHA"', workflow)
        self.assertIn('guide="$source/docs/release.md"', workflow)
        self.assertIn('gh release create "$GITHUB_REF_NAME" --repo "$GITHUB_REPOSITORY" --verify-tag', workflow)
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

    @unittest.skipUnless(shutil.which("bash"), "Bash required to render the release introduction")
    def test_release_introduction(self):
        workflow = (ROOT / ".github/workflows/release.yml").read_text(encoding="utf-8")
        # Render only the introduction. Never invoke the publication command.
        start = workflow.index('          source="https://github.com/')
        script = textwrap.dedent(workflow[start:workflow.index("          gh release create", start)])
        commit = "a" * 40
        with tempfile.TemporaryDirectory() as work:
            result = subprocess.run(["bash", "-peu", "-c", script], cwd=work, capture_output=True,
                                    env={"GITHUB_REPOSITORY": "j2-ms/stacksmith", "GITHUB_SHA": commit,
                                         "RUNNER_TEMP": "."})
            self.assertEqual((result.returncode, result.stderr), (0, b""))
            notes = (Path(work) / "notes.md").read_text(encoding="utf-8")
        for example in ("`stacksmith inspect operator@compute`", "`status --fleet`", "`discover --fleet`",
                        "exit 1", "exit 2", "unknown role", "Other hosts' results"):
            self.assertIn(example, notes)
        for link in LINK.findall(notes):
            self.assertTrue(link.startswith(f"https://github.com/j2-ms/stacksmith/blob/{commit}/"), link)

    @unittest.skipUnless(shutil.which("bash"), "Bash required for syntax checks")
    def test_shell_examples_parse(self):
        for path in ("README.md", "CONTRIBUTING.md", "docs/release.md",
                     "docs/operators.md", "docs/releasing.md"):
            for lang, script in BLOCK.findall((ROOT / path).read_text(encoding="utf-8")):
                if lang in ("sh", "bash"):
                    # Older reference snippets use a literal placeholder for an ID.
                    script = script.replace("<id>", "0" * 64)
                    result = subprocess.run(["bash", "-n"], input=script, text=True, capture_output=True)
                    self.assertEqual(result.returncode, 0, (path, result.stderr))


if __name__ == "__main__":
    unittest.main(verbosity=2)
