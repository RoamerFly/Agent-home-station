"""Exercise the original creator switches against local-only platform and AI fixtures."""
from http.server import ThreadingHTTPServer
from pathlib import Path
import tempfile
import threading
import time

from playwright.sync_api import expect, sync_playwright
from test_bilibili_library import Model, account, click, connect, fixture_build, launch


def toggle(page, label, accept=True):
    prompts = []

    def decide(dialog):
        prompts.append(dialog.message)
        dialog.accept() if accept else dialog.dismiss()

    page.once("dialog", decide)
    with page.expect_event("dialog"):
        click(page, label)
    assert "UID 101" in prompts[0]
    if label == "自动回复":
        assert "直接公开回复" in prompts[0] and "test-model" in prompts[0]
    expect(page.get_by_role("button", name=label, exact=True)).to_have_attribute(
        "aria-pressed", str(accept).lower())


def exercise(browser, root, exe, model):
    log = root / "reads.log"

    def writes():
        return [x for x in log.read_text("utf8").splitlines() if x.startswith(("REACT ", "POST "))]

    with launch(browser, exe, root) as page:
        account(page)
        connect(page, "first", "101")
        click(page, "返回设置")
        page.locator("#endpoint").fill(f"http://127.0.0.1:{model.server_port}/v1")
        page.locator("#model").fill("test-model")
        page.locator("#credential").fill("synthetic-offline-value")
        terms = page.get_by_label("点赞及回复过滤关键词")
        terms.fill("第二   子回复")
        click(page, "保存关键词")
        expect(terms).to_have_value("第二 子回复")
        expect(page.locator("#model")).to_have_value("test-model")
        click(page, "保存设置")
        click(page, "作品与发布")
        click(page, "刷新作品")
        click(page, "刷新评论")
        expect(page.locator(".cw-comment")).to_have_count(4)
        click(page, "一键点赞")
        dialog = page.get_by_role("dialog", name="核对点赞操作")
        expect(dialog.locator("article")).to_have_count(1)
        expect(dialog).to_contain_text("第一条")
        click(page, "返回")
        second = page.locator(".cw-comment").filter(has_text="第二条")
        second.get_by_role("button", name="点赞", exact=True).click()
        expect(dialog).to_contain_text("第二条")
        click(page, "返回")
        prompts = []
        page.once("dialog", lambda d: (prompts.append(d.message), d.dismiss()))
        with page.expect_event("dialog"):
            click(page, "一键回复")
        assert "生成 1 条" in prompts[0]
        toggle(page, "自动回复", False)
        assert not writes() and not model.calls
        toggle(page, "自动点赞")
        toggle(page, "自动回复")
        deadline = time.monotonic() + 23
        while len(writes()) < 2 and time.monotonic() < deadline:
            page.wait_for_timeout(300)
        click(page, "角色及设置")
        expect(page.get_by_role("switch", name="评论自动回复")).to_be_checked()
        assert writes() == ["REACT 101 1", "POST 101 101 模拟草稿"], (writes(), page.locator("#interactionFields").inner_text())
        assert len(model.calls) == 1
        click(page, "执行回合")
        expect(page.locator(".cw-round-row")).to_have_count(2)
        expect(page.locator(".cw-round-row").first).to_contain_text("自动回复 1 · 已受理 1")
        expect(page.locator(".cw-round-row").last).to_contain_text("自动点赞 1 · 已受理 1")
        click(page, "角色及设置")
        switch = page.get_by_role("switch", name="评论自动点赞")
        switch.click()
        expect(switch).not_to_be_checked()
        expect(page.get_by_role("switch", name="评论自动回复")).to_be_checked()
    before = log.read_bytes()
    with launch(browser, exe, root) as page:
        click(page, "角色及设置")
        expect(page.get_by_label("点赞及回复过滤关键词")).to_have_value("第二 子回复")
        expect(page.get_by_role("switch", name="评论自动回复")).not_to_be_checked()
        expect(page.locator("#interactionFields")).to_contain_text("请重新确认")
        assert before == log.read_bytes()
        account(page)
        connect(page, "second", "202")
        click(page, "返回设置")
        expect(page.get_by_label("点赞及回复过滤关键词")).to_be_enabled()
        expect(page.get_by_label("点赞及回复过滤关键词")).to_have_value("")
        assert len(writes()) == 2 and len(model.calls) == 1


if __name__ == "__main__":
    with tempfile.TemporaryDirectory(prefix="ahs-interaction-") as base, sync_playwright() as pw:
        folder = Path(base)
        binary = fixture_build(folder, review=True, delivery=True, automation=True)
        edge = pw.chromium.launch(channel="msedge", headless=True)
        with ThreadingHTTPServer(("127.0.0.1", 0), Model) as server:
            server.calls = []
            worker = threading.Thread(target=server.serve_forever, daemon=True)
            worker.start()
            try:
                exercise(edge, folder, binary, server)
            finally:
                server.shutdown()
                worker.join()
                edge.close()
    print("Interaction OK: keyword filter, manual exception, consent, automatic rounds, stop, restart, accounts")
