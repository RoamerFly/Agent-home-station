"""Exercise four locally built Windows ZIPs together, without any platform login."""
import argparse
from contextlib import ExitStack, contextmanager
from http.server import ThreadingHTTPServer
import hashlib
import json
import os
from pathlib import Path
import secrets
import subprocess
import tempfile
import threading
from unittest.mock import patch
import zipfile

from playwright.sync_api import expect, sync_playwright
from test_bilibili_chat import send
from test_bilibili_library import click, launch
from test_bilibili_station_ai import Provider, serve, setup
from test_wechat_station_ai import select


@contextmanager
def wechat(browser, root):
    env = dict(SystemRoot=os.environ["SystemRoot"], PATH="", TEMP=str(root),
               USERPROFILE=str(root), LOCALAPPDATA=str(root))
    with subprocess.Popen([root / "wechat/WeChat.exe", "--desktop-stdio"], cwd=root, env=env,
                          stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                          creationflags=subprocess.CREATE_NO_WINDOW) as proc:
        page = browser.new_page(viewport={"width": 1440, "height": 920})
        page.set_default_timeout(8000)
        try:
            page.goto(proc.stdout.readline().decode().strip(), wait_until="commit")
            expect(page.locator("#account-select")).to_be_visible()
            yield page
        finally:
            page.context.close()
            proc.stdin.close()
            assert proc.wait(timeout=30) == 0


def configure(page, role, endpoint, inherit=False):
    click(page, "角色及设置")
    page.locator("#source").select_option("independent" if endpoint else "station")
    if endpoint:
        expect(page.locator("#inherit")).to_be_disabled()
        expect(page.locator("#inherit")).not_to_be_checked()
        page.locator("#endpoint").fill(endpoint)
        page.locator("#model").fill("station-fixture")
        page.locator("#credential").fill("synthetic-independent-value")
    else:
        page.locator("#inherit").set_checked(inherit)
    page.locator("#role").fill(role)
    with page.expect_response("**/api/settings/save") as response:
        click(page, "保存设置")
    assert response.value.ok and "synthetic-" not in response.value.text()
    expect(page.get_by_label("输入消息")).to_be_enabled()


def chat(page, model, role, source, inherit, marker):
    count = len(model.calls)
    # Both credentials intentionally select the same model name.
    send(page, marker, "station-fixture 建议")
    assert len(model.calls) == count + 1
    auth, payload = model.calls[-1]
    assert auth == "Bearer synthetic-" + source + "-value"
    messages = payload["messages"]
    assert marker in messages[-1]["content"]
    assert role in messages[0]["content"]
    assert ("工作站合成角色" in str(messages)) == inherit
    assert not payload.get("tools")
    return str(messages)


def verify_tool(root, marker):
    tool = root / "project-development/Tool.exe"
    if not tool.exists():
        return
    from test_windows_component_tasks import invoke
    data = marker.encode()
    (root / "输入 样例.bin").write_bytes(data)
    req = dict(protocol=1, task_id=marker, caller="local-owner", action="submit",
               tool="project-development", operation="project.digest", resources=["input"], parameters={})
    result = invoke(tool, root, req)
    assert result["state"] == "completed" and not result["reused"]
    assert result["artifacts"] == [dict(ref="input", bytes=len(data), sha256=hashlib.sha256(data).hexdigest())]


def exercise(browser, model, root):
    endpoint = f"http://127.0.0.1:{model.server_port}/v1"
    password = secrets.token_hex(20)
    with ExitStack() as server:
        request, origin = server.enter_context(serve(
            root / "AgentHomeStation", root / "测试站点", password, with_origin=True))
        setup(request, endpoint)
        station = browser.new_page()
        station.goto(origin)
        station.locator("#settings-tab").click(timeout=10000)
        for name in ("bili", "douyin", "wechat"):
            station.locator(f"#{name}-ai-grant").click(timeout=10000)
            expect(station.locator(f"#{name}-ai-revoke")).to_be_visible()
        for restart in (False, True):
            with ExitStack() as apps:
                bili_stack = apps.enter_context(ExitStack())
                dy_stack = apps.enter_context(ExitStack())
                wx_stack = apps.enter_context(ExitStack())
                bili = bili_stack.enter_context(launch(browser, root / "bilibili/Bilibili.exe", root))
                douyin = dy_stack.enter_context(launch(browser, root / "douyin/Douyin.exe", root))
                wx = wx_stack.enter_context(wechat(browser, root))
                if not restart:
                    configure(bili, "蓝窗角色", None, True)
                    configure(douyin, "黑窗角色", None, True)
                    assert select(wx, "station", True)["desktop_ai"]["inherit"]
                    assert not model.calls
                    chat(bili, model, "蓝窗角色", "station", True, "蓝窗第一条")
                    assert "蓝窗" not in chat(douyin, model, "黑窗角色", "station", True, "黑窗连接")
                    configure(douyin, "黑窗角色", endpoint)
                    local = chat(douyin, model, "黑窗角色", "independent", False, "黑窗第一条")
                    assert "蓝窗" not in local and "黑窗连接" not in local
                    continue
                for page, source in ((bili, "station"), (douyin, "independent")):
                    click(page, "角色及设置")
                    expect(page.locator("#source")).to_have_value(source)
                    expect(page.locator("#inherit")).to_be_checked(checked=source == "station")
                    click(page, "总览与聊天")
                wx.locator('.main-nav[data-section="wechat"]').click()
                wx.locator('.subnav-link[data-section="provider"]').click()
                expect(wx.locator("#desktop-ai-inherit")).to_be_checked()
                wx_stack.close()
                verify_tool(root, "wechat-off")
                station.locator("#bili-ai-revoke").click()
                expect(station.locator("#bili-ai-grant")).to_be_visible()
                send(bili, "撤权后这条不能发出")
                expect(bili.locator(".cw-chat")).to_contain_text("请先核对工作站连接和授权")
                assert "黑窗第一条" in chat(douyin, model, "黑窗角色", "independent", False, "黑窗第二条")
                wx = wx_stack.enter_context(wechat(browser, root))
                wx.locator('.main-nav[data-section="wechat"]').click()
                wx.locator('.subnav-link[data-section="provider"]').click()
                expect(wx.locator("#desktop-ai-inherit")).to_be_checked()
                wx.locator("#desktop-ai-probe").click()
                expect(wx.locator("#desktop-ai-result")).to_contain_text("已连接")
                assert len(model.calls) == 4
                expect(station.locator("#douyin-ai-revoke")).to_be_visible()
                configure(douyin, "黑窗角色", None)
                configure(bili, "蓝窗角色", endpoint)
                assert not select(wx, "independent")["desktop_ai"]["inherit"]
                a = chat(douyin, model, "黑窗角色", "station", False, "黑窗换源")
                b = chat(bili, model, "蓝窗角色", "independent", False, "蓝窗换源")
                assert "黑窗第一条" not in a and "黑窗第二条" not in a and "蓝窗" not in a
                assert "蓝窗第一条" not in b and "撤权后" not in b and "黑窗" not in b
                station.close()
                server.close()
                send(douyin, "断连不能回退到独立凭据")
                expect(douyin.locator(".cw-chat")).to_contain_text("请先核对工作站连接和授权")
                assert len(model.calls) == 6
                assert "蓝窗换源" in chat(bili, model, "蓝窗角色", "independent", False, "工作站退出后")
                expect(wx.locator("#desktop-ai-inherit")).to_be_disabled()
                verify_tool(root, "station-off")
                with serve(root / "AgentHomeStation", root / "测试站点", password) as restarted:
                    assert restarted("/api/local/home")["initialized"]
                    assert not restarted("/api/local/workbench-ai/douyin")["active"]
                    bili_stack.close()
                    verify_tool(root, "bili-off")
                    assert restarted("/api/local/workbench-ai/douyin", dict(action="grant"))["active"]
                    configure(douyin, "黑窗角色", None)
                    chat(douyin, model, "黑窗角色", "station", False, "工作站重启后")
                    bili = bili_stack.enter_context(launch(browser, root / "bilibili/Bilibili.exe", root))
                    dy_stack.close()
                    verify_tool(root, "douyin-off")
                    chat(bili, model, "蓝窗角色", "independent", False, "抖音退出后")
                    assert restarted("/api/local/workbench-ai", dict(action="grant"))["active"]
                    configure(bili, "蓝窗角色", None, False)
                    fresh = chat(bili, model, "蓝窗角色", "station", False, "蓝窗不继承")
                    assert "抖音退出后" not in fresh and "蓝窗换源" not in fresh
                    assert restarted("/api/local/workbench-ai/wechat", dict(action="grant"))["active"]
                    connected = select(wx, "station", False)["desktop_ai"]
                    assert connected["source"] == "station" and not connected["inherit"]
                    assert not select(wx, "independent")["desktop_ai"]["inherit"]
        assert len(model.calls) == 10


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    for name in ("station", "bilibili", "douyin", "wechat"):
        parser.add_argument("--" + name, required=True, type=Path)
    parser.add_argument("--project-development", type=Path)
    args = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="工作台 混用-") as tmp, \
            patch.dict(os.environ, LOCALAPPDATA=tmp), \
            ThreadingHTTPServer(("127.0.0.1", 0), Provider) as model, sync_playwright() as pw:
        root = Path(tmp)
        for name, path in vars(args).items():
            if path is None:
                continue
            name = name.replace("_", "-")
            folder = "AgentHomeStation" if name == "station" else name
            with zipfile.ZipFile(path) as z:
                assert all(n.startswith(folder + "/") and ".." not in n and "\\" not in n for n in z.namelist())
                z.extractall(root)
            if name != "station":
                meta = json.loads((root / name / ("plugin.json" if name == "project-development" else "app.json")).read_bytes())
                assert not meta["source_modified"]
                print(name, meta["version"], meta["source_revision"][:8])
        model.calls, model.hold = [], False
        threading.Thread(target=model.serve_forever, daemon=True).start()
        browser = pw.chromium.launch(channel="msedge", headless=True)
        try:
            exercise(browser, model, root)
        finally:
            browser.close()
            model.shutdown()
    print("PASS independent app exits, station restart, renewed grant, ten loopback calls")


if __name__ == "__main__":
    main()
