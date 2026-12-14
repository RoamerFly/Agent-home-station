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
import portable_pdf


def process(args):
    source = args.input.absolute()
    if not source.is_file() or source.is_symlink():
        raise DocumentError("document_input_missing")
    if source.stat().st_size > MAX_FILE_BYTES:
        raise DocumentError("document_too_large")
    ext = source.suffix.lower()
    if ext not in (".xlsx", ".docx", ".txt", ".json", ".pdf"):
        raise DocumentError("document_format_unsupported")
    if args.action == "inspect":
        if ext == ".pdf":
            return dict(ok=True, evidence=portable_pdf.inspect_pdf(source, args))
        if args.start_page is not None or args.page_limit is not None:
            raise DocumentError("document_pdf_required")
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
        if ext == ".pdf":
            proof = portable_pdf.verify_pdf(source, args.expect)
            return dict(ok=proof["ok"], evidence=proof)
        if ext != ".docx":
            raise DocumentError("document_docx_required")
        evidence = basic_verify(source, args.expect)
        return dict(ok=evidence["ok"], evidence=evidence)
    target = args.output.absolute()
    exporting = args.action == "export-pdf"
    extracting = args.action == "extract-text"
    suffix = ".pdf" if exporting else ".txt" if extracting else ".docx"
    if not target.parent.is_dir() or target.suffix.lower() != suffix or os.path.isreserved(target):
        raise DocumentError("document_output_path_invalid")
    if os.path.lexists(target):
        raise DocumentError("document_output_exists")
    fingerprint = file_digest(source)
    with tempfile.TemporaryDirectory(prefix=".document-", dir=target.parent) as temp:
        if extracting:
            if ext != ".pdf":
                raise DocumentError("document_pdf_required")
            staged = Path(temp) / "result.txt"
            proof = portable_pdf.save_text(source, staged, args.start_page, args.page_limit)
        elif exporting:
            if ext != ".docx":
                raise DocumentError("document_docx_required")
            staged = Path(temp) / "result.pdf"
            proof = portable_pdf.export_pdf(source, staged)
        elif args.action == "revise-title":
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
        if not exporting and not extracting:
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
        result = dict(ok=True, input_sha256=fingerprint, output=str(target), verification=proof)
        if not exporting and not extracting:
            result["title_font_size_pt"] = args.size
        return result


def parse():
    parser = argparse.ArgumentParser(prog="Tool.exe", description="文档工坊 · 读取、生成和校验本地文档")
    actions = parser.add_subparsers(dest="action", required=True)
    for name in ("inspect", "create", "revise-title", "verify", "export-pdf", "extract-text"):
        cmd = actions.add_parser(name)
        cmd.add_argument("--input", type=Path, required=True)
        if name in ("inspect", "extract-text"):
            cmd.add_argument("--start-page", type=int, default=1 if name == "extract-text" else None, help="PDF 起始页，从 1 开始")
            cmd.add_argument("--page-limit", type=int, help="PDF 连续读取页数")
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
            if name in ("create", "revise-title"):
                cmd.add_argument("--size", type=float, required=name == "revise-title")
            if name == "create":
                cmd.add_argument("--title", default="")
    return parser.parse_args()


def interactive():
    pdf = portable_pdf.available()
    source = select_file(False, "docx", "Word / Excel / TXT" + (" / PDF" if pdf else ""),
                         "*.docx;*.xlsx;*.txt" + (";*.pdf" if pdf else ""))
    if source.suffix.lower() == ".txt":
        args = argparse.Namespace(action="create", input=source, title=input("新文档标题（可留空）  "), size=None)
    else:
        args = argparse.Namespace(action="inspect", input=source, offset=0, limit=1500, layout=False,
                                  start_block=None, block_limit=None, start_page=None, page_limit=None)
        if source.suffix.lower() == ".pdf":
            if input("输入 T 提取文字另存为 TXT，回车逐页阅读  ").strip().lower() == "t":
                first = int(input("起始页，回车从第 1 页开始  ").strip() or "1")
                count = input("提取页数，回车直到末页  ").strip()
                target = select_file(True, "txt", "UTF-8 文本", "*.txt", source.stem + "-文字.txt")
                result = process(argparse.Namespace(action="extract-text", input=source, output=target,
                                                     start_page=first, page_limit=int(count) if count else None))
                print("已保存", result["output"])
                missing = result["verification"]["pages_without_text"]
                if missing:
                    print("以下页没有可提取的文字，请检查扫描件。", *missing)
                return
            args.start_page = int(input("从第几页开始阅读？回车从第 1 页开始  ").strip() or "1")
            args.page_limit = 1
        while True:
            result = process(args)["evidence"]
            if args.page_limit:
                print(f'第 {result["start_page"]} 页，共 {result["page_count"]} 页')
                if result["pages_without_text"]:
                    print("本页没有可提取的文字。扫描件需另行识别。")
            print(result["text"])
            if result["text_eof"] and not result.get("next_page"):
                break
            if input("回车继续阅读，输入 q 结束预览  ").strip().lower() == "q":
                break
            if result["text_eof"]:
                args.start_page, args.offset = result["next_page"], 0
            else:
                args.offset = result["next_text_offset"]
        if source.suffix.lower() != ".docx":
            return
        prompt = "输入主标题字号，回车结束  "
        if pdf:
            prompt = "输入 P 导出 PDF，输入磅值调整主标题字号，回车结束  "
        size = input(prompt).strip()
        if pdf and size.lower() == "p":
            target = select_file(True, "pdf", "PDF", "*.pdf", source.stem + ".pdf")
            result = process(argparse.Namespace(action="export-pdf", input=source, output=target))
            print("已保存", result["output"], "。已回读核对文字，请另行核对版面。")
            return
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
                   "document_pdf_invalid": "PDF 无法读取，请检查文件是否完整。",
                   "document_pdf_encrypted": "此 PDF 已加密，请先提供已解密的副本。",
                   "document_requires_optional_runtime": "请使用含 PDF 支持的完整文档工坊包。",
                   "document_page_out_of_range": "请填写文档范围内的正整数页码。",
                   "document_text_changed": "回读发现文字变化，未保存。请检查复杂排版或特殊字符。",
                   "no_extractable_text": "未能核实 PDF 正文，未保存。",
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
