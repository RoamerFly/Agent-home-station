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
    let history = [
      { uid: "555", name: "历史用户", sent_at: 1796306400, deleted_at: 1796392800000, text: "隐私正文" },
      { uid: "555", name: "旧昵称", text: "旧记录正文" },
      { uid: "777", name: "第二页用户", text: "第二页正文" }
    ];
    let checks = 0;
    let rootReads = 0;
    let backgroundJob = { status: "none" };
    let startedJobs = 0;
    let threadReads = 0;
    let settings = { likes: true, replies: false, revision: 1, keywords: "" };
    const round = { id: "f".repeat(64), work_id: work, manual: true, state: "pending",
      comments: [{ id: "101", text: "合成评论", like: "accepted", reply: "queued" }] };
    let roundWrites = 0;
    let pauseRelations = false;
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
      if (url.pathname === app + "/space-cleanup") {
        if (request.method() === "POST") {
          const input = request.postDataJSON();
          assert.equal(input.account_mid, "42");
          if (input.action === "start") {
            assert.deepEqual(input.works, [work]);
            assert.equal(input.block_after, true);
            startedJobs++;
            backgroundJob = { id: input.id, status: "running", phase: "scan", read_works: 0, total_works: 1,
              deleted: 0, authors: [] };
          } else {
            assert.equal(input.id, backgroundJob.id);
            backgroundJob.status = { pause: "paused", resume: "running", cancel: "cancelled" }[input.action];
            backgroundJob.reason = "";
          }
        }
        return route.fulfill({ json: backgroundJob });
      }
      if (url.pathname === app + "/creator-rounds") {
        if (request.method() === "POST") {
          const input = request.postDataJSON();
          if (input.action === "settings") {
            assert.deepEqual(input, { action: "settings", likes: true, replies: false, revision: 1, keywords: "刷屏 广告", account_mid: "42" });
            settings = { ...settings, revision: 2, keywords: input.keywords };
            return route.fulfill({ json: settings });
          }
          assert.deepEqual(input, { action: "round-cancel", account_mid: "42", round_id: round.id });
          roundWrites++;
          round.state = "cancelled";
          round.comments[0].reply = "cancelled";
          return route.fulfill({ json: { ok: true } });
        }
        if (url.searchParams.get("view") === "cleanup") {
          const offset = Number(url.searchParams.get("offset") || 0);
          const end = offset + 2;
          return route.fulfill({ json: { account_mid: "42", records: history.slice(offset, end), has_more: end < history.length } });
        }
        if (url.searchParams.get("view") === "settings") {
          return route.fulfill({ json: settings });
        }
        if (url.searchParams.has("date")) {
          return route.fulfill({ json: { settings, rounds: [round] } });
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
    assert.equal(await page.getByRole("button", { name: "空间清理", exact: true }).count(), 0);
    await page.getByRole("button", { name: "角色及设置", exact: true }).click();
    const section = page.getByRole("region", { name: "空间清理", exact: true });
    await section.waitFor();
    const entry = await section.getByRole("button", { name: "打开清理工具" }).boundingBox();
    assert.ok(entry && entry.y >= 0 && entry.y + entry.height <= page.viewportSize().height,
      "settings must expose space cleanup before scrolling");
    const log = section.getByRole("list", { name: "历史清理用户" });
    await log.getByText("UID 555", { exact: true }).waitFor();
    assert.equal(await log.getByRole("listitem").count(), 1);
    await section.getByRole("button", { name: "更多记录" }).click();
    await log.getByText("UID 777", { exact: true }).waitFor();
    assert.deepEqual(await log.getByRole("listitem").allTextContents(), ["历史用户UID 555", "第二页用户UID 777"]);
    await section.getByRole("button", { name: "打开清理工具" }).click();
    const dialog = page.getByRole("dialog", { name: "空间清理" });
    await dialog.getByText("正在读取公开作品…", { exact: true }).waitFor();
    allowCatalog();
    await dialog.getByText(/公开作品加载失败.*合成作品读取异常/).waitFor();
    await dialog.getByRole("button", { name: "重试读取作品", exact: true }).click();
    await dialog.getByRole("option", { name: "合成公开作品" }).waitFor({ state: "attached" });
    assert.equal(await dialog.getByRole("checkbox", { name: "自动清理拉黑我的用户" }).count(), 0);
    await dialog.getByText(/空间清理仅在手动确认后执行/).waitFor();
    await dialog.getByRole("button", { name: "开始检索" }).click();
    await dialog.getByText("合成楼中楼", { exact: true }).waitFor();
    const candidates = dialog.getByRole("checkbox", { name: "选择 反向拉黑者 的评论" });
    assert.equal(await candidates.count(), 2);
    assert.equal(await candidates.first().isChecked(), false);
    assert.equal(await candidates.last().isChecked(), true);
    assert.equal(checks, 1);
    assert.equal(written.length, 0);
    const blockOption = dialog.getByRole("checkbox", { name: "一键清理后拉黑已删除评论的作者" });
    assert.equal(await blockOption.isChecked(), true);
    await dialog.getByRole("textbox", { name: "要清理的评论作者 UID" }).fill("901");
    assert.equal(await blockOption.isDisabled(), true);
    await dialog.getByRole("button", { name: "开始检索" }).click();
    await dialog.getByText("合成 UID 目标", { exact: true }).waitFor();
    await dialog.getByRole("button", { name: "删除所选评论（1）" }).click();
    assert.equal(written.length, 0);
    await approve("确认删除");
    await dialog.getByText("本批处理完成，可查看每条结果。", { exact: false }).waitFor();
    await section.locator("li").filter({ hasText: "UID 901" }).getByText("指定作者", { exact: true }).waitFor({ state: "attached" });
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
    assert.equal(startedJobs, 0);
    assert.equal(await blockOption.isChecked(), true);
    await dialog.getByRole("button", { name: "一键清理", exact: true }).click();
    await confirmation.getByText(/全部作品清理并复核后/).waitFor();
    await approve("确认并开始");
    await dialog.getByRole("button", { name: "后台运行", exact: true }).click();
    await dialog.waitFor({ state: "hidden" });
    assert.equal(startedJobs, 1);
    Object.assign(backgroundJob, { status: "cooldown", reason: "合成平台限流", read_works: 1,
      authors: [{ uid: "900", name: "反向拉黑者" }] });
    await page.reload();
    await page.getByRole("button", { name: "角色及设置", exact: true }).click();
    await section.getByText(/平台冷却/).waitFor();
    await section.getByRole("button", { name: "打开清理工具" }).click();
    await dialog.getByText("合成平台限流", { exact: false }).waitFor();
    const jobAuthors = dialog.getByRole("list", { name: "本次清理作者" });
    assert.deepEqual(await jobAuthors.getByRole("listitem").allTextContents(), ["反向拉黑者UID 900"]);
    await dialog.getByRole("button", { name: "暂停任务" }).click();
    await dialog.getByRole("button", { name: "继续任务" }).click();
    await dialog.getByRole("button", { name: "中断任务" }).click();
    await approve("确认中断");
    await dialog.getByText(/已中断.*已读取/).waitFor();
    assert.equal(await jobAuthors.getByText("UID 900").count(), 1);
    pauseRelations = true;
    await dialog.getByRole("button", { name: "开始检索" }).click();
    await dialog.getByText(/合成关系限流.*检索进度已保留/).waitFor();
    const commentRequests = [rootReads, threadReads];
    await dialog.getByRole("button", { name: "继续检索", exact: true }).click();
    await dialog.getByText("合成楼中楼", { exact: true }).waitFor();
    assert.deepEqual([rootReads, threadReads], commentRequests);
    assert.equal(written.length, 1);
    await dialog.getByRole("button", { name: "关闭", exact: true }).click();
    await log.getByText("UID 901", { exact: true }).waitFor();
    assert.deepEqual(await log.getByRole("listitem").allTextContents(), ["指定作者UID 901"]);
    const likeSwitch = page.getByRole("switch", { name: "评论自动点赞" });
    await likeSwitch.waitFor();
    assert.equal(await likeSwitch.isChecked(), true);
    assert.equal(await page.getByRole("switch", { name: "评论自动回复" }).isChecked(), false);
    assert.equal(await page.getByRole("switch", { name: "评论自动清理" }).count(), 0);
    assert.equal(roundWrites, 0);
    const keywords = page.getByRole("textbox", { name: "点赞及回复过滤关键词" });
    await keywords.fill("刷屏 广告");
    await page.getByRole("button", { name: "保存关键词" }).click();
    await page.getByText("互动过滤关键词已保存。").waitFor();
    assert.equal(await keywords.inputValue(), "刷屏 广告");
    await page.getByRole("button", { name: "执行回合", exact: true }).click();
    await page.locator(".cw-round-row").click();
    await page.getByRole("button", { name: "取消回合", exact: true }).click();
    const cancelRound = page.getByRole("dialog", { name: "取消执行回合" });
    await cancelRound.getByRole("button", { name: "保留回合" }).click();
    assert.equal(roundWrites, 0);
    await page.getByRole("button", { name: "取消回合", exact: true }).click();
    await cancelRound.getByRole("button", { name: "确认取消回合" }).click();
    await page.locator(".cw-round-row").getByText("已取消", { exact: true }).waitFor();
    assert.equal(roundWrites, 1);
    console.log("Space cleanup supports default block-back, background and reload, pause, interruption, and retained author identities.");
  } finally {
    await browser.close();
  }
})().catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
