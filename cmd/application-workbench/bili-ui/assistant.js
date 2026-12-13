"use strict";

let config, editing, pending, configTask;
async function request(path, data, signal) {
  const response = await post("/api/"+path, JSON.stringify(data),signal);
  if (!response.ok) throw Error((await response.text()).trim() || "本机连接失败，请重新打开工作台。");
  return response.json();
}
const statusText = text => { $("draftStatus").textContent=text; };
const settingsText = text => { $("settingsStatus").textContent=text; };
function updateConfig(next) {
  if(config && config.revision!==next.revision) cancelProposal();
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
  $("independentFields").hidden=$("independentFields").disabled=connected;
  $("stationFields").hidden=!connected;
  $("inherit").disabled=!connected;
  if (!connected) $("inherit").checked=false;
  $("probeNote").textContent=connected?"仅检查工作站授权":"仅读取模型列表";
  $("forget").hidden=!config.has_key || config.source==="station";
}
$("source").onchange=()=>{
  $("inherit").checked=$("source").value==="station" && config.previous_inheritance;
  $("credential").value="";
  showSource();
  settingsText("");
};
function fillSettings(v) {
  updateConfig(v);
  $("source").value=v.source||"independent";
  $("inherit").checked=v.inherit;
  $("provider").value=v.provider;
  $("endpoint").value=v.base_url;
  $("model").value=v.model;
  $("thinking").value=v.thinking;
  $("role").value=v.role;
  $("credential").value="";
  $("credential").placeholder=v.has_key?"已保存，留空可保留当前密钥":"本机免密服务可留空";
  showSource();
  showProvider();
}
$("endpoint").oninput=()=>{
  if ($("endpoint").value.trim()!==config.base_url) $("credential").value="";
};
$("provider").onchange=()=>{
  $("credential").value="";
  $("endpoint").value=config.provider===$("provider").value?config.base_url:"";
  showProvider();
};
async function openSettings(){
  try {
    const v=await request("settings");
    fillSettings(v);
    settingsText(v.notice || (v.ready?"当前模型为 "+(v.station_model||v.model):""));
    $("settings").showModal();
    $("settings").scrollTop=0;
  } catch(e){report(e.message);}
}
$("settingsButton").onclick=$("providerLabel").onclick=openSettings;
$("closeSettings").onclick=()=>$("settings").close();
$("settings").onclose=()=>{
  $("credential").value="";
  configTask?.abort();
};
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
      if(action==="save") $("settings").close();
      else settingsText("已清除本机保存的密钥。");
    }
  } catch(e){if(!controller.signal.aborted) settingsText(e.message);}
  finally {configTask=null;inputs.forEach(e=>e.disabled=false);showSource();}
}
$("aiForm").onsubmit=e=>{e.preventDefault();configure("save");};
$("forget").onclick=()=>{if(confirm("清除独立 AI 的已保存密钥？本地草稿会保留。")) configure("forget");};
$("probe").onclick=()=>{if($("aiForm").reportValidity()) configure("probe");};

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
async function editComment(item) {
  if(editing?.item===item){$("draft").focus();return;}
  if(!leaveDraft()) return;
  const target={scope:state.demo?"demo":"offline",work:state.data.bvid,id:item.rpid_str};
  const entry={target,item};
  editing=entry;
  $("editor").hidden=false;
  $("to").textContent="回复 "+(item.member.uname||"未记录昵称")+" 的草稿";
  $("draft").disabled=$("saveDraft").disabled=$("generate").disabled=true;
  statusText("正在读取草稿…");
  try {
    const [saved,v]=await Promise.all([request("draft",{target}),request("settings")]);
    if(editing!==entry) return;
    entry.saved=saved;
    updateConfig(v);
    $("draft").value=saved.text;
    $("draft").disabled=$("saveDraft").disabled=$("generate").disabled=false;
    statusText(saved.text?"已读取本机草稿":"仅保存到本机");
  } catch(e){if(editing===entry)statusText(e.message);}
}
$("draft").oninput=()=>statusText(dirty()?"尚未保存":"仅保存到本机");
$("saveDraft").onclick=async()=>{
  const entry=editing;
  entry.saving=true;
  $("saveDraft").disabled=true;
  try {
    entry.saved=await request("draft",{target:entry.target,save:{text:$("draft").value,revision:entry.saved.revision}});
    statusText(dirty()?"仍有未保存的修改":"已保存到本机");
  } catch(e){statusText(e.message);}
  finally {entry.saving=false;$("saveDraft").disabled=false;}
};
$("dismiss").onclick=()=>{cancelProposal();statusText(dirty()?"尚未保存":"已丢弃建议");};
$("accept").onclick=()=>{
  if($("draft").value&&!confirm("用这条建议替换编辑框里的内容？保存后才会更新本机草稿。"))return;
  $("draft").value=$("suggestion").textContent;
  cancelProposal();
  statusText("已采用，尚未保存");
  $("draft").focus();
};
$("generate").onclick=async()=>{
  if(pending){cancelProposal();statusText("已停止等待，原草稿保留");return;}
  if(!config?.ready){openSettings();return;}
  const {item,target}=editing;
  const comment={author:item.member.uname,message:item.content.message};
  if (target.id!==state.root) comment.root=state.thread.root.content.message;
  cancelProposal();
  const controller=new AbortController();
  pending=controller;
  $("generate").textContent="取消生成";
  statusText("正在生成，不影响编辑…");
  try {
    const result=await request("generate",{target,comment,revision:config.revision},controller.signal);
    if(pending!==controller || result.revision!==config.revision) return;
    if (result.source==="station") updateConfig({...config,station_model:result.model});
    $("suggestion").textContent=result.text;
    $("proposal").scrollTop=0;
    $("proposal").hidden=false;
    $("editor").scrollTop=0;
    statusText((result.source==="station"?(result.inherit?"工作站 · 已继承人格":"工作站 · 未继承人格"):"独立 AI")+" · 请核对后采用");
  }catch(e){
    if(pending===controller){
      statusText(e.message);
      if(config.source==="station"){
        try {
          const current=await request("settings",undefined,controller.signal);
          if(pending===controller) updateConfig(current);
        } catch { /* Keep the generation error visible. */ }
      }
    }
  }
  finally{if(pending===controller){pending=null;$("generate").textContent="生成建议";}}
};
