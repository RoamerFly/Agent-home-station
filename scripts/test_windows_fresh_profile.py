"""Run in a disposable Windows user profile. Use only trusted offline preview sets."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import secrets
import shutil
import subprocess
import tempfile
import time
import traceback
import zipfile

from test_windows_base_station import serve


def require(ok, detail):
    if not ok:
        raise RuntimeError(detail)


def digest(path):
    with path.open("rb") as stream:
        return hashlib.file_digest(stream, "sha256").hexdigest()


def catalog(source):
    sums = {}
    for line in (source / "SHA256SUMS.txt").read_text("utf-8-sig").splitlines():
        sha, name = line.split("  ", 1)
        require(Path(name).name == name and name not in sums, "invalid checksum entry")
        require(digest(source / name) == sha, name)
        sums[name] = sha
    meta = json.loads((source / "组件兼容性.json").read_bytes())
    rows = {item["id"]: item for item in meta["components"]}
    require(len(rows) == len(meta["components"]) == 17, "incomplete set")
    require(set(sums) == {"安装组件.exe", "组件兼容性.json", "安装说明.md"} |
            {item["archive"] for item in rows.values()}, "unexpected downloads")
    for item in rows.values():
        require(sums[item["archive"]] == item["sha256"], item["id"])
        require((source / item["archive"]).stat().st_size == item["bytes"], item["id"])
    return meta["source_revision"], rows


def check(folder, row):
    for name, item in row["members"].items():
        require(digest(folder / name) == item["sha256"], name)


def assistant(source, root, key, *flags):
    proc = subprocess.run([source / "安装组件.exe", "--to", root, "--pick", key, *flags],
                          cwd=source, capture_output=True, stdin=subprocess.DEVNULL,
                          creationflags=subprocess.CREATE_NO_WINDOW, timeout=120)
    output = (proc.stdout + proc.stderr).decode("utf8", "replace")
    require(proc.returncode == 0, f"{key} {flags} {proc.returncode} {output[-420:]}")
    return output


def station(old, new, data):
    password = secrets.token_hex(20)
    for step, folder in enumerate([old, new, old]):
        with serve(folder, data, password) as api:
            home = api("/api/local/home")
            require(not api("/api/local/model")["key_configured"], "unexpected model")
            apps = api("/api/local/apps/catalog")["applications"]
            tools = api("/api/local/project-tools")["tools"]
            require(not any(a["source_available"] for a in apps), "unexpected app")
            require(not any(t["installed"] or t["enabled"] for t in tools), "unexpected tool")
            if not step:
                require(not home["initialized"], "existing identity")
                first = api("/api/local/home", {"action": "initialize"})
                journal = (Path(first["directory"]) / "diary" / "upgrade-test.md").resolve()
                require(journal.is_relative_to(data.resolve()), "home outside test")
                journal.write_text("old", encoding="utf8")
            else:
                for key in ("fish_id", "owner_id", "directory", "home_access"):
                    require(first[key] and home[key] == first[key], key)
                require(journal.read_text("utf8") == ("old" if step == 1 else "new"), "lost data")
                if step == 1:
                    journal.write_text("new", encoding="utf8")


def exercise(tmp, previous, current, a, b):
    key = b["id"]
    root = tmp / "助手 安装"
    manual = tmp / "手动 解压"
    for source, row, name in [(previous, a, "old"), (current, b, "new")]:
        dest = tmp / name
        dest.mkdir()
        for file in ["安装组件.exe", "组件兼容性.json", row["archive"]]:
            shutil.copyfile(source / file, dest / file)
    old, new = tmp / "old", tmp / "new"
    with zipfile.ZipFile(new / b["archive"]) as archive:
        archive.extractall(manual)
    folder = manual / Path(b["folder"]).name
    check(folder, b)
    assistant(old, root, key)
    if b["kind"] == "station":
        check(root, a)
        assistant(new, tmp / "新版", key)
        check(tmp / "新版", b)
        station(root, folder, tmp / "测试数据")
        return "old/new/old session and journal"
    target = root / b["folder"]
    check(target, a)
    moved = tmp / "组合" / b["folder"]
    moved.parent.mkdir(parents=True)
    try:
        folder.rename(moved)
    except PermissionError as exc:
        # Explorer or a scanner may still hold the newly extracted directory.
        print("MOVE BUSY", key, str(exc), flush=True)
        time.sleep(1)
        folder.rename(moved)
    probe = assistant(new, tmp / "组合", key, "--action", "health")
    require("离线自检通过" in probe, probe[-240:])
    assistant(old, root, key, "--action", "health")
    receipt = root / "data" / "receipt.txt"
    receipt.parent.mkdir(exist_ok=True)
    receipt.write_bytes(b"before")
    assistant(new, root, key, "--action", "update", "--verify-start")
    check(target, b)
    require(receipt.read_bytes() == b"before", "lost previous receipt")
    receipt.write_bytes(b"after")
    assistant(new, root, key, "--action", "rollback")
    check(target, a)
    require(receipt.read_bytes() == b"after", "lost new receipt")
    assistant(old, root, key, "--action", "health")
    return probe.strip().splitlines()[-1]


def one(previous, current, old, new):
    scratch = tempfile.TemporaryDirectory(prefix="ahs-")
    try:
        result = exercise(Path(scratch.name), previous, current, old, new)
        print("CHECKED", new["id"], flush=True)
        return result
    finally:
        # Windows can briefly retain handles to just-exited executables.
        # Never retry installation, state transitions or health checks here.
        for attempt in range(5):
            try:
                scratch.cleanup()
                break
            except PermissionError as exc:
                if attempt == 4:
                    raise
                print("CLEANUP BUSY", new["id"], str(exc), flush=True)
                time.sleep(0.5 * (attempt + 1))


def verify(previous, current, pick=None):
    before, old = catalog(previous)
    after, new = catalog(current)
    require(before != after and old.keys() == new.keys(), "incorrect pair")
    print("START", before[:8], after[:8], flush=True)
    failures = []
    selected = set(pick or new)
    require(selected <= new.keys(), "unknown component")
    for key, row in new.items():
        if key not in selected:
            continue
        try:
            result = one(previous, current, old[key], row)
            print("PASS", key, result, flush=True)
        except Exception as exc:
            failures.append(key)
            print("FAIL", key, str(exc), flush=True)
            traceback.print_exc()
    require(not failures, failures)
    print("PASS selected", len(selected), flush=True)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    for name in ["previous", "current"]:
        parser.add_argument("--" + name, required=True, type=Path)
    parser.add_argument("--pick", action="append", help="repeat for targeted retests")
    args = parser.parse_args()
    os.environ["AGENT_STATION_URL"] = "disabled"
    verify(args.previous.resolve(strict=True), args.current.resolve(strict=True), args.pick)
