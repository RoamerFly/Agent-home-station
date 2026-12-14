"""Real Windows management processes, separate profiles, synthetic logins and messages."""
import argparse
from contextlib import contextmanager
import hashlib
import os
from pathlib import Path
import secrets
import socket
import subprocess
import tempfile
import threading
from http.server import ThreadingHTTPServer

from playwright.sync_api import expect, sync_playwright
from test_wechat_message_chain import ROOT, FRIEND, KEY, TOKEN, Platform, Handler, compile_test, run, wait_for


def configure(get, post):
    cfg = get("config")
    cfg.update(provider="openai-compatible", base_url="https://workbench.invalid/v1", api_key=KEY,
               model="fixture", private_enabled=True, direct_ids=[FRIEND], filehelper_enabled=False)
    cfg["companion"]["enabled"] = False
    cfg["behavior"].update(random_delay=False, quote_replies=False, recover_backlog=False)
    post("config", cfg)


@contextmanager
def legacy(pw, root, exe, platform):
    with ThreadingHTTPServer(("127.0.0.1", 0), Handler) as native:
        native.platform = platform
        threading.Thread(target=native.serve_forever, daemon=True).start()
        folder = root / platform.account
        folder.mkdir()
        token = folder / "native-token"
        token.write_text(TOKEN, "utf8")
        with socket.socket() as sock:
            sock.bind(("127.0.0.1", 0))
            listen = f"127.0.0.1:{sock.getsockname()[1]}"
        base = "http://" + listen
        password = secrets.token_hex(24)
        env = {k: v for k, v in os.environ.items() if not k.startswith(("WECHAT_", "AGENT_", "AHS_"))}
        env.update(LOCALAPPDATA=str(root), PATH="", WECHAT_ADMIN_PASSWORD=password, WECHAT_ADMIN_LISTEN=listen,
                   WECHAT_ADMIN_ORIGIN=base, WECHAT_BOT_STATE_DIR=str(folder / "inbox"),
                   WECHAT_NATIVE_URL=f"http://127.0.0.1:{native.server_port}", WECHAT_NATIVE_TOKEN_FILE=str(token),
                   WECHAT_ADMIN_DATA_DIR=str(folder / "admin"), WECHAT_NATIVE_ACCOUNT=platform.account)
        proc = subprocess.Popen([exe], cwd=folder, env=env, creationflags=subprocess.CREATE_NO_WINDOW,
                                stderr=subprocess.DEVNULL)
        api = pw.request.new_context(base_url=base, extra_http_headers={"Origin": base}, timeout=5000)
        try:
            def ready():
                assert proc.poll() is None
                try:
                    with socket.create_connection(("127.0.0.1", int(listen.split(":")[1])), timeout=0.3):
                        return True
                except OSError:
                    return False
            wait_for(ready, "legacy console startup")
            login = api.post("/api/login", data={"password": password})
            assert login.ok, login.status
            headers = {"X-CSRF-Token": login.json()["csrf"]}

            def get(path):
                res = api.get("/api/" + path)
                assert res.ok, (path, res.status)
                return res.json()

            def post(path, data):
                res = api.post("/api/" + path, headers=headers, data=data)
                assert res.ok, (path, res.status, res.text()[:100])
                return res.json()

            configure(get, post)
            yield get, post, proc
        finally:
            api.dispose()
            if proc.poll() is None:
                proc.terminate()
            proc.wait(timeout=10)
            native.shutdown()


def exercise(root, pw, browser, desktop, admin, primary, output):
    peer, other = Platform("station"), Platform("unrelated")
    peer.scope = primary.scope

    def wait_state(get, name):
        wait_for(lambda: get("status")["bot"]["state"] == name, "state " + name)

    def start(get, post, platform):
        count = len(platform.polls)
        post("bot/start", {})
        wait_state(get, "running")
        wait_for(lambda: len(platform.polls) >= count + 2, "active cursor")

    def check(page, get, post):
        configure(get, post)
        with legacy(pw, root, admin, peer) as (station_get, station_post, proc), \
                legacy(pw, root, admin, other) as (other_get, other_post, _):
            start(station_get, station_post, peer)
            post("bot/start", {})
            wait_state(get, "account_busy")
            assert not primary.polls and not primary.sends
            expect(page.locator("#status-label")).to_contain_text("另一工作台", timeout=10000)
            expect(page.locator("#bot-detail")).to_contain_text("请先停止另一端")
            expect(page.locator("#status-dot")).to_have_class("status-dot warn")
            for width in (1280, 1440):
                page.set_viewport_size({"width": width, "height": 920})
                assert page.locator("#bot-state").evaluate("""el => {
                    const label = el.parentElement.querySelector('.metric-label');
                    const range = document.createRange();
                    range.selectNodeContents(label);
                    return range.getClientRects().length === 1 && el.scrollWidth <= el.clientWidth + 1;
                }"""), f"Agent metric wraps at {width}"
            page.screenshot(path=output / "account-busy.png", animations="disabled")
            start(other_get, other_post, other)
            peer.incoming(FRIEND, "双端同一账号")
            primary.incoming(FRIEND, "双端同一账号")
            other.incoming(FRIEND, "其他账号并行")
            wait_for(lambda: len(peer.sends) == len(other.sends) == 1, "two independent workers")
            assert not primary.polls and not primary.sends
            station_post("bot/stop", {})
            start(get, post, primary)
            primary.incoming(FRIEND, "交接后的消息")
            peer.incoming(FRIEND, "交接后的消息")
            wait_for(lambda: len(primary.sends) == 1, "normal handoff")
            assert primary.prompts.count("双端同一账号") == 1 and len(primary.prompts) == 3
            post("bot/stop", {})
            start(station_get, station_post, peer)
            assert primary.prompts.count("交接后的消息") == 1 and len(peer.sends) == 1, "replayed old owner's backlog"
            peer.incoming(FRIEND, "中断前已处理")
            primary.incoming(FRIEND, "中断前已处理")
            wait_for(lambda: len(peer.sends) == 2, "second handoff")
            proc.kill()
            proc.wait(timeout=10)
            start(get, post, primary)
            primary.incoming(FRIEND, "暂停回复")
            assert primary.hold.wait(8)
            assert primary.prompts.count("中断前已处理") == 1, "replayed after crash"
            primary.scope = hashlib.sha256(b"changed-login").hexdigest()
            primary.release.set()
            wait_state(get, "identity_unverified")
            assert len(primary.sends) == 1
            post("bot/start", {})
            wait_state(get, "identity_unverified")
            assert len(primary.sends) == 1
            other_post("bot/stop", {})
            post("bot/stop", {})
            assert not peer.unhandled and not other.unhandled and not primary.unhandled

    run(desktop, root, primary, browser, output, exercise=check)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--output", required=True, type=Path)
    args = parser.parse_args()
    args.output.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(prefix="wechat-execution-") as folder, \
            ThreadingHTTPServer(("127.0.0.1", 0), Handler) as server, sync_playwright() as pw:
        root = Path(folder)
        server.platform = Platform()
        desktop = compile_test(root, f"http://127.0.0.1:{server.server_port}")
        admin = root / "wechat-admin.exe"
        subprocess.run(["go", "build", "-overlay", root / "overlay.json", "-o", admin, "./cmd/wechat-admin"],
                       cwd=ROOT, check=True)
        threading.Thread(target=server.serve_forever, daemon=True).start()
        browser = pw.chromium.launch(channel="msedge", headless=True)
        try:
            exercise(root, pw, browser, desktop, admin, server.platform, args.output)
        finally:
            browser.close()
            server.shutdown()
    print("PASS Windows account ownership: same identity, concurrent peers, normal and crash handoff, changed login")


if __name__ == "__main__":
    main()
