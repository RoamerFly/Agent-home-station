"use strict";

window.standaloneUsage = function(rows) {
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

  const category=row=>row.kind==="interests"?"创作兴趣":row.kind==="work-vision"?"画面识别":row.kind==="work-understanding"?"作品解读":row.kind==="vision"?"图片识别":row.target?.scope==="chat"||row.work===""?"应用内聊天":"评论回复";
  const items=["station","independent"].flatMap(source=>["应用内聊天","评论回复","图片识别","画面识别","作品解读","创作兴趣"].map(name=>
    aggregate(rows.filter(row=>row.source===source&&category(row)===name),(source==="station"?"工作站 AI":"独立 AI")+" · "+name)));
  return {total:aggregate(rows),items:items.filter(item=>item.requests)};
};

// The shared creator workbench owns navigation, layout and comment threads.
// Keep the same editor node when the work list or the comment column redraws.
window.createStandaloneAssistant = function (host, request) {
const dy=host.app==="douyin";
const {button, element, field, select, pill} = host.ui;
const controls = new Map();
const $ = id => controls.get(id);
function bind(id, node, props={}) {
  controls.set(id, node);
  return Object.assign(node, {id}, props);
}
const input = (id,type,placeholder,required=false) => bind(id,element("input"),{type,placeholder,required});
const action = (id,label,kind="quiet") => bind(id,button(label,kind));
const tools = (...items) => element("div","cw-tools",...items);
const editor=bind("editor",element("div","cw-comment-form cw-inline-review",
  element("div","cw-titleline",bind("to",element("strong")),action("providerLabel","角色及设置")),
  bind("proposal",element("div","readonly",tools(element("b","","AI 建议"),action("dismiss","丢弃建议"),action("accept","采用到草稿")),
    bind("suggestion",element("p","cw-message-body"))),{hidden:true}),
  bind("draft",element("textarea"),{rows:3,placeholder:dy?"写下回复并保存草稿。发送前需要确认。":"写下回复，保存到本机。不会发送到平台。"}),
  element("div","cw-comment-compose-tools",action("cancelEdit","取消"),tools(action("generate","生成建议"),action("saveDraft","保存草稿","primary"),action("sendDraft","发送"))),
  bind("draftStatus",element("p","cw-status"))),{hidden:true});
$("draft").setAttribute("aria-label","回复草稿");
$("draftStatus").setAttribute("role","status");
$("cancelEdit").onclick=leaveDraft;
let page, previous="overview", reads=0;
function settings({intro,form,appRole,count,controls,cleanup,interests}) {
  if(page) {
    $("interactionFields").replaceChildren(...controls);
    page.querySelector(".cw-interest-panel")?.replaceWith(interests);
    return page;
  }
  bind("aiForm",form,{autocomplete:"off"});
  bind("role",appRole,{disabled:false});
  const source = bind("source",select([["independent","独立配置 AI"],["station","连接工作站"]],"independent"));
  source.setAttribute("aria-label","AI 来源");
  const station = bind("stationFields",element("div","",
    field("工作站角色设定",element("div","cw-shared-role",
      element("label","",input("inherit","checkbox",""),"继承工作站人格"),
      element("small","muted","请在工作站「角色与模型」允许"+(dy?"抖音":" B 站")+"连接。重启工作站后需重新授权并保存连接。断开时保留本机草稿。")))),{hidden:true});
  const independent=bind("independentFields",element("div","",
    field("服务商",bind("provider",select([["compatible","OpenAI 兼容接口"],["deepseek","DeepSeek"]],"compatible"))),
    field("服务基础地址",element("div","cw-shared-role",input("endpoint","url","https://example.com/v1",true),
      element("small","muted","不填 /chat/completions。本机免密接口可用 http://127.0.0.1:端口/v1。"))),
    field("模型名称",input("model","text","服务商提供的模型 ID",true)),
    bind("thinkingField",field("思考强度",bind("thinking",select([["off","关闭"],["low","低"],["high","高"],["max","最高"]],"off")))),
    field("API 密钥",element("div","cw-shared-role",input("credential","password","本机免密服务可留空"),action("forget","清除已保存密钥"))),
    field("工作站角色设定",element("div","readonly","独立 AI 仅使用本工作台角色，不能继承工作站人格。"))));
  $("credential").autocomplete="new-password";
  const save=action("saveSettings","保存设置","primary");
  save.type="submit";
  form.append(element("h3","","角色设定"),field("AI 来源",source),station,independent,
    field("应用内角色设定",element("div","",appRole,count)),
    element("small","muted",dy?"生成建议时，模型会收到评论昵称、正文、相关主评论和角色信息，可能产生费用。草稿仅保存在本机。":"保存将停止生成和自动互动，保留草稿。生成建议会将所选评论、备注、可用的作品解读和角色信息交给模型，可能产生费用。"),
    bind("interactionFields",element("div","",...controls)),
    element("hr"),tools(save,action("probe","测试连接"),bind("probeNote",element("small")),action("closeSettings","返回")),
    bind("settingsStatus",element("p","cw-status")));
  $("settingsStatus").setAttribute("role","status");
  const preview=element("aside","cw-panel cw-persona-preview",element("h3","cw-side-heading","当前生效的角色顺序"),
    element("ol","",element("li","",element("b","","应用内角色设定（优先）"),bind("activeRole",element("p"))),
    element("li","",element("b","","工作站角色设定"),bind("activeInheritance",element("p")))),
    element("div","cw-side-heading","账号与授权"),bind("linked",element("div")),
    element("div","cw-account-tools",button("管理账号与授权","",()=>{
      if(!leaveDraft())return;
      if(leaving("settings","account")===false)return;
      host.openAccount();
    })),interests,toolInventory(),obsPreviewControls());
  page=element("div","cw-page",intro,cleanup,element("div","cw-settings",form,preview));
  wireSettings();
  showAccount();
  return page;
}
function toolInventory(){
  const info=element("p","cw-status");
  info.setAttribute("role","status");
  const rows=element("div","cw-shared-role");
  const refresh=button("刷新工具清单","quiet",load);
  const view=element("details","cw-account-details",element("summary","","本机公共工具"),
    element("p","muted","把工具包解压到下方目录，每个工具放一层。查看清单不会启动工具或授予权限。"),
    tools(refresh),info,rows);
  view.addEventListener("toggle",()=>{if(view.open)void load();});
  async function load(){
    if(refresh.disabled)return;
    refresh.disabled=true;
    info.textContent="正在读取本机工具…";
    rows.replaceChildren();
    try{
      const result=await request("tool-inventory",{});
      info.textContent="已识别 "+result.tools.length+" 个工具，"+result.issues.length+" 条提示";
      rows.append(element("p","cw-message-body",result.root));
      for(const issue of result.issues) rows.append(element("p","cw-status error",issue));
      for(const item of result.tools) rows.append(element("div","",
        element("strong","",item.id+" · "+item.version),
        element("div","muted",item.directory),element("div","",item.use),
        item.resources ? element("div","muted",item.resources) : null));
    }catch(e){info.textContent=e.message;}
    finally{refresh.disabled=false;}
  }
  return view;
}
function obsPreviewControls(){
  const info=element("p","cw-status","只读本机节目画面。可分别打开多个窗口，密码仅在各自窗口中使用。");
  info.setAttribute("role","status");
  const open=button("打开独立预览","quiet",async()=>{
    open.disabled=true;
    info.textContent="正在核对 obs-preview…";
    try{
      const selected=await request("obs-preview",{action:"inspect"});
      if(!open.isConnected)return;
      if(!window.confirm(["打开独立 OBS 节目预览 "+selected.version+"？","仅打开可信来源的工具。",selected.directory,"Tool.exe SHA-256",selected.binary].join("\n"))){
        info.textContent="已取消打开。";return;
      }
      info.textContent="正在打开独立窗口…";
      await request("obs-preview",{action:"open",selected});
      info.textContent="窗口已打开。请在新窗口填写端口和密码。可再次打开以预览其他实例。";
    }catch(e){info.textContent=e.message;}
    finally{open.disabled=false;}
  });
  return element("div","cw-shared-role",element("div","cw-side-heading","OBS 节目预览"),tools(open),info);
}
function showAccount(){
  const a=host.state.account;
  const linked=dy?a?.state==="saved":a?.logged_in;
  if(page) $("linked").replaceChildren(pill(linked?"已连接":"未连接",linked?"green":"neutral"),
    element("p","muted",linked?(dy?"抖音创作者账号":a.name+" · UID "+a.mid):"登录后可刷新本人作品和评论。"));
}
let config, editing, pending, configTask, savingConfig;
const statusText = text => { $("draftStatus").textContent=text; };
const settingsText = text => { $("settingsStatus").textContent=text; };
function updateConfig(next) {
  if(config && config.revision!==next.revision){cancelProposal();clearPictures();host.video?.reset();}
  host.configureChat?.(next);
  config=next;
  if(next.source==="station"){
    $("providerLabel").textContent=next.ready?"工作站 AI · "+next.station_model:"工作站已断开";
    return;
  }
  $("providerLabel").textContent=next.ready?"独立 AI · "+next.model:"配置独立 AI";
}
function showProvider() {
  const native=$("provider").value==="deepseek";
  $("thinkingField").hidden=!native;
  $("endpoint").readOnly=native;
  if (native) $("endpoint").value="https://api.deepseek.com";
}
function showSource() {
  const connected=$("source").value==="station";
  $("independentFields").hidden=connected;
  $("independentFields").querySelectorAll("input,select,button").forEach(control=>control.disabled=connected);
  $("stationFields").hidden=!connected;
  $("inherit").disabled=!connected;
  if (!connected) $("inherit").checked=false;
  $("probeNote").textContent=connected?"仅检查工作站授权":"仅读取模型列表";
  $("forget").hidden=!config.has_key || config.source==="station";
}
function fillSettings(v) {
  updateConfig(v);
  $("source").value=v.source||"independent";
  $("inherit").checked=v.inherit;
  $("provider").value=v.provider;
  $("endpoint").value=v.base_url;
  $("model").value=v.model;
  $("thinking").value=v.thinking;
  $("role").value=v.role;
  $("role").dispatchEvent(new Event("input"));
  $("activeRole").textContent=v.role.slice(0,200)||"可编辑应用内角色 Markdown。";
  $("activeInheritance").textContent=v.source==="station"&&v.inherit?(v.ready?"已启用":"工作站未连接"):"未启用";
  $("credential").value="";
  $("credential").placeholder=v.has_key?"已保存，留空可保留当前密钥":"本机免密服务可留空";
  showSource();
  showProvider();
}
function wireSettings(){
$("closeSettings").onclick=()=>host.showPage(previous);
$("source").onchange=()=>{
  $("inherit").checked=$("source").value==="station" && config.previous_inheritance;
  $("credential").value="";
  showSource();
  settingsText("");
};
$("endpoint").oninput=()=>{
  if ($("endpoint").value.trim()!==config.base_url) $("credential").value="";
};
$("provider").onchange=()=>{
  $("credential").value="";
  $("endpoint").value=config.provider===$("provider").value?config.base_url:"";
  showProvider();
};
$("aiForm").onsubmit=e=>{e.preventDefault();configure("save");};
$("forget").onclick=()=>{if(confirm("清除独立 AI 的已保存密钥？本地草稿会保留。")) configure("forget");};
$("probe").onclick=()=>{if($("aiForm").reportValidity()) configure("probe");};

}
function openSettings(){host.showPage("settings");}
$("providerLabel").onclick=openSettings;
async function loadSettings(){
  const seq=++reads;
  const visible=()=>page && host.state.page==="settings" && !host.state.accountPage;
  const inputs=page?.querySelectorAll("input,select,textarea,button");
  if(visible()){
    inputs.forEach(e=>e.disabled=true);
    settingsText("正在读取设置…");
  }
  try {
    const v=await request("settings");
    if(seq!==reads) return;
    if(visible()){
      inputs.forEach(e=>e.disabled=false);
      host.render();
      fillSettings(v);
      settingsText(v.notice || (v.ready?"当前模型为 "+(v.station_model||v.model):""));
    }else updateConfig(v);
  } catch(e){
    if(seq===reads && visible()){
      $("closeSettings").disabled=false;
      settingsText(e.message);
    }
  }
}
function leaving(from,to){
  if(to==="settings"&&from!=="settings")previous=from;
  if(page&&from==="settings"&&to!=="settings"){
    if(savingConfig){settingsText("正在保存，请稍候。");return false;}
    ++reads;
    $("credential").value="";
    configTask?.abort();
  }
}
function cancelProposal(){
  pending?.abort();
  pending=null;
  $("generate").textContent="生成建议";
  $("proposal").hidden=true;
  $("suggestion").textContent="";
}
async function configure(action) {
  if (configTask) return;
  const controller=new AbortController();
  configTask=controller;
  savingConfig=action!=="probe";
  const v=action==="forget"?{revision:config.revision}:$("source").value==="station"?{
    revision:config.revision,source:"station",inherit:$("inherit").checked,role:$("role").value
  }:{
    revision:config.revision,source:"independent",inherit:false,role:$("role").value,
    base_url:$("endpoint").value,provider:$("provider").value,model:$("model").value,
    thinking:$("provider").value==="deepseek"?$("thinking").value:"off",key:$("credential").value
  };
  settingsText(action==="probe"?"正在检查连接…":"正在保存…");
  const inputs=$("aiForm").querySelectorAll("input,select,textarea,button:not(#closeSettings)");
  inputs.forEach(e=>e.disabled=true);
  try {
    const result=await request("settings/"+action,v,controller.signal);
    if(controller.signal.aborted) return;
    if (action==="probe") {
      settingsText(result.station_model?"已获授权，工作站模型为 "+result.station_model:result.listed?"连接成功，列表中有该模型。":"连接成功，但列表中没有该模型。");
    } else {
      cancelProposal();
      fillSettings(result);
      statusText(action==="forget"?"已清除密钥":result.source==="station"?"已连接工作站":"独立 AI 设置已保存");
      savingConfig=false;
      if(action==="save") host.showPage(previous);
      else { settingsText("已清除本机保存的密钥。"); await host.loadInteraction?.(); }
    }
  } catch(e){if(!controller.signal.aborted) settingsText(e.message);}
  finally {savingConfig=false;configTask=null;inputs.forEach(e=>e.disabled=false);showSource();host.render();}
}
function dirty(){return editing?.saved && editing.saved.text!==$("draft").value;}
function leaveDraft(){
  if (editing?.saving){statusText("正在保存，请稍候。");return false;}
  if (dirty()&&!confirm("切换评论将放弃未保存的修改，继续吗？")) return false;
  cancelProposal();
  editing=null;
  $("editor").hidden=true;
  $("draft").value="";
  return true;
}
window.addEventListener("beforeunload",e=>{if(dirty()){e.preventDefault();e.returnValue=true;}});
async function editComment(work,item,root,ai){
  if(editing?.item===item && editing.work===work){
    $("draft").focus();
    if(ai&&!pending)$("generate").click();
    return;
  }
  if(!leaveDraft())return;
  const target=dy?{login:host.state.account.revision,work:work.id,root,id:item.id}:{scope:work.account?"account":work.demo?"demo":"offline",account:work.account,work:work.bvid||work.id,id:item.id};
  const parent=host.state.workComments.get(host.commentListKey(work))?.rows.find(row=>row.id===root);
  const entry={target,item,parent,work};
  editing=entry;
  $("sendDraft").hidden=dy ? !(host.state.account.replies_enabled && item.proof) : !work.account;
  $("sendDraft").disabled=true;
  host.render();
  $("editor").hidden=false;
  $("editor").scrollIntoView({block:"nearest"});
  $("to").textContent="回复 "+(item.author||"未记录昵称")+" 的草稿";
  $("draft").disabled=$("saveDraft").disabled=$("generate").disabled=true;
  statusText("正在读取草稿…");
  try {
    const [saved,v]=await Promise.all([request("draft",{target}),request("settings")]);
    if(editing!==entry) return;
    entry.saved=saved;
    updateConfig(v);
    $("draft").value=saved.text;
    updateSend();
    $("draft").disabled=$("saveDraft").disabled=$("generate").disabled=false;
    $("draft").focus();
    if(ai)$("generate").click();
    else statusText(saved.text?"已读取本机草稿":"仅保存到本机");
  } catch(e){if(editing===entry)statusText(e.message);}
}
function updateSend(){
  $("sendDraft").disabled=!editing?.saved?.text.trim()||editing.saving||dirty()||dy && editing.item.interaction?.reply==="uncertain";
}
$("draft").oninput=()=>{
  updateSend();
  statusText(dirty()?"尚未保存":"仅保存到本机");
};
$("sendDraft").onclick=async()=>{
  const entry=editing;
  if(!entry || !dy&&!entry.work.account || dirty() || entry.saving)return;
  const {text,revision}=entry.saved;
  const fields=editor.querySelectorAll("button,textarea");
  fields.forEach(field=>field.disabled=true);
  try{
    if(dy){
      entry.saving=true;
      try{await host.interactDouyin(entry.work,entry.item,entry.target.root,"reply",entry.saved);}
      finally{entry.saving=false;}
      return;
    }
    await host.sendSavedReview(entry.work,[{manual:true,id:entry.item.id,draft:text,editor:text,version:revision}]);
  }finally{
    fields.forEach(field=>field.disabled=false);
    updateSend();
  }
};
$("saveDraft").onclick=async()=>{
  const entry=editing;
  entry.saving=true;
  updateSend();
  $("saveDraft").disabled=true;
  try {
    entry.saved=await request("draft",{target:entry.target,save:{text:$("draft").value,revision:entry.saved.revision}});
    statusText(dirty()?"仍有未保存的修改":"已保存到本机");
  } catch(e){statusText(e.message);}
  finally {entry.saving=false;$("saveDraft").disabled=false;updateSend();}
};
$("dismiss").onclick=()=>{cancelProposal();statusText(dirty()?"尚未保存":"已丢弃建议");};
$("accept").onclick=()=>{
  if($("draft").value&&!confirm("用这条建议替换编辑框里的内容？保存后才会更新本机草稿。"))return;
  $("draft").value=$("suggestion").textContent;
  updateSend();
  cancelProposal();
  statusText("已采用，尚未保存");
  $("draft").focus();
};
$("generate").onclick=async()=>{
  if(pending){cancelProposal();statusText("已停止等待，原草稿保留");return;}
  if(!config?.ready){openSettings();return;}
  const {item,target,work}=editing;
  const comment={author:item.author,message:item.text};
  if(work.dynamic){
    if(work.desc)comment.dynamic_text=work.desc;
  }else if(editing.work.account){
    if(editing.work.ownerNote===undefined){statusText("请先读取号主备注。");return;}
    if(editing.work.ownerNote)comment.owner_note=editing.work.ownerNote;
  }
  if(target.id!==editing.parent?.id) comment.root=editing.parent?.text;
  cancelProposal();
  const controller=new AbortController();
  pending=controller;
  $("generate").textContent="取消生成";
  const reading=work.account&&work.readingProof;
  statusText(reading?"正在参考作品解读生成建议…":"正在生成，不影响编辑…");
  try {
    let result;
    if(reading){
      result=await request("work-draft",{account:work.account,login:host.state.account.revision,work:work.id,
        comment:item.id,checked:item.pictureChecked,revision:config.revision,confirm:reading},controller.signal);
      if(pending===controller&&reading!==work.readingProof)throw Error("作品解读已变化，请核对后重新生成。");
    }else if(work.account&&hasPictures(item)){
      result=await picture(work,item,"draft",controller.signal,{revision:config.revision});
    }else{
      result=await request("generate",{target,comment,revision:config.revision},controller.signal);
    }
    if(pending!==controller || result.revision!==config.revision) return;
    if (result.source==="station") updateConfig({...config,station_model:result.model});
    $("suggestion").textContent=result.text;
    $("proposal").scrollTop=0;
    $("proposal").hidden=false;
    $("editor").scrollTop=0;
    statusText(result.notice || (result.source==="station"?(result.inherit?"工作站 · 已继承人格":"工作站 · 未继承人格"):"独立 AI")+(reading?" · 已参考作品解读":"")+" · 请核对后采用");
  }catch(e){
    if(pending===controller){
      statusText(e.message);
      if(config.source==="station" || e.status===409){
        try {
          const current=await request("settings",undefined,controller.signal);
          if(pending===controller) updateConfig(current);
        } catch { /* Keep the generation error visible. */ }
      }
    }
  }
  finally{
    if(pending===controller){
      pending=null;
      $("generate").textContent="生成建议";
      if(editing && (dy||editing.work.account))void host.loadWorkUsage(editing.work);
    }
  }
};

const pictureStates=new Map();
function clearPictures(){
  for(const v of pictureStates.values())v.controller?.abort();
  pictureStates.clear();
}
function hasPictures(row){return row.images?.length||row.rootImage||row.missingImage;}
function picture(work,row,action,signal,extra={}){
  if((work.dynamic?host.currentWork()!==work:!host.state.works.includes(work))||work.account!==host.state.account.mid)throw Error("账号或作品已变化。");
  return request("picture",{action,work:work.id,comment:row.id,account:work.account,login:host.state.account.revision,
    checked:row.pictureChecked,...extra},signal);
}
function pictureControl(actions,content,work,row){
  if(row.missingImage){
    content.append(element("small","cw-status error","评论图片不完整，请刷新评论后核对。"));
    return;
  }
  const key=JSON.stringify([work.scope,work.id,row.id,row.pictureChecked]);
  const state=pictureStates.get(key);
  if(state?.text)content.append(element("p","cw-message-body","图片识别 · "+state.text));
  if(state?.error)content.append(element("small","cw-status error",state.error));
  const control=button(state?.controller?"停止识别":state?.text?"收起识别":"识别图片","quiet",async()=>{
    if(state?.controller){state.controller.abort();return;}
    if(state?.text){pictureStates.delete(key);host.render();return;}
    const controller=new AbortController();
    const entry={controller};
    pictureStates.set(key,entry);
    host.render();
    try{
      let plan=await picture(work,row,"preview",controller.signal);
      if(!plan.text){
        if(!confirm("确认 "+plan.model+" 支持图像输入，并允许识别这条评论和所属主评论的 "+plan.count+" 张附件？\n图片或动图采样帧将交给模型，可能产生费用。识别结果保存在本机，可用于回复，不会直接发送评论。"))return;
        plan=await picture(work,row,"identify",controller.signal,{confirm:plan.proof});
      }
      if(controller.signal.aborted)return;
      entry.text=plan.text;
      host.clearPictureWarning(work);
    }catch(e){entry.error=controller.signal.aborted?"已停止识别。":e.message;}
    finally{
      entry.controller=null;
      if(pictureStates.get(key)===entry&&host.state.page==="works")host.render();
      void host.usageBoard.refresh();
      if(host.state.works.includes(work))void host.loadWorkUsage(work);
    }
  });
  actions.append(control);
}
return {
  pictureControl,settings, loadSettings, leaving, leaveDraft, showAccount, hasDraftChanges:dirty,
  resetAccount(){
    clearPictures();
    if(!editing||(!dy&&!editing.work.account))return;
    cancelProposal();
    editing=null;
    $("draft").value="";
    editor.remove();
  },
  independent:()=>config?.source!=="station",
  source:()=>$("providerLabel").textContent,
  replyButtons(actions,work,row,root){
    if(!row.placeholder) actions.append(
      button("回复","quiet",()=>editComment(work,row,root,false)),
      button("AI 回复","quiet",()=>editComment(work,row,root,true),"spark"));
  },
  attachEditor(content,work,row){
    if(editing?.work===work && editing.target.id===row.id)content.append(editor);
  }
};
};
