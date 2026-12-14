"""Original creator chat, two Windows processes, synthetic platform and model."""
import argparse
from http.server import ThreadingHTTPServer
import json
import os
from pathlib import Path
import secrets
import subprocess
import tempfile
import threading
from unittest.mock import patch

from playwright.sync_api import expect, sync_playwright
from test_bilibili_library import Model, account, click, connect, fixture_build, launch
from test_bilibili_station_ai import setup, serve
from test_windows_component_tasks import SOURCE


class Chat(Model):
    def do_POST(self):
        body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        self.server.calls.append((self.headers["Authorization"], body))
        last = body["messages"][-1]
        text = last["content"]
        if text == "取消这一轮":
            self.server.pending.set()
            self.server.release.wait(15)
        message = {"content": "普通对话完成"}
        finish = "stop"

        def tool(name, **args):
            return {"tool_calls": [{"id": "test", "type": "function", "function": {
                "name": name, "arguments": json.dumps(args)}}]}

        if text == "查作品和楼中楼":
            finish, message = "tool_calls", tool("bilibili_videos", page_size=7)
        elif text == "越权测试":
            finish, message = "tool_calls", tool("bilibili_comments", bvid="BV1DEMO00001",
                                                   account_mid="202", cache_mode="sync")
        elif last["role"] == "tool":
            data = json.loads(text)
            if "bvid" not in data:
                assert data["page_size"] == 7 and data["items"][0]["title"] == "本机作品101"
                finish, message = "tool_calls", tool("bilibili_comments", bvid=data["items"][0]["bvid"])
            elif "root" not in data:
                assert data["items"][0]["text"] == "主评论101"
                finish, message = "tool_calls", tool("bilibili_comments", bvid=data["bvid"], root="101")
            else:
                assert data["items"][0]["text"] == "楼中楼101" and data["root"]["text"] == "主评论101"
                message = {"content": "快照中有楼中楼101"}
        try:
            self.reply(dict(choices=[dict(message=message, finish_reason=finish)],
                            usage=dict(prompt_tokens=20, completion_tokens=8)))
        except (ConnectionError, OSError):
            pass


def build_station(root):
    package = root / "临时工作站"
    binary = package / "data/main_setting/runtime/agent-home-station-server.exe"
    binary.parent.mkdir(parents=True)
    (package / "applications").mkdir()
    (package / "publictools").mkdir()
    subprocess.run(["go", "build", "-o", binary, "./cmd/agent-home-station"],
                   cwd=SOURCE, check=True, timeout=180)
    return package


def allow(page):
    page.once("dialog", lambda d: d.accept())
    click(page, "读取本机作品")
    expect(page.get_by_role("button", name="读取本机作品")).to_have_attribute("aria-pressed", "true")


def send(page, text, answer=None):
    box = page.get_by_label("输入消息")
    expect(box).to_be_enabled()
    box.fill(text)
    box.press("Enter")
    if answer:
        expect(page.locator(".cw-chat-log .assistant").last).to_contain_text(answer, timeout=12000)
        expect(box).to_have_value("")


def check_cache(page, root, model, source):
    allow(page)
    log = root / "reads.log"
    before = log.read_bytes()
    start = len(model.calls)
    send(page, "查作品和楼中楼", "快照中有楼中楼101")
    expect(page.locator(".cw-chat-log")).to_contain_text("已查询本机快照")
    assert log.read_bytes() == before
    calls = model.calls[start:]
    assert len(calls) == 4
    for key, data in calls:
        assert key == f"Bearer synthetic-{source}-value"
        assert ("工作站合成角色" in data["messages"][0]["content"]) == (source == "station")
        assert "应用合成角色" in data["messages"][0]["content"]
        assert "普通对话完成" not in str(data) and "独立历史" not in str(data)
        assert {t["function"]["name"] for t in data["tools"]} == {"bilibili_videos", "bilibili_comments", "bilibili_dynamics", "bilibili_dynamic_comments"}
        assert all(v not in str(data) for v in ["fixture-first", "fixture-csrf", "media/", "synthetic-station-value"])
    send(page, "接着聊", "普通对话完成")
    expect(page.locator(".cw-usage-table")).to_contain_text(
        ("工作站" if source == "station" else "独立") + " AI · 应用内聊天")
    expect(page.locator(".cw-usage-metrics dd").first).not_to_have_text("—")
    if source == "independent":
        expect(page.locator(".cw-usage-metrics dd").first).to_have_text("168")
    data = model.calls[-1][1]
    assert [m["role"] for m in data["messages"]] == ["system", "user", "assistant", "user"]
    assert "快照中有楼中楼101" in str(data)
    assert log.read_bytes() == before


def exercise(browser, root, exe, package, model):
    endpoint = f"http://127.0.0.1:{model.server_port}/v1"
    with launch(browser, exe, root) as page:
        click(page, "角色及设置")
        page.locator("#endpoint").fill(endpoint)
        page.locator("#model").fill("station-fixture")
        page.locator("#credential").fill("synthetic-independent-value")
        page.locator("#role").fill("应用合成角色")
        click(page, "保存设置")
        send(page, "未登录的原消息", "普通对话完成")
        assert "tools" not in model.calls[-1][1]
        expect(page.locator(".cw-usage-metrics dd").first).to_have_text("28")
        expect(page.get_by_role("button", name="读取本机作品")).to_be_disabled()
        account(page)
        connect(page, "first", "101")
        click(page, "作品与发布")
        click(page, "刷新作品")
        click(page, "刷新评论")
        expect(page.locator(".cw-comment")).to_have_count(1)
        click(page, "总览与聊天")
        send(page, "独立历史", "普通对话完成")
        assert "未登录的原消息" not in str(model.calls[-1])
        check_cache(page, root, model, "independent")
        before = (root / "reads.log").read_bytes()
        send(page, "越权测试")
        expect(page.locator(".cw-chat")).to_contain_text("仅可按工具定义")
        assert before == (root / "reads.log").read_bytes()
        send(page, "取消这一轮")
        assert model.pending.wait(6)
        click(page, "停止生成")
        expect(page.locator(".cw-chat")).to_contain_text("已停止生成")
        model.release.set()
        expect(page.get_by_label("输入消息")).to_have_value("取消这一轮")
    with launch(browser, exe, root) as page:
        expect(page.locator(".cw-chat-log")).to_contain_text("独立历史")
        expect(page.locator(".cw-chat-log")).not_to_contain_text("楼中楼101")
        allow(page)
        expect(page.locator(".cw-chat-log")).to_contain_text("快照中有楼中楼101")
        expect(page.locator(".cw-chat-log")).not_to_contain_text("取消这一轮")
        with patch.dict(os.environ, LOCALAPPDATA=str(root)), serve(package, root / "站点", secrets.token_hex(20)) as request:
            setup(request, endpoint)
            assert request("/api/local/workbench-ai", dict(action="grant"))["active"]
            click(page, "角色及设置")
            page.locator("#source").select_option("station")
            page.locator("#inherit").check()
            click(page, "保存设置")
            expect(page.get_by_label("输入消息")).to_be_enabled()
            expect(page.locator(".cw-message")).to_have_count(0)
            check_cache(page, root, model, "station")
            assert not request("/api/local/workbench-ai", dict(action="revoke"))["active"]
            start = len(model.calls)
            send(page, "撤销后不能发送")
            expect(page.locator(".cw-chat")).to_contain_text("请先核对工作站连接和授权")
            assert len(model.calls) == start
            click(page, "历史会话")
            history = page.get_by_label("历史会话列表")
            expect(history.get_by_role("button")).to_have_count(3)
            history.get_by_role("button", name="工作站 AI").click()
            transcript = page.get_by_label("历史会话内容")
            expect(transcript).to_contain_text("快照中有楼中楼101")
            expect(page.get_by_label("输入消息")).to_have_count(0)
            expect(page.get_by_role("button", name="发送", exact=True)).to_have_count(0)
            click(page, "会话列表")
            history.get_by_role("button", name="独立 AI").filter(has_text="仅对话").click()
            expect(transcript).to_contain_text("独立历史")
            expect(transcript).not_to_contain_text("快照中有楼中楼101")
            click(page, "返回当前对话")
            expect(page.get_by_label("输入消息")).to_have_value("撤销后不能发送")
            assert len(model.calls) == start
            click(page, "角色及设置")
            page.locator("#source").select_option("independent")
            click(page, "保存设置")
            page.get_by_label("输入消息").fill("未发送的输入")
            click(page, "历史会话")
            with page.expect_request("**/chat-archive") as stored:
                history.get_by_role("button", name="工作站 AI").click()
            req = stored.value
            expect(transcript).to_contain_text("快照中有楼中楼101")
            click(page, "返回当前对话")
            expect(page.get_by_label("输入消息")).to_have_value("未发送的输入")
            assert len(model.calls) == start
            send(page, "恢复独立对话", "普通对话完成")
            key, data = model.calls[-1]
            assert key == "Bearer synthetic-independent-value"
            assert len(data["messages"]) == 2 and "工作站合成角色" not in str(data)
            account(page)
            connect(page, "second", "202")
            click(page, "总览与聊天")
            send(page, "第二个账号", "普通对话完成")
            assert len(model.calls[-1][1]["messages"]) == 2
            expect(page.locator(".cw-chat-log")).not_to_contain_text("恢复独立对话")
            with page.expect_request("**/chat-archive") as fresh:
                click(page, "历史会话")
            expect(history.get_by_role("button")).to_have_count(1)
            for body in (req.post_data_json, {**fresh.value.post_data_json, "session": req.post_data_json["session"]}):
                reply = page.request.post(req.url, data=body, headers={"Origin": req.all_headers()["origin"],
                    "X-Workbench": req.headers["x-workbench"]})
                assert reply.status in (400, 409) and "楼中楼101" not in reply.text()
            history.get_by_role("button").click()
            expect(transcript).to_contain_text("第二个账号")
            expect(transcript).not_to_contain_text("楼中楼101")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--package", type=Path)
    args = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="ahs-chat-") as base, sync_playwright() as pw:
        folder = Path(base)
        station = args.package.resolve(strict=True) if args.package else build_station(folder)
        binary = fixture_build(folder)
        edge = pw.chromium.launch(channel="msedge", headless=True)
        with ThreadingHTTPServer(("127.0.0.1", 0), Chat) as server:
            server.calls, server.pending, server.release = [], threading.Event(), threading.Event()
            worker = threading.Thread(target=server.serve_forever, daemon=True)
            worker.start()
            try:
                exercise(edge, folder, binary, station, server)
            finally:
                server.release.set()
                server.shutdown()
                worker.join()
                edge.close()
    print("Chat OK: independent, station, native tools, isolation, cancel, history, revocation, accounts")
