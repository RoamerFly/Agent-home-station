"""Exercise native application discovery against a Windows project tool build.

Only the indexed project tool and its embedded runtime are copied. No tool,
interpreter, station client, model or platform service is invoked.
"""
import argparse
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile

from check_portable_release import PYTHON_MARKER, check_components, digest, member, safe_relative

SOURCE = Path(__file__).resolve().parents[1]


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


def stage_project(package, target):
    report = check_components(package / "publictools", require_runtimes=True)
    require(report["ok"], "source tool inventory is invalid")
    rows = [row for row in report["public_tools"] if row["id"] == "project-development"]
    require(len(rows) == 1 and "python" in rows[0], "select a build with project-development")
    source = Path(rows[0]["path"])
    for marker in ("plugin.json", PYTHON_MARKER):
        doc = json.loads((source / marker).read_bytes())
        for name in [Path(marker).name, *doc["files"]]:
            relative = (Path(marker).parent / name).as_posix()
            require(safe_relative(relative), "unsafe component file")
            path = member(source, relative)
            require(path is not None, "missing indexed member")
            (target / relative).parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(path, target / relative)
    return rows[0]


def discover(exe, app, cwd, *args):
    env = {k: os.environ[k] for k in ("SystemRoot", "WINDIR") if k in os.environ}
    env.update(PATH="", TEMP=str(cwd), TMP=str(cwd), USERPROFILE=str(cwd))
    data = subprocess.check_output([exe, "--list-tools", *args], env=env, cwd=cwd,
                                   timeout=60, creationflags=subprocess.CREATE_NO_WINDOW)
    report = json.loads(data)
    require(report["application"] == app, "wrong application identity")
    return report


def verify(package):
    with tempfile.TemporaryDirectory(prefix="workbench-discovery-") as tmp:
        root = Path(tmp)
        cwd = root / "empty"
        cwd.mkdir()
        original = root / "原位置"
        row = stage_project(package, original / "已重命名的项目工具")
        tools = root / "单独移动的工具 目录"
        original.rename(tools)
        built = {}
        for app in ("bilibili", "douyin", "wechat"):
            exe = root / "applications" / app / (app + ".exe")
            exe.parent.mkdir(parents=True)
            subprocess.run(["go", "build", "-trimpath", "-ldflags", "-X main.applicationID=" + app,
                            "-o", exe, "./cmd/application-workbench"], check=True, cwd=SOURCE)
            built[app] = exe
            empty = discover(exe, app, cwd)
            require(empty["tools"] == [] and empty["issues"] == [], "expected empty default catalog")
            report = discover(exe, app, cwd, "--tool-root", tools)
            require(not report["issues"] and len(report["tools"]) == 1, "discovery failed")
            found = report["tools"][0]
            for key in ("id", "descriptor_sha256", "version", "delivery", "permissions"):
                require(found[key] == row[key], "manifest mismatch: " + key)
            require(found["python_version"] == row["python"]["version"], "runtime mismatch")
            require({c["id"] for c in found["capabilities"]} == set(row["capabilities"]), "capabilities mismatch")
        shared = root / "publictools"
        tools.rename(shared)
        exe = built["bilibili"]
        baseline = discover(exe, "bilibili", cwd)
        require(len(baseline["tools"]) == 1 and not baseline["issues"], "sibling discovery failed")
        tool = shared / "已重命名的项目工具"
        duplicate = shared / "duplicate"
        duplicate.mkdir()
        shutil.copyfile(tool / "plugin.json", duplicate / "plugin.json")
        malformed = shared / "broken"
        malformed.mkdir()
        (malformed / "plugin.json").write_bytes(b"{")
        # A separate valid declaration must remain visible despite duplicate
        # IDs elsewhere. This is a PE fixture only, never a real independent tool.
        fixture = shared / "fixture"
        fixture.mkdir()
        doc = json.loads((tool / "plugin.json").read_bytes())
        for name in doc["files"]:
            (fixture / name).parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(tool / name, fixture / name)
        shutil.copyfile(exe, fixture / "fixture.exe")
        doc["files"]["fixture.exe"] = digest(fixture / "fixture.exe")
        doc.update(id="demo", runtime={"transport": "http-adapter", "entrypoint": "runtime/main.py"},
                   standalone={"mode": "cli", "entrypoint": "fixture.exe"}, optional_dependencies=["missing"])
        (fixture / "plugin.json").write_text(json.dumps(doc), "utf-8")
        mixed = discover(exe, "bilibili", cwd)
        require([(t["id"], t["delivery"]) for t in mixed["tools"]] == [("demo", "standalone")],
                "conflict was not isolated")
        codes = {issue["code"] for issue in mixed["issues"]}
        require({"duplicate_id", "invalid_descriptor", "dependency_missing"} <= codes, "lost diagnostics")
        duplicate.rename(root / "removed")
        archive, = (tool / "runtime/python").glob("python3*.zip")
        archive.write_bytes(b"damaged")
        broken = discover(exe, "bilibili", cwd)
        require(any(issue["code"] == "invalid_python_runtime" for issue in broken["issues"]),
                "damaged Python was accepted")
        require([t["id"] for t in broken["tools"]] == ["demo"], "damage affected independent package")
        # Local junction creation does not require Windows symlink privileges.
        # The descriptor and hashes still match after moving this directory.
        moved = root / "outside"
        (fixture / "runtime").rename(moved)
        link = fixture / "runtime"
        subprocess.run(["powershell.exe", "-NoProfile", "-NonInteractive", "-Command",
                        "$ErrorActionPreference='Stop'; New-Item -ItemType Junction "
                        "-Path $env:LINK_PATH -Target $env:LINK_TARGET | Out-Null"],
                       env=dict(os.environ, LINK_PATH=str(link), LINK_TARGET=str(moved)),
                       check=True, creationflags=subprocess.CREATE_NO_WINDOW)
        try:
            linked = discover(exe, "bilibili", cwd)
            require(not linked["tools"] and any(issue["id"] == "demo" and issue["code"] == "invalid_package_files"
                                                for issue in linked["issues"] if "id" in issue),
                    "linked runtime was accepted")
        finally:
            link.rmdir()
        require((moved / "main.py").is_file(), "unexpected target mutation")
        require(not any(cwd.iterdir()) and not (root / "data").exists(), "unexpected private files")
        print("Passed: 3 native applications, moved and sibling catalogs, duplicates, isolated damage, PE fixture, junction")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--package", required=True, type=Path)
    verify(parser.parse_args().package.resolve())
