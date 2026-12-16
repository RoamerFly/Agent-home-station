"""Stage only the reviewed Windows GNU client and license texts for standalone preview."""
import argparse
import hashlib
import json
from pathlib import Path
import subprocess

from build_windows_component import is_link, write_json

ROOT = Path(__file__).resolve().parents[1]


def members(source, exe, license_path):
    crates = source / "packages/native-client-rust/crates"
    media = crates / "wechat-media"
    protocol = crates / "wechat-protocol"
    silk = protocol / "vendor/silk"
    return {
        "wx.exe": exe,
        "agent-wechat-LICENSE.txt": ROOT / "components/native-client/LICENSE.upstream",
        "wechat-media-NOTICE.txt": media / "NOTICE.md",
        "wechat-media-LICENSE-CHATLOG.txt": media / "LICENSE-CHATLOG",
        "wechat-protocol-NOTICE.txt": protocol / "NOTICE",
        "silk-LICENSE-MIT.txt": silk / "LICENSE-MIT",
        "silk-LICENSE-SDK.txt": silk / "LICENSE-SDK",
        "OpenSSL-LICENSE.txt": license_path,
    }


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    for name in ("source", "exe", "openssl-license", "output"):
        parser.add_argument("--" + name, type=Path, required=True)
    args = parser.parse_args()
    output = args.output.absolute()
    if output.exists() or any(is_link(p) for p in (output, *output.parents)):
        parser.error("Select a new output directory without links")
    source = json.loads((ROOT / "components/native-client/source-manifest.json").read_bytes())
    patch = ROOT / source["patch"]
    git = ["git", "-C", args.source]
    commit = subprocess.check_output([*git, "rev-parse", "HEAD"], text=True).strip()
    if commit != source["base_commit"] or hashlib.sha256(patch.read_bytes()).hexdigest() != source["patch_sha256"]:
        parser.error("Unexpected native source revision or patch")
    subprocess.run([*git, "apply", "--reverse", "--check", patch], check=True)
    approved = json.loads((ROOT / "scripts/wechat_native_windows_x64.json").read_bytes())
    files = members(args.source, args.exe, args.openssl_license)
    if files.keys() != approved.keys():
        parser.error("Unexpected preview file list")
    content = {}
    for name, path in files.items():
        data = path.read_bytes()
        if name.endswith(".txt"):
            data = data.replace(b"\r\n", b"\n")
        if hashlib.sha256(data).hexdigest() != approved[name]:
            parser.error("Unreviewed preview file: " + name)
        content[name] = data
    output.mkdir(parents=True)
    for name, data in content.items():
        with (output / name).open("xb") as f:
            f.write(data)
    write_json(output / "windows-native-manifest.json", {
        "schema_version": 1, "platform": "windows-x64", "files": approved,
        "native_commit": commit, "native_patch_sha256": source["patch_sha256"],
        "native_sha256": approved["wx.exe"], "live_login_verified": False,
    })


if __name__ == "__main__":
    main()
