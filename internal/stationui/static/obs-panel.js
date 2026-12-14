"use strict";
window.renderOBSPanel = function (tool, preview, requestOBSPreview, appElement, standalone = false) {
  const panel = appElement("section", "", "obs-preview-panel"); panel.id = "obs-preview-panel";
  panel.append(appElement("strong", standalone && preview.active ? "OBS 当前节目画面 · 127.0.0.1:" + preview.port : "OBS 当前节目画面"));
  const note = standalone && !preview.active ? "仅连接本机 OBS WebSocket，密码只在本次预览期间使用。"
    : standalone ? "只读预览。停止或 60 秒无操作后清除画面和密码。"
    : !tool.installed ? "安装后可登记本机 OBS WebSocket，再按需查看节目画面。"
    : !tool.enabled ? "先保存本机 OBS 凭据，再启用工具；停用时不会保留浏览器中的画面。"
    : !preview.configured ? "还没有保存 OBS 凭据。请先停用工具并登记本机回环端口与密码。"
    : preview.active ? "离开本页、停用工具或 60 秒无操作后自动清除预览。"
    : "已准备好，可以查看当前节目画面和本机 OBS 状态。";
  panel.append(appElement("span", note, "obs-preview-note"));
  if (preview.error) panel.append(appElement("p", preview.error, "obs-preview-error"));
  if (tool.installed && !tool.enabled) {
    const form = document.createElement("form"); form.className = "obs-preview-config";
    form.noValidate = true;
    const port = document.createElement("input"); port.id = "obs-preview-port"; port.name = "port"; port.type = "number"; port.min = "1"; port.max = "65535"; port.value = String(preview.port || 4455); port.required = true;
    const password = document.createElement("input"); password.id = "obs-preview-password"; password.name = "password"; password.type = "password"; password.autocomplete = "new-password"; password.required = true;
    const portLabel = document.createElement("label"); portLabel.htmlFor = port.id; portLabel.textContent = "OBS 回环端口"; portLabel.append(port);
    const passwordLabel = document.createElement("label"); passwordLabel.htmlFor = password.id; passwordLabel.textContent = "OBS WebSocket 密码"; passwordLabel.append(password);
    const save = appElement("button", standalone ? (preview.applying ? "正在启动…" : "开始预览") : (preview.applying ? "正在保存…" : "保存凭据"), "button compact secondary"); save.type = "submit"; save.disabled = preview.applying;
    form.append(portLabel, passwordLabel, save);
    if (standalone && preview.applying) {
      port.disabled = password.disabled = true;
      const cancel = appElement("button", "取消连接", "button compact secondary");
      cancel.type = "button";
      cancel.onclick = () => void requestOBSPreview("stop");
      form.append(cancel);
    }
    form.addEventListener("submit", (event) => { event.preventDefault(); void requestOBSPreview("configure", false, form); });
    panel.append(form);
  }
  if (tool.installed && tool.enabled) {
    const controls = appElement("div", "", "project-tool-actions");
    const start = appElement("button", preview.applying ? "正在启动…" : "开始预览", "button compact primary"); start.type = "button"; start.disabled = preview.applying || preview.stopping || !preview.configured || preview.active;
    start.addEventListener("click", () => void requestOBSPreview("start"));
    const stop = appElement("button", preview.stopping ? "正在停止…" : "停止预览", "button compact secondary"); stop.type = "button"; stop.disabled = preview.stopping || !preview.active;
    stop.addEventListener("click", () => void requestOBSPreview("stop"));
    controls.append(preview.active || preview.starting || preview.stopping ? stop : start);
    if (preview.active) {
      if (standalone) {
        const refresh = appElement("button", "刷新预览", "button compact secondary");
        refresh.type = "button";
        refresh.disabled = preview.polling || preview.stopping;
        refresh.addEventListener("click", () => void requestOBSPreview("frame"));
        controls.append(refresh);
      }
      const inspect = appElement("button", "读取 OBS 状态", "button compact secondary");
      inspect.id = "obs-preview-inspect";
      inspect.type = "button";
      inspect.disabled = preview.applying || preview.polling || preview.stopping;
      inspect.addEventListener("click", () => void requestOBSPreview("inspect"));
      controls.append(inspect);
    }
    panel.append(controls);
  }
  if (preview.active && preview.imageURL) {
    const image = document.createElement("img"); image.className = "obs-preview-image"; image.alt = preview.scene ? `OBS 节目画面：${preview.scene}` : "OBS 当前节目画面"; image.src = preview.imageURL;
    panel.append(image);
    const timestamp = new Date(preview.observedAt);
    const updated = Number.isFinite(timestamp.getTime()) ? timestamp.toLocaleString("zh-CN", { hour12: false }) : "";
    const metadata = [preview.scene ? `场景：${preview.scene}` : "当前节目画面", updated ? `更新于 ${updated}` : "正在读取"].join(" · ");
    panel.append(appElement("span", metadata, "obs-preview-meta"));
  }
  if (preview.active && preview.obsStatus) {
    const status = preview.obsStatus;
    const statusPanel = appElement("div", "", "obs-preview-status");
    const describe = (active) => active === true ? "运行中" : active === false ? "已停止" : "读取不到";
    const stream = status.streaming?.reconnecting === true ? "重连中" : describe(status.streaming?.active);
    statusPanel.append(appElement("span", [`虚拟摄像头 ${describe(status.virtual_camera)}`, `OBS 推流 ${stream}`, `OBS 录制 ${describe(status.recording)}`].join(" · "), "obs-preview-meta"));
    const readAt = new Date(status.observed_at);
    if (Number.isFinite(readAt.getTime())) statusPanel.append(appElement("span", `状态读取于 ${readAt.toLocaleString("zh-CN", { hour12: false })}`, "obs-preview-meta"));
    const audio = status.audio;
    if (audio && Array.isArray(audio.inputs)) {
      const inputs = appElement("ul", "", "obs-preview-inputs");
      for (const input of audio.inputs) {
        const gain = typeof input.volume === "number" ? ` · 音量设置 ${Math.round(input.volume * 100)}%` : "";
        inputs.append(appElement("li", `${input.name} · ${input.muted ? "静音" : "未静音"}${gain}`, "obs-preview-meta"));
      }
      if (audio.inputs.length) statusPanel.append(inputs);
      else if (audio.complete) statusPanel.append(appElement("span", "当前 OBS 没有音源", "obs-preview-meta"));
      if (!audio.complete) statusPanel.append(appElement("span", `部分输入状态未读到，已核对 ${audio.checked}/${audio.total} 个输入`, "obs-preview-meta"));
    } else {
      statusPanel.append(appElement("span", "读取不到 OBS 音源", "obs-preview-meta"));
    }
    panel.append(statusPanel);
  }
  return panel;
};
