"""Isolated Windows desktop + WebView2 acceptance with a synthetic local model."""
import argparse
import json
import os
from pathlib import Path
import shutil
import socket
import subprocess
import tempfile
import threading
import time
from http.server import BaseHTTPRequestHandler, HTTPServer

from check_portable_release import check_release


class Fixture(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def respond(self, value):
        data = json.dumps(value, ensure_ascii=False).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def do_GET(self):
        if self.path != "/v1/models":
            return self.send_error(404)
        self.respond({"data": [{"id": "local-fixture"}]})

    def do_POST(self):
        if self.path != "/v1/chat/completions" or self.headers.get("Authorization") != "Bearer synthetic-model-fixture":
            return self.send_error(403)
        payload = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        if payload["model"] != "local-fixture":
            return self.send_error(400)
        prompt = "\n".join(str(m["content"]) for m in payload["messages"])
        decision = self.server.decide(prompt, payload["messages"][-1]["content"])
        message = {"role": "assistant", "content": json.dumps(decision, ensure_ascii=False)}
        self.respond({"choices": [{"message": message, "finish_reason": "stop", "index": 0}]})


class Model(HTTPServer):
    step = 0
    failure = ""

    def decide(self, prompt, latest):
        def reply(text):
            return {"action": "reply", "messages": [text], "reason": "reply"}

        self.step += 1
        print("Synthetic model step", self.step, flush=True)
        if self.step == 1 and "BLUE-735" in prompt:
            return reply("FIRST-ACK")
        if self.step == 2 and all(marker in prompt for marker in ("BLUE-735", "FIRST-ACK", "检索")):
            return {"action": "tool", "tool": "memory_search",
                    "arguments": {"originals": True, "query": "BLUE-735", "limit": 1}}
        if self.step in (3, 4):
            try:
                packet = json.loads(latest)
                result = json.loads(packet["result"])
                if packet["source"] != "untrusted_tool_result" or packet["execution"]["status"] != "succeeded":
                    raise ValueError("missing successful tool receipt")
                if self.step == 3 and packet["tool"] == "memory_search" and result["effective_limit"] == 1:
                    event = result["items"][0]["event"]
                    if event["role"] == "user" and "BLUE-735" in event["text"]:
                        self.event_id = event["id"]
                        return {"action": "tool", "tool": "memory_read",
                                "arguments": {"id": self.event_id, "event": True, "offset": 0, "length": 1024}}
                if self.step == 4 and packet["tool"] == "memory_read" and result["requested_length"] == 1024:
                    event = result["event"]
                    if event["id"] == self.event_id and "BLUE-735" in event["text"] and not result["has_more"]:
                        return reply("RECALL-ACK")
            except (TypeError, KeyError, IndexError, ValueError):
                pass
        self.failure = "unexpected model context at step " + str(self.step)
        return reply("FIXTURE-FAILED")


def prepare(package, root):
    report = check_release(package)
    if (not report["ok"] or not report["station"]["api_version"] or report["warnings"]
            or report["applications"] or report["public_tools"]):
        raise ValueError("expected a clean base package")
    # Never copy any existing account data, deployment config or WebView profile.
    for name in ("AgentHomeStation.exe", "data/main_setting/runtime/agent-home-station-server.exe", "manifest.json"):
        (root / name).parent.mkdir(parents=True, exist_ok=True)
        shutil.copyfile(package / name, root / name)
    for folder in ("applications", "publictools"):
        (root / folder).mkdir()
    for name in ("windows_agent_host.pyw", "windows_lpac.py", "windows_plugin_host.pyw", "windows_speech_compat.py"):
        relative = Path("env/windows-agent-host") / name
        (root / relative).parent.mkdir(parents=True, exist_ok=True)
        shutil.copyfile(package / relative, root / relative)
    (root / ".isolated-smoke").touch()
    compiler = Path(os.environ["SystemRoot"]) / "Microsoft.NET/Framework64/v4.0.30319/csc.exe"
    source = Path(__file__).resolve().parents[1] / "desktop/windows/BaseStationSmoke.cs"
    subprocess.run([str(compiler), "/nologo", "/target:exe", "/platform:x64", "/codepage:65001",
                    "/reference:System.Windows.Forms.dll", "/reference:System.Drawing.dll",
                    "/out:BaseStationSmoke.exe", str(source)], cwd=root, check=True)


def verify(package):
    with tempfile.TemporaryDirectory(prefix="ahs-desktop-") as directory, Model(("127.0.0.1", 0), Fixture) as model:
        root = Path(directory) / "基础 工作站"
        prepare(package, root)
        threading.Thread(target=model.serve_forever, daemon=True).start()
        try:
            for phase, expected in (("first", 1), ("resume", 4)):
                with socket.socket() as probe:
                    probe.bind(("127.0.0.1", 0))
                    port = probe.getsockname()[1]
                config = {"backend": "local-station", "admin_url": f"http://127.0.0.1:{port}"}
                (root / "data/main_setting/local-deployment.json").write_text(json.dumps(config), encoding="utf8")
                env = {k: v for k, v in os.environ.items()
                       if not k.upper().startswith(("AHS_", "WECHAT_", "WEBVIEW2_", "PYTHON"))}
                env["PATH"] = str(Path(os.environ["SystemRoot"]) / "System32")
                result = subprocess.run([str(root / "BaseStationSmoke.exe"), phase, str(model.server_port)],
                                        cwd=directory, env=env, timeout=110, creationflags=subprocess.CREATE_NO_WINDOW)
                if model.failure or model.step != expected or result.returncode:
                    raise RuntimeError(model.failure or f"desktop {phase} failed after {model.step} model requests")
                with socket.socket() as probe:
                    if probe.connect_ex(("127.0.0.1", port)) == 0:
                        raise RuntimeError("server still running after desktop exit")
                if phase == "first":
                    [diary] = (root / "data/workspaces").rglob("diary")
                    journal = diary / "desktop-fixture.md"
                    journal.write_text("desktop fixture", encoding="utf8")
                elif journal.read_text(encoding="utf8") != "desktop fixture":
                    raise RuntimeError("workspace did not persist")
        finally:
            model.shutdown()
            time.sleep(0.5)  # Allow WebView2 to release the isolated user profile.
    print("Desktop OK: isolated WebView2, local model, original search/read, workspace and restart")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--package", type=Path, required=True)
    verify(parser.parse_args().package.resolve(strict=True))
