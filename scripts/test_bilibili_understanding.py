"""Exercise both work-understanding paths in Edge with local synthetic video and models."""
import argparse
import json
import os
import secrets
import tempfile
import threading
from http.server import ThreadingHTTPServer
from pathlib import Path
from unittest.mock import patch

from playwright.sync_api import expect, sync_playwright

from test_bilibili_chat import build_station
from test_bilibili_library import Model, account, click, connect, fixture_build, launch
from test_bilibili_station_ai import serve, setup


class Observer(Model):
    def do_POST(self):
        body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        draft = "work_understanding" in body["messages"][0]["content"]
        log = self.server.drafts if draft else self.server.calls
        log.append((self.headers["Authorization"], body))
        vision = isinstance(body["messages"][-1]["content"], list)
        if self.server.hold and vision:
            self.server.entered.set()
            self.server.release.wait(15)
        answer = "画面中有移动的彩色图案" if vision else "合成作品解读 · 时间与色彩"
        if "常用表现手法" in body["messages"][0]["content"]:
            answer = "合成兴趣报告 · 色彩与运动"
        if draft:
            answer = "合成文字建议"
        try:
            self.reply(dict(choices=[dict(message=dict(content=answer), finish_reason="stop")],
                            usage=dict(prompt_tokens=20, completion_tokens=8)))
        except OSError:
            pass


def check_pair(model, source, inherit):
    (first, frames), (second, text) = model.calls[-2:]
    assert first == second == f"Bearer synthetic-{source}-value"
    parts = frames["messages"][-1]["content"]
    images = [p["image_url"]["url"] for p in parts if p["type"] == "image_url"]
    assert len(images) == len(set(images)) == 12
    assert all(im.startswith("data:image/jpeg;base64,") for im in images)
    assert all(t in parts[0]["text"] for t in ("16.00", "0.67", "8.67", "15.33"))
    assert "合成角色" not in str(frames)
    assert ("工作站合成角色" in str(text)) == inherit
    assert all(t in str(text) for t in ("应用合成角色", "本机作品101", "作品介绍", "画面中有移动的彩色图案"))
    assert "data:image" not in str(text)
    assert not any(t in str((frames, text)) for t in ("fixture-first", "fixture-csrf", "bilivideo.com"))


def exercise(browser, root, exe, package, model):
    endpoint = f"http://127.0.0.1:{model.server_port}/v1"
    log = root / "reads.log"

    def prompt(accept=True):
        notices = []

        def reply(dialog):
            notices.append(dialog.message)
            dialog.accept() if accept else dialog.dismiss()
        page.once("dialog", reply)
        with page.expect_event("dialog"):
            click(page, "生成作品解读")
        return notices[0]

    def interests(source):
        before = len(model.calls)
        click(page, "角色及设置")
        panel = page.locator(".cw-interest-panel")
        notices = []
        page.once("dialog", lambda d: (notices.append(d.message), d.accept()))
        click(panel, "分析我的作品")
        expect(panel).to_contain_text("合成兴趣报告")
        assert len(notices) == 1 and "1 件作品" in notices[0]
        assert len(model.calls) == before + 1
        key, data = model.calls[-1]
        assert key == f"Bearer synthetic-{source}-value"
        assert "画面中有移动的彩色图案" in str(data) and "本机作品101" in str(data)
        assert "测试号主说明" not in str(data) and "合成角色" not in str(data)
        click(panel, "分析我的作品")
        expect(panel.get_by_text("分析我的作品", exact=True)).to_be_enabled()
        assert len(model.calls) == before + 1
        click(page, "作品与发布")
        saved()

    def reply(source, use, *, refresh=False):
        if refresh:
            click(page, "刷新评论")
        expect(page.locator(".cw-comment")).to_have_count(4)
        before = log.read_bytes()
        count = len(model.drafts)
        click(page.locator(".cw-comment").filter(has_text="访客甲"), "AI 回复")
        expect(page.locator("#suggestion")).to_have_text("合成文字建议")
        expect(page.locator("#draftStatus")).to_contain_text("已参考作品解读" if use else "请核对后采用")
        assert len(model.drafts) == count + 1 and before == log.read_bytes()
        key, data = model.drafts[-1]
        assert key == f"Bearer synthetic-{source}-value"
        assert ("工作站合成角色" in str(data)) == (source == "station")
        comment = json.loads(data["messages"][-1]["content"])
        assert comment["message"] == "第一条"
        assert comment.get("work_understanding") == ("合成作品解读 · 时间与色彩" if use else None)
        assert "画面中有移动" not in str(data) and "data:image" not in str(data)
        page.locator("#dismiss").click()
        page.locator("#cancelEdit").click()

    def saved():
        expect(page.get_by_text("合成作品解读 · 时间与色彩", exact=True)).to_be_visible(timeout=15000)
        expect(page.get_by_text("12 帧", exact=False)).to_be_visible()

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
        expect(page.get_by_label("号主备注")).to_be_enabled()
        assert "12 帧" in prompt(False)
        expect(page.get_by_text("生成作品解读", exact=True)).to_be_visible()
        assert not model.calls
        assert "独立 AI" in prompt()
        saved()
        assert len(model.calls) == 2
        check_pair(model, "independent", False)
        click(page, "刷新作品")
        expect(page.get_by_role("button", name="刷新作品", exact=True)).to_be_enabled()
        saved()
        assert len(model.calls) == 2
        (root / "interrupt").touch()
        page.once("dialog", lambda d: d.accept())
        click(page, "更新解读")
        expect(page.locator(".cw-recognition .cw-status.error")).to_be_visible()
        (root / "interrupt").unlink()
        saved()
        assert len(model.calls) == 2
        page.get_by_text("查看画面观察").click()
        expect(page.get_by_text("画面中有移动的彩色图案", exact=True)).to_be_visible()
        click(page, "执行回合")
        for name in ("画面识别", "作品解读"):
            expect(page.locator(".cw-round-list")).to_contain_text(name + " · 独立 AI")
        before = log.read_bytes()

    with launch(browser, exe, root) as page:
        click(page, "作品与发布")
        saved()
        assert len(model.calls) == 2 and log.read_bytes() == before
        reply("independent", True, refresh=True)
        before = log.read_bytes()
        page.get_by_label("号主备注").fill("测试号主说明")
        click(page, "保存备注")
        expect(page.get_by_text("生成作品解读", exact=True)).to_be_visible()
        reply("independent", False)
        assert "复用" in prompt()
        saved()
        assert len(model.calls) == 3 and "测试号主说明" in str(model.calls[-1])
        interests("independent")
        assert log.read_bytes() == before
        with patch.dict(os.environ, LOCALAPPDATA=str(root)), serve(package, root / "站点", secrets.token_hex(20), with_origin=True) as (request, origin):
            setup(request, endpoint)
            assert request("/api/local/workbench-ai", dict(action="grant", vision=True))["active"]
            click(page, "角色及设置")
            page.locator("#source").select_option("station")
            page.locator("#inherit").check()
            click(page, "保存设置")
            click(page, "作品与发布")
            click(page, "生成作品解读")
            expect(page.locator("body")).to_contain_text("单独允许本人视频解读")
            assert len(model.calls) == 4
            station = browser.new_page()
            station.goto(origin)
            station.locator("#settings-tab").click(timeout=10000)
            station.locator("#bili-ai-revoke").click(timeout=10000)
            station.locator("#bili-ai-work-video").check()
            station.locator("#bili-ai-grant").click()
            expect(station.locator("#bili-ai-revoke")).to_be_visible()
            grant = request("/api/local/workbench-ai")
            assert grant["work_video"] and not grant["vision"]
            station.close()
            click(page, "角色及设置")
            click(page, "保存设置")
            expect(page.locator("#saveSettings")).not_to_be_visible()
            assert "继承工作站人格" in prompt()
            saved()
            assert len(model.calls) == 6
            check_pair(model, "station", True)
            reply("station", True)
            interests("station")
            assert not request("/api/local/workbench-ai", dict(action="revoke"))["active"]
            click(page, "作品与发布")
            click(page, "生成作品解读")
            expect(page.locator("body")).to_contain_text("工作站未连接")
            assert len(model.calls) == 7
        click(page, "角色及设置")
        page.locator("#source").select_option("independent")
        page.locator("#endpoint").fill(endpoint)
        page.locator("#model").fill("station-fixture")
        page.locator("#credential").fill("synthetic-independent-value")
        page.locator("#role").fill("应用合成角色")
        click(page, "保存设置")
        click(page, "作品与发布")
        model.hold = True
        assert "独立 AI" in prompt()
        assert model.entered.wait(10)
        click(page, "停止解读")
        expect(page.locator("body")).to_contain_text("已停止解读")
        model.hold = False
        model.release.set()
        assert "独立 AI" in prompt()
        saved()
        assert len(model.calls) == 10
        check_pair(model, "independent", False)
        page.once("dialog", lambda d: d.accept())
        click(page, "更新解读")
        expect(page.get_by_role("button", name="更新解读", exact=True)).to_be_visible(timeout=15000)
        assert len(model.calls) == 12
        check_pair(model, "independent", False)
        reply("independent", True)
        notices = []
        before = log.read_bytes()
        page.once("dialog", lambda d: (notices.append(d.message), d.accept()))
        click(page, "一键回复")
        expect(page.locator(".cw-review-progress")).to_contain_text("已保存 2 条草稿")
        assert len(notices) == 1 and "作品解读文字" in notices[0]
        assert len(model.drafts) == 6 and log.read_bytes() == before
        for auth, req in model.drafts[-2:]:
            comment = json.loads(req["messages"][-1]["content"])
            assert comment["work_understanding"] == "合成作品解读 · 时间与色彩"
            assert auth == "Bearer synthetic-independent-value" and "工作站合成角色" not in str(req)
            assert not comment.get("root")
        account(page)
        connect(page, "second", "202")
        click(page, "返回设置")
        click(page, "作品与发布")
        click(page, "刷新作品")
        expect(page.locator(".cw-work-row")).to_contain_text("本机作品202")
        expect(page.get_by_text("生成作品解读", exact=True)).to_be_visible()
        expect(page.locator("body")).not_to_contain_text("合成作品解读")
        assert len(model.calls) == 12
        click(page, "角色及设置")
        expect(page.locator(".cw-interest-panel")).not_to_contain_text("合成兴趣报告")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--package", type=Path)
    args = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="ahs-video-") as base, sync_playwright() as pw:
        folder = Path(base)
        station = args.package.resolve(strict=True) if args.package else build_station(folder)
        binary = fixture_build(folder, review=True)
        edge = pw.chromium.launch(channel="msedge", headless=True)
        with ThreadingHTTPServer(("127.0.0.1", 0), Observer) as server:
            server.calls, server.drafts, server.hold = [], [], False
            server.entered, server.release = threading.Event(), threading.Event()
            worker = threading.Thread(target=server.serve_forever, daemon=True)
            worker.start()
            try:
                exercise(edge, folder, binary, station, server)
            finally:
                server.release.set()
                server.shutdown()
                worker.join(5)
                edge.close()
    print("PASS: work video frames, consent, note reuse, cache, direct and batch drafts, isolation, station grants, cancellation and account switch")
