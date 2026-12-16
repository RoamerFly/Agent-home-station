"""Targeted integration test against an unpacked Windows document preview."""
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest


@unittest.skipUnless(os.name == "nt" and os.getenv("AHS_DOCUMENT_PREVIEW"), "requires Windows PDF preview")
class PortablePDFTest(unittest.TestCase):
    def test_real_executable(self):
        root = Path(os.environ["AHS_DOCUMENT_PREVIEW"]).resolve()

        def run(action, source, *args, error=None):
            proc = subprocess.run([root / "Tool.exe", action, "--input", source, *args],
                                  capture_output=True, timeout=120)
            data = json.loads(proc.stdout)
            self.assertEqual(proc.returncode, 1 if error else 0, data)
            self.assertEqual(data.get("error"), error)
            return data

        with tempfile.TemporaryDirectory() as folder:
            base = Path(folder)
            raw, word, pdf, output = [base / ("试用." + ext) for ext in ("txt", "docx", "pdf", "out.txt")]
            raw.write_text("\n".join(f"第 {i} 段 Sample" for i in range(90)), encoding="utf8")
            run("create", raw, "--title", "中文标题", "--output", word)
            proof = run("export-pdf", word, "--output", pdf)["verification"]
            self.assertGreater(proof["page_count"], 1)
            self.assertFalse(proof["visual_layout_checked"])
            run("export-pdf", word, "--output", pdf, error="document_output_exists")
            info = run("verify", pdf, "--expect", "中文标题", "--expect", "第 89 段")["evidence"]
            self.assertEqual(info["sha256"], proof["sha256"])
            first = run("inspect", pdf, "--page-limit", "1", "--limit", "2")["evidence"]
            self.assertEqual(first["text"], "中文")
            self.assertEqual(first["next_text_offset"], 2)
            self.assertEqual(first["next_page"], 2)
            tail = run("inspect", pdf, "--page-limit", "1", "--offset", "2")["evidence"]
            self.assertTrue(tail["text"].startswith("标题"))
            run("extract-text", pdf, "--output", output, "--start-page", "1", "--page-limit", "1")
            self.assertEqual(output.read_text("utf8"), first["text"] + tail["text"])
            run("inspect", pdf, "--start-page", str(info["page_count"] + 1), error="document_page_out_of_range")
            run("extract-text", pdf, "--output", output, error="document_output_exists")
            self.assertEqual(output.read_text("utf8"), first["text"] + tail["text"])


if __name__ == "__main__":
    unittest.main()
