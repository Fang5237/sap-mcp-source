"""Offline tests for publication ordering and rollback. Never contact GitHub."""

from contextlib import redirect_stdout
import io
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import publish as p


class RehearsalTests(unittest.TestCase):
    def test_explicit_baseline_only(self):
        with patch.dict(p.os.environ, SAP_TEST_V210="ignored"):
            self.assertNotIn("SAP_TEST_V210", p.rehearsal_env("2.1.1", None))

    def test_reject_old_target_and_wrong_center(self):
        with self.assertRaisesRegex(ValueError, "newer target"):
            p.rehearsal_env("2.1.0", Path(__file__))
        with self.assertRaisesRegex(ValueError, "official"):
            p.rehearsal_env("2.1.1", Path(__file__))

    def test_verified_absolute_baseline(self):
        with patch.object(p, "digest", return_value=p.V210_SHA256):
            self.assertEqual(
                p.rehearsal_env("2.1.1", Path(__file__))["SAP_TEST_V210"],
                str(Path(__file__).resolve()),
            )


class ReleaseTests(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.folder = Path(directory.name)
        for group, names in (("pages", p.FILES), ("assets", p.ASSETS)):
            target = self.folder / group
            target.mkdir()
            for name in names:
                (target / name).write_bytes(name.encode())
        (self.folder / "internal-only.txt").write_text("private")
        self.old = {name: "b2xk" for name in p.FILES}
        self.draft = dict(
            isDraft=True,
            assets=[
                dict(name=n, digest="sha256:" + p.digest(self.folder / "assets" / n))
                for n in p.ASSETS
            ],
        )
        self.gh = self.enterContext(patch.object(p, "gh", side_effect=self.command))
        self.fetch = self.enterContext(patch.object(p, "fetch"))
        self.snapshot = self.enterContext(
            patch.object(p, "snapshot", return_value=("restored", self.old))
        )
        self.enterContext(patch.object(p, "head", side_effect=["base", "new"]))
        self.latest = "v2.0.5"
        self.enterContext(
            patch.object(p, "api", side_effect=lambda path: dict(tag_name=self.latest))
        )
        self.changes = []

    def command(self, *args, data=None):
        if args[:2] == ("release", "edit") and args[-1] == "--latest":
            self.latest = args[2]
        if args[:2] == ("api", "graphql"):
            change = data["variables"]["input"]
            self.changes.append(change)
            oid = "new" if len(self.changes) == 1 else "restored"
            return json.dumps(
                dict(data=dict(createCommitOnBranch=dict(commit=dict(oid=oid))))
            )
        if args[:2] == ("release", "view"):
            return json.dumps(self.draft)
        if args[:2] == ("release", "create"):
            self.assertEqual(
                set(args[-3:]), {str(self.folder / "assets" / n) for n in p.ASSETS}
            )
        self.assertNotIn("internal-only.txt", str(args))

    def run_release(self):
        with redirect_stdout(io.StringIO()):
            p.publish(self.folder, "base", self.old)

    def test_success(self):
        self.run_release()
        self.assertEqual(self.fetch.call_count, 9)
        (change,) = self.changes
        self.assertEqual(change["expectedHeadOid"], "base")
        self.assertEqual(
            {row["path"] for row in change["fileChanges"]["additions"]}, set(p.FILES)
        )
        self.assertEqual(self.gh.call_args.args[-1], "--latest")

    def test_wrong_digest(self):
        self.draft["assets"][0]["digest"] = "bad"
        with self.assertRaises(RuntimeError):
            self.run_release()
        self.assertFalse(self.changes)
        self.fetch.assert_not_called()

    def test_public_asset_failed(self):
        self.fetch.side_effect = OSError("interrupted")
        with self.assertRaises(OSError):
            self.run_release()
        self.assertFalse(self.changes)

    def test_pages_failed(self):
        with patch.object(
            p, "verify_site", side_effect=[RuntimeError("stale"), None]
        ) as check:
            with self.assertRaisesRegex(RuntimeError, "stale"):
                self.run_release()
        self.assertEqual(check.call_count, 2)
        self.assertEqual([c["expectedHeadOid"] for c in self.changes], ["base", "new"])
        self.assertEqual(
            {
                r["path"]: r["contents"]
                for r in self.changes[-1]["fileChanges"]["additions"]
            },
            self.old,
        )

    def test_lost_promotion_response(self):
        def lost(*args, **kwargs):
            reply = self.command(*args, **kwargs)
            if args[:3] == ("release", "edit", p.TAG) and args[-1] == "--latest":
                raise TimeoutError("lost response")
            return reply

        self.gh.side_effect = lost
        with self.assertRaises(TimeoutError):
            self.run_release()
        self.assertEqual(self.latest, "v2.0.5")
        self.assertEqual(self.fetch.call_count, 15)

    def test_concurrent_change(self):
        with patch.object(p, "head", return_value="other"):
            with self.assertRaises(RuntimeError):
                self.run_release()
        self.gh.assert_not_called()

    def test_duplicate_version_rejected_before_build(self):
        with (
            patch.object(p.sys, "argv", ["publish.py", p.VERSION]),
            patch.object(p, "verified_manifest", return_value={"version": p.VERSION}),
            patch.object(p.tempfile, "mkdtemp") as create,
            patch.object(p.sys, "stderr", io.StringIO()),
        ):
            self.latest = p.TAG
            with self.assertRaises(SystemExit) as error:
                p.main()
            self.assertEqual(error.exception.code, 2)
            self.assertIn("Publish a new version only", p.sys.stderr.getvalue())
            create.assert_not_called()
            self.gh.assert_not_called()

    def test_reject_extra_files(self):
        with self.assertRaises(ValueError):
            p.commit("base", dict(self.old, extra=""), "invalid")
        self.gh.assert_not_called()


if __name__ == "__main__":
    unittest.main()
