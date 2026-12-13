"""Exercise the shared creator UI with a synthetic browser, then unmodified Douyin.exe offline."""
import argparse
import json
from pathlib import Path
import subprocess
import tempfile

from playwright.sync_api import expect, sync_playwright
from test_bilibili_library import click, launch
from test_windows_component_tasks import SOURCE


def build(root):
    pkg = SOURCE / "internal/workbench/douyindesktop"
    src = pkg / "library_windows.go"
    code = src.read_text("utf8")
    assert code.count("web: nativeBrowser()") == 1
    mock = root / "library.go"
    assert code.count("publication: nativePublicationBrowser()") == 1
    code = code.replace("publication: nativePublicationBrowser()", "publication: fixturePublicationBrowser()")
    mock.write_text(code.replace("web: nativeBrowser()", "web: fixtureBrowser()"), "utf8")
    overlay = root / "overlay.json"
    overlay.write_text(json.dumps({"Replace": {
        str(pkg / "publication_fixture_windows.go"): str(pkg / "publication_fixture_windows_test.go"),
        str(src): str(mock), str(pkg / "fixture_windows.go"): str(pkg / "fixture_windows_test.go")
    }}), "utf8")
    exe = root / "synthetic.exe"
    subprocess.run(["go", "build", "-overlay", overlay, "-tags", "workbench_douyin",
                    "-ldflags", "-X main.applicationID=douyin", "-o", exe, "./cmd/application-workbench"],
                   cwd=SOURCE, check=True, timeout=180)
    return exe


def exercise(browser, root, exe, original, output):
    folder = root / "AgentHome/Workbenches/douyin/Library"
    log, mode = folder / "browser.log", folder / "scenario"
    with launch(browser, exe, root) as page:
        expect(page.locator(".cw-platform")).to_have_text("抖音")
        click(page, "角色及设置")
        click(page, "管理账号与授权")
        click(page, "打开抖音登录")
        click(page, "确认登录并读取公开作品")
        grant = page.get_by_label("读取作品评论")
        grant.check()
        expect(grant).to_be_enabled()
        expect(grant).to_be_checked()
        click(page, "作品与发布")
        expect(page.locator(".cw-work-row")).to_have_count(1)
        expect(page.locator(".cw-work-list")).not_to_contain_text("不可见")
        click(page, "继续同步作品")
        expect(page.locator(".cw-work-row")).to_have_count(2)
        click(page, "刷新评论")
        expect(page.locator(".cw-public-comments")).to_contain_text("这里是哪里")
        click(page, "查看回复")
        click(page, "刷新回复")
        expect(page.locator(".cw-public-replies")).to_contain_text("这是楼中楼内容")
        click(page, "加载更多")
        click(page, "同步更多")
        expect(page.locator(".cw-public-comments")).to_contain_text("第二页主评论")
        mode.write_text("offline", "utf8")
        click(page, "刷新评论")
        expect(page.locator(".cw-public-comments")).to_contain_text("本机记录已保留")
        expect(page.locator(".cw-public-comments")).to_contain_text("第二页主评论")
        mode.write_text("verify", "utf8")
        click(page, "刷新评论")
        expect(page.get_by_role("button", name="处理抖音登录或验证")).to_be_visible()
        expect(page.locator(".cw-public-comments")).to_contain_text("第二页主评论")
        mode.write_text("", "utf8")
        click(page, "处理抖音登录或验证")
        click(page, "打开网页验证")
        click(page, "验证完成")
        expect(page.get_by_label("读取作品评论")).to_be_checked()
        click(page, "作品与发布")
        page.locator(".cw-work-row").filter(has_text="山间图文").click()
        click(page, "刷新评论")
        expect(page.locator(".cw-public-comments")).to_contain_text("图文评论")
        before = log.read_bytes()
    with launch(browser, original or exe, root) as page:
        click(page, "作品与发布")
        expect(page.locator(".cw-work-row")).to_have_count(2)
        click(page, "查看回复")
        expect(page.locator(".cw-public-replies")).to_contain_text("这是楼中楼内容")
        click(page, "加载更多")
        expect(page.locator(".cw-public-comments")).to_contain_text("第二页主评论")
        if output:
            output.mkdir(exist_ok=True, parents=True)
            page.screenshot(path=output / "works.png")
        assert log.read_bytes() == before
        click(page, "账号与授权")
        if output:
            expect(page.get_by_label("读取作品评论")).to_be_checked()
            page.screenshot(path=output / "account.png")
        page.get_by_label("读取作品评论").uncheck()
        expect(page.get_by_label("读取作品评论")).to_be_enabled()
        click(page, "作品与发布")
        expect(page.locator(".cw-public-comments")).to_contain_text("开启评论读取")
        assert log.read_bytes() == before
    with launch(browser, exe, root) as page:
        mode.write_text("second", "utf8")
        click(page, "角色及设置")
        click(page, "管理账号与授权")
        click(page, "切换账号")
        click(page, "确认登录并读取公开作品")
        expect(page.get_by_label("读取作品评论")).not_to_be_checked()
        page.get_by_label("读取作品评论").check()
        expect(page.get_by_label("读取作品评论")).to_be_enabled()
        click(page, "作品与发布")
        expect(page.locator(".cw-work-list")).to_contain_text("合成乙")
        expect(page.locator(".cw-public-comments")).to_contain_text("本机尚未同步")
        expect(page.locator("body")).not_to_contain_text("合成甲")
        assert len(set(log.read_text("utf8").splitlines())) == 2
        click(page, "账号与授权")
        click(page, "断开账号")
        expect(page.get_by_role("button", name="打开抖音登录")).to_be_visible()
        click(page, "作品与发布")
        expect(page.locator(".cw-work-row")).to_have_count(0)
    assert not (root / "AgentHome/Workbenches/bilibili").exists()
    print("PASS: Douyin desktop, login, grants, pagination, threads, offline, verification, restart, account isolation")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--exe", type=Path)
    parser.add_argument("--output", type=Path)
    args = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="ahs-douyin-") as base, sync_playwright() as pw:
        folder = Path(base)
        binary = build(folder)
        edge = pw.chromium.launch(channel="msedge", headless=True)
        try:
            exercise(edge, folder, binary, args.exe.resolve(strict=True) if args.exe else None, args.output)
        finally:
            edge.close()
