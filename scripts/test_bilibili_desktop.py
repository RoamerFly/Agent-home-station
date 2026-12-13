"""Build, move, and exercise the standalone Bilibili desktop with isolated Edge."""
import json
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import threading
import os
from pathlib import Path
import subprocess
import tempfile

from playwright.sync_api import expect, sync_playwright
from test_windows_component_tasks import build, verify_offline_comments


class Model(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def reply(self, payload):
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.end_headers()
        self.wfile.write(json.dumps(payload).encode())

    def do_GET(self):
        assert self.path == "/v1/models"
        self.reply(dict(data=[dict(id="test-model")]))

    def do_POST(self):
        assert self.path == "/v1/chat/completions"
        assert self.headers.get("Authorization") == "Bearer synthetic-offline-value"
        data = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        self.server.calls.append(data)
        self.reply(dict(choices=[dict(message=dict(content="模拟草稿"), finish_reason="stop")]))


def desktop(exe, root):
    with ThreadingHTTPServer(("127.0.0.1", 0), Model) as model:
        model.calls = []
        worker = threading.Thread(target=model.serve_forever, daemon=True)
        worker.start()
        try:
            exercise(exe, root, model, False)
            exercise(exe, root, model, True)
        finally:
            model.shutdown()
            worker.join()
        assert len(model.calls) == 1
        request, = model.calls
        system, message = request["messages"]
        assert request["model"] == "test-model" and "测试账号人设" in system["content"]
        selected = json.loads(message["content"])
        assert "五点半" in selected["message"] and "海边日出" in selected["root"]
        assert "人工" not in str(request)


def open_reply(page):
    page.locator(".cw-thread-actions button").first.click()
    page.locator(".cw-public-replies").get_by_role("button", name="回复", exact=True).first.click()
    expect(page.locator("#draft")).to_be_enabled()


def check_assistant(page, model, restart):
    open_reply(page)
    expect(page.locator("#to")).to_contain_text("山间放映室")
    expect(page.locator("#draft")).to_be_enabled()
    if restart:
        expect(page.locator("#draft")).to_have_value("人工核对后的草稿")
        expect(page.locator("#providerLabel")).to_contain_text("test-model")
        with page.expect_response("**/api/generations") as response:
            page.get_by_role("button", name="执行回合").click()
        row, = response.value.json()
        assert row["source"] == "independent" and row["state"] == "generated"
        assert row["meter"]["attempts"] == 1 and row["meter"]["reported"] == 0
        expect(page.locator(".cw-round-list")).to_contain_text("用量未知")
        page.locator("#settingsButton").click()
        expect(page.locator("#credential")).to_have_value("")
        expect(page.locator("#role")).to_have_value("测试账号人设")
        page.once("dialog", lambda dialog: dialog.accept())
        page.locator("#forget").click()
        expect(page.locator("#settingsStatus")).to_contain_text("已清除")
        page.locator("#closeSettings").click()
        return
    page.locator("#settingsButton").click()
    page.locator("#endpoint").fill(f"http://127.0.0.1:{model.server_port}/v1")
    page.locator("#model").fill("test-model")
    page.locator("#role").fill("测试账号人设")
    page.locator("#credential").fill("synthetic-offline-value")
    page.locator("#probe").click()
    expect(page.locator("#settingsStatus")).to_contain_text("连接成功")
    assert not model.calls
    page.locator("#saveSettings").click()
    expect(page.locator("#providerLabel")).to_contain_text("test-model")
    page.locator("#draft").fill("人工编辑中")
    page.locator("#generate").click()
    expect(page.locator("#suggestion")).to_have_text("模拟草稿")
    expect(page.locator("#draft")).to_have_value("人工编辑中")
    page.once("dialog", lambda dialog: dialog.accept())
    page.locator("#accept").click()
    expect(page.locator("#draft")).to_have_value("模拟草稿")
    page.locator("#draft").fill("人工核对后的草稿")
    page.locator("#saveDraft").click()
    expect(page.locator("#draftStatus")).to_have_text("已保存到本机")
    page.locator(".cw-comment-entry").first.get_by_role("button", name="回复", exact=True).click()
    expect(page.locator("#draft")).to_be_enabled()
    expect(page.locator("#draft")).to_have_value("")


def exercise(exe, root, model, restart):
    env = dict(SystemRoot=os.environ["SystemRoot"], PATH="", TEMP=str(root), USERPROFILE=str(root), LOCALAPPDATA=str(root))
    with subprocess.Popen([exe, "--desktop-stdio"], cwd=root, env=env, stdin=subprocess.PIPE,
                          stdout=subprocess.PIPE, creationflags=subprocess.CREATE_NO_WINDOW) as process:
        try:
            url = process.stdout.readline().decode().strip()
            assert url.startswith("http://127.0.0.1:") and "/#" in url
            with sync_playwright() as playwright:
                browser = playwright.chromium.launch(channel="msedge", headless=True)
                page = browser.new_page(viewport={"width": 1080, "height": 720})
                errors = []
                page.on("pageerror", lambda err: errors.append(str(err)))
                page.on("request", lambda req: errors.append("external request") if not req.url.startswith(url.split("#")[0]) else None)
                page.goto(url)
                page.set_default_timeout(6000)
                expect(page.locator(".cw-nav")).to_have_text(["总览与聊天", "执行回合", "作品与发布", "角色及设置"])
                expect(page.locator(".cw-usage-board")).to_be_visible()
                static = Path(__file__).resolve().parents[1] / "internal/stationui/static"
                for asset in ("creator-workbench.html", "creator-workbench.css", "creator-workbench.js"):
                    path = "/" if asset.endswith(".html") else "/assets/" + asset
                    assert page.request.get(url.split("/#")[0] + path).body() == (static / asset).read_bytes()
                page.get_by_role("button", name="查看示例").click()
                expect(page.locator(".cw-public-comment-list article")).to_have_count(3)
                page.get_by_label("评论排序").select_option("hot")
                expect(page.locator(".cw-comment").first).to_contain_text("长镜头")
                page.get_by_label("评论排序").select_option("time")
                expect(page.locator(".cw-comment").first).to_contain_text("海边日出")
                page.locator("#size").fill("1")
                page.locator("#size").blur()
                expect(page.locator(".cw-public-comment-list article")).to_have_count(1)
                page.locator(".cw-public-comment-list").get_by_role("button", name="加载更多").click()
                expect(page.locator(".cw-public-comment-list article")).to_have_count(2)
                page.locator(".cw-thread-actions button").first.click()
                page.locator(".cw-public-replies").get_by_role("button", name="加载更多").click()
                expect(page.locator(".cw-public-replies")).to_contain_text("谢谢")
                sample = root / "测试 快照.json"
                sample.write_text(json.dumps(dict(version=1, application="bilibili", bvid="BV1GJ411x7h7",
                    synced_at=123, comments=[dict(id="123", author="作者", message="<b>测试</b>")])), "utf8")
                page.locator("#pick").set_input_files(sample)
                expect(page.locator(".cw-public-work-title")).to_have_text("BV1GJ411x7h7")
                expect(page.locator(".cw-public-comment-body > p").first).to_have_text("<b>测试</b>")
                bad = root / "损坏.json"
                bad.write_text("{}", "utf8")
                page.locator("#pick").set_input_files(bad)
                expect(page.get_by_role("alert")).to_contain_text("有效")
                expect(page.locator(".cw-public-comment-body > p").first).to_have_text("<b>测试</b>")
                page.set_viewport_size({"width": 780, "height": 580})
                page.get_by_role("button", name="关闭文件").click()
                expect(page.locator(".cw-work-row")).to_have_count(1)
                page.reload()
                page.locator("#demo").click()
                expect(page.locator(".cw-public-comment-list article")).to_have_count(3)
                check_assistant(page, model, restart)
                assert not errors, errors
                browser.close()
            assert process.wait(timeout=15) == 0
        finally:
            if process.poll() is None:
                process.stdin.close()
                process.wait(timeout=10)


def main():
    with tempfile.TemporaryDirectory(prefix="ahs-bili-") as temp:
        root = Path(temp)
        exe = build(root, "Application", "bilibili")
        dest = root / "独立工作台 测试"
        exe.parent.rename(dest)
        exe = dest / exe.name
        verify_offline_comments(exe, "bilibili", root)
        desktop(exe, root)
        print("Standalone Bilibili CLI and Edge desktop passed")


if __name__ == "__main__":
    main()
