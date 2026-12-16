"use strict";

// Sample the verified, same-origin player stream without seeking the visible
// player. Neither the full video nor an audio track is passed to the model.
async function sampleVideo(url, signal) {
  const video=document.createElement("video");
  video.muted=true;
  video.preload="auto";
  const canvas=document.createElement("canvas");
  const ctx=canvas.getContext("2d",{alpha:false});
  function wait(event, start) {
    signal.throwIfAborted();
    return new Promise((resolve,reject)=>{
      const done=error=>{
        video.removeEventListener(event,success);
        video.removeEventListener("error",failure);
        signal.removeEventListener("abort",failure);
        clearTimeout(timer);
        if(error)reject(error);else resolve();
      };
      const success=()=>done();
      const failure=()=>done(Error("无法读取视频画面，请核对账号和视频播放状态。"));
      const timer=setTimeout(failure,45000);
      video.addEventListener(event,success);
      video.addEventListener("error",failure);
      signal.addEventListener("abort",failure);
      try{start();}catch(error){done(error);}
    });
  }
  try{
    await wait("loadedmetadata",()=>{video.src=url;});
    const duration=video.duration;
    if(!Number.isFinite(duration)||duration<=0||!video.videoWidth||!video.videoHeight)throw Error("视频时长或分辨率无效。");
    const scale=Math.min(1,640/Math.max(video.videoWidth,video.videoHeight));
    canvas.width=Math.max(1,Math.floor(video.videoWidth*scale));
    canvas.height=Math.max(1,Math.floor(video.videoHeight*scale));
    const times=[],frames=[];
    for(let i=0;i<12;i++){
      const at=(i+0.5)*duration/12;
      await wait("seeked",()=>{video.currentTime=at;});
      if(video.readyState<2 || Math.abs(video.currentTime-at)>0.005)throw Error("视频无法定位到采样时间，请重新打开作品。");
      ctx.drawImage(video,0,0,canvas.width,canvas.height);
      let data;
      for(const quality of [0.82,0.68,0.5,0.35]){
        data=canvas.toDataURL("image/jpeg",quality).split(",")[1];
        if(data && data.length<=131072)break;
      }
      if(!data || data.length>131072)throw Error("采样画面超过本机传输容量，未提交解读。");
      frames.push({Data:data,MIME:"image/jpeg"});
      times.push(video.currentTime);
    }
    return {overview:{duration,times},frames};
  }finally{
    video.removeAttribute("src");
    video.load();
    canvas.width=canvas.height=0;
  }
}

window.createWorkbenchUnderstanding=function(host,api,isIndependent){
  const active=new Map(),reads=new WeakMap();
  const {state,render}=host;
  function clear(work){
    reads.delete(work);
    active.get(work)?.abort();
    active.delete(work);
    work.track=work.audioInput=undefined;
    work.audioOpen=work.transcribing=false;
    work.audio=work.audioID=work.readingProof=work.understanding=work.summary=work.videoInfo=work.videoError="";
  }
  function reset(){
    state.interestReport=null;
    state.errors.delete("creative-interests");
    for(const work of active.keys())clear(work);
    for(const work of state.works)if(work.account)clear(work);
  }
  function query(work,action,data,signal){
    if(!state.works.includes(work)||work.account!==state.account.mid)throw Error("作品或账号已变化。");
    return api("understanding",{action,work:work.id,account:work.account,login:state.account.revision,...data},signal);
  }
  function trackView(work,result){
    work.track=result.track;
    const tr=work.track;
    work.audio=tr?tr.via+" · 视频 "+tr.duration.toFixed(3)+" 秒\n"+tr.text+(tr.notice?"\n"+tr.notice:""):"";
  }
  function audioPanel(work){
    const {element,button,field}=host.ui;
    const box=element("details","",element("summary","","本机音轨转写"));
    box.open=!!work.audioOpen;
    box.ontoggle=()=>{if(box.isConnected)work.audioOpen=box.open;};
    const local=isIndependent();
    const choice=work.audioInput??={start:"0",length:"60",port:"",model:""};
    function entry(label,key,type="number"){
      const input=element("input");
      input.type=type;
      if(type==="number"){
        input.step=key==="port"?"1":"0.001";
        input.min=key==="start"?"0":input.step;
        if(key==="port")input.max="65535";
      }
      input.disabled=active.has(work);
      input.value=choice[key];
      input.setAttribute("aria-label",label);
      input.dataset.focusKey="audio-"+key;
      input.oninput=()=>{choice[key]=input.value;};
      return field(label,input);
    }
    box.append(element("p","muted","按时间段转写。需 FFmpeg 和 FFprobe，完整视频将在本机临时保存。"+(local?
      "请使用可信的本机免密语音服务，接口为 /v1/audio/transcriptions。":"使用已单独授权的工作站本机语音识别。")));
    if(local)box.append(element("div","cw-tools",entry("本机服务端口","port"),entry("转写模型名","model","text")));
    const run=button("开始转写","quiet",()=>void transcribe(work,choice,local));
    run.disabled=active.has(work);
    box.append(element("div","cw-tools",entry("起点（秒）","start"),entry("时长（秒）","length"),run));
    if(work.track && work.track.end+0.001<work.track.duration){
      const more=button("从上次末尾继续","quiet",()=>{
        choice.start=String(work.track.end);
        void transcribe(work,choice,local,work.track.id);
      });
      more.disabled=active.has(work);
      box.append(more);
    }
    return box;
  }
  async function transcribe(work,choice,local,resume=""){
    if(active.has(work))return;
    const audio={resume,start:Number(choice.start),length:Number(choice.length)};
    if(local)Object.assign(audio,{port:Number(choice.port),model:choice.model.trim()});
    work.audioOpen=true;
    work.videoError="";
    reads.delete(work);
    const controller=new AbortController(),signal=controller.signal;
    active.set(work,controller);
    work.transcribing=true;
    const current=()=>active.get(work)===controller&&state.works.includes(work);
    render();
    try{
      if(!choice.start || !choice.length || audio.start<0 || !(audio.length>0))throw Error("请填写有效的起点和时长。");
      if(local&&(!Number.isInteger(audio.port)||audio.port<1||audio.port>65535||!audio.model))throw Error("请填写本机语音服务端口和模型名。");
      const plan=await query(work,"audio-plan",{audio},signal);
      if(!current()||signal.aborted)return;
      if(!confirm("用"+plan.via+"转写《"+work.title+"》？\n从第 "+audio.start+" 秒开始读取 "+audio.length+" 秒，最长到音轨末尾。将联网暂存完整视频，仅把所选音频分段交给该服务。请确认服务在本机处理且不会外传。\n转写文字加密保存到本机，"+(resume?"接在上次转写之后。":"替换上次转写。")+"不会自动交给解读模型。"))return;
      const result=await query(work,"audio",{audio,confirm:plan.proof},signal);
      if(current())trackView(work,result);
    }catch(error){
      if(current())work.videoError=signal.aborted?"已停止转写。":error.message;
    }finally{
      if(current()){active.delete(work);work.transcribing=false;render();if(signal.aborted)void cached(work);}
    }
  }
  function apply(work,result){
    trackView(work,result);
    work.audioID=result.understanding?result.audio_id:"";
    work.understanding=result.understanding||"";
    work.readingProof=work.understanding?result.proof:"";
    work.summary=result.summary||"";
    work.videoInfo=result.summary?result.model+" · "+host.ui.prettyTime(result.captured)+" · "+result.overview.times.length+" 帧 · "+result.overview.duration.toFixed(1)+" 秒 · "+(work.audioID?result.audio_range:"未分析音轨"):"";
  }
  async function cached(work){
    if(active.has(work))return;
    const key={};
    reads.set(work,key);
    try{
      const result=await query(work,"preview");
      if(reads.get(work)!==key||!state.works.includes(work))return;
      apply(work,result);
    }catch{
      if(reads.get(work)!==key)return;
      clear(work);
    }
    if(host.currentWork()===work && state.page==="works")render();
  }
  async function analyze(work,use_audio=""){
    const pending=active.get(work);
    if(pending){pending.abort();return;}
    reads.delete(work);
    work.videoError="";
    const controller=new AbortController(),signal=controller.signal;
    active.set(work,controller);
    const current=()=>active.get(work)===controller&&state.works.includes(work);
    render();
    try{
      const refresh=!!work.understanding&&!use_audio;
      const plan=await query(work,"preview",{refresh,use_audio},signal);
      if(!current())return;
      if(!refresh&&!use_audio)apply(work,plan);
      if(plan.understanding)return;
      const intro=plan.summary?"复用已保存的画面观察。":"将联网读取本人视频，按时间取 12 帧给模型观察，不发送音轨。";
      const audio=use_audio?"将把 "+plan.audio_range+" 的转写文字交给模型。":"本次不使用音轨转写。";
      const role=plan.inherit?"解读将继承工作站人格。":"";
      if(!confirm("用"+plan.model+"解读《"+work.title+"》？\n"+intro+
          "标题、简介、已保存的号主备注和画面观察将用于生成解读。"+audio+role+"可能产生费用。解读保存在本机，同一配置下生成评论回复时会参考解读文字。"))return;
      const input={confirm:plan.proof,refresh,use_audio};
      let result=await query(work,"prepare",input,signal);
      if(!result.understanding){
        if(!result.summary){
          input.cid=result.cid;
          const url=new URL(work.video,location.origin);
          url.searchParams.set("cid",result.cid);
          Object.assign(input,await sampleVideo(url.href,signal));
        }
        signal.throwIfAborted();
        result=await query(work,"analyze",input,signal);
      }
      if(current())apply(work,result);
    }catch(error){
      if(current())work.videoError=signal.aborted?"已停止解读。":error.message;
    }finally{
      if(current()){
        active.delete(work);
        render();
        void host.loadWorkUsage(work);
        void host.usageBoard.refresh();
      }
    }
  }
  return {reset,clear,cached,analyze,audioPanel,busy:work=>active.has(work)};
};
