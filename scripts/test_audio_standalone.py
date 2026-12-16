"""Run the standalone and MCP entries from the same isolated audio-workshop."""
import argparse
from hashlib import sha256
import json
import os
from pathlib import Path
import struct
import subprocess
import tempfile
import wave


def exercise(package):
    exe = package / "Tool.exe"
    with tempfile.TemporaryDirectory(prefix="音频 测试-") as tmp:
        work = Path(tmp)
        source, output = work / "原始 音频.wav", work / "单声道.wav"
        with wave.open(str(source), "wb") as w:
            w.setparams((2, 2, 8000, 0, "NONE", ""))
            w.writeframes(b"".join(struct.pack("<hh", n, n + 2) for n in range(8000)))
        fingerprint = sha256(source.read_bytes()).hexdigest()
        opts = dict(cwd=work, env=dict(SystemRoot=os.environ["SystemRoot"], TEMP=tmp, PATH="",
                                       LOCALAPPDATA=tmp, USERPROFILE=tmp),
                    capture_output=True, timeout=60, creationflags=subprocess.CREATE_NO_WINDOW)
        args = [exe, "--input", source, "--output", output, "--start", "0.25",
                "--duration", "0.125", "--channels", "mono"]
        run = subprocess.run(args, **opts)
        assert run.returncode == 0, (run.stdout, run.stderr)
        result = json.loads(run.stdout)
        assert result["ok"] and result["coverage"]["frames"] == 1000
        assert result["input_sha256"] == fingerprint
        actual = output.read_bytes()
        assert result["outputs"][0]["sha256"] == sha256(actual).hexdigest()
        with wave.open(str(output)) as w:
            assert w.getparams()[:4] == (1, 2, 8000, 1000)
            assert w.readframes(1000) == struct.pack("<1000h", *range(2001, 3001))
        duplicate = subprocess.run(args, **opts)
        assert duplicate.returncode and json.loads(duplicate.stdout)["error"] == "audio_output_exists"
        assert output.read_bytes() == actual and sha256(source.read_bytes()).hexdigest() == fingerprint

        dest = work / "任务成品"
        item = dict(path=str(source), mime_type="audio/wav", sha256=fingerprint, artifact_id="approved")
        arguments = dict(artifact=dict(artifact_id="approved", sha256=fingerprint), start_seconds=0.25,
                         duration_seconds=0.125, channels="mono", filename="clip.wav")
        frames = [{"id": 1, "method": "initialize"},
                  {"id": 2, "method": "tools/call", "params": {
                      "name": "audio.prepare", "arguments": arguments,
                      "_meta": {"station/audio": {"input": item, "output_dir": str(dest)}}}}]
        payload = "".join(json.dumps(dict(frame, jsonrpc="2.0")) + "\n" for frame in frames)
        mcp = subprocess.run([package / "runtime/python/python.exe", "-I", "-B", "-X", "utf8",
                              package / "runtime/main.py"], input=payload.encode(), check=True, **opts)
        reply = json.loads(mcp.stdout.splitlines()[-1])["result"]
        assert reply["ok"] and reply["coverage"] == result["coverage"]
        assert (dest / "clip.wav").read_bytes() == actual
        print("PASS isolated Tool.exe and MCP, matching 1000 PCM frames, original and existing output preserved")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("package", type=Path)
    exercise(parser.parse_args().package.resolve(strict=True))
