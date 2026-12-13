"use strict";

window.attachDouyinReview = function(local, host, assistant, root) {
  const {state, currentWork, reviewKey, openWork, loadRounds} = host;
  const {button, element} = host.ui;
  const call = (path, data) => local.ai(path, {login:state.account.revision, ...data});
  function check(work) {
    if (!state.works.includes(work) || !state.account.comments_enabled || state.account.attempt_id) throw Error("账号、授权或作品已变化。");
  }
  local.review = (work, action, extra={}) => {
    check(work);
    return call("review",{action,work:work.id,...extra});
  };
  local.beginReview = async (work, previous, resume) => {
    if (!assistant.leaveDraft()) return;
    const args = {previous:previous?.id||"",resume};
    const {job, proof, unknown} = await local.review(work,"preview",args);
    if (currentWork() !== work || state.page !== "works" || state.accountPage) return;
    if (job.total && !confirm("为《"+work.title+"》的 "+job.total+" 条评论生成待审草稿？\n"+
        (job.source==="station"?"工作站 AI":"独立 AI")+" · "+job.model+" 将收到已同步的昵称、正文和相关主评论，可能产生费用。\n"+
        "保留已有草稿。请核对本人评论和其他渠道已回复的内容。生成后不会自动发送。"+
        (unknown?"\n跳过 "+unknown+" 条信息不完整的评论。":""))) return;
    return local.review(work,"start",{...args,confirm:proof});
  };
  local.saveReview = async (work, rows) => {
    for (const row of rows) {
      if (row.editor === row.draft) continue;
      check(work);
      const target = {login:state.account.revision,work:work.id,root:row.root,id:row.id};
      const saved = await local.ai("draft",{target,save:{text:row.editor,revision:row.version}});
      row.draft = saved.text;
      row.version = saved.revision;
    }
  };
  local.sendReview = async (work,rows) => {
    check(work);
    const key = reviewKey(work);
    if ((state.reviews.get(key)||[]).some(row=>row.draft!==row.editor)||assistant.hasDraftChanges()) throw Error("请先保存全部修改。");
    const args = {work:work.id,job:state.reviewJobs.get(key)?.id,drafts:rows.map(({id,version})=>({id,version}))};
    const {round,proof} = await call("delivery",{action:"preview",...args});
    if (currentWork()!==work || state.page!=="works") return;
    const dialog=element("dialog","cw-cleanup cw-cleanup-confirm");
    dialog.setAttribute("aria-label","核对发送内容");
    const back=button("返回修改","",()=>dialog.close());
    back.autofocus=true;
    const items=element("div","cw-cleanup-results");
    for (const row of round.items) items.append(element("article","cw-comment",
      element("b","",row.author+" · 评论 "+row.id),element("p","",row.text),element("p","cw-message-body","回复 · "+row.draft)));
    dialog.append(element("h3","","向抖音发送 "+round.items.length+" 条公开回复？"),
      element("p","",round.title+" · "+work.id),items,
      element("p","muted","请逐条核对评论和回复。遇到异常会停止后续提交。可在执行回合取消剩余任务。"),
      element("div","cw-tools",back,button("确认发送到抖音","primary",()=>dialog.close("approve"))));
    root.append(dialog);
    const decision=new Promise(resolve=>dialog.addEventListener("close",()=>resolve(dialog.returnValue),{once:true}));
    dialog.showModal();
    const approved=await decision;
    dialog.remove();
    if (approved!=="approve"||currentWork()!==work||key!==reviewKey(work)) return;
    return call("delivery",{action:"start",...args,confirm:proof});
  };
  local.deliveryRounds = async () => {
    const data=await call("delivery",{action:"list"});
    return (data.rounds||[]).map(d=>({...d,workID:d.work_id,delivery:true,comments:d.items}));
  };
  local.deliveryDetail = (group,work) => {
    const details=element("section","cw-timeline",element("h3","","评论回复"),
      element("p","muted","已提交的回复无法通过取消回合撤回。结果待核对时请查看抖音原页面。"),
      work?button("查看作品评论","quiet",()=>openWork(work.id)):null);
    if(group.state==="running") {
      const stop=button(group.stopping?"取消中…":"取消回合","quiet",async()=>{
        stop.disabled=true;
        try{await call("delivery",{action:"cancel",job:group.id});}
        catch(e){host.error("rounds",e);}
        await loadRounds();
      });
      stop.disabled=!!group.stopping;
      details.append(stop);
    }
    const names={queued:"等待提交",submitting:"正在提交",accepted:"回复编号",failed:"未确认",uncertain:"待核对",cancelled:"未提交"};
    const list=element("section","cw-comments",element("h3","",group.title));
    for(const item of group.items) list.append(element("article","cw-comment",element("b","",item.author+" · "+item.id),
      element("p","",item.text),element("p","cw-message-body","回复 · "+item.draft),
      element("small","",names[item.state]+" "+(item.reply_id||item.reason||""))));
    return element("div","cw-panel cw-round-details",details,list);
  };
  Object.assign(local.statuses,{running:"执行中",completed:"已完成",changed:"设置已变化",partial:"未全部完成",cancelled:"已取消",interrupted:"已中断"});
};
