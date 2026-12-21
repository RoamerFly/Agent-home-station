"""Exercise real desktop batch generation with synthetic platform and model."""
import argparse
from http.server import ThreadingHTTPServer
import os
import secrets
from unittest.mock import patch
import json
from pathlib import Path
import tempfile
import threading

from playwright.sync_api import expect, sync_playwright
from test_bilibili_library import Model, account, click, connect, fixture_build, launch
from test_bilibili_station_ai import Provider, serve, setup


class BatchModel(Model):
    def do_POST(self):
        assert self.path == "/v1/chat/completions"
        data = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        text = json.loads(data["messages"][-1]["content"])
        self.server.calls.append(text)
        count = len(self.server.calls)
        if count == 2:
            self.server.pending.set()
            self.server.release.wait(20)
        try:
            if count == 3:
                self.send_error(400)
                return
            self.reply(dict(choices=[dict(message=dict(content="草稿" + text["message"]), finish_reason="stop")]))
        except (ConnectionError, OSError):
            pass


def draft(page, cid):
    return page.locator(f'[data-review-draft-id="{cid}"] textarea')


def confirm(page, label, count):
    prompts = []
    def accept(dialog):
        prompts.append(dialog.message)
        dialog.accept()
    page.once("dialog", accept)
    with page.expect_event("dialog"):
        click(page, label)
    assert prompts and f"生成 {count} 条" in prompts[0], prompts


def exercise(browser, root, exe, model):
    with launch(browser, exe, root) as page:
        account(page)
        connect(page, "first", "101")
        click(page, "返回设置")
        page.locator("#endpoint").fill(f"http://127.0.0.1:{model.server_port}/v1")
        page.locator("#model").fill("test-model")
        page.locator("#credential").fill("synthetic-offline-value")
        click(page, "保存设置")
        expect(page.locator("#saveSettings")).to_be_hidden()
        click(page, "作品与发布")
        click(page, "刷新作品")
        click(page, "刷新评论")
        expect(page.locator(".cw-comment")).to_have_count(4)
        before = (root / "reads.log").read_bytes()
        ignored = page.locator(".cw-comment").filter(has_text="第一条").get_by_label("忽略该评论")
        ignored.check()
        expect(ignored).to_be_enabled()
        page.reload()
        click(page, "作品与发布")
        expect(ignored).to_be_checked()
        prompts = []
        page.once("dialog", lambda d: (prompts.append(d.message), d.dismiss()))
        with page.expect_event("dialog"):
            click(page, "一键回复")
        assert "生成 1 条" in prompts[0] and not model.calls
        ignored.uncheck()
        expect(ignored).to_be_enabled()
        confirm(page, "一键回复", 2)
        assert model.pending.wait(5)
        page.reload()
        click(page, "作品与发布")
        expect(page.locator(".cw-review-progress")).to_contain_text("1 / 2")
        click(page, "取消生成")
        expect(page.locator(".cw-review-progress")).to_contain_text("已停止生成")
        model.release.set()
        expect(draft(page, 101)).to_have_value("草稿第一条")
        expect(draft(page, 103)).to_have_value("")
        expect(page.locator(".cw-inline-review")).to_have_count(2)
        draft(page, 101).fill("人工保留")
        click(page, "保存全部修改")
        expect(page.locator(".cw-public-comments")).to_contain_text("审核修改已保存")
        confirm(page, "继续补写", 1)
        expect(page.locator(".cw-review-progress")).to_contain_text("未返回可用回复")
        expect(draft(page, 101)).to_have_value("人工保留")
        assert len(model.calls) == 3

    with launch(browser, exe, root) as page:
        click(page, "作品与发布")
        expect(draft(page, 101)).to_have_value("人工保留")
        assert len(model.calls) == 3
        confirm(page, "继续补写", 1)
        expect(page.locator(".cw-review-progress")).to_contain_text("已保存 2 条草稿")
        expect(draft(page, 101)).to_have_value("人工保留")
        expect(draft(page, 103)).to_have_value("草稿第二条")
        expect(draft(page, 106)).to_have_count(0)
        assert [call["message"] for call in model.calls] == ["第一条", "第二条", "第二条", "第二条"]
        assert not any(call.get("root") for call in model.calls)
        assert "人工保留" not in str(model.calls)
        assert (root / "reads.log").read_bytes() == before
        draft(page, 103).fill("独立单条修改")
        page.locator('[data-review-draft-id="103"]').get_by_role("button", name="保存修改").click()
        expect(page.locator(".cw-public-comments")).to_contain_text("审核修改已保存")
        page.reload()
        click(page, "作品与发布")
        expect(draft(page, 103)).to_have_value("独立单条修改")
        account(page)
        connect(page, "second", "202")
        click(page, "作品与发布")
        expect(page.locator(".cw-inline-review")).to_have_count(0)
        expect(page.locator("body")).not_to_contain_text("人工保留")


def station_batch(browser, root, exe, package):
    with ThreadingHTTPServer(("127.0.0.1", 0), Provider) as model, patch.dict(os.environ, LOCALAPPDATA=str(root)):
        model.calls, model.hold = [], False
        worker = threading.Thread(target=model.serve_forever, daemon=True)
        worker.start()
        try:
            with serve(package, root / "站点", secrets.token_hex(20), with_origin=True) as (request, origin):
                setup(request, f"http://127.0.0.1:{model.server_port}/v1")
                station = browser.new_page()
                station.goto(origin)
                station.locator("#settings-tab").click(timeout=10000)
                station.locator("#bili-ai-grant").click(timeout=10000)
                expect(station.locator("#bili-ai-revoke")).to_be_visible()
                with launch(browser, exe, root) as page:
                    account(page)
                    connect(page, "first", "101")
                    click(page, "返回设置")
                    page.locator("#source").select_option("station")
                    page.locator("#inherit").check()
                    click(page, "保存设置")
                    expect(page.locator("#saveSettings")).to_be_hidden()
                    click(page, "作品与发布")
                    expect(draft(page, 101)).to_have_value("人工保留")
                    draft(page, 103).fill("")
                    click(page, "保存全部修改")
                    expect(page.locator(".cw-public-comments")).to_contain_text("审核修改已保存")
                    confirm(page, "一键回复", 1)
                    expect(draft(page, 103)).to_have_value("station-fixture 建议")
                    expect(draft(page, 101)).to_have_value("人工保留")
                    assert len(model.calls) == 1
                    for auth, data in model.calls:
                        assert auth == "Bearer synthetic-station-value"
                        assert "工作站合成角色" in data["messages"][0]["content"]
                        assert "人工保留" not in str(data)
                station.close()
        finally:
            model.shutdown()
            worker.join()
    print("Station batch OK: explicit new source, inherited role, existing manual text preserved")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--package", type=Path)
    args = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="ahs-review-") as base:
        root = Path(base)
        exe = fixture_build(root, review=True)
        with sync_playwright() as pw, ThreadingHTTPServer(("127.0.0.1", 0), BatchModel) as model:
            model.calls, model.pending, model.release = [], threading.Event(), threading.Event()
            worker = threading.Thread(target=model.serve_forever, daemon=True)
            worker.start()
            browser = pw.chromium.launch(channel="msedge", headless=True)
            try:
                exercise(browser, root, exe, model)
                if args.package:
                    station_batch(browser, root, exe, args.package.resolve(strict=True))
            finally:
                model.release.set()
                model.shutdown()
                worker.join()
                browser.close()
    print("Review OK: unanswered roots only, persisted ignores, reconnect, cancel, edit, failure, restart, resume, switch")
