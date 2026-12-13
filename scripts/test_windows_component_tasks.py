"""Direct and workbench calls against fresh Windows binaries, no station or login."""
import argparse
from concurrent.futures import ThreadPoolExecutor
import hashlib
import json
import os
from pathlib import Path
import subprocess
import tempfile

from check_portable_release import check_component, check_components, digest
from test_windows_workbench_discovery import SOURCE, discover, require


def build(root, target, key):
    folder = root / key
    command = ["powershell.exe", "-NoProfile", "-NonInteractive", "-File",
               SOURCE / "scripts/Build-Desktop.ps1", "-Target", target, "-ComponentId", key,
               "-OutputDirectory", folder]
    result = subprocess.run(command, cwd=SOURCE, capture_output=True, creationflags=subprocess.CREATE_NO_WINDOW,
                            timeout=180)
    require(result.returncode == 0, result.stderr.decode("utf8", "replace"))
    built = json.loads(result.stdout)
    require(not built["station"] and not built["managed_python"], "station dependency leaked")
    report = check_component(folder)
    require(report["ok"], str(report["errors"]))
    row, = report["public_tools"] + report["applications"]
    require(row["id"] == key and row["release_channel"] == "development-preview", "wrong package")
    require(row["standalone"]["sha256"] == built["executable_sha256"], "wrong binary")
    return folder / built["entrypoint"]


def invoke(exe, root, request, *extra, fail=False):
    env = {k: os.environ[k] for k in ("SystemRoot", "WINDIR") if k in os.environ}
    env.update(PATH="", TEMP=str(root), TMP=str(root), USERPROFILE=str(root))
    process = subprocess.run([exe, "--input", root / "输入 样例.bin", "--state", root / "ledger", *extra],
                             input=json.dumps(request).encode(), cwd=root, capture_output=True, env=env,
                             creationflags=subprocess.CREATE_NO_WINDOW, timeout=60)
    if fail:
        require(process.returncode != 0 and not process.stdout, "unapproved or invalid call was accepted")
        return
    require(process.returncode == 0, "call failed: " + process.stderr.decode("utf8", "replace"))
    require(str(root).encode() not in process.stdout and b"plugins.sqlite" not in process.stdout, "path leak")
    return json.loads(process.stdout)


def verify(package=None):
    if package is not None:
        # Older verification commands pass a station sample. Never use it
        # to populate a standalone package or supply its runtime.
        legacy = check_components(package / "publictools", require_runtimes=True)
        require(legacy["ok"] and any(t["id"] == "project-development" and t["delivery"] == "host_adapter"
                                     for t in legacy["public_tools"]), "legacy adapter missing")
    with tempfile.TemporaryDirectory(prefix="component-test-") as tmp:
        root = Path(tmp)
        native = build(root, "Tool", "project-development")
        raw = bytes(range(256)) * 16385
        sample = root / "输入 样例.bin"
        sample.write_bytes(raw)
        start, length, page = 11, 3200007, 2100011
        request = dict(protocol=1, task_id="read-1", caller="local-owner", action="submit",
                       tool="project-development", operation="project.digest", resources=["input"],
                       parameters=dict(offset=start, length=length, page_bytes=page))
        direct = invoke(native, root, request)
        require(direct["state"] == "partial" and not direct["reused"], "missing partial result")
        require(direct["progress"] == dict(unit="bytes", start=start, processed=page, total=length), "wrong range")
        expected = hashlib.sha256(raw[start:start + page]).hexdigest()
        require(direct["artifacts"] == [dict(ref="input", bytes=page, sha256=expected)], "wrong digest")
        repeated = invoke(native, root, request)
        require(repeated == dict(direct, reused=True), "replay did not preserve receipt")
        with ThreadPoolExecutor(max_workers=2) as pool:
            calls = [pool.submit(invoke, native, root, dict(request, task_id="concurrent")) for _ in range(2)]
            results = [call.result() for call in calls]
        require(sum(not row["reused"] for row in results) == 1 and
                all(row["state"] in ("partial", "in_progress_or_unknown") for row in results),
                "concurrent submissions did not share one task")
        changed = invoke(native, root, dict(request, parameters={"offset": 1}))
        require(changed["error_code"] == "task_conflict", "idempotency conflict lost")
        resume = dict(request, task_id="read-2", parameters=direct["continuation"])
        rest = invoke(native, root, resume)
        require(rest["state"] == "completed" and not rest.get("continuation"), "continuation incomplete")
        require(rest["artifacts"][0]["sha256"] == hashlib.sha256(raw[start + page:start + length]).hexdigest(),
                "incorrect continuation digest")
        control = dict(protocol=1, caller="local-owner", tool=request["tool"], action="status", task_id="read-1")
        require(invoke(native, root, control) == repeated, "status lost")
        denied = invoke(native, root, dict(request, task_id="bad", parameters={"path": "not-an-input"}))
        require(denied["error_code"] == "invalid_request", "ambient path accepted")
        pin = digest(native)
        apps = {}
        for key in ("bilibili", "douyin", "wechat"):
            exe = build(root, "Application", key)
            empty = discover(exe, key, root)
            require(empty["tools"] == [] and empty["issues"] == [], "standalone catalog is not empty")
            apps[key] = exe
        tools = root / "publictools"
        tools.mkdir()
        native.parent.rename(tools / "项目开发")
        (root / "applications").mkdir()
        for key, exe in apps.items():
            folder = root / "applications" / key
            exe.parent.rename(folder)
            app = folder / exe.name
            catalog = discover(app, key, root)
            row, = catalog["tools"]
            require(not catalog["issues"] and row["delivery"] == "standalone" and
                    [cap["id"] for cap in row["capabilities"]] == ["project.digest"], "wrong native catalog")
            flags = ("--project-task", "--approved-sha256")
            app_request = dict(request, caller=key)
            invoke(app, root, app_request, *flags, "0" * 64, fail=True)
            invoke(app, root, request, *flags, pin, fail=True)
            other = invoke(app, root, dict(control, caller=key), *flags, pin)
            require(other["error_code"] == "task_not_found", "cross-caller state exposed")
            connected = invoke(app, root, app_request, *flags, pin)
            require(connected == dict(direct, caller=key), "workbench result differs from direct call")
            require(invoke(app, root, app_request, *flags, pin)["reused"], "workbench replay failed")
        combined = check_components(tools, root / "applications", require_runtimes=True)
        require(combined["ok"] and not combined["warnings"], "native component dependency mismatch")
        native = tools / "项目开发" / native.name
        # Reject a tool outside the declared range even when the EXE is still pinned.
        manifest = native.parent / "plugin.json"
        original = manifest.read_bytes()
        manifest.write_text(json.dumps(dict(json.loads(original), version="0.2.0")), encoding="utf8")
        invoke(app, root, app_request, *flags, pin, fail=True)
        manifest.write_bytes(original)
        sample.write_bytes(raw + b"changed")
        stale = invoke(native, root, dict(resume, task_id="stale"))
        require(stale["error_code"] == "resource_changed", "stale continuation accepted")
        print("Passed: independent packages, direct and 3 workbenches, independent receipts, concurrent replay, conflict, pin, partial, resume, stale source")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--package", type=Path, help="optional legacy adapter regression sample")
    verify(parser.parse_args().package)
