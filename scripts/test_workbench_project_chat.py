"""Isolated creator chat + real Tool.exe. All accounts and model replies are local fixtures."""
from hashlib import sha256
from http.server import ThreadingHTTPServer
import json
import argparse
import os
import secrets
from unittest.mock import patch
from test_bilibili_chat import build_station, serve, setup
from test_douyin_desktop import build as build_douyin
from pathlib import Path
import tempfile
import threading

from playwright.sync_api import expect, sync_playwright
from test_bilibili_chat import Model, send
from test_bilibili_library import account, click, connect, fixture_build, launch
from test_windows_component_tasks import build


class ProjectChat(Model):
    def do_POST(self):
        body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        self.server.calls.append(body)
        last = body["messages"][-1]
        text = last["content"]
        step = self.server.step
        message = {"content": "普通对话"}
        finish = "stop"
        if text == "处理样例" or last["role"] == "tool":
            if last["role"] == "tool":
                receipt = json.loads(text)
                self.server.results.append(receipt)
                if receipt.get("state") not in ("completed", "partial"):
                    self.reply(dict(choices=[dict(message={"content": "操作被拒绝"}, finish_reason="stop")]))
                    return
            if step < len(self.server.plan):
                name, arguments = self.server.plan[step]
                if name == "server_copy":
                    snapshot = self.server.results[-1]["result"]
                    arguments["resource_version"] = snapshot["resource_version"]
                    if "directory" in snapshot:
                        arguments.update(directory=snapshot["directory"], expected_sha256=snapshot["expected_sha256"])
                if name in ("server_copy_step","server_upload_step"):
                    last_result = self.server.results[-1]
                    arguments["task_id"] = last_result["tasks"][0]["task_id"] if "tasks" in last_result else last_result["task_id"]
                if name == "server_restore":
                    arguments["restore_id"] = self.server.results[-1]["task_id"]
                self.server.step += 1
                finish = "tool_calls"
                message = {"tool_calls": [{"id": "sample-" + str(step), "type": "function",
                           "function": {"name": name, "arguments": json.dumps(arguments)}}]}
            else:
                message = {"content": "项目操作已核对"}
        self.reply(dict(choices=[dict(message=message, finish_reason=finish)],
                        usage=dict(prompt_tokens=12, completion_tokens=6)))


def exercise(page, folder, model):
    target = folder / "样例"
    target.mkdir()
    file = target / "sample.txt"
    (target / "source").mkdir()
    (target / "source/demo.txt").write_bytes(b"fixture")
    old = sha256(b"sample").hexdigest()
    model.plan = [("server_write", {"path": file.name, "content": "sample"}),
                  ("server_read", {"path": file.name, "include_sha256": True}),
                  ("server_edit", {"path": file.name, "content": "updated", "expected_sha256": old}),
                  ("server_copy_preview", {"path": "source", "recursive": True}),
                  ("server_copy", {"source": "source", "path": "backup"})]
    click(page, "角色及设置")
    page.locator("#endpoint").fill(f"http://127.0.0.1:{model.server_port}/v1")
    page.locator("#model").fill("fixture")
    click(page, "保存设置")
    expect(page.locator("#endpoint")).not_to_be_visible()
    account(page)
    connect(page, "first", "101")
    click(page, "总览与聊天")
    project = page.get_by_role("button", name="项目文件", exact=True)
    expect(project).to_be_enabled()
    project.click()
    dialog = page.get_by_role("dialog", name="项目文件授权")
    dialog.get_by_label("项目目录").fill(str(target))
    for op in ("新建文件", "编辑文件", "复制目录", "允许处理非空目录及其内容"):
        dialog.get_by_label(op, exact=True).check()
    click(page, "确认授权")
    expect(project).to_have_attribute("aria-pressed", "true", timeout=12000)
    send(page, "处理样例", "项目操作已核对")
    assert file.read_bytes() == b"updated" and len(model.results) == 5
    assert (target / "backup/demo.txt").read_bytes() == b"fixture"
    assert model.results[1]["result"]["file_sha256"] == old
    names = {t["function"]["name"] for t in model.calls[0]["tools"]}
    assert names == {"server_status", "server_list", "server_search", "server_read", "server_write", "server_edit", "server_copy_preview", "server_copy", "server_copy_step", "server_upload_step", "server_staged_tasks"}
    assert str(target) not in json.dumps(model.calls, ensure_ascii=False)
    model.plan.extend([("server_copy_preview", {"path":"source","recursive":True}),
                       ("server_copy", {"source":"source","path":"resumed","page_entries":1})])
    model.plan.append(("server_write", dict(path="split.txt", content="ab", total_bytes=4,
                                           payload_sha256=sha256(b"abcd").hexdigest())))
    send(page, "处理样例")
    expect(page.locator(".cw-chat-log .assistant").filter(has_text="项目操作已核对")).to_have_count(2, timeout=20000)
    assert model.results[-1]["state"] == "partial" and not (target / "split.txt").exists()


def resumed(page, folder, model):
    target = folder / "样例"
    file = target / "sample.txt"
    click(page, "总览与聊天")
    project = page.get_by_role("button", name="项目文件", exact=True)
    project.click()
    dialog = page.get_by_role("dialog", name="项目文件授权")
    expect(dialog).to_contain_text("上次授权")
    click(page, "继续上次会话")
    expect(project).to_have_attribute("aria-pressed", "true")
    project.click()
    click(page, "操作记录")
    expect(dialog).to_contain_text("复制目录 · backup · 已完成")
    expect(dialog).to_contain_text(model.results[-1]["task_id"])
    click(page, "关闭")
    model.plan.extend([("server_staged_tasks", {"limit":1}),
                       ("server_upload_step", dict(action="append", content="cd")),
                       ("server_staged_tasks", {}),
                       ("server_copy_step",dict(action="continue_copy",page_entries=10)),
                       ("server_edit", dict(path=file.name, content="xx", expected_sha256=sha256(b"updated").hexdigest(),
                                            total_bytes=4, payload_sha256=sha256(b"xxxx").hexdigest()))])
    send(page, "处理样例")
    expect(page.locator(".cw-chat-log .assistant").filter(has_text="项目操作已核对")).to_have_count(3, timeout=20000)
    assert (target / "split.txt").read_bytes() == b"abcd" and file.read_bytes() == b"updated"
    assert (target / "resumed/demo.txt").read_bytes() == b"fixture"
    assert model.results[-5]["next_cursor"] and model.results[-3]["tasks"][0]["path"] == "resumed"
    assert model.results[-1]["state"] == "partial"
    project.click()
    click(page, "退出项目会话")
    tool = folder / "publictools" / "project-development"
    (tool / "plugin.json").rename(folder / "removed-descriptor.json")
    project.click()
    expect(dialog).to_contain_text(str(target))
    expect(dialog).to_contain_text("publictools")
    expect(dialog.get_by_role("button", name="继续上次会话")).to_have_count(0)
    click(page, "撤销授权")
    expect(dialog).not_to_be_visible()
    expect(project).to_have_attribute("aria-pressed", "false")
    project.click()
    click(page,"操作记录")
    staged=dialog.locator("details").filter(has_text="编辑文件 · sample.txt · 部分完成")
    staged.locator("summary").click()
    page.once("dialog",lambda d:d.accept())
    staged.get_by_text("核对撤权暂存").click()
    expect(staged).to_contain_text("暂存已清理")
    assert file.read_bytes()==b"updated"
    click(page,"关闭")
    project.click()
    click(page, "操作记录")
    expect(staged).to_contain_text("暂存已清理")
    expect(dialog.get_by_text("核对撤权暂存")).to_have_count(0)
    click(page, "关闭")
    send(page, "撤销后", "普通对话")
    assert "tools" not in model.calls[-1] and "updated" not in str(model.calls[-1])


def connected(page, folder, model):
    package = build_station(folder)
    target = folder / "资料"
    target.mkdir()
    content = b"synthetic"
    (target / "sample.txt").write_bytes(content)
    (target / "docs").mkdir()
    (target / "docs/note.txt").write_bytes(content)
    digest = sha256(content).hexdigest()
    model.plan = [("server_read", {"path": "sample.txt", "include_sha256": True}),
                  ("server_copy", {"source": "sample.txt", "path": "copy.txt", "expected_sha256": digest}),
                  ("server_delete", {"path": "copy.txt", "expected_sha256": digest}),
                  ("server_restore", {"path": "copy.txt", "expected_sha256": digest})]
    account(page)
    click(page, "打开抖音登录")
    click(page, "确认登录并读取公开作品")
    expect(page.get_by_label("读取作品评论")).to_be_visible()
    click(page, "总览与聊天")
    with patch.dict(os.environ, LOCALAPPDATA=str(folder)), serve(package, folder / "站点", secrets.token_hex(20)) as request:
        setup(request, f"http://127.0.0.1:{model.server_port}/v1")
        assert request("/api/local/workbench-ai/douyin", dict(action="grant"))["active"]
        click(page, "角色及设置")
        page.locator("#source").select_option("station")
        page.locator("#inherit").check()
        click(page, "保存设置")
        expect(page.get_by_label("输入消息")).to_be_enabled()
        click(page, "项目文件")
        dialog = page.get_by_role("dialog", name="项目文件授权")
        dialog.get_by_label("项目目录").fill(str(target))
        for op in ("复制文件", "回收文件", "恢复文件", "复制目录", "允许处理非空目录及其内容"):
            dialog.get_by_label(op, exact=True).check()
        click(page, "确认授权")
        expect(page.get_by_role("button", name="项目文件", exact=True)).to_have_attribute("aria-pressed", "true")
        send(page, "处理样例", "项目操作已核对")
        assert (target / "copy.txt").read_bytes() == content and len(model.results) == 4
        model.plan.extend([("server_copy_preview", {"path":"docs","recursive":True}),
                           ("server_copy", {"source":"docs","path":"backup","page_entries":1}),
                           ("server_copy_step", {"action":"continue_copy","page_entries":4})])
        send(page, "处理样例")
        expect(page.locator(".cw-chat-log .assistant").filter(has_text="项目操作已核对")).to_have_count(2, timeout=20000)
        assert model.results[5]["state"] == "partial" and (target / "backup/note.txt").read_bytes() == content
        assert "工作站合成角色" in model.calls[0]["messages"][0]["content"]
        click(page, "项目文件")
        click(page, "操作记录")
        expect(dialog.locator("details")).to_have_count(5)
        expect(dialog).to_contain_text("复制目录 · backup · 部分完成")
        expect(dialog).to_contain_text(model.results[2]["task_id"])
        click(page, "关闭")
        click(page, "项目文件")
        click(page, "撤销授权")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--douyin", action="store_true")
    options = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="ahs-project-chat-") as tmp, sync_playwright() as pw:
        folder = Path(tmp)
        exe = build_douyin(folder) if options.douyin else fixture_build(folder)
        (folder / "publictools").mkdir()
        build(folder / "publictools", "Tool", "project-development")
        browser = pw.chromium.launch(channel="msedge", headless=True)
        with ThreadingHTTPServer(("127.0.0.1", 0), ProjectChat) as server:
            server.calls, server.results, server.step = [], [], 0
            worker = threading.Thread(target=server.serve_forever, daemon=True)
            worker.start()
            try:
                with launch(browser, exe, folder) as page:
                    try:
                        (connected if options.douyin else exercise)(page, folder, server)
                    except Exception:
                        print("Fixture status:", page.locator(".cw-status").all_text_contents(),
                              "steps:", server.step, "receipts:", [r.get("state") for r in server.results])
                        raise
                if not options.douyin:
                    with launch(browser, exe, folder) as page:
                        resumed(page, folder, server)
            finally:
                server.shutdown()
                worker.join()
                browser.close()
    print("Project chat passed", "Douyin connected copy/recycle/restore/directory continuation/records" if options.douyin else "Bilibili independent restart/append/edit/revoke/staging cleanup")
