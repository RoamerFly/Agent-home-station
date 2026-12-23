/* Opt-in browser regression. Workbench requests are backed by synthetic data. */
"use strict";

const assert = require("node:assert/strict");
const path = require("node:path");
const { chromium } = require(process.env.PLAYWRIGHT_MODULE || "playwright");

const installed = process.env.CREATOR_WORKBENCH_TEST_URL;
const target = new URL(installed || "http://127.0.0.1:8082");
assert.ok(["127.0.0.1", "localhost", "[::1]"].includes(target.hostname));
const base = target.origin;
const assets = path.join(__dirname, "../internal/stationui/static");
const app = "/api/local/apps/bilibili";
const work = "BV1234567890";
const main = { rpid_str: "100", rcount: 1, member: { uname: "测试观众" }, content: { message: "合成主评论" } };
const reply = {
  rpid_str: "9007199254740993", root_str: "100", parent_str: "100",
  member: { uname: "测试号主" }, content: { message: "合成已发送回复" }
};
const receiptLabel = "发送已受理 · 等待平台列表同步";

(async () => {
  const browser = await chromium.launch({ headless: true, channel: process.env.PLAYWRIGHT_CHANNEL || "msedge" });
  try {
    const page = await browser.newPage({ viewport: { width: 1280, height: 850 } });
    let thread = "lagging";
    let sent = 0;
    await page.route("**/*", async (route) => {
      const request = route.request();
      const url = new URL(request.url());
      if (url.origin !== base) return route.abort();
      const pathname = url.pathname;
      if (pathname === "/workbench/bilibili") {
        return installed ? route.continue() : route.fulfill({ path: path.join(assets, "creator-workbench.html"), contentType: "text/html" });
      }
      const asset = /^\/assets\/((?:creator-workbench|publication-review)[\w-]*\.(?:css|js))$/.exec(pathname);
      if (asset) {
        if (installed) return route.continue();
        return route.fulfill({ path: path.join(assets, asset[1]), contentType: asset[1].endsWith(".css") ? "text/css" : "text/javascript" });
      }
      if (pathname === "/api/session") return route.fulfill({ json: { csrf: "local-fixture" } });
      if (pathname === app + "/workbench" && request.method() === "POST") {
        const body = request.postDataJSON();
        switch (body.action) {
          case "status": return route.fulfill({ json: { logged_in: true, mid: "42", name: "测试号主" } });
          case "works": return route.fulfill({ json: { items: [{ id: work, title: "合成公开视频", description: "null" }] } });
          case "comments": return route.fulfill({ json: { replies: [main], page: { count: 1 } } });
          case "thread":
            assert.equal(body.root, "100");
            if (thread === "paused") {
              return route.fulfill({ json: { local_replies: [reply], thread_warning: "B 站接口 HTTP 412，评论请求暂缓。" } });
            }
            return route.fulfill({ json: { root: main, replies: thread === "synced" ? [reply] : null, page: { count: 1 } } });
          case "reply":
            assert.equal(body.root, "100");
            assert.equal(body.target, "100");
            assert.equal(body.message, reply.content.message);
            sent++;
            return route.fulfill({ json: { state: "accepted", result: { reply }, round_warning: "null" } });
        }
      }
      if (request.method() !== "GET" || !pathname.startsWith("/api/")) return route.abort();
      if (pathname.startsWith(app + "/workbench/recognition/")) return route.fulfill({ json: { understanding: "合成解读" } });
      if (pathname.startsWith(app + "/workbench/media/")) return route.abort();
      return route.fulfill({ json: {} });
    });

    async function showComments() {
      await page.goto(base + "/workbench/bilibili");
      await page.getByRole("button", { name: "作品管理", exact: true }).click();
    assert.equal(await page.getByRole("button", { name: "发布审核" }).count(), 0);
    assert.equal(await page.getByRole("button", { name: "审核发布参数" }).count(), 0);
      const list = page.locator(".cw-public-comment-list");
      await page.getByText(main.content.message, { exact: true }).waitFor();
      return list;
    }
    const list = await showComments();
    await list.getByRole("button", { name: "回复", exact: true }).click();
    await list.getByRole("textbox", { name: "回复 @测试观众" }).fill(reply.content.message);
    await list.getByRole("button", { name: "发送", exact: true }).click();
    await page.getByText("正在读取回复…", { exact: true }).waitFor({ state: "hidden" });
    await list.getByText(receiptLabel, { exact: true }).waitFor();
    assert.equal(await list.getByText(reply.content.message, { exact: true }).count(), 1);
    assert.equal(await page.getByText("null", { exact: true }).count(), 0);

    thread = "synced";
    await list.getByRole("button", { name: "刷新回复" }).click();
    await list.getByText(receiptLabel, { exact: true }).waitFor({ state: "hidden" });
    assert.equal(await list.getByText(reply.content.message, { exact: true }).count(), 1);
    assert.equal(await list.getByRole("button", { name: "回复", exact: true }).count(), 2);

    thread = "paused";
    await showComments();
    await list.getByRole("button", { name: "查看 1 条回复" }).click();
    await list.getByText(receiptLabel, { exact: true }).waitFor();
    assert.equal(await list.getByText(reply.content.message, { exact: true }).count(), 1);
    assert.equal(await list.getByText(/HTTP 412/).count(), 1);
    assert.equal(sent, 1);
    console.log("Accepted replies stay visible during delayed reads, reconcile by ID, and can reopen from a receipt.");
  } finally {
    await browser.close();
  }
})().catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
