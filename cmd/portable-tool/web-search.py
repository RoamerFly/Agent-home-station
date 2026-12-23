import argparse
from functools import partial
from pathlib import Path
import sys

sys.path.insert(0, str(Path(__file__).resolve().parent))
import main
from public_read import get_public, options, run


def execute(argv, get=partial(get_public, "page")):
    parser = argparse.ArgumentParser(prog="Tool.exe", description="公开网页检索与读取")
    actions = parser.add_subparsers(dest="action", required=True)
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
    if args.get("max_bytes", 1) > 4 << 20:
        raise ValueError("page_transport_limit_exceeded")
    for name in ("max_bytes", "timeout_seconds", "count", "limit", "offset"):
        if name in args and args[name] < (0 if name == "offset" else 1):
            raise ValueError("invalid_" + name)
    if action == "discover":
        args["source"] = dict(id="rss", name="RSS", type="rss", kind="text",
                              enabled=True, url=args.pop("url"))
        return main.discover(args, get)
    if action == "search":
        return main.search(args, get)
    return main.fetch(args, get)


def prompt():
    action = {"1": "read", "2": "search", "3": "discover"}.get(
        input("1 读取网页   2 公开搜索   3 读取订阅源\n请输入序号 ").strip())
    if not action:
        raise ValueError("invalid_action")
    label = "将发送到公共搜索引擎的关键词 " if action == "search" else "公开网址 "
    return [action, "--", input(label).strip()]


if __name__ == "__main__":
    sys.exit(run(execute, sys.argv[1:], prompt))
