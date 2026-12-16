"""Run two separate desktop processes with test-only Bilibili transports."""
import json
import os
from pathlib import Path
import secrets
import shutil
import subprocess
import tempfile
from unittest.mock import patch
from urllib.error import HTTPError

from playwright.sync_api import expect, sync_playwright
from test_bilibili_library import account, click, connect, fixture_build, launch
from test_windows_base_station import serve
from test_windows_component_tasks import SOURCE


def station_build(temp):
    package = temp / "工作站"
    binary = package / "data/main_setting/runtime/agent-home-station-server.exe"
    binary.parent.mkdir(parents=True)
    (package / "publictools").mkdir()
    shutil.copytree(SOURCE / "connected-apps/bilibili", package / "applications/bilibili")
    source = SOURCE / "internal/station/local_bilibili_workbench.go"
    code = source.read_text("utf8")
    marker = 'endpoint := "https://api.bilibili.com" + path'
    assert code.count(marker) == 1
    fake = temp / "station.go"
    fake.write_text(code.replace(marker, """
    switch path {
    case "/x/web-interface/nav":
        return map[string]any{"isLogin":true,"mid":"101","uname":"合成作者101"},nil
    case "/x/web-interface/view":
        return map[string]any{"aid":"777","owner":map[string]any{"mid":"101"}},nil
    case "/x/v2/reply/reply":
        return map[string]any{"root":map[string]any{"rpid":"101","mid":"302","oid":"777","type":"1","root":"0"}},nil
    }
    if post {panic("station attempted a duplicate submission")}
    return nil,errors.New("synthetic transport")
    """ + marker), encoding="utf8")
    overlay = temp / "station-overlay.json"
    overlay.write_text(json.dumps({"Replace": {str(source): str(fake)}}), "utf8")
    subprocess.run(["go", "build", "-overlay", overlay, "-o", binary, "./cmd/agent-home-station"],
                   check=True, cwd=SOURCE, timeout=180)
    return package


def exercise(browser, folder, package, exe):
    data = folder / "本地数据"
    api = "/api/local/apps/bilibili/workbench"
    with patch.dict(os.environ, LOCALAPPDATA=str(folder)), serve(
            package, data, secrets.token_hex(20), with_origin=True) as (request, origin):
        request("/api/local/home", {"action": "initialize"})
        request(api, {"action": "login", "cookie": "SESSDATA=fixture-first; bili_jct=fixture-csrf"})
        try:
            request(api + "/share-receipts", {"account_mid": "202"})
        except HTTPError as exc:
            assert exc.code == 409
            exc.close()
        else:
            raise AssertionError("wrong account accepted")
        path = data / "applications/bilibili/workbench/operations"
        path.mkdir(exist_ok=True, parents=True)
        old = dict(account_mid="101", bvid="BV1DEMO00001", action="reply", kind="video",
                   root="101", state="accepted", message="private-station-fixture")
        (path / "prior.json").write_text(json.dumps(old), "utf8")
        station = browser.new_page()
        station.set_default_timeout(8000)
        station.goto(origin + "/workbench/bilibili")
        account(station)
        station.get_by_text("本机互动记录", exact=True).click()
        with launch(browser, exe, folder) as page:
            account(page)
            connect(page, "first", "101")
            click(page, "作品与发布")
            click(page, "刷新作品")
            click(page, "刷新评论")
            first = page.locator(".cw-public-comments .cw-comment").filter(has_text="第一条")
            first.get_by_role("button", name="回复", exact=True).click()
            page.locator("#draft").fill("本机草稿")
            click(page, "保存草稿")
            page.locator("#sendDraft").click()
            expect(page.get_by_role("dialog", name="核对发送内容")).to_be_visible()
            log = folder / "reads.log"
            before = log.read_bytes()
            station.once("dialog", lambda d: d.accept())
            click(station, "同步历史互动记录")
            expect(station.locator(".cw-account-page")).to_contain_text("新增或补齐 1 条")
            click(page, "确认发送到 B 站")
            expect(page.locator(".cw-public-comments")).to_contain_text("已有回执")
            expect(page.locator("#draft")).to_have_value("本机草稿")
            assert log.read_bytes() == before
            expect(page.locator("body")).not_to_contain_text("private-station-fixture")
            first.get_by_role("button", name="点赞", exact=True).click()
            click(page, "确认点赞")
            expect(first).to_contain_text("平台已受理")
            assert "REACT 101 1" in log.read_text("utf8")
            result = request(api, dict(action="like", kind="video", account_mid="101", bvid=old["bvid"],
                                       root="101", liked=True, request_id="station-repeat"))
            assert result["state"] == "not_submitted" and "相同点赞" in result["error"], result
            account(page)
            page.get_by_text("本机互动记录", exact=True).click()
            click(page, "核对互动记录")
            expect(page.locator(".cw-account-page")).to_contain_text("已登记 1 条评论")
            assert request(api + "/share-receipts", {"account_mid": "101"})["added"] == 0
        station.close()


if __name__ == "__main__":
    with tempfile.TemporaryDirectory(prefix="ahs-coord-") as tmp, sync_playwright() as pw:
        root = Path(tmp)
        server = station_build(root)
        binary = fixture_build(root, review=True, delivery=True)
        edge = pw.chromium.launch(channel="msedge", headless=True)
        try:
            exercise(edge, root, server, binary)
        finally:
            edge.close()
    print("Two-process receipts OK: migration, stale approval, isolated draft, like, duplicate prevention")
