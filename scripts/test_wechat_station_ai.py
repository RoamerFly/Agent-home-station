"""Actual Windows station and WeChat workbench, synthetic native service and models."""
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
from test_bilibili_station_ai import Provider, setup, serve
from test_wechat_message_chain import Handler, Platform, compile_test, run, wait_for, FRIEND, KEY


def select(page, source, inherit=False):
    page.locator('.main-nav[data-section="wechat"]').click()
    page.locator('.subnav-link[data-section="provider"]').click()
    page.locator("#desktop-ai-source").select_option(source)
    role = page.locator("#desktop-ai-inherit")
    page.locator("#desktop-ai-character").set_checked(inherit)
    if source == "station":
        role.set_checked(inherit)
        page.locator("#desktop-ai-probe").click()
        expect(page.locator("#desktop-ai-result")).to_contain_text("station-fixture")
        expect(page.locator("#api-key")).to_be_hidden()
    else:
        expect(role).to_be_disabled()
        expect(role).not_to_be_checked()
    with page.expect_response(lambda res: res.url.endswith("/api/config") and res.request.method == "POST") as response:
        page.locator("#save-config").click()
    assert response.value.ok, response.value.text()[:120]
    assert "synthetic-station-value" not in response.value.text()
    result = response.value.json()
    assert result["desktop_ai"]["source"] == source and not result["enabled"]
    assert not result.get("api_key") and not result["desktop_ai"].get("grant")
    return result


def exercise(package, exe, root, browser, platform, model, output):
    def start(post):
        count = len(platform.polls)
        post("bot/start", {})
        wait_for(lambda: len(platform.polls) >= count + 2, "worker did not initialize")

    def first(page, get, post):
        cfg = get("config")
        cfg.update(private_enabled=True, direct_ids=[FRIEND], filehelper_enabled=False)
        cfg["behavior"].update(random_delay=False, quote_replies=False, recover_backlog=False)
        post("config", cfg)
        page.reload()
        expect(page.locator("#account-select")).to_be_visible()
        result = select(page, "station")
        assert not result["key_configured"] and not model.calls and not result["companion"]["enabled"]
        start(post)
        platform.incoming(FRIEND, "第一条站内文字")
        wait_for(lambda: len(platform.sends) == 1, "station reply")
        assert "工作站合成角色" not in str(model.calls)
        assert not platform.prompts
        result = select(page, "station", True)
        assert result["desktop_ai"]["inherit"] and result["companion"]["enabled"]
        page.screenshot(path=output / "model-source.png", animations="disabled")
        start(post)
        platform.incoming(FRIEND, "第二条站内文字")
        wait_for(lambda: len(platform.sends) == 2, "station role reply")
        auth, data = model.calls[-1]
        assert auth == "Bearer synthetic-station-value" and "工作站合成角色" in str(data)
        assert "第二条站内文字" in str(data) and "第一条站内文字" not in str(data)
        assert len(model.calls) == 2 and not platform.prompts
        post("bot/stop", {})

    def second(page, get, post):
        assert get("config")["desktop_ai"]["inherit"]
        start(post)
        model.hold = True
        platform.incoming(FRIEND, "授权收回")
        assert model.pending.wait(8)
        station.locator("#wechat-ai-revoke").click()
        expect(station.locator("#wechat-ai-grant")).to_be_visible()
        model.resume.set()
        wait_for(lambda: len(platform.polls) > previous + 3, "poll after revocation")
        post("bot/stop", {})
        assert not platform.prompts and len(platform.sends) == 2
        page.locator('.main-nav[data-section="wechat"]').click()
        page.locator('.subnav-link[data-section="provider"]').click()
        page.locator("#desktop-ai-probe").click()
        expect(page.locator("#desktop-ai-result")).to_contain_text("允许微信连接")
        select(page, "independent")
        cfg = get("config")
        cfg.update(provider="openai-compatible", base_url="https://workbench.invalid/v1", api_key=KEY, model="fixture")
        cfg["desktop_ai"]["inherit"] = True
        assert not post("config", cfg)["desktop_ai"]["inherit"]
        start(post)
        platform.incoming(FRIEND, "独立回复")
        wait_for(lambda: len(platform.sends) == 3, "independent reply")
        assert platform.prompts == ["独立回复"] and len(model.calls) == 3
        post("bot/stop", {})
        assert not platform.unhandled, platform.unhandled

    with serve(package, root / "工作站测试", secrets.token_hex(20), with_origin=True) as (request, origin):
        setup(request, f"http://127.0.0.1:{model.server_port}/v1")
        station = browser.new_page()
        station.goto(origin)
        station.locator("#settings-tab").click(timeout=10000)
        station.locator("#wechat-ai-grant").click(timeout=10000)
        expect(station.locator("#wechat-ai-revoke")).to_be_visible()
        run(exe, root, platform, browser, output, exercise=first)
        previous = len(platform.polls)
        run(exe, root, platform, browser, output, exercise=second)
        station.close()


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--output", required=True, type=Path)
    parser.add_argument("--package", type=Path)
    args = parser.parse_args()
    args.output.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(prefix="wechat-ai-") as folder, \
            ThreadingHTTPServer(("127.0.0.1", 0), Handler) as server, \
            ThreadingHTTPServer(("127.0.0.1", 0), Provider) as model, sync_playwright() as pw:
        root = Path(folder)
        package = args.package.resolve(strict=True) if args.package else build_station(root)
        server.platform = Platform()
        exe = compile_test(root, "http://127.0.0.1:" + str(server.server_port))
        model.calls, model.hold, model.retry = [], False, False
        model.pending, model.resume = threading.Event(), threading.Event()
        for service in (server, model):
            threading.Thread(target=service.serve_forever, daemon=True).start()
        browser = pw.chromium.launch(channel="msedge", headless=True)
        try:
            with patch.dict(os.environ, LOCALAPPDATA=folder):
                exercise(package, exe, root, browser, server.platform, model, args.output)
        finally:
            model.resume.set()
            browser.close()
            server.shutdown()
            model.shutdown()
    print("PASS: WeChat station text, optional persona, restart, revocation, independent reply")


if __name__ == "__main__":
    main()
