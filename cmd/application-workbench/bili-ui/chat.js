"use strict";

// Use the existing creator transcript, composer, status and usage board.
// A cache-enabled conversation has a separate model context.
window.createWorkbenchChat = function(host,api,files) {
  const {state,ui}=host;
  const douyin=host.app==="douyin";
  let revision="",scope="",historyChecked=false,readCache=false,sequence=0,active,project="",projectDialog,projectSummary="";
  let external=false,publicID="",publicLabel="",comfyID="",comfyLabel="";
  function reset(){
    if(publicID)void api("chat/public",{action:"revoke",public:publicID}).catch(()=>{});
    external=false;
    publicID=publicLabel="";
    if(comfyID)void api("chat/comfy",{action:"revoke",comfy:comfyID}).catch(()=>{});
    comfyID=comfyLabel="";
    archive=null;
    projectDialog?.close();
    project="";
    projectSummary="";
    ++sequence;
    active?.abort();
    active=null;
    scope="";
    historyChecked=false;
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
      scope,read_cache:readCache,project,...(publicID&&(action==="history"||action==="send")?{public:publicID}:{}),...(comfyID&&["history","send","jobs"].includes(action)?{comfy:comfyID}:{}),...extra};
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
        historyChecked=true;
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
      item.inherit?"已继承人格":"",item.read_cache?"可读取本机作品":"",item.public?"公开联网":"",item.external?"外部工具":"",item.comfy?"ComfyUI":"",item.project?"项目文件":item.read_cache||item.public||item.external||item.comfy?"":"仅对话"].filter(Boolean).join(" · ");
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
  function switchProject(id,summary=""){
    const draft=state.chatDraft;
    reset();
    state.chatDraft=draft;
    project=id;
    projectSummary=summary;
    redraw();
    void loadChat();
  }
  function switchPublic(id,label,registered=false){
    const draft=state.chatDraft,previous=project,summary=projectSummary;
    reset();
    project=previous;projectSummary=summary;
    external=registered;publicID=id;publicLabel=label;
    state.chatDraft=draft;
    redraw();
    void loadChat();
  }
  async function comfyAccess(){
    if(projectDialog)return;
    const {element,button}=ui,base=scope,id=comfyID;
    const dialog=projectDialog=element("dialog","cw-project-dialog cw-panel");
    const title=element("h3","cw-side-heading",id?"ComfyUI 任务":"本机 ComfyUI");
    dialog.setAttribute("aria-label",title.textContent);
    const status=element("p","cw-status");
    status.setAttribute("role","status");
    const body=element("div","cw-shared-role"),close=button("关闭","quiet",()=>dialog.close());
    const actions=element("div","cw-tools",close);
    dialog.append(title,body,status,actions);
    host.panel.closest(".cw").append(dialog);
    dialog.addEventListener("close",()=>{dialog.remove();if(projectDialog===dialog)projectDialog=null;},{once:true});
    dialog.showModal();
    function switchComfy(token,label){
      const draft=state.chatDraft,previous=project,summary=projectSummary;
      reset();
      project=previous;projectSummary=summary;
      comfyID=token;comfyLabel=label;
      state.chatDraft=draft;
      redraw();
      void loadChat();
    }
    if(id){
      const stop=button("关闭授权","quiet",async()=>{
        try{
          await api("chat/comfy",{action:"revoke",comfy:id});
          if(comfyID===id){comfyID="";switchComfy("","");}
        }catch(e){status.textContent=e.message;}
      });
      actions.prepend(stop);
      body.append(element("p","",comfyLabel));
      status.textContent="关闭授权后，后端仍会执行已提交的任务。";
      try{
        const jobs=await api("chat/comfy",query("jobs"));
        if(!dialog.open||scope!==base)return;
        const labels={submitted:"已提交",unknown:"待核对",not_accepted:"未受理",not_started:"未提交",completed:"已完成",failed:"失败",cancelled:"已取消",in_progress:"运行中",pending:"排队中"};
        for(const job of jobs)body.append(element("div","readonly",
          element("div","",job.workflow+" · "+(labels[job.state]||job.state)+" · "+ui.prettyTime(job.started)),
          element("div","","任务编号 "+job.task_id)));
        body.append(element("p","",jobs.length?"这里显示上次记录。可在聊天中指定编号查询进度、请求取消或导出。":"当前授权下暂无任务。"));
      }catch(e){status.textContent=e.message;}
      return;
    }
    const port=element("input"),dir=element("input"),music=element("input");
    music.type="checkbox";
    const folder=element("label","cw-field",element("span","","工作流目录"),dir);
    port.type="number";port.min="1";port.max="65535";port.required=true;port.value="8188";
    dir.placeholder="留空使用内置模板";
    const rows=element("div","cw-shared-role");
    body.append(element("label","cw-field",element("span","","本机端口 127.0.0.1"),port),element("div","cw-project-rights",element("label","",music,"YuE 作曲")),folder,rows);
    const selected=new Map();
    let stamp="",generation=0;
    const options=()=>({port:Number(port.value),music:music.checked,directory:music.checked?"":dir.value.trim()});
    const grant=button("允许所选工作流","primary",async()=>{
      if(!selected.size||!stamp||base!==scope)return;
      grant.disabled=inspect.disabled=music.disabled=port.disabled=dir.disabled=true;
      rows.querySelectorAll("input").forEach(el=>el.disabled=true);
      try{
        const result=await api("chat/comfy",query("grant",{...options(),stamp,selected:[...selected.keys()]}));
        if(!dialog.open||scope!==base){await api("chat/comfy",{action:"revoke",comfy:result.comfy});return;}
        switchComfy(result.comfy,"127.0.0.1:"+port.value+" · "+[...selected.values()].join("、"));
      }catch(e){invalidate();status.textContent=e.message;music.disabled=port.disabled=dir.disabled=false;}
    });
    function invalidate(){
      generation++;stamp="";selected.clear();rows.replaceChildren();grant.disabled=true;inspect.disabled=false;
      folder.hidden=music.checked;
      status.textContent=music.checked?"请核对本机 YuE2 进程，分别允许原创或翻唱。翻唱须先允许项目读取，提交时会复制指定的 PCM16 WAV 到本机后端。导出 FLAC 需允许新建并安装 FFmpeg。":"仅选择可信的本机服务和工作流。模型可查看参数、提交任务、查询和请求取消。"+(project?"成品仅在允许新建时可另存到项目。":"如需保存成品，请先到「项目文件」授权新建。");
    }
    const inspect=button("核对工作流","quiet",async()=>{
      if(!port.reportValidity())return;
      invalidate();
      const step=generation;
      inspect.disabled=true;
      try{
        const data=await api("chat/comfy",query("inspect",options()));
        if(!dialog.open||scope!==base||generation!==step)return;
        const {tool,backend,workflows}=data.info;
        stamp=data.stamp;
        rows.append(element("details","readonly",element("summary","","进程 "+backend.PID+" · 工具 "+tool.version),
          element("div","",tool.directory),element("div","","清单 SHA-256 · "+tool.descriptor)));
        for(const w of workflows){
          const box=element("input");
          box.type="checkbox";
          box.onchange=()=>{if(box.checked)selected.set(w.id,w.label);else selected.delete(w.id);grant.disabled=!selected.size;};
          const details=element("details","readonly",element("summary","",w.id+" · 参数与指纹"),
            element("div","","ComfyUI "+w.comfyui_version+" · "+w.fingerprint));
          for(const p of w.parameters)details.append(element("div","",p.label+" ("+p.id+") · "+p.kind+(p.required?" · 必填":"")+(p.enum?.length?" · "+p.enum.join("、"):"")+(p.minimum!=null?" · 最小 "+p.minimum:"")+(p.maximum!=null?" · 最大 "+p.maximum:"")+(p.max_length?" · 最长 "+p.max_length:"")));
          rows.append(element("div","cw-project-rights",element("label","",box,w.label+" · "+(w.output_kind==="audio"?"音乐":w.output_kind==="video"?"视频":"图片"))),details);
        }
      }catch(e){if(step===generation)status.textContent=e.message;}
      finally{if(step===generation)inspect.disabled=false;}
    });
    music.onchange=port.oninput=dir.oninput=invalidate;
    actions.prepend(inspect,grant);
    invalidate();
  }
  async function publicAccess(){
    if(projectDialog)return;
    if(publicID){
      const id=publicID;
      try{
        await api("chat/public",{action:"revoke",public:id});
        if(publicID===id){publicID="";switchPublic("","");}
      }catch(e){host.error("chat-history",e.message);redraw();}
      return;
    }
    const {element,button}=ui;
    const dialog=projectDialog=element("dialog","cw-project-dialog cw-panel");
    const title=element("h3","cw-side-heading","联网工具");
    dialog.setAttribute("aria-label","联网工具授权");
    const status=element("p","cw-status","正在查找公开读取工具…");
    status.setAttribute("role","status");
    const close=button("取消","quiet",()=>dialog.close());
    const actions=element("div","cw-tools",close),body=element("div","cw-shared-role");
    dialog.append(title,body,status,actions);
    host.panel.closest(".cw").append(dialog);
    dialog.addEventListener("close",()=>{dialog.remove();if(projectDialog===dialog)projectDialog=null;},{once:true});
    dialog.showModal();
    const base=scope;
    let registered=false;
    const choose=button("已登记的外部工具","quiet",()=>{
      registered=true;
      title.textContent="已登记的外部工具";
      status.className="cw-status";
      body.replaceChildren();
      const config=element("input"),rows=element("div","cw-shared-role");
      config.placeholder="services.json 的本机完整路径";
      config.autocomplete="off";
      const selected=new Map();
      let token="",busy=false;
      const inspect=button("核对登记文件","quiet",()=>load());
      const grant=button("允许所选工具","primary",async()=>{
        if(busy||!token||!selected.size||scope!==base)return;
        lock(true);
        try{
          const v=await api("chat/public",query("external-grant",{review:token,selected:[...selected.keys()]}));
          if(!dialog.open||scope!==base){await api("chat/public",{action:"revoke",public:v.public});return;}
          switchPublic(v.public,[...selected.values()].join("、"),true);
        }catch(e){status.textContent=e.message;lock(false);}
      });
      function lock(value){
        busy=value;
        config.disabled=inspect.disabled=value;
        grant.disabled=value||!token||!selected.size;
        rows.querySelectorAll("input,button").forEach(el=>el.disabled=value);
      }
      function clear(){
        token="";selected.clear();rows.replaceChildren();lock(false);
        status.textContent="核对文件只读取本地登记。点击读取 MCP 目录时会连接所选服务。";
      }
      async function load(server){
        if(busy||scope!==base)return;
        if(!server)clear();
        lock(true);
        status.textContent=server?"正在读取所选服务目录…":"正在核对工具和登记文件…";
        try{
          const req=server?query("external-page",{review:token,server}):query("external-inspect",{config:config.value.trim().replace(/^"|"$/g,"")});
          const {review,info}=await api("chat/public",req);
          if(!dialog.open||scope!==base)return;
          token=review;
          const pkg=info.program;
          rows.replaceChildren(element("details","readonly",element("summary","","外部工具连接 "+pkg.version+" · 核对来源"),
            element("div","",pkg.directory),element("div","","工具清单 SHA-256 · "+pkg.descriptor),
            element("div","","登记文件 SHA-256 · "+info.digest)));
          for(const v of info.entries||[]){
            const name=v.server?v.server+" / "+v.name:v.name;
            const box=element("input");
            box.type="checkbox";box.checked=selected.has(v.id);
            box.onchange=()=>{
              if(box.checked)selected.set(v.id,name);else selected.delete(v.id);
              grant.disabled=!selected.size;
            };
            const kind=v.server?"HTTP MCP":v.action==="start"?(v.can_cancel?"异步任务，可请求取消":"异步任务"):"HTTP";
            rows.append(element("div","cw-project-rights",element("label","",box,name+" · "+kind)),
              element("details","readonly",element("summary","","工具说明与参数"),
                element("div","",v.description||"无说明"),element("pre","",JSON.stringify(v.input_schema,null,2))));
          }
          for(const srv of info.servers||[]){
            const name=srv.id;
            if(srv.more)rows.append(button((srv.loaded?"读取下一页 · ":"读取 MCP 目录 · ")+name,"quiet",()=>load(name)));
            else rows.append(element("p","","已读完 MCP 目录 · "+name));
          }
          status.textContent="仅勾选可信工具。参数会发给服务，返回文本交给当前 AI，调用可能产生费用或改变外部数据。"+(project||readCache?"本会话同时允许访问"+[project?"项目文件":"",readCache?"本机作品":""].filter(Boolean).join("和")+"。":"");
        }catch(e){status.textContent=e.message;}
        finally{lock(false);}
      }
      config.oninput=clear;
      body.append(element("label","cw-field",element("span","","登记文件"),config),rows);
      const back=button("公开联网","quiet",()=>{dialog.addEventListener("close",()=>void publicAccess(),{once:true});dialog.close();});
      actions.replaceChildren(back,inspect,grant,close);
      clear();config.focus();
    });
    actions.prepend(choose);
    try{
      const info=await api("chat/public",query("inspect"));
      if(registered||!dialog.open||scope!==base)return;
      const selected=new Map();
      const grant=button("开启联网","primary",async()=>{
        if(scope!==base||!selected.size||grant.disabled)return;
        grant.disabled=close.disabled=true;
        try{
          const readers=Object.fromEntries([...selected].map(([key])=>[key,info[key]]));
          const result=await api("chat/public",query("grant",{readers}));
          if(!dialog.open||scope!==base){await api("chat/public",{action:"revoke",public:result.public});return;}
          switchPublic(result.public,[...selected.values()].join("、"));
        }catch(e){status.textContent=e.message;grant.disabled=!selected.size;close.disabled=false;}
      });
      grant.disabled=true;
      for(const [key,label] of [["web","网络搜索、网页和订阅源"],["share","公开分享链接"]]){
        const pkg=info[key];
        if(!pkg?.descriptor)continue;
        const enable=element("input");
        enable.type="checkbox";
        enable.addEventListener("change",()=>{
          if(enable.checked)selected.set(key,label);else selected.delete(key);
          grant.disabled=!selected.size||close.disabled;
        });
        body.append(element("div","cw-project-rights",element("label","",enable,"信任并允许"+label)),
          element("details","readonly",element("summary","",label+" "+pkg.version+" · 核对来源"),
            element("div","",pkg.directory),element("div","","工具清单 SHA-256 · "+pkg.descriptor),
            element("div","","Python 清单 SHA-256 · "+pkg.python_sha256)));
      }
      const local=[project?"项目文件":"",readCache?"本机作品":""].filter(Boolean);
      status.textContent="当前模型可向公网发送网址或搜索词，读取结果会交给模型。请勿输入隐私信息。使用单独的聊天记录，退出后需重新授权。"+
        (local.length?"本会话也允许访问"+local.join("和")+"，请确认可以同时联网。":"");
      actions.prepend(grant);
    }catch(e){if(!registered){status.textContent=e.message;status.className="cw-status error";}}
  }
  async function projectAccess(){
    if(projectDialog)return;
    const {element,button}=ui;
    const dialog=projectDialog=element("dialog","cw-project-dialog cw-panel");
    const title=element("h3","cw-side-heading","项目文件");
    dialog.setAttribute("aria-label","项目文件授权");
    const status=element("p","cw-status","正在检查项目开发工具…");
    status.setAttribute("role","status");
    const close=button("取消","quiet",()=>dialog.close());
    const actions=element("div","cw-tools",close);
    const body=element("div","cw-shared-role");
    dialog.append(title,body,status,actions);
    host.panel.closest(".cw").append(dialog);
    dialog.addEventListener("close",()=>{dialog.remove();if(projectDialog===dialog)projectDialog=null;},{once:true});
    dialog.showModal();
    let busy=false;
    dialog.addEventListener("cancel",e=>{if(busy)e.preventDefault();});
    const error=e=>{status.className="cw-status error";status.textContent=e.message;};
    const run=async fn=>{
      if(busy||!dialog.open)return;
      busy=true;
      actions.querySelectorAll("button").forEach(b=>b.disabled=true);
      try{await fn();}catch(e){error(e);}
      finally{busy=false;actions.querySelectorAll("button").forEach(b=>b.disabled=false);}
    };
    const records=button("操作记录","quiet",()=>run(async()=>{
      const rows=element("div","cw-shared-role");
      const back=button("关闭","quiet",()=>dialog.close());
      const more=button("更早记录","quiet",()=>run(load));
      let before="";
      async function load(){
        const data=await api("chat/project",query("records",{before}));
        if(!dialog.open)return;
        const names={server_mkdir:"新建目录",server_write:"新建文件",server_edit:"编辑文件",server_copy:"复制文件",server_move:"移动文件",server_rename:"重命名",server_delete:"回收文件",server_restore:"恢复文件"};
        for(const item of data.items||[]){
          const stateLabel={completed:"已完成",pending:"待核对",partial:"部分完成",failed:"失败",rejected:"已拒绝",cancelled:"已取消"}[item.state]||"待核对";
          const directoryNames={server_copy:"复制目录",server_rename:"目录改名",server_move:"移动目录",server_delete:"回收目录",server_restore:"恢复目录"};
          const label=item.probe?"核对进度（复制续传请用原编号）":item.directory?directoryNames[item.operation]:names[item.operation];
          const details=element("details","readonly",element("summary","",label+" · "+item.path+" · "+stateLabel),
            element("p","",ui.prettyTime(item.time)+(item.source?" · 来源 "+item.source:"")),
            element("p","","任务编号 "+item.task));
          if(item.progress)details.append(element("p","","本次核对 "+item.progress.processed+" / "+item.progress.total+(item.progress.unit==="entries"?" 项":" 字节")));
          if(item.directory)details.append(element("p","","清单 "+item.directory.entries+" 项"+(item.directory.recursive?" · 含子项":" · 空目录")));
          if(item.error)details.append(element("p","",item.error));
          if(item.sha256)details.append(element("p","","SHA-256 "+item.sha256));
          if(item.operation==="server_delete")details.append(element("p","","回收成功时，任务编号即恢复编号。会话编号 "+item.grant+"。撤权后可按 README.md 核对副本。"));
          if(item.cleared)details.append(element("p","","暂存已清理"));
          else if(item.grant!==data.live&&item.stage===item.task&&!data.closed?.[item.stage]&&!item.probe&&["partial","pending"].includes(item.state)){
            const review=button("核对撤权暂存","quiet",()=>run(async()=>{
              const inspect=confirmation=>api("chat/project",query("review-staging",{staged_task:item.task,confirmation}));
              const preview=await inspect("");
              if(!dialog.open||!preview.confirmation||!window.confirm("清理 "+item.path+" 的 "+preview.bytes+" 字节私有暂存？原项目文件保持不变。"))return;
              const result=await inspect(preview.confirmation);
              if(result.removed){review.disabled=true;review.textContent="暂存已清理";}
            }));
            details.append(review);
          }
          rows.append(details);
        }
        before=data.before;
        more.hidden=!before;
      }
      await load();
      if(!dialog.open)return;
      title.textContent="项目操作记录";
      body.replaceChildren(rows);
      status.textContent=rows.childElementCount?"仅显示本次登录下的写入记录。待核对的任务请先检查原文件，勿重复提交。":"当前登录还没有项目写入记录。";
      status.className="cw-status";
      actions.replaceChildren(more,back);
    }));
    actions.prepend(records);
    function revoke(id){
      return button("撤销授权","quiet",()=>run(async()=>{
        await api("chat/project",{action:"revoke",project:id});
        if(dialog.open)switchProject("");
      }));
    }
    const rights=[["list","列出目录"],["read","读取文件"],["search","搜索"],["mkdir","新建目录"],
      ["create","新建文件"],["edit","编辑文件"],["copy_file","复制文件"],["rename_file","重命名"],["move_file","移动文件"],["delete_file","回收文件"],["restore_file","恢复文件"],
      ["copy_directory","复制目录"],["rename_directory","目录改名"],["move_directory","移动目录"],["delete_directory","回收目录"],["restore_directory","恢复目录"],["recursive","允许处理非空目录及其内容"]];
    function savedSummary(info){
      const labels=rights.filter(([key])=>info.operations?.includes(key)).map(([,label])=>label);
      return element("div","readonly",element("strong","","上次授权 · 项目工具 "+info.version),
        element("div","",info.directory),element("div","",labels.join("、")));
    }
    async function reviewSaved(message){
      const initial=message;
      try{
        const info=await api("chat/project",query("saved"));
        if(!dialog.open)return;
        if(info.previous){
          if(!project){
            body.prepend(savedSummary(info));
            actions.prepend(revoke(info.previous));
          }
          if(info.reason)message=info.reason+"。请重新核对后授权。";
        }else if(project)message="本次授权已撤销或已被替换，请退出项目会话。";
      }catch(e){message=e.message;}
      if(!dialog.open||!body.isConnected)return;
      if(project&&message===initial)status.textContent=message;
      else error(Error(message));
    }
    if(project){
      body.append(element("div","readonly",projectSummary));
      actions.prepend(button("退出项目会话","primary",()=>switchProject("")),revoke(project));
      await reviewSaved("退出后回到普通会话。撤销会停止后续项目调用，保留已完成的文件和本机记录。");
      return;
    }
    if(!scope){await reviewSaved("请先核对 AI 来源。仍可查看本次登录的操作记录和撤销已保存的授权。");return;}
    records.disabled=true;
    try{
      let info;
      try{info=await api("chat/project",query("inspect"));}
      catch(e){await reviewSaved(e.message);return;}
      if(!dialog.open)return;
      if(info.previous)body.append(savedSummary(info));
      const tool=info.approval;
      const path=element("input");
      path.type="text";
      path.placeholder="例如 D:\\创作\\本期项目";
      path.autocomplete="off";
      path.setAttribute("aria-label","项目目录");
      path.value=info.directory||"";
      const field=(name,control)=>element("div","cw-field",element("span","",name),control);
      const options=element("div","cw-project-rights");
      const mediaNames={image:"图片分析",audio:"WAV 听辨",transcribe:"服务端语音转写"};
      const mediaLabels=approval=>Object.entries(mediaNames).filter(([key])=>approval?.[key]).map(([,label])=>label);
      const rvcLabel=v=>(v.mode==="convert"?"换声 ":"分离 ")+v.id;
      const summary=(directory,ops,docs,audio,output,asr,tts,media,voice,rvc)=>directory+" · "+rights.filter(([key])=>ops.includes(key)).map(([,label])=>label).concat(docs?["文档查读"]:[],audio?["音频剪辑"]:[],output?["文档另存"]:[],asr?["本机语音转写"]:[],tts?["audio.cpp 合成"]:[],mediaLabels(media),voice?["登记声线 "+voice.voice_ids.split(",").join("、")]:[],(rvc?.selected||[]).map(rvcLabel)).join("、");
      const selected=()=>Array.from(options.querySelectorAll("input:checked"),i=>i.value);
      for(const [key,label] of rights){
        const box=element("input");
        box.type="checkbox";box.value=key;
        box.checked=(info.operations||["list","read","search"]).includes(key);
        options.append(element("label","",box,label));
      }
      body.append(element("p","muted","仅授权当前账号和当前 AI 会话。所选文件内容可能发送给当前模型，允许写入后会直接修改项目。"),
        field("项目目录",path),field("允许的操作",options),
        element("p","muted","目录操作需要列出目录和读取文件权限。默认只处理空目录。回收和恢复须在同一项目授权内进行。"),
        field("项目工具 "+tool.version,element("div","readonly",tool.program,element("br"),"SHA-256 "+tool.sha256)));
      const {document:doc,audio}=info;
      const extra=(pkg,name,title,required,hint)=>{
        if(!pkg)return null;
        const enable=element("input");
        enable.type="checkbox";
        const update=()=>{
          enable.disabled=!required.every(key=>selected().includes(key));
          if(enable.disabled)enable.checked=false;
        };
        update();
        options.addEventListener("change",update);
        path.addEventListener("input",()=>{enable.checked=false;update();});
        const program=element("details","readonly",element("summary","",name+" "+pkg.version+" · 核对工具与运行环境"),
          element("div","",pkg.directory),element("div","","工具清单 SHA-256 · "+pkg.descriptor),
          element("div","","Python 清单 SHA-256 · "+pkg.python_sha256));
        body.append(field(title,element("div","cw-project-rights",
          element("label","",enable,"信任此版本的"+name+"，允许"+title))),
          element("p","muted",hint),program);
        return enable;
      };
      const kinds=["DOCX","XLSX",...(doc?.pdf?["PDF"]:[]),...(doc?.ocr?["图片与扫描件 OCR"]:[])];
      const enableDoc=extra(doc,"文档工坊","文档查读",["read"],"需允许读取文件。仅处理本目录文件副本，提取的文字会返回当前模型。支持 "+kinds.join("、")+"。");
      const enableOutput=element("input");
      if(doc){
        enableOutput.type="checkbox";
        const sync=()=>{
          const ops=selected();
          enableOutput.disabled=!ops.includes("read")||!ops.includes("create");
          if(enableOutput.disabled)enableOutput.checked=false;
        };
        sync();
        options.addEventListener("change",sync);
        path.addEventListener("input",()=>{enableOutput.checked=false;sync();});
        body.append(field("文档另存",element("div","cw-project-rights",element("label","",enableOutput,"信任此版本的文档工坊，允许另存新文件"))),
          element("p","muted","需允许读取和新建文件。可从文本生成 Word、另存标题字号修改版"+(doc.pdf?"、导出 PDF 和提取文字":"")+(doc.ocr?"、另存识别文字":"")+"。"));
      }
      const enableAudio=extra(audio,"音频工坊","音频剪辑",["read","create"],"需允许读取和新建文件。可裁剪 PCM WAV 或转为单声道，另存为新 WAV。剪辑操作只向模型返回成品信息。");
      const speechPermission=(synthesis)=>{
        if(!info.asr)return ()=>undefined;
        const label=synthesis?"合成语音":"本机语音转写";
        let approval=null;
        const toggle=element("input");
        toggle.type="checkbox";
        const source=element("input");
        source.type="text";
        source.setAttribute("aria-label",label+"的 audio.cpp 资源目录或 audio.json");
        source.placeholder="留空使用工具旁的 runtime/engine 和 models";
        source.value=(synthesis?info.tts_source:info.asr_source)||"";
        const review=element("div","readonly");
        const sync=()=>{
          toggle.disabled=!approval||!selected().includes(synthesis?"create":"read");
          if(toggle.disabled)toggle.checked=false;
        };
        const reset=()=>{approval=null;review.replaceChildren();sync();};
        const check=button(synthesis?"核对本机合成资源":"核对本机转写资源","quiet",()=>run(async()=>{
          reset();
          const chosen=source.value;
          status.textContent="正在核对引擎、运行库和模型…";
          const checked=await api("chat/project",query(synthesis?"inspect-tts":"inspect-asr",{resources:chosen.trim().replace(/^"|"$/g,"")}));
          if(!dialog.open||chosen!==source.value)return;
          approval=checked;
          review.append(element("div","","工具 "+checked.tool.version+" · "+checked.tool.directory),
            element("div","","清单 SHA-256 · "+checked.tool.descriptor),
            element("div","","引擎 · "+checked.engine),element("div","","引擎与依赖 SHA-256 · "+checked.engine_sha256),
            element("div","","模型 · "+checked.model),element("div","","模型 SHA-256 · "+checked.model_sha256));
          if(synthesis)review.append(element("div","","发音器 · "+checked.phonemizer),element("div","","发音器 SHA-256 · "+checked.phonemizer_sha256));
          status.textContent="核对资源后勾选"+label+"，再确认授权。";
          status.className="cw-status";
          sync();
        }));
        source.addEventListener("input",reset);
        path.addEventListener("input",()=>{toggle.checked=false;});
        options.addEventListener("change",sync);
        sync();
        body.append(field(label+" · 资源目录或 audio.json",source),
          element("p","muted",synthesis?"只需允许新建文件。使用本机 Kokoro 和 eSpeak NG 合成新 WAV，已有文件不会被覆盖。请将资源放在项目外。":"只需允许读取。项目内的 WAV 在本机转写，转写文字会交给当前 AI。请将引擎和模型放在项目目录外。"),
          check,review,field(label,element("div","cw-project-rights",element("label","",toggle,"信任已核对的工具和资源，允许"+label))));
        return ()=>toggle.checked?approval:undefined;
      };
      const transcript=speechPermission(false),synthesis=speechPermission(true);
      const voicePermission=(rvc=false)=>{
        if(!(rvc?info.rvc:info.voice))return ()=>undefined;
        const previous=rvc?info.rvc_previous:info.voice_previous;
        const ready=()=>selected().includes("create")&&(!rvc||selected().includes("read"));
        let choices=[];
        const source=element("input"),review=element("div","cw-shared-role");
        source.type="text";source.autocomplete="off";
        source.value=previous?.source||"";
        source.placeholder=rvc?"填写项目外的 rvc.json 完整路径":"填写工具已登记的 JSON 完整路径";
        source.setAttribute("aria-label",rvc?"RVC 配置文件":"GPT-SoVITS 声线登记文件");
        let approved;
        function sync(){
          for(const box of review.querySelectorAll("input")){
            box.disabled=!ready();
            if(box.disabled)box.checked=false;
          }
        }
        function clear(){
          approved=undefined;
          review.replaceChildren();
        }
        source.addEventListener("input",clear);
        path.addEventListener("input",clear);
        options.addEventListener("change",sync);
        const check=button(rvc?"核对 RVC 资源":"核对登记声线","quiet",()=>run(async()=>{
          clear();
          const chosen=source.value,projectPath=path.value;
          status.textContent=rvc?"正在核对换声与分离模型…":"正在核对声线、权重和参考文件…";
          const data=await api("chat/project",query(rvc?"inspect-rvc":"inspect-voice",{resources:chosen.trim().replace(/^"|"$/g,"")}));
          if(!dialog.open||chosen!==source.value||projectPath!==path.value)return;
          approved=data.approval;
          review.append(element("div","readonly",rvc?"RVC · "+data.project:"GPT-SoVITS v2 · "+data.device+" · "+data.project),
            element("details","readonly",element("summary","","核对程序和登记摘要"),
              element("div","","工具 "+approved.tool.version+" · "+approved.tool.directory),
              element("div","","工具清单 SHA-256 · "+approved.tool.descriptor),
              element("div","",rvc?"分离模型目录 · "+(data.separation||"未配置"):"运行器 · "+data.runner),
              element("div","","Python · "+data.python+" · SHA-256 "+approved.python_sha256),
              element("div","","登记文件 · "+approved.source+" · SHA-256 "+approved.config_sha256)));
          if(rvc){
            choices=data.choices;
            choices.forEach((v,i)=>{
              const box=element("input");
              box.type="checkbox";box.value=String(i);
              const detail=v.mode==="convert"?" · 说话人 "+v.speaker_id+(v.has_index?" · 已有索引":" · 无索引"):"";
              review.append(element("div","cw-project-rights",element("label","",box,"允许"+rvcLabel(v)+detail)),
                element("details","readonly",element("summary","","核对版本"),
                  element("div","","资源版本 · "+v.version),element("div","","程序入口 SHA-256 · "+v.engine_sha256)));
            });
            if(data.unavailable?.length)review.append(element("p","muted","未就绪 · "+data.unavailable.join("、")));
          }else for(const v of data.voices){
            const box=element("input");
            box.type="checkbox";box.value=v.voice_id;
            review.append(element("div","cw-project-rights",element("label","",box,"允许 "+v.label+" · "+v.voice_id)),
              element("div","readonly",v.text_language+" · 语速 "+v.speed_min+" 至 "+v.speed_max));
          }
          sync();
          status.className="cw-status";
          status.textContent=rvc?"请允许读取和新建文件，只勾选有权使用的声线或分离模型。":"请允许新建文件，只勾选你有权使用的声线。";
        }));
        if(rvc){
          body.append(field("RVC 换声与人声分离",source),
            element("p","muted","需允许读取和新建文件。请将可信程序、模型和配置放在项目外。只处理获准的项目素材，分离结果按轨另存 WAV，不会自动发送。"),
            check,review);
          if(previous)body.append(element("p","muted","上次允许"+previous.selected.map(rvcLabel).join("、")+"。新授权请重新勾选。"));
          return ()=>{
            if(!approved||!ready())return;
            const chosen=Array.from(review.querySelectorAll("input:checked"),box=>choices[Number(box.value)]);
            if(chosen.length)return {...approved,selected:chosen};
          };
        }
        body.append(field("登记声线合成 · GPT-SoVITS",source),
          element("p","muted","需允许新建文件。合成时会运行登记的本机程序，请使用可信资源并放在项目外。AI 能看到已选声线编号、语言和语速范围。只另存新 WAV，不会自动发送。"),
          check,review);
        if(info.voice_previous)body.append(element("p","muted","上次允许的声线编号为 "+info.voice_previous.voice_ids.split(",").join("、")+"。新授权请重新勾选。"));
        return ()=>{
          if(!approved||!selected().includes("create"))return;
          const ids=Array.from(review.querySelectorAll("input:checked"),box=>box.value);
          if(ids.length)return {...approved,voice_ids:ids.join(",")};
        };
      };
      const voice=voicePermission(),rvc=voicePermission(true);
      const mediaPermission=()=>{
        if(!info.media)return ()=>undefined;
        const source=element("input"),review=element("div","cw-shared-role");
        source.type="text";source.autocomplete="off";
        source.value=info.media_previous?.source||"";
        source.placeholder="填写项目外的模型服务 JSON 完整路径";
        source.setAttribute("aria-label","媒体理解服务配置文件");
        let approved;
        function sync(){
          for(const el of review.querySelectorAll("input")){
            el.disabled=!selected().includes("read");
            if(el.disabled)el.checked=false;
          }
        }
        function clear(){
          approved=undefined;
          review.replaceChildren();
        }
        source.addEventListener("input",clear);
        path.addEventListener("input",clear);
        options.addEventListener("change",sync);
        const check=button("核对媒体服务","quiet",()=>run(async()=>{
          clear();
          const chosen=source.value,projectPath=path.value;
          status.textContent="正在读取本机服务配置…";
          const data=await api("chat/project",query("inspect-media",{resources:chosen.trim().replace(/^"|"$/g,"")}));
          if(!dialog.open||chosen!==source.value||projectPath!==path.value)return;
          approved=data.approval;
          const pkg=approved.tool;
          review.append(element("details","readonly",element("summary","","核对工具和配置摘要"),
            element("div","","工具 "+pkg.version+" · "+pkg.directory),
            element("div","","工具清单 SHA-256 · "+pkg.descriptor),
            element("div","","Python 清单 SHA-256 · "+pkg.python_sha256),
            element("div","","配置 SHA-256 · "+approved.config_sha256)));
          for(const service of data.services){
            const box=element("input");
            box.type="checkbox";box.value=service.mode;
            review.append(element("div","cw-project-rights",element("label","",box,"允许"+mediaNames[service.mode])),
              element("div","readonly",service.origin+" · "+service.model));
          }
          sync();
          status.className="cw-status";
          status.textContent="请核对服务和模型，只勾选允许发送的素材用途。更换配置需重新核对。";
        }));
        body.append(field("媒体理解 · 模型服务配置",source),
          element("p","muted","需允许读取文件。指定素材和提示词会发送到勾选的模型服务，可能计费。分析结果交给当前聊天 AI。只在本机转写时，请使用 audio.cpp 的本机语音转写权限。"),
          check,review);
        if(info.media_previous)body.append(element("p","muted","上次允许"+mediaLabels(info.media_previous).join("、")+"。继续上次会话会沿用原授权，新授权请重新勾选。"));
        return ()=>{
          if(!approved||!selected().includes("read"))return;
          const modes=Array.from(review.querySelectorAll("input:checked"),el=>el.value);
          if(modes.length)return {...approved,...Object.fromEntries(modes.map(key=>[key,true]))};
        };
      };
      const media=mediaPermission();
      const invalid=[["rvc","RVC"],["voice","登记声线"],["media","媒体服务"],["document","文档工坊"],
        ["audio","音频工坊"],["asr","语音转写"],["tts","语音合成"]].filter(([key])=>info[key+"_changed"]).map(([,label])=>label);
      const changed=info.reason||invalid.length;
      if(changed){
        status.className="cw-status error";
        status.textContent=(info.reason||invalid.join("、")+"已变化或不可用")+"。请核对目录、权限和工具后重新授权。";
      }else{
        status.textContent=(info.replacement&&!info.previous?"其他会话已有项目授权。":"")+"新授权会替换本工作台上次的项目授权，使用单独的聊天记录。";
      }
      const grant=button("确认授权","primary",()=>run(async()=>{
        const directory=path.value.trim().replace(/^"|"$/g,""),operations=selected();
        if(!directory||!operations.length)throw Error("请填入项目目录并选择权限。");
        const useDocument=!!enableDoc?.checked&&operations.includes("read");
        const useOutput=!!doc&&enableOutput.checked&&operations.includes("read")&&operations.includes("create");
        const useAudio=!!enableAudio?.checked&&operations.includes("read")&&operations.includes("create");
        const useMedia=media(),useVoice=voice(),useRvc=rvc();
        const result=await api("chat/project",query("grant",{directory,operations,replacement:info.replacement,approval:tool,rvc:useRvc,voice:useVoice,media:useMedia,asr:transcript(),tts:synthesis(),document_output:useOutput?doc:undefined,audio:useAudio?audio:undefined,document:useDocument?doc:undefined}));
        if(dialog.open)switchProject(result.project,summary(directory,operations,useDocument,useAudio,useOutput,!!transcript(),!!synthesis(),useMedia,useVoice,useRvc));
      }));
      if(info.previous){
        const resume=button("继续上次会话","quiet",()=>switchProject(info.previous,summary(info.directory,info.operations,info.document_enabled,info.audio_enabled,info.document_output_enabled,info.asr_enabled,info.tts_enabled,info.media_previous,info.voice_previous,info.rvc_previous)));
        body.addEventListener("input",()=>resume.remove());
        path.addEventListener("input",()=>{
          for(const box of options.querySelectorAll("input"))box.checked=["list","read","search"].includes(box.value);
          options.dispatchEvent(new Event("change"));
        },{once:true});
        actions.prepend(revoke(info.previous));
        if(!changed)actions.prepend(resume);
      }
      actions.prepend(grant);
      path.focus();
    }catch(e){error(e);}finally{records.disabled=false;}
  }
  function overview(conversation,log,input,send){
    if(archive)return showArchive(conversation,log);
    const header=conversation.querySelector(".cw-chat-head");
    const linked=douyin?state.account?.state==="saved"&&!state.account.attempt_id:state.account.logged_in;
    if(!douyin)header.querySelector("button").disabled=!linked;
    const withComments=!douyin||state.account?.comments_enabled;
    const resources=!douyin?"本机视频、动态和评论":withComments?"本机作品和评论":"本机作品";
    header.querySelector("p").textContent=readCache?(douyin?resources:"按需查询"+resources):"创作协作 · 仅对话";
    const access=ui.button("读取本机作品","cw-auto-control",async()=>{
      const owner=douyin?"当前抖音账号":" UID "+state.account.mid+" ";
      const fields=!douyin?"标题、简介、动态正文、昵称和评论正文":withComments?"标题、简介、昵称和评论正文":"标题和简介";
      if(!readCache&&!confirm("允许当前会话查询"+owner+"的"+resources+"？\n相关"+fields+"会交给当前模型。仅查询本机快照，不会访问平台或执行写入。切换后使用单独的聊天记录。"))return;
      const draft=state.chatDraft;
      reset();
      state.chatDraft=draft;
      readCache=!readCache;
      redraw();
      await loadChat();
    });
    access.setAttribute("aria-pressed",String(readCache));
    access.disabled=!linked||!revision||!!active||!!project;
    const projectButton=ui.button("项目文件","cw-auto-control",projectAccess);
    projectButton.setAttribute("aria-pressed",String(!!project));
    projectButton.disabled=!project&&(!linked||!historyChecked||!!active||state.busy.has("chat-history"));
    projectButton.title=project?projectSummary:"单独授权当前账号访问项目目录";
    if(project)header.querySelector("p").textContent=readCache?"项目文件与"+resources:"项目文件 · 已授权";
    header.insertBefore(projectButton,header.lastElementChild);
    const internet=ui.button(publicID?(external?"关闭外部工具":"关闭联网"):"联网工具","cw-auto-control",publicAccess);
    internet.setAttribute("aria-pressed",String(!!publicID));
    internet.disabled=!publicID&&(!scope||!!active||state.busy.has("chat-history"));
    internet.title=publicID?publicLabel+" · 点击停用":"公开联网或已登记的外部工具";
    if(publicID)header.querySelector("p").textContent=[project?"项目文件":"",readCache?resources:"",external?"已允许外部工具":"已联网"].filter(Boolean).join(" · ");
    header.insertBefore(internet,header.lastElementChild);
    const comfy=ui.button(comfyID?"生成任务":"ComfyUI","cw-auto-control",comfyAccess);
    comfy.setAttribute("aria-pressed",String(!!comfyID));
    comfy.disabled=!comfyID&&(!!publicID||!scope||!!active||state.busy.has("chat-history"));
    comfy.title=publicID?"请先关闭联网":comfyID?comfyLabel+" · 查看任务或关闭授权":"核对本机 ComfyUI 工作流或 YuE 作曲";
    if(comfyID){
      internet.disabled=projectButton.disabled=access.disabled=true;
      internet.title=projectButton.title="请先在生成任务中关闭授权";
    }
    header.insertBefore(comfy,header.lastElementChild);
    access.title=project?"请先退出项目会话再切换作品读取权限":linked?"切换"+resources+"的只读权限":douyin?"请先登录抖音账号":"请先登录 B 站账号";
    const history=ui.button("历史会话","quiet",()=>void readArchive());
    history.disabled=!!active||(douyin&&(!state.account||!!state.account.attempt_id));
    header.insertBefore(history,header.lastElementChild);
    header.insertBefore(access,header.lastElementChild);
    if(!state.chat.length){
      const hint=!revision?"在「角色及设置」保存 AI 来源后即可聊天。":comfyID?"已允许 "+comfyLabel+"。可以查看工作流参数，或按任务编号查询进度。":external?"已允许 "+publicLabel+"。可查询参数、调用指定工具或查看已有任务。":publicID?"已允许"+publicLabel+"。请说明要查找的资料或提供公开链接。":project?"可以先问我能操作哪些文件，再按项目内的相对路径交代任务。":readCache?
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
