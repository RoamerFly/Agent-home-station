(() => {
  "use strict";

  const endpoint = "/api/local/publications";
  const names = { douyin: "抖音", bilibili: "哔哩哔哩" };
  const states = { accepted: "平台已受理", published: "已发布", awaiting_receipt: "等待平台回执", failed: "投稿失败", cancelled: "已取消" };
  function el(tag, cls, ...children) {
    const node = document.createElement(tag);
    if (cls) node.className = cls;
    node.append(...children);
    return node;
  }
  function action(label, handler, primary = false) {
    const node = el("button", primary ? "pub-review-primary" : "", label);
    node.type = "button";
    if (handler) node.addEventListener("click", handler);
    return node;
  }
  function select(choices, initial) {
    const input = el("select");
    for (const [value, label] of choices) {
      const option = el("option", "", label);
      option.value = value;
      input.append(option);
    }
    input.value = initial;
    return input;
  }
  const label = (title, control) => el("label", "pub-review-field", title, control);
  const splitTags = (value) => value.split(/[,，]/u).map((tag) => tag.trim()).filter(Boolean);

  window.createPublicationReview = function ({ request, onChange = () => {}, standalone = false }) {
    const dialog = el("dialog", "pub-review-dialog");
    dialog.setAttribute("aria-label", "作品发布审核");
    const heading = el("h2", "", "作品发布审核");
    const content = el("div", "pub-review-content");
    const close = action("关闭", () => dialog.close());
    const notice = el("p", "pub-review-notice");
    notice.setAttribute("role", "status");
    dialog.append(el("header", "pub-review-header", heading, close), content, notice);
    let view = 0, busy = false;
    function start(title) {
      if (!dialog.isConnected) document.body.append(dialog);
      heading.textContent = title;
      content.replaceChildren();
      notice.textContent = "正在读取…";
      if (!dialog.open) dialog.showModal();
      return ++view;
    }
    dialog.addEventListener("cancel", (event) => { if (busy) event.preventDefault(); });
    dialog.addEventListener("close", () => { view++; content.replaceChildren(); });
    async function open(app, id) {
      if (busy || !names[app]) return;
      const current = start(names[app] + " · 发布审核");
      try {
        const params = new URLSearchParams({ app_id: app, job_id: id });
        const review = await request(endpoint + "/review?" + params);
        if (current !== view) return;
        notice.textContent = "";
        render(app, review);
      } catch (error) {
        if (current === view) notice.textContent = error.message;
      }
    }
    function render(app, review) {
      const douyin = app === "douyin";
      const options = review.platform_options || {};
      const task = review.task;
      const form = el("form", "pub-review-form");
      const inputTitle = el("input");
      inputTitle.required = true;
      inputTitle.value = review.title || "";
      const body = el("textarea");
      body.rows = 4; body.value = review.body || "";
      const description = label("简介", body);
      const connection = select([["", "请选择发布账号"], ...(review.targets || []).map(t => [t.connection_id,
        names[app] + " · " + t.connection_id + " · " + String(t.account_id || "").slice(-8)])],
      task.target?.connection_id || (review.targets?.length === 1 ? review.targets[0].connection_id : ""));
      connection.required = true;
      const tags = el("input");
      tags.value = (options.tags || []).join("，");
      tags.placeholder = "用逗号分隔";
      const visibility = douyin ? select([["private", "仅自己可见"], ["friends", "好友可见"], ["public", "公开"]], options.visibility || "private")
        : select([["", "请选择发布范围"], ["public", "公开投稿"]], "");
      visibility.required = true;
      const category = el("input");
      category.type = "number"; category.min = "1"; category.step = "1"; category.required = !douyin;
      category.value = options.category_id || "";
      const copyright = select([["1", "原创"], ["2", "转载"]], String(options.copyright || 1));
      const source = el("input");
      source.value = options.source || "";
      const sourceField = label("转载出处", source);
      const noReprint = el("input");
      noReprint.type = "checkbox"; noReprint.checked = !!options.no_reprint;
      const coverURL = el("input");
      coverURL.type = "url"; coverURL.value = options.cover_url || "";
      coverURL.placeholder = "可选，B 站已上传封面地址";
      const cover = el("img", "pub-review-cover");
      cover.alt = "投稿封面预览";
      const coverDefault = el("p", "pub-review-muted", "封面由平台自动选取");
      function updateCover() {
        let url = null;
        try { url = new URL(coverURL.value.trim()); } catch { /* 空地址使用平台默认封面。 */ }
        const valid = url && url.protocol === "https:" && ["archive.biliimg.com", "ua.hdslb.com"].includes(url.host) &&
          url.pathname.startsWith("/bfs/archive/") && !url.username && !url.password && !url.search && !url.hash;
        cover.hidden = !valid;
        coverDefault.hidden = !!valid;
        coverDefault.textContent = "封面由平台自动选取";
        if (valid) cover.src = url.href;
        else cover.removeAttribute("src");
        coverURL.setCustomValidity(coverURL.value.trim() && !valid ? "请输入 B 站封面上传接口返回的地址。" : "");
      }
      coverURL.addEventListener("input", updateCover);
      cover.addEventListener("error", () => { cover.hidden = true; coverDefault.hidden = false; coverDefault.textContent = "封面预览加载失败，请核对封面地址"; });
      function updateSource() {
        sourceField.hidden = copyright.value !== "2";
        source.required = !sourceField.hidden;
      }
      copyright.addEventListener("change", updateSource);
      if (!douyin) { tags.required = true; updateSource(); updateCover(); }
      const media = el("section", "pub-review-media", el("h3", "", "送审成片"));
      for (const asset of review.artifacts || []) {
        if (!/^work-[a-f0-9]{64}$/u.test(asset.id) || !/\.(mp4|webm)$/iu.test(asset.name)) continue;
        const video = el("video");
        video.src = standalone ? review.preview_url : "/api/local/works/artifact-" + asset.id + "/preview";
        video.controls = true; video.preload = "metadata";
        video.setAttribute("aria-label", "送审视频");
        media.append(video, el("small", "pub-review-muted", asset.name));
      }
      media.append(el("h3", "", "封面"), coverDefault, cover);
      form.append(label("发布账号", connection), label("标题", inputTitle), description,
        label(douyin ? "话题（附在简介末尾）" : "标签", tags), label("可见范围", visibility));
      if (!douyin) {
        form.append(label("发布分区编号", category), label("版权", copyright), sourceField,
          el("label", "pub-review-check", noReprint, "禁止转载"), label("封面地址", coverURL),
          el("small", "pub-review-muted", "当前 B 站投稿连接支持公开投稿。"));
      }
      const footer = el("footer", "pub-review-footer");
      const confirm = action("确认并发布", null, true);
      confirm.type = "submit";
      confirm.disabled = !review.targets?.length || !["draft", "local_draft"].includes(task.state);
      const later = action("暂不发布", () => dialog.close());
      footer.append(later, confirm);
      if (!review.targets?.length) form.append(el("p", "pub-review-muted", "请先在目标工作台启用投稿授权。草稿仍可预览。"));
      form.append(footer);
      content.append(el("div", "pub-review-columns", media, form));
      const labels = { private: "确认仅自己可见发布", friends: "确认向好友发布", public: "确认公开投稿" };
      const updateLabel = () => { confirm.textContent = labels[visibility.value] || "确认并发布"; };
      visibility.addEventListener("change", updateLabel);
      updateLabel();
      form.addEventListener("submit", async (event) => {
        event.preventDefault();
        if (busy || confirm.disabled) return;
        const proposed = douyin ? { visibility: visibility.value, tags: splitTags(tags.value) }
          : { category_id: category.valueAsNumber, tags: splitTags(tags.value), copyright: Number(copyright.value),
              no_reprint: noReprint.checked, source: source.value.trim(), cover_url: coverURL.value.trim() };
        const payload = { app_id: app, job_id: task.job_id, revision: review.revision,
          manifest_sha256: task.manifest_sha256, connection_id: connection.value, title: inputTitle.value.trim(),
          body: body.value.trim(), platform_options: proposed };
        if (standalone) {
          payload.proof = review.proof;
          payload.visibility = visibility.value;
        }
        busy = confirm.disabled = close.disabled = later.disabled = true;
        notice.textContent = "正在提交，等待平台回执…";
        try {
          const result = await request(endpoint + "/review", { method: "POST", body: JSON.stringify(payload) });
          content.replaceChildren(el("p", "", states[result.state] || "已记录投稿任务"),
            result.remote_id ? el("p", "pub-review-muted", "平台稿件编号 " + result.remote_id) : el("p", "pub-review-muted", "可在作品与发布中查看原任务。"));
          notice.textContent = "";
          try { await onChange(result); } catch { /* 回执已显示。 */ }
        } catch (error) {
          notice.textContent = error.message;
          if (standalone) {
            try { await onChange(); } catch { /* Refresh the ledger before trying again. */ }
            notice.textContent += " 请关闭后核对原任务。";
          } else confirm.disabled = false;
        } finally { busy = close.disabled = later.disabled = false; }
      });
    }
    async function list(app = "") {
      if (busy) return;
      const current = start("待审核作品");
      try {
        async function pageQueue(scope, params) {
          const found = [];
          let after = 0;
          for (;;) {
            const query = new URLSearchParams({ ...params, app_id: scope, after, limit: "100" });
            const result = await request(endpoint + "?" + query);
            if (current !== view) return [];
            found.push(...(result.tasks?.items || []).filter((task) => task.available_actions?.includes("review")));
            if (!result.tasks?.has_more || !(result.tasks.next > after)) return found;
            after = result.tasks.next;
          }
        }
        const apps = app ? [app] : Object.keys(names);
        const queues = await Promise.all(apps.flatMap(platform => [pageQueue(platform, {}), pageQueue("local", { creator_app: platform })]));
        if (current !== view) return;
        const jobs = queues.flat().sort((a,b) => String(b.updated_at).localeCompare(String(a.updated_at)));
        notice.textContent = "";
        if (!jobs.length) content.append(el("p", "pub-review-muted", "暂时没有待审核的作品。"));
        for (const job of jobs) {
          const platform = job.target?.app_id || job.creator_app;
          content.append(el("div", "pub-review-row", el("strong", "", job.title || "作品草稿"),
            el("span", "pub-review-muted", names[platform] || ""), action("审核作品", () => void open(platform, job.job_id))));
        }
      } catch (error) {
        if (current === view) notice.textContent = error.message;
      }
    }
    return { open, list };
  };
})();
