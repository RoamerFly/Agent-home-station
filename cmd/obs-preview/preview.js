(() => {
  "use strict";
  const token = location.hash.slice(1) || sessionStorage.getItem("preview-session");
  if (token) sessionStorage.setItem("preview-session", token);
  history.replaceState(null, "", "/");
  const headers = {"X-Workbench": token, "Content-Type": "application/json"};
  const root = document.getElementById("preview");
  let state = {port: 4455}, timer, pending;
  function element(tag, text, className = "") {
    const node = document.createElement(tag);
    node.textContent = text;
    node.className = className;
    return node;
  }
  function render() {
    document.title = state.active ? "OBS 节目预览 · 端口 " + state.port : "OBS 节目预览";
    root.replaceChildren(window.renderOBSPanel({installed: true, enabled: !!state.active}, state, request, element, true));
  }
  function stop(error = "") {
    clearTimeout(timer);
    pending?.abort();
    pending = null;
    state = {port: state.port, error};
    render();
  }
  async function request(action, background, form) {
    if (action === "stop") return stop();
    if (pending) return;
    if (form) {
      state.port = form.elements.port.valueAsNumber;
      state.password = form.elements.password.value;
      if (!form.checkValidity() || !state.password) return stop("请填写有效的端口和密码。");
    }
    clearTimeout(timer);
    const controller = new AbortController();
    pending = controller;
    state.applying = !state.active;
    state.polling = !!state.active;
    render();
    try {
      const res = await fetch("/api/frame", {method: "POST", headers, signal: controller.signal,
        body: JSON.stringify({port: state.port, password: state.password, inspect: action === "inspect"})});
      const frame = await res.json();
      if (controller !== pending) return;
      if (!res.ok || frame.error) return stop(frame.error || "无法读取预览。");
      Object.assign(state, {active: true, configured: true, applying: false, polling: false,
        imageURL: frame.imageData, scene: frame.scene, observedAt: Date.now(), obsStatus: frame.status});
      clearTimeout(timer);
      timer = setTimeout(() => stop("预览已空闲 60 秒，请重新连接。"), 60000);
      render();
    } catch {
      if (controller === pending) stop("无法连接本机预览服务。");
    } finally {
      if (controller === pending) pending = null;
    }
  }
  root.addEventListener("input", event => {
    if (!event.target.matches("input[type=password],input[type=number]")) return;
    clearTimeout(timer);
    if (root.querySelector("#obs-preview-password")?.value) {
      timer = setTimeout(() => stop("已清除未使用的密码。"), 60000);
    }
  });
  window.addEventListener("pagehide", () => stop());
  fetch("/session", {method: "POST", headers}).then(async res => {
    if (!res.ok) throw new Error();
    render();
    await res.text();
    stop("预览服务已关闭，请重新打开工具。");
  }).catch(() => stop("会话不可用，请重新打开工具。"));
})();
