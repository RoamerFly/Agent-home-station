#!/usr/bin/env python3

import json
import shutil
import tempfile
import unittest
from pathlib import Path

import check_portable_release as checker
from windows_component_catalog import compatible
from update_windows_release import Replacement, payload


def pe():
    # Only synthetic DOS and PE header fields read by the architecture check.
    return b"MZ" + bytes(58) + b"\x40\0\0\0PE\0\0\x64\x86" + bytes(16) + b"\x02\0\x0b\x02"


def write(path, obj):
    path.write_text(json.dumps(obj), encoding="utf-8")


class PortableReleaseCheckerTests(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.temp = Path(temp.name)
        self.root = self.temp / "release"
        for name in ("applications", "publictools", "env", "data"):
            (self.root / name).mkdir(parents=True)
        (self.root / checker.LAUNCHER).write_bytes(pe())
        server = self.root / checker.SERVER
        server.parent.mkdir(parents=True)
        server.write_bytes(pe())
        self.tools = self.root / "publictools"
        self.tool = self.package("demo-tool")

    def package(self, key, app=False, **extra):
        folder = (self.root / "applications" if app else self.tools) / (key + "-包")
        folder.mkdir()
        write(folder / "adapter.json", {})
        write(folder / "capabilities.json", {
            "version": 1, "capabilities": [
                {"id": "demo.read", "implementation": "migration-pending", "discoverable": False}
            ],
        })
        obj = {
            "schema_version": 1, "host_protocol": 1, "platforms": ["windows-amd64"],
            "id": key, "name": "Test", "version": "1.2.0", "status": "ready",
            "runtime": {"transport": "http-adapter", "entrypoint": "adapter.json"},
            "files": {f.name: checker.digest(f) for f in folder.iterdir()},
        }
        if app:
            obj.update(application_protocol=1, host_compatibility=">=0.1.0 <1.0.0")
        write(folder / ("app.json" if app else "plugin.json"), dict(obj, **extra))
        return folder

    def patch_tool(self, **extra):
        path = self.tool / "plugin.json"
        write(path, dict(json.loads(path.read_bytes()), **extra))

    def report(self, code=None):
        report = checker.check_release(self.root)
        if code:
            self.assertFalse(report["ok"])
            self.assertIn(code, [e["code"] for e in report["errors"]])
            with self.assertRaises(ValueError):
                checker.release_manifest(self.root, report)
        else:
            self.assertTrue(report["ok"], report["errors"])
        return report

    def test_catalog_and_update_preserve_only_relative_inventory(self):
        self.package("demo-app", app=True, dependencies=["demo-tool"])
        (self.root / "data" / "private-fixture.db").write_bytes(b"fixture")
        report = self.report()
        new = checker.release_manifest(self.root, report)
        updated = checker.release_manifest(self.root, report, {"public_tools": [], "build": "old"})
        self.assertEqual(updated.pop("build"), "old")
        self.assertEqual(new, updated)
        self.assertNotIn(self.temp.name, json.dumps(new))
        self.assertNotIn("private-fixture", json.dumps(new))
        self.assertEqual(new["station"]["files"][checker.SERVER], checker.digest(self.root / checker.SERVER))
        self.assertEqual(new["applications"][0]["delivery"], "source_only")
        row = new["public_tools"][0]
        self.assertEqual(row["delivery"], "host_adapter")
        self.assertEqual(row["capabilities"]["demo.read"]["implementation"], "migration-pending")
        self.assertEqual(row["path"], "publictools/demo-tool-包")
        self.assertTrue(Path(report["public_tools"][0]["path"]).is_absolute())

    def test_host_api_is_bound_to_both_binaries(self):
        self.package("demo-app", app=True)
        self.assertEqual(self.report()["applications"][0]["host_check"], "unknown")
        report = checker.check_release(self.root, host_api_version="0.1.0")
        self.assertEqual(report["applications"][0]["host_check"], "compatible")
        write(self.root / "manifest.json", checker.release_manifest(self.root, report))
        self.assertEqual(self.report()["station"]["api_version"], "0.1.0")
        incompatible = checker.check_release(self.root, host_api_version="1.0.0")
        self.assertFalse(incompatible["ok"])
        self.assertEqual(incompatible["errors"][0]["code"], "host_api_incompatible")
        (self.root / checker.SERVER).write_bytes(pe() + b"changed")
        self.assertIsNone(self.report()["station"]["api_version"])
        mismatch = checker.check_release(self.root, candidate_station=report["station"])
        self.assertEqual(mismatch["errors"][0]["code"], "station_update_mismatch")

    def test_duplicate_id_excludes_both_copies(self):
        shutil.copytree(self.tool, self.tools / "duplicate")
        self.package("other")
        report = self.report("duplicate_id")
        self.assertEqual([row["id"] for row in report["public_tools"]], ["other"])

    def test_missing_server(self):
        (self.root / checker.SERVER).unlink()
        self.report("missing_server")

    def test_discover_standalone_without_station_or_execution(self):
        (self.tool / "start.exe").write_bytes(pe())
        spec = {"mode": "cli", "entrypoint": "start.exe"}
        self.patch_tool(standalone=spec)
        self.report("invalid_standalone_executable")
        files = json.loads((self.tool / "plugin.json").read_bytes())["files"]
        files["start.exe"] = checker.digest(self.tool / "start.exe")
        self.patch_tool(files=files)
        self.tools.rename(self.temp / "detached")
        report = checker.check_components(self.temp / "detached")
        self.assertTrue(report["ok"], report["errors"])
        self.assertEqual(report["public_tools"][0]["delivery"], "standalone")
        self.assertEqual(report["public_tools"][0]["standalone"]["sha256"], files["start.exe"])

    def test_executable_architecture_and_digest(self):
        exe = self.tool / "demo.exe"
        exe.write_bytes(pe().replace(b"\x64\x86", b"\x4c\x01"))
        files = json.loads((self.tool / "plugin.json").read_bytes())["files"]
        files[exe.name] = checker.digest(exe)
        self.patch_tool(files=files, standalone={"mode": "desktop", "entrypoint": exe.name})
        self.report("invalid_standalone_executable")
        exe.write_bytes(pe())
        self.report("manifest_digest_mismatch")

    def test_invalid_contracts(self):
        for member in ["E:/outside/main.py", "../unsafe", "x/.. /z", "x:file", "NUL", r"\\host\file"]:
            self.assertIsNone(checker.safe_relative(member))
        self.patch_tool(runtime={"entrypoint": "E:/outside/main.py"})
        self.report("missing_or_absolute_entrypoint")
        self.patch_tool(runtime="invalid")
        self.report("invalid_runtime")
        self.patch_tool(runtime={"transport": "http-adapter", "entrypoint": "adapter.json"}, host_protocol=2)
        self.report("unsupported_protocol")
        self.patch_tool(host_protocol=1, platforms=["linux-amd64"])
        self.report("unsupported_platform")

    def test_missing_optional_incompatible_and_cyclic_dependencies(self):
        self.patch_tool(optional_dependencies=["missing"])
        self.assertEqual(self.report()["warnings"][0]["dependency"], "missing")
        self.patch_tool(dependencies=[{"id": "other", "version": "^2.0.0"}])
        self.report("dependency_missing")
        self.package("other", dependencies=["demo-tool"])
        report = self.report("dependency_incompatible")
        self.assertIn("dependency_cycle", [e["code"] for e in report["errors"]])
        for bad in (["demo-tool"], ["missing"], ["other", {"id": "another"}],
                    [{"id": "other", "version": "^01.0.0"}], [{"id": "other", "unknown": 1}]):
            self.patch_tool(dependencies=bad)
            self.assertFalse(checker.check_release(self.root)["ok"])

    def test_legacy_and_semantic_version_rules(self):
        for requirement, actual, expected in (
            ("", "1", True), ("", "", False), (">=1.0.0 <2.0.0", "2.0.0", False),
            ("=1.0.0", "1.0.0", True), ("1.1.1", "1.1.1", True),
            (">0.1.0 <=1.0.0", "1.0.0", True), ("^1.0.0", "1.9.0", True),
            ("^0.1.2", "0.2.0", False), ("^0.0.1", "0.0.2", False),
            ("~1.2.0", "1.2.9", True), ("~1.2.0", "1.3.0", False),
            ("^01.1.0", "1.2.0", False), ("<=1000001.0.0", "1.0.0", False),
        ):
            self.assertEqual(compatible(requirement, actual), expected, (requirement, actual))

    def test_python_inventory_update_and_rollback(self):
        runtime = self.tool / "runtime"
        runtime.mkdir()
        (runtime / "main.py").write_bytes(b"# sample")
        files = json.loads((self.tool / "plugin.json").read_bytes())["files"]
        files["runtime/main.py"] = checker.digest(runtime / "main.py")
        self.patch_tool(files=files, runtime={"transport": "mcp-stdio", "entrypoint": "runtime/main.py"})
        self.report("package_python_missing")
        bundle = runtime / "python"
        bundle.mkdir()
        for name in ("python.exe", "python313.zip", "python313._pth", "python313.dll"):
            (bundle / name).write_bytes(pe() if name.endswith(".exe") else b"synthetic")
        write(bundle / "runtime-manifest.json", {
            "version": "3.13.13", "platform": "windows-x64",
            "files": {f.name: checker.digest(f) for f in bundle.iterdir()},
        })
        self.assertEqual(self.report()["public_tools"][0]["python"]["version"], "3.13.13")
        target = self.temp / "installed"
        shutil.copytree(self.root, target)
        installed = target / bundle.relative_to(self.root)
        (installed / "python313.dll").write_bytes(b"prior")
        (bundle / "unlisted.txt").write_bytes(b"ignore")
        transaction = Replacement(target, self.temp / "work")
        for relative, source in payload(self.root, target).items():
            transaction.install(relative, source)
        self.assertTrue(checker.check_release(target)["ok"])
        self.assertFalse((installed / "unlisted.txt").exists())
        transaction.restore()
        self.assertEqual((installed / "python313.dll").read_bytes(), b"prior")
        (bundle / "python313.zip").unlink()
        self.report("missing_manifest_member")


if __name__ == "__main__":
    unittest.main()
