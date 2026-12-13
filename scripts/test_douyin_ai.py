"""Isolated Windows station + Douyin, synthetic platform snapshots and loopback model."""
import argparse
from http.server import ThreadingHTTPServer
import os
from pathlib import Path
import secrets
import tempfile
import threading
from unittest.mock import patch

from playwright.sync_api import expect, sync_playwright
from test_bilibili_chat import build_station
from test_bilibili_library import click, launch
from test_bilibili_station_ai import Provider, setup, serve
from test_douyin_desktop import build


def seed(browser, exe, root):
    with launch(browser, exe, root) as page:
        click(page, "角色及设置")
        click(page, "管理账号与授权")
        click(page, "打开抖音登录")
        click(page, "确认登录并读取公开作品")
        page.get_by_label("读取作品评论").check()
        expect(page.get_by_label("读取作品评论")).to_be_enabled()
        click(page, "作品与发布")
        click(page, "刷新评论")
        click(page, "查看回复")
        click(page, "刷新回复")
        expect(page.locator(".cw-public-replies")).to_contain_text("这是楼中楼内容")


def editor(page):
    click(page, "作品与发布")
    click(page, "查看回复")
    click(page.locator(".cw-public-replies"), "回复")
    expect(page.locator("#draft")).to_be_enabled()
    expect(page.locator("#sendDraft")).to_be_hidden()


def save(page, text):
    page.locator("#draft").fill(text)
    page.locator("#saveDraft").click()
    expect(page.locator("#draftStatus")).to_have_text("已保存到本机")


def generate(page, model, source, inherit):
    count = len(model.calls)
    page.locator("#generate").click()
    expect(page.locator("#suggestion")).to_have_text(source + "-fixture 建议")
    assert len(model.calls) == count + 1
    auth, data = model.calls[-1]
    assert auth == "Bearer synthetic-" + source + "-value"
    role, text = [m["content"] for m in data["messages"]]
    assert "抖音" in role and "应用合成角色" in role and "哔哩哔哩" not in role
    assert ("工作站合成角色" in role) == inherit
    assert "这里是哪里" in text and "这是楼中楼内容" in text
    assert "本机手写" not in str(data) and "建议改稿" not in str(data)


def exercise(browser, package, exe, root, model, output):
    endpoint = f"http://127.0.0.1:{model.server_port}/v1"
    with serve(package, root / "工作站测试", secrets.token_hex(20), with_origin=True) as (request, origin):
        setup(request, endpoint)
        station = browser.new_page()
        station.goto(origin)
        station.locator("#settings-tab").click(timeout=10000)
        station.locator("#bili-ai-grant").click(timeout=10000)
        expect(station.locator("#bili-ai-revoke")).to_be_visible()
        with launch(browser, exe, root) as page:
            editor(page)
            save(page, "本机手写")
            click(page, "角色及设置")
            page.locator("#source").select_option("station")
            page.locator("#role").fill("应用合成角色")
            page.locator("#saveSettings").click()
            expect(page.locator("#settingsStatus")).to_contain_text("未连接")
            station.locator("#douyin-ai-grant").click()
            expect(station.locator("#douyin-ai-revoke")).to_be_visible()
            page.locator("#probe").click()
            expect(page.locator("#settingsStatus")).to_contain_text("station-fixture")
            assert not model.calls
            with page.expect_response("**/api/settings/save") as response:
                page.locator("#saveSettings").click()
            assert "synthetic-station-value" not in response.value.text()
            generate(page, model, "station", False)
            click(page, "角色及设置")
            page.locator("#inherit").check()
            page.locator("#saveSettings").click()
            expect(page.locator("#proposal")).to_be_hidden()
            generate(page, model, "station", True)
            expect(page.locator("#draft")).to_have_value("本机手写")
            if output:
                output.mkdir(exist_ok=True, parents=True)
                page.locator("#editor").scroll_into_view_if_needed()
                page.screenshot(path=output / "reply.png")
            page.once("dialog", lambda d: d.accept())
            page.locator("#accept").click()
            expect(page.locator("#draft")).to_have_value("station-fixture 建议")
            save(page, "建议改稿")
            model.hold = True
            page.locator("#generate").click()
            assert model.pending.wait(5)
            station.locator("#douyin-ai-revoke").click()
            expect(station.locator("#douyin-ai-grant")).to_be_visible()
            expect(page.locator("#draftStatus")).to_contain_text("未连接")
            expect(page.locator("#proposal")).to_be_hidden()
            expect(page.locator("#draft")).to_have_value("建议改稿")
            assert request("/api/local/workbench-ai")["active"]
            assert len(model.calls) == 3
            model.hold = False
            model.resume.set()
        station.close()
    with launch(browser, exe, root) as page:
        editor(page)
        expect(page.locator("#draft")).to_have_value("建议改稿")
        expect(page.locator("#providerLabel")).to_contain_text("已断开")
        click(page, "角色及设置")
        expect(page.locator("#inherit")).to_be_checked()
        page.locator("#source").select_option("independent")
        expect(page.locator("#inherit")).to_be_disabled()
        expect(page.locator("#inherit")).not_to_be_checked()
        page.locator("#endpoint").fill(endpoint)
        page.locator("#model").fill("independent-fixture")
        page.locator("#credential").fill("synthetic-independent-value")
        if output:
            page.screenshot(path=output / "settings.png")
        page.locator("#saveSettings").click()
        generate(page, model, "independent", False)
        expect(page.locator("#draft")).to_have_value("建议改稿")
    with launch(browser, exe, root) as page:
        editor(page)
        expect(page.locator("#draft")).to_have_value("建议改稿")
        generate(page, model, "independent", False)
        expect(page.locator(".cw-work-usage")).to_contain_text("148 Token")
        click(page, "总览与聊天")
        board = page.locator(".cw-usage-board")
        with page.expect_response("**/api/usage") as response:
            board.get_by_label("全部").check()
        assert all(set(row) == {"source", "started", "work", "meter"} and
                   not ({"persona_version", "station_revision"} & row["meter"].keys()) for row in response.value.json())
        expect(board.locator("dd").first).to_have_text("148")
        board.locator("summary").click()
        expect(board).to_contain_text("工作站 AI · 评论回复")
        expect(board).to_contain_text("独立 AI · 评论回复")
        assert len(model.calls) == 5


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--package", type=Path)
    parser.add_argument("--exe", type=Path)
    parser.add_argument("--output", type=Path)
    args = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="ahs-douyin-ai-") as temp, sync_playwright() as pw:
        root = Path(temp)
        fixture = build(root)
        package = args.package.resolve(strict=True) if args.package else build_station(root)
        exe = args.exe.resolve(strict=True) if args.exe else fixture
        browser = pw.chromium.launch(channel="msedge", headless=True)
        seed(browser, fixture, root)
        with ThreadingHTTPServer(("127.0.0.1", 0), Provider) as model:
            model.calls, model.hold, model.retry = [], False, False
            model.pending, model.resume = threading.Event(), threading.Event()
            worker = threading.Thread(target=model.serve_forever, daemon=True)
            worker.start()
            try:
                with patch.dict(os.environ, LOCALAPPDATA=temp):
                    exercise(browser, package, exe, root, model, args.output)
            finally:
                model.resume.set()
                browser.close()
                model.shutdown()
                worker.join()
    print("PASS: separate grants, roles, draft, revocation, switch, restart and offline independent model")
