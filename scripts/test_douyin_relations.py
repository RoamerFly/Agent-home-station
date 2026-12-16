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
        mode.write_text("relations", "utf8")
        click(page, "执行回合")
        click(page, "互动通知授权")
        click(page, "打开抖音登录")
        click(page, "确认登录并读取公开作品")
        page.get_by_label(grant).check()
        expect(page.get_by_label(grant)).to_be_enabled()
        click(page, "执行回合")
        click(page, "同步通知")
        rows = page.locator(".cw-round-row")
        expect(rows).to_contain_text("通知 4 条")
        rows.click()
        expect(page.get_by_role("button", name="核对评论")).to_have_count(0)
        click(page, "互动通知授权")
        read = page.get_by_label("读取作品评论")
        read.check()
        expect(read).to_be_enabled()
        click(page, "执行回合")
        rows.click()
        cards = page.locator(".cw-round-details .cw-comment")
        bad = cards.filter(has_text="880004")
        expect(bad).to_contain_text("信息冲突")
        expect(bad.get_by_role("button")).to_have_count(0)
        for nid, result in [("880003", "未加载完整评论链"), ("880002", "直接回复我的楼中楼"), ("880001", "本人作品下的主评论")]:
            card = cards.filter(has_text=nid)
            click(card, "核对评论")
            expect(card).to_contain_text(result)
        child = cards.filter(has_text="880002")
        expect(child).to_contain_text("日落是在几点")
        expect(child).to_contain_text("傍晚六点左右")
        expect(child).to_contain_text("谢谢你的回复")
        before = log.read_bytes()
    with launch(browser, original or exe, root) as page:
        click(page, "执行回合")
        page.locator(".cw-round-row").click()
        panel = page.locator(".cw-round-details")
        expect(panel).to_contain_text("我的回复 · 傍晚六点左右")
        expect(panel).not_to_contain_text("synthetic-private")
        expect(panel.get_by_role("button", name="重新核对")).to_have_count(3)
        if output:
            output.mkdir(exist_ok=True, parents=True)
            page.screenshot(path=output / "relations.png")
        click(page, "互动通知授权")
        read = page.get_by_label("读取作品评论")
        read.uncheck()
        expect(read).to_be_enabled()
        click(page, "执行回合")
        page.locator(".cw-round-row").click()
        expect(panel).to_contain_text("开启评论读取")
        expect(panel).not_to_contain_text("傍晚六点左右")
        expect(panel.get_by_role("button", name="重新核对")).to_have_count(0)
        assert before == log.read_bytes()
    print("PASS: comment grant, list/detail, direct parent, unavailable, conflict, restart and revocation")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--exe", type=Path)
    parser.add_argument("--output", type=Path)
    args = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="ahs-relations-") as base, sync_playwright() as pw:
        folder = Path(base)
        binary = build(folder)
        edge = pw.chromium.launch(channel="msedge", headless=True)
        try:
            exercise(edge, folder, binary, args.exe.resolve(strict=True) if args.exe else None, args.output)
        finally:
            edge.close()
