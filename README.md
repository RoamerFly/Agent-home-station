# Agent-home-station · 大肥鱼工作站

[项目主页](https://roamerfly.github.io/Agent-home-station/) · [按用途选包](https://roamerfly.github.io/Agent-home-station/#downloads) · [使用手册](https://roamerfly.github.io/Agent-home-station/handbook.html) · [更新与回退](#校验更新与回退)

大肥鱼是一位住在 Windows 桌面上的 AI 伙伴。你可以和她聊天、整理记忆，授权她在项目目录里读写文件，也可以让她在创作者工作台里整理评论、准备回复草稿。

**第一次使用只需下载一个 ZIP。** 基础工作站、3 个应用工作台和 13 个公共工具都能单独启动。只想处理一份文档，可以直接下载文档工坊。想让多个工作台共用模型，再安装基础工作站。

**Windows x64 · 2026-12-16 预览版 · `17012103`**

[打开本次预发布](https://github.com/RoamerFly/Agent-home-station/releases/tag/windows-2026.12.16-preview.1) · [下载安装助手](https://github.com/RoamerFly/Agent-home-station/releases/download/windows-2026.12.16-preview.1/Windows-Setup-17012103.zip) · [文件校验表](https://github.com/RoamerFly/Agent-home-station/releases/download/windows-2026.12.16-preview.1/SHA256SUMS.txt) · [全部版本](https://github.com/RoamerFly/Agent-home-station/releases)

本页对应上方预发布。生成这批程序的源码见[构建提交](https://github.com/RoamerFly/Agent-home-station/tree/170121039fefa8d2a6ae1ed7a8f8dc84412d610b)。下载程序请选择 Assets 中的 ZIP。

## 从这里开始

| 想做什么 | 下载什么 | 第一次怎么做 |
| --- | --- | --- |
| 和大肥鱼聊天、管理记忆和自己的工作目录 | [基础工作站](https://github.com/RoamerFly/Agent-home-station/releases/download/windows-2026.12.16-preview.1/AgentHomeStation-Windows-x64-17012103.zip) | 解压后打开 `AgentHomeStation.exe`，初始化并配置 AI |
| 只用某个平台 | 下表对应的一个工作台 | 解压后打开工作台，登录自己的平台账号，需要 AI 时在应用内配置 |
| 只处理一个文件 | 下表对应的一个公共工具 | 解压后保留整个目录，按随包说明使用 |
| 三个工作台共用一个模型 | 安装助手、基础工作站和所需工作台 | 工作站配置一次 AI，每个工作台分别授权连接 |
| 让 Agent 编辑项目文件 | 再加项目开发工具 | 核对工具身份，选择项目目录，按入口批准读写操作 |

在 GitHub 的 **Assets** 中选择带 `Windows-x64` 的程序包。单独使用时可跳过安装助手。助手 ZIP 只含安装程序、兼容清单和中文安装说明。

## 下载工作台

每个工作台都带自己的平台工具，管理本应用的账号、业务数据和回执。请准备 Microsoft Edge 及相应的平台账号。使用自动互动前先检查授权范围、审核和暂停设置。

| 工作台 | 独立入口 | 用途 |
| --- | --- | --- |
| [哔哩哔哩 0.2.74](https://github.com/RoamerFly/Agent-home-station/releases/download/windows-2026.12.16-preview.1/App-bilibili-0.2.74-Windows-x64-17012103.zip) | `bilibili/Bilibili.exe` | 本人作品、评论与楼中楼、回复草稿、互动审核 |
| [抖音 0.2.43](https://github.com/RoamerFly/Agent-home-station/releases/download/windows-2026.12.16-preview.1/App-douyin-0.2.43-Windows-x64-17012103.zip) | `douyin/Douyin.exe` | 作品、通知、回复和创作者任务 |
| [微信 0.2.44](https://github.com/RoamerFly/Agent-home-station/releases/download/windows-2026.12.16-preview.1/App-wechat-0.2.44-Windows-x64-17012103.zip) | `wechat/WeChat.exe` | 消息、群聊策略、提醒、附件与处理回执 |

同一微信账号只交给一个实例接管。已有组合版仍在运行时，请勿再用独立微信接管同一账号。

## 下载公共工具

工具接收请求并返回结果、输出文件或任务编号。调用方决定是否将结果发送给用户或平台。部分工具依赖本机引擎、模型或外部服务，下载程序不会自动安装这些依赖。

| 工具与下载 | 目录名 | 能做什么、还需要什么 |
| --- | --- | --- |
| [项目开发（命令行） 0.1.23](https://github.com/RoamerFly/Agent-home-station/releases/download/windows-2026.12.16-preview.1/Tool-project-development-0.1.23-Windows-x64-17012103.zip) | `project-development` | 主人指定的工作目录和操作授权 |
| [音频工坊（WAV） 0.1.4](https://github.com/RoamerFly/Agent-home-station/releases/download/windows-2026.12.16-preview.1/Tool-audio-workshop-0.1.4-Windows-x64-17012103.zip) | `audio-workshop` | 随包提供基础环境 |
| [文档工坊（DOCX、XLSX、PDF、OCR） 0.1.18](https://github.com/RoamerFly/Agent-home-station/releases/download/windows-2026.12.16-preview.1/Tool-document-workshop-0.1.18-Windows-x64-17012103.zip) | `document-workshop` | 随包提供基础环境 |
| [网络搜索和网页读取 0.3.9](https://github.com/RoamerFly/Agent-home-station/releases/download/windows-2026.12.16-preview.1/Tool-web-search-0.3.9-Windows-x64-17012103.zip) | `web-search` | 可用的公开网络 |
| [公开分享读取 0.1.14](https://github.com/RoamerFly/Agent-home-station/releases/download/windows-2026.12.16-preview.1/Tool-share-reader-0.1.14-Windows-x64-17012103.zip) | `share-reader` | 可用的公开网络 |
| [外部工具连接 0.6.4](https://github.com/RoamerFly/Agent-home-station/releases/download/windows-2026.12.16-preview.1/Tool-external-tools-0.6.4-Windows-x64-17012103.zip) | `external-tools` | 主人登记的 HTTP 或 HTTP MCP 服务 |
| [OBS 节目预览 0.1.4](https://github.com/RoamerFly/Agent-home-station/releases/download/windows-2026.12.16-preview.1/Tool-obs-preview-0.1.4-Windows-x64-17012103.zip) | `obs-preview` | Microsoft Edge、本机 OBS WebSocket v5 |
| [ComfyUI 图像与视频生成 0.1.5](https://github.com/RoamerFly/Agent-home-station/releases/download/windows-2026.12.16-preview.1/Tool-comfyui-0.1.5-Windows-x64-17012103.zip) | `comfyui` | 本机 ComfyUI 服务、工作流需要的模型和节点 |
| [媒体理解 0.2.6](https://github.com/RoamerFly/Agent-home-station/releases/download/windows-2026.12.16-preview.1/Tool-media-understanding-0.2.6-Windows-x64-17012103.zip) | `media-understanding` | 指定的模型服务或 audio-cpp 离线转写工具 |
| [YuE 原创作曲与翻唱 0.1.4](https://github.com/RoamerFly/Agent-home-station/releases/download/windows-2026.12.16-preview.1/Tool-yue-0.1.4-Windows-x64-17012103.zip) | `yue` | 本机 ComfyUI、YuE2 节点和模型、用于校验成品的 FFmpeg |
| [RVC 换声与人声分离 0.1.3](https://github.com/RoamerFly/Agent-home-station/releases/download/windows-2026.12.16-preview.1/Tool-rvc-0.1.3-Windows-x64-17012103.zip) | `rvc` | 本机 RVC 工程、专用 Python、授权声线或 pymss 分离模型 |
| [audio.cpp 离线合成与转写 0.1.3](https://github.com/RoamerFly/Agent-home-station/releases/download/windows-2026.12.16-preview.1/Tool-audio-cpp-0.1.3-Windows-x64-17012103.zip) | `audio-cpp` | 本机 audio.cpp 引擎及 GGUF 模型，Kokoro 需要 eSpeak NG |
| [本机语音（GPT-SoVITS） 0.1.3](https://github.com/RoamerFly/Agent-home-station/releases/download/windows-2026.12.16-preview.1/Tool-station-speech-0.1.3-Windows-x64-17012103.zip) | `station-speech` | 本机 GPT-SoVITS v2 项目、专用 Python、模型和已获授权的声线 |

## 安装和摆放

### 只用一个包

右键 ZIP，选择“全部解压”。进入解压出的组件文件夹，打开对应的 EXE。公共工具的独立入口是 `Tool.exe`，项目开发工具需要在 PowerShell 中运行。移动时带上整个目录和随附的运行环境。

### 用安装助手组合安装

1. 将 `Windows-Setup-17012103.zip` 解压到新的下载目录。确认看到 `安装组件.exe`、`组件兼容性.json` 和 `安装说明.md`。
2. 把同批次所需的组件 ZIP 放在 `安装组件.exe` 旁边，保持原文件名和压缩状态。
3. 双击安装助手，按回车新装，选择所需编号，指定一个新目录，例如 `D:\我的工作站`。确认父目录已存在。
4. 看清组件入口和依赖，输入 `Y` 确认。安装完成后自行打开需要的程序。已有组合补装时选择 2，每次补装一个。

### 手动组合

解压基础工作站，在 `AgentHomeStation.exe` 旁边放置 `applications` 和 `publictools`。下面只举两个工作台和两个工具的例子。

~~~text
我的工作站/
├── AgentHomeStation.exe
├── applications/
│   ├── bilibili/
│   │   ├── app.json
│   │   └── Bilibili.exe
│   └── wechat/
│       ├── app.json
│       └── WeChat.exe
├── publictools/
│   ├── document-workshop/
│   │   ├── plugin.json
│   │   └── Tool.exe
│   └── project-development/
│       ├── plugin.json
│       └── Tool.exe
├── data/
└── env/
~~~

以直接包含 `app.json` 或 `plugin.json` 的目录为准。若出现 `applications/bilibili/bilibili/app.json`，请将内层文件夹移到正确位置。示意图省略了随包文件，请完整保留。

## 模型与人格

| 每个工作台单独选择 | 在哪里配置模型 | 能否继承工作站人格 |
| --- | --- | --- |
| 连接工作站并继承 | 工作站 | 可以，需授权连接并开启继承 |
| 连接工作站但关闭继承 | 工作站 | 关闭继承，使用本应用设置 |
| 独立 AI | 工作台 | 不可继承，工作站关闭后仍可使用独立配置 |

使用工作站 AI 时请保持工作站在线。断开或撤权后检查任务状态，避免把上一账号或之前配置的任务交给另一身份。真实模型和外部服务可能收费。

## 让 Agent 操作文件

安装项目开发工具后，打开工作站的“项目开发”，核对程序摘要。在“项目目录授权”中选择具体入口和工作目录。先用测试目录授予只读，再按需开放建目录、新建、编辑、回收和恢复。登记工具不会自动开放工具所在磁盘。永久删除需要独立授权，各聊天入口可用操作以实际授权列表为准。

也可以在解压出的 `project-development` 目录打开 PowerShell，计算样例文件的 SHA-256。先把路径改为自己的测试文件和私有任务目录。

~~~powershell
$request = '{"protocol":1,"task_id":"example-1","caller":"local-owner","tool":"project-development","action":"submit","operation":"project.digest","resources":["input"],"parameters":{}}'
$request | .\Tool.exe --input "D:\示例\文件.bin" --state "D:\工具数据"
~~~

新任务使用新的 `task_id`，同一请求重试可读取原回执。任务数据请放在程序目录外。文档、媒体、工作流和声线还要分别批准资源权限。开启 AI 处理前请确认哪些内容会交给模型服务。

## 校验、更新与回退

下载 [SHA256SUMS.txt](https://github.com/RoamerFly/Agent-home-station/releases/download/windows-2026.12.16-preview.1/SHA256SUMS.txt) 到 ZIP 所在目录。以下命令只检查已下载的本批文件，可在解压前执行。

~~~powershell
foreach ($line in Get-Content -LiteralPath .\SHA256SUMS.txt) {
    $hash, $name = $line -split '  ', 2
    if (Test-Path -LiteralPath $name -PathType Leaf) {
        if ((Get-FileHash -LiteralPath $name -Algorithm SHA256).Hash -ne $hash) {
            throw "校验失败，请重新下载 $name"
        }
        Write-Output "通过 $name"
    }
}
~~~

**先备份程序目录和独立数据目录。** 等运行中的任务结束，确认没有待核对的外部投递，再退出相关程序。旧组合版保留原有账号和数据，请勿直接覆盖解压。

| 场景 | 操作 |
| --- | --- |
| 更新基础工作站 | 解压到新目录，先用测试数据验证。切回原版前核对新版写入的消息、配置和回执 |
| 更新标准目录中的工作台或工具 | 用新批次助手选择 15 检查任务，再选 17 更新并自检。失败时助手尝试恢复切换前的程序 |
| 回退或处理中断 | 选 6 回退，选 7 恢复中断。保留根目录下的 `.component-history` |
| 组件未发现 | 选 3 检查目录层级和重复版本，选 16 做离线自检。外部登记和停用状态需另查 |
| 整套搬迁 | 先关闭程序、备份并保留原目录，用选项 14 核对新旧位置，重新检查授权与外部服务 |

离线自检通过只说明对应程序能完成样例检查。平台登录、外部服务、模型质量和消息实际送达需要分别核实。历史回执不明时先查原平台，不要直接重发。

## 仓库导航

| 目录 | 内容 |
| --- | --- |
| [cmd](cmd/) · [internal](internal/) · [desktop](desktop/) | 程序入口、核心服务和 Windows 桌面界面 |
| [connected-apps](connected-apps/) · [plugins](plugins/) | 平台接入和工具源码 |
| [handbook](handbook/) · [docs](docs/) | 使用手册、设计与验收记录 |
| [site](site/) · [网站维护](handbook/PUBLISHING.md) | GitHub Pages 项目主页、下载目录和构建步骤 |
| [scripts](scripts/) | 构建、测试和兼容脚本 |

旧版 WSL 用户如有桌面快捷方式，请将原 `启动大肥鱼.vbs`、`启动大肥鱼.bat` 分别改指 `scripts/Launch-Local.vbs`、`scripts/Launch-Local.bat`。旧 Docker 更新入口已移至 `scripts/Update-Docker.vbs`。Windows 分包用户直接打开解压出的程序。

## 验证范围与开发资料

本批 17 个分包在隔离目录完成安装、离线运行及切换检查。基础工作站使用并排目录验证。五包组合使用本机模拟服务验证重启、授权与模型切换。前一批另在新建 Windows 标准用户下验证过安装与回退。尚未覆盖所有干净电脑、真实断电和全部外部服务。

- [使用手册](handbook/index.md) · [应用接入与项目工具规范](docs/design/应用接入与项目工具规范.md)
- [Windows 改造计划](docs/design/Windows工作站与应用工作台独立运行改造计划.md) · [全面功能检查](docs/design/Windows工作站与独立工作台全面功能检查计划.md)
- [分包构建脚本](scripts/build_windows_preview_set.py) · [独立安装验收脚本](scripts/test_windows_fresh_profile.py)

当前优先支持 Windows x64。仓库沿用部分兼容名称。请勿向仓库或问题报告上传密钥、登录文件、真实对话、浏览器凭据或私人模型。
