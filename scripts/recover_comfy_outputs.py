"""Recover private review copies, never task receipts. Requires the current local owner session."""
import argparse
import hashlib
import http.cookiejar
import json
import os
import re
import sqlite3
import stat
import subprocess
import tempfile
import time
import urllib.request
import uuid
from contextlib import closing
from datetime import datetime
from pathlib import Path

from audit_comfy_jobs import job_output, linked


def visible_jobs():
    base = "http://127.0.0.1:8082"
    client = urllib.request.build_opener(urllib.request.ProxyHandler({}),
                                          urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))

    def call(path, body=None):
        headers = {"Origin": base}
        if body is not None:
            headers.update({"Content-Type": "application/json", "X-CSRF-Token": session["csrf"]})
        req = urllib.request.Request(base + path, None if body is None else json.dumps(body).encode(), headers)
        with client.open(req, timeout=10) as response:
            return json.load(response)

    session = call("/api/session")
    if session.get("authenticated") is not True or not session.get("csrf"):
        raise ValueError("owner session unavailable")
    seen = {}
    for app in ("", "bilibili", "douyin"):
        before = ""
        while True:
            page = call("/api/local/project-tools/comfyui/action", {
                "action": "jobs", "app_id": app, "history_only": True, "request_id": str(uuid.uuid4()),
                "before_job_id": before, "limit": 100,
            })["result"]
            if "job_id" in page or page.get("limit") != 100:
                raise ValueError("history-only endpoint required")
            for row in page["recent_jobs"]:
                key = row["job_id"]
                if key in seen:
                    raise ValueError("ambiguous job scope")
                seen[key] = app
            if not page["has_more"]:
                break
            before = page["next_before_job_id"]
            if not before or before != page["recent_jobs"][-1]["job_id"]:
                raise ValueError("invalid cursor")
    return seen


def candidates(data, key, job):
    location = job_output(data, key, job)
    if not location or job.get("cancel_requested", True) or job["arguments"].get("wechat_scope"):
        return []
    private, folder, ref = location
    if any(linked(p) for p in (data / "tools", private.parent.parent, private.parent,
                               private, folder.parent, folder)) or not folder.is_dir():
        return []
    # An active or explicitly settled journal is never a lost-output recovery.
    journal = private / "jobs.json"
    if linked(journal) or (journal.exists() and (not journal.is_file() or journal.stat().st_size > 4 << 20
                                               or ref in json.loads(journal.read_bytes()))):
        return []
    created = datetime.fromisoformat(job["created"].replace("Z", "+00:00")).timestamp()
    video = bool(job["arguments"].get("video_output"))
    pattern = r"video_[0-9]{5,}_\.mp4" if video else r"image_[0-9]{5,}_\.png"
    files = sorted(folder.iterdir())
    if not files or len(files) > (1 if video else 16):
        return []
    for path in files:
        info = path.lstat()
        if (linked(path) or not stat.S_ISREG(info.st_mode) or info.st_nlink != 1
                or not re.fullmatch(pattern, path.name) or not 0 < info.st_size <= (64 if video else 32) << 20
                or info.st_mtime < created or info.st_mtime > time.time() - 60):
            return []
    return files


def read_stable(path):
    info = path.lstat()
    if not stat.S_ISREG(info.st_mode) or not 0 < info.st_size <= 64 << 20:
        raise ValueError("invalid review source")
    with path.open("rb") as src:
        if not os.path.samestat(info, os.fstat(src.fileno())) or info.st_nlink != 1 or linked(path):
            raise ValueError("source changed")
        body = src.read(info.st_size + 1)
        if len(body) != info.st_size or os.fstat(src.fileno()).st_mtime_ns != info.st_mtime_ns:
            raise ValueError("incomplete source")
    return body


def verify(path, digest):
    if hashlib.sha256(read_stable(path)).hexdigest() != digest:
        raise ValueError("copy mismatch")
    # Force the expected demuxer. Do not follow playlists or network references.
    fmt = "mov" if path.suffix == ".mp4" else "png_pipe"
    result = subprocess.run(["ffmpeg", "-nostdin", "-v", "error", "-xerror", "-protocol_whitelist", "file",
                             "-f", fmt, "-i", str(path), "-map", "0:v:0", "-progress", "pipe:1", "-f", "null", "-"],
                            capture_output=True, timeout=90, check=True)
    if not re.search(rb"(?m)^frame=\s*[1-9]", result.stdout):
        raise ValueError("no decodable frames")


def recover(data, dest, visible=visible_jobs):
    catalog = data / "publictools" / "catalog" / "plugins.sqlite"
    if any(linked(p) for p in (data, catalog.parent.parent, catalog.parent, catalog)):
        raise ValueError("redirected task catalog")
    permitted = visible()
    copies = []
    with closing(sqlite3.connect(catalog.resolve(strict=True).as_uri() + "?mode=ro", uri=True)) as db:
        rows = db.execute("SELECT id,record FROM jobs WHERE plugin='comfyui' AND state='running' ORDER BY id").fetchall()
        for key, raw in rows:
            if key not in permitted:
                continue
            job = json.loads(raw)
            paths = candidates(data, key, job)
            if not paths:
                continue
            with tempfile.TemporaryDirectory(dir=dest) as stage:
                manifest = []
                for source in paths:
                    body = read_stable(source)
                    digest = hashlib.sha256(body).hexdigest()
                    path = Path(stage) / source.name
                    with path.open("xb") as output:
                        output.write(body)
                    verify(path, digest)
                    manifest.append(dict(name=path.name, sha256=digest, size=len(body)))
                current = db.execute("SELECT record FROM jobs WHERE id=? AND state='running'", (key,)).fetchone()
                if (current != (raw,) or visible().get(key) != permitted[key]
                        or candidates(data, key, job) != paths
                        or any(hashlib.sha256(read_stable(p)).hexdigest() != m["sha256"]
                               for p, m in zip(paths, manifest))):
                    raise ValueError("task or output changed")
                label = "review-" + hashlib.sha256(key.encode()).hexdigest()[:16]
                target = dest / label
                if target.exists() or linked(target):
                    raise FileExistsError("review copy exists")
                (Path(stage) / "inventory.json").write_text(json.dumps({
                    "status": "unconfirmed", "files": manifest}, indent=2), encoding="utf8")
                Path(stage).rename(target)
                copies.extend(manifest)
    return len(copies)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("data", type=Path)
    args = parser.parse_args()
    destination = Path(tempfile.mkdtemp(prefix="AgentHome-review-", dir=os.environ["LOCALAPPDATA"]))
    print("Private review directory:", destination, flush=True)
    print("Verified copies:", recover(args.data, destination))
