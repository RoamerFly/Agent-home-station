"""Run the shared account and comment pages against a test-only Go transport."""
from contextlib import contextmanager
import json
import os
from pathlib import Path
import subprocess
import tempfile

from playwright.sync_api import expect, sync_playwright

from test_windows_component_tasks import SOURCE


def fixture_build(root):
    # Keep the production EXE free of fixture options. Overlay only the
    # transport. Never contact an external service from this test binary.
    package = SOURCE / "internal/workbench/bilidesktop"
    source = package / "library_windows.go"
    library = source.read_text("utf8")
    marker = "client: &http.Client{"
    assert library.count(marker) == 1
    transport = """Transport:fixtureTransport{
        Record:func(path string){
            f,e:=os.OpenFile("reads.log",os.O_CREATE|os.O_APPEND|os.O_WRONLY,0600)
            if e!=nil{panic(e)}
            defer f.Close()
            _,_=f.WriteString(path+"\\n")
        },
        Fail:func()bool{_,e:=os.Stat("interrupt");return e==nil},
    },"""
    mock = root / "mock.go"
    mock.write_text(library.replace(marker, marker + transport), "utf8")
    overlay = root / "overlay.json"
    overlay.write_text(json.dumps({"Replace": {
        str(source): str(mock),
        str(package / "synthetic_windows.go"): str(package / "fixture_windows_test.go")
    }}), "utf8")
    exe = root / "isolated.exe"
    subprocess.run(["go", "build", "-overlay", overlay, "-tags", "workbench_bilibili",
                    "-ldflags", "-X main.applicationID=bilibili", "-o", exe, "./cmd/application-workbench"], cwd=SOURCE, check=True, timeout=180)
    return exe


@contextmanager
def launch(browser, exe, root):
    env = dict(SystemRoot=os.environ["SystemRoot"], PATH="", TEMP=str(root), USERPROFILE=str(root), LOCALAPPDATA=str(root))
    with subprocess.Popen([exe, "--desktop-stdio"], cwd=root, env=env, stdin=subprocess.PIPE,
                          stdout=subprocess.PIPE, creationflags=subprocess.CREATE_NO_WINDOW) as proc:
        page = browser.new_page(viewport={"width": 1340, "height": 900})
        page.set_default_timeout(6000)
        errors = []
        page.on("pageerror", lambda error: errors.append(str(error)))
        try:
            url = proc.stdout.readline().decode().strip()
            page.on("request", lambda req: errors.append("external request") if not req.url.startswith(url.split("#")[0]) else None)
            page.goto(url)
            expect(page.locator(".cw-nav")).to_have_count(4)
            yield page
            assert not errors, errors
        finally:
            page.close()
            if proc.poll() is None:
                proc.stdin.close()
            assert proc.wait(timeout=10) == 0


def click(page, label):
    page.get_by_role("button", name=label, exact=True).click()


def account(page):
    click(page, "角色及设置")
    click(page, "管理账号与授权")
    expect(page.locator(".cw-account-page")).to_be_visible()


def connect(page, value, mid):
    page.get_by_text("导入 Cookie", exact=True).click()
    page.locator(".cw-account-page input[type=password]").fill("SESSDATA=fixture-" + value + "; bili_jct=fixture-csrf")
    click(page, "校验并连接")
    expect(page.locator(".cw-account-page")).to_contain_text("合成作者" + mid)


def read_comments(page, mid, sync=False):
    click(page, "作品与发布")
    if sync:
        click(page, "刷新作品")
    expect(page.locator(".cw-work-row")).to_contain_text("本机作品" + mid)
    if sync:
        click(page, "刷新评论")
    expect(page.locator(".cw-comment")).to_contain_text("主评论" + mid)
    page.locator(".cw-thread-actions button").click()
    expect(page.locator(".cw-public-replies")).to_contain_text("楼中楼" + mid)
    page.locator(".cw-public-replies").get_by_role("button", name="回复", exact=True).click()
    expect(page.locator("#draft")).to_be_enabled()


def exercise(browser, root, exe):
    log = root / "reads.log"
    with launch(browser, exe, root) as page:
        account(page)
        assert not log.exists()
        click(page, "扫码登录")
        expect(page.locator(".cw-login-qr")).to_be_visible()
        page.wait_for_function("document.querySelector('.cw-login-qr')?.naturalWidth>0")
        expect(page.locator(".cw-account-page")).to_contain_text("合成作者101", timeout=10000)
        click(page, "刷新账号状态")
        expect(page.locator(".cw-account-page")).to_contain_text("账号已验证")
        click(page, "返回设置")
        expect(page.locator(".cw-account-page")).not_to_be_visible()
        read_comments(page, "101", True)
        page.locator("#draft").fill("作者甲的手写草稿")
        click(page, "保存草稿")
        expect(page.locator("#draftStatus")).to_contain_text("已保存到本机")
        (root / "interrupt").touch()
        click(page, "刷新评论")
        expect(page.locator(".cw-public-comments")).to_contain_text("12006")
        expect(page.locator(".cw-public-replies")).to_contain_text("楼中楼101")
        click(page, "刷新作品")
        expect(page.locator(".cw-public-works")).to_contain_text("已保留上次同步的数据")
        (root / "interrupt").unlink()
    before = log.read_bytes()
    with launch(browser, exe, root) as page:
        read_comments(page, "101")
        expect(page.locator("#draft")).to_have_value("作者甲的手写草稿")
        account(page)
        assert log.read_bytes() == before
        connect(page, "second", "202")
        expect(page.locator("body")).not_to_contain_text("本机作品101")
        read_comments(page, "202", True)
        expect(page.locator("#draft")).to_have_value("")
        account(page)
        click(page, "断开账号")
        expect(page.locator(".cw-account-page")).to_contain_text("已断开账号")
        click(page, "作品与发布")
        expect(page.locator(".cw-work-row")).to_have_count(0)
        account(page)
        connect(page, "first", "101")
        read_comments(page, "101")
        expect(page.locator("#draft")).to_have_value("作者甲的手写草稿")
    print("Standalone accounts OK: synthetic QR, works, thread, failed refresh, local restart, switch and disconnect")


if __name__ == "__main__":
    with tempfile.TemporaryDirectory(prefix="ahs-library-") as base:
        root = Path(base)
        exe = fixture_build(root)
        with sync_playwright() as pw:
            browser = pw.chromium.launch(channel="msedge", headless=True)
            try:
                exercise(browser, root, exe)
            finally:
                browser.close()
