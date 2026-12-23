(() => {
  "use strict";

  window.createCreatorWorkbenchGeneration = function ({ app, send, getWork, onUse, ui, local = false }) {
    const { element, button, select } = ui;
    const route = "/api/local/project-tools/comfyui/action";
    const key = "station-creator-video:" + app;
    const terminal = new Set(["completed", "failed", "cancelled", "detached", "artifact_unavailable"]);
    const controls = new Set(["string", "integer", "number", "boolean"]);
    const node = element("section", "cw-panel cw-generation");
    const prompt = element("textarea");
    prompt.rows = 3;
    prompt.required = true;
    const workflow = select([["", "选择视频工作流"]], "");
    const settings = element("details", "cw-account-details", element("summary", "", "生成参数"));
    const options = element("div", "cw-generation-options");
    settings.append(options);
    const status = element("div", "cw-status");
    status.setAttribute("role", "status");
    const progress = element("progress");
    progress.max = 100;
    progress.setAttribute("aria-label", "当前采样节点进度");
    const preview = element("video", "cw-local-draft-video");
    preview.controls = true;
    preview.preload = "metadata";
    preview.setAttribute("aria-label", "生成成片预览");
    const renderButton = button("生成视频", "primary", () => void run());
    const check = button("刷新进度", "quiet", () => void poll());
    const cancel = button("取消生成", "quiet", () => void poll("cancel"));
    const use = button("用作本机草稿", "", () => { if (work) onUse(work); });
    const port = element("input");
    port.type = "number";
    port.min = "1"; port.max = "65535"; port.value = "8188"; port.required = true;
    port.addEventListener("input", () => { pending = null; });
    const detach = button("停止跟踪", "quiet", () => {
      if (confirm("仅在本机停止跟踪。原任务可能仍在 ComfyUI 中生成，之后不会自动导入。继续吗？")) void poll("detach");
    });
    const refresh = button("读取工作流", "quiet", () => void load());
    let catalog = [], active = null, artifactID = "", work = null, pending = null, fields = [];
    let visible = false, busy = false, timer, reported = "", loading = false;
    const appState = local ? "" : (() => {
      try { return localStorage.getItem(key) || ""; } catch { return ""; }
    })();
    if (/^[a-f0-9]{64}$/.test(appState)) active = { job_id: appState, state: "running" };

    node.append(element("h3", "", "本机生成视频"),
      element("label", "", "画面描述", prompt),
      element("div", "cw-generation-options", element("label", "", "视频工作流", workflow), local ? element("label", "", "本机 ComfyUI 端口", port) : null, refresh));
    if (local) node.append(element("small", "muted", "使用自己启动的本机 ComfyUI 和 H3 模型。成片经 FFmpeg 验证后保存到本账号，不会自动投稿。"));
    node.append(settings, status, progress, preview, element("div", "cw-tools", renderButton, check, cancel, local ? detach : null, use));
    const history = element("details", "cw-account-details", element("summary", "", "历史视频任务"));
    const jobs = select([], "");
    jobs.setAttribute("aria-label", "选择历史视频任务");
    const latest = button("最新", "quiet", () => void loadHistory());
    const older = button("更早", "quiet", () => void loadHistory(before));
    const resume = button("核对原任务", "quiet", () => void resumeHistory());
    const note = element("small", "muted");
    let before = "", fetching = false;
    if (!local) {
      history.append(element("div", "cw-tools", jobs, resume, latest, older), note);
      history.addEventListener("toggle", () => { if (history.open) void loadHistory(); });
      node.append(history);
    }
    async function loadHistory(cursor = "") {
      if (fetching || busy) return;
      fetching = true;
      note.textContent = "正在读取本机记录…";
      update();
      try {
        const page = await api("jobs", { history_only: true, video_only: true, limit: 10, before_job_id: cursor });
        const rows = page.recent_jobs || [];
        before = page.next_before_job_id || "";
        jobs.replaceChildren(...rows.map((row) => {
          const option = element("option");
          option.value = row.job_id;
          const state = { completed: "已完成", failed: "失败", cancelled: "已取消" }[row.state] || "待核对";
          option.textContent = new Date(row.created).toLocaleString() + " · " + state + " · " + row.job_id.slice(0, 8);
          return option;
        }));
        note.textContent = rows.length ? "列表显示本机记录。核对时只查询原任务，不会重新生成。" : "此工作台暂无视频任务。";
      } catch (error) { note.textContent = error.message; }
      finally { fetching = false; update(); }
    }
    async function resumeHistory() {
      if (resume.disabled || !jobs.value) return;
      busy = true; reported = ""; update();
      try {
        const result = await api("job", { job_action: "status", job_id: jobs.value });
        if (result.job_id !== jobs.value) throw new Error("任务编号已变化，请刷新记录。");
        await receive(result);
      } catch (error) { reported = error.message; }
      finally { busy = false; update(); schedule(); }
    }
    workflow.addEventListener("change", () => { pending = null; setupFields(); });
    prompt.addEventListener("input", () => { if (!busy) pending = null; });

    function update() {
      const running = active && !terminal.has(active.state);
      const selected = catalog.find((item) => item.id === workflow.value);
      latest.disabled = fetching || busy;
      older.disabled = fetching || busy || !before;
      jobs.disabled = fetching || busy || !jobs.value;
      resume.disabled = jobs.disabled || loading || !!pending || (!!running && active.state !== "needs_review");
      renderButton.disabled = busy || loading || !!running || !selected;
      detach.hidden = !running || !(reported || active?.state === "needs_review");
      detach.disabled = busy;
      port.disabled = busy || loading || !!running;
      renderButton.textContent = pending && !active ? "重试原请求" : "生成视频";
      workflow.disabled = busy || loading || !!running;
      prompt.disabled = busy || !!running;
      refresh.disabled = loading || busy || !!running;
      for (const { input } of fields) input.disabled = busy || !!running;
      check.hidden = !running && !(artifactID && !work);
      cancel.hidden = !running;
      check.disabled = cancel.disabled = busy || loading;
      preview.hidden = use.hidden = !work;
      const nodeProgress = active?.progress;
      progress.hidden = !running || nodeProgress?.available !== true || !Number.isFinite(nodeProgress.node_percent);
      if (!progress.hidden) progress.value = nodeProgress.node_percent;
      const stage = { pending: "正在排队", queued: "正在排队", running: "正在生成", finalizing: "正在登记成片",
        cancelling: "正在取消", needs_review: "等待生成服务确认",
        completed: "成片已登记", failed: "生成失败", cancelled: "已取消生成" }[active?.state];
      const step = Number.isFinite(nodeProgress?.step) && Number.isFinite(nodeProgress?.total_steps)
        ? " · 采样 " + nodeProgress.step + " / " + nodeProgress.total_steps : "";
      const message = reported || active?.diagnostic || (stage ? stage + (!progress.hidden ? step : "") : "");
      status.textContent = message + (local && active?.prompt_id ? " · 任务 " + active.prompt_id : "");
      status.classList.toggle("error", !!reported || active?.state === "failed");
    }
    function setupFields() {
      const selected = catalog.find((item) => item.id === workflow.value);
      const text = selected?.parameters.find((p) => p.id === "prompt");
      prompt.maxLength = text?.max_length || 4000;
      const defaults = selected?.id === "wan21-text-video" ? { width: 480, height: 272, frames: 81, fps: 16, steps: 20 } : {};
      fields = (selected?.parameters || []).filter((p) => p.id !== "prompt" && controls.has(p.kind)).map((parameter) => {
        const input = element("input");
        input.type = parameter.kind === "boolean" ? "checkbox" : parameter.kind === "string" ? "text" : "number";
        if (Number.isFinite(parameter.minimum)) input.min = parameter.minimum;
        if (Number.isFinite(parameter.maximum)) input.max = parameter.maximum;
        if (input.type === "number") input.step = parameter.kind === "integer" ? "1" : "any";
        if (input.type === "text" && parameter.max_length) input.maxLength = parameter.max_length;
        if (local && parameter.default != null) input.value = parameter.default;
        else if (defaults[parameter.id] != null) input.value = defaults[parameter.id];
        input.required = !!parameter.required && input.type !== "checkbox";
        input.addEventListener("input", () => { if (!busy) pending = null; });
        return { parameter, input };
      });
      options.replaceChildren(...fields.map(({ parameter, input }) => element("label", "", parameter.label || parameter.id, input)));
      settings.hidden = !fields.length;
      update();
    }
    async function api(action, data = {}) {
      const result = await send(route, { action, app_id: app, request_id: crypto.randomUUID(), ...data });
      return result.result;
    }
    async function load() {
      if (loading) return;
      loading = true; reported = ""; update();
      try {
        const result = await api("workflows");
        catalog = (result.workflows || []).filter((item) => item.output_kind === "video" &&
          item.parameters?.some((p) => p.id === "prompt" && p.kind === "string") &&
          item.parameters.every((p) => !p.required || controls.has(p.kind)));
        const previous = workflow.value;
        workflow.replaceChildren(...catalog.map((item) => {
          const option = element("option", "", item.label || item.id);
          option.value = item.id;
          return option;
        }));
        workflow.value = [previous, "h3-text-to-video", "wan21-text-video"].find((id) => catalog.some((item) => item.id === id)) || catalog[0]?.id || "";
        if (!catalog.length) reported = "暂未登记可用的文生视频工作流。";
        setupFields();
        if (local && result.active?.job_id) {
          await receive(result.active);
          schedule();
        }
      } catch (error) {
        reported = !local && error.message?.endsWith("comfy_direct_failed")
          ? "未能读取工作流。请在项目工具中检查 ComfyUI，也可以直接选择已登记的成片。"
          : error.message;
      } finally { loading = false; update(); }
    }
    function schedule() {
      clearTimeout(timer);
      if (visible && active && !terminal.has(active.state)) timer = setTimeout(() => void poll(), 5000);
    }
    async function receive(result) {
      if (!result?.job_id) throw new Error(result?.message || result?.diagnostic || result?.state || "未取得视频作业编号。");
      active = result;
      if (local) port.value = String(active.port);
      else try { localStorage.setItem(key, active.job_id); } catch { /* 当前窗口仍可查询。 */ }
      if (artifactID && artifactID !== result.artifact_id) {
        work = null;
        preview.removeAttribute("src");
      }
      artifactID = result.artifact_id || "";
      if (result.state === "completed" && artifactID) {
        work = await getWork(artifactID);
        if (preview.getAttribute("src") !== work.preview_url) preview.src = work.preview_url;
      }
      if (!local && result.state === "needs_review") {
        reported = { original_backend_not_running: "原生成服务未运行。", original_prompt_not_found: "原服务未返回任务记录。",
          original_deployment_changed: "原部署已变化，无法确认生成结果。", original_prompt_id_unavailable: "原任务编号无法核对。" }[result.reason] || "原任务仍待核对。";
      }
      if (result.state === "artifact_unavailable") reported = "原任务已完成，成品或授权已失效。";
      if (result.state === "failed") reported = result.error || result.diagnostic || result.reason || "生成失败，请查看 ComfyUI 作业。";
    }
    async function run() {
      if (busy || !workflow.value || active && !terminal.has(active.state)) return;
      if (!prompt.value.trim()) { prompt.focus(); prompt.reportValidity(); return; }
      if (![prompt, ...fields.map(({ input }) => input)].every((input) => input.reportValidity())) return;
      if (local && !port.reportValidity()) return;
      if (!pending) {
        const inputs = { prompt: prompt.value.trim() };
        for (const { parameter, input } of fields) {
          if (input.type === "checkbox") inputs[parameter.id] = input.checked;
          else if (input.value !== "") inputs[parameter.id] = input.type === "number" ? input.valueAsNumber : input.value;
        }
        pending = { request_id: crypto.randomUUID(), workflow_id: workflow.value, title: prompt.value.trim().slice(0, 60), inputs };
      }
      busy = true; reported = ""; update();
      try {
        if (local && !pending.proof) {
          pending.port = port.valueAsNumber;
          const plan = await api("plan", pending);
          if (!visible || !confirm("用" + plan.workflow + "生成本机视频？\n画面描述和生成参数将交给 127.0.0.1:" + pending.port +
            " 的 ComfyUI（进程 " + plan.pid + "）。请核对服务来源，将占用本机算力和存储。不会发送账号凭据。")) {
            pending = null;
            return;
          }
          pending.proof = plan.proof;
        }
        work = null; active = null; artifactID = ""; preview.removeAttribute("src");
        await receive(await api("run", pending));
        pending = null;
      } catch (error) { reported = error.message; }
      finally { busy = false; update(); schedule(); }
    }
    async function poll(action = "status") {
      if (!active || busy) return;
      busy = true; reported = ""; update();
      try {
        await receive(await api("job", { job_action: action, job_id: active.job_id }));
      } catch (error) {
        reported = error.message;
        if (action === "status" && error.message?.endsWith("station_comfy_job_not_found")) {
          active = null; artifactID = ""; work = null;
          reported = "原生成任务已不可用，可以重新生成。";
          try { localStorage.removeItem(key); } catch { /* 当前窗口仍可继续。 */ }
        }
      }
      finally { busy = false; update(); schedule(); }
    }
    update();
    return { node, setVisible(value) {
      if (visible === value) return;
      visible = value;
      if (!visible) { clearTimeout(timer); return; }
      if (active && !terminal.has(active.state)) void poll();
      if (!catalog.length) void load();
    } };
  };
})();
