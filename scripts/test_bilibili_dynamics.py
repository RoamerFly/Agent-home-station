"""Exercise the standalone dynamic tab with isolated account and platform fixtures."""
from http.server import ThreadingHTTPServer
import json
from pathlib import Path
import threading
import tempfile

from playwright.sync_api import expect, sync_playwright
from test_bilibili_pictures import Vision
from test_bilibili_library import account, click, connect, fixture_build, launch


def batch_review(browser, root, exe, model):
    root.mkdir()
    (root / "video.mp4").hardlink_to(exe.parent / "video.mp4")
    parent = '[data-review-draft-id="101"]'
    child = '[data-review-draft-id="202"]'
    with launch(browser, exe, root) as page:
        account(page)
        connect(page, "second", "202")
        click(page, "作品与发布")
        click(page, "我的动态")
        click(page, "刷新动态")
        click(page, "刷新详情")
        expect(page.locator(".cw-public-work-description")).to_have_text("动态完整内容202")
        click(page, "刷新评论")
        expect(page.locator(".cw-comment")).to_have_count(2)
        click(page, "角色及设置")
        page.locator("#endpoint").fill(f"http://127.0.0.1:{model.server_port}/v1")
        page.locator("#model").fill("test-model")
        page.locator("#credential").fill("synthetic-offline-value")
        click(page, "保存设置")
        expect(page.locator("#saveSettings")).to_be_hidden()
        before = (root / "reads.log").read_bytes()
        calls = len(model.calls)
        prompts = []
        page.once("dialog", lambda d: (prompts.append(d.message), d.accept()))
        click(page, "一键回复")
        expect(page.locator(".cw-review-progress")).to_contain_text("已保存 2 条草稿", timeout=12000)
        assert len(prompts) == 1 and "动态正文" in prompts[0] and "逐条确认" in prompts[0]
        inputs = [json.loads(body["messages"][-1]["content"]) for _, body in model.calls[calls:]]
        assert len(inputs) == 2 and {x["message"] for x in inputs} == {"动态主评论", "回复号主"}
        assert all(x["dynamic_text"] == "动态完整内容202" and "owner_note" not in x for x in inputs)
        assert next(x for x in inputs if x["message"] == "回复号主")["root"] == "号主主评"
        expect(page.get_by_role("button", name="确认发送", exact=False)).to_have_count(0)
        expect(page.get_by_role("button", name="自动回复", exact=True)).to_have_count(0)
        page.locator(parent + " textarea").fill("主评论已核对")
        page.locator(child + " textarea").fill("楼中楼已核对")
        click(page, "保存全部修改")
        expect(page.get_by_role("button", name="保存全部修改")).to_be_disabled()
        expect(page.locator(child).get_by_role("button", name="发送")).to_be_enabled()
    with launch(browser, exe, root) as page:
        click(page, "执行回合")
        click(page, "已保存草稿")
        saved = page.locator("article").filter(has_text="楼中楼已核对")
        click(saved, "定位原评论")
        expect(page.locator(parent + " textarea")).to_have_value("主评论已核对")
        expect(page.locator(child + " textarea")).to_have_value("楼中楼已核对")
        click(page.locator(child), "发送")
        dialog = page.get_by_role("dialog", name="核对发送内容")
        expect(dialog).to_contain_text("楼中楼已核对")
        expect(dialog).not_to_contain_text("主评论已核对")
        click(dialog, "返回修改")
        assert (root / "reads.log").read_bytes() == before
    print("Dynamic batch drafts, text context, edits, restart and individual approval OK")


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
        page.locator('[data-receipt-id="102"]').get_by_role("button", name="回复", exact=True).click()
        expect(page.locator("#draft")).to_be_enabled()
        expect(page.locator("#sendDraft")).to_be_disabled()
        click(page, "角色及设置")
        page.locator("#endpoint").fill(f"http://127.0.0.1:{model.server_port}/v1")
        page.locator("#model").fill("test-model")
        page.locator("#credential").fill("synthetic-offline-value")
        click(page, "保存设置")
        expect(page.locator("#providerLabel")).to_contain_text("test-model")
        click(page, "生成建议")
        expect(page.locator("#suggestion")).to_have_text("模拟草稿")
        data = json.loads(model.calls[-1][1]["messages"][-1]["content"])
        assert data["dynamic_text"] == "动态完整内容101" and data["root"] == "动态主评论"
        assert data["message"] == "动态楼中楼" and "owner_note" not in data
        page.locator("#draft").fill("动态草稿甲")
        click(page, "保存草稿")
        expect(page.locator("#draftStatus")).to_contain_text("已保存到本机")
        pictured = page.locator('[data-receipt-id="103"]')
        expect(pictured.locator(".cw-comment-images img")).to_have_js_property("naturalWidth", 80)
        prompts = []
        page.once("dialog", lambda d: (prompts.append(d.message), d.accept()))
        click(pictured, "识别图片")
        expect(pictured).to_contain_text("合成识别结果")
        assert len(prompts) == 1 and "1 张附件" in prompts[0]
        click(pictured, "AI 回复")
        expect(pictured.locator("#proposal")).to_be_visible()
        data = json.loads(model.calls[-1][1]["messages"][-1]["content"])
        assert "合成识别结果" in data["image_observation"] and data["dynamic_text"] == "动态完整内容101"
        assert data["message"] == "请看配图" and len(model.calls) == 3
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
        page.locator('[data-receipt-id="102"]').get_by_role("button", name="回复", exact=True).click()
        expect(page.locator("#draft")).to_have_value("动态草稿甲")
        assert log.read_bytes() == before
        page.set_default_timeout(12000)
        page.locator("#sendDraft").click()
        click(page, "返回修改")
        assert log.read_bytes() == before
        page.locator("#sendDraft").click()
        click(page, "确认发送到 B 站")
        expect(page.locator(".cw-round-details")).to_contain_text("回复编号 888", timeout=12000)
        recorded = log.read_bytes()
        click(page, "定位原评论")
        expect(page.locator('[data-receipt-id="102"]')).to_contain_text("动态楼中楼")
        assert log.read_bytes() == recorded
        page.locator('button[aria-label="点赞"]:enabled').click()
        click(page, "确认点赞")
        expect(page.get_by_role("button", name="取消点赞", exact=True)).to_be_enabled(timeout=12000)
        click(page, "取消点赞")
        click(page, "确认取消点赞")
        expect(page.locator('button[aria-label="点赞"]:enabled')).to_be_enabled(timeout=12000)
        page.locator(".cw-comment").get_by_role("button", name="回复", exact=True).first.click()
        page.locator("#draft").fill("动态回执待核对")
        click(page, "保存草稿")
        expect(page.locator("#draftStatus")).to_contain_text("已保存到本机")
        page.locator("#sendDraft").click()
        click(page, "确认发送到 B 站")
        click(page, "查询 B 站现状")
        expect(page.locator(".cw-round-details")).to_contain_text("无法判定是否送达")
        writes = [s for s in log.read_text("utf8").splitlines() if s.startswith("DYNAMIC ")]
        assert writes == ["DYNAMIC POST 102 动态草稿甲", "DYNAMIC LIKE 1", "DYNAMIC LIKE 0",
                          "DYNAMIC POST 101 动态回执待核对"], writes
        click(page, "查看动态评论")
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
    print("Dynamic catalog, gallery, draft context, direct reply, reactions, uncertain receipt, nested comments, offline restart, continuation and account switch OK")


if __name__ == "__main__":
    with tempfile.TemporaryDirectory(prefix="ahs-dynamics-") as base, sync_playwright() as pw:
        root = Path(base)
        exe = fixture_build(root, delivery=True)
        browser = pw.chromium.launch(channel="msedge", headless=True)
        model = ThreadingHTTPServer(("127.0.0.1", 0), Vision)
        model.calls = []
        worker = threading.Thread(target=model.serve_forever, daemon=True)
        worker.start()
        try:
            exercise(browser, root, exe, model)
            batch_review(browser, root / "batch", exe, model)
        finally:
            model.shutdown()
            worker.join()
            model.server_close()
            browser.close()
