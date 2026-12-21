// Standalone transport for the same creator workbench shipped by the station.
// The app reads its own cache. Platform requests require explicit user actions.
(async () => {
  "use strict";
  const token = location.hash.slice(1) || sessionStorage.getItem("session");
  if (token) sessionStorage.setItem("session", token);
  history.replaceState(null, "", "/");
  const post = (path, body, signal) => fetch(path, {signal, method:"POST", credentials:"omit", headers:{"X-Workbench":token}, body});
  const root = document.getElementById("creator-workbench");
  const ready = document.getElementById("creator-startup-status");
  ready.textContent = "正在打开本机工作台…";
  const notice = document.createElement("p");
  notice.className = "cw-status error";
  notice.setAttribute("role", "alert");
  function report(text="") { notice.textContent=text; }
  async function watchWindow(response) {
    const marker = response.headers.get("X-Workbench-Window");
    if (!marker) return response.text();
    const reader = response.body.getReader();
    const title = document.title;
    document.title = title + " · " + marker;
    try { await reader.read(); }
    finally { document.title = title; }
    while (!(await reader.read()).done) {}
  }
  post("/session").then(watchWindow).catch(()=>{}).finally(()=>report("本机连接已断开，请重新打开工作台。"));

  async function api(path, data, signal) {
    const res=await post("/api/"+path,JSON.stringify(data),signal);
    if(!res.ok) throw Object.assign(Error((await res.text()).trim() || "本机连接失败，请重新打开工作台。"),{status:res.status});
    return res.json();
  }
  async function comments(file, {root="",sort="time",page=1,page_size=20}) {
    const query=new URLSearchParams({root,sort,page,size:page_size});
    const response=await post("/api/comments?"+query,file);
    if(!response.ok) throw Error((await response.text()).trim() || "读取评论失败。");
    return response.json();
  }

  let host, ui, assistant, tasks=[], selection=0, accountEpoch=0, initialAccount, syncing=false, libraryRequest=0;
  let catalogProgress=null, pauseCatalog=false;
  function newDynamics(){return {items:[],selected:"",cursor:"",busy:false,synced:false};}
  let dynamics=newDynamics();
  function dynamicWork(item,previous={}){
    const id=item.dynamic_id;
    const text=item.text||"";
    return Object.assign(previous,{id:"dynamic-"+id,dynamic:id,account:host.state.account.mid,
      scope:"account-"+host.state.account.revision,title:item.title==="动态 "+id&&text?text.slice(0,48):item.title,
      desc:text,published:item.published});
  }
  async function loadDynamics(sync=false,more=false,work=null){
    const view=dynamics,{state}=host;
    if(view.busy||!state.account.logged_in||more&&!view.cursor)return;
    if(sync&&hasEdits()){host.error("dynamics","请先保存审核修改，再刷新动态。");host.render();return;}
    if(sync&&!more&&!assistant.leaveDraft())return;
    view.busy=true;
    host.error("dynamics","");
    host.render();
    try{
      const result=await library({action:work?"detail":"works",kind:"dynamic",
        account_mid:state.account.mid,cache_mode:sync?"sync":"local",
        dynamic_id:work?.dynamic,cursor:more?view.cursor:undefined});
      if(view!==dynamics||result.account_mid!==state.account.mid)return;
      if(work){
        if(result.item.dynamic_id===work.dynamic){
          dynamicWork(result.item,work);
          work.gallery?.dispose();
          work.gallery=null;
          work.detailTime=result.synced_at;
          work.photos=(result.images||[]).filter(url=>url.startsWith("/api/local/"));
        }
      }else{
        const prior=new Map(view.items.map(item=>[item.dynamic,item]));
        view.items=(result.items||[]).map(item=>{
          const existing=prior.get(item.dynamic_id);
          return existing?.detailTime?existing:dynamicWork(item,existing);
        });
        view.cursor=result.next_cursor||"";
        view.synced=!result.not_synced;
        if(!view.items.some(item=>item.id===view.selected))view.selected=view.items[0]?.id||"";
        host.error("dynamics",result.sync_warning||"");
      }
    }catch(e){if(view===dynamics)host.error("dynamics",e);}
    finally{
      if(work)work.detailRead=true;
      view.busy=false;
      if(view===dynamics&&state.page==="works"&&!state.accountPage&&state.workTab==="dynamic"){
        host.render();
        await host.loadSelectedWork();
      }
    }
  }
  const picker=document.createElement("input");
  picker.type="file";
  picker.accept=".json,application/json";
  picker.id="pick";
  picker.hidden=true;
  picker.onchange=()=>{ openFile(picker.files[0]); picker.value=""; };
  document.ondragover=e=>e.preventDefault();
  document.ondrop=e=>{ e.preventDefault(); openFile(e.dataTransfer.files[0]); };

  async function openFile(file,demo=false) {
    if(!file) return;
    const seq=++selection;
    report();
    try {
      const data=await comments(file,{page_size:1});
      if(seq!==selection || !assistant.leaveDraft()) return;
      const {state}=host;
      const work={id:(demo?"demo-":"file-")+data.bvid,bvid:data.bvid, title:demo?"示例作品 · 海边日出":data.bvid, file,demo,
        published:data.synced_at,desc:"",scope:seq};
      state.works=[work,...state.works.filter(item=>item.id!==work.id)];
      state.workLoaded=true;
      state.workComplete=true;
      state.query="";
      state.workComments.clear();
      state.errors.clear();
      state.workTab="public";
      host.openWork(work.id);
    } catch(error) { if(seq===selection)report(error.message); }
  }

  function demoFile() {
    const comments=[
      {id:"101",time:1770451200,author:"风里有光",message:"开场那段海边日出是几点拍的？天色太漂亮了。",likes:26},
      {id:"102",time:1770451900,author:"山间放映室",message:"五点半到的机位，等了大概二十分钟。",likes:8,root:"101",parent:"101"},
      {id:"103",time:1770452500,author:"风里有光",message:"谢谢！下次也去试试。",likes:2,root:"101",parent:"102"},
      {id:"104",time:1770447600,author:"北岛",message:"最喜欢最后的长镜头，只留下海浪的声音。",likes:43},
      {id:"105",time:1770444000,author:"麦田",message:"想看一期调色过程。",likes:9}
    ];
    openFile(new Blob([JSON.stringify({version:1,application:"bilibili",bvid:"BV1DEMO00001",synced_at:1770453000,comments})]),true);
  }

  function sourceName(task) {return task.source==="station"?"工作站 AI":"独立 AI";}
  async function publishing(kind,data={},file) {
    const {mid,revision}=host.state.account;
    if(!mid)throw Error("请先在「账号与授权」连接 B 站账号。");
    const params=new URLSearchParams({mid,login:revision});
    if(file)params.set("name",file.name);
    const path="publishing/"+kind+"?"+params;
    const result=await (async()=>{
      if(!file)return api(path,data);
      const response=await post("/api/"+path,file);
      if(!response.ok)throw Error((await response.text()).trim()||"导入成片失败。");
      return response.json();
    })();
    if(host.state.account.revision!==revision)throw Error("账号已变化，请重新读取。");
    return result;
  }
  async function publicationRequest(url,options){
    const data=options.body?JSON.parse(options.body):null;
    const q=url.searchParams;
    switch(url.pathname){
      case "/api/local/apps/bilibili/publication-authorization":return publishing(data?"disable":"grant",data);
      case "/api/local/apps/bilibili/publication-oauth":return publishing("oauth",data);
      case "/api/local/works":return publishing("materials");
      case "/api/local/publications/creator-draft":
        return publishing("draft",{...data,key:host.state.publicationKey ||= crypto.randomUUID()});
      case "/api/local/publications/reconcile":return publishing("reconcile",data);
      case "/api/local/publications/review":
        return data?publishing("approve",data):publishing("review",{job_id:q.get("job_id"),app_id:q.get("app_id")});
      case "/api/local/publications":
        if(data){
          if(!["resume","cancel","status","share-bilibili"].includes(data.action))throw Error("请通过发布审核确认投稿。");
          return publishing(data.action,data);
        }
        return publishing("list",{app_id:q.get("app_id"),after:Number(q.get("after")),limit:Number(q.get("limit"))});
      default:throw Error("此功能尚未接入独立工作台。");
    }
  }
  async function request(path,options={}) {
    const url=new URL(path,location.origin);
    if(url.pathname==="/api/local/apps/bilibili/workbench" && options.body) {
      const data=JSON.parse(options.body);
      const work=data.kind==="dynamic"?dynamics.items.find(w=>w.dynamic===data.dynamic_id):host.state.works.find(w=>w.id===data.bvid);
      if(["comments","thread"].includes(data.action)){
        if(!work)throw Error("作品已变化，请重新选择。");
        if(work.file)return comments(work.file,data);
        if(work.account!==host.state.account.mid)throw Error("账号已变化，请重新选择。");
      }
      return library(data);
    }
    if(url.pathname==="/api/local/apps/bilibili/workbench/usage") {
      const day=url.searchParams.get("date");
      const all=await historyRows();
      const work=url.searchParams.get("work_id");
      const rows=all.filter(row=>(!work || (row.target.account && row.target.work===work)) &&
        (day==="all" || ui.dateKey.format(new Date(row.started))===day));
      return window.standaloneUsage(rows);
    }
    return publicationRequest(url,options);
  }
  function historyRows(){return api("generations",{account:host.state.account.mid||""});}
  function library(data){
    return api("library",{...data,revision:host.state.account.revision||""});
  }
  function account(next){
    const {state}=host;
    const changed=state.account.revision!==next.revision;
    if(changed){
      ++accountEpoch;
      dynamics=newDynamics();
      ++libraryRequest;
      catalogProgress=null;
      syncing=pauseCatalog=false;
      local.video.reset();
      state.publications=[];
      state.publicationTotalKnown=false;
      state.materials=[];
      state.draftTitle=state.draftBody=state.material=state.publicationKey="";
      state.draftJob=null;
      state.workTab="public";
      local.resetChat();
      ++interactionRead;
      state.automation=null;
      state.danmaku=null;
      state.commentSettingsSaved="";
      assistant.resetAccount();
      tasks=[];
      checkForms.clear();
      shelf=null;
      state.allDays=false;
      resetHistory();
      state.works=state.works.filter(item=>item.file);
      if(!host.currentWork())state.workID=state.works[0]?.id||"";
      state.workComments.clear();
      state.errors.clear();
      state.reviews.clear();
      state.reviewJobs.clear();
      state.groups=[];
      state.commentStatus.clear();
      state.expanded="";
      clearTimeout(roundTimer);
      ++roundRequest;
      state.reviewSelection.clear();
      state.fullReviewLists.clear();
      state.workFilter="";
      state.query="";
      state.workComplete=state.workLoaded=false;
    }
    state.account=next;
    assistant.showAccount();
    if(changed){
      host.render();
      if(next.logged_in){void loadLibrary(false);void loadInteraction();void host.loadPublications();}
    }
  }
  async function loadLibrary(sync,resume=false){
    const {state}=host;
    if(!state.account.logged_in||syncing)return;
    if(sync&&hasEdits()){report("请先保存审核修改，再刷新作品。");return;}
    if(sync)report();
    const ticket=accountEpoch, request=++libraryRequest;
    let cursor=resume?catalogProgress?.cursor:"start";
    if(sync){
      if(!cursor)return;
      if(!resume)catalogProgress=null;
      syncing=true;
      pauseCatalog=false;
      host.render();
    }
    try{
      let result;
      for(;;){
        result=await library({action:"works",kind:"video",cache_mode:sync?"sync":"local",
          account_mid:state.account.mid,catalog_step:sync?cursor:undefined});
        if(request!==libraryRequest||ticket!==accountEpoch||result.account_mid!==state.account.mid)return;
        catalogProgress=result.catalog_progress||null;
        if(!sync||!catalogProgress||result.catalog_error)break;
        cursor=catalogProgress.cursor;
        host.error("works","");
        host.render();
        if(pauseCatalog||hasEdits())return;
      }
      if(sync && !result.catalog_error)local.video.reset();
      const prior=new Map(state.works.map(work=>[work.id,work]));
      const works=(result.items||[]).map(item=>Object.assign(prior.get(item.id)||{},{
        id:item.id,bvid:item.id,title:item.title||item.id,desc:item.text,published:item.published,
        account:result.account_mid,scope:"account-"+state.account.revision,
        video:item.media+"video",cover:item.has_cover?item.media+"cover":""
      }));
      state.works=[...state.works.filter(work=>work.file),...works];
      state.workComplete=state.workLoaded=!result.not_synced;
      host.error("works",result.sync_warning||(result.not_synced&&!catalogProgress?"尚无作品缓存，点「刷新作品」从 B 站读取。":""));
      if(!host.currentWork()) state.workID=state.works[0]?.id||"";
    }catch(error){if(request===libraryRequest&&ticket===accountEpoch)host.error("works",error);}
    finally{
      if(sync&&request===libraryRequest)syncing=false;
      if(request===libraryRequest&&ticket===accountEpoch){
        host.render();
        if(state.page==="works"&&!state.accountPage)await host.loadSelectedWork();
      }
    }
  }
  function review(work,action,extra={}){
    const {state}=host;
    if(!currentItem(work)||!work.account||state.account.mid!==work.account)throw Error("账号或作品已变化。");
    return api("review",{action,work:work.id,account:work.account,login:state.account.revision,...extra});
  }
  async function beginReview(work,previous,resume){
    const args={previous:previous?.id||"",resume};
    const {job,proof,unknown}=await review(work,"preview",args);
    if(host.currentWork()!==work||host.state.page!=="works"||host.state.accountPage)return;
    if(!job.total&&job.unseen)throw Error("有 "+job.unseen+" 条评论缺图或尚未识别，请先识别图片。");
    if(!job.total&&unknown)throw Error("有 "+unknown+" 个楼层缺少作者信息，请先刷新评论。");
    if(job.total){
      const source=job.source==="station"?"工作站 AI":"独立 AI";
      if(!confirm("仅处理未回复且未忽略的主评论，跳过楼中楼。\n将按本机快照逐条生成 "+job.total+" 条待审草稿，保留已保存的草稿。\n"+
        source+" · "+job.model+" 将收到目标评论、主评论"+(work.dynamic?"、动态正文和已有的图片描述":"和已保存的号主备注"+(job.reading?"和作品解读文字":""))+"，可能产生费用。\n"+
        (job.unseen?"跳过 "+job.unseen+" 条缺图或尚未识别的评论。\n":"")+(unknown?"跳过 "+unknown+" 个作者不明的楼层。\n":"")+(work.dynamic?"草稿只保存到本机，发送前需逐条确认。继续吗？":"只保存到本机，不发送到平台。继续吗？")))return;
    }
    if(!assistant.leaveDraft())return;
    return review(work,"start",{...args,confirm:proof});
  }
  async function saveReview(work,rows){
    for(const row of rows){
      if(row.editor===row.draft)continue;
      if(!currentItem(work)||host.state.account.mid!==work.account)throw Error("账号或作品已变化。");
      const target={scope:"account",account:work.account,work:work.id,id:row.id};
      const saved=await api("draft",{target,save:{text:row.editor,revision:row.version}});
      row.draft=saved.text;
      row.version=saved.revision;
    }
  }
  let roundTimer,roundRequest=0;
  function delivery(action,extra={}){
    const {account}=host.state;
    return api("delivery",{account:account.mid,login:account.revision,action,...extra});
  }
  function currentItem(work){
    return (work.dynamic?dynamics.items:host.state.works).includes(work);
  }
  async function sendReview(work,rows,batch){
    const {state}=host;
    if(!currentItem(work)||work.account!==state.account.mid||rows.some(row=>row.draft!==row.editor))throw Error("请核对账号和已保存的修改。");
    if(hasEdits()||assistant.hasDraftChanges())throw Error("请先保存全部修改。");
    if(work.dynamic&&(batch||rows.length!==1))throw Error("动态回复请逐条确认发送。");
    const comment=!batch&&rows.length===1&&(rows[0].manual||work.dynamic)?rows[0].id:"";
    return approve(work,{work:work.id,batch,comment,drafts:rows.map(({id,version})=>({id,version}))});
  }
  async function approve(work,args){
    const {state}=host;
    const ticket=accountEpoch;
    if(!currentItem(work)||!work.account||work.account!==state.account.mid)throw Error("请重新选择本人作品。");
    const {proof,round}=await delivery("preview",args);
    const reaction=round.operation==="like"?"点赞":round.operation==="unlike"?"取消点赞":"";
    if(ticket!==accountEpoch||!currentItem(work))return;
    const {element,button}=ui;
    const dialog=element("dialog","cw-cleanup cw-cleanup-confirm");
    dialog.setAttribute("aria-label",reaction?"核对点赞操作":"核对发送内容");
    const back=button(reaction?"返回":"返回修改","",()=>dialog.close());
    back.autofocus=true;
    const items=element("div","cw-cleanup-results");
    for(const row of round.items){
      items.append(element("article","cw-comment",element("b","",row.author+" · 评论 "+row.id),
        element("p","",(row.text||"无文字评论")+(row.pictures?" · 含 "+row.pictures+" 张附件，请核对原评论":"")),reaction?null:element("p","cw-message-body","回复 · "+row.draft)));
    }
    dialog.append(element("h3","",reaction?"在 B 站为 "+round.items.length+" 条评论"+reaction+"？":"向 B 站发送 "+round.items.length+" 条公开回复？"),
      element("p","","UID "+work.account+" · "+work.title+" · "+(work.dynamic?"动态 "+work.dynamic:work.id)),items,
      element("p","muted",reaction?(args.comment?"提交前会复核原评论及点赞状态。":"包含本作品已同步的主评论和楼中楼。跳过含图、本人、已点赞、手动取消和状态不明的评论。"):round.direct?"只回复上面选中的评论。发送前会复核楼层，已有相同回复时跳过。":"发送前会复核原评论。取消回合只能停止尚未提交的回复。"),
      element("div","cw-tools",back,button(reaction?"确认"+reaction:"确认发送到 B 站","primary",()=>dialog.close("approve"))));
    root.append(dialog);
    const decision=new Promise(resolve=>dialog.addEventListener("close",()=>resolve(dialog.returnValue),{once:true}));
    dialog.showModal();
    const result=await decision;
    dialog.remove();
    if(result!=="approve"||ticket!==accountEpoch||!currentItem(work))return;
    const reply=await delivery("confirm",{...args,confirm:proof});
    if(ticket===accountEpoch)return reply.round;
  }
  async function react(work,row){
    const ticket=accountEpoch;
    const round=await approve(work,{work:work.id,operation:row?.liked?"unlike":"like",comment:row?.id||""});
    if(!round||!row)return round;
    while(ticket===accountEpoch){
      const {rounds}=await delivery("list");
      if(ticket!==accountEpoch)return;
      const current=rounds?.find(r=>r.id===round.id);
      if(!current)throw Error("请在「执行回合」核对点赞记录。");
      if(current.state!=="running"){
        host.reflectReactions(rounds);
        return current;
      }
      await new Promise(resolve=>setTimeout(resolve,650));
    }
  }
  const checkForms=new Map();
  function interactionChecks(group,row){
    const {element,button,prettyTime}=ui;
    const {state}=host,epoch=accountEpoch,key=group.id+"/"+row.id;
    const form=checkForms.get(key)||{note:"",busy:false,error:""};
    checkForms.set(key,form);
    const records=row.checks||[];
    const section=element("section","cw-comment-controls");
    const target=(group.danmaku?"弹幕 ":"评论 ")+row.id;
    section.setAttribute("aria-label","互动核对 · "+target);
    const entry=c=>element("p","",element("strong","",c.source==="platform"?"平台现状":"人工备注"),
      element("time","",prettyTime(c.time))," · "+c.text);
    if(records.length>2){
      const older=element("details","",element("summary","","更早的核对记录（"+(records.length-2)+"）"));
      for(const record of records.slice(0,-2))older.append(entry(record));
      section.append(older);
    }
    for(const record of records.slice(-2))section.append(entry(record));
    const note=element("textarea");
    note.rows=1;
    note.placeholder="填写核对备注，仅保存在本机";
    note.value=form.note;
    note.setAttribute("aria-label","核对备注");
    note.dataset.focusKey="interaction-note-"+key;
    const query=button("查询 B 站现状","quiet",()=>void submit("observe"));
    const save=button("保存备注","quiet",()=>void submit("note"));
    note.disabled=query.disabled=form.busy;
    save.disabled=form.busy||!form.note.trim();
    note.oninput=()=>{form.note=note.value;save.disabled=!form.note.trim();};
    const status=element("p","cw-status"+(form.error?" error":""),form.busy?"正在核对…":form.error);
    status.setAttribute("role","status");
    section.append(element("small","muted",target+" · 核对不会重发。查询结果和备注不改变原回执。"),
      element("div","cw-tools",query,note,save),status);
    async function submit(action){
      if(form.busy||epoch!==accountEpoch||!state.groups.includes(group))return;
      form.error="";
      form.busy=true;
      const payload={action,account:state.account.mid,login:state.account.revision,round:group.id,
        work:group.workID,id:row.id,count:records.length,note:action==="note"?form.note:""};
      host.render();
      try{
        await api("interaction-check",payload);
        if(epoch!==accountEpoch)return;
        if(action==="note")form.note="";
        await loadRounds();
      }catch(e){
        if(epoch!==accountEpoch)return;
        form.error=e.message;
        if(e.status===409)await loadRounds();
      }finally{
        form.busy=false;
        if(epoch===accountEpoch&&state.page==="rounds")host.render();
      }
    }
    return section;
  }

  let shelf=null,roundCount=20,taskCount=20;
  function resetHistory(){
    roundCount=taskCount=20;
  }
  async function locateSaved(target){
    const page=shelf,epoch=accountEpoch,{state}=host;
    const active=()=>shelf===page&&epoch===accountEpoch&&state.page==="rounds"&&!state.accountPage&&
      state.account.logged_in&&target.account===state.account.mid;
    if(!page||page.busy||!active())return;
    page.busy=true;
    page.error="";
    host.render();
    try{
      const result=await api("saved-replies",{account:target.account,login:state.account.revision,locate:target});
      await host.revealLocalComment(target,result,active);
    }catch(e){page.error=e.message;}
    finally{
      page.busy=false;
      if(active())host.render();
    }
  }
  async function showSaved(more=false){
    const {account}=host.state, epoch=accountEpoch;
    if(!more)shelf={items:[]};
    const page=shelf;
    if(!page||page.busy)return;
    page.busy=true;
    page.error="";
    host.render();
    try{
      const result=await api("saved-replies",{account:account.mid||"",login:account.revision||"",after:page.next||""});
      if(shelf!==page||epoch!==accountEpoch)return;
      page.items.push(...(result.items||[]));
      page.next=result.next;
    }catch(e){page.error=e.message;}
    finally{
      page.busy=false;
      if(page===shelf&&epoch===accountEpoch&&host.state.page==="rounds")host.render();
    }
  }
  async function loadRounds(){
    const {state}=host;
    const ticket=accountEpoch,request=++roundRequest;
    clearTimeout(roundTimer);
    try{
      const [items,book]=await Promise.all([historyRows(),state.account.logged_in?delivery("list"):{}]);
      if(ticket!==accountEpoch||request!==roundRequest)return;
      tasks=items;
      host.reflectReactions(book.rounds||[]);
      state.groups=(book.rounds||[])
        .map(r=>({...r,manual:!r.automatic,workID:r.work,start:r.started,comments:r.items.map(item=>({...item,danmaku:!!r.danmaku,time:r.danmaku?new Date(item.created*1000).toISOString():r.started}))}));
      if(book.rounds?.some(g=>g.state==="running"&&(g.operation||state.page==="rounds"))){
        roundTimer=setTimeout(()=>void loadRounds(),1000);
      }
      host.error("rounds","");
    }catch(error){
      if(ticket!==accountEpoch||request!==roundRequest)return;
      host.error("rounds",error);
    }
    if(state.page==="rounds")host.render();
  }
  function hasEdits(){
    return host&&[...host.state.reviews.values()].some(rows=>rows.some(row=>row.draft!==row.editor));
  }
  window.addEventListener("beforeunload",e=>{
    if(hasEdits()){
      e.preventDefault();e.returnValue="";
    }
  });

  let interactionRead=0;
  async function loadInteraction(){
    const {state}=host, a=state.account, read=++interactionRead;
    if(!a.logged_in)return;
    try{
      const value=await api("interaction",{account:a.mid,login:a.revision,action:"read"});
      if(read!==interactionRead)return;
      if(JSON.stringify(state.automation)===JSON.stringify(value))return;
      if(state.automation?.revision!==value.revision)state.commentSettingsSaved="";
      state.automation=value;
      host.error("automation","");
    }catch(e){
      if(read!==interactionRead)return;
      state.automation=null;
      host.error("automation",e);
    }
    if(!state.accountPage&&["works","settings"].includes(state.page))host.render();
  }
  async function saveInteraction(current,likes,replies,keywords){
    const {state}=host, a=state.account, ticket=accountEpoch;
    const key=likes!==current.likes?"likes":"replies";
    const input={account:a.mid,login:a.revision,revision:current.revision};
    const data=keywords===undefined?{action:"disable",key}:{action:"keywords",keywords};
    if(keywords===undefined&&(key==="likes"?likes:replies)){
      const preview=await api("interaction",{...input,action:"preview",key});
      if(ticket!==accountEpoch)return false;
      const action=key==="likes"?"自动点赞主评论和楼中楼。":
        "使用 "+preview.model+" 处理评论、作品备注、同一配置下可用的作品解读和角色信息，可能产生费用。生成后直接公开回复，无需逐条审核。";
      if(!confirm("为 UID "+a.mid+" 开启"+(key==="likes"?"自动点赞":"自动回复")+"？\n"+
        "每 30 分钟联网同步本人视频和评论，处理开启后的新评论。"+action+"\n"+
        "关闭开关会停止后续操作，已提交的请求无法撤回。退出执行进程后需要重新开启。"))return false;
      Object.assign(data,{action:"enable",confirm:preview.proof});
    }
    ++interactionRead;
    try{
      const next=await api("interaction",{...input,...data});
      if(ticket!==accountEpoch)return false;
      ++interactionRead;
      state.automation=next;
      return true;
    }catch(e){
      if(ticket===accountEpoch)await loadInteraction();
      throw e;
    }
  }
  function refreshInteraction(){
    if(host&&!host.state.accountPage&&["works","settings"].includes(host.state.page)&&
       !host.state.busy.has("comment-settings"))void loadInteraction();
  }
  window.addEventListener("focus",refreshInteraction);
  setInterval(()=>{
    if(!document.hidden&&host?.state.automation?.next)refreshInteraction();
  },10000);
  async function danmaku(action,options={}){
    const {state}=host, a=state.account, ticket=accountEpoch;
    const current=()=>ticket===accountEpoch&&a.revision===state.account.revision;
    const args={account:a.mid,login:a.revision};
    if(action==="settings"){
      const key="danmaku";
      const input={...args,key,revision:state.automation.revision};
      if(options.enabled){
        const plan=await api("interaction",{...input,action:"preview"});
        if(!current()||!confirm("为 UID "+a.mid+" 开启弹幕自动点赞？\n每 30 分钟读取本人视频，直接为开启后收到的新弹幕点赞。沿用互动过滤关键词。退出后需重新确认，已提交的点赞无法撤回。"))return;
        input.confirm=plan.proof;
      }
      ++interactionRead;
      try{
        const next=await api("interaction",{...input,action:options.enabled?"enable":"disable"});
        if(current()){
          ++interactionRead;
          state.automation=next;
        }
      }catch(e){if(current())await loadInteraction();throw e;}
      return;
    }
    if(action==="start"){
      const plan=await api("danmaku",{...args,action:"preview",month:options.month});
      if(!current()||!confirm("为 UID "+a.mid+" 补跑 "+options.month+" 的弹幕点赞？\n将联网检查本人全部视频和历史快照，按北京时间的发送月份筛选，跳过已处理和本人弹幕，直接提交点赞。\n过滤关键词："+(plan.keywords||"无")+"\n历史快照可能不完整。停止补跑无法撤回已提交的点赞。"))return;
      options={month:options.month,confirm:plan.proof};
    }
    const result=await api("danmaku",{...args,action,...options});
    if(current())return result;
  }
  let cleanupVersion="";
  async function cleanup(action,fields={}){
    const {state}=host, a=state.account, ticket=accountEpoch;
    if(!a.logged_in||fields.account_mid&&fields.account_mid!==a.mid)throw Error("账号已变化，请重新打开清理工具。");
    if(["delete","start","resume"].includes(action)&&hasEdits())throw Error("请先保存作品页的审核修改，再执行清理。");
    const {kind,sort,...input}=fields;
    const result=await api("cleanup",{...input,action,account_mid:a.mid,revision:a.revision});
    if(ticket!==accountEpoch)throw Error("账号已变化，请重新打开清理工具。");
    const revision=[a.revision,result.id,result.deleted].join("/");
    if(action==="delete"&&result.state==="accepted"||action==="job"&&result.deleted&&revision!==cleanupVersion){
      if(action==="job")cleanupVersion=revision;
      if(!hasEdits()){
        state.workComments.clear();
        state.reviews.clear();
      }
    }
    return result;
  }
  const local={
    get dynamics(){return dynamics;},
    loadDynamicDetail(work,sync=false){
      if(sync||!work.detailRead)return loadDynamics(sync,false,work);
    },
    dynamicControls(){
      const tools=ui.element("div","cw-tools");
      const refresh=ui.button(dynamics.busy?"正在读取…":"刷新动态","quiet",()=>loadDynamics(true));
      refresh.disabled=dynamics.busy;
      tools.append(refresh);
      if(dynamics.cursor){
        const more=ui.button("继续读取动态","quiet",()=>loadDynamics(true,true));
        more.disabled=dynamics.busy;
        tools.append(more);
      }
      return tools;
    },
    dynamicDetail(work){
      const refresh=ui.button("刷新详情","quiet",()=>loadDynamics(true,false,work));
      refresh.disabled=dynamics.busy;
      return ui.element("div","cw-recognition",
        ui.element("div","cw-titleline",ui.element("small","muted","动态 "+work.dynamic+(work.detailTime?" · 详情同步于 "+ui.prettyTime(work.detailTime):"")),refresh),
        ui.element("p","cw-public-work-description",work.desc||"此动态没有文字正文。"));
    },
    importVideo:file=>publishing("import",{},file),
    async videoTask(data,revision){
      if(!revision||revision!==host.state.account.revision)throw Error("账号已切换，请重新打开制作与发布。");
      return publishing("render",data);
    },
    async generatedWork(id,revision){
      if(!revision||revision!==host.state.account.revision)throw Error("账号已切换，请核对成片。");
      const result=await publishing("materials");
      const item=result.items?.find(m=>m.id==="artifact-"+id);
      if(!item?.preview_url?.startsWith("/api/local/media/"))throw Error("未找到本账号的生成成片，请刷新后重试。");
      return {...item,id};
    },
    async interests(analyze,limit){
      const {mid,revision}=host.state.account;
      const input={account:mid,login:revision,limit:analyze?limit:5};
      if(!analyze){
        try{return await api("interests",{...input,action:"cached"});}
        catch{return {};}
      }
      const plan=await api("interests",{...input,action:"preview"});
      if(plan.analysis)return plan;
      if(!confirm("用"+plan.model+"分析 UID "+mid+" 最近的 "+plan.work_ids.length+" 件作品？\n将发送作品编号、标题、简介和 "+plan.recognized+" 件作品的画面观察。不会发送视频或号主备注。使用中性表达，可能产生费用。"))return;
      return api("interests",{...input,action:"analyze",confirm:plan.proof});
    },
    cleanup, syncing:()=>syncing, refreshCatalog:()=>loadLibrary(true),
    danmaku,
    loadInteraction,saveInteraction,
    account,review,beginReview,saveReview,sendReview,react,
    interactionSummary:()=>delivery("summary"),
    locateReceipt:item=>delivery("locate",{work:item.work,comment:item.id}),
    cachedCatalog:id=>id.startsWith("dynamic-")?loadDynamics():loadLibrary(false),
    cancelRound:id=>delivery("cancel",{previous:id}),
    canOpenAccount(){
      if(!hasEdits()){report();return true;}
      report("请在「作品与发布」保存审核修改，再切换账号。");
      return false;
    },
    async note(work,text){
      if(!host.state.works.includes(work)||work.account!==host.state.account.mid)throw Error("请重新选择作品。");
      const note=text===undefined?undefined:{text,version:work.noteRevision||""};
      const result=await library({action:"note",kind:"video",account_mid:work.account,bvid:work.id,cache_mode:"local",note});
      if(note)local.video.clear(work);
      work.noteRevision=result.version;
      return result;
    },
    statuses:{started:"未收到结束记录",generated:"已生成",offline:"连接中断",changed:"设置已变更",cancelled:"已取消",timeout:"已超时",failed:"失败",running:"执行中",completed:"已完成",uncertain:"待核对",interrupted:"已中断"},
    pageSize:20,
    mount(context) {
      host=context;
      local.video=window.createWorkbenchUnderstanding(host,api,()=>assistant?.independent());
      host.video=local.video;
      host.loadInteraction=loadInteraction;
      ui=context.ui;
      host.panel.before(notice,picker);
      host.navButtons.get("settings").id="settingsButton";
      host.state.account=initialAccount;
      host.state.commentSort="time";
      Object.assign(local,window.createWorkbenchChat(host,api,local.fileControls));
      host.configureChat=local.configureChat;
      assistant=window.createStandaloneAssistant(context,api);
      Object.assign(local,assistant);
      local.leaving=(from,to)=>{
        if(assistant.leaving(from,to)===false)return false;
        if(from==="rounds"||to==="rounds")shelf=null;
      };
    },
    async enter(page,refresh=false){
      if(refresh){
        try{account(await library({action:"status",cache_mode:"local"}));}
        catch(error){report(error.message);return false;}
      }
      if(page!=="rounds")void loadInteraction();
      if(page==="overview") {
        await Promise.all([assistant.loadSettings(),host.usageBoard.refresh(),loadLibrary(false),host.loadPublications()]);
        if(host.state.page===page)await local.loadChat();
        if(host.state.page===page)host.render();
      } else if(page==="settings") {
        await Promise.all([assistant.loadSettings(),host.loadDanmaku()]);
        if(host.state.page==="settings" && host.state.account.logged_in)await host.readInterests();
      }
      else if(page==="rounds")await Promise.all([loadLibrary(false),loadDynamics(),loadRounds()]);
      else if(page==="works"){
        if(host.state.workTab==="dynamic"){await loadDynamics();return true;}
        if(host.state.workTab==="drafts"){
          if(host.state.account.logged_in)await Promise.all([host.loadPublications(),host.queryMaterials()]);
          return true;
        }
        if(host.state.account.logged_in)await loadLibrary(false);
        if(refresh&&host.currentWork())await host.loadWorkComments(host.currentWork(),{refresh:true});
        else await host.loadSelectedWork();
      }
      return true;
    },
    fileControls(){
      const demo=ui.button("查看示例","quiet",demoFile);
      demo.id="demo";
      return ui.element("div","cw-tools",demo,ui.button("打开评论文件","primary",()=>picker.click(),"plus"));
    },
    removeControl(){
      const close=ui.button("关闭文件","quiet",()=>{
        if(!assistant.leaveDraft())return;
        const {state}=host;
        ++selection;
        report();
        state.works=state.works.filter(item=>item.id!==state.workID);
        state.workID=state.works[0]?.id||"";
        state.workComments.clear();
        host.showPage("works");
      });
      const active=host.currentWork();
      const tools=ui.element("div","cw-tools");
      if(active?.file)tools.append(close);
      if(host.state.account.logged_in){
        if(catalogProgress){
          tools.append(ui.element("small","cw-status","已读取 "+catalogProgress.read+" / "+catalogProgress.total+" 个作品"));
        }
        if(syncing){
          const pause=ui.button(pauseCatalog?"本页完成后暂停":"暂停同步","quiet",()=>{
            pauseCatalog=true;
            host.render();
          });
          pause.disabled=pauseCatalog;
          tools.append(pause);
        }else{
          if(catalogProgress)tools.append(ui.button("继续同步作品","quiet",()=>loadLibrary(true,true)));
          tools.append(ui.button(catalogProgress?"从头刷新":"刷新作品","quiet",()=>loadLibrary(true)));
        }
      }else tools.append(ui.button("连接账号","quiet",()=>{if(assistant.leaveDraft())host.openAccount();}));
      return tools;
    },
    sizeControl(work){
      const input=ui.element("input");
      input.type="number";
      input.min=1;
      input.id="size";
      input.value=local.pageSize;
      input.setAttribute("aria-label","每页条数");
      input.onchange=()=>{
        if(!Number.isSafeInteger(input.valueAsNumber)||input.valueAsNumber<1){input.value=local.pageSize;return;}
        local.pageSize=input.valueAsNumber;
        host.state.workComments.clear();
        void host.loadWorkComments(work,{refresh:true});
      };
      return ui.element("label","cw-tools","每页",input);
    },
    resetHistory,
    interactionChecks,
    showSaved,
    savedReplies(content){
      if(!shelf)return false;
      const {element,button,prettyTime,blank}=ui;
      const refresh=button("重新读取","quiet",()=>void showSaved());
      refresh.disabled=shelf.busy;
      content.append(element("div","cw-round-tools",element("h3","","已保存草稿"),
        button("返回执行回合","quiet",()=>{shelf=null;host.render();}),refresh),
        element("p","muted","每条评论保留最近保存的内容，已发送的也可能在这里。修改或发送请回到原评论核对。"));
      const rows=element("div","cw-round-list");
      for(const {target,text,updated} of shelf.items){
        const title=(target.work.startsWith("dynamic-")?dynamics.items:host.state.works).find(w=>w.id===target.work)?.title;
        const owner=target.account?"UID "+target.account:target.scope==="demo"?"示例作品":"离线文件";
        const locate=target.scope==="account"?button("定位原评论","quiet",()=>void locateSaved(target)):null;
        if(locate)locate.disabled=shelf.busy;
        rows.append(element("article","cw-comment",
          element("strong","",title?title+" · "+target.work:target.work),
          element("time","",prettyTime(updated)),
          element("div","muted",owner+" · 评论 "+target.id),
          element("p","cw-message-body",text),locate));
      }
      if(shelf.error||shelf.busy||!shelf.items.length)rows.append(blank(shelf.error||(shelf.busy?"正在读取草稿…":"当前账号没有可读取的回复草稿。")));
      if(shelf.next&&!shelf.busy)rows.append(button("更多草稿","quiet",()=>void showSaved(true)));
      content.append(rows);
      return true;
    },
    filterDay(group){
      return host.state.allDays||ui.dateKey.format(new Date(group.start))===host.state.day;
    },
    moreRounds(groups,rows){
      if(groups.length>roundCount)rows.append(ui.button("更多回合","quiet",()=>{roundCount+=20;host.render();}));
    },
    visibleRounds(groups){
      return groups.slice(0,roundCount);
    },
    history(){
      const {element,prettyTime,pill,dateKey}=ui;
      const {day,workFilter,statusFilter}=host.state;
      const names=local.statuses;
      const area=element("div","cw-round-list",element("h3","","本机生成记录"));
      let countShown=0;
      for(const task of tasks){
        const {meter,target}=task;
        if((!host.state.allDays&&dateKey.format(new Date(task.started))!==day) || (workFilter && target.work!==workFilter))continue;
        if(statusFilter&&statusFilter!==task.state)continue;
        if(++countShown>taskCount){
          area.append(ui.button("更多生成记录","quiet",()=>{taskCount+=20;host.render();}));
          break;
        }
        const version=task.inherit?"已继承人格":task.source==="station"&&!meter.station_revision&&task.state!=="generated"?"继承状态未确认":"未继承人格";
        const count=meter.reported?"输入 "+meter.input+" · 输出 "+meter.output+" Token"+(meter.attempts>meter.reported?"（部分用量未知）":""):"用量未知";
        area.append(element("details","cw-panel",
          element("summary","cw-titleline",element("strong","",(task.kind==="interests"?"创作兴趣 · ":task.kind==="vision"?"图片识别 · ":task.kind==="work-vision"?"画面识别 · ":task.kind==="work-understanding"?"作品解读 · ":"")+sourceName(task)+" · "+(task.model||"模型未确认")),pill(names[task.state]||"状态未知",task.state==="generated"?"green":""),element("small","",prettyTime(task.started)+" · "+count)),
          element("p","",target.scope==="chat"?"应用内聊天"+(target.account?" · UID "+target.account:""):(target.account?"UID "+target.account:target.scope==="demo"?"示例作品":"离线文件")+(target.work?" · "+target.work:"")+(target.id?" · 评论 "+target.id:"")," · "+version),
          element("p","muted","任务 "+task.id+" · 应用 "+task.application),
          element("p","muted","应用设置与角色版本 "+task.revision),
          meter.station_revision?element("p","muted","工作站模型版本 "+meter.station_revision+(meter.persona_version?" · 会话内人格版本 "+meter.persona_version:"")):null,
          element("p","muted","已记录请求 "+meter.attempts+" 次 · 用量回报 "+meter.reported+" 次 · 费用未计价")));
      }
      if(area.childElementCount===1) area.append(ui.blank("当前范围内没有生成记录。"));
      return area;
    }
  };

  try {
    await import("/assets/understanding.js");
    await import("/assets/chat.js");
    await import("/assets/assistant.js");
    try{initialAccount=await api("library",{action:"status",cache_mode:"local"});}
    catch(error){initialAccount={logged_in:false};report(error.message);}
    window.mountCreatorWorkbench(root,{app:"bilibili",request,close:()=>window.close(),standalone:local});
  }catch(error){
    ready.textContent="本机工作台打开失败，请重新启动。";
    console.error(error);
  }
})();
