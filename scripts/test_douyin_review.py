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


from test_douyin_ai import seed


def exercise(browser, package, exe, fixture, root, model, output):
    endpoint = f"http://127.0.0.1:{model.server_port}/v1"
    with launch(browser, fixture, root) as page:
        click(page, "作品与发布")
        click(page, "账号与授权")
        grant = page.get_by_label("允许发送已确认的回复")
        grant.check()
        expect(grant).to_be_enabled()
    with serve(package, root / "工作站测试", secrets.token_hex(20), with_origin=True) as (request, origin):
        setup(request, endpoint)
        station = browser.new_page()
        station.goto(origin)
        station.locator("#settings-tab").click(timeout=10000)
        station.locator("#douyin-ai-grant").click()
        expect(station.locator("#douyin-ai-revoke")).to_be_visible()
        with launch(browser, exe, root) as page:
            page.on("dialog", lambda d: d.accept())
            click(page, "角色及设置")
            page.locator("#source").select_option("station")
            page.locator("#inherit").check()
            with page.expect_response("**/api/settings/save"):
                page.locator("#saveSettings").click()
            click(page, "作品与发布")
            model.hold = True
            click(page, "一键回复")
            expect(page.get_by_role("button", name="取消生成")).to_be_visible(timeout=10000)
            assert model.pending.wait(6)
            click(page, "取消生成")
            expect(page.locator(".cw-review-progress")).to_contain_text("已停止", timeout=10000)
            model.hold = False
            model.resume.set()
            click(page, "继续补写")
            expect(page.locator(".cw-review-progress")).to_contain_text("已保存 2 条", timeout=12000)
            assert len(model.calls) == 3
            for key, data in model.calls:
                assert key == "Bearer synthetic-station-value" and "工作站合成角色" in str(data)
                assert "author_1" not in str(data) and "proof" not in str(data)
            first = page.get_by_label("回复 夏天 的草稿")
            child = page.get_by_label("回复 旅人 的草稿")
            expect(first).to_have_value("station-fixture 建议")
            first.fill("保留人工修改")
            child.fill("")
            click(page, "保存全部修改")
            expect(page.locator(".cw-public-comments")).to_contain_text("审核修改已保存")
            click(page, "角色及设置")
            page.locator("#source").select_option("independent")
            page.locator("#endpoint").fill(endpoint)
            page.locator("#model").fill("independent-fixture")
            page.locator("#credential").fill("synthetic-independent-value")
            with page.expect_response("**/api/settings/save"):
                page.locator("#saveSettings").click()
            click(page, "作品与发布")
            expect(page.locator(".cw-review-progress")).to_contain_text("重新核对")
            click(page, "一键回复")
            expect(child).to_have_value("independent-fixture 建议", timeout=10000)
            expect(first).to_have_value("保留人工修改")
            assert len(model.calls) == 4 and "工作站合成角色" not in str(model.calls[-1])
            assert model.calls[-1][0] == "Bearer synthetic-independent-value"
            if output:
                output.mkdir(exist_ok=True, parents=True)
                page.screenshot(path=output / "review.png")
        station.close()
    with launch(browser, fixture, root) as page:
        click(page, "作品与发布")
        expect(page.get_by_label("回复 夏天 的草稿")).to_have_value("保留人工修改")
        select = page.get_by_label("加入本批")
        expect(select).to_have_count(2)
        select.first.check()
        click(page, "确认发送（1）")
        modal = page.get_by_role("dialog", name="核对发送内容")
        expect(modal).to_contain_text("保留人工修改")
        expect(modal).not_to_contain_text("independent-fixture")
        click(modal, "返回修改")
        select.last.check()
        click(page, "确认发送（2）")
        expect(modal).to_contain_text("independent-fixture 建议")
        click(modal, "确认发送到抖音")
        expect(page.locator(".cw-round-row")).to_contain_text("2 / 2", timeout=12000)
        expect(page.locator(".cw-round-details")).to_contain_text("保留人工修改")
    with launch(browser, exe, root) as page:
        click(page, "执行回合")
        expect(page.locator(".cw-round-row")).to_contain_text("2 / 2")
        page.locator(".cw-round-row").click()
        expect(page.locator(".cw-round-details")).to_contain_text("回复编号")
        if output:
            page.screenshot(path=output / "delivery.png")
        click(page, "查看作品评论")
        expect(page.locator(".cw-public-comments")).to_contain_text("已收到回复编号")
        expect(page.get_by_label("加入本批")).to_have_count(0)
        assert len(model.calls) == 4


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
                    exercise(browser, package, exe, fixture, root, model, args.output)
            finally:
                model.resume.set()
                browser.close()
                model.shutdown()
                worker.join()
    print("PASS: Douyin batch draft, cancellation, two AI sources, human editing, selection, confirmation, restart")
