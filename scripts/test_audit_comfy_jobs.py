import hashlib
import os
from unittest.mock import patch
from recover_comfy_outputs import recover
import json
import sqlite3
import tempfile
import unittest
import uuid
from contextlib import closing
from pathlib import Path

from audit_comfy_jobs import inspect


class ComfyAuditTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.data = Path(tmp.name)
        self.db = self.data / "publictools/catalog/plugins.sqlite"
        self.db.parent.mkdir(parents=True)
        with closing(sqlite3.connect(self.db)) as db:
            db.execute("create table jobs (id text,plugin text,state text,record text)")
        key = "a" * 64
        self.ref = str(uuid.uuid5(uuid.NAMESPACE_OID, "Agent-home-station:comfyui:" + key))
        self.job = dict(id=key, plugin="comfyui", state="running", tool="comfyui.run",
                        remote_id=self.ref, context={"account": "synthetic-owner"},
                        arguments={"save_node": "42", "binding": "b" * 64})
        scope = hashlib.sha256(b"station-comfyui:synthetic-owner").hexdigest()
        self.private = self.data / "tools/comfyui/private" / scope
        self.out = self.private / "output" / ("station-" + self.ref)
        self.out.mkdir(parents=True)
        (self.out / "synthetic").write_bytes(b"fixture")

    def save(self):
        with closing(sqlite3.connect(self.db)) as db:
            db.execute("insert into jobs values (?, 'comfyui','running',?)",
                       (self.job["id"], json.dumps(self.job)))
            db.commit()

    def test_read_only_inventory(self):
        self.save()
        (self.private / "jobs.json").write_text(json.dumps({self.ref: {"state": "failed"}}))
        original = self.db.read_bytes()
        report = inspect(self.data)
        self.assertEqual(report["verified_ids"], 1)
        self.assertEqual(report["journal_entries"], 1)
        self.assertEqual(report["with_files"], 1)
        self.assertEqual(report["running"], 1)
        self.assertNotIn(self.ref, str(report))
        self.assertNotIn("synthetic-owner", str(report))
        self.assertEqual(original, self.db.read_bytes())

    def test_wrong_remote_and_scope(self):
        self.job["remote_id"] = str(uuid.uuid4())
        self.save()
        self.assertEqual(inspect(self.data)["unverified"], 1)
        self.job["remote_id"] = self.ref
        self.job["context"]["account"] = "another"
        self.save()
        report = inspect(self.data)
        self.assertEqual(report["unavailable_paths"], 1)
        self.assertEqual(report["with_files"], 0)

    def test_private_review_and_revocation(self):
        self.job.update(cancel_requested=False, created="2026-01-01T00:00:00Z")
        self.save()
        copy = self.out / "image_00001_.png"
        (self.out / "synthetic").rename(copy)
        os.utime(copy, (1775000000, 1775000000))
        dest = self.data / "recovery"
        dest.mkdir()
        visible = {self.job["id"]: ""}
        original = self.db.read_bytes()
        with patch("recover_comfy_outputs.verify") as decode:
            self.assertEqual(recover(self.data, dest, lambda: {}), 0)
            decode.assert_not_called()
            answers = iter([visible, {}])
            with self.assertRaises(ValueError):
                recover(self.data, dest, lambda: next(answers))
            self.assertFalse(list(dest.iterdir()))
            self.assertEqual(recover(self.data, dest, lambda: visible), 1)
            self.assertEqual(next(dest.rglob("*.png")).read_bytes(), copy.read_bytes())
            with self.assertRaises(FileExistsError):
                recover(self.data, dest, lambda: visible)
        self.assertEqual(original, self.db.read_bytes())

    def test_linked_or_unrelated_output_not_adopted(self):
        self.job.update(cancel_requested=False, created="2026-01-01T00:00:00Z")
        self.save()
        dest = self.data / "recovery"
        dest.mkdir()
        visible = {self.job["id"]: ""}
        copy = self.out / "image_00001_.png"
        (self.out / "synthetic").rename(copy)
        os.utime(copy, (1775000000, 1775000000))
        os.link(copy, self.data / "second")
        self.assertEqual(recover(self.data, dest, lambda: visible), 0)
        self.assertFalse(list(dest.iterdir()))

    def test_missing_database_never_created(self):
        with self.assertRaises(sqlite3.Error):
            inspect(self.private)
        self.assertFalse((self.private / "publictools").exists())


if __name__ == "__main__":
    unittest.main()
