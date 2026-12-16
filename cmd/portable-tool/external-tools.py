"""Owner-only CLI. Managed invocations still enter runtime/main.py directly."""
import argparse
from contextlib import nullcontext
from hashlib import sha256
import json
from pathlib import Path
import re
import subprocess
import sys

sys.path.insert(0, str(Path(__file__).resolve().parent))
import main


def parse(argv):
    parser = argparse.ArgumentParser(prog="Tool.exe", description="按指定登记文件调用外部工具")
    parser.add_argument("--config", required=True, help="本机登记 JSON 文件路径")
    commands = parser.add_subparsers(dest="phase", required=True)
    commands.add_parser("list", help="列出启用的同步工具、异步任务和 HTTP MCP 服务")
    for phase in ("call", "start", "mcp-call"):
        command = commands.add_parser(phase)
        if phase == "mcp-call":
            command.add_argument("server")
        command.add_argument("tool")
        command.add_argument("--input", type=Path, help="JSON 对象参数文件")
        if phase == "start":
            command.add_argument("--ticket", required=True, type=Path, help="保存任务凭据的新文件")
    for phase in ("poll", "cancel"):
        command = commands.add_parser(phase)
        command.add_argument("ticket", type=Path, help="提交时保存的任务文件")
    listing = commands.add_parser("mcp-list")
    listing.add_argument("server")
    listing.add_argument("--cursor")
    return {k: v for k, v in vars(parser.parse_args(argv)).items() if v is not None}


def request(params, raw_args):
    # Preserve original numeric lexemes, even for very large provider IDs.
    payload = json.dumps(params)[:-1] + ',"arguments":' + raw_args + '}'
    reply = subprocess.run([Path(__file__).with_name("ExternalHost.exe")], input=payload.encode(),
                           capture_output=True, check=True, creationflags=subprocess.CREATE_NO_WINDOW)
    data = json.loads(reply.stdout)
    if "error" in data:
        raise ValueError(data["error"])
    return data


def execute(argv):
    params = parse(argv)
    phase = params["phase"]
    path, source = params.pop("ticket", None), params.pop("input", None)
    raw = source.read_text("utf-8-sig") if source else "{}"
    args = json.loads(raw)
    if not isinstance(args, dict):
        raise ValueError("invalid_arguments")
    if phase in ("poll", "cancel"):
        saved = json.loads(path.read_bytes())
        params.update(revision=saved["revision"], ticket=saved["ticket"], tool=saved["ticket"]["tool"])
    with path.open("x", encoding="utf8") if phase == "start" else nullcontext() as target:
        data = request(params, raw)
        if phase == "list":
            return data
        digest = sha256(raw.encode()).hexdigest()
        call = dict(arguments=args, arguments_sha256=digest)
        if phase.startswith("mcp-"):
            server = params["server"]
            call.update(operation=phase[4:], server_id=server,
                        request_sha256=sha256(json.dumps(params).encode()).hexdigest(),
                        protocol=dict(version=1, server_id=server, allowlist=data["allowlist"] or []))
            if phase == "mcp-call":
                call["tool"] = params["tool"]
            parsed = main.mcp_execute(call, lambda _: dict(raw_result=data["raw_result"], body_ref={}))
            parsed.pop("observation")
            return parsed
        call.update(phase=phase, tool=params["tool"], protocol=data["protocol"])
        if phase == "call":
            return main.execute(call, lambda _: data["reply"])["output"]
        call.update(ticket=data["ticket"], ticket_sha256=sha256(json.dumps(data["ticket"]).encode()).hexdigest())
        parsed = main.job_execute(call, lambda _: data["reply"])
        ticket = parsed["ticket"]
        if target:
            saved = {k: v for k, v in ticket.items() if k != "output"}
            json.dump(dict(revision=data["revision"], ticket=saved), target)
        if phase == "cancel":
            return {"cancel_ack": parsed["cancel_ack"]}
        return dict(state=ticket["state"], can_cancel=data["can_cancel"] and ticket["state"] == "waiting",
                    output=ticket.get("output"), known_remote_only=parsed.get("known_remote_only", False))


def run(argv):
    interactive = not argv
    try:
        if interactive:
            argv = ["--config", input("请输入登记文件路径，仅读取可用工具列表 ").strip().strip('"'), "list"]
        out = execute(argv)
        out["ok"] = not out.get("is_error") and out.get("state") != "failed"
    except FileExistsError:
        out = dict(ok=False, error="ticket_already_exists")
    except (ValueError, OSError, KeyError, TypeError, EOFError, subprocess.SubprocessError) as exc:
        code = str(exc) if isinstance(exc, ValueError) else ""
        out = dict(ok=False, error=code if re.fullmatch("[a-z_]{1,96}", code) else "external_operation_failed")
    print(json.dumps(out, ensure_ascii=False))
    if interactive:
        try:
            input("按回车关闭。")
        except EOFError:
            pass
    return 0 if out["ok"] else 1


if __name__ == "__main__":
    sys.exit(run(sys.argv[1:]))
