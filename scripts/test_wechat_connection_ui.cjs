'use strict';
// Synthetic responses only. No access to an installed workstation or account.
const {chromium}=require(process.env.PLAYWRIGHT_MODULE||'playwright');
const assert=require('node:assert/strict');
const fs=require('node:fs');
(async()=>{
 const root='internal/admin/static/';
 const browser=await chromium.launch({headless:true,...(process.platform==='win32'?{channel:'msedge'}:{})});
 try {
  const page=await browser.newPage();
  page.setDefaultTimeout(4000);
  const errors=[];
  page.on('pageerror',e=>errors.push(e.message));
  let protection;const actions=[];
  let bot={state:'running'},connection='auth_required',transport='heartbeat_polling';
  await page.route('**/*',async route=>{
   const url=new URL(route.request().url());
   if(url.origin!=='http://fixture.invalid')return route.abort();
   if(url.pathname==='/')return route.fulfill({contentType:'text/html',body:fs.readFileSync(root+'index.html','utf8').replace(/<script\b[^>]*>[\s\S]*?<\/script>/gi,'')});
   if(url.pathname==='/api/wechat/protection'){
    const input=route.request().postDataJSON();
    actions.push(input.action);
    assert.equal(input.account,'synthetic');
    assert.equal(input.confirm,true);
    return route.fulfill({json:{draft:'模拟草稿'}});
   }
   if(url.pathname==='/api/status')return route.fulfill({json:{account:'synthetic',protection,native:{connection,authenticated:true,incoming_transport:transport},bot}});
   if(url.pathname==='/api/wechat/login')return route.fulfill({json:{id:'fixture',state:'awaiting_approval'}});
   if(url.pathname==='/api/wechat/login/fixture')return route.fulfill({json:{id:'fixture',state:'expired'}});
   return route.fulfill({json:{}});
  });
  await page.goto('http://fixture.invalid');
  for(const file of ['controls.js','refresh.js','dialogs.js','app.js'])await page.addScriptTag({path:root+file});assert.deepEqual(errors,[]);
  const refresh=()=>page.evaluate(()=>window.WechatAdmin.refreshStatus());
  await refresh();
  assert.equal(await page.textContent('#status-label'),'微信需重新认证');
  assert.match(await page.textContent('#wechat-connection-warning'),/限制子设备登录/);
  assert.match(await page.textContent('#bot-detail'),/收发待恢复/);
  await page.locator('#start-login').evaluate(b=>b.click());
  await page.waitForFunction(()=>document.querySelector('#wechat-login-state').textContent.includes('二维码已过期'));
  assert.match(await page.textContent('#wechat-login-state'),/疑似非正常使用技术/);
  connection='online';
  await refresh();
  assert.equal(await page.textContent('#status-label'),'微信轮询中');
  transport='native_push';
  await refresh();
  assert.equal(await page.textContent('#status-label'),'微信已登录');
  assert.equal(await page.locator('#wechat-connection-warning').evaluate(p=>p.hidden),true);
  bot={state:'error',last_event:'bot_event_read_failed'};
  await refresh();
  assert.equal(await page.textContent('#status-label'),'Agent 已停止');
  assert.match(await page.textContent('#wechat-connection-warning'),/定时任务也已暂停/);
  assert.deepEqual(errors,[]);
  protection={active:true,reason:'auth_required',missed:{one:{task:'one',title:'合成提醒',text:'准备测试草稿',due:'2026-01-01T01:20:00Z',last:'2026-01-01T01:20:00Z'}}};
  bot={state:'paused'};
  await refresh();
  assert.equal(await page.textContent('#status-label'),'微信账号保护中');
  assert.equal(await page.isDisabled('#start-login'),true);
  assert.equal(await page.isDisabled('#bot-toggle'),true);
  assert.match(await page.textContent('#wechat-connection-warning'),/1 项错过/);
  assert.deepEqual(actions,[]);
  await page.locator('#protection-missed button').first().evaluate(b=>b.click());
  assert.equal(await page.inputValue('#draft-prompt'),'准备测试草稿');
  page.once('dialog',dialog=>dialog.accept());
  await page.locator('#draft-generate').evaluate(b=>b.click());
  await page.waitForFunction(()=>document.querySelector('#draft-output').value==='模拟草稿');
  assert.deepEqual(actions,['draft']);
  protection.issue='断开未确认';
  await refresh();
  assert.equal(await page.locator('#release-account').evaluate(b=>b.hidden),true);
  assert.equal(await page.textContent('#protect-account'),'重试暂停');
  protection={active:false};
  await refresh();
  assert.equal(await page.isDisabled('#start-login'),false);
  assert.deepEqual(errors,[]);
  console.log('PASS: auth, QR expiry, polling, protection, missed reminders, draft only, recovery');
 } finally {await browser.close()}
})().catch(e=>{console.error(e);process.exitCode=1});
