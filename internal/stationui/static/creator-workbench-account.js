(() => {
  "use strict";

  window.createCreatorWorkbenchAccount = function ({ douyin, standalone, localDouyin, request, send, getAccount, updateAccount, isActive, refreshInteractions, openReceipt, openWorks, back, ui }) {
    const { element, button, pill } = ui;
    const loginURL = "/api/local/apps/douyin/web-login";
    const noticeURL = "/api/local/apps/douyin/web-notice";
    const biliURL = "/api/local/apps/bilibili";
    const grantURL = biliURL + "/publication-authorization";
    const oauthURL = biliURL + "/publication-oauth";
    const bili = (action, fields) => send(biliURL + "/workbench", { action, ...fields });
    const login = element("div", "cw-account-content");
    const publishing = element("div", "cw-account-content");
    const status = element("p", "cw-status");
    status.setAttribute("role", "status");
    const heading = element("div", "cw-titleline", element("div", "", element("h2", "", "账号与授权")),
      button("返回设置", "primary", back));
    const page = element("section", "cw-page cw-account-page", heading,
      element("div", "cw-account-grid",
        element("section", "cw-panel", element("h3", "cw-side-heading", "账号登录"), login),
        element("section", "cw-panel", element("h3", "cw-side-heading", localDouyin ? "作品与评论授权" : "作品发布授权"), publishing)), status);

    let grant = null, qr = null, poll = 0, busy = false, generation = 0;
    let loginNotice = "", authorizeLink = "";
    let grantLogin;
    async function accountAndGrant(value, refresh = false) {
      updateAccount(value, refresh);
      if (!standalone) return;
      if (grantLogin !== value.revision) {
        grantLogin = value.revision;
        grant = null;
        authorizeLink = "";
        keepOpen.delete("bili-grant");
      }
      if (value.logged_in) grant = await request(grantURL);
    }
    const keepOpen = new Set();
    const error = (message = "") => {
      status.textContent = message;
      status.classList.toggle("error", !!message);
    };
    function disclosure(key, title, ...children) {
      const details = element("details", "cw-account-details", element("summary", "", title), ...children);
      details.open = keepOpen.has(key);
      details.addEventListener("toggle", () => {
        if (details.open) keepOpen.add(key);
        else keepOpen.delete(key);
      });
      return details;
    }
    const action = (label, run, kind = "", disabled = false) => {
      const control = button(label, kind, () => void perform(run));
      control.disabled = disabled || busy;
      return control;
    };
    async function perform(run) {
      if (busy) return;
      stopPoll();
      busy = true;
      error();
      for (const control of page.querySelectorAll("button,input,select")) control.disabled = true;
      try {
        await run();
        return true;
      } catch (reason) {
        error(reason.message);
        if (reason.status === 409) {
          try { await refreshState(); } catch { /* Retain the operation error. */ }
        }
        return false;
      } finally {
        busy = false;
        heading.querySelector("button").disabled = false;
        render();
      }
    }
    function stopPoll() {
      clearTimeout(poll);
      generation++;
    }
    function schedulePoll() {
      clearTimeout(poll);
      const account = getAccount();
      if (!localDouyin && isActive() && !busy && (qr || (douyin && account?.attempt_id))) {
        const ticket = generation;
        poll = setTimeout(() => void pollLogin(ticket), 2500);
      }
    }
    async function pollLogin(ticket) {
      if (!isActive() || ticket !== generation || busy) return;
      if (qr && Date.now() >= Date.parse(qr.expires_at)) {
        qr = null;
        loginNotice = "二维码已过期，请重新生成。";
        render();
        return;
      }
      try {
        const value = douyin ? await request(loginURL) : await bili("login_poll", { login_id: qr.login_id });
        if (!isActive() || ticket !== generation || busy) return;
        if (douyin) {
          const previous = getAccount();
          if (value.revision !== previous?.revision || value.signed_in !== previous?.signed_in ||
              value.attempt_id !== previous?.attempt_id) {
            updateAccount(value, !value.attempt_id);
            render();
          }
        } else if (value.state === "logged_in" || value.state === "expired") {
          qr = null;
          loginNotice = value.state === "logged_in" ? "已完成扫码登录。" : "二维码已过期，请重新生成。";
          if (value.state === "logged_in") await accountAndGrant(value, true);
          render();
        } else {
          const next = value.state === "awaiting_confirmation" ? "请在哔哩哔哩 App 确认登录。" : "请用哔哩哔哩 App 扫码。";
          if (loginNotice !== next) {
            loginNotice = next;
            login.querySelector("[data-qr-status]").textContent = next;
          }
        }
      } catch (reason) {
        if (!isActive() || ticket !== generation) return;
        error(reason.message);
      }
      schedulePoll();
    }
    async function refreshState(check = false) {
      if (standalone) {
        const current = await bili("status", {cache_mode: check ? "sync" : "local"});
        await accountAndGrant(current);
        if (!qr) loginNotice = check && current.logged_in ? "账号已验证，可前往「作品与发布」刷新作品。" : "";
        return;
      }
      if (douyin) {
        const login = await request(loginURL);
        updateAccount(login);
      } else {
        if (!qr) loginNotice = "";
        const results = await Promise.allSettled([bili("status", check ? {} : { cache_mode: "local" }), request(grantURL)]);
        if (results[0].status === "fulfilled") {
          const current = results[0].value;
          updateAccount({ ...current, savedOnly: !check });
          if (!qr && check) loginNotice = current.logged_in ? "账号已验证。" : "当前登录无效，请重新扫码。";
          if (!qr && !check && current.login_saved) loginNotice = "已保存旧登录，请点击「刷新账号状态」核对身份。";
        }
        if (results[1].status === "fulfilled") grant = results[1].value;
        const failed = results.find((result) => result.status === "rejected");
        if (failed) throw failed.reason;
      }
    }
    async function douyinAction(action, input = {}) {
      stopPoll();
      const account = await send(loginURL, { action, revision: getAccount().revision, ...input });
      updateAccount(account, true);
    }
    async function authorizeDouyinComments(allowReplies) {
      const account = await send(noticeURL, {
        action: "enable_comment_workbench", revision: getAccount().revision,
        allow_mark_read: true, allow_replies: allowReplies
      });
      updateAccount(account, true);
    }
    function grantSwitch(label, checked, apply, disabled = false) {
      const control = element("input");
      control.type = "checkbox";
      control.checked = Boolean(checked);
      control.disabled = busy || disabled;
      control.addEventListener("change", () => void perform(() => apply(control.checked)));
      return element("label", "cw-switch", control, element("span", "", label));
    }
    let historyResult, receiptPage;
    function rememberReceipts(account, result) {
      if (!isActive() || account.revision !== getAccount()?.revision) return;
      const rows = (result.details || []).sort((a,b) => a.work.localeCompare(b.work) || a.id.localeCompare(b.id));
      receiptPage = { revision: account.revision, rows, index: 0, partial: result.partial_catalog, unreadable: result.unreadable };
      keepOpen.add(douyin ? "douyin-history" : "bili-interactions");
    }
    function receiptControls(item, info) {
      const note = element("input");
      note.placeholder = "本机备注";
      note.setAttribute("aria-label", "评论 " + item.id + " 的本机备注");
      note.value = item.draft ?? item.note ?? "";
      note.addEventListener("input", () => { item.draft = note.value; item.saved = false; });
      const message = element("small", "cw-status", item.saved ? "备注已保存" : "");
      message.setAttribute("role", "status");
      async function update(action) {
        if (receiptPage !== info || !isActive() || getAccount()?.revision !== info.revision) return;
        const saving = action === "note-receipt";
        message.textContent = saving ? "正在保存…" : "正在核对本人作品和原评论…";
        const result = await localDouyin.interact({
          action, revision:info.revision, work_id:item.work, comment_id:item.id, version:item.version,
          note:saving ? note.value : undefined
        });
        if (receiptPage !== info || !isActive() || getAccount()?.revision !== info.revision) return;
        if (item.work !== result.work || item.id !== result.id) throw Error("互动记录已变化，请重新查看。");
        info.rows[info.rows.indexOf(item)] = {...result, saved:saving, draft:saving ? undefined : item.draft};
      }
      return element("div", "cw-account-content",
        item.checked ? element("small", "", new Date(item.checked).toLocaleString() + " · " + item.observation) : null,
        element("div", "cw-tools",
          action(item.checked ? "重新核对" : "联网核对", () => update("inspect-receipt"), "quiet"),
          item.more ? action("继续核对回复", () => update("continue-receipt"), "quiet") : null),
        element("div", "cw-tools", note, action("保存备注", () => update("note-receipt"), "quiet")), message);
    }
    function pendingPanel(account) {
      const info = receiptPage;
      if (!info || info.revision !== account.revision) return null;
      const size = 8, start = info.index * size, total = info.rows.length;
      const panel = element("div", "cw-account-content",
        element("p", "cw-status", total ? "待核对 " + total + " 条。定位只读取本机缓存，不会重发。" : "已读取的记录中没有待核对项。"));
      if (localDouyin && total) panel.append(element("small", "muted", "联网核对只读取当前评论和楼中楼，无法证明原操作是否成功。备注保存在本机，原回执和防重状态保持不变。"));
      if (info.partial) panel.append(element("p", "muted", "仅列出已同步的作品，可继续同步作品后查看。"));
      if (info.unreadable) panel.append(element("p", "cw-status", info.unreadable + " 份作品记录无法读取，未计入本页。"));
      for (const item of info.rows.slice(start, start + size)) {
        const dm = item.id.startsWith("dm:");
        const label = [item.like && "点赞或取消", item.reply && "回复", item.delete && "删除"].filter(Boolean).join("、");
        panel.append(element("div", "cw-account-review",
          element("strong", "", label + "待核对"),
          element("p", "muted", "作品 " + item.work + " · " + (dm ? "弹幕 " : "评论 ") + item.id),
          dm ? element("small", "", "请在执行回合或平台核对弹幕。") :
            action("定位原评论", () => openReceipt(item, info.revision), "quiet"),
          localDouyin && item.version ? receiptControls(item, info) : null));
      }
      if (total > size) panel.append(element("div", "cw-tools",
        action("上一页", () => { info.index--; }, "quiet", !start),
        element("small", "", (info.index + 1) + " / " + Math.ceil(total / size)),
        action("下一页", () => { info.index++; }, "quiet", start + size >= total)));
      return panel;
    }
    function douyinHistory(account) {
      const source = localDouyin ? "独立工作台" : "工作站";
      const allowed = account.works_enabled && account.comments_enabled;
      if (!allowed || historyResult?.revision !== account.revision) historyResult = null;
      const summary = (r, done) => [
        "账号标识 " + r.account,
        (done ? "已合并 " : "可合并 ") + r.changed + " 条评论，保留现有记录 " + r.preserved + " 条，待核对 " + r.pending + " 条。",
        r.unverified ? r.unverified + " 条来源记录缺少有效凭据，已跳过。" : "",
        r.orphans ? r.orphans + " 条回合找不到对应提交任务，已跳过。" : "",
        r.unreadable ? r.unreadable + " 份作品记录无法读取，已跳过。" : "",
        r.partial_catalog ? "作品尚未同步完整，可继续同步作品后再核对。" : ""
      ].filter(Boolean).join("\n");
      const notice = element("p", "cw-status", historyResult?.text || "");
      notice.setAttribute("role", "status");
      return disclosure("douyin-history", "本机互动记录",
        element("p", "muted", allowed
          ? "将" + source + "里当前账号的历史点赞和回复记录合并到本机。保留新版操作，不会发送消息、恢复任务或复制登录资料。"
          : "请先开启本人作品和评论读取，并同步作品。"),
        allowed && localDouyin ? element("p", "muted", "仅核对已同步作品。若用过工作站，请在新版工作站里也核对一次。") : null,
        action("核对历史互动记录", async () => {
          const input = { action: "history", revision: account.revision };
          const url = "/api/local/apps/douyin/workbench/history";
          historyResult = null;
          receiptPage = null;
          const first = await send(url, input);
          if (!isActive() || getAccount()?.revision !== input.revision) return;
          const preview = summary(first, false);
          let text = preview;
          if (first.changed && window.confirm(source + "\n" + preview + "\n\n确认合并到当前 Windows 用户的本机记录？")) {
            const result = await send(url, { ...input, version: first.version, confirm: true });
            if (getAccount()?.revision !== input.revision) return;
            refreshInteractions?.();
            text = summary(result, true) + "\n重新打开作品查看评论状态。";
          }
          historyResult = { revision: input.revision, text };
          keepOpen.add("douyin-history");
        }, "quiet", !allowed), notice,
        allowed && localDouyin ? action("查看待核对记录", async () => {
          receiptPage = null;
          rememberReceipts(account, await localDouyin.interact({action:"pending", revision:account.revision}));
        }, "quiet") : null,
        allowed && localDouyin ? pendingPanel(account) : null);
    }
    function douyinPanels(account) {
      if (!account) {
        login.append(element("p", "muted", "正在读取抖音账号状态。"));
        return;
      }
      const connected = account.state === "saved" && account.available && !account.paused;
      const active = Boolean(account.attempt_id);
      if (localDouyin) {
        login.append(pill(connected ? "已连接" : "未连接", connected ? "green" : "neutral"),
          element("p", "muted", active ? "在专属 Edge 窗口完成登录或验证，保持窗口打开，再回到这里确认。" :
            "使用本工作台专属的浏览器目录。确认登录时会读取本人公开作品。"),
          element("div", "cw-tools",
            active ? action(account.verifying ? "验证完成" : "确认登录并读取公开作品",
              () => douyinAction("confirm", { attempt_id: account.attempt_id }), "primary") :
              action(connected ? "切换账号" : "打开抖音登录", () => douyinAction("begin", { approve_profile: true }), "primary"),
            active ? action("取消登录", () => douyinAction("cancel", { attempt_id: account.attempt_id }), "quiet") : null,
            !active && connected ? action("打开网页验证", () => douyinAction("verify", { approve_profile: true })) : null,
            !active && connected ? action("断开账号", () => douyinAction("disconnect"), "quiet") : null,
            action("刷新账号状态", refreshState, "quiet")));
        if (connected && !active) login.append(douyinHistory(account));
        publishing.append(element("p", "muted", "同步本人公开作品的评论与楼中楼。点赞和发送回复需分别授权。自动点赞和自动回复还需分别确认开启。自动回复会直接公开发送。"),
          connected && !active ? grantSwitch("读取作品评论", account.comments_enabled,
            value => douyinAction("authorize", { allow_comments: value })) : null,
          connected && !active && account.comments_enabled ? grantSwitch("允许点赞和取消点赞", account.likes_enabled,
            value => douyinAction("interactions", {allow_likes:value, allow_replies:account.replies_enabled})) : null,
          connected && !active && account.comments_enabled ? grantSwitch("允许发送已确认的回复", account.replies_enabled,
            value => douyinAction("interactions", {allow_likes:account.likes_enabled, allow_replies:value})) : null,
          connected && !active ? grantSwitch("允许发布作品", account.publish_enabled,
            value => douyinAction("set_publish", { allow_publish: value })) : null,
          connected && !active ? element("p", "muted", "发布需在「制作与发布」逐条确认。关闭后仍可在本机编辑草稿和核对原任务。") : null,
          connected && !active ? disclosure("douyin-notices", "互动通知",
            element("p", "muted", "开启时联网核对本人账号。手动同步和开启自动互动后的定时检查都可能将通知标为已读。关闭后停止自动互动并隐藏本机记录。"),
            grantSwitch("允许同步互动通知并接受可能标为已读", account.notices_enabled,
              value => douyinAction(value ? "notice-enable" : "notice-disable", { allow_mark_read: value }))) : null,
          element("p", "muted", "断开后仍保留本机记录和原浏览器目录。切换账号时使用新目录。"));
        return;
      }
      login.append(pill(connected ? "已连接" : account.paused ? "应用已暂停" : "未连接", connected ? "green" : "neutral"),
        element("p", "muted", active ? (account.signed_in ? "已检测到登录，请保存账号。" : "请在抖音窗口完成登录或网页验证，再回到这里保存。") : "连接抖音账号后，可以开启本人作品读取、评论互动和发布。"),
        element("div", "cw-tools",
          account.paused ? action("启用抖音应用", () => douyinAction("resume"), "primary") : null,
          !account.paused && !active && !connected ? action("打开抖音登录", () => douyinAction("begin", { approve_profile: true }), "primary") : null,
          active ? action("保存登录", () => douyinAction("confirm", { attempt_id: account.attempt_id }), "primary") : null,
          active ? action("取消登录", () => douyinAction("cancel", { attempt_id: account.attempt_id }), "quiet") : null,
          action("刷新账号状态", refreshState, "quiet")));
      if (active) {
        login.append(element("p", "muted", "也可同时授权读取本人公开作品、视频页文字、评论和互动通知。读取通知时抖音可能标为已读。"),
          action("保存登录并授权评论工作台", async () => {
            await douyinAction("confirm", { attempt_id: account.attempt_id });
            keepOpen.add("douyin-comment-workbench");
            try {
              await authorizeDouyinComments(false);
            } catch (reason) {
              reason.message = "登录已保存，互动通知授权尚未完成。" + reason.message;
              throw reason;
            }
          }));
      }
      if (connected && !active) {
        const commentsAuthorized = account.works_enabled && account.comments_enabled && account.notice_bound && account.notice_agent_enabled;
        const replies = element("input");
        replies.type = "checkbox";
        replies.checked = Boolean(account.replies_enabled);
        replies.disabled = busy || replies.checked;
        login.append(disclosure("douyin-comment-workbench", "评论工作台授权",
          element("p", "muted", commentsAuthorized ? "已授权读取本人公开作品、视频页文字、评论和互动通知。"
            : "一次确认即可读取本人公开作品、视频页文字、评论和互动通知。抖音可能将通知标为已读。"),
          commentsAuthorized ? null : element("label", "cw-switch", replies, element("span", "", "同时允许发送评论回复")),
          commentsAuthorized ? null : action("一次授权评论工作台", () => authorizeDouyinComments(replies.checked), "primary")));
        login.append(douyinHistory(account));
        login.append(disclosure("douyin-login", "登录与网页验证",
          element("p", "muted", "抖音网页要求验证时，请在工作台打开的抖音窗口完成。重新登录后可重新选择账号授权。"),
          action("打开抖音登录窗口", () => douyinAction("begin", { approve_profile: true }))));
        login.append(disclosure("douyin-read", "作品与评论授权",
          grantSwitch("读取本人公开作品", account.works_enabled, (value) => douyinAction("set_works", { allow_works: value })),
          grantSwitch("读取视频内容", account.read_enabled, (value) => douyinAction("set_read", { allow_read: value, read_scope: value ? "home_and_videos" : undefined })),
          grantSwitch("作品播放", account.playback_enabled, (value) => douyinAction("set_read", { allow_read: true, allow_playback: value }), !account.read_enabled),
          grantSwitch("视频画面识别", account.visual_enabled, (value) => douyinAction("set_read", { allow_read: true, allow_visual: value }), !account.read_enabled),
          grantSwitch("视频音频识别", account.audio_enabled, (value) => douyinAction("set_read", { allow_read: true, allow_audio: value }), !account.read_enabled),
          grantSwitch("读取作品评论", account.comments_enabled, (value) => douyinAction("set_read", { allow_read: true, allow_comments: value }), !account.read_enabled),
          grantSwitch("点赞评论", account.likes_enabled, (value) => douyinAction("set_interactions", { allow_likes: value })),
          grantSwitch("回复评论", account.replies_enabled, (value) => douyinAction("set_interactions", { allow_replies: value }))));
        login.append(disclosure("douyin-notices", "互动通知",
          element("p", "muted", "开启后使用当前登录账号读取互动通知，抖音可能将通知标为已读。"),
          grantSwitch("允许大肥鱼读取互动通知", account.notice_agent_enabled, async (value) => {
            if (!value) {
              await douyinAction("set_notice_agent", { allow_notice_agent: false });
              return;
            }
            const updated = await send(noticeURL, { action: "enable", revision: account.revision, allow_mark_read: true });
            updateAccount(updated, true);
          })));
      }
      publishing.append(pill(account.publish_enabled ? "已授权" : "未授权", account.publish_enabled ? "green" : "neutral"),
        element("p", "muted", "授权此账号后，可在作品页选择可见范围并发布。"),
        grantSwitch("允许发布作品", account.publish_enabled, (value) => douyinAction("set_publish", { allow_publish: value }), !connected));
    }
    function input(label, type = "text") {
      const control = element("input");
      control.type = type;
      control.autocomplete = "off";
      return [element("label", "cw-account-field", label, control), control];
    }
    function biliPanels(account) {
      const linked = account?.logged_in === true;
      const savedOnly = standalone || account?.savedOnly;
      login.append(pill(linked ? (savedOnly ? "本机已保存" : "已连接") : "未登录", linked ? "green" : "neutral"));
      if (linked) login.append(element("p", "", account.name || "哔哩哔哩账号", account.mid ? " · UID " + account.mid : ""));
      if (qr) {
        const image = element("img", "cw-login-qr");
        image.src = standalone ? "data:image/png;base64," + qr.qr_image : qr.qr_url;
        image.alt = "哔哩哔哩 App 登录二维码";
        image.width = image.height = 192;
        login.append(image);
      }
      const hint = element("p", "muted", loginNotice || (savedOnly && linked
        ? "点击「刷新账号状态」检查登录是否有效。断开账号后，已同步的作品、评论和已保存草稿仍保留在本机。"
        : "使用哔哩哔哩 App 扫码并在手机确认。"));
      hint.dataset.qrStatus = "";
      hint.setAttribute("role", "status");
      login.append(hint, element("div", "cw-tools",
        action(qr ? "刷新二维码" : "扫码登录", async () => {
          stopPoll();
          if (qr) await bili("login_cancel", { login_id: qr.login_id });
          qr = null;
          const pending = await bili("login_begin");
          if (pending.qr_url !== "/api/local/apps/bilibili/workbench/qr/" + pending.login_id ||
            !/^[a-zA-Z0-9-]+$/.test(pending.login_id || "") || !Number.isFinite(Date.parse(pending.expires_at))) {
            throw new Error("登录二维码返回无效，请重新生成。");
          }
          qr = pending;
          loginNotice = "请用哔哩哔哩 App 扫码。";
        }, "primary"),
        qr ? action("取消扫码", async () => {
          stopPoll();
          await bili("login_cancel", { login_id: qr.login_id });
          qr = null;
          loginNotice = "已取消扫码。";
        }, "quiet") : null,
        action("刷新账号状态", () => refreshState(true), "quiet"),
        linked || account?.login_saved ? action("断开账号", async () => {
          stopPoll();
          qr = null;
          await accountAndGrant(await bili("logout"), true);
          loginNotice = "已断开账号。";
        }, "quiet") : null));
      if (linked && account.mid) {
        const explain = standalone
          ? "与配套工作站按 UID 核对本机点赞和回复状态。旧记录请先在工作站的同一账号下同步。"
          : "将旧回合和操作回执中的作品、评论编号和处理状态同步到本机。不会复制登录信息、正文或草稿，也不会启动旧任务。";
        const control = standalone ? action("核对互动记录", async () => {
          receiptPage = null;
          const value = await standalone.interactionSummary();
          rememberReceipts(account, value);
          if (getAccount()?.revision === account.revision) {
            loginNotice = "本机已登记 " + value.targets + " 条评论，其中 " + value.pending + " 条操作结果待核对。";
          }
        }) : action("同步历史互动记录", async () => {
          const mid = String(account.mid);
          const url = biliURL + "/workbench/share-receipts";
          const preview = await send(url, {account_mid: mid});
          if (preview.account_mid !== mid || String(getAccount()?.mid) !== mid || !preview.version) throw Error("请刷新后重新核对账号和互动记录。");
          if (!preview.changes) {
            loginNotice = "已核对，当前账号没有需要补齐的互动记录。";
            return;
          }
          if (!window.confirm("将 UID " + mid + " 的历史互动状态同步到本机独立工作台？\n将新增或补齐 " + preview.changes + " 条评论，其中 " + preview.pending + " 条结果待核对。已有状态会保留，不会重新发送。")) return;
          const value = await send(url, {account_mid: mid, version: preview.version});
          if (value.account_mid !== mid || String(getAccount()?.mid) !== mid || value.added !== preview.changes) throw Error("请重新核对当前账号的同步结果。");
          loginNotice = "已同步，新增或补齐 " + value.added + " 条评论的处理状态。";
        });
        login.append(disclosure("bili-interactions", "本机互动记录", element("p", "muted", explain), control, standalone ? pendingPanel(account) : null));
      }
      const [cookieField, cookie] = input("B 站 Cookie", "password");
      login.append(disclosure("bili-cookie", "导入 Cookie",
        cookieField, action("校验并连接", async () => {
          const value = cookie.value.trim();
          cookie.value = "";
          if (!value) throw new Error("请输入 B 站 Cookie。");
          stopPoll();
          if (qr) await bili("login_cancel", { login_id: qr.login_id });
          qr = null;
          await accountAndGrant(await bili("login", { cookie: value }), true);
          loginNotice = "已连接账号。";
          keepOpen.delete("bili-cookie");
        })));

      if (standalone && !linked) {
        publishing.append(element("p", "muted", "先连接 B 站账号即可在本机保存草稿。公开投稿还需单独授权。"));
        return;
      }
      publishing.append(pill(grant?.enabled ? "已授权" : "未授权", grant?.enabled ? "green" : "neutral"),
        element("p", "muted", standalone ? "发布使用开放平台授权的账号，可能与扫码账号不同。请核对授权账号。未授权也能保存本机草稿。" : "使用 B 站开放平台的授权账号提交稿件。私密验收可保存在本机。"));
      const [idField, clientID] = input("Client ID");
      const [secretField, secret] = input("App Secret", "password");
      const [uriField, redirect] = input("回调地址", "url");
      publishing.append(disclosure("bili-grant", "展开授权设置",
        idField, secretField, uriField,
        action("生成授权链接", async () => {
          const fields = { client_id: clientID.value.trim(), app_secret: secret.value, redirect_uri: redirect.value.trim(), enabled: true };
          secret.value = "";
          if (!fields.client_id || !fields.app_secret || !fields.redirect_uri) throw new Error("请填写开放平台的客户端与回调资料。");
          const result = await send(oauthURL, { action: "begin", revision: grant.revision, ...fields });
          const url = new URL(result.authorize_url);
          if (url.origin !== "https://account.bilibili.com" || url.pathname !== "/pc/account-pc/auth/oauth" ||
            url.username || url.password || url.hash) throw new Error("授权链接无效，请重新生成。");
          authorizeLink = url.href;
        }, "", !grant)));
      if (authorizeLink) {
        const link = element("a", "cw-button", "在浏览器打开 B 站授权");
        link.href = authorizeLink;
        link.target = "_blank";
        link.rel = "noopener noreferrer";
        const [callbackField, callback] = input("浏览器返回的完整回调地址", "url");
        publishing.append(link, callbackField, action("完成授权", async () => {
          const value = callback.value.trim();
          callback.value = "";
          if (!value) throw new Error("请粘贴授权后的回调地址。");
          grant = await send(oauthURL, { action: "complete", callback_url: value });
          authorizeLink = "";
          updateAccount(getAccount(), true);
        }, "primary"));
      }
      if (grant?.refresh_available && !grant.refresh_pending) publishing.append(action("续期授权", async () => {
        grant = await send(oauthURL, { action: "refresh", revision: grant.revision });
        updateAccount(getAccount(), true);
      }));
      if (grant?.enabled) publishing.append(action("停用发布授权", async () => {
        grant = await send(grantURL, { action: "disable", revision: grant.revision });
        updateAccount(getAccount(), true);
      }, "quiet"));
    }
    function render() {
      const account = getAccount();
      if (!account || account.revision !== receiptPage?.revision || (douyin ? !account.comments_enabled || !account.works_enabled : !account.logged_in)) receiptPage = null;
      login.replaceChildren();
      publishing.replaceChildren();
      if (douyin) douyinPanels(account);
      else biliPanels(account);
      if (!standalone && !localDouyin) publishing.append(element("div", "cw-account-review", element("h4", "", "发布验收"),
        element("p", "muted", "从作品大全选择成片，保存草稿并查看提交状态。"),
        button("打开作品与发布", "quiet", openWorks)));
      schedulePoll();
      return page;
    }
    render();
    return { node: page, enter(section) {
      if (section === "douyin-notices" || section === "douyin-login" || section === "douyin-comment-workbench") keepOpen.add(section);
      return perform(refreshState);
    }, leave() { receiptPage = null; stopPoll(); } };
  };
})();
