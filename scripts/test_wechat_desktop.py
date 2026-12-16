"""Run a standalone WeChat preview against an empty, isolated Windows profile."""

import argparse
import os
import re
from pathlib import Path
import subprocess
import tempfile
from urllib.parse import urlsplit

from playwright.sync_api import expect, sync_playwright


def check(exe, folder, output, browser, restart, native):
    marker = "独立工作台测试画布"
    outside = folder / "unused-station"
    env = dict(os.environ, PATH="", LOCALAPPDATA=str(folder), WECHAT_WORKSPACE_ROOT=str(outside),
               WECHAT_ADMIN_DIR=str(outside), WECHAT_LEGACY_AUTOLOGIN="1")
    command = [exe, "--desktop-stdio"]
    proc = subprocess.Popen(command, env=env, cwd=folder, stdin=subprocess.PIPE, stdout=subprocess.PIPE)
    context = browser.new_context(viewport={"width": 1440, "height": 920})
    try:
        url = proc.stdout.readline().decode().strip()
        parts = urlsplit(url)
        assert parts.hostname == "127.0.0.1" and parts.fragment
        base = "http://" + parts.netloc
        api = context.request
        headers = {"Origin": base, "X-Workbench": parts.fragment}
        assert api.get(base + "/api/session").status == 403
        assert api.get(base + "/api/config").status == 403
        for changed in ({"Origin": "http://localhost"}, {"X-Workbench": "wrong"}):
            assert api.post(base + "/desktop-entry", headers=headers | changed).status == 403
        other = subprocess.run(command, env=env, cwd=folder, capture_output=True, timeout=8)
        assert other.returncode != 0 and not other.stdout
        errors = []
        page = context.new_page()
        page.set_default_timeout(8000)
        page.on("pageerror", lambda error: errors.append(str(error)))
        page.on("response", lambda r: errors.append((r.status, urlsplit(r.url).path)) if r.status >= 400 else None)

        def local(route):
            if urlsplit(route.request.url).netloc == parts.netloc:
                route.continue_()
            else:
                errors.append("unexpected non-local request")
                route.abort()

        page.route("**/*", local)
        page.goto(url, wait_until="commit")
        expect(page.locator("#account-select")).to_be_visible()
        assert parts.fragment not in page.url
        if not restart:
            # The desktop bootstrap is the only allowed addition to the original console.
            static = Path(__file__).resolve().parents[1] / "internal/admin/static"
            html, count = re.subn(rb'<script src="/desktop\.js" data-offline="[^"]*"></script>',
                                  b"", api.get(base + "/").body())
            assert count == 1 and html == (static / "index.html").read_bytes(), "desktop console markup drift"
            for asset in ("app.css", "console.css", "workbench.css", "app.js", "accounts.js", "workbench.js"):
                response = api.get(base + "/assets/" + asset)
                assert response.ok and response.body() == (static / asset).read_bytes(), asset
        assert api.post(base + "/desktop-entry", headers=headers).status == 403
        assert api.post(base + "/api/canvas", headers={"Origin": base}, data={}).status == 403
        assert api.get(base + "/local-home").status == 404
        expect(page.locator(".main-nav")).to_have_count(6)
        private = folder / "AgentHome/Workbenches/wechat/Private"
        expect(page.locator("#native-detail")).to_have_text("未连接" if native else "服务不可用")
        if native:
            state = api.get(base + "/api/status").json()["native"]
            assert state["connection"] == "disconnected" and not state["authenticated"]
            accounts = api.get(base + "/api/accounts").json()
            assert accounts["supported"] and not accounts["directory_error"]
            assert accounts["primary"] == "desktop" and len(accounts["items"]) == 1
            assert accounts["items"][0]["native"]["connection"] == "disconnected"
            assert (private / "native/registry.sqlite").is_file()
            runtime, = private.glob("wx-runtime-*")
            assert (runtime / "wx.exe").is_file() and not (runtime / "wechat-admin.exe").exists()
        else:
            assert not (private / "native").exists()
        if not restart:
            page.screenshot(path=output / "overview.png", animations="disabled")
        page.locator('[data-section="workbench"]').first.click()
        name = page.locator("#flow-name")
        saved = page.locator("#flow-save-state")
        if not restart:
            expect(saved).to_have_text("默认流程")
            name.fill(marker)
            name.blur()
            page.locator("#flow-save").click()
        expect(saved).to_have_text("已保存")
        expect(name).to_have_value(marker)
        if not restart:
            page.screenshot(path=output / "canvas.png", animations="disabled")
            for section in ("memory", "logs", "plugins", "companion", "wechat"):
                page.locator(f'.main-nav[data-section="{section}"]').click()
                expect(page.locator("#" + section)).to_be_visible()
                if section == "plugins":
                    expect(page.locator("#plugin-state")).to_contain_text("配置已读取")
            expect(page.locator("#account-list")).to_be_visible()
            if native:
                expect(page.locator("#start-login")).to_be_enabled()
                expect(page.locator("#account-list")).to_contain_text("未登录")
            else:
                expect(page.locator(".login-panel .muted")).to_contain_text("未附带微信原生服务")
                expect(page.locator("#start-login")).to_be_disabled()
                expect(page.locator("#bot-toggle")).to_be_disabled()
                csrf = api.get(base + "/api/session").json()["csrf"]
                for path in ("/api/wechat/login", "/api/bot/start"):
                    result = api.post(base + path, headers={"Origin": base, "X-CSRF-Token": csrf}, data={})
                    assert result.status == 503 and "未附带微信原生服务" in result.text()
            page.screenshot(path=output / "accounts.png", animations="disabled")
            page.locator('.subnav-link[data-section="provider"]').click()
            source = page.locator("#desktop-ai-source")
            expect(source).to_have_value("independent")
            expect(page.locator("#desktop-ai-inherit")).to_be_disabled()
            source.select_option("station")
            expect(page.locator("#api-key")).to_be_hidden()
            with page.expect_response("**/api/desktop-ai/probe") as pending:
                page.locator("#desktop-ai-probe").click()
            assert pending.value.status == 409, pending.value.status
            assert errors == [(409, "/api/desktop-ai/probe")], errors
            errors.clear()
            expect(page.locator("#desktop-ai-result")).to_contain_text("允许微信连接")
            page.screenshot(path=output / "no-station.png", animations="disabled")
            source.select_option("independent")
            expect(page.locator("#api-key")).to_be_visible()
            page.reload(wait_until="domcontentloaded")
            expect(page.locator("#account-select")).to_be_visible()
        assert not errors, errors
        assert not outside.exists()
        page.close()
        if not restart:
            assert proc.wait(timeout=35) == 0
    finally:
        context.close()
        proc.stdin.close()
        assert proc.wait(timeout=30) == 0
    assert not list(private.glob("wx-runtime-*"))


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--native", action="store_true")
    parser.add_argument("--exe", type=Path, required=True)
    parser.add_argument("--output", type=Path, required=True)
    args = parser.parse_args()
    args.output.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(prefix="wechat-preview-") as folder, sync_playwright() as pw:
        browser = pw.chromium.launch(channel="msedge", headless=True)
        try:
            for restart in (False, True):
                check(args.exe.resolve(), Path(folder), args.output, browser, restart, args.native)
        finally:
            browser.close()
    print("Standalone WeChat desktop, navigation, canvas, isolation and restart passed")


if __name__ == "__main__":
    main()
