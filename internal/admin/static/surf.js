(() => {
 'use strict';const $=s=>document.querySelector(s),api=(...a)=>window.WechatAdmin.api(...a);
 const state={items:[],pending:null,ready:false,busy:false,dirty:false,timer:null,selected:new Set(),allowed:new Set(),directory:new Map(),targetBusy:false,version:0,saving:false,settings:null,reminders:[],reminderBusy:false};
 const kinds={surf:'自主冲浪',chat_tool:'聊天需求',manual_tool:'手动测试'};
 const statuses={running:'执行中',succeeded:'成功',failed:'失败',accepted:'微信已接受',not_shared:'仅浏览，未分享',silent:'选择安静',reply:'准备分享',processing:'处理中',blocked:'被权限或预算阻止',waiting:'等待核对'};
 const surfReasons={surf_sources_unavailable:'所有本轮来源均不可用，未取得候选，并非角色不想分享',surf_no_novel_candidates:'本轮候选近期已浏览或分享过，等待新内容',surf_no_verified_source:'没有取得已核实内容，本轮不分享',surf_duplicate_source:'近期分享过相同来源，不重复发送',surf_duplicate_topic:'近期分享过相近主题，不重复推送',surf_candidate_not_selected:'没有选定具体候选，不分享',surf_candidate_not_verified:'候选尚未完成读取或媒体准备，不分享',model_chose_silence:'角色决定只浏览或收藏，不分享',autonomous_surf:'按随机计划开始浏览',tool_succeeded:'已取得实际结果',tool_started:'正在执行'};
 Object.assign(surfReasons,{owner_surf_share_accepted:'管理员补发已获微信接受',surf_forced_link_fallback:'按强制分享设置发送已读取内容的标题与来源链接',surf_forced_share_unfulfilled:'强制分享未完成：模型未给出可发送的已核实结果',surf_forced_share_failed:'强制分享未完成：未取得合适内容或工具受限',surf_bookmarked:'已收藏，暂不分享',surf_not_interested:'模型对本轮候选不感兴趣',surf_not_suitable:'模型判断不适合当前群',surf_browse_only:'本轮浏览结束，暂不分享',surf_candidates_only:'只查看了候选列表，未继续读取',surf_authorization_changed:'探索权限或记忆来源已变化，本次分享已停止',surf_tool_failed:'工具执行失败，本轮未完成分享',surf_content_prepared:'内容已核实并准备，等待发送',surf_share_accepted:'微信已接受分享',tool_budget_exhausted:'本轮工具调用预算已用尽',tool_unavailable_or_budget_exhausted:'工具不可用或本轮预算已用尽'});
 const names={web_discover:'发现多源内容',web_search:'搜索网页',web_audio_search:'搜索音频文件',web_fetch:'读取网页',web_media_download:'下载媒体',surf_source:'读取内容源',surf_started:'开始自主冲浪',surf_review:'浏览结果',message_sent:'主动分享',character_decision:'分享决定'};
 const formatter=new Intl.DateTimeFormat('zh-CN',{timeZone:'Asia/Shanghai',year:'numeric',month:'2-digit',day:'2-digit',hour:'2-digit',minute:'2-digit',second:'2-digit',hourCycle:'h23'});
 function time(value){const date=new Date(value);if(!Number.isFinite(date.getTime()))return '—';const p=Object.fromEntries(formatter.formatToParts(date).map(x=>[x.type,x.value]));return `${p.year}-${p.month}-${p.day}-${p.hour}:${p.minute}:${p.second}`}
 const {element: node} = window.WechatControls;
 function toolDetails(x){const stage={connection_or_headers:'连接或等待响应头',response_body:'读取响应正文',http_status:'目标HTTP状态',decode:'解析返回内容',retry_wait:'补试等待'};return [x.tool_cache_hit?'使用已验证的公开目录缓存':'',x.tool_requests?'HTTP请求 '+x.tool_requests+' 次':'',x.tool_retries?'只读补试 '+x.tool_retries+' 次':'',x.tool_http_status?(x.tool_http_status>=400?'最近异常 HTTP ':'HTTP ')+x.tool_http_status:'',x.tool_stage?stage[x.tool_stage]||x.tool_stage:'',x.tool_code||''].filter(Boolean).join(' / ')}
 function render(){const box=$('#surf-list'),pos=box.scrollTop;box.replaceChildren();const origin=$('#surf-origin').value,status=$('#surf-status').value,query=$('#surf-search').value.trim().toLowerCase();const consolidated=[],calls=new Map();for(const x of state.items){if(x.call_id){if(calls.has(x.call_id)){consolidated[calls.get(x.call_id)]=x;continue}calls.set(x.call_id,consolidated.length)}consolidated.push(x)}const items=consolidated.filter(x=>(origin==='all'||x.origin===origin)&&(status==='all'||x.status===status)&&(!query||[x.source,x.tool,x.query,x.target_url,x.reason,x.content,toolDetails(x)].join(' ').toLowerCase().includes(query))).slice().reverse();$('#surf-count').textContent=items.length+' 条活动';if(!items.length)node(box,'p','暂无匹配的上网活动。','empty');for(const item of items){const row=node(box,'article',undefined,'surf-activity');node(row,'time',time(item.time));const flow=node(row,'div',undefined,'surf-flow');node(flow,'strong',kinds[item.origin]||'自主分享');node(flow,'span',names[item.event==='surf_source'?item.event:(item.tool||item.event)]||item.tool||item.event);if(item.event==='surf_source'&&item.content)node(flow,'span',item.content);if(item.query)node(flow,'span',item.query,'surf-query');const target=window.WechatRounds.activityTarget(item);if(target){const a=node(flow,target.kind==='service'?'span':'a',target.label);if(target.href){a.href=target.href;a.target='_blank';a.rel='noopener noreferrer'}else a.title=target.detail}node(flow,'span',item.status==='silent'&&surfReasons[item.reason]?surfReasons[item.reason]:statuses[item.status]||item.status,'surf-status '+(item.status==='failed'?'error':''));const details=node(row,'details');node(details,'summary','详情');node(details,'p',[item.source,item.reason==='quiet_hours'?'进入Agent安静时段，停止自主浏览':(surfReasons[item.reason]||item.reason),toolDetails(item),item.duration_ms?item.duration_ms+' ms':'',item.bytes?Math.round(item.bytes/1024)+' KiB':'',item.media_count?'暂存 '+item.media_count+' 个附件':'',item.content].filter(Boolean).join(' / '));}box.scrollTop=pos}
 const reminderHint=$('#reminder-hint').textContent;
 function showSchedule(schedule){
  if(!schedule||schedule.source_scope!==state.schedule?.source_scope){
   state.pendingReceipts=false;
   state.checkResult='';
  }
  state.schedule=schedule;
  $('#station-receipts').hidden=!schedule;
  $('#station-reminder-new').hidden=!schedule;
  $('#reminder-hint').textContent=schedule?'工作站模式 · 仅显示本来源的定时消息和附件转发。发送需保持 Agent 运行和工作站连接。暂停 Agent 后仍可在原微信登录下查询回执。离线错过的单次任务可改期，每日任务跳过错过的时段。已提交的消息只核对回执。':reminderHint;
 }
 function reminderStatus(t, tasks){
  if(t.station){
   const label=({waiting:t.reminder?.kind==='execute'?'等待执行':'等待发送',generating:'工作站 AI 执行中',paused:'已暂停',expired:'已过期',waiting_delivery:'待核对回执',completed:'微信已受理',cancelled:'已取消',failed:'发送失败',stopped:'已停止',needs_review:'待核对'})[t.state];
   return {label:label||t.state,completed:t.state==='completed'};
  }
  let status = t.state;
  let current = t;
  if (status === 'completed' && t.reminder?.follow_up_task_id && !t.reminder.server_id) {
   current = tasks.get(t.reminder.follow_up_task_id) || t;
   status = current === t ? 'handed_off' : current.state;
  }
  const due = new Date(current.reminder?.due_at || current.next || t.reminder?.due_at || t.next);
  const overdue = Number.isFinite(due.getTime()) && due.getTime() <= Date.now();
  const labels = {waiting:overdue?'已逾期 · 待完成':'待完成',pending:overdue?'已逾期 · 待完成':'待完成',running:'执行中',needs_review:'等待主人决定',handed_off:'已进入执行回合 · 待完成',completed:'已完成',expired:'已过期',cancelled:'已取消',failed:'失败',stopped:'已停止'};
  return {label:labels[status] || status || '状态未知', completed:status === 'completed'};
 }
 function pendingReceipt(item){
  return item.station&&(item.state==='waiting_delivery'||item.state==='needs_review');
 }
 $('#station-receipts').addEventListener('click',()=>{
  if(!state.schedule)return;
  if($('#reminder-list form')){
   $('#reminder-state').textContent='请先保存或取消正在编辑的提醒。';
   return;
  }
  state.pendingReceipts=!state.pendingReceipts;
  state.checkResult='';
  renderReminders();
 });
 function renderReminders() {
  const box = $('#reminder-list');
  const expanded = new Set([...box.querySelectorAll('details[open][data-schedule]')].map(row=>row.dataset.schedule));
  box.replaceChildren();
  const all = state.reminders.slice();
  const tasks = new Map(all.map(item => [item.id, item]));
  const children = new Set(all.filter(item => item.reminder?.follow_up_task_id).map(item => item.reminder.follow_up_task_id));
  const pending=all.filter(pendingReceipt);
  const filter=$('#station-receipts');
  filter.setAttribute('aria-pressed',String(!!state.pendingReceipts));
  filter.textContent=state.pendingReceipts?'返回全部提醒':'待核对回执（'+pending.length+'）';
  const items = (state.pendingReceipts?pending:all.filter(item => !children.has(item.id) && !item.daily_occurrence)).sort((a,b) => new Date(b.updated || 0) - new Date(a.updated || 0));
  const summary=state.pendingReceipts?'待核对 '+items.length+' 条':items.length?'共 '+items.length+' 条提醒任务':'暂无提醒任务';
  $('#reminder-state').textContent = state.checkResult?state.checkResult+' · '+summary:summary;
  if (!items.length) {
   node(box, 'p', state.pendingReceipts?'暂无待核对的回执。':'还没有保存的提醒任务。', 'empty');
   return;
  }
  for (const item of items) {
   const card = node(box, 'article', undefined, 'reminder-card');
   const head = node(card, 'div', undefined, 'reminder-card-head');
   node(head, 'strong', item.title || '提醒任务');
   const status = reminderStatus(item, tasks);
   node(head, 'small', status.label, status.completed ? 'reminder-completed' : '');
   const daily = item.reminder?.daily;
   node(card, 'p', '类型：' + (item.daily_occurrence?'每日计划的单次记录':item.attachment?'附件转发':daily ? '每日 ' + daily.time + (daily.end_time?'–'+daily.end_time+' 随机一次':'') + '（' + daily.timezone + '）' : item.reminder ? item.reminder.kind === 'execute' ? '执行提醒' : '消息提醒' : item.reminder_due ? '到期执行任务' : '定时持续任务'), 'hint');
   if ((item.reminder?.workflow || item.daily_occurrence?.workflow) === 'fixed-message-v1') node(card, 'p', '固定消息 · 不调用模型', 'hint');
   if (item.reminder?.workflow === 'usd-cny-v1' || item.daily_occurrence?.workflow === 'usd-cny-v1') node(card, 'p', '美元汇率 · 固定流程', 'hint');
   const due = item.reminder?.due_at || item.next;
   if (due && (!daily || ['waiting','pending'].includes(item.state))) node(card, 'p', item.station?'到期（本机时间） · '+new Date(due).toLocaleString('zh-CN'):(daily ? '下次执行（北京时间）：' : '到期：') + time(due));
   const followUp = item.reminder?.follow_up_task_id && tasks.get(item.reminder.follow_up_task_id);
   if (followUp && ['waiting','pending'].includes(followUp.state) && followUp.next) node(card, 'p', '下次检查：' + time(followUp.next));
   if (item.reminder?.result_group) {
    node(card, 'p', '发送到：' + window.WechatNames.display(item.reminder.result_group), 'hint');
   }
   if(item.attachment){
    const a=item.attachment;
    const variant=({original:'原件',standard:'标准图片',normal:a.kind==='voice'?'可播放语音':'普通视频',normal_cdn_rendition:'平台转码视频'})[a.variant]||a.kind;
    node(card,'p',a.filename+' · '+variant+' · '+a.bytes+' 字节');
    node(card,'p','来源会话 · '+window.WechatNames.display(a.source_thread_id),'hint');
    if(a.total_parts)node(card,'p','语音分段已受理 '+a.accepted_parts+' / '+a.total_parts,'hint');
   }else node(card, 'p', item.requested_text || item.checkpoint || '未记录提醒内容');
   if(item.station && item.reminder.kind==='execute'){
    node(card,'p','到时使用工作站 AI · '+(item.from_agent?'按授权查阅微信会话，仅回复本人':'仅使用任务内容'),'hint');
    if(item.generated)node(card,'p','执行结果 · '+item.generated);
   }
   if (item.last_result) node(card, 'p', item.last_result, 'hint');
   if (item.workflow_diagnostic) node(card,'p',item.workflow_diagnostic,'hint');
   if (followUp && daily) {
    node(card, 'p', '最近一轮：' + time(followUp.daily_occurrence?.scheduled_at) + ' · ' + reminderStatus(followUp, tasks).label, 'hint');
    if (['needs_review','failed','expired'].includes(followUp.state) && followUp.last_result) node(card,'p',followUp.last_result,'form-error');
    if (followUp.workflow_diagnostic && followUp.workflow_diagnostic !== followUp.last_result) node(card,'p',followUp.workflow_diagnostic,'hint');
   }
   else if (followUp?.checkpoint) node(card, 'p', followUp.checkpoint, 'hint');
   const actions = node(card, 'div', undefined, 'inline-actions');
   if(item.station){
    renderStationReminder(card,actions,item);
    if(daily){
     const rounds=all.filter(row=>row.daily_occurrence?.schedule_id===item.id)
      .sort((a,b)=>Date.parse(b.daily_occurrence.scheduled_at)-Date.parse(a.daily_occurrence.scheduled_at));
     if(rounds.length){
      const history=node(card,'details');
      history.dataset.schedule=item.id;
      history.open=expanded.has(item.id);
      node(history,'summary','执行记录和回执 · '+rounds.length+' 次');
      for(const round of rounds){
       const row=node(history,'div');
       node(row,'strong',time(round.daily_occurrence.scheduled_at)+' · '+reminderStatus(round,tasks).label);
       node(row,'p',round.requested_text);
       if(round.generated)node(row,'p',round.generated);
       if(round.last_result)node(row,'p',round.last_result,'hint');
       renderStationReminder(row,node(row,'div',undefined,'inline-actions'),round);
      }
     }
    }
    continue;
   }
   const target = daily ? item : followUp || item;
   const terminal = ['completed','cancelled','stopped'].includes(target.state);
   const unsettled = !!(target.pending_operations?.length || target.delivery && target.delivery.state !== 'accepted');
   const toolActive = !!(target.plugin_job || target.process_id || target.device_task);
   const canEdit = ['waiting','pending','needs_review','expired'].includes(target.state) && !unsettled && !target.delivery && !target.plugin_job && !target.process_id && !target.reminder?.job_id && (daily || !target.reminder?.follow_up_task_id);
   const edit = node(actions, 'button', daily && item.owner_requested ? '修改计划' : '修改时间', 'secondary');
   edit.type = 'button';edit.disabled = !canEdit;
   if (canEdit) edit.addEventListener('click', () => editReminder(card, target, edit, target.reminder?.due_at || target.next));
   else edit.title = terminal ? '已结束任务不能改期' : '当前执行或投递阶段不能改期';
   const cancel = node(actions, 'button', daily ? '取消每日计划' : '取消任务', 'secondary');
   cancel.type = 'button';cancel.disabled = terminal || target.state === 'running' && !target.plugin_job;
   if (!cancel.disabled) cancel.addEventListener('click', () => changeReminder(target.id, 'cancel', cancel));
   else cancel.title = terminal ? '任务已经结束' : '执行中请等待本轮结束';
   if (!daily) {
    const complete = node(actions, 'button', '设为完成', 'secondary');
    complete.type = 'button';complete.disabled = terminal || target.state === 'running' || toolActive || unsettled;
    if (!complete.disabled) complete.addEventListener('click', () => changeReminder(target.id, 'complete', complete));
    else complete.title = terminal ? '任务已经结束' : '仍有执行或发送结果需要核对';
   }
   const ended = task => task.state === 'cancelled' || ['completed','stopped','expired'].includes(task.state) && !task.pending_operations?.length && (!task.delivery || task.delivery.state === 'accepted');
   if (ended(item) && ended(daily && followUp ? followUp : target)) {
    const remove = node(actions, 'button', '删除任务', 'secondary');
    remove.type = 'button';
    remove.addEventListener('click', () => changeReminder(item.id, 'delete', remove));
   }
   if (!daily && target.state === 'needs_review' && !target.reminder_due) {
    const resume = node(actions, 'button', '处理提醒', 'primary');
    resume.type = 'button';
    resume.addEventListener('click', () => changeReminder(target.id, 'resume', resume));
   }
   if (item.reminder_due || daily && followUp || ['pending','running'].includes(item.state)) {
    const open = node(actions, 'button', '查看执行回合', 'secondary');
    open.type = 'button';
    open.addEventListener('click', () => window.WechatAdmin.nav('logs'));
   }
  }
 }
 function renderStationReminder(card,actions,item){
  const target=item.reminder.target;
  const name=window.WechatNames.display(target);
  const info=node(card,'p','接收会话 · '+(name&&name!==target?name+' · ':'')+target+(item.from_agent?' · Agent 创建':' · 手动创建'),'hint');
  card.insertBefore(info,actions);
  if(item.reminder.job_id)card.insertBefore(node(card,'p','任务编号 '+item.reminder.job_id+(item.reminder.server_id?' · 受理编号 '+item.reminder.server_id:''),'hint'),actions);
  function action(label,key){
   const b=node(actions,'button',label,'secondary');
   b.type='button';
   b.addEventListener('click',async()=>{
    if(key==='edit'){editReminder(card,item,b,item.reminder.due_at);return}
    b.disabled=true;
    try{
     const result=await api('/api/agent/station-reminders',{method:'POST',json:{source_scope:item.scope,id:item.id,action:key,expected_updated:item.updated}});
     if(item.scope!==state.schedule?.source_scope)return;
     state.checkResult=key==='check'?'上次核对 · '+(result.last_result||'请查看任务记录'):'';
     await refreshReminders(true);
    }catch(error){$('#reminder-state').textContent=error.message;b.disabled=false}
   });
  }
  if(pendingReceipt(item)){
   card.insertBefore(node(card,'p','仅查询原发送记录，不会重新发送。请保持原微信账号登录。','hint'),actions);
   action('核对回执','check');
  }
  if(item.daily_occurrence)return;
  if(item.state==='generating')action('取消执行','cancel');
  if(['waiting','paused','expired'].includes(item.state)){
   action(item.attachment?'修改时间和标题':'修改时间和内容','edit');
   if(item.state==='waiting')action('暂停','pause');
   if(item.state==='paused')action('恢复','resume');
   action(item.reminder.daily?'取消每日计划':'取消任务','cancel');
  }
  if(['completed','cancelled','failed','stopped','expired'].includes(item.state))action('删除记录','delete');
 }
 $('#station-reminder-new').addEventListener('click',()=>{
  const b=$('#station-reminder-new'),box=$('#reminder-list');
  if(state.pendingReceipts){state.pendingReceipts=false;state.checkResult='';renderReminders()}
  if(!state.schedule||box.querySelector('form'))return;
  const card=document.createElement('article');
  card.className='reminder-card';
  box.prepend(card);
  editReminder(card,{id:'new',creating:true,station:true,title:'定时消息',scope:state.schedule.source_scope,reminder:{kind:'notify'}},b,Date.now()+600000);
 });
 function editReminder(card, item, edit, due) {
  const form = node(card, 'form', undefined, 'reminder-editor');
  const fields = new Map();
  function field(name, labelText, options = {}) {
   const label = node(form, 'label', labelText);
   const input = node(label, options.tag || 'input');
   if (options.type) input.type = options.type;
   if (options.max) input.maxLength = options.max;
   input.required = options.required || false;
   input.value = options.value || '';
   const error = node(form, 'p', '', 'hint');
   error.id = 'reminder-' + item.id + '-' + name + '-error';
   error.hidden = true;
   input.setAttribute('aria-describedby', error.id);
   fields.set(name, {input, error, initial: input.value});
   return input;
  }
  let recipient;
  const requestKey=item.creating?crypto.randomUUID():'';
  if(item.creating){
   recipient=node(node(form,'label','接收会话'),'select');
   recipient.required=true;
   recipient.add(new Option(state.schedule.targets?.length?'请选择接收人或群聊':'请先配置回复范围',''));
   for(const id of state.schedule.targets||[]){
    const text=window.WechatNames.display(id);
    recipient.add(new Option(text&&text!==id?text+' · '+id:id,id));
   }
  }
  const date = new Date(due);
  const localDue = Number.isFinite(date.getTime()) ? new Date(date.getTime() - date.getTimezoneOffset() * 60000).toISOString().slice(0,16) : '';
  const daily = item.reminder?.daily;
  let frequency,kind;
  if(item.creating){
   kind=node(node(form,'label','到时操作'),'select');
   kind.add(new Option('发送固定文字','notify'));
   kind.add(new Option('让工作站 AI 执行并发送结果','execute'));
   const tip=node(form,'p','工作站 AI 将按任务内容生成文字，直接发给所选会话，可能产生模型费用。手动任务不读取微信历史。','hint');
   tip.hidden=true;
   kind.addEventListener('change',()=>{tip.hidden=kind.value!=='execute'});
   frequency=node(node(form,'label','重复方式'),'select');
   frequency.add(new Option('单次','once'));
   frequency.add(new Option('每日','daily'));
  }
  const onceInput=!daily && field('run_at', '到期时间（本机时区）', {type:'datetime-local', value:localDue, required:true});
  const timeInput=(daily||item.creating) ? field('daily_time', '每日执行时间', {type:'time', value:daily?.time||localDue.slice(11), required:true}) : onceInput;
  const endInput=(daily||item.creating) && field('daily_end_time', '随机结束时间（可选，留空按固定时间执行）', {type:'time', value:daily?.end_time||''});
  if (daily || item.creating) field('daily_timezone', '时区', {value:daily?.timezone||Intl.DateTimeFormat().resolvedOptions().timeZone||'Asia/Shanghai', max:64, required:true});
  if(frequency){
   const showTimes=()=>{
    for(const [name,{input,error}] of fields){
     if(!['run_at','daily_time','daily_end_time','daily_timezone'].includes(name))continue;
     input.disabled=(name==='run_at')===(frequency.value==='daily');
     input.parentElement.hidden=input.disabled;
     error.hidden=true;
    }
   };
   frequency.addEventListener('change',showTimes);
   showTimes();
  }
  if (item.reminder) {
   field('title', '标题', {value:item.title, max:120, required:true});
   if(!item.attachment)field('text', item.creating?'提醒内容或执行指令':item.reminder.kind==='execute'?'执行指令':'提醒内容', {tag:'textarea', value:item.requested_text || (item.reminder.text || '').replace(/^提醒你：/, ''), max:item.station?4096:item.reminder.kind==='execute'?2000:650, required:true});
   if (item.reminder.kind === 'execute' && item.owner_requested) {
    if (daily && !item.station) {
     const selector = field('workflow', '执行方式', {tag:'select'});
     selector.add(new Option('通用 AI 执行', ''));
     selector.add(new Option('美元汇率 · 固定流程', 'usd-cny-v1'));
     selector.add(new Option('固定消息 · 日期与星期', 'fixed-message-v1'));
     const template = field('template', '实际发送内容，可用 {日期}、{星期}、{时间}', {tag:'textarea', value:item.reminder.template||'', max:650});
     selector.value = item.reminder.workflow || '';
     fields.get('workflow').initial = selector.value;
     const note = node(form, 'p', '按北京时间查询中国货币网中间价和中行现汇买入价，按美元升贬值播报差额。缺少数据时自动补查。每天保存汇率，支持本会话查历史。定时任务不调用模型。', 'hint');
     const instruction = fields.get('text').input;
     const hint = node(form, 'p', '执行指令可编辑并保存。固定流程按预设规则执行，使用上方时间。要按指令自由生成内容，请选择通用 AI 执行，可能产生模型费用。', 'hint');
     instruction.parentElement.after(hint);
     const formatWindow=()=>timeInput.value+(endInput.value?'–'+endInput.value+'随机一次':'');
     let lastTime = formatWindow();
     const syncTime = () => {
      if (!timeInput.value) return;
      if (selector.value === 'usd-cny-v1' && lastTime) {
       for (const field of [instruction, fields.get('title').input]) {
        field.value = field.value.replace(/^(每天北京时间|每日\s*)(\d{1,2}:\d{2}(?:–\d\d:\d\d随机一次)?)(?![\d:])/, (match, prefix, time) =>
         time.padStart(5, '0') === lastTime ? prefix + formatWindow() : match);
       }
      }
      lastTime = formatWindow();
     };
     timeInput.addEventListener('change',syncTime);
     endInput.addEventListener('change',syncTime);
     const sync = () => {
      const fixed = selector.value === 'fixed-message-v1';
      note.hidden = selector.value !== 'usd-cny-v1';
      template.disabled = !fixed;
      template.required = fixed;
      template.parentElement.hidden = !fixed;
      hint.hidden = !selector.value;
     };
     selector.addEventListener('change', sync);
     sync();
    }
    const group = item.reminder.result_group;
    field('delivery_group', '投递群名（留空发回原会话）', {value:group ? window.WechatNames.display(group) : '', max:128});
   }
  }
  const status = node(form, 'p', '', 'hint');
  status.setAttribute('role', 'status');
  const actions = node(form, 'div', undefined, 'inline-actions');
  const save = node(actions, 'button', item.creating?'保存定时消息':'保存修改', 'primary');
  save.type = 'submit';
   save.dataset.inlineSave = '';
  const cancel = node(actions, 'button', '取消', 'secondary');
  cancel.type = 'button';
  function closeEditor() {
   form.remove();
   if(item.creating)card.remove();
   edit.disabled = false;
   edit.focus();
  }
  cancel.addEventListener('click', closeEditor);
  edit.disabled = true;
  (recipient||timeInput).focus();
  form.addEventListener('submit', async event => {
   event.preventDefault();
   const payload = {action:item.creating?'create':'update'};
   if(item.station)payload.source_scope=item.scope;
   if(item.creating){
    payload.target=recipient.value;payload.request_key=requestKey;payload.kind=kind.value;
    if(kind.value==='execute'&&!window.confirm('确定'+(frequency.value==='daily'?'每天':'到时')+'调用工作站 AI 并把生成结果发送到「'+recipient.selectedOptions[0].text+'」？可能产生模型费用。'))return;
   }
   else if(item.station)payload.id=item.id;
   if (item.reminder) payload.expected_updated = item.updated;
   for (const [name, {input, initial, error}] of fields) {
    error.hidden = true;
    input.removeAttribute('aria-invalid');
    if (input.disabled) continue;
    if (item.creating || input.value !== initial) payload[name] = name === 'run_at' ? new Date(input.value).toISOString() : input.value;
   }
   if ((daily||frequency?.value==='daily') && ('daily_time' in payload || 'daily_end_time' in payload || 'daily_timezone' in payload)) {
    payload.daily = {time: fields.get('daily_time').input.value, timezone: fields.get('daily_timezone').input.value};
    if (endInput.value) payload.daily.end_time=endInput.value;
    delete payload.daily_end_time;
    delete payload.daily_time;
    delete payload.daily_timezone;
   }
   if (!payload.daily && ![...fields.keys()].some(name => name in payload)) {
    status.textContent = '没有改动要保存。';
    return;
   }
   save.disabled = true;
   cancel.disabled = true;
   status.textContent = '正在保存…';
   try {
    await api(item.station?'/api/agent/station-reminders':'/api/agent/tasks/' + encodeURIComponent(item.id), {method:'POST', json:payload});
    closeEditor();
    await refreshReminders();
   } catch (err) {
    const name = (err.message.match(/参数 \$\.([a-z_.]+)/) || [])[1]?.replace('.', '_');
    const entry = fields.get(name);
    if (entry) {
     entry.error.textContent = err.message;
     entry.error.hidden = false;
     entry.input.setAttribute('aria-invalid', 'true');
     entry.input.focus();
    }
    status.textContent = err.message;
    save.disabled = false;
    cancel.disabled = false;
   }
  });
 }
 async function changeReminder(id,action,button){button.disabled=true;$('#reminder-state').textContent='正在保存…';try{await api('/api/agent/tasks/'+encodeURIComponent(id),{method:'POST',json:{action}});await refreshReminders(true)}catch(e){$('#reminder-state').textContent='操作失败：'+e.message;button.disabled=false}}
 async function refreshReminders(force=false) {
  if (state.reminderBusy) {if(force)state.reminderRefreshPending=true;return}
  if ($('#reminder-list form') || !window.WechatAdmin?.isAuthenticated()) return;
  const account=window.WechatAccountContext?.id,version=state.scheduleVersion;
  state.reminderBusy = true;
  try {
   const data = await api('/api/agent');
   if ($('#reminder-list form')) return;
   if(account!==window.WechatAccountContext?.id||version!==state.scheduleVersion||!window.WechatAdmin.isAuthenticated())return;
   showSchedule(data.station_schedule);
   state.reminders = data.reminders || (data.tasks || []).filter(x => x.reminder || x.reminder_due || (x.owner_requested && x.next && !x.plugin_job && !x.delivery));
   for(const item of state.reminders)if(item.station)item.scope=state.schedule?.source_scope;
   renderReminders();
  } catch (err) {
   $('#reminder-state').textContent = '读取失败：' + err.message;
  } finally {
   state.reminderBusy = false;
   if(state.reminderRefreshPending){state.reminderRefreshPending=false;void refreshReminders()}
  }
 }
 function selectSurfTab(name){const reminders=name==='reminders';$('#surf').classList.toggle('reminder-tab-active',reminders);$('#surf-pane').hidden=reminders;$('#reminder-pane').hidden=!reminders;for(const [id,selected] of [['surf-tab',!reminders],['reminder-tab',reminders]]){$('#'+id).classList.toggle('active',selected);$('#'+id).setAttribute('aria-selected',String(selected));$('#'+id).tabIndex=selected?0:-1}if(reminders)refreshReminders()} function dirty(){state.dirty=true;state.version++;$('#surf-save-state').textContent='有未保存的自主活动设置。'}
 function renderTargets(){const box=$('#surf-targets'),query=$('#surf-target-search').value.trim().toLowerCase();box.replaceChildren();const ids=new Set([...state.allowed,...state.selected]);let matches=0;
  for(const [kind,title] of [['group','群聊'],['friend','好友私信'],['filehelper','文件传输助手'],['revoked','已失去回复授权的目标']]){
   const rows=[...ids].map(id=>({id,name:state.directory.get(id)?.name||(id==='filehelper'?'文件传输助手':id),kind:!state.allowed.has(id)?'revoked':id==='filehelper'?'filehelper':id.endsWith('@chatroom')?'group':'friend'})).filter(x=>x.kind===kind&&(!query||[x.name,x.id].join(' ').toLowerCase().includes(query)));if(!rows.length)continue;
   const group=node(box,'fieldset',undefined,'surf-target-group');node(group,'legend',title);
   for(const item of rows){matches++;const label=node(group,'label',undefined,'surf-target-choice');label.dataset.thread=item.id;const check=node(label,'input');check.type='checkbox';check.checked=state.selected.has(item.id);check.setAttribute('aria-label',item.name+' 冲浪分享');const copy=node(label,'span');node(copy,'strong',item.name);node(copy,'small',item.id);if(kind==='revoked')node(copy,'small','请取消选择或恢复回复授权后保存');
    check.addEventListener('change',()=>{if(check.checked&&state.selected.size>=30){check.checked=false;$('#surf-target-state').textContent='最多选择30个分享目标。';return}if(check.checked)state.selected.add(item.id);else state.selected.delete(item.id);dirty();if(kind==='revoked'){renderTargets();$('#surf-target-search').focus({preventScroll:true})}$('#surf-target-state').textContent='已选择 '+state.selected.size+' 个分享目标；每次浏览最多向其中一个目标分享。'})
   }
  }
  if(!matches)node(box,'p',query?'没有匹配的目标。':'暂无已授权会话，请先在回复规则中添加。','empty');
 }
 async function refreshTargets(){if(state.targetBusy||!window.WechatAdmin?.isAuthenticated())return;state.targetBusy=true;$('#surf-target-refresh').disabled=true;try{const data=await api('/api/companion/targets');state.directory=new Map((data.items||[]).map(x=>[x.id,x]));state.allowed=new Set((data.items||[]).map(x=>x.id));renderTargets();$('#surf-target-state').textContent='已选择 '+state.selected.size+' 个分享目标；每次浏览最多向其中一个目标分享。'}catch(e){$('#surf-target-state').textContent='目标名称读取失败：'+e.message+'；保留已有选择。'}finally{state.targetBusy=false;$('#surf-target-refresh').disabled=false}}
 function settingsToForm(s){
  if(!s||typeof s!=='object')throw new Error('自主活动设置尚未读取，请刷新后重试');
  $('#surf-enabled').checked=s.enabled===true;
  $('#surf-force-share').checked=!!s.force_share;
  $('#surf-max-sessions').value=s.max_sessions_per_day||4;
  $('#surf-topics').value=(s.topics||[]).join('\n');
  state.selected=new Set(s.threads||[]);
  state.settings=s;
  fillDiscovery(s.discovery);
  window.WechatProactive?.load(s);
  $('#surf-settings-fields').disabled=false;
  $('#surf-save').disabled=false;
  renderTargets();
 }
 async function refresh(){
  if(state.busy||!window.WechatAdmin?.isAuthenticated())return;
  state.busy=true;
  try{
   const r=await api('/api/surf'),enabled=r.settings?.enabled===true;
   $('#surf-schedule').textContent=(enabled?(r.quiet_now?'安静时段，自主活动暂停':'自主发言与冲浪已开启'):'自主发言与冲浪未开启')+' · 今日冲浪已安排 '+(r.sessions||0)+' / '+r.settings.max_sessions_per_day+' 次'+(enabled&&!r.quiet_now&&r.next&&!r.next.startsWith('0001')?' · 最早可安排 '+time(r.next):'');
   $('#surf-share-state').textContent=(enabled?(r.share_permission?'未选择分享目标时只浏览记录；分享须在发送前仍获授权。':'主动分享暂不可用：只浏览记录，不向会话分享。'):'自主活动关闭，现有记录仍可查看。')+' 安静时段 '+r.quiet_start+'–'+r.quiet_end+'（'+r.timezone+'），与 Agent 设置同步。';
   const previousAllowed=JSON.stringify([...state.allowed]);
   state.allowed=new Set(r.allowed_threads||[]);
   if(!state.settings||!state.dirty&&!state.saving&&JSON.stringify(r.settings)!==JSON.stringify(state.settings))settingsToForm(r.settings);
   else if(previousAllowed!==JSON.stringify([...state.allowed]))renderTargets();
   if(!state.ready){state.items=r.items||[];state.ready=true;render()}
   else{const items=r.items||[];if(JSON.stringify(items)!==JSON.stringify(state.items)){state.pending=items;$('#surf-new').hidden=false}}
   $('#surf-error').textContent='';
  }catch(e){$('#surf-error').textContent='读取失败：'+e.message}
  finally{state.busy=false}
 }
 async function save(){
  if(state.saving||!state.settings)return;
  const button=$('#surf-save'),version=state.version;
  const topics=$('#surf-topics').value.split(/\r?\n/).map(s=>s.trim()).filter(Boolean),threads=[...state.selected],maxSessions=Number($('#surf-max-sessions').value);
  button.disabled=true;state.saving=true;
  try{
   if(!Number.isInteger(maxSessions)||maxSessions<1||maxSessions>24)throw new Error('每天最多冲浪次数应为1至24');
   if(!topics.length)throw new Error('至少填写一个兴趣主题');
   if(threads.length>30)throw new Error('最多选择30个分享目标');
   if(threads.some(id=>!state.allowed.has(id)))throw new Error('请取消已失去回复授权的分享目标，或先恢复授权');
   const proactive=window.WechatProactive?.settings?.();
   if(!proactive)throw new Error('主动发言目标尚未读取，请刷新后重试');
   if(proactive.proactive_threads.some(id=>!state.allowed.has(id)))throw new Error('请取消已失去回复授权的发言目标，或先恢复授权');
   const saved=await api('/api/surf',{method:'POST',json:{...state.settings,...proactive,enabled:$('#surf-enabled').checked,force_share:$('#surf-force-share').checked,max_sessions_per_day:maxSessions,topics,threads,discovery:readDiscovery()}});
   state.settings=saved;
   if(version===state.version){state.dirty=false;settingsToForm(saved);$('#surf-save-state').textContent='自主活动设置已保存；关闭时不会安排新活动。'}
   else $('#surf-save-state').textContent='上一份设置已保存，后续修改尚未保存。';
   await refresh();await window.WechatProactive?.refresh?.();
  }catch(e){$('#surf-save-state').textContent='保存失败：'+e.message}
  finally{button.disabled=!state.settings;state.saving=false}
 }
 const weightNames={recommendations:'推荐流',community:'社区热门',subscriptions:'订阅更新',related:'关联漫游',search:'搜索核实'};
 const formatNames={text:'文字',voice:'音乐',video:'视频',image:'图片'};
 let discoveryConfig=null,historyBusy=false;
 function fillDiscovery(d){if(!d)return;discoveryConfig=structuredClone(d);const box=$('#surf-builtin-sources');box.replaceChildren();node(box,'legend','内容源');for(const source of d.sources.filter(x=>!x.id.startsWith('custom-'))){const label=node(box,'label',undefined,'surf-source-choice'),check=node(label,'input');check.type='checkbox';check.checked=source.enabled;check.dataset.source=source.id;node(label,'span',source.name+' · '+(formatNames[source.kind]||source.kind));check.addEventListener('change',dirty)}$('#surf-rss-sources').value=d.sources.filter(x=>x.id.startsWith('custom-')).map(x=>x.name+' | '+x.url+' | '+formatNames[x.kind]).join('\n')}
 function readDiscovery(){if(!discoveryConfig)throw new Error('内容发现设置尚未读取，请刷新后重试');const d=structuredClone(discoveryConfig);d.sources=d.sources.filter(x=>!x.id.startsWith('custom-')).map(x=>({...x,enabled:$('#surf-builtin-sources input[data-source="'+x.id+'"]').checked}));const formats={文字:'text',音乐:'voice',视频:'video',图片:'image'};for(const [i,line]of $('#surf-rss-sources').value.split(/\r?\n/).map(x=>x.trim()).filter(Boolean).entries()){const [name,url,kind]=line.split('|').map(x=>x.trim());let u;try{u=new URL(url)}catch{}if(!name||!u||!['http:','https:'].includes(u.protocol)||u.username||u.password||!formats[kind])throw new Error('订阅格式应为：名称 | 公开网址 | 文字／音乐／视频／图片');d.sources.push({id:'custom-'+i,name,url,type:'rss',kind:formats[kind],enabled:true})}if(d.sources.length>12||!d.sources.some(x=>x.enabled))throw new Error('最多12个内容源，至少启用一个');return d}
 const historyStates={failed:'读取、生成或发送失败',blocked:'分享被权限或预算阻止',browsing:'已发现候选',prepared:'已准备，等待发送',shared:'已分享',not_shared:'仅浏览，未分享',bookmarked:'已收藏'};
 function renderObservation(row,observation,candidates){
  const {state,offset=0,returned_characters:count,total_characters:total}=observation;
  const label={read_failed:'读取失败',read_unverified:'读取范围未核实',legacy_unproven:'旧版工具未记录正文范围',media_prepared:'已准备媒体'};
  let range=label[state]||'读取范围未核实';
  if(state==='body_read'&&Number.isSafeInteger(offset)&&Number.isSafeInteger(count)&&Number.isSafeInteger(total)&&count>0&&offset>=0&&offset+count<=total){
   range=`已读取正文第 ${offset+1}–${offset+count} 字（共 ${total} 字）`;
  }
  const item=candidates.find(c=>c.id&&c.id===observation.candidate_id);
  const title=item?.title;
  node(row,'p',title?title+' · '+range:range,'surf-observation');
 }
 async function refreshHistory(){
  if(historyBusy||!window.WechatAdmin?.isAuthenticated())return;
  historyBusy=true;$('#surf-history-refresh').disabled=true;
  try{
   const data=await api('/api/surf/history'),box=$('#surf-history-list'),pos=box.scrollTop,pagePos=window.scrollY;
   const expanded=new Set([...box.querySelectorAll('details[open]')].map(x=>x.dataset.session));
   box.replaceChildren();
   const bookmarks=(data.items||[]).filter(x=>x.bookmarked);
   if(bookmarks.length){node(box,'strong','收藏 · '+bookmarks.length+' 项');for(const item of bookmarks.slice(-15).reverse()){const p=node(box,'p'),a=node(p,'a',item.item.title);a.href=item.item.url;a.target='_blank';a.rel='noopener noreferrer'}}
   for(const session of (data.sessions||[]).slice(-20).reverse()){
    const row=node(box,'details',undefined,'surf-history-session');row.dataset.session=session.id;row.open=expanded.has(session.id);
    node(row,'summary',time(session.at)+' · '+(session.interest||weightNames[session.mode]||session.mode)+' · '+(historyStates[session.state]||session.state)+' · '+(session.candidates||[]).length+'项');
    const reason=session.reason||(session.state==='bookmarked'?'surf_bookmarked':'');
    node(row,'p','本轮结果：'+(reason?(surfReasons[reason]||window.WechatLogReason?.(reason)||reason):'旧记录未保存细分原因，请结合读取轨迹和工具结果查看。'));
    for(const item of session.candidates||[]){const p=node(row,'p'),a=node(p,'a',item.title);a.href=item.url;a.target='_blank';a.rel='noopener noreferrer';node(p,'small',' · 发现候选 · '+item.source+' / '+(formatNames[item.kind]||item.kind)+(session.selected===item.id?' / 本轮选择':''))}
    for(const observation of session.observations||[])renderObservation(row,observation,session.candidates||[]);
    if(!session.observations?.length&&session.visited?.length)node(row,'p','旧记录未保存读取范围。','hint');
    for(const failure of session.failures||[])node(row,'p','内容源异常：'+failure,'form-error');
    for(const failure of session.tool_failures||[])node(row,'p','工具异常：'+failure,'form-error');
   }
   if(!box.children.length)node(box,'p','尚无新机制的浏览记录。','empty');
   box.scrollTop=pos;window.scrollTo({top:pagePos,behavior:'instant'});
   $('#surf-history-state').textContent='最近20次浏览；展示具体结果，刷新保留展开项和阅读位置，不触发搜索或分享。';
  }catch(e){$('#surf-history-state').textContent='读取失败：'+e.message}
  finally{historyBusy=false;$('#surf-history-refresh').disabled=false}
 }

 refresh=window.WechatRefresh.join(refresh);refreshReminders=window.WechatRefresh.join(refreshReminders);
 refreshTargets=window.WechatRefresh.join(refreshTargets);
 refreshHistory=window.WechatRefresh.join(refreshHistory);
 window.WechatRefresh.bind($('#surf-history-refresh'),refreshHistory);$('#surf-history-panel').addEventListener('toggle',()=>{if($('#surf-history-panel').open)refreshHistory()});['surf-rss-sources'].forEach(id=>$('#'+id).addEventListener('input',dirty));
 $('#surf-tab').addEventListener('click',()=>selectSurfTab('surf'));$('#reminder-tab').addEventListener('click',()=>selectSurfTab('reminders'));window.WechatRefresh.bind($('#reminder-refresh'),refreshReminders);const reminderNav=document.querySelector('[data-reminder-tab="true"]');if(reminderNav)reminderNav.addEventListener('click',()=>setTimeout(()=>selectSurfTab('reminders'),0));
 $('#surf-save').addEventListener('click',save);window.WechatRefresh.bind($('#surf-refresh'),async()=>{await refresh();if(state.pending){state.items=state.pending;state.pending=null;$('#surf-new').hidden=true;render()}});['surf-origin','surf-status'].forEach(id=>$('#'+id).addEventListener('change',render));$('#surf-search').addEventListener('input',render);['surf-enabled','surf-force-share','surf-max-sessions','surf-topics'].forEach(id=>$('#'+id).addEventListener('input',dirty));$('#surf-target-search').addEventListener('input',renderTargets);window.WechatRefresh.bind($('#surf-target-refresh'),refreshTargets);
 window.addEventListener('wechat-admin:navigate',event=>{if(state.timer){clearInterval(state.timer);state.timer=null}if(event.detail?.section==='surf'){refresh();refreshTargets();refreshReminders();state.timer=setInterval(()=>{refresh();if(!$('#reminder-pane').hidden)refreshReminders()},5000)}});
 function clearSchedule(){
  state.scheduleVersion=(state.scheduleVersion||0)+1;
  state.reminders=[];showSchedule(null);
  $('#reminder-list').replaceChildren();
  $('#station-reminder-new').disabled=false;
  $('#reminder-state').textContent='正在读取提醒任务…';
 }
 window.addEventListener('wechat-admin:config-changed',()=>{
  clearSchedule();
  if($('#surf').classList.contains('active-page')){refresh();refreshTargets();refreshReminders(true)}
 });
 window.addEventListener('wechat-admin:logout',()=>{if(state.timer)clearInterval(state.timer);state.timer=null;state.items=[];clearSchedule();state.pending=null;state.ready=false;state.dirty=false;state.selected.clear();state.allowed.clear();state.directory.clear();state.settings=null;discoveryConfig=null;$('#surf-settings-fields').disabled=true;$('#surf-save').disabled=true;$('#surf-enabled').checked=false;$('#surf-save-state').textContent='';$('#surf-schedule').textContent='正在读取…';$('#surf-history-list').replaceChildren();state.version++;$('#surf-list').replaceChildren();$('#surf-targets').replaceChildren();$('#surf-topics').value='';$('#surf-target-search').value='';$('#surf-target-state').textContent='';$('#surf-new').hidden=true});
 window.WechatSurf={markDirty:dirty,isDirty:()=>state.dirty};
})();
