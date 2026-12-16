"""Shared desktop chat with isolated account, synthetic browser snapshots and local model."""
import argparse
from http.server import ThreadingHTTPServer
import json
import os
from pathlib import Path
import secrets
import tempfile
import threading
from unittest.mock import patch

from playwright.sync_api import expect, sync_playwright
from test_bilibili_chat import Model, account, allow, build_station, click, launch, send, serve, setup
from test_douyin_ai import build, seed


class Chat(Model):
    def do_POST(self):
        data = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        self.server.calls.append((self.headers.get("Authorization"), data))
        last = data["messages"][-1]
        text = last["content"]

        def tool(name, **args):
            return {"tool_calls": [{"id": "call-test", "type": "function", "function": {
                "name": name, "arguments": json.dumps(args)}}]}

        message = {"content": "普通对话完成"}
        if text == "查作品和楼中楼":
            message = tool("douyin_works", page_size=37)
        elif text == "测试权限":
            message = tool("douyin_comments", work_id="7181234567890123456", cache_mode="sync")
        elif text == "等待切换":
            self.server.pending.set()
            self.server.release.wait(12)
            try:
                self.send_error(503)
            except ConnectionError:
                pass  # Switching sources also cancels the provider connection.
            return
        elif last["role"] == "tool":
            result = json.loads(text)
            assert result["local"]
            if "work_id" not in result:
                assert result["page_size"] == 37 and result["items"][0]["title"] == "海边日记 · 合成甲"
                assert not result["complete"] and result["returned"] == 1
                message = tool("douyin_comments", work_id=result["items"][0]["id"])
            elif "root" not in result:
                assert not result["complete"] and result["items"][0]["text"] == "这里是哪里？"
                message = tool("douyin_comments", work_id=result["work_id"], root=result["items"][0]["id"])
            else:
                assert result["root"]["text"] == "这里是哪里？" and "这是楼中楼内容" in result["items"][0]["text"]
                message = {"content": "在本机快照中查到楼中楼内容"}
        try:
            self.reply(dict(choices=[dict(message=message, finish_reason="tool_calls" if "tool_calls" in message else "stop")],
                            usage=dict(prompt_tokens=20, completion_tokens=8)))
        except (ConnectionError, OSError):
            pass


def check_tools(page, model, source):
    allow(page)
    start = len(model.calls)
    send(page, "查作品和楼中楼", "在本机快照中查到楼中楼内容")
    expect(page.locator(".cw-chat-log")).to_contain_text("本人作品、主评论、楼中楼")
    assert len(model.calls) == start + 4
    for auth, payload in model.calls[start:]:
        assert auth == "Bearer synthetic-" + source + "-value"
        role = payload["messages"][0]["content"]
        assert "抖音" in role and "哔哩哔哩" not in role and "应用合成角色" in role
        assert ("工作站合成角色" in role) == (source == "station")
        assert {tool["function"]["name"] for tool in payload["tools"]} == {"douyin_works", "douyin_comments"}
        assert not any(word in str(payload) for word in ("普通对话完成", "未登录消息", "独立历史", "synthetic-private", "不可见", "synthetic-station-value"))
    send(page, "接着聊", "普通对话完成")
    turns = model.calls[-1][1]["messages"]
    assert [t["role"] for t in turns] == ["system", "user", "assistant", "user"]
    assert "在本机快照中查到楼中楼内容" in str(turns) and "海边日记" not in str(turns)
    expect(page.locator(".cw-usage-table")).to_contain_text(
        ("工作站" if source == "station" else "独立") + " AI · 应用内聊天")


def exercise(browser, root, fixture, exe, package, model, output):
    endpoint = f"http://127.0.0.1:{model.server_port}/v1"
    with launch(browser, exe, root) as page:
        click(page, "角色及设置")
        page.locator("#endpoint").fill(endpoint)
        page.locator("#model").fill("local-fixture")
        page.locator("#credential").fill("synthetic-independent-value")
        page.locator("#role").fill("应用合成角色")
        click(page, "保存设置")
        send(page, "未登录消息", "普通对话完成")
        expect(page.get_by_role("button", name="读取本机作品")).to_be_disabled()
        assert "tools" not in model.calls[-1][1]
        expect(page.locator(".cw-usage-metrics dd").first).to_have_text("28")
    seed(browser, fixture, root)
    folder = root / "AgentHome/Workbenches/douyin/Library"
    log = folder / "browser.log"
    before = log.read_bytes()
    with launch(browser, exe, root) as page:
        send(page, "独立历史", "普通对话完成")
        assert "未登录消息" not in str(model.calls[-1]) and "tools" not in model.calls[-1][1]
        check_tools(page, model, "independent")
        expect(page.locator(".cw-usage-metrics dd").first).to_have_text("168")
        if output:
            output.mkdir(exist_ok=True, parents=True)
            page.screenshot(path=output / "chat.png")
        send(page, "测试权限")
        expect(page.locator(".cw-chat")).to_contain_text("仅可查询当前账号")
        assert log.read_bytes() == before
    with launch(browser, exe, root) as page:
        expect(page.locator(".cw-chat-log")).to_contain_text("独立历史")
        expect(page.locator(".cw-chat-log")).not_to_contain_text("楼中楼内容")
        allow(page)
        expect(page.locator(".cw-chat-log")).to_contain_text("在本机快照中查到楼中楼内容")
        with patch.dict(os.environ, LOCALAPPDATA=str(root)), serve(package, root / "工作站", secrets.token_hex(20)) as request:
            setup(request, endpoint)
            path = "/api/local/workbench-ai/douyin"
            assert request(path, dict(action="grant"))["active"]
            click(page, "角色及设置")
            page.locator("#source").select_option("station")
            page.locator("#inherit").check()
            click(page, "保存设置")
            expect(page.get_by_label("输入消息")).to_be_enabled()
            expect(page.locator(".cw-message")).to_have_count(0)
            check_tools(page, model, "station")
            assert not request(path, dict(action="revoke"))["active"]
            start = len(model.calls)
            send(page, "撤销后不能发送")
            expect(page.locator(".cw-chat")).to_contain_text("请先核对工作站连接和授权")
            assert len(model.calls) == start
            click(page, "历史会话")
            history = page.get_by_label("历史会话列表")
            with page.expect_request("**/chat-archive") as saved:
                history.get_by_role("button", name="工作站 AI").click()
            expect(page.get_by_label("历史会话内容")).to_contain_text("在本机快照中查到楼中楼内容")
            click(page, "返回当前对话")
            assert request(path, dict(action="grant"))["active"]
            click(page, "角色及设置")
            click(page, "保存设置")
            send(page, "等待切换")
            assert model.pending.wait(5)
            click(page, "角色及设置")
            page.locator("#source").select_option("independent")
            click(page, "保存设置")
            expect(page.get_by_label("输入消息")).to_be_enabled()
            model.release.set()
            send(page, "切换后", "普通对话完成")
            assert len(model.calls) == start + 2 and "工作站合成角色" not in str(model.calls[-1])
            assert len(model.calls[-1][1]["messages"]) == 2
        assert log.read_bytes() == before
        click(page, "账号与授权")
        page.get_by_label("读取作品评论").uncheck()
        expect(page.get_by_label("读取作品评论")).to_be_enabled()
        click(page, "总览与聊天")
        allow(page)
        send(page, "只有作品", "普通对话完成")
        assert [tool["function"]["name"] for tool in model.calls[-1][1]["tools"]] == ["douyin_works"]
        assert len(model.calls[-1][1]["messages"]) == 2 and log.read_bytes() == before
        req = saved.value
        body = req.post_data_json
        assert not body["account"]
    with launch(browser, fixture, root) as page:
        (folder / "scenario").write_text("second", "utf8")
        account(page)
        click(page, "切换账号")
        click(page, "确认登录并读取公开作品")
        expect(page.get_by_label("读取作品评论")).to_be_enabled()
        click(page, "总览与聊天")
        send(page, "第二个账号", "普通对话完成")
        assert len(model.calls[-1][1]["messages"]) == 2
        with page.expect_request("**/chat-archive") as current:
            click(page, "历史会话")
        new = current.value
        expect(page.get_by_label("历史会话列表").get_by_role("button")).to_have_count(1)
        for data in (body, {**new.post_data_json, "session": body["session"]}, {**new.post_data_json, "account": "合成甲"}):
            res = page.request.post(new.url, data=data, headers={"Origin": new.all_headers()["origin"],
                "X-Workbench": new.headers["x-workbench"]})
            assert res.status in (400, 409) and "楼中楼" not in res.text()


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--package", type=Path)
    parser.add_argument("--exe", type=Path)
    parser.add_argument("--output", type=Path)
    args = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="ahs-dy-chat-") as temp, sync_playwright() as pw:
        root = Path(temp)
        fixture = build(root)
        package = args.package.resolve(strict=True) if args.package else build_station(root)
        exe = args.exe.resolve(strict=True) if args.exe else fixture
        browser = pw.chromium.launch(channel="msedge", headless=True)
        with ThreadingHTTPServer(("127.0.0.1", 0), Chat) as model:
            model.calls, model.pending, model.release = [], threading.Event(), threading.Event()
            worker = threading.Thread(target=model.serve_forever, daemon=True)
            worker.start()
            try:
                exercise(browser, root, fixture, exe, package, model, args.output)
            finally:
                model.release.set()
                browser.close()
                model.shutdown()
                worker.join()
    print("PASS: Douyin chat, cache tools, roles, usage, archive, cancellation, account and source isolation")
