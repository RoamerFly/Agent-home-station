// Standalone transport for the same creator workbench shipped by the station.
// Only explicit local operations are available. Never delegate platform calls.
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
  post("/session").then(r=>r.text()).catch(()=>{}).finally(()=>report("本机连接已断开，请重新打开工作台。"));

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

  let host, ui, assistant, tasks=[], selection=0;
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
      const work={id:data.bvid, title:demo?"示例作品 · 海边日出":data.bvid, file,demo,
        published:data.synced_at,desc:"",scope:seq};
      state.works=[work,...state.works.filter(item=>item.id!==work.id)];
      state.workLoaded=true;
      state.workComplete=true;
      state.query="";
      state.workComments.clear();
      state.errors.clear();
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
  function aggregate(rows,category) {
    const total={category,requests:0,reported_requests:0,input_tokens:0,output_tokens:0,priced_cny_requests:0,priced_usd_requests:0};
    for(const {meter} of rows) {
      total.requests+=meter.attempts;
      total.reported_requests+=meter.reported;
      total.input_tokens+=meter.input;
      total.output_tokens+=meter.output;
    }
    return total;
  }
  async function request(path,options={}) {
    const url=new URL(path,location.origin);
    if(url.pathname==="/api/local/apps/bilibili/workbench" && options.body) {
      const data=JSON.parse(options.body);
      const work=host.state.works.find(w=>w.id===data.bvid);
      if(work && ["comments","thread"].includes(data.action))return comments(work.file,data);
    }
    if(url.pathname==="/api/local/apps/bilibili/workbench/usage") {
      const day=url.searchParams.get("date");
      const all=await api("generations");
      const rows=all.filter(row=>day==="all"||ui.dateKey.format(new Date(row.started))===day);
      const items=["station","independent"].map(source=>aggregate(rows.filter(row=>row.source===source),sourceName({source})+" · 评论回复"));
      return {total:aggregate(rows),items:items.filter(item=>item.requests)};
    }
    throw Error("此功能尚未接入独立工作台。");
  }
  const local={
    statuses:{started:"未收到结束记录",generated:"已生成",offline:"连接中断",changed:"设置已变更",cancelled:"已取消",timeout:"已超时",failed:"生成失败"},
    pageSize:20,
    mount(context) {
      host=context;
      ui=context.ui;
      host.panel.before(notice,picker);
      host.navButtons.get("settings").id="settingsButton";
      host.state.account={logged_in:false};
      host.state.commentSort="time";
      assistant=window.createStandaloneAssistant(context,api);
      Object.assign(local,assistant);
    },
    async enter(page,refresh=false){
      if(page==="overview") {
        await Promise.all([assistant.loadSettings(),host.usageBoard.refresh()]);
        if(host.state.page===page)host.render();
      } else if(page==="settings") await assistant.loadSettings();
      else if(page==="rounds"){
        try{tasks=await api("generations");host.error("rounds","");}
        catch(error){host.error("rounds",error);}
        if(host.state.page===page)host.render();
      } else if(page==="works"){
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
      close.disabled=!host.currentWork();
      return close;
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
    overview(conversation,log,input,send){
      input.disabled=send.disabled=true;
      input.placeholder="独立版暂未接入应用内聊天";
      conversation.querySelector(".cw-chat-head button").disabled=true;
      log.replaceChildren(ui.blank("在「作品与发布」中打开评论文件，选择评论即可生成回复草稿。"),local.fileControls());
    },
    history(){
      const {element,prettyTime,pill,dateKey}=ui;
      const {day,workFilter,statusFilter}=host.state;
      const names=local.statuses;
      const area=element("div","cw-round-list",element("h3","","本机回复生成记录"));
      for(const task of tasks){
        const {meter,target}=task;
        if(dateKey.format(new Date(task.started))!==day || (workFilter && target.work!==workFilter))continue;
        if(statusFilter&&statusFilter!==task.state)continue;
        const version=task.inherit?"已继承人格":task.source==="station"&&!meter.station_revision&&task.state!=="generated"?"继承状态未确认":"未继承人格";
        const count=meter.reported?"输入 "+meter.input+" · 输出 "+meter.output+" Token"+(meter.attempts>meter.reported?"（部分用量未知）":""):"用量未知";
        area.append(element("details","cw-panel",
          element("summary","cw-titleline",element("strong","",sourceName(task)+" · "+(task.model||"模型未确认")),pill(names[task.state]||"状态未知",task.state==="generated"?"green":""),element("small","",prettyTime(task.started)+" · "+count)),
          element("p","",target.scope==="demo"?"示例作品":"离线文件"," · "+target.work+" · 评论 "+target.id+" · "+version),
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
    await import("/assets/assistant.js");
    window.mountCreatorWorkbench(root,{app:"bilibili",request,close:()=>window.close(),standalone:local});
  }catch(error){
    ready.textContent="本机工作台打开失败，请重新启动。";
    console.error(error);
  }
})();
