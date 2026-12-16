# 公共工具生命周期与本机预览

工作站聊天 Agent 使用 `station_tool_status/start/stop/restart`；这些入口与项目工具页面共享实现。新安装的可执行工具包按目录发现并进入同一控制器。未绑定执行器的迁移模板返回 `not_available`，不能把解释器存在当成业务可用。

项目工具页面从公共工具包目录读取「公共工具」，由工作站自己的目录、配置和生命周期控制器管理。微信宿主的安装记录不再作为公共工具的回退来源。工具已在微信内启用时，其工作站版本仍需独立安装。「应用内工具」按应用列出专属能力，微信的历史媒体、搜索、分享和音乐投递配置在此查看，实际设置仍在微信控制台管理。微信组合音乐包 `music` 留在应用范围，独立的 YuE 和 RVC 属于公共工具。

## 从工具目录接入

将符合工作站协议的工具包解压成 `publictools/工具名称-用途/plugin.json`。打开或刷新“项目工具”，工作站读取配置的工具目录和包清单，识别工具名称、ID、版本与权限。Windows 外部工具包支持宿主协议 1 的 `mcp-stdio` 入口，包内各文件须与清单摘要一致。两个文件夹声明相同新 ID 时不安装其任一版本。内置工具继续使用随程序固定的清单。

1. 启动和扫描时，工作站只自动登记与内置清单摘要相符的兼容宿主工具。外部工具先展示 ID、版本、权限和清单 SHA-256。核对来源后，点击「授权并安装」，完成配置后启用。清单只约束本次安装的内容，不能证明发布者身份。
2. 工具可以启动、停止或重启。目录扫描会保留主人主动停用的工具状态。普通成员要等工具空闲后才能停止或重启。
3. 更新外部工具时，保留旧包备份，将新包放入工具目录并刷新。等待在途任务结束，停用旧版，核对新清单后点击「授权并更新」。清单变化或仍有在途任务时，工作站拒绝切换。更新成功后保留停用状态，按需重新启用。内置工具的发行清单与当前工作站不匹配时继续保留原安装。

目录发现与生命周期已通用化。具体业务能力仍由工具宿主的能力适配提供，第三方程序需要提供符合协议的入口和对应的调用适配。示例 Python 包位于 `templates/plugins/python-stdio`，可独立验证注册与隔离启动。

### 查看目录状态

工作站 `GET /api/local/project-tools` 和 Agent 工具状态中的 `catalog_state` 描述当前目录里的候选版本。`manifest_compatible` 表示声明与当前宿主兼容，安装时还要核验文件。`missing`、`duplicate`、`version_mismatch`、`incompatible`、`unbound` 分别表示未发现、ID 重复、内置版本不匹配、运行协议或平台不兼容、未绑定执行器。独立查看 `installed`、`enabled` 和 `runtime_ready` 判断现有安装，目录出现新版不代表已完成切换。完整列表的 `duplicate_ids` 也包含未登记的重复外部工具。多个副本同时声明同一 ID 时，手动安装和自动扫描均不会任选一份。

应用目录接口 `GET /api/local/apps/catalog` 的 `catalog_state` 区分源码、独立预览、目录重复、发行源缺失与校验失败。安装副本状态见 `install_state`。应用连接和账号授权仍需单独查看。

两种目录中的 `standalone` 表示独立命令行预览，`invalid` 表示检查失败。`native` 只列出已校验预览包自身可发现的命令，委派操作另行核对依赖和批准的程序。三款工作台目前只能直接列出工具，项目开发预览只提供文件摘要。目录扫描不会运行这些程序、授予调用权限或建立平台连接。

工具的 `installed_version` 和 `installed_transport` 属于宿主已安装的副本。`authorized` 反映当前工作空间和工具权限，`dependencies_ready` 反映宿主安装图及配置预检。`business_state` 会区分停用、缺少权限、能力待迁移、依赖或运行环境缺失。`request_check_required` 表示下一步需按实际请求核对调用方、资源范围和后端，业务成功以任务结果为准。`declared_capabilities` 只记录已安装副本声明可发现的能力。

### 本机配置目录

首次启用或启动已安装的外部工具时，工作站在 `data/publictools/<工具ID>/` 创建缺失的 `config.json`。文件由 `config.schema.json` 的非敏感默认值生成。目录或配置已存在时，保留原件，启用、启动与重启时读取并校验。

```json
{
  "values": {"language": "zh"},
  "secrets": {}
}
```

`values` 和 `secrets` 的字段由工具包声明。工具包只提供配置声明，真实凭据在本机配置。初始文件不填入密钥，也不从现有数据库导出密钥。若需要手动填入密钥，`config.json` 会包含敏感信息，打包工具时只从 `publictools/<工具目录>/` 取文件。已有宿主密钥在文件省略时保留。启动校验失败会报告需要检查的配置路径，文件和上一份有效配置保留。配置成功后，宿主仍保存相应版本，供已经登记的任务核对。

迁移到另一台机器时，可先复制工具目录和该工具的数据目录，再安装并启用工具。仅保存在原宿主私有数据库的凭据需要随数据库迁移或重新填写。

### 共用视觉配置与余额

工作站的公共媒体识别首次接续微信旧宿主已经保存的视觉配置。已有工作站配置优先。桌面微信处理图片和视频画面时，在自身检查会话及来源后调用工作站公共视觉宿主，微信工具页面从公共工具栏目进入工作站设置。账号内的视频号登录及投递留在应用内。

公共工具详情可向 DeepSeek 官方查询余额。阿里云视觉详情中的「财务凭据」接受同一计费账号下获准执行 `bssapi:QueryAccountBalance` 的 RAM AccessKey。财务凭据单独保存在 `data/publictools/media-understanding/aliyun-billing.json`，由工作站宿主持有。打开详情、刷新详情或保存财务凭据时自动读取现金余额和可用额度，不调用模型。费用中心链接可直接查看账户财务信息。

## 独立 OBS 本机预览

可在 `data/publictools/registrations/station-obs-preview.json` 登记本机 OBS 程序的绝对路径 `executable` 和小写 SHA-256 `sha256`。该文件只由主人部署流程写入，不接受 Agent 提供启动命令。

OBS 安装目录的 `config` 必须指向本工作站的 `data/publictools/obs-preview/config`（可以用 Windows 目录联接）。仅配置独立的 `StationPreview` 配置/场景；普通 OBS 用户配置保持独立。WebSocket 端口和密码仍通过项目工具的 OBS 配置接口保存。不同 OBS 版本可能分别读取 global.ini 或 plugin_config 的 WebSocket 配置，应以实际连接验证为准。

启动参数固定为便携模式、独立实例、指定配置/场景及内置插件；不带开播、录像、虚拟摄像头或屏幕采集命令。启动后核对实际监听 PID。停止仅结束工作站自身启动的 OBS 实例；外部自行运行的 OBS 不由此杀进程。工作站正常退出会关闭受管预览进程。尚未登记独立 OBS 时，继续支持连接主人已打开的 OBS。

OBS 的 WebSocket 在 IPv4 通配地址监听，但工作站客户端使用 127.0.0.1 和密码认证；这不等于一个仅绑定回环地址的服务。ComfyUI 的严格回环监听检查保持不变。

## 验证含义

音乐桥可在主人的本机 `windows-music.json` 中指定 `comfy_registration`，引用已经登记的 YuE/ComfyUI 后端。音乐服务校验登记及 Python/入口摘要，用独立端口、账号内 input/output 启动自己的 Comfy 子进程，等待健康后启动桥接；停止音乐服务同时关闭其子进程。没有登记时保留原先外部服务模式。它不再依赖旧构建目录里偶然留下的后台进程，也不复制模型。

标准 `WithRVCBackend` 构建同时打包音乐 supervisor、IPC/HTTP 客户端和三份 YuE 工作流，并逐文件记录摘要。RVC 校验兼容旧版仅 RVC 的清单，也逐项校验新增的音乐控制模块。

生命周期通过表示状态可读、启动完成、停止完成；不代表全部格式、模型、外部提供商、生成质量或微信投递均通过验收。一次性语音后端启动执行配置/资源就绪检查，不创建空闲常驻推理进程。没有执行后端的模板保持不可用，不能伪造启停成功。

目录清理应核对运行进程和登记引用，保留源码工作树、私有资料、模型和正式产物。旧构建/缓存按主人约定移入待删除目录；同盘移动不释放磁盘容量。全量目录报告和真实数据验收文件只保存在本机，不提交仓库。

## 换机验收

- 基础 Windows 便携包用 `-LocalStation -Portable` 构建。它包含公共运行环境，应用和工具另放在 `applications`、`publictools`。按同版本配套使用。
- 工具文件校验、登记启用、进程启停和业务调用各自核验。已登记的模型文件只能证明文件随包。音频、图像或视频实际生成还应在目标机调用一次。
- 独立本地后端需要可执行文件、模型、运行依赖和目标机可解析的登记。重点核对 audio.cpp、RVC、YuE、站内语音、ComfyUI、OBS。现有旧登记的盘符路径、COM/GPU 驱动和外部进程不能通过拷目录恢复。
- `data/publictools` 保存工具私有设置，`data/applications/wechat` 保存微信账号、记忆和应用设置，`data/main_setting` 保存工作站设置。迁移私有资料时按需安全复制，云模型和第三方站点按目标机实际授权验证。

### Windows 本地工具包

把同版本的 `applications/wechat` 和 `publictools` 放进基础 Windows x64 便携包。首次准备工作站家目录时，宿主会校验并登记已就绪的工具。复制之后可以直接用工具，实际调用才启动后端。已有私有登记和停用状态优先，程序会保留原配置。

| 工具 | 随包资源 |
| --- | --- |
| audio.cpp | `runtime/engine` 内的服务、DLL，以及 `models` 中的 ASR 和 TTS 模型 |
| RVC | `runtime` 内的 Python、换声服务和 FFmpeg，`project` 内的 RVC 上游程序，以及 `models` 内的分离与换声模型 |
| YuE | `runtime/engine`、`runtime/media`、`models/checkpoints` 和 `workflows` |
| 站内语音 | `runtime/windows-gpt-sovits`、`runtime/media`、推理项目、基础模型和 `voice-library` |
| ComfyUI | `runtime/engine`、`models/checkpoints` 和本地出图工作流 |
| OBS | `runtime/studio` 内的 OBS 程序。首次预览使用宿主准备的独立场景和私有认证配置 |
| 文档工坊 | `runtime/native` 内的 PDF 读取、导出组件与字体 |

六个本地后端的默认登记文件位于各自工具包的 `runtime/station-registration.json`，其中资源路径相对于本工具包。运行产生的音频、图片、任务状态、OBS 工作配置和密码保存在工作站数据区。模型推理按登记的 CPU 或 CUDA 设备运行。CUDA 包仍需要目标机的 NVIDIA 驱动以及工作流所需显存。
