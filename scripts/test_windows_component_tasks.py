"""Direct and workbench calls against fresh Windows binaries, no station or login."""
import argparse
from concurrent.futures import ThreadPoolExecutor
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile

from check_portable_release import digest
from test_windows_workbench_discovery import SOURCE, require, stage_project


def build(target, command, *extra):
    subprocess.run(["go", "build", "-trimpath", *extra, "-o", target, "./cmd/" + command], cwd=SOURCE, check=True)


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


def verify(package):
    with tempfile.TemporaryDirectory(prefix="component-test-") as tmp:
        root = Path(tmp)
        native = root / "Tool.exe"
        build(native, "project-tool")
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
        # A synthetic combined descriptor keeps the legacy adapter intact.
        # The native operation itself needs only Tool.exe (already exercised above).
        folder = root / "publictools" / "项目开发"
        stage_project(package, folder)
        tool = folder / "Tool.exe"
        shutil.copyfile(native, tool)
        pin = digest(tool)
        desc = folder / "plugin.json"
        doc = json.loads(desc.read_bytes())
        doc["standalone"] = {"mode": "cli", "entrypoint": tool.name}
        doc["files"][tool.name] = pin
        desc.write_text(json.dumps(doc), encoding="utf8")
        app = root / "Bilibili.exe"
        build(app, "application-workbench", "-ldflags", "-X main.applicationID=bilibili")
        flags = ("--project-task", "--approved-sha256")
        app_request = dict(request, caller="bilibili")
        invoke(app, root, app_request, *flags, "0" * 64, fail=True)
        invoke(app, root, request, *flags, pin, fail=True)
        other = invoke(app, root, dict(control, caller="bilibili"), *flags, pin)
        require(other["error_code"] == "task_not_found", "cross-caller state exposed")
        connected = invoke(app, root, app_request, *flags, pin)
        require(connected == dict(direct, caller="bilibili"), "workbench result differs from direct call")
        require(invoke(app, root, app_request, *flags, pin)["reused"], "workbench replay failed")
        sample.write_bytes(raw + b"changed")
        stale = invoke(native, root, dict(resume, task_id="stale"))
        require(stale["error_code"] == "resource_changed", "stale continuation accepted")
        print("Passed: direct and Bilibili workbench, independent receipts, concurrent replay, conflict, pin, partial, resume, stale source")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--package", required=True, type=Path)
    verify(parser.parse_args().package.resolve())
