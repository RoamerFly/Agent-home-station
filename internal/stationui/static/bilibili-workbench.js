/* Workstation-owned Bilibili account: my works and their comment interactions. */
window.createBilibiliWorkbench = function (request, options = {}) {
  const make = (tag, text = "", cls = "") => { const n = document.createElement(tag); n.textContent = text; n.className = cls; return n; };
  const panel = make("section", "", "bili-workbench app-layer");
  const api = body => request("/api/local/apps/bilibili/workbench", { method: "POST", body: JSON.stringify(body) });
  const note = make("p", "正在读取账号状态…", "app-scope-note"); note.setAttribute("role", "status");
  const progress = make("p", "", "app-scope-note"); progress.setAttribute("role", "status");
  let loggedIn = false, mid = "", kind = "video", page = 1, cursors = [""], busy = false, stopped = false;
  let works = [], current = null, comments = [], commentPage = 1;
  let loginID = "", loginTimer = null, refreshing = false;
  const workList = make("div"); const detail = make("div", "", "bili-detail");
  const layout = make("div", "", "bili-layout"); layout.append(workList, detail);
  const button = (text, run) => {
    const b = make("button", text, "button compact secondary"); b.type = "button";
    b.onclick = async () => { b.disabled = true; try { await run(); } catch (e) { note.textContent = e.message; } finally { b.disabled = false; } }; return b;
  };
  const exclusive = async run => {
    if (busy) throw new Error("当前操作尚未返回，可停止后续操作并等待本次结果");
    busy = true; stopped = false; try { await run(); } finally { busy = false; }
  };
  const identity = item => ({ kind: item.kind, bvid: item.bvid || "", dynamic_id: item.dynamic_id || "" });
  const empty = () => { works = []; current = null; comments = []; workList.replaceChildren(); detail.replaceChildren(); progress.textContent = ""; page = 1; cursors = [""]; workNav.replaceChildren(); };
  const showAccount = x => {
    const next = x.logged_in ? String(x.mid) : "";
    if (next !== mid) empty();
    mid = next;
    loggedIn = Boolean(next);
    auth.hidden = loggedIn && !options.accountOnly;
    note.textContent = loggedIn ? `已连接：${x.name} · UID ${mid} · 读取我的作品及作品评论` : "请连接B站账号，再读取我的视频和动态。";
  };
  const auth = make("section", "", "bili-account"); auth.append(make("h4", "B站账号登录"));
  const qrBox = make("div", "", "bili-qr-login"); const qrStatus = make("p", "使用哔哩哔哩 App 扫码，并在手机上确认登录。", "app-scope-note"); qrStatus.setAttribute("role", "status");
  const qrImage = make("img"); qrImage.alt = "B站账号登录二维码"; qrImage.width = 256; qrImage.height = 256; qrImage.hidden = true;
  const clearLogin = () => { clearTimeout(loginTimer); loginTimer = null; loginID = ""; qrImage.hidden = true; };
  const pollLogin = async id => {
    if (id !== loginID) return;
    if (!panel.isConnected) { clearLogin(); return; }
    try {
      const x = await api({ action: "login_poll", login_id: id }); if (id !== loginID) return;
      if (x.state === "logged_in") { clearLogin(); showAccount(x); qrStatus.textContent = "B站登录成功"; if (!options.accountOnly) await loadWorks(true); return; }
      if (x.state === "expired") { clearLogin(); qrStatus.textContent = "二维码已过期，请重新生成"; return; }
      qrStatus.textContent = x.state === "awaiting_confirmation" ? "已扫码，请在哔哩哔哩 App 确认登录" : "等待哔哩哔哩 App 扫码";
    } catch (e) { qrStatus.textContent = e.message; }
    if (id === loginID) loginTimer = setTimeout(() => pollLogin(id), 2500);
  };
  qrBox.append(button("B站扫码登录", () => exclusive(async () => {
    clearLogin(); const x = await api({ action: "login_begin" }); loginID = x.login_id;
    qrImage.src = x.qr_url; qrImage.hidden = false; qrStatus.textContent = "等待哔哩哔哩 App 扫码";
    loginTimer = setTimeout(() => pollLogin(x.login_id), 2500);
  })), button("取消扫码", async () => { const id = loginID; clearLogin(); if (id) await api({ action: "login_cancel", login_id: id }); qrStatus.textContent = "扫码登录已取消"; }), qrImage, qrStatus);
  const manual = make("details"); manual.append(make("summary", "高级：导入B站 Cookie"));
  const cookieLabel = make("label", "B站 Cookie（仅保存在本机，不显示已保存内容）");
  const cookie = make("input"); cookie.type = "password"; cookie.autocomplete = "off"; cookieLabel.append(cookie);
  manual.append(cookieLabel,
    button("校验并连接", async () => { await exclusive(async () => { clearLogin(); showAccount(await api({ action: "login", cookie: cookie.value })); cookie.value = ""; manual.open = false; }); if (loggedIn && !options.accountOnly) await loadWorks(true); }));
  const accountActions = make("div", "", "bili-toolbar");
  accountActions.append(
    button("检查登录", () => exclusive(async () => { showAccount(await api({ action: "status" })); })),
    button("断开账号", () => exclusive(async () => { clearLogin(); showAccount(await api({ action: "logout" })); })));
  auth.append(qrBox, manual, accountActions);
  const tabs = make("div", "", "bili-toolbar");
  const videoTab = button("我的视频", async () => { if (busy) return; if (kind !== "video") { kind = "video"; empty(); } await loadWorks(true); });
  const dynamicTab = button("我的动态", async () => { if (busy) return; if (kind !== "dynamic") { kind = "dynamic"; empty(); } await loadWorks(true); });
  tabs.append(videoTab, dynamicTab, button("刷新作品", () => loadWorks(true)), button("停止后续操作", () => { stopped = true; progress.textContent = "将在本次请求返回后停止后续操作"; }));
  const filterLabel = make("label", "筛选本页作品"); const filter = make("input"); filter.type = "search"; filterLabel.append(filter); filter.oninput = () => renderWorks();
  const pageLabel = make("label", "每页视频数（1–50）"); const size = make("input"); size.type = "number"; size.min = "1"; size.max = "50"; size.value = "20"; pageLabel.append(size);
  const workNav = make("div", "", "bili-toolbar");
  function renderWorks() {
    videoTab.setAttribute("aria-pressed", String(kind === "video")); dynamicTab.setAttribute("aria-pressed", String(kind === "dynamic"));
    pageLabel.hidden = kind !== "video";
    workList.replaceChildren();
    for (const item of works.filter(x => `${x.title} ${x.text}`.toLowerCase().includes(filter.value.toLowerCase()))) {
      const card = make("article", "", "bili-video");
      const date = Number(item.published) > 0 ? new Date(Number(item.published) * 1000).toLocaleString() : "";
      card.append(make("h4", item.title), make("p", `${kind === "video" ? "我的视频" : "我的动态"} · ${date}`, "app-scope-note"), make("p", item.text || ""), button("查看作品评论", () => readComments(item, 1)));
      workList.append(card);
    }
    if (!workList.children.length) workList.append(make("p", "本页没有符合条件的作品。"));
  }
  async function loadWorks(reset = false, nextPage = page) {
    if (!loggedIn) throw new Error("请先连接B站账号");
    await exclusive(async () => {
      const target = reset ? 1 : nextPage;
      const count = Number(size.value); if (kind === "video" && (!Number.isInteger(count) || count < 1 || count > 50)) throw new Error("每页视频数为1至50");
      progress.textContent = `正在读取${kind === "video" ? "我的视频" : "我的动态"}第 ${target} 页…`;
      const data = await api({ action: "works", kind, page: target, page_size: count, cursor: reset ? "" : cursors[target - 1] || "" });
      if (String(data.account_mid) !== mid) { empty(); throw new Error("账号已变化，请重新检查登录"); }
      if (reset) cursors = [""]; page = target; works = data.items || []; current = null; comments = []; detail.replaceChildren(); renderWorks();
      workNav.replaceChildren();
      if (page > 1) workNav.append(button("上一页作品", () => loadWorks(false, page - 1)));
      if (data.has_more) { if (kind === "dynamic") cursors[page] = data.next_cursor; workNav.append(button("下一页作品", () => loadWorks(false, page + 1))); }
      progress.textContent = `第 ${page} 页 · ${works.length} 件作品${data.total !== undefined ? ` · 共 ${data.total} 件` : ""}`;
    });
  }
  async function readComments(item, targetPage) {
    await exclusive(async () => {
      progress.textContent = "正在读取作品主评论…";
      const data = await api({ action: "comments", ...identity(item), page: targetPage, page_size: 20 });
      current = item; commentPage = targetPage; comments = [];
      detail.replaceChildren(make("h4", item.title));
      const link = make("a", "在B站打开作品"); link.href = item.url; link.target = "_blank"; link.rel = "noopener noreferrer"; detail.append(link);
      const toolbar = make("div", "", "bili-toolbar");
      toolbar.append(button("全选评论", () => comments.forEach(x => { x.check.checked = true; })), button("取消选择", () => comments.forEach(x => { x.check.checked = false; })), button("批量点赞评论", () => batch(true)), button("取消评论点赞", () => batch(false)));
      detail.append(make("p", `主评论第 ${commentPage} 页 · 总数 ${data.page?.count || 0}`, "app-scope-note"), toolbar);
      const seen = new Set();
      for (const c of [...(data.top_replies || []), ...(data.replies || [])]) {
        const id = String(c.rpid); if (seen.has(id) || String(c.root) !== "0") continue; seen.add(id);
        const card = make("article", "", "bili-comment"); const label = make("label"); const check = make("input"); check.type = "checkbox";
        label.append(check, document.createTextNode(`${c.member?.uname || "用户"} · ${id}`));
        const result = make("p", "", "app-scope-note"); const record = { root: id, check, result, ids: {} }; comments.push(record);
        const replyLabel = make("label", "回复该主评论"); const text = make("textarea"); text.rows = 2; replyLabel.append(text);
        let replyID = "", previous = "";
        const children = make("div");
        const loadThread = async target => {
          const thread = await api({ action: "thread", ...identity(item), root: id, page: target, page_size: 20 });
          children.replaceChildren(...(thread.replies || []).map(x => make("p", `${x.member?.uname || "用户"}：${x.content?.message || ""}`)));
          if (!children.children.length) children.append(make("p", "暂无楼中楼回复。"));
          const navigation = make("div", "", "bili-toolbar");
          if (target > 1) navigation.append(button("上一页回复", () => exclusive(() => loadThread(target - 1))));
          if (target * Number(thread.page?.size || 20) < Number(thread.page?.count || 0)) navigation.append(button("下一页回复", () => exclusive(() => loadThread(target + 1))));
          children.append(make("small", `楼中楼第 ${target} 页`), navigation);
        };
        card.append(label, make("p", c.content?.message || ""), replyLabel,
          button("发送回复", () => exclusive(async () => {
            if (!text.value.trim()) throw new Error("请填写回复正文");
            if (text.disabled) return;
            if (!replyID || previous !== text.value) { replyID = crypto.randomUUID(); previous = text.value; }
            const r = await api({ action: "reply", ...identity(item), root: id, message: text.value, request_id: replyID });
            result.textContent = r.state === "accepted" ? "平台已接受回复" : r.error || "结果未确认，请查看原操作记录";
            if (r.state === "accepted") text.disabled = true;
          })), button("查看楼中楼", () => exclusive(() => loadThread(1))), result);
        card.append(children); detail.append(card);
      }
      if (!comments.length) detail.append(make("p", "本页没有主评论。"));
      const nav = make("div", "", "bili-toolbar"); if (commentPage > 1) nav.append(button("上一页评论", () => readComments(item, commentPage - 1)));
      if (commentPage * Number(data.page?.size || 20) < Number(data.page?.count || 0)) nav.append(button("下一页评论", () => readComments(item, commentPage + 1)));
      detail.append(nav); progress.textContent = "作品评论已读取";
    });
  }
  async function batch(liked) {
    const rows = comments.filter(x => x.check.checked); if (!current || !rows.length) throw new Error("请选择自己作品下的评论");
    await exclusive(async () => {
      for (const [i, row] of rows.entries()) {
        if (stopped) break; progress.textContent = `正在${liked ? "点赞评论" : "取消评论点赞"} ${i + 1}/${rows.length}`;
        const key = String(liked); row.ids[key] ||= crypto.randomUUID();
        try {
          const r = await api({ action: "like", ...identity(current), root: row.root, liked, request_id: row.ids[key] });
          row.result.textContent = r.state === "accepted" ? (liked ? "平台已接受评论点赞" : "平台已接受取消评论点赞") : r.error || "结果未确认";
          if (r.state === "accepted") delete row.ids[String(!liked)]; else stopped = true;
        } catch (e) { row.result.textContent = e.message; stopped = true; }
      }
      progress.textContent = stopped ? "已停止后续操作，逐项回执保留。" : "评论批量处理结束，请查看逐项回执。";
    });
  }
  panel.append(note, auth);
  if (!options.accountOnly) {
    const filters = make("div", "", "bili-filters");
    filters.append(filterLabel, pageLabel);
    panel.append(tabs, filters, progress, layout, workNav);
  }
  panel.refreshAccount = async () => {
    if (busy || refreshing) return; refreshing = true;
    try { showAccount(await api({ action: "status" })); if (loggedIn && !options.accountOnly) await loadWorks(true); }
    catch (e) { note.textContent = e.message; }
    finally { refreshing = false; }
  };
  void panel.refreshAccount();
  return panel;
};
