"""Stage and update a Windows release, restarting its existing workstation."""

import argparse
import hashlib
import http.cookiejar
import ctypes
from ctypes import wintypes
import json
import os
from pathlib import Path
import re
import shutil
import socket
import stat
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request

from build_migration_manifest import build as migration_manifest
from check_portable_release import PYTHON_MARKER, check_release, digest, release_manifest, requires_python, safe_relative
from sync_installed_wechat_tools import sync as sync_installed_wechat_tools
from validate_migration_manifest import validate

SCRIPTS = Path(__file__).resolve().parent
EXE = "AgentHomeStation.exe"
SERVER = Path("data/main_setting/runtime/agent-home-station-server.exe")
MIGRATION = Path("data/main_setting/registry/migration-manifest.json")
SOURCE_MANIFEST = Path("applications/wechat/runtime/windows-x64/windows-native-manifest.json")
PORTS = (8080, 8082, 6174)
MANUAL_DELETION = Path("E:/待删除")
BOT_CONSOLE = "http://127.0.0.1:8080"


def physical(path):
    path = Path(os.path.abspath(path))
    for part in (*reversed(path.parents), path):
        if part.is_relative_to(MANUAL_DELETION):
            raise ValueError("Path is in the manual deletion directory")
        try:
            attributes = getattr(part.lstat(), "st_file_attributes", 0)
        except FileNotFoundError:
            continue
        if attributes & stat.FILE_ATTRIBUTE_REPARSE_POINT or part.is_symlink():
            raise ValueError(f"Reparse point in update path: {part}")
    return path


def write_json(path, value):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(value, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")


def verified_native(root):
    """The current worker needs executionScope. A valid older EXE lacks it."""
    approved = json.loads((SCRIPTS / "wechat_native_windows_x64.json").read_bytes())
    record = json.loads(physical(root / SOURCE_MANIFEST.name).read_bytes())
    if (record.get("platform") != "windows-x64" or record.get("schema_version") != 1
            or record.get("native_sha256") != approved["wx.exe"]
            or record.get("native_patch_sha256") != digest(SCRIPTS.parent / "research/patches/native-client-local-integration.patch")):
        raise ValueError("Incompatible WeChat runtime: select the approved executionScope build with --wechat-runtime")
    for name, expected in approved.items():
        if record["files"].get(name) != expected or digest(physical(root / name)) != expected:
            raise ValueError(f"WeChat runtime member mismatch: {name}")
    return record, approved


def station_native(release, selected, work):
    # A standalone native bundle omits the console and legacy DLLs. Retain
    # only verified station members in an isolated build input, never profiles.
    native = physical(selected.absolute()) if selected else release / SOURCE_MANIFEST.parent
    record, approved = verified_native(native)
    if "wechat-admin.exe" in record["files"]:
        return native
    old = release / SOURCE_MANIFEST.parent
    previous = json.loads(physical(release / SOURCE_MANIFEST).read_bytes())
    if not record.get("native_commit") or record["native_commit"] != previous.get("native_commit"):
        raise ValueError("WeChat runtime base revision mismatch")
    dest = work / "station-native"
    dest.mkdir()
    for name, expected in previous["files"].items():
        if name in approved:
            continue
        if (safe_relative(name) is None or Path(name).name != name or
                not (name == "wechat-admin.exe" or name.lower().endswith((".dll", ".txt")))):
            raise ValueError("Unexpected legacy WeChat runtime file")
        source = physical(old / name)
        if digest(source) != expected:
            raise ValueError(f"Legacy runtime member mismatch: {name}")
        shutil.copy2(source, dest / name)
    for name in approved:
        shutil.copy2(native / name, dest / name)
    previous["files"].update(approved)
    previous.update(native_sha256=record["native_sha256"], native_patch_sha256=record["native_patch_sha256"],
                    live_login_verified=False, live_delivery_verified=False)
    write_json(dest / SOURCE_MANIFEST.name, previous)
    verified_native(dest)
    return dest


def verify_source_lineage(release, candidate):
    """Require a new source build to include the code already in the release."""
    current_path = release / SOURCE_MANIFEST
    candidate_path = candidate / SOURCE_MANIFEST
    if not current_path.is_file() or not candidate_path.is_file():
        return
    current = json.loads(current_path.read_text(encoding="utf-8-sig"))
    incoming = json.loads(candidate_path.read_text(encoding="utf-8-sig"))
    old = current.get("source_commit", "")
    new = incoming.get("source_commit", "")
    if not re.fullmatch(r"[0-9a-fA-F]{40}", old) or not re.fullmatch(r"[0-9a-fA-F]{40}", new):
        raise ValueError("Release source commit is missing or invalid")
    if old == new:
        return
    check = subprocess.run(["git", "-C", str(SCRIPTS.parent), "merge-base", "--is-ancestor", old, new],
                           stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.PIPE,
                           text=True, check=False)
    if check.returncode == 1:
        raise ValueError(f"Candidate source {new} does not include installed source {old}; merge the branches before updating")
    if check.returncode != 0:
        raise RuntimeError(f"Unable to verify release source lineage: {check.stderr.strip()}")


def check_active_paths(release, sources):
    registrations = [
        release / "data/main_setting/local-deployment.json",
        *(release / "data/main_setting/registry").glob("*.json"),
        *(release / "data/publictools/registrations").glob("*.json"),
        *(release / "data/tools").glob("*/config/*.json"),
    ]
    path_pattern = re.compile(r"e:[/\\]+待删除", re.IGNORECASE)
    for path in [*registrations, *sources]:
        if path.suffix.lower() not in {".json", ".py", ".pyw", ".ps1", ".cjs", ".js"}:
            continue
        if not physical(path).is_file():
            continue
        value = path.read_text(encoding="utf-8-sig").lower()
        value = value.replace(r"\u5f85\u5220\u9664", "待删除")
        if path_pattern.search(value):
            raise ValueError(f"Active path refers to the manual deletion directory: {path}")


def packages(root, area, descriptor):
    return {
        json.loads(physical(item).read_text(encoding="utf-8-sig"))["id"]: item.parent
        for item in (root / area).glob(f"*/{descriptor}")
    }


SPEECH_REGISTRATION = Path("data/publictools/registrations/station-speech.json")


def upgrade_station_speech(candidate, release, work, files):
    """Explicitly migrate a matched bundled runner without changing voice settings."""
    package = packages(release, "publictools", "plugin.json")["station-speech"]
    staged = packages(candidate, "publictools", "plugin.json")["station-speech"]
    control = Path("runtime/control")
    name = "gpt_sovits.py"
    manifest = "runtime-manifest.json"

    def verify(root):
        runner = physical(root / control / name)
        info = json.loads(physical(root / control / manifest).read_bytes())
        if (info.get("policy") != "station-speech-runner-v1" or
                info.get("files") != {name: digest(runner)}):
            raise ValueError("Invalid bundled speech runner")
        return runner

    old, new = verify(package), verify(staged)
    if digest(new) != digest(SCRIPTS.parent / "plugins/speech/runtime" / name):
        raise ValueError("Speech runner does not match reviewed source")
    registration = physical(release / SPEECH_REGISTRATION)
    original = registration.read_bytes()
    data = json.loads(original)
    if Path(data["runner"]) != old or data.get("runner_sha256") != digest(old):
        raise ValueError("Speech registration changed or uses a custom runner")
    for file in (name, manifest):
        files[(package / control / file).relative_to(release)] = staged / control / file
    updated = work / "station-speech.json"
    data["runner_sha256"] = digest(new)
    raw = original.replace(digest(old).encode(), digest(new).encode())
    if json.loads(raw) != data:
        raise ValueError("Ambiguous speech registration")
    updated.write_bytes(raw)
    files[SPEECH_REGISTRATION] = updated
    return hashlib.sha256(original).hexdigest()


def payload(candidate, release):
    files = {Path(EXE): candidate / EXE, SERVER: candidate / SERVER}
    for source in candidate.glob("*LICENSE.txt"):
        files[Path(source.name)] = source
    for area in ("env", "applications", "publictools"):
        descriptor = {"applications": "app.json", "publictools": "plugin.json"}.get(area)
        if descriptor is None:
            for source in (candidate / area).rglob("*"):
                if source.is_file() and "__pycache__" not in source.parts:
                    files[source.relative_to(candidate)] = source
            continue
        installed = packages(release, area, descriptor)
        for identity, package in packages(candidate, area, descriptor).items():
            target = installed.get(identity, release / area / package.name)
            row = json.loads((package / descriptor).read_text(encoding="utf-8-sig"))
            for name in [descriptor, *row["files"]]:
                relative = safe_relative(name)
                if relative is None:
                    raise ValueError(f"Invalid package member in {identity}")
                files[(target / relative).relative_to(release)] = package / relative
            if area == "publictools" and requires_python(row):
                marker = physical(package / PYTHON_MARKER)
                runtime = json.loads(marker.read_text(encoding="utf-8-sig"))
                for name in ["runtime-manifest.json", *runtime["files"]]:
                    relative = safe_relative(name)
                    if relative is None:
                        raise ValueError(f"Invalid Python runtime member in {identity}")
                    dest = target / Path(PYTHON_MARKER).parent / relative
                    files[dest.relative_to(release)] = marker.parent / relative
            if identity == "wechat":
                for source in (package / "runtime/windows-x64").glob("*"):
                    if source.is_file():
                        files[(target / source.relative_to(package)).relative_to(release)] = source
            if identity == "rvc":
                # The standalone RVC control scripts are assembled by the
                # Windows builder after the source plugin catalog is staged.
                # They are covered by their own runtime-manifest.json, so the
                # plugin.json member list intentionally does not include them.
                for source in (package / "runtime/windows-station-rvc").rglob("*"):
                    if source.is_file():
                        files[(target / source.relative_to(package)).relative_to(release)] = source
    return files


def check(root, report, candidate_station=None):
    value = check_release(root, candidate_station=candidate_station)
    write_json(report, value)
    if not value["ok"]:
        raise ValueError(f"Release integrity check failed: {report}")
    return value


class Replacement:
    def __init__(self, release, transaction):
        self.release = release
        self.transaction = transaction
        self.changed = []

    def install(self, relative, source):
        target = physical(self.release / relative)
        source = physical(source)
        if target.is_file() and digest(target) == digest(source):
            return
        incoming = self.transaction / "incoming" / relative
        incoming.parent.mkdir(parents=True, exist_ok=True)
        shutil.copy2(source, incoming)
        if digest(incoming) != digest(source):
            raise ValueError(f"Staged file digest changed: {relative}")
        backup = None
        if target.exists():
            backup = self.transaction / "backup" / relative
            backup.parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(target, backup)
            if digest(backup) != digest(target):
                raise ValueError(f"Backup digest changed: {relative}")
        target.parent.mkdir(parents=True, exist_ok=True)
        planned = [*self.changed, (target, backup)]
        pending = self.transaction / "rollback.pending.json"
        write_json(pending, [
            {"target": str(path), "backup": str(saved) if saved else None}
            for path, saved in planned
        ])
        os.replace(pending, self.transaction / "rollback.json")
        os.replace(incoming, target)
        self.changed.append((target, backup))

    def restore(self):
        failures = []
        for target, saved in reversed(self.changed):
            try:
                if saved is None:
                    target.unlink(missing_ok=True)
                else:
                    restored = self.transaction / "incoming" / target.relative_to(self.release)
                    shutil.copy2(saved, restored)
                    os.replace(restored, target)
            except OSError:
                failures.append(str(target.relative_to(self.release)))
        if failures:
            raise RuntimeError(f"Rollback incomplete for {', '.join(failures)}. Backups: {self.transaction}")


def listeners():
    result = []
    for port in PORTS:
        with socket.socket() as probe:
            probe.settimeout(0.2)
            if probe.connect_ex(("127.0.0.1", port)) == 0:
                result.append(port)
    return result


def port_owner_pids():
    """Read Windows TCP listener owners without opening or changing a service."""
    if os.name != "nt":
        raise RuntimeError("Windows port inspection is required")
    command = (
        "$ErrorActionPreference='Stop'; "
        "@(Get-NetTCPConnection -State Listen "
        "| Where-Object { $_.LocalPort -in 8080,8082,6174 } "
        "| Select-Object LocalPort,OwningProcess) | ConvertTo-Json -Compress"
    )
    result = subprocess.run(
        ["powershell.exe", "-NoProfile", "-NonInteractive", "-Command", command],
        capture_output=True, text=True, timeout=10, check=True,
        creationflags=subprocess.CREATE_NO_WINDOW,
    )
    rows = json.loads(result.stdout.strip() or "[]")
    if isinstance(rows, dict):
        rows = [rows]
    owners = {port: set() for port in PORTS}
    for row in rows:
        port, pid = int(row["LocalPort"]), int(row["OwningProcess"])
        if port in owners and pid > 0:
            owners[port].add(pid)
    return owners


def process_image_path(pid):
    """Get the kernel-reported executable path; inaccessible PIDs stay unknown."""
    kernel = ctypes.WinDLL("Kernel32.dll", use_last_error=True)
    kernel.OpenProcess.argtypes = (wintypes.DWORD, wintypes.BOOL, wintypes.DWORD)
    kernel.OpenProcess.restype = wintypes.HANDLE
    kernel.QueryFullProcessImageNameW.argtypes = (wintypes.HANDLE, wintypes.DWORD,
                                                  wintypes.LPWSTR, ctypes.POINTER(wintypes.DWORD))
    kernel.QueryFullProcessImageNameW.restype = wintypes.BOOL
    kernel.CloseHandle.argtypes = (wintypes.HANDLE,)
    kernel.CloseHandle.restype = wintypes.BOOL
    handle = kernel.OpenProcess(0x1000, False, pid)
    if not handle:
        return None
    try:
        path = ctypes.create_unicode_buffer(32768)
        size = wintypes.DWORD(len(path))
        return path.value if kernel.QueryFullProcessImageNameW(handle, 0, path, ctypes.byref(size)) else None
    finally:
        kernel.CloseHandle(handle)


def describe_port_blockers(release, occupied):
    """Explain why a stopped launcher cannot safely reclaim running children."""
    try:
        owners = port_owner_pids()
    except (OSError, ValueError, KeyError, TypeError, subprocess.SubprocessError) as error:
        return f"Cannot verify listener ownership for ports {occupied}: {error}. Update not started"
    runtime = release / "applications/wechat/runtime/windows-x64"
    fallback = release / ("env/windows-x64" if (release / "env").is_dir() else "runtimes/windows-x64")
    expected = {
        8080: (runtime / "wechat-admin.exe", fallback / "wechat-admin.exe"),
        8082: (release / SERVER,),
        6174: (runtime / "wx.exe", fallback / "wx.exe"),
    }
    details = []
    for port in sorted(set(occupied) | {port for port, pids in owners.items() if pids}):
        pids = owners.get(port, set())
        if not pids:
            details.append(f"{port}: listener PID unavailable")
        for pid in sorted(pids):
            path = process_image_path(pid)
            known = path is not None and any(
                os.path.normcase(os.path.abspath(path)) == os.path.normcase(os.path.abspath(item))
                for item in expected[port]
            )
            relation = "this release" if known else "unverified or foreign"
            details.append(f"{port}: PID {pid}, {relation}, image {path or 'unavailable'}")
    return (
        "Workstation listener remains while its launcher is absent; update not started. "
        + "; ".join(details)
        + ". The existing release has no external graceful stop for its desktop server. "
          "Close the owning services through their original owner, then retry; no process was terminated"
    )


def running_release_pids(launcher):
    """Find only processes executing this exact release, not another station copy."""
    if os.name != "nt":
        raise RuntimeError("Windows process inspection is required")
    psapi = ctypes.WinDLL("Psapi.dll", use_last_error=True)
    kernel = ctypes.WinDLL("Kernel32.dll", use_last_error=True)
    psapi.EnumProcesses.argtypes = (ctypes.POINTER(wintypes.DWORD), wintypes.DWORD,
                                   ctypes.POINTER(wintypes.DWORD))
    psapi.EnumProcesses.restype = wintypes.BOOL
    kernel.OpenProcess.argtypes = (wintypes.DWORD, wintypes.BOOL, wintypes.DWORD)
    kernel.OpenProcess.restype = wintypes.HANDLE
    kernel.QueryFullProcessImageNameW.argtypes = (wintypes.HANDLE, wintypes.DWORD,
                                                  wintypes.LPWSTR, ctypes.POINTER(wintypes.DWORD))
    kernel.QueryFullProcessImageNameW.restype = wintypes.BOOL
    kernel.CloseHandle.argtypes = (wintypes.HANDLE,)
    kernel.CloseHandle.restype = wintypes.BOOL
    capacity = 1024
    while True:
        pids = (wintypes.DWORD * capacity)()
        used = wintypes.DWORD()
        if not psapi.EnumProcesses(pids, ctypes.sizeof(pids), ctypes.byref(used)):
            raise ctypes.WinError(ctypes.get_last_error())
        if used.value < ctypes.sizeof(pids):
            break
        capacity *= 2
    target = os.path.normcase(os.path.abspath(launcher))
    matches = []
    for pid in pids[:used.value // ctypes.sizeof(wintypes.DWORD)]:
        if not pid:
            continue
        handle = kernel.OpenProcess(0x1000, False, pid)
        if not handle:
            continue
        try:
            path = ctypes.create_unicode_buffer(32768)
            size = wintypes.DWORD(len(path))
            if kernel.QueryFullProcessImageNameW(handle, 0, path, ctypes.byref(size)) and \
                    os.path.normcase(os.path.abspath(path.value)) == target:
                matches.append(pid)
        finally:
            kernel.CloseHandle(handle)
    return matches


def stop_release_for_update(release, timeout, on_running=None):
    launcher = release / EXE
    running = running_release_pids(launcher)
    if len(running) > 1:
        raise RuntimeError("Multiple processes own this release; update not started")
    if not running:
        occupied = listeners()
        if occupied:
            raise RuntimeError(describe_port_blockers(release, occupied))
        return False
    if on_running is not None:
        on_running()
    subprocess.run([str(launcher), "--exit-services"], cwd=release, timeout=min(timeout, 15),
                   check=True, creationflags=subprocess.CREATE_NO_WINDOW)
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        if not running_release_pids(launcher) and not listeners():
            return True
        time.sleep(0.2)
    raise RuntimeError("Workstation did not fully exit; update not started")


class BotConsole:
    """Use a short-lived local session; never persist its cookie or CSRF token."""

    def __init__(self, release):
        self.opener = urllib.request.build_opener(
            urllib.request.ProxyHandler({}),
            urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()),
        )
        self.csrf = ""
        session = self.request("/api/session")
        if session.get("authenticated") is not True or not isinstance(session.get("csrf"), str) or not session["csrf"]:
            raise RuntimeError("Local bot console session is unavailable; update not started")
        self.csrf = session["csrf"]
        diagnostics = self.request("/api/startup/diagnostics")
        actual = diagnostics.get("log_directory")
        expected = release / "data/main_setting/logs"
        if not isinstance(actual, str) or os.path.normcase(os.path.abspath(actual)) != os.path.normcase(os.path.abspath(expected)):
            raise RuntimeError("Local bot console does not belong to this release")

    def request(self, path, post=False):
        headers = {"Origin": BOT_CONSOLE}
        if post:
            headers["X-CSRF-Token"] = self.csrf
            headers["Content-Type"] = "application/json"
        request = urllib.request.Request(
            BOT_CONSOLE + path, data=b"{}" if post else None, headers=headers,
        )
        with self.opener.open(request, timeout=3) as response:
            if response.status != 200:
                raise RuntimeError("Local bot console request failed")
            return json.load(response)

    def state(self):
        config = self.request("/api/config")
        status = self.request("/api/status")
        enabled = config.get("enabled")
        bot = status.get("bot")
        if not isinstance(enabled, bool) or not isinstance(bot, dict) or not isinstance(bot.get("state"), str):
            raise RuntimeError("Local bot console returned an invalid state")
        return {"enabled": enabled, "running": bot["state"] == "running"}


def release_environment():
    # Standalone workbenches can intentionally disable their station bridge.
    # Never propagate that choice from a build/test shell into the desktop.
    return {k: v for k, v in os.environ.items() if k.upper() != "AGENT_STATION_URL"}


def compare_public_tools(station, wechat, voices):
    def index(rows):
        result = {}
        for row in rows:
            key = row["id"]
            if not key or key in result:
                raise RuntimeError("Invalid public tool identity")
            result[key] = row
        return result

    source = index(r for r in station if r.get("directory_package"))
    target = index(wechat)
    fields = ("installed", "enabled", "authorized", "runtime_ready", "dependencies_ready",
              "installed_digest", "installed_version", "catalog_state", "business_state", "declared_capabilities")
    if source.keys() != target.keys() or any(
            row.get(k) != target[key].get(k) for key, row in source.items() for k in fields):
        raise RuntimeError("WeChat public tool catalog differs from the workstation")
    result = {"catalog_count": len(source), "runtime_ready": sum(bool(r.get("runtime_ready")) for r in source.values())}
    speech = source.get("station-speech")
    if speech and all(speech.get(k) for k in ("installed", "enabled", "authorized", "runtime_ready", "dependencies_ready")):
        catalog = voices()
        items = catalog.get("voices") or []
        default = catalog.get("default_voice_id")
        if not items or (default and not any(v.get("id") == default for v in items)):
            raise RuntimeError("Workstation speech catalog is unavailable or inconsistent")
        result["voice_count"] = len(items)
        result["default_voice"] = bool(default)
    return result


def probe_public_tools(release):
    origin = "http://127.0.0.1:8082"
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}),
                                        urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))

    def get(path):
        req = urllib.request.Request(origin + path, headers={"Origin": origin})
        with opener.open(req, timeout=8) as response:
            return json.load(response)

    if get("/api/session").get("authenticated") is not True:
        raise RuntimeError("Workstation local session unavailable")
    return compare_public_tools(get("/api/local/project-tools")["tools"],
                                BotConsole(release).request("/api/public-tools")["tools"],
                                lambda: get("/api/local/project-tools/station-speech/synthesize"))


def read_bot_state(release):
    try:
        return BotConsole(release).state()
    except (OSError, ValueError, KeyError, TypeError) as error:
        raise RuntimeError("Cannot read the local bot state before stopping the release") from error


def restore_bot_state(release, before, timeout):
    """Only restore a bot that was enabled before this update."""
    if before is None or not before["enabled"]:
        return False
    try:
        console = BotConsole(release)
        state = console.state()
        if not state["enabled"] or not state["running"]:
            console.request("/api/bot/start", post=True)
        deadline = time.monotonic() + timeout
        while True:
            state = console.state()
            if state["enabled"] and state["running"]:
                return True
            if time.monotonic() >= deadline:
                raise RuntimeError("Bot did not resume after the release restart")
            time.sleep(0.5)
    except (OSError, ValueError, KeyError, TypeError) as error:
        raise RuntimeError("Cannot confirm the bot resumed after the release restart") from error


def probe_health(release, process, timeout, account, *, require_login=False, require_scope=False):
    token_path = physical(release / "data/applications/wechat/native/api-token")
    token = token_path.read_text(encoding="utf-8-sig").strip()
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    last_check = "waiting for management services"
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline and (process is None or process.poll() is None):
        try:
            for port in PORTS[:2]:
                with opener.open(f"http://127.0.0.1:{port}/healthz", timeout=2) as response:
                    if response.status != 200:
                        raise OSError("healthz")
            def native_read(path):
                request = urllib.request.Request(f"http://127.0.0.1:6174{path}",
                                                 headers={"Authorization": f"Bearer {token}"})
                with opener.open(request, timeout=2) as response:
                    return json.load(response)

            if native_read("/v1/status").get("state") != "ready":
                last_check = "native service is not ready"
            else:
                try:
                    login = native_read(f"/v1/accounts/{account}")
                except urllib.error.HTTPError as error:
                    if error.code != 404:
                        raise
                    login = {}
                online = login.get("authenticated") is True and login.get("connection") == "online"
                if require_scope and online and (login.get("id") != account or
                        not re.fullmatch(r"[0-9a-f]{64}", login.get("executionScope") or "")):
                    last_check = "native executionScope is unavailable"
                elif online or not require_login:
                    return online
                else:
                    last_check = "native account has not resumed its online session"
        except (OSError, ValueError):
            last_check = "a local health endpoint is unavailable"
        time.sleep(1)
    raise RuntimeError(f"Release readiness was not confirmed ({last_check})")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--release", required=True, type=Path)
    parser.add_argument("--candidate", type=Path, help="Use an existing verified LocalStation build")
    parser.add_argument("--wechat-runtime", type=Path)
    parser.add_argument("--media-directory", type=Path)
    parser.add_argument("--test", action="store_true")
    parser.add_argument("--upgrade-station-speech", action="store_true",
                        help="Upgrade the bundled station speech runner and its matching local digest pin")
    parser.add_argument("--apply", action="store_true")
    parser.add_argument("--keep-stopped", action="store_true", help="Apply and verify files without starting account services")
    parser.add_argument("--timeout", type=float, default=90)
    parser.add_argument("--native-account", default="desktop")
    parser.add_argument("--require-native-login", action="store_true",
                        help="Require an online account before stopping and after restart, including rollback")
    args = parser.parse_args()
    if os.name != "nt" or args.timeout <= 0:
        parser.error("Windows and a positive timeout are required")
    if args.require_native_login and (args.keep_stopped or not args.apply):
        parser.error("--require-native-login requires --apply and a restart")
    if args.keep_stopped and not args.apply:
        parser.error("--keep-stopped requires --apply")
    if not re.fullmatch(r"[a-zA-Z0-9_-]+", args.native_account):
        parser.error("Invalid native account ID")
    release = physical(args.release.absolute())
    if not (release / EXE).is_file() or not (release / MIGRATION).is_file():
        parser.error("An existing Windows release with a migration manifest is required")
    lock_path = release.parent / f".{release.name}-update.lock"
    lock = lock_path.open("x", encoding="ascii")
    try:
        # Keep rename staging on the release volume. Use the repository's
        # temp directory for its normal dist/release layout.
        work_parent = release.parent
        workspace_temp = release.parent.parent / "temp"
        if release.parent.name == "dist" and workspace_temp.is_dir():
            work_parent = physical(workspace_temp)
            if os.stat(work_parent).st_dev != os.stat(release).st_dev:
                work_parent = release.parent
        work = Path(tempfile.mkdtemp(prefix=f".{release.name}-update-", dir=work_parent))
        lock.write(str(work))
        lock.flush()
        print(f"Update evidence: {work}", flush=True)
        update(args, release, work)
    finally:
        lock.close()
        lock_path.unlink()


def update(args, release, work):
    candidate = physical(args.candidate.absolute()) if args.candidate else work / "candidate"
    if candidate == release or candidate.is_relative_to(release) or release.is_relative_to(candidate):
        raise ValueError("Candidate must be separate from the live release")
    if not args.candidate:
        native = station_native(release, args.wechat_runtime, work)
        command = ["powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass",
                   "-File", str(SCRIPTS / "Build-Desktop.ps1"), "-OutputDirectory", str(candidate),
                   "-LocalStation", "-WithWeChatApp", "-WithBilibiliApp", "-WithDouyinApp",
                   "-WithWeChatRuntime", "-WeChatRuntimeDirectory", str(physical(native.absolute())),
                   "-WithDocumentWorkshop", "-WithAudioWorkshop", "-WithRVCBackend", "-WithComfyUI",
                   "-WithYuE", "-WithStationSpeech", "-WithAudioCpp", "-WithOBSPreview",
                   "-WithExternalTools", "-WithProjectDevelopment", "-WithShareReader",
                   "-WithMediaUnderstanding", "-WithMusicBridge", "-WithLegacySpeech", "-WithWebSearch"]
        if args.media_directory:
            command += ["-Portable", "-MediaDirectory", str(physical(args.media_directory.absolute()))]
        if args.test:
            command.append("-Test")
        subprocess.run(command, check=True, stdin=subprocess.DEVNULL)
    candidate_report = check(candidate, work / "candidate-check.json")
    candidate_migration = validate(candidate, candidate / MIGRATION)
    write_json(work / "candidate-migration.json", candidate_migration)
    if not candidate_migration["ok"]:
        raise ValueError("Candidate migration manifest is invalid")
    verify_source_lineage(release, candidate)
    files = payload(candidate, release)
    pin = None
    if getattr(args, "upgrade_station_speech", False):
        pin = upgrade_station_speech(candidate, release, work, files)
    if SOURCE_MANIFEST in files or (candidate / SOURCE_MANIFEST).exists():
        verified_native(candidate / SOURCE_MANIFEST.parent)
    check_active_paths(release, files.values())
    write_json(work / "plan.json", {str(path): digest(physical(source)) for path, source in files.items()})
    if not args.apply:
        return
    old_report = validate(release, release / MIGRATION)
    write_json(work / "migration-before.json", old_report)
    if not old_report["ok"]:
        raise ValueError("Existing release migration manifest is invalid")
    bot_before = None
    health_options = {"require_login": True} if getattr(args, "require_native_login", False) else {}
    if health_options:
        if len(running_release_pids(release / EXE)) != 1:
            raise RuntimeError("Cannot verify a running workstation for online update")
        probe_health(release, None, args.timeout, args.native_account, **health_options)
    if args.keep_stopped:
        if running_release_pids(release / EXE):
            raise RuntimeError("Stop the workstation launcher before a keep-stopped update")
        occupied = listeners()
        if occupied:
            raise RuntimeError(describe_port_blockers(release, occupied))
    else:
        def remember_bot_state():
            nonlocal bot_before
            bot_before = read_bot_state(release)
            write_json(work / "bot-before.json", bot_before)

        stop_release_for_update(release, args.timeout, on_running=remember_bot_state)
    transaction = Replacement(release, work)
    launcher = release / EXE
    startup = subprocess.STARTUPINFO()
    startup.dwFlags |= subprocess.STARTF_USESHOWWINDOW
    process = None
    try:
        if pin and digest(release / SPEECH_REGISTRATION) != pin:
            raise RuntimeError("Voice settings changed during update")
        for relative, source in files.items():
            transaction.install(relative, source)
        report = check(release, work / "release-check.json", candidate_report.get("station"))
        metadata = migration_manifest(release)
        write_json(work / "migration-manifest.json", metadata)
        transaction.install(MIGRATION, work / "migration-manifest.json")
        migration = validate(release, release / MIGRATION)
        write_json(work / "migration-after.json", migration)
        if not migration["ok"]:
            raise ValueError("Updated release migration manifest is invalid")
        old_manifest = json.loads((release / "manifest.json").read_text(encoding="utf-8-sig"))
        write_json(work / "manifest.json", release_manifest(release, report, old_manifest))
        transaction.install(Path("manifest.json"), work / "manifest.json")
        if args.keep_stopped:
            if listeners():
                raise RuntimeError("A workstation listener started during the stopped update")
            write_json(work / "result.json", {"updated": True, "kept_stopped": True, "healthy": None, "native_login": None})
            return
        process = subprocess.Popen([str(launcher)], cwd=release, startupinfo=startup, env=release_environment())
        native_login = probe_health(release, process, args.timeout, args.native_account, require_scope=True, **health_options)
        bridge = probe_public_tools(release) if health_options else None
        restore_bot_state(release, bot_before, args.timeout)
        write_json(work / "result.json", {"updated": True, "restarted": True,
                                          "healthy": True, "native_login": native_login})
    except (Exception, KeyboardInterrupt):
        if process and process.poll() is None:
            subprocess.run([str(launcher), "--exit-services"], cwd=release, timeout=15,
                           check=True, creationflags=subprocess.CREATE_NO_WINDOW)
            process.wait(timeout=args.timeout)
        if listeners():
            raise RuntimeError(f"Services still own the release. Rollback files retained at {work}")
        transaction.restore()
        if args.keep_stopped:
            write_json(work / "result.json", {"updated": False, "rolled_back": True,
                                              "kept_stopped": True, "healthy": None, "native_login": None})
            raise
        # A failed update must not strand the old workstation in a stopped
        # state. The files are fully restored before we launch it again.
        recovered = None
        try:
            recovered = subprocess.Popen([str(launcher)], cwd=release, startupinfo=startup, env=release_environment())
            native_login = probe_health(release, recovered, args.timeout, args.native_account, **health_options)
            restore_bot_state(release, bot_before, args.timeout)
            if health_options:
                probe_public_tools(release)
            write_json(work / "result.json", {"updated": False, "rolled_back": True,
                                              "restarted": True, "healthy": True, "native_login": native_login})
        except Exception:
            write_json(work / "result.json", {"updated": False, "rolled_back": True,
                                              "restart_attempted": True,
                                              "process_running": recovered is not None and recovered.poll() is None,
                                              "healthy": False, "native_login": None})
            raise RuntimeError(f"Previous release restored but its readiness was not confirmed. Evidence: {work}")
        raise
    # Package snapshots live in WeChat's private store, outside the release
    # payload. Reconcile only after the new program is healthy. A failure here
    # must leave the new program running rather than roll it back underneath a
    # partially upgraded private package set.
    try:
        synced = sync_installed_wechat_tools(release)
    except Exception:
        write_json(work / "result.json", {"updated": True, "restarted": True,
                                          "healthy": True, "native_login": native_login,
                                          "installed_wechat_tools_synced": False})
        raise
    write_json(work / "result.json", {"updated": True, "restarted": True,
                                      "healthy": True, "native_login": native_login,
                                      "installed_wechat_tools_synced": True,
                                      "public_tools": bridge, "installed_wechat_tools_checked": synced})


if __name__ == "__main__":
    sys.exit(main())
