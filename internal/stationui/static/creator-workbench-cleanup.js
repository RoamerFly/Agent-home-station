(() => {
  "use strict";

  window.createCreatorWorkbenchCleanup = function ({ standalone = false, bili, getContext, loadWorks, getHistory, getJob, changeJob, onDeleted, ui }) {
    const { element, button } = ui;
    const confirmTitle = element("h2", "", "确认空间清理");
    confirmTitle.id = "cw-cleanup-confirm-title";
    const confirmText = element("p");
    confirmText.id = "cw-cleanup-confirm-text";
    const cancelConfirm = button("取消", "", () => confirmation.close("cancel"));
    cancelConfirm.autofocus = true;
    const approve = button("", "primary", () => confirmation.close("approve"));
    const confirmation = element("dialog", "cw-cleanup cw-cleanup-confirm", confirmTitle, confirmText,
      element("footer", "cw-tools cw-cleanup-footer", cancelConfirm, approve));
    confirmation.setAttribute("aria-labelledby", confirmTitle.id);
    confirmation.setAttribute("aria-describedby", confirmText.id);

    function confirmAction(text, label) {
      if (confirmation.open) return Promise.resolve(false);
      confirmText.textContent = text;
      approve.textContent = label;
      confirmation.returnValue = "";
      return new Promise((resolve) => {
        confirmation.addEventListener("close", () => resolve(confirmation.returnValue === "approve"), { once: true });
        confirmation.showModal();
      });
    }

    const pageSize = 20;
    const relationBatchSize = 5;
    const readInterval = 3200;
    const validID = (id) => /^[1-9]\d*$/.test(id);
    const commentID = (row) => String(row?.rpid_str || row?.rpid || "");
    const byID = new Map();
    const relationships = new Map();
    const seenComments = new Set();
    const select = element("select");
    select.setAttribute("aria-label", "检索作品");
    const uid = element("input");
    uid.type = "text";
    uid.inputMode = "numeric";
    uid.maxLength = 20;
    uid.placeholder = "留空则检索对方拉黑";
    uid.setAttribute("aria-label", "要清理的评论作者 UID");
    const title = element("h2", "", "空间清理");
    title.id = "cw-cleanup-title";
    const status = element("p", "cw-cleanup-status");
    status.setAttribute("role", "status");
    const catalogStatus = element("p", "cw-cleanup-status");
    catalogStatus.setAttribute("role", "status");
    const retryWorks = button(standalone ? "刷新作品" : "重试读取作品", "quiet", () => void loadWorks());
    const list = element("div", "cw-cleanup-results");
    list.setAttribute("aria-label", "待清理评论");
    let viewer = "";
    let works = null;
    let pending = [];
    let workReview = null;
    let lastReadAt = 0;
    const finishedWorks = new Set();
    let workCount = 0;
    let closedPages = 0;
    let missingAuthors = 0;
    let busy = false;
    let stop = false;
    let note = "";
    let lookupUID = "";
    let historyViewer = null;
    let loadingHistory = false;
    let historyOffset = 0;
    let historyRevision = 0;
    const history = new Map();
    const blockOption = element("input");
    blockOption.type = "checkbox";
    blockOption.checked = !standalone;
    let job = null;
    let jobAccount = "";
    let jobPending = false;
    let jobRevision = 0;
    let jobTimer;
    let settingsVisible = false;
    let jobError = "";
    const jobStatus = element("p", "cw-cleanup-status");
    jobStatus.setAttribute("role", "status");
    const settingsJobStatus = element("p", "cw-cleanup-status");
    const jobAuthors = element("ul");
    jobAuthors.setAttribute("aria-label", "本次清理作者");
    const pauseJob = button("暂停任务", "", () => void jobCommand("pause"));
    const resumeJob = button("继续任务", "primary", async () => {
      const selected = job;
      if (standalone && !(await confirmAction("将重新读取原范围的 " + selected.total_works + " 部作品并继续清理" +
        (selected.uid ? " UID " + selected.uid + " 的评论。" : "仍拉黑你的作者的评论。") +
        (selected.block_after ? "复核后回拉黑符合条件的作者。" : "") + "删除无法撤销。", "确认继续"))) return;
      if (selected?.id === job?.id) await jobCommand("resume");
    });
    const cancelJob = button("中断任务", "quiet", async () => {
      const selected = job;
      if (await confirmAction("停止后续清理和回拉黑，已核实作者与处理结果会保留。", "确认中断")) {
        if (selected?.id === job?.id) await jobCommand("cancel");
      }
    });
    const jobPanel = element("div", "cw-cleanup-log", jobStatus, jobAuthors,
      element("div", "cw-tools", pauseJob, resumeJob, cancelJob));
    jobPanel.hidden = true;
    const blockLabel = element("label", "cw-tools", blockOption, "一键清理后拉黑已删除评论的作者");
    const logStatus = element("small");
    logStatus.setAttribute("role", "status");
    const log = element("ul");
    log.setAttribute("aria-label", "历史清理用户");
    const moreLog = button("更多记录", "quiet", () => void readHistory(true));
    moreLog.hidden = true;
    moreLog.dataset.focusKey = "space-cleanup-history-more";
    const refreshLog = button("刷新记录", "quiet", () => void readHistory(false));
    refreshLog.dataset.focusKey = "space-cleanup-history-refresh";
    const reviewDialog = standalone ? element("dialog", "cw-cleanup") : null;
    const reviewButton = standalone ? button("待核对的清理记录", "quiet", () => {
      const {viewer, revision} = getContext();
      if (!viewer) return;
      const current = () => reviewDialog.open && getContext().viewer === viewer && getContext().revision === revision;
      const results = element("div", "cw-cleanup-results");
      const status = element("small", "cw-cleanup-status");
      status.setAttribute("role", "status");
      const footer = element("footer", "cw-tools cw-cleanup-footer");
      const saved = () => !Array.from(results.querySelectorAll("input")).some(field => field.value !== field.defaultValue)
        || window.confirm("有尚未保存的本机备注，放弃修改吗？");
      const close = button("关闭", "quiet", () => { if (saved()) reviewDialog.close(); });
      reviewDialog.setAttribute("aria-label", "待核对的清理记录");
      reviewDialog.oncancel = event => { if (!saved()) event.preventDefault(); };
      reviewDialog.replaceChildren(element("header", "cw-titleline", element("h2", "", "待核对的清理记录"), close),
        element("small", "", "这里列出本机尚未核实的删除和拉黑操作。联网核对只查询当前状态，无法证明原操作是否成功。备注保存在本机，不会重试或改变回执。"),
        status, results, footer);
      reviewDialog.showModal();
      const pageSize = 10;
      function rowView(row) {
        const note = element("input");
        note.placeholder = "本机备注";
        note.setAttribute("aria-label", "评论 " + row.target + " 的本机备注");
        note.value = note.defaultValue = row.note;
        const observed = element("small");
        const feedback = element("small", "cw-cleanup-status");
        feedback.setAttribute("role", "status");
        const inspect = button("联网核对", "quiet", () => void act("inspect"));
        const save = button("保存备注", "quiet", () => void act("note"));
        function display() {
          observed.textContent = row.checked ? new Date(row.checked).toLocaleString() + " · " + row.observed : "尚未联网核对";
        }
        async function act(action) {
          if (!current() || inspect.disabled) return;
          inspect.disabled = save.disabled = note.disabled = true;
          feedback.textContent = action === "inspect" ? "正在查询 B 站…" : "正在保存…";
          try {
            const result = await bili(action, {account_mid:viewer, id:row.id, proof:row.proof,
              note:action === "note" ? note.value : undefined});
            if (!current() || !results.contains(feedback)) return;
            if (String(result.account_mid) !== viewer || result.item?.id !== row.id) throw Error("清理记录已变化，请重新打开。");
            row = result.item;
            if (action === "note") note.value = note.defaultValue = row.note;
            display();
            feedback.textContent = action === "note" ? "备注已保存" : "";
          } catch (e) { feedback.textContent = e.message; }
          finally { inspect.disabled = save.disabled = note.disabled = false; }
        }
        display();
        return element("div", "cw-cleanup-row", inspect, element("div", "",
          element("strong", "", (row.block ? "拉黑用户" : "删除评论") + " · " + (row.name || "名称未知") + " · UID " + row.uid),
          element("small", "", row.bvid + " · 主评论 " + row.root + " · 目标 " + row.target),
          element("small", "", new Date(row.at).toLocaleString() + (row.state === "accepted" ? " · 已受理，移除待核实" : " · 未收到明确回执")),
          observed, element("div", "cw-tools", note, save), feedback));
      }
      async function page(offset) {
        if (!current() || !saved()) return;
        status.textContent = "正在读取本机清理记录…";
        results.replaceChildren();
        footer.replaceChildren();
        try {
          const data = await bili("pending", {account_mid:viewer, offset, page_size:pageSize});
          if (!current() || !reviewDialog.contains(results)) return;
          if (String(data.account_mid) !== viewer) throw Error("账号已变化，请重新打开。");
          results.replaceChildren(...data.items.map(rowView));
          results.scrollTop = 0;
          status.textContent = data.total ? "第 " + (offset + 1) + "–" + data.next + " 条，共 " + data.total + " 条" : "暂无待核对的清理记录。";
          if (offset) footer.append(button("上一页", "quiet", () => void page(Math.max(0, offset - pageSize))));
          if (data.has_more) footer.append(button("下一页", "quiet", () => void page(data.next)));
        } catch (e) {
          status.textContent = e.message;
          footer.append(button("重新读取", "quiet", () => void page(0)));
        }
      }
      reviewDialog.dataset.login = revision;
      void page(0);
    }) : null;
    const openCleanup = button("打开清理工具", "", open);
    openCleanup.dataset.focusKey = "space-cleanup";
    const sectionTitle = element("h3", "", "空间清理");
    sectionTitle.id = "cw-cleanup-settings-title";
    const section = element("section", "cw-panel cw-cleanup-settings",
      element("div", "cw-titleline", sectionTitle, openCleanup), settingsJobStatus,
      element("div", "cw-cleanup-log", element("h4", "", "历史清理用户"),
        logStatus, log, element("div", "cw-tools", refreshLog, moreLog, reviewButton)));
    section.setAttribute("aria-labelledby", sectionTitle.id);

    const start = button("开始检索", "", () => void scan(false));
    const oneClick = button("一键清理", "primary", () => void startJob());
    const resume = button("继续检索", "", () => void scan(true));
    const stopButton = button("停止", "quiet", () => {
      stop = true;
      note = "正在停止，等待当前请求结束…";
      updateControls();
    });
    const remove = button("删除所选评论", "primary", () => void removeSelected());
    const close = button("关闭", "quiet", () => dialog.close());
    const dialog = element("dialog", "cw-cleanup",
      element("header", "cw-titleline", title, close),
      element("small", "", "空间清理仅在手动确认后执行，按执行当时的拉黑关系判断。带楼中楼的主评论需单独确认。"),
      element("div", "cw-tools", element("label", "cw-cleanup-scope", "检索作品", select),
        element("label", "cw-cleanup-scope", "评论作者 UID", uid), start, oneClick, resume, stopButton),
      blockLabel, element("div", "cw-tools cw-cleanup-catalog", catalogStatus, retryWorks), jobPanel, status, list,
      element("footer", "cw-tools cw-cleanup-footer", remove));
    dialog.setAttribute("aria-labelledby", title.id);
    dialog.addEventListener("cancel", (event) => { if (busy) event.preventDefault(); });
    dialog.addEventListener("close", () => scheduleJob());
    const resetFilters = () => {
      reset();
      render();
    };
    select.addEventListener("change", resetFilters);
    uid.addEventListener("input", resetFilters);

    function requireViewer() {
      if (!viewer || getContext().viewer !== viewer) throw new Error("B 站账号已变化，请重新打开空间清理。");
    }

    function reset() {
      byID.clear();
      relationships.clear();
      seenComments.clear();
      pending = [];
      workReview = null;
      finishedWorks.clear();
      workCount = closedPages = 0;
      missingAuthors = 0;
      note = "";
    }

    function syncCatalog(context = getContext()) {
      if (!viewer && context.viewer && dialog.open) viewer = context.viewer;
      if (works !== context.works) {
        works = context.works;
        const selected = select.value;
        const option = (label, value) => {
          const node = element("option", "", label);
          node.value = value;
          return node;
        };
        select.replaceChildren(option("全部公开作品", ""), ...works.map((work) => option(work.title, work.id)));
        if (works.some((work) => work.id === selected)) select.value = selected;
      }
      catalogStatus.textContent = !context.viewer ? context.accountProblem :
        context.viewer !== viewer ? "当前 B 站账号已变化，请重新打开空间清理。" :
        context.loading ? "正在读取公开作品…" :
        context.error ? "公开作品加载失败。" + context.error :
        standalone && !context.loaded ? "请先刷新作品，再检索评论。" : !works.length ? "当前账号没有可清理的公开作品。" : "";
      retryWorks.hidden = !context.viewer || context.viewer !== viewer || context.loading || (!standalone && !context.error && works.length > 0);
      updateControls();
    }

    function open() {
      const context = getContext();
      if (viewer !== context.viewer) {
        reset();
        uid.value = "";
        blockOption.checked = !standalone;
        select.value = "";
      }
      viewer = context.viewer;
      syncCatalog(context);
      render();
      if (!dialog.open) dialog.showModal();
      scheduleJob();
      if (!viewer) return;
      if (!context.loaded && !context.loading && !context.error && !standalone) void loadWorks();
    }

    function showHistory(hasMore) {
      log.replaceChildren(...Array.from(history, ([id, name]) => element("li", "",
        element("strong", "", name || "名称未知"), element("span", "", "UID " + id))));
      moreLog.hidden = !hasMore;
    }

    function syncSettings(visible) {
      if (reviewButton) {
        const context = getContext();
        reviewButton.disabled = !context.viewer;
        if (reviewDialog.open && (!visible || !context.viewer || reviewDialog.dataset.login !== String(context.revision))) {
          reviewDialog.close();
          reviewDialog.replaceChildren();
        }
      }
      const changed = settingsVisible !== visible || jobAccount !== getContext().viewer;
      settingsVisible = visible;
      syncHistory(visible);
      if (changed) scheduleJob();
    }

    const jobPhases = { catalog: "读取公开作品", scan: "读取评论", relations: "核对作者关系", delete: "清理评论", block: "回拉黑" };
    const jobLabels = { running: "后台运行", cooldown: "平台冷却", paused: "已暂停", review: "待核对", completed: "已完成", cancelled: "已中断" };

    function jobActive() {
      return !!job && !["none", "completed", "cancelled"].includes(job.status);
    }

    function jobRunning() {
      return job?.status === "running" || job?.status === "cooldown" || !!job?.finishing;
    }

    function scheduleJob(delay = 300) {
      clearTimeout(jobTimer);
      const account = getContext().viewer;
      if (jobAccount !== account) {
        jobAccount = account;
        jobRevision++;
        job = null;
        jobError = "";
        updateControls();
      }
      if (account && (settingsVisible || dialog.open)) jobTimer = setTimeout(pollJob, delay);
    }

    async function pollJob() {
      if (jobPending) return scheduleJob(3000);
      const revision = jobRevision;
      try {
        const result = await getJob();
        if (revision === jobRevision) acceptJob(result);
      } catch (error) {
        if (revision === jobRevision) jobError = error.message;
      } finally {
        updateControls();
        scheduleJob(3000);
      }
    }

    function acceptJob(result) {
      if (standalone && result.id && result.status === "running" &&
          (result.id !== job?.id || job.status !== "running")) {
        reset();
        render();
        blockOption.checked = false;
      }
      if ((result.deleted || 0) > (job?.deleted || 0)) void readHistory(false);
      job = result;
      jobError = "";
    }

    async function jobCommand(action, fields = {}) {
      if (!jobAccount || jobPending) return;
      const revision = ++jobRevision;
      jobPending = true;
      updateControls();
      try {
        const result = await changeJob({ action, id: job?.id, ...fields, account_mid: jobAccount });
        if (revision === jobRevision) acceptJob(result);
      } catch (error) {
        if (revision === jobRevision) jobError = error.message;
      } finally {
        jobPending = false;
        updateControls();
        scheduleJob();
      }
    }

    async function startJob() {
      if (busy || jobActive() || job?.finishing || jobPending) return;
      const value = uid.value.trim();
      if (value && (!validID(value) || value === viewer)) {
        note = "请输入其他用户的有效 UID。";
        updateControls();
        return;
      }
      const scope = works.filter((work) => !select.value || work.id === select.value);
      if (!scope.length) return;
      const account = viewer;
      const alsoBlock = !value && !select.value && blockOption.checked;
      const target = value ? " UID " + value + " 的评论" : "经 B 站确认由拉黑你的用户发送的评论";
      const blockNotice = alsoBlock ? "全部作品清理并复核后，才会回拉黑已成功删除评论且仍拉黑你的作者。" : "";
      if (!(await confirmAction("将在后台检索 " + scope.length + " 部公开作品，并删除" + target +
          "。带楼中楼的主评论会留待单独核对。删除后无法撤销。" + blockNotice, "确认并开始"))) return;
      if (getContext().viewer === account) {
        await jobCommand("start", { id: crypto.randomUUID(), works: scope.map((work) => work.id), uid: value, block_after: alsoBlock });
      }
    }

    function updateJobControls() {
      const summary = jobLabels[job?.status] ?
        jobLabels[job.status] + " · " + (jobPhases[job.phase] || "") + " · 已读取 " + job.read_works + " / " +
          job.total_works + (standalone ? " 部作品 · 已复核移除 " : " 部作品 · 已受理删除 ") + job.deleted + " 条。" +
          (standalone && job.accepted ? " 另有 " + job.accepted + " 条已受理，待复核。" : "") : "";
      jobPanel.hidden = !summary && !jobError;
      const observed = job?.observed_authors;
      jobStatus.textContent = [summary, observed ? (standalone ? "已检查 " + observed + " 位作者。" : "已保存 " + observed + " 位作者的 UID 和名称（供关系核对）。") : "",
        job?.reason, jobError].filter(Boolean).join(" ");
      settingsJobStatus.textContent = summary;
      jobAuthors.replaceChildren(...(job?.authors || []).map((author) => element("li", "",
        element("strong", "", author.name || "名称未知"),
        element("span", "", "UID " + author.uid + ({
          accepted: " · 已受理拉黑", already_blocked: " · 已在黑名单", skipped: " · 已跳过拉黑"
        }[author.block] || "")))));
      pauseJob.hidden = !["running", "cooldown"].includes(job?.status);
      resumeJob.hidden = !["paused", "review"].includes(job?.status);
      cancelJob.hidden = !jobActive();
      pauseJob.disabled = resumeJob.disabled = cancelJob.disabled = jobPending || !!job?.finishing;
      close.textContent = jobRunning() ? "后台运行" : "关闭";
    }

    function syncHistory(visible) {
      const context = getContext();
      if (historyViewer === context.viewer) {
        if (!historyViewer) logStatus.textContent = context.accountProblem;
        if (visible && historyViewer && !historyOffset && !logStatus.textContent) void readHistory(false);
        return;
      }
      historyViewer = context.viewer;
      historyRevision++;
      loadingHistory = false;
      historyOffset = 0;
      history.clear();
      showHistory(false);
      refreshLog.disabled = moreLog.disabled = !historyViewer;
      logStatus.textContent = historyViewer ? "" : context.accountProblem;
      if (visible && historyViewer) void readHistory(false);
    }

    async function readHistory(append) {
      const account = historyViewer;
      if (loadingHistory || !account || getContext().viewer !== account) return;
      const revision = historyRevision;
      const offset = append ? historyOffset : 0;
      loadingHistory = true;
      refreshLog.disabled = moreLog.disabled = true;
      logStatus.textContent = "正在读取清理记录…";
      try {
        const result = await getHistory(offset);
        if (getContext().viewer !== account || revision !== historyRevision) return;
        if (String(result.account_mid || "") !== account) throw new Error("清理记录所属账号已变化。");
        const records = result.records || [];
        if (!append) history.clear();
        for (const { uid, name } of records) {
          const id = String(uid || "");
          if (validID(id) && !history.has(id)) history.set(id, name);
        }
        historyOffset = offset + records.length;
        showHistory(result.has_more && records.length > 0);
        logStatus.textContent = history.size ? "" : "暂无清理记录。";
      } catch (error) {
        if (revision === historyRevision) logStatus.textContent = error.message;
      } finally {
        if (revision === historyRevision) {
          loadingHistory = false;
          refreshLog.disabled = moreLog.disabled = false;
        }
      }
    }

    function selectedRows() {
      return [...byID.values()].filter((row) => row.selected && !row.outcome);
    }

    function updateControls() {
      const unknown = [...relationships.values()].filter((value) => value === "unknown").length;
      const count = selectedRows().length;
      const deleted = [...byID.values()].filter((row) => row.deleted).length;
      updateJobControls();
      status.textContent = [
        workCount ? "已检索 " + finishedWorks.size + " / " + workCount + " 部作品，已检查 " +
          seenComments.size + " 条评论，匹配 " + byID.size + (standalone ? " 条，已复核移除 " : " 条，已受理删除 ") + deleted + " 条。" : "",
        closedPages ? closedPages + " 个评论区或楼层已关闭。" : "",
        unknown ? unknown + " 个账号的反向拉黑关系无法核实，未清理。" : "",
        missingAuthors ? missingAuthors + " 条评论缺少可核对的作者 UID。" : "",
        note
      ].filter(Boolean).join(" ");
      select.disabled = uid.disabled = busy;
      blockOption.disabled = busy || !!uid.value.trim() || !!select.value;
      blockLabel.title = blockOption.disabled && !busy ? "回拉黑只适用于全部公开作品，避免遗漏其他作品上的评论。" : "";
      const context = getContext();
      const unavailable = !viewer || context.viewer !== viewer || context.loading || !!context.error;
      start.disabled = busy || unavailable || !works?.length || jobRunning();
      oneClick.disabled = busy || unavailable || !works?.length || jobActive() || !!job?.finishing || jobPending;
      retryWorks.disabled = busy || (standalone && jobRunning());
      resume.hidden = !pending.length && !workReview;
      resume.disabled = busy || !viewer || context.viewer !== viewer || jobRunning();
      stopButton.hidden = !busy;
      stopButton.disabled = stop;
      close.disabled = busy;
      remove.disabled = busy || !viewer || context.viewer !== viewer || !count || jobRunning();
      remove.textContent = count ? "删除所选评论（" + count + "）" : "删除所选评论";
    }

    function render() {
      const scroll = list.scrollTop;
      const fragment = document.createDocumentFragment();
      for (const row of byID.values()) {
        const check = element("input");
        check.type = "checkbox";
        check.checked = row.selected;
        check.disabled = busy || !!row.outcome;
        check.setAttribute("aria-label", "选择 " + row.name + " 的评论");
        check.addEventListener("change", () => { row.selected = check.checked; updateControls(); });
        fragment.append(element("label", "cw-cleanup-row", check, element("div", "",
          element("strong", "", row.name + " · UID " + row.author),
          element("p", "", row.text || "此条评论没有可显示的文字。"),
          element("small", "", row.work.title + (row.id === row.root ? " · 主评论" : " · 楼中楼")),
          row.hasChildren ? element("small", "cw-cleanup-warning", "删除主评论会同时移除该楼回复。") : null,
          row.outcome ? element("small", "", row.outcome) : null)));
      }
      list.replaceChildren(fragment);
      list.scrollTop = scroll;
      updateControls();
    }

    async function readForScan(action, fields) {
      const delay = readInterval - (performance.now() - lastReadAt);
      if (lastReadAt && delay > 0) await new Promise((resolve) => setTimeout(resolve, delay));
      if (stop) return null;
      requireViewer();
      try {
        const result = await bili(action, { ...fields, account_mid: viewer });
        requireViewer();
        return result;
      } finally {
        lastReadAt = performance.now();
      }
    }

    function rememberComment(work, row, root, hasChildren) {
      const id = commentID(row);
      const key = work.id + "/" + id;
      if (!validID(id) || seenComments.has(key)) return;
      seenComments.add(key);
      const author = String(row.mid || row.member?.mid || "");
      if (!validID(author)) {
        missingAuthors++;
        return;
      }
      workReview.rows.push({ key, id, root, author, hasChildren, work, proof: row.cleanup_proof,
        name: row.member?.uname || "评论者", text: row.content?.message || "" });
    }

    async function inspect(page) {
      const data = await readForScan(page.root ? "thread" : "comments", {
        kind: "video", bvid: page.work.id, root: page.root, page: page.number, page_size: pageSize,
        ...(page.root ? {} : { sort: "time" })
      });
      if (!data) return null;
      if (data.comments_closed === true) {
        closedPages++;
        return [];
      }
      if (data.thread_warning) throw new Error(data.thread_warning);
      const rows = data.replies ?? [];
      if (!Array.isArray(rows)) throw new Error("B 站返回的评论列表格式无效。");
      const distinct = new Set();
      const fresh = rows.filter((row) => {
        const id = commentID(row);
        return validID(id) && !seenComments.has(page.work.id + "/" + id) && !distinct.has(id) && distinct.add(id);
      });
      const count = Number(data.page?.count ?? NaN);
      const more = rows.length > 0 && (Number.isFinite(count) ? page.number * pageSize < count : rows.length >= pageSize);
      if (more && !fresh.length) throw new Error("B 站评论分页未前进，请稍后继续。");
      const next = [];
      for (const row of fresh) {
        const id = commentID(row);
        const root = page.root || id;
        const inline = Array.isArray(row.replies) ? row.replies : [];
        const childCount = Number(row.rcount) || 0;
        const hasChildren = !page.root && (childCount > 0 || inline.length > 0);
        rememberComment(page.work, row, root, hasChildren);
        if (!hasChildren) continue;
        const inlineIDs = new Set(inline.map(commentID).filter(validID));
        if (childCount > 0 && inlineIDs.size >= childCount) {
          for (const child of inline) rememberComment(page.work, child, root, false);
        } else {
          next.push({ work: page.work, root, number: 1 });
        }
      }
      if (more) next.push({ ...page, number: page.number + 1 });
      return next;
    }

    async function classifyWork() {
      if (!lookupUID) {
        const authors = [...new Set(workReview.rows.map((row) => row.author))];
        const unchecked = authors.filter((author) => author !== viewer && !relationships.has(author));
        for (let from = 0; from < unchecked.length; from += relationBatchSize) {
          const batch = unchecked.slice(from, from + relationBatchSize);
          const result = await readForScan("cleanup-check", { cleanup_authors: batch });
          if (!result) return false;
          for (const id of batch) {
            const relation = result.relations?.[id];
            if (["blocked", "unmarked", "unknown"].includes(relation)) relationships.set(id, relation);
          }
          if (result.warning) throw new Error(result.warning);
          if (batch.some((id) => !relationships.has(id))) throw new Error("B 站未返回完整的关系核对结果。");
        }
      }
      for (const { key, ...row } of workReview.rows) {
        if (lookupUID ? row.author === lookupUID : relationships.get(row.author) === "blocked") {
          byID.set(key, { ...row, byUID: !!lookupUID, selected: !row.hasChildren, requestID: crypto.randomUUID() });
        }
      }
      return true;
    }

    async function scan(continuing) {
      if (busy) return;
      if (!continuing) {
        const value = uid.value.trim();
        if (value && (!validID(value) || value === viewer)) {
          note = "请输入其他用户的有效 UID。";
          updateControls();
          return;
        }
        const scope = works.filter((work) => !select.value || work.id === select.value);
        if (!scope.length) return;
        reset();
        lookupUID = value;
        workCount = scope.length;
        pending = scope.map((work) => ({ work, root: "", number: 1 }));
      }
      busy = true; stop = false; note = "正在检索评论…";
      render();
      let finished = false;
      try {
        while (!stop && (pending.length || workReview)) {
          const page = pending[0];
          if (workReview && page?.work.id !== workReview.work.id) {
            note = "正在核对《" + workReview.work.title + "》的评论者关系…";
            updateControls();
            if (!await classifyWork()) break;
            finishedWorks.add(workReview.work.id);
            workReview = null;
            render();
            continue;
          }
          workReview ||= { work: page.work, rows: [] };
          note = "正在读取《" + page.work.title + "》" + (page.root ? "楼中楼" : "主评论") + "第 " + page.number + " 页…";
          updateControls();
          const next = await inspect(page);
          if (!next) break;
          pending.splice(0, 1, ...next);
        }
        finished = !pending.length && !workReview && !stop;
        note = !finished ? "已停止检索，可继续。" : byID.size ? "检索完成，请核对待删除的评论。" : "检索完成，未匹配到可清理的评论。";
      } catch (error) {
        note = error.message + " 检索进度已保留。";
      } finally {
        busy = false;
        render();
      }
    }

    async function removeSelected() {
      if (busy || jobRunning()) return;
      const rows = selectedRows();
      if (!rows.length) return;
      const wholeThreads = rows.filter((row) => row.hasChildren).length;
      const impact = wholeThreads ? "其中 " + wholeThreads + " 条主评论会同时移除所在楼的回复。" : "";
      if (!(await confirmAction("将删除 " + rows.length + " 条所选评论。" + impact + " 删除后无法撤销。", "确认删除"))) return;
      rows.sort((a, b) => Number(a.id === a.root) - Number(b.id === b.root));
      busy = true; stop = false; note = "正在逐条核对并删除…";
      render();
      try {
        for (const row of rows) {
          if (stop) break;
          requireViewer();
          const out = await bili("delete", {
            kind: "video", bvid: row.work.id, root: row.root, target: row.id, account_mid: viewer,
            cleanup_author: row.author, cleanup_by_uid: row.byUID, cleanup_thread: !!row.hasChildren, request_id: row.requestID, ...(standalone ? { proof: row.proof } : {})
          });
          if (/HTTP (412|429)/.test(out.error || "")) throw new Error(out.error);
          const missing = out.target_unavailable || out.result?.already_deleted;
          row.deleted = !missing && out.state === "accepted";
          row.outcome = row.deleted ? (out.round_warning || "平台已受理删除") : missing ? "评论已不存在，未计入本次删除" :
            out.state === "not_submitted" || out.comments_closed ? out.error || "已跳过" : out.round_warning || "平台回执待核对";
          row.selected = false;
          if (row.deleted || missing) onDeleted(row.work, row.root, row.id);
          render();
          if (standalone && out.state === "unknown") throw new Error(row.outcome);
        }
        note = stop ? "已停止，未处理项仍可选择。" : "本批处理完成，可查看每条结果。";
      } catch (error) {
        note = error.message + " 剩余所选项已保留。";
      } finally {
        busy = false;
        render();
        void readHistory(false);
      }
    }

    return { dialog, confirmation, reviewDialog, section, syncCatalog, syncSettings };
  };
})();
