"""Read-only inventory of running station ComfyUI jobs. Never opens media or starts a service."""
import argparse
import hashlib
import json
import re
import sqlite3
import stat
import uuid
from contextlib import closing
from pathlib import Path


def linked(path):
    try:
        info = path.lstat()
    except FileNotFoundError:
        return False
    return stat.S_ISLNK(info.st_mode) or bool(
        getattr(info, "st_file_attributes", 0) & stat.FILE_ATTRIBUTE_REPARSE_POINT
    )


def job_output(data, key, job):
    args = job["arguments"]
    fish = job["context"]["account"]
    # Same UUID v5 namespace and scope as NewJobRef and localComfyFishHash.
    ref = str(uuid.uuid5(uuid.NAMESPACE_OID, "Agent-home-station:comfyui:" + key))
    if not (re.fullmatch("[a-f0-9]{64}", key) and job["id"] == key
            and job["plugin"] == "comfyui" and job["tool"] == "comfyui.run"
            and job["state"] == "running" and job.get("remote_id") == ref
            and re.fullmatch("[a-f0-9]{64}", args.get("binding", ""))
            and re.fullmatch("[a-zA-Z0-9:_-]{1,96}", args.get("save_node", ""))
            and isinstance(fish, str) and fish.strip()):
        return None
    scope = hashlib.sha256(("station-comfyui:" + fish).encode()).hexdigest()
    private = data / "tools" / "comfyui" / "private" / scope
    return private, private / "output" / ("station-" + ref), ref


def inspect(data: Path) -> dict:
    if linked(data):
        raise ValueError("redirected data directory")
    data = data.resolve(strict=True)
    catalog = data / "publictools" / "catalog" / "plugins.sqlite"
    if any(linked(p) for p in (catalog.parent.parent, catalog.parent, catalog)):
        raise ValueError("redirected catalog")
    result = dict(running=0, verified_ids=0, unverified=0, journal_entries=0,
                  output_directories=0, with_files=0, unavailable_paths=0)
    journals = {}
    with closing(sqlite3.connect(catalog.as_uri() + "?mode=ro", uri=True)) as db:
        db.execute("PRAGMA query_only=ON")
        for key, raw in db.execute("SELECT id,record FROM jobs WHERE plugin='comfyui' AND state='running'"):
            result["running"] += 1
            job = json.loads(raw)
            location = job_output(data, key, job)
            if location is None:
                result["unverified"] += 1
                continue
            result["verified_ids"] += 1
            private, out, ref = location
            journal = private / "jobs.json"
            paths = (data / "tools", private.parent.parent, private.parent, private,
                     journal, out.parent, out)
            if any(linked(p) for p in paths) or not private.is_dir():
                result["unavailable_paths"] += 1
                continue
            if private not in journals:
                if journal.exists() and (not journal.is_file() or journal.stat().st_size > 4 << 20):
                    raise ValueError("invalid journal")
                entries = json.loads(journal.read_bytes()) if journal.exists() else {}
                if not isinstance(entries, dict):
                    raise ValueError("invalid journal")
                journals[private] = entries
            if ref in journals[private]:
                result["journal_entries"] += 1
            if out.is_dir():
                result["output_directories"] += 1
                if any(not linked(f) and f.is_file() and f.stat().st_size for f in out.iterdir()):
                    result["with_files"] += 1
    return result


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("data", type=Path)
    try:
        report = inspect(parser.parse_args().data)
    except (OSError, sqlite3.Error, ValueError, TypeError, KeyError, AttributeError) as exc:
        print(json.dumps({"failure": type(exc).__name__}))
        return 2
    print(json.dumps(report, indent=2))
    return 3 if report["running"] else 0


if __name__ == "__main__":
    raise SystemExit(main())
