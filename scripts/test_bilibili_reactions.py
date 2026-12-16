"""Exercise comment reactions with an isolated desktop and a synthetic transport."""
from pathlib import Path
import tempfile

from playwright.sync_api import expect, sync_playwright
from test_bilibili_library import account, click, connect, fixture_build, launch


def exercise(browser, folder, exe):
    log = folder / "reads.log"

    def posts():
        return [x for x in log.read_text("utf8").splitlines() if x.startswith(("REACT ", "POST "))]

    with launch(browser, exe, folder) as page:
        account(page)
        connect(page, "first", "101")
        click(page, "作品与发布")
        click(page, "刷新作品")
        click(page, "刷新评论")
        expect(page.locator(".cw-comment")).to_have_count(4)
        before = log.read_bytes()
        first = page.locator(".cw-comment").filter(has_text="第一条")
        like = first.get_by_role("button", name="点赞", exact=True)
        undo = first.get_by_role("button", name="取消点赞", exact=True)
        dialog = page.get_by_role("dialog", name="核对点赞操作")
        expect(like).to_have_text("2")
        click(page, "一键点赞")
        expect(dialog.locator("article")).to_have_count(3)
        expect(dialog).not_to_contain_text("作者根评论")
        expect(dialog).not_to_contain_text("已回复")
        click(page, "返回")
        like.click()
        expect(dialog).to_contain_text("第一条")
        expect(dialog).to_contain_text("UID 101")
        assert log.read_bytes() == before
        click(page, "确认点赞")
        expect(undo).to_have_text("3")
        expect(undo).to_be_enabled()
        expect(first).to_contain_text("平台已受理")
        assert posts() == ["REACT 101 1"]
        page.get_by_label("评论排序").select_option("hot")
        expect(undo).to_have_text("3")
        undo.click()
        click(page, "确认取消点赞")
        expect(undo).to_be_disabled()
        expect(like).to_have_text("2", timeout=12000)
        expect(like).to_be_enabled()
        page.get_by_label("评论排序").select_option("time")
        expect(like).to_have_text("2")
        assert posts() == ["REACT 101 1", "REACT 101 0"]
        click(page, "一键点赞")
        expect(dialog.locator("article")).to_have_count(2)
        expect(dialog).not_to_contain_text("第一条")
        expect(dialog).to_contain_text("第二条")
        expect(dialog).to_contain_text("子回复")
        click(page, "确认点赞")
        expect(page.locator(".cw-round-row")).to_have_count(3)
        expect(page.locator(".cw-round-row").first).to_contain_text("已完成", timeout=15000)
        expect(page.locator(".cw-round-row").first).to_contain_text("点赞 2 · 已受理 1")
        expect(page.locator(".cw-round-details")).to_contain_text("原评论已失效")
        expect(page.locator(".cw-round-details")).to_contain_text("点赞 · 平台已受理")
        assert posts() == ["REACT 101 1", "REACT 101 0", "REACT 106 1"]
        after = log.read_bytes()

    with launch(browser, exe, folder) as page:
        click(page, "作品与发布")
        author = page.locator(".cw-comment").filter(has_text="作者根评论")
        author.locator(".cw-thread-actions button").click()
        child = page.locator(".cw-public-replies").filter(has_text="子回复")
        expect(child.get_by_role("button", name="取消点赞", exact=True)).to_have_text("1")
        assert log.read_bytes() == after
        click(page, "刷新评论")
        author.get_by_role("button", name="查看 1 条回复", exact=True).click()
        expect(child.get_by_role("button", name="点赞", exact=True)).to_have_text("0")
        click(page, "执行回合")
        expect(page.locator(".cw-round-row")).to_have_count(3)
        expect(page.locator(".cw-round-row").nth(1)).to_contain_text("取消点赞 1 · 已受理 1")
        account(page)
        connect(page, "second", "202")
        click(page, "执行回合")
        expect(page.locator(".cw-round-row")).to_have_count(0)
        assert len(posts()) == 3


if __name__ == "__main__":
    with tempfile.TemporaryDirectory(prefix="ahs-reactions-") as base, sync_playwright() as pw:
        root = Path(base)
        binary = fixture_build(root, review=True, delivery=True)
        edge = pw.chromium.launch(channel="msedge", headless=True)
        try:
            exercise(edge, root, binary)
        finally:
            edge.close()
    print("Reactions OK: approve, like, unlike, bulk skip, receipt, restart, refresh, switch")
