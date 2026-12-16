"""Exercise the existing rounds UI with a synthetic notification provider."""
import argparse
from pathlib import Path
import tempfile

from playwright.sync_api import expect, sync_playwright
from test_douyin_desktop import build, click, launch


def exercise(browser, root, exe, original, output):
    folder = root / "AgentHome/Workbenches/douyin/Library"
    log, mode = folder / "browser.log", folder / "scenario"
    grant = "允许同步互动通知并接受可能标为已读"
    with launch(browser, exe, root) as page:
        click(page, "执行回合")
        expect(page.get_by_role("button", name="同步通知")).to_be_disabled()
        click(page, "互动通知授权")
        click(page, "打开抖音登录")
        click(page, "确认登录并读取公开作品")
        page.get_by_label(grant).check()
        expect(page.get_by_label(grant)).to_be_enabled()
        expect(page.get_by_label("读取作品评论")).not_to_be_checked()
        if output:
            output.mkdir(exist_ok=True, parents=True)
            page.screenshot(path=output / "grant.png")
        before = log.read_bytes()
        click(page, "执行回合")
        expect(page.get_by_role("button", name="同步通知")).to_be_enabled()
        assert before == log.read_bytes()
        page.get_by_label("每批").select_option("2")
        click(page, "同步通知")
        expect(page.locator("body")).to_contain_text("后续页面暂不可用")
        expect(page.locator(".cw-round-row")).to_have_count(1)
        expect(page.locator(".cw-round-row")).to_contain_text("通知 2 条")
        mode.write_text("offline", "utf8")
        click(page, "继续读取")
        expect(page.locator("body")).to_contain_text("本机记录已保留")
        expect(page.locator(".cw-round-row")).to_have_count(1)
        before = log.read_bytes()
    with launch(browser, exe, root) as page:
        click(page, "执行回合")
        expect(page.locator(".cw-round-row")).to_have_count(1)
        assert before == log.read_bytes()
        mode.write_text("", "utf8")
        click(page, "继续读取")
        expect(page.locator(".cw-round-row")).to_have_count(2)
        expect(page.locator("body")).to_contain_text("本机共 3 条")
        expect(page.get_by_role("button", name="继续读取")).to_have_count(0)
        before = log.read_bytes()
    with launch(browser, original or exe, root) as page:
        click(page, "执行回合")
        rows = page.locator(".cw-round-row")
        expect(rows).to_have_count(2)
        click(page, "刷新")
        expect(page.get_by_text("已刷新", exact=True)).to_be_visible()
        page.locator(".cw-round-tools select").last.select_option("unknown")
        expect(rows).to_have_count(1)
        page.locator(".cw-round-tools select").last.select_option("")
        click(page, "按日查看")
        page.locator("input[type=date]").fill("2026-12-01")
        expect(rows).to_have_count(1)
        click(page, "全部日期")
        rows.filter(has_text="海边日记").click()
        expect(page.locator(".cw-round-details")).to_contain_text("880002")
        expect(page.locator("body")).not_to_contain_text("synthetic-private")
        if output:
            page.screenshot(path=output / "rounds.png")
        click(page, "查看作品评论")
        expect(page.locator(".cw-public-comments")).to_contain_text("开启评论读取")
        click(page, "执行回合")
        click(page, "互动通知授权")
        page.get_by_label(grant).uncheck()
        expect(page.get_by_label(grant)).to_be_enabled()
        click(page, "执行回合")
        expect(rows).to_have_count(0)
        expect(page.get_by_role("button", name="同步通知")).to_be_disabled()
        assert before == log.read_bytes()
    with launch(browser, exe, root) as page:
        mode.write_text("second", "utf8")
        click(page, "执行回合")
        click(page, "互动通知授权")
        click(page, "切换账号")
        click(page, "确认登录并读取公开作品")
        expect(page.get_by_label(grant)).not_to_be_checked()
        page.get_by_label(grant).check()
        expect(page.get_by_label(grant)).to_be_enabled()
        click(page, "执行回合")
        click(page, "同步通知")
        expect(page.locator("body")).to_contain_text("本机共 0 条")
        expect(page.locator(".cw-round-row")).to_have_count(0)
    print("PASS: isolated grants, manual reads, offline, resume, grouping, filters, revocation, account isolation")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--exe", type=Path)
    parser.add_argument("--output", type=Path)
    args = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="ahs-notice-") as base, sync_playwright() as pw:
        folder = Path(base)
        binary = build(folder)
        edge = pw.chromium.launch(channel="msedge", headless=True)
        try:
            exercise(edge, folder, binary, args.exe.resolve(strict=True) if args.exe else None, args.output)
        finally:
            edge.close()
