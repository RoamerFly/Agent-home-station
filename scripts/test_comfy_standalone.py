"""Local standalone smoke test. Optional real backend uses no checkpoint or custom node."""
import hashlib
import json
import os
from pathlib import Path
import socket
import subprocess
import sys
import tempfile
import time
import urllib.request


def invoke(root, *args, status=0):
    task = subprocess.run([root/"Tool.exe", *args], capture_output=True, timeout=40,
                          env=dict(os.environ, PATH=""), creationflags=subprocess.CREATE_NO_WINDOW)
    assert task.returncode == status, (task.stdout, task.stderr)
    return json.loads(task.stdout)


def exercise(root):
    templates = invoke(root, "list")["workflows"]
    assert any(w["output_kind"] == "video" for w in templates)
    assert any(w["output_kind"] == "image" for w in templates)
    print("templates", len(templates))


def run_backend(root, engine, work):
    core = engine/"ComfyUI"
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        port = sock.getsockname()[1]
    for name in ("user", "input", "output", "temp", "graphs"):
        (work/name).mkdir()
    command = [engine/"python/python.exe", "-B", "-X", "utf8", core/"main.py", "--cpu",
               "--listen", "127.0.0.1", "--port", str(port), "--offline", "--disable-all-custom-nodes",
               "--disable-auto-launch", "--disable-assets", "--disable-metadata", "--base-directory", work,
               "--user-directory", work/"user", "--input-directory", work/"input",
               "--output-directory", work/"output", "--temp-directory", work/"temp",
               "--database-url", "sqlite:///:memory:"]
    env = dict(os.environ, PYTHONDONTWRITEBYTECODE="1", HF_HUB_OFFLINE="1", TEMP=str(work/"temp"),
               TMP=str(work/"temp"), TORCH_HOME=str(work/"torch"))
    with (work/"backend.log").open("wb") as log:
        service = subprocess.Popen(command, cwd=work, env=env, creationflags=subprocess.CREATE_NO_WINDOW,
                                   stdout=log, stderr=subprocess.STDOUT)
        try:
            local = urllib.request.build_opener(urllib.request.ProxyHandler({}))

            def get(path):
                with local.open(f"http://127.0.0.1:{port}" + path, timeout=2) as response:
                    return json.load(response)

            for _ in range(120):
                if service.poll() is not None:
                    raise RuntimeError("backend exited")
                try:
                    version = get("/system_stats")["system"]["comfyui_version"]
                    break
                except OSError:
                    time.sleep(.5)
            else:
                raise RuntimeError("backend start timed out")
            graph = {"1": {"class_type": "EmptyImage", "inputs": dict(width=64, height=64, batch_size=1, color=0)},
                     "9": {"class_type": "SaveImage", "inputs": dict(images=["1", 0], filename_prefix="test")}}
            graphs = work/"graphs"
            raw = json.dumps(graph).encode()
            (graphs/"sample.json").write_bytes(raw)
            record = dict(id="sample", label="Sample", graph="sample.json", save_node="9",
                          sha256=hashlib.sha256(raw).hexdigest(),
                          parameters=[dict(id="width", label="Width", kind="integer", minimum=16, maximum=256,
                                           node="1", input="width", required=True)])
            (graphs/"registry.json").write_text(json.dumps(dict(schema_version=1, comfyui_version="0.37.2",
                                                               workflows=[record])), "utf8")
            args = work/"inputs.json"
            args.write_text('{"width":96}', "utf8")
            ticket = work/"ticket.json"
            submit = ["run", "--workflow", "sample", "--workflows", graphs, "--inputs", args,
                      "--port", str(port), "--ticket", ticket]
            job = invoke(root, *submit)
            assert job["state"] == "submitted", job
            assert not invoke(root, *submit, status=1)["ok"]
            for _ in range(30):
                status = invoke(root, "status", "--ticket", ticket)
                if status["state"] == "completed":
                    break
                time.sleep(.2)
            assert status["state"] == "completed" and status["count"] == 1, status
            item = job["job_id"]
            assert get("/history/" + item)[item]["status"]["completed"]
            queue = get("/queue")
            assert not queue["queue_running"] and not queue["queue_pending"]
            dest = work/"test.png"
            exported = invoke(root, "export", "--ticket", ticket, "--output", dest)
            assert (exported["width"], exported["height"]) == (96, 64)
            assert exported["sha256"] == hashlib.sha256(dest.read_bytes()).hexdigest()
            assert dest.read_bytes() == next((work/"output"/("station-"+item)).glob("*.png")).read_bytes()
            print(version, status["state"], exported["width"], exported["height"], exported["sha256"])
        except Exception:
            print((work/"backend.log").read_text("utf8", errors="replace")[-1000:])
            raise
        finally:
            if service.poll() is None:
                service.terminate()
            service.wait(timeout=15)


if __name__ == "__main__":
    package = Path(sys.argv[1]).resolve()
    exercise(package)
    if len(sys.argv) == 3:
        with tempfile.TemporaryDirectory(prefix="comfy-owner-") as tmp:
            run_backend(package, Path(sys.argv[2]).resolve(), Path(tmp))
