"""Test the Windows document tool in a temporary folder without a station."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import subprocess
import tempfile
from xml.etree import ElementTree
import zipfile


def exercise(package):
    with tempfile.TemporaryDirectory(prefix="文档 验收-") as tmp:
        root = Path(tmp)
        opts = dict(cwd=root, env=dict(SystemRoot=os.environ["SystemRoot"], TEMP=tmp, PATH="",
                                      USERPROFILE=tmp, LOCALAPPDATA=tmp), capture_output=True,
                    creationflags=subprocess.CREATE_NO_WINDOW, timeout=60)

        def run(*args, ok=True):
            job = subprocess.run([package / "Tool.exe", *args], **opts)
            assert (job.returncode == 0) == ok, (job.stdout, job.stderr)
            reply = json.loads(job.stdout)
            assert reply["ok"] == ok
            return reply

        title, body = "试用标题", "第一行\n正文保留"
        (root / "正文.txt").write_text(body, encoding="utf8")
        run("create", "--input", "正文.txt", "--title", title, "--output", "材料.docx")
        source = root / "材料.docx"
        digest = hashlib.sha256(source.read_bytes()).hexdigest()
        page = run("inspect", "--input", source, "--limit", "3")["evidence"]
        rest = run("inspect", "--input", source, "--offset", str(page["next_text_offset"]))["evidence"]
        combined = page["text"] + rest["text"]
        assert title in combined and "正文保留" in combined
        out = root / "修改后.docx"
        change = ("revise-title", "--input", source, "--size", "16.5", "--output", out)
        result = run(*change)
        assert result["input_sha256"] == digest == hashlib.sha256(source.read_bytes()).hexdigest()
        assert run(*change, ok=False)["error"] == "document_output_exists"
        assert run("inspect", "--input", out)["evidence"]["text"] == combined
        with zipfile.ZipFile(out) as z:
            xml = ElementTree.fromstring(z.read("word/document.xml"))
            w = "{http://schemas.openxmlformats.org/wordprocessingml/2006/main}"
            assert xml.find(f"{w}body/{w}p/{w}r/{w}rPr/{w}sz").get(w + "val") == "33"
        assert run("verify", "--input", out, "--expect", title)["evidence"]["ok"]
        frames = [{"id": 1, "method": "initialize"},
                  {"id": 2, "method": "tools/call", "params": {"name": "document.inspect",
                   "arguments": {"artifact_id": "approved"}, "_meta": {"station/call_id": "a" * 64,
                   "wechat/document": {"inputs": [{"artifact_id": "approved", "sha256": digest, "path": str(source)}]}}}}]
        raw = "".join(json.dumps(dict(frame, jsonrpc="2.0")) + "\n" for frame in frames)
        mcp = subprocess.run([package / "runtime/python/python.exe", "-I", "-B", "-X", "utf8",
                              package / "runtime/main.py"], input=raw.encode(), check=True, **opts)
        reply = json.loads(mcp.stdout.splitlines()[-1])["result"]
        assert reply.get("ok") and reply["evidence"]["text"] == combined, reply
        path = Path(tmp) / "sample.xlsx"
        with zipfile.ZipFile(path, "w") as z:
            z.writestr("xl/workbook.xml", '<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet name="Amounts" r:id="r1"/></sheets></workbook>')
            z.writestr("xl/_rels/workbook.xml.rels", '<Relationships><Relationship Id="r1" Target="worksheets/sheet1.xml"/></Relationships>')
            z.writestr("xl/sharedStrings.xml", '<sst><si><t>Apple</t></si></sst>')
            z.writestr("xl/worksheets/sheet1.xml", '<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData><row><c r="A1" t="s"><v>0</v></c><c r="B1"><v>6</v></c><c r="C1"><v>3</v></c><c r="D1"><f>B1*C1</f><v>18</v></c><c r="E1"><f>NOW()</f></c></row></sheetData></worksheet>')
        table = run("inspect", "--input", path)["evidence"]
        assert "A1=Apple" in table["text"] and "cached_value=18" in table["text"]
        print("PASS XLSX cached cells, DOCX create, read, continue, revise title, verify, no overwrite, MCP text matches")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("package", type=Path)
    exercise(parser.parse_args().package.resolve(strict=True))
