"""Exercise the actual unpacked Windows OCR package with synthetic inputs."""
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest


def scanned_pdf(image, oversized=False):
    # Two image-only pages with no embedded text layer.
    stream = b"q 600 0 0 100 0 0 cm /Sample Do Q"
    page = (b"<</Type/Page/Parent 2 0 R/MediaBox[0 0 600 100]/Resources"
            b"<</XObject<</Sample 5 0 R>>>>/Contents 6 0 R>>")
    objects = [
        b"<</Type/Catalog/Pages 2 0 R>>", b"<</Type/Pages/Kids[3 0 R 4 0 R]/Count 2>>",
        page, page.replace(b"600 100", b"5000 5000") if oversized else page,
        b"<</Type/XObject/Subtype/Image/Width 1200/Height 200/ColorSpace/DeviceRGB"
        b"/BitsPerComponent 8/Filter/DCTDecode/Length %d>>\nstream\n" % len(image) + image + b"\nendstream",
        b"<</Length %d>>\nstream\n" % len(stream) + stream + b"\nendstream"]
    pdf = bytearray(b"%PDF-1.4\n")
    offsets = []
    for i, data in enumerate(objects, 1):
        offsets.append(len(pdf))
        pdf.extend(b"%d 0 obj\n" % i + data + b"\nendobj\n")
    start = len(pdf)
    pdf.extend(b"xref\n0 7\n0000000000 65535 f \n")
    for offset in offsets:
        pdf.extend(b"%010d 00000 n \n" % offset)
    pdf.extend(b"trailer\n<</Root 1 0 R/Size 7>>\nstartxref\n%d\n%%%%EOF\n" % start)
    return pdf


@unittest.skipUnless(os.name == "nt" and os.getenv("AHS_DOCUMENT_PREVIEW"), "requires Windows OCR preview")
class PortableOCRTest(unittest.TestCase):
    def test_image_and_scanned_pdf(self):
        tool = Path(os.environ["AHS_DOCUMENT_PREVIEW"]).resolve() / "Tool.exe"

        def run(path, *args, error=None):
            proc = subprocess.run([tool, "ocr", "--input", path, *args], capture_output=True, timeout=150)
            self.assertTrue(proc.stdout, proc.stderr[-400:])
            result = json.loads(proc.stdout)
            self.assertEqual(result.get("error"), error, result)
            self.assertEqual(proc.returncode, 1 if error else 0)
            return result

        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            script = r"""
Add-Type -AssemblyName System.Drawing
$bitmap = [Drawing.Bitmap]::new(1200,200)
$g = [Drawing.Graphics]::FromImage($bitmap)
$g.Clear([Drawing.Color]::White)
$font = [Drawing.Font]::new("Microsoft YaHei", 50)
$g.DrawString("文档识别   TEST 2026", $font, [Drawing.Brushes]::Black, 40, 40)
$bitmap.Save("$pwd/sample.png", [Drawing.Imaging.ImageFormat]::Png)
$bitmap.Save("$pwd/sample.jpg", [Drawing.Imaging.ImageFormat]::Jpeg)
$font.Dispose()
$g.Dispose()
$bitmap.Dispose()
"""
            subprocess.run(["powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script],
                           cwd=root, creationflags=subprocess.CREATE_NO_WINDOW, check=True)
            png, pdf, output = root / "示例.png", root / "扫描件.pdf", root / "文字.txt"
            (root / "sample.png").rename(png)
            pdf.write_bytes(scanned_pdf((root / "sample.jpg").read_bytes()))
            data = run(png, "--layout")["evidence"]
            page = data["pages"][0]
            self.assertIn("2026", page["text"])
            self.assertIn("文档", page["text"].replace(" ", ""))
            self.assertTrue(page["blocks"][0]["bbox"])
            self.assertIsNotNone(page["confidence"])
            result = run(pdf, "--start-page", "1", "--page-limit", "1", "--output", output)
            info = result["evidence"]
            self.assertEqual((info["page_count"], info["next_page"], len(info["pages"])), (2, 2, 1))
            saved = output.read_text("utf8")
            self.assertIn("2026", saved)
            self.assertEqual(info["pages"][0]["text"], saved)
            run(pdf, "--start-page", "3", error="document_page_out_of_range")
            run(png, "--output", output, error="document_output_exists")
            self.assertEqual(saved, output.read_text("utf8"))
            pdf.write_bytes(scanned_pdf((root / "sample.jpg").read_bytes(), oversized=True))
            incomplete = root / "partial.txt"
            stopped = run(pdf, "--output", incomplete, error="document_raster_size")
            self.assertTrue(stopped["partial"])
            self.assertEqual(stopped["evidence"]["next_page"], 2)
            self.assertEqual(stopped["evidence"]["pages_processed"], 1)
            self.assertFalse(incomplete.exists())
            png.write_bytes(b"not an image")
            run(png, error="document_ocr_format")


if __name__ == "__main__":
    unittest.main()
