"""Local-only creator publication UI, real media, synthetic login, offline restart."""
import argparse
import hashlib
import subprocess
import tempfile
from pathlib import Path

from playwright.sync_api import expect, sync_playwright
from test_douyin_desktop import build, click, launch


def exercise(browser, root, exe, original, output):
    folder = root / "AgentHome/Workbenches/douyin/Library"
    log, mode = folder / "browser.log", folder / "scenario"
    mp4, webm = root / "海岸 01.mp4", root / "日出.webm"
    for file, codec in [(mp4, "libx264"), (webm, "libvpx-vp9")]:
        subprocess.run(["ffmpeg", "-v", "error", "-f", "lavfi", "-i", "testsrc2=s=480x270:r=24:d=2",
                        "-c:v", codec, "-pix_fmt", "yuv420p", file], check=True, timeout=30)

    def drafts():
        click(page, "作品与发布")
        click(page, "制作与发布")
        expect(page.locator(".cw-draft")).to_be_visible()
        expect(page.get_by_role("button", name="导入视频")).to_be_enabled()

    def upload(file):
        with page.expect_file_chooser() as chooser:
            click(page, "导入视频")
        chooser.value.set_files(file)
        expect(page.locator(".cw-draft video")).to_have_js_property("duration", 2)
        expect(page.locator(".cw-draft select option:checked")).to_contain_text(file.name)

    with launch(browser, exe, root) as page:
        click(page, "角色及设置")
        click(page, "管理账号与授权")
        click(page, "打开抖音登录")
        click(page, "确认登录并读取公开作品")
        expect(page.get_by_label("读取作品评论")).not_to_be_checked()
        before = log.read_bytes()
        drafts()
        upload(mp4)
        draft = page.locator(".cw-draft")
        draft.get_by_label("标题").fill("周末的海岸")
        draft.get_by_label("简介").fill("海边散步")
        click(draft, "保存草稿")
        expect(draft).to_contain_text("草稿已保存")
        expect(page.locator(".cw-queue")).to_contain_text("周末的海岸")
        click(draft, "审核发布参数")
        form = page.locator(".pub-review-form")
        expect(form.get_by_label("可见范围")).to_have_value("private")
        expect(page.get_by_label("送审视频")).to_have_js_property("duration", 2)
        form.get_by_label("标题").fill("周末的海岸 · 第二版")
        form.get_by_label("话题").fill("日常,海边")
        form.get_by_label("可见范围").select_option("friends")
        expect(form).not_to_contain_text("确认向好友发布")
        with page.expect_request("**/publishing/revise?*") as request:
            click(form, "保存审核修改")
        expect(page.locator(".pub-review-dialog")).to_contain_text("审核修改已保存到本机")
        old = request.value
        response = page.request.post(old.url, data=old.post_data, headers={
            "Origin": old.all_headers()["origin"], "X-Workbench": old.headers["x-workbench"]})
        assert response.status == 409
        click(page.locator(".pub-review-dialog"), "关闭")
        expect(page.locator(".cw-queue .cw-comment")).to_have_count(1)
        assert before == log.read_bytes()
    with launch(browser, original or exe, root) as page:
        drafts()
        queue = page.locator(".cw-queue")
        draft = page.locator(".cw-draft")
        expect(queue).to_contain_text("周末的海岸 · 第二版")
        click(queue, "编辑草稿")
        expect(draft.get_by_label("简介")).to_have_value("海边散步")
        upload(webm)
        draft.get_by_label("标题").fill("日出时分")
        click(draft, "保存草稿")
        expect(queue).to_contain_text("日出时分")
        expect(queue.locator(".cw-comment")).to_have_count(1)
        expect(draft.get_by_role("button", name="保存草稿")).to_be_in_viewport(ratio=1)
        if output:
            output.mkdir(exist_ok=True, parents=True)
            page.screenshot(path=output / "drafts.png")
        click(queue, "审核作品")
        form = page.locator(".pub-review-form")
        expect(form.get_by_label("可见范围")).to_have_value("friends")
        expect(form.get_by_label("话题")).to_have_value("日常，海边")
        expect(page.locator(".pub-review-media img")).to_have_count(0)
        expect(page.get_by_label("送审视频")).to_have_js_property("duration", 2)
        if output:
            page.screenshot(path=output / "review.png")
        click(form, "返回草稿")
        page.once("dialog", lambda d: d.accept())
        click(queue, "取消")
        expect(queue).to_contain_text("已取消")
        expect(queue.get_by_role("button", name="审核作品")).to_have_count(0)
        assert before == log.read_bytes()
        for file in (mp4, webm):
            name = "work-" + hashlib.sha256(file.read_bytes()).hexdigest() + file.suffix
            assert next(folder.rglob(name)).read_bytes() == file.read_bytes()
    with launch(browser, exe, root) as page:
        mode.write_text("second", "utf8")
        click(page, "角色及设置")
        click(page, "管理账号与授权")
        click(page, "切换账号")
        click(page, "确认登录并读取公开作品")
        expect(page.get_by_label("读取作品评论")).to_be_enabled()
        drafts()
        expect(page.locator(".cw-queue")).not_to_contain_text("日出时分")
        expect(page.locator(".cw-draft select option")).to_have_count(1)
    print("PASS: local MP4/WebM, review, stale revision, offline restart, edit, cancellation and account isolation")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--exe", type=Path)
    parser.add_argument("--output", type=Path)
    args = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="ahs-douyin-drafts-") as temp, sync_playwright() as pw:
        folder = Path(temp)
        binary = build(folder)
        edge = pw.chromium.launch(channel="msedge", headless=True)
        try:
            exercise(edge, folder, binary, args.exe.resolve(strict=True) if args.exe else None, args.output)
        finally:
            edge.close()
