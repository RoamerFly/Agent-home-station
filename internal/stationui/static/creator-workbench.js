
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
    if (!work?.cover?.startsWith("/api/local/")) return element("div", "cw-cover", icon("video"));
    const node = element("img", "cw-cover");
    node.src = work.cover;
    node.alt = "";
    node.loading = "lazy";
    node.addEventListener("error", () => node.replaceWith(element("div", "cw-cover", icon("video"))));
    return node;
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
  const statusText = { pending: "待处理", running: "进行中", completed: "已完成" };
  const pill = (label, tone = "") => element("span", "cw-pill " + tone, label);
  const blank = (text) => element("p", "cw-empty", text);

  function commentGroups(comments) {
    const groups = [];
    const byWork = new Map();
    const duration = 30 * 60 * 1000;
    for (const comment of [...comments].sort((a, b) => timestamp(a.observed) - timestamp(b.observed))) {
      const observed = timestamp(comment.observed);
      let group = Number.isFinite(observed) ? byWork.get(comment.workID) : null;
      if (!group || observed >= group.end) {
        group = {
          id: comment.workID + ":" + comment.id, workID: comment.workID, start: observed,
          end: Number.isFinite(observed) ? observed + duration : NaN, comments: []
        };
        groups.push(group);
        if (Number.isFinite(observed)) byWork.set(comment.workID, group);
      }
      group.comments.push(comment);
    }
    return groups.reverse();
  }

  window.mountCreatorWorkbench = function (root, { app, request, advanced, close }) {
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
      day: dateKey.format(Date.now()), workFilter: "", statusFilter: "", groups: [], expanded: "", manual: null,
      freshComments: new Map(), publications: [], targets: [], publicationTotalKnown: false, profile: null, global: "",
      model: "", settingsDraft: null, material: "", materials: [], draftTitle: "", draftBody: "", draftJob: null,
      category: "", tags: "", copyright: "1", originalSource: "", busy: new Set(), errors: new Map()
    };

    const nav = element("nav");
    nav.setAttribute("aria-label", "创作者工作台导航");
    const logo = element("span", "cw-logo", "🐋");
    logo.setAttribute("aria-hidden", "true");
    const header = element("header", "cw-header");
    const panel = element("div", "cw-page");
    const main = element("main", "cw-main", header, panel);
    const rail = element("aside", "cw-rail", element("div", "cw-brand", logo, element("span", "", "大肥鱼的家")), nav);
    const navButtons = new Map();
    for (const [page, label, glyph] of pages) {
      const node = element("button", "cw-nav", icon(glyph), element("span", "", label));
      node.type = "button";
      node.setAttribute("aria-label", label);
      node.addEventListener("click", () => showPage(page));
      navButtons.set(page, node);
      nav.append(node);
    }
    root.replaceChildren(rail, main);
    root.hidden = false;

    function error(name, problem) {
      state.errors.set(name, problem?.message ?? String(problem ?? ""));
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
    function connected() {
      return douyin ? state.account?.state === "saved" && state.account.available === true && !state.account.paused : state.account?.logged_in === true;
    }
    function connection() {
      const text = connected() ? "● 已连接" : state.account ? "未连接" : "连接状态未读取";
      return pill(text, connected() ? "green" : "neutral");
    }
    function currentWork() {
      return state.works.find((item) => item.id === state.workID);
    }
    function collectionLink(work) {
      const node = element("a", "cw-button quiet", "↗ 查看作品");
      node.href = work.url;
      node.target = "_blank";
      node.rel = "noopener noreferrer";
      return node;
    }
    function openWork(id) {
      state.workID = id;
      state.workTab = "public";
      showPage("works");
    }
    function render() {
      for (const [page, node] of navButtons) {
        if (page === state.page) node.setAttribute("aria-current", "page");
        else node.removeAttribute("aria-current");
      }
      const chatLog = panel.querySelector(".cw-chat-log");
      const chatScroll = chatLog?.scrollTop || 0;
      const atBottom = !chatLog || chatLog.scrollHeight - chatLog.clientHeight - chatScroll < 65;
      const focused = root.contains(document.activeElement) ? document.activeElement : null;
      const focusKey = focused?.dataset.focusKey;
      const selection = focused && typeof focused.selectionStart === "number" ? [focused.selectionStart, focused.selectionEnd] : null;
      const titleBlock = element("div", "", element("h1", "", "创作者工作台"));
      if (state.page === "overview") titleBlock.append(element("p", "muted", "与大肥鱼协作管理评论、推进回合、准备与发布作品。"));
      header.classList.toggle("intro", state.page === "overview");
      header.replaceChildren(titleBlock, element("div", "cw-tools",
        element("small", "cw-platform", title),
        button("刷新", "quiet", () => void refreshPage()),
        button("关闭工作台", "quiet", close)));
      panel.replaceChildren(({ overview, rounds, works, settings })[state.page]());
      const nextLog = panel.querySelector(".cw-chat-log");
      if (nextLog) nextLog.scrollTop = atBottom ? nextLog.scrollHeight : chatScroll;
      if (focusKey) {
        const target = [...root.querySelectorAll("[data-focus-key]")].find((node) => node.dataset.focusKey === focusKey);
        target?.focus({ preventScroll: true });
        if (selection) target?.setSelectionRange?.(...selection);
      }
    }
    function showPage(page) {
      state.page = page;
      main.scrollTop = 0;
      render();
      if (page === "overview") void loadChat();
      if (page === "rounds" && douyin && !state.roundsLoaded) void loadRounds();
      if (page === "settings" && !state.profile) void loadSettings();
    }
    async function refreshPage() {
      const page = state.page;
      if (page === "overview") await Promise.all([loadAccount(), loadCatalog(), loadChat(), loadPublications()]);
      if (page === "rounds") await (douyin ? loadRounds() : loadBiliComments(state.workFilter));
      if (page === "works") await Promise.all([loadCatalog(), loadPublications()]);
      if (page === "settings") await Promise.all([loadAccount(), loadSettings()]);
    }
    async function loadAccount() {
      await run("account", async () => {
        state.account = await (douyin ? request(loginURL) : bili("status"));
      });
    }
    function workRecord(item) {
      const id = String(item.id);
      if (douyin && (item.visibility !== "公开" || item.review_status !== "not_reviewing" || !/^\d+$/.test(id))) return null;
      if (!douyin && !/^BV[A-Za-z0-9]{10}$/.test(id)) return null;
      const media = douyin ? appURL + "/media/" : appURL + "/workbench/media/";
      return {
        id, title: item.title || "未命名作品", desc: item.description ?? item.text ?? "", published: item.published_at ?? item.published,
        cover: douyin ? item.cover_url : media + id + "/cover",
        url: douyin ? "https://www.douyin.com/" + (item.media_type === "images" ? "note/" : "video/") + id : "https://www.bilibili.com/video/" + id + "/",
        video: douyin ? item.media_type === "video" ? media + id : "" : media + id + "/video",
        summary: item.visual_summary || item.image_summary || "", cached: item.visual_complete || item.image_complete
      };
    }
    async function loadCatalog(sync = false) {
      return run("works", async () => {
        let items;
        if (douyin) {
          if (sync) {
            const seen = new Set();
            let refresh = true;
            for (;;) {
              const result = await sendJSON("/api/local/apps/observation", { app_id: app, connection_id: "web-page-text", content_id: "account-works", field: "account_works", limit: 20, refresh });
              if (result.complete) break;
              const cursor = result.next_cursor || JSON.stringify((result.chunks || []).map((item) => item.source_id));
              if (!cursor || seen.has(cursor) || !result.chunks?.length) throw new Error("作品同步停在当前页，请检查账号与授权。");
              seen.add(cursor);
              refresh = false;
            }
          }
          const catalog = await request(appURL + "/works");
          items = catalog.works ?? [];
          state.workComplete = catalog.coverage?.state === "complete";
        } else {
          if (!connected()) return;
          state.workComplete = false;
          const found = new Map();
          for (let page = 1; ; page++) {
            const result = await bili("works", { kind: "video", page, page_size: 50 });
            const size = found.size;
            for (const item of result.items || []) found.set(item.id, item);
            if (!result.has_more) { state.workComplete = true; break; }
            if (found.size === size) throw new Error("B 站未返回下一页公开作品。");
          }
          items = [...found.values()];
        }
        state.works = items.map(workRecord).filter(Boolean).sort((a, b) => (timestamp(b.published) || 0) - (timestamp(a.published) || 0));
        state.workLoaded = true;
        if (!currentWork()) state.workID = state.works[0]?.id ?? "";
      });
    }
    async function loadPublications() {
      await run("publication-list", async () => {
        const result = await request(publicationsURL + "?app_id=" + app + "&limit=100");
        state.publications = result.tasks?.items ?? [];
        state.targets = (result.targets || []).filter((item) => item.app_id === app);
        state.publicationTotalKnown = !result.tasks?.has_more;
      });
    }
    let chatTimer;
    async function loadChat(older = false) {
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
      await loadChat();
    }
    function overview() {
      const strip = element("div", "cw-panel cw-strip",
        element("div", "", element("strong", "", "应用内角色：大肥鱼"), element("small", "", "创作协作 · 评论互动 · 发布协助")),
        element("div", "", element("strong", "", "工作站与应用设定"), element("small", "", title + " · 应用内角色优先")),
        element("div", "cw-strip-connection", connection()));
      const openRounds = state.groups.filter((group) => roundState(group) === "pending").length;
      const draftCount = state.publications.filter((job) => job.state === "draft").length;
      for (const [label, count] of [
        ["公开作品", state.workLoaded ? state.works.length + (state.workComplete ? "" : "+") : "—"],
        ["待处理回合", state.roundsLoaded ? openRounds : "—"],
        ["待发布草稿", state.publicationTotalKnown ? draftCount : "—"]
      ]) strip.append(element("div", "cw-stat", element("span", "", label), element("b", "", String(count))));
      const avatar = element("img", "cw-avatar");
      avatar.src = "/assets/whale-girl-cutout.webp";
      avatar.alt = "";
      const log = element("div", "cw-chat-log");
      log.setAttribute("aria-label", "应用内聊天记录");
      if (state.chatCursor) log.append(button("查看更早的聊天", "quiet", () => void loadChat(true)));
      for (const item of state.chat) {
        const sender = item.role === "user" ? "你" : "大肥鱼";
        const bubble = element("article", "cw-message " + item.role, element("small", "", sender),
          element("p", "cw-message-body", item.text), element("time", "", prettyTime(item.time)));
        const artifacts = new Set(item.role === "assistant" ? item.text.match(/\bwork-[a-f0-9]{64}\b/g) || [] : []);
        for (const id of artifacts) {
          const reveal = button("打开成品目录", "quiet", async () => {
            try { await sendJSON("/api/local/works/artifact-" + id + "/reveal", {}); }
            catch (reason) { error("chat-history", reason); render(); }
          });
          bubble.append(reveal);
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
        element("div", "cw-chat-head", avatar, element("div", "", element("h2", "", "大肥鱼"), element("p", "muted", "创作协作 · 评论互动 · 发布协助")), connection()),
        log, message("chat-history"), message("chat-send"), composer);
      const activity = element("section", "cw-panel cw-activity",
        element("div", "cw-titleline", element("h3", "", "最近动态"), button("查看全部 ›", "quiet", () => showPage("works"))));
      for (const work of state.works.slice(0, 5)) {
        const row = element("button", "cw-event", cover(work), element("div", "", element("strong", "", work.title),
          element("p", "muted", "公开作品"), element("time", "", prettyTime(work.published))));
        row.type = "button";
        row.addEventListener("click", () => openWork(work.id));
        activity.append(row);
      }
      if (!state.works.length) activity.append(blank(connected() ? "暂无已同步的公开作品。" : "连接账号后显示公开作品。"));
      return element("div", "cw-page", strip, message("account"), element("div", "cw-overview", conversation, activity));
    }

    function roundState(group) {
      if (state.busy.has("round-run") && group === state.manual) return "running";
      const unresolved = group.comments.some((row) => !row.replied && !row.done && !row.omitted);
      if (!unresolved) return "completed";
      return "pending";
    }
    async function loadRounds() {
      const day = state.day;
      await run("rounds", async () => {
        const rows = [];
        const params = new URLSearchParams({ date: day, limit: "1000" });
        for (;;) {
          const page = await request(appURL + "/execution-rounds?" + params);
          rows.push(...(page.rounds || []));
          if (!page.next_before) break;
          if (params.get("before") === page.next_before) throw new Error("通知续读没有前进。");
          params.set("before", page.next_before);
        }
        if (day !== state.day) return;
        state.groups = commentGroups(rows.map((row) => ({
          id: row.notice_id, workID: row.work_id || "", observed: row.observed_at,
          time: row.created_at, reason: row.reason, text: "", done: row.state === "completed",
          eligible: row.reply_eligible, detail: row.detail_status
        })));
        state.roundsLoaded = true;
      });
      if (day !== state.day) void loadRounds();
    }
    async function loadBiliComments(id, manual = false) {
      if (douyin || !connected()) return;
      const selected = id ? state.works.filter((item) => item.id === id) : state.works;
      if (!selected.length) return;
      return run("rounds", async () => {
        const comments = [];
        for (const work of selected) {
          const observed = new Date().toISOString();
          const seen = new Set();
          for (let page = 1; ; page++) {
            const result = await bili("comments", { kind: "video", bvid: work.id, page, page_size: 30 });
            const rows = result.replies || [];
            const size = seen.size;
            for (const row of rows) {
              const id = String(row.rpid_str || row.rpid || "");
              if (!id || seen.has(id) || String(row.mid || row.member?.mid) === String(state.account.mid)) continue;
              seen.add(id);
              const key = work.id + ":" + id;
              const prev = state.freshComments.get(key);
              const mine = (row.replies || []).find((child) => String(child.mid || child.member?.mid) === String(state.account.mid));
              const comment = {
                ...prev, id, workID: work.id, observed: row.first_observed_at || prev?.observed || observed,
                time: row.ctime, author: row.member?.uname || "B 站用户", text: row.content?.message || "",
                liked: prev?.liked || Number(row.action) === 1, replied: prev?.replied || mine?.content?.message || "",
                needsThread: !mine && Number(row.rcount) > (row.replies?.length || 0)
              };
              comments.push(comment);
              state.freshComments.set(key, comment);
            }
            const count = Number(result.page?.count);
            if (rows.length < 30 || Number.isFinite(count) && page * 30 >= count) break;
            if (seen.size === size) break;
          }
        }
        state.groups = commentGroups(comments.filter((row) => dateKey.format(timestamp(row.observed)) === state.day));
        state.roundsLoaded = true;
        if (manual) {
          const pending = comments.filter((row) => !row.replied);
          state.manual = pending.length ? { id: "manual", workID: id, start: Date.now(), end: NaN, comments: pending, manual: true } : null;
          state.expanded = state.manual?.id || "";
          if (!pending.length) error("rounds", "本次读取没有待回复的主评论。");
        }
      });
    }
    async function verifyBiliThread(row) {
      if (!row.needsThread) return;
      for (let page = 1; ; page++) {
        const data = await bili("thread", { kind: "video", bvid: row.workID, root: row.id, page, page_size: 20 });
        const replies = data.replies || [];
        const mine = replies.find((child) => String(child.mid || child.member?.mid) === String(state.account.mid));
        if (mine) { row.replied = mine.content?.message || "已回复"; break; }
        const count = Number(data.page?.count);
        if (replies.length < 20 || Number.isFinite(count) && page * 20 >= count) break;
      }
      row.needsThread = false;
    }
    async function interact(row, action, text = "") {
      if (row.uncertain || action === "reply" && row.replied || action === "like" && row.liked) return;
      if (action === "reply") {
        await verifyBiliThread(row);
        if (row.replied) return;
      }
      const operation = JSON.stringify(["creator-workbench", state.account.mid, row.workID, row.id, action, text]);
      const digest = await crypto.subtle.digest("SHA-256", new TextEncoder().encode(operation));
      const requestID = Array.from(new Uint8Array(digest), (value) => value.toString(16).padStart(2, "0")).join("");
      const result = await bili(action, {
        kind: "video", bvid: row.workID, root: row.id, liked: action === "like", message: text, request_id: requestID
      });
      if (result.state !== "accepted") {
        row.uncertain = true;
        throw new Error(result.error || "平台回执待确认，请在原作品核对。");
      }
      if (action === "like") row.liked = true;
      else row.replied = text;
    }

    async function generateReplies(group) {
      await run("round-run", async () => {
        const byWork = new Map();
        for (const row of group.comments) {
          if (row.uncertain || row.replied || row.draft?.trim() || row.omitted || !row.text.trim()) continue;
          await verifyBiliThread(row);
          if (row.replied) continue;
          if (!byWork.has(row.workID)) byWork.set(row.workID, []);
          byWork.get(row.workID).push(row);
        }
        let count = 0;
        for (const [bvid, rows] of byWork) {
          for (let cursor = 0; cursor < rows.length; cursor += 30) {
            const part = rows.slice(cursor, cursor + 30);
            const result = await sendJSON(appURL + "/workbench/reply-drafts", {
              bvid, comments: part.map((row) => ({ id: row.id, text: row.text }))
            });
            const drafts = new Map((result.items || []).map((row) => [row.id, row.text]));
            for (const row of part) {
              if (drafts.has(row.id)) { row.draft = drafts.get(row.id); count++; }
              else row.omitted = true;
            }
          }
        }
        if (!count) state.roundFeedback = "当前回合没有新增草稿。";
        else state.roundFeedback = "已生成 " + count + " 条回复草稿。";
      });
    }
    async function sendDraftReplies(group) {
      await run("round-run", async () => {
        let accepted = 0;
        const failures = [];
        for (const row of group.comments) {
          if (!row.draft?.trim() || row.replied || row.uncertain) continue;
          try {
            await interact(row, "reply", row.draft.trim());
            if (row.replied) accepted++;
          } catch (reason) {
            failures.push(reason.message);
          }
        }
        state.roundFeedback = "已确认 " + accepted + " 条回复。";
        if (failures.length) throw new Error(failures.length + " 条回复未确认 · " + failures[0]);
      });
    }

    function rounds() {
      const content = element("div", "cw-page");
      const batch = button("一键处理未回复", "primary", () => {
        if (douyin) advanced("interactions");
        else void loadBiliComments(state.workFilter, true);
      });
      batch.disabled = !connected() || state.busy.has("rounds");
      content.append(element("div", "cw-round-tools", element("h3", "", "按作品聚合 · 30 分钟"), batch));
      const day = element("input");
      day.type = "date"; day.value = state.day;
      day.addEventListener("change", () => {
        if (!day.value) return;
        state.day = day.value;
        state.groups = [];
        state.expanded = "";
        if (douyin) void loadRounds();
        else void loadBiliComments(state.workFilter);
      });
      const byWork = select([["", "全部作品"], ...state.works.map((work) => [work.id, work.title])], state.workFilter, (value) => {
        state.workFilter = value; render();
        if (!douyin && value) void loadBiliComments(value);
      });
      const byState = select([["", "全部状态"], ...Object.entries(statusText)], state.statusFilter, (value) => { state.statusFilter = value; render(); });
      content.append(element("div", "cw-round-tools", element("label", "", "作品", byWork),
        element("label", "", "状态", byState), element("label", "", "日期", day),
        button(douyin ? "通知与互动" : "读取评论", "quiet", () => douyin ? advanced("interactions") : void loadBiliComments(state.workFilter))));
      const rows = element("div", "cw-round-list", element("div", "cw-round-head",
        ...["作品", "回合时间", "状态", "互动统计"].map((value) => element("span", "", value))));
      const matches = (group) => (!state.workFilter || group.workID === state.workFilter || group.manual) && (!state.statusFilter || roundState(group) === state.statusFilter);
      const groups = [...(state.manual ? [state.manual] : []), ...state.groups].filter(matches);
      for (const group of groups) {
        const work = state.works.find((item) => item.id === group.workID);
        const expanded = state.expanded === group.id;
        const status = roundState(group);
        const name = work?.title || (group.manual ? "待回复评论" : group.workID ? "作品 " + group.workID : "作品待识别");
        const start = prettyTime(group.start, displayClock);
        const time = group.manual ? "手动处理" : Number.isFinite(group.end) ? start + "–" + prettyTime(group.end, displayClock) : start;
        const row = element("button", "cw-round-row", element("span", "cw-round-work", expanded ? "⌄" : "›", cover(work), element("b", "", name)),
          element("span", "", time), pill(statusText[status], status === "completed" ? "green" : ""), element("span", "", "评论 " + group.comments.length +
          (douyin ? "" : " · 已点赞 " + group.comments.filter((item) => item.liked).length + " · 已回复 " + group.comments.filter((item) => item.replied).length)));
        row.type = "button";
        row.setAttribute("aria-expanded", String(expanded));
        row.addEventListener("click", () => { state.expanded = expanded ? "" : group.id; render(); });
        rows.append(row);
        if (expanded) rows.append(roundDetail(group, work));
      }
      if (!groups.length) rows.append(blank(state.busy.has("rounds") ? "正在读取评论记录…" : "当前范围内没有执行回合。"));
      content.append(message("rounds"), message("round-run"), state.roundFeedback ? element("small", "cw-status", state.roundFeedback) : null, rows);
      return content;
    }
    function roundDetail(group, work) {
      const context = element("section", "cw-timeline", element("h3", "", "回合执行"),
        element("ol", "", element("li", "", work?.cached ? "作品内容 · 已缓存" : "作品内容 · " + (work ? "已匹配" : "待识别")),
          element("li", "", douyin ? "已保存 " + group.comments.length + " 条互动通知" : "点赞 " + group.comments.filter((row) => row.liked).length + " 条"),
          !douyin ? element("li", "", "回复 " + group.comments.filter((row) => row.replied).length + " 条") : null));
      if (work?.summary) context.append(element("p", "muted", work.summary));
      if (group.manual) context.append(button("点赞待处理评论", "", () => void run("round-run", async () => {
        const failures = [];
        for (const row of group.comments) {
          try { await interact(row, "like"); } catch (problem) { failures.push(problem.message); }
        }
        if (failures.length) throw new Error(failures.length + " 条未取得平台确认 · " + failures[0]);
      })));
      if (!douyin) {
        const generate = button("生成回复草稿", "", () => void generateReplies(group));
        const send = button("一键回复", "primary", () => void sendDraftReplies(group));
        generate.disabled = state.busy.has("round-run") || !group.comments.some((row) => !row.replied && !row.uncertain && !row.draft && !row.omitted);
        send.disabled = state.busy.has("round-run") || !group.comments.some((row) => row.draft?.trim() && !row.replied && !row.uncertain);
        context.append(element("div", "cw-tools cw-round-actions", generate, send));
      }
      const comments = element("section", "cw-comments", element("h3", "", douyin ? "已接收互动通知" : "主评论与回复"));
      for (const row of group.comments) {
        const details = element("article", "cw-comment", element("div", "", element("b", "", row.author || (row.eligible ? "可处理评论" : "互动通知")),
          element("time", "", prettyTime(row.time || row.observed, displayClock))),
          element("p", "", row.text || row.reason || "通知内容未随记录保存"));
        if (!douyin && row.replied) details.append(element("p", "cw-message-body", "我 · " + row.replied));
        if (!douyin && !row.uncertain) {
          const actions = element("div", "cw-tools");
          if (!row.liked) actions.append(button("点赞", "quiet", () => void run("round-run", () => interact(row, "like"))));
          if (!row.replied) {
            const input = element("textarea");
            input.rows = 1;
            input.placeholder = "写回复";
            input.setAttribute("aria-label", "回复 " + row.author);
            input.value = row.draft || "";
            input.addEventListener("input", () => {
              row.draft = input.value;
              const batch = context.querySelector(".cw-round-actions .primary");
              if (batch) batch.disabled = !group.comments.some((item) => item.draft?.trim() && !item.replied && !item.uncertain);
            });
            actions.append(input, button("回复", "quiet", () => {
              if (input.value.trim()) void run("round-run", () => interact(row, "reply", input.value.trim()));
            }));
          }
          if (actions.childElementCount) details.append(actions);
        }
        if (row.uncertain) details.append(blank("平台回执待核对"));
        comments.append(details);
      }
      return element("div", "cw-panel cw-round-details", context, comments);
    }

    async function analyzeWork(work) {
      if (!douyin) {
        state.chatDraft = "请读取这条 B 站作品的视频和音频，整理内容以辅助回复评论，并将识别结果保存到应用工作区。" + "\n" + work.url;
        showPage("overview");
        panel.querySelector(".cw-composer textarea")?.focus();
        return;
      }
      await run("recognition", async () => {
        const url = appURL + "/execution-rounds/context?" + new URLSearchParams({ work_id: work.id, limit: "8" });
        const evidence = await request(url);
        const text = (evidence.media_pages || []).map((page) => page.text).filter(Boolean).join("\n");
        if (text) {
          work.summary = text;
          work.cached = evidence.visual_complete;
        } else {
          advanced("browse");
        }
      });
    }
    async function queryMaterials() {
      await run("materials", async () => {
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
        state.materials = items;
      });
    }
    async function saveDraft() {
      await run("draft", async () => {
        if (!state.draftTitle.trim() || !state.material) throw new Error("请填写标题，并选择一个已登记的视频成品。");
        const target = state.targets.find((value) => value.app_id === app);
        if (!target) throw new Error("请先在账号与授权中启用该应用的发布授权。");
        const options = douyin ? { visibility: "public" } : {
          category_id: Number(state.category), tags: state.tags.split(/[,，]/).map((value) => value.trim()).filter(Boolean),
          copyright: Number(state.copyright), source: state.originalSource
        };
        if (!douyin && (!Number.isSafeInteger(options.category_id) || options.category_id <= 0 || !options.tags.length || options.copyright === 2 && !options.source.trim())) {
          throw new Error("请填写 B 站分区编号、标签，以及转载时的作品出处。");
        }
        state.draftJob = await sendJSON(publicationsURL + "/creator-draft", {
          app_id: app, connection_id: target.connection_id, title: state.draftTitle.trim(), body: state.draftBody.trim(),
          artifact_ids: [state.material], platform_options: options
        });
        state.publications = [state.draftJob, ...state.publications.filter((item) => item.job_id !== state.draftJob.job_id)];
      });
    }
    async function publicationAction(job, action) {
      await run("draft", async () => {
        const updated = await sendJSON(publicationsURL, { action, job_id: job.job_id });
        if (state.draftJob?.job_id === job.job_id) state.draftJob = updated;
        state.publications = state.publications.map((item) => item.job_id === job.job_id ? updated : item);
      });
    }
    function editableDraft(key, label, multiline = false) {
      const input = element(multiline ? "textarea" : "input");
      input.value = state[key];
      input.dataset.focusKey = key;
      input.addEventListener("input", () => { state[key] = input.value; state.draftJob = null; });
      return [element("label", "", label, input), input];
    }
    function draftEditor() {
      const form = element("form", "cw-draft");
      const [titleField, titleInput] = editableDraft("draftTitle", "标题");
      const [bodyField] = editableDraft("draftBody", "简介", true);
      titleInput.required = true;
      const materials = select([["", "选择已登记视频"], ...state.materials.map((value) => [value.id, value.display_title || value.name])], state.material, (value) => {
        state.material = value; state.draftJob = null; render();
      });
      const chosen = state.materials.find((item) => item.id === state.material);
      const helper = button("请大肥鱼制作", "quiet", () => {
        state.chatDraft = "请制作一条准备发布到" + title + "的视频，保存到作品大全并登记成品。\n主题：" + state.draftTitle + "\n要求：" + state.draftBody;
        showPage("overview");
        panel.querySelector(".cw-composer textarea")?.focus();
      });
      form.append(element("h3", "", "作品草稿"), titleField, bodyField,
        element("div", "", element("h4", "", "添加素材"), element("div", "cw-tools",
          element("label", "", "视频成品", materials), button("读取作品大全", "quiet", () => void queryMaterials())),
        chosen ? element("small", "", chosen.path) : null, helper));
      if (!douyin) {
        const [categoryField, category] = editableDraft("category", "发布分区编号");
        category.type = "number"; category.min = "1";
        const [tags] = editableDraft("tags", "标签（以逗号分隔）");
        const copyright = select([["1", "原创"], ["2", "转载"]], state.copyright, (value) => {
          state.copyright = value; state.draftJob = null; render();
        });
        form.append(categoryField, tags, element("label", "", "版权", copyright));
        if (state.copyright === "2") form.append(editableDraft("originalSource", "转载出处")[0]);
      }
      const save = button("保存草稿", "", null);
      save.type = "submit";
      const publish = button("发布作品", "primary", () => {
        const job = state.draftJob;
        if (job?.available_actions?.includes("submit")) void publicationAction(job, "submit");
      });
      publish.disabled = !state.draftJob?.available_actions?.includes("submit") || state.busy.has("draft");
      save.disabled = state.busy.has("draft");
      form.addEventListener("input", () => { publish.disabled = true; });
      form.addEventListener("submit", (event) => { event.preventDefault(); void saveDraft(); });
      form.append(message("materials"), message("draft"),
        state.draftJob ? element("small", "", publicationLabel(state.draftJob)) : null,
        element("div", "cw-tools cw-draft-actions", save, publish));
      return form;
    }
    function publicationLabel(job) {
      return ({
        draft: "草稿已保存", local_draft: "本机草稿", submitting: "正在提交", published: "已发布",
        completed: "已完成", cancelled: "已取消", submitting_unknown: "平台回执待核对"
      })[job.state] || job.diagnostic || job.state;
    }
    function queue() {
      const list = element("div", "cw-queue", element("h3", "", "制作与发布"));
      for (const job of state.publications) {
        const row = element("div", "cw-comment", element("strong", "", publicationLabel(job)),
          element("time", "", prettyTime(job.updated_at)));
        const actions = element("div", "cw-tools");
        const labels = { status: "查看状态", submit: "发布", resume: "继续发布", cancel: "取消" };
        for (const action of job.available_actions || []) {
          if (labels[action]) actions.append(button(labels[action], action === "submit" ? "primary" : "quiet", () => void publicationAction(job, action)));
        }
        row.append(actions); list.append(row);
      }
      if (!state.publications.length) list.append(blank("还没有发布任务。"));
      return list;
    }
    function works() {
      const content = element("div", "cw-page");
      const bar = element("div", "cw-work-bar");
      const tabs = element("div", "cw-tools");
      for (const [id, label] of [["public", "公开作品"], ["drafts", "制作与发布"]]) {
        const tab = element("button", "cw-tab", label);
        tab.type = "button"; tab.setAttribute("aria-pressed", String(state.workTab === id));
        tab.addEventListener("click", () => { state.workTab = id; render(); });
        tabs.append(tab);
      }
      const search = element("input");
      search.type = "search"; search.placeholder = "搜索作品";
      search.setAttribute("aria-label", "搜索作品");
      search.dataset.focusKey = "work-search";
      search.value = state.query;
      search.addEventListener("input", () => { state.query = search.value; render(); });
      const newWork = button("新建作品", "primary", () => {
        state.draftTitle = state.draftBody = state.material = ""; state.draftJob = null;
        render();
        panel.querySelector("[data-focus-key=draftTitle]")?.focus();
      }, "plus");
      bar.append(tabs, element("div", "cw-tools", search, newWork));
      const filtered = state.works.filter((item) => (item.title + " " + item.desc).toLocaleLowerCase().includes(state.query.toLocaleLowerCase().trim()));
      const label = state.workComplete ? "共 " + state.works.length + " 个公开作品" : "已读取 " + state.works.length + " 个公开作品";
      const side = element("section", "", element("div", "cw-titleline", element("small", "", label),
        button(douyin ? "同步作品" : "刷新作品", "quiet", () => void loadCatalog(douyin))));
      const list = element("div", "cw-work-list");
      for (const work of filtered) {
        const row = element("button", "cw-work-row", cover(work), element("span", "",
          element("strong", "", work.title), element("br"), element("small", "", prettyTime(work.published))));
        row.type = "button";
        row.setAttribute("aria-pressed", String(work.id === state.workID));
        row.addEventListener("click", () => openWork(work.id));
        list.append(row);
      }
      if (!filtered.length) list.append(blank(state.busy.has("works") ? "正在同步公开作品…" : "没有匹配的公开作品。"));
      side.append(message("works"), list);
      const middle = element("section", "");
      const work = currentWork();
      if (state.workTab === "drafts") middle.append(queue());
      else if (work) {
        middle.append(element("h2", "", work.title));
        const frame = element("div", "cw-preview");
        if (work.video) {
          const player = element("video");
          player.controls = true; player.preload = "none";
          if (work.cover?.startsWith("/api/local/")) player.poster = work.cover;
          player.src = work.video;
          player.addEventListener("error", () => {
            frame.replaceChildren(blank("当前视频无法内嵌播放，可打开原作品查看。"));
          });
          frame.append(player);
        } else frame.append(cover(work));
        const recognition = element("div", "cw-recognition", element("div", "cw-titleline",
          pill(work.cached ? "✓ 识别已缓存" : "识别记录", work.cached ? "green" : "neutral"),
          work.cached ? null : button(douyin ? "读取识别记录" : "请大肥鱼识别", "quiet", () => void analyzeWork(work))));
        if (work.summary) recognition.append(element("details", "", element("summary", "", "查看识别记录"), element("p", "", work.summary)));
        if (work.desc) recognition.append(element("p", "muted", work.desc));
        middle.append(frame, recognition, collectionLink(work), message("recognition"));
      } else middle.append(element("h3", "", "作品预览"), blank("选择一个公开作品查看。"));
      const draft = element("section", "cw-draft-column", draftEditor());
      content.append(bar, message("publication-list"), element("div", "cw-works", side, middle, draft));
      return content;
    }

    async function loadSettings() {
      await run("settings", async () => {
        const [profile, persona, model] = await Promise.all([
          request(appURL + "/persona"), request("/api/persona-document"),
          request("/api/local/model").catch(() => ({}))
        ]);
        state.profile = profile;
        state.global = persona.content || "";
        state.model = model.model || "";
        if (state.settingsDraft == null) state.settingsDraft = profile.persona || "";
      });
    }
    async function saveSettings(likes) {
      await run("settings-save", async () => {
        if (!state.profile) throw new Error("请先读取角色设定。");
        state.profile = await sendJSON(appURL + "/persona", { revision: state.profile.revision, persona: state.settingsDraft || "" }, "PUT");
        if (douyin && state.account && likes !== !!state.account.auto_comment_likes_enabled) {
          try {
            state.account = await sendJSON(loginURL, { action: "set_auto_comment_likes", revision: state.account.revision, allow_auto_comment_likes: likes });
          } catch (reason) {
            await loadAccount();
            throw new Error("角色设定已保存。自动点赞设置未保存：" + reason.message);
          }
        }
        state.settingsSaved = true;
      });
    }
    function field(label, value) {
      return element("div", "cw-field", element("span", "", label), value);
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
      appRole.rows = 5; appRole.dataset.focusKey = "app-role";
      appRole.maxLength = 4000;
      appRole.setAttribute("aria-label", "应用内角色设定");
      appRole.value = state.settingsDraft || "";
      appRole.disabled = !state.profile;
      const count = element("small", "", Array.from(appRole.value).length + " / 4000");
      appRole.addEventListener("input", () => {
        state.settingsDraft = appRole.value;
        state.settingsSaved = false;
        count.textContent = Array.from(appRole.value).length + " / 4000";
      });
      const [likes, likeControl] = toggle(!!state.account?.auto_comment_likes_enabled, !douyin || !connected(),
        douyin ? "按已授权的评论范围自动点赞。" : "可在执行回合里批量点赞。", "评论自动点赞");
      const [replies] = toggle(false, true, "自动回复服务尚未接入。", "评论自动回复");
      const save = button("保存设置", "primary");
      save.type = "submit";
      save.disabled = !state.profile || state.busy.has("settings-save");
      form.addEventListener("submit", (event) => { event.preventDefault(); void saveSettings(likeControl.checked); });
      const shared = element("details", "readonly", element("summary", "", state.global ? "查看主角色 Markdown" : "未读取工作站角色设定"),
        element("p", "", state.global));
      form.append(element("h3", "", "角色设定"), element("p", "muted", "工作站设定 + 应用设定 · 应用角色优先"),
        field("工作站角色设定", shared), field("应用内角色设定", element("div", "", appRole, count)),
        field("工作站模型", element("div", "readonly", state.model ? "沿用工作站配置 · " + state.model : "沿用工作站配置")),
        element("hr"), element("h3", "", "评论互动"),
        field("评论自动点赞", likes), field("评论自动回复", replies),
        field("互动窗口", element("div", "readonly", "同一作品 · 按收件时间每 30 分钟聚合")),
        field("自动回复范围", element("div", "readonly", "主评论、对自己评论的直接回复")),
        element("hr"),
        element("div", "cw-tools", save, state.settingsSaved ? pill("✓ 已保存", "green") : null),
        message("settings"), message("settings-save"), message("account"));
      const preview = element("aside", "cw-panel cw-persona-preview",
        element("h3", "cw-side-heading", "当前生效的角色顺序"),
        element("ol", "", element("li", "", element("b", "", "应用内角色设定（优先）"), element("p", "", state.profile?.persona?.slice(0, 200) || "沿用工作站角色。")),
          element("li", "", element("b", "", "工作站角色设定"), element("p", "", state.global.split("\n").find((line) => line.trim() && !line.startsWith("#"))?.slice(0, 150) || "主角色 Markdown"))),
        element("div", "cw-side-heading", "账号与授权"), connection(),
        element("div", "cw-account-tools",
          button(title + "账号", "", () => advanced("account")),
          button("发布授权", "", () => advanced("publications"))));
      return element("div", "cw-page", intro, element("div", "cw-settings", form, preview));
    }

    render();
    void loadAccount().then(() => {
      void loadCatalog();
      if (douyin && state.account?.notice_account) void loadRounds();
    });
    void loadChat();
    void loadPublications();
    return { refresh: refreshPage };
  };
})();
