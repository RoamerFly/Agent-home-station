"""Real independent desktop with synthetic login, Open API and MP4 media only."""
import hashlib
import tempfile
from pathlib import Path
from urllib.parse import parse_qs, urlparse

from playwright.sync_api import expect, sync_playwright
from test_bilibili_library import account, click, connect, fixture_build, launch


def authorize(page):
    callback = "https://callbacks.example.test/bilibili"
    page.get_by_text("展开授权设置", exact=True).click()
    for label, value in (("Client ID", "fixture-app"), ("App Secret", "fixture-app-secret"), ("回调地址", callback)):
        page.get_by_label(label, exact=True).fill(value)
    click(page, "生成授权链接")
    url = page.get_by_role("link", name="在浏览器打开 B 站授权").get_attribute("href")
    state = parse_qs(urlparse(url).query)["state"][0]
    page.get_by_label("浏览器返回的完整回调地址").fill(f"{callback}?code=fixture-code&state={state}")
    click(page, "完成授权")
    expect(page.get_by_text("已授权", exact=True)).to_be_visible()


def exercise(browser, root, exe):
    video = root / "video.mp4"
    digest = hashlib.sha256(video.read_bytes()).hexdigest()
    log = root / "publication.log"

    def drafts():
        click(page, "作品与发布")
        click(page, "制作与发布")
        expect(page.locator(".cw-draft")).to_be_visible()

    def import_video():
        with page.expect_file_chooser() as chooser:
            click(page, "导入 MP4")
        chooser.value.set_files(video)
        expect(page.locator(".cw-draft video")).to_be_visible()
        expect(page.locator(".cw-draft video")).to_have_js_property("duration", 16)

    def approve(title):
        form = page.locator(".pub-review-form")
        expect(form).to_be_visible()
        form.get_by_label("标题").fill(title)
        form.get_by_label("标签").fill("合成,测试")
        form.get_by_label("发布分区编号").fill("17")
        form.get_by_label("可见范围").select_option("public")
        if title == "已核对成片":
            def check_approval(route):
                for invalid in ({"proof": ""}, {"visibility": ""}, {"manifest_sha256": "0" * 64}):
                    response = route.fetch(post_data={**route.request.post_data_json, **invalid})
                    assert response.status == 409 and not log.exists()
                route.continue_()
            page.route("**/publishing/approve?*", check_approval, times=1)
        with page.expect_request("**/publishing/approve?*") as observed:
            click(form, "确认公开投稿")
        return observed.value

    def replay(request):
        result = page.request.post(request.url, data=request.post_data, headers={
            "Origin": request.all_headers()["origin"], "X-Workbench": request.headers["x-workbench"]})
        assert result.status == 409, result.status

    with launch(browser, exe, root) as page:
        account(page)
        connect(page, "first", "101")
        click(page, "返回设置")
        drafts()
        import_video()
        import_video()
        expect(page.locator(".cw-draft select option")).to_have_count(2)
        page.locator(".cw-draft").get_by_label("标题").fill("合成稿件")
        page.locator(".cw-draft").get_by_label("简介").fill("本机成片")
        click(page, "保存草稿")
        queue = page.locator(".cw-queue")
        expect(queue).to_contain_text("合成稿件")
        click(page, "审核发布参数")
        expect(page.get_by_role("button", name="确认并发布")).to_be_disabled()
        expect(page.locator(".pub-review-dialog")).to_contain_text("启用投稿授权")
        click(page, "暂不发布")
        expect(queue.locator(".cw-comment")).to_have_count(1)
        assert not log.exists()
        account(page)
        authorize(page)
        click(page, "返回设置")
        drafts()
        click(queue, "审核作品")
        expect(page.locator(".pub-review-dialog video")).to_have_js_property("duration", 16)
        request = approve("已核对成片")
        expect(page.locator(".pub-review-dialog")).to_contain_text("平台已受理")
        replay(request)
        click(page.locator(".pub-review-dialog"), "关闭")
        expect(queue).to_contain_text("BV1aB2cD3e4F")
        assert log.read_text("utf8").splitlines() == ["init", "part 1 " + digest, "merge", "post 已核对成片"]
        click(page, "新建作品")
        page.locator(".cw-draft select").select_option("work-" + digest)
        page.locator(".cw-draft").get_by_label("标题").fill("另一份草稿")
        click(page, "保存草稿")
        expect(queue).to_contain_text("另一份草稿")
    private = next(root.rglob("publication-settings.json")).read_bytes()
    for value in (b"fixture-app-secret", b"fixture-access", b"fixture-refresh"):
        assert value not in private
    with launch(browser, exe, root) as page:
        click(page, "发布审核 1")
        expect(page.locator(".pub-review-dialog")).to_contain_text("另一份草稿")
        click(page.locator(".pub-review-dialog"), "关闭")
        drafts()
        queue = page.locator(".cw-queue")
        click(queue, "查看状态")
        expect(queue).to_contain_text("已发布")
        click(queue, "取消")
        expect(queue).to_contain_text("已取消")
        assert log.read_text("utf8").splitlines()[-1] == "view"
        page.locator(".cw-draft select").select_option("work-" + digest)
        page.locator(".cw-draft").get_by_label("标题").fill("测试中断")
        click(page, "审核发布参数")
        lost = approve("回执丢失")
        expect(page.locator(".pub-review-dialog")).to_contain_text("等待平台回执")
        replay(lost)
        click(page.locator(".pub-review-dialog"), "关闭")
        expect(queue).to_contain_text("等待平台回执")
        expect(queue.get_by_text("继续发布")).to_have_count(0)
        assert log.read_text("utf8").count("post 回执丢失") == 1
        click(page, "新建作品")
        page.locator(".cw-draft select").select_option("work-" + digest)
        page.locator(".cw-draft").get_by_label("标题").fill("续传成片")
        click(page, "审核发布参数")
        (root / "fail-next-part").touch()
        approve("续传成片")
        expect(page.locator(".pub-review-dialog")).to_contain_text("等待平台回执")
        click(page.locator(".pub-review-dialog"), "关闭")
        expect(queue.get_by_text("继续发布")).to_have_count(1)
    with launch(browser, exe, root) as page:
        drafts()
        queue = page.locator(".cw-queue")
        assert log.read_text("utf8").splitlines()[-1] == "part interrupted"
        click(queue, "继续发布")
        expect(queue).to_contain_text("平台已受理")
        assert log.read_text("utf8").splitlines()[-5:] == [
            "init", "part interrupted", "part 1 " + digest, "merge", "post 续传成片"]
        account(page)
        click(page, "停用发布授权")
        expect(page.get_by_text("未授权", exact=True)).to_be_visible()
        connect(page, "second", "202")
        click(page, "返回设置")
        drafts()
        expect(queue).to_contain_text("还没有发布任务")
        expect(page.locator(".cw-draft select option")).to_have_count(1)
        expect(page.locator(".cw-draft").get_by_label("标题")).to_have_value("")
        assert hashlib.sha256(video.read_bytes()).hexdigest() == digest


if __name__ == "__main__":
    with tempfile.TemporaryDirectory(prefix="ahs-publication-") as base, sync_playwright() as pw:
        folder = Path(base)
        binary = fixture_build(folder, publishing=True)
        edge = pw.chromium.launch(channel="msedge", headless=True)
        try:
            exercise(edge, folder, binary)
        finally:
            edge.close()
    print("PASS: MP4 review, authorization, submission, replay, status, cancellation, lost response, restart and switch")
