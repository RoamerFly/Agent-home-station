"""Synthetic platform only. Exercise actual desktop draft and receipt storage."""
import argparse
from pathlib import Path
import tempfile

from playwright.sync_api import expect, sync_playwright
from test_douyin_desktop import build, click, launch


def exercise(browser, root, exe, original, output):
    folder = root / "AgentHome/Workbenches/douyin/Library"
    log, mode = folder / "browser.log", folder / "scenario"
    grants = ("读取作品评论", "允许点赞和取消点赞", "允许发送已确认的回复")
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
        before = log.read_bytes()
        page.once("dialog", lambda d: d.dismiss())
        click(page, "点赞")
        assert before == log.read_bytes()
        page.on("dialog", lambda d: d.accept())
        click(page, "点赞")
        click(page, "取消点赞")
        expect(body).to_contain_text("未点赞")
        mode.write_text("lost", "utf8")
        click(page, "点赞")
        expect(body).to_contain_text("点赞状态待核对")
        mode.write_text("", "utf8")
        click(page, "核对点赞")
        expect(body).to_contain_text("未点赞")
        click(page, "查看回复")
        click(page, "刷新回复")
        child = page.locator(".cw-public-replies")
        click(child, "回复")
        draft = page.get_by_label("回复草稿")
        draft.fill("合成回复修改后")
        send = child.get_by_role("button", name="发送", exact=True)
        expect(send).to_be_disabled()
        click(child, "保存草稿")
        send.click()
        expect(child).to_contain_text("已收到回复编号 877000001")
        before = log.read_bytes()
        send.click()
        expect(child).to_contain_text("请勿重复发送")
        assert before == log.read_bytes()
        click(child, "取消")
        click(body, "回复")
        draft.fill("这条回复未取得回执")
        click(body, "保存草稿")
        mode.write_text("lost", "utf8")
        click(body, "发送")
        expect(body).to_contain_text("回复待核对")
        expect(body.get_by_role("button", name="发送", exact=True)).to_be_disabled()
        mode.write_text("", "utf8")
        click(body, "取消")
        click(page, "继续同步作品")
        page.locator(".cw-work-row").filter(has_text="山间图文").click()
        click(page, "刷新评论")
        click(page, "点赞")
        expect(body).to_contain_text("取消点赞")
        before = log.read_bytes()
    with launch(browser, original or exe, root) as page:
        click(page, "作品与发布")
        body = page.locator(".cw-public-comment-body").first
        expect(body).to_contain_text("回复待核对")
        click(page, "查看回复")
        expect(page.locator(".cw-public-replies")).to_contain_text("已收到回复编号 877000001")
        click(body, "回复")
        expect(page.get_by_label("回复草稿")).to_have_value("这条回复未取得回执")
        expect(body.get_by_role("button", name="发送", exact=True)).to_be_disabled()
        if output:
            output.mkdir(exist_ok=True, parents=True)
            page.screenshot(path=output / "interactions.png")
        click(body, "取消")
        click(page, "账号与授权")
        field = page.get_by_label(grants[0])
        field.uncheck()
        expect(field).to_be_enabled()
        field.check()
        expect(field).to_be_enabled()
        for grant in grants[1:]:
            expect(page.get_by_label(grant)).not_to_be_checked()
        click(page, "作品与发布")
        expect(body).to_contain_text("回复待核对")
        expect(body.get_by_role("button", name="点赞", exact=True)).to_have_count(0)
        click(body, "回复")
        expect(body.get_by_role("button", name="发送", exact=True)).to_be_hidden()
        assert before == log.read_bytes()
    print("PASS: confirmed comment likes, unlike, edited reply, deduplication, uncertain results, restart and grants")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--exe", type=Path)
    parser.add_argument("--output", type=Path)
    args = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="ahs-interactions-") as base, sync_playwright() as pw:
        folder = Path(base)
        binary = build(folder)
        edge = pw.chromium.launch(channel="msedge", headless=True)
        try:
            exercise(edge, folder, binary, args.exe.resolve(strict=True) if args.exe else None, args.output)
        finally:
            edge.close()
