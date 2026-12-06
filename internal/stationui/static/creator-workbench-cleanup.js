(() => {
  "use strict";

  window.createCreatorWorkbenchCleanup = function ({ bili, getContext, loadWorks, getHistory, onDeleted, ui }) {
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
    const pendingBlocks = new Map();
    const blockResults = new Map();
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
    const retryWorks = button("重试读取作品", "quiet", () => void loadWorks());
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
    let oneClickRun = false;
    let blockAfterCleanup = false;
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
    const openCleanup = button("打开清理工具", "", open);
    openCleanup.dataset.focusKey = "space-cleanup";
    const sectionTitle = element("h3", "", "空间清理");
    sectionTitle.id = "cw-cleanup-settings-title";
    const section = element("section", "cw-panel cw-cleanup-settings",
      element("div", "cw-titleline", sectionTitle, openCleanup),
      element("div", "cw-cleanup-log", element("h4", "", "历史清理用户"),
        logStatus, log, element("div", "cw-tools", refreshLog, moreLog)));
    section.setAttribute("aria-labelledby", sectionTitle.id);

    const start = button("开始检索", "", () => void scan(false));
    const oneClick = button("一键清理", "primary", () => void scan(false, true));
    const resume = button("继续检索", "", () => {
      if (pending.length || workReview) void scan(true);
      else if (oneClickRun) void removeSelected(true);
    });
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
      blockLabel, element("div", "cw-tools cw-cleanup-catalog", catalogStatus, retryWorks), status, list,
      element("footer", "cw-tools cw-cleanup-footer", remove));
    dialog.setAttribute("aria-labelledby", title.id);
    dialog.addEventListener("cancel", (event) => { if (busy) event.preventDefault(); });
    const resetFilters = () => {
      if (uid.value.trim()) blockOption.checked = false;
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
      oneClickRun = false;
      blockAfterCleanup = false;
      pendingBlocks.clear();
      blockResults.clear();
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
        !works.length ? "当前账号没有可清理的公开作品。" : "";
      retryWorks.hidden = !context.viewer || context.viewer !== viewer || context.loading || (!context.error && works.length > 0);
      updateControls();
    }

    function open() {
      const context = getContext();
      if (viewer !== context.viewer) {
        reset();
        uid.value = "";
        blockOption.checked = false;
        select.value = "";
      }
      viewer = context.viewer;
      syncCatalog(context);
      render();
      if (!dialog.open) dialog.showModal();
      if (!viewer) return;
      if (!context.loaded && !context.loading && !context.error) void loadWorks();
    }

    function showHistory(hasMore) {
      log.replaceChildren(...Array.from(history, ([id, name]) => element("li", "",
        element("strong", "", name || "名称未知"), element("span", "", "UID " + id))));
      moreLog.hidden = !hasMore;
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
      const acceptedBlocks = [...blockResults.values()].filter((value) => value.state === "accepted").length;
      const existingBlocks = [...blockResults.values()].filter((value) => value.state === "already_blocked").length;
      const skippedBlocks = blockResults.size - acceptedBlocks - existingBlocks;
      status.textContent = [
        workCount ? "已检索 " + finishedWorks.size + " / " + workCount + " 部作品，已检查 " +
          seenComments.size + " 条评论，匹配 " + byID.size + " 条，已删除 " + deleted + " 条。" : "",
        closedPages ? closedPages + " 个评论区或楼层已关闭。" : "",
        unknown ? unknown + " 个账号的反向拉黑关系无法核实，未清理。" : "",
        missingAuthors ? missingAuthors + " 条评论缺少可核对的作者 UID。" : "",
        blockAfterCleanup && (pendingBlocks.size || blockResults.size) ?
          "回拉黑：已提交 " + acceptedBlocks + " 人，已在黑名单 " + existingBlocks +
            " 人，已跳过 " + skippedBlocks + " 人，待处理 " + pendingBlocks.size + " 人。" : "",
        note
      ].filter(Boolean).join(" ");
      select.disabled = uid.disabled = busy;
      blockOption.disabled = busy || !!uid.value.trim();
      const context = getContext();
      const unavailable = !viewer || context.viewer !== viewer || context.loading || !!context.error;
      start.disabled = oneClick.disabled = busy || unavailable || !works?.length;
      retryWorks.disabled = busy;
      resume.hidden = !pending.length && !workReview && (!oneClickRun ||
        (!pendingBlocks.size && !selectedRows().some((row) => !row.hasChildren)));
      resume.textContent = oneClickRun ? "继续一键清理" : "继续检索";
      resume.disabled = busy || !viewer || context.viewer !== viewer;
      stopButton.hidden = !busy;
      stopButton.disabled = stop;
      close.disabled = busy;
      remove.disabled = busy || !viewer || context.viewer !== viewer || !count;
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
          row.outcome ? element("small", "", row.outcome) : null,
          row.deleted && blockResults.has(row.author) ? element("small", "", blockResultText(blockResults.get(row.author))) : null)));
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
      workReview.rows.push({ key, id, root, author, hasChildren, work,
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

    async function scan(continuing, deleteOnCompletion = false) {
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
        const target = value ? " UID " + value + " 的评论" : "经 B 站确认由拉黑你的用户发送的评论";
        const alsoBlock = deleteOnCompletion && !value && blockOption.checked;
        const blockNotice = alsoBlock ? "清理结束后，将回拉黑已成功删除评论且仍拉黑你的作者。" : "";
        if (deleteOnCompletion && !(await confirmAction("将检索 " + scope.length + " 部公开作品，并删除" + target +
            "。带楼中楼的主评论会留待单独核对。删除后无法撤销。" + blockNotice, "确认并开始"))) return;
        reset();
        oneClickRun = deleteOnCompletion;
        blockAfterCleanup = alsoBlock;
        if (deleteOnCompletion) blockOption.checked = false;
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
      if (finished && oneClickRun) await removeSelected(true);
    }

    function blockResultText(result) {
      if (result.state === "accepted") return "B 站已受理拉黑";
      if (result.state === "already_blocked") return "已在你的黑名单中";
      return result.reason || "已跳过拉黑";
    }

    async function blockDeletedAuthors() {
      for (const [author, requestID] of pendingBlocks) {
        note = "正在核对并回拉黑已清理的作者…";
        updateControls();
        const result = await readForScan("cleanup-block", { cleanup_author: author, request_id: requestID });
        if (!result) break;
        if (!["accepted", "already_blocked", "skipped"].includes(result.state)) throw new Error("平台拉黑回执待核对。");
        blockResults.set(author, result);
        pendingBlocks.delete(author);
        render();
      }
    }

    async function removeSelected(oneClick = false) {
      if (busy) return;
      const rows = selectedRows().filter((row) => !oneClick || !row.hasChildren);
      if (!rows.length && (!oneClick || !pendingBlocks.size)) {
        if (oneClick) {
          oneClickRun = false;
          note = byID.size ? "一键清理完成，带楼中楼的主评论可单独核对。" : "一键清理完成，未匹配到可清理的评论。";
          render();
        }
        return;
      }
      const wholeThreads = rows.filter((row) => row.hasChildren).length;
      const impact = wholeThreads ? "其中 " + wholeThreads + " 条主评论会同时移除所在楼的回复。" : "";
      if (!oneClick && !(await confirmAction("将删除 " + rows.length + " 条所选评论。" + impact + " 删除后无法撤销。", "确认删除"))) return;
      rows.sort((a, b) => Number(a.id === a.root) - Number(b.id === b.root));
      busy = true; stop = false; note = "正在逐条核对并删除…";
      render();
      try {
        for (const row of rows) {
          if (stop) break;
          requireViewer();
          const out = await bili("delete", {
            kind: "video", bvid: row.work.id, root: row.root, target: row.id, account_mid: viewer,
            cleanup_author: row.author, cleanup_by_uid: row.byUID, cleanup_thread: !!row.hasChildren, request_id: row.requestID
          });
          if (/HTTP (412|429)/.test(out.error || "")) throw new Error(out.error);
          row.deleted = out.state === "accepted";
          row.outcome = row.deleted ? (out.round_warning || "已删除") : out.target_unavailable ? "评论已不存在" :
            out.state === "not_submitted" || out.comments_closed ? out.error || "已跳过" : "平台回执待核对";
          row.selected = false;
          if (row.deleted) {
            if (oneClick && blockAfterCleanup && !row.byUID && !out.result?.already_deleted) {
              pendingBlocks.set(row.author, row.requestID);
            }
            onDeleted(row.work, row.root, row.id);
          }
          render();
        }
        if (oneClick && !stop) {
          await blockDeletedAuthors();
          if (!stop) oneClickRun = false;
        }
        note = stop ? "已停止，未处理项仍可选择。" : oneClick ?
          "一键清理完成，可查看每条结果。" : "本批处理完成，可查看每条结果。";
      } catch (error) {
        note = error.message + (pendingBlocks.size ? " 删除结果及待回拉黑作者已保留，可继续。" : " 剩余所选项已保留。");
      } finally {
        busy = false;
        render();
        void readHistory(false);
      }
    }

    return { dialog, confirmation, section, syncCatalog, syncHistory };
  };
})();
