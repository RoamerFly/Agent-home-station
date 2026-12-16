"""Offline Windows component metadata. Nothing here starts or authorizes a tool."""

import graphlib
import re
from pathlib import Path

PLATFORM = "windows-amd64"
IDENTIFIER = re.compile(r"[a-z][a-z0-9-]{0,63}")
VERSION = re.compile(r"(?:0|[1-9][0-9]{0,6})(?:\.(?:0|[1-9][0-9]{0,6})){2}")


def semantic(value):
    if not isinstance(value, str) or not VERSION.fullmatch(value):
        return None
    parts = tuple(map(int, value.split(".")))
    return parts if max(parts) <= 1_000_000 else None


def constraints(value):
    """Match internal/pluginhost.DependencyCompatible, including legacy IDs."""
    if value == "":
        return []
    if not isinstance(value, str) or not value.strip():
        return None
    result = []
    for term in value.split():
        op = next((p for p in (">=", "<=", "^", "~", ">", "<", "=") if term.startswith(p)), "")
        want = semantic(term[len(op):])
        if want is None:
            return None
        result.append((op or "=", want))
    return result


def compatible(requirement, installed):
    if requirement == "":
        return bool(installed)
    actual, terms = semantic(installed), constraints(requirement)
    if actual is None or terms is None:
        return False
    for op, want in terms:
        fixed = 1 if want[0] else 2 if want[1] else 3
        if not {
            "=": actual == want, ">": actual > want, "<": actual < want,
            ">=": actual >= want, "<=": actual <= want,
            "~": actual >= want and actual[:2] == want[:2],
            "^": actual >= want and actual[:fixed] == want[:fixed],
        }[op]:
            return False
    return True


def dependency_list(entries, seen):
    if not isinstance(entries, list) or len({type(item) for item in entries}) > 1:
        raise ValueError("invalid_dependencies")
    result = []
    for item in entries:
        if isinstance(item, str):
            item = {"id": item}
        if not isinstance(item, dict) or set(item) - {"id", "version"}:
            raise ValueError("invalid_dependency")
        key, version = item.get("id"), item.get("version", "")
        if (not isinstance(key, str) or not IDENTIFIER.fullmatch(key) or key in seen
                or constraints(version) is None):
            raise ValueError("invalid_dependency")
        seen.add(key)
        result.append({"id": key, "version": version})
    return result


def check_dependencies(tools, apps, errors, warnings):
    # IDs in either dependency list refer to public tools, never to applications.
    versions = {row["id"]: row["version"] for row in tools}
    graph = graphlib.TopologicalSorter()
    for row in tools + apps:
        if row["kind"] == "tool":
            graph.add(row["id"], *(dep["id"] for dep in row["dependencies"]))
        for field, target in (("dependencies", errors), ("optional_dependencies", warnings)):
            for dep in row[field]:
                installed = versions.get(dep["id"])
                if installed is not None and compatible(dep["version"], installed):
                    continue
                target.append({
                    "path": row["path"], "dependency": dep["id"], "required": dep["version"],
                    "installed": installed, "optional": field == "optional_dependencies",
                    "code": "dependency_missing" if installed is None else "dependency_incompatible",
                })
    try:
        graph.prepare()
    except graphlib.CycleError as exc:
        errors.append({"code": "dependency_cycle", "detail": " -> ".join(exc.args[1])})


def is_amd64_executable(path: Path):
    """Check the PE signature, architecture and image kind without loading it."""
    with path.open("rb") as stream:
        header = stream.read(64)
        if len(header) != 64 or header[:2] != b"MZ":
            return False
        offset = int.from_bytes(header[60:], "little")
        if offset < 64:
            return False
        stream.seek(offset)
        pe = stream.read(26)
    flags = int.from_bytes(pe[22:24], "little")
    return (len(pe) == 26 and pe[:6] == b"PE\0\0\x64\x86" and pe[24:] == b"\x0b\x02"
            and bool(flags & 2) and not flags & 0x2000)


def capability_summary(document):
    entries = document.get("capabilities")
    if document.get("version") != 1 or not isinstance(entries, list):
        raise ValueError("invalid_capabilities")
    result = {}
    for item in entries:
        if not isinstance(item, dict):
            raise ValueError("invalid_capability")
        key, state = item.get("id"), item.get("implementation")
        discoverable = item.get("discoverable", False)
        if (not isinstance(key, str) or not key or key in result or not isinstance(state, str)
                or not state or not isinstance(discoverable, bool)):
            raise ValueError("invalid_capability")
        result[key] = {"implementation": state, "discoverable": discoverable}
    return result


def metadata(manifest, kind, capabilities):
    key = manifest["id"]
    platforms = manifest.get("platforms")
    if not isinstance(platforms, list) or PLATFORM not in platforms:
        raise ValueError("unsupported_platform")
    protocols = ["schema_version", "host_protocol"]
    if kind == "application":
        protocols.append("application_protocol")
    if any(type(manifest.get(p)) is not int or manifest[p] != 1 for p in protocols):
        raise ValueError("unsupported_protocol")
    if constraints(manifest.get("host_compatibility", "")) is None:
        raise ValueError("invalid_host_compatibility")
    if not isinstance(manifest.get("version"), str) or not manifest["version"].strip():
        raise ValueError("invalid_version")
    permissions = manifest.get("permissions", [])
    if not isinstance(permissions, list) or not all(isinstance(p, str) and p for p in permissions):
        raise ValueError("invalid_permissions")
    runtime = manifest["runtime"]
    transport = runtime.get("transport")
    if transport not in ("http-adapter", "mcp-stdio", "mcp-http", "unbound", "native-cli"):
        raise ValueError("invalid_transport")
    status = manifest.get("status")
    if status not in ("template", "migration-pending", "ready") or (status == "ready" and transport == "unbound"):
        raise ValueError("invalid_status")
    if transport in ("mcp-stdio", "http-adapter", "native-cli") and not runtime.get("entrypoint"):
        raise ValueError("missing_entrypoint")
    seen = {key} if kind == "tool" else set()
    data = "applications" if kind == "application" else "publictools"
    source = kind == "application" or transport == "unbound"
    return {
        "id": key, "kind": kind, "version": manifest["version"], "status": status,
        "platform": PLATFORM, "delivery": "source_only" if source else "host_adapter",
        "runtime": {"transport": transport, "entrypoint": runtime.get("entrypoint")},
        "protocols": {p: manifest[p] for p in protocols if p != "schema_version"},
        "host_compatibility": manifest.get("host_compatibility", ""),
        "dependencies": dependency_list(manifest.get("dependencies", []), seen),
        "optional_dependencies": dependency_list(manifest.get("optional_dependencies", []), seen),
        "permissions": permissions, "data_root": f"data/{data}",
        "capabilities": capability_summary(capabilities),
        "upgrade": "replace_indexed_files_preserve_data",
    }
