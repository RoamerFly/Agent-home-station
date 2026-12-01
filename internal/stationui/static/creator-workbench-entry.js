(() => {
  "use strict";

  const app = location.pathname.startsWith("/workbench/") ? location.pathname.split("/")[2] : new URLSearchParams(location.search).get("workbench");
  const root = document.querySelector("#creator-workbench");
  const ready = document.querySelector("#creator-startup-status");
  const retry = document.querySelector("#creator-retry");
  let csrf = "";
  let sessionRefresh;

  async function send(url, options = {}) {
    const { formData, ...init } = options;
    const headers = new Headers(init.headers);
    headers.set("Accept", "application/json");
    if (formData) init.body = formData;
    else if (init.body) headers.set("Content-Type", "application/json");
    if (init.method && init.method !== "GET" && csrf) headers.set("X-CSRF-Token", csrf);

    let response;
    try {
      response = await fetch(url, { ...init, headers, mode: "same-origin", credentials: "same-origin" });
    } catch {
      throw new Error("无法连接本机工作站。");
    }
    const result = (await response.json().catch(() => null)) ?? {};
    return { response, result };
  }

  function renewSession() {
    sessionRefresh ??= request("/api/session", { cache: "no-store" }).then((session) => {
      if (!session.csrf) throw new Error("工作站会话已失效，请重新打开工作台。");
      csrf = session.csrf;
    }).finally(() => { sessionRefresh = undefined; });
    return sessionRefresh;
  }

  async function request(url, options) {
    let { response, result } = await send(url, options);
    if (url !== "/api/session" &&
        ((response.status === 401 && result.code === "session_required") ||
         (response.status === 403 && result.code === "csrf_mismatch"))) {
      // These responses come from the guard before the operation can run.
      await renewSession();
      ({ response, result } = await send(url, options));
    }
    if (!response.ok) {
      const message = result.error || result.message || result.detail;
      const error = new Error(typeof message === "string" ? message.slice(0, 280) : "操作未完成（" + response.status + "）。");
      error.status = response.status;
      error.body = result;
      throw error;
    }
    return result;
  }

  function close() {
    if (window.chrome?.webview) window.chrome.webview.postMessage({ type: "application-workbench-close" });
    else location.assign("/");
  }

  async function start() {
    retry.hidden = true;
    ready.textContent = "正在连接本机工作站…";
    try {
      await renewSession();
      window.mountCreatorWorkbench(root, { app, request, close });
    } catch (error) {
      ready.textContent = error.message;
      retry.hidden = false;
    }
  }

  document.querySelector("#creator-close").addEventListener("click", close);
  retry.addEventListener("click", start);
  if (app === "douyin" || app === "bilibili") void start();
})();
