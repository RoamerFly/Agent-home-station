import argparse
import base64
import subprocess
import os
import re
import tempfile
import json
from functools import partial
from pathlib import Path
import sys

sys.path.insert(0, str(Path(__file__).resolve().parent))
import main
from public_read import get_public, options, run


def execute(argv, get=partial(get_public, "page")):
    parser = argparse.ArgumentParser(prog="Tool.exe", description="公开网页检索与读取")
    actions = parser.add_subparsers(dest="action", required=True)
    research = actions.add_parser("research", help="公开联合检索，传入 JSON 请求或 - 从标准输入读取")
    research.add_argument("request")
    research.add_argument("--reference-file", help="本地参考图，仅在本机比较")
    research.add_argument("--gallery", help="本机图库名，仅存公开目录特征，24 小时内可查")
    session = actions.add_parser("session", help="本人授权的临时购物窗口")
    session.add_argument("target", help="商品 HTTPS 链接，或 1688、taobao、alibaba、lens")
    session.add_argument("--seconds", type=int, default=180)
    read = actions.add_parser("read", help="读取网页正文")
    read.add_argument("url")
    options(read)
    search = actions.add_parser("search", help="向公共搜索引擎提交关键词")
    search.add_argument("query")
    search.add_argument("--count", type=int)
    search.add_argument("--source", choices=["bilibili", "alibaba"], help="限定 B 站视频或阿里巴巴公开目录（英文品类词）")
    options(search, digest=False)
    discover = actions.add_parser("discover", help="读取 RSS 或 Atom 订阅源")
    discover.add_argument("url")
    options(discover, network=False, digest=False)
    args = {k: v for k, v in vars(parser.parse_args(argv)).items() if v is not None}
    action = args.pop("action")
    if action == "session":
        if not sys.stdin.isatty():
            raise ValueError("interactive_console_required")
        proc = subprocess.run([Path(__file__).with_name("ReadPublic.exe"), "--owner-session",
                               args["target"], str(args["seconds"])], stdout=subprocess.PIPE, check=True)
        return json.loads(proc.stdout)
    if action == "research":
        raw = sys.stdin.read() if args["request"] == "-" else args["request"]
        request = {"kind": "research", "research": json.loads(raw)}
        gallery = None
        if "gallery" in args:
            if not re.fullmatch(r"[A-Za-z0-9_-]{1,48}", args["gallery"]):
                raise ValueError("invalid_gallery_name")
            directory = Path(os.environ["LOCALAPPDATA"]) / "AgentHomeStation" / "web-search"
            directory.mkdir(parents=True, exist_ok=True)
            gallery = directory / ("catalog-" + args["gallery"] + ".json")
            if gallery.exists() and (gallery.is_symlink() or gallery.stat().st_size > 8 << 20):
                raise ValueError("invalid_gallery")
            request["gallery"] = json.loads(gallery.read_bytes()) if gallery.exists() else {}
        if args.get("reference_file"):
            with open(args["reference_file"], "rb") as f:
                data = f.read((8 << 20) + 1)
            if not data or len(data) > 8 << 20:
                raise ValueError("invalid_reference")
            request["reference"] = base64.b64encode(data).decode()
        proc = subprocess.run([Path(__file__).with_name("ReadPublic.exe")], input=json.dumps(request).encode(),
                              capture_output=True, check=True, creationflags=subprocess.CREATE_NO_WINDOW)
        result = json.loads(proc.stdout)
        data = result.pop("_gallery", None)
        if gallery and data and result.get("ok") and (request["research"].get("query") or request["research"].get("queries") or request["research"].get("urls")):
            with tempfile.NamedTemporaryFile(dir=directory, delete=False) as handle:
                handle.write(json.dumps(data, ensure_ascii=False).encode())
            try:
                os.replace(handle.name, gallery)
            finally:
                Path(handle.name).unlink(missing_ok=True)
        return result
    if args.get("max_bytes", 1) > 4 << 20:
        raise ValueError("page_transport_limit_exceeded")
    for name in ("max_bytes", "timeout_seconds", "count", "limit", "offset"):
        if name in args and args[name] < (0 if name == "offset" else 1):
            raise ValueError("invalid_" + name)
    reads = 0
    def counted(*params):
        nonlocal reads
        reads += 1
        return get(*params)
    def size(value):
        s = json.dumps(value, ensure_ascii=False, separators=(",", ":"))
        return (len(s.encode()) + len(s) + 4) // 5
    result = None
    if action == "discover":
        args["source"] = dict(id="rss", name="RSS", type="rss", kind="text",
                              enabled=True, url=args.pop("url"))
        result = main.discover(args, counted)
    elif action == "search":
        result = main.search(args, counted)
    else:
        result = main.fetch(args, counted)
    result["stats"] = dict(tool_calls=1, reads=reads, model_tokens=0,
                           estimated_input_tokens=size(args), estimated_output_tokens=size(result))
    return result


def prompt():
    action = {"1": "read", "2": "search", "3": "discover", "4": "research", "5": "session"}.get(
        input("1 读取网页   2 公开搜索   3 读取订阅源   4 联合检索   5 本人授权购物及在线识图\n请输入序号 ").strip())
    if not action:
        raise ValueError("invalid_action")
    if action == "session":
        return ["session", input("输入商品链接或 1688、taobao、alibaba、lens ").strip()]
    if action == "research":
        mode = input("类型 web/news/papers/patents/policy/docs/business/media/research/products/images/page（默认 web） ").strip() or "web"
        params = {"mode": mode}
        if mode == "page":
            params["urls"] = [input("公开网址 ").strip()]
            params["render"] = "auto"
        else:
            params["query"] = input("公开检索词 ").strip()
        cmd = [action, json.dumps(params)]
        if mode in ("images", "products"):
            ref = input("本机参考图片路径（可留空） ").strip().strip('"')
            gallery = input("保存或查找本机图库名称（英文或数字，可留空） ").strip()
            if ref:
                cmd += ["--reference-file", ref]
            if gallery:
                cmd += ["--gallery", gallery]
        return cmd
    label = "将发送到公共搜索引擎的关键词 " if action == "search" else "公开网址 "
    return [action, "--", input(label).strip()]


if __name__ == "__main__":
    sys.exit(run(execute, sys.argv[1:], prompt))
