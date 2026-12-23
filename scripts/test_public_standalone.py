"""Check a packaged public reader without contacting a live search provider."""
import base64
import json
import os
from pathlib import Path
import subprocess
import sys


def fixture(key):
    import standalone
    url = "https://example.com/article"
    text = "Sample public article. " * 12

    def get(target, maximum, timeout):
        if target == url:
            kind, content = "text/html", f"<title>Test</title><p>{text}</p>"
        else:
            kind = "application/rss+xml"
            content = (f"<rss><channel><item><title>Test article</title><link>{url}</link>"
                       "<description>Test article</description></item></channel></rss>")
        return dict(ok=True, url=target, content_type=kind,
                    body_base64=base64.b64encode(content.encode()).decode())

    def call(*args):
        return standalone.execute(args, get)

    if key == "web-search":
        action, digest = "read", "sha256"
        assert call("search", "Test article")["items"][0]["url"] == url
        assert call("discover", "https://example.com/rss")["candidates"][0]["url"] == url
    else:
        action, digest = "resolve", "content_sha256"
    first = call(action, url, "--limit", "7")
    assert first["next_offset"] == 7
    more = call(action, url, "--offset", "7", "--expected-sha256", first[digest])
    assert more["complete"] and first["text"] + more["text"] == text.strip()


def exercise(root):
    root = root.resolve()
    key = root.name
    env = dict(os.environ, PATH="")
    if key == "web-search":
        for exe, args in [(root / "Tool.exe", ["session", "1688"]),
                          (root / "runtime/ReadPublic.exe", ["--owner-session", "1688", "1"])]:
            rejected = subprocess.run([exe, *args], input=b"", capture_output=True, env=env, timeout=15)
            assert rejected.returncode == 2, rejected
        args, expected = ["read", "http://127.0.0.1/"], "private_destination"
    else:
        args, expected = ["resolve", "https://weixin.qq.com/sph/example"], "wechat_channels_requires_wechat"
    result = subprocess.run([root / "Tool.exe", *args], capture_output=True, env=env, timeout=15)
    assert result.returncode == 1 and json.loads(result.stdout)["error"] == expected, result
    subprocess.run([root / "runtime/python/python.exe", "-I", "-B", "-X", "utf8",
                    Path(__file__).resolve(), "--fixture", root], env=env, timeout=15, check=True)


if __name__ == "__main__":
    package = Path(sys.argv[-1])
    if sys.argv[1] == "--fixture":
        sys.path.insert(0, str(package / "runtime"))
        fixture(package.name)
    else:
        exercise(package)
