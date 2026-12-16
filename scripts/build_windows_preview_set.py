"""Assemble local split Windows previews from one clean development revision."""
import argparse
import json
import os
from pathlib import Path
import subprocess
import tempfile
import zipfile

from build_windows_component import LEGACY_TOOLS, SOURCE, build, source_state, write_json
from check_portable_release import check_release, digest, is_link

RELEASE_VERSION = "1.0.0"

# Only components with an independent owner entry may be offered here.
APPS = {"bilibili": "哔哩哔哩工作台", "douyin": "抖音工作台", "wechat": "微信工作台"}
TOOLS = {
    "project-development": "项目开发（命令行）", "audio-workshop": "音频工坊（WAV）",
    "document-workshop": "文档工坊（DOCX、XLSX）", "web-search": "网络搜索和网页读取",
    "share-reader": "公开分享读取", "external-tools": "外部工具连接", "obs-preview": "OBS 节目预览",
    "comfyui": "ComfyUI 图像与视频生成", "media-understanding": "媒体理解",
    "yue": "YuE 原创作曲与翻唱", "rvc": "RVC 换声与人声分离",
    "audio-cpp": "audio.cpp 离线合成与转写", "station-speech": "本机语音（GPT-SoVITS）",
}
NEEDS = {
    "comfyui": ["本机 ComfyUI 服务、工作流需要的模型和节点"],
    "media-understanding": ["指定的模型服务或 audio-cpp 离线转写工具"],
    "audio-cpp": ["本机 audio.cpp 引擎及 GGUF 模型，Kokoro 需要 eSpeak NG"],
    "station-speech": ["本机 GPT-SoVITS v2 项目、专用 Python、模型和已获授权的声线"],
    "rvc": ["本机 RVC 工程、专用 Python、授权声线或 pymss 分离模型"],
    "yue": ["本机 ComfyUI、YuE2 节点和模型、用于校验成品的 FFmpeg"],
    "obs-preview": ["Microsoft Edge", "本机 OBS WebSocket v5"],
    "external-tools": ["主人登记的 HTTP 或 HTTP MCP 服务"],
    "web-search": ["可用的公开网络"], "share-reader": ["可用的公开网络"],
    "project-development": ["主人指定的工作目录和操作授权"],
}
BASE_FILES = {"AgentHomeStation.exe", "manifest.json", "Gorilla-WebSocket-LICENSE.txt",
              "RTMP-Relay-LICENSE.txt", "WebView2-LICENSE.txt",
              "data/main_setting/runtime/agent-home-station-server.exe",
              "data/main_setting/registry/migration-manifest.json",
              "data/main_setting/registry/migration-validation.json",
              *("env/windows-agent-host/" + name for name in (
                  "windows_agent_host.pyw", "windows_lpac.py", "windows_plugin_host.pyw", "windows_speech_compat.py"))}


def compress(root, target, members):
    paths = sorted(root.rglob("*"))
    if any(is_link(p) for p in paths) or {p.relative_to(root).as_posix() for p in paths if p.is_file()} != members:
        raise ValueError("Unexpected package files in " + root.name)
    with zipfile.ZipFile(target, "x", zipfile.ZIP_DEFLATED) as archive:
        for path in paths:
            archive.write(path, path.relative_to(root.parent))


def program_files(root, members):
    return {name: {"bytes": (root / name).stat().st_size, "sha256": digest(root / name)}
            for name in sorted(members)}


def record(archive, descriptor, kind, label, dest):
    key = descriptor["id"]
    return dict(id=key, kind=kind, name=label, archive=archive.name, bytes=archive.stat().st_size,
                sha256=digest(archive), folder=dest, entrypoint=descriptor["entrypoint"],
                release_version=RELEASE_VERSION, version=descriptor.get("version"),
                host_protocol=descriptor["host_protocol"],
                host_compatibility=descriptor.get("host_compatibility"), dependencies=descriptor.get("dependencies", []),
                requirements=NEEDS.get(key, ["Microsoft Edge"] if kind == "application" else []))


def build_base(work, output, revision):
    root = work / "AgentHomeStation"
    subprocess.run(["powershell.exe", "-NoProfile", "-NonInteractive", "-File", "scripts/Build-Desktop.ps1",
                    "-Target", "BaseStation", "-OutputDirectory", root], cwd=SOURCE, check=True,
                   creationflags=subprocess.CREATE_NO_WINDOW, stdout=subprocess.DEVNULL)
    report = check_release(root)
    if not report["ok"] or report["applications"] or report["public_tools"] or not report["station"]["api_version"]:
        raise ValueError("Expected a verified zero-component base station")
    archive = output / f"AgentHomeStation-{RELEASE_VERSION}-Windows-x64.zip"
    manifest = json.loads((root / "manifest.json").read_bytes())
    manifest["release_version"] = RELEASE_VERSION
    write_json(root / "manifest.json", manifest)
    compress(root, archive, BASE_FILES)
    row = record(archive, report["station"], "station", "基础工作站", root.name)
    row["api_version"] = report["station"]["api_version"]
    row["members"] = program_files(root, BASE_FILES)
    return row


def build_one(work, output, revision, kind, key, label, runtime, document_runtime=None, document_ocr=False):
    root = work / key
    pdf = document_runtime if key == "document-workshop" else None
    if pdf is not None:
        label = "文档工坊（DOCX、XLSX、PDF、OCR）" if document_ocr else "文档工坊（DOCX、XLSX、PDF）"
    meta = build(kind, key, root, runtime if key == "wechat" else None, pdf, document_ocr and pdf is not None)
    app = kind == "application"
    descriptor = "app.json" if app else "plugin.json"
    doc = json.loads((root / descriptor).read_bytes())
    if doc["source_revision"] != revision or doc["source_modified"] or doc["id"] != key:
        raise ValueError("Source changed during build")
    prefix, directory = ("App", "applications") if app else ("Tool", "publictools")
    archive = output / f"{prefix}-{key}-{RELEASE_VERSION}-Windows-x64.zip"
    # Keep the component ABI and dependency ranges independent of the suite version.
    intro = root / "README.md"
    title, body = intro.read_text(encoding="utf-8-sig").split("\n", 1)
    title = title.removesuffix(" " + doc["version"])
    intro.write_text(f"{title} · {RELEASE_VERSION}\n{body}", encoding="utf8", newline="\n")
    doc["files"]["README.md"] = digest(intro)
    doc["release_version"] = RELEASE_VERSION
    write_json(root / descriptor, doc)
    members = {descriptor, *doc["files"]}
    marker = root / "runtime/python/runtime-manifest.json"
    if marker.is_file():
        members.add("runtime/python/runtime-manifest.json")
        members.update("runtime/python/" + name for name in json.loads(marker.read_bytes())["files"])
    compress(root, archive, members)
    row = record(archive, dict(doc, entrypoint=meta["entrypoint"]), kind, label, directory + "/" + key)
    row["members"] = program_files(root, members)
    return row


def migration_index(rows):
    by_id = {row["id"]: row["archive"] for row in rows if row["kind"] == "tool"}
    if set(by_id) & LEGACY_TOOLS.keys():
        raise ValueError("A compatibility-only tool cannot have an archive")
    return [
        dict(id=key, note=item["note"], replacements=[
            dict(id=target, purpose=purpose, archive=by_id[target])
            for target, purpose in item["choices"].items()
        ]) for key, item in LEGACY_TOOLS.items()
    ]


def verify_installation(directory):
    """Read back the shipped guide and ZIP layout without starting any program."""
    manifest = json.loads((directory / "组件兼容性.json").read_bytes())
    rows = manifest["components"]
    if manifest["release_version"] != RELEASE_VERSION or any(
            row["release_version"] != RELEASE_VERSION or
            not row["archive"].endswith(f"-{RELEASE_VERSION}-Windows-x64.zip") for row in rows):
        raise ValueError("分包发布版本不一致")
    instructions = (directory / "安装说明.md").read_text(encoding="utf-8-sig").splitlines()
    expected = {"agent-home-station": "station", **dict.fromkeys(APPS, "application"),
                **dict.fromkeys(TOOLS, "tool")}
    if len(rows) != len(expected) or {r["id"]: r["kind"] for r in rows} != expected:
        raise ValueError("独立组件缺失、重复或类型不符")
    if manifest["legacy_tools"] != migration_index(rows):
        raise ValueError("旧版工具替代入口不一致")
    names = {p.name for p in directory.glob("*.zip")}
    if len(names) != len(rows) or names != {r["archive"] for r in rows}:
        raise ValueError("组件清单与 ZIP 不一致")
    for row in rows:
        check_install_entry(directory, instructions, row)


def check_install_entry(directory, instructions, row):
    key, kind = row["id"], row["kind"]
    folder, marker = {"station": ("AgentHomeStation", "manifest.json"),
                      "application": ("applications/" + key, "app.json"),
                      "tool": ("publictools/" + key, "plugin.json")}[kind]
    root = folder.split("/")[-1]
    entry = row["entrypoint"]
    requirements = "、".join(row["requirements"]) or "随包提供基础环境"
    line = f"| {row['name']} | `{row['archive']}` | `{folder}/{entry}` | {requirements} |"
    if row["folder"] != folder or instructions.count(line) != 1:
        raise ValueError(f"{key} 安装说明与组合位置、入口或依赖不一致")
    path = directory / row["archive"]
    if path.stat().st_size != row["bytes"] or digest(path) != row["sha256"]:
        raise ValueError(f"{key} 压缩包摘要不一致")
    with zipfile.ZipFile(path) as archive:
        files = [info.filename for info in archive.infolist() if not info.is_dir()]
        expected = {root + "/" + name for name in row["members"]}
        if (len(files) != len(expected) or set(files) != expected or
                len({f.casefold() for f in files}) != len(files) or
                not {root + "/" + marker, root + "/" + entry} <= expected):
            raise ValueError(f"{key} 解压目录、清单或程序入口缺失")
        descriptor = json.loads(archive.read(root + "/" + marker).decode("utf-8-sig"))
        if "release_version" in row and descriptor.get("release_version") != row["release_version"]:
            raise ValueError(f"{key} 包内发布版本不一致")
        identity = descriptor["station"] if kind == "station" else descriptor
        standalone = identity if kind == "station" else identity["standalone"]
        if identity.get("id") != key or standalone.get("entrypoint") != entry:
            raise ValueError(f"{key} 程序声明与安装入口不一致")


def guide(rows, revision):
    docs = ("文档工坊含独立 PDF 文字提取和 DOCX 导出，扫描件 OCR 另需环境。" if
            any(r["id"] == "document-workshop" and "PDF" in r["name"] for r in rows)
            else "文档基础包不含 OCR、PDF 转换或字体资源。")
    if any(r["id"] == "document-workshop" and "OCR" in r["name"] for r in rows):
        docs = "文档工坊含 PDF 查读与导出、图片及扫描 PDF 离线中英文 OCR。识别结果请对照原文检查。"
    old_names = []
    for item in migration_index(rows):
        choices = "<br>".join(f"{r['purpose']} `{r['archive']}`" for r in item["replacements"])
        old_names.append(f"| `{item['id']}` | {choices} | {item['note']} |")
    replacements = "\n".join(old_names)
    table = "\n".join(
        f"| {r['name']} | `{r['archive']}` | `{r['folder']}/{r['entrypoint']}` | "
        + ("、".join(r["requirements"]) or "随包提供基础环境") + " |" for r in rows)
    return f"""# Windows x64 模块安装说明 · {RELEASE_VERSION}

这是 {RELEASE_VERSION} 预发布版。应用和工具清单中的 version 用于内部兼容性检查，release_version 是统一下载版本。源码提交 `{revision[:8]}`。请解压到新目录试用，保留正在使用的版本和数据。

组合安装先解压 `Windows-Setup-{RELEASE_VERSION}.zip`，再把所需程序包原样放到安装助手旁边。

## 先选要下载的文件

- 只用工作站、一个工作台或一个工具，按下表只取对应的 ZIP，解压后保留整个文件夹。单独使用时不用创建 applications 或 publictools。
- 想让工作台共用工作站的 AI，下载基础工作站和所需工作台。打开工作站并配置 AI，再到工作台授权连接。也可以只用工作台自己的 AI，此时不能继承工作站人格。
- 想让 Agent 操作项目文件，另取项目开发工具，指定项目目录并按需授权。安装程序不会自动获得目录读写或删除权限。
- 想保留旧数据，先备份正在使用的目录，再按升级说明操作。请勿把 ZIP 直接覆盖解压到正在使用的目录。

## 自动放到对应目录

1. 从可信来源取得同一批的 `安装组件.exe`、`组件兼容性.json` 和下表中需要的 ZIP，放在一起。其余 ZIP 可以不下载。只用一个程序也可跳过助手，按下节手动解压。
2. 双击 `安装组件.exe`，按回车新装，按提示输入所需编号。要同时装工作站、B 站和工具，请把三者的编号都选上。填写新文件夹的完整路径，例如 `D:\\我的工作站`。父目录要已存在。
3. 核对显示的入口和额外依赖，输入 Y 确认。助手检查清单与压缩包，解压到临时位置后再放入目标目录。只安装程序，不打开应用、不申请账号权限、不下载模型。
4. 以后增加组件，选择补装，一次选一个。指定包含 `applications` 或 `publictools` 的根目录。已有同名目录不会被覆盖，升级请按下文操作。

## 已经解压过或想检查旧目录

- 输入 3，拖入含 `applications` 或 `publictools` 的根目录，查看组件位置、版本和同批程序文件校验结果。发现同一 ID 有多个版本时，先退出相关程序，保留需要的版本，将其余目录移到这两个文件夹之外。检查不会启动程序。
- 「已发现」表示找到程序，仍需核对版本或放置位置。「已安装」表示本批文件核对通过，基础工作站只核对桌面和后台程序。「已登记」保留原位置。「已停用」需要选 13 才能重新接入。「配置待核对」会列出所需的本机服务或模型。选项 3 不读取个人配置。需要确认能否启动时，选 16 查看离线自检结果。
- 看到「待移动」时按提示移动完整目录。「冲突」时先核对重复安装和外部登记。「故障」时保留原程序及数据，根据提示恢复。
- 输入 4，拖入同批 ZIP 或含 `app.json`、`plugin.json` 的程序文件夹，也可选含 `manifest.json` 的工作站目录。再选新装或补装。仅复制清单内且摘要一致的文件，原目录保持不动。登录、草稿、模型和自行添加的文件不会一起复制。使用其他批次的组件时，请配对使用那一批的助手和清单。
- 若选择了 `applications` 或 `publictools` 本身，请退回上一级。若解压后多套一层，移动含清单的那层文件夹即可。

## 只用一个工作台或工具

只选表中对应的一个 ZIP。右键选「全部解压」，打开里面以组件 ID 命名的文件夹。双击下表最后一级的 EXE 即可打开。项目开发工具从 PowerShell 运行，授权和命令示例见同目录的 `README.md`。保留整个文件夹和随附环境。

| 想用的功能 | 要选的文件 | 组合安装位置与入口 | 另需准备 |
| --- | --- | --- | --- |
{table}

## 旧版工具该选哪个包

按用途选一项即可。旧名称不再单独提供下载。新建任务前，先查清旧任务是否已完成，避免重复提交。

| 旧名称 | 现在下载 | 原有数据和任务 |
| --- | --- | --- |
{replacements}

## 和工作站一起用

1. 先解压基础包，打开 `AgentHomeStation` 文件夹，确认能看到 `AgentHomeStation.exe`。
2. 把工作台 ZIP 解压出来的整个文件夹放进 `applications`。例如 `applications/bilibili/Bilibili.exe`。如果解压后多套了一层压缩包名称，只移动包含 `app.json` 的那层文件夹。
3. 把工具 ZIP 解压出来的整个文件夹放进 `publictools`。例如 `publictools/web-search/Tool.exe`。以包含 `plugin.json` 的文件夹为准。
4. 启动工作站，再打开工作台。选用工作站 AI 时在工作站配置模型，按需选择人格继承。使用独立 AI 时在工作台配置，无法继承工作站人格。发现工具后仍须按入口授权，实际可调用项以当前工作台为准。

只组合工作台和工具时，在一个空目录内新建并排的 `applications` 和 `publictools`，按第 2、3 步放置即可。

### 在工作站使用 YuE 作曲

将 `yue` {RELEASE_VERSION} 放到 `publictools`，准备仅监听 `127.0.0.1` 的本机 ComfyUI、YuE2 节点和模型。在工具管理中打开 YuE，按主聊天、B 站、抖音或微信本人私聊分别填写端口并核对进程，勾选原创或翻唱，开启媒体权限。在新对话先预检歌词、风格、时长和采样参数，确认后提交一次。凭任务编号查进度、请求取消或导出。翻唱须在同一入口允许读取项目，提交会复制指定录音到本机后端。请只使用有权处理的 PCM16 WAV，最多 64 MiB。导出 FLAC 须有项目新建权限，可信 FFmpeg 须加入 Windows PATH 并重启工作站。项目权限依赖 `project-development`。授权独立于图片视频工作流。

独立 B 站和抖音在「总览与聊天 → ComfyUI」选「YuE 作曲」。独立微信暂停 Agent 后在「可信私聊的本机 ComfyUI」为指定联系人选择「YuE 作曲」，核对并授权后恢复 Agent。各独立工作台可撤销现有工作流授权后切换。

### 在工作站换声或分离人声

把 `rvc` {RELEASE_VERSION}、`project-development` {RELEASE_VERSION} 放在 `publictools`，按 RVC 工具说明在家目录和微信项目目录外准备可信程序、配置和模型。先在「项目开发」为相应入口允许读取和新建文件。在「RVC 换声与人声分离」填写 `rvc.json` 路径，点「核对 RVC 资源」，为主聊天、B 站、抖音或微信本人私聊分别选择有权使用的声线和模型并批准。微信还需单独允许本人私聊写入项目。

发起新请求时说明项目中的素材和新文件名，分离时指定输出前缀。每条 WAV 独立保存。若只保存了部分音轨，先核对文件和写入记录，再指定剩余轨名和新前缀补存。补存会重新运行分离。

### 在工作站使用本机登记声线

把 `station-speech` {RELEASE_VERSION} 和 `project-development` {RELEASE_VERSION} 分别放入 `publictools`。按本机语音工具 README 登记你有权使用的 GPT-SoVITS 声线。把程序、模型及登记文件放在家目录和微信项目目录外。先在「项目开发」为需要的入口批准新建文件，再在「本机语音」的「登记声线合成」填写登记 JSON 路径，点「核对登记声线」。核对程序和语速范围后，为主聊天、B 站、抖音或微信本人私聊勾选声线并批准。微信本人私聊还需单独允许项目写入。只能处理批准后的新请求，不能自动发送。更换配置后请停用并重新核对。audio.cpp 可另行授权。

### 在工作站使用媒体理解

把 `project-development` {RELEASE_VERSION} 和 `media-understanding` {RELEASE_VERSION} 放到 `publictools`。按后者的 README 准备模型服务 JSON，保存在工作站家目录和微信项目目录外。先在「项目开发」批准相应入口读取项目，再在「媒体理解」为主聊天、B 站、抖音或微信本人私聊分别填写配置路径，点「核对媒体服务」，确认地址与模型，按需勾选后批准。每个入口只可使用自己的项目素材。微信还需本人绑定和私聊项目读取权限。

例如在新消息中明确要求“将项目中的封面.png 和图二.png 提交给已批准的图片服务，比较两张图”。指定素材和提示词会提交给所选服务，可能计费。若只需本机语音转写，请单独批准 audio.cpp。变更配置后需重新核对，停用无法撤回已提交的请求。

### 在工作站使用独立 ComfyUI

1. 把独立工具 `comfyui` {RELEASE_VERSION} 整个文件夹放进 `publictools`，自备节点和模型，启动仅监听 `127.0.0.1` 的可信 ComfyUI。打开工作站的媒体权限。
2. 在「项目工具 → 公共工具」找到 ComfyUI，展开「独立 ComfyUI · 按入口授权」。主聊天、B 站、抖音和微信本人私聊分别设置。填写本机端口，工作流目录留空使用工具内置模板。点「核对工作流」，核对进程、程序来源、清单和工作流指纹，只勾选可信工作流，再批准该入口。微信需绑定本人并允许私聊回复。
3. 在刚授权的入口发起新请求，例如「列出独立 ComfyUI 允许的工作流和参数」。提交后用返回的任务编号查询进度或请求取消。结果不明时先查原任务，取消后再确认最终状态。关闭媒体权限会保留查询和取消能力。停用入口授权不会停止后端任务。
4. 需要另存时，把 `project-development` 放进 `publictools`，在「项目开发」授权同一入口访问项目并勾选新建文件。微信还需允许该私聊项目读写。任务完成后可说「把这个任务的第一张图另存为 封面.png」。视频使用新的 MP4 文件名。保存不会自动发送或投稿。更换后端进程或更新工具后请重新核对授权。独立包与原有受管服务分别记录任务，编号不能通用。

### 在工作站转写项目 WAV 或合成语音

1. 将 `project-development` 和 `audio-cpp` 两个完整目录放到 `publictools`。在「项目工具 → 公共工具 → 项目开发」允许所需入口读取项目。微信须已绑定本人，并允许该私聊读取项目。
2. 打开「audio.cpp 语音引擎」的「本机语音转写与合成 · 按入口授权」，在对应入口填写资源目录或 `audio.json` 的完整路径。资源目录内应有 `runtime/engine/audiocpp_cli.exe`、配套运行库和 `models` 下的 SenseVoice GGUF。资源在工具旁时可留空。工具包不含引擎和模型。将资源放在项目目录外。
3. 点「核对本机转写资源」，确认工具、引擎、依赖和模型摘要，勾选信任后批准转写。将 WAV 放到该入口的 `projects` 中，新发消息「请转写 录音.wav」。此工具只读取项目音频副本，转写文字交给当前模型。无需开启文件写入。独立工作台另行授权。

合成语音时，在「项目开发」为目标入口勾选「新建文件」，微信本人私聊还需允许项目写入。核对合成资源时请准备 Kokoro GGUF 和 `runtime/phonemizer` 中的 eSpeak NG。也可以填写 `audio.json` 的完整路径，通过 `tts_model` 和 `phonemizer` 指定资源。核对引擎、发音器、模型摘要并批准合成，新发消息「将『你好』合成为 问候.wav」。成品保存在该入口的 `projects`，不会自动发到平台。合成和转写分别批准、分别停用。文字由本机命令行传递，避免输入凭据或其他机密。

### 在工作站批准外部工具

将 `external-tools` {RELEASE_VERSION} 目录放进 `publictools`。按工具说明在家目录和微信项目目录外准备可信的登记 JSON 文件。在「工具管理 → 外部工具连接」找到要授权的入口，填写完整路径并点「核对登记文件」。HTTP 文本与异步任务可以分别选择。对 HTTP MCP 服务点「读取 MCP 目录」，可翻页后逐项勾选。检查来源、说明和参数后批准。主聊天、B 站、抖音和微信本人私聊各自授权。可以在新对话中先让助手列出已批准工具，再指定名称和参数。调用可能收费或修改外部数据，勿提交隐私信息。异步任务按编号查询，取消请求发出后再核实结果。登记文件变化请停用原授权后重新核对。工作站已有的受管连接保持独立。

### 在工作站批准公开联网

1. 将 `web-search` 或 `share-reader` 整个目录解压到工作站的 `publictools`，打开「项目工具 → 公共工具」中的「网络搜索」或「分享内容读取」。
2. 在「公开联网 · 按入口授权」核对工具和 Python 两份清单摘要，只为需要的入口勾选信任并批准联网。主聊天、B 站、抖音和微信本人私聊分别授权。微信须已绑定本人并允许该私聊回复。各入口均无需项目文件权限。
3. 批准后新发消息，例如「请查找这个公开网页的标题」。检索词和网址会发往公网，内容交给当前模型。不要提交隐私信息或带登录凭据的链接。可以在原处逐项停用，已发出的请求无法撤回。独立工作台的权限在各自的应用里设置。

### 在工作站按聊天入口查读项目文档

1. 将 `project-development` 和 `document-workshop` 两个完整目录放进工作站的 `publictools`。先在「项目工具 → 公共工具 → 项目开发」批准所需入口查读项目目录。只读文档不需要授予写入或隔离运行权限。
2. 回到「公共工具」，打开「文档工坊」。核对工具和 Python 两份清单的 SHA-256，在对应入口确认信任后点「批准主聊天查读」「批准 B 站查读」或「批准抖音查读」。如已有未完成的项目写入任务，无需为开启文档查读而重新批准项目开发工具。
3. 把文件放进对应的目录。主聊天用家目录的 `projects`，工作站内 B 站用 `Workbenches/bilibili/projects`，抖音用 `Workbenches/douyin/projects`。发起新对话请求，例如「请阅读 报告.docx 的前 500 字」或「识别 扫描件.pdf 的第 2 页」。扫描识别需要带 OCR 的文档工坊。识别在本机完成，提取的文字会交给当前聊天模型。
4. 在文档工坊可单独停用某个入口的查读。旧版主聊天授权不会授予 B 站或抖音。更换工具或运行环境版本、重新批准项目目录后，请重新核对文档工坊授权。

### 在独立创作者工作台查读文档

如需在独立 B 站或抖音中查读文档，请把项目开发和文档工坊两个完整目录放进 `publictools`。在「总览与聊天 → 项目文件」选择项目目录，勾选「读取文件」。展开文档工坊核对版本、路径和两份清单摘要，确认信任后勾选文档查读，再点「确认授权」。新授权会替换此工作台的上次项目授权。试着让助手读取 `报告.docx` 的前 500 字，带 OCR 的版本还可识别扫描 PDF。提取内容会返回当前模型。工作站的授权不会自动授予单独运行的工作台。

如需另存文档，请在同一授权页允许读取和新建文件，核对文档工坊后勾选「允许另存新文件」。这项权限可与文档查读分别选择。试着说「把项目里的 讲稿.txt 生成 讲稿.docx，标题用本周更新」。支持 UTF-8 文本和工坊版式 JSON，已有工坊 DOCX 可调整主标题字号并另存。PDF 版可从 DOCX 导出 PDF、从指定 PDF 页提取文字到 TXT。OCR 版可把识别文字另存为 TXT。使用新文件名，导出排版和识别文字需人工核对。

独立 B 站和抖音可在「总览与聊天 → ComfyUI」使用本机工作流。把 `comfyui` {RELEASE_VERSION} 文件夹放进 `publictools`，自行启动只监听 `127.0.0.1` 的可信服务并备好节点和模型。要保存成品，先安装 `project-development`，在「项目文件」授权新建文件。关闭公开联网，填写端口，工作流目录可留空使用内置模板。点「核对工作流」，核对进程、工具来源、参数和指纹，只勾选可信工作流。试问「列出允许的工作流和必填参数」。提交后用任务编号查询或请求取消，确认完成后可让助手另存为项目内新的 PNG 或 MP4。关闭授权不会停止后端任务。在相同账号、登录、AI 设置和后端下重新授权原工作流，可到「生成任务」查看上次记录。提交结果不明时先核对原任务，避免重提。

独立 B 站和抖音如需换声或分离音轨，将 `rvc` {RELEASE_VERSION} 和 `project-development` {RELEASE_VERSION} 放入 `publictools`。按 `rvc/README.md` 在项目目录外准备可信程序、模型和 `rvc.json`。在「总览与聊天 → 项目文件」允许读取和新建文件，填入配置路径，点「核对 RVC 资源」，分别勾选有权使用的声线和分离模型。示例请求为“用 demo 声线把人声.wav 降两个半音，另存 新人声.wav”或“用已选分离模型处理歌曲.wav，文件名前缀用 试音”。请换成自己的声线编号和文件。分离结果会按轨另存为 `试音-轨名.wav`，不会自动发送。部分保存时请核对写入记录，更换前缀并指定缺少的轨名补存，补存会重新分离。

独立 B 站和抖音如需使用本机 GPT-SoVITS 声线，将 `station-speech` {RELEASE_VERSION} 和 `project-development` {RELEASE_VERSION} 放到 `publictools`。按 `station-speech/README.md` 在项目目录外登记你有权使用的声线。打开「总览与聊天 → 项目文件」，允许「新建文件」，在「登记声线合成」填写已登记的 JSON 路径。点「核对登记声线」，确认程序和资源可信，勾选允许的声线并确认授权。可在新会话中要求“请用登记声线 demo 合成一段开场白，语速 1.2，另存 开场.wav”，将 demo 和语速替换为实际登记值。成品只保存到本机，不自动发送。audio.cpp 仍可单独选择。

独立 B 站和抖音可在「总览与聊天 → 项目文件」单独授权媒体理解。将 `media-understanding` 和 `project-development` 两个完整目录放在 `publictools`。按 `media-understanding/README.md` 的示例，在项目和工具目录外保存个人服务配置，例如 `D:\\个人设置\\media.json`。只填写要使用的服务。允许读取项目文件，填入配置文件路径，点「核对媒体服务」，核对工具来源、服务地址和模型。按需勾选图片分析、WAV 听辨或服务端语音转写，点「确认授权」。修改配置后重新核对。

指定的素材原文和提示词会发往所选服务，可能产生费用。分析结果会交给当前聊天 AI。试问「请用媒体理解比较 封面.png 和 图二.jpg，指出画面差别」。图片支持 PNG、JPEG、GIF 和 WebP。听辨接受 PCM WAV。服务端转写需要单声道 16 kHz PCM16 WAV。只在本机转写时，单独使用 audio.cpp，不勾选服务端转写。

如需合成语音，在「总览与聊天 → 项目文件」单独授权。将 `project-development` 和 `audio-cpp` 放入 `publictools`。在合成资源栏填写资源目录或 `audio.json` 的路径。需自备 `runtime/engine` 中的 audio.cpp 引擎、`runtime/phonemizer` 中的 eSpeak NG 和 `models` 下的 Kokoro GGUF。路径不同可在配置中设置 `engine`、`phonemizer`、`models` 和 `tts_model`。资源放在项目外。只须允许新建文件，点击「核对本机合成资源」，核对来源和摘要后勾选「合成语音」并确认。试问「把『你好，今天是星期一。』以 1.1 倍语速合成为 问候.wav」。合成只在项目内新建 WAV，不覆盖同名文件或自动发送。长文本可分段另存。

如需本机语音转写，在「总览与聊天 → 项目文件」授权。将 `project-development` 和 `audio-cpp` 完整解压到 `publictools`。引擎和模型需自备。填写含 `runtime/engine/audiocpp_cli.exe`、配套运行库和 `models` 的本机资源目录，或填写 `audio.json` 的完整路径。只有一个 `sensevoice-*.gguf` 时可自动选择，多个模型请通过 `asr_model` 指定。资源放在项目外，详见 audio-cpp 的 README。允许读取项目文件，点击「核对本机转写资源」，确认引擎、模型和摘要后勾选转写。只需读权限，无需音频工坊。试问「请转写项目中的 录音.wav」。此工具在本机处理 WAV，转写文字会交给当前 AI。普通文件读取仍可能把文件内容交给模型。

如需剪辑音频，将 `project-development` 和 `audio-workshop` 的完整目录放到 `publictools`。在独立 B 站或抖音的「总览与聊天 → 项目文件」选择项目目录，勾选「读取文件」和「新建文件」。核对音频工坊的版本、路径及两份清单摘要，勾选「音频剪辑」，确认授权。把整数 PCM WAV 放进项目，再试「从 录音.wav 第 2 秒开始保留 5 秒，转为单声道，另存为 片段.wav」。目标须为新文件，输入和输出各限 512 MiB。剪辑操作只向模型返回处理信息。普通文件读取仍可能将项目内容交给模型。

工作站内微信的文档查读只给本人私聊。请先绑定本人，允许该私聊回复和读取项目，再在「项目开发」中批准「工作站微信」。回到「文档工坊」，核对两份清单后批准「微信本人私聊」查读。从本人私聊发起新请求，例如「读取这个会话项目中的 报告.docx」。查读结果会进入当前模型和本私聊答复。不会读取群聊或其他会话目录，即使已另开账号级文件读取。停用文档查读不会撤销普通文件授权。

### 在独立 B 站或抖音中调用外部工具

独立 B 站和抖音如需外部文本工具，把 `external-tools` {RELEASE_VERSION} 放在 `publictools`。按工具 README 在项目外自备登记文件。进入「总览与聊天 → 联网工具 → 已登记的外部工具」，填写 JSON 路径，点「核对登记文件」。HTTP 工具和 Job 可直接勾选。HTTP MCP 须点选服务读取目录，按需翻页再勾选。仅批准可信工具，参数会发送给服务，结果会交给当前 AI。不要把密钥放入工具说明、参数或会话。异步任务按返回编号查询或请求取消，取消后再查状态。结果不明时先在服务端核对，避免重复扣费。点「关闭外部工具」可撤销，已提交的任务仍可能运行。

### 核对未收到结果的评论操作

在独立 B 站或抖音工作台打开「角色及设置 → 管理账号与授权 → 本机互动记录」。B 站点「核对互动记录」，抖音点「查看待核对记录」。按作品和评论编号查看哪些操作还没有明确结果，点「定位原评论」会打开作品，展开对应楼层并聚焦评论。此操作不会重新发送。

抖音需要开启本人作品和评论读取，只检查已同步作品。缺少缓存时，请手动刷新作品、评论或对应楼层。弹幕请在执行回合或平台核对。定位到的内容来自本机，平台是否受理仍以实际回执为准。

### 打开独立 OBS 节目预览

将 `obs-preview` {RELEASE_VERSION} 完整目录放入 `publictools`。可以双击其中的 `Tool.exe`，也可以在工作站「工具管理 → OBS 节目预览」或独立 B 站、抖音的「角色及设置 → OBS 节目预览」点「打开独立预览」。从这些入口打开时，先核对版本、路径和程序摘要，再确认。

在新窗口输入本机 OBS WebSocket 端口和密码。要看第二个实例，再开一个窗口，输入对应端口和密码。停止只影响当前窗口。预览无需配置 AI，画面和密码不交给 Agent。请自行安装 OBS Studio，启用 WebSocket v5 身份验证。

### 在独立 B 站或抖音中公开联网

1. 在 `publictools` 放入完整的 `web-search` 或 `share-reader` 文件夹，两者可单独使用。无需项目开发工具或项目目录。
2. 保存 AI 设置后进入「总览与聊天 → 联网工具」，展开工具信息核对版本、路径、工具清单与 Python 清单摘要。勾选需要的工具，点「开启联网」。
3. 可请求「查询这个公开网页的主要内容并标明来源」、搜索关键词、读取 RSS 或 Atom、解析公开分享链接。请给出公开网址。公开读取不携带应用登录，视频号账号操作需要微信工作台。
4. 检索词或网址会发送到公网，结果会交给当前模型。请勿输入私人信息。如已开启项目文件或本机作品权限，先核对是否允许同时联网。切换后使用单独的聊天记录。点击「关闭联网」可返回原会话，已发出的请求无法撤回。重启、切换 AI 或切换账号后须重新开启。查看历史记录不会恢复联网权限。

### 在工作站里另存项目文档

1. 把 `project-development` 和 `document-workshop` 放在 `publictools` 下。打开「公共工具 → 项目开发」，给需要的入口批准项目读取和「新建文件」。工作站微信还需绑定本人并允许该私聊回复、读取和写入项目。
2. 在「文档工坊」核对工具和 Python 两份清单摘要。找到主聊天、B 站、抖音或微信本人私聊，勾选对应的另存授权，点击批准。查读和另存分别开关。查读会把提取的文字交给模型，另存只返回处理信息。普通项目读取权限仍可能把文件内容交给模型。
3. 在对应入口的 `projects` 放入 `讲稿.txt`，发起新请求「把讲稿生成 讲稿.docx，标题用本周更新」。目标必须是新文件。工坊 DOCX 可另存主标题字号修改版。含 PDF 的版本可导出 PDF、按页提取 TXT。OCR 版可将图片或扫描 PDF 的文字另存为 TXT，识别结果需复核。微信仅处理批准后的本人私聊新请求，不自动发送成品。

### 在工作站里剪辑项目音频

1. 将 `project-development` 和 `audio-workshop` 完整解压到 `publictools`，刷新「公共工具」。在「项目开发」中选择需要的入口，允许读取项目并勾选「新建文件」。工作站微信还要先绑定本人，允许该私聊回复、读取和写入项目。
2. 打开「音频工坊」，核对工具和 Python 的两份清单摘要。分别在主聊天、B 站、抖音或微信本人私聊下勾选信任，点击对应的批准剪辑按钮。更换工具版本或重新批准项目权限后须重新核对。
3. 在对应入口的 `projects` 里放入整数 PCM WAV。向该入口发起新请求，例如「把 录音.wav 从第 2 秒起保留 5 秒，转为单声道，另存 片段.wav」。输出为新建的 16 位 WAV，输入和输出各限 512 MiB。可在项目写入记录核对结果。微信只处理批准后的本人私聊新请求，限该私聊项目，不自动发送成品。

### 在独立微信查读项目文档

把项目开发和文档工坊完整解压到 `publictools`，使用带原生运行环境的微信工作台。暂停 Agent，在「模型与语音 → 可信私聊的项目文件」检查权限，选择可信私聊和项目目录，允许读取文件。展开文档工坊核对版本、路径及两份清单摘要，再勾选文档查读并确认。已有授权需要先撤销再重新选择。只在启动后处理该联系人新发来的私聊请求。提取的文字会交给当前 AI，回复可能包含项目内容。群聊、历史补录和后台任务不能借用此授权。更换文档工坊后须重新核对，普通文件权限单独生效。

独立微信如需调用外部文本工具，把 `external-tools` {RELEASE_VERSION} 解压到 `publictools`，登记 JSON 文件放在授权项目外。保存角色引擎、私聊回复范围、可信用户与高权限会话。暂停 Agent，在「模型与语音 → 可信私聊的外部工具」点「检查外部工具权限」。指定联系人和登记文件，核对来源后逐项勾选。读取 HTTP MCP 目录会访问所选服务，可按需翻页。启动 Agent 后授权只用于该联系人的新私聊。参数会传给服务，返回文本交给当前 AI，可能计费或写入数据。异步任务请按编号查询，取消后再确认。切换 AI 或登记文件后请撤销旧授权再核对。

独立微信公开联网时，将 `web-search` 或 `share-reader` 整个目录放进 `publictools`。无需安装项目开发或开放工作区。登录原生微信，保存 AI 来源、微信角色引擎、私聊回复范围、可信用户和高权限会话。暂停 Agent，在「模型与语音 → 可信私聊的公开联网」检查权限，按联系人选择工具并核对路径和摘要，确认后启动 Agent。只有新私聊能使用这些权限。检索词或网址会发往公网，结果交给当前 AI。可逐人撤销，切换 AI 来源或更换工具后请重新授权。

微信工作台也支持独立授权「允许另存新文件」。请同时允许工作区写入、项目读取和新建文件。只在本机项目保存成品，不自动发送。

独立微信如需换声或分离音轨，将 `rvc` {RELEASE_VERSION} 和 `project-development` {RELEASE_VERSION} 放进 `publictools`。按 `rvc/README.md` 在项目外准备可信工程、模型和配置。暂停 Agent，在「可信私聊的项目文件」指定联系人和项目，允许读取和新建文件。填写 `rvc.json` 路径，点「核对 RVC 资源」，只勾选该联系人可用的声线和分离模型，授权后恢复 Agent。成品逐轨另存，不自动发送。部分成功时先核对记录，再换前缀并指定缺少的轨名补存。

独立微信如需登记声线合成，把 `station-speech` {RELEASE_VERSION} 和 `project-development` {RELEASE_VERSION} 放进 `publictools`。按 `station-speech/README.md` 在项目外登记你有权使用的声线。暂停 Agent，在「可信私聊的项目文件」指定联系人和项目，允许新建文件，填入登记 JSON 完整路径，点「核对登记声线」。确认本机程序可信，只勾选该联系人可用的声线，授权后恢复 Agent。只接受此后新私聊的明确请求，成品另存为项目 WAV，不自动发送。修改配置或 AI 来源后请先撤销并重新核对。

独立微信如需分析项目素材，把 `project-development` {RELEASE_VERSION} 和 `media-understanding` {RELEASE_VERSION} 放进 `publictools`。按 `media-understanding/README.md` 在项目外准备服务 JSON。暂停 Agent，在「可信私聊的项目文件」选择联系人和项目，允许读取文件，填写配置路径，点「核对媒体服务」。确认地址与模型后按需勾选图片分析、音频听辨或服务端转写，授权后恢复 Agent。只处理获准私聊的新请求。指定素材与提示词将提交给所选服务，可能计费，结果交给当前 AI。只需本机转写时选 audio.cpp。更换配置或 AI 来源后请撤销旧授权并重新核对。

独立微信使用本机生成时，把 `comfyui` {RELEASE_VERSION} 文件夹放进 `publictools`。自备工作流所需节点与模型，启动仅监听 `127.0.0.1` 的可信 ComfyUI。保存微信角色引擎、私聊回复范围、可信用户和高权限会话。暂停 Agent，在「模型与语音 → 可信私聊的本机 ComfyUI」点「检查生成权限」。选择联系人，填写端口。工作流目录可留空使用内置模板。点「核对工作流」，核对进程、工具来源、参数和指纹，再勾选允许的工作流。每位联系人分别授权。如需在项目内保存 PNG 或 MP4，再安装 `project-development`，为同一私聊授权新建文件。

启动 Agent 后，在该私聊中询问「列出允许的工作流和参数」。提交后按任务编号查询或请求取消。可在「检查生成权限 → 任务记录」核对上次状态。提交结果不明时先查原编号。取消请求需再查结果，撤权不会停止已提交任务，保存成品不会自动发送。更换账号、AI 配置或后端后，请重新核对授权。

独立微信合成语音时，允许工作区写入，暂停 Agent 后在「模型与语音 → 可信私聊的项目文件」选择联系人。将 `project-development` 和 `audio-cpp` 放入 `publictools`。在合成资源栏填写资源目录或 `audio.json` 的路径。需自备 `runtime/engine` 中的 audio.cpp 引擎、`runtime/phonemizer` 中的 eSpeak NG 和 `models` 下的 Kokoro GGUF。路径不同可在配置中设置 `engine`、`phonemizer`、`models` 和 `tts_model`。资源放在项目外。只须允许新建文件，点击「核对本机合成资源」，核对来源和摘要后勾选「合成语音」并确认。试问「把『你好，今天是星期一。』以 1.1 倍语速合成为 问候.wav」。合成只在项目内新建 WAV，不覆盖同名文件或自动发送。长文本可分段另存。 已有项目授权请先撤销再选择。启动后只处理该联系人新发来的私聊。

独立微信转写项目 WAV 时，暂停 Agent，在「模型与语音 → 可信私聊的项目文件」为指定联系人单独授权。将 `project-development` 和 `audio-cpp` 完整解压到 `publictools`。引擎和模型需自备。填写含 `runtime/engine/audiocpp_cli.exe`、配套运行库和 `models` 的本机资源目录，或填写 `audio.json` 的完整路径。只有一个 `sensevoice-*.gguf` 时可自动选择，多个模型请通过 `asr_model` 指定。资源放在项目外，详见 audio-cpp 的 README。允许读取项目文件，点击「核对本机转写资源」，确认引擎、模型和摘要后勾选转写。只需读权限，无需音频工坊。试问「请转写项目中的 录音.wav」。此工具在本机处理 WAV，转写文字会交给当前 AI。普通文件读取仍可能把文件内容交给模型。 启动后仅处理授权后的新私聊，回复可能包含转写文字。已有项目授权请先撤销再选择。

独立微信剪辑音频时，将项目开发和音频工坊完整解压到 `publictools`，先允许工作区文件写入。暂停 Agent，在「模型与语音 → 可信私聊的项目文件」选联系人和项目目录，勾选读取和新建。核对音频工坊版本、路径及两份清单摘要，允许剪辑并确认授权。已有授权须先撤销再选择。启动后，可信联系人可在新私聊中请求「裁剪项目内的 录音.wav，保留前 3 秒，另存 片头.wav」。仅支持整数 PCM WAV，输入和输出各限 512 MiB。成品只保存到本机新文件，剪辑不会自动发送文件。

## 保持程序在原位置

原位登记适合将另一个目录中的工作台或工具接入当前组合，节省复制空间。登记文件由当前 Windows 用户保护，只在当前组合位置生效，不能作为公开包分享。

| 输入 | 操作 |
| --- | --- |
| 10 | 选择同批程序文件夹和组合根目录。核对程序文件并登记原路径，不复制程序、模型或数据 |
| 11 | 解除登记。即使原目录已移动也能解除，源文件保持原样 |
| 12 | 在当前组合停用。重新发现时不再提供该组件，项目工具仍可按原权限查询和取消已有任务 |
| 13 | 在当前组合启用。原有的执行批准、目录权限和账号检查继续生效 |
| 14 | 整个组合搬家后，填搬迁前和搬迁后的两个组合根目录，恢复原位登记和停用记录 |

更改后请重新扫描。登记不会启动程序或授予权限，停用不会退出已运行的应用，也不影响直接双击独立程序或其他组合。独立工作台直接运行时仍按自己的工具位置发现，可在命令行用 `--tool-root` 指定已登记的 `publictools` 目录。工作站的受管服务与独立程序分开管理。

移动外部程序前先解除旧登记，移动完成后重新登记。整个组合搬家时请先退出相关程序，记下原组合的完整路径，保留程序目录内的隐藏登记文件。使用原 Windows 账号，在搬迁后选择 14。原目录可以已不存在。
随组合搬走的外部目录按原相对位置核对，其他外部程序仍按原路径核对。未通过同批文件检查或与本地同名的登记会停用，用 3 核对后再处理。此操作不恢复登录、AI 凭据或执行授权。
可用命令 `安装组件.exe --action rebind --from "D:\\原组合" --to "E:\\新组合"`。若中途退出，使用相同路径重试。切勿用其他来源的同名程序覆盖已登记的版本。

## 更新、回退和移除

先选 **15 检查任务**，输入一个工作台或工具的编号，再选包含 `applications` 或 `publictools` 的组合根目录。更新、回退和移出也会自动检查。请在原应用核对外部服务和平台队列，处理完作业后退出这个目录里的相关程序。

- 默认检查本机组合内的任务记录、项目任务和所选 B 站或抖音工作台的默认发布记录。使用独立项目工具时请拖入原来的 `--state` 目录。本机语音和 RVC 请拖入配置文件旁的 `.jobs` 目录。检查到 0 个记录时仍要核对自定义位置和外部服务。
- 有未结束任务时，在原程序等待或取消后选 `R` 复查，选 `W` 等待 30 秒，或回车稍后再做。只有列出的本机语音和 RVC 任务支持用 `C` 输入完整编号并确认取消。收到最终回执前不能切换。
- 如果工作站把数据放在其他目录，检查任务、更新、回退或移出时可追加 `--data-root "D:\\我的工作站数据"`。多个目录可重复指定。请选择包含 publictools、project-tools 或项目授权数据的目录。无法核对账本时会停止切换。外部服务仍需从原服务核对。
- 外部工具、ComfyUI 和 YuE 提交后台任务后，请在原授权下查询到结束，再更新、回退或移除。停用后仍可核对和取消已有任务。旧版任务请先打开原任务列表。若回执无法恢复，请先到原服务核实任务已结束，再在安装助手任务检查中按 V，输入完整记录编号并确认。归档只解除该条切换限制，不会取消任务或修改回执。
- 命令行示例为 `.\\安装组件.exe --action tasks --pick project-development --to "D:\\我的工作站" --task-root "D:\\项目工具数据" --wait 30s`。使用默认目录时去掉 `--task-root` 和其后的路径。
- 缺少必需依赖时，按提示一起选装或先补装对应版本。若已有程序需要当前版本，先处理依赖再切换。可选能力缺失不影响其他功能。恢复时若同一组件已有外部登记，先确认要保留的版本，选 11 解除登记后才能恢复原程序。手动停用的组件仍需选 13 启用。

| 输入 | 操作 | 保留内容 |
| --- | --- | --- |
| 5 | 从本批 ZIP 更新 | 先校验再切换，原程序保存在根目录的 `.component-history` |
| 6 | 回退到上个版本 | 核对备份后恢复原程序，保留新的消息、配置和回执 |
| 7 | 恢复中断 | 若切换时意外退出，恢复切换前的程序。不要自行覆盖备份 |
| 8 | 移出组件 | 从工作台或工具目录移走程序，保留备份和独立数据。有必需依赖时停止 |
| 9 | 恢复移出的程序 | 核对备份后放回原位，不覆盖同名目录 |
| 16 | 离线自检 | 按本批清单核对已安装文件，用临时副本检查程序能否运行 |
| 17 | 更新并自检 | 先按选项 5 切换，离线自检通过后确认新版本。自检失败时自动恢复切换前的程序 |

想先试用自检，可选 **16**，输入编号，选组合根目录并确认。无需保留 ZIP。要带自检更新，需准备本批 ZIP，选择 **17**。手动停用的组件不会被启动，仍可选 5 只更新文件。若自动恢复提示未完成，请保留现场，关掉相关程序后选 7。

- 两个选项仅运行与本批清单摘要一致的临时副本，自检需要额外的临时磁盘空间。工作台列出空目录中的工具，不打开桌面或登录。项目工具计算样例摘要，音频和文档工坊处理样例文件，语音和 RVC 读取样例回执。其他组件核对随包资源、目录或命令入口。检索、分享读取和媒体理解仅验证随包 Python 与命令加载。通过不代表账号、授权、模型或在线服务已经可用。
- 命令行使用 `.\\安装组件.exe --action health --pick project-development --to "D:\\我的工作站"`。更新并自检时把 `--action health` 换成 `--action update --verify-start`。

只支持按标准位置安装、文件完整的独立预览组件。目录中另有私人文件时请先备份并另选新目录。除选项 16 和 17 外，助手不启动组件。不重写用户数据，也不自动迁移外部服务或账号。恢复后请检查当前配置和任务。基础工作站请在新文件夹单独更新。

## 安装前核对，升级时保留数据

在解压前用 PowerShell 运行 `Get-FileHash -Algorithm SHA256 "文件名.zip"`，与 `SHA256SUMS.txt` 中同名文件的值核对。`组件兼容性.json` 记录本批版本、接口、依赖与大小。工作站按源码版本识别，API 版本单列。未声明的兼容范围不代表任意版本均可混用。

升级前先结束活动任务、关闭相关程序，备份原目录和独立数据目录。在新目录试用同一批包。不要覆盖 `data` 或搬运正在使用的登录状态。试用失败时关闭新版本，重新打开原目录的程序。若新版本已写入消息、配置或回执，请先核对新增内容，勿直接用旧备份覆盖。

## 当前范围

- 微信包带有核验过的 Windows 运行组件，未带账号。请勿让两个实例同时接管同一账号。
- 音频工坊处理 WAV。{docs}视频号账号读取需要微信工作台。
- 外部工具需自行登记服务。OBS 只读本机预览。不要把个人密钥、登录文件或模型放入共享压缩包。
- 本批通过 GitHub Pre-release 提供，未覆盖全新电脑和所有组件组合。
"""


def build_installer(directory):
    """Bind the helper to this batch without putting any archive inside it."""
    index = directory / "组件兼容性.json"
    target = directory / "安装组件.exe"
    if target.exists():
        raise FileExistsError(target)
    subprocess.run(["go", "build", "-trimpath", "-buildvcs=true",
                    "-ldflags=-s -w -X main.indexSHA256=" + digest(index),
                    "-o", str(target), "./cmd/component-installer"], cwd=SOURCE, check=True,
                   env=dict(os.environ, GOOS="windows", GOARCH="amd64"))


def assemble(output, runtime, document_runtime=None, document_ocr=False):
    if document_ocr and document_runtime is None:
        raise ValueError("--document-ocr requires --document-runtime")
    revision, modified = source_state()
    if os.name != "nt" or modified:
        raise ValueError("Use clean Windows sources")
    output = Path(os.path.abspath(output))
    if output.exists() or any(is_link(p) for p in (output, *output.parents)):
        raise ValueError("Select a new non-linked output folder")
    output.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(prefix=".windows-preview-", dir=output.parent) as temp:
        work = Path(temp)
        candidate = work / "packages"
        candidate.mkdir()
        rows = [build_base(work, candidate, revision)]
        for kind, components in (("application", APPS), ("tool", TOOLS)):
            for key, label in components.items():
                print("Building", key, flush=True)
                rows.append(build_one(work, candidate, revision, kind, key, label, runtime, document_runtime, document_ocr))
        write_json(candidate / "组件兼容性.json", dict(source_revision=revision, platform="windows-amd64",
                                                  channel="development-preview", release_version=RELEASE_VERSION,
                                                  components=rows,
                                                  legacy_tools=migration_index(rows)))
        (candidate / "安装说明.md").write_text(guide(rows, revision), encoding="utf-8-sig")
        verify_installation(candidate)
        build_installer(candidate)
        checks = "".join(f"{digest(path)}  {path.name}\n" for path in sorted(candidate.iterdir()))
        (candidate / "SHA256SUMS.txt").write_text(checks, encoding="utf8")
        if source_state() != (revision, False):
            raise ValueError("Source changed during build")
        candidate.rename(output)
    print(output)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description="构建本地 Windows 独立预览包及安装说明")
    parser.add_argument("--output", type=Path, required=True)
    parser.add_argument("--wechat-runtime", type=Path, required=True)
    parser.add_argument("--document-runtime", type=Path)
    parser.add_argument("--document-ocr", action="store_true")
    options = parser.parse_args()
    assemble(options.output, options.wechat_runtime, options.document_runtime, options.document_ocr)
