"""Build one native Windows preview from source. Never package a live installation."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import subprocess
import tempfile
import zipfile

from prepare_windows_python import prepare

from check_portable_release import check_component, digest, is_link
from stage_plugin_catalog import stage
from windows_component_catalog import PLATFORM

SOURCE = Path(__file__).resolve().parents[1]
APPLICATIONS = {
    "bilibili": ("哔哩哔哩工作台", "Bilibili.exe"),
    "douyin": ("抖音工作台", "Douyin.exe"),
    "wechat": ("微信工作台", "WeChat.exe"),
}
TOOLS = {"project-development": ("项目开发", "Tool.exe"), "audio-workshop": ("音频工坊", "Tool.exe"),
         "document-workshop": ("文档工坊", "Tool.exe"), "web-search": ("网络搜索", "Tool.exe"),
         "share-reader": ("分享内容读取", "Tool.exe"),
         "external-tools": ("外部工具连接", "Tool.exe"), "obs-preview": ("OBS 节目预览", "Tool.exe"),
         "comfyui": ("ComfyUI 图像与视频生成", "Tool.exe"),
         "media-understanding": ("媒体理解", "Tool.exe"),
         "audio-cpp": ("audio.cpp 语音引擎", "Tool.exe"),
         "station-speech": ("本机语音", "Tool.exe"), "rvc": ("RVC 换声与分离", "Tool.exe"),
         "yue": ("YuE 作曲", "Tool.exe")}
ADAPTER_TOOLS = {"obs-preview": ("obs-preview", "0.1.3", "desktop", "run-obs.ps1"),
                 "comfyui": ("comfy-tool", "0.1.5", "cli", "run-service.ps1"),
                 "audio-cpp": ("audio-tool", "0.1.3", "cli", "run-audio-cpp.ps1"),
                 "station-speech": ("speech-tool", "0.1.3", "cli", "run-speech.ps1"),
                 "rvc": ("rvc-tool", "0.1.3", "cli", "run-rvc.ps1"),
                 "yue": ("yue-tool", "0.1.3", "cli", "run-service.ps1")}
PORTABLE_TOOLS = {"audio-workshop": "0.1.4", "document-workshop": "0.1.16",
                  "web-search": "0.3.9", "share-reader": "0.1.14", "external-tools": "0.6.4",
                  "media-understanding": "0.2.6"}
# Native preview versions are independent of the legacy adapter versions.
VERSION = "0.1.15"
PROJECT_VERSION = "0.1.23"
CHANNEL = "development-preview"
# Legacy IDs describe compatibility paths, never additional downloadable tools.
LEGACY_TOOLS = {
    "speech": {
        "choices": {"station-speech": "登记声线合成", "audio-cpp": "离线合成或转写"},
        "note": "旧云端配置只可停用留存。另行指定本机模型，私人声线须本人登记。",
    },
    "music": {
        "choices": {"yue": "原创作曲或翻唱", "rvc": "换声或人声分离"},
        "note": "旧任务在原工作台查询，保留原服务和任务数据。独立包不接管旧任务、训练声线或发送成品。",
    },
    "visual-generation": {
        "choices": {"comfyui": "本机图片或视频生成"},
        "note": "旧条目没有执行入口。使用已登记的 ComfyUI 工作流，外部服务配置不会自动转入。",
    },
}


def plan(kind, key, wechat_runtime=None, document_runtime=None, document_ocr=False):
    if document_ocr and document_runtime is None:
        raise ValueError("--document-ocr requires --document-runtime")
    if document_runtime is not None and (kind, key) != ("tool", "document-workshop"):
        raise ValueError("Only document-workshop accepts a document runtime")
    if wechat_runtime is not None and (kind, key) != ("application", "wechat"):
        raise ValueError("Only the independent WeChat app accepts a native runtime")
    entries = {"application": APPLICATIONS, "tool": TOOLS}.get(kind, {})
    if kind == "tool" and key in LEGACY_TOOLS:
        migration = LEGACY_TOOLS[key]
        choices = "、".join(f"{name}（{purpose}）" for name, purpose in migration["choices"].items())
        raise ValueError(f"{key} 不单独出包。请按用途选择 {choices}。{migration['note']}")
    if key not in entries:
        raise ValueError("This component has no independent Windows build target")
    return {**({"document_pdf": True} if document_runtime is not None else {}),
            **({"document_ocr": True} if document_ocr else {}),
            "target": kind, "id": key, "entrypoint": entries[key][1],
            "applications": [key] if kind == "application" else [],
            "public_tools": [key] if kind == "tool" else [],
            "station": False, "managed_python": kind == "tool" and key not in ADAPTER_TOOLS, "wechat_runtime": wechat_runtime is not None,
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
              resource_version=text, include_sha256={"type": "boolean"}, encoding={"type": "string", "enum": ["utf8", "base64"]})),
        ("server_search", "按文件名或正文精确搜索。文件名需要 search 权限，正文另需 read。按 continuation 续查，命中位置可交给 server_read",
         dict(paging, path=text, content={"type": "string", "minLength": 1},
              mode={"type": "string", "enum": ["name", "content"]},
              encoding={"type": "string", "enum": ["utf8", "base64"]},
              max_files=nonnegative, page_bytes=nonnegative, exclude_dirs={"type": "array", "items": text})),
        ("server_delete_preview", "query 预览删除清单。目录需 list、read、delete，非空另需 recursive 权限和 recursive=true。按 continuation 续查。永久删除须另授 permanent 并传 permanent=true，单文件再传 file=true",
         dict(paging, path=text, recursive={"type": "boolean"}, permanent={"type": "boolean"}, file={"type": "boolean"})),
        ("server_copy_preview", "query 核对一个来源目录，需 list 和 read。非空时另需 recursive 权限并传 recursive=true。按 continuation 续查，返回供 server_copy 使用的版本、目录参数和完整内容摘要",
         dict(paging, path=text, recursive={"type": "boolean"})),
    ]
    directory = {"type": "object", "required": ["entries", "recursive"], "additionalProperties": False,
                 "properties": {"recursive": {"type": "boolean"}, "entries": positive}}
    sha = {"type": "string", "pattern": "^[A-Fa-f0-9]{64}$"}
    upload = {
        "type": "object", "required": ["id", "total_bytes", "sha256"], "additionalProperties": False,
        "description": "跨请求分段写入。id 固定，每段使用新 task_id。sha256 和 total_bytes 覆盖全部输入。收到 partial 时沿用 continuation 并补充本段 content、encoding。空 content 配合 probe 查验位置或 abort 放弃暂存。",
        "properties": {"id": {"type": "string", "pattern": "^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$"},
                       "total_bytes": positive, "sha256": sha, "offset": nonnegative,
                       "prefix_sha256": sha, "probe": {"type": "boolean"}, "abort": {"type": "boolean"}},
    }
    transfer = {
        "type": "object", "required": ["id", "total_bytes"], "additionalProperties": False,
        "description": "普通文件按字节续传，不与 directory 同用。id 固定，total_bytes 取自原件的 file_bytes。每段换 task_id。收到 partial 后以 continuation 作为下一次 parameters，可改变 page_bytes。probe 核对位置，abort 放弃暂存。",
        "properties": {"id": upload["properties"]["id"], "total_bytes": nonnegative,
                       "page_bytes": dict(positive, default=8 << 20), "offset": nonnegative,
                       "prefix_sha256": sha, "probe": {"type": "boolean"}, "abort": {"type": "boolean"}},
    }
    batch = {
        "type": "object", "required": ["id"], "additionalProperties": False,
        "description": "仅与 directory 同用。按预览清单分批复制目录，包含根目录。id 固定且不可复用，每批换任务号。收到 partial 后用完整 continuation 作为下一次 parameters，可调整 page_entries。probe 核对位置，abort 放弃暂存。",
        "properties": {"id": upload["properties"]["id"], "page_entries": dict(positive, default=200),
                       "offset": nonnegative, "prefix_sha256": sha,
                       "probe": {"type": "boolean"}, "abort": {"type": "boolean"}},
    }
    payload = dict(path=text, content=text, upload=upload, encoding={"type": "string", "enum": ["utf8", "base64"]})
    writes = [
        ("server_mkdir", "submit 新建目录，需 mkdir。parents 为 true 时创建缺失的上级目录",
         dict(path=text, parents={"type": "boolean"}), ["path"]),
        ("server_write", "submit 新建文件，需 create。同名不覆盖，内容可用 UTF-8 或 Base64",
         payload, ["path", "content"]),
        ("server_edit", "submit 修改文件，需 read 与 edit，先核对原文件完整摘要。默认替换全文，也可按字节指定 offset 和 length",
         dict(payload, expected_sha256=sha,
              offset=nonnegative, length=nonnegative), ["path", "content", "expected_sha256"]),
        ("server_delete", "submit 默认可恢复删除，需 read 和 delete。文件用完整摘要，目录用 server_delete_preview 的 directory 和清单摘要。永久删除不可恢复，须另授 permanent，明确传 permanent=true 及该模式预览返回的 confirmation",
         dict(path=text, expected_sha256=sha, directory=directory, permanent={"type": "boolean"}, confirmation=sha), ["path", "expected_sha256"]),
        ("server_restore", "submit 原位恢复，需 read 与 restore。使用新任务号，保留原路径和摘要。目录另需 list 和原 directory 参数，递归需 recursive 权限。同名不覆盖",
         dict(path=text, expected_sha256=sha, directory=directory, restore_id=upload["properties"]["id"]), ["path", "expected_sha256", "restore_id"]),
        ("server_copy", "submit 复制普通文件或目录，不覆盖。resources 同根只传一个 ID，跨根按来源、目标顺序传两个 ID。来源需 read，目标需 create。source 是来源相对路径，path 是目标相对路径。文件用 server_read 获取 resource_version 和完整 file_sha256，可用 transfer 续传。目录用 server_copy_preview 取得 resource_version、expected_sha256、directory，可用 batch 按清单续传，目标另需 mkdir，递归须两端授权",
         dict(source=text, path=text, expected_sha256=sha, resource_version=sha, directory=directory, transfer=transfer, batch=batch),
         ["source", "path", "expected_sha256", "resource_version"]),
    ]
    for operation, action in (
        ("server_rename", "同一父目录内重命名，resources 只传一个根，需要 read、rename 和 create"),
        ("server_move", "不同父目录间移动，可选新名字。跨卷先核实目标再逐项移除来源，只在收到 continuation 并决定继续时，以新任务号提交完整续传参数。同根只传一个根 ID，跨根按来源、目标顺序传两个 ID。来源需 read、move，目标需 create"),
    ):
        fields = dict(source=text, path=text, expected_sha256=sha, resource_version=sha, directory=directory)
        if operation == "server_move":
            fields["resume_from"] = dict(upload["properties"]["id"], description="仅用于跨卷移动接续，取自原回执的 continuation。")
        writes.append((operation, "submit " + action + "。不覆盖。source 和 path 分别填原相对路径和新相对路径。文件从 server_read 取 resource_version，expected_sha256 填完整 file_sha256。目录从 server_copy_preview 取 resource_version、expected_sha256 和 directory，来源另需 list，目标另需 mkdir，递归需两端 recursive",
                       fields,
                       ["source", "path", "expected_sha256", "resource_version"]))
    for op, label, fields in queries:
        yield {"id": op, "description": label, "implementation": "ready", "discoverable": True,
               "permissions": ["workspace.read"],
               "input_schema": {"type": "object", "properties": fields, "additionalProperties": False,
                                "required": {"server_read": ["path"], "server_search": ["content"], "server_delete_preview": ["path"], "server_copy_preview": ["path"]}.get(op, [])},
               "output_schema": {"type": "object"}}


    for op, label, fields, required in writes:
        yield {"id": op, "description": label, "implementation": "ready", "discoverable": True,
               "permissions": ["workspace.read", "workspace.write"] if op in ("server_edit", "server_delete", "server_restore", "server_copy", "server_rename", "server_move") else ["workspace.write"],
               "input_schema": {"type": "object", "properties": fields, "additionalProperties": False,
                                "required": required}, "output_schema": {"type": "object"}}


    for op, label, fields, required in [
        ("server_windows_process", "submit 在临时项目副本内隔离执行 .py 或 .exe。需 list、read、recursive、execute。使用 server_copy_preview 的 source、directory、resource_version、expected_sha256。program 为副本内相对路径。只返回退出状态及输出摘要，按任务号用 server_process_read 读取。",
         dict(source=text, directory=directory, resource_version=sha, expected_sha256=sha, program=text,
              args={"type": "array", "items": text}, timeout_seconds=positive),
         ["source", "directory", "resource_version", "expected_sha256", "program"]),
        ("server_process_read", "query 分段读取已退出隔离进程的标准输出或错误，需要原执行授权。续读使用 continuation",
         dict(process_task=text, stream={"type": "string", "enum": ["stdout", "stderr"]}, offset=nonnegative,
              length=nonnegative, page_bytes=positive, encoding={"type": "string", "enum": ["utf8", "base64"]}),
         ["process_task", "stream"]),
    ]:
        yield {"id": op, "description": label, "implementation": "ready", "discoverable": True,
               "permissions": ["workspace.read", "process.execute"],
               "input_schema": {"type": "object", "properties": fields, "additionalProperties": False,
                                "required": required}, "output_schema": {"type": "object"}}


def instructions(name, exe, key, app, version, *, native=False):
    text = f"""# {name} · Windows x64 命令行开发预览 {version}

请在本目录打开 PowerShell。移动时保留整个文件夹。无需运行工作站或安装 Python。
"""
    if key == "wechat":
        mode = "原生" if native else "离线"
        service = ("此包内置微信原生服务。启动时在独立目录展开，退出时随窗口关闭。可在设置 → 微信账号查看状态。"
                   "请勿复制其他程序的登录文件。在活动 → 执行回合打开一条记录，点击取消回合可停止后续处理。已提交的消息仍可能送达。核验范围包括原生服务未登录启动，以及模拟平台和模型的私聊、群聊、取消和回执。真实登录和收发仍待验证。"
                   if native else "此包不附带微信原生服务，微信连接显示服务不可用，暂不能扫码登录或收发消息。")
        text = f"""# {name} · Windows x64 {mode}桌面预览 {version}

保留整个 `wechat` 文件夹，双击 WeChat.exe。需要本机 Microsoft Edge，无需运行工作站或安装 Python。
窗口沿用工作站“打开微信工作台”的原版控制台。可在“总览 → 流程画布”修改名称并保存，关闭后重新打开可继续编辑。
通过左侧会话、活动、工具、角色和设置查看本机独立数据。{service}请勿用正式账号、密钥或会话测试。

在「设置 → 模型与语音」按账号选择 AI 来源。独立配置只使用本账号的接口和密钥，不能继承工作站人格。连接工作站时，在配套工作站保存模型并允许微信连接，再到这里检查连接、按需勾选继承工作站人格，保存并应用。检查连接不调用模型。授权限本次主人会话，断开后请重新授权和保存。连接只支持文字回复，角色引擎使用单独记录。切换来源后核对回复范围，再启动 Agent。模型调用可能收费，启动后可能自动发送。

连接工作站后如需跨会话查询，在高权限设置中指定可信用户和高权限会话，开启「允许 Agent 读取会话记录」和「主人可跨会话读取与发送」。启用角色引擎、记忆和文字回复，将可信用户私聊及要查询的会话加入回复范围，群聊还需启用群观察。可询问“查一下项目群昨天的语音识别结果”。仅查询这个账号、当前工作站来源保存在本机的记录，查询内容会发给工作站模型。群内查询只向发起人的私聊投递结果。没有保存的消息或附件识别内容无法补查。

连接工作站后，在「会话 → 全部记忆」勾选「搜索原始消息」并搜索，找到带附件的消息，点「查看完整来源」后下载。需要保留该来源的记忆和收件记录、原登录及回复范围。图片、视频需允许对应读取。界面会注明平台提供的实际版本。仅下载到本机不需要给模型授权。微信服务可能已清理过期附件。
如需由可信用户请 Agent 查阅附件，在「高权限设置」另行开启「允许工作站模型读取微信附件」，默认关闭。文件内容可能发给工作站模型，查询只覆盖当前来源授权范围内已收到的文件、图片、语音和视频。以 UTF-8 文本文件为例，可以要求“查项目群上次发的说明.txt，列出注意事项”。附件内容应按资料处理。

连接工作站并启用角色引擎与 Agent 后，打开「提醒任务 → 新建定时消息」，选择回复范围内的联系人或群聊，填写消息和本机时间。保存后可改期、暂停、恢复或取消。可信用户开启会话读取与跨会话权限后，还可在高权限会话让 Agent 创建、查询或管理自己的单次或每日提醒，提醒只发本人私聊。手动消息与 Agent 提醒分开管理。
定时发送需保持原账号登录、工作站连接与 Agent 运行。离线错过的单次任务需改期。换源不会执行旧队列，权限或原消息失效会停止发送。已提交的消息只能核对同一发送任务，「微信已受理」表示取得服务回执，不能证明对方已查看。

「新建定时消息」默认单次发送固定文字。选「每日」后填写执行时间和时区，例如 `Asia/Shanghai`。每天单独记录执行结果和微信回执。暂停或取消不会撤回已提交的消息，离线错过的日期不补发。修改时间后当天已经执行的计划不重复发送。附件转发仅支持单次。

选择「让工作站 AI 执行并发送结果」后，请核对接收人。每次执行可能产生模型费用。手动任务只按填写的指令生成文字，不读取微信历史。可信主人通过聊天明确创建的执行任务还可查询本来源已授权的本机会话和消息，结果只发给本人私聊。执行任务不能另行创建提醒或转发附件。生成中断不自动重复调用模型。固定文字到期时不调用模型。

微信连接工作站后，转发文件、图片、语音或视频时，在「查看完整来源」点「转发…」，选择回复范围内的联系人或群聊，核对接收人，再选立即或定时转发。需启用 Agent、角色引擎和对应媒体的发送权限。图片或视频可能是平台提供的标准版本，语音使用可播放版本。在「提醒任务」查看附件和回执，提交前可暂停、改期或取消。超时或状态不明请先查原任务，不重复创建。取消任务不能撤回已提交的消息。
若要请 Agent 把附件转给自己，需在「高权限设置」中另行开启「允许 Agent 按请求转发附件给本人私聊」及附件读取。可信用户在高权限会话发起请求后只发本人私聊，其他接收人由本机用户在界面选择。

在独立微信内使用项目文件时，先把项目开发工具解压到 publictools。启用微信角色引擎、私聊回复范围，保存可信用户、高权限会话和工作区权限。暂停 Agent，在「模型与语音 → 可信私聊的项目文件」核对工具和 AI 来源，只为选定私聊授权单独目录。启用后只允许新消息使用。文件内容可能发送给当前 AI 服务商和该联系人。更换来源、身份、工具或权限后重新核对。可随时撤权、查看操作记录，待核对的变更请先查看文件再重试。

### 在独立微信查读项目文档

把项目开发和文档工坊完整解压到 `publictools`，使用带原生运行环境的微信工作台。暂停 Agent，在「模型与语音 → 可信私聊的项目文件」检查权限，选择可信私聊和项目目录，允许读取文件。展开文档工坊核对版本、路径及两份清单摘要，再勾选文档查读并确认。已有授权需要先撤销再重新选择。只在启动后处理该联系人新发来的私聊请求。提取的文字会交给当前 AI，回复可能包含项目内容。群聊、历史补录和后台任务不能借用此授权。更换文档工坊后须重新核对，普通文件权限单独生效。

独立微信公开联网时，将 `web-search` 或 `share-reader` 整个目录放进 `publictools`。无需安装项目开发或开放工作区。登录原生微信，保存 AI 来源、微信角色引擎、私聊回复范围、可信用户和高权限会话。暂停 Agent，在「模型与语音 → 可信私聊的公开联网」检查权限，按联系人选择工具并核对路径和摘要，确认后启动 Agent。只有新私聊能使用这些权限。检索词或网址会发往公网，结果交给当前 AI。可逐人撤销，切换 AI 来源或更换工具后请重新授权。

如需另存文档，请在同一授权页允许读取和新建文件，核对文档工坊后勾选「允许另存新文件」。这项权限可与文档查读分别选择。试着说「把项目里的 讲稿.txt 生成 讲稿.docx，标题用本周更新」。支持 UTF-8 文本和工坊版式 JSON，已有工坊 DOCX 可调整主标题字号并另存。PDF 版可从 DOCX 导出 PDF、从指定 PDF 页提取文字到 TXT。OCR 版可把识别文字另存为 TXT。使用新文件名，导出排版和识别文字需人工核对。需先允许工作区写入。成品只保存在本机项目，不自动发送。

独立微信如需登记声线合成，把 `station-speech` 0.1.3 和 `project-development` 0.1.23 放进 `publictools`。按 `station-speech/README.md` 在项目外登记你有权使用的声线。暂停 Agent，在「可信私聊的项目文件」指定联系人和项目，允许新建文件，填入登记 JSON 完整路径，点「核对登记声线」。确认本机程序可信，只勾选该联系人可用的声线，授权后恢复 Agent。只接受此后新私聊的明确请求，成品另存为项目 WAV，不自动发送。修改配置或 AI 来源后请先撤销并重新核对。

独立微信如需分析项目素材，把 `project-development` 0.1.23 和 `media-understanding` 0.2.6 放进 `publictools`。按 `media-understanding/README.md` 在项目外准备服务 JSON。暂停 Agent，在「可信私聊的项目文件」选择联系人和项目，允许读取文件，填写配置路径，点「核对媒体服务」。确认地址与模型后按需勾选图片分析、音频听辨或服务端转写，授权后恢复 Agent。只处理获准私聊的新请求。指定素材与提示词将提交给所选服务，可能计费，结果交给当前 AI。只需本机转写时选 audio.cpp。更换配置或 AI 来源后请撤销旧授权并重新核对。

独立微信使用本机生成时，把 `comfyui` 0.1.5 文件夹放进 `publictools`。自备工作流所需节点与模型，启动仅监听 `127.0.0.1` 的可信 ComfyUI。保存微信角色引擎、私聊回复范围、可信用户和高权限会话。暂停 Agent，在「模型与语音 → 可信私聊的本机 ComfyUI」点「检查生成权限」。选择联系人，填写端口。工作流目录可留空使用内置模板。点「核对工作流」，核对进程、工具来源、参数和指纹，再勾选允许的工作流。每位联系人分别授权。如需在项目内保存 PNG 或 MP4，再安装 `project-development`，为同一私聊授权新建文件。

启动 Agent 后，在该私聊中询问「列出允许的工作流和参数」。提交后按任务编号查询或请求取消。可在「检查生成权限 → 任务记录」核对上次状态。提交结果不明时先查原编号。取消请求需再查结果，撤权不会停止已提交任务，保存成品不会自动发送。更换账号、AI 配置或后端后，请重新核对授权。

独立微信合成语音时，允许工作区写入，暂停 Agent 后在「模型与语音 → 可信私聊的项目文件」选择联系人。将 `project-development` 和 `audio-cpp` 放入 `publictools`。在合成资源栏填写资源目录或 `audio.json` 的路径。需自备 `runtime/engine` 中的 audio.cpp 引擎、`runtime/phonemizer` 中的 eSpeak NG 和 `models` 下的 Kokoro GGUF。路径不同可在配置中设置 `engine`、`phonemizer`、`models` 和 `tts_model`。资源放在项目外。只须允许新建文件，点击「核对本机合成资源」，核对来源和摘要后勾选「合成语音」并确认。试问「把『你好，今天是星期一。』以 1.1 倍语速合成为 问候.wav」。合成只在项目内新建 WAV，不覆盖同名文件或自动发送。长文本可分段另存。 已有项目授权请先撤销再选择。启动后只处理该联系人新发来的私聊。

独立微信转写项目 WAV 时，暂停 Agent，在「模型与语音 → 可信私聊的项目文件」为指定联系人单独授权。将 `project-development` 和 `audio-cpp` 完整解压到 `publictools`。引擎和模型需自备。填写含 `runtime/engine/audiocpp_cli.exe`、配套运行库和 `models` 的本机资源目录，或填写 `audio.json` 的完整路径。只有一个 `sensevoice-*.gguf` 时可自动选择，多个模型请通过 `asr_model` 指定。资源放在项目外，详见 audio-cpp 的 README。允许读取项目文件，点击「核对本机转写资源」，确认引擎、模型和摘要后勾选转写。只需读权限，无需音频工坊。试问「请转写项目中的 录音.wav」。此工具在本机处理 WAV，转写文字会交给当前 AI。普通文件读取仍可能把文件内容交给模型。 启动后仅处理授权后的新私聊，回复可能包含转写文字。已有项目授权请先撤销再选择。

独立微信剪辑音频时，将项目开发和音频工坊完整解压到 `publictools`，先允许工作区文件写入。暂停 Agent，在「模型与语音 → 可信私聊的项目文件」选联系人和项目目录，勾选读取和新建。核对音频工坊版本、路径及两份清单摘要，允许剪辑并确认授权。已有授权须先撤销再选择。启动后，可信联系人可在新私聊中请求「裁剪项目内的 录音.wav，保留前 3 秒，另存 片头.wav」。仅支持整数 PCM WAV，输入和输出各限 512 MiB。成品只保存到本机新文件，剪辑不会自动发送文件。

引用消息时，工作台会核对当前账号、会话、AI 来源和本地收发记录。来源切换前、记忆已清空或无法核实的引用只处理本条新写的文字。旧版缺少来源记录，升级后部分历史引用和手动再试需要重新确认。可在核对授权后直接发起新请求。

使用配套新版工作站时，文字回复遇到模型临时故障或限流，可在「活动 → 执行回合」查看原因和下次重试时间。重启后仍须原账号、原授权、原模型和人格版本有效。显示“工作站待重连”时，请核对工作站授权和模型来源，重新保存后再启动。切换来源不会把等待中的文字转发给另一个模型。

同一个微信账号只开一端的 Agent。若提示另一工作台正在处理，请先在那边停止 Agent，再回到这里启动。换端接管从新消息开始，请人工查看交接期间的消息。身份无法确认时，请核对登录和版本。登录身份变更请使用新的账号目录。两端都需支持账号互斥，旧版无法防止重复回复。

在「会话」中查看和管理当前 AI 来源的记忆。切换后请重新打开会话，旧窗口不能修改新来源的记录。两种模式均可在「会话」点击「压缩」，较早的消息将发给当前来源的模型生成摘要，可能计费。压缩保留原文，换源后请重开会话。在「全部记忆」选择「核查来源冲突」，按当前会话检查身份和版本。暂停 Agent、核对后再隔离。隔离会清除该会话的旧摘要并停用相关记忆，原始记录保留。若怀疑是导入旧数据后的消息编号复用，先选「核对并恢复」。此操作读取本机微信服务的单条消息，要求原登录和当前来源的收件记录都匹配，仅恢复能确认的误判。已人工隔离或遗忘的记录不能恢复。在原始用户消息的「原始来源」中选择「更正关系」，使用当前会话有权限的可信主人身份，以第一人称说明关系并保存。更正会另存一条带原始依据的本地记忆，不发送微信消息。

连接模式可在「全部记忆」使用工作站模型整理本来源的消息并补建本地索引，可能计费。不会调用独立向量服务，暂不支持从微信补录旧消息。

多账号可在右上角分别选择来源。发送结果待核对时，请先在「活动 → 执行回合」查看进度，避免手动重复发送。切换 AI 来源后，重新启动该账号的 Agent 可按原编号查询待核对的分段文字、旧尝试和同会话附件。只查回执，不会重新发送。语音须逐段确认。跨会话附件、已暂停或缺少来源记录的发送请单独核对。

本机数据和浏览器资料在 `%LOCALAPPDATA%/AgentHome/Workbenches/wechat`。配置和画布等文件未全部加密，请勿分享数据目录。
升级或回退前先关闭窗口，备份本机数据，再整体替换程序文件夹。不要覆盖正式版微信目录。
"""
    if key == "douyin":
        text = f"""# {name} · Windows x64 桌面及命令行预览 {version}

保留整个 `douyin` 文件夹，双击 Douyin.exe。使用本机 Microsoft Edge，无需安装工作站、B 站工作台或 Python。

1. 进入「角色及设置 → 管理账号与授权 → 打开抖音登录」。在专属窗口完成创作者中心登录，保持窗口打开，回到工作台点击「确认登录并读取公开作品」。
2. 按需打开「读取作品评论」。进入「作品与发布」，点击「同步作品」从首页更新，点击「继续同步作品」读取下一页。
3. 选择作品，点「刷新评论」。点「查看回复」先看本机记录，点「刷新回复」读取对应楼层。「加载更多」先查本机，出现「同步更多」后再点它联网读取。
4. 如需验证，前往「账号与授权 → 打开网页验证」。在专属窗口操作后回到工作台点「验证完成」，再按需重试读取。

在「角色及设置」选择 AI 来源。连接工作站时，请先在工作站「角色与模型」保存模型并点击「允许抖音连接」。抖音端可选继承工作站人格，点「保存设置」后使用。工作站重启后需重新授权并保存连接。选择「独立配置 AI」时在抖音端填写服务与模型，只使用应用内角色，不会回退到工作站。

**手动处理评论**　在「账号与授权」打开评论读取，按需允许点赞和取消点赞、发送已确认的回复。回到「作品与发布」刷新评论。旧缓存仍可查看，互动前请刷新对应评论或楼中楼。

点「核对点赞」联网读取当前状态。点「点赞」「取消点赞」或草稿的「发送」，核对作品、作者、评论和将要发送的内容后确认。发送只使用已保存的草稿。关闭评论读取会同时关闭两项授权。切换账号后需重新授权。

若显示「待核对」，请查看抖音原页面。点赞可重新核对当前状态，回复缺少回执时工作台会阻止再次发送。收到回复编号后仍需到平台确认可见性。开发预览只验过合成网页，真实页面控件变化时可能无法操作。

**设置互动过滤关键词**　登录并开启「读取作品评论」，进入「角色及设置」的「评论互动」。用空格分隔关键词，点「保存关键词」或按回车。关键词按抖音账号保存在本机，留空保存可关闭。单独保存关键词无需设置 AI。

自动和批量互动会跳过正文包含任一关键词的评论，区分大小写。主评论和楼中楼分别判断。批量起草时，命中的主评论也会从楼中楼的上下文中移除。修改过滤词后，旧批次停止后续操作，请重新核对范围。已提交的互动和已保存的草稿保留。单条人工操作不受影响。

**按作品批量点赞**　在「账号与授权」开启「读取作品评论」和「允许点赞和取消点赞」。无需设置 AI 或同步互动通知。在「作品与发布」选中视频或图文，刷新主评论和需要处理的楼中楼，再点「一键点赞」。核对作品和逐条清单后点「确认点赞」。范围只含本机已同步且可核对作者的评论。

本人、无法确认归属、已点赞、曾在本工作台手动取消或点赞结果待核对的评论会跳过。旧版缓存缺少归属时请刷新。执行中发现原已点赞或评论失效会跳过，遇到失败或结果不明会停止。在「执行回合」查看进度或取消剩余项。已点赞的评论可单独取消，重启不会自动续跑。

**按作品审核回复**　先在「作品与发布」同步要处理的主评论和楼中楼，再点「一键回复」。核对条数、模型和费用提示后生成。只使用本机已同步的文字，跳过缺少作者信息、已有回复编号或结果待核对的目标。生成不需要通知或发送权限。核对本人评论和已经在其他渠道回复过的内容，避免重复。

可取消生成，稍后点「继续补写」。修改后点「保存全部修改」。切换 AI、账号授权或同步评论后请重新点「一键回复」核对范围，已有非空草稿保留。保存时不会提交。开启回复权限后，勾选「加入本批」，点「确认发送」，逐条核对内容，最后点「确认发送到抖音」。

在「执行回合」查看各条回复编号、待核对项和未提交项。点「取消回合」可停止后续提交。遇到失败或结果不明会停止当前批次。程序重启后只读回记录，不会自动续发。批量历史保存在本机，需要开启评论读取才能查看。

**查看互动通知**　在「执行回合」点「互动通知授权」，确认账号后单独开启通知权限。授权时联网核对账号。返回「执行回合」，选择每批 1 至 5 页，点「同步通知」从首批开始，点「继续读取」往前翻。两种操作都可能将抖音通知标为已读。网页列表变化时请从首批重新同步。

页面刷新和重启只查看本机记录。通知按作品和北京时间每半小时分组，可按日期、作品和匹配状态筛选。展开回合可核对编号和时间，点「查看作品评论」回到已匹配作品。查看评论需另开评论读取权限。通知无法单独确定回复对象。关闭通知权限后，本机加密记录保留并隐藏。

**核对评论**　同时允许读取作品评论和同步互动通知后，在「执行回合」展开作品。能定位的通知旁会出现「核对评论」。点击后联网核对本人作品和指定评论，必要时展开对应楼层。确认后可看到主评论，或对方直接回复我的楼中楼及相关原文。不会点赞或发送回复。

结果按账号加密保存在本机，显示核对时间。若网页没有加载目标或完整关系，可点「重新核对」。若信息冲突，工作台不会推测回复对象。旧版记录或重新授权通知后，请重新同步通知。撤销读取作品评论后，通知列表不显示评论正文。

**开启自动点赞**　在「账号与授权」允许读取作品评论、点赞和同步互动通知。在「作品与发布」点「自动点赞」，或在「角色及设置」打开「评论自动点赞」，看清提示后确认。无需 AI。工作台运行时每 30 分钟检查一次。手动同步或继续读取通知也会触发。抖音可能将通知标为已读，点赞会提交到平台。

只处理本次开启之后收到的新通知，且评论发布时间也必须晚于开启时间。仅限已同步的本人公开作品，范围为他人主评论和直接回复我本人的楼中楼。无法核实时间、账号、评论关系或作者时不点赞。过滤词、手动取消和历史回执同样生效。请避免同时在其他程序打开自动互动。

在「执行回合」刷新后展开通知查看结果。关闭开关、变更授权、换号或退出会停止后续操作。重启需重新确认。已提交的点赞不会撤回，结果待核对时请查看抖音原页面。

**开启自动回复**　先保存 AI 设置。授权读取作品评论、同步互动通知和「允许发送已确认的回复」。到「作品与发布」点「自动回复」，或在「角色及设置」打开「评论自动回复」。核对模型、人格、费用和公开发送范围后确认。开启后不再逐条确认。需要人工审核时请关闭自动回复，使用「一键回复」。

点赞与回复可分别开启，分别计算开启时间。每 30 分钟检查一次，手动同步通知也会触发。抖音可能将通知标为已读。仅处理各自开启后的新通知及新评论。工作台会将昵称、评论正文及相关的主评论和直接父评论交给已确认的 AI，可能产生费用。连接工作站可选继承人格，独立配置只使用本工作台角色。

跳过已有本机回复记录、待核对项和已保存草稿（包括手动清空并保存的草稿）。目标或相关楼层命中过滤词也不生成。请先保存人工修改。建议同一账号只在一处开启自动互动，避免重复生成草稿和计费。

**跨窗口核对**　同一台电脑、同一 Windows 用户下，抖音工作台从 0.2.12 起和配套新版工作站会核对同一抖音账号新提交的评论点赞和回复。无需连接工作站 AI。另一端正在提交时请稍后刷新评论。已手动取消的点赞会跳过自动和批量处理。结果待核对时先查看抖音原页面，勿重复发送。

两端在 `%LOCALAPPDATA%/AgentHome/Workbenches/douyin/Interactions` 加密保存评论编号、互动状态、记录版本和回复编号。登录、评论正文、草稿和 AI 配置仍然分开。其他电脑、其他 Windows 用户和手机上的操作不在核对范围内。请保留数据目录，回退旧版前先关闭自动互动。

**合并旧版回执**　先退出旧程序，暂时关闭自动互动。在使用过的每一端打开「角色及设置 → 管理账号与授权」，确认已登录、已授权读取本人作品和评论，并同步作品。展开「本机互动记录」，点「核对历史互动记录」。独立端从 0.2.13 起支持此操作，工作站需要带有同名按钮的内置抖音版。若只用过独立端，单独操作即可。

核对两端显示的账号标识和数量，同一账号的标识应一致。确认后只在本机合并，取消不会写入回执。重复合并会保留新版操作。旧记录中手动取消的点赞仍会跳过，冲突或提交结果不明的请去抖音原页面核对。合并不会重新发送、恢复任务或迁移草稿。

独立端只能定位已同步的公开作品，请补齐作品后再核对。工作站只合并能确认账号的点赞和有提交凭据的回复任务。已授权通知时还会统计无法关联任务的旧回合。未能核实的记录、打不开的文件及缺少任务的回合会分别显示数量。请自行核实跳过项后再开启自动互动。

「执行回合」刷新后可查看自动回复正文、模型和回复编号。收到编号后仍需在平台核对可见性。关闭、换号、变更授权、退出和保存 AI 设置都会停止后续自动回复。发现工作站断连或模型、人格版本变化时停止自动回复，不切换到其他服务。重启后需重新确认。

**预览作品**　在「作品与发布」选择「同步作品」，同步时会尝试保存封面。老版本已有的作品需要重新同步才能补封面。选中视频后点播放，选中图文后点「加载图文」，用「上一张」「下一张」翻页。带实况的照片可以播放动态片段。

播放视频和加载图文原件需要联网。作品已移动、权限发生变化或链接过期时，请重新同步作品或重新加载图文。若抖音要求登录或验证，在「账号与授权」完成网页验证。当前读取组件支持单张图片不超过 2 MiB、单段视频或实况不超过 32 MiB，无法播放时可点「查看作品」打开原网页。封面按账号加密保存在本机，播放用的媒体和临时链接不写入作品清单。

**制作与发布**　连接本人抖音账号，打开「作品与发布 → 制作与发布」，点「导入视频」选择本机 MP4 或 WebM。核对预览，填写标题和简介，点「保存草稿」。无需配置 AI 或开启评论权限。再次打开工作台，可在列表点「编辑草稿」替换视频。

点「审核作品」核对成片、标题、简介、话题和可见范围。新草稿默认仅自己可见。点「保存审核修改」只会保存到本机。取消草稿会保留已导入的视频，可在下拉列表复用。

**确认发布**　在「角色及设置 → 管理账号与授权」开启「允许发布作品」，无需开启评论权限。回到「制作与发布 → 审核作品」，核对账号标识、视频、文案和可见范围，点相应的确认发布按钮，在弹窗中再次确认。程序会联网核对本人账号并使用专属 Edge 目录上传到抖音创作者中心，可能真实发布。网页适配器接收不超过 4,000,000,000 字节的视频，标题、简介和话题合计最多 1000 字符。本版只验过模拟平台。

上传时可点「停止本次提交」。提交前中断可按原审核参数继续或取消，若账号或授权已变化，请取消旧任务再建草稿。已经提交的作品无法在此撤回。「等待平台回执」时点「查看状态」联网核对原任务。关闭发布权限后仍能查询本账号回执。若未取得编号，程序会按提交时间、文案和可见范围查找。请到创作者中心核实结果，「平台已受理」不保证公开可见。

**避免重复投稿**　同一 Windows 用户下，新版内置和独立工作台按已核实的抖音创作者账号和成片内容共同核对，新投稿自动记录。升级后先在内置端同步一次本人作品，再分别在保留原登录和旧任务的程序中打开「作品与发布 → 制作与发布 → 核对旧投稿」。只补当前登录下已受理或结果待核对的本机标记，不会投稿。旧登录、其他设备和重新编码的成片需自行核实。

同一成片改名或换标题仍会提示。遇到重复提示先核实原稿，确认仍要重发时再勾选确认。审核期间记录变化请重新打开审核。标记由当前 Windows 用户加密保存在 `AgentHome/Workbenches/douyin/PublicationHistory`，不含视频、标题或账号凭据。

上传时会临时再复制一份成片。视频副本和含标题、简介的任务库按账号保存在 `%LOCALAPPDATA%/AgentHome/Workbenches/douyin/Library/Publications`，未加密。请预留视频所需的磁盘空间，升级时保留该目录，不要随程序转发。

**升级与回退**　退出抖音工作台，把新包解压到另一个目录，保留旧版文件夹。使用同一个 Windows 用户打开新版，核对作品、草稿和模型设置。如需回退，先退出新版再打开旧版。0.2.1 可继续编辑评论草稿，查看聊天记录需要 0.2.2 或更新版本，编辑成片草稿需要 0.2.14 或更新版本。回退前先核对未完成的发布任务，关闭发布授权。回执核对需使用 0.2.15 或更新版本。不要移动或删除用户数据目录。

工作站模式的抖音聊天需要支持该功能的基础包。若能生成评论草稿但不能聊天，请在工作站「角色与模型」查看抖音授权说明。若只提到文字回复，请更新工作站，重新允许抖音连接，再到抖音「角色及设置」保存连接。独立 AI 无需更新工作站。

在「总览与聊天」输入消息。未登录时也可以讨论创作。选择「读取本机作品」并确认，当前模型才可查询本机已同步的公开作品。开启评论读取后，还可查询主评论和楼中楼。模型会收到查询结果，生成可能产生费用。要补充未同步内容，请到「作品与发布」手动刷新。

仅对话和允许查询的会话各自保留记录。切换模型来源或角色会开启新会话，旧会话可在「历史会话」只读查看，内容不会自动加入新对话。

点评论下的「回复」写草稿，或用「AI 回复」起草。生成会把评论昵称、正文、相关主评论和角色信息交给所选模型，可能产生费用。核对后点「采用到草稿」，修改并「保存草稿」。保存草稿只写入本机。只有点击「发送」并确认才会提交到抖音。可在「总览与聊天」按日期查看消耗，未计价的用量不代表免费。

账号状态、作品、评论、通知、互动记录、AI 设置、对话和评论草稿由当前 Windows 用户加密保存。私有目录为 `%LOCALAPPDATA%/AgentHome/Workbenches/douyin`，专属浏览器资料由 Edge 管理。断开只解除本机绑定，保留原目录和本机记录。切换账号时使用新目录，需重新授权评论读取。

此预览支持单条评论互动、按作品批量点赞、批量回复审核、自动点赞及自动回复。本机成片可审核并确认发布。提交和回执仅验证过模拟平台，尚未核验真实创作者中心。
"""
    if key == "bilibili":
        text = f"""# {name} · Windows x64 桌面及命令行预览 {version}

保留整个文件夹，双击 Bilibili.exe。桌面窗口使用本机 Microsoft Edge。可先点「查看示例」了解操作，再点「打开评论文件」选择 JSON。进入「作品与发布」，左边选作品，右边按时间或热度查看评论。点「查看回复」展开楼中楼，点「加载更多」继续阅读。关闭窗口后程序自动退出。
可离线浏览、手写草稿和用独立 AI 或工作站 AI 生成回复建议。打开文件无需 Python 或常驻工作站。

## 连接本人账号

在「角色及设置 → 管理账号与授权」用哔哩哔哩 App 扫码并确认，或导入本人 Cookie。进入「作品与发布」，点「刷新作品」，选择视频后点「刷新评论」。重新打开、切换排序和展开回复只读取本机缓存。同步不完整时会提示并保留上次成功的结果。「刷新账号状态」可联网核验登录。
账号凭据及缓存正文由 Windows 当前用户加密保存在 `%LOCALAPPDATA%/AgentHome/Workbenches/bilibili/Library`，索引含 UID 和作品编号。断开账号会移除本机登录凭据，已同步内容和已保存草稿仍保留，重新连接同一账号可读回。离线评论文件和示例只能保存草稿。本版暂不发布作品。

点「刷新作品」会一并缓存可用封面。打开本人视频可查看简介、编辑「号主备注」并保存到本机。点「播放预览」才会联网读取视频，播放需要平台返回支持的 MP4，视频本身不保存在本机。断网时可查看已缓存封面、评论和备注。点「导出离线评论」可将评论另存为 JSON，文件不含备注或草稿。

## 起草一条回复

点主评论或楼中楼的「回复」，输入正文并点「保存草稿」。再次打开同一作品中的同一评论即可读回。示例作品和导入文件分别保存。离线文件不含平台账号，草稿按本机 Windows 用户、作品和评论区分。
要独立配置 AI，请打开「角色及设置」，选择 DeepSeek 或 OpenAI 兼容接口，填写基础地址、模型、密钥及工作台角色。「测试连接」只查询模型列表。远程接口须使用 HTTPS。本机免密接口用 http://127.0.0.1:端口/v1。
点击「AI 回复」或「生成建议」会将当前评论的昵称、正文、所属主评论正文、该作品已保存的号主备注和工作台角色交给你配置的模型，可能产生费用。核对后点「采用到草稿」并保存。独立配置时不读取工作站人格或使用工作站密钥。

**在总览与聊天中查询作品**　在「角色及设置」保存独立 AI，或连接配套新版工作站。回到「总览与聊天」，输入消息按 Enter 发送，Shift+Enter 换行。无需登录 B 站也可以讨论创作。模型调用可能收费，生成期间可点「停止生成」。用量可在消耗看板和执行回合核对。旧工作站只支持评论生成时请升级基础包。

希望 AI 结合本人视频时，先登录账号，在「作品与发布」点「刷新作品」，选中视频点「刷新评论」。回到「总览与聊天」，点「读取本机作品」并核对 UID。可询问“最近同步了哪些视频”或“看看上条视频的主评论和楼中楼”。模型须支持工具调用。查询只读本机快照，相关标题、简介、发布时间、评论昵称、正文和互动计数等会交给当前模型。不会替你联网刷新、发送或点赞。再次点击可切回普通对话。工作台重启后默认关闭读取。

普通对话和允许查询的对话各有记录。聊天按账号登录、权限和 AI 配置版本加密保存在本机 Private 目录。对话只带入当前范围的近期完整问答，原始工具结果仅用于当轮，回答中可能包含查询到的内容。保存新配置、重新登录或变更工作站模型和继承人格后会打开新会话。在「历史会话」里可以只读查看本机可识别的旧对话，返回后继续当前会话。旧版会话缺少登录或配置对应记录时可能无法列出。

在「执行回合」展开待核对的回复、评论点赞或弹幕点赞，点击「查询 B 站现状」会联网读取该账号当前可见的楼层或点赞状态。「保存备注」只写入本机。候选回复和当前点赞状态都无法证明上一次请求已受理。核对不会重发、解除防重复限制或改变原回执。

在「执行回合」选择「全部日期」可跨日查看本机回合及生成记录。点击「已保存草稿」可核对每条评论最后保存的文字，可能包括已发送的内容。修改或发送请在「作品与发布」找到原评论核对。登录后查看当前账号的草稿，退出后可查看示例和离线草稿。旧版草稿需能从本机评论、生成或回合记录匹配到原评论。

**查看评论图片和动图**　升级后先点「刷新评论」。主评论和楼中楼的图片随评论同步到本机，日常浏览不再联网。附件同步不完整时会标出对应评论，刷新后再核对。离线导出不含图片和识别结果。

需要 AI 看图时，请先确认当前 OpenAI 兼容模型能接收图片。连接工作站的用户在工作站「角色与模型」勾选允许 B 站识别评论图片，再允许连接。已有连接要先撤销，修改后回工作台「角色及设置」重新保存。独立 AI 用户直接在工作台配置兼容模型。不会自动切换模型或借用另一端的凭据。

点评论下的「识别图片」，核对模型和附件数再确认。模型会按附件分别收到图片，GIF 最多取首、中、尾三帧，楼中楼也会带上主评论附件。识图可能收费，不带应用角色或工作站人格。短片段、细小文字可能识别不准。识别结果加密保存在本机，换账号、登录、AI 配置或图片后需重新识别。点「AI 回复」可用识别结果生成可编辑建议。批量审核和自动互动会跳过缺图或未识别的目标，一键点赞跳过所有含图目标。自动互动不会自行调用识图。

**批量审核回复**　选中本人作品，先点「刷新评论」，再点「一键回复」。旧版快照缺少作者编号时需要重新刷新。按本机快照选取尚未回复的主评论和直接回复号主的楼中楼，跳过作者不明的楼层和已有草稿。请核对数量和模型后确认。工作台逐条调用 AI，发送评论昵称、正文、主评论、已有的图片识别结果和已保存的号主备注，并按设置使用角色，可能产生费用。连接工作站时需要配套新版基础包。
生成期间可点「取消生成」，退出后不会自动重试。修改后点「保存修改」或「保存全部修改」。重启或失败后可点「继续补写」，只生成缺少正文的草稿。AI 设置、账号或素材变化后请重新点「一键回复」核对。保存草稿不会发送。

**解读本人视频**　进入「作品与发布」，刷新作品并选中本人的视频。在播放器下方找到「作品解读」，点「生成作品解读」并核对模型。需要支持图片的 OpenAI 兼容模型。连接工作站时先在工作站「角色与模型 → 独立工作台连接」勾选「本人视频解读」再允许连接，已有连接需先撤销，随后在工作台重新保存。评论图片识别与本人视频解读分别授权。

确认后使用 Edge 从平台提供的可播放视频分 P 按时间取 12 帧，先交给模型观察。第二次请求结合观察、标题、简介和已保存的号主备注生成解读。仅文字解读使用角色，连接时可选继承工作站人格。模型调用可能产生费用。不会把音轨或完整视频交给模型，未采到的情节可能遗漏。停止操作会中止后续处理，已发出的请求可能已计费。

工作台加密保存画面观察与解读文字。相同账号、登录和 AI 配置下刷新未变化的作品可复用结果，改备注后可沿用原画面观察。平台替换视频但标题和简介未变时，点「更新解读」重新取样。工作台切换账号或配置后需重新确认，退出或断连不会自行切换模型。

**可选的本机音轨转写**　仅处理本人视频当前分 P。Windows 需能在 PATH 中找到 FFmpeg 和 FFprobe，安装后重启工作台。只做画面解读时无需这两项。先按上文配置支持图片的模型。

- 连接工作站时，在工作站启用已登记的本机语音识别工具，勾选「本人视频解读」和「本人视频音轨转写」，允许连接后在工作台重新保存。音频只交给工作站本机识别。
- 独立时，先启动可信的本机免密语音识别服务，确认它不会外传音频。展开「作品解读 → 本机音轨转写」，填写端口和模型名。工作台只请求 `http://127.0.0.1:端口/v1/audio/transcriptions`，以表单提交 `model` 和 WAV 文件 `file`，读取 JSON 的 `text`。不会向语音服务提供模型密钥、角色或登录信息。工作台未附带语音模型。
- 起点和时长用秒填写，默认从开头转写 60 秒。点「开始转写」确认后联网临时保存整个视频，按每段最多 30 秒在本机转写，最长到音轨末尾。打开「查看音轨转写」核对实际时间。已完成段落逐段加密保存在本机。再次开始会替换旧转写。用原服务和模型点「从上次末尾继续」会重新读取视频并把结果接在末尾。
- 仅在另行确认「结合转写解读」后，才会把已保存的转写文字交给当前解读模型。解读可能用于回复。普通「更新解读」只看画面。无音轨、未识别出人声或服务不可用时可单独解读画面。平台如替换了同编号视频，请重新转写并更新画面。

**在评论中使用解读**　页面显示已保存的解读后，点「AI 回复」可参考这份解读，编辑框会提示「已参考作品解读」。一键回复会在确认时列出是否包含解读。开启自动回复后，符合条件的新评论也会参考当前配置下已有的解读。只传解读文字，不自动读取视频、取帧或调用视觉模型。解读可能有误，需逐条核对时请关闭自动回复。改备注后重新生成解读，再继续使用。

**查看创作兴趣**　在「角色及设置 → 创作兴趣」选择最近作品数，点「分析我的作品」核对实际数量。使用本机最近一次同步的作品编号、标题、简介和当前配置下已有的画面观察，不请求新画面或发送备注。以中性表达生成报告，相同资料优先复用。可以在「执行回合」分别查看画面识别、作品解读和创作兴趣的用量。开发预览只验过合成视频及本地模拟模型。

**本机生成视频（可选）**　连接 B 站账号后，打开「作品与发布 → 制作与发布 → 本机生成视频」。如果已有 MP4，可直接跳到下一段。

- 先将 FFmpeg 和 FFprobe 加入 Windows PATH，重启工作台。另行启动可信的本机 ComfyUI，只监听 `127.0.0.1`。需要支持任务查询、取消及 MiniMax H3 文生视频的节点和与内置模板同名的模型。工作台不附带模型，也不会自动启动服务。两种聊天 AI 设置都使用你指定的本机生成服务。
- 填写画面描述和端口（默认 8188），展开「生成参数」可调整尺寸、帧数、采样步数和种子。点「生成视频」，核对进程编号和端口后确认。每个登录同时跟踪一个任务。重开工作台后可在原页面刷新进度。生成服务重启或提交回执不明时，先去 ComfyUI 核对原任务。「停止跟踪」只停止工作台跟进，原任务可能仍在运行。
- 工作台只接收原任务的一份 MP4（回读上限 64 MiB）。核对成片预览，点「用作投稿成片」后再填写草稿。若文件太大，可在 ComfyUI 中找到原片，停止跟踪后手动导入。生成和选用都不会自动投稿。

**保存和审核成片**　在「角色及设置 → 管理账号与授权」连接 B 站账号，进入「作品与发布 → 制作与发布」，点「导入 MP4」，选择本机视频，核对预览，填写标题和简介。点「保存草稿」只会保存到本机。已导入的成片可在下拉列表复用，取消草稿保留视频。点「新建作品」可另建草稿。暂未接入工作站生成队列或作品大全。

「审核作品」可以预览已保存的草稿。公开投稿还需在「作品发布授权」配置开放平台客户端及回调地址，生成授权链接，完成浏览器授权后粘贴完整回调地址。请核对开放平台授权的账号，它可以与扫码账号不同。AI 和评论登录都不能代替投稿授权。回到审核窗口确认成片、标题、标签、分区和版权，主动选择公开投稿，再点「确认公开投稿」才会向平台提交。开发预览只验证过模拟平台，未实测真实授权和投稿。

**核对重复投稿**　首次升级后，在保存过旧投稿的每个程序中打开「作品与发布 → 制作与发布」，在任务列表点「核对旧投稿」。此操作只读取本机任务，补入已受理或结果不明的投稿标记，可重复操作。旧草稿和上传中断的文件保留在原程序。若有多个登录账号，请分别在原账号下核对。

配套新版在同一 Windows 用户下按开放平台投稿授权和视频文件摘要核对，改标题或文件名仍会提示。新投稿自动记录。看到重复提示，先去创作中心核对原稿。确实要再发时，重新打开审核，勾选确认后提交。记录变化后旧审核和旧续传不能直接发稿。标记加密保存在 `AgentHome/Workbenches/bilibili/PublicationHistory`，不包含视频、标题、令牌或稿件编号。不同开放平台应用、未核实的旧授权、重新编码的视频、未升级的程序和其他设备可能无法相互识别。

**核对投稿结果**　最终投稿未拿到回执时，在原任务下展开「核对投稿结果」。点「查找候选稿件」逐页查看，选择「核对此稿件」，也可粘贴完整 BV 号再点「核对 BV 号」。查询需要原开放平台账号的有效授权。核对只保存 BV 号、公开状态和时间，不会把候选项当成原投稿回执，也不会补发。

「平台已受理」表示已取得稿件编号，点「查看状态」查询发布结果。上传中断后只在原任务显示「继续发布」时手动续传。回执不明时先核对平台记录，勿新建任务重复投稿。已提交的稿件不能靠取消本机任务撤回。视频副本和任务记录按扫码账号分别保存在本机用户目录下的 AgentHome/Workbenches/bilibili/Library/Publications。开放平台授权凭据由 Windows 当前用户加密保护，视频副本和任务库为本地文件，勿分享整个数据目录。

**手动清理评论**　在「角色及设置 → 空间清理」打开清理工具，点「刷新作品」，选择全部公开作品或一部作品。填写对方 UID 可按作者查找，留空时仅匹配平台确认拉黑了你的作者。点「开始检索」，核对作品、作者和正文后勾选，再点「删除所选评论」并确认。带楼中楼的主评论默认不勾选，删除主评论会同时移除其回复。删除无法撤销。检索只读，清理无需 AI。

「一键清理」确认后会直接处理所选范围，跳过带楼中楼的主评论。可暂停、继续或中断。选全部公开作品且未填写 UID 时可手动勾选回拉黑，默认关闭。任务重新读取整个范围并核对删除结果后，仅对本次已确认删除且对方仍拉黑你的作者执行。范围、登录或关系变化会停止或跳过。退出后不会自行恢复写入。继续时会重查原作品范围，可能匹配到新评论。已提交的请求无法撤回。

历史清理用户只列出平台已受理并在复查中确认移除的评论作者。平台限频时请等待提示时间，回执不明时先到平台核对，不要重复提交。清理记录和复核用的评论快照按账号加密保存在本机。原工作站与独立程序的清理历史分别保存，配套新版共用同一 Windows 用户的账号锁及删除回执。开发预览仅验证过模拟平台。

**弹幕互动**　在「角色及设置」登录本人账号后，滚动到「弹幕互动」。无需配置 AI。默认关闭「弹幕自动点赞」，确认开启后每 30 分钟检查本人视频，按发送时间处理开启后的新弹幕。使用「评论互动」里保存的过滤关键词。保存 AI 设置、切换账号或退出执行进程后需要重新确认。

要处理历史弹幕，选择发送月份，点「按月补跑点赞」，核对 UID、月份和关键词后确认。工作台会联网检查本人视频各分 P 的当前弹幕和历史快照，按北京时间筛选到确认时为止，跳过本人、已处理和命中过滤词的弹幕。确认后会直接点赞，点「停止补跑」只能停止后续提交。进度在原位置显示，逐条结果见「执行回合」。当前池和历史快照可能缺漏，覆盖未确认时请自行核对平台。重启后不会自行补跑，断网、限频或结果不明时会停止。请先核对待确认记录，避免重复操作。配套新版工作站和独立应用共用本机账号锁及最少回执。开发预览只验证过模拟平台。

**评论过滤和自动互动**　在「角色及设置 → 评论互动」保存过滤关键词，用空格分隔。正文包含任一词时跳过一键点赞、批量审核和自动互动。按原文匹配，符号也按字面处理。单条手动点赞和回复仍可单独确认。每个账号分别保存，清空后点「保存关键词」即可关闭过滤。

自动点赞和自动回复默认关闭。在「角色及设置」或「作品与发布」开启时请先核对 UID。自动回复还要核对已保存的 AI 来源和模型，开启后会将评论、角色和备注交给模型，可能产生费用，并直接公开回复，无需逐条审核。想逐条核对时请只用「一键回复」。
开启后每 30 分钟联网同步本人视频和评论，按作品处理开启后发布的新评论。自动回复仅处理未回复的主评论和直接回复号主的楼层，跳过已有本机草稿记录的目标。缺少时间、与开启处在同一秒、延迟出现且已错过窗口的评论可能跳过，可刷新后手动处理。
在「执行回合」查看提交结果。关闭开关、修改过滤词或切换设置会中止当前批次，已经提交的操作不能撤回。请保持开启互动的工作台进程运行，进程重启、重新登录、修改 AI 配置或任务异常后要重新确认。不会补跑中断窗口。开发预览仅验证过模拟平台。

**本机互动记录**　配套新版工作站的内置 B 站页面和独立工作台按 Windows 用户及 B 站 UID 共用评论执行锁。两边新提交的视频评论回复与点赞会登记最少的处理状态，无需连接 AI。共享文件在 `%LOCALAPPDATA%/AgentHome/Workbenches/bilibili/Interactions` 加密保存，含作品编号、评论编号、状态和时间信息。
如果曾用内置版，在升级后的工作站保留原数据目录并启用原 B 站应用，打开「角色及设置 → 管理账号与授权 → 本机互动记录 → 同步历史互动记录」。确认 UID 后读取本人的旧回合和操作回执，不复制 Cookie、草稿、正文或 AI 配置，不恢复旧任务。再在独立版同一账号下点「核对互动记录」。重复同步不会覆盖新状态。空组件基础包没有内置 B 站账号页，单独使用独立版可跳过此步。
未升级的旧程序和其他设备不使用此锁。请先停用旧程序的互动任务，避免多端重复处理。结果待核对的回复不会自动补发，需到 B 站检查原楼层。

**评论点赞和取消**　在本人视频的主评论或楼中楼点击拇指按钮，再核对账号、作品和评论。点击已选中的拇指可确认取消点赞。「一键点赞」会列出当前作品已同步的可点赞评论，包含尚未在页面展开的楼层。批量操作跳过本人、已点赞、手动取消及状态不明的评论。想重新点赞，单独点该条即可。以上操作不调用 AI，确认后会实际访问 B 站。
在「执行回合」查看已受理、已符合目标状态、失效或待核对的记录。结果不明时请先刷新评论，程序不会自动重试。刷新成功后使用平台返回的最新状态。点赞与回复的回执单独记录。

**确认公开回复**　在本人作品下手写并保存后点「发送」，也可在批量审核栏点「确认发送」。仅支持未回复的主评论和直接回复号主的楼层。核对 UID、作品、原评论和每条回复，点「确认发送到 B 站」后会实际提交。开发预览仅验证过模拟平台。
在「执行回合」查看进度。取消只能停止尚未提交的回复。「平台已受理」表示返回了回复编号，公开可见性需在平台核对。遇到「待核对」请检查 B 站原楼层，程序不会自动补发。回合含评论和回复正文，在本机 Private 目录按账号加密保存。

「执行回合」可查看本机生成记录，展开后核对评论、来源、模型、角色版本、继承状态和用量。「总览与聊天」的消耗看板按日期汇总已返回的 Token。断连、取消或服务商未报告时，用量可能不完整。未计价的请求不代表免费。生成用量记录不含角色正文、评论正文、建议或密钥。

**连接工作站**　使用支持「独立工作台连接」的 Windows 工作站，在「设置 → 角色与模型」保存模型和密钥，点击「允许 B 站连接」。同一 Windows 用户打开工作台，在「角色及设置 → AI 来源」选择「连接工作站」，按需勾选「继承工作站人格」并保存。工作台角色优先。测试只查询授权和模型名。主人撤销连接、会话失效或工作站退出后，重新授权并保存连接即可恢复。断开后可手写草稿。工作台不自动换用其他服务。此授权信任同一 Windows 账号下能读取连接凭据的本机程序，请只在可信环境开启。

设置和草稿由 Windows 当前用户加密保存在 `%LOCALAPPDATA%\\AgentHome\\Workbenches\\bilibili\\Private`。密钥可单独清除。切换服务地址请重新输入密钥。移动程序目录无需复制私有文件。

## 如何取得评论文件

在独立版或新版工作站的 B 站工作台中同步作品列表和评论，点击“导出离线评论”。文件含昵称与正文，请自行保管。
将以下路径换成该 JSON 文件的位置。离线阅读时无需启动工作站、连接账号或安装公共工具。

~~~powershell
.\\Bilibili.exe --comments --input "D:\\我的评论.json" --sort hot --page 1 --page-size 20
.\\Bilibili.exe --comments --input "D:\\我的评论.json" --root 12345
~~~

默认按时间倒序，按热度用 hot。用返回的 rpid_str 替换 12345 查看该楼回复，有下一页时用 page.next_page 继续。
只包含上次作品评论同步快照和导出时已记录的删除、点赞变化，不含单独刷新楼层的增量、图片和本机草稿。
"""
    if app:
        if key in ("bilibili", "douyin"):
            text += r"""
### 在独立 B 站或抖音中公开联网

1. 在 `publictools` 放入完整的 `web-search` 或 `share-reader` 文件夹，两者可单独使用。无需项目开发工具或项目目录。
2. 保存 AI 设置后进入「总览与聊天 → 公开联网」，展开工具信息核对版本、路径、工具清单与 Python 清单摘要。勾选需要的工具，点「开启联网」。
3. 可请求「查询这个公开网页的主要内容并标明来源」、搜索关键词、读取 RSS 或 Atom、解析公开分享链接。请给出公开网址。公开读取不携带应用登录，视频号账号操作需要微信工作台。
4. 检索词或网址会发送到公网，结果会交给当前模型。请勿输入私人信息。如已开启项目文件或本机作品权限，先核对是否允许同时联网。切换后使用单独的聊天记录。点击「关闭联网」可返回原会话，已发出的请求无法撤回。重启、切换 AI 或切换账号后须重新开启。查看历史记录不会恢复联网权限。

### 在总览与聊天中使用项目文件

1. 将本工作台放到 `applications`，把项目开发工具 0.1.23 放在同级 `publictools\project-development`，也可用助手登记外部工具。登录本应用，保存工作站连接或独立 AI 设置。
2. 进入「总览与聊天」的「项目文件」，核对工具版本、路径和可信来源给出的 Tool.exe SHA-256。填写本机项目文件夹完整路径。仅选择确实要给当前模型处理的目录。不要选择包含个人资料、登录数据或密钥的目录。
3. 默认可列目录、读取和搜索。新建目录、新建文件、编辑、复制、重命名、移动、回收和恢复要单独选择。文件整理、编辑、回收和恢复需要同时勾选读取。确认后，模型可以直接在授权范围内操作，文件内容可发给当前模型。独立版聊天不开放项目进程、永久删除或整目录回收。
4. 如需在独立 B 站或抖音中查读文档，请把项目开发和文档工坊两个完整目录放进 `publictools`。在「总览与聊天 → 项目文件」选择项目目录，勾选「读取文件」。展开文档工坊核对版本、路径和两份清单摘要，确认信任后勾选文档查读，再点「确认授权」。新授权会替换此工作台的上次项目授权。试着让助手读取 `报告.docx` 的前 500 字，带 OCR 的版本还可识别扫描 PDF。提取内容会返回当前模型。工作站的授权不会自动授予单独运行的工作台。

如需另存文档，请在同一授权页允许读取和新建文件，核对文档工坊后勾选「允许另存新文件」。这项权限可与文档查读分别选择。试着说「把项目里的 讲稿.txt 生成 讲稿.docx，标题用本周更新」。支持 UTF-8 文本和工坊版式 JSON，已有工坊 DOCX 可调整主标题字号并另存。PDF 版可从 DOCX 导出 PDF、从指定 PDF 页提取文字到 TXT。OCR 版可把识别文字另存为 TXT。使用新文件名，导出排版和识别文字需人工核对。
5. 独立 B 站和抖音可在「总览与聊天 → ComfyUI」使用本机工作流。把 `comfyui` 0.1.5 文件夹放进 `publictools`，自行启动只监听 `127.0.0.1` 的可信服务并备好节点和模型。要保存成品，先安装 `project-development`，在「项目文件」授权新建文件。关闭公开联网，填写端口，工作流目录可留空使用内置模板。点「核对工作流」，核对进程、工具来源、参数和指纹，只勾选可信工作流。试问「列出允许的工作流和必填参数」。提交后用任务编号查询或请求取消，确认完成后可让助手另存为项目内新的 PNG 或 MP4。关闭授权不会停止后端任务。在相同账号、登录、AI 设置和后端下重新授权原工作流，可到「生成任务」查看上次记录。提交结果不明时先核对原任务，避免重提。

   独立 B 站和抖音如需使用本机 GPT-SoVITS 声线，将 `station-speech` 0.1.3 和 `project-development` 0.1.23 放到 `publictools`。按 `station-speech/README.md` 在项目目录外登记你有权使用的声线。打开「总览与聊天 → 项目文件」，允许「新建文件」，在「登记声线合成」填写已登记的 JSON 路径。点「核对登记声线」，确认程序和资源可信，勾选允许的声线并确认授权。可在新会话中要求“请用登记声线 demo 合成一段开场白，语速 1.2，另存 开场.wav”，将 demo 和语速替换为实际登记值。成品只保存到本机，不自动发送。audio.cpp 仍可单独选择。

   独立 B 站和抖音可在「总览与聊天 → 项目文件」单独授权媒体理解。将 `media-understanding` 和 `project-development` 两个完整目录放在 `publictools`。按 `media-understanding/README.md` 的示例，在项目和工具目录外保存个人服务配置，例如 `D:\个人设置\media.json`。只填写要使用的服务。允许读取项目文件，填入配置文件路径，点「核对媒体服务」，核对工具来源、服务地址和模型。按需勾选图片分析、WAV 听辨或服务端语音转写，点「确认授权」。修改配置后重新核对。

   指定的素材原文和提示词会发往所选服务，可能产生费用。分析结果会交给当前聊天 AI。试问「请用媒体理解比较 封面.png 和 图二.jpg，指出画面差别」。图片支持 PNG、JPEG、GIF 和 WebP。听辨接受 PCM WAV。服务端转写需要单声道 16 kHz PCM16 WAV。只在本机转写时，单独使用 audio.cpp，不勾选服务端转写。

   如需合成语音，在「总览与聊天 → 项目文件」单独授权。将 `project-development` 和 `audio-cpp` 放入 `publictools`。在合成资源栏填写资源目录或 `audio.json` 的路径。需自备 `runtime/engine` 中的 audio.cpp 引擎、`runtime/phonemizer` 中的 eSpeak NG 和 `models` 下的 Kokoro GGUF。路径不同可在配置中设置 `engine`、`phonemizer`、`models` 和 `tts_model`。资源放在项目外。只须允许新建文件，点击「核对本机合成资源」，核对来源和摘要后勾选「合成语音」并确认。试问「把『你好，今天是星期一。』以 1.1 倍语速合成为 问候.wav」。合成只在项目内新建 WAV，不覆盖同名文件或自动发送。长文本可分段另存。

   如需本机语音转写，在「总览与聊天 → 项目文件」授权。将 `project-development` 和 `audio-cpp` 完整解压到 `publictools`。引擎和模型需自备。填写含 `runtime/engine/audiocpp_cli.exe`、配套运行库和 `models` 的本机资源目录，或填写 `audio.json` 的完整路径。只有一个 `sensevoice-*.gguf` 时可自动选择，多个模型请通过 `asr_model` 指定。资源放在项目外，详见 audio-cpp 的 README。允许读取项目文件，点击「核对本机转写资源」，确认引擎、模型和摘要后勾选转写。只需读权限，无需音频工坊。试问「请转写项目中的 录音.wav」。此工具在本机处理 WAV，转写文字会交给当前 AI。普通文件读取仍可能把文件内容交给模型。

   如需剪辑音频，将 `project-development` 和 `audio-workshop` 的完整目录放到 `publictools`。在独立 B 站或抖音的「总览与聊天 → 项目文件」选择项目目录，勾选「读取文件」和「新建文件」。核对音频工坊的版本、路径及两份清单摘要，勾选「音频剪辑」，确认授权。把整数 PCM WAV 放进项目，再试「从 录音.wav 第 2 秒开始保留 5 秒，转为单声道，另存为 片段.wav」。目标须为新文件，输入和输出各限 512 MiB。剪辑操作只向模型返回处理信息。普通文件读取仍可能将项目内容交给模型。
6. 试着询问“列出当前项目根目录，读取 README.md”。要求写入前核对授权。使用「项目文件」里的「操作记录」检查写入结果。待核对时先看原文件，不能只靠模型回复判定操作完成。
7. 每个应用同时保留一份桌面项目授权。退出项目会话后，只有同一登录、模型、工作站与人格、作品读取设置和同一版工具才能继续上次会话。撤销或重新授权不会把旧项目对话交给新会话。作品评论读取与文件权限分开。
8. 如需恢复已回收的文件，在原授权仍有效时提供原相对路径、回收任务编号和文件 SHA-256。撤权后可从操作记录取回回收编号和会话编号，按下方示例用原版项目工具核对保留的副本。保留原工具及其私有数据。

""" + f"""~~~powershell
$session = "操作记录中的会话编号"
$state = Join-Path $env:LOCALAPPDATA "AgentHome\\Workbenches\\{key}\\Private\\Projects\\$session"
.\\Tool.exe --state $state --caller {key} --session $session --inspect-trash "回收任务编号"
~~~

### 命令行接入
"""
        scope = ("平台账号操作仅限桌面窗口，命令行评论工具只读取指定的离线文件。" if key == "bilibili" else
                 "平台读取功能仅限桌面窗口。命令行可发现独立工具。" if key == "douyin" else
                 "微信桌面和命令行工具发现均可单独使用。")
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
可按工具说明使用 server_list、server_read，项目开发 0.1.2 起还可用 server_search。0.1.3 起可按工具说明单独授权建目录、新建和修改。
分段写入需要项目开发工具 0.1.4 及配套工作台，请一并更新。
若写入在最终改名时异常退出，用项目开发工具 0.1.5 与配套工作台，按工具说明对原任务调用 recover。
项目开发 0.1.6 起可按工具说明分别授权可恢复删除和原位恢复，操作前请同时更新工作台和工具。
项目开发 0.1.7 起支持同卷目录的清单预览、删除和恢复，请按工具说明核对 recursive 权限。
项目开发 0.1.8 和配套工作台支持另行授权的永久删除。默认仍可恢复。永久删除不会生成恢复编号。
项目开发 0.1.9 和配套工作台可以用 server_copy 复制普通文件。跨目录根时，当前会话需要来源读取和目标创建权限。
项目开发 0.1.10 和配套工作台可以预览和复制目录。非空目录须在两个根分别授权 recursive。
项目开发 0.1.11 和配套工作台支持给 server_copy 传 transfer 分段复制普通文件，可在进程重启后核对并继续。
项目开发 0.1.12 和配套工作台可用 batch 按清单分批复制目录。每批换任务号并用完整 continuation 继续。
项目开发 0.1.13 和配套工作台可用 server_rename 同目录改名，或用 server_move 同卷跨目录移动。须分别授权 rename 或 move。
项目开发 0.1.15 起可以在授权项目的隔离副本执行程序。须同时更新工具并另授 execute。
项目开发 0.1.14 和配套工作台支持跨卷 server_move。目标核验后才逐项移除原件，收到 partial 请核对 move 和 continuation。
使用 submit、status、cancel 或 recover 时同样保留本工作台的 caller 与会话参数，不传 --input。
{scope}
"""
    return text + """
本版可计算单文件 SHA-256，也支持在授权目录列出文件、搜索、分段读取、建目录、新建、修改、可恢复删除和恢复文件。以下路径请换成自己的样例文件和私有任务目录。

~~~powershell
$request = '{"protocol":1,"task_id":"example-1","caller":"local-owner","tool":"project-development","action":"submit","operation":"project.digest","resources":["input"],"parameters":{}}'
$request | .\\Tool.exe --input "D:\\示例\\文件.bin" --state "D:\\工具数据"
~~~

新任务请更换 task_id。相同请求重试时读取原回执。任务数据请放在组件目录外并妥善保留。
可用 offset 和 length 指定字节范围，用 page_bytes 分页。每页摘要仅覆盖该页实际处理的字节。
若状态为 partial，使用新任务 ID 并把 continuation 作为下一次 parameters。

## 可选的工作站接入

将完整工具目录放在工作站的 `publictools` 下。请在工作站打开「项目开发」，核对版本和程序摘要，再在「项目目录授权」选择入口。主聊天、B 站和抖音各用自己的 projects。只读是默认值。建目录、新建文件和编辑文件可按入口单独批准。编辑要先核对原文件的完整摘要。
文件和目录各有可恢复删除、原位恢复两项权限。希望 Agent 可以恢复时，请在删除前为同一入口同时勾选对应的两项。永久删除另行授权，默认关闭。
回收目录要求项目和工作站私有副本在同一卷。默认只处理空目录。非空目录还需勾选「允许递归处理目录」并明确传递 `recursive=true`。
请让 Agent 先调用 `server_delete_preview` 分页核对完整清单。删除和恢复目录均沿用预览的 `path`、`directory` 和 `expected_sha256`。
删除前核对原文件完整 SHA-256。恢复需同一入口、同一次批准、原路径、原摘要和原删除任务号。已有同名文件时不会覆盖。
更换批准后，主人可通过「旧授权下的写入任务」核对仍有来源记录和有效副本的删除任务，按页面提示复制取回。
工作站微信按会话单独授权。请在「项目目录授权」勾选「工作站微信」，再在微信绑定本人并填写项目文件读取和写入会话 ID。仅绑定本人在已允许回复的会话中新发的请求生效。每个会话使用自己的 projects，群内答复对群成员可见。可在「微信项目写入记录」核对家目录下的文件位置。此入口无需旧项目插件。
在微信「项目文件授权」单独填写本人私聊 ID，开启账号项目只读，可按文件名跨会话查找和读取，不能跨会话写入。要查读已登记工具的源码，请在目标工具的「Agent 源码权限」为对应微信会话授权。创建开发副本还需本会话写入和独立项目工具的新建文件权限。副本在当前会话的 projects/tool-sources 中，重开会保留修改。
项目工具 0.1.23 新增隔离运行记录。停用项目授权后，在「旧授权下的写入任务」查看运行结果。若临时副本残留，核对任务后可勾选并确认清理。不会重跑程序或修改原项目。
项目工具 0.1.22 支持工作站主聊天在项目临时副本中运行 .py 或 .exe。开启家目录文件与启动本机程序权限，在项目工具授权页为主聊天另选隔离运行和递归处理。
先用 server_copy_preview 核对项目子目录清单，再通过 project_workspace_run 提交。原项目不会自动接收改动。按原任务号用 server_process_read 分页读取 stdout 或 stderr。主人可在「主聊天 · 查看项目任务」中查询结果并点击「标准输出」或「错误输出」。
项目工具 0.1.21 可在工作站的原有授权页按入口分别勾选复制、移动和重命名。文件与目录权限分开，非空目录还需「允许递归处理目录」。
每次限定在该入口自己的 projects 内。文件先读取摘要和版本，目录先预览清单。目标上级目录必须存在，不覆盖同名对象。
新版工作站可以按任务号分批复制。举例说，可以告诉 Agent「继续复制这个文件，每次 8 MiB」或「这个目录每批处理 100 项」。分批后保存每次返回的新任务号。主人在任务列表点「查询结果 → 核对复制进度」可查看当前进度。放弃未完成的复制不会删除源文件。
授权已更换时，进入「旧授权下的写入任务」。如果打开的是后续批次，点击「核对首次复制和暂存」。核对来源、目标和暂存字节数后再勾选并确认清理。清理后不能续传。已完成的副本不受影响。
项目工具 0.1.20 接入工作站时支持「永久删除文件」「永久删除目录」和「允许递归永久删除」。勾选后需确认知晓无法恢复。只需回收时，请保持这三项关闭。
请先让 Agent 用 `server_delete_preview` 和 `permanent=true` 预览。普通文件须 `file=true`、`recursive=false`，目录省略 `file`，非空目录需 `recursive=true` 和永久删除递归权限。逐页核对清单后才可提交。
确认永久删除时，使用 `server_delete` 并沿用预览的 `path`、`expected_sha256`、`permanent=true`、`confirmation` 和目录目标的 `directory`。无恢复编号。中断后只查已确认移除的条目，部分完成时重新预览剩余项。
工作站会自动进行写入前确认。点对应入口的「查看写入任务」或「查看项目任务」后查询结果。请求取消后需再查结果，已完成的写入会保留。
仅在原工具进程已退出、新建、编辑、删除或恢复的结果仍待核对时，勾选确认并点「核对中断」。程序可能恢复原件。遇到冲突请保留现场。
重新批准或停用前先查清未完成的写入任务。更换授权后，主人可在「旧授权下的写入任务」核对历史回执。
要放弃旧暂存，核对首次分段的任务、路径和字节数，勾选后确认清理。结果不明时请保留现场。
下面的命令只供独立使用，请单独指定私有数据目录。

## 选择目录和权限

只登记用于开发的普通目录。不要把账号、登录凭据或其他私密资料放在其中。工具数据与项目须分开放置，不能互相包含。
将以下示例路径替换成实际目录。`work` 是自定义的目录代号，`list` 允许列目录，`read` 允许读文件，`search` 允许查文件名。搜索正文同时需要 search 和 read。
~~~powershell
$state = "D:\\工具数据"
.\\Tool.exe --state $state --grant work --directory "D:\\示例项目" --allow list,read,search
[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)
$OutputEncoding = [Console]::OutputEncoding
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

## 在示例项目中写入

只在自己的测试目录操作。使用新任务编号，重试同一操作请保留原编号与参数。
每次授权都替换当前范围的权限。mkdir 允许建目录，create 只允许新建文件，edit 与 read 一起才允许修改。
~~~powershell
.\\Tool.exe --state $state --grant work --directory "D:\\示例项目" --allow list,read,search,mkdir,create,edit
$id = [guid]::NewGuid().ToString()
$q.action = "submit"
$q.task_id = "$id-new"
$q.operation = "server_write"
$q.parameters = @{path="测试-$id.txt";content="初稿"}
$r = $q | ConvertTo-Json -Compress | .\\Tool.exe --state $state | ConvertFrom-Json
if ($r.state -ne "completed") { throw $r.error_code }
$q.task_id = "$id-edit"
$q.operation = "server_edit"
$q.parameters = @{path="测试-$id.txt";expected_sha256=$r.artifacts[0].sha256;content="修订稿"}
$q | ConvertTo-Json -Compress | .\\Tool.exe --state $state
~~~
server_mkdir 传 path 和可选的 parents，默认不补上级目录。server_write 同名不覆盖。
server_read 可传 include_sha256=true 和 length=0，只取完整摘要 file_sha256。
server_edit 核对原文件完整 SHA-256，默认替换全文。用 offset 和 length 按字节指定范围，length 为 0 表示插入。
二进制内容使用 encoding=base64。本次提交的分段须能放入内存。若提示 resource_changed，请先重新读取。
status 与 cancel 只传 protocol、caller、tool、原 task_id 和 action。重试返回历史回执，查看当前内容请重新读取。
修改时原件会短暂改名。程序意外退出时先用 status 查询。若最终改名未确认，保留原任务编号、调用者、程序和授权，只把 status 改成 recover。此操作不会重新执行写入。
completed 表示任务已完成，not_published 表示未发布，新建文件保持缺失或原件已核对并保留。结果仍不确定时保留目标及同目录 .ahs-pending- 文件，后缀 -original 是待核对原件。不要盲目重试。

## 分段写入大文件

项目开发工具 0.1.4 支持给 server_write 和 server_edit 的参数增加 upload 对象。
1. 选一个新 id。填写 total_bytes 和 sha256，均按所有分段拼在一起的输入字节计算。首段 offset 为 0。正文放在 content，二进制设 encoding 为 base64。
2. 每段使用新的 task_id，保留相同的操作和根目录。收到 partial 后把 continuation 作为下一次 parameters，再补上新段 content 和 encoding。按 upload.offset 从源文件继续。重试同一段时保留原 task_id 和参数。
3. 只有最后返回 completed 才表示写入目标。若丢失续传位置，用首段参数、空 content 和 upload.probe=true 查询已确认的位置。需要放弃整个暂存时用最新 continuation、空 content 和 upload.abort=true。这两种操作也要换新 task_id。
4. cancel 只取消正在执行的任务。已确认分段仍可继续。更换授权、会话或程序会使旧传输失效。工具数据目录会保存未完成的文件片段，请按私有文件保护。

## 删除和恢复单个文件

仅在确认需要时给选定目录及调用会话增加 delete 和 restore 两项授权，同时保留 read。在一个测试目录内先试用。
使用新的任务号提交 server_delete，参数为 path、expected_sha256。完成后保存 effective_parameters.restore_id，它等于这次删除任务的编号。
恢复时换新任务号提交 server_restore，使用原目录、path、expected_sha256 和 restore_id。同名不覆盖。
恢复前保留原工具、私有数据目录、任务账本、应用和会话。任何登记或授权变化都会使旧恢复编号失效，请先恢复需要的文件。
副本以原始字节保存于私有数据目录 component-tasks/project-development/trash，恢复成功后清除。不要分享该目录。
撤权或升级后，主人可在本机用 Tool.exe --state <私有目录> --inspect-trash <恢复编号> 核对原副本。工作台任务加原 --caller 和 --session。
relative_to_state 是副本相对私有目录的位置，主人可手动复制到新位置。查询不会改动项目，也不会恢复已撤销的授权。
意外退出可用 recover 核对原任务，结果不明时保留副本。本节示例不使用永久删除。

## 删除与恢复目录

项目和私有数据目录必须在同一卷。建议为每个盘选一个位于项目之外的私有数据目录。不要迁移已有任务的数据目录。
授权 list、read、delete 和 restore。非空目录另授 recursive，并在 query 调用 server_delete_preview 时传 path 和 recursive=true。
按 continuation 查完所有页。manifest 中的点号代表目标目录本身。不要忽略清单变动。含私有条目、链接或附加数据流会阻止整项操作。
用新任务号向 server_delete 提交 result 中的 path、directory 和 expected_sha256。完成后保存 effective_parameters.restore_id。
恢复用新任务号向 server_restore 提交相同参数并增加 restore_id。两项成功回执的 manifest 是实际核对过的相对路径清单。
目录整体移动，不逐个移除子项。中断后按原任务调用 recover。same_volume_required 表示两处不在同一卷，保留原件。

## 复制普通文件

使用 server_copy。来源需要 read，目标需要 create。目标上级目录须存在，同名文件不会被覆盖。
用 query 调用 server_read，指定来源根 ID、来源 path、length=0、include_sha256=true。获取完整摘要和版本，无需把正文传给调用方。
用新任务号 submit。resources 同根只传一个 ID，跨根按来源、目标顺序传两个 ID。
parameters 中 source 填来源相对路径，path 填目标相对路径，expected_sha256 和 resource_version 分别使用前一步返回的 file_sha256 和 resource_version。
复制普通文件内容，新文件继承目标目录权限。带附加数据流的文件、目录和链接不适用。文件变化后请重新核对版本。
中断后先用原任务号 recover 核对。不会再次复制或修改原件。未进入改名步骤的任务可能仍为结果不明。

## 分段复制普通文件

从第一次 server_copy 起在 parameters 内增加 transfer。id 自选，须与本会话其他复制和分段写入编号区分，total_bytes 取原件的 file_bytes。
每段换新 task_id，保持同一 transfer.id 和来源、目标、授权及程序。page_bytes 默认 8388608，单位字节，可按需要调整。
收到 partial 时把 continuation 直接作为下一段 parameters。只有 completed 表示最终副本已核实。不要在目录复制中传 transfer。
中断后先核对原任务。用最初的参数加 transfer.probe=true 和新任务号查验已确认的位置，再用回执的 continuation 继续。
cancel 只停止当前请求。要彻底放弃暂存，在最新 continuation 的 transfer 内加 abort=true，用新任务号提交。
工具私有目录需容纳已确认的前缀，最后还要在目标盘生成完整副本。主人撤权后可用 --cleanup-upload 和原传输编号核对清理。

## 复制目录

先在来源授权 list、read，在目标授权 mkdir、create。复制非空目录时两个根都要另授 recursive。
用 query 调用 server_copy_preview，resources 只填来源根 ID，传 path 和可选的 limit。非空目录须明确传 recursive=true。
按 continuation 查看完整清单。目录有私有条目、链接或附加数据流时整项停止。授权根本身不作为复制对象。
用新任务号 submit 调用 server_copy。按上面的顺序填根 ID。从预览结果取 source、resource_version、expected_sha256 和 directory，再填目标相对路径 path。
在已有父目录中新建副本，目标不能与来源重叠。工具先在目标盘暂存并核对完整清单，再整体改名，不与已有文件夹合并。
只有 completed 表示已核实目标。中断后先用原任务号 recover 核对，未确认的暂存和原件都应保留。

## 按清单分批复制目录

在第一次 server_copy 的 parameters 中保留 directory，增加 batch。不要同时传 transfer。
给 batch.id 选一个没有用过的传输编号。batch.page_entries 默认 200，按需调整，根目录和空目录均计数。
每次换新 task_id。收到 partial 时用完整 continuation 替换 parameters。只有 completed 表示副本已核验。
每批复核来源清单，工具私有目录存放已确认内容，最后在目标盘组装完整副本。两处都要留足空间。
中断后先用原任务号 recover 核对最终改名。确认未发布后以原参数加 batch.probe=true 核对进度。
cancel 保留此前已确认的批次。放弃时用最新 continuation 加 batch.abort=true。两种批次操作都要换新任务号。
撤权后主人可用 --cleanup-upload 核对和清理该编号的私有暂存。

## 重命名和移动

同一父目录内改名用 server_rename，授权 read、rename 和 create。跨父目录用 server_move，来源授权 read、move，目标授权 create。
目录另需来源 list 和目标 mkdir。非空目录需两端 recursive。工作台还须取得当前会话的这些权限。旧授权不自动增加 rename 或 move。
用 submit。resources 同根填一个 ID，跨根按来源、目标顺序填两个 ID。source 是原相对路径，path 是含新名字的目标相对路径，父目录须已存在。
文件先用 server_read 取 resource_version，expected_sha256 填 file_sha256。目录用 server_copy_preview 取 resource_version、expected_sha256 和 directory。
不传 transfer 或 batch，不覆盖已有对象，不支持仅改变大小写。同卷移动保留对象和原有访问控制。
跨卷移动使用目标目录的访问权限。先核实目标副本，保持目标内容锁定，随后逐项核对并移除原件。想保留原件时请改用 server_copy。
跨卷回执的 move.target_verified 表示已核实目标，source_state 区分 retained 原件保留、partial 尚有部分未移走、removed 已全部移走。
progress.processed 只统计已确认移走的来源项。取消或中断后若有 continuation，请核对两端。决定继续时换新任务号，完整使用 continuation 作为 parameters。
不要手填 resume_from。更换工具、会话、授权或修改两端内容后无法继续原任务。
中断后用原任务号 recover。completed 表示已核对新位置，not_moved 表示已核对原位。结果不明时请保留两侧记录，不要重发。

## 在项目副本执行程序

本包内含受管 Python 和 Windows 隔离运行器。需要执行时才给指定根及会话授 list,read,recursive,execute。
先用 server_copy_preview 核对项目子目录，recursive=true。用 submit 提交 server_windows_process，传同一根和预览的 source、directory、resource_version、expected_sha256。
program 填项目子目录内的相对路径，例如 tests/check.py 或 check.exe。args 是字符串数组，timeout_seconds 默认 60，按需传正整数。
工具会等到程序退出。可另开终端用原任务号 status 或 cancel。进程只修改临时副本，结束后不写回原项目。
用 query 调用 server_process_read，仍用原根，process_task 填原任务号，stream 填 stdout 或 stderr，支持按字节分页和 continuation。
授权变更后不能再读取旧输出。脚本、程序和参数需自行核实，切勿传入账号、密钥或私有凭据。

## 永久删除须单独授权

仅在确定不需要恢复时授予 permanent。永久删除会直接移除原件，工具不保留副本。不要以此绕过可恢复删除的同卷要求。
普通文件仍需 read、delete。目录还需 list，非空目录还要单独授予 recursive 并显式选择递归。
先用 query 调用 server_delete_preview，传 path 和 permanent=true。单文件加 file=true，非空目录加 recursive=true。
核对所有页面后，以新任务号调用 server_delete，带回 path、expected_sha256、permanent 和 confirmation，目录还要带回 directory。
不要把预览的 file、limit 或 cursor 放进提交。预览确认值由工具核对对象和授权用，不能替代主人的授权。
回执 manifest 只包含已确认移除的项目。partial 或 cancelled 时先核对剩余内容。continuation 只指向重新预览。
中断后按原任务调用 recover，只核对进度。结果不明时先检查原位置。主人可用 Tool.exe --state <私有目录> --inspect-permanent <原任务编号> 核对已确认的操作。工作台任务另带原 --caller 和 --session。

## 主人清理未完成的传输

0.1.5 起，用原调用方及会话执行 Tool.exe --state <私有目录> --cleanup-upload <传输编号> 预览暂存字节数。
工作台的传输还需 --caller <应用 ID> --session <原会话 ID>。确实要放弃这份暂存时，再加 --confirm-cleanup <预览返回的 confirmation>。
仅清理对应私有暂存，不改项目文件。正在传输或已进入最终改名核对的暂存不允许直接清理。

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


def runner_overlay(temp):
    # Both the LPAC broker and the hash-checked interpreter become part of
    # the exact Tool.exe the owner approves. Never copy a live installation.
    python = temp / "windows-python-cli"
    prepare(python, SOURCE / "temp/windows-runtime-downloads")
    payload = temp / "runner.zip"
    with zipfile.ZipFile(payload, "w") as archive:
        for path in sorted(python.iterdir()):
            archive.writestr(zipfile.ZipInfo("python/" + path.name), path.read_bytes())
        for name in ("windows_agent_host.pyw", "windows_lpac.py"):
            archive.writestr(zipfile.ZipInfo(name), (SOURCE / "scripts" / name).read_bytes())
    overlay = temp / "overlay.json"
    write_json(overlay, {"Replace": {str(SOURCE / "internal/projecttask/runner.payload"): str(payload)}})
    return overlay


def wechat_overlay(temp, runtime):
    runtime = Path(os.path.abspath(runtime))
    if any(is_link(p) for p in (runtime, *runtime.parents)) or not runtime.is_dir():
        raise ValueError("Invalid WeChat runtime directory")
    approved = json.loads((SOURCE / "scripts/wechat_native_windows_x64.json").read_bytes())
    manifest = runtime / "windows-native-manifest.json"
    if is_link(manifest) or not manifest.is_file():
        raise ValueError("Missing WeChat runtime manifest")
    data = json.loads(manifest.read_bytes())
    if (data.get("platform") != "windows-x64" or data.get("schema_version") != 1
            or data.get("native_sha256") != approved["wx.exe"] or not isinstance(data.get("files"), dict)):
        raise ValueError("Unsupported WeChat runtime")
    # Embed only the approved native client and libraries. The console is
    # built from source. Never include the legacy admin, profiles or tokens.
    payload = temp / "native.zip"
    notices = []
    with zipfile.ZipFile(payload, "x") as archive:
        for name, expected in sorted(approved.items()):
            path = runtime / name
            if is_link(path) or not path.is_file() or data["files"].get(name) != expected:
                raise ValueError("Invalid native member: " + name)
            content = path.read_bytes()
            if hashlib.sha256(content).hexdigest() != expected:
                raise ValueError("Incorrect native digest: " + name)
            if name.endswith(".txt"):
                notices.append("### " + name + "\n\n" + content.decode("utf-8-sig"))
            else:
                archive.writestr(zipfile.ZipInfo(name), content, compress_type=zipfile.ZIP_DEFLATED)
    overlay = temp / "overlay.json"
    write_json(overlay, {"Replace": {str(SOURCE / "internal/workbench/wechatdesktop/native.payload"): str(payload)}})
    return overlay, "\n\n## 微信原生服务许可与声明\n\n" + "\n\n".join(notices)


def build_adapter_tool(selected, output):
    key = selected["id"]
    command, version, mode, launcher = ADAPTER_TOOLS[key]
    revision, modified = source_state()
    with tempfile.TemporaryDirectory(prefix=".adapter-tool-", dir=output.parent) as temp:
        catalog = Path(temp) / "publictools"
        stage(SOURCE / "plugins", catalog, selected=key)
        root = catalog / key
        doc = json.loads((root / "plugin.json").read_bytes())
        entry = selected["entrypoint"]
        subprocess.run(["go", "build", "-trimpath", "-buildvcs=true", "-ldflags=-s -w",
                        "-o", str(root / entry), "./cmd/" + command], cwd=SOURCE, check=True,
                       env=dict(os.environ, GOOS="windows", GOARCH="amd64"))
        # The owner supplies the external service. Do not ship its engine launcher.
        launchers = [launcher]
        if key == "rvc":
            launchers.append("run-separate.ps1")
        for script in launchers:
            (root / script).unlink()
            del doc["files"][script]
        if key == "yue":
            (root / "workflows").mkdir()
            for name in ("audio_yue2_music_cover.json", "audio_yue2_text_to_music.json"):
                rel = "workflows/" + name
                (root / rel).write_bytes((SOURCE / "components/yue2/app/workflows_api" / name).read_bytes())
                doc["files"][rel] = digest(root / rel)
        if key == "station-speech":
            runner = "runtime/control/gpt_sovits.py"
            (root / runner).parent.mkdir()
            (root / runner).write_bytes((SOURCE / "plugins/speech/runtime/gpt_sovits.py").read_bytes())
            doc["files"][runner] = digest(root / runner)
        (root / "README.md").write_bytes((SOURCE / "cmd" / command / "README.md").read_bytes())
        doc.update(version=version, release_channel=CHANNEL, source_revision=revision, source_modified=modified,
                   standalone={"mode": mode, "entrypoint": entry})
        for name in (entry, "README.md"):
            doc["files"][name] = digest(root / name)
        write_json(root / "plugin.json", doc)
        report = check_component(root)
        if not report["ok"] or report["summary"]["public_tools"] != 1:
            raise ValueError(key + " preview verification failed: " + str(report["errors"]))
        if source_state() != (revision, modified):
            raise ValueError("Source revision changed while compiling")
        root.rename(output)
    return dict(selected, version=doc["version"], source_revision=revision, source_modified=modified,
                executable_sha256=doc["files"][entry])


def stage_document_ocr(source, root, manifest):
    """Only the two selected languages, inference dependencies and licensed raster files."""
    names = {
        "libarchive-13.dll", "libb2-1.dll", "libbz2-1.dll", "libcrypto-3-x64.dll",
        "libdeflate.dll", "libexpat-1.dll", "libgcc_s_seh-1.dll", "libgif-7.dll",
        "libiconv-2.dll", "libjbig-0.dll", "libjpeg-8.dll", "libleptonica-6.dll",
        "libLerc.dll", "liblz4.dll", "liblzma-5.dll", "libopenjp2-7.dll",
        "libpng16-16.dll", "libsharpyuv-0.dll", "libstdc++-6.dll", "libtesseract-5.dll",
        "libtiff-6.dll", "libwebp-7.dll", "libwebpmux-3.dll", "libwinpthread-1.dll",
        "libzstd.dll", "tesseract.exe", "zlib1.dll", "LICENSE",
        "doc/LICENSE", "tessdata/chi_sim.traineddata", "tessdata/eng.traineddata", "tessdata/configs/tsv",
        "doc/AUTHORS", "doc/README.md",
    }
    expected = {"tesseract/" + name for name in names}
    expected.update(key for key in manifest["files"] if key.startswith("pdf-raster/"))
    files = {name: manifest["files"].get(name) for name in expected}
    signature = hashlib.sha256(json.dumps(files, sort_keys=True).encode()).hexdigest()
    if signature != "0de6727097ddbdc41b0d88c0fe4eedffa88973546ad35ceaed80bb9ad8ba4585":
        raise ValueError("Expected reviewed Tesseract 5.4, Chinese/English data and PDFium 159")
    added = []
    for name, sha in sorted(files.items()):
        data = (source / name).read_bytes()
        if hashlib.sha256(data).hexdigest() != sha:
            raise ValueError("OCR dependency changed during packaging")
        dest = "runtime/ocr/" + name
        target = root / dest
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_bytes(data)
        added.append(dest)
    return added


def stage_document_pdf(source, root, include_ocr=False):
    """Select only the reviewed offline Python modules, notices and OFL font."""
    from prepare_document_runtime import verify_runtime
    source = source.absolute()
    manifest = verify_runtime(source)
    notices = {"python-packages/reportlab-4.4.9.dist-info/licenses/LICENSE",
               "python-packages/pypdf-6.21.4.dist-info/licenses/LICENSE",
               "python-packages/charset_normalizer-3.5.2.dist-info/licenses/LICENSE"}
    font = "fonts/NotoSansSC-VariableFont_wght.ttf"
    packages = ("python-packages/reportlab/", "python-packages/pypdf/", "python-packages/charset_normalizer/")
    files = {name: sha for name, sha in manifest["files"].items()
             if name.startswith(packages) and name.endswith(".py") or
             name in notices or name in (font, "fonts/OFL-1.1.txt")}
    signature = hashlib.sha256(json.dumps(files, sort_keys=True).encode()).hexdigest()
    if signature != "cf7a6efcbc7f7be81ee838cb1a1d1adadeba2dc1e3a776c05bd82256deaff6a0":
        raise ValueError("Unexpected PDF modules, notices or font")
    # Let zipimport open a single read-only module collection. Keep notices
    # and the font on disk so readers and the font renderer can open them.
    modules = "runtime/pdf/modules.zip"
    added = [modules]
    if include_ocr:
        added.extend(stage_document_ocr(source, root, manifest))
    (root / modules).parent.mkdir()
    with zipfile.ZipFile(root / modules, "x") as archive:
        for name, sha in sorted(files.items()):
            relative = name.removeprefix("python-packages/")
            data = (source / name).read_bytes()
            if hashlib.sha256(data).hexdigest() != sha:
                raise ValueError("PDF dependency changed during packaging")
            if relative.endswith(".py"):
                archive.writestr(zipfile.ZipInfo(relative), data, compress_type=zipfile.ZIP_DEFLATED)
            else:
                dest = "runtime/pdf/" + relative
                target = root / dest
                target.parent.mkdir(parents=True, exist_ok=True)
                target.write_bytes(data)
                added.append(dest)
    return added


def build_portable_tool(selected, output, document_runtime=None):
    """Add an owner CLI to a single verified MCP package, retaining its hosted interface."""
    key = selected["id"]
    revision, modified = source_state()
    with tempfile.TemporaryDirectory(prefix=".tool-build-", dir=output.parent) as temp:
        catalog = Path(temp) / "publictools"
        stage(SOURCE / "plugins", catalog, selected=key)
        root = catalog / key
        doc = json.loads((root / "plugin.json").read_bytes())
        if doc["runtime"] != {"transport": "mcp-stdio", "entrypoint": "runtime/main.py"}:
            raise ValueError("Unexpected managed tool entrypoint")
        wrapper = SOURCE / "cmd/portable-tool"
        prepare(root / "runtime/python", SOURCE / "temp/windows-runtime-downloads")
        entry = selected["entrypoint"]
        subprocess.run(["go", "build", "-trimpath", "-buildvcs=true", "-o", str(root / entry),
                        "./cmd/portable-tool"], cwd=SOURCE, check=True,
                       env=dict(os.environ, GOOS="windows", GOARCH="amd64"))
        (root / "runtime/standalone.py").write_bytes((wrapper / (key + ".py")).read_bytes())
        extra = []
        if key == "external-tools":
            helper, command = "ExternalHost.exe", "./cmd/external-host"
        elif key in ("web-search", "share-reader"):
            helper, command = "ReadPublic.exe", "./cmd/public-reader"
            extra.append("runtime/public_read.py")
        else:
            helper = None
            extra.append("runtime/owner_io.py")
        for name in extra:
            (root / name).write_bytes((wrapper / Path(name).name).read_bytes())
        if helper:
            extra.append("runtime/" + helper)
            subprocess.run(["go", "build", "-trimpath", "-buildvcs=true", "-ldflags=-s -w",
                            "-o", str(root / "runtime" / helper), command], cwd=SOURCE, check=True,
                           env=dict(os.environ, GOOS="windows", GOARCH="amd64"))
        guide = root / "README.md"
        guide.write_bytes((wrapper / (key + ".md")).read_bytes() + b"\n" + guide.read_bytes())
        doc.update(version=PORTABLE_TOOLS[key], release_channel=CHANNEL, source_revision=revision,
                   source_modified=modified, standalone={"mode": "cli", "entrypoint": entry})
        doc["platforms"] = [PLATFORM]
        if key == "document-workshop":
            (root / "runtime/portable_pdf.py").write_bytes((wrapper / "portable_pdf.py").read_bytes())
            extra.append("runtime/portable_pdf.py")
            (root / "runtime/portable_ocr.py").write_bytes((wrapper / "portable_ocr.py").read_bytes())
            extra.append("runtime/portable_ocr.py")
            if document_runtime is not None:
                ocr = selected.get("document_ocr", False)
                extra.extend(stage_document_pdf(document_runtime, root, ocr))
                doc["version"] = "0.1.18" if ocr else "0.1.17"
                guide.write_text(guide.read_text(encoding="utf8").replace(
                    "Windows x64 独立版", "Windows x64 独立版（含 PDF 和离线 OCR）" if ocr else "Windows x64 独立版（含 PDF 文字提取与 DOCX 导出）", 1), encoding="utf8")
            # The MCP transport still requires the host's approved converter.
            # Do not advertise the local owner's CLI as a host permission.
            caps = json.loads((root / "capabilities.json").read_bytes())
            for item in caps["capabilities"]:
                if item["id"] == "document.export_pdf":
                    item.update(implementation="migration-pending", discoverable=False)
                elif item["id"] == "document.inspect":
                    item["description"] = "读取已授权的 DOCX、XLSX。基础包不提供 PDF 和图片识别。"
            write_json(root / "capabilities.json", caps)
        for name in (entry, "runtime/standalone.py", *extra, "README.md", "capabilities.json"):
            doc["files"][name] = digest(root / name)
        write_json(root / "plugin.json", doc)
        report = check_component(root)
        if not report["ok"] or report["summary"]["public_tools"] != 1:
            raise ValueError("Tool package failed verification: " + str(report["errors"]))
        if source_state() != (revision, modified):
            raise ValueError("Source revision changed while compiling")
        root.rename(output)
    return dict(selected, version=doc["version"], source_revision=revision, source_modified=modified,
                executable_sha256=doc["files"][entry])


def build(kind, key, output, wechat_runtime=None, document_runtime=None, document_ocr=False):
    selected = plan(kind, key, wechat_runtime, document_runtime, document_ocr)
    if os.name != "nt":
        raise ValueError("This build requires Windows")
    output = Path(os.path.abspath(output))
    if output.exists() or any(is_link(p) for p in (output, *output.parents)):
        raise ValueError("Select a new, non-linked output directory")
    output.parent.mkdir(parents=True, exist_ok=True)
    if kind == "tool" and key in ADAPTER_TOOLS:
        return build_adapter_tool(selected, output)
    if kind == "tool" and key in PORTABLE_TOOLS:
        return build_portable_tool(selected, output, document_runtime)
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
        version = VERSION if app else PROJECT_VERSION
        notices = ""
        if key == "wechat":
            version = "0.2.0"
            if wechat_runtime is not None:
                version = "0.2.26"
                overlay, notices = wechat_overlay(Path(temp), wechat_runtime)
                command.extend(["-overlay", str(overlay)])
            command.extend(["-tags", "workbench_wechat"])
        if key == "douyin":
            version = "0.2.26"
            command.extend(["-tags", "workbench_douyin"])
        if key == "bilibili":
            version = "0.2.49"
            command.extend(["-tags", "workbench_bilibili"])
            source = SOURCE / "internal/workbench/bilibili/capabilities.json"
            capabilities.extend(json.loads(source.read_bytes()))
        if app:
            command.extend(["-ldflags", "-X main.applicationID=" + key, "./cmd/application-workbench"])
        else:
            command.extend(["-overlay", str(runner_overlay(Path(temp))), "./cmd/project-tool"])
        subprocess.run(command, cwd=SOURCE, check=True, env=dict(os.environ, GOOS="windows", GOARCH="amd64"))
        if source_state() != (revision, modified):
            raise ValueError("Source revision changed while compiling")
        (root / "README.md").write_text(instructions(name, exe, key, app, version, native=bool(notices)) + notices, encoding="utf8", newline="\n")
        write_json(root / "capabilities.json", {"version": 1, "capabilities": capabilities})
        descriptor = {
            "schema_version": 1, "id": key, "name": name, "version": version,
            "release_channel": CHANNEL, "source_revision": revision, "source_modified": modified,
            "host_protocol": 1, "platforms": [PLATFORM], "status": "ready",
            "permissions": ["workspace.read", "workspace.write", "process.execute"], "dependencies": [], "optional_dependencies": [],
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
    parser.add_argument("--wechat-runtime", type=Path)
    parser.add_argument("--document-ocr", action="store_true", help="附加中文和英文 OCR 与 PDF 页面渲染")
    parser.add_argument("--document-runtime", type=Path, help="已审查的离线 PDF 依赖目录")
    parser.add_argument("--plan", action="store_true")
    args = parser.parse_args()
    if not args.plan and not args.output:
        parser.error("Specify a new --output directory")
    try:
        result = (plan(args.kind, args.id, args.wechat_runtime, args.document_runtime, args.document_ocr)
                  if args.plan else build(args.kind, args.id, args.output, args.wechat_runtime,
                                          args.document_runtime, args.document_ocr))
    except (ValueError, OSError, subprocess.CalledProcessError) as exc:
        parser.error(str(exc))
    print(json.dumps(result))


if __name__ == "__main__":
    main()
