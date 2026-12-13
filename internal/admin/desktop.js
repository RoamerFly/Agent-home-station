// Only the launch page may consume the fragment. The console uses hashes
// to navigate between its own sections.
(async () => {
  if (document.currentScript.hasAttribute("data-launch")) {
    const token = location.hash.slice(1);
    history.replaceState(null, "", location.pathname + location.search);
    if (token && (await fetch("/desktop-entry", {
      method: "POST", headers: {"X-Workbench": token}
    })).ok) {
      location.reload();
      return;
    }
    document.body.textContent = "请关闭此窗口，再双击 WeChat.exe 打开微信工作台。";
    return;
  }
  const reason = document.currentScript.dataset.offline;
  if (reason) {
    document.addEventListener("DOMContentLoaded", () => {
      document.querySelector(".login-panel .muted").textContent = reason;
      for (const id of ["start-login", "bot-toggle"]) {
        const button = document.getElementById(id);
        button.disabled = true;
        button.title = reason;
      }
    });
  }
  const session = await fetch("/session", {method: "POST"});
  if (session.ok) await session.text();
})().catch(() => {
  const message = document.querySelector("#notice") || document.body;
  if (message) {
    message.hidden = false;
    message.textContent = "微信工作台连接已断开，请重新打开。";
  }
});
