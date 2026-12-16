"""Windows station + desktop: synthetic HTTP failures, no real account or model."""
import argparse
from contextlib import ExitStack
from http.server import ThreadingHTTPServer
import json
import os
from pathlib import Path
import secrets
import tempfile
import threading
import time
from unittest.mock import patch

from test_wechat_station_ai import (
    Provider, Handler, Platform, build_station, compile_test, expect, run, select,
    serve, setup, sync_playwright, wait_for, FRIEND, KEY,
)


class RecoveringProvider(Provider):
    def do_POST(self):
        if not self.server.failures:
            self.server.success_at = time.monotonic()
            return super().do_POST()
        payload = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        self.server.calls.append((self.headers.get("Authorization"), payload))
        status, delay = self.server.failures.pop(0)
        self.server.failed_at = time.monotonic()
        self.send_response(status)
        if delay:
            self.send_header("Retry-After", str(delay))
        self.send_header("Content-Length", "0")
        self.end_headers()


def exercise(package, exe, root, browser, platform, model, output):
    def retry(get):
        rows = get("logs")["items"]
        return [r for r in rows if r.get("event") == "model_retry_scheduled"]

    def begin(page, get, post):
        cfg = get("config")
        cfg.update(private_enabled=True, direct_ids=[FRIEND], filehelper_enabled=False,
                   provider="openai-compatible", base_url="https://workbench.invalid/v1", api_key=KEY, model="fixture")
        cfg["behavior"].update(random_delay=False, quote_replies=False, recover_backlog=False)
        post("config", cfg)
        page.reload()
        expect(page.locator("#account-select")).to_be_visible()
        assert not select(page, "station")["key_configured"]
        post("bot/start", {})
        wait_for(lambda: len(platform.polls) >= 2, "initial cursor")
        model.failures = [(503, 0), (429, 5)]
        platform.incoming(FRIEND, "等待后恢复")
        wait_for(lambda: retry(get), "rate limit lost instead of scheduling")
        assert retry(get)[0]["reason"] == "model_rate_limited"
        assert len(model.calls) == 2 and not platform.sends and not platform.prompts

    def restart(page, get, post):
        wait_for(lambda: len(platform.sends) == 1, "same source did not recover")
        assert model.success_at - model.failed_at >= 4.95
        assert len(model.calls) == 3 and all("等待后恢复" in str(data) for _, data in model.calls)
        assert all(auth == "Bearer synthetic-station-value" for auth, _ in model.calls)
        assert not platform.prompts
        model.failures = [(401, 0)]
        platform.incoming(FRIEND, "认证错误")
        wait_for(lambda: any(r.get("reason") == "model_authentication_failed" for r in get("logs")["items"]),
                 "nonretryable error lost")
        assert len(model.calls) == 4 and len(retry(get)) == 1 and len(platform.sends) == 1
        model.failures = [(503, 0), (429, 3)]
        platform.incoming(FRIEND, "等待时撤权")
        wait_for(lambda: len(retry(get)) == 2, "missing retry before revocation")
        station.locator("#wechat-ai-revoke").click()
        expect(station.locator("#wechat-ai-grant")).to_be_visible()
        wait_for(lambda: get("status")["bot"]["state"] == "station_reconnect", "authorization not paused")
        assert len(model.calls) == 6 and not platform.prompts and len(platform.sends) == 1
        expect(page.locator("#status-label")).to_have_text("工作站待重连")
        page.screenshot(path=output / "reconnect.png", animations="disabled")
        post("bot/stop", {})
        station.locator("#wechat-ai-grant").click()
        expect(station.locator("#wechat-ai-revoke")).to_be_visible()
        assert select(page, "station", True)["companion"]["enabled"]
        before = len(platform.polls)
        post("bot/start", {})
        wait_for(lambda: len(platform.polls) >= before + 2, "new grant")
        assert len(model.calls) == 6 and len(platform.sends) == 1
        model.failures = [(503, 0), (429, 2)]
        platform.incoming(FRIEND, "角色恢复")
        wait_for(lambda: len(retry(get)) == 3, "character retry scheduled")
        wait_for(lambda: len(model.calls) >= 9, "character model recovery")
        wait_for(lambda: len(platform.sends) == 2, "character engine retry")
        assert len(model.calls) == 9 and model.success_at - model.failed_at >= 1.95
        assert all("工作站合成角色" in str(data) and "角色恢复" in str(data)
                   and "等待时撤权" not in str(data) for _, data in model.calls[6:])
        model.failures = [(429, 90)]
        trace = platform.incoming(FRIEND, "切换前暂停")
        wait_for(lambda: len(retry(get)) == 4, "long delay")
        page.locator('.main-nav[data-section="logs"]').click()
        summary = page.locator("#logs .round-summary").filter(has_text="切换前暂停")
        expect(summary).to_contain_text("等待模型重试")
        summary.click()
        expect(page.locator("dialog[open]")).to_contain_text("下次重试")
        page.get_by_role("button", name="继续原回合", exact=True).click()
        expect(page.locator("dialog[open]")).to_contain_text("请等待原定时间")
        page.screenshot(path=output / "retry.png", animations="disabled")
        page.keyboard.press("Escape")
        assert select(page, "independent")["key_configured"]
        try:
            post("logs/round/retry", dict(thread_id=FRIEND, message_id=trace, mode="fresh"))
        except AssertionError as denied:
            assert "409" in str(denied) and "来源" in str(denied), denied
        else:
            raise AssertionError("station round entered independent task queue")
        before = len(platform.polls)
        post("bot/start", {})
        wait_for(lambda: len(platform.polls) >= before + 2, "independent worker")
        platform.incoming(FRIEND, "切换后独立回复")
        wait_for(lambda: len(platform.sends) == 3, "independent reply")
        assert platform.prompts == ["切换后独立回复"] and len(model.calls) == 10
        post("bot/stop", {})
        assert not platform.unhandled
        select(page, "station")
        before = len(platform.polls)
        post("bot/start", {})
        wait_for(lambda: len(platform.polls) >= before + 2, "station before shutdown")
        station.close()
        stack.close()
        platform.incoming(FRIEND, "工作站已退出")
        wait_for(lambda: get("status")["bot"]["state"] == "station_reconnect", "stopped station")
        assert len(model.calls) == 10 and len(platform.sends) == 3 and platform.prompts == ["切换后独立回复"]
        post("bot/stop", {})

    with ExitStack() as stack:
        request, origin = stack.enter_context(serve(package, root / "工作站测试", secrets.token_hex(20), with_origin=True))
        setup(request, f"http://127.0.0.1:{model.server_port}/v1")
        station = browser.new_page()
        station.goto(origin)
        station.locator("#settings-tab").click(timeout=10000)
        station.locator("#wechat-ai-grant").click(timeout=10000)
        expect(station.locator("#wechat-ai-revoke")).to_be_visible()
        run(exe, root, platform, browser, output, exercise=begin)
        run(exe, root, platform, browser, output, exercise=restart)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--output", required=True, type=Path)
    parser.add_argument("--package", type=Path)
    args = parser.parse_args()
    args.output.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(prefix="wechat-retry-") as folder, \
            ThreadingHTTPServer(("127.0.0.1", 0), Handler) as server, \
            ThreadingHTTPServer(("127.0.0.1", 0), RecoveringProvider) as model, sync_playwright() as pw:
        root = Path(folder)
        package = args.package.resolve(strict=True) if args.package else build_station(root)
        server.platform = Platform()
        exe = compile_test(root, "http://127.0.0.1:" + str(server.server_port))
        model.calls, model.hold, model.failures = [], False, []
        for service in (server, model):
            threading.Thread(target=service.serve_forever, daemon=True).start()
        browser = pw.chromium.launch(channel="msedge", headless=True)
        try:
            with patch.dict(os.environ, LOCALAPPDATA=folder):
                exercise(package, exe, root, browser, server.platform, model, args.output)
        finally:
            browser.close()
            server.shutdown()
            model.shutdown()
    print("PASS station retry after restart, authentication failure, revocation, role, waiting UI and source switch")


if __name__ == "__main__":
    main()
