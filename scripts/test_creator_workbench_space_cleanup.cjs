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
    let enabled = false;
    let history = [];
    let checks = 0;
    let decline = false;
    let pauseThread = false;
    let cleanupConfirmations = 0;
    page.on("dialog", (confirmation) => {
      if (confirmation.message().startsWith("一键清理将检索")) cleanupConfirmations++;
      return decline ? confirmation.dismiss() : confirmation.accept();
    });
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
          enabled = body.cleanup;
          return route.fulfill({ json: { enabled } });
        }
        if (url.searchParams.get("view") === "cleanup") {
          return route.fulfill({ json: { account_mid: "42", enabled, records: history } });
        }
      }
      if (url.pathname === app + "/workbench" && request.method() === "POST") {
        const body = request.postDataJSON();
        switch (body.action) {
          case "status": return route.fulfill({ json: { logged_in: true, mid: "42" } });
          case "works": return route.fulfill({ json: { items: [{ id: work, title: "合成公开作品" }] } });
          case "comments": return route.fulfill({ json: { replies: rows, page: { count: 2 } } });
          case "thread":
            if (pauseThread) {
              pauseThread = false;
              return route.fulfill({ json: { thread_warning: "合成限流" } });
            }
            return route.fulfill({ json: { replies: [
              { rpid_str: "102", mid: "900", member: { uname: "反向拉黑者" }, content: { message: "合成楼中楼" } }
            ], page: { count: 1 } } });
          case "cleanup-check":
            checks++;
            return route.fulfill({ json: { relations: { "900": "blocked", "901": "unmarked" } } });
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
    await dialog.getByRole("checkbox", { name: "自动清理拉黑我的用户" }).click();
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
    await dialog.getByRole("textbox", { name: "要清理的评论作者 UID" }).fill("901");
    await dialog.getByRole("button", { name: "开始检索" }).click();
    await dialog.getByText("合成 UID 目标", { exact: true }).waitFor();
    await dialog.getByRole("button", { name: "删除所选评论（1）" }).click();
    await dialog.getByText("本批处理完成，可查看每条结果。", { exact: false }).waitFor();
    await dialog.getByText("删除记录", { exact: true }).click();
    await dialog.getByText(/指定作者 · UID 901 · 评论 .* · 删除/).waitFor();
    assert.equal(checks, 1);
    assert.equal(written.length, 1);
    assert.equal(written[0].target, "101");
    assert.equal(written[0].cleanup_author, "901");
    assert.equal(written[0].cleanup_by_uid, true);
    await dialog.getByRole("textbox", { name: "要清理的评论作者 UID" }).clear();
    decline = true;
    await dialog.getByRole("button", { name: "一键清理", exact: true }).click();
    assert.equal(cleanupConfirmations, 1);
    assert.equal(written.length, 1);
    decline = false;
    pauseThread = true;
    await dialog.getByRole("button", { name: "一键清理", exact: true }).click();
    await dialog.getByText(/合成限流.*检索进度已保留/).waitFor();
    assert.equal(written.length, 1);
    await dialog.getByRole("button", { name: "继续一键清理" }).click();
    await dialog.getByText(/已检索 1 \/ 1 部作品.*匹配 2 条，已删除 1 条。.*一键清理完成/).waitFor();
    assert.equal(cleanupConfirmations, 2);
    assert.equal(written.length, 2);
    assert.equal(written[1].target, "102");
    assert.equal(written[1].cleanup_author, "900");
    assert.equal(written[1].cleanup_thread, false);
    assert.equal(written[1].cleanup_by_uid, false);
    console.log("Space cleanup supports confirmed one-click execution, suspension and resumption, and protects whole threads.");
  } finally {
    await browser.close();
  }
})().catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
