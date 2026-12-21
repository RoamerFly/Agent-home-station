/* Opt-in browser regression. All requests use synthetic data and are intercepted. */
"use strict";

const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { chromium } = require(process.env.PLAYWRIGHT_MODULE || "playwright");

const assetRoot = path.join(__dirname, "../internal/stationui/static");
const installed = process.env.CREATOR_WORKBENCH_TEST_URL;
const target = new URL(installed || "http://127.0.0.1:8082");
assert.ok(["127.0.0.1", "localhost", "[::1]"].includes(target.hostname));
const base = target.origin;
const app = "/api/local/apps/bilibili";
const work = "BV1234567890";
const comment = (id, children = 0) => ({
  rpid_str: String(id), member: { uname: "测试用户" + id }, content: { message: "合成评论 " + id }, rcount: children
});
const roots = Array.from({ length: 20 }, (_, i) => comment(100 + i, i === 0 ? 12 : 0));
const replies = Array.from({ length: 12 }, (_, i) => comment(201 + i));
const drafts = [
  { id: "201", root: "100", author: "测试用户201", draft: "第一条待审草稿" },
  { id: "108", root: "108", author: "测试用户108", draft: "即将清空的草稿" },
  { id: "114", root: "114", author: "测试用户114", draft: "另一条待审草稿" },
  { id: "119", root: "119", author: "测试用户119", draft: "" }
];

(async () => {
  const browser = await chromium.launch({ headless: true, channel: process.env.PLAYWRIGHT_CHANNEL || "msedge" });
  try {
    const page = await browser.newPage({ viewport: { width: 1280, height: 850 } });
    let completeThread;
    const pendingThread = new Promise((resolve) => { completeThread = resolve; });
    let threadRequested = false;
    let job;
    let finishGeneration = false;
    const starts = [];
    const ignored = new Set();
    const browseModes = [];
    await page.route("**/*", async (route) => {
      const request = route.request();
      const url = new URL(request.url());
      if (url.origin !== base) return route.abort();
      const pathname = url.pathname;
      const localAsset = (name, contentType) => route.fulfill({ path: path.join(assetRoot, name), contentType });
      if (pathname === "/workbench/bilibili" && !installed) {
        return localAsset("creator-workbench.html", "text/html");
      }
      const asset = /^\/assets\/((?:creator-workbench|publication-review)[\w-]*\.(?:css|js))$/.exec(pathname);
      if (asset) {
        if (installed) return route.continue();
        return localAsset(asset[1], asset[1].endsWith(".css") ? "text/css" : "text/javascript");
      }
      if (pathname === "/workbench/bilibili") return route.continue();
      if (pathname === "/api/session") return route.fulfill({ json: { csrf: "local-fixture" } });
      if (pathname === app + "/workbench" && request.method() === "POST") {
        const body = request.postDataJSON();
        if (["works", "comments", "thread"].includes(body.action)) browseModes.push(body.cache_mode);
        if (body.action === "status") return route.fulfill({ json: { logged_in: true, mid: "42" } });
        if (body.action === "works") return route.fulfill({ json: { items: [{ id: work, title: "合成公开作品" }] } });
        if (body.action === "comments") return route.fulfill({ json: { replies: roots, page: { count: roots.length } } });
        if (body.action === "thread") {
          threadRequested = true;
          await pendingThread;
          return route.fulfill({ json: { replies, page: { count: replies.length } } });
        }
      }
      if (pathname === app + "/creator-rounds" && request.method() === "POST") {
        const body = request.postDataJSON();
        if (body.action === "review-ignore") {
          assert.equal(body.work_id, work);
          assert.equal(body.comment_id, "100");
          if (body.ignored) ignored.add(body.comment_id);
          else ignored.delete(body.comment_id);
          return route.fulfill({ json: { ok: true } });
        }
        assert.equal(body.action, "review-generate");
        starts.push(body.replace_drafts);
        job = { state: "running", phase: "checking", total: 0, processed: 0 };
        return route.fulfill({ status: 202, json: { job } });
      }
      if (request.method() !== "GET" || !pathname.startsWith("/api/")) return route.abort();
      if (pathname === app + "/creator-rounds" && url.searchParams.get("view") === "review-progress") {
        if (starts.length === 2) {
          drafts[3].draft = "继续补写的草稿";
          job = { state: "completed", phase: "drafting", total: 1, processed: 1 };
        } else {
          job = finishGeneration
            ? { state: "failed", phase: "drafting", total: 4, processed: 3, notice: "模型生成草稿超时，已保存此前生成的草稿" }
            : { state: "running", phase: "drafting", total: 4, processed: 1 };
        }
        return route.fulfill({ json: { job } });
      }
      if (pathname === app + "/creator-rounds" && url.searchParams.get("view") === "review") {
        return route.fulfill({ json: { job, ignored_ids: [...ignored], manual_items: [{id:"202", root:"100", author:"测试用户202", draft:"旧楼中楼草稿"}], items: job && job.state !== "running" ? drafts : [] } });
      }
      if (pathname.startsWith(app + "/workbench/recognition/")) return route.fulfill({ json: { understanding: "合成解读" } });
      if (pathname.startsWith(app + "/workbench/media/")) return route.abort();
      return route.fulfill({ json: {} });
    });

    await page.goto(base + "/workbench/bilibili");
    await page.getByRole("button", { name: "作品与发布", exact: true }).click();
    await page.getByText("已载入 20 条主评论").waitFor();
    await page.getByRole("button", { name: "刷新评论", exact: true }).click();
    await page.getByText("已载入 20 条主评论").waitFor();
    assert.ok(browseModes.includes("sync"), "explicit comment refresh should ask the platform to sync");
    const skip = page.getByRole("checkbox", {name:"忽略该评论"}).first();
    await skip.check();
    await page.waitForFunction(() => document.querySelector(".cw-ignore-review input:checked:enabled"));
    assert.deepEqual([...ignored], ["100"]);
    await skip.uncheck();
    await page.waitForFunction(() => document.querySelector(".cw-ignore-review input:enabled:not(:checked)") === document.querySelector(".cw-ignore-review input"));
    assert.equal(ignored.size, 0);
    browseModes.length = 0;
    await page.getByRole("button", { name: "一键回复", exact: true }).click();
    await page.getByText("已处理 1 / 4 条").waitFor();
    assert.ok(await page.getByRole("button", { name: "正在生成…", exact: true }).isDisabled());
    await page.reload();
    await page.getByRole("button", { name: "作品与发布", exact: true }).click();
    await page.getByText("已处理 1 / 4 条").waitFor();
    finishGeneration = true;
    await page.getByText("模型生成草稿超时，已保存此前生成的草稿").waitFor();
    await page.getByRole("button", { name: "确认发送（3）", exact: true }).waitFor();
    const navigation = page.getByRole("navigation", { name: "回复草稿导航" });
    const next = navigation.getByRole("button", { name: /下一条/ });
    await next.click();
    await next.click();
    assert.ok(threadRequested, "the earlier thread must be loading while the draft is edited");

    const editor = page.getByRole("textbox", { name: "回复 测试用户108 的草稿" });
    const viewport = () => editor.evaluate((input) => ({
      top: input.getBoundingClientRect().top,
      inner: input.closest(".cw-public-comment-list").scrollTop,
      outer: input.closest(".cw-content").scrollTop,
      focused: document.activeElement === input
    }));
    const before = await viewport();
    assert.ok(before.inner > 300 && before.outer > 150 && before.focused);
    await editor.press("Control+a");
    await editor.press("Backspace");
    await page.getByRole("button", { name: "确认发送（2）", exact: true }).waitFor();
    assert.equal(await editor.inputValue(), "");
    assert.deepEqual(await viewport(), before);
    assert.match(await navigation.getByRole("status").textContent(), /\/ 2$/);

    completeThread();
    await page.getByText("合成评论 212").waitFor({ state: "attached" });
    assert.equal(await page.getByRole("textbox", {name:"回复 测试用户202 的草稿"}).inputValue(), "旧楼中楼草稿");
    await page.getByRole("button", { name: "确认发送（2）", exact: true }).waitFor();
    const restored = await viewport();
    assert.ok(restored.focused && restored.outer > 150 && restored.inner > before.inner);
    assert.ok(Math.abs(restored.top - before.top) <= 1, JSON.stringify({ before, restored }));
    await next.click();
    const following = page.getByRole("textbox", { name: "回复 测试用户114 的草稿" });
    assert.ok(await following.evaluate((input) => document.activeElement === input));
    await navigation.getByRole("button", { name: "回顶部" }).click();
    assert.equal(await page.locator(".cw-public-comment-list").evaluate((list) => list.scrollTop), 0);
    await page.getByRole("button", { name: "继续补写", exact: true }).click();
    await page.getByRole("textbox", { name: "回复 测试用户119 的草稿" }).waitFor();
    await page.getByRole("button", { name: "确认发送（3）", exact: true }).waitFor();
    assert.equal(await editor.inputValue(), "");
    assert.deepEqual(starts, [true, false]);
    assert.ok(browseModes.length && browseModes.every((mode) => mode === "local"), "reload and review expansion must read local data");
    const textNodes = await page.locator(".cw-public-comments").evaluate((node) =>
      [...node.childNodes].some((child) => child.nodeType === Node.TEXT_NODE && child.textContent === "null"));
    assert.equal(textNodes, false, "an omitted optional button must not render null");
    console.log("Batch reply progress reconnects after reload, keeps drafts after timeout, resumes only missing drafts and preserves the editor viewport.");
  } finally {
    await browser.close();
  }
})().catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
