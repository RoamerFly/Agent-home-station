"""Original danmaku controls on Windows. All platform requests use the synthetic Go transport."""
from pathlib import Path
import tempfile
import time

from playwright.sync_api import expect, sync_playwright
from test_bilibili_library import account, click, connect, fixture_build, launch


def exercise(browser, exe, root):
    log = root / "reads.log"

    def likes():
        return [x[7:] for x in log.read_text("utf8").splitlines() if x.startswith("DMLIKE ")]

    def run(month, approve=True):
        box = page.get_by_label("弹幕发送月份")
        expect(box).to_be_enabled()
        box.fill("2024-" + month)
        prompts = []
        def decide(d):
            prompts.append(d.message)
            d.accept() if approve else d.dismiss()
        page.once("dialog", decide)
        with page.expect_event("dialog"):
            click(page, "按月补跑点赞")
        assert "UID 101" in prompts[0] and "2024-" + month in prompts[0] and "过滤项" in prompts[0]
        if approve:
            expect(status).to_contain_text("2024-" + month)

    def done(label):
        expect(status).to_contain_text(label, timeout=15000)
        expect(page.get_by_label("弹幕发送月份")).to_be_enabled(timeout=15000)

    with launch(browser, exe, root) as page:
        account(page)
        connect(page, "first", "101")
        click(page, "返回设置")
        terms = page.get_by_label("点赞及回复过滤关键词")
        terms.fill("过滤项")
        click(page, "保存关键词")
        expect(page.locator("#interactionFields")).to_contain_text("已保存")
        status = page.locator("#interactionFields .cw-review-progress")
        before = log.read_bytes()
        run("01", False)
        expect(page.get_by_label("弹幕发送月份")).to_be_enabled()
        assert log.read_bytes() == before
        run("01")
        click(page, "停止补跑")
        done("已停止")
        assert not likes()
        run("01")
        done("已确认点赞 2 / 2")
        assert likes() == ["98123456789012345"]
        click(page, "执行回合")
        expect(page.locator(".cw-round-row")).to_contain_text("弹幕点赞 2")
        expect(page.locator(".cw-round-row")).to_contain_text("本机作品101")
        page.locator(".cw-round-row").click()
        expect(page.locator(".cw-round-details")).to_contain_text("合成历史弹幕")
        expect(page.locator(".cw-round-details")).to_contain_text("平台已点赞")
        click(page, "角色及设置")
        run("01")
        done("已确认点赞 2 / 2")
        assert likes() == ["98123456789012345"]
        run("04")
        done("读取失败 1 部")
        run("05")
        done("历史覆盖未确认 1 部")
        assert len(likes()) == 1
        switch = page.get_by_role("switch", name="弹幕自动点赞")
        page.once("dialog", lambda d: d.dismiss())
        with page.expect_event("dialog"):
            switch.click()
        expect(switch).to_be_enabled()
        expect(switch).not_to_be_checked()
        page.once("dialog", lambda d: d.accept())
        with page.expect_event("dialog"):
            switch.click()
        expect(switch).to_be_checked()
        deadline = time.monotonic() + 16
        while len(likes()) < 2 and time.monotonic() < deadline:
            page.wait_for_timeout(250)
        assert likes() == ["98123456789012345", "905"], (likes(), page.locator("#interactionFields").inner_text())
        click(page, "执行回合")
        expect(page.locator(".cw-round-row").first).to_contain_text("自动弹幕点赞 1 · 已受理 1")
    with launch(browser, exe, root) as page:
        click(page, "角色及设置")
        status = page.locator("#interactionFields .cw-review-progress")
        expect(page.get_by_role("switch", name="弹幕自动点赞")).not_to_be_checked()
        expect(page.locator("#interactionFields")).to_contain_text("请重新确认")
        run("02")
        done("待核对")
        assert likes()[-1] == "903"
        click(page, "执行回合")
        page.locator(".cw-round-row").filter(has_text="待核对").first.click()
        click(page, "查询 B 站现状")
        expect(page.locator(".cw-round-details")).to_contain_text("当前账号未点赞这条弹幕")
        expect(page.locator(".cw-round-row").first).to_contain_text("待核对")
        assert likes().count("903") == 1
        click(page, "角色及设置")
        run("02")
        done("结果待核对")
        assert likes().count("903") == 1
        run("03")
        done("HTTP 429")
        assert likes()[-1] == "904"
        before = log.read_bytes()
        run("01")
        done("平台暂缓")
        assert log.read_bytes() == before
        # Switch accounts only after clearing the synthetic throttle file in the temp profile.
        pause = root / "AgentHome/Workbenches/bilibili/Library/retry-at"
        pause.unlink()
        account(page)
        connect(page, "second", "202")
        click(page, "返回设置")
        expect(page.get_by_label("弹幕发送月份")).to_be_enabled()
        expect(status).to_have_count(0)
        assert len(likes()) == 4


if __name__ == "__main__":
    with tempfile.TemporaryDirectory(prefix="ahs-dm-") as base, sync_playwright() as pw:
        folder = Path(base)
        binary = fixture_build(folder, automation=True, danmaku=True)
        edge = pw.chromium.launch(channel="msedge", headless=True)
        try:
            exercise(edge, binary, folder)
        finally:
            edge.close()
    print("PASS: monthly and automatic danmaku, consent, cancellation, history, deduplication, unknown, 429, account isolation")
