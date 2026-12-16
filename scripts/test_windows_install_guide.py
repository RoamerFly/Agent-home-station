"""Synthetic, offline checks of the public installation paths."""
import json
from pathlib import Path
import tempfile
import unittest
import zipfile

from build_windows_preview_set import check_install_entry, digest


class GuideTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.guide = ["| Editor | `demo.zip` | `publictools/demo/Edit.exe` | Python |"]
        self.row = dict(name="Editor", id="demo", archive="demo.zip", kind="tool",
                        entrypoint="Edit.exe", requirements=["Python"], folder="publictools/demo",
                        members={"plugin.json": {}, "Edit.exe": {}})
        self.pack()

    def pack(self, folder="demo", program="Edit.exe"):
        path = self.root / "demo.zip"
        with zipfile.ZipFile(path, "w") as z:
            z.writestr(folder + "/plugin.json", json.dumps(dict(id="demo", standalone=dict(entrypoint=program))))
            z.writestr(folder + "/Edit.exe", b"fixture")
        self.row.update(bytes=path.stat().st_size, sha256=digest(path))

    def verify(self):
        check_install_entry(self.root, self.guide, self.row)

    def test_manual(self):
        self.verify()

    def test_wrong_dependency(self):
        self.row["requirements"] = []
        self.assertRaises(ValueError, self.verify)

    def test_nested_directory(self):
        self.pack("extra/demo")
        self.assertRaises(ValueError, self.verify)

    def test_marker_divergence(self):
        self.pack(program="Old.exe")
        self.assertRaises(ValueError, self.verify)

    def test_corrupt(self):
        (self.root / "demo.zip").write_bytes(b"test")
        self.assertRaises(ValueError, self.verify)


class ReleaseVersionTests(unittest.TestCase):
    def test_published_versions(self):
        from build_project_site import render
        from build_windows_preview_set import RELEASE_VERSION
        readme = (Path(__file__).resolve().parents[1] / "README.md").read_text(encoding="utf8")
        html = render(readme)
        self.assertEqual(html.count(f"<small>{RELEASE_VERSION}</small>"), 17)
        self.assertIn(f"/v{RELEASE_VERSION}/Windows-Setup-{RELEASE_VERSION}.zip", html)
        with self.assertRaises(ValueError):
            render(readme.replace(f"-{RELEASE_VERSION}-Windows-x64", "-0.0.0-Windows-x64", 1))


if __name__ == "__main__":
    unittest.main()
