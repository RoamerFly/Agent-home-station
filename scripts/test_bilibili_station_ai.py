"""Exercise real Windows processes with a synthetic loopback model and no platform account."""
import argparse
from contextlib import contextmanager
from http.server import ThreadingHTTPServer
import json
import os
from pathlib import Path
import secrets
import subprocess
import tempfile
import threading
from unittest.mock import patch

from playwright.sync_api import expect, sync_playwright
from test_bilibili_desktop import Model, open_reply
from test_windows_base_station import serve
from test_windows_component_tasks import build, SOURCE


class Provider(Model):
    def do_POST(self):
        assert self.path == "/v1/chat/completions"
        payload = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        self.server.calls.append((self.headers.get("Authorization"), payload))
        if self.server.hold:
            self.server.pending.set()
            self.server.resume.wait(10)
            if self.server.retry:
                self.send_error(503)
                return
        try:
            self.reply(dict(choices=[dict(message=dict(content=payload["model"] + " 建议"), finish_reason="stop")],
                            usage=dict(prompt_tokens=30, completion_tokens=7)))
        except (ConnectionError, OSError):
            pass  # Revocation cancels an in-flight call.


@contextmanager
def workbench(browser, exe, root):
    env = dict(SystemRoot=os.environ["SystemRoot"], PATH="", TEMP=str(root), USERPROFILE=str(root), LOCALAPPDATA=str(root))
    with subprocess.Popen([exe, "--desktop-stdio"], cwd=root, env=env, stdin=subprocess.PIPE,
                          stdout=subprocess.PIPE, creationflags=subprocess.CREATE_NO_WINDOW) as proc:
        page = browser.new_page(viewport={"width": 960, "height": 680})
        try:
            page.goto(proc.stdout.readline().decode().strip())
            page.locator("#demo").click()
            open_reply(page)
            expect(page.locator("#draft")).to_be_enabled()
            yield page
        finally:
            page.close()
            if proc.poll() is None:
                proc.stdin.close()
            assert proc.wait(timeout=15) == 0


def setup(request, endpoint):
    request("/api/local/home", {"action": "initialize"})
    cfg = request("/api/local/model")
    cfg.update(provider="openai-compatible", base_url=endpoint, api_key="synthetic-station-value",
               model="station-fixture", thinking_enabled=False)
    assert request("/api/local/model", cfg, method="PUT")["key_configured"]
    doc = request("/api/persona-document")
    request("/api/persona-document", dict(content="工作站合成角色", revision=doc["revision"]))


def check_call(model, source, inherit):
    key, data = model.calls[-1]
    assert key == f"Bearer synthetic-{source}-value" and data["model"] == "station-fixture"
    system, message = data["messages"]
    assert ("工作站合成角色" in system["content"]) == inherit
    assert "应用合成角色" in system["content"] and "五点半" in message["content"]
    assert "本机手写" not in str(data) and "建议草稿" not in str(data)


def exercise(package, exe, root, model, browser):
    endpoint = f"http://127.0.0.1:{model.server_port}/v1"
    data = root / "工作站测试"
    password = secrets.token_hex(20)
    with serve(package, data, password, with_origin=True) as (request, origin):
        setup(request, endpoint)
        station = browser.new_page()
        station.goto(origin)
        station.locator("#settings-tab").click(timeout=10000)
        with workbench(browser, exe, root) as page:
            page.locator("#draft").fill("本机手写")
            page.locator("#saveDraft").click()
            expect(page.locator("#draftStatus")).to_have_text("已保存到本机")
            page.locator("#settingsButton").click()
            page.locator("#source").select_option("station")
            expect(page.locator("#credential")).to_be_hidden()
            page.locator("#role").fill("应用合成角色")
            page.locator("#saveSettings").click()
            expect(page.locator("#settingsStatus")).to_contain_text("未连接")
            station.locator("#bili-ai-grant").click(timeout=10000)
            expect(station.locator("#bili-ai-revoke")).to_be_visible()
            page.locator("#probe").click()
            expect(page.locator("#settingsStatus")).to_contain_text("station-fixture")
            assert not model.calls
            with page.expect_response("**/api/settings/save") as response:
                page.locator("#saveSettings").click()
            assert "synthetic-station-value" not in response.value.text()
            expect(page.locator("#providerLabel")).to_contain_text("station-fixture")
            page.locator("#generate").click()
            expect(page.locator("#suggestion")).to_have_text("station-fixture 建议")
            check_call(model, "station", False)
            page.locator("#settingsButton").click()
            page.locator("#inherit").check()
            page.locator("#saveSettings").click()
            expect(page.locator("#proposal")).to_be_hidden()
            page.locator("#generate").click()
            expect(page.locator("#suggestion")).to_have_text("station-fixture 建议")
            check_call(model, "station", True)
            model.hold = True
            page.locator("#generate").click()
            assert model.pending.wait(5)
            station.locator("#bili-ai-revoke").click()
            expect(station.locator("#bili-ai-grant")).to_be_visible()
            expect(page.locator("#draftStatus")).to_contain_text("未连接")
            model.resume.set()
            model.hold = False
            expect(page.locator("#draft")).to_have_value("本机手写")
            expect(page.locator("#proposal")).to_be_hidden()
            assert len(model.calls) == 3
        station.close()
    with workbench(browser, exe, root) as page:
        expect(page.locator("#providerLabel")).to_contain_text("已断开")
        expect(page.locator("#draft")).to_have_value("本机手写")
        with serve(package, data, password) as request:
            assert not request("/api/local/workbench-ai")["active"]
            assert request("/api/local/workbench-ai", dict(action="grant"))["active"]
            page.locator("#generate").click()
            expect(page.locator("#settingsStatus")).to_contain_text("未连接")
            assert len(model.calls) == 3
            expect(page.locator("#inherit")).to_be_checked()
            page.locator("#saveSettings").click()
            expect(page.locator("#providerLabel")).to_contain_text("station-fixture")
            page.locator("#generate").click()
            expect(page.locator("#suggestion")).to_have_text("station-fixture 建议")
            check_call(model, "station", True)
            # A second process switches to the same model while the first has
            # an outstanding request. The 503 must not trigger an old retry.
            model.resume.clear()
            model.pending.clear()
            model.hold = model.retry = True
            page.locator("#generate").click()
            assert model.pending.wait(5)
            with workbench(browser, exe, root) as other:
                other.locator("#settingsButton").click()
                other.locator("#source").select_option("independent")
                expect(other.locator("#inherit")).to_be_disabled()
                other.locator("#endpoint").fill(endpoint)
                other.locator("#model").fill("station-fixture")
                other.locator("#credential").fill("synthetic-independent-value")
                other.locator("#saveSettings").click()
                expect(other.locator("#providerLabel")).to_contain_text("独立 AI")
                model.resume.set()
                expect(page.locator("#draftStatus")).to_contain_text("配置已经变化", timeout=10000)
                expect(page.locator("#proposal")).to_be_hidden()
                expect(page.locator("#providerLabel")).to_contain_text("独立 AI")
                model.hold = model.retry = False
                assert len(model.calls) == 5
                other.locator("#settingsButton").click()
                other.locator("#source").select_option("station")
                expect(other.locator("#inherit")).to_be_checked()
                other.locator("#saveSettings").click()
                expect(other.locator("#providerLabel")).to_contain_text("工作站 AI")
                other.locator("#settingsButton").click()
                other.locator("#source").select_option("independent")
                expect(other.locator("#credential")).to_have_value("")
                other.locator("#saveSettings").click()
                expect(other.locator("#providerLabel")).to_contain_text("独立 AI")
        page.locator("#settingsButton").click()
        page.locator("#closeSettings").click()
        page.locator("#generate").click()
        expect(page.locator("#suggestion")).to_have_text("station-fixture 建议")
        check_call(model, "independent", False)
        expect(page.locator("#draft")).to_have_value("本机手写")
        assert len(model.calls) == 6
        with page.expect_response("**/api/generations") as response:
            page.get_by_role("button", name="执行回合").click()
        entries = response.value.json()
        assert len(entries) == 6 and len({r["id"] for r in entries}) == 6
        assert [r["state"] for r in entries] == ["generated", "changed", "generated", "offline", "generated", "generated"]
        assert entries[0]["source"] == "independent" and entries[0]["meter"]["input"] == 30
        assert not entries[0]["inherit"] and "persona_version" not in entries[0]["meter"]
        assert entries[2]["inherit"] and entries[2]["meter"]["persona_version"]
        assert entries[4]["meter"]["station_revision"] and not entries[-1]["inherit"]
        assert not any(secret in response.value.text() for secret in [
            "synthetic-", "工作站合成角色", "应用合成角色", "本机手写", "五点半", "station-fixture 建议"])
        page.get_by_role("button", name="总览与聊天").click()
        board = page.locator(".cw-usage-board")
        board.get_by_label("全部").check()
        expect(board.locator("dd").first).to_have_text("148")
        expect(board).to_contain_text("未计价")
        board.locator("summary").click()
        expect(board).to_contain_text("工作站 AI · 评论回复")
        expect(board).to_contain_text("独立 AI · 评论回复")
        assert len(model.calls) == 6


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--package", type=Path)
    parser.add_argument("--exe", type=Path)
    args = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="ahs-link-") as temp:
        root = Path(temp)
        exe = args.exe.resolve(strict=True) if args.exe else build(root, "Application", "bilibili")
        if args.package:
            package = args.package.resolve(strict=True)
        else:
            package = root / "base"
            binary = package / "data/main_setting/runtime/agent-home-station-server.exe"
            for folder in (binary.parent, package / "applications", package / "publictools"):
                folder.mkdir(parents=True)
            subprocess.run(["go", "build", "-o", binary, "./cmd/agent-home-station"], cwd=SOURCE, check=True)
        with ThreadingHTTPServer(("127.0.0.1", 0), Provider) as model, sync_playwright() as playwright:
            model.calls, model.hold, model.retry = [], False, False
            model.pending, model.resume = threading.Event(), threading.Event()
            worker = threading.Thread(target=model.serve_forever, daemon=True)
            worker.start()
            browser = playwright.chromium.launch(channel="msedge", headless=True)
            try:
                with patch.dict(os.environ, LOCALAPPDATA=temp):
                    exercise(package, exe, root, model, browser)
            finally:
                model.resume.set()
                browser.close()
                model.shutdown()
                worker.join()
    print("Bilibili and Windows station OK: approval, inheritance, revocation, restart, switch, separate credentials")


if __name__ == "__main__":
    main()
