"""Exercise two Windows preview sets in a temporary per-user installation."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import subprocess
import tempfile


def snapshot(folder):
    meta = json.loads((folder / "app.json").read_bytes())
    binary = folder / meta["standalone"]["entrypoint"]
    with binary.open("rb") as handle:
        return meta["source_revision"], hashlib.file_digest(handle, "sha256").hexdigest()


def verify(previous, current):
    def revision(path):
        return json.loads((path / "组件兼容性.json").read_bytes())["source_revision"]

    old, new = revision(previous), revision(current)
    assert old != new
    with tempfile.TemporaryDirectory(prefix="ahs-upgrade-") as tmp:
        root = Path(tmp) / "组合安装"
        env = dict(os.environ, LOCALAPPDATA=tmp, USERPROFILE=tmp)

        def run(package, pick, *args):
            subprocess.run([package / "安装组件.exe", "--pick", pick, "--to", root, *args],
                           env=env, check=True, creationflags=subprocess.CREATE_NO_WINDOW, timeout=90)

        apps = ["bilibili", "douyin", "wechat"]
        run(previous, ",".join(apps))
        receipt = root / "data" / "receipt.txt"
        receipt.parent.mkdir(exist_ok=True)
        for app in apps:
            folder = root / "applications" / app
            before = snapshot(folder)
            assert before[0] == old
            run(current, app, "--action", "update", "--verify-start")
            assert snapshot(folder)[0] == new
            receipt.write_text("after-" + app, encoding="utf8")
            run(current, app, "--action", "rollback")
            assert before == snapshot(folder) and receipt.read_text(encoding="utf8") == "after-" + app
            run(current, app, "--action", "remove")
            assert not folder.exists()
            run(current, app, "--action", "restore")
            assert before == snapshot(folder) and receipt.read_text(encoding="utf8") == "after-" + app
            print(app, "upgrade, rollback, remove and restore PASS", flush=True)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--previous", type=Path, required=True)
    parser.add_argument("--current", type=Path, required=True)
    options = parser.parse_args()
    verify(options.previous.resolve(strict=True), options.current.resolve(strict=True))
