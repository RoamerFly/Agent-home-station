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


def verify_offline_comments(exe, key, root):
    sample = root / "评论 快照.json"
    sample.write_text(json.dumps({
        "version": 1, "application": "bilibili", "bvid": "BV1GJ411x7h7", "synced_at": 123,
        "comments_closed": False, "comments": [
            {"id": "1", "likes": 5, "time": 1, "message": "热门"},
            {"id": "2", "likes": 1, "time": 2, "message": "最新"},
            {"id": "3", "root": "1", "parent": "1", "message": "回复"},
        ],
    }, ensure_ascii=False), encoding="utf8")
    env = dict(SystemRoot=os.environ["SystemRoot"], PATH="", TEMP=str(root), USERPROFILE=str(root))

    def call(*flags, fail=False):
        result = subprocess.run([exe, "--comments", "--input", sample, *flags],
                                cwd=root, env=env, capture_output=True, timeout=30,
                                creationflags=subprocess.CREATE_NO_WINDOW)
        if fail:
            require(result.returncode != 0 and not result.stdout, "invalid offline action accepted")
            return
        require(result.returncode == 0, result.stderr.decode("utf8", "replace"))
        return json.loads(result.stdout)

    if key != "bilibili":
        call(fail=True)
        return
    hot = call("--sort", "hot", "--page-size", "1")
    require(hot["replies"][0]["rpid_str"] == "1" and hot["page"]["next_page"] == 2, "offline sort")
    require(call("--page-size", "500")["replies"][0]["rpid_str"] == "2", "offline time order")
    require(call("--root", "1")["replies"][0]["content"]["message"] == "回复", "offline thread")
    for flags in [("--list-tools",), ("--page", "0"), ("--sort", "other"), ("--project-task",)]:
        call(*flags, fail=True)
    sample.write_text("{}", encoding="utf8")
    call(fail=True)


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
            for index in range(8):
                concurrent = dict(request, task_id=f"concurrent-{index}")
                calls = [pool.submit(invoke, native, root, concurrent) for _ in range(2)]
                results = [call.result() for call in calls]
                require(sum(not row["reused"] for row in results) == 1 and
                        all(row["state"] in ("partial", "in_progress_or_unknown") for row in results),
                        f"concurrent submissions did not share one task at {index}")
        changed = invoke(native, root, dict(request, parameters={"offset": 1}))
        require(changed["error_code"] == "task_conflict", "idempotency conflict lost")
        resume = dict(request, task_id="read-2", parameters=direct["continuation"])
        rest = invoke(native, root, resume)
        require(rest["state"] == "completed" and not rest.get("continuation"), "continuation incomplete")
        require(rest["artifacts"][0]["sha256"] == hashlib.sha256(raw[start + page:start + length]).hexdigest(),
                "incorrect continuation digest")
        control = dict(protocol=1, caller="local-owner", tool=request["tool"], action="status", task_id="read-1")
        require(invoke(native, root, control) == repeated, "status lost")
        # A different build still understands the format. It must not obtain
        # old receipts or cancel work created under the original executable.
        other_build = root / "另一个版本.exe"
        subprocess.run(["go", "build", "-ldflags=-buildid=component-test-alt",
                        "-o", other_build, "./cmd/project-tool"], cwd=SOURCE, check=True,
                       creationflags=subprocess.CREATE_NO_WINDOW, timeout=180)
        require(digest(other_build) != digest(native), "second build has the same digest")
        require(invoke(other_build, root, dict(request, task_id="other-build"))["state"] == "partial",
                "second build did not work on its own request")
        for action in ("status", "cancel"):
            denied = invoke(other_build, root, dict(control, action=action))
            require(denied["state"] == "rejected" and denied["error_code"] == "resource_changed" and
                    not any(k in denied for k in ("artifacts", "effective_parameters", "continuation")) and
                    not denied["progress"]["processed"], "different build obtained old receipt")
        require(invoke(native, root, control) == repeated, "other build changed original receipt")
        denied = invoke(native, root, dict(request, task_id="bad", parameters={"path": "not-an-input"}))
        require(denied["error_code"] == "invalid_request", "ambient path accepted")
        pin = digest(native)
        apps = {}
        for key in ("bilibili", "douyin", "wechat"):
            exe = build(root, "Application", key)
            empty = discover(exe, key, root)
            require(empty["tools"] == [] and empty["issues"] == [], "standalone catalog is not empty")
            verify_offline_comments(exe, key, root)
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
            for action in ("status", "cancel"):
                checked = invoke(app, root, dict(control, caller=key, action=action), *flags, pin)
                require(checked == dict(connected, reused=True), "terminal receipt changed on control")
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
        print("Passed: independent packages, direct and 3 workbenches, Bilibili-only offline comments, independent receipts, version-bound controls, concurrent replay, conflict, pin, partial, resume, stale source")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--package", type=Path, help="optional legacy adapter regression sample")
    verify(parser.parse_args().package)
