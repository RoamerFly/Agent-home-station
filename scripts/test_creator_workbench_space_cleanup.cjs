/* Opt-in browser regression. All moderation actions use synthetic data. */
"use strict";

const assert = require("node:assert/strict");
const path = require("node:path");
const { chromium } = require(process.env.PLAYWRIGHT_MODULE || "playwright");

const installed = process.env.CREATOR_WORKBENCH_TEST_URL;
const location = new URL(installed || "http://127.0.0.1:8082");
assert.ok(["127.0.0.1", "localhost", "[::1]"].includes(location.hostname));
const base = location.origin;
const app = "/api/local/apps/bilibili";
const assets = path.join(__dirname, "../internal/stationui/static");
const work = "BV1234567890";
const rows = [
  { rpid_str: "100", mid: "900", rcount: 1, member: { uname: "反向拉黑者" }, content: { message: "合成主评论" } },
  { rpid_str: "101", mid: "901", member: { uname: "指定作者" }, content: { message: "合成 UID 目标" } }
];

(async () => {
  const browser = await chromium.launch({ headless: true, channel: process.env.PLAYWRIGHT_CHANNEL || "msedge" });
  try {
    const page = await browser.newPage({ viewport: { width: 1050, height: 760 } });
    const written = [];
    const blocked = [];
    let enabled = false;
    let history = [];
    let checks = 0;
    let rootReads = 0;
    let threadReads = 0;
    let pauseRelations = false;
    let pauseThread = false;
    let pauseBlock = true;
    let catalogError = true;
    let allowCatalog = () => {};
    const catalogReleased = new Promise((resolve) => { allowCatalog = resolve; });
    await page.addInitScript(() => {
      window.confirm = () => false; // Windows WebView2 suppresses native script dialogs.
    });
    const confirmation = page.getByRole("dialog", { name: "确认空间清理" });
    const approve = (name) => confirmation.getByRole("button", { name, exact: true }).click();
    const cancel = () => confirmation.getByRole("button", { name: "取消", exact: true }).click();
    await page.route("**/*", async (route) => {
      const request = route.request();
      const url = new URL(request.url());
      if (url.origin !== base) return route.abort();
      if (url.pathname === "/workbench/bilibili") {
        return installed ? route.continue() : route.fulfill({ path: path.join(assets, "creator-workbench.html"), contentType: "text/html" });
      }
      const asset = /^\/assets\/((?:creator-workbench|publication-review)[\w-]*\.(?:css|js))$/.exec(url.pathname);
      if (asset) {
        return installed ? route.continue() : route.fulfill({
          path: path.join(assets, asset[1]), contentType: asset[1].endsWith(".css") ? "text/css" : "text/javascript"
        });
      }
      if (url.pathname === "/api/session") return route.fulfill({ json: { csrf: "fixture" } });
      if (url.pathname === app + "/creator-rounds") {
        if (request.method() === "POST") {
          const body = request.postDataJSON();
          assert.equal(body.action, "cleanup-settings");
          assert.equal(body.account_mid, "42");
          enabled = body.cleanup;
          return route.fulfill({ json: { enabled } });
        }
        if (url.searchParams.get("view") === "cleanup") {
          return route.fulfill({ json: { account_mid: "42", enabled, records: history } });
        }
        if (url.searchParams.get("view") === "settings") {
          return route.fulfill({ json: { likes: true, replies: false, cleanup: enabled, revision: 1 } });
        }
      }
      if (url.pathname === app + "/workbench" && request.method() === "POST") {
        const body = request.postDataJSON();
        switch (body.action) {
          case "status": return route.fulfill({ json: { logged_in: true, mid: "42" } });
          case "works":
            if (catalogError) {
              await catalogReleased;
              catalogError = false;
              return route.fulfill({ status: 502, json: { error: "合成作品读取异常" } });
            }
            return route.fulfill({ json: { items: [{ id: work, title: "合成公开作品" }] } });
          case "comments":
            rootReads++;
            return route.fulfill({ json: { replies: rows, page: { count: 2 } } });
          case "thread":
            threadReads++;
            if (pauseThread) {
              pauseThread = false;
              return route.fulfill({ json: { thread_warning: "合成限流" } });
            }
            return route.fulfill({ json: { replies: [
              { rpid_str: "102", mid: "900", member: { uname: "反向拉黑者" }, content: { message: "合成楼中楼" } }
            ], page: { count: 1 } } });
          case "cleanup-check":
            checks++;
            if (pauseRelations) {
              pauseRelations = false;
              return route.fulfill({ json: { relations: { "900": "blocked" }, warning: "合成关系限流" } });
            }
            if (body.cleanup_authors.length === 1) assert.deepEqual(body.cleanup_authors, ["901"]);
            return route.fulfill({ json: { relations: { "900": "blocked", "901": "unmarked" } } });
          case "cleanup-block":
            assert.equal(written.length, 2);
            assert.equal(body.cleanup_author, "900");
            assert.equal(body.request_id, written[1].request_id);
            if (pauseBlock) {
              pauseBlock = false;
              return route.fulfill({ status: 400, json: { error: "合成拉黑限流" } });
            }
            blocked.push(body);
            return route.fulfill({ json: { state: "accepted" } });
          case "delete":
            written.push(body);
            history = [{ uid: "901", name: "指定作者", sent_at: 1796306400, deleted_at: 1796392800000 }];
            return route.fulfill({ json: { state: "accepted" } });
        }
      }
      if (request.method() !== "GET" || !url.pathname.startsWith("/api/")) return route.abort();
      if (url.pathname.startsWith(app + "/workbench/recognition/")) return route.fulfill({ json: { understanding: "合成解读" } });
      if (url.pathname.startsWith(app + "/workbench/media/")) return route.abort();
      return route.fulfill({ json: {} });
    });
    await page.goto(base + "/workbench/bilibili");
    await page.getByRole("button", { name: "作品与发布", exact: true }).click();
    await page.getByRole("button", { name: "空间清理", exact: true }).click();
    const dialog = page.getByRole("dialog", { name: "空间清理" });
    await dialog.getByText("正在读取公开作品…", { exact: true }).waitFor();
    allowCatalog();
    await dialog.getByText(/公开作品加载失败.*合成作品读取异常/).waitFor();
    await dialog.getByRole("button", { name: "重试读取作品", exact: true }).click();
    await dialog.getByRole("option", { name: "合成公开作品" }).waitFor({ state: "attached" });
    await dialog.getByRole("checkbox", { name: "自动清理拉黑我的用户" }).click();
    await approve("开启自动清理");
    await dialog.getByText("自动清理已开启。", { exact: true }).waitFor();
    assert.equal(enabled, true);
    await dialog.getByRole("button", { name: "开始检索" }).click();
    await dialog.getByText("合成楼中楼", { exact: true }).waitFor();
    const candidates = dialog.getByRole("checkbox", { name: "选择 反向拉黑者 的评论" });
    assert.equal(await candidates.count(), 2);
    assert.equal(await candidates.first().isChecked(), false);
    assert.equal(await candidates.last().isChecked(), true);
    assert.equal(checks, 1);
    assert.equal(written.length, 0);
    const blockOption = dialog.getByRole("checkbox", { name: "一键清理后拉黑已删除评论的作者" });
    assert.equal(await blockOption.isChecked(), false);
    await dialog.getByRole("textbox", { name: "要清理的评论作者 UID" }).fill("901");
    assert.equal(await blockOption.isDisabled(), true);
    await dialog.getByRole("button", { name: "开始检索" }).click();
    await dialog.getByText("合成 UID 目标", { exact: true }).waitFor();
    await dialog.getByRole("button", { name: "删除所选评论（1）" }).click();
    assert.equal(written.length, 0);
    await approve("确认删除");
    await dialog.getByText("本批处理完成，可查看每条结果。", { exact: false }).waitFor();
    await dialog.getByText("删除记录", { exact: true }).click();
    await dialog.getByText(/指定作者 · UID 901 · 评论 .* · 删除/).waitFor();
    assert.equal(checks, 1);
    assert.equal(written.length, 1);
    assert.equal(written[0].target, "101");
    assert.equal(written[0].cleanup_author, "901");
    assert.equal(written[0].cleanup_by_uid, true);
    await dialog.getByRole("textbox", { name: "要清理的评论作者 UID" }).clear();
    const readCountBeforeConfirm = rootReads;
    await dialog.getByRole("button", { name: "一键清理", exact: true }).click();
    await confirmation.getByText(/检索 1 部公开作品/).waitFor();
    await cancel();
    await confirmation.waitFor({ state: "hidden" });
    assert.equal(written.length, 1);
    assert.equal(rootReads, readCountBeforeConfirm);
    await blockOption.check();
    pauseThread = true;
    await dialog.getByRole("button", { name: "一键清理", exact: true }).click();
    await confirmation.getByText(/将回拉黑已成功删除评论/).waitFor();
    await approve("确认并开始");
    await dialog.getByText(/合成限流.*检索进度已保留/).waitFor();
    assert.equal(written.length, 1);
    await dialog.getByRole("button", { name: "继续一键清理" }).click();
    await dialog.getByText(/合成拉黑限流.*待回拉黑作者已保留/).waitFor();
    assert.equal(written.length, 2);
    assert.equal(blocked.length, 0);
    await dialog.getByRole("button", { name: "继续一键清理", exact: true }).click();
    await dialog.getByText(/已检索 1 \/ 1 部作品.*匹配 2 条，已删除 1 条。.*一键清理完成/).waitFor();
    await dialog.getByText("B 站已受理拉黑", { exact: true }).waitFor();
    assert.equal(blocked.length, 1);
    assert.equal(written.length, 2);
    assert.equal(written[1].target, "102");
    assert.equal(written[1].cleanup_author, "900");
    assert.equal(written[1].cleanup_thread, false);
    assert.equal(written[1].cleanup_by_uid, false);
    pauseRelations = true;
    await dialog.getByRole("button", { name: "开始检索" }).click();
    await dialog.getByText(/合成关系限流.*检索进度已保留/).waitFor();
    const commentRequests = [rootReads, threadReads];
    await dialog.getByRole("button", { name: "继续检索", exact: true }).click();
    await dialog.getByText("合成楼中楼", { exact: true }).waitFor();
    assert.deepEqual([rootReads, threadReads], commentRequests);
    assert.equal(written.length, 2);
    await dialog.getByRole("button", { name: "关闭", exact: true }).click();
    await page.getByRole("button", { name: "角色及设置", exact: true }).click();
    const cleanupSwitch = page.getByRole("switch", { name: "评论自动清理" });
    await page.locator("label.cw-switch").filter({ has: cleanupSwitch }).waitFor();
    assert.equal(await cleanupSwitch.isChecked(), true);
    await cleanupSwitch.click();
    await page.getByRole("status").getByText("自动清理已关闭", { exact: true }).waitFor();
    assert.equal(enabled, false);
    await cleanupSwitch.click();
    await cancel();
    await confirmation.waitFor({ state: "hidden" });
    assert.equal(await cleanupSwitch.isChecked(), false);
    assert.equal(enabled, false);
    assert.equal(await page.getByRole("switch", { name: "评论自动点赞" }).isChecked(), true);
    assert.equal(await page.getByRole("switch", { name: "评论自动回复" }).isChecked(), false);
    await page.getByRole("button", { name: "作品与发布", exact: true }).click();
    await page.getByRole("button", { name: "空间清理", exact: true }).click();
    const dialogSwitch = dialog.getByRole("checkbox", { name: "自动清理拉黑我的用户" });
    await dialogSwitch.and(page.locator(":enabled")).waitFor();
    assert.equal(await dialogSwitch.isChecked(), false);
    await dialog.getByRole("button", { name: "关闭", exact: true }).click();
    await page.getByRole("button", { name: "角色及设置", exact: true }).click();
    await cleanupSwitch.click();
    await approve("开启自动清理");
    await page.getByRole("status").getByText("自动清理已开启", { exact: true }).waitFor();
    assert.equal(enabled, true);
    console.log("Space cleanup supports confirmed one-click execution, resumption, thread protection, and shared automation settings.");
  } finally {
    await browser.close();
  }
})().catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
