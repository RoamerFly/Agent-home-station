"""Exercise the packaged panel with synthetic frames. No live OBS connection."""
from contextlib import contextmanager
from pathlib import Path
import subprocess
import sys

from playwright.sync_api import sync_playwright


@contextmanager
def viewer(root, browser, port):
    with subprocess.Popen([root/"Tool.exe", "--serve"], stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                          creationflags=subprocess.CREATE_NO_WINDOW) as server:
        try:
            url = server.stdout.readline().decode().strip()
            assert url.startswith("http://127.0.0.1:")
            page = browser.new_page(viewport={"width": 860, "height": 650})
            page.set_default_timeout(5000)
            frame = page.evaluate("document.createElement('canvas').toDataURL('image/jpeg')")
            seen = []
            password = f"synthetic-{port}"

            def mock(route):
                data = route.request.post_data_json
                assert data["port"] == port and data["password"] == password
                seen.append(data["inspect"])
                payload = dict(imageData=frame, scene=f"Test {port}/{len(seen)}")
                if data["inspect"]:
                    payload["status"] = {"recording": False}
                route.fulfill(json=payload)

            page.route("**/api/frame", mock)
            page.goto(url, wait_until="domcontentloaded")
            page.locator("#obs-preview-port").fill(str(port))
            page.locator("#obs-preview-password").fill(password)
            page.get_by_text("开始预览", exact=True).click()
            page.get_by_alt_text(f"OBS 节目画面：Test {port}/1").wait_for()
            assert str(port) in page.title()
            assert password not in page.evaluate("JSON.stringify([sessionStorage,localStorage])")
            yield page, seen
            page.close()
        finally:
            server.stdin.close()
            server.wait(timeout=8)


def stop(page):
    page.get_by_text("停止预览", exact=True).click()
    assert not page.locator("#obs-preview-password").input_value()
    assert not page.locator(".obs-preview-image").count()


def exercise(root):
    with sync_playwright() as pw:
        edge = pw.chromium.launch(channel="msedge", headless=True)
        with viewer(root, edge, 4455) as (a, left), viewer(root, edge, 4456) as (b, right):
            assert a.url != b.url
            stop(a)
            b.get_by_text("刷新预览", exact=True).click()
            b.get_by_alt_text("OBS 节目画面：Test 4456/2").wait_for()
            b.get_by_text("读取 OBS 状态", exact=True).click()
            b.get_by_text("OBS 录制 已停止").wait_for()
            stop(b)
            assert left == [False] and right == [False, False, True]
        edge.close()


if __name__ == "__main__":
    exercise(Path(sys.argv[1]))
