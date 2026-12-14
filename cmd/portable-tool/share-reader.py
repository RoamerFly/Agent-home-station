import argparse
from functools import partial
from pathlib import Path
import sys
from urllib.parse import urlsplit

sys.path.insert(0, str(Path(__file__).resolve().parent))
import main
from public_read import get_public, options, run


def execute(argv, get=partial(get_public, "share")):
    parser = argparse.ArgumentParser(prog="Tool.exe", description="解析公开分享链接")
    parser.add_argument("action", choices=["resolve", "channels"])
    parser.add_argument("url")
    parser.add_argument("--video-required", action="store_true")
    parser.add_argument("--candidate-offset", type=int)
    parser.add_argument("--candidate-limit", type=int)
    options(parser)
    args = {k: v for k, v in vars(parser.parse_args(argv)).items() if v is not None}
    source = urlsplit(args["url"])
    if (args.pop("action") == "channels" or source.hostname == "channels.weixin.qq.com"
            or (source.hostname == "weixin.qq.com" and source.path.startswith("/sph/"))):
        raise ValueError("wechat_channels_requires_wechat")
    return main.parser.resolve(args, get)


def prompt():
    return ["resolve", "--", input("请输入公开分享链接 ").strip()]


if __name__ == "__main__":
    sys.exit(run(execute, sys.argv[1:], prompt))
