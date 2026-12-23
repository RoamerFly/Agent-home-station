"""Start an isolated Windows server with incomplete, then repaired native previews."""
import argparse
from pathlib import Path
import secrets
import shutil
import subprocess
import tempfile

from test_windows_base_station import serve


def verify_comment_download(browser, static):
    """Exercise the shipping creator page with intercepted, synthetic API data."""
    from urllib.parse import urlsplit
    import json

    page = browser.new_page(accept_downloads=True)
    page.set_default_timeout(6000)
    work = "BV1GJ411x7h7"
    sample = dict(version=1, application="bilibili", bvid=work, synced_at=123,
                  comments_closed=False, comments=[dict(id="1", message="测试")])
    exports = []
    errors = []
    page.on("pageerror", lambda error: errors.append(str(error)))

    def respond(route):
        req = route.request
        dest = urlsplit(req.url)
        if dest.hostname != "workbench.invalid":
            return route.abort()
        path = dest.path
        if path == "/workbench/bilibili":
            return route.fulfill(path=static / "creator-workbench.html")
        if path.startswith("/assets/"):
            name = Path(path).name
            if (static / name).is_file() and name.endswith((".js", ".css")):
                return route.fulfill(path=static / name)
            return route.abort()
        data = dict(items=[], total={}, groups=[], csrf="synthetic")
        if path == "/api/local/apps/bilibili/workbench":
            params = req.post_data_json
            action = params["action"]
            if action == "status":
                data = dict(logged_in=True, mid="123")
            elif action == "works":
                data = dict(items=[dict(id=work, title="示例作品")], synced_at=123)
            elif action == "comments":
                data = dict(replies=[], page=dict(count=0), synced_at=123)
            elif action == "export-comments":
                exports.append(params)
                data = dict(file=sample)
        return route.fulfill(json=data)

    page.route("**/*", respond)
    page.goto("https://workbench.invalid/workbench/bilibili")
    page.get_by_role("button", name="作品管理").click()
    with page.expect_download() as download:
        page.get_by_role("button", name="导出离线评论").click()
    result = download.value
    if exports != [dict(action="export-comments", kind="video", bvid=work, cache_mode="local", account_mid="123")]:
        raise RuntimeError("export request not bound to selected work and account")
    if result.suggested_filename != work + "-comments.json" or json.loads(result.path().read_bytes()) != sample or errors:
        raise RuntimeError(f"offline download did not match snapshot: {errors}")
    page.close()


def preview_patch(version, minor=1):
    prefix = f"0.{minor}."
    if isinstance(version, str) and version.startswith(prefix):
        patch = version[len(prefix):]
        if patch.isascii() and patch.isdecimal() and str(int(patch)) == patch:
            return int(patch)
    return -1


def verify_ui(origin, offline, capabilities, version):
    from playwright.sync_api import expect, sync_playwright

    with sync_playwright() as playwright:
        browser = playwright.chromium.launch(channel="msedge", headless=True)
        page = browser.new_page(viewport={"width": 1280, "height": 800})
        page.set_default_timeout(10000)
        page.goto(origin)
        page.locator("#apps-tab").click()
        apps = page.locator("#apps-list")
        expect(apps.locator('.app-record[data-connection="not_connected"]')).to_have_count(3)
        expect(apps.get_by_text("列出公共工具", exact=False)).to_have_count(3)
        expect(apps.get_by_role("switch")).to_have_count(0)
        expect(apps.get_by_text("离线评论浏览", exact=False)).to_have_count(int(offline))
        page.locator("#project-tools-tab").click()
        page.locator('[data-tool="project-development"]').click()
        dialog = page.locator("#tool-dialog")
        expect(dialog).to_contain_text("文件摘要")
        if "server_delete_preview" in capabilities:
            expect(dialog).to_contain_text("预览目录删除")
        expect(dialog.get_by_text("永久删除（需单独授权）", exact=False)).to_have_count(int(preview_patch(version) >= 8))
        expect(dialog.get_by_text("目录复制续传", exact=False)).to_have_count(int(preview_patch(version) >= 12))
        expect(dialog.get_by_text("文件复制续传", exact=False)).to_have_count(int(preview_patch(version) >= 11))
        if "server_copy_preview" in capabilities:
            expect(dialog).to_contain_text("预览并复制目录")
        expect(dialog.get_by_text("重命名、同卷移动", exact=False)).to_have_count(int(preview_patch(version) == 13))
        expect(dialog.get_by_text("重命名、同卷与跨卷移动", exact=False)).to_have_count(int(preview_patch(version) >= 14))
        if "server_windows_process" in capabilities:
            expect(dialog).to_contain_text("隔离执行程序")
            expect(dialog).to_contain_text("读取进程输出")
        if "server_copy" in capabilities:
            expect(dialog).to_contain_text("复制文件")
        if "server_delete" in capabilities:
            expect(dialog).to_contain_text("可恢复删除、恢复文件")
        if "server_edit" in capabilities:
            expect(dialog).to_contain_text("新建目录、新建文件、修改文件")
        if "server_search" in capabilities:
            expect(dialog).to_contain_text("分段读取、搜索文件")
        if "server_read" in capabilities:
            expect(dialog).to_contain_text("授权目录、目录列表、分段读取")
        expect(dialog).to_contain_text("未获调用授权")
        expect(dialog.get_by_role("button", name="启用", exact=True)).to_have_count(0)
        if "server_search" in capabilities:
            approve = dialog.get_by_role("button", name="批准只读接入")
            expect(approve).to_be_disabled()
            dialog.get_by_label("主聊天 · projects").check()
            expect(approve).to_be_disabled()
            dialog.get_by_label("我信任此版本").check()
            approve.click()
            expect(dialog).to_contain_text("授权有效 · 主聊天")
            page.locator("#tool-dialog-refresh").click()
            expect(dialog.get_by_label("主聊天 · projects")).to_be_checked()
            expect(dialog.get_by_label("我信任此版本")).not_to_be_checked()
            if preview_patch(version) >= 16:
                expect(dialog.get_by_label("B 站 · 编辑文件")).to_be_disabled()
                if preview_patch(version) >= 21:
                    expect(dialog.get_by_label("主聊天 · 复制文件")).not_to_be_checked()
                    expect(dialog.get_by_label("主聊天 · 移动目录")).not_to_be_checked()
                if preview_patch(version) >= 22:
                    expect(dialog.get_by_label("主聊天 · 在临时副本中隔离运行")).not_to_be_checked()
                    expect(dialog.get_by_label("B 站 · 在临时副本中隔离运行")).to_have_count(0)
                create = dialog.get_by_label("主聊天 · 新建文件")
                expect(create).not_to_be_checked()
                create.check()
                recycle = dialog.get_by_label("主聊天 · 可恢复删除文件")
                restore = dialog.get_by_label("主聊天 · 原位恢复文件")
                if preview_patch(version) >= 18:
                    expect(recycle).not_to_be_checked()
                    expect(restore).not_to_be_checked()
                    expect(dialog.get_by_label("B 站 · 可恢复删除文件")).to_be_disabled()
                    recycle.check()
                    expect(restore).not_to_be_checked()
                    restore.check()
                else:
                    expect(recycle).to_have_count(0)
                    expect(restore).to_have_count(0)
                tree = dialog.get_by_label("主聊天 · 可恢复删除目录")
                undo_tree = dialog.get_by_label("主聊天 · 原位恢复目录")
                recursive = dialog.get_by_label("主聊天 · 允许递归处理目录")
                if preview_patch(version) >= 19:
                    expect(tree).not_to_be_checked()
                    expect(undo_tree).not_to_be_checked()
                    expect(recursive).to_be_disabled()
                    tree.check()
                    expect(recursive).not_to_be_checked()
                    recursive.check()
                    tree.uncheck()
                    expect(recursive).to_be_disabled()
                    expect(recursive).not_to_be_checked()
                    tree.check()
                    undo_tree.check()
                    recursive.check()
                else:
                    expect(tree).to_have_count(0)
                    expect(recursive).to_have_count(0)
                expect(dialog.get_by_label("主聊天 · 编辑文件")).not_to_be_checked()
                dialog.get_by_label("我信任此版本").check()
                purge = dialog.get_by_label("主聊天 · 永久删除文件")
                purge_tree = dialog.get_by_label("主聊天 · 永久删除目录")
                purge_recursive = dialog.get_by_label("主聊天 · 允许递归永久删除")
                warning = dialog.get_by_label("我了解永久删除无法恢复")
                save = dialog.get_by_role("button", name="批准所选读写权限")
                if preview_patch(version) >= 20:
                    expect(purge).not_to_be_checked()
                    expect(purge_tree).not_to_be_checked()
                    expect(purge_recursive).to_be_disabled()
                    expect(warning).to_be_hidden()
                    purge_tree.check()
                    purge_recursive.check()
                    expect(save).to_be_disabled()
                    warning.check()
                    purge_tree.uncheck()
                    expect(purge_recursive).not_to_be_checked()
                    expect(purge_recursive).to_be_disabled()
                    purge.check()
                    expect(warning).not_to_be_checked()
                    expect(save).to_be_disabled()
                    purge_tree.check()
                    purge_recursive.check()
                    warning.check()
                else:
                    expect(purge).to_have_count(0)
                save.click()
                expect(dialog).to_contain_text("主聊天上次批准 · 新建文件")
                expect(create).to_be_checked()
                if preview_patch(version) >= 18:
                    expect(dialog).to_contain_text("主聊天上次批准 · 新建文件、可恢复删除文件、原位恢复文件")
                    expect(recycle).to_be_checked()
                    expect(restore).to_be_checked()
                if preview_patch(version) >= 19:
                    expect(tree).to_be_checked()
                    expect(undo_tree).to_be_checked()
                    expect(recursive).to_be_checked()
                    expect(dialog.get_by_label("B 站 · 允许递归处理目录")).to_be_disabled()
                if preview_patch(version) >= 20:
                    expect(purge).to_be_checked()
                    expect(purge_tree).to_be_checked()
                    expect(purge_recursive).to_be_checked()
                    expect(warning).not_to_be_checked()
                    expect(dialog.get_by_label("B 站 · 永久删除文件")).not_to_be_checked()
                dialog.get_by_role("button", name="主聊天 · 查看写入任务").click()
                expect(dialog).to_contain_text("当前授权下还没有写入任务")
                if preview_patch(version) >= 17:
                    # The actual empty owner endpoint above is separate from these
                    # synthetic in-flight, cancellation and recovery UI states.
                    endpoint = "**/api/local/project-tools/project-development/tasks"
                    actions = []

                    def task_response(route):
                        body = route.request.post_data_json
                        action = body["action"]
                        if body["caller"] != "station" or not body["revision"]:
                            return route.fulfill(status=409)
                        actions.append(action)
                        if action == "list":
                            return route.fulfill(json=dict(items=[dict(task_id="c"*64, recorded=False, at="2026-12-13T10:00:00Z")]))
                        if body["task_id"] != "c"*64:
                            return route.fulfill(status=409)
                        return route.fulfill(json=dict(operation="server_edit", effective_parameters=dict(path="报告.txt"),
                                                       state="failed" if action == "recover" else "in_progress_or_unknown",
                                                       cancel_requested=action == "cancel",
                                                       error_code="not_published" if action == "recover" else ""))

                    page.route(endpoint, task_response)
                    dialog.get_by_role("button", name="主聊天 · 查看写入任务").click()
                    dialog.get_by_role("button", name="查询结果", exact=True).click()
                    expect(dialog).to_contain_text("报告.txt")
                    dialog.get_by_role("button", name="请求取消").click()
                    expect(dialog).to_contain_text("已请求取消，请继续查询")
                    recover = dialog.get_by_role("button", name="核对中断")
                    expect(recover).to_be_disabled()
                    dialog.get_by_label("原工具进程已退出").check()
                    recover.click()
                    expect(dialog).to_contain_text("新内容未提交，原件已核对")
                    if actions != ["list", "status", "cancel", "recover"]:
                        raise RuntimeError("unexpected project controls")
                    page.unroute(endpoint, task_response)
                dialog.get_by_label("主聊天 · projects").uncheck()
                expect(create).to_be_disabled()
                expect(create).not_to_be_checked()
                if preview_patch(version) >= 18:
                    expect(recycle).not_to_be_checked()
                    expect(restore).not_to_be_checked()
                if preview_patch(version) >= 19:
                    expect(recursive).to_be_disabled()
                    expect(recursive).not_to_be_checked()
                if preview_patch(version) >= 20:
                    expect(purge).not_to_be_checked()
                    expect(purge_tree).not_to_be_checked()
                    expect(purge_recursive).not_to_be_checked()
            dialog.get_by_role("button", name="停用独立工具").click()
            expect(dialog).to_contain_text("未获调用授权")
            expect(dialog.get_by_label("主聊天 · projects")).not_to_be_checked()
            if preview_patch(version) >= 16:
                dialog.get_by_text("旧授权下的写入任务", exact=True).click()
                archive = dialog.get_by_role("button", name="主聊天 · 查看旧任务")
                archive.click()
                expect(dialog).to_contain_text("没有可核对的旧任务")
                audit_endpoint = "**/api/local/project-tools/project-development/tasks/history"
                reviewed = []

                def review_response(route):
                    body = route.request.post_data_json
                    action = body["action"]
                    if body["caller"] != "station" or not body["revision"]:
                        return route.fulfill(status=409)
                    reviewed.append(action)
                    if action == "list":
                        return route.fulfill(json=dict(items=[dict(task_id="e"*64, version=version,
                                                                  at="2026-12-13T12:00:00Z")]))
                    if body["task_id"] != "e"*64 or body.get("confirmation") != ("f"*64 if action == "cleanup" else None):
                        return route.fulfill(status=409)
                    preview = dict(bytes=37, removed=action == "cleanup")
                    if action == "preview":
                        preview["confirmation"] = "f"*64
                    return route.fulfill(json=dict(operation="server_write", path="旧报告.txt", state="partial",
                                                   segmented=True, cleanup=preview))

                page.route(audit_endpoint, review_response)
                archive.click()
                dialog.get_by_role("button", name="核对旧任务", exact=True).click()
                expect(dialog).to_contain_text("旧报告.txt")
                cleanup = dialog.get_by_role("button", name="确认清理暂存")
                expect(cleanup).to_be_disabled()
                expect(dialog.get_by_role("button", name="请求取消")).to_have_count(0)
                dialog.get_by_label("放弃这次传输的 37 字节暂存").check()
                cleanup.click()
                expect(dialog).to_contain_text("已清理旧暂存，项目文件保留")
                expect(cleanup).to_have_count(0)
                if reviewed != ["list", "preview", "cleanup"]:
                    raise RuntimeError("unexpected historical controls")
                page.unroute(audit_endpoint, review_response)
        page.locator("#tool-dialog-close").click()
        page.locator('[data-tool="example-echo"]').click()
        expect(dialog).to_contain_text("清单 SHA-256")
        dialog.get_by_role("button", name="授权并安装", exact=True).click()
        expect(dialog).to_contain_text("宿主已安装")
        expect(dialog.get_by_role("button", name="启用", exact=True)).to_have_count(1)
        page.locator("#tool-dialog-close").click()
        page.locator("#app-tools-tab").click()
        panel = page.locator("#app-tools-panel")
        expect(panel.get_by_text("列出公共工具", exact=False)).to_have_count(3)
        expect(panel.get_by_text("离线评论浏览", exact=False)).to_have_count(int(offline))
        expect(panel.get_by_role("button", name="打开工作台")).to_have_count(0)
        expect(panel.locator(".app-tool-capabilities")).to_have_count(0)
        if offline:
            verify_comment_download(browser, Path(__file__).resolve().parents[1] / "internal/stationui/static")
        browser.close()
    print("Edge UI OK: three previews, version-specific capabilities, no platform actions")


def verify_bilibili_registration(origin, *, mounted, enabled):
    """Check the real desktop endpoints and UI, using no platform account."""
    from playwright.sync_api import expect, sync_playwright

    with sync_playwright() as playwright:
        browser = playwright.chromium.launch(channel="msedge", headless=True)
        page = browser.new_page(viewport={"width": 1280, "height": 800})
        page.set_default_timeout(10000)
        page.route("**/*", lambda route: route.continue_() if route.request.url.startswith(origin + "/") else route.abort())
        page.goto(origin)
        for path in ["/workbench/bilibili", "/?workbench=bilibili", "/workbench/douyin"]:
            expected = 200 if mounted and "bilibili" in path else 404
            if page.request.get(origin + path).status != expected:
                raise RuntimeError("unexpected creator page availability at " + path)
        page.locator("#apps-tab").click()
        cards = page.locator("#apps-list")
        expect(cards.locator(".app-record")).to_have_count(3)
        expect(cards.locator("button.app-card-entry")).to_have_count(int(mounted))
        page.locator("#project-tools-tab").click()
        page.locator("#app-tools-tab").click()
        panel = page.locator("#app-tools-panel")
        expect(panel.locator(".app-tool-group")).to_have_count(3)
        expect(panel.locator(".app-tool-group button")).to_have_count(int(mounted))
        # A paused app retains its manifest. Its grant and power are independent.
        expect(panel.locator(".app-tool-capabilities")).to_have_count(int(mounted))
        if mounted:
            expect(panel.locator(".app-tool-capabilities")).to_contain_text("公开稿件")
            expect(panel.locator(".app-tool-capabilities")).not_to_contain_text("上传单个 MP4")
        if not mounted:
            expect(panel).to_contain_text("仅有源码副本")
        elif not enabled:
            expect(panel).to_contain_text("应用已暂停")
        browser.close()


def verify(previews, ui):
    ids = ("wechat", "bilibili", "douyin")
    tool = "project-development"
    with tempfile.TemporaryDirectory(prefix="ahs-availability-") as temporary:
        package = Path(temporary) / "临时 组合"
        binary = package / "data/main_setting/runtime/agent-home-station-server.exe"
        binary.parent.mkdir(parents=True)
        subprocess.run(["go", "build", "-trimpath", "-o", str(binary), "./cmd/agent-home-station"],
                       cwd=Path(__file__).resolve().parents[1], check=True)
        for relative in [Path("applications") / app for app in ids] + [Path("publictools") / tool]:
            shutil.copytree(previews / relative, package / relative)
        missing = [package / "applications/wechat/WeChat.exe", package / "publictools" / tool / "Tool.exe"]
        for path in missing:
            path.rename(path.with_suffix(".away"))
        data = Path(temporary) / "synthetic-data"
        password = secrets.token_hex(20)
        for repaired in (False, True):
            if repaired:
                for path in missing:
                    path.with_suffix(".away").rename(path)
            with serve(package, data, password, with_origin=True) as (request, origin):
                if not repaired:
                    request("/api/local/home", {"action": "initialize"})
                if not request("/api/local/home")["initialized"]:
                    raise RuntimeError("home did not initialize or persist")
                rows = request("/api/local/apps/catalog")["applications"]
                if {row["id"] for row in rows} != set(ids) or request("/api/apps")["items"]:
                    raise RuntimeError("unexpected application registration or catalog")
                for row in rows:
                    check_preview(row, repaired or row["id"] != "wechat", "tools.list")
                    if row["id"] == "bilibili":
                        offline = preview_patch(row["native"]["version"], 2) >= 0
                    if row["switch"] != "not_registered" or row["workbench_mounted"]:
                        raise RuntimeError("preview exposed a workbench")
                    if row["source_available"] or row["install_state"] != "not_installed":
                        raise RuntimeError("unexpected source checkout")
                tools = request("/api/local/project-tools")["tools"]
                check_preview(next(row for row in tools if row["id"] == tool), repaired, "project.digest")
                if any(row["installed"] or row["enabled"] or row["authorized"] for row in tools):
                    raise RuntimeError("unexpected host installation or grant")
                if ui and repaired:
                    template = Path(__file__).resolve().parents[1] / "templates/plugins/python-stdio"
                    shutil.copytree(template, package / "publictools/example-echo")
                    preview = next(row for row in tools if row["id"] == tool)
                    verify_ui(origin, offline, preview["native"]["capabilities"], preview["native"]["version"])
                    tools = request("/api/local/project-tools")["tools"]
                    echo = next(row for row in tools if row["id"] == "example-echo")
                    if not echo["installed"] or echo["enabled"]:
                        raise RuntimeError("expected an approved but disabled example tool")
                    # Move only disposable preview copies. Adding the verified legacy
                    # adapter at runtime must not grant it an execution path.
                    target = package / "applications/bilibili"
                    target.rename(Path(temporary) / "preview")
                    source = Path(__file__).resolve().parents[1] / "connected-apps/bilibili"
                    shutil.copytree(source, target)
                    verify_bilibili_registration(origin, mounted=False, enabled=False)
        if ui:
            with serve(package, data, password, with_origin=True) as (request, origin):
                if [app["id"] for app in request("/api/apps")["items"]] != ["bilibili"]:
                    raise RuntimeError("unexpected registration after restart")
                verify_bilibili_registration(origin, mounted=True, enabled=True)
                power = "/api/local/apps/bilibili/power"
                request(power, {"revision": request(power)["revision"], "enabled": False})
                verify_bilibili_registration(origin, mounted=True, enabled=False)
            print("Edge UI OK: source only, Bilibili registered, paused with owner controls")
    print("Windows component availability OK: missing files isolated, no automatic preview grants")


def check_preview(row, valid, operation):
    native = row["native"]
    if row["catalog_state"] != ("standalone" if valid else "invalid") or native["verified"] != valid:
        raise RuntimeError("incorrect preview state for " + row["id"])
    expected = [operation] if valid else []
    if valid and row["id"] == "bilibili" and preview_patch(native["version"], 2) >= 0:
        expected.append("bilibili.comments")
    patch = preview_patch(native.get("version"))
    if valid and row["id"] == "project-development" and patch >= 1:
        expected.extend(["server_status", "server_list", "server_read"])
        if patch >= 2:
            expected.append("server_search")
        if patch >= 7:
            expected.append("server_delete_preview")
        if patch >= 10:
            expected.append("server_copy_preview")
        if patch >= 3:
            expected.extend(["server_mkdir", "server_write", "server_edit"])
        if patch >= 6:
            expected.extend(["server_delete", "server_restore"])
        if patch >= 9:
            expected.append("server_copy")
        if patch >= 13:
            expected.extend(["server_rename", "server_move"])
        if patch >= 15:
            expected.extend(["server_windows_process", "server_process_read"])
    if native["station_authorized"] or native.get("capabilities", []) != expected:
        raise RuntimeError("incorrect capability or authorization for " + row["id"])


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--previews", required=True, type=Path)
    parser.add_argument("--ui", action="store_true", help="also verify the local UI in headless Edge")
    args = parser.parse_args()
    verify(args.previews.resolve(strict=True), args.ui)
