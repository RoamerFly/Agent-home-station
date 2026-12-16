"""Windows cleanup dialog on synthetic accounts, comments and relation responses."""
from pathlib import Path
import tempfile
from playwright.sync_api import expect, sync_playwright
from test_bilibili_library import account, click, connect, fixture_build, launch


def exercise(browser, root, exe):
    log = root / "reads.log"

    def writes():
        return [x for x in log.read_text("utf8").splitlines() if x.startswith(("REMOVE ", "BLOCK "))]

    def open_dialog():
        click(page, "打开清理工具")
        panel = page.get_by_role("dialog", name="空间清理", exact=True)
        expect(panel).to_be_visible()
        return panel

    def approve(label):
        confirmation = page.get_by_role("dialog", name="确认空间清理")
        click(confirmation, label)

    with launch(browser, exe, root) as page:
        account(page)
        connect(page, "first", "101")
        click(page, "返回设置")
        panel = open_dialog()
        click(panel, "刷新作品")
        expect(panel.get_by_role("button", name="开始检索")).to_be_enabled(timeout=10000)
        uid = panel.get_by_label("要清理的评论作者 UID")
        uid.fill("303")
        click(panel, "开始检索")
        results = panel.get_by_label("待清理评论")
        expect(results).to_contain_text("带回复的主评论", timeout=15000)
        parent = results.locator("label").filter(has_text="带回复的主评论").get_by_role("checkbox")
        expect(parent).not_to_be_checked()
        expect(results.locator("label").filter(has_text="只被我拉黑").get_by_role("checkbox")).to_be_checked()
        parent.check()
        click(panel, "删除所选评论（2）")
        expect(page.get_by_role("dialog", name="确认空间清理")).to_contain_text("同时移除")
        approve("取消")
        assert not writes()
        parent.uncheck()
        click(panel, "删除所选评论（1）")
        approve("确认删除")
        expect(results).to_contain_text("已复核移除", timeout=10000)
        assert writes() == ["REMOVE 205"]
        uid.fill("")
        click(panel, "开始检索")
        expect(results).to_contain_text("待核对评论", timeout=20000)
        expect(results.locator("label")).to_have_count(1)
        block = panel.get_by_role("checkbox", name="一键清理后拉黑已删除评论的作者")
        expect(block).not_to_be_checked()
        block.check()
        click(panel, "一键清理")
        expect(page.get_by_role("dialog", name="确认空间清理")).to_contain_text("才会回拉黑")
        approve("确认并开始")
        click(panel, "暂停任务")
        expect(panel).to_contain_text("已暂停")
        click(panel, "继续任务")
        approve("确认继续")
        expect(panel).to_contain_text("清理结果", timeout=30000)
        expect(panel.get_by_label("本次清理作者")).to_contain_text("已受理拉黑")
        expect(results.locator("label")).to_have_count(0)
        expect(panel.get_by_role("button", name="删除所选评论")).to_be_disabled()
        assert writes() == ["REMOVE 205", "REMOVE 201", "BLOCK 302"]
        click(panel, "关闭")
        history = page.get_by_label("历史清理用户")
        expect(history).to_contain_text("UID 302")
        expect(history).to_contain_text("UID 303")
        click(page, "打开清理工具")
        uid.fill("303")
        click(panel, "一键清理")
        approve("确认并开始")
        click(panel, "中断任务")
        approve("确认中断")
        expect(panel).to_contain_text("已中断")
        assert len(writes()) == 3
    before = log.read_bytes()
    with launch(browser, exe, root) as page:
        click(page, "角色及设置")
        expect(page.get_by_label("历史清理用户")).to_contain_text("UID 302")
        expect(page.locator(".cw-cleanup-settings")).to_contain_text("已中断")
        assert log.read_bytes() == before
        account(page)
        connect(page, "second", "202")
        click(page, "返回设置")
        expect(page.locator(".cw-cleanup-settings")).to_contain_text("暂无清理记录")
        expect(page.locator(".cw-cleanup-settings")).not_to_contain_text("访客甲")
        assert len(writes()) == 3


if __name__ == "__main__":
    with tempfile.TemporaryDirectory(prefix="ahs-cleanup-") as base, sync_playwright() as pw:
        folder = Path(base)
        binary = fixture_build(folder, cleanup=True)
        edge = pw.chromium.launch(channel="msedge", headless=True)
        try:
            exercise(edge, folder, binary)
        finally:
            edge.close()
    print("PASS: original cleanup UI, UID, protected thread, relation direction, pause, resume, cancel, block, restart and account switch")
