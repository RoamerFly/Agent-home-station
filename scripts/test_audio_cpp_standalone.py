"""Check relocatable resources. Optional real run uses only a synthetic sentence."""
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile


def exercise(root, config=None):
    with tempfile.TemporaryDirectory(prefix="audio-cpp-") as tmp:
        folder = Path(tmp)/"本机 资源"
        folder.mkdir()

        def call(*args):
            process = subprocess.run([root.resolve()/"Tool.exe", *args], capture_output=True, timeout=320,
                                     env=dict(os.environ, PATH=""), cwd=tmp,
                                     creationflags=subprocess.CREATE_NO_WINDOW)
            assert process.returncode == 0, (process.stdout, process.stderr)
            return json.loads(process.stdout)

        if config is None:
            (folder/"models").mkdir()
            (folder/"models/example.gguf").write_bytes(b"synthetic-listing-only")
            (folder/"audio.json").write_text('{"models":"models"}', "utf8")
            moved = folder.rename(folder.with_name("新位置"))
            reply = call("models", "--config", moved/"audio.json")
            assert reply["models"] == ["example.gguf"] and not reply["engine_available"]
            return
        config = config.resolve()
        wav = folder/"试听.wav"
        sample = "你好，今天是星期一。"
        generated = call("synthesize", "--config", config, "--text", sample, "--output", wav)
        transcript = call("transcribe", "--config", config, "--input", wav)
        assert generated["seconds"] > 0 and transcript["text"].strip("。") == sample.strip("。"), transcript
        print(generated["sample_rate"], generated["seconds"], transcript["text"])


if __name__ == "__main__":
    exercise(*(Path(arg) for arg in sys.argv[1:]))
