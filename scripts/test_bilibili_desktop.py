"""Build, move, and exercise the standalone Bilibili desktop with isolated Edge."""
import json
import os
from pathlib import Path
import subprocess
import tempfile

from playwright.sync_api import expect, sync_playwright
from test_windows_component_tasks import build, verify_offline_comments


def desktop(exe, root):
    env = dict(SystemRoot=os.environ["SystemRoot"], PATH="", TEMP=str(root), USERPROFILE=str(root))
    with subprocess.Popen([exe, "--desktop-stdio"], cwd=root, env=env, stdin=subprocess.PIPE,
                          stdout=subprocess.PIPE, creationflags=subprocess.CREATE_NO_WINDOW) as process:
        try:
            url = process.stdout.readline().decode().strip()
            assert url.startswith("http://127.0.0.1:") and "/#" in url
            with sync_playwright() as playwright:
                browser = playwright.chromium.launch(channel="msedge", headless=True)
                page = browser.new_page(viewport={"width": 1080, "height": 720})
                errors = []
                page.on("pageerror", lambda err: errors.append(str(err)))
                page.on("request", lambda req: errors.append("external request") if not req.url.startswith(url.split("#")[0]) else None)
                page.goto(url)
                expect(page.get_by_role("heading", name="从一份评论文件开始")).to_be_visible()
                page.get_by_role("button", name="查看示例").click()
                expect(page.locator("#replies article")).to_have_count(3)
                expect(page.locator("#replies")).to_contain_text("谢谢")
                page.get_by_role("button", name="最热").click()
                expect(page.locator("#replies")).to_contain_text("长镜头")
                page.locator("#list button").nth(1).click()
                expect(page.locator("#replies article")).to_have_count(3)
                page.locator("#size").fill("1")
                page.locator("#size").press("Enter")
                page.locator("#size").blur()
                expect(page.locator("#list button")).to_have_count(1)
                page.locator("#pages").get_by_text("下页").click()
                expect(page.locator("#more")).to_contain_text("1 / 2")
                page.locator("#more").get_by_text("下页").click()
                expect(page.locator("#replies")).to_contain_text("谢谢")
                sample = root / "测试 快照.json"
                sample.write_text(json.dumps(dict(version=1, application="bilibili", bvid="BV1GJ411x7h7",
                    synced_at=123, comments=[dict(id="123", author="作者", message="<b>测试</b>")])), "utf8")
                page.locator("#pick").set_input_files(sample)
                expect(page.locator("#work")).to_have_text("BV1GJ411x7h7")
                expect(page.locator("#list .message")).to_have_text("<b>测试</b>")
                bad = root / "损坏.json"
                bad.write_text("{}", "utf8")
                page.locator("#pick").set_input_files(bad)
                expect(page.get_by_role("alert")).to_contain_text("有效")
                expect(page.locator("#list .message")).to_have_text("<b>测试</b>")
                page.set_viewport_size({"width": 780, "height": 580})
                page.locator("#reset").click()
                expect(page.locator("#start")).to_be_visible()
                page.reload()
                page.locator("#demo").click()
                expect(page.locator("#replies article")).to_have_count(3)
                assert not errors, errors
                browser.close()
            assert process.wait(timeout=15) == 0
        finally:
            if process.poll() is None:
                process.stdin.close()
                process.wait(timeout=10)


def main():
    with tempfile.TemporaryDirectory(prefix="ahs-bili-") as temp:
        root = Path(temp)
        exe = build(root, "Application", "bilibili")
        dest = root / "独立工作台 测试"
        exe.parent.rename(dest)
        exe = dest / exe.name
        verify_offline_comments(exe, "bilibili", root)
        desktop(exe, root)
        print("Standalone Bilibili CLI and Edge desktop passed")


if __name__ == "__main__":
    main()
