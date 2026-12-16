"""Synthetic backend for owner CLI integration. No voice weights or network."""
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import wave


def prepare_fixture(root):
    (root / "infer").mkdir(parents=True)
    (root / "tools/pymss").mkdir(parents=True)
    backend = """
import sys, shutil
from pathlib import Path
def get(flag):
    return sys.argv[sys.argv.index(flag)+1]
source = Path(get("--input"))
target = Path(get("--output"))
"""
    (root / "infer/cli.py").write_text(backend + """
assert get("--model").endswith("a.pth") and get("--pitch") == "-2"
assert get("--index").endswith("added.index") and get("--speaker-id") == "3"
shutil.copyfile(source, target)
""", "utf8")
    (root / "tools/pymss/cli.py").write_text(backend + """
def download_model():
    Path("download-attempt").touch()
def main():
    if sys.argv[2] == "missing.pth":
        download_model()
    assert get("--wav-bit-depth") == "PCM_16"
    assert get("--param") == "batch_size=2" and get("--device") == "cpu"
    for name in ("vocals.wav", "music.wav"):
        shutil.copyfile(source, target/name)
""", "utf8")
    row = dict(id="demo", model="a.pth", index="added.index", speaker_id=3)
    config = dict(python=sys.executable, project=".", profiles=[row, dict(row, id="private-voice")], separation_models="separation")
    (root / "rvc.json").write_text(json.dumps(config), "utf8")
    for name in ("a.pth", "added.index"):
        (root / name).write_bytes(b"synthetic")
    with wave.open(str(root / "input.wav"), "wb") as f:
        f.setparams((1, 2, 16000, 0, "NONE", ""))
        f.writeframes(bytes(3200))

    (root / "separation").mkdir()
    (root / "separation/MGM_MAIN_v4.pth").write_bytes(b"synthetic separator")


def exercise(package):
    exe = package.resolve() / "Tool.exe"
    with tempfile.TemporaryDirectory() as tmp:
        root = Path(tmp) / "模型 目录"
        prepare_fixture(root)

        def call(*args, ok=True):
            p = subprocess.run([exe, *args, "--config", "rvc.json"], cwd=root, capture_output=True, timeout=15)
            result = json.loads(p.stdout)
            assert (p.returncode == 0) == result["ok"] == ok, (result, p.stderr)
            return result

        version = call("voices")["voices"][0]["version"]
        args = ("convert", "--voice", "demo", "--input", "input.wav", "--pitch", "-2", "--version", version)
        done = call(*args, "--output", "新音频.wav")
        assert done["version"] == version and done["files"][0]["seconds"] == 0.1
        assert call("status", "--job", done["job"]["job_id"])["job"]["status"] == "completed"
        (root / "added.index").write_bytes(b"changed")
        call(*args, "--output", "stale.wav", ok=False)
        assert not (root / "stale.wav").exists()
        parts = ("separate", "--input", "input.wav", "--device", "cpu", "--param", "batch_size=2")
        assert len(call(*parts, "--output", "分轨")["files"]) == 2
        assert (root / "分轨/vocals.wav").is_file()
        call(*parts, "--output", "missing", "--model", "missing.pth", ok=False)
        assert not (root / "download-attempt").exists() and not (root / "missing").exists()


if __name__ == "__main__":
    exercise(Path(sys.argv[1]))
