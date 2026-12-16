"""Direct and workbench calls against fresh Windows binaries, no station or login."""
import argparse
import base64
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
    require(not built["station"] and built["managed_python"] == (target == "Tool"), "station dependency leaked")
    report = check_component(folder)
    require(report["ok"], str(report["errors"]))
    row, = report["public_tools"] + report["applications"]
    require(row["id"] == key and row["release_channel"] == "development-preview", "wrong package")
    require(row["standalone"]["sha256"] == built["executable_sha256"], "wrong binary")
    return folder / built["entrypoint"]


def invoke(exe, root, request, *extra, fail=False, workspace=False):
    env = {k: os.environ[k] for k in ("SystemRoot", "WINDIR") if k in os.environ}
    env.update(PATH="", TEMP=str(root), TMP=str(root), USERPROFILE=str(root))
    selected = [] if workspace or request["action"] == "query" else ["--input", root / "输入 样例.bin"]
    process = subprocess.run([exe, *selected, "--state", root / "ledger", *extra],
                             input=json.dumps(request).encode(), cwd=root, capture_output=True, env=env,
                             creationflags=subprocess.CREATE_NO_WINDOW, timeout=60)
    if fail:
        require(process.returncode != 0 and not process.stdout, "unapproved or invalid call was accepted")
        return
    require(process.returncode == 0, "call failed: " + process.stderr.decode("utf8", "replace"))
    require(str(root).encode() not in process.stdout and b"plugins.sqlite" not in process.stdout, "path leak")
    return json.loads(process.stdout)


def grant(native, root, *args, fail=False):
    result = subprocess.run([native, "--state", root / "ledger", *args], cwd=root, capture_output=True,
                            creationflags=subprocess.CREATE_NO_WINDOW, timeout=30, stdin=subprocess.DEVNULL)
    if fail:
        require(result.returncode != 0 and not result.stdout, "invalid grant accepted")
        return
    require(result.returncode == 0 and json.loads(result.stdout)["saved"], "grant edit failed")


def verify_workspace(native, root, apps, pin):
    project = root / "中文 项目"
    project.mkdir()
    private = root / "ledger"
    data = bytes(range(256)) * 1025
    (project / "图.bin").write_bytes(data)
    (project / "说明.txt").write_text("仅在当前会话读取", encoding="utf8")
    (project / ".env").write_text("synthetic-private", encoding="utf8")
    grant(native, root, "--grant", "overlap", "--directory", private, "--allow", "read", fail=True)
    grant(native, root, "--grant", "work", "--directory", project, "--allow", "list,read,search")
    status = dict(protocol=1, task_id="q1", caller="local-owner", action="query",
                  operation="server_status", tool="project-development", parameters={})
    listing = dict(status, operation="server_list", resources=["work"], parameters={"limit": 1})
    read = dict(listing, operation="server_read", parameters={"path": "图.bin", "page_bytes": 150001})
    require(invoke(native, root, status)["result"]["directories"][0]["id"] == "work", "grant lost")
    first = invoke(native, root, listing)
    second = invoke(native, root, dict(listing, parameters=first["continuation"]))
    require(first["state"] == "partial" and second["state"] == "completed" and
            [p["result"]["entries"][0]["name"] for p in (first, second)] == ["图.bin", "说明.txt"],
            "directory page or private filter mismatch")
    first = invoke(native, root, read)
    second = invoke(native, root, dict(read, parameters=first["continuation"]))
    require(b"".join(base64.b64decode(p["result"]["content"]) for p in (first, second)) == data,
            "binary continuation changed content")
    for bad in ({"path": "../ledger/project-grants.json"}, {"path": ".env"}, {"path": str(project / "图.bin")},
                {"path": "图.bin", "allow": "read"}):
        rejected = invoke(native, root, dict(read, parameters=bad))
        require(rejected["state"] == "rejected" and "result" not in rejected, "ambient read succeeded")
    search = dict(listing, operation="server_search", parameters={"content": "当前", "path": "说明.txt",
                                                                 "page_bytes": 8})
    first = invoke(native, root, search)
    second = invoke(native, root, dict(search, parameters=first["continuation"]))
    require(first["state"] == "partial" and first["result"]["matches"] == [] and
            second["result"]["matches"][0]["offset"] == 6, "Chinese match crossing direct pages")
    hidden = invoke(native, root, dict(search, parameters={"content": "synthetic-private"}))
    require(hidden["state"] == "completed" and hidden["result"]["total_matches"] == 0, "private search hit")
    for key, exe in apps.items():
        app = root / "applications" / key / exe.name
        options = ("--project-task", "--approved-sha256", pin, "--session", "demo")
        scope = ("--caller", key, "--session", "demo")
        app_read = dict(read, caller=key, parameters={"path": "说明.txt"})
        require(invoke(app, root, dict(status, caller=key), *options)["result"]["total"] == 0,
                "app inherited owner grants")
        grant(native, root, "--grant", "work", *scope, "--allow", "list")
        require(invoke(app, root, dict(listing, caller=key), *options)["state"] == "partial", "list failed")
        require(invoke(app, root, app_read, *options)["error_code"] == "access_denied", "list implied read")
        grant(native, root, "--grant", "work", *scope, "--allow", "list,read")
        invoke(app, root, app_read, "--project-task", "--session", "demo", "--approved-sha256", "0"*64, fail=True)
        require(invoke(app, root, app_read, *options)["result"]["content"] == "仅在当前会话读取",
                "authorized app could not read text")
        require(invoke(app, root, app_read, *options[:-1], "other")["state"] == "rejected", "session leak")
        app_search = dict(search, caller=key)
        require(invoke(app, root, app_search, *options)["error_code"] == "access_denied", "read implied search")
        grant(native, root, "--grant", "work", *scope, "--allow", "search")
        names = dict(app_search, parameters={"mode": "name", "content": "说明"})
        require(invoke(app, root, names, *options)["result"]["matches"] == [{"path": "说明.txt"}], "name match")
        require(invoke(app, root, app_search, *options)["error_code"] == "access_denied", "search implied read")
        grant(native, root, "--grant", "work", *scope, "--allow", "read,search")
        part = invoke(app, root, app_search, *options)
        continuation = dict(app_search, parameters=part["continuation"])
        rest = invoke(app, root, continuation, *options)
        hit, = rest["result"]["matches"]
        params = {field: hit[field] for field in ("path", "offset", "length", "resource_version")}
        require(invoke(app, root, dict(app_read, parameters=params), *options)["result"]["content"] == "当前",
                "search and read versions disagree")
        require(invoke(app, root, continuation, *options[:-1], "other")["state"] == "rejected", "cursor shared")
        grant(native, root, "--revoke", "work", *scope)
        require(invoke(app, root, continuation, *options)["state"] == "rejected", "revoked search returned data")
        require(invoke(app, root, app_read, *options)["state"] == "rejected", "revoked read returned data")
    grant(native, root, "--revoke", "work")
    require(invoke(native, root, read)["state"] == "rejected", "removed root still readable")
    require(not any("仅在当前会话读取".encode() in f.read_bytes() for f in private.rglob("*") if f.is_file()),
            "transient file content persisted")


def verify_uploads(call, change, project, dirname):
    raw = bytes(range(256)) * 9001
    relative = dirname + "/跨进程.bin"
    file = project / relative
    sha = hashlib.sha256(raw).hexdigest()
    initial = dict(path=relative, upload=dict(id="upload", total_bytes=len(raw), sha256=sha, offset=0))

    def request(task, args, data, operation="server_write"):
        payload = dict(args, content=base64.b64encode(data).decode("ascii"), encoding="base64")
        return dict(change, task_id=task, operation=operation, parameters=payload)

    split, stop = 224055, 1458073
    first = request("upload1", initial, raw[:split])
    part = call(first)
    require(part["state"] == "partial" and part["progress"]["processed"] == split and not file.exists(),
            "published early or incorrect progress")
    require(call(first) == dict(part, reused=True), "first segment was executed again")
    probe = dict(initial, upload=dict(initial["upload"], probe=True))
    pos = call(request("probe", probe, b""))
    require(pos["continuation"] == part["continuation"], "lost checkpoint on restart")
    second = request("upload2", pos["continuation"], raw[split:stop])
    middle = call(second)
    require(middle["state"] == "partial" and middle["continuation"]["upload"]["offset"] == stop and
            middle["continuation"]["upload"]["prefix_sha256"] == hashlib.sha256(raw[:stop]).hexdigest()
            and not file.exists(), "prefix digest mismatch")
    require(call(dict(second, task_id="old"))["error_code"] == "resource_changed", "stale chunk accepted")
    final = request("upload3", middle["continuation"], raw[stop:])
    result = call(final)
    require(result["state"] == "completed" and result["artifacts"] == [
        dict(ref="output", bytes=len(raw), sha256=sha)] and file.read_bytes() == raw, "resumed binary changed")
    require(call(final) == dict(result, reused=True), "duplicate publication")

    replacement = "跨越字符边界".encode()
    edit = dict(path=relative, expected_sha256=sha, offset=3, length=6, upload=dict(
        id="replace", total_bytes=len(replacement), sha256=hashlib.sha256(replacement).hexdigest()))
    head = call(request("edit1", edit, replacement[:1], "server_edit"))
    require(head["state"] == "partial" and file.read_bytes() == raw, "changed original prematurely")
    done = call(request("edit2", head["continuation"], replacement[1:], "server_edit"))
    require(done["state"] == "completed" and file.read_bytes() == raw[:3] + replacement + raw[9:],
            "split replacement damaged original")
    abandoned = dict(initial, path=dirname + "/放弃.bin", upload=dict(initial["upload"], id="abandon"))
    partial = call(request("staging", abandoned, raw[:split]))["continuation"]
    abort = dict(partial, upload=dict(partial["upload"], abort=True))
    require(call(request("abort", abort, b""))["state"] == "cancelled", "abort failed")
    require(call(request("after-abort", partial, raw[split:stop]))["error_code"] == "upload_closed" and
            not (project / abandoned["path"]).exists(), "reused abandoned transfer")


def verify_directory_changes(call, change, project, dirname):
    path = dirname + "/目录树"
    folder = project / path
    (folder / "sub" / "空目录").mkdir(parents=True)
    file = folder / "sub" / "原件.bin"
    file.write_bytes(bytes(range(256)) * 1025)
    preview = dict(change, task_id="tree-query", action="query", operation="server_delete_preview",
                   parameters=dict(path=path))
    require(call(preview)["error_code"] == "directory_not_empty", "implicitly recursive delete")
    preview["parameters"].update(recursive=True, limit=2)
    page = call(preview)
    require(page["state"] == "partial", "missing tree cursor")
    next_page = call(dict(preview, parameters=page["continuation"]))
    manifest = page["result"]["manifest"] + next_page["result"]["manifest"]
    require(len(manifest) == 4 and next_page["state"] == "completed" and
            next_page["result"]["expected_sha256"] == page["result"]["expected_sha256"], "mixed manifest")
    args = {key: page["result"][key] for key in ("path", "directory", "expected_sha256")}
    delete = dict(change, task_id="tree-delete", operation="server_delete", parameters=args)
    (folder / ".env").write_bytes(b"synthetic")
    require(call(preview)["error_code"] == "directory_blocked" and
            call(dict(delete, task_id="tree-private"))["error_code"] == "directory_blocked" and file.exists(),
            "private entry was skipped")
    (folder / ".env").rename(folder.parent / "preserved.txt")
    original = digest(file)
    deleted = call(delete)
    require(deleted["state"] == "completed" and deleted["manifest"] == manifest and not folder.exists() and
            deleted["progress"]["processed"] == 4, "wrong deleted tree")
    restore = dict(change, task_id="tree-restore", operation="server_restore", parameters=dict(
        args, restore_id=deleted["effective_parameters"]["restore_id"]))
    folder.mkdir()
    require(call(dict(restore, task_id="tree-conflict"))["error_code"] == "already_exists" and
            call(delete) == dict(deleted, reused=True) and folder.exists(), "tree collision")
    folder.rename(folder.with_name("replacement"))
    restored = call(restore)
    require(restored["state"] == "completed" and restored["manifest"] == manifest and
            digest(file) == original and (folder / "sub" / "空目录").is_dir(), "incomplete restored tree")


def verify_permanent(call, change, project, dirname):
    for kind in ("file", "tree"):
        path = dirname + "/永久删除-" + kind
        target = project / path
        if kind == "tree":
            (target / "empty").mkdir(parents=True)
            (target / "file.bin").write_bytes(b"synthetic")
        else:
            target.write_bytes(b"synthetic")
        preview = dict(change, task_id="preview-" + kind, action="query", operation="server_delete_preview",
                       parameters=dict(path=path, permanent=True, file=kind == "file", recursive=kind == "tree"))
        result = call(preview)["result"]
        params = {k: result[k] for k in ("path", "expected_sha256", "directory", "permanent", "confirmation")
                  if k in result}
        remove = dict(change, task_id="purge-" + kind, operation="server_delete", parameters=params)
        bad = dict(remove, task_id="bad-confirm-" + kind, parameters=dict(params, confirmation="0" * 64))
        require(call(bad)["error_code"] == "resource_changed" and target.exists(), "forged confirmation")
        deleted = call(remove)
        require(deleted["state"] == "completed" and deleted["manifest"] == result["manifest"][::-1]
                and not target.exists() and "restore_id" not in deleted["effective_parameters"], "bad purge")
        target.write_bytes(b"replacement")
        require(call(remove) == dict(deleted, reused=True) and target.read_bytes() == b"replacement", "purge replay")


def verify_copy_transfer(call, task, out, data):
    target = out.with_suffix(".resume")
    params = dict(task["parameters"], path=target.name,
                  transfer=dict(id="segments", total_bytes=len(data), page_bytes=65539))
    start = dict(task, task_id="copy-begin", parameters=params)
    first = call(start)
    require(first["state"] == "partial" and first["progress"]["processed"] == 65539
            and first["continuation"]["transfer"]["prefix_sha256"] == hashlib.sha256(data[:65539]).hexdigest()
            and not target.exists(), "copy first page")
    require(call(start) == dict(first, reused=True), "repeated copy append")
    probe = dict(params, transfer=dict(params["transfer"], probe=True))
    check = call(dict(start, task_id="copy-probe", parameters=probe))
    require(check["state"] == "partial" and check["continuation"] == first["continuation"], "copy probe")
    more = check["continuation"]
    more["transfer"]["page_bytes"] = 180101
    second = call(dict(start, task_id="copy-next", parameters=more))
    require(second["state"] == "partial" and second["progress"]["processed"] == 245640
            and not target.exists(), "copy resize")
    require(call(dict(start, task_id="copy-wrong-offset", parameters=more))["error_code"] == "resource_changed",
            "accepted stale copy offset")
    last = second["continuation"]
    last["transfer"]["page_bytes"] = 128 << 20
    finish = dict(start, task_id="copy-finish", parameters=last)
    result = call(finish)
    require(result["state"] == "completed" and result["progress"]["processed"] == len(data)
            and result["effective_parameters"]["transfer"]["page_bytes"] == 128 << 20
            and result["artifacts"][0]["sha256"] == digest(target) == params["expected_sha256"]
            and target.read_bytes() == data and call(finish) == dict(result, reused=True), "copy completion")
    unused = out.with_suffix(".cancel")
    other = dict(params, path=unused.name, transfer=dict(params["transfer"], id="abandon-copy"))
    partial = call(dict(start, task_id="copy-other", parameters=other))
    require(partial["state"] == "partial", "copy staging for abort")
    discard = partial["continuation"]
    discard["transfer"]["abort"] = True
    require(call(dict(start, task_id="copy-abort", parameters=discard))["state"] == "cancelled"
            and not unused.exists(), "copy abort")


def verify_copies(native, root, apps, pin):
    source = root / "只读来源"
    dest = root / "只可新建"
    source.mkdir()
    dest.mkdir()
    grant(native, root, "--grant", "src", "--directory", source, "--allow", "read")
    grant(native, root, "--grant", "dst", "--directory", dest, "--allow", "create")
    data = bytes(range(256)) * 4113
    for key in ("local-owner", *apps):
        owner = key == "local-owner"
        exe = native if owner else root / "applications" / key / apps[key].name
        options = () if owner else ("--project-task", "--approved-sha256", pin, "--session", "demo")
        scope = ("--caller", key, "--session", "demo")
        if not owner:
            grant(native, root, "--grant", "src", *scope, "--allow", "read")
            grant(native, root, "--grant", "dst", *scope, "--allow", "create")

        def call(req):
            return invoke(exe, root, req, *options, workspace=True)

        src = source / (key + "-原件.bin")
        out = dest / (key + "-副本.bin")
        src.write_bytes(data)
        base = dict(protocol=1, caller=key, tool="project-development")
        read = dict(base, action="query", task_id="copy-info", operation="server_read", resources=["src"],
                    parameters=dict(path=src.name, length=0, include_sha256=True))
        info = call(read)["result"]
        params = dict(source=src.name, path=out.name, resource_version=info["resource_version"],
                      expected_sha256=info["file_sha256"])
        task = dict(base, action="submit", task_id="copy-file", operation="server_copy",
                    resources=["src", "dst"], parameters=params)
        verify_copy_transfer(call, task, out, data)
        require(call(dict(task, resources=["dst", "src"]))["error_code"] == "access_denied", "reversed roots")
        stale = dict(params, resource_version="0" * 64)
        require(call(dict(task, task_id="old-source", parameters=stale))["error_code"] == "resource_changed"
                and not out.exists(), "stale copy")
        receipt = call(task)
        require(receipt["state"] == "completed" and receipt["progress"]["processed"] == len(data)
                and receipt["artifacts"][0]["sha256"] == digest(out) == digest(src) == info["file_sha256"]
                and out.read_bytes() == data, "cross-root copy mismatch")
        require(call(dict(read, resources=["dst"], parameters=dict(path=out.name)))["error_code"] == "access_denied",
                "create granted read")
        out.write_bytes(b"replacement")
        require(call(task) == dict(receipt, reused=True)
                and call(dict(task, task_id="collision-copy"))["error_code"] == "already_exists"
                and out.read_bytes() == b"replacement", "copy overwrote replacement")
        if not owner:
            grant(native, root, "--revoke", "src", *scope)
            status = dict(base, action="status", task_id="copy-file")
            require(call(status)["state"] == "rejected" and call(task)["state"] == "rejected", "revocation ignored")


def verify_tree_batches(call, task, dst, item):
    target = dst.with_name(dst.name + "-分批")
    params = dict(task["parameters"], path=target.name, batch=dict(id="tree-pages", page_entries=1))
    begin = dict(task, task_id="batch-first", parameters=params)
    first = call(begin)
    require(first["state"] == "partial" and first["progress"]["unit"] == "entries"
            and first["progress"]["processed"] == 1 and not target.exists()
            and call(begin) == dict(first, reused=True), "tree first batch or replay")
    more = first["continuation"]
    more["batch"]["page_entries"] = 2
    second = call(dict(begin, task_id="batch-more", parameters=more))
    require(second["state"] == "partial" and second["progress"]["processed"] == 3
            and second["artifacts"][0]["sha256"] == digest(item) and not target.exists(), "tree file batch")
    require(call(dict(begin, task_id="batch-stale", parameters=more))["error_code"] == "resource_changed",
            "accepted stale directory continuation")
    probe = dict(params, batch=dict(params["batch"], probe=True))
    found = call(dict(begin, task_id="batch-probe", parameters=probe))
    require(found["state"] == "partial" and found["continuation"]["batch"]["offset"] == 3
            and found["continuation"]["batch"]["prefix_sha256"] ==
            second["continuation"]["batch"]["prefix_sha256"], "tree batch probe")
    last = found["continuation"]
    last["batch"]["page_entries"] = 9999
    finish = dict(begin, task_id="batch-end", parameters=last)
    receipt = call(finish)
    require(receipt["state"] == "completed" and receipt["progress"]["processed"] == 4
            and receipt["effective_parameters"]["batch"]["page_entries"] == 9999
            and len(receipt["manifest"]) == 4 and receipt["artifacts"][0]["sha256"] == params["expected_sha256"]
            and (target / "嵌套" / "空").is_dir() and digest(target / "嵌套" / item.name) == digest(item)
            and call(finish) == dict(receipt, reused=True), "resumed directory")
    other = dict(params, path=target.name + "-放弃", batch=dict(id="discard-tree", page_entries=3))
    stage = call(dict(begin, task_id="batch-other", parameters=other))
    require(stage["state"] == "partial", "tree abort staging")
    discard = stage["continuation"]
    discard["batch"]["abort"] = True
    require(call(dict(begin, task_id="batch-abort", parameters=discard))["state"] == "cancelled"
            and not (dst.parent / other["path"]).exists(), "tree abort")


def verify_copy_trees(native, root, apps, pin):
    source = root / "目录来源"
    dest = root / "目录目标"
    source.mkdir()
    dest.mkdir()
    grant(native, root, "--grant", "source-tree", "--directory", source, "--allow", "read,list,recursive")
    grant(native, root, "--grant", "dest-tree", "--directory", dest, "--allow", "mkdir,create,recursive")
    for key in ("local-owner", *apps):
        owner = key == "local-owner"
        exe = native if owner else root / "applications" / key / apps[key].name
        options = () if owner else ("--project-task", "--approved-sha256", pin, "--session", "demo")
        scope = ("--caller", key, "--session", "demo")
        if not owner:
            grant(native, root, "--grant", "source-tree", *scope, "--allow", "list,read,recursive")
            grant(native, root, "--grant", "dest-tree", *scope, "--allow", "mkdir,create,recursive")

        def call(req):
            return invoke(exe, root, req, *options, workspace=True)

        src = source / (key + "-来源")
        dst = dest / (key + "-结果")
        (src / "嵌套" / "空").mkdir(parents=True)
        item = src / "嵌套" / "测试.bin"
        item.write_bytes(bytes(range(256)) * 5001)
        base = dict(protocol=1, caller=key, tool="project-development")
        query = dict(base, task_id="copy-list", action="query", operation="server_copy_preview",
                     resources=["source-tree"], parameters=dict(path=src.name, recursive=True, limit=2))
        page = call(query)
        require(page["state"] == "partial" and len(page["result"]["manifest"]) == 2, "missing copy cursor")
        last = call(dict(query, parameters=page["continuation"]))
        meta = last["result"]
        preview = page["result"]["manifest"] + meta["manifest"]
        require(last["state"] == "completed" and len(preview) == 4 and meta["offset"] == 2, "copy pages")
        params = {k: meta[k] for k in ("source", "expected_sha256", "resource_version", "directory")}
        task = dict(base, task_id="copy-tree", action="submit", operation="server_copy",
                    resources=["source-tree", "dest-tree"], parameters=dict(params, path=dst.name))
        verify_tree_batches(call, task, dst, item)
        result = call(task)
        require(result["state"] == "completed" and result["progress"]["processed"] == 4
                and result["artifacts"][0]["sha256"] == meta["expected_sha256"]
                and (dst / "嵌套" / "空").is_dir() and digest(dst / "嵌套" / "测试.bin") == digest(item), "tree copy")
        for left, right in zip(preview, result["manifest"], strict=True):
            require(left["version"] != right["version"] and dict(left, version=right["version"]) == right,
                    "destination identity mismatch")
        require(call(task) == dict(result, reused=True)
                and call(dict(task, task_id="repeat-tree"))["error_code"] == "already_exists", "tree copy replay")
        item.write_bytes(b"changed")
        changed = dict(task, task_id="stale-tree", parameters=dict(params, path=dst.name + "-stale"))
        require(call(changed)["error_code"] == "resource_changed" and not (dest / (dst.name + "-stale")).exists(),
                "copied changed source")
        if not owner:
            grant(native, root, "--revoke", "dest-tree", *scope)
            require(call(task)["state"] == "rejected", "tree copy ignored destination revocation")


def verify_relocations(native, root, apps, pin):
    source, dest = root / "整理原件", root / "整理目标"
    source.mkdir()
    dest.mkdir()
    rights = "read,list,rename,move,create,mkdir,recursive"
    create = "create,mkdir,recursive"
    grant(native, root, "--grant", "organize", "--directory", source, "--allow", rights)
    grant(native, root, "--grant", "outbox", "--directory", dest, "--allow", create)
    for key in ("local-owner", *apps):
        owner = key == "local-owner"
        exe = native if owner else root / "applications" / key / apps[key].name
        options = () if owner else ("--project-task", "--approved-sha256", pin, "--session", "demo")
        scope = ("--caller", key, "--session", "demo")
        if not owner:
            grant(native, root, "--grant", "organize", *scope, "--allow", rights)
            grant(native, root, "--grant", "outbox", *scope, "--allow", create)

        def call(req):
            return invoke(exe, root, req, *options, workspace=True)

        base = dict(protocol=1, caller=key, tool="project-development")
        for directory in (False, True):
            label = key + ("-目录" if directory else "-文件")
            src = source / label
            if directory:
                (src / "空").mkdir(parents=True)
                item = src / "材料.bin"
            else:
                item = src
            item.write_bytes(bytes(range(256)) * 512)
            expected = digest(item)
            original_id = src.stat().st_ino
            for op in ("server_rename", "server_move"):
                rename = op == "server_rename"
                target = (source if rename else dest) / (label + ("-新名" if rename else "-已移"))
                scan = dict(base, task_id="organize-info", action="query", resources=["organize"])
                if directory:
                    info = call(dict(scan, operation="server_copy_preview", parameters=dict(path=src.name, recursive=True)))["result"]
                    params = dict(directory=info["directory"], expected_sha256=info["expected_sha256"])
                else:
                    info = call(dict(scan, operation="server_read", parameters=dict(path=src.name, length=0, include_sha256=True)))["result"]
                    params = dict(expected_sha256=info["file_sha256"])
                params.update(source=src.name, path=target.name, resource_version=info["resource_version"])
                req = dict(base, task_id=op + ("-dir" if directory else "-file"), operation=op, action="submit",
                           resources=["organize"] if rename else ["organize", "outbox"], parameters=params)
                result = call(req)
                require(result["state"] == "completed" and not src.exists() and target.stat().st_ino == original_id
                        and result["artifacts"][0]["sha256"] == params["expected_sha256"]
                        and len(result["manifest"]) == (3 if directory else 1)
                        and call(req) == dict(result, reused=True), "relocation " + op)
                require(digest(target / "材料.bin" if directory else target) == expected
                        and (not directory or (target / "空").is_dir()), "relocation content")
                src = target
        if not owner:
            grant(native, root, "--grant", "organize", *scope, "--allow", "read,create,list,recursive,mkdir")
            require(call(req)["state"] == "rejected", "revoked move permission")


def verify_changes(native, root, apps, pin):
    project = root / "写入测试"
    project.mkdir()
    rights = "list,read,create,mkdir,edit,delete,restore,recursive,permanent"
    grant(native, root, "--grant", "write", "--directory", project, "--allow", rights)
    for key in ("local-owner", *apps):
        owner = key == "local-owner"
        exe = native if owner else root / "applications" / key / apps[key].name
        options = () if owner else ("--project-task", "--approved-sha256", pin, "--session", "demo")
        scope = ("--caller", key, "--session", "demo")

        def call(req):
            return invoke(exe, root, req, *options, workspace=True)

        base = dict(protocol=1, caller=key, tool="project-development")
        change = dict(base, action="submit", resources=["write"])
        dirname = key + "/中文"
        folder = dict(change, task_id="make-sub", operation="server_mkdir",
                      parameters=dict(path=dirname, parents=True))
        if not owner:
            grant(native, root, "--grant", "write", *scope, "--allow", "read")
            require(call(folder)["error_code"] == "access_denied", "read implied mkdir")
            grant(native, root, "--grant", "write", *scope, "--allow", rights)
        require(call(folder)["state"] == "completed", "directory not created")
        path = dirname + "/写入.bin"
        target = project / path
        original = "写入测试-private-synthetic"
        create = dict(change, task_id="new", operation="server_write", parameters=dict(path=path, content=original))
        if owner:
            with ThreadPoolExecutor(max_workers=2) as pool:
                results = list(pool.map(call, [create, create]))
            require(sum(not r["reused"] for r in results) == 1 and
                    all(r["state"] in ("completed", "in_progress_or_unknown") for r in results),
                    "concurrent create did not reuse task")
            first = next(r for r in results if not r["reused"])
        else:
            invoke(exe, root, create, "--project-task", "--session", "demo", "--approved-sha256",
                   "0" * 64, workspace=True, fail=True)
            require(not target.exists(), "unapproved program wrote file")
            first = call(create)
        require(first["state"] == "completed" and target.read_bytes() == original.encode(), "create failed")
        require(call(dict(create, task_id="collision"))["error_code"] == "already_exists", "overwrote file")
        require(call(dict(create, parameters=dict(path=path, content="different")))["error_code"] == "task_conflict",
                "changed request reused task")
        data = bytes(range(256)) * 1025
        metadata = call(dict(change, action="query", task_id="hash", operation="server_read",
                             parameters=dict(path=path, length=0, include_sha256=True)))["result"]
        require(metadata["content"] == "" and metadata["file_sha256"] == first["artifacts"][0]["sha256"],
                "metadata-only full file digest")
        params = dict(path=path, expected_sha256=metadata["file_sha256"],
                      encoding="base64", content=base64.b64encode(data).decode("ascii"))
        edit = dict(change, task_id="modify", operation="server_edit", parameters=params)
        stale = dict(edit, task_id="stale-edit", parameters=dict(params, expected_sha256="0" * 64))
        require(call(stale)["error_code"] == "resource_changed" and target.read_bytes() == original.encode(),
                "stale edit affected file")
        result = call(edit)
        require(result["state"] == "completed" and result["artifacts"][0]["sha256"] == digest(target)
                and target.read_bytes() == data, "binary edit not verified")
        status = dict(base, task_id="modify", action="status")
        require(call(status) == dict(result, reused=True), "status after reopening")
        require(call(dict(status, action="cancel")) == dict(result, reused=True), "terminal cancellation")
        target.write_bytes(b"newer")
        require(call(edit) == dict(result, reused=True) and target.read_bytes() == b"newer",
                "retry replaced newer work")
        require(call(dict(status, action="recover")) == dict(result, reused=True)
                and target.read_bytes() == b"newer", "recover replayed a terminal task")
        recycle = dict(change, task_id="drop", operation="server_delete",
                       parameters=dict(path=path, expected_sha256=digest(target)))
        stale = dict(recycle, task_id="stale-delete", parameters=dict(path=path, expected_sha256="0" * 64))
        require(call(stale)["error_code"] == "resource_changed" and target.read_bytes() == b"newer",
                "stale digest deleted current file")
        removed = call(recycle)
        require(removed["state"] == "completed" and not target.exists() and
                removed["artifacts"][0]["sha256"] == recycle["parameters"]["expected_sha256"], "delete failed")
        inspect = [native, "--state", root / "ledger", *(() if owner else scope), "--inspect-trash", "drop"]
        checked = subprocess.run(inspect, cwd=root, stdin=subprocess.DEVNULL, capture_output=True, check=True,
                                 creationflags=subprocess.CREATE_NO_WINDOW, timeout=30)
        info = json.loads(checked.stdout)
        backup = root / "ledger" / info["relative_to_state"]
        require(info["path"] == path and info["sha256"] == digest(backup) and
                b"relative_to_state" not in json.dumps(removed).encode(), "owner backup check failed")
        restore = dict(change, task_id="restore", operation="server_restore", parameters=dict(
            recycle["parameters"], restore_id=removed["effective_parameters"]["restore_id"]))
        target.write_bytes(b"replacement")
        require(call(recycle) == dict(removed, reused=True) and
                call(dict(restore, task_id="occupied"))["error_code"] == "already_exists"
                and target.read_bytes() == b"replacement", "restore overwrote new file")
        target.rename(target.with_suffix(".other"))
        restored = call(restore)
        require(restored["state"] == "completed" and not backup.exists() and target.read_bytes() == b"newer" and
                restored["artifacts"][0]["sha256"] == digest(target), "restore failed")
        require(call(restore) == dict(restored, reused=True), "restore replay")
        verify_directory_changes(call, change, project, dirname)
        verify_permanent(call, change, project, dirname)
        verify_uploads(call, change, project, dirname)
        if not owner:
            data = b"cleanup"
            partial = dict(change, task_id="orphan", operation="server_write", parameters=dict(
                path=dirname + "/orphan", content="clean", upload=dict(
                    id="unused", total_bytes=len(data), sha256=hashlib.sha256(data).hexdigest())))
            require(call(partial)["state"] == "partial", "could not create temporary transfer")
            require(invoke(exe, root, status, *options[:-1], "other", workspace=True)["state"] == "rejected",
                    "receipt leaked to other session")
            grant(native, root, "--revoke", "write", *scope)
            require(call(status)["state"] == "rejected" and call(edit)["state"] == "rejected"
                    and target.read_bytes() == b"newer", "revoke ignored")
            require(call(dict(status, action="recover"))["state"] == "rejected", "recovery after revoke")
            require(call(dict(recycle, task_id="revoked-delete"))["state"] == "rejected"
                    and target.read_bytes() == b"newer", "delete ignored revocation")
            inspect = [native, "--state", root / "ledger", *scope, "--inspect-permanent", "purge-tree"]
            checked = subprocess.run(inspect, cwd=root, stdin=subprocess.DEVNULL, capture_output=True,
                                     creationflags=subprocess.CREATE_NO_WINDOW, check=True, timeout=30)
            info = json.loads(checked.stdout)
            require(info["state"] == "completed" and len(info["confirmed"]) == 3
                    and info["path"] == dirname + "/永久删除-tree", "owner lost audit after revocation")
            cleanup = [native, "--state", root / "ledger", *scope, "--cleanup-upload", "unused"]

            def owner_cleanup(*flags):
                proc = subprocess.run([*cleanup, *flags], cwd=root, stdin=subprocess.DEVNULL, capture_output=True,
                                      creationflags=subprocess.CREATE_NO_WINDOW, check=True, timeout=30)
                return json.loads(proc.stdout)

            preview = owner_cleanup()
            require(not preview["removed"] and preview["bytes"] == 5, "unexpected cleanup preview")
            removed = owner_cleanup("--confirm-cleanup", preview["confirmation"])
            require(removed == dict(removed=True, bytes=5) and not (project / dirname / "orphan").exists(),
                    "owner cleanup altered project")
    require(not any(original.encode() in f.read_bytes() for f in (root / "ledger").rglob("*") if f.is_file()),
            "write content persisted in ledger")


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


def verify_volume_moves(native, root, apps, pin, second):
    require(second.is_dir() and second.drive.lower() != root.drive.lower(), "choose a second Windows volume")
    local = root / "移交"
    local.mkdir()
    with tempfile.TemporaryDirectory(prefix="ahs-volume-move-", dir=second) as temp:
        remote = Path(temp)
        rights = "read,list,move,mkdir,create,recursive"
        for name, path in (("drive-a", local), ("drive-b", remote)):
            grant(native, root, "--grant", name, "--directory", path, "--allow", rights)
        for key in ("local-owner", *apps):
            owner = key == "local-owner"
            exe = native if owner else root / "applications" / key / apps[key].name
            options = () if owner else ("--project-task", "--approved-sha256", pin, "--session", "demo")
            if not owner:
                for name in ("drive-a", "drive-b"):
                    grant(native, root, "--grant", name, "--caller", key, "--session", "demo", "--allow", rights)

            def call(req):
                return invoke(exe, root, req, *options, workspace=True)

            base = dict(protocol=1, caller=key, tool="project-development")
            for directory in (False, True):
                name = key + ("-文件夹" if directory else "-文件")
                src = local / name
                if directory:
                    (src / "嵌套" / "空").mkdir(parents=True)
                    (src / "说明.txt").write_text("移动测试", encoding="utf8")
                item = Path("嵌套") / "材料.bin" if directory else Path(".")
                (src / item).write_bytes(bytes(range(256)) * 8193)
                expected = digest(src / item)
                for i, (first, last, dst) in enumerate((("drive-a", "drive-b", remote), ("drive-b", "drive-a", local))):
                    target = dst / name
                    scan = dict(base, task_id="volume-query", action="query", resources=[first])
                    if directory:
                        info = call(dict(scan, operation="server_copy_preview", parameters=dict(path=name, recursive=True)))["result"]
                        params = dict(directory=info["directory"], expected_sha256=info["expected_sha256"])
                    else:
                        info = call(dict(scan, operation="server_read", parameters=dict(path=name, length=0, include_sha256=True)))["result"]
                        params = dict(expected_sha256=info["file_sha256"])
                    params.update(source=name, path=name, resource_version=info["resource_version"])
                    task = dict(base, task_id=f"volume-{int(directory)}-{i}", operation="server_move",
                                action="submit", resources=[first, last], parameters=params)
                    result = call(task)
                    count = 5 if directory else 1
                    require(result["state"] == "completed" and result["progress"]["processed"] == count
                            and result["move"] == dict(target_verified=True, source_state="removed", remaining_entries=0)
                            and result["artifacts"][0]["sha256"] == params["expected_sha256"]
                            and len(result["manifest"]) == count and not src.exists() and digest(target / item) == expected
                            and call(task) == dict(result, reused=True), "cross-volume move " + key)
                    if directory:
                        require((target / "嵌套" / "空").is_dir()
                                and (target / "说明.txt").read_text(encoding="utf8") == "移动测试", "missing child")
                    src = target
        print("Passed: file and directory moves both ways", local.drive, remote.drive, "direct + 3 workbenches")


def verify_processes(native, root, apps, pin):
    import time
    project = root / "隔离项目"
    source = project / "副本"
    source.mkdir(parents=True)
    secret = root / "outside.txt"
    secret.write_text("outside", encoding="utf8")
    code = source / "验证.py"
    (source / "helper.py").write_text("marker = '隔离成功'", encoding="utf8")
    code.write_text("""import pathlib,sys,time
from helper import marker
p = pathlib.Path
for name in sys.argv[2:]:
    try:
        p(name).read_bytes()
    except PermissionError:
        continue
    raise SystemExit(61)
p('created.txt').write_text('scratch')
p('input.txt').write_text('scratch')
print(marker, end='', flush=True)
print("diagnostic",file=sys.stderr, end='')
if sys.argv[1]=='wait':
    time.sleep(30)
if sys.argv[1]=='exit':
    sys.exit(7)
if sys.argv[1]=='large':
    sys.stdout.buffer.write(bytes(range(256))*300)
""", encoding="utf8")
    original = source / "input.txt"
    original.write_text("original", encoding="utf8")
    folder = root / "ledger/component-tasks/project-development/process"
    rights = "read,list,recursive,execute"
    read = "read,list,recursive"
    for key in ("local-owner", *apps):
        owner = key == "local-owner"
        exe = native if owner else root / "applications" / key / apps[key].name
        options = () if owner else ("--project-task", "--approved-sha256", pin, "--session", "demo")
        scope = () if owner else ("--caller", key, "--session", "demo")
        registration = ("--directory", project) if owner else scope
        base = dict(protocol=1, caller=key, tool="project-development", task_id="lpac")
        query = dict(base, action="query", resources=["sandbox"])
        preview = dict(query, operation="server_copy_preview", parameters=dict(path=source.name, recursive=True))
        control = dict(base, action="status")
        output = dict(query, operation="server_process_read", parameters=dict(process_task="lpac", stream="stdout"))

        def call(req):
            return invoke(exe, root, req, *options, workspace=True)

        def submission(mode):
            info = call(preview)["result"]
            params = {k: info[k] for k in ("source", "directory", "resource_version", "expected_sha256")}
            params.update(program=code.name, args=[mode, str(secret), str(original), str(root / "ledger/project-grants.json")],
                          timeout_seconds=450)
            return dict(query, action="submit", operation="server_windows_process", parameters=params)

        grant(native, root, "--grant", "sandbox", "--directory", project, "--allow", rights if not owner else read)
        if not owner:
            grant(native, root, "--grant", "sandbox", *scope, "--allow", read)
            grant(native, root, "--grant", "sandbox", "--caller", key, "--session", "other", "--allow", rights)
        require(call(submission("run"))["error_code"] == "access_denied", "read access allowed execution")
        grant(native, root, "--grant", "sandbox", *registration, "--allow", rights)
        task = submission("run")
        reply = call(task)
        require(reply["state"] == "completed" and reply["process"]["exit_code"] == 0 and
                reply["effective_parameters"]["timeout_seconds"] == 450, "isolated execution failed: " + str(reply))
        require("args" not in reply["effective_parameters"], "arguments leaked")
        require(original.read_text() == "original" and not (source / "created.txt").exists(), "original modified")
        require(call(control) == call(task) == dict(reply, reused=True), "replay or restart changed process")
        require(call(dict(task, parameters=dict(task["parameters"], args=["other"])))["state"] == "rejected",
                "changed arguments accepted")
        if not owner:
            for attempt in (control, dict(control, action="cancel"), output):
                denied = invoke(exe, root, attempt, *options[:-1], "other", workspace=True)
                require(denied["state"] == "rejected", "another session accessed process")
        first = call(dict(output, parameters=dict(output["parameters"], page_bytes=6)))
        require(first["state"] == "partial" and first["result"]["content"] == "隔离", "stdout first page")
        second = call(dict(output, parameters=first["continuation"]))
        require(second["state"] == "completed" and second["result"]["content"] == "成功", "stdout next page")
        require(call(dict(output, parameters=dict(process_task="lpac", stream="stderr")))["result"]["content"]
                == "diagnostic", "stderr mismatch")
        for path in ("../验证.py", "C:/test.exe", "not.cmd"):
            bad = dict(task, task_id="invalid", parameters=dict(task["parameters"], program=path))
            require(call(bad)["state"] == "rejected", "invalid program accepted")
        if owner:
            failure = call(dict(submission("exit"), task_id="nonzero"))
            require(failure["state"] == "failed" and failure["process"]["exit_code"] == 7, "exit lost")
            require(call(dict(output, parameters=dict(process_task="nonzero", stream="stderr")))["result"]["content"]
                    == "diagnostic", "exit diagnostic lost")
            large = call(dict(submission("large"), task_id="large"))
            raw = "隔离成功".encode() + bytes(range(256))*300
            require(large["artifacts"][0]["bytes"] == len(raw), "output clipped")
            page = call(dict(output, parameters=dict(process_task="large", stream="stdout", offset=5,
                                                      page_bytes=70000, encoding="base64")))
            require(base64.b64decode(page["result"]["content"]) == raw[5:70005], "custom byte range lost")
            log, = [f for f in folder.glob("*/output.log") if f.stat().st_size == len(raw)]
            log.write_bytes(b"x"*len(raw))
            require(call(dict(output, parameters=page["continuation"]))["error_code"] == "resource_changed",
                    "modified process log accepted")
            timed = submission("wait")
            timed["parameters"]["timeout_seconds"] = 1
            require(call(dict(timed, task_id="timeout"))["error_code"] == "process_timeout", "timeout ignored")
            original.write_text("changed", encoding="utf8")
            require(call(dict(task, task_id="changed"))["error_code"] == "resource_changed", "stale input ran")
            original.write_text("original", encoding="utf8")
            blocked = source / ".env"
            blocked.write_text("synthetic")
            require(call(preview)["state"] == "rejected", "private project admitted")
            blocked.unlink()
        for action in ("cancel", "revoke"):
            if not owner and key != "bilibili":
                break
            job = dict(submission("wait"), task_id=action)
            before = set(folder.glob("*/running.json"))
            with ThreadPoolExecutor(max_workers=1) as pool:
                future = pool.submit(call, job)
                end = time.monotonic() + 15
                while time.monotonic() < end and not future.done():
                    new = set(folder.glob("*/running.json")) - before
                    if new and next(iter(new)).with_name("output.log").stat().st_size:
                        break
                    time.sleep(.1)
                else:
                    raise AssertionError("no running child")
                check = dict(control, task_id=action)
                require(call(check)["state"] == "in_progress_or_unknown", "live status failed")
                if not owner:
                    denied = invoke(exe, root, dict(check, action="cancel"), *options[:-1], "other", workspace=True)
                    require(denied["state"] == "rejected", "another session cancelled live task")
                if action == "cancel":
                    require(call(dict(check, action="cancel"))["cancel_requested"], "cancel not recorded")
                else:
                    grant(native, root, "--revoke", "sandbox", *scope)
                try:
                    ended = future.result(timeout=12)
                except RuntimeError as error:
                    # The app cannot verify the child after its authority changes.
                    if owner or action != "revoke" or "resource_changed" not in str(error):
                        raise
                    ended = None
                if action == "cancel":
                    require(ended["state"] == "cancelled", "cancel not confirmed")
                else:
                    require(not ended or ended["state"] == "rejected", "revoked output released")
                    require(call(output)["state"] == "rejected", "revoked history visible")
                evidence = json.loads(next(iter(new)).with_name("result.json").read_bytes())
                require(evidence.get("cancelled") is True, "child was not stopped")
        require(not list(folder.glob("work-*")), "temporary copy retained")
        require(not list(folder.glob("*/request.json")), "private arguments retained")
        for path in folder.glob("*/result.json"):
            require(not json.loads(path.read_bytes()).get("profile_cleanup_failed"), "profile not removed")
    print("Passed: LPAC project copy, 4 callers, output pages, live controls, withdrawal, timeout and restart")


def verify(package=None, station_catalog=False, move_root=None):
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
                    [cap["id"] for cap in row["capabilities"]] ==
                    ["project.digest", "server_status", "server_list", "server_read", "server_search", "server_delete_preview", "server_copy_preview",
                     "server_mkdir", "server_write", "server_edit", "server_delete", "server_restore", "server_copy", "server_rename", "server_move", "server_windows_process", "server_process_read"], "wrong native catalog")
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
        verify_workspace(native, root, apps, pin)
        verify_changes(native, root, apps, pin)
        verify_copies(native, root, apps, pin)
        verify_copy_trees(native, root, apps, pin)
        verify_relocations(native, root, apps, pin)
        verify_processes(native, root, apps, pin)
        if move_root is not None:
            verify_volume_moves(native, root, apps, pin, move_root.resolve(strict=True))
        # Reject a tool outside the declared range even when the EXE is still pinned.
        manifest = native.parent / "plugin.json"
        original = manifest.read_bytes()
        manifest.write_text(json.dumps(dict(json.loads(original), version="0.2.0")), encoding="utf8")
        invoke(app, root, app_request, *flags, pin, fail=True)
        manifest.write_bytes(original)
        sample.write_bytes(raw + b"changed")
        stale = invoke(native, root, dict(resume, task_id="stale"))
        require(stale["error_code"] == "resource_changed", "stale continuation accepted")
        if station_catalog:
            native.parent.rename(tools / "project-development")
            test = subprocess.run(
                ["go", "test", "./internal/station", "-count=1", "-run", "^TestNative(ComponentCatalog|ProjectApproval|ProjectChanges|ProjectControls|ProjectHistory|ProjectHistoryInterrupted|ProjectRecycle|ProjectRecycleInterrupted|ProjectRecycleModel|ProjectTree|ProjectTreeInterrupted|ProjectTreeModel|ProjectPurge|ProjectPurgeModel|ProjectPurgeInterrupted|ProjectPurgeRevoke)$", "-v"],
                cwd=SOURCE, capture_output=True, creationflags=subprocess.CREATE_NO_WINDOW, timeout=180,
                env=dict(os.environ, AHS_NATIVE_PREVIEW_ROOT=str(root), AGENT_STATION_URL="http://127.0.0.1:1"))
            require(test.returncode == 0 and b"--- PASS: TestNativeComponentCatalog" in test.stdout
                    and b"--- PASS: TestNativeProjectApproval" in test.stdout
                    and b"--- PASS: TestNativeProjectChanges" in test.stdout
                    and b"--- PASS: TestNativeProjectControls" in test.stdout
                    and b"--- PASS: TestNativeProjectHistory " in test.stdout
                    and b"--- PASS: TestNativeProjectHistoryInterrupted " in test.stdout
                    and b"--- PASS: TestNativeProjectRecycle " in test.stdout
                    and b"--- PASS: TestNativeProjectRecycleModel " in test.stdout
                    and b"--- PASS: TestNativeProjectRecycleInterrupted " in test.stdout
                    and b"--- PASS: TestNativeProjectTree " in test.stdout
                    and b"--- PASS: TestNativeProjectTreeInterrupted " in test.stdout
                    and b"--- PASS: TestNativeProjectTreeModel " in test.stdout
                    and b"--- PASS: TestNativeProjectPurge " in test.stdout
                    and b"--- PASS: TestNativeProjectPurgeModel " in test.stdout
                    and b"--- PASS: TestNativeProjectPurgeInterrupted " in test.stdout
                    and b"--- PASS: TestNativeProjectPurgeRevoke " in test.stdout,
                    (test.stdout + test.stderr).decode("utf8", "replace"))
            print("Passed: TestNativeComponentCatalog, TestNativeProjectApproval, TestNativeProjectChanges, TestNativeProjectControls, TestNativeProjectHistory, interrupted recovery, file and directory recycle, and permanent deletion checks against temporary builds")
        print("Passed: independent packages, direct and 3 workbenches, Bilibili-only offline comments, independent receipts, version-bound controls, directory grants, paging, name and content search, binary and session revocation, mkdir, create, edit, staged writes, probe, abort, recovery controls, delete, restore, recursive directory manifests, permanent deletion and audit, cross-root file and directory copy, resumable file and directory copy, rename and same-volume move, owner cleanup, concurrent replay, conflict, pin, partial, resume, stale source")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--package", type=Path, help="optional legacy adapter regression sample")
    parser.add_argument("--station-catalog", action="store_true", help="also check isolated station discovery")
    parser.add_argument("--move-root", type=Path, help="place temporary cross-volume move fixtures here, on a second Windows volume")
    args = parser.parse_args()
    verify(args.package, args.station_catalog, args.move_root)
