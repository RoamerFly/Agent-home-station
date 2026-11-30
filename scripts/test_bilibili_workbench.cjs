"use strict";
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");
class Element {
  constructor(tag) { this.tag = tag; this.children = []; this.value = ""; }
  append(...nodes) { this.children.push(...nodes); }
  replaceChildren(...nodes) { this.children = nodes; }
  setAttribute() {}
}
const context = { window: {}, setTimeout, clearTimeout, document: { createElement: tag => new Element(tag), createTextNode: text => ({ textContent: text }) }, crypto: require("node:crypto").webcrypto };
vm.runInNewContext(fs.readFileSync("internal/stationui/static/bilibili-workbench.js", "utf8"), context);
const calls = [];
let stopAfterLike = false, panel, disconnect = false;
const descendants = n => [n, ...(n.children || []).flatMap(descendants)];
const button = text => descendants(panel).find(n => n.tag === "button" && n.textContent === text);
const req = async (_url, options) => {
  const x = JSON.parse(options.body); calls.push(x);
  if (x.action === "status") return { logged_in: true, name: "测试账号", mid: "123" };
  if (x.action === "logout") { disconnect = true; return { logged_in: false }; }
  if (disconnect) throw new Error("logged-out request");
  if (x.action === "works") {
    if (x.kind === "dynamic") return { account_mid: "123", items: [{ kind: "dynamic", id: "9007199254740993", dynamic_id: "9007199254740993", title: "我的动态", text: "正文", url: "https://t.bilibili.com/9007199254740993" }], has_more: x.cursor !== "next", next_cursor: "next" };
    return { account_mid: "123", items: [{ kind: "video", id: "BV1GJ411x7h7", bvid: "BV1GJ411x7h7", title: "我的视频", text: "简介", url: "https://www.bilibili.com/video/BV1GJ411x7h7/" }], has_more: false, total: "1" };
  }
  if (x.action === "comments") return { page: { count: "1", size: "20" }, replies: ["9007199254740993", "9007199254740994"].map(rpid => ({ rpid, root: "0", member: { uname: "测试" }, content: { message: "主评论" } })) };
  if (x.action === "thread") return { page: { count: "21", size: "20" }, replies: [{ member: { uname: "回复者" }, content: { message: "楼中楼" } }] };
  if (x.action === "like" || x.action === "reply") { assert(x.root, "interaction omitted comment ID"); if (stopAfterLike && x.action === "like") await button("停止后续操作").onclick(); return { state: "accepted" }; }
  throw new Error(`unexpected ${x.action}`);
};
(async () => {
  panel = context.window.createBilibiliWorkbench(req);
  await new Promise(setImmediate);
  assert.equal(calls[1].action, "works");
  assert.equal(descendants(panel).filter(n => n.tag === "textarea").length, 0, "free BV entry survived");
  await button("查看作品评论").onclick();
  await button("查看楼中楼").onclick();
  await button("下一页回复").onclick(); assert.equal(calls.at(-1).page, 2);
  await button("上一页回复").onclick(); assert.equal(calls.at(-1).page, 1);
  await button("全选评论").onclick();
  await button("批量点赞评论").onclick();
  await button("批量点赞评论").onclick();
  const likes = calls.filter(x => x.action === "like");
  assert.equal(likes.length, 4);
  assert.equal(likes[0].request_id, likes[2].request_id, "repeat action lost stable ID");
  await button("取消评论点赞").onclick();
  await button("批量点赞评论").onclick();
  assert.notEqual(likes[0].request_id, calls.filter(x => x.action === "like").at(-2).request_id, "like after unlike reused old action");
  const text = descendants(panel).find(n => n.tag === "textarea"); text.value = "回复内容";
  await button("发送回复").onclick();
  assert.equal(calls.at(-1).root, "9007199254740993", "comment ID rounded");
  assert.equal(text.disabled, true);
  const before = calls.length; await button("发送回复").onclick(); assert.equal(calls.length, before, "accepted reply sent twice");
  stopAfterLike = true; const start = calls.filter(x => x.action === "like").length;
  await button("批量点赞评论").onclick();
  assert.equal(calls.filter(x => x.action === "like").length, start + 1, "stop failed to halt batch"); stopAfterLike = false;
  await button("我的动态").onclick();
  await button("下一页作品").onclick(); assert.equal(calls.at(-1).cursor, "next", "dynamic continuation lost");
  await button("上一页作品").onclick(); assert.equal(calls.at(-1).cursor, "", "back did not restore cursor");
  await button("查看作品评论").onclick();
  const reply = descendants(panel).find(n => n.tag === "textarea"); reply.value = "动态回复";
  await button("发送回复").onclick();
  assert.equal(calls.at(-1).kind, "dynamic"); assert.equal(calls.at(-1).dynamic_id, "9007199254740993");
  await button("断开账号").onclick();
  assert(!button("查看作品评论"), "old account works remained after logout");
  await button("我的视频").onclick(); assert.equal(calls.at(-1).action, "logout", "read after logout");
  let pendingPoll, pollNumber = 0;
  context.setTimeout = fn => { pendingPoll = fn; return 1; }; context.clearTimeout = () => { pendingPoll = null; };
  const loginCalls = [];
  const account = context.window.createBilibiliWorkbench(async (_path, options) => {
    const x = JSON.parse(options.body); loginCalls.push(x);
    if (x.action === "status") return { logged_in: false };
    if (x.action === "login_begin") return { login_id: "qr-id", qr_url: "/api/local/apps/bilibili/workbench/qr/qr-id" };
    if (x.action === "login_poll") { pollNumber++; return pollNumber === 1 ? { state: "awaiting_confirmation" } : { state: "logged_in", logged_in: true, mid: "123", name: "B站测试账号" }; }
    throw new Error(`unexpected account call ${x.action}`);
  }, { accountOnly: true });
  account.isConnected = true; await new Promise(setImmediate);
  await descendants(account).find(n => n.tag === "button" && n.textContent === "B站扫码登录").onclick();
  const image = descendants(account).find(n => n.tag === "img"); assert.equal(image.hidden, false); assert(image.src.includes("bilibili/workbench/qr"));
  await pendingPoll(); assert(descendants(account).some(n => n.textContent === "已扫码，请在哔哩哔哩 App 确认登录"));
  await pendingPoll(); assert.equal(image.hidden, true); assert(descendants(account).some(n => n.textContent === "B站登录成功"));
  assert(!loginCalls.some(x => x.action === "works"), "account-only view loaded works");
  const shell = fs.readFileSync("internal/stationui/static/local-home.js", "utf8");
  const accountRoute = shell.slice(shell.indexOf('      case "account":'), shell.indexOf('      case "persona":'));
  assert(accountRoute.includes('record.id === "bilibili"') && accountRoute.includes('accountOnly: true'), "Bilibili account route missing");
  assert(!accountRoute.includes('else controls.push(douyinWebLoginRow'), "Bilibili falls through to Douyin login");
  console.log("Bilibili own-work UI: own videos/dynamics, paging, comment likes/replies, stop and logout passed");
})().catch(e => { console.error(e); process.exitCode = 1; });
