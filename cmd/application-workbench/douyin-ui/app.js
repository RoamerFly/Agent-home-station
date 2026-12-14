// Same document and creator UI as the station. Only local, authenticated
// requests are available to this independent process.
(async () => {
  "use strict";
  const token=location.hash.slice(1)||sessionStorage.getItem("session");
  if(token)sessionStorage.setItem("session",token);
  history.replaceState(null,"","/");
  const post=(path,body,signal)=>fetch(path,{signal,method:"POST",credentials:"omit",headers:{"X-Workbench":token},body});
  const root=document.querySelector("#creator-workbench");
  const ready=document.querySelector("#creator-startup-status");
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
  post("/session").then(watchWindow).catch(()=>{}).finally(()=>{
    const notice=document.createElement("p");
    notice.className="cw-status error";
    notice.textContent="本机连接已断开，请重新打开工作台。";
    root.before(notice);
  });
  async function call(data){
    const response=await post("/api/douyin",JSON.stringify(data));
    const value=await response.json();
    if(!response.ok)throw Object.assign(Error(value.error||"本机请求未完成"),{status:response.status,body:value});
    return value;
  }
  const base="/api/local/apps/douyin";
  async function publishing(kind, data={}, file, signal){
    const login=localDouyin.getLogin();
    if(!login)throw Error("请先连接抖音账号。");
    const params=new URLSearchParams({login});
    if(file)params.set("name",file.name);
    const res=await post("/api/publishing/"+kind+"?"+params,file||JSON.stringify(data),signal);
    if(!res.ok)throw Error((await res.text()).trim()||"无法读取本机草稿");
    const result=await res.json();
    if(localDouyin.getLogin()!==login)throw Error("账号已变化，请重新读取。");
    return result;
  }
  function request(url,options={}){
    if(url===base+"/web-login")return call(options.body?JSON.parse(options.body):{action:"status"});
    if(url===base+"/workbench/comments"||url===base+"/workbench/history")return call(JSON.parse(options.body));
    const path=new URL(url,location.origin), q=path.searchParams;
    if(path.pathname==="/api/local/works")return publishing("materials");
    if(path.pathname==="/api/local/publications"&&options.body&&JSON.parse(options.body).action==="share-douyin")
      return publishing("share",{app_id:"douyin"});
    if(path.pathname==="/api/local/publications"&&!options.body)
      return publishing("list",{app_id:q.get("app_id"),after:Number(q.get("after")),limit:Number(q.get("limit"))});
    if(path.pathname==="/api/local/publications/review"&&options.method==="POST")
      return publishing("approve",JSON.parse(options.body),null,options.signal);
    if(path.pathname==="/api/local/publications/review"&&!options.body)
      return publishing("review",{app_id:"douyin",job_id:q.get("job_id")});
    throw Error("当前独立版尚未接入该操作。");
  }
  // Notification metadata is separate from comments and carries no reply grant.
  function noticeRounds(items,works){
    const known=new Set(works.map(work=>work.id));
    const groups=new Map(), halfHour=30*60*1000;
    for(const item of items||[]){
      const start=Math.floor(Date.parse(item.time)/halfHour)*halfHour;
      const id=start+"/"+item.work_id;
      if(!groups.has(id))groups.set(id,{
        id, workID:item.work_id, start, end:start+halfHour, comments:[],
        state:known.has(item.work_id)?"matched":"unknown"
      });
      groups.get(id).comments.push(item);
    }
    return [...groups.values()];
  }
  const localDouyin={
    statuses:{matched:"已匹配作品",unknown:"作品待核对"},
    noticeRounds,
    interact:call,
    publishing,
    importVideo:file=>publishing("import",{},file),
    notices:(revision,sync,cursor,limit)=>call(sync?
      {revision,action:"notice-sync",allow_mark_read:true,cursor,limit}:
      {revision,action:"notice-list"}),
    catalog:(revision,action)=>call({revision,action}),
    async gallery(url){
      const res=await post(url);
      if(!res.ok)throw Error((await res.text()).trim()||"无法加载图文，请重新同步作品。");
      return res.json();
    },
    async ai(path,data,signal){
      const res=await post("/api/"+path,JSON.stringify(data),signal);
      if(!res.ok)throw Object.assign(Error((await res.text()).trim()),{status:res.status});
      return res.json();
    }
  };
  try{
    await import("/assets/douyin-review.js");
    await import("/assets/assistant.js");
    await import("/assets/chat.js");
    window.mountCreatorWorkbench(root,{app:"douyin",request,localDouyin,close:()=>window.close()});
  }catch(e){
    ready.textContent="本机工作台打开失败，请重新启动。";
    console.error(e);
  }
})();
