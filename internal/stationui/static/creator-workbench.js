
(() => {
  "use strict";

  const pages = [
    ["overview", "总览与聊天", "chat"],
    ["rounds", "执行回合", "layers"],
    ["works", "作品与发布", "video"],
    ["settings", "角色及设置", "settings"]
  ];
  const paths = {
    chat: "M20 11.5a8 8 0 0 1-8.5 8 9 9 0 0 1-3.5-.7L4 21l.9-4A8 8 0 1 1 20 11.5ZM8 12h.1m3.9 0h.1m3.9 0h.1",
    layers: "m12 3 9 5-9 5-9-5 9-5ZM3 12l9 5 9-5M3 16l9 5 9-5",
    video: "M5 5h14a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V7a2 2 0 0 1 2-2Zm5 4 5 3-5 3Z",
    settings: "M9 3h6l.7 3 2 .9 2.6-.8 2 3.5-2 2.1v2.6l2 2.1-2 3.5-2.6-.8-2 .9-.7 3H9l-.7-3-2-.9-2.6.8-2-3.5 2-2.1v-2.6l-2-2.1 2-3.5 2.6.8 2-.9L9 3Zm3 6a3 3 0 1 0 0 6 3 3 0 1 0 0-6Z",
    send: "m21 3-7 18-4-7-7-4 18-7ZM10 14 21 3",
    play: "m8 5 12 7-12 7Z",
    pause: "M9 5v14m6-14v14",
    volume: "M4 9h4l5-4v14l-5-4H4Zm12 0a4 4 0 0 1 0 6m2.5-8a7 7 0 0 1 0 10",
    muted: "M4 9h4l5-4v14l-5-4H4Zm12 1 4 4m0-4-4 4",
    picture: "M3 5h18v14H3Zm10 7h8v7h-8Z",
    fullscreen: "M9 4H4v5m11-5h5v5M4 15v5h5m11-5v5h-5",
    like: "M7 10H4v10h3m0-10 5-7c2 0 2 2 1 6h5a2 2 0 0 1 2 2.5l-1.5 6a2 2 0 0 1-2 1.5H7Z",
    spark: "m12 2 2.8 7.2L22 12l-7.2 2.8L12 22l-2.8-7.2L2 12l7.2-2.8Z",
    plus: "M12 5v14M5 12h14"
  };
  function element(tag, className, ...children) {
    const node = document.createElement(tag);
    if (className) node.className = className;
    node.append(...children.filter((child) => child !== undefined && child !== null));
    return node;
  }
  function icon(name) {
    const ns = "http://www.w3.org/2000/svg";
    const svg = document.createElementNS(ns, "svg");
    svg.setAttribute("class", "cw-icon");
    svg.setAttribute("viewBox", "0 0 24 24");
    svg.setAttribute("aria-hidden", "true");
    const path = document.createElementNS(ns, "path");
    path.setAttribute("d", paths[name]);
    svg.append(path);
    return svg;
  }
  function button(label, kind, click, glyph) {
    const node = element("button", "cw-button " + kind, glyph ? icon(glyph) : null, label);
    node.type = "button";
    if (click) node.addEventListener("click", click);
    return node;
  }
  function option(value, label) {
    const node = element("option", "", label);
    node.value = value;
    return node;
  }
  function select(items, value, onChange) {
    const node = element("select", "", ...items.map(([id, name]) => option(id, name)));
    node.value = value;
    if (onChange) node.addEventListener("change", () => onChange(node.value));
    return node;
  }
  function cover(work) {
    if (work?.dynamic) return element("div", "cw-cover", icon("layers"));
    if (!work?.cover?.startsWith("/api/local/")) return element("div", "cw-cover", icon("video"));
    const node = element("img", "cw-cover");
    node.src = work.cover;
    node.alt = "";
    node.loading = "lazy";
    node.addEventListener("error", () => node.replaceWith(element("div", "cw-cover", icon("video"))));
    return node;
  }
  function avatar(name, url, style = "") {
    const fallback = element("span", "cw-account-avatar " + style, [...(name || "·")][0]);
    fallback.setAttribute("aria-hidden", "true");
    if (!url?.startsWith("/api/local/")) return fallback;
    const node = element("img", "cw-account-avatar " + style);
    node.src = url; node.alt = ""; node.loading = "lazy";
    node.addEventListener("error", () => node.replaceWith(fallback));
    return node;
  }
  function biliCommentImages(urls) {
    return Array.isArray(urls) ? urls.filter((url) => typeof url === "string" &&
      (url.startsWith("/api/local/apps/bilibili/workbench/comment-image?") || /^\/api\/local\/media\/[a-f0-9]{64}\/(?:BV[A-Za-z0-9]{10}|dynamic-[1-9]\d*)\/picture-\d+-[a-f0-9]{64}$/.test(url))) : [];
  }

  function optionalText(value) {
    return typeof value === "string" && value.trim() !== "null" ? value : "";
  }

  function biliComment(row) {
    return {
      id: String(row.rpid_str || row.rpid || ""), parent: String(row.parent_str || row.parent || ""),
      author: row.member?.uname,
      avatar: row.member?.avatar_url, level: Number(row.member?.level_info?.current_level) || 0,
      images: biliCommentImages(row.content?.image_urls),
      pictureChecked: row.content?.picture_checked, rootImage: !!row.content?.root_image,
      missingImage: !!(row.content?.missing_image || row.content?.invalid_image),
      text: row.content?.message, time: row.ctime, likes: Number(row.like) || 0,
      likeKnown: ["0", "1"].includes(String(row.action)), liked: String(row.action) === "1", replyCount: Number(row.rcount) || 0
    };
  }
  const zone = "Asia/Shanghai";
  const displayDate = new Intl.DateTimeFormat("zh-CN", { timeZone: zone, dateStyle: "short", timeStyle: "short", hourCycle: "h23" });
  const displayClock = new Intl.DateTimeFormat("zh-CN", { timeZone: zone, hour: "2-digit", minute: "2-digit", hourCycle: "h23" });
  const dateKey = new Intl.DateTimeFormat("sv-SE", { timeZone: zone, year: "numeric", month: "2-digit", day: "2-digit" });
  const timestamp = (value) => {
    if (value === "" || value == null) return NaN;
    const input = /^\d+$/.test(String(value)) ? Number(value) * (Number(value) < 1e12 ? 1000 : 1) : value;
    return new Date(input).getTime();
  };
  const prettyTime = (value, formatter = displayDate) => Number.isFinite(timestamp(value)) ? formatter.format(timestamp(value)) : "时间未记录";
  const statusText = { pending: "待处理", collecting: "收录中", running: "进行中", completed: "已完成", cancelled: "已取消" };
  const publicationStates = {
    draft: "草稿已保存", local_draft: "本机草稿", awaiting_receipt: "等待平台回执",
    accepted: "平台已受理", published: "已发布", failed: "发布失败", cancelled: "已取消"
  };
  const pill = (label, tone = "") => element("span", "cw-pill " + tone, label);
  const blank = (text) => element("p", "cw-empty", text);

  const usageNumbers = new Intl.NumberFormat("zh-CN");
  const usageMoney = new Intl.NumberFormat("zh-CN", { minimumFractionDigits: 2, maximumFractionDigits: 2 });
  function usageCost(total) {
    const values = [];
    if (total.priced_cny_requests) values.push(usageMoney.format(total.estimated_cny) + " 元");
    if (total.priced_usd_requests) values.push(usageMoney.format(total.estimated_usd) + " 美元");
    return values.join(" + ");
  }

  function creatorUsageBoard(appURL, request, standalone) {
    const format = usageNumbers;
    const categories = { chat: "应用内聊天", replies: "评论回复", vision: "画面识别", understanding: "作品解读", interests: "创作兴趣" };
    const heading = element("h2", "", "消耗看板");
    heading.id = "cw-usage-heading";
    const all = element("input");
    all.type = "checkbox";
    const date = element("input");
    date.type = "date"; date.value = dateKey.format(Date.now());
    const status = element("p", "cw-status");
    status.setAttribute("role", "status");
    const metrics = element("dl", "cw-usage-metrics");
    const detailBody = element("div", "cw-usage-details");
    detailBody.tabIndex = 0;
    detailBody.setAttribute("aria-label", "用量明细");
    const details = element("details", "cw-usage-breakdown", element("summary", "", "用量明细"), detailBody);
    details.hidden = true;
    details.firstElementChild.dataset.focusKey = "usage-breakdown";
    const board = element("section", "cw-usage-board");
    board.setAttribute("aria-labelledby", heading.id);
    const refresh = button("刷新用量", "quiet", () => void load());
    const dateLabel = element("label", "", "统计日期", date);
    const balance = element("span");
    balance.setAttribute("role", "status");
    const balanceRefresh = button("刷新余额", "quiet", () => void loadBalance());
    refresh.dataset.focusKey = "usage-refresh";
    balanceRefresh.dataset.focusKey = "usage-balance-refresh";
    date.dataset.focusKey = "usage-date";
    all.dataset.focusKey = "usage-all";
    const controls = element("div", "cw-tools cw-usage-date", dateLabel, element("label", "", all, "全部"), refresh);
    const balanceRow = element("div", "cw-tools cw-usage-balance", element("strong", "", "当前聊天模型余额"), balance, balanceRefresh);
    if (standalone) balanceRow.hidden = true;
    board.append(element("div", "cw-titleline", heading, controls), metrics, balanceRow, status, details);
    let version = 0, balanceVersion = 0;
    date.addEventListener("change", () => void load());
    all.addEventListener("change", () => { date.disabled = all.checked; void load(); });

    async function loadBalance() {
      const current = ++balanceVersion;
      balance.textContent = "正在查询…";
      balanceRefresh.disabled = true;
      try {
        const data = await request(appURL + "/model/balance");
        if (current === balanceVersion) {
          balance.textContent = data.balance_infos.map((info) =>
            usageMoney.format(Number(info.total_balance)) + (info.currency === "CNY" ? " 元" : " 美元")).join(" · ");
        }
      } catch (reason) {
        if (current === balanceVersion) balance.textContent = reason.message || "暂不可查";
      } finally {
        if (current === balanceVersion) balanceRefresh.disabled = false;
      }
    }

    function renderUsage({ total, items }) {
      const token = (row, field) => row.reported_requests ? format.format(row[field]) : "—";
      const values = [
        ["Token 总量", total.reported_requests ? format.format(total.input_tokens + total.output_tokens) : "—"],
        ["估算费用", usageCost(total) || (total.requests ? "未计价" : "—")]
      ];
      metrics.replaceChildren(...values.map(([label, value]) => element("div", "", element("dt", "", label), element("dd", "", value))));
      if (!total.requests) {
        status.textContent = all.checked ? "暂无可归属的用量记录。" : "该日期暂无可归属的用量记录。";
        details.hidden = true;
        return;
      }
      const missing = total.requests - total.reported_requests;
      const unpriced = total.reported_requests - total.priced_cny_requests - total.priced_usd_requests;
      status.textContent = "模型请求 " + format.format(total.requests) + " 次" +
        (missing ? " · " + format.format(missing) + " 次未返回 Token" : "") +
        (unpriced ? " · " + format.format(unpriced) + " 次有用量但未计价" : "");
      const tokens = element("p", "muted", "输入 " + token(total, "input_tokens") + " · 输出 " + token(total, "output_tokens") +
        " · 缓存命中 " + (total.cache_reported_requests ? format.format(total.cache_hit_tokens) : "—"));
      const table = element("table", "cw-usage-table", element("caption", "", "按用途"),
        element("thead", "", element("tr", "",
          ...["用途", "请求", "输入 Token", "输出 Token", "估算费用"].map((label) => element("th", "", label)))),
        element("tbody", "", ...items.map((row) => element("tr", "",
          element("th", "", categories[row.category] || row.category), element("td", "", format.format(row.requests)),
          element("td", "", token(row, "input_tokens")), element("td", "", token(row, "output_tokens")),
          element("td", "", usageCost(row) || "—")))));
      detailBody.replaceChildren(tokens, table);
      details.hidden = false;
    }

    async function load() {
      const current = ++version;
      metrics.replaceChildren();
      details.hidden = true;
      refresh.disabled = true;
      if (!all.checked && !date.value) {
        refresh.disabled = false;
        status.textContent = "请选择统计日期。";
        return;
      }
      status.textContent = "正在读取用量…";
      const params = new URLSearchParams({ date: all.checked ? "all" : date.value });
      try {
        const result = await request(appURL + "/workbench/usage?" + params);
        if (current === version) renderUsage(result);
      } catch (reason) {
        if (current === version) status.textContent = reason.message || "读取用量失败，请重试。";
      } finally {
        if (current === version) refresh.disabled = false;
      }
    }

    return { node: board, refresh: load, refreshBalance: loadBalance };
  }

  window.mountCreatorWorkbench = function (root, { app, request, close, standalone, localDouyin }) {
    const douyin = app === "douyin";
    const title = douyin ? "抖音" : "哔哩哔哩";
    const appURL = "/api/local/apps/" + app;
    const loginURL = appURL + "/web-login";
    const publicationsURL = "/api/local/publications";
    const sendJSON = (url, data, method = "POST") => request(url, { method, body: JSON.stringify(data) });
    const bili = (action, data) => sendJSON(appURL + "/workbench", { action, ...data });
    const state = {
      page: "overview", workTab: "public", works: [], workLoaded: false, workComplete: false,
      workID: "", query: "", account: null, chat: [], chatCursor: "", chatBusy: false, chatDraft: "", chatRequest: null,
      day: dateKey.format(Date.now()), workFilter: "", statusFilter: "", groups: [], expanded: "", automation: null,
      publications: [], publicationTotalKnown: false, profile: null, global: "",
      model: "", settingsDraft: null, material: "", materials: [], draftTitle: "", draftBody: "", draftJob: null,
      includeWorkstationDraft: false, interestReport: null, interestLimit: 5,
      accountPage: false,
      workMedia: new Map(), workComments: new Map(), commentSort: "hot", commentStatus: new Map(), reviews: new Map(), reviewIgnored: new Map(), reviewJobs: new Map(), reviewPolls: new Set(), commentLoads: new Map(), reviewLoads: new Map(), fullReviewLists: new Set(), reviewSelection: new Map(), busy: new Set(), errors: new Map(), editor: null, publicPlayer: null
    };

    const batchReview = standalone || localDouyin;
    const desktopPublisher = standalone || localDouyin;
    if (localDouyin) localDouyin.getLogin = () => connected() && !state.account.attempt_id ? state.account.revision : "";
    const nav = element("nav");
    nav.setAttribute("aria-label", "创作者工作台导航");
    const brand = element("div", "cw-brand");
    const header = element("header", "cw-header");
    const panel = element("div", "cw-page cw-content");
    panel.tabIndex = 0;
    panel.setAttribute("aria-label", "工作台内容");
    const main = element("main", "cw-main", header, panel);
    const accountPage = window.createCreatorWorkbenchAccount({
      douyin, standalone, localDouyin, request, send: sendJSON, getAccount: () => state.account,
      updateAccount(value, refresh = false) {
        if (localDouyin) { applyDesktopAccount(value); return; }
        if (standalone) { standalone.account(value); return; }
        if (!douyin) {
          const changed = applyStationBiliAccount(value);
          if (changed && connected()) {
            if (!state.busy.has("works")) void loadCatalog();
            void loadRounds({ fresh: true });
          }
          if (refresh || changed) void loadPublications();
          return;
        }
        const wasConnected = connected();
        state.account = value;
        if (refresh) {
          state.workComments.clear();
          state.commentStatus.clear();
          state.workMedia.clear();
          state.editor = null;
          state.interestReport = null;
          if (!connected()) {
            state.works = []; state.workID = ""; state.groups = []; state.automation = null;
          } else if (!wasConnected) {
            void loadCatalog();
            void loadRounds();
          }
          void loadPublications();
        }
      },
      isActive: () => state.accountPage,
      refreshInteractions() {
        state.workComments.clear();
        state.commentStatus.clear();
      },
      openReceipt,
      openWorks: () => { state.workTab = "drafts"; showPage("works"); },
      back: () => showPage("settings"),
      ui: { element, button, pill }
    });
    let generationLogin, generation;
    function generationFor(login) {
      return window.createCreatorWorkbenchGeneration({
        app, local: !!standalone, send: standalone ? (_, data) => standalone.videoTask(data, login) : sendJSON, ui: { element, button, select },
        async getWork(id) {
          if (standalone) return standalone.generatedWork(id, login);
          const result = await request("/api/local/works/artifact-" + encodeURIComponent(id));
          const item = result.item;
          if (!item?.preview_url?.startsWith("/api/local/works/") || !/\.(mp4|webm)$/i.test(item.name)) {
            throw new Error("生成成片预览暂不可用。");
          }
          return { ...item, id };
        },
        onUse(work) {
          if (state.busy.has("draft") || state.busy.has("materials") || (standalone && state.account.revision !== login)) return;
          if (standalone) state.publicationKey = "";
          state.materials = [work, ...state.materials.filter((item) => item.id !== work.id)];
          state.material = work.id;
          state.draftJob = null;
          render();
          panel.querySelector("[data-focus-key=draftTitle]")?.focus();
        }
      });
    }
    const reviewer = window.createPublicationReview({
      request, onChange: loadPublications, standalone: !!desktopPublisher,
      saveLocal: localDouyin ? saveReviewChanges : null
    });
    const rail = element("aside", "cw-rail", brand, nav);
    const navButtons = new Map();
    for (const [page, label, glyph] of pages) {
      const node = element("button", "cw-nav", icon(glyph), element("span", "", label));
      node.type = "button";
      node.setAttribute("aria-label", label);
      node.addEventListener("click", () => showPage(page));
      navButtons.set(page, node);
      nav.append(node);
    }
    async function usageRequest(url) {
      if (!localDouyin) return request(url);
      const account = state.account;
      if (!account || account.attempt_id) return window.standaloneUsage([]);
      const rows = await localDouyin.ai("usage", {login: account.revision});
      if (state.account?.revision !== account.revision || state.account.attempt_id) throw Error("请重新读取用量");
      const query = new URL(url, location.href).searchParams;
      const date = query.get("date"), work = query.get("work_id");
      return window.standaloneUsage(rows.filter(row => (!work || row.work === work) &&
        (date === "all" || dateKey.format(new Date(row.started)) === date)));
    }
    const usageBoard = creatorUsageBoard(appURL, usageRequest, standalone || localDouyin);
    const cleanupURL = appURL + "/creator-rounds";
    const cleanupJobURL = appURL + "/space-cleanup";
    const cleanup = douyin ? undefined : window.createCreatorWorkbenchCleanup({
      standalone: !!standalone,
      bili: standalone ? standalone.cleanup : bili,
      getContext: () => ({
        viewer: connected() ? String(state.account.mid || "") : "",
        revision: state.account?.revision,
        works: standalone ? state.works.filter(work => work.account && work.account === state.account.mid) : state.works,
        loaded: state.workLoaded,
        loading: standalone ? standalone.syncing() : state.busy.has("works"),
        error: standalone && !state.workLoaded ? "" : state.errors.get("works"),
        accountProblem: state.busy.has("account") ? "正在核对 B 站账号…" :
          state.errors.get("account") || "请在角色及设置中连接 B 站账号。"
      }),
      loadWorks: standalone ? standalone.refreshCatalog : loadCatalog,
      getHistory: (offset) => standalone ? standalone.cleanup("history", {offset}) : request(cleanupURL + "?view=cleanup&offset=" + offset),
      getJob: () => standalone ? standalone.cleanup("job") : request(cleanupJobURL),
      changeJob: (input) => standalone ? standalone.cleanup(input.action, input) : sendJSON(cleanupJobURL, input),
      onDeleted(work, parent, id) { applyDeletedWorkComment(work, parent, id); updateCommentColumn(work); },
      ui: { element, button }
    });
    root.replaceChildren(rail, main);
    if (cleanup) root.append(cleanup.dialog, cleanup.confirmation);
    if (cleanup?.reviewDialog) root.append(cleanup.reviewDialog);
    const cancelRoundDialog = element("dialog", "cw-cleanup cw-cleanup-confirm");
    const cancelRoundTitle = element("h3", "", "取消执行回合");
    cancelRoundTitle.id = "cw-cancel-round-title";
    cancelRoundDialog.setAttribute("aria-labelledby", cancelRoundTitle.id);
    const keepRound = button("保留回合", "", () => cancelRoundDialog.close());
    keepRound.autofocus = true;
    cancelRoundDialog.append(cancelRoundTitle, element("p", "", "取消尚未提交的点赞和回复。已提交到平台的互动会保留。"),
      element("div", "cw-tools", keepRound, button("确认取消回合", "primary", () => cancelRoundDialog.close("cancel-round"))));
    root.append(cancelRoundDialog);
    root.hidden = false;

    function error(name, problem) {
      state.errors.set(name, optionalText(problem?.message ?? String(problem ?? "")));
    }
    function message(name) {
      const text = state.errors.get(name);
      const node = element("div", "cw-status" + (text ? " error" : ""), text ?? "");
      node.setAttribute("role", "status");
      return node;
    }
    async function run(name, fn, refresh = true) {
      if (state.busy.has(name)) return;
      state.busy.add(name);
      error(name);
      if (refresh) render();
      try { return await fn(); }
      catch (reason) { error(name, reason); }
      finally {
        state.busy.delete(name);
        if (refresh) render();
      }
    }
    function releaseDouyinMedia() {
      state.publicPlayer?.dispose();
      state.publicPlayer = null;
      for (const work of state.works) work.gallery?.dispose();
    }
    function applyStationBiliAccount(value) {
      const previous = state.account?.mid;
      state.account = value;
      if (previous === value?.mid) return false;
      state.publicPlayer?.dispose();
      state.publicPlayer = null;
      state.works = [];
      state.workLoaded = state.workComplete = state.roundsLoaded = false;
      state.workSyncedAt = 0;
      state.workID = state.query = state.workFilter = state.statusFilter = state.expanded = "";
      state.workComments.clear();
      state.commentStatus.clear();
      state.workMedia.clear();
      state.reviews.clear();
      state.reviewIgnored.clear();
      state.reviewJobs.clear();
      state.reviewSelection.clear();
      state.fullReviewLists.clear();
      state.groups = [];
      state.editor = state.automation = state.interestReport = state.danmaku = null;
      return true;
    }
    function applyDesktopAccount(value) {
      const changed = state.account?.revision !== value.revision || state.account?.attempt_id !== value.attempt_id;
      state.account = value;
      if (!changed) return;
      releaseDouyinMedia();
      reviewer.reset?.();
      state.publications = []; state.materials = []; state.publicationTotalKnown = false;
      resetLocalDraft();
      keywordDrafts.clear();
      state.commentSettingsSaved = "";
      state.automation = null;
      if (["settings","works"].includes(state.page) && !state.accountPage) void localDouyin.loadInteraction();
      dyChat.resetChat();
      dyAssistant.resetAccount();
      dyAssistant.showAccount();
      void usageBoard.refresh();
      state.works = []; state.workID = ""; state.query = "";
      state.reviews.clear(); state.reviewIgnored.clear(); state.reviewJobs.clear(); state.reviewSelection.clear(); state.fullReviewLists.clear();
      state.deliveries = [];
      state.notices = null; state.expanded = state.workFilter = state.statusFilter = "";
      state.allDays = true; state.noticePages = 1;
      if (state.page === "rounds") void loadRounds();
      state.workLoaded = state.workComplete = state.moreWorks = false;
      state.catalogPages = 0;
      state.catalogBatch = null;
      state.workComments.clear(); state.commentStatus.clear(); state.errors.clear();
      if (connected() && !value.attempt_id) void loadCatalog();
    }
    function connected() {
      return douyin ? state.account?.state === "saved" && state.account.available === true && !state.account.paused : state.account?.logged_in === true;
    }
    function roundAccess() {
      if (standalone && connected()) return "在「作品与发布」审核和发送，或在「角色及设置」管理自动互动。";
      if (!connected()) return "请先连接当前应用的账号。";
      if (localDouyin) return state.account.attempt_id ? "请先完成登录或验证。" :
        state.account.notices_enabled ? "" : "请在「互动通知授权」中允许同步。抖音可能将通知标为已读。";
      if (douyin && !state.account.notice_agent_enabled) return "授权后可读取本人公开作品、视频页文字、评论和互动通知。抖音可能将通知标为已读。";
      return "";
    }
    function roundsPaused() {
      return !douyin && timestamp(state.platformRetryAt) > Date.now();
    }
    function connection() {
      const text = connected() ? "● 已连接" : state.account?.paused ? "已暂停" : state.account ? "未连接" : "连接状态未读取";
      return pill(text, connected() ? "green" : "neutral");
    }
    function currentWork() {
      if (standalone && state.page === "works" && state.workTab === "dynamic") {
        const view = standalone.dynamics;
        return view.items.find(item => item.id === view.selected);
      }
      return state.works.find((item) => item.id === state.workID);
    }
    function collectionLink(work) {
      const node = element("a", "cw-button quiet", "↗ 查看作品");
      node.href = work.url;
      node.target = "_blank";
      node.rel = "noopener noreferrer";
      return node;
    }
    async function openReceipt(item, revision) {
      const active = () => state.accountPage && state.account?.revision === revision &&
        (standalone ? state.account.logged_in : localDouyin && state.account.comments_enabled && state.account.works_enabled);
      if (!active()) throw Error("请重新核对账号和授权。");
      const result = standalone ? await standalone.locateReceipt(item) :
        await localDouyin.interact({action:"locate",revision,work_id:item.work,comment_id:item.id});
      return revealLocalComment(item, result, active);
    }

    async function revealLocalComment(item, result, active) {
      if (!active()) return;
      if (!interactionWorks().some(w => w.id === item.work && !w.file)) {
        if (standalone) await standalone.cachedCatalog(item.work);
        else await loadCatalog();
      }
      if (!active()) return;
      const work = interactionWorks().find(w => w.id === item.work && !w.file);
      if (!work || standalone && work.account !== state.account.mid) throw Error("请先在作品与发布中刷新本人作品。");
      // Use only cached pages for both pending receipts and saved drafts.
      async function reveal(root, id) {
        const key = commentListKey(work, root);
        let last = 0;
        while (active() && interactionWorks().includes(work)) {
          await loadWorkComments(work, {root, refresh: !last, paint:false});
          const entry = state.workComments.get(key);
          if (!entry || state.errors.get("comments-" + key) || entry.notSynced || entry.needNextSync || entry.closed) break;
          if (entry.rows.some(row => row.id === id)) {
            if (root) entry.collapsed = false;
            return;
          }
          if (!entry.more || entry.page <= last) break;
          last = entry.page;
        }
        throw Error("本机评论列表已变化，请刷新评论和对应楼层后再核对。");
      }
      await reveal("",result.root);
      if (item.id !== result.root) await reveal(result.root,item.id);
      if (!active() || !interactionWorks().includes(work)) return;
      state.query = "";
      openWork(work.id);
      if (state.accountPage || currentWork() !== work) return;
      const node = panel.querySelector('.cw-public-comments [data-receipt-id="' + CSS.escape(item.id) + '"]');
      node?.focus({preventScroll:true});
      node?.scrollIntoView({block:"center"});
    }
    function interactionWorks() {
      return standalone ? [...state.works, ...standalone.dynamics.items] : state.works;
    }
    function openWork(id) {
      if (standalone && standalone.dynamics.items.some(item => item.id === id)) {
        if (currentWork()?.id !== id && !standalone.leaveDraft()) return;
        standalone.dynamics.selected = id;
        state.workTab = "dynamic";
        showPage("works");
        return;
      }
      if (dyAssistant && state.workID !== id && !dyAssistant.leaveDraft()) return;
      if (state.workID !== id) currentWork()?.gallery?.pause();
      state.workID = id;
      state.workTab = "public";
      showPage("works");
    }
    let refreshState = "";
    let refreshTimer;
    function render() {
      const name = state.account?.name || title;
      const image = state.account?.avatar || "";
      if (brand.dataset.name !== name || brand.dataset.avatar !== image) {
        brand.dataset.name = name; brand.dataset.avatar = image;
        brand.title = name;
        brand.replaceChildren(avatar(name, image), element("span", "cw-brand-name", name));
      }
      if ((standalone || localDouyin) && state.publicPlayer && state.publicPlayer.source !== currentWork()?.video) {
        state.publicPlayer.dispose();
        state.publicPlayer = null;
      }
      if (state.accountPage || state.page !== "works" || state.workTab !== "public") {
        if (state.catalogBatch) state.catalogBatch.stop = true;
        state.publicPlayer?.pause();
        currentWork()?.gallery?.pause();
      }
      for (const [page, node] of navButtons) {
        if (page === state.page) node.setAttribute("aria-current", "page");
        else node.removeAttribute("aria-current");
      }
      const chatLog = panel.querySelector(".cw-chat-log");
      const chatScroll = chatLog?.scrollTop || 0;
      const atBottom = !chatLog || chatLog.scrollHeight - chatLog.clientHeight - chatScroll < 65;
      const focused = root.contains(document.activeElement) ? document.activeElement : null;
      const focusKey = focused?.dataset.focusKey;
      const workScroll = panel.querySelector(".cw-work-list")?.scrollTop || 0;
      const commentViewport = captureCommentViewport(panel);
      const activityScroll = panel.querySelector(".cw-activity-list")?.scrollTop || 0;
      const selection = focused && typeof focused.selectionStart === "number" ? [focused.selectionStart, focused.selectionEnd] : null;
      const titleBlock = element("div", "", element("h1", "", "创作者工作台"));
      if (state.page === "overview") titleBlock.append(element("p", "muted", (localDouyin || standalone) ? "与大肥鱼讨论创作、查询本机作品和分析评论。" : "与大肥鱼协作管理评论、推进回合、准备与发布作品。"));
      header.classList.toggle("intro", state.page === "overview");
      const refreshingRounds = !state.accountPage && state.page === "rounds" &&
        (state.busy.has("round-action") || state.busy.has("round-refresh"));
      const refreshing = refreshState === "running" || refreshingRounds;
      const refresh = button(refreshing ? "刷新中…" : "刷新", "quiet", () => void refreshPage());
      refresh.dataset.focusKey = "header-refresh";
      refresh.disabled = refreshing;
      refresh.setAttribute("aria-busy", String(refreshing));
      const refreshStatus = element("span", "cw-refresh-status " + refreshState,
        refreshState === "done" ? "已刷新" : refreshState === "failed" ? "刷新失败" : refreshing ? "正在刷新" : "");
      refreshStatus.setAttribute("role", "status");
      header.replaceChildren(titleBlock, element("div", "cw-tools",
        element("small", "cw-platform", title),
        element("div", "cw-header-refresh", refresh, refreshStatus),
        button("关闭工作台", "quiet", close)));
      if (!generation || (standalone && generationLogin !== state.account?.revision)) {
        generation?.setVisible(false);
        generationLogin = state.account?.revision;
        generation = generationFor(generationLogin);
      }
      const content = state.accountPage ? accountPage.node : ({ overview, rounds, works, settings })[state.page]();
      if (panel.firstElementChild !== content) panel.replaceChildren(content);
      generation.setVisible(!localDouyin && (!standalone || state.account?.logged_in) && !state.accountPage && state.page === "works" && state.workTab === "drafts");
      if (cleanup?.dialog.open) cleanup.syncCatalog();
      cleanup?.syncSettings(state.page === "settings" && !state.accountPage);
      const workList = panel.querySelector(".cw-work-list");
      if (workList) workList.scrollTop = workScroll;
      restoreCommentViewport(commentViewport, panel);
      const activityList = panel.querySelector(".cw-activity-list");
      if (activityList) activityList.scrollTop = activityScroll;
      const nextLog = panel.querySelector(".cw-chat-log");
      if (nextLog) {
        const changed = chatLog?.dataset.archive !== nextLog.dataset.archive;
        if (nextLog.dataset.archive === "index") nextLog.scrollTop = changed ? 0 : chatScroll;
        else nextLog.scrollTop = changed || atBottom ? nextLog.scrollHeight : chatScroll;
      }
      if (focusKey) {
        const target = [...root.querySelectorAll("[data-focus-key]")].find((node) => node.dataset.focusKey === focusKey);
        target?.focus({ preventScroll: true });
        if (selection) target?.setSelectionRange?.(...selection);
      }
    }
    function showPage(page) {
      if ((standalone || dyAssistant)?.leaving(state.page, page) === false) return;
      if (state.accountPage) {
        state.accountPage = false;
        accountPage.leave();
      }
      state.page = page;
      // Do not render the previous page's enabled switch while reloading its grant.
      if (localDouyin && (page === "works" || page === "settings")) state.automation = null;
      panel.scrollTop = 0;
      render();
      if (localDouyin) {
        if (page === "rounds") void loadRounds();
        if (page === "settings") {
          void dyAssistant.loadSettings();
          void localDouyin.loadInteraction();
        }
        if (page === "overview") void enterDouyinOverview();
        if (page === "works" && state.workTab === "drafts") {
          if (localDouyin.getLogin()) void Promise.all([loadPublications(), queryMaterials()]);
          return;
        }
        if (page === "works") {
          void localDouyin.loadInteraction();
          if (state.workLoaded) void loadSelectedWork();
          else if (connected() && !state.account.attempt_id) void loadCatalog();
        }
        return;
      }
      if (standalone) { void standalone.enter(page); return; }
      if (page === "overview") {
        void loadChat();
        void usageBoard.refresh();
      }
      if (page === "rounds") void loadRounds();
      if (page === "settings") {
        if (!state.profile) void loadSettings();
        void loadAutomationSettings();
        if (!douyin) void loadDanmaku();
        if (connected() && (!douyin || state.account?.works_enabled) && !state.interestReport) void readInterests();
      }
      if (page === "works" && state.workTab === "public") {
        void loadSelectedWork();
        if (!state.automation) void loadAutomationSettings();
      }
    }
    function openAccount(section) {
      if (localDouyin && localDraftDirty() && !window.confirm("账号或授权变化时会清空未保存的作品修改，继续吗？")) return;
      if (localDouyin && [...state.reviews.values()].some(rows => rows.some(row => row.editor !== row.draft)) &&
          !window.confirm("进入账号与授权后切换账号或权限会丢失未保存的审核修改，继续吗？")) return;
      if (dyAssistant && (!dyAssistant.leaveDraft() || dyAssistant.leaving(state.page, "account") === false)) return;
      if (standalone && !standalone.canOpenAccount()) return;
      state.page = "settings";
      state.accountPage = true;
      panel.scrollTop = 0;
      render();
      accountPage.enter(section);
    }
    async function refreshPage() {
      if (refreshState === "running") return;
      clearTimeout(refreshTimer);
      refreshState = "running";
      render();
      try {
        refreshState = await refreshPageContent() ? "done" : "failed";
      } catch {
        refreshState = "failed";
      }
      render();
      if (refreshState === "done") refreshTimer = setTimeout(() => {
        refreshState = "";
        render();
      }, 3000);
    }

    async function refreshPageContent() {
      if (standalone && state.accountPage) return accountPage.enter();
      if (standalone) return standalone.enter(state.page, true);
      if (state.accountPage) return accountPage.enter();
      if (localDouyin) {
        await loadAccount();
        if (state.page === "settings") await Promise.all([dyAssistant.loadSettings(),localDouyin.loadInteraction()]);
        if (state.page === "works" && state.workTab === "drafts") {
          if (localDouyin.getLogin()) await Promise.all([loadPublications(), queryMaterials()]);
          return !["account", "publication-list", "materials"].some(key => state.errors.get(key));
        }
        if (state.page === "works") await localDouyin.loadInteraction();
        if (state.page === "overview") await enterDouyinOverview();
        if (connected() && !state.account.attempt_id) await loadCatalog();
        if (state.page === "rounds") await loadRounds();
        return !state.errors.get("account") && !state.errors.get("works") && (state.page !== "rounds" || !state.errors.get("rounds"));
      }
      const page = state.page;
      let calls = [];
      if (page === "overview") {
        await loadCatalog(true);
        await Promise.all([loadAccount(), loadChat(), loadPublications(), usageBoard.refresh(), usageBoard.refreshBalance()]);
        calls = ["account", "works", "chat-history", "publication-list"];
      }
      if (page === "rounds") {
        await run("round-refresh", async () => {
          if (state.busy.has("round-action")) {
            await loadRounds();
            return;
          }
          if (roundAccess()) await loadAccount();
          if (!roundAccess() && !roundsPaused()) await submitCommentRound("scan", false, false);
          else await loadRounds();
        });
        calls = ["round-refresh", "round-action", "rounds"];
      }
      if (page === "works") {
        if (state.workTab === "drafts") {
          await loadPublications();
          calls = ["publication-list"];
        } else {
          await loadCatalog(true);
          const work = currentWork();
          calls = ["works"];
          if (work) {
            await loadWorkComments(work, { refresh: true, sync: true });
            calls.push("comments-" + commentListKey(work));
            if (!douyin && connected()) {
              await loadWorkReview(work);
              calls.push("review-read-" + reviewKey(work));
            }
          }
        }
      }
      if (page === "settings") {
        await Promise.all([loadAccount(true), loadSettings()]);
        await loadAutomationSettings();
        if (!douyin) await loadDanmaku();
        calls = ["account", "settings", "automation", "danmaku"];
      }
      return !calls.some((name) => state.errors.get(name));
    }
    async function loadAccount(sync = false) {
      const previous = state.account?.mid;
      await run("account", async () => {
        if (localDouyin) { applyDesktopAccount(await request(loginURL)); return; }
        if (douyin) state.account = await request(loginURL);
        else {
          const current = await bili("status", { cache_mode: sync ? "sync" : "local" });
          if (previous !== state.account?.mid) return;
          applyStationBiliAccount({ ...current, savedOnly: !sync || !!current.sync_warning });
        }
        if (state.account?.sync_warning) error("account", state.account.sync_warning);
      });
      if (!douyin && previous !== state.account?.mid) {
        if (state.page === "settings" && !state.accountPage) void loadDanmaku();
      }
    }
    function applyWorkUnderstanding(work, record) {
      const result = record.work || record;
      work.understanding = result.understanding || "";
      if (result.recognition || record.summary) {
        work.summary = result.recognition || record.summary;
        if (!douyin) work.cached = true;
      }
      work.audio = result.audio || "";
    }

    async function loadWorkUnderstanding(work) {
      if (work.recognitionChecked || state.busy.has("recognition-" + work.id)) return;
      const url = appURL + "/workbench/recognition/" + encodeURIComponent(work.id);
      const noteVersion = work.ownerNoteVersion;
      await run("recognition-" + work.id, async () => {
        const record = await request(url);
        if (noteVersion !== work.ownerNoteVersion) return;
        applyWorkUnderstanding(work, record);
        work.recognitionChecked = true;
      });
    }
    function workNoteURL(work) {
      return appURL + "/workbench/work-note/" + encodeURIComponent(work.id);
    }

    async function loadWorkNote(work) {
      await run("work-note-" + work.id, async () => {
        const record = standalone ? await standalone.note(work) : await request(workNoteURL(work));
        work.ownerNote = record.note || "";
        work.ownerNoteDraft = work.ownerNote;
      });
    }

    function renderWorkNote(work) {
      const key = "work-note-" + work.id;
      const busy = state.busy.has(key);
      const section = element("section", "cw-recognition cw-work-note");
      const noteID = "cw-" + key;
      const label = element("label", "", "号主备注");
      label.htmlFor = noteID;
      const hint = element("p", "muted", standalone
        ? "备注保存在本机。生成作品解读或评论回复时，会将已保存的备注一同交给所选模型。"
        : "可补充创作意图、人物关系或梗。AI 优先参考这份备注。");
      hint.id = noteID + "-hint";
      const note = element("textarea");
      note.id = noteID;
      note.dataset.focusKey = key;
      note.setAttribute("aria-describedby", hint.id);
      note.rows = 3;
      note.value = work.ownerNoteDraft ?? "";
      note.disabled = busy || work.ownerNote === undefined;
      const save = button(busy ? "处理中…" : "保存备注", "secondary", () => void run(key, async () => {
        const record = standalone ? await standalone.note(work, work.ownerNoteDraft)
          : await sendJSON(workNoteURL(work), { note: work.ownerNoteDraft });
        if (work.ownerNote !== record.note) {
          work.ownerNoteVersion = (work.ownerNoteVersion || 0) + 1;
          work.understanding = "";
        }
        work.ownerNote = record.note || "";
        work.ownerNoteDraft = work.ownerNote;
        work.ownerNoteSaved = true;
      }));
      save.disabled = note.disabled || note.value === work.ownerNote;
      const saved = element("span", "muted", work.ownerNoteSaved ? "已保存" : "");
      saved.setAttribute("role", "status");
      note.addEventListener("input", () => {
        work.ownerNoteDraft = note.value;
        work.ownerNoteSaved = false;
        saved.textContent = "";
        save.disabled = note.value === work.ownerNote;
      });
      const actions = element("div", "cw-tools", saved, save);
      if (!busy && work.ownerNote === undefined) {
        actions.append(button("重新读取", "quiet", () => void loadWorkNote(work)));
      }
      section.append(label, hint, note, actions, message(key));
      return section;
    }

    function workUsageText(work) {
      if (state.errors.get("usage-" + work.id)) return "总消耗暂不可读";
      if (!work.usage) return "总消耗 · 读取中";
      if (!work.usage.reported_requests) return "总消耗 · 暂无 Token 记录";
      const tokens = work.usage.input_tokens + work.usage.output_tokens;
      const cost = usageCost(work.usage);
      const partial = work.usage.requests > work.usage.priced_cny_requests + work.usage.priced_usd_requests;
      return "总消耗 " + usageNumbers.format(tokens) + " Token · " +
        (cost ? "估算 " + cost + (partial ? "（部分未计价）" : "") : "未计价");
    }

    async function loadWorkUsage(work) {
      if (!work?.video && !localDouyin) return;
      const name = "usage-" + work.id;
      await run(name, async () => {
        const query = new URLSearchParams({ date: "all", work_id: work.id });
        const data = await usageRequest(appURL + "/workbench/usage?" + query);
        const updated = state.works.find((item) => item.id === work.id);
        if (updated && (!(standalone || localDouyin) || updated === work)) updated.usage = data.total;
      }, false);
      if (state.page === "works" && state.workTab === "public" && currentWork()?.id === work.id) {
        const target = panel.querySelector(".cw-work-usage");
        if (target) target.textContent = workUsageText(currentWork());
      }
    }

    function workRecord(item) {
      const id = String(item.id ?? "");
      if (douyin && (item.visibility !== "公开" || item.review_status !== "not_reviewing" || !/^[1-9]\d{0,19}$/.test(id))) return null;
      if (!douyin && !/^BV[A-Za-z0-9]{10}$/.test(id)) return null;
      const path = localDouyin ? item.media_path : "";
      const media = douyin ? appURL + "/media/" : appURL + "/workbench/media/";
      return {
        id, title: item.title || "未命名作品", desc: optionalText(item.description ?? item.text), published: item.published_at ?? item.published,
        cover: localDouyin ? (item.has_cover ? path + "/cover" : "") : douyin ? item.cover_url && item.cover_url + "?view=public" : media + id + "/cover",
        galleryURL: douyin && item.media_type === "images" ? (localDouyin ? path + "/gallery" : appURL + "/works/gallery/" + id) : "",
        url: douyin ? "https://www.douyin.com/" + (item.media_type === "images" ? "note/" : "video/") + id : "https://www.bilibili.com/video/" + id + "/",
        video: douyin ? item.media_type === "video" ? (localDouyin ? path + "/video" : media + id) : "" : media + id + "/video",
        summary: item.visual_summary || item.image_summary || "", cached: item.visual_complete || item.image_complete
      };
    }
    function showCatalog(items, sync) {
      if (localDouyin && sync) releaseDouyinMedia();
      const previous = new Map(localDouyin && sync ? [] : state.works.map((work) => [work.id, work]));
      state.works = items.map(workRecord).filter(Boolean).map((work) =>
        Object.assign(previous.get(work.id) || {}, work)).sort((a, b) => (timestamp(b.published) || 0) - (timestamp(a.published) || 0));
      state.workLoaded = true;
      if (!currentWork()) state.workID = state.works[0]?.id ?? "";
    }
    async function loadDesktopCatalog(sync, next, remaining) {
      if (!connected() || state.account.attempt_id) return;
      const revision = state.account.revision;
      const batch = remaining ? {stop: false} : null;
      if (batch) { state.catalogBatch = batch; render(); }
      try {
        do {
          const before = state.catalogPages || 0;
          const result = await localDouyin.catalog(revision, next ? "next" : sync ? "sync" : "catalog");
          if (revision !== state.account?.revision || !connected() || state.account.attempt_id ||
              (batch && state.catalogBatch !== batch)) return;
          if (next && !(result.pages > before)) throw Error("作品页没有推进，请重新同步首页。");
          state.catalogPages = result.pages;
          state.moreWorks = result.more;
          state.workComplete = result.complete;
          if (sync && !next) state.workComments.clear();
          showCatalog(result.works || [], sync);
          if (!batch || batch.stop || !result.more || dyAssistant?.hasDraftChanges()) return;
          render();
        } while (!batch.stop);
      } finally {
        if (batch && state.catalogBatch === batch) state.catalogBatch = null;
      }
    }
    async function loadCatalog(sync = false, next = false, remaining = false) {
      if (state.busy.has("works") || (dyAssistant && sync && !dyAssistant.leaveDraft())) return;
      const mid = state.account?.mid;
      await run("works", async () => {
        let items;
        if (localDouyin) {
          return loadDesktopCatalog(sync, next, remaining);
        } else if (douyin) {
          if (sync) {
            const seen = new Set();
            let refresh = true;
            for (;;) {
              const result = await sendJSON("/api/local/apps/observation", { app_id: app, connection_id: "web-page-text", content_id: "account-works", field: "account_works", limit: 20, refresh });
              for (const item of result.chunks || []) {
                if (item.source_id && item.follow_up_content_id) {
                  state.workMedia.set(String(item.source_id), { id: item.follow_up_content_id, fields: item.follow_up_fields || [] });
                }
              }
              if (result.complete) break;
              const cursor = result.next_cursor || JSON.stringify((result.chunks || []).map((item) => item.source_id));
              if (!cursor || seen.has(cursor) || !result.chunks?.length) throw new Error("作品同步停在当前页，请检查账号与授权。");
              seen.add(cursor);
              refresh = false;
            }
          }
          const catalog = await request(appURL + "/works?view=public");
          items = catalog.works ?? [];
          state.workComplete = catalog.coverage?.state === "complete";
        } else {
          if (!connected()) return;
          const result = await bili("works", { kind: "video", account_mid: mid, cache_mode: sync ? "sync" : "local" });
          if (mid !== state.account?.mid) return;
          items = result.items ?? [];
          state.workComplete = !result.not_synced;
          state.workSyncedAt = result.synced_at;
          if (result.sync_warning) error("works", result.sync_warning);
        }
        showCatalog(items, sync);
      });
      if (!douyin && mid !== state.account?.mid) {
        error("works");
        if (connected()) return loadCatalog();
        return;
      }
      if (state.page === "works" && state.workTab === "public") void loadSelectedWork();
    }
    async function loadPublications() {
      if (standalone && !state.account?.logged_in || localDouyin && !localDouyin.getLogin()) return;
      await run("publication-list", async () => {
        if (desktopPublisher) {
          const revision = state.account.revision;
          const jobs = [];
          for (const scope of [app, "local"]) {
            let after = 0;
            for (;;) {
              if (revision !== state.account.revision) return;
              const { tasks } = await request(publicationsURL + "?app_id=" + scope + "&limit=100&after=" + after);
              jobs.push(...tasks.items);
              if (!tasks.has_more) break;
              if (!(tasks.next > after)) throw new Error("投稿任务续读位置未前进。");
              after = tasks.next;
            }
          }
          if (revision !== state.account.revision) return;
          state.publications = jobs.sort((a, b) => timestamp(b.updated_at) - timestamp(a.updated_at));
          state.publicationTotalKnown = true;
          return;
        }
        const [result, local] = await Promise.all([
          request(publicationsURL + "?app_id=" + app + "&limit=100"),
          request(publicationsURL + "?app_id=local&creator_app=" + app + "&limit=100")
        ]);
        state.publications = [...(result.tasks?.items || []), ...(local.tasks?.items || [])]
          .sort((a, b) => timestamp(b.updated_at) - timestamp(a.updated_at));
        state.publicationTotalKnown = !result.tasks?.has_more && !local.tasks?.has_more;
      });
    }
    let chatTimer;
    async function loadChat(older = false) {
      if (standalone || dyChat) return (standalone || dyChat).loadChat(older);
      if (!older) clearTimeout(chatTimer);
      await run("chat-history", async () => {
        const params = new URLSearchParams({ app_id: app, limit: "50" });
        if (older && state.chatCursor) params.set("cursor", state.chatCursor);
        const result = await request("/api/local/chat?" + params);
        state.chat = older ? [...(result.items || []), ...state.chat] : result.items || [];
        state.chatCursor = result.next_cursor ?? "";
        if (!older && state.page === "overview" && (result.background_pending || result.busy)) {
          chatTimer = setTimeout(() => { if (state.page === "overview" && !document.hidden) void loadChat(); }, 5000);
        }
      });
    }
    async function sendChat(text) {
      if (standalone || dyChat) return (standalone || dyChat).sendChat(text);
      const normalized = text.trim();
      if (!normalized || state.busy.has("chat-send")) return;
      const pending = state.chatRequest?.text === normalized ? state.chatRequest : { text: normalized, request_id: crypto.randomUUID() };
      state.chatRequest = pending;
      await run("chat-send", async () => {
        const result = await sendJSON("/api/local/chat", { ...pending, app_id: app, workbench: true });
        if (result.status === "no_reply") error("chat-send", "本轮已处理。");
        state.chatRequest = null;
        if (state.chatDraft.trim() === normalized) state.chatDraft = "";
      });
      await Promise.all([loadChat(), loadPublications(), usageBoard.refresh()]);
    }
    function overview() {
      const strip = element("div", "cw-panel cw-strip",
        element("div", "", element("strong", "", standalone || localDouyin ? "角色 · 大肥鱼" : "应用内角色：大肥鱼"), element("small", "", standalone || localDouyin ? "创作协作 · 评论互动" : "创作协作 · 评论互动 · 发布协助")),
        element("div", "", element("strong", "", (standalone || dyAssistant)?.source() || "工作站与应用设定"), element("small", "", localDouyin ? "抖音 · 作品与评论" : title + " · 应用内角色优先")),
        usageBoard.node);
      const stats = element("div", "cw-activity-stats");
      const openRounds = state.groups.filter((group) => group.state === "pending").length;
      const draftCount = state.publications.filter((job) => job.available_actions?.includes("review")).length;
      for (const [label, count] of [
        [standalone ? "本机作品" : "公开作品", state.workLoaded ? state.works.length + (state.workComplete ? "" : "+") : "—"],
        ["待处理回合", state.roundsLoaded ? openRounds : "—"],
        ["待审核作品", state.publicationTotalKnown ? draftCount : "—"]
      ]) stats.append(element("div", "cw-stat", element("span", "", label), element("b", "", String(count))));
      const avatar = element("img", "cw-avatar");
      avatar.src = "/assets/whale-girl-cutout.webp";
      avatar.alt = "";
      const log = element("div", "cw-chat-log");
      log.tabIndex = 0;
      log.setAttribute("aria-label", "应用内聊天记录");
      if (state.chatCursor) log.append(button("查看更早的聊天", "quiet", () => void loadChat(true)));
      for (const item of state.chat) {
        const sender = item.role === "user" ? "你" : "大肥鱼";
        const bubble = element("article", "cw-message " + item.role, element("small", "", sender),
          element("p", "cw-message-body", item.text), element("time", "", prettyTime(item.time)));
        if ((standalone || localDouyin) && item.reads?.length) bubble.append(element("small", "muted", (item.reads.some(name => !["本人视频","本人作品","主评论","楼中楼"].includes(name)) ? "本轮工具 · " : "已查询本机快照 · ") + item.reads.join("、")));
        const artifacts = new Set(!standalone && !localDouyin && item.role === "assistant" ? item.text.match(/\bwork-[a-f0-9]{64}\b/g) || [] : []);
        for (const id of artifacts) {
          const reveal = button("打开成品目录", "quiet", async () => {
            try { await sendJSON("/api/local/works/artifact-" + id + "/reveal", {}); }
            catch (reason) { error("chat-history", reason); render(); }
          });
          bubble.append(reveal);
        }
        if (item.role === "assistant") {
          for (const task of state.publications) {
            if (task.available_actions?.includes("review") && item.text.includes(task.job_id)) {
              bubble.append(button("审核作品", "", () => void reviewer.open(app, task.job_id)));
            }
          }
        }
        log.append(bubble);
      }
      if (!state.chat.length) log.append(blank(state.busy.has("chat-history") ? "正在读取聊天…" : "聊聊新作品、评论或发布计划。"));
      const composer = element("form", "cw-composer");
      const input = element("textarea");
      input.rows = 1;
      input.placeholder = "输入消息";
      input.dataset.focusKey = "chat";
      input.setAttribute("aria-label", "输入消息");
      input.value = state.chatDraft;
      input.maxLength = 16000;
      input.addEventListener("input", () => { state.chatDraft = input.value; action.disabled = !input.value.trim() || state.busy.has("chat-send"); });
      input.addEventListener("keydown", (event) => {
        if (event.key === "Enter" && !event.shiftKey && !event.isComposing && !action.disabled) {
          event.preventDefault();
          composer.requestSubmit();
        }
      });
      const action = button(state.busy.has("chat-send") ? "处理中…" : "发送", "primary", null, "send");
      action.type = "submit";
      action.disabled = state.busy.has("chat-send") || !input.value.trim();
      composer.addEventListener("submit", (event) => { event.preventDefault(); void sendChat(input.value); });
      composer.append(input, action);
      const conversation = element("section", "cw-panel cw-chat",
        element("div", "cw-chat-head", avatar, element("div", "", element("h2", "", "大肥鱼"), element("p", "muted", "创作协作 · 评论互动 · 发布协助")), connection(),
          button("发布审核" + (draftCount ? " " + draftCount : ""), "quiet", () => void reviewer.list(app))),
        log, message("chat-history"), message("chat-send"), composer);
      if (standalone) standalone.overview(conversation, log, input, action);
      if (localDouyin) {
        conversation.querySelector(".cw-chat-head button").replaceWith(button("账号与授权", "quiet", () => openAccount()));
        dyChat.overview(conversation, log, input, action);
      }
      const activityList = element("div", "cw-activity-list");
      activityList.tabIndex = 0;
      activityList.setAttribute("aria-label", "近期公开作品");
      const activity = element("section", "cw-panel cw-activity",
        element("div", "cw-titleline", element("h3", "", "最近动态"), button("查看全部 ›", "quiet", () => showPage("works"))),
        stats, activityList);
      for (const work of state.works.slice(0, 5)) {
        const row = element("button", "cw-event", cover(work), element("div", "", element("strong", "", work.title),
          element("p", "muted", standalone ? (work.account ? "公开作品" : work.demo ? "示例作品" : "离线评论") : "公开作品"), element("time", "", prettyTime(work.published))));
        row.type = "button";
        row.addEventListener("click", () => openWork(work.id));
        activityList.append(row);
      }
      if (!state.works.length) activityList.append(blank(standalone ? "打开的作品将显示在这里。" : connected() ? "暂无已同步的公开作品。" : "连接账号后显示公开作品。"));
      return element("div", "cw-page", strip, message("account"), element("div", "cw-overview", conversation, activity));
    }


    async function loadNotices(sync = false, cursor = "") {
      if (roundAccess()) return;
      const revision = state.account.revision;
      await run("rounds", async () => {
        const result = await localDouyin.notices(revision, sync, cursor, state.noticePages);
        if (revision === state.account?.revision && !state.account.attempt_id) state.notices = result;
      });
      if (revision !== state.account?.revision && state.page === "rounds") await loadNotices();
    }
    function noticeControls(blocked) {
      const pages = select([1,2,3,4,5].map(n => [String(n), n + " 页"]), String(state.noticePages),
        value => { state.noticePages = Number(value); });
      const sync = button(state.busy.has("rounds") ? "读取中…" : "同步通知", "primary", () => void loadNotices(true));
      const next = button("继续读取", "quiet", () => void loadNotices(true, state.notices.cursor));
      pages.disabled = sync.disabled = next.disabled = blocked || state.busy.has("rounds");
      return [element("label", "", "每批", pages), sync, state.notices?.cursor ? next : null];
    }
    function noticeFeedback() {
      const data = state.notices;
      const note = "同步可能标为已读。若已开启自动点赞或回复，同步也会触发处理。刷新仅查看本机记录。";
      if (!data?.pages) return note;
      const more = data.progress === "cursor_stalled" ? "翻页位置重复，请从首批同步。" :
        data.progress ? "后续页面暂不可用，可继续读取。" : data.cursor ? "还有更早的通知。" : "";
      return prettyTime(data.updated) + " 同步至第 " + data.pages + " 页，本机共 " + (data.items?.length || 0) +
        " 条。" + more + note;
    }
    let roundTimer, roundLoad, roundPage;
    function roundScope() {
      return JSON.stringify([state.day, state.account?.mid, state.account?.revision]);
    }
    function loadRounds({ fresh = false, cursors } = {}) {
      if (localDouyin) {
        clearTimeout(roundTimer);
        const login = state.account?.revision;
        return Promise.all([loadNotices(), !state.account?.attempt_id && state.account?.comments_enabled && run("delivery-list", async () => {
          const rows = await localDouyin.deliveryRounds();
          if (state.account?.revision !== login || state.account?.attempt_id) return;
          state.deliveries = rows;
          if (rows.some(d => d.state === "running")) roundTimer = setTimeout(() => {
            if (state.page === "rounds" && !document.hidden) void loadRounds();
          }, 1000);
        })]);
      }
      if (standalone) return standalone.enter("rounds");
      if (roundLoad) return fresh ? roundLoad.then(() => loadRounds()) : roundLoad;
      roundLoad = readRounds(cursors).finally(() => { roundLoad = undefined; });
      return roundLoad;
    }
    async function readRounds(cursors) {
      clearTimeout(roundTimer);
      const scope = roundScope();
      if (roundPage?.scope !== scope || roundAccess()) {
        roundPage = null;
        state.groups = [];
        state.roundsLoaded = false;
      }
      if (roundAccess()) {
        error("rounds");
        if (state.page === "rounds") render();
        return;
      }
      const day = state.day;
      await run("rounds", async () => {
        const trail = cursors || roundPage?.trail || [""];
        const query = new URLSearchParams({date:day});
        if (trail.at(-1)) query.set("after", trail.at(-1));
        let result;
        try {
          result = await request(appURL + "/creator-rounds?" + query);
        } catch (e) {
          if (!trail.at(-1) || e.status !== 400 || scope !== roundScope()) throw e;
          // An emptied round can be removed when the owner queues a manual batch.
          roundPage = null;
          state.groups = [];
          state.expanded = "";
          throw Error("回合列表已变化，请刷新后从当天第一页继续查看。");
        }
        if (scope !== roundScope() || roundAccess()) return;
        if (cursors) state.expanded = "";
        roundPage = {scope, trail, next:result.next, scan:result.comment_scan, scanWarning:result.scan_warning, ownerWarning:result.owner_warning};
        state.platformRetryAt = result.platform_retry_at;
        state.platformStatus = result.platform_status;
        if (result.settings && (!state.automation || result.settings.revision >= state.automation.revision)) {
          state.automation = result.settings;
        }
        state.groups = (result.rounds || []).map((group) => ({
          id: group.id, workID: group.work_id, start: group.start, end: group.due,
          manual: group.manual, state: group.state, attempts:group.attempts, next:group.next,
          reason: !douyin && /^B站接口 HTTP (412|429)$/.test(group.reason || "") ? "" : group.reason,
          comments: (group.comments || []).map((row) => ({
            id: row.id, workID: row.work_id, author: row.author, text: row.text, time: row.time || row.seen,
            like: row.like, reply: row.reply, draft: row.draft, danmaku: !!row.danmaku
          }))
        }));
        state.roundsLoaded = true;
      });
      if (scope !== roundScope()) {
        roundTimer = setTimeout(() => { if (state.page === "rounds") void loadRounds(); }, 0);
      } else if (state.page === "rounds" && !document.hidden) {
        const active = state.groups.some((group) => group.state === "running") || state.automation?.likes || state.automation?.replies || state.automation?.danmaku_likes;
        const delay = roundsPaused() ? Math.max(1000, timestamp(state.platformRetryAt) - Date.now()) : active ? 12000 : 25000;
        roundTimer = setTimeout(() => { if (state.page === "rounds" && !document.hidden) void loadRounds(); }, Math.min(delay, 2147483647));
      }
    }
    async function authorizeDouyinRoundAccess() {
      await run("round-notices", async () => {
        state.account = await sendJSON(appURL + "/web-notice", {
          action: "enable_comment_workbench", revision: state.account.revision, allow_mark_read: true
        });
      });
      if (!roundAccess()) await loadRounds();
    }
    function reflectReactions(rounds) {
      const byWork = new Map();
      for (const group of rounds) {
        if (!group.operation || group.danmaku) continue;
        if (!byWork.has(group.work)) byWork.set(group.work, new Map());
        const changes = byWork.get(group.work);
        for (const item of group.items) {
          if (!changes.has(item.id) && ["accepted", "matched"].includes(item.like)) {
            changes.set(item.id, { checked: group.checked, liked: group.operation === "like" });
          }
        }
      }
      for (const work of interactionWorks()) {
        const changes = byWork.get(work.id);
        if (!work.account || work.account !== state.account.mid || !changes) continue;
        let updated = false;
        for (const [key, entry] of state.workComments) {
          if (!key.startsWith(commentKey(work))) continue;
          for (const row of entry.rows) {
            const change = changes.get(row.id);
            if (!change || change.checked !== (entry.snapshotRevision || entry.syncedAt) || row.liked === change.liked) continue;
            row.liked = change.liked;
            row.likes = Math.max(0, row.likes + (change.liked ? 1 : -1));
            updated = true;
          }
        }
        if (updated) updateCommentColumn(work);
      }
    }

    function openDelivery(work, round) {
      if (standalone) { state.allDays = false; standalone.resetHistory(); }
      state.day = dateKey.format(new Date(round.started));
      state.expanded = round.id;
      state.workFilter = work.id;
      state.statusFilter = "";
      showPage("rounds");
    }

    async function submitCommentRound(action, likes, replies, workID = state.workFilter) {
      if (standalone && likes && action === "batch") {
        const work = state.works.find(w => w.id === workID && w.account === state.account.mid);
        if (!work) return;
        await run("round-action", async () => {
          const round = await standalone.react(work);
          if (round && state.works.includes(work)) openDelivery(work, round);
        });
        return;
      }
      if (roundAccess() || roundsPaused() || state.busy.has("round-action") || douyin && replies && !state.account?.replies_enabled) return;
      state.roundFeedback = "";
      await run("round-action", async () => {
        let value;
        try {
          value = await sendJSON(appURL + "/creator-rounds", { action, work_id: workID, likes, replies });
        } catch (failure) {
          if (!douyin && timestamp(failure.body?.platform_retry_at) > Date.now()) {
            state.platformRetryAt = failure.body.platform_retry_at;
            state.platformStatus = failure.body.platform_status;
            return;
          }
          throw failure;
        }
        const queued = Number(value.queued) || 0;
        const closed = Number(value.comments_closed) || 0;
        if (action === "scan") {
          const batches = Number(value.notice_batches) || 0;
          state.roundFeedback = batches ? "已同步 " + batches + " 批互动通知。" : "评论已同步。";
        } else {
          state.roundFeedback = queued ? "已排入 " + queued + " 条评论，按平台回执更新。" : "当前范围内没有可处理的评论。";
        }
        if (value.scan_progress) state.roundFeedback += "抖音未能继续读取后续通知，已同步的记录可以查看。";
        else if (value.has_more) state.roundFeedback += "还有更早的通知未读取。";
        if (closed) state.roundFeedback += "已跳过 " + closed + " 个关闭评论的作品。";
      });
      await loadRounds({ fresh: true });
    }
    const roundStatuses = standalone?.statuses || localDouyin?.statuses || statusText;
    function roundState(group) {
      if (!group.manual && group.state === "pending" && !group.reason && timestamp(group.end) > Date.now() &&
        !group.comments.some((row) => row.like === "queued" || row.reply === "queued")) return "collecting";
      return roundStatuses[group.state] ? group.state : "pending";
    }

    async function manageRound(group, hide) {
      const name = "round-manage-" + group.id;
      if (!hide) {
        if (cancelRoundDialog.open) return;
        cancelRoundDialog.returnValue = "";
        const decision = new Promise((resolve) => {
          cancelRoundDialog.addEventListener("close", () => resolve(cancelRoundDialog.returnValue), { once: true });
        });
        cancelRoundDialog.showModal();
        if (await decision !== "cancel-round") return;
      }
      await run(name, async () => {
        if (standalone) return standalone.cancelRound(group.id);
        await sendJSON(appURL + "/creator-rounds", {
          action: hide ? "round-hide" : "round-cancel",
          round_id: group.id, ...reviewAccount()
        });
        if (hide) {
          state.groups = state.groups.filter((row) => row.id !== group.id);
          if (state.expanded === group.id) state.expanded = "";
        } else {
          group.state = "cancelled";
          group.reason = "已取消未提交的互动";
          for (const row of group.comments) {
            if (row.like === "queued") row.like = "cancelled";
            if (row.reply === "queued") row.reply = "cancelled";
          }
        }
      });
      if (!state.errors.get(name)) await loadRounds({ fresh: true });
    }

    function rounds() {
      const content = element("div", "cw-page");
      if (standalone?.savedReplies(content)) return content;
      const paused = roundsPaused();
      const access = roundAccess();
      const blocked = !!access || paused || state.busy.has("round-action");
      const buttons = localDouyin ? noticeControls(blocked) : [
        ["一键点赞", "", true, false],
        ["一键回复", "", false, true]
      ].map(([label, style, likes, replies]) => {
        const node = button(label, style, () => {
          if (replies) {
            openWork(state.workFilter);
            void generateWorkReview(currentWork());
          } else void submitCommentRound("batch", likes, replies);
        });
        if (replies && !state.workFilter) node.title = "先选择要审核评论的作品";
        node.disabled = standalone && likes ? state.busy.has("round-action") ||
          !state.works.some(work => work.id === state.workFilter && work.account && work.account === state.account.mid) : blocked || replies && (!state.workFilter || douyin && !state.account?.replies_enabled);
        if (standalone && state.workFilter.startsWith("dynamic-")) {
          node.disabled = true;
          node.title = "动态请在评论区单条确认";
        }
        return node;
      });
      if (standalone) buttons.push(button("已保存草稿", "quiet", () => void standalone.showSaved()));
      content.append(element("div", "cw-round-tools", element("h3", "", standalone ? "执行回合" : "按作品聚合 · 30 分钟"), ...buttons));
      const day = element("input");
      day.type = "date"; day.value = state.day;
      if (standalone || localDouyin) day.disabled = !!state.allDays;
      day.addEventListener("change", () => {
        if (!day.value) return;
        state.day = day.value;
        standalone?.resetHistory();
        state.groups = [];
        state.expanded = "";
        if (localDouyin) render();
        else void loadRounds();
      });
      const byWork = select([["", "全部作品"], ...interactionWorks().map((work) => [work.id, work.dynamic ? "动态 · " + work.title : work.title])], state.workFilter, (value) => {
        state.workFilter = value;
        standalone?.resetHistory();
        render();
      });
      const byState = select([["", "全部状态"], ...Object.entries(roundStatuses)], state.statusFilter, (value) => { state.statusFilter = value; standalone?.resetHistory(); render(); });
      const scan = button(state.busy.has("round-action") ? "同步中…" : "同步评论", "quiet", () => void submitCommentRound("scan", false, false));
      scan.disabled = blocked;
      content.append(element("div", "cw-round-tools", element("label", "", "作品", byWork),
        element("label", "", "状态", byState), element("label", "", "日期", day),
        standalone || localDouyin ? button(state.allDays ? "按日查看" : "全部日期", "quiet", () => {
          state.allDays = !state.allDays;
          standalone?.resetHistory();
          render();
        }) : null, localDouyin ? null : scan,
        localDouyin ? button("互动通知授权", "quiet", () => openAccount("douyin-notices")) :
        douyin ? button("评论工作台授权", "quiet", () => openAccount("douyin-comment-workbench")) : null));
      if (!standalone && roundPage?.scope === roundScope() && roundPage.ownerWarning) {
        content.append(element("p", "cw-status", roundPage.ownerWarning));
      }
      if (!standalone && !douyin && roundPage?.scope === roundScope() && (state.automation?.likes || state.automation?.replies)) {
        const pos = roundPage.scan;
        if (roundPage.scanWarning) content.append(element("p", "cw-status", roundPage.scanWarning));
        if (pos) {
          const next = pos.page === 1 && pos.position === 1 ? "下轮从最新作品开始" :
            "下次先检查最新作品，再从第 " + pos.page + " 页第 " + pos.position + " 项继续";
          content.append(element("p", "cw-status", "自动扫描 · " + prettyTime(pos.updated) + " · " + next +
            (pos.incomplete ? "。部分作品未读完整，下一轮重新检查。" : "")));
        }
      }
      const rows = element("div", "cw-round-list", element("div", "cw-round-head",
        ...["作品", "回合时间", "状态", "互动统计"].map((value) => element("span", "", value))));
      const source = localDouyin ? localDouyin.noticeRounds(state.notices?.items, state.works)
        .concat(state.deliveries || []).sort((a,b) => timestamp(b.start) - timestamp(a.start))
        .filter(group => state.allDays || dateKey.format(timestamp(group.start)) === state.day) : state.groups;
      const groups = source.filter((group) => (!standalone || standalone.filterDay(group)) && (!state.workFilter || group.workID === state.workFilter ||
        group.manual && group.comments.some((row) => row.workID === state.workFilter)) && (!state.statusFilter || roundState(group) === state.statusFilter));
      for (const group of standalone ? standalone.visibleRounds(groups) : groups) {
        const work = interactionWorks().find((item) => item.id === group.workID);
        const expanded = state.expanded === group.id;
        const status = roundState(group);
        const name = work?.title || (group.danmaku || standalone && group.workID ? "作品 " + group.workID : group.manual ? "手动处理未回复评论" : group.workID ? "作品 " + group.workID : "作品待识别");
        const time = localDouyin && (state.allDays || group.delivery) ? prettyTime(group.start) : standalone ? prettyTime(group.start, state.allDays ? displayDate : displayClock) : group.manual ? "手动处理" : prettyTime(group.start, displayClock) + "–" + prettyTime(group.end, displayClock);
        const verb = group.danmaku ? "弹幕点赞" : group.operation === "like" ? "点赞" : group.operation === "unlike" ? "取消点赞" : "回复";
        const row = element("button", "cw-round-row", element("span", "cw-round-work", expanded ? "⌄" : "›", cover(work), element("b", "", name)),
          element("span", "", time), pill(roundStatuses[status], status === "completed" ? "green" : ""),
          element("span", "", group.delivery ? localDouyin.deliverySummary(group) : localDouyin ? "通知 " + group.comments.length + " 条" : standalone ? (group.automatic ? "自动" : "") + verb + " " + group.comments.length + " · 已受理 " + group.comments.filter(item => (group.operation ? item.like : item.reply) === "accepted").length :
            (group.comments.some((item) => item.danmaku) ? "互动 " : "评论 ") + group.comments.length + " · 已点赞 " + group.comments.filter((item) => item.like === "accepted").length +
            " · 已回复 " + group.comments.filter((item) => item.reply === "accepted").length));
        row.type = "button";
        row.setAttribute("aria-expanded", String(expanded));
        row.addEventListener("click", () => { state.expanded = expanded ? "" : group.id; render(); });
        rows.append(row);
        if (expanded) rows.append(roundDetail(group, work));
      }
      standalone?.moreRounds(groups, rows);
      const paged = !standalone && !localDouyin && !access && roundPage?.scope === roundScope() &&
        (roundPage.next || roundPage.trail.length > 1);
      if (paged) {
        const {trail, next} = roundPage;
        const previous = button("上一页", "quiet", () => void loadRounds({cursors:trail.slice(0, -1)}));
        const more = button("下一页", "quiet", () => void loadRounds({cursors:[...trail, next]}));
        previous.disabled = state.busy.has("rounds") || trail.length === 1;
        more.disabled = state.busy.has("rounds") || !next;
        content.append(element("div", "cw-tools", previous, element("small", "", "第 " + trail.length + " 页 · 本页符合筛选 " + groups.length + " 条"), more));
      }
      if (!groups.length && !access && !state.errors.get("rounds")) {
        rows.append(blank(state.busy.has("rounds") ? "正在读取评论记录…" : paged ? "本页没有符合筛选的回合，可以翻页查看。" : "当前范围内没有执行回合。"));
      }
      const notice = access || (paused
        ? "B 站暂缓评论请求（HTTP " + state.platformStatus + "）。工作台将在 " + prettyTime(state.platformRetryAt) + " 后重新检查。"
        : localDouyin ? noticeFeedback() : douyin && !state.account?.replies_enabled ? "可同步评论。使用一键回复前，请在账号与授权中开启评论回复许可。" : "");
      if (notice) {
        const status = element("p", "cw-status", notice);
        status.setAttribute("role", "status");
        content.append(status);
        if (!localDouyin && douyin && connected() && !state.account.notice_agent_enabled) {
          const enabling = state.busy.has("round-notices");
          const enable = button(enabling ? "正在核对账号…" : "一次授权评论工作台", "primary", () => void authorizeDouyinRoundAccess());
          enable.disabled = enabling;
          content.append(enable);
        }
      }
      content.append(message("round-notices"), message("rounds"), message("round-action"));
      if (state.busy.has("round-action")) {
        const status = element("p", "cw-status", "已发起评论同步。如果后台正在处理，会在当前任务完成后继续。");
        status.setAttribute("role", "status");
        content.append(status);
      } else if (state.roundFeedback) content.append(element("small", "cw-status", state.roundFeedback));
      if (localDouyin) content.append(message("delivery-list"));
      if (!access || batchReview && groups.length) content.append(rows);
      if (standalone) content.append(standalone.history());
      return content;
    }

    function roundCommentLink(group, row) {
      if (group.danmaku || row.danmaku || !row.id || !group.workID || standalone && !row.root) return null;
      const revision = state.account?.revision;
      const active = () => state.page === "rounds" && !state.accountPage && state.expanded === group.id &&
        state.account?.revision === revision && (standalone ? state.account.logged_in :
          state.account.comments_enabled && state.account.works_enabled);
      const name = "round-comment-" + revision + "/" + group.id + "/" + row.id;
      const locate = button(state.busy.has(name) ? "正在定位…" : "定位原评论", "quiet", async () => {
        if (!active()) return;
        const pending = run(name, async () => {
          const result = standalone ? {root:row.root} : await localDouyin.interact({
            action:"locate-comment", revision, work_id:group.workID, comment_id:row.id
          });
          await revealLocalComment({work:group.workID, id:row.id}, result, active);
        }, false);
        if (active()) render();
        await pending;
        if (active()) render();
      });
      locate.disabled = !active() || state.busy.has(name);
      locate.title = "只在本机已同步的评论和楼层中查找";
      return element("div", "cw-tools", locate, message(name));
    }

    function roundDetail(group, work) {
      if (group.delivery) return localDouyin.deliveryDetail(group,work);
      if (localDouyin) {
        const context = element("section", "cw-timeline", element("h3", "", "互动通知"),
          element("p", "muted", !work ? "本机尚未匹配到公开作品。" : !state.account.comments_enabled ?
            "请在账号与授权开启评论读取，才能核对通知关联的评论。" :
            "核对时联网读取本人作品和指定评论链。结果保存在本机，不会点赞或回复。"),
          work ? button("查看作品评论", "quiet", () => openWork(work.id)) : null);
        const items = element("section", "cw-comments", element("h3", "", "通知记录"));
        for (const item of group.comments) items.append(localDouyin.noticeCard(item,work));
        return element("div", "cw-panel cw-round-details", context, items);
      }
      const likes = group.comments.filter((row) => row.like === "accepted").length;
      const replies = group.comments.filter((row) => row.reply === "accepted").length;
      const unavailable = group.comments.filter((row) => row.like === "unavailable" || row.reply === "unavailable").length;
      const context = element("section", "cw-timeline", element("h3", "", "回合执行"),
        element("ol", "", element("li", "", "作品内容 · " + (work?.cached ? "已缓存" : work ? "已匹配" : "待识别")),
          standalone ? null : element("li", "", "已点赞 " + likes + " 条"),
          element("li", "", standalone ? "平台已受理 " + (group.operation ? likes : replies) + " 条" : "已回复 " + replies + " 条")));
      if (standalone && work?.dynamic) context.append(button("查看动态评论", "quiet", () => openWork(work.id)));
      if (standalone && group.operation) {
        const matched = group.comments.filter(item => item.like === "matched").length;
        if (matched) context.append(blank("已有 " + matched + " 条符合目标状态，未重复提交。"));
      }
      if (unavailable) context.append(element("p", "muted", "已跳过 " + unavailable + (standalone ? " 条已失效或变化的目标。" : " 条平台已无法读取的目标。")));
      if (!standalone && group.state === "pending" && group.next) {
        const retry = group.attempts ? "连续失败 " + group.attempts + " 次 · " : "";
        context.append(element("p", "cw-status", retry + "下次检查时间 " + prettyTime(group.next)));
      }
      if (group.reason) context.append(element("p", "muted", group.reason));
      else if (roundState(group) === "collecting") {
        context.append(element("p", "muted", "当前互动已处理，继续收录窗口内的新互动。"));
      }
      const hide = group.state === "completed" || group.state === "cancelled";
      const actionKey = "round-manage-" + group.id;
      const manage = button(state.busy.has(actionKey) ? "正在处理…" : hide ? "移出列表" : "取消回合", "quiet", () => void manageRound(group, hide));
      manage.disabled = state.busy.has(actionKey);
      if (!standalone || group.state === "running" && !group.stopping) context.append(manage, message(actionKey));
      const comments = element("section", "cw-comments", element("h3", "", douyin ? "主评论与对自己的回复" : group.comments.some((row) => row.danmaku) ? "本回合互动" : "本回合评论"));
      for (const row of group.comments) {
        const details = element("article", "cw-comment", element("div", "", element("b", "", row.danmaku ? "弹幕" : row.author || "互动通知"),
          element("time", "", standalone && row.danmaku ? prettyTime(row.time) : prettyTime(row.time, displayClock))),
          element("p", "", row.text || (row.danmaku ? "弹幕正文不可用" : "通知已收取，评论正文待读取")));
        if (row.draft) details.append(element("p", "cw-message-body", (row.reply === "accepted" ? "我 · " : "回复草稿 · ") + row.draft));
        if (standalone) {
          const action = group.operation === "like" ? "点赞 · " : group.operation === "unlike" ? "取消点赞 · " : "";
          details.append(blank(action + (row.reply_id ? "平台已受理 · 回复编号 " + row.reply_id : row.reason || "等待提交")));
          const locate = roundCommentLink(group, row);
          if (locate) details.append(locate);
          if (group.state !== "running" && (row.like === "uncertain" || row.reply === "uncertain")) {
            details.append(standalone.interactionChecks(group, row));
          }
          comments.append(details);
          continue;
        }
        if (row.reply === "accepted" && !row.draft) details.append(blank("已核对到本账号的回复。"));
        if (row.like === "manual_unliked") details.append(blank("已手动取消点赞。"));
        if (row.like === "comments_closed" || row.reply === "comments_closed") details.append(blank("B 站评论区已关闭，已跳过互动。"));
        if (row.like === "uncertain" || row.reply === "uncertain") details.append(blank("平台回执待核对。"));
        if (row.reply === "failed") details.append(blank("平台未确认回复。"));
        if (row.reply === "review") details.append(blank("等待在作品评论区确认发送。"));
        if (row.reply === "deleted") details.append(blank("评论已删除。"));
        if (row.like === "unavailable" || row.reply === "unavailable") details.append(blank(row.danmaku ? "B 站已无法对此弹幕点赞。" : "平台原楼层已找不到这条评论，已跳过互动。"));
        if (row.like === "cancelled" || row.reply === "cancelled") details.append(blank("尚未提交的互动已取消。"));
        if (row.like === "filtered" || row.reply === "filtered") details.append(blank("命中互动过滤关键词，已跳过。"));
        comments.append(details);
      }
      return element("div", "cw-panel cw-round-details", context, comments);
    }

    async function analyzeWork(work) {
      const noteVersion = work.ownerNoteVersion;
      const url = appURL + "/workbench/recognition/" + encodeURIComponent(work.id);
      await run("recognition-" + work.id, async () => {
        let record = await sendJSON(url, {});
        for (let attempt = 0; !douyin && ["recognizing", "understanding"].includes(record.state); attempt++) {
          if (attempt === 24) throw new Error("后台仍在处理，稍后刷新可查看结果。");
          await new Promise((resolve) => setTimeout(resolve, 10000));
          const cached = await request(url);
          if (cached.work?.understanding) {
            record = cached;
            break;
          }
          // If the previous worker stopped or failed, try to take over.
          if (attempt % 3 === 2) record = await sendJSON(url, {});
        }
        if (douyin && !record.recognition) {
          if (!state.account?.memory_scopes?.includes("works")) throw new Error("请在账号与授权中开启作品记忆，以保存跨回合使用的作品解读。");
          if (!state.workMedia.has(work.id)) await loadCatalog(true);
          const media = state.workMedia.get(work.id);
          const field = media?.fields.find((value) => value === "images" || value === "visual");
          if (!field) throw new Error("未取得此作品的识别入口。请在账号与授权中检查作品和识别授权。");
          await sendJSON("/api/local/apps/observation", {
            app_id: app, connection_id: "web-page-text", content_id: media.id, field
          });
          record = await sendJSON(url, {});
        }
        const updated = state.works.find((item) => item.id === work.id) || work;
        if (noteVersion !== updated.ownerNoteVersion) return;
        applyWorkUnderstanding(updated, record);
        if (!updated.understanding) throw new Error("作品暂无可用于解读的画面记录。");
        updated.recognitionChecked = true;
      });
      void loadWorkUsage(work);
    }
    async function queryMaterials(file) {
      await run("materials", async () => {
        const login = localDouyin?.getLogin();
        const imported = file && desktopPublisher ? await desktopPublisher.importVideo(file) : null;
        const items = [];
        let cursor = "";
        for (;;) {
          const params = new URLSearchParams({ limit: "100" });
          if (cursor) params.set("cursor", cursor);
          const result = await request("/api/local/works?" + params);
          items.push(...(result.items || []).filter((item) => item.source === "snapshot" && item.id?.startsWith("artifact-work-") &&
            /\.(mp4|webm)$/i.test(item.name) && (douyin || /\.mp4$/i.test(item.name)))
            .map((item) => ({ ...item, id: item.id.slice("artifact-".length) })));
          if (!result.next_cursor) break;
          if (cursor === result.next_cursor) throw new Error("作品列表续读位置未前进。");
          cursor = result.next_cursor;
        }
        if (localDouyin && login !== localDouyin.getLogin()) return;
        state.materials = items;
        if (imported) {
          state.material = imported.id;
          state.draftJob = null;
          state.publicationKey = "";
        }
      });
    }
    function resetLocalDraft() {
      state.draftTitle = state.draftBody = state.material = state.publicationKey = "";
      state.draftJob = state.editDraft = null;
    }
    function localDraftDirty() {
      return !state.draftJob && !!(state.draftTitle || state.draftBody || state.material || state.editDraft);
    }
    function rememberDraft(saved, options) {
      state.draftJob = saved;
      state.editDraft = { job_id: saved.job_id, revision: saved.revision,
        manifest_sha256: saved.manifest_sha256, platform_options: options };
    }
    async function editLocalDraft(job) {
      if (localDraftDirty() && !window.confirm("放弃当前未保存的修改并读取所选草稿？")) return;
      await run("draft", async () => {
        const saved = await localDouyin.publishing("review", { app_id: app, job_id: job.job_id });
        state.draftTitle = saved.title || ""; state.draftBody = saved.body || "";
        state.material = saved.artifacts[0].id;
        state.publicationKey = "";
        rememberDraft({ ...saved.task, revision: saved.revision }, saved.platform_options);
      });
    }
    async function saveReviewChanges(review, changes) {
      const saved = await localDouyin.publishing("revise", {
        ...changes, artifact_ids: [review.artifacts[0].id]
      });
      if (state.editDraft?.job_id === saved.job_id && !localDraftDirty()) {
        state.draftTitle = changes.title; state.draftBody = changes.body;
        rememberDraft(saved, changes.platform_options);
      }
      await loadPublications();
      return saved;
    }
    async function saveDraft(openReview = false) {
      await run("draft", async () => {
        if (!state.draftTitle.trim() || !state.material) throw new Error("请填写标题，并选择一个已登记的视频成品。");
        if (localDouyin) {
          if (!state.draftJob) {
            const edit = state.editDraft;
            const saved = await localDouyin.publishing(edit ? "revise" : "draft", {
              app_id: app, title: state.draftTitle.trim(), body: state.draftBody.trim(), artifact_ids: [state.material],
              ...(edit || { key: state.publicationKey ||= crypto.randomUUID() })
            });
            rememberDraft(saved, edit?.platform_options);
            await loadPublications();
          }
          if (openReview && state.draftJob) await reviewer.open(app, state.draftJob.job_id);
          return;
        }
        if (standalone && state.draftJob) {
          if (openReview) await reviewer.open(app, state.draftJob.job_id);
          return;
        }
        const draft = await sendJSON(publicationsURL + "/creator-draft", {
          app_id: app, title: state.draftTitle.trim(), body: state.draftBody.trim(), artifact_ids: [state.material]
        });
        state.draftJob = draft;
        await loadPublications();
        if (openReview) await reviewer.open(app, draft.job_id);
      });
    }
    async function updatePublication(job, action) {
      if (localDouyin) {
        if (action === "cancel" && !window.confirm("取消这份未提交的作品？已导入的成片仍保留在本机。")) return;
        if (action === "resume" && !window.confirm("继续上传并按原审核参数发布「" + job.title + "」？")) return;
        await localDouyin.publishing(action, { app_id: app, job_id: job.job_id, manifest_sha256: job.manifest_sha256 });
        if (action === "cancel" && state.editDraft?.job_id === job.job_id) resetLocalDraft();
        await loadPublications();
        return;
      }
      const updated = await sendJSON(publicationsURL, { action, job_id: job.job_id });
      if (state.draftJob?.job_id === job.job_id) {
        state.draftJob = updated;
        if (standalone && updated.state === "cancelled") {
          state.draftJob = null;
          state.publicationKey = "";
        }
      }
      state.publications = state.publications.map((item) => item.job_id === job.job_id ? { ...item, ...updated } : item);
      await loadPublications();
    }
    async function publicationAction(job, action) {
      await run("draft", () => updatePublication(job, action));
    }
    function editableDraft(key, label, multiline = false) {
      const input = element(multiline ? "textarea" : "input");
      input.value = state[key];
      input.dataset.focusKey = key;
      if (desktopPublisher) input.disabled = state.busy.has("draft");
      input.addEventListener("input", () => { state[key] = input.value; state.draftJob = null; state.publicationKey = ""; });
      return [element("label", "", label, input), input];
    }
    function draftEditor() {
      const form = element("form", localDouyin ? "cw-draft cw-douyin-draft" : "cw-draft");
      const [titleField, titleInput] = editableDraft("draftTitle", "标题");
      const [bodyField] = editableDraft("draftBody", "简介", true);
      titleInput.required = true;
      const materials = select([["", "选择已登记视频"], ...state.materials.map((value) => [value.id, value.display_title || value.name])], state.material, (value) => {
        state.material = value; state.draftJob = null; state.publicationKey = ""; render();
      });
      const locked = state.busy.has("draft") || state.busy.has("materials");
      if (desktopPublisher) materials.disabled = locked;
      const importer = button(localDouyin ? "导入视频" : "导入 MP4", "quiet", () => {
        const file = element("input");
        file.type = "file";
        file.accept = localDouyin ? ".mp4,.webm,video/mp4,video/webm" : ".mp4,video/mp4";
        const revision = state.account.revision;
        file.onchange = () => {
          if (file.files[0] && revision === state.account.revision) void queryMaterials(file.files[0]);
        };
        file.click();
      });
      importer.disabled = locked;
      const chosen = state.materials.find((item) => item.id === state.material);
      const preview = chosen?.preview_url?.startsWith(desktopPublisher ? "/api/local/media/" : "/api/local/works/") ? element("video", "cw-local-draft-video") : null;
      if (preview) {
        preview.src = chosen.preview_url;
        preview.controls = true;
        preview.preload = "metadata";
        preview.setAttribute("aria-label", "草稿成片预览");
      }
      form.append(element("h3", "", "作品草稿"), titleField, bodyField,
        element("div", "", element("h4", "", "添加素材"), element("div", "cw-tools",
          element("label", "", "视频成品", materials), desktopPublisher ? importer : button("读取作品大全", "quiet", () => void queryMaterials()))));
      if (preview) form.append(preview);
      if (chosen?.path) form.append(element("small", "", chosen.path));
      const save = button("保存草稿", "", null);
      save.type = "submit";
      const review = button("审核发布参数", "primary", () => {
        if (form.reportValidity()) void saveDraft(true);
      });
      review.disabled = !state.material || state.busy.has("draft");
      save.disabled = state.busy.has("draft");
      if (desktopPublisher) {
        save.disabled = locked || !chosen;
        review.disabled = locked || !chosen;
        if (localDouyin) form.append(element("small", "muted", state.account.publish_enabled ? "可导入 MP4 或 WebM。保存到本机后，审核确认才会上传。" : "可导入 MP4 或 WebM。若需发布，请在「账号与授权」开启「允许发布作品」。"));
        else if (!chosen) form.append(element("small", "muted", "选择本账号已导入的成片，或导入 MP4。本机会保留视频副本。"));
      }
      form.addEventListener("submit", (event) => { event.preventDefault(); void saveDraft(); });
      form.append(message("materials"), message("draft"));
      if (state.draftJob) {
        const job = desktopPublisher && state.publications.find(item => item.job_id === state.draftJob.job_id);
        if (job && !job.available_actions?.includes("review")) {
          save.disabled = review.disabled = true;
          for (const input of form.querySelectorAll("input, textarea, select, button")) input.disabled = true;
          form.append(element("small", "", publicationLabel(job) + "，请在左侧核对原任务。"));
        } else form.append(element("small", "", "草稿已保存"));
      }
      form.append(element("div", "cw-tools cw-draft-actions", save, review));
      return form;
    }
    function publicationLabel(job) {
      if (job.available_actions?.includes("review")) return "待审核";
      return publicationStates[job.state] || job.diagnostic || job.state;
    }
    let checks;
    const reconciliation = window.createPublicationReconciliation({
      request, appElement: (tag, text, cls) => element(tag, cls, text),
      isCurrent: work => work === checks && (!standalone || work.login === state.account?.revision),
      update: () => render(),
      reload: () => loadPublications()
    });
    function queue() {
      if (!checks || checks.login !== state.account?.revision) {
        checks = { login: state.account?.revision, reconciliation: new Map() };
      }
      const list = element("div", "cw-queue", element("h3", "", "制作与发布"));
      {
        const result = element("small", "cw-status");
        result.setAttribute("role", "status");
        const share = button("核对旧投稿", "quiet", async () => {
          const scope = douyin ? "当前抖音登录下" : "本程序中";
          if (!confirm("将" + scope + "的旧投稿记录用于本机防重复？按账号和视频摘要加密标记已受理或待核对的成片，不共享草稿、视频或账号凭据。请在旧记录所在的程序中分别操作。")) return;
          share.disabled = true;
          result.textContent = "正在核对本机记录…";
          try {
            const value = await sendJSON(publicationsURL, { action: douyin ? "share-douyin" : "share-bilibili" });
            result.textContent = "已新增 " + value.added + " 份成片记录。未向平台投稿。";
          } catch (err) { result.textContent = err.message; }
          finally { share.disabled = false; }
        });
        list.append(element("div", "cw-tools", share, result));
      }
      for (const job of state.publications) {
        const row = element("div", "cw-comment", element("strong", "", job.title || publicationLabel(job)),
          job.title ? pill(publicationLabel(job), "neutral") : null,
          element("time", "", prettyTime(job.updated_at)),
          job.remote_id ? element("small", "", "平台作品编号 " + job.remote_id) : null);
        const actions = element("div", "cw-tools");
        if (localDouyin && job.state==="local_draft" && job.available_actions?.includes("review")) {
          actions.append(button("编辑草稿", "quiet", () => void editLocalDraft(job)));
        }
        const labels = { status: "查看状态", review: "审核作品", resume: "继续发布", cancel: "取消" };
        for (const action of job.available_actions || []) {
          if (localDouyin && job.state === "draft" && action === "review" && !state.account.publish_enabled) continue;
          if (localDouyin && action === "cancel" && !["draft", "local_draft"].includes(job.state) &&
              (!job.progress || ["posting", "accepted", "rejected"].includes(job.progress.stage))) continue;
          if (labels[action]) actions.append(button(labels[action], action === "review" ? "primary" : "quiet", () => {
            if (localDouyin && action === "review" && state.editDraft?.job_id === job.job_id && localDraftDirty()) {
              error("draft", "当前作品还有未保存的修改，请先保存草稿。");
              render();
              return;
            }
            if (action === "review") void reviewer.open(app, job.job_id);
            else void publicationAction(job, action);
          }));
        }
        if (localDouyin && job.state === "awaiting_receipt") {
          row.append(element("small", "muted", job.available_actions?.includes("resume") ?
            "提交前中断，可按原审核参数继续发布或取消。" :
            job.progress?.stage === "posting" ? "提交结果待核对。点「查看状态」查询创作者中心，请勿重复投稿。" : "请核对原任务和账号授权。"));
        }
        if (standalone && job.progress?.total_parts && job.state === "awaiting_receipt") {
          const text = job.progress.stage === "uploading"
            ? "已确认上传 " + job.progress.confirmed_parts + " / " + job.progress.total_parts + " 片"
            : job.progress.stage === "merged" ? "成片已合并，可继续投稿" : "请先核对平台记录，避免重复投稿。";
          row.append(element("small", "muted", text));
        }
        if (desktopPublisher && (state.busy.has("draft") || state.busy.has("publication-list") || state.busy.has("materials"))) {
          for (const control of actions.children) control.disabled = true;
        }
        row.append(actions);
        if (!douyin && job.available_actions?.includes("reconcile")) row.append(reconciliation(checks, job));
        list.append(row);
      }
      if (!state.publications.length) list.append(blank("还没有发布任务。"));
      return list;
    }
    function commentKey(work, root = "") {
      return reviewKey(work) + "/" + root;
    }

    function commentListKey(work, root = "") {
      return !douyin && !root ? commentKey(work) + state.commentSort : commentKey(work, root);
    }

    function douyinCommentsAllowed(work) {
      return (work.video || work.galleryURL) && state.account?.comments_enabled;
    }

    async function loadSelectedWork() {
      const work = currentWork();
      if (!work) return;
      if (work.dynamic) void standalone.loadDynamicDetail(work);
      if (standalone && work.account && state.page === "works" && !state.accountPage) {
        if (!work.dynamic) {
          if (work.ownerNote === undefined) void loadWorkNote(work);
          void standalone.video.cached(work);
          void loadWorkUsage(work);
        }
        if (!state.reviews.has(reviewKey(work)) || state.errors.get("review-progress-" + reviewKey(work))) void loadWorkReview(work);
      }
      if (localDouyin && state.account?.comments_enabled) {
        void loadWorkUsage(work);
        void loadWorkReview(work);
      }
      if (!standalone && !localDouyin && currentWork() === work && state.workTab === "public" && state.page === "works") {
        void loadWorkUnderstanding(work);
        if ((!douyin || work.video) && work.ownerNote === undefined) void loadWorkNote(work);
        if (connected() && (!douyin || work.video) && !roundAccess() && !state.reviews.has(reviewKey(work))) void loadWorkReview(work);
        void loadWorkUsage(work);
      }
      if (!localDouyin && work.galleryURL && !work.gallery) await (work.galleryLoad || loadWorkGallery(work));
      if (currentWork()?.id !== work.id) return;
      const comments = state.workComments.get(commentListKey(work));
      if (!comments || comments.notSynced) await loadWorkComments(work, { refresh: true });
    }

    function loadWorkGallery(work) {
      if (work.galleryLoad) return work.galleryLoad;
      work.galleryLoad = run("gallery-" + work.id, async () => {
        const result = localDouyin ? await localDouyin.gallery(work.galleryURL) : await request(work.galleryURL);
        if (localDouyin && !state.works.includes(work)) return;
        const prefix = localDouyin ? work.galleryURL + "/" + result.version : work.galleryURL;
        const items = result.items || [];
        if (!items.every((item, index) => item.image === prefix + "/" + index + "/image")) throw Error("图文顺序已变化，请重新加载。");
        if (!items.length) throw new Error("抖音暂未返回这件图文的原图。");
        work.gallery?.dispose();
        work.gallery = createWorkGallery(work, items, prefix);
      }).finally(() => { work.galleryLoad = null; });
      return work.galleryLoad;
    }

    function createWorkGallery(work, items, prefix) {
      const frame = element("div", "cw-gallery-frame");
      const status = element("span", "cw-gallery-position");
      status.setAttribute("role", "status");
      let index = 0;
      let player = null;
      const back = button("上一张", "", () => show(index - 1));
      const next = button("下一张", "", () => show(index + 1));
      function show(position) {
        if (position < 0 || position >= items.length) return;
        player?.dispose();
        player = null;
        index = position;
        const item = items[index];
        const label = work.title + " · 第 " + (index + 1) + " 张";
        if (item.motion === prefix + "/" + index + "/motion") {
          player = window.createCreatorWorkbenchPlayer({
            title: label + "实况", video: item.motion, cover: item.image
          }, { element, button, select, icon, reloadSource: () => void loadWorkGallery(work) });
          frame.replaceChildren(player.node);
        } else {
          const photo = element("img");
          photo.alt = label;
          photo.addEventListener("error", () => {
            if (photo.parentElement !== frame) return;
            frame.replaceChildren(blank("原图暂时无法加载。"), button("重新加载图文", "", () =>
              work.dynamic ? void standalone.loadDynamicDetail(work, true) : void loadWorkGallery(work)));
          });
          photo.src = item.image;
          frame.replaceChildren(photo);
        }
        back.disabled = index === 0;
        next.disabled = index === items.length - 1;
        status.textContent = (index + 1) + " / " + items.length;
      }
      const controls = items.length > 1 ? element("div", "cw-tools cw-gallery-controls", back, status, next)
        : element("div", "cw-tools cw-gallery-controls", status);
      const node = element("section", "cw-gallery", frame, controls);
      node.setAttribute("aria-label", "图文预览");
      show(0);
      return { node, pause: () => player?.pause(), dispose: () => { player?.dispose(); frame.replaceChildren(); } };
    }

    function renderWorkGallery(work) {
      if (work.gallery && !state.errors.get("gallery-" + work.id)) return work.gallery.node;
      const busy = state.busy.has("gallery-" + work.id);
      const error = message("gallery-" + work.id);
      const preview = element("div", "cw-gallery", work.cover ? element("div", "cw-gallery-frame", cover(work)) : null,
        error, busy ? blank("正在读取图文原件…") : button("加载图文", "", () => void loadWorkGallery(work)));
      return preview;
    }

    async function loadWorkComments(work, { refresh = false, root = "", paint = true, sync = false } = {}) {
      if (douyin && !douyinCommentsAllowed(work)) return;
      if (dyAssistant && sync && !dyAssistant.leaveDraft()) return;
      if (work.dynamic && sync && !standalone.leaveDraft()) return;
      const sort = !douyin && !root ? state.commentSort : undefined;
      const key = commentListKey(work, root);
      const previous = state.workComments.get(key);
      if (state.commentLoads.has(key)) {
        await state.commentLoads.get(key);
        return sync ? loadWorkComments(work, { refresh, root, paint, sync }) : undefined;
      }
      const scope = reviewKey(work);
      if (localDouyin && sync && (workReviewBusy(work) || (state.reviews.get(scope)||[]).some(row => row.editor !== row.draft))) {
        work.reviewFeedback = "请等待生成结束并保存审核修改，再同步评论。";
        updateCommentColumn(work);
        return;
      }
      const loading = run("comments-" + key, async () => {
        const entry = { ...previous, rows: [...(previous?.rows || [])], page: previous?.page || 0 };
        const page = refresh ? 1 : entry.page + 1;
        const cursor = refresh ? "" : entry.cursor || "";
        const size = standalone?.pageSize || 20;
        const cache_mode = sync ? "sync" : "local";
        let result;
        try {
          result = douyin ? await sendJSON(appURL + "/workbench/comments", {
            action: "read", work_id: work.id, root_id: root, cursor, cache_mode, ...(localDouyin ? { revision: state.account.revision } : {})
          }) : await bili(root ? "thread" : "comments", {
            ...(work.dynamic ? {kind: "dynamic", dynamic_id: work.dynamic} : {kind: "video", bvid: work.id}), root, page, page_size: size, sort, cache_mode, ...reviewAccount()
          });
        } catch (reason) {
          if (douyin && reason.body?.code === "douyin_video_login_required" && reviewKey(work) === scope) {
            state.workComments.set(key, { ...entry, verificationRequired: true });
          }
          throw reason;
        }
        if (reviewKey(work) !== scope || ((standalone || localDouyin) && !(work.dynamic ? standalone.dynamics.items : state.works).includes(work))) return;
        if (result.sync_warning) {
          error("comments-" + key, result.sync_warning);
          if (previous?.page && refresh && !result.picture_warning) return;
        }
        if ((standalone || localDouyin) && sync && !root && (!result.sync_warning || result.picture_warning)) {
          for (const cached of state.commentStatus.keys()) {
            if (cached.startsWith(commentKey(work))) state.commentStatus.delete(cached);
          }
          for (const cached of state.workComments.keys()) {
            if (cached.startsWith(commentKey(work))) state.workComments.delete(cached);
          }
        }
        if (root && result.picture_revision && result.root) {
          const currentRoot = biliComment(result.root);
          for (const [listKey, list] of state.workComments) {
            if (!listKey.startsWith(commentKey(work)) || listKey === key) continue;
            list.snapshotRevision = result.snapshot_revision;
            for (const row of list.rows || []) {
              if (row.id === root) Object.assign(row, currentRoot);
              else {
                row.pictureChecked = result.picture_revision;
                const links = result.picture_links?.[row.id];
                if (links) row.images = biliCommentImages(links);
              }
            }
          }
        }
        entry.verificationRequired = false;
        entry.notSynced = result.not_synced === true && page === 1;
        entry.needNextSync = douyin && result.not_synced === true && page > 1;
        entry.syncedAt = result.synced_at || entry.syncedAt;
        entry.snapshotRevision = result.snapshot_revision;
        if (entry.needNextSync) {
          state.workComments.set(key, entry);
          return;
        }
        let rows, more;
        if (douyin) {
          rows = result.items || [];
          more = result.complete === false && !!result.next_cursor && result.next_cursor !== cursor;
          entry.cursor = result.next_cursor;
        } else {
          entry.closed = result.comments_closed === true;
          if (root && result.root) entry.root = biliComment(result.root);
          entry.threadWarning = optionalText(result.thread_warning);
          if (entry.closed) {
            entry.localReplies = undefined;
            entry.receiptAccepted = false;
          }
          rows = (result.replies || []).filter(Boolean).map(biliComment);
          if (root && !entry.closed) {
            for (const reply of (result.local_replies || []).filter(Boolean)) rememberBiliThreadReply(entry, biliComment(reply));
            for (const reply of rows) entry.localReplies?.delete(reply.id);
          }
          const count = Number(result.page?.count ?? NaN);
          more = rows.length > 0 && (Number.isFinite(count) ? page * size < count : rows.length >= size);
        }
        if (entry.closed || refresh && !entry.threadWarning) entry.rows = [];
        const seen = new Set(entry.rows.map((row) => row.id));
        const fresh = rows.filter((row) => row.id && !seen.has(row.id) && seen.add(row.id));
        entry.rows = [...entry.rows, ...fresh];
        if (!entry.threadWarning) {
          entry.more = more && fresh.length > 0;
          entry.page = page;
        }
        state.workComments.set(key, entry);
      }, false);
      state.commentLoads.set(key, loading);
      if (paint) updateCommentColumn(work);
      try { await loading; }
      finally { state.commentLoads.delete(key); }
      if (localDouyin && sync && root && state.reviews.has(scope)) void loadWorkReview(work);
      if (paint) updateCommentColumn(work);
    }

    function captureCommentViewport(container) {
      const list = container.querySelector(".cw-public-comment-list");
      if (!list) return null;
      const editor = document.activeElement;
      const top = list.getBoundingClientRect().top;
      const view = { key: list.dataset.listKey, listScroll: list.scrollTop, panelScroll: panel.scrollTop, top };
      if (list.contains(editor) && editor.matches(".cw-inline-review textarea")) {
        view.editorKey = editor.dataset.focusKey;
        view.editorTop = editor.getBoundingClientRect().top;
      }
      return view;
    }

    function restoreCommentViewport(view, container) {
      if (!view) return;
      const list = container.querySelector(".cw-public-comment-list");
      if (list?.dataset.listKey !== view.key) return;
      list.scrollTop = view.listScroll;
      panel.scrollTop = view.panelScroll;
      if (!view.editorKey) return;
      const editor = list.querySelector('[data-focus-key="' + CSS.escape(view.editorKey) + '"]');
      if (!editor) return;
      // Expanding earlier threads changes the editor's offset in the comment list.
      panel.scrollTop += list.getBoundingClientRect().top - view.top;
      list.scrollTop += editor.getBoundingClientRect().top - view.editorTop;
    }

    function updateCommentColumn(work) {
      if (state.page !== "works" || state.workTab !== (work.dynamic ? "dynamic" : "public") || currentWork()?.id !== work.id) return;
      const current = panel.querySelector(".cw-public-comments");
      if (!current) return;
      const active = current.contains(document.activeElement) ? document.activeElement : null;
      const focusKey = active?.dataset.focusKey;
      const selection = typeof active?.selectionStart === "number" ? [active.selectionStart, active.selectionEnd] : null;
      const viewport = captureCommentViewport(current);
      const next = renderWorkComments(currentWork());
      current.replaceWith(next);
      restoreCommentViewport(viewport, next);
      const focus = focusKey && [...next.querySelectorAll("[data-focus-key]")].find((item) => item.dataset.focusKey === focusKey);
      if (focus) {
        focus.focus({ preventScroll: true });
        if (selection) focus.setSelectionRange(...selection);
      }
    }

    function moreComments(work, root = "") {
      const key = commentListKey(work, root);
      const entry = state.workComments.get(key);
      if (state.reviewLoads.get(reviewKey(work))?.all) return null;
      const control = button(entry?.needNextSync ? "同步更多" : "加载更多", "quiet",
        () => void loadWorkComments(work, { root, sync: !!entry?.needNextSync }));
      control.dataset.focusKey = "comment-more-" + key;
      control.disabled = state.busy.has("comments-" + key);
      return entry?.page && entry.more ? control : null;
    }

    function reviewAccount() {
      return douyin ? { account_revision: state.account?.revision } : { account_mid: String(state.account?.mid || "") };
    }

    function reviewKey(work) {
      return String(standalone ? work.scope : douyin ? state.account?.revision : state.account?.mid || "") + "/" + work.id;
    }

    function setWorkReview(key, items, replace = false) {
      const previous = new Map((replace ? [] : state.reviews.get(key) || []).map((row) => [row.id, row]));
      state.reviews.set(key, (items || []).map((row) => {
        const saved = previous.get(row.id);
        const draft = row.draft || "";
        const unchanged = saved?.draft === draft;
        return { ...row, selected: localDouyin && unchanged && saved?.identity === row.identity && saved.selected,
          images: biliCommentImages(row.image_urls), editor: unchanged && (!localDouyin || saved?.identity === row.identity) ? saved.editor : draft,
          requestID: unchanged ? saved.requestID : "" };
      }));
    }

    function workReviewURL(work, view = "review") {
      return appURL + "/creator-rounds?view=" + view + "&work_id=" + encodeURIComponent(work.id);
    }

    function workReviewBusy(work) {
      const key = reviewKey(work);
      return state.busy.has("review-ignore-" + key) || state.busy.has("review-" + key) || state.busy.has("review-save-" + key) || state.reviewJobs.get(key)?.state === "running";
    }

    async function fetchWorkReview(work, key, readOnly = false) {
      const result = batchReview ? await batchReview.review(work, "list") : await request(workReviewURL(work));
      if (batchReview && !interactionWorks().includes(work)) return result;
      if (reviewKey(work) === key && (!readOnly || !state.busy.has("review-" + key) && !state.reviewPolls.has(key))) {
        if (!douyin) state.reviewIgnored.set(key, new Set(result.ignored_ids || []));
        if (!douyin && !standalone) {
          const previous = work.manualReviewKey === key ? work.manualReviews : null;
          work.manualReviewKey = key;
          work.manualReviews = new Map((result.manual_items || []).map(row => {
            const saved = previous?.get(row.id);
            return [row.id, saved?.draft === row.draft ? saved : { ...row, editor: row.draft, requestID: "" }];
          }));
        }
        setWorkReview(key, result.items);
        if (!douyin || localDouyin) {
          state.reviewJobs.set(key, result.job || null);
          if (timestamp(result.job?.retry_at) > (timestamp(state.platformRetryAt) || 0)) state.platformRetryAt = result.job.retry_at;
          if (result.job?.state === "running") void trackBiliReview(work, key);
        }
      }
      return result;
    }

    async function trackBiliReview(work, key) {
      if (state.reviewPolls.has(key)) return;
      state.reviewPolls.add(key);
      const name = "review-progress-" + key;
      error(name);
      let failures = 0;
      try {
        while (reviewKey(work) === key && (!batchReview || interactionWorks().includes(work))) {
          await new Promise((resolve) => setTimeout(resolve, failures ? 3000 : 1200));
          if (reviewKey(work) !== key) break;
          try {
            const { job } = batchReview ? await batchReview.review(work, "progress") : await request(workReviewURL(work, "review-progress"));
            if (batchReview && !interactionWorks().includes(work)) break;
            if (reviewKey(work) !== key) break;
            if (job?.state === "running") {
              state.reviewJobs.set(key, job);
              const current = currentWork();
              if (current?.id === work.id) {
                const status = panel.querySelector(".cw-review-progress");
                if (status) {
                  const next = renderReviewProgress(work, key);
                  if (next.textContent !== status.textContent) status.replaceWith(next);
                }
              }
              failures = 0;
              continue;
            }
            const result = await fetchWorkReview(work, key);
            if (reviewKey(work) !== key) break;
            if (result.job?.state === "running") continue;
            if (batchReview && !interactionWorks().includes(work)) break;
            if (!job) work.reviewFeedback = "任务已结束或工作站已重启。已读取本机保存的草稿。";
            const fill = !!result.items?.length;
            if (fill) {
              state.fullReviewLists.add(key);
              await loadWorkComments(work, { refresh: true, paint: false });
            }
            if (currentWork()?.id === work.id && state.page === "works" && state.workTab === (work.dynamic ? "dynamic" : "public")) render();
            void revealReviewThreads(work, fill);
            void loadWorkUsage(work);
            break;
          } catch {
            if (++failures < 3) continue;
            error(name, "暂时无法读取生成进度，刷新工作台可重新连接。");
            updateCommentColumn(work);
            break;
          }
        }
      } finally {
        state.reviewPolls.delete(key);
      }
    }

    function renderReviewProgress(work, key) {
      const status = element("div", "cw-review-progress");
      const items = state.reviews.get(key) || [];
      const ready = items.filter((row) => row.draft?.trim()).length;
      const missing = items.length - ready;
      const job = state.reviewJobs.get(key) || (missing ? { state: "partial" } : null);
      if (!job) return status;
      const running = job.state === "running";
      const phases = { checking: "正在核对 B 站账号", waiting: "正在等待评论读取",
        scanning: "正在检查未回复的评论", understanding: "正在读取作品解读", drafting: "正在生成回复草稿" };
      const title = running ? (phases[job.phase] || "正在生成回复草稿")
        : ready ? "已保存 " + ready + " 条草稿" : job.state === "failed" && job.phase === "scanning" ? "评论扫描未完成" : job.state === "completed" && !items.length ? (douyin ? "当前没有可生成草稿的未回复评论" : "当前没有待生成的主评论，已跳过已回复和已忽略的评论") : "目前没有可审核的草稿";
      const summary = element("div", "cw-review-progress-text", element("strong", "", title),
        running && job.total ? element("span", "", "已处理 " + job.processed + " / " + job.total + " 条")
          : !running && missing ? element("span", "", "还有 " + missing + " 条待补写") : null);
      if (job.notice) summary.append(element("span", "cw-review-notice", job.notice));
      summary.setAttribute("role", "status");
      if (running) {
        const progress = element("progress", "", "");
        progress.setAttribute("aria-label", "回复草稿生成进度");
        if (job.total > 0) {
          progress.max = job.total;
          progress.value = job.processed;
        }
        summary.append(progress);
      }
      status.append(summary);
      if (batchReview && running) {
        const stop = button(job.stopping ? "取消中…" : "取消生成", "quiet", async () => {
          stop.disabled = true;
          await run("review-progress-" + key, () => batchReview.review(work, "cancel", {previous: job.id}), false);
          updateCommentColumn(work);
        });
        stop.disabled = !!job.stopping;
        status.append(stop);
      }
      if (!running && job.state !== "changed" && (missing > 0 || job.state === "failed")) {
        const retry = button(missing ? "继续补写" : "重试生成", "", () => void changeWorkReview(work, "review-generate", undefined, !missing));
        retry.dataset.focusKey = "review-resume-" + key;
        retry.disabled = workReviewBusy(work) || roundsPaused() || !connected();
        status.append(retry);
      }
      return status;
    }

    async function revealReviewThreads(work, all = false) {
      const key = reviewKey(work);
      const visible = () => !state.accountPage && state.page === "works" && state.workTab === (work.dynamic ? "dynamic" : "public") &&
        currentWork()?.id === work.id && reviewKey(work) === key;
      if (!visible() || (!all && !state.reviews.get(key)?.length)) return;
      const running = state.reviewLoads.get(key);
      if (running) {
        if (!all || running.all) return running.task;
        await running.task;
        return revealReviewThreads(work, true);
      }
      const load = { all };
      state.reviewLoads.set(key, load);
      load.task = (async () => {
        const groups = new Map();
        for (const draft of state.reviews.get(key) || []) {
          if (!groups.has(draft.root)) groups.set(draft.root, new Set());
          if (draft.id !== draft.root) groups.get(draft.root).add(draft.id);
        }
        const listKey = commentListKey(work);
        while (visible() && commentListKey(work) === listKey) {
          const entry = state.workComments.get(listKey);
          if (entry?.closed || entry?.more === false) break;
          if (!load.all) {
            const present = new Set(entry?.rows.map((row) => row.id));
            if ([...groups.keys()].every((id) => present.has(id))) break;
          }
          const prior = entry?.page || 0;
          await loadWorkComments(work, { paint: !all });
          if ((state.workComments.get(listKey)?.page || 0) <= prior) break;
        }
        for (const [root, needed] of groups) {
          if (!visible()) break;
          if (!needed.size) continue;
          const threadKey = commentKey(work, root);
          let entry = state.workComments.get(threadKey);
          if (entry) entry.collapsed = false;
          while (visible() && !entry?.closed && entry?.more !== false &&
              (load.all || [...needed].some((id) => !entry?.rows.some((row) => row.id === id)))) {
            const prior = entry?.page || 0;
            await loadWorkComments(work, { root, paint: !all });
            entry = state.workComments.get(threadKey);
            if ((entry?.page || 0) <= prior) break;
          }
        }
      })().finally(() => {
        state.reviewLoads.delete(key);
        updateCommentColumn(work);
      });
      updateCommentColumn(work);
      return load.task;
    }

    async function toggleReviewIgnore(work, id, ignored) {
      const key = reviewKey(work);
      const name = "review-ignore-" + key;
      const saving = run(name, async () => {
        const change = { comment_id: id, ignored };
        if (standalone) await standalone.review(work, "ignore", change);
        else await sendJSON(appURL + "/creator-rounds", { action: "review-ignore", work_id: work.id, ...reviewAccount(), ...change });
        if (key !== reviewKey(work) || currentWork() !== work) {
          state.reviews.delete(key);
          return;
        }
        // Reflect a successful write even if the subsequent list read fails.
        const ids = state.reviewIgnored.get(key) || new Set();
        if (ignored) ids.add(id);
        else ids.delete(id);
        state.reviewIgnored.set(key, ids);
        if (ignored) state.reviews.set(key, (state.reviews.get(key) || []).filter(row => row.id !== id));
        await fetchWorkReview(work, key);
      }, false);
      updateCommentColumn(work);
      await saving;
      updateCommentColumn(work);
    }

    async function loadWorkReview(work) {
      const key = reviewKey(work);
      const name = "review-read-" + key;
      await run(name, () => fetchWorkReview(work, key, true), false);
      updateCommentColumn(work);
      if (!workReviewBusy(work)) void revealReviewThreads(work, state.fullReviewLists.has(key));
    }

    async function sendSavedReview(work, rows, batch = false, likes = false) {
      if (workReviewBusy(work) || !likes && !rows.length) return;
      const key = reviewKey(work);
      work.reviewAction = likes ? "review-likes" : "review-confirm";
      const task = run("review-" + key, async () => {
        const round = likes ? await localDouyin.batchLikes(work) : await batchReview.sendReview(work, rows, batch);
        if (!round || !interactionWorks().includes(work)) return;
        if (!likes) state.reviews.delete(key);
        if (localDouyin) {
          state.workComments.clear();
          state.expanded = round.id; state.workFilter = work.id; state.statusFilter = ""; state.allDays = true;
          showPage("rounds");
        } else {
          standalone.leaveDraft();
          openDelivery(work, round);
        }
      }, false);
      updateCommentColumn(work);
      await task;
      work.reviewAction = "";
      updateCommentColumn(work);
    }

    async function saveReviewEdits(work, rows) {
      const key = reviewKey(work);
      if (workReviewBusy(work)) return;
      const op = "review-save-" + key;
      work.reviewFeedback = "";
      const task = run(op, async () => {
        await batchReview.saveReview(work, rows);
        work.reviewFeedback = "审核修改已保存到本机。";
      }, false);
      updateCommentColumn(work);
      await task;
      updateCommentColumn(work);
    }

    async function changeWorkReview(work, action, drafts, replace = true) {
      if (!work || !connected()) return;
      const key = reviewKey(work);
      const name = "review-" + key;
      if (workReviewBusy(work)) return;
      const replacing = replace && action === "review-generate" && (state.reviews.get(key)?.length || 0) > 0;
      work.reviewAction = action;
      await run(name, async () => {
        if (batchReview && (state.reviews.get(key) || []).some(row => row.editor !== row.draft)) {
          throw Error("请先保存审核修改，再生成其他草稿。");
        }
        const result = batchReview ? await batchReview.beginReview(work, state.reviewJobs.get(key), !replace)
          : await sendJSON(appURL + "/creator-rounds", {
          action, work_id: work.id, ...reviewAccount(), drafts,
          ...(action === "review-generate" ? { replace_drafts: replace } : {})
        });
        if (!result || reviewKey(work) !== key || (batchReview && !interactionWorks().includes(work))) return;
        if (action === "review-generate") {
          if ((!douyin || localDouyin) && result.job) {
            state.reviewJobs.set(key, result.job);
            state.reviewSelection.delete(key);
            if (currentWork()?.id === work.id && replace) {
              updateCommentColumn(work);
              document.getElementById("cw-comment-heading-" + work.id)?.scrollIntoView({ block: "start" });
            }
            void trackBiliReview(work, key);
            return;
          }
          setWorkReview(key, result.items, replace);
          const total = result.items?.length || 0;
          const missing = Number(result.missing) || 0;
          work.reviewFeedback = total
            ? "已有 " + (total - missing) + " 条草稿" + (missing ? "，还有 " + missing + " 条待补写。" : "，请审核后确认发送。")
            : "当前没有可生成草稿的未回复评论。";
          if (replacing && total - missing > 0) work.reviewFeedback += " 已更新待审草稿。";
          const notice = optionalText(result.notice);
          if (notice) work.reviewFeedback += " " + notice;
        } else {
          const queued = Number(result.queued) || 0;
          const skipped = Number(result.skipped) || 0;
          if (result.round_id) work.reviewRound = { id: result.round_id, start: result.round_start };
          work.reviewFeedback = queued ? "已排入 " + queued + " 条，发送结果可在执行回合查看。" : "所选评论已离开待审列表。";
          if (skipped) work.reviewFeedback += " 已跳过 " + skipped + " 条。";
          state.reviews.set(key, (state.reviews.get(key) || []).filter((row) => !drafts.some((draft) => draft.id === row.id)));
          void loadWorkReview(work);
        }
      });
      if (action === "review-generate") {
        if (batchReview || !douyin && state.reviewJobs.get(key)?.state === "running") return;
        if (state.errors.get(name) && reviewKey(work) === key) {
          try { await fetchWorkReview(work, key); } catch {}
          updateCommentColumn(work);
        }
        void loadWorkUsage(work);
        state.reviewSelection.delete(key);
        state.fullReviewLists.add(key);
        const filling = revealReviewThreads(work, true);
        document.getElementById("cw-comment-heading-" + work.id)?.scrollIntoView({ block: "start" });
        await filling;
      }
    }

    function generateWorkReview(work) {
      if (work) work.reviewFeedback = "";
      return changeWorkReview(work, "review-generate");
    }

    async function regenerateWorkReply(work, row) {
      const key = "review-draft-" + reviewKey(work) + "/" + row.id;
      const original = row.editor;
      const task = run(key, async () => {
        const target = { ...commentTarget(work, row.root, row), review: true };
        const out = douyin ? await sendJSON(appURL + "/workbench/comments", { ...target, action: "draft" })
          : await sendJSON(appURL + "/workbench/reply-drafts", target);
        const draft = out.items?.find((item) => item.id === row.id)?.text;
        if (!draft) throw new Error(out.comments_closed ? "B 站已关闭该作品的评论区。" : "AI 本次未生成草稿。");
        row.draft = draft;
        if (original === row.editor) row.editor = draft;
      }, false);
      updateCommentColumn(work);
      await task;
      updateCommentColumn(work);
      void loadWorkUsage(work);
    }

    function reviewDraftForm(work, root, target, row, busy, updateConfirm) {
      const operation = "reply-" + commentKey(work, row.id);
      const sending = state.busy.has(operation);
      const name = "review-draft-" + reviewKey(work) + "/" + row.id;
      const generating = state.busy.has(name);
      const input = element("textarea");
      input.rows = 2; if (!batchReview) input.maxLength = 1000; input.value = row.editor;
      input.readOnly = busy || generating || sending || !!row.requestID;
      input.placeholder = generating ? "正在生成草稿…" : "尚未生成草稿，可点 AI 回复或手动填写";
      input.setAttribute("aria-label", "回复 " + (row.author || "评论者") + " 的草稿");
      input.dataset.focusKey = name;
      const publish = batchReview && button("发送", "quiet", () => void sendSavedReview(work, [row]));
      const blocked = localDouyin && (!state.account.replies_enabled || state.reviewJobs.get(reviewKey(work))?.state === "changed");
      if (publish) publish.disabled = blocked || busy || !row.draft.trim() || row.editor !== row.draft;
      const send = button(batchReview ? "保存修改" : sending ? "发送中…" : "发送", "primary");
      send.type = "submit";
      send.disabled = busy || generating || sending || (batchReview ? row.editor === row.draft : !row.editor.trim());
      input.addEventListener("input", () => {
        const ready = !!input.value.trim();
        const viewport = ready !== !!row.editor.trim() ? captureCommentViewport(panel) : null;
        row.editor = input.value;
        state.reviewSelection.set(reviewKey(work), row.id);
        send.disabled = batchReview ? row.editor === row.draft : !ready;
        if (publish) publish.disabled = blocked || !ready || row.editor !== row.draft;
        updateConfirm();
        restoreCommentViewport(viewport, panel);
      });
      let include;
      if (localDouyin) {
        const box = element("input");
        box.type = "checkbox"; box.checked = !!row.selected; box.disabled = busy;
        box.addEventListener("change", () => { row.selected = box.checked; updateConfirm(); });
        include = element("label", "", box, " 加入本批");
      }
      const form = element("form", "cw-comment-form cw-inline-review", input,
        element("div", localDouyin ? "cw-inline-review-actions cw-tools" : "cw-inline-review-actions", include, send, publish || null),
        message(name), message(operation));
      form.dataset.reviewDraftId = row.id;
      form.addEventListener("submit", (event) => {
        event.preventDefault();
        if (send.disabled) return;
        if (batchReview) void saveReviewEdits(work, [row]);
        else void mutateComment(work, root, target, row, true);
      });
      return form;
    }

    async function deleteWorkComment(work, root, row) {
      const key = commentKey(work, row.id);
      const task = run("delete-" + key, async () => {
        row.deleteRequestID ||= crypto.randomUUID();
        const result = await bili("delete", {
          ...commentTarget(work, root, row), request_id: row.deleteRequestID
        });
        const missing = result.target_unavailable || result.result?.already_deleted;
        if (!missing && result.state !== "accepted") throw new Error(result.error || "平台回执待核对，请刷新评论查看。");
        applyDeletedWorkComment(work, root, row.id);
        work.reviewFeedback = missing ? "评论已不存在，未计入本次删除。" : result.round_warning || "平台已受理删除，请刷新核对。";
      }, false);
      updateCommentColumn(work);
      await task;
      updateCommentColumn(work);
    }

    function applyDeletedWorkComment(work, root, id) {
      if (root === id) {
        for (const order of ["hot", "time"]) {
          const entry = state.workComments.get(commentKey(work) + order);
          if (entry) entry.rows = entry.rows.filter((item) => item.id !== id);
        }
        state.workComments.delete(commentKey(work, root));
      } else {
        const entry = state.workComments.get(commentKey(work, root));
        if (entry) {
          entry.rows = entry.rows.filter((item) => item.id !== id);
          entry.localReplies?.delete(id);
          if (entry.root) entry.root.replyCount = Math.max(0, entry.root.replyCount - 1);
        }
        for (const order of ["hot", "time"]) {
          const parent = state.workComments.get(commentKey(work) + order)?.rows.find((item) => item.id === root);
          if (parent) parent.replyCount = Math.max(0, parent.replyCount - 1);
        }
      }
      const scope = reviewKey(work);
      state.reviews.set(scope, (state.reviews.get(scope) || []).filter((item) =>
        item.id !== id && (root !== id || item.root !== root)));
    }

    function commentTarget(work, root, row) {
      if (douyin) return { work_id: work.id, root_id: root === row.id ? "" : root, comment_id: row.id };
      return { bvid: work.id, root, target: row.id, account_mid: String(state.account?.mid || "") };
    }

    function rememberBiliThreadReply(thread, reply) {
      if (!reply?.id || thread.rows.some((item) => item.id === reply.id)) return;
      thread.localReplies ??= new Map();
      thread.localReplies.set(reply.id, {
        ...reply, author: reply.author || state.account?.name || "号主",
        avatar: reply.avatar || state.account?.avatar, localReceipt: true
      });
    }

    async function mutateComment(work, root, row, editor = null, reviewReply = false) {
      const replyText = reviewReply ? editor.editor.trim() : editor?.text.trim();
      const key = commentKey(work, row.id);
      const operation = (editor ? "reply-" : "like-") + key;
      const target = commentTarget(work, root, row);
      const requestID = editor?.requestID || crypto.randomUUID();
      if (editor && (!douyin || reviewReply)) editor.requestID = requestID;
      const reviewScope = reviewKey(work);
      const task = run(operation, async () => {
        if (standalone && !editor) {
          state.commentStatus.delete(key);
          const round = await standalone.react(work, row);
          if (!round || !interactionWorks().includes(work)) return;
          const item = round.items[0];
          const verb = round.operation === "like" ? "点赞" : "取消点赞";
          state.commentStatus.set(key, verb + " · " + (item.reason || round.reason || "请查看执行回合"));
          return;
        }
        if (douyin) {
          if (reviewReply) {
            const result = await sendJSON(appURL + "/creator-rounds", {
              action: "review-confirm", work_id: work.id, ...reviewAccount(), drafts: [{ id: row.id, text: replyText }]
            });
            if (reviewKey(work) !== reviewScope) return;
            state.reviews.set(reviewScope, (state.reviews.get(reviewScope) || []).filter((item) => item.id !== row.id));
            if (result.round_id) work.reviewRound = { id: result.round_id, start: result.round_start };
            state.commentStatus.set(key, result.queued ? "已加入执行回合。" : "此评论已离开待审列表。");
            return;
          }
          const out = await sendJSON(appURL + "/workbench/comments", {
            ...target, action: editor ? "reply" : "like", ...(editor ? { text: replyText } : {})
          });
          if (!editor && out.state === "accepted") {
            row.liked = true;
            return;
          }
          if (editor && out.state === "queued") {
            if (state.editor === editor) state.editor = null;
            state.commentStatus.set(key, "已加入执行回合，发送结果可在执行回合查看。");
            return;
          }
          throw new Error("平台回执待核对，请刷新评论查看。");
        }
        const out = await bili(editor ? "reply" : "like", {
          ...target, request_id: requestID, ...(editor ? { message: replyText } : { liked: !row.liked }),
          ...(reviewReply ? { review_reply: true } : {})
        });
        if (reviewKey(work) !== reviewScope) return;
        if (out.target_unavailable === true) {
          if (editor) editor.requestID = "";
          if (state.editor === editor) state.editor = null;
          if (reviewReply) await fetchWorkReview(work, reviewKey(work));
          state.commentStatus.set(key, "平台原楼层已找不到这条评论。");
          work.reviewFeedback = "平台原楼层已找不到这条评论。";
          return;
        }
        if (out.comments_closed === true) {
          if (editor) editor.requestID = "";
          state.commentStatus.set(key, "B 站已关闭该评论区，互动已跳过。");
          await loadWorkComments(work, { refresh: true, root: root === row.id ? "" : root });
          return;
        }
        if (out.state !== "accepted") {
          if (editor && out.state === "not_submitted") editor.requestID = "";
          throw new Error(out.error || "平台回执待核对，请刷新评论查看。");
        }
        const warning = optionalText(out.round_warning);
        if (warning) state.commentStatus.set(key, warning);
        else if (editor) state.commentStatus.set(key, out.result?.already_replied ? "已核对到回复，未重复发送。" : "平台已受理回复。");
        if (!editor) {
          row.liked = out.liked ?? !row.liked;
          if (out.matched || out.result?.already_liked || out.result?.already_unliked) {
            const count = Number(out.result?.like);
            if (Number.isSafeInteger(count) && count >= 0) row.likes = count;
            if (!warning) state.commentStatus.set(key, row.liked ? "已核对，当前已点赞。" : "已核对，当前未点赞。");
          } else {
            row.likes = Math.max(0, (row.likes || 0) + (row.liked ? 1 : -1));
            if (!warning) state.commentStatus.set(key, row.liked ? "平台已受理点赞。" : "平台已受理取消点赞。");
          }
          return;
        }
        const created = out.result?.reply ? biliComment(out.result.reply) : null;
        if (state.editor === editor) state.editor = null;
        const scope = reviewKey(work);
        if (state.reviews.has(scope)) {
          state.reviews.set(scope, state.reviews.get(scope).filter((item) => item.id !== row.id));
        }
        if (work.manualReviewKey === scope) work.manualReviews.delete(row.id);
        const threadKey = commentKey(work, root);
        const entry = state.workComments.get(threadKey) || { rows: [], page: 0, more: true };
        rememberBiliThreadReply(entry, created);
        entry.receiptAccepted = !created?.id;
        entry.collapsed = false;
        state.workComments.set(threadKey, entry);
        await loadWorkComments(work, { refresh: true, root });
      }, false);
      updateCommentColumn(work);
      await task;
      if (douyin && reviewReply) editor.requestID = "";
      updateCommentColumn(work);
    }

    async function draftComment(work, root, row, editor) {
      const key = "draft-" + commentKey(work, row.id);
      const original = editor.text;
      const task = run(key, async () => {
        const target = commentTarget(work, root, row);
        const out = douyin ? await sendJSON(appURL + "/workbench/comments", { ...target, action: "draft" })
          : await sendJSON(appURL + "/workbench/reply-drafts", target);
        if (out.comments_closed === true) {
          state.commentStatus.set(commentKey(work, row.id), "B 站已关闭该评论区。");
          await loadWorkComments(work, { refresh: true, root: root === row.id ? "" : root });
          return;
        }
        const draft = out.items?.find((item) => item.id === row.id)?.text;
        if (!draft) throw new Error("AI 本次未生成草稿，可手动回复。");
        if (state.editor === editor && editor.text === original) {
          editor.text = draft;
          editor.requestID = "";
        }
      }, false);
      updateCommentColumn(work);
      await task;
      updateCommentColumn(work);
      void loadWorkUsage(work);
    }

    function commentForm(work, root, row, editor, key) {
      const input = element("textarea", "");
      const label = "回复 @" + (row.author || "评论者");
      input.placeholder = label; input.value = editor.text; input.rows = 3; input.maxLength = 1000;
      input.setAttribute("aria-label", label);
      input.dataset.focusKey = "reply-input-" + key;
      const sending = state.busy.has("reply-" + key);
      input.readOnly = sending || !!editor.requestID;
      const write = button(state.busy.has("draft-" + key) ? "正在生成…" : "AI 帮写草稿", "quiet",
        () => void draftComment(work, root, row, editor), "spark");
      const cancel = button("取消", "quiet", () => {
        state.editor = null;
        updateCommentColumn(work);
      });
      const send = button(sending ? "发送中…" : "发送", "primary");
      send.type = "submit";
      send.disabled = sending || !editor.text.trim();
      write.disabled = sending || !!editor.requestID || state.busy.has("draft-" + key);
      cancel.disabled = sending;
      input.addEventListener("input", () => {
        editor.text = input.value;
        send.disabled = !editor.text.trim();
      });
      const form = element("form", "cw-comment-form", input,
        element("div", "cw-comment-compose-tools", write, element("div", "cw-tools", cancel, send)),
        message("draft-" + key), message("reply-" + key));
      form.addEventListener("submit", (event) => {
        event.preventDefault();
        if (!send.disabled) void mutateComment(work, root, row, editor);
      });
      return form;
    }

    async function interactDouyin(work, row, root, action, saved) {
      const key = commentKey(work, row.id), task = "like-" + key;
      const revision = state.account.revision;
      const label = {like:"点赞", unlike:"取消点赞", reply:"发送回复"}[action];
      if (label && !window.confirm("确认" + label + "？\n" + work.title + " · " + (row.author || "评论者") + "（" + row.id + "）\n" +
        row.text + (saved ? "\n\n回复内容\n" + saved.text : "") + "\n\n这会直接操作抖音账号。")) return;
      const job = run(task, async () => {
        const result = await localDouyin.interact({action, revision, confirm:!!label, work_id:work.id,
          comment_id:row.id, root_id:root, proof:row.proof, version:row.interaction?.version || "", draft_revision:saved?.revision});
        if (state.account?.revision === revision && state.works.includes(work)) row.interaction = result;
      }, false);
      updateCommentColumn(work);
      await job;
      if (state.works.includes(work)) updateCommentColumn(work);
    }

    function douyinControls(actions, work, row, root, key) {
      const like = row.interaction?.like;
      if (state.account.likes_enabled && row.proof) {
        const liked = like === "liked";
        const control = (label, action, glyph) => {
          const node = button(label, "quiet", () => void interactDouyin(work, row, root, action), glyph);
          node.disabled = state.busy.has("like-" + key);
          if (glyph) node.setAttribute("aria-pressed", String(liked));
          return node;
        };
        if (like !== "uncertain") actions.append(control(liked ? "取消点赞" : "点赞", liked ? "unlike" : "like", "like"));
        actions.append(control("核对点赞", "check-like"));
      }
      if (!row.proof && (state.account.likes_enabled || state.account.replies_enabled)) actions.append(element("small", "", "刷新评论后可互动"));
      if (like === "uncertain") actions.append(element("small", "", "点赞状态待核对"));
      if (like === "unliked") actions.append(element("small", "", "未点赞"));
      if (state.busy.has("like-" + key)) actions.append(element("small", "", "正在核对互动…"));
    }

    function commentBody(work, row, root, parentName = "", review = null) {
      const key = commentKey(work, row.id);
      // Keep legacy nested drafts editable only when their original thread
      // is opened. They never participate in bulk generation or approval.
      if (!review && row.id !== root && work.manualReviewKey === reviewKey(work)) {
        const saved = work.manualReviews.get(row.id);
        if (saved?.root === root) review = { row: saved, busy: workReviewBusy(work), updateConfirm: () => {} };
      }
      const author = row.author || (row.placeholder ? "主评论" : "评论者");
      const content = element("div", "cw-public-comment-body");
      content.append(element("div", "cw-comment-author", element("strong", "", author),
        row.level ? element("small", "cw-comment-level", "LV" + row.level) : null,
        parentName ? element("small", "", "回复 @" + parentName) : null),
      element("p", "", row.text || (row.images?.length ? "" : "该评论没有可显示的文字")));
      if (row.images?.length) {
        const gallery = element("div", "cw-comment-images");
        row.images.forEach((url, index) => {
          const img = element("img");
          img.src = url; img.loading = "lazy"; img.alt = "评论图片 " + (index + 1);
          const link = element("a", "", img);
          link.href = url; link.target = "_blank"; link.rel = "noopener noreferrer";
          gallery.append(link);
        });
        content.append(gallery);
      }
      const actions = element("div", "cw-comment-actions", row.time ? element("time", "", prettyTime(row.time)) : null);
      if (row.localReceipt) actions.append(element("small", "", "发送已受理 · 等待平台列表同步"));
      if (localDouyin && !row.placeholder) douyinControls(actions, work, row, root, key);
      const interactive = !standalone || work.account && work.account === state.account?.mid;
      if (!localDouyin && !row.localReceipt && !row.placeholder && interactive && connected() && (!douyin || work.video) && /^[1-9]\d*$/.test(row.id)) {
        const like = button(douyin ? (row.liked ? "已点赞" : "点赞") : String(row.likes || 0), "quiet", () => void mutateComment(work, root, row), "like");
        like.setAttribute("aria-label", row.liked ? (douyin ? "已点赞" : "取消点赞") : "点赞");
        like.setAttribute("aria-pressed", String(row.liked));
        like.disabled = state.busy.has("like-" + key) || (douyin && row.liked) || !!(standalone && !row.likeKnown);
        if (douyin && row.interaction?.like === "uncertain") {
          like.disabled = true;
          like.textContent = "点赞待核对";
          like.setAttribute("aria-label", like.textContent);
        }
        if (standalone && !row.likeKnown) like.title = "未取得点赞状态，请刷新评论";
        function openEditor(ai) {
          if (review) {
            if (ai) void regenerateWorkReply(work, review.row);
            else content.querySelector(".cw-inline-review textarea")?.focus();
            return;
          }
          if (state.editor?.key !== key) state.editor = { key, text: "" };
          const editor = state.editor;
          updateCommentColumn(work);
          panel.querySelector('[data-focus-key="reply-input-' + key + '"]')?.focus({ preventScroll: true });
          if (ai && !editor.requestID && !state.busy.has("draft-" + key)) void draftComment(work, root, row, editor);
        }
        actions.append(like);
        if (!standalone && (!douyin || (state.account?.replies_enabled && !row.interaction?.reply))) {
          const drafting = review && state.busy.has("review-draft-" + reviewKey(work) + "/" + row.id);
          const ai = button(drafting ? "正在生成…" : "AI 回复", "quiet", () => openEditor(true), "spark");
          ai.disabled = !!(drafting || review?.busy || review?.row.requestID);
          actions.append(button("回复", "quiet", () => openEditor(false)), ai);
        }
        if (!standalone && !douyin) {
          const removing = state.busy.has("delete-" + key);
          const more = element("details", "cw-comment-menu", element("summary", "", "更多"));
          const remove = button(removing ? "删除中…" : "删除评论", "quiet", () => {
            if (window.confirm("确定删除这条评论吗？")) void deleteWorkComment(work, root, row);
          });
          remove.disabled = removing;
          more.append(remove);
          actions.append(more);
        }
      } else if (row.likes) actions.append(element("small", "", row.likes + " 赞"));
      if (standalone && work.account && (row.images?.length || row.missingImage || row.rootImage)) {
        standalone.pictureControl(actions, content, work, row);
      }
      if (!review) (standalone || dyAssistant)?.replyButtons(actions, work, row, root);
      if (!douyin && row.id === root && !row.placeholder && !row.localReceipt && interactive && connected() && /^[1-9]\d*$/.test(row.id)) {
        const scope = reviewKey(work);
        const ignored = state.reviewIgnored.get(scope);
        const check = element("input");
        check.type = "checkbox";
        check.checked = !!ignored?.has(row.id);
        check.dataset.focusKey = "ignore-" + key;
        check.disabled = !ignored || workReviewBusy(work) || !!review?.row.requestID ||
          state.busy.has("review-read-" + scope) || state.busy.has("review-draft-" + scope + "/" + row.id) || state.busy.has("reply-" + key);
        check.addEventListener("change", () => {
          if (check.checked && review && review.row.editor !== review.row.draft &&
              !window.confirm("忽略后将放弃此条未保存的修改，已保存的草稿仍会保留。继续吗？")) {
            check.checked = false;
            return;
          }
          void toggleReviewIgnore(work, row.id, check.checked);
        });
        const label = element("label", "cw-ignore-review", check, "忽略该评论");
        label.title = "勾选后，一键回复会跳过这条主评论。取消勾选可恢复，单条手动回复不受影响。";
        actions.append(label);
      }
      const status = state.commentStatus.get(key);
      content.append(actions, message("like-" + key));
      if (douyin && row.interaction?.reply) content.append(element("small", "cw-status",
        row.interaction.reply === "accepted" ? "已收到回复编号 " + row.interaction.reply_id : "回复待核对，请查看抖音原页面，勿重复发送"));
      if (!douyin) content.append(message("delete-" + key));
      if (status) content.append(element("small", "", status));
      if (!review) (standalone || dyAssistant)?.attachEditor(content, work, row);
      if (review) content.append(reviewDraftForm(work, root, row, review.row, review.busy, review.updateConfirm));
      else if (state.editor?.key === key) content.append(commentForm(work, root, row, state.editor, key));
      const entry = element("div", "cw-comment-entry", avatar(author, row.avatar), content);
      if (standalone || localDouyin) {
        entry.dataset.receiptId = row.id;
        entry.dataset.focusKey = "comment-row-" + key;
        entry.tabIndex = -1;
      }
      return entry;
    }

    function reviewNavigation(work, ordered, list, heading) {
      const key = reviewKey(work);
      const isReady = (row) => row.editor.trim() && !row.requestID;
      const ready = () => ordered.filter(isReady);
      const position = element("span", "cw-review-position");
      position.setAttribute("role", "status");
      function neighbor(offset) {
        const active = ordered.findIndex((row) => row.id === state.reviewSelection.get(key));
        for (let index = active + offset; index >= 0 && index < ordered.length; index += offset) {
          if (isReady(ordered[index])) return ordered[index];
        }
      }
      function jump(offset) {
        const target = neighbor(offset);
        if (!target) return;
        state.reviewSelection.set(key, target.id);
        const thread = state.workComments.get(commentKey(work, target.root));
        if (target.root !== target.id && thread?.collapsed) {
          thread.collapsed = false;
          updateCommentColumn(work);
        }
        const current = panel.querySelector(".cw-public-comment-list");
        const form = current?.querySelector('[data-review-draft-id="' + CSS.escape(target.id) + '"]');
        if (form) {
          const input = form.querySelector("textarea");
          current.scrollTop += input.getBoundingClientRect().top - current.getBoundingClientRect().top - 56;
          input.scrollIntoView({ block: "nearest" });
          input.focus({ preventScroll: true });
        }
        paint();
      }
      const previous = button("↑ 上一条", "quiet", () => jump(-1));
      const next = button("↓ 下一条", "quiet", () => jump(1));
      const top = button("回顶部", "quiet", () => {
        state.reviewSelection.delete(key);
        list.scrollTop = 0;
        heading.scrollIntoView({ block: "start" });
        paint();
      });
      previous.dataset.focusKey = "review-prev";
      next.dataset.focusKey = "review-next";
      top.dataset.focusKey = "review-top";
      function paint() {
        const available = ready();
        const active = available.findIndex((row) => row.id === state.reviewSelection.get(key));
        previous.disabled = !neighbor(-1);
        next.disabled = !neighbor(1);
        position.textContent = (active + 1) + " / " + available.length;
      }
      paint();
      const nav = element("nav", "cw-review-nav", position, previous, next, top);
      nav.setAttribute("aria-label", "回复草稿导航");
      return { nav, paint };
    }

    function renderWorkComments(work) {
      const heading = element("h3", "cw-comments-heading", "评论区");
      const header = element("div", "cw-titleline", heading);
      const column = element("section", "cw-public-comments", header);
      column.setAttribute("aria-label", "评论区");
      if (!work) { column.append(blank("选择作品后查看评论。")); return column; }
      if (douyin && !douyinCommentsAllowed(work)) {
        column.append(blank(work.video || work.galleryURL ? "在账号与授权中开启评论读取后可查看。" : "平台尚未返回可确认的作品类型。"));
        if (work.video || work.galleryURL) column.append(button("评论工作台授权", "", () => openAccount("douyin-comment-workbench")));
        return column;
      }
      const key = commentListKey(work);
      const entry = state.workComments.get(key);
      const busy = state.busy.has("comments-" + key);
      const fullReview = state.fullReviewLists.has(reviewKey(work));
      const filling = state.reviewLoads.get(reviewKey(work))?.all;
      const refresh = button("刷新评论", "quiet", async () => {
        if (batchReview && (state.reviews.get(reviewKey(work)) || []).some(row => row.editor !== row.draft)) {
          work.reviewFeedback = "请先保存审核修改，再刷新评论。";
          updateCommentColumn(work);
          return;
        }
        await loadWorkComments(work, { refresh: true, sync: true });
        if (localDouyin || !douyin && (!standalone || work.account)) await loadWorkReview(work);
        if (fullReview && !state.errors.get("comments-" + key)) await revealReviewThreads(work, true);
      });
      refresh.dataset.focusKey = "comment-refresh";
      refresh.disabled = busy || filling || !!(batchReview && workReviewBusy(work));
      const tools = element("div", "cw-tools cw-comments-count",
        element("small", "", entry?.page && !entry.notSynced ? "已载入 " + entry.rows.length + " 条主评论" : ""),
        entry?.syncedAt ? element("small", "", "同步于 " + prettyTime(entry.syncedAt)) : null);
      if (!douyin) {
        const order = select([["hot", "按热度"], ["time", "按时间"]], state.commentSort, (value) => {
          state.commentSort = value;
          if (fullReview) void revealReviewThreads(work, true);
          else if (!state.workComments.get(commentListKey(work))?.page) void loadWorkComments(work);
          else updateCommentColumn(work);
        });
        order.disabled = !!filling || !!(standalone && busy);
        order.setAttribute("aria-label", "评论排序");
        order.dataset.focusKey = "comment-sort";
        tools.append(order);
        if (entry?.syncedAt && work.video && state.account?.mid) {
          const account = reviewAccount();
          const download = button("导出离线评论", "quiet", () => run("comments-" + key, async () => {
            const { file } = await bili("export-comments", { kind: "video", bvid: work.id, cache_mode: "local", ...account });
            const link = document.createElement("a");
            link.download = work.id + "-comments.json";
            link.href = URL.createObjectURL(new Blob([JSON.stringify(file)], { type: "application/json" }));
            document.body.append(link);
            link.click();
            link.remove();
            setTimeout(() => URL.revokeObjectURL(link.href), 30000);
          }));
          download.title = "保存上次同步的评论快照，含昵称与正文，不含图片、单独刷新的楼层增量或草稿。请妥善保管。";
          download.disabled = busy || !!filling;
          tools.append(download);
        }
      }
      let reviewFor = () => null;
      let updateNavigation = () => {};
      const reviewRoots = new Map();
      const ordered = [];
      if (!douyin || localDouyin || work.video && (!roundAccess() || state.reviews.has(reviewKey(work)))) {
        heading.id = "cw-comment-heading-" + work.id;
        const key = reviewKey(work);
        const drafts = state.reviews.get(key) || [];
        const waiting = workReviewBusy(work);
        const ready = () => drafts.filter((row) => (!localDouyin || row.selected) && row.editor.trim() && !row.requestID);
        if (drafts.length) {
          const publish = batchReview && !work.dynamic && button("确认发送", "quiet", () => void sendSavedReview(work, ready(), true));
          const send = batchReview ? button("保存全部修改", "primary", () => void saveReviewEdits(work, drafts))
            : button("确认发送", "primary", () => void changeWorkReview(work, "review-confirm",
            ready().map((row) => ({ id: row.id, text: row.editor }))));
          send.dataset.focusKey = "review-send-" + key;
          const updateConfirm = () => {
            if (batchReview) {
              const dirty = drafts.some(row => row.editor !== row.draft);
              send.disabled = waiting || !dirty;
              if (!publish) return updateNavigation();
              publish.disabled = localDouyin && (!state.account.replies_enabled || state.reviewJobs.get(key)?.state === "changed") || waiting || dirty || !ready().length;
              publish.textContent = "确认发送（" + ready().length + "）";
              publish.title = localDouyin && !state.account.replies_enabled ? "请在账号与授权中允许发送已确认的回复" : dirty ? "请先保存全部修改" : "核对账号、作品和回复内容";

              updateNavigation();
              return;
            }
            const count = ready().length;
            send.textContent = count ? "确认发送（" + count + "）" : "确认发送";
            send.disabled = waiting || !count || douyin && !state.account?.replies_enabled ||
              drafts.some((row) => state.busy.has("review-draft-" + key + "/" + row.id));
            updateNavigation();
          };
          updateConfirm();
          if (publish) tools.prepend(publish);
          tools.prepend(send);
          const byID = new Map(drafts.map((row) => [row.id, { row, busy: waiting, updateConfirm }]));
          reviewFor = (id) => byID.get(id);
          for (const draft of drafts) {
            if (!reviewRoots.has(draft.root)) reviewRoots.set(draft.root, []);
            if (draft.id !== draft.root) reviewRoots.get(draft.root).push(draft);
          }
        }
        const progressText = work.reviewAction === "review-likes" ? "正在核对点赞范围…" : work.reviewAction === "review-confirm" ? "正在加入执行回合…" : "正在生成回复草稿…";
        const job = state.reviewJobs.get(key);
        const saving = batchReview && state.busy.has("review-save-" + key);
        const feedback = element("p", "cw-status", saving ? "正在保存…" : waiting && (douyin && !localDouyin || job?.state !== "running") ? progressText : work.reviewFeedback || "");
        feedback.setAttribute("role", "status");
        column.append(feedback, message("review-read-" + key), message("review-" + key));
        if (!douyin || localDouyin) column.append(renderReviewProgress(work, key), message("review-progress-" + key));
        if (!douyin) column.append(message("review-ignore-" + key));
        if (batchReview) column.append(message("review-save-" + key));
        if (work.reviewRound && !waiting) {
          column.append(button("查看已排队回合", "quiet", () => {
            roundPage = null;
            state.day = dateKey.format(timestamp(work.reviewRound.start));
            state.workFilter = work.id;
            state.statusFilter = "";
            state.expanded = work.reviewRound.id;
            showPage("rounds");
          }));
        }
        if (state.reviewLoads.get(key)?.all) {
          const progress = element("p", "cw-status", "正在加载全部评论与待审楼层…");
          progress.setAttribute("role", "status");
          column.append(progress);
        }
      }
      if (standalone) tools.append(standalone.sizeControl(work));
      header.append(tools, refresh);
      const list = element("div", "cw-public-comment-list");
      list.setAttribute("aria-label", "作品评论");
      list.dataset.listKey = key;
      list.tabIndex = 0;
      const rows = [...(entry?.rows || [])];
      const present = new Set(rows.map((row) => row.id));
      for (const root of reviewRoots.keys()) {
        if (present.has(root)) continue;
        const cached = state.workComments.get(commentKey(work, root))?.root ||
          state.workComments.get(commentKey(work) + (state.commentSort === "hot" ? "time" : "hot"))?.rows.find((row) => row.id === root);
        rows.push(cached || reviewFor(root)?.row || { id: root, placeholder: true, text: "主评论暂未载入" });
      }
      for (const row of rows) {
        const root = row.id;
        const parentReview = reviewFor(root);
        if (parentReview) ordered.push(parentReview.row);
        const article = element("article", "cw-comment", commentBody(work, row, root, "", parentReview));
        const pending = reviewRoots.get(root) || [];
        const threadKey = commentKey(work, root);
        const thread = state.workComments.get(threadKey);
        const replyCount = Math.max(row.replyCount || 0, thread?.root?.replyCount || 0, thread?.rows.length || 0, thread?.localReplies?.size || 0);
        if (replyCount || row.has_replies || pending.length || thread?.receiptAccepted || thread?.page) {
          const threadBusy = state.busy.has("comments-" + threadKey);
          const expanded = thread?.collapsed === false || !thread?.collapsed && (!!thread || pending.length > 0);
          const open = button(expanded ? "收起回复" : (replyCount ? "查看 " + replyCount + " 条回复" : "查看回复"), "quiet", () => {
            const target = thread || { rows: [], page: 0, more: true };
            target.collapsed = expanded;
            state.workComments.set(threadKey, target);
            updateCommentColumn(work);
            if (!target.page && !expanded) void loadWorkComments(work, { root });
          });
          open.dataset.focusKey = "comment-thread-" + root;
          open.disabled = threadBusy || !!(standalone && busy);
          open.setAttribute("aria-expanded", String(expanded));
          article.append(element("div", "cw-thread-actions", open));
          if (threadBusy) article.append(element("small", "", "正在读取回复…"));
          const children = [...(thread?.rows || []), ...(thread?.localReplies?.values() || [])];
          const known = new Set(children.map((reply) => reply.id));
          children.push(...pending.filter((reply) => !known.has(reply.id)));
          for (const child of children) {
            const review = reviewFor(child.id);
            if (review) ordered.push(review.row);
          }
          if (expanded) {
            const names = new Map(children.map((reply) => [reply.id, reply.author]));
            const empty = !threadBusy && !children.length && !state.errors.get("comments-" + threadKey);
            const reload = !threadBusy && !thread?.closed && (thread?.notSynced || thread?.localReplies?.size || thread?.threadWarning || empty || localDouyin || (!douyin && (!standalone || work.account)));
            const replies = element("div", "cw-public-replies",
              ...children.map((reply) => commentBody(work, reply, root, names.get(reply.parent) || row.author, reviewFor(reply.id))),
              moreComments(work, root), thread?.closed ? blank("B 站已关闭这条评论的回复。") : empty ?
                blank(thread?.receiptAccepted ? "B 站已受理，评论列表尚未返回这条回复。" : thread?.notSynced ?
                  "本机尚未同步此楼层。" : "暂无已同步的楼中楼回复。") : null,
              thread?.threadWarning ? blank(thread.threadWarning) : null, message("comments-" + threadKey),
              reload ? button("刷新回复", "quiet", () => void loadWorkComments(work, { refresh: true, root, sync: true })) : null,
              thread?.verificationRequired ? button("处理抖音登录或验证", "", () => openAccount("douyin-login")) : null);
            article.append(replies);
          }
        }
        list.append(article);
      }
      if (busy) list.append(blank("正在读取评论…"));
      else if (entry?.closed) list.append(blank("B 站已关闭此作品的评论。"));
      else if (entry?.notSynced) list.append(blank(entry.rows.length
        ? "当前显示工作站已记录的评论，刷新可同步完整评论区。"
        : "本机尚未同步这件作品的评论。"));
      else if (entry?.page && !entry.rows.length) list.append(blank("这件作品暂无评论。"));
      const more = moreComments(work);
      if (more) list.append(more);
      const viewport = element("div", "cw-comment-viewport", list);
      if (ordered.length) {
        const navigation = reviewNavigation(work, ordered, list, heading);
        updateNavigation = navigation.paint;
        viewport.classList.add("has-review");
        viewport.append(navigation.nav);
      }
      column.append(message("comments-" + key));
      if (entry?.verificationRequired) column.append(button("处理抖音登录或验证", "", () => openAccount("douyin-login")));
      column.append(viewport);
      return column;
    }

    function commentControls() {
      const controls = element("div", "cw-tools cw-comment-controls");
      controls.setAttribute("role", "group");
      controls.setAttribute("aria-label", "作品评论互动");
      const work = currentWork();
      const dynamic = state.workTab === "dynamic";
      const busy = state.busy.has("comment-settings") || state.busy.has("settings-save");
      const stationReady = !!state.automation && connected() && (!douyin || state.account?.notice_bound && state.account?.notice_agent_enabled);
      for (const [label, key] of [["自动点赞", "likes"], ["自动回复", "replies"]]) {
        if (dynamic) break;
        const ready = localDouyin ? localDouyin.autoReady(key) : stationReady;
        const active = !!state.automation?.[key];
        const control = button(label, "cw-auto-control", () => {
          if (douyin && key === "replies" && !active && !state.account?.replies_enabled) {
            openAccount();
            return;
          }
          void saveCommentToggle(key, !active);
        });
        control.setAttribute("aria-pressed", String(active));
        control.dataset.focusKey = "auto-" + key;
        control.title = localDouyin && !ready ? (key === "likes" ? "请先授权读取评论、互动通知和点赞" : "请先授权读取评论、互动通知和发送回复") :
          ready ? "适用于当前账号的新评论" : "完成账号登录和评论授权后可设置";
        control.disabled = !ready || busy || (standalone && !work?.account);
        controls.append(control);
      }
      for (const [label, likes, replies] of [["一键点赞", true, false], ["一键回复", false, true]]) {
        if (dynamic && likes) continue;
        const generating = replies && work && state.reviewJobs.get(reviewKey(work))?.state === "running";
        const control = button(generating ? "正在生成…" : label, "", () => {
          state.roundFeedback = "";
          if (replies) void generateWorkReview(work);
          else if (localDouyin) void sendSavedReview(work, [], true, true);
          else void submitCommentRound("batch", likes, replies, work.id);
        });
        control.dataset.focusKey = likes ? "batch-like" : "batch-reply";
        if (generating) control.setAttribute("aria-busy", "true");
        control.title = dynamic ? "根据本机动态评论生成待审草稿，发送前逐条确认" : localDouyin ? (replies ? "按已同步的主评论和楼中楼生成待审草稿" : state.account?.likes_enabled ? "核对已同步的主评论和楼中楼后点赞" : "请在账号与授权中开启点赞权限") : work?.video ? (replies ? "生成当前作品的待审回复" : "处理当前作品的评论") : "请选择一个公开视频";
        if (!douyin && replies) control.title = "只为未回复且未忽略的主评论生成待审草稿，不含楼中楼";
        control.disabled = localDouyin ? !work || !douyinCommentsAllowed(work) || workReviewBusy(work) || likes && !state.account?.likes_enabled :
          !(standalone ? work?.account : stationReady) || (replies && work && workReviewBusy(work)) || roundsPaused() || (douyin && replies && !state.account?.replies_enabled) || (!dynamic && !work?.video) || state.workComments.get(commentListKey(work))?.closed || state.busy.has("round-action");
        controls.append(control);
      }
      return controls;
    }

    function works() {
      const content = element("div", "cw-page");
      const bar = element("div", "cw-work-bar");
      const tabs = element("div", "cw-tools");
      const sections = [["public", "公开作品"], ["drafts", "制作与发布"]];
      if (standalone && state.account.logged_in) sections.splice(1, 0, ["dynamic", "我的动态"]);
      const dynamic = state.workTab === "dynamic";
      for (const [id, label] of sections) {
        const tab = element("button", "cw-tab", label);
        tab.type = "button"; tab.setAttribute("aria-pressed", String(state.workTab === id));
        if (localDouyin && id === "drafts") tab.title = "本机成片、草稿和审核";
        if (standalone && id === "drafts") tab.title = "本机草稿与投稿审核";
        tab.addEventListener("click", () => {
          if (standalone && id !== state.workTab && (dynamic || id === "dynamic")) {
            if (!standalone.leaveDraft()) return;
            state.query = "";
          }
          if (standalone || localDouyin) { state.workTab = id; showPage("works"); return; }
          state.workTab = id;
          render();
          if (id === "public") {
            void loadSelectedWork();
            if (!state.automation) void loadAutomationSettings();
          } else void loadPublications();
        });
        tabs.append(tab);
      }
      const search = element("input");
      search.type = "search"; search.placeholder = dynamic ? "搜索动态" : "搜索作品";
      search.setAttribute("aria-label", search.placeholder);
      search.dataset.focusKey = "work-search";
      search.value = state.query;
      search.addEventListener("input", () => { state.query = search.value; render(); });
      const newWork = button("新建作品", "primary", () => {
        if ((localDouyin ? localDraftDirty() : standalone && !state.draftJob && (state.draftTitle || state.draftBody)) &&
            !window.confirm("放弃尚未保存的标题和简介，开始新作品？")) return;
        state.draftTitle = state.draftBody = state.material = state.publicationKey = ""; state.draftJob = null;
        state.editDraft = null;
        state.workTab = "drafts";
        render();
        panel.querySelector("[data-focus-key=draftTitle]")?.focus();
      }, "plus");
      if (localDouyin) newWork.disabled = !localDouyin.getLogin() || state.busy.has("draft") || state.busy.has("materials");
      if (standalone) newWork.disabled = !state.account.logged_in || state.busy.has("draft") || state.busy.has("materials");
      bar.append(tabs, element("div", "cw-work-actions",
        state.workTab === "public" || dynamic ? commentControls() : null,
        dynamic ? element("div", "cw-tools", search) : element("div", "cw-tools", state.workTab === "public" ? search : null, localDouyin && state.workTab === "public" ? button("账号与授权", "quiet", () => openAccount()) : standalone && state.workTab === "public" ? standalone.fileControls() : newWork)));
      content.append(bar);
      if (state.workTab === "drafts") {
        if (localDouyin && !localDouyin.getLogin()) {
          content.append(element("section", "cw-panel", blank("连接抖音账号后可导入成片、保存草稿和审核作品。"),
            button("账号与授权", "primary", () => openAccount())));
          return content;
        }
        if (standalone && !state.account.logged_in) {
          content.append(element("section", "cw-panel", blank("连接 B 站账号后可导入成片、保存草稿和审核投稿。"),
            button("账号与授权", "primary", () => openAccount())));
          return content;
        }
        content.append(message("publication-list"), element("div", "cw-works cw-creation-works",
          element("section", "", localDouyin ? null : generation.node, queue()), element("section", "cw-draft-column", draftEditor())));
        return content;
      }
      if (!dynamic) content.append(message("automation"), message("comment-settings"), commentSettingsStatus(), message("round-action"));
      if (!dynamic && state.roundFeedback) content.append(element("p", "cw-status", state.roundFeedback));
      const catalog = dynamic ? standalone.dynamics.items : state.works;
      const filtered = catalog.filter((item) => (item.title + " " + item.desc).toLocaleLowerCase().includes(state.query.toLocaleLowerCase().trim()));
      const label = dynamic ? "已读取 " + catalog.length + " 条动态" : standalone ? "本机打开 " + state.works.length + " 件作品" : state.workComplete ? "共 " + state.works.length + " 个公开作品" : "已读取 " + state.works.length + " 个公开作品";
      const side = element("section", "", element("div", "cw-titleline", element("small", "", label),
        dynamic ? standalone.dynamicControls() : standalone ? standalone.removeControl() : button(douyin ? "同步作品" : "刷新作品", "quiet", () => void loadCatalog(true))));
      const list = element("div", "cw-work-list");
      list.tabIndex = 0;
      list.setAttribute("aria-label", dynamic ? "本人动态列表" : "公开作品列表");
      for (const work of filtered) {
        const row = element("button", "cw-work-row", cover(work), element("span", "",
          element("strong", "", work.title), element("br"), element("small", "", prettyTime(work.published))));
        row.type = "button";
        row.dataset.focusKey = "work-" + work.id;
        row.setAttribute("aria-pressed", String(work.id === (dynamic ? standalone.dynamics.selected : state.workID)));
        row.addEventListener("click", () => {
          if (!dynamic) return openWork(work.id);
          if (standalone.dynamics.selected !== work.id && !standalone.leaveDraft()) return;
          standalone.dynamics.selected = work.id;
          render();
          void loadSelectedWork();
        });
        list.append(row);
      }
      if (!filtered.length && dynamic) list.append(blank(standalone.dynamics.busy ? "正在读取动态…" :
        !standalone.dynamics.synced ? "点击「刷新动态」读取本人的动态。" : catalog.length ? "没有匹配的动态。" : "本机暂无动态。"));
      else if (!filtered.length) list.append(blank(state.busy.has("works") ? "正在读取公开作品…" : !state.workComplete && !state.works.length ?
        (standalone ? "可刷新本人作品或打开离线评论文件。" : "本机尚未同步公开作品。") : "没有匹配的公开作品。"));
      if (localDouyin) {
        const sync = side.querySelector("button");
        sync.disabled = !connected() || !!state.account?.attempt_id || state.busy.has("works");
        if (!connected() || state.account.attempt_id) {
          side.append(button("管理账号与授权", "primary", () => openAccount()));
        } else if (state.catalogBatch) {
          const batch = state.catalogBatch;
          const stop = button(batch.stop ? "正在收尾…" : "本页后暂停", "quiet", () => { batch.stop = true; render(); });
          stop.disabled = batch.stop;
          const progress = element("small", "", "已同步 " + state.catalogPages + " 页");
          progress.setAttribute("role", "status");
          side.append(element("div", "cw-titleline", progress, stop));
        } else if (state.moreWorks) {
          const next = button("继续同步作品", "quiet", () => void loadCatalog(true, true));
          const all = button("同步剩余作品", "quiet", () => void loadCatalog(true, true, true));
          next.disabled = all.disabled = state.busy.has("works");
          side.append(element("div", "cw-titleline", next, all));
        } else if (state.catalogPages && !state.workComplete) {
          side.append(element("small", "muted", "平台未说明是否还有作品，当前列表可能不完整。"));
        }
      }
      side.append(message(dynamic ? "dynamics" : "works"), list);
      const middle = element("section", "cw-public-detail");
      const work = currentWork();
      if (work) {
        middle.append(element("div", "cw-public-work-heading" + ((localDouyin ? state.account?.comments_enabled : work.video) ? " has-usage" : ""),
          element("div", "", element("h2", "cw-public-work-title", work.title), element("time", "", (standalone && !work.account ? "快照时间 " : "") + prettyTime(work.published))),
          (localDouyin ? state.account?.comments_enabled : work.video) ? element("span", "cw-work-usage", workUsageText(work)) : null, standalone ? pill(dynamic ? "本人动态" : work.account ? "本人作品" : work.demo ? "示例" : "离线评论") : collectionLink(work)));
        if (standalone && (dynamic || !work.account)) {
          if (dynamic) {
            middle.append(standalone.dynamicDetail(work));
            if (work.photos?.length) {
              work.gallery ||= createWorkGallery(work, work.photos.map(image => ({image})), "");
              middle.append(work.gallery.node);
            }
          }
          middle.append(renderWorkComments(work));
          content.append(element("div", "cw-works cw-public-works", side, middle));
          return content;
        }
        let frame;
        if (state.publicPlayer?.source !== work.video || state.publicPlayer?.id !== work.id) {
          state.publicPlayer?.pause();
          state.publicPlayer = null;
        }
        if (work.video) {
          state.publicPlayer ??= {
            ...window.createCreatorWorkbenchPlayer(work, { element, button, select, icon }), source: work.video, id: work.id
          };
          frame = state.publicPlayer.node;
        } else frame = work.galleryURL ? renderWorkGallery(work) : element("div", "cw-preview", cover(work));
        if (localDouyin) {
          middle.append(frame);
          if (work.desc?.trim() && work.desc !== work.title) middle.append(element("p", "cw-public-work-description", work.desc));
          middle.append(renderWorkComments(work));
          content.append(element("div", "cw-works cw-public-works", side, middle));
          return content;
        }
        const recognizing = state.busy.has("recognition-" + work.id);
        const analyzing = standalone && standalone.video.busy(work);
        const analyze = button(analyzing ? (work.transcribing ? "停止转写" : "停止解读") : recognizing ? "处理中…" : standalone && work.understanding ? "更新解读" : "生成作品解读", "quiet",
          () => standalone ? void standalone.video.analyze(work) : void analyzeWork(work));
        analyze.disabled = recognizing;
        const recognition = element("div", "cw-recognition", element("div", "cw-titleline",
          element("h3", "", "作品解读"), work.understanding ? pill("已保存", "green") : null,
          standalone || !work.understanding ? analyze : null));
        if (work.understanding) recognition.append(element("p", "cw-interest-report", work.understanding));
        if (work.summary) recognition.append(element("details", "", element("summary", "", "查看画面观察"), element("p", "", work.summary)));
        if (work.audio) recognition.append(element("details", "", element("summary", "", "查看音轨转写"), element("p", "", work.audio)));
        middle.append(frame);
        if (work.desc?.trim()) middle.append(element("p", "cw-public-work-description", work.desc));
        if (!douyin || work.video) middle.append(renderWorkNote(work));
        if (standalone && work.account) {
          if (work.videoInfo) recognition.append(element("small", "muted", work.videoInfo));
          if (work.track?.speech && work.track.id !== work.audioID && !analyzing) {
            recognition.append(button("结合转写解读", "quiet", () => void standalone.video.analyze(work, work.track.id)));
          }
          recognition.append(standalone.video.audioPanel(work));
          if (work.videoError) recognition.append(element("p", "cw-status error", work.videoError));
          if (analyzing) recognition.append(element("small", "muted", work.transcribing ? "正在核对视频和转写音轨…" : "正在核对视频和生成解读…"));
          middle.append(recognition);
        } else if (!standalone) middle.append(recognition, message("recognition-" + work.id));
        middle.append(renderWorkComments(work));
      } else middle.append(element("h3", "", dynamic ? "动态详情" : "作品预览"), blank(dynamic ? "选择一条动态查看。" : "选择一个公开作品查看。"));
      content.append(element("div", "cw-works cw-public-works", side, middle));
      return content;
    }

    let settingsVersion = 0;
    async function loadSettings() {
      await run("settings", async () => {
        const version = ++settingsVersion;
        state.global = "";
        state.model = "";
        const view = await request(appURL + "/model");
        if (version !== settingsVersion) return;
        const profile = view.profile;
        const editPending = state.profile && (state.settingsDraft !== (state.profile.persona || "") ||
          state.includeWorkstationDraft !== !!state.profile.include_workstation);
        if (!editPending) {
          state.profile = profile;
          state.settingsDraft = profile.persona || "";
          state.includeWorkstationDraft = !!profile.include_workstation;
        }
        if (profile.include_workstation && state.includeWorkstationDraft && state.profile.revision === profile.revision) {
          state.global = view.workstation_persona || "";
        }
        state.model = view.model ? view.model + (view.key_configured ? "" : " · 未配置密钥") : "暂不可用";
      });
    }
    async function loadAutomationSettings() {
      if (standalone || localDouyin) return (standalone || localDouyin).loadInteraction();
      if (!connected() || douyin && (!state.account?.notice_bound || !state.account?.notice_agent_enabled)) {
        state.automation = null;
        return;
      }
      await run("automation", async () => {
        const mid = state.account?.mid;
        const settings = await request(appURL + "/creator-rounds?view=settings");
        if (!douyin && mid !== state.account?.mid) return;
        if (!state.automation || settings.revision >= state.automation.revision) state.automation = settings;
      });
    }
    const danmakuURL = appURL + "/danmaku-likes";
    let danmakuTimer;
    state.danmakuMonth = dateKey.format(Date.now()).slice(0, 7);

    function scheduleDanmakuRefresh() {
      clearTimeout(danmakuTimer);
      if (["scanning", "liking"].includes(state.danmaku?.batch?.state)) {
        danmakuTimer = setTimeout(() => {
          if (state.page === "settings" && !state.accountPage) void loadDanmaku();
        }, 4000);
      }
    }

    async function loadDanmaku() {
      if (!connected()) return;
      await run("danmaku", async () => {
        const account = state.account?.mid;
        const result = standalone ? await standalone.danmaku("read") : await request(danmakuURL);
        if (result && account === state.account?.mid) state.danmaku = result;
      });
      scheduleDanmakuRefresh();
    }

    async function changeDanmaku(action, options) {
      await run("danmaku", async () => {
        if (standalone) {
          const result = await standalone.danmaku(action, options);
          if (result) state.danmaku = result;
        } else state.danmaku = await sendJSON(danmakuURL, { action, ...reviewAccount(), ...options });
      });
      scheduleDanmakuRefresh();
    }

    function danmakuSettings(interactionReady) {
      const data = state.danmaku;
      const job = data?.batch;
      const running = ["scanning", "liking"].includes(job?.state);
      const busy = state.busy.has("danmaku");
      const name = "弹幕自动点赞";
      const [control, input] = toggle(standalone ? !!state.automation?.danmaku_likes : !!data?.enabled, !data || !interactionReady || busy,
        "对开启后收到的弹幕点赞，按作品计入 30 分钟互动回合。", name);
      input.dataset.focusKey = "danmaku-enabled";
      input.addEventListener("change", () => void changeDanmaku("settings", { enabled: input.checked }));
      const month = element("input");
      month.type = "month";
      month.required = true;
      month.value = state.danmakuMonth;
      month.max = dateKey.format(Date.now()).slice(0, 7);
      month.setAttribute("aria-label", "弹幕发送月份");
      month.dataset.focusKey = "danmaku-month";
      month.addEventListener("change", () => { state.danmakuMonth = month.value; });
      const start = button("按月补跑点赞", "", () => {
        if (month.reportValidity() && month.value) {
          void changeDanmaku("start", { id: crypto.randomUUID(), month: month.value });
        }
      });
      start.dataset.focusKey = "danmaku-start";
      month.disabled = start.disabled = !data || busy || running || (standalone && !interactionReady);
      const cancel = running ? button("停止补跑", "quiet", () => void changeDanmaku("cancel", { id: job.id })) : null;
      if (cancel) cancel.disabled = busy;
      if (cancel && standalone) cancel.disabled = busy || !!job.stopping;
      const labels = { scanning: "正在读取弹幕", liking: "正在点赞", completed: "已完成", partial: "已结束，部分未完成", cancelled: "已停止" };
      const status = job ? element("div", "cw-review-progress", element("div", "cw-review-progress-text",
        element("strong", "", job.month + " · " + (labels[job.state] || job.state)),
        element("span", "", "已检查 " + job.scanned + " / " + job.works + " 部作品 · 已确认点赞 " +
          (job.liked + job.already) + " / " + job.total + " 条 · 待处理 " + job.pending + " 条"),
        job.scan_errors || job.limited || job.failed || job.unavailable ? element("span", "",
          "读取失败 " + job.scan_errors + " 部 · 历史覆盖未确认 " + job.limited + " 部 · 点赞未完成 " + (job.failed + job.unavailable) + " 条") : null,
        job.reason ? element("span", "cw-review-notice", job.reason) : null,
        timestamp(data.retry_at) > Date.now() ? element("span", "", "平台暂缓，预计 " + prettyTime(data.retry_at) + " 后继续") : null)) : null;
      status?.setAttribute("role", "status");
      return element("section", "", element("h3", "", "弹幕互动"), field(name, control),
        field("历史弹幕", element("div", "cw-tools", month, start, cancel)), status, message("danmaku"));
    }

    async function updateCommentAutomation(likes, replies, keywords) {
      const current = state.automation;
      if (!current) throw new Error("请先读取评论互动设置。");
      if (localDouyin) return localDouyin.saveKeywords(current, keywords);
      if (standalone) return standalone.saveInteraction(current, likes, replies, keywords);
      const originalLikeGrant = !!state.account?.auto_comment_likes_enabled;
      const changeLikeGrant = douyin && likes !== !!current.likes && likes !== originalLikeGrant;
      const changeGrant = async (enabled) => {
        state.account = await sendJSON(loginURL, { action: "set_auto_comment_likes", revision: state.account.revision, allow_auto_comment_likes: enabled });
      };
      if (changeLikeGrant) await changeGrant(likes);
      if (likes === !!current.likes && replies === !!current.replies && keywords === undefined) return;
      try {
        state.automation = await sendJSON(appURL + "/creator-rounds", {
          action: "settings", revision: current.revision, likes, replies, keywords,
          ...(keywords === undefined ? {} : reviewAccount())
        });
      } catch (reason) {
        if (reason.status === 409) {
          state.automation = null;
          await loadAutomationSettings();
        }
        if (changeLikeGrant && state.automation?.likes !== likes) {
          try {
            await changeGrant(originalLikeGrant);
          } catch {
            await loadAccount();
            throw new Error(reason.message + "。请核对抖音自动点赞许可。");
          }
        }
        throw reason;
      }
    }
    async function saveCommentToggle(key, enabled) {
      state.commentSettingsSaved = "";
      await run("comment-settings", async () => {
        if (!state.automation) throw new Error("请先读取评论互动设置。");
        const selection = { likes: state.automation.likes, replies: state.automation.replies, [key]: enabled };
        const saved = localDouyin ? await localDouyin.autoToggle(state.automation, key, enabled) :
          await updateCommentAutomation(selection.likes, selection.replies);
        if (saved === false) return;
        state.commentSettingsSaved = (key === "likes" ? "自动点赞" : "自动回复") + (enabled ? "已开启" : "已关闭");
      });
    }
    function commentSettingsStatus() {
      const text = state.busy.has("comment-settings") ? "正在保存互动设置…" : state.commentSettingsSaved;
      const next = (standalone || localDouyin) && state.automation?.next;
      const hint = next ? "下次检查 " + prettyTime(next * 1000) : "";
      const status = element("small", "cw-status", [text, (standalone || localDouyin) && state.automation?.notice, localDouyin && state.automation?.reply_notice, hint].filter(Boolean).join(" · "));
      if (localDouyin) status.dataset.autoStatus = "";
      status.setAttribute("role", "status");
      return status;
    }
    const keywordDrafts = new Map();
    function commentKeywords(interactionReady) {
      if (douyin && !localDouyin) return null;
      const input = element("input");
      input.type = "text";
      if (!localDouyin) input.maxLength = 1000;
      input.dataset.focusKey = "interaction-keywords";
      if (standalone || localDouyin) input.addEventListener("keydown", event => {
        if (event.key === "Enter" && !event.isComposing) { event.preventDefault(); save.click(); }
      });
      input.setAttribute("aria-label", "点赞及回复过滤关键词");
      input.disabled = !interactionReady;
      const account = localDouyin ? state.account?.revision : reviewAccount().account_mid;
      input.value = keywordDrafts.get(account) ?? state.automation?.keywords ?? "";
      input.addEventListener("input", () => { keywordDrafts.set(account, input.value); });
      const save = button("保存关键词", "", () => {
        const value = input.value;
        state.commentSettingsSaved = "";
        void run("comment-settings", async () => {
          if (localDouyin && account !== state.account?.revision) return;
          if (localDouyin && [...state.reviews.values()].some(rows => rows.some(row => row.editor !== row.draft))) {
            throw Error("请先在作品评论区保存审核修改。");
          }
          if (await updateCommentAutomation(!!state.automation.likes, !!state.automation.replies, value) === false) return;
          keywordDrafts.delete(account);
          state.commentSettingsSaved = localDouyin && !state.automation.keywords ? "已关闭关键词过滤。" : "互动过滤关键词已保存。";
        });
      });
      save.disabled = !interactionReady;
      return field(standalone || localDouyin ? "互动过滤关键词" : "点赞及回复过滤关键词", element("div", "", element("div", "cw-tools", input, save),
        element("small", "muted", localDouyin ? "用空格分隔。正文含任一词时，跳过自动和批量互动。单条手动操作不受影响。留空保存关闭过滤。" : standalone ? "用空格分隔。正文含任一词时，跳过自动和批量互动。留空关闭过滤。" : "用空格分隔。评论正文包含任一关键词时，跳过自动互动和一键批量互动。留空关闭过滤。")));
    }
    async function saveSettings() {
      await run("settings-save", async () => {
        if (!state.profile) throw new Error("请先读取角色设定。");
        ++settingsVersion;
        state.profile = await sendJSON(appURL + "/persona", {
          revision: state.profile.revision, persona: state.settingsDraft || "",
          include_workstation: state.includeWorkstationDraft
        }, "PUT");
        state.settingsDraft = state.profile.persona || "";
        state.includeWorkstationDraft = !!state.profile.include_workstation;
        state.global = "";
        state.settingsSaved = true;
        await loadSettings();
      });
    }
    function field(label, value) {
      return element("div", "cw-field", element("span", "", label), value);
    }
    async function readInterests(analyze = false) {
      const identity = () => douyin ? state.account?.revision : state.account?.mid;
      const account = identity();
      await run("creative-interests", async () => {
        if (standalone) {
          const login = state.account.revision;
          const report = await standalone.interests(analyze, state.interestLimit);
          if (report && state.account.revision === login) state.interestReport = report;
          return;
        }
        const url = appURL + "/workbench/creative-interests";
        const report = await (analyze ? sendJSON(url, { limit: state.interestLimit }) : request(url));
        if (connected() && identity() === account) state.interestReport = report;
      });
    }

    function creativeInterests() {
      const report = state.interestReport;
      const count = element("input");
      count.type = "number"; count.min = 1; count.max = 50; count.value = state.interestLimit;
      count.setAttribute("aria-label", "分析最近作品数量");
      count.dataset.focusKey = "creative-interests-limit";
      const analyze = button(state.busy.has("creative-interests") ? "正在读取…" : "分析我的作品", "quiet", () => {
        if (count.reportValidity()) void readInterests(true);
      }, "spark");
      analyze.disabled = !connected() || (douyin && !state.account?.works_enabled) || state.busy.has("creative-interests");
      count.addEventListener("input", () => { state.interestLimit = count.valueAsNumber; });
      count.required = true;
      return element("section", "cw-interest-panel",
        element("h3", "cw-side-heading", "创作兴趣"),
        element("p", "muted", standalone ? "使用本机已同步作品的标题、简介和当前配置下的画面观察。按发布时间选择，不自动联网刷新。" : "使用本人公开作品的标题、简介和已有的画面识别。"),
        element("div", "cw-tools", element("label", "", "最近作品数", count), analyze),
        report?.analysis ? element("small", "", report.work_ids.length + " 件作品 · " + report.recognized + " 件有画面识别 · " + prettyTime(report.updated_at)) : null,
        report?.analysis ? element("div", "cw-interest-report", report.analysis) : null, message("creative-interests"));
    }
    function toggle(checked, disabled, text, label) {
      const control = element("input");
      control.type = "checkbox";
      control.role = "switch";
      control.checked = checked; control.disabled = disabled;
      control.setAttribute("aria-label", label);
      return [element("label", "cw-switch", control, element("span", "", text)), control];
    }
    function settings() {
      const intro = element("div", "cw-page-heading", element("h2", "", "角色及设置"),
        element("p", "muted", "管理账号在应用内的创作角色与互动规则。"));
      const form = element("form", "cw-settings-form");
      const appRole = element("textarea");
      appRole.rows = 12; appRole.dataset.focusKey = "app-role";
      appRole.maxLength = 8000;
      appRole.setAttribute("aria-label", "应用内角色设定");
      appRole.value = state.settingsDraft || "";
      appRole.disabled = !state.profile || state.busy.has("settings-save");
      const countText = () => Array.from(appRole.value).length + " / " + appRole.maxLength;
      const count = element("small", "", countText());
      appRole.addEventListener("input", () => {
        state.settingsDraft = appRole.value;
        state.settingsSaved = false;
        count.textContent = countText();
      });
      if (localDouyin) {
        const enabled = connected() && state.account.comments_enabled && !state.account.attempt_id;
        const ready = localDouyin.autoReady();
        const [likes, control] = toggle(!!state.automation?.likes, !ready || state.busy.has("comment-settings"),
          ready ? "每 30 分钟检查通知。仅在本次运行期间处理新评论。" : "请先授权读取评论、互动通知和点赞。", "评论自动点赞");
        control.dataset.focusKey = "settings-auto-likes";
        control.addEventListener("change", () => void saveCommentToggle("likes", control.checked));
        const canReply = localDouyin.autoReady("replies");
        const [replies, replyControl] = toggle(!!state.automation?.replies, !canReply || state.busy.has("comment-settings"),
          canReply ? "用已保存的 AI 直接公开回复，可能产生费用。保存 AI 设置后需重新开启。" : "请先授权读取评论、互动通知和发送回复。", "评论自动回复");
        replyControl.dataset.focusKey = "settings-auto-replies";
        replyControl.addEventListener("change", () => void saveCommentToggle("replies", replyControl.checked));
        const controls = [element("hr"), element("h3", "", "评论互动"),
          field("评论自动点赞", likes), field("评论自动回复", replies),
          commentKeywords(enabled && typeof state.automation?.keywords === "string" && !state.busy.has("comment-settings")),
          commentSettingsStatus(), message("comment-settings"), message("automation")];
        if (!enabled) controls.push(element("small","muted","请先登录并开启「读取作品评论」。"));
        return dyAssistant.settings({intro, form, appRole, count, controls});
      }
      const interactionReady = connected() && !!state.automation && !state.busy.has("comment-settings");
      const [likes, likeControl] = toggle(!!state.automation?.likes,
        !interactionReady, douyin ? "开关即时保存。处理开启后收到的评论。" : "点赞开启后收到的主评论和楼中楼新回复。", "评论自动点赞");
      const replyReady = connected() && !!state.automation && (!douyin || !!state.account?.replies_enabled);
      const [replies, replyControl] = toggle(!!state.automation?.replies, !replyReady,
        standalone && replyReady ? "使用已保存的 AI 直接公开回复，可能产生费用。" : replyReady ? "开关即时保存。按作品和到达窗口生成回复。" : "在账号设置中完成登录与评论授权。", "评论自动回复");
      replyControl.disabled ||= !interactionReady;
      for (const [control, key] of [[likeControl, "likes"], [replyControl, "replies"]]) {
        control.dataset.focusKey = "settings-auto-" + key;
        control.addEventListener("change", () => void saveCommentToggle(key, control.checked));
      }
      if (standalone) {
        const controls = [
          element("hr"), element("h3", "", "评论互动"),
          field("评论自动点赞", likes), field("评论自动回复", replies), commentKeywords(interactionReady),
          commentSettingsStatus(), message("comment-settings"), message("automation"),
          field("互动窗口", element("div", "readonly", "每 30 分钟同步本人视频和评论。仅处理开启后发布的新评论。")),
          field("自动回复范围", element("div", "readonly", "未回复的主评论及直接回复号主的楼层。跳过未识图和已有人工草稿的评论。")),
          danmakuSettings(interactionReady)
        ];
        return standalone.settings({intro, form, appRole, count, controls, cleanup: cleanup?.section, interests: creativeInterests()});
      }
      const save = button("保存角色设定", "primary");
      save.type = "submit";
      save.disabled = !state.profile || state.busy.has("settings-save") || state.busy.has("settings");
      form.addEventListener("submit", (event) => { event.preventDefault(); void saveSettings(); });
      const shared = element("details", "readonly", element("summary", "", state.global ? "查看主角色 Markdown" : "未读取工作站角色设定"),
        element("p", "", state.global));
      const include = element("input");
      include.type = "checkbox";
      include.checked = state.includeWorkstationDraft;
      include.disabled = !state.profile || state.busy.has("settings-save");
      include.dataset.focusKey = "include-workstation-role";
      include.addEventListener("change", () => {
        state.includeWorkstationDraft = include.checked;
        if (!include.checked) state.global = "";
        state.settingsSaved = false;
        render();
      });
      shared.hidden = !state.profile?.include_workstation || !state.includeWorkstationDraft;
      const sharedSetting = element("div", "cw-shared-role", element("label", "", include, "继承工作站人格"), shared,
        element("small", "muted", "关闭后仅用应用角色，留空时采用中性表达。保存后生效。"));
      form.append(element("h3", "", "角色设定"),
        field("工作站角色设定", sharedSetting), field("应用内角色设定", element("div", "", appRole, count)),
        field("工作站模型", element("div", "readonly", state.model ? "沿用工作站配置 · " + state.model : "沿用工作站配置")),
        element("hr"), element("h3", "", "评论互动"),
        field("评论自动点赞", likes), field("评论自动回复", replies),
        commentKeywords(interactionReady),
        commentSettingsStatus(), message("comment-settings"),
        field("互动窗口", element("div", "readonly", "同一作品 · 30 分钟内合并新评论并陆续处理")),
        field("自动回复范围", element("div", "readonly", "主评论、对自己评论的直接回复")),
        !douyin ? danmakuSettings(interactionReady) : null,
        element("hr"),
        element("div", "cw-tools", save, state.settingsSaved ? pill("✓ 已保存", "green") : null),
        message("settings"), message("settings-save"), message("account"), message("automation"));
      const preview = element("aside", "cw-panel cw-persona-preview",
        element("h3", "cw-side-heading", "当前生效的角色顺序"),
        element("ol", "", element("li", "", element("b", "", "应用内角色设定（优先）"), element("p", "", state.profile?.persona?.slice(0, 200) || "可编辑应用内角色 Markdown。")),
          element("li", "", element("b", "", "工作站角色设定"), element("p", "", !state.profile?.include_workstation ? "未启用" :
            state.global.split("\n").find((line) => line.trim() && !line.startsWith("#"))?.slice(0, 150) || "未加载预览"))),
        element("div", "cw-side-heading", "账号与授权"), connection(),
        element("div", "cw-account-tools",
          button("管理账号与授权", "", openAccount)), creativeInterests());
      return element("div", "cw-page", intro, cleanup?.section, element("div", "cw-settings", form, preview));
    }

    document.addEventListener("visibilitychange", () => {
      if (state.page === "rounds" && !document.hidden) void loadRounds();
    });
    const dyHost = localDouyin && {
      app, state, openAccount, showPage, render, commentListKey, loadWorkUsage, usageBoard, panel, error, interactDouyin, commentSettingsStatus,
      ui: {element, button, field, select, pill, prettyTime, blank}
    };
    const dyChat = localDouyin && window.createWorkbenchChat(dyHost, localDouyin.ai, () =>
      button(connected() ? "查看公开作品" : "管理账号与授权", "primary", () => connected() ? showPage("works") : openAccount()));
    if (dyHost) dyHost.configureChat = dyChat.configureChat;
    const dyAssistant = localDouyin && window.createStandaloneAssistant(dyHost, localDouyin.ai);
    async function enterDouyinOverview() {
      if (state.page !== "overview" || !state.account || state.account.attempt_id) return;
      await Promise.all([dyAssistant.loadSettings(), usageBoard.refresh()]);
      if (state.page !== "overview") return;
      render();
      await dyChat.loadChat();
    }
    if (localDouyin) {
      window.attachDouyinReview(localDouyin,{...dyHost,currentWork,reviewKey,openWork,loadRounds,roundCommentLink},dyAssistant,root);
      render();
      void loadAccount().then(enterDouyinOverview);
      return { refresh: refreshPage };
    }
    if (standalone) {
      standalone.mount({state, readInterests, loadPublications, queryMaterials, showPage, render, openWork, openAccount, usageBoard, loadSelectedWork, loadWorkComments,
        clearPictureWarning(work) {
          const key = "review-" + reviewKey(work);
          if (state.errors.get(key)?.includes("缺图或尚未识别")) state.errors.delete(key);
        },
        currentWork, commentListKey, revealLocalComment, loadDanmaku, navButtons, panel, error, loadWorkUsage, sendSavedReview, reflectReactions, ui: {element, button, select, field, pill, blank, prettyTime, dateKey}});
      render();
      void standalone.enter(state.page);
      return { refresh: refreshPage };
    }
    render();
    void usageBoard.refresh();
    void usageBoard.refreshBalance();
    void loadAccount().then(() => {
      void loadCatalog();
      if (connected()) void loadRounds();
    });
    void loadChat();
    void loadPublications();
    return { refresh: refreshPage };
  };
})();
