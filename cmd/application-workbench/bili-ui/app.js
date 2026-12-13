"use strict";
const $ = id => document.getElementById(id);
const token = location.hash.slice(1) || sessionStorage.getItem("session");
if (token) sessionStorage.setItem("session", token);
history.replaceState(null, "", "/");
const post = (path, body, signal) => fetch(path, {signal, method: "POST", headers: {"X-Workbench":token}, body});
function report(message="") {
  $("notice").hidden = !message;
  $("notice").textContent = message;
}
async function connect() {
  const res = await post("/session");
  if (!res.ok) throw Error();
  await res.text();
  throw Error();
}
connect().catch(() => report("本机连接已断开。请重新打开 Bilibili.exe。"));

const element = (tag, text, cls="") => {
  const e = document.createElement(tag);
  e.className = cls;
  if (text != null) e.textContent = text;
  return e;
};
const dateText = n => n > 0 ? new Date(Number(n)*1000).toLocaleString("zh-CN",{hour12:false}) : "";
function row(item, active) {
  const isMain = active !== undefined;
  const node = element(isMain ? "button" : "article", null, "row");
  const name = item.member.uname || "未记录昵称";
  const head = element("span", null, "author");
  head.append(element("span",Array.from(name)[0],"avatar"), element("b",name),
    element("time",dateText(item.ctime)),element("span",item.like+" 赞","likes"));
  node.append(head,element("span",item.content.message || "（无文字内容）","message"));
  if (isMain) {
    node.setAttribute("aria-current",String(active));
    node.append(element("span",item.rcount+" 条回复","info"));
    node.onclick = () => load({...state, root:item.rpid_str, sub:1},true);
  } else if (item.parent_str && item.parent_str !== state.root) {
    node.append(element("span","回复评论 "+item.parent_str,"info"));
  }
  if (!isMain) {
    const reply = element("button","写回复","reply");
    reply.onclick = () => editComment(item);
    node.append(reply);
  }
  return node;
}
function pager(id,page,key) {
  const area = $(id);
  area.replaceChildren();
  if (!page || page.count <= page.size) return;
  const change = (text,n) => {
    const b = element("button",text);
    b.disabled = !n;
    b.onclick = () => load({...state,[key]:n,...(key==="main"?{sub:1,root:""}:{})},key==="sub");
    return b;
  };
  area.append(change("上页",page.number-1),element("span",page.number+" / "+Math.ceil(page.count/page.size)),change("下页",page.next_page));
}
let state = null, generation = 0;
async function fetchPage(next, replies) {
  const params = new URLSearchParams({sort:next.sort,page:replies?next.sub:next.main,size:next.size,root:replies?next.root:""});
  const response = await post("/api/comments?"+params,next.file);
  if (!response.ok) throw Error(response.status===400 ? await response.text() : "读取失败，请重新打开工作台。");
  return response.json();
}
async function load(next, keep=false) {
  const seq = ++generation;
  report();
  try {
    const main = keep ? state.data : await fetchPage(next,false);
    if (seq!==generation) return;
    next.root ||= main.replies?.[0]?.rpid_str || "";
    const thread = next.root ? await fetchPage(next,true) : null;
    if (seq!==generation) return;
    if (thread && !thread.root) throw Error("评论文件已变化，请重新选择。");
    if (!leaveDraft()) return;
    state = {...next,data:main,thread};
    $("start").hidden = true;
    $("desk").hidden = false;
    $("work").textContent = (next.demo ? "示例作品  " : "") + main.bvid;
    $("date").textContent = "快照时间  " + dateText(main.synced_at);
    $("size").value = next.size;
    for (const id of ["time","hot"]) $(id).setAttribute("aria-pressed",String(next.sort===id));
    $("count").textContent = "主评论 "+(main.page?.count || 0);
    const list = $("list");
    if (!keep) {
      list.replaceChildren(...(main.replies||[]).map(c=>row(c,c.rpid_str===next.root)));
      if (!list.childElementCount) list.append(element("p",main.comments_closed?"该作品已关闭评论":"这份快照没有主评论","empty"));
      list.scrollTop=0;
      pager("pages",main.page,"main");
    } else {
      main.replies.forEach((c,i)=>list.children[i].setAttribute("aria-current",String(c.rpid_str===next.root)));
    }
    $("thread").textContent = "回复链 "+(thread?.page.count || 0);
    const stream = $("replies");
    stream.replaceChildren();
    if (thread) {
      const first = row(thread.root);
      first.classList.add("root");
      stream.append(first,...thread.replies.map(c=>row(c)));
    }
    if (!thread?.page.count) stream.append(element("p",thread?"这条评论暂无回复":"暂无可查看的回复","empty"));
    stream.scrollTop=0;
    if (thread) editComment(thread.root);
    pager("more",thread?.page,"sub");
  } catch (e) {
    if (seq===generation) report(e.message || "无法读取文件，请重新选择。");
  }
}
const openFile = (file,demo=false) => file && load({file,demo,sort:"time",size:20,main:1,root:"",sub:1});
$("open").onclick = $("choose").onclick = ()=>$("pick").click();
$("pick").onchange = e=>{openFile(e.target.files[0]);e.target.value="";};
$("reset").onclick = ()=>{
  if (!leaveDraft()) return;
  generation++;
  state=null;
  $("list").replaceChildren();
  $("replies").replaceChildren();
  $("desk").hidden=true;
  $("start").hidden=false;
  report();
};
for (const id of ["time","hot"]) $(id).onclick=()=>load({...state,sort:id,main:1,sub:1,root:""});
$("size").onchange = e=>{
  const size=e.target.valueAsNumber;
  if (!Number.isSafeInteger(size) || size<1) {e.target.value=state.size;report("每页条数请填写正整数。");return;}
  load({...state,size,main:1,sub:1,root:""});
};
document.ondragover=e=>{e.preventDefault();document.body.classList.add("drag");};
document.ondragleave=()=>document.body.classList.remove("drag");
document.ondrop=e=>{e.preventDefault();document.body.classList.remove("drag");openFile(e.dataTransfer.files[0]);};
$("demo").onclick=()=>{
  const comments=[
    {id:"101",time:1770451200,author:"风里有光",message:"开场那段海边日出是几点拍的？天色太漂亮了。",likes:26},
    {id:"102",time:1770451900,author:"山间放映室",message:"五点半到的机位，等了大概二十分钟。",likes:8,root:"101",parent:"101"},
    {id:"103",time:1770452500,author:"风里有光",message:"谢谢！下次也去试试。",likes:2,root:"101",parent:"102"},
    {id:"104",time:1770447600,author:"北岛",message:"最喜欢最后的长镜头，只留下海浪的声音。",likes:43},
    {id:"105",time:1770444000,author:"麦田",message:"想看一期调色过程。",likes:9}
  ];
  openFile(new Blob([JSON.stringify({version:1,application:"bilibili",bvid:"BV1DEMO00001",synced_at:1770453000,comments})]),true);
};
