"""Verify manual delivery in Edge with a test-only, no-network platform."""
from http.server import ThreadingHTTPServer
from pathlib import Path
import tempfile
import threading

from playwright.sync_api import expect, sync_playwright
from test_bilibili_library import Model, account, click, connect, fixture_build, launch
from test_bilibili_review import confirm, draft


def exercise(browser, root, exe, model):
    log = root / "reads.log"
    with launch(browser, exe, root) as page:
        account(page)
        connect(page, "first", "101")
        click(page, "作品与发布")
        click(page, "刷新作品")
        click(page, "刷新评论")
        expect(page.locator(".cw-comment")).to_have_count(4)
        before = log.read_bytes()
        first = page.locator(".cw-comment").filter(has_text="第一条")
        first.get_by_role("button", name="回复", exact=True).click()
        page.locator("#draft").fill("无需模型")
        expect(page.locator("#sendDraft")).to_be_disabled()
        click(page, "保存草稿")
        page.locator("#sendDraft").click()
        expect(page.get_by_role("dialog", name="核对发送内容")).to_contain_text("无需模型")
        click(page, "返回修改")
        page.locator("#draft").fill("")
        click(page, "保存草稿")
        expect(page.locator("#draftStatus")).to_have_text("已保存到本机")
        assert log.read_bytes() == before
        click(page, "角色及设置")
        page.locator("#endpoint").fill(f"http://127.0.0.1:{model.server_port}/v1")
        page.locator("#model").fill("test-model")
        page.locator("#credential").fill("synthetic-offline-value")
        click(page, "保存设置")
        expect(page.locator("#saveSettings")).to_be_hidden()
        click(page, "作品与发布")
        expect(page.locator(".cw-comment")).to_have_count(4)
        before = log.read_bytes()
        confirm(page, "一键回复", 3)
        expect(draft(page, 106)).to_have_value("模拟草稿")
        draft(page, 101).fill("人工批准文字")
        expect(page.get_by_role("button", name="确认发送（3）")).to_be_disabled()
        click(page, "保存全部修改")
        expect(page.locator(".cw-public-comments")).to_contain_text("审核修改已保存")
        page.locator('[data-review-draft-id="101"]').get_by_role("button", name="发送", exact=True).click()
        dialog = page.get_by_role("dialog", name="核对发送内容")
        expect(dialog).to_contain_text("1 条公开回复")
        expect(dialog).to_contain_text("人工批准文字")
        click(page, "返回修改")
        click(page, "确认发送（3）")
        expect(dialog).to_contain_text("UID 101")
        expect(dialog).to_contain_text("BV1DEMO00001")
        expect(dialog.locator("article")).to_have_count(3)
        assert log.read_bytes() == before
        click(page, "确认发送到 B 站")
        detail = page.locator(".cw-round-details")
        expect(detail).to_contain_text("回复编号 987654321012345678")
        expect(detail).to_contain_text("原评论已失效", timeout=15000)
        expect(page.locator(".cw-round-row")).to_contain_text("待核对", timeout=10000)
        expect(detail).to_contain_text("不会自动重发")
        assert [x for x in log.read_text("utf8").splitlines() if x.startswith("POST ")] == [
            "POST 101 101 人工批准文字", "POST 106 106 模拟草稿"]
        check = page.get_by_label("互动核对 · 评论 106")
        before = log.read_bytes()
        check.get_by_label("核对备注").fill("请保留核对记录")
        click(page, "保存备注")
        expect(check).to_contain_text("请保留核对记录")
        assert log.read_bytes() == before
        click(page, "查询 B 站现状")
        expect(check).to_contain_text("候选编号 987654321012345679")
        expect(detail).not_to_contain_text("回复编号 987654321012345679")
        expect(page.locator(".cw-round-row")).to_contain_text("已受理 1")
        expect(page.locator(".cw-round-row")).to_contain_text("待核对")
        after = log.read_bytes()
        assert after.startswith(before) and b"/x/v2/reply/reply" in after[len(before):]
        assert b"POST " not in after[len(before):] and b"REACT " not in after[len(before):]
    with launch(browser, exe, root) as page:
        click(page, "执行回合")
        expect(page.locator(".cw-round-row")).to_contain_text("待核对")
        page.locator(".cw-round-row").click()
        expect(page.locator(".cw-round-details")).to_contain_text("回复编号 987654321012345678")
        detail = page.locator(".cw-round-details")
        expect(detail).to_contain_text("请保留核对记录")
        expect(detail).to_contain_text("候选编号 987654321012345679")
        click(page, "已保存草稿")
        expect(page.locator(".cw-round-list .cw-comment")).to_have_count(3)
        expect(page.locator(".cw-round-list")).to_contain_text("人工批准文字")
        expect(page.locator(".cw-round-list")).to_contain_text("模拟草稿")
        assert log.read_bytes() == after and len(model.calls) == 3
        click(page, "返回执行回合")
        day = page.locator('input[type="date"]')
        day.fill("2001-01-01")
        expect(page.locator(".cw-round-row")).to_have_count(0)
        click(page, "全部日期")
        expect(day).to_be_disabled()
        expect(page.locator(".cw-round-row")).to_contain_text("待核对")
        click(page, "按日查看")
        expect(page.locator(".cw-round-row")).to_have_count(0)
        click(page, "作品与发布")
        expect(draft(page, 103)).to_have_value("模拟草稿")
        expect(page.locator(".cw-inline-review")).to_have_count(1)
        assert log.read_bytes() == after and len(model.calls) == 3
        account(page)
        area = page.locator("details").filter(has_text="本机互动记录")
        area.locator("summary").click()
        click(page, "核对互动记录")
        expect(area).to_contain_text("评论 106")
        click(page, "定位原评论")
        expect(page.locator('.cw-comment [data-receipt-id="106"]')).to_be_focused()
        assert log.read_bytes() == after and len(model.calls) == 3
        account(page)
        connect(page, "second", "202")
        click(page, "执行回合")
        expect(page.locator(".cw-round-row")).to_have_count(0)
        click(page, "全部日期")
        expect(page.locator(".cw-round-row")).to_have_count(0)
        click(page, "已保存草稿")
        expect(page.locator(".cw-round-list")).to_contain_text("没有可读取的回复草稿")
        expect(page.locator("body")).not_to_contain_text("人工批准文字")
        expect(page.locator("body")).not_to_contain_text("请保留核对记录")


if __name__ == "__main__":
    with tempfile.TemporaryDirectory(prefix="ahs-delivery-") as base:
        folder = Path(base)
        binary = fixture_build(folder, review=True, delivery=True, root_receipt=True)
        with sync_playwright() as pw, ThreadingHTTPServer(("127.0.0.1", 0), Model) as provider:
            provider.calls = []
            worker = threading.Thread(target=provider.serve_forever, daemon=True)
            worker.start()
            edge = pw.chromium.launch(channel="msedge", headless=True)
            try:
                exercise(edge, folder, binary, provider)
            finally:
                provider.shutdown()
                worker.join()
                edge.close()
    print("Delivery OK: exact review, manual approval, accepted, unavailable, unknown, observations, owner notes, restart, saved drafts, date filters, account change")
