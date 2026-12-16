# Windows 工作站与独立工作台全面功能检查计划

本轮按 [模块化改造总计划](Windows工作站与应用工作台独立运行改造计划.md) 的六阶段和十项目标复核。检查日期为 2026-12-15 至 2026-12-16。每份结果指明源码、预览包或正式服务，换版后按改动范围补测。

## 验收顺序

1. 核对 Git 工作树、远端分支、组合版清单和预览包的 source_revision。记录安装目录、原账号在线情况、Bot 状态、未决回执数量和最早时间。只保存统计。
2. 在临时目录使用合成账号、模拟平台与回环模型。设置 AGENT_STATION_URL 为 disabled，管理端测试进程默认禁用本机站点，专项测试显式指定自己的临时服务。若发生真实服务连接，停止相关测试，核对副作用并修复隔离。
3. 按下表验证正常使用、拒绝、取消、中断、重启和旧版升级。失败时保存首个错误、适用版本和最小复现命令。修复后复测同路径及受影响入口。
4. 只读核对正式版。未核实的回执不重发，来源不明的历史任务不按文件名认领。不得以缓存可见推断同步或外发成功。
5. 汇总未通过和未执行项。出现越权、丢失、重复发送、跨账号或持久化恢复错误时暂停替换。实际写入平台、付费服务、公开发行和破坏性环境试验分开安排。

## 十项目标检查表

| 项目 | 复现方法与通过条件 |
| --- | --- |
| 01 基础工作站 | 仅装基础包，双击、重复启动、初始化、保存家目录、聊天、附件、重启。身份一致，历史可读，旧授权不能越权。 |
| 02 公共工具 | 逐包读取清单、离线自检、查看真实依赖和授权。文档、音频用临时样本回读。其余工具分别检查缺服务、缺模型、任务状态与取消。旧名称提供替代路径。 |
| 03 独立工作台 | 微信、B 站、抖音分别启动、退出，再混合启动。关闭工作站后独立配置仍可用，已断开的授权不可调用。 |
| 04 应用内工具 | 微信分私聊、仅提及群、社交群，检查接收、沉默、提醒、安静时段、撤销与未知回执。B 站验证主楼和楼中楼计数、空页、重复页、错账号、草稿与重启。抖音核对本人作品、通知证明、回复权限、暂停和旧任务。 |
| 05 分包交付 | 按兼容清单核对基础包、3 个工作台、13 个工具的文件名、大小与 SHA256。从上个预览逐项升级并回退。发行下载另验。 |
| 06 目录与迁移 | 移动组合目录，检查登记恢复、版本冲突、缺件、旧配置和数据保留。升级前后比对原件和回滚清单。 |
| 07 新手安装与更新 | 按说明仅装基础站，再增装单个工作台和工具。核对重复解压、错放、升级中断、卸载后保留数据和重新登记。 |
| 08 公共工具职责 | 逐个核对可执行入口、调用者、配置、资源和日志的归属。缺环境时说明实际依赖，不隐式切换旧插件或其他账号。 |
| 09 文件权限 | 工作站与三个工作台分别测试授权交集、撤权、路径越界、共享目录及程序替换。拒绝读取凭据或其他会话数据。 |
| 10 项目开发与文件操作 | 真实临时文件和目录执行检索、分段读写、复制、移动、改名、取消、恢复、回收和冲突处理。核对摘要、游标和操作记录。 |
| 补充项 AI 来源 | 独立与连接两种模式各跑合成会话，切换账号、配置、角色、授权。独立模式不继承工作站人格。验证历史关联重试、来源变化、工具回执和计量。 |
| 补充项 组合与恢复 | 五包混用，断连、重新授权、重启、回滚、移除及恢复。并发任务、跨账号、结果未知、模型中断各自验证，保留未决记录。 |

## 可复现命令

在开发工作树根目录使用 PowerShell。先检查本地测试环境与依赖，以下命令不包含正式部署操作。

```powershell
$env:AGENT_STATION_URL = 'disabled'
python scripts/check_repository.py
go test -timeout 30m ./...
go vet ./...
git ls-files 'internal/*/static/*.js' | ForEach-Object { node --check $_; if ($LASTEXITCODE) { throw $_ } }
python -X utf8 scripts/test_build_windows_component.py
python -X utf8 scripts/test_update_windows_release.py
python -X utf8 scripts/test_audit_creator_ledger.py
python -X utf8 scripts/test_windows_component_tasks.py --station-catalog
```

设置 $previous 和 $current 为上一版和本版预览目录，$ledger 为待查 rounds.sqlite 的绝对路径。

```powershell
python -X utf8 scripts/test_windows_preview_upgrade.py --previous $previous --current $current
python -X utf8 scripts/test_windows_workbenches_together.py --station (Get-Item "$current/AgentHomeStation*.zip").FullName --bilibili (Get-Item "$current/App-bilibili*.zip").FullName --douyin (Get-Item "$current/App-douyin*.zip").FullName --wechat (Get-Item "$current/App-wechat*.zip").FullName --project-development (Get-Item "$current/Tool-project-development*.zip").FullName
python -X utf8 scripts/audit_creator_ledger.py $ledger
```

账本检查退出码 0 表示所查字段正常，1 表示关系或草稿异常，2 表示无法核验，3 表示存在需人工核对的互动。该脚本只读本地记录，无法证明平台受理。

## 2026-12-16 10:43 正式升级与独立验收 · 5ec0e96a

| 检查对象 | 结果 |
| --- | --- |
| 源码 | 工作站 126 项定向测试通过。共享库、微信附件与提醒、三端专用工具、真实 Windows 目录联接和项目目录命令行往返通过。构建脚本 8 项、全仓 go vet 和仓库检查通过。本轮未跑全仓 go test。 |
| 独立预览 | 17 个 ZIP、20 项摘要核对通过。三款应用从 93642890 升级、回退、卸载恢复、跨盘重绑及离线检查通过。五包共存、工作站重启及重新授权共 10 次回环请求通过。 |
| 模拟平台 | test_bilibili_interaction 覆盖关键词、授权、自动互动、停止、重启和账号。test_douyin_auto_reply 覆盖审核、两种模型来源、继承、断站、撤权和切换。test_wechat_station_ai 的 exercise 通过。未向真实平台发测试内容，未调用计费模型。 |
| 正式组合版 | 93642890 更新至 5ec0e96a。重启及运行后复查均健康，原生登录、执行身份、Bot、迁移和程序摘要正常，3 个应用和 16 个工具零警告。回退清单 9 项，8 个旧文件有备份，新增 scheduled_receipt.go 无旧文件。 |
| 微信历史 | 更新前后 547 条已受理、13 条已停止、4 条待核，待核记录尝试次数均为零。 |
| 创作者历史 | 前后均为 542 个回合、2261 条评论、29 条草稿、384 条已受理回复。结构错误为零，仍有 1 条历史点赞待核，无待核回复。未补发。 |

独立用户首次安装、真实断电、真实服务与平台回执、手机播放及发行仍单列。组合版和独立 ZIP 使用各自的版本清单。

## 2026-12-16 本机验收

### 10 时 11 分 · 93642890

已核对工作站、模型来源、项目文件操作、分包目录、安装助手退出判断及正式版更新。详见[独立交付收尾与验收计划](Windows独立交付收尾与验收计划.md)的执行记录。以下 09 时 49 分数据保留为更新前基线。

### P5 旧任务成品、权限与外部队列

通过当前登录会话逐页读取历史，核对 10 条旧任务的远端编号。3 条在对应输出目录找到候选文件，2 个 MP4、1 个 PNG 已完成解码、摘要和源文件复核，另存待核副本。另 7 条未找到可验证成品。缺少原后端完成记录，全部保持原状态，未自动登记、重跑或取消。

如需再次提取，在原工作站在线、当前账号有读取权限且 FFmpeg 可用时执行 python scripts/recover_comfy_outputs.py <组合目录>/data。每次在当前用户 LocalAppData 下创建新目录，按 inventory.json 核对副本，状态 unconfirmed。不要把目录内容提交到仓库。

原任务已完成但资源授权或来源失效时，历史保留完成事实，界面将成品标为不可用，隐藏资源编号和核验信息。ComfyUI 与 YuE 的空闲停机前核对受管进程和后端队列，运行中、排队中或响应无法确认时延后检查。空队列只代表查询时刻，无法锁住其他客户端后续提交，也不证明外部任务归属。未接管无关联作业。

### P7 平台记录与账号隔离

B 站自动扫描的缓存与事件在同一事务提交，写入中断保留原快照。手动审核的预约写入也由共享账本处理。抖音提交前绑定原作业，按账号、回合、作品、通知、草稿和操作编号核对回执。复用已受理的旧回复还核对评论、作者、内容摘要及根评论，记入实际发送的原文。覆盖跨作品拒绝、写入失败回退、草稿变化与旧作业冲突。使用合成数据，未向平台发评论。

### P6 安装、迁移与中断

- 预览目录 dist/previews/Windows-x64-334ba752。基础站、三个应用与 13 个工具共 17 个 ZIP，逐包核对大小和摘要，20 项文件校验通过。基础包解压后单独启动两次，原身份、家目录、离线草稿保留。
- 从 b6066220 逐个升级 B 站、抖音和微信，再回退、移除及恢复，保留合成回执。将回退后的测试安装从 C 盘复制到 E 盘，拒绝错误原路径，重复绑定两次后 B 站离线健康检查通过，原目录仍可用。组件切换在写日志、留备份、装入后分别退出，恢复测试通过。
- 五包混用验证独立退出、工作站重启、重新授权与 9 次回环模型调用。执行工作站相关定向测试、comfyui、pluginruntime、组件安装器、creatorledger 包测试、5 项旧任务脚本测试、隔离 Edge 模拟交互、JS 语法、全仓 vet 及仓库检查。本轮未重跑全仓 Go 测试。

### 09 时 49 分 · 正式组合版

从 b6066220 更新至 334ba752。更新器确认重启、健康、原生登录和 9 个已装微信工具同步。Bot 在运行，三个监听端口恢复。组合版 3 个应用、16 个工具检查通过，零警告。更新计划内的 EXE 摘要和四份在线 JS 与候选代码一致，5 份回退备份均存在。

微信已受理 547 条、停止 13 条，4 条待核的尝试次数仍为 0。重启前后创作者账本首轮读数均为 539 个回合、2257 条评论、29 条草稿和 379 条已受理回复。随后原自动回合新增 1 条排队记录，原 3 条点赞仍为已受理，回复关闭。账本结构检查通过，仍有 1 条历史点赞待核。正式服务可见 144 条生成历史，含原 10 条旧任务。待核副本重新验算摘要通过。

### 待补证据

- 其他设备和环境仍需验证干净 Windows 安装、不同用户和 Office 或 WPS 实际兼容性、手机接收与播放。
- 进程退出测试未覆盖整机断电及磁盘故障。
- 微信实发、真实平台互动和计费模型验收需单独授权。本轮未主动触发这些测试，未发布发行包。缺少原始凭据的成品和历史回执保留待核。

## 2026-12-15 执行结果

### 22 时 39 分 · P5 历史任务查询与 P7 自动互动回执

正式组合版从 `9e6ffad3` 更新到 `b6066220`。使用原有页面，独立工作台的本机生成流程未切换至工作站接口。

- 主站打开项目工具中的 ComfyUI，选择「主会话生成历史 → 读取历史」。组合版 B 站和抖音打开「本机生成视频 → 历史视频任务」。选择「更早」翻页，再用「核对原任务」查询选中的编号。列表只读取本机记录，主动核对状态时可以按原授权登记已经完成的成品。原服务未运行、部署已变化、编号不符或没有结果时保留待核状态。
- 正式服务只读检查使用 `action=jobs`、`history_only=true`，工作台另传对应 app_id 和 `video_only=true`。默认每页 10 条，本次指定 limit 为 7，按 next_before_job_id 传回 before_job_id。主站和两个工作台合计 23 页，144 个任务编号均不重复，10 条旧作业全部可定位。未对正式任务执行登记成品、重跑、取消或状态修订。抖音当前未返回视频任务，不能据此确认真实视频恢复。
- 用 106 条合成任务验证指定 101 条跨批读取、顺序、非视频过滤、会话隔离、非法游标拒绝以及后台不启动。Edge 隔离页面对主站和两个工作台分别模拟翻页、选择、原任务状态请求。另验 B 站迟到的回执、草稿编辑、已处理状态和回复去重。工作站 ComfyUI、B 站与相关创作者定向用例、creatorledger 整包、全仓 vet、改动脚本语法以及仓库检查通过。
- 同提交预览 `dist/previews/Windows-x64-b6066220` 核对 17 个 ZIP 和 20 份摘要。上一版到本版的三应用升级回退、移除恢复和五包混用通过。正式版微信登录、Bot、身份、服务端口、4 个页面脚本、可执行文件摘要及迁移核对通过。5 份备份均在，未决微信与点赞回执没有补发。

### 22 时 28 分 · P7 互动恢复与存量任务核对

正式组合版由 `97bd1aa5` 更新至 `9e6ffad3`。工作站兼容入口改用共享库核验评论楼层、删除确认及最近 24 小时的回复回执。平台列表迟到时保留独立的本机回执展示。记录中的作者、楼层或评论编号有冲突时不展示。工作站沿用原界面，独立应用的功能版本未变。

1. 执行 `go test -count=1 ./internal/station -run '^Test(Bili|Creator.*(Bili|Comment|Receipt|Interaction))'`。另测 biliplatform、bilicoord、bilibili、bilidesktop 和 creatorledger 五个包及全仓 vet。均通过。TestBiliProcessReplay 使用两个真实 Windows 测试进程及临时目录，模拟账号和平台，覆盖同请求并发、跨账号复用、同账号不同请求争用、登记后退出和未知结果禁止自动重试。未验证真实站点与独立端同时登录。
2. `dist/previews/Windows-x64-9e6ffad3` 的 17 个 ZIP 和 20 份摘要一致。上一版到本版的三应用升级、回滚、移除、恢复与五包混用通过。正式版原生登录、执行身份、Bot、三个监听端口、页面脚本、可执行文件摘要和迁移检查正常，备份 5 份。历史微信待核记录 4 条、创作者点赞待核 1 条，均未补发。
3. 在开发树运行 `python scripts/audit_comfy_jobs.py <正式组合目录的data目录>`。读取任务库和同账号任务日志，按 NewJobRef 从任务编号推导 UUID 并比对 remote_id。只统计对应输出目录中的非空普通文件，不读媒体内容，不连接生成服务。退出码 0 表示没有标记运行中的作业，2 表示读取失败，3 表示仍有运行中标记需要核对。三项脚本测试通过。
4. 11 月的 10 条历史任务均有匹配编号和非空部署绑定字段。当前同账号任务日志没有对应条目，3 条有非空文件。未验证现部署与旧绑定一致性、文件内容或服务完成回执，未改写任务状态。撤回先前仅凭缺少 prompt_id 字段推断无法关联的判断。

### 22 时 17 分 · 前一轮组合版更新

 功能提交 `97bd1aa5`，从 `28a7cd3e` 原位更新。原清单 20 个失败用例已分组通过，新增的视频配文回归也已通过。全仓初测和分组复测跨多个提交，以下记录不能作为最终提交全仓一次通过的证明。

### 更新前后的实测

- 从 `96a4b60b` 升级至 `dist/previews/Windows-x64-97bd1aa5`。基础工作站、微信 0.2.43、B 站 0.2.73、抖音 0.2.42 和 13 个公共工具共 17 个压缩包，清单、文件大小和 20 份摘要一致。三应用逐项升级、回滚、移除和恢复通过。与项目开发工具五包混用，独立退出、站点重启、重新授权及 9 次回环调用通过。
- 正式组合版沿用原有目录，通过源提交、内核和迁移检查。回滚清单对应的 5 份备份都存在。重启后 8080、8082、6174 可用，原生账号在线，执行身份有效，Bot 已启用并运行。更新器同步检查了 9 个已安装工具，正式目录含 3 应用及 16 工具，校验无警告。更新计划中所有 EXE 摘要一致。管理日志、创作者工作台和工作站首页脚本与本次源码一致。
- 更新前后微信已受理、停止、待核三种状态的数量相同，4 条待核记录的重试次数均为 0。只读审计覆盖的创作者账本中，回合、评论、草稿和已受理回复计数相同，关系、范围、身份、空草稿错误均为 0。仍有 1 条历史点赞待核，未重试。该项审计退出码为 3，不能据此认定平台受理。
- 本轮对话引擎与 Bot 整包通过。新增复测覆盖明确更正优先于普通配文复核，检查原视频的已受理凭据及仅投递一次配文。全仓 vet、仓库检查、50 份静态 JS 语法及 28 项构建、更新和审计脚本测试通过。复测使用合成平台及回环服务，不调用计费模型。

### 前序基线与边界

| 范围 | 已取得的证据 | 还需补验 |
| --- | --- | --- |
| 安装与恢复 | 17 个 ZIP、组件大小和 20 份文件摘要相符。由 28a7cd3e 升级至 96a4b60b，三应用离线自检、回滚、移除和恢复通过。 | 干净 Windows、跨机器迁移、物理断电、正式发行下载。 |
| 工作站与工作台 | 基础站、微信、B 站、抖音和项目工具在隔离目录验证独立退出、站点重启、重新授权和九次回环调用。 | 三款工作台全流程人工操作、所有专用资源权限、旧版无关联任务。 |
| 文件工具 | 临时项目中通过四个入口的权限交集、LPAC 隔离执行、分页、撤权、崩溃恢复、分段复制、回收、恢复和清理。 | 跨盘实机中断、其他设备和外部服务自行创建的任务。 |
| 记忆及微信 | 原关联重试与换来源拒绝、静默时段等待、群规则、取消、回执丢失恢复、下载中断、待发复核、240 个合成场景复测通过。 | 真实模型判断、平台受理、手机可见或播放情况。 |
| 创作者与操作记录 | 只读审计未发现缺回合、串账号或作品、缺身份和空草稿。仍有历史点赞待核对，未补发。正式微信原生登录及 Bot 在线，原有待核回执未重试。 | 只覆盖账本已有范围。未为缺失账号推断通过，未修改历史回执。 |
| 仓库与构建 | 全仓 vet、50 个静态 JS 文件语法、8 项组件构建测试、18 项更新脚本测试及 2 项账本审计测试通过。 | 全仓 Go 测试首次执行有四个包失败，管理端和工作站达到十分钟时限。分组重跑结果见下。 |

### 测试隔离事件

管理端的语音测试沿默认回环地址连接了本机工作站，触发本地语音合成。已停止相关测试，任务回执为 cancelled，未发现新增 WAV 成品。管理端测试进程现将站点地址初始化为 disabled，模拟服务用临时地址覆盖。已验证默认禁用、语音迁移、管理端与工作站会话分离。保留故障记录，不将本次接触正式服务计入隔离通过证据。

### 初次失败的 20 项及复测结果

下列为顶层用例名，子用例不重复计数。按包运行 `go test -timeout 30m ./internal/包名 -run '^用例名$'`。修复时保留账号、来源、通知凭据和授权校验。未实测的模型行为不能根据提示词断言直接判定。

#### admin（6 项）

按群授权与原始来源复测附件缺失和视频号摘要，转写经会话接口验证。主人请求、任务编号与私有恢复来源分离，备用搜索要求同一作业相同参数的主服务失败证据。

- [x] `TestParentGroupMessageAvailabilityRoutesAndRetainsOriginalSource`
- [x] `TestParentGroupPreferredChannelsSummaryCreatesSourceBoundPlanWithoutSending`
- [x] `TestCachedRecordingTranscriptionUsesAuthorizedStationAudio`
- [x] `TestOwnerRequestIsAuthenticatedIdempotentAndUsesProductionInput`
- [x] `TestPluginTaskPublicProjectionPreservesPrivateRecoveryOrigin`
- [x] `TestConfiguredDeepSeekMayUseBoundPublicSearchFallback`

#### station（8 项）

抖音通用互动与通知绑定规则冲突。旧场景在创建任务时即被拒绝，后续暂停、取消、恢复和并发分支缺少有效覆盖。通知专用入口、无通知证据拒绝及旧任务只读检查已通过。将通用回复生命周期放在独立的合成应用中验证，使用临时协调目录、合成创作者身份和原有浏览器模拟。抖音入口单独验证通知绑定、拒绝通用回复和隐藏旧授权里的回复选项。测试期间曾在本机协调目录生成合成账号的一对记录及锁文件，按账号、作品摘要和生成时间定位后已移入测试临时目录。

- [x] `TestSurfActionFollowupWaitsReopensAndResumesOriginal`
- [x] `TestSurfActionFollowupUnknownKeepsMissingRemoteIDUnqueriedAfterReconstruction`
- [x] `TestSurfActionFollowupPauseAndRevokeBlockEffect`
- [x] `TestSurfActionFollowupConcurrentLeaseAndCancellation`
- [x] `TestSurfActionFollowupQueryRechecksSource`
- [x] `TestSurfActionFollowupShutdownKeepsOriginalCheckpoint`
- [x] `TestStationSurfAppsReplyNeedsCurrentReadAndPauseBlocksSubmit`
- [x] `TestStationSurfAppsNormalModelReplyPacingAndUnknown`

#### companion（6 项）

已核对工具发现、歌曲版本与声线约束、提醒和群共享策略。合成模型检查可见提示和工具范围。

- [x] `TestNativeContextKeepsCommonGuidanceCurrentRequestAndStableSongPolicy`
- [x] `TestFirstNativeDecisionCanUseAuthorizedPublicSearch`
- [x] `TestLocalConversationPolicyKeepsSourcesWithoutApplicationProtocols`
- [x] `TestNativeChitchatDoesNotLoadPluginProviderTutorials`
- [x] `TestMusicDiscoveryRetainsExactProviderWorkflowAndVoiceConstraints`
- [x] `TestHostedGroupNoteAndSharePolicyReachModelWithinOneTurn`
