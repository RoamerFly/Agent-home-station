"""Play synthetic creator media in the original desktop with isolated storage."""
import argparse
from pathlib import Path
import subprocess
import tempfile
from urllib.parse import urljoin

from playwright.sync_api import expect, sync_playwright
from test_douyin_desktop import build, click, launch


def clips(root):
    common = ["ffmpeg", "-nostdin", "-loglevel", "error", "-f", "lavfi", "-i"]
    for key, size in [("video", "640x360"), ("motion", "360x480")]:
        subprocess.run([*common, "testsrc2=size=" + size + ":rate=20:duration=8", "-threads", "2",
                        "-c:v", "libx264", "-g", "20", "-movflags", "+faststart", root / f"fixture-{key}.mp4"],
                       check=True, timeout=30)
    subprocess.run([*common, "testsrc2=size=480x320:rate=1", "-frames:v", "1",
                    root / "fixture-cover.png"], check=True, timeout=30)


def play(page, width):
    player = page.locator(".cw-player")
    video = player.locator("video")
    click(player, "播放预览")
    page.wait_for_function("w=>{const v=document.querySelector('.cw-player video');return v&&v.videoWidth===w&&v.currentTime>0.1}", arg=width)
    click(player, "暂停")
    player.get_by_label("播放进度").evaluate("s=>{s.value=4;s.dispatchEvent(new Event('input'))}")
    page.wait_for_function("()=>{const v=document.querySelector('.cw-player video');return v.currentTime>=3.9&&!v.seeking&&v.readyState>=2}")
    assert video.evaluate("v=>v.paused && v.duration>=7.9")
    return video.get_attribute("src")


def image_loaded(page, selector):
    page.wait_for_function("s=>document.querySelector(s)?.naturalWidth===480", arg=selector)


def get(page, url, dest, code):
    headers = {"Sec-Fetch-Site": "same-origin", "Sec-Fetch-Dest": dest, "Range": "bytes=4-11"}
    r = page.request.get(urljoin(page.url, url), headers=headers)
    assert r.status == code, (r.status, code)
    if code == 206:
        assert len(r.body()) == 8 and r.headers["content-range"].startswith("bytes 4-11/")
        if dest == "video":
            assert r.body()[:4] == b"ftyp"


def exercise(browser, root, exe, original, output):
    clips(root)
    folder = root / "AgentHome/Workbenches/douyin/Library"
    with launch(browser, exe, root) as page:
        click(page, "角色及设置")
        click(page, "管理账号与授权")
        click(page, "打开抖音登录")
        click(page, "确认登录并读取公开作品")
        expect(page.get_by_label("读取作品评论")).not_to_be_checked()
        click(page, "作品与发布")
        click(page, "继续同步作品")
        expect(page.locator(".cw-work-row")).to_have_count(2)
        image_loaded(page, ".cw-work-row img")
        cover = page.locator(".cw-work-row img").first.get_attribute("src")
        before = (folder / "browser.log").read_bytes()
        movie = play(page, 640)
        assert (folder / "browser.log").read_bytes() != before
        get(page, movie, "video", 206)
        get(page, movie, "image", 403)
        get(page, cover, "image", 206)
        if output:
            output.mkdir(exist_ok=True, parents=True)
            page.screenshot(path=output / "video.png")
        page.locator(".cw-work-row").filter(has_text="山间图文").click()
        before = (folder / "browser.log").read_bytes()
        with page.expect_response("**/gallery") as request:
            click(page, "加载图文")
        assert request.value.ok and "synthetic-private" not in request.value.text()
        assert (folder / "browser.log").read_bytes() != before
        image_loaded(page, ".cw-gallery-frame img")
        still = page.locator(".cw-gallery-frame img").get_attribute("src")
        expect(page.locator(".cw-gallery-position")).to_have_text("1 / 2")
        click(page, "下一张")
        expect(page.locator(".cw-gallery-position")).to_have_text("2 / 2")
        motion = play(page, 360)
        get(page, motion, "video", 206)
        if output:
            page.screenshot(path=output / "motion.png")
        click(page, "上一张")
        image_loaded(page, ".cw-gallery-frame img")
        assert "synthetic-private" not in page.content()
        click(page, "账号与授权")
        page.get_by_label("读取作品评论").check()
        expect(page.get_by_label("读取作品评论")).to_be_enabled()
        for path, kind in [(cover, "image"), (still, "image"), (movie, "video"), (motion, "video")]:
            get(page, path, kind, 403)
        click(page, "作品与发布")
        image_loaded(page, ".cw-work-row img")
        recent = page.locator(".cw-work-row img").first.get_attribute("src")
        (folder / "scenario").write_text("second", "utf8")
        click(page, "账号与授权")
        click(page, "切换账号")
        click(page, "确认登录并读取公开作品")
        expect(page.get_by_label("读取作品评论")).to_be_enabled()
        click(page, "作品与发布")
        expect(page.locator(".cw-work-list")).to_contain_text("合成乙")
        get(page, recent, "image", 403)
        image_loaded(page, ".cw-work-row img")
        before = (folder / "browser.log").read_bytes()
    for f in folder.glob("*.bin"):
        assert b"synthetic-private" not in f.read_bytes() and b"PNG" + bytes([13, 10, 26, 10]) not in f.read_bytes()
    with launch(browser, original or exe, root) as page:
        click(page, "作品与发布")
        image_loaded(page, ".cw-work-row img")
        expect(page.locator(".cw-work-list")).to_contain_text("合成乙")
        expect(page.locator(".cw-player video")).to_have_js_property("readyState", 0)
        assert (folder / "browser.log").read_bytes() == before


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--exe", type=Path)
    parser.add_argument("--output", type=Path)
    args = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="ahs-dy-media-") as base, sync_playwright() as pw:
        root = Path(base)
        fixture = build(root)
        browser = pw.chromium.launch(channel="msedge", headless=True)
        try:
            exercise(browser, root, fixture, args.exe.resolve(strict=True) if args.exe else None, args.output)
        finally:
            browser.close()
    print("PASS: Edge cover, playback, seek, gallery, motion, permissions, account switch and offline restart")
