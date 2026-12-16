"""Exercise owner source grants on an isolated Windows station in Edge."""
import argparse
from pathlib import Path
import secrets
import shutil
import subprocess
import tempfile

from playwright.sync_api import expect, sync_playwright
from test_windows_base_station import serve


def verify(runtime_root):
    repo = Path(__file__).resolve().parents[1]
    with tempfile.TemporaryDirectory(prefix="ahs-source-grants-") as temporary:
        package = Path(temporary) / "临时 工作站"
        binary = package / "data/main_setting/runtime/agent-home-station-server.exe"
        binary.parent.mkdir(parents=True)
        subprocess.run(["go", "build", "-trimpath", "-o", str(binary), "./cmd/agent-home-station"],
                       cwd=repo, check=True)
        for name in ("windows-python-cli", "windows-agent-host"):
            shutil.copytree(runtime_root / name, package / "env" / name)
        shutil.copytree(repo / "templates/plugins/python-stdio", package / "publictools/example-echo")
        shutil.copytree(repo / "connected-apps/bilibili", package / "applications/bilibili")
        data = Path(temporary) / "synthetic-data"
        with serve(package, data, secrets.token_hex(20), with_origin=True) as (request, origin):
            request("/api/local/home", {"action": "initialize"})
            with sync_playwright() as pw:
                browser = pw.chromium.launch(channel="msedge", headless=True)
                page = browser.new_page(viewport={"width": 1280, "height": 800})
                page.set_default_timeout(8000)
                page.route("**/*", lambda r: r.continue_() if r.request.url.startswith(origin + "/") else r.abort())
                errors = []
                page.on("pageerror", lambda e: errors.append(str(e)))
                # Supply synthetic names only. Actual saves still reach the
                # isolated server, which must reject these unbound targets.
                page.route(origin + "/api/local/tool-grants/wechat", lambda route: route.fulfill(json={"targets": [
                    {"account": "fixture", "thread": "owner", "source_binding": "a" * 64, "write": True},
                    {"account": "fixture", "thread": "room@chatroom", "source_binding": "b" * 64, "write": False},
                ]}))
                page.goto(origin)
                page.locator("#project-tools-tab").click()
                page.locator('[data-tool="example-echo"]').click()
                dialog = page.locator("#tool-dialog")
                dialog.get_by_role("button", name="授权并安装", exact=True).click()
                dialog.get_by_role("button", name="启用", exact=True).click()
                main = dialog.get_by_label("主聊天源码权限", exact=True)
                bili = dialog.get_by_label("B 站工作台源码权限", exact=True)
                douyin = dialog.get_by_label("抖音工作台源码权限", exact=True)
                expect(main).to_be_enabled()
                expect(main).to_have_value("off")
                expect(bili).to_have_value("off")
                expect(douyin).to_have_value("off")
                owner = dialog.get_by_label("微信 fixture · owner源码权限", exact=True)
                room = dialog.get_by_label("微信 fixture · room@chatroom源码权限", exact=True)
                expect(owner.locator("option")).to_have_count(3)
                expect(room.locator("option")).to_have_count(2)
                with page.expect_response(lambda r: r.url.endswith("/api/local/tool-grants") and r.request.method == "PUT") as denied:
                    owner.select_option("checkout")
                assert denied.value.status == 409
                expect(owner).to_have_value("off")
                expect(room).to_have_value("off")
                for field, value in [(main, "checkout"), (bili, "read")]:
                    field.select_option(value)
                    expect(field).to_be_enabled()
                    expect(field).to_have_value(value)
                page.locator("#tool-dialog-refresh").click()
                expect(main).to_be_enabled()
                expect(main).to_have_value("checkout")
                expect(bili).to_have_value("read")
                expect(douyin).to_have_value("off")
                sources = request("/api/local/tool-grants")["sources"]
                if {(x["scope"], x["plugin_id"], x["checkout"]) for x in sources} != {
                    ("main", "example-echo", True), ("bilibili", "example-echo", False)
                }:
                    raise RuntimeError("unexpected scope")
                main.select_option("off")
                expect(main).to_be_enabled()
                expect(main).to_have_value("off")
                dialog.get_by_role("button", name="停用", exact=True).click()
                expect(bili).to_have_value("stale")
                bili.select_option("off")
                expect(bili).to_have_value("off")
                expect(dialog.get_by_text("B 站工作台源码权限已保存。", exact=False)).to_be_visible()
                if request("/api/local/tool-grants").get("sources") or errors:
                    raise RuntimeError("owner grant was not withdrawn cleanly", errors)
                page.locator("#tool-dialog-close").click()
                page.locator("#app-tools-tab").click()
                details = page.locator('details[data-source-app="bilibili"]')
                details.locator("summary").click()
                app_main = details.get_by_label("主聊天源码权限", exact=False)
                app_bili = details.get_by_label("B 站工作台源码权限", exact=False)
                expect(details.get_by_role("combobox")).to_have_count(2)
                expect(app_main).to_have_value("off")
                expect(app_bili).to_have_value("off")
                for field, value in [(app_main, "read"), (app_bili, "checkout")]:
                    field.select_option(value)
                    expect(field).to_be_enabled()
                    expect(field).to_have_value(value)
                page.locator("#project-tools-refresh").click()
                expect(page.locator("#app-tools-panel")).to_have_attribute("aria-busy", "false")
                expect(app_main).to_have_value("read")
                expect(app_bili).to_have_value("checkout")
                sources = request("/api/local/tool-grants")["sources"]
                if {(x["scope"], x["app_id"], x["checkout"]) for x in sources} != {
                    ("main", "bilibili", False), ("bilibili", "bilibili", True)
                }:
                    raise RuntimeError("unexpected application source scope")
                for field in [app_main, app_bili]:
                    field.select_option("off")
                    expect(field).to_be_enabled()
                if request("/api/local/tool-grants").get("sources") or errors:
                    raise RuntimeError("application source revocation failed", errors)
                browser.close()
    print("Windows Edge source grants OK")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--runtime-root", type=Path, required=True)
    verify(parser.parse_args().runtime_root.resolve(strict=True))
