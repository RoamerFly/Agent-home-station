"""Exercise the two real creator frontends with isolated profiles and synthetic platform adapters."""
import tempfile
from pathlib import Path
from playwright.sync_api import expect, sync_playwright
from test_bilibili_library import account, click, connect, fixture_build, launch
from test_douyin_desktop import build


def check(browser, root, app):
    bili = app == "bilibili"
    exe = fixture_build(root) if bili else build(root)
    if not bili:
        import subprocess
        subprocess.run(["ffmpeg", "-nostdin", "-loglevel", "error", "-f", "lavfi", "-i",
                        "testsrc2=s=480x270:r=24:d=2", "-c:v", "libx264", "-threads", "2",
                        root / "video.mp4"], check=True, timeout=30)
    errors = []
    for first in (True, False):
        with launch(browser, exe, root) as page:
            page.on("pageerror", lambda exc: errors.append(str(exc)))
            if first:
                if bili:
                    account(page)
                    connect(page, "first", "101")
                    click(page, "返回设置")
                else:
                    click(page, "角色及设置")
                    click(page, "管理账号与授权")
                    click(page, "打开抖音登录")
                    click(page, "确认登录并读取公开作品")
                    expect(page.get_by_label("读取作品评论")).not_to_be_checked()
                expect(page.get_by_label("允许发布作品")).to_have_count(0)
                expect(page.get_by_text("生成授权链接", exact=True)).to_have_count(0)
            click(page, "作品管理")
            click(page, "本机草稿与历史")
            draft = page.locator(".cw-draft")
            expect(draft).to_be_visible()
            if first:
                with page.expect_file_chooser() as chooser:
                    click(page, "导入 MP4" if bili else "导入视频")
                chooser.value.set_files(root / "video.mp4")
                expect(draft.locator("video")).to_be_visible()
                draft.get_by_label("标题").fill("本人合成作品")
                draft.get_by_label("简介").fill("本机草稿")
                click(draft, "保存草稿")
            queue = page.locator(".cw-queue")
            expect(queue).to_contain_text("本人合成作品")
            for label in ("审核发布参数", "审核作品", "确认并发布", "继续发布"):
                expect(page.get_by_role("button", name=label, exact=True)).to_have_count(0)
            if not first:
                if not bili:
                    click(queue, "编辑草稿")
                    expect(draft.get_by_label("标题")).to_have_value("本人合成作品")
                expect(queue.get_by_role("button", name="取消", exact=True)).to_be_visible()
    assert not errors, errors
    print("PASS", app, "login, local import, draft, restart, no submission controls", flush=True)


if __name__ == "__main__":
    with sync_playwright() as pw:
        browser = pw.chromium.launch(channel="msedge", headless=True, args=["--disable-gpu"])
        try:
            for name in ("bilibili", "douyin"):
                with tempfile.TemporaryDirectory(prefix="work-management-") as folder:
                    check(browser, Path(folder), name)
        finally:
            browser.close()
