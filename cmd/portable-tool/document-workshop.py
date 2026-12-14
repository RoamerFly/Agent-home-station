"""Owner entry for the self-contained Windows document workshop."""
import argparse
import json
import os
from pathlib import Path
import sys
import tempfile
import zipfile
from xml.etree.ElementTree import ParseError
from xml.parsers.expat import ExpatError

sys.path.insert(0, str(Path(__file__).resolve().parent))
from document_logic import (DocumentError, MAX_FILE_BYTES, basic_verify, file_digest, inspect,
                            reconstruct, revise_title, text_content)
from owner_io import select_file


def process(args):
    source = args.input.absolute()
    if not source.is_file() or source.is_symlink():
        raise DocumentError("document_input_missing")
    if source.stat().st_size > MAX_FILE_BYTES:
        raise DocumentError("document_too_large")
    ext = source.suffix.lower()
    if ext not in (".xlsx", ".docx", ".txt", ".json"):
        raise DocumentError("document_requires_optional_runtime" if ext == ".pdf" else "document_format_unsupported")
    if args.action == "inspect":
        if ext not in (".docx", ".xlsx"):
            raise DocumentError("document_office_input_required")
        if not args.layout and (args.start_block is not None or args.block_limit is not None):
            raise DocumentError("document_layout_flag_required")
        if args.layout and ext != ".docx":
            raise DocumentError("document_layout_requires_docx")
        evidence = inspect(source, include_layout=args.layout, text_offset=args.offset, text_limit=args.limit,
                           start_block=args.start_block, block_limit=args.block_limit)
        return dict(ok=True, evidence=evidence)
    if args.action == "verify":
        if ext != ".docx":
            raise DocumentError("document_docx_required")
        evidence = basic_verify(source, args.expect)
        return dict(ok=evidence["ok"], evidence=evidence)
    target = args.output.absolute()
    if not target.parent.is_dir() or target.suffix.lower() != ".docx" or os.path.isreserved(target):
        raise DocumentError("document_output_path_invalid")
    if os.path.lexists(target):
        raise DocumentError("document_output_exists")
    fingerprint = file_digest(source)
    with tempfile.TemporaryDirectory(prefix=".docx-", dir=target.parent) as temp:
        if args.action == "revise-title":
            if ext != ".docx":
                raise DocumentError("document_docx_required")
            product = revise_title(source, Path(temp), "result.docx", args.size)
        else:
            if ext not in (".txt", ".json"):
                raise DocumentError("document_layout_or_text_required")
            data = source.read_text("utf-8-sig")
            if len(args.title) > 256:
                raise DocumentError("document_title_too_long")
            layout = json.loads(data) if ext == ".json" else {
                "blocks": [{"kind": "paragraph", "text": line} for line in data.splitlines()]}
            product = reconstruct(layout, Path(temp), "result.docx", title=args.title, title_font_size_pt=args.size)
        staged = Path(product["path"])
        proof = basic_verify(staged, [args.title] if args.action == "create" and args.title else [])
        if not proof["ok"] or proof["sha256"] != product["sha256"]:
            raise DocumentError("document_output_verification_failed")
        if args.action == "revise-title" and text_content(source) != text_content(staged):
            raise DocumentError("document_text_changed")
        if file_digest(source) != fingerprint:
            raise DocumentError("document_input_changed")
        if os.name != "nt":
            raise DocumentError("windows_required")
        try:
            staged.rename(target)
        except FileExistsError:
            raise DocumentError("document_output_exists") from None
        return dict(ok=True, input_sha256=fingerprint, output=str(target),
                    title_font_size_pt=args.size, verification=proof)


def parse():
    parser = argparse.ArgumentParser(prog="Tool.exe", description="文档工坊 · 读取、生成和校验本地文档")
    actions = parser.add_subparsers(dest="action", required=True)
    for name in ("inspect", "create", "revise-title", "verify"):
        cmd = actions.add_parser(name)
        cmd.add_argument("--input", type=Path, required=True)
        if name == "inspect":
            cmd.add_argument("--offset", type=int, default=0)
            cmd.add_argument("--limit", type=int)
            cmd.add_argument("--layout", action="store_true")
            cmd.add_argument("--start-block", type=int)
            cmd.add_argument("--block-limit", type=int)
        elif name == "verify":
            cmd.add_argument("--expect", action="append", default=[])
        else:
            cmd.add_argument("--output", type=Path, required=True)
            cmd.add_argument("--size", type=float, required=name == "revise-title")
            if name == "create":
                cmd.add_argument("--title", default="")
    return parser.parse_args()


def interactive():
    source = select_file(False, "docx", "Word / Excel / TXT", "*.docx;*.xlsx;*.txt")
    if source.suffix.lower() == ".txt":
        args = argparse.Namespace(action="create", input=source, title=input("新文档标题（可留空）  "), size=None)
    else:
        args = argparse.Namespace(action="inspect", input=source, offset=0, limit=1500, layout=False,
                                  start_block=None, block_limit=None)
        while True:
            result = process(args)["evidence"]
            print(result["text"])
            if result["text_eof"] or input("回车继续阅读，输入 q 结束预览  ").strip().lower() == "q":
                break
            args.offset = result["next_text_offset"]
        if source.suffix.lower() != ".docx":
            return
        size = input("要调整主标题字号吗？输入磅值，或回车结束  ").strip()
        if not size:
            return
        args.action, args.size = "revise-title", float(size)
    args.output = select_file(True, "docx", "Word", "*.docx", source.stem + "-新版.docx")
    print("已保存", process(args)["output"])


def main():
    console = len(sys.argv) == 1
    try:
        if console:
            interactive()
            return 0
        result = process(parse())
        print(json.dumps(result, ensure_ascii=False))
        return 0 if result["ok"] else 1
    except (EOFError, KeyboardInterrupt):
        print("已取消" if console else '{"ok":false,"error":"cancelled"}')
        return 130
    except (DocumentError, OSError, ValueError, zipfile.BadZipFile, ParseError, ExpatError, TypeError, KeyError) as exc:
        code = str(exc) if isinstance(exc, DocumentError) else "document_invalid_file_or_arguments"
        if console:
            print({"document_output_exists": "输出文件已存在，请换一个文件名。",
                   "document_title_missing": "未找到使用标题或标题 1 样式的段落。",
                   "document_font_size_invalid": "请输入 8 至 48 磅的字号，步长 0.5。"
                   }.get(code, "请检查文件格式、文件名和目录权限。"), code)
        else:
            print(json.dumps(dict(ok=False, error=code)))
        return 1
    finally:
        if console:
            try:
                input("按回车退出。")
            except (EOFError, KeyboardInterrupt):
                pass


if __name__ == "__main__":
    sys.exit(main())
