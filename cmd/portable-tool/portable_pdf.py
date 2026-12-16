"""Local owner operations. No host data paths, Office or network services."""
from pathlib import Path
import sys
import unicodedata

from document_logic import DocumentError, file_digest, text_content

PDF = Path(__file__).resolve().parent / "pdf"
MODULES = PDF / "modules.zip"
FONT = PDF / "fonts/NotoSansSC-VariableFont_wght.ttf"


def available():
    return FONT.is_file() and MODULES.is_file()


def require_pdf():
    if not available():
        raise DocumentError("document_requires_optional_runtime")
    if str(MODULES) not in sys.path:
        sys.path.insert(0, str(MODULES))


def extract(path, first=1, count=None):
    require_pdf()
    try:
        from pypdf import PdfReader
        with path.open("rb") as stream:
            if stream.read(5) != b"%PDF-":
                raise DocumentError("document_pdf_invalid")
            stream.seek(0)
            reader = PdfReader(stream, strict=False)
            if reader.is_encrypted:
                raise DocumentError("document_pdf_encrypted")
            total = len(reader.pages)
            if total == 0:
                raise DocumentError("document_pdf_invalid")
            if first < 1 or first > total or count is not None and count < 1:
                raise DocumentError("document_page_out_of_range")
            end = total if count is None else min(total, first + count - 1)
            chunks, empty = [], []
            for number in range(first, end + 1):
                value = reader.pages[number - 1].extract_text() or ""
                if not value.strip():
                    empty.append(number)
                chunks.append(value)
    except DocumentError:
        raise
    except ImportError as exc:
        raise DocumentError("document_requires_optional_runtime") from exc
    except Exception as exc:
        raise DocumentError("document_pdf_invalid") from exc
    return "\n".join(chunks), dict(
        format="pdf", page_count=total, start_page=first, end_page=end,
        next_page=end + 1 if end < total else None, pages_without_text=empty,
        ocr_attempted=False, visual_layout_checked=False)


def inspect_pdf(path, args):
    if args.layout or args.start_block is not None or args.block_limit is not None:
        raise DocumentError("document_layout_requires_docx")
    fingerprint = file_digest(path)
    text, result = extract(path, 1 if args.start_page is None else args.start_page, args.page_limit)
    offset, limit = args.offset, 16000 if args.limit is None else args.limit
    if not 0 <= offset <= len(text) or limit < 1:
        raise DocumentError("document_pdf_range_invalid")
    part = text[offset:offset + limit]
    end = offset + len(part)
    if file_digest(path) != fingerprint:
        raise DocumentError("document_input_changed")
    result.update(text=part, sha256=fingerprint, text_characters=len(part), text_total_characters=len(text),
                  text_offset=offset, text_limit=limit, text_eof=end == len(text),
                  needs_clarification=bool(result["pages_without_text"]))
    if end < len(text):
        result["next_text_offset"] = end
    return result


def save_text(source, staged, first, count):
    text, proof = extract(source, first, count)
    if not text.strip():
        raise DocumentError("no_extractable_text")
    data = text.encode("utf-8")
    staged.write_bytes(data)
    if staged.read_bytes() != data:
        raise DocumentError("document_output_verification_failed")
    proof.update(ok=True, format="txt", encoding="utf-8", sha256=file_digest(staged),
                 bytes=len(data), text_characters=len(text))
    return proof


def normalized(text):
    return "".join(unicodedata.normalize("NFKC", text).split())


def verify_pdf(path, expected, original=None):
    fingerprint = file_digest(path)
    text, proof = extract(path)
    actual = normalized(text)
    failures = []
    if not actual:
        failures.append("no_extractable_text")
    if original is not None and normalized(original) != actual:
        failures.append("document_text_changed")
    if any(normalized(value) not in actual for value in expected):
        failures.append("expected_text_missing")
    if file_digest(path) != fingerprint:
        raise DocumentError("document_input_changed")
    proof.update(ok=not failures, sha256=fingerprint, bytes=path.stat().st_size,
                 text_characters=len(text), quality_failures=failures)
    return proof


def export_pdf(source, staged):
    require_pdf()
    original = text_content(source)
    try:
        from native_pdf import export_docx, NativePDFError
        export_docx(source, staged, FONT)
    except ImportError as exc:
        raise DocumentError("document_requires_optional_runtime") from exc
    except NativePDFError as exc:
        raise DocumentError(str(exc)) from exc
    except Exception as exc:
        raise DocumentError("native_pdf_export_failed") from exc
    proof = verify_pdf(staged, [], original)
    if not proof["ok"]:
        raise DocumentError(proof["quality_failures"][0])
    return proof
