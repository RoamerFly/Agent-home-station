"""Real temporary MP4/WAV handling and local synthetic ASR in the Windows workbench."""
from email import policy
from email.parser import BytesParser
from http.server import ThreadingHTTPServer
from io import BytesIO
import json
import os
from pathlib import Path
import secrets
import shutil
import subprocess
import tempfile
import threading
from unittest.mock import patch
import wave

from playwright.sync_api import expect, sync_playwright
from test_bilibili_library import SOURCE, account, click, connect, fixture_build, launch
from test_bilibili_station_ai import serve, setup
from test_bilibili_understanding import Observer


class AudioServer(Observer):
    def do_POST(self):
        if self.path != "/v1/audio/transcriptions":
            return super().do_POST()
        assert "Authorization" not in self.headers and "Cookie" not in self.headers
        data = self.rfile.read(int(self.headers["Content-Length"]))
        assert b"synthetic-" not in data and b"fixture-first" not in data
        parts = BytesParser(policy=policy.default).parsebytes(
            b"Content-Type: " + self.headers["Content-Type"].encode() + b"\r\n\r\n" + data)
        model, audio = list(parts.iter_parts())
        assert model.get_payload(decode=True) == b"test-asr"
        with wave.open(BytesIO(audio.get_payload(decode=True))) as stream:
            assert stream.getframerate() == 16000 and stream.getsampwidth() == 2 and stream.getnchannels() == 1
            self.server.pages.append(stream.getnframes() / 16000)
        if self.server.pause_at == len(self.server.pages):
            self.server.paused.set()
            self.server.resume.wait(15)
            return
        if self.server.fail_at == len(self.server.pages):
            self.send_error(500)
        else:
            self.reply({"text": "独立本机合成转写"})


def station_fixture(root):
    package = root / "工作站音频测试"
    binary = package / "data/main_setting/runtime/agent-home-station-server.exe"
    binary.parent.mkdir(parents=True)
    (package / "applications").mkdir()
    (package / "publictools").mkdir()
    source = SOURCE / "internal/station/workbench_ai_windows.go"
    marker = "version: a.chat.home.localStationASRVersion, transcribe: a.chat.home.transcribeLocalStationAudio"
    original = source.read_text("utf8")
    assert original.count(marker) == 1
    mock = root / "asr.go"
    mock.write_text(original.replace(marker, """
        version:func(context.Context)(string,error){return "test-local-version",nil},
        transcribe:func(_ context.Context,wav []byte,check func()error)(string,error){
            if len(wav)<32000 || string(wav[:4])!="RIFF"{return "",errModelScopeChanged}
            return "工作站本机合成转写",check()
        }"""), "utf8")
    overlay = root / "asr.json"
    overlay.write_text(json.dumps({"Replace": {str(source): str(mock)}}), "utf8")
    subprocess.run(["go", "build", "-overlay", overlay, "-o", binary, "./cmd/agent-home-station"],
                   cwd=SOURCE, check=True, timeout=180)
    return package


def consent(page, label, accept=True):
    messages = []
    def reply(dialog):
        messages.append(dialog.message)
        dialog.accept() if accept else dialog.dismiss()
    page.once("dialog", reply)
    with page.expect_event("dialog", timeout=10000):
        click(page, label)
    return messages[0]


def exercise(browser, root, exe, package, model):
    endpoint = f"http://127.0.0.1:{model.server_port}/v1"
    path = os.pathsep.join({str(Path(shutil.which(program)).parent) for program in ("ffmpeg", "ffprobe")})
    with launch(browser, exe, root) as page:
        account(page)
        connect(page, "first", "101")
        click(page, "返回设置")
        page.locator("#endpoint").fill(endpoint)
        page.locator("#model").fill("station-fixture")
        page.locator("#credential").fill("synthetic-independent-value")
        click(page, "保存设置")
        click(page, "作品与发布")
        click(page, "刷新作品")
        page.get_by_text("本机音轨转写", exact=True).click()
        page.get_by_label("本机服务端口").fill(str(model.server_port))
        page.get_by_label("转写模型名").fill("test-asr")
        click(page, "开始转写")
        expect(page.locator(".cw-recognition .cw-status.error")).to_contain_text("FFprobe")
        assert not model.calls and not model.pages

    with launch(browser, exe, root, decoder_path=path) as page:
        click(page, "作品与发布")
        page.get_by_text("本机音轨转写", exact=True).click()
        page.get_by_label("本机服务端口").fill(str(model.server_port))
        page.get_by_label("转写模型名").fill("test-asr")
        consent(page, "开始转写")
        expect(page.locator(".cw-recognition .cw-status.error")).to_contain_text("没有音轨", timeout=12000)
        assert not model.pages and not model.calls
    # Add a tone to the same synthetic test image, then exercise a multi-page range.
    subprocess.run(["ffmpeg", "-nostdin", "-loglevel", "error", "-stream_loop", "2", "-i", root / "video.mp4",
                    "-f", "lavfi", "-i", "sine=frequency=450:sample_rate=48000:duration=38",
                    "-t", "38", "-c:v", "copy", "-c:a", "aac", root / "with-audio.mp4"], check=True, timeout=30)
    (root / "with-audio.mp4").replace(root / "video.mp4")
    with launch(browser, exe, root, decoder_path=path) as page:
        click(page, "作品与发布")
        page.get_by_text("本机音轨转写", exact=True).click()
        page.get_by_label("本机服务端口").fill(str(model.server_port))
        page.get_by_label("转写模型名").fill("test-asr")
        page.get_by_label("起点（秒）").fill("2")
        page.get_by_label("时长（秒）").fill("34")
        assert "127.0.0.1" in consent(page, "开始转写", False)
        assert not model.calls and not model.pages
        model.fail_at = 2
        consent(page, "开始转写")
        page.get_by_text("查看音轨转写", exact=True).click(timeout=15000)
        expect(page.locator("div.cw-recognition")).to_contain_text("可从 32.000 秒继续")
        assert model.pages == [30, 4] and not model.calls
        page.get_by_label("时长（秒）").fill("4")
        assert "第 32 秒" in consent(page, "从上次末尾继续")
        expect(page.locator("div.cw-recognition")).to_contain_text("[32.000–36.000 秒]", timeout=15000)
        assert model.pages == [30, 4, 4] and not model.calls
        assert "转写文字" in consent(page, "结合转写解读", False)
        assert not model.calls
        consent(page, "结合转写解读")
        expect(page.locator("div.cw-recognition")).to_contain_text("合成作品解读", timeout=18000)
        assert len(model.calls) == 2 and "独立本机合成转写" not in str(model.calls[0])
        text = json.loads(model.calls[1][1]["messages"][-1]["content"])
        assert text["audio_transcript"] == "[2.000–32.000 秒] 独立本机合成转写\n[32.000–36.000 秒] 独立本机合成转写"
        assert "工作站合成角色" not in str(model.calls)
    assert not list(root.rglob("audio-*/source.mp4")) and not list(root.rglob("*.wav"))
    with launch(browser, exe, root, decoder_path=path) as page:
        click(page, "作品与发布")
        expect(page.locator("div.cw-recognition")).to_contain_text("转写 2.000–36.000 秒")
        page.get_by_text("查看音轨转写", exact=True).click()
        expect(page.locator("div.cw-recognition")).to_contain_text("独立本机合成转写")
        assert len(model.calls) == 2 and len(model.pages) == 3
        page.get_by_text("本机音轨转写", exact=True).click()
        page.get_by_label("本机服务端口").fill(str(model.server_port))
        page.get_by_label("转写模型名").fill("test-asr")
        model.pause_at = 5
        consent(page, "开始转写")
        assert model.paused.wait(10)
        click(page, "停止转写")
        model.resume.set()
        expect(page.locator("div.cw-recognition")).to_contain_text("已保存至 30.000 秒")
        assert len(model.pages) == 5 and len(model.calls) == 2
        with patch.dict(os.environ, LOCALAPPDATA=str(root)), serve(package, root/"站点", secrets.token_hex(20), with_origin=True) as (request, origin):
            setup(request, endpoint)
            assert request("/api/local/workbench-ai", dict(action="grant", work_video=True))["active"]
            click(page, "角色及设置")
            page.locator("#source").select_option("station")
            page.locator("#inherit").check()
            click(page, "保存设置")
            click(page, "作品与发布")
            expect(page.locator("div.cw-recognition")).not_to_contain_text("独立本机合成转写")
            page.get_by_text("本机音轨转写", exact=True).click()
            expect(page.get_by_label("本机服务端口")).to_have_count(0)
            click(page, "开始转写")
            expect(page.locator(".cw-recognition .cw-status.error")).to_contain_text("单独开启")
            station = browser.new_page()
            station.goto(origin)
            station.locator("#settings-tab").click(timeout=10000)
            station.locator("#bili-ai-revoke").click(timeout=10000)
            expect(station.locator("#bili-ai-grant")).to_be_visible()
            expect(station.locator("#bili-ai-work-video")).not_to_be_checked()
            station.locator("#bili-ai-work-video").check()
            station.locator("#bili-ai-work-audio").check()
            station.locator("#bili-ai-grant").click()
            expect(station.locator("#bili-ai-revoke")).to_be_visible()
            assert request("/api/local/workbench-ai")["work_audio"]
            station.close()
            click(page, "角色及设置")
            click(page, "保存设置")
            click(page, "作品与发布")
            page.get_by_text("本机音轨转写", exact=True).click()
            assert "工作站本机" in consent(page, "开始转写")
            page.get_by_text("查看音轨转写", exact=True).click(timeout=15000)
            expect(page.locator("div.cw-recognition")).to_contain_text("工作站本机合成转写")
            assert len(model.calls) == 2 and len(model.pages) == 5
            consent(page, "结合转写解读")
            expect(page.locator("div.cw-recognition")).to_contain_text("合成作品解读", timeout=18000)
            assert len(model.calls) == 4
            assert "工作站本机合成转写" in str(model.calls[-1]) and "工作站合成角色" in str(model.calls[-1])
            assert "独立本机合成转写" not in str(model.calls[-2:])
            request("/api/local/workbench-ai", dict(action="revoke"))
            click(page, "开始转写")
            expect(page.locator(".cw-recognition .cw-status.error")).to_contain_text("工作站未连接")
            assert len(model.pages) == 5 and len(model.calls) == 4


if __name__ == "__main__":
    with tempfile.TemporaryDirectory(prefix="audio-bili-") as tmp, sync_playwright() as pw:
        root = Path(tmp)
        exe = fixture_build(root)
        station = station_fixture(root)
        edge = pw.chromium.launch(channel="msedge", headless=True)
        with ThreadingHTTPServer(("127.0.0.1", 0), AudioServer) as server:
            server.calls, server.pages, server.hold, server.fail_at = [], [], False, 0
            server.paused, server.resume, server.pause_at = threading.Event(), threading.Event(), 0
            worker = threading.Thread(target=server.serve_forever, daemon=True)
            worker.start()
            try:
                exercise(edge, root, exe, station, server)
            finally:
                server.shutdown()
                worker.join(5)
                edge.close()
    print("PASS: MP4 to PCM, missing audio/decoder, consent, ranges, partial resume, cached text, grant and isolation")
