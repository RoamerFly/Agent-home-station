"use strict";

window.attachDouyinReview = function(local, host, assistant, root) {
  const {state, currentWork, reviewKey, openWork, loadRounds} = host;
  const {button, element} = host.ui;
  const call = (path, data) => local.ai(path, {login:state.account.revision, ...data});
  let sequence=0;
  local.loadInteraction = async () => {
    const ticket=++sequence;
    const account=state.account;
    state.automation=null;
    host.error("automation");
    if (!account?.comments_enabled || account.attempt_id) return;
    try {
      const settings=await call("interaction",{action:"read"});
      if (ticket===sequence && state.account?.revision===account.revision) state.automation=settings;
    } catch (e) {
      if (ticket===sequence && state.account?.revision===account.revision) host.error("automation",e);
    } finally {
      if (ticket===sequence && state.page==="settings" && !state.accountPage) host.render();
    }
  };
  local.saveKeywords = async (current,keywords) => {
    if (typeof keywords!=="string" || current!==state.automation) throw Error("请重新读取互动设置。");
    const login=state.account.revision;
    ++sequence;
    try {
      const next=await call("interaction",{action:"keywords",revision:current.revision,keywords});
      if (login!==state.account?.revision) return false;
      ++sequence;
      state.automation=next;
      if (next.revision!==current.revision) {
        for (const rows of state.reviews.values()) for (const row of rows) row.selected=false;
      }
    } catch (e) {
      if (login!==state.account?.revision) return false;
      await local.loadInteraction();
      throw e;
    }
  };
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
        (job.filtered?"\n已按关键词跳过 "+job.filtered+" 条评论。":"")+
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
    return confirmRound(work,key,args);
  };
  local.batchLikes = async work => {
    check(work);
    const key=reviewKey(work);
    if ((state.reviews.get(key)||[]).some(row=>row.draft!==row.editor)||assistant.hasDraftChanges()) throw Error("请先保存全部修改。");
    return confirmRound(work,key,{work:work.id,operation:"like"});
  };
  function exclusions(round) {
    const names={filtered:"命中关键词",self:"本人",unknown:"归属或信息不明",manual:"手动取消过",liked:"已点赞",pending:"待核对"};
    const counts=Object.entries(names).filter(([k])=>round.skipped?.[k]).map(([k,v])=>v+" "+round.skipped[k]+" 条");
    return counts.length?"跳过"+counts.join("、")+"。":"";
  }
  async function confirmRound(work,key,args) {
    const {round,proof} = await call("delivery",{action:"preview",...args});
    const likes=round.operation==="like";
    if (likes && !round.items?.length) throw Error("没有可点赞的评论。"+exclusions(round)+(round.skipped?.unknown?"请刷新评论或回复后再核对。":""));
    if (currentWork()!==work || state.page!=="works") return;
    const dialog=element("dialog","cw-cleanup cw-cleanup-confirm");
    dialog.setAttribute("aria-label",likes?"核对点赞范围":"核对发送内容");
    const back=button(likes?"返回":"返回修改","",()=>dialog.close());
    back.autofocus=true;
    const items=element("div","cw-cleanup-results");
    for (const row of round.items) items.append(element("article","cw-comment",
      element("b","",row.author+" · 评论 "+row.id),element("p","",row.text),likes?null:element("p","cw-message-body","回复 · "+row.draft)));
    dialog.append(element("h3","",likes?"为这 "+round.items.length+" 条评论点赞？":"向抖音发送 "+round.items.length+" 条公开回复？"),
      element("p","",round.title+" · "+work.id),items,
      element("p","muted",likes?"仅处理已同步的主评论和楼中楼。"+exclusions(round)+"提交时会再次核对，已点赞和失效项会跳过。可在执行回合取消剩余任务。":"请逐条核对评论和回复。遇到异常会停止后续提交。可在执行回合取消剩余任务。"),
      element("div","cw-tools",back,button(likes?"确认点赞":"确认发送到抖音","primary",()=>dialog.close("approve"))));
    root.append(dialog);
    const decision=new Promise(resolve=>dialog.addEventListener("close",()=>resolve(dialog.returnValue),{once:true}));
    dialog.showModal();
    const approved=await decision;
    dialog.remove();
    if (approved!=="approve"||currentWork()!==work||key!==reviewKey(work)) return;
    return call("delivery",{action:"start",...args,confirm:proof});
  }
  local.deliveryRounds = async () => {
    const data=await call("delivery",{action:"list"});
    return (data.rounds||[]).map(d=>({...d,workID:d.work_id,delivery:true,comments:d.items}));
  };
  local.deliverySummary = group => {
    const count=(...states)=>group.items.filter(row=>states.includes(row.state)).length;
    const skipped=count("already","skipped");
    return group.operation==="like"?"新增点赞 "+count("liked")+" / "+group.items.length+(skipped?" · 执行时跳过 "+skipped:""):
      "收到回复编号 "+count("accepted")+" / "+group.items.length;
  };
  local.deliveryDetail = (group,work) => {
    const likes=group.operation==="like";
    const details=element("section","cw-timeline",element("h3","",likes?"评论点赞":"评论回复"),
      element("p","muted",likes?exclusions(group)+"取消回合只停止后续操作。待核对项可在作品评论中核对点赞。":"已提交的回复无法通过取消回合撤回。结果待核对时请查看抖音原页面。"),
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
    const names={liked:"已点赞",already:"原已点赞，已跳过",skipped:"评论或状态已变化，已跳过",queued:"等待提交",submitting:"正在提交",accepted:"回复编号",failed:"未确认",uncertain:"待核对",cancelled:"未提交"};
    const list=element("section","cw-comments",element("h3","",group.title));
    for(const item of group.items) list.append(element("article","cw-comment",element("b","",item.author+" · "+item.id),
      element("p","",item.text),likes?null:element("p","cw-message-body","回复 · "+item.draft),
      element("small","",names[item.state]+" "+(item.reply_id||item.reason||""))));
    return element("div","cw-panel cw-round-details",details,list);
  };
  Object.assign(local.statuses,{running:"执行中",completed:"已完成",changed:"设置已变化",partial:"未全部完成",cancelled:"已取消",interrupted:"已中断"});
};
