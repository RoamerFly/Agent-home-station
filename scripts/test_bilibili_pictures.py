"""Check image comments in the original creator UI using localhost fixtures only."""
import argparse
from http.server import ThreadingHTTPServer
import json
import os
from pathlib import Path
import secrets
import tempfile
import threading
from unittest.mock import patch

from playwright.sync_api import expect, sync_playwright
from test_bilibili_chat import build_station
from test_bilibili_library import Model, account, click, connect, fixture_build, launch
from test_bilibili_review import confirm, draft
from test_bilibili_station_ai import setup, serve


class Vision(Model):
    def do_POST(self):
        body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        self.server.calls.append((self.headers["Authorization"], body))
        parts = body["messages"][-1]["content"]
        answer = "合成识别结果" if isinstance(parts, list) else "模拟草稿"
        self.reply(dict(choices=[dict(message=dict(content=answer), finish_reason="stop")],
                        usage=dict(prompt_tokens=20, completion_tokens=8)))


def identify(page, row, model, frames, source):
    start = len(model.calls)
    prompts = []
    def accept(dialog):
        prompts.append(dialog.message)
        dialog.accept()
    page.once("dialog", accept)
    click(row, "识别图片")
    expect(row).to_contain_text("合成识别结果", timeout=8000)
    assert len(prompts) == 1 and "station-fixture" in prompts[0] and "1 张附件" in prompts[0]
    assert len(model.calls) == start + 1
    key, data = model.calls[-1]
    assert key == f"Bearer synthetic-{source}-value"
    assert not any(x in str(data) for x in ("合成角色", "hdslb.com", "fixture-first", "fixture-csrf"))
    parts = data["messages"][-1]["content"]
    images = [x["image_url"]["url"] for x in parts if x["type"] == "image_url"]
    assert len(set(images)) == len(images) == frames
    assert all(x.startswith("data:image/jpeg;base64,") for x in images)
    click(row, "收起识别")
    click(row, "识别图片")
    expect(row).to_contain_text("合成识别结果")
    assert len(model.calls) == start + 1


def exercise(browser, root, exe, package, model):
    endpoint = f"http://127.0.0.1:{model.server_port}/v1"
    with launch(browser, exe, root) as page:
        account(page)
        connect(page, "first", "101")
        click(page, "返回设置")
        page.locator("#endpoint").fill(endpoint)
        page.locator("#model").fill("station-fixture")
        page.locator("#credential").fill("synthetic-independent-value")
        page.locator("#role").fill("应用合成角色")
        click(page, "保存设置")
        click(page, "作品与发布")
        click(page, "刷新作品")
        click(page, "刷新评论")
        expect(page.locator(".cw-comment")).to_have_count(4)
        def picture_url():
            return page.locator(".cw-comment-images img").first.get_attribute("src")

        def status(url):
            return page.evaluate("url => fetch(url).then(response => response.status)", url)

        first = picture_url()
        assert status(first) == 200
        click(page, "刷新评论")
        expect(page.locator(".cw-comment-images img").first).not_to_have_attribute("src", first)
        assert status(first) == 404
        current = picture_url()
        before = (root / "reads.log").read_bytes()
        assert b"/bfs/photo.png" in before and b"/bfs/animation.gif" in before
        root_row = page.locator(".cw-comment").filter(has_text="访客甲")
        expect(root_row.locator(".cw-comment-images img")).to_have_js_property("naturalWidth", 80)
        expect(page.locator(".cw-comment").filter(has_text="第二条")).to_contain_text("评论图片不完整")
        click(page, "一键回复")
        expect(page.locator("body")).to_contain_text("缺图或尚未识别")
        page.once("dialog", lambda d: d.dismiss())
        with page.expect_event("dialog", timeout=5000):
            click(root_row, "识别图片")
        expect(root_row.get_by_text("识别图片", exact=True)).to_be_visible()
        assert not model.calls
        identify(page, root_row, model, 1, "independent")
        click(root_row, "AI 回复")
        expect(page.locator("#suggestion")).to_have_text("模拟草稿")
        assert "合成识别结果" in str(model.calls[-1]) and "data:image" not in str(model.calls[-1])
        page.locator("#dismiss").click()
        page.locator("#cancelEdit").click()
        page.locator(".cw-comment").filter(has_text="作者根评论").locator(".cw-thread-actions button").click()
        child = page.locator(".cw-public-replies").filter(has_text="子回复")
        expect(child.locator(".cw-comment-images img")).to_have_js_property("naturalWidth", 30)
        identify(page, child, model, 3, "independent")
        confirm(page, "一键回复", 2)
        expect(draft(page, 106)).to_have_value("模拟草稿")
        expect(draft(page, 101)).to_have_value("模拟草稿")
        assert all("合成识别结果" in str(x) for x in model.calls[-2:])
        assert before == (root / "reads.log").read_bytes()
        page.locator('[data-review-draft-id="101"]').get_by_role("button", name="发送", exact=True).click()
        expect(page.get_by_role("dialog", name="核对发送内容")).to_contain_text("含 1 张附件")
        click(page, "返回修改")
        expect(page.locator("body")).to_contain_text("总消耗 140 Token")
        with patch.dict(os.environ, LOCALAPPDATA=str(root)), serve(package, root / "站点", secrets.token_hex(20), with_origin=True) as (request, origin):
            setup(request, endpoint)
            assert request("/api/local/workbench-ai", dict(action="grant"))["active"]
            click(page, "角色及设置")
            page.locator("#source").select_option("station")
            page.locator("#inherit").check()
            click(page, "保存设置")
            click(page, "作品与发布")
            start = len(model.calls)
            click(root_row, "识别图片")
            expect(root_row).to_contain_text("允许 B 站识图")
            assert len(model.calls) == start
            station = browser.new_page()
            station.goto(origin)
            station.locator("#settings-tab").click(timeout=10000)
            station.locator("#bili-ai-revoke").click(timeout=10000)
            station.locator("#bili-ai-vision").check()
            station.locator("#bili-ai-grant").click()
            expect(station.locator("#bili-ai-revoke")).to_be_visible()
            assert request("/api/local/workbench-ai")["vision"]
            click(root_row, "识别图片")
            expect(root_row).to_contain_text("工作站未连接")
            click(page, "角色及设置")
            click(page, "保存设置")
            expect(page.locator("#saveSettings")).not_to_be_visible()
            station.close()
            identify(page, root_row, model, 1, "station")
            assert not request("/api/local/workbench-ai", dict(action="revoke"))["active"]
            click(root_row, "收起识别")
            click(root_row, "识别图片")
            expect(root_row).to_contain_text("工作站")
            assert len(model.calls) == start + 1
        account(page)
        connect(page, "second", "202")
        assert status(current) == 404


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--package", type=Path)
    args = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="ahs-pictures-") as base, sync_playwright() as pw:
        folder = Path(base)
        station = args.package.resolve(strict=True) if args.package else build_station(folder)
        binary = fixture_build(folder, review=True, pictures=True, delivery=True)
        edge = pw.chromium.launch(channel="msedge", headless=True)
        with ThreadingHTTPServer(("127.0.0.1", 0), Vision) as server:
            server.calls = []
            worker = threading.Thread(target=server.serve_forever, daemon=True)
            worker.start()
            try:
                exercise(edge, folder, binary, station, server)
            finally:
                server.shutdown()
                worker.join(5)
                edge.close()
    print("PASS: image comments, GIF, consent, generation, independent and station isolation")
