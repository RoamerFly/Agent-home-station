"use strict";

// Use the existing creator transcript, composer, status and usage board.
// A cache-enabled conversation has a separate model context.
window.createWorkbenchChat = function(host,api,files) {
  const {state,ui}=host;
  let revision="",scope="",readCache=false,sequence=0,active;
  function reset(){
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
    return {action,account:state.account.mid||"",login:state.account.revision||"",revision,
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
    if(!text||!scope||active||state.busy.has("chat-history"))return;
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
  function overview(conversation,log,input,send){
    const header=conversation.querySelector(".cw-chat-head");
    header.querySelector("button").disabled=!state.account.logged_in;
    header.querySelector("p").textContent=readCache?"按需查询本机作品和评论":"创作协作 · 仅对话";
    const access=ui.button("读取本机作品","cw-auto-control",async()=>{
      if(!readCache&&!confirm("允许当前会话查询 UID "+state.account.mid+" 的本机作品和评论？\n相关标题、简介、昵称和评论正文会交给当前模型。仅查询本机快照，不会访问平台或执行写入。切换后使用单独的聊天记录。"))return;
      const draft=state.chatDraft;
      reset();
      state.chatDraft=draft;
      readCache=!readCache;
      redraw();
      await loadChat();
    });
    access.setAttribute("aria-pressed",String(readCache));
    access.disabled=!state.account.logged_in||!revision||!!active;
    access.title=state.account.logged_in?"切换本机视频和评论的只读权限":"请先登录 B 站账号";
    header.insertBefore(access,header.lastElementChild);
    if(!state.chat.length){
      const hint=!revision?"在「角色及设置」保存 AI 来源后即可聊天。":readCache?
        "试试问我最近同步了哪些视频，或让我们一起分析某个视频下的评论。":"聊聊新作品和创作思路。对话会交给当前模型，可能产生费用。";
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
