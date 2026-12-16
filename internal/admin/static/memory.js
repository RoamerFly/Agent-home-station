(() => {
 'use strict';
 const api=(...a)=>window.WechatAdmin.api(...a);
 const {element: el, button} = window.WechatControls;
 function field(parent,label,value='',type='text'){const l=el(parent,'label',label),n=el(l,type==='textarea'?'textarea':'input');if(type!=='textarea')n.type=type;n.value=value;return n}
 const names={fact:'事实',preference:'偏好',episode:'事件',lesson:'经验'},states={active:'有效',conflicted:'待核实',superseded:'已更正',deleted:'已遗忘'};
 function memoryState(item){
  if(item.status==='active' && item.commitment_state){
   const label={open:'约定待办',ended:'约定已结束',cancelled:'约定已取消'}[item.commitment_state];
   if(label)return label;
  }
  return states[item.status]||item.status||'已保存';
 }
 function showMemoryDetail(title,data){
  const p=window.WechatDialogs.open({title});
  if(data.detail){
   for(const item of [data,...(data.revisions||[])]){const card=el(p.body,'article',undefined,'conversation-summary');el(card,'h3',(item===data?'当前内容':'此前内容')+' · 第 '+item.version+' 版');el(card,'p',item.detail,'round-body');el(card,'p',memoryState(item),'hint');for(const ref of item.sources||[])if(ref.quote)el(card,'blockquote',ref.quote)}
  }else{
   el(p.body,'p',(data.events||0)+' 条来源 · '+(data.entries||0)+' 条长期记忆');
   const jobs=data.jobs||[];if(!jobs.length)el(p.body,'p','暂无需要整理的会话。','hint');
   for(const job of jobs){const card=el(p.body,'article',undefined,'conversation-summary');el(card,'h3',({idle:'整理完成',running:'正在整理',pending:'等待整理',failed:'整理未完成',budget_wait:'今日整理额度已用完'})[job.state]||'等待更新');el(card,'p','待整理 '+(job.pending_sources||0)+' 条消息');if(job.updated)el(card,'p','更新于 '+window.WechatActivity.time(job.updated),'hint');if(job.state==='failed')el(card,'p','请检查记忆服务配置后重试。','hint')}
  }
 }
 const person=id=>window.WechatNames?.display(id,'群成员')||'群成员';
 function relationParticipant(item,assertion,side){const id=side==='object'?assertion.object:assertion.subject,known=(item.sources||[]).find(ref=>ref.sender===id);if(known)return known.sender_name||person(id);if(side==='object'&&assertion.object_basis==='literal')return assertion.object_text||id;if(side==='object'&&assertion.object_basis==='relative')return relationParticipant(item,assertion,'subject')+'的'+(assertion.object_text||assertion.predicate);if(side==='subject'&&assertion.subject_text&&!['我','你','您'].includes(assertion.subject_text))return assertion.subject_text;return person(id)}
 function relationLabel(item,a){const predicates={father:'父亲',mother:'母亲',spouse:'配偶',child:'子女',attribute:'相关信息',reports:'转述'};return relationParticipant(item,a,'subject')+' · '+(a.negated?'不是':'')+(predicates[a.predicate]||'关系信息')+' · '+relationParticipant(item,a,'object')}
 function relations(parent,item){for(const a of item.assertions||[]){const row=el(parent,'div',undefined,'conversation-summary');el(row,'strong',relationLabel(item,a));el(row,'p',({explicit:'明确陈述',reported:'他人转述',corrected:'已更正',uncertain:'尚未确定'})[a.state]||'待核对','hint');const reporter=(item.sources||[]).find(ref=>ref.sender===a.asserted_by);el(row,'p','陈述者：'+(reporter?.sender_name||person(a.asserted_by)),'hint')}}
 async function source(scope,id,expectedRevision) {
  const p=window.WechatDialogs.open({title:'原始来源'}),status=el(p.body,'p','正在读取…','hint');
  try {
   const suffix=expectedRevision>0?'?revision='+encodeURIComponent(expectedRevision):'';
   const e=await api('/api/memory/'+encodeURIComponent(scope)+'/sources/'+encodeURIComponent(id)+suffix);
   if(!p.alive())return;
   if(expectedRevision>0 && e.revision!==expectedRevision){status.textContent='来源已更新，无法核对当时的原话。';return}
   const meta=[e.sender_name||person(e.sender),window.WechatActivity?.time(e.at)||e.at,e.complete?'完整原文':'旧记录，完整性未知','版本 '+e.revision];
   if(expectedRevision===0)meta.push('未记录当时版本，以下为当前原文');
   status.textContent=meta.join(' · ');
   if(e.addressees?.length)el(p.body,'p','对话对象：'+e.addressees.map(person).join('、'),'hint');
   for(const m of e.incoming_media||[])el(p.body,'p','媒体上传者：'+person(m.uploader_id)+' · '+(({verified:'已读取',observed:'已观察',failed:'未读成功',pending:'等待读取'})[m.observation_state]||'待核对'),'hint');
   if(window.WechatAdmin.getConfig()?.desktop_ai?.source==='station'&&e.role==='user'&&e.revision>0){
    for(const [index,m] of (e.incoming_media||[]).entries()){
     const label=({file:'文件',voice:'语音',image:'图片',video:'视频'})[m.kind];
     if(!label||!m.source?.message_id||m.source.message_id!==e.message_id)continue;
     const row=el(p.body,'div',undefined,'dialog-actions');
     const action=button(row,'下载'+label+(m.filename?' · '+m.filename:''),async()=>{
      action.disabled=true;
      notice.textContent='正在核对原始收件和微信附件…';
      const account=window.WechatAccountContext?.id;
      try{
       const path='/api/memory/'+encodeURIComponent(scope)+'/sources/'+encodeURIComponent(id)+'/attachment';
       const response=await api(path,{method:'POST',json:{expected_revision:e.revision,media_index:index},download:true});
       const data=await response.blob();
       if(!p.alive()||account!==window.WechatAccountContext?.id||window.WechatAdmin.getConfig()?.desktop_ai?.source!=='station')return;
       if(!data.size||data.size!==Number(response.headers.get('Content-Length')))throw new Error('附件传输不完整，请重新下载。');
       const href=URL.createObjectURL(data),link=document.createElement('a');
       link.href=href;link.download=decodeURIComponent(response.headers.get('X-Wechat-Filename')||'attachment.bin');
       link.click();setTimeout(()=>URL.revokeObjectURL(href),60000);
       const variant=response.headers.get('X-Wechat-Variant');
       notice.textContent='已请求浏览器保存 · '+(({original:'原件',encoded:'微信编码语音',standard:'标准图片',normal:'普通视频',normal_cdn_rendition:'平台转码视频'})[variant]||'平台版本')+' · '+data.size+' 字节';
      }catch(error){if(p.alive())notice.textContent=error.message}finally{action.disabled=false}
     });
     button(row,'转发…',()=>forwardAttachment(scope,e,index,m.filename||label));
     const notice=el(row,'span','下载到本机无需授权模型。','hint');
     notice.setAttribute('role','status');
    }
   }
   el(p.body,'pre',e.text,'readable-full-text');
   if(e.role==='user'&&e.revision>0)button(p.body,'更正关系',()=>correctRelationship(scope,e));
  } catch(error){if(p.alive())status.textContent=error.message}
 }
 async function forwardAttachment(scope,event,index,label){
  const panel=window.WechatDialogs.open({title:'转发附件',subtitle:'核对接收会话后提交。定时转发会先暂存附件，到期时再次核对权限和来源。'});
  const account=window.WechatAccountContext?.id;
  el(panel.body,'strong',label);
  const status=el(panel.body,'p','正在读取可接收的会话…','hint');
  status.setAttribute('role','status');
  try{
   const {station_schedule:schedule}=await api('/api/agent');
   if(!panel.alive())return;
   if(account!==window.WechatAccountContext?.id||!schedule||!scope.endsWith('.'+schedule.source_scope))throw new Error('账号或 AI 来源已切换，请返回会话重新选择。');
   if(!schedule.targets?.length)throw new Error('请先配置回复范围。');
   const form=el(panel.body,'form',undefined,'reminder-editor');
   const target=el(el(form,'label','接收会话'),'select');
   target.required=true;
   target.add(new Option('请选择联系人或群聊',''));
   for(const id of schedule.targets){
    const name=window.WechatNames.display(id);
    target.add(new Option(name&&name!==id?name+' · '+id:id,id));
   }
   const mode=el(el(form,'label','转发时间'),'select');
   mode.add(new Option('立即转发','now'));
   mode.add(new Option('定时转发','later'));
   const date=field(form,'发送时间（本机时区）','','datetime-local');
   const summary=el(form,'p','','hint');
   const send=el(form,'button','确认转发','primary');
   send.type='submit';
   function refresh(){
    const later=mode.value==='later';
    date.parentElement.hidden=!later;
    date.required=later;
    send.disabled=!target.value;
    send.textContent=later?'确认定时转发':'确认立即转发';
    summary.textContent=target.value?'接收会话 · '+target.selectedOptions[0].text:'';
   }
   mode.addEventListener('change',refresh);
   target.addEventListener('change',refresh);
   refresh();
   status.textContent='需保持 Agent 运行和工作站连接。已提交微信的消息不能通过取消任务撤回。';
   const key=crypto.randomUUID();
   form.addEventListener('submit',async e=>{
    e.preventDefault();
    if(send.disabled||!form.reportValidity())return;
    if(account!==window.WechatAccountContext?.id){status.textContent='账号已切换，请重新打开来源。';return}
    const data={request_key:key,expected_revision:event.revision,media_index:index,target_thread_id:target.value,immediate:mode.value==='now'};
    if(!data.immediate){
     const due=new Date(date.value);
     if(!(due.getTime()>Date.now())){status.textContent='请选择未来的发送时间。';return}
     data.run_at=due.toISOString();
    }
    send.disabled=target.disabled=mode.disabled=date.disabled=true;
    status.textContent='正在核对附件和接收会话，请稍候…';
    try{
     const url='/api/memory/'+encodeURIComponent(scope)+'/sources/'+encodeURIComponent(event.id)+'/forward';
     const item=await api(url,{method:'POST',json:data});
     if(!panel.alive())return;
     form.replaceChildren();
     status.textContent=item.state==='waiting'?'已加入待发队列，请在「提醒任务」查看进度和微信回执。':'该任务已有记录，请在「提醒任务」核对状态。';
     el(form,'p',item.attachment.filename+' · '+item.attachment.bytes+' 字节 · '+item.reminder.target);
    }catch(error){
     if(!panel.alive())return;
     status.textContent=error.message+' 如提交结果不明，请先核对「提醒任务」。';
     target.disabled=mode.disabled=date.disabled=false;
     refresh();
    }
   });
  }catch(error){if(panel.alive())status.textContent=error.message}
 }
 function memoryChanged(scope){
  window.dispatchEvent(new CustomEvent('wechat-admin:memory-repaired',{detail:{scope}}));
 }
 async function correctRelationship(scope,event){
  const endpoint='/api/memory/'+encodeURIComponent(scope)+'/relationship-correction';
  const panel=window.WechatDialogs.open({title:'更正关系',subtitle:'以可信主人本人身份更正这条原话中的关系，原话保留。更正只写入当前会话，不发微信。'});
  const status=el(panel.body,'p','正在核对会话权限…','hint');status.setAttribute('role','status');
  try{
   const {owners}=await api(endpoint);
   if(!panel.alive())return;
   if(!owners.length){status.textContent='请先在 Agent 设置中指定可信用户，并允许该会话的回复和高权限操作。';return}
   el(panel.body,'pre',event.text,'readable-full-text');
   const requester=el(el(panel.body,'label','更正人（本人）'),'select');
   requester.add(new Option('请选择本人身份',''));
   for(const id of owners)requester.add(new Option(person(id)===id?id:person(id)+' · '+id,id));
   const relation=el(el(panel.body,'label','原话中需要更正的关系'),'select');
   const terms={father:['父亲','爸爸','爸'],mother:['母亲','妈妈','妈'],spouse:['爱人','丈夫','妻子','老公','老婆'],child:['孩子','儿子','女儿']};
   for(const [kind,words] of Object.entries(terms))for(const word of words)relation.add(new Option(word,kind+':'+word));
   relation.add(new Option('个人信息','attribute'));relation.add(new Option('转述','reports'));
   const literal=el(panel.body,'div',undefined,'field-grid'),phrase=field(literal,'关系词'),object=field(literal,'关系对象'),negated=field(literal,'否定这项关系','','checkbox');
   const detail=field(panel.body,'本人的更正说明','','textarea');
   const hint=el(panel.body,'p','','hint');
   function select(){
    const [,term]=relation.value.split(':');literal.hidden=!!term;
    hint.textContent=term?'请用第一人称说明，例如“这里说的是我的'+term+'”。':'请用第一人称写明完整关系，并填写原句中实际使用的关系词和对象。';
   }
   select();relation.addEventListener('change',select);
   panel.body.append(status);status.textContent='';
   const save=button(panel.body,'保存更正',async()=>{
    const id=requester.value,text=detail.value.trim(),[kind,term]=relation.value.split(':');
    const predicate=term||phrase.value.trim(),target=term||object.value.trim();
    if(!id||!text||!predicate||!target||!text.includes('我')||!text.includes(predicate)||!text.includes(target)){status.textContent='请选择本人身份，并在更正说明中写明关系和对象。';return}
    const assertion={subject:id,subject_basis:'speaker',subject_text:'我',predicate:kind,predicate_text:predicate,
     object:term?'relative:'+id+':'+kind:target,object_text:target,object_basis:term?'relative':'literal',negated:!term&&negated.checked};
    save.disabled=true;
    try{
     const ok=await window.WechatDialogs.confirmAction({title:'核对更正内容',message:id+' · '+text+'。保存后将清除本会话旧摘要。',confirmText:'确认保存'});
     if(!ok||!panel.alive())return;
     await api(endpoint,{method:'POST',json:{requester:id,original_event_id:event.id,expected_revision:event.revision,detail:text,assertions:[assertion]}});
     if(panel.alive()){save.hidden=true;status.textContent='更正已保存，可在全部记忆中查看原始依据。';memoryChanged(scope)}
    }catch(err){status.textContent=err.message}finally{save.disabled=false}
   },'primary');
  }catch(err){status.textContent=err.message}
 }
 function reviewSources(scope){
  const endpoint='/api/memory/'+encodeURIComponent(scope)+'/source-conflicts';
  const panel=window.WechatDialogs.open({title:'核查来源冲突',subtitle:'仅核查当前会话。暂停 Agent 后可隔离选中的异常记录，保留原文并清除过期摘要。'});
  const status=el(panel.body,'p','','hint'),list=el(panel.body,'div'),actions=el(panel.body,'div',undefined,'dialog-actions');
  status.setAttribute('role','status');
  const chosen=new Map(),controller=new AbortController();
  panel.dialog.addEventListener('close',()=>controller.abort(),{once:true});
  let after='',scanned=0,found=0,busy=false,done=false;
  function controls(){
   more.hidden=done;more.disabled=busy;isolate.disabled=busy||!chosen.size;
   isolate.textContent=chosen.size?'隔离所选（'+chosen.size+'）':'隔离所选';
  }
  async function load(){
   if(busy||done)return;
   busy=true;controls();
   try{
    let count;
    do{
     status.textContent='已核查 '+scanned+' 条，正在继续…';
     const params=new URLSearchParams({after,limit:'250'});
     const page=await api(endpoint+'?'+params,{signal:controller.signal});
     if(!panel.alive())return;
     scanned+=page.scanned;after=page.next||'';done=!after;count=page.items.length;found+=count;
     for(const item of page.items){
      const card=el(list,'article',undefined,'conversation-summary');
      const reason=item.reason==='source_identity_conflict'?'来源身份冲突':'发送者或时间与原始记录不一致';
      const check=field(card,reason+(item.reviewed?' · 已隔离':''),'','checkbox');
      check.disabled=item.reviewed;
      el(card,'p',[item.at,item.sender,item.message_id||item.event_id,'版本 '+item.revision].filter(Boolean).join(' · '),'hint');
      const {scope,event_id,message_id,revision,hash,reason:code}=item;
      if(item.native){
       const result=el(card,'p','','hint');result.setAttribute('role','status');
       const restore=button(card,'核对并恢复',async()=>{
        if(busy)return;
        busy=true;controls();
        try{
         const ok=await window.WechatDialogs.confirmAction({title:'核对这条原生消息',message:'将向本机微信服务读取这条消息。仅核实为旧编号复用时，才恢复本条来源并清除本会话旧摘要。不会补录其他消息或发送微信。',confirmText:'核对并恢复'});
         if(!ok||!panel.alive())return;
         const reply=await api('/api/memory/'+encodeURIComponent(scope)+'/restore-conflict',{method:'POST',json:{scope,event_id,message_id,revision,hash,reason:code}});
         if(!panel.alive())return;
         chosen.delete(event_id);check.checked=false;check.disabled=true;restore.hidden=true;
         result.textContent='已恢复原始来源，当前版本 '+reply.revision+'。旧的派生记忆需重新整理。';memoryChanged(scope);
        }catch(error){result.textContent=error.message}finally{busy=false;controls()}
       });
      }
      check.addEventListener('change',()=>{
       if(check.checked)chosen.set(event_id,{scope,event_id,message_id,revision,hash,reason:code});else chosen.delete(event_id);
       controls();
      });
     }
    }while(!count&&!done);
    status.textContent='已核查 '+scanned+' 条，发现 '+found+' 条异常。'+(done?'已查完。':'可继续核查后续记录。');
   }catch(err){if(panel.alive())status.textContent=err.message}finally{busy=false;controls()}
  }
  const more=button(actions,'继续核查',load);
  const isolate=button(actions,'隔离所选',async()=>{
   if(!chosen.size||busy)return;
   busy=true;controls();
   try{
    const items=[...chosen.values()];
    const ok=await window.WechatDialogs.confirmAction({title:'确认隔离 '+items.length+' 条来源',message:'这些来源将停止参与回忆，相关记忆标为待核实，本会话摘要清空。原文保留，不能在此自动撤销。',confirmText:'隔离来源',danger:true});
    if(!ok||!panel.alive())return;
    const result=await api(endpoint,{method:'POST',json:{items}});
    if(!panel.alive())return;
    status.textContent='已隔离 '+result.count+' 条来源。原文已保留。';list.replaceChildren();actions.hidden=true;memoryChanged(scope);
   }catch(err){status.textContent=err.message}finally{busy=false;controls()}
  },'danger');
  load();
 }
 function chooseCorrectionSource(scope,subject,onPick){
  const panel=window.WechatDialogs.open({title:'选择更正依据',subtitle:'从当前会话选择一条用来更正的原话。'});
  const form=el(panel.body,'form'),query=field(form,'搜索原话');
  el(form,'button','搜索','primary').type='submit';
  const status=el(panel.body,'p','','hint'),list=el(panel.body,'div');
  status.setAttribute('role','status');
  const more=button(panel.body,'加载更多',()=>load(false),'secondary');
  let cursor='',controller;
  async function load(reset){
   if(reset){controller?.abort();cursor='';list.replaceChildren()}
   const current=new AbortController();
   controller=current;more.disabled=true;status.textContent='正在读取…';
   const params=new URLSearchParams({query:query.value,originals:'true'});
   if(subject)params.set('subject',subject);
   if(cursor)params.set('cursor',cursor);
   try{
    const {page}=await api('/api/memory/'+encodeURIComponent(scope)+'?'+params,{signal:current.signal});
    if(!panel.alive()||controller!==current)return;
    for(const {event} of page.items){
     if(event?.role!=='user'||!event.text||(subject&&event.sender!==subject))continue;
     const row=el(list,'article',undefined,'conversation-summary');
     window.WechatDialogs.text(row,event.text,{title:'完整原话'});
     el(row,'p',[event.sender_name||person(event.sender),event.at].filter(Boolean).join(' · '),'hint');
     button(row,'选用这条',()=>{onPick({event_id:event.id,quote:event.text});panel.close()});
    }
    cursor=page.next_cursor||'';more.hidden=!page.has_more;
    status.textContent=list.childElementCount?'选择原话后可缩短引句。':cursor?'本页没有合适的原话，可继续查看。':'没有匹配的原话。';
   }catch(error){if(!current.signal.aborted&&panel.alive())status.textContent=error.message}
   finally{if(controller===current)more.disabled=false}
  }
  form.addEventListener('submit',event=>{event.preventDefault();load(true)});
  panel.dialog.addEventListener('close',()=>controller?.abort(),{once:true});load(true);
 }
 function correct(scope,m,reload,selectSource=false){const p=window.WechatDialogs.open({title:'更正长期记忆'}),form=el(p.body,'form'),content=field(form,'更正内容',m.detail,'textarea'),sourceFields=selectSource?el(form,'div',undefined,'memory-correction-source'):form,id=field(sourceFields,selectSource?'来源事件编号':'新来源事件编号'),quote=field(sourceFields,'该来源中的精确原句','','textarea'),status=el(form,'p','','hint');status.setAttribute('role','status');content.required=true;if(!m.manual){id.required=true;quote.required=true}
  if(selectSource){const picker=button(form,'从当前会话选择原话',()=>chooseCorrectionSource(scope,m.subject,source=>{id.value=source.event_id;quote.value=source.quote;status.textContent='已选取来源。请核对并按需要缩短精确引句。'}),'secondary');picker.type='button';const manual=el(form,'details',undefined,'disclosure');el(manual,'summary','手工填写来源编号（兼容）');manual.append(sourceFields)}
  const save=el(form,'button','保存更正','primary');save.type='submit';form.addEventListener('submit',async e=>{e.preventDefault();if(!form.reportValidity())return;save.disabled=true;try{await api('/api/memory/'+scope+'/entries/'+m.id,{method:'POST',json:{action:'correct',expected_revision:m.version,detail:content.value,sources:id.value?[{event_id:id.value.trim(),quote:quote.value}]:[]}});p.close();reload()}catch(e){status.textContent=e.message}finally{save.disabled=false}})
 }
 function experienceLabel(item){
  const state={open:'共同约定',ended:'已结束的约定',cancelled:'已取消约定'}[item.commitment_state];
  return state||(item.perspective==='source_statement'||item.perspective==='reported_statement'?'成员陈述':'聊过的事');
 }
 function experiencePanel(scope,onChanged,body){
  const alive=()=>body.isConnected,controls=el(body,'div',undefined,'memory-experience-controls'),viewLabel=el(controls,'label','查看'),viewPicker=el(viewLabel,'select'),personFilter=el(controls,'div','','hint'),status=el(body,'p','正在读取…','hint'),list=el(body,'div',undefined,'memory-experience-list');status.setAttribute('role','status');
  const views=[['','共同经历'],['relations','人物关系'],['open_commitments','未完约定']];for(const [value,label]of views){const option=el(viewPicker,'option',label);option.value=value}
  let cursor='',busy=false,controller,view='',personID='';
  const more=button(body,'加载更多经历',()=>load(false),'secondary');
  function changed(){onChanged?.();load(true)}
  function viewName(){return ({relations:'人物关系',open_commitments:'未完约定'})[view]||'共同经历'}
  function forget(item){const relationship=Array.isArray(item.assertions)&&item.assertions.length>0,confirm=window.WechatDialogs.open({title:relationship?'遗忘这条关系记录':'遗忘这段经历',subtitle:relationship?'会遗忘整条来源记忆及其中的全部关系，不能只移除其中一项。只读历史归档仍保留。':'这段经历不再用于自动召回；只读历史归档仍保留。'});button(confirm.body,'确认遗忘',async()=>{try{await api('/api/memory/'+encodeURIComponent(scope)+'/entries/'+encodeURIComponent(item.id),{method:'POST',json:{action:'forget',expected_revision:item.version}});confirm.close();changed()}catch(e){status.textContent=e.message}},'danger')}
  function personButtons(actions,item){
   const labelFor=id=>{const source=(item.sources||[]).find(ref=>ref.sender===id);if(source)return source.sender_name||person(id);for(const assertion of item.assertions||[]){if(assertion.subject===id)return relationParticipant(item,assertion,'subject');if(assertion.object===id)return relationParticipant(item,assertion,'object')}return person(id)};
   const people=new Map();if(item.subject)people.set(item.subject,labelFor(item.subject));for(const assertion of item.assertions||[]){if(assertion.subject)people.set(assertion.subject,labelFor(assertion.subject));if(assertion.object&&assertion.object_basis!=='literal')people.set(assertion.object,labelFor(assertion.object));}
   for(const [id,label]of people){const inspect=button(actions,'查看 '+label,()=>{personID=id;personFilter.textContent='正在查看 '+label+'；';const clear=button(personFilter,'查看全部',()=>{personID='';personFilter.replaceChildren();load(true)},'quiet');clear.type='button';load(true)},'quiet');inspect.dataset.personId=id}
  }
  function relationRows(parent,item){
   const assertions=item.assertions||[];if(!assertions.length){el(parent,'p','这条记录没有可展示的结构化关系。','hint');return}
   relations(parent,item);
  }
  function render(item){
   const relationView=view==='relations',structured=Array.isArray(item.assertions)&&item.assertions.length>0,row=el(list,'article',undefined,'conversation-summary memory-experience-item');el(row,'h3',relationView?'人物关系':experienceLabel(item));
   if(relationView)relationRows(row,item);else{window.WechatDialogs.text(row,item.detail||item.summary||'未命名经历',{title:'完整共同经历'});if(item.summary&&item.summary!==item.detail)el(row,'p',item.summary,'hint');if(structured)relations(row,item)}
   const refs=item.sources||[],speakers=new Map();for(const ref of refs)if(ref.sender)speakers.set(ref.sender,ref.sender_name||person(ref.sender));
   const meta=['发言者：'+([...speakers.values()].join('、')||'未知')];if(item.subject&&!speakers.has(item.subject))meta.push('相关人物：'+person(item.subject));if(item.updated)meta.push('更新于 '+window.WechatActivity.time(item.updated));meta.push('第 '+item.version+' 版');el(row,'p',meta.join(' · '),'hint');
   if(!relationView){const detail=String(item.detail||item.summary||'').replace(/^\s*(?:成员|发言者)陈述：\s*/,'').trim();for(const ref of refs)if(ref.quote&&detail!==String(ref.quote).trim())el(row,'blockquote',ref.quote)}
   const actions=el(row,'div',undefined,'dialog-actions');for(const [index,ref] of refs.entries()){const label=refs.length>1?'查看来源 '+(index+1)+(ref.sender_name||ref.sender?'（'+(ref.sender_name||person(ref.sender))+'）':''):'查看来源';button(actions,label,()=>source(scope,ref.event_id));}
   if(view==='relations'||view==='open_commitments')personButtons(actions,item);
   button(actions,'完整记忆与修订',async()=>{try{showMemoryDetail('记忆来源与版本',await api('/api/memory/'+encodeURIComponent(scope)+'/entries/'+encodeURIComponent(item.id)))}catch(e){status.textContent=e.message}});
   if(!structured){const entry={...item,sources:refs};button(actions,'更正',()=>correct(scope,entry,changed,true));}
   button(actions,'遗忘',()=>forget(item));
  }
  async function load(reset){
   if(busy&&!reset)return;if(reset){controller?.abort();cursor='';list.replaceChildren()}busy=true;controller=new AbortController();const current=controller;more.disabled=true;body.setAttribute('aria-busy','true');
   try{const params=new URLSearchParams({limit:'20'});if(view)params.set('view',view);if(personID)params.set('person',personID);if(cursor)params.set('cursor',cursor);const data=await api('/api/companion/memory/'+encodeURIComponent(scope)+'/experiences?'+params,{signal:current.signal});if(!alive()||controller!==current)return;
    const items=data.items||[];for(const item of items)render(item);cursor=data.next_cursor||'';more.hidden=!data.has_more;
    status.textContent=items.length||list.children.length?'只显示有来源的'+viewName()+'。':'这个会话还没有可展示的'+viewName()+'。';
    if(!list.children.length)el(list,'p',view==='relations'?'暂时没有可展示的人物关系。':view==='open_commitments'?'暂时没有未完约定。':'暂时没有共同经历。之后形成的约定和可核对经历会显示在这里。','empty');
   }catch(e){if(!current.signal.aborted&&alive())status.textContent=e.message}finally{if(controller===current){busy=false;more.disabled=false;body.removeAttribute('aria-busy')}}
  }
  viewPicker.addEventListener('change',()=>{view=viewPicker.value;personID='';personFilter.replaceChildren();load(true)});
  return {load,dispose:()=>controller?.abort()};
 }
 function reflectionPanel(scope,onChanged,body){
  const alive=()=>body.isConnected,status=el(body,'p','将在打开时读取。','hint'),list=el(body,'div',undefined,'memory-reflection-list');status.setAttribute('role','status');
  let cursor='',busy=false,controller;
  const more=button(body,'加载更多记录',()=>load(false),'secondary');more.hidden=true;
  const sourceID=item=>item.source?.event_id||item.source_event_id;
  const errorMessage=error=>error?.status===409?'这条想法刚刚发生变化，请刷新后再试。':String(error?.message||error||'操作未完成，请重试。');
  function changed(){onChanged?.();load(true)}
  function correct(item){
   const panel=window.WechatDialogs.open({title:'更正兴趣与心情',subtitle:'兴趣和当时的心情可分别保留；来源原文不会改变。'}),form=el(panel.body,'form'),note=field(form,'兴趣（可留空）',item.note||'','textarea'),feeling=field(form,'当时的心情（可留空）',item.feeling||'','textarea'),status=el(form,'p','','hint'),save=el(form,'button','保存','primary');
   status.setAttribute('role','status');save.type='submit';
   form.addEventListener('submit',async event=>{event.preventDefault();const nextNote=note.value.trim(),nextFeeling=feeling.value.trim();if(!nextNote&&!nextFeeling){status.textContent='请保留兴趣或心情中的至少一项；若要整体移除，请使用“遗忘”。';note.focus();return}save.disabled=true;status.textContent='正在保存…';try{await api('/api/companion/memory/'+encodeURIComponent(scope)+'/reflections/'+encodeURIComponent(item.id),{method:'POST',json:{action:'correct',expected_revision:item.revision,note:nextNote,feeling:nextFeeling}});panel.close();changed()}catch(error){status.textContent=errorMessage(error)}finally{save.disabled=false}});
  }
  function forget(item){
   const panel=window.WechatDialogs.open({title:'忘记这条想法',subtitle:'她将不再用它决定要不要继续了解相关内容；来源原文仍按会话权限保存。'}),status=el(panel.body,'p','','hint'),confirm=button(panel.body,'确认忘记',async()=>{confirm.disabled=true;status.textContent='正在更新…';try{await api('/api/companion/memory/'+encodeURIComponent(scope)+'/reflections/'+encodeURIComponent(item.id),{method:'POST',json:{action:'forget',expected_revision:item.revision}});panel.close();changed()}catch(error){status.textContent=errorMessage(error);confirm.disabled=false}},'danger');
  }
  function render(item){
   const row=el(list,'article',undefined,'conversation-summary memory-reflection-item'),hasInterest=Boolean(item.note),hasFeeling=Boolean(item.feeling),title=hasInterest&&hasFeeling?'兴趣与心情':hasInterest?'她记下的兴趣':'她当时的心情';el(row,'h3',title);
   if(hasInterest)window.WechatDialogs.text(el(row,'div',undefined,'memory-reflection-content'),'兴趣：'+item.note,{title:'完整兴趣'});
   if(hasFeeling)window.WechatDialogs.text(el(row,'div',undefined,'memory-reflection-content'),'当时的心情：'+item.feeling,{title:'当时的心情'});
   const origin=item.source||{},meta=[];if(origin.sender_name||origin.sender)meta.push('来自 '+(origin.sender_name||person(origin.sender)));if(origin.at)meta.push(window.WechatActivity.time(origin.at));if(item.updated)meta.push('更新于 '+window.WechatActivity.time(item.updated));meta.push('第 '+item.revision+' 版');el(row,'p',meta.join(' · '),'hint');
   if(origin.observation_excerpt)window.WechatDialogs.text(row,'观察依据：'+origin.observation_excerpt,{title:'完整观察依据'});
   if(item.parent_experience?.detail)el(row,'p','关联经历：'+item.parent_experience.detail,'hint');
   const actions=el(row,'div',undefined,'dialog-actions'),eventID=sourceID(item);if(eventID)button(actions,'查看来源',()=>source(scope,eventID));
   button(actions,'更正',()=>correct(item));button(actions,'遗忘',()=>forget(item));
  }
  async function load(reset){
   if(busy&&!reset)return;if(reset){controller?.abort();cursor='';list.replaceChildren()}busy=true;controller=new AbortController();const current=controller;more.disabled=true;body.setAttribute('aria-busy','true');status.textContent='正在读取…';
   try{const params=new URLSearchParams({limit:'20'});if(cursor)params.set('cursor',cursor);const data=await api('/api/companion/memory/'+encodeURIComponent(scope)+'/reflections?'+params,{signal:current.signal});if(!alive()||controller!==current)return;for(const item of data.items||[])render(item);cursor=data.next_cursor||'';more.hidden=!cursor;status.textContent=list.children.length?'每条记录都可以查看来源、更正或遗忘。':'暂时没有可展示的兴趣或心情。';
   }catch(error){if(!current.signal.aborted&&alive())status.textContent=errorMessage(error)}finally{if(controller===current){busy=false;more.disabled=false;body.removeAttribute('aria-busy')}}
  }
  return {load,dispose:()=>controller?.abort()};
 }
 function open(scope,onChanged){const p=window.WechatDialogs.open({title:'会话记忆',subtitle:'共同经历、兴趣与心情及全部记忆都保留来源；更正或遗忘会同步更新。'}),tabs=el(p.body,'div',undefined,'memory-tabs'),experiencePane=el(p.body,'section',undefined,'memory-tab-panel'),reflectionPane=el(p.body,'section',undefined,'memory-tab-panel'),allPane=el(p.body,'section',undefined,'memory-tab-panel'),form=el(allPane,'form'),q=field(form,'搜索内容'),original=field(form,'搜索原始消息','','checkbox'),status=el(allPane,'p','正在读取…','hint'),list=el(allPane,'div'),search=el(form,'button','搜索','primary');search.type='submit';status.setAttribute('role','status');let cursor='',busy=false,controller;
  const experienceView=experiencePanel(scope,onChanged,experiencePane),reflectionView=reflectionPanel(scope,onChanged,reflectionPane),experienceTab=button(tabs,'共同经历',()=>select('experience'),'quiet'),reflectionTab=button(tabs,'兴趣与心情',()=>select('reflections'),'quiet'),allTab=button(tabs,'全部记忆',()=>select('all'),'quiet');function select(name){const experiences=name==='experience',reflections=name==='reflections',all=name==='all';experiencePane.hidden=!experiences;reflectionPane.hidden=!reflections;allPane.hidden=!all;experienceTab.dataset.active=String(experiences);reflectionTab.dataset.active=String(reflections);allTab.dataset.active=String(all);experienceTab.setAttribute('aria-pressed',String(experiences));reflectionTab.setAttribute('aria-pressed',String(reflections));allTab.setAttribute('aria-pressed',String(all));if(experiences)experienceView.load(true);else if(reflections)reflectionView.load(true);else {load(true);updateRebuild(false)}}select('experience');
  const repaired=e=>{if(e.detail.scope===scope&&p.alive()){onChanged?.();load(true)}};
  window.addEventListener('wechat-admin:memory-repaired',repaired);
  p.dialog.addEventListener('close',()=>window.removeEventListener('wechat-admin:memory-repaired',repaired),{once:true});
  button(allPane,'核查来源冲突',()=>reviewSources(scope));
  const rebuildURL='/api/memory/'+scope+'/rebuild';
  const rebuildInfo=el(allPane,'p','','hint');
  rebuildInfo.setAttribute('role','status');
  let rebuildState, rebuildTimer, updating=false;
  const rebuildButton=button(allPane,'重新整理与补建索引',()=>updateRebuild(!!rebuildState));
  async function updateRebuild(change){
   if(updating||!p.alive())return;
   clearTimeout(rebuildTimer);
   updating=true;
   rebuildButton.disabled=true;
   try{
    let next;
    if(change&&rebuildState?.request){
     next=await api(rebuildURL+'/control',{method:'POST',json:{request:rebuildState.request,action:rebuildState.running?'pause':'resume'}});
    }else{
     if(change)await api(rebuildURL,{method:'POST',json:{}});
     next=await api(rebuildURL);
    }
    if(!p.alive())return;
    const hadRequest=!!rebuildState?.request||change;
    rebuildState=next;
    const stopping=next.running&&next.paused;
    rebuildButton.textContent=stopping?'正在暂停…':next.running?'暂停重建':next.request?'继续重建':'重新整理与补建索引';
    rebuildButton.disabled=stopping;
    rebuildInfo.textContent=next.request?
      (next.paused?'已记录暂停':next.running?'正在整理':'上次整理未完成')+'，处理位置 '+next.processed+'。继续时使用当前来源的模型，显式重建不受自动维护日预算限制。':
      hadRequest?'当前没有待处理的重建任务。':'';
    if(next.running)rebuildTimer=setTimeout(()=>updateRebuild(false),2000);
   }catch(e){
    rebuildInfo.textContent=e.message;
    rebuildButton.disabled=false;
    rebuildButton.textContent='刷新重建进度';
    rebuildState=null;
   }finally{updating=false}
  }
  p.dialog.addEventListener('close',()=>clearTimeout(rebuildTimer),{once:true});
  rebuildButton.disabled=true;
  const more=button(allPane,'加载更多',()=>load(false));
  async function load(reset){if(busy){controller?.abort()}busy=true;controller=new AbortController();const current=controller;if(reset){cursor='';list.replaceChildren()}more.disabled=true;p.body.setAttribute('aria-busy','true');try{const params=new URLSearchParams({query:q.value,originals:String(original.checked)});if(cursor)params.set('cursor',cursor);const data=await api('/api/memory/'+scope+'?'+params,{signal:current.signal});if(!p.alive()||controller!==current)return;
   status.textContent=data.status.events+' 条来源，'+data.status.entries+' 条派生记忆，'+data.status.vectors+' 条向量。'+(data.page.degraded?'当前使用词法检索。':'')+' '+(data.status.jobs||[]).map(x=>({idle:'已整理',running:'整理中',pending:'待整理',failed:'整理失败，稍后重试',budget_wait:'已达到自动维护预算'}[x.state]||x.state)).join('；');
   for(const hit of data.page.items||[]){const row=el(list,'article',undefined,'conversation-summary');if(hit.event){el(row,'h3','原始消息');window.WechatDialogs.text(row,hit.event.text,{title:'原始消息预览'});el(row,'p',hit.event.at+' · '+hit.event.sender,'hint');button(row,'查看完整来源',()=>source(scope,hit.event.id));continue}
    const m=hit.entry;el(row,'h3',(names[m.kind]||m.kind)+' · '+memoryState(m)+(m.pinned?' · 已固定':''));window.WechatDialogs.text(row,m.detail,{title:'完整长期记忆'});el(row,'p',person(m.subject)+' · 版本 '+m.version+(m.inference?' · 尚未确定':'')+(m.manual?' · 主动笔记':''),'hint');relations(row,m);
    const refreshAll=()=>{onChanged?.();load(true)},actions=el(row,'div',undefined,'dialog-actions');for(const ref of m.sources||[])button(actions,'查看来源',()=>source(scope,ref.event_id));button(actions,'完整记忆与修订',async()=>{try{showMemoryDetail('记忆来源与版本',await api('/api/memory/'+scope+'/entries/'+m.id))}catch(e){status.textContent=e.message}});if(!(m.assertions||[]).length)button(actions,'更正',()=>correct(scope,m,refreshAll));
    for(const [action,label]of [[m.pinned?'unpin':'pin',m.pinned?'取消固定':'固定'],['forget','遗忘']])button(actions,label,async()=>{if(action==='forget'){const confirm=window.WechatDialogs.open({title:'遗忘这条记忆',subtitle:'该记忆及其来源不再用于自动召回；只读历史归档仍保留。'});button(confirm.body,'确认遗忘',async()=>{await change();confirm.close()})}else await change();async function change(){try{await api('/api/memory/'+scope+'/entries/'+m.id,{method:'POST',json:{action,expected_revision:m.version}});refreshAll()}catch(e){status.textContent=e.message}}});
   }cursor=data.page.next_cursor||'';more.hidden=!data.page.has_more;if(!list.children.length)el(list,'p','没有匹配记忆。自动整理完成后可在这里检查来源。','empty');
  }catch(e){if(!current.signal.aborted&&p.alive())status.textContent=e.message}finally{if(controller===current){busy=false;more.disabled=false;p.body.removeAttribute('aria-busy')}}}
  form.addEventListener('submit',e=>{e.preventDefault();load(true)});p.dialog.addEventListener('close',()=>{controller?.abort();experienceView.dispose();reflectionView.dispose()},{once:true})
 }
 async function settings(){
  const p=window.WechatDialogs.open({title:'记忆设置'});
  const status=el(p.body,'p','正在读取…','hint');
  status.setAttribute('role','status');
  try{
   const data=await api('/api/memory/services');
   if(p.alive()){status.textContent='';render(data)}
  }catch(error){if(p.alive())status.textContent=error.message}

  function render(data,expanded=false){
   const form=el(p.body,'form',undefined,'memory-settings-form');
   form.noValidate=true;
   const {settings:s,embedding:e,maintenance:m}=data;
   const enabled=field(form,'自动整理长期记忆','','checkbox');
   enabled.checked=s.enabled;
   el(form,'p','开启后，大肥鱼会在后台整理对话，聊天时也会自动想起相关的长期记忆。暂停后已有记忆仍可查看。','hint');
   const advanced=el(form,'details',undefined,'memory-settings-advanced');
   advanced.open=expanded;
   el(advanced,'summary','高级设置');
   function group(title,hint){
    const section=el(advanced,'section');
    el(section,'h3',title);
    if(hint)el(section,'p',hint,'hint');
    return el(section,'div',undefined,'memory-settings-fields');
   }
   const inputs={};
   function numbers(parent,fields){
    for(const [key,label,min=0] of fields){
     const input=field(parent,label,s[key],'number');
     input.min=String(min);input.required=true;inputs[key]=input;
    }
   }
   numbers(group('整理节奏与预算'),[
    ['batch_messages','批量整理消息数',1],['idle_seconds','空闲整理秒数'],['daily_tokens','自动维护每日 Token 预算（0 为不限额）']
   ]);
   numbers(group('聊天上下文'),[
    ['recent_tokens','近期对话自动注入 Token',1],['recall_tokens','长期记忆自动注入 Token',1],
    ['continuity_tokens','固定与连续性额度'],['context_window_tokens','模型上下文窗口（0 为未设置）'],['output_reserve_tokens','输出预留 Token']
   ]);
   const audit=s.reply_audit||{enabled:true,snapshots:true,retention_days:7};
   const diagnostics=group('回复诊断','保留期只用于回复依据和脱敏快照。聊天原文和长期记忆单独保存。');
   const auditEnabled=field(diagnostics,'保留回复依据','','checkbox');
   const snapshots=field(diagnostics,'故障或需要复核时保留脱敏快照','','checkbox');
   const days=field(diagnostics,'诊断记录保留天数',audit.retention_days,'number');
   auditEnabled.checked=audit.enabled;snapshots.checked=audit.snapshots;days.min='1';days.required=true;

   const semantic=group('语义检索','配置嵌入服务后，可按含义检索记忆。');
   const endpoint=field(semantic,'嵌入服务地址',e.base_url),model=field(semantic,'嵌入模型',e.model);
   const revision=field(semantic,'嵌入模型版本',e.revision||''),dimensions=field(semantic,'指定维度（0 使用服务默认）',e.dimensions||0,'number');
   const key=field(semantic,data.embedding_key_configured?'嵌入密钥（已保存，留空保留）':'嵌入密钥','','password');
   const clearKey=field(semantic,'清除已保存嵌入密钥','','checkbox');
   button(semantic,'测试已保存的嵌入服务',async()=>{
    try{
     const result=await api('/api/memory/embedding/test',{method:'POST',json:{}});
     status.textContent='合成测试通过，维度 '+result.dimensions+'，'+(result.reported?'提供商报告':'未报告')+'用量。';
    }catch(error){status.textContent=error.message}
   });

   const maintenance=group('独立维护模型','服务地址和模型留空时，整理记忆沿用聊天模型。');
   const me=field(maintenance,'维护服务地址',m.base_url),mm=field(maintenance,'维护模型',m.model);
   const mk=field(maintenance,data.maintenance_key_configured?'维护密钥（已保存，留空保留）':'维护密钥','','password');
   const mc=field(maintenance,'清除已保存维护密钥','','checkbox');
   const provider=el(el(maintenance,'label','维护服务类型'),'select');
   for(const [value,label] of [['openai-compatible','OpenAI 兼容'],['deepseek','DeepSeek']])el(provider,'option',label).value=value;
   provider.value=m.provider||'openai-compatible';

   function advancedValues(){
    return Array.from(advanced.querySelectorAll('input,select'),n=>n.type==='checkbox'?n.checked:n.value);
   }
   const initial=advancedValues();
   const save=el(form,'button','保存记忆设置','primary');save.type='submit';
   form.addEventListener('submit',async event=>{
    event.preventDefault();
    if(save.disabled)return;
    const edited=advancedValues().some((v,i)=>v!==initial[i]);
    if(edited&&!form.checkValidity()){advanced.open=true;form.reportValidity();return}
    let path='/api/memory/services/automatic',json={enabled:enabled.checked};
    if(edited){
     const options={...s,...json,reply_audit:{...audit,enabled:auditEnabled.checked,snapshots:snapshots.checked,retention_days:Number(days.value)}};
     for(const [name,input] of Object.entries(inputs))options[name]=Number(input.value);
     path='/api/memory/services';
     json={settings:options,
      embedding:{...e,base_url:endpoint.value.trim(),model:model.value.trim(),revision:revision.value.trim(),dimensions:Number(dimensions.value),api_key:key.value},
      maintenance:{...m,base_url:me.value.trim(),model:mm.value.trim(),api_key:mk.value,provider:provider.value},
      clear_embedding_key:clearKey.checked,clear_maintenance_key:mc.checked};
    }
    save.disabled=true;form.inert=true;
    try{
     const saved=await api(path,{method:'POST',json});
     if(!p.alive())return;
     const wasOpen=advanced.open;
     save.remove();form.remove();render(saved,wasOpen);
     status.textContent='已保存，后续维护与召回使用新设置。';
    }catch(error){if(p.alive())status.textContent=error.message}
    finally{form.inert=false;save.disabled=false}
   });
  }
 }
 function mount(parent,scope,onChanged){if(scope)button(parent,'会话记忆',()=>open(scope,onChanged))}
 const host=document.querySelector('#wechat');if(host){const card=el(host,'section',undefined,'card');el(card,'h2','记忆与上下文');el(card,'p','设置自动记忆，查看整理进度。','hint');button(card,'记忆设置',settings);button(card,'整理进度',async()=>{try{showMemoryDetail('记忆整理进度',await api('/api/memory/status'))}catch(e){window.WechatAdmin.notice(e.message,true)}})}
 window.WechatMemory={mount,open,settings,source,showMemoryDetail,relationLabel,relationParticipant};
})();
