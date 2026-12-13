"""Current station entry for Bilibili owner reconciliation. No remote traffic."""
import argparse
from pathlib import Path
import shutil
import tempfile

from playwright.sync_api import expect, sync_playwright

from test_bilibili_library import SOURCE, click
from test_local_home_ui import start, stop


def exercise(browser, origin, output):
    page = browser.new_page(viewport={"width": 1450, "height": 950})
    page.set_default_timeout(6000)
    errors = []
    page.on("pageerror", lambda e: errors.append(str(e)))
    url = origin + "/api/local/publications"
    assert page.request.get(url + "?app_id=bilibili").status == 401
    page.goto(origin)
    page.locator("#initialize-button").click()
    page.locator("#chat-view").wait_for(state="visible")
    assert page.request.get(origin + "/api/apps/bilibili/connections").status == 200
    assert page.request.get(url + "?app_id=bilibili").json()["tasks"]["items"] == []
    task = dict(job_id="c" * 64, updated_at="2026-12-14T00:01:00Z", title="测试回执核对", state="awaiting_receipt", remote_id="",
                available_actions=["status", "reconcile"], progress=dict(stage="posting", total_parts=1, confirmed_parts=1))
    observed = []

    def publications(route):
        req = route.request
        if req.method == "GET":
            rows = [task] if "app_id=local" in req.url else []
            return route.fulfill(json={"tasks": {"items": rows, "has_more": False}})
        assert req.url == url + "/reconcile"
        data = req.post_data_json
        assert data["job_id"] == task["job_id"]
        observed.append(data["action"])
        if data["action"] == "candidates":
            assert data["page"] == 1 and data["page_size"] == 10
            return route.fulfill(json=dict(job_id=task["job_id"], page=1, page_size=10, has_more=False,
                                           items=[dict(bvid="BV1aB2cD3e4F", title="候选作品")]))
        assert data["action"] == "verify" and data["bvid"] == "BV1aB2cD3e4F"
        task["reconciliation"] = dict(bvid=data["bvid"], published=False, checked_at="2026-12-14T00:03:00Z")
        route.fulfill(json=dict(job_id=task["job_id"], item=task["reconciliation"]))

    page.route(url + "**", publications)
    page.locator("#apps-tab").click()
    expect(page.get_by_role("button", name="打开哔哩哔哩工作台")).to_be_visible()
    page.goto(origin + "/workbench/bilibili")
    click(page, "作品与发布")
    click(page, "制作与发布")
    panel = page.locator(".cw-queue .publication-reconciliation")
    panel.locator("summary").click()
    click(panel, "查找候选稿件")
    expect(panel).to_contain_text("候选作品")
    click(panel, "核对此稿件")
    expect(panel).to_contain_text("已核对 BV 号 BV1aB2cD3e4F，平台尚未显示公开")
    expect(panel).to_contain_text("不会改变原投稿任务状态")
    assert observed == ["candidates", "verify"] and not errors, (observed, errors)
    expect(page.locator(".cw-generation")).not_to_contain_text("null")
    expect(page.locator(".cw-generation")).not_to_contain_text("comfy_direct_failed")
    panel.scroll_into_view_if_needed()
    page.screenshot(path=output / "station-queue.png")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--binary", type=Path, required=True)
    parser.add_argument("--output", type=Path, required=True)
    args = parser.parse_args()
    args.output.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(prefix="ahs-review-station-") as tmp, sync_playwright() as pw:
        root = Path(tmp)
        shutil.copytree(SOURCE / "connected-apps/bilibili", root / "applications/bilibili")
        binary = Path(shutil.copyfile(args.binary, root / "station.exe"))
        proc, origin = start(binary, root / "host", root / "workspace")
        try:
            browser = pw.chromium.launch(channel="msedge", headless=True)
            try:
                exercise(browser, origin, args.output)
            finally:
                browser.close()
        finally:
            stop(proc)
    print("PASS: station home and registered creator UI, synthetic candidate and BV observation")
