"""Synthetic fixtures for single-component Windows builds and inventories."""
import hashlib
import json
import zipfile
import os
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch

import build_windows_component as builder
from check_portable_release import check_component, digest
from test_check_portable_release import pe


@unittest.skipUnless(os.name == "nt", "Windows components")
class SingleComponentTests(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.out = Path(temp.name) / "单组件"

    def preview(self, kind="tool", key="project-development"):
        run = subprocess.run

        def compile_go(command, **kwargs):
            if command[:2] == ["go", "list"]:
                return run(command, **kwargs)
            self.assertEqual(command[:2], ["go", "build"])
            Path(command[command.index("-o") + 1]).write_bytes(pe())

        with patch.object(builder, "runner_overlay", return_value="overlay.json"), patch.object(builder, "source_state", return_value=("a" * 40, False)), \
                patch.object(builder.subprocess, "run", side_effect=compile_go):
            return builder.build(kind, key, self.out)

    def test_bilibili_app_owns_comment_capability(self):
        self.assertEqual(self.preview("application", "bilibili")["version"], "0.2.71")
        row, = check_component(self.out)["applications"]
        self.assertEqual(set(row["capabilities"]), {"tools.list", "bilibili.comments"})
        instructions = (self.out / "README.md").read_text("utf8")
        self.assertIn("管理账号与授权", instructions)
        self.assertIn("刷新作品", instructions)
        self.assertIn("勾选文档查读", instructions)
        self.assertIn("核对登记声线", instructions)
        self.assertIn("核对 RVC 资源", instructions)
        self.assertIn("项目文件", instructions)
        self.assertIn("--inspect-trash", instructions)
        self.assertNotIn("图形界面和 AI 设置尚未接入", instructions)

    def test_douyin_desktop(self):
        self.assertEqual(self.preview("application", "douyin")["version"], "0.2.41")
        row, = check_component(self.out)["applications"]
        self.assertEqual(set(row["capabilities"]), {"tools.list"})
        guide = (self.out / "README.md").read_text("utf8")
        self.assertIn("双击 Douyin.exe", guide)
        self.assertIn("勾选文档查读", guide)
        self.assertIn("核对登记声线", guide)
        self.assertIn("核对 RVC 资源", guide)
        self.assertIn("读取公开作品", guide)
        self.assertIn("核对点赞", guide)
        self.assertIn("加入本批", guide)
        self.assertIn("确认点赞", guide)
        self.assertIn("保存关键词", guide)
        self.assertIn("核对评论", guide)
        self.assertIn("开启自动点赞", guide)
        self.assertIn("开启自动回复", guide)
        self.assertIn("跨窗口核对", guide)
        self.assertIn("旧版回执", guide)
        self.assertIn("核对历史互动记录", guide)
        self.assertIn("保存审核修改", guide)
        self.assertIn("允许发布作品", guide)
        self.assertIn("停止本次提交", guide)
        self.assertIn("重复投稿", guide)
        self.assertIn("Library/Publications", guide)
        self.assertIn("账号标识", guide)
        self.assertIn("不再逐条确认", guide)
        self.assertNotIn("互动写入及发布尚未接入", guide)
        self.assertNotIn("图形界面和 AI 设置尚未接入", guide)

    def test_tool_files_and_integrity(self):
        plan = self.preview()
        self.assertFalse(plan["station"])
        self.assertEqual(plan["version"], "0.1.23")
        catalog = json.loads((self.out / "capabilities.json").read_bytes())["capabilities"]
        for item in catalog:
            fields = item["input_schema"]["properties"]
            if item["id"] in {"server_windows_process", "server_process_read"}:
                self.assertEqual(item["permissions"], ["workspace.read", "process.execute"])
                self.assertFalse(item["input_schema"]["additionalProperties"])
                if item["id"] == "server_windows_process":
                    self.assertEqual(set(fields), {"source", "directory", "resource_version", "expected_sha256",
                                                   "program", "args", "timeout_seconds"})
                    self.assertEqual(fields["timeout_seconds"], {"type": "integer", "minimum": 1})
                else:
                    self.assertEqual(fields["stream"]["enum"], ["stdout", "stderr"])
            if item["id"] in {"server_move", "server_rename"}:
                self.assertEqual(item["permissions"], ["workspace.read", "workspace.write"])
                self.assertEqual(item["input_schema"]["required"], ["source", "path", "expected_sha256", "resource_version"])
                optional = {"directory"}
                if item["id"] == "server_move":
                    optional.add("resume_from")
                    self.assertEqual(fields["resume_from"]["type"], "string")
                self.assertEqual(set(fields), set(item["input_schema"]["required"]) | optional)
                self.assertEqual(fields["directory"]["required"], ["entries", "recursive"])
            if item["id"] == "server_copy":
                self.assertEqual(item["permissions"], ["workspace.read", "workspace.write"])
                self.assertEqual(item["input_schema"]["required"], ["source", "path", "expected_sha256", "resource_version"])
                self.assertEqual(set(fields), set(item["input_schema"]["required"]) | {"directory", "transfer", "batch"})
                batch = fields["batch"]
                self.assertEqual(batch["required"], ["id"])
                self.assertEqual(set(batch["properties"]), {"id", "page_entries", "offset", "prefix_sha256", "probe", "abort"})
                self.assertEqual(batch["properties"]["page_entries"], {"type": "integer", "minimum": 1, "default": 200})
                transfer = fields["transfer"]
                self.assertEqual(transfer["required"], ["id", "total_bytes"])
                self.assertEqual(set(transfer["properties"]),
                                 {"id", "total_bytes", "offset", "page_bytes", "prefix_sha256", "probe", "abort"})
                self.assertEqual(transfer["properties"]["page_bytes"], {"type": "integer", "minimum": 1, "default": 8 << 20})
                self.assertEqual(fields["directory"]["required"], ["entries", "recursive"])
                self.assertEqual(fields["resource_version"], fields["expected_sha256"])
            if item["id"] == "server_copy_preview":
                self.assertEqual(set(fields), {"path", "limit", "cursor", "recursive"})
                self.assertEqual(item["permissions"], ["workspace.read"])
                self.assertEqual(item["input_schema"]["required"], ["path"])
            if item["id"] == "server_delete_preview":
                self.assertEqual(set(fields), {"path", "limit", "cursor", "recursive", "permanent", "file"})
            if item["id"] in ("server_delete", "server_restore"):
                keys = ["path", "expected_sha256"]
                if item["id"] == "server_restore":
                    keys.append("restore_id")
                self.assertEqual(item["input_schema"]["required"], keys)
                optional = {"directory"}
                if item["id"] == "server_delete":
                    optional.update(["permanent", "confirmation"])
                    self.assertEqual(fields["permanent"]["type"], "boolean")
                    self.assertEqual(fields["confirmation"], fields["expected_sha256"])
                self.assertEqual(set(fields), set(keys) | optional)
                self.assertEqual(fields["directory"]["required"], ["entries", "recursive"])
                self.assertEqual(item["permissions"], ["workspace.read", "workspace.write"])
            if item["id"] in ("server_write", "server_edit"):
                self.assertEqual(fields["upload"]["required"], ["id", "total_bytes", "sha256"])
                self.assertIn("probe", fields["upload"]["properties"])
                self.assertIn("abort", fields["upload"]["properties"])
            else:
                self.assertNotIn("upload", fields)
        self.assertEqual({p.name for p in self.out.iterdir()}, {"README.md", "plugin.json", "capabilities.json", "Tool.exe"})
        report = check_component(self.out)
        self.assertTrue(report["ok"], report["errors"])
        row, = report["public_tools"]
        self.assertEqual(set(row["capabilities"]), {"project.digest", "server_status", "server_list", "server_read", "server_search", "server_delete_preview", "server_mkdir", "server_write", "server_edit", "server_delete", "server_restore", "server_copy", "server_copy_preview", "server_rename", "server_move", "server_windows_process", "server_process_read"})
        self.assertEqual(row["permissions"], ["workspace.read", "workspace.write", "process.execute"])
        self.assertEqual(row["standalone"]["sha256"], digest(self.out / "Tool.exe"))
        self.assertNotIn(self.out.parent.name, (self.out / "plugin.json").read_text("utf8"))
        (self.out / "Tool.exe").write_bytes(b"damaged")
        self.assertEqual(check_component(self.out)["errors"][0]["code"], "manifest_digest_mismatch")

    def test_extra_files_and_overwrite_fail_closed(self):
        self.preview()
        for name in ("AgentHomeStation.exe", "unlisted.txt", "cookies.db", "app.json"):
            path = self.out / name
            path.write_bytes(b"synthetic")
            self.assertFalse(check_component(self.out)["ok"])
            with self.assertRaises(ValueError):
                self.preview()
            self.assertEqual(path.read_bytes(), b"synthetic")
            path.unlink()

    def test_missing_and_incompatible_contract(self):
        self.preview()
        path = self.out / "plugin.json"
        doc = json.loads(path.read_bytes())
        for change in (dict(standalone=None), dict(standalone=dict(doc["standalone"], protocol=2)),
                       dict(source_revision="unknown"), dict(dependencies=["absent"]), dict(permissions=[])):
            path.write_text(json.dumps(dict(doc, **change)), encoding="utf8")
            self.assertFalse(check_component(self.out)["ok"], change)
        path.write_text(json.dumps(doc), encoding="utf8")
        (self.out / "README.md").unlink()
        self.assertFalse(check_component(self.out)["ok"])

    def test_application_discovery_is_independent_of_delegated_operations(self):
        self.assertEqual(self.preview("application", "wechat")["version"], "0.2.2")
        guide = (self.out / "README.md").read_text("utf8")
        self.assertIn("双击 WeChat.exe", guide)
        self.assertIn("不附带微信原生服务", guide)
        report = check_component(self.out)
        self.assertTrue(report["ok"], report["errors"])
        row, = report["applications"]
        self.assertEqual(row["release_channel"], "development-preview")
        self.assertEqual(set(row["capabilities"]), {"tools.list"})
        self.assertEqual(row["delegated_operations"], dict.fromkeys(["project.digest", "server_status", "server_list", "server_read", "server_search", "server_delete_preview", "server_mkdir", "server_write", "server_edit", "server_delete", "server_restore", "server_copy", "server_copy_preview", "server_rename", "server_move", "server_windows_process", "server_process_read"], "project-development"))
        self.assertTrue(report["warnings"][0]["optional"])
        path = self.out / "app.json"
        path.write_text(json.dumps(dict(json.loads(path.read_bytes()), optional_dependencies=[])), encoding="utf8")
        self.assertEqual(check_component(self.out)["errors"][0]["code"], "undeclared_tool_dependency")

    def test_native_bundle_filters_and_checks_every_member(self):
        source = self.out.parent / "runtime"
        source.mkdir()
        (source / "api-token").write_bytes(b"excluded synthetic data")
        approved = {"wx.exe": b"synthetic", "library.dll": b"library", "NOTICE.txt": b"notice"}
        hashes = {}
        for name, body in approved.items():
            (source / name).write_bytes(body)
            hashes[name] = hashlib.sha256(body).hexdigest()
        (self.out.parent / "scripts").mkdir()
        (self.out.parent / "scripts/wechat_native_windows_x64.json").write_text(json.dumps(hashes))
        manifest = dict(platform="windows-x64", schema_version=1, native_sha256=hashes["wx.exe"], files=hashes)
        (source / "windows-native-manifest.json").write_text(json.dumps(manifest))
        with patch.object(builder, "SOURCE", self.out.parent):
            with tempfile.TemporaryDirectory() as work:
                _, notices = builder.wechat_overlay(Path(work), source)
                self.assertIn("notice", notices)
                with zipfile.ZipFile(Path(work) / "native.zip") as archive:
                    self.assertEqual(set(archive.namelist()), {"wx.exe", "library.dll"})
            (source / "library.dll").write_bytes(b"changed")
            with tempfile.TemporaryDirectory() as work, self.assertRaisesRegex(ValueError, "digest"):
                builder.wechat_overlay(Path(work), source)

    def test_invalid_targets_and_plans_do_not_write(self):
        for args, ok in (
            (["-Target", "BaseStation"], True), (["-Target", "Application", "-ComponentId", "douyin"], True),
            (["-Target", "Tool", "-ComponentId", "project-development"], True),
            (["-Target", "Application", "-ComponentId", "wechat", "-WithWeChatRuntime"], False),
            (["-Target", "Application", "-ComponentId", "wechat", "-WithWeChatRuntime", "-WeChatRuntimeDirectory", "source"], True),
            (["-Target", "Application", "-ComponentId", "douyin", "-WithWeChatRuntime", "-WeChatRuntimeDirectory", "source"], False),
            (["-Target", "BaseStation", "-WithProjectDevelopment"], False),
            (["-Target", "Tool", "-ComponentId", "speech"], False),
            (["-Target", "Tool", "-ComponentId", "bilibili"], False),
            (["-ComponentId", "wechat"], False),
        ):
            with self.subTest(args=args):
                result = subprocess.run(["powershell.exe", "-NoProfile", "-NonInteractive", "-File",
                                         builder.SOURCE / "scripts/Build-Desktop.ps1", "-ShowComponentPlan",
                                         "-OutputDirectory", self.out, *args], capture_output=True,
                                        creationflags=subprocess.CREATE_NO_WINDOW, timeout=30)
                self.assertEqual(result.returncode == 0, ok)
                if ok:
                    plan = json.loads(result.stdout)
                    self.assertEqual(plan["station"], args[1] == "BaseStation")
                    self.assertEqual(plan["managed_python"], args[1] == "Tool")
                    self.assertEqual(plan["wechat_runtime"], "-WithWeChatRuntime" in args)
                self.assertFalse(self.out.exists())


if __name__ == "__main__":
    unittest.main()
