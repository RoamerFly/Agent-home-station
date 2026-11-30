/* Bilibili workbench controller; supplied request() owns workstation CSRF. */
window.createBilibiliWorkbench = function (request) {
  const panel = document.createElement("section"); panel.className = "bili-workbench app-layer";
  const make = (tag, text = "", cls = "") => { const n = document.createElement(tag); n.textContent = text; n.className = cls; return n; };
  const api = body => request("/api/local/apps/bilibili/workbench", { method: "POST", body: JSON.stringify(body) });
  const note = make("p", "正在读取账号状态…", "app-scope-note"); note.setAttribute("role", "status");
  const auth = make("details"); auth.append(make("summary", "账号连接"));
  const cookieLabel = make("label", "B站 Cookie（仅保存在本机，不显示已保存内容）");
  const cookie = make("input"); cookie.type = "password"; cookie.autocomplete = "off"; cookieLabel.append(cookie);
  const button = (text, run) => { const b = make("button", text, "button compact secondary"); b.type = "button"; b.onclick = async () => { b.disabled = true; try { await run(); } catch (e) { note.textContent = e.message; } finally { b.disabled = false; } }; return b; };
  const showAccount = x => { note.textContent = x.logged_in ? `已连接：${x.name} · UID ${x.mid}` : "尚未连接账号；公开视频可直接读取。点赞和回复需要连接账号。"; };
  auth.append(cookieLabel, button("校验并连接", async () => { showAccount(await api({ action: "login", cookie: cookie.value })); cookie.value = ""; auth.open = false; }), button("检查登录", async () => showAccount(await api({ action: "status" }))), button("断开账号", async () => showAccount(await api({ action: "logout" }))));
  const inputLabel = make("label", "视频 BV号或链接（每行一个）"); const input = make("textarea"); input.rows = 4; inputLabel.append(input);
  const toolbar = make("div", "", "bili-toolbar"); const list = make("div"); const detail = make("div", "", "bili-detail");
  const layout = make("div", "", "bili-layout"); layout.append(list, detail);
  const progress = make("p", "", "app-scope-note"); progress.setAttribute("role", "status");
  const items = new Map(); let stopped = false; let busy = false;
  const selected = () => [...items.values()].filter(x => x.check.checked);
  const readComments = async (item, page = 1) => {
    detail.replaceChildren(make("h4", item.title), make("p", "正在读取评论…"));
    try {
      const data = await api({ action: "comments", bvid: item.bvid, page, page_size: 20 });
      const comments = [...(data.top_replies || []), ...(data.replies || [])]; const seen = new Set();
      detail.replaceChildren(make("h4", item.title));
      const link = make("a", "在B站打开视频"); link.href = `https://www.bilibili.com/video/${item.bvid}/`; link.target = "_blank"; link.rel = "noopener noreferrer"; detail.append(link);
      detail.append(make("p", `第 ${page} 页 · 评论总数 ${data.page?.count || 0}`, "app-scope-note"));
      for (const c of comments) {
        if (seen.has(c.rpid) || String(c.root) !== "0") continue; seen.add(c.rpid);
        const card = make("article", "", "bili-comment");
        card.append(make("strong", `${c.member?.uname || "用户"} · ${c.rpid}`), make("p", c.content?.message || ""));
        const label = make("label", "回复该主评论"); const text = make("textarea"); text.rows = 2; label.append(text);
        const result = make("p", "", "app-scope-note"); let requestID = ""; let previous = "";
        card.append(label, button("发送回复", async () => {
          if (!text.value.trim()) throw new Error("请填写回复正文");
          if (!requestID || previous !== text.value) { requestID = crypto.randomUUID(); previous = text.value; }
          const r = await api({ action: "reply", bvid: item.bvid, root: String(c.rpid), message: text.value, request_id: requestID });
          result.textContent = r.state === "accepted" ? "平台已接受回复" : (r.error || "结果未确认，请查看B站评论区");
          if (r.state === "accepted") text.disabled = true;
        }), result); detail.append(card);
      }
      if (!seen.size) detail.append(make("p", "本页没有主评论。"));
      const nav = make("div", "", "bili-toolbar"); if (page > 1) nav.append(button("上一页", () => readComments(item, page - 1)));
      if (page * Number(data.page?.size || 20) < Number(data.page?.count || 0)) nav.append(button("下一页", () => readComments(item, page + 1)));
      detail.append(nav);
    } catch (e) { detail.replaceChildren(make("p", e.message)); }
  };
  const load = async () => {
    if (busy) return; busy = true; stopped = false;
    try {
      const ids = [...new Set(input.value.match(/BV[0-9A-Za-z]{10}/g) || [])]; if (!ids.length) throw new Error("请填写BV号或视频链接");
      for (const [i, bvid] of ids.entries()) {
        if (stopped) break; progress.textContent = `正在读取 ${i + 1}/${ids.length}`;
        if (items.has(bvid)) continue;
        const row = make("article", "", "bili-video"); const checkLabel = make("label"); const check = make("input"); check.type = "checkbox"; check.checked = true; checkLabel.append(check, document.createTextNode(bvid));
        const result = make("p", "", "app-scope-note"); row.append(checkLabel); list.append(row);
        try { const v = await api({ action: "video", bvid }); const item = { bvid, check, title: v.title, result, ids: {} }; items.set(bvid, item);
          row.append(make("h4", v.title), make("p", `${v.owner?.name || ""} · ${v.duration} 秒 · 播放 ${v.stat?.view || 0} · 点赞 ${v.stat?.like || 0}`, "app-scope-note"), make("p", v.desc || ""), button("查看主评论", () => readComments(item)), result);
        } catch (e) { check.disabled = true; row.append(make("p", e.message)); }
      }
      progress.textContent = stopped ? "已停止，已读取内容保留。" : `已读取 ${items.size} 个视频`;
    } finally { busy = false; }
  };
  const batch = async liked => {
    if (busy) return; const rows = selected(); if (!rows.length) throw new Error("请先选择视频"); busy = true; stopped = false;
    try { for (const [i, item] of rows.entries()) { if (stopped) break; progress.textContent = `正在${liked ? "点赞" : "取消点赞"} ${i + 1}/${rows.length}`;
      const key = String(liked); item.ids[key] ||= crypto.randomUUID();
      try { const r = await api({ action: "like", bvid: item.bvid, liked, request_id: item.ids[key] }); item.result.textContent = r.state === "accepted" ? (liked ? "平台已接受点赞" : "平台已接受取消点赞") : (r.error || "结果未确认"); if (r.state === "accepted") delete item.ids[String(!liked)]; }
      catch (e) { item.result.textContent = e.message; stopped = true; }
    } progress.textContent = stopped ? "已停止后续操作，逐项结果保留。" : "批量处理结束，请查看逐项回执。"; } finally { busy = false; }
  };
  toolbar.append(button("读取视频", load), button("全选", () => items.forEach(x => { x.check.checked = true; })), button("取消选择", () => items.forEach(x => { x.check.checked = false; })), button("批量点赞", () => batch(true)), button("取消点赞", () => batch(false)), button("停止后续操作", () => { stopped = true; }));
  panel.append(note, auth, inputLabel, toolbar, progress, layout);
  api({ action: "status" }).then(showAccount).catch(e => { note.textContent = e.message; });
  return panel;
};
