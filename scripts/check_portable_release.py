#!/usr/bin/env python3
"""Validate a Windows Agent-home-station release package.

Only the fixed service executable is read beneath data. Discovery never
executes package code. Writing a release manifest requires explicit opt-in.
"""

from __future__ import annotations

import argparse
import hashlib
import json
import os
import re
import stat
import sys
from pathlib import Path, PureWindowsPath

from windows_component_catalog import (
    IDENTIFIER, PLATFORM, check_dependencies, compatible, is_amd64_executable, metadata, semantic,
)


LAUNCHER = "AgentHomeStation.exe"
SERVER = "data/main_setting/runtime/agent-home-station-server.exe"
SENSITIVE_NAME = re.compile(
    r"^(?:\.env(?:\..*)?|(?:api[-_]?key|access[-_]?token|secret|cookie)"
    r"\.(?:txt|json|yaml|yml|env)|.*\.session(?:\.json)?|"
    r".*\.sqlite3?|.*\.db)$",
    re.IGNORECASE,
)


def digest(path: Path) -> str:
    value = hashlib.sha256()
    with path.open("rb") as stream:
        for chunk in iter(lambda: stream.read(1024 * 1024), b""):
            value.update(chunk)
    return value.hexdigest()


def safe_relative(value: object) -> str | None:
    if not isinstance(value, str) or not value.strip():
        return None
    candidate = value.replace("\\", "/")
    if any(not part or part.endswith((" ", ".")) or PureWindowsPath(part).is_reserved()
           or re.search(r'[<>:"|?*\x00-\x1f]', part) for part in candidate.split("/")):
        return None
    return candidate


def load_json(path: Path, errors: list[dict[str, str]]) -> dict | None:
    try:
        value = json.loads(path.read_text(encoding="utf-8-sig"))
    except (OSError, UnicodeError, json.JSONDecodeError) as exc:
        errors.append({"path": str(path), "code": "invalid_json", "detail": type(exc).__name__})
        return None
    if not isinstance(value, dict):
        errors.append({"path": str(path), "code": "manifest_not_object"})
        return None
    return value


def is_link(path: Path) -> bool:
    try:
        info = path.lstat()
    except FileNotFoundError:
        return False
    return stat.S_ISLNK(info.st_mode) or bool(
        getattr(info, "st_file_attributes", 0) & stat.FILE_ATTRIBUTE_REPARSE_POINT
    )


def member(root, name):
    safe = safe_relative(name)
    if safe is None:
        return None
    path = root
    for part in safe.split("/"):
        path = path / part
        if is_link(path):
            return None
    return path if path.is_file() else None


def validate_files(root, manifest, errors):
    files = manifest.get("files")
    if not isinstance(files, dict):
        errors.append({"path": str(root), "code": "file_index_not_object"})
        return
    seen = set()
    for relative, expected in files.items():
        safe = safe_relative(relative)
        if not safe or safe.casefold() in seen:
            errors.append({"path": str(root), "code": "unsafe_manifest_member"})
            continue
        seen.add(safe.casefold())
        target = member(root, relative)
        if target is None:
            errors.append({"path": str(root / safe), "code": "missing_manifest_member"})
        elif not isinstance(expected, str) or digest(target) != expected.lower():
            errors.append({"path": str(target), "code": "manifest_digest_mismatch"})


def validate_package(root, descriptor, ids, duplicates, errors):
    path = root / descriptor
    manifest = load_json(path, errors)
    if manifest is None:
        return None
    key = manifest.get("id")
    if not isinstance(key, str) or not IDENTIFIER.fullmatch(key):
        raise ValueError("invalid_id")
    if key in ids:
        duplicates.add(key)
        raise ValueError("duplicate_id")
    ids.add(key)
    runtime = manifest.get("runtime")
    if not isinstance(runtime, dict):
        raise ValueError("invalid_runtime")
    start = len(errors)
    validate_files(root, manifest, errors)
    if len(errors) != start:
        return None
    files = manifest["files"]
    entry = runtime.get("entrypoint")
    if entry is not None and (not safe_relative(entry) or entry not in files):
        raise ValueError("missing_or_absolute_entrypoint")
    if "capabilities.json" not in files:
        raise ValueError("capabilities_not_indexed")
    caps = load_json(root / "capabilities.json", errors)
    if caps is None:
        return None
    kind = "application" if descriptor == "app.json" else "tool"
    row = metadata(manifest, kind, caps)
    row.update(path=str(root), descriptor=descriptor, descriptor_sha256=digest(path))
    if entry:
        row["runtime"]["sha256"] = files[entry]
    if "standalone" in manifest:
        spec = manifest["standalone"]
        if not isinstance(spec, dict) or spec.get("mode") not in ("desktop", "cli", "stdio"):
            raise ValueError("invalid_standalone")
        exe = spec.get("entrypoint")
        if (not safe_relative(exe) or not exe.lower().endswith(".exe") or exe not in files
                or not is_amd64_executable(root / exe)):
            raise ValueError("invalid_standalone_executable")
        row["delivery"] = "standalone"
        row["standalone"] = {"entrypoint": exe, "mode": spec["mode"], "sha256": files[exe]}
    if runtime.get("transport") == "native-cli":
        spec = manifest.get("standalone")
        if (not spec or spec["mode"] != "cli" or spec["entrypoint"] != entry
                or type(spec.get("protocol")) is not int or spec["protocol"] != 1):
            raise ValueError("invalid_native_contract")
        if "README.md" not in files or manifest.get("http_routes"):
            raise ValueError("invalid_native_index")
        if not row["capabilities"]:
            raise ValueError("native_operations_missing")
        for item in caps["capabilities"]:
            if (item.get("implementation") != "ready" or item.get("discoverable") is not True
                    or not isinstance(item.get("permissions"), list)
                    or not all(p in row["permissions"] for p in item["permissions"])):
                raise ValueError("invalid_native_capability")
        if manifest.get("release_channel") == "development-preview":
            if (not re.fullmatch("[0-9a-f]{40}", str(manifest.get("source_revision", "")))
                    or type(manifest.get("source_modified")) is not bool or not semantic(row["version"])):
                raise ValueError("invalid_preview_identity")
            row.update(release_channel=manifest["release_channel"], source_revision=manifest["source_revision"],
                       source_modified=manifest["source_modified"])
        if kind == "application":
            delegated = manifest.get("delegated_operations", {})
            dependencies = {dep["id"] for dep in row["dependencies"] + row["optional_dependencies"]}
            if (not isinstance(delegated, dict) or any(not isinstance(value, str) or value not in dependencies
                                                      for value in delegated.values())):
                raise ValueError("undeclared_tool_dependency")
            row["delegated_operations"] = delegated
        row["standalone"]["protocol"] = spec["protocol"]
    return row


def check_component(root: Path):
    """Check one unpacked Windows preview, without requiring station files."""
    errors, warnings = [], []
    report = {"schema_version": 1, "ok": False, "errors": errors, "warnings": warnings,
              "summary": {"applications": 0, "public_tools": 0, "application_files": 0, "public_tool_files": 0},
              "applications": [], "public_tools": []}
    try:
        if any(is_link(part) for part in (root, *root.parents)) or not root.is_dir():
            raise ValueError("missing_or_linked_directory")
        if (root / "runtime").is_dir() and (root / "plugin.json").is_file():
            row = validate_package(root, "plugin.json", set(), set(), errors)
            if row is None:
                return report
            if row.get("delivery") != "standalone":
                raise ValueError("expected_standalone_package")
            doc = load_json(root / "plugin.json", errors)
            if requires_python(row):
                inspect_python(row, errors, warnings, required=True)
                if errors:
                    return report
                runtime = load_json(root / PYTHON_MARKER, errors)
                if not runtime or "runtime/standalone.py" not in doc["files"]:
                    raise ValueError("missing_standalone_script")
                extra = {PYTHON_MARKER, *("runtime/python/" + name for name in runtime["files"])}
            elif (row["runtime"]["transport"] == "http-adapter"
                  and row["runtime"]["entrypoint"] == "runtime/managed-service.json"
                  and (row["id"], row["standalone"]["mode"]) in {
                      ("obs-preview", "desktop"), ("comfyui", "cli"), ("audio-cpp", "cli"),
                      ("station-speech", "cli"), ("rvc", "cli"), ("yue", "cli")}):
                extra = set()
            else:
                raise ValueError("expected_standalone_package")
            if not doc or doc.get("release_channel") != "development-preview" or (
                    not re.fullmatch("[0-9a-f]{40}", str(doc.get("source_revision", "")))
                    or type(doc.get("source_modified")) is not bool):
                raise ValueError("invalid_preview_identity")
            names = {"plugin.json", *extra, *doc["files"]}
            for path in root.rglob("*"):
                if is_link(path) or SENSITIVE_NAME.search(path.name):
                    raise ValueError("unexpected_component_member")
                if not path.is_dir() and path.relative_to(root).as_posix() not in names:
                    raise ValueError("unexpected_component_member")
            row.update(release_channel=doc["release_channel"], source_revision=doc["source_revision"],
                       source_modified=doc["source_modified"])
            report["public_tools"].append(row)
            report["summary"].update(public_tools=1, public_tool_files=len(names))
            check_dependencies([row], [], errors, warnings)
            report["ok"] = not errors
            return report
        entries = list(root.iterdir())
        if any(is_link(p) or not p.is_file() or SENSITIVE_NAME.search(p.name) for p in entries):
            raise ValueError("unexpected_component_member")
        names = {p.name for p in entries}
        descriptors = names & {"app.json", "plugin.json"}
        if len(descriptors) != 1:
            raise ValueError("expected_single_descriptor")
        descriptor = descriptors.pop()
        row = validate_package(root, descriptor, set(), set(), errors)
        if row is None:
            return report
        if row["runtime"]["transport"] != "native-cli" or row.get("release_channel") != "development-preview":
            raise ValueError("expected_native_component")
        # Preview directories intentionally contain no bundled adapters,
        # interpreters, station binaries, user configuration or nested packages.
        exe = row["standalone"]["entrypoint"]
        if names != {descriptor, "capabilities.json", "README.md", exe} or exe.lower() in (LAUNCHER.lower(), Path(SERVER).name.lower()):
            raise ValueError("unexpected_component_member")
        is_app = descriptor == "app.json"
        field = "applications" if is_app else "public_tools"
        report[field].append(row)
        report["summary"][field] = 1
        report["summary"]["application_files" if is_app else "public_tool_files"] = len(entries)
        check_dependencies(report["public_tools"], report["applications"], errors, warnings)
        report["ok"] = not errors
    except ValueError as exc:
        errors.append({"path": str(root), "code": str(exc)})
    except OSError:
        errors.append({"path": str(root), "code": "unreadable_component"})
    return report


def inspect_catalog(root, descriptor, errors, warnings):
    packages, ids, duplicates, count = [], set(), set(), 0
    if is_link(root) or not root.is_dir():
        errors.append({"path": str(root), "code": "missing_or_linked_directory"})
        return packages, count

    def walk_error(exc):
        errors.append({"path": str(exc.filename), "code": "unreadable_directory"})

    for directory, dirs, files in os.walk(root, onerror=walk_error):
        base = Path(directory)
        for name in dirs[:] + files:
            path = base / name
            if is_link(path):
                errors.append({"path": str(path), "code": "linked_package_member"})
                if name in dirs:
                    dirs.remove(name)
                continue
            if SENSITIVE_NAME.search(name):
                errors.append({"path": str(path), "code": "sensitive_file_in_package"})
        count += len(files)
        if base != root:
            continue
        for name in sorted(dirs, key=str.casefold):
            package = root / name
            if is_link(package / descriptor):
                continue
            if not (package / descriptor).is_file():
                code = "tool_manifest_missing" if descriptor == "plugin.json" else "application_manifest_missing"
                warnings.append({"path": str(package), "code": code})
                continue
            try:
                row = validate_package(package, descriptor, ids, duplicates, errors)
                if row:
                    packages.append(row)
            except ValueError as exc:
                errors.append({"path": str(package / descriptor), "code": str(exc)})
            except OSError:
                errors.append({"path": str(package), "code": "unreadable_member"})
    return [row for row in packages if row["id"] not in duplicates], count


PYTHON_MARKER = "runtime/python/runtime-manifest.json"


def requires_python(manifest):
    runtime = manifest.get("runtime", {})
    return runtime.get("transport") == "mcp-stdio" and runtime.get("entrypoint") == "runtime/main.py"


def inspect_python(row, errors, warnings, required):
    root = Path(row["path"])
    marker = member(root, PYTHON_MARKER)
    if marker is None:
        target = errors if required else warnings
        target.append({"path": str(root), "code": "package_python_missing"})
        row["python"] = {"status": "missing"}
        return
    doc = load_json(marker, errors)
    if doc is None:
        return
    version = semantic(doc.get("version"))
    files = doc.get("files")
    if not version or version[0] != 3 or doc.get("platform") != "windows-x64" or not isinstance(files, dict):
        errors.append({"path": str(marker), "code": "invalid_python_manifest"})
        return
    prefix = f"python{version[0]}{version[1]}"
    expected = {"python.exe", prefix + ".dll", prefix + ".zip", prefix + "._pth"}
    start = len(errors)
    validate_files(marker.parent, doc, errors)
    if len(errors) != start:
        return
    if not expected.issubset(files) or not is_amd64_executable(marker.parent / "python.exe"):
        errors.append({"path": str(marker), "code": "incomplete_python_runtime"})
        return
    row["python"] = {"version": doc["version"], "status": "indexed", "manifest": PYTHON_MARKER,
                     "sha256": digest(marker)}


def check_components(tool_root, app_root=None, *, require_runtimes=False):
    errors, warnings = [], []
    tools, package_files = inspect_catalog(tool_root, "plugin.json", errors, warnings)
    applications, application_files = [], 0
    if app_root is not None:
        applications, application_files = inspect_catalog(app_root, "app.json", errors, warnings)
    for row in tools:
        if requires_python(row):
            inspect_python(row, errors, warnings, required=require_runtimes)
    check_dependencies(tools, applications, errors, warnings)
    return {
        "schema_version": 1, "ok": not errors, "errors": errors, "warnings": warnings,
        "summary": {
            "applications": len(applications), "public_tools": len(tools),
            "application_files": application_files, "public_tool_files": package_files,
        },
        "applications": applications, "public_tools": tools,
    }


def check_release(release: Path, *, host_api_version=None, candidate_station=None) -> dict[str, object]:
    report = check_components(release / "publictools", release / "applications", require_runtimes=True)
    errors = report["errors"]
    for name in ("env", "data"):
        if is_link(release / name) or not (release / name).is_dir():
            errors.append({"path": str(release / name), "code": "missing_required_directory"})
    hashes = {}
    for name, code in ((LAUNCHER, "missing_launcher"), (SERVER, "missing_server")):
        binary = member(release, name)
        if binary is None:
            errors.append({"path": str(release / name), "code": code})
        elif not is_amd64_executable(binary):
            errors.append({"path": str(binary), "code": "invalid_station_executable"})
        else:
            hashes[name] = digest(binary)
    # Never reuse a version from an old manifest after either program changed.
    if candidate_station is not None:
        if candidate_station.get("files") != hashes:
            errors.append({"path": str(release), "code": "station_update_mismatch"})
        host_api_version = candidate_station.get("api_version")
    elif host_api_version is None:
        previous = member(release, "manifest.json")
        if previous:
            old = (load_json(previous, errors) or {}).get("station")
            if isinstance(old, dict) and old.get("files") == hashes:
                host_api_version = old.get("api_version")
    if host_api_version is not None and not semantic(host_api_version):
        errors.append({"path": str(release), "code": "invalid_host_api_version"})
        host_api_version = None
    for row in report["applications"] + report["public_tools"]:
        requirement = row["host_compatibility"]
        if not requirement:
            continue
        if not host_api_version:
            row["host_check"] = "unknown"
            report["warnings"].append({"path": row["path"], "code": "host_api_version_unknown"})
        elif not compatible(requirement, host_api_version):
            row["host_check"] = "incompatible"
            errors.append({"path": row["path"], "code": "host_api_incompatible",
                           "required": requirement, "installed": host_api_version})
        else:
            row["host_check"] = "compatible"
    report.update(ok=not errors, release_root=str(release), station={
        "api_version": host_api_version,
        "id": "agent-home-station", "platform": PLATFORM, "host_protocol": 1,
        "delivery": "standalone", "entrypoint": LAUNCHER, "files": hashes,
        "data_root": "data/main_setting", "upgrade": "replace_indexed_files_preserve_data",
    })
    return report


def release_manifest(release, report, previous=None):
    """Use the same relative paths and inventory for fresh builds and updates."""
    if not report["ok"]:
        raise ValueError("invalid_release")
    value = dict(previous or {})
    value.update(schema_version=1, package="agent-home-station", platform=PLATFORM,
                 layout={"applications": "applications", "public_tools": "publictools",
                         "runtimes": "env", "data": "data"})
    value["station"] = report["station"]
    for field in ("applications", "public_tools"):
        value[field] = [
            dict(row, path=Path(row["path"]).relative_to(release).as_posix())
            for row in report[field]
        ]
    return value


def main() -> int:
    parser = argparse.ArgumentParser(description="检查 Agent-home-station Windows 发行包")
    source = parser.add_mutually_exclusive_group(required=True)
    source.add_argument("--release-root", type=Path)
    source.add_argument("--component-root", type=Path, help="只校验一个独立组件目录")
    source.add_argument("--tool-root", type=Path, help="只读发现公共工具，无需安装工作站")
    parser.add_argument("--host-api-version", help="构建时声明的工作站接入接口版本")
    parser.add_argument("--json", dest="json_path", type=Path)
    parser.add_argument("--write-manifest", action="store_true", help="校验通过后写入 release/manifest.json")
    args = parser.parse_args()
    if not args.release_root and (args.write_manifest or args.host_api_version):
        parser.error("--write-manifest and --host-api-version require --release-root")
    if args.component_root:
        report = check_component(args.component_root.absolute())
    elif args.tool_root:
        report = check_components(args.tool_root.absolute())
    else:
        report = check_release(args.release_root.resolve(), host_api_version=args.host_api_version)
    payload = json.dumps(report, ensure_ascii=False, indent=2) + "\n"
    if args.json_path:
        args.json_path.parent.mkdir(parents=True, exist_ok=True)
        args.json_path.write_text(payload, encoding="utf-8")
    summary = report["summary"]
    print(
        "发行包检查：{}，应用 {} 个，公共工具 {} 个，应用文件 {} 个，工具文件 {} 个，错误 {} 个，警告 {} 个".format(
            "通过" if report["ok"] else "失败",
            summary["applications"],
            summary["public_tools"],
            summary["application_files"],
            summary["public_tool_files"],
            len(report["errors"]),
            len(report["warnings"]),
        )
    )
    for item in report["errors"][:20]:
        detail = item.get("detail", "")
        if "dependency" in item:
            detail = "{} 需要 {}，实际 {}".format(item["dependency"], item["required"] or "任意版本",
                                                item["installed"] or "缺失")
        print("错误：{}：{} {}".format(item["code"], item.get("path", ""), detail))
    if len(report["errors"]) > 20:
        print("错误：其余 {} 项已写入 JSON 报告".format(len(report["errors"]) - 20))
    if args.write_manifest and report["ok"]:
        release = args.release_root.resolve()
        if is_link(release / "manifest.json"):
            parser.error("refusing to write a linked manifest")

        manifest = release_manifest(release, report)
        (release / "manifest.json").write_text(
            json.dumps(manifest, ensure_ascii=False, indent=2) + "\n", encoding="utf-8"
        )
        print("已写入：{}".format(release / "manifest.json"))
    return 0 if report["ok"] else 1


if __name__ == "__main__":
    sys.exit(main())
