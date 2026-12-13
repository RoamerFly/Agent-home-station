"""Exercise the packaged Windows base server twice without a model or live account."""
import argparse
from contextlib import contextmanager
import http.cookiejar
import json
import os
from pathlib import Path
import queue
import re
import secrets
import subprocess
import tempfile
import threading
import urllib.error
import urllib.request

from check_portable_release import check_release


@contextmanager
def serve(package, data, password, *, with_origin=False):
    binary = package / "data/main_setting/runtime/agent-home-station-server.exe"
    command = [str(binary), "--desktop", "--listen", "127.0.0.1:0", "--data", str(data),
               "--application-packages-directory", str(package / "applications"),
               "--tool-packages-directory", str(package / "publictools")]
    with subprocess.Popen(command, cwd=data.parent, stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                          env=dict(os.environ, AHS_ADMIN_PASSWORD=password),
                          creationflags=getattr(subprocess, "CREATE_NO_WINDOW", 0)) as proc:
        try:
            lines = queue.Queue()
            threading.Thread(target=lambda: lines.put(proc.stdout.readline()), daemon=True).start()
            address = re.search(rb"127\.0\.0\.1:\d+", lines.get(timeout=30))
            if not address:
                raise RuntimeError("base server did not start")
            origin = "http://" + address.group().decode("ascii")
            client = urllib.request.build_opener(
                urllib.request.ProxyHandler({}), urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))
            csrf = ""

            def request(path, body=None, *, method=None):
                headers = {"Origin": origin, "Content-Type": "application/json"}
                if csrf:
                    headers["X-CSRF-Token"] = csrf
                payload = json.dumps(body).encode() if body is not None else None
                req = urllib.request.Request(origin + path, data=payload, headers=headers, method=method)
                with client.open(req, timeout=15) as response:
                    return json.load(response)

            session = request("/api/session")
            if not session["authenticated"] or not session["csrf"]:
                raise RuntimeError("local owner session unavailable")
            csrf = session["csrf"]
            yield (request, origin) if with_origin else request
        finally:
            if proc.poll() is None:
                try:
                    proc.stdin.write(b"stop\n")
                    proc.stdin.flush()
                    proc.wait(timeout=25)
                finally:
                    if proc.poll() is None:
                        proc.terminate()
            if proc.returncode != 0:
                raise RuntimeError("base server did not exit cleanly")


def verify(package):
    report = check_release(package)
    if not report["ok"] or report["applications"] or report["public_tools"] or report["warnings"]:
        raise ValueError("expected a verified base package with empty catalogs")
    password = secrets.token_hex(20)
    with tempfile.TemporaryDirectory(prefix="ahs-base-") as directory:
        data = Path(directory) / "独立 测试"
        with serve(package, data, password) as request:
            if request("/api/local/home")["initialized"]:
                raise RuntimeError("unexpected existing identity")
            first = request("/api/local/home", {"action": "initialize"})
            home = Path(first["directory"]).resolve(strict=True)
            journal = (home / "diary" / "base-test.md").resolve()
            if not journal.is_relative_to(data.resolve()) or not first["home_access"]:
                raise RuntimeError("unexpected workspace")
            with journal.open("x", encoding="utf-8") as output:
                output.write("synthetic base fixture")
            apps = request("/api/local/apps/catalog")["applications"]
            tools = request("/api/local/project-tools")["tools"]
            if any(a["source_available"] for a in apps) or any(t["installed"] or t["enabled"] for t in tools):
                raise RuntimeError("unexpected optional component")
            if request("/api/local/model")["key_configured"]:
                raise RuntimeError("unexpected model configuration")
            try:
                request("/api/local/chat", {"request_id": "base-test", "text": "synthetic offline draft"})
            except urllib.error.HTTPError as error:
                if error.code != 503:
                    raise
                error.close()
            else:
                raise RuntimeError("unconfigured model unexpectedly responded")
        with serve(package, data, password) as request:
            second = request("/api/local/home")
            if any(not first[k] or first[k] != second[k] for k in ("fish_id", "owner_id", "directory", "home_access")):
                raise RuntimeError("identity or home changed on restart")
            if journal.read_text(encoding="utf-8") != "synthetic base fixture":
                raise RuntimeError("journal content changed on restart")
            history = request("/api/local/chat")["items"]
            if len(history) != 1 or history[0]["role"] != "user" or history[0]["text"] != "synthetic offline draft":
                raise RuntimeError("offline draft lost or replayed")
    print("Base server OK: two clean starts, no optional components, persistent identity, home and offline draft")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--package", required=True, type=Path)
    verify(parser.parse_args().package.resolve(strict=True))
