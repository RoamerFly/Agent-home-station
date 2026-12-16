"""Two Windows processes with separate stores and a shared synthetic Open API identity."""
import json
import os
from pathlib import Path
import subprocess
import tempfile
import time

from playwright.sync_api import expect, sync_playwright
from test_bilibili_library import SOURCE, account, click, connect, fixture_build, launch
from test_bilibili_publication import authorize


def build_station(root):
    adapter = SOURCE / "connected-apps/bilibili/adapter"
    station = SOURCE / "internal/station"
    public = adapter / "public.go"
    code = public.read_text("utf8")
    anchor = "_, _ = rand.Read(app.publicationUIKey[:])"
    assert code.count(anchor) == 1
    mock = root / "mock.go"
    mock.write_text(code.replace(anchor, anchor + "\n configureDesktopFixture(app)"), "utf8")
    overlay = root / "station-overlay.json"
    overlay.write_text(json.dumps({"Replace": {
        str(public): str(mock),
        str(adapter / "desktop_synthetic_windows.go"): str(adapter / "desktop_publication_fixture_windows_test.go"),
        str(station / "publication_peer_windows_test.go"): str(station / "testdata/publication_peer_windows_test.go"),
    }}), "utf8")
    exe = root / "station.test.exe"
    subprocess.run(["go", "test", "-c", "-overlay", overlay, "-o", exe, "./internal/station"],
                   cwd=SOURCE, check=True, timeout=180)
    return exe


def exercise(browser, root, exe, station):
    with launch(browser, exe, root) as page:
        account(page)
        connect(page, "first", "101")
        authorize(page)
        click(page, "返回设置")
        click(page, "作品与发布")
        click(page, "制作与发布")
        with page.expect_file_chooser() as chooser:
            click(page, "导入 MP4")
        chooser.value.set_files(root / "video.mp4")
        expect(page.locator(".cw-draft video")).to_be_visible()
        page.locator(".cw-draft").get_by_label("标题").fill("另一窗口")
        click(page, "审核发布参数")
        form = page.locator(".pub-review-form")
        form.get_by_label("标签").fill("测试")
        form.get_by_label("发布分区编号").fill("17")
        form.get_by_label("可见范围").select_option("public")
        expect(form.get_by_role("checkbox", name="我已核对原投稿，仍要再次投稿")).to_have_count(0)
        env = dict(SystemRoot=os.environ["SystemRoot"], TEMP=str(root), TMP=str(root),
                   PATH="", USERPROFILE=str(root), LOCALAPPDATA=str(root))
        with subprocess.Popen([station, "-test.run=^TestStationPublicationPeer$", "-test.v"], cwd=root, env=env,
                              stdout=subprocess.PIPE, stderr=subprocess.STDOUT, creationflags=subprocess.CREATE_NO_WINDOW) as proc:
            try:
                end = time.monotonic() + 20
                while not (root / "posting").exists():
                    if proc.poll() is not None:
                        raise AssertionError(proc.stdout.read().decode("utf8", "replace"))
                    assert time.monotonic() < end, "no station claim"
                    time.sleep(.05)
                with page.expect_response("**/publishing/approve?*") as blocked:
                    click(form, "确认公开投稿")
                assert blocked.value.status == 409
                request = blocked.value.request
                expect(page.locator(".pub-review-dialog")).to_contain_text("本机投稿记录")
            finally:
                (root / "finish").touch()
                output = proc.communicate(timeout=30)[0].decode("utf8", "replace")
                if proc.returncode:
                    raise AssertionError(output)
        assert "PASS: TestStationPublicationPeer" in output, output
        # There is no longer a live Windows lock. The original approval must
        # still fail because a new durable receipt appeared behind the dialog.
        response = page.request.post(request.url, data=request.post_data, headers={
            "Origin": request.all_headers()["origin"], "X-Workbench": request.headers["x-workbench"]})
        assert response.status == 409
        click(page, "暂不发布")
        click(page.locator(".cw-queue"), "审核作品")
        expect(form).to_contain_text("已收到这份成片的受理回执")
        lines = (root / "publication.log").read_text("utf8").splitlines()
        assert lines.count("init") == 1 and lines[-1] == "post 并发投稿" and len(lines) == 4, lines


if __name__ == "__main__":
    with tempfile.TemporaryDirectory(prefix="ahs-post-peer-") as tmp, sync_playwright() as pw:
        root = Path(tmp)
        exe = fixture_build(root, publishing=True)
        station = build_station(root)
        browser = pw.chromium.launch(channel="msedge", headless=True)
        try:
            exercise(browser, root, exe, station)
        finally:
            browser.close()
    print("PASS: station owner routes and desktop review race, stale approval, one synthetic upload and post")
