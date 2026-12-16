"""Exercise account-bound interaction settings with isolated fixtures and a loopback model."""
import argparse
from http.server import ThreadingHTTPServer
from pathlib import Path
import tempfile
import threading

from playwright.sync_api import expect, sync_playwright
from test_bilibili_library import click, launch
from test_bilibili_station_ai import Provider
from test_douyin_ai import seed
from test_douyin_desktop import build


def keywords(page):
    return page.get_by_label("点赞及回复过滤关键词", exact=True)


def save_words(page, text):
    field = keywords(page)
    field.fill(text)
    with page.expect_response("**/api/interaction") as r:
        field.press("Enter")
    assert r.value.ok
    expect(field).to_have_value(" ".join(text.split()))
    expect(page.locator("#interactionFields")).to_contain_text("已保存" if text.strip() else "已关闭")


def exercise(browser, exe, fixture, root, model, output):
    folder = root / "AgentHome/Workbenches/douyin/Library"
    log, mode = folder / "browser.log", folder / "scenario"
    with launch(browser, fixture, root) as page:
        click(page, "作品与发布")
        click(page, "账号与授权")
        grant = page.get_by_label("允许点赞和取消点赞")
        grant.check()
        expect(grant).to_be_enabled()
    before = log.read_bytes()
    with launch(browser, exe, root) as page:
        click(page, "角色及设置")
        expect(keywords(page)).to_be_enabled()
        save_words(page, "  哪里   匹配测试  ")
        assert not model.calls
        if output:
            output.mkdir(exist_ok=True, parents=True)
            page.locator("#saveSettings").scroll_into_view_if_needed()
            page.screenshot(path=output / "keywords.png")
        page.locator("#source").select_option("independent")
        page.locator("#endpoint").fill(f"http://127.0.0.1:{model.server_port}/v1")
        page.locator("#model").fill("independent-fixture")
        page.locator("#credential").fill("synthetic-independent-value")
        with page.expect_response("**/api/settings/save"):
            page.locator("#saveSettings").click()
    with launch(browser, exe, root) as page:
        click(page, "角色及设置")
        expect(keywords(page)).to_have_value("哪里 匹配测试")
        click(page, "作品与发布")
        click(page, "一键点赞")
        modal = page.get_by_role("dialog", name="核对点赞范围")
        expect(modal).to_contain_text("命中关键词 1 条")
        expect(modal).to_contain_text("这是楼中楼内容")
        expect(modal).not_to_contain_text("这里是哪里")
        click(modal, "返回")
        messages = []
        def confirm(d):
            messages.append(d.message)
            d.accept()
        page.on("dialog", confirm)
        click(page, "一键回复")
        progress = page.locator(".cw-review-progress")
        expect(progress).to_contain_text("已保存 1 条草稿", timeout=12000)
        expect(progress).to_contain_text("按关键词跳过 1 条")
        assert "按关键词跳过 1 条" in messages[0]
        assert len(model.calls) == 1
        payload = str(model.calls[0][1])
        assert "这是楼中楼内容" in payload and "这里是哪里" not in payload and "匹配测试" not in payload
        expect(page.get_by_label("加入本批")).to_have_count(1)
        click(page, "角色及设置")
        save_words(page, "哪里 楼中楼")
        click(page, "作品与发布")
        expect(progress).to_contain_text("重新核对")
        click(page, "一键点赞")
        expect(page.locator(".cw-public-comments")).to_contain_text("命中关键词 2 条")
        click(page, "一键回复")
        expect(progress).to_contain_text("按关键词跳过 2 条")
        assert len(model.calls) == 1 and before == log.read_bytes()
        # Change the filter after dispatch but before a late model response.
        click(page, "角色及设置")
        save_words(page, "楼中楼")
        model.hold = True
        click(page, "作品与发布")
        click(page, "一键回复")
        expect(page.get_by_role("button", name="取消生成")).to_be_visible()
        assert model.pending.wait(5)
        click(page, "角色及设置")
        save_words(page, "哪里 楼中楼")
        model.resume.set()
        click(page, "作品与发布")
        expect(progress).to_contain_text("重新核对", timeout=10000)
        expect(page.get_by_role("button", name="取消生成")).to_have_count(0)
        assert len(model.calls) == 2 and before == log.read_bytes()
    with launch(browser, fixture, root) as page:
        page.on("dialog", lambda d: d.accept())
        click(page, "作品与发布")
        body = page.locator(".cw-public-comment-body").first
        click(body, "回复")
        expect(page.get_by_label("回复草稿")).to_have_value("")
        click(body, "取消")
        click(body, "点赞")
        expect(body).to_contain_text("取消点赞")
        mode.write_text("second", "utf8")
        click(page, "账号与授权")
        click(page, "切换账号")
        click(page, "确认登录并读取公开作品")
        read = page.get_by_label("读取作品评论")
        read.check()
        expect(read).to_be_enabled()
        click(page, "角色及设置")
        expect(keywords(page)).to_be_enabled()
        expect(keywords(page)).to_have_value("")
        save_words(page, "乙账号")
        mode.write_text("", "utf8")
        click(page, "管理账号与授权")
        click(page, "切换账号")
        click(page, "确认登录并读取公开作品")
        read.check()
        expect(read).to_be_enabled()
        grant = page.get_by_label("允许点赞和取消点赞")
        expect(grant).not_to_be_checked()
        grant.check()
        expect(grant).to_be_enabled()
        click(page, "角色及设置")
        expect(keywords(page)).to_have_value("哪里 楼中楼")
        save_words(page, "  ")
    with launch(browser, exe, root) as page:
        click(page, "角色及设置")
        expect(keywords(page)).to_be_enabled()
        expect(keywords(page)).to_have_value("")
        click(page, "作品与发布")
        click(page, "一键点赞")
        modal = page.get_by_role("dialog", name="核对点赞范围")
        expect(modal).to_contain_text("这是楼中楼内容")
        expect(modal).not_to_contain_text("命中关键词")
        click(modal, "返回")
        assert len(model.calls) == 2


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--exe", type=Path)
    parser.add_argument("--output", type=Path)
    args = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="ahs-douyin-filter-") as temp, sync_playwright() as pw:
        root = Path(temp)
        fixture = build(root)
        exe = args.exe.resolve(strict=True) if args.exe else fixture
        browser = pw.chromium.launch(channel="msedge", headless=True)
        seed(browser, fixture, root)
        with ThreadingHTTPServer(("127.0.0.1", 0), Provider) as model:
            model.calls, model.hold, model.retry = [], False, False
            model.pending, model.resume = threading.Event(), threading.Event()
            worker = threading.Thread(target=model.serve_forever, daemon=True)
            worker.start()
            try:
                exercise(browser, exe, fixture, root, model, args.output)
            finally:
                model.resume.set()
                browser.close()
                model.shutdown()
                worker.join()
    print("PASS: account isolation, clear and restart, manual like, filtered batch likes and model inputs")
