"""Offline, owner-selected image and scanned PDF recognition on Windows."""
import math
import os
from pathlib import Path
import subprocess
import sys
import tempfile

from document_logic import DocumentError, file_digest
import portable_pdf

ROOT = Path(__file__).resolve().parent / "ocr"
ENGINE = ROOT / "tesseract" / "tesseract.exe"
RENDER = ROOT / "pdf-raster" / "render_pdf_page.py"
SIGNATURES = {".png": b"\x89PNG\r\n\x1a\n", ".jpg": b"\xff\xd8\xff", ".jpeg": b"\xff\xd8\xff", ".bmp": b"BM"}
LANGUAGES = ("chi_sim+eng", "chi_sim", "eng", "eng+chi_sim")


def available():
    return ENGINE.is_file() and all((ENGINE.parent / "tessdata" / (lang + ".traineddata")).is_file()
                                    for lang in ("eng", "chi_sim"))


def run(command, timeout, data=b""):
    system = os.environ["SystemRoot"]
    env = {"SystemRoot": system, "PATH": str(Path(system) / "System32"), "OMP_THREAD_LIMIT": "1"}
    try:
        return subprocess.run(command, cwd=ENGINE.parent, env=env, input=data, capture_output=True,
                              timeout=timeout, creationflags=subprocess.CREATE_NO_WINDOW)
    except subprocess.TimeoutExpired as exc:
        raise DocumentError("document_ocr_timeout") from exc
    except OSError as exc:
        raise DocumentError("document_ocr_unavailable") from exc


def recognize(payload, page, args):
    # Do not resolve a managed host's optional interpreter modules in this CLI.
    os.environ.pop("DOCUMENT_RUNTIME_ROOT", None)
    from document_runtime import _parse_tsv, _confidence

    # Use stdin, not a user filename interpreted as an image-list or option.
    cmd = [ENGINE, "stdin", "stdout", "--tessdata-dir", "tessdata", "-l", args.language,
           "--oem", "1", "--psm", str(args.psm), "tsv"]
    result = run(cmd, args.timeout, payload)
    if result.returncode or not result.stdout.startswith(b"level\t"):
        raise DocumentError("document_ocr_failed")
    parsed = _parse_tsv(result.stdout, page)
    words = [w for b in parsed["blocks"] for line in b["lines"] for w in line["words"]]
    parsed.update(confidence=_confidence(words), words_found=len(words))
    if not args.layout:
        del parsed["blocks"]
    return parsed


def pdf_pages(path):
    portable_pdf.require_pdf()
    try:
        from pypdf import PdfReader
        with path.open("rb") as stream:
            reader = PdfReader(stream, strict=False)
            if reader.is_encrypted:
                raise DocumentError("document_pdf_encrypted")
            return len(reader.pages)
    except DocumentError:
        raise
    except Exception as exc:
        raise DocumentError("document_pdf_invalid") from exc


def image_bytes(source, pdf, page, tmp, args):
    if pdf:
        image = Path(tmp) / f"page-{page}.png"
        proc = run([sys.executable, "-I", "-B", "-X", "utf8", RENDER,
                    source, image, str(page), str(args.dpi)], args.timeout)
        if proc.returncode == 4:
            raise DocumentError("document_raster_size")
        if proc.returncode or not image.is_file():
            raise DocumentError("document_raster_failed")
        payload = image.read_bytes()
        image.unlink()
    else:
        payload = source.read_bytes()
    if not payload.startswith(SIGNATURES[".png" if pdf else source.suffix.lower()]):
        raise DocumentError("document_ocr_format")
    return payload


def recognize_file(source, args):
    if not available():
        raise DocumentError("document_ocr_unavailable")
    if not math.isfinite(args.timeout) or args.timeout <= 0:
        raise DocumentError("document_ocr_timeout_invalid")
    ext = source.suffix.lower()
    if ext not in SIGNATURES and ext != ".pdf":
        raise DocumentError("document_ocr_format")
    initial = file_digest(source)
    pdf = ext == ".pdf"
    if pdf and (not RENDER.is_file() or not RENDER.with_name("pdfium.dll").is_file()):
        raise DocumentError("document_raster_unavailable")
    total = pdf_pages(source) if pdf else 1
    first = args.start_page
    if first < 1 or first > total or args.page_limit is not None and args.page_limit < 1:
        raise DocumentError("document_page_out_of_range")
    last = total if args.page_limit is None else min(total, first + args.page_limit - 1)
    if pdf and not 96 <= args.dpi <= 300:
        raise DocumentError("document_raster_dpi")
    pages, stopped = [], None
    with tempfile.TemporaryDirectory(prefix="document-ocr-") as tmp:
        for page in range(first, last + 1):
            try:
                payload = image_bytes(source, pdf, page, tmp, args)
                pages.append(recognize(payload, page, args))
            except (DocumentError, OSError) as exc:
                if not pages:
                    raise
                stopped = str(exc) if isinstance(exc, DocumentError) else "document_ocr_io"
                break
    if file_digest(source) != initial:
        raise DocumentError("document_input_changed")
    empty = [p["source_page"] for p in pages if not p["text"].strip()]
    end = first + len(pages) - 1
    result = dict(engine="tesseract", language=args.language, psm=args.psm, dpi=args.dpi if pdf else None,
                  timeout_per_step=args.timeout, input_sha256=initial, page_count=total, start_page=first,
                  end_page=end, requested_end_page=last, next_page=end + 1 if end < total else None,
                  pages_processed=len(pages), pages_without_text=empty,
                  pages=pages, needs_review=True)
    if stopped:
        result.update(partial=True, error=stopped)
    return result


def save_text(staged, evidence):
    text = "\n\f\n".join(p["text"] for p in evidence["pages"])
    if not text.strip():
        raise DocumentError("document_ocr_empty")
    data = text.encode("utf-8")
    staged.write_bytes(data)
    if staged.read_bytes() != data:
        raise DocumentError("document_output_verification_failed")
    return dict(ok=True, format="txt", encoding="utf-8", sha256=file_digest(staged),
                bytes=len(data), text_characters=len(text), recognition_verified=False)
