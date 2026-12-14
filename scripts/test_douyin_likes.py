"""Synthetic platform only. Exercise actual desktop batch likes with no AI or notification grant."""
import argparse
from pathlib import Path
import tempfile

from playwright.sync_api import expect, sync_playwright
from test_douyin_desktop import build, click, launch


def exercise(browser, root, exe, original, output):
    folder = root / "AgentHome/Workbenches/douyin/Library"
    log, mode = folder / "browser.log", folder / "scenario"
    grants = ("读取作品评论", "允许点赞和取消点赞")
    with launch(browser, exe, root) as page:
        click(page, "角色及设置")
        click(page, "管理账号与授权")
        click(page, "打开抖音登录")
        click(page, "确认登录并读取公开作品")
        for grant in grants:
            field = page.get_by_label(grant)
            field.check()
            expect(field).to_be_enabled()
            expect(field).to_be_checked()
        click(page, "作品与发布")
        click(page, "刷新评论")
        body = page.locator(".cw-public-comment-body").first
        expect(body).to_contain_text("这里是哪里")
        click(page, "查看回复")
        click(page, "刷新回复")
        expect(page.locator(".cw-public-replies")).to_contain_text("这是楼中楼内容")
        mode.write_text("self", "utf8")
        click(page, "加载更多")
        click(page, "同步更多")
        expect(page.locator(".cw-public-comments")).to_contain_text("第二页主评论")
        mode.write_text("", "utf8")
        before = log.read_bytes()
        click(page, "一键点赞")
        modal = page.get_by_role("dialog", name="核对点赞范围")
        expect(modal).to_contain_text("这 2 条评论")
        expect(modal).to_contain_text("这是楼中楼内容")
        expect(modal).to_contain_text("本人 1 条")
        expect(modal).not_to_contain_text("第二页主评论")
        if output:
            output.mkdir(exist_ok=True, parents=True)
            page.screenshot(path=output / "likes.png")
        click(modal, "返回")
        expect(modal).to_be_hidden()
        assert before == log.read_bytes()
        click(page, "一键点赞")
        click(modal, "确认点赞")
        expect(page.locator(".cw-round-row")).to_contain_text("新增点赞 2", timeout=12000)
        expect(page.locator(".cw-round-details")).to_contain_text("本人 1 条")
        click(page, "查看作品评论")
        page.on("dialog", lambda d: d.accept())
        click(page.locator(".cw-public-comment-body").first, "取消点赞")
        expect(page.locator(".cw-public-comment-body").first).to_contain_text("未点赞")
        before = log.read_bytes()
    with launch(browser, original or exe, root) as page:
        click(page, "执行回合")
        row = page.locator(".cw-round-row")
        expect(row).to_contain_text("新增点赞 2")
        row.click()
        expect(page.locator(".cw-round-details")).to_contain_text("这是楼中楼内容")
        if output:
            page.screenshot(path=output / "like-results.png")
        child = page.locator(".cw-round-details article").filter(has_text="这是楼中楼内容")
        click(child, "定位原评论")
        expect(page.locator(".cw-public-replies")).to_contain_text("这是楼中楼内容")
        assert before == log.read_bytes()
        click(page, "一键点赞")
        expect(page.locator(".cw-public-comments")).to_contain_text("手动取消过 1 条")
        expect(page.locator(".cw-public-comments")).to_contain_text("已点赞 1 条")
        assert before == log.read_bytes()
    print("PASS: scope, self exclusion, cancellation, root + child, history and manual unlike after restart")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--exe", type=Path)
    parser.add_argument("--output", type=Path)
    args = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="ahs-batch-likes-") as base, sync_playwright() as pw:
        folder = Path(base)
        binary = build(folder)
        edge = pw.chromium.launch(channel="msedge", headless=True)
        try:
            exercise(edge, folder, binary, args.exe.resolve(strict=True) if args.exe else None, args.output)
        finally:
            edge.close()
