"""Exercise the installed links without opening any desktop or account."""
import hashlib
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import time
import zipfile

from test_windows_workbench_discovery import discover
from test_windows_component_tasks import invoke


def exercise(folder):
    installer = folder / "安装组件.exe"
    tool = "project-development"
    with tempfile.TemporaryDirectory() as tmp:
        work = Path(tmp)
        home = work / "工作台 组合"
        app = home / "applications/bilibili/Bilibili.exe"

        def install(*args):
            p = subprocess.run([installer, *args, "--to", home], capture_output=True,
                               creationflags=subprocess.CREATE_NO_WINDOW, timeout=60)
            assert p.returncode == 0, p.stderr.decode("utf8", "replace")

        def change(action):
            install("--action", action, "--pick", tool)

        install("--pick", "bilibili")
        with zipfile.ZipFile(next(folder.glob("Tool-project-development-*"))) as archive:
            archive.extractall(work)
        src = (work / tool).rename(work / "外部 开发")
        pin = hashlib.sha256((src / "Tool.exe").read_bytes()).hexdigest()
        install("--action", "register", "--from", src)
        assert not (home / "publictools" / tool).exists()
        report = discover(app, "bilibili", home)
        assert len(report["tools"]) == 1 and report["tools"][0]["external"]
        assert "外部 开发" not in json.dumps(report, ensure_ascii=False)
        raw = b"component-control"
        (home / "输入 样例.bin").write_bytes(raw)
        req = dict(protocol=1, caller="bilibili", tool=tool, task_id="sample-1", action="submit",
                   operation="project.digest", resources=["input"],
                   parameters=dict(offset=0, length=len(raw), page_bytes=64))
        flags = ("--project-task", "--approved-sha256", pin)
        receipt = invoke(app, home, req, *flags)
        assert receipt["artifacts"][0]["sha256"] == hashlib.sha256(raw).hexdigest()
        change("disable")
        assert not discover(app, "bilibili", home)["tools"]
        invoke(app, home, dict(req, task_id="sample-2"), *flags, fail=True)
        for action in ("status", "cancel"):
            ctrl = dict(protocol=1, caller="bilibili", tool=tool, task_id="sample-1", action=action)
            assert invoke(app, home, ctrl, *flags) == dict(receipt, reused=True)
        old = home
        # Windows may briefly keep the just-exited workbench image open.
        # Retry only the directory rename. Never repeat a task or overwrite.
        target = work / "迁移后 组合"
        deadline = time.monotonic() + 5
        while True:
            try:
                home = old.rename(target)
                break
            except PermissionError as exc:
                if exc.winerror not in (5, 32) or target.exists() or time.monotonic() >= deadline:
                    raise
                time.sleep(0.1)
        app = home / app.relative_to(old)
        install("--action", "rebind", "--from", old)
        assert not discover(app, "bilibili", home)["tools"]
        change("enable")
        assert len(discover(app, "bilibili", home)["tools"]) == 1
        moved = src.rename(work / "moved")
        assert not discover(app, "bilibili", home)["tools"]
        change("unregister")
        assert (moved / "Tool.exe").is_file()
        assert not discover(app, "bilibili", home)["tools"]


if __name__ == "__main__":
    exercise(Path(sys.argv[1]).resolve())
