"""Run the shared account and comment pages against a test-only Go transport."""
import argparse
from contextlib import contextmanager
import json
import os
import re
import secrets
import threading
from unittest.mock import patch
from http.server import ThreadingHTTPServer
from pathlib import Path
import subprocess
import tempfile

from playwright.sync_api import expect, sync_playwright

from test_bilibili_desktop import Model
from test_bilibili_station_ai import Provider, setup, serve
from test_windows_component_tasks import SOURCE


def fixture_build(root, review=False, delivery=False, automation=False, pictures=False, danmaku=False, cleanup=False, publishing=False, root_receipt=False):
    # Keep the production EXE free of fixture options. Overlay only the
    # transport and optional polling clock. Never contact an external service.
    package = SOURCE / "internal/workbench/bilidesktop"
    source = package / "library_windows.go"
    library = source.read_text("utf8")
    marker = "client: &http.Client{"
    assert library.count(marker) == 1
    transport = """Transport:fixtureTransport{
        Record:func(path string){
            f,e:=os.OpenFile("reads.log",os.O_CREATE|os.O_APPEND|os.O_WRONLY,0600)
            if e!=nil{panic(e)}
            defer f.Close()
            _,_=f.WriteString(path+"\\n")
        },
        Fail:func()bool{_,e:=os.Stat("interrupt");return e==nil},
    },"""
    mock = root / "mock.go"
    mock.write_text(library.replace(marker, marker + transport), "utf8")
    video = root / "video.go"
    video.write_text("""package bilidesktop
import "os"
func init(){
  var err error
  fixtureMP4,err=os.ReadFile("video.mp4")
  if err!=nil{panic(err)}
}
""", "utf8")
    subprocess.run(["ffmpeg", "-nostdin", "-loglevel", "error", "-f", "lavfi", "-i",
                    "testsrc2=size=640x360:rate=20:duration=16", "-threads", "2", "-c:v", "libx264",
                    "-g", "20", "-crf", "16", "-movflags", "+faststart", root / "video.mp4"],
                   check=True, timeout=30)
    if review:
        with video.open("a", encoding="utf8") as out:
            out.write("func init(){reviewFixture=true}\n")
    if delivery:
        with video.open("a", encoding="utf8") as out:
            out.write("func init(){deliveryFixture=true}\n")
    if root_receipt:
        with video.open("a", encoding="utf8") as out:
            out.write("func init(){rootReceiptFixture=true}\n")
    extra = {}
    if publishing:
        adapter = SOURCE / "connected-apps/bilibili/adapter"
        grant = adapter / "publication_grant.go"
        protected = root / "protected.go"
        marker = "app.publicationProtector = protect"
        text = grant.read_text("utf8")
        assert text.count(marker) == 1
        protected.write_text(text.replace(marker, marker + "\n configureDesktopFixture(app)"), "utf8")
        extra[str(grant)] = str(protected)
        extra[str(adapter / "desktop_synthetic_windows.go")] = str(adapter / "desktop_publication_fixture_windows_test.go")
    if cleanup:
        extra[str(package / "cleanup_synthetic_windows.go")] = str(package / "cleanup_fixture_windows_test.go")
        transport = transport.replace("Transport:fixtureTransport{", "Transport:&cleanupTransport{fixtureTransport:fixtureTransport{")[:-1] + "},"
        mock.write_text(library.replace(marker, marker + transport), "utf8")
    if danmaku:
        with video.open("a", encoding="utf8") as out:
            out.write("func init(){dmFixture=true}\n")
    if pictures:
        with video.open("a", encoding="utf8") as out:
            out.write("func init(){pictureFixture=true}\n")
    if automation:
        timer = package.parent / "assistant/automation_windows.go"
        fast = root / "timer.go"
        source_text = timer.read_text("utf8")
        assert source_text.count("const interactionWindow = 30 * time.Minute") == 1
        fast.write_text(source_text.replace("const interactionWindow = 30 * time.Minute",
                                            "const interactionWindow = 5 * time.Second"), "utf8")
        extra[str(timer)] = str(fast)
        with video.open("a", encoding="utf8") as out:
            out.write("func init(){autoFixture=true}\n")
    overlay = root / "overlay.json"
    overlay.write_text(json.dumps({"Replace": {
        **extra, str(source): str(mock),
        str(package / "video_windows.go"): str(video),
        str(package / "synthetic_windows.go"): str(package / "fixture_windows_test.go")
    }}), "utf8")
    exe = root / "isolated.exe"
    subprocess.run(["go", "build", "-overlay", overlay, "-tags", "workbench_bilibili",
                    "-ldflags", "-X main.applicationID=bilibili", "-o", exe, "./cmd/application-workbench"], cwd=SOURCE, check=True, timeout=180)
    return exe


@contextmanager
def launch(browser, exe, root, *, decoder_path=""):
    env = dict(SystemRoot=os.environ["SystemRoot"], PATH=decoder_path, TEMP=str(root), USERPROFILE=str(root), LOCALAPPDATA=str(root))
    with subprocess.Popen([exe, "--desktop-stdio"], cwd=root, env=env, stdin=subprocess.PIPE,
                          stdout=subprocess.PIPE, creationflags=subprocess.CREATE_NO_WINDOW) as proc:
        page = browser.new_page(viewport={"width": 1340, "height": 900})
        page.set_default_timeout(6000)
        errors = []
        page.on("pageerror", lambda error: errors.append(str(error)))
        try:
            url = proc.stdout.readline().decode().strip()
            page.on("request", lambda req: errors.append("external request") if not req.url.startswith(url.split("#")[0]) else None)
            page.goto(url)
            expect(page.locator(".cw-nav")).to_have_count(4)
            yield page
            assert not errors, errors
        finally:
            page.close()
            if proc.poll() is None:
                proc.stdin.close()
            assert proc.wait(timeout=10) == 0


def click(page, label):
    page.get_by_role("button", name=label, exact=True).click()


def account(page):
    click(page, "角色及设置")
    click(page, "管理账号与授权")
    expect(page.locator(".cw-account-page")).to_be_visible()


def connect(page, value, mid):
    page.get_by_text("导入 Cookie", exact=True).click()
    page.get_by_label("B 站 Cookie", exact=True).fill("SESSDATA=fixture-" + value + "; bili_jct=fixture-csrf")
    click(page, "校验并连接")
    expect(page.locator(".cw-account-page")).to_contain_text("合成作者" + mid)


def read_comments(page, mid, sync=False):
    click(page, "作品与发布")
    if sync:
        click(page, "刷新作品")
    expect(page.locator(".cw-work-row")).to_contain_text("本机作品" + mid)
    if sync:
        click(page, "刷新评论")
    expect(page.locator(".cw-comment")).to_contain_text("主评论" + mid)
    page.locator(".cw-thread-actions button").click()
    expect(page.locator(".cw-public-replies")).to_contain_text("楼中楼" + mid)
    page.locator(".cw-public-replies").get_by_role("button", name="回复", exact=True).click()
    expect(page.locator("#draft")).to_be_enabled()


def preview(page, log):
    expect(page.locator(".cw-work-row img")).to_have_js_property("naturalWidth", 80)
    expect(page.locator(".cw-public-work-description")).to_have_text("作品介绍")
    assert "/x/player/playurl" not in log.read_text("utf8")
    click(page, "播放预览")
    expect(page.get_by_label("播放进度")).to_have_attribute("aria-valuetext", re.compile(r"00:0[1-9] / 00:16"))
    click(page, "暂停")
    page.get_by_label("播放进度").press("End")
    expect(page.get_by_label("播放进度")).to_have_attribute("aria-valuetext", "00:16 / 00:16")
    assert "/test.mp4 bytes=" in log.read_text("utf8")


def exercise(browser, root, exe, model):
    log = root / "reads.log"
    with launch(browser, exe, root) as page:
        account(page)
        assert not log.exists()
        click(page, "扫码登录")
        expect(page.locator(".cw-login-qr")).to_be_visible()
        expect(page.locator(".cw-login-qr")).to_have_js_property("naturalWidth", 256)
        expect(page.locator(".cw-account-page")).to_contain_text("合成作者101", timeout=10000)
        click(page, "刷新账号状态")
        expect(page.locator(".cw-account-page")).to_contain_text("账号已验证")
        click(page, "返回设置")
        expect(page.locator(".cw-account-page")).not_to_be_visible()
        read_comments(page, "101", True)
        preview(page, log)
        note = page.locator(".cw-work-note textarea")
        note.fill("甲的作品备注")
        click(page, "保存备注")
        expect(page.locator(".cw-work-note")).to_contain_text("已保存")
        click(page, "角色及设置")
        page.locator("#endpoint").fill(f"http://127.0.0.1:{model.server_port}/v1")
        page.locator("#model").fill("test-model")
        page.locator("#credential").fill("synthetic-offline-value")
        click(page, "保存设置")
        expect(page.locator("#providerLabel")).to_contain_text("test-model")
        click(page, "生成建议")
        expect(page.locator("#suggestion")).to_have_text("模拟草稿")
        assert json.loads(model.calls[-1]["messages"][-1]["content"])["owner_note"] == "甲的作品备注"
        page.locator("#draft").fill("作者甲的手写草稿")
        click(page, "保存草稿")
        expect(page.locator("#draftStatus")).to_contain_text("已保存到本机")
        with page.expect_download() as download:
            click(page, "导出离线评论")
        data = json.loads(download.value.path().read_bytes())
        assert len(data["comments"]) == 2 and "甲的作品备注" not in str(data)
        (root / "interrupt").touch()
        click(page, "刷新评论")
        expect(page.locator(".cw-public-comments")).to_contain_text("12006")
        expect(page.locator(".cw-public-replies")).to_contain_text("楼中楼101")
        click(page, "刷新作品")
        expect(page.locator(".cw-public-works")).to_contain_text("已保留上次同步的数据")
        (root / "interrupt").unlink()
    before = log.read_bytes()
    with launch(browser, exe, root) as page:
        read_comments(page, "101")
        expect(page.locator("#draft")).to_have_value("作者甲的手写草稿")
        expect(page.locator(".cw-work-note textarea")).to_have_value("甲的作品备注")
        expect(page.locator(".cw-work-row img")).to_have_js_property("naturalWidth", 80)
        account(page)
        assert log.read_bytes() == before
        connect(page, "second", "202")
        expect(page.locator("body")).not_to_contain_text("本机作品101")
        read_comments(page, "202", True)
        expect(page.locator("#draft")).to_have_value("")
        expect(page.locator(".cw-work-note textarea")).to_be_enabled()
        expect(page.locator(".cw-work-note textarea")).to_have_value("")
        click(page, "生成建议")
        expect(page.locator("#suggestion")).to_have_text("模拟草稿")
        assert len(model.calls) == 2 and "甲的作品备注" not in str(model.calls[-1])
        assert "owner_note" not in json.loads(model.calls[-1]["messages"][-1]["content"])
        account(page)
        click(page, "断开账号")
        expect(page.locator(".cw-account-page")).to_contain_text("已断开账号")
        click(page, "作品与发布")
        expect(page.locator(".cw-work-row")).to_have_count(0)
        account(page)
        connect(page, "first", "101")
        read_comments(page, "101")
        expect(page.locator("#draft")).to_have_value("作者甲的手写草稿")
    print("Standalone accounts OK: synthetic QR, offline covers, MP4 playback, notes, AI context, export, refresh, restart and switch")


def connected_note(browser, root, exe, package):
    with ThreadingHTTPServer(("127.0.0.1", 0), Provider) as model, patch.dict(os.environ, LOCALAPPDATA=str(root)):
        model.calls, model.hold = [], False
        worker = threading.Thread(target=model.serve_forever, daemon=True)
        worker.start()
        try:
            with serve(package, root / "临时工作站", secrets.token_hex(20), with_origin=True) as (request, origin):
                setup(request, f"http://127.0.0.1:{model.server_port}/v1")
                station = browser.new_page()
                station.goto(origin)
                station.locator("#settings-tab").click(timeout=10000)
                station.locator("#bili-ai-grant").click(timeout=10000)
                expect(station.locator("#bili-ai-revoke")).to_be_visible()
                with launch(browser, exe, root) as page:
                    read_comments(page, "101")
                    expect(page.locator(".cw-work-note textarea")).to_have_value("甲的作品备注")
                    click(page, "角色及设置")
                    page.locator("#source").select_option("station")
                    page.locator("#inherit").uncheck()
                    click(page, "保存设置")
                    expect(page.locator("#providerLabel")).to_contain_text("station-fixture")
                    click(page, "生成建议")
                    expect(page.locator("#suggestion")).to_have_text("station-fixture 建议")
                    key, payload = model.calls[0]
                    assert len(model.calls) == 1 and key == "Bearer synthetic-station-value"
                    assert "工作站合成角色" not in str(payload) and "作者甲的手写草稿" not in str(payload)
                    assert json.loads(payload["messages"][-1]["content"])["owner_note"] == "甲的作品备注"
                station.close()
        finally:
            model.shutdown()
            worker.join()
    print("Connected station received the selected work note without inheritance or draft text")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--package", type=Path, help="also verify notes through this isolated base station")
    args = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="ahs-library-") as base:
        root = Path(base)
        exe = fixture_build(root)
        with sync_playwright() as pw, ThreadingHTTPServer(("127.0.0.1", 0), Model) as model:
            model.calls = []
            worker = threading.Thread(target=model.serve_forever, daemon=True)
            worker.start()
            browser = pw.chromium.launch(channel="msedge", headless=True)
            try:
                exercise(browser, root, exe, model)
                if args.package:
                    connected_note(browser, root, exe, args.package.resolve(strict=True))
            finally:
                model.shutdown()
                worker.join()
                browser.close()
