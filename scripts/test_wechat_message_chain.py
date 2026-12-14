"""Synthetic Windows desktop run. Both upstreams exist only in a temporary Go overlay."""
import argparse
import hashlib
import datetime
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import subprocess
import tempfile
import threading
import time
from urllib.parse import parse_qs, unquote, urlsplit

from playwright.sync_api import expect, sync_playwright


ROOT = Path(__file__).resolve().parents[1]
FRIEND = "wxid_synthetic"
ROOM = "4242@chatroom"
CONTACT = dict(id=FRIEND, username=FRIEND, displayName="小林（合成）", relation="friend")
GROUP = dict(id=ROOM, roomId=ROOM, displayName="旅行计划群（合成）", isInGroup=True)
KEY = "fixture-model-credential"
TOKEN = "fixture-native-credential"


def compile_test(root, endpoint):
    files = {}

    def overlay(name, patches):
        source = ROOT / name
        body = source.read_text("utf8")
        for old, new in patches:
            assert body.count(old) == 1, name
            body = body.replace(old, new)
        target = root / source.name
        target.write_text(body, "utf8")
        files[str(source)] = str(target)

    # Keep the actual UI, manager, worker, API clients and storage. Substitute
    # only the service launch and provider endpoint. No runtime injection flag.
    overlay("internal/workbench/wechatdesktop/server_windows.go", [
        ('"wechat-bot/internal/hostfile"', '"wechat-bot/internal/hostfile"\n "wechat-bot/internal/linuxnative"'),
        ("client, stop, err := startNative(root, dir)", f"""
            client,err:=linuxnative.NewAdmin(linuxnative.Config{{URL:"{endpoint}", Account:"desktop", TokenFile:filepath.Join(dir,"fixture-token")}})
            stop:=func()error{{return nil}}""")])
    overlay("internal/deepseek/client.go", [('endpoint: u.String(),', f'endpoint: "{endpoint}/chat/completions",')])
    marker = root / "fixture.payload"
    marker.write_text("synthetic", "utf8")
    files[str(ROOT / "internal/workbench/wechatdesktop/native.payload")] = str(marker)
    config = root / "overlay.json"
    config.write_text(json.dumps({"Replace": files}), "utf8")
    exe = root / "WeChatFixture.exe"
    subprocess.run(["go", "build", "-overlay", config, "-tags", "workbench_wechat", "-ldflags",
                    "-X main.applicationID=wechat", "-o", exe, "./cmd/application-workbench"], cwd=ROOT, check=True)
    return exe


class Platform:
    def __init__(self, account="desktop"):
        self.account = account
        self.scope = hashlib.sha256(("synthetic/" + account).encode()).hexdigest()
        self.events = []
        self.messages = {}
        self.sends = []
        self.prompts = []
        self.polls = []
        self.unhandled = set()
        self.read_ids = []
        self.finished = threading.Event()
        self.hold = threading.Event()
        self.release = threading.Event()

    def incoming(self, thread, text, **extra):
        index = str(len(self.events) + 1)
        key = "incoming-" + index
        self.messages[key] = dict(id=key, accountId=self.account, threadId=thread, senderId=FRIEND,
                                  type=1, body="/ai " + text, direction="incoming", serverId="400" + index,
                                  createdAt=datetime.datetime.now(datetime.timezone.utc).isoformat())
        self.messages[key].update(extra)
        self.events.append(dict(cursor=index, kind="message.committed",
                                data=dict(messageId=key, threadId=thread, direction="incoming", origin="sync")))
        return key

    def reply(self, method, url, headers, body):
        path = unquote(url.path)
        if path == "/chat/completions" and method == "POST":
            assert headers["Authorization"] == "Bearer " + KEY
            prompt = body["messages"][-1]["content"]
            self.prompts.append(prompt)
            if "暂停回复" in prompt:
                self.hold.set()
                self.release.wait(15)
                self.finished.set()
            answer = "收到群聊行程" if "群聊" in prompt else "收到私聊行程"
            return 200, dict(choices=[dict(message=dict(role="assistant", content=answer), finish_reason="stop")],
                             usage=dict(prompt_tokens=40, completion_tokens=8, total_tokens=48))
        assert headers["Authorization"] == "Bearer " + TOKEN
        account = dict(id=self.account, authenticated=True, connection="online", executionScope=self.scope)
        if path == "/v1/status":
            return 200, dict(serverId="local-synthetic")
        if path == "/v1/accounts":
            return 200, dict(items=[account])
        route = path.removeprefix("/v1/accounts/" + self.account)
        if route == "":
            return 200, account
        if route == "/events":
            after = int(parse_qs(url.query)["after"][0])
            events = self.events[after:]
            self.polls.append(after)
            return 200, dict(items=events, nextCursor=str(after + len(events)))
        if route.startswith("/messages/"):
            self.read_ids.append(route.split("/")[-1])
            return 200, self.messages[route.split("/")[-1]]
        if route == "/contacts":
            return 200, dict(items=[CONTACT])
        if route.startswith("/contacts/"):
            return 200, CONTACT
        if route == "/groups":
            return 200, dict(items=[GROUP])
        if route == "/groups/" + ROOM:
            return 200, GROUP
        if route == "/groups/" + ROOM + "/members/" + FRIEND:
            return 200, CONTACT
        if route.endswith("/members"):
            return 200, dict(items=[CONTACT])
        if route == "/threads":
            return 200, dict(items=[dict(id=row["id"], peerId=row["id"], displayName=row["displayName"], kind=kind)
                                    for row, kind in ((CONTACT, "direct"), (GROUP, "group"))])
        if route.startswith("/threads/") and route.endswith("/messages"):
            return 200, dict(items=[m for m in self.messages.values() if m["threadId"] == route.split("/")[2]])
        if route == "/sends" and method == "POST":
            self.sends.append((headers["Idempotency-Key"], body))
            n = str(len(self.sends))
            return 202, dict(id="fixture-" + n, destination=body["threadId"], accountId=self.account, kind="text",
                             state="accepted", serverId="600" + n, clientId="500" + n)
        self.unhandled.add((method, route))
        return 404, {}


class Handler(BaseHTTPRequestHandler):
    def dispatch(self):
        body = self.rfile.read(int(self.headers.get("Content-Length", 0)))
        status, data = self.server.platform.reply(self.command, urlsplit(self.path), self.headers,
                                                  json.loads(body) if body else None)
        payload = json.dumps(data).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(payload)))
        self.end_headers()
        try:
            self.wfile.write(payload)
        except (ConnectionResetError, BrokenPipeError, ConnectionAbortedError):
            if self.path != "/chat/completions":
                raise

    do_GET = do_POST = dispatch

    def log_message(self, *args):
        pass


def wait_for(condition, description):
    limit = time.monotonic() + 9
    while not condition():
        if time.monotonic() >= limit:
            raise AssertionError(description)
        time.sleep(0.1)


def run(exe, profile, platform, browser, output, restart=False, exercise=None):
    env = dict(os.environ, LOCALAPPDATA=str(profile), PATH="")
    private = profile / "AgentHome/Workbenches/wechat/Private"
    private.mkdir(parents=True, exist_ok=True)
    (private / "fixture-token").write_text(TOKEN, "utf8")
    proc = subprocess.Popen([exe, "--desktop-stdio"], env=env, cwd=profile, stdin=subprocess.PIPE, stdout=subprocess.PIPE)
    page = browser.new_page(viewport=dict(width=1440, height=920))
    page.set_default_timeout(6000)
    try:
        launch = proc.stdout.readline().decode().strip()
        base = "http://" + urlsplit(launch).netloc
        page.goto(launch, wait_until="commit")
        expect(page.locator("#account-select")).to_be_visible()
        api = page.context.request

        def get(path):
            res = api.get(base + "/api/" + path)
            assert res.ok, (path, res.status, res.text()[:100])
            return res.json()

        def post(path, data):
            headers = {"Origin": base, "X-CSRF-Token": get("session")["csrf"]}
            res = api.post(base + "/api/" + path, headers=headers, data=data)
            assert res.ok, (path, res.status, res.text()[:150])
            return res.json()

        assert get("status")["native"]["authenticated"]
        for kind, target in (("contacts", FRIEND), ("groups", ROOM)):
            assert get("catalog?kind=" + kind)["items"][0]["id"] == target
        if exercise:
            return exercise(page, get, post)
        if restart:
            previous = len(platform.polls)
            assert get("config")["key_configured"] and not get("config").get("api_key")
            post("bot/start", {})
            wait_for(lambda: len(platform.polls) >= previous + 2, "worker did not resume")
            assert all(n == len(platform.events) for n in platform.polls[previous:])
            assert len(platform.sends) == 2 and len(platform.prompts) == 3
            post("bot/stop", {})
            return
        cfg = get("config")
        cfg.update(provider="openai-compatible", base_url="https://workbench.invalid/v1", api_key=KEY,
                   model="fixture", private_enabled=True, direct_ids=[FRIEND], filehelper_enabled=False,
                   group_rules=[dict(id=ROOM, name=GROUP["displayName"], mode="all", prefix="/ai ")])
        cfg["companion"]["enabled"] = False
        cfg["behavior"].update(random_delay=False, quote_replies=False, recover_backlog=False)
        post("config", cfg)
        post("bot/start", {})
        wait_for(lambda: len(platform.polls) >= 2, "worker did not initialize")
        blocked = platform.incoming("wxid_not_authorized", "未授权内容")
        for i, (thread, prompt) in enumerate(((FRIEND, "私聊行程"), (ROOM, "群聊行程")), 1):
            platform.incoming(thread, prompt)
            wait_for(lambda: len(platform.sends) >= i, "no submission for " + prompt)
        wait_for(lambda: sum(r.get("event") == "message_sent" for r in get("logs")["items"]) == 2, "missing receipt")
        assert blocked not in platform.read_ids and platform.prompts == ["私聊行程", "群聊行程"]
        assert [b["threadId"] for _, b in platform.sends] == [FRIEND, ROOM]
        assert [b["text"] for _, b in platform.sends] == ["收到私聊行程", "收到群聊行程"]
        assert len({key for key, _ in platform.sends if key}) == 2
        accepted = [r for r in get("logs")["items"] if r["event"] == "message_sent"]
        assert [(r["thread_id"], r["status"], r["message_id"]) for r in accepted] == [
            (FRIEND, "accepted", "incoming-2"), (ROOM, "accepted", "incoming-3")]
        assert get("catalog?kind=members&thread=" + ROOM)["items"][0]["id"] == FRIEND
        page.locator('.main-nav[data-section="logs"]').click()
        expect(page.locator("#logs")).to_be_visible()
        for _, body in platform.sends:
            expect(page.locator("#logs .round-summary").filter(has_text=body["text"])).to_be_visible()
        page.screenshot(path=output / "rounds.png", animations="disabled")
        trace = platform.incoming(FRIEND, "暂停回复")
        assert platform.hold.wait(6), "model was not called"
        page.locator("#sidebar-refresh").click()
        page.locator("#logs .round-summary").filter(has_text="暂停回复").click()
        with page.expect_response(lambda r: urlsplit(r.url).path == "/api/logs/round/cancel") as result:
            page.get_by_role("button", name="取消回合", exact=True).click()
        assert result.value.ok and result.value.json()["cancelled"]
        assert not platform.finished.is_set(), "cancellation waited for the model"
        platform.release.set()
        assert platform.finished.wait(3)
        expect(page.locator("dialog[open] .dialog-heading p")).to_contain_text("已取消后续处理")
        expect(page.get_by_text("已停止后续处理，已提交的消息仍可能送达。", exact=True)).to_be_visible()
        page.screenshot(path=output / "cancelled.png", animations="disabled")
        post("bot/stop", {})
        assert len(platform.sends) == 2, "cancelled round was submitted"
        assert not platform.unhandled, platform.unhandled
        state = json.loads((private / "bot-state/messages-v2.json").read_bytes())
        assert state["closed_rounds"][FRIEND + "\x00" + trace]
        assert [(d["thread"], d["state"], d["server_id"]) for d in state["deliveries"]] == [
            (FRIEND, "accepted", "6001"), (ROOM, "accepted", "6002")]
    except Exception:
        print("diagnostics", platform.unhandled, len(platform.polls), len(platform.prompts), len(platform.sends))
        if page.url != "about:blank":
            print("logs", [(r.get("event"), r.get("reason"), r.get("status")) for r in get("logs")["items"][:18]])
        raise
    finally:
        platform.release.set()
        page.context.close()
        proc.stdin.close()
        assert proc.wait(timeout=22) == 0


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--output", required=True, type=Path)
    args = parser.parse_args()
    args.output.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(prefix="wechat-chain-") as folder, \
            ThreadingHTTPServer(("127.0.0.1", 0), Handler) as server, sync_playwright() as pw:
        server.platform = Platform()
        exe = compile_test(Path(folder), "http://127.0.0.1:" + str(server.server_port))
        threading.Thread(target=server.serve_forever, daemon=True).start()
        browser = pw.chromium.launch(channel="msedge", headless=True)
        try:
            run(exe, Path(folder), server.platform, browser, args.output)
            run(exe, Path(folder), server.platform, browser, args.output, restart=True)
            print("Synthetic contacts, direct and group replies, receipts, cancellation and restart passed")
        finally:
            browser.close()
            server.shutdown()


if __name__ == "__main__":
    main()
