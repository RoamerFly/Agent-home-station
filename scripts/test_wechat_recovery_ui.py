"""Exercise the original receipt panel and rebuild controls with synthetic local responses."""
from pathlib import Path

from playwright.sync_api import expect, sync_playwright


STATIC = Path(__file__).resolve().parents[1] / "internal/admin/static"


def exercise_decision(page):
    import re
    html = (STATIC / "index.html").read_text(encoding="utf8")
    page.set_content(re.sub(r"<script\b[^>]*>.*?</script>", "", html, flags=re.S))
    page.evaluate("""() => {
        window.WechatNames={display:(_id, fallback)=>fallback};
        window.WechatAdmin={api:async()=>({items:[]}),notice:()=>{}};
        document.querySelector('#app-view').hidden=false;
    }""")
    for name in ("controls.js", "refresh.js", "rounds.js", "dialogs.js"):
        page.add_script_tag(path=str(STATIC / name))
    logs = (STATIC / "logs.js").read_text(encoding="utf8")
    page.add_script_tag(content=logs.replace("window.WechatActivity={", "window.WechatActivity={roundRow,"))
    page.evaluate("""() => {
        for (const reason of ['social_attention_silent','future_silent','model_chose_silence']) {
            const [round]=WechatRounds.project(['message_received','model_usage','character_decision'].map((event,i)=>({
                event, id:String(i), time:new Date(1760000000000+i*1000).toISOString(),
                thread_id:'test@chatroom',source:'合成群聊',message_id:reason,
                category:i?'decision':'received',status:['received','recorded','silent'][i],
                reason:i===2?reason:undefined,usage_purpose:i===1?'social_attention_preflight':undefined
            })));
            WechatActivity.roundRow(document.body,round);
        }
    }""")
    cards = page.locator(".round-card")
    expect(cards.first.locator(".round-status")).to_have_text("已完成 · 未回复")
    for i, text in enumerate(("群聊预判模型选择保持沉默，本条未回复", "角色选择保持沉默，未记录具体原因", "角色选择保持安静")):
        cards.nth(i).locator(".round-summary").click()
        dialog = page.locator("dialog[open]").last
        expect(dialog).to_contain_text("已完成 · 未回复")
        expect(dialog.locator(".round-step").last).to_contain_text(text)
        page.keyboard.press("Escape")


def exercise_controls(page):
    page.set_content('<div id="actions"></div><div id="panel"></div>')
    page.add_script_tag(path=str(STATIC / "controls.js"))
    logs = (STATIC / "logs.js").read_text(encoding="utf8")
    memory = (STATIC / "memory.js").read_text(encoding="utf8")
    page.evaluate("""() => {
        const {element:node,button}=window.WechatControls;
        const popup={alive:()=>true,body:document.querySelector('#panel')};
        const calls=window.calls=[];
        const rows=['a','b','c'].map(ref=>({ref,kind:'text',can_check:true,state:'pending'}));
        window.WechatAdmin={getConfig:()=>({desktop_ai:{}}),api:async(path,{json})=>{
            if(!json.ref)return {items:rows,scope:'current'};
            if(json.scope!=='current'||!path.endsWith('/round/receipts'))throw Error('unexpected operation');
            calls.push(json.ref);
            if(calls.length===1)await new Promise(done=>window.release=done);
            if(calls.length===2)throw Error('授权已变化');
            return {item:{ref:json.ref,kind:'text',state:json.ref==='c'?'unconfirmed':'accepted'}};
        }};
    """ + logs[logs.index(" function roundReceipts("):logs.index(" function openRound(")] + """
        roundReceipts(popup,document.querySelector('#actions'),{thread_id:'chat',triggerMessageID:'msg'});
    }""")
    def click(name):
        page.get_by_role("button", name=name, exact=True).click()

    click("查看投递记录")
    click("核对全部待确认记录")
    click("停止核对")
    page.evaluate("release()")
    expect(page.locator("#panel")).to_contain_text("已核对 1 / 3")
    assert page.evaluate("calls") == ["a"]
    click("继续核对")
    expect(page.locator("#panel")).to_contain_text("授权已变化")
    assert page.evaluate("calls") == ["a", "b"]
    click("继续核对")
    expect(page.locator("#panel")).to_contain_text("已核对 3 / 3 条，其中微信服务已受理 2 条")
    assert page.evaluate("calls") == ["a", "b", "b", "c"]
    page.evaluate("""() => {
        const {element:el,button}=window.WechatControls;
        const allPane=document.querySelector('#actions'),scope='owner',p={alive:()=>true,dialog:allPane};
        const api=async(path,opts)=>{
          if(!opts)return {request:'one',running:true,processed:10};
          if(opts.json.request==='one'&&opts.json.action==='pause')return {request:'two',paused:true,processed:11};
          if(opts.json.request==='two'&&opts.json.action==='resume')return {request:'three',running:true,processed:11};
          throw Error('unbound rebuild');
        };
    """ + memory[memory.index("  const rebuildURL="):memory.index("const more=button(allPane,")] + """
        return updateRebuild(false);
    }""")
    click("暂停重建")
    expect(page.locator("#actions")).to_contain_text("已记录暂停，处理位置 11")
    click("继续重建")
    expect(page.locator("#actions")).to_contain_text("正在整理，处理位置 11")


if __name__ == "__main__":
    with sync_playwright() as pw:
        browser = pw.chromium.launch(channel="msedge", headless=True)
        try:
            tab = browser.new_page()
            tab.set_default_timeout(4000)
            exercise_decision(tab)
            tab = browser.new_page()
            tab.set_default_timeout(4000)
            exercise_controls(tab)
        finally:
            browser.close()
    print("PASS local Edge silent decision, receipt stop, authorization failure, resume and rebuild controls")
