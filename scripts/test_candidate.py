"""Exercise the inventory policy without a network, a release or a CLI."""

import base64
import hashlib
import importlib.util
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch


spec = importlib.util.spec_from_file_location("candidate", Path(__file__).with_name("candidate.py"))
candidate = importlib.util.module_from_spec(spec)
spec.loader.exec_module(candidate)


class Candidate(unittest.TestCase):
    def setUp(self):
        work = tempfile.TemporaryDirectory()
        self.addCleanup(work.cleanup)
        self.files = Path(work.name)
        self.stable, self.tag = "v0.6.0", "v0.7.0"
        self.commit = "a" * 40
        self.selection = f"{self.stable} {'b' * 40} 101 {'b' * 40}\n"
        rows = []
        for index, name in enumerate(sorted(candidate.ASSETS, reverse=True), 1):
            (self.files / name).write_bytes(name.encode())
            rows.append(dict(id=index, name=name, size=len(name), state="uploaded",
                             digest="sha256:" + hashlib.sha256(name.encode()).hexdigest()))
        self.row = dict(tag_name=self.tag, id=102, draft=False, prerelease=True, immutable=True,
                        published_at="2026-12-30T00:00:00Z", target_commitish="main", assets=rows)
        self.releases = [self.row, dict(tag_name=self.stable, id=101, draft=False, prerelease=False, immutable=True)]
        self.ref = dict(ref="refs/tags/" + self.tag, object=dict(type="commit", sha=self.commit))
        self.base = dict(path=".github/trial-base", type="file", encoding="base64",
                         content=base64.b64encode((self.stable + "\n").encode()).decode() + "\n")
        self.calls = {
            "releases?per_page=100&page=1": self.releases,
            "git/matching-refs/heads/" + self.tag: [],
            "git/ref/tags/" + self.tag: self.ref,
            "branches/main": dict(commit=dict(sha=self.commit)),
            "contents/.github/trial-base?ref=" + self.commit: self.base,
        }
        fake = patch.object(candidate, "get", side_effect=lambda path: self.calls[path])
        fake.start()
        self.addCleanup(fake.stop)

    def resolve(self):
        return candidate.resolve(self.tag, self.selection, self.files)

    def test_inventory_binds_verified_bytes_and_exact_signed_tag(self):
        record = self.resolve()
        self.assertEqual(record, candidate.resolve(self.tag, self.selection))
        self.assertEqual([r["name"] for r in record["assets"]], sorted(candidate.ASSETS))
        self.assertEqual((record["tagObject"], record["commit"]), (self.commit, self.commit))
        annotation = "d" * 40
        self.calls["git/tags/" + annotation] = dict(tag=self.tag, sha=annotation,
                                                   verification=dict(verified=True), object=self.ref["object"])
        self.ref["object"] = dict(type="tag", sha=annotation)
        self.assertEqual(self.resolve(), dict(record, tagObject=annotation))
        self.calls["git/tags/" + annotation]["verification"]["verified"] = False
        with self.assertRaises(ValueError):
            self.resolve()

    def test_ineligible_or_ambiguous(self):
        for target, key, value in (
            (self.row, "prerelease", False), (self.row, "immutable", False),
            (self.releases[1], "immutable", False),
            (self.row, "draft", True), (self.row, "id", True), (self.row, "id", 101),
            (self.row, "target_commitish", "other"), (self.row, "published_at", None),
            (self.ref, "ref", "refs/heads/" + self.tag), (self.ref["object"], "sha", "short"),
            (self.base, "content", "djAuNS4wCg=="), (self.base, "type", "dir"),
            (self.calls["branches/main"]["commit"], "sha", "c" * 40),
            (self.row["assets"][0], "id", 2), (self.row["assets"][0], "size", True),
            (self.row["assets"][0], "state", "open"), (self.row["assets"][0], "name", "../file"),
            (self.row["assets"][0], "digest", "sha256:" + "c" * 64),
        ):
            with self.subTest(key=key, value=value), patch.dict(target, {key: value}):
                with self.assertRaises((KeyError, ValueError, TypeError)):
                    self.resolve()
        for newer in (True, False):
            self.releases.append(dict(self.row, tag_name="v0.10.1", id=105, prerelease=newer))
            with self.assertRaises(ValueError):
                self.resolve()
            self.releases.pop()
        for stable in ("v0.5.0", "v0.7.0", "v0.9.0", "v00.6.0"):
            with self.assertRaises(ValueError):
                candidate.resolve(self.tag, self.selection.replace(self.stable, stable))
        with self.assertRaises(ValueError):
            candidate.unique([("immutable", False), ("immutable", True)])

    def test_branch_matches_must_belong_to_the_candidate_prefix(self):
        path = "git/matching-refs/heads/" + self.tag
        branch = "refs/heads/" + self.tag
        self.calls[path] = [{"ref": branch + "0"}]
        self.assertEqual(self.resolve()["tag"], self.tag)
        for bad in (branch, "refs/heads/" + self.stable + "0"):
            with self.subTest(ref=bad), self.assertRaises(ValueError):
                self.calls[path] = [{"ref": bad}]
                self.resolve()

    def test_unlisted_file_or_changed_bundle(self):
        extra = self.files / "unlisted"
        extra.write_bytes(b"extra")
        with self.assertRaises(ValueError):
            self.resolve()
        extra.unlink()
        path = self.files / "NOTICE.sigstore.json"
        path.write_bytes(b"x" * path.stat().st_size)
        with self.assertRaises(ValueError):
            self.resolve()
        path.unlink()
        with self.assertRaises(ValueError):
            self.resolve()

    def test_strict_pin_cannot_skip_trial_checks(self):
        path = "releases/tags/" + self.tag
        self.calls[path] = dict(self.row, prerelease=False)
        self.assertEqual(candidate.published(self.tag, self.commit), 102)
        for changes in (dict(prerelease=True), dict(draft=True), dict(id=True),
                        dict(tag_name=self.stable), dict(target_commitish="other")):
            with patch.dict(self.calls[path], changes), self.assertRaises(ValueError):
                candidate.published(self.tag, self.commit)


if __name__ == "__main__":
    unittest.main()
