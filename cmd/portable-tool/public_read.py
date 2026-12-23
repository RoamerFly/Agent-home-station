"""Shared console and anonymous transport for the two standalone readers."""
import json
from pathlib import Path
import re
import subprocess


def get_public(kind, url, maximum, timeout):
    request = dict(kind=kind, url=url, max_bytes=maximum, timeout_seconds=timeout)
    try:
        result = subprocess.run([Path(__file__).with_name("ReadPublic.exe")],
                                input=json.dumps(request).encode(), capture_output=True, check=True,
                                creationflags=subprocess.CREATE_NO_WINDOW)
        return json.loads(result.stdout)
    except (OSError, subprocess.CalledProcessError, ValueError):
        return {"ok": False, "error": "reader_unavailable"}


def options(parser, *, network=True, digest=True):
    parser.add_argument("--offset", type=int, help="起始位置，从 0 开始")
    parser.add_argument("--limit", type=int, help="最多返回字符数或条目数")
    if digest:
        parser.add_argument("--expected-sha256", help="续读时核对上次的内容摘要")
    if network:
        parser.add_argument("--max-bytes", type=int, help="每次请求字节上限，最高 4194304")
        parser.add_argument("--timeout-seconds", type=int, help="每次请求的超时秒数")


MANUAL = {
    "product_login_required": "页面需要登录，请在自己的浏览器中打开原链接操作，或提供其他公开链接。",
    "verification_required": "页面需要人工验证，请在自己的浏览器中打开原链接操作，或提供其他公开链接。",
}
MANUAL["http_401"] = MANUAL["product_login_required"]


def display(result):
    messages = {"wechat_channels_requires_wechat": "视频号需要微信账号授权，请在微信工作台打开。",
                "reader_unavailable": "无法启动读取器，请重新解压完整工具包。",
                "product_page_unavailable": "商品页跳转到维护页或其他页面，未取得详情。",
                "catalog_keywords_required": "请输入英文品类词，词间用空格或短横线分隔。",
                "search_no_relevant_results": "没有匹配的结果，请尝试其他关键词。",
                "search_sources_unavailable": "公开搜索服务暂时不可用。",
                "page_transport_limit_exceeded": "公开页面单次读取最多 4194304 字节。"}
    if not result.get("ok"):
        code = result.get("error", "public_read_failed")
        print(MANUAL.get(code) or messages.get(code, "读取失败，错误码 " + code))
        return

    def line(text):
        print("".join(c for c in str(text) if c.isprintable() or c == "\n"))

    line(result.get("title") or result.get("query") or "公开来源")
    line(result.get("source_url") or result.get("source") or result.get("url") or result.get("mode", ""))
    if result.get("text"):
        line(result["text"])
    if result.get("total_candidates"):
        print(f"找到 {result['total_candidates']} 个媒体候选，尚未下载或观看。")
    for item in result.get("items", result.get("candidates", [])):
        line(item["title"])
        if result.get("mode"):
            line(" ".join(str(item[k]) for k in ("currency", "price", "unit", "seller", "summary") if item.get(k)))
            if item.get("image"):
                line(item["image"])
        line(item.get("url") or item.get("link") or "")
    if result.get("next_offset") is not None:
        print("JSON 续读参数 offset" if result.get("mode") else "命令行续读参数 --offset", result["next_offset"])
    if result.get("next_scan_offset") is not None:
        print("继续比图参数 scan_offset", result["next_scan_offset"])
    if result.get("stats"):
        s = result["stats"]
        print("读取", s.get("reads", 0), "次，比图", s.get("compared", 0), "张，工具模型 Token", s.get("model_tokens", 0), "，预计回传 Token", s.get("estimated_output_tokens", 0))
    if result.get("mode") and result.get("partial"):
        if any(x.get("error") in MANUAL and x.get("source") in ("page", "detail") for x in result["sources"]):
            line("部分页面需要登录或人工验证，请在自己的浏览器中打开原链接操作。")
        line("部分来源不可用 " + " ".join(x["source"] + "=" + x["error"] for x in result["sources"] if x.get("error")))


def run(execute, argv, prompt):
    interactive = not argv
    try:
        if interactive:
            argv = prompt()
        result = execute(argv)
    except ValueError as exc:
        code = str(exc)
        result = {"ok": False, "error": code if re.fullmatch(r"[a-z0-9_]{1,96}", code) else "invalid_input"}
    except (KeyboardInterrupt, EOFError):
        return 1
    except Exception:
        # Do not echo private media locators or remote response bodies.
        result = {"ok": False, "error": "public_parse_failed"}
    if result.get("error") in MANUAL:
        result["notice"] = MANUAL[result["error"]]
    if interactive:
        display(result)
        try:
            input("\n按回车关闭。")
        except (EOFError, KeyboardInterrupt):
            pass
    else:
        print(json.dumps(result, ensure_ascii=False))
    return 0 if result.get("ok") else 1
