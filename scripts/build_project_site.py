"""Generate the Windows project page and handbook in a clean publishing directory."""
from html import escape
from pathlib import Path
import re
import shutil

from build_handbook import CHAPTERS, REPO, build, page_link

ROOT = Path(__file__).resolve().parents[1]
SITE = ROOT / "site"
OUTPUT = ROOT / "dist" / "pages"


def render(readme):
    links = re.findall(r"\[([^\]]+)\]\((" + re.escape(REPO) + r"/releases/download/[^)]+)\)", readme)
    downloads = {url.split("/")[-1]: (label, url) for label, url in links}
    tags = {url.split("/")[-2] for _, url in links}
    if len(tags) != 1 or len(downloads) != 19:
        raise ValueError("Expected a single release with 17 components, setup and checksums")
    tag = tags.pop()
    version = re.fullmatch(r"v(\d+\.\d+\.\d+)", tag)
    if not version:
        raise ValueError("Expected a semantic release tag")
    release = REPO + "/releases/tag/" + tag
    assets = {}
    items = []
    for filename, (label, url) in downloads.items():
        if filename == f"Windows-Setup-{version[1]}.zip":
            assets["SETUP"] = url
            continue
        if filename == "SHA256SUMS.txt":
            assets["CHECKSUMS"] = url
            continue
        if filename.startswith("AgentHomeStation-"):
            title, label_version = "基础工作站", version[1]
            hint = "聊天、记忆、项目目录与 AI 配置"
        else:
            title, label_version = label.rsplit(" ", 1)
            line = next(line for line in readme.splitlines() if url in line and line.startswith("|"))
            hint = line.split("|")[-2].strip()
        if label_version != version[1] or not filename.endswith(f"-{version[1]}-Windows-x64.zip"):
            raise ValueError(f"Version mismatch: {filename}")
        group = "tools" if filename.startswith("Tool-") else "core"
        items.append(f'<a class="package" data-kind="{group}" href="{escape(url)}">'
                     f'<strong>{escape(title)}<small>{escape(label_version)}</small></strong>'
                     f'<span>{escape(hint)}</span><b>ZIP ↓</b></a>')
    if len(items) != 17 or len(assets) != 2:
        raise ValueError("Missing Windows packages")
    page = (SITE / "index.html").read_text(encoding="utf-8")
    for marker, value in dict(assets, PREVIEW_VERSION=tag, RELEASE=release, CATALOG="\n".join(items)).items():
        page = page.replace(marker, value)
    return page


if __name__ == "__main__":
    html = render((ROOT / "README.md").read_text(encoding="utf-8"))
    OUTPUT.mkdir(parents=True, exist_ok=True)
    allowed = {page_link(slug, "pages") for slug in CHAPTERS}
    allowed.update({"index.html", "home.css", "home.js", "whale.webp", ".nojekyll"})
    for file in OUTPUT.iterdir():
        if file.name not in allowed or file.is_symlink() or not file.is_file():
            raise SystemExit(f"Unexpected publishing entry: {file.name}")
    build("pages", OUTPUT)
    for name in ("home.css", "home.js"):
        shutil.copyfile(SITE / name, OUTPUT / name)
    shutil.copyfile(ROOT / "internal/stationui/static/whale-girl-cutout.webp", OUTPUT / "whale.webp")
    (OUTPUT / "index.html").write_text(html, encoding="utf-8")
