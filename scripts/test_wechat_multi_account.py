"""Two active synthetic WeChat logins with colliding thread and message IDs."""
import argparse
import json
from urllib.parse import parse_qs
from http.server import ThreadingHTTPServer
import os
from pathlib import Path
import secrets
import tempfile
import threading
from unittest.mock import patch
import zipfile

from playwright.sync_api import expect, sync_playwright

from test_bilibili_chat import build_station
from test_bilibili_station_ai import Provider, setup, serve
from test_wechat_message_chain import Handler, Platform, compile_test, run, wait_for, FRIEND, KEY, TOKEN
from test_wechat_station_ai import select


class Accounts(Platform):
    def __init__(self):
        super().__init__()
        self.second = Platform("second")
        self.lookups = []
        self.media_reads = []
        self.receipt = None

    def reply(self, method, url, headers, body):
        if url.path == "/v1/accounts":
            assert headers["Authorization"] == "Bearer " + TOKEN
            return 200, dict(items=[dict(id=x, alias=x, authenticated=True, connection="online")
                                    for x in ("desktop", "second")])
        if url.path == "/v1/accounts/second" or url.path.startswith("/v1/accounts/second/"):
            if url.path.endswith("/sends/media-1"):
                assert method == "GET" and headers["Authorization"] == "Bearer " + TOKEN
                self.media_reads.append(method)
                return 200, dict(id="media-1", accountId="second", destination=FRIEND,
                                 kind="send", sourceId="synthetic-source", state="accepted", serverId="7301")
            if url.path.endswith("/sends/by-idempotency-key"):
                assert method == "GET" and headers["Authorization"] == "Bearer " + TOKEN
                key = parse_qs(url.query)["key"][0]
                self.lookups.append(key)
                if key == "earlier-key":
                    return 200, dict(self.receipt, id="earlier-id", state="failed", serverId="")
                assert key == self.second.sends[0][0]
                return 200, self.receipt
            code, result = self.second.reply(method, url, headers, body)
            if method == "POST" and url.path.endswith("/sends") and self.receipt is None:
                # The platform committed the text, but its acknowledgement was lost.
                self.receipt = dict(result, serverId="7201")
                return 503, {}
            return code, result
        return super().reply(method, url, headers, body)


def switch(page, account):
    with page.expect_navigation(wait_until="domcontentloaded"):
        page.locator("#account-select").select_option(account)
    expect(page.locator("#account-select")).to_have_value(account)
    page.locator('.main-nav[data-section="wechat"]').click()
    page.locator('.subnav-link[data-section="provider"]').click()
    expect(page.locator("#desktop-ai-source")).to_be_visible()


def configure(get, post, account):
    path = "config?account=" + account
    cfg = get(path)
    assert not cfg["key_configured"] and not cfg["desktop_ai"]["inherit"]
    cfg.update(private_enabled=True, direct_ids=[FRIEND], filehelper_enabled=False)
    if account == "second":
        cfg.update(provider="openai-compatible", base_url="https://workbench.invalid/v1", api_key=KEY,
                   model="fixture")
    cfg["companion"]["enabled"] = False
    cfg["behavior"].update(random_delay=False, quote_replies=False, recover_backlog=False)
    post(path, cfg)


def exercise(package, exe, root, browser, platform, model, output):
    secondary = platform.second

    def check_sources(page, get):
        assert [x["id"] for x in get("accounts")["items"]] == ["desktop", "second"]
        main = get("config?account=desktop")
        other = get("config?account=second")
        assert main["desktop_ai"]["source"] == "station" and not main["key_configured"]
        assert main["desktop_ai"]["inherit"] and not main.get("api_key")
        assert other["desktop_ai"]["source"] == "independent" and other["key_configured"]
        assert not other["desktop_ai"]["inherit"] and not other.get("api_key")
        switch(page, "second")
        expect(page.locator("#desktop-ai-source")).to_have_value("independent")
        expect(page.locator("#desktop-ai-inherit")).to_be_disabled()
        expect(page.locator("#api-key")).to_have_value("")
        switch(page, "desktop")
        expect(page.locator("#desktop-ai-source")).to_have_value("station")
        expect(page.locator("#desktop-ai-inherit")).to_be_checked()

    def first(page, get, post):
        for account in ("desktop", "second"):
            configure(get, post, account)
        page.reload()
        expect(page.locator("#account-select")).to_have_value("desktop")
        select(page, "station", True)
        check_sources(page, get)
        for account in ("desktop", "second"):
            post("bot/start?account=" + account, {})
        wait_for(lambda: min(len(platform.polls), len(secondary.polls)) >= 2, "both workers")
        assert platform.incoming(FRIEND, "主账号行程") == secondary.incoming(FRIEND, "小号行程")
        wait_for(lambda: len(platform.sends) == len(secondary.sends) == 1, "concurrent replies")
        assert len(model.calls) == 1
        key, payload = model.calls[0]
        assert key == "Bearer synthetic-station-value"
        assert "主账号行程" in str(payload) and "工作站合成角色" in str(payload) and "小号行程" not in str(payload)
        assert platform.prompts == ["小号行程"]
        assert "station-fixture" in platform.sends[0][1]["text"]
        assert secondary.sends[0][1]["text"] == "收到私聊行程"
        assert platform.sends[0][0] != secondary.sends[0][0], "shared delivery key"
        def event(account, name):
            return any(r.get("event") == name and r.get("message_id") == "incoming-1"
                       for r in get("logs?account=" + account)["items"])
        wait_for(lambda: event("desktop", "message_sent"), "primary receipt")
        wait_for(lambda: event("second", "delivery_waiting"), "pending secondary receipt")
        assert not event("second", "message_sent") and not platform.lookups
        page.screenshot(path=output / "main.png", animations="disabled")
        # Insert synthetic pre-switch evidence only after stopping the test worker.
        post("bot/stop?account=second", {})
        inbox = root / "AgentHome/Workbenches/wechat/Private/bot-state/accounts"
        previous, = inbox.glob("*/messages-v2.json")
        snapshot = json.loads(previous.read_bytes())
        pending, = snapshot["deliveries"]
        assert snapshot["account"] == "second" and pending["state"] == "waiting"
        pending.update(previous_keys=["earlier-key"], previous_texts=["旧尝试正文"])
        snapshot["media"] = [dict(key="media-key", id="media-1", state="checking_receipt",
                                  trace="incoming-1", input=pending["input"], kind="image",
                                  source_id="synthetic-source", title="旧附件标题", next=pending["next"])]
        previous.write_text(json.dumps(snapshot), "utf8")
        # Two station profiles may be saved at once. Restoring the second
        # account to independent must leave the primary worker authorized.
        switch(page, "second")
        linked = select(page, "station")
        assert not linked["key_configured"] and not linked["desktop_ai"]["inherit"]
        assert get("config?account=desktop")["enabled"]
        restored = select(page, "independent")
        assert restored["key_configured"] and not restored["desktop_ai"]["inherit"]
        count = len(secondary.polls)
        post("bot/start?account=second", {})
        wait_for(lambda: len(secondary.polls) >= count + 2, "fresh independent cursor")
        switch(page, "desktop")

    def second(page, get, post):
        check_sources(page, get)
        wait_for(lambda: len(platform.polls) >= primary_count + 2 and len(secondary.polls) >= other_count + 2,
                 "restart both workers")
        wait_for(lambda: any(r.get("event") == "message_sent" and
                             r.get("reason") == "delivery_confirmed_by_receipt_or_sync" and
                             r.get("message_id") == "incoming-1" for r in get("logs?account=second")["items"]),
                 "late secondary receipt")
        wait_for(lambda: any(r.get("reason") == "previous_media_receipt_confirmed" and
                             r.get("event") == "message_sent" and r.get("message_id") == "incoming-1"
                             for r in get("logs?account=second")["items"]), "late media receipt")
        rows = [r for r in get("logs?account=second")["items"] if r.get("message_id") == "incoming-1"]
        assert all(r.get("receipt_ref") for r in rows if r["event"] in {"delivery_waiting", "message_sent"}), [
            (r["event"], r.get("reason"), bool(r.get("receipt_ref"))) for r in rows]
        pending_refs = {r["receipt_ref"] for r in rows if r["event"] == "delivery_waiting"}
        confirmed_refs = {r["receipt_ref"] for r in rows if r["event"] == "message_sent"}
        assert len(pending_refs) == 1 and pending_refs < confirmed_refs
        assert not any(r.get("content") for r in rows if r["event"] == "message_sent")
        assert platform.lookups == ["earlier-key", secondary.sends[0][0]] and platform.media_reads == ["GET"]
        assert len(platform.sends) == len(secondary.sends) == 1 and len(model.calls) == len(platform.prompts) == 1
        model.hold = True
        assert platform.incoming(FRIEND, "撤权中的主号") == secondary.incoming(FRIEND, "小号继续")
        assert model.pending.wait(10)
        station.locator("#wechat-ai-revoke").click()
        expect(station.locator("#wechat-ai-grant")).to_be_visible()
        model.resume.set()
        wait_for(lambda: len(secondary.sends) == 2, "independent reply during revocation")
        post("bot/stop?account=desktop", {})
        assert len(platform.sends) == 1 and len(model.calls) == 2
        assert get("config?account=second")["enabled"]
        switch(page, "second")
        expect(page.locator("#desktop-ai-source")).to_have_value("independent")
        page.screenshot(path=output / "second.png", animations="disabled")
        secondary.incoming(FRIEND, "小号在撤权后")
        wait_for(lambda: len(secondary.sends) == 3, "independent after revocation")
        post("bot/stop?account=second", {})
        assert platform.prompts == ["小号行程", "小号继续", "小号在撤权后"]
        assert len(platform.sends) == 1 and len(model.calls) == 2
        assert not platform.unhandled and not secondary.unhandled, (platform.unhandled, secondary.unhandled)

    with serve(package, root / "station", secrets.token_hex(20), with_origin=True) as (request, origin):
        setup(request, f"http://127.0.0.1:{model.server_port}/v1")
        station = browser.new_page()
        station.goto(origin)
        station.locator("#settings-tab").click(timeout=10000)
        station.locator("#wechat-ai-grant").click(timeout=10000)
        expect(station.locator("#wechat-ai-revoke")).to_be_visible()
        run(exe, root, platform, browser, output, exercise=first)
        # Advance only the retry deadline in the stopped synthetic account.
        # Keep its original key, state, incoming event and accepted peer intact.
        inbox = root / "AgentHome/Workbenches/wechat/Private/bot-state/accounts"
        previous, = inbox.glob("*/messages-v2.json")
        original = json.loads(previous.read_bytes())["deliveries"][0]
        assert original["state"] == "waiting" and original["key"] == secondary.sends[0][0]
        profiles = list(inbox.glob("*/ai-*/messages-v2.json"))
        assert len(profiles) == 2
        for file in profiles:
            projection = json.loads(file.read_bytes())
            assert not projection.get("deliveries") and not projection.get("inbox")
            assert "收到私聊行程" not in str(projection) and "小号行程" not in str(projection)
            assert not projection.get("media") and len(projection["receipt_checks"]) == 3
            assert all(v not in str(projection) for v in ("synthetic-source", "旧附件标题", "旧尝试正文"))
        saved, = [p for p in profiles if (p.parent / "checkpoint.json").is_file()]
        data = json.loads(saved.read_bytes())
        prior, delivery, image = data["receipt_checks"]
        assert prior["key"] == "earlier-key" and image["kind"] == "image"
        assert data["account"] == "second" and delivery["state"] == "waiting"
        assert delivery["key"] == secondary.sends[0][0] and not delivery.get("server_id")
        for item in data["receipt_checks"]:
            item["next"] = "2000-01-01T00:00:00Z"
        saved.write_text(json.dumps(data), "utf8")
        primary_count, other_count = len(platform.polls), len(secondary.polls)
        run(exe, root, platform, browser, output, exercise=second)
        prior, accepted, image = json.loads(saved.read_bytes())["receipt_checks"]
        assert prior["state"] == "failed" and image["state"] == "accepted" and image["server_id"] == "7301"
        assert accepted["state"] == "accepted" and accepted["server_id"] == "7201"
        assert len(platform.lookups) == 2 and platform.media_reads == ["GET"]
        station.close()


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--output", required=True, type=Path)
    parser.add_argument("--station-zip", type=Path)
    args = parser.parse_args()
    args.output.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(prefix="wechat-accounts-") as folder, \
            ThreadingHTTPServer(("127.0.0.1", 0), Handler) as server, \
            ThreadingHTTPServer(("127.0.0.1", 0), Provider) as model, sync_playwright() as pw:
        root = Path(folder)
        if args.station_zip:
            with zipfile.ZipFile(args.station_zip) as z:
                z.extractall(root)
            package = root / "AgentHomeStation"
        else:
            package = build_station(root)
        server.platform = Accounts()
        exe = compile_test(root, "http://127.0.0.1:" + str(server.server_port))
        model.calls, model.hold, model.retry = [], False, False
        model.pending, model.resume = threading.Event(), threading.Event()
        for service in (server, model):
            threading.Thread(target=service.serve_forever, daemon=True).start()
        browser = pw.chromium.launch(channel="msedge", headless=True)
        try:
            with patch.dict(os.environ, LOCALAPPDATA=folder):
                exercise(package, exe, root, browser, server.platform, model, args.output)
        finally:
            model.resume.set()
            browser.close()
            server.shutdown()
            model.shutdown()
    print("PASS two WeChat accounts: same incoming ID, two models, UI switch, restart, prior attempt, text and media receipts, revocation")


if __name__ == "__main__":
    main()
