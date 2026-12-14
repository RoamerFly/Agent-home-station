"""Exercise the packaged panel with synthetic frames. No live OBS connection."""
from pathlib import Path
import subprocess
import sys

from playwright.sync_api import sync_playwright


def exercise(root):
    with subprocess.Popen([root/"Tool.exe", "--serve"], stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                          creationflags=subprocess.CREATE_NO_WINDOW) as server:
        try:
            url = server.stdout.readline().decode().strip()
            assert url.startswith("http://127.0.0.1:")
            with sync_playwright() as pw:
                edge = pw.chromium.launch(channel="msedge", headless=True)
                page = edge.new_page(viewport={"width": 860, "height": 650})
                page.set_default_timeout(5000)
                frame = page.evaluate("document.createElement('canvas').toDataURL('image/jpeg')")
                seen = []

                def mock(route):
                    data = route.request.post_data_json
                    assert data["port"] == 4455 and data["password"] == "synthetic"
                    seen.append(data["inspect"])
                    payload = dict(imageData=frame, scene=f"Test {len(seen)}")
                    if data["inspect"]:
                        payload["status"] = {"recording": False}
                    route.fulfill(json=payload)

                page.route("**/api/frame", mock)
                page.goto(url, wait_until="domcontentloaded")
                page.locator("#obs-preview-password").fill("synthetic")
                page.get_by_text("开始预览", exact=True).click()
                page.get_by_alt_text("OBS 节目画面：Test 1").wait_for()
                page.get_by_text("刷新预览", exact=True).click()
                page.get_by_alt_text("OBS 节目画面：Test 2").wait_for()
                page.get_by_text("读取 OBS 状态", exact=True).click()
                page.get_by_text("OBS 录制 已停止").wait_for()
                page.get_by_text("停止预览", exact=True).click()
                assert not page.locator("#obs-preview-password").input_value()
                assert not page.locator(".obs-preview-image").count()
                assert seen == [False, False, True]
                edge.close()
        finally:
            server.stdin.close()
            server.wait(timeout=8)


if __name__ == "__main__":
    exercise(Path(sys.argv[1]))
