(() => {
  "use strict";

  window.createCreatorWorkbenchGeneration = function ({ app, send, getWork, onUse, ui }) {
    const { element, button, select } = ui;
    const route = "/api/local/project-tools/comfyui/action";
    const key = "station-creator-video:" + app;
    const terminal = new Set(["completed", "failed", "cancelled"]);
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
    const use = button("用作投稿成片", "", () => { if (work) onUse(work); });
    const refresh = button("读取工作流", "quiet", () => void load());
    let catalog = [], active = null, artifactID = "", work = null, pending = null, fields = [];
    let visible = false, busy = false, timer, reported = "", loading = false;
    const appState = (() => {
      try { return localStorage.getItem(key) || ""; } catch { return ""; }
    })();
    if (/^[a-f0-9]{64}$/.test(appState)) active = { job_id: appState, state: "running" };

    node.append(element("h3", "", "本机生成视频"),
      element("label", "", "画面描述", prompt),
      element("div", "cw-generation-options", element("label", "", "视频工作流", workflow), refresh),
      settings, status, progress, preview, element("div", "cw-tools", renderButton, check, cancel, use));
    workflow.addEventListener("change", () => { pending = null; setupFields(); });
    prompt.addEventListener("input", () => { if (!busy) pending = null; });

    function update() {
      const running = active && !terminal.has(active.state);
      const selected = catalog.find((item) => item.id === workflow.value);
      renderButton.disabled = busy || !!running || !selected;
      renderButton.textContent = pending && !active ? "重试原请求" : "生成视频";
      workflow.disabled = busy || loading || !!running;
      prompt.disabled = busy || !!running;
      refresh.disabled = loading || busy || !!running;
      for (const { input } of fields) input.disabled = busy || !!running;
      check.hidden = !running && !(artifactID && !work);
      cancel.hidden = !running;
      check.disabled = cancel.disabled = busy;
      preview.hidden = use.hidden = !work;
      const nodeProgress = active?.progress;
      progress.hidden = !running || nodeProgress?.available !== true || !Number.isFinite(nodeProgress.node_percent);
      if (!progress.hidden) progress.value = nodeProgress.node_percent;
      const stage = { pending: "正在排队", queued: "正在排队", running: "正在生成", finalizing: "正在登记成片",
        cancelling: "正在取消", needs_review: "等待生成服务确认",
        completed: "成片已登记", failed: "生成失败", cancelled: "已取消生成" }[active?.state];
      const step = Number.isFinite(nodeProgress?.step) && Number.isFinite(nodeProgress?.total_steps)
        ? " · 采样 " + nodeProgress.step + " / " + nodeProgress.total_steps : "";
      status.textContent = reported || (stage ? stage + (!progress.hidden ? step : "") : "");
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
        if (defaults[parameter.id] != null) input.value = defaults[parameter.id];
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
      } catch (error) {
        reported = error.message;
      } finally { loading = false; update(); }
    }
    function schedule() {
      clearTimeout(timer);
      if (visible && active && !terminal.has(active.state)) timer = setTimeout(() => void poll(), 5000);
    }
    async function receive(result) {
      if (!result?.job_id) throw new Error(result?.message || result?.diagnostic || result?.state || "未取得视频作业编号。");
      active = result;
      try { localStorage.setItem(key, active.job_id); } catch { /* 当前窗口仍可查询。 */ }
      artifactID = result.artifact_id || "";
      if (result.state === "completed" && artifactID) {
        work = await getWork(artifactID);
        if (preview.getAttribute("src") !== work.preview_url) preview.src = work.preview_url;
      }
      if (result.state === "failed") reported = result.error || result.diagnostic || result.reason || "生成失败，请查看 ComfyUI 作业。";
    }
    async function run() {
      if (busy || !workflow.value || active && !terminal.has(active.state)) return;
      if (!prompt.value.trim()) { prompt.focus(); prompt.reportValidity(); return; }
      if (![prompt, ...fields.map(({ input }) => input)].every((input) => input.reportValidity())) return;
      if (!pending) {
        const inputs = { prompt: prompt.value.trim() };
        for (const { parameter, input } of fields) {
          if (input.type === "checkbox") inputs[parameter.id] = input.checked;
          else if (input.value !== "") inputs[parameter.id] = input.type === "number" ? input.valueAsNumber : input.value;
        }
        pending = { request_id: crypto.randomUUID(), workflow_id: workflow.value, title: prompt.value.trim().slice(0, 60), inputs };
      }
      busy = true; reported = ""; work = null; active = null; artifactID = ""; preview.removeAttribute("src"); update();
      try {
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
