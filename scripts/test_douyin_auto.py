"""Exercise the existing rounds UI with a synthetic notification provider."""
import argparse
from pathlib import Path
import tempfile
import time
from test_douyin_keywords import save_words

from playwright.sync_api import expect, sync_playwright
from test_douyin_desktop import build, click, launch


def exercise(browser, root, exe, original, output):
    folder = root / "AgentHome/Workbenches/douyin/Library"
    log, mode = folder / "browser.log", folder / "scenario"
    grant = "允许同步互动通知并接受可能标为已读"
    with launch(browser, exe, root) as page:
        mode.write_text("relations", "utf8")
        def action():
            return page.get_by_role("button", name="自动点赞", exact=True)
        click(page, "执行回合")
        click(page, "互动通知授权")
        click(page, "打开抖音登录")
        click(page, "确认登录并读取公开作品")
        for label in ["读取作品评论", "允许点赞和取消点赞"]:
            field = page.get_by_label(label)
            field.check()
            expect(field).to_be_enabled()
        click(page, "作品与发布")
        expect(action()).to_be_disabled()
        click(page, "执行回合")
        click(page, "互动通知授权")
        field = page.get_by_label(grant)
        field.check()
        expect(field).to_be_enabled()
        click(page, "角色及设置")
        save_words(page, "日落")
        switch = page.get_by_role("switch", name="评论自动点赞")
        expect(switch).to_be_enabled()
        before = log.read_bytes()
        page.once("dialog", lambda d: d.dismiss())
        switch.click()
        expect(switch).not_to_be_checked()
        assert before == log.read_bytes()
        pending = []

        def hold_status(route):
            if route.request.post_data_json.get("action") == "auto-status":
                pending.append(route)
            else:
                route.continue_()

        page.route("**/api/douyin", hold_status)
        with page.expect_request(lambda req: req.url.endswith("/api/douyin") and
                                 req.post_data_json.get("action") == "auto-status"):
            click(page, "作品与发布")
        expect(action()).to_be_disabled()
        assert len(pending) == 1
        pending.pop().continue_()
        page.unroute("**/api/douyin", hold_status)
        expect(action()).to_be_enabled()
        prompts = []
        page.on("dialog", lambda d: (prompts.append(d.message), d.accept()))
        action().click()
        expect(action()).to_have_attribute("aria-pressed", "true")
        assert len(prompts) == 1 and all(s in prompts[0] for s in ("标为已读", "公开点赞", "关闭"))
        assert before == log.read_bytes()
        # Platform timestamps have one-second precision.
        time.sleep(1.1)
        (folder / "new-notices").touch()
        click(page, "执行回合")
        click(page, "同步通知")
        expect(page.locator(".cw-round-row")).to_contain_text("通知 4 条")
        click(page, "作品与发布")
        expect(page.locator("[data-auto-status]")).to_contain_text("新增点赞 1 条，跳过 2 条", timeout=15000)
        expect(action()).to_have_attribute("aria-pressed", "true")
        if output:
            output.mkdir(exist_ok=True, parents=True)
            page.screenshot(path=output / "auto.png")
        click(page, "角色及设置")
        expect(switch).to_be_checked()
        switch.click()
        expect(switch).not_to_be_checked()
        expect(page.locator("#interactionFields")).to_contain_text("自动点赞已关闭")
        switch.click()
        expect(switch).to_be_checked()
        before = log.read_bytes()
    with launch(browser, original or exe, root) as page:
        click(page, "作品与发布")
        expect(action()).to_be_enabled()
        expect(action()).to_have_attribute("aria-pressed", "false")
        click(page, "执行回合")
        page.locator(".cw-round-row").click()
        cards = page.locator(".cw-round-details .cw-comment")
        for nid, result in [("880001", "命中过滤词"), ("880002", "已点赞"), ("880003", "评论关系未核实")]:
            expect(cards.filter(has_text=nid)).to_contain_text("自动点赞 · " + result)
        expect(cards.filter(has_text="880004")).not_to_contain_text("自动点赞")
        expect(cards.filter(has_text="880002")).to_contain_text("谢谢你的回复")
        assert before == log.read_bytes()
        if output:
            page.screenshot(path=output / "auto-results.png")
    print("PASS: scoped permission, cancel, explicit confirmation, automatic like, filter, stop, restart and encrypted results")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--exe", type=Path)
    parser.add_argument("--output", type=Path)
    args = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="ahs-auto-") as base, sync_playwright() as pw:
        folder = Path(base)
        binary = build(folder)
        edge = pw.chromium.launch(channel="msedge", headless=True)
        try:
            exercise(edge, folder, binary, args.exe.resolve(strict=True) if args.exe else None, args.output)
        finally:
            edge.close()
