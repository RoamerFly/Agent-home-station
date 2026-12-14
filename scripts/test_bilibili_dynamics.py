"""Exercise the standalone dynamic tab with isolated account and platform fixtures."""
from http.server import ThreadingHTTPServer
import json
from pathlib import Path
import threading
import tempfile

from playwright.sync_api import expect, sync_playwright
from test_bilibili_desktop import Model
from test_bilibili_library import account, click, connect, fixture_build, launch


def exercise(browser, root, exe, model):
    log = root / "reads.log"
    with launch(browser, exe, root) as page:
        account(page)
        connect(page, "first", "101")
        click(page, "作品与发布")
        click(page, "刷新作品")
        expect(page.locator(".cw-work-row")).to_contain_text("本机作品101")
        click(page, "我的动态")
        click(page, "刷新动态")
        expect(page.locator(".cw-work-row")).to_contain_text("动态摘要101")
        click(page, "刷新详情")
        expect(page.locator(".cw-gallery img")).to_have_js_property("naturalWidth", 80)
        click(page, "下一张")
        expect(page.locator(".cw-gallery img")).to_have_js_property("naturalWidth", 30)
        expect(page.locator(".cw-public-work-description")).to_have_text("动态完整内容101")
        click(page, "刷新评论")
        expect(page.locator(".cw-comment")).to_contain_text("动态主评论")
        page.locator(".cw-thread-actions button").click()
        expect(page.locator(".cw-public-replies")).to_contain_text("动态楼中楼")
        page.locator(".cw-public-replies").get_by_role("button", name="回复", exact=True).click()
        expect(page.locator("#draft")).to_be_enabled()
        expect(page.locator("#sendDraft")).to_be_hidden()
        click(page, "角色及设置")
        page.locator("#endpoint").fill(f"http://127.0.0.1:{model.server_port}/v1")
        page.locator("#model").fill("test-model")
        page.locator("#credential").fill("synthetic-offline-value")
        click(page, "保存设置")
        expect(page.locator("#providerLabel")).to_contain_text("test-model")
        click(page, "生成建议")
        expect(page.locator("#suggestion")).to_have_text("模拟草稿")
        data = json.loads(model.calls[-1]["messages"][-1]["content"])
        assert data["dynamic_text"] == "动态完整内容101" and data["root"] == "动态主评论"
        assert data["message"] == "动态楼中楼" and "owner_note" not in data
        page.locator("#draft").fill("动态草稿甲")
        click(page, "保存草稿")
        expect(page.locator("#draftStatus")).to_contain_text("已保存到本机")
        click(page, "公开作品")
        expect(page.locator(".cw-work-row")).to_contain_text("本机作品101")
        expect(page.locator(".cw-comment")).to_have_count(0)
    before = log.read_bytes()
    with launch(browser, exe, root) as page:
        click(page, "作品与发布")
        click(page, "我的动态")
        expect(page.locator(".cw-comment")).to_contain_text("动态主评论")
        expect(page.locator(".cw-public-work-description")).to_have_text("动态完整内容101")
        expect(page.locator(".cw-gallery img")).to_have_js_property("naturalWidth", 80)
        page.locator(".cw-thread-actions button").click()
        page.locator(".cw-public-replies").get_by_role("button", name="回复", exact=True).click()
        expect(page.locator("#draft")).to_have_value("动态草稿甲")
        assert log.read_bytes() == before
        (root / "interrupt").touch()
        click(page, "继续读取动态")
        expect(page.locator("body")).to_contain_text("已保留上次同步的数据")
        click(page, "刷新评论")
        expect(page.locator(".cw-public-comments")).to_contain_text("该动态不属于当前登录账号")
        expect(page.locator(".cw-comment")).to_contain_text("动态主评论")
        (root / "interrupt").unlink()
        click(page, "继续读取动态")
        expect(page.locator(".cw-work-row")).to_have_count(2)
        page.get_by_label("搜索动态").fill("下一页")
        page.locator(".cw-work-row").click()
        expect(page.locator(".cw-public-work-description")).to_have_text("下一页动态")
        account(page)
        connect(page, "second", "202")
        click(page, "作品与发布")
        click(page, "我的动态")
        expect(page.locator(".cw-work-row")).to_have_count(0)
        click(page, "刷新动态")
        expect(page.locator(".cw-work-row")).to_contain_text("动态摘要202")
    print("Dynamic catalog, gallery, draft context, nested comments, offline restart, continuation and account switch OK")


if __name__ == "__main__":
    with tempfile.TemporaryDirectory(prefix="ahs-dynamics-") as base, sync_playwright() as pw:
        root = Path(base)
        exe = fixture_build(root)
        browser = pw.chromium.launch(channel="msedge", headless=True)
        model = ThreadingHTTPServer(("127.0.0.1", 0), Model)
        model.calls = []
        worker = threading.Thread(target=model.serve_forever, daemon=True)
        worker.start()
        try:
            exercise(browser, root, exe, model)
        finally:
            model.shutdown()
            worker.join()
            model.server_close()
            browser.close()
