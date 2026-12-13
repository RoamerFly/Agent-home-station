"""Build one native Windows preview from source. Never package a live installation."""
import argparse
import json
import os
from pathlib import Path
import subprocess
import tempfile

from check_portable_release import check_component, digest, is_link
from windows_component_catalog import PLATFORM

SOURCE = Path(__file__).resolve().parents[1]
APPLICATIONS = {
    "bilibili": ("哔哩哔哩工作台", "Bilibili.exe"),
    "douyin": ("抖音工作台", "Douyin.exe"),
    "wechat": ("微信工作台", "WeChat.exe"),
}
TOOLS = {"project-development": ("项目开发", "Tool.exe")}
# Native preview versions are independent of the legacy adapter versions.
VERSION = "0.1.2"
CHANNEL = "development-preview"


def plan(kind, key):
    entries = {"application": APPLICATIONS, "tool": TOOLS}.get(kind, {})
    if key not in entries:
        raise ValueError("This component has no independent Windows build target")
    return {"target": kind, "id": key, "entrypoint": entries[key][1],
            "applications": [key] if kind == "application" else [],
            "public_tools": [key] if kind == "tool" else [],
            "station": False, "managed_python": False, "wechat_runtime": False,
            "release_channel": CHANNEL}


def source_state():
    def git(*args):
        return subprocess.check_output(["git", *args], cwd=SOURCE).strip()
    return git("rev-parse", "HEAD").decode("ascii"), bool(git("status", "--porcelain"))


def write_json(path, data):
    path.write_text(json.dumps(data, ensure_ascii=False, indent=2) + "\n", encoding="utf8", newline="\n")


def capability(kind):
    app = kind == "application"
    schema = {"type": "object", "additionalProperties": False, "properties": {}}
    if not app:
        schema["properties"] = {
            "offset": {"type": "integer", "minimum": 0},
            "length": {"type": "integer", "minimum": 0},
            "page_bytes": {"type": "integer", "minimum": 1},
            "timeout_ms": {"type": "integer", "minimum": 1},
            "resource_version": {"type": "string"},
        }
    return {
        "id": "tools.list" if app else "project.digest",
        "implementation": "ready", "discoverable": True,
        "description": "在本机发现并校验公共工具" if app else "计算主人指定文件的分段 SHA-256",
        "permissions": ["workspace.read"], "input_schema": schema, "output_schema": {"type": "object"},
    }


def directory_capabilities():
    positive = {"type": "integer", "minimum": 1}
    nonnegative = {"type": "integer", "minimum": 0}
    text = {"type": "string"}
    paging = {"limit": positive, "cursor": text}
    queries = [
        ("server_status", "列出当前调用方有权访问的根目录和逐项权限", paging),
        ("server_list", "按资源 ID 列出授权目录的直接子项", dict(paging, path=text)),
        ("server_read", "按资源 ID、相对路径和字节范围读取文件",
         dict(path=text, offset=nonnegative, length=nonnegative, page_bytes=positive,
              resource_version=text, encoding={"type": "string", "enum": ["utf8", "base64"]})),
        ("server_search", "按文件名或正文精确搜索。文件名需要 search 权限，正文另需 read。按 continuation 续查，命中位置可交给 server_read",
         dict(paging, path=text, content={"type": "string", "minLength": 1},
              mode={"type": "string", "enum": ["name", "content"]},
              encoding={"type": "string", "enum": ["utf8", "base64"]},
              max_files=nonnegative, page_bytes=nonnegative, exclude_dirs={"type": "array", "items": text})),
    ]
    for op, label, fields in queries:
        yield {"id": op, "description": label, "implementation": "ready", "discoverable": True,
               "permissions": ["workspace.read"],
               "input_schema": {"type": "object", "properties": fields, "additionalProperties": False,
                                "required": {"server_read": ["path"], "server_search": ["content"]}.get(op, [])},
               "output_schema": {"type": "object"}}


def instructions(name, exe, key, app, version):
    text = f"""# {name} · Windows x64 命令行开发预览 {version}

请在本目录打开 PowerShell。移动时保留整个文件夹。无需运行工作站或安装 Python。
"""
    if key == "bilibili":
        text += """
在新版工作站的 B 站工作台中同步作品列表和评论，点击“导出离线评论”。文件含昵称与正文，请自行保管。
将以下路径换成该 JSON 文件的位置。离线阅读时无需启动工作站、连接账号或安装公共工具。

~~~powershell
.\\Bilibili.exe --comments --input "D:\\我的评论.json" --sort hot --page 1 --page-size 20
.\\Bilibili.exe --comments --input "D:\\我的评论.json" --root 12345
~~~

默认按时间倒序，按热度用 hot。用返回的 rpid_str 替换 12345 查看该楼回复，有下一页时用 page.next_page 继续。
只包含上次作品评论同步快照和导出时已记录的删除、点赞变化，不含单独刷新楼层的增量、图片和本机草稿。
"""
    if app:
        return text + f"""
运行 `.\\{exe} --list-tools` 可查看可用的本机组件及问题。没有安装工具时列表为空。
也可运行 `.\\{exe} --list-tools --tool-root "D:\\工具\\publictools"` 选择工具目录。
组合放置时，将本文件夹放到 `applications\\{key}`，把工具文件夹放到与 applications 同级的 publictools。

只有发现兼容的项目开发工具并单独核准其程序摘要后，才能用 `--project-task` 调用文件摘要。
该操作还需要 `--approved-sha256`、`--input`、`--state`，标准输入的 caller 填 `{key}`。

查询目录需要项目开发预览 0.1.1 或兼容的新版本。先按工具说明登记目录并授权给 `{key}` 的指定会话。
将下面的程序摘要替换为可信构建记录中的 SHA-256，使用登记时的私有数据目录和会话 ID。
~~~powershell
$pin = "替换为获准的工具程序摘要"
$q = '{{"protocol":1,"task_id":"roots","caller":"{key}","tool":"project-development","action":"query","operation":"server_status","parameters":{{}}}}'
$q | .\\{exe} --project-task --approved-sha256 $pin --state "D:\\工具数据" --session demo
~~~
可按工具说明使用 server_list、server_read，项目开发 0.1.2 起还可用 server_search。同样保留本工作台的 caller 与会话参数。
应用平台登录、在线业务、图形界面和 AI 设置尚未接入此预览。
"""
    return text + """
本版可计算单文件 SHA-256，也支持在授权目录列出文件、搜索和分段读取。以下路径请换成自己的样例文件和私有任务目录。

~~~powershell
$request = '{"protocol":1,"task_id":"example-1","caller":"local-owner","tool":"project-development","action":"submit","operation":"project.digest","resources":["input"],"parameters":{}}'
$request | .\\Tool.exe --input "D:\\示例\\文件.bin" --state "D:\\工具数据"
~~~

新任务请更换 task_id。相同请求重试时读取原回执。任务数据请放在组件目录外并妥善保留。
可用 offset 和 length 指定字节范围，用 page_bytes 分页。每页摘要仅覆盖该页实际处理的字节。
若状态为 partial，使用新任务 ID 并把 continuation 作为下一次 parameters。

## 选择目录和权限

只登记用于开发的普通目录。不要把账号、登录凭据或其他私密资料放在其中。工具数据与项目须分开放置，不能互相包含。
将以下示例路径替换成实际目录。`work` 是自定义的目录代号，`list` 允许列目录，`read` 允许读文件，`search` 允许查文件名。搜索正文同时需要 search 和 read。
~~~powershell
$state = "D:\\工具数据"
.\\Tool.exe --state $state --grant work --directory "D:\\示例项目" --allow list,read,search
$OutputEncoding = [System.Text.UTF8Encoding]::new($false)
$q = @{protocol=1;task_id="q1";caller="local-owner";tool="project-development";action="query";operation="server_status";parameters=@{}}
$q | ConvertTo-Json -Compress | .\\Tool.exe --state $state
$q.resources = @("work")
$q.operation = "server_list"
$q.parameters = @{path=".";limit=20}
$q | ConvertTo-Json -Compress | .\\Tool.exe --state $state
$q.operation = "server_read"
$q.parameters = @{path="文档/说明.txt";page_bytes=65536;encoding="utf8"}
$q | ConvertTo-Json -Compress | .\\Tool.exe --state $state
$q.operation = "server_search"
$q.parameters = @{path=".";mode="name";content=".txt"}
$q | ConvertTo-Json -Compress | .\\Tool.exe --state $state
$q.parameters = @{path=".";mode="content";content="示例";limit=20}
$q | ConvertTo-Json -Compress | .\\Tool.exe --state $state
~~~
搜索按字节精确匹配并区分大小写。正文默认按 UTF-8 查找，二进制可在 content 传标准 Base64 并设 encoding 为 base64。
正文命中结果中的 path、offset、length、resource_version 可直接作为 server_read 参数，读取同一版本的匹配内容。
每页默认 100 个匹配、1000 个文件和 8 MiB 扫描量。可设置 limit、max_files、page_bytes，后两项设 0 取消对应分页边界。
空页仍可能有后续。coverage_complete 为 false 时请检查续查位置、排除目录和跳过的条目。
查询使用相对路径，子目录用 / 分隔。返回 partial 时将 continuation 整体作为下一次 parameters。
按字节读取二进制文件时用 base64。查询每次重新检查权限，文件正文不会写入任务账本。

要给工作台单独开放目录，将下面的 bilibili 换成 bilibili、douyin 或 wechat，demo 换成指定会话 ID。
按需要分别执行授权或撤销命令。撤销目录会同时清除该目录的会话授权。
~~~powershell
.\\Tool.exe --state $state --grant work --caller bilibili --session demo --allow list,read,search
.\\Tool.exe --state $state --revoke work --caller bilibili --session demo
.\\Tool.exe --state $state --revoke work
~~~
请妥善保管工具数据目录。命令行中的应用和会话是本机主人指定的范围，尚未接入平台登录身份。
完整文件管理和旧 MCP 适配器暂未随本预览交付。
"""


def build(kind, key, output):
    selected = plan(kind, key)
    if os.name != "nt":
        raise ValueError("This build requires Windows")
    output = Path(os.path.abspath(output))
    if output.exists() or any(is_link(p) for p in (output, *output.parents)):
        raise ValueError("Select a new, non-linked output directory")
    output.parent.mkdir(parents=True, exist_ok=True)
    app = kind == "application"
    name, exe = (APPLICATIONS if app else TOOLS)[key]
    revision, modified = source_state()
    # Assemble in a private sibling. Windows rename fails if another builder
    # created the destination in the meantime, preserving the previous output.
    with tempfile.TemporaryDirectory(prefix=".native-build-", dir=output.parent) as temp:
        root = Path(temp) / "package"
        root.mkdir()
        command = ["go", "build", "-trimpath", "-buildvcs=true", "-o", str(root / exe)]
        capabilities = [capability(kind)]
        if not app:
            capabilities.extend(directory_capabilities())
        version = VERSION
        if key == "bilibili":
            version = "0.2.2"
            command.extend(["-tags", "workbench_bilibili"])
            source = SOURCE / "internal/workbench/bilibili/capabilities.json"
            capabilities.extend(json.loads(source.read_bytes()))
        if app:
            command.extend(["-ldflags", "-X main.applicationID=" + key, "./cmd/application-workbench"])
        else:
            command.append("./cmd/project-tool")
        subprocess.run(command, cwd=SOURCE, check=True, env=dict(os.environ, GOOS="windows", GOARCH="amd64"))
        if source_state() != (revision, modified):
            raise ValueError("Source revision changed while compiling")
        (root / "README.md").write_text(instructions(name, exe, key, app, version), encoding="utf8", newline="\n")
        write_json(root / "capabilities.json", {"version": 1, "capabilities": capabilities})
        descriptor = {
            "schema_version": 1, "id": key, "name": name, "version": version,
            "release_channel": CHANNEL, "source_revision": revision, "source_modified": modified,
            "host_protocol": 1, "platforms": [PLATFORM], "status": "ready",
            "permissions": ["workspace.read"], "dependencies": [], "optional_dependencies": [],
            "runtime": {"transport": "native-cli", "entrypoint": exe},
            "standalone": {"mode": "cli", "protocol": 1, "entrypoint": exe},
            "files": {n: digest(root / n) for n in (exe, "README.md", "capabilities.json")},
        }
        if app:
            descriptor.update(application_protocol=1, capability_ids=[item["id"] for item in capabilities],
                              optional_dependencies=[{"id": "project-development", "version": "^0.1.0"}],
                              delegated_operations=dict.fromkeys(["project.digest", *(c["id"] for c in directory_capabilities())], "project-development"))
        write_json(root / ("app.json" if app else "plugin.json"), descriptor)
        report = check_component(root)
        if not report["ok"]:
            raise ValueError("Component check failed: " + str(report["errors"]))
        root.rename(output)
    return dict(selected, version=version, source_revision=revision, source_modified=modified,
                executable_sha256=descriptor["files"][exe])


def main():
    parser = argparse.ArgumentParser(description="构建 Windows 独立命令行开发预览")
    parser.add_argument("--kind", required=True, choices=("application", "tool"))
    parser.add_argument("--id", required=True)
    parser.add_argument("--output", type=Path)
    parser.add_argument("--plan", action="store_true")
    args = parser.parse_args()
    if not args.plan and not args.output:
        parser.error("Specify a new --output directory")
    try:
        result = plan(args.kind, args.id) if args.plan else build(args.kind, args.id, args.output)
    except (ValueError, OSError, subprocess.CalledProcessError) as exc:
        parser.error(str(exc))
    print(json.dumps(result))


if __name__ == "__main__":
    main()
