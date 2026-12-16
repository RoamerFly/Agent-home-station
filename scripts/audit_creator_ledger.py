"""Inspect creator ledger relationships offline. Never emit account or message data."""
import argparse
import json
import sqlite3
from contextlib import closing
from pathlib import Path


def inspect(path: Path) -> dict:
    with closing(sqlite3.connect(path.resolve().as_uri() + "?mode=ro", uri=True)) as db:
        db.execute("PRAGMA query_only=ON")
        db.execute("BEGIN")

        def count(query):
            return db.execute(query).fetchone()[0]

        if db.execute("PRAGMA quick_check").fetchall() != [("ok",)]:
            raise ValueError("integrity check failed")
        checks = {
            "missing_round": """SELECT count(*) FROM event e
                LEFT JOIN round r ON r.id=e.round WHERE r.id IS NULL""",
            "wrong_scope_or_work": """SELECT count(*) FROM event e
                JOIN round r ON r.id=e.round WHERE e.scope<>r.scope OR e.work<>r.work""",
            "missing_identity": """SELECT count(*) FROM event
                WHERE trim(scope)='' OR trim(work)='' OR trim(id)='' OR trim(round)=''""",
            "empty_review": """SELECT count(*) FROM event
                WHERE reply_state='review' AND trim(draft, char(9)||char(10)||char(13)||' ')=''""",
        }
        errors = {k: count(q) for k, q in checks.items()}
        counts = {
            "scopes": count("SELECT count(DISTINCT scope) FROM event"),
            "rounds": count("SELECT count(*) FROM round"),
            "comments": count("SELECT count(*) FROM event"),
            "drafts": count("SELECT count(*) FROM event WHERE reply_state='review'"),
            "accepted_replies": count("SELECT count(*) FROM event WHERE reply_state='accepted'"),
        }
        pending = {}
        for field in ("like_state", "reply_state"):
            pending[field] = count(
                f"SELECT count(*) FROM event WHERE {field} IN ('uncertain','submitting','sending','unknown')"
            )
        return {"integrity_ok": not any(errors.values()), "errors": errors,
                "counts": counts, "needs_reconciliation": pending}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("ledger", type=Path)
    try:
        report = inspect(parser.parse_args().ledger)
    except (OSError, sqlite3.Error, ValueError) as exc:
        print(json.dumps({"integrity_ok": False, "failure": type(exc).__name__}))
        return 2
    print(json.dumps(report, indent=2))
    if not report["integrity_ok"]:
        return 1
    return 3 if any(report["needs_reconciliation"].values()) else 0


if __name__ == "__main__":
    raise SystemExit(main())
