"""Isolated Windows station + Douyin, synthetic platform snapshots and loopback model."""
import argparse
from contextlib import ExitStack
from http.server import ThreadingHTTPServer
import os
from pathlib import Path
import secrets
import tempfile
import threading
import time
from unittest.mock import patch

from playwright.sync_api import expect, sync_playwright
from test_bilibili_chat import build_station
from test_bilibili_library import click, launch
from test_bilibili_station_ai import Provider, setup, serve
from test_douyin_desktop import build


def grant_access(page, root):
    folder = root / "AgentHome/Workbenches/douyin/Library"
    (folder / "scenario").write_text("relations", "utf8")
    click(page, "执行回合")
    click(page, "互动通知授权")
    click(page, "打开抖音登录")
    click(page, "确认登录并读取公开作品")
    for label in ["读取作品评论", "允许发送已确认的回复", "允许同步互动通知并接受可能标为已读"]:
        control = page.get_by_label(label)
        control.check()
        expect(control).to_be_enabled()
        expect(control).to_be_checked()
    return folder


def configure(page, endpoint, source, inherit=True):
    click(page, "角色及设置")
    page.locator("#source").select_option(source)
    if source == "station":
        page.locator("#inherit").set_checked(inherit)
    else:
        page.locator("#endpoint").fill(endpoint)
        page.locator("#model").fill("independent-fixture")
        page.locator("#credential").fill("synthetic-independent-value")
    with page.expect_response("**/api/settings/save") as result:
        page.locator("#saveSettings").click()
    assert result.value.ok


def start(page, source, inherit):
    click(page, "作品与发布")
    control = page.get_by_role("button", name="自动回复", exact=True)
    expect(control).to_be_enabled()
    expect(page.get_by_role("button", name="自动点赞", exact=True)).to_be_disabled()
    prompts = []
    page.once("dialog", lambda d: (prompts.append(d.message), d.dismiss()))
    control.click()
    expect(control).to_be_enabled()
    expect(control).to_have_attribute("aria-pressed", "false")
    page.once("dialog", lambda d: (prompts.append(d.message), d.accept()))
    control.click()
    expect(control).to_have_attribute("aria-pressed", "true")
    assert len(prompts) == 2 and prompts[0] == prompts[1]
    assert all(v in prompts[0] for v in (source + "-fixture", "费用", "公开发送", "标为已读"))
    assert ("继承工作站人格" in prompts[0]) == inherit


def sync(page, folder):
    time.sleep(1.1)
    (folder / "new-notices").touch()
    click(page, "执行回合")
    click(page, "同步通知")
    expect(page.locator(".cw-round-row")).to_contain_text("通知 4 条")


def exercise(browser, package, exe, fixture, root, model, output):
    endpoint = f"http://127.0.0.1:{model.server_port}/v1"
    for source in ("station", "plain", "independent", "offline", "revoke", "switch"):
        cache = root / source
        cache.mkdir()
        mode = "independent" if source in ("independent", "switch") else "station"
        inherit = mode == "station" and source != "plain"
        stopped = source in ("offline", "revoke", "switch")
        model.calls.clear()
        model.pending.clear()
        model.resume.clear()
        model.hold = source in ("revoke", "switch")
        with patch.dict(os.environ, LOCALAPPDATA=str(cache)):
            with ExitStack() as services:
                request, origin = services.enter_context(
                    serve(package, cache / "工作站测试", secrets.token_hex(20), with_origin=True))
                setup(request, endpoint)
                station = browser.new_page()
                station.goto(origin)
                station.locator("#settings-tab").click(timeout=10000)
                station.locator("#douyin-ai-grant").click()
                expect(station.locator("#douyin-ai-revoke")).to_be_visible()
                with launch(browser, fixture, cache) as page:
                    folder = grant_access(page, cache)
                    if source == "independent":
                        services.close()
                    configure(page, endpoint, mode, inherit)
                    start(page, mode, inherit)
                    if source == "offline":
                        services.close()
                    assert not model.calls
                    sync(page, folder)
                    if source == "revoke":
                        assert model.pending.wait(6)
                        station.locator("#douyin-ai-revoke").click()
                        expect(station.locator("#douyin-ai-grant")).to_be_visible()
                        model.resume.set()
                    if source == "switch":
                        assert model.pending.wait(6)
                        configure(page, endpoint, "station")
                        model.resume.set()
                    click(page, "作品与发布")
                    if stopped:
                        expect(page.get_by_role("button", name="自动回复", exact=True)).to_have_attribute("aria-pressed", "false", timeout=12000)
                        expect(page.locator("[data-auto-status]")).to_contain_text("自动回复已停止")
                        assert len(model.calls) == (0 if source == "offline" else 1)
                    else:
                        expect(page.locator("[data-auto-status]")).to_contain_text("累计回复 2 条", timeout=16000)
                        assert len(model.calls) == 2
                        assert "傍晚六点左右" in str(model.calls[1]) and "谢谢你的回复" in str(model.calls[1])
                        click(page, "角色及设置")
                        expect(page.get_by_role("switch", name="评论自动回复")).to_be_checked()
                    for key, data in model.calls:
                        assert key == "Bearer synthetic-" + mode + "-value"
                        assert ("工作站合成角色" in str(data)) == inherit
                        assert not any(x in str(data) for x in ("author_1", "proof", "880001", "synthetic-private"))
                    before = (folder / "browser.log").read_bytes()
                station.close()
            with launch(browser, exe, cache) as page:
                click(page, "作品与发布")
                control = page.get_by_role("button", name="自动回复", exact=True)
                expect(control).to_be_enabled()
                expect(control).to_have_attribute("aria-pressed", "false")
                click(page, "执行回合")
                page.locator(".cw-round-row").click()
                panel = page.locator(".cw-round-details")
                if stopped:
                    expect(panel).not_to_contain_text("回复编号")
                    expect(panel).not_to_contain_text("-fixture 建议")
                    assert not list(folder.glob("interactions-*"))
                else:
                    for reply_id in ("9400", "877000001"):
                        expect(panel).to_contain_text("回复编号 " + reply_id)
                    expect(panel).to_contain_text(mode + "-fixture 建议")
                    if output:
                        output.mkdir(exist_ok=True, parents=True)
                        page.screenshot(path=output / ("reply-" + source + ".png"))
                assert (folder / "browser.log").read_bytes() == before
        print("PASS:", source, flush=True)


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
        with ThreadingHTTPServer(("127.0.0.1", 0), Provider) as model:
            model.calls, model.hold, model.retry = [], False, False
            model.pending, model.resume = threading.Event(), threading.Event()
            worker = threading.Thread(target=model.serve_forever, daemon=True)
            worker.start()
            try:
                with patch.dict(os.environ, LOCALAPPDATA=temp):
                    exercise(browser, package, exe, fixture, root, model, args.output)
            finally:
                model.resume.set()
                browser.close()
                model.shutdown()
                worker.join()
    print("PASS: Douyin automatic replies, approval, two sources, inherited persona, revocation, switch, restart")
