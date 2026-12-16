"""Exercise the independent YuE client against a loopback stub and synthetic FLAC."""
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
import re
from pathlib import Path
import subprocess
import sys
import tempfile
import threading
import wave

from test_comfy_standalone import invoke


def exercise(root, ffmpeg):
    def number(kind="FLOAT"):
        return [kind, dict(min=0, max=100000)]
    sampling = dict(temperature=number(), top_p=number(), top_k=number("INT"), repetition_penalty=number())
    specs = {
        "YuE2GenerateMusic": dict(**sampling, max_duration=number(), cfg_scale=number()),
        "YuE2GenerateABC": dict(**sampling, max_abc_tokens=number("INT"), penalty_window=number("INT")),
        "KSampler": dict(steps=number("INT"), cfg=number(), sampler_name=[["dpm_2"], {}],
                         scheduler=[["sgm_uniform"], {}], denoise=number()),
    }
    submissions = []
    uploads = []

    class Stub(BaseHTTPRequestHandler):
        def log_message(self, *_):
            pass

        def reply(self, data):
            body = data if isinstance(data, bytes) else json.dumps(data).encode()
            self.send_response(200)
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)

        def do_GET(self):
            if self.path == "/system_stats":
                return self.reply(dict(system=dict(comfyui_version="0.37.2")))
            if self.path.startswith("/object_info/"):
                node = self.path.split("/")[-1]
                return self.reply({node: dict(input=dict(required=specs[node]))})
            if self.path.startswith("/api/jobs/"):
                key = self.path.split("/")[-1]
                audio = dict(filename="song_00001.flac", type="output", subfolder="station-" + key)
                return self.reply(dict(id=key, status="completed", outputs={"10": dict(audio=[audio])},
                                       execution_status=dict(completed=True, status_str="success")))
            if self.path.startswith("/view?"):
                return self.reply(flac.read_bytes())
            self.send_error(404)

        def do_POST(self):
            raw = self.rfile.read(int(self.headers["Content-Length"]))
            if self.path == "/upload/image":
                name = re.search(rb'filename="(station-[^"]+\.wav)"', raw).group(1).decode()
                assert wav.read_bytes() in raw
                uploads.append(name)
                return self.reply(dict(name=name, subfolder="", type="input"))
            body = json.loads(raw)
            if self.path == "/prompt":
                submissions.append(body)
                return self.reply(dict(prompt_id=body["prompt_id"]))
            if self.path.endswith("/cancel"):
                return self.reply(dict(cancelled=True))
            self.send_error(404)

    with tempfile.TemporaryDirectory() as tmp, ThreadingHTTPServer(("127.0.0.1", 0), Stub) as server:
        work = Path(tmp)
        wav, flac = work/"input.wav", work/"example.flac"
        with wave.open(str(wav), "wb") as f:
            f.setparams((1, 2, 24000, 0, "NONE", ""))
            f.writeframes(bytes(48000))
        subprocess.run([ffmpeg, "-v", "error", "-i", wav, flac], check=True)
        threading.Thread(target=server.serve_forever, daemon=True).start()
        try:
            inputs, ticket = work/"inputs.json", work/"ticket.json"
            args = ["--inputs", inputs, "--port", str(server.server_port)]
            settings = dict(mode="cover", style="folk", lyrics="hello", duration_seconds=1, seed=7)
            inputs.write_text(json.dumps(settings), "utf8")
            assert invoke(root, "plan", *args, "--reference", wav)["state"] == "planned"
            assert not submissions
            settings["mode"] = "original"
            inputs.write_text(json.dumps(settings), "utf8")
            assert invoke(root, "run", *args, "--ticket", ticket)["state"] == "submitted"
            invoke(root, "run", *args, "--ticket", ticket, status=1)
            assert len(submissions) == 1
            assert invoke(root, "status", "--ticket", ticket)["count"] == 1
            dest = work/"成品.flac"
            assert invoke(root, "export", "--ticket", ticket, "--output", dest, "--ffmpeg", ffmpeg)["seconds"] == 1
            assert dest.read_bytes() == flac.read_bytes()
            assert invoke(root, "cancel", "--ticket", ticket)["cancel_dispatched"]
            if len(sys.argv) > 3:
                env = dict(os.environ, AHS_YUE_PORT=str(server.server_port), AHS_YUE_WAV=str(wav),
                           AHS_YUE_ROOT=str(root.parents[1]), PATH=str(ffmpeg.parent)+os.pathsep+os.environ["PATH"])
                subprocess.run(["go", "test", "-count=1", "-v", *sys.argv[3:]], env=env, check=True)
        finally:
            server.shutdown()


if __name__ == "__main__":
    exercise(Path(sys.argv[1]).resolve(), Path(sys.argv[2]).resolve())
