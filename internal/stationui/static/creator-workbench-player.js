(() => {
  "use strict";

  const playbackTime = (value) => {
    const seconds = Number.isFinite(value) ? Math.floor(value) : 0;
    const parts = [Math.floor(seconds / 60) % 60, seconds % 60];
    if (seconds >= 3600) parts.unshift(Math.floor(seconds / 3600));
    return parts.map((part) => String(part).padStart(2, "0")).join(":");
  };

  window.createCreatorWorkbenchPlayer = function (work, { element, button, select, icon, reloadSource }) {
    const video = element("video");
    video.src = work.video;
    video.preload = "none";
    video.playsInline = true;
    video.setAttribute("aria-label", work.title + "视频");
    if (work.cover?.startsWith("/api/local/")) video.poster = work.cover;
    const frame = element("div", "cw-preview cw-player", video);
    frame.setAttribute("role", "group");
    frame.setAttribute("aria-label", "视频播放器");
    const status = element("div", "cw-player-status");
    status.setAttribute("role", "status");
    status.hidden = true;
    function playbackError(text, sourceError = false) {
      status.textContent = text;
      if (sourceError && reloadSource) status.append(button("重新加载图文", "cw-player-control", reloadSource));
      status.hidden = false;
    }
    function togglePlay() {
      if (video.paused) {
        status.hidden = true;
        if (video.error) video.load();
        return video.play().catch((error) => {
          if (error.name !== "AbortError") playbackError("暂时无法播放，可重试或打开原作品。", true);
        });
      }
      video.pause();
    }
    function toggleMute() {
      if (video.muted || video.volume === 0) {
        if (video.volume === 0) video.volume = 1;
        video.muted = false;
      } else video.muted = true;
    }
    async function fullscreen() {
      try {
        if (document.fullscreenElement === frame) await document.exitFullscreen();
        else await frame.requestFullscreen();
      } catch { playbackError("当前窗口无法全屏。"); }
    }
    function control(label, glyph, click) {
      const node = button("", "cw-player-control", click, glyph);
      node.setAttribute("aria-label", label);
      node.title = label;
      return node;
    }
    function controlState(node, label, glyph) {
      node.setAttribute("aria-label", label);
      node.title = label;
      node.replaceChildren(icon(glyph));
    }
    const play = control("播放", "play", togglePlay);
    const center = control("播放预览", "play", togglePlay);
    center.classList.add("cw-player-center");
    const mute = control("静音", "volume", toggleMute);
    const seek = element("input", "cw-player-seek");
    seek.type = "range"; seek.min = 0; seek.max = 0; seek.step = "any"; seek.value = 0;
    seek.setAttribute("aria-label", "播放进度");
    seek.disabled = true;
    seek.addEventListener("input", () => { video.currentTime = Number(seek.value); });
    const volume = element("input", "cw-player-volume");
    volume.type = "range"; volume.min = 0; volume.max = 1; volume.step = .01; volume.value = video.volume;
    volume.setAttribute("aria-label", "音量");
    volume.addEventListener("input", () => { video.volume = Number(volume.value); video.muted = false; });
    const rate = select([.5, .75, 1, 1.25, 1.5, 2].map((n) => [String(n), n + "×"]), "1", (value) => { video.playbackRate = Number(value); });
    rate.setAttribute("aria-label", "播放倍速");
    rate.title = "播放倍速";
    const clock = element("span", "cw-player-time", "00:00 / 00:00");
    const picture = document.pictureInPictureEnabled ? control("画中画", "picture", async () => {
      try {
        if (document.pictureInPictureElement === video) await document.exitPictureInPicture();
        else await video.requestPictureInPicture();
      } catch { playbackError("当前窗口无法进入画中画。"); }
    }) : null;
    if (picture) picture.disabled = true;
    const full = control("全屏", "fullscreen", fullscreen);
    full.disabled = !document.fullscreenEnabled;
    frame.append(center, status, element("div", "cw-player-overlay", seek,
      element("div", "cw-player-bar", play, element("div", "cw-player-audio", mute, volume), clock,
        element("div", "cw-player-options", rate, picture, full))));
    function position() {
      const duration = Number.isFinite(video.duration) ? video.duration : 0;
      seek.disabled = duration <= 0;
      seek.max = duration;
      seek.value = video.currentTime;
      seek.setAttribute("aria-valuetext", playbackTime(video.currentTime) + " / " + playbackTime(duration));
      clock.textContent = seek.getAttribute("aria-valuetext");
      if (picture) picture.disabled = video.readyState === 0;
    }
    function playbackState() {
      center.hidden = !video.paused;
      controlState(play, video.paused ? "播放" : "暂停", video.paused ? "play" : "pause");
    }
    for (const event of ["loadedmetadata", "durationchange", "timeupdate", "emptied"]) video.addEventListener(event, position);
    for (const event of ["play", "pause", "ended"]) video.addEventListener(event, playbackState);
    video.addEventListener("volumechange", () => {
      const silent = video.muted || video.volume === 0;
      volume.value = silent ? 0 : video.volume;
      controlState(mute, silent ? "取消静音" : "静音", silent ? "muted" : "volume");
    });
    video.addEventListener("error", () => playbackError("暂时无法播放，可重试或打开原作品。", true));
    video.addEventListener("click", togglePlay);
    frame.addEventListener("fullscreenchange", () => {
      const active = document.fullscreenElement === frame;
      full.setAttribute("aria-label", active ? "退出全屏" : "全屏");
      full.title = full.getAttribute("aria-label");
    });
    return { node: frame, pause: () => video.pause(), dispose() {
      video.pause();
      video.removeAttribute("src");
      video.removeAttribute("poster");
      video.load();
    }};
  };
})();
