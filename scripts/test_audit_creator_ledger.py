import json
import sqlite3
import tempfile
import unittest
from contextlib import closing
from pathlib import Path

from audit_creator_ledger import inspect


class LedgerAudit(unittest.TestCase):
    def test_missing_is_not_created(self):
        with tempfile.TemporaryDirectory() as root:
            path = Path(root, "missing.sqlite")
            with self.assertRaises(sqlite3.Error):
                inspect(path)
            self.assertFalse(path.exists())

    def test_no_mutation_or_disclosure(self):
        with tempfile.TemporaryDirectory() as root:
            path = Path(root, "ledger #1.sqlite")
            with closing(sqlite3.connect(path)) as db:
                db.executescript("""
                    CREATE TABLE round(id,scope,work);
                    CREATE TABLE event(scope,work,id,round,reply_state,like_state,draft);
                    INSERT INTO round VALUES('r','owner','video');
                    INSERT INTO event VALUES('owner','video','1','r','review','uncertain','private');
                """)
                before = path.read_bytes()
                result = inspect(path)
                self.assertTrue(result["integrity_ok"])
                self.assertEqual(result["needs_reconciliation"]["like_state"], 1)
                self.assertNotIn("private", json.dumps(result))
                self.assertEqual(path.read_bytes(), before)
                db.executescript("""
                    INSERT INTO event VALUES('other','video','2','r','review','off',' ');
                    INSERT INTO event VALUES('owner','video','3','','off','off','');
                """)
                result = inspect(path)
                self.assertFalse(result["integrity_ok"])
                self.assertEqual(set(result["errors"].values()), {1})


if __name__ == "__main__":
    unittest.main()
