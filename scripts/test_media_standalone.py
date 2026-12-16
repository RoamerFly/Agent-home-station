"""Exercise standalone media tools against a synthetic loopback provider."""
import base64
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import secrets
import subprocess
import sys
import tempfile
from threading import Thread
import wave


def exercise(root):
    key = secrets.token_hex(20)
    seen = []

    class Handler(BaseHTTPRequestHandler):
        def log_message(self, *args):
            pass

        def do_POST(self):
            assert self.headers.get("Authorization") == "Bearer " + key
            body = self.rfile.read(int(self.headers["Content-Length"]))
            seen.append(self.path)
            assert b"source1" not in body and b"media_ref" not in body
            kind = "application/json"
            if self.path == "/asr":
                assert audio.read_bytes() in body and self.headers["Content-Type"].startswith("multipart/form-data")
                data = json.dumps(dict(text="sample")).encode()
            elif self.path == "/audio":
                assert base64.b64encode(audio.read_bytes()) in body
                kind = "text/event-stream"
                data = b'data: {"choices":[{"delta":{"content":"test"},"finish_reason":"stop"}]}\n\ndata: [DONE]\n\n'
            elif self.path == "/json":
                assert base64.b64encode(audio.read_bytes()) in body
                data = json.dumps(dict(output={"text": "hello"})).encode()
            else:
                assert body.count(base64.b64encode(image.read_bytes())) == 2
                model = json.loads(body)["model"]
                text = "sample" if model != "echo" else key
                data = json.dumps(dict(choices=[dict(finish_reason="length", message=dict(content=text))],
                                       usage=dict(prompt_tokens=4, completion_tokens=1, total_tokens=5))).encode()
            self.send_response(200)
            self.send_header("Content-Type", kind)
            self.send_header("Content-Length", str(len(data)))
            self.end_headers()
            self.wfile.write(data)

    with ThreadingHTTPServer(("127.0.0.1", 0), Handler) as server, tempfile.TemporaryDirectory() as tmp:
        Thread(target=server.serve_forever, daemon=True).start()
        target = f"http://127.0.0.1:{server.server_port}"
        config = Path(tmp)/"模型服务.json"
        audio = Path(tmp)/"sample.wav"
        with wave.open(str(audio), "wb") as wav:
            wav.setparams((1, 2, 16000, 0, "NONE", ""))
            wav.writeframes(bytes(3200))
        image = Path(tmp)/"one.png"
        image.write_bytes(base64.b64decode("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="))
        settings = dict(vision_endpoint=target+"/image", vision_key=key, vision_model="sample",
                        asr_endpoint=target+"/asr", asr_key=key, asr_model="asr", asr_format="multipart",
                        audio_review_endpoint=target+"/audio", audio_review_key=key, audio_review_model="review")

        def call(*args, status=0):
            config.write_text(json.dumps(settings), "utf8")
            result = subprocess.run([root.resolve()/"Tool.exe", "--config", config, *args], cwd=tmp,
                                    env=dict(os.environ, PATH=""), capture_output=True, timeout=15)
            assert key.encode() not in result.stdout+result.stderr
            assert result.returncode == status, (result.stdout, result.stderr)
            return json.loads(result.stdout)

        try:
            reply = call("image", image, image, "--max-tokens", "1200")
            assert reply["usage"]["total_tokens"] == 5 and len(reply["sources"]) == 2
            assert reply["status"] == "partial" and reply["requested_max_tokens"] == 1200
            assert call("transcribe", audio)["text"] == "sample"
            assert call("audio", audio)["observation"] == "test"
            settings.update(asr_format="json", asr_endpoint=target+"/json", vision_model="echo")
            assert call("transcribe", audio)["text"] == "hello"
            assert call("image", image, image, status=1)["error"] == "provider_reflected_secret"
            assert seen == ["/image", "/asr", "/audio", "/json", "/image"]
        finally:
            server.shutdown()


if __name__ == "__main__":
    exercise(Path(sys.argv[1]))
