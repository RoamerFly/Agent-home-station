"""Smoke test the standalone tool against a loopback-only synthetic service."""
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import secrets
import subprocess
import sys
import tempfile
from threading import Thread


def exercise(root):
    secret = secrets.token_hex(16)
    requests = []

    class Handler(BaseHTTPRequestHandler):
        def log_message(self, *args):
            pass

        def do_GET(self):
            requests.append(self.path)
            self.reply({"status": "waiting"})

        def do_POST(self):
            requests.append(self.path)
            raw = self.rfile.read(int(self.headers.get("Content-Length", "0")))
            if self.path == "/mcp":
                rpc = json.loads(raw)
                result = {"initialize": {"protocolVersion": "2025-03-26", "capabilities": {},
                                         "serverInfo": {"name": "local", "version": "1"}},
                          "tools/list": {"tools": [{"name": "echo"}, {"name": "other"}]},
                          "tools/call": {"content": [{"type": "text", "text": "done"}]}}
                self.reply({"id": rpc.get("id"), "jsonrpc": "2.0", "result": result.get(rpc["method"], {})})
            elif self.path == "/echo":
                self.reply({"text": json.loads(raw)["text"] + self.headers["X-Test"]})
            else:
                self.reply({"id": "abc", "status": "waiting"})

        def reply(self, result):
            data = json.dumps(result).encode()
            self.send_response(200)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(data)))
            self.end_headers()
            self.wfile.write(data)

    with ThreadingHTTPServer(("127.0.0.1", 0), Handler) as server, tempfile.TemporaryDirectory() as tmp:
        Thread(target=server.serve_forever, daemon=True).start()
        address = f"http://127.0.0.1:{server.server_port}"
        job = address + "/jobs/{{result.id}}"
        common = dict(description="test", input_schema={"type": "object"}, method="POST", text_path="text")
        tools = [dict(common, name="echo", url=address+"/echo", headers={"X-Test": "{{secret.demo}}"},
                      body_template={"text": "{{arg.text}}"}),
                 dict(common, name="render", url=address+"/jobs", job=dict(id_path="id", cancel=dict(url=job+"/cancel")),
                      poll=dict(url=job, status_path="status", done_values=["done"]))]
        settings = dict(connections=[dict(enabled=True, secrets=dict(demo=secret),
                                          manifest=dict(id="local", name="local", tools=tools))],
                        mcp_servers=[dict(id="demo", name="local", enabled=True, transport="http",
                                          url=address+"/mcp", tools=["echo"])])
        config = Path(tmp)/"登记.json"
        config.write_text(json.dumps(settings), "utf8")
        (Path(tmp)/"input.json").write_text('{"text":"sample"}', "utf8")

        def run(*args, status=0):
            result = subprocess.run([root.resolve()/"Tool.exe", "--config", config, *args], cwd=tmp,
                                    env=dict(os.environ, PATH=""), capture_output=True, timeout=15)
            assert secret.encode() not in result.stdout + result.stderr
            assert result.returncode == status, (args, result.stdout, result.stderr)
            return json.loads(result.stdout)

        try:
            assert run("list")["jobs"] == ["local__render"]
            assert run("call", "local__echo", "--input", "input.json")["text"].startswith("sample")
            assert run("start", "local__render", "--ticket", "ticket.json")["state"] == "waiting"
            assert secret not in (Path(tmp)/"ticket.json").read_text()
            assert run("poll", "ticket.json")["state"] == "waiting"
            assert run("cancel", "ticket.json")["cancel_ack"]
            assert requests == ["/echo", "/jobs", "/jobs/abc", "/jobs/abc/cancel"], requests
            assert [t["name"] for t in run("mcp-list", "demo")["tools"]] == ["demo__echo"]
            assert run("mcp-call", "demo", "echo")["output"]["text"] == "done"
            config.write_text(json.dumps(settings, indent=2), "utf8")
            assert run("poll", "ticket.json", status=1)["error"] == "ticket_or_configuration_changed"
        finally:
            server.shutdown()


if __name__ == "__main__":
    exercise(Path(sys.argv[1]))
