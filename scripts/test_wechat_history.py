"""Original console and two isolated models with synthetic native quote records."""
import secrets
from urllib.parse import unquote

from test_wechat_station_ai import FRIEND, KEY, Platform, expect, main, run, select, serve, setup, wait_for


class QuotedPlatform(Platform):
    def __init__(self):
        super().__init__()
        self.originals = {}
        self.local_requests = []

    def quote(self, text, original):
        self.originals[original["serverId"]] = original
        return self.incoming(FRIEND, text, type=49, appMessageType=57,
                             quote=dict(serverId=original["serverId"], type=original["type"]))

    def outgoing(self, number):
        row = self.sends[number - 1][1]
        return dict(id="out-" + str(number), accountId=self.account, threadId=FRIEND, senderId="self",
                    type=1, direction="outgoing", body=row["text"], serverId="600" + str(number),
                    createdAt=self.messages["incoming-" + str(number)]["createdAt"])

    def reply(self, method, url, headers, body):
        path = unquote(url.path)
        if path.startswith("/v1/accounts/desktop/messages/") and path.endswith("/quote"):
            key = path.split("/")[-2]
            ref = self.messages[key]["quote"]
            return 200, dict(accountId=self.account, threadId=FRIEND, messageId=key, state="resolved",
                             message=self.originals[ref["serverId"]], embeddedText="未经核实的嵌入文字")
        if path == "/chat/completions":
            self.local_requests.append(body)
        return super().reply(method, url, headers, body)


def history(package, exe, root, browser, platform, model, output):
    def start(post):
        n = len(platform.polls)
        post("bot/start", {})
        wait_for(lambda: len(platform.polls) >= n + 2, "new source cursor")

    def delivered(n):
        wait_for(lambda: len(platform.sends) >= n, f"reply {n}")
        assert len(platform.sends) == n

    def first(page, get, post):
        cfg = get("config")
        cfg.update(private_enabled=True, direct_ids=[FRIEND], filehelper_enabled=False,
                   provider="openai-compatible", base_url="https://workbench.invalid/v1", api_key=KEY, model="fixture")
        cfg["behavior"].update(random_delay=False, quote_replies=False, recover_backlog=False)
        post("config", cfg)
        page.reload()
        expect(page.locator("#account-select")).to_be_visible()
        select(page, "station")
        start(post)
        platform.incoming(FRIEND, "旧来源私有问题")
        delivered(1)
        original = platform.outgoing(1)
        assert "station-fixture" in original["body"]
        platform.quote("同来源引用回复", original)
        delivered(2)
        assert original["body"] in str(model.calls[-1][1]["messages"])
        assert not platform.local_requests
        assert select(page, "independent")["key_configured"]
        start(post)
        platform.quote("只处理本条新文字", original)
        delivered(3)
        assert "只处理本条新文字" in platform.prompts[-1]
        assert original["body"] not in str(platform.local_requests), "station reply crossed source boundary"
        platform.quote("旧请求也要隔离", platform.messages["incoming-1"])
        delivered(4)
        assert "旧来源私有问题" not in str(platform.local_requests)
        platform.incoming(FRIEND, "新来源可查问题")
        delivered(5)
        for anchor, ids, reason in [
            ("incoming-5", ["incoming-5", "incoming-1"], "合并消息中有不属于当前模型来源"),
            ("incoming-3", ["incoming-3"], "当前账号和模型来源无法核对原引用"),
        ]:
            try:
                post("logs/round/retry", dict(thread_id=FRIEND, message_id=anchor, message_ids=ids, mode="fresh"))
            except AssertionError as denied:
                assert "409" in str(denied) and reason in str(denied), denied
            else:
                raise AssertionError("cross-source round retry was queued")

    def second(page, get, post):
        wait_for(lambda: len(platform.polls) > prior, "resume checkpoint")
        platform.quote("重启后核对", platform.messages["incoming-5"])
        delivered(6)
        assert "新来源可查问题" in platform.prompts[-1]
        platform.quote("引用错误会话", dict(platform.messages["incoming-5"], threadId="other", body="其他会话秘密"))
        delivered(7)
        platform.quote("正文不一致", dict(platform.outgoing(5), body="替换的错误正文"))
        delivered(8)
        assert all(t not in str(platform.local_requests) for t in
                   ("其他会话秘密", "未经核实的嵌入文字", "替换的错误正文", "旧来源私有问题"))
        select(page, "station", True)
        start(post)
        platform.quote("切回工作站", platform.outgoing(5))
        delivered(9)
        assert len(model.calls) == 3 and "工作站合成角色" in str(model.calls[-1])
        assert platform.outgoing(5)["body"] not in str(model.calls[-1])
        assert "新来源可查问题" not in str(model.calls[-1])
        post("bot/stop", {})
        assert not platform.unhandled

    with serve(package, root / "站点", secrets.token_hex(20), with_origin=True) as (request, origin):
        setup(request, f"http://127.0.0.1:{model.server_port}/v1")
        station = browser.new_page()
        station.goto(origin)
        station.locator("#settings-tab").click(timeout=10000)
        station.locator("#wechat-ai-grant").click(timeout=10000)
        expect(station.locator("#wechat-ai-revoke")).to_be_visible()
        run(exe, root, platform, browser, output, exercise=first)
        prior = len(platform.polls)
        run(exe, root, platform, browser, output, exercise=second)
        station.close()


if __name__ == "__main__":
    main(history, QuotedPlatform)
