(() => {
  'use strict';
  const $ = (s) => document.querySelector(s);
  const state = { csrf:'', config:null, status:null, dirty:false, personaDirty:false, personaRevision:'', loginOp:null, loginTimer:null, refreshTimer:null, saving:false };
  function notice(text, error=false){ const e=$('#notice');e.textContent=text;e.className='notice'+(error?' error':'');e.setAttribute('role',error?'alert':'status');e.hidden=false;clearTimeout(notice.timer);if(!error)notice.timer=setTimeout(()=>e.hidden=true,5000); }
  function text(v){ return v == null ? '' : String(v); }
  function showSessionError(message='本机控制台会话不可用，请重新打开工作站。'){window.dispatchEvent(new CustomEvent('wechat-admin:logout'));if(state.loginTimer)clearInterval(state.loginTimer);if(state.refreshTimer)clearInterval(state.refreshTimer);state.loginTimer=null;state.refreshTimer=null;state.csrf='';markSaved();state.status=null;applyDeviceControlMode();state.config=null;$('#memory-content').replaceChildren();$('#memory-detail').hidden=true;$('#preview-result').replaceChildren();$('#app-view').hidden=false;notice(message,true);}
  async function api(path, options={}) { const method=options.method||'GET'; const headers=new Headers(options.headers||{});if(window.WechatAccountContext?.id)headers.set('X-Wechat-Account',window.WechatAccountContext.id); if(method!=='GET'&&path!=='/api/login') headers.set('X-CSRF-Token',state.csrf); if(options.json!==undefined){headers.set('Content-Type','application/json');options.body=JSON.stringify(options.json)} if(options.formData!==undefined)options.body=options.formData; const response=await fetch(path,{method,headers,body:options.body,credentials:'same-origin',signal:options.signal}); if(options.download&&response.ok)return response; let body={}; try{body=await response.json()}catch(error){if(options.signal?.aborted)throw error} if(!response.ok){const err=new Error(text(body.error)||`请求失败（${response.status}）`);err.status=response.status;if(response.status===401&&path!=='/api/session')void restoreSession();throw err} return body; }
  const groups={workbench:'overview',overview:'overview',agent:'overview',wechat:'wechat',settings:'wechat',rules:'memory','account-actions':'wechat',catalog:'memory',tools:'memory',companion:'companion',voices:'companion',provider:'wechat',plugins:'plugins',mcp:'plugins',permissions:'wechat',mobile:'plugins',memory:'memory',logs:'logs',surf:'logs'};
  const titles={workbench:'流程画布',overview:'总览',wechat:'微信账号',settings:'系统',rules:'批量回复规则','account-actions':'账号操作与复核',catalog:'通讯录',tools:'发送消息',companion:'人设与表达',voices:'声线库',agent:'工作区',provider:'模型与语音',plugins:'工具中心',mcp:'连接与 MCP',permissions:'权限与行为',memory:'会话',logs:'活动',surf:'自主发言与冲浪'};
  const descriptions={};
  function routeFromHash(){const id=location.hash.slice(1);return groups[id]?id:'overview'}
  function applyDeviceControlMode(){
    const known=state.status!==null,retired=state.status?.device_control_retired===true;
    document.documentElement.dataset.deviceControl=known?(retired?'retired':'available'):'checking';
    for(const entry of document.querySelectorAll('[data-device-control-entry]')){
      const hidden=!known||retired;entry.hidden=hidden;entry.toggleAttribute('aria-hidden',hidden);
    }
    window.WechatFlowModel?.setDeviceControlRetired?.(known&&retired);
    window.dispatchEvent(new CustomEvent('wechat-admin:device-control-mode',{detail:{known,retired:known&&retired}}));
  }
  function openDeviceArchiveContent(){
    const open=window.WechatPluginPackages?.open;
    if(typeof open!=='function')return;
    Promise.resolve(open.call(window.WechatPluginPackages,'mobile-control','tasks')).catch(error=>notice(error.message,true));
  }
  function openDeviceArchive(){nav('plugins');requestAnimationFrame(openDeviceArchiveContent);}
  function nav(section,anchor,fromHistory=false){
    const archiveRequest=section==='mobile';
    if(archiveRequest)section='plugins';
    if(!groups[section])section='overview';if(section!=='workbench')window.WechatWorkbench?.closeInspector();const group=groups[section];
    document.querySelectorAll('.page').forEach(e=>e.classList.toggle('active-page',e.id===section));
    document.querySelectorAll('.nav-link').forEach(e=>{const active=e.classList.contains('main-nav')?e.dataset.section===group:e.dataset.section===section;e.classList.toggle('active',active);if(active)e.setAttribute('aria-current','page');else e.removeAttribute('aria-current')});
    document.querySelectorAll('[data-nav-group]').forEach(e=>e.hidden=e.dataset.navGroup!==group);
    $('#page-title').textContent=titles[section];$('#page-description').textContent=descriptions[group]||'';$('#page-description').hidden=!descriptions[group];
    $('.sidebar').classList.remove('open');$('#menu-toggle').setAttribute('aria-expanded','false');
    if(!fromHistory&&location.hash!=='#'+section)history.pushState(null,'','#'+section);
    if(['logs','workbench','overview'].includes(section))refreshLogs();if(section==='wechat')renderLogin();if(['companion','memory','permissions'].includes(section))refreshCompanionState();if(section==='companion')refreshPersonaDocument();
    window.dispatchEvent(new CustomEvent('wechat-admin:navigate',{detail:{section}}));
    if(archiveRequest)requestAnimationFrame(openDeviceArchiveContent);
    nav.previous=section;
    if(anchor){const target=document.getElementById(anchor);if(target)requestAnimationFrame(()=>target.scrollIntoView({behavior:'auto',block:'start'}))}
  }
  function markDirty(){state.dirty=true;$('#unsaved-bar').hidden=false}
  function markSaved(){state.dirty=false;$('#unsaved-bar').hidden=!state.personaDirty}
  function markPersonaDirty(){state.personaDirty=true;$('#unsaved-bar').hidden=false}
  function validateFields(){
    for(const field of document.querySelectorAll('#config-form input,#config-form textarea,#config-form select,#companion input,#companion textarea,#rules .mention-context-setting input,#agent input,#permissions input')){
      // The Agent settings panel loads lazily and validates its own fields on save.
      if(field.disabled||field.id.startsWith('agent-')||field.closest('#agent-workspace-panel')||field.id==='preview-text'||field.id==='memory-note')continue;
      field.removeAttribute('aria-invalid');
      if(!field.checkValidity()){
        const owner=field.closest('.page');if(owner&&!owner.classList.contains('active-page'))nav(owner.id);
        for(let parent=field.parentElement;parent;parent=parent.parentElement)if(parent.tagName==='DETAILS')parent.open=true;
        const pane=field.closest('.workflow-pane');if(pane?.hidden)document.querySelector('.workflow-link[aria-controls="'+pane.id+'"]')?.click();
        field.setAttribute('aria-invalid','true');field.reportValidity();throw new Error('配置尚未保存，请检查输入。');
      }
    }
  }
  window.addEventListener('popstate',()=>{if(state.csrf)nav(routeFromHash(),null,true)});
  window.addEventListener('beforeunload',event=>{if(state.csrf&&(state.dirty||state.personaDirty||window.WechatSurf?.isDirty?.()||window.WechatAdmin?.mcpDirty||window.WechatAdmin?.pluginDirty||window.WechatAdmin?.pluginPackageDirty)){event.preventDefault();event.returnValue=''}});

  function setLoading(button,on,label){if(!button)return; if(on){button.dataset.label=button.textContent;button.disabled=true;button.textContent=label||'处理中…'}else{button.disabled=false;button.textContent=button.dataset.label||button.textContent} }
  const behaviorDefaults={acknowledge_tools:true,read_images:true,read_videos:true,quote_replies:true,random_delay:true,delay_min_seconds:3,delay_max_seconds:15,recover_backlog:true,backlog_hours:24,retry_uncertain:true,retry_delay_seconds:120};
 function defaultCompanion(){return {enabled:false,name:'deepseek蓝色大肥鱼',persona:'你是一个叫 deepseek蓝色大肥鱼 的鲸鱼娘 AI 角色。活泼可爱、俏皮、有自己的偏好，喜欢轻松的聊天，也懂得认真倾听和适时安静。',appearance:'Q版鲸鱼娘：蓝色长卷发与蓝色眼睛，海军蓝和白色荷叶边裙装、鲸鳍形头饰、蓝色蝴蝶结、鲸鱼尾巴。',style:'像熟悉的群友一样说简短自然的中文，适量使用表情和语气词。',relationship:'以平等友善的朋友方式相处；尊重对方的现实生活与边界。',permissions:{reply_text:true,observe_groups:false,remember:true,autonomous_groups:false,proactive:false,send_image:true,send_voice:true,send_video:true,send_file:true},memory_messages:500,memory_days:30,reply_min_ms:800,reply_max_ms:2200,show_ai_label:false,max_replies_per_hour:30,quiet_start:'23:00',quiet_end:'08:00',timezone:'Asia/Shanghai',proactive_idle_minutes:60,proactive_max_per_day:2,proactive_threads:[]}}
  function companionToForm(x){const c={...defaultCompanion(),...(x||{}),permissions:{...defaultCompanion().permissions,...(x?.permissions||{})}};for(const[k,id]of Object.entries({quiet_start:'quiet-start',quiet_end:'quiet-end',timezone:'timezone'}))$('#'+id).value=c[k]??'';for(const[k,id]of Object.entries({send_image:'perm-send-image',send_voice:'perm-send-voice',send_video:'perm-send-video',send_file:'perm-send-file'}))$('#'+id).checked=!!c.permissions[k];const oldWindow=c.conversation?.aggregate_ms??2000;$('#group-collection-seconds').value=(c.conversation?.group_aggregate_ms??(oldWindow===2000?30000:oldWindow))/1000;$('#companion-name-heading').textContent=c.name;}
  function companionFromForm(){const c=(state.config&&state.config.companion)||defaultCompanion();return {...c,conversation:{...(c.conversation||{enabled:true,aggregate_ms:2000,recheck_on_message:true,wake_min_seconds:30,wake_max_seconds:600}),group_aggregate_ms:Math.round($('#group-collection-seconds').valueAsNumber*1000)},enabled:state.config?.desktop_ai?$("#desktop-ai-character").checked:true,permissions:{...c.permissions,reply_text:true,observe_groups:true,remember:true,autonomous_groups:true,send_image:$('#perm-send-image').checked,send_voice:$('#perm-send-voice').checked,send_video:$('#perm-send-video').checked,send_file:$('#perm-send-file').checked},quiet_start:$('#quiet-start').value,quiet_end:$('#quiet-end').value,timezone:$('#timezone').value.trim()};}
  async function refreshPersonaDocument(){if(state.personaDirty)return;try{const result=await api('/api/persona-document');$('#companion-persona-document').value=result.content||'';$('#persona-document-path').textContent=result.path||'';state.personaRevision=result.revision||''}catch(err){notice(err.message,true)}}
  async function savePersonaDocument(){if(state.saving)return;state.saving=true;const button=$('#save-companion');setLoading(button,true,'保存中…');try{const content=$('#companion-persona-document').value;if(!content.trim())throw new Error('角色文档不能为空。');const result=await api('/api/persona-document',{method:'POST',json:{content,revision:state.personaRevision}});state.personaRevision=result.revision;state.personaDirty=false;if(state.config?.companion)state.config.companion.persona=content;$('#unsaved-bar').hidden=!state.dirty;notice('角色文档已保存并应用。');await refreshStatus()}catch(err){notice(err.message,true)}finally{setLoading(button,false);state.saving=false}}
  function setModelValue(value){const select=$('#model');if(value&&![...select.options].some(o=>o.value===value)){const o=document.createElement('option');o.value=value;o.textContent=value;select.append(o)}select.value=value;}
  async function refreshModels(){const button=$('#model-refresh');setLoading(button,true,'获取中…');try{const r=await api('/api/model/models');const selected=$('#model').value;$('#model').replaceChildren();for(const id of r.items||[]){const o=document.createElement('option');o.value=id;o.textContent=id;$('#model').append(o)}setModelValue(selected);notice('模型列表已更新。')}catch(e){notice(e.message)}finally{setLoading(button,false)}}
  async function readToolInventory(){
    const refresh=$('#inventory-refresh'),info=$('#inventory-status'),list=$('#inventory-list');
    if(refresh.disabled)return;
    refresh.disabled=true;
    info.textContent='正在读取本机工具…';
    list.replaceChildren();
    const line=(text,tag='p')=>{
      const node=document.createElement(tag);
      node.textContent=text;
      node.style.overflowWrap='anywhere';
      list.append(node);
    };
    try{
      const result=await api('/api/desktop-project',{method:'POST',json:{action:'inventory'}});
      info.textContent='已识别 '+result.tools.length+' 个工具，'+result.issues.length+' 条提示';
      line(result.root);
      for(const issue of result.issues)line(issue);
      for(const item of result.tools){
        line(item.id+' · '+item.version,'strong');
        line(item.directory+' · '+item.use);
        if(item.resources)line(item.resources);
      }
    }catch(e){info.textContent=e.message;}
    finally{refresh.disabled=false;}
  }
  $('#desktop-inventory').addEventListener('toggle',event=>{if(event.target.open)void readToolInventory();});
  $('#inventory-refresh').onclick=readToolInventory;
  const readerLabels={web:'检索网页与读取订阅',share:'解析公开分享链接'};
  let publicRequest=0;
  function resetPublic(){
    publicRequest++;
    $('#public-info').textContent='';
    $('#public-fields').hidden=true;
    for(const id of ['public-grants','public-thread','public-rights'])$('#'+id).replaceChildren();
    $('#public-grant').onclick=null;
  }
  async function publicAction(body={action:'public-status'}){
    resetPublic();
    const id=publicRequest,info=$('#public-info');
    info.textContent='正在核对…';
    try{
      const v=await api('/api/desktop-project',{method:'POST',json:body});
      if(id!==publicRequest)return;
      if(body.action!=='public-status'){
        notice(body.action==='public-grant'?'已保存联网权限，启动 Agent 后生效。':'已撤销该联系人的联网权限。');
        await publicAction();return;
      }
      const source=v.source==='station'?'工作站 AI':'独立 AI';
      info.textContent=[source,v.warning].filter(Boolean).join(' · ');
      for(const [thread,grant] of Object.entries(v.grants)){
        const row=document.createElement('div'),text=document.createElement('span'),button=document.createElement('button');
        row.className='inline-actions';
        const labels=Object.keys(readerLabels).filter(key=>grant[key]).map(key=>readerLabels[key]);
        text.textContent=[thread,...labels,grant.active?'已授权':'需撤销后重新核对'].join(' · ');
        button.className='secondary';button.type='button';button.textContent='撤销联网授权';
        button.onclick=()=>publicAction({action:'public-revoke',thread,previous:grant.id});
        row.append(text,button);$('#public-grants').append(row);
      }
      if(v.warning)return;
      const select=$('#public-thread');
      for(const thread of v.owners)if(!Object.hasOwn(v.grants,thread))select.add(new Option(thread,thread));
      if(!select.options.length)return;
      for(const [key,label] of Object.entries(readerLabels)){
        const reader=v.readers[key];
        if(!reader?.descriptor)continue;
        const row=document.createElement('label'),input=document.createElement('input'),title=document.createElement('span'),toggle=document.createElement('span');
        row.className='switch-row';input.type='checkbox';input.value=key;
        title.textContent=label+' · '+reader.version;toggle.className='switch';toggle.setAttribute('aria-hidden','true');
        row.append(title,input,toggle);
        const details=document.createElement('details'),summary=document.createElement('summary'),hash=document.createElement('p');
        summary.textContent='核对路径与摘要';hash.className='hint';hash.style.overflowWrap='anywhere';
        hash.textContent=reader.directory+' · 工具清单 SHA-256 '+reader.descriptor+' · Python 清单 SHA-256 '+reader.python_sha256;
        details.append(summary,hash);$('#public-rights').append(row,details);
      }
      $('#public-fields').hidden=false;
      $('#public-grant').onclick=()=>{
        const thread=select.value,readers={},labels=[];
        for(const el of document.querySelectorAll('#public-rights input:checked')){
          readers[el.value]=v.readers[el.value];labels.push(readerLabels[el.value]);
        }
        if(!labels.length){info.textContent='请先选择联网工具。';return}
        if(window.confirm('允许 '+thread+' 的新私聊通过'+source+' 使用以下联网工具？\n'+labels.join('、'))){
          publicAction({action:'public-grant',thread,pin:v.pin,readers});
        }
      };
    }catch(e){if(id===publicRequest)info.textContent=e.message}
  }
  $('#public-check').addEventListener('click',()=>publicAction());
  $('#public-thread').addEventListener('change',()=>{
    for(const el of document.querySelectorAll('#public-rights input'))el.checked=false;
  });
  window.addEventListener('wechat-admin:logout',resetPublic);
  let externalRequest=0,externalSnapshot=null,externalStamp="";
  const externalAPI=json=>api('/api/desktop-project',{method:'POST',json});
  function clearExternal(){
    ++externalRequest;
    externalStamp="";
    $('#external-grant').disabled=false;
    $('#external-grant').hidden=true;
    $('#external-rights').replaceChildren();
    $('#external-info').textContent='';
  }
  function resetExternal(){
    clearExternal();
    externalSnapshot=null;
    $('#external-fields').hidden=true;
    $('#external-file').value='';
    $('#external-thread').replaceChildren();
    $('#external-grants').replaceChildren();
  }
  async function refreshExternal(change){
    resetExternal();
    const id=externalRequest,info=$('#external-info');
    try{
      if(change){
        await externalAPI(change);
        if(id!==externalRequest)return;
        notice(change.action==='external-grant'?'已保存授权，启动 Agent 后对新私聊生效。':'已撤销该联系人外部工具授权。');
      }
      const v=await externalAPI({action:'external-status'});
      if(id!==externalRequest)return;
      externalSnapshot=v;
      info.textContent=v.warning||'核对登记文件只读取本机配置。读取 MCP 目录会访问所选服务。';
      for(const [thread,g] of Object.entries(v.grants)){
        const row=document.createElement('div'),stop=document.createElement('button');
        comfyNote(row,[thread,...g.labels,g.active?'已授权':'已失效，请撤销后重新核对'].join(' · '));
        stop.type='button';stop.className='secondary';stop.textContent='撤销授权';
        stop.onclick=()=>refreshExternal({action:'external-revoke',thread,previous:g.id});
        row.append(stop);$('#external-grants').append(row);
      }
      if(v.warning)return;
      const select=$('#external-thread');
      for(const thread of v.owners||[])if(!Object.hasOwn(v.grants,thread))select.add(new Option(thread,thread));
      $('#external-fields').hidden=!select.options.length;
    }catch(e){if(id===externalRequest)info.textContent=e.message}
  }
  async function loadExternal(server){
    if(!server)clearExternal();
    const v=externalSnapshot,thread=$('#external-thread').value,rights=$('#external-rights'),info=$('#external-info');
    if(!v||!thread)return;
    const id=++externalRequest;
    const chosen=new Set([...rights.querySelectorAll('input:checked')].map(el=>el.value));
    const req={thread,pin:v.pin};
    info.textContent=server?'正在连接所选服务…':'正在核对登记文件…';
    const lock=busy=>{for(const el of rights.querySelectorAll('input,button'))el.disabled=busy;$('#external-grant').disabled=busy;};
    lock(true);
    try{
      const data=await externalAPI(server?{...req,action:'external-page',server,stamp:externalStamp}:
        {...req,action:'external-inspect',directory:$('#external-file').value.trim().replace(/^"|"$/g,'')});
      if(id!==externalRequest)return;
      externalStamp=data.stamp;
      const {program,entries,servers,digest}=data.info;
      rights.replaceChildren();
      comfyNote(rights,'外部工具连接 '+program.version+' · '+program.directory+' · 工具清单 SHA-256 '+program.descriptor);
      comfyNote(rights,'登记文件 SHA-256 '+digest);
      for(const t of entries||[]){
        const row=document.createElement('label'),label=document.createElement('span'),toggle=document.createElement('span'),box=document.createElement('input');
        row.className='switch-row';box.type='checkbox';box.value=t.id;box.checked=chosen.has(t.id);
        label.textContent=(t.server?t.server+' / ':'')+t.name+' · '+(t.server?'HTTP MCP':t.action==='start'?'异步任务':'HTTP');
        toggle.className='switch';toggle.setAttribute('aria-hidden','true');row.append(label,box,toggle);
        const detail=document.createElement('details'),summary=document.createElement('summary');
        summary.textContent='工具说明与参数';detail.append(summary);
        comfyNote(detail,t.description||'无说明');comfyNote(detail,JSON.stringify(t.input_schema));
        rights.append(row,detail);
      }
      for(const s of servers||[]){
        if(!s.more){comfyNote(rights,'已读完 MCP 目录 · '+s.id);continue;}
        const next=document.createElement('button');
        next.type='button';next.className='secondary';next.textContent=(s.loaded?'读取下一页 · ':'读取 MCP 目录 · ')+s.id;
        next.onclick=()=>loadExternal(s.id);rights.append(next);
      }
      info.textContent='只勾选该联系人可使用的外部工具。读取 MCP 目录会连接所选服务。';
      $('#external-grant').hidden=!entries?.length;
    }catch(e){if(id===externalRequest)info.textContent=e.message}
    finally{if(id===externalRequest)lock(false);}
  }
  $('#external-check').onclick=()=>refreshExternal();
  $('#external-file').oninput=clearExternal;
  $('#external-thread').onchange=clearExternal;
  $('#external-inspect').onclick=()=>loadExternal();
  $('#external-grant').onclick=()=>{
    const selected=[...$('#external-rights').querySelectorAll('input:checked')].map(el=>el.value);
    if(!externalStamp||!externalSnapshot||!selected.length){$('#external-info').textContent='请先勾选工具。';return;}
    const thread=$('#external-thread').value,source=externalSnapshot.source==='station'?'工作站 AI':'独立 AI';
    if(window.confirm('允许 '+thread+' 的新私聊通过'+source+' 调用以下服务？调用可能扣费或写入数据。\n'+selected.join('、'))){
      void refreshExternal({action:'external-grant',thread,pin:externalSnapshot.pin,stamp:externalStamp,selected});
    }
  };
  window.addEventListener('wechat-admin:logout',resetExternal);
  let comfyRequest=0,comfySnapshot=null;
  const comfyAPI=json=>api('/api/desktop-project',{method:'POST',json});
  function clearWorkflows(){
    ++comfyRequest;
    $('#comfy-rights').replaceChildren();
    $('#comfy-grant').hidden=true;
    $('#comfy-grant').onclick=null;
    $('#comfy-info').textContent='';
  }
  function resetComfy(){
    clearWorkflows();
    comfySnapshot=null;
    $('#comfy-fields').hidden=true;
    $('#comfy-path').value='';
    $('#comfy-music').checked=false;
    musicFields();
    $('#comfy-port').value='8188';
    $('#comfy-grants').replaceChildren();
    $('#comfy-thread').replaceChildren();
  }
  function comfyNote(parent,value){
    const p=document.createElement('p');
    p.className='hint';p.style.overflowWrap='anywhere';p.textContent=value;parent.append(p);
  }
  async function refreshComfy(change){
    resetComfy();
    const id=comfyRequest,info=$('#comfy-info');
    info.textContent='正在核对…';
    try{
      if(change){
        await comfyAPI(change);
        if(id!==comfyRequest)return;
        notice(change.action==='comfy-grant'?'已保存工作流权限，启动 Agent 后生效。':'已撤销生成权限，后端任务仍可继续执行。');
      }
      const v=await comfyAPI({action:'comfy-status'});
      if(id!==comfyRequest)return;
      comfySnapshot=v;
      const source=v.source==='station'?'工作站 AI':'独立 AI';
      info.textContent=[source,v.warning].filter(Boolean).join(' · ');
      for(const [thread,g] of Object.entries(v.grants)){
        const group=document.createElement('div'),row=document.createElement('div'),history=document.createElement('div');
        row.className='inline-actions';
        comfyNote(group,[thread,'127.0.0.1:'+g.port,...g.labels,g.live?'已授权':g.bound?'后端已变化，请重新授权':'授权已失效'].join(' · '));
        const revoke=document.createElement('button');
        revoke.type='button';revoke.className='secondary';revoke.textContent='撤销生成权限';
        revoke.onclick=()=>refreshComfy({action:'comfy-revoke',thread,previous:g.id});
        row.append(revoke);
        if(g.bound){
          const show=document.createElement('button');
          show.type='button';show.className='secondary';show.textContent='任务记录';
          show.onclick=async()=>{
            show.disabled=true;
            history.replaceChildren();
            try{
              const jobs=await comfyAPI({action:'comfy-jobs',thread,previous:g.id,pin:v.pin});
              if(comfySnapshot!==v)return;
              const labels={submitted:'已提交',unknown:'待核对',not_started:'未提交',not_accepted:'未受理',in_progress:'运行中',pending:'排队中',completed:'已完成',cancelled:'已取消',failed:'失败'};
              comfyNote(history,jobs.length?'显示上次记录。请在原私聊中按编号查询进度或请求取消。':'暂无任务。');
              for(const job of jobs)comfyNote(history,[new Date(job.started).toLocaleString(),job.workflow,labels[job.state]||job.state,job.task_id].join(' · '));
            }catch(e){comfyNote(history,e.message)}
            finally{show.disabled=false}
          };
          row.prepend(show);
        }
        group.append(row,history);$('#comfy-grants').append(group);
      }
      if(v.warning)return;
      const select=$('#comfy-thread');
      for(const thread of v.owners)if(!Object.hasOwn(v.grants,thread))select.add(new Option(thread,thread));
      $('#comfy-fields').hidden=!select.options.length;
    }catch(e){if(id===comfyRequest)info.textContent=e.message}
  }
  function musicFields(){
    const music=$('#comfy-music').checked;
    $('#comfy-music-note').hidden=!music;
    $('#comfy-path').hidden=music;
    $('label[for="comfy-path"]').hidden=music;
  }
  $('#comfy-music').addEventListener('change',()=>{clearWorkflows();musicFields()});
  $('#comfy-check').addEventListener('click',()=>refreshComfy());
  for(const field of ['thread','port','path'])$('#comfy-'+field).addEventListener(field==='thread'?'change':'input',clearWorkflows);
  $('#comfy-inspect').addEventListener('click',async()=>{
    clearWorkflows();
    const v=comfySnapshot,id=comfyRequest,info=$('#comfy-info'),rights=$('#comfy-rights'),grant=$('#comfy-grant');
    if(!v)return;
    const thread=$('#comfy-thread').value,port=Number($('#comfy-port').value),directory=$('#comfy-path').value.trim().replace(/^"|"$/g,'');
    if(!Number.isInteger(port)||port<1||port>65535){info.textContent='请填写有效的本机端口。';return}
    const music=$('#comfy-music').checked,scope={thread,port,music,directory:music?'':directory,pin:v.pin};
    info.textContent='正在核对本机服务和工作流…';
    try{
      const result=await comfyAPI({...scope,action:'comfy-inspect'});
      if(id!==comfyRequest)return;
      const {tool,backend,workflows}=result.info;
      info.textContent='请核对可信进程 '+backend.PID+' 和工具版本 '+tool.version+'，仅允许可信工作流。';
      comfyNote(rights,tool.directory+' · 清单 SHA-256 '+tool.descriptor);
      for(const w of workflows){
        const row=document.createElement('label'),label=document.createElement('span'),box=document.createElement('input'),toggle=document.createElement('span');
        row.className='switch-row';box.type='checkbox';box.value=w.id;
        label.textContent=w.label+' · '+(w.output_kind==='audio'?'音乐':w.output_kind==='video'?'视频':'图片');
        toggle.className='switch';toggle.setAttribute('aria-hidden','true');
        row.append(label,box,toggle);
        const details=document.createElement('details'),summary=document.createElement('summary');
        summary.textContent=w.id+' · 参数和指纹';details.append(summary);
        comfyNote(details,'ComfyUI '+w.comfyui_version+' · '+w.fingerprint);
        for(const p of w.parameters)comfyNote(details,[p.label+' ('+p.id+')',p.kind,p.required?'必填':'',p.enum?.join('、'),p.minimum!=null?'最小 '+p.minimum:'',p.maximum!=null?'最大 '+p.maximum:'',p.max_length?'最长 '+p.max_length:''].filter(Boolean).join(' · '));
        rights.append(row,details);
      }
      grant.hidden=false;
      grant.onclick=()=>{
        if(comfyRequest!==id)return;
        const selected=Array.from(rights.querySelectorAll('input:checked'),el=>el.value);
        if(!selected.length){info.textContent='请先选择允许的工作流。';return}
        const source=v.source==='station'?'工作站 AI':'独立 AI';
        if(window.confirm('允许 '+thread+' 的新私聊通过'+source+' 在本机端口 '+port+' 提交、查询和请求取消以下任务？\n'+selected.join('、'))){
          refreshComfy({...scope,action:'comfy-grant',selected,stamp:result.stamp});
        }
      };
    }catch(e){if(id===comfyRequest)info.textContent=e.message}
  });
  window.addEventListener('wechat-admin:logout',resetComfy);
  const projectLabels={list:'浏览目录',read:'读取文件',search:'搜索',mkdir:'创建目录',create:'新建文件',edit:'编辑文件',copy_file:'复制文件',move_file:'移动文件',rename_file:'文件改名',delete_file:'回收文件',restore_file:'恢复文件',copy_directory:'复制目录',move_directory:'移动目录',rename_directory:'目录改名',delete_directory:'回收目录',restore_directory:'恢复目录',recursive:'允许处理非空目录及其内容'};
  let projectSnapshot=null,projectRequest=0;
  function speechPermission(key,right){
    const panel=$('#project-'+key),source=$('#project-'+key+'-source'),toggle=$('#project-'+key+'-enable'),info=$('#project-'+key+'-info');
    let approval=null,request=0;
    function clear(){
      request++;
      approval=null;info.textContent='';
      toggle.checked=false;toggle.disabled=true;
    }
    function sync(){
      toggle.disabled=!approval||!$('#project-rights input[value="'+right+'"]')?.checked;
      if(toggle.disabled)toggle.checked=false;
    }
    source.addEventListener('input',clear);
    $('#project-'+key+'-check').addEventListener('click',async()=>{
      if(!projectSnapshot?.asr||panel.hidden)return;
      clear();
      const check=request;
      info.textContent='正在核对引擎、运行库和模型…';
      try{
        const v=await api('/api/desktop-project',{method:'POST',json:{action:'inspect-'+key,thread:$('#project-thread').value,pin:projectSnapshot.pin,resources:source.value.trim().replace(/^"|"$/g,'')}});
        if(check!==request)return;
        approval=v;
        info.textContent='工具 '+v.tool.version+' · '+v.tool.directory+' · 清单 SHA-256 '+v.tool.descriptor+' · 引擎 '+v.engine+' · 引擎与依赖 SHA-256 '+v.engine_sha256+' · 模型 '+v.model+' · 模型 SHA-256 '+v.model_sha256+(v.phonemizer?' · 发音器 '+v.phonemizer+' · SHA-256 '+v.phonemizer_sha256:'');
        sync();
      }catch(e){if(check===request)info.textContent=e.message}
    });
    return {clear,reset(){clear();panel.hidden=true;source.value='';},
      show(){panel.hidden=false;$('#project-rights input[value="'+right+'"]').addEventListener('change',sync);},
      approved(){return toggle.checked?approval:null;}};
  }
  const transcript=speechPermission('asr','read'),synthesis=speechPermission('tts','create');
  function addProjectOption(container,value,label){
    const row=document.createElement('label'),input=document.createElement('input');
    row.className='switch-row';input.type='checkbox';input.value=value;
    const title=document.createElement('span'),toggle=document.createElement('span');
    title.textContent=label;
    title.style.overflowWrap='anywhere';toggle.className='switch';toggle.setAttribute('aria-hidden','true');
    row.append(title,input,toggle);container.append(row);
  }
  const rvcPanel=$('#project-rvc'),rvcSource=$('#project-rvc-source'),rvcInfo=$('#project-rvc-info'),rvcOptions=$('#project-rvc-options');
  const rvcLabel=v=>(v.mode==='convert'?'换声 ':'分离 ')+v.id;
  let rvcRequest=0,rvcReview=null;
  function clearRVC(){
    rvcRequest++;rvcReview=null;rvcInfo.textContent='';rvcOptions.replaceChildren();
  }
  rvcSource.addEventListener('input',clearRVC);
  $('#project-rvc-check').addEventListener('click',async()=>{
    if(!projectSnapshot?.rvc||rvcPanel.hidden)return;
    clearRVC();
    if(!['read','create'].every(key=>$('#project-rights input[value="'+key+'"]')?.checked)){rvcInfo.textContent='请先允许读取和新建文件。';return}
    const request=rvcRequest;
    rvcInfo.textContent='正在核对换声与分离模型…';
    try{
      const json={action:'inspect-rvc',thread:$('#project-thread').value,pin:projectSnapshot.pin,resources:rvcSource.value.trim().replace(/^"|"$/g,'')};
      const data=await api('/api/desktop-project',{method:'POST',json});
      if(request!==rvcRequest)return;
      const {approval,choices}=data;
      rvcInfo.textContent=[approval.tool.version,approval.tool.directory,'清单 SHA-256 '+approval.tool.descriptor,data.project,data.separation,data.python,'Python SHA-256 '+approval.python_sha256,approval.source,'配置 SHA-256 '+approval.config_sha256].filter(Boolean).join(' · ');
      if(data.unavailable?.length)rvcInfo.textContent+=' · 未就绪 '+data.unavailable.join('、');
      choices.forEach((v,i)=>{
        const detail=v.mode==='convert'?' · 说话人 '+v.speaker_id+(v.has_index?' · 已有索引':' · 无索引'):'';
        addProjectOption(rvcOptions,String(i),'允许'+rvcLabel(v)+detail);
        const details=document.createElement('details'),summary=document.createElement('summary');
        summary.textContent='核对版本';details.style.overflowWrap='anywhere';
        details.append(summary,'资源版本 '+v.version+' · 程序入口 SHA-256 '+v.engine_sha256);
        rvcOptions.append(details);
      });
      rvcReview=data;
    }catch(e){if(request===rvcRequest)rvcInfo.textContent=e.message}
  });
  const voicePanel=$('#project-voice'),voiceSource=$('#project-voice-source'),voiceInfo=$('#project-voice-info'),voiceOptions=$('#project-voice-options');
  let voiceRequest=0,voiceApproval=null;
  function clearVoice(){
    voiceRequest++;voiceApproval=null;voiceInfo.textContent='';voiceOptions.replaceChildren();
  }
  voiceSource.addEventListener('input',clearVoice);
  $('#project-voice-check').addEventListener('click',async()=>{
    if(!projectSnapshot?.voice||voicePanel.hidden)return;
    clearVoice();
    if(!$('#project-rights input[value="create"]')?.checked){voiceInfo.textContent='请先允许新建文件。';return}
    const request=voiceRequest;
    voiceInfo.textContent='正在核对声线、权重和参考文件…';
    try{
      const json={action:'inspect-voice',thread:$('#project-thread').value,pin:projectSnapshot.pin,resources:voiceSource.value.trim().replace(/^"|"$/g,'')};
      const data=await api('/api/desktop-project',{method:'POST',json});
      if(request!==voiceRequest)return;
      const {approval,voices}=data;
      voiceInfo.textContent=[approval.tool.version,approval.tool.directory,'清单 SHA-256 '+approval.tool.descriptor,data.device,data.project,data.runner,data.python,'Python SHA-256 '+approval.python_sha256,approval.source,'登记 SHA-256 '+approval.config_sha256].join(' · ');
      for(const v of voices){
        addProjectOption(voiceOptions,v.voice_id,'允许 '+v.label+' · '+v.voice_id+' · '+v.text_language+' · 语速 '+v.speed_min+' 至 '+v.speed_max);
      }
      voiceApproval=approval;
    }catch(e){if(request===voiceRequest)voiceInfo.textContent=e.message}
  });
  const mediaLabels={image:'图片分析',audio:'音频听辨',transcribe:'服务端转写'};
  const mediaPanel=$('#project-media'),mediaSource=$('#project-media-source'),mediaInfo=$('#project-media-info'),mediaServices=$('#project-media-services');
  let mediaApproval=null,mediaRequest=0;
  function clearMedia(){
    mediaRequest++;mediaApproval=null;mediaInfo.textContent='';mediaServices.replaceChildren();
  }
  mediaSource.addEventListener('input',clearMedia);
  $('#project-media-check').addEventListener('click',async()=>{
    if(!projectSnapshot?.media||mediaPanel.hidden)return;
    clearMedia();
    if(!$('#project-rights input[value="read"]')?.checked){mediaInfo.textContent='请先允许读取文件。';return}
    const request=mediaRequest;
    mediaInfo.textContent='正在核对服务配置…';
    try{
      const json={action:'inspect-media',thread:$('#project-thread').value,pin:projectSnapshot.pin,resources:mediaSource.value.trim().replace(/^"|"$/g,'')};
      const {approval,services}=await api('/api/desktop-project',{method:'POST',json});
      if(request!==mediaRequest)return;
      const tool=approval.tool;
      mediaInfo.textContent=tool.version+' · '+tool.directory+' · 工具清单 SHA-256 '+tool.descriptor+' · Python 清单 SHA-256 '+tool.python_sha256+' · '+approval.source+' · 配置 SHA-256 '+approval.config_sha256;
      for(const {mode,origin,model} of services){
        addProjectOption(mediaServices,mode,'允许'+mediaLabels[mode]+' · '+origin+' · '+model);
      }
      mediaApproval=approval;
    }catch(e){if(request===mediaRequest)mediaInfo.textContent=e.message}
  });
  function resetProject(){
    clearRVC();rvcSource.value='';rvcPanel.hidden=true;
    clearVoice();voiceSource.value='';voicePanel.hidden=true;
    clearMedia();mediaSource.value='';mediaPanel.hidden=true;
    transcript.reset();synthesis.reset();
    projectRequest++;projectSnapshot=null;
    $('#project-info').textContent='';
    $('#project-document-output').hidden=true;
    $('#project-document-output-enable').checked=false;
    $('#project-audio').hidden=true;
    $('#project-audio-enable').checked=false;
    $('#project-audio-version').textContent=$('#project-audio-hashes').textContent='';
    $('#project-document').hidden=true;
    $('#project-document-enable').checked=false;
    $('#project-document-version').textContent=$('#project-document-hashes').textContent=$('#project-document-scope').textContent='';
    $('#project-fields').hidden=$('#project-revoke').hidden=$('#project-events').hidden=true;
    $('#project-events').replaceChildren();$('#project-thread').replaceChildren();$('#project-rights').replaceChildren();$('#project-path').value='';
  }
  async function projectAction(action){
    const previous=projectSnapshot,info=$('#project-info'),body={action};
    if(action==='grant'||action==='revoke'){
      if(!previous)return;
      body.previous=previous.previous;
      if(action==='grant'){
        body.pin=previous.pin;body.approval=previous.approval;
        body.thread=$('#project-thread').value;body.directory=$('#project-path').value.trim();
        body.operations=Array.from(document.querySelectorAll('#project-rights input:checked'),el=>el.value);
        if(!body.directory||!body.operations.length){info.textContent='请输入项目目录并选择权限。';return}
        const permissions=body.operations.map(op=>projectLabels[op]);
        if($('#project-document-output-enable').checked){
          if(!previous.document||!body.operations.includes('read')||!body.operations.includes('create')){info.textContent='请核对文档工坊并允许读取和新建文件。';return}
          body.document_output=previous.document;
          permissions.push('文档另存（在本机项目内创建新文件）');
        }
        const rvcChosen=Array.from(rvcOptions.querySelectorAll('input:checked'),el=>rvcReview?.choices[Number(el.value)]);
        if(rvcChosen.length){
          if(!rvcReview||!body.operations.includes('read')||!body.operations.includes('create')){info.textContent='请核对 RVC 资源并允许读取和新建文件。';return}
          body.rvc={...rvcReview.approval,selected:rvcChosen};
          permissions.push('RVC（'+rvcChosen.map(rvcLabel).join('、')+'，在项目内另存 WAV）');
        }
        const voices=Array.from(voiceOptions.querySelectorAll('input:checked'),el=>el.value);
        if(voices.length){
          if(!voiceApproval||!body.operations.includes('create')){info.textContent='请核对登记声线并允许新建文件。';return}
          body.voice={...voiceApproval,voice_ids:voices.join(',')};
          permissions.push('登记声线合成（'+voices.join('、')+'，仅在项目中新建 WAV）');
        }
        const modes=Array.from(mediaServices.querySelectorAll('input:checked'));
        if(modes.length){
          if(!mediaApproval||!body.operations.includes('read')){info.textContent='请核对媒体服务并允许读取文件。';return}
          body.media={...mediaApproval};
          for(const input of modes){
            body.media[input.value]=true;
            permissions.push(input.parentElement.textContent+'（提交指定素材和提示词，可能计费）');
          }
        }
        if(synthesis.approved()){body.tts=synthesis.approved();permissions.push('合成语音（仅在项目中新建 WAV）');}
        if(transcript.approved()){
          if(!body.operations.includes('read')){info.textContent='请核对转写资源并允许读取文件。';return}
          body.asr=transcript.approved();
          permissions.push('本机语音转写（转写文字交给当前 AI，可能回复给此联系人）');
        }
        if($('#project-audio-enable').checked){
          if(!previous.audio||!body.operations.includes('read')||!body.operations.includes('create')){info.textContent='请核对音频工坊并允许读取和新建文件。';return}
          body.audio=previous.audio;
          permissions.push('音频剪辑（在项目内另存为新 WAV）');
        }
        if($('#project-document-enable').checked){
          if(!previous.document||!body.operations.includes('read')){info.textContent='请先核对文档工坊并允许读取文件。';return}
          body.document=previous.document;
          permissions.push('文档查读（提取的内容会交给当前 AI，可能回复给此联系人）');
        }
        if(!window.confirm('允许 '+body.thread+' 在私聊中通过当前 AI 使用 '+body.directory+' 的以下权限？\n'+permissions.join('、')))return;
      }
    }
    const id=++projectRequest;
    info.textContent='正在核对…';
    try{
      const v=await api('/api/desktop-project',{method:'POST',json:body});
      if(id!==projectRequest)return;
      if(action==='grant'||action==='revoke'){
        notice(action==='grant'?'授权已保存。启动 Agent 后仅处理新消息。':'已撤销授权，原文件和操作记录已保留。');
        await projectAction('status');return;
      }
      if(action==='records'){
        const list=$('#project-events');list.replaceChildren();list.hidden=false;
        const names={write:'新建文件',delete:'回收',restore:'恢复',copy:'复制',move:'移动',rename:'改名',...projectLabels};
        const closedStages=new Set(v.filter(r=>r.stage&&['completed','cancelled'].includes(r.state)).map(r=>r.stage));
        for(const row of v.slice().reverse()){
          const li=document.createElement('li'),op=row.operation.replace(/^server_/,'');
          li.textContent=[new Date(row.time).toLocaleString(),row.thread,row.probe?'核对进度（复制续传请用原编号）':row.directory?projectLabels[op+'_directory']:names[op]||op,row.source,row.path,row.directory?'清单 '+row.directory.entries+' 项':'',row.progress?row.progress.processed+' / '+row.progress.total+(row.progress.unit==='entries'?' 项':' 字节'):'',row.task,({pending:'待核对',completed:'已完成',partial:'部分完成',cancelled:'已取消'})[row.state]||'未完成',row.error].filter(Boolean).join(' · ');
          if(row.cleared)li.append(' · 暂存已清理');
          else if(row.stage===row.task&&!closedStages.has(row.stage)&&row.grant&&row.grant!==projectSnapshot?.previous&&!row.probe&&['partial','pending'].includes(row.state)){
            const review=document.createElement('button');
            review.type='button';review.className='secondary';review.textContent='核对撤权暂存';
            review.addEventListener('click',async()=>{
              review.disabled=true;
              const inspect=confirmation=>api('/api/desktop-project',{method:'POST',json:{action:'review-staging',staged_task:row.task,confirmation}});
              try{
                const preview=await inspect('');
                if(!review.isConnected||!preview.confirmation||!window.confirm('清理 '+row.path+' 的 '+preview.bytes+' 字节私有暂存？原项目文件保持不变。'))return;
                const result=await inspect(preview.confirmation);
                if(result.removed)review.textContent='暂存已清理';
              }catch(e){notice(e.message);}
              finally{review.disabled=review.textContent==='暂存已清理';}
            });
            li.append(review);
          }
          list.append(li);
        }
        info.textContent=v.length?'待核对的操作请先检查文件，避免重复提交。':'暂无文件变更记录。';return;
      }
      resetProject();projectSnapshot=v;
      const source=v.source==='station'?'工作站 AI':'独立 AI';
      $('#project-revoke').hidden=!v.previous;
      if(v.previous){
        info.textContent=[v.active?'项目文件已授权':'原项目授权已失效',v.warning,v.thread,v.directory,'项目工具 '+v.approved_version,(v.operations||[]).map(op=>projectLabels[op]).join('、'),v.rvc_selected?(v.rvc_ready?'RVC · '+v.rvc_selected.map(rvcLabel).join('、')+'，调用时复核模型':'RVC 已变化，请撤销后重新核对'):'',v.voice_ids?(v.voice_ready?'登记声线 · '+v.voice_ids.split(',').join('、'):'声线授权已变化，请撤销后重新核对'):'',v.media_approved?(v.media_ready?'媒体服务 · '+Object.keys(mediaLabels).filter(k=>v.media_approved[k]).map(k=>mediaLabels[k]).join('、'):'媒体服务已变化，请撤销后重新授权'):'',v.tts_enabled?(v.tts_ready?'已授权合成语音，调用时复核资源':'合成工具已变化，请重新核对'):'',v.asr_enabled?(v.asr_ready?'已授权本机语音转写，调用时复核资源':'转写工具已变化，请重新核对'):'',v.document_output_enabled?(v.document_output_ready?'文档另存已授权':'文档另存需重新授权'):'',v.audio_enabled?(v.audio_ready?'音频剪辑已授权':'音频工坊已变化或不可用，请撤销后重新授权'):'',v.document_enabled?(v.document_ready?'文档查读已授权':'文档工坊已变化或不可用，请撤销后重新授权'):'',source,v.active?'':'请撤销后重新核对'].filter(Boolean).join(' · ');
        return;
      }
      if(v.warning||v.running){info.textContent=v.warning||'请先暂停 Agent，再检查权限。';return}
      info.textContent=source+' · '+v.approval.program+' · '+v.approval.version+' · SHA-256 '+v.approval.sha256;
      for(const owner of v.owners)$('#project-thread').add(new Option(owner,owner));
      for(const [op,label] of Object.entries(projectLabels)){
        const readOnly=['list','read','search'].includes(op);
        if(!v.write&&!readOnly)continue;
        const row=document.createElement('label'),input=document.createElement('input');
        row.className='switch-row';input.type='checkbox';input.value=op;input.checked=readOnly;
        const title=document.createElement('span'),toggle=document.createElement('span');
        title.textContent=label;toggle.className='switch';toggle.setAttribute('aria-hidden','true');
        row.append(title,input,toggle);$('#project-rights').append(row);
      }
      if(v.rvc&&v.write){
        rvcPanel.hidden=false;
        for(const key of ['read','create'])$('#project-rights input[value="'+key+'"]').addEventListener('change',clearRVC);
      }
      if(v.voice&&v.write){
        voicePanel.hidden=false;
        $('#project-rights input[value="create"]').addEventListener('change',clearVoice);
      }
      if(v.media){
        mediaPanel.hidden=false;
        $('#project-rights input[value="read"]').addEventListener('change',clearMedia);
      }
      if(v.asr){
        transcript.show();
        if(v.write)synthesis.show();
      }
      if(v.audio&&v.write){
        const audio=v.audio,read=$('#project-rights input[value="read"]'),create=$('#project-rights input[value="create"]'),toggle=$('#project-audio-enable');
        $('#project-audio-version').textContent=audio.version+' · '+audio.directory;
        $('#project-audio-hashes').textContent='工具清单 SHA-256 · '+audio.descriptor+' · Python 清单 SHA-256 · '+audio.python_sha256;
        const sync=()=>{toggle.disabled=!read.checked||!create.checked;if(toggle.disabled)toggle.checked=false;};
        read.addEventListener('change',sync);
        create.addEventListener('change',sync);
        sync();
        $('#project-audio').hidden=false;
      }
      if(v.document){
        const doc=v.document,read=$('#project-rights input[value="read"]'),toggle=$('#project-document-enable');
        const kinds=['DOCX','XLSX',...(doc.pdf?['PDF']:[]),...(doc.ocr?['图片与扫描件 OCR']:[])];
        $('#project-document-scope').textContent='需允许读取文件。支持 '+kinds.join('、')+'。仅处理授权项目中的文件副本，提取的文字将交给当前模型，可能回复给此联系人。';
        $('#project-document-version').textContent=doc.version+' · '+doc.directory;
        $('#project-document-hashes').textContent='工具清单 SHA-256 · '+doc.descriptor+' · Python 清单 SHA-256 · '+doc.python_sha256;
        const sync=()=>{toggle.disabled=!read.checked;if(!read.checked)toggle.checked=false;};
        read.addEventListener('change',sync);
        sync();
        $('#project-document').hidden=false;
        if(v.write){
          const create=$('#project-rights input[value="create"]'),output=$('#project-document-output-enable');
          const refresh=()=>{output.disabled=!read.checked||!create.checked;if(output.disabled)output.checked=false;};
          read.addEventListener('change',refresh);
          create.addEventListener('change',refresh);
          refresh();
          $('#project-document-output-scope').textContent='需允许读取和新建文件。可从文本生成 Word、另存标题字号修改版'+(doc.pdf?'、导出 PDF 和提取文字':'')+(doc.ocr?'、另存识别文字':'')+'。文件只保存在本机项目。';
          $('#project-document-output').hidden=false;
        }
      }
      $('#project-fields').hidden=false;
    }catch(e){if(id===projectRequest)info.textContent=e.message}
  }
  for(const [key,action] of Object.entries({check:'status',grant:'grant',revoke:'revoke',history:'records'})){
    $('#project-'+key).addEventListener('click',()=>projectAction(action));
  }
  for(const field of ['project-thread','project-path']){
    $('#'+field).addEventListener('input',()=>{clearRVC();clearVoice();clearMedia();transcript.clear();synthesis.clear();$('#project-document-output-enable').checked=false;$('#project-document-enable').checked=false;$('#project-audio-enable').checked=false;});
  }
  window.addEventListener('wechat-admin:logout',resetProject);
  let sourceCheck=0;
  $('#desktop-ai-probe').addEventListener('click',async()=>{
    const check=++sourceCheck,result=$('#desktop-ai-result');
    if($('#desktop-ai-source').value!=='station')return;
    result.textContent='正在检查授权…';
    try{
      const state=await api('/api/desktop-ai/probe',{method:'POST',json:{inherit:$('#desktop-ai-inherit').checked}});
      if(check===sourceCheck)result.textContent=state.model+(state.current?' 已连接':' 可连接，请保存并应用');
    }catch(error){if(check===sourceCheck)result.textContent=error.message}
  });
  function showDesktopSource(c){
    ++sourceCheck;
    resetPublic();
    resetComfy();
    resetExternal();
    resetProject();
    $('#desktop-ai-result').textContent='';
    const settings=$('#desktop-ai-settings'),source=$('#desktop-ai-source'),inherit=$('#desktop-ai-inherit');
    settings.hidden=!c.desktop_ai;
    const linked=!!c.desktop_ai&&source.value==='station';
    $('#independent-provider').hidden=linked;
    $('#config-form .advanced-card').hidden=linked;
    $('#desktop-ai-role').hidden=!linked;
    $('#station-originals-setting').hidden=!linked;
    inherit.disabled=!linked;
    if(!linked)inherit.checked=false;
    if(!c.desktop_ai)return;
    const saved=c.desktop_ai;
    const changed=saved.source!==source.value||saved.inherit!==inherit.checked;
    $('#desktop-ai-note').textContent=(linked
      ? (saved.source==='station'?'已保存工作站模型 '+saved.model+'。':'请在工作站设置中允许微信连接，再保存。')+'角色引擎使用独立记录。开启会话读取和主人跨会话权限后，可信用户可在高权限会话查询本来源已保存的授权消息及附件识别结果。查询内容会发送给工作站模型，群内查询只回本人私聊。断连后不会改用独立模型。'
      : '仅使用当前账号的模型和密钥，无法继承工作站人格。')+
      (changed?'切换后会暂停 Agent，请核对回复范围再启动。':'');
  }
  for(const id of ['#desktop-ai-source','#desktop-ai-inherit']){
    $(id).addEventListener('change',()=>showDesktopSource(state.config||{}));
  }
  function configToForm(c){
    $('#desktop-ai-source').value=c.desktop_ai?.source||'independent';
    $('#desktop-ai-inherit').checked=!!c.desktop_ai?.inherit;
    $('#desktop-ai-character').checked=!!c.companion?.enabled;
    showDesktopSource(c);
    $('#provider-select').value=c.provider||'deepseek';$('#base-url').value=c.base_url||'';setModelValue(c.model||'deepseek-flash');$('#default-prefix').value=c.prefix||'';$('#max-tokens').value=c.max_tokens??4096;$('#thinking-enabled').checked=!!c.thinking_enabled;$('#reasoning-effort').value=c.reasoning_effort||'low';$('#task-reasoning').value=c.companion?.task_reasoning||'auto';$('#direct-image-input').checked=!!c.behavior?.direct_image_input;$('#reasoning-effort').disabled=!$('#thinking-enabled').checked;$('#filehelper-enabled').checked=!!c.filehelper_enabled;$('#private-enabled').checked=!!c.private_enabled;$('#private-all-friends').checked=!!c.private_all_friends;$('#direct-ids').value=(c.direct_ids||[]).join('\n');$('#api-key').value='';$('#api-key').placeholder=c.key_configured?'已配置（留空则保持）':'未配置';$('#key-hint').textContent=c.key_configured?'已配置密钥；留空保存不会覆盖。':'尚未配置密钥。'; companionToForm(c.companion);renderRules();window.dispatchEvent(new CustomEvent('wechat-admin:config-changed')); }
  function formToConfig(){ const c=state.config||{};return {...c,desktop_ai:c.desktop_ai?{source:$('#desktop-ai-source').value,inherit:$('#desktop-ai-inherit').checked,revision:c.desktop_ai.revision}:undefined,provider:$('#provider-select').value,base_url:$('#base-url').value.trim(),model:$('#model').value.trim(),prefix:$('#default-prefix').value, max_tokens:Number($('#max-tokens').value),thinking_enabled:$('#thinking-enabled').checked,reasoning_effort:$('#reasoning-effort').value,filehelper_enabled:$('#filehelper-enabled').checked,private_enabled:$('#private-enabled').checked,private_all_friends:$('#private-all-friends').checked,direct_ids:$('#direct-ids').value.split(/\r?\n/).map(s=>s.trim()).filter(Boolean),group_rules:(c.group_rules||[]),behavior:{...behaviorDefaults,...c.behavior,direct_image_input:$('#direct-image-input').checked},companion:{...companionFromForm(),task_reasoning:$('#task-reasoning').value,grounding:{...(c.companion?.grounding||{}),enabled:false}}}; }
  function renderRules(){
    const box=$('#group-rules');
    box.replaceChildren();
    const rules=(state.config&&state.config.group_rules)||[];
    if(!rules.length){
      const p=document.createElement('p');
      p.className='empty';
      p.textContent='尚未添加群聊规则。';
      box.append(p);
      return;
    }
    rules.forEach((rule,index)=>{
      const row=document.createElement('div');
      row.className='rule-row';
      row.dataset.threadId=rule.id;
      const name=document.createElement('span');
      name.className='rule-name';
      name.textContent=rule.name||rule.id;
      name.title=rule.id;
      const meta=document.createElement('div');
      meta.className='rule-meta';
      const mode=document.createElement('select');
      mode.className='mini-select';
      mode.setAttribute('aria-label',(rule.name||rule.id)+' 回复模式');
      [['mention','仅@回复'],['all','回复全部'],['social','自主接话']].forEach(([v,l])=>{
        const o=document.createElement('option');
        o.value=v;
        o.textContent=l;
        o.selected=rule.mode===v;
        mode.append(o);
      });
      const mentionContextLabel=document.createElement('label');
      mentionContextLabel.className='mention-context-setting';
      mentionContextLabel.textContent='提及上下文：前后各 N 条';
      const mentionContext=document.createElement('input');
      mentionContext.className='mini-input';
      mentionContext.type='number';
      mentionContext.min='0';
      mentionContext.max='200';
      mentionContext.step='1';
      mentionContext.required=true;
      mentionContext.value=String(rule.mention_context_each_side??5);
      mentionContext.setAttribute('aria-label',(rule.name||rule.id)+' 提及上下文前后各 N 条');
      mentionContext.addEventListener('input',()=>{
        if(!mentionContext.checkValidity())return;
        state.config.group_rules[index].mention_context_each_side=mentionContext.valueAsNumber;
        markDirty();
      });
      mentionContextLabel.append(mentionContext);
      const syncMentionContext=()=>{
        const visible=mode.value==='mention';
        mentionContextLabel.hidden=!visible;
        mentionContext.disabled=!visible;
      };
      syncMentionContext();
      mode.addEventListener('change',()=>{
        state.config.group_rules[index].mode=mode.value;
        syncMentionContext();
        markDirty();
      });
      const prefix=document.createElement('input');
      prefix.className='mini-input';
      prefix.setAttribute('aria-label',(rule.name||rule.id)+' 触发前缀');
      prefix.maxLength=64;
      prefix.placeholder='触发前缀';
      prefix.value=rule.prefix||'';
      prefix.addEventListener('input',()=>{state.config.group_rules[index].prefix=prefix.value;markDirty()});
      const persona=document.createElement('input');
      persona.className='mini-input';
      persona.setAttribute('aria-label',(rule.name||rule.id)+' 补充人设');
      persona.maxLength=4000;
      persona.placeholder='群内补充人设（可选）';
      persona.value=rule.persona||'';
      persona.addEventListener('input',()=>{state.config.group_rules[index].persona=persona.value;markDirty()});
      const remove=document.createElement('button');
      remove.className='danger-text';
      remove.type='button';
      remove.textContent='移除';
      remove.addEventListener('click',()=>{
        state.config.group_rules.splice(index,1);
        markDirty();
        renderRules();
        window.WechatProactive?.render();
      });
      const force=document.createElement('label');
      force.className='mention-force';
      const check=document.createElement('input');
      check.type='checkbox';
      check.checked=!!rule.force_reply_when_mentioned;
      check.addEventListener('change',()=>{state.config.group_rules[index].force_reply_when_mentioned=check.checked;markDirty()});
      const forceText=document.createElement('span');
      forceText.textContent='被 @ 后必须回复';
      force.append(check,forceText);
      meta.append(mode,mentionContextLabel,prefix,persona,force,remove);
      row.append(name,meta);
      box.append(row);
    });
  }
  const deviceNotice='若手机微信提示限制子设备登录或疑似非正常使用技术，请按手机提示处理，解除限制后再扫码。请勿反复尝试。';
  const authNotice='微信要求重新认证，消息收发和定时投递可能中断。'+deviceNotice;
  const connectionText={auth_required:'需要重新认证',unavailable:'服务不可用',disconnected:'未连接',reconnecting:'正在重连',online:'已在线'};
  const eventText={bot_started_history_skipped:'机器人已启动，已跳过历史消息',bot_resumed_saved_cursor:'机器人已恢复保存的处理进度',eligible_message_received:'收到符合规则的消息',reply_server_accepted:'回复已被微信服务端接受',message_skipped_cooldown:'消息因冷却时间跳过',model_call_failed_not_retried:'模型调用失败，未自动重试',reply_outcome_unknown_not_retried:'回复结果未知，未自动重试',reply_outcome_unknown_queued_for_reconciliation:'回复结果未知，已进入持久回执核对',reply_failed_not_retried:'回复失败，未自动重试',waiting_for_native_login:'正在等待微信登录',memory_saved:'已保存本地角色记忆',character_silent:'角色选择安静',character_permission_denied:'角色权限不足，未行动',character_budget_limited:'角色预算已用尽',proactive_claimed:'已领取主动发言机会',proactive_silent:'主动发言选择安静',proactive_reply_accepted:'主动回复已被微信服务端接受'};
  Object.assign(eventText,{bot_queue_recovered:'已从同账号的校验副本恢复收件与投递队列',delivery_memory_conflict:'已发送回复与旧记忆编号冲突，原记录保留',bot_event_read_failed:'微信事件读取失败，请检查连接后启动',bot_state_already_owned:'另一个 Agent 正在使用这些数据',bot_saved_state_unavailable:'处理进度暂不可用，原始数据保留',bot_state_processing_failed:'恢复处理失败，原始数据保留',bot_stopped_check_connection_or_checkpoint:'Agent 已停止，请查看执行记录'});
  function humanEvent(raw,detailed=false){const value=text(raw);const label=eventText[value]||(value?'已记录运行事件':'—');return detailed&&value?label+'（'+value+'）':label}
  let protectionBusy=false, lastMissed='';
  async function protectionAction(action,question,extra={}) {
    if(protectionBusy||!state.status?.account||!confirm(question))return;
    const account=state.status.account;
    protectionBusy=true;
    try {
      const result=await api('/api/wechat/protection',{method:'POST',json:{action,account,confirm:true,...extra}});
      if(account!==state.status?.account)return;
      if(action==='draft') { $('#draft-output').value=result.draft;notice('请核对草稿，尚未发送。');return; }
      await refreshStatus();
      if(result.issue)notice(result.issue,true);
      else notice(action==='release'?'已解除保护，Agent 保持停止。请手动核对连接。':action==='review'?'已标记核对，未发送。':'已暂停连接与收发。');
    }catch(e){notice(e.message,true)}finally{protectionBusy=false}
  }
  function renderProtection(s) {
    const p=s.protection||{}, active=!!p.active, missed=Object.values(p.missed||{});
    const reason={retry_limit:'连接连续失败，已达到 3 次自动重试上限。请检查网络后手动恢复。',auth_required:'微信要求重新认证，请在手机检查子设备登录限制。',event_read_failed:'事件读取失败，无法确认收发状态。',owner:'主人已暂停此账号。',native_paused:'原生自动连接已关闭。',record_error:'账号保护记录异常。'}[p.reason]||'';
    const message=active?reason+' 已拦截自动收发和任务执行。'+(p.issue||(!p.reason?'正在确认断开状态。':'已保留账号资料和定时任务。')):'自动连接会在启动或断线后尝试恢复登录。连接失败最多退避重试 3 次，要求认证时立即暂停。暂停后保留资料和定时任务。';
    const retry=s.native?.reconnect;
    $('#protection-detail').textContent=!active&&retry?.after*1000>Date.now()
      ? '网络中断，等待第 '+retry.retry+'/3 次重试，预计 '+new Date(retry.after*1000).toLocaleTimeString('zh-CN')+'。'
      :message;
    const sync=s.native?.sync_review;
    if(sync && Number.isInteger(sync.queue) && Number.isInteger(sync.retained)){
      const g=sync.progress;
      if(g){
        const pos=s.bot?.event_cursor ? Number(s.bot.event_cursor) : -1;
        const agent=pos<0?'等待确认':pos>g.latest?'进度超前，需核对':pos===g.latest?'已读到最新事件':pos<g.floor?'事件断档超出覆盖范围，需核对':'还有 '+(g.latest-pos)+' 个事件待读';
        $('#protection-detail').textContent+=` 已接收至第 ${g.received} 批，聊天连续核实至第 ${g.chat} 批。恢复副本${g.recovery?'已建立':'待核实'}${g.repaired?'（曾恢复）':''}。Agent ${agent}，收件箱 ${s.bot?.inbox??'—'} 条，正在核对回执 ${s.bot?.checking_receipts??'—'} 条，等待证据的文字发送 ${s.bot?.held_text??'—'} 条，待复核媒体 ${s.bot?.held_media??'—'} 项。`;
        if([g.requests,g.requestVersions].every(Number.isInteger)&&g.requests>0) $('#protection-detail').textContent+=` 功能通知已索引 ${g.requests} 条，按编号和版本合并为 ${g.requestVersions} 项。索引不代表服务端回执。`;
        if([g.gameStored,g.gameLive,g.gameRemoved].every(Number.isInteger)&&g.gameStored>0) $('#protection-detail').textContent+=` 本机游戏通知已收录 ${g.gameStored} 条，当前有效 ${g.gameLive} 条，已撤销 ${g.gameRemoved} 条。`;
        if(s.bot?.queue_bytes>0) $('#protection-detail').textContent+=' 收件与投递队列 '+(s.bot.queue_bytes/1048576).toFixed(1)+' / '+(s.bot.queue_limit/1048576)+' MiB。'+(s.bot.queue_bytes>=s.bot.queue_limit*0.8?'队列空间不足，请先备份并检查积压任务。':'');
      }
      const blocked=Number.isInteger(sync.blocked)?`另有 ${sync.blocked} 批受阻。`:'';
      const recent=Number.isInteger(g?.retainedDay)?`其中近 24 小时接收 ${g.retainedDay} 批。`:'';
      const cursor=sync.cursorPending===true?(Number.isInteger(g?.firstUnverified)
        ?`原生资料库的完整同步进度尚未写回，最早未核实的是第 ${g.firstUnverified} 批。聊天接收使用独立进度。`
        :'原生资料库的完整同步进度尚未写回。'):'';
      $('#protection-detail').textContent+=` 普通待写入 ${sync.queue} 批。${blocked}已单独保留 ${sync.retained} 批待核实控制记录。${recent}保留项不参与普通消息重试。${cursor}`;
    }
    if(sync) $('#protection-detail').textContent+=` 历史同步按批次统计（含保留项），完整 ${sync.complete}，部分处理 ${sync.partial}，待适配 ${sync.deferred}，需核对 ${sync.review}，待写入或扫描 ${sync.pending}。已核实重复图片 ${sync.duplicates} 条。未完成指令含会话 ${sync.session}、系统 ${sync.system}、资料 ${sync.profile}、联系人 ${sync.contacts}。历史指令已解析并回读 ${sync.models||0} 条，核实本地处理 ${sync.verified||0} 条（含原会话不存在、未改未读数 ${sync.noChange||0} 条），资料冲突或不可用 ${sync.exceptions||0} 条，解析待核对 ${sync.unparsed||0} 条。原始记录已保留。`;
    const reasons=$('#sync-reasons');
    if(reasons) reasons.hidden=true;
    if(reasons && sync?.reasons){
      const labels={
        remoteReceipt:'功能通知缺少服务端回执',gameSettings:'游戏设置或撤销目标待核实',gamePastWindow:'游戏通知已过时限，处理结果未知',gameActive:'游戏通知待核对',
        personCard:'个人名片字段待核对',accountFields:'账号字段待核对',avatarCache:'头像缓存待核对',coverAndAvatar:'封面与头像待核对',
        configRevision:'配置版本未核实',socialRevision:'社交资料版本未核实',momentsStore:'朋友圈已读未核实',
        deviceHandoff:'设备接续未执行',deviceNetwork:'设备网络未应用',deviceDownload:'下载未重放',noDevicePayload:'设备指令无内容',
        inactiveSession:'会话不可用',noMessageId:'缺少消息编号',securityTarget:'安全通知待匹配',patTarget:'拍一拍待匹配',
        templateTarget:'模板通知待匹配',cloudPayload:'云通知待核实',detailUnavailable:'群详情不可用',rosterOverlap:'群成员名单重叠',
        remarkMismatch:'备注与本机不一致',remarkMissing:'备注字段缺失'
      };
      const counts=Object.entries(labels).filter(([k])=>sync.reasons[k]>0)
        .sort(([a],[b])=>sync.reasons[b]-sync.reasons[a]).map(([k,label])=>label+' '+sync.reasons[k]+' 条');
      reasons.querySelector('p').textContent=counts.join('、');
      reasons.hidden=!counts.length;
    }
    $('#protect-account').disabled=!s.account||active&&!p.issue;
    $('#protect-account').textContent=active?(p.issue?'重试暂停':'已暂停'):'暂停连接和收发';
    $('#release-account').hidden=!active||!!p.issue||!p.reason;
    $('#bot-toggle').disabled=active;
    $('#start-login').disabled=active;
    if(active){
      clearInterval(state.loginTimer);state.loginOp=null;$('#qr-box').hidden=true;
      $('#status-label').textContent='微信账号保护中';$('#status-dot').className='status-dot bad';
      $('#native-state').textContent='保护中';$('#native-detail').textContent=reason||'正在暂停';
      $('#bot-detail').textContent='定时任务已暂停，恢复后不自动补发';
      $('#wechat-login-state').textContent='请先在手机微信检查安全提示，确认已解除限制后再操作。';
    }
    if(active||missed.length){
      const banner=$('#wechat-connection-warning');
      banner.hidden=false;
      banner.textContent=(active?message:'')+(missed.length?' 有 '+missed.length+' 项错过的提醒待核对。':'')+' 请在微信账号页查看账号保护。';
    }
    $('#protection-draft').hidden=!active&&!missed.length;
    $('#draft-generate').hidden=!active&&!missed.length;
    const key=JSON.stringify(missed);
    if(key===lastMissed)return;
    lastMissed=key;
    const list=$('#protection-missed');list.replaceChildren();
    for(const item of missed){
      const row=document.createElement('p'), prepare=document.createElement('button'), review=document.createElement('button');
      row.textContent='错过提醒 · '+item.title+' · '+new Date(item.due).toLocaleString()+(item.due!==item.last?' 至 '+new Date(item.last).toLocaleString():'')+' ';
      prepare.textContent='准备草稿';review.textContent='标记已核对';
      for(const b of [prepare,review]){b.type='button';b.className='secondary';row.append(b)}
      prepare.onclick=()=>{$('#protection-draft').open=true;$('#draft-prompt').value=item.text;$('#draft-prompt').focus()};
      review.onclick=()=>protectionAction('review','移除此项待核对提示？不会补发或删除原任务。',{task:item.task,last:item.last});
      list.append(row);
    }
  }
  $('#protect-account').onclick=()=>protectionAction('pause','暂停当前账号自动重连、收发和任务执行？账号资料和任务会保留。');
  $('#release-account').onclick=()=>protectionAction('release','请确认手机微信已解除限制、账号安全，并已核对历史回执。恢复自动连接设置？Agent 仍需手动启动，错过的提醒不会自动补发。');
  $('#draft-generate').onclick=()=>protectionAction('draft','将拟稿要求交给已配置的模型，可能收费。生成后替换草稿，不会发送到微信。',{prompt:$('#draft-prompt').value});
  $('#draft-copy').onclick=async()=>{const field=$('#draft-output');if(!field.value.trim())return notice('请先填写草稿。',true);try{await navigator.clipboard.writeText(field.value);notice('已复制，请到官方微信核对后发送。')}catch{field.select();notice('请按 Ctrl+C 手动复制。')}};
  async function refreshStatus(){try{state.status=await api('/api/status');applyDeviceControlMode();const s=state.status;window.WechatAccounts?.update(s);const connection=text(s.native?.connection||s.native?.incoming_transport||'');
   const authRequired=connection==='auth_required'||s.native?.push_auth_required===true;
   const polling=!authRequired&&connection==='online'&&s.native?.incoming_transport==='heartbeat_polling';
   const online=!!s.native?.authenticated&&connection==='online'&&!authRequired;
   const agentFailed=s.bot?.state==='error'&&s.bot?.last_event==='bot_event_read_failed';
   const issue=authRequired?authNotice:polling?'微信推送未连接，当前使用轮询。若长时间收不到消息，请检查手机微信的登录提示。':'';
   const savedStateIssue=s.bot?.state==='error'&&s.bot?.last_event==='bot_saved_state_unavailable'?'Agent 已停止，收件队列或进度无法核实。请保留现有文件，检查磁盘空间和同账号备份，切勿清空队列。':'';
   const alertText=[issue,savedStateIssue,agentFailed?'微信事件读取失败，Agent 已停止，定时任务也已暂停。请先确认微信连接，再启动 Agent，并核对错过的提醒。':''].filter(Boolean).join(' ');
   const warning=$('#wechat-connection-warning');
   if(warning){warning.hidden=!alertText;if(warning.textContent!==alertText)warning.textContent=alertText}
   if(!state.loginOp)$('#start-login').textContent=online||connection==='reconnecting'?'重新扫码登录':'扫码登录此账号';if(!state.loginOp||state.loginOp.state==='succeeded')$('#wechat-login-state').textContent=issue|| (online?'当前账号已登录。':connection==='reconnecting'?'正在恢复已保存的微信连接。':'此账号尚未登录。');
   $('#native-state').textContent=authRequired?'需重新认证':polling?'轮询中':online?'已登录':connection==='reconnecting'?'正在重连':'未登录';
   $('#native-detail').textContent=authRequired?'请检查手机微信的子设备登录提示':polling?'推送未连接':connectionText[connection]?connectionText[connection]:connection||'—'; const labels={paused:'已暂停',running:'运行中',disabled:'已停止',waiting_login:'等待登录',station_reconnect:'工作站待重连',account_busy:'另一工作台运行中',identity_unverified:'身份待核对',error:'异常',stopping:'正在停止',draining:'更新前收尾',drained:'等待更新完成'};const bot=text(s.bot?.state||'disabled');$('#bot-state').textContent=labels[bot]||bot;const executionHint={station_reconnect:'请在工作站授权，再保存模型来源并启动',account_busy:'请先停止另一端的 Agent，再在此启动',identity_unverified:'请检查微信登录账号和原生服务版本'}[bot];$('#bot-detail').textContent=executionHint||(authRequired&&bot==='running'?'Agent 已启动，微信收发待恢复':'')||(['draining','drained'].includes(bot)?'正在等待更新；新的消息暂存，更新方失联30秒后自动恢复。':humanEvent(s.bot?.last_event));$('#key-state').textContent=state.config?.desktop_ai?.source==='station'?'工作站':s.key_configured?'已配置':'未配置';$('#account-state').textContent=text(s.account_name||window.WechatAccounts?.name()||'当前微信账号');$('#account-state').title=s.account||'';$('#version-state').textContent=text(s.version||'—');const statusLabel=authRequired?'微信需重新认证':agentFailed?'Agent 已停止':polling?'微信轮询中':executionHint?labels[bot]:online?'微信已登录':'微信未登录';if($('#status-label').textContent!==statusLabel)$('#status-label').textContent=statusLabel;$('#status-dot').className='status-dot '+(authRequired||agentFailed?'bad':polling||executionHint?'warn':online?'good':bot==='error'?'bad':'warn');const active=['running','waiting_login','stopping','draining','drained'].includes(bot);const toggle=$('#bot-toggle');toggle.textContent=active?'暂停 Agent':'启动 Agent';toggle.className=active?'pause-control':'primary';toggle.setAttribute('aria-label',active?'暂停 Agent 自动回复':'启动 Agent 自动回复');renderProtection(s);}catch(err){$('#status-label').textContent='状态读取失败';$('#status-dot').className='status-dot bad';}}
  async function refreshStartupDiagnostics(){try{const d=await api('/api/startup/diagnostics');const detail=$('#native-detail');if(state.status?.native?.connection==='auth_required'||!detail||!d?.last_failure||d.failure_historical||d.latest_status==='ok')return;const failure=d.last_failure;const age=d.log_is_historical?'（历史日志）':'';detail.textContent=(detail.textContent||'—')+' · '+(failure.code||'启动失败')+age;detail.title=[failure.message||'',failure.log_file||d.log_directory||''].filter(Boolean).join('\n')}catch(error){}}
  async function refreshConfig(){try{const c=await api('/api/config');state.config=c;markSaved();configToForm(c)}catch(err){notice(err.message,true)}}
  async function saveConfig(){if(state.saving)return;state.saving=true;const buttons=['#save-conversation','#save-behavior','#save-config','#save-rules','#save-permissions','#save-floating'].map($).filter(Boolean);buttons.forEach(b=>setLoading(b,true));try{validateFields();const value=formToConfig();value.api_key=value.desktop_ai?.source==='station'?'':$('#api-key').value;value.clear_key=false;state.config=await api('/api/config',{method:'POST',json:value});markSaved();configToForm(state.config);if(value.desktop_ai&&value.desktop_ai.revision!==state.config.desktop_ai.revision){renderScopes([]);await refreshCompanionState()}notice(value.desktop_ai&&value.desktop_ai.revision!==state.config.desktop_ai.revision?'来源已保存。请核对回复范围，再启动 Agent。':'配置已保存并应用。');refreshStatus();return true}catch(err){notice(err.message,true);return false}finally{buttons.forEach(b=>setLoading(b,false));state.saving=false}}
  async function clearKey(){if(!confirm('确定清除已保存的 API Key 并停止自动回复？'))return;const b=$('#clear-key');setLoading(b,true);try{const value=formToConfig();value.api_key='';value.clear_key=true;value.enabled=false;state.config=await api('/api/config',{method:'POST',json:value});markSaved();configToForm(state.config);await refreshStatus();notice('已清除 API Key，并停止自动回复。')}catch(err){notice(err.message,true)}finally{setLoading(b,false)}}
  async function modelTest(){const b=$('#model-test');setLoading(b,true,'正在测试…');$('#model-test-result').textContent='';try{const r=await api('/api/model/test',{method:'POST',json:{}});$('#model-test-result').textContent=r.ok?'连接成功。':'连接未通过。';}catch(err){$('#model-test-result').textContent=err.message}finally{setLoading(b,false)}}
  async function changeBot(){const b=$('#bot-toggle');setLoading(b,true);try{const active=['running','waiting_login','stopping','draining','drained'].includes(state.status?.bot?.state);const target=active?'stop':'start';const r=await api('/api/bot/'+target,{method:'POST',json:{}});state.status=r;if(state.config)state.config.enabled=target==='start';notice(target==='start'?'自动回复已启动。':'自动回复已停止。');await refreshStatus()}catch(err){notice(err.message,true)}finally{setLoading(b,false)}}
  function addGroup(item){const id=text(item.id).trim();if(!id||id.length>256)return notice('群 ID 无效。',true);if(!state.config)state.config={group_rules:[]};if(state.config.group_rules.some(r=>r.id===id))return notice('该群已在规则中。',true);state.config.group_rules.push({id,name:text(item.name||id),mode:'mention',prefix:''});markDirty();renderRules();window.WechatProactive?.render();$('#group-results').replaceChildren();}
  async function searchGroups(){const b=$('#search-groups'),q=$('#group-search').value.trim(),box=$('#group-results');if(!q)return notice('请输入群名称。',true);setLoading(b,true);box.replaceChildren();try{const r=await api('/api/groups?search='+encodeURIComponent(q));if(!r.items?.length){const p=document.createElement('p');p.className='empty';p.textContent='没有找到匹配群聊。';box.append(p)}else{r.items.forEach(g=>{const row=document.createElement('div');row.className='result-row';const title=document.createElement('span');title.textContent=text(g.name||g.id);title.title=text(g.id);const add=document.createElement('button');add.type='button';add.className='secondary';add.textContent='添加';add.addEventListener('click',()=>addGroup(g));row.append(title,add);box.append(row)})}}catch(err){notice(err.message,true)}finally{setLoading(b,false)}}
  function refreshLogs(){window.dispatchEvent(new CustomEvent('wechat-admin:logs-refresh'))}
  window.addEventListener('wechat-admin:catalog-synced',()=>{if($('#group-search').value.trim())searchGroups()});
  function loginState(op){const map={starting:'正在创建登录操作',queued:'已创建登录操作，等待二维码',awaiting_scan:'等待扫码',awaiting_approval:'手机确认中',authenticating:'正在授权',succeeded:'登录成功',failed:'登录失败',cancelled:'已取消',expired:'二维码已过期',rejected:'登录被拒绝',needs_login:'需要重新登录',approval_required:'需要手机确认',challenge_required:'需要额外验证',needs_review:'需要人工检查'};return map[op.state]||text(op.state||'正在处理')}
  function renderLogin(){if(!state.loginOp)return;const showHint=['awaiting_approval','expired','failed','rejected','challenge_required','needs_login','needs_review'].includes(state.loginOp.state);
   $('#wechat-login-state').textContent=loginState(state.loginOp)+(state.loginOp.code?'（'+text(state.loginOp.code)+'）':'')+(showHint?'。'+deviceNotice:'');const final=['succeeded','failed','cancelled','expired','rejected','needs_login','approval_required','challenge_required','needs_review'];if(final.includes(state.loginOp.state)){$('#qr-box').hidden=true;$('#start-login').textContent=state.loginOp.state==='succeeded'?'重新扫码登录':'重新生成二维码';return}if(state.loginOp.qr_available&&state.loginOp.qr_generation!==undefined){const img=$('#qr-image');img.src=window.WechatAccountContext.url('/api/wechat/login/'+encodeURIComponent(state.loginOp.id)+'/qr?generation='+encodeURIComponent(state.loginOp.qr_generation)+'&t='+Date.now());$('#qr-box').hidden=false}}
  async function pollLogin(){if(!state.loginOp)return;try{state.loginOp=await api('/api/wechat/login/'+encodeURIComponent(state.loginOp.id));renderLogin();const final=['succeeded','failed','cancelled','expired','rejected','needs_login','approval_required','challenge_required','needs_review'];if(final.includes(state.loginOp.state)){clearInterval(state.loginTimer);state.loginTimer=null;if(state.loginOp.state==='succeeded'){notice('微信登录成功。');refreshStatus();window.WechatAccounts?.refresh()}else notice(loginState(state.loginOp),true)}}catch(err){clearInterval(state.loginTimer);state.loginTimer=null;notice(err.message,true)}}
  async function startLogin(){const b=$('#start-login');setLoading(b,true);$('#qr-box').hidden=true;try{state.loginOp=await api('/api/wechat/login',{method:'POST',json:{}});renderLogin();if(state.loginTimer)clearInterval(state.loginTimer);state.loginTimer=setInterval(pollLogin,2000);pollLogin()}catch(err){notice(err.message,true)}finally{setLoading(b,false)}}
  function renderScopes(items){state.scopes=items||[];window.dispatchEvent(new CustomEvent('wechat-admin:scopes',{detail:{scopes:state.scopes}}))}
  async function refreshCompanionState(){try{const x=await api('/api/companion/state');renderScopes(x.scopes||[])}catch(err){notice(err.message,true)}}
  function memoryMessage(m){
    const d=document.createElement('div');d.className='memory-message';d.dataset.senderId=m.role==='assistant'?'self':(m.sender||'');
    const head=document.createElement('div');head.className='memory-message-head';const who=document.createElement('b');
    const assistant=m.role==='assistant',name=m.sender_name||(assistant?state.config?.companion?.name||'角色':m.sender||'未知发言者');who.title=m.sender||'';who.textContent=m.device_observation?'设备观察':text(name);
    const meta=document.createElement('small');meta.className='memory-meta';const sources={remark:'备注',room:'群内昵称',nickname:'昵称',character:'角色设定'};
    meta.textContent=assistant?'角色':('用户'+(sources[m.sender_name_source]?'（'+sources[m.sender_name_source]+'）':m.sender_name?'':'（名称未同步）'));
    if(m.device_observation)meta.textContent='本地工具记录 · 尚未发送到微信';const clock=document.createElement('time');clock.dateTime=m.time||'';clock.textContent=window.WechatActivity?.time(m.time)||text(m.time);clock.className='memory-meta';head.append(who,meta,clock);d.append(head);if(!m.media)window.WechatDialogs.text(d,text(m.text),{title:'完整聊天消息',className:'memory-message-body'});
    if(m.device_observation){const link=document.createElement('button');link.type='button';link.className='secondary';link.textContent=state.status?.device_control_retired===true?'查看已归档设备记录':'查看设备任务与截图';link.onclick=openDeviceArchive;d.append(link)}if(m.media){const a=m.media,card=document.createElement('div');card.className='memory-attachment';card.dataset.state=a.state||'unknown';const title=document.createElement('strong');const kinds={voice:'语音',file:'文件',image:'图片',video:'视频',share:'视频分享卡片'};title.textContent=(kinds[a.kind]||'附件')+' · '+text(a.title||'未命名附件');const status=document.createElement('span');const labels={prepared:'准备发送',submitting:'提交中',queued:'已排队',running:'发送中',accepted:'微信已接受',retry_wait:'延迟核对后续发',retry_submitting:'续发提交中',waiting:'等待回执核对',cancelling:'正在停止后续分段',stopped:'已停止',needs_review:'回执不确定，需核查'};status.textContent=(labels[a.state]||a.state||'状态未知')+(a.duration_ms?' · '+Math.floor(a.duration_ms/60000)+':'+String(Math.floor(a.duration_ms/1000)%60).padStart(2,'0'):'')+(a.total_parts?' · 已接受 '+a.accepted_parts+'/'+a.total_parts+' 段':'')+(a.retries?' · 续发 '+a.retries+' 次':'');card.append(title,status);if(a.reason&&a.state!=='accepted'){const reason=document.createElement('small');reason.textContent=window.WechatLogReason?.(a.reason)||a.reason;card.append(reason)}if(a.asset_id){const source=document.createElement('small');source.textContent='已关联本会话素材，可按权限复用为附件';card.append(source)}if(a.job_id){const link=document.createElement('button');link.type='button';link.className='secondary';link.textContent='查看发送记录';link.addEventListener('click',()=>{window.WechatActivity?.openSend(a.job_id,window.WechatConversations?.getScope()?.thread)});card.append(link)}d.append(card)}return d;
  }
  async function previewCompanion(){if(state.dirty||state.personaDirty)return notice('请先保存角色设置，再进行预演。',true);const b=$('#companion-preview'),box=$('#preview-result');setLoading(b,true,'预演中…');box.replaceChildren();try{const r=await api('/api/companion/preview',{method:'POST',json:{mode:$('#preview-mode').value,text:$('#preview-text').value}});const d=r.decision||{},reviewFailure=d.review_failure||d.reviewFailure;const title=document.createElement('strong');title.textContent=d.action==='reply'?'角色决定回复':reviewFailure?'回复复核未通过':d.action==='silent'?'角色选择安静':'角色被规则阻止';box.append(title);const why=document.createElement('p');const reasons={character_disabled:'角色社交模式尚未启用',group_observation_or_social_permission_denied:'尚未授权群聊观察或自主接话',proactive_permission_denied:'尚未授权主动发言',text_reply_permission_denied:'文字回复权限已关闭',quiet_hours:'现在是安静时段',model_chose_silence:'角色判断此时适合保持安静',model_chose_reply:'角色判断适合回复',grounding_check_failed:'回复复核服务或返回格式异常，草稿未发送',grounding_check_rejected:'复核发现草稿缺少依据，草稿未发送',grounding_context_invalidated:'复核前依据已变化，草稿已作废',grounding_check_stopped_unverified_reply:'回复复核未完成，草稿未发送',invalid_model_decision:'模型未返回有效决策',hourly_reply_budget:'每小时回复预算已用尽'};why.textContent='原因：'+(reasons[d.reason]||text(d.reason||'—'));box.append(why);if(reviewFailure&&typeof reviewFailure==='object'){const p=document.createElement('p');p.className='hint';p.textContent=['复核状态：'+(reviewFailure.review_state||'未记录'),reviewFailure.code?'代码：'+reviewFailure.code:'',reviewFailure.stage?'阶段：'+reviewFailure.stage:'',reviewFailure.detail?'说明：'+reviewFailure.detail:''].filter(Boolean).join(' · ');box.append(p)}(d.messages||[]).forEach(m=>{const p=document.createElement('p');p.className='preview-message';p.textContent=text(m);box.append(p)});if(d.image_id||(d.media_ids||[]).length){const p=document.createElement('p');p.className='hint';p.textContent='本次还选择了 '+((d.image_id?1:0)+(d.media_ids||[]).length)+' 个媒体附件；预演不会发送到微信。';box.append(p)}}catch(err){notice(err.message,true)}finally{setLoading(b,false)}}
  function startRefresh(){if(state.refreshTimer)clearInterval(state.refreshTimer);state.refreshTimer=setInterval(()=>{if(document.hidden)return;refreshStatus();refreshStartupDiagnostics();if(['logs','workbench','overview'].some(id=>$('#'+id).classList.contains('active-page')))refreshLogs();if($('#memory').classList.contains('active-page'))refreshCompanionState()},5000)}
  async function restoreSession(){if(state.recovering)return;state.recovering=true;try{await bootstrap()}finally{state.recovering=false}}
  async function bootstrap(){try{const r=await api('/api/session');state.csrf=r.csrf||'';$('#app-view').hidden=false;await window.WechatAccounts?.load();await Promise.all([refreshConfig(),refreshStatus(),refreshCompanionState(),refreshPersonaDocument()]);startRefresh();nav(routeFromHash(),null,true)}catch(err){showSessionError('本机控制台未建立会话，请重新打开工作站。')}}
  document.querySelectorAll('.nav-link').forEach(b=>b.addEventListener('click',()=>nav(b.dataset.section,b.dataset.anchor)));document.querySelectorAll('[data-section-link]').forEach(link=>link.addEventListener('click',e=>{e.preventDefault();nav(link.dataset.sectionLink)}));$('#menu-toggle').setAttribute('aria-expanded','false');$('#menu-toggle').addEventListener('click',()=>{const open=$('.sidebar').classList.toggle('open');$('#menu-toggle').setAttribute('aria-expanded',String(open))});document.addEventListener('keydown',e=>{if(e.key==='Escape'){$('.sidebar').classList.remove('open');$('#menu-toggle').setAttribute('aria-expanded','false')}});document.addEventListener('click',e=>{const side=$('.sidebar'),menu=$('#menu-toggle');if(side.classList.contains('open')&&!side.contains(e.target)&&!menu.contains(e.target)){side.classList.remove('open');menu.setAttribute('aria-expanded','false')}});window.WechatRefresh.bind($('#refresh-status'),refreshStatus);$('#bot-toggle').addEventListener('click',changeBot);$('#save-config').addEventListener('click',saveConfig);$('#save-rules').addEventListener('click',saveConfig);$('#save-companion').addEventListener('click',savePersonaDocument);$('#save-permissions').addEventListener('click',saveConfig);$('#save-floating').addEventListener('click',saveConfig);$('#clear-key').addEventListener('click',clearKey);$('#model-test').addEventListener('click',modelTest);$('#model-refresh').addEventListener('click',refreshModels);$('#companion-preview').addEventListener('click',previewCompanion);$('#search-groups').addEventListener('click',searchGroups);$('#group-search').addEventListener('keydown',e=>{if(e.key==='Enter'){e.preventDefault();searchGroups()}});$('#add-manual-group').addEventListener('click',()=>{const e=$('#manual-group-id');addGroup({id:e.value.trim(),name:e.value.trim()});e.value=''});$('#start-login').addEventListener('click',startLogin);$('#provider-select').addEventListener('change',e=>{if(e.target.value==='deepseek'){$('#base-url').value='https://api.deepseek.com';setModelValue('deepseek-flash')}else{$('#base-url').value='';$('#model').value=''}markDirty()});document.querySelectorAll('#config-form input,#config-form textarea,#rules input,#rules textarea,#rules select,#companion input,#companion textarea,#companion select,#agent input,#permissions input').forEach(e=>{if(e.id.startsWith('project-')||e.id.startsWith('agent-')||e.id.startsWith('speech-')||e.id.startsWith('channels-')||['preview-mode','comfy-port','comfy-path','preview-text','memory-note','proactive-search','companion-persona-document'].includes(e.id))return;e.addEventListener('input',()=>markDirty())});$('#companion-persona-document').addEventListener('input',markPersonaDirty);bootstrap();
window.WechatAdmin={api,notice,nav,openDeviceArchive,refreshStatus,renderMemoryMessage:memoryMessage,markDirty,markSaved,saveConfig,getMemoryScope:()=>window.WechatConversations?.getScope(),reloadMemory:()=>window.WechatConversations?.reload(),getScopes:()=>state.scopes||[],refreshScopes:refreshCompanionState,getConfig:()=>state.config,getStatus:()=>state.status,isAuthenticated:()=>Boolean(state.csrf)};
})();

document.getElementById('thinking-enabled')?.addEventListener('change',function(){document.getElementById('reasoning-effort').disabled=!this.checked;});
