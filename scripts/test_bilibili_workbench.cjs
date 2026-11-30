'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
class Element {
  constructor(tag) { this.tag = tag; this.children = []; this.value = ''; }
  append(...nodes) { this.children.push(...nodes); }
  replaceChildren(...nodes) { this.children = nodes; }
  setAttribute() {}
}
const context = { window: {}, document: { createElement: tag => new Element(tag), createTextNode: text => ({ textContent: text }) }, crypto: require('node:crypto').webcrypto };
vm.runInNewContext(fs.readFileSync('internal/stationui/static/bilibili-workbench.js', 'utf8'), context);
const calls = [];
const req = async (_url, options) => {
  const x = JSON.parse(options.body); calls.push(x);
  if (x.action === 'status') return { logged_in: false };
  if (x.action === 'video') return { title: '合成视频', desc: '内容', owner: { name: '测试作者' }, duration: '10', stat: {} };
  if (x.action === 'comments') return { page: { count: '1', size: '20' }, replies: [{ rpid: '9007199254740993', root: '0', member: { uname: '测试' }, content: { message: '主评论' } }] };
  if (x.action === 'like' || x.action === 'reply') return { state: 'accepted' };
  throw new Error(`unexpected ${x.action}`);
};
const descendants = n => [n, ...(n.children || []).flatMap(descendants)];
(async () => {
  const panel = context.window.createBilibiliWorkbench(req);
  const button = text => descendants(panel).find(n => n.tag === 'button' && n.textContent === text);
  const input = descendants(panel).find(n => n.tag === 'textarea');
  input.value = 'BV1GJ411x7h7\nhttps://www.bilibili.com/video/BV1GJ411x7h7/\nBV1xx411c7mD';
  await button('读取视频').onclick();
  assert.equal(calls.filter(x => x.action === 'video').length, 2, 'duplicate BV was read twice');
  await button('批量点赞').onclick();
  await button('批量点赞').onclick();
  const likes = calls.filter(x => x.action === 'like');
  assert.equal(likes[0].request_id, likes[2].request_id, 'repeat action lost stable ID');
  await button('取消点赞').onclick();
  await button('批量点赞').onclick();
  assert.notEqual(likes[0].request_id, calls.filter(x => x.action === 'like').at(-2).request_id, 'like after unlike reused old action');
  await button('查看主评论').onclick();
  const text = descendants(panel).filter(n => n.tag === 'textarea').at(-1); text.value = '回复内容';
  await button('发送回复').onclick();
  assert.equal(calls.at(-1).root, '9007199254740993', 'comment ID rounded');
  assert.equal(text.disabled, true);
  console.log('Bilibili workbench UI: batch selection, operation IDs, comments and reply passed');
})().catch(e => { console.error(e); process.exitCode = 1; });
