"use strict";

// Use the existing creator transcript, composer, status and usage board.
// A cache-enabled conversation has a separate model context.
window.createWorkbenchChat = function(host,api,files) {
  const {state,ui}=host;
  const douyin=host.app==="douyin";
  let revision="",scope="",readCache=false,sequence=0,active;
  function reset(){
    archive=null;
    ++sequence;
    active?.abort();
    active=null;
    scope="";
    state.chat=[];
    state.chatDraft="";
    state.chatRequest=null;
    state.chatCursor="";
    state.busy.delete("chat-send");
    state.busy.delete("chat-history");
    host.error("chat-history","");
    host.error("chat-send","");
  }
  function resetChat(){
    reset();
    revision="";
    readCache=false;
  }
  function configureChat(v){
    if(revision!==v.revision)resetChat();
    revision=v.revision;
  }
  function query(action,extra={}){
    return {action,account:state.account?.mid||"",login:state.account?.revision||"",revision,
      scope,read_cache:readCache,...extra};
  }
  function accept(result,older=false){
    if(scope&&result.scope!==scope){
      state.chatDraft="";
      state.chatRequest=null;
    }
    scope=result.scope;
    state.chat=older?[...(result.items||[]),...state.chat]:result.items||[];
    state.chatCursor=result.next_cursor||"";
    host.error("chat-history",result.notice||"");
  }
  function redraw(){
    if(state.page==="overview"&&!state.accountPage)host.render();
  }
  async function loadChat(older=false){
    if(!revision||active)return;
    const ticket=++sequence;
    state.busy.add("chat-history");
    try{
      const result=await api("chat",query("history",{cursor:older?state.chatCursor:0}));
      if(sequence===ticket)accept(result,older);
    }catch(e){
      if(sequence!==ticket)return;
      scope="";
      state.chat=[];
      state.chatCursor="";
      host.error("chat-history",e);
    }finally{
      if(sequence===ticket){
        state.busy.delete("chat-history");
        redraw();
      }
    }
  }
  async function sendChat(text){
    text=text.trim();
    if(!text||!scope||active||archive||state.busy.has("chat-history"))return;
    const controller=new AbortController();
    const ticket=++sequence;
    active=controller;
    const pending=state.chatRequest?.text===text?state.chatRequest:{request_id:crypto.randomUUID(),text};
    state.chatRequest=pending;
    state.busy.add("chat-send");
    host.error("chat-send","");
    redraw();
    try{
      const result=await api("chat",query("send",pending),controller.signal);
      if(ticket!==sequence||controller.signal.aborted)return;
      accept(result);
      state.chatRequest=null;
      state.chatDraft="";
    }catch(e){
      if(ticket!==sequence)return;
      host.error("chat-send",controller.signal.aborted?"已停止生成，输入内容已保留。":e);
      if(e.status===409){scope="";state.chat=[];state.chatCursor="";}
    }finally{
      if(ticket===sequence){
        active=null;
        state.busy.delete("chat-send");
        redraw();
        const log=host.panel.querySelector(".cw-chat-log");
        const follow=log&&log.scrollHeight-log.scrollTop-log.clientHeight<65;
        const before=log?.scrollTop;
        void host.usageBoard.refresh().then(()=>{
          if(follow&&log.isConnected&&log.scrollTop===before)log.scrollTop=log.scrollHeight;
        });
      }
    }
  }
  // The archive has separate state and never changes the active chat scope,
  // model history, tool permission or unsent draft.
  let archive;
  async function readArchive(session="",older=false){
    if(active||archive?.busy)return;
    const page=archive??={sessions:[],lines:[]};
    page.busy=true;
    page.error="";
    const query={account:state.account?.mid||"",login:state.account?.revision||"",session,
      after:!session&&older?page.next:"",cursor:session&&older?page.cursor:0};
    redraw();
    try{
      const data=await api("chat-archive",query);
      if(archive!==page)return;
      if(session){
        if(data.session?.id!==session)throw Error("会话已变化，请重新打开。");
        page.selected=data.session;
        page.lines=[...(data.items||[]),...(older?page.lines:[])];
        page.cursor=data.next_cursor;
      }else{
        page.sessions=[...(older?page.sessions:[]),...(data.sessions||[])];
        page.next=data.next;
      }
    }catch(e){
      if(archive!==page)return;
      page.error=e.message;
    }finally{
      if(archive===page){page.busy=false;redraw();}
    }
  }
  function showArchive(conversation,log){
    const page=archive;
    const {element,button,prettyTime}=ui;
    const label=item=>[item.source==="station"?"工作站 AI":"独立 AI",item.model,
      item.inherit?"已继承人格":"",item.read_cache?"可读取本机作品":"仅对话"].filter(Boolean).join(" · ");
    const actions=element("div","cw-tools");
    if(page.selected)actions.append(button("会话列表","quiet",()=>{
      if(page.busy)return;
      page.selected=null;page.lines=[];page.error="";redraw();
    }));
    actions.append(button("返回当前对话","quiet",()=>{archive=null;redraw();}));
    const title=page.selected?label(page.selected):"历史会话";
    const header=element("div","cw-chat-head",element("div","",element("h2","",title),
      element("p","muted","只读 · 不会带入当前对话")),actions);
    log.replaceChildren();
    log.dataset.archive=page.selected?.id||"index";
    log.setAttribute("aria-label",page.selected?"历史会话内容":"历史会话列表");
    if(page.selected){
      if(page.cursor)log.append(button("查看更早的聊天","quiet",()=>void readArchive(page.selected.id,true)));
      for(const line of page.lines){
        log.append(element("article","cw-message "+line.role,
          element("small","",line.role==="user"?"你":"大肥鱼"),
          element("p","cw-message-body",line.text),
          line.reads?.length?element("small","muted","已查询本机快照 · "+line.reads.join("、")):null,
          element("time","",prettyTime(line.time))));
      }
    }else{
      for(const item of page.sessions){
        const row=button(label(item),"cw-titleline",()=>void readArchive(item.id));
        row.append(element("time","muted",prettyTime(item.updated)));
        log.append(row);
      }
      if(page.next)log.append(button("更多会话","quiet",()=>void readArchive("",true)));
      if(!page.sessions.length&&!page.busy&&!page.error)log.append(ui.blank("本机没有可核实的会话记录。"));
    }
    if(page.busy)for(const control of log.querySelectorAll("button"))control.disabled=true;
    const feedback=element("p","cw-status"+(page.error?" error":""),page.busy?"正在读取本机记录…":page.error);
    feedback.setAttribute("role","status");
    conversation.replaceChildren(header,log,feedback);
  }
  function overview(conversation,log,input,send){
    if(archive)return showArchive(conversation,log);
    const header=conversation.querySelector(".cw-chat-head");
    const linked=douyin?state.account?.state==="saved"&&!state.account.attempt_id:state.account.logged_in;
    if(!douyin)header.querySelector("button").disabled=!linked;
    const withComments=!douyin||state.account?.comments_enabled;
    const resources=withComments?"本机作品和评论":"本机作品";
    header.querySelector("p").textContent=readCache?(douyin?resources:"按需查询"+resources):"创作协作 · 仅对话";
    const access=ui.button("读取本机作品","cw-auto-control",async()=>{
      const owner=douyin?"当前抖音账号":" UID "+state.account.mid+" ";
      const fields=withComments?"标题、简介、昵称和评论正文":"标题和简介";
      if(!readCache&&!confirm("允许当前会话查询"+owner+"的"+resources+"？\n相关"+fields+"会交给当前模型。仅查询本机快照，不会访问平台或执行写入。切换后使用单独的聊天记录。"))return;
      const draft=state.chatDraft;
      reset();
      state.chatDraft=draft;
      readCache=!readCache;
      redraw();
      await loadChat();
    });
    access.setAttribute("aria-pressed",String(readCache));
    access.disabled=!linked||!revision||!!active;
    access.title=linked?"切换"+resources+"的只读权限":douyin?"请先登录抖音账号":"请先登录 B 站账号";
    const history=ui.button("历史会话","quiet",()=>void readArchive());
    history.disabled=!!active||(douyin&&(!state.account||!!state.account.attempt_id));
    header.insertBefore(history,header.lastElementChild);
    header.insertBefore(access,header.lastElementChild);
    if(!state.chat.length){
      const hint=!revision?"在「角色及设置」保存 AI 来源后即可聊天。":readCache?
        (douyin?"试试问我已同步哪些作品。"+(withComments?"也可以指定作品分析主评论或楼中楼。":"如需分析评论，请在账号与授权开启评论读取。"):"试试问我最近同步了哪些视频，或让我们一起分析某个视频下的评论。"):"聊聊新作品和创作思路。对话会交给当前模型，可能产生费用。";
      log.replaceChildren(ui.blank(hint),files());
    }
    input.placeholder=revision?"输入消息":"请先配置 AI";
    input.disabled=!scope||!!active||state.busy.has("chat-history");
    if(input.disabled)send.disabled=true;
    if(active){
      send.type="button";
      send.textContent="停止生成";
      send.disabled=false;
      send.onclick=()=>active?.abort();
      log.append(ui.element("article","cw-message user",ui.element("small","","你"),
        ui.element("p","cw-message-body",state.chatRequest.text)),ui.blank("正在处理…"));
    }
  }
  return {resetChat,configureChat,loadChat,sendChat,overview};
};
