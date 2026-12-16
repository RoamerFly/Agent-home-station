(() => {
  "use strict";
  const $ = (selector) => document.querySelector(selector);
  const state = { csrf: "", home: null, model: null, personaDocument: { content: "", revision: 0, path: "", loaded: false, loading: false, saving: false, dirty: false }, busy: false, chat: newChatView(), toolGrants: null };
  const tabs = ["chat", "memory", "apps", "works", "project-tools", "settings"];
  const projectToolTabs = [["tool-catalog-tab", "public"], ["app-tools-tab", "applications"], ["agent-tools-tab", "agent"]];
  const agentToolsRoute = "/api/local/project-tools/agent";
  let activeView = "chat";
  let apps = newAppView();
  let works = newWorksView();
  let memory = newMemoryView();
  let projectTools = newProjectToolsView();
  let liveSafety = newLiveSafety();
  let desktopControl = { available: false, enabled: false, busy: false };
  let directoryPickerSequence = 0;
  const pendingDirectoryPickers = new Map();
  const connectionView = $("#connection-view"), homeView = $("#home-view"), localWorkspace = $("#local-workspace"), message = $("#page-message");
  const initializeButton = $("#initialize-button"), accessButton = $("#access-button");
  const settingsAccessButton = $("#settings-access-button"), chatStream = $("#chat-stream");
  let messageClearTimer = 0;
  let chatHistoryBusy = false;

  function showMessage(text, kind = "") {
    window.clearTimeout(messageClearTimer);
    message.textContent = text || "";
    message.className = `page-message${kind ? ` is-${kind}` : ""}`;
    if (text && kind === "success") {
      messageClearTimer = window.setTimeout(() => {
        if (message.textContent === text && message.classList.contains("is-success")) showMessage("");
      }, 4000);
    }
  }
  function safeServerMessage(body, fallback) { const value = body && (body.error || body.message || body.detail); return typeof value === "string" && value.trim() ? value.trim().slice(0, 280) : fallback; }
  function responseMessage(status) {
    if (status === 401 || status === 403) return "本机连接暂时不可用，请重试。";
    if (status === 409) return "当前请求正在处理，或已被新的状态替代。";
    if (status === 503) return "还没有可用的聊天模型，请先完成模型设置。";
    if (status === 502) return "模型暂时没有返回结果。可以稍后手动重试这条消息。";
    return "暂时无法完成操作，请确认本机服务后再试。";
  }
  let sessionRefresh;
  async function request(url, options = {}) {
    const headers = new Headers(options.headers || {});
    headers.set("Accept", "application/json");
    const fetchOptions = { ...options };
    if (options.formData) {
      fetchOptions.body = options.formData;
      delete fetchOptions.formData;
      headers.delete("Content-Type");
    } else if (options.body) headers.set("Content-Type", "application/json");
    const send = async () => {
      if (state.csrf && options.method && options.method !== "GET") headers.set("X-CSRF-Token", state.csrf);
      let response;
      try { response = await fetch(url, { ...fetchOptions, headers, credentials: "same-origin" }); }
      catch (_) { const error = new Error("无法连接本机服务。"); error.status = 0; throw error; }
      const body = await response.json().catch(() => null);
      return { response, body };
    };
    let { response, body } = await send();
    if (url !== "/api/session" &&
        ((response.status === 401 && body?.code === "session_required") ||
         (response.status === 403 && body?.code === "csrf_mismatch"))) {
      sessionRefresh ??= request("/api/session", { cache: "no-store" }).then((session) => {
        if (!session.csrf) return false;
        state.csrf = session.csrf;
        return true;
      }).finally(() => { sessionRefresh = undefined; });
      if (await sessionRefresh) ({ response, body } = await send());
    }
    if (!response.ok) { const error = new Error(safeServerMessage(body, responseMessage(response.status))); error.status = response.status; error.body = body; throw error; }
    return body || {};
  }
  function authenticated(session) { return Boolean(session && (session.authenticated || session.logged_in || session.csrf)); }
  function setBusy(busy) {
    state.busy = busy;
    for (const node of [initializeButton, accessButton, settingsAccessButton]) node.disabled = busy;
  }
  function chatConfigured() { return Boolean(state.model && state.model.key_configured); }
  function setActiveView(view) {
    if (activeView === "project-tools" && view !== "project-tools") { stopOBSPreviewOnLeave(); invalidateOBSDeploymentView(); }
    if (activeView === "chat" && view !== "chat") { window.clearTimeout(state.chat.poll); state.chat.poll = 0; }
    if (activeView === "works" && view !== "works") { works.controller?.abort(); works.generation++; works.loading = false; }
    activeView = view;
    for (const name of tabs) {
      const tab = $(`#${name}-tab`), selected = name === view;
      $(`#${name}-view`).hidden = !selected;
      tab.classList.toggle("is-active", selected);
      tab.setAttribute("aria-selected", String(selected));
      tab.tabIndex = selected ? 0 : -1;
    }
    if (view === "apps") { loadApps(); scheduleAppLogin(apps); }
    else { clearWechatRelocation(apps); window.clearTimeout(apps.loginTimer); stopDouyinWebLoginPolling(apps); stopDouyinInteractionWork(apps); stopDouyinLiveInspection(apps); }
    if (view === "project-tools") refreshProjectToolsPanel();
    if (view === "works" && state.home?.initialized) void loadWorks();
    renderLiveSafety();
    if (view === "memory") void loadMemoryPage();
    if (view === "settings") { void loadToolGrants(); void loadPersonaDocument(); }
    if (view === "chat" && state.home?.initialized && !document.hidden) { void loadChat(true); void loadRecentMemory(); }
  }
  function newChatView() {
    return { items: [], nextCursor: "", hasMore: false, olderLoaded: false, initialLoaded: false, initialLatestPending: false, busy: false, backgroundPending: false, loading: false, refreshRequested: false, retry: 0, pending: new Map(), failed: new Map(), memoryLinks: new Set(), submittedLinks: new Map(), submittedAttachments: new Map(), submittedOptions: new Map(), submittedScopes: new Map(), draftAppID: "", draftFiles: [], modelChoices: [], link: null, poll: 0 };
  }
  function newAppView() {
    return { loading: false, installing: "", catalog: null, registered: null, personas: new Map(), connections: new Map(), accountStatuses: new Map(), setupBusy: false, provisionKey: "", logins: new Map(), selectedLogin: "", loginTimer: 0, workerDrafts: new Map(), historyDrafts: new Map(), projectDrafts: new Map(), attachmentDrafts: new Map(), autoImagesDrafts: new Map(), stationImageVisionDrafts: new Map(), stationVideoVisionDrafts: new Map(), stationLocalAudioDrafts: new Map(), autoVideosDrafts: new Map(), mediaReplyDrafts: new Map(), groupMuteDrafts: new Map(), groupRuleDrafts: new Map(), workDrafts: new Map(), resumeDrafts: new Map(), editWorker: "",
      wechatRelocation: new Map(),
      wechatSurfDrafts: new Map(),
      wechatSurfShareDrafts: new Map(),
      wechatOwnerDrafts: new Map(),
      wechatMemoryDrafts: new Map(),
      wechatCrossMemoryDrafts: new Map(),
      wechatArchiveDrafts: new Map(),
      douyinWebLogin: { value: null, loaded: false, loading: false, applying: "", error: "", poll: 0, generation: 0, autoAttempt: "" },
      power: { value: null, loaded: false, loading: false, applying: false, error: "" },
      bilibiliPower: { value: null, applying: false },
      douyinLiveClient: { path: "", manual: false, result: null, busy: false, error: "", generation: 0, controller: null },
      bilibiliPublic: null, bilibiliDraft: null, bilibiliSaving: false, bilibiliError: "", bilibiliAuthorization: null, bilibiliAuthorizationError: "", bilibiliAuthorizationSaving: false,
      bilibiliOAuth: { saving: false, authorizeURL: "", expiresAt: "" },
      bilibiliWork: { page: null, cursors: [0], reading: false, readID: 0, pending: new Map(), reconciliation: new Map(), error: "", notice: "", actionError: false },
      douyinWork: { page: null, cursors: [0], reading: false, readID: 0, pending: new Map(), error: "", notice: "", actionError: false },
      douyinActivityTab: "publications",
      douyinInteractions: { page: null, cursors: [0], reading: false, readID: 0, epoch: 0, pending: new Map(), error: "", notice: "", actionError: false } };
  }
  function newWorksView() {
    return { items: [], nextCursor: "", hasMore: false, loading: false, application: "all", status: "active", category: "works", query: "", filterKey: "", generation: 0, controller: null, selected: "", focusedItem: null, focusID: "", selectedIDs: new Set(), batchBusy: false };
  }
  function newProjectToolsView() {
    return { loading: false, applying: "", tools: [], panel: "public", catalogPanel: "public", appToolsLoading: false, agent: { items: [], selected: "", tool: null, run: null, busy: false, loading: false, runner: false, timer: 0, detailRequest: 0 }, aliyunBalance: null, vision: { loading: false, saving: false, generation: 0, server: null, draft: null, apiKey: "", clearKey: false, approved: false, error: "", notice: "" }, comfyDeployment: newDeploymentState(), yueDeployment: newDeploymentState(), obsDeployment: { generation: 0, loading: false, saving: false, readable: false, server: null, archivePath: "", approved: false, needsRefresh: false, error: "", notice: "" }, obsPreview: { loading: false, applying: false, polling: false, starting: false, stopping: false, timer: 0, generation: 0, configured: false, port: 4455, configRevision: 0, active: false, enabled: false, scene: "", observedAt: "", imageURL: "", error: "" } };
  }
  function appElement(tag, text, className = "") {
    const node = document.createElement(tag);
    node.textContent = text;
    if (className) node.className = className;
    return node;
  }
  function appFeedback(text, warn = false) {
    const feedback = $("#apps-feedback");
    feedback.textContent = text;
    feedback.classList.toggle("is-warn", warn);
  }
  function wechatDesktopServiceRow() {
    const row = appElement("section", "", "app-layer");
    row.append(appElement("h5", "微信应用"));
    const power = apps.power;
    const value = power.value;
    if (power.error) row.append(appElement("p", power.error, "app-scope-note"));
    const on = value ? value.enabled === true : desktopControl.enabled;
    const state = power.applying ? "正在切换…" : on ? "已开启" : "已关闭";
    const detail = appElement("div", "", "app-action-row");
    const summary = value && value.connections
      ? `${value.connections} 个已启用连接${value.paused ? `，${value.paused} 个已暂停` : ""}。`
      : on ? "微信应用已开启，账号正在准备。" : "微信应用已关闭，账号与登录资料保留。";
    detail.append(appElement("p", `${state}。${summary}关闭后不再领取消息和执行任务，账号、登录与记忆继续保留，不需要重启工作站。`, "app-scope-note"));
    const button = memoryButton(on ? "关闭微信应用" : "开启微信应用", "button compact secondary", () => {
      if (power.applying) return;
      void setWechatPower(!on);
    });
    button.disabled = power.applying || power.loading;
    detail.append(button);
    row.append(detail);
    if (desktopControl.available) {
      // The native process is a launch-level choice: toggling it restarts the
      // workstation, so it stays out of the everyday switch.
      const advanced = appElement("details", "", "identity-details");
      advanced.append(appElement("summary", "高级：微信原生服务"));
      advanced.append(appElement("p", `当前${desktopControl.enabled ? "已随工作站启动" : "未随工作站启动"}。切换后工作站会重启，账号和资料继续保留；日常开合请使用上方的「微信应用」开关。`, "app-scope-note"));
      const native = memoryButton(desktopControl.enabled ? "停止原生服务" : "启动原生服务", "button compact secondary", () => {
        if (desktopControl.busy || !window.chrome?.webview) return;
        desktopControl = { ...desktopControl, busy: true };
        renderAppConfiguration();
        window.chrome.webview.postMessage({ type: "wechat-service-toggle", enabled: !desktopControl.enabled });
      });
      native.disabled = desktopControl.busy;
      advanced.append(native);
      row.append(advanced);
    }
    return row;
  }
  async function loadWechatPower() {
    const power = apps.power;
    if (power.loading) return;
    power.loading = true;
    try {
      const value = await request("/api/local/apps/wechat/power");
      if (typeof value?.enabled !== "boolean") throw new Error("微信应用状态返回格式无效，请刷新后重试。");
      power.value = value;
      power.loaded = true;
      power.error = "";
    } catch (error) {
      if (appSessionExpired([{ status: "rejected", reason: error }])) return;
      power.loaded = true;
      power.error = error.message || "微信应用状态暂不可读。";
    } finally {
      power.loading = false;
      renderAppConfiguration();
    }
  }
  async function setWechatPower(enabled) {
    const power = apps.power;
    power.applying = true;
    power.error = "";
    renderAppConfiguration();
    try {
      const value = await request("/api/local/apps/wechat/power", { method: "POST", body: JSON.stringify({ enabled }) });
      if (typeof value?.enabled !== "boolean") throw new Error("微信应用状态返回格式无效，请刷新后重试。");
      power.value = value;
      power.loaded = true;
      appFeedback(enabled ? "已开启微信应用。" : "已关闭微信应用，账号与记忆保留。");
    } catch (error) {
      if (appSessionExpired([{ status: "rejected", reason: error }])) return;
      power.error = error.message || "微信应用状态未能保存，请稍后重试。";
    } finally {
      power.applying = false;
      renderAppConfiguration();
    }
  }
  async function setBilibiliPower(enabled) {
    const current = apps, power = current.bilibiliPower;
    if (!power.value || power.applying) return;
    const path = "/api/local/apps/bilibili/power";
    power.applying = true;
    renderApps(false);
    try {
      power.value = await request(path, { method: "POST", body: JSON.stringify({ enabled, revision: power.value.revision }) });
      if (current === apps) appFeedback(enabled ? "哔哩哔哩已启用。" : "哔哩哔哩已暂停，登录资料和任务记录已保留。");
    } catch (error) {
      if (current !== apps || appSessionExpired([{ status: "rejected", reason: error }])) return;
      if (error.status === 409) {
        try { power.value = await request(path); } catch { power.value = null; }
      }
      appFeedback(error.message || "哔哩哔哩应用开关暂不可用。", true);
    } finally {
      power.applying = false;
      if (current === apps) {
        renderApps(false);
        $("#apps-list [data-app-power='bilibili']")?.focus({ preventScroll: true });
      }
    }
  }
  function projectToolsFeedback(text, warn = false) {
    const feedback = $("#project-tools-feedback");
    feedback.textContent = text || "";
    feedback.classList.toggle("is-warn", Boolean(warn));
  }
  function appSessionExpired(results) {
    if (!results.some((result) => result.status === "rejected" && result.reason?.status === 401)) return false;
    state.csrf = "";
    showConnection();
    showMessage("本机连接暂时不可用，请重试。", "warn");
    return true;
  }
  function appRows(result, key) {
    if (result.status !== "fulfilled" || !Array.isArray(result.value[key])) return null;
    return result.value[key].filter((item) => item && typeof item.id === "string" && item.id);
  }
  function componentPreviewNote(record) {
    if (record?.catalog_state === "duplicate") return "多个目录使用同一 ID，请保留一个版本后刷新。";
    const preview = record?.native;
    if (!preview) return "";
    if (!preview.verified) return "独立包校验失败，请检查清单和程序文件。";
    const label = "独立命令行预览 " + preview.version;
    if (!preview.dependencies_ready) return label + " · 待核对依赖";
    const names = (preview.capabilities || []).map((id) => ({ "project.digest": "文件摘要", "server_status": "授权目录", "server_list": "目录列表", "server_read": "分段读取", "server_search": "搜索文件", "server_delete_preview": "预览目录删除", "server_mkdir": "新建目录", "server_write": "新建文件", "server_edit": "修改文件", "server_delete": "可恢复删除", "server_restore": "恢复文件", "server_copy": "复制文件", "server_rename": "重命名", "server_move": ["0.1.14", "0.1.15", "0.1.16", "0.1.17", "0.1.18", "0.1.19", "0.1.20", "0.1.21", "0.1.22", "0.1.23"].includes(preview.version) ? "同卷与跨卷移动" : "同卷移动", "server_windows_process": "隔离执行程序", "server_process_read": "读取进程输出", "server_copy_preview": "预览并复制目录", "tools.list": "列出公共工具", "bilibili.comments": "离线评论浏览" }[id] || id));
    if (["0.1.8", "0.1.9", "0.1.10", "0.1.11", "0.1.12", "0.1.13", "0.1.14", "0.1.15", "0.1.16", "0.1.17", "0.1.18", "0.1.19", "0.1.20", "0.1.21", "0.1.22", "0.1.23"].includes(preview.version) && preview.capabilities?.includes("server_delete")) names.push("永久删除（需单独授权）");
    if (["0.1.11", "0.1.12", "0.1.13", "0.1.14", "0.1.15", "0.1.16", "0.1.17", "0.1.18", "0.1.19", "0.1.20", "0.1.21", "0.1.22", "0.1.23"].includes(preview.version) && preview.capabilities?.includes("server_copy")) names.push("文件复制续传");
    if (["0.1.12", "0.1.13", "0.1.14", "0.1.15", "0.1.16", "0.1.17", "0.1.18", "0.1.19", "0.1.20", "0.1.21", "0.1.22", "0.1.23"].includes(preview.version) && preview.capabilities?.includes("server_copy_preview") && preview.capabilities.includes("server_copy")) names.push("目录复制续传");
    return label + " · " + (names.join("、") || "暂无可用命令");
  }
  function appSourceRow(record, listing) {
    const row = appElement("div", "", "app-layer");
    const detail = appElement("div", "");
    let title = "接入版本状态未知", note = "刷新后可重新检查。";
    if (listing) {
      const bundledVersion = listing.version || "未知";
      const workspaceVersion = listing.installed_version || "待核对";
      if (listing.install_state === "installed") {
        title = "源码副本已安装";
        note = `工作区版本 ${workspaceVersion}。可在家目录的 Connected Apps 中编辑和维护。`;
      } else if (listing.install_state === "conflict") {
        title = "应用目录待整理";
        note = listing.installed_version ? `已有版本 ${listing.installed_version}，请先保留现有修改。` : "家目录已有同名内容，请先保留并整理该目录。";
      } else if (componentPreviewNote(listing)) {
        title = "未安装源码副本";
        note = componentPreviewNote(listing);
      } else if (!listing.source_available) {
        title = "随包源码暂不可用";
        note = "请检查应用发行目录是否完整并与工作站版本配套。";
      } else if (listing.install_state === "not_installed") {
        title = "可安装源码副本";
        note = state.home?.home_access
          ? `随包版本 ${bundledVersion}，安装后可在家目录中编辑。`
          : "请在模型设置中恢复工作空间授权。";
      } else if (listing.install_state === "unavailable") {
        title = "安装状态暂不可读";
        note = "请检查工作空间是否可用。";
      }
    } else if (apps.catalog) {
      title = "暂无可用版本";
      note = "当前发行包没有此应用的接入版本。";
    }
    detail.append(appElement("strong", title), appElement("p", note));
    row.append(appElement("h5", "接入源码"), detail);
    if (listing?.install_state === "installed" && componentPreviewNote(listing)) {
      detail.append(appElement("p", componentPreviewNote(listing), "app-scope-note"));
    } else if (listing?.install_state === "installed" && !listing.source_available) {
      detail.append(appElement("p", "随包源码暂不可用，工作区副本仍保留。", "app-scope-note"));
    }
    if (title === "可安装源码副本" && state.home?.home_access) {
      const busy = apps.installing === record.id;
      const button = appElement("button", busy ? "正在安装…" : "安装源码副本", "button compact primary");
      button.type = "button";
      button.disabled = Boolean(apps.installing) || apps.loading;
      button.addEventListener("click", () => installApp(listing));
      row.append(button);
    }
    return row;
  }
  function appSetupButton(text, action) {
    const button = appElement("button", text, "button compact secondary");
    button.type = "button";
    button.disabled = apps.setupBusy || apps.loading;
    button.addEventListener("click", action);
    return button;
  }
  const appLoginLabels = {
    starting: "正在生成二维码…", awaiting_scan: "请用微信扫描二维码",
    awaiting_approval: "请在微信上确认登录", succeeded: "微信登录已确认",
    expired: "二维码已过期", failed: "微信登录失败", cancelled: "微信登录已取消",
    rejected: "微信登录未获确认", needs_login: "需要重新扫码", challenge_required: "请在手机上核对登录验证",
    approval_required: "请在手机上核对登录验证", needs_review: "请在手机上核对登录验证", unknown: "微信登录状态暂不可读"
  };
  const pendingAppLogin = (op) => op && ["starting", "awaiting_scan", "awaiting_approval"].includes(op.state);
  const appLoginPath = (id) => "/api/apps/wechat/connections/" + encodeURIComponent(id) + "/login";
  const newAppSetupKey = () => crypto.randomUUID().replaceAll("-", "");
  const appSetupPost = (path, key) => request(path, { method: "POST", body: JSON.stringify({ request_id: key }) });

  function renderAppLogin(id, op) {
    const panel = appElement("div", "", "app-login");
    panel.append(appElement("p", appLoginLabels[op.state] || appLoginLabels.unknown));
    if (op.qr_available && op.state === "awaiting_scan") {
      const image = document.createElement("img");
      image.src = appLoginPath(id) + "/" + encodeURIComponent(op.id) + "/qr?generation=" + op.qr_generation;
      image.alt = "微信登录二维码";
      image.addEventListener("error", () => {
        image.remove();
        panel.append(appElement("p", "二维码暂不可读，可重新查看当前登录。"));
      }, { once: true });
      panel.append(image);
    }
    return panel;
  }
  function scheduleAppLogin(current, delay = 2200) {
    window.clearTimeout(current.loginTimer);
    const id = current.selectedLogin, entry = current.logins.get(id);
    if (current !== apps || activeView !== "apps" || document.hidden || !pendingAppLogin(entry?.op)) return;
    current.loginTimer = window.setTimeout(() => pollAppLogin(current, id, entry), delay);
  }
  async function pollAppLogin(current, id, entry) {
    const before = entry.op;
    try {
      const op = await request(appLoginPath(id) + "/" + encodeURIComponent(before.id));
      if (current !== apps || current.selectedLogin !== id || entry.op !== before || op.id !== before.id) return;
      entry.op = op;
      if (op.state !== before.state || op.qr_available !== before.qr_available || op.qr_generation !== before.qr_generation) renderApps();
      if (op.state === "succeeded") await loadApps();
    } catch (error) {
      if (current !== apps || current.selectedLogin !== id || appSessionExpired([{ status: "rejected", reason: error }])) return;
      if (error.status === 404) {
        entry.op = { ...before, state: "unknown", qr_available: false };
        renderApps();
      }
      appFeedback("暂时无法读取微信登录状态，可稍后重新查看。", true);
      scheduleAppLogin(current, 5000);
      return;
    }
    scheduleAppLogin(current);
  }
  async function runAppSetup(id = "") {
    const current = apps;
    if (current.setupBusy || current.loading) return;
    current.setupBusy = true;
    if (id) current.selectedLogin = id;
    appFeedback("");
    renderApps();
    try {
      if (!id) {
        current.provisionKey ||= newAppSetupKey();
        await appSetupPost("/api/apps/wechat/connections", current.provisionKey);
        current.provisionKey = "";
        if (current !== apps) return;
        appFeedback("账号已登记，可以扫码登录。");
        await loadApps();
      } else {
        let entry = current.logins.get(id);
        if (!entry || entry.op && !pendingAppLogin(entry.op)) {
          entry = { key: newAppSetupKey(), op: null };
          current.logins.set(id, entry);
        }
        if (entry.op) {
          await pollAppLogin(current, id, entry);
        } else {
          entry.op = await appSetupPost(appLoginPath(id), entry.key);
          scheduleAppLogin(current);
        }
      }
    } catch (error) {
      if (current === apps && !appSessionExpired([{ status: "rejected", reason: error }])) appFeedback(error.message, true);
    } finally {
      current.setupBusy = false;
      if (current === apps) renderApps();
    }
  }
  const appWorkerLabels = {
    disabled: "Agent 未启动", needs_setup: "Agent 待配置", waiting_login: "Agent 等待登录",
    running: "Agent 运行中", stopping: "Agent 正在停止", paused: "Agent 已暂停", error: "Agent 运行异常",
    account_busy: "另一端正在处理此账号", identity_unverified: "待核对微信身份",
    cutover_blocked: "等待完成启用核对", rollback_frozen: "此连接已为回退停发"
  };
  function clearWechatRelocation(current) {
    for (const entry of current.wechatRelocation.values()) entry.controller?.abort();
    current.wechatRelocation.clear();
  }
  function wechatRelocationPanel(id) {
    const entry = apps.wechatRelocation.get(id);
    const panel = appElement("section", "", "app-relocation");
    panel.setAttribute("aria-label", "微信搬迁核对");
    panel.append(appElement("strong", "微信搬迁待确认"));
    const status = appElement("small", entry?.busy === "confirm" ? "正在保存确认…" : entry?.busy ? "正在核对源站停发和新站登录…" :
      entry?.note || "核对源站停发和新站登录后，再确认是原微信账号。", entry?.error ? "is-warn" : "");
    status.setAttribute("role", "status");
    panel.append(status);
    const actions = appElement("div", "", "app-worker-actions");
    const check = appSetupButton(entry?.digest ? "重新核对" : "核对搬迁状态", () => checkWechatRelocation(id));
    check.disabled ||= Boolean(entry?.busy);
    actions.append(check);
    if (entry?.digest) {
      const input = document.createElement("input");
      input.type = "checkbox";
      const label = appElement("label", "", "switch-row");
      label.append(input, appElement("span", "我已核对，新站登录的是原微信账号"));
      const confirm = appSetupButton("确认搬迁", () => {
        if (input.checked) void checkWechatRelocation(id, entry.digest);
      });
      confirm.disabled = true;
      input.addEventListener("change", () => { confirm.disabled = !input.checked || apps.loading || apps.setupBusy; });
      actions.append(label, confirm);
    }
    panel.append(actions);
    return panel;
  }
  function relocationReason(result, fallback = "暂时无法完成搬迁核对，请稍后重试。") {
    return typeof result?.reason === "string" && result.reason.trim() ? result.reason.trim().slice(0, 280) : fallback;
  }
  async function checkWechatRelocation(id, digest = "") {
    const current = apps;
    if (current.wechatRelocation.get(id)?.busy || current.setupBusy || current.loading) return;
    const entry = { busy: digest ? "confirm" : "read", controller: new AbortController(), digest: "" };
    current.wechatRelocation.set(id, entry);
    const visible = () => current === apps && activeView === "apps" && $("#app-configuration").open &&
      appAccountVisible("wechat") && current.wechatRelocation.get(id) === entry;
    const path = "/api/apps/wechat/connections/" + encodeURIComponent(id) + "/legacy-import/relocation/readiness";
    renderApps();
    try {
      const options = { signal: entry.controller.signal };
      if (digest) Object.assign(options, { method: "POST", body: JSON.stringify({ digest, same_identity: true }) });
      const result = await request(path, options);
      if (!visible()) return;
      if (result.state === "confirmed" && result.frozen === false) {
        entry.note = "微信搬迁已确认，Agent 仍暂停。";
        appFeedback(entry.note);
        await loadApps();
      } else if (!digest && result.state === "owner_identity_check" && result.frozen === true && result.source_fence === "verified" &&
                 result.native_login === "online" && typeof result.digest === "string" && /^[0-9a-f]{64}$/.test(result.digest)) {
        entry.digest = result.digest;
        entry.note = "源站已停发，新站微信已在线。请核对实际账号。";
      } else {
        entry.note = relocationReason(result);
        entry.error = true;
      }
    } catch (error) {
      if (!visible() || appSessionExpired([{ status: "rejected", reason: error }])) return;
      entry.note = relocationReason(error.body, error.message);
      entry.error = true;
    } finally {
      if (visible()) {
        entry.busy = "";
        entry.controller = null;
        renderApps();
      }
    }
  }
  function appWorkerControls(id, status) {
    const panel = appElement("div", "", "app-worker");
    const buttons = appElement("div", "", "app-worker-actions");
    const running = ["running", "waiting_login", "stopping", "cutover_blocked"].includes(status.worker);
    const edit = appSetupButton(apps.editWorker === id ? "收起回复范围" : "设置回复范围", () => {
      apps.editWorker = apps.editWorker === id ? "" : id;
      renderApps();
    });
    const label = status.worker_blocker === "relocation_confirmation_required" ? "Agent 暂停处理" : appWorkerLabels[status.worker];
    buttons.append(appElement("small", label), edit);
    const toggle = appSetupButton(running ? "暂停 Agent" : "启动 Agent",
      () => runWorkerAction(id, "POST", "lifecycle", { action: running ? "stop" : "start" }));
    toggle.disabled ||= ["stopping", "rollback_frozen"].includes(status.worker) || !running && !status.configured_policy?.conversation_enabled;
    if (["import_receipt_path_changed", "relocation_confirmation_required"].includes(status.worker_blocker) && !running) toggle.disabled = true;
    buttons.append(toggle);
    panel.append(buttons);
    if (status.worker === "account_busy") {
      panel.append(appElement("small", "请先暂停另一端的 Agent，再在这里启动。"));
    } else if (status.worker === "identity_unverified") {
      panel.append(appElement("small", "请核对当前登录的微信账号和原生服务版本，再启动 Agent。"));
    }
    if (status.worker_blocker === "relocation_confirmation_required") {
      panel.append(wechatRelocationPanel(id));
    } else if (status.worker_blocker === "import_receipt_path_changed") {
      panel.append(appElement("small", "微信档案搬迁后待核验。请在新目录重新核对原生导入回执，并保留旧站停发记录。"));
    }
    // Video-channel parsing is a WeChat capability. Media understanding is a
    // shared Project Tools capability and is configured once there.
    panel.append(contactDirectoryControls(id), groupDirectoryControls(id), deliveryRecords(id), stationToolControls(id, false));
    if (apps.editWorker !== id) return panel;
    const field = document.createElement("textarea");
    field.rows = 3;
    field.placeholder = "filehelper，或微信用户 / 群 ID";
    field.setAttribute("aria-label", "回复会话 ID");
    field.value = apps.workerDrafts.get(id) ?? (status.configured_policy?.reply_threads || []).join("\n");
    field.addEventListener("input", () => apps.workerDrafts.set(id, field.value));
    const history = document.createElement("textarea");
    history.rows = 2;
    history.placeholder = "可留空，或填写已允许回复的会话 ID";
    history.setAttribute("aria-label", "历史与成员读取会话 ID");
    history.value = apps.historyDrafts.get(id) ?? (status.configured_policy?.history_threads || []).join("\n");
    history.addEventListener("input", () => apps.historyDrafts.set(id, history.value));
    const projectFiles = document.createElement("details");
    const projectDraft = apps.projectDrafts.get(id) || {};
    projectFiles.append(appElement("summary", "项目文件授权（默认关闭）"),
      appElement("p", "需先绑定微信本人，开启家目录和文件权限。使用独立项目工具时，请在「项目目录授权」勾选微信并批准。仅本人在允许回复的会话中直接发起请求时生效。每个会话使用独立目录，群内答复对群成员可见。"),
      appElement("p", "清空读取列表会同时撤销对应写入和账号读取。保存变更后需重新启用接收。"));
    const projectField = (key, title, hint) => {
      const input = document.createElement("textarea");
      input.rows = 2;
      input.placeholder = hint;
      input.setAttribute("aria-label", title);
      input.value = projectDraft[key] ?? (status.configured_policy?.[key] || []).join("\n");
      input.addEventListener("input", () => {
        projectDraft[key] = input.value;
        apps.projectDrafts.set(id, projectDraft);
      });
      projectFiles.append(appElement("p", title), input);
      return input;
    };
    const projectRead = projectField("project_read_threads", "读取本会话项目文件", "填允许回复的会话 ID");
    const projectWrite = projectField("project_write_threads", "写入本会话项目文件", "填已允许项目读取的会话 ID");
    const projectAccount = projectField("project_account_threads", "只读此账号下所有会话的项目文件", "仅填已允许项目读取的本人私聊 ID");
    projectFiles.append(appElement("p", "账号只读可让本人在私聊中查找其他会话的项目文件。群聊不能使用。写入、回收和恢复仅限本会话，即使本人私聊已获写入权限也无法修改其他会话的文件。"));
    const attachments = document.createElement("textarea");
    attachments.rows = 2;
    attachments.placeholder = "可留空，或填写上方已允许回复的会话 ID";
    attachments.setAttribute("aria-label", "附件读取会话 ID");
    attachments.value = apps.attachmentDrafts.get(id) ?? (status.configured_policy?.attachment_threads || []).join("\n");
    attachments.addEventListener("input", () => apps.attachmentDrafts.set(id, attachments.value));
    const autoImages = document.createElement("input");
    autoImages.type = "checkbox";
    autoImages.checked = apps.autoImagesDrafts.get(id) ?? (status.configured_policy?.auto_observe_images === true);
    autoImages.setAttribute("aria-label", "自动读图");
    autoImages.addEventListener("change", () => apps.autoImagesDrafts.set(id, autoImages.checked));
    const autoImagesLabel = appElement("label", "", "switch-row");
    const autoImagesCopy = appElement("span");
    autoImagesCopy.append(appElement("strong", "自动读图"), appElement("small", "自动观察获准会话中符合回复条件的新图片。"));
    autoImagesLabel.append(autoImages, autoImagesCopy);
    const autoVideos = document.createElement("input");
    autoVideos.type = "checkbox";
    autoVideos.checked = apps.autoVideosDrafts.get(id) ?? (status.configured_policy?.auto_observe_videos === true);
    autoVideos.setAttribute("aria-label", "自动读视频");
    autoVideos.addEventListener("change", () => apps.autoVideosDrafts.set(id, autoVideos.checked));
    const autoVideosLabel = appElement("label", "", "switch-row");
    const autoVideosCopy = appElement("span");
    autoVideosCopy.append(appElement("strong", "自动读视频"), appElement("small", "自动观察获准会话中符合回复条件的新视频。"));
    autoVideosLabel.append(autoVideos, autoVideosCopy);
    const mediaReplies = document.createElement("textarea");
    mediaReplies.rows = 2;
    mediaReplies.placeholder = "可留空，或填入已允许读取附件的会话 ID";
    mediaReplies.setAttribute("aria-label", "附件回复会话 ID");
    mediaReplies.value = apps.mediaReplyDrafts.get(id) ?? (status.configured_policy?.media_reply_threads || []).join("\n");
    mediaReplies.addEventListener("input", () => apps.mediaReplyDrafts.set(id, mediaReplies.value));
    const contactRead = document.createElement("input");
    contactRead.type = "checkbox";
    contactRead.checked = Boolean(status.configured_policy?.contact_read);
    contactRead.setAttribute("aria-label", "允许大肥鱼在本地聊天中查阅此通讯录");
    const contactReadLabel = appElement("label", "", "switch-row");
    const contactReadCopy = appElement("span");
    contactReadCopy.append(appElement("strong", "允许大肥鱼在本地聊天中查阅此通讯录"),
      appElement("small", "主人可在应用页直接查看。大肥鱼查询时，所读资料会提供给当前聊天模型。"));
    contactReadLabel.append(contactRead, contactReadCopy);
    const groupMutes = document.createElement("textarea");
    groupMutes.rows = 2;
    groupMutes.placeholder = "每行一个群 ID；留空会撤销授权";
    groupMutes.setAttribute("aria-label", "Agent 免打扰群 ID");
    groupMutes.value = apps.groupMuteDrafts.get(id) ?? (status.configured_policy?.group_mute_threads || []).join("\n");
    groupMutes.addEventListener("input", () => apps.groupMuteDrafts.set(id, groupMutes.value));
    const groupRules = appElement("div", "", "group-rule-settings");
    const normalizeReplySettings = (settings) => {
      if (!settings || typeof settings !== "object" || Array.isArray(settings)) return undefined;
      return {
        mode: ["all", "social"].includes(settings.mode) ? settings.mode : "mention",
        prefix: typeof settings.prefix === "string" ? settings.prefix : "",
        persona: typeof settings.persona === "string" ? settings.persona : "",
        force_reply_when_mentioned: settings.force_reply_when_mentioned === true,
        mention_context_each_side: Number.isInteger(settings.mention_context_each_side) ? settings.mention_context_each_side : 5
      };
    };
    const configuredRules = new Map((status.configured_policy?.group_rules || [])
      .filter((rule) => rule && typeof rule.thread_id === "string")
      .map((rule) => [rule.thread_id, {
        note: String(rule.note || ""),
        summarize_shares: Boolean(rule.summarize_shares),
        reply_settings: normalizeReplySettings(rule.reply_settings)
      }]));
    const readGroupRule = (threadID) => apps.groupRuleDrafts.get(id)?.get(threadID) || configuredRules.get(threadID) || { note: "", summarize_shares: false };
    const updateGroupRule = (threadID, patch) => {
      let drafts = apps.groupRuleDrafts.get(id);
      if (!drafts) {
        drafts = new Map();
        apps.groupRuleDrafts.set(id, drafts);
      }
      drafts.set(threadID, { ...readGroupRule(threadID), ...patch });
    };
    const replyGroups = () => field.value.split(/[\s，,]+/u).filter((threadID) => threadID.endsWith("@chatroom"));
    const renderGroupRules = () => {
      const groups = replyGroups();
      groupRules.replaceChildren(appElement("strong", "群聊偏好"));
      if (!groups.length) {
        groupRules.append(appElement("small", "在回复范围中加入群聊后，可为该群写备注或开启分享总结。"));
        return;
      }
      for (const threadID of groups) {
        const value = readGroupRule(threadID);
        const row = appElement("div", "", "group-rule-row");
        const note = document.createElement("input");
        note.value = value.note;
        note.placeholder = "本群偏好（可选）";
        note.setAttribute("aria-label", threadID + " 群聊备注");
        note.addEventListener("input", () => updateGroupRule(threadID, { note: note.value }));
        const summarize = document.createElement("input");
        summarize.type = "checkbox";
        summarize.checked = value.summarize_shares;
        summarize.disabled = !attachmentThreadIDs().includes(threadID);
        summarize.setAttribute("aria-label", threadID + " 自动总结视频号分享");
        summarize.addEventListener("change", () => updateGroupRule(threadID, { summarize_shares: summarize.checked }));
        const summarizeLabel = appElement("label", "", "switch-row");
        summarizeLabel.append(summarize, appElement("span", "收到视频号分享时自动总结"));
        row.append(appElement("small", threadID), note, summarizeLabel);
        if (summarize.disabled) row.append(appElement("small", "需先在“附件读取会话”中授权本群读取视频号；不会自动开启。"));
        const advanced = document.createElement("details");
        advanced.className = "group-rule-advanced";
        advanced.append(appElement("summary", "触发方式与角色（可选）"));
        const settings = value.reply_settings;
        const effective = settings || { mode: "mention", prefix: "", persona: "", force_reply_when_mentioned: false, mention_context_each_side: 5 };
        const fields = appElement("div", "", "details-grid");
        const mode = document.createElement("select");
        mode.setAttribute("aria-label", threadID + " 群聊触发方式");
        for (const [optionValue, optionText] of [["mention", "仅@回复"], ["all", "回复全部"], ["social", "自主接话"]]) {
          const option = document.createElement("option");
          option.value = optionValue;
          option.textContent = optionText;
          mode.append(option);
        }
        mode.value = effective.mode;
        const mentionContext = document.createElement("input");
        mentionContext.type = "number";
        mentionContext.min = "0";
        mentionContext.max = "200";
        mentionContext.step = "1";
        mentionContext.required = true;
        mentionContext.value = String(effective.mention_context_each_side);
        mentionContext.setAttribute("aria-label", threadID + " 被提及时上下文前后各 N 条");
        const mentionContextLabel = appElement("label", "被提及时上下文：前后各 N 条");
        mentionContextLabel.append(mentionContext);
        const syncMentionContext = () => { mentionContextLabel.hidden = mode.value !== "mention"; };
        syncMentionContext();
        const prefix = document.createElement("input");
        prefix.value = effective.prefix;
        prefix.placeholder = "可选触发前缀，保留末尾空格";
        prefix.setAttribute("aria-label", threadID + " 群聊触发前缀");
        const persona = document.createElement("textarea");
        persona.rows = 2;
        persona.value = effective.persona;
        persona.placeholder = "本群补充设定（可选）";
        persona.setAttribute("aria-label", threadID + " 群聊角色补充设定");
        const force = document.createElement("input");
        force.type = "checkbox";
        force.checked = effective.force_reply_when_mentioned;
        force.setAttribute("aria-label", threadID + " 被提及时强制回复");
        const writeSettings = () => updateGroupRule(threadID, { reply_settings: {
          mode: ["all", "social"].includes(mode.value) ? mode.value : "mention",
          prefix: prefix.value,
          persona: persona.value,
          force_reply_when_mentioned: force.checked,
          mention_context_each_side: mentionContext.validity.valid && mentionContext.value !== "" ? Number(mentionContext.value) :
            (readGroupRule(threadID).reply_settings?.mention_context_each_side ?? effective.mention_context_each_side)
        } });
        mode.addEventListener("change", () => { syncMentionContext(); writeSettings(); });
        mentionContext.addEventListener("input", writeSettings);
        prefix.addEventListener("input", writeSettings);
        persona.addEventListener("input", writeSettings);
        force.addEventListener("change", writeSettings);
        const modeLabel = appElement("label", "回复触发方式");
        modeLabel.append(mode);
        const prefixLabel = appElement("label", "触发前缀");
        prefixLabel.append(prefix);
        const personaLabel = appElement("label", "本群补充设定");
        personaLabel.append(persona);
        const forceLabel = appElement("label", "", "switch-row");
        forceLabel.append(force, appElement("span", "被提及时强制回复"));
        fields.append(modeLabel, mentionContextLabel, prefixLabel, personaLabel, forceLabel);
        if (settings) {
          const reset = appSetupButton("恢复默认触发方式", () => {
            updateGroupRule(threadID, { reply_settings: { mode: "mention", mention_context_each_side: 5 } });
            renderGroupRules();
          });
          fields.append(reset);
        }
        advanced.append(fields);
        row.append(advanced);
        groupRules.append(row);
      }
    };
    const attachmentThreadIDs = () => attachments.value.split(/[\s，,]+/u).filter(Boolean);
    const syncObservationOptions = () => {
      const noAttachmentScope = attachmentThreadIDs().length === 0;
      autoImages.disabled = noAttachmentScope;
      autoVideos.disabled = noAttachmentScope;
    };
    field.addEventListener("input", renderGroupRules);
    attachments.addEventListener("input", renderGroupRules);
    attachments.addEventListener("input", syncObservationOptions);
    renderGroupRules();
    syncObservationOptions();
    const save = appSetupButton("保存回复范围", () => {
      for (const input of groupRules.querySelectorAll('input[type="number"]')) {
        if (!input.closest("label")?.hidden && !input.reportValidity()) return;
      }
      const reply_threads = field.value.split(/[\s，,]+/u).filter(Boolean);
      const projectThreads = (field, parent, key) => {
        const previous = status.configured_policy?.[key] || [];
        return field.value.split(/[\s，,]+/u).filter((thread) => thread && (parent.includes(thread) || !previous.includes(thread)));
      };
      const project_read_threads = projectThreads(projectRead, reply_threads, "project_read_threads");
      const project_write_threads = projectThreads(projectWrite, project_read_threads, "project_write_threads");
      const project_account_threads = projectThreads(projectAccount, project_read_threads, "project_account_threads");
      const history_threads = history.value.split(/[\s，,]+/u).filter(Boolean);
      const attachment_threads = attachmentThreadIDs();
      const revokedAttachmentThreads = new Set((status.configured_policy?.attachment_threads || []).filter((threadID) => !attachment_threads.includes(threadID)));
      const media_reply_threads = mediaReplies.value.split(/[\s，,]+/u).filter((threadID) => threadID && !revokedAttachmentThreads.has(threadID));
      const group_mute_threads = groupMutes.value.split(/[\s，,]+/u).filter(Boolean);
      const group_rules = reply_threads.filter((threadID) => threadID.endsWith("@chatroom")).map((thread_id) => {
        const rule = readGroupRule(thread_id);
        const payload = { thread_id, note: rule.note.trim(), summarize_shares: Boolean(rule.summarize_shares) && attachment_threads.includes(thread_id) };
        if (rule.reply_settings !== undefined) payload.reply_settings = rule.reply_settings;
        return payload;
      });
      // Media providers are configured once in Project Tools. Once a WeChat
      // attachment scope is authorized, the worker automatically uses the
      // available shared image/video/audio capabilities.
      runWorkerAction(id, "PUT", "policy", { reply_threads, history_threads, project_read_threads, project_write_threads, project_account_threads, attachment_threads, station_image_vision: attachment_threads.length > 0, auto_observe_images: attachment_threads.length > 0 && autoImages.checked, auto_observe_videos: attachment_threads.length > 0 && autoVideos.checked, station_video_vision: attachment_threads.length > 0, station_local_audio: attachment_threads.length > 0, media_reply_threads, contact_read: contactRead.checked, group_mute_threads, group_rules });
    });
    panel.append(appElement("p", "每行一个会话 ID。群聊默认在被提及时回复。图片、视频和语音处理由项目工具统一提供，授权附件读取后自动使用可用能力。"), field,
      appElement("p", "历史消息与群成员须单独授权；大肥鱼仅能读取当前所在会话。"), history, projectFiles,
      appElement("p", "附件读取须在回复范围内单独开启，原件保存在宿主私有目录。"), attachments, autoImagesLabel, autoVideosLabel,
      groupRules,
      appElement("p", "附件回复须单独授权，只能把附件发回原会话。撤销附件读取时同时撤销附件回复。"), mediaReplies,
      contactReadLabel,
      appElement("p", "仅允许大肥鱼在本地聊天中设置这些群的免打扰或取消免打扰；微信群聊与私聊中的 Agent 不会获得此项权限。"), groupMutes,
      save, workGrantControls(id));
    return panel;
  }
  function contactDirectoryControls(id) {
    const panel = appElement("details", "", "identity-details contact-directory");
    panel.append(appElement("summary", "通讯录"));
    const form = appElement("form", "", "details-grid");
    const search = document.createElement("input");
    search.placeholder = "昵称或微信 ID";
    search.setAttribute("aria-label", "搜索联系人");
    const limit = document.createElement("input");
    limit.type = "number";
    limit.min = "1";
    limit.step = "1";
    limit.value = "50";
    limit.required = true;
    limit.setAttribute("aria-label", "联系人每页数量");
    const searchLabel = appElement("label", "搜索联系人");
    searchLabel.append(search);
    const limitLabel = appElement("label", "每页数量");
    limitLabel.append(limit);
    form.append(searchLabel, limitLabel);
    const actions = appElement("div", "", "app-worker-actions");
    const query = appSetupButton("查询联系人");
    query.type = "submit";
    const next = appSetupButton("下一页", () => load(false));
    next.disabled = true;
    actions.append(query, next);
    form.append(actions);
    const note = appElement("small", "本页仅显示当前微信连接的联系人目录。");
    const records = appElement("div", "", "work-records");
    panel.append(form, note, records);
    let cursor = "", hasNext = false, busy = false, appliedSearch = "", appliedLimit = 50;
    async function load(reset) {
      if (busy) return;
      const searchValue = reset ? search.value.trim() : appliedSearch;
      const limitValue = reset ? limit.valueAsNumber : appliedLimit;
      if (!Number.isSafeInteger(limitValue) || limitValue < 1) {
        appFeedback("每页数量须为正整数。", true);
        return;
      }
      const requestCursor = reset ? "" : cursor;
      busy = true;
      query.disabled = next.disabled = true;
      try {
        const params = new URLSearchParams({ search: searchValue, limit: String(limitValue) });
        if (requestCursor) params.set("cursor", requestCursor);
        const result = await request("/api/apps/wechat/connections/" + encodeURIComponent(id) + "/contacts?" + params.toString());
        if (reset) { appliedSearch = searchValue; appliedLimit = limitValue; }
        records.replaceChildren();
        const items = result.items || [];
        for (const item of items) {
          records.append(appElement("div", (item.display_name || "未命名联系人") + " · " + item.id, "work-record"));
        }
        if (!records.children.length) records.append(appElement("small", "没有匹配的联系人。"));
        cursor = result.next_cursor || "";
        hasNext = Boolean(result.has_more && cursor);
        next.disabled = !hasNext;
        const effectiveLimit = Number.isInteger(result.effective_limit) && result.effective_limit > 0 ? result.effective_limit : limitValue;
        note.textContent = (result.coverage || "已读取当前可见联系人。") + " · 本页 " + items.length + " 条，每页最多 " + effectiveLimit + " 条" + (result.limit_reason ? " · " + result.limit_reason : "");
      } catch (error) {
        appFeedback(error.message, true);
      } finally {
        busy = false;
        query.disabled = false;
        next.disabled = !hasNext;
      }
    }
    form.addEventListener("submit", (event) => { event.preventDefault(); load(true); });
    return panel;
  }
  function groupDirectoryControls(id) {
    const panel = appElement("details", "", "identity-details group-directory");
    panel.append(appElement("summary", "群聊"));
    const form = appElement("form", "", "details-grid");
    const search = document.createElement("input");
    search.placeholder = "群名或群 ID";
    search.setAttribute("aria-label", "搜索群聊");
    const limit = document.createElement("input");
    limit.type = "number";
    limit.min = "1";
    limit.step = "1";
    limit.value = "50";
    limit.required = true;
    limit.setAttribute("aria-label", "群聊每页数量");
    const searchLabel = appElement("label", "搜索群聊");
    searchLabel.append(search);
    const limitLabel = appElement("label", "每页数量");
    limitLabel.append(limit);
    form.append(searchLabel, limitLabel);
    const actions = appElement("div", "", "app-worker-actions");
    const query = appSetupButton("查询群聊");
    query.type = "submit";
    const next = appSetupButton("下一页", () => load(false));
    next.disabled = true;
    actions.append(query, next);
    form.append(actions);
    const note = appElement("small", "本页仅显示当前微信连接可管理的群聊。");
    const records = appElement("div", "", "work-records");
    const control = appElement("div", "", "details-grid");
    control.hidden = true;
    panel.append(form, note, records, control);
    let cursor = "", hasNext = false, busy = false, appliedSearch = "", appliedLimit = 50;
    let selected = null, notification = null, profile = null, selectedAction = null, renameDraft = null, myNameDraft = null, controlBusy = false, needsRefresh = false, renameNeedsRefresh = false, myNameNeedsRefresh = false;
    const base = "/api/apps/wechat/connections/" + encodeURIComponent(id);
    function receiptLabel(operation) {
      if (!operation || !operation.state) return "尚无操作记录";
      if (["succeeded", "confirmed", "completed"].includes(operation.state)) return "已确认完成";
      if (["submitted_pending", "pending", "running"].includes(operation.state)) return "已提交，等待微信确认";
      if (["submission_unknown", "unknown"].includes(operation.state)) return "提交结果待核对";
      if (["cancelled", "canceled"].includes(operation.state)) return "操作已取消";
      if (["failed", "rejected"].includes(operation.state)) return "操作未完成";
      return "状态待核对";
    }
    function isOutstanding(operation) {
      return Boolean(operation && ["submitted_pending", "pending", "running", "submission_unknown", "unknown"].includes(operation.state));
    }
    function renderControl() {
      control.replaceChildren();
      if (!selected) { control.hidden = true; return; }
      control.hidden = false;
      control.append(appElement("strong", selected.display_name || "未命名群聊"), appElement("small", selected.id));
      const mutedKnown = typeof notification?.muted === "boolean";
      const coverage = notification?.coverage === "cached" ? "（来自本机缓存）" : "";
      control.append(appElement("small", mutedKnown
        ? (notification.muted ? "当前为免打扰" : "当前为正常提醒") + coverage
        : "当前免打扰状态未取得，可刷新后再决定。"));
      const operation = notification?.operation || null;
      if (operation) control.append(appElement("small", receiptLabel(operation) + (operation.operation_id ? " · 操作 " + operation.operation_id : "")));
      const refresh = appSetupButton(controlBusy ? "正在刷新…" : "刷新状态", () => loadNotification());
      refresh.disabled ||= controlBusy;
      control.append(refresh);
      if (needsRefresh) {
        control.append(appElement("small", "免打扰操作暂不可确认，请先刷新状态；不会自动重复提交。"));
      } else if (notification?.can_change !== true) {
        control.append(appElement("small", "当前连接不能修改这个群的免打扰；仍可刷新查看已有操作回执。"));
      } else if (isOutstanding(operation)) {
        control.append(appElement("small", "这项免打扰操作仍在核对中；刷新只查询状态，不会重复提交。"));
      } else {
        const choices = appElement("div", "", "app-worker-actions");
        const mute = appSetupButton("设为免打扰", () => { selectedAction = true; renderControl(); });
        const unmute = appSetupButton("取消免打扰", () => { selectedAction = false; renderControl(); });
        mute.disabled ||= controlBusy;
        unmute.disabled ||= controlBusy;
        choices.append(mute, unmute);
        control.append(choices);
        if (typeof selectedAction === "boolean") {
          const confirmation = appElement("div", "", "app-worker-actions");
          confirmation.append(appElement("small", `将“${selected.display_name || selected.id}”${selectedAction ? "设为免打扰" : "取消免打扰"}。`));
          const confirm = appSetupButton("确认提交", () => submitAction());
          const cancel = appSetupButton("取消", () => { selectedAction = null; renderControl(); });
          confirm.disabled ||= controlBusy;
          cancel.disabled ||= controlBusy;
          confirmation.append(confirm, cancel);
          control.append(confirmation);
        }
      }
      const renameOperation = profile?.operation || null;
      const myNameOperation = profile?.my_name_operation || null;
      if (!profile || !(profile.can_rename === true || renameOperation || profile.can_set_my_name === true || myNameOperation)) return;
      const profileSection = appElement("div", "", "details-grid");
      const refreshProfile = appSetupButton(controlBusy ? "正在刷新…" : "刷新群资料", () => loadProfile());
      refreshProfile.disabled ||= controlBusy;
      profileSection.append(refreshProfile);
      function appendTextAction(options) {
        const section = appElement("div", "", "details-grid");
        section.append(appElement("strong", options.title), appElement("small", options.currentLabel));
        if (options.operation) section.append(appElement("small", receiptLabel(options.operation) + (options.operation.operation_id ? " · 操作 " + options.operation.operation_id : "")));
        if (options.needsRefresh()) {
          section.append(appElement("small", options.retryMessage));
        } else if (isOutstanding(options.operation)) {
          section.append(appElement("small", options.pendingMessage));
        } else if (options.canChange === true) {
          const start = appSetupButton(options.startLabel, () => { options.setDraft(options.currentValue); renderControl(); });
          start.disabled ||= controlBusy;
          section.append(start);
          if (options.draft() !== null) {
            const input = document.createElement("input");
            input.value = options.draft();
            input.setAttribute("aria-label", options.inputLabel);
            const confirmation = appElement("div", "", "app-worker-actions");
            const confirmationCopy = appElement("small", options.confirmation(input.value));
            input.addEventListener("input", () => {
              options.setDraft(input.value);
              confirmationCopy.textContent = options.confirmation(input.value);
            });
            confirmation.append(input, confirmationCopy);
            const confirm = appSetupButton(options.confirmLabel, () => options.submit());
            const cancel = appSetupButton(options.cancelLabel, () => { options.setDraft(null); renderControl(); });
            confirm.disabled ||= controlBusy;
            cancel.disabled ||= controlBusy;
            confirmation.append(confirm, cancel);
            section.append(confirmation);
          }
        } else {
          section.append(appElement("small", options.unavailableMessage));
        }
        profileSection.append(section);
      }
      const name = typeof profile.name === "string" ? profile.name : "";
      appendTextAction({
        title: "群名称", currentValue: name,
        currentLabel: (name || "群名称尚未取得") + (name && profile.coverage === "cached" ? "（来自本机缓存）" : ""),
        operation: renameOperation, canChange: profile.can_rename, draft: () => renameDraft, setDraft: (value) => { renameDraft = value; },
        needsRefresh: () => renameNeedsRefresh, retryMessage: "改名结果暂不可确认，请先刷新群资料；不会自动重复提交。",
        pendingMessage: "这次改名仍在核对中；刷新只查询原操作，不会重复提交。",
        startLabel: "修改群名称", inputLabel: "新的群名称", confirmLabel: "确认改名", cancelLabel: "取消改名",
        confirmation: (value) => `将“${selected.display_name || selected.id}”改为“${value || "新名称"}”。`,
        unavailableMessage: "当前连接不能修改这个群名称；仍可刷新查看已有操作回执。", submit: () => submitRename()
      });
      const hasMyName = Object.prototype.hasOwnProperty.call(profile, "my_display_name");
      const myName = typeof profile.my_display_name === "string" ? profile.my_display_name : "";
      appendTextAction({
        title: "我的群昵称", currentValue: myName,
        currentLabel: hasMyName ? ((myName || "未设置") + (profile.coverage === "cached" ? "（来自本机缓存）" : "")) : "群昵称尚未取得",
        operation: myNameOperation, canChange: profile.can_set_my_name, draft: () => myNameDraft, setDraft: (value) => { myNameDraft = value; },
        needsRefresh: () => myNameNeedsRefresh, retryMessage: "群昵称修改结果暂不可确认，请先刷新群资料；不会自动重复提交。",
        pendingMessage: "这次群昵称修改仍在核对中；刷新只查询原操作，不会重复提交。",
        startLabel: "修改我的群昵称", inputLabel: "新的群昵称", confirmLabel: "确认修改昵称", cancelLabel: "取消修改昵称",
        confirmation: (value) => value === "" ? `将“${selected.display_name || selected.id}”中的我的群昵称清空。` : `将“${selected.display_name || selected.id}”中的我的群昵称改为“${value}”。`,
        unavailableMessage: "当前连接不能修改我的群昵称；仍可刷新查看已有操作回执。", submit: () => submitMyName()
      });
      control.append(profileSection);
    }
    async function loadNotification() {
      if (!selected || controlBusy) return;
      controlBusy = true;
      renderControl();
      try {
        notification = await request(base + "/groups/" + encodeURIComponent(selected.id) + "/notification");
        selectedAction = null;
        needsRefresh = false;
      } catch (error) {
        appFeedback(error.message, true);
      } finally {
        controlBusy = false;
        renderControl();
      }
    }
    async function loadProfile() {
      if (!selected || controlBusy) return;
      controlBusy = true;
      renderControl();
      try {
        profile = await request(base + "/groups/" + encodeURIComponent(selected.id) + "/profile");
        renameDraft = null;
        renameNeedsRefresh = false;
        myNameDraft = null;
        myNameNeedsRefresh = false;
      } catch (error) {
        appFeedback(error.message, true);
      } finally {
        controlBusy = false;
        renderControl();
      }
    }
    async function selectGroup(item) {
      if (controlBusy) return;
      selected = item;
      notification = null;
      profile = null;
      selectedAction = null;
      renameDraft = null;
      myNameDraft = null;
      needsRefresh = false;
      renameNeedsRefresh = false;
      myNameNeedsRefresh = false;
      renderControl();
      await loadNotification();
      await loadProfile();
    }
    async function submitAction() {
      if (!selected || typeof selectedAction !== "boolean" || controlBusy) return;
      controlBusy = true;
      renderControl();
      try {
        const receipt = await request(base + "/group-actions", { method: "POST", body: JSON.stringify({
          group_id: selected.id, muted: selectedAction, request_key: crypto.randomUUID()
        }) });
        notification = { ...(notification || {}), operation: receipt };
        selectedAction = null;
      } catch (error) {
        selectedAction = null;
        needsRefresh = true;
        appFeedback(error.message, true);
      } finally {
        controlBusy = false;
        renderControl();
      }
    }
    async function submitRename() {
      if (!selected || controlBusy) return;
      const name = renameDraft || "";
      if (!name.trim() || new TextEncoder().encode(name).length > 512 || /\p{Cc}/u.test(name)) {
        appFeedback("新群名称须非空、最多 512 UTF-8 字节，且不能含控制字符。", true);
        return;
      }
      controlBusy = true;
      renderControl();
      try {
        const receipt = await request(base + "/group-actions", { method: "POST", body: JSON.stringify({
          action: "rename", group_id: selected.id, name, request_key: crypto.randomUUID()
        }) });
        profile = { ...(profile || {}), operation: receipt };
        renameDraft = null;
      } catch (error) {
        renameDraft = null;
        renameNeedsRefresh = true;
        appFeedback(error.message, true);
      } finally {
        controlBusy = false;
        renderControl();
      }
    }
    async function submitMyName() {
      if (!selected || controlBusy) return;
      const name = myNameDraft === null ? "" : myNameDraft;
      if (new TextEncoder().encode(name).length > 512 || /\p{Cc}/u.test(name)) {
        appFeedback("群昵称最多 512 UTF-8 字节，且不能含控制字符。", true);
        return;
      }
      controlBusy = true;
      renderControl();
      try {
        const receipt = await request(base + "/group-actions", { method: "POST", body: JSON.stringify({
          action: "my_name", group_id: selected.id, name, request_key: crypto.randomUUID()
        }) });
        profile = { ...(profile || {}), my_name_operation: receipt };
        myNameDraft = null;
      } catch (error) {
        myNameDraft = null;
        myNameNeedsRefresh = true;
        appFeedback(error.message, true);
      } finally {
        controlBusy = false;
        renderControl();
      }
    }
    async function load(reset) {
      if (busy) return;
      const searchValue = reset ? search.value.trim() : appliedSearch;
      const limitValue = reset ? limit.valueAsNumber : appliedLimit;
      if (!Number.isSafeInteger(limitValue) || limitValue < 1) {
        appFeedback("每页数量须为正整数。", true);
        return;
      }
      const requestCursor = reset ? "" : cursor;
      busy = true;
      query.disabled = next.disabled = true;
      try {
        const params = new URLSearchParams({ search: searchValue, limit: String(limitValue) });
        if (requestCursor) params.set("cursor", requestCursor);
        const result = await request(base + "/groups?" + params.toString());
        if (reset) { appliedSearch = searchValue; appliedLimit = limitValue; }
        records.replaceChildren();
        const items = result.items || [];
        for (const item of items) {
          const row = appSetupButton((item.display_name || "未命名群聊") + " · " + item.id, () => selectGroup(item));
          row.classList.add("group-directory-row");
          records.append(row);
        }
        if (!records.children.length) records.append(appElement("small", "没有匹配的群聊。"));
        cursor = result.next_cursor || "";
        hasNext = Boolean(result.has_more && cursor);
        next.disabled = !hasNext;
        const effectiveLimit = Number.isInteger(result.effective_limit) && result.effective_limit > 0 ? result.effective_limit : limitValue;
        note.textContent = (result.coverage || "已读取当前可见群聊。") + " · 本页 " + items.length + " 条，每页最多 " + effectiveLimit + " 条" + (result.limit_reason ? " · " + result.limit_reason : "");
      } catch (error) {
        appFeedback(error.message, true);
      } finally {
        busy = false;
        query.disabled = false;
        next.disabled = !hasNext;
      }
    }
    form.addEventListener("submit", (event) => { event.preventDefault(); load(true); });
    return panel;
  }
  function stationToolControls(id, media) {
    const name = media ? "媒体理解" : "视频号解析";
    const tool = media ? "media-understanding" : "share-reader";
    const fieldsSpec = media ? [
      ["vision_endpoint", "视觉接口地址"], ["vision_model", "视觉模型"], ["vision_key", "视觉接口密钥", true],
      ["asr_endpoint", "语音识别接口地址"], ["asr_model", "语音识别模型"], ["asr_key", "语音识别接口密钥", true]
    ] : [
      ["yuanbao_cookie", "元宝解析凭据", true], ["assistant_cookie", "视频号助手凭据", true], ["object_bridge_url", "本机对象桥接地址"]
    ];
    const panel = appElement("details", "", "identity-details");
    panel.append(appElement("summary", name));
    const content = appElement("div", "", "details-grid");
    panel.append(content);
    const path = "/api/apps/wechat/connections/" + encodeURIComponent(id) + "/" + tool;
    let busy = false;
    async function load(body) {
      if (busy) return;
      busy = true;
      content.querySelectorAll("button").forEach((button) => { button.disabled = true; });
      try {
        const value = await request(path, body ? { method: "PUT", body: JSON.stringify(body) } : undefined);
        render(value);
      } catch (error) {
        content.querySelectorAll("button").forEach((button) => { button.disabled = false; });
        let errorRow = content.querySelector(".share-reader-error");
        if (!errorRow) {
          errorRow = appElement("small", "", "share-reader-error");
          content.append(errorRow);
        }
        errorRow.textContent = error.message;
      } finally { busy = false; }
    }
    function render(value) {
      let status = value.installed ? (value.enabled ? "已启用，按需运行" : "已停用") : "尚未安装";
      if (media && value.enabled && value.local_asr_ready === false) status = "已启用 · 本机识别未就绪";
      content.replaceChildren(appElement("small", value.runtime_ready ? status : `${status} · 缺少 Windows 隔离工具运行环境`));
      if (media && value.local_asr_ready === false) content.append(appElement("small", "请先检查项目工具中的本地媒体识别资源。", "share-reader-error"));
      if (!value.installed) {
        const explanation = media ? "仅处理当前连接已授权的视频。实际帧或音轨通过宿主代理发送到配置的模型接口。" : "授权后，只为当前微信连接解析原卡片。";
        const approval = media ? { grant_media: true } : { grant_network: true };
        content.append(appElement("small", explanation),
          appSetupButton(media ? "安装并授权媒体处理和模型调用" : "安装并授予受控联网权限", () => load({ action: "install", ...approval })));
        return;
      }
      const action = value.enabled ? "disable" : "enable";
      content.append(appSetupButton((value.enabled ? "停用" : "启用") + (media ? "媒体理解" : "解析"), () => load({ action, revision: value.revision })));
      if (!media) {
        const loginNote = appElement("small", "可在受限登录窗口中完成登录；Cookie 只由桌面宿主保存为主机凭据，不会显示给页面或工具。", "share-reader-login-note");
        const loginRow = appElement("div", "", "app-worker-actions share-reader-login-actions");
        const openLogin = (provider, label) => appSetupButton(label, () => {
          if (!window.chrome?.webview) { appFeedback("请从桌面工作站打开网页登录。", true); return; }
          window.chrome.webview.postMessage({ type: "share-reader-auth-open", provider, connection: id, revision: value.revision });
        });
        loginRow.append(openLogin("yuanbao", "网页登录元宝"), openLogin("assistant", "网页登录视频号助手"));
        content.append(loginNote, loginRow);
      }
      if (value.enabled) return;
      if (media) content.append(appElement("small", "视觉与音轨转写分别配置。接口地址须为完整 HTTPS 地址。"));
      const configuration = value.configuration || {};
      const fields = new Map();
      const clear = new Map();
      const asrRows = [];
      let asrBackend = null, localASRNote = null;
      if (media) {
        const wrap = appElement("label", "语音识别方式", "details-grid");
        asrBackend = document.createElement("select");
        asrBackend.setAttribute("aria-label", "语音识别方式");
        asrBackend.append(new Option("远程接口", "remote"), new Option("本机识别", "local"));
        asrBackend.value = configuration.values?.asr_backend === "local" ? "local" : "remote";
        wrap.append(asrBackend);
        localASRNote = appElement("small", "使用主人已登记的本地媒体识别；不会改用远程接口。");
        content.append(wrap, localASRNote);
      }
      for (const [key, label, secret] of fieldsSpec) {
        const wrap = appElement("label", label, "details-grid");
        const field = document.createElement("input");
        field.type = secret ? "password" : "text";
        field.autocomplete = secret ? "new-password" : "off";
        field.value = secret ? "" : configuration.values?.[key] || "";
        field.placeholder = secret && configuration.configured_secrets?.includes(key) ? "已配置，留空保留" : "可留空";
        fields.set(key, field);
        wrap.append(field);
        content.append(wrap);
        if (media && key.startsWith("asr_")) asrRows.push(wrap);
        if (secret && configuration.configured_secrets?.includes(key)) {
          const clearLabel = appElement("label", "清除已保存的" + label);
          const checkbox = document.createElement("input");
          checkbox.type = "checkbox";
          clear.set(key, checkbox);
          clearLabel.prepend(checkbox);
          content.append(clearLabel);
          if (media && key.startsWith("asr_")) asrRows.push(clearLabel);
        }
      }
      if (asrBackend) {
        const syncASRBackend = () => {
          const local = asrBackend.value === "local";
          asrRows.forEach((row) => { row.hidden = local; });
          localASRNote.hidden = !local;
        };
        asrBackend.addEventListener("change", syncASRBackend);
        syncASRBackend();
      }
      content.append(appSetupButton(media ? "保存媒体设置" : "保存解析设置", () => {
        const values = {};
        if (media) {
          for (const key of ["vision_backend", "thinking", "reasoning_effort", "max_tokens"]) {
            if (configuration.values?.[key] !== undefined) values[key] = configuration.values[key];
          }
          values.asr_backend = asrBackend?.value === "local" ? "local" : "remote";
        }
        const secrets = {};
        const clear_secrets = [];
        for (const [key, , secret] of fieldsSpec) {
          const field = fields.get(key);
          if (secret) {
            if (clear.get(key)?.checked) clear_secrets.push(key);
            else if (field.value) secrets[key] = field.value;
          } else if (field.value.trim()) values[key] = field.value.trim();
        }
        load({ action: "configure", revision: value.revision, configuration: {
          revision: configuration.revision || 0, values, secrets, clear_secrets
        } });
      }));
    }
    panel.addEventListener("toggle", () => { if (panel.open) load(); });
    return panel;
  }
  function workGrantControls(id) {
    const panel = appElement("details", "", "identity-details work-grant-panel");
    panel.append(appElement("summary", "授权作品交付"));
    const form = appElement("form", "", "details-grid");
    const draft = apps.workDrafts.get(id) || { artifact_id: "", thread_id: "", requester_id: "", request_key: crypto.randomUUID() };
    apps.workDrafts.set(id, draft);
    for (const [key, label, placeholder] of [["artifact_id", "作品编号", "登记作品后得到的 work- 编号"], ["thread_id", "接收会话", "已允许附件回复的会话 ID"], ["requester_id", "请求者", "该会话中请求作品的微信 ID"]]) {
      const wrap = appElement("label", label, "details-grid");
      const input = document.createElement("input");
      input.value = draft[key]; input.required = true; input.placeholder = placeholder;
      input.addEventListener("input", () => { draft[key] = input.value; });
      wrap.append(input); form.append(wrap);
    }
    const actions = appElement("div", "", "app-worker-actions");
    const grant = appElement("button", "允许交付", "button compact secondary");
    grant.type = "submit";
    const revoke = appSetupButton("撤销此授权", () => save(false));
    actions.append(grant, revoke);
    form.append(actions, appElement("small", "授权后，大肥鱼可应此人的请求发送该作品。撤销时会暂停此连接。"));
    async function save(enabled) {
      if (!form.reportValidity()) return;
      grant.disabled = revoke.disabled = true;
      try {
        await request("/api/apps/wechat/connections/" + encodeURIComponent(id) + "/work-grants", { method: "POST", body: JSON.stringify({ ...draft, enabled }) });
        appFeedback(enabled ? "作品交付已授权，可在指定会话向大肥鱼索取。" : "作品交付已撤销，连接已暂停。");
        if (!enabled) { draft.request_key = crypto.randomUUID(); await loadApps(); }
      } catch (error) { appFeedback(error.message, true); }
      finally { grant.disabled = revoke.disabled = false; }
    }
    form.addEventListener("submit", (event) => { event.preventDefault(); save(true); });
    panel.append(form);
    const records = appElement("div", "", "work-records");
    let after = "", loaded = false;
    const list = appSetupButton("查看已有授权", async () => {
      list.disabled = true;
      try {
        const result = await request("/api/apps/wechat/connections/" + encodeURIComponent(id) + "/work-grants?limit=20&after=" + encodeURIComponent(after));
        if (!loaded) records.replaceChildren();
        for (const item of result.items || []) {
          const row = appElement("div", "", "work-record");
          const status = !item.enabled ? "已撤销" : item.usable === false ? "来源或范围已变化" : "已授权";
          const text = appElement("small", (item.filename ? item.filename + " · " : "") + item.thread_id + " · " + item.requester_id + " · " + status);
          const remove = appSetupButton("撤销", async () => {
            remove.disabled = true;
            try {
              await request("/api/apps/wechat/connections/" + encodeURIComponent(id) + "/work-grants/" + encodeURIComponent(item.delivery_id) + "/revoke", { method: "POST", body: "{}" });
              text.textContent = item.thread_id + " · 已撤销，连接已暂停";
            } catch (error) { appFeedback(error.message, true); remove.disabled = false; }
          });
          remove.disabled = !item.enabled;
          row.append(text, remove); records.append(row);
        }
        if (!records.children.length) records.append(appElement("small", "还没有作品交付授权。"));
        after = result.next_after || ""; loaded = true;
        list.textContent = after ? "继续查看" : "已列出全部";
        list.disabled = !after;
      } catch (error) { appFeedback(error.message, true); list.disabled = false; }
    });
    panel.append(list, records);
    return panel;
  }
  function deliveryRecords(id, readOnly = false) {
    const panel = appElement("details", "", readOnly ? "identity-details delivery-records delivery-records-offline" : "identity-details delivery-records");
    panel.append(appElement("summary", "投递记录"));
    const records = appElement("div", "", "work-records");
    const note = appElement("small", readOnly ? "当前只读取本机保存的证据，未确认的发送仍待核对。" : "核对只查询原任务。停止作用于本回合的剩余投递，已接受的消息保留。");
    const connection = "/api/apps/wechat/connections/" + encodeURIComponent(id);
    const base = connection + "/receipts";
    const initialNote = note.textContent;
    const source = document.createElement("select");
    source.setAttribute("aria-label", "投递记录来源");
    const origins = [["", "当前投递"], ["handoff", "换端前的投递"]];
    if (readOnly) origins.push(["agent", "旧助手投递"], ["management", "旧管理页投递"]);
    for (const [value, label] of origins) {
      const option = appElement("option", label);
      option.value = value;
      source.append(option);
    }
    const batch = document.createElement("select");
    batch.setAttribute("aria-label", "按保存时间选择交接批次");
    batch.hidden = true;
    const historyURL = connection + "/delivery-history";
    const historyNote = "按本机保存时间排列。以下状态记录于换端前，仅供查阅。";
    let after = "", snapshot = "", loading = false;
    function describe(item) {
      const labels = { accepted: "微信已接受", not_submitted: "待发送", submitted_pending: "等待微信回执", submission_unknown: "发送结果待核对", failed: "发送失败", cancelled: "已取消" };
      const kinds = { text: "文字", voice: "语音", image: "图片", video: "视频", file: "文件" };
      let status = labels[item.state] || "状态待核对";
      const accepted = item.accepted_parts?.length || 0;
      const pending = item.unconfirmed_parts?.filter((part) => part.state !== "cancelled").length || 0;
      const cancelled = item.unconfirmed_parts?.filter((part) => part.state === "cancelled").length || 0;
      if ((item.cancel_requested || item.state === "cancelled") && item.state !== "accepted") {
        status = item.state === "cancelled" && !pending && !item.parts_incomplete ? "已取消" : "正在停止，等待回执";
      }
      if (item.lookup === "handoff_snapshot") {
        if (status === "待发送") status = "当时未提交";
        if (status === "正在停止，等待回执") status = "已请求停止，结果待核对";
      }
      const parts = [];
      if (accepted) parts.push(`已接受 ${accepted} 段`);
      if (pending) parts.push(`待核对 ${pending} 段`);
      if (cancelled) parts.push(`已取消 ${cancelled} 段`);
      if (item.parts_incomplete) parts.push("分段记录尚不完整");
      return (kinds[item.kind] || "消息") + (item.resumed_from ? "续发" : "") + " · " + item.conversation_id + " · " + status + (parts.length ? "（" + parts.join("，") + "）" : "") + (item.continuation?.message ? " · " + item.continuation.message : "");
    }
    function append(item) {
      const row = appElement("div", "", "work-record");
      const text = appElement("small", describe(item));
      if (readOnly || source.value || item.lookup === "handoff_snapshot") {
        row.append(text, appElement("small", item.idempotency_key, "publication-reference"));
        if (item.lookup === "handoff_snapshot" && item.server_id) {
          row.append(appElement("small", "微信回执编号 " + item.server_id, "publication-reference"));
        }
        records.append(row);
        return;
      }
      const recall = appElement("div", "", "delivery-recall");
      const recallState = { serverID: "", cursor: "", messageID: "", operation: null, submitting: false, lookingUp: false, checked: false };
      function acceptedServers(receipt) {
        const seen = new Set();
        const add = (serverID, label) => {
          const value = String(serverID || "").trim();
          if (!value || seen.has(value)) return;
          seen.add(value);
          servers.push({ value, label });
        };
        const servers = [];
        for (const part of receipt.accepted_parts || []) add(part.server_id, `已接受第 ${(Number(part.index) || 0) + 1} 段`);
        if (receipt.state === "accepted") add(receipt.server_id, "已接受消息");
        return servers;
      }
      function operationText(operation) {
        if (!operation) return "";
        const labels = { succeeded: "撤回已完成", failed: "撤回失败", rejected: "撤回被拒绝", cancelled: "撤回已取消", submitted_pending: "撤回请求已提交，等待微信核对", waiting_receipt: "撤回请求已提交，等待微信核对", tracking: "正在核对撤回结果", unknown: "撤回结果待核对", submission_unknown: "撤回结果待核对" };
        return labels[operation.state] || "撤回状态待核对";
      }
      function operationFinal(operation) {
        return ["succeeded", "failed", "rejected", "cancelled"].includes(operation?.state);
      }
      function operationNeedsLookup(operation) {
        return ["submitted_pending", "waiting_receipt", "tracking", "unknown", "submission_unknown"].includes(operation?.state);
      }
      function resultOperation(result) {
        return result?.operation || (result?.operation_id ? result : null);
      }
      async function lookupRecall(cursor = "") {
        const serverID = recallState.serverID;
        const query = new URLSearchParams({ server_id: serverID });
        if (cursor) query.set("cursor", cursor);
        recallState.lookingUp = true;
        renderRecall();
        try {
          const result = await request(base + "/" + encodeURIComponent(item.idempotency_key) + "/recall?" + query.toString());
          // A selector change must never attach an old part's lookup result to a new part.
          if (serverID !== recallState.serverID) return result;
          recallState.checked = true;
          recallState.cursor = result.next_cursor || "";
          recallState.messageID = result.message_id || "";
          const operation = resultOperation(result);
          if (operation) recallState.operation = operation;
          return result;
        } finally {
          if (serverID === recallState.serverID) {
            recallState.lookingUp = false;
            renderRecall();
          }
        }
      }
      function renderRecall() {
        recall.replaceChildren();
        const servers = acceptedServers(item);
        if (!servers.length) return;
        if (!servers.some((server) => server.value === recallState.serverID)) {
          recallState.serverID = servers[0].value;
          recallState.cursor = ""; recallState.messageID = ""; recallState.operation = null; recallState.submitting = false; recallState.lookingUp = false; recallState.checked = false;
        }
        const selected = servers.find((server) => server.value === recallState.serverID);
        if (servers.length > 1) {
          const select = document.createElement("select");
          select.setAttribute("aria-label", "选择要撤回的已确认消息");
          for (const server of servers) {
            const option = document.createElement("option"); option.value = server.value; option.textContent = server.label; option.selected = server.value === recallState.serverID;
            select.append(option);
          }
          select.disabled = recallState.submitting || recallState.lookingUp;
          select.addEventListener("change", () => {
            recallState.serverID = select.value; recallState.cursor = ""; recallState.messageID = ""; recallState.operation = null; recallState.submitting = false; recallState.lookingUp = false; recallState.checked = false;
            renderRecall();
          });
          recall.append(select);
        } else {
          recall.append(appElement("small", selected.label));
        }
        const blocked = operationNeedsLookup(recallState.operation) || recallState.submitting;
        if (recallState.operation) recall.append(appElement("small", operationText(recallState.operation)));
        if (recallState.lookingUp) {
          recall.append(appElement("small", "正在核对撤回记录"));
        } else if (operationFinal(recallState.operation)) {
          // A terminal receipt is authoritative. Never offer a second POST that could
          // turn a failed, rejected, or cancelled recall into an accidental retry.
        } else if (recallState.messageID && !blocked && !recallState.submitting) {
          const confirm = appSetupButton("确认撤回", async () => {
            const serverID = recallState.serverID, messageID = recallState.messageID;
            recallState.submitting = true; renderRecall();
            try {
              const posted = await request(base + "/" + encodeURIComponent(item.idempotency_key) + "/recall", { method: "POST", body: JSON.stringify({ server_id: serverID, message_id: messageID }) });
              if (serverID !== recallState.serverID) return;
              recallState.operation = resultOperation(posted) || { state: "submission_unknown" };
            } catch (error) {
              if (serverID !== recallState.serverID) return;
              recallState.operation = { state: "submission_unknown" };
              appFeedback(error.message, true);
            }
            try {
              await lookupRecall();
            } catch (error) {
              if (serverID === recallState.serverID) appFeedback(error.message, true);
            } finally {
              if (serverID === recallState.serverID) {
                recallState.submitting = false;
                renderRecall();
              }
            }
          });
          recall.append(confirm);
        } else if (recallState.cursor && !blocked) {
          const moreRecall = appSetupButton("继续查找", async () => {
            moreRecall.disabled = true; moreRecall.textContent = "正在查找…";
            try { await lookupRecall(recallState.cursor); } catch (error) { appFeedback(error.message, true); renderRecall(); }
          });
          recall.append(moreRecall);
        } else if (!recallState.checked || blocked) {
          const locate = appSetupButton(blocked ? "核对撤回状态" : "定位可撤回消息", async () => {
            locate.disabled = true; locate.textContent = "正在核对…";
            try { await lookupRecall(); } catch (error) { appFeedback(error.message, true); renderRecall(); }
          });
          recall.append(locate);
        } else {
          recall.append(appElement("small", "没有找到可撤回的本人消息"));
        }
      }
      const stop = appSetupButton("停止本回合投递", async () => {
        stop.disabled = true; stop.textContent = "正在停止…";
        try {
          await request(base + "/" + encodeURIComponent(item.idempotency_key) + "/cancel", { method: "POST", body: "{}" });
          item.cancel_requested = true;
          if (item.continuation) item.continuation = { ...item.continuation, state: "cancelled", message: "续办已停止" };
          text.textContent = describe(item);
          updateActions();
          stop.textContent = "停止意图已保存";
        } catch (error) { appFeedback(error.message, true); stop.disabled = false; stop.textContent = "停止本回合投递"; }
      });
      const resume = appSetupButton("续发未发送片段", async () => {
        resume.disabled = true; resume.textContent = "正在保存…";
        const draftID = id + "|" + item.idempotency_key;
        if (!apps.resumeDrafts.has(draftID)) apps.resumeDrafts.set(draftID, crypto.randomUUID());
        try {
          const result = await request(base + "/" + encodeURIComponent(item.idempotency_key) + "/resume", { method: "POST", body: JSON.stringify({ request_key: apps.resumeDrafts.get(draftID) }) });
          item.continuation = result.continuation;
          text.textContent = describe(item);
          updateActions();
        } catch (error) { appFeedback(error.message, true); updateActions(); }
      });
      function updateActions() {
        const active = ["requested", "waiting_receipt", "tracking"].includes(item.continuation?.state);
        stop.disabled = Boolean(!active && (item.cancel_requested || item.state === "cancelled"));
        stop.textContent = active ? "停止续办" : "停止本回合投递";
        resume.hidden = item.kind !== "voice" || !(item.cancel_requested || item.state === "cancelled");
        resume.disabled = Boolean(item.continuation || item.state === "accepted" || item.state === "cancelled" && !item.operation_id);
        resume.textContent = item.continuation ? "续办请求已保存" : "续发未发送片段";
      }
      const check = appSetupButton("核对回执", async () => {
        check.disabled = true; check.textContent = "正在核对…";
        try {
          const result = await request(base + "/" + encodeURIComponent(item.idempotency_key));
          item = result;
          text.textContent = describe(result);
          updateActions();
          renderRecall();
          if (result.lookup === "unavailable") text.textContent += " · 暂时无法连接，保留已知状态";
          const nextKey = result.continuation?.delivery_key;
          if (nextKey && nextKey !== result.idempotency_key) {
            try {
              const next = await request(base + "/" + encodeURIComponent(nextKey));
              if (next.resumed_from === result.idempotency_key && next.conversation_id === result.conversation_id) {
                text.textContent += " · 续发结果：" + describe(next);
              }
            } catch (_) { text.textContent += " · 续发回执暂不可读"; }
          }
        } catch (error) { appFeedback(error.message, true); }
        finally { check.disabled = false; check.textContent = "核对回执"; }
      });
      updateActions();
      renderRecall();
      row.append(text, check, stop, resume, recall); records.append(row);
    }
    const more = appSetupButton("查看投递记录", loadPage);
    function resetPage() {
      after = ""; snapshot = "";
      records.replaceChildren();
      more.textContent = "查看投递记录";
    }
    async function loadPage() {
      if (loading) return;
      loading = true; more.disabled = true; more.textContent = "正在读取…";
      source.disabled = batch.disabled = true;
      const origin = source.value;
      const history = origin === "handoff";
      try {
        if (history && !batch.value) {
          const index = await request(historyURL);
          note.textContent = historyNote + (index.skipped ? ` 有 ${index.skipped} 份记录无法核对，已跳过。` : "");
          for (const [i, row] of (index.batches || []).entries()) {
            const option = appElement("option", `第 ${i + 1} 批 · ${workDate(row.saved)}`);
            option.value = row.id;
            batch.append(option);
          }
          batch.hidden = !batch.value;
          if (!batch.value) {
            records.replaceChildren(appElement("small", "此连接没有可查看的换端前记录。"));
            more.textContent = "刷新批次";
            return;
          }
        }
        const endpoint = history ? historyURL : origin ? connection + "/legacy-import/receipts" : base;
        const query = new URLSearchParams({ limit: "20", after });
        if (history) query.set("batch", batch.value);
        else if (origin) query.set("origin", origin);
        const result = await request(endpoint + "?" + query);
        if (after && snapshot !== (result.snapshot || "")) {
          resetPage();
          note.textContent = "投递记录已更新，请重新查看。";
          more.textContent = "重新查看";
          return;
        }
        if (!after) records.replaceChildren();
        for (const item of result.items || []) append(item);
        if (!records.children.length) records.append(appElement("small", history ? "此批次没有投递记录。" : "此来源没有投递记录。"));
        snapshot = result.snapshot || ""; after = result.next_after || "";
        if (!origin) note.textContent = initialNote;
        if (history && !note.textContent.startsWith(historyNote)) note.textContent = historyNote;
        more.textContent = after ? "继续查看" : "重新查看";
      } catch (error) {
        resetPage();
        if (history) { batch.replaceChildren(); batch.hidden = true; }
        if (origin && error.status === 404) records.append(appElement("small", "此连接没有这类投递归档。"));
        else appFeedback(error.message, true);
        more.textContent = "重新查看";
      } finally {
        loading = false; more.disabled = false;
        source.disabled = batch.disabled = false;
      }
    }
    source.addEventListener("change", () => {
      resetPage();
      batch.replaceChildren(); batch.hidden = true;
      note.textContent = source.value === "handoff" ? historyNote : initialNote;
      loadPage();
    });
    batch.addEventListener("change", () => {
      resetPage();
      loadPage();
    });
    panel.append(source, batch);
    panel.append(note, records, more);
    return panel;
  }
  function workURL(value) {
    if (typeof value !== "string" || !value) return "";
    try {
      const url = new URL(value, window.location.origin);
      return url.origin === window.location.origin && url.pathname.startsWith("/api/local/works/") ? url.href : "";
    } catch (_) { return ""; }
  }
  function workSize(value) {
    const size = Number(value);
    if (!Number.isFinite(size) || size < 0) return "";
    if (size < 1024) return `${size} B`;
    if (size < 1024 * 1024) return `${(size / 1024).toFixed(1)} KB`;
    return `${(size / (1024 * 1024)).toFixed(1)} MB`;
  }
  function workDate(value) {
    const date = new Date(value);
    return Number.isNaN(date.getTime()) ? "" : new Intl.DateTimeFormat("zh-CN", { year: "numeric", month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit" }).format(date);
  }
  function workSource(value) {
    return ({ home: "大肥鱼的家", wechat: "微信", douyin: "抖音", bilibili: "哔哩哔哩" })[value] || value || "其他来源";
  }
  function workTitle(item) {
    return item?.display_title || item?.name || item?.path || "未命名作品";
  }
  function workCategoryLabel(category) {
    return ({ works: "成品", templates: "模板", temp: "临时文件" })[category] || "文件";
  }
  function syncWorksCategory() {
    for (const button of $("#works-categories").querySelectorAll("[data-category]")) {
      const active = button.dataset.category === works.category;
      button.classList.toggle("is-active", active);
      button.setAttribute("aria-pressed", String(active));
    }
    $("#works-description").textContent = ({ works: "浏览大肥鱼在各应用工作空间完成的作品。", templates: "工作流、配置模板和可复用资料集中在这里。", temp: "一次性文件放在各应用工作目录的 Temp 中，可多选清理。" })[works.category];
    $("#works-batch").hidden = works.category !== "temp" || works.status !== "active";
  }
  function workLocation(item) {
    return item?.source === "snapshot" ? "已登记成品" : item?.path || "";
  }
  function workActionNotice(text, error = false, undo = null) {
    const host = $("#works-action");
    host.replaceChildren(document.createTextNode(text));
    host.classList.toggle("is-error", error);
    host.hidden = false;
    if (undo) host.append(memoryButton("撤销移至待删除", "button compact secondary", () => void restoreWork(undo)));
  }
  async function restoreWork(item) {
    const url = workURL(item.restore_url) || `/api/local/works/${encodeURIComponent(item.id)}/restore`;
    try {
      await request(url, { method: "POST", body: JSON.stringify({}) });
      workActionNotice(`${item.name || "作品"}已恢复。`);
      await loadWorks();
    } catch (error) { workActionNotice(error.message || "恢复失败，请重试。", true); }
  }
  async function trashWork(item, button) {
    button.disabled = true;
    const signal = AbortSignal.timeout(30000);
    workActionNotice(`正在移动 ${item.name || "文件"}…`);
    try {
      const value = await request(`/api/local/works/${encodeURIComponent(item.id)}/trash`, { method: "POST", body: JSON.stringify({ expected_version: item.version }), signal });
      workActionNotice(`${item.name || "文件"}已移至待删除。`, false, value.item?.can_restore ? value.item : null);
      works.selectedIDs.delete(item.id);
      if (works.selected === item.id) renderWorkPreview(null);
      await loadWorks();
    } catch (error) {
      workActionNotice(signal.aborted ? "等待移动结果超时，请刷新列表确认作品位置。" : error.message || "移至待删除失败，请重试。", true);
    } finally { button.disabled = false; }
  }
  async function revealWork(item, button) {
    button.disabled = true;
    const signal = AbortSignal.timeout(120000);
    workActionNotice(`正在打开 ${item.name || "文件"} 所在目录…`);
    try {
      await request(`/api/local/works/${encodeURIComponent(item.id)}/reveal`, { method: "POST", signal });
      workActionNotice(`${item.name || "文件"}已在文件夹中选中。`);
    } catch (error) {
      workActionNotice(signal.aborted ? "等待 Windows 打开目录超时，请重试。" : error.message || "打开所在文件夹失败，请重试。", true);
    } finally { button.disabled = false; }
  }
  function focusWorkRow(id) {
    const row = Array.from($("#works-list").querySelectorAll(".works-item")).find(node => node.dataset.workId === id);
    row?.scrollIntoView({ block: "nearest" });
  }
  async function openWorkInCatalog(id) {
    works.focusID = id;
    works.focusedItem = null;
    works.selected = "";
    works.selectedIDs.clear();
    works.application = "all"; works.status = "active"; works.category = "works"; works.query = "";
    $("#works-application").value = "all";
    $("#works-status-filter").value = "active";
    $("#works-query").value = "";
    syncWorksCategory();
    setActiveView("works");
    $("#works-tab").focus();
    $("#works-action").hidden = true;
    try {
      const result = await request(`/api/local/works/${encodeURIComponent(id)}`);
      if (activeView !== "works" || works.focusID !== id) return;
      const item = result.item;
      if (!item || item.id !== id) throw new Error("这件作品暂时无法查看。");
      works.focusedItem = item;
      const index = works.items.findIndex(existing => existing.id === id);
      if (index < 0) works.items.unshift(item);
      else works.items[index] = item;
      renderWorks();
      renderWorkPreview(item);
      focusWorkRow(id);
    } catch (error) {
      if (activeView === "works" && works.focusID === id) {
        workActionNotice(error.message || "无法打开这件作品，请刷新后重试。", true);
      }
    }
  }
  function editWorkName(item, detail, button) {
    if (detail.querySelector(".works-rename")) return;
    const form = appElement("form", "", "works-rename"), input = document.createElement("input");
    input.type = "text"; input.required = true; input.maxLength = 255; input.value = item.name || "";
    input.setAttribute("aria-label", `${item.name || "作品"}的新名称`);
    const save = appElement("button", "保存名称", "button compact primary"); save.type = "submit";
    const cancel = memoryButton("取消", "button compact quiet", () => { form.remove(); button.hidden = false; button.focus(); });
    form.append(input, save, cancel); detail.append(form); button.hidden = true; input.focus(); input.select();
    form.addEventListener("submit", async event => {
      event.preventDefault();
      const name = input.value.trim();
      if (!name) return;
      save.disabled = true; cancel.disabled = true;
      try {
        const result = await request(`/api/local/works/${encodeURIComponent(item.id)}`, { method: "PATCH", body: JSON.stringify({ name, expected_version: item.version }) });
        if (works.selected === item.id && result.item) renderWorkPreview(result.item);
        workActionNotice("作品名称已更新。");
        await loadWorks();
      } catch (error) {
        workActionNotice(error.status === 409 ? "作品已在别处更新。当前名称仍保留在输入框中，请刷新列表后重试。" : error.message || "重命名失败，请重试。", true);
        save.disabled = false; cancel.disabled = false;
      }
    });
  }
  function editWorkTitle(item, detail, button) {
    if (detail.querySelector(".works-rename")) return;
    const form = appElement("form", "", "works-rename"), input = document.createElement("input");
    input.type = "text"; input.required = true; input.maxLength = 120; input.value = item.display_title || item.name || "";
    input.setAttribute("aria-label", `${workTitle(item)}的展示标题`);
    const save = appElement("button", "保存标题", "button compact primary"); save.type = "submit";
    const cancel = memoryButton("取消", "button compact quiet", () => { form.remove(); button.hidden = false; button.focus(); });
    form.append(input, save, cancel); detail.append(form); button.hidden = true; input.focus(); input.select();
    form.addEventListener("submit", async event => {
      event.preventDefault();
      const title = input.value.trim();
      if (!title) return;
      save.disabled = true; cancel.disabled = true;
      try {
        const result = await request(`/api/local/works/${encodeURIComponent(item.id)}/title`, { method: "PUT", body: JSON.stringify({ title }) });
        if (result.item) {
          works.items = works.items.map(existing => existing.id === item.id ? result.item : existing);
          if (works.focusedItem?.id === item.id) works.focusedItem = result.item;
          if (works.selected === item.id) renderWorkPreview(result.item);
        }
        workActionNotice("作品标题已更新。");
        await loadWorks();
      } catch (error) {
        workActionNotice(error.message || "标题保存失败，请重试。", true);
        save.disabled = false; cancel.disabled = false;
      }
    });
  }
  function syncWorkSelection() {
    for (const row of $("#works-list").querySelectorAll(".works-item")) {
      const selected = Boolean(works.selected && row.dataset.workId === works.selected);
      row.classList.toggle("is-selected", selected);
      row.querySelector(".works-item-select")?.setAttribute("aria-pressed", String(selected));
    }
  }
  function batchEligibleWorks() {
    if (works.category !== "temp" || works.status !== "active") return [];
    return works.items.filter(item => item.category === "temp" && item.can_trash && item.version);
  }
  function syncWorkBatchSelection() {
    syncWorksCategory();
    const eligible = batchEligibleWorks();
    const available = new Set(eligible.map(item => item.id));
    for (const id of works.selectedIDs) if (!available.has(id)) works.selectedIDs.delete(id);
    const count = works.selectedIDs.size;
    const selectAll = $("#works-select-all");
    selectAll.disabled = works.batchBusy || !eligible.length;
    selectAll.checked = Boolean(eligible.length && count === eligible.length);
    selectAll.indeterminate = count > 0 && count < eligible.length;
    $("#works-selected-count").textContent = `已选 ${count} 项${works.hasMore ? "（仅含已显示）" : ""}`;
    $("#works-batch-trash").disabled = works.batchBusy || !count;
    $("#works-batch-trash").textContent = works.batchBusy ? "正在清理…" : "清理所选";
    for (const row of $("#works-list").querySelectorAll(".works-item")) {
      const checkbox = row.querySelector(".works-item-check input");
      if (checkbox) checkbox.checked = works.selectedIDs.has(row.dataset.workId);
    }
  }
  async function batchTrashWorks() {
    if (works.batchBusy) return;
    const selected = batchEligibleWorks().filter(item => works.selectedIDs.has(item.id));
    if (!selected.length) return;
    works.batchBusy = true;
    syncWorkBatchSelection();
    const moved = [], failed = [];
    try {
      for (let offset = 0; offset < selected.length; offset += 1000) {
        const chunk = selected.slice(offset, offset + 1000);
        try {
          const result = await request("/api/local/works/batch-trash", { method: "POST", body: JSON.stringify({ items: chunk.map(item => ({ id: item.id, expected_version: item.version })) }) });
          moved.push(...(Array.isArray(result.moved) ? result.moved : []));
          failed.push(...(Array.isArray(result.failed) ? result.failed : []));
        } catch (error) {
          failed.push(...selected.slice(offset).map(item => ({ id: item.id, error: error.message || "请求失败" })));
          break;
        }
      }
      works.selectedIDs = new Set(failed.map(item => item.id));
      if (moved.some(item => item.id === works.selected)) renderWorkPreview(null);
      const summary = `已将 ${moved.length} 项临时文件移至待删除${failed.length ? `，${failed.length} 项未完成：${failed[0].error || "请刷新后重试"}` : "。"}`;
      workActionNotice(summary, failed.length > 0);
      await loadWorks();
    } finally {
      works.batchBusy = false;
      syncWorkBatchSelection();
    }
  }
  function selectWork(item) {
    works.focusID = "";
    renderWorkPreview(item);
  }
  function renderWorkPreview(item) {
    const host = $("#works-preview"), content = $("#works-view .works-content");
    host.replaceChildren();
    works.selected = item?.id || "";
    content.classList.toggle("has-preview", Boolean(item));
    if (!item) {
      host.append(appElement("p", "选择左侧文件查看详情。", "works-preview-empty"));
      syncWorkSelection();
      return;
    }
    host.append(appElement("h4", workTitle(item)), appElement("p", [workSource(item.application), workLocation(item), item.display_title && item.display_title !== item.name ? `原文件：${item.name}` : "", workSize(item.bytes), workDate(item.modified_at)].filter(Boolean).join(" · "), "works-preview-meta"));
    const actions = appElement("div", "", "works-preview-actions");
    if (works.status === "active" && item.id.startsWith("artifact-")) {
      const edit = memoryButton("编辑标题", "button compact secondary", () => editWorkTitle(item, host, edit));
      actions.append(edit);
    }
    if (works.status === "active" && item.can_reveal) {
      const reveal = memoryButton(item.category === "works" ? "打开成品目录" : "打开所在目录", "button compact secondary", () => void revealWork(item, reveal));
      actions.append(reveal);
    }
    if (works.status === "active" && item.can_trash) {
      const trash = memoryButton(item.category === "temp" ? "清理文件" : "删除作品", "button compact quiet", () => void trashWork(item, trash));
      actions.append(trash);
    }
    if (item.can_restore) actions.append(memoryButton("恢复作品", "button compact secondary", () => void restoreWork(item)));
    const downloadURL = item.id.startsWith("artifact-") ? "" : workURL(item.download_url);
    if (downloadURL) {
      const download = appElement("a", "下载作品", "button compact secondary");
      download.href = downloadURL; download.setAttribute("download", item.name || "");
      actions.append(download);
    }
    if (actions.childElementCount) host.append(actions);
    const url = item.previewable ? workURL(item.preview_url) : "";
    if (url) {
      const mediaType = String(item.mime || "").toLowerCase();
      let media;
      if (mediaType.startsWith("image/")) {
        media = document.createElement("img"); media.alt = item.name || "作品图片";
      } else if (mediaType.startsWith("video/")) {
        media = document.createElement("video"); media.controls = true; media.preload = "metadata";
      } else if (mediaType.startsWith("audio/")) {
        media = document.createElement("audio"); media.controls = true; media.preload = "metadata";
      } else {
        media = document.createElement("iframe"); media.title = `${item.name || "作品"}预览`; media.setAttribute("sandbox", "");
      }
      const failure = appElement("p", "预览暂时无法打开，可下载后查看。", "works-preview-error"); failure.hidden = true;
      media.addEventListener("error", () => { failure.hidden = false; });
      media.src = url;
      host.append(media, failure);
    } else {
      host.append(appElement("p", item.can_restore ? "此文件在待删除中，恢复后即可查看。" : "此格式暂不支持站内预览，可打开所在目录查看。", "works-preview-empty"));
    }
    syncWorkSelection();
  }
  function renderWorks() {
    const host = $("#works-list");
    host.replaceChildren();
    if (!works.items.length && !works.loading) host.append(appElement("p", works.status === "trash" ? `待删除中没有${workCategoryLabel(works.category)}。` : `这个范围内还没有${workCategoryLabel(works.category)}。`, "apps-empty"));
    for (const item of works.items) {
      const row = appElement("article", "", "works-item"), detail = appElement("div", ""), actions = appElement("div", "", "works-item-actions");
      row.dataset.workId = item.id;
      if (works.category === "temp" && works.status === "active" && item.category === "temp" && item.can_trash && item.version) {
        const label = appElement("label", "", "works-item-check"), checkbox = document.createElement("input");
        checkbox.type = "checkbox";
        checkbox.checked = works.selectedIDs.has(item.id);
        checkbox.setAttribute("aria-label", `选择${workTitle(item)}进行清理`);
        checkbox.addEventListener("change", () => {
          if (checkbox.checked) works.selectedIDs.add(item.id);
          else works.selectedIDs.delete(item.id);
          syncWorkBatchSelection();
        });
        label.append(checkbox); row.append(label); row.classList.add("has-batch-selection");
      }
      const meta = [workSource(item.application), workLocation(item), workSize(item.bytes), workDate(item.modified_at)].filter(Boolean).join(" · ");
      const title = appElement("h3", ""), select = memoryButton(workTitle(item), "works-item-select", () => selectWork(item));
      select.setAttribute("aria-label", `查看${workTitle(item)}`);
      title.append(select); detail.append(title, appElement("p", meta));
      row.addEventListener("click", event => { if (!event.target.closest("button, a, input, select")) selectWork(item); });
      const downloadURL = item.id.startsWith("artifact-") ? "" : workURL(item.download_url);
      if (downloadURL) {
        const download = appElement("a", "下载", "button compact secondary");
        download.href = downloadURL; download.setAttribute("download", item.name || "");
        download.setAttribute("aria-label", `下载${item.name || "作品"}`); actions.append(download);
      }
      if (works.status === "active" && item.can_rename) {
        const rename = memoryButton("重命名", "button compact secondary", () => editWorkName(item, detail, rename));
        rename.setAttribute("aria-label", `重命名${item.name || "作品"}`); actions.append(rename);
      }
      if (works.status === "active" && item.id.startsWith("artifact-")) {
        const edit = memoryButton("编辑标题", "button compact secondary", () => editWorkTitle(item, detail, edit));
        edit.setAttribute("aria-label", `编辑${workTitle(item)}的展示标题`); actions.append(edit);
      }
      if (works.status === "active" && item.can_trash) {
        const trash = memoryButton("移至待删除", "button compact quiet", () => void trashWork(item, trash));
        trash.setAttribute("aria-label", `将${item.name || "作品"}移至待删除`); actions.append(trash);
      }
      if (works.status === "trash" && item.can_restore) {
        const restore = memoryButton("恢复", "button compact secondary", () => void restoreWork(item));
        restore.setAttribute("aria-label", `恢复${item.name || "作品"}`); actions.append(restore);
      }
      row.append(detail, actions); host.append(row);
    }
    host.setAttribute("aria-busy", String(works.loading));
    $("#works-more").hidden = !works.hasMore;
    $("#works-more").disabled = works.loading;
    syncWorkSelection();
    syncWorkBatchSelection();
  }
  async function loadWorks(append = false) {
    if (activeView !== "works" || append && !works.hasMore) return;
    works.controller?.abort();
    const controller = new AbortController(), generation = ++works.generation;
    works.controller = controller; works.loading = true;
    if (!append) {
      const filterKey = JSON.stringify([works.application, works.status, works.category, works.query]);
      if (works.filterKey !== filterKey) { works.items = []; renderWorkPreview(null); }
      works.filterKey = filterKey;
      works.nextCursor = ""; works.hasMore = false;
    }
    $("#works-status").textContent = append ? "正在加载更多作品…" : "正在读取作品…";
    renderWorks();
    try {
      const params = new URLSearchParams({ application: works.application, status: works.status, category: works.category, q: works.query, limit: "40" });
      if (append && works.nextCursor) params.set("cursor", works.nextCursor);
      const value = await request(`/api/local/works?${params}`, { signal: controller.signal });
      if (generation !== works.generation || activeView !== "works") return;
      if (!Array.isArray(value.items)) throw new Error("作品列表返回不完整，请重试。");
      works.items = append ? works.items.concat(value.items) : value.items;
      if (works.focusedItem && !works.items.some(item => item.id === works.focusedItem.id)) works.items.unshift(works.focusedItem);
      works.nextCursor = value.next_cursor || "";
      works.hasMore = value.has_more === true;
      if (works.selected) renderWorkPreview(works.items.find(item => item.id === works.selected) || null);
      $("#works-status").textContent = `已显示 ${works.items.length} 件${workCategoryLabel(works.category)}${works.hasMore ? "，可继续加载" : ""}。`;
    } catch (error) {
      if (generation !== works.generation || error.name === "AbortError") return;
      $("#works-status").textContent = error.message || "作品列表暂时无法读取。";
    } finally {
      if (generation === works.generation) { works.loading = false; renderWorks(); }
    }
  }
  $("#works-filter-form").addEventListener("submit", event => {
    event.preventDefault();
    works.focusedItem = null;
    works.focusID = "";
    works.selectedIDs.clear();
    works.application = $("#works-application").value;
    works.status = $("#works-status-filter").value;
    works.query = $("#works-query").value.trim();
    void loadWorks();
  });
  $("#works-categories").addEventListener("click", event => {
    const button = event.target.closest("[data-category]");
    if (!button || !$("#works-categories").contains(button) || button.dataset.category === works.category) return;
    works.category = button.dataset.category;
    works.status = "active";
    works.application = "all";
    works.query = "";
    works.focusedItem = null;
    works.focusID = "";
    works.selectedIDs.clear();
    $("#works-status-filter").value = "active";
    $("#works-application").value = "all";
    $("#works-query").value = "";
    syncWorksCategory();
    void loadWorks();
  });
  $("#works-select-all").addEventListener("change", event => {
    for (const item of batchEligibleWorks()) {
      if (event.target.checked) works.selectedIDs.add(item.id);
      else works.selectedIDs.delete(item.id);
    }
    syncWorkBatchSelection();
  });
  $("#works-batch-trash").addEventListener("click", () => void batchTrashWorks());
  $("#works-more").addEventListener("click", () => void loadWorks(true));
  async function runWorkerAction(id, method, action, body) {
    const current = apps;
    if (current.setupBusy || current.loading) return;
    current.setupBusy = true;
    appFeedback("");
    renderApps();
    try {
      const path = "/api/apps/wechat/connections/" + encodeURIComponent(id) + "/" + action;
      const result = await request(path, { method, body: JSON.stringify(body) });
      if (current !== apps) return;
      if (action === "policy") {
        current.workerDrafts.delete(id);
        current.historyDrafts.delete(id);
        current.projectDrafts.delete(id);
        current.attachmentDrafts.delete(id);
        current.autoImagesDrafts.delete(id);
        current.stationImageVisionDrafts.delete(id);
        current.stationVideoVisionDrafts.delete(id);
        current.stationLocalAudioDrafts.delete(id);
        current.autoVideosDrafts.delete(id);
        current.mediaReplyDrafts.delete(id);
        current.groupMuteDrafts.delete(id);
        current.groupRuleDrafts.delete(id);
        appFeedback(result.connection?.submissions_paused ? "回复范围已保存，Agent 已暂停。" : "回复范围已保存。");
      } else {
        appFeedback(body.action === "stop" ? "已暂停此账号的 Agent。" : "已启动此账号的 Agent，正在确认状态。");
      }
      await loadApps();
    } catch (error) {
      if (current === apps && !appSessionExpired([{ status: "rejected", reason: error }])) {
        appFeedback(error.message, true);
        if (error.status === 409) await loadApps();
      }
    } finally {
      current.setupBusy = false;
      if (current === apps) renderApps();
    }
  }
  function wechatServiceState() {
    if (!apps.registered) return "unknown";
    const wechat = apps.registered.find((app) => app.id === "wechat");
    if (wechat?.registration === "station-archive") return "archive";
    if (wechat?.registration !== "station-native") return "offline";
    return apps.connections.get("wechat") ? "ready" : "unavailable";
  }
  function appConnectionRow(record, selected = "") {
    const row = appElement("div", "", "app-layer app-connection-layer");
    const detail = appElement("div", "");
    const connection = apps.connections.get(record.id);
    const wechat = record.id === "wechat" ? wechatServiceState() : "";
    const archiveOnly = wechat === "archive";
    const canSetup = wechat === "ready" && apps.registered.some((app) => app.id === "wechat" && app.account_setup);
    if (wechat === "offline") {
      detail.append(appElement("strong", "微信服务未运行"),
        appElement("p", "本地聊天可继续使用。微信可在桌面托盘检查启用状态后，重启服务重试。"));
    } else if (!apps.registered || connection === null) {
      detail.append(appElement("strong", "账号状态暂不可读"), appElement("p", "可刷新后重查。"));
    } else if (!connection?.length) {
      const nativeReady = apps.registered.some((app) => app.id === record.id && app.registration === "station-native");
      detail.append(appElement("strong", "账号正在准备"),
        appElement("p", nativeReady ? "微信应用已开启，登录账号会自动显示在这里。" : "应用开启后，登录账号会自动显示在这里。"));
    } else {
      detail.append(appElement("strong", archiveOnly ? `可查看 ${connection.length} 个账号的投递归档` : `已有 ${connection.length} 个账号连接`));
      if (archiveOnly) detail.append(appElement("p", "微信原生服务未启动，登录状态待重新连接后核对。"));
      const list = appElement("ul", "", "app-accounts");
      for (const [index, account] of connection.entries()) {
        if (selected && account.id !== selected) continue;
        const item = appElement("li", "");
        item.append(appElement("span", account.label || (archiveOnly && account.account_id) || `账号 ${index + 1}`));
        if (account.primary) item.append(appElement("small", "主连接"));
        const status = apps.accountStatuses.get(account.id);
        if (apps.accountStatuses.has(account.id)) {
          const login = status?.login === "authenticated" ? "已登录" : status?.login === "signed_out" ? "未登录" : "登录状态暂不可读";
          item.append(appElement("small", login));
        }
        const entry = apps.logins.get(account.id);
        if (canSetup && status?.login === "signed_out" && status.runtime !== "starting" && entry?.op?.state !== "succeeded") {
          const label = pendingAppLogin(entry?.op) ? "查看扫码" : "扫码登录";
          item.append(appSetupButton(label, () => runAppSetup(account.id)));
        }
        if (apps.selectedLogin === account.id && entry?.op && (status?.login !== "authenticated" || entry.op.state === "succeeded")) {
          item.append(renderAppLogin(account.id, entry.op));
        }
        // Agent start/pause, contact and group switches live in the application
        // configuration only. Repeating them on every account card buried the
        // page in controls that the owner had no reason to touch here.
        if (archiveOnly) item.append(deliveryRecords(account.id, true));
        list.append(item);
      }
      detail.append(list);
    }
    row.append(appElement("h5", "账号连接"), detail);
    // The station prepares the stable `desktop` connection on first
    // discovery, so QR login does not require a manual account-creation step.
    return row;
  }
  function validDouyinWebLogin(value) {
    return value && Number.isFinite(Number(value.revision)) &&
      ["unconfigured", "unconfirmed", "saved", "login_open"].includes(value.state) &&
      typeof value.active === "boolean" && typeof value.available === "boolean" &&
      (typeof value.paused === "undefined" || typeof value.paused === "boolean") &&
      (typeof value.detached === "undefined" || typeof value.detached === "boolean") &&
      (typeof value.attempt_id === "undefined" || typeof value.attempt_id === "string") &&
      (typeof value.attempt_kind === "undefined" || typeof value.attempt_kind === "string") &&
      (typeof value.confirmed_at === "undefined" || typeof value.confirmed_at === "string") &&
      (typeof value.read_enabled === "undefined" || typeof value.read_enabled === "boolean") &&
      (typeof value.read_scope === "undefined" || ["home", "home_and_videos"].includes(value.read_scope)) &&
      (typeof value.playback_enabled === "undefined" || typeof value.playback_enabled === "boolean") &&
      (typeof value.audio_enabled === "undefined" || typeof value.audio_enabled === "boolean") &&
      (typeof value.visual_enabled === "undefined" || typeof value.visual_enabled === "boolean") &&
      (typeof value.images_enabled === "undefined" || typeof value.images_enabled === "boolean") &&
      (typeof value.images_ready === "undefined" || typeof value.images_ready === "boolean") &&
      (typeof value.comments_enabled === "undefined" || typeof value.comments_enabled === "boolean") &&
      (typeof value.likes_enabled === "undefined" || typeof value.likes_enabled === "boolean") &&
      (typeof value.auto_comment_likes_enabled === "undefined" || typeof value.auto_comment_likes_enabled === "boolean") &&
      (typeof value.replies_enabled === "undefined" || typeof value.replies_enabled === "boolean") &&
      (typeof value.visual_ready === "undefined" || typeof value.visual_ready === "boolean") &&
      (typeof value.visual_reason === "undefined" || typeof value.visual_reason === "string") &&
      (typeof value.publish_enabled === "undefined" || typeof value.publish_enabled === "boolean") &&
      (typeof value.memory_scopes === "undefined" || (Array.isArray(value.memory_scopes) &&
        value.memory_scopes.every((scope) => ["works", "comments", "notices"].includes(scope)))) &&
      (typeof value.reason === "undefined" || typeof value.reason === "string");
  }
  function douyinWebReadEnabled(value) { return value?.read_enabled === true; }
  function douyinWebReadScope(value) { return value?.read_scope === "home_and_videos" ? "home_and_videos" : "home"; }
  function douyinWebPlaybackEnabled(value) { return douyinWebReadEnabled(value) && douyinWebReadScope(value) === "home_and_videos" && value?.playback_enabled === true; }
  function douyinWebAudioEnabled(value) { return douyinWebReadEnabled(value) && douyinWebReadScope(value) === "home_and_videos" && value?.audio_enabled === true; }
  function douyinWebVisualEnabled(value) { return douyinWebReadEnabled(value) && douyinWebReadScope(value) === "home_and_videos" && value?.visual_enabled === true; }
  function douyinWebCommentsEnabled(value) { return douyinWebReadEnabled(value) && douyinWebReadScope(value) === "home_and_videos" && value?.comments_enabled === true; }
  function douyinWebLikesEnabled(value) { return douyinWebReadEnabled(value) && douyinWebReadScope(value) === "home_and_videos" && value?.likes_enabled === true; }
  function douyinWebRepliesEnabled(value) { return douyinWebCommentsEnabled(value) && value?.replies_enabled === true; }
  function douyinWebPublishEnabled(value) { return value?.state === "saved" && value?.publish_enabled === true; }
  function stopDouyinWebLoginPolling(current = apps) {
    const web = current?.douyinWebLogin;
    if (!web) return;
    window.clearTimeout(web.poll);
    web.poll = 0;
    web.generation += 1;
    web.loading = false;
    web.applying = "";
  }
  function stopDouyinInteractionWork(current = apps) {
    const work = current?.douyinInteractions;
    if (!work) return;
    // Invalidate reads/actions from a closed or hidden app sheet. Keep the
    // visible page for a quick reopen. A submitted cancellation remains busy:
    // allowing a duplicate cancel could race the native worker. Other old
    // operations detach, so a late finally block cannot leave fresh controls
    // disabled after close/reopen.
    work.epoch += 1;
    work.readID += 1;
    work.reading = false;
    work.pending = new Map([...work.pending].filter(([, pending]) => pending.has("cancel")));
  }
  function shouldPollDouyinWebLogin(current, value) {
    return current === apps && activeView === "apps" && $("#app-configuration").open && current.openID === "douyin" &&
      (appAccountVisible("douyin") || appConfiguration?.section === "browse") && value?.active === true;
  }
  function scheduleDouyinWebLoginPoll(current) {
    const web = current?.douyinWebLogin;
    if (!web || document.hidden || !shouldPollDouyinWebLogin(current, web.value) || web.poll) return;
    const generation = web.generation;
    web.poll = window.setTimeout(() => {
      web.poll = 0;
      if (current === apps && web.generation === generation) void loadDouyinWebLogin(current);
    }, 1800);
  }
  async function loadDouyinWebLogin(current = apps) {
    const web = current?.douyinWebLogin;
    if (!web || current !== apps || web.loading || web.applying) return;
    if (!current.catalog?.some((item) => item.id === "douyin" && item.source_available) && !current.registered?.some((item) => item.id === "douyin")) return;
    const generation = web.generation;
    web.loading = true;
    try {
      const value = await request("/api/local/apps/douyin/web-login");
      if (current !== apps || web.generation !== generation) return;
      if (!validDouyinWebLogin(value)) throw new Error("网页登录状态返回格式无效，请刷新后重试。");
      web.value = value;
      web.loaded = true;
      web.error = "";
      // The owner already signed in inside the owned browser. Close it and
      // save the profile without another click; the attempt id keeps this
      // from repeating.
      if (value.signed_in && value.attempt_id && value.attempt_kind !== "creator_works" &&
          value.attempt_id !== web.autoAttempt && !web.applying) {
        web.autoAttempt = value.attempt_id;
        // updateDouyinWebLogin advances the generation, so clear the loading
        // flag before handing over or the poll would stay blocked.
        web.loading = false;
        void updateDouyinWebLogin(current, "confirm", { automatic: true });
        return;
      }
    } catch (error) {
      if (current !== apps || web.generation !== generation || appSessionExpired([{ status: "rejected", reason: error }])) return;
      web.error = error.message || "网页登录状态暂不可读。";
      web.loaded = true;
    } finally {
      if (current === apps && web.generation === generation) {
        web.loading = false;
        if (shouldPollDouyinWebLogin(current, web.value)) scheduleDouyinWebLoginPoll(current);
        renderApps();
      }
    }
  }
  function douyinWebLoginSummary(value) {
    if (value?.detached) return ["抖音已撤下", "重新登记后可使用。"];
    if (value?.paused) {
      const note = value.state === "unconfigured" ? "开启后可接入账号。" : "开启后恢复网页功能。";
      return ["抖音应用已关闭", note];
    }
    const states = {
      unconfigured: ["尚未接入抖音账号", "点击“接入抖音账号”打开独立网页窗口；完成登录后返回保存。"],
      login_open: ["网页登录窗口已打开", "请在新窗口完成登录；保存前不会把它当作已登录。"],
      unconfirmed: ["网页登录资料待核对", "资料已保留，重新打开窗口核对登录后再保存。"],
      saved: ["网页登录资料已保存", ""],
    };
    if (value?.attempt_id && value.attempt_kind === "creator_works")
      return ["创作者中心登录窗口已打开", "请在窗口里确认能看到本人作品，再点击“我已完成登录，保存”。"];
    if (value?.signed_in && value.attempt_id && value.state === "login_open") return ["已检测到登录", "正在关闭登录窗口并保存资料，请稍候。"];
    if (value?.state === "unconfirmed" && value.attempt_id) return ["等待主人确认", "请确认新窗口已完成登录，再保存资料。"];
    return states[value?.state] || ["网页登录状态暂不可读", "刷新后可重新查看。"];
  }
  async function updateDouyinWebLogin(current, action, options = {}) {
    const web = current?.douyinWebLogin, value = web?.value;
    if (!web || !value || current !== apps || web.applying || !Number.isFinite(Number(value.revision))) return;
    if ((action === "confirm" || action === "cancel") && !value.attempt_id) return;
    const generation = ++web.generation;
    window.clearTimeout(web.poll); web.poll = 0;
    // A status poll from the previous generation can still be in flight.
    // Its finally block will not run for this generation, so release its
    // loading flag before the action takes over.
    web.loading = false;
    web.applying = action; web.error = "";
    renderApps();
    const body = { action, revision: value.revision };
    if (action === "begin" || action === "clear" || action === "begin_creator" || action === "begin_creator_works") body.approve_profile = true;
    if (action === "confirm" || action === "cancel") body.attempt_id = value.attempt_id;
    if (action === "set_read") {
      body.allow_read = options.allowRead === true;
      if (options.allowRead === true && options.explicitReadScope === true) body.read_scope = options.readScope === "home_and_videos" ? "home_and_videos" : "home";
      if (typeof options.allowPlayback === "boolean") body.allow_playback = options.allowPlayback;
      if (typeof options.allowAudio === "boolean") body.allow_audio = options.allowAudio;
      if (typeof options.allowVisual === "boolean") body.allow_visual = options.allowVisual;
      if (typeof options.allowComments === "boolean") body.allow_comments = options.allowComments;
    }
    if (action === "set_works") body.allow_works = options.allowWorks === true;
    if (action === "set_images") body.allow_images = options.allowImages === true;
    if (action === "set_memory") {
      body.memory_scope = options.memoryScope;
      body.allow_memory = options.allowMemory === true;
    }
    if (action === "set_publish") body.allow_publish = options.allowPublish === true;
    if (action === "set_interactions") {
      if (typeof options.allowLikes === "boolean") body.allow_likes = options.allowLikes;
      if (typeof options.allowReplies === "boolean") body.allow_replies = options.allowReplies;
    }
    if (action === "set_auto_comment_likes") body.allow_auto_comment_likes = options.allowAutoCommentLikes === true;
    let reloadAfterConflict = false;
    try {
      const updated = await request("/api/local/apps/douyin/web-login", { method: "POST", body: JSON.stringify(body) });
      if (current !== apps || web.generation !== generation) return;
      if (!validDouyinWebLogin(updated)) throw new Error("网页登录状态返回格式无效，请刷新后重试。");
      web.value = updated;
      web.loaded = true;
      let feedback = action === "clear" ? "已移除本机网页登录资料。" : action === "cancel" ? "已取消本次网页登录。" : action === "confirm" ? (options.automatic ? "已检测到登录完成，窗口已自动关闭并保存。" : "网页登录资料已保存。") : ["begin_creator", "begin_creator_works"].includes(action) ? "已打开创作者中心登录窗口。" : "已打开网页登录窗口。";
      if (action === "pause" || action === "resume") feedback = updated.paused ? "已关闭抖音应用。" : "已开启抖音应用。";
      if (action === "detach" || action === "attach") {
        feedback = updated.detached ? "已撤下抖音。" : "已重新登记抖音，网页能力仍暂停。";
        await loadApps();
        if (current !== apps || web.generation !== generation) return;
      }
      if (action === "set_works") feedback = updated.works_enabled ? "已允许读取本人作品。" : "已停止读取本人作品。";
      if (action === "set_images") feedback = updated.images_enabled ? "已允许分析本人公开图文图片。" : "已停止本人图文图片分析。";
      if (action === "set_memory") feedback = options.allowMemory ? "已保存工作站按需检索授权。" : "已撤销工作站按需检索授权。";
      if (action === "set_read") {
        if (typeof options.allowComments === "boolean") feedback = options.allowComments ? "已允许读取视频评论。" : "已停止读取视频评论。";
        else if (typeof options.allowAudio === "boolean") feedback = options.allowAudio ? "已允许本机转写视频音轨。" : "已停止视频音轨转写。";
        else if (typeof options.allowVisual === "boolean") feedback = options.allowVisual ? "已允许使用本机视觉分析视频画面。" : "已停止视频画面分析。";
        else if (typeof options.allowPlayback === "boolean") feedback = options.allowPlayback ? "已允许静音观察视频播放。" : "已停止静音播放观察。";
        else feedback = options.allowRead ? (options.readScope === "home_and_videos" ? "已允许读取首页及视频页文字。" : "已允许读取抖音首页网页文字。") : "已停止网页读取。";
      }
      if (action === "set_publish") feedback = options.allowPublish ? "已允许普通账号发布。" : "已停止普通账号发布。";
      if (action === "set_interactions") {
        feedback = typeof options.allowReplies === "boolean"
          ? (options.allowReplies ? "已允许回复视频评论。" : "已停止回复视频评论。")
          : (options.allowLikes ? "已允许视频点赞任务。" : "已停止视频点赞任务。");
      }
      if (action === "set_auto_comment_likes") feedback = updated.auto_comment_likes_enabled
        ? "已开启自动点赞；正在建立已有评论基线，完成后才开始点赞新评论。基线期间纳入的评论不会补赞。"
        : "已关闭新评论自动点赞；历史批量任务可单独操作。";
      appFeedback(feedback);
    } catch (error) {
      if (current === apps && web.generation === generation && !appSessionExpired([{ status: "rejected", reason: error }])) {
        web.error = error.message || "网页登录操作未完成。";
        reloadAfterConflict = error.status === 409;
        // Inline failures stay beside their controls; conflict feedback remains
        // visible after the automatic reload replaces the inline state.
        appFeedback(reloadAfterConflict ? web.error : "", reloadAfterConflict);
      }
    } finally {
      if (current === apps && web.generation === generation) {
        web.applying = "";
        if (reloadAfterConflict) await loadDouyinWebLogin(current);
        else {
          if (shouldPollDouyinWebLogin(current, web.value)) scheduleDouyinWebLoginPoll(current);
          renderApps();
        }
      }
    }
  }
  function douyinWebLoginRow(current, listing, section = "") {
    if (!listing?.source_available && !current.registered?.some((item) => item.id === "douyin")) return null;
    const web = current.douyinWebLogin, value = web.value;
    const [title, note] = douyinWebLoginSummary(value);
    const row = appElement("section", "", "app-layer publication-layer douyin-web-login");
    const detail = appElement("div", "", "publication-detail");
    detail.append(appElement("strong", title));
    if (note) detail.append(appElement("p", note));
    if (section === "account" && value?.confirmed_at) {
      const confirmed = new Date(value.confirmed_at);
      if (Number.isFinite(confirmed.getTime())) detail.append(appElement("p", `最近主人确认：${confirmed.toLocaleString()}`, "publication-reference"));
    }
    if (value?.reason) detail.append(appElement("p", value.reason, "publication-authorization-note"));
    if (web.error) detail.append(appElement("p", web.error, "publication-feedback is-warn"));
    const actions = appElement("div", "", "publication-actions douyin-web-login-actions");
    const publishActions = appElement("div", "", "publication-actions");
    const readActions = appElement("div", "", "publication-actions");
    const interactionActions = appElement("div", "", "publication-actions");
    actions.classList.add("permission-account-group");
    publishActions.classList.add("permission-autonomous-group");
    readActions.classList.add("permission-readonly-group");
    interactionActions.classList.add("permission-autonomous-group");
    const busy = Boolean(web.loading || web.applying);
    const available = value?.available !== false;
    if (section === "account" && value?.state === "saved" && !value.detached) {
      const memory = appElement("div", "", "douyin-memory-grants");
      memory.append(appElement("strong", "工作站按需记忆"));
      const scopes = [
        ["works", "本人作品文字", value.works_enabled],
        ["comments", "本人作品评论", value.works_enabled && value.comments_enabled],
        ["notices", "互动通知文字与元数据", value.notice_agent_enabled && value.notice_bound],
      ];
      for (const [scope, label, sourceAllowed] of scopes) {
        const checkbox = document.createElement("input");
        checkbox.type = "checkbox";
        checkbox.checked = value.memory_scopes?.includes(scope) === true;
        checkbox.disabled = busy || (!checkbox.checked && (value.paused || !sourceAllowed));
        checkbox.addEventListener("change", () => {
          void updateDouyinWebLogin(current, "set_memory", { memoryScope: scope, allowMemory: checkbox.checked });
        });
        const row = appElement("label", "", "switch-row");
        row.append(checkbox, appElement("span", label));
        memory.append(row);
      }
      detail.append(memory);
    }
    if (!web.loaded && !web.loading) {
      const retry = appElement("button", "读取网页登录状态", "button compact quiet");
      retry.type = "button"; retry.addEventListener("click", () => { void loadDouyinWebLogin(current); }); actions.append(retry);
    } else if (value?.detached) {
      const attach = appElement("button", "重新登记抖音", "button compact secondary");
      attach.type = "button"; attach.disabled = busy;
      attach.addEventListener("click", () => { void updateDouyinWebLogin(current, "attach"); });
      actions.append(attach);
    } else if (value) {
      if (value.paused || (value.state === "saved" && !value.attempt_id)) {
        const action = value.paused ? "resume" : "pause";
        const appEnabled = document.createElement("input");
        appEnabled.type = "checkbox"; appEnabled.checked = !value.paused; appEnabled.disabled = busy;
        appEnabled.setAttribute("role", "switch");
        appEnabled.addEventListener("change", () => { void updateDouyinWebLogin(current, action); });
        const appEnabledLabel = appElement("label", "", "switch-row");
        appEnabledLabel.append(appEnabled, appElement("span", "启用抖音应用"));
        actions.append(appEnabledLabel);
      }
      if (!value.paused && (!value.attempt_id || value.state === "saved")) {
        const begin = appElement("button", web.applying === "begin" ? "正在打开…" : value.state === "saved" ? "重新打开登录窗口" : "接入抖音账号", "button compact primary");
        begin.type = "button"; begin.disabled = busy || !available;
        begin.addEventListener("click", () => { void updateDouyinWebLogin(current, "begin", {}); }); actions.append(begin);
      }
      if (!value.paused && value.state === "unconfirmed" && !value.attempt_id && (!section || section === "account" || section === "browse")) {
        const creator = appElement("button", "重新打开创作者登录窗口", "button compact secondary");
        creator.type = "button"; creator.disabled = busy || !available;
        creator.addEventListener("click", () => { void updateDouyinWebLogin(current, "begin_creator_works"); });
        actions.append(creator);
      }
      if (value.attempt_id) {
        const confirm = appElement("button", web.applying === "confirm" ? "正在保存…" : "我已完成登录，保存", "button compact primary");
        confirm.type = "button"; confirm.disabled = busy;
        confirm.addEventListener("click", () => { void updateDouyinWebLogin(current, "confirm", {}); });
        const cancel = appElement("button", web.applying === "cancel" ? "正在取消…" : "取消本次登录", "button compact quiet");
        cancel.type = "button"; cancel.disabled = busy;
        cancel.addEventListener("click", () => { void updateDouyinWebLogin(current, "cancel", {}); });
        actions.append(confirm, cancel);
      }
      if (["saved", "unconfirmed"].includes(value.state)) {
        const clear = appElement("button", web.applying === "clear" ? "正在移除…" : "移除网页登录资料", "button compact quiet");
        clear.type = "button"; clear.disabled = busy;
        clear.addEventListener("click", () => { void updateDouyinWebLogin(current, "clear", {}); }); actions.append(clear);
      }
      if (!value.attempt_id) {
        const detach = appElement("button", "撤下抖音", "button compact quiet");
        detach.type = "button"; detach.disabled = busy;
        detach.title = "停止使用抖音，保留登录资料、接入版本和历史任务";
        detach.addEventListener("click", () => { void updateDouyinWebLogin(current, "detach"); });
        actions.append(detach);
      }
      if (!value.paused && value.state === "saved" && !value.active && !value.attempt_id) {
        if (!section || section === "browse") {
          const works = document.createElement("input");
          works.type = "checkbox";
          works.checked = value.works_enabled === true;
          works.disabled = busy || (!works.checked && !available);
          works.addEventListener("change", () => { void updateDouyinWebLogin(current, "set_works", { allowWorks: works.checked }); });
          const worksLabel = appElement("label", "", "switch-row");
          worksLabel.append(works, appElement("span", "允许读取本人作品"));
          readActions.append(worksLabel);
          const creatorWorksLogin = memoryButton("登录创作者中心以读取本人作品", "button compact quiet", () => void updateDouyinWebLogin(current, "begin_creator_works"));
          creatorWorksLogin.disabled = busy || !available;
          readActions.append(creatorWorksLogin);
          if (works.checked) {
            const images = document.createElement("input");
            images.type = "checkbox";
            images.checked = value.images_enabled === true;
            images.disabled = busy || (!images.checked && (!available || value.images_ready !== true));
            images.addEventListener("change", () => { void updateDouyinWebLogin(current, "set_images", { allowImages: images.checked }); });
            const imagesLabel = appElement("label", "", "switch-row");
            imagesLabel.append(images, appElement("span", "允许分析本人公开图文图片"));
            readActions.append(imagesLabel);
            if (value.images_ready !== true) detail.append(appElement("p", "图片分析需先启用媒体理解工具。", "publication-authorization-note"));
          }
        }
        const publishEnabled = douyinWebPublishEnabled(value);
        const publish = document.createElement("input");
        publish.type = "checkbox";
        publish.checked = publishEnabled;
        publish.disabled = busy || (!publishEnabled && !available);
        publish.setAttribute("aria-label", "允许普通账号发布");
        publish.addEventListener("change", () => { void updateDouyinWebLogin(current, "set_publish", { allowPublish: publish.checked }); });
        const publishLabel = appElement("label", "", "switch-row");
        publishLabel.append(publish, appElement("span", web.applying === "set_publish" ? "正在保存发布许可…" : "允许普通账号发布"));
        const creator = appElement("button", web.applying === "begin_creator" ? "正在打开…" : "登录创作者中心", "button compact secondary");
        creator.type = "button";
        creator.disabled = busy || !publishEnabled || !available;
        creator.addEventListener("click", () => { void updateDouyinWebLogin(current, "begin_creator", {}); });
        if (!section || section === "publications") detail.append(appElement("p", "每次发布需确认作品与可见范围；结果未知时只核对原任务。", "publication-authorization-note"));
        publishActions.append(publishLabel, creator);
        const readEnabled = douyinWebReadEnabled(value);
        const read = document.createElement("input");
        read.type = "checkbox"; read.checked = readEnabled;
        read.disabled = busy || (!readEnabled && !available);
        read.setAttribute("role", "switch");
        read.addEventListener("change", () => { void updateDouyinWebLogin(current, "set_read", { allowRead: read.checked }); });
        const readLabel = appElement("label", "", "switch-row");
        readLabel.append(read, appElement("span", web.applying === "set_read" ? "正在保存网页读取许可…" : "允许读取首页文字"));
        readActions.append(readLabel);
        if (readEnabled) {
          const scope = document.createElement("select");
          scope.className = "douyin-web-read-scope";
          scope.setAttribute("aria-label", "读取范围");
          scope.disabled = busy;
          scope.append(new Option("仅首页文字", "home"), new Option("首页及视频页文字", "home_and_videos"));
          scope.value = douyinWebReadScope(value);
          scope.addEventListener("change", () => { void updateDouyinWebLogin(current, "set_read", { allowRead: true, readScope: scope.value, explicitReadScope: true }); });
          const scopeLabel = appElement("label", "读取范围", "douyin-web-read-scope-label");
          scopeLabel.append(scope);
          readActions.append(scopeLabel);
          if (douyinWebReadScope(value) === "home_and_videos") {
            const playbackLabel = appElement("label", "", "douyin-web-media-label douyin-web-playback-label");
            const playback = document.createElement("input");
            playback.type = "checkbox";
            playback.checked = douyinWebPlaybackEnabled(value);
            playback.disabled = busy || (!playback.checked && !available);
            playback.addEventListener("change", () => { void updateDouyinWebLogin(current, "set_read", { allowRead: true, readScope: "home_and_videos", explicitReadScope: true, allowPlayback: playback.checked }); });
            playbackLabel.append(playback, appElement("span", "允许静音观察视频播放"));
            readActions.append(playbackLabel);
            const audioLabel = appElement("label", "", "douyin-web-media-label douyin-web-audio-label");
            const audio = document.createElement("input");
            audio.type = "checkbox";
            audio.checked = douyinWebAudioEnabled(value);
            audio.disabled = busy || (!audio.checked && !available);
            audio.addEventListener("change", () => { void updateDouyinWebLogin(current, "set_read", { allowRead: true, readScope: "home_and_videos", explicitReadScope: true, allowAudio: audio.checked }); });
            audioLabel.append(audio, appElement("span", "允许本机转写视频音轨"));
            readActions.append(audioLabel);
            const visualLabel = appElement("label", "", "douyin-web-media-label douyin-web-visual-label");
            const visual = document.createElement("input");
            visual.type = "checkbox";
            visual.checked = douyinWebVisualEnabled(value);
            visual.disabled = busy || (!visual.checked && (!available || value.visual_ready !== true));
            visual.addEventListener("change", () => { void updateDouyinWebLogin(current, "set_read", { allowRead: true, readScope: "home_and_videos", explicitReadScope: true, allowVisual: visual.checked }); });
            visualLabel.append(visual, appElement("span", "允许本机分析视频画面"));
            readActions.append(visualLabel);
            const commentsLabel = appElement("label", "", "douyin-web-media-label douyin-web-comments-label");
            const comments = document.createElement("input");
            comments.type = "checkbox";
            comments.checked = douyinWebCommentsEnabled(value);
            comments.disabled = busy || (!comments.checked && !available);
            comments.addEventListener("change", () => { void updateDouyinWebLogin(current, "set_read", { allowRead: true, readScope: "home_and_videos", explicitReadScope: true, allowComments: comments.checked }); });
            commentsLabel.append(comments, appElement("span", "允许读取视频评论"));
            readActions.append(commentsLabel);
            const likesLabel = appElement("label", "", "douyin-web-media-label douyin-web-likes-label");
            const likes = document.createElement("input");
            likes.type = "checkbox";
            likes.checked = douyinWebLikesEnabled(value);
            likes.disabled = busy || (!likes.checked && !available);
            likes.setAttribute("aria-label", "允许视频点赞任务");
            likes.addEventListener("change", () => { void updateDouyinWebLogin(current, "set_interactions", { allowLikes: likes.checked }); });
            likesLabel.append(likes, appElement("span", web.applying === "set_interactions" ? "正在保存互动许可…" : "允许视频点赞任务"));
            interactionActions.append(likesLabel);
            const repliesLabel = appElement("label", "", "douyin-web-media-label douyin-web-replies-label");
            const replies = document.createElement("input");
            replies.type = "checkbox";
            replies.checked = douyinWebRepliesEnabled(value);
            replies.disabled = busy || (!replies.checked && (!available || !douyinWebCommentsEnabled(value)));
            replies.setAttribute("aria-label", "保留回复评论许可，当前暂停发送");
            replies.addEventListener("change", () => { void updateDouyinWebLogin(current, "set_interactions", { allowReplies: replies.checked }); });
            repliesLabel.append(replies, appElement("span", web.applying === "set_interactions" ? "正在保存互动许可…" : "允许按作品与评论关系提交回复"));
            interactionActions.append(repliesLabel);
            if ((!section || section === "browse") && value.visual_ready !== true) detail.append(appElement("p", "画面分析需先启用媒体理解工具。", "publication-authorization-note"));
          }
        }
      }
    }
    for (const [id, group] of [["account", actions], ["publications", publishActions], ["browse", readActions], ["interactions", interactionActions]]) {
      if (section && section !== id && !(section === "browse" && id === "account" && value?.attempt_id)) continue;
      if (group.childElementCount) detail.append(group);
      else if (section && section !== "account") detail.append(appElement("p", id === "interactions" ? "互动许可需要已确认的登录资料和视频页读取授权。" : "请先在「账号与授权」确认网页登录并恢复网页能力。"));
    }
    row.append(appElement("h5", "网页登录"), detail);
    return row;
  }
  function douyinWorkbenchLoginStrip(current, view) {
    const value = current.douyinWebLogin.value;
    const [title, note] = douyinWebLoginSummary(value);
    const ready = value?.state === "saved" && value?.available === true && !value?.paused && !value?.detached;
    const strip = appElement("section", "", "douyin-login-strip");
    const copy = appElement("div", "", "douyin-login-strip-copy");
    copy.append(appElement("strong", title));
    if (!ready && note) copy.append(appElement("p", note));
    if (current.douyinWebLogin.error) copy.append(appElement("p", current.douyinWebLogin.error, "is-warn"));
    strip.append(copy, memoryButton("账号与授权", "button compact secondary", () => openDouyinWorkbenchSection(view, "account")));
    return strip;
  }
  function douyinAutoCommentLikesRow(current) {
    const web = current.douyinWebLogin, value = web.value;
    const enabled = value?.auto_comment_likes_enabled === true;
    const supported = typeof value?.auto_comment_likes_enabled === "boolean";
    const ready = value?.state === "saved" && !value?.attempt_id && value?.available === true &&
      !value?.paused && !value?.detached && value?.works_enabled === true && value?.comments_enabled === true;
    const row = appElement("section", "", "app-layer douyin-auto-comment-likes");
    row.append(appElement("h4", "新评论自动点赞"));
    const label = appElement("label", "", "switch-row");
    const input = document.createElement("input");
    input.type = "checkbox";
    input.checked = enabled;
    input.disabled = Boolean(web.loading || web.applying) || !supported || (!enabled && !ready);
    input.addEventListener("change", () => { void updateDouyinWebLogin(current, "set_auto_comment_likes", { allowAutoCommentLikes: input.checked }); });
    label.append(input, appElement("span", "开启自动点赞"));
    row.append(label);
    const note = !supported ? "当前不可启用。" : !ready && !enabled ? "需先登录并允许读取本人作品和评论。" : !enabled ? "开启后先记录现有评论，只点赞后续新评论。" : "";
    if (note) row.append(appElement("p", note, "app-scope-note"));
    return row;
  }
  function douyinAutoCommentLikesPanel(view) {
    const panel = appElement("section", "", "app-layer douyin-auto-comment-likes-progress");
    const summary = appElement("p", "正在读取点赞任务状态…", "app-scope-note");
    const automatic = appElement("p", "", "app-scope-note");
    const actions = appElement("div", "", "publication-actions");
    const feedback = appElement("p", "", "apps-feedback");
    feedback.setAttribute("role", "status");
    const progress = appElement("div", "", "douyin-like-progress");
    const uncoveredNote = appElement("p", "", "app-scope-note");
    const controller = new AbortController();
    view.douyinAutoLikeAbort = controller;
    let status = null, loading = false, mutating = false, poll = 0;
    const active = () => appConfiguration === view && view.section === "interactions" && panel.isConnected && !controller.signal.aborted;
    controller.signal.addEventListener("abort", () => window.clearTimeout(poll), { once: true });
    const amount = (value) => Number.isFinite(Number(value)) ? Math.max(0, Number(value)) : 0;
    const autoLabel = { off: "已关闭", arming: "正在建立基线", active: "运行中" };
    const batchLabel = { idle: "未开始", running: "运行中", cancelled: "已停止", complete: "已完成", error: "出错，可续办" };
    function scheduleRefresh() {
      window.clearTimeout(poll);
      if (active() && (status?.batch?.state === "running" || status?.auto?.state === "arming" || status?.auto?.state === "active")) {
        poll = window.setTimeout(() => void refreshStatus(true), status?.batch?.state === "running" ? 2500 : 10000);
      }
    }
    function render() {
      const batch = status?.batch || {};
      const state = batch.state || "idle";
      const ready = status?.catalog_state === "complete" && amount(status?.eligible_works) > 0;
      start.disabled = loading || mutating || !ready || state === "running";
      start.textContent = mutating ? "正在提交…" : state === "cancelled" || state === "error" ? "继续批量任务" : "一键点赞全部评论";
      stop.disabled = loading || mutating || state !== "running";
      stop.hidden = state !== "running";
      refresh.disabled = loading || mutating;
      summary.textContent = !status ? "正在读取点赞任务状态…" : `历史批量：${batchLabel[state] || "待核对"} · 可处理作品 ${amount(status.eligible_works)} 件${!ready && status.reason ? " · " + status.reason : ""}`;
      const auto = status?.auto || {};
      automatic.textContent = `新评论自动点赞：${autoLabel[auto.state] || (status?.enabled ? "待核对" : "已关闭")} · 基线 ${amount(auto.baseline_completed_works)}/${amount(auto.baseline_total_works)} 件${auto.last_error ? " · " + auto.last_error : ""}`;
      const delayMin = amount(batch.delay_min_ms), delayMax = amount(batch.delay_max_ms);
      const failed = Object.values(status?.works || {}).reduce((total, counts) => total + amount(counts?.failed), 0);
      progress.replaceChildren(
        appElement("span", `作品 ${amount(batch.completed_works)}/${amount(batch.total_works)}`, "douyin-like-metric"),
        appElement("span", `已查看 ${amount(batch.seen)} 条`, "douyin-like-metric"),
        appElement("span", `已提交 ${amount(batch.submitted)} 次`, "douyin-like-metric"),
        appElement("span", `结果未知 ${amount(batch.unverified)} 次`, "douyin-like-metric"),
        appElement("span", `账本失败 ${failed} 条`, "douyin-like-metric")
      );
      progress.setAttribute("aria-label", `批量任务进度，作品 ${amount(batch.completed_works)} / ${amount(batch.total_works)}，已查看 ${amount(batch.seen)} 条，已提交 ${amount(batch.submitted)} 次，结果未知 ${amount(batch.unverified)} 次，账本失败 ${failed} 条`);
      const reasons = new Map();
      for (const item of Array.isArray(status?.uncovered_works) ? status.uncovered_works : []) {
        const reason = String(item?.reason || "原因待核对");
        reasons.set(reason, (reasons.get(reason) || 0) + 1);
      }
      const details = [];
      if (delayMin && delayMax) details.push(`随机间隔 ${(delayMin / 1000).toFixed(1)}–${(delayMax / 1000).toFixed(1)} 秒`);
      if (batch.work_id) details.push(`当前作品 ${batch.work_id}`);
      if (batch.root_comment_id) details.push(`当前主楼 ${batch.root_comment_id}`);
      if (batch.cursor) details.push("已保存续页位置");
      if (batch.last_error) details.push(`错误：${batch.last_error}`);
      if (reasons.size) details.push("未覆盖：" + Array.from(reasons, ([reason, count]) => `${reason} ${count} 件`).join("；"));
      uncoveredNote.textContent = details.join(" · ");
      uncoveredNote.hidden = !details.length;
    }
    async function refreshStatus(silent = false) {
      if (loading || mutating) return;
      loading = true; if (!silent) render();
      try {
        const nextStatus = await request("/api/local/apps/douyin/auto-comment-likes", { signal: controller.signal });
        if (!active()) return;
        if (!nextStatus || typeof nextStatus.enabled !== "boolean" || !nextStatus.batch || !nextStatus.auto) throw new Error("点赞进度返回格式无效。");
        status = nextStatus;
        if (!silent) feedback.textContent = "";
      } catch (error) {
        if (active() && !appSessionExpired([{ status: "rejected", reason: error }])) feedback.textContent = error.message;
      } finally { if (active()) { loading = false; render(); scheduleRefresh(); } }
    }
    async function changeBatch(action) {
      if (mutating || loading || !status) return;
      mutating = true; feedback.textContent = action === "cancel_all" ? "正在停止历史批量任务…" : "正在启动历史批量任务…"; render();
      try {
        const next = await request("/api/local/apps/douyin/auto-comment-likes", { method: "POST", signal: controller.signal,
          body: JSON.stringify({ action }) });
        if (!active()) return;
        if (!next || !next.batch || !next.auto) throw new Error("批量任务状态返回格式无效，请刷新核对账本。");
        status = next;
        feedback.textContent = action === "cancel_all" ? "正在停止，完成当前操作后保存位置。" : "已启动，进度将自动刷新。";
      } catch (error) {
        if (active() && !appSessionExpired([{ status: "rejected", reason: error }])) feedback.textContent = error.message + "；请刷新账本核对状态。";
      } finally { if (active()) { mutating = false; render(); scheduleRefresh(); } }
    }
    const refresh = memoryButton("刷新进度", "button compact secondary", () => void refreshStatus());
    const start = memoryButton("一键点赞全部评论", "button compact primary", () => void changeBatch("start_all"));
    const stop = memoryButton("停止批量任务", "button compact secondary", () => void changeBatch("cancel_all"));
    actions.append(start, stop, refresh);
    panel.append(appElement("h4", "历史评论批量点赞"),
      appElement("p", "仅处理已核对公开视频的主评论和可验证子评论。", "app-scope-note"),
      summary, automatic, actions, progress, uncoveredNote, feedback);
    render();
    void refreshStatus();
    return panel;
  }
  function parseBilibiliVideos(value) {
    const unique = new Set();
    const invalid = [];
    for (const item of String(value || "").split(/[\s,，;；]+/).filter(Boolean)) {
      const match = /^bv([0-9a-z]{10})$/i.exec(item);
      if (!match) { invalid.push(item); continue; }
      unique.add("BV" + match[1]);
    }
    return { videos: Array.from(unique), invalid };
  }
  function bilibiliDraftFrom(settings) {
    return {
      revision: Number(settings?.revision || 0),
      enabled: Boolean(settings?.enabled),
      commentsEnabled: Boolean(settings?.comments_enabled),
      audioEnabled: Boolean(settings?.audio_enabled),
      browserEnabled: Boolean(settings?.browser_enabled),
      playbackEnabled: Boolean(settings?.playback_enabled),
      videos: Array.isArray(settings?.videos) ? settings.videos.join("\n") : "",
      dirty: false,
    };
  }
  function bilibiliPublicRow(record) {
    if (record.id !== "bilibili" || !apps.registered?.some((item) => item.id === "bilibili")) return null;
    const current = apps;
    const row = appElement("div", "", "app-layer");
    const detail = appElement("div", "");
    const settings = apps.bilibiliPublic;
    const draft = apps.bilibiliDraft || bilibiliDraftFrom(settings);
    if (!apps.bilibiliDraft) apps.bilibiliDraft = draft;
    const browserAvailable = settings?.browser_available === true;
    const audioAvailable = settings?.audio_available === true;
    const browserActive = Boolean(settings?.enabled && settings?.browser_enabled);
    const playbackAvailable = typeof settings?.playback_available === "boolean" ? settings.playback_available : browserAvailable;
    const playbackActive = Boolean(settings?.enabled && settings?.browser_enabled && settings?.playback_enabled);
    detail.append(
      appElement("strong", settings ? (settings.enabled ? `已授权 · ${settings.videos.length} 条稿件${settings.audio_enabled ? (audioAvailable ? " · 音轨已启用" : " · 音轨待配置") : ""}${settings.comments_enabled ? " · 评论已启用" : ""}${browserActive ? " · 独立浏览器已启用" : ""}${playbackActive ? " · 播放验证已启用" : ""}` : "读取未启用") : "读取设置暂不可用"),
      appElement("p", "匿名读取已列出的 B 站视频标题和投稿者简介。独立浏览器可读取获准页面的文字。")
    );
    if (apps.bilibiliError) detail.append(appElement("small", apps.bilibiliError));
    const form = appElement("form", "", "details-grid");
    const videos = document.createElement("textarea");
    videos.rows = 3;
    videos.placeholder = "每个 BV 号一行，也可用空格或逗号分隔";
    videos.value = draft.videos;
    videos.setAttribute("aria-label", "允许读取的视频 BV 号");
    videos.addEventListener("input", () => { draft.videos = videos.value; draft.dirty = true; });
    const enabled = document.createElement("input");
    enabled.type = "checkbox";
    enabled.checked = draft.enabled;
    const comments = document.createElement("input");
    comments.type = "checkbox";
    comments.checked = draft.commentsEnabled;
    const commentsLabel = appElement("label", "", "switch-row");
    commentsLabel.append(comments, appElement("span", "读取公开一级评论"));
    comments.addEventListener("change", () => { draft.commentsEnabled = comments.checked; draft.dirty = true; });
    const audio = document.createElement("input");
    audio.type = "checkbox";
    audio.checked = draft.audioEnabled;
    const audioLabel = appElement("label", "", "switch-row");
    audioLabel.append(audio, appElement("span", "使用本机语音识别读取音轨"));
    audio.addEventListener("change", () => { draft.audioEnabled = audio.checked; draft.dirty = true; });
    const audioNote = appElement("small", audioAvailable ? "按时间分段转写获准公开视频的音轨。" : "需准备 FFmpeg 和本机语音识别后端。");
    const browser = document.createElement("input");
    browser.type = "checkbox";
    browser.checked = draft.browserEnabled;
    browser.setAttribute("aria-label", "使用独立浏览器读取页面文本");
    const playback = document.createElement("input");
    playback.type = "checkbox";
    playback.checked = draft.playbackEnabled;
    playback.setAttribute("aria-label", "允许独立浏览器验证视频播放");
    const syncGrantToggles = () => {
      if (!draft.enabled) {
        draft.commentsEnabled = false;
        comments.checked = false;
        draft.audioEnabled = false;
        audio.checked = false;
        draft.browserEnabled = false;
        browser.checked = false;
      }
      if (!draft.browserEnabled) {
        draft.playbackEnabled = false;
        playback.checked = false;
      }
      comments.disabled = !draft.enabled;
      audio.disabled = !draft.enabled;
      browser.disabled = !draft.enabled || (!browserAvailable && !draft.browserEnabled);
      playback.disabled = !draft.enabled || !draft.browserEnabled || (!playbackAvailable && !draft.playbackEnabled);
    };
    syncGrantToggles();
    enabled.addEventListener("change", () => {
      draft.enabled = enabled.checked;
      draft.dirty = true;
      syncGrantToggles();
    });
    const enabledLabel = appElement("label", "", "switch-row");
    enabledLabel.append(enabled, appElement("span", "允许大肥鱼按需读取这些公开资料"));
    browser.addEventListener("change", () => { draft.browserEnabled = browser.checked; draft.dirty = true; syncGrantToggles(); });
    const browserLabel = appElement("label", "", "switch-row");
    browserLabel.append(browser, appElement("span", "使用独立浏览器读取页面文本"));
    const browserNote = appElement("small", browserAvailable ? "读取获准 BV 页面时启动无头 Edge，数据保存在大肥鱼的专属目录。" : (draft.browserEnabled ? "当前 Windows 未找到可用的 Edge，可以保存并关闭独立浏览器。" : "需要安装 Microsoft Edge 才能开启。"));
    playback.addEventListener("change", () => { draft.playbackEnabled = playback.checked; draft.dirty = true; });
    const playbackLabel = appElement("label", "", "switch-row");
    playbackLabel.append(playback, appElement("span", "允许独立浏览器验证视频播放"));
    const playbackNote = appElement("small", playbackAvailable ? "静音采样获准 BV 的公开媒体，按实际播放区间显示覆盖范围。" : (draft.playbackEnabled ? "当前 Windows 未找到可用的 Edge，可以保存并关闭播放验证。" : "需要先开启独立浏览器并安装 Microsoft Edge。"));
    const actions = appElement("div", "", "app-worker-actions");
    const save = appElement("button", apps.bilibiliSaving ? "正在保存…" : "保存公开读取设置", "button compact secondary");
    save.type = "submit";
    save.disabled = !settings || apps.loading || apps.bilibiliSaving;
    actions.append(save, appElement("small", "实际读取时才会向 B 站请求对应稿件。"));
    form.append(appElement("label", "允许读取的视频 BV 号"), videos, enabledLabel, commentsLabel, audioLabel, audioNote, browserLabel, browserNote, playbackLabel, playbackNote, actions);
    form.addEventListener("submit", async (event) => {
      event.preventDefault();
      if (!settings || current !== apps || current.bilibiliSaving) return;
      const parsed = parseBilibiliVideos(draft.videos);
      if (parsed.invalid.length || parsed.videos.length > 100 || (draft.enabled && !parsed.videos.length) || (draft.enabled && draft.browserEnabled && !browserAvailable) || (draft.enabled && draft.playbackEnabled && (!draft.browserEnabled || !playbackAvailable))) {
        const reason = parsed.invalid.length ? `BV 号格式不正确：${parsed.invalid.slice(0, 3).join("、")}` : parsed.videos.length > 100 ? "最多可保存 100 个 BV 号。" : draft.enabled && draft.browserEnabled && !browserAvailable ? "当前 Windows 未找到可用的 Edge，不能启用独立浏览器。" : draft.enabled && draft.playbackEnabled && !draft.browserEnabled ? "请先开启独立浏览器。" : draft.enabled && draft.playbackEnabled && !playbackAvailable ? "当前 Windows 未找到可用的 Edge，不能启用播放验证。" : "启用前请至少填写一个 BV 号。";
        appFeedback(reason, true);
        return;
      }
      apps.bilibiliSaving = true;
      apps.bilibiliError = "";
      renderApps();
      try {
        const value = await request("/api/local/apps/bilibili/public", { method: "PUT", body: JSON.stringify({ revision: Number(draft.revision || 0), enabled: Boolean(draft.enabled), comments_enabled: Boolean(draft.enabled && draft.commentsEnabled), audio_enabled: Boolean(draft.enabled && draft.audioEnabled), browser_enabled: Boolean(draft.enabled && draft.browserEnabled), playback_enabled: Boolean(draft.enabled && draft.browserEnabled && draft.playbackEnabled), videos: parsed.videos }) });
        if (current !== apps) return;
        if (!value || !Number.isFinite(Number(value.revision)) || !Array.isArray(value.videos) || typeof value.browser_enabled !== "boolean" || typeof value.browser_available !== "boolean" || typeof value.playback_enabled !== "boolean" || typeof value.comments_enabled !== "boolean" || typeof value.audio_enabled !== "boolean" || typeof value.audio_available !== "boolean") throw new Error("公开读取设置返回格式无效，请刷新后重试。");
        apps.bilibiliPublic = value;
        apps.bilibiliDraft = { revision: Number(value.revision), enabled: Boolean(value.enabled), browserEnabled: Boolean(value.browser_enabled), playbackEnabled: Boolean(value.playback_enabled), videos: value.videos.join("\n"), dirty: false };
        appFeedback(value.enabled ? "公开读取设置已保存。" : "公开读取已关闭，已保留 BV 号列表。");
      } catch (error) {
        if (current !== apps) return;
        if (appSessionExpired([{ status: "rejected", reason: error }])) return;
        if (error.status === 409) {
          const saved = await request("/api/local/apps/bilibili/public").catch(() => null);
          if (current !== apps) return;
          if (saved) {
            apps.bilibiliPublic = saved;
            draft.revision = saved.revision;
          }
          apps.bilibiliError = saved ? `设置已更新为${saved.enabled ? "启用" : "停用"}，已保存 BV 号 ${saved.videos.join("、") || "无"}。你的输入仍在表单中。` : "设置已变化，请刷新后重新核对。";
        } else {
          apps.bilibiliError = error.message;
        }
        appFeedback(apps.bilibiliError, true);
      } finally {
        current.bilibiliSaving = false;
        if (current === apps) renderApps();
      }
    });
    detail.append(form);
    row.append(appElement("h5", "公开读取"), detail);
    return row;
  }
  function newMemoryView() {
    return { kind: "", mode: "graph", cursor: "", next: "", selected: "", items: [], error: "", loading: false, generation: 0, detailGeneration: 0, recentGeneration: 0,
      source: null, sources: [], sourceVersion: "", sourcesGeneration: 0 };
  }
  function memorySourceName(source) {
    return source ? "微信 · " + source.account_id + " · " + source.thread_id + (source.dataset === "archive" ? " · 封存档案" : " · 实时记忆") : "本机会话";
  }
  function memorySourceQuery(current) {
    return new URLSearchParams(current.source ? { app_id: "wechat", ...current.source } : {});
  }
  function refreshMemoryScope() {
    memory.cursor = ""; memory.sourceVersion = ""; memory.selected = "";
    void loadMemoryPage();
  }
  async function loadMemorySources() {
    const current = memory, generation = ++current.sourcesGeneration;
    const button = $("#memory-source-load");
    button.disabled = true;
    try {
      const value = await request("/api/local/memory/palace/sources");
      if (current !== memory || generation !== current.sourcesGeneration) return;
      current.sources = value.sources;
      const select = $("#memory-source");
      select.replaceChildren(new Option("本机会话", ""), ...value.sources.map((source, index) => new Option(memorySourceName(source), String(index))));
      const index = current.sources.findIndex((source) => JSON.stringify(source) === JSON.stringify(current.source));
      if (current.source && index < 0) {
        current.source = null; current.sourceVersion = ""; current.cursor = ""; current.selected = "";
        void loadMemoryPage();
      }
      select.value = index < 0 ? "" : String(index);
      $("#memory-source-label").hidden = false;
      button.textContent = "刷新微信来源";
      if (!value.sources.length) {
        current.error = "当前没有获准微信来源，请在微信工作台的账号与授权中授权工作站查询范围。";
        renderMemoryPage();
      }
    } catch (error) {
      if (current === memory && generation === current.sourcesGeneration) {
        if (error.status === 401) { showConnection(); return; }
        current.error = error.message; renderMemoryPage();
      }
    } finally { if (current === memory && generation === current.sourcesGeneration) button.disabled = false; }
  }
  function memoryKind(item) {
    return item.commitment ? "约定" : ({ fact: "人物与事实", episode: "经历", preference: "兴趣", lesson: "经验" }[item.kind] || "记忆");
  }
  function memoryButton(text, style, action) {
    const button = appElement("button", text, style);
    button.type = "button";
    button.addEventListener("click", action);
    return button;
  }
  async function loadRecentMemory() {
    const current = memory, generation = ++current.recentGeneration;
    const container = $("#recent-memory-items");
    try {
      const { items } = await request("/api/local/memory/palace");
      if (current !== memory || generation !== current.recentGeneration) return;
      container.replaceChildren(...items.slice(0, 2).map((item) => memoryButton(item.title, "recent-memory-link", () => {
        current.source = null; current.sourceVersion = "";
        $("#memory-source").value = "";
        current.kind = ""; current.cursor = ""; current.selected = item.id;
        setActiveView("memory");
      })));
      if (!items.length) container.append(appElement("p", "本机会话还没有可展示的记忆。"));
    } catch (_) {
      if (current === memory && generation === current.recentGeneration) container.replaceChildren(appElement("p", "暂时无法读取最近记忆。"));
    }
  }
  function memoryChoice(item, graph, index) {
    const button = memoryButton("", graph ? "memory-node memory-node-" + (index + 1) : "memory-row", () => {
      memory.selected = item.id;
      syncMemorySelection();
      void readMemoryDetail();
    });
    button.dataset.id = item.id;
    button.append(appElement("span", item.title, "memory-node-title"), appElement("small", memoryKind(item)));
    return button;
  }
  function syncMemorySelection() {
    for (const button of $("#memory-canvas").querySelectorAll("[data-id]")) {
      button.setAttribute("aria-pressed", String(button.dataset.id === memory.selected));
    }
  }
  function renderMemoryPage() {
    const graph = $("#memory-graph"), list = $("#memory-list");
    graph.hidden = memory.mode !== "graph" || !memory.items.length;
    list.hidden = memory.mode !== "list" || !memory.items.length;
    $("#memory-canvas").setAttribute("aria-busy", String(memory.loading));
    $("#memory-scope-label").textContent = memorySourceName(memory.source);
    $("#memory-feedback").textContent = memory.loading ? "正在读取选中的记忆来源…" : memory.error || (memory.items.length ? "" : "这个范围里还没有可展示的记忆。");
    $("#memory-next").hidden = !memory.next || memory.loading;
    $("#memory-first").hidden = !memory.cursor || memory.loading;
    for (const button of $("#memory-filters").querySelectorAll("button")) button.setAttribute("aria-pressed", String(button.dataset.kind === memory.kind));
    for (const button of $("#memory-modes").querySelectorAll("button")) button.setAttribute("aria-pressed", String(button.dataset.mode === memory.mode));
    const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
    svg.setAttribute("viewBox", "0 0 100 100");
    svg.setAttribute("preserveAspectRatio", "none");
    svg.setAttribute("aria-hidden", "true");
    const positions = [[50, 16], [22, 36], [78, 36], [27, 77], [73, 77]];
    for (const [x, y] of positions.slice(0, memory.items.length)) {
      const line = document.createElementNS(svg.namespaceURI, "line");
      for (const [name, value] of Object.entries({ x1: 50, y1: 52, x2: x, y2: y })) line.setAttribute(name, value);
      svg.append(line);
    }
    graph.replaceChildren(svg, appElement("strong", memory.source ? (memory.source.dataset === "archive" ? "微信封存档案" : "微信会话") : "本机会话", "memory-anchor"), ...memory.items.map((item, index) => memoryChoice(item, true, index)));
    list.replaceChildren(...memory.items.map((item, index) => memoryChoice(item, false, index)));
    syncMemorySelection();
  }
  async function loadMemoryPage() {
    const current = memory, generation = ++current.generation;
    current.detailGeneration++;
    current.items = []; current.next = ""; current.error = ""; current.loading = true;
    renderMemoryPage();
    $("#memory-detail").replaceChildren(appElement("h4", "记忆详情"), appElement("p", "选择一个节点查看原话和来源。"));
    try {
      const query = memorySourceQuery(current);
      query.set("kind", current.kind); query.set("cursor", current.cursor);
      if (current.sourceVersion && current.cursor) query.set("scope_version", current.sourceVersion);
      const { items, next_cursor, scope_version } = await request("/api/local/memory/palace?" + query);
      if (current !== memory || generation !== current.generation) return;
      current.items = items; current.next = next_cursor || "";
      current.sourceVersion = scope_version || "";
      if (!items.some((item) => item.id === current.selected)) current.selected = current.source ? "" : items[0]?.id || "";
      if (current.selected && !current.source) void readMemoryDetail();
    } catch (error) {
      if (current !== memory || generation !== current.generation) return;
      if (error.status === 401) { showConnection(); return; }
      current.error = error.message;
    } finally {
      if (current === memory && generation === current.generation) { current.loading = false; renderMemoryPage(); }
    }
  }
  async function readMemoryDetail() {
    const current = memory, generation = ++current.detailGeneration;
    const panel = $("#memory-detail");
    panel.replaceChildren(appElement("h4", "记忆详情"), appElement("p", "正在核对来源…"));
    try {
      const query = memorySourceQuery(current);
      if (current.sourceVersion) query.set("scope_version", current.sourceVersion);
      const result = await request("/api/local/memory/palace/" + encodeURIComponent(current.selected) + (current.source ? "?" + query : ""));
      if (current !== memory || generation !== current.detailGeneration) return;
      const item = result.memory;
      panel.replaceChildren(appElement("h4", item.title), appElement("span", memoryKind(item), "station-label"));
      if (result.record_origin === "legacy_import_snapshot") {
        panel.append(appElement("p", result.original ? "封存原始消息" : "封存提炼记忆 · 依据当时的来源记录", "app-scope-note"));
      }
      if (item.status === "conflicted") panel.append(appElement("p", "这条记忆有冲突，待核对。", "memory-conflict"));
      if (result.record_origin !== "legacy_import_snapshot" && result.detail && result.detail !== item.title) panel.append(appElement("p", result.detail));
      const section = (label, rows, empty) => {
        const block = appElement("section", "", "memory-detail-section");
        block.append(appElement("h5", label), ...(rows.length ? rows : [appElement("p", empty)]));
        panel.append(block);
      };
      if (result.record_origin === "legacy_import_snapshot") {
        const archive = appElement("div", "", "memory-detail-section");
        archive.append(appElement("h5", "档案原文"), appElement("p", result.detail));
        panel.append(archive);
        const readPart = async (sourceIndex, offset, target) => {
          const parameters = memorySourceQuery(current);
          parameters.set("scope_version", current.sourceVersion);
          parameters.set("offset", String(offset));
          if (sourceIndex !== null) parameters.set("source_index", String(sourceIndex));
          try {
            const part = await request("/api/local/memory/palace/" + encodeURIComponent(current.selected) + "?" + parameters);
            if (current !== memory || generation !== current.detailGeneration || !target.isConnected) return;
            target.append(appElement(sourceIndex === null ? "p" : "blockquote", part.detail));
            if (part.has_more) target.append(memoryButton("继续读取原文", "button compact quiet", (event) => {
              event.currentTarget.remove(); void readPart(sourceIndex, part.next_offset, target);
            }));
          } catch (error) {
            if (current === memory && generation === current.detailGeneration) {
              panel.replaceChildren(appElement("h4", "记忆详情"), appElement("p", error.message),
                memoryButton("刷新来源记忆", "button compact secondary", refreshMemoryScope));
            }
          }
        };
        if (result.has_more) archive.append(memoryButton("继续读取原文", "button compact quiet", (event) => {
          event.currentTarget.remove(); void readPart(null, result.next_offset, archive);
        }));
        const sourceDirectory = appElement("div", "", "memory-detail-section");
        panel.append(sourceDirectory);
        const appendSources = (value) => {
          for (const source of value.sources) {
            const block = appElement("section", "", "memory-detail-section");
            block.append(appElement("p", [source.message_id, messageTime(source.at)].filter(Boolean).join(" · ")),
              memoryButton("读取来源原话", "button compact secondary", (event) => {
                event.currentTarget.remove(); void readPart(source.source_index, 0, block);
              }));
            sourceDirectory.append(block);
          }
          if (value.source_has_more) sourceDirectory.append(memoryButton("继续读取来源目录", "button compact quiet", async (event) => {
            event.currentTarget.remove();
            const parameters = memorySourceQuery(current);
            parameters.set("scope_version", current.sourceVersion);
            parameters.set("source_offset", String(value.next_source_offset));
            parameters.set("length", "4");
            try {
              const next = await request("/api/local/memory/palace/" + encodeURIComponent(current.selected) + "?" + parameters);
              if (current === memory && generation === current.detailGeneration && sourceDirectory.isConnected) appendSources(next);
            } catch (error) {
              if (current === memory && generation === current.detailGeneration) panel.replaceChildren(appElement("h4", "记忆详情"), appElement("p", error.message),
                memoryButton("刷新来源记忆", "button compact secondary", refreshMemoryScope));
            }
          }));
        };
        appendSources(result);
      } else {
        section("原话", result.sources.map((source) => appElement("blockquote", source.quote)), "暂无可读取的引用");
        section("来源", result.sources.map((source) => appElement("p", [memorySourceName(current.source), messageTime(source.at)].filter(Boolean).join(" · "))), memorySourceName(current.source));
      }
      section("更正记录", result.revisions.map((revision) => appElement("p", "版本 " + revision.version + " · " + revision.title)), "当前版本 " + result.version + "，暂无可读的旧版本");
      if (!current.source) panel.append(memoryButton("返回原会话", "button compact secondary", () => { setActiveView("chat"); $("#chat-tab").focus(); }));
    } catch (error) {
      if (current !== memory || generation !== current.detailGeneration) return;
      if (error.status === 401) { showConnection(); return; }
      panel.replaceChildren(appElement("h4", "记忆详情"), appElement("p", error.message),
        memoryButton(current.source ? "刷新来源记忆" : "重新读取", "button compact secondary", current.source ? refreshMemoryScope : () => void readMemoryDetail()));
    }
  }


  const appPriority = new Map([["wechat", 0], ["douyin", 1]]);
  const appTabs = [["overview", "概览"], ["account", "账号与权限"], ["capabilities", "应用能力"], ["source", "资料与版本"]];
  function appMark(id, label) {
    const mark = appElement("span", "", "app-mark");
    mark.setAttribute("aria-hidden", "true");
    const paths = {
      wechat: "M12.7 13.2C11.5 14.4 9.8 15 8 15l-3.7 1.6.7-2.5A5 5 0 0 1 2 9.6C2 6.5 5 4 8.8 4c3.4 0 6.2 2 6.7 4.7a7 7 0 0 0-2.8 4.5ZM22 15c0 1.5-.8 2.9-2.2 3.8l.6 2.2-2.8-1.2c-.5.1-1 .2-1.6.2-3.3 0-6-2.2-6-5s2.7-5 6-5 6 2.2 6 5Z",
      douyin: "M14 3h3c.3 2.5 1.7 4 4 4.4v3.2a8 8 0 0 1-4-1.5v6.7a5.9 5.9 0 1 1-6-5.9v3.3a2.7 2.7 0 1 0 3 2.6V3Z",
    };
    if (!Object.hasOwn(paths, id)) { mark.textContent = Array.from(label)[0]; return mark; }
    mark.classList.add("app-mark-" + id);
    const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
    svg.setAttribute("viewBox", "0 0 24 24");
    const path = document.createElementNS(svg.namespaceURI, "path");
    path.setAttribute("d", paths[id]);
    svg.append(path); mark.append(svg);
    return mark;
  }
  // 三态取自「主人的授权」而不是「进程是否在跑」：
  // on = 有凭据且当前可用，off = 曾接入当前不可用，not_connected = 从未接入。
  function wechatAppState(service, accountCount, authenticatedCount, power) {
    const connections = Number.isInteger(power?.connections) ? power.connections : accountCount;
    const paused = Number.isInteger(power?.paused) ? power.paused : 0;
    if (authenticatedCount === 0) return "not_connected";
    if (connections > 0 && paused >= connections) return "off";
    return service === "ready" ? "on" : "off";
  }
  function douyinAppState(value) {
    if (!value || value.detached) return "not_connected";
    if (value.paused) return "off";
    // The application switch is separate from whether the owned browser is
    // currently available. A saved, unpaused app stays on while its browser
    // is idle or being recovered; otherwise the card falsely says it is off.
    if (value.state === "saved") return "on";
    return "off";
  }
  function appEvidence(id) {
    const unknown = "待核对";
    if (id === "wechat") {
      const service = wechatServiceState();
      const accounts = apps.connections.get(id) || [];
      const statuses = accounts.map((account) => apps.accountStatuses.get(account.id));
      const authenticated = statuses.filter((entry) => entry?.login === "authenticated");
      const policies = statuses.map((entry) => entry?.configured_policy).filter(Boolean);
      const histories = policies.some((policy) => policy.history_threads?.length);
      const replies = policies.some((policy) => policy.reply_threads?.length);
      const known = service === "ready" && policies.length === accounts.length;
      const state = wechatAppState(service, accounts.length, authenticated.length, apps.power.value);
      return {
        service: { ready: "已运行", archive: "仅可查看归档", offline: "未运行", unavailable: "不可用" }[service] || unknown,
        account: authenticated.length ? authenticated.length + " 个已登录" : service === "ready" && statuses.every(Boolean) ? (accounts.length ? "需要登录" : "还没登录微信") : unknown,
        grant: histories || replies ? "按会话授权" : known ? "待授权" : unknown,
        state,
        connected: state !== "not_connected",
        capabilities: [
          ["会话读取", histories ? "已按会话开启" : known ? "可在此确认" : unknown, "历史内容仍按账号和会话核对。"],
          ["记忆接续", unknown, "可在账号资料中核对各会话的旧档案接续状态。"],
          ["消息发送", replies ? "已按会话开启" : known ? "可在此确认" : unknown, "每次发送仍由本人身份和会话范围判定。"],
        ],
      };
    }
    if (id === "douyin") {
      const value = apps.douyinWebLogin.value;
      const paused = value?.paused || value?.detached;
      const read = douyinWebReadEnabled(value), publish = douyinWebPublishEnabled(value);
      const actions = [read, value?.works_enabled === true, publish, douyinWebLikesEnabled(value), douyinWebRepliesEnabled(value)];
      const auth = (allowed) => !value ? unknown : paused ? "已暂停" : value.state !== "saved" ? "待登录" : allowed ? "已授权" : "未授权";
      const memoryScopes = Array.isArray(value?.memory_scopes) ? value.memory_scopes : [];
      const noticeStatus = !value ? unknown : paused ? "已暂停" : value.state !== "saved" ? "待登录" : value.notice_bound ? "已绑定" : "未绑定";
      const visualStatus = value?.visual_enabled && value?.visual_ready !== true && !paused && value.state === "saved" ? "工具待就绪" : auth(douyinWebVisualEnabled(value));
      const imagesStatus = value?.images_enabled && value?.images_ready !== true && !paused && value.state === "saved" ? "工具待就绪" : auth(value?.images_enabled === true);
      const state = douyinAppState(value);
      return {
        service: !value ? unknown : value.detached ? "已撤下" : value.paused ? "已暂停" : value.available ? "网页通道可用" : "网页通道待恢复",
        account: !value ? unknown : value.state === "saved" ? "登录资料已保存" : ["login_open", "unconfirmed"].includes(value.state) ? "待确认" : "待登录",
        grant: !value ? unknown : paused ? "已暂停" : actions.some(Boolean) ? (read && actions.filter(Boolean).length === 1 ? "浏览范围已授权" : "按能力授权") : "未授权",
        state,
        connected: state !== "not_connected",
        capabilities: [
          ["网页文字", auth(read), read && douyinWebReadScope(value) === "home_and_videos" ? "可读取首页和从首页发现的视频页文字；按实际页面与覆盖范围返回。" : "先允许首页文字读取，再按需扩大到视频页。", "browse"],
          ["本人作品", auth(value?.works_enabled === true), "从已核对的创作者账号读取作品列表和单篇信息。", "browse"],
          ["公开图文图片", imagesStatus, "本人公开图文的图片按批交给已配置的视觉服务分析。", "browse"],
          ["视频评论", auth(douyinWebCommentsEnabled(value)), "读取页面实际加载的评论，保留作者和评论编号并支持续读。", "browse"],
          ["静音播放观察", auth(douyinWebPlaybackEnabled(value)), "记录确切视频的实际播放区间，不代表完整观看。", "browse"],
          ["音轨转写", auth(douyinWebAudioEnabled(value)), "使用已启用的本机语音识别按窗口转写确切视频音轨。", "browse"],
          ["视频画面分析", visualStatus, "按批分析确切视频的采样帧；需要已配置的媒体理解工具。", "browse"],
          ["平台互动通知", noticeStatus, "绑定账号后按批手动读取；平台网页可能同时标记已读，Agent 读取另行授权。", "interactions"],
          ["执行回合", noticeStatus, "按本人作品分别查看已保存通知、作品简介和音画证据，并定向核对评论关系。", "rounds"],
          ["视频点赞任务", auth(douyinWebLikesEnabled(value)), "从已读视频由主人聊天创建任务，此处管理原任务；真实平台操作尚待验收。", "interactions"],
          ["评论回复任务", auth(douyinWebRepliesEnabled(value)), "通知限定回复须先在执行回合读完本人作品证据并核对评论关系；创建后在此管理原任务。", "interactions"],
          ["普通账号作品发布", auth(publish), "从已登记成品由主人聊天创建草稿，此处管理原任务；公开发布尚待验收。", "publications"],
          ["工作站按需记忆", auth(memoryScopes.length > 0), memoryScopes.length ? `已允许 ${memoryScopes.length} 类抖音资料按需留存与检索；各类来源单独授权。` : "可分别授权本人作品、评论和互动通知的按需留存与检索。", "account"],
          ["直播伴侣与本机预览", !value ? unknown : value.detached ? "已撤下" : "可检查", "可检查直播伴侣程序状态并打开 OBS 本机预览；未接通抖音平台开播。", "live"],
        ],
      };
    }
    const registered = apps.registered?.some((item) => item.id === id);
    if (id === "bilibili") {
      const power = apps.bilibiliPower.value;
      const authorization = apps.bilibiliAuthorization;
      const grant = authorization ? publicationAuthorizationSummary(authorization)[0] : unknown;
      return {
        service: !registered ? "待登记" : power?.enabled === true ? "可用" : power?.enabled === false ? "已暂停" : unknown,
        account: !power ? unknown : power.login_saved ? "登录资料已保存" : "待登录",
        grant,
        state: !power ? "not_connected" : power.enabled ? "on" : "off",
        connected: power?.login_saved === true,
        capabilities: [["作品发布", grant, "发布结果按任务核对。"]],
      };
    }
    return {
      service: registered ? "已登记" : apps.registered ? "待登记" : unknown,
      account: unknown,
      grant: unknown,
      state: registered ? "on" : "not_connected",
      connected: Boolean(registered),
      capabilities: [],
    };
  }
  function appEvidenceRows(evidence) {
    const rows = appElement("dl", "", "app-evidence");
    for (const [label, value] of [["服务", evidence.service], ["账号", evidence.account], ["授权", evidence.grant]]) {
      rows.append(appElement("dt", label), appElement("dd", value));
    }
    return rows;
  }
  function addWorkbenchWindow(card, record) {
    if (!record?.window_open) return;
    const button = appElement("button", "切到独立窗口", "button compact secondary app-window-action");
    button.type = "button";
    button.setAttribute("aria-label", "切到" + (record.name || record.id) + "独立窗口");
    button.addEventListener("click", async () => {
      button.disabled = true;
      try {
        await request("/api/local/apps/" + encodeURIComponent(record.id) + "/activate", { method: "POST" });
        appFeedback("已通知独立工作台。若窗口未前置，请在任务栏选择它。");
      } catch (error) {
        appFeedback(error.message, true);
      } finally {
        button.disabled = false;
      }
    });
    card.append(button);
  }
  function appPowerSwitch(record) {
    if (!record || !["wechat", "douyin", "bilibili"].includes(record.id)) return null;
    const control = appElement("label", "", "app-power-control");
    const input = document.createElement("input");
    input.type = "checkbox"; input.setAttribute("role", "switch");
    input.setAttribute("aria-label", (record.name || record.id) + "应用开关");
    input.dataset.appPower = record.id;
    let enabled = null, busy = false, note = "读取中…";
    if (record.id === "wechat") {
      enabled = apps.power.loaded && typeof apps.power.value?.enabled === "boolean" ? apps.power.value.enabled : null;
      busy = apps.power.loading || apps.power.applying;
      note = enabled === null ? "读取中…" : enabled ? "已开启" : "已暂停";
    } else if (record.id === "douyin") {
      const value = apps.douyinWebLogin.value;
      enabled = apps.douyinWebLogin.loaded && value?.state === "saved" && !value.detached ? value.paused !== true : null;
      busy = apps.douyinWebLogin.loading || Boolean(apps.douyinWebLogin.applying);
      note = enabled === null ? (value?.detached ? "已撤下" : "读取中…") : enabled ? "已开启" : "已暂停";
    } else {
      const { value, applying } = apps.bilibiliPower;
      enabled = typeof value?.enabled === "boolean" ? value.enabled : null;
      busy = apps.loading || applying;
      note = enabled === null ? (apps.loading ? "读取中…" : "暂不可读") : enabled ? "已开启" : "已暂停";
    }
    input.checked = enabled === true;
    input.disabled = enabled === null || busy;
    input.addEventListener("change", () => {
      if (record.id === "wechat") void setWechatPower(input.checked);
      else if (record.id === "douyin") void updateDouyinWebLogin(apps, input.checked ? "resume" : "pause");
      else void setBilibiliPower(input.checked);
    });
    const track = appElement("span", "", "app-power-track");
    track.append(appElement("span", "", "app-power-thumb"));
    const text = record.id === "bilibili" && enabled === false ? "启用哔哩哔哩" : "应用开关 · " + note + (enabled === true ? "（自主功能另行授权）" : "");
    control.append(input, track, appElement("span", text, "app-power-label"));
    return control;
  }
  function openLegacyWechatConsole() {
    if (window.chrome?.webview) {
      window.chrome.webview.postMessage({ type: "wechat-legacy-console-open" });
      return;
    }
    // Keep a browser fallback for local preview builds. The desktop host
    // replaces this navigation with an owned modal window in the packaged app.
    window.location.href = "http://127.0.0.1:8080/?from_station=1";
  }
  function openApplicationWorkbench(id) {
    if (!["douyin", "bilibili"].includes(id)) return;
    if (window.chrome?.webview) {
      window.chrome.webview.postMessage({ type: "application-workbench-open", app_id: id });
      return;
    }
    window.location.href = "/workbench/" + encodeURIComponent(id);
  }
  function renderApps(renderDetail = true) {
    const list = $("#apps-list");
    list.setAttribute("aria-busy", String(apps.loading || Boolean(apps.installing)));
    $("#apps-refresh").disabled = apps.loading || Boolean(apps.installing);
    $("#apps-refresh").textContent = apps.loading ? "刷新中…" : "刷新";
    const catalog = new Map((apps.catalog || []).map((row) => [row.id, row]));
    const records = new Map((apps.registered || []).map((row) => [row.id, row]));
    for (const row of catalog.values()) records.set(row.id, row);
    const search = $("#apps-search").value.trim().toLowerCase(), filter = $("#apps-filter").value;
    const focused = document.activeElement?.dataset.app;
    const cards = [];
    const ordered = [...records.values()].sort((left, right) => (appPriority.get(left.id) ?? 2) - (appPriority.get(right.id) ?? 2));
    for (const record of ordered) {
      const label = record.name || record.id;
      const missing = record.catalog_state === "missing" && record.install_state === "not_installed" && !record.detached;
      const inactive = !record.workbench_mounted && !apps.registered?.some((item) => item.id === record.id);
      const evidence = inactive ? { state: "not_connected", service: "未登记", account: "未接入", grant: "未授权" } : appEvidence(record.id);
      if (!(label + " " + record.id).toLowerCase().includes(search)) continue;
      if (filter && (filter === "connected") !== (evidence.state !== "not_connected")) continue;
      const card = appElement("article", "", "app-record");
      const head = appElement("header", "", "app-record-head");
      const source = catalog.get(record.id);
      const preview = componentPreviewNote(source);
      const version = source?.install_state === "installed" ? ["源码副本已安装", preview].filter(Boolean).join(" · ") : preview || (source?.source_available ? "有可用版本" : "暂无可用版本");
      // Three states the owner can act on: connected, switched off, never connected.
      // The label is text, not colour alone, so it survives a greyscale screen.
      const connectionLabel = { on: "已开启", off: "已暂停", not_connected: "未接入" }[evidence.state];
      card.dataset.connection = evidence.state;
      head.append(appMark(record.id, label), appElement("h4", label), appElement("span", connectionLabel, "app-card-status"));
      if (inactive) {
        const previewBody = appElement("div", "", "app-card-entry");
        previewBody.append(head, appEvidenceRows(evidence), appElement("p", version, "app-card-version"),
          appElement("span", source?.window_open ? "独立工作台正在运行" : missing ? "将应用包解压到 applications 目录后刷新" : source?.native?.verified ? "请按包内说明独立运行" : record.source_available ? "已发现源码，请重启工作站核对登记" : "未登记工作台，请检查应用包", "app-card-footer"));
        card.append(previewBody);
        addWorkbenchWindow(card, source);
        cards.push(card);
        continue;
      }
      const open = appElement("button", "", "app-card-entry");
      open.type = "button"; open.setAttribute("aria-label", "打开" + label + "工作台");
      if (!["wechat", "douyin", "bilibili"].includes(record.id)) open.setAttribute("aria-controls", "app-configuration");
      open.dataset.app = record.id;
      const foot = appElement("span", source?.window_open ? "打开内置工作台  ›" : "打开工作台  ›", "app-card-footer");
      open.append(head, appEvidenceRows(evidence), appElement("p", version, "app-card-version"), foot); card.append(open);
      const power = appPowerSwitch(record);
      if (power) card.append(power);
      addWorkbenchWindow(card, source);
      open.addEventListener("click", () => {
        if (record.id === "wechat") {
          openLegacyWechatConsole();
          return;
        }
        if (record.id === "douyin" || record.id === "bilibili") {
          openApplicationWorkbench(record.id);
          return;
        }
        if (apps.openID && apps.openID !== record.id) {
          clearWechatRelocation(apps); stopDouyinWebLoginPolling(apps); stopDouyinInteractionWork(apps); stopDouyinLiveInspection(apps);
        }
        appFeedback("");
        apps.openID = record.id;
        openAppConfiguration("overview");
        if (record.id === "douyin") {
          void loadDouyinWebLogin(apps);
        }
      });
      cards.push(card);
    }
    if (cards.length) list.replaceChildren(...cards);
    else {
      const text = records.size ? "没有符合筛选条件的应用。" : apps.loading ? "正在读取应用…" : apps.catalog && apps.registered ? "还没有可管理的应用。" : "暂时无法读取应用，可刷新后重查。";
      list.replaceChildren(appElement("p", text, "apps-empty"));
    }
    if (focused) [...list.querySelectorAll("[data-app]")].find((button) => button.dataset.app === focused)?.focus({ preventScroll: true });
    if (renderDetail && $("#app-configuration").open && records.has(apps.openID)) renderAppConfiguration();
    else if (renderDetail && $("#app-dialog").open && records.has(apps.openID)) renderAppDialog(records.get(apps.openID), catalog.get(apps.openID));
  }
  let appConfiguration = null;
  function appAccountVisible(id) {
    if (activeView !== "apps" || !$("#app-configuration").open || apps.openID !== id) return false;
    const section = appConfiguration?.section;
    return section === "account" || (id === "wechat" && section === "conversations");
  }
  function appConfigurationConnections(view) {
    return apps.connections.get(view.record.id) || [];
  }
  function stopAppConfigurationReads() {
    clearWechatRelocation(apps);
    stopDouyinWebLoginPolling(apps);
    stopDouyinInteractionWork(apps);
    stopDouyinLiveInspection(apps);
  }
  async function readAppConfiguration(view) {
    const sequence = ++view.sequence;
    const id = view.record.id;
    try {
      const result = await request("/api/local/apps/" + encodeURIComponent(id) + "/configuration", { signal: view.controller.signal });
      if (appConfiguration !== view || sequence !== view.sequence) return;
      if (result.id !== id || !Array.isArray(result.sections) || !result.sections.some((section) => section.id === "overview")) {
        throw new Error("应用分区返回无效，请刷新后重试。");
      }
      view.sections = result.sections;
      view.error = "";
      if (view.initialSection) {
        const section = view.initialSection; view.initialSection = "";
        if (view.sections.some((item) => item.id === section)) { selectAppConfiguration(view, section); return; }
      }
    } catch (error) {
      if (appConfiguration !== view || sequence !== view.sequence || view.controller.signal.aborted) return;
      if (appSessionExpired([{ status: "rejected", reason: error }])) return;
      view.error = error.message;
    }
    renderAppConfiguration();
  }
  function selectAppConfiguration(view, section) {
    if (appConfiguration !== view || !view.sections.some((item) => item.id === section)) return;
    view.douyinReadAbort?.abort();
    view.douyinWorksAbort?.abort();
    view.douyinNoticeAbort?.abort();
    view.douyinRoundsAbort?.abort();
    view.douyinAutoLikeAbort?.abort();
    view.surfAbort?.abort();
    view.archivePanel = null; view.surfPanel = null; view.ownerPanel = null; view.memoryGrantPanel = null; view.crossMemoryPanel = null; view.crossMemoryRefresh = null; view.stationMemoryPanel = null; view.stationMemoryRefresh = null; view.douyinMemoryPanel = null; view.douyinMemoryRefresh = null; view.douyinReadPanel = null; view.douyinWorksPanel = null; view.douyinNoticePanel = null; view.douyinAutoLikePanel = null;
    stopAppConfigurationReads();
    view.section = section;
    if (view.record.id === "douyin") {
      if (["account", "browse", "interactions"].includes(section)) void loadDouyinWebLogin(apps);
      if (section === "interactions") {
        apps.douyinActivityTab = "interactions";
        void loadDouyinInteractionWork(apps, apps.douyinInteractions.cursors);
      } else if (section === "publications") {
        apps.douyinActivityTab = "publications";
        void loadPublicationWork(apps, "douyin", apps.douyinWork.cursors);
      }
    }
    if (view.record.id === "bilibili" && section === "publications") void loadBilibiliWork(apps, apps.bilibiliWork.cursors);
    renderAppConfiguration();
    $("#app-configuration-body").scrollTop = 0;
  }
  function appConfigurationSurf(view, connection) {
    const panel = appElement("section", "", "configuration-surf");
    const notice = appElement("p", "正在核对封存的冲浪配置…", "app-scope-note");
    notice.setAttribute("role", "status");
    const settings = appElement("div", "", "configuration-surf-settings");
    const history = appElement("div", "", "configuration-surf-history");
    const controller = new AbortController();
    view.surfAbort?.abort();
    view.surfAbort = controller;
    const active = () => appConfiguration === view && view.section === "surf" &&
      view.connection === connection && !controller.signal.aborted;
    const connectionPath = "/api/apps/wechat/connections/" + encodeURIComponent(connection);
    const endpoint = connectionPath + "/legacy-import/surf";
    let after = "";
    const more = memoryButton("读取浏览档案", "button compact secondary", readHistory);
    more.hidden = true;
    if (apps.registered?.some((record) => record.id === "wechat" && record.registration === "station-native")) {
      panel.append(appSurfSchedule(view, connection, connectionPath, controller.signal, active));
    } else panel.append(appSurfHistory(connectionPath, controller.signal, active).node);
    panel.append(notice, settings, history, more);
    void readSettings();

    function failed(error) {
      return !active() || appSessionExpired([{ status: "rejected", reason: error }]);
    }
    async function readSettings() {
      try {
        const result = await request(endpoint, { signal: controller.signal });
        if (!active()) return;
        notice.textContent = "旧配置只读预览 · 调度保持暂停";
        const saved = result.settings;
        if (saved) {
          settings.append(
            appElement("p", "旧调度" + (saved.enabled ? "已开启" : "已关闭") +
              " · 间隔 " + saved.interval_minutes + "–" + saved.interval_max_minutes + " 分钟 · 每日最多 " + saved.max_sessions_per_day + " 次"),
            appElement("p", "旧分享目标 " + saved.target_count + " 个 · 旧互动授权 " + saved.interaction_count + " 项" + (saved.force_share ? " · 旧配置曾要求分享" : "")),
            appElement("h4", "兴趣主题"),
            appElement("p", saved.topics.join(" · "), "app-scope-note"),
          );
          if (saved.discovery?.sources?.length) {
            const list = appElement("ul");
            for (const source of saved.discovery.sources) {
              list.append(appElement("li", [source.name, source.site, source.enabled ? "旧配置启用" : "旧配置停用"].filter(Boolean).join(" · ")));
            }
            settings.append(appElement("h4", "内容来源"), list);
            const discovery = saved.discovery;
            settings.append(appElement("p", "冷却 " + discovery.cooldown_days + " 天 · 单次最多 " + discovery.max_sources + " 个来源 · 深度 " + discovery.max_depth, "app-scope-note"));
            const labels = { recommendations: "推荐", community: "社区", subscriptions: "订阅", related: "相关内容", search: "搜索" };
            const weights = Object.entries(discovery.weights || {}).map(([name, value]) => labels[name] + " " + value);
            if (weights.length) settings.append(appElement("p", weights.join(" · "), "app-scope-note"));
          }
        } else {
          settings.append(appElement("p", result.settings_status === "unreadable" ? "封存的旧配置无法解析。" : "快照中没有旧调度配置。", "app-scope-note"));
        }
        more.hidden = !result.history_available;
        if (more.hidden) history.append(appElement("p", "快照中没有浏览档案。", "app-scope-note"));
      } catch (error) {
        if (!failed(error)) notice.textContent = error.status === 404 ? "此连接尚无已接续的旧冲浪档案。" : error.message;
      }
    }
    async function readHistory() {
      more.disabled = true;
      const paging = Boolean(after);
      if (!paging) history.replaceChildren();
      try {
        const query = new URLSearchParams({ part: "history" });
        if (paging) query.set("after", after);
        const result = await request(endpoint + "?" + query, { signal: controller.signal });
        if (!active()) return;
        if (!result.sessions.length) history.append(appElement("p", result.status === "unreadable" ? "封存的浏览档案无法解析。" : "没有当前可读取的浏览记录。", "app-scope-note"));
        for (const row of result.sessions) {
          const record = appElement("details", "", "identity-details configuration-surf-record");
          record.append(appElement("summary", [new Date(row.at).toLocaleString("zh-CN"), row.thread || "本机独立浏览", row.interest].filter(Boolean).join(" · ")));
          const sessionStates = { browsing: "浏览中", not_shared: "未分享", shared: "历史标记已分享", failed: "失败", bookmarked: "已收藏" };
          record.append(appElement("p", [sessionStates[row.state] || row.state, "已访问 " + row.visited_count, "失败 " + row.failure_count].filter(Boolean).join(" · ")));
          for (const candidate of row.candidates || []) {
            record.append(appElement("p", [candidate.title, candidate.site, candidate.bookmarked && "已收藏", candidate.selected && "历史选中"].filter(Boolean).join(" · ")));
          }
          const readStates = { body_read: "历史正文读取", read_failed: "读取失败", read_unverified: "读取未核验", legacy_unproven: "旧版缺少证明", media_prepared: "媒体已准备" };
          for (const evidence of row.observations || []) {
            const coverage = evidence.total_characters ? "偏移 " + (evidence.offset || 0) + " · " + (evidence.returned_characters || 0) + "/" + evidence.total_characters + " 字符" : "";
            record.append(appElement("p", [readStates[evidence.state] || evidence.state, evidence.site, coverage].filter(Boolean).join(" · "), "app-scope-note"));
          }
          history.append(record);
        }
        after = result.next_after || "";
        more.hidden = !after;
        more.textContent = "读取更多浏览档案";
      } catch (error) {
        if (failed(error)) return;
        after = "";
        history.replaceChildren(appElement("p", error.message, "app-scope-note"));
        more.textContent = "重新读取浏览档案";
      } finally {
        if (active()) more.disabled = false;
      }
    }
    return panel;
  }
  function appSurfSchedule(view, connection, path, signal, active) {
    const box = appElement("section", "", "configuration-surf-live");
    const status = appElement("p", "正在读取冲浪调度…", "app-scope-note");
    status.setAttribute("role", "status");
    const feedback = appElement("p", "");
    feedback.setAttribute("role", "status");
    const content = appElement("div");
    box.append(appElement("h4", "本机冲浪调度"), status, content, feedback);
    const historyView = appSurfHistory(path, signal, active);
    const sharing = appSurfSharing(connection, path, signal, active);
    const appSurf = appSurfApplications(connection, path, signal, active, refresh);
    box.append(sharing.node, appSurf.node, historyView.node);
    view.surfDrafts ||= apps.wechatSurfDrafts;
    let schedule, reader, busy = false;
    void refresh();
    async function refresh() {
      try {
        const nextSchedule = await request(path + "/surf", { signal });
        if (!active()) return;
        schedule = nextSchedule;
        if (schedule.managed_by_legacy) { render(); return; }
        reader = await request(path + "/surf-reader", { signal });
        if (!active()) return;
        sharing.refresh();
        appSurf.refresh();
        render();
      } catch (error) {
        if (active() && !appSessionExpired([{ status: "rejected", reason: error }])) status.textContent = error.message;
      }
    }
    async function write(action, draft, readerAction = false) {
      if (busy || !active() || schedule?.managed_by_legacy) return;
      busy = true;
      feedback.textContent = "";
      for (const node of content.querySelectorAll("button")) node.disabled = true;
      try {
        let input;
        if (readerAction) {
          input = { action, revision: reader.revision || 0, grant_network: action === "install" };
        } else {
          input = { action, revision: action === "save" ? draft.revision : schedule.revision };
          if (action === "save") input.settings = draft.settings;
          if (action === "resume") input.allow_public_reads = true;
          const fingerprint = JSON.stringify(input);
          draft.pending ||= {};
          draft.pending[fingerprint] ||= newRequestID();
          input.key = draft.pending[fingerprint];
        }
        await request(path + (readerAction ? "/surf-reader" : "/surf"), { method: "PUT", body: JSON.stringify(input), signal });
        if (!active()) return;
        historyView.clear();
        if (!readerAction && action === "save") view.surfDrafts.delete(connection);
        feedback.textContent = action === "save" ? "已保存，调度暂停。" : "设置已更新。";
        await refresh();
      } catch (error) {
        if (active() && !appSessionExpired([{ status: "rejected", reason: error }])) {
          feedback.textContent = error.message;
          if (error.status === 409) await refresh();
        }
      } finally {
        busy = false;
        if (active() && schedule && reader) render();
      }
    }
    function render() {
      if (schedule.managed_by_legacy) {
        status.textContent = "当前微信由旧版控制台管理。实际开关状态、目标和活动记录请在统一设置中查看。";
        box.replaceChildren(appElement("h4", "自主发言与网上冲浪"), status,
          appElement("p", "打开旧版微信控制台后，进入「活动 → 自主发言与冲浪」。", "app-scope-note"),
          memoryButton("打开自主发言与冲浪设置", "button compact primary", openLegacyWechatConsole));
        return;
      }
      status.textContent = schedule.enabled
        ? (schedule.public_reader_ready || schedule.application_reader_ready ? "已启用，随微信工作器运行" : "已启用，等待获准的读取入口") +
          (schedule.next ? " · 下次可运行 " + new Date(schedule.next).toLocaleString("zh-CN") : "")
        : "调度暂停";
      if (schedule.last_run) {
        const run = schedule.last_run;
        const label = { started: "已开始，结果待核对", interrupted: "已中止", completed: "已完成" };
        status.textContent += " · 最近一轮 " + (label[run.state] || run.state);
        if (run.state === "completed") status.textContent += "，" + run.candidates + " 个候选，读到正文 " + run.read_candidates + " 项" + (run.bookmark ? "，收藏 " + run.bookmark : "");
        if (run.share) status.textContent += " · 分享任务 " + run.share + "（结果请查投递与回执）";
        if (run.application_reads) status.textContent += " · 应用读取 " + run.application_reads + " 项";
        if (run.interaction_tasks?.length) status.textContent += " · 应用互动任务 " + run.interaction_tasks.length + " 项（结果请到对应应用核对）";
      }
      const continuation = schedule.interaction_continuations;
      if (continuation && (continuation.waiting || continuation.checking || continuation.blocked)) {
        status.textContent += " · 自动续办：等待 " + continuation.waiting + "，核对中 " + continuation.checking + "，受阻 " + continuation.blocked;
        if (continuation.next) status.textContent += " · 下次核对 " + new Date(continuation.next).toLocaleString("zh-CN");
      }
      let draft = view.surfDrafts.get(connection);
      if (!draft || (!draft.dirty && draft.revision !== schedule.revision)) {
        draft = { revision: schedule.revision, settings: structuredClone(schedule.settings), dirty: false };
        view.surfDrafts.set(connection, draft);
      }
      const form = appElement("form", "", "configuration-surf-form");
      const controls = appElement("div", "", "configuration-round-filters");
      const confirmed = appElement("label", "");
      const check = document.createElement("input");
      check.type = "checkbox";
      confirmed.append(check, document.createTextNode(schedule.application_reader_ready && !schedule.public_reader_ready ? "确认按应用冲浪授权启用调度" : "授权此连接读取所选公开网页来源"));
      const toolAction = reader.installed ? reader.enabled ? "disable" : "enable" : "install";
      const toolLabel = { install: "安装公开网页工具", enable: "启用公开网页工具", disable: "停用公开网页工具" };
      const toolButton = memoryButton(toolLabel[toolAction], "button compact secondary", () => write(toolAction, draft, true));
      const scheduleButton = memoryButton(schedule.enabled ? "暂停冲浪" : "启用冲浪", "button compact secondary", () => write(schedule.enabled ? "pause" : "resume", draft));
      const save = appElement("button", "保存并暂停", "button compact primary");
      save.type = "submit";
      const updateButtons = () => {
        toolButton.disabled = busy || (toolAction === "install" && !check.checked);
        scheduleButton.disabled = busy || (!schedule.enabled && (!(schedule.public_reader_ready || schedule.application_reader_ready) || !check.checked || draft.dirty));
        save.disabled = busy;
      };
      const changed = () => { draft.dirty = true; updateButtons(); };
      check.addEventListener("change", updateButtons);
      const field = (parent, label, type, value, onInput, min = null, max = null) => {
        const wrapper = appElement("label", label);
        const input = document.createElement(type === "textarea" ? "textarea" : "input");
        if (type !== "textarea") input.type = type;
        if (min !== null) input.min = min;
        if (max !== null) input.max = max;
        input.required = true;
        input.value = value;
        input.addEventListener("input", () => { onInput(input.value); changed(); });
        wrapper.append(input);
        parent.append(wrapper);
      };
      const values = draft.settings;
      field(form, "兴趣主题（每行一项）", "textarea", values.topics.join("\n"), (value) => { values.topics = value.split("\n").map((row) => row.trim()).filter(Boolean); });
      for (const [key, label, low, high] of [["interval_minutes", "最短间隔（分钟）", 15, 1440], ["interval_max_minutes", "最长间隔（分钟）", 15, 1440], ["daily_limit", "每日次数", 1, 24], ["tool_calls", "单轮工具次数", 3, 30]]) {
        field(controls, label, "number", values[key], (value) => { values[key] = Number(value); }, low, high);
      }
      for (const [key, label, type] of [["timezone", "调度时区", "text"], ["quiet_start", "免打扰开始", "time"], ["quiet_end", "免打扰结束", "time"]]) {
        field(controls, label, type, values[key], (value) => { values[key] = value; });
      }
      form.append(controls);
      const sources = appElement("details", "", "identity-details");
      sources.append(appElement("summary", "公开来源 · " + values.sources.filter((item) => item.enabled).length + " 个启用"));
      const list = appElement("div", "", "configuration-surf-sources");
      function showSources() {
        sources.querySelector("summary").textContent = "公开来源 · " + values.sources.filter((item) => item.enabled).length + " 个启用";
        list.replaceChildren();
        for (const [index, source] of values.sources.entries()) {
          const row = appElement("fieldset", "", "configuration-surf-source");
          const toggle = appElement("label", "");
          const on = document.createElement("input");
          on.type = "checkbox"; on.checked = source.enabled;
          on.addEventListener("change", () => {
            source.enabled = on.checked; changed();
            sources.querySelector("summary").textContent = "公开来源 · " + values.sources.filter((item) => item.enabled).length + " 个启用";
          });
          toggle.append(on, document.createTextNode("启用 " + (source.name || "来源 " + (index + 1))));
          row.append(toggle);
          if (source.type === "rss") {
            field(row, "来源名称", "text", source.name, (value) => { source.name = value; });
            field(row, "订阅网址", "url", source.url, (value) => { source.url = value; });
            row.append(memoryButton("移除订阅", "button compact secondary", () => { values.sources.splice(index, 1); changed(); showSources(); }));
          }
          list.append(row);
        }
      }
      showSources();
      sources.append(list, memoryButton("添加公开订阅", "button compact secondary", () => {
        if (values.sources.length >= 12) { feedback.textContent = "最多可保存 12 个来源。"; return; }
        values.sources.push({ id: "rss-" + newRequestID(), name: "", type: "rss", url: "", kind: "text", enabled: true });
        changed(); showSources();
      }));
      form.append(sources, save);
      form.addEventListener("submit", (event) => { event.preventDefault(); void write("save", draft); });
      const actions = appElement("div", "", "configuration-surf-actions");
      actions.append(confirmed, toolButton, scheduleButton);
      content.replaceChildren(form, actions);
      if (draft.revision !== schedule.revision) {
        content.append(appElement("p", "服务器配置已变化。可先查看最新版本，再重新填写。", "app-scope-note"),
          memoryButton("载入服务器版本", "button compact secondary", () => { view.surfDrafts.delete(connection); render(); }));
      }
      updateButtons();
    }
    return box;
  }
  function appSurfSharing(connection, path, signal, active) {
    const node = appElement("section", "", "configuration-surf-sharing");
    const status = appElement("p", "", "app-scope-note"); status.setAttribute("role", "status");
    const content = appElement("div");
    const feedback = appElement("p", "", "app-scope-note"); feedback.setAttribute("role", "status");
    node.append(appElement("h4", "冲浪分享授权"), status,
      appElement("p", "独立选择公开来源和微信分享目标。默认关闭；目标还需当前会话回复授权。自主分享仅在冲浪运行时执行，手动分享在浏览记录中确认。", "app-scope-note"), content, feedback);
    let serial = 0, busy = false, saved;
    const draftKey = connection + ":grants";
    async function refresh() {
      const generation = ++serial;
      try {
        const result = await request(path + "/surf-share-grants", { signal });
        if (!active() || generation !== serial) return;
        saved = result; render();
      } catch (error) {
        if (active() && generation === serial && !appSessionExpired([{ status: "rejected", reason: error }])) status.textContent = error.message;
      }
    }
    async function save(draft, revoke = false) {
      if (busy || !active()) return;
      busy = true; feedback.textContent = "正在保存…"; render();
      const input = { revision: saved.grant.revision, auto: !revoke && draft.auto,
        targets: revoke ? [] : [...draft.targets].sort(), sources: revoke ? [] : [...draft.sources].sort() };
      const fingerprint = JSON.stringify(input);
      draft.pending ||= {}; draft.pending[fingerprint] ||= newRequestID(); input.key = draft.pending[fingerprint];
      try {
        const result = await request(path + "/surf-share-grants", { method: "PUT", body: JSON.stringify(input), signal });
        if (!active()) return;
        apps.wechatSurfShareDrafts.delete(draftKey); saved = result;
        feedback.textContent = revoke ? "分享授权已清空。" : "分享授权已保存。";
      } catch (error) {
        if (active() && !appSessionExpired([{ status: "rejected", reason: error }])) {
          feedback.textContent = error.message;
          if (error.status === 409) await refresh();
        }
      } finally { busy = false; if (active() && saved) render(); }
    }
    function render() {
      if (!saved) return;
      const grant = saved.grant;
      status.textContent = saved.current ? (grant.auto ? "已允许自主分享" : "仅允许手动确认分享") :
        Object.keys(grant.targets || {}).length ? "已存授权当前不可用，请核对账号、来源与会话回复授权。" : "分享未授权";
      let draft = apps.wechatSurfShareDrafts.get(draftKey);
      if (!draft || (!draft.dirty && draft.revision !== grant.revision)) {
        draft = { revision: grant.revision, targets: new Set(Object.keys(grant.targets || {})), sources: new Set(Object.keys(grant.sources || {})), auto: grant.auto, dirty: false };
        apps.wechatSurfShareDrafts.set(draftKey, draft);
      }
      const form = appElement("form", "", "configuration-surf-form");
      const checkbox = (parent, label, checked, change) => {
        const wrapper = appElement("label", "", "configuration-owner-confirm");
        const input = document.createElement("input"); input.type = "checkbox"; input.checked = checked; input.disabled = busy;
        input.addEventListener("change", () => { change(input.checked); draft.dirty = true; });
        wrapper.append(input, document.createTextNode(label)); parent.append(wrapper);
      };
      for (const [title, available, selected] of [["分享目标", saved.available_targets || [], draft.targets], ["公开来源", Object.keys(saved.available_sources || {}), draft.sources]]) {
        const group = appElement("fieldset"); group.append(appElement("legend", title));
        const valid = new Set(available);
        for (const id of new Set([...available, ...selected])) checkbox(group, id + (valid.has(id) ? "" : "（当前不可用）"), selected.has(id), (on) => on ? selected.add(id) : selected.delete(id));
        if (!available.length) group.append(appElement("p", "暂无可选项，请先保存来源或会话回复授权。", "app-scope-note"));
        form.append(group);
      }
      checkbox(form, "允许自主分享已读内容", draft.auto, (on) => { draft.auto = on; });
      const submit = appElement("button", "保存分享授权", "button compact primary"); submit.type = "submit";
      submit.disabled = busy || draft.revision !== grant.revision;
      const revoke = memoryButton("清空分享授权", "button compact secondary", () => save(draft, true)); revoke.disabled = busy;
      form.append(submit, revoke);
      form.addEventListener("submit", (event) => { event.preventDefault(); if (!submit.disabled) void save(draft); });
      if (draft.revision !== grant.revision) form.append(appElement("p", "授权已变化，草稿保留。请载入新版本后重新选择。", "app-scope-note"),
        memoryButton("载入最新分享授权", "button compact secondary", () => { apps.wechatSurfShareDrafts.delete(draftKey); render(); }));
      content.replaceChildren(form);
    }
    return { node, refresh };
  }
  function appSurfApplications(connection, path, signal, active, onSaved) {
    const node = appElement("section", "", "configuration-surf-apps");
    const status = appElement("p", "", "app-scope-note"); status.setAttribute("role", "status");
    const form = appElement("form", "", "configuration-surf-form");
    const feedback = appElement("p", "", "app-scope-note"); feedback.setAttribute("role", "status");
    node.append(appElement("h4", "应用浏览与互动"), status,
      appElement("p", "为独立冲浪选择应用入口、读取字段和互动。应用本身的授权仍需有效。后续字段只在应用返回对应入口时可读，不会因此获得额外能力。互动任务和平台回执在对应应用工作台的「互动任务」核对。", "app-scope-note"), form, feedback);
    const key = connection + ":apps";
    let saved, busy = false, serial = 0;
    async function refresh() {
      const generation = ++serial;
      try {
        const result = await request(path + "/surf-app-grants", { signal });
        if (!active() || generation !== serial) return;
        saved = result; render();
      } catch (error) {
        if (active() && generation === serial && !appSessionExpired([{ status: "rejected", reason: error }])) status.textContent = error.message;
      }
    }
    async function save(draft, clear = false) {
      if (busy || !active()) return;
      const input = { revision: saved.revision, scopes: clear ? [] : Object.values(draft.scopes).map((scope) => ({ id: scope.id, fields: [...scope.fields].sort(), actions: [...scope.actions].sort() })).sort((a, b) => a.id.localeCompare(b.id)) };
      draft.pending ||= {}; const fingerprint = JSON.stringify(input); draft.pending[fingerprint] ||= newRequestID(); input.key = draft.pending[fingerprint];
      busy = true; render();
      try {
        const result = await request(path + "/surf-app-grants", { method: "PUT", body: JSON.stringify(input), signal });
        if (!active()) return;
        apps.wechatSurfShareDrafts.delete(key); saved = result;
        feedback.textContent = clear ? "应用冲浪授权已清空。" : "应用冲浪授权已保存。";
        void onSaved();
      } catch (error) {
        if (active() && !appSessionExpired([{ status: "rejected", reason: error }])) { feedback.textContent = error.message; if (error.status === 409) await refresh(); }
      } finally { busy = false; if (active() && saved) render(); }
    }
    function render() {
      status.textContent = saved.current ? "独立冲浪可按所选范围使用应用" : saved.scopes.length ? "已存范围当前不可用，请核对应用及账号授权。" : "应用冲浪未授权";
      let draft = apps.wechatSurfShareDrafts.get(key);
      if (!draft || (!draft.dirty && draft.revision !== saved.revision)) {
        draft = { revision: saved.revision, scopes: {}, dirty: false };
        for (const scope of saved.scopes) draft.scopes[scope.id] = { id: scope.id, fields: new Set(scope.fields), actions: new Set(scope.actions) };
        apps.wechatSurfShareDrafts.set(key, draft);
      }
      const choices = new Map(saved.available.map((scope) => [scope.id, scope]));
      for (const scope of saved.scopes) if (!choices.has(scope.id)) choices.set(scope.id, scope);
      const nodes = [];
      const labels = { title: "标题", body: "正文", page_text: "网页文字", comments: "评论", audio: "音轨", visual: "视频画面", playback: "播放采样", images: "图片", account_works: "本人作品列表", own_video: "本人作品状态", player_entry: "播放器入口" };
      function check(parent, text, value, change) {
        const label = appElement("label", "", "configuration-owner-confirm"); const input = document.createElement("input"); input.type = "checkbox"; input.checked = value; input.disabled = busy;
        input.addEventListener("change", () => { draft.dirty = true; change(input.checked); }); label.append(input, document.createTextNode(text)); parent.append(label);
      }
      for (const [id, scope] of choices) {
        const section = appElement("details", "", "identity-details");
        section.open = Boolean(draft.scopes[id]);
        const appName = apps.registered?.find((app) => app.id === scope.target.app_id)?.name || { douyin: "抖音", bilibili: "哔哩哔哩" }[scope.target.app_id] || scope.target.app_id;
        const entryName = scope.target.label || { home: "首页", "account-works": "本人作品列表" }[scope.target.content_id] || scope.target.content_id;
        const accountName = scope.target.account_id?.startsWith("web-profile-") ? "当前网页登录账号" : scope.target.account_id;
        section.append(appElement("summary", [appName, entryName, accountName].filter(Boolean).join(" · ")));
        check(section, "启用此应用入口", Boolean(draft.scopes[id]), (on) => { if (on) draft.scopes[id] ||= { id, fields: new Set(scope.target.fields), actions: new Set() }; else delete draft.scopes[id]; render(); });
        if (draft.scopes[id]) {
          const selected = draft.scopes[id];
          const fields = appElement("fieldset"); fields.append(appElement("legend", "读取范围"));
          for (const field of new Set([...scope.fields, ...selected.fields])) check(fields, (labels[field] || field) + (scope.target.fields.includes(field) ? "（根入口）" : "（后续入口）"), selected.fields.has(field), (on) => on ? selected.fields.add(field) : selected.fields.delete(field));
          section.append(fields);
          const actions = appElement("fieldset"); actions.append(appElement("legend", "互动范围"));
          for (const action of new Set([...scope.actions, ...selected.actions])) check(actions, { like: "点赞与取消点赞", reply_comment: "回复已读评论" }[action] || action, selected.actions.has(action), (on) => on ? selected.actions.add(action) : selected.actions.delete(action));
          if (!scope.actions.length) actions.append(appElement("p", "当前应用未提供已授权的互动执行器。", "app-scope-note")); section.append(actions);
        }
        nodes.push(section);
      }
      if (!choices.size) nodes.push(appElement("p", "暂无获准的应用来源，请先在相应应用中连接并授权读取。", "app-scope-note"));
      const submit = appElement("button", "保存应用冲浪授权", "button compact primary"); submit.type = "submit"; submit.disabled = busy || draft.revision !== saved.revision;
      const clear = memoryButton("清空应用冲浪授权", "button compact secondary", () => save(draft, true)); clear.disabled = busy;
      if (draft.revision !== saved.revision) nodes.push(appElement("p", "授权已变化，草稿保留。请载入新版本后重新选择。", "app-scope-note"), memoryButton("载入最新应用冲浪授权", "button compact secondary", () => { apps.wechatSurfShareDrafts.delete(key); render(); }));
      form.replaceChildren(...nodes, submit, clear);
      form.onsubmit = (event) => { event.preventDefault(); if (!submit.disabled) void save(draft); };
    }
    return { node, refresh };
  }
  function appSurfHistory(path, signal, active) {
    const node = appElement("section", "", "configuration-surf-live-history");
    const records = appElement("div", "", "configuration-surf-history");
    const feedback = appElement("p", "", "app-scope-note");
    feedback.setAttribute("role", "status");
    let next = "", version = "", generation = 0;
    const load = memoryButton("读取本机浏览记录", "button compact secondary", () => read(false));
    const more = memoryButton("读取更多本机记录", "button compact secondary", () => read(true));
    more.hidden = true;
    node.append(load, records, feedback, more);
    function clear() {
      generation++;
      next = ""; version = ""; records.replaceChildren(); more.hidden = true; feedback.textContent = ""; load.disabled = false;
    }
    async function read(continuing) {
      const serial = continuing ? generation : ++generation;
      load.disabled = true; more.disabled = true;
      if (!continuing) records.replaceChildren();
      const query = new URLSearchParams();
      if (continuing) query.set("after", next);
      feedback.textContent = "正在读取记录…";
      try {
        const page = await request(path + "/surf-history?" + query, { signal });
        if (!active() || serial !== generation) return;
        next = page.next_after || ""; version = page.source_version || "";
        for (const row of page.rows || []) {
          const detail = appElement("details", "", "identity-details configuration-surf-record");
          detail.append(appElement("summary", [row.title || "公开正文读取", row.bookmarked && "已收藏", new Date(row.at).toLocaleString("zh-CN")].filter(Boolean).join(" · ")));
          detail.append(appElement("p", [row.site, row.verified_public_read ? "已读取 " + row.returned_characters + "/" + row.total_characters + " 字符 · 偏移 " + row.offset : row.state].filter(Boolean).join(" · "), "app-scope-note"));
          const text = appElement("p", "", "configuration-surf-body");
          const button = memoryButton("查看已读正文", "button compact secondary", async () => {
            const selectedVersion = version;
            button.disabled = true;
            try {
              const body = await request(path + "/surf-history/" + encodeURIComponent(row.job) + "?source_version=" + encodeURIComponent(selectedVersion), { signal });
              if (active() && serial === generation && selectedVersion === version) {
                text.textContent = body.text || "";
                button.textContent = "重新查看已读正文";
              }
            } catch (error) {
              if (active() && serial === generation && !appSessionExpired([{ status: "rejected", reason: error }])) {
                text.textContent = error.message;
              }
            } finally {
              if (active() && serial === generation) button.disabled = false;
            }
          });
          if (row.readable) {
            detail.append(button, text);
            const shareBox = appElement("div");
            const prepare = memoryButton("分享此来源", "button compact secondary", async () => {
              prepare.disabled = true;
              try {
                const grants = await request(path + "/surf-share-grants", { signal });
                if (!active() || serial !== generation) return;
                if (!grants.current || !grants.grant.sources?.[row.source_id]) {
                  shareBox.replaceChildren(appElement("p", "请先授权此公开来源和分享目标。", "app-scope-note")); return;
                }
                const form = appElement("form", "", "configuration-surf-form");
                const targetLabel = appElement("label", "分享到");
                const target = document.createElement("select");
                target.setAttribute("aria-label", "分享到");
                for (const id of Object.keys(grants.grant.targets)) { const option = document.createElement("option"); option.value = id; option.textContent = id; target.append(option); }
                const draftKey = path + ":" + row.job;
                const draft = apps.wechatSurfShareDrafts.get(draftKey) || { target: target.value, description: "" };
                apps.wechatSurfShareDrafts.set(draftKey, draft);
                if ([...target.options].some((option) => option.value === draft.target)) target.value = draft.target;
                target.addEventListener("change", () => { draft.target = target.value; }); targetLabel.append(target);
                const descriptionLabel = appElement("label", "分享说明（可选）");
                const description = document.createElement("textarea"); description.maxLength = 1000; description.value = draft.description;
                description.addEventListener("input", () => { draft.description = description.value; }); descriptionLabel.append(description);
                const send = appElement("button", "确认分享链接", "button compact primary"); send.type = "submit";
                const result = appElement("p", "同一目标的同一链接沿用原任务；结果未知时只查原键。", "app-scope-note"); result.setAttribute("role", "status");
                form.append(targetLabel, descriptionLabel, send, result); shareBox.replaceChildren(form);
                form.addEventListener("submit", async (event) => {
                  event.preventDefault(); if (send.disabled || !active()) return;
                  send.disabled = true;
                  try {
                    const receipt = await request(path + "/surf-shares", { method: "POST", signal,
                      body: JSON.stringify({ job: row.job, target: target.value, description: description.value }) });
                    if (!active() || serial !== generation) return;
                    const states = { accepted: "原生服务已接受", prepared: "已登记，尚未提交", unknown: "结果未知，请查原任务", queued: "已排队", failed: "失败", cancelled: "已取消" };
                    result.textContent = (states[receipt.state] || receipt.state) + " · " + receipt.idempotency_key + " · 可到投递与回执核对";
                  } catch (error) {
                    if (active() && serial === generation && !appSessionExpired([{ status: "rejected", reason: error }])) result.textContent = error.message;
                  } finally { if (active() && serial === generation) send.disabled = false; }
                });
              } catch (error) {
                if (active() && serial === generation && !appSessionExpired([{ status: "rejected", reason: error }])) shareBox.replaceChildren(appElement("p", error.message, "app-scope-note"));
              } finally { if (active() && serial === generation) prepare.disabled = false; }
            });
            detail.append(prepare, shareBox);
          }
          else detail.append(appElement("p", row.verified_public_read ? "当前来源授权已变化，保留历史摘要。" : "正文结果待核对。", "app-scope-note"));
          records.append(detail);
        }
        more.hidden = !next;
        feedback.textContent = !records.childElementCount && !next ? "还没有本机浏览记录。" : "记录按写入顺序显示，正文按需读取。";
      } catch (error) {
        if (active() && serial === generation && !appSessionExpired([{ status: "rejected", reason: error }])) {
          next = ""; more.hidden = true; records.replaceChildren(); feedback.textContent = error.message;
        }
      } finally {
        if (active() && serial === generation) { load.disabled = false; more.disabled = false; }
      }
    }
    return { node, clear };
  }
  function appWechatOwnerBinding(view, connection) {
    const panel = appElement("section", "", "configuration-owner-binding");
    const status = appElement("p", "正在读取微信身份确认…", "app-scope-note");
    const feedback = appElement("p", "", "app-scope-note");
    status.setAttribute("role", "status"); feedback.setAttribute("role", "status");
    const form = appElement("form", "", "configuration-owner-form");
    const field = appElement("label", "核对用消息编号");
    const message = document.createElement("input"); message.type = "text"; message.maxLength = 8192;
    const draft = apps.wechatOwnerDrafts.get(connection) || { message: "", preview: null, key: "", confirmed: false };
    apps.wechatOwnerDrafts.set(connection, draft);
    message.value = draft.message;
    field.append(message); form.append(field);
    const evidence = appElement("p", "", "app-scope-note");
    const confirm = appElement("label", "", "configuration-owner-confirm");
    const checked = document.createElement("input"); checked.type = "checkbox"; checked.checked = draft.confirmed;
    confirm.append(checked, document.createTextNode("确认核对到的发送者就是我本人"));
    const preview = memoryButton("开始核对", "button compact secondary", () => write("preview"));
    const bind = memoryButton("确认是我本人", "button compact primary", () => write("bind"));
    const check = memoryButton("重新核验", "button compact secondary", () => write("check"));
    const revoke = memoryButton("移除本人确认", "button compact secondary", () => write("revoke"));
    const controls = appElement("div", "", "configuration-owner-actions");
    controls.append(preview, bind, check, revoke);
    const details = appElement("details", "", "identity-details");
    details.append(appElement("summary", "核对详情"), field, evidence, confirm, controls);
    form.append(details);
    form.addEventListener("submit", (event) => { event.preventDefault(); if (!preview.disabled) void write("preview"); });
    panel.append(appElement("h4", "确认你的微信身份"), status,
      appElement("p", "收到一条你自己发来的文字后，填入消息编号确认；确认后才能使用跨会话查询和发送。", "app-scope-note"), form, feedback);
    const path = "/api/apps/wechat/connections/" + encodeURIComponent(connection) + "/owner-binding";
    const active = () => appConfiguration === view && view.section === "account" && view.connection === connection && panel.isConnected && !view.controller.signal.aborted;
    let value = null, busy = true;
    function render() {
      const binding = value?.binding;
      status.textContent = binding ? "已确认是你本人" : "还没确认是你本人";
      evidence.textContent = draft.preview ? "原生发送者 " + draft.preview.sender_id + " · 会话 " + draft.preview.thread_id : "";
      confirm.hidden = !draft.preview;
      checked.checked = draft.confirmed;
      preview.disabled = busy || !value || !message.value.trim();
      bind.disabled = busy || !value || !draft.preview || !checked.checked;
      check.disabled = busy || !value?.binding || !message.value.trim();
      revoke.disabled = busy || !value?.binding;
      message.disabled = busy;
    }
    function changed() { draft.message = message.value; draft.preview = null; draft.key = ""; draft.confirmed = false; render(); }
    message.addEventListener("input", changed);
    checked.addEventListener("change", () => { draft.confirmed = checked.checked; render(); });
    async function read() {
      try {
        const result = await request(path, { signal: view.controller.signal });
        if (!active()) return;
        value = result;
        if (draft.preview?.revision !== value.revision) { draft.preview = null; draft.confirmed = false; draft.key = ""; }
      } catch (error) {
        if (active() && !appSessionExpired([{ status: "rejected", reason: error }])) feedback.textContent = error.message;
      } finally {
        if (active()) { busy = false; render(); }
      }
    }
    async function write(action) {
      if (busy || !active() || !value) return;
      const input = { action, revision: value.revision };
      if (action !== "revoke") input.message_id = message.value.trim();
      if (action === "bind") {
        input.digest = draft.preview.digest; input.same_identity = true;
        draft.key ||= newRequestID(); input.request_key = draft.key;
      } else if (action === "revoke") input.request_key = newRequestID();
      busy = true; feedback.textContent = ""; render();
      try {
        const result = await request(path, { method: "POST", body: JSON.stringify(input), signal: view.controller.signal });
        if (!active()) return;
        if (action === "preview") {
          draft.preview = result; draft.confirmed = false; draft.key = "";
        } else if (action === "check") feedback.textContent = result.is_bound_owner ? "此消息来自你本人。" : "此消息不是你本人发来的。";
        else {
          value = result; draft.preview = null; draft.confirmed = false; draft.key = "";
          feedback.textContent = action === "bind" ? "微信身份已确认。" : "微信身份确认已移除。";
          view.crossMemoryRefresh?.();
          view.stationMemoryRefresh?.();
          view.douyinMemoryRefresh?.();
        }
      } catch (error) {
        if (active() && !appSessionExpired([{ status: "rejected", reason: error }])) {
          feedback.textContent = error.message;
          if (error.status === 409) { draft.preview = null; draft.confirmed = false; draft.key = ""; await read(); }
        }
      } finally {
        if (active()) { busy = false; render(); }
      }
    }
    render(); void read();
    return panel;
  }
  function appWechatMemoryGrants(view, connection) {
    const panel = appElement("section", "", "configuration-owner-binding");
    const content = appElement("div");
    const feedback = appElement("p", "", "app-scope-note");
    feedback.setAttribute("role", "status");
    panel.append(appElement("h4", "工作站按需查微信"), appElement("p", "选择可供工作站查询的会话。先返回相关摘要，再按引用读取。", "app-scope-note"), content, feedback);
    const path = "/api/apps/wechat/connections/" + encodeURIComponent(connection) + "/memory-grants";
    const active = () => appConfiguration === view && view.section === "account" && view.connection === connection && panel.isConnected && !view.controller.signal.aborted;
    let value = null, busy = true;
    const drafts = apps.wechatMemoryDrafts;
    let draft = drafts.get(connection);
    async function read() {
      try {
        const result = await request(path, { signal: view.controller.signal });
        if (!active()) return;
        value = result;
        if (!draft) { draft = { revision: result.revision, threads: new Set(Object.keys(result.station_reads || {})), key: newRequestID() }; drafts.set(connection, draft); }
      } catch (error) {
        if (active() && !appSessionExpired([{ status: "rejected", reason: error }])) feedback.textContent = error.message;
      } finally {
        if (active()) { busy = false; render(); }
      }
    }
    function render() {
      if (!value || !draft) return;
      const form = appElement("form", "", "configuration-owner-form");
      const available = value.available_history_threads || [];
      for (const thread of new Set([...available, ...draft.threads])) {
        const label = appElement("label", "", "configuration-owner-confirm");
        const check = document.createElement("input"); check.type = "checkbox"; check.checked = draft.threads.has(thread); check.disabled = busy;
        check.addEventListener("change", () => { if (check.checked) draft.threads.add(thread); else draft.threads.delete(thread); draft.key = newRequestID(); });
        label.append(check, document.createTextNode(thread + (available.includes(thread) ? "" : " · 当前历史授权已撤销")));
        form.append(label);
      }
      if (!available.length) form.append(appElement("p", "请先在会话与记忆中授权需要读取的会话历史。", "app-scope-note"));
      const save = appElement("button", "保存工作站查询范围", "button compact primary"); save.type = "submit"; save.disabled = busy;
      form.append(save);
      form.addEventListener("submit", async (event) => {
        event.preventDefault();
        if (!active() || busy) return;
        busy = true; render();
        try {
          const result = await request(path, { method: "PUT", body: JSON.stringify({ revision: draft.revision, request_key: draft.key, station_reads: [...draft.threads] }), signal: view.controller.signal });
          if (!active()) return;
          draft = { revision: result.revision, threads: new Set(Object.keys(result.station_reads || {})), key: newRequestID() };
          value = { ...value, ...result };
          drafts.set(connection, draft);
          feedback.textContent = "工作站查询范围已保存。";
        } catch (error) {
          if (active() && !appSessionExpired([{ status: "rejected", reason: error }])) {
            feedback.textContent = error.message;
            if (error.status === 409) await read();
          }
        } finally { if (active()) { busy = false; render(); } }
      });
      content.replaceChildren(form);
      if (draft.revision !== value.revision) content.append(memoryButton("载入最新查询范围", "button compact secondary", () => { drafts.delete(connection); draft = null; busy = true; void read(); }));
    }
    void read();
    return panel;
  }
  function appWechatCrossMemoryGrants(view, connection, stationSource = false) {
    const douyinSource = stationSource === "douyin";
    const panel = appElement("section", "", "configuration-owner-binding");
    const content = appElement("div"), status = appElement("p", "", "app-scope-note"), feedback = appElement("p", "", "app-scope-note");
    feedback.setAttribute("role", "status");
    const title = douyinSource ? "微信按需查抖音" : stationSource ? "微信按需查工作站" : "微信本人跨群查询";
    const description = douyinSource ? "选择允许本人发起的微信会话和获准抖音资料。来源取当前本机留存授权，结果通过本人私聊回传。" : stationSource ? "选择允许本人发起查询的微信会话。查询范围是当前本机主人的工作站聊天，结果只通过本人私聊回传。" : "分别选择发起会话和查询来源。只有已绑定的本人可以发起，群内查询的结果私下回传给本人。";
    panel.append(appElement("h4", title), appElement("p", description, "app-scope-note"));
    if (!stationSource) panel.append(appElement("p", "同账号跨群查询按需返回摘要和本轮引用。结果通过本人私聊回传，投递状态可在投递与回执中核对。", "app-scope-note"));
    panel.append(status, content, feedback);
    const path = "/api/apps/wechat/connections/" + encodeURIComponent(connection) + (douyinSource ? "/douyin-memory-grants" : stationSource ? "/station-memory-grants" : "/cross-memory-grants");
    const active = () => appConfiguration === view && view.section === "account" && view.connection === connection && panel.isConnected && !view.controller.signal.aborted;
    const drafts = apps.wechatCrossMemoryDrafts;
    const draftKey = stationSource ? path : connection;
    const refreshField = douyinSource ? "douyinMemoryRefresh" : stationSource ? "stationMemoryRefresh" : "crossMemoryRefresh";
    const rangeLabel = douyinSource ? "抖音查询范围" : stationSource ? "工作站查询范围" : "跨群查询范围";
    let draft = drafts.get(draftKey), value = null, busy = true, writing = false, refreshPending = false, serial = 0;
    function savedDraft(result) { return { revision: result.revision, ownerRevision: result.current_owner_revision,
      appSources: new Set(Object.keys(result.app_sources || {})), sources: new Set(Object.keys(result.sources || {})), origins: new Set(Object.keys(result.origins || {})), key: newRequestID() }; }
    async function read() {
      const ticket = ++serial;
      try {
        const result = await request(path, { signal: view.controller.signal });
        if (!active() || ticket !== serial) return;
        value = result;
        if (!draft) { draft = savedDraft(result); drafts.set(draftKey, draft); }
      } catch (error) {
        if (active() && ticket === serial && !appSessionExpired([{ status: "rejected", reason: error }])) feedback.textContent = error.message;
      } finally { if (active() && ticket === serial) { busy = false; render(); } }
    }
    function render() {
      if (!value || !draft) return;
      status.textContent = !value.owner_bound ? "请先确认你的微信身份。" :
        draft.ownerRevision !== value.current_owner_revision ? "本人确认已变化。请载入最新范围，再核对并保存。" :
          Object.keys(stationSource ? value.origins || {} : value.sources || {}).length && !value.scopes_current ? "已存范围的本人或会话授权已变化。请重新核对并保存。" :
          !value.private_reply_authorized ? "本人私聊尚无回复授权。群内查询将保持受阻。" : "本人私聊已获回复授权。";
      const form = appElement("form", "", "configuration-owner-form");
      const scopes = [["origins", "允许本人从这些会话发起", value.available_origins || []]];
      if (!stationSource) scopes.push(["sources", "允许查询这些会话的记忆", value.available_sources || []]);
      for (const [field, heading, available] of scopes) {
        const group = appElement("fieldset", "", "configuration-cross-scope"); group.append(appElement("legend", heading));
        for (const thread of new Set([...available, ...draft[field]])) {
          const label = appElement("label", "", "configuration-owner-confirm");
          const check = document.createElement("input"); check.type = "checkbox"; check.checked = draft[field].has(thread); check.disabled = busy;
          check.addEventListener("change", () => { if (check.checked) draft[field].add(thread); else draft[field].delete(thread); draft.key = newRequestID(); });
          label.append(check, document.createTextNode(thread + (available.includes(thread) ? "" : " · 当前会话授权已撤销"))); group.append(label);
        }
        if (!available.length) group.append(appElement("p", field === "sources" ? "请先授权来源会话的历史读取。" : "请先授权发起会话的回复。", "app-scope-note"));
        form.append(group);
      }
      if (douyinSource) {
        draft.appSources ||= new Set();
        const group = appElement("fieldset", "", "configuration-cross-scope");
        group.append(appElement("legend", "允许查询的抖音记忆来源"));
        const labels = { works: "本人作品文字", comments: "本人作品评论", notices: "互动通知" };
        const available = value.available_app_sources || [];
        for (const kind of new Set([...available.map((source) => source.kind), ...draft.appSources])) {
          const label = appElement("label", "", "configuration-owner-confirm");
          const checkbox = document.createElement("input");
          checkbox.type = "checkbox"; checkbox.checked = draft.appSources.has(kind); checkbox.disabled = busy;
          checkbox.addEventListener("change", () => {
            if (checkbox.checked) draft.appSources.add(kind); else draft.appSources.delete(kind);
            draft.key = newRequestID();
          });
          label.append(checkbox, document.createTextNode((labels[kind] || kind) +
            (available.some((source) => source.kind === kind) ? "" : " · 当前来源已撤销")));
          group.append(label);
        }
        if (!available.length) group.append(appElement("p", "请在抖音工作台中核对本机记忆留存与读取授权。", "app-scope-note"));
        form.append(group);
      }
      const save = appElement("button", "保存微信" + rangeLabel, "button compact primary"); save.type = "submit"; save.disabled = busy;
      const revoke = memoryButton("撤销全部" + rangeLabel, "button compact secondary", () => {
        if (busy || !active()) return;
        draft.sources.clear(); draft.origins.clear(); draft.appSources?.clear(); draft.key = newRequestID(); render(); void write();
      });
      revoke.disabled = busy; form.append(save, revoke);
      async function write() {
        if (busy || !active()) return;
        busy = true; writing = true; feedback.textContent = ""; render();
        try {
          const result = await request(path, { method: "PUT", body: JSON.stringify({ revision: draft.revision, owner_revision: draft.ownerRevision, request_key: draft.key,
            sources: [...draft.sources], origins: [...draft.origins], ...(douyinSource ? { app_sources: [...draft.appSources] } : {}) }), signal: view.controller.signal });
          if (!active()) return;
          value = result; draft = savedDraft(result); drafts.set(draftKey, draft); feedback.textContent = "微信" + rangeLabel + "已保存。";
        } catch (error) {
          if (active() && !appSessionExpired([{ status: "rejected", reason: error }])) { feedback.textContent = error.message; if (error.status === 409) await read(); }
        } finally {
          writing = false;
          if (active()) { busy = false; render(); if (refreshPending) { refreshPending = false; view[refreshField](); } }
        }
      }
      form.addEventListener("submit", (event) => { event.preventDefault(); void write(); });
      content.replaceChildren(form);
      const refresh = memoryButton("刷新本人及会话授权", "button compact secondary", () => { if (!busy) { busy = true; render(); void read(); } }); refresh.disabled = busy; content.append(refresh);
      if (draft.revision !== value.revision || draft.ownerRevision !== value.current_owner_revision)
        content.append(memoryButton("载入最新" + rangeLabel, "button compact secondary", () => { drafts.delete(draftKey); draft = null; busy = true; void read(); }));
    }
    view[refreshField] = () => { if (active()) { if (writing) { refreshPending = true; return; } busy = true; render(); void read(); } };
    void read(); return panel;
  }
  function appConfigurationFlow(view, connection) {
    const frame = document.createElement("iframe");
    frame.className = "wechat-workbench-frame";
    frame.title = "微信流程与状态";
    frame.src = "/apps/wechat/workbench?" + new URLSearchParams({ connection });
    view.flowCleanup?.();
    const receive = (event) => {
      if (event.origin !== location.origin || event.source !== frame.contentWindow || !frame.isConnected ||
          appConfiguration !== view || view.section !== "flow" || view.connection !== connection ||
          event.data?.type !== "ahs:wechat-section" || event.data.connection !== connection) return;
      const section = event.data.section;
      const local = { overview: "overview", wechat: "account", chat: "conversations", rules: "rules", catalog: "conversations",
        agent: "tasks", companion: "account", memory: "conversations", permissions: "account", whale: "account",
        tools: "delivery", logs: "rounds", surf: "surf" }[section];
      if (local) { selectAppConfiguration(view, local); return; }
      const tab = { provider: "settings-tab", plugins: "project-tools-tab", mcp: "project-tools-tab", mobile: "project-tools-tab" }[section];
      if (tab) {
        $("#app-configuration").close(); $("#app-dialog").close(); $("#" + tab).click();
      }
    };
    window.addEventListener("message", receive);
    const cleanup = () => window.removeEventListener("message", receive);
    view.flowCleanup = cleanup;
    view.controller.signal.addEventListener("abort", cleanup, { once: true });
    return frame;
  }
  function douyinRoundToday() {
    const parts = new Intl.DateTimeFormat("en-US", { timeZone: "Asia/Shanghai", year: "numeric", month: "2-digit", day: "2-digit" }).formatToParts(new Date());
    const values = Object.fromEntries(parts.map((part) => [part.type, part.value]));
    return values.year + "-" + values.month + "-" + values.day;
  }
  function douyinRoundTime(value) {
    if (typeof value !== "string" || !value) return "未提供";
    const date = new Date(value);
    return Number.isFinite(date.getTime()) ? date.toLocaleString("zh-CN", { timeZone: "Asia/Shanghai", hour12: false }) : "时间待核对";
  }
  function douyinExecutionRoundsPanel(view) {
    const panel = appElement("section", "", "configuration-rounds douyin-rounds");
    panel.setAttribute("aria-label", "抖音执行回合");
    const intro = appElement("p", "查看已保存通知；仅核对本人作品的主评论和直接回复自己的子评论。", "app-scope-note");
    const filters = appElement("div", "", "configuration-round-filters douyin-round-filters");
    const dateLabel = appElement("label", "首次观察日期（北京时间）");
    const date = document.createElement("input");
    date.type = "date";
    date.value = view.douyinRoundDate || douyinRoundToday();
    dateLabel.append(date);
    const limitLabel = appElement("label", "每页作品和记录数（1–1000）");
    const limitInput = document.createElement("input");
    limitInput.type = "number";
    limitInput.min = "1";
    limitInput.max = "1000";
    limitInput.step = "1";
    limitInput.value = String(view.douyinRoundLimit || 20);
    limitLabel.append(limitInput);
    const groupHeading = appElement("h3", "作品分组", "douyin-round-section-title");
    groupHeading.hidden = true;
    const groups = appElement("div", "", "douyin-round-groups");
    const groupMore = memoryButton("更多作品", "button compact secondary", () => void loadGroups(true));
    groupMore.hidden = true;
    const selectedHeading = appElement("h3", "选择作品查看通知", "douyin-round-section-title");
    selectedHeading.hidden = true;
    const context = appElement("div", "作品证据尚未读取。", "app-scope-note douyin-round-context");
    context.hidden = true;
    const contextAction = memoryButton("让 Agent 核对此作品资料与音画", "button compact secondary", () => {
      if (!selectedWorkID || !/^[1-9]\d{0,19}$/.test(selectedWorkID)) return;
      const draft = `请只针对北京时间 ${date.value} 的抖音执行回合中作品 ${selectedWorkID} 建立评论回复上下文。先用 douyin_rounds 的 context 首读已保存的作品资料、简介和音画证据。若 ownership=verified_own_work 且 audio_complete、visual_complete 均为真，只用 next_cursor 逐页续读到 agent_context_read_complete=true，不重复调用 prepare。否则用 locate 逐页核对当前创作者账号、本人作品及标题简介，取得临时 content_id；再用 prepare 只补缺失的音轨或画面页，读画面时显式指定 visual_pages，依据返回进度续办至 audio_complete 和 visual_complete 均为真。临时入口失效时先报告已有覆盖和可能重复处理的费用；补证后用 context 从首页重读到 agent_context_read_complete=true。若 context 返回 restart_required，丢弃旧页并从头读取。按作品独立整理时间戳、媒体哈希、实际覆盖范围与缺口，只为这件作品生成内容摘要。画面采样不能称为逐帧理解；通知与目标评论、直接父评论的对应关系未核实前，不要创建或发送评论回复，也不要点赞或投稿。若账号、作品归属、授权、媒体原件或分页无法核实，请报告停止位置。`;
      handoffDouyinWorkbenchChat(draft, feedback);
    });
    contextAction.hidden = true;
    const contextMore = memoryButton("更多音画证据", "button compact secondary", () => void loadContext(!contextNeedsRestart));
    contextMore.hidden = true;
    const records = appElement("div", "", "douyin-round-records");
    const feedback = appElement("p", "", "apps-feedback douyin-round-feedback");
    feedback.setAttribute("role", "status");
    feedback.tabIndex = -1;
    const more = memoryButton("该作品较早通知", "button compact secondary", () => void loadRounds(true));
    more.hidden = true;
    const refresh = memoryButton("查看已保存通知", "button compact secondary", () => void loadGroups());
    filters.append(dateLabel, limitLabel, refresh);
    panel.append(intro, filters, feedback, groupHeading, groups, groupMore, selectedHeading, context, contextAction, contextMore, records, more);
    let nextGroupCursor = "", nextBefore = "", selectedWorkID = null;
    let nextContextOffset = null, nextContextCursor = "", contextNeedsRestart = false;
    let groupGeneration = 0, roundGeneration = 0, contextGeneration = 0;
    let groupController = null, roundController = null, contextController = null;
    const usedGroupCursors = new Set(), usedRoundCursors = new Set(), usedContextCursors = new Set(), knownGroupIDs = new Set();
    const active = () => appConfiguration === view && view.record.id === "douyin" && view.section === "rounds" && panel.isConnected;
    view.douyinRoundsAbort = { abort() { groupController?.abort(); roundController?.abort(); contextController?.abort(); } };
    function validFilters() {
      const limit = Number(limitInput.value);
      if (!/^\d{4}-\d{2}-\d{2}$/.test(date.value)) {
        feedback.textContent = "请选择有效的查看日期。"; date.focus(); return null;
      }
      if (limitInput.validity.badInput || !Number.isSafeInteger(limit) || limit < 1 || limit > 1000) {
        feedback.textContent = "每页数量须为 1–1000 的整数，更多内容可按游标续页。"; limitInput.focus(); return null;
      }
      view.douyinRoundDate = date.value;
      view.douyinRoundLimit = limit;
      return limit;
    }
    function selectWork(workID, label) {
      if (!active() || selectedWorkID === workID) return;
      selectedWorkID = workID;
      selectedHeading.textContent = label + "的通知";
      selectedHeading.hidden = false;
      context.hidden = false;
      context.textContent = "作品证据尚未读取。";
      contextAction.hidden = !/^[1-9]\d{0,19}$/.test(workID);
      for (const button of groups.querySelectorAll("button[data-work-id]")) {
        button.setAttribute("aria-pressed", String(button.dataset.workId === workID));
      }
      void loadRounds();
      void loadContext();
    }
    function roundCard(item) {
      const noticeDay = date.value;
      const card = appElement("article", "", "douyin-round-card");
      const header = appElement("div", "", "douyin-round-card-header");
      header.append(appElement("h4", "通知 " + item.notice_id), appElement("span", "待核对", "station-label"));
      const facts = appElement("dl", "", "douyin-round-facts");
      const detailLabels = {
        not_observed: "页面未自然返回该通知详情", partial: "详情只返回了部分通知", in_flight: "详情请求仍在处理",
        invalid_response: "详情响应未通过核对", conflict: "详情与列表证据冲突", account_unverified: "详情账号未核对",
        invalid_fields: "详情候选字段无效", observed_no_candidates: "已取得详情，没有可用编号",
        observed_candidate: "已取得详情编号，仍需关联核对",
      };
      const fields = [
        ["通知时间", douyinRoundTime(item.created_at)],
        ["详情", detailLabels[item.detail_status] || "待核对"],
      ];
      if (item.candidates.length) fields.push(["列表候选（未核实）", item.candidates.map((candidate) => candidate.path + "=" + candidate.id).join("；")]);
      if (item.detail_candidates.length) fields.push(["详情候选（未核实）", item.detail_candidates.map((candidate) => candidate.path + "=" + candidate.id).join("；")]);
      for (const [name, value] of fields) facts.append(appElement("dt", name), appElement("dd", value));
      card.append(header, facts);
      const detailTarget = item.detail_status === "observed_candidate" &&
        item.detail_candidates.some((candidate) => ["cid", "real_cid", "comment.cid", "comment.comment.cid", "reply_comment.cid"].includes(candidate.path));
      const listPaths = new Set(item.candidates.map((candidate) => candidate.path));
      const listTarget = item.type === 31 && /^[1-9]\d{0,19}$/.test(item.notice_id || "") &&
        ["not_observed", "partial"].includes(item.detail_status) && listPaths.size === item.candidates.length &&
        item.candidates.some((candidate) => candidate.path === "comment.comment.cid") &&
        item.candidates.every((candidate) => ["comment.comment.cid", "comment.parent_id"].includes(candidate.path));
      if ((detailTarget || listTarget) && /^[1-9]\d{0,19}$/.test(item.work_id || "")) {
        card.append(memoryButton("让 Agent 核对并准备回复", "button compact secondary", () => {
          const draft = `请处理北京时间 ${noticeDay} 的抖音作品 ${item.work_id} 收到的通知 ${item.notice_id}。先用 douyin_rounds 的 notice 核对已保存通知，并在本轮用 context 从首页顺序读完同一作品的简介、音轨和画面证据，直到 agent_context_read_complete=true；证据缺失时再用 locate、prepare 补齐，然后从首页重读。详情候选或结构唯一的 31 类列表候选可用 relation 对明确 CID 做只读定向探测；comment.parent_id 只是主楼候选，须与目标行的 reply_id 核对，直接父评论须另看 reply_to_reply_id。关系核实且符合“主评论或直接回复本账号子评论”时，用 locate 取得当前本人作品 content_id，并先用 app_observe(comments) 建立该作品入口，再调用 douyin_notice_reply(create) 保存待提交回复任务及草稿正文供我审阅。候选冲突、缺页、账号或父评论不明时说明停止位置，不要猜目标或遍历评论区。不要提交回复、点赞或投稿。`;
          handoffDouyinWorkbenchChat(draft, feedback);
        }));
      }
      return card;
    }
    async function loadGroups(append = false) {
      if (!active()) return;
      const limit = validFilters();
      if (limit === null || (append && !nextGroupCursor)) return;
      const cursor = append ? nextGroupCursor : "";
      const moreFocused = append && document.activeElement === groupMore;
      groupController?.abort();
      if (!append) {
        roundController?.abort();
        contextController?.abort();
        ++roundGeneration;
        ++contextGeneration;
        groups.replaceChildren(); records.replaceChildren();
        selectedWorkID = null; nextBefore = ""; nextGroupCursor = "";
        nextContextOffset = null; nextContextCursor = ""; contextNeedsRestart = false; usedContextCursors.clear(); contextMore.hidden = true;
        contextAction.hidden = true;
        context.textContent = "请选择作品查看已保存的作品资料和音画证据。";
        usedGroupCursors.clear(); usedRoundCursors.clear(); knownGroupIDs.clear();
        groupMore.hidden = true; more.hidden = true;
        groupHeading.hidden = true;
        selectedHeading.hidden = true;
        context.hidden = true;
        selectedHeading.textContent = "选择作品查看通知";
      }
      const currentController = new AbortController();
      groupController = currentController;
      const generation = ++groupGeneration;
      panel.setAttribute("aria-busy", "true");
      feedback.textContent = "正在按作品整理本机已保存的通知…";
      const query = new URLSearchParams({ date: date.value, limit: String(limit) });
      if (cursor) query.set("cursor", cursor);
      try {
        const result = await request("/api/local/apps/douyin/execution-rounds/works?" + query, { signal: currentController.signal });
        if (!active() || generation !== groupGeneration || currentController.signal.aborted) return;
        if (result.date !== date.value || result.coverage !== "notice_work_groups" || !Array.isArray(result.groups) ||
            typeof result.next_cursor !== "string" || !Number.isSafeInteger(result.effective_limit) || result.effective_limit !== limit) {
          throw new Error("抖音作品分组返回格式无效，请稍后重试。");
        }
        if (result.next_cursor && (result.next_cursor === cursor || usedGroupCursors.has(result.next_cursor))) {
          throw new Error("作品分组续页位置未前进，请重新选择日期查看。");
        }
        const pageIDs = new Set();
        const buttons = result.groups.map((group) => {
          if (!group || typeof group.work_id !== "string" ||
              (group.work_id !== "" && !/^[1-9]\d{0,19}$/.test(group.work_id)) ||
              !Number.isSafeInteger(group.notice_count) || group.notice_count < 1 ||
              group.ownership !== "unverified" || pageIDs.has(group.work_id) || knownGroupIDs.has(group.work_id)) {
            throw new Error("抖音作品分组证据返回格式无效，请稍后重试。");
          }
          pageIDs.add(group.work_id);
          const label = group.work_id ? "作品 " + group.work_id : "未提供作品编号";
          const button = memoryButton(label + " · " + group.notice_count + " 条通知", "button compact secondary douyin-round-group", () => selectWork(group.work_id, label));
          button.dataset.workId = group.work_id;
          button.setAttribute("aria-pressed", "false");
          return button;
        });
        if (cursor) usedGroupCursors.add(cursor);
        for (const id of pageIDs) knownGroupIDs.add(id);
        groups.append(...buttons);
        groupHeading.hidden = groups.childElementCount === 0;
        nextGroupCursor = result.next_cursor;
        groupMore.hidden = !nextGroupCursor;
        feedback.textContent = groups.childElementCount ? "已列出 " + groups.childElementCount + " 个作品。" :
          "所选日期没有已保存的通知；不代表抖音平台没有互动消息。";
        if (selectedWorkID === null && buttons.length) buttons[0].click();
        if (moreFocused && groupMore.hidden) feedback.focus({ preventScroll: true });
      } catch (error) {
        if (active() && generation === groupGeneration && !currentController.signal.aborted && !appSessionExpired([{ status: "rejected", reason: error }])) {
          feedback.textContent = error.message;
          groupMore.hidden = !nextGroupCursor;
        }
      } finally {
        if (active() && generation === groupGeneration) panel.setAttribute("aria-busy", "false");
      }
    }
    async function loadRounds(append = false) {
      if (!active() || selectedWorkID === null) return;
      const limit = validFilters();
      if (limit === null || (append && !nextBefore)) return;
      const workID = selectedWorkID, before = append ? nextBefore : "";
      const moreFocused = append && document.activeElement === more;
      roundController?.abort();
      const currentController = new AbortController();
      roundController = currentController;
      const generation = ++roundGeneration;
      if (!append) { records.replaceChildren(); nextBefore = ""; usedRoundCursors.clear(); more.hidden = true; }
      feedback.textContent = "正在读取该作品的已保存通知…";
      const query = new URLSearchParams({ date: date.value, limit: String(limit), work_id: workID });
      if (before) query.set("before", before);
      try {
        const result = await request("/api/local/apps/douyin/execution-rounds?" + query, { signal: currentController.signal });
        if (!active() || generation !== roundGeneration || currentController.signal.aborted || selectedWorkID !== workID) return;
        if (result.date !== date.value || result.coverage !== "notice_metadata" || result.group_selected !== true || result.selected_work_id !== workID ||
            !Array.isArray(result.rounds) || typeof result.next_before !== "string" ||
            !Number.isSafeInteger(result.effective_limit) || result.effective_limit !== limit) {
          throw new Error("抖音执行回合返回格式无效，请稍后重试。");
        }
        if (result.next_before && (result.next_before === before || usedRoundCursors.has(result.next_before))) {
          throw new Error("该作品较早通知的续页位置未前进，请重新选择日期查看。");
        }
        const cards = result.rounds.map((item) => {
          if (!item || typeof item.notice_id !== "string" || !item.notice_id || !Number.isInteger(item.type) || item.work_id !== workID ||
              typeof item.created_at !== "string" || typeof item.observed_at !== "string" ||
              item.state !== "待核对" || item.reason !== "证据不足" || item.reply_eligible !== false ||
              !Array.isArray(item.candidates) || item.candidates.length > 16 ||
              !item.candidates.every((candidate) => candidate && typeof candidate.path === "string" && typeof candidate.id === "string" && /^[1-9]\d{0,19}$/.test(candidate.id)) ||
              !["not_observed", "partial", "in_flight", "invalid_response", "conflict", "account_unverified", "invalid_fields", "observed_no_candidates", "observed_candidate"].includes(item.detail_status) ||
              !Array.isArray(item.detail_candidates) || item.detail_candidates.length > 16 ||
              !item.detail_candidates.every((candidate) => candidate && typeof candidate.path === "string" && typeof candidate.id === "string" && /^[1-9]\d{0,19}$/.test(candidate.id))) {
            throw new Error("抖音通知证据返回格式无效，请稍后重试。");
          }
          return roundCard(item);
        });
        if (before) usedRoundCursors.add(before);
        records.append(...cards);
        nextBefore = result.next_before;
        more.hidden = !nextBefore;
        feedback.textContent = "已显示 " + records.childElementCount + " 条通知。";
        if (moreFocused && more.hidden) feedback.focus({ preventScroll: true });
      } catch (error) {
        if (active() && generation === roundGeneration && !currentController.signal.aborted && !appSessionExpired([{ status: "rejected", reason: error }])) {
          feedback.textContent = error.message;
          more.hidden = !nextBefore;
        }
      }
    }
    async function loadContext(append = false) {
      if (!active() || selectedWorkID === null) return;
      const workID = selectedWorkID;
      if (!workID) {
        context.textContent = "通知未提供作品编号，无法核对本人作品简介或关联视频证据；不会回复。";
        contextMore.hidden = true; contextAction.hidden = true;
        return;
      }
      if (append && (!nextContextCursor || nextContextOffset === null)) return;
      const offset = append ? nextContextOffset : 0;
      const cursor = append ? nextContextCursor : "";
      contextController?.abort();
      const currentController = new AbortController();
      contextController = currentController;
      const generation = ++contextGeneration;
      if (!append) {
        nextContextOffset = null; nextContextCursor = ""; contextNeedsRestart = false; usedContextCursors.clear();
        contextMore.textContent = "更多音画证据";
        contextMore.hidden = true;
        context.replaceChildren(appElement("p", "正在读取本机已保存的作品证据…"));
      }
      const query = new URLSearchParams({ date: date.value, work_id: workID, limit: "20" });
      if (cursor) query.set("cursor", cursor);
      try {
        const result = await request("/api/local/apps/douyin/execution-rounds/context?" + query, { signal: currentController.signal });
        if (!active() || currentController.signal.aborted || generation !== contextGeneration || selectedWorkID !== workID) return;
        if (result.work_id === workID && result.restart_required === true && result.snapshot_state === "restart_required" &&
            result.ownership === "unverified" && result.reply_eligible === false &&
            Array.isArray(result.media_pages) && result.media_pages.length === 0 && result.next_cursor === "") {
          nextContextOffset = null; nextContextCursor = ""; contextNeedsRestart = true; usedContextCursors.clear();
          context.replaceChildren(appElement("p", "作品资料或已保存音画证据在翻页期间发生变化。旧页已丢弃，请从头读取同一作品。"));
          contextAction.hidden = false;
          contextMore.textContent = "重新读取作品证据"; contextMore.hidden = false;
          return;
        }
        if (result.work_id !== workID || !["unverified", "verified_own_work"].includes(result.ownership) ||
            result.reply_eligible !== false || result.restart_required !== false ||
            !["stable", "unverified"].includes(result.snapshot_state) || typeof result.next_cursor !== "string" ||
            typeof result.audio_complete !== "boolean" || typeof result.visual_complete !== "boolean" ||
            !Array.isArray(result.media_pages) || !Number.isSafeInteger(result.media_page_count) || result.media_page_count < 0 ||
            result.media_page_count < offset + result.media_pages.length || !Number.isSafeInteger(result.effective_limit) || result.effective_limit !== 20 ||
            (result.next_offset !== undefined && (!Number.isSafeInteger(result.next_offset) || result.next_offset <= offset)) ||
            (result.next_offset !== undefined) !== Boolean(result.next_cursor) ||
            (append && result.snapshot_state !== "stable")) {
          throw new Error("抖音作品上下文返回格式无效，请稍后重试。");
        }
        if (result.next_cursor && (result.next_cursor === cursor || usedContextCursors.has(result.next_cursor))) {
          throw new Error("作品证据续页位置未前进，请重新读取该作品。");
        }
        if (!append) {
          context.replaceChildren();
          if (result.ownership === "unverified") {
            context.append(appElement("p", "作品归属待核对。"));
          } else {
            context.append(appElement("p", "作品已核对；评论关系待核对。"));
            if (typeof result.creator_text === "string" && result.creator_text) {
              context.append(appElement("pre", result.creator_text, "douyin-round-creator-text"));
            }
            if (typeof result.creator_coverage === "string" && result.creator_coverage) {
              context.append(appElement("p", "作品资料范围：" + result.creator_coverage));
            }
            context.append(appElement("p", "音轨 " + (result.audio_complete ? "已完成" : "未完成") +
              " · 画面采样 " + (result.visual_complete ? "已完成" : "未完成")));
          }
          contextAction.hidden = false;
        }
        if (result.ownership === "verified_own_work") {
          for (const page of result.media_pages) {
            if (!page || !["audio", "visual"].includes(page.field) || typeof page.coverage !== "string" ||
                typeof page.observed_at !== "string" || typeof page.complete !== "boolean" ||
                (page.text !== undefined && typeof page.text !== "string")) {
              throw new Error("抖音音画证据返回格式无效，请稍后重试。");
            }
            const item = appElement("article", "", "douyin-round-media-page");
            item.append(appElement("strong", page.field === "audio" ? "音轨转写" : "画面采样"),
              appElement("p", page.coverage + " · 本机观察 " + douyinRoundTime(page.observed_at)),
              appElement("pre", page.text || "本页没有可显示的文字", "douyin-round-media-text"));
            context.append(item);
          }
        }
        if (cursor) usedContextCursors.add(cursor);
        nextContextOffset = result.next_offset ?? null;
        nextContextCursor = result.next_cursor;
        contextMore.hidden = nextContextOffset === null || result.ownership !== "verified_own_work";
      } catch (error) {
        if (active() && generation === contextGeneration && !currentController.signal.aborted && !appSessionExpired([{ status: "rejected", reason: error }])) {
          if (!append) context.replaceChildren();
          context.append(appElement("p", error.message));
        }
      }
    }
    date.addEventListener("change", () => void loadGroups());
    limitInput.addEventListener("change", () => void loadGroups());
    queueMicrotask(() => { if (active()) void loadGroups(); });
    return panel;
  }
  function appConfigurationRounds(view, connection) {
    const panel = appElement("section", "", "configuration-rounds");
    const date = document.createElement("input");
    date.type = "date";
    view.roundDates ||= new Map();
    date.value = view.roundDates.get(connection) || "";
    const label = appElement("label", "查看日期"); label.append(date);
    const controls = appElement("div", "", "configuration-round-filters"); controls.append(label);
    const feedback = appElement("p", "", "apps-feedback"); feedback.setAttribute("role", "status");
    const records = appElement("div", "", "configuration-round-records"), groups = new Map();
    const labels = {
      message_received: "收到消息", message_queued: "已排队，等待处理", message_processing: "正在处理消息",
      generation_started: "正在理解需求", character_decision: "已完成需求判断",
      message_aggregated: "已收到补充消息", generation_followup_consumed: "正在结合补充消息处理",
      generation_followup_settled: "补充消息已处理", media_understood: "已读懂收到的资料",
      utterance_plan_queued: "正在准备回复", utterance_plan_revised: "已根据新消息调整回复",
      utterance_plan_paused: "回复计划已暂停", utterance_plan_stopped: "已停止回复计划",
      utterance_review_failed: "本次回复核对未完成", generation_revised: "已调整处理计划",
      generation_review_retained: "已核对并保留当前处理计划", message_sent: "微信已接受回复",
      message_progress: "微信已接受进度消息", message_processed: "本轮消息已处理",
      message_skipped: "本条消息无需回复", generation_paused: "已暂停处理",
      generation_stopped: "已停止本轮处理", delivery_stopped: "已停止后续发送", delivery_retry: "正在重试发送",
      delivery_waiting: "正在等待发送结果", agent_task_started: "正在继续之前的任务",
      agent_task_cancelled: "任务已取消", conversation_wake_scheduled: "已安排稍后继续",
      conversation_wake_started: "正在继续处理", conversation_wake_stopped: "已取消稍后续办",
      conversation_wake_deferred: "已延后继续处理", conversation_wake_rescheduled: "已重新安排继续处理",
      background_turn_yield_requested: "收到新问题，正在保存当前任务", background_turn_yielded: "任务已保存，优先处理新问题",
      surf_started: "正在浏览资料", surf_review: "已核对浏览结果", send_failed: "回复暂未发送成功",
      model_retry_scheduled: "已安排重试模型请求", model_failed: "本次模型请求未完成",
      model_decision_failed: "本次需求判断未完成", model_recovery_blocked: "模型恢复暂未完成",
      message_read_pending: "正在等待原消息", contact_check_pending: "正在核对联系人",
      history_read_coverage: "已核对聊天记录读取范围", media_observation_incomplete: "资料读取尚未完成",
      media_stopped: "已停止资料处理", media_reply_stopped: "已停止后续媒体回复",
      preferred_group_share_observed: "已读取群内分享", group_input_read_failed: "群消息读取未完成",
      background_video_read_failed: "视频读取未完成", message_interrupted_after_send: "发送后处理被中断，等待核对结果",
      tool_task_timeout: "工具处理用时较长，结果仍需确认", tool_task_interrupted: "工具处理已中断",
      tool_task_finished_without_result: "工具任务已结束，尚无可用结果", tool_progress_failed: "工具进度消息未发送成功",
      tool_progress_receipt_unknown: "工具进度消息的发送结果待确认", tool_started: "开始调用工具",
      tool_completed: "工具调用完成", tool_failed: "工具调用失败", tool_blocked: "工具调用未获准", tool_cancelled: "工具调用已取消",
      tool_retry_scheduled: "已安排重试工具调用"
    };
    const statuses = {
      running: "执行中", started: "执行中", processing: "处理中", completed: "已完成", complete: "已完成",
      success: "已完成", succeeded: "已完成", done: "已完成", failed: "失败", error: "失败",
      blocked: "未获准", denied: "未获准", forbidden: "未获准", timeout: "超时", retry: "等待重试",
      retrying: "重试中", retry_scheduled: "等待重试", scheduled: "已安排", waiting: "等待中",
      queued: "已排队", received: "已接收", accepted: "微信已接受", sent: "已提交",
      stopped: "已停止", cancelled: "已取消", canceled: "已取消", paused: "已暂停",
      unknown: "结果待确认", needs_review: "待核对", silent: "无需回复", skipped: "已跳过"
    };
    const reasons = {
      operation_reported_privately: "处理失败，已另行通知管理员", conversation_not_allowed: "会话不在回复范围内", non_text_message: "不是当前可处理的消息类型",
      ai_label_loop_prevention: "跳过带有 AI 标记的消息，避免循环", social_permission_denied: "未授权群聊观察或自主接话", not_a_verified_mention: "没有识别到真正的 @ 本账号",
      group_prefix_not_matched_or_empty: "群聊触发前缀不匹配或正文为空", private_prefix_not_matched_or_empty: "私信触发前缀不匹配或正文为空", empty_prompt: "去掉 @ 后正文为空",
      model_chose_silence: "角色选择保持安静", grounding_check_failed: "回复复核未完成，草稿未发送", grounding_check_rejected: "回复复核未通过，草稿未发送",
      grounding_context_invalidated: "复核前依据已变化，草稿已作废", grounding_check_stopped_unverified_reply: "回复复核未完成，草稿未发送",
      invalid_model_decision: "模型返回的决策格式无效，未发送", invalid_tool_arguments: "工具参数格式无效", tool_unavailable_or_budget_exhausted: "工具不可用或调用次数已用尽",
      hourly_reply_budget: "回复预算已用尽", quiet_hours: "处于安静时段", proactive_permission_denied: "自主发言与冲浪未开启", text_reply_permission_denied: "发送权限不足",
      media_unavailable_or_permission_denied: "生成媒体不可用或没有发送权限", source_identity_conflict_or_unavailable: "消息来源身份冲突，未生成回复", auth_required: "微信登录需要重新验证",
      submission_outcome_unknown: "原生发送未取得可验证回执，结果待确认", receipt_wait_timeout: "等待发送回执超时，结果待确认", receipt_lookup_failed: "读取发送回执失败，结果待确认",
      send_outcome_unknown: "发送结果不确定，未自动重发", wechat_rejected: "微信拒绝了本次消息", service_rejected: "微信服务拒绝了本次消息", wechat_not_ready: "微信登录或发送连接未就绪",
      transport_unavailable: "原生发送连接不可用，结果待确认", delivery_reconciliation_pending: "已安排延迟核对回执与同步记录", delivery_random_backoff: "发送结果未确认，已安排随机退避核对与补发",
      delivery_pacing: "等待会话内消息发送间隔", media_processing_failed: "附件在发送前处理失败，未自动重发", unsupported_media: "附件格式不受支持，未自动重发",
      incoming_media_download_failed: "收到的附件下载失败", media_understanding_disabled: "此类媒体理解已关闭", memory_record_unavailable: "当前范围内没有可读取的记录",
      persistent_task_continuation: "恢复已保存任务，结合最新上下文继续判断", durable_operation_no_replay: "操作已记录，重复调用不会重新执行",
      tool_budget_exhausted: "本轮工具调用预算已用尽", tool_unavailable_or_budget_exhausted: "工具不可用或本轮预算已用尽"
    };
    const toolNames = {
      memory_search: "搜索会话记忆", memory_read: "读取相关记忆", web_search: "搜索网页", web_fetch: "读取网页",
      wechat_history: "查找聊天记录", wechat_search: "搜索聊天记录", wechat_messages: "读取原消息",
      agent_task: "保存持续任务", agent_tasks: "查看持续任务", agent_clock: "读取时间",
      server_read: "读取文件", server_write: "保存文件", server_search: "搜索文件", server_exec: "执行处理任务",
      workspace_read: "读取工作笔记", workspace_write: "保存工作笔记", workspace_search: "搜索工作笔记",
      video_inspect: "理解视频内容", speech_synthesize: "制作语音", music_generate: "创作音乐",
      project_audio_cpp_models: "查看本机语音模型", project_audio_cpp_synthesize: "生成本机语音",
      project_audio_cpp_transcribe: "识别本机语音", plugin_job_status: "查看工具进度", plugin_job_cancel: "停止工具任务",
      document_inspect: "读取文档", document_export_pdf: "导出 PDF", agent_owner_report: "向主人私下汇报"
    };
    const messageStates = {
      no_conversation_grant: "当前会话读取已关闭，消息原文已隐藏。",
      source_unavailable: "原消息暂不可用，以下仍可查看已保存的处理过程。",
      changed_or_forgotten: "这条消息已更正或清除，原文不再显示。"
    };
    const toolStages = { dispatch: "提交调用", invocation: "调用工具", execute: "执行工具", execution: "执行工具", http: "请求服务", decode: "解析结果", authorization: "核对权限", retry: "重试", retry_wait: "等待重试", completed: "已完成" };
    const toolResults = {
      ok: "成功", success: "成功", completed: "已完成", service_unavailable: "服务暂不可用", tool_unavailable: "工具暂不可用",
      timeout: "调用超时", deadline_exceeded: "调用超时", context_deadline_exceeded: "调用超时", permission_denied: "权限已变化",
      forbidden: "未获准执行", authorization_changed: "权限已变化", source_changed: "来源已变化", source_unavailable: "来源暂不可用",
      invalid_arguments: "参数无效", invalid_input: "输入无效", cancelled: "调用已取消", canceled: "调用已取消",
      outcome_unknown: "结果待核对", needs_review: "结果待核对", retry_scheduled: "已安排重试"
    };
    let next = "", serial = 0;
    const active = () => appConfiguration === view && view.section === "rounds" && view.connection === connection && panel.isConnected;
    const current = (group, generation) => active() && generation === serial && groups.get(group.key) === group;
    const ordered = (group) => [...group.steps.values()].sort((a, b) => a.sequence - b.sequence);
    function describe(step) {
      if (labels[step.event]) return labels[step.event];
      if (step.tool) return step.category === "error" ? "工具处理未完成" : "工具处理记录";
      return { received: "收到消息", decision: "正在判断下一步", sent: "发送结果已更新", error: "这一步未完成" }[step.category] || "处理记录";
    }
    function time(step) {
      const at = new Date(step.at);
      return Number.isNaN(at.getTime()) ? "" : at.toLocaleTimeString("zh-CN", { timeZone: "Asia/Shanghai", hour12: false });
    }
    function status(step) {
      if (step.event === "tool_started") return "执行中";
      if (step.event === "tool_completed") return "已完成";
      if (step.event === "tool_failed") return "失败";
      if (step.event === "tool_blocked") return "未获准";
      if (step.event === "tool_cancelled") return "已取消";
      if (step.event === "tool_retry_scheduled") return "等待重试";
      return statuses[step.status] || "已记录";
    }
    function messageText(group) {
      if (group.preview?.state === "available" || (!group.preview?.state && typeof group.preview?.text === "string")) return group.preview.text;
      if (!group.message) return "工作站活动";
      const imported = ordered(group).find((step) => step.event === "message_received" && typeof step.content === "string" && step.content.trim());
      if (imported) return imported.content;
      return messageStates[group.preview?.state] || (group.loading ? "正在核对收到的消息…" : "原消息暂不可用，以下仍可查看已保存的处理过程。");
    }
    function readable(parent, value, title = "查看完整内容") {
      if (typeof value !== "string" || !value.trim()) return;
      const details = appElement("details", "", "round-readable");
      details.append(appElement("summary", title));
      const body = appElement("pre", value, "round-readable-body");
      body.setAttribute("tabindex", "0");
      details.append(body); parent.append(details);
    }
    function reviewDetails(step) {
      const failure = step.review_failure || step.reviewFailure;
      if (!failure || typeof failure !== "object") return [];
      const states = { initial_check_failed: "首次复核未完成", final_check_failed: "最终复核未完成", repair_check_failed: "修复后的复核未完成", review_rejected: "复核发现草稿与依据不符", final_check_rejected: "最终复核发现草稿与依据不符", repair_no_supported_reply: "修复后仍没有有依据的回复", evidence_changed: "复核前依据已变化", preflight_proof_invalid: "回复证明校验失败", preflight_context_invalid: "回复上下文校验失败", preflight_binding_invalid: "来源绑定校验失败", allowed_binding_invalid: "发送前绑定校验失败" };
      const parts = [];
      if (failure.review_state) parts.push("复核结果：" + (states[failure.review_state] || failure.review_state));
      if (failure.code) parts.push("复核代码：" + failure.code);
      if (failure.stage) parts.push("发生阶段：" + failure.stage);
      if (failure.detail) parts.push("说明：" + failure.detail);
      const request = failure.request && typeof failure.request === "object" ? failure.request : {};
      const attempts = request.attempts ?? request.Attempts ?? step.model_attempts;
      const max = request.max_attempts ?? request.MaxAttempts ?? step.model_max_attempts;
      const http = request.http_status ?? request.HTTPStatus ?? step.model_http_status;
      const format = request.format_attempt ?? request.FormatAttempt ?? step.model_format_attempt;
      if (attempts) parts.push("请求：" + attempts + (max ? "/" + max : "") + " 次");
      if (http) parts.push("HTTP " + http);
      if (format) parts.push("格式校验轮次 " + format + " 次");
      return parts;
    }
    function sentEntries(group) {
      return ordered(group).filter((step) => step.category === "sent" && typeof step.content === "string" && step.content.trim());
    }
    function sentLabel(step) {
      const accepted = ["accepted", "observed", "sent"].includes(step.status);
      return accepted ? "微信已接受" : statuses[step.status] || "发送结果待确认";
    }
    function roundSummary(group) {
      const steps = ordered(group), first = steps[0], last = steps[steps.length - 1];
      const started = first?.at ? Date.parse(first.at) : NaN, ended = last?.at ? Date.parse(last.at) : NaN;
      const duration = Number.isFinite(started) && Number.isFinite(ended) ? Math.max(0, ended - started) : 0;
      const tools = steps.filter((step) => step.tool).length;
      return [steps.length + " 步", tools ? tools + " 次工具调用" : "", duration >= 1000 ? (duration / 1000).toFixed(duration < 10000 ? 1 : 0) + " 秒" : ""].filter(Boolean).join(" · ");
    }
    function renderSent(group) {
      const output = appElement("section", "", "round-output");
      const entries = sentEntries(group);
      if (!entries.length) return output;
      output.append(appElement("h5", "发送结果", "round-output-title"));
      for (const entry of entries) {
        const item = appElement("article", "", "round-output-item");
        item.append(appElement("span", sentLabel(entry), "round-output-status"));
        readable(item, entry.content, "查看完整发送内容");
        if (entry.reason) item.append(appElement("p", reasons[entry.reason] || entry.reason, "round-step-meta"));
        output.append(item);
      }
      return output;
    }
    function applyPreview(group, messages) {
      // A response is a fresh authorization/source check. Never retain text
      // when this exact message is absent or no longer visible in that check.
      group.preview = (Array.isArray(messages) ? messages : []).find((item) => item.thread === group.thread && item.message === group.message) || null;
    }
    function historyNote(group) {
      if (!group.complete || !group.message) return "";
      const received = ordered(group).find((step) => step.event === "message_received");
      return received?.tool_tracking_version === 1 ? "" : "旧回合未保存逐次工具调用，以下为已有处理记录。";
    }
    function processFeedback(group) {
      if (group.loading) return "正在补齐本轮处理过程…";
      if (group.error) return group.error;
      if (!group.complete) return "";
      return group.truncated ? "本机仍保留的本轮过程已载入，较早记录已超出保留范围。" : "本轮处理记录已完整载入。";
    }
    function timeline(group) {
      const list = appElement("ol", "", "round-timeline"); list.setAttribute("aria-label", "本轮处理步骤");
      const calls = new Map();
      for (const step of ordered(group)) {
        const row = appElement("li", "", step.tool ? "round-tool-step" : "round-process-step");
        row.dataset.sequence = String(step.sequence); row.dataset.event = step.event || "";
        const at = appElement("time", time(step)); if (step.at) at.dateTime = step.at;
        const content = appElement("div", "", "round-step-content");
        const heading = appElement("div", "", "round-step-heading");
        heading.append(appElement("strong", describe(step), "round-step-title"), appElement("span", status(step), "round-step-status"));
        content.append(heading);
        if (step.tool) {
          const tool = appElement("p", "", "round-tool-name");
          if (toolNames[step.tool]) tool.append(appElement("span", toolNames[step.tool]));
          tool.append(appElement("code", step.tool)); content.append(tool);
          const facts = [];
          if (step.call_id) {
            if (!calls.has(step.call_id)) calls.set(step.call_id, calls.size + 1);
            row.dataset.callId = step.call_id;
            facts.push("第 " + calls.get(step.call_id) + " 次调用");
          }
          if (Number.isInteger(step.tool_attempt) && step.tool_attempt > 0) facts.push("第 " + step.tool_attempt + " 次尝试");
          if (Number.isFinite(step.duration_ms) && step.duration_ms >= 0 && (step.duration_ms > 0 || step.event === "tool_completed" || step.event === "tool_failed")) facts.push("用时 " + (step.duration_ms < 1000 ? step.duration_ms + " 毫秒" : (step.duration_ms / 1000).toLocaleString("zh-CN", { maximumFractionDigits: 2 }) + " 秒"));
          if (step.tool_stage) facts.push("阶段：" + (toolStages[step.tool_stage] || "工具处理"));
          if (step.tool_retries > 0) facts.push("已重试 " + step.tool_retries + " 次");
          if (step.tool_requests > 0) facts.push("服务请求 " + step.tool_requests + " 次");
          if (step.tool_code) facts.push("结果：" + (toolResults[step.tool_code] || "工具返回异常，详情保留于本机日志"));
          if (facts.length) content.append(appElement("p", facts.join(" · "), "round-step-meta"));
          if (!step.call_id && !step.tool_stage && !step.tool_code && !step.duration_ms) content.append(appElement("p", "旧记录未保存调用标识和耗时。", "round-step-meta"));
        }
        if (step.reason && !step.tool) content.append(appElement("p", reasons[step.reason] || step.reason, "round-step-meta"));
        for (const detail of reviewDetails(step)) content.append(appElement("p", detail, "round-step-meta review-detail"));
        if (step.effect) content.append(appElement("p", "产生影响：" + step.effect, "round-step-meta"));
        if (step.query) content.append(appElement("p", step.query, "round-step-query"));
        if (step.sender) content.append(appElement("p", "发送者：" + step.sender, "round-step-meta"));
        if (step.message_time) content.append(appElement("p", "原消息时间：" + time({ at: step.message_time }), "round-step-meta"));
        if (step.retry_at) content.append(appElement("p", (step.event === "conversation_wake_scheduled" ? "下次评估：" : "下次核对：") + time({ at: step.retry_at }), "round-step-meta"));
        if (step.decision_note) content.append(appElement("p", step.decision_note, "round-step-meta"));
        if (step.event === "plugin_output_ready" && step.media_count) content.append(appElement("p", "已准备 " + step.media_count + " 个附件，尚未发送微信。", "round-step-meta"));
        if (step.target_url) {
          try {
            const target = new URL(step.target_url);
            if (["http:", "https:"].includes(target.protocol)) {
              const link = appElement("a", target.hostname + target.pathname, "round-url");
              link.href = target.href; link.target = "_blank"; link.rel = "noreferrer noopener"; content.append(link);
            }
          } catch (_) { /* 原始地址无效时保留其他过程信息。 */ }
        }
        if (step.content && step.content !== step.tool && step.content !== describe(step)) readable(content, step.content, step.tool ? "查看工具输出" : "查看完整执行内容");
        row.dataset.state = step.category === "error" || ["tool_failed", "tool_blocked"].includes(step.event) ? "error" : step.event === "tool_completed" ? "completed" : "progress";
        row.append(at, content); list.append(row);
      }
      return list;
    }
    function renderDialog(group) {
      if (view.roundDialog?.roundGroup !== group || !view.roundDialog.open) return;
      const dialog = view.roundDialog;
      dialog.querySelector(".round-message-preview").textContent = messageText(group);
      dialog.querySelector(".round-history-note").textContent = historyNote(group);
      dialog.querySelector(".round-dialog-output").replaceChildren(renderSent(group));
      dialog.querySelector(".round-dialog-process").replaceChildren(timeline(group));
      dialog.querySelector(".round-card-feedback").textContent = processFeedback(group);
    }
    function render(group) {
      const steps = ordered(group), first = steps[0], latest = steps[steps.length - 1];
      group.card.dataset.complete = String(group.complete); group.card.setAttribute("aria-busy", String(group.loading));
      group.time.textContent = time(first); if (first?.at) group.time.dateTime = first.at;
      group.status.textContent = [describe(latest || {}), roundSummary(group)].filter(Boolean).join(" · ");
      group.messageNode.textContent = messageText(group);
      group.history.textContent = historyNote(group);
      group.output.replaceChildren(renderSent(group));
      group.process.replaceChildren(timeline(group));
      group.feedback.textContent = processFeedback(group);
      group.retry.hidden = !group.error; group.retry.disabled = group.loading;
      renderDialog(group);
    }
    function openRound(group) {
      view.roundDialog?.close();
      const dialog = appElement("dialog", "", "app-dialog round-process-dialog wechat-legacy-skin");
      view.roundDialog = dialog; dialog.roundGroup = group;
      dialog.setAttribute("aria-label", "回合处理过程");
      const header = appElement("header", "", "app-dialog-header");
      header.append(appElement("h2", "回合处理过程"), memoryButton("关闭", "button compact quiet", () => dialog.close()));
      const body = appElement("div", "", "app-dialog-body");
      const note = appElement("p", "", "round-card-feedback"); note.setAttribute("role", "status");
      body.append(appElement("p", "", "round-message-preview"), appElement("p", "", "round-history-note"), appElement("div", "", "round-dialog-output"), note, appElement("div", "", "round-dialog-process"));
      dialog.append(header, body); document.body.append(dialog);
      const cancel = () => { if (dialog.open) dialog.close(); };
      view.controller.signal.addEventListener("abort", cancel, { once: true });
      dialog.addEventListener("close", () => {
        view.controller.signal.removeEventListener("abort", cancel);
        if (view.roundDialog === dialog) view.roundDialog = null;
        dialog.remove(); if (group.open.isConnected) group.open.focus({ preventScroll: true });
      }, { once: true });
      dialog.showModal(); renderDialog(group);
    }
    function addStep(step) {
      const key = JSON.stringify([step.thread || "", step.message || ""]);
      let group = groups.get(key);
      if (!group) {
        const card = appElement("article", "", "round-message-card");
        const header = appElement("header", "", "round-card-header");
        const at = appElement("time", "", "round-card-time"), state = appElement("span", "", "round-card-status");
        header.append(appElement("h4", step.message ? "收到的消息" : "工作站活动"), at, state);
        const message = appElement("p", "", "round-card-preview");
        const history = appElement("p", "", "round-history-note");
        const output = appElement("div", "", "round-card-output");
        const process = appElement("div", "", "round-card-process");
        const progress = appElement("p", "", "round-card-feedback"); progress.setAttribute("role", "status");
        const actions = appElement("div", "", "round-card-actions");
        group = { key, thread: step.thread || "", message: step.message || "", card, time: at, status: state, messageNode: message, history, output, process, feedback: progress, steps: new Map(), preview: null, complete: false, loading: false, error: "" };
        group.open = memoryButton("单独查看", "button compact secondary", () => openRound(group));
        group.retry = memoryButton("重试读取本轮过程", "button compact secondary", () => void completeRound(group, serial)); group.retry.hidden = true;
        actions.append(group.retry, group.open);
        card.tabIndex = 0;
        card.setAttribute("aria-label", "查看此执行回合的完整过程");
        card.addEventListener("click", (event) => {
          if (event.target.closest("button, a, details, input, select, textarea")) return;
          openRound(group);
        });
        card.addEventListener("keydown", (event) => {
          if (event.key !== "Enter" && event.key !== " ") return;
          if (event.target !== card) return;
          event.preventDefault(); openRound(group);
        });
        card.append(header, appElement("h5", "收到的消息", "round-message-heading"), message, appElement("h5", "发送结果", "round-process-heading"), output, appElement("h5", "处理过程", "round-process-heading"), history, process, progress, actions);
        groups.set(key, group); records.append(card);
      }
      group.steps.set(step.sequence, step);
      return group;
    }
    async function completeRound(group, generation) {
      if (!current(group, generation) || group.loading || group.complete) return;
      group.loading = true; group.error = ""; render(group);
      let before = "";
      const visited = new Set();
      try {
        do {
          const query = new URLSearchParams({ date: date.value, thread: group.thread, message: group.message, limit: "100", include_messages: "true" });
          if (before) query.set("before", before);
          const result = await request("/api/apps/wechat/connections/" + encodeURIComponent(connection) + "/execution-rounds?" + query, { signal: view.controller.signal });
          if (!current(group, generation)) return;
          if (!Array.isArray(result.steps)) throw new Error("本轮处理记录格式无效，请重试。");
          applyPreview(group, result.messages);
          group.truncated = result.truncated === true;
          for (const step of result.steps) {
            // Never put another conversation's result into the selected card.
            if ((step.thread || "") === group.thread && (step.message || "") === group.message) group.steps.set(step.sequence, step);
          }
          render(group);
          const cursor = result.next_before || "";
          if (cursor && (cursor === before || visited.has(cursor))) throw new Error("本轮过程读取未能继续，请重试。");
          if (cursor) visited.add(cursor);
          before = cursor;
        } while (before);
        group.complete = true;
      } catch (error) {
        if (current(group, generation) && !appSessionExpired([{ status: "rejected", reason: error }])) {
          group.preview = null;
          group.error = "部分处理记录尚未读完，请重试读取本轮过程。";
        }
      } finally {
        if (current(group, generation)) { group.loading = false; render(group); }
      }
    }
    async function completeVisible(generation) {
      const pending = [...groups.values()].filter((group) => !group.complete && !group.loading);
      let index = 0;
      await Promise.all(Array.from({ length: Math.min(3, pending.length) }, async () => {
        while (index < pending.length && active() && generation === serial) await completeRound(pending[index++], generation);
      }));
    }
    const more = memoryButton("较早记录", "button compact secondary", () => void load(true)); more.hidden = true;
    async function load(append = false) {
      const generation = ++serial, query = new URLSearchParams({ date: date.value, limit: "100", include_messages: "true" });
      // A new list generation invalidates in-flight per-round reads. Clear
      // their busy state so every unfinished card can join the new queue.
      for (const group of groups.values()) if (group.loading) {
        group.loading = false; group.complete = false; group.preview = null; render(group);
      }
      if (append) query.set("before", next);
      else { view.roundDialog?.close(); groups.clear(); records.replaceChildren(); next = ""; }
      more.hidden = true; feedback.textContent = "正在读取处理过程…";
      try {
        const result = await request("/api/apps/wechat/connections/" + encodeURIComponent(connection) + "/execution-rounds?" + query, { signal: view.controller.signal });
        if (!active() || serial !== generation) return;
        if (!Array.isArray(result.steps)) throw new Error("暂时无法读取处理过程，请稍后刷新。");
        if (!date.value) date.value = result.date;
        view.roundDates.set(connection, date.value);
        const changed = new Set();
        for (const step of result.steps) changed.add(addStep(step));
        for (const group of changed) {
          applyPreview(group, result.messages);
          // If the first page already covers the day, every card is complete
          // and another per-message native read would add no process records.
          group.complete = !append && !result.next_before;
          group.loading = false; group.truncated = result.truncated === true; render(group);
        }
        next = result.next_before || ""; more.hidden = !next;
        feedback.textContent = !groups.size ? "这一天还没有处理记录。" : result.truncated ? "较早记录已超出本机保留范围，以下逐条显示仍保留的过程。" : "";
        void completeVisible(generation);
      } catch (error) {
        if (active() && serial === generation && !appSessionExpired([{ status: "rejected", reason: error }])) {
          feedback.textContent = error.message; more.hidden = !next;
          for (const group of groups.values()) if (!group.complete && !group.loading) {
            group.preview = null;
            group.error = "部分处理记录尚未读完，请重试读取本轮过程。";
            render(group);
          }
        }
      }
    }
    date.addEventListener("change", () => { view.roundDates.set(connection, date.value); void load(); });
    panel.append(controls, feedback, records, more); void load(); return panel;
  }
  function appConfigurationTasks(view, connection) {
    const kinds = { message: "消息处理", reply: "回复计划", file: "文件任务", delivery: "文字投递", media_reply: "媒体后续回复", image: "图片任务", video: "视频任务", voice: "语音任务", continuation: "定时续办" };
    const states = { generating: "处理中", waiting: "等待中", queued: "排队中", accepted: "已接受", stopped: "已停止", needs_review: "待核对", submitting: "正在提交", sending: "正在投递", received: "已接收", done: "已完成" };
    const panel = appElement("section", "", "configuration-rounds");
    const feedback = appElement("p", "", "apps-feedback");
    feedback.setAttribute("role", "status");
    const rows = appElement("div", "", "configuration-round-records");
    let next = "", serial = 0;
    const active = () => appConfiguration === view && view.section === "tasks" && view.connection === connection && panel.isConnected;
    const more = memoryButton("查看更多", "button compact secondary", () => void load(true));
    more.hidden = true;
    async function load(append = false) {
      const generation = ++serial;
      const query = new URLSearchParams();
      if (append) query.set("after", next);
      else { rows.replaceChildren(); next = ""; }
      more.hidden = true;
      feedback.textContent = "正在读取任务…";
      try {
        const result = await request("/api/apps/wechat/connections/" + encodeURIComponent(connection) + "/tasks?" + query, { signal: view.controller.signal });
        if (!active() || generation !== serial) return;
        if (!Array.isArray(result.items)) throw new Error("任务记录格式无效。");
        for (const item of result.items) {
          const row = appElement("details", "", "identity-details");
          row.append(appElement("summary", (kinds[item.kind] || "任务") + " · " + (states[item.state] || "状态待确认")));
          const at = new Date(item.at);
          if (at.getFullYear() > 1970) row.append(appElement("p", at.toLocaleString("zh-CN", { month: "long", day: "numeric", hour: "2-digit", minute: "2-digit" }), "app-scope-note"));
          const detail = appElement("div", "", "work-records");
          row.append(detail);
          let loaded = false;
          const current = () => active() && generation === serial && row.isConnected;
          row.addEventListener("toggle", async () => {
            if (!row.open || loaded || !current()) return;
            loaded = true; detail.textContent = "正在核对关联资料…";
            const base = "/api/apps/wechat/connections/" + encodeURIComponent(connection) + "/tasks/" + encodeURIComponent(item.id);
            try {
              const info = await request(base, { signal: view.controller.signal });
              if (!current()) return;
              detail.replaceChildren();
              for (const source of info.documents || []) {
                const result = appElement("p", "关联文件", "app-scope-note");
                const save = appElement("a", "保存原件", "button compact primary task-original-save");
                save.hidden = true;
                const acquire = memoryButton("查看文件", "button compact secondary", async () => {
                  if (!current()) return;
                  acquire.disabled = true;
                  save.hidden = true;
                  result.textContent = "正在准备文件…";
                  try {
                    const file = await request(base + "/attachment", { method: "POST", body: JSON.stringify({ message_id: source.message_id }), signal: view.controller.signal });
                    if (current()) {
                      result.textContent = file.filename || "文件已准备好";
                      acquire.textContent = "刷新文件";
                      if (/^wa-[a-f0-9]{64}$/.test(file.asset_id || "")) {
                        save.href = base + "/attachments/" + encodeURIComponent(file.asset_id) + "/content";
                        save.download = file.filename || "attachment";
                        save.hidden = false;
                      }
                    }
                  } catch (error) {
                    if (current() && !appSessionExpired([{ status: "rejected", reason: error }])) result.textContent = error.message;
                  } finally {
                    if (current()) acquire.disabled = false;
                  }
                });
                const actions = appElement("div", "", "action-row");
                actions.append(acquire, save);
                detail.append(result, actions);
              }
              for (const output of info.outputs || []) {
                const result = appElement("section", "", "memory-detail-section");
                result.append(appElement("strong", "生成结果"), appElement("p", output.filename || "已登记成品"));
                result.append(appElement("p", "结果已按当前任务来源绑定，可在工作站成品工具中继续处理。", "app-scope-note"));
                detail.append(result);
              }
              if (!detail.childElementCount) detail.append(appElement("p", "当前任务没有可读取的关联文件。", "app-scope-note"));
            } catch (error) {
              if (!current()) return;
              loaded = false;
              if (!appSessionExpired([{ status: "rejected", reason: error }])) detail.textContent = error.message;
            }
          });
          rows.append(row);
        }
        next = result.next_after || "";
        more.hidden = !next;
        feedback.textContent = rows.childElementCount ? "" : "还没有任务。";
      } catch (error) {
        if (!active() || generation !== serial) return;
        if (appSessionExpired([{ status: "rejected", reason: error }])) return;
        feedback.textContent = error.message;
        more.hidden = !next;
      }
    }
    panel.append(feedback, rows, more);
    void load();
    return panel;
  }
  function appMemoryArchiveImport(view, connection) {
    const panel = appElement("section", "", "configuration-rounds configuration-memory-import");
    const form = appElement("form", "", "configuration-surf-form");
    const database = document.createElement("input");
    const draft = apps.wechatArchiveDrafts.get(connection) || { database: "", account: "" };
    apps.wechatArchiveDrafts.set(connection, draft);
    database.value = draft.database; database.required = true; database.autocomplete = "off";
    const sourceLabel = appElement("label", "旧记忆库完整路径"); sourceLabel.append(database); form.append(sourceLabel);
    const submit = appElement("button", "查找旧会话", "button compact primary"); submit.type = "submit";
    const confirm = appElement("label", "", "configuration-owner-confirm");
    const same = document.createElement("input"); same.type = "checkbox";
    confirm.append(same, document.createTextNode("我确认旧资料与当前已登录连接属于同一个微信账号"));
    const feedback = appElement("p", "", "apps-feedback"); feedback.setAttribute("role", "status");
    const rows = appElement("div", "", "configuration-memory-records");
    const sourceDetails = appElement("details", "", "identity-details");
    sourceDetails.append(appElement("summary", "接续方式与来源核对"), appElement("p", "账号会自动识别。接续保留当前登录和发送队列，旧内容仍按会话授权读取。请先暂停连接。", "app-scope-note"));
    confirm.hidden = true; form.append(submit);
    panel.append(appElement("h4", "从旧记忆库接续"),
      appElement("p", "找到旧资料，选择会话，再确认接续。", "app-scope-note"), form, feedback, rows, confirm, sourceDetails);
    let generation = 0, busy = false;
    const active = () => appConfiguration === view && view.section === "conversations" && view.connection === connection && panel.isConnected;
    function disabled(value) {
      busy = value;
      panel.setAttribute("aria-busy", String(value));
      for (const input of panel.querySelectorAll("input, button")) input.disabled = value;
    }
    function reset() {
      draft.database = database.value; draft.account = "";
      generation++; same.checked = false; confirm.hidden = true; rows.replaceChildren(); feedback.textContent = "";
      sourceDetails.querySelector(".configuration-archive-proof")?.remove();
    }
    database.addEventListener("input", reset);
    panel.addEventListener("keydown", () => { panel.dataset.motion = "off"; });
    panel.addEventListener("pointerdown", () => { panel.dataset.motion = "on"; });
    async function call(thread = "", digest = "") {
      if (!active() || busy) return;
      const serial = ++generation;
      disabled(true); feedback.textContent = digest ? "正在接续此会话…" : "正在只读核对来源…";
      try {
        const result = await request("/api/apps/wechat/connections/" + encodeURIComponent(connection) + "/memory-archive", {
          method: "POST", body: JSON.stringify({ source_database: database.value.trim(), source_account: draft.account, thread_id: thread, digest, same_account: same.checked }), signal: view.controller.signal,
        });
        if (!active() || serial !== generation) return;
        if (!Array.isArray(result.conversations) || typeof result.source_sha256 !== "string") throw new Error("旧记忆预览格式无效。");
        rows.replaceChildren(); confirm.hidden = true;
        if (result.status === "choose_account") {
          if (!Array.isArray(result.source_accounts) || result.source_accounts.length < 2) throw new Error("旧资料账号列表无效。");
          same.checked = false;
          for (const [index, id] of result.source_accounts.entries()) {
            const option = memoryButton("旧资料账号 " + (index + 1), "configuration-archive-account", () => { draft.account = id; void call(); });
            option.append(appElement("small", id)); rows.append(option);
          }
          feedback.textContent = "发现多个旧账号，请选择本次要接续的来源。";
          return;
        }
        if (typeof result.source_account !== "string" || !result.source_account) throw new Error("旧资料账号未能核对。");
        draft.account = result.source_account;
        const proof = sourceDetails.querySelector(".configuration-archive-proof") || appElement("p", "", "app-scope-note configuration-archive-proof");
        proof.textContent = "来源账号 " + result.source_account + " · 摘要 " + result.source_sha256.slice(0, 12); sourceDetails.append(proof);
        for (const row of result.conversations) {
          const card = appElement("article", "", "memory-detail-section configuration-archive-card");
          card.append(appElement("strong", row.thread_id), appElement("p", "原话 " + row.event_count + " 条 · 记忆 " + row.memory_count + " 条"));
          if (!row.history_granted) card.append(appElement("p", "请先在此页的会话设置中授予历史读取，再重新预览。", "app-scope-note"));
          else if (result.applied) card.append(appElement("p", "已接续，可在已接续档案中按需读取。", "app-scope-note"));
          else if (row.event_count) {
            const applying = Boolean(result.digest && thread === row.thread_id);
            if (applying) { confirm.hidden = false; card.append(confirm); }
            card.append(memoryButton(applying ? "确认接续此会话" : "核对此会话", "button compact secondary", () => {
              if (applying && !same.checked) { feedback.textContent = "请先确认新旧连接属于同一微信账号。"; same.focus(); return; }
              void call(row.thread_id, applying ? result.digest : "");
            }));
          }
          rows.append(card);
        }
        feedback.textContent = result.applied ? "会话档案已接续。" : thread ? "核对完成，请确认后接续。" : "已找到 " + result.conversations.length + " 个旧会话。";
      } catch (error) {
        if (active() && serial === generation && !appSessionExpired([{ status: "rejected", reason: error }])) { rows.replaceChildren(); confirm.hidden = true; feedback.textContent = error.message; }
      } finally { disabled(false); }
    }
    form.addEventListener("submit", (event) => { event.preventDefault(); void call(); });
    return panel;
  }

  function appUnverifiedMemoryPanel(view, connection) {
    const panel = appElement("section", "", "configuration-rounds configuration-unverified-memory");
    const heading = appElement("div", "", "configuration-round-heading");
    heading.append(appElement("h4", "未验证旧档案"), appElement("p", "旧版微信记忆已接入当前唯一大肥鱼账号和微信连接；这些内容可供 Agent 回复参考，但来源版本未完成核验，请把它当作旧档案使用。", "app-scope-note"));
    const feedback = appElement("p", "正在读取旧档案目录…", "apps-feedback");
    const rows = appElement("div", "", "configuration-memory-records");
    const detail = appElement("div", "", "configuration-memory-records");
    const query = document.createElement("input"); query.placeholder = "在选中的旧会话中搜索"; query.setAttribute("aria-label", "搜索未验证旧档案");
    const search = memoryButton("搜索旧档案", "button compact secondary", () => void loadDetail());
    const kind = document.createElement("select"); kind.append(new Option("记忆", "memories"), new Option("原话", "events"));
    const form = appElement("form", "", "configuration-round-filters");
    form.append(appElement("label", "会话", "field-label"));
    const thread = document.createElement("select"); thread.setAttribute("aria-label", "旧档案会话");
    const kindLabel = appElement("label", "类别", "field-label"); kindLabel.append(kind); form.append(thread, kindLabel, query, search);
    panel.append(heading, feedback, form, rows, detail);
    const active = () => appConfiguration === view && view.section === "conversations" && view.connection === connection && panel.isConnected;
    async function loadDetail() {
      if (!thread.value) return;
      detail.replaceChildren(); feedback.textContent = "正在读取未验证旧档案…";
      try {
        const value = await request("/api/apps/wechat/connections/" + encodeURIComponent(connection) + "/unverified-memory/" + encodeURIComponent(thread.value) + "?kind=" + encodeURIComponent(kind.value) + "&q=" + encodeURIComponent(query.value.trim()) + "&limit=30");
        if (!active()) return;
        for (const item of value.items || []) {
          const card = appElement("article", "", "memory-detail-section configuration-archive-card");
          card.append(appElement("strong", item.kind || item.role || "旧档案记录"), appElement("p", item.text || item.summary || "（无可显示正文）"), appElement("small", "未验证旧档案 · 可作为回复参考 · 不代表当前已核实事实"));
          detail.append(card);
        }
        feedback.textContent = value.items?.length ? "已读取 " + value.items.length + " 条未验证旧档案。" : "当前搜索没有匹配的旧档案。";
      } catch (error) { if (active()) feedback.textContent = error.message; }
    }
    async function load() {
      try {
        const value = await request("/api/apps/wechat/connections/" + encodeURIComponent(connection) + "/unverified-memory");
        if (!active()) return;
        rows.replaceChildren(); thread.replaceChildren(...(value.items || []).map((item) => new Option(item.thread_id + " · 原话 " + item.event_count + " · 记忆 " + item.memory_count, item.thread_id)));
        if (thread.options.length) { thread.value = thread.options[0].value; await loadDetail(); }
        else feedback.textContent = "当前连接没有可读取的未验证旧档案。";
      } catch (error) { if (active()) feedback.textContent = error.message; }
    }
    form.addEventListener("submit", (event) => { event.preventDefault(); void loadDetail(); });
    void load();
    return panel;
  }

  function appImportedConversation(view, connection, allowed) {
    const panel = appElement("section", "", "configuration-rounds");
    const form = appElement("form", "", "configuration-round-filters");
    const thread = document.createElement("select"), kind = document.createElement("select");
    for (const id of allowed) thread.add(new Option(id, id));
    kind.add(new Option("提炼记忆", "memories")); kind.add(new Option("原话", "events"));
    const submit = appElement("button", "读取旧档案", "button compact secondary"); submit.type = "submit";
    for (const [label, field] of [["已授权会话", thread], ["记录类别", kind]]) {
      const item = appElement("label", label);
      item.append(field); form.append(item);
    }
    form.append(submit);
    const feedback = appElement("p", "", "apps-feedback"); feedback.setAttribute("role", "status");
    const records = appElement("div", "", "configuration-round-records");
    const more = memoryButton("继续读取旧档案", "button compact secondary", () => void load(true)); more.hidden = true;
    let cursor = "", generation = 0;
    function clear() {
      generation++; cursor = ""; more.hidden = true;
      submit.disabled = false;
      records.replaceChildren(); feedback.textContent = "";
    }
    async function load(append = false) {
      if (!append) clear();
      const serial = ++generation;
      const path = [connection, thread.value].map(encodeURIComponent);
      const query = new URLSearchParams({ kind: kind.value, cursor });
      submit.disabled = true; more.hidden = true;
      try {
        const result = await request("/api/apps/wechat/connections/" + path[0] + "/conversations/" + path[1] + "/imported-memory?" + query, { signal: view.controller.signal });
        if (appConfiguration !== view || serial !== generation || !panel.isConnected) return;
        if (!Array.isArray(result.items)) throw new Error("旧档案页面格式无效");
        for (const item of result.items) {
          const card = appElement("article", "", "memory-detail-section");
          const title = item.occurred_at ? new Date(item.occurred_at).toLocaleString("zh-CN") :
            (item.kind || "旧记忆") + " · 版本 " + item.version;
          card.append(appElement("strong", title), appElement("p", item.text || ""));
          const sources = Array.isArray(item.sources) ? item.sources.map((ref) => ref.message_id).filter(Boolean) : [item.message_id].filter(Boolean);
          if (sources.length) card.append(appElement("small", "来源消息 " + sources.join("、")));
          records.append(card);
        }
        cursor = result.next_cursor || ""; more.hidden = !cursor;
        feedback.textContent = records.childElementCount ? "" : "当前范围内暂无可读取记录。";
      } catch (error) {
        if (appConfiguration !== view || serial !== generation || !panel.isConnected) return;
        if (appSessionExpired([{ status: "rejected", reason: error }])) return;
        clear(); feedback.textContent = error.message;
      } finally {
        if (serial === generation) submit.disabled = false;
      }
    }
    thread.addEventListener("change", clear); kind.addEventListener("change", clear);
    form.addEventListener("submit", (event) => { event.preventDefault(); void load(); });
    panel.append(appElement("h4", "已接续的旧会话档案"), form,
      appElement("p", "旧档案按账号和会话核对，原话及旧提炼记忆按页读取。", "app-scope-note"), feedback, records, more);
    return panel;
  }

  function appLegacyConversationDirectory(view, connection) {
    const panel = appElement("section", "", "configuration-rounds");
    const list = appElement("div", "", "configuration-round-records");
    const feedback = appElement("p", "正在读取已授权会话…", "app-scope-note");
    feedback.setAttribute("role", "status");
    const active = () => appConfiguration === view && view.section === "conversations" && view.connection === connection && panel.isConnected;
    const path = "/api/apps/wechat/connections/" + encodeURIComponent(connection) + "/memory-grants";
    panel.append(appElement("h4", "会话目录"), appElement("p", "只显示当前微信连接已允许读取的会话。选择后再读取摘要或原话。", "app-scope-note"), feedback, list);
    request(path, { signal: view.controller.signal }).then((result) => {
      if (!active()) return;
      const available = Array.isArray(result.available_history_threads) ? result.available_history_threads : [];
      const granted = new Set(Object.keys(result.station_reads || {}));
      if (!available.length && !granted.size) { feedback.textContent = "还没有授权可读取的会话，请先在账号与授权中选择。"; return; }
      feedback.textContent = "已授权 " + granted.size + " 个会话；读取内容仍按需进行。";
      [...new Set([...available, ...granted])].forEach((thread, index) => {
        const card = appElement("article", "", "memory-detail-section");
        card.append(appElement("strong", thread.endsWith("@chatroom") ? "群聊会话 " + (index + 1) : "私聊会话 " + (index + 1)));
        card.append(appElement("p", granted.has(thread) ? "已允许读取历史" : "当前连接可用，但尚未授予历史读取", "app-scope-note"));
        if (granted.has(thread)) card.append(memoryButton("读取会话档案", "button compact secondary", () => {
          view.archivePanel?.node?.remove();
          view.archivePanel = { key: connection + ":" + thread, node: appImportedConversation(view, connection, [thread]) };
          panel.append(view.archivePanel.node);
        }));
        list.append(card);
      });
    }).catch((error) => { if (active()) feedback.textContent = error.message; });
    return panel;
  }

  const douyinReadLabels = {
    page_text: "网页文字", comments: "评论区", visual: "视频画面", audio: "视频音轨", playback: "播放证据",
    account_works: "本人作品列表", own_video: "本人作品信息", images: "图文图片",
  };
  const douyinReadAmounts = {
    page_text: ["字", 0], comments: ["条", 0], visual: ["帧", 12], audio: ["秒", 240],
    playback: ["秒", 20], account_works: ["条", 0], own_video: ["字", 0], images: ["张", 6],
  };
  function douyinPublishedWorksPanel(view) {
    const panel = appElement("section", "", "douyin-published-works");
    const feedback = appElement("p", "", "apps-feedback");
    feedback.setAttribute("role", "status");
    feedback.textContent = view.douyinWorksNotice || "";
    view.douyinWorksNotice = "";
    const controls = appElement("div", "", "publication-actions douyin-works-controls");
    const loginRecovery = appElement("div", "", "publication-actions douyin-works-controls");
    const loginButton = memoryButton("打开专属创作者登录窗口", "button compact secondary", () => {
      openDouyinWorkbenchSection(view, "account");
      void updateDouyinWebLogin(apps, "begin_creator_works");
    });
    loginRecovery.append(appElement("p", "重新登录会重置当前网页授权；确认能看到本人作品后再保存。", "app-scope-note"), loginButton);
    const list = appElement("div", "", "douyin-works-grid");
    const entries = new Map();
    const expandedWorks = new Set();
    let catalog = { works: [], coverage: { state: "partial", has_more: null } };
    let busy = false;
    const beijingTime = (raw) => {
      const date = new Date(raw);
      if (!Number.isFinite(date.getTime())) return "时间待核对";
      const beijing = new Date(date.getTime() + 8 * 60 * 60 * 1000);
      const two = (value) => String(value).padStart(2, "0");
      return beijing.getUTCFullYear() + "-" + two(beijing.getUTCMonth() + 1) + "-" + two(beijing.getUTCDate()) + "-" +
        two(beijing.getUTCHours()) + ":" + two(beijing.getUTCMinutes()) + ":" + two(beijing.getUTCSeconds());
    };
    const active = (controller) => appConfiguration === view && view.section === "browse" && panel.isConnected && !controller.signal.aborted;
    function begin() {
      view.douyinWorksAbort?.abort();
      const controller = new AbortController();
      view.douyinWorksAbort = controller;
      return controller;
    }
    function render() {
      const works = Array.isArray(catalog.works) ? catalog.works : [];
      const coverage = catalog.coverage || {};
      const webValue = apps.douyinWebLogin.value;
      const canSync = webValue?.state === "saved" && webValue?.available === true && !webValue?.paused && !webValue?.detached;
      syncButton.disabled = busy;
      semanticButton.disabled = busy;
      loginRecovery.hidden = view.douyinWorksCreatorAccessRequired !== true &&
        !(webValue?.state === "unconfirmed" && !webValue?.attempt_id);
      syncButton.textContent = busy ? "正在同步…" : "同步全部作品";
      semanticButton.textContent = busy ? "正在处理…" : "获取视频语义";
      syncButton.title = !canSync ? "点击核对网页登录状态并查看不能同步的原因" :
        webValue?.works_enabled === true ? "重新核对创作者中心的全部作品" : "点击后同时允许读取本人作品并同步目录";
      resumeButton.disabled = busy || !canSync || coverage.has_more !== true;
      resumeButton.hidden = coverage.has_more !== true;
      list.replaceChildren();
      for (const work of works) {
        const card = appElement("article", "", "douyin-work-card");
        const cover = appElement("div", "", "douyin-work-cover");
        const localCover = typeof work.cover_url === "string" &&
          /^\/api\/local\/apps\/douyin\/works\/cover\/[1-9][0-9]{0,19}$/.test(work.cover_url) ? work.cover_url : "";
        const coverLabel = appElement("span", localCover ? "封面加载中" : "封面尚未同步", "douyin-work-cover-label");
        if (localCover) {
          const image = document.createElement("img");
          image.src = localCover;
          image.alt = (work.title || "本人作品") + "的封面";
          image.loading = "lazy";
          image.decoding = "async";
          image.addEventListener("load", () => { cover.classList.add("has-image"); coverLabel.hidden = true; });
          image.addEventListener("error", () => { cover.classList.remove("has-image"); coverLabel.textContent = "封面加载失败"; coverLabel.hidden = false; image.remove(); });
          cover.append(image);
        } else {
          cover.setAttribute("role", "img");
          cover.setAttribute("aria-label", "封面尚未同步");
        }
        cover.append(appElement("span", work.media_type === "video" ? "视频作品" : work.media_type === "images" ? "图文作品" : "本人作品", "douyin-work-cover-type"), coverLabel);
        card.append(cover);
        const top = appElement("div", "", "douyin-work-card-top");
        top.append(appElement("strong", work.title || "作品 " + work.id));
        top.append(appElement("span", work.review_status === "reviewing" ? "审核中" :
          work.visibility || "可见范围待核对", "station-label"));
        card.append(top);
        if (work.description && work.description.trim() !== (work.title || "").trim()) {
          const text = appElement("p", work.description, "douyin-work-description");
          const long = Array.from(work.description).length > 140;
          text.classList.toggle("is-collapsed", long && !expandedWorks.has(String(work.id)));
          card.append(text);
          if (long) {
            const expand = memoryButton(expandedWorks.has(String(work.id)) ? "收起文案" : "展开文案", "button compact quiet douyin-work-expand", () => {
              if (expandedWorks.has(String(work.id))) expandedWorks.delete(String(work.id));
              else expandedWorks.add(String(work.id));
              text.classList.toggle("is-collapsed", !expandedWorks.has(String(work.id)));
              expand.textContent = expandedWorks.has(String(work.id)) ? "收起文案" : "展开文案";
            });
            card.append(expand);
          }
        }
        const metadata = appElement("div", "", "douyin-work-metadata");
        if (work.title) metadata.append(appElement("span", "作品编号 " + work.id));
        if (work.published_at) metadata.append(appElement("span", "北京时间 " + beijingTime(work.published_at)));
        if (metadata.childElementCount) card.append(metadata);
        const visual = work.image_summary || work.visual_summary;
        const box = visual ? appElement("div", "", "douyin-work-visual") : null;
        if (box) {
          const semanticLabel = work.image_summary ? "图片语义" : "视频语义";
          const label = appElement("span", semanticLabel, "douyin-work-visual-label");
          label.title = work.image_coverage || work.visual_coverage ||
            (work.image_summary ? "依据公开图文图片分析" : "依据视频画面采样分析");
          box.append(label);
          const visualText = appElement("p", visual, "app-scope-note douyin-work-visual-text");
          const visualKey = String(work.id) + ":visual";
          const longVisual = Array.from(visual).length > 140;
          visualText.classList.toggle("is-collapsed", longVisual && !expandedWorks.has(visualKey));
          box.append(visualText);
          if (longVisual) {
            const expand = memoryButton(expandedWorks.has(visualKey) ? "收起" + semanticLabel : "展开" + semanticLabel, "button compact quiet douyin-work-expand", () => {
              if (expandedWorks.has(visualKey)) expandedWorks.delete(visualKey);
              else expandedWorks.add(visualKey);
              visualText.classList.toggle("is-collapsed", !expandedWorks.has(visualKey));
              expand.textContent = expandedWorks.has(visualKey) ? "收起" + semanticLabel : "展开" + semanticLabel;
            });
            box.append(expand);
          }
          if (!(work.image_complete || work.visual_complete))
            box.append(appElement("span", "部分内容未覆盖", "station-label"));
        }
        if (box) card.append(box);
        const openInteractions = memoryButton("处理评论", "button compact secondary douyin-work-comment-link", () => openDouyinWorkbenchSection(view, "interactions"));
        openInteractions.title = "打开互动任务；批量点赞会处理全部可覆盖作品";
        card.append(openInteractions);
        list.append(card);
      }
      if (!works.length) {
        const empty = appElement("div", "", "douyin-works-empty");
        empty.append(appElement("strong", webValue?.works_enabled === true ? "尚无已同步作品" : "本人作品目录待同步"),
          appElement("p", canSync ? "点击上方「同步全部作品」读取创作者中心。" : "完成网页登录后，可用上方按钮同步已发布作品。"));
        list.append(empty);
      }
    }
    async function reload(controller) {
      const response = await request("/api/local/apps/douyin/works", { signal: controller.signal });
      if (!active(controller)) return;
      catalog = response;
      render();
    }
    async function consumeMedia(controller, entry, field) {
      let refresh = false;
      for (;;) {
        const result = await request("/api/local/apps/observation", { method: "POST", signal: controller.signal,
          body: JSON.stringify({ app_id: "douyin", connection_id: "web-page-text", content_id: entry.content,
            field, refresh, limit: field === "images" ? 6 : 12 }) });
        if (!active(controller) || result.complete) return;
        if (!Array.isArray(result.chunks) || !result.chunks.length) throw new Error("语义获取未前进，已停在当前作品。");
        refresh = false;
      }
    }
    async function sync(refresh, intent = null) {
      if (busy) return;
      const controller = begin();
      view.douyinWorksCreatorAccessRequired = false;
      busy = true; render();
      feedback.textContent = "正在核对网页登录状态…";
      const semantics = intent?.semantics === true;
      let pages = 0, grantsChanged = false, unavailable = 0, imageUnavailable = 0;
      let firstMediaError = "";
      const attempted = new Map();
      let currentPage = refresh ? 0 : Math.max(0, Number(catalog.coverage?.next_page ?? catalog.coverage?.pages) || 0);
      try {
        const web = apps.douyinWebLogin;
        const previous = web.value;
        const before = await request("/api/local/apps/douyin/web-login", { signal: controller.signal });
        if (!active(controller)) return;
        if (!validDouyinWebLogin(before)) throw new Error("网页登录状态返回格式无效，请刷新后重试。");
        if (web.value !== previous && web.value?.revision !== before.revision ||
            intent?.retries > 0 && intent.baseRevision !== null && intent.baseRevision !== before.revision)
          throw new Error("网页登录或作品授权已变化，请再次点击同步。");
        web.value = before;
        web.loaded = true;
        web.error = "";
        if (before.paused || before.detached) throw new Error("抖音应用已关闭，请在「账号与授权」开启后再同步。");
        if (before.state !== "saved") throw new Error(before.reason || "网页登录尚未确认，请在「账号与授权」完成登录后再同步。");
        if (before.available !== true) throw new Error(before.reason || "当前无法打开创作者中心，请在「账号与授权」核对网页登录能力。");
        let current = before;
        const grant = async (action, values, accepted) => {
          const updated = await request("/api/local/apps/douyin/web-login", { method: "POST", signal: controller.signal,
            body: JSON.stringify({ action, revision: current.revision, ...values }) });
          if (!active(controller)) return;
          if (!validDouyinWebLogin(updated) || !accepted(updated)) throw new Error("语义读取授权未能核对，请到「账号与授权」查看状态。");
          if (web.value !== current) throw new Error("网页登录状态已变化，请刷新后重试。");
          web.value = updated;
          web.loaded = true;
          current = updated;
          grantsChanged = true;
        };
        if (current.works_enabled !== true) {
          feedback.textContent = "正在开启本人作品读取授权并同步…";
          await grant("set_works", { allow_works: true }, (value) => value.works_enabled === true);
          if (!active(controller)) return;
        }
        if (semantics) {
          if (!douyinWebVisualEnabled(current)) {
            feedback.textContent = "正在启用视频语义读取…";
            await grant("set_read", { allow_read: true, read_scope: "home_and_videos", allow_visual: true },
              (value) => douyinWebVisualEnabled(value));
            if (!active(controller)) return;
          }
          if (current.visual_ready !== true)
            throw new Error(current.visual_reason || "本机视觉工具尚未就绪，请在项目工具中启用媒体理解。");
          if (!Array.isArray(current.memory_scopes) || !current.memory_scopes.includes("works")) {
            await grant("set_memory", { memory_scope: "works", allow_memory: true },
              (value) => Array.isArray(value.memory_scopes) && value.memory_scopes.includes("works"));
            if (!active(controller)) return;
          }
          if (current.images_enabled !== true && current.images_ready === true) {
            await grant("set_images", { allow_images: true }, (value) => value.images_enabled === true);
            if (!active(controller)) return;
          }
        }
        for (;;) {
          currentPage = refresh && pages === 0 ? 0 :
            Math.max(0, Number(catalog.coverage?.next_page ?? catalog.coverage?.pages) || 0);
          feedback.textContent = "正在核对创作者作品第 " + (currentPage + 1) + " 页…";
          const result = await request("/api/local/apps/observation", { method: "POST", signal: controller.signal,
            body: JSON.stringify({ app_id: "douyin", connection_id: "web-page-text", content_id: "account-works",
              field: "account_works", refresh: refresh && pages === 0, limit: 20 }) });
          if (!active(controller)) return;
          pages++;
          const chunks = Array.isArray(result.chunks) ? result.chunks : [];
          for (const chunk of chunks) {
            if (!chunk.source_id || !chunk.follow_up_content_id) continue;
            entries.set(String(chunk.source_id), { id: String(chunk.source_id), content: chunk.follow_up_content_id,
              fields: Array.isArray(chunk.follow_up_fields) ? chunk.follow_up_fields : [] });
          }
          await reload(controller);
          if (!active(controller)) return;
          if (semantics) {
            const saved = new Map((catalog.works || []).map((work) => [String(work.id), work]));
            for (const chunk of chunks) {
              const entry = entries.get(String(chunk.source_id));
              const work = saved.get(String(chunk.source_id));
              const field = entry?.fields?.includes("images") ? "images" : entry?.fields?.includes("visual") ? "visual" : "";
              if (!field || !entry?.content) {
                if (work?.media_type === "images" ? work.image_complete : work?.visual_complete) continue;
                unavailable++;
                if (work?.media_type === "images" && work.visibility === "公开" && work.review_status === "not_reviewing" &&
                    (current.images_enabled !== true || current.images_ready !== true)) imageUnavailable++;
                continue;
              }
              if (field === "images" ? work?.image_complete : work?.visual_complete) continue;
              feedback.textContent = "正在获取作品 " + entry.id + " 的" + (field === "images" ? "图片" : "视频") + "语义…";
              attempted.set(entry.id, field);
              try { await consumeMedia(controller, entry, field); }
              catch (error) {
                if (controller.signal.aborted) return;
                firstMediaError ||= error.message;
              }
              if (!active(controller)) return;
            }
            await reload(controller);
            if (!active(controller)) return;
          }
          if (catalog.coverage?.state === "unknown") {
            feedback.textContent = "本次结果已保存；平台未报告后续页。"; break;
          }
          if (result.complete) {
            feedback.textContent = semantics ? "语义获取完成。" : "作品同步完成。";
            break;
          }
          // The observation service stores and validates the continuation
          // position. A subsequent read with refresh=false resumes it.
        }
        if (semantics && active(controller)) {
          const saved = new Map((catalog.works || []).map((work) => [String(work.id), work]));
          let videos = 0, images = 0, incomplete = 0;
          for (const [id, field] of attempted) {
            const work = saved.get(id);
            if (field === "images" ? work?.image_complete : work?.visual_complete) {
              if (field === "images") images++; else videos++;
            } else incomplete++;
          }
          feedback.textContent = (videos || images ? "语义已保存：视频 " + videos + " 件、图片 " + images + " 件。" :
            attempted.size ? "本次未能完成语义获取。" : "已有语义保持不变。") +
            (unavailable ? unavailable + " 件未取得可读媒体（仅支持公开且非审核中的作品）。" : "") +
            (imageUnavailable ? "图片分析工具未就绪，图文已跳过。" : "") +
            (incomplete ? incomplete + " 件仍未完成。" : "") +
            (firstMediaError ? "原因：" + firstMediaError : "");
        }
      } catch (error) {
        if (active(controller)) {
          appSessionExpired([{ status: "rejected", reason: error }]);
          view.douyinWorksCreatorAccessRequired = error.body?.code === "douyin_works_creator_access_required";
          feedback.textContent = (semantics ? "语义获取" : "同步") + "在第 " + (currentPage + 1) + " 页暂停：" + error.message;
        }
      } finally {
        if (active(controller)) {
          if (intent && view.douyinWorksPendingSync === intent) view.douyinWorksPendingSync = null;
          busy = false; render();
          if (grantsChanged) {
            view.douyinWorksNotice = feedback.textContent;
            renderApps();
          }
        } else if (intent && view.douyinWorksPendingSync === intent &&
            (appConfiguration !== view || view.section !== "browse")) view.douyinWorksPendingSync = null;
      }
    }
    function startSync(refresh, semantics = false) {
      if (busy) return;
      const revision = apps.douyinWebLogin.value?.revision;
      const intent = { refresh, semantics, retries: 0, baseRevision: Number.isFinite(Number(revision)) ? revision : null };
      view.douyinWorksPendingSync = intent;
      void sync(refresh, intent);
    }
    const syncButton = memoryButton("同步全部作品", "button compact primary", () => startSync(true));
    const resumeButton = memoryButton("继续同步", "button compact secondary", () => startSync(false));
    const semanticButton = memoryButton("获取视频语义", "button compact secondary", () => startSync(true, true));
    const commentsButton = memoryButton("处理作品评论", "button compact secondary", () => openDouyinWorkbenchSection(view, "interactions"));
    controls.append(syncButton, resumeButton, semanticButton, commentsButton);
    panel.append(appElement("h4", "本人作品目录"), controls, feedback, loginRecovery, list);
    render();
    const pending = view.douyinWorksPendingSync;
    if (pending) {
      if (pending.retries >= 1) {
        view.douyinWorksPendingSync = null;
        feedback.textContent = "网页登录状态在同步时再次变化，请重新点击「同步全部作品」。";
      } else {
        pending.retries++;
        queueMicrotask(() => {
          if (panel.isConnected && appConfiguration === view && view.section === "browse" && view.douyinWorksPendingSync === pending)
            void sync(pending.refresh, pending);
        });
      }
    } else if (apps.douyinWebLogin.value?.works_enabled === true) {
      queueMicrotask(() => {
        if (!panel.isConnected || appConfiguration !== view || view.section !== "browse") return;
        const controller = begin();
        void reload(controller).then(() => {
          if (!active(controller) || apps.douyinWebLogin.value?.works_enabled !== true) return;
          if (catalog.coverage?.state === "complete") return;
          void sync(catalog.coverage?.has_more !== true);
        }).catch((error) => {
          if (active(controller) && !appSessionExpired([{ status: "rejected", reason: error }])) feedback.textContent = error.message;
        });
      });
    }
    return panel;
  }
  function douyinReadPanel(view) {
    const panel = appElement("section", "", "douyin-read-panel");
    const actions = appElement("div", "", "publication-actions");
    const output = appElement("div", "", "configuration-round-records");
    const feedback = appElement("p", "", "apps-feedback");
    feedback.setAttribute("role", "status");
    const limitInputs = new Map();
    const readKey = (connection, content, field) => JSON.stringify([connection, content, field]);
    function requestedLimit(input, field) {
      const raw = input.value.trim();
      const limit = Number(raw);
      const [unit, max] = douyinReadAmounts[field];
      if (!raw && !input.validity.badInput) return 0;
      if (Number.isSafeInteger(limit) && limit > 0 && (!max || limit <= max)) return limit;
      feedback.textContent = max ? `本次${douyinReadLabels[field]}读取量须为 1–${max} ${unit}。` : "请输入大于零的整数读取量。";
      input.focus();
      return null;
    }
    function beginRead() {
      view.douyinReadAbort?.abort();
      const controller = new AbortController();
      view.douyinReadAbort = controller;
      return controller;
    }
    const discovery = memoryButton("查看可读取范围", "button compact secondary", async () => {
      const controller = beginRead();
      const active = () => appConfiguration === view && panel.isConnected && !controller.signal.aborted;
      feedback.textContent = "正在核对抖音读取授权…";
      limitInputs.clear();
      actions.replaceChildren(discovery); output.replaceChildren();
      try {
        const { items } = await request("/api/local/apps/observation?app_id=douyin", { signal: controller.signal });
        if (!active()) return;
        if (!Array.isArray(items)) throw new Error("应用读取范围返回格式无效。");
        const targets = items.filter((item) => item.app_id === "douyin");
        for (const item of targets) addActions(actions, item.connection_id, item.content_id, item.fields, item.label);
        feedback.textContent = targets.length ? "选择要读取的资料。每项按独立权限核对。" : "当前没有可读取的抖音内容。请核对网页登录和浏览授权。";
      } catch (error) {
        if (active() && !appSessionExpired([{ status: "rejected", reason: error }])) feedback.textContent = error.message;
      }
    });
    function addActions(area, connection, content, fields, label = "") {
      if (!connection || !content || !Array.isArray(fields)) return;
      for (const field of fields) {
        if (!Object.hasOwn(douyinReadLabels, field)) continue;
        const kind = field === "page_text" && content.startsWith("creator-work-") ? "本人作品信息" : douyinReadLabels[field];
        const name = label ? label + " · " + kind : kind;
        const [unit, max] = douyinReadAmounts[field];
        const choice = appElement("div", "", "douyin-read-choice");
        const amount = appElement("label", `本次读取量（${unit}）`, "douyin-read-choice-limit");
        const input = document.createElement("input");
        input.type = "number"; input.min = "1"; input.step = "1";
        if (max) input.max = String(max);
        input.placeholder = "默认 / 续读";
        input.setAttribute("aria-label", name + `本次读取量（${unit}）`);
        amount.append(input);
        choice.append(amount, memoryButton(name, "button compact secondary", () => {
          const limit = requestedLimit(input, field);
          if (limit !== null) void read(connection, content, field, limit > 0 && field !== "own_video", limit);
        }));
        area.append(choice);
        limitInputs.set(readKey(connection, content, field), input);
      }
    }
    async function read(connection, content, field, refresh = false, limit = 0) {
      const focusResult = panel.contains(document.activeElement);
      const controller = beginRead();
      const active = () => appConfiguration === view && panel.isConnected && !controller.signal.aborted;
      const query = { app_id: "douyin", connection_id: connection, content_id: content, field, refresh };
      if (limit > 0) query.limit = limit;
      feedback.textContent = "正在读取" + douyinReadLabels[field] + "…";
      try {
        const result = await request("/api/local/apps/observation", { method: "POST", body: JSON.stringify(query), signal: controller.signal });
        if (!active()) return;
        const chunks = Array.isArray(result.chunks) ? result.chunks : [];
        const page = appElement("section", "", "memory-detail-section douyin-read-result");
        page.tabIndex = -1;
        page.setAttribute("aria-label", (field === "page_text" && content.startsWith("creator-work-") ? "本人作品信息" : douyinReadLabels[field]) + "读取结果");
        const header = appElement("div", "", "publication-actions");
        header.append(appElement("strong", field === "page_text" && content.startsWith("creator-work-") ? "本人作品信息" : douyinReadLabels[field]),
          appElement("span", result.complete ? "本次读取无后续页" : "仍有后续页", "station-label"));
        if (limit > 0) header.append(appElement("span", "指定读取量 " + limit, "station-label"));
        if (result.resumed && !result.cached) header.append(appElement("span", "从已保存进度续读", "station-label"));
        if (result.visual_proof) {
          const proof = result.visual_proof;
          header.append(appElement("span", "采样帧 " + proof.start_frame + "–" + proof.next_frame, "station-label"));
        }
        page.append(header, appElement("p", result.coverage || "", "app-scope-note"));
        for (const item of chunks) {
          const card = appElement("div", "", "douyin-read-chunk");
          card.append(appElement("p", item.text || ""));
          const follow = appElement("div", "", "publication-actions");
          addActions(follow, connection, item.follow_up_content_id, item.follow_up_fields || [item.follow_up_field]);
          if (follow.childElementCount) card.append(follow);
          page.append(card);
        }
        if (!chunks.length) page.append(appElement("p", "这页没有返回文本，可查看本次覆盖状态。"));
        const controls = appElement("div", "", "publication-actions douyin-read-pagination");
        if (!result.complete) controls.append(memoryButton("继续读取", "button compact secondary", () => void read(connection, content, field, false, limit)));
        const key = readKey(connection, content, field);
        if (["page_text", "comments", "visual", "audio", "playback", "account_works", "images"].includes(field))
          controls.append(memoryButton("从头刷新", "button compact quiet", () => {
            const input = limitInputs.get(key);
            const nextLimit = input?.isConnected ? requestedLimit(input, field) : limit;
            if (nextLimit !== null) void read(connection, content, field, true, nextLimit);
          }));
        page.append(controls);
        const prior = [...output.children].filter((element) => element.dataset.read === key);
        if (!refresh && result.resumed && !result.cached) {
          prior.at(-1)?.querySelector(".douyin-read-pagination")?.remove();
          output.append(page);
        } else {
          for (const old of prior) old.remove();
          output.append(page);
        }
        page.dataset.read = key;
        if (focusResult && (panel.contains(document.activeElement) || document.activeElement === document.body)) page.focus();
        feedback.textContent = "";
      } catch (error) {
        if (active() && !appSessionExpired([{ status: "rejected", reason: error }])) {
          output.replaceChildren(); feedback.textContent = error.message;
        }
      }
    }
    actions.append(discovery);
    panel.append(appElement("h4", "内容读取"),
      appElement("p", "读取量留空会续读，填写后从头读取。", "app-scope-note"), actions, feedback, output);
    return panel;
  }

  function douyinNoticePanel(view, login) {
    const panel = appElement("section", "", "memory-detail-section");
    panel.append(appElement("h4", "平台互动通知"));
    const ready = login?.state === "saved" && login.available && !login.paused && !login.detached && !login.attempt_id;
    const bound = login?.notice_bound === true;
    const agentEnabled = login?.notice_agent_enabled === true;
    const note = !login ? "正在核对网页登录状态。" : ready
      ? (bound ? "当前账号已绑定。" : "尚未绑定通知账号。")
      : "网页登录不可用，请到账号与服务检查。";
    panel.append(appElement("p", note, "app-scope-note"));
    const actions = appElement("div", "", "publication-actions");
    const status = appElement("p", "", "apps-feedback");
    status.setAttribute("role", "status");
    const output = appElement("div", "", "configuration-round-records");
    let continuation = "";
    const pageLabel = appElement("label", "每次读取批数 ", "app-scope-note");
    const pages = document.createElement("select");
    pages.setAttribute("aria-label", "通知读取批数");
    for (let value = 1; value <= 5; value++) {
      const option = document.createElement("option");
      option.value = String(value); option.textContent = String(value); pages.append(option);
    }
    pageLabel.append(pages);
    const next = memoryButton("继续读取并标记已读", "button compact secondary", () => void run("read", true));
    next.hidden = true;
    if (ready && !bound) actions.append(memoryButton("绑定当前抖音账号", "button compact secondary", () => void run("bind")));
    if (ready && bound) {
      panel.append(pageLabel);
      actions.append(memoryButton("读取并标记已读", "button compact secondary", () => void run("read")), next);
    }
    let agentSwitch = null;
    if (bound) {
      agentSwitch = document.createElement("input");
      agentSwitch.type = "checkbox";
      agentSwitch.checked = agentEnabled;
      agentSwitch.disabled = !ready && !agentEnabled;
      agentSwitch.setAttribute("role", "switch");
      agentSwitch.addEventListener("change", () => void run(agentSwitch.checked ? "agent_enable" : "agent_disable"));
      const agentLabel = appElement("label", "", "switch-row");
      agentLabel.append(agentSwitch, appElement("span", "允许 Agent 读取通知（可能标为已读）"));
      panel.append(agentLabel);
    }
    if (bound) actions.append(memoryButton("撤销通知绑定", "button compact quiet", () => void run("revoke")));
    panel.append(actions, status, output);
    async function run(action, resume = false) {
      if (!panel.isConnected || appConfiguration !== view || view.section !== "interactions") return;
      view.douyinNoticeAbort?.abort();
      const controller = new AbortController();
      view.douyinNoticeAbort = controller;
      const active = () => appConfiguration === view && view.section === "interactions" &&
        view.douyinNoticePanel === panel && !controller.signal.aborted;
      const buttons = [...actions.querySelectorAll("button")];
      for (const button of buttons) button.disabled = true;
      if (agentSwitch) agentSwitch.disabled = true;
      pages.disabled = true;
      status.textContent = action === "read" ? "正在核对并读取互动通知…" : action.startsWith("agent_") ? "正在保存通知工具授权…" : action === "bind" ? "正在核对抖音账号…" : "正在撤销通知绑定…";
      const post = (body) => request("/api/local/apps/douyin/web-notice", {
        method: "POST", body: JSON.stringify({ revision: login.revision, ...body }), signal: controller.signal,
      });
      let readRequested = false;
      try {
        if (action !== "read") {
          const result = action.startsWith("agent_")
            ? await request("/api/local/apps/douyin/web-login", { method: "POST", body: JSON.stringify({ action: "set_notice_agent", revision: login.revision, allow_notice_agent: action === "agent_enable" }), signal: controller.signal })
            : await post({ action });
          if (!active()) return;
          if (typeof result.notice_bound !== "boolean" || !Number.isSafeInteger(result.revision)) throw new Error("通知绑定状态返回格式无效。");
          if (apps.douyinWebLogin.value === login) {
            apps.douyinWebLogin.value = { ...login, ...result };
            renderAppConfiguration();
          }
          return;
        }
        output.replaceChildren();
        const parameters = { allow_mark_read: true, pages: Number(pages.value), continuation: resume ? continuation : "" };
        const prepared = await post({ action: "prepare", ...parameters });
        if (!active()) return;
        if (typeof prepared.ticket !== "string" || !prepared.ticket) throw new Error("通知读取许可返回格式无效。");
        readRequested = true;
        const page = await post({ action: "read", ...parameters, ticket: prepared.ticket });
        if (!active()) return;
        if (!Array.isArray(page.items) || typeof page.has_more !== "boolean" || !Number.isSafeInteger(page.pages_read) || page.pages_read < 0 || page.pages_read > parameters.pages || page.effective_pages !== parameters.pages || typeof page.continuation !== "string") throw new Error("互动通知返回格式无效。");
        continuation = page.continuation;
        next.hidden = !continuation;
        if (typeof page.rendered_text === "string" && page.rendered_text) {
          const rendered = appElement("article", "", "douyin-read-chunk");
          rendered.append(appElement("strong", "整批页面文字（不能对应单条通知）"), appElement("p", page.rendered_text));
          output.append(rendered);
        } else if (page.items.length) {
          output.append(appElement("p", "本次仅取得通知编号及元数据，页面文字未能核对。", "app-scope-note"));
        }
        for (const row of page.items) {
          const card = appElement("div", "", "douyin-read-chunk");
          card.append(appElement("p", "通知 " + row.id + " · 平台类型 " + row.type + "（未分类）"));
          const details = [row.created_at ? new Date(row.created_at).toLocaleString("zh-CN") : "", row.work_id ? "关联作品编号 " + row.work_id + "（归属待核对）" : ""].filter(Boolean);
          if (details.length) card.append(appElement("p", details.join(" · "), "publication-reference"));
          card.append(appElement("p", "未取得通知正文，暂不能定位或回复评论。", "publication-reference"));
          output.append(card);
        }
        const coverage = page.has_more ? "平台报告还有后续通知。" : "平台报告已读到末批。";
        const progress = page.progress === "cursor_stalled" ? "平台游标没有前进，已停止续读。" : page.progress === "next_unavailable" ? "后批未能继续加载，已返回本次成功读取的部分。" : "";
        const saveWarnings = [];
        if (page.rounds_recorded === false) saveWarnings.push(typeof page.rounds_warning === "string" && page.rounds_warning.trim() ? page.rounds_warning.trim() : "回合未保存，不会自动重读。");
        if (page.memory_recorded === false) saveWarnings.push(typeof page.memory_warning === "string" && page.memory_warning.trim() ? page.memory_warning.trim() : "通知记忆未保存，不会自动重读。");
        status.textContent = "本次读取 " + page.pages_read + "/" + parameters.pages + " 批，返回 " + page.items.length + " 条新通知。" + coverage + progress + (saveWarnings.length ? " " + saveWarnings.join("；") : "");
      } catch (error) {
        if (active() && !appSessionExpired([{ status: "rejected", reason: error }])) {
          continuation = ""; next.hidden = true;
          if (agentSwitch) agentSwitch.checked = agentEnabled;
          status.textContent = error.message + (readRequested ? " 若平台已接受读取请求，相关通知可能已经标记已读。" : "");
        }
      } finally {
        if (active()) { for (const button of buttons) button.disabled = false; if (agentSwitch) agentSwitch.disabled = !ready && !agentEnabled; pages.disabled = false; }
      }
    }
    return panel;
  }
  function legacyWechatSection(title, description, className = "") {
    const section = appElement("section", "", "legacy-wechat-section " + className);
    const heading = appElement("header", "", "legacy-page-heading");
    heading.append(appElement("h4", title), appElement("p", description, "app-scope-note"));
    section.append(heading);
    return section;
  }
  function appManualSendPanel(view, id) {
    const section = legacyWechatSection("手动发送", "沿用旧版三步发送工作区：只使用当前微信连接已授权的会话，上传与发送分开确认，结果不明确时只查询原操作编号。", "legacy-tools-page");
    const model = { loaded: false, loading: false, busy: false, sendStarted: false, config: null, kind: "text", file: null, upload: null, key: "", result: null };
    const workspace = appElement("div", "", "legacy-tools-workspace");
    const compose = appElement("article", "", "legacy-tools-compose");
    const side = appElement("aside", "", "legacy-tools-side");
    const progress = appElement("div", "等待读取当前连接的授权会话。", "legacy-tools-progress");
    const result = appElement("div", "", "legacy-tools-result");
    const recipient = document.createElement("select");
    recipient.setAttribute("aria-label", "已授权接收方");
    const text = document.createElement("textarea");
    text.rows = 5; text.maxLength = 4096; text.placeholder = "文字消息内容";
    text.setAttribute("aria-label", "文字内容");
    const file = document.createElement("input");
    file.type = "file"; file.setAttribute("aria-label", "选择附件");
    const fileNote = appElement("p", "请选择符合当前类型和大小限制的附件。", "app-scope-note");
    const uploadButton = appElement("button", "上传附件（不发送）", "button compact secondary");
    uploadButton.type = "button";
    const uploadStatus = appElement("p", "", "app-scope-note");
    const review = appElement("dl", "", "legacy-tools-review");
    const sendButton = appElement("button", "确认发送一次", "button compact primary");
    sendButton.type = "button";
    const lookupButton = appElement("button", "查询本次发送状态", "button compact secondary");
    lookupButton.type = "button";
    const newButton = appElement("button", "新建发送", "button compact quiet");
    newButton.type = "button";
    const kindBox = appElement("div", "", "legacy-tools-kind");
    const uploadArea = appElement("div", "", "legacy-tools-upload");
    const steps = [
      ["1", "选择类型与会话", appElement("div", "", "legacy-tools-step-body")],
      ["2", "填写或上传", appElement("div", "", "legacy-tools-step-body")],
      ["3", "核对并手动发送", appElement("div", "", "legacy-tools-step-body")],
    ];
    for (const [number, title, body] of steps) {
      const step = appElement("div", "", "legacy-tools-step");
      step.append(appElement("span", number, "legacy-tools-step-number"), appElement("h5", title), body);
      compose.append(step);
    }
    steps[0][2].append(kindBox, appElement("label", "已授权接收方", "field-label"), recipient);
    steps[1][2].append(appElement("label", "文字内容", "field-label"), text, uploadArea);
    uploadArea.append(appElement("label", "选择附件", "field-label"), file, fileNote, uploadButton, uploadStatus);
    steps[2][2].append(review, sendButton, appElement("p", "发送不会调用模型，也不会自动重试。", "app-scope-note"));
    const progressCard = appElement("article", "", "legacy-tools-card");
    progressCard.append(appElement("h5", "发送进度"), progress);
    const lookupCard = appElement("article", "", "legacy-tools-card");
    lookupCard.append(appElement("h5", "结果不明确？"), appElement("p", "如果发送请求网络中断，请保留本次操作编号并查询状态；不要再次点击发送。", "app-scope-note"), lookupButton, newButton, result);
    side.append(progressCard, lookupCard);
    workspace.append(compose, side);
    section.append(workspace);

    const endpoint = "/api/apps/wechat/connections/" + encodeURIComponent(id) + "/manual-sends";
    const render = () => {
      const available = new Set(model.config?.kinds || ["text"]);
      kindBox.replaceChildren();
      for (const kind of ["text", "image", "file", "video", "voice"]) {
        if (!available.has(kind) && kind !== "text") continue;
        const button = appElement("button", ({ text: "文字", image: "图片", file: "文件", video: "视频", voice: "语音" })[kind], "button compact " + (model.kind === kind ? "secondary is-selected" : "quiet"));
        button.type = "button"; button.disabled = model.busy || model.sendStarted;
        button.setAttribute("aria-pressed", String(model.kind === kind));
        button.addEventListener("click", () => { model.kind = kind; model.file = null; model.upload = null; file.value = ""; uploadStatus.textContent = ""; render(); });
        kindBox.append(button);
      }
      recipient.replaceChildren(new Option(model.config?.recipients?.length ? "请选择已授权接收方" : "当前没有已授权接收方", ""), ...(model.config?.recipients || []).map((value) => new Option(value, value)));
      recipient.value = model.recipient || "";
      recipient.disabled = model.busy || model.sendStarted || !model.config?.recipients?.length;
      text.hidden = model.kind !== "text"; text.disabled = model.busy || model.sendStarted || model.kind !== "text";
      uploadArea.hidden = model.kind === "text"; file.disabled = model.busy || model.sendStarted || model.kind === "text";
      uploadButton.disabled = model.busy || model.sendStarted || model.kind === "text" || !model.file || Boolean(model.upload);
      const rows = [["类型", ({ text: "文字", image: "图片", file: "文件", video: "视频", voice: "语音" })[model.kind] || model.kind], ["接收方", model.recipient || "尚未选择"]];
      if (model.kind === "text") rows.push(["内容", text.value.trim() || "尚未填写"]);
      else rows.push(["附件", model.upload?.filename || model.file?.name || "尚未上传（上传不会发送）"]);
      review.replaceChildren(...rows.flatMap(([label, value]) => [appElement("dt", label), appElement("dd", value)]));
      const valid = Boolean(model.recipient) && (model.kind === "text" ? Boolean(text.value.trim()) : Boolean(model.upload)) && !model.busy && !model.sendStarted;
      sendButton.disabled = !valid;
      lookupButton.disabled = model.busy || !model.key || !model.result || (model.result.state !== "unknown" && model.result.operation?.state !== "unknown");
      newButton.disabled = model.busy || !model.result;
    };
    const load = async () => {
      model.loading = true; progress.textContent = "正在读取已授权会话与服务能力…";
      try { model.config = await request(endpoint); model.loaded = true; progress.textContent = model.config.recipients?.length ? "选择内容后，上传与发送都需要你手动确认。" : "当前连接没有已授权回复会话，请先在“能力权限”中设置。"; }
      catch (error) { progress.textContent = error.message; }
      finally { model.loading = false; render(); }
    };
    recipient.addEventListener("change", () => { model.recipient = recipient.value; model.result = null; render(); });
    text.addEventListener("input", () => { if (!model.sendStarted) { model.result = null; render(); } });
    file.addEventListener("change", () => { if (model.sendStarted) return; model.file = file.files?.[0] || null; model.upload = null; uploadStatus.textContent = ""; model.result = null; render(); });
    uploadButton.addEventListener("click", async () => {
      if (!model.file || model.busy) return;
      model.busy = true; render(); uploadStatus.textContent = "正在上传附件；上传完成后仍不会发送。";
      try { const form = new FormData(); form.append("kind", model.kind); form.append("file", model.file, model.file.name); model.upload = await request(endpoint + "/upload", { method: "POST", formData: form }); uploadStatus.textContent = "已上传：" + (model.upload.filename || model.file.name) + "。请在右侧核对后手动发送。"; progress.textContent = "附件已上传，尚未发送。"; }
      catch (error) { uploadStatus.textContent = error.message; }
      finally { model.busy = false; render(); }
    });
    sendButton.addEventListener("click", async () => {
      if (sendButton.disabled) return;
      model.busy = true; model.sendStarted = true; model.key = model.key || crypto.randomUUID().replace(/[^a-zA-Z0-9_-]/g, ""); progress.textContent = "正在提交一次微信发送请求，请勿重复点击。"; render();
      try {
        model.result = await request(endpoint, { method: "POST", body: JSON.stringify({ thread_id: model.recipient, kind: model.kind, text: model.kind === "text" ? text.value.trim() : "", source_id: model.upload?.id || "", request_key: model.key }) });
        progress.textContent = model.result.state === "unknown" ? "网络结果不明确，请查询本次操作状态；不会自动重发。" : "本次发送请求已提交，结果以原生回执为准。";
      } catch (error) { model.result = { state: "unknown", reason: error.message }; progress.textContent = "网络结果不明确，请查询本次操作状态；不会自动重发。"; }
      finally { model.busy = false; render(); result.textContent = model.result?.reason || model.result?.operation?.state || "已记录本次操作。"; }
    });
    lookupButton.addEventListener("click", async () => {
      if (!model.key || model.busy) return;
      model.busy = true; render();
      try { model.result = await request(endpoint + "/" + encodeURIComponent(model.key)); result.textContent = model.result?.reason || model.result?.operation?.state || "已读取原生状态。"; progress.textContent = "状态已查询，不会自动重发。"; }
      catch (error) { result.textContent = error.message; }
      finally { model.busy = false; render(); }
    });
    newButton.addEventListener("click", () => { model.result = null; model.sendStarted = false; model.key = ""; model.upload = null; model.file = null; model.recipient = ""; recipient.value = ""; file.value = ""; text.value = ""; uploadStatus.textContent = ""; progress.textContent = "已新建发送草稿，请重新核对内容。"; render(); });
    void load();
    return section;
  }
  function openDouyinWorkbenchSection(view, route) {
    selectAppConfiguration(view, route);
    if (appConfiguration === view && view.section === route) {
      $("#app-configuration-nav").querySelector('[aria-pressed="true"]')?.focus({ preventScroll: true });
    }
  }
  function appConfigurationNavigation(view) {
    const button = (item) => {
      const active = item.id === view.section;
      const control = memoryButton(item.title, "local-tab" + (active ? " is-active" : ""), () => selectAppConfiguration(view, item.id));
      control.setAttribute("aria-pressed", String(active));
      if (active) control.setAttribute("aria-current", "page");
      return control;
    };
    if (view.record.id !== "douyin") return view.sections.map(button);
    const available = new Map(view.sections.map((item) => [item.id, item]));
    const groups = [
      ["总览", ["overview"]],
      ["活动", ["rounds", "interactions"]],
      ["内容与创作", ["browse", "publications"]],
      ["账号与服务", ["account", "persona", "live", "source"]],
    ];
    const nodes = [];
    for (const [label, ids] of groups) {
      const items = ids.map((id) => available.get(id)).filter(Boolean);
      if (!items.length) continue;
      const group = appElement("div", "", "app-workbench-nav-group");
      group.setAttribute("role", "group");
      group.setAttribute("aria-label", label);
      group.classList.toggle("is-active", items.some((item) => item.id === view.section));
      group.append(appElement("span", label, "app-workbench-nav-heading"), ...items.map(button));
      nodes.push(group);
      for (const item of items) available.delete(item.id);
    }
    if (available.size) {
      const group = appElement("div", "", "app-workbench-nav-group");
      group.setAttribute("role", "group");
      group.setAttribute("aria-label", "其他分区");
      group.append(appElement("span", "其他分区", "app-workbench-nav-heading"), ...Array.from(available.values(), button));
      nodes.push(group);
    }
    return nodes;
  }
  function prepareDouyinWorkbenchChat(raw) {
    if (!state.home?.initialized || state.home.chat_available === false || typeof raw !== "string" || !raw.trim() || raw.length > 6000) return false;
    if ($("#app-configuration").open) $("#app-configuration").close();
    if ($("#app-dialog").open) $("#app-dialog").close();
    setActiveView("chat");
    const input = $("#chat-input");
    const existing = Boolean(input.value.trim());
    input.value = existing ? `${input.value.trimEnd()}\n\n${raw.trim()}` : raw.trim();
    if (!existing) state.chat.draftAppID = "douyin";
    input.focus();
    input.setSelectionRange(input.value.length, input.value.length);
    showMessage("请求已放入聊天输入框，请核对后手动发送。", "success");
    return true;
  }
  function handoffDouyinWorkbenchChat(draft, feedback) {
    if (!prepareDouyinWorkbenchChat(draft)) feedback.textContent = "主聊天尚未就绪，请稍后重试。";
  }
  function douyinCreationRow(view) {
    const row = appElement("section", "", "app-layer publication-layer douyin-creation-row");
    row.append(appElement("h5", "制作作品"));
    const detail = appElement("div", "", "publication-detail");
    detail.append(appElement("p", "编辑请求后带到主聊天；这里不会直接发布。"));
    const field = appElement("label", "创作请求草稿", "settings-field");
    const input = document.createElement("textarea");
    input.rows = 5; input.maxLength = 6000; input.autocomplete = "off";
    input.value = view.douyinCreationDraft ?? "请制作抖音视频：主题【填写主题】，时长【填写秒数】秒，竖屏 9:16。使用已登记的工具和素材；将成品登记为 artifact_id，并用 douyin_video_check 检查音画。拟定标题与简介，仅创建“仅自己可见”的发布草稿，不提交或发布。信息不足时先问我。";
    input.addEventListener("input", () => { view.douyinCreationDraft = input.value; });
    field.append(input);
    const actions = appElement("div", "", "publication-actions");
    const feedback = appElement("span", "", "publication-feedback"); feedback.setAttribute("role", "status");
    const openChat = memoryButton("带到主聊天", "button compact primary", () => {
      const draft = input.value.trim();
      if (!draft) { feedback.textContent = "请先填写创作请求。"; input.focus(); return; }
      handoffDouyinWorkbenchChat(draft, feedback);
    });
    const openTools = memoryButton("打开项目工具", "button compact secondary", () => {
      if ($("#app-configuration").open) $("#app-configuration").close();
      if ($("#app-dialog").open) $("#app-dialog").close();
      setActiveView("project-tools");
    });
    actions.append(openChat, openTools, feedback);
    detail.append(field, actions);
    row.append(detail);
    return row;
  }
  function renderAppConfiguration() {
    const view = appConfiguration;
    if (!view || !$("#app-configuration").open) return;
    const { record, section } = view;
    const biliSectionChanged = record.id === "bilibili" && view.biliLastSection !== section;
    if (record.id === "bilibili") view.biliLastSection = section;
    const body = $("#app-configuration-body"), nav = $("#app-configuration-nav"), contextNav = $("#app-configuration-context-nav");
    $("#app-configuration").dataset.section = section;
    const scroll = body.scrollTop, focused = document.activeElement;
    const focusSection = nav.contains(focused), focusContext = contextNav.contains(focused), focusConnection = focused?.id === "app-configuration-connection";
    const evidence = appEvidence(record.id);
    const connections = appConfigurationConnections(view);
    if (!connections.some((row) => row.id === view.connection)) view.connection = connections.find((row) => row.primary)?.id || connections[0]?.id || "";
    const selected = connections.find((row) => row.id === view.connection);
    $("#app-configuration-status").textContent = [evidence.service, selected?.label || evidence.account, evidence.grant].join(" · ");
    $("#app-configuration-feedback").append($("#apps-feedback"));
    nav.replaceChildren(...appConfigurationNavigation(view));
    contextNav.replaceChildren();
    contextNav.hidden = true;
    if (focusSection) nav.querySelector('[aria-pressed="true"]')?.focus({ preventScroll: true });
    if (focusContext) contextNav.querySelector('[aria-pressed="true"]')?.focus({ preventScroll: true });
    const listing = apps.catalog?.find((row) => row.id === record.id);
    const heading = appElement("h3", view.sections.find((item) => item.id === section)?.title || "概览");
    const controls = [heading];
    if (view.error) controls.push(appElement("p", view.error, "app-scope-note"));
    if (connections.length && (["account", "conversations", "tools", "permissions", "actions", "directory", "rules", "flow", "surf", "delivery", "tasks"].includes(section) || (section === "rounds" && record.id === "wechat"))) {
      const label = appElement("label", "当前连接", "configuration-connection");
      const select = document.createElement("select");
      select.id = "app-configuration-connection";
      for (const [index, item] of connections.entries()) select.add(new Option(item.label || "连接 " + (index + 1), item.id));
      select.value = view.connection;
      select.addEventListener("change", () => { stopAppConfigurationReads(); view.surfAbort?.abort(); view.archivePanel = null; view.surfPanel = null; view.connection = select.value; renderAppConfiguration(); });
      label.append(select); controls.push(label);
    }
    switch (section) {
      case "overview":
        controls.push(appEvidenceRows(evidence));
        if (record.id !== "douyin") controls.push(appPersonaRow(record));
        if (record.id === "douyin") {
          const [title, description] = douyinWebLoginSummary(apps.douyinWebLogin.value);
          const overview = appElement("section", "", "app-layer douyin-workbench-overview");
          const account = appElement("div", "", "douyin-workbench-account");
          account.append(appElement("h4", title));
          if (description) account.append(appElement("p", description, "app-scope-note"));
          const activity = appElement("section", "", "douyin-workbench-activity");
          activity.append(appElement("h4", "执行回合"));
          if (view.sections.some((item) => item.id === "rounds")) {
            activity.append(memoryButton("打开执行回合", "button compact primary", () => openDouyinWorkbenchSection(view, "rounds")));
          }
          overview.append(account, activity);
          controls.splice(1, 0, overview);
        } else controls.push(appCapabilityRows(evidence, true));
        if (!view.sections.length && !view.error) controls.push(appElement("p", "正在读取配置分区…", "app-scope-note"));
        break;
      case "account":
        if (record.id === "wechat") {
          if (!apps.power.loaded && !apps.power.loading && apps.registered?.some((row) => row.id === "wechat")) void loadWechatPower();
          const page = legacyWechatSection("账号与授权", "沿用旧版微信 Bot 的账号卡、扫码登录和授权核对入口。", "legacy-account-page");
          page.append(memoryButton("打开旧版微信控制台", "button compact secondary", openLegacyWechatConsole));
          page.append(wechatDesktopServiceRow(), appConnectionRow(record, view.connection));
          if (selected && apps.registered?.some((row) => row.id === "wechat" && row.registration === "station-native")) {
            if (view.ownerPanel?.connection !== selected.id) view.ownerPanel = { connection: selected.id, node: appWechatOwnerBinding(view, selected.id) };
            page.append(view.ownerPanel.node);
            if (view.memoryGrantPanel?.connection !== selected.id) view.memoryGrantPanel = { connection: selected.id, node: appWechatMemoryGrants(view, selected.id) };
            page.append(view.memoryGrantPanel.node);
            if (view.crossMemoryPanel?.connection !== selected.id) view.crossMemoryPanel = { connection: selected.id, node: appWechatCrossMemoryGrants(view, selected.id) };
            page.append(view.crossMemoryPanel.node);
            if (view.stationMemoryPanel?.connection !== selected.id) view.stationMemoryPanel = { connection: selected.id, node: appWechatCrossMemoryGrants(view, selected.id, true) };
            page.append(view.stationMemoryPanel.node);
            if (view.douyinMemoryPanel?.connection !== selected.id) view.douyinMemoryPanel = { connection: selected.id, node: appWechatCrossMemoryGrants(view, selected.id, "douyin") };
            page.append(view.douyinMemoryPanel.node);
          }
          controls.push(page);
        } else if (record.id === "bilibili") {
          if (!view.bilibiliAccountPanel) view.bilibiliAccountPanel = window.createBilibiliWorkbench(request, { accountOnly: true });
          else if (biliSectionChanged) void view.bilibiliAccountPanel.refreshAccount();
          controls.push(view.bilibiliAccountPanel);
        } else if (record.id === "douyin") controls.push(douyinWebLoginRow(apps, listing, section), appConnectionRow(record, view.connection));
        break;
      case "persona": {
        const page = appElement("section", "", "app-layer douyin-persona-page");
        page.append(appElement("h4", "抖音应用内角色设定"),
          appElement("p", "应用内角色叠加于主角色，用于抖音工作台带入的聊天请求。工作站普通聊天不使用。", "app-scope-note"),
          appPersonaRow(record));
        controls.push(page);
        break;
      }
      case "conversations": {
        const status = selected && apps.accountStatuses.get(selected.id);
        if (record.id === "wechat" && selected) {
          const page = legacyWechatSection("会话与记忆", "旧版微信控制台的会话目录、记忆接续和读取范围在当前连接内显示。", "legacy-conversation-page");
          if (view.memoryImportPanel?.connection !== selected.id) view.memoryImportPanel = { connection: selected.id, node: appMemoryArchiveImport(view, selected.id) };
          page.append(view.memoryImportPanel.node);
          if (view.conversationDirectory?.connection !== selected.id) view.conversationDirectory = { connection: selected.id, node: appLegacyConversationDirectory(view, selected.id) };
          page.append(view.conversationDirectory.node);
          if (view.unverifiedArchivePanel?.connection !== selected.id) view.unverifiedArchivePanel = { connection: selected.id, node: appUnverifiedMemoryPanel(view, selected.id) };
          page.append(view.unverifiedArchivePanel.node);
          if (status?.configured_policy && appWorkerLabels[status.worker]) page.append(appWorkerControls(selected.id, status));
          controls.push(page);
          break;
        }
        if (status?.configured_policy && appWorkerLabels[status.worker]) {
          const allowed = status.configured_policy.history_threads || [];
          if (allowed.length) {
            const key = JSON.stringify([selected.id, allowed]);
            if (view.archivePanel?.key !== key) view.archivePanel = { key, node: appImportedConversation(view, selected.id, allowed) };
            controls.push(view.archivePanel.node);
          } else view.archivePanel = null;
          controls.push(appWorkerControls(selected.id, status));
        }
        break;
      }
      case "tools": {
        if (selected) {
          if (view.manualSendPanel?.connection !== selected.id) view.manualSendPanel = { connection: selected.id, node: appManualSendPanel(view, selected.id) };
          controls.push(view.manualSendPanel.node);
        } else controls.push(appElement("p", "连接微信后可按授权范围手动发送。", "app-scope-note"));
        break;
      }
      case "permissions": {
        if (selected) {
          const status = apps.accountStatuses.get(selected.id);
          const page = legacyWechatSection("能力权限", "旧版微信 Bot 的权限页按当前连接重新分组：读取能力默认可按授权范围使用，自主观察、媒体回复和主动 Agent 行为单独关闭。", "legacy-permissions-page");
          page.append(status ? appWorkerControls(selected.id, status) : appElement("p", "正在读取当前微信连接状态…", "app-scope-note"));
          controls.push(page);
        } else controls.push(appElement("p", "连接微信后可设置能力权限。", "app-scope-note"));
        break;
      }
      case "actions": {
        if (selected) {
          const page = legacyWechatSection("账号动作", "沿用旧版准备→核对→确认一次的操作语义。群通知、群名称和我的群昵称都按当前连接的原生回执核对。", "legacy-actions-page");
          page.append(groupDirectoryControls(selected.id));
          controls.push(page);
        } else controls.push(appElement("p", "连接微信后可准备账号动作。", "app-scope-note"));
        break;
      }
      case "directory": {
        if (selected) {
          const page = legacyWechatSection("通讯录", "只读取当前微信连接获准的联系人、群聊和成员目录；进入具体群聊后再准备管理动作。", "legacy-directory-page");
          page.append(contactDirectoryControls(selected.id), groupDirectoryControls(selected.id));
          controls.push(page);
        } else controls.push(appElement("p", "连接微信后可读取通讯录。", "app-scope-note"));
        break;
      }
      case "provider": {
        const page = legacyWechatSection("服务商与模型", "沿用旧版服务商、模型和角色入口；实际密钥只在工作站设置中保存，微信应用这里只显示当前接入状态。", "legacy-provider-page");
        page.append(appPersonaRow(record), appCapabilityRows(evidence, true), appElement("p", "模型与服务商的密钥不会复制到微信连接配置，修改后所有应用按工作站设置生效。", "app-scope-note"));
        controls.push(page);
        break;
      }
      case "voices": {
        const page = legacyWechatSection("语音工具", "旧版语音工具入口已保留在微信应用中；语音生成与识别仍由项目工具中的 audio.cpp 等已登记服务提供。", "legacy-voices-page");
        const card = appElement("div", "", "app-layer");
        card.append(appElement("h5", "本机语音服务"), appElement("p", "启用后的 TTS、ASR 和语音处理工具按工作站登记状态提供，微信这里只选择使用范围，不重复登记后端。", "app-scope-note"), memoryButton("打开项目工具", "button compact secondary", () => { setActiveView("project-tools"); if ($("#app-configuration").open) $("#app-configuration").close(); }));
        page.append(card); controls.push(page);
        break;
      }
      case "settings": {
        const page = legacyWechatSection("本地设置", "旧版设置页的存储、归档和管理员入口由当前工作站统一管理；微信应用只保留连接级授权和回执，不另存一份私有资料。", "legacy-settings-page");
        const card = appElement("div", "", "app-layer");
        card.append(appElement("h5", "工作站设置"), appElement("p", "登录口令、数据目录、归档保留和工具登记请在工作站设置页修改。现有微信账号、记忆和运行记录会继续保留。", "app-scope-note"), memoryButton("打开工作站设置", "button compact secondary", () => { setActiveView("settings"); if ($("#app-configuration").open) $("#app-configuration").close(); }));
        page.append(card); controls.push(page);
        break;
      }
      case "rules": {
        if (selected) {
          const status = apps.accountStatuses.get(selected.id);
          const page = legacyWechatSection("回复规则", "按旧版两栏规则页的语义管理私聊、群聊、历史读取、附件和 Agent 状态。", "legacy-rules-page");
          page.append(status ? appWorkerControls(selected.id, status) : appElement("p", "正在读取当前微信连接状态…", "app-scope-note"));
          controls.push(page);
        } else controls.push(appElement("p", "连接微信后可设置回复范围。", "app-scope-note"));
        break;
      }
      case "flow":
        if (selected) controls.push(appConfigurationFlow(view, selected.id));
        else controls.push(appElement("p", "添加微信连接后，可查看流程和已保存的画布。", "app-scope-note"));
        break;
      case "rounds":
        if (record.id === "douyin") controls.push(douyinExecutionRoundsPanel(view));
        else if (selected) controls.push(appConfigurationRounds(view, selected.id));
        else controls.push(appElement("p", "连接微信后可查看消息的处理过程。", "app-scope-note"));
        break;
      case "tasks":
        if (selected) controls.push(appConfigurationTasks(view, selected.id));
        else controls.push(appElement("p", "连接微信后可按账号查看任务与文件处理记录。", "app-scope-note"));
        break;
      case "surf":
        if (selected) {
          if (view.surfPanel?.connection !== selected.id) view.surfPanel = { connection: selected.id, node: appConfigurationSurf(view, selected.id) };
          controls.push(view.surfPanel.node);
        } else {
          view.surfAbort?.abort();
          view.surfPanel = null;
          controls.push(appElement("p", "连接微信或接续旧账号快照后可查看冲浪档案。", "app-scope-note"));
        }
        break;
      case "delivery":
        if (selected) {
          const page = legacyWechatSection("投递与回执", "沿用旧版投递结果卡、回执核对、暂停后续投递和撤回核对入口。", "legacy-delivery-page");
          page.append(deliveryRecords(selected.id, wechatServiceState() !== "ready"));
          controls.push(page);
        }
        break;
      case "browse":
        if (record.id === "douyin") {
          const revision = apps.douyinWebLogin.value?.revision;
          if (view.douyinReadRevision !== revision) {
            view.douyinReadAbort?.abort();
            view.douyinWorksAbort?.abort();
            view.douyinReadPanel = null;
            view.douyinWorksPanel = null;
            view.douyinReadRevision = revision;
          }
          view.douyinReadPanel ||= douyinReadPanel(view);
          view.douyinWorksPanel ||= douyinPublishedWorksPanel(view);
          controls.push(douyinWorkbenchLoginStrip(apps, view), view.douyinWorksPanel, view.douyinReadPanel);
        } else {
          if (!view.bilibiliPanel) view.bilibiliPanel = window.createBilibiliWorkbench(request);
          else if (biliSectionChanged) void view.bilibiliPanel.refreshAccount();
          controls.push(view.bilibiliPanel);
        }
        break;
      case "publications":
      case "interactions":
        if (record.id === "bilibili" && section === "interactions") {
          if (!view.bilibiliPanel) view.bilibiliPanel = window.createBilibiliWorkbench(request);
          else if (biliSectionChanged) void view.bilibiliPanel.refreshAccount();
          controls.push(view.bilibiliPanel);
          break;
        }
        if (record.id === "douyin" && section === "publications") controls.push(douyinWebLoginRow(apps, listing, section));
        if (record.id === "douyin" && section === "publications") controls.push(douyinCreationRow(view));
        if (record.id === "douyin" && section === "interactions") {
          const login = apps.douyinWebLogin.value;
          if (view.douyinAutoLikeLogin !== login) {
            view.douyinAutoLikeAbort?.abort();
            view.douyinAutoLikeLogin = login;
            view.douyinAutoLikePanel = null;
          }
          view.douyinAutoLikePanel ||= douyinAutoCommentLikesPanel(view);
          const likeHub = appElement("section", "", "douyin-comment-like-hub");
          likeHub.append(douyinAutoCommentLikesRow(apps), view.douyinAutoLikePanel);
          controls.push(likeHub);
          controls.push(douyinWorkbenchLoginStrip(apps, view));
          if (view.douyinNoticeLogin !== login) {
            view.douyinNoticeAbort?.abort();
            view.douyinNoticeLogin = login;
            view.douyinNoticePanel = null;
          }
          view.douyinNoticePanel ||= douyinNoticePanel(view, login);
          controls.push(view.douyinNoticePanel);
        }
        controls.push(record.id === "douyin" ? douyinPublicationRow(apps, section) : bilibiliPublicationRow(apps));
        break;
      case "live":
        if (!douyinIsDetached(apps)) controls.push(douyinLiveClientRow(apps));
        controls.push(memoryButton("打开 OBS 本机预览", "button compact secondary", async () => {
            await loadProjectTools();
            if (appConfiguration !== view || !$("#app-configuration").open) return;
            const button = $("#project-tools-list").querySelector('[data-tool="obs-preview"]');
            if (!button) { appFeedback("当前发行包未提供 OBS 预览工具。", true); return; }
            $("#app-configuration").close();
            $("#app-dialog").close();
            setActiveView("project-tools");
            button.click();
          }));
        break;
      case "source": {
        const runtime = appElement("div", "", "app-layer");
        const runtimeDetail = appElement("div", "");
        runtimeDetail.append(
          appElement("strong", listing?.version ? `版本 ${listing.version}` : "版本待核对")
        );
        runtime.append(appElement("h5", "当前接入功能"), runtimeDetail);
        controls.push(runtime, appSourceRow(record, listing));
        break;
      }
    }
    if (!controls.slice(1).some((element) => element && !element.matches("label"))) {
      controls.push(appElement("p", "当前连接没有可展示的配置或资料。", "app-scope-note"));
    }
    body.replaceChildren(...controls.filter(Boolean));
    body.scrollTop = scroll;
    if (focusConnection) $("#app-configuration-connection")?.focus({ preventScroll: true });
  }
  function openAppConfiguration(initialSection = "overview") {
    const id = apps.openID;
    const record = apps.catalog?.find((row) => row.id === id) || apps.registered?.find((row) => row.id === id);
    const dialog = $("#app-configuration");
    if (!record || dialog.open) return;
    stopAppConfigurationReads();
    const view = { record, section: "overview", initialSection: typeof initialSection === "string" ? initialSection : "overview", returnFocus: document.activeElement, returnSection: document.activeElement?.dataset.configurationSection || "", returnScroll: $("#app-dialog-body").scrollTop, sections: [], connection: "", archivePanel: null, controller: new AbortController(), sequence: 0, error: "" };
    appConfiguration = view;
    // Both application workbenches share the same card and navigation skin;
    // their sections and operations remain specific to the selected app.
    dialog.classList.toggle("wechat-legacy-skin", id === "wechat" || id === "douyin" || id === "bilibili");
    dialog.classList.toggle("douyin-workbench-skin", id === "douyin");
    $("#app-dialog-body").replaceChildren();
    $("#app-configuration-title").replaceChildren(appMark(id, record.name || id), document.createTextNode((record.name || id) + "工作台"));
    dialog.showModal();
    renderAppConfiguration();
    $("#app-configuration-title").focus({ preventScroll: true });
    renderLiveSafety();
    void readAppConfiguration(view);
  }

  function appCapabilityRows(evidence, detailed = false) {
    const list = appElement("div", "", "app-capabilities");
    for (const [name, status, explanation] of evidence.capabilities) {
      const row = appElement("section", "", "app-capability");
      row.append(appElement("h4", name), appElement("span", status, "station-label"));
      if (detailed) row.append(appElement("p", explanation));
      list.append(row);
    }
    if (!list.childElementCount) list.append(appElement("p", "当前应用暂无可单独展示的能力。"));
    return list;
  }
  function appConfigurationShortcut(label, section) {
    const button = memoryButton(label, "button compact primary", () => openAppConfiguration(section));
    button.dataset.configurationSection = section; button.setAttribute("aria-controls", "app-configuration");
    return button;
  }
  function renderAppDialog(record, listing) {
    if ($("#app-configuration").open) { renderAppConfiguration(); return; }
    const body = $("#app-dialog-body"), scroll = body.scrollTop;
    $("#app-dialog-feedback").append($("#apps-feedback"));
    const label = record.name || record.id, title = $("#app-dialog-title");
    title.replaceChildren(appMark(record.id, label), document.createTextNode(label));
    const evidence = appEvidence(record.id);
    const nav = $("#app-dialog-tabs"), focusedTab = nav.contains(document.activeElement);
    nav.replaceChildren(...appTabs.map(([id, label]) => {
      const button = appElement("button", label, `local-tab${apps.detailTab === id ? " is-active" : ""}`);
      button.type = "button"; button.setAttribute("aria-pressed", String(apps.detailTab === id));
      button.addEventListener("click", () => {
        if (apps.detailTab === id) return;
        apps.detailTab = id;
        if (record.id === "wechat" && id !== "account") clearWechatRelocation(apps);
        if (record.id === "douyin" && id !== "account") {
          stopDouyinWebLoginPolling(apps);
          stopDouyinInteractionWork(apps);
          stopDouyinLiveInspection(apps);
        }
        renderAppDialog(record, listing); body.scrollTop = 0;
      });
      return button;
    }));
    if (focusedTab) nav.querySelector('[aria-pressed="true"]')?.focus({ preventScroll: true });
    let controls;
    switch (apps.detailTab) {
      case "overview":
        controls = [appEvidenceRows(evidence), appConfigurationShortcut("配置应用角色", "overview")];
        break;
      case "source":
        controls = [appElement("p", listing?.version ? "当前接入版本 " + listing.version : "接入版本待核对", "app-scope-note"),
          appConfigurationShortcut("管理资料与版本", "source")];
        break;
      case "capabilities": {
        controls = [appCapabilityRows(evidence), appConfigurationShortcut("打开工作台", "overview")];
        break;
      }
      default:
        controls = [appEvidenceRows(evidence), appConfigurationShortcut("管理账号与授权", "account")];
    }
    body.replaceChildren(...controls.filter(Boolean)); body.scrollTop = scroll;
    $("#app-dialog-refresh").disabled = apps.loading;
  }

  function stopDouyinLiveInspection(current) {
    const draft = current.douyinLiveClient;
    draft.generation++; draft.controller?.abort(); draft.controller = null; draft.busy = false;
  }
  function douyinLiveClientRow(current) {
    const draft = current.douyinLiveClient;
    const form = appElement("form", "", "app-layer publication-layer douyin-live-client");
    form.setAttribute("aria-label", "直播伴侣程序检查");
    const detail = appElement("div", "", "publication-detail");
    detail.append(appElement("strong", "直播伴侣"), appElement("p", "读取本机安装、版本和运行状态。"));
    const field = appElement("label", "已安装程序的 EXE 路径", "settings-field");
    const input = document.createElement("input");
    input.type = "text"; input.value = draft.path; input.maxLength = 4096; input.autocomplete = "off";
    input.placeholder = "填写已安装主程序的完整路径"; input.disabled = draft.busy;
    input.setAttribute("aria-label", "直播伴侣主程序路径"); field.append(input);
    const result = appElement("div", "", "publication-feedback"); result.setAttribute("aria-live", "polite");
    if (draft.error) { result.classList.add("is-warn"); result.textContent = draft.error; }
    else if (draft.result) {
      const file = draft.result.file || {};
      const identity = [file.product_name, file.version, file.architecture].filter(value => typeof value === "string" && value).join(" · ");
      if (identity) result.append(appElement("p", identity));
      const processLabels = { observed: "已观察到主程序运行", not_observed: "当前未观察到主程序运行", unavailable: "主程序运行状态暂无法核对" };
      if (Object.hasOwn(processLabels, draft.result.process_state)) result.append(appElement("p", processLabels[draft.result.process_state]));
      const signature = file.signature;
      const signatureLabels = { unsigned: "未找到可验证的签名", untrusted: "Windows 拒绝信任签名", inconclusive: "签名暂无法核对" };
      if (signature?.state === "trusted" && typeof signature.publisher === "string" && signature.publisher)
        result.append(appElement("p", "签名发布者 " + signature.publisher));
      else if (signature && Object.hasOwn(signatureLabels, signature.state))
        result.append(appElement("p", signatureLabels[signature.state]));
      result.append(appElement("p", draft.result.reason || "已检查程序版本。"));
    }
    const actions = appElement("div", "", "publication-actions");
    const discover = memoryButton(draft.busy ? "检查中…" : "检查本机直播伴侣", "button compact primary", () => void check(true));
    discover.disabled = draft.busy; actions.append(discover);
    const inspect = appElement("button", "检查指定程序", "button compact secondary");
    inspect.type = "submit"; inspect.disabled = draft.busy || !draft.path.trim();
    const manual = appElement("details", "", "identity-details"); manual.open = draft.manual;
    manual.append(appElement("summary", "指定程序路径"), field, inspect);
    manual.addEventListener("toggle", () => { if (manual.isConnected) draft.manual = manual.open; });
    input.addEventListener("input", () => {
      draft.path = input.value; draft.result = null; draft.error = ""; result.replaceChildren();
      inspect.disabled = draft.busy || !draft.path.trim();
    });
    async function check(automatic) {
      if (draft.busy || !automatic && !draft.path.trim()) return;
      draft.manual = manual.open;
      const generation = ++draft.generation;
      const controller = new AbortController(); draft.controller = controller; draft.busy = true; draft.error = ""; draft.result = null;
      renderApps();
      const selected = () => current === apps && generation === draft.generation && activeView === "apps" && $("#app-configuration").open && current.openID === "douyin" && (appAccountVisible("douyin") || appConfiguration?.section === "live");
      try {
        const body = automatic ? { discover: true } : { executable: draft.path.trim() };
        const value = await request("/api/local/apps/douyin/live-client/inspect", { method: "POST", body: JSON.stringify(body), signal: controller.signal });
        if (!selected()) return;
        if (!["inspected", "metadata_missing", "manual_selection"].includes(value.state) || value.control_available !== false || value.state !== "manual_selection" && !value.file || typeof value.reason !== "string") throw new Error("程序检查返回不完整，请重新检查。");
        draft.result = value;
      } catch (error) {
        if (!selected()) return;
        if (error.status === 401) { appSessionExpired([{ status: "rejected", reason: error }]); return; }
        draft.error = error.message;
      } finally {
        if (generation === draft.generation) { draft.busy = false; draft.controller = null; if (selected()) renderApps(); }
      }
    }
    form.addEventListener("submit", event => { event.preventDefault(); void check(false); });
    detail.append(actions, result, manual); form.append(detail); return form;
  }
  function appPersonaRow(record) {
    const current = apps, id = record.id, label = record.name || id;
    const douyin = id === "douyin", wechat = id === "wechat";
    const draft = current.personas.get(id) || { revision: 0, text: "", loaded: false, editing: false, busy: false, error: "" };
    current.personas.set(id, draft);
    const form = appElement("form", "", "app-persona-form");
    form.setAttribute("aria-label", douyin ? "抖音应用内角色设定" : `${label}应用补充设定`);
    const heading = appElement("div", "", "app-persona-heading");
    const edit = appElement("button", draft.busy ? "读取中…" : "编辑", "text-action");
    edit.type = "button"; edit.disabled = draft.busy; edit.hidden = draft.editing;
    heading.append(appElement("strong", douyin ? "抖音子角色" : "应用补充设定"), edit);
    const tip = wechat ? "微信使用工作站 AI。关闭继承后仅使用微信角色，留空时采用中性表达。" :
      "仅在本应用中使用。可用 Markdown 描述表达方式、兴趣和偏好。";
    const note = appElement("p", draft.error || (!draft.editing && draft.loaded && draft.text || tip), "app-persona-note");
    if (wechat && draft.editing) {
      const label = appElement("label", "", "app-persona-note");
      const inherit = document.createElement("input");
      inherit.type = "checkbox";
      inherit.checked = draft.includeWorkstation;
      inherit.disabled = draft.busy;
      inherit.addEventListener("change", () => { draft.includeWorkstation = inherit.checked; });
      label.append(inherit, " 继承工作站人格");
      note.append(document.createElement("br"), label);
    }
    const input = document.createElement("textarea");
    input.setAttribute("aria-label", `${label}补充设定 Markdown 内容`); input.maxLength = 4000; input.rows = 5;
    input.disabled = draft.busy;
    input.placeholder = "例如，在这个应用里更喜欢聊音乐…"; input.value = draft.text; input.hidden = !draft.editing;
    input.addEventListener("input", () => { draft.text = input.value; });
    const actions = appElement("div", "", "settings-actions"); actions.hidden = !draft.editing;
    const save = appElement("button", draft.busy ? "保存中…" : "保存补充设定", "button compact primary"); save.type = "submit"; save.disabled = draft.busy;
    const cancel = appElement("button", "取消", "text-action"); cancel.type = "button"; cancel.disabled = draft.busy;
    actions.append(save, cancel);
    edit.addEventListener("click", async () => {
      draft.busy = true; edit.disabled = true;
      try {
        if (!draft.loaded) {
          const value = await request(`/api/local/apps/${encodeURIComponent(id)}/persona`);
          if (current !== apps) return;
          draft.revision = value.revision || 0;
          draft.text = value.persona || "";
          draft.includeWorkstation = !!value.include_workstation;
          draft.loaded = true;
        }
        draft.editing = true; draft.error = "";
      } catch (error) { draft.error = error.message; }
      finally { draft.busy = false; if (current === apps) renderApps(); }
    });
    cancel.addEventListener("click", () => { draft.editing = false; draft.loaded = false; draft.error = ""; renderApps(); });
    form.addEventListener("submit", async (event) => {
      event.preventDefault(); if (draft.busy || !draft.editing) return;
      draft.busy = true;
      renderApps();
      try {
        const value = await request(`/api/local/apps/${encodeURIComponent(id)}/persona`, { method: "PUT", body: JSON.stringify({ revision: draft.revision, persona: draft.text, include_workstation: wechat ? draft.includeWorkstation : undefined }) });
        if (current !== apps) return;
        draft.revision = value.revision; draft.text = value.persona;
        draft.includeWorkstation = !!value.include_workstation;
        draft.editing = false; draft.error = "";
        appFeedback(douyin ? "抖音应用内角色设定已保存，下次明确选择抖音范围的模型调用生效。" : `${label}补充设定已保存，下次模型调用生效。`);
      } catch (error) {
        draft.error = error.message;
        if (error.status === 409) draft.error += " 请先复制草稿，再取消并重新编辑以读取最新设置。";
      } finally { draft.busy = false; if (current === apps) renderApps(); }
    });
    form.append(heading, note, input, actions); return form;
  }
  async function loadApps() {
    const current = apps;
    if (current.loading || !state.home?.initialized) return;
    current.loading = true;
    renderApps();
    try {
      const result = await Promise.allSettled([request("/api/local/apps/catalog"), request("/api/apps")]);
      if (current !== apps || appSessionExpired(result)) return;
      const registered = appRows(result[1], "items");
      const connections = await Promise.allSettled((registered || []).map((row) => request(`/api/apps/${encodeURIComponent(row.id)}/connections`)));
      if (current !== apps || appSessionExpired(connections)) return;
      const connectionMap = new Map((registered || []).map((row, index) => [row.id, appRows(connections[index], "items")]));
      const wechatRegistration = registered?.find((app) => app.id === "wechat");
      const wechatConnections = connectionMap.get("wechat") || [];
      const needsDefaultWechat = wechatConnections.length === 0;
      if (wechatRegistration?.registration === "station-native" && wechatRegistration.account_setup && needsDefaultWechat && !current.defaultProvisioning) {
        current.defaultProvisioning = true;
        try {
          await appSetupPost("/api/apps/wechat/connections", "00000000000000000000000000000001");
          const refreshed = await request("/api/apps/wechat/connections");
          connectionMap.set("wechat", appRows(refreshed, "items"));
        } catch (error) {
          if (!appSessionExpired([{ status: "rejected", reason: error }])) appFeedback("默认 desktop 连接暂时无法准备，请稍后刷新。", true);
        } finally {
          current.defaultProvisioning = false;
        }
      }
      const nativeAccounts = connectionMap.get("wechat") && registered.some((app) => app.id === "wechat" && app.registration === "station-native")
        ? connectionMap.get("wechat") : [];
      const statuses = await Promise.allSettled(nativeAccounts.map((account) => request(`/api/apps/wechat/connections/${encodeURIComponent(account.id)}`)));
      if (current !== apps || appSessionExpired(statuses)) return;
      const hasBilibili = registered?.some((app) => app.id === "bilibili");
      let bilibili = null;
      let authorization = null;
      let bilibiliPower = null;
      // Douyin activity is loaded only when the owner opens its application
      // detail and selects a record tab. A catalogue refresh never reads it.
      if (hasBilibili) {
        const result = await Promise.allSettled([
          request("/api/local/apps/bilibili/public"),
          request("/api/local/apps/bilibili/publication-authorization"),
          request("/api/local/apps/bilibili/power"),
          loadBilibiliWork(current, current.bilibiliWork.cursors)
        ]);
        if (current !== apps || appSessionExpired(result)) return;
        bilibili = result[0];
        authorization = result[1];
        bilibiliPower = result[2];
      }
      current.catalog = appRows(result[0], "applications");
      current.registered = registered;
      if (!current.bilibiliPower.applying) {
        const incoming = bilibiliPower?.status === "fulfilled" ? bilibiliPower.value : null;
        if (typeof incoming?.enabled === "boolean" && incoming.revision >= (current.bilibiliPower.value?.revision ?? 0)) {
          current.bilibiliPower.value = incoming;
        } else if (!hasBilibili || !current.bilibiliPower.value) {
          current.bilibiliPower.value = null;
        }
      }
      current.connections = connectionMap;
      current.accountStatuses = new Map(nativeAccounts.map((account, index) => {
        const entry = statuses[index];
        const details = entry.status === "fulfilled" ? entry.value.connection : null;
        return [account.id, details?.id === account.id ? details : null];
      }));
      // 应用开关在站端，不在连接上。随目录一起读，卡片才能说出「已停用」。
      if (wechatRegistration?.registration === "station-native") {
        const power = await Promise.allSettled([request("/api/local/apps/wechat/power")]);
        if (current !== apps || appSessionExpired(power)) return;
        const value = power[0].status === "fulfilled" ? power[0].value : null;
        current.power.value = typeof value?.enabled === "boolean" ? value : null;
        current.power.loaded = true;
      } else {
        current.power.value = null;
        current.power.loaded = false;
      }
      if (bilibili?.status === "fulfilled") {
        const value = bilibili.value;
        current.bilibiliPublic = value;
        current.bilibiliError = "";
        if (!current.bilibiliDraft || !current.bilibiliDraft.dirty) current.bilibiliDraft = bilibiliDraftFrom(value);
      } else if (hasBilibili) {
        current.bilibiliPublic = null;
        current.bilibiliError = bilibili?.reason?.message || "公开读取设置暂不可读。";
      } else {
        current.bilibiliPublic = null;
        current.bilibiliDraft = null;
        current.bilibiliError = "";
      }
      if (authorization?.status === "fulfilled") {
        const value = authorization.value;
        current.bilibiliAuthorization = validPublicationAuthorization(value) ? value : null;
        current.bilibiliAuthorizationError = current.bilibiliAuthorization ? "" : "发布授权状态返回格式无效，请刷新后重试。";
      } else if (hasBilibili) {
        current.bilibiliAuthorization = null;
        current.bilibiliAuthorizationError = authorization?.reason?.message || "发布授权状态暂不可读。";
      } else {
        current.bilibiliAuthorization = null;
        current.bilibiliAuthorizationError = "";
      }
    } finally {
      if (current === apps) {
        current.loading = false;
        renderApps();
        if (activeView === "apps") void loadDouyinWebLogin(current);
      }
    }
  }

  const publicationStates = {
    draft: ["草稿", "成品已登记，等待提交。"],
    accepted: ["已受理", "平台已返回作品回执，可继续查询是否公开。"],
    published: ["已公开", "平台已确认作品可公开浏览。"],
    cancelled: ["已停止", "此任务的后续操作已停止。"],
    failed: ["未完成", "本次发布未完成。"],
    awaiting_receipt: ["待核对", "查询原任务以查看最新状态。"],
  };
  const publicationStages = {
	opening_creator: ["正在打开创作者中心", "正在准备账号页面。"],
	selecting_file: ["正在选择成品", "正在将已核对的成品交给上传页面。"],
	editing: ["正在填写作品信息", "正在填写标题、简介和可见范围。"],
	verifying_form: ["正在核对发布设置", "等待视频预览和指定可见范围准备完成。"],
    initializing: ["等待上传凭证", "等待确认原上传是否已初始化。"],
    uploading: ["分片上传", "已确认的分片会保留。"],
    merging: ["等待合并回执", "全部分片已确认，合并结果待核对。"],
    merged: ["上传已合并", "可从原上传继续投稿。"],
    posting: ["投稿结果待核对", "平台尚未返回原投稿的稿件编号。"],
    part_pending: ["分片结果待核对", "有一个分片没有回执，后续上传已暂停。"],
  };
  const publicationActions = { review: "审核作品", resume: "继续任务", status: "查询状态", cancel: "停止后续" };
  const publicationReview = window.createPublicationReview({ request, onChange: (updated) => {
    const app = updated.target?.app_id;
    if (app) return loadPublicationWork(apps, app, publicationWork(apps, app).cursors);
  } });
  $("#chat-publication-review").addEventListener("click", () => void publicationReview.list());
  function publicationStatus(task) {
    if (task.state === "failed" && task.progress?.stage === "rejected") return ["未提交成功", "本次发布已被拒绝。"];
    const normal = publicationStates[task.state] || publicationStates.awaiting_receipt;
	const creatorIssues = {
	  creator_login_required: "创作者中心需要重新登录，请在抖音工作台打开登录窗口。",
	  creator_profile_busy: "专属登录窗口仍在使用，关闭并确认保存后可继续原任务。",
	  creator_controls_unavailable: "创作者页面未准备好，或网页控件发生变化；尚未确认提交。",
	  creator_upload_incomplete: "视频上传尚未完成，或页面已清除所选文件。",
	  creator_visibility_unconfirmed: "网页未确认作品可见范围，未继续发布。",
	  creator_caption_unconfirmed: "网页未确认填写的标题或简介，未继续发布。",
	  creator_result_unknown: "提交结果尚未确认，只查询原任务，避免重复发布。",
	  creator_browser_unavailable: "专属浏览器暂不可用，原任务已保留。",
	  creator_timeout: "创作者页面处理超时，原任务和已完成进度保留。",
	  creator_cancelled: "本次操作已中断，请先核对原任务。",
	  creator_failed: "创作者页面处理失败，原任务已保留。",
	};
	if (task.state === "awaiting_receipt" && creatorIssues[task.progress?.error_code]) return ["等待继续", creatorIssues[task.progress.error_code]];
    if (task.state !== "awaiting_receipt") return normal;
    if (task.cancel_requested) return ["已要求停止", "已请求停止后续操作，原投稿结果仍待核对。"];
    return publicationStages[task.progress?.stage] || normal;
  }
  function publicationAuthorizationSummary(authorization) {
    if (authorization?.refresh_pending) return ["续期结果未确认", "重新网页授权后可恢复投稿。"];
    const states = {
      unconfigured: ["尚未登记发布授权", "登记开放平台凭据后，宿主会向 B 站核对账号。"],
      legacy: ["旧版发布授权待升级", "请先用现有凭据核验账号，再更换令牌。"],
      ready: ["发布授权已登记", "账号已核验，可更新同一应用和账号的令牌。"],
      disabled: ["发布授权已停用", "仍可查看已有任务。重新启用时会核验账号。"],
      expired: ["发布授权已过期", "请登记同一账号的有效凭据。"],
    };
    return states[authorization?.state] || ["发布授权暂不可读", "刷新应用状态后重查。"];
  }
  function validPublicationAuthorization(value) {
    return value && typeof value.revision === "string" && ["unconfigured", "legacy", "ready", "disabled", "expired"].includes(value.state) &&
      typeof value.verified === "boolean" && typeof value.enabled === "boolean";
  }
  function bilibiliAuthorizeURL(value) {
    if (typeof value !== "string") return "";
    try {
      const url = new URL(value);
      return url.origin === "https://account.bilibili.com" && !url.username && !url.password && !url.hash &&
        url.pathname === "/pc/account-pc/auth/oauth" ? url.href : "";
    } catch (_) { return ""; }
  }
  function publicationOAuthNote(authorization) {
    if (authorization?.refresh_available) return "当前授权有效，可按需手动续期。";
    return "填写开放平台已登记的回调地址，并在 B 站勾选账号查询和视频投稿权限。";
  }
  function bilibiliOAuthForm(current) {
    const authorization = current.bilibiliAuthorization;
    const flow = current.bilibiliOAuth;
    const panel = appElement("details", "", "publication-oauth");
    panel.append(appElement("summary", "网页授权"));
    const form = appElement("form", "", "publication-oauth-form");
    const note = appElement("p", publicationOAuthNote(authorization), "publication-authorization-note");
    const clientID = document.createElement("input");
    clientID.name = "client_id"; clientID.autocomplete = "off"; clientID.required = true; clientID.placeholder = "B 站 Client ID"; clientID.setAttribute("aria-label", "OAuth Client ID");
    const appSecret = document.createElement("input");
    appSecret.name = "app_secret"; appSecret.type = "password"; appSecret.autocomplete = "new-password"; appSecret.required = true; appSecret.placeholder = "App Secret"; appSecret.setAttribute("aria-label", "OAuth App Secret");
    const redirectURI = document.createElement("input");
    redirectURI.name = "redirect_uri"; redirectURI.type = "url"; redirectURI.autocomplete = "off"; redirectURI.required = true; redirectURI.placeholder = "https://…/callback"; redirectURI.setAttribute("aria-label", "回调地址");
    const enabled = document.createElement("input");
    enabled.type = "checkbox"; enabled.name = "enabled"; enabled.checked = Boolean(authorization?.enabled);
    const enabledLabel = appElement("label", "", "switch-row");
    enabledLabel.append(enabled, appElement("span", "完成授权后启用发布授权"));
    const begin = appElement("button", flow.saving ? "正在生成…" : "生成授权链接", "button compact secondary");
    begin.type = "submit"; begin.disabled = !authorization || flow.saving;
    const actions = appElement("div", "", "app-worker-actions"); actions.append(begin);
    for (const [field, label] of [[clientID, "Client ID"], [appSecret, "App Secret"], [redirectURI, "回调地址"]]) {
      field.id = `bilibili-oauth-${field.name}`;
      const labelNode = appElement("label", label); labelNode.htmlFor = field.id; form.append(labelNode, field);
    }
    form.append(note, enabledLabel, actions);
    const callback = document.createElement("input");
    callback.type = "url"; callback.autocomplete = "off"; callback.required = true; callback.placeholder = "粘贴浏览器返回的完整回调地址"; callback.setAttribute("aria-label", "完整回调地址");
    const complete = appElement("button", "完成网页授权", "button compact primary"); complete.type = "button";
    const callbackActions = appElement("div", "", "app-worker-actions"); callbackActions.append(complete);
    const callbackBlock = appElement("div", "", "publication-oauth-callback");
    const link = appElement("a", "在浏览器中打开 B 站授权", "button compact quiet");
    link.target = "_blank"; link.rel = "noopener noreferrer";
    const copy = appElement("button", "复制授权链接", "button compact quiet"); copy.type = "button";
    copy.addEventListener("click", async () => {
      try { await navigator.clipboard.writeText(flow.authorizeURL); appFeedback("授权链接已复制，可粘贴到浏览器打开。"); }
      catch (_) { appFeedback("无法自动复制，请使用上方链接或手动复制。", true); }
    });
    const expiration = appElement("p", "", "publication-reference");
    const showCallback = () => {
      callbackBlock.hidden = !flow.authorizeURL;
      callback.disabled = callbackBlock.hidden;
      if (!flow.authorizeURL) return;
      link.href = flow.authorizeURL;
      expiration.textContent = `授权链接有效至：${new Date(flow.expiresAt).toLocaleString()}`;
    };
    callbackBlock.append(appElement("p", "在浏览器完成授权后，把地址栏中的完整回跳地址粘贴到这里。"), expiration, link, copy, callback, callbackActions);
    showCallback();
    form.append(callbackBlock);
    panel.append(form);
    form.addEventListener("submit", async (event) => {
      event.preventDefault();
      if (!authorization || current !== apps || flow.saving) return;
      const credentials = { client_id: clientID.value, app_secret: appSecret.value, redirect_uri: redirectURI.value, enabled: enabled.checked };
      clientID.value = appSecret.value = redirectURI.value = "";
      flow.authorizeURL = flow.expiresAt = callback.value = "";
      showCallback();
      flow.saving = true; begin.disabled = true;
      try {
        const value = await request("/api/local/apps/bilibili/publication-oauth", { method: "POST", body: JSON.stringify({ action: "begin", revision: authorization.revision, ...credentials }) });
        if (current !== apps) return;
        const authorizeURL = bilibiliAuthorizeURL(value.authorize_url);
        if (!authorizeURL || !Number.isFinite(Date.parse(value.expires_at))) throw new Error("授权链接返回格式无效，请重新生成。");
        flow.authorizeURL = authorizeURL; flow.expiresAt = value.expires_at;
        showCallback();
        callback.focus();
      } catch (error) { if (current === apps && !appSessionExpired([{ status: "rejected", reason: error }])) { current.bilibiliAuthorizationError = error.message; appFeedback(error.message, true); } }
      finally { flow.saving = false; begin.disabled = false; }
    });
    complete.addEventListener("click", async () => {
      if (!flow.authorizeURL || current !== apps || flow.saving || !callback.reportValidity()) return;
      const callbackURL = callback.value; callback.value = ""; flow.saving = true; complete.disabled = true;
      try {
        const value = await request("/api/local/apps/bilibili/publication-oauth", { method: "POST", body: JSON.stringify({ action: "complete", callback_url: callbackURL }) });
        if (current !== apps) return;
        if (!validPublicationAuthorization(value)) throw new Error("发布授权状态返回格式无效，请刷新后重试。");
        current.bilibiliAuthorization = value; flow.authorizeURL = flow.expiresAt = ""; flow.saving = false;
        appFeedback(value.enabled ? "网页授权已完成并启用。" : "网页授权已完成，但目前未启用。"); await loadApps();
      } catch (error) { if (current === apps && !appSessionExpired([{ status: "rejected", reason: error }])) { current.bilibiliAuthorizationError = error.message; appFeedback(error.message, true); } }
      finally { callback.value = ""; flow.saving = false; complete.disabled = false; }
    });
    callback.addEventListener("keydown", (event) => {
      if (event.key === "Enter") { event.preventDefault(); complete.click(); }
    });
    return panel;
  }
  function publicationRefreshButton(current, authorization) {
    if (!authorization?.refresh_available || authorization.refresh_pending) return null;
    const button = appElement("button", current.bilibiliAuthorizationSaving ? "正在续期…" : "手动续期", "button compact quiet"); button.type = "button"; button.disabled = current.loading || current.bilibiliAuthorizationSaving;
    button.addEventListener("click", async () => {
      if (current !== apps || current.loading || current.bilibiliAuthorizationSaving) return;
      current.bilibiliAuthorizationSaving = true; updatePublicationRow(current);
      try {
        const value = await request("/api/local/apps/bilibili/publication-oauth", { method: "POST", body: JSON.stringify({ action: "refresh", revision: authorization.revision }) });
        if (!validPublicationAuthorization(value)) throw new Error("发布授权状态返回格式无效，请刷新后重试。");
        current.bilibiliAuthorization = value; appFeedback(value.refresh_pending ? "续期不可用，需要重新网页授权。" : "发布授权已手动续期。"); await loadApps();
      } catch (error) {
        if (current === apps && !appSessionExpired([{ status: "rejected", reason: error }])) {
          appFeedback(error.message, true);
          await loadApps();
        }
      }
      finally { current.bilibiliAuthorizationSaving = false; if (current === apps) updatePublicationRow(current); }
    });
    return button;
  }
  function bilibiliAuthorizationForm(current) {
    const authorization = current.bilibiliAuthorization;
    const panel = appElement("details", "", "publication-authorization");
    panel.open = false;
    const summary = appElement("summary", "登记发布授权");
    panel.append(summary);
    const form = appElement("form", "", "publication-authorization-form");
    const intro = appElement("p", "账号核验需要 USER_INFO 授权。视频投稿另需 B 站批准 ARC_BASE 权限。", "publication-authorization-note");
    const clientID = document.createElement("input");
    clientID.name = "client_id";
    clientID.autocomplete = "off";
    clientID.required = true;
    clientID.placeholder = "B 站 Client ID";
    clientID.setAttribute("aria-label", "Client ID");
    const appSecret = document.createElement("input");
    appSecret.name = "app_secret";
    appSecret.type = "password";
    appSecret.autocomplete = "new-password";
    appSecret.required = true;
    appSecret.placeholder = "App Secret";
    appSecret.setAttribute("aria-label", "App Secret");
    const accessToken = document.createElement("input");
    accessToken.name = "access_token";
    accessToken.type = "password";
    accessToken.autocomplete = "new-password";
    accessToken.required = true;
    accessToken.placeholder = "Access Token";
    accessToken.setAttribute("aria-label", "Access Token");
    const expiresAt = document.createElement("input");
    expiresAt.name = "expires_at";
    expiresAt.type = "datetime-local";
    expiresAt.required = true;
    expiresAt.setAttribute("aria-label", "凭据到期时间");
    const enabled = document.createElement("input");
    enabled.type = "checkbox";
    enabled.name = "enabled";
    enabled.checked = Boolean(authorization?.enabled);
    const enabledLabel = appElement("label", "", "switch-row");
    enabledLabel.append(enabled, appElement("span", "完成核验后启用发布授权"));
    const actions = appElement("div", "", "app-worker-actions");
    const verify = appElement("button", current.bilibiliAuthorizationSaving ? "正在核验…" : "核验并登记", "button compact secondary");
    verify.type = "submit";
    verify.disabled = !authorization || current.bilibiliAuthorizationSaving;
    const reset = appElement("button", "清空输入", "button compact quiet");
    reset.type = "reset";
    reset.disabled = current.bilibiliAuthorizationSaving;
    actions.append(verify, reset);
    const fields = [[clientID, "Client ID"], [appSecret, "App Secret"], [accessToken, "Access Token"], [expiresAt, "凭据到期时间（本地时间）"]];
    form.append(intro);
    for (const [field, label] of fields) {
      field.id = `bilibili-publication-${field.name}`;
      const labelNode = appElement("label", label);
      labelNode.htmlFor = field.id;
      form.append(labelNode, field);
    }
    form.append(enabledLabel, actions);
    form.addEventListener("reset", () => { window.setTimeout(() => { clientID.value = appSecret.value = accessToken.value = expiresAt.value = ""; }, 0); });
    form.addEventListener("submit", async (event) => {
      event.preventDefault();
      if (!authorization || current !== apps || current.bilibiliAuthorizationSaving) return;
      const expires = new Date(expiresAt.value);
      if (!Number.isFinite(expires.getTime())) { appFeedback("请填写有效的凭据到期时间。", true); return; }
      const credentials = { client_id: clientID.value, app_secret: appSecret.value, access_token: accessToken.value };
      // Do not leave credentials in a visible control while the request is pending.
      clientID.value = appSecret.value = accessToken.value = expiresAt.value = "";
      current.bilibiliAuthorizationSaving = true;
      current.bilibiliAuthorizationError = "";
      verify.disabled = reset.disabled = true;
      try {
        const value = await request("/api/local/apps/bilibili/publication-authorization", { method: "POST", body: JSON.stringify({ action: "verify", revision: authorization.revision, ...credentials, expires_at: expires.toISOString(), enabled: enabled.checked }) });
        if (current !== apps) return;
        if (!validPublicationAuthorization(value)) throw new Error("发布授权状态返回格式无效，请刷新后重试。");
        current.bilibiliAuthorization = value;
        clientID.value = appSecret.value = accessToken.value = expiresAt.value = "";
        appFeedback(value.enabled ? "发布授权已核验并登记。" : "发布授权已核验，但目前未启用。");
        await loadApps();
      } catch (error) {
        if (current !== apps || appSessionExpired([{ status: "rejected", reason: error }])) return;
        current.bilibiliAuthorizationError = error.message;
        appFeedback(error.message, true);
      } finally {
        clientID.value = appSecret.value = accessToken.value = expiresAt.value = "";
        current.bilibiliAuthorizationSaving = false;
        verify.disabled = reset.disabled = false;
        if (current === apps) updatePublicationRow(current);
      }
    });
    panel.append(form);
    return panel;
  }
  function publicationDisableButton(current, authorization) {
    if (!authorization || !authorization.enabled) return null;
    const button = appElement("button", current.bilibiliAuthorizationSaving ? "正在停用…" : "停用发布授权", "button compact quiet");
    button.type = "button";
    button.disabled = current.bilibiliAuthorizationSaving;
    button.addEventListener("click", async () => {
      if (current !== apps || current.bilibiliAuthorizationSaving) return;
      current.bilibiliAuthorizationSaving = true;
      updatePublicationRow(current);
      try {
        const value = await request("/api/local/apps/bilibili/publication-authorization", { method: "POST", body: JSON.stringify({ action: "disable", revision: authorization.revision }) });
        if (current !== apps) return;
        if (!validPublicationAuthorization(value)) throw new Error("发布授权状态返回格式无效，请刷新后重试。");
        current.bilibiliAuthorization = value;
        appFeedback("发布授权已停用。");
        await loadApps();
      } catch (error) {
        if (current !== apps || appSessionExpired([{ status: "rejected", reason: error }])) return;
        current.bilibiliAuthorizationError = error.message;
        appFeedback(error.message, true);
      } finally {
        current.bilibiliAuthorizationSaving = false;
        if (current === apps) updatePublicationRow(current);
      }
    });
    return button;
  }
  function bilibiliPublicationRow(current) {
    if (!current.registered?.some((item) => item.id === "bilibili")) return null;
    const work = current.bilibiliWork;
    const authorization = current.bilibiliAuthorization;
    const [title, note] = publicationAuthorizationSummary(authorization);
    const row = appElement("section", "", "app-layer publication-layer");
    row.id = "bilibili-publication";
    row.setAttribute("aria-labelledby", "bilibili-publication-heading");
    row.setAttribute("aria-busy", String(work.reading));
    const heading = appElement("h5", "创作发布");
    heading.id = "bilibili-publication-heading";
    const detail = appElement("div", "", "publication-detail");
    detail.append(appElement("strong", title), appElement("p", note));
    if (authorization?.expires_at) {
      const expiry = new Date(authorization.expires_at);
      if (Number.isFinite(expiry.getTime())) detail.append(appElement("p", `凭据到期：${expiry.toLocaleString()}`, "publication-reference"));
    }
    if (current.bilibiliAuthorizationError) detail.append(appElement("p", current.bilibiliAuthorizationError, "publication-feedback is-warn"));
    if (authorization?.refresh_pending) detail.append(appElement("p", "登录状态需要重新网页授权；不会自动重试刷新。", "publication-feedback is-warn"));
    detail.append(bilibiliOAuthForm(current));
    detail.append(bilibiliAuthorizationForm(current));
    const refresh = publicationRefreshButton(current, authorization);
    if (refresh) detail.append(refresh);
    const disable = publicationDisableButton(current, authorization);
    if (disable) detail.append(disable);
    detail.append(publicationTasksPanel(current, "bilibili", "B 站"));
    row.append(heading, detail);
    return row;
  }
  function douyinPublicationRow(current, section = "") {
    if (!current.registered?.some((item) => item.id === "douyin") && !douyinIsDetached(current)) return null;
    const tab = current.douyinActivityTab === "interactions" ? "interactions" : "publications";
    const work = tab === "interactions" ? current.douyinInteractions : current.douyinWork;
    const row = appElement("section", "", "app-layer publication-layer");
    row.id = "douyin-publication";
    row.setAttribute("aria-labelledby", "douyin-publication-heading");
    row.setAttribute("aria-busy", String(work.reading));
    const heading = appElement("h5", tab === "interactions" ? "互动记录" : "发布记录");
    heading.id = "douyin-publication-heading";
    const detail = appElement("div", "", "publication-detail");
    const tabs = appElement("div", "", "publication-actions douyin-activity-tabs");
    for (const [id, label] of [["publications", "发布记录"], ["interactions", "互动记录"]]) {
      const button = appElement("button", label, `button compact ${tab === id ? "primary" : "quiet"}`);
      button.type = "button";
      button.dataset.activityTab = id;
      button.setAttribute("aria-pressed", String(tab === id));
      button.addEventListener("click", () => {
        if (current !== apps || current.douyinActivityTab === id) return;
        if (current.douyinActivityTab === "interactions") stopDouyinInteractionWork(current);
        current.douyinActivityTab = id;
        updatePublicationRow(current, "douyin");
        if (id === "interactions") void loadDouyinInteractionWork(current, current.douyinInteractions.cursors);
        else void loadPublicationWork(current, "douyin", current.douyinWork.cursors);
      });
      tabs.append(button);
    }
    if (!section) detail.append(tabs);
    detail.append(tab === "interactions" ? douyinInteractionTasksPanel(current) : publicationTasksPanel(current, "douyin", "抖音"));
    row.append(heading, detail);
    return row;
  }

  const interactionStates = {
    pending: ["待处理", "等待按原任务提交。"],
    unknown: ["待核对", "平台结果尚未确认；请查询原任务，避免重复操作。"],
    in_progress: ["进行中", "正在处理原互动任务。"],
    applied: ["已完成", "已记录本次互动结果。"],
    failed: ["未完成", "本次互动未完成。"],
    cancelled: ["已停止", "后续互动已停止。"],
  };
  const interactionActions = { submit: "开始互动", resume: "继续任务", status: "查询状态", cancel: "停止后续" };
  function interactionDiagnostic(code) {
    const known = {
      login_required: "抖音网页登录状态需要重新确认，尚未继续互动。",
      profile_busy: "专属网页登录资料仍在使用，尚未继续互动。",
      operation_timeout: "互动页面处理超时，原任务保留待核对。",
      operation_cancelled: "互动页面操作已中断，原任务保留待核对。",
      like_control_unavailable: "点赞控件暂不可用，原任务保留待核对。",
      like_state_unavailable: "无法核对当前点赞状态，原任务保留待核对。",
      reply_parent_unavailable: "无法核对原评论，尚未继续回复。",
      reply_editor_unavailable: "未找到可用的评论回复输入框，尚未继续回复。",
      reply_submit_unavailable: "未找到可用的评论回复提交控件，尚未继续回复。",
      receipt_not_found: "尚未找到平台结果，请查询原任务。",
      receipt_unknown: "平台结果尚未确认，请查询原任务。",
      reply_cooldown: "账号回复间隔尚未结束，本任务未发送。",
      reply_pacing_unavailable: "账号回复间隔无法核对，本任务未发送。",
      platform_rate_limited: "页面提示操作频繁。已提交的任务只核对回执。",
      not_submitted: "互动尚未提交，原任务可继续处理。",
      platform_rejected: "平台没有接受这次互动，原任务保留。",
      authorization_changed: "互动许可或来源资料已变化，未继续操作。",
      browser_unavailable: "浏览器暂不可用，原任务保留。",
      controls_unavailable: "抖音页面控件暂不可用，尚未确认执行。",
      operation_unavailable: "这次互动暂时无法执行，原任务保留。",
      interaction_failed: "这次互动未完成，原任务保留。",
      interaction_cancelled: "这次互动已停止，仍可查询原任务。",
      interaction_rejected: "平台没有接受这次互动，原任务保留。",
      interaction_unknown: "结果尚未确认，请查询原任务。",
      comment_changed: "原评论已变化，未继续回复。",
      comment_unavailable: "无法核对原评论，未继续回复。",
    };
    if (typeof code === "string" && known[code]) return known[code];
    const limit = typeof code === "string" ? /^reply_text_limit_([1-9][0-9]*)$/.exec(code) : null;
    if (limit) return `回复文字超过当前允许的 ${limit[1]} 字，尚未提交。`;
    return code ? "这次互动需要核对原任务。" : "";
  }
  function interactionStatus(task) {
    const normal = interactionStates[task.state] || interactionStates.unknown;
    if (task.cancel_requested && task.state !== "cancelled" && task.state !== "applied" && task.state !== "failed") {
      return ["正在停止", task.state === "unknown" ? "已请求停止，但平台结果仍待核对。" : "已请求停止后续操作。"];
    }
    const diagnostic = interactionDiagnostic(task.diagnostic);
    const retryAt = task.next_attempt_at && new Date(task.next_attempt_at);
    if (diagnostic && retryAt && Number.isFinite(retryAt.getTime()) &&
        ["reply_cooldown", "platform_rate_limited"].includes(task.diagnostic)) {
      const label = task.diagnostic === "reply_cooldown" ? "等待回复间隔" : "平台限频";
      return [label, diagnostic + " 新回复最早可在 " + retryAt.toLocaleString() + " 提交。"];
    }
    if (task.cancel_requested && task.state === "applied") {
      return [normal[0], `${diagnostic || normal[1]} 停止请求未撤回这次已核对的操作。`];
    }
    if (task.cancel_requested && task.state === "failed") {
      return [normal[0], `${diagnostic || normal[1]} 停止请求不会撤回此前已发生的操作。`];
    }
    return diagnostic ? [normal[0], diagnostic] : normal;
  }
  function interactionKind(task) {
    if (task.kind === "reply_comment") return "回复评论";
    if (task.kind === "like") {
      if (task.desired === true) return "点赞";
      if (task.desired === false) return "取消点赞";
      return "点赞状态调整";
    }
    return "互动";
  }
  function douyinInteractionTasksPanel(current) {
    return publicationTasksPanel(current, "douyin", "抖音", {
      work: current.douyinInteractions,
      empty: "暂无抖音互动记录。",
      listLabel: "抖音互动记录",
      taskRow: (task) => douyinInteractionTaskRow(current, task),
      load: (cursors) => loadDouyinInteractionWork(current, cursors),
    });
  }
  function douyinIsDetached(current) {
    return current.douyinWebLogin.value?.detached ?? current.catalog?.some((item) => item.id === "douyin" && item.detached) ?? false;
  }
  function publicationTasksPanel(current, appID, label, options = {}) {
    const work = options.work || publicationWork(current, appID);
    const load = options.load || ((cursors) => loadPublicationWork(current, appID, cursors));
    const taskRow = options.taskRow || ((task) => publicationTaskRow(current, task, appID));
    const empty = options.empty || `暂无${label}发布任务。`;
    const listLabel = options.listLabel || `${label}发布任务`;
    const taskPanel = appElement("div", "", "publication-tasks");
    const feedback = appElement("p", work.error || work.notice, work.error || work.actionError ? "publication-feedback is-warn" : "sr-only");
    feedback.setAttribute("role", "status");
    taskPanel.append(feedback);
    const items = work.page?.items || [];
    if (items.length) {
      const list = appElement("ul", "", "publication-list");
      list.setAttribute("aria-label", listLabel);
      for (const task of items) list.append(taskRow(task));
      taskPanel.append(list);
    } else if (!work.error) {
      taskPanel.append(appElement("p", work.reading ? "正在读取记录…" : empty, "publication-empty"));
    }
    if (work.page?.has_more || work.cursors.length > 1) {
      const pages = appElement("div", "", "publication-pages");
      const previous = appElement("button", "上一页", "button compact quiet");
      const next = appElement("button", "下一页", "button compact quiet");
      previous.type = next.type = "button";
      previous.dataset.page = "previous";
      next.dataset.page = "next";
      previous.disabled = work.reading || work.cursors.length === 1;
      next.disabled = work.reading || !work.page?.has_more;
      previous.addEventListener("click", () => load(work.cursors.slice(0, -1)));
      next.addEventListener("click", () => load([...work.cursors, work.page.next]));
      pages.append(previous, appElement("span", `第 ${work.cursors.length} 页`), next);
      taskPanel.append(pages);
    }
    return taskPanel;
  }
  function publicationWork(current, appID) { return appID === "douyin" ? current.douyinWork : current.bilibiliWork; }
  function publicationTaskRow(current, task, appID = "bilibili") {
    const row = appElement("li", "", "publication-task");
    row.dataset.job = task.job_id;
    row.tabIndex = -1;
    const details = appElement("div", "", "publication-task-detail");
    const summary = appElement("div", "", "publication-task-summary");
    const [title, note] = publicationStatus(task);
    const badge = appElement("strong", title, "publication-status");
    badge.dataset.state = task.state;
    const identifier = appElement("span", task.remote_id || `任务 ${task.job_id.slice(0, 10)}`, "publication-reference");
    identifier.title = task.job_id;
    summary.append(badge, identifier);
    if (task.updated_at) {
      const value = new Date(task.updated_at);
      if (Number.isFinite(value.getTime())) {
        const time = appElement("time", value.toLocaleString(), "publication-reference");
        time.dateTime = task.updated_at;
        summary.append(time);
      }
    }
    details.append(summary);
    const progress = task.progress;
    if (Number.isSafeInteger(progress?.total_parts) && progress.total_parts > 0 &&
      Number.isSafeInteger(progress.confirmed_parts) && progress.confirmed_parts >= 0 &&
      progress.confirmed_parts <= progress.total_parts) {
      const meter = appElement("progress", "", "publication-meter");
      meter.max = progress.total_parts;
      meter.value = progress.confirmed_parts;
      const caption = `已确认 ${meter.value} / ${meter.max} 段`;
      meter.setAttribute("aria-label", caption);
      const line = appElement("div", "", "publication-progress");
      line.append(meter, appElement("span", caption));
      details.append(line);
    }
    const pending = publicationWork(current, appID).pending.get(task.job_id);
    const pendingLabel = pending?.has("cancel") ? "正在登记停止…" : "正在处理原任务…";
    details.append(appElement("p", pending?.size ? pendingLabel : note));
    if (appID === "douyin") details.append(douyinPublicationReview(task));
    const buttons = appElement("div", "", "publication-actions");
    const available = Array.isArray(task.available_actions) ? task.available_actions : [];
    for (const [action, label] of Object.entries(publicationActions)) {
      if (!available.includes(action)) continue;
      if (appID === "douyin" && douyinIsDetached(current) && action !== "cancel") continue;
      if (action === "resume" && task.progress?.stage === "part_pending") continue;
      const button = appElement("button", label, `button compact ${action === "review" ? "primary" : "quiet"}`);
      button.type = "button";
      button.dataset.action = action;
      // Cancellation remains possible while an upload request is running.
      button.disabled = Boolean(pending?.has(action) || (pending?.size && action !== "cancel"));
      button.addEventListener("click", () => action === "review" ? publicationReview.open(appID, task.job_id) : applyPublicationAction(current, task, action, appID));
      buttons.append(button);
    }
    if (appID === "bilibili" && available.includes("reconcile") && task.state === "awaiting_receipt" && task.progress?.stage === "posting" && !task.remote_id) {
      details.append(publicationReconciliation(current.bilibiliWork, task));
    }
    row.append(details, buttons);
    return row;
  }
  function douyinPublicationReview(task) {
    const review = appElement("details", "", "douyin-publication-review");
    review.append(appElement("summary", "查看发布内容"));
    const content = appElement("div", "", "douyin-publication-review-content");
    review.append(content);
    let loading = false;
    let loaded = false;
    let previewVideo = null;
    review.addEventListener("toggle", async () => {
      if (!review.open) { previewVideo?.pause(); return; }
      if (loading || loaded) return;
      loading = true;
      content.replaceChildren(appElement("p", "正在读取原任务内容…"));
      try {
        const value = await request(`/api/local/apps/douyin/publications/review?job_id=${encodeURIComponent(task.job_id)}`);
        if (value?.task?.job_id !== task.job_id || typeof value.title !== "string" ||
            typeof value.body !== "string" || !Array.isArray(value.artifacts) || value.artifacts.length !== 1) {
          throw new Error("原任务内容返回格式无效，请稍后重试。");
        }
        content.replaceChildren();
        const facts = appElement("dl", "", "douyin-publication-review-facts");
        for (const [label, text] of [
          ["标题", value.title || "（未填写）"],
          ["文案", value.body || "（未填写）"],
          ["可见范围", value.visibility === "private" ? "仅自己可见" : value.visibility === "public" ? "公开" : value.visibility === "friends" ? "朋友可见" : "未识别"],
        ]) {
          facts.append(appElement("dt", label), appElement("dd", text));
        }
        content.append(facts);
        const previewLabel = appElement("strong", "视频预览（手动播放）");
        const preview = document.createElement("video");
        preview.className = "douyin-publication-review-video";
        preview.controls = true;
        preview.preload = "none";
        preview.setAttribute("aria-label", "原发布任务的视频预览");
        preview.src = `/api/local/apps/douyin/publications/review/video?job_id=${encodeURIComponent(task.job_id)}`;
        const previewFeedback = appElement("p", "播放前请核对标题、文案和可见范围。", "app-scope-note");
        preview.addEventListener("error", () => { previewFeedback.textContent = "视频预览不可用，请下载素材核对原文件。"; });
        previewVideo = preview;
        content.append(previewLabel, preview, previewFeedback);
        const media = appElement("ul", "", "douyin-publication-review-media");
        for (const artifact of value.artifacts) {
          if (typeof artifact?.id !== "string" || !/^[A-Za-z0-9-]{1,128}$/.test(artifact.id)) continue;
          const row = appElement("li", "", "");
          const size = Number.isSafeInteger(artifact.bytes) && artifact.bytes >= 0 ? `，${artifact.bytes} 字节` : "";
          row.append(appElement("span", `${artifact.name || "作品素材"}${size}（${artifact.id}）`));
          if (typeof artifact.sha256 === "string" && /^[a-f0-9]{64}$/.test(artifact.sha256)) {
            row.append(appElement("code", `SHA-256 ${artifact.sha256}`));
          }
          const link = appElement("a", "下载核对素材", "button compact quiet");
          link.href = `/api/local/artifacts/${encodeURIComponent(artifact.id)}/download`;
          link.setAttribute("aria-label", `下载核对${artifact.name || "作品素材"}`);
          row.append(link);
          media.append(row);
        }
        if (media.children.length) content.append(appElement("strong", "素材"), media);
        loaded = true;
      } catch (error) {
        content.replaceChildren(appElement("p", error.message || "原任务内容读取失败。", "publication-feedback is-warn"));
      } finally {
        loading = false;
      }
    });
    return review;
  }
  function douyinInteractionTaskRow(current, task) {
    const row = appElement("li", "", "publication-task");
    row.dataset.job = task.job_id;
    row.tabIndex = -1;
    const details = appElement("div", "", "publication-task-detail");
    const summary = appElement("div", "", "publication-task-summary");
    const [title, note] = interactionStatus(task);
    const badge = appElement("strong", title, "publication-status");
    badge.dataset.state = task.state === "applied" ? "published" : task.state === "unknown" ? "awaiting_receipt" : task.state;
    const kind = appElement("span", interactionKind(task), "publication-reference");
    const identifier = appElement("span", task.remote_id || `任务 ${String(task.job_id || "").slice(0, 10)}`, "publication-reference");
    identifier.title = task.job_id || "";
    summary.append(badge, kind, identifier);
    if (task.updated_at) {
      const value = new Date(task.updated_at);
      if (Number.isFinite(value.getTime())) {
        const time = appElement("time", value.toLocaleString(), "publication-reference");
        time.dateTime = task.updated_at;
        summary.append(time);
      }
    }
    details.append(summary, appElement("p", note));
    if (task.kind === "reply_comment") details.append(appElement("p", "原回复任务仅可查询或取消；通知关系核验完成前暂停提交与续办。", "publication-reference"));
    const pending = current.douyinInteractions.pending.get(task.job_id);
    if (pending?.size) details.append(appElement("p", pending.has("cancel") ? "正在登记停止…" : "正在处理原互动任务…", "publication-reference"));
    const buttons = appElement("div", "", "publication-actions");
    const available = Array.isArray(task.available_actions) ? task.available_actions : [];
    for (const [action, label] of Object.entries(interactionActions)) {
      if (!available.includes(action)) continue;
      if (task.kind === "reply_comment" && (action === "submit" || action === "resume")) continue;
      if (douyinIsDetached(current) && action !== "cancel") continue;
      const button = appElement("button", label, `button compact ${action === "submit" ? "primary" : "quiet"}`);
      button.type = "button";
      button.dataset.action = action;
      // Stopping remains usable while a previous submit/status request is in flight.
      button.disabled = Boolean(pending?.has(action) || (pending?.size && action !== "cancel"));
      button.addEventListener("click", () => { void applyDouyinInteractionAction(current, task, action); });
      buttons.append(button);
    }
    row.append(details, buttons);
    return row;
  }
  const publicationReconciliation = window.createPublicationReconciliation({
    request, appElement,
    isCurrent: work => work === apps.bilibiliWork,
    update: () => updatePublicationRow(apps),
    reload: work => loadBilibiliWork(apps, work.cursors),
    expired: error => appSessionExpired([{ status: "rejected", reason: error }])
  });
  function updatePublicationRow(current, appID = "bilibili") {
    if (current !== apps) return;
    const row = $(`#${appID}-publication`);
    if (!row) return;
    const active = document.activeElement;
    const focusedJob = row.contains(active) ? active.closest("[data-job]")?.dataset.job : "";
    const focusedAction = active?.dataset.action;
    const focusedPage = row.contains(active) ? active.dataset.page : "";
    let next = appID === "douyin" ? douyinPublicationRow(current, $("#app-configuration").open ? appConfiguration.section : "") : bilibiliPublicationRow(current);
    if (!next) return;
    if (appID === "bilibili" && row.querySelector(".publication-authorization[open], .publication-oauth[open]")) {
      // Refresh tasks without touching the open credential form.
      row.querySelector(".publication-tasks").replaceWith(next.querySelector(".publication-tasks"));
      row.setAttribute("aria-busy", next.getAttribute("aria-busy"));
      next = row;
    } else {
      row.replaceWith(next);
    }
    if (focusedJob) {
      const task = Array.from(next.querySelectorAll("[data-job]")).find((element) => element.dataset.job === focusedJob);
      const button = Array.from(task?.querySelectorAll("button:not(:disabled)") || []).find((element) => element.dataset.action === focusedAction);
      (button || task)?.focus({ preventScroll: true });
    } else if (focusedPage) {
      const buttons = Array.from(next.querySelectorAll("[data-page]"));
      const button = buttons.find((element) => element.dataset.page === focusedPage && !element.disabled);
      (button || buttons.find((element) => !element.disabled) || next.querySelector("[data-job]"))?.focus({ preventScroll: true });
    }
  }
  async function loadPublicationWork(current, appID, cursors) {
    const work = publicationWork(current, appID);
    const readID = ++work.readID;
    work.reading = true;
    work.error = "";
    updatePublicationRow(current, appID);
    try {
      const after = cursors.at(-1) || 0;
      const result = await request(`/api/local/publications?app_id=${encodeURIComponent(appID)}&limit=6&after=${after}`);
      if (current !== apps || readID !== work.readID) return;
      if (!Array.isArray(result.tasks?.items)) throw new Error("本机未返回发布任务列表。");
      work.page = result.tasks;
      work.cursors = cursors;
    } catch (error) {
      if (current !== apps || readID !== work.readID || appSessionExpired([{ status: "rejected", reason: error }])) return;
      work.error = error.message;
    } finally {
      if (current === apps && readID === work.readID) {
        work.reading = false;
        updatePublicationRow(current, appID);
      }
    }
  }
  async function loadDouyinInteractionWork(current, cursors) {
    const work = current?.douyinInteractions;
    if (!work || current !== apps || current.openID !== "douyin" || current.douyinActivityTab !== "interactions") return;
    const readID = ++work.readID;
    const epoch = work.epoch;
    work.reading = true;
    work.error = "";
    updatePublicationRow(current, "douyin");
    try {
      const after = cursors.at(-1) || 0;
      const result = await request(`/api/local/interactions?app_id=douyin&limit=6&after=${after}`);
      if (current !== apps || work.epoch !== epoch || readID !== work.readID || current.openID !== "douyin" || current.douyinActivityTab !== "interactions") return;
      if (!Array.isArray(result.tasks?.items)) throw new Error("本机未返回互动记录。");
      work.page = result.tasks;
      work.cursors = cursors;
    } catch (error) {
      // Only an active page may surface a permission failure. A closed/stale
      // detail response must not overwrite the next owner view or log out.
      if (current !== apps || work.epoch !== epoch || readID !== work.readID || current.openID !== "douyin" || current.douyinActivityTab !== "interactions" || appSessionExpired([{ status: "rejected", reason: error }])) return;
      work.error = error.message || "互动记录暂不可读。";
    } finally {
      if (current === apps && work.epoch === epoch && readID === work.readID && current.openID === "douyin" && current.douyinActivityTab === "interactions") {
        work.reading = false;
        updatePublicationRow(current, "douyin");
      }
    }
  }
  async function loadBilibiliWork(current, cursors) { return loadPublicationWork(current, "bilibili", cursors); }
  async function applyPublicationAction(current, task, action, appID = "bilibili") {
    if (current !== apps || !task.available_actions?.includes(action)) return;
    if (action === "resume" && task.progress?.stage === "part_pending") return;
    const work = publicationWork(current, appID);
    const pending = work.pending.get(task.job_id) || new Set();
    if (pending.has(action) || (pending.size && action !== "cancel")) return;
    pending.add(action);
    work.pending.set(task.job_id, pending);
    work.notice = "";
    work.actionError = false;
    updatePublicationRow(current, appID);
    try {
      const updated = await request("/api/local/publications", { method: "POST", body: JSON.stringify({ action, job_id: task.job_id }) });
      if (current === apps && updated.job_id === task.job_id) work.notice = publicationStatus(updated)[1];
    } catch (error) {
      if (current !== apps || appSessionExpired([{ status: "rejected", reason: error }])) return;
      work.notice = error.message;
      work.actionError = true;
    } finally {
      pending.delete(action);
      if (!pending.size) work.pending.delete(task.job_id);
      if (current === apps) await loadPublicationWork(current, appID, work.cursors);
    }
  }
  async function applyDouyinInteractionAction(current, task, action) {
    if (current !== apps || current.openID !== "douyin" || current.douyinActivityTab !== "interactions" || !task.available_actions?.includes(action)) return;
    const work = current.douyinInteractions;
    const pending = work.pending.get(task.job_id) || new Set();
    if (pending.has(action) || (pending.size && action !== "cancel")) return;
    const epoch = work.epoch;
    pending.add(action);
    work.pending.set(task.job_id, pending);
    work.notice = "";
    work.actionError = false;
    updatePublicationRow(current, "douyin");
    try {
      const updated = await request("/api/local/interactions", { method: "POST", body: JSON.stringify({ action, job_id: task.job_id }) });
      if (current !== apps || work.epoch !== epoch || current.openID !== "douyin" || current.douyinActivityTab !== "interactions" || updated.job_id !== task.job_id) return;
      work.notice = interactionStatus(updated)[1];
    } catch (error) {
      // 403 is the current task's permission change, not a session logout.
      if (current !== apps || work.epoch !== epoch || current.openID !== "douyin" || current.douyinActivityTab !== "interactions" || appSessionExpired([{ status: "rejected", reason: error }])) return;
      work.notice = error.message || "这次互动未完成。";
      work.actionError = true;
    } finally {
      // A close/reopen replaces the Map. Never let an old request clear a
      // fresh action for the same task; it may only repaint the current view.
      if (work.pending.get(task.job_id) === pending) {
        pending.delete(action);
        if (!pending.size) work.pending.delete(task.job_id);
      }
      if (current === apps && work.epoch === epoch && current.openID === "douyin" && current.douyinActivityTab === "interactions") await loadDouyinInteractionWork(current, work.cursors);
    }
  }
  async function installApp(listing) {
    const current = apps;
    if (current.loading || current.installing || !state.home?.home_access) return;
    current.installing = listing.id;
    appFeedback("");
    renderApps();
    try {
      const result = await request(`/api/local/apps/${encodeURIComponent(listing.id)}/install`, {
        method: "POST", body: JSON.stringify({ digest: listing.digest, revision: state.home.revision })
      });
      if (current !== apps) return;
      appFeedback(result.result === "existing" ? "接入版本已在家目录中。" : "接入版本已安装到家目录。");
      await loadApps();
    } catch (error) {
      if (current !== apps) return;
      if (error.status === 401 || error.status === 403) {
        state.csrf = "";
        showConnection();
        showMessage("本机连接暂时不可用，请重试。", "warn");
      } else {
        appFeedback(error.message, true);
        if (error.status === 409) {
          const home = await request("/api/local/home").catch(() => null);
          if (home && current === apps) showHome(home);
          if (current === apps) await loadApps();
        }
      }
    } finally {
      if (current === apps) {
        current.installing = "";
        renderApps();
      }
    }
  }
  function toolBackendKind(backend) {
    return { local: "本机运行", loopback: "本机服务", api: "上游 API", web: "联网读取", service: "外部服务", package: "按配置运行", unknown: "后端待确认" }[backend.kind] || "后端待确认";
  }
  function toolBackendState(backend) {
    return { configured: "已配置", missing: "未配置", unreadable: "配置不可读", declared: "由工具包设置" }[backend.state] || "配置待确认";
  }
  function toolBackendCredential(backend) {
    const label = { api_key: "API Key", session: "登录凭据", local_token: "服务令牌", local_password: "本机密码" }[backend.credential];
    return label ? `${label}${backend.key_configured ? "已保存" : "未填写"}` : "无需 API Key";
  }
  function toolCardBackends(tool) {
    const list = appElement("div", "", "tool-card-backends");
    for (const backend of tool.backends || []) {
      const row = appElement("div", "", "tool-card-backend");
      const mode = appElement("span", toolBackendKind(backend), "tool-backend-mode");
      mode.dataset.kind = backend.kind;
      const meta = [backend.origin || backend.model, backend.credential ? toolBackendCredential(backend) : toolBackendState(backend)].filter(Boolean);
      row.append(mode, appElement("span", meta.join(" · "), "tool-card-backend-meta"));
      list.append(row);
    }
    return list;
  }
  function toolBackendDetails(tool, showTitle = true) {
    const section = appElement("section", "", "tool-backend-section");
    if (showTitle) section.append(appElement("h3", "后端配置 · 工作站"));
    const grid = appElement("div", "", "tool-backend-grid");
    for (const backend of tool.backends || []) {
      const record = appElement("div", "", "tool-backend-record");
      const heading = appElement("div", "", "tool-backend-heading");
      const mode = appElement("span", toolBackendKind(backend), "tool-backend-mode");
      mode.dataset.kind = backend.kind;
      heading.append(appElement("strong", backend.name), mode);
      const fields = appElement("dl", "", "tool-backend-fields");
      const rows = [["配置状态", toolBackendState(backend)]];
      if (backend.origin || backend.kind === "api") rows.push(["服务地址", backend.origin || "未填写"]);
      if (backend.model) rows.push(["模型", backend.model]);
      if (!["package", "unknown"].includes(backend.kind)) rows.push(["凭据", toolBackendCredential(backend)]);
      for (const [label, value] of rows) fields.append(appElement("dt", label), appElement("dd", value));
      record.append(heading, fields);
      if (backend.credential === "api_key" && backend.key_configured) {
        if (backend.origin === "https://api.deepseek.com" && ["media-understanding", "web-search"].includes(tool.id) && showTitle) {
          const balance = appElement("div", "", "tool-balance");
          const button = appElement("button", "查询余额", "button compact secondary"); button.type = "button";
          const result = appElement("span", "", "local-vision-note"); result.setAttribute("role", "status");
          button.addEventListener("click", async () => {
            button.disabled = true; result.textContent = "正在查询…";
            try {
              const reply = await request(`/api/local/project-tools/${encodeURIComponent(tool.id)}/balance`, { method: "POST", body: "{}" });
              result.textContent = (reply.balance_infos || []).map((v) => `${v.total_balance} ${v.currency}`).join(" · ") || "未返回余额";
            } catch (err) { result.textContent = err.message || "余额查询暂不可用"; }
            finally { button.disabled = false; }
          });
          balance.append(button, result); record.append(balance);
        } else if (showTitle && tool.id === "media-understanding" && /^https:\/\/([a-z0-9.-]+\.)?(aliyuncs\.com|maas\.aliyun\.com)$/.test(backend.origin || "")) {
          record.append(aliyunBalanceControls());
        } else record.append(appElement("p", "余额由服务商控制台提供", "local-vision-note"));
      }
      grid.append(record);
    }
    section.append(grid);
    return section;
  }
  function aliyunBalanceControls() {
    if (projectTools.aliyunBalance) return projectTools.aliyunBalance.section;
    const route = "/api/local/project-tools/media-understanding/aliyun-balance";
    const section = appElement("section", "", "aliyun-balance");
    const details = appElement("details");
    const heading = appElement("summary", "财务凭据");
    const link = appElement("a", "阿里云费用中心");
    link.href = "https://usercenter2.aliyun.com/home";
    link.target = "_blank";
    link.rel = "noopener noreferrer";
    const save = appElement("button", "保存财务凭据", "button compact secondary");
    const clear = appElement("button", "清除财务凭据", "button compact secondary");
    for (const button of [save, clear]) button.type = "button";
    const result = appElement("p", "正在读取阿里云账户余额…");
    result.setAttribute("role", "status");
    const id = document.createElement("input");
    const secret = document.createElement("input");
    id.autocomplete = "off";
    id.spellcheck = false;
    secret.type = "password";
    secret.autocomplete = "new-password";
    function field(label, input) {
      const element = appElement("label", label);
      element.append(input);
      return element;
    }
    const editorActions = appElement("div", "", "tool-balance");
    editorActions.append(save, clear);
    details.append(heading, appElement("p", "使用获准查询账户余额的阿里云 RAM 凭据。", "local-vision-note"),
      field("AccessKey ID", id), field("AccessKey Secret", secret), editorActions);
    section.append(result, link, details);
    let configured = false;
    let pending = false;
    function busy(value) {
      pending = value;
      save.disabled = value;
      clear.disabled = value || !configured;
    }
    async function readBalance() {
      result.textContent = "正在读取阿里云账户余额…";
      const reply = await request(route, { method: "POST", body: "{}" });
      result.textContent = `现金余额 ${reply.cash_balance} ${reply.currency} · 可用额度 ${reply.available_amount} ${reply.currency}`;
    }
    async function refresh() {
      if (pending) return;
      busy(true);
      try {
        const status = await request(route);
        configured = status.configured === true;
        if (configured) await readBalance();
        else result.textContent = "展开「财务凭据」后可显示余额。";
      } catch (err) { result.textContent = err.message || "余额暂不可读。"; }
      finally { busy(false); }
    }
    async function update(clearCredential) {
      if (!clearCredential && (!id.value.trim() || !secret.value.trim())) {
        result.textContent = "请填写 AccessKey ID 和 AccessKey Secret。";
        return;
      }
      busy(true);
      try {
        const body = clearCredential ? { clear: true } : { access_key_id: id.value.trim(), access_key_secret: secret.value.trim() };
        const reply = await request(route, { method: "PUT", body: JSON.stringify(body) });
        configured = reply.configured === true;
        id.value = ""; secret.value = "";
        if (configured) {
          details.open = false;
          try { await readBalance(); }
          catch (err) { result.textContent = "财务凭据已保存。" + (err.message || "余额暂不可读。"); }
        } else result.textContent = "财务凭据已清除。";
      } catch (err) { result.textContent = err.message || "更新财务凭据失败。"; }
      finally { busy(false); }
    }
    save.addEventListener("click", () => update(false));
    clear.addEventListener("click", () => update(true));
    projectTools.aliyunBalance = { section, refresh };
    void refresh();
    return section;
  }
  function workshopScopes(tool, output = false) {
    const setting = output ? (tool?.native_tts || tool?.native_document_output) : tool?.native_comfy || tool?.native_rvc || tool?.native_voice || tool?.native_media || tool?.native_asr || tool?.native_reader || tool?.native_audio || tool?.native_document;
    return setting ? [setting, ...(setting.apps || [])] : [];
  }
  function projectToolStatus(tool) {
    if (!tool?.installed && tool?.catalog_state === "duplicate") return ["目录冲突", componentPreviewNote(tool)];
    if (!tool?.installed && (tool?.native_comfy || tool?.native_tts || tool?.native_rvc || tool?.native_voice || tool?.native_media || tool?.native_asr || tool?.native_reader || tool?.native_audio || tool?.native_document || tool?.native_document_output)) {
      const scopes = [...workshopScopes(tool), ...workshopScopes(tool, true)];
      const count = new Set(scopes.filter(scope => scope.active).map(scope => scope.caller)).size;
      if (scopes.some((scope) => scope.unavailable || (scope.approved && !scope.active))) return ["有授权待复核", componentPreviewNote(tool) || "请核对已批准的独立包。"];
      if (count) return [count + " 个入口已授权", componentPreviewNote(tool)];
    }
    if (!tool?.installed && tool?.native_project?.approved) return [tool.native_project.active?.length ? "独立工具已授权" : "独立工具待复核", componentPreviewNote(tool) || "未找到已批准的独立包。"];
    if (tool?.id === "obs-preview" && !tool.installed && tool.native?.verified) return ["独立预览", "仅供主人查看，不向 Agent 提供画面或密码。"];
    if (!tool?.installed && tool?.native) return [tool.native.verified ? "独立预览" : "独立包异常", componentPreviewNote(tool) + "。工作站未获调用授权。"];
    if (tool?.business_state === "unavailable") return ["安装状态未知", tool.reason];
    if (tool?.business_state === "permission_missing") return ["授权未就绪", "请检查工作空间授权与已安装工具的权限。"];
    if (tool?.business_state === "migration_pending") return ["能力待迁移", "当前安装版本尚未开放可调用的能力。"];
    if (tool?.business_state === "capabilities_invalid") return ["能力声明不可读", "请检查已安装副本中的能力清单。"];
    if (tool?.business_state === "dependencies_unavailable") return ["依赖或配置未就绪", tool.dependency_id ? "请检查 " + tool.dependency_id + " 的版本、配置和授权。" : "请刷新后检查安装与依赖。"];
    if (tool?.business_state === "no_discoverable_capability" && tool.id !== "obs-preview") return ["未开放 Agent 调用", "此版本没有可供 Agent 发现的能力。"];
    if (tool?.external_package && !tool.installed) {
      if (!tool.catalog_available) return ["工具包不可用", tool.reason || "请检查工具包清单。"];
      return ["已发现，待安装", `版本 ${tool.package_version}。确认工具来源和权限后即可安装。`];
    }
    if (tool?.state === "not_available") return ["暂不可运行", tool.reason || "工具包没有可用的执行后端。"];
    if (!tool || !tool.installed && !tool.catalog_available) return ["未随当前发行包提供", "请安装包含此工具的 Windows 发行包。"];
    if (tool && tool.id === "obs-preview") {
      const preview = projectTools.obsPreview;
      if (!tool.installed) return ["尚未安装", "安装后可登记本机 OBS WebSocket 凭据，并按需查看当前节目画面。"];
      if (!tool.enabled && preview.configured) return ["已配置，未启用", "启用后可以按需开始预览。"];
      if (!tool.enabled) return ["已安装，待配置", "保存本机 OBS 回环端口和密码，然后启用预览工具。"];
      if (!preview.configured) return ["等待配置", "请先停用工具，保存本机 OBS 回环端口和密码。"];
      if (preview.active) return ["正在预览", "正在读取 OBS 当前节目画面；离开此页或 60 秒无操作后会自动停止。"];
      return ["已启用 · 等待预览", "需要时开始查看当前节目画面；不会开播、切换场景或写入 OBS。"];
    }
    if (tool && tool.id === "rvc") {
      if (!tool.runtime_ready) return ["本机后端未就绪", projectToolReason(tool) || "RVC 换声后端尚不能启动；请先补齐本机运行环境。"];
      if (!tool.installed) return ["尚未安装", "安装后可在本地聊天中，对获准音频选择已登记声线进行换声。"];
      if (!tool.enabled) return ["已安装，未启用", "启用后仅在实际换声任务中按需启动，不会自动处理或发送音频。"];
      if (tool.state === "running") return ["任务处理中", "可在本地聊天中按原任务编号核对进度。"];
      if (tool.state === "failed") return ["本机后端异常", projectToolReason(tool) || "下次换声任务会重新检查本机后端。"];
      return ["已启用，等待任务", "收到明确的换声请求后，才会读取本次获准音频和所选声线。"];
    }
    if (tool && tool.id === "comfyui") {
      const workflows = comfyWorkflows(tool);
      if (tool.reason === "comfyui_workflows_missing") return ["工作流未就绪", "请登记至少一个通过校验的工作流，再启用 ComfyUI。"];
      if (!tool.runtime_ready) return ["ComfyUI 本机后端未就绪", projectToolReason(tool) || "尚未找到可启动的 ComfyUI 本机后端。"];
      if (!tool.installed) return ["尚未安装", "安装后可在本地聊天中按任务调用已登记的图像工作流。"];
      if (!workflows.length) return ["未登记工作流", projectToolReason(tool) || "请先在工具包中登记至少一个可用工作流；不会把空配置当作可用。"];
      if (!tool.enabled) return ["已安装，未启用", "启用后可按需运行已登记的图像工作流。"];
      if (tool.state === "running") return ["任务处理中", "正在按本次任务调用已登记工作流；成品写入完成后会回到待命。"];
      if (tool.state === "failed") return ["ComfyUI 本机后端异常", projectToolReason(tool) || "下次图像任务会重新检查本机后端和工作流。"];
      return ["已启用，等待任务", "本地聊天需要制作图像时会按需启动已登记的工作流。"];
    }
    if (tool && tool.id === "yue") {
      if (!tool.runtime_ready) return ["YuE 本机后端未就绪", projectToolReason(tool) || "尚未登记可启动的官方 YuE 本机后端。"];
      if (!tool.installed) return ["尚未安装", "安装后可在本地聊天中按任务创作原创或翻唱音乐。"];
      if (!tool.enabled) return ["已安装，未启用", "启用后会在明确的作曲任务中按需启动，不会自行生成或发送音乐。"];
      if (tool.state === "running") return ["任务处理中", "正在按本次任务调用官方 YuE 本机后端；成品核验后会回到待命。"];
      if (tool.state === "failed") return ["YuE 本机后端异常", projectToolReason(tool) || "下次作曲任务会重新检查本机后端。"];
      return ["已启用，等待任务", "本地聊天需要原创或翻唱音乐时会按需启动已登记的 YuE 后端。"];
    }
    if (tool && tool.id === "station-speech") {
      if (!tool.runtime_ready) return ["本机语音后端未就绪", projectToolReason(tool) || "尚未登记可启动的本机语音后端或可用声线。"];
      if (!tool.installed) return ["尚未安装", "安装后可在本地聊天中使用已登记声线合成语音。"];
      if (!tool.enabled) return ["已安装，未启用", "启用后仅在明确的语音合成任务中按需启动，不会自动发送语音。"];
      if (tool.state === "running") return ["任务处理中", "正在按本次任务使用指定声线合成语音；成品核验后会回到待命。"];
      if (tool.state === "failed") return ["本机语音后端异常", projectToolReason(tool) || "下次语音任务会重新检查本机后端。"];
      return ["已启用，等待任务", "本地聊天需要语音时会按需启动已登记的本机语音后端。"];
    }
    if (tool && tool.id === "audio-cpp") {
      if (!tool.runtime_ready) return ["audio.cpp 本机后端未就绪", projectToolReason(tool) || "尚未登记可启动的 audio.cpp 本机后端或模型。"];
      if (!tool.installed) return ["尚未安装", "安装后可在本地聊天中直接生成语音和识别已登记音频。"];
      if (!tool.enabled) return ["已安装，未启用", "启用后按需启动 audio.cpp；不会自动发送或上传音频。"];
      if (tool.state === "running") return ["正在运行", "audio.cpp 服务已由工作站接管，聊天语音任务可直接调用。"];
      if (tool.state === "failed") return ["audio.cpp 后端异常", projectToolReason(tool) || "请重启本机服务并重新核对模型。"];
      return ["已启用，待命", "聊天需要语音生成或识别时会自动恢复并调用已登记模型。"];
    }
    if (!tool.runtime_ready) return ["本地环境未就绪", projectToolReason(tool) || "请先补齐本机运行环境或依赖包。"];
    if (!tool.installed) return ["尚未安装", "安装后才会把工具放入大肥鱼的项目环境。"];
    if (!tool.enabled && tool.update_available && tool.external_package) return ["外部更新待确认", "已保留现有版本和配置。"];
    if (!tool.enabled && tool.update_available) return ["已安装，可更新", "已发现随当前发行包提供的新版本；更新会保留已登记的本地成品。"];
    if (!tool.enabled) return ["已安装，未启用", "需要时启用；停用不会删除已生成的本地成品。"];
    if (tool.state === "running") return ["已启动", tool.id === "audio-workshop" ? "本次音频处理结束后关闭运行器。" : "本地运行器空闲一段时间后会自动关闭。"];
    if (tool.state === "failed") return ["运行异常", "下次有本地任务时会尝试重新启动。"];
    return ["已启用，待命", "会在本地聊天实际需要时启动，不会取得网络或应用账号权限。"];
  }
  function projectToolReason(tool) {
    const reasons = {
      rvc_backend_missing: "当前发行包未找到 RVC 后端。",
      rvc_backend_not_configured: "尚未登记本机 RVC 后端或可用声线。",
      rvc_backend_unavailable: "本机 RVC 后端暂不可用，可检查本机运行环境后再试。",
      rvc_backend_start_failed: "RVC 后端启动失败，下一次换声任务会重新检查。",
      rvc_voice_profiles_missing: "尚未登记可选声线，暂时不能发起换声任务。",
      comfyui_backend_missing: "当前发行包未找到 ComfyUI 本机后端。",
      comfyui_backend_not_configured: "尚未登记可启动的 ComfyUI 本机后端。",
      comfyui_backend_unavailable: "ComfyUI 本机后端暂不可用，可检查运行环境后再试。",
      comfyui_backend_start_failed: "ComfyUI 后端启动失败，下一次图像任务会重新检查。",
      comfyui_workflows_missing: "尚未登记可调用的 ComfyUI 工作流。",
      comfyui_workflow_catalog_missing: "当前工具包没有可用的 ComfyUI 工作流清单。",
      comfyui_workflow_invalid: "已登记的 ComfyUI 工作流无效，需要先修正工具配置。",
      yue_backend_missing: "当前发行包未找到 YuE 本机后端适配。",
      yue_backend_not_configured: "尚未登记可启动的官方 YuE 本机后端。",
      yue_backend_unavailable: "YuE 本机后端暂不可用，可检查本机运行环境后再试。",
      yue_backend_start_failed: "YuE 后端启动失败，下一次作曲任务会重新检查。",
      station_speech_backend_not_configured: "尚未登记可启动的本机语音后端或可用声线。",
      station_speech_backend_unavailable: "本机语音后端暂不可用，可检查本机运行环境后再试。",
      station_speech_backend_start_failed: "本机语音后端启动失败，下一次语音任务会重新检查。",
      audio_cpp_not_installed_or_authorized: "尚未登记或启用 audio.cpp 本机后端。",
      audio_cpp_model_missing: "已登记的 audio.cpp 模型文件缺失。",
      audio_cpp_server_unavailable: "audio.cpp 服务程序缺失或校验失败。",
      audio_cpp_port_occupied_no_adoption: "audio.cpp 端口已被未登记进程占用，工作站不会接管。",
      audio_cpp_models_not_ready: "audio.cpp 服务已启动，但 TTS/ASR 模型尚未就绪。",
      audio_cpp_model_changed: "登记的 audio.cpp 模型摘要已变化，请重新登记。",
      audio_cpp_registration_invalid: "audio.cpp 登记文件格式或权限不符合工作站规则。",
      audio_cpp_model_registration_invalid: "audio.cpp 模型登记不完整或文件不可读。",
      audio_cpp_start_timeout: "audio.cpp 启动超时，服务未达到模型就绪状态。"
    };
    const code = typeof tool?.reason === "string" ? tool.reason.trim() : "";
    if (reasons[code]) return reasons[code];
    if (/^[\u4e00-\u9fff\u3002\uff0c\uff1a\uff1b\uff01\uff1f\u3001\sA-Za-z0-9_-]{1,120}$/.test(code) && /[\u4e00-\u9fff]/.test(code)) return code;
    if (!code) return "";
    if (tool?.id === "rvc") return "本机 RVC 状态暂不可用，请查看工具配置后再试。";
    if (tool?.id === "comfyui") return "本机 ComfyUI 状态暂不可用，请检查本机后端和已登记工作流。";
    if (tool?.id === "yue") return "本机 YuE 状态暂不可用，请检查已登记的官方本机后端。";
    if (tool?.id === "station-speech") return "本机语音状态暂不可用，请检查已登记的本机后端和声线。";
    if (tool?.id === "audio-cpp") return "audio.cpp 状态暂不可用，请检查本机服务、模型和登记文件。";
    return "本机工具状态暂不可用，请查看工具配置后再试。";
  }
  function comfyWorkflows(tool) {
    return Array.isArray(tool?.workflows) ? tool.workflows.filter((workflow) => workflow && typeof workflow.id === "string" && workflow.id.trim() && typeof workflow.label === "string" && workflow.label.trim()) : [];
  }
  function newDeploymentState() {
    return { loading: false, saving: false, loaded: false, generation: 0, server: null, draft: null, dirty: false, revision: null, approved: false, advancedOpen: false, error: "", notice: "" };
  }
  function deploymentDescriptor(id) {
    if (id === "comfyui") return { state: "comfyDeployment", name: "ComfyUI", prefix: "comfy", port: 8190, idle: 300, idleMinutes: 5 };
    if (id === "yue") return { state: "yueDeployment", name: "YuE", prefix: "yue", port: 8191, idle: 0, idleMinutes: 20 };
    return null;
  }
  function normalizeDeployment(value, id = "comfyui") {
    const spec = deploymentDescriptor(id), source = value && typeof value === "object" ? value : {};
    const defaults = { runtime: "", python: "python_embeded/python.exe", entry: "ComfyUI/main.py", frontend: "python_embeded/Lib/site-packages/comfyui_frontend_package/static", manifest: "", models: "", workflows: "", custom_nodes: "", model_library: "", ffmpeg: "" };
    const text = (key) => typeof source[key] === "string" ? source[key] : defaults[key];
    const number = (key, fallback) => Object.hasOwn(source, key) && source[key] !== undefined && source[key] !== null ? source[key] : fallback;
    const configuration = {
      schema_version: 1, enabled: source.enabled !== false, runtime: text("runtime"), python: text("python"), entry: text("entry"),
      frontend: text("frontend"), manifest: text("manifest"), models: text("models"), workflows: text("workflows"),
      port: number("port", spec.port), idle_seconds: number("idle_seconds", spec.idle),
      device: source.device === "cuda" ? "cuda" : "cpu", cuda_device: number("cuda_device", 0)
    };
    if (id === "yue") {
      configuration.ffmpeg = text("ffmpeg");
      if (source.workflow_pins && typeof source.workflow_pins === "object" && !Array.isArray(source.workflow_pins)) configuration.workflow_pins = { ...source.workflow_pins };
      if (typeof source.ffmpeg_sha256 === "string" && source.ffmpeg_sha256) configuration.ffmpeg_sha256 = source.ffmpeg_sha256;
    }
    if (id === "comfyui" && text("custom_nodes")) configuration.custom_nodes = text("custom_nodes");
    if (id === "comfyui" && text("model_library")) configuration.model_library = text("model_library");
    return configuration;
  }
  function validateDeploymentDraft(draft, id) {
    const configuration = normalizeDeployment(draft, id);
    const integer = (key, minimum, maximum, label) => {
      const raw = configuration[key], value = typeof raw === "string" && !raw.trim() ? NaN : Number(raw);
      if (!Number.isInteger(value) || value < minimum || value > maximum) return `${label}请输入 ${minimum}–${maximum} 的整数。`;
      configuration[key] = value;
      return "";
    };
    return integer("port", 1024, 65535, "回环端口") || integer("idle_seconds", 0, 9223372036, "闲置停止秒数") || integer("cuda_device", 0, 64, "CUDA 设备编号") || configuration;
  }
  function normalizeLocalVision(configuration) {
    const value = configuration || {};
    return { endpoint: String(value.endpoint || ""), model: String(value.model || ""), backend: value.backend === "deepseek" ? "deepseek" : "openai-compatible", max_tokens: value.max_tokens ?? 1024, thinking: value.thinking === true, reasoning_effort: ["low", "high", "max"].includes(value.reasoning_effort) ? value.reasoning_effort : "low" };
  }
  function validLocalVision(view) {
    return view && Number.isSafeInteger(view.revision) && view.revision >= 0 && view.configuration && typeof view.configuration === "object" && typeof view.key_configured === "boolean" && typeof view.ready === "boolean";
  }
  function localVisionSelected(current) { return current === projectTools && current.openID === "media-understanding" && $("#tool-dialog").open && current.tools.some((tool) => tool.id === "media-understanding" && tool.installed); }
  function updateLocalVisionSave(current = projectTools) {
    const button = $("#local-vision-save");
    if (!button) return;
    const vision = current.vision;
    button.hidden = !localVisionSelected(current);
    button.textContent = vision.saving ? "正在保存…" : "保存视觉设置";
    button.disabled = vision.loading || vision.saving || !vision.server || !vision.approved;
  }
  async function loadLocalVision(current = projectTools) {
    if (!localVisionSelected(current) || current.vision.loading || current.vision.saving) return;
    const vision = current.vision, generation = ++vision.generation;
    vision.loading = true; vision.error = "";
    renderProjectToolDialog(current.tools.find((tool) => tool.id === "media-understanding"));
    try {
      const view = await request("/api/local/project-tools/media-understanding/vision");
      if (!localVisionSelected(current) || vision.generation !== generation) return;
      if (!validLocalVision(view)) throw new Error("视觉设置返回格式无效，请刷新后重试。");
      vision.server = view;
      if (!vision.draft) vision.draft = normalizeLocalVision(view.configuration);
    } catch (error) {
      if (!localVisionSelected(current) || vision.generation !== generation || appSessionExpired([{ status: "rejected", reason: error }])) return;
      vision.error = error.message || "视觉设置暂时无法读取。";
    } finally {
      if (current === projectTools && vision.generation === generation) {
        vision.loading = false;
        if (localVisionSelected(current)) renderProjectToolDialog(current.tools.find((tool) => tool.id === "media-understanding"));
      }
    }
  }
  async function saveLocalVision(current = projectTools) {
    const vision = current.vision;
    if (!localVisionSelected(current) || vision.loading || vision.saving || !vision.approved || !vision.server || !vision.draft) return;
    const configuration = normalizeLocalVision(vision.draft);
    configuration.max_tokens = Number(configuration.max_tokens);
    if (!Number.isSafeInteger(configuration.max_tokens) || configuration.max_tokens < 1) {
      vision.error = "输出上限请输入正整数。";
      renderProjectToolDialog(current.tools.find((tool) => tool.id === "media-understanding")); return;
    }
    const generation = ++vision.generation;
    vision.saving = true; vision.error = ""; vision.notice = "";
    renderProjectToolDialog(current.tools.find((tool) => tool.id === "media-understanding"));
    try {
      const view = await request("/api/local/project-tools/media-understanding/vision", { method: "PUT", body: JSON.stringify({ revision: vision.server.revision, configuration, api_key: vision.apiKey, clear_key: vision.clearKey, approve_model: true }) });
      if (!localVisionSelected(current) || vision.generation !== generation) return;
      if (!validLocalVision(view)) throw new Error("视觉设置返回格式无效，请刷新后核对。");
      vision.server = view; vision.draft = normalizeLocalVision(view.configuration);
      vision.apiKey = ""; vision.clearKey = false; vision.approved = false;
      vision.notice = "视觉设置已保存，未调用模型；语音识别配置保持不变。";
    } catch (error) {
      if (!localVisionSelected(current) || vision.generation !== generation || appSessionExpired([{ status: "rejected", reason: error }])) return;
      vision.error = error.message || "视觉设置未保存。";
    } finally {
      if (current === projectTools && vision.generation === generation) {
        vision.saving = false;
        if (localVisionSelected(current)) renderProjectToolDialog(current.tools.find((tool) => tool.id === "media-understanding"));
      }
    }
  }
  function renderLocalVision(tool) {
    const current = projectTools, vision = current.vision;
    const section = appElement("section", "", "local-vision-settings");
    const heading = appElement("div", "", "local-vision-heading");
    heading.append(appElement("strong", "工作站视觉 API 设置"), appElement("span", vision.server?.ready ? "已保存 · 按需调用" : "配置上游地址、视觉模型和 API Key。"));
    section.append(heading);
    if (vision.error) section.append(appElement("p", vision.error, "local-vision-error"));
    if (vision.notice) section.append(appElement("p", vision.notice, "local-vision-note"));
    if (!vision.server) {
      section.append(appElement("p", vision.loading ? "正在读取视觉设置…" : "视觉设置暂不可读，可点击顶部刷新。", "local-vision-note")); return section;
    }
    const draft = vision.draft || (vision.draft = normalizeLocalVision(vision.server.configuration));
    const form = appElement("form", "", "local-vision-form"); form.noValidate = true;
    const busy = vision.loading || vision.saving;
    const fields = [
      ["接口类型", "backend", { select: [["openai-compatible", "OpenAI 兼容"], ["deepseek", "DeepSeek"]] }],
      ["视觉模型", "model", {}], ["上游接口 URL", "endpoint", { type: "url", placeholder: "https://example.com/v1/chat/completions" }],
      ["输出上限", "max_tokens", { type: "number", min: 1, inputMode: "numeric" }],
      ["思考强度", "reasoning_effort", { select: [["low", "低"], ["high", "高"], ["max", "最高"]] }]
    ];
    for (const [label, key, options] of fields) {
      const field = comfyDeploymentField(label, key, draft, { ...options, disabled: busy || key === "reasoning_effort" && !draft.thinking });
      field.input.id = `local-vision-${key}`; field.label.htmlFor = field.input.id;
      field.input.setAttribute("aria-label", label);
      field.input.addEventListener("input", () => { draft[key] = field.input.value; vision.error = ""; vision.notice = ""; });
      form.append(field.label);
    }
    const keyLabel = appElement("label", "API Key");
    const key = document.createElement("input"); key.type = "password"; key.autocomplete = "new-password"; key.id = "local-vision-key";
    key.value = vision.apiKey; key.placeholder = vision.server.key_configured ? "原地址可留空，换地址请重填或清除" : "填写此服务的密钥"; key.disabled = busy || vision.clearKey;
    key.addEventListener("input", () => { vision.apiKey = key.value; }); keyLabel.append(key); form.append(keyLabel);
    const switches = appElement("div", "", "local-vision-switches");
    for (const [label, checked, onChange] of [
      ["开启思考", draft.thinking, (value) => { draft.thinking = value; renderProjectToolDialog(tool); }],
      ["清除已保存密钥", vision.clearKey, (value) => { vision.clearKey = value; if (value) vision.apiKey = ""; renderProjectToolDialog(tool); }],
      ["允许使用此视觉服务", vision.approved, (value) => { vision.approved = value; updateLocalVisionSave(current); }]
    ]) {
      const labelNode = appElement("label", "", "project-tool-approval"), input = document.createElement("input"); input.type = "checkbox"; input.checked = checked; input.disabled = busy;
      input.addEventListener("change", () => onChange(input.checked)); labelNode.append(input, document.createTextNode(label)); switches.append(labelNode);
    }
    form.append(switches); form.addEventListener("submit", (event) => { event.preventDefault(); void saveLocalVision(current); });
    section.append(form, appElement("p", "保存不会发起测试调用；仅在实际视觉任务中使用。", "local-vision-note")); return section;
  }
  function deploymentSelected(current, id) {
    return current === projectTools && current.openID === id && $("#tool-dialog").open && current.tools.some((tool) => tool.id === id);
  }
  function validDeploymentView(view) {
    return view && typeof view.revision === "string" && view.revision.length > 0 && typeof view.configured === "boolean" && typeof view.read_only === "boolean" && (view.configuration === null || typeof view.configuration === "object" && !Array.isArray(view.configuration));
  }
  function updateDeploymentSave(current = projectTools) {
    const button = $("#local-deployment-save");
    if (!button) return;
    if (current.openID === "obs-preview") {
      const deployment = current.obsDeployment;
      button.hidden = !obsDeploymentSelected(current) || deployment.server?.installed === true;
      button.textContent = deployment.saving ? "正在安装…" : "安装专用输出";
      button.disabled = deployment.loading || deployment.saving || !deployment.readable || deployment.needsRefresh || !deployment.server || deployment.server.state !== "missing" || deployment.server.read_only || !deployment.approved || !deployment.archivePath.trim();
      return;
    }
    const id = current.openID, spec = deploymentDescriptor(id), deployment = spec && current[spec.state];
    button.hidden = !spec || !deploymentSelected(current, id);
    button.textContent = deployment?.saving ? "正在保存…" : "保存部署";
    button.disabled = !deployment || deployment.loading || deployment.saving || !deployment.server || deployment.server.read_only || !deployment.approved;
  }
  async function loadDeployment(id, current = projectTools) {
    const spec = deploymentDescriptor(id), deployment = spec && current[spec.state];
    if (!deployment || !deploymentSelected(current, id) || deployment.loading || deployment.saving) return;
    const generation = ++deployment.generation;
    deployment.loading = true; deployment.error = "";
    renderProjectToolDialog(current.tools.find((tool) => tool.id === id));
    try {
      const view = await request(`/api/local/project-tools/${id}/deployment`);
      if (!deploymentSelected(current, id) || deployment.generation !== generation) return;
      if (!validDeploymentView(view)) throw new Error("部署登记返回格式无效，请重新读取。");
      deployment.server = view; deployment.loaded = true;
      if (!deployment.draft || !deployment.dirty) deployment.draft = normalizeDeployment(view.configuration, id);
      else deployment.notice = "已读取最新登记，当前编辑已保留；请核对后重新确认保存。";
      deployment.revision = view.revision; deployment.approved = false;
    } catch (error) {
      if (!deploymentSelected(current, id) || deployment.generation !== generation || appSessionExpired([{ status: "rejected", reason: error }])) return;
      deployment.error = error.message || `未能读取 ${spec.name} 部署登记。`;
    } finally {
      if (current === projectTools) {
        deployment.loading = false;
        if (deploymentSelected(current, id)) renderProjectToolDialog(current.tools.find((tool) => tool.id === id));
      }
    }
  }
  function updateDeploymentDraft(id, key, value, current = projectTools) {
    const deployment = current[deploymentDescriptor(id).state];
    if (!deployment.draft) deployment.draft = normalizeDeployment(deployment.server?.configuration, id);
    if (deployment.draft[key] === value) return;
    deployment.draft[key] = value; deployment.dirty = true; deployment.approved = false;
    if (id === "yue" && key === "workflows") delete deployment.draft.workflow_pins;
    if (id === "yue" && key === "ffmpeg") delete deployment.draft.ffmpeg_sha256;
    deployment.error = ""; deployment.notice = "";
    const checkbox = $("#tool-dialog .comfy-deployment-actions input[type=checkbox]");
    if (checkbox) checkbox.checked = false;
    updateDeploymentSave(current);
  }
  async function saveDeployment(id, current = projectTools) {
    const spec = deploymentDescriptor(id), deployment = spec && current[spec.state];
    if (!deployment || !deploymentSelected(current, id) || deployment.loading || deployment.saving || !deployment.server || !deployment.draft || deployment.server.read_only || !deployment.approved) return;
    const checked = validateDeploymentDraft(deployment.draft, id);
    if (typeof checked === "string") {
      deployment.error = checked; renderProjectToolDialog(current.tools.find((tool) => tool.id === id)); return;
    }
    const payload = { revision: deployment.revision, approve_execution: true, configuration: checked };
    if (id === "comfyui" && checked.custom_nodes) {
      const review = deployment.server.custom_nodes_review;
      if (!review || review.path !== checked.custom_nodes || !/^[a-f0-9]{64}$/.test(review.sha256)) {
        deployment.error = "请使用工作站 data/resources/comfyui/custom_nodes 目录，检查目录内的文件和链接后重新读取，或清空此项禁用节点。";
        renderProjectToolDialog(current.tools.find((tool) => tool.id === id)); return;
      }
      const details = [review.path, review.files + " 个文件，共 " + review.bytes + " 字节", "SHA-256 " + review.sha256];
      if (!window.confirm(["允许 ComfyUI 执行这个版本的自定义节点吗？", ...details,
        "节点可使用本机进程的权限。请先审核目录下的全部代码与依赖。文件变更后需重新授权。"].join("\n"))) return;
      payload.approve_custom_nodes = true;
      checked.custom_nodes_sha256 = review.sha256;
    }
    const generation = ++deployment.generation;
    deployment.saving = true; deployment.error = ""; deployment.notice = "";
    renderProjectToolDialog(current.tools.find((tool) => tool.id === id));
    try {
      const view = await request(`/api/local/project-tools/${id}/deployment`, {
        method: "PUT", body: JSON.stringify(payload)
      });
      if (!deploymentSelected(current, id) || deployment.generation !== generation) return;
      if (!validDeploymentView(view)) throw new Error("部署登记返回格式无效，请重新读取核对；当前编辑已保留。");
      deployment.server = view; deployment.revision = view.revision; deployment.loaded = true;
      deployment.draft = normalizeDeployment(view.configuration || checked, id); deployment.dirty = false; deployment.approved = false;
      deployment.notice = "部署登记已保存；工具仍需单独启用。";
      void loadProjectTools();
    } catch (error) {
      if (!deploymentSelected(current, id) || deployment.generation !== generation || appSessionExpired([{ status: "rejected", reason: error }])) return;
      deployment.error = error.status === 409
        ? `${error.message || "登记已在别处更新。"} 当前编辑已保留，请重新读取后核对并确认保存。`
        : (error.message || "保存部署登记未完成。");
      if (error.status === 409) deployment.approved = false;
    } finally {
      if (current === projectTools) {
        deployment.saving = false;
        if (deploymentSelected(current, id)) renderProjectToolDialog(current.tools.find((tool) => tool.id === id));
      }
    }
  }
  function comfyDeploymentField(label, key, draft, options = {}) {
    const input = document.createElement(options.select ? "select" : "input");
    input.id = `comfy-deployment-${key}`; input.name = key;
    if (options.select) {
      options.select.forEach(([value, copy]) => {
        const option = document.createElement("option"); option.value = value; option.textContent = copy; input.append(option);
      });
      input.value = String(draft[key]);
    } else {
      input.type = options.type || "text"; input.value = String(draft[key] ?? "");
      if (options.min !== undefined) input.min = String(options.min);
      if (options.max !== undefined) input.max = String(options.max);
      if (options.placeholder) input.placeholder = options.placeholder;
      if (options.inputMode) input.inputMode = options.inputMode;
    }
    input.disabled = Boolean(options.disabled);
    const labelNode = document.createElement("label"); labelNode.htmlFor = input.id; labelNode.textContent = label;
    if (options.pickDirectory) {
      const row = appElement("div", "", "comfy-deployment-path-row");
      const picker = appElement("button", "选择目录", "button compact secondary directory-picker");
      picker.type = "button"; picker.disabled = Boolean(options.disabled);
      picker.addEventListener("click", () => requestProjectDirectory(options.toolID, key, input));
      row.append(input, picker); labelNode.append(row);
      return { label: labelNode, input, picker };
    }
    labelNode.append(input);
    return { label: labelNode, input };
  }
  function requestProjectDirectory(toolID, field, input) {
    if (!window.chrome?.webview) {
      projectToolsFeedback("请在桌面版工作站中选择项目目录；浏览器模式可继续手填路径。", true);
      return;
    }
    const requestID = `project-directory-${Date.now()}-${++directoryPickerSequence}`;
    pendingDirectoryPickers.set(requestID, { input, value: input.value, toolID, field });
    input.disabled = true;
    window.chrome.webview.postMessage({ type: "pick-project-directory", request_id: requestID, tool_id: toolID, field, initial_path: input.value });
  }
  function renderDeployment(tool) {
    const current = projectTools, id = tool.id, spec = deploymentDescriptor(id), deployment = current[spec.state];
    const section = appElement("section", "", "comfy-deployment");
    const heading = appElement("div", "", "comfy-deployment-heading");
    heading.append(appElement("strong", "本机部署登记"), appElement("span", id === "yue" ? "登记已准备好的独立 YuE 运行环境。审核清单可留空，由宿主在确认保存时生成。" : "只登记已经准备好的本机目录；不会下载环境或运行安装脚本。审核清单可按本机预览指南生成。"));
    section.append(heading);
    if (deployment.loading && !deployment.loaded) {
      section.append(appElement("p", "正在读取已保存的部署登记…", "comfy-deployment-note"));
      return section;
    }
    if (deployment.error) section.append(appElement("p", deployment.error, "comfy-deployment-error"));
    if (deployment.notice) section.append(appElement("p", deployment.notice, "comfy-deployment-note"));
    const server = deployment.server;
    if (!server) {
      section.append(appElement("p", "部署登记暂时不可读取。关闭后重新打开此工具即可重试。", "comfy-deployment-note"));
      return section;
    }
    const draft = deployment.draft || (deployment.draft = normalizeDeployment(server.configuration, id));
    const readOnly = server.read_only === true, fieldsDisabled = readOnly || deployment.saving || deployment.loading;
    if (readOnly) section.append(appElement("p", server.reason || "请先停用工具并处理未完成任务，再修改部署登记。", "comfy-deployment-readonly"));
    else if (server.reason) section.append(appElement("p", server.reason, "comfy-deployment-note"));
    const form = document.createElement("form"); form.className = "comfy-deployment-form"; form.noValidate = true;
    const primary = appElement("div", "", "comfy-deployment-primary");
    const fields = [
      [`${spec.name} 安装目录`, "runtime", { placeholder: `例如 E:\\Tools\\${spec.name}`, pickDirectory: true, toolID: id }],
      ["模型目录", "models", { placeholder: `例如 E:\\Models\\${spec.name}`, pickDirectory: true, toolID: id }],
      ["工作流目录", "workflows", { placeholder: "包含 registry.json 的目录", pickDirectory: true, toolID: id }],
      [id === "yue" ? "审核清单（选填，留空由宿主生成）" : "审核清单", "manifest", { placeholder: id === "yue" ? "已有清单可填写；留空自动生成" : "相对安装目录或宿主私有绝对路径" }]
    ];
    if (id === "yue") fields.push(["FFmpeg 程序", "ffmpeg", { placeholder: "已审核的 ffmpeg.exe 绝对路径" }]);
    if (id === "comfyui") fields.push(["自定义节点目录（需单独授权）", "custom_nodes", { placeholder: "留空禁用，启用前请审核 data/resources/comfyui/custom_nodes", pickDirectory: true, toolID: id }]);
    if (id === "comfyui") fields.push(["有权限的外部模型库", "model_library", { placeholder: "例如 F:\\AI_Comfyui模型库；读取 image/video 下的模型", pickDirectory: true, toolID: id }]);
    fields.forEach(([label, key, options]) => {
      const field = comfyDeploymentField(label, key, draft, { ...options, disabled: fieldsDisabled });
      field.input.id = `${spec.prefix}-deployment-${key}`; field.label.htmlFor = field.input.id;
      field.input.addEventListener("input", () => updateDeploymentDraft(id, key, field.input.value, current)); primary.append(field.label);
    });
    form.append(primary);
    const advanced = document.createElement("details"); advanced.className = "comfy-deployment-advanced"; advanced.open = deployment.advancedOpen === true;
    advanced.addEventListener("toggle", () => { deployment.advancedOpen = advanced.open; });
    advanced.append(appElement("summary", "运行细节"));
    const secondary = appElement("div", "", "comfy-deployment-secondary");
    const secondaryFields = [
      ["Python 相对路径", "python", {}], ["入口相对路径", "entry", {}], ["前端相对路径", "frontend", {}],
      ["回环端口", "port", { type: "number", min: 1024, max: 65535, inputMode: "numeric" }],
      ["闲置停止秒数", "idle_seconds", { type: "number", min: 0, max: 9223372036, inputMode: "numeric" }],
      ["计算设备", "device", { select: [["cpu", "CPU"], ["cuda", "CUDA GPU"]] }], ["CUDA 设备编号", "cuda_device", { type: "number", min: 0, max: 64, inputMode: "numeric" }]
    ];
    secondaryFields.forEach(([label, key, options]) => {
      const hidden = key === "cuda_device" && draft.device !== "cuda";
      const field = comfyDeploymentField(label, key, draft, { ...options, disabled: fieldsDisabled });
      field.input.id = `${spec.prefix}-deployment-${key}`; field.label.htmlFor = field.input.id;
      field.label.hidden = hidden;
      field.input.addEventListener("input", () => updateDeploymentDraft(id, key, field.input.value, current));
      field.input.addEventListener("change", () => {
        if (key === "device") { deployment.advancedOpen = true; updateDeploymentDraft(id, key, field.input.value, current); renderProjectToolDialog(tool); }
      });
      secondary.append(field.label);
    });
    advanced.append(secondary, appElement("p", `闲置停止秒数填 0 时，沿用默认 ${spec.idleMinutes} 分钟。`, "comfy-deployment-note")); form.append(advanced);
    const actions = appElement("div", "", "project-tool-actions comfy-deployment-actions");
    const reload = appElement("button", deployment.loading ? "正在读取…" : "重新读取", "button compact secondary");
    reload.type = "button"; reload.disabled = deployment.loading || deployment.saving;
    reload.addEventListener("click", () => void loadDeployment(id, current));
    const approval = document.createElement("label"), checkbox = document.createElement("input"), approvalCopy = appElement("span", "确认这些运行文件和工作流已审核");
    approval.className = "project-tool-approval"; checkbox.type = "checkbox"; checkbox.checked = deployment.approved === true; checkbox.disabled = fieldsDisabled;
    approval.append(checkbox, approvalCopy);
    checkbox.addEventListener("change", () => { deployment.approved = checkbox.checked; updateDeploymentSave(current); });
    form.addEventListener("submit", (event) => { event.preventDefault(); void saveDeployment(id, current); });
    actions.append(reload, approval); form.append(actions); section.append(form);
    section.append(appElement("p", id === "yue" ? "保存仅登记部署；由宿主核验工作流和 FFmpeg 摘要，不启动后端、不启用工具。路径仅供本机主人管理。" : "保存仅登记部署，不启动后端、不启用工具。路径仅供本机主人管理。", "comfy-deployment-note"));
    return section;
  }
  function renderRVCProfiles(tool) {
    const profiles = Array.isArray(tool.voice_profiles) ? tool.voice_profiles.filter((profile) => profile && typeof profile.label === "string" && profile.label.trim()) : [];
    const voices = appElement("div", "", "project-tool-permissions project-tool-voices");
    voices.append(appElement("strong", "可选声线"));
    if (!profiles.length) {
      voices.append(appElement("span", "尚未登记声线。登记完成后，大肥鱼可在聊天任务中选择对应声线。"));
      return voices;
    }
    const list = appElement("div", "", "project-tool-voice-list");
    profiles.forEach((profile) => {
      const label = appElement("span", profile.label.trim(), "project-tool-voice");
      if (typeof profile.id === "string") label.title = profile.id;
      list.append(label);
    });
    voices.append(list);
    return voices;
  }
  function renderComfyWorkflows(tool) {
    const workflows = comfyWorkflows(tool);
    const section = appElement("div", "", "project-tool-permissions project-tool-workflows");
    section.append(appElement("strong", "已登记工作流"));
    if (!workflows.length) {
      section.append(appElement("span", "尚未登记工作流，工具不会把没有工作流的状态显示为可用。"));
      return section;
    }
    section.append(appElement("span", "仅展示工作流名称；启用且本机后端就绪后，才会在获准的图像任务中调用。"));
    const list = appElement("div", "", "project-tool-workflow-list");
    workflows.forEach((workflow) => {
      const item = appElement("span", workflow.label.trim(), "project-tool-workflow");
      item.title = workflow.id.trim();
      list.append(item);
    });
    section.append(list);
    return section;
  }
  function renderYuEBackend(tool) {
    const section = appElement("div", "", "project-tool-permissions project-tool-workflows");
    section.append(appElement("strong", "作曲后端"));
    if (!tool.runtime_ready) {
      section.append(appElement("span", "工具包可以先安装；管理员登记并核验官方 YuE 本机后端后才可启用。"));
      return section;
    }
    section.append(appElement("span", "仅使用宿主登记的官方本机后端。模型、模板和运行环境不会随发行包复制。"));
    return section;
  }
  function renderStationSpeechBackend(tool) {
    const section = appElement("div", "", "project-tool-permissions project-tool-workflows");
    section.append(appElement("strong", "语音后端"));
    if (!tool.runtime_ready) {
      section.append(appElement("span", "工具包可以先安装；管理员登记并核验本机语音后端和声线后才可启用。"));
      return section;
    }
    section.append(appElement("span", "使用宿主登记的本机语音后端。未指定声线时选用已登记的默认声线。"));
    return section;
  }
  function renderStationSpeechVoices(tool) {
    const voices = Array.isArray(tool?.speech_voices) ? tool.speech_voices.filter((voice) => voice && typeof voice.id === "string" && voice.id.trim() && typeof voice.label === "string" && voice.label.trim()) : [];
    const section = appElement("div", "", "project-tool-permissions project-tool-voices");
    section.append(appElement("strong", "已登记声线"));
    if (!voices.length) {
      section.append(appElement("span", "尚未登记可用声线。后端登记完成后，聊天任务才能选择明确的声线。"));
      return section;
    }
    const list = appElement("div", "", "project-tool-voice-list");
    voices.forEach((voice) => {
      const label = appElement("span", voice.label.trim() + (voice.default === true ? "（默认）" : ""), "project-tool-voice");
      label.title = voice.id.trim();
      list.append(label);
    });
    section.append(list);
    return section;
  }
  function renderAudioCppRegistration(tool) {
    const section = appElement("div", "", "project-tool-permissions project-tool-workflows");
    section.append(appElement("strong", "本机登记"));
    section.append(appElement("span", tool?.runtime_ready ? "已读取宿主登记的回环服务和模型摘要。修改登记前请先停止 audio.cpp。" : "选择现有的 station-audio-cpp.json，工作站只复制登记文件并核对其中的程序与模型；不会复制模型。"));
    if (tool?.runtime_ready) return section;
    const form = document.createElement("form"); form.className = "comfy-deployment-form"; form.noValidate = true;
    const label = appElement("label", "audio.cpp 登记文件路径"), input = document.createElement("input");
    input.type = "text"; input.placeholder = "E:\\Agent\\projects\\freetime\\AI_tools\\Voice-audio-cpp\\station-audio-cpp.json"; input.autocomplete = "off"; input.spellcheck = false;
    const approval = appElement("label", "", "project-tool-approval"), checkbox = document.createElement("input");
    checkbox.type = "checkbox"; approval.append(checkbox, document.createTextNode("确认只登记本机路径和哈希，不发送或上传模型"));
    const button = appElement("button", "登记并核对", "button compact primary"); button.type = "submit";
    form.append(label, approval, button); label.append(input);
    form.addEventListener("submit", async (event) => {
      event.preventDefault();
      if (!checkbox.checked || !input.value.trim()) return;
      button.disabled = true; button.textContent = "正在核对…";
      try { await request("/api/local/project-tools/audio-cpp/deployment", { method: "PUT", body: JSON.stringify({ registration_path: input.value.trim(), approved: true }) }); await loadProjectTools(); }
      catch (error) { projectToolsFeedback(error.message || "audio.cpp 登记失败", true); }
      finally { button.disabled = false; button.textContent = "登记并核对"; }
    });
    section.append(form);
    return section;
  }
  function projectToolPDFNote(tool) {
    if (!tool || !tool.installed) return "安装后会检查 DOCX 导出 PDF 所需的本地环境。";
    if (!tool.runtime_ready) return "本地运行环境未就绪，暂不能导出 PDF。";
    if (tool.pdf_ready === true) return "PDF 导出环境已就绪。";
    if (tool.update_available) return "当前版本尚未准备 PDF 导出环境；停用后更新工具即可检查新版本。";
    return "当前版本尚未确认 PDF 导出环境；DOCX 仍可创建，导出 PDF 前会再次检查。";
  }
  function obsDeploymentSelected(current = projectTools) {
    return activeView === "project-tools" && deploymentSelected(current, "obs-preview");
  }
  function invalidateOBSDeploymentView(current = projectTools) {
    const deployment = current.obsDeployment;
    deployment.generation += 1; deployment.loading = false; deployment.approved = false;
  }
  function validOBSDeploymentView(view) {
    return view && !Array.isArray(view) && typeof view.revision === "string" && view.revision.length > 0
      && view.version === "33.0.1" && view.archive_sha256 === "0d9436451c2d772b33428e3fdae9776f071895c335de17283176306fb72651d3"
      && ["missing", "installed", "invalid"].includes(view.state) && typeof view.installed === "boolean"
      && view.installed === (view.state === "installed") && typeof view.read_only === "boolean" && typeof view.restart_required === "boolean"
      && (view.virtual_camera_registration === undefined || ["registered", "missing", "unknown"].includes(view.virtual_camera_registration))
      && (view.reason === undefined || typeof view.reason === "string");
  }
  function renderCurrentOBSDeployment(current) {
    if (obsDeploymentSelected(current)) renderProjectToolDialog(current.tools.find((tool) => tool.id === "obs-preview"));
  }
  async function loadOBSDeployment(current = projectTools, explicit = false) {
    const deployment = current.obsDeployment;
    if (!obsDeploymentSelected(current) || deployment.loading || deployment.saving || (deployment.needsRefresh && !explicit)) return;
    const generation = ++deployment.generation;
    deployment.loading = true; deployment.readable = false; deployment.error = "";
    renderCurrentOBSDeployment(current);
    try {
      const view = await request("/api/local/project-tools/obs-preview/deployment");
      if (!obsDeploymentSelected(current) || deployment.generation !== generation) return;
      if (!validOBSDeploymentView(view)) throw new Error("专用输出安装状态响应无效，请刷新后重试。");
      deployment.server = view; deployment.readable = true; deployment.needsRefresh = false; deployment.approved = false; deployment.notice = "";
    } catch (error) {
      if (!obsDeploymentSelected(current) || deployment.generation !== generation || appSessionExpired([{ status: "rejected", reason: error }])) return;
      deployment.error = error.status === 403 ? "当前登录没有专用输出安装管理权限；路径草稿已保留。" : error.message || "无法读取专用输出安装状态。";
    } finally {
      if (current === projectTools && deployment.generation === generation) { deployment.loading = false; renderCurrentOBSDeployment(current); }
    }
  }
  async function installOBSDeployment(current = projectTools) {
    const deployment = current.obsDeployment, server = deployment.server;
    if (!obsDeploymentSelected(current) || deployment.loading || deployment.saving || !deployment.readable || deployment.needsRefresh || !server || server.state !== "missing" || server.read_only || !deployment.approved) return;
    const archivePath = deployment.archivePath.trim();
    if (!/^[A-Za-z]:[\\/].+\.zip$/i.test(archivePath)) {
      deployment.error = "请输入本机 Windows ZIP 文件的绝对路径。"; renderCurrentOBSDeployment(current); return;
    }
    const generation = ++deployment.generation;
    deployment.saving = true; deployment.error = ""; deployment.notice = "";
    renderCurrentOBSDeployment(current);
    try {
      const view = await request("/api/local/project-tools/obs-preview/deployment", { method: "PUT", body: JSON.stringify({ revision: server.revision, archive_path: archivePath, approved: true }) });
      if (current !== projectTools) return;
      if (!obsDeploymentSelected(current) || deployment.generation !== generation) { deployment.needsRefresh = true; return; }
      if (!validOBSDeploymentView(view) || !view.installed) { deployment.needsRefresh = true; throw new Error("安装结果尚未确认，请刷新专用输出状态；路径草稿已保留。"); }
      deployment.server = view; deployment.readable = true; deployment.approved = false;
      deployment.notice = "专用输出已安装。";
    } catch (error) {
      if (current !== projectTools) return;
      if (!obsDeploymentSelected(current) || deployment.generation !== generation) { deployment.needsRefresh = true; return; }
      if (appSessionExpired([{ status: "rejected", reason: error }])) return;
      deployment.approved = false;
      if (error.status === 409) { deployment.readable = false; deployment.needsRefresh = true; }
      deployment.error = error.status === 409 ? `${error.message || "安装状态已变化。"} 请刷新后重新确认；路径草稿已保留。` : error.status === 403 ? "当前登录没有专用输出安装管理权限；路径草稿已保留。" : error.message || "专用输出安装失败，路径草稿已保留。";
    } finally {
      if (current === projectTools) { deployment.saving = false; renderCurrentOBSDeployment(current); }
    }
  }
  function renderOBSDeployment() {
    const current = projectTools, deployment = current.obsDeployment, server = deployment.server;
    const section = appElement("section", "", "comfy-deployment obs-output-deployment"); section.id = "obs-output-deployment";
    const heading = appElement("div", "", "comfy-deployment-heading");
    heading.append(appElement("strong", "专用节目输出"), appElement("span", "为本应用准备独立 OBS 运行环境；下方只读预览连接的是你已有的 OBS，两者用途独立。")); section.append(heading);
    if (deployment.error) section.append(appElement("p", deployment.error, "comfy-deployment-error"));
    if (deployment.notice) section.append(appElement("p", deployment.notice, "comfy-deployment-note"));
    if (deployment.loading) section.append(appElement("p", "正在核验本机安装状态…", "comfy-deployment-note"));
    if (deployment.needsRefresh) section.append(appElement("p", "安装操作已返回，请使用顶栏“刷新”核对最新状态；当前路径草稿已保留。", "comfy-deployment-note"));
    if (!server) { section.append(appElement("p", "等待主人读取安装状态。读取失败时可用顶栏“刷新”重试。", "comfy-deployment-note")); return section; }
    if (server.installed) {
      section.append(appElement("p", server.restart_required ? "OBS 33.0.1 已安装 · 重启应用后可启动专用输出。" : "OBS 33.0.1 已安装 · 专用输出文件已核验。", "comfy-deployment-note"));
      const cameraStatus = {
        registered: "Windows 已登记 OBS 虚拟摄像头。直播伴侣接收画面与音频需单独核对。",
        missing: "Windows 尚未登记 OBS 虚拟摄像头。需按 OBS 官方方式安装虚拟摄像头后再连接直播伴侣。",
        unknown: "暂时无法核对 Windows 中的 OBS 虚拟摄像头登记。"
      }[server.virtual_camera_registration];
      if (cameraStatus) section.append(appElement("p", cameraStatus, "comfy-deployment-note"));
      return section;
    }
    const version = appElement("p", "仅接受官方 Windows x64 ZIP · OBS 33.0.1，由宿主核验固定 SHA-256。", "comfy-deployment-note");
    const release = appElement("a", "查看官方下载页"); release.href = "https://github.com/obsproject/obs-studio/releases/tag/33.0.1"; release.target = "_blank"; release.rel = "noopener noreferrer";
    version.append(document.createTextNode(" "), release); section.append(version);
    if (server.reason) section.append(appElement("p", server.reason, server.read_only ? "comfy-deployment-readonly" : "comfy-deployment-note"));
    if (server.state === "invalid") section.append(appElement("p", "已检测到的专用环境未通过核验，请按当前状态处理后重试。", "comfy-deployment-note"));
    const form = document.createElement("form"); form.className = "comfy-deployment-form"; form.noValidate = true;
    const label = appElement("label", "本机官方 ZIP 绝对路径"), input = document.createElement("input");
    input.type = "text"; input.id = "obs-output-archive-path"; input.name = "archive_path"; input.value = deployment.archivePath; input.placeholder = "C:\\Downloads\\OBS-Studio-33.0.1-Windows-x64.zip"; input.autocomplete = "off"; input.spellcheck = false;
    input.disabled = deployment.loading || deployment.saving || server.read_only; label.htmlFor = input.id; label.append(input);
    input.addEventListener("input", () => { if (deployment.saving) return; deployment.archivePath = input.value; deployment.approved = false; const approval = $("#obs-output-approved"); if (approval) approval.checked = false; updateDeploymentSave(current); });
    const approval = appElement("label", "", "project-tool-approval"), checkbox = document.createElement("input");
    checkbox.type = "checkbox"; checkbox.id = "obs-output-approved"; checkbox.checked = deployment.approved; checkbox.disabled = input.disabled || !deployment.readable || deployment.needsRefresh || server.state !== "missing";
    checkbox.addEventListener("change", () => { deployment.approved = checkbox.checked; updateDeploymentSave(current); });
    approval.append(checkbox, document.createTextNode("确认从此本机 ZIP 安装专用输出；安装不授予直播权限。"));
    form.append(label, approval); form.addEventListener("submit", (event) => { event.preventDefault(); void installOBSDeployment(current); }); section.append(form);
    section.append(appElement("p", "安装只校验并解压此 ZIP；不会联网下载、运行脚本、启用工具、重启应用或开播。", "comfy-deployment-note"));
    return section;
  }
  function obsPreviewTool() { return projectTools.tools.find((tool) => tool && tool.id === "obs-preview") || null; }
  function decodeOBSPreviewImage(value) {
    if (typeof value !== "string" || !/^data:image\/jpeg;base64,[A-Za-z0-9+/]+={0,2}$/.test(value)) return null;
    try {
      const raw = atob(value.slice("data:image/jpeg;base64,".length));
      const bytes = Uint8Array.from(raw, (character) => character.charCodeAt(0));
      return bytes.length >= 4 && bytes[0] === 0xff && bytes[1] === 0xd8 && bytes.at(-2) === 0xff && bytes.at(-1) === 0xd9 ? bytes : null;
    } catch (_) { return null; }
  }
  function replaceOBSPreviewImage(value) {
    const preview = projectTools.obsPreview;
    if (preview.imageURL) URL.revokeObjectURL(preview.imageURL);
    preview.imageURL = "";
    const bytes = decodeOBSPreviewImage(value);
    if (bytes) preview.imageURL = URL.createObjectURL(new Blob([bytes], { type: "image/jpeg" }));
  }
  function clearOBSPreview() {
    const preview = projectTools.obsPreview;
    preview.generation += 1; window.clearTimeout(preview.timer); preview.timer = 0;
    preview.active = false; preview.loading = false; preview.applying = false; preview.polling = false; preview.starting = false; preview.stopping = false;
    replaceOBSPreviewImage(""); preview.scene = ""; preview.observedAt = ""; preview.obsStatus = null;
  }
  function applyOBSPreview(payload) {
    const preview = projectTools.obsPreview;
    if (!payload || typeof payload !== "object") return;
    preview.configured = payload.configured === true;
    preview.port = Number.isInteger(Number(payload.port)) && Number(payload.port) > 0 && Number(payload.port) <= 65535 ? Number(payload.port) : 4455;
    preview.configRevision = Number.isFinite(Number(payload.config_revision)) ? Number(payload.config_revision) : 0;
    preview.enabled = payload.enabled === true;
    preview.active = payload.active === true;
    preview.scene = typeof payload.scene === "string" ? payload.scene.slice(0, 180) : "";
    preview.observedAt = typeof payload.observed_at === "string" ? payload.observed_at.slice(0, 80) : "";
    if (preview.active && payload.obs_status) preview.obsStatus = payload.obs_status;
    if (preview.active && payload.image_data) {
      replaceOBSPreviewImage(payload.image_data);
    } else if (!preview.active) {
      window.clearTimeout(preview.timer); preview.timer = 0; preview.polling = false;
      replaceOBSPreviewImage(""); preview.scene = ""; preview.observedAt = ""; preview.obsStatus = null;
    }
  }
  function scheduleOBSPreviewFrame() {
    const preview = projectTools.obsPreview;
    window.clearTimeout(preview.timer);
    if (activeView !== "project-tools" || document.hidden || !preview.active || !preview.enabled || preview.polling || preview.stopping) return;
    preview.timer = window.setTimeout(() => void requestOBSPreview("frame", true), 1500);
  }
  async function loadOBSPreview(current = projectTools) {
    const tool = current.tools.find((item) => item && item.id === "obs-preview");
    if (!tool || !tool.installed) { clearOBSPreview(); return; }
    const preview = current.obsPreview;
    if (preview.loading) return;
    preview.loading = true;
    const generation = preview.generation;
    try {
      const value = await request("/api/local/project-tools/obs-preview/preview");
      if (current !== projectTools || generation !== preview.generation) return;
      applyOBSPreview(value);
    } catch (error) {
      if (current !== projectTools || generation !== preview.generation) return;
      clearOBSPreview();
      if (error.status === 401 || error.status === 403) { state.csrf = ""; showConnection(); return; }
      current.obsPreview.error = error.message || "无法读取 OBS 预览状态。";
    } finally {
      if (current === projectTools && generation === preview.generation) { preview.loading = false; renderProjectTools(); scheduleOBSPreviewFrame(); }
    }
  }
  function updateOBSPreviewPanel() {
    const panel = $("#obs-preview-panel"), tool = obsPreviewTool();
    if (panel && tool) panel.replaceWith(renderOBSPreview(tool));
  }
  async function requestOBSPreview(action, background = false, form = null) {
    const current = projectTools, tool = obsPreviewTool(), preview = current.obsPreview;
    if (!tool || !tool.installed || ((preview.polling || preview.applying) && action !== "stop")) return;
    if (action === "frame" && (!preview.active || activeView !== "project-tools")) return;
    if (action === "start") { preview.generation += 1; preview.starting = true; }
    if (action === "stop") { preview.generation += 1; window.clearTimeout(preview.timer); preview.timer = 0; preview.stopping = true; }
    const generation = preview.generation;
    preview.polling = action === "frame";
    if (preview.polling) {
      const inspect = $("#obs-preview-inspect");
      if (inspect) inspect.disabled = true;
    }
    preview.applying = action !== "frame";
    preview.error = "";
    if (!background) renderProjectTools();
    try {
      const body = { action };
      if (action === "configure") {
        const port = Number(form?.port?.value || 0);
        const password = String(form?.password?.value || "");
        if (!Number.isInteger(port) || port < 1 || port > 65535) throw new Error("请输入 1 到 65535 之间的本机回环端口。");
        if (!password) throw new Error("请填写 OBS WebSocket 密码；保存后不会再次显示。");
        body.port = port; body.password = password; body.config_revision = preview.configRevision;
      }
      const value = await request("/api/local/project-tools/obs-preview/preview", { method: "POST", body: JSON.stringify(body) });
      if (current !== projectTools || generation !== preview.generation) return;
      applyOBSPreview(value);
      if (action === "configure" && form) form.password.value = "";
      if (action === "stop") projectToolsFeedback("已停止 OBS 预览。画面不会保存在浏览器中。");
      if (action === "start") projectToolsFeedback("正在显示 OBS 当前节目画面。");
    } catch (error) {
      if (current !== projectTools || generation !== preview.generation) return;
      if (error.status === 401 || error.status === 403) { clearOBSPreview(); state.csrf = ""; showConnection(); return; }
      preview.error = error.message || "OBS 预览操作未完成。";
      if (action === "stop" || action === "frame") { clearOBSPreview(); updateOBSPreviewPanel(); }
    } finally {
      if (current === projectTools && generation === preview.generation) {
        preview.polling = false; preview.starting = false; if (action !== "frame") preview.applying = false;
        if (action === "frame") updateOBSPreviewPanel(); else renderProjectTools();
        scheduleOBSPreviewFrame();
      }
    }
  }
  function stopOBSPreviewOnLeave() {
    const preview = projectTools.obsPreview;
    const shouldStop = preview.active || preview.starting;
    clearOBSPreview();
    if (!shouldStop || !state.csrf) return;
    request("/api/local/project-tools/obs-preview/preview", { method: "POST", body: JSON.stringify({ action: "stop" }) }).catch(() => {});
  }
  function standaloneOBSControls(current) {
    const box = appElement("div", "", "project-tool-permissions native-project-settings");
    const info = appElement("span", "在单独的窗口输入端口和密码。可同时打开多个窗口，不共用工作站已保存的凭据。");
    info.setAttribute("role", "status");
    const open = appElement("button", "打开独立预览", "button compact secondary");
    open.type = "button";
    open.disabled = current.loading || Boolean(current.applying);
    const send = body => request("/api/local/project-tools/obs-preview/window", { method: "POST", body: JSON.stringify(body) });
    open.onclick = async () => {
      open.disabled = true;
      info.textContent = "正在核对 obs-preview…";
      try {
        const selected = await send({ action: "inspect" });
        if (!open.isConnected || current !== projectTools) return;
        if (!window.confirm(["打开独立 OBS 节目预览 " + selected.version + "？", "仅打开可信来源的工具。", selected.directory, "Tool.exe SHA-256", selected.binary].join("\n"))) {
          info.textContent = "已取消打开。"; return;
        }
        info.textContent = "正在打开独立窗口…";
        await send({ action: "open", selected });
        info.textContent = "窗口已打开。可再次打开以预览其他实例。";
      } catch (e) { info.textContent = e.message; }
      finally { open.disabled = false; }
    };
    box.append(appElement("strong", "独立 OBS 节目预览"), info, open);
    return box;
  }
  function renderOBSPreview(tool) {
    return window.renderOBSPanel(tool, projectTools.obsPreview, requestOBSPreview, appElement);
  }
  let toolFileOffset = 0, toolFilesLoading = false;
  const selectedToolFiles = new Set();
  function updateFileSelection(){ $("#tool-files-delete").disabled=toolFilesLoading||!selectedToolFiles.size; $("#tool-files-delete").textContent=`删除选中文件（${selectedToolFiles.size}）`; const boxes=[...$("#tool-files-list").querySelectorAll("input[type=checkbox]")]; $("#tool-files-select-all").checked=boxes.length>0&&boxes.every(x=>x.checked); $("#tool-files-select-all").indeterminate=boxes.some(x=>x.checked)&&!boxes.every(x=>x.checked); }
  function selectToolPanel(panel) {
    projectTools.panel = panel;
    if (panel !== "files") projectTools.catalogPanel = panel;
    $("#project-tool-tabs").hidden = panel === "files";
    $("#tool-files-panel").hidden = panel !== "files";
    $("#project-tools-list").hidden = panel !== "public";
    $("#app-tools-panel").hidden = panel !== "applications";
    $("#agent-tools-panel").hidden = panel !== "agent";
    $("#tool-files-tab").textContent = panel === "files" ? "返回工具列表" : "工具缓存与产物";
    $("#tool-files-tab").setAttribute("aria-expanded", String(panel === "files"));
    for (const [id, name] of projectToolTabs) {
      const selected = panel === name;
      $("#" + id).setAttribute("aria-selected", String(selected)); $("#" + id).tabIndex = selected ? 0 : -1;
    }
    refreshProjectToolsPanel();
  }
  function refreshProjectToolsPanel() {
    if (projectTools.panel === "agent") return loadAgentTools();
    if (projectTools.panel === "files") return loadToolFiles(false);
    if (projectTools.panel === "applications") return loadApplicationTools();
    return loadProjectTools();
  }
  function renderAgentToolsList(view) {
    const list = $("#agent-tools-list");
    list.replaceChildren(...view.items.map((item) => {
      const button = appElement("button", "", "button secondary");
      button.type = "button";
      button.setAttribute("aria-pressed", String(item.id === view.selected));
      button.append(appElement("strong", item.name), appElement("small", item.script || "未找到 Python 入口"));
      button.dataset.agentTool = item.id;
      button.addEventListener("click", () => { void selectAgentTool(view, item.id); });
      return button;
    }));
  }
  async function loadAgentTools() {
    const view = projectTools.agent, status = $("#agent-tools-status"), refresh = $("#project-tools-refresh");
    if (view.loading || !state.home?.initialized) return;
    view.loading = true;
    refresh.disabled = true;
    refresh.textContent = "读取中…";
    status.textContent = "正在读取自制工具…";
    try {
      const data = await request(agentToolsRoute);
      if (view !== projectTools.agent) return;
      view.items = data.tools || [];
      view.runner = Boolean(data.runner_available);
      const selected = view.items.find((item) => item.id === view.selected)?.id || view.items[0]?.id || "";
      const count = view.items.length ? `已登记 ${view.items.length} 项` : "还没有登记的自制工具。让 Agent 创建并登记共享工具后，可在这里查看。";
      status.textContent = count + (data.skipped ? ` · ${data.skipped} 项登记或目录无法读取` : "");
      if (selected) {
        if (!view.busy || view.selected !== selected) await selectAgentTool(view, selected);
        else renderAgentToolResult(view);
      } else {
        view.selected = "";
        view.detailRequest++;
        window.clearTimeout(view.timer);
        renderAgentToolsList(view);
        $("#agent-tool-detail").hidden = true;
      }
    } catch (error) {
      if (view === projectTools.agent) status.textContent = error.message;
    } finally {
      view.loading = false;
      if (view === projectTools.agent && projectTools.panel === "agent") {
        refresh.disabled = false;
        refresh.textContent = "刷新";
      }
    }
  }
  async function selectAgentTool(view, id) {
    if (view.busy && view.selected === id) return;
    const current = ++view.detailRequest;
    const restore = view.tool?.id === id;
    const script = restore ? $("#agent-tool-script").value : "";
    const currency = restore ? $("#agent-tool-currency").value : "";
    window.clearTimeout(view.timer);
    view.selected = id;
    view.tool = null;
    view.busy = false;
    const focused = document.activeElement?.dataset.agentTool;
    renderAgentToolsList(view);
    if (focused) {
      const target = [...$("#agent-tools-list").children].find((button) => button.dataset.agentTool === focused);
      target?.focus({ preventScroll: true });
    }
    $("#agent-tool-detail").hidden = true;
    try {
      const data = await request(`${agentToolsRoute}/${encodeURIComponent(id)}`);
      if (view !== projectTools.agent || current !== view.detailRequest) return;
      view.tool = data.tool;
      view.run = data.latest;
      const tool = view.tool;
      $("#agent-tool-name").textContent = tool.name;
      $("#agent-tool-entry").textContent = tool.entry;
      $("#agent-tool-script").replaceChildren(...(tool.scripts || []).map((name) => new Option(name, name)));
      $("#agent-tool-script").value = tool.scripts?.includes(script) ? script : tool.script || "";
      const currencies = tool.currencies || [];
      $("#agent-tool-currency").replaceChildren(...currencies.map((code) => new Option({ USD: "USD · 美元", EUR: "EUR · 欧元" }[code] || code, code)));
      if (currencies.includes(currency)) $("#agent-tool-currency").value = currency;
      if (!restore) $("#agent-tool-args").value = "";
      $("#agent-tool-usage").textContent = tool.usage || "";
      $("#agent-tool-usage").hidden = !tool.usage;
      $("#agent-tool-readme").textContent = tool.readme || "";
      $("#agent-tool-readme").hidden = !tool.readme;
      $("#agent-tool-docs").hidden = !tool.readme && !tool.usage;
      if (!restore) $("#agent-tool-docs").open = false;
      $("#agent-tool-source").hidden = !tool.script;
      if (!restore) $("#agent-tool-source").open = false;
      $("#agent-tool-detail").hidden = false;
      agentToolNotice("");
      renderAgentToolResult(view);
      if ($("#agent-tool-source").open) void loadAgentToolSource(view);
      scheduleAgentToolRun(view);
    } catch (error) {
      if (view === projectTools.agent && current === view.detailRequest) $("#agent-tools-status").textContent = error.message;
    }
  }
  async function loadAgentToolSource(view) {
    const script = $("#agent-tool-script").value, current = view.detailRequest;
    const status = $("#agent-tool-source-status"), code = $("#agent-tool-source-code");
    if (!view.tool || !script || $("#agent-tool-source").hidden) return;
    code.hidden = true;
    status.hidden = false;
    status.textContent = "正在读取入口源码…";
    const stillSelected = () => view === projectTools.agent && view.detailRequest === current && $("#agent-tool-script").value === script;
    try {
      const data = await request(`${agentToolsRoute}/${encodeURIComponent(view.selected)}/source?script=${encodeURIComponent(script)}`);
      if (!stillSelected()) return;
      code.textContent = data.source;
      code.hidden = false;
      status.hidden = true;
    } catch (error) {
      if (stillSelected()) status.textContent = error.message;
    }
  }
  function agentToolUsesRate(view) {
    return Boolean(view.tool?.source_url && $("#agent-tool-script").value === view.tool.script);
  }
  function agentToolNotice(text, error = false) {
    const notice = $("#agent-tool-notice");
    notice.textContent = text;
    notice.hidden = !text;
    notice.dataset.error = String(error);
  }
  function renderAgentToolResult(view) {
    if (!view.tool) return;
    const running = view.run?.state === "running", locked = view.busy || running;
    const runnable = Boolean(view.tool.script && view.runner), rate = agentToolUsesRate(view);
    $("#agent-tool-currency-field").hidden = !rate;
    $("#agent-tool-args-field").hidden = rate || !view.tool.script;
    $("#agent-tool-script").disabled = locked || !view.tool.script;
    $("#agent-tool-currency").disabled = locked;
    $("#agent-tool-args").disabled = locked;
    $("#agent-tool-run").disabled = locked || !runnable;
    $("#agent-tool-cancel").hidden = !running;
    $("#agent-tool-cancel").disabled = view.busy;
    $("#agent-tool-availability").textContent = !view.tool.script ? "项目中暂未找到可执行的 Python 脚本。" :
      !view.runner ? "Windows 隔离 Python 或测试记录暂不可用。" :
      rate ? "测试时读取中国银行公开牌价，再交给脚本离线解析。" : "脚本在独立临时目录内运行，项目文件只读。";
    const result = $("#agent-tool-result");
    result.hidden = !view.run;
    if (!view.run) return;
    const run = view.run;
    const labels = { running: "运行中", completed: "执行成功", failed: "执行失败", cancelled: "已停止", timed_out: "运行超时", interrupted: "因工作站重启中断", needs_review: "测试记录保存失败" };
    result.dataset.state = run.state;
    const exit = ["completed", "failed"].includes(run.state) ? ` · 退出码 ${run.exit_code}` : "";
    const details = labels[run.state] || "状态待确认";
    const status = `${details}${exit}${run.truncated ? " · 仅显示输出末尾" : ""}`;
    if ($("#agent-tool-result-state").textContent !== status) $("#agent-tool-result-state").textContent = status;
    const output = $("#agent-tool-output");
    if (output.textContent !== (run.output || "")) output.textContent = run.output || "";
    output.hidden = !run.output;
  }
  function scheduleAgentToolRun(view) {
    window.clearTimeout(view.timer);
    if (activeView !== "project-tools" || projectTools.panel !== "agent" || view.run?.state !== "running") return;
    view.timer = window.setTimeout(() => { void updateAgentToolRun(view, false); }, 900);
  }
  async function updateAgentToolRun(view, cancel) {
    const current = view.detailRequest;
    if (!view.run || view.busy) return;
    const url = `${agentToolsRoute}/${encodeURIComponent(view.selected)}/runs/${encodeURIComponent(view.run.id)}`;
    if (cancel) {
      view.busy = true;
      renderAgentToolResult(view);
    }
    try {
      const run = await request(url, { method: cancel ? "DELETE" : "GET" });
      if (view !== projectTools.agent || view.detailRequest !== current || (!cancel && view.busy)) return;
      view.run = run;
      agentToolNotice(cancel && run.state === "running" ? "正在停止测试…" : "");
    } catch (error) {
      if (view === projectTools.agent && view.detailRequest === current) agentToolNotice(error.message, true);
    } finally {
      if (view === projectTools.agent && view.detailRequest === current && (cancel || !view.busy)) {
        view.busy = false;
        renderAgentToolResult(view);
        scheduleAgentToolRun(view);
      }
    }
  }
  async function startAgentToolRun(event) {
    event.preventDefault();
    const view = projectTools.agent, current = view.detailRequest;
    if (!view.tool?.script || !view.runner || view.busy || view.run?.state === "running") return;
    const rate = agentToolUsesRate(view);
    const argLines = $("#agent-tool-args").value;
    const body = { request_key: newRequestID(), script: $("#agent-tool-script").value };
    if (rate) body.currency = $("#agent-tool-currency").value;
    else if (argLines) body.args = argLines.replace(/\n$/, "").split("\n");
    view.busy = true;
    agentToolNotice(rate ? "正在读取牌价并准备测试…" : "正在启动隔离测试…");
    renderAgentToolResult(view);
    try {
      const run = await request(`${agentToolsRoute}/${encodeURIComponent(view.selected)}/runs`, { method: "POST", body: JSON.stringify(body) });
      if (view !== projectTools.agent || view.detailRequest !== current) return;
      view.run = run;
      agentToolNotice("");
    } catch (error) {
      if (view === projectTools.agent && view.detailRequest === current) agentToolNotice(error.message, true);
    } finally {
      if (view === projectTools.agent && view.detailRequest === current) {
        view.busy = false;
        renderAgentToolResult(view);
        scheduleAgentToolRun(view);
      }
    }
  }
  async function loadApplicationTools() {
    const current = projectTools, panel = $("#app-tools-panel");
    if (current.appToolsLoading || !state.home?.initialized) return;
    current.appToolsLoading = true;
    panel.setAttribute("aria-busy", "true");
    $("#project-tools-refresh").disabled = true;
    if (!panel.childElementCount) panel.append(appElement("p", "正在读取应用工具…", "project-tools-empty"));
    const labels = {
      wechat: ["会话与消息读取", "文字、图片、语音、视频和文件收发", "通讯录与群管理", "视频号账号内解析"],
      douyin: ["作品、评论与网页内容读取", "点赞；评论回复待核验", "创作者作品管理与发布"],
      bilibili: ["稿件与评论读取", "账号授权与视频发布"]
    };
    const wechatLabels = { "share-reader": "微信分享解析", "music": "微信音乐与投递" };
    try {
      const [catalog, config, registration, grants] = await Promise.allSettled([
        request("/api/local/apps/catalog"), request("/api/local/project-tools/applications"), request("/api/apps"), request("/api/local/tool-grants")
      ]);
      const registered = new Set((appRows(registration, "items") || []).map((row) => row.id));
      if (current !== projectTools) return;
      if (catalog.status === "rejected") throw catalog.reason;
      const cards = (catalog.value.applications || []).map((app) => {
        const card = appElement("article", "", "app-tool-group");
        const head = appElement("div", "", "app-tool-group-heading");
        if (!registered.has(app.id)) {
          head.append(appElement("h3", app.name || app.id));
          const note = registration.status === "rejected" ? "暂时无法核对应用登记，请刷新。" :
            app.detached ? "已撤下，请在应用中心重新登记。" :
            componentPreviewNote(app) || (app.source_available || app.install_state === "installed" ? "仅有源码副本，工作站尚未登记应用工具。" : "未发现已登记的应用工具。");
          card.append(head, appElement("p", note, "local-vision-note"));
          return card;
        }
        const manage = appElement("button", ["wechat", "douyin", "bilibili"].includes(app.id) ? "打开工作台" : "应用中心", "button compact secondary");
        manage.type = "button";
        manage.setAttribute("aria-label", ["wechat", "douyin", "bilibili"].includes(app.id) ? `打开${app.name || app.id}工作台` : `在应用中心管理${app.name || app.id}工具`);
        manage.addEventListener("click", () => {
          if (app.id === "wechat") openLegacyWechatConsole();
          else if (app.id === "douyin" || app.id === "bilibili") openApplicationWorkbench(app.id);
          else { setActiveView("apps"); $("#apps-tab").focus(); }
        });
        head.append(appElement("h3", app.name || app.id), manage);
        if (app.switch !== "on") {
          const note = app.switch === "off" ? "应用已暂停。可在应用中心恢复授权。" :
            app.switch === "not_connected" ? "尚未连接账号，请在工作台配置账号与权限。" : "应用状态暂不可用，请刷新。";
          card.append(head, appElement("p", note, "local-vision-note"));
          return card;
        }
        const capabilities = appElement("ul", "", "app-tool-capabilities");
        for (const label of labels[app.id] || []) capabilities.append(appElement("li", label));
        card.append(head, appElement("p", "工作台功能范围，实际操作以当前账号授权为准。", "local-vision-note"), capabilities);
        if (app.id === "wechat" && config.status === "fulfilled") {
          for (const live of config.value.wechat || []) {
            if (!wechatLabels[live.id] || !live.backends?.length) continue;
            const detail = appElement("details", "", "app-tool-settings-summary");
            detail.append(appElement("summary", wechatLabels[live.id]), toolBackendDetails(live, false));
            card.append(detail);
          }
        }
        if (app.id === "wechat") {
          if (config.status === "rejected") card.append(appElement("p", "微信独有工具状态暂不可读；公共工具请在“公共工具”标签管理。", "local-vision-note"));
          else if (!config.value.wechat?.length) card.append(appElement("p", "微信当前没有独有工具；文档工坊、分享读取、媒体理解、音乐等公共工具请在“公共工具”标签管理。", "local-vision-note"));
        }
        return card;
      });
      state.toolGrants = grants.status === "fulfilled" ? grants.value : null;
      cards.forEach((card, index) => {
        const app = catalog.value.applications[index];
        const old = state.toolGrants?.sources?.some((grant) => grant.app_id === app.id);
        if (!app.source_binding && !old) return;
        const details = appElement("details", "", "app-tool-settings-summary");
        details.dataset.sourceApp = app.id;
        details.open = Array.from(panel.querySelectorAll("details[open]")).some((row) => row.dataset.sourceApp === app.id);
        details.append(appElement("summary", "源码和开发副本"), toolSourceSettings(app, current, true));
        card.append(details);
      });
      panel.replaceChildren(...(cards.length ? cards : [appElement("p", "没有可显示的应用工具。", "project-tools-empty")]));
    } catch (error) {
      if (current === projectTools) panel.replaceChildren(appElement("p", error.message, "project-tools-empty"));
    } finally {
      if (current === projectTools) {
        current.appToolsLoading = false;
        panel.setAttribute("aria-busy", "false");
        if (current.panel === "applications") $("#project-tools-refresh").disabled = false;
      }
    }
  }
  async function loadToolFiles(append) {
    if (toolFilesLoading) return; toolFilesLoading = true;
    const status = $("#tool-files-status"), list = $("#tool-files-list");
    $("#tool-files-refresh").disabled = true; $("#tool-files-more").disabled = true; status.textContent = "正在读取本机文件…";
    try {
      const params = new URLSearchParams({ q: $("#tool-files-query").value, kind: $("#tool-files-kind").value, offset: String(append ? toolFileOffset : 0), limit: "100" });
      const data = await request("/api/local/tool-files?" + params);
      if (!append) {list.replaceChildren();selectedToolFiles.clear();}
      for (const file of data.files) {
        const row = appElement("article", "", "tool-file-row");
        const selection=document.createElement("input"); selection.type="checkbox"; selection.className="tool-file-check"; selection.dataset.fileId=file.id; selection.setAttribute("aria-label","选择 "+file.name);
        selection.addEventListener("change",()=>{if(selection.checked)selectedToolFiles.add(file.id);else selectedToolFiles.delete(file.id);row.classList.toggle("is-selected",selection.checked);updateFileSelection();});row.append(selection);
        const content=appElement("div","","tool-file-content");
        const heading=appElement("div","","tool-file-heading");heading.append(appElement("strong",file.name),appElement("span",`${file.kind} · ${(file.bytes/1048576).toFixed(2)} MB · ${new Date(file.modified).toLocaleString()}`,"tool-file-meta"));content.append(heading);
        const source=appElement("p",`来源：${file.source}`,"tool-file-source");source.title=file.source;content.append(source);
        if(file.job_id)content.append(appElement("p",`任务：${file.job_id}${file.state ? " · "+file.state : ""}`,"tool-file-meta"));
        const storedName=file.path.split(/[\\/]/).pop();
        if(storedName!==file.name)content.append(appElement("p",`磁盘文件名：${storedName}（按内容哈希存储，原始名称如上）`,"tool-file-meta"));
        content.append(appElement("p",file.path,"tool-file-path"));row.append(content);
        const open=appElement("button","定位文件","button compact secondary tool-file-locate");open.type="button";open.title="在文件资源管理器中选中实际文件";
        open.addEventListener("click",async()=>{open.disabled=true;try{await request("/api/local/tool-files/open",{method:"POST",body:JSON.stringify({id:file.id})});}catch(error){status.textContent=error.message;}finally{open.disabled=false;}});
        row.append(open);list.append(row);
      }
      toolFileOffset = data.next_offset; $("#tool-files-more").hidden = toolFileOffset < 0;
      status.textContent = `${data.total} 个文件 · ${(data.bytes / 1073741824).toFixed(2)} GB。仅显示正式素材与产物；任务临时文件不在此列。${data.warnings.length ? "部分目录不可读，清单不完整。" : ""}`;
    } catch(error) {status.textContent=error.message;} finally {toolFilesLoading=false;$("#tool-files-refresh").disabled=false;$("#tool-files-more").disabled=false;updateFileSelection();}
  }
  function renderProjectTools() {
    const list = $("#project-tools-list"), current = projectTools;
    list.setAttribute("aria-busy", String(current.loading || Boolean(current.applying)));
    if (current.panel === "public") {
      $("#project-tools-refresh").disabled = current.loading || Boolean(current.applying);
      $("#project-tools-refresh").textContent = current.loading ? "扫描中…" : "扫描 / 重载";
    }
    if (current.loading && !current.tools.length) {
      list.replaceChildren(appElement("p", "正在扫描公共工具目录…", "project-tools-empty"));
      return;
    }
    if (!current.tools.length) {
      list.replaceChildren(appElement("p", "尚未发现公共工具。将工具包解压到 publictools 目录后，点击扫描。", "project-tools-empty"));
      return;
    }
    list.replaceChildren(...current.tools.map((tool) => {
      const [status] = projectToolStatus(tool);
      const card = appElement("button", "", "project-tool-card");
      card.type = "button"; card.dataset.tool = tool.id;
      card.setAttribute("aria-label", `管理${tool.name || tool.id}`);
      const heading = appElement("div", "", "tool-card-heading");
      const mark = appElement("span", (tool.name || "工").slice(0, 1), "project-tool-mark");
      mark.setAttribute("aria-hidden", "true");
      heading.append(mark, appElement("strong", tool.name || tool.id));
      card.append(heading, appElement("span", status, "tool-card-status"));
      if (tool.backends?.length) card.append(toolCardBackends(tool));
      card.append(appElement("span", "设置与资源", "tool-card-link"));
      card.addEventListener("click", () => {
        if (current.openID === "obs-preview") invalidateOBSDeploymentView(current);
        current.openID = tool.id; renderProjectToolDialog(tool);
        $("#tool-dialog").showModal();
        renderLiveSafety();
        updateDeploymentSave(current);
        if (deploymentDescriptor(tool.id)) void loadDeployment(tool.id, current);
        if (tool.id === "obs-preview") void loadOBSDeployment(current);
        if (tool.id === "media-understanding" && tool.installed) void loadLocalVision(current);
      });
      return card;
    }));
    const selected = current.tools.find((tool) => tool.id === current.openID);
    if (selected && $("#tool-dialog").open) renderProjectToolDialog(selected);
  }
  function renderProjectToolDialog(tool) {
    const current = projectTools, body = $("#tool-dialog-body"), scroll = body.scrollTop;
    $("#tool-dialog-title").textContent = tool.name || tool.id;
    let visionSave = $("#local-vision-save");
    if (!visionSave) {
      visionSave = appElement("button", "保存视觉设置", "button compact primary"); visionSave.id = "local-vision-save"; visionSave.type = "button";
      visionSave.addEventListener("click", () => { void saveLocalVision(); });
      $("#tool-dialog .app-dialog-actions").append(visionSave);
    }
    updateLocalVisionSave(current);
    let deploymentSave = $("#local-deployment-save");
    if (!deploymentSave) {
      deploymentSave = appElement("button", "保存部署", "button compact primary"); deploymentSave.id = "local-deployment-save"; deploymentSave.type = "button";
      deploymentSave.addEventListener("click", () => { if (projectTools.openID === "obs-preview") void installOBSDeployment(); else if (deploymentDescriptor(projectTools.openID)) void saveDeployment(projectTools.openID); });
      $("#tool-dialog .app-dialog-actions").append(deploymentSave);
    }
    updateDeploymentSave(current);
    $("#tool-dialog-feedback").append($("#project-tools-feedback"));
    body.replaceChildren(projectToolDetails(tool, current));
    body.scrollTop = scroll;
    $("#tool-dialog-refresh").disabled = current.loading || Boolean(current.applying);
    $("#tool-dialog-refresh").textContent = current.loading ? "刷新中…" : "刷新";
  }
  function toolSourceSettings(tool, current, application = false) {
    const panel = appElement("div", "", "project-tool-permissions");
    panel.append(appElement("strong", "Agent 源码权限"));
    const grants = state.toolGrants;
    if (!grants) {
      panel.append(appElement("span", "授权记录暂时不可读，请刷新。"));
      return panel;
    }
    const installed = application ? Boolean(tool.source_binding) : tool.enabled;
    const packageIdentity = application
      ? { app_id: tool.id, package_digest: tool.digest, source_binding: tool.source_binding }
      : { plugin_id: tool.id, package_digest: tool.installed_digest, revision: tool.revision };
    const scopes = [["main", "主聊天"], ["bilibili", "B 站工作台"], ["douyin", "抖音工作台"]];
    if (application) {
      panel.append(appElement("span", "只开放随包源码和应用内工具声明。账号登录、平台操作和程序替换需另行授权。"),
        appElement("span", "在相应工作区的 projects/app-sources 下创建副本，保留 Connected Apps 中已有的修改。"));
    } else {
      panel.append(appElement("span", "仅限当前已启用的安装版本。停用或更新后需重新授权。"),
        appElement("span", "副本保存在相应工作区的 projects/tool-sources 中。"));
    }
    panel.append(appElement("span", "需开启家目录文件权限。收回授权后，已复制的文件仍归工作区管理。"));
    const previous = grants.sources || [];
    const controls = [];
    if (!application) {
      const targets = current.wechatTargets || [];
      for (const target of targets) {
        scopes.push(["wechat", "微信 " + target.account + " · " + target.thread, target]);
      }
      for (const old of previous) {
        if (old.scope !== "wechat" || old.plugin_id !== tool.id || targets.some((target) => target.source_binding === old.source_binding)) continue;
        scopes.push(["wechat", "微信旧授权 " + old.source_binding.slice(0, 8), { source_binding: old.source_binding, unavailable: true }]);
      }
    }
    let explained = false;
    for (const [scope, label, target] of scopes) {
      if (application && scope !== "main" && scope !== tool.id) continue;
      if (target && !explained) {
        panel.append(appElement("strong", "微信会话"),
          appElement("span", "仅绑定的本人可在所选会话发起请求。群内回复对全群可见。副本存入微信会话项目目录，需另开项目写入。使用独立工具创建副本还需在「项目目录授权」给工作站微信勾选「新建文件」。"));
        explained = true;
      }
      const enabled = installed && !target?.unavailable;
      const identity = target ? { ...packageIdentity, source_binding: target.source_binding } : packageIdentity;
      const match = (item) => item.scope === scope && (application ? item.app_id : item.plugin_id) === tool.id &&
        (!target || target.source_binding === item.source_binding);
      const old = previous.find(match);
      const active = old && enabled && Object.entries(identity).every(([key, value]) => old[key] === value);
      const row = appElement("label", "", "switch-row");
      const select = document.createElement("select");
      select.setAttribute("aria-label", (application ? tool.name + " · " : "") + label + "源码权限");
      select.add(new Option("关闭", "off"));
      if (old && !active) select.add(new Option("旧授权已失效", "stale", false, true));
      if (enabled) {
        select.add(new Option("只读安装包", "read"));
        if (!target || target.write) select.add(new Option("读取并创建开发副本", "checkout"));
      }
      if (active) select.value = old.checkout ? "checkout" : "read";
      select.disabled = current.loading || Boolean(current.applying) || (!enabled && !old);
      controls.push(select);
      select.addEventListener("change", async () => {
        if (select.value === "stale") return;
        const sources = previous.filter((item) => !match(item));
        if (select.value !== "off") sources.push({ ...identity, scope, checkout: select.value === "checkout" });
        controls.forEach((control) => { control.disabled = true; });
        try {
          const saved = await request("/api/local/tool-grants", { method: "PUT", body: JSON.stringify({ ...grants, sources }) });
          if (current !== projectTools) return;
          state.toolGrants = saved;
          renderToolGrants();
          if (application) await loadApplicationTools(); else renderProjectTools();
          projectToolsFeedback(label + "源码权限已保存。新的授权从下一条消息生效。");
        } catch (error) {
          if (current !== projectTools) return;
          if (application) await loadApplicationTools(); else await loadProjectTools();
          projectToolsFeedback(error.message || "源码权限未能保存。", true);
        }
      });
      row.append(appElement("span", label), select);
      panel.append(row);
    }
    if (!application && !current.wechatTargets?.length) {
      panel.append(appElement("span", current.wechatTargets ? "如需在微信中查读源码，请先绑定本人并为对应会话开启项目读取。" : "微信会话列表暂不可用，请刷新后核对授权。"));
    }
    return panel;
  }
  async function saveNativeProject(tool, decision, output = false) {
    const current = projectTools;
    if (current.loading || current.applying) return;
    current.applying = tool.id;
    projectToolsFeedback("");
    renderProjectTools();
    try {
      const route = output && tool.native_tts ? "/api/local/project-tools/audio-cpp/native/synthesize"
        : tool.native_comfy ? "/api/local/project-tools/comfyui/native"
        : tool.native_reader || tool.native_rvc || tool.native_voice || tool.native_media || tool.native_asr ? "/api/local/project-tools/" + tool.id + "/native"
        : output ? "/api/local/project-tools/document-workshop/output"
        : tool.id === "audio-workshop" ? "/api/local/project-tools/audio-workshop/native"
        : tool.id === "document-workshop" ? "/api/local/project-tools/document-workshop/native" : "";
      const permission = route ? workshopScopes(tool, output).find((scope) => scope.caller === decision.caller) : tool.native_project;
      await request(route || "/api/local/project-tools/project-development/native", {
        method: "PUT", body: JSON.stringify({ revision: permission.revision, ...(tool.native_comfy ? { music: tool.id === "yue" } : {}), ...decision })
      });
      if (current !== projectTools) return;
      projectToolsFeedback(decision.action === "disable" ? "已停用独立工具。" : "已保存授权，新请求按所选范围调用。");
    } catch (error) {
      if (current === projectTools) projectToolsFeedback(error.message, true);
    } finally {
      if (current === projectTools) {
        await loadProjectTools();
        current.applying = "";
        renderProjectTools();
      }
    }
  }
  const projectOperations = { server_mkdir: "建目录", server_write: "新建文件", server_edit: "编辑文件", server_copy: "复制文件", server_move: "移动文件", server_rename: "重命名文件", copy_directory: "复制目录", move_directory: "移动目录", rename_directory: "重命名目录", server_windows_process: "在临时副本中隔离运行", server_delete: "可恢复删除文件", server_restore: "原位恢复文件", delete_directory: "可恢复删除目录", restore_directory: "原位恢复目录", recursive: "允许递归处理目录", permanent_file: "永久删除文件", permanent_directory: "永久删除目录", permanent_recursive: "允许递归永久删除" };
  function nativeProjectTasks(project, caller, label, retired = false) {
    const container = appElement("div", "", "native-project-tasks");
    const rows = appElement("div", "");
    const notice = appElement("span", "");
    notice.setAttribute("role", "status");
    const call = (action, extra) => request("/api/local/project-tools/project-development/tasks" + (retired ? "/history" : ""), {
      method: "POST", body: JSON.stringify({ caller, revision: project.revision, action, ...extra })
    });
    const button = (title, run) => {
      const el = appElement("button", title, "button compact secondary");
      el.type = "button";
      el.addEventListener("click", async () => {
        if (container.getAttribute("aria-busy") === "true") return;
        container.setAttribute("aria-busy", "true");
        el.disabled = true;
        notice.textContent = "";
        try { await run(); }
        catch (error) { notice.textContent = error.message; }
        finally { el.disabled = false; container.setAttribute("aria-busy", "false"); }
      });
      return el;
    };
    const supportsControl = project.task_controls === true;
    const includesRuns = project.writes?.[caller]?.includes("server_windows_process");
    const task = (item) => {
      const row = appElement("div", "", "native-project-task");
      const header = appElement("span", [new Date(item.at).toLocaleString(), item.version, item.task_id].filter(Boolean).join(" · "));
      const status = appElement("span", retired ? "已失效的授权" : item.recorded ? "已有回执，请查询结果。" : "请求已登记，尚未收到回执。");
      const controls = appElement("div", "", "native-project-rights");
      const output = appElement("div", "", "native-project-output");
      const showOutput = async (stream, offset = 0, previous = []) => {
        output.replaceChildren();
        const page = await call("output", { task_id: item.task_id, output: { stream, offset } });
        const data = page.result;
        const label = stream === "stderr" ? "错误输出" : "标准输出";
        const caption = appElement("span", label + " · " + (data.bytes ? (data.offset + 1) + "–" + (data.offset + data.bytes) + " / " + data.file_bytes + " 字节" : "无内容") + (data.encoding === "base64" ? " · Base64" : ""));
        const text = appElement("pre", "");
        text.textContent = data.content;
        text.tabIndex = 0;
        text.setAttribute("aria-label", label);
        const nav = appElement("div", "", "native-project-rights");
        if (previous.length) nav.append(button("上一页", () => showOutput(stream, previous.at(-1), previous.slice(0, -1))));
        if (page.continuation) nav.append(button("下一页", () => showOutput(stream, page.continuation.offset, [...previous, offset])));
        nav.append(button("收起输出", () => output.replaceChildren()));
        output.append(caption, text, nav);
      };
      const inspect = async (action, confirmation, taskID = item.task_id) => {
        output.replaceChildren();
        if (retired) {
          controls.replaceChildren(refresh);
          status.textContent = "正在核对历史记录…";
        }
        let r;
        try { r = await call(action, { task_id: taskID, confirmation }); }
        catch (error) {
          if (retired) status.textContent = "未核实，请重新预览。";
          throw error;
        }
        const states = { pending: "等待执行", in_progress_or_unknown: "执行中或结果待核对", needs_review: "需核对", completed: "已完成", partial: "已分段保存", cancelled: "已取消", failed: "未完成", rejected: "无法确认" };
        const directory = r.effective_parameters?.directory || r.directory;
        const permanent = r.effective_parameters?.permanent || r.permanent;
        const kind = directory ? r.operation?.replace(/^server_/, "") + "_directory" : r.operation;
        const op = permanent ? (directory ? projectOperations.permanent_directory : projectOperations.permanent_file) :
          projectOperations[kind] || projectOperations[r.operation];
        const params = retired ? r : r.effective_parameters;
        const run = r.operation === "server_windows_process";
        const path = run && params?.program ? params.source + "/" + params.program :
          params?.source ? params.source + " → " + params.path : params?.path;
        const pending = ["pending", "in_progress_or_unknown", "needs_review"].includes(r.state);
        const detail = r.error_code === "not_deleted" ? "原件仍在，未删除" :
          r.error_code === "not_published" ? (r.operation === "server_restore" ? "未恢复到原位置，副本保留" : "新内容未提交，原件已核对") : r.error_code;
        const progress = r.progress?.total > 0 ? r.progress.processed + "/" + r.progress.total + (r.progress.unit === "bytes" ? " 字节" : " 项") : "";
        status.textContent = [op, path, directory && (directory.entries + " 项，" + (directory.recursive ? "递归处理" : "空目录")), permanent && r.state === "partial" ? "已部分删除，剩余内容需重新预览" : states[r.state] || "未知", progress, detail,
          pending && r.cancel_requested ? "已请求取消，请继续查询" : ""].filter(Boolean).join(" · ");
        if (run && r.process) status.textContent += " · 退出码 " + r.process.exit_code;
        if (run && r.cleanup_pending) status.textContent += " · 临时文件待清理";
        if (r.operation === "server_delete" && r.state === "completed" && r.effective_parameters?.restore_id) {
          status.textContent += " · 原删除任务号 " + r.effective_parameters.restore_id + " · SHA-256 " + r.effective_parameters.expected_sha256;
        }
        if (permanent) {
          const confirmed = retired ? r.confirmed : r.manifest;
          status.textContent += " · 无法恢复。已确认移除 " + (confirmed?.length || 0) + " 项。";
          if (confirmed?.length) status.textContent += confirmed.map((entry) => entry.path === "." ? path : path + "/" + entry.path).join("、");
        }
        controls.replaceChildren(refresh);
        if (retired) {
          if (r.backup) status.textContent += (r.backup.directory ? " · 已核验目录副本 " : " · 已核验旧副本 ") + r.backup.bytes + " 字节 · SHA-256 " + r.backup.sha256 +
            " · 相对工作站数据目录 " + r.backup.relative_to_data + "。如需取回，请复制到空闲位置，保留原副本。";
          if (taskID !== item.task_id) status.textContent += " · 首次复制任务 " + taskID;
          if (run) {
            const review = r.run_review;
            const outcome = { busy: "运行或清理中，请稍后刷新", cancelled: "已取消运行", timeout: "运行超时", failed: "运行失败", exited: "程序已退出" };
            if (review?.authorization_lost) status.textContent += " · 运行授权已失效";
            status.textContent += " · " + (outcome[review?.status] || "未核实退出结果");
            if (Number.isInteger(review?.exit_code)) status.textContent += " · 退出码 " + review.exit_code;
            if (review?.profile_pending) status.textContent += " · 隔离配置清理失败";
            if (review?.copy === "absent" && !r.cleanup?.removed) status.textContent += " · 无残留运行副本";
            if (review?.copy === "unknown" && review.status !== "busy") status.textContent += " · 未核实运行副本";
          }
          if (r.cleanup?.removed) status.textContent += run ? " · 已清理临时副本，原项目保留。" : " · 已清理旧暂存，项目文件保留。";
          else if (r.cleanup?.confirmation) {
            const confirm = appElement("label", "");
            const check = appElement("input", "");
            check.type = "checkbox";
            confirm.append(check, document.createTextNode(run ? "删除本次运行的临时副本及其中的改动，无法恢复" : "放弃这次传输的 " + r.cleanup.bytes + " 字节暂存，清理后无法续传"));
            const remove = button(run ? "确认清理临时副本" : "确认清理暂存", () => check.checked && inspect("cleanup", r.cleanup.confirmation, taskID));
            remove.disabled = true;
            check.addEventListener("change", () => { remove.disabled = !check.checked; });
            controls.append(confirm, remove);
          } else if (r.initial_task_id) {
            controls.append(button("核对首次复制和暂存", () => inspect("preview", undefined, r.initial_task_id)));
          } else if (r.segmented) status.textContent += " · 此记录没有可安全清理的暂存。";
          return;
        }
        if (supportsControl && r.operation === "server_copy" && r.state === "partial") {
          controls.append(button("核对复制进度", () => inspect("probe_copy")));
          status.textContent += action === "probe_copy" ? " · 已核对当前暂存进度" : " · 此为该批回执，可核对当前进度";
        }
        if (run && r.process && project.process_enabled) {
          controls.append(button("标准输出", () => showOutput("stdout")), button("错误输出", () => showOutput("stderr")));
        }
        if (!pending || !supportsControl) return;
        if (!r.cancel_requested) controls.append(button("请求取消", () => inspect("cancel")));
        if (!run && r.state !== "pending" && r.operation !== "server_mkdir") {
          const confirm = appElement("label", "");
          const check = appElement("input", "");
          check.type = "checkbox";
          confirm.append(check, document.createTextNode("原工具进程已退出，允许核对结果并在必要时恢复原件"));
          const recover = button("核对中断", () => check.checked && inspect("recover"));
          recover.disabled = true;
          check.addEventListener("change", () => { recover.disabled = !check.checked; });
          controls.append(confirm, recover);
        }
      };
      const refresh = retired ? button("核对旧任务", () => inspect("preview")) : button("查询结果", () => inspect("status"));
      controls.append(refresh);
      row.append(header, status, controls, output);
      return row;
    };
    const load = async (cursor) => {
      const page = await call("list", { cursor });
      if (!cursor) rows.replaceChildren();
      rows.append(...page.items.map(task));
      if (!rows.childElementCount) notice.textContent = retired ? "没有可核对的旧任务。" : includesRuns ? "当前授权下还没有项目任务。" : "当前授权下还没有写入任务。";
      more.replaceChildren();
      if (page.next_cursor) more.append(button("更早的任务", () => load(page.next_cursor)));
    };
    const more = appElement("div", "");
    container.append(button(label + (retired ? " · 查看旧任务" : includesRuns ? " · 查看项目任务" : " · 查看写入任务"), () => load("")), notice, rows, more);
    return container;
  }
  function nativeComfySettings(tool, current) {
    const music = tool.id === "yue";
    const box = appElement("div", "", "project-tool-permissions native-project-settings");
    const busy = current.loading || Boolean(current.applying);
    const labels = { station: "主聊天", bilibili: "B 站", douyin: "抖音", wechat: "微信本人私聊" };
    box.append(appElement("strong", music ? "独立 YuE 作曲 · 按入口授权" : "独立 ComfyUI · 按入口授权"),
      appElement("span", "仅允许可信的本机服务和工作流。媒体权限开启后，新请求可提交任务。用任务编号查进度或请求取消。停用授权不会停止已提交的任务。"),
      appElement("span", music ? "翻唱需为同一入口授权项目读取，提交会把指定的 PCM16 WAV 复制到本机 YuE2 服务。保存 FLAC 需允许项目新建并安装 FFmpeg。微信仅限已绑定的本人私聊。" : "另存 PNG 或 MP4 需在「项目开发」为同一入口授权新建文件。微信还需绑定本人并允许该私聊回复，另存时须允许私聊项目读写。"));
    const choices = appElement("div", "", "native-project-choices");
    for (const scope of workshopScopes(tool)) {
      const { caller, approved, active, review } = scope, name = labels[caller];
      const row = appElement("div", "", "native-project-scope");
      row.append(appElement("strong", name));
      if (scope.unavailable) row.append(appElement("span", "授权记录无法读取，请核对本机数据目录。"));
      else if (active) row.append(appElement("span", "已批准 · " + scope.resources));
      else if (approved) row.append(appElement("span", "请停用后重新核对本机进程和工具版本。"));
      if (approved) {
        const stop = appElement("button", "停用" + name + "生成授权", "button compact secondary");
        stop.type = "button";
        stop.disabled = busy;
        stop.onclick = () => void saveNativeProject(tool, { action: "disable", caller });
        row.append(stop);
      } else if (review) {
        const port = appElement("input", ""), dir = appElement("input", "");
        port.type = "number"; port.min = "1"; port.max = "65535"; port.required = true; port.value = "8188";
        port.setAttribute("aria-label", name + "本机端口");
        dir.type = "text"; dir.placeholder = "工作流目录，留空使用内置模板";
        dir.setAttribute("aria-label", name + "工作流目录");
        const check = appElement("button", "核对工作流", "button compact secondary");
        const allow = appElement("button", "批准" + name + "生成", "button compact primary");
        const status = appElement("span", ""), list = appElement("div", "", "native-project-output");
        status.setAttribute("role", "status");
        check.type = allow.type = "button";
        port.disabled = dir.disabled = check.disabled = busy;
        allow.disabled = true;
        const selected = new Set();
        let verified;
        function clear() {
          verified = null;
          allow.disabled = true;
          selected.clear();
          list.replaceChildren();
          status.textContent = "";
        }
        dir.addEventListener("input", clear);
        port.addEventListener("input", clear);
        check.addEventListener("click", async () => {
          clear();
          if (!port.reportValidity()) return;
          const options = { music, port: Number(port.value), directory: music ? "" : dir.value.trim().replace(/^"|"$/g, "") };
          check.disabled = port.disabled = dir.disabled = true;
          status.textContent = "正在核对本机服务…";
          try {
            const data = await request("/api/local/project-tools/comfyui/native/inspect", { method: "POST", body: JSON.stringify(options) });
            if (current !== projectTools || !row.isConnected) return;
            const { tool: pkg, backend, workflows } = data.info;
            if (pkg.descriptor !== tool.native_comfy.manifest) throw new Error("工具版本已变化，请刷新。");
            verified = { ...options, stamp: data.stamp };
            status.textContent = "127.0.0.1:" + options.port + " · 进程 " + backend.PID + " · " + pkg.directory + " · 清单 SHA-256 " + pkg.descriptor;
            for (const w of workflows) {
              const label = appElement("label", ""), box = appElement("input", "");
              box.type = "checkbox";
              box.onchange = () => {
                if (box.checked) selected.add(w.id); else selected.delete(w.id);
                allow.disabled = !selected.size;
              };
              label.append(box, document.createTextNode(" " + w.label + " · " + (w.output_kind === "audio" ? "音乐" : w.output_kind === "video" ? "视频" : "图片")));
              const detail = appElement("details", "");
              detail.append(appElement("summary", w.id + " · 参数和指纹"),
                appElement("span", "ComfyUI " + w.comfyui_version + " · " + w.fingerprint));
              for (const p of w.parameters) {
                const line = [p.label + " (" + p.id + ")", p.kind, p.required ? "必填" : "", p.enum?.join("、"),
                  p.minimum != null ? "最小 " + p.minimum : "", p.maximum != null ? "最大 " + p.maximum : "", p.max_length ? "最长 " + p.max_length : ""];
                detail.append(appElement("div", line.filter(Boolean).join(" · ")));
              }
              list.append(label, detail);
            }
          } catch (err) { status.textContent = err.message; }
          finally { check.disabled = port.disabled = dir.disabled = false; }
        });
        allow.addEventListener("click", () => {
          if (verified && selected.size) void saveNativeProject(tool, { ...verified, action: "approve", caller, review, selected: [...selected] });
        });
        row.append(port);
        if (!music) row.append(dir);
        row.append(check, status, list, allow);
      }
      choices.append(row);
    }
    box.append(choices);
    return box;
  }
  const mediaServiceNames = { image: "图片分析", audio: "音频听辨", transcribe: "服务端转写" };
  const rvcChoiceLabel = v => (v.mode === "convert" ? "换声 " : "分离 ") + v.id;
  function serviceReviewFields(row, name, manifest, scope, trust, allow, busy, route, onChange) {
    const voice = route === "station-speech", rvc = route === "rvc";
    const input = appElement("input", "");
    input.type = "text";
    input.autocomplete = "off";
    input.setAttribute("aria-label", name + (rvc ? "的 RVC 配置文件" : voice ? "的声线登记文件" : "的媒体服务配置路径"));
    input.placeholder = "家目录和微信项目目录外的 JSON 完整路径";
    input.value = scope.resources || "";
    const check = appElement("button", rvc ? "核对 RVC 资源" : voice ? "核对登记声线" : "核对媒体服务", "button compact secondary");
    check.type = "button";
    check.disabled = busy;
    const details = appElement("span", "");
    details.setAttribute("role", "status");
    const services = appElement("div", "", "native-project-choices");
    const reset = () => {
      trust.checked = false;
      trust.disabled = allow.disabled = true;
      onChange(undefined);
    };
    const clear = () => {
      reset();
      details.textContent = "";
      services.replaceChildren();
    };
    clear();
    input.addEventListener("input", clear);
    check.addEventListener("click", async () => {
      clear();
      check.disabled = input.disabled = true;
      details.textContent = rvc ? "正在核对换声与分离模型…" : voice ? "正在核对声线、权重和参考文件…" : "正在核对媒体服务…";
      try {
        const source = input.value.trim().replace(/^"|"$/g, "");
        const data = await request("/api/local/project-tools/" + route + "/native/inspect", {
          method: "POST", body: JSON.stringify({ source })
        });
        const { approval } = data;
        if (approval.tool.descriptor !== manifest) throw Error("工具版本已变化，请刷新。");
        details.textContent = approval.tool.directory + " · " + approval.source + " · 配置 SHA-256 " + approval.config_sha256;
        if (voice) details.textContent += " · " + [data.device, data.project, data.runner, data.python, "Python SHA-256 " + approval.python_sha256].join(" · ");
        if (rvc) {
          details.textContent += " · " + [data.project, data.separation, data.python, "Python SHA-256 " + approval.python_sha256].filter(Boolean).join(" · ");
          if (data.unavailable?.length) details.textContent += " · 未就绪 " + data.unavailable.join("、");
        }
        const items = rvc
          ? data.choices.map((v, i) => [String(i), rvcChoiceLabel(v) + (v.mode === "convert" ? " · 说话人 " + v.speaker_id + (v.has_index ? " · 已有索引" : " · 无索引") : "")])
          : voice ? data.voices.map(v => [v.voice_id, v.label + " · " + v.voice_id + " · " + v.text_language + " · 语速 " + v.speed_min + " 至 " + v.speed_max])
          : data.services.map(v => [v.mode, mediaServiceNames[v.mode] + " · " + v.origin + " · " + v.model]);
        for (const [mode, caption] of items) {
          const label = appElement("label", "");
          const toggle = appElement("input", "");
          toggle.type = "checkbox";
          toggle.value = mode;
          toggle.addEventListener("change", () => {
            reset();
            const selected = services.querySelectorAll("input:checked");
            if (!selected.length) return;
            const grant = { ...approval };
            if (rvc) grant.selected = Array.from(selected, item => data.choices[Number(item.value)]);
            else if (voice) grant.voice_ids = Array.from(selected, item => item.value).join(",");
            else for (const item of selected) grant[item.value] = true;
            onChange(grant);
            trust.disabled = busy;
          });
          label.append(toggle, document.createTextNode(" " + caption));
          services.append(label);
          if (rvc) {
            const choice = data.choices[Number(mode)], hashes = appElement("details", "");
            hashes.style.overflowWrap = "anywhere";
            hashes.append(appElement("summary", "核对版本"), document.createTextNode("资源版本 " + choice.version + " · 程序入口 SHA-256 " + choice.engine_sha256));
            services.append(hashes);
          }
        }
      } catch (error) { details.textContent = error.message; }
      finally { input.disabled = check.disabled = false; }
    });
    row.append(input, check, details, services);
  }
  function nativeExternalSettings(tool, current) {
    const box = appElement("div", "", "project-tool-permissions native-project-settings");
    const labels = { station: "主聊天", bilibili: "B 站", douyin: "抖音", wechat: "微信本人私聊" };
    const busy = current.loading || Boolean(current.applying);
    box.append(appElement("strong", "已登记的外部工具 · 按入口授权"),
      appElement("span", "登记文件须保存在家目录和微信项目目录外。核对文件仅读取本机配置，读取 MCP 目录会连接指定服务。"),
      appElement("span", "调用参数会发给服务，返回文本交给当前 AI。外部调用可能扣费或写入数据。停用授权不会停止已提交的任务。"));
    const choices = appElement("div", "", "native-project-choices");
    for (const scope of workshopScopes(tool)) {
      const { caller, revision, review, approved, active } = scope, name = labels[caller];
      const row = appElement("div", "", "native-project-scope");
      row.append(appElement("strong", name));
      if (scope.unavailable) row.append(appElement("span", "授权记录无法读取，请核对本机数据目录。"));
      else if (approved) {
        row.append(appElement("span", active ? "已批准 · " + scope.resources : "授权失效，请停用后重新核对。"));
        const stop = appElement("button", "停用" + name + "外部工具", "button compact secondary");
        stop.type = "button"; stop.disabled = busy;
        stop.onclick = () => void saveNativeProject(tool, { action: "disable", caller });
        row.append(stop);
      } else if (review) {
        const file = appElement("input", ""), status = appElement("span", ""), list = appElement("div", "", "native-project-output");
        file.type = "text"; file.autocomplete = "off"; file.placeholder = "本机登记文件 services.json 的完整路径";
        file.setAttribute("aria-label", name + "登记文件"); status.setAttribute("role", "status");
        const check = appElement("button", "核对登记文件", "button compact secondary");
        const grant = appElement("button", "批准" + name + "所选工具", "button compact primary");
        grant.type = check.type = "button";
        const selected = new Set();
        let stamp = "";
        function lock(value) {
          file.disabled = check.disabled = value || busy;
          grant.disabled = value || busy || !stamp || !selected.size;
          list.querySelectorAll("button,input").forEach(el => el.disabled = value);
        }
        function clear() {
          stamp = ""; selected.clear(); list.replaceChildren(); status.textContent = ""; lock(false);
        }
        async function load(server) {
          if (!server) clear();
          lock(true);
          status.textContent = server ? "正在读取所选服务的目录…" : "正在核对登记文件…";
          try {
            const q = server ? { action: "page", server, stamp } : { action: "inspect", file: file.value.trim().replace(/^"|"$/g, "") };
            const data = await request("/api/local/project-tools/external-tools/native/inspect", {
              method: "POST", body: JSON.stringify({ caller, revision, review, ...q })
            });
            if (current !== projectTools || !row.isConnected) return;
            const { program, entries, servers, digest } = data.info;
            if (program.descriptor !== tool.native_reader.manifest) throw new Error("工具版本已变化，请刷新。");
            stamp = data.stamp;
            status.textContent = program.directory + " · 工具清单 SHA-256 " + program.descriptor + " · 登记文件 SHA-256 " + digest;
            list.replaceChildren();
            for (const v of entries || []) {
              const label = appElement("label", ""), toggle = appElement("input", "");
              toggle.type = "checkbox"; toggle.checked = selected.has(v.id);
              toggle.onchange = () => {
                if (toggle.checked) selected.add(v.id); else selected.delete(v.id);
                lock(false);
              };
              const text = v.server ? v.server + " / " + v.name + " · HTTP MCP" : v.name + (v.action === "start" ? " · 异步任务" : " · HTTP");
              label.append(toggle, document.createTextNode(" " + text));
              const detail = appElement("details", "");
              detail.append(appElement("summary", "工具说明与参数"), appElement("div", v.description || "无说明"), appElement("div", JSON.stringify(v.input_schema)));
              list.append(label, detail);
            }
            for (const s of servers || []) {
              if (!s.more) { list.append(appElement("span", "已读完 MCP 目录 · " + s.id)); continue; }
              const next = appElement("button", (s.loaded ? "读取下一页 · " : "读取 MCP 目录 · ") + s.id, "button compact secondary");
              next.type = "button"; next.onclick = () => void load(s.id); list.append(next);
            }
          } catch (e) { status.textContent = e.message; }
          finally { lock(false); }
        }
        file.oninput = clear; check.onclick = () => void load();
        grant.onclick = () => {
          if (stamp && selected.size) void saveNativeProject(tool, { action: "approve", caller, review, stamp, selected: [...selected] });
        };
        lock(false);
        row.append(file, check, status, list, grant);
      }
      choices.append(row);
    }
    box.append(choices);
    return box;
  }
  function nativeWorkshopSettings(tool, current) {
    if (tool.id === "external-tools" && tool.native_reader) return nativeExternalSettings(tool, current);
    const media = Boolean(tool.native_media), voice = Boolean(tool.native_voice), rvc = Boolean(tool.native_rvc);
    const reader = Boolean(tool.native_reader), asr = Boolean(tool.native_asr || tool.native_tts);
    const audio = tool.id === "audio-workshop";
    const setting = tool.native_rvc || tool.native_voice || tool.native_media || tool.native_asr || tool.native_tts || tool.native_reader || tool.native_audio || tool.native_document || tool.native_document_output;
    const { manifest, python_sha256: python } = setting;
    const box = appElement("div", "", "project-tool-permissions native-project-settings");
    const busy = current.loading || Boolean(current.applying);
    const labels = { station: "主聊天", bilibili: "B 站", douyin: "抖音", wechat: "微信本人私聊" };
    if (rvc) {
      box.append(appElement("strong", "RVC 换声与人声分离 · 按入口授权"),
        appElement("span", "先在项目开发中允许该入口读取和新建文件。填写 rvc.json 完整路径，核对程序和模型，只勾选有权使用的声线与分离模型。"),
        appElement("span", "请将可信程序、模型和配置放在家目录和微信项目目录外。成品逐轨另存 WAV，不会自动发送。部分成功时请先核对文件和操作记录。"));
    } else if (voice) {
      box.append(appElement("strong", "登记声线合成 · 按入口授权"),
        appElement("span", "先在项目开发中为该入口允许新建文件。填写本机 GPT-SoVITS 声线登记文件路径，核对运行程序后，只勾选有权使用的声线。"),
        appElement("span", "登记文件、程序和模型需放在家目录及微信项目目录外。AI 可见已选声线编号、语种和语速范围。只另存项目 WAV，不自动发送。"));
    } else if (media) {
      box.append(appElement("strong", "媒体理解 · 按入口授权"),
        appElement("span", "先在项目开发中允许该入口读取项目。核对服务地址和模型后，勾选允许的用途。只处理批准后的新请求。"),
        appElement("span", "指定素材和提示词会发往所选服务，可能计费。结果交给当前 AI。只需本机转写时请用 audio.cpp。"),
        appElement("span", "请把服务配置放在家目录和微信项目目录外。更换配置或模型后请重新授权。"));
    } else if (asr) {
      box.append(appElement("strong", "本机语音转写与合成 · 按入口授权"),
        appElement("span", "需在项目开发中批准读取。每个入口单独核对资源，只转写该项目内的 WAV，文字交给当前模型。无需新建文件或安装音频工坊。"),
        appElement("span", "合成语音另需勾选新建文件。使用 Kokoro 和 eSpeak NG 合成新 WAV，不覆盖文件，不自动发送。"),
        appElement("span", "请将引擎、发音器和模型放在项目目录外。更换资源后请停用并重新授权。"));
    } else if (reader) {
      const operation = tool.id === "web-search" ? "检索网页、读取网页或订阅" : "解析公开分享链接";
      box.append(appElement("strong", "公开联网 · 按入口授权"),
        appElement("span", "允许当前 AI 在新消息中按需" + operation + "。检索词和链接会发往公网，结果交给模型。请勿提交私人信息或含凭据的链接。停用无法撤回已发出的请求。"),
        appElement("span", "无需项目目录或文件权限。独立工作台请在各自的聊天或微信设置中另行授权。"));
    } else box.append(appElement("strong", audio ? "独立音频工坊 · 按入口剪辑" : "独立文档工坊 · 按入口查读和另存"),
      appElement("span", audio ? "仅在各自项目内裁剪整数 PCM WAV 或转为单声道，另存为新 WAV。剪辑只向模型返回处理信息，不会自动发送文件。" : "查读会将提取的文字交给当前模型。另存单独授权，可生成 Word 或修改主标题字号，含 PDF 或 OCR 的版本还可导出 PDF 或提取文字。只在本入口项目中新建文件。"));
    if (manifest) {
      box.append(appElement("span", "工具清单 SHA-256 · " + manifest));
      if (python) box.append(appElement("span", "Python 清单 SHA-256 · " + python));
    }
    else box.append(appElement("span", "请检查独立包是否完整，目录中只保留一个版本。"));
    const choices = appElement("div", "", "native-project-choices");
    const addPermission = (row, scope, output) => {
      const { caller, review, approved, active, unavailable } = scope;
      const synthesis = asr && output;
      const name = labels[caller], action = rvc ? "RVC 换声与分离" : voice ? "登记声线合成" : media ? "媒体理解" : synthesis ? "合成语音" : asr ? "转写" : reader ? "联网" : audio ? "剪辑" : output ? "另存" : "查读";
      if (unavailable) row.append(appElement("span", action + "授权记录无法读取，已拒绝接入。"));
      else if (active && rvc) {
        row.append(appElement("span", "已批准 " + scope.rvc.map(rvcChoiceLabel).join("、") + " · " + scope.resources + " · 调用时复核模型"));
      } else if (active && voice) {
        row.append(appElement("span", "已批准声线 " + scope.voice_ids.split(",").join("、") + " · " + scope.resources));
      } else if (active && media) {
        const modes = Object.keys(mediaServiceNames).filter(key => scope.media?.[key]).map(key => mediaServiceNames[key]);
        row.append(appElement("span", "已批准" + modes.join("、") + " · " + scope.resources));
      } else if (active) row.append(appElement("span", "已批准" + action + (asr ? " · " + scope.resources + " · 调用时复核资源" : "")));
      else if (approved) row.append(appElement("span", reader ? "联网授权已失效，请核对主人及工具版本。" : action + "授权已失效，请核对项目权限和工具版本。"));
      if (manifest && !review && !unavailable) row.append(appElement("span", reader ? "请核对当前主人和工具安装目录。" : action + "需在「项目开发」批准" + name + (audio || output || voice || rvc ? "读取项目并勾选新建文件。" : "访问项目目录。")));
      if (review && !active) {
        const label = appElement("label", "");
        const trust = appElement("input", "");
        trust.type = "checkbox";
        trust.disabled = busy;
        label.append(trust, document.createTextNode(" 我信任此版本的工具和运行环境，允许" + name + action));
        const allow = appElement("button", "批准" + name + action, "button compact primary");
        allow.type = "button";
        allow.disabled = true;
        let verified;
        if (media || voice || rvc) serviceReviewFields(row, name, manifest, scope, trust, allow, busy, tool.id, value => { verified = value; });
        if (asr) {
          const input = appElement("input", "");
          input.type = "text";
          input.setAttribute("aria-label", name + action + "的 audio.cpp 资源目录或 audio.json");
          input.placeholder = "资源目录或 audio.json，留空使用工具旁的资源";
          input.value = scope.resources || "";
          const check = appElement("button", synthesis ? "核对本机合成资源" : "核对本机转写资源", "button compact secondary");
          check.type = "button";
          check.disabled = busy;
          const details = appElement("span", "");
          details.setAttribute("role", "status");
          trust.disabled = true;
          const clear = () => {
            verified = undefined;
            trust.checked = false;
            trust.disabled = allow.disabled = true;
            details.textContent = "";
          };
          input.addEventListener("input", clear);
          check.addEventListener("click", async () => {
            clear();
            check.disabled = input.disabled = true;
            details.textContent = "正在核对引擎、运行库和模型…";
            try {
              const source = input.value.trim().replace(/^"|"$/g, "");
              const route = synthesis ? "/api/local/project-tools/audio-cpp/native/synthesize/inspect" : "/api/local/project-tools/audio-cpp/native/inspect";
              const result = await request(route, { method: "POST", body: JSON.stringify({ source }) });
              if (result.tool.descriptor !== manifest) throw Error("工具版本已变化，请刷新。");
              verified = result;
              details.textContent = "工具 " + result.tool.directory + " · 引擎 " + result.engine + " · 引擎与依赖 SHA-256 " + result.engine_sha256 + " · 模型 " + result.model + " · 模型 SHA-256 " + result.model_sha256;
              if (synthesis) details.textContent += " · 发音器 " + result.phonemizer + " · SHA-256 " + result.phonemizer_sha256;
              trust.disabled = false;
            } catch (error) { details.textContent = error.message; }
            finally { input.disabled = check.disabled = false; }
          });
          row.append(input, check, details);
        }
        trust.addEventListener("change", () => { allow.disabled = busy || !trust.checked || ((asr || media || voice || rvc) && !verified); });
        allow.addEventListener("click", () => {
          if (!allow.disabled) void saveNativeProject(tool, { action: "approve", caller, review, [rvc ? "rvc" : voice ? "voice" : media ? "media" : synthesis ? "tts" : "asr"]: verified }, output);
        });
        row.append(label, allow);
      }
      if (approved) {
        const stop = appElement("button", "停用" + name + action, "button compact secondary");
        stop.type = "button";
        stop.disabled = busy;
        stop.addEventListener("click", () => { void saveNativeProject(tool, { action: "disable", caller }, output); });
        row.append(stop);
      }
    };
    const primary = workshopScopes(tool), outputs = workshopScopes(tool, true);
    for (const [caller, name] of Object.entries(labels)) {
      const main = primary.find(s => s.caller === caller);
      const output = outputs.find(s => s.caller === caller);
      if (!main && !output) continue;
      const row = appElement("div", "", "native-project-scope");
      const path = caller === "station" ? "projects" : caller === "wechat" ? "本人私聊的 projects" : "Workbenches/" + caller + "/projects";
      row.append(appElement("strong", reader ? name : name + " · " + path));
      if (caller === "wechat") row.append(appElement("span", reader ? "须绑定微信本人并允许该私聊回复。仅处理批准后的新消息。" : "须绑定微信本人并允许该私聊读取项目，保存成品还需写入权限。仅处理批准后的新消息。"));
      if (main) addPermission(row, main, false);
      if (output) addPermission(row, output, true);
      choices.append(row);
    }
    box.append(choices);
    return box;
  }
  function nativeProjectSettings(tool, current) {
    const { candidate, approved, targets, active, review, writes, process_enabled: processEnabled } = tool.native_project;
    const operations = projectOperations;
    const box = appElement("div", "", "project-tool-permissions native-project-settings");
    const labels = { station: "主聊天", bilibili: "B 站", douyin: "抖音", wechat: "工作站微信" };
    const busy = current.loading || Boolean(current.applying);
    const line = (value) => box.append(appElement("span", value));
    box.append(appElement("strong", "独立工具 · 项目目录授权"));
    line("选中入口即可列出、读取和搜索该入口的 projects 目录。调用时还需主人登录、目录授权和对应应用可用。");
    if (tool.native_project.wechat_available) line("微信还需绑定本人，在微信的「项目文件授权」填写会话 ID。只有本人在获准会话发来的新消息能使用各自的 projects。写入需两处同时允许，群内答复对群成员可见。");
    if (candidate?.can_write) line("写入权限按入口另选。新建不会覆盖同名文件，编辑前须核对原文件的完整摘要。");
    if (candidate?.can_delete || candidate?.can_restore) line("要让 Agent 能撤销删除，请同时勾选对应的原位恢复。恢复需要原删除任务号和同一次批准，已有同名内容时会停止。");
    if (candidate?.can_delete_tree || candidate?.can_restore_tree) line("目录权限单独选择，默认只处理空目录。回收和原位恢复要求项目与工作站数据在同一卷。");
    if (candidate?.can_run) line(processEnabled ?
      "仅主聊天可在项目副本中运行 .py 或 .exe。请同时勾选允许递归处理目录，副本中的改动不会写回原项目。" :
      "如需隔离运行项目，请先在工具授权中开启「启动本机程序」。");
    if (candidate?.can_purge) line("永久删除不会保留副本。仅在需要时授权，永久删除目录及其内容还须单独允许递归永久删除。");
    if (approved) {
      line("上次批准 " + approved.version + " · " + targets.map((id) => labels[id]).join("、"));
      if (active?.length) line("授权有效 · " + active.map((id) => labels[id]).join("、"));
      for (const id of targets) {
        if (writes?.[id]?.length) line(labels[id] + "上次批准 · " + writes[id].map((op) => operations[op]).join("、"));
      }
      if (writes) line("停用或重新批准后，原任务无法续写或恢复原件。请先核对未完成任务。");
      if (active?.length !== targets.length) line("部分或全部授权已失效，请核对工具版本和目录后重新批准。");
      if (!candidate || approved.exe_sha256 !== candidate.exe_sha256) line("上次批准的程序 SHA-256 · " + approved.exe_sha256);
    }
    const actions = appElement("div", "", "project-tool-actions");
    if (candidate) {
      line("当前版本 " + candidate.version + " · Tool.exe SHA-256 · " + candidate.exe_sha256);
      line("清单 SHA-256 · " + candidate.manifest_sha256);
      if (candidate.can_transfer) line("复制、移动和重命名仅限各入口自己的 projects，不覆盖同名内容。非空目录还需允许递归处理。");
      if (!review) line("请先恢复家目录和文件授权。");
      else {
        const choices = appElement("div", "", "native-project-choices");
        const inputs = [], rights = new Map();
        const approve = appElement("button", "批准只读接入", "button compact primary");
        approve.type = "button";
        const selected = () => inputs.filter((input) => input.checked).map((input) => input.value);
        const chosenWrites = () => {
          const result = {};
          for (const [target, options] of rights) {
            const ops = options.filter((input) => input.checked).map((input) => input.value);
            if (target.checked && ops.length) result[target.value] = ops;
          }
          return result;
        };
        const update = () => {
          for (const [target, options] of rights) {
            for (const option of options) {
              const tree = options.some((item) => item.checked && ["delete_directory", "restore_directory", "copy_directory", "move_directory", "rename_directory", "server_windows_process"].includes(item.value));
              const purgeTree = options.some((item) => item.checked && item.value === "permanent_directory");
              const unavailable = !target.checked || (option.value === "recursive" && !tree) ||
                (option.value === "permanent_recursive" && !purgeTree);
              option.disabled = busy || unavailable;
              if (unavailable) option.checked = false;
            }
          }
          const station = chosenWrites().station || [];
          const missingTree = station.includes("server_windows_process") && !station.includes("recursive");
          approve.textContent = missingTree ? "请勾选允许递归处理目录" : station.includes("server_windows_process") ? "批准所选权限" : Object.keys(chosenWrites()).length ? "批准所选读写权限" : "批准只读接入";
          const permanent = Object.values(chosenWrites()).some((ops) => ops.some((op) => op.startsWith("permanent_")));
          if (warning) {
            warning.parentElement.hidden = !permanent;
            warning.disabled = busy || !permanent;
            if (!permanent) warning.checked = false;
          }
          approve.disabled = busy || missingTree || !trust.checked || !selected().length || (permanent && !warning?.checked);
        };
        const check = (parent, text, value, checked) => {
          const label = appElement("label", "");
          const input = appElement("input", "");
          input.type = "checkbox";
          input.value = value;
          input.checked = checked;
          input.disabled = busy;
          input.addEventListener("change", update);
          label.append(input, document.createTextNode(" " + text));
          parent.append(label);
          return input;
        };
        for (const [id, label] of Object.entries(labels)) {
          if (id === "wechat" && !tool.native_project.wechat_available) continue;
          const row = appElement("div", "", "native-project-scope");
          const target = check(row, label + " · " + (id === "wechat" ? "各会话的 projects" : id === "station" ? "projects" : "Workbenches/" + id + "/projects"), id, active?.includes(id) === true);
          inputs.push(target);
          if (candidate.can_write) {
            const options = appElement("div", "", "native-project-rights");
            const checks = Object.entries(operations).filter(([op]) =>
              (id !== "wechat" || ["server_mkdir", "server_write", "server_edit", "server_copy", "server_move", "server_rename", "server_delete", "server_restore"].includes(op)) &&
              (op !== "server_delete" || candidate.can_delete) && (op !== "server_restore" || candidate.can_restore) &&
              (op !== "delete_directory" || candidate.can_delete_tree) && (op !== "restore_directory" || candidate.can_restore_tree) &&
              (candidate.can_transfer || !["server_copy", "server_move", "server_rename", "copy_directory", "move_directory", "rename_directory"].includes(op)) &&
              (op !== "server_windows_process" || (id === "station" && candidate.can_run && processEnabled)) &&
              (op !== "recursive" || candidate.can_delete_tree || candidate.can_restore_tree || candidate.can_transfer || (id === "station" && candidate.can_run && processEnabled)) &&
              (!op.startsWith("permanent_") || candidate.can_purge)
            ).map(([op, text]) => {
              const input = check(options, text, op, target.checked && writes?.[id]?.includes(op) === true);
              input.setAttribute("aria-label", label + " · " + text);
              return input;
            });
            rights.set(target, checks);
            row.append(options);
          }
          choices.append(row);
        }
        box.append(choices);
        const warning = candidate.can_purge ? check(box, "我了解永久删除无法恢复，允许所选入口执行", "permanent", false) : null;
        const trust = check(box, "我信任此版本的本机程序，允许工作站运行它", "trust", false);
        update();
        approve.addEventListener("click", () => {
          if (!approve.disabled) void saveNativeProject(tool, { action: "approve", review, targets: selected(), writes: chosenWrites() });
        });
        actions.append(approve);
      }
    } else line("未找到可接入的兼容版本，请检查独立工具目录。");
    if (approved) {
      const disable = appElement("button", "停用独立工具", "button compact secondary");
      disable.type = "button";
      disable.disabled = busy;
      disable.addEventListener("click", () => { void saveNativeProject(tool, { action: "disable" }); });
      actions.append(disable);
    }
    if (actions.childElementCount) box.append(actions);
    for (const id of active || []) {
      if (id !== "wechat" && writes?.[id]?.length && !busy) box.append(nativeProjectTasks(tool.native_project, id, labels[id]));
    }
    if (tool.native_project.wechat_writes?.length) {
      const log = appElement("details", "");
      log.append(appElement("summary", "微信项目写入记录"),
        appElement("p", "目录位置相对工作站家目录。结果未核实时请先检查文件，避免重复提交。"));
      const states = { completed: "已完成", failed: "未完成", cancelled: "已取消", rejected: "未受理" };
      for (const row of [...tool.native_project.wechat_writes].reverse()) {
        const path = row.source ? row.source + " → " + row.path : row.path;
        log.append(appElement("p", [new Date(row.time).toLocaleString(), row.operation === "wechat_project_checkout" ? "创建工具开发副本" : operations[row.operation], row.root, path,
          states[row.state] || "结果待核实", row.task].join(" · ")));
      }
      box.append(log);
    }
    if (tool.native_project.revision && !busy) {
      const history = appElement("details", "");
      history.append(appElement("summary", "旧授权下的写入任务"),
        appElement("p", "主人可核对仍有来源记录的旧任务。历史结果不代表文件现状。要放弃分段暂存，请核对首次写入任务。复制的后续批次可定位首次记录。"));
      for (const [id, label] of Object.entries(labels)) if (id !== "wechat") history.append(nativeProjectTasks(tool.native_project, id, label, true));
      box.append(history);
    }
    return box;
  }
  function comfyJobHistory(current) {
    const panel = appElement("div", "", "project-tool-permissions");
    const jobs = appElement("select", "");
    jobs.setAttribute("aria-label", "主会话生成任务");
    const note = appElement("span", "按当前主会话查询，核对原任务不会重新生成。");
    const latest = appElement("button", "读取历史", "button compact secondary");
    const earlier = appElement("button", "更早", "button compact secondary");
    const check = appElement("button", "核对原任务", "button compact secondary");
    const states = { pending: "等待提交", queued: "排队中", running: "生成中", finalizing: "登记中",
      completed: "已完成", cancelled: "已取消", cancelling: "取消中", failed: "失败", artifact_unavailable: "成品不可用" };
    const reasons = { original_backend_not_running: "原生成服务未运行", original_prompt_not_found: "原服务未返回任务记录",
      original_prompt_id_unavailable: "原任务编号无法核对", original_job_binding_unavailable: "缺少原部署记录",
      original_backend_query_failed: "原服务查询失败", original_deployment_changed: "原部署已变化" };
    let cursor = "", busy = false;
    function update() {
      latest.disabled = busy;
      earlier.disabled = busy || !cursor;
      jobs.disabled = check.disabled = busy || !jobs.value;
      jobs.hidden = check.hidden = !jobs.value;
      earlier.hidden = !cursor;
    }
    async function query(action, before = "") {
      if (busy || current !== projectTools || !panel.isConnected) return;
      busy = true;
      update();
      note.textContent = "正在核对…";
      try {
        const params = action === "jobs" ? { limit: 10, history_only: true, before_job_id: before } : { job_id: jobs.value, job_action: "status" };
        const { result } = await request("/api/local/project-tools/comfyui/action", {
          method: "POST", body: JSON.stringify({ action, request_id: crypto.randomUUID(), ...params })
        });
        if (current !== projectTools || !panel.isConnected) return;
        if (action === "jobs") {
          cursor = result.next_before_job_id || "";
          jobs.replaceChildren(...result.recent_jobs.map((row) => {
            const label = new Date(row.created).toLocaleString() + " · " + (states[row.state] || "待核对") + " · " + row.job_id.slice(0, 8);
            const item = appElement("option", label);
            item.value = row.job_id;
            return item;
          }));
          note.textContent = jobs.value ? "列表显示本机记录。核对时可登记已完成的成品。" : "主会话暂无生成任务。";
        } else {
          if (result.job_id !== jobs.value) throw new Error("原任务编号不一致，请刷新历史。");
          note.textContent = (reasons[result.reason] || states[result.state] || "结果待核对") + " · " + jobs.value.slice(0, 8);
        }
      } catch (error) { note.textContent = error.message; }
      finally { busy = false; update(); }
    }
    for (const button of [latest, earlier, check]) button.type = "button";
    latest.addEventListener("click", () => void query("jobs"));
    earlier.addEventListener("click", () => void query("jobs", cursor));
    check.addEventListener("click", () => void query("job"));
    jobs.addEventListener("change", () => { note.textContent = "核对时只查询所选原任务。"; });
    panel.append(appElement("strong", "主会话生成历史"), latest, earlier, jobs, check, note);
    update();
    return panel;
  }

  function projectToolDetails(tool, current) {
      const card = appElement("article", "", "project-tool-record");
      const [status, note] = projectToolStatus(tool);
      const detail = appElement("div", "", "project-tool-detail");
      const summary = appElement("div", "", "project-tool-permissions");
      summary.append(appElement("strong", `运行状态 · ${status}`));
      if (tool.installed_version) summary.append(appElement("span", `宿主已安装 ${tool.installed_version} · ${tool.installed_transport}`));
      if (tool.installed && componentPreviewNote(tool)) summary.append(appElement("span", componentPreviewNote(tool) + "。已保留宿主安装副本。"));
      if (note && tool.id !== "obs-preview" && tool.id !== "media-understanding") summary.append(appElement("span", note));
      detail.append(summary);
      if (tool.id === "obs-preview" && tool.native?.verified && tool.catalog_state !== "duplicate") detail.append(standaloneOBSControls(current));
      if (tool.native_project) detail.append(nativeProjectSettings(tool, current));
      if (tool.native_comfy) detail.append(nativeComfySettings(tool, current));
      if (tool.native_rvc || tool.native_voice || tool.native_media || tool.native_asr || tool.native_tts || tool.native_reader || tool.native_audio || tool.native_document || tool.native_document_output) detail.append(nativeWorkshopSettings(tool, current));
      if (!tool.installed && (componentPreviewNote(tool) || tool.native_project?.approved || tool.native_comfy || tool.native_rvc || tool.native_voice || tool.native_media || tool.native_asr || tool.native_tts || tool.native_reader || tool.native_audio || tool.native_document || tool.native_document_output)) {
        card.append(detail);
        return card;
      }
      if (tool.installed && tool.installed_digest) detail.append(toolSourceSettings(tool, current));
      if (tool.backends?.length) detail.append(toolBackendDetails(tool));
      if (tool.id === "media-understanding" && tool.installed) detail.append(renderLocalVision(tool));
      if (tool.id === "audio-workshop") {
        const scope = appElement("div", "", "project-tool-permissions");
        scope.append(appElement("strong", "音频处理"), appElement("span", "截取本机 WAV 成品，可转单声道，输出 16 位 WAV。每次仅访问获准的输入和任务输出。"));
        detail.append(scope);
      }
      if (tool.id === "rvc") {
        const permissions = appElement("div", "", "project-tool-permissions");
        permissions.append(appElement("strong", "换声任务"), appElement("span", "使用本次获准的音频和指定声线，可调用本机 GPU。通过核验的音频可从聊天下载。"));
        detail.append(permissions, renderRVCProfiles(tool));
      }
      if (tool.id === "comfyui") {
        const permissions = appElement("div", "", "project-tool-permissions");
        permissions.append(appElement("strong", "图像任务"), appElement("span", "运行获准的工作流，使用本机计算资源并登记 PNG 成品。"));
        detail.append(permissions, comfyJobHistory(current), renderDeployment(tool), renderComfyWorkflows(tool));
      }
      if (tool.id === "yue") {
        const permissions = appElement("div", "", "project-tool-permissions");
        permissions.append(appElement("strong", "作曲任务"), appElement("span", "仅读取本次获准的参考素材，使用本机 GPU，核验后登记音乐成品。不会自动发送。"));
        detail.append(permissions, renderDeployment(tool), renderYuEBackend(tool));
      }
      if (tool.id === "station-speech") {
        const permissions = appElement("div", "", "project-tool-permissions");
        permissions.append(appElement("strong", "语音合成"), appElement("span", "用明确选择的本机声线合成文本，核验后登记音频成品。不会自动发送。"));
        detail.append(permissions, renderStationSpeechBackend(tool), renderStationSpeechVoices(tool));
      }
      if (tool.id === "audio-cpp") {
        const permissions = appElement("div", "", "project-tool-permissions");
        permissions.append(appElement("strong", "本机语音与识别"), appElement("span", "宿主固定接管回环 audio.cpp 服务，使用已登记的 Kokoro TTS 与 SenseVoice ASR 模型。只读获准音频并写入核验成品，不会自动发送。"));
        detail.append(permissions);
        const models = appElement("div", "", "project-tool-permissions project-tool-workflows");
        models.append(appElement("strong", "已登记模型"));
        const entries = Array.isArray(tool.audio_models) ? tool.audio_models : [];
        if (!entries.length) models.append(appElement("span", "尚未读取到模型摘要。"));
        else entries.forEach((model) => models.append(appElement("span", `${model.id || "未知"} · ${model.task || "任务"} · ${model.configured ? "已核验文件" : "缺失"}`, "project-tool-voice")));
        detail.append(models, renderAudioCppRegistration(tool));
      }
      if (tool.id === "document-workshop") {
        const permissions = appElement("div", "", "project-tool-permissions");
        permissions.append(appElement("strong", "本次授权"), appElement("span", "本机素材读写限于授权的文档任务，成品保存在本机，可从聊天下载。联网和应用账号权限另行管理。"));
        const pdf = appElement("div", "", "project-tool-permissions");
        pdf.append(appElement("strong", "PDF 导出"), appElement("span", projectToolPDFNote(tool)));
        detail.append(permissions);
        detail.append(pdf);
      }
      if (tool.id === "obs-preview") detail.append(renderOBSDeployment(), renderOBSPreview(tool));
      const controls = appElement("div", "", "project-tool-actions");
      const busy = current.applying === tool.id;
      const controlsDisabled = current.loading || Boolean(current.applying);
      const needsApproval = tool.external_package && tool.catalog_available && (!tool.installed || tool.update_available);
      if (needsApproval) {
        const permissions = tool.package_permissions?.join("、") || "未声明额外权限";
        const approval = appElement("div", "", "project-tool-permissions");
        approval.append(appElement("strong", "请先核对外部工具来源"),
          appElement("span", tool.id + " · " + tool.package_version + " · " + permissions),
          appElement("span", "清单 SHA-256 " + tool.package_digest));
        const action = tool.installed ? "upgrade" : "install";
        const confirm = appElement("button", tool.installed ? "授权并更新" : "授权并安装", "button compact primary");
        confirm.type = "button";
        confirm.disabled = controlsDisabled || tool.enabled || tool.busy;
        confirm.addEventListener("click", () => updateProjectTool(tool, action, true));
        approval.append(confirm);
        detail.append(approval);
      }
      if (!tool.installed) {
        if (!needsApproval) controls.append(appElement("span", tool.reason || "请检查工具目录和运行环境。", "project-tool-update-note"));
      } else {
        const action = tool.enabled ? "disable" : "enable";
        const button = appElement("button", busy ? "正在处理…" : (tool.enabled ? "停用" : "启用"), tool.enabled ? "button compact secondary" : "button compact primary");
        const ready = tool.id === "obs-preview" ? current.obsPreview.configured && !current.obsPreview.loading : tool.runtime_ready;
        button.type = "button"; button.disabled = controlsDisabled || (action === "enable" && !ready);
        button.addEventListener("click", () => updateProjectTool(tool, action, false));
        controls.append(button);
        if (tool.enabled) {
          for (const [action, label] of [["start", "启动"], ["stop", "停止"], ["restart", "重启"]]) {
            const control = appElement("button", label, "button compact secondary");
            control.type = "button"; control.disabled = controlsDisabled || (action !== "stop" && !tool.runtime_ready);
            control.addEventListener("click", () => updateProjectTool(tool, action, false)); controls.append(control);
          }
        }
        if (tool.update_available || tool.reason) {
          const guidance = tool.reason || (needsApproval ? "停用后可确认更新。" : "新版工具包将在扫描目录时重载。");
          controls.append(appElement("span", projectToolReason(tool) || guidance, "project-tool-update-note"));
        }
      }
      detail.append(controls); card.append(detail); return card;
  }

  async function loadProjectTools() {
    const current = projectTools;
    if (current.loading || !state.home?.initialized) return;
    current.loading = true; renderProjectTools();
    try {
      const [payload, grants, wechat] = await Promise.all([request("/api/local/project-tools"), request("/api/local/tool-grants").catch(() => null),
        request("/api/local/tool-grants/wechat").catch(() => null)]);
      if (current !== projectTools) return;
      state.toolGrants = grants;
      current.wechatTargets = wechat ? (wechat.targets || []) : null;
      current.tools = Array.isArray(payload.tools) ? payload.tools.filter((tool) => tool && typeof tool.id === "string" && (tool.directory_package === true || tool.installed || tool.native_project?.revision || tool.native_comfy || tool.native_rvc || tool.native_voice || tool.native_media || tool.native_asr || tool.native_tts || tool.native_reader || tool.native_audio || tool.native_document || tool.native_document_output || tool.catalog_state === "duplicate")) : [];
      for (const id of payload.duplicate_ids || []) {
        if (!current.tools.some((tool) => tool.id === id)) current.tools.push({ id, name: id, catalog_state: "duplicate" });
      }
      const obs = current.tools.find((tool) => tool.id === "obs-preview");
      if (obs?.obs_preview) applyOBSPreview(obs.obs_preview);
      if (obs?.installed) await loadOBSPreview(current);
      else clearOBSPreview();
    } catch (error) {
      if (current === projectTools) projectToolsFeedback(error.message, true);
    } finally {
      if (current === projectTools) { current.loading = false; renderProjectTools(); }
    }
  }
  async function updateProjectTool(tool, action, approveArtifacts) {
    const current = projectTools;
    if (current.loading || current.applying || !tool || !/^[a-z0-9-]+$/.test(tool.id)) return;
    current.applying = tool.id; projectToolsFeedback(""); renderProjectTools();
    try {
      const result = await request("/api/local/project-tools/" + encodeURIComponent(tool.id), { method: "PUT", body: JSON.stringify({ action, revision: Number(tool.revision || 0), approve_artifacts: Boolean(approveArtifacts), package_digest: tool.package_digest || "" }) });
      if (current !== projectTools) return;
      const updated = result && result.tool;
      if (updated && typeof updated.id === "string") current.tools = current.tools.map((item) => item.id === updated.id ? updated : item);
      if (tool.native_project) await loadProjectTools();
      if (tool.id === "obs-preview") { current.obsPreview.enabled = updated?.enabled === true; if (action === "disable") clearOBSPreview(); }
      if (tool.id === "obs-preview" && (action === "install" || action === "upgrade")) await loadOBSPreview(current);
      const statuses = { install: "已安装", enable: "已启用", upgrade: "已更新", disable: "已停用", start: "已启动", stop: "已停止", restart: "已重启" };
      projectToolsFeedback((tool.name || tool.id) + statuses[action] + "。");
    } catch (error) {
      if (current === projectTools) projectToolsFeedback(error.message, true);
    } finally {
      if (current === projectTools) { current.applying = ""; renderProjectTools(); }
    }
  }
  function newLiveSafety() {
    return { active: null, busy: false, reading: null, timer: 0, note: "" };
  }
  function renderLiveSafety() {
    const panel = $("#live-safety"), session = liveSafety.active;
    const slot = $("#tool-dialog").open ? $("#tool-dialog-feedback") :
      $("#app-configuration").open ? $("#app-configuration-feedback") :
      activeView === "apps" && $("#app-dialog").open ? $("#app-dialog-feedback") : $("#local-tabs");
    if (panel.parentElement !== slot) slot.append(panel);
    panel.hidden = !session && !liveSafety.note;
    $("#live-safety-status").textContent = liveSafety.note || (liveSafety.busy ? "正在停止直播…" :
      session?.local_stopped ? "本机输出已停止，等待平台确认结束。" :
      session?.state === "stopping" ? "正在停止直播，本机输出尚待确认。" :
      session?.state === "live" ? "直播进行中" : "正在准备直播");
    const button = $("#live-safety-stop");
    button.hidden = !session || session.local_stopped;
    button.disabled = liveSafety.busy;
  }
  function validLiveSafetySession(session) {
    return session && typeof session.id === "string" && /^[A-Za-z0-9_-]{1,128}$/.test(session.id) &&
      ["starting", "live", "stopping", "ended"].includes(session.state) && typeof session.local_stopped === "boolean" &&
      typeof session.remote_ended === "boolean" && (session.state !== "ended" || session.local_stopped && session.remote_ended);
  }
  function scheduleLiveSafety(current) {
    window.clearTimeout(current.timer);
    if (current === liveSafety && state.home?.initialized && !document.hidden)
      current.timer = window.setTimeout(refreshLiveSafety, current.active ? 2000 : 5000);
  }
  async function refreshLiveSafety() {
    const current = liveSafety;
    if (!state.home?.initialized || document.hidden || current.reading || current.busy) return;
    window.clearTimeout(current.timer);
    const controller = new AbortController();
    current.reading = controller;
    try {
      const { active } = await request("/api/local/live/active", { signal: controller.signal });
      if (current !== liveSafety || current.reading !== controller) return;
      if (active !== null && !validLiveSafetySession(active)) throw new Error("暂时无法核对直播状态。");
      current.note = !active && current.active ? "当前没有进行中的直播。" : "";
      current.active = active;
    } catch (error) {
      if (current === liveSafety && current.reading === controller && !appSessionExpired([{ status: "rejected", reason: error }]) && current.active)
        current.note = current.active.local_stopped ? "本机输出已停止，平台状态暂不可核对。" : "暂时无法读取直播状态，可继续尝试停止原会话。";
    } finally {
      if (current === liveSafety && current.reading === controller) {
        current.reading = null;
        renderLiveSafety();
        scheduleLiveSafety(current);
      }
    }
  }
  async function stopActiveLive() {
    const current = liveSafety, original = current.active;
    if (!original || original.local_stopped || current.busy) return;
    current.busy = true;
    current.note = "";
    current.reading?.abort();
    current.reading = null;
    renderLiveSafety();
    try {
      const result = await request("/api/local/live", { method: "POST", body: JSON.stringify({ action: "stop", id: original.id }) });
      if (current !== liveSafety) return;
      if (!validLiveSafetySession(result) || result.id !== original.id) throw new Error("停止结果待核对，可重试原会话。");
      if (result.state === "ended") {
        current.active = null;
        current.note = "直播已结束，本机输出已停止。";
      } else current.active = result;
    } catch (error) {
      if (current === liveSafety) current.note = error.message;
    } finally {
      if (current === liveSafety) {
        current.busy = false;
        renderLiveSafety();
        scheduleLiveSafety(current);
      }
    }
  }
  function showConnection() {
    window.clearTimeout(liveSafety.timer);
    liveSafety.reading?.abort();
    liveSafety = newLiveSafety();
    renderLiveSafety();
    clearWechatRelocation(apps);
    stopDouyinLiveInspection(apps);
    $("#tool-dialog").close();
    $("#app-configuration").close();
    $("#app-dialog").close();
    state.home = null; state.model = null; window.clearTimeout(state.chat.poll); releaseAllChatAttachmentURLs(state.chat); state.chat = newChatView(); renderChat(); renderChatDraftAttachments();
    for (const id of ["#chat-model", "#chat-thinking", "#chat-reasoning"]) delete $(id).dataset.edited;
    $("#chat-model").value = ""; addChatModelChoices();
    window.clearTimeout(apps.loginTimer);
    stopDouyinWebLoginPolling(apps);
    clearOBSPreview();
    apps = newAppView();
    memory = newMemoryView(); renderMemoryPage();
    $("#memory-source").replaceChildren(new Option("本机会话", ""));
    $("#memory-source-label").hidden = true;
    $("#memory-source-load").textContent = "选择微信来源";
    $("#memory-source-load").disabled = false;
    $("#memory-detail").replaceChildren(); $("#recent-memory-items").replaceChildren();
    $("#apps-search").value = ""; $("#apps-filter").value = "";
    projectTools = newProjectToolsView();
    $("#apps-list").replaceChildren();
    appFeedback("");
    works.controller?.abort(); works.generation++;
    works = newWorksView();
    $("#works-list").replaceChildren(); renderWorkPreview(null);
    $("#works-status").textContent = ""; $("#works-action").hidden = true;
    $("#works-status-filter").value = "active"; $("#works-application").value = "all"; $("#works-query").value = "";
    $("#project-tools-list").replaceChildren();
    projectToolsFeedback("");
    setActiveView("chat");
    document.body.classList.remove("is-home-ready");
    localWorkspace.hidden = true; $("#local-tabs").hidden = true; $(".rail-brand").hidden = true; homeView.hidden = true; connectionView.hidden = false;
  }
  function shortId(id, fallback) { const value = String(id || ""); return value ? `${value.slice(0, 11)}…${value.slice(-6)}` : fallback; }
  function showHome(home) {
    state.home = home; connectionView.hidden = true; homeView.hidden = false;
    const initialized = Boolean(home.initialized), enabled = Boolean(home.home_access), chatAvailable = home.chat_available !== false;
    $("#status-kicker").textContent = initialized ? "本地相处" : "准备中";
    $("#status-title").textContent = initialized ? "大肥鱼在家" : "为大肥鱼准备家";
    $("#stage-note").textContent = !initialized
      ? "准备家目录后，就能和她聊天，并让她整理自己的文件与工具。"
      : chatAvailable
        ? enabled
          ? "她可以整理家目录中的文件、项目与工具；程序执行需要已配置的 Windows 运行器。"
          : "聊天始终可用；工作空间已暂停，文件操作与新程序启动已停止。"
        : "本地聊天请从独立 Agent-home-station 服务进入。";
    initializeButton.hidden = initialized; $("#setup-actions").hidden = initialized && chatAvailable; localWorkspace.hidden = !initialized || !chatAvailable;
    $("#local-tabs").hidden = localWorkspace.hidden; $(".rail-brand").hidden = localWorkspace.hidden;
    document.body.classList.toggle("is-home-ready", !localWorkspace.hidden);
    for (const button of [accessButton, settingsAccessButton]) {
      button.hidden = !initialized && button === accessButton;
      button.textContent = enabled ? "暂停工作空间授权" : "恢复工作空间授权";
      button.className = `button ${enabled ? "secondary" : "primary"}${button === settingsAccessButton ? " compact" : ""}`;
    }
    const chip = $("#access-chip");
    chip.textContent = !initialized ? "尚未准备" : enabled ? "工作空间已授权" : "工作空间已暂停";
    chip.classList.toggle("is-live", enabled);
    $("#home-directory").textContent = home.directory || "专属目录正在准备";
    $("#fish-id").textContent = shortId(home.fish_id, "大肥鱼"); $("#fish-id").title = home.fish_id || "大肥鱼";
    $("#owner-id").textContent = shortId(home.owner_id, "本机主人"); $("#owner-id").title = home.owner_id || "本机主人";
  }
  async function loadHome() {
    const home = await request("/api/local/home");
    showHome(home);
    if (home.initialized && home.chat_available !== false) {
      void refreshLiveSafety();
      if (activeView === "chat") void loadRecentMemory();
      await Promise.all([loadModel(state.model === null), loadChat(true), activeView === "apps" ? loadApps() : undefined, activeView === "works" ? loadWorks() : undefined, activeView === "project-tools" ? loadProjectTools() : undefined]);
    }
  }
  // General capabilities are the owner's to hand over. The list is explicit so
  // a withdrawal is one click, not a hidden setting.
  const TOOL_GRANT_ITEMS = [
    { key: "files", label: "家目录文件", note: "主聊天使用家目录，B 站和抖音工作台各用自己的子目录。" },
    { key: "process", label: "启动本机程序", note: "仅主聊天可启动隔离进程，还需开启家目录文件权限。独立项目工具另需批准隔离运行，自带运行器。" },
    { key: "documents", label: "文档工具", note: "生成与导出文档，需要本机已备好文档运行时。" },
    { key: "media", label: "音频与生成", note: "音频、RVC、Comfy、YuE、TTS 等本机生成能力。" },
  ];
  function renderToolGrants() {
    const host = $("#tool-grants"); if (!host) return;
    host.replaceChildren();
    if (!state.toolGrants) { host.append(appElement("p", "正在读取授权…", "app-scope-note")); return; }
    for (const item of TOOL_GRANT_ITEMS) {
      const row = appElement("label", "", "switch-row");
      const input = document.createElement("input");
      input.type = "checkbox"; input.checked = Boolean(state.toolGrants[item.key]);
      input.addEventListener("change", () => saveToolGrant(item.key, input.checked, input));
      const span = appElement("span", "");
      span.append(appElement("strong", item.label), appElement("small", item.note));
      row.append(input, span);
      host.append(row);
    }
    host.setAttribute("aria-busy", "false");
  }
  async function loadToolGrants() {
    const host = $("#tool-grants"); if (!host) return;
    host.setAttribute("aria-busy", "true");
    try { state.toolGrants = await request("/api/local/tool-grants"); renderToolGrants(); }
    catch (error) {
      state.toolGrants = null;
      host.replaceChildren(appElement("p", error.message || "能力授权暂不可读。", "app-scope-note"));
    }
  }
  async function saveToolGrant(key, value, input) {
    const feedback = $("#tool-grants-feedback");
    input.disabled = true;
    try {
      state.toolGrants = await request("/api/local/tool-grants", { method: "PUT", body: JSON.stringify({ ...state.toolGrants, [key]: value }) });
      renderToolGrants();
      feedback.textContent = value ? "已授权，从下一句话开始生效。" : (key === "files" || key === "process") ? "已收回，后续调用将重新检查授权。" : "已收回，下一句话起不再提供这项能力。";
      showMessage(feedback.textContent, "success");
    } catch (error) {
      input.checked = !value; input.disabled = false;
      feedback.textContent = error.message || "授权未能保存。";
      showMessage(feedback.textContent, "error");
    }
  }
  function personaStatus(text, error = false) {
    const status = $("#persona-status");
    status.textContent = text;
    status.classList.toggle("is-error", error);
  }
  async function loadPersonaDocument(force = false) {
    const draft = state.personaDocument;
    if (draft.loading || draft.saving || draft.loaded && !force) return;
    draft.loading = true;
    $("#persona-save").disabled = true;
    $("#persona-reload").disabled = true;
    personaStatus("正在读取主角色设定…");
    try {
      const value = await request("/api/persona-document");
      if (typeof value.content !== "string" || value.revision === undefined) throw new Error("主角色设定返回不完整，请重试。");
      draft.content = value.content;
      draft.revision = value.revision;
      draft.path = value.path || "";
      draft.loaded = true;
      draft.dirty = false;
      $("#persona-content").value = value.content;
      personaStatus("已读取共享主角色设定。修改后请单独保存主角色。");
    } catch (error) {
      personaStatus(error.message || "主角色设定暂时无法读取。", true);
    } finally {
      draft.loading = false;
      $("#persona-save").disabled = !draft.loaded;
      $("#persona-reload").disabled = false;
    }
  }
  async function savePersonaDocument(event) {
    event.preventDefault();
    const draft = state.personaDocument;
    if (!draft.loaded || draft.loading || draft.saving) return;
    draft.saving = true;
    $("#persona-save").disabled = true;
    $("#persona-reload").disabled = true;
    personaStatus("正在保存主角色设定…");
    try {
      const value = await request("/api/persona-document", { method: "POST", body: JSON.stringify({ content: $("#persona-content").value, revision: draft.revision }) });
      if (typeof value.content !== "string" || value.revision === undefined) throw new Error("保存结果不完整，请重新读取核对。");
      draft.content = value.content;
      draft.revision = value.revision;
      draft.path = value.path || draft.path;
      draft.dirty = false;
      $("#persona-content").value = value.content;
      personaStatus("主角色设定已保存；已接入角色设定的应用会在下次生成时读取。");
    } catch (error) {
      personaStatus(error.status === 409
        ? "主角色设定已在别处更新。当前编辑已保留；请复制内容，再重新读取并合并。"
        : error.message || "主角色设定未能保存。", true);
    } finally {
      draft.saving = false;
      $("#persona-save").disabled = false;
      $("#persona-reload").disabled = false;
    }
  }
  function setModelForm(model) {
    const source = model || {};
    $("#model-revision").value = String(source.revision || 0);
    $("#model-provider").value = source.provider || "deepseek";
    $("#model-base-url").value = source.base_url || "https://api.deepseek.com";
    $("#model-name").value = source.model || "deepseek-flash";
    $("#model-max-tokens").value = String(source.max_tokens || 4096);
    $("#model-thinking").checked = source.thinking_enabled !== false;
    $("#model-task-reasoning").value = source.task_reasoning || "auto";
    $("#model-direct-media").checked = !!source.direct_media_input;
    $("#model-reasoning").value = ["high", "max"].includes(source.reasoning_effort) ? source.reasoning_effort : "max";
    $("#model-reasoning").disabled = !$("#model-thinking").checked;
    $("#model-api-key").value = ""; $("#model-api-key").placeholder = source.key_configured ? "已保存；留空不改" : "填写后保存";
    $("#model-clear-key").checked = false;
  }
  function addChatModelChoices(names = null) {
    if (Array.isArray(names)) state.chat.modelChoices = names;
    const host = $("#chat-model-options"), values = new Set();
    for (const value of state.chat.modelChoices || []) {
      const name = typeof value === "string" ? value : value?.id || value?.name || "";
      if (typeof name === "string" && name.trim()) values.add(name.trim());
    }
    if (state.model?.model) values.add(state.model.model);
    host.replaceChildren(...Array.from(values, name => { const option = document.createElement("option"); option.value = name; return option; }));
  }
  function syncChatComposerModel(model, force = false) {
    if (!model) return;
    const name = $("#chat-model"), thinking = $("#chat-thinking"), effort = $("#chat-reasoning");
    const thinkingAvailable = model.provider === "deepseek";
    if (force || name.dataset.edited !== "true") name.value = model.model || "";
    if (force || thinking.dataset.edited !== "true" || !thinkingAvailable) thinking.checked = thinkingAvailable && model.thinking_enabled !== false;
    if (force || effort.dataset.edited !== "true") effort.value = ["low", "high", "max"].includes(model.reasoning_effort) ? model.reasoning_effort : "max";
    thinking.disabled = !thinkingAvailable;
    effort.disabled = !thinkingAvailable || !thinking.checked;
    $("#chat-thinking-note").hidden = thinkingAvailable;
    if (force) { delete name.dataset.edited; delete thinking.dataset.edited; delete effort.dataset.edited; }
    addChatModelChoices();
  }
  async function fetchChatModels() {
    const button = $("#chat-model-refresh"); button.disabled = true;
    try {
      const value = await request("/api/local/model/models");
      const models = Array.isArray(value.models) ? value.models : [];
      addChatModelChoices(models);
      showMessage(models.length ? `已读取 ${models.length} 个模型，可在输入框中选择。` : "当前服务商未返回模型列表，可直接输入模型名称。", "success");
      $("#chat-model").focus();
    } catch (error) { showMessage(error.message || "模型列表暂时不可读取，可直接输入模型名称。", "warn"); }
    finally { button.disabled = false; }
  }
  async function workbenchAI(action, app = "bili") {
    const bili = app === "bili";
    const grant = $("#" + app + "-ai-grant"), revoke = $("#" + app + "-ai-revoke"), status = $("#" + app + "-ai-status");
    if (!grant || !revoke || !status || grant.disabled) return;
    grant.disabled = revoke.disabled = true;
    try {
      const vision = bili && $("#bili-ai-vision"), video = bili && $("#bili-ai-work-video"), audio = bili && $("#bili-ai-work-audio");
      const options = action ? {method: "POST", body: JSON.stringify({action,vision:action==="grant" && !!vision?.checked,work_audio:action==="grant" && !!audio?.checked,work_video:action==="grant" && !!video?.checked})} : {};
      const {active, vision:enabled, work_audio:allowAudio,work_video:allowVideo} = await request(bili ? "/api/local/workbench-ai" : "/api/local/workbench-ai/" + app, options);
      if (video) {
        if (audio) {
          audio.checked = active && !!allowAudio;
          audio.disabled = active;
        }
        video.checked = active && !!allowVideo;
        video.disabled = active;
      }
      if (vision) {
        vision.checked = active && !!enabled;
        vision.disabled = active;
      }
      grant.hidden = active;
      revoke.hidden = !active;
      status.textContent = active ? app === "wechat" ? "已允许。请在微信工作台的「模型与语音」中为当前账号选择连接工作站并保存。" : "已允许。请在" + (bili ? " B 站" : "抖音") + "工作台的「角色及设置」中选择连接工作站并保存。" : "未开放连接。请先保存模型配置。";
    } catch (error) {
      status.textContent = error.message;
    } finally { grant.disabled = revoke.disabled = false; }
  }
  $("#wechat-ai-grant")?.addEventListener("click", () => workbenchAI("grant", "wechat"));
  $("#wechat-ai-revoke")?.addEventListener("click", () => workbenchAI("revoke", "wechat"));
  $("#douyin-ai-grant")?.addEventListener("click", () => workbenchAI("grant", "douyin"));
  $("#douyin-ai-revoke")?.addEventListener("click", () => workbenchAI("revoke", "douyin"));
  $("#bili-ai-grant")?.addEventListener("click", () => workbenchAI("grant"));
  $("#bili-ai-revoke")?.addEventListener("click", () => workbenchAI("revoke"));

  async function loadModel(syncForm = false) {
    try {
      state.model = await request("/api/local/model");
      if (syncForm) { setModelForm(state.model); void workbenchAI(); void workbenchAI(undefined, "douyin"); void workbenchAI(undefined, "wechat"); }
      syncChatComposerModel(state.model);
      $("#model-setup-note").hidden = chatConfigured(); $("#open-settings-button").hidden = chatConfigured();
    } catch (error) {
      state.model = null; $("#model-setup-note").hidden = false; $("#open-settings-button").hidden = false;
      if (error.status !== 404) showMessage(error.message, "warn");
    }
  }
  function messageTime(value) {
    if (!value) return "";
    const date = new Date(value); if (Number.isNaN(date.getTime())) return String(value).slice(0, 16);
    return new Intl.DateTimeFormat("zh-CN", { hour: "2-digit", minute: "2-digit" }).format(date);
  }
  function itemText(item) { return typeof item.text === "string" ? item.text : (typeof item.content === "string" ? item.content : ""); }
  function chatAttachmentURL(raw) {
    if (typeof raw !== "string" || !raw) return "";
    try {
      const url = new URL(raw, window.location.origin);
      return url.origin === window.location.origin && url.pathname.startsWith("/api/local/chat/attachments/") ? url.href : "";
    } catch (_) { return ""; }
  }
  function appendChatAttachments(bubble, attachments) {
    if (!Array.isArray(attachments) || !attachments.length) return;
    const list = appElement("div", "", "chat-attachments");
    for (const item of attachments) {
      const source = item.server || item, name = String(source.name || item.file?.name || "附件");
      const download = chatAttachmentURL(source.download_url);
      const card = document.createElement(download ? "a" : "span");
      card.className = "chat-attachment";
      if (download) { card.href = download; card.setAttribute("download", name); }
      const preview = item.localPreviewURL || chatAttachmentURL(source.preview_url);
      if (String(source.mime || item.file?.type || "").startsWith("image/") && preview) {
        const thumbnail = document.createElement("img"); thumbnail.src = preview; thumbnail.alt = ""; thumbnail.loading = "lazy"; card.append(thumbnail);
      }
      card.append(appElement("span", name, "chat-attachment-name"));
      list.append(card);
    }
    bubble.append(list);
  }
  function renderChatDraftAttachments() {
    const host = $("#chat-attachment-list"); host.replaceChildren();
    for (const entry of state.chat.draftFiles) {
      const chip = appElement("span", "", "composer-attachment");
      if (entry.localPreviewURL) {
        const thumbnail = document.createElement("img"); thumbnail.src = entry.localPreviewURL; thumbnail.alt = ""; chip.append(thumbnail);
      }
      chip.append(appElement("span", entry.file.name, "composer-attachment-name"));
      const remove = memoryButton("×", "", () => {
        state.chat.draftFiles = state.chat.draftFiles.filter(file => file !== entry);
        if (entry.localPreviewURL) URL.revokeObjectURL(entry.localPreviewURL);
        renderChatDraftAttachments();
      });
      remove.setAttribute("aria-label", `移除附件 ${entry.file.name}`);
      chip.append(remove); host.append(chip);
    }
    host.hidden = !state.chat.draftFiles.length;
  }
  function addChatFiles(files) {
    const existing = new Set(state.chat.draftFiles.map(entry => `${entry.file.name}/${entry.file.size}/${entry.file.lastModified}`));
    for (const file of Array.from(files || [])) {
      if (!(file instanceof File)) continue;
      const key = `${file.name}/${file.size}/${file.lastModified}`;
      if (existing.has(key)) continue;
      existing.add(key);
      state.chat.draftFiles.push({ file, localPreviewURL: file.type.startsWith("image/") ? URL.createObjectURL(file) : "", server: null });
    }
    renderChatDraftAttachments();
  }
  function releaseSubmittedAttachments(requestID) {
    for (const entry of state.chat.submittedAttachments.get(requestID) || []) {
      if (entry.localPreviewURL) URL.revokeObjectURL(entry.localPreviewURL);
    }
    state.chat.submittedAttachments.delete(requestID);
    state.chat.submittedOptions.delete(requestID);
    state.chat.submittedScopes.delete(requestID);
  }
  function releaseAllChatAttachmentURLs(chat) {
    const entries = new Set([...chat.draftFiles, ...Array.from(chat.submittedAttachments.values()).flat()]);
    for (const entry of entries) if (entry.localPreviewURL) URL.revokeObjectURL(entry.localPreviewURL);
  }
  function renderFailedDraft(requestID, failure) {
    const bubble = document.createElement("article"), meta = document.createElement("div"), body = document.createElement("p"), line = document.createElement("div"), detail = document.createElement("span"), retry = document.createElement("button");
    bubble.className = "chat-bubble is-user";
    meta.className = "bubble-meta"; meta.textContent = "你";
    body.className = "bubble-text"; body.textContent = failure.text; body.hidden = !failure.text;
    line.className = "bubble-failure"; detail.textContent = failure.message;
    retry.type = "button"; retry.className = "text-action"; retry.textContent = "重试";
    retry.addEventListener("click", () => sendMessage(failure.text, requestID, failure.attachments));
    line.append(detail, retry); bubble.append(meta, body); appendChatAttachments(bubble, failure.attachments); bubble.append(line);
    chatStream.append(bubble);
  }
  function renderPendingDraft(failure) {
    const bubble = document.createElement("article"), meta = document.createElement("div"), body = document.createElement("p");
    bubble.className = "chat-bubble is-user is-pending";
    meta.className = "bubble-meta"; meta.textContent = "你 · 正在提交";
    body.className = "bubble-text"; body.textContent = failure.text; body.hidden = !failure.text;
    bubble.append(meta, body); appendChatAttachments(bubble, failure.attachments); chatStream.append(bubble);
  }
  function appendArtifactFolderActions(bubble, text) {
    const identifiers = new Set(String(text || "").match(/\bwork-[a-f0-9]{64}\b/g) || []);
    if (!identifiers.size) return;
    const actions = appElement("div", "", "artifact-folder-actions");
    for (const identifier of identifiers) {
      const id = "artifact-" + identifier;
      const preview = memoryButton("在作品大全预览", "artifact-folder-action", () => void openWorkInCatalog(id));
      preview.setAttribute("aria-label", `在作品大全预览成品 ${identifier.slice(0, 13)}`);
      actions.append(preview);
      const button = memoryButton("打开成品目录", "artifact-folder-action", async () => {
        button.disabled = true;
        try {
          await request(`/api/local/works/${encodeURIComponent(id)}/reveal`, { method: "POST" });
          showMessage("已在成品目录中选中该文件。", "success");
        } catch (error) { showMessage(error.message || "成品目录暂时无法打开。", "warn"); }
        finally { button.disabled = false; }
      });
      button.setAttribute("aria-label", `打开成品 ${identifier.slice(0, 13)} 的目录`);
      actions.append(button);
    }
    bubble.append(actions);
  }
  function updateJumpLatest() {
    const distance = chatStream.scrollHeight - chatStream.clientHeight - chatStream.scrollTop;
    $("#chat-jump-latest").hidden = !state.chat.items.length || distance <= 48;
  }
  function renderChat(scroll = {}) {
    const previousScroll = chatStream.scrollTop;
    const previousHeight = chatStream.scrollHeight;
    const wasAtLatest = previousHeight - chatStream.clientHeight - previousScroll <= 48;
    chatStream.replaceChildren();
    if (!state.chat.items.length) {
      const empty = document.createElement("div"), title = document.createElement("strong"), hint = document.createElement("span");
      empty.className = "chat-empty"; title.textContent = "从一句话开始"; hint.textContent = "大肥鱼会在这里记下这段对话。";
      empty.append(title, hint);
      chatStream.append(empty);
    }
    const latestAssistant = state.chat.items.reduce((latest, item, index) => item.role === "assistant" ? index : latest, -1);
    let recoveryID = "";
    if (!state.chat.busy && !state.chat.pending.size && !state.chat.backgroundPending) {
      for (let index = state.chat.items.length - 1; index > latestAssistant; index -= 1) {
        const item = state.chat.items[index];
        if (item.role !== "assistant" && item.request_id) { recoveryID = item.request_id; break; }
      }
    }
    for (const item of state.chat.items) {
      const assistant = item.role === "assistant", bubble = document.createElement("article");
      bubble.className = `chat-bubble is-${assistant ? "assistant" : "user"}`;
      if (!assistant && state.chat.pending.has(item.request_id)) bubble.classList.add("is-pending");
      const meta = document.createElement("div"); meta.className = "bubble-meta"; meta.textContent = assistant ? "大肥鱼" : "你";
      const time = messageTime(item.time || item.created_at);
      if (time) { const timeNode = document.createElement("time"); timeNode.textContent = time; meta.append(timeNode); }
      if (assistant && state.chat.memoryLinks.has(item.request_id)) {
        const link = document.createElement("button"); link.type = "button"; link.className = "text-action chat-link-action"; link.textContent = "关联继续";
        link.setAttribute("aria-label", `关联继续${time ? " · " + time : "此回复"}`);
        link.addEventListener("click", () => { state.chat.link = { id: item.request_id, time }; renderChat(); $("#chat-input").focus(); }); meta.append(link);
      }
      const text = itemText(item), body = document.createElement("p"); body.className = "bubble-text"; body.textContent = text; body.hidden = !text; bubble.append(meta, body);
      appendChatAttachments(bubble, item.attachments);
      if (assistant) appendArtifactFolderActions(bubble, text);
      if (!assistant && (state.chat.failed.has(item.request_id) || item.request_id === recoveryID)) {
        const failure = state.chat.failed.get(item.request_id) || { message: "未收到回复。" }, line = document.createElement("div"), detail = document.createElement("span"), retry = document.createElement("button");
        line.className = "bubble-failure"; detail.textContent = failure.message; retry.type = "button"; retry.className = "text-action"; retry.textContent = "重试";
        retry.addEventListener("click", () => sendMessage(itemText(item), item.request_id, item.attachments)); line.append(detail, retry); bubble.append(line);
      }
      chatStream.append(bubble);
    }
    const persistedRequestIDs = new Set(state.chat.items.filter((item) => item.role !== "assistant").map((item) => item.request_id));
    for (const [requestID, pending] of state.chat.pending) {
      if (!persistedRequestIDs.has(requestID)) renderPendingDraft(pending);
    }
    for (const [requestID, failure] of state.chat.failed) {
      if (!persistedRequestIDs.has(requestID)) renderFailedDraft(requestID, failure);
    }
    $("#load-older-button").hidden = !state.chat.hasMore || state.chat.loading;
    $("#chat-progress").textContent = Array.from(state.chat.pending.values()).some(item => item.uploading) ? "正在上传附件…" : state.chat.busy || state.chat.pending.size ? "正在等待回复…" : state.chat.backgroundPending ? "后台任务完成后会继续回复" : "";
    $("#chat-memory-link").hidden = !state.chat.link;
    $("#chat-memory-link-label").textContent = state.chat.link ? `已关联${state.chat.link.time ? " · " + state.chat.link.time : "此回复"}，发送时核对资料授权` : "";
    chatStream.setAttribute("aria-busy", String(state.chat.loading || state.chat.busy || state.chat.pending.size > 0));
    chatStream.scrollTop = scroll.toLatest ? chatStream.scrollHeight : scroll.olderAnchor ? scroll.olderAnchor.top + chatStream.scrollHeight - scroll.olderAnchor.height : wasAtLatest ? chatStream.scrollHeight : previousScroll;
    updateJumpLatest();
  }
  function mergeItems(incoming, replace) {
    const mapped = replace ? new Map() : new Map(state.chat.items.map((item) => [item.id || `${item.role}/${item.time}/${item.text}`, item]));
    for (const item of incoming) mapped.set(item.id || `${item.role}/${item.time}/${item.text}`, item);
    state.chat.items = Array.from(mapped.values()).sort((a, b) => String(a.time || a.created_at || "").localeCompare(String(b.time || b.created_at || "")));
  }
  async function loadChat(replace = false) {
    const current = state.chat;
    if (!state.home || !state.home.initialized) return;
    if (current.loading) { if (replace) current.refreshRequested = true; return; }
    current.loading = true; current.refreshRequested = false; renderChat();
    try {
      const query = new URLSearchParams({ limit: "40" }); if (!replace && current.nextCursor) query.set("cursor", current.nextCursor);
      const data = await request(`/api/local/chat?${query.toString()}`);
      if (current !== state.chat) return;
      const incoming = Array.isArray(data.items) ? data.items : [];
      const serverCleared = replace && !incoming.length && !data.has_more && !data.busy;
      mergeItems(incoming, serverCleared);
      if (serverCleared) current.olderLoaded = false;
      if (!replace || !current.olderLoaded) { current.nextCursor = data.next_cursor || ""; current.hasMore = Boolean(data.has_more); }
      if (!replace) current.olderLoaded = true;
      if (serverCleared) current.memoryLinks.clear();
      for (const id of data.memory_link_requests || []) current.memoryLinks.add(id);
      if (!current.initialLoaded) { current.initialLoaded = true; current.initialLatestPending = true; }
      state.chat.busy = Boolean(data.busy);
      current.retry = 0;
      current.backgroundPending = data.background_pending === true;
      const settled = new Set(state.chat.items.filter((item) => item.role === "assistant" && item.request_id).map((item) => item.request_id));
      for (const requestID of settled) { state.chat.pending.delete(requestID); state.chat.failed.delete(requestID); releaseSubmittedAttachments(requestID); }
    } catch (error) {
      if (current !== state.chat || appSessionExpired([{ status: "rejected", reason: error }])) return;
      // Back off instead of retrying a failing local service every 1.6s.
      current.retry = Math.min((current.retry || 1600) * 2, 8000);
      if (error.status !== 404) showMessage(error.message, "warn");
    } finally {
      if (current === state.chat) {
        current.loading = false;
        const olderAnchor = replace ? null : { top: chatStream.scrollTop, height: chatStream.scrollHeight };
        const toLatest = current.initialLatestPending && activeView === "chat" && !document.hidden;
        renderChat({ olderAnchor, toLatest });
        if (toLatest) current.initialLatestPending = false;
        if (current.refreshRequested && activeView === "chat" && !document.hidden) void loadChat(true);
        else schedulePoll();
      }
    }
  }
  function schedulePoll() {
    const current = state.chat;
    window.clearTimeout(current.poll); current.poll = 0;
    if (!state.home?.initialized || activeView !== "chat" || document.hidden || !(current.busy || current.pending.size || current.backgroundPending)) return;
    current.poll = window.setTimeout(() => { if (current === state.chat) void loadChat(true); }, current.retry || 1600);
  }
  async function runChatHistoryAction(action) {
    if (chatHistoryBusy) return;
    chatHistoryBusy = true;
    const feedback = $("#chat-history-feedback");
    const buttons = [$("#chat-clear-button"), $("#chat-compress-button")];
    buttons.forEach((button) => { button.disabled = true; });
    feedback.textContent = action === "clear" ? "正在清空本机聊天记录…" : "正在压缩本机聊天上下文…";
    try {
      const result = await request(`/api/local/chat/${action}`, { method: "POST", body: "{}" });
      if (action === "clear") {
        const previous = state.chat;
        window.clearTimeout(previous.poll);
        for (const requestID of previous.submittedAttachments.keys()) releaseSubmittedAttachments(requestID);
        state.chat = newChatView();
        state.chat.draftFiles = previous.draftFiles;
        state.chat.modelChoices = previous.modelChoices;
        state.chat.draftAppID = previous.draftAppID;
        renderChat();
        feedback.textContent = `已清空 ${Number(result.cleared_messages) || 0} 条本机聊天消息。${result.warning || ""}`;
        void loadRecentMemory();
      } else {
        feedback.textContent = result.changed
          ? `已压缩 ${Number(result.compressed_now) || 0} 条历史消息，最近 ${Number(result.recent_remaining) || 0} 条保留在上下文中。${Number(result.remaining_eligible) > 0 ? "仍有较早消息，可继续压缩。" : ""}${result.warning || ""}`
          : "当前没有需要压缩的聊天历史。";
      }
    } catch (error) {
      feedback.textContent = error.message || "操作未完成，请稍后重试。";
    } finally {
      chatHistoryBusy = false;
      buttons.forEach((button) => { button.disabled = false; });
    }
  }
  function newRequestID() { return window.crypto && typeof window.crypto.randomUUID === "function" ? window.crypto.randomUUID() : `local-${Date.now()}-${Math.random().toString(16).slice(2)}`; }
  function chatMessageOptions() {
    const model = $("#chat-model").value.trim() || state.model?.model || "";
    return state.model?.provider === "deepseek"
      ? { model, thinking_enabled: $("#chat-thinking").checked, reasoning_effort: $("#chat-reasoning").value }
      : { model };
  }
  async function sendMessage(raw, requestID = newRequestID(), suppliedAttachments = null) {
    const current = state.chat;
    const fresh = arguments.length === 1;
    const text = String(raw || "");
    const attachments = fresh ? current.draftFiles.slice() : current.submittedAttachments.get(requestID) || (Array.isArray(suppliedAttachments) ? suppliedAttachments : []);
    if ((!text.trim() && !attachments.length) || current.pending.has(requestID)) return;
    if (!chatConfigured()) { setActiveView("settings"); showMessage("先保存可用的聊天模型，再发送消息。", "warn"); return; }
    const continuation = current.submittedLinks.get(requestID) || (fresh ? current.link?.id || "" : "");
    if (continuation) current.submittedLinks.set(requestID, continuation);
    const appID = current.submittedScopes.get(requestID) || (fresh ? current.draftAppID : "");
    if (appID) current.submittedScopes.set(requestID, appID);
    if (fresh) {
      current.link = null;
      current.draftFiles = [];
      renderChatDraftAttachments();
      $("#chat-input").value = "";
      current.draftAppID = "";
    }
    current.submittedAttachments.set(requestID, attachments);
    const modelSelection = current.submittedOptions.get(requestID) || chatMessageOptions();
    current.submittedOptions.set(requestID, modelSelection);
    const pending = { text, attachments, uploading: attachments.some(item => item.file && !item.server?.id) };
    current.pending.set(requestID, pending); current.failed.delete(requestID); renderChat();
    // Only an explicit send/retry brings its result into view. Background
    // refreshes and reading older pages preserve the user's scroll position.
    chatStream.scrollTop = chatStream.scrollHeight;
    schedulePoll();
    try {
      const attachmentIDs = [];
      for (const entry of attachments) {
        let attached = entry.server || entry;
        if (!attached.id && entry.file) {
          const formData = new FormData(); formData.append("file", entry.file, entry.file.name);
          const value = await request("/api/local/chat/attachments", { method: "POST", formData });
          if (!value.attachment?.id) throw new Error("附件未能保存，请重试。");
          entry.server = value.attachment;
          attached = entry.server;
        }
        if (attached.id) attachmentIDs.push(attached.id);
      }
      pending.uploading = false; renderChat();
      const result = await request("/api/local/chat", { method: "POST", body: JSON.stringify({ request_id: requestID, text, attachments: attachmentIDs, model_selection: modelSelection, ...(appID ? { app_id: appID } : {}), ...(continuation ? { continue_request_id: continuation } : {}) }) });
      if (current !== state.chat) return;
      if (result.status === "completed") state.chat.pending.delete(requestID);
      if (result.status === "no_reply") {
        state.chat.pending.delete(requestID);
        showMessage("本轮没有生成回复。", "warn");
      }
      await loadChat(true);
      if (result.status === "no_reply") releaseSubmittedAttachments(requestID);
    } catch (error) {
      if (current !== state.chat || appSessionExpired([{ status: "rejected", reason: error }])) return;
      current.pending.delete(requestID); current.failed.set(requestID, { text, attachments, message: error.message || responseMessage(error.status) });
      await loadChat(true); renderChat();
    } finally { if (current === state.chat) { if (activeView === "chat" && !document.hidden) chatStream.scrollTop = chatStream.scrollHeight; schedulePoll(); } }
  }
  async function loadSession() {
    try {
      const session = await request("/api/session"); state.csrf = String(session.csrf || session.csrf_token || "");
      if (!authenticated(session)) { showConnection(); return; }
      await loadHome();
      if (state.home?.initialized) {
        try {
          const draft = window.sessionStorage.getItem("douyin-creation-chat-draft");
          if (draft && prepareDouyinWorkbenchChat(draft)) window.sessionStorage.removeItem("douyin-creation-chat-draft");
          if (window.sessionStorage.getItem("douyin-open-project-tools") === "1") {
            window.sessionStorage.removeItem("douyin-open-project-tools");
            setActiveView("project-tools"); selectToolPanel("public");
          }
        } catch (_) { /* Browser storage may be unavailable; keep the page usable. */ }
      }
    } catch (error) { if (error.status === 401 || error.status === 403) { state.csrf = ""; showConnection(); return; } showConnection(); showMessage("暂时无法连接本机服务，请稍后再试。", "error"); }
  }
  async function saveHome(action) {
    if (state.busy || !state.home) return; setBusy(true); showMessage("");
    try {
      const payload = { action }; if (action !== "initialize") payload.revision = Number(state.home.revision || 0);
      await request("/api/local/home", { method: "POST", body: JSON.stringify(payload) }); await loadHome();
      showMessage(action === "initialize" ? "大肥鱼的家已经准备好。" : "工作空间授权已更新。", "success");
    } catch (error) {
      if (error.status === 409) { try { await loadHome(); } catch (_) {} showMessage("状态已经更新，已刷新当前信息。", "warn"); }
      else if (error.status === 401 || error.status === 403) { state.csrf = ""; showConnection(); showMessage("本机连接暂时不可用，请重试。", "warn"); }
      else showMessage(error.message || responseMessage(error.status), "error");
    } finally { setBusy(false); }
  }
  async function saveModel(event) {
    event.preventDefault();
    const payload = { revision: Number($("#model-revision").value || 0), provider: $("#model-provider").value, base_url: $("#model-base-url").value.trim(), model: $("#model-name").value.trim(), max_tokens: Number($("#model-max-tokens").value), thinking_enabled: $("#model-thinking").checked, task_reasoning: $("#model-task-reasoning").value, direct_media_input: $("#model-direct-media").checked, reasoning_effort: $("#model-reasoning").value, api_key: $("#model-api-key").value, clear_key: $("#model-clear-key").checked };
    const button = $("#model-save"); button.disabled = true;
    try {
      state.model = await request("/api/local/model", { method: "PUT", body: JSON.stringify(payload) }); setModelForm(state.model); syncChatComposerModel(state.model, true);
      $("#model-setup-note").hidden = chatConfigured(); $("#open-settings-button").hidden = chatConfigured(); showMessage("聊天模型已保存。", "success"); setActiveView("chat");
    } catch (error) {
      if (error.status === 409 && /已更新/.test(String(error.body && error.body.error || error.message))) {
        try {
          const latest = await request("/api/local/model");
          state.model = latest;
          $("#model-revision").value = String(latest.revision || 0);
          $("#model-api-key").placeholder = latest.key_configured ? "已保存；留空不改" : "填写后保存";
        } catch (_) { /* Keep the user's draft when a refresh is unavailable. */ }
        showMessage("设置已在别处更新。已保留这次编辑，请确认后重新保存。", "warn");
      }
      else showMessage(error.message || responseMessage(error.status), "error");
    } finally { button.disabled = false; }
  }
  $("#connection-retry").addEventListener("click", loadSession);
  initializeButton.addEventListener("click", () => saveHome("initialize"));
  accessButton.addEventListener("click", () => saveHome(state.home && state.home.home_access ? "pause" : "authorize"));
  settingsAccessButton.addEventListener("click", () => saveHome(state.home && state.home.home_access ? "pause" : "authorize"));
  $("#open-memory-button").addEventListener("click", () => { setActiveView("memory"); $("#memory-tab").focus(); });
  $("#memory-source-load").addEventListener("click", () => void loadMemorySources());
  $("#memory-source").addEventListener("change", (event) => {
    memory.source = event.target.value === "" ? null : memory.sources[Number(event.target.value)];
    memory.sourceVersion = ""; memory.cursor = ""; memory.selected = "";
    void loadMemoryPage();
  });
  $("#memory-filters").addEventListener("click", (event) => {
    const button = event.target.closest("button[data-kind]");
    if (!button || memory.kind === button.dataset.kind) return;
    memory.kind = button.dataset.kind; memory.cursor = ""; memory.selected = "";
    void loadMemoryPage();
  });
  $("#memory-modes").addEventListener("click", (event) => {
    const button = event.target.closest("button[data-mode]");
    if (button) { memory.mode = button.dataset.mode; renderMemoryPage(); }
  });
  $("#memory-next").addEventListener("click", () => { memory.cursor = memory.next; void loadMemoryPage(); });
  $("#memory-first").addEventListener("click", () => { memory.cursor = ""; void loadMemoryPage(); });
  $("#apps-search").addEventListener("input", () => renderApps(false));
  $("#apps-filter").addEventListener("change", () => renderApps(false));
  for (const [index, name] of tabs.entries()) {
    const tab = $(`#${name}-tab`);
    tab.addEventListener("click", () => { showMessage(""); setActiveView(name); });
    tab.addEventListener("keydown", (event) => {
      const positions = { ArrowLeft: (index + tabs.length - 1) % tabs.length, ArrowRight: (index + 1) % tabs.length, ArrowUp: (index + tabs.length - 1) % tabs.length, ArrowDown: (index + 1) % tabs.length, Home: 0, End: tabs.length - 1 };
      if (!Object.hasOwn(positions, event.key)) return;
      event.preventDefault();
      const selected = tabs[positions[event.key]];
      showMessage("");
      setActiveView(selected);
      $(`#${selected}-tab`).focus();
    });
  }
  $("#apps-refresh").addEventListener("click", () => { appFeedback(""); loadApps(); });
  $("#app-dialog-refresh").addEventListener("click", () => { clearWechatRelocation(apps); appFeedback(""); loadApps(); });
  $("#tool-dialog-refresh").addEventListener("click", () => {
    projectToolsFeedback("");
    loadProjectTools();
    const id = projectTools.openID;
    if (id === "media-understanding") {
      void loadLocalVision();
      void projectTools.aliyunBalance?.refresh();
    }
    if (deploymentDescriptor(id)) void loadDeployment(id);
    if (id === "obs-preview") void loadOBSDeployment(projectTools, true);
  });
  $("#tool-dialog-close").addEventListener("click", () => $("#tool-dialog").close());
  $("#tool-dialog").addEventListener("close", () => {
    const id = projectTools.openID;
    if (id === "media-understanding") {
      projectTools.vision.generation += 1; projectTools.vision.loading = false; projectTools.vision.saving = false;
      projectTools.aliyunBalance = null;
    }
    const spec = deploymentDescriptor(id);
    if (spec) { projectTools[spec.state].generation += 1; projectTools[spec.state].approved = false; }
    if (id === "obs-preview") { stopOBSPreviewOnLeave(); invalidateOBSDeploymentView(); }
    projectTools.openID = "";
    renderLiveSafety();
    $("#project-tools-view").insertBefore($("#project-tools-feedback"), $("#project-tools-list"));
    $("#tool-dialog-body").replaceChildren(); $("#tool-dialog-body").scrollTop = 0;
    const opener = [...$("#project-tools-list").querySelectorAll("button")].find((button) => button.dataset.tool === id);
    if (opener && activeView === "project-tools") opener.focus({ preventScroll: true });
  });
  $("#app-configuration-open").addEventListener("click", openAppConfiguration);
  $("#app-configuration-close").addEventListener("click", () => $("#app-configuration").close());
  $("#app-configuration-refresh").addEventListener("click", async () => {
    const view = appConfiguration;
    if (!view) return;
    await Promise.all([readAppConfiguration(view), loadApps()]);
    if (appConfiguration === view) selectAppConfiguration(view, view.section);
  });
  $("#app-configuration").addEventListener("close", () => {
    if ($("#app-configuration").open) return;
    const closed = appConfiguration;
    appConfiguration?.controller.abort();
    appConfiguration?.douyinReadAbort?.abort();
    appConfiguration?.douyinWorksAbort?.abort();
    appConfiguration?.douyinNoticeAbort?.abort();
    appConfiguration?.douyinRoundsAbort?.abort();
    appConfiguration?.surfAbort?.abort();
    appConfiguration = null;
    $("#app-configuration").classList.remove("wechat-legacy-skin", "douyin-workbench-skin");
    stopAppConfigurationReads();
    $("#app-configuration-body").replaceChildren();
    renderLiveSafety();
    if (activeView === "apps") {
      if ($("#app-dialog").open) {
        renderApps();
        $("#app-dialog-body").scrollTop = closed?.returnScroll || 0;
        const shortcut = closed?.returnSection && $("#app-dialog-body").querySelector('[data-configuration-section="' + CSS.escape(closed.returnSection) + '"]');
        (shortcut || (closed?.returnFocus?.isConnected && closed.returnFocus) || $("#app-configuration-open")).focus({ preventScroll: true });
      } else {
        const opener = closed?.record.id;
        apps.openID = "";
        $("#apps-view").insertBefore($("#apps-feedback"), $("#apps-view .apps-layout"));
        renderApps(false);
        const button = [...$("#apps-list").querySelectorAll("[data-app]")].find((entry) => entry.dataset.app === opener);
        (button || $("#apps-search")).focus({ preventScroll: true });
      }
    }
  });
  $("#app-dialog-close").addEventListener("click", () => $("#app-dialog").close());
  $("#app-dialog").addEventListener("keydown", (event) => {
    if (event.key === "Escape" && !event.defaultPrevented) { event.preventDefault(); $("#app-dialog").close(); }
  });
  $("#app-dialog").addEventListener("close", () => {
    if ($("#app-dialog").open) return;
    const opener = apps.openID;
    clearWechatRelocation(apps); stopDouyinWebLoginPolling(apps); stopDouyinInteractionWork(apps); stopDouyinLiveInspection(apps);
    apps.openID = ""; renderLiveSafety();
    $("#apps-view").insertBefore($("#apps-feedback"), $("#apps-view .apps-layout"));
    if (activeView === "apps" && opener) {
      renderApps(false);
      const button = [...$("#apps-list").querySelectorAll("[data-app]")].find((entry) => entry.dataset.app === opener);
      (button || $("#apps-search")).focus({ preventScroll: true });
    }
  });
  $("#tool-files-select-all").addEventListener("change",()=>{for(const box of $("#tool-files-list").querySelectorAll("input[type=checkbox]")){box.checked=$("#tool-files-select-all").checked;box.closest(".tool-file-row").classList.toggle("is-selected",box.checked);if(box.checked)selectedToolFiles.add(box.dataset.fileId);else selectedToolFiles.delete(box.dataset.fileId);}updateFileSelection();});
  $("#tool-files-delete").addEventListener("click", async()=>{
    if(!selectedToolFiles.size)return;
    const ids=[...selectedToolFiles];$("#tool-files-delete").disabled=true;
    try{
      const preview=await request("/api/local/tool-files/delete",{method:"POST",body:JSON.stringify({ids,preview:true})});
      if(!window.confirm(`永久删除选中的资源及关联文件，共 ${preview.files.length} 个文件？\n素材索引和任务输出引用也会清理，此操作不可恢复。\n\n${preview.files.join("\n")}`))return;
      const result=await request("/api/local/tool-files/delete",{method:"POST",body:JSON.stringify({ids})});
      await loadToolFiles(false);$("#tool-files-status").textContent=`已永久删除 ${result.deleted.length} 个文件。${result.failures.length ? "未删除："+result.failures.join("；") : "关联索引已更新。"}`;
    }catch(error){$("#tool-files-status").textContent=error.message;}finally{updateFileSelection();}
  });
  $("#tool-files-tab").addEventListener("click", () => selectToolPanel(projectTools.panel === "files" ? projectTools.catalogPanel : "files"));
  for (const [index, [id, panel]] of projectToolTabs.entries()) {
    const tab = $("#" + id);
    tab.addEventListener("click", () => selectToolPanel(panel));
    tab.addEventListener("keydown", (event) => {
      if (!["ArrowLeft", "ArrowRight", "Home", "End"].includes(event.key)) return;
      event.preventDefault();
      const length = projectToolTabs.length;
      const offset = event.key === "ArrowRight" ? 1 : -1;
      const [nextID, next] = projectToolTabs[event.key === "Home" ? 0 : event.key === "End" ? length - 1 : (index + offset + length) % length];
      selectToolPanel(next);
      $("#" + nextID).focus();
    });
  }
  $("#agent-tool-form").addEventListener("submit", startAgentToolRun);
  $("#agent-tool-script").addEventListener("change", () => {
    renderAgentToolResult(projectTools.agent);
    if ($("#agent-tool-source").open) void loadAgentToolSource(projectTools.agent);
  });
  $("#agent-tool-source").addEventListener("toggle", (event) => {
    if (event.currentTarget.open) void loadAgentToolSource(projectTools.agent);
  });
  $("#agent-tool-cancel").addEventListener("click", () => { void updateAgentToolRun(projectTools.agent, true); });
  $("#tool-files-refresh").addEventListener("click", () => loadToolFiles(false));
  $("#tool-files-more").addEventListener("click", () => loadToolFiles(true));
  $("#tool-files-query").addEventListener("keydown", (event) => { if (event.key === "Enter") loadToolFiles(false); });
  $("#project-tools-refresh").addEventListener("click", () => { projectToolsFeedback(""); refreshProjectToolsPanel(); });
  $("#open-settings-button").addEventListener("click", () => setActiveView("settings")); $("#back-to-chat-button").addEventListener("click", () => setActiveView("chat"));
  $("#model-form").addEventListener("submit", saveModel);
  $("#persona-form").addEventListener("submit", savePersonaDocument);
  $("#persona-content").addEventListener("input", () => {
    const draft = state.personaDocument;
    if (!draft.loaded) return;
    draft.dirty = $("#persona-content").value !== draft.content;
    personaStatus(draft.dirty ? "主角色有未保存的修改。" : "主角色与已保存内容一致。");
  });
  $("#persona-reload").addEventListener("click", () => {
    if (state.personaDocument.dirty && !window.confirm("当前主角色修改尚未保存。重新读取会替换编辑内容，是否继续？")) return;
    void loadPersonaDocument(true);
  });
  $("#model-thinking").addEventListener("change", () => { $("#model-reasoning").disabled = !$("#model-thinking").checked; });
  $("#chat-attach").addEventListener("click", () => $("#chat-file-input").click());
  $("#chat-file-input").addEventListener("change", (event) => { addChatFiles(event.target.files); event.target.value = ""; });
  $("#chat-model-refresh").addEventListener("click", () => void fetchChatModels());
  $("#chat-model").addEventListener("input", () => { $("#chat-model").dataset.edited = "true"; });
  $("#chat-thinking").addEventListener("change", () => { $("#chat-thinking").dataset.edited = "true"; $("#chat-reasoning").disabled = !$("#chat-thinking").checked; });
  $("#chat-reasoning").addEventListener("change", () => { $("#chat-reasoning").dataset.edited = "true"; });
  const dragHasFiles = (event) => Array.from(event.dataTransfer?.types || []).includes("Files");
  document.addEventListener("dragover", (event) => {
    if (activeView !== "chat" || !dragHasFiles(event)) return;
    event.preventDefault(); event.dataTransfer.dropEffect = "copy";
    $("#chat-form").classList.add("is-drag-over");
  });
  document.addEventListener("dragleave", (event) => {
    if (!event.relatedTarget) $("#chat-form").classList.remove("is-drag-over");
  });
  document.addEventListener("drop", (event) => {
    $("#chat-form").classList.remove("is-drag-over");
    if (activeView !== "chat" || !dragHasFiles(event)) return;
    event.preventDefault(); addChatFiles(event.dataTransfer.files);
  });
  $("#chat-form").addEventListener("submit", (event) => { event.preventDefault(); sendMessage($("#chat-input").value); });
  $("#chat-memory-link-cancel").addEventListener("click", () => { state.chat.link = null; renderChat(); $("#chat-input").focus(); });
  $("#load-older-button").addEventListener("click", () => loadChat(false));
  $("#chat-jump-latest").addEventListener("click", () => { chatStream.scrollTop = chatStream.scrollHeight; updateJumpLatest(); });
  chatStream.addEventListener("scroll", updateJumpLatest, { passive: true });
  $("#chat-compress-button").addEventListener("click", () => void runChatHistoryAction("compress"));
  $("#chat-clear-button").addEventListener("click", () => void runChatHistoryAction("clear"));
  document.addEventListener("visibilitychange", () => {
    if (document.hidden) { window.clearTimeout(state.chat.poll); state.chat.poll = 0; window.clearTimeout(liveSafety.timer); }
    else {
      void refreshLiveSafety();
      if (activeView === "chat" && state.home?.initialized) void loadChat(true);
      // Timers paused while hidden are re-armed once the window is visible.
      if (activeView === "apps") {
        scheduleAppLogin(apps);
        scheduleDouyinWebLoginPoll(apps);
      }
      if (activeView === "project-tools") scheduleOBSPreviewFrame();
    }
  });
  $("#open-logs-button").addEventListener("click", async () => {
    const feedback = $("#logs-state");
    if (window.chrome?.webview) {
      feedback.textContent = "正在打开日志文件夹…";
      window.chrome.webview.postMessage({ type: "open-logs" });
      return;
    }
    try {
      const runtime = await request("/api/local/runtime");
      feedback.textContent = runtime?.data_directory
        ? `请在文件管理器中打开：${runtime.data_directory} 下的 logs 文件夹。`
        : "日志位于本机数据目录下的 logs 文件夹。";
    } catch {
      feedback.textContent = "日志位于本机数据目录下的 logs 文件夹。";
    }
  });
  $("#live-safety-stop").addEventListener("click", stopActiveLive);
  if (window.chrome?.webview) {
    window.chrome.webview.addEventListener("message", (event) => {
      const value = event.data || {};
      if (value.type === "open-public-tools") { setActiveView("project-tools"); selectToolPanel("public"); return; }
      if (value.type === "open-douyin-project-tools") {
        if ($("#app-configuration").open) $("#app-configuration").close();
        if ($("#app-dialog").open) $("#app-dialog").close();
        setActiveView("project-tools"); selectToolPanel("public");
        return;
      }
      if (value.type === "prepare-douyin-creation-chat") { prepareDouyinWorkbenchChat(value.text); return; }
      if (value.type === "application-workbench-route-error") { appFeedback(value.message || "主工作站暂不可用，请稍后重试。", true); return; }
      if (value.type === "share-reader-auth-result") {
        if (value.ok === true) {
          appFeedback(value.message || "登录凭据已保存。");
          if (appConfiguration?.record?.id === "wechat") renderAppConfiguration();
        } else if (value.message) {
          appFeedback(value.message, true);
        }
        return;
      }
      if (value.type === "project-directory-picker-result") {
        const pending = pendingDirectoryPickers.get(String(value.request_id || ""));
        if (!pending) return;
        pendingDirectoryPickers.delete(String(value.request_id || ""));
        pending.input.disabled = false;
        if (value.cancelled !== true && typeof value.path === "string" && value.path.trim()) {
          pending.input.value = value.path.trim();
          pending.input.dispatchEvent(new Event("input", { bubbles: true }));
        } else if (typeof value.error === "string" && value.error.trim()) {
          projectToolsFeedback(value.error.trim(), true);
        }
        return;
      }
      if (value.type !== "desktop-control-state") return;
      desktopControl = {
        available: value.wechat_service_available === true,
        enabled: value.wechat_service_enabled === true,
        busy: value.busy === true,
      };
      if (appConfiguration?.record?.id === "wechat") renderAppConfiguration();
      else if (activeView === "apps") renderApps(false);
    });
  }
  loadSession();
})();
