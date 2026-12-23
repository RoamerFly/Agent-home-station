"""Windows workbench generation, using local synthetic ComfyUI and Bilibili only."""
import json
import os
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
import shutil
import tempfile
import threading
from urllib.parse import parse_qs, urlparse

from playwright.sync_api import expect, sync_playwright
from test_bilibili_library import account, click, connect, fixture_build, launch


class LocalVideo(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def respond(self, value, code=200):
        body = value if isinstance(value, bytes) else json.dumps(value).encode()
        self.send_response(code)
        self.send_header("Content-Length", str(len(body)))
        self.send_header("Content-Type", "video/mp4" if isinstance(value, bytes) else "application/json")
        self.end_headers()
        self.wfile.write(body)

    def do_POST(self):
        assert not self.headers.get("Cookie") and not self.headers.get("Authorization")
        body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        server = self.server
        if self.path == "/prompt":
            assert not any(s in str(body) for s in ("fixture-first", "fixture-csrf", "合成作者"))
            server.submitted.append(body)
            server.job = body["prompt_id"]
            server.phase = "pending"
            if server.lose:
                self.close_connection = True
                return
            self.respond({"prompt_id": server.job})
        elif self.path == f"/api/jobs/{server.job}/cancel":
            server.cancels += 1
            self.respond({"cancelled": True})
        else:
            self.respond({}, 404)

    def do_GET(self):
        server = self.server
        path = urlparse(self.path)
        if path.path == "/system_stats":
            self.respond({"system": {"comfyui_version": "0.45.0"}})
        elif path.path == "/queue":
            self.respond({"queue_pending": [[1, server.job]], "queue_running": []})
        elif path.path == f"/api/jobs/{server.job}":
            done = server.phase == "completed"
            folder = "station-" + (server.job if not server.wrong else "other-job")
            self.respond({"id": server.job, "status": server.phase,
                          "execution_status": {"completed": done, "status_str": "success" if done else ""},
                          "outputs": {"14": {"images": [{"type": "output", "subfolder": folder,
                                                         "filename": "video_00001_.mp4"}]}}})
        elif path.path == "/view":
            assert parse_qs(path.query) == {"subfolder": ["station-" + server.job],
                                            "filename": ["video_00001_.mp4"], "type": ["output"]}
            server.views += 1
            self.respond(server.video)
        else:
            self.respond({}, 404)


def exercise(browser, root, exe, service):
    path = os.pathsep.join({str(Path(shutil.which(p)).parent) for p in ("ffmpeg", "ffprobe")})

    def drafts():
        click(page, "作品管理")
        click(page, "本机草稿与历史")
        pane = page.locator(".cw-generation")
        expect(pane).to_be_visible()
        expect(pane.locator("select")).to_have_value("h3-text-to-video")
        return pane

    def generate(accept=True):
        notices = []
        page.once("dialog", lambda d: (notices.append(d.message), d.accept() if accept else d.dismiss()))
        with page.expect_event("dialog", timeout=3500):
            click(panel, "生成视频")
        assert notices and str(service.server_port) in notices[0] and str(os.getpid()) in notices[0], panel.inner_text()

    def replay(req, **patch):
        return page.request.post(req.url, data={**req.post_data_json, **patch}, headers={
            "Origin": req.all_headers()["origin"], "X-Workbench": req.headers["x-workbench"]})

    with launch(browser, exe, root, decoder_path=path) as page:
        account(page)
        connect(page, "first", "101")
        click(page, "返回设置")
        panel = drafts()
        panel.get_by_label("本机 ComfyUI 端口").fill(str(service.server_port))
        panel.get_by_label("画面描述").fill("江上月色，船从远处驶来")
        panel.get_by_text("生成参数", exact=True).click()
        expect(panel.get_by_label("采样步数")).to_have_value("20")
        panel.get_by_label("宽度").fill("768")
        panel.get_by_label("采样步数").fill("23")
        generate(False)
        assert not service.submitted
        with page.expect_request(lambda r: "/publishing/render?" in r.url and r.post_data_json["action"] == "run") as sent:
            generate()
        expect(panel).to_contain_text("正在排队")
        assert len(service.submitted) == 1
        graph = service.submitted[0]["prompt"]
        assert graph["5"]["inputs"]["width"] == 768 and graph["9"]["inputs"]["steps"] == 23
        assert graph["5"]["inputs"]["prompt"] == "江上月色，船从远处驶来"
        assert graph["14"]["inputs"]["filename_prefix"] == "station-" + service.job + "/video"
        req = sent.value
        assert replay(req).status == 200 and len(service.submitted) == 1
        assert replay(req, inputs={"prompt": "changed"}).status == 409
        assert replay(req, action="plan", inputs={"prompt": "changed", "file": "invalid"}).status == 409
        assert not (root / "publication.log").exists()

    with launch(browser, exe, root, decoder_path=path) as page:
        panel = drafts()
        expect(panel).to_contain_text(service.job)
        service.phase, service.wrong = "completed", True
        click(panel, "刷新进度")
        expect(panel).to_contain_text("输出归属")
        assert not service.views and len(service.submitted) == 1
        service.wrong = False
        click(panel, "刷新进度")
        expect(panel).to_contain_text("成片已登记", timeout=15000)
        expect(panel.locator("video")).to_have_js_property("duration", 16)
        assert service.views == 1
        draft = page.locator(".cw-draft")
        expect(draft.locator("video")).to_have_count(0)
        click(panel, "用作本机草稿")
        expect(draft.locator("video")).to_have_js_property("duration", 16)
        draft.get_by_label("标题").fill("测试生成稿件")
        click(draft, "保存草稿")
        expect(page.locator(".cw-queue")).to_contain_text("测试生成稿件")
        assert not (root / "publication.log").exists()
        assert not list(root.rglob("verify-*"))
        page.reload()
        panel = drafts()
        expect(panel.locator("video")).to_have_js_property("duration", 16)
        assert len(service.submitted) == service.views == 1
        panel.get_by_label("画面描述").fill("模拟回执遗失")
        service.lose = True
        with page.expect_request(lambda r: "/publishing/render?" in r.url and r.post_data_json["action"] == "run") as sent:
            generate()
        req = sent.value
        expect(panel).to_contain_text("提交结果不明")
        click(panel, "刷新进度")
        expect(panel).to_contain_text("正在排队")
        click(panel, "取消生成")
        expect(panel).to_contain_text("正在取消")
        service.phase = "cancelled"
        click(panel, "刷新进度")
        expect(panel).to_contain_text("已取消生成")
        assert service.cancels == 1 and len(service.submitted) == 2
        account(page)
        connect(page, "second", "202")
        panel = drafts()
        expect(panel.get_by_label("画面描述")).to_have_value("")
        expect(panel).not_to_contain_text(service.job)
        expect(panel.locator("video")).not_to_be_visible()
        expect(page.locator(".cw-draft select option")).to_have_count(1)
        assert replay(req).status == 409
        assert len(service.submitted) == 2 and not (root / "publication.log").exists()


if __name__ == "__main__":
    with tempfile.TemporaryDirectory(prefix="ahs-generate-") as tmp, sync_playwright() as pw:
        folder = Path(tmp)
        binary = fixture_build(folder, publishing=True)
        edge = pw.chromium.launch(channel="msedge", headless=True)
        with ThreadingHTTPServer(("127.0.0.1", 0), LocalVideo) as service:
            service.video = (folder / "video.mp4").read_bytes()
            service.job, service.submitted, service.cancels = "", [], 0
            service.views, service.wrong, service.lose = 0, False, False
            worker = threading.Thread(target=service.serve_forever, daemon=True)
            worker.start()
            try:
                exercise(edge, folder, binary, service)
            finally:
                service.shutdown()
                worker.join(5)
                edge.close()
    print("PASS: synthetic video service, consent, recovery, output validation, draft, lost receipt, cancel and account isolation")
