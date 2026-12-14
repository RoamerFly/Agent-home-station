"""Test the shipped control script with synthetic weights and a fake TTS module."""
import json
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile


def prepare_fixture(package, root):
    root.mkdir()
    shutil.copyfile(package / "runtime/control/gpt_sovits.py", root / "runner.py")
    for model in ("chinese-roberta-wwm-ext-large", "chinese-hubert-base"):
        (root / model).mkdir()
        (root / model / "config.json").write_text("{}")
    tts = root / "GPT_SoVITS/TTS_infer_pack"
    tts.mkdir(parents=True)
    (tts / "TTS.py").write_text("""
from types import SimpleNamespace
import time
torchaudio = SimpleNamespace(load=None)
class TTS_Config:
    def __init__(self, settings):
        self.version = settings["custom"]["version"]
class TTS:
    def __init__(self, configs):
        self.configs = configs
    def run(self, request):
        assert request["speed_factor"] == 1.25 and request["text_lang"] == "all_zh"
        if request["text"] == "wait":
            time.sleep(30)
        yield 16000, bytes(3200)
""")
    (root / "torch.py").write_text("")
    (root / "numpy.py").write_text("def concatenate(chunks): return chunks[0]")
    (root / "soundfile.py").write_text("""
import wave
from types import SimpleNamespace
def write(path, data, rate, subtype):
    with wave.open(str(path), "wb") as f:
        f.setparams((1, 2, rate, 0, "NONE", ""))
        f.writeframes(data)
def info(path):
    return SimpleNamespace(frames=1600, duration=0.1)
""")
    for name in ("a.ckpt", "b.pth", "sample.wav", "prompt.txt"):
        (root / name).write_text("synthetic", "utf8")
    row = dict(id="demo", label="测试", gpt="a.ckpt", sovits="b.pth", reference="sample.wav",
               prompt="prompt.txt", text_language="all_zh", prompt_language="all_zh")
    settings = dict(schema_version=1, enabled=True, device="cpu", python=sys.executable,
                    project=".", base_models=".", packages=".", media=".", nltk_data=".",
                    runner="runner.py", voices=[row, dict(row, id="private-voice", label="未授权样例")])
    (root / "draft.json").write_text(json.dumps(settings), "utf8")


def exercise(package):
    exe = package.resolve() / "Tool.exe"
    with tempfile.TemporaryDirectory() as tmp:
        root = Path(tmp) / "语音 测试"
        prepare_fixture(package, root)

        def command(action, *args):
            config = "draft.json" if action == "register" else "mine.json"
            return [exe, action, "--config", config, *args]

        def call(*args, ok=True):
            p = subprocess.run(command(*args), cwd=root, capture_output=True, timeout=15)
            result = json.loads(p.stdout)
            assert (p.returncode == 0) == result["ok"] == ok, (result, p.stderr)
            return result

        call("register", "--output", "mine.json")
        root = root.rename(root.with_name("已移动"))
        assert call("voices")["voices"][0]["voice_id"] == "demo"
        args = ("synthesize", "--voice", "demo", "--speed", "1.25", "--output", "测试.wav", "--text")
        receipt = call(*args, "测试")
        assert receipt["seconds"] == 0.1 and (root / "测试.wav").is_file()
        assert call("status", "--job", receipt["job"]["job_id"])["job"]["status"] == "completed"
        (root / "测试.wav").unlink()
        with subprocess.Popen(command(*args, "wait"), cwd=root, stdout=subprocess.PIPE, stderr=subprocess.PIPE) as p:
            try:
                job = p.stderr.readline().decode().strip().split()[-1]
                assert call("cancel", "--job", job)["job"]["status"] == "cancelling"
                assert json.loads(p.communicate(timeout=6)[0])["job"]["status"] == "cancelled"
            finally:
                if p.poll() is None:
                    p.kill()
        assert not (root / "测试.wav").exists()
        (root / "prompt.txt").write_text("changed")
        call(*args, "测试", ok=False)
        assert not (root / "测试.wav").exists()


if __name__ == "__main__":
    exercise(Path(sys.argv[1]))
