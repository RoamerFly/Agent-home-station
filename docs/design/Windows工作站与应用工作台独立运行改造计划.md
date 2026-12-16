# Windows 工作站、公共工具与应用工作台模块化改造总计划

2026-12-13 · 持续实施主文档 · 初始功能基线 `563d67e5`。此前评估中的百分比只反映初步判断，后续按每项可复现的验收结果更新进度。

**交付目标**　用户可只下载工作站、一个公共工具或一个带应用内工具的工作台，在干净的 Windows 环境完成实际任务。把它们装在一起后，Agent 能发现并组合已授权能力。新手按目录说明即可安装和更新。工作台各自选择工作站 AI 或独立 AI，独立配置时禁止继承工作站人格。

既有职责划分详见[应用接入与项目工具规范](应用接入与项目工具规范.md)。其中“子角色留空沿用主角色”的旧规则只用于连接工作站且开启继承的场景。

## 当前进度与下次起点

按[独立交付收尾与验收计划](Windows独立交付收尾与验收计划.md)已完成本机平台业务迁移与专用资源授权检查。17 个分包在全新 Windows 标准用户下完成分批验收。详见[本机验收](Windows工作站与独立工作台全面功能检查计划.md)。全新电脑、真实平台和发行下载另验。

**2026-12-16 · P5、P7 与 P6 本轮本机检查通过，已更新正式组合版。** P4 已验原界面四包混用。继续沿用现有创作者工作台和微信工作台，优先完成功能，只复测改动路径和失败项。

- **本轮检查**　见[全面功能检查计划与结果](Windows工作站与独立工作台全面功能检查计划.md)。已迁出评论提交、互动偏好复核及抖音作品页读取与账号核验流程，新增只读账本审计。关联重试 409、安静时段复查、部分媒体取消及恢复问题已修复。两次独立预览完成本机升级恢复和五包混用。原 20 项失败用例已分组通过。最新预览升级回退和五包混用通过，已更新正式组合版。
- **正式组合版**　2026-12-15 21:00 从 563d67e5 更新到 aaa8be36，21:13 再更新到 28a7cd3e，22:17 更新至 97bd1aa5，22:28 更新至 9e6ffad3，22:39 更新至 b6066220。2026-12-16 09:49 更新至 334ba752，10:11 更新至 93642890，10:43 更新至 5ec0e96a。保留原组合布局、三个应用和 16 个工具，原生微信在线，Bot 运行，9 个已安装工具同步完成，沿用原队列。原管理页已提供静默结果显示。未发布 Release，远端 main 保持 09f5cbce。
- **配套内核**　旧版只返回在线状态，缺少 executionScope，首次切换后 Bot 拒绝接管。回退文件与备份一致，恢复进程并核对在线后，用配套内核重新构建。后续在本开发树执行 python scripts/update_windows_release.py --release <组合目录> --wechat-runtime dist/previews/wechat-runtime-0.2.5 做预检，使用通过检查的候选目录加 --candidate <目录> --apply --require-native-login。工具先核对内核、依赖与补丁摘要，重启后核对账号、执行身份及 Bot。更新时保留生成的备份、rollback.json 和 result.json。
- **最新独立预览**　开发分支 `codex/creator-workbench-b-20261130`，功能提交 `5ec0e96a`。`dist/previews/Windows-x64-5ec0e96a` 内有基础工作站、B 站 0.2.74、抖音 0.2.43、微信原生 0.2.44 和 13 个公共工具。17 个 ZIP 大小、20 个文件摘要逐一核对。独立 ZIP 不直接覆盖正式组合目录。
- **B 站评论修复**　共享分页校验曾把包含楼中楼的总数当作主评论数，导致末页误报缺失，草稿任务停在扫描阶段。现在区分两种计数口径，合计口径须逐楼核实回复，继续拦截重复、缺页及范围变化。正式服务只读同步并回读两页成功，原待审草稿数量未变。没有触发生成、计费或评论发送。
- **本次验收**　65 项定向测试、B 站相关包测试及 8 项构建脚本测试通过。从 a6aafc8b 升级三款应用，离线自检、回退、移除和恢复通过。扩展测试中 TestMemoryLinkAdmissionSnapshotAndInterruptedRetry 返回 409，原 aaa8be36 同样复现，后于 c1b6272d 修复并复测通过。
- **前次隔离验收**　从 723baeb9 升级三款应用，离线自检、回退、移除和恢复通过。五包共存、独立退出、重启、重新授权及九次回环调用通过。54 项工作站、57 项 Bot 定向测试和 18 项更新脚本测试通过。完整 Bot 测试在未授权消息、主动唤醒和群聊等待用例失败，原 563d67e5 同样复现。未跑全仓测试，未做真实外发、计费调用及整机断电测试。旧数据缺少身份或任务关联时保留原记录，不能据此推断已完成迁移或投递。
- **上批安装与恢复**　用 df58ab07 安装助手仅安装基础包，隔离 WebView2 与合成模型完成工作区读写、聊天和重启。另装三款应用与项目工具，验证文件缺失隔离、恢复后无自动授权、主聊天项目读写审批与停用。用 scripts/test_windows_preview_upgrade.py 从 212dc9ec 升至 df58ab07，三款应用分别完成离线自检、回退、移出和恢复。回退前后核对程序 SHA256，保留独立测试回执。未操作正式安装或真实登录。
- **本批联测**　隔离目录解压四包并同时运行。单独退出微信后，B 站按撤权结果拒绝调用，抖音独立聊天仍可用。重启微信后保留继承设置并能探测连接。工作站退出后，抖音连接模式停止调用，B 站独立聊天继续。补测工作站重启与重新授权，并分别关闭 B 站和抖音，项目工具持续可用。共 9 次回环模型调用。另用隔离项目测试 B 站重启后分别续办写入与目录复制、抖音接入后的复制与回收恢复、微信可信会话授权与撤权。微信未登录实际账号，未发送真实消息。
- **微信原生 0.2.35**　P7 的 1.9c、4.1 已在原「活动 → 执行回合 → 查看投递记录」接入普通聊天与跨会话附件的原回执核对。定时任务仍从 0.2.34 的「提醒任务」核对。历史媒体按原来源匹配，跨会话从原发起回合定位目标和批次序号，语音只在分片回执完整时显示已受理。暂停 Agent 仍可手动查询，断开连接、换登录或原服务不匹配时停止，撤权后不返回跨会话记录。缺少来源或本机队列时给出原因。查看不恢复任务、不修改原队列、不重发。
- **验证**　定向 bot、admin 测试及 vet、logs.js 语法检查通过。合成 HTTP 测试覆盖无队列、服务变化、两条语音中第二条分片不全及补齐、撤权。隔离 Edge 使用模拟响应在原弹窗核对第二条，第一条保持待核对。未实发，微信服务受理不等于对方已查看或播放。
- **2026-12-15 · 2.1d、2.2**　三款独立工作台沿用项目文件授权与操作记录。普通文件用 total_bytes 和 page_bytes，目录用 page_entries，授权范围内按原任务编号查询、继续或放弃暂存。应用从原回执取得位置、前缀摘要及源版本，聊天不能替换这些参数。操作记录显示字节或清单项进度，查询记录与可续传的复制记录分开。
- **验证**　真实项目工具 0.1.23 通过目录分批复制、查询、放弃和调整批量续传。隔离 Edge 下抖音连接工作站按两批复制非空目录并核对记录，B 站独立聊天回归目录复制及撤权。微信可信私聊的两种 AI 来源经会话工具入口分段复制文件和目录并回读。账号与模型为合成环境，微信未实发，未验真实模型自主决策。
- **2026-12-15 · 聊天分段写入**　三款独立工作台在原项目授权下接入分段新建、编辑、核对、追加和放弃。首段须有完整替换内容的字节数与 SHA256，编辑另核原件摘要及替换范围。后续按最新 partial 任务编号读取原回执，不能换路径或用聊天指定暂存编号。原授权失效后，主人可从本版首次分段的操作记录预览暂存大小并确认清理，清理结果写回历史。旧记录缺少关联编号时不猜测。未开放项目文件永久删除。
- **验证**　隔离 Edge、合成账号与模型、实际项目工具。B 站独立进程退出重启，恢复项目会话并续写，移除工具清单再撤权，已验暂存清理和重开记录。微信可信私聊的两种 AI 来源已验续写、撤权后拒绝、错误确认拒绝、正确清理、已完成文件保留。共用入口验证分段区间替换、暂停后核对、取消、UTF-8 与 Base64。未实发，未验抖音本批独立界面、微信整机重启、断电或超大文件压力。
- **项目任务与目录**　独立工作台按当前授权分页查询分段任务，微信还要匹配原可信私聊。返回相对路径、进度和可用工具，模型与声线只列工具参数已公开的选项。项目目录与登记在外部的工具目录不得相互包含。无可信首段回执、原授权已改变或完成状态不明时，保留人工核对入口，不按文件名恢复。
- **独立运行**　构建时核对三款应用的编译依赖。微信独立版不再引入旧工作站后端，两端共用登录监测。B 站评论分页与互动回执、抖音作品读取及回合调度移到应用共享库。自动互动按本机 Windows 用户、平台与账号互斥，应用仍各自保存配置、任务与回执。已用合成身份验证跨进程争用、不同账号并行和释放后接手。
- **微信任务续办与核对**　「全部记忆」可查看处理位置、暂停及继续整理。暂停写入本来源的记忆库，恢复按原请求和当前会话授权核对，工作站来源需手动继续。执行回合的投递记录支持逐项核对全部待确认项，中途可停，授权变化即停止。只读原回执，不重发。合成模型、隔离 HTTP 和 Edge 控件测试通过。
- **P7 本轮进展**　将 B 站目标楼层、删除确认和本机近期回复回读迁至 biliplatform。跨进程争用、账号变化、意外退出后回读与拒绝重复提交已通过合成测试。新增 ComfyUI 存量作业只读核查，区分任务标识、输出目录和最终状态。
- **P5、P7 续办**　工作站 ComfyUI 工具页可翻查主会话图像和视频任务。组合版创作者工作台的生成面板可翻查各自的视频任务。核对使用原编号，保留独立模式原有流程。B 站将自动互动回执结算移入 creatorledger，防止旧回合结果覆盖已更新的处理记录。见全面检查计划 22 时 39 分的复测。
- **12 月 16 日**　10 条旧生成任务保留原状态，3 条提取待核副本。已补成品权限复核和受管服务空闲停机前的外部队列检查。B 站扫描与手动审核预约、抖音回复作业绑定与结算迁入共享账本。跨盘迁移、切换中断恢复和五包混用通过。
- **下一步**　无原始关联证据的外部任务保留待核。另验干净机器、物理断电、真实模型和平台受理，详见全面检查计划。
- **单列未验**　真实平台读写、付费服务、真实模型与声线、复杂文档和 OCR 质量、干净系统、正式部署和 Release 下载。正式部署、平台写入、付费调用、Docker 和 Release 仍需另行授权。

<details>
<summary>此前版本和专项证据索引</summary>

原界面及双包基线为 `93bb6dcb`。历史专项验证使用的微信原生 0.2.8 源码为 `dc06427c`，配套基础工作站为 `e751c4cb`，B 站 0.2.39 已验包源码为 `ed5cb10e`，离线 0.2.0 已验包源码为 `56091fd7`，抖音 0.2.15 已验包源码为 `da6d0942`，此前配套内置抖音互动记录源码为 `288f8862`，此前同机共测的 B 站 0.2.38 为 `2bb85429`，远端 main 为 `09f5cbce`。

此前 `e215b384` 已验三个工作台各自发现 13 个工具。ComfyUI 0.1.4 已实测本机 CPU 后端。已验 audio.cpp 0.1.3 离线语音和媒体理解 0.2.6 调用本机 ASR。旧 speech 已封闭调用并给出迁移指引。本机语音 0.1.3 和 RVC 0.1.3 均已接独立入口和任务管理，RVC 已另出 ZIP。YuE 0.1.3 保留原创与翻唱，已加离线模板核对，OBS 预览 0.1.3 已加离线资源核对。旧 music 和 visual-generation 已明确保留与替代范围。新版助手已接目录检查、嵌套和重复版本提示、同批程序复制、更新、回退、中断恢复和可逆移除。新版源码已接原位登记、解除、停用、启用和独立项目工具原任务查询与取消。项目工具 0.1.21 与配套工作站已接文件及目录复制、移动和改名。项目工具 0.1.22 已接主聊天项目隔离执行和分页查输出。安装助手新增选项 14 恢复搬迁后的登记，并能定位多层解压误放。已用同版工作台与工具验证组合目录改名后的登记恢复。选项 15 已接入本机任务核对、等待与指定本机语音或 RVC 任务取消。已接版本依赖提示和恢复时同 ID 冲突拦截。安装助手新增选项 16 离线自检、17 更新并自检。已验 3 个应用与 13 个工具的离线自检。选项 3 现提供状态、放置及配置引导。B 站 0.2.40 和抖音 0.2.16 独立包已在原「总览与聊天」接入单独的项目文件授权和本机写入记录。微信原生 0.2.10 已接可信私聊项目授权、真实工具和变更记录。微信 0.2.11 已接入连接工作站时的手动摘要、压缩和本地索引重建。微信 0.2.12 在原记忆管理中接入本会话来源核查、隔离、指定记录的旧编号误判恢复和关系更正。微信 0.2.13 连接模式已接可信主人查询授权会话、消息和已存附件识别结果，群内查询只走本人私聊。微信 0.2.14 在原「全部记忆」接入微信收件下载和可信用户按权限查阅附件。微信 0.2.15 在原「提醒任务」接入连接模式下的定时文字、本人提醒、改期、暂停、取消和回执核对。微信 0.2.16 已在「查看完整来源」和「提醒任务」接通跨会话附件立即和定时转发，Agent 转发到本人私聊另行授权。抖音 0.2.17 和配套工作站已接同账号投稿互斥、重复确认与旧任务核对。微信 0.2.17 源码已接单次和每日定时执行、每轮回执与取消。工作站已支持按原任务号查询、继续或放弃文件和目录分批复制，并可从后续批次核对撤权后的首次暂存。项目工具 0.1.23 已接隔离执行中撤权、旧任务核查和残留副本清理。工作站微信已按本人、会话和消息来源接独立项目工具。已接微信本人私聊的账号项目只读，以及按会话查读已授权工具源码和创建开发副本。独立文档工坊 0.1.17 已接 PDF 文字分段查读、提取 TXT、DOCX 导出和文字回读。0.1.18 已接图片和扫描 PDF 离线中英文 OCR，按页预览、保存和中断续读。工作站主聊天已接独立文档工坊，单独授权后可查读项目 DOCX、XLSX、PDF 及 OCR。工作站内 B 站和抖音已分别接入独立文档查读授权。独立 B 站 0.2.41 和抖音 0.2.18 的「项目文件」已接文档工坊。独立微信 0.2.18 已在可信私聊项目内接入文档工坊。工作站微信已接本人私聊当前项目文档查读。独立 B 站、抖音已接音频工坊，按项目读取和新建权限裁剪 WAV、转单声道并保存新文件。独立微信已接可信私聊项目 WAV 剪辑。工作站主聊天、内置 B 站、抖音和微信本人私聊已接项目 WAV 剪辑。独立 B 站、抖音和微信已接文档工坊另存输出。工作站主聊天、内置 B 站、抖音和微信本人私聊已按入口接文档另存。独立 B 站和抖音已接公开检索与分享读取的会话授权，不要求项目目录或项目工具。独立微信已接公开读取，按可信联系人和 AI 来源分别确认。工作站主聊天、B 站、抖音和微信本人私聊也已接公开联网授权。独立应用及工作站四个入口已接本机 WAV 转写。三个独立工作台和工作站四个入口均已接本机文字合成 WAV 并另存。独立 B 站、抖音已在原聊天接 ComfyUI 任务与成品另存。独立微信 0.2.24 已接可信私聊的工作流授权、任务记录及项目另存。工作站主聊天、内置 B 站、抖音和微信本人私聊已分别接入独立 ComfyUI 工作流、任务查询和成品另存。

</details>

### 按交付成果推进

下表决定执行顺序。原六阶段保留为验收清单和证据索引，十项目标全部保留。已通过的部分按影响范围复用证据。

| 优先级 | 可直接使用的成果 | 推进依据 | 当前情况 |
| --- | --- | --- | --- |
| P0 | 工作站单独运行，工作台和工具有各自入口、目录与清单 | 先用现有 Windows 独立构建，随第一个工作台补齐双击入口和移动说明 | 基础包隔离运行与四个原生预览已有证据 |
| P1 | B 站单独解压可用，脱离工作站打开桌面，浏览主评论与回复 | 实际启动临时程序，无需全局 Python、源码、工作站数据或其他应用，保留原命令行 | 0.2.19 已切换到原工作台页面，验证桌面和 CLI，人工双击待验 |
| P2 | B 站可用两种 AI 来源生成、编辑、保留草稿 | 连接时工作站代调，继承可选。独立配置时后端强制隔离人格、上下文和凭据。核验切换和断连，见 4.2 至 4.6 | 离线草稿已验两种来源、继承与切换、记录和用量。真实账号及更多业务入口随 P3 验证 |
| P3 | B 站完整应用包与应用内工具 | 依 4.1 核对账号、作品、缓存、评论处理、审核与回执，独立包安装并实测。平台外发另列 | 原界面已验合成账号、作品、封面、播放、备注、评论导出和双来源草稿。批量审核、确认回复、点赞和取消已验模拟平台。双进程按账号互斥和历史回执已验合成数据。关键词与自动互动已验合成数据。应用内聊天与本机视频、评论只读工具已验两种来源。原评论区图片、GIF 及双来源识图已验模拟。原弹幕互动区与执行回合已验模拟。手动空间清理已验模拟。原制作与发布、审核、分片续传和状态查询已验合成平台。本人视频画面解读与创作兴趣已验合成视频和双来源模拟模型。单条、批量与自动回复已验证复用已有解读。本机音轨转写已验实际解码和两路模拟识别。原生成面板已验模拟本机服务、实际成片解码和选入草稿。跨程序投稿互斥、旧记录和候选稿件核对已验合成数据。原聊天和执行回合已验历史会话、按账号查看本机草稿及跨日浏览。原回合内核对互动结果已验模拟平台。遗留分项见 4.1，不阻塞 P4 |
| P4 | 抖音和微信各自独立可用，单独或混合选择 AI | 复用已经验证的工作台能力，各自有完整业务与应用内工具。三者分别验收，再验混用 | 抖音 0.2.15 已验独立桌面、合成登录和浏览、双来源评论草稿、聊天、只读工具、用量、重启、合成媒体、通知、回合、人工互动、批量审核回复、按作品点赞、关键词过滤、通知关联评论核对、自动点赞、自动回复、两端新互动记录核对和旧记录合并、成片导入、草稿编辑、本机审核和合成平台投稿及回执。微信 0.2.5 已接入同账号自动回复互斥。三款 ZIP 已核对原界面。微信已验隔离原生服务、原控制台、账号状态、画布保存、重启和退出，合成私聊和群聊已验接收、提交、回执与取消。双来源 AI 已验合成私聊、继承开关、重启和撤权，双账号混用与待核文字回执已验合成环境，新版两端互斥和接管已验合成身份。微信 0.2.6 配套新版工作站已验模型限流恢复、重启、撤权和工作站退出。0.2.7 已验合成文字引用及合并重试隔离。0.2.8 已验合成换源后旧编号、文字和图片回执，语音分片已验 Go 单测。四包混合配置、单端撤权、三应用重启和工作站退出已验，微信限未登录配置。微信 0.2.9 已接入当前模型来源的会话记忆，0.2.10 已接可信私聊项目工具，0.2.11 已接当前来源的手动压缩和重建，0.2.12 接入来源核查和更正，0.2.13 接入当前来源的跨会话查询和主人私聊投递，0.2.14 接入收件下载与授权查阅，0.2.15 接入按来源隔离的定时文字和本人提醒，0.2.16 接入跨会话附件转发，0.2.17 接入每日文字与定时 AI 执行。抖音 0.2.17 接入配套内置端和独立端的投稿互斥 |
| P5 | 公共工具按需下载，Agent 在授权范围内直接使用 | 阶段 3 的 16 个候选逐包实测或完成兼容迁移，保留来源和替代说明。按实际依赖补必要接口 | 13 个独立工具已有 ZIP，三个工作台同批发现 13 个。原设置页可直接查看工具安装位置、版本、使用入口和异常。OBS 已验两个独立进程分别预览模拟帧，主人可从工作站或独立创作者界面打开。第 8 个 ComfyUI 已验本机实际队列、历史和样例 PNG。第 9 个媒体理解已接三项功能及本机 ASR。第 10 个 audio.cpp 可离线合成和转写。第 11 个 station-speech 与第 12 个 RVC 已验模拟推理。三个独立工作台与工作站四入口已接 RVC。三个独立应用及工作站四入口已接登记声线合成。旧 speech 已提供迁移提示，不计为独立工具。第 13 个 YuE 已验模拟服务及 FFmpeg 解码。旧 music 保留原任务与服务桥，visual-generation 由 ComfyUI 承接本机功能。16 项均有入口或替代说明，主聊天已验独立文档工具的授权、分段读取、OCR 和撤权。工作站内 B 站、抖音已验同名文件隔离和单入口撤权。独立 B 站和抖音已验模拟模型调用真实文档工坊。独立微信已验两种 AI 来源的可信私聊工具调用。工作站微信已验本人私聊文档查读和单独撤权。三个独立应用和工作站四入口已接媒体理解的项目读取与服务授权、登记声线、RVC、YuE 和外部工具。其他已出包项的宿主授权和真实服务仍需分项验收
| P6 | 新手可按说明独立安装、移动、组合、升级和回滚 | 依阶段 5、6 输出 Windows 分包、兼容表和校验值，检查缺件、数据保留与干净环境。未经授权不发布 | 同一版本 17 个 ZIP 已跨盘解压，已验工具发现与媒体理解手动升降版。助手已接入新装、单项补装、检查、同批目录复制和程序切换。已验工具更新回退和模拟中断，原位登记和停用已接发现与独立项目任务控制。已接本机任务检查、版本依赖与恢复冲突检查，已验离线自检和模拟失败恢复，新增目录状态和配置引导。外部服务队列和干净系统待验 |
| P7 | 补齐所有遗留验收 | 回查 1.8b、1.9c、2.1c、2.1d、2.2 等未验项，补工作站复制移动、隔离执行等，按十项目标及 6.2 全面复核 | 进行中，已接工作站同一 projects 根内的文件和目录复制、移动、重命名。已接主聊天临时项目副本隔离运行和分页读输出。已接搬迁后的登记恢复。已接更新前本机任务核对、更新后自检与失败恢复，三个工作台均已接按账号及会话限定的项目工具，以及按文件和目录分别授权的整理、回收和恢复，微信连接模式已接手动摘要、索引重建、记忆修复、授权跨会话查询、附件查阅、定时文字管理、附件转发、每日计划、定时 AI 执行、待核对回执筛选和暂停 Agent 后即时查单。抖音已接两端投稿互斥，已接工作站项目复制分段续传、进度查询和撤权后暂存定位、运行中撤权与旧运行副本清理。工作站微信已接会话项目独立工具、本人账号只读、源码查读与开发副本。创作者旧互动记录已接只读快照和 B 站确认前预览。两端独立工作台可查看待核对明细并定位原评论，原工作站回合账本已迁入共享库并支持按日翻页，已迁出调度和重试、抖音作品索引和分页，独立抖音可按页暂停及续读。两端 B 站共用互动请求和回执核对。独立 B 站可核对空间清理记录，独立抖音可核对待确认的评论互动并保存备注。原工作站按账号记录 B 站自动扫描位置。B 站两端共用完整楼层核对、回复筛选与互动提交参数，独立端支持只刷新当前楼层和手动指定视频楼中楼回复，已接本人动态浏览、单条互动、识图、批量生成草稿、逐条审核、草稿定位和本机动态只读工具。B 站和抖音从执行回合可定位原评论。两端共用登录核验，工作站支持旧登录补全和换号后重读作品。两端共用作品归属与列表归集，独立端可暂停并续读作品。三款工作台可重复双击唤起原窗口，工作站已接入窗口切换。微信原生工作进程和单次操作共用同账号执行锁，工作站已支持按批次只读查阅换端前的投递 |

每轮以能实际演示的下一步为先。遇到不影响本次交付的优化或边界情况，在对应原条目记下待办后接续主线。若受真实账号、付费调用、部署或发行授权限制，记录缺少的证据并继续可执行的下一项。未经验证的场景不勾选，不以提交次数估计完成度。

### 持续目标如何读取和回写

1. 每轮在上述开发分支读取当前进度、交付优先级、十项目标、六阶段索引、实施记录和当前交付涉及的章节。检查工作树、远端历史及相关文件的实际变化。主目录的旧版本、聊天摘要和上轮结论不能代替本轮核验。
2. 逐项对照完成标志，检查实际实现、测试范围、构建清单及运行结果。待实施、进行中、待验证、已验证、受阻分开记录。已有基础也要写明未覆盖部分。证据失效或出现回归时，撤回相应勾选并说明原因。不要按提交数或勾选数估算整体完成度。
3. 先核对当前交付能否实际使用，再按 P0 至 P7 选取下一项。阶段编号不作为阻塞顺序。遇到等待授权或外部依赖的事项，记录具体原因和解除条件，先做其他可执行项。无实质变化时不为刷新日期单独提交。
4. 有实质变化时，在同一份文档更新当前起点、阶段状态、目标状态及对应明细。实施记录写明日期、工作项、改动、验证方法、观察结果、证据位置、未验证范围及后续动作。工具按包分别记录独立与接入结果，应用分别记录独立及连接模式结果。避免提交任何私有运行数据。
5. 依照仓库规则验证并提交，推送后核对远端 SHA。用 Git 历史定位与本文同批提交的代码，在对话中报告真实远端结果。区分开发分支、默认分支、正式运行版和公开发行。阶段验收前复查关联目标，最终按十项目标及全部验收场景逐项复核。

## 实施记录

- 2026-12-13，Windows 构建选择已拆分，见 `ec7f8d77` 和[构建参数](../windows-release-layout.md)。三个新目录实测通过发行及迁移清单校验。基础包为 0 个应用、0 个工具。单选微信只带 1 份应用源码。单选项目开发只带 1 个工具，已准备包内 Python。三者都是工作站构建组合，工作台与工具的脱离主体运行仍待验收。
- 2026-12-13，`90dd252a` · [基础包冷启动验证](../../scripts/test_windows_base_station.py)。基础包服务在独立临时目录、随机本机端口启动两次，通过真实 HTTP 验证身份、家目录、日记文件和未配置模型时的原文保留。复现命令为 `python -B scripts/test_windows_base_station.py --package <基础包目录>`。聊天引擎另用模拟模型验证真实历史组装和幂等。未验证新机器图形界面、付费模型回复或真实平台。
- 2026-12-13，`c916575e` · [目录冲突与兼容性测试](../../internal/station/catalog_path_test.go)、[外部工具生命周期](../../internal/station/local_drop_in_tool_test.go)。已为应用目录和项目工具接口增加 `catalog_state`。源码与安装副本、兼容声明与运行状态分开报告。同一 ID 重复时跳过自动登记，手动解析也拒绝选取，Agent 状态与工作站接口返回冲突 ID。旧布局新建外部工具配置归入工具目录，已有旧配置仍可读取。用本轮独立准备的 Windows Python 在临时目录验证外部示例工具发现、配置、启停与升级。
- 2026-12-13，1.4a · [清单生成与依赖规则](../../scripts/windows_component_catalog.py)、[更新逻辑](../../scripts/update_windows_release.py)、[检查器测试](../../scripts/test_check_portable_release.py)。在 scripts 目录运行 `python -B -X utf8 -m unittest test_check_portable_release test_update_windows_release`，27 项通过。合成样本覆盖缺件、版本冲突、循环、错误架构、重复 ID、未登记入口、接口版本与二进制的绑定，以及包内 Python 的更新和回滚。离线复查旧构建，基础包 0 应用 0 工具，单选微信为源码且旧接口版本未知，单选项目开发为宿主适配器，包内 Python 3.13.13 索引通过。原始源码中 3 个应用、17 个工具可解析，10 个 Python 源码包缺构建期运行时，旧 speech 四项能力均为待迁移。独立 EXE 分类只用合成文件头检验，尚无真实独立任务证据。首次组合构建因工作树未提交且程序未带 Git 标记停在版本核验，复查见下一条。
- 2026-12-13，`d47e8bf9` · 在干净工作树以 `-LocalStation -WithBilibiliApp -WithProjectDevelopment` 和全新输出目录构建，发行、迁移清单检查均通过。宿主接入接口 0.1.0 符合 B 站 0.9.2 声明，B 站仍为源码，项目开发 0.2.5 仍为宿主适配器。在旧基础包临时副本上用更新脚本的 `payload`、`Replacement` 和清单生成函数替换 134 项，核对更新清单与新构建逐字段相同，保留测试数据。回滚后 13 个原文件的路径和摘要均与操作前相同。仅验证程序文件及清单事务，未运行正式更新、重启登录或真实业务。
- 2026-12-13，1.4b · [原生发现验收](../../scripts/test_windows_workbench_discovery.py)在开发树运行 `python -B -X utf8 scripts/test_windows_workbench_discovery.py --package <带项目开发工具的工作站构建目录>`。只复制项目开发的索引文件和包内环境。分别编译 B 站、抖音、微信三个发现入口，在临时目录清空子进程 PATH，不启动工作站或 Python，读到移动并改名后的项目开发包、三项能力和包内 Python 3.13.13，与构建清单一致。另用 B 站入口验证同级目录自动发现、重复 ID、损坏运行时、坏包隔离及目录联接拒绝。独立 EXE 分类使用带真实 PE 的合成声明，未执行工具。`go test ./internal/pluginhost ./cmd/application-workbench` 和 `go vet ./...` 通过。文件符号链接测试因当前账号缺创建权限跳过，目录联接已实测。前端接入、平台行为、实际授权与业务调用留待后续。
- 2026-12-13，1.5 · [本机任务协议](../../internal/tooltask/task.go)、[账本](../../internal/pluginhost/jobs.go)、[项目开发原生入口](../../cmd/project-tool/main_windows.go)、[工作台接入](../../cmd/application-workbench/project_windows.go)。在原有 SQLite 账本增加独立的组件任务命名空间。请求绑定来源、资源授权版本、操作、参数、程序及配置。重复请求先查原任务，确认停下后才返回已取消，结果不明时不自动重放。协议示例及恢复边界见[本机任务协议 v1](../windows-release-layout.md#本机任务协议-v1)。
- 2026-12-13，1.5 验收 · [可复现脚本](../../scripts/test_windows_component_tasks.py)运行 `python -B -X utf8 scripts/test_windows_component_tasks.py --package <含项目开发的 Windows 构建目录>`。新编译的 Tool.exe 在临时目录内直接处理二进制样例，随后给原适配器副本加临时组合清单，通过 B 站原生工作台调用同一程序。偏移 11、范围 3,200,007 字节，首段 2,100,011 字节，续办段 1,099,996 字节。独立入口和工作台回执、实际字节摘要一致。跨进程复用、并发同 ID、不同参数冲突、来源隔离、未批准程序拒绝、拒绝旧版本续办均通过。Go 相关包测试含合成取消、撤权、进度倒退、错误摘要及旧插件调用回归，`go vet ./...` 通过。未跑全仓 Go 测试。调用方标签仅用于本机分区，尚未接入工作站 Agent 或平台账号授权。只验证文件摘要操作，其他工具的精度、批量等参数按各自操作继续接入。未发布或部署。
- 2026-12-13，1.6 · [构建入口](../../scripts/Build-Desktop.ps1)新增基础工作站、单应用和单工具目标。[原生预览构建](../../scripts/build_windows_component.py)按固定文件列表生成程序、组件清单、能力清单和说明。原生入口不进入旧 MCP 插件安装逻辑。[验收脚本](../../scripts/test_windows_component_tasks.py)已替换手工组合清单，通过真实构建入口独立生成项目开发及三款工作台。项目开发单包不含 Python，三款工作台单独列出空目录，移动后均可调用文件摘要并验证回执。程序审批、版本冲突及重复请求验证通过。工作台只声明本地工具发现，另列需项目开发工具的委派操作。未进行平台操作。构建、目录、清单及更新 Python 测试共 50 项，49 项通过，1 项因符号链接环境限制跳过。相关 Go 包测试及全仓 `go vet ./...` 通过。基础包单独复查见下条。
- 2026-12-13，`1bed0b86` · 从干净工作树按[五个构建命令](../windows-release-layout.md#单独构建一个组件)在全新目录生成五份 Windows x64 产物。基础包 0 应用、0 工具，通过发行及迁移清单校验，`test_windows_base_station.py` 隔离启动两次并回读身份、家目录及离线草稿。四份原生预览均为 0.1.0，每份 4 个文件，检查器核对源码提交一致且无未提交变更，组合无依赖警告。直接工具及三款工作台分别处理同一份 31 字节合成文件，四份完成回执的 SHA-256 与独立计算一致。仅证明本机命令行预览构建、发现与摘要调用。正式安装、工作站内原生接入、平台业务、干净新机器、ZIP 和 Release 下载未验证。

- 2026-12-13，1.7 · [目录与授权预检](../../internal/station/component_status.go)、[外部工具登记](../../internal/station/local_tool_directory_sync.go)、[操作说明](../guide/public-tool-lifecycle.md)。目录校验只报告独立包自己的命令。宿主安装版本、运行协议、工作空间及工具授权、配置依赖、已声明和待迁移能力分别返回。预检通过仍需逐次核对请求和结果。工作站内置清单固定的适配器沿用原登记规则。外部适配器由自动安装、重载改为主人根据清单摘要确认，换包后保持停用。独立预览不走宿主安装。
- 2026-12-13，1.7 验收 · [Windows 接口测试](../../internal/station/component_status_windows_test.go)以 `AHS_NATIVE_PREVIEW_ROOT` 指向 1.6 的四份 `1bed0b86` 预览。空目录、移动、缺程序、同 ID 重复、原安装摘要与权限保留、源码安装拒绝、缺依赖、暂停授权和语音待迁移均通过。[旧工具生命周期](../../internal/station/local_drop_in_tool_test.go)在临时 Windows Python 环境中验证启停、配置保留、旧摘要及忙时拒绝更新。[进程与界面测试](../../scripts/test_windows_component_availability.py)用 `--previews <四包上级目录> --ui` 构建当前服务，缺微信和项目开发 EXE 时可启动并识别 B 站、抖音，补齐重启后平台登记仍为空。Edge 无头浏览器中三款应用均未接入，未列平台操作，项目开发仅显示摘要。外部示例经点击授权才安装，随后仍停用。相关 station 测试、pluginhost、pluginruntime、stationui、Node 语法检查及全仓 Go vet 通过。未跑全仓 Go 测试。未验证正式桌面启动器、干净机器、工作站调起原生程序、真实模型或平台业务，未部署或发布。

- 2026-12-13，1.8 接口 · 以干净的 `7bbb1a38` 构建基础包，应用与工具均为 0，发行和迁移清单检查通过。核对发现正式桌面进程仍在运行，默认控制事件跨目录共用。桌面验收采用独立事件名、随机端口和临时副本，避免向正式进程发命令。为基础包接入本机 OpenAI 兼容服务，新增[回环地址检查](../../internal/deepseek/loopback_test.go)和[切换地址不沿用密钥测试](../../internal/station/local_model_endpoint_test.go)。仅本机兼容服务可使用指定回环 IP 和端口的 HTTP，远程仍需 HTTPS。DeepSeek 客户端、工作站页面包、模型与记忆相关 Go 测试及全仓 vet 通过。未使用真实服务密钥。桌面、重启和实际聊天待后续验收。

- 2026-12-13，1.8a · `44e3a6d0` 干净构建的 Windows x64 基础包通过清单检查。首次桌面实测暴露出回归，`memory_search` 找到原文后，聊天引擎因缺少授权标记将结果作废。已在[本机记忆结果](../../internal/station/local_memory_result.go)绑定当前主人、会话、授权版本及数据版本，保留模型调用前的原有重验。[测试](../../internal/station/local_memory_result_test.go)核对当前会话搜索、原文读取、错主人、跨应用会话和旧授权拒绝。空包页面提示应用和工具的放置目录，未登记且未安装的缺失应用不再显示工作台入口。
- 2026-12-13，1.8a 验收 · [脚本](../../scripts/test_windows_base_desktop.py)搭配[桌面测试入口](../../desktop/windows/BaseStationSmoke.cs)。以 `python -B -X utf8 scripts/test_windows_base_desktop.py --package <零组件基础包>` 复现。开发机 Windows、.NET Framework 与已装 WebView2，临时中文空格路径，独立事件名与端口，仅复制允许的程序文件，子进程 PATH 仅含 System32。将 `44e3a6d0` 基础包的服务替换为本批源码编译的服务并重新生成清单后，桌面窗口在屏幕外完成首次准备家目录、通过设置页保存合成模型、发送及显示回复、查看空目录提示、退出、重启、加载历史、发送追问、成功检索及读取同一事件，工作区文件保留，两次退出后相应端口均已释放。四次模型请求由本机固定响应服务处理，原文查读走真实工具，未验证自主推理或长期记忆提炼。测试入口调用实际程序集的路径解析、部署加载、主窗口及服务控制器，跳过普通单实例入口。未跑全仓 Go 测试，相关 station、stationui、JS 语法及全仓 vet 通过。正式进程未更换。

- 2026-12-13，`a3c2e269` · 从干净工作树通过 `Build-Desktop.ps1 -Target BaseStation` 新建完整零组件基础包，发行和迁移清单均通过。工作站服务 SHA-256 与修复验证副本一致，新编译的桌面程序及服务一起通过上述 1.8a 桌面验收。正式工作站及服务进程的启动时间均未变化。此结果不涵盖 1.8b。

- 2026-12-13，1.9a · [B 站应用模块](../../internal/workbench/bilibili)与[工作站兼容层](../../internal/station/local_creator_browse.go)共用筛选、点赞状态、排序、分页和楼内回复。工作站只允许当前账号从已同步的本人作品导出评论快照。程序 `Bilibili.exe --comments --input <文件>` 仅读主人指定的本机普通文件，支持 `--sort`、`--page`、`--page-size`、`--root`。保留昵称与正文，排除会话、图片及草稿，不合并单独刷新楼层的增量。见[用法](../windows-release-layout.md#b-站离线评论)。[挂载测试](../../internal/station/local_creator_mount_test.go)验证无应用、仅 B 站、仅抖音和两者均登记时的路由。缺失时 GET 返回 404，POST 返回 405，已登记但未登录管理端返回 401。`go list -deps` 证实普通独立入口不依赖 B 站模块，带 `workbench_bilibili` 标签时不依赖工作站和旧适配器。基础服务仍编入三平台旧适配器及评论模块。
- 2026-12-13，1.9a 验收 · [缓存测试](../../internal/station/local_creator_browse_test.go)用合成接口写入 SQLite，重开读取、导出、解析楼中楼和拒绝错账号、未登记作品、同步模式均通过。[Windows 四包测试](../../scripts/test_windows_component_tasks.py)从开发源码构建，在空 PATH 下验证 B 站离线操作、另两应用拒绝该命令及四方文件摘要。首次并发测试暴露 SQLite 恢复与抢占任务时的锁冲突，已在[账本](../../internal/pluginhost/store.go)按连接先设等待时间，写事务先取得写入权再读版本。隔离诊断 24 组和四包测试 8 组双进程同号提交均只有一个执行者。[界面测试](../../scripts/test_windows_component_availability.py)用新版 B 站配旧三包，缺件及恢复后预览未获授权，Edge 仅 B 站展示离线评论。另由 Edge 加载真实页面和模拟接口核对导出请求、下载名称和 JSON。相关 Go 测试、全仓 vet、带标签入口 vet、两份 JS 语法和 6 项构建测试通过。未跑全仓 Go 测试，未验证正式 WebView2 下载、在线平台、真实账号或真实 AI。开发预览不作为发行包，未部署或发布。

- 2026-12-13，1.9b · [应用访问判断](../../internal/station/local_application_access.go)、[工具清单与结果重验](../../internal/station/local_tools.go)、[应用目录](../../internal/station/local_app_install.go)和[页面](../../internal/stationui/static/local-home.js)区分运行登记、工作台管理入口、账号和具体授权。空包保留本机私人草稿，不列平台提交参数。已挂载的管理入口可恢复暂停或撤下的应用。未挂载时，直接路径和首页工作台参数均不能打开创作者界面。主人仍可查看历史及管理角色。新工作台对话、应用草稿和创作请求会检查应用状态，角色或应用开关在生成中变化时拒绝旧结果。工作台对话的应用目录、观察、记忆、互动和发布任务按本应用筛选，任务编号不能绕开范围。微信多账号按连接过滤暂停账号的通讯录和群免打扰授权。
- 2026-12-13，1.9b 验收 · [应用测试](../../internal/station/local_application_access_test.go)与[草稿隔离](../../internal/station/local_creator_publication_test.go)覆盖空包、单应用、两应用、抖音通知撤权、暂停、撤下、旧工具、跨应用任务号和生成中暂停。合成微信连接验证单独暂停与恢复，既有通讯录和群管理模拟测试通过。`python -B -X utf8 scripts/test_windows_component_availability.py --previews <四包上级目录> --ui` 在隔离 Windows 服务上验证预览缺件与修复、运行中放入 B 站源码、重启后只登记 B 站、暂停后仅保留管理入口。Edge 验证两个页面及直接 URL。`internal/apphost`、`internal/stationui`、相关 station 测试、`go vet ./...`、`node --check internal/stationui/static/local-home.js` 通过。未跑全仓 Go 测试。使用合成数据、模拟模型和临时目录，未接入真实账号、调用付费模型、部署或发布。平台操作仍需各自账号授权，登记和开关不保证在线可用。应用私有文件、进程和模型权限分别在阶段 2、4 验收。

- 2026-12-13，2.1a · [本机目录授权](../../internal/station/local_directory.go)、[目录分页](../../internal/agenthost/directory.go)、[工具调度](../../internal/station/local_tools.go)和[文件执行](../../internal/station/local_workspace_tools.go)。本机聊天调用 `server_status`，默认每页 32 项，可传正整数 `limit` 和上次的 `next_cursor` 作为 `cursor`。返回 `authorization_version`、`directories`、`offset`、`limit`、`total`。每项给出 ID、路径、来源、操作和可选父项。现有六项为一个授权根及其项目、自制工具、成品、模板、临时目录，子项继承根的权限。保留原 `roots` 和 `capabilities`。主聊天使用原家目录。B 站、抖音创作者聊天分别使用 `home/Workbenches/bilibili` 与 `home/Workbenches/douyin`。主人主聊天仍可管理这两个子目录。没有迁移或删除历史文件。
- 2026-12-13，2.1a 验收 · [本机测试](../../internal/station/local_directory_test.go)通过本机工具调度验证续页、显式大页、越界、只读续办、旧授权、关闭再开启、重启、授权文件损坏保留、两个工作台同名文件独立读写和跨应用拒绝。文件写入与本服务的授权保存互斥。工具授权版本变化会使本轮的目录访问失效，已读取结果在生成前重验。未保存过设置时沿用原四项开启的默认值，已修正页面说明。文件关闭时禁止新进程写入家目录。主聊天的执行标志要求进程授权、可写和运行器文件存在，运行成功仍需查回执。旧进程按主人共享，工作台暂不提供该进程工具。[Windows 联接测试](../../internal/agenthost/directory_windows_test.go)实测根的祖先为联接时拒绝列出与写入。`internal/agenthost`、`internal/workspacefs`、`internal/stationui`、相关 station 测试、全仓 Go vet 与 local-home.js 语法检查通过。用合成数据、临时目录和模拟模型，未跑全仓 Go 测试。未验证真实模型选用目录工具、运行中进程撤权、图形设置交互、平台账号及专用媒体工具的隔离，未部署或发布。

- 2026-12-13，2.1b 微信兼容管理端 · [项目开发 MCP 适配器 0.2.6](../../plugins/project-development/README.md)和[目录查询](../../internal/admin/project_directory.go)共用本机目录分页格式。通过已核验的工具声明、当前账号、会话、请求者、授权和配置版本确定有效范围。按次选择当前会话、账号全局或已绑定主人私聊的持久家目录。外部只读目录不允许覆盖受管工作区、控制目录和进程暂存区。公共项目索引不再返回账号私有根。适配器更新需配套宿主，独立 Tool.exe 仍仅支持文件摘要。
- 2026-12-13，2.1b 修复 · [合成群会话回归](../../internal/admin/project_directory_test.go)在修改前复现普通成员可用 server_write、server_edit 改动公共项目，亦可用 project_create 创建共享目录与登记。[挂载逻辑](../../internal/admin/managed_workspace.go)已消除公共项目同时列入可写和只读的冲突，[共享项目创建](../../internal/admin/project_create.go)另查当前会话主人身份。复测三条路径均拒绝，原文件保留，主人仍可写，成员可读公共项目并创建自己的会话项目。另验跨账号、跨会话、全局与家目录切换、只读模式、外部项目搜索、撤销登记、页大小、过期续页拒绝及私有父目录排除。
- 2026-12-13，2.1b 隔离验收 · 将 `WECHAT_PLUGIN_TEST_PYTHON` 指向旧组合构建 `d47e8bf9` 包内 `env/windows-python-cli/python.exe`，运行 `go test ./internal/admin -run '^TestProjectDirectoryWindowsProcess$' -count=1 -v`。[实测](../../internal/admin/project_directory_windows_test.go)在临时目录安装本批 0.2.6 包，用真实 MCP 进程、Windows 隔离执行器和合成普通成员查两页授权、写入并启动脚本、查询进程和读取输出文件。公共项目和外部登记项目的测试文件均可读，创建文件均被拒绝，自己的会话目录可写。相关 admin 测试、station 组件检查、全仓 Go vet、项目开发包 7 项 Python 测试通过。未跑全仓 Go 测试，未验在途进程撤权及历史进程回执隔离，未接入真实模型、微信账号或原生微信工作线程，未替换正式运行版或发行。
- 2026-12-13，2.1b 原生微信 · [账号设置](../../internal/stationui/static/local-home.js)与[工作线程策略](../../internal/station/station_wechat_worker.go)增加默认关闭的项目读取、项目写入和账号范围读取。先允许回复再允许读，写入与账号读取分别依赖本会话读取。变更会暂停已启用的工作线程。仅当前已绑定的微信本人直接发起、来源可核对且晚于授权的消息可用。群内回复对群成员可见。工作区位于工作目录下的 `WeChat Projects/<账号摘要>/conversations/<会话摘要>`，按本机身份、主人、连接与账号区分，独立于主聊天家目录。获准的本人私聊可用 `global=true` 只读同账号全部会话的项目文件。
- 2026-12-13，2.1b 原生微信 · [两端共用包校验](../../internal/projectplugin/catalog.go)。[原生适配器](../../internal/station/station_wechat_project.go)按真实工具能力和每次授权筛选 `server_status/list/read/search/write/edit`，校验原始请求、宿主执行结果和私有回执。写入按消息与请求去重，文件结果跳过通用重试缓存，生成与待发回复复核授权。未开放进程、主聊天家目录、未授权的跨会话文件和应用私有配置。
- 2026-12-13，2.1b 验收 · [账号策略合成测试](../../internal/station/station_wechat_worker_test.go)更新为本机会话登录，验证分级授权、父权限撤销和隔离。[TestWechatProjectInstalledWorkspace](../../internal/station/station_wechat_project_windows_test.go)以 `AHS_LOCAL_PROJECT_TOOL_CATALOG` 指向源码 plugins，`AHS_LOCAL_PROJECT_TOOL_RUNTIME_ROOT` 指向 d47e8bf9 旧组合包的 env。经临时工作站 API 启用项目开发 0.2.6，真实 Windows 隔离进程完成两页目录查询、新建、重复写入回执复用、读取、摘要编辑、列举与搜索。验证非本人、伪造时间、跨连接、跨会话、账号写入、旧游标拒绝，以及解绑、暂停、文件开关和工具停用后的回执失效。兼容管理端 TestProjectDirectoryWindowsProcess、相关 station、bot、companion、apphost、agenthost、stationui 测试、全仓 Go vet 和修改的 JavaScript 语法检查通过。未跑全仓 Go 测试，未实测页面交互、真实模型或微信平台收发，未部署或发布。

- 2026-12-13，2.1c 公共工具源码 · [工具详情页](../../internal/stationui/static/local-home.js)为主聊天、B 站与抖音分别提供关闭、只读安装包、读取并创建开发副本。默认关闭，要求家目录和文件权限。授权绑定安装清单摘要及启用版本，停用再启用或更新后需重新授权。[源码访问与复制](../../internal/station/local_tool_sources.go)通过 `server_status` 区分 `installed_tool` 与 `tool_checkout`，前者仅允许列举、读取、搜索及获准的 `project_checkout_plugin`，不允许直接写入或执行。使用返回的 `plugin_id` 和 `package_digest` 复制到当前工作区的 `projects/tool-sources/<工具 ID>-<摘要>`。副本可编辑，同版本复用并保留修改。收回源码权限会阻止新读取和复制，已复制的文件继续由工作区权限管理，主聊天依原权限可管理两个创作者子目录。工作台无进程执行权。
- 2026-12-13，2.1c 隔离验证 · [Windows 测试](../../internal/station/local_tool_sources_windows_test.go)运行 `go test ./internal/station -run '^TestLocalToolSource' -count=1 -v`，六项通过。临时安装源码树的项目开发 0.2.6，核对关闭、只读、可复制、原包内容不变、跨应用与未登记缓存拒绝、摘要不符、旧游标、停用再启用、重启查回副本及检查点、Windows 目录联接和复制途中撤权清理。合成模型经真实聊天调度查询目录、创建副本并读取入口。兼容管理端共用[清单文件复制](../../internal/packagecheckout/packagecheckout.go)。[旧群内创作测试](../../internal/admin/creative_workspace_test.go)原本要求普通成员创建共享项目，与 2.1b 的权限修复冲突，已改验共享写入拒绝、会话内创建与复制成功。保留该端原有会话复制权限，尚未接入本机分包授权。
- 2026-12-13，2.1c 界面验证 · [Edge 测试](../../scripts/test_windows_tool_sources.py)用 `python -B -X utf8 scripts/test_windows_tool_sources.py --runtime-root <旧组合构建的 env>` 运行。从本批源码编译临时服务，仅取 d47e8bf9 的 Windows Python 和宿主环境，独立端口与临时数据，安装并启用 example-echo，查验三处授权分别保存、刷新、失效和撤销。相关 station、admin、packagecheckout、workspacefs、agenthost、stationui 测试、全仓 Go vet 与 JS 语法检查通过。未跑全仓 Go 测试，未验真实模型自主选用、修改后副本进程运行、应用内工具、微信源码接入、正式部署或发行。

- 2026-12-13，2.1c 应用源码 · 在“应用工具 → 源码和开发副本”分别给主聊天和所属工作台授权，默认关闭。B 站、抖音可分别授权给本工作台，微信应用包只对获准的主聊天可见。[授权校验](../../internal/station/local_app_sources.go)核对主人、运行登记、启用状态、版本及包摘要。`server_status` 返回 `application_package`、`application_adapter` 和能力声明位置。[只读入口](../../internal/agenthost/host.go)按清单限制列举、查读、搜索及续查。登录状态、平台操作权限和程序替换独立管理。
- 2026-12-13，2.1c 应用开发副本 · [复制工具](../../internal/station/local_tool_sources.go)接收 `project_checkout_app(app_id, package_digest)`，校验清单、逐文件摘要及发布时授权。当前工作区的 `projects/app-sources/<应用 ID>-<摘要>` 可以编辑并重开。主人从应用中心安装的 `Connected Apps/<应用 ID>` 仍单独列出，保留已有修改。收回读取授权后不再开放原包，已复制文件依旧受工作区权限控制。应用副本只含源码清单和声明，不含微信原生运行环境。
- 2026-12-13，2.1c 隔离验证 · [五项 Windows 测试](../../internal/station/local_app_sources_windows_test.go)用 `go test ./internal/station -run '^TestApplicationSource' -count=1` 覆盖三款应用包、合成登记、跨工作台拒绝、旧授权失效、复制途中暂停、篡改、目录联接及微信运行文件和缓存排除。[文件主机测试](../../internal/agenthost/package_read_test.go)验证分页、换授权与伪造续查路径。[Edge 测试](../../scripts/test_windows_tool_sources.py)在临时服务检查 B 站主聊天只读与工作台可复制分别保存、刷新、撤销。相关 station、admin、agenthost、packagecheckout、workspacefs、stationui 和 connected-apps 测试、全仓 Go vet、JS 语法通过。未跑全仓 Go 测试，未验证真实账号、模型、平台业务、部署或发行。
- 2026-12-13，微信回归说明 · 合成测试 `TestLocalWechatWorkersIsolatePauseRevokeAndRestore` 首轮群聊断言失败。单独复测通过，旧消息与新规则仅相隔约 0.5 毫秒。首次时间戳未留存，原因未证实。[测试](../../internal/station/station_wechat_worker_test.go)已等待系统时间推进，并断言旧消息在会话授权后、群规则生效前，保留原有模型输入检查。修改后单项复测通过。未改变实际群聊授权判断或向真实用户发送消息。

- 2026-12-13，2.1c 微信原生 · 在[公共工具详情](../../internal/stationui/static/local-home.js)按微信账号和会话选关闭、只读或可复制，需先绑定本人、授权回复和会话项目读取。复制另需会话写入。[授权](../../internal/station/station_wechat_sources.go)绑定当前本人、会话权限时间、工具摘要和版本。服务端记录授权时间，旧消息不能使用新授权。仅绑定本人直接发起，群内回复对全群可见。`server_status` 区分只读 `installed_tool` 与本会话 `projects/tool-sources` 下的 `tool_checkout`。`global=true` 只读账号项目文件，不开放原包。主聊天的应用包和工具源码授权不共享到微信。
- 2026-12-13，2.1c 原生入口验收 · 沿用 2.1b 的 Windows 隔离环境，运行[原生微信项目测试](../../internal/station/station_wechat_project_windows_test.go) `go test ./internal/station -run '^TestWechatProject(Sources|InstalledWorkspace)$' -count=1`。合成账号与消息经实际项目开发 0.2.6 进程查目录和读源码，宿主按摘要创建副本。验证旧消息、跨连接、跨会话、群内其他成员、只读群、错误摘要、写原包、在途撤权、重开保留修改、解绑版本变化和待发回复授权。[Edge 测试](../../scripts/test_windows_tool_sources.py)模拟微信候选列表验证选项差异，实际临时服务拒绝未绑定候选。另验公共工具和应用复制、stationui、JS 语法及全仓 Go vet。未连接真实账号、模型或外发，未跑全仓 Go 测试，未部署或发行。

- 2026-12-13，2.1c 微信兼容管理端 · [目录与源码](../../internal/admin/project_sources.go)沿用该端原有创作授权，独立于本机及原生微信逐包开关。拥有项目创建权的指定主人私聊可在默认会话查读已启用、校验通过的 `installed_tool` 清单文件。该入口不把安装包加到进程挂载，也不向群、`global` 或 `fish_home` 开放。授权的群内创作仍可用 [project_checkout_plugin](../../internal/admin/project_checkout_plugin.go) 在当前会话 `tool-sources` 下创建或重开 `tool_checkout`，群成员共享同一会话副本。可传 `package_digest` 指定版本，旧调用省略时取当前安装版。创建、重开和比对核对授权与版本，停用后已复制文件仍由会话管理。原包越界写入在记录操作前拒绝。
- 2026-12-13，兼容端验收 · 使用 2.1b 的 `WECHAT_PLUGIN_TEST_PYTHON`，运行 `go test ./internal/admin -run '^Test(ProjectSource|ProjectDirectory|ProjectCheckoutPlugin|ProjectReviewPlugin|ProjectPlugin|GroupCreationUsesFishWorkspaceWithoutOwnerIdentity|WindowsProjectSource|LiveProjectPluginIsolatedRuntimeWithSyntheticWorkspace)' -count=1` 所列用例（分批）。[源码用例](../../internal/admin/project_sources_test.go)覆盖主人、其他账号、群与私聊隔离、摘要不符、工具停用再启用、旧授权及续页拒绝、保留副本。[群创作](../../internal/admin/creative_workspace_test.go)验证有效任务可复制、未知或取消任务被拒。[Windows 隔离进程](../../internal/admin/project_plugin_test.go)实测读取清单、拒绝写原包及原有项目文件与进程操作。系统缺少符号链接创建权限，该项跳过，另用[Windows 目录联接](../../internal/admin/managed_directory_windows_test.go)实测拒绝列举副本和复制到外部。相关用例及全仓 Go vet 通过。停用测试在读取授权建立后、结果核验前切换状态，未模拟旧端复制最后一次检查与文件改名之间的竞争。未跑全仓 Go 测试，未使用真实微信或模型，未部署、发布或验收真实下载。

- 2026-12-13，2.1c ComfyUI 资源 · 从开发分支 `124a93a2` 接续。[目录查询](../../internal/station/local_comfy_resources.go)在文件和媒体同时获准时返回 `server_status.comfyui`，也可用 `project_comfy_files(action=roots)` 查询。目录名供专用接口使用，不授予进程挂载权。按工作区、应用、授权版本、安装包和部署登记复核。模型分类与文件名可分页，读取仅给大小等元数据。共享工作流只读已登记图。个人图位于当前工作区 `templates/comfyui`，草稿可放 `Temp`，只接受图 JSON，已有文件修改要求完整摘要，登记时另验图与参数。模板安装与升级核对父目录，保留已编辑图。工作站直接请求只保存资源处理回执，不能重放旧文件内容。主聊天不能凭任务号查询或取消创作者会话任务。
- 2026-12-13，微信入口 · [原生微信公共调用](../../internal/station/local_public_comfy.go)及兼容端普通会话使用部署共享工作流和程序内置模板，内置图从打包内容读取，不合并主聊天的修改。兼容端查模型、读写文件、登记和代写工作流要求账号已绑定、主人私聊与有效授权，只读模式拒绝写入。去除按目录存在就将部署工作流和可执行节点挂为可写的行为。未增加节点安装授权。旧版微信请求只返回去重状态，避免重新提交或披露原模型回复。兼容端仍代用本机会话，跨微信会话的任务与附件隔离单列待验。
- 2026-12-13，Windows 隔离验收 · [工作站用例](../../internal/station/local_comfy_resources_windows_test.go)及 [微信兼容用例](../../internal/admin/station_comfy_resources_test.go)用临时目录、模拟服务和合成身份核对同名图隔离、错误摘要、模型内容不可读、真实目录联接拒绝、撤权与重放、原生公共模板、主人在群聊的权限和挂载。`go test ./internal/station -run '^Test(LocalComfy|DirectComfy|ComfyStarter|LocalDirectory|WechatComfy|PublicComfy|CompletedComfy)' -count=1` 和 `go test ./internal/admin -run '^Test(StationComfy|ComfyWorkflowGuide|ManagedWorkspaceRootsIgnoreBroadStoredHostRoots|ManagedAccountPairFilesMemoryTasksAndCapabilityProjection|ReferenceCorrectionCannotUseTextOnlyComfyWorkflow|CorrectedVideoRequiresExactUploadedMessageForComfyRun|GroupCreationUsesFishWorkspaceWithoutOwnerIdentity|ProjectDirectoryPageScopes)' -count=1` 对应范围通过，旧请求回执单测补测通过。`go vet ./...` 通过。未跑全仓 Go 测试、真实 ComfyUI 服务、真实模型或微信收发。没有更新正式安装或发布。

- 2026-12-13，2.1c 微信兼容任务隔离 · 从开发分支 `dc00a41f` 接续。[兼容端](../../internal/admin/station_comfy_scope.go)从宿主确认的微信账号、会话、发起人派生标识，模型不能自行传入。[工作站](../../internal/station/local_comfy_direct.go)把标识写入提交参数，检查最近任务、按编号查询、重试、取消、进度转成品与回执恢复。没有编号时对选中的同一任务完成登记。旧任务只接受当前有效任务中有成功 run 记录且工作站原请求属于旧版微信的编号。仅查过进度、纠错前记录和不明来源不能补授权。冲突不再转主聊天重新提交。新旧协议需配套更新，无可靠来源的历史任务需主人核实。
- 2026-12-13，2.1c 输入和附件 · [上传](../../internal/station/local_comfy_input.go)检查媒体授权、工具启用及部署。兼容端核对消息所属账号、会话或工作区文件，保留内置 mini 角色参考图，其他角色图库文件要求绑定主人私聊。参考图和视频按会话与文件摘要命名，提交前再次核实。成品按登记记录反查原任务，取回前和暂存前各验证一次，传输时核对字节数和摘要。暂存不自动发送。这里覆盖兼容端明确上传的参考文件和 ComfyUI 作业，未对第三方自定义节点的运行行为作隔离承诺。
- 2026-12-13，Windows 隔离验收 · [工作站测试](../../internal/station/local_comfy_scope_test.go)使用临时工作站、受保护的本机接口、合成 PNG、MP4 文件头及模拟后端。[兼容端测试](../../internal/admin/station_comfy_scope_test.go)使用两个合成账号、不同群和发起人，覆盖伪造字段、来源证明、撤权、下载中撤销与拒绝暂存。`go test ./internal/admin ./internal/station -run '^Test(.*Comfy.*|CorrectedVideoRequiresExactUploadedMessageForComfyRun|GroupCreationUsesFishWorkspaceWithoutOwnerIdentity)$' -count=1` 及 `go vet ./...` 通过。未启动真实 Windows ComfyUI、未连接微信发送、未调用真实模型，未跑全仓 Go 测试或部署正式版本。

- 2026-12-13，2.1c 工具状态 · 从 `e974babe` 接续。[工作站](../../internal/station/local_tool_lifecycle.go)和[微信兼容端](../../internal/admin/station_tools.go)共用 [Agent 字段清单](../../internal/pluginhost/agent_tool_status.go)。按工具查询可区分版本、摘要、声明能力、授权、依赖、独立预览、后端类型及配置状态。查询列表、详情、启停、修复和微信概览均不转交工作站完整设置。后端不传连接地址、凭据字段、模型路径或原始异常，声线、模型和个人图详情由各自专用授权入口负责。旧工作站即使返回完整设置，兼容客户端也按字段清单接收。工具状态查询不再自动安装目录包或在主聊天写入个人模板。目录同步仍由启动、初始化和主人打开工具目录触发。
- 2026-12-13，Windows 验收 · [工作站测试](../../internal/station/local_agent_status_test.go)检查 Agent 查询前后个人登记文件均不存在、主人页面仍能使用模板和后端字段过滤。[兼容测试](../../internal/admin/station_tool_projection_test.go)用模拟旧服务覆盖概览、详情、修复和敏感字段。`AHS_NATIVE_PREVIEW_ROOT` 指向 `1bed0b86` 的四个独立预览，`AHS_LOCAL_PROJECT_TOOL_RUNTIME_ROOT` 指向 `d47e8bf9` 组合包的 env。运行 `go test ./internal/station ./internal/admin -run '^Test(AgentToolStatus.*|ExtractedToolPackageLifecycle|NativeComponentCatalog|StationToolLegacySettingsStayPrivate)$' -count=1 -v`，五项通过。含真实 Windows 外部回显工具启用、启动、停止与回执检查，独立项目工具的摘要能力仍可查。组件、工具修复、应用源码、ComfyUI 相关定向回归及 `go vet ./...` 通过。未验证真实远程模型、微信线上业务和各专用声线接口，未跑全仓 Go 测试、未部署或发布。

- 2026-12-13，2.1c 本机音频 · 从 `db430464` 接续。[音频授权](../../internal/station/local_audio_access.go)核对当前媒体开关、授权版本、家目录、应用和原会话。工具调用返回以及生成回复前复核启用版本、声线或模型目录和涉及的成品来源。主聊天、B 站、抖音之间不能凭任务号互查、取消或恢复。撤销媒体权限后，同一入口的新请求仍能按原编号取消，回执不带成品。三种本机会话中，只有主聊天可使用没有会话来源的手动登记成品。工作站为微信代查声线的只读入口也会复核来源。
- 2026-12-13，2.1c 任务与成品 · [TTS](../../internal/station/local_tts_tool.go)在调用后端及登记结果前后复核授权。[RVC](../../internal/station/local_rvc_tool.go)按实际创作者会话定位原请求，换声结果须待任务提交成功才能取用。[audio.cpp](../../internal/station/local_audio_cpp_tool.go)记录请求来源，不保存合成正文。原检查点和任务库重复命中均只读原记录，旧记录缺少来源时仅接受能够从已提交成品验证的回执，否则返回待核对。转写前后复核输入成品。项目成品输入和发布均检查上游来源所属会话。
- 2026-12-13，Windows 验收 · [新增测试](../../internal/station/local_audio_access_test.go)和[微信代查测试](../../internal/station/local_tts_integration_test.go)用隔离工作站、合成 WAV 与模拟后端，覆盖撤权重授、迟到结果、跨工作台任务号、成品转写、TTS 接 RVC、重复恢复和工具停用。`go test ./internal/station -run '^Test(LocalAudio|LocalSpeech|LocalRVCConversion|LocalRVCRecovers|LocalTaskFollowupCollects|LocalProjectArtifact|LocalArtifact|PublicToolFactory|MergeStationToolAccess|WechatPublicToolsFollow|WechatAudioCpp|WechatSpeech|PublicSpeech|LocalDirectory|LocalTTSInfo|LocalComfyRegisterIsCallable|WechatExternalCatalog)' -count=1` 中 31 项通过，1 项空检查点模拟不完整。改为保留来源检查、单独提供空检查点后，以 `-run '^Test(LocalAudioCppReplayAndScope|ArtifactNotificationSources|UnknownNoticeRead|ProjectArtifactRetains|DirectComfyCreator)'` 复验该项及成品来源等共 6 项通过。两批共 37 个不同的顶层用例通过，`go vet ./...` 通过。最初单工具组合包缺 audio.cpp，核对已安装包清单与源码摘要一致后，使用其 publictools 与 env 作为只读测试输入。未验证历史版本实物迁移、真实模型、微信服务端或独立 AI。未跑全仓 Go 测试、部署或发行。

- 2026-12-13，2.1c 原生微信音频 · 从 `361f244a` 接续。[应用授权和结果复核](../../internal/station/station_wechat_audio_access.go)把账号、会话、发起人和相应授权时间与工作站身份、工具授权版本、安装配置和登记资源绑定。[语音](../../internal/station/station_wechat_speech.go)、[换声](../../internal/station/station_wechat_rvc.go)、[转写](../../internal/station/station_wechat_audio_cpp_transcribe.go)和[回复附件](../../internal/station/station_wechat_attachment_reply.go)在调用、读取已存结果、生成回复或交付对应环节复核。RVC 保存输入成品引用，未能核实原件的任务不恢复。旧回执缺少授权证明、工具停用、授权版本变化后均不从缓存交付。当前使用工作站统一授权版本，修改其他工具授权也可能使先前的微信音频回执失效。已保存文件保留。
- 2026-12-13，2.1c 音频工坊 · [本机工具](../../internal/station/local_audio_tool.go)和[微信工作台](../../internal/station/station_wechat_audio_prepare.go)均核实当前媒体权限、安装配置和输入。微信在暂存及提交前再次核对本条或引用的 WAV 来源。本机从任务库恢复时核对原消息版本，目录移动后不重新裁剪。未把接入模式计作独立运行。
- 2026-12-13，2.1c 兼容管理端 · [工作站接口](../../internal/station/local_public_speech_route.go)与[微信客户端](../../internal/admin/shared_station_speech.go)须配套更新。读取与合成核对同一授权版本，应用复核请求身份、任务归属与提交授权，模型看不到内部校验字段。此前旧版合成测试使用退役的 0.3.5，无法执行历史协议。[历史测试](../../internal/admin/named_speech_plugin_contract_test.go)使用仓库 `6a81f990` 的两份原清单和逐文件摘要一致的源码。当前包另有[退役测试](../../internal/admin/speech_default_migration_test.go)，保留旧设置也不启动旧进程。旧版使用合成配置，真实用户配置的迁移仍待验证。
- 2026-12-13，Windows 验收 · 临时工作站以 `AHS_LOCAL_PROJECT_TOOL_RUNTIME_ROOT` 指向 `d47e8bf9` 组合包的 env，`AHS_LOCAL_PROJECT_TOOL_CATALOG` 只读已安装的 publictools，audio-cpp 与 audio-workshop 清单摘要与源码各自一致。启用 `AHS_LOCAL_PROJECT_AUDIO_LPAC_TEST=1`，运行 `go test ./internal/station -run '^Test(WechatAudioCpp|WechatSpeech|LocalRVCConversion|PublicSpeech|WechatPublicToolsFollow|WechatExternal|StationWechatVoiceTranscription|LiveLocalProjectAudio|SharedSpeech|LocalAudioCreator|LocalAudioGrant)' -count=1 -timeout=180s -v`。联合运行发现独立音频用例把工坊下载也计入自身，改为分别核对各自增量，复跑 `^Test(StationWechatVoiceTranscription|LiveLocalProjectAudioPrepares)` 通过。共 16 个工作站顶层用例通过。[工作站](../../internal/station/local_project_audio_test.go)及[微信](../../internal/station/station_wechat_voice_test.go)走真实 Windows 隔离进程，本机输出为 8000 Hz 单声道 4000 帧，重启和移动目录后原任务可查。兼容端使用隔离地址，`go test ./internal/admin -run '^Test(SpeechDefault|SpeechPlugin|AdminSpeechPlugin|NamedSpeechPolicy|LegacySpeechMigrationSource|StationSpeech|OutputAuthority|NamedSpeechNeverDefaults|PersistentSpeechVoiceBinding|StationToolLegacySettings|CloudSpeechConfiguration)' -count=1 -timeout=150s -v` 共 29 项通过。`go vet ./...` 通过。使用合成消息、WAV、模拟语音引擎及本机测试接口，未跑全仓 Go 测试、跨版本实物迁移、真实模型或微信线上收发。未部署或发行。

- 2026-12-13，2.1c YuE · 从 `b0a93f8d` 接续。[本机提交](../../internal/station/local_yue_tool.go)由固定主聊天改为当前会话，核对媒体授权、原请求、部署及参考音频。[原任务](../../internal/station/local_yue_jobs.go)、检查点及后台续办限制在原会话。撤销媒体授权后，同一会话的新请求仍能单独取消，仅回任务号与状态。曾在回归时发现整轮检查递归，已把原请求证据复核从整轮验证中分开。
- 2026-12-13，2.1c [原生微信](../../internal/station/station_wechat_yue.go) · 原创、翻唱均要求本人、当前会话读取和回复权限及工作站媒体授权。回执绑定授权版本、安装与部署，翻唱另存输入成品引用。缺少证明的旧记录保留，拒绝取用和同号重提。上传参考 WAV 后再次核验，取消先保存意图，确认前维持取消中，迟到成品不取回。工作站已核验的本机文件保留。
- 2026-12-13，Windows 验收 · [集成用例](../../internal/station/local_yue_integration_test.go)使用临时工作站、模拟后端、合成 WAV、真实 FFmpeg 和测试上传端。分批运行 `go test ./internal/station -run '^TestLocal(YuE|TaskFollowupCollectsProjectArtifactFromOriginalJob|AudioCreatorRVC|RVCConversionThroughChat)' -count=1 -v` 涉及的用例，修复递归后复核受影响路径。末次运行 `^TestLocalYuE(CreatorAuthority|ChatClaimRecoveryCancellationAndDownload)$` 和 `go vet ./...` 均通过。覆盖 B 站发起、抖音及主聊天拒绝、TTS 参考音频、原请求恢复、真实 FLAC 校验下载、微信旧回执拒绝、上传中撤权、取消后重新读取及停用后禁止交付。未设置 `AHS_TEST_COMFY_PORTABLE`，原生 CPU 协议用例跳过。未跑全仓 Go 测试、真实模型、生产重启或微信线上收发。未部署或发行。

- 2026-12-13，2.1c 兼容端本地音乐 · 从 `e9fc994a` 接续。合成请求复现同会话另一成员可触发下载、无发起人旧记录返回歌词、错误任务号被接受、重复任务号按列表顺序选取的问题。[本地音乐桥](../../internal/admin/local_music_plugin.go)将共享进度和原音频分开核验，音频要有唯一匹配的任务和原发起人或当前管理员权限，自动续办另核对具体任务。[微信调度](../../internal/admin/yue.go)验证任务号，同会话其他普通成员或仅剩旧操作记录时只给编号与进度。原授权允许的跨会话边界不扩大。读取成品前核验声线、任务来源、交付格式和上游权限，取回后及暂存时复核。保留原有暂停接收后查进度与发件权限关闭时等待交付的逻辑。
- 2026-12-13，Windows 验收 · [共享进度回归](../../internal/admin/yue_account_scope_test.go)先失败后通过。[传输检查](../../internal/admin/local_music_plugin_test.go)验证管理员权限在读取音频或恢复任务前撤销时不请求，途中撤销时一次请求且结果不可用。`AGENT_STATION_URL` 指向本机隔离地址，`WECHAT_PLUGIN_TEST_PYTHON` 使用 `d47e8bf9` 的 CLI Python。`go test ./internal/admin -run '^Test(YuE|LocalMusic|MusicJobStatus|MusicFollowup|ParentReadOfCompleted|ParentTaskMayRead|RVCResume|DirectRVC|RVCSubmissionFrom|PreparedSongRecovery|MusicAudio|SongAudioReview|LiveLocalMusicLoopback)' -count=1 -timeout=160s -v` 通过 51 项。扩充管理员用例后与 `TestSpokenRVCRetryUsesOnlyVerifiedDraftAndDoesNotSubmitTwice` 联跑通过。`go vet ./...` 通过。使用临时目录、合成身份与录音、本地回环服务和插件执行器。本地音乐桥仍在使用，旧云端生成入口保持退役。未验实际声线和原件变更后的完整链路，未跑全仓 Go 测试、真实推理或平台外发。未部署或发行。

- 2026-12-13，2.1c 兼容微信声线目录 · 从 `918600d7` 接续。[合成用例](../../internal/admin/voice_agent_test.go)复现追踪号或他人任务号带出私有声线、已取消任务仍可读及目录字段外露。[声线工具](../../internal/admin/voice_agent.go)按本人、任务、来源会话和指定交付会话复核。查询去除登记位置和文件路径字段，准备文件时核对实际目录、条目摘要和当前权限。[复制](../../internal/admin/verified_stream.go)在目标可见前再次检查，已存在的原文件保留。
- 2026-12-13，Windows 验收 · 用上项隔离环境，分批运行 `go test ./internal/admin -run '^Test(VoiceAgent|RoleFolder|PublicVoice|VoiceLibrary|NamedVoicePrivate|PrivateRVCProfile|VerifiedStream|WindowsVoiceRegistration|RegisteredVoiceLibraryDirectory)' -count=1 -v` 涉及用例。补测跨会话撤权时测试沿用修改前的配置版本，刷新后通过。复制撤权无残留、真实[目录联接](../../internal/admin/managed_directory_windows_test.go)拒绝、旧绝对路径登记可读。文件符号链接因系统不支持创建而跳过该项。`go vet ./...` 通过。未跑全仓测试、真实模型或线上收发，未改正式目录。

- 2026-12-13，2.1c 兼容端音乐输入 · 从 `e47e98f7` 接续。[资源复核](../../internal/admin/music_resources.go)把[会话及曲库原件](../../internal/admin/music_reference.go)、[换声](../../internal/admin/music_rvc.go)所用声线、工具安装及配置版本纳入摘要。临时朗读底稿按原语音任务、账号、会话、发起人、登记信息、记忆版本及安装授权核验，不另存为曲库原件。提交前验证引用的缓存和已登记 RVC 文件，恢复计算及下载成品前重新核对，传输中复核当前登记。没有资源证明的旧引用任务不能直接恢复计算或下载。可以查询进度、在原权限下取消。管理员接管的无本地引用成品保留独立路径。操作记录和任务都保留摘要，资源变化不会产生新的提交编号，模型任务视图不返回资源摘要。
- 2026-12-13，Windows 验收 · 沿用隔离地址与 CLI Python。[资源回归](../../internal/admin/music_resources_test.go)验证撤下共享录音、同大小权重替换、提交后尚未建任务时重开账本及防重复提交。[YuE](../../internal/admin/music_reference_test.go)、[音乐换声](../../internal/admin/music_rvc_test.go)和[语音换声](../../internal/admin/speech_rvc_test.go)分别核对重开后原件被改、下载中换声目标变化及底稿工具停用再启用。初轮 57 项通过，旧测试未登记私有声线而失败，改为先核验拒绝，再登记合成声线和授权，复跑 `^Test(YuECoverPasses|LocalMusicFreshObservations|DirectRVCSelectedVoice|SpokenRVCRetry)` 4 项通过。操作回执改动后运行 `go test ./internal/admin -run '^Test(MusicResource|YuECover|YuEStable|YuEWrong|UnknownYuE|DirectRVC|RVCSubmissionFrom|PrivateRVCProfile|PreparedSongRecovery|SpokenRVCRetry|MusicFollowup|MusicJobStatus|ParentReadOfCompleted|SongAudioReviewYue|RVCResume|YuEResume)' -count=1` 20 项通过，`go vet ./...` 通过。未验实际模型、真实微信收发、全仓 Go 测试或部署发行。

- 2026-12-13，2.1c 兼容端语音底稿和任务清单 · 从 `482aba1d` 接续。[命名朗读私有检查点](../../internal/admin/named_speech_plugin_execution.go)记录实际选择的四个文件标识。[换声核验](../../internal/admin/music_resources.go)在提交、恢复计算和读取成品时核对原语音任务私有回执、音频摘要、文件内容、资源版本和原授权绑定。旧检查点仅当默认选择能还原原版本时可用。文件标识不传给下游或模型。[任务列表](../../internal/admin/agent_tools.go)按[音乐任务访问规则](../../internal/admin/music_task_access.go)先筛选再搜索和分页，普通同群成员只可查看作业编号和进度，不可通过通用任务入口修改、取消或取出终态回执。保留授权管理员查询和普通图片任务协作。
- 2026-12-13，Windows 隔离验收 · [合成朗读换声](../../internal/admin/speech_rvc_test.go)选择非默认权重，重开任务后分别同大小替换 GPT、SoVITS、参考音频和文本。修复前四项均被接受，修复后均被拒绝，恢复文件后可继续，桥接提交仍只有一次。沿用隔离地址与 CLI Python，`go test ./internal/admin -run '^Test(SpokenRVCRetry|NamedVoice|NamedSpeechPolicy|MusicResource)' -count=1` 11 项通过。[群任务回归](../../internal/admin/music_task_access_test.go)修复前复现详情泄露、标题可被搜索、他人可取消，修复后核对活动和归档、撤权、不同任务及原数据保留。`go test ./internal/admin -run '^Test(MusicTaskGroup|MusicTaskDetails|TaskToolReturns|TaskContinuation|TaskCanBind|GroupMemberCanContinue|AdministratorResumesOriginal|AdministratorCorrection|PluginTaskPublicProjection|GroupInitialContext|OwnerCancellation|LocalMusicJobMutations|ParentReadOfCompleted)' -count=1` 14 项通过，两批分别运行 `go vet ./...` 通过。尚未核验历史素材交付、真实模型和平台收发、全仓 Go 测试、正式安装及发行。

- 2026-12-13，2.1c 歌曲缓存与历史复用 · 从 `9b98ae35` 接续。[歌曲来源](../../internal/admin/music_assets.go)按本地任务版本或兼容云端任务标识、会话、音频摘要和配方生成素材编号。相同音频仍可共用物理文件，任务与请求历史分开。[素材列表和复用](../../internal/admin/media_assets.go)、[参考音频](../../internal/admin/music_reference.go)、历史、文件处理和[暂存别名](../../internal/admin/mcp.go)核对原任务和访问范围。翻唱的上游引用按同一目录快照核对，拦截循环。生成歌曲退出[会话共享索引](../../internal/admin/memory_asset_index.go)，由授权素材目录提供查询。有配方却缺少来源证明的旧记录保留文件，暂停自动取用。显式转发在准备文件与排队前增加检查，后台实际提交仍待核对。共享曲库跨会话复用要求发起人及可用会话，不向原会话追加外部请求。
- 2026-12-13，Windows 隔离验收 · [歌曲缓存回归](../../internal/admin/music_assets_test.go)和[翻唱回归](../../internal/admin/music_reference_test.go)使用临时目录、合成任务和本地假上传。首批 9 项通过，公开音频对无发起人的其他群可重用，修复后 `go test ./internal/admin -run '^Test(GeneratedSong|SharedLibraryReplay|CachedSongCan|MusicReferenceRecipe|PublicSongLibrary|MembersShareGroupLearning|AssetHistory|AssetIndex|MusicPreviewRetains|ReadableAsset|CrossMediaQueueBinds|MediaCatalogueFilters)' -count=1` 17 项通过，另有一项旧云端样例配置失败。检查到当前音乐包为 0.5.5，云端生成已退役，旧协议仅接受 0.5.4。[临时测试包](../../internal/admin/music_plugin_test.go)固定合成协议版本，未调整正式包或开放云端生成。`^Test(GeneratedSongCloud|MusicPluginBinds|MusicPluginJobCancellation|MusicPluginPreservesTask|MusicPluginDiscovery|MusicPluginRechecks|MusicPluginRegistered)` 7 项通过。加入暂存别名检查后 `go test ./internal/admin -run '^Test(GeneratedSong|MusicReferenceRecipe|MusicBothFormats|SongAudioReviewYue|DirectRVC|YuECoverPasses|CrossMediaQueueBinds|ExplicitMediaSend|MediaCatalogueFilters|AssetSynthesis|CachedVoiceIdentity|PreparedSongRecovery|MusicTaskRequiresExplicitID|GroupMusicRecovery|CrossMediaConversion)' -count=1` 18 项通过，`go vet ./...` 通过。未验实际平台交付、真实模型、全仓 Go 测试、正式部署或发行。

- 2026-12-13 · 2.1c，兼容微信歌曲提交和续传。从 `aa2696cb` 接续。[私有暂存记录](../../internal/admin/music_delivery_authority.go)绑定原任务和缓存编号，关闭记忆时改用请求摘要，重启后队列仍要求来源证明。证明不供模型使用，关闭记忆不会为此新增曲库录音或配方。复核账号、会话、发起人、任务版本、模型及引用文件、格式和当前权限。跨会话发送先核对原批次和目标，再按来源检查。转换中取消、单独使用暂存编号或用另一条消息接管回执均不能绕开检查。
  - [队列](../../internal/bot/media_delivery.go)在首次提交、重试和断点续传前检查。撤权后暂停未发部分，保留已提交部分的回执核对。旧记录有生成标记但无法证实来源时拒绝复用。既无来源又无生成标记的旧附件暂按普通媒体处理，仍需核查可用迁移证据。
  - 隔离模拟通过。`go test ./internal/bot -run '^Test(MediaAttempt|ResumeCheckpoints|ResumePrepared|ResumeCheckpointFailure|MediaRetryUses|UnknownMediaResumes|ScopedMediaUses|OwnerGroupCrossMedia|QueueResumeReports)'` 覆盖 10 项，`go test ./internal/admin -run '^Test(GeneratedSong|SharedLibraryReplay|MusicReferenceRecipe|MusicBothFormats|DirectRVC|SongAudioReviewYue|YuECoverPasses|PreparedSongRecovery|LegacyVoiceSource|WechatMediaAdapterDelivery|DeliveryToolsKeep|ToolsStaging|CrossMediaQueueBinds|CrossMediaWorkerAdmission|CrossMediaPersists|CrossMediaConversion|GroupMusicRecovery|ExplicitCorrectedTake)'` 覆盖 22 项。两包联合用 `-run '^Test(SongDelivery|MediaAttempt|LocalMusicAdministratorRecovery|PreparedSongRecovery|GroupMusicRecovery|ExplicitCorrectedTake|GeneratedVoiceOnly|ResumeCheckpoints|EphemeralSourceRequires|ScopedMediaUses|CrossMediaQueueBinds)'` 和 `-run '^Test(SongDelivery|AssetHistory|AssetIndex|GeneratedSong|MediaAttempt|MusicReferenceRecipe|LegacyVoiceSource|ToolsStaging|WechatMediaAdapterDelivery|DeliveryToolsKeep)'` 分别通过 14 和 21 项，范围有重叠。`go vet ./...` 通过。未外发、未调用真实平台或付费模型，未验证服务端接收、手机播放或正式安装，未发布。

- 2026-12-13 · 2.1c，微信自管工具与音乐桥。从 `541f9ad1` 接续。[管理操作](../../internal/admin/station_tools.go)在目录查询、启停与结果返回时核验当前角色、任务和授权。已发出的操作无法据此回滚。微信自管包的状态只提供就绪原因，不读取缺失字段清单；管理页仍有字段提示。运行失败保留忙碌、版本变化等可操作状态，隐藏底层报错。音乐桥和其所属 `music` 包统一拦截非主人停止、重启和修复。正常成员仍可检查已启用服务的就绪状态。
  - [Windows 启动](../../internal/admin/music_service_plugin.go)在拉起进程前和等待健康响应时核对原请求、任务、凭据及安装配置。对话中的 `music_service_status` 隐藏声线名和底层错误。关闭语音、文件权限后逐一匹配实际开放的音乐工具，保留只读状态查询。
  - 首组 `internal/admin` 定向测试通过 19 项，新增健康测试因缺少插件执行器未到达就绪分支。接入隔离执行器后复测 5 项通过。最终 `go test ./internal/admin ./internal/pluginruntime -run '^Test(StationTool|CompactStationTool|StopIdleSession|StopSessionRetains|MusicServiceStatusHides|MusicServiceWindowsPreflight|PluginPackageReadiness)'` 通过 13 项，覆盖目录返回时降权且无写请求、失效任务、音乐包管理、私有字段、空闲停止与忙碌保护。`go vet ./...` 通过。仅用本地模拟服务、测试配置和合成任务，未启停正式服务、加载真实模型或发消息，未验真实启动换端口后的完整模型就绪链路。

- 2026-12-13 · 2.1c，微信文档工具。从 `6fbdb6ac` 接续。[文档任务](../../internal/admin/artifact_access.go)核对持久任务的当前状态、账号、会话及发起人。私聊提供来源编号时需要同一条记录匹配授权。保留群成员共享原件和学习笔记。新输入、脚本及成品置于账号工作区 `tasks/<任务键>`，任务键含账号、会话、请求人及任务或原请求。[通用工作区](../../internal/admin/managed_workspace.go)只给已经建立的当前任务增加 `wechat_artifact_task` 挂载，主人显式跨会话授权仍独立生效。旧 `conversations/<会话>/tasks` 仍处在原会话授权范围，未挪动，也未自动导入新任务，阶段 5 须核对旧文件归属、迁移、恢复及回滚。
  - [工坊策略](../../internal/admin/document_workshop.go)复核来源版本、插件能力、缓存及任务副本。输出按实际暂存字节和声明的类型、后缀检查，文件头检查不替代完整文档解析。Windows 拒绝硬链接和目录联接。关闭记忆后隐藏并拒绝文档笔记，保存时按同一份目录检查父附件和记录版本。上传过程中撤权不登记新回执或附件。
  - [Windows 实际隔离进程](../../internal/admin/project_directory_windows_test.go)通过 `TestProjectDirectoryWindowsProcess`，普通成员可在自己的任务下读写和执行，通用工具不能读写另一任务，Python 子进程不能读取另一任务。`TestProjectDirectoryPageScopes` 通过。未验已启动的长进程在撤权时终止，留在 2.1d。
  - 隔离复制文档运行环境、CLI Python 和启动器。`TestDocumentPortableTaskRuntime` 读合成 DOCX 通过。首次图片检查在 281 字符路径下未能打开输入。[OCR 代理](../../internal/pluginruntime/document_ocr.go)改为通过标准输入传递已核验文件并核对实际传输摘要，取消 OCR 子进程的任务输入挂载。修正长路径测试切换工作区时机后，开启 `WECHAT_DOCUMENT_LPAC_TEST=1` 并将 `STATION_DOCUMENT_TEST_RELEASE` 指向隔离副本，`TestDocumentWorkshopNormalLPACArtifactFlow` 在超过 260 字符的中文目录中通过真实中文图片识别、DOCX 重建、PDF 导出和模拟暂存。工作站用 `AHS_LOCAL_PROJECT_DOCUMENT_LPAC_TEST=1` 和隔离目录，`Test(LiveStationWechatDocumentLPAC|StationWechatDocumentScope|StationWechatImageDocumentReconstruction|WechatTaskDocumentsRequire|DocumentOCRText)` 通过 5 项。
  - 最终 `go test ./internal/admin ./internal/pluginruntime -run '^Test(ArtifactAccess|WindowsArtifactRejects|DocumentMemorySurvives|MessageInspectionCache|MessageMediaCache|ArtifactPipeline|ArtifactToolsAre|ArtifactScriptWorkspace|DirectImageTool|ArtifactPreviewPath|MemberDocumentTools|MembersShareGroupLearning|LearningDirectoryStable|DocumentWorkshopPolicy|DocumentWorkshopDiscoverability|DocumentPreviewRejects|DocumentWorkshopPDFOnly|ManagedWorkspaceRootsIgnore|OwnerGlobalExecutionScope|ProjectDirectoryGroupShared|VerifiedOCRRuntime|DocumentOCRRejects)'` 通过 31 项，`go vet ./...` 通过。仅用合成消息、临时目录和本机处理器，没有真实平台收发、付费模型、WPS 实际渲染、正式部署或发行。

- 2026-12-13 · 2.1c 兼容微信插件作业、诊断与分页。起点 `c4b18228`，开发分支与远端一致，正式清单仍为 3 个应用、16 个工具，未标源码 SHA。合成群复现同群他人可复用作业、查询与取消，原交付测试也暴露了以文件执行权限代替插件授权的问题。
  - [后台作业](../../internal/admin/plugin_jobs.go)和[通用任务入口](../../internal/admin/agent_tools.go)按账号、会话、原发起人与来源复核，模型列表不再返回原始票据。旧编号继续用于防重复，冲突不重新提交。取消前核对快照，结果暂存和模拟上传后复查授权。[群内回归](../../internal/admin/plugin_job_access_test.go)验证同群他人不可见、第二名管理员不能代为跨会话取消、原发起人明确跨会话取消只执行一次、撤权后不可续读、上传中途停用后不写入媒体缓存或准备交付。显式任务列表页大小不再被固定缩至 100。
  - [服务调用](../../internal/admin/service_plugin_tools.go)仅返回本地任务标识、工具、状态、已验证结果等必要字段。网页发现与阅读记录由宿主根据编号重新取证，读取来源核对版本。[诊断](../../internal/admin/agent_diagnostics.go)按权限先筛选再分页，[大结果分页](../../internal/admin/tool_output.go)复核当前权限，拦截携带内部记录的旧页。保留搜索插件 0.3.8 的公共索引回退，仅在宿主确认同一作业相同参数的首选请求失败后开放；取消、成功与替换参数均拒绝。
  - 指定隔离测试用 `WECHAT_PLUGIN_TEST_PYTHON`，`AGENT_STATION_URL` 指向本机不可用端口。`go test ./internal/admin -count=1 -run '^Test(PluginBackground|PluginCancellation|PluginUnknown|PluginJobScope|PreparedPlugin|PluginDeadline|ExternalJob|ExternalPoll|ExternalLegacy|ServicePlugin|DynamicPlugin|DynamicNetworkPlugin|ServiceDeepSeek|ServicePublic|ServiceResult|PublicPluginKeeps|PublicWebReadRecovery|WebDiscoveryHost|ASRDiagnostics|OwnerDiagnostics|WebPluginAliases|SurfReadEvidence|WebDiscoveryAdapter|DiscoveryValidation|InstalledWebPlugin|ToolOutputPagination|RetainedMemoryPage|MemoryResultCannot|AgentTaskScoped|TaskHistoryAndSchedule|MusicTaskGroup|CapabilitiesHaveOneHandler|LiveExternalJobInstalledLPAC|LiveExternalPollInstalledLPAC|LiveWebPublicMigrationIsolationContract|WebPublicProxy|WebSearchDefaultPublic|WebDeepSeek|WebPublicReadDrops|ConfirmedTasksLeave|AdministratorReopensOriginal|RestartReconcilesKnownExternal|AgentPrivilegeChecks|MediaServiceDiscovery)'` 共 63 项通过，含 3 项 Windows 隔离插件用例。`python -B -m unittest discover -s plugins/web-search/tests -p test_runtime.py` 23 项、`go vet ./...` 通过。仅合成 HTTP、模拟上传和本机隔离执行。未验证真实供应商、微信收发、正式部署或发行下载，未改正式数据。下一步查通用挂载和专用目录。

- 2026-12-13 · 2.1c 兼容微信文档脚本与通用目录。起点 `f2da7bfe` 已核对开发树和远端，正式运行清单仍为 3 个应用、16 个工具，未标源码 SHA。先复现未安装文档工具时 `artifact_workspace` 仍返回字体目录。原实现还会将整个文档运行环境和已安装工具的 runtime 暴露给通用进程，与 2.1c 的源码权限要求冲突。
  - [脚本挂载](../../internal/admin/document_mounts.go)按当前任务、文档读取和项目建副本权限生成只读 SDK。使用宿主目录 `script-libraries` 中按工具版本和授权修订区分的缓存，重用前逐文件核对摘要和目录内容。停用任一工具或修改副本后，旧路径不再授予新请求。原包、OCR 工具和运行环境父目录不随脚本挂载。普通附件传输和工作区仍可独立使用。[目录查询](../../internal/admin/project_directory.go)分别标记 SDK、字体与 Python 包，账号全局和家目录调用不附带任务依赖。外部目录登记不得覆盖部署环境、工具目录或代理控制文件。
  - [命令索引](../../internal/admin/project_tool_index.go)不再根据外部登记目录名称推断同级程序，区分程序存在和具备执行权。脚本入口只提供实际可用的执行示例。[项目代理](../../internal/admin/project_plugin.go)复核持续任务发起人和来源版本，[分页](../../internal/admin/tool_output.go)对照当前可见目录和组件授权。停用、重新启用及旧分页拒绝见[合成用例](../../internal/admin/document_mounts_test.go)。
  - 隔离测试用 `WECHAT_PLUGIN_TEST_PYTHON`、`STATION_DOCUMENT_TEST_RELEASE` 指向开发机测试副本，`AGENT_STATION_URL` 指向本机不可用端口。[Windows 用例](../../internal/admin/project_directory_windows_test.go)经项目开发 MCP 和 LPAC 导入 document_logic、pypdf，读取字体目录中的许可文件。SDK 写入、原包及部署清单读取被拒，停用后新进程无法读取旧 SDK 和依赖。
  - `go test ./internal/admin -count=1 -run '^Test(DocumentMounts|ProjectDirectory|ProjectPlugin|ProjectSource|ProjectCheckout|ToolOutputPagination|ArtifactScriptWorkspace|MemberDocumentTools|MembersShareGroup|DocumentWorkshopDiscoverability|DocumentPortableTaskRuntime|LiveProjectPluginIsolatedRuntime)'` 29 项通过，`TestProjectCheckoutPluginRejectsLinkedDestination` 因当前用户无法创建符号链接跳过。收尾分批核验 `^Test(DocumentMounts|ProjectDirectory|WindowsDocumentScript|WindowsProjectSource|WindowsArtifactRejects|ManagedWorkspaceRoots|ManagedContextCannot|OwnerGlobalExecution|OwnerCannotWritePublic|ProjectPluginPackagedTool|ArtifactScriptWorkspace|ToolOutputPagination)`，15 项通过，1 项旧断言沿用 `cad95696` 的待审语义。核对 `124a93a2` 后修正为执行前拒绝，单独重测通过，覆盖普通和全局范围的模型、运行时及清单目录。Windows 实际目录联接已另验字体重定向、源码副本与任务输出。stationruntime、agenthost、workspacefs 另 3 项联接测试和 `go vet ./...` 通过。未测在运行进程的所有撤权与历史回执、WPS、真实外发或正式部署。后续核对专用模型和节点。

- 2026-12-13，2.1c 工作站 ComfyUI 自定义节点 · [部署登记](../../internal/station/local_comfy_deployment.go)和[主人设置页](../../internal/stationui/static/local-home.js)对固定目录展示路径、文件数、总字节数和摘要，保存时单独确认。普通工作流授权、旧路径或便携包默认配置不能启用节点。留空禁用，已登记而未审核的路径需要重新确认，详见[使用说明](../guide/local-home-preview.md)。
  - [版本副本](../../internal/station/local_comfy_nodes.go)覆盖目录结构与所有常规文件，拒绝链接。按版本复制到宿主私有目录，启动时再次核对。[后端](../../internal/station/local_comfy_service.go)在[进程租用](../../internal/pluginruntime/managed_service.go)时比对版本，提交前和 PNG、MP4 下载前后复查登记、源目录和副本。变更不会撤回已经提交的计算。版本副本保留在本机，未自动清理，也不构成第三方代码沙箱。
  - [合成测试](../../internal/station/local_comfy_nodes_test.go)覆盖同长度依赖替换、过期审核保留原登记、再次授权、撤销、暂存清理、副本改动、下载中途变更及取消。Windows 目录联接与受管进程版本另有测试。`go test ./internal/station ./internal/pluginruntime -count=1 -run '^Test(LocalComfy(Deployment|Owner|Info|Use|Journal|Idle|Scoped|Node|Register|WorkflowPrepare|WorkflowRejects|Personal|ImageInput|ChatJobs|Rechecks|VideoPublishes)|ComfyStarterJunction|PortablePaths|PortableRegistrations|ManagedService)'` 通过 37 项，`go vet ./...` 与 `node --check internal/stationui/static/local-home.js` 通过。Node 模拟设置页 7 种保存操作，未实测桌面弹窗、真实 ComfyUI 节点、平台交付或正式升级。

- 2026-12-13，2.1c 兼容微信共享目录与命名朗读。开发分支与远端从 `131a558c` 接续。正式清单仍为 3 个应用、16 个工具，未记录源码提交。按[权限说明](../guide/windows-agent-permissions.md)区分公共只读区与私有库。[目录挂载](../../internal/admin/managed_workspace.go)拒绝私有库与共享区或本会话目录重叠，外部项目排除已加载账号的私有库及其上下级。[声线准备](../../internal/admin/voice_agent.go)与朗读使用同一登记位置，外置私有文件核验后复制到账号全局目录。已在[双账号合成测试](../../internal/admin/speech_scope_test.go)验证。
  - [命名朗读](../../internal/admin/named_speech_plugin_execution.go)从挂载公共根改为挂载指定项目、基础模型、解释器、包及四个选定文件。[声线训练](../../internal/admin/voice_enrollment_runner.go)与预览复用登记检查，训练额外依赖仅训练时可用。训练进程前后检查授权、工具版本和登记摘要，未验真实训练。当前语音包 0.3.5 已退役旧适配器。原有两个迁移测试在未改代码的 `131a558c` 也失败，已拆分为使用 0.3.3 历史声明的合成预览与实际 0.3.5 拒绝迁移，未恢复旧能力。
  - 沿用隔离本机地址与测试 CLI Python。[项目开发进程](../../internal/admin/project_directory_windows_test.go)验证普通群成员可读公共项目、模型、运行环境、登记，不可写，私有声线和他人任务不可读。[朗读隔离进程](../../internal/admin/voice_synthesis_test.go)可读指定文件，拒绝写入和读取无关项目、登记及声线。`go test ./internal/admin -count=1 -run '^Test(NamedSpeech|NamedVoice|PublicVoice|PrivateVoice|VoiceAgent|RegisteredVoice|Enrollment|VoiceEnrollment|WindowsVoiceRegistration|ProjectManifest|ProjectDirectory|ManagedWorkspace|LiveNamedSpeechExactSourceFileMounts|MusicResource|SpokenRVC|SpeechScope|ProjectCatalogRetains|RoleFolderKeeps|ManagedAccountPairFiles|WindowsMusicConfig)'` 通过 48 项，`go vet ./...` 通过。`python -B -m unittest discover -s scripts -p test_gpt_sovits_registration.py` 通过 4 项。Windows 目录联接拒绝已验，2 项 Go 和 1 项 Python 文件符号链接用例因无法创建链接跳过。未验真实推理、完整 GPU 依赖加载、微信收发、部署或发行下载。

- 2026-12-13，2.1c 外部配置、余额与 MCP。开发树从远端 `d77cd5d5` 接续，main 仍为 `09f5cbce`。正式清单 3 个应用、16 个工具，没有源码 SHA。未更新正式运行目录。
  - [外部工具配置](../../internal/station/local_external_tool_config.go)拒绝重复字段、大小写混用的分区、无效类型和多份 JSON。实测加载失败保留原文件、已接受的配置版本与凭据，正常启停不向 Agent 返回主人填写的设置。[余额接口](../../internal/station/local_tool_balance.go)只供主人查询已启用且获授权的视觉或检索工具，核对官方地址、后端和对应密钥。模拟查询前后复核会话、身份、包版本、权限和配置版本，注销、换钥、停用不返回过期余额。没有查询真实账户。
  - [MCP 响应处理](../../internal/mcptools/result_privacy.go)在列表缓存、插件观察和保存前遮盖正文、说明和示例中的已知连接凭据，结构字段或媒体命中则拒绝。错误不带请求 URL 和上游 HTTP 状态文本。工作站、微信及兼容端读取旧结果时复查当前可识别的值。合成服务回显验证了 `reply.bin`、`verified.json` 和二次读取，未重复请求。未改写旧记录，不保证识别已轮换的旧密钥、已失效会话值或任意变形。另复现并修复旧会话在关闭网页读取后仍能列出抖音链接解析的问题，下载和解析都复查当前开关。
  - [隔离调用测试](../../internal/station/local_external_mcp_test.go)用合成模型、本地 HTTP 模拟服务、校验过的 external-tools 包和测试 Python，在 Windows LPAC 实测两页目录、白名单、标准流工具和在途撤权。设置 `AHS_LOCAL_EXTERNAL_MCP_TEST=1`，沿用隔离测试目录与站点地址。`go test ./internal/deepseek ./internal/mcptools ./internal/station ./internal/admin -count=1 -run '^Test(ExternalMCP|LiveStationRegisteredMCP|WechatExternalMCP|ScopedMCP|MCP|RemoteMCP|BridgeRequest|LiveExternalMCP|ScopedHTTP|ExtractedToolPackageLifecycle|ExternalToolConfigLocation|WebPluginAliases|WebPublicRead|InstalledWebPlugin|CapabilitiesHaveOneHandler|ToolBalance|BalanceOfficialOrigin|StationVision|LocalVisionConfiguration)'` 通过 44 项。另跑 `go test ./internal/mcptools -skip '^TestLive' -count=1` 通过 69 项，两组有交集。`go vet ./...` 通过。未连真实平台、真实模型、手机或外部生产服务。

- 2026-12-13，2.1c 外部 HTTP 服务与微信媒体。开发分支和远端从 `4bbe95ae` 接续，main 仍为 `09f5cbce`。正式清单仍为 3 个应用和 16 个工具，无源码 SHA，运行目录未更新。
  - [共用 HTTP 桥](../../internal/plugins/external_privacy.go)在同步请求、Job 提交与查询、取消、无 Job 轮询结果交给插件或保存前检查当前连接已知密钥。正文命中时仅遮盖声明的文本，状态、任务编号、首次轮询依据、媒体地址、类型或二进制命中则拒绝，保留未知结果不重提的处理。未命中时保留原字节。[桥测试](../../internal/plugins/external_privacy_test.go)覆盖转义、数值精度、重叠密钥与媒体抓取。[兼容管理端](../../internal/admin/external_tools_plugin_test.go)验证插件输入和 `reply.bin`、`verified.json` 均无模拟回显的密钥，重复读取只提交一次。
  - 工作站和微信续读历史结果及兼容端恢复任务时复核当前可识别的凭据。[微信外部媒体](../../internal/station/station_wechat_external_media.go)在取用时复核本机身份、工具启用与联网授权、登记摘要，暂存前校验内容摘要与凭据，上传使用同一份字节。[同步测试](../../internal/station/station_wechat_external_test.go)覆盖本机模拟上传、换登记和停用。[后台任务](../../internal/station/station_wechat_external_task_test.go)与 [MCP 媒体](../../internal/station/station_wechat_external_mcp_test.go)覆盖旧记录、登记变化及含凭据的文件快照。未改写旧记录，不保证识别已轮换密钥或任意变形。未验证真实平台、最终发送及手机接收。
  - `go test ./internal/plugins ./internal/mcptools ./internal/admin -count=1 -run '^Test(ExternalHTTP|ExternalBridge|ExternalJob|ExternalLegacyJob|ExternalPoll|LiveExternal(HTTP|Poll|Job)|PluginJob|ExternalMedia|ExternalResult|ExternalPrivacy|MCPResult)'` 通过 43 项。工作站后台任务首次直接 `go test` 在重启后未轮询，按[用例](../../internal/station/local_external_task_test.go)要求用 `go test -c ./internal/station` 将程序放在隔离便携包的 `env` 旁，从 `internal/station` 运行 `-test.run '^Test(WechatExternal|LiveStationExternal|LiveStationRegisteredMCP|WechatAudioCpp|AgentToolStatus|ExternalToolCatalogDirectory|CompactProjectToolStatus)'` 通过 12 项。沿用测试 CLI Python、Windows LPAC、已按清单校验的 external-tools 与 audio-cpp 测试目录，启用 `AHS_LOCAL_EXTERNAL_HTTP_TEST`、`AHS_LOCAL_EXTERNAL_TASK_TEST`、`AHS_LOCAL_EXTERNAL_MCP_TEST`，仅使用合成模型和本机服务。已验后台重启续办、取消、二进制和未知结果不重提。`go vet ./...` 通过。

- 2026-12-13，2.1c · [工作站模型查询](../../internal/station/local_connected_model.go)、[应用角色](../../internal/station/local_app_persona.go)和[微信模型调用](../../internal/station/local_application_services.go)。模型配置、目录、余额和用量由主人登录后查询。Agent 的 `app_observe` 角色操作只读当前允许的应用标识、范围、版本和角色文本。创作者设置页改取应用摘要，不取服务地址、密钥或旧内嵌人格。启用继承才读主角色 Markdown，暂停时保留编辑应用角色的入口，停止提供工作站模型信息和余额。模型目录查询无需读取主角色。目录和余额调用前后核对主人、登录和模型版本，用量查询按主人、应用、日期和作品读取并在返回前复核身份。模型目录、回答、推理文本和工具参数出现原样回显的当前密钥时拒绝使用，保留已报告的用量。未证明其他编码或全部日志均安全。
- 2026-12-13，2.1c 与 4.2 连接部分 · 修复原生微信在新目录下从模型授权目录误找应用角色。旧微信和旧抖音缺省继承，B 站缺省关闭，显式选择优先，旧编辑器仅改文本时保留已有选择。应用角色在本应用的表达与创作偏好上优先。主角色 Markdown 与模型客户端均支持 32,000 字节。聊天、评论草稿、作品解读、兴趣分析和原生微信按任务复核当前模型与所用角色或账号，外层请求检查继续生效。内容分析不读主角色。普通主聊天未增加应用开关。
- 验证见[回环和隔离测试](../../internal/station/local_connected_model_test.go)、[模型回显测试](../../internal/deepseek/models_test.go)和[设置交互模拟](../../scripts/test_connected_model.cjs)。Windows 首轮相关 Go 测试 55 项通过，补测空白角色、显式偏好和暂停后复验 25 项通过，两批有重叠。`go test ./internal/deepseek ./internal/stationui`、`go vet ./...`、变更脚本 `node --check`、`node scripts/test_connected_model.cjs` 和既有 B 站界面模拟通过。回环 HTTP 核验原生微信两种调用的实际请求、长角色全文及关闭继承且无主文档时仍可生成，修改人格或换钥后丢弃迟到结果。余额使用注入的模拟响应。仓库检查发现微信工作进程的包摘要已过期，按 Git 暂存字节更新 `connected-apps/wechat/app.json` 后，`go test ./connected-apps` 通过。未验证原生窗口点击、真实平台、付费模型、跨请求历史清除、独立凭据或兼容端切换。未部署或发布。

- 2026-12-13，2.1c · 从开发分支 `620df062` 接续，远端 main 仍为 `09f5cbce`。正式运行清单含 3 款应用和 16 个工具，没有标注源码 SHA。用[隔离聊天与回环服务](../../internal/station/local_chat_authority_test.go)复现退出登录、换钥后仍将 6 条原文写入摘要、格式修复重复调用和前台迟到回复落库。[手动压缩](../../internal/station/local_chat_maintenance.go)改用中性任务和受保护的事务，在模型请求、修复和落库前复核登录、身份和版本。复测均拦截，原有 30 条消息完整，实际返回的用量记入原模型和凭据对应的账本。主角色文件缺失时仍可压缩。明确携带应用范围的请求不能误清主聊天。前台请求与已授权后台任务分别校验。
- [工作站附件](../../internal/station/local_chat_attachments.go)上传、下载、引用与工具读取使用同一工作区。主聊天沿用原目录，创作者附件接口用 `app_id` 指定应用，工具按当前请求清单与聊天线程取件。已验证应用与主聊天互斥、同长度篡改、撤回媒体权限、附件未随本轮提交时拒绝。[Windows 原件测试](../../internal/station/local_direct_media_windows_test.go)在临时目录安装文档工具，核验启用、停用、重新启用的旧授权失效，未启动第三方文档引擎。[上传测试](../../internal/deepseek/document_session_test.go)用本机 TLS 服务验证在途撤权后不缓存文件编号，仍请求清理临时文件，换钥后不复用上次编号。已上传内容无法撤回传输，远端实际清理未验。旧版主目录附件保留，不自动挂载给创作者。未验创作者桌面上传交互。
- [兼容管理端](../../internal/admin/model_query_test.go)模型目录、余额查询改用内存凭据，测试模拟返回前退出登录或换钥，旧结果不回传、不进入余额缓存，不改写旧运行密钥文件。[诊断日志](../../internal/admin/journal_test.go)在截断、正文分存和保存前过滤当前已知密钥，读取旧活动与归档时按当前可识别密钥过滤部分字段。嵌套复核诊断保留计数，不能据此推断全部历史凭据和编码均已覆盖。兼容端后台压缩按任务检查记忆权限及原模型，不绑定浏览器连接。旧启动和部分维护路径仍保留 `provider-key`，尚非独立工作台模式。
- [账本](../../internal/billing/store_test.go)复现两份实例轮流写入导致用量丢失和自定义价格覆盖。加锁后重读再写，复验两笔用量、价格更新、跨实例查询及拒绝覆盖损坏原件。主聊天、压缩、作品解读和兴趣分析记账按请求开始时的凭据范围分组，原有缺少凭据分组的历史数据不推测归属。此次未改变历史聊天的保留策略，原文可查、摘要可用和独立配置后的模型上下文隔离须分别验收。
- Windows 下 `internal/station`、`internal/admin`、`internal/companion`、`internal/deepseek` 相关定向测试 103 项通过，另验 `go test ./internal/billing -count=1` 和 `go vet ./...` 通过。测试限合成输入、临时工作区和本机模拟服务，未向真实平台或付费模型发出请求，未改动正式运行数据，未部署及发布。

- 2026-12-13，2.1c · 从开发分支 `5985751c` 接续，远端 main 为 `09f5cbce`。正式清单仍为 3 个应用、16 个工具，无源码版本字段。[视觉设置及代调测试](../../internal/station/local_shared_vision_test.go)验证原地址可以保留密钥，更换或移除地址须重填或清除相应密钥，旧值及其他接口保持独立。[公共配置](../../internal/pluginhost/config.go)在同一事务核对，升级改指另一地址的用例拒绝复用原密钥。设置页更新提示。专用视觉接口写入前复核原登录。工作站视觉和转写代调复核登录和版本，转写接口的原生运行尚未实测。
- [兼容微信代调](../../internal/admin/shared_station_vision.go)查询应用视图只取就绪状态和版本，固定会话、原始像素和版本，拒绝重定向。来图及其他获准图片提交和返回时复核来源。[隔离测试](../../internal/admin/shared_station_vision_test.go)覆盖更换版本、登录失效、撤回读取、数据变化与重定向。新旧两端的视觉代调协议需配套更新，旧请求缺少版本时拒绝。跨进程提交后不能撤回已经传出的数据，未验证旧版图片和表情观察缓存的迁移与权限。
- [模型回执](../../internal/pluginruntime/model_route.go)在用量处理后、向插件返回和保留核验依据前检查视觉、转写、听音、语音合成及音乐响应。拒绝重复字段、已知请求凭据的明文和 JSON 转义回显，错误只保留已知分类，不推断可过滤所有编码和历史数据。[兼容语音](../../internal/admin/speech.go)保持旧配置只供迁移，测试错误不透传上游原文。回归发现旧流程先下载再查转写授权，缓存命中还会跳过检查。自动与主动转写改在下载前检查，语音转写缓存按工具、当前授权版本及识别配置分开，旧缓存留在原处。直接获取原件的授权独立。已验停用、再启用、来源变化及已授权缓存命中。
- Windows 隔离回归用临时目录和本机回环。首批 4 项失败，修复转写顺序并让测试核验重复字段在进入插件前拒绝、切换服务时明确换钥，5 项定向复验通过。扩大检查后 99 项通过，另 1 项切换到纯转写的旧用例未显式清除视觉密钥，补充清除后单项通过。含模型回显、升级换址和共享调用的 6 项复验通过，各批有重叠。`go vet ./...`、`node --check internal/stationui/static/local-home.js` 通过。未调用付费模型，未执行真实语音、平台收发、正式部署或发行。

- 2026-12-13，2.1d · 从 `9b8d7248` 接续。[组件服务](../../internal/tooltask/task.go)此前在重提任务时检查程序版本，查询和取消时只重新解析输入。[合成任务测试](../../internal/tooltask/task_test.go)复现换程序后取回原部分结果、改变配置后取消原待执行任务以及重复 JSON 键被接受。现在解析旧资源引用前核验程序摘要、版本、配置、账号、调用方、请求人、任务和操作，后续复核有效参数与当前授权。数字比较保留精度，拒绝重复及大小写冲突字段，拒绝越权时不带旧参数、进度、产物或续办位置。
- [Windows 组合脚本](../../scripts/test_windows_component_tasks.py)从本轮开发树临时构建两份不同摘要的项目工具和三个工作台。第二份可独立处理自己的任务，对原任务的查询、取消均被拒，原程序重启仍可续查。三个应用各自通过同编号隔离、重复提交、状态查询、终态取消不改结果，另验并发重复请求、分段摘要与实际文件比对、改变来源后拒绝续读。`go test -count=1 ./internal/tooltask ./internal/projecttask ./internal/localinput ./cmd/application-workbench ./cmd/project-tool` 与 `go vet ./...` 通过，其中 localinput 和 project-tool 无独立 Go 用例。当前 CLI 的 `--caller` 由本机启动方选择，用于区分账本中的来源，不能证明真实应用身份。只验主人选择的单文件，不包含已登录会话、独立目录授权、进程沙箱撤权或真实平台。未部署或发行。

- 2026-12-13，2.1d 独立目录授权与 2.2 分段查读。主人通过[工具命令行](../../cmd/project-tool/main_windows.go)单独登记根、列目录和读取权限，按应用与会话再授权。[登记表](../../internal/projecttask/grants_windows.go)与项目根分开，拒绝重叠和替换后的目录。测试发现主人收窄再恢复权限会让会话旧授权复活，已改为同步移除收回的权限并回归。见[使用示例](../windows-release-layout.md)。[即时查询](../../internal/projecttask/query_windows.go)按授权版本返回根、相对路径列表、文本或二进制页及续查位置，查询正文不进入任务账本。[工作台](../../cmd/application-workbench/project_windows.go)核验已批准的程序、当前授权与结果。
  - [Go 测试](../../internal/projecttask/query_windows_test.go)覆盖分页、中文字符跨页、240 万字节二进制、同长度改写并还原时间、联接及硬链接、取消和分块间撤权。[Windows 进程测试](../../scripts/test_windows_component_tasks.py)带 `--station-catalog` 通过。四个临时构建均被识别，三款工作台逐个验证未授权、只列不读、显式授权读中文、跨会话拒绝与撤权后复用请求失败。临时工作站与无头 Edge 已验组件缺失与修复、能力文案、无自动授权及 B 站模拟登记与暂停。相关 Go 包测试、B 站构建标签测试、`go vet ./...`、首页脚本语法、构建和便携包检查的 16 项 Python 测试通过。
  - 使用开发机和合成数据。调用者与会话代号由可信本机启动端提供，必须保护私有状态目录。已知私有文件名过滤不能识别任意内容。响应页需内存编码。未验工作站在线身份、独立 AI、真实平台及 Agent 自主调用。未改正式运行目录，未发布。

- 2026-12-13，2.1d 兼容微信端 Windows 开发进程。从 `2a2cb88e` 接续。[进程管理器](../../internal/agenthost/jobs.go)原有每秒复查，先前查询和取消只按发起人会话范围过滤，重复启动可能直接返回旧快照。[进程授权](../../internal/admin/agent_process_access.go)将账号、会话、请求人、全局或鱼屋选择、实际读写目录、执行设置版本、工具登记及配置版本和记忆证据版本绑定到原进程。私有校验值不进入工具响应。运行中复核失败则请求终止并清除该进程的可复用输出，结束前再复核。旧记录缺少依据时不能通过此接口取回正文，不自动重跑命令。
  - [进程跟踪](../../internal/admin/agent_process.go)重建原授权，父任务只保留状态和查询编号。取消任务或整轮后通知对应进程。普通会话不返回全局作业，`tool_output_read` 续读进程分页需沿用原 `global` 或 `fish_home` 选择。任务列表旧缓存失效，历史操作投影去掉命令和输出。首次鱼屋实测遇到 WinError 206，已在 [Windows 启动器](../../scripts/windows_lpac.py)处理深层临时目录，拒绝重解析点，原用例复测通过。
  - [Windows 进程验收](../../internal/admin/agent_process_access_windows_test.go)使用隔离测试包的 CLI Python、临时目录、合成账号及真实 MCP 与 LPAC 进程。已验普通和全局查询、进程存储重开、原跟踪任务取回结果、重复请求返回当前结果且只执行一次、同群他人和其他会话拒绝、本人取消跟踪后进程停止、移除只读目录后在途进程停止且不交付旧输出。最初直接切换登记导致控制器拒绝所有调用，改由控制器停用并重启后，确认新查询可用、旧状态和分页不可复用。鱼屋解绑停止、目录与文档挂载、父任务、项目代理、任务取消与分页等相关测试通过。`internal/agenthost`、工作站本机进程 3 项、`go vet ./...` 和 `scripts/test_windows_agent_host.py` 5 项通过。Linux 专用进程用例跳过，未跑全仓 Go 测试。
  - 边界为 Windows 开发机兼容微信端。运行中撤权依赖周期检查及进程退出，不能撤回此前已完成的写入。进程记录重开不代表整机异常断电恢复。未验在线微信、真实模型、独立应用身份绑定、部署和发行。登录后管理页的人工管理与工作站本机进程独立于本项。

- 2026-12-13，2.2 [独立搜索](../../internal/projecttask/search_windows.go)与[权限测试](../../internal/projecttask/search_windows_test.go)。仅 `search` 可查文件名，查正文还需 `read`。命中返回相对路径、行号、字节区间与版本，回读复核版本。分页可调命中数、文件数和扫描字节数，返回累计进度、跳过和排除数量。游标绑定授权、应用、会话与查询，续查复核当前分支目录项和在读文件，已扫完的子树不提供快照。修正共用文件读取路径的 Windows 文件信息缓冲区对齐。
  - Go 测试已验中文、超过 5 MiB 的单行文本、重叠命中、二进制逐字节续查、私有文件及硬链接排除、篡改游标、目录或文件变更、扫描中取消和撤权。取消用上下文触发，未实按 Ctrl+C。
  - [Windows 临时程序](../../scripts/test_windows_component_tasks.py)带 `--station-catalog`，B 站、抖音、微信分别验单项授权、组合授权、跨页命中并按版本回读、跨会话拒绝及撤权后续查失败。隔离工作站和 Edge 已验搜索权限展示，预览不自动授权。相关 Go 包、B 站构建标签、`go vet ./...`、前端语法和 16 项构建与便携包测试通过。未跑全量 Go 测试，未验证真实模型自主选择、正式安装和线上业务。

- 2026-12-13，2.2 从 `d202b745` 接续，正式运行清单仍为 3 个应用、16 个公共工具。独立工具通过[写任务](../../internal/projecttask/changes_windows.go)和[文件提交](../../internal/projecttask/publish_windows.go)分别授权建目录、新建和修改。修改还需读取权，核对原文件完整 SHA-256，支持整文件替换或按字节区间插入和替换。`server_read` 可只取完整摘要。账本保存相对路径、参数和输入摘要，不保存提交正文。工作台以同一程序和授权查询账本，首次完成核对输出，重试返回历史回执，不二次执行。
  - [Go 测试](../../internal/projecttask/changes_windows_test.go)验证 212 万字节二进制区间修改、文件与分页摘要区分、同名竞争、过期摘要、跨程序及跨会话拒绝、保留后续修改、硬链接、目录联接和附加数据流保护。两份账本实例在 240 万字节文件编辑途中从第二份发起取消，确认原件保留、暂存清理且重试不写入。另验提交前撤权。
  - [Windows 组合脚本](../../scripts/test_windows_component_tasks.py)带 `--station-catalog` 验独立调用、并发新建与三款工作台按权限建目录、写文本、核对完整摘要、替换为二进制、重开任务、撤权及拒绝未批准的工具。隔离工作站和 Edge 验新增能力展示及无自动授权。[示例](../windows-release-layout.md)在 Windows PowerShell 实际执行，核对中文修订稿与历史回执。相关 Go 包、B 站构建标签、`go vet ./...`、前端语法和 16 项组件与便携包测试通过。
  - 边界为本机主人选择的普通项目文件。单次请求的输入需放进内存，写入中断不能续传。编辑时原件短暂改名，遇到意外退出或 `recovery_required` 须先核查同目录 `.ahs-pending-` 暂存和 `-original` 原件。未验证断电恢复、全量 Go 测试、在线身份或真实 Agent 选用。未替换正式程序，未发布。

- 2026-12-13，2.2 从 `efd0d60d` 接续，正式目录仍为 3 个应用、16 个公共工具。[分段传输](../../internal/projecttask/upload_windows.go)复用 `server_write` 与 `server_edit`。按程序、授权、调用方与会话、根目录、路径、编辑范围、输入总量及完整 SHA-256 绑定传输。逐段记录已确认的字节数和前缀摘要。查询续传位置时重算前缀，最终提交时流式校验整个输入及原件，未完成时不发布目标文件。
  - [Windows Go 测试](../../internal/projecttask/upload_windows_test.go)已验 4600005 字节三段新建、错误总摘要后重试、同任务回放、过时偏移、换程序、跨会话、换目标、撤权重授、篡改暂存或进度文件、硬链接。独立测试子进程在写入未确认尾部后直接退出，重开时原任务结果未定，核验前 43 字节并续写，最终比对全部 3600000 字节。另验最后一段编辑时取消后可续传、撤权后原件未改。
  - [组合验收](../../scripts/test_windows_component_tasks.py)传 `--station-catalog`，独立工具、B 站、抖音、微信分别在新进程用三段输入新建 2304256 字节文件，复核进度、摘要、重试、跨中文字符的区间替换、丢失位置后重查及放弃暂存。临时工作站和 Edge 已验版本与能力展示、不自动授权。[Windows PowerShell 示例](../windows-release-layout.md)已在临时项目实跑，改用 .NET 流式摘要后输出与原件相同。相关 Go 包和 B 站标签、`go vet ./...`、前端语法及 16 项脚本测试通过。
  - 边界为开发机上的 Windows 命令行预览。单段输入须放进内存。未完成时工具私有目录保存分段内容与摘要计算状态，完成和主动放弃清理正文，撤权后可能残留。最终改名阶段中断与断电恢复未验，此时不自动重提。未跑全量 Go 测试，未验真实 Agent、在线业务、正式部署或发布。

- 2026-12-13，2.2 从 `1d3f96b1` 接续。开发树 [写入恢复](../../internal/projecttask/recovery_windows.go) 在改名前持久记录原任务、程序与授权绑定、目录和文件身份及内容摘要。Windows 上替换文件可继承原件的创建时间，故用卷标识和文件 ID 跨改名比对，复查路径、硬链接、摘要及当前授权。`recover` 不重发写入。已发布补记完成，未发布保留或恢复原件并返回 `not_published`，分段任务可从已确认前缀续传。证据不足、文件变化或已撤权时不修改项目。[主人清理](../../internal/projecttask/cleanup_windows.go) 仅限本机按原调用方、会话及传输编号预览再确认，不允许工作台代为清理、清理占用中的文件或移除待核对的暂存。操作示例见[独立包说明](../windows-release-layout.md#写入中断后如何核对)。
  - [子进程测试](../../internal/projecttask/recovery_windows_test.go) 已验 11 个新建、编辑及分段写入退出点组合和 7 个冲突、内容或身份变化与撤权场景。另用临时 Go overlay 在工具移开原件、新文件就位时分别退出，工具直调和三个工作台共 8 次重开，均核对了原件恢复或新件摘要和暂存清理。退出注入仅用于临时构建。无原记录的旧暂存、落盘记录前退出和整机断电未覆盖。
  - 正常 Windows 构建运行 `scripts/test_windows_component_tasks.py --station-catalog` 通过，含原任务不重放、撤权拒绝恢复及主人清理。Edge 隔离检查已验三个预览的版本及权限显示。项目工具、任务账本、插件宿主、授权目录和应用入口等相关 Go 测试、B 站构建标签、`go vet ./...`、主页脚本语法和 16 项构建及分包测试通过。仅开发预览和合成文件，未部署、调用付费模型、接触真实平台或发布。

- 2026-12-13，2.2 从 `eb5e4dec` 接续。正式目录仍为 3 个应用、16 个公共工具。[单文件删除与恢复](../../internal/projecttask/recycle_windows.go)要求读取权和单独的删除或恢复权。删除前流式复制到私有数据目录并独立回读，按完整 SHA-256 和当前授权核对，回执返回恢复编号、相对路径、字节数及摘要。恢复按原程序、授权版本、调用方与会话、原目录、父目录身份、访问权限和副本核验，只写回原位且不覆盖。恢复成功后移除副本。新建恢复文件不保证时间戳和文件 ID 不变。任何授权登记变化都会使旧会话恢复失效，主人可用 `--inspect-trash` 核对已完成删除的副本位置和摘要，手动另存。私有目录按原始字节保留待恢复内容，须一并保护。
  - [Go 用例](../../internal/projecttask/recycle_windows_test.go)已验空文件、6900003 字节二进制、过期摘要、跨会话和换程序、只删不恢复、撤权重授、硬链接、附加数据流、Windows 目录联接、父目录替换、同名冲突、重复调用、副本内容或身份变化、回读期间取消和撤权。7 项子进程中断测试已验移除原件前后、恢复提交前后、清理后、新同名文件和副本丢失。结果不确定时保留剩余文件，不能推断已完成。提交记录写入前退出可能留未登记的副本，整机断电未验。
  - [组合脚本](../../scripts/test_windows_component_tasks.py)传 `--station-catalog`，独立程序和三款工作台分别在临时目录执行删除、核对副本、同名冲突、原位恢复和重试。首次两个测试误用同一任务号，分开后通过。另用 E 盘临时项目、C 盘私有目录实测 8388864 字节文件的删除、副本摘要、恢复摘要和副本清除。[PowerShell 示例](../windows-release-layout.md#可恢复删除一个文件)改用 .NET 流式摘要后实跑通过。Edge 预览显示及权限、相关 Go 包和 B 站标签、`go vet ./...`、前端语法、16 项构建与分包脚本测试通过。未跑全量 Go 测试。未接入真实 Agent、部署或发行，未改动正式项目和平台数据。

- 2026-12-13，2.2 从 `9444b648` 接续。[目录清单](../../internal/projecttask/tree_windows.go)按授权、原路径、父目录身份、逐项相对路径、文件身份、权限及内容摘要绑定版本。`server_delete_preview` 默认仅空目录，非空目录需 `recursive=true` 及对应授权。任何私有项、链接或附加数据流均阻止整项操作。分页重核整树，回执和私有账本记录已核对的相对清单与文件摘要，不记录文件正文。
  - [目录执行](../../internal/projecttask/tree_move_windows.go)在同卷将目录整体移入工具私有目录，恢复不覆盖。移动后重新查验，发现变化尝试原位撤回。若原位置被占用则保留两份，等待人工核对。`recover` 核对两侧位置、身份及清单，不重发。已验 E 盘临时项目配 C 盘数据目录时预览和删除均返回 `same_volume_required` 且原目录保留，单文件跨盘备份与恢复仍可用。目录跨卷转存未实现。目录清单驻留内存，耗时和内存随内容和条目数增长，未验整机断电。
  - [Windows 测试](../../internal/projecttask/tree_windows_test.go)已验空目录、中文嵌套、二进制、权限交集、撤权、取消、旧游标、同内容换文件、私有项、联接、硬链接、文件与目录附加流、移动中增加文件、回退冲突、篡改暂存、删除和恢复改名前后四次真实子进程中断。306 项实测按 253 和 53 项返回，核对删除、恢复的完整清单。将只读扫描的进度按批次写回，同组临时数据一次删除从 8.23 秒降至 0.34 秒，提交前仍单独核对。此为开发机样例观察。
  - [Windows 组合验收](../../scripts/test_windows_component_tasks.py)传 `--station-catalog`，工具直接调用和三个工作台均实测两页目录预览、私有条目阻止、移除、重复任务、同名冲突及恢复。Edge 已验预览版本与新增入口。修正 PowerShell 解码中文清单时的默认编码问题，[目录示例](../windows-release-layout.md#可恢复删除一个目录)实跑通过。相关 Go 包、B 站标签、`go vet ./...`、主页脚本语法、16 项 Python 构建和分包检查通过。未跑全量 Go 测试，未验真实 Agent 或平台业务，正式实例与发行未变。

- 2026-12-13，2.2 从 `d677dec9` 接续。[永久删除](../../internal/projecttask/purge_windows.go)复用 `server_delete_preview` 和 `server_delete`。默认保留可恢复模式。永久删除要求另授 `permanent`、明确传入 `permanent=true` 和与授权、路径、父目录身份及完整清单绑定的确认值。目录和非空递归仍独立验权。按清单从子项到父目录逐项复核、移除、确认并记账，不发恢复编号。主人可在会话撤权后用 `--inspect-permanent` 查看已确认清单。
  - [Windows 测试](../../internal/projecttask/purge_windows_test.go)已验普通文件、空目录、非空目录、旧授权、错误确认值、同内容替换、私有文件、取消、撤权与新增未计划文件。真实子进程在准备后、移除后未记账、记账后全部或部分完成四种情况下中断，`recover` 只核对，不继续移除。任务持锁期间拒绝抢先结案。移除后未记账且目标消失时保留 `in_progress_or_unknown`。部分完成需重新预览。清单保存在私有账本中，耗时与内存受条目数及内容影响，未验整机断电或超大目录。
  - [组合验收](../../scripts/test_windows_component_tasks.py)传 `--station-catalog`，四包独立构建、工作站识别、工具直调和三个工作台命令行均通过。已验错误确认拒绝、按逆序核对清单、重放不删同名替代文件和撤权后主人查账。E 盘临时项目与 C 盘账本已验两页预览后永久删除目录、默认可恢复目录删除拒绝跨盘、单文件跨盘备份与恢复。Edge 已验预览提示与无自动授权。[PowerShell 示例](../windows-release-layout.md#永久删除的独立授权)改用 .NET 计算摘要后已实跑。相关 Go 包及 B 站标签、`go vet ./...`、主页脚本语法、16 项 Python 构建与分包检查通过。仅用临时合成数据，未跑全量 Go 测试，未验真实 Agent 和平台业务，未部署或发行。

- 2026-12-13，2.2 从 `c6702673` 接续。开发树与远端一致，正式桌面与服务仍从 12 月 12 日的安装目录运行，正式清单为 3 个应用和 16 个工具，无提交号。[普通文件复制](../../internal/projecttask/copy_windows.go)已接入 `server_copy`。`resources` 同根传一个 ID，跨根依次传来源与目标 ID。来源需 `read`，目标需 `create`。先用 `server_read` 的 `length=0` 与 `include_sha256=true` 取得 `resource_version` 和完整摘要。持有原文件句柄，分块写入并回读目标暂存，复查双端授权后以不覆盖方式改名。新副本继承目标目录权限。
  - [Windows 用例](../../internal/projecttask/copy_windows_test.go)已验空文件、中文路径、二进制、同根跨目录、跨根、同内容替换、过期摘要、链接、附加数据流、私有路径、任务绑定与重试、在途取消、两端分别撤权和并发抢占。Windows 在暂存标记待删除期间可能拒绝长路径查询，改为标记前与解除后分别核对。实测子进程复制途中退出后无半成品，未留改名记录时任务保留 `in_progress_or_unknown`。已准备或已改名时退出后，即使原件后来变化，`recover` 也只核对持久记录和副本，分别为 `not_published` 或 `completed`。未验整机断电，尚不支持按复制进度续传。
  - [四包组合验收](../../scripts/test_windows_component_tasks.py)使用 `--station-catalog`，独立工具与三个工作台均实测跨根复制、拒绝反向权限与旧版本、目标无读取权、同名重放保留替代文件。实测独立工具将 33,554,435 字节合成文件从 E 盘复制到 C 盘再复制回 E 盘，原件、两份副本和回执摘要一致。[PowerShell 入门示例](../windows-release-layout.md#跨目录复制普通文件)与 Edge 能力提示实跑通过。相关 Go 包、B 站标签、`go vet ./...`、主页脚本语法和 16 项 Python 构建及分包测试通过。未跑全量 Go 测试。尚未接入真实 Agent 或在线平台，未部署或发行。

- 2026-12-13，2.2 从 `12d9f337` 接续。开发分支与远端一致，正式桌面和服务仍运行于 12 月 12 日的安装目录，正式清单列 3 个应用与 16 个公共工具，未标提交号。[目录复制](../../internal/projecttask/tree_copy_windows.go)新增 `server_copy_preview`，仅需来源列举与读取，`server_copy` 目录模式另验目标新建文件与目录权。非空时显式选择递归并单独核对两端授权。版本绑定来源、原授权和清单，内容摘要覆盖类型、名称、大小与文件摘要。目标盘暂存后复查来源和副本，整体改名且不合并，重新核对目标身份与清单后才回报成功。
  - [私有任务记录](../../internal/pluginhost/jobs.go)按任务版本和上一条记录核对暂存进度。[Windows 用例](../../internal/projecttask/tree_copy_windows_test.go)已验空目录、嵌套、同根与跨根、旧游标、同内容换文件、双端权限、路径重叠、私有条目、硬链接、目录联接、附加数据流、来源增加文件、同名抢占、取消、两端分别撤权及旧记录拒绝更新。真实子进程在首个目录、首个文件、改名前后退出，另验两次改动暂存或成品。`recover` 按记录核对，未改名时返回 `not_published` 并尝试清理已核实的暂存，已改名且完全匹配才回报完成。记录与实物不符时保留并提示结果不明。未验整机断电。暂存创建与记录落盘间非正常退出、外部占用或改动可能留有需人工核对的临时目录。
  - [组合验收](../../scripts/test_windows_component_tasks.py)传 `--station-catalog`，工具直调与三款命令行工作台实测两页预览、复制、逐项比对、重复任务、同名冲突和拒绝旧版本，工作台另验撤销目标授权。独立工具用 E、C 两盘临时目录双向复制 209 项，每次预览按 207 和 2 项返回，完整核对空目录、205 个小文件、一个二进制大文件及 16,777,424 字节的目录总量，往返摘要一致。分页会重复扫描整树，清单驻留内存，逐项写账有开销。已验 [PowerShell 目录示例](../windows-release-layout.md#复制整个目录)、Edge 预览、相关 Go 包与 B 站标签、`go vet ./...`、主页脚本语法、16 项 Python 构建与分包测试。未跑全量 Go 测试，未验真实 Agent 或在线平台，未部署或发行。

- 2026-12-13，2.2 从 `61ff4ef6` 接续。开发树与远端一致，正式桌面和服务仍从 12 月 12 日的安装目录运行，正式清单列 3 个应用和 16 个工具，未标提交号。[普通文件复制](../../internal/projecttask/copy_windows.go)新增可选 `transfer`。不传时继续整件复制。传入时按指定字节数从原件读取，复查来源版本、双方授权、目标父目录身份，回读核验后才确认位置。`partial` 返回下一次完整参数，最后在目标盘组装、校验整件并拒绝覆盖。每步换任务号，传输编号与分段写入共用，已放弃的编号不能重用。
  - [分段传输](../../internal/projecttask/upload_windows.go)与[中断用例](../../internal/projecttask/resume_copy_windows_test.go)已验同根与跨根、更改分段大小、空文件、重复任务、来源替换、目标父目录替换、错误前缀与暂存被改。子进程在分段中途、确认位置落盘后、最终改名前后退出，分别核对未确认尾部、已确认位置和改名结果。`recover` 不重发，分段中断时原任务可能仍显示 `in_progress_or_unknown`，新任务用 `probe` 核实位置。取消保留前缀，显式放弃需核对位置，撤权后主人可预览清理。
  - [组合验收](../../scripts/test_windows_component_tasks.py)带 `--station-catalog`，实测独立项目工具、B 站、抖音和微信命令行分段、核对、重试、拒绝过期偏移、完成及放弃。独立工具将 33,554,435 字节测试文件在 E、C 盘间双向各分四次复制，两端摘要一致。已运行 [PowerShell 示例](../windows-release-layout.md#分段复制普通文件)，Edge 已验组件能力显示。相关 Go 包、工作站组件定向测试、B 站构建标签、`go vet ./...`、前端语法、构建与便携检查共 16 项 Python 测试通过。未跑全库 Go 测试，未验整机断电、真实 Agent 调用和在线业务，未部署或发行。下一项为目录续传。

- 2026-12-13，2.2 从 `676bf8d4` 接续。开发树与远端一致，正式桌面与服务仍从 12 月 12 日的安装目录运行，正式清单为 3 个应用和 16 个工具，未标提交号。独立项目工具 0.1.12 和配套预览在 `server_copy` 的 `directory` 参数外可选传 [`batch`](../../internal/projecttask/tree_batch_windows.go)。按清单顺序分批，默认每批 200 项，可调整。根、空目录及空文件各计一项。已确认条目数和清单前缀摘要与私有正文的字节位置、摘要分开核验。复用传输锁、确认位置记录、撤权后主人清理和最终改名核对。丢失位置用新任务 `probe` 找回，取消保留已确认批次，放弃用最新位置明确 `abort`。
  - [执行层用例](../../internal/projecttask/tree_batch_windows_test.go)已验同根与跨根、中文和空目录、零字节文件、过期位置、暂存改动、来源变更、目标冲突与父目录替换、取消和撤销任一端权限。子进程分别在写入私有正文、保存进度后、组装目录或文件后、最终改名前后退出。核对后舍弃未确认尾部、找回已确认批次或核实已发布副本。未确认的目标盘暂存仍需现场核对。每批重新核验全量来源，最终在目标盘组装完整副本，时间和空间成本见[已运行示例](../windows-release-layout.md#按清单分批复制目录)。
  - [组合验收](../../scripts/test_windows_component_tasks.py)带 `--station-catalog`，实测独立工具及 B 站、抖音、微信工作台命令行分批续传、调整项数、跨进程核对、重复请求、拒绝过期位置、完成及放弃。独立程序将 7 项共 16,744,456 字节的测试目录在 E、C 盘间双向各复制四批，已核对内容摘要和空目录。Edge 已验按预览版本显示能力。相关 Go 包、工作站组件定向测试、B 站构建标签、`go vet ./...`、前端语法及 16 项 Python 构建和便携检查通过。未跑全库 Go 测试，未验整机断电、真实 Agent 自主调用及在线业务，未部署或发行。下一项为重命名和移动。

- 2026-12-13，2.2 从 `bb792379` 接续。开发树与远端一致，正式桌面和服务仍从 12 月 12 日的安装目录运行，清单列 3 个应用和 16 个工具，未标提交号。项目工具 0.1.13、抖音和微信 0.1.13、B 站 0.2.13 的命令行预览新增[重命名与同卷移动](../../internal/projecttask/relocation_windows.go)。同父目录 `server_rename` 需 `rename`，不同父目录 `server_move` 需 `move`，并复查来源读取、目标创建、目录列举和建目录及两端递归权。旧授权不增加新权限。文件先取读取版本及完整摘要，目录先核对复制预览清单。两端固定父目录，按句柄改名且不覆盖，完成后再查实际身份、摘要、清单与原位置。
  - [Windows 用例](../../internal/projecttask/relocation_windows_test.go)已验普通文件和嵌套目录改名、同根与跨根移动、中文路径、空目录、二进制、过期版本、权限不足、取消、双端撤权、联接和硬链接、重试与冲突。子项在途改变后仅当原位置空闲且授权有效时移回原对象。子进程在改名前后退出，原任务 `recover` 可核实 `not_moved` 或 `completed`。双侧占用、父目录替换、原件同内容替换或清单改变时保留结果不明，不自动重发。
  - [组合验收](../../scripts/test_windows_component_tasks.py)带 `--station-catalog`，独立工具与三款工作台实测文件和目录改名后重新取版本、跨授权根移动、身份保持和重复请求，工作台另验会话收窄权限。Edge 已验能力显示，[PowerShell 示例](../windows-release-layout.md#重命名和同卷移动)运行通过。E 盘到 C 盘的文件与目录移动均实测返回 `same_volume_required`，来源摘要不变、目标为空。当前不支持仅大小写变更。相关 Go 包、工作站组件定向测试、B 站标签、`go vet ./...`、前端语法和 16 项 Python 构建及便携检查通过。未跑全库 Go 测试，未验整机断电、真实 Agent 和在线业务，未部署或发行。下一项为跨卷移动。

- 2026-12-13，2.2 从 `56c42bc8` 接续。项目工具 0.1.14、抖音和微信 0.1.14、B 站 0.2.14 预览已验[跨卷移动](../../internal/projecttask/volume_move_windows.go)。工具在目标卷暂存、核对清单并无覆盖改名，重新核验副本并保持目标条目打开，复核两端授权、来源版本后从子项开始移除原件，逐项保存已确认数量。新对象使用目标位置权限。回执区分原件保留、部分移除和全部移除。`recover` 只核对和清理已确认的暂存，不自动移除原件。接续须新任务号、原调用方、程序、授权、参数及两端清单相符。移除后未能持久记录时保留结果不明。目录可恢复删除仍限同卷。
  - 设置 `AHS_TEST_MOVE_ROOT` 指向另一个卷上的测试目录，运行 [TestVolumeMove](../../internal/projecttask/volume_move_windows_test.go) 及项目工具包测试。已验文件与目录中断、接续中再次中断、等内容替换、同名冲突、清单变动、占用、取消、两端撤权及并发核对。工作台、B 站构建标签、任务协议、宿主、文件与工作站相关测试、`go vet ./...`、前端语法及两组打包脚本测试通过。未跑全仓 Go 测试。
  - [独立进程测试](../../scripts/test_windows_component_tasks.py) 带 `--station-catalog --move-root`，四个临时构建均通过 C、E 盘双向移动、内容和摘要核对、重放及工作站目录识别。实跑[操作示例](../windows-release-layout.md#跨卷移动和中断接续)及 Edge 组件状态检查。证据限本机 Windows 隔离目录、命令行调用和状态展示。大目录受目标盘空间和可用句柄约束。未验真实 Agent 决策、平台业务和发行下载，未部署或发布。下一项核对工作站进程权限。

- 2026-12-13，2.1d 从 `6174151a` 接续。修正[主聊天进程](../../internal/station/local_process_tools.go)列表、状态、读取、取消共用完整结果及[后续任务](../../internal/station/local_task_followup.go)缺少原工具授权复核的问题。进程正文绑定主人、家目录授权版本与工具授权版本。列表和取消仅返回状态，检查点不回放旧正文。已取得正文的回合在撤权后失效。进程权限仍有效时，暂停家目录的主人可在新回合核对状态和取消，重新授权不恢复旧正文。工具授权版本变化也会使旧输出失效。旧记录原样保留。
  - [Windows 隔离进程测试](../../internal/station/local_tools_windows_live_test.go)使用临时复制的运行器和合成工作区，实际启动、读写、同号重试、暂停后停止、迁移重开与新任务均通过。首次把旧回合继续用于查询被拒绝，已拆分断言验证旧回合不可用及新回合只能查状态。[记录测试](../../internal/station/local_process_tools_test.go)覆盖旧记录、创作者拒绝及暂停后控制。[后台续办测试](../../internal/station/local_task_followup_test.go)覆盖文件或进程权限关闭、重新开启和模拟模型调用中撤权。工作站相关回归、任务与进程相关测试、`go vet ./...` 通过。未跑全仓 Go 测试，未调用真实模型或微信，未部署。独立项目工具尚未开放进程执行。下一项核对其隔离运行器和调用权限。

- 2026-12-13，2.1d 与 2.2 从 `5705a0b0` 接续。复核开发树匹配远端，正式运行仍是主目录 `dist/release` 下 12 月 12 日启动的桌面和服务进程。清单含 3 个应用、16 个公共工具，无可核对的源码 SHA。[项目工具](../../internal/projecttask/process_windows.go) 0.1.15、抖音和微信 0.1.15、B 站 0.2.15 已验临时副本隔离执行。[构建器](../../scripts/build_windows_component.py)从已校验的嵌入式 Python 压缩包准备运行时，将其和 Windows 隔离脚本编入工具程序，工具包仍为四个文件。直接 `go build` 的调试工具缺少运行时，会拒绝执行。未加入外部二进制。
  - 新增 `execute`，须与 `list,read,recursive` 同时有效。按 `server_copy_preview` 的来源、版本和摘要核验项目子目录，仅挂载临时工作副本和只读运行时。参数用摘要绑定，退出回执含实际退出码、标准输出和错误输出的字节数、摘要。调用方可按需调整超时与输出分页，复查原任务、程序、调用方、会话、授权、根和完整日志摘要。工作台最初按 JSON 字节比较，账本调整键顺序导致误拒，改为按字段核对后通过。程序正常结束清理临时副本，私有日志按任务保留。
  - [Windows 组合测试](../../scripts/test_windows_component_tasks.py) 带 `--station-catalog --move-root`，四个临时包在不依赖全局 Python 的环境实测中文 Python 程序、项目模块导入、项目原件和未授权文件拒读、只读拒绝执行、按原任务号查询与重放、输出续读和其他会话拒绝。直调和 B 站工作台另验运行时取消、撤权与停止回执。直调另验非零退出、超时、超过 64 KiB 的二进制输出和日志篡改拒绝，临时 Go EXE 实测中文参数与输出。原文件操作、C 与 E 盘双向移动、目录识别通过。Edge 验证能力展示和未自动授权，实跑文档 PowerShell 示例。
  - [执行参数及副本测试](../../internal/projecttask/process_windows_test.go)、受影响 Go 包和工作站相关用例、B 站构建标签、`go vet ./...`、前端语法、隔离运行器、音乐策略及两组构建检查通过。未跑全仓 Go 测试。提交调用等到进程退出，可用另一调用查询或取消。未验整机断电、强制终止后的完整清理和结果恢复。当前不自动写回副本，不含宿主调用或真实模型、平台、部署、发行验收。接续工作站批准和登录会话绑定。

- 2026-12-13，2.1d、2.2 工作站接入独立项目工具的只读操作。
  - [主人批准与停用](../../internal/station/native_project_windows.go)由[工具详情页](../../internal/stationui/static/local-home.js)发起。核对包索引、CLI 协议、版本、清单与程序摘要，按主人、家目录版本和所选入口分配独立会话。停用后再次批准会更换授权。移走工具包后仍可停用。原宿主安装、启用与独立批准分开。
  - [前台调用](../../internal/station/native_query_windows.go)绑定登录、工具授权、对话来源和应用挂载。主聊天、B 站和抖音分别限定本入口的 projects。程序接收请求，工作站按同一授权版本重算查询并逐字节核对回执，回复前复核授权。模型查询工具状态时只显示当前会话的授权结论。没有给微信、后台续办、写操作或进程执行新增权限。
  - [Go 组合测试](../../internal/station/native_project_windows_test.go)在临时目录使用实际构建的项目工具。已验未批准拒绝、跨入口同名文件隔离、状态、列表、读取、搜索、伪造结果拒绝、撤权、过期批准、重启、缺包及清单变化。模拟模型发现并调用真实程序，取得文件内容后撤权，聊天返回 409 且未写入回复。重启时不加载创作者登记，确认即使保留批准也拒绝抖音调用。旧入口和权限回归通过。
  - [Edge 组合测试](../../scripts/test_windows_component_availability.py)使用隔离工作站与四个临时预览包，验证信任确认、批准、刷新、停用和原 Python 示例安装。原生包接入用例已纳入[组合脚本](../../scripts/test_windows_component_tasks.py)的工作站检查。工作站相关用例、独立目录授权与查询、插件宿主、工作站前端及服务入口测试、`go vet ./...`、前端与脚本语法检查通过。未跑全仓 Go 测试或完整命令行组合矩阵。未用付费或真实模型，未验真实平台、正式部署或发行。接续写入授权与可恢复任务。

- 2026-12-13，2.1d、2.2 从 `14bcfbf3` 继续。正式运行进程仍为 12 月 12 日启动的旧版本。开发树项目工具更新至 0.1.16，三个应用预览版本未变。
  - [工具详情](../../internal/stationui/static/local-home.js)和[主人授权](../../internal/station/native_project_windows.go)为主聊天、B 站及抖音分别选择 `server_mkdir`、`server_write`、`server_edit`。默认只读。旧版、缺声明及缺写权限的包继续提供原有查读。参见[接入步骤](../windows-release-layout.md#工作站批准独立项目开发工具)。
  - [工作站调度](../../internal/station/native_change_windows.go)按授权生成模型可见清单，按原请求、授权、操作和规范化参数摘要绑定任务号。在聊天记录中只保存写入任务引用。查询续传位置单独取最新进度。[独立工具](../../cmd/project-tool/main_windows.go)使用专用管道向工作站确认提交。工作站复查登录、应用、请求来源、批准与目录，[执行层](../../internal/projecttask/changes_windows.go)在锁内再核对登记。工作站按实际账本和新成品复核回执。原终端独立调用仍收发一条请求和回执。
  - [工作站组合用例](../../internal/station/native_change_windows_test.go)在临时目录运行真实 Tool.exe。主聊天已验中文多层目录、新建、按摘要局部编辑、冲突保护和跨重启二进制续写。B 站仅授新建，拒绝建目录、编辑和跨入口查账。抖音只读，拒绝新建。暂存后模拟退出登录，未生成目标，暂存已清理。重启后恢复请求只查原任务，不能重做写入。模拟模型从聊天接口发现工具并新建文件，返回摘要与实物一致，重放同一请求保留后续人工修改。
  - [管道测试](../../cmd/project-tool/commit_windows_test.go)验证断开及错误确认拒绝。[执行层用例](../../internal/projecttask/guarded_windows_test.go)核验登记变更、重复执行防护、伪造回执和成品被替换。首次重启查账发现只核对历史的请求没有绑定会话，修复后复测通过。[Edge 组合](../../scripts/test_windows_component_availability.py)验证只读默认、写权限选择、刷新、取消入口和停用。真实构建覆盖工作站与四个独立包。项目执行、任务协议、工作站界面和服务入口整包测试，工作站相关回归、CLI 用例、六项构建测试、`go vet ./...`、JS 与脚本语法检查通过。
  - 未跑全仓 Go 测试、完整三工作台命令行矩阵、真实模型、平台或部署与发行。此次工作站只查历史任务，未验证强制结束进程后恢复，重新批准后无法通过新会话继续查询旧记录。下一项为取消与中断核对。

- 2026-12-13，2.1d、2.2 从 `0a295905` 接续。项目开发工具预览升至 0.1.17，三工作台版本不变。正式运行目录未更新。
  - [工作站任务入口](../../internal/station/native_task_windows.go)按当前批准、入口、主人、原会话与仍可见的请求版本分页。工具详情可查进度，0.1.17 可请求取消或确认进程退出后核对中断。`project_workspace_task` 默认只查原回执。回放原请求时禁止恢复。取消请求不代表任务已经停止，不能撤销已提交的文件。
  - [工具执行层](../../internal/projecttask/changes_windows.go)核对原任务绑定。[最终改名核对](../../internal/projecttask/recovery_windows.go)在恢复前与工作站重新确认来源、登录与授权。常规 Tool.exe 已验[分段编辑和放弃](../../internal/station/native_change_windows_test.go)。[中断用例](../../internal/station/native_task_windows_test.go)用 Go overlay 单独构建并批准带故障注入的临时程序，正式源码不含强退开关。已验提交前并发请求取消并确认无成品、跨入口拒绝、原件移开后重启恢复、恢复前撤权保持现场、成品已就位时确认成功、目标冲突时保留现场和重复核对。已验分页、清空来源会话和停用后拒绝。
  - [Edge 检查](../../scripts/test_windows_component_availability.py)使用隔离工作站与四个临时预览包。空列表走本地接口，非空列表与按钮使用模拟回执。工作站相关用例、项目工具与任务协议相关用例、会话检查点、前端、六项构建测试、`go vet ./...`、JS 和 Python 语法检查通过。扩大范围时 `TestLocalConversationPolicyKeepsSourcesWithoutApplicationProtocols` 报微信提示缺少“未来事项与提醒”和 `agent_task`。通过 Go overlay 排除本轮新增的会话查询文件后仍复现，单列为既有失败，未修改模型提示。
  - 未跑全仓 Go 测试与完整三应用命令行矩阵。无最终改名记录、整机断电和跨批准旧任务恢复未验，未调用真实模型或平台，未部署、未发行。下一项核对更换批准后的历史任务与暂存归属。

- 2026-12-13，2.1d、2.2 从 `40ad6211` 接续。开发分支在工作站新增旧授权下的任务核对，独立命令行协议和四个组件版本未变。正式程序仍为 12 月 12 日启动的版本。
  - [任务归属记录](../../internal/companion/local_project_history.go)按批准和工具授权版本保存核对所需的标识、程序摘要和操作，不复制对话、项目路径和写入内容。[主人历史入口](../../internal/station/native_history_windows.go)按原主人、入口、会话与仍可见的来源版本分页。核对时检查旧授权已撤销、任务号、操作参数摘要、程序及目录版本。旧程序不启动，未向模型提供这个入口。
  - [失效任务核对](../../internal/projecttask/retired_windows.go)仅从私有账本读取历史摘要。首次分段任务可申请[清理预览](../../internal/projecttask/cleanup_windows.go)，确认绑定本次登录、批准与工具授权、原任务和暂存文件。仅移除核对过的私有正文。传输锁被占用、进入最终改名、缺少凭据、身份或来源变化时不清理。
  - [Windows 组合测试](../../internal/station/native_history_windows_test.go)用临时 Tool.exe 和合成会话验证重批、停用、重启后原包不在目录、旧任务分页、主聊天与 B 站隔离、同上传编号多会话、过期确认和重复清理拒绝、清空来源与家目录授权身份变更。清理后其他上传及项目原件仍在，旧登记未恢复。另用临时故障注入程序在分段编辑最终改名移开原件时退出，停用后两个相关任务均无法清理，原件、待提交文件和分段暂存仍在。
  - [Edge 用例](../../scripts/test_windows_component_availability.py)验证停用后打开历史、空列表接口，非空列表、预览字节数、勾选后确认和清理反馈用模拟回执验证。工作站相关回归、会话及检查点、项目上传与清理、前端、CLI 相关用例、六项构建测试、`go vet ./...` 和 JS、Python 语法检查通过。上轮记录的微信提示词既有失败本轮未复测。未跑全仓 Go 测试、完整三应用命令行矩阵、真实模型、真实平台、部署或发行。
  - 旧版仍能按原批准和可见请求匹配的记录在更换批准时尝试补记，未验证跨旧版安装迁移。旧批准依据已丢失、已清空来源和无法证明归属的文件不会自动认领。旧任务无法凭历史记录恢复文件或继续写入。下一项接入普通文件可恢复删除和原位恢复。

- 2026-12-13，2.1d、2.2 从 `b4d4b7a9` 接续。独立项目工具预览更新至 0.1.18。三个工作台预览版本不变，正式进程仍为 12 月 12 日启动的版本。
  - [入口授权](../../internal/station/native_project_windows.go)按清单和版本分别开放删除与恢复。旧版、新建和编辑授权没有新增权限。[模型入口](../../internal/station/native_change_windows.go)仅列出获准操作和相应参数。恢复按同一批准、入口、原任务、路径及完整摘要执行，提交前重查来源。[执行层](../../internal/projecttask/changes_windows.go)拒绝目录、永久删除和额外参数。[删除中断核对](../../internal/projecttask/recycle_windows.go)在复查副本后再次确认登录与权限。旧记录按原参数核对，只有主人历史页可以查看核验通过的旧副本位置。
  - [工作站组合测试](../../internal/station/native_recycle_windows_test.go)用临时 Tool.exe 与合成会话验证主聊天删除并恢复中文二进制文件，B 站仅准删除，抖音仅准恢复。已验过期摘要、错误路径、同名冲突、重复删除防护、跨入口拒绝、提交前退出登录、重启查账、恢复后副本消耗和停用后主人查回另一入口的副本。模拟模型经聊天发现工具，获得任务号再发起恢复。[受控工具用例](../../internal/projecttask/guarded_windows_test.go)验证副本被等长替换时回执复核失败且不能恢复。
  - 另用临时故障注入程序验证取消保留原件、删除准备阶段退出、移除原件后退出并重启和恢复成品已就位时退出。核对前模拟撤权均保留待查状态。重新核对后确认原件未删、删除完成或恢复成功，重复核对未再执行删除。
  - [Edge 组合检查](../../scripts/test_windows_component_availability.py)验证两项默认未勾选、分别勾选、保存与取消入口，未通过界面操作真实项目。工作站相关回归、项目回收、上传清理、提交中断、CLI 与任务协议相关用例、工作站前端、六项构建测试、`go vet ./...` 和 JS、Python 语法检查通过。此前微信提示词既有失败未复测。未跑全仓 Go 测试或完整三应用命令行矩阵，未调用真实模型或平台，未部署、未发行。下一项为同卷目录预览、删除和恢复。

- 2026-12-13，2.1d、2.2 从 `98a5f734` 接续。项目开发工具 Windows 预览为 0.1.19，三个应用版本未变。正式目录仍为 12 月 12 日构建，未部署。
  - [入口权限](../../internal/station/native_project_windows.go)将文件、目录、递归分开。工作站用[目录预览](../../internal/station/native_query_windows.go)分页核对清单，工具返回后再按同一授权复核。主聊天、B 站和抖音各自选择权限。新工具按目标类型核对授权，旧工具与旧授权不增加目录操作。跨卷不移动目录，工作站仍拒绝永久删除。[使用说明](../windows-release-layout.md#通过工作站核对和回收目录)与工具包内说明已更新。
  - [工作站测试](../../internal/station/native_tree_windows_test.go)使用临时构建的 Tool.exe 和合成会话。主聊天处理含中文、二进制文件和空子目录的多层目录，B 站只准空目录，抖音仅准普通文件。已验首次查 1 项再按 10000 项续查、清单和游标失效、拒绝目录联接、跨入口与跨卷拒绝、提交前撤权、重启查账、同名保护、按清单原位恢复和停用后主人查回副本。模拟模型经主聊天发现查询和写入工具，完成空目录预览、删除和恢复。
  - 临时故障注入验证移动前、回收后及恢复后退出。核对前撤权或确认期间子文件变化时保留待查，重复核对不重复移动。回归发现 Windows 独占目录句柄不能重复打开，已改为在[原句柄上确认后读取清单](../../internal/projecttask/tree_move_windows.go)。修正后复跑四项工作站目录测试、执行层目录权限和中断相关用例，均通过。
  - [Edge 检查](../../scripts/test_windows_component_availability.py)验证默认关闭、按入口保存、递归联动和取消。工作站其余相关回归、项目工具、前端和任务协议相关测试、六项构建测试、JS 和 Python 语法、`go vet ./...` 通过。未复测此前微信提示词既有失败，未跑全仓 Go 测试和完整三应用命令行矩阵。未调用真实模型或平台，未发布。下一项为工作站永久删除的单独授权和预览。

- 2026-12-13，从 `828f8e45` 接续 2.1d、2.2。项目工具 0.1.20，应用版本未变。用户清除持续目标时本批次已在回归，本次记录验证结果，未启动下一项。
  - [工作站入口](../../internal/station/native_project_windows.go)单独授权文件、目录及递归永久删除，默认关闭。Edge 已验勾选、风险确认、保存和撤销选择。工具按[执行层](../../internal/projecttask/purge_windows.go)核验预览和逐项确认，工作站在两项之间允许取消和撤权。旧授权下主人可查看已确认移除的清单，无恢复编号。
  - [组合测试](../../internal/station/native_purge_windows_test.go)以临时 EXE 和合成项目验证文件及多层目录、分页、旧清单与跨入口拒绝、重复请求查原任务、重启和主人查账。模拟模型经主聊天完成预览和提交。故障注入覆盖移除前、移除后未记账和已记账退出。部分完成仅重新预览剩余项，未确认的移除保留待查。两项间取消或停用后未继续移除。工作站相关回归、执行层和前端相关测试、六项构建检查、JS 与 Python 语法和 `go vet ./...` 通过。
  - 未跑全仓 Go 测试和三应用完整 CLI 矩阵，既有微信提示词失败未复测。没有调用真实模型或平台，未部署和发行。正式程序为 12 月 12 日 20:45 的构建，正式目录 manifest 的修改时间为 12 月 1 日，未提供 Git SHA。

- 2026-12-13，从 `6a8af844` 恢复。复核开发树、远端、正式运行版本及 [Windows 构建入口](../../scripts/build_windows_component.py)。原生应用 3 个与项目工具可分别构建，B 站 0.2.15 仅有命令行评论入口。重新排序后先交付独立工作台和双 AI，保留原验收范围。正式程序未替换，未发行。

- 2026-12-13，P1 从 `20061e7b` 接续。B 站 Windows 开发预览 0.2.16 新增[桌面入口](../../cmd/application-workbench/desktop_windows.go)与[内嵌界面](../../internal/stationui/static/creator-workbench.html)。[本机服务](../../internal/workbench/desktop/server_windows.go)按窗口会话复核来源，默认通过本机 Microsoft Edge 应用窗口打开，保留原 CLI。不需要工作站、全局 Python 或另一应用。未改变正式安装。
  - [独立包测试](../../scripts/test_bilibili_desktop.py)通过构建脚本生成四文件包，用临时目录和清空 PATH 的进程启动。另将四文件压成 ZIP 解压到含中文和空格的目录，核验清单与程序后复跑 CLI 和无头 Edge。已验示例、主评论最新与最热、楼中楼、双栏分页、合成 JSON 导入、正文按纯文本显示、错误文件保留旧内容、重新加载及关闭窗口后进程退出。已查看实测桌面截图。Go 测试核对无参数分派、来源与窗口凭据。应用带标签及默认构建相关测试、六项构建检查、JS 语法、相关标签 vet 与 `go vet ./...` 通过。
  - Edge 测试通过 `--desktop-stdio` 取得临时本机地址，未人工双击验证系统拉起 Edge，未验全新机器与账号登录。没有调用平台或模型，未对外发布。下一项为 P2，独立 AI 与草稿优先，紧接工作站代调。

- 2026-12-13，P2 从 `b0d9f244` 接续，B 站 0.2.17。[工作台后端](../../internal/workbench/assistant/ai_windows.go)支持独立 DeepSeek 和 OpenAI 兼容接口、角色、连接测试与生成。免密兼容客户端只允许显式本机回环地址和端口。[应用私有记录](../../internal/workbench/assistant/store_windows.go)使用当前用户 Windows DPAPI，更新前复核版本。页面不接收保存过的密钥。未改变正式安装。
  - [独立包 Edge 测试](../../scripts/test_bilibili_desktop.py)真实运行两次临时 EXE，使用合成评论和本机模拟模型。测试连接只读模型列表。选楼中楼生成时核对模型收到角色、目标及主评论，未带入手写草稿。建议不覆盖编辑框，采用、修改、保存后重启读回，清除密钥成功。已检查较矮窗口截图和原 CLI 兼容。
  - [执行层测试](../../internal/workbench/assistant/ai_windows_test.go)验证拒绝强制继承、阻止密钥随服务地址更换、加密记录、手工修改冲突和配置变更阻止迟到结果。模型客户端、带标签应用和工作台、默认应用相关 Go 测试、前端语法、六项构建测试、相关标签 vet 与 `go vet ./...` 通过。未跑全仓 Go 测试。未用真实密钥、外网模型、平台登录或发信。尚未验证工作站代调、真实账号、手工双击、正式部署或发行。

- 2026-12-13，P2 从 `ac950dac` 接续，B 站 0.2.18。[工作站授权和代调](../../internal/station/workbench_ai_windows.go)、[同机连接](../../internal/workbenchlink/link_windows.go)与[工作台设置](../../cmd/application-workbench/bili-ui/assistant.js)已接通。主人在“设置 → 角色与模型”允许 B 站连接。工作台选择来源及继承并保存。保持本机草稿，切换时停用旧建议。独立模式拒绝继承，凭据只在对应服务中使用。
  - 工作站只接受本机状态查询和 B 站草稿请求，检查主人会话、身份、授权、请求时效及重复 ID。连接记录用当前用户 DPAPI 保存，传输双向加密，绑定单次授权和请求。信任范围是同一 Windows 账号下能取得连接凭据的进程，未做程序签名认证。切换时更新不含凭据的版本号，工作站在模型调用、重试及结果返回前核对。已提交给服务商的请求无法撤回。
  - [双进程 Edge 联调](../../scripts/test_bilibili_station_ai.py)使用临时工作站服务、独立 B 站 EXE、隔离用户目录和本机模拟模型。未授权时保存失败。连接测试未调用生成。工作站密钥未出现在应用保存响应中，合成主角色标记只在继承开启时出现。生成期间撤销，旧建议未返回，人工草稿跨重启保留。新授权需重新保存。另一进程切到相同地址、相同模型的独立配置后，旧请求返回 503 未再重试。切回时显示先前继承偏好，工作站退出后独立密钥仍可生成。
  - 连接包、工作站模型与界面、工作台及应用相关 Go 测试、两端 JS 语法、六项构建测试、标签 vet 和 `go vet ./...` 通过。未跑全仓 Go 测试。工作树有改动时基础包构建按原规则停止，提交后复验正式构建流程。未接真实账号、付费模型或平台写入，未改正式安装，未发行。下一步补任务来源及用量，进入 P3。

- 2026-12-13，P2 双包复验。使用 `abb61e91c97e3db7afd7dbb0073cae0ca822b9ef` 干净开发树的 `Build-Desktop.ps1 -Target BaseStation` 及 `-Target Application -ComponentId bilibili` 本地构建，两个 ZIP 均存于开发树 `dist/previews`，不进入 Git。
  - `BaseStation-Windows-x64-abb61e91.zip`，SHA-256 为 `61bb53d8bf3dcdbd8ebe470c9bcfbd042e4a078c758f3c5e306df4f3cf7a4e67`。工作站清单为空应用、空公共工具，包检查和迁移清单通过。解压后由 [基础包测试](../../scripts/test_windows_base_station.py) 启动两次服务，核对本机身份、家目录和离线消息保留。
  - `App-bilibili-0.2.18-Windows-x64-abb61e91.zip`，SHA-256 为 `fceb8a998a19c24158fd0b521f8ab9771cc5971d56b88f160ffcd9dd76a341bb`。解压后仅有程序、应用清单、能力清单、使用说明。独立运行命令行和 Edge 桌面，核对评论、独立模型建议和草稿重启读回。
  - 两包分别解压到带中文及空格的不同临时目录。[双进程测试](../../scripts/test_bilibili_station_ai.py) 指定 `--package` 为基础包解压目录、`--exe` 为独立 Bilibili.exe，复验上一条的授权、继承、撤销、重启、切换和重试。使用真实包内服务和工作台程序，Edge 自动化打开页面，模型与数据均为合成。未人工双击、未在全新 Windows 虚拟机测试，未替换正式程序，未上传发行。旧正式工作站暂不含授权入口。

- 2026-12-14，P2 接入现有 UI，转入 P3。核实正式服务内嵌的创作者页面、样式、账号等组件，主脚本匹配 `563d67e5`，保留开发分支的角色读取及导出更新。B 站独立版 0.2.19 移除单独的 HTML 和蓝色样式，改用[同源资源](../../internal/stationui/static/creator_assets.go)和 [独立入口](../../cmd/application-workbench/bili-ui/app.js)。总览、回合、作品和设置沿用原侧栏与布局。评论直接使用原有排序、展开和加载更多，草稿在目标评论下编辑。账号、平台动作、应用聊天及发布尚未接通。
  - [生成记录](../../internal/workbench/assistant/generations_windows.go)按本机用户和应用加密保存。执行回合展示任务 ID、作品、评论、来源、模型、配置和角色版本、继承及状态。总览按日期和来源显示已回报用量，断连或中断时保留未知信息，不查工作站余额。旧工作站只返回建议时无法补记用量。当前离线输入没有账号，尚未实现按真实账号分区。
  - [独立版桌面测试](../../scripts/test_bilibili_desktop.py)比对 HTML、CSS、主脚本与原工作台源码字节，核对四个导航入口、导入、排序、楼中楼、草稿和重启后未报告用量。[双进程测试](../../scripts/test_bilibili_station_ai.py)检查同一模型不同来源、撤销和旧请求重试拦截。六条记录中四条成功，模拟模型每次回报输入 30、输出 7，合计 148 Token。确认历史响应不含测试密钥、评论、角色或建议正文。修复设置页快速切换及立即返回的两个读取竞争问题。
  - 实际 Edge 检查界面。工作站原有回复可见性、批量草稿滚动与空间清理三组浏览器回归通过。相关 Go 测试、两种构建的 vet、前端 JS 语法与六项分包测试通过。未跑全仓 Go 测试。未连接真实模型与平台，未改正式安装，未发布。按现有 UI 继续 P3。

- 2026-12-14，独立包界面与用量复验。以 `93bb6dcb9fed94925e638cd730c8a0c41a032c1f` 干净开发树构建，`dist/previews` 本地留存两包，未替换正式运行版。
  - `App-bilibili-0.2.19-Windows-x64-93bb6dcb.zip`，SHA-256 为 `5dd66258e23cbb31b7d91ed5f90441da4b0d6fdfd63de65936f22ef785d8ac68`。独立解压后复验 CLI、Edge 四项导航、页面资源与工作站共用源码、回复链及独立草稿。合成数据界面截图存放在本机 `dist/previews/cw-93bb6dcb`。
  - `BaseStation-Windows-x64-93bb6dcb.zip`，SHA-256 为 `5e5a4d95d3bcdd2d5f8f83b76ba6dafd366a646c89762fba0f19ec818ba1711e`。基础包清单为空应用、空公共工具，迁移清单校验通过。解压后两次启动服务，身份与离线消息保留。与独立包在不同目录运行，复验授权、继承、切换、撤销、重启、生成记录和分来源 Token 总量。实际进程使用模拟模型。下一项按 P3 接入原账号界面和作品。

- 2026-12-14，P3 · B 站独立桌面 0.2.20。[登录、本人视频查询与楼层读取](../../internal/workbench/biliplatform/)和 [SQLite 快照](../../internal/workbench/browsecache/)供工作站和独立包共用。[独立应用](../../internal/workbench/bilidesktop/)通过原账号页扫码或导入 Cookie，显式核验登录或刷新本人作品和评论。快照正文与凭据按当前 Windows 用户加密，索引含 UID 和作品号。切换账号时更换模型配置版本，拒绝旧请求，保留各自的已保存草稿。离线文件和示例仍单独使用。修复账号页返回按钮，刷新成功后清除旧排序与楼层缓存。包内说明见 [Windows 布局](../windows-release-layout.md)。
  - [独立桌面回归](../../scripts/test_bilibili_library.py)用 Go 构建覆盖文件仅替换平台 HTTP 传输，在临时目录启动真实 EXE 和 Edge。合成扫码、核验及返回设置、刷新视频、主评论及楼中楼、保存草稿通过。模拟楼层 `12006` 和作品数量不符时保留旧快照。重启后浏览及展开零平台请求。两个合成账号使用相同作品与评论编号，换号不可见对方草稿，断开后作品隐藏，重新连接原账号可读回。
  - 工作站相关 B 站与缓存、应用入口、助手、界面和模型等 Go 测试，四个改动脚本的语法检查、六项构建测试、标签 vet 和 `go vet ./...` 通过。独立 CLI、Edge 离线与双来源 AI、工作站回复可见性、草稿滚动和空间清理通过隔离回归。未跑全仓 Go 测试。平台返回、模型均为模拟，未接真实账号或确认真实可见数量、分页、限流和手机扫码，未付费、外发、部署或发布。真实平台隐藏和删改可能使条数不一致，此时提示同步失败并保留上次快照，不能据此断言已取得全部平台评论。

- 2026-12-14，P3 · 核验上批 `938f6849` 的 `App-bilibili-0.2.20-Windows-x64-938f6849.zip`，SHA-256 为 `7ac5ab751f3045fd4ee115efce6ab3940bbeacb709801df681cea96963f7012d`。临时解压后的 CLI、Edge 页面和离线草稿通过，本机截图在 `dist/previews/cw-938f6849`。
- 2026-12-14，P3 · 0.2.21 复用[原播放器](../../internal/stationui/static/creator-workbench-player.js)、作品简介、号主备注、作品用量和导出按钮。[共用媒体读取](../../internal/workbench/biliplatform/media.go)保留封面和视频地址校验、备用线路和分段读取。[独立端](../../internal/workbench/bilidesktop/media_windows.go)刷新作品时缓存封面，点击播放才核验账号、视频编号、作者和分 P。应用不持久保存视频。旧媒体地址随登录切换失效。号主备注按账号与作品加密保存，旧版本不能覆盖另一窗口的新备注。AI 草稿请求带入已保存的本作品备注，更新工作站基础包后可用于代调。旧工作站代调不保证接收新增字段。
  - [合成平台回归](../../scripts/test_bilibili_library.py)通过。测试用 FFmpeg 生成 16 秒 MP4，真实 Edge 播放、暂停并跳至片尾。重启后从本机读取封面、简介、备注和楼层，无平台请求。已验保存、导出两条评论不含备注、同作品编号切号不带入旧备注。`--package` 指向临时工作站并连接模拟模型，验证关闭继承时模型收到本作品备注，未收到工作站人格和本机手写草稿。开发测试需要 FFmpeg，独立程序播放不依赖全局 FFmpeg。
  - [Go 回归](../../internal/workbench/bilidesktop/library_windows_test.go)已验指定字节范围、跨站与过期地址拒绝、作品归属变化拒绝、备注写入冲突。相关工作站、应用、连接和界面 Go 测试、两种构建的 vet、四个 JS 语法、六项构建测试、独立 CLI、Edge 离线和双来源 AI 回归通过。未跑全仓 Go 测试。平台和模型使用合成响应，未验真实账号、线上的封面与视频线路、大目录性能、连续播放中跨进程断开或真实付费推理。未外发、部署或发布。

- 2026-12-14，P3 · 上批 `6a1b46eb` 的 Windows x64 两个本地预览包分别解压验证。基础包空组件启动两次，工作台独立 CLI 和桌面通过，组合后接入模拟模型，验证授权、继承、撤权、重启与切换。`BaseStation-Windows-x64-6a1b46eb.zip` 的 SHA-256 为 `b3eea4bbe1a09fbc05d08fcda33a7a8744ac8fcec786b079ade3bb634ead03c5`。`App-bilibili-0.2.21-Windows-x64-6a1b46eb.zip` 的 SHA-256 为 `c4d7b1438e7d817e549442cc1b417dbd9dbb67c0881a0eed77953e51650ff191`。
- 2026-12-14，P3 · B 站 0.2.22 复用「作品与发布」的「一键回复」、批量进度、楼内编辑与草稿导航。[筛选逻辑](../../internal/workbench/bilibili/review.go)只读已同步快照，选尚未回复的主评论和直接回复号主的文字楼层。排除已回复、本人、作者不明和无文字目标。0.2.21 及更早版本升级后请先点「刷新评论」。[审核任务](../../internal/workbench/assistant/review_windows.go)核对确认时展示的数量、模型及来源，逐条请求并复用加密草稿和用量记录，取消、失败或退出保留已保存部分。补写只处理缺少正文的项目，切换来源或登录后须重新核对。工作站代调批量任务需要同批基础包，按实际模型版本及继承时的人格版本复核。单条工作台草稿保留原接口。
  - [独立审核实测](../../scripts/test_bilibili_review.py)以临时 EXE、真实 Edge、模拟平台和模型运行。三条目标生成一条后重载页面并取消，人工修改、保存全部、注入 HTTP 400、重启读回后只补两条，单条修改再重载仍在。换号不可见。`--package` 接临时工作站后验证明确改用工作站并开启继承，只请求缺少的两条，未提交人工草稿给模型。工作站原回复可见性、批量草稿与滚动回归通过。
  - [任务测试](../../internal/workbench/assistant/review_windows_test.go)验证两个实例不能重复启动、模型版本变化后拒绝旧确认、在途改用独立模型后旧结果丢弃且无回退、执行锁丢失标记中断。相关 Go 测试、标签 vet 与 `go vet ./...`、前端语法、六项构建测试、独立 CLI 与双来源桌面回归通过。未跑全仓 Go 测试。进程中断覆盖无执行锁的合成任务记录，未验实际断电。尚未生成图片评论回复、迁移关键词过滤、发送或写入平台。未使用真实账号、付费模型或正式数据，未部署或发布。

- 2026-12-14，P3 · 上批 `ee840562` 的本地 Windows x64 预览包已解压核对。`BaseStation-Windows-x64-ee840562.zip` 的 SHA-256 为 `8802b27132f03a1ec269e03f3308db353f61aafc420c3c0fc53cb980cfe2ae17`。`App-bilibili-0.2.22-Windows-x64-ee840562.zip` 的 SHA-256 为 `349bc8ed74c6285298e6314214f56330f026d70127652fc6485d00b92c1e1464`。已验空组件基础包两次启动、独立工作台桌面和 CLI、组合后授权及双来源切换、连接工作站的批量审核。
- 2026-12-14，P3 · B 站 0.2.23 复用原评论编辑框、批量审核、确认对话框样式和执行回合。保存与发送分开，核对 UID、作品、原文和逐条回复后才可提交。仅处理本人视频下未回复的文字主评论和直接回复号主的文字楼层。离线与示例无发送入口。[提交逻辑](../../internal/workbench/bilidesktop/submit_windows.go)复核登录、视频归属、楼层完整性、作者、正文和关系，已有号主回复或目标失效时跳过。[回合记录](../../internal/workbench/assistant/delivery_windows.go)按 Windows 用户及 B 站账号加密，含正文。提交前持久化未确定结果。得到成功码和有效编号才记作平台受理，结果不明不自动重发，取消只停止未提交项。
  - [Edge 合成平台测试](../../scripts/test_bilibili_delivery.py)在隔离 EXE 中替换平台传输，未配置 AI 时手写、保存、预览后返回，随后使用本机模拟模型。批量修改保存，核对三条后确认，拦截两次提交。首条得到合成编号，第二条预检返回 12006，第三条楼中楼模拟断线。重启无重发、换号不显示前账号记录。人工检查审核栏、确认窗、回合详情截图。原工作站回复可见性和草稿滚动回归通过。
  - [回合测试](../../internal/workbench/assistant/delivery_windows_test.go)验证共享目录的两个实例拒绝旧确认和重入，取消保留在途回执，执行锁释放后的合成中断记录不补发。[平台测试](../../internal/workbench/bilidesktop/submit_windows_test.go)覆盖目标变化、号主已回复、读取不全、回执缺失或冲突、限频暂缓。相关 Go 测试、标签 vet、`go vet ./...`、JS 语法、六项构建测试、独立桌面与 CLI、双来源和上批基础包批量审核回归通过。未跑全仓 Go 测试。未测真实断电、真实账号、付费模型、公开可见性或跨新旧版互斥。未部署、外发或发布。

- 2026-12-14，P3 · `App-bilibili-0.2.23-Windows-x64-c9ee449f.zip` 的 SHA-256 为 `d173af0fa1abb4aa0fee7077cb6ab24a4af79b60a348486b2839c01f1acd6b29`。四文件解压后通过组件检查、CLI 和 Edge 验证，与 `ee840562` 基础包组合后通过授权、继承、撤权、重启和来源切换。
- 2026-12-14，P3 · B 站 0.2.24 复用[现有点赞、批量互动和回合页面](../../internal/stationui/static/creator-workbench.js)。按作品选取已同步的主评论和楼中楼，逐条核对账号、作品、作者、正文、回复关系及当前点赞状态。平台已满足目标时不再发请求。批量跳过本人、手动取消及状态不明的目标。点赞不调用模型。[点赞记录](../../internal/workbench/assistant/reactions_windows.go)独立于回复回执，重启时只在同一份评论快照上应用已确认状态，刷新成功后以平台新状态为准。结果不明须先刷新，未自动重试。
  - [隔离 Edge 验证](../../scripts/test_bilibili_reactions.py)使用临时程序和合成平台。取消预览未联网。主评论从 2 赞变为 3，按热度切换后取消回到 2。批量预览跳过已手动取消项，余下两条中一条模拟 12006，另一条楼中楼收到成功码。共拦截三次提交。重启读回不联网，刷新后读到模拟平台的新状态，换号隔离。首测刷新时可误点击旧楼层，已在刷新期间禁用展开按钮，等待新楼层出现后复测通过。已检查评论区及执行回合截图。
  - [本机记录测试](../../internal/workbench/assistant/reactions_windows_test.go)覆盖上一版回复字段、点赞回执隔离、结果不明和手动取消保留。[提交测试](../../internal/workbench/bilidesktop/submit_windows_test.go)覆盖作者变化、缺少状态、状态已匹配、回执冲突及限频。相关 Go 测试、标签 vet、`go vet ./...`、前端语法、六项构建测试、模拟平台人工回复和工作站原回复显示与滚动回归通过。未跑全仓 Go 测试，未测真实账号点赞、公开展示、旧工作站账本或不同客户端的并发写入，未部署或发布。

- 2026-12-14，P3 · 上批 `App-bilibili-0.2.24-Windows-x64-0f3e4f89.zip` 的 SHA-256 为 `e500c6aac5a3378a7dff04f9d989b6e1f10e7bbcb71cf7931b4aff3d359dcbd2`。已验单独解压、CLI、Edge 和组合 `ee840562` 基础包后授权、继承、撤权、重启及来源切换。
- 2026-12-14，P3 · B 站 0.2.25 和配套工作站复用原「管理账号与授权 → 本机互动记录」。[执行锁和加密记录](../../internal/workbench/bilicoord/coord_windows.go)按本机 Windows 用户及 UID 隔离，提交前保留不确定状态。共享作品和评论编号、回复与点赞处理状态、版本及时间信息，不共享登录、模型、正文、草稿。工作站已排队目标命中已有结果时只结算对应排队项，不把未发送草稿冒充已发内容。需同时升级两端，其他设备和未升级的程序无法受此锁约束。空组件基础包不注册 B 站页面。
  - [工作站历史同步](../../internal/station/local_bilibili_coord_windows.go)由主人手动确认，按当前身份和登录账号只读查询 `rounds.sqlite` 的 `event`、`bili_human_action`，合并该账号的 `operations` 回执。旧文件未记点赞方向且无账本依据时保留待核对。[合成账本测试](../../internal/station/local_bilibili_coord_windows_test.go)注入损坏文件后未部分导入，恢复后新增 5 条，重做新增 0 条。覆盖手动取消、过期任务、换号隔离、旧草稿不迁移、自动队列已有结果。单独测试中途失去执行锁、损坏文件、不同账号并发。
  - [隔离双进程测试](../../scripts/test_bilibili_coordination.py)用临时 Windows 工作站、旧适配器和独立桌面，共用临时用户目录，平台调用全部用测试替身。工作站拒绝错误 UID，独立端打开确认后工作站新增旧回复回执，原确认被拒绝且草稿保留。独立端点赞后工作站重复请求在本机拦截。已验 Edge 账号页和记录统计。模拟平台不证明真实端受理。未使用正式账号和模型，未部署、发布。
  - 扩大创作者回归后发现[本地发布草稿测试](../../internal/station/local_creator_publication_test.go)仍用主目录文件配 B 站会话，触发来源校验。已改为验证主目录拒绝及 B 站授权目录通过，生产授权逻辑未动，失败项复测通过。相关 Go 测试、标签 vet、`go vet ./...`、前端语法、六项构建测试、独立端合成回复与点赞回归通过。未跑全仓 Go 测试。

- 2026-12-14，P3 · 先核对上批 `532fafaf` 双包。`App-bilibili-0.2.25-Windows-x64-532fafaf.zip` 的 SHA-256 是 `00f5516669610fedec842c0976b9fddefa5a1230eb33db5bacbb7088bd6a0e2a`，`BaseStation-Windows-x64-532fafaf.zip` 是 `2d82680c046d65faa6dbc624123fecc7259c833942a4b610d82a40be146a9a69`。已验独立解压和组合连接。正式目录仍运行 12 月 12 日启动的进程，未覆盖。
- 2026-12-14，P3 · B 站 0.2.26 复用[原创作者页面](../../internal/stationui/static/creator-workbench.js)的设置开关、关键词、作品操作和回合明细。按 UID 加密保存过滤词，按空白拆词、区分大小写并匹配正文中的字面子串。批量审核、批量确认和自动互动跳过命中项，单条人工操作仍可确认。开关默认关闭，单独核对账号，自动回复另核对已保存模型和公开发送授权。
  - [执行逻辑](../../internal/workbench/assistant/automation_windows.go)只由开启进程持有账号锁。按 30 分钟窗口同步本人视频和评论，按作品生成与提交。复用身份与楼层核验、共享回执、速率控制、生成用量和原回合。生成时绑定登录、AI 配置、工作站模型和人格，自动回复跳过有本机草稿记录的目标。停用、换号、重新配置或退出后不恢复旧授权。遇到同步失败或发送结果不明停止，已提交内容不能撤回。修改开关或过滤词会中止当前批次，错过窗口的迟到评论、缺少时间及与开启同秒的评论需手动核对。
  - [Edge 测试](../../scripts/test_bilibili_interaction.py)仅在测试构建中把轮询缩至 5 秒，使用合成账号、模型和平台。已验证过滤后批量目标从 3 条变 1 条，命中项可单条预览，拒绝开启无提交，授权后收到 1 条模拟点赞和 1 条模拟回复。已核对原设置、作品和回合三页，关闭、重启、换号通过。[Go 测试](../../internal/workbench/assistant/automation_windows_test.go)用本机工作站协议替身验证授权后模型变化、生成时撤销及换来源、人格漂移、已有草稿跳过、时间边界和去重。
  - 相关 Go 测试、标签 vet、`go vet ./...`、前端语法、六项构建测试和手动回复、点赞回归通过。未跑全仓 Go 测试。未用真实 B 站账号、付费模型或真实长时间轮询，未验大账号同步负载、平台受理和公开可见性。未部署、发布。

- 2026-12-14，P3 · 上批 `App-bilibili-0.2.26-Windows-x64-0bacadec.zip` 的 SHA-256 是 `f0d9d6f48ab858c64aec179812c0db5e5bcc4f845828ce8a75d76da3a6270759`。已验独立解压、CLI、Edge 和搭配 `532fafaf` 工作站后的评论生成授权及来源切换。旧工作站不提供本轮聊天协议。
- 2026-12-14，P3 · B 站 0.2.27 [复用原聊天区](../../cmd/application-workbench/bili-ui/chat.js)，支持 Enter 发送、停止、历史翻页、用量分类和本机查询授权。可未登录讨论创作。点「读取本机作品」核对 UID 后提供[应用随包工具](../../internal/workbench/bilidesktop/chat_windows.go) `bilibili_videos` 和 `bilibili_comments`。只读本账号快照，返回同步时间、分页和页内续读位置，不把登录态、媒体票据、私人备注或其他账号资料交给模型。禁止指定账号、联网刷新和写入。
  - [应用侧会话](../../internal/workbench/assistant/chat_windows.go)按登录、读取权限、配置版本、工作站模型及人格版本隔离。加密保存已完成问答，界面每次取 50 条。模型按近期完整问答取最多 20 轮并预留工具消息空间。原始工具结果和推理仅在当前请求链使用，模型回答可能包含查询内容。切换 AI 来源或重新登录开新会话。旧版本记录保留，当前没有跨版本历史浏览入口。[工作站代调](../../internal/station/workbench_chat_windows.go)按单次续接凭据复用临时推理，工作站不执行工具，撤销连接后不切换服务。
  - [双进程验证](../../scripts/test_bilibili_chat.py)使用隔离用户目录、实际 Windows 程序和 Edge，B 站使用测试传输，模型用本机替身。两种来源均按工具协议查询视频、主评论、楼中楼并继续对话，未新增平台请求。已验未登录、拒绝越权参数、停止、重启、换号、同一模型名切换来源、工作站继承、撤权和用量分类。单元验证历史翻页、重复请求、执行锁、配置变化取消、显式分页及超长页续读。测试夹具起初跳过目录初始化，已按真实登录路径初始化后通过。
  - 工作站分包要求干净开发树，提交前用临时目录直接编译工作站服务核验协议。相关 Go 测试、标签和全仓 vet、前端语法、六项分包测试通过。未跑全仓 Go 测试，未用真实模型或平台，未部署和发布。真实模型工具选择及回复质量另验。

- 2026-12-14，P3 · 上批 `3271e062` 的 `App-bilibili-0.2.27-Windows-x64-3271e062.zip` 和 `BaseStation-Windows-x64-3271e062.zip` 分别通过独立解压、CLI 和桌面验证、空站启动、组合授权及聊天回归。两包 SHA-256 分别为 `3afc02db8bd60cf47df8aa8b28a39108ac4459c09a759b2cd57f697c044d5f67` 和 `6ec56ba6ba9b6cc5606ea5100ade0b72ce93ab2953fb7c4e87af4d85936a3add`。
- 2026-12-14，P3 · B 站 0.2.28 沿用原 [评论区和图库](../../internal/stationui/static/creator-workbench.js)。工作站与应用共享图片地址提取。仅从受信媒体站点读取，去掉查询串，不带账号凭据。同步时按账号、作品和内容摘要加密缓存。页面只持有本机临时地址，刷新、换号后旧地址失效。旧版本需先刷新评论。离线文件不含图片，聊天工具不传图片。
  - [识图](../../internal/workbench/assistant/vision_windows.go)仅用当前明确确认支持图片的 OpenAI 兼容模型，连接工作站须另勾选允许评论识图。工作站重新授权后，工作台须再保存连接。识图不携带人格，不借用媒体理解插件，不回退。按条告知模型、附件总数、费用和结果用途。识别内容加密并按登录、作品、评论、图片和配置隔离，可供单条、批量及自动回复使用。未识别或缺图的目标跳过自动互动。一键点赞跳过所有图片。提交时复核原文和附件地址，未重新下载比对同地址下的内容。
  - [Edge 测试](../../scripts/test_bilibili_pictures.py)用合成平台、双进程与本机模型替身验证纯图主评论、动图子回复、缺图提醒、拒绝传图、一次静图和三帧 GIF、识别缓存、单条建议、批量两条草稿、确认页附件数、用量、刷新、换号、无权限、切换和撤权。发现保存设置期间快速切页会中断更新，已修正并回归。另验父图缺失、离线导出、发送时附件变化和未识别跳过。模拟回复、点赞及自动互动回归通过。
  - 相关 Go 测试、标签和全仓 vet、前端语法、六项构建测试通过。未跑全仓 Go 测试。评论图片同步单张上限 10 MiB。JPEG、PNG 缩放，GIF 取最多三帧，WebP 仅透传不超过 1 MiB 的原图，AVIF 暂不能识别。未验证真实平台和付费模型、同地址内容漂移、大规模同步耗时，未部署或发布。

- 2026-12-14，P3 · 从干净开发树 `a846cc3f` 构建两份 Windows x64 本地预览包，保存在开发树 `dist/previews`。复核 ZIP 内应用四个文件、清单、独立解压后 CLI 和 Edge。空工作站两次启动通过，零应用、零公共工具，主人身份保留。两个 ZIP 分别解压后已验原程序的连接、人格选择、撤权、重启和密钥隔离。图片测试用可控平台替身构建，与原包启动验证分开记录。
  - `App-bilibili-0.2.28-Windows-x64-a846cc3f.zip`，SHA-256 为 `6166912144e445b4186aaac18e08a67014342118e617a433aec4b79e49bb8467`。
  - `BaseStation-Windows-x64-a846cc3f.zip`，SHA-256 为 `3862af3affba281681865279587871d2a2435f440c99ed5bfaf7219f4830837e`。
  - 已定位下一项的原 [danmakuSettings](../../internal/stationui/static/creator-workbench.js)、[弹幕协议](../../internal/station/local_bilibili_danmaku.go) 和 [补跑任务](../../internal/station/local_bilibili_danmaku_jobs.go)。以现有设置区和回合为准，不新增播放器入口。

- 2026-12-14，P3 · 独立 B 站 0.2.29 在原「角色及设置」复用 `danmakuSettings`，在「执行回合」显示作品名、发送时间、已受理和已有点赞，未新增独立页面。工作站与应用共用 [分段及历史读取](../../internal/workbench/biliplatform/danmaku.go)，按北京时间发送日期筛选，合并各分 P 与历史快照，去重并排除本人，记录可能缺失的覆盖范围。
  - [独立任务](../../internal/workbench/assistant/danmaku_windows.go)按登录、月份、过滤设置和上批编号确认补跑。自动模式复用每 30 分钟的互动窗口。两种模式都无需 AI，按作品复核归属、分 P 与点赞状态。工作站和独立端在同一 Windows 用户下共用按 UID 的锁和最少回执，提交前登记，结果不明不自动重试，限频停止。旧程序或其他设备不共享锁。停止不撤销已提交的请求，进程重启不恢复旧授权。
  - [Windows Edge 验证](../../scripts/test_bilibili_danmaku.py)使用合成账号和模拟平台。拒绝授权没有新增平台请求，确认补跑两条后已点赞一条、新提交一条，重复补跑零新增。已核对停止、按关键词跳过、断网、日期覆盖不足、自动处理、回合详情、重启、回执丢失不重发、HTTP 429 暂停及换号。自动窗口仅在测试中缩至 5 秒。另用 [Go 测试](../../internal/workbench/assistant/danmaku_windows_test.go)核对跨窗口取消、过期确认、失去执行进程及同号评论与弹幕隔离。已回归评论发送、点赞及自动互动。
  - 相关 Go 测试、标签和全仓 vet、前端语法、六项分包测试通过。未跑全仓 Go 测试。一次宽匹配测试额外命中抖音 `TestSurfActionFollowupConcurrentLeaseAndCancellation`，创建合成回复时报 `invalid interaction draft`。用 `3daa1a59` 对应的工作站及协调代码覆盖复测仍失败，留在 P4 核对。未验真实接口、完整历史覆盖、大账号耗时和真实 30 分钟运行。没有调用付费模型、向真实平台写入、部署或发布。

- 2026-12-14，P3 · 在开发树 `dist/previews` 留存从干净源码 `cb1c596c` 构建的 Windows x64 预览包。分开解压后，独立工作台四文件清单、CLI 与 Edge 通过，基础工作站连续两次零组件启动并保留主人身份。两包的原程序组合验证授权、人格继承、撤权、重启、切换与凭据隔离通过。弹幕网络业务采用测试传输，未在原包接入真实平台。
  - `App-bilibili-0.2.29-Windows-x64-cb1c596c.zip`，SHA-256 为 `92889aa056c31e9ae20fc6221d65dd18aefee9cef1d9fdc12b9b00213972c24d`。
  - `BaseStation-Windows-x64-cb1c596c.zip`，SHA-256 为 `ca2c12754db82b45a52c8283b4eb1d7807d80c303aee3e9d0d5c0398077ebc0d`。

- 2026-12-14，P3 · 0.2.30 沿用原[空间清理对话框](../../internal/stationui/static/creator-workbench-cleanup.js)、设置区与历史。独立端默认不勾选回拉黑，手动选择带楼中楼的主评论需另行确认。提交前复核账号、作品归属、作者、内容与楼中楼变化。配套程序共用删除回执，结果未知时禁止直接重发。按账号保存清理任务，继续时重新扫描原范围，可能包含新评论。回拉黑须有本次任务复核移除记录，并复查剩余评论和对方拉黑关系。
- [Edge 合成平台用例](../../scripts/test_bilibili_cleanup.py)验证按 UID 检索、取消确认、只删除选中项、反向关系、暂停继续、回拉黑、取消任务、重启和换号。修复后台任务开始后旧预览仍可选，已核验完成页。另用 [Go 用例](../../internal/workbench/bilidesktop/cleanup_windows_test.go)验证分页、整楼确认、重复提交、作者或子回复变化、旧凭据、429、响应丢失、已受理仍可见、退出后暂停及回拉黑门槛。相关工作站、工作台、界面、连接和打包测试、JS 语法、带应用标签的 vet 与 `go vet ./...` 通过。未跑全仓 Go 测试，未验证真实账号删除、可见性或拉黑，未迁移旧工作站清理历史。未调用付费模型、部署或发布。

- 2026-12-14，P3 · 在开发树 `dist/previews` 留存从干净源码 `2a458311` 构建的 Windows x64 预览包。分开解压后，独立工作台四文件清单、CLI 与 Edge 通过，基础工作站连续两次零组件启动并保留主人身份。两包的原程序组合验证授权、人格继承、撤权、重启、切换与凭据隔离通过。组合测试使用本机模拟模型。空间清理交互单独使用测试版及模拟平台验收，未在原包接入真实平台。
  - `App-bilibili-0.2.30-Windows-x64-2a458311.zip`，SHA-256 为 `a064bd62ede7e099572225c29447bdda63f656fc6f8c6768e148c2069d76ef43`。
  - `BaseStation-Windows-x64-2a458311.zip`，SHA-256 为 `97e3cb9e0da7418fe60ccbdcb057d33feb62aaa9f92ed50aa8edf2f75942c4f1`。

- 2026-12-14，P3 · 0.2.31 复用原「账号与授权」「制作与发布」「发布审核」、投稿适配器与发布账本。独立端用[本机成片](../../internal/workbench/bilidesktop/publication_media_windows.go)和[投稿服务](../../internal/workbench/bilidesktop/publication_windows.go)，按本机登录 UID 分开保存视频副本、草稿、开放平台授权及任务。Windows 加密保护授权凭据。投稿账号由单独的开放平台授权决定，不能假定与扫码 UID 相同。保存草稿无需投稿授权，公开投稿再审核确认。缩小原弹窗在较矮窗口的间距，避免底部按钮被裁切。任务更新中禁用队列操作，避免紧接着取消被忽略。
- [Edge 桌面测试](../../scripts/test_bilibili_publication.py)用 16 秒合成 MP4 和测试版替换的网络传输，验证重复导入去重、预览、保存、未授权禁止提交、授权回调、审核、媒体摘要与模拟上传字节一致、平台受理后查询已发布、取消、换号、重启及停用授权。缺少审核凭据或公开选择、摘要错误和旧审核重放被拒。模拟投稿回执丢失后不能直接重发。分片中断后重启未自动提交，手动继续沿用原上传且只提交一次。[Go 用例](../../internal/workbench/bilidesktop/publication_windows_test.go)另验同尺寸素材替换、同源分段预览、过期登录、重复保存和切换账号互斥。相关 Go 测试、JS 语法、六项打包用例、应用标签 vet 和 `go vet ./...` 通过。未跑全仓 Go 测试。未接入工作站作品大全、生成任务或旧发布账本，未实测自定义封面预览、真实 OAuth、真实平台受理和发布，未调用付费模型、部署或发布 Release。

- 2026-12-14，P3 · 开发树 `dist/previews` 已保存干净源码 `7714cc8e` 的两个 Windows x64 预览包。仓库检查发现原适配器源码摘要需同步，已更新兼容适配器清单到 0.9.3，应用目录测试及仓库检查通过。基础工作站连续两次零组件启动，保留主人身份。B 站独立包分开解压后通过四文件清单、CLI 和 Edge 检查，组合运行用本地模拟模型验证授权、人格继承、撤权、重启、切换与凭据隔离。在临时目录用测试程序预置合成登录，再用 ZIP 原版可执行文件验证导入、预览、保存、重启、1120 × 720 审核弹窗、无投稿授权时禁用提交及取消。平台网络流程仅在替换传输的测试版验证，未使用正式账号或部署。
  - `App-bilibili-0.2.31-Windows-x64-7714cc8e.zip`，SHA-256 为 `87cd4d6b3e7683d6ec7adeb1475d0ee981874ee63630b2e0c92ae2b62bb9b019`。
  - `BaseStation-Windows-x64-7714cc8e.zip`，SHA-256 为 `fe2d079db89dec5096a17ef9bcd9cff34f2548ecc2d9addfee6fd3d6bcddabab`。

- 2026-12-14，P3 · 0.2.32 复用原「作品与发布 → 作品解读」和「角色及设置 → 创作兴趣」。独立端通过 [Edge 取样](../../cmd/application-workbench/bili-ui/understanding.js)从已核对归属的分 P 读取 12 帧，无需另装 FFmpeg。工作站本人视频授权与评论图片授权分开，默认均关闭。确认后先按时间观察画面，第二次结合标题、简介、已保存备注和角色生成解读。仅文字解读可选继承。按登录、作品、AI 和授权版本加密保存文字，更新失败保留旧结果。普通刷新资料未变时复用，若平台替换成片但标题简介不变，需点「更新解读」。[创作兴趣](../../internal/workbench/assistant/interests_windows.go)按发布时间选择已同步的作品，以中性表达分析标题、简介和同一配置下的画面观察，排除备注与角色。
- [桌面及双进程用例](../../scripts/test_bilibili_understanding.py)在 Edge 从 16 秒合成视频验证 12 个不同 JPEG 与取样时间，确认取消不调用模型、首次两次请求、重启命中缓存、仅修改备注再用一次文字请求、刷新复用、更新失败保留、手动更新、停止、授权区分、继承、撤销、切回独立、换号及两种来源的兴趣报告。复测评论图片和 GIF。另验[非法画面、时间和授权](../../internal/workbenchlink/video_windows_test.go)。相关 Go 测试、JS 语法、打包用例、应用标签 vet 及 `go vet ./...` 通过。未跑全仓 Go 测试，未使用真实账号、外发或付费 AI，未验证真实长视频、模型理解质量、多作品实机报告或音轨。未部署、发布。

- 2026-12-14，P3 · 从干净源码 `e8cdc99e` 构建的两个 Windows x64 预览包已保存到开发树 `dist/previews`。分开解压后，基础工作站连续两次零组件启动，主人身份保持。B 站包通过四文件清单、CLI 和 Edge 检查。两个原包配合本机模拟模型通过授权、人格继承、撤权、重启、切换和凭据隔离。在临时目录预置合成账号及视频解读缓存，解压原版 `Bilibili.exe` 在原页面展示解读与画面观察，读取时模型请求为零，确认分析兴趣后新增一次本地文字请求。截图保存在 `dist/previews/cw-032/package.png`。原包未连真实平台验证播放和取样。未更新正式运行目录或发布 Release。
  - `App-bilibili-0.2.32-Windows-x64-e8cdc99e.zip`，SHA-256 为 `8a7621787ef7a7d44668dd6537e12b58f436cab987858595174ca4a7675a21b6`。
  - `BaseStation-Windows-x64-e8cdc99e.zip`，SHA-256 为 `92caceb8b0d133d348a9a2d46316f544ba436aac8e0c67cf1f74f2305daf130d`。

- 2026-12-14，P3 · 0.2.33 沿用原评论编辑器、审核弹窗和自动互动设置。[评论回复](../../internal/workbench/assistant/reading_windows.go)按登录、作品资料、备注、AI 配置、工作站模型和人格版本取回已有解读。单条回复核对页面所示版本，批量预览与续写绑定解读版本，自动回复在提交前再次核对。生成仅携带解读文字，不重新取帧或附带原画面观察。工作站须支持新字段且授权本人视频，旧工作站不将未使用的解读标为已参考。改备注、换账号、切换配置后旧解读不适用。
- [Edge 桌面用例](../../scripts/test_bilibili_understanding.py)验证两种 AI 的单条引用、修改备注后不附旧解读、切回独立后的三条待审草稿及楼中楼，核对本机模型收到的资料、角色、请求数与合成平台读取记录。[自动回复测试](../../internal/workbench/assistant/automation_windows_test.go)验证已有解读、无视频授权、旧版工作站、生成时解读变化和停用。复测审核中断续写、评论图片和 GIF。相关 Go 测试、打包测试、JS 语法、应用标签 vet 和 `go vet ./...` 通过。未运行全仓 Go 测试，未验真实平台、付费 AI 或真实发送。既有 B 站本人视频识别仅读取画面，公开媒体音轨另需资源与本机授权，尚未迁入独立工作台。

- 2026-12-14，P3 · 从干净源码 `c8e5ba7e` 生成两个 Windows x64 预览包，位于开发树 `dist/previews`。分别解压确认四文件、CLI、Edge、基础包两次零组件启动和身份保留。双进程接本地模拟模型验证授权、继承、撤权、重启切换及凭据隔离。使用测试程序在临时目录预置合成账号、图片评论、图片识别和作品解读，再用 ZIP 原版 `Bilibili.exe` 点击「AI 回复」，唯一一条本机模型请求同时包含图片识别文字和作品解读，不含图片字节。验证编辑器提示「已参考作品解读」、采用、人工修改及保存，截图在 `dist/previews/cw-033/package.png`。没有发送到平台。正式运行目录与 Release 均未更新。
  - `App-bilibili-0.2.33-Windows-x64-c8e5ba7e.zip`，SHA-256 为 `98f17ed8c08357b67b49253cd41e9b8fe984e797fa0c05e548328e7320d499e1`。
  - `BaseStation-Windows-x64-c8e5ba7e.zip`，SHA-256 为 `659068ae0c43db34998b55e35572950a3c342cdf1198adfc8711fd070eef3e64`。

- 2026-12-14，P3 · 0.2.34 在原「作品解读」中接入[本机音轨转写](../../internal/workbench/assistant/audio_windows.go)和「查看音轨转写」。[应用](../../internal/workbench/bilidesktop/audio_windows.go)核对账号、作品和分 P，临时下载当前完整单段 MP4，FFmpeg 与 FFprobe 按用户选择的起点和时长解码。每段最多 30 秒以适应工作站加密请求，按段加密保存文字和覆盖时间，允许继续追加。独立模式只发给显式确认的本机 127.0.0.1 端口，不重定向、不带密钥。连接模式须同时允许本人视频和音轨，[工作站](../../internal/station/workbench_audio_windows.go)核对授权及本机语音资源。点「结合转写解读」单独确认后才将转写文字交给所选模型。普通画面解读不需要音频工具，更新画面时不自动重用转写。
- [Edge 集成验证](../../scripts/test_bilibili_audio.py)使用合成音调和视频，实际解码为 16 kHz 单声道 PCM16。确认缺解码器、无音轨、取消确认、2–32 秒完成后第二段失败、从 32 秒继续到 36 秒、重启读回、主动停止保留 30 秒、工作站画面授权不涵盖音频、单独授权、继承、撤销及两种来源隔离。[工作站单测](../../internal/station/workbench_audio_windows_test.go)覆盖错误 WAV、超长、无语音、授权和资源变更。复测原作品解读、兴趣、单条和批量草稿。相关 Go 测试、打包用例、JS 语法、应用标签 vet 和 `go vet ./...` 通过。未跑全仓 Go 测试。语音识别用本机模拟服务和测试版工作站替换的识别函数，未验证真实识别资源、准确性、真实平台、长片或付费模型。续读会重新下载，进程被强制终止时可能遗留临时媒体。预览包不含 FFmpeg、语音服务或模型。

- 2026-12-14，P3 · 开发树 `dist/previews` 已保存干净源码 `b79e847a` 的两个 Windows x64 预览包。分开解压确认 B 站四文件、CLI、Edge，基础工作站零组件两次启动、身份保留及本地草稿。双进程与本机模拟模型通过授权、继承、撤权、重启、切换与凭据隔离。使用测试程序在临时目录预置合成账号、音轨转写和解读，再用 ZIP 原版 `Bilibili.exe` 在空 PATH 下读回 2–32、32–36 秒的转写和解读，无额外模型或语音请求。截图在 `dist/previews/cw-034/package.png`。原包未连接真实 B 站、识别引擎或外部模型。未部署或发布。
  - `App-bilibili-0.2.34-Windows-x64-b79e847a.zip`，SHA-256 为 `ab67eb0144692f727b36347b6b40ea4f46a6f02b2630305e32edc82a200a5859`。
  - `BaseStation-Windows-x64-b79e847a.zip`，SHA-256 为 `448ee7054e2edf18232ca6ae66680c85d70ced13d9729e6f4d136cdfcb058b8b`。

- 2026-12-14，P3 · 0.2.35 复用[原生成面板](../../internal/stationui/static/creator-workbench-generation.js)和[工作流清单](../../internal/station/comfy_starters/video.go)。[独立版](../../internal/workbench/bilidesktop/generate_windows.go)使用用户另行启动的本机 ComfyUI。工作台负责登录、生成记录、素材和草稿。两种 AI 来源均不借用工作站生成队列或凭据。提交前核对端口和进程，记录任务后才请求服务。重开原账号可查进度，服务换进程时须人工核对。取消和停止跟踪分开。只取原任务保存节点的唯一 MP4，沿用 64 MiB 回读限制，FFprobe 检查视频信息，FFmpeg 解码首帧，核对摘要后可手动选入草稿。
  - [生成测试](../../scripts/test_bilibili_generation.py)在临时目录用 Edge、合成账号、本机模拟 ComfyUI 和 16 秒测试视频验证确认与撤回、参数、重复请求、重启、错误归属拒收、预览、保存草稿、回执遗失、取消和换号。[原投稿测试](../../scripts/test_bilibili_publication.py)复验合成平台审核、授权、提交、查询、重启和换号。工作台、工作站相关用例、监听进程与参数校验、构建单测、JS 语法、带应用标签的 vet 和全仓 go vet 通过。未重跑全仓 Go 测试。未连接真实平台或实际 H3 模型，未验证 GPU 成片质量。

- 2026-12-14，P3 · 已用干净源码 `c348f067` 在开发树 `dist/previews` 构建 Windows x64 双包。两个 ZIP 独立解压后，B 站四文件、CLI、Edge、零组件工作站两次启动、身份和草稿通过。双程序搭配模拟模型通过授权、继承、撤权、重启、切换及密钥隔离。另在临时目录预置合成登录，换用 ZIP 原版 `Bilibili.exe`，从原面板走通模拟生成、重启后刷新、校验和选入本地草稿。截图见 `dist/previews/cw-035/package.png`，彩条为合成测试片。未覆盖人工双击、真实 H3 推理、真实平台、正式部署或发布。
  - `App-bilibili-0.2.35-Windows-x64-c348f067.zip`，SHA-256 为 `0389656d075f7978037190591af4c0b6224a1b91712be124c4905f78bcb9c0fb`。
  - `BaseStation-Windows-x64-c348f067.zip`，SHA-256 为 `5b74b11481b848e6e4b3cb95838d528755c7c338fc008b6419ac41a542f767ab`。
  - 下一项已定位到[实际投稿调用](../../connected-apps/bilibili/adapter/publication_workflow.go)。现有进程内互斥按私有目录和任务编号，发稿前已保存 `posting`，不同程序各自建立任务时仍可能重复。核实[投稿授权标识](../../connected-apps/bilibili/adapter/publication_enrollment.go)与成片 SHA-256，注意官方 OpenID 按应用区分，不能直接把 Cookie 登录 UID 当作投稿身份。验证同一授权、不同授权、重启和结果未知的处理，保留主人审核。

- 2026-12-14，P3 · 0.2.36 与工作站 B 站源码适配器 0.9.4 已在原「制作与发布」加入「核对旧投稿」及再次投稿确认。[两程序共用加密标记](../../internal/workbench/bilicoord/publication_windows.go)，按开放平台授权身份及成片 SHA-256 加锁，不使用浏览账号 UID。最终发稿前落盘待核对标记，校验回执后标为已受理。授权未变更且内容相同的有意重发须在原审核窗口再次勾选。主人主动核对旧投稿时，只补入原任务库中已受理或发稿结果不明的成片，不导入草稿、正文、平台编号和凭据。需在各自持有旧记录的程序和账号下操作。
  - [双进程测试](../../scripts/test_bilibili_publication_peer.py)以工作站测试进程实际主人路由和 Edge 独立工作台分别持有私有库，在模拟平台发稿处并发，结果为一次上传一次投稿。锁释放后过期确认仍被拒，重新审核可见原受理提示。[适配器测试](../../connected-apps/bilibili/adapter/publication_history_windows_test.go)覆盖上传中断、另一程序丢回执、重启后拒绝旧续传、不同身份与文件、标记损坏。旧库验证使用临时合成任务，未读取用户投稿。
  - [共享核对面板](../../internal/stationui/static/publication-review.js)用于工作站及独立版的原创作者队列。回执不明时，主人可分页查看候选或输入 BV 号，单独保存核对时间、编号和公开状态，不会自动认领或补发。修复工作站生成面板显示字面量 null，工作流读取失败时显示检查方法。[独立界面测试](../../scripts/test_bilibili_publication.py)已验候选翻页、校验、重启、撤权和切换。旧 `test_local_publication_ui.py` 假定首页打开后仍未登录、内置已登记应用和旧管理界面，首处 401 断言不适用，旧全套未通过。新增[当前站端入口测试](../../scripts/test_bilibili_publication_station.py)在访问首页前验证 401，隔离登记适配器，验证应用中心、创作者窗口和模拟稿件核对。已通过应用清单核验、相关 Go 测试、构建单测、JS 语法、带应用标签的 vet 和全仓 go vet。未跑全仓 Go 测试，未调用真实平台或部署。

- 2026-12-14，P3 · 干净源码 `dd75e339` 的两个 Windows x64 ZIP 已放在开发树 `dist/previews`。B 站单包四文件、CLI 和 Edge 已验。预置合成账号和投稿记录后，原包程序在空 PATH 下能离线读回 BV 核对结果和续传位置，再次核对旧投稿新增 0 条，未自动发送。基础工作站零组件启动两次、身份与本地草稿通过。另将包内服务复制到临时目录，单独放入通过完整性验证的 0.9.4 源码适配器，已验当前创作者界面模拟候选及 BV 核对。独立原生 EXE 和源码适配器的用途不同，不要混放。两包配合本机模拟模型已验允许、继承、撤权、重启、切换和凭据隔离。截图见 `dist/previews/cw-036/package.png` 和 `dist/previews/cw-036/station-queue.png`。未测真实授权与投稿、人工双击、部署或发布。
  - `App-bilibili-0.2.36-Windows-x64-dd75e339.zip`，SHA-256 为 `353ff67c866cb990f0e16ffd7b3a936e64572defe7d4535e204c4d42868693dc`。
  - `BaseStation-Windows-x64-dd75e339.zip`，SHA-256 为 `1ed60760823a44fe03706c4bb5c12660bcf6673aa09349c9ea7ed1be442f8016`。

- 2026-12-14，P3 · 0.2.37 复用原有界面，未新增独立导航或样式。总览的[历史会话](../../cmd/application-workbench/bili-ui/chat.js)按登录账号查看本机加密记录。新记录保留会话摘要，旧版需当前登录版本和可核实的生成记录。每页 20 个会话、50 条消息，可继续翻页。只读查看不会调用模型、继承旧人格或把文字带入新对话。未登录的记录在退出账号后查看。
  - [执行回合](../../cmd/application-workbench/bili-ui/app.js)支持全部日期和按日查看，沿用作品和状态过滤。回合与生成记录在本机读取后每次多显示 20 条。[已保存草稿](../../internal/workbench/assistant/saved_replies_windows.go)按最近保存时间每页 20 条，显示每条评论最后保存的非空内容，可能已发送。旧目标从同账号快照、生成或回合记录匹配，新目标保存加密索引。没有可核验引用的旧文件、被覆盖或清空的旧文字不能还原。浏览不重新批准或执行。
  - [存储测试](../../internal/workbench/assistant/archive_windows_test.go)覆盖旧会话匹配、21 个会话、52 条消息、21 条草稿、空草稿和异常游标。[聊天](../../scripts/test_bilibili_chat.py)及[回合](../../scripts/test_bilibili_delivery.py)在 Windows Edge 和隔离进程验证撤权后只读查看、返回保留输入、换号隔离、模拟回执与重启。两种 AI 用本机模拟模型。平台为测试传输。相关 Go 测试、vet、JS 语法、构建脚本检查已通过。未使用真实账号或付费服务。

- 2026-12-14，P3 · 干净源码 `b3408ee9` 在开发树 `dist/previews` 产出 Windows x64 双包。独立工作台四文件、CLI、移动至中文路径、Edge 通过。临时目录预置合成登录、草稿、回合和聊天记录后，解压出的原程序在空 PATH 下启动，核对 3 条草稿和 2 组独立 AI 会话，读取过程未新增模拟平台和模型调用。实图为 `dist/previews/cw-037/package.png`、`dist/previews/cw-037/chat.png`。基础工作站零组件启动两次、身份和离线草稿通过。两包使用本机模拟模型已验授权、继承、撤权、重启、切换与凭据隔离。未测人工双击、真实平台和付费模型。未部署或发布。
  - `App-bilibili-0.2.37-Windows-x64-b3408ee9.zip`，SHA-256 为 `35ca124245dc5cd8d599028c7aacb6cef8b6557035fc5f105d5d878141dfabe5`。
  - `BaseStation-Windows-x64-b3408ee9.zip`，SHA-256 为 `ce4a7f20e3ee991559a5e172c790780962252aedfce56c0c6537625f99867ba6`。

- 2026-12-14，P3 · 0.2.38 在原「执行回合」展开待核对条目，可[主动查询 B 站现状](../../internal/workbench/bilidesktop/inspection_windows.go)或仅写本机备注。原目标取自加密回合。只读请求核对登录、作品归属和原评论身份，再检查直接回复关系、本人同文候选或当前点赞状态。弹幕使用对应分 P 和弹幕编号。候选编号、未见同文和当前点赞状态均不能证明上一次提交结果。[追加记录](../../internal/workbench/assistant/inspection_windows.go)按账号、回合和条目核对记录版本，保留原始回执，不重新发送，不解除防重复限制。
  - [评论回合](../../scripts/test_bilibili_delivery.py)用合成平台模拟收到回复后连接中断，已验候选编号与正式编号分离、受理数量不变、本机备注不联网、重启和换号。[弹幕](../../scripts/test_bilibili_danmaku.py)回执中断后查询未点赞，原回合仍待核对，重复补跑没有再点赞。评论点赞和取消回归通过。[线程核对](../../internal/workbench/bilidesktop/inspection_windows_test.go)和[并发保护](../../internal/workbench/assistant/inspection_windows_test.go)覆盖同文不同作者或父评论、目标变化、点赞状态缺失、旧窗口、换号及断网。相关 Go 测试、vet、JS 语法和构建脚本检查通过。未调用真实平台。
  - 回查 4.1 的[快照失败保留](../../scripts/test_bilibili_library.py)、[页面重载和审核恢复](../../scripts/test_bilibili_review.py)、[分片续传](../../scripts/test_bilibili_publication.py)等既有验证。抖音独立版目前只具备命令行发现和委托能力，工作站页面已有抖音分支，下批优先打通原界面和桌面业务。

- 2026-12-14，P3 转 P4 · 干净源码 `2bb85429` 已在开发树 `dist/previews` 产出两个 Windows x64 ZIP。B 站原包四文件、CLI、中文路径移动和 Edge 启动通过。隔离测试目录预置合成账号、回执中断、同文候选与人工备注，原包程序空 PATH 启动后已读回，未新增平台请求或模型调用。界面见 `dist/previews/cw-038/inspection.png`。基础工作站零组件启动两次、身份及离线草稿通过。双包配合本机模拟模型已验证授权、继承、撤权、重启、切换及凭据隔离。未用真实账号或付费模型，未验人工双击，未部署或发布。
  - `App-bilibili-0.2.38-Windows-x64-2bb85429.zip`，SHA-256 为 `50283d4b4309710bb3908a395e774fa145e720b3eab01f4f2c416c38c11a23a8`。
  - `BaseStation-Windows-x64-2bb85429.zip`，SHA-256 为 `b2326aaa9c5e91b92b3032308596b07560177c73bd3f096beab1df830dd1aad4`。
  - P4 已核对[创作者网页登录及作品分页](../../internal/stationbrowser/douyin_creator_windows.go)、[主子评论读取](../../internal/stationbrowser/douyin_comments_windows.go)和原页面的数据请求。先接 `Douyin.exe` 专属桌面构建、独立浏览器用户目录和按账号区分的本机数据。复用原抖音页面，不借用工作站的登录、凭据或已授权开关。

- 2026-12-14，P4 · 独立抖音 0.2.0 [桌面入口](../../cmd/application-workbench/douyin_windows.go)使用专属构建标签，双击入口和测试入口共用启动函数，保留工具发现和项目委托。HTML、主脚本、账号页和样式与现有创作者工作台逐字节相同。独立版未接入的操作禁用或隐藏。[账号服务](../../internal/workbench/douyindesktop/library_windows.go)复用现有 Edge 登录和创作者中心验证。新登录使用新目录，个人登录与工作站不共用，断开保留原浏览器目录和本机记录。仅允许一个独立进程持有当前数据目录。
  - [本机浏览](../../internal/workbench/douyindesktop/browse_windows.go)仅收录已核实公开且非审核中的作品。同步按平台页续读，评论和楼中楼按作品与游标核对，使用原页面的「加载更多」「同步更多」。读取优先使用当前账号的加密快照，联网刷评论需另授权并重查作品归属。浏览与查询不会发布内容。见[安装步骤](../windows-release-layout.md)。
  - [Go 验证](../../internal/workbench/douyindesktop/library_windows_test.go)覆盖并发实例、旧授权、平台换号、私密作品、重复页、错误楼层、游标、加密和临时链接排除。[Edge 验证](../../scripts/test_douyin_desktop.py)用专属测试构建替换网页读取边界，覆盖两页作品、视频和图文评论、楼中楼、失败保留、网页验证、重启、撤权、切换同作品编号的两个账号和断开。相关 Go 测试和 vet、JS 语法、7 项组件构建测试通过。未用真实抖音账号。登录、分页及平台反馈由测试替身提供，未验证真实平台完整性。

- 2026-12-14，P4 · 干净源码 `0cbd399e` 生成 `dist/previews/App-douyin-0.2.0-Windows-x64-0cbd399e.zip`，10,078,036 字节，SHA-256 为 `d815686c162409899b2b283cb7fb4e3f475349473f4b5c3a26b68c663e58a865`。四文件、空目录工具发现、拒绝 B 站 CLI 参数、完整性检查与中文路径移动通过。
  - 原包 `Douyin.exe` 在临时 Windows 用户数据目录、空 PATH 下走桌面测试入口启动。首次打开无账号，不会自动建立抖音登录资料；未授权时同步按钮禁用。另在测试替身预置的隔离目录中用原包读回两页公开作品、评论和楼中楼，成功关闭评论读取权限。截图为 `dist/previews/douyin-0.2.0-0cbd399e/works.png` 和 `account.png`。共享页面改动后 B 站 CLI 与 Edge 桌面复测通过。未试真实抖音登录、人工双击、正式部署或 Release。

- 2026-12-14，P4 · 独立抖音 0.2.1 复用现有「角色及设置」、评论行内草稿和消耗看板。B 站和抖音共用[编辑器和用量汇总](../../cmd/application-workbench/bili-ui/assistant.js)。[工作站入口](../../internal/station/workbench_ai_windows.go)分别授权，B 站保留原地址，抖音仅开放状态和文字草稿。[本机连接](../../internal/workbenchlink/link_windows.go)按应用隔离授权、请求与响应认证及版本。账号授权变化使旧请求失效，独立模式沿用当前工作台凭据，无工作站回退。
  - [抖音草稿](../../internal/workbench/assistant/douyin_windows.go)按[当前账号的缓存](../../internal/workbench/douyindesktop/draft_windows.go)校验作品、主子评论和输入，生成前后重新检查。手写草稿不传模型，建议需确认替换并手动保存。用量接口只返回当前已授权账号的来源、时间、作品和计数。
  - [Edge 与模拟模型](../../scripts/test_douyin_ai.py)验证仅允许 B 站时抖音连接失败、独立授权、继承开关、角色与主子评论、采用建议、编辑、生成中撤权、B 站授权保留、工作站退出后切换独立模型及重启读回。两种来源各两次成功，作品和看板均为 148 Token。B 站双来源回归、抖音桌面浏览、工作台与连接测试、工作站相关用例、两应用构建标签 vet、全仓 vet、JS 语法和 7 项组件构建测试通过。未调用付费模型，未登录真实平台、发送或发布。

- 2026-12-14，P4 · 干净源码 `4befec67` 本地开发预览。`dist/previews/App-douyin-0.2.1-Windows-x64-4befec67.zip` 为 10,723,454 字节，SHA-256 为 `9cb0a0ee86f01f60b3da4b34a7af41338419fec8331b63e1b6a1efc7ada3abc9`。`dist/previews/BaseStation-Windows-x64-4befec67.zip` 为 24,102,677 字节，SHA-256 为 `08ab095d0df8dd85baf0b009f8c87e006b939f926a0fa8004747d7cc930a31c8`。基础包零应用、零公共工具，迁移清单、隔离两次启动、身份持久化通过。抖音包四文件、中文路径解压和工具发现通过。
  - 原包在临时数据目录经桌面测试入口启动。合成账号预置缓存后使用原版抖音读取、起草、保存和重启。新版工作站对 B 站 `2bb85429` 原包及抖音新包分别通过双来源测试。另将两款原包同时运行，先都连工作站，再让抖音独立，B 站继续继承工作站人格。四次本机模拟模型调用中检查角色、凭据和评论隔离，撤销 B 站授权后抖音仍生成独立草稿。截图见 `dist/previews/douyin-0.2.1-4befec67/` 下 `reply.png`、`settings.png`、`works.png`、`account.png`。尚未加入微信混用，未验真实平台、付费模型、人工双击或全新 Windows，未部署或发行。

- 2026-12-14，P4 · 抖音 0.2.2 与 B 站共用[聊天与只读历史](../../cmd/application-workbench/bili-ui/chat.js)及[模型调用](../../internal/workbench/assistant/chat_windows.go)。工作站授权说明包含聊天及查询结果。独立抖音从登录版本解析当前账号，页面不能指定私人身份。游客、已登录账号、模型来源、版本、人格和工具权限分别隔离会话。会话只读回看不会将旧内容带入当前模型。
  - [应用内查询](../../internal/workbench/douyindesktop/chat_windows.go)在会话确认后提供 `douyin_works`，有评论授权时再提供 `douyin_comments`。只读当前账号公开作品及可达评论页，楼中楼核对主评论。支持指定页码、页大小和页内起点，明确本机数量、未同步和不完整状态。没有平台刷新或写入能力。
  - [Go 测试](../../internal/workbench/douyindesktop/chat_windows_test.go)覆盖授权、拒绝跨账号、分页、长结果续读、断链和取消。[Edge 测试](../../scripts/test_douyin_chat.py)用本机模拟模型核对两种来源的多轮工具选择、上下文、用量、历史、撤权、退出重启、生成中切换及账号隔离。独立模型六次请求共 168 Token，含四次决策完成作品、主评论与楼中楼查询，测试替身未收到新的平台读取。抖音桌面、双来源草稿、B 站聊天回归、工作台相关 Go 测试、工作站文字授权和聊天用例、全仓及构建标签 vet、JS 语法和 7 项构建测试通过。未验真实平台及付费模型。

- 2026-12-14，P4 和 P6 · 干净源码 `d37a1301` 本地开发预览。`dist/previews/BaseStation-Windows-x64-d37a1301.zip` 为 24,103,987 字节，SHA-256 为 `aa241e3eb3a3784a1a903bc796dd1d0fe5d00d4f6683e4dcbff630333521b5ad`。零组件清单及迁移检查、两次启动、身份保留通过。首次联验的 `App-douyin-0.2.2-Windows-x64-d37a1301.zip` 为 10,783,258 字节，SHA-256 为 `83814ddfa35d54a7d4474f87dac3831c630eb55e6dd800f112b62b752ab88a55`。中文目录解压后，原包读取合成账号预置快照，聊天、工具、权限、用量、历史和断连通过。工作站抖音相关 Go 测试也已结束并通过。
  - 以同一临时用户数据目录先后启动 0.2.1、0.2.2、0.2.1、0.2.2，验证新版继承本机设置和草稿，回退后可修改草稿，再升级能读回改稿和聊天。旧工作站 `4befec67` 虽可连接并起草评论，但无法聊天。核对没有模型请求和自动回退后，补充聊天错误提示和[升级与回退说明](../windows-release-layout.md)。未在正式目录安装或操作真实数据，未验全新 Windows、人工双击和线上下载。

- 2026-12-14，P4 · 抖音 0.2.2 选用含新版提示与升级说明的 `dist/previews/App-douyin-0.2.2-Windows-x64-699ce0a7.zip`，10,784,344 字节，SHA-256 为 `800d153c33d14bfcd0c0d5da81bbf8af90bcc64574279ef6e3bc534e561d6855`。原包校验、四文件和说明内容、工具发现、中文目录移动、配套 `d37a1301` 基础工作站和独立 AI 聊天测试通过。截图 `dist/previews/douyin-0.2.2-699ce0a7/chat.png`。旧版工作站提示已在提交前用临时构建复测，正式运行和发布状态未变。

- 2026-12-14，P4 · 抖音 0.2.3 的[媒体服务](../../internal/workbench/douyindesktop/media_windows.go)在作品同步时尝试缓存本人公开作品封面，按账号加密。视频和图文由用户点击后读取，核对账号、作品页、公开状态、审核状态和媒体类型。优先使用创作者中心实况信息，缺失时按同一作品和图片数核对图文页。后台保留临时来源，页面只收到本机临时地址，模型仍只查文字。沿用原读取组件的单图 2 MiB、单视频或实况 32 MiB 上限，详见[使用说明](../windows-release-layout.md)。
  - [权限测试](../../internal/workbench/douyindesktop/media_windows_test.go)验证替换编号、账号变更、私密和审核中作品、错误类型、旧实况版本、撤权中断及旧地址拒绝。[Edge 桌面](../../scripts/test_douyin_media.py)以测试替身返回合成平台数据和 FFmpeg 临时生成的无声测试片，实际解码横版视频、竖版实况，暂停并拖至 4 秒，验证图文翻页、按字节范围读取、换号和离线封面。未使用真实平台、媒体或登录资料。
  - 抖音原桌面、双来源草稿、聊天和只读工具回归通过。B 站桌面播放、原工作站画廊与媒体授权、底层抖音媒体读取相关用例、独立抖音 go test -race、全仓 vet、JS 语法及 7 项组件构建检查通过。未部署、未发版。

- 2026-12-14，P4 · 干净源码 `e2995854` 构建 `dist/previews/App-douyin-0.2.3-Windows-x64-e2995854.zip`，10,870,742 字节，SHA-256 为 `12bc39264140d7d9fdd2b8e97e4801401cdc61ed9d5aa456ba4c3f660e53e583`。四文件和说明内容、工具发现、包完整性及中文目录移动通过。解压后的原程序在空 PATH 和临时用户目录读回合成账号的加密封面，视频保持未加载，未触发新的网页读取。播放及拖动用替换网页读取边界的测试构建，截图为 `dist/previews/douyin-0.2.3-e2995854/video.png` 和 `motion.png`。未验原程序联网播放、人工双击、全新 Windows、线上下载。

- 2026-12-14，P4 · 抖音 0.2.4 的[通知服务](../../internal/workbench/douyindesktop/notices_windows.go)在授权时核对同一网页账号对应的通知和创作者标识，不展开通知列表。手动读取每批 1 至 5 页，沿用[网页协议](../../internal/stationbrowser/douyin_notice_windows.go)和续读校验。按账号加密保存编号、类型、时间、作品编号和进度。复用原账号开关和执行回合表格，按北京时间和作品每半小时归组，支持日期、状态、作品筛选。通知不授予评论访问权，不把网页可见文字或候选编号当作可回复楼层。
  - [权限测试](../../internal/workbench/douyindesktop/notices_windows_test.go)核对拒绝错误账号、无已读许可、旧授权和失效游标。[Edge 桌面](../../scripts/test_douyin_notice.py)验证仅手动触发读取、后页不可用、离线保留、重启续读、去重、筛选、回原作品、撤权与换号。合成账号甲两页三条，乙零条。未读取真实通知，未发送互动。
  - 工作站与网页通知关联测试、抖音桌面评论、B 站互动桌面回归、独立抖音竞态检查、Go 相关包、全仓 vet、JS 语法和七项组件构建测试均通过。保留手动确认，不自动拉取或交给模型。

- 2026-12-14，P4 · 干净源码 `fb67bb7e` 构建 `dist/previews/App-douyin-0.2.4-Windows-x64-fb67bb7e.zip`，10,944,777 字节，SHA-256 为 `1221fac1c3f49243db1eed715975f8730983adef39cf4873cc90984e0d4add4f`。四文件、说明内容、包校验、工具发现、离线评论和中文路径解压通过。空 PATH 和临时用户目录下，解压的原程序读回合成账号的加密通知，核对本机刷新、状态与日期筛选、展开、跳转及撤权。原程序截图 `dist/previews/douyin-0.2.4-fb67bb7e/rounds.png`。授权探测、同步、断网续读和换号用合成网页边界测试构建验证。未验真实账号、人工双击、全新 Windows 或线上下载，未替换正式安装。

- 2026-12-14，P4 · 抖音 0.2.5 在现有账号页分别授权评论点赞和发送，关闭读取一并撤权。原评论区和草稿编辑器增加确认操作。[独立端](../../internal/workbench/douyindesktop/interactions_windows.go)对照当前账号、本人公开作品、作者、楼层和已保存草稿版本，联网前后校验，提交前按账号和作品加密记录。浏览器按点赞方向核对网页请求和返回，回复核对同一目标下新增的本人回复编号。已回执的相同正文禁止重复发送，结果不明禁止自动重试。点赞可只查当前状态，回复仍需人工去平台核对。旧评论缓存先刷新，聊天工具不提供写入。
  - [本机 Edge 合成网页](../../internal/stationbrowser/douyin_desktop_interaction_windows_test.go)验证图文取消点赞、楼中楼回复、账号和主楼不符时无提交，原视频点赞、评论读取、回复、限频和工作站相关回归通过。页面需要可核对的账号、评论、控件和回执，实际网页兼容性未验。独立端的去重范围限本机当前用户的独立抖音工作台，未和旧工作站共享回执。
  - [桌面测试](../../scripts/test_douyin_interaction.py)在网页层替换为合成返回，验证拒绝确认、点赞与取消、回执丢失、核对状态、未保存禁发、修改后发送、重复拦截、重启读回与撤权。[权限和并发测试](../../internal/workbench/douyindesktop/interactions_windows_test.go)覆盖过时评论、错作品、旧请求、发送前草稿变化、缺失回执、并发和撤权。抖音原桌面、双来源 AI、通知、媒体和 B 站共用编辑器发送回归通过。Go 相关测试、独立抖音竞态检查、全仓 vet、JS 语法及七项组件测试通过。未访问真实账号或外发。

- 2026-12-14，P4 · 干净源码 `b76381a7` 构建 `dist/previews/App-douyin-0.2.5-Windows-x64-b76381a7.zip`，11,007,723 字节，SHA-256 为 `89df15ee8a3a337779892f060cdbf63c62aa8d1f5b943f3374588875670a89fc`。四文件、包说明、完整性、工具发现、离线评论和中文路径解压均通过。在临时用户目录和空 PATH 下，解压原程序启动后能读回主评论待核对提示、草稿和子评论回复编号，待核对禁发，撤销并恢复读取后两项互动许可仍关闭。截图 `dist/previews/douyin-0.2.5-b76381a7/interactions.png`。写入只使用合成场景。真实按钮、平台受理及公开可见性未验，未测人工双击、全新 Windows 或 Release 下载。

- 2026-12-14，P4 · 独立抖音 0.2.6 复用原审核任务、进度、草稿编辑器、确认弹窗样式和执行回合。[本地审核范围](../../internal/workbench/douyindesktop/review_windows.go)只纳入本机已同步的主评论和楼中楼，缺少作者信息、已取得回复编号或结果不明的目标跳过。生成可取消、补写，保留非空草稿。工作站模型和人格、独立模型、授权及评论快照分别核对。仅人工确认发送，默认不勾选。未判断跨渠道已回复和本人评论，用户需在发送前逐条检查。
  - [批量记录](../../internal/workbench/assistant/douyin_review_windows.go)按当前账号加密保存，确认绑定任务、评论、草稿版本和上次回合。提交前复核来源及取消状态，每条复用原单条核对。若提交结果待核对或失败，保留前面已完成的项目并停止后续项。断电中断后已在提交的项目标为待核对，未提交的不会自动续发。同一作品多个回复遇到重复编号会保留待核对状态。
  - [桌面测试](../../scripts/test_douyin_review.py)使用隔离工作站与本机模拟模型，验证取消、补写、继承、切换独立来源、保留手工修改、选一条后返回、确认两条、回合读回及无通知授权也可查看发送历史。提交使用合成平台。[批次测试](../../internal/workbench/assistant/douyin_review_windows_test.go)覆盖取消、切换、异常结果、旧登录、替换选项、草稿变化、重复确认与中断。[独立端测试](../../internal/workbench/douyindesktop/interactions_windows_test.go)覆盖快照变化和重复编号。B 站审核与发送、抖音原桌面、双来源 AI、通知和单条互动回归通过。Go 相关包、批次和独立端竞态、全仓 vet、JS 语法和七项构建测试通过。未访问真实平台、付费模型或替换正式目录。

- 2026-12-14，P4 · 干净源码 `124887ef` 构建 `dist/previews/App-douyin-0.2.6-Windows-x64-124887ef.zip`，11,095,860 字节，SHA-256 为 `41cf78a319aaecb0637ad089d81577e034d4925bd1f2b33162790be4d890d980`。四文件、包说明、完整性、工具发现、离线评论和中文路径解压通过。临时用户目录及空 PATH 下，解压原程序配合隔离工作站和模拟模型完成批量生成、取消、补写、人工保存、切换独立来源和重启读回。合成账号及平台写入由测试构建提供，原程序读回两个不同的合成编号，已处理的楼层不再进入候选。截图 `dist/previews/douyin-0.2.6-124887ef/review.png` 和 `delivery.png`。未验证真实账号或平台写入，未测人工双击、全新 Windows 或线上下载。

- 2026-12-14，P4 · 抖音 0.2.7 复用原「一键点赞」、确认弹窗和回合详情。开启评论读取和点赞权限即可按作品核对本机已同步的主评论和楼中楼。无需模型或互动通知。排除本人、归属不明、已点赞、本机手动取消、旧版来源不明的取消记录和待核对项。该规则仅用于批量点赞，回复仍需人工核对。
  - [归属核对](../../internal/stationbrowser/douyin_comment_authors_windows.go)仅查看同步中页面正常加载的评论列表，核对会话、文档、作品、根评论、评论编号、网页作者标识与正文，按数字账号摘要判定本人。本机缓存新增归属结论和已赞标志，界面与模型不接收数字账号或响应原文。信息缺失时仍能浏览，旧缓存需重新同步。未推断其他客户端的手动取消。
  - [执行记录](../../internal/workbench/assistant/douyin_review_windows.go)绑定授权、范围、目标和互动版本，逐条复用单条提交前的检查。页面已赞、评论失效或记录变化时跳过，失败或结果不明则停止。取消仅影响后续提交，中断不会自动重试。
  - [隔离 Edge](../../scripts/test_douyin_likes.py)已验同作品一条本人评论排除、两条待确认、返回无操作、提交、手动取消与重启读回。合成浏览器事件、批次和独立端竞态测试覆盖冲突、范围变化、取消、失效项、部分成功、权限变化、重放及中断。相关 Go 包、工作站与浏览器定向测试、全仓 vet、JS 语法、七项分包测试和抖音单条互动、双来源批量回复、B 站提交回归通过。未接入真实账号或执行平台写入。

- 2026-12-14，P4 · 干净源码 `8211b2e4` 构建 `dist/previews/App-douyin-0.2.7-Windows-x64-8211b2e4.zip`，11,125,386 字节，SHA-256 为 `ff5079c1b8a704424913bb617b85d0624466f66b0f4c5c782447816ba5c7339a`。四文件、说明、完整性、工具发现、离线评论和中文路径解压通过。测试构建以合成平台确认范围、返回、执行两条和手动取消一条。临时用户目录及空 PATH 下，解压原程序重启读回回合和排除结果，未触发平台操作。截图 `dist/previews/douyin-0.2.7-8211b2e4/likes.png` 和 `like-results.png`。未实测真实账号、人工双击、干净 Windows 或线上下载，未部署或发布。

- 2026-12-14，P4 · 抖音 0.2.8 复用[原设置表单](../../internal/stationui/static/creator-workbench.js)的「互动过滤关键词」和保存按钮。按当前登录账号读取和加密保存，支持回车、空白分隔、清空关闭。设置无需 AI 或通知权限，需允许读取作品评论。自动互动开关仍未开放。
  - [批量审核](../../internal/workbench/assistant/review_windows.go)和[提交](../../internal/workbench/assistant/douyin_review_windows.go)按评论正文区分大小写逐词匹配，主评论和楼中楼单独判断。命中的主评论不随子评论进入批量模型上下文。确认范围、补写、生成和实际提交前复核规则版本，变更后即使恢复原词也需重新核对，保留原草稿和已执行结果。单条人工互动不受过滤影响。
  - [隔离 Edge](../../scripts/test_douyin_keywords.py)验证两账号、重启、清空、手动点赞、排除一条及全部排除、本机模拟模型的实际输入与迟到结果。Go 测试覆盖旧版本提交、授权、换号、规则变更后停止点赞或回复、已确认内容防重放。相关包测试和审核竞态、全仓 vet、JS 语法、七项分包测试、双来源抖音审核、抖音批量点赞、B 站审核及提交回归通过。未接入真实平台或付费模型。

- 2026-12-14，P4 · 干净源码 `2cc6bbad` 构建 `dist/previews/App-douyin-0.2.8-Windows-x64-2cc6bbad.zip`，11,132,950 字节，SHA-256 为 `dc9f91211447c2456303d1334b759f28f7ae5d96228a56db7b9758f587ae312b`。四文件、说明、完整性、工具发现、离线评论和中文路径解压通过。临时用户目录与空 PATH 下，解压原程序已验关键词保存、重启、批量范围、仅合格子评论进入模拟模型、全部过滤和修改规则后拒绝迟到结果。换号、登录、授权与单条点赞使用合成平台测试构建，原程序读回清空结果。截图 `dist/previews/douyin-0.2.8-2cc6bbad/keywords.png`。未实测真实平台、人工双击、全新 Windows 或线上下载，未部署或发布。

- 2026-12-14，P4 · 抖音 0.2.9 在原「执行回合」通知详情增加「核对评论」。[独立端核对](../../internal/workbench/douyindesktop/notice_check_windows.go)复用[工作站的评论关系规则](../../internal/workbench/douyin/policy.go)。通知列表或详情只提供定向读取的候选，验证当前账号、本人公开作品、目标评论和直接父评论后，显示主评论或回复本人的楼中楼。冲突、本人评论、其他人的楼中楼和缺失项都不归为可处理。未开放自动互动。
  - 仅在通知与评论读取授权同时有效时按需联网核对。浏览器以作品视频或图文页面自然加载的结构化评论为准，预览缺少目标且有确切楼层时可展开指定楼层。授权变化中断核对。候选路径和结果按账号加密存储，界面不接收候选表或数字作者账号。撤销评论读取隐藏正文，重新授权通知需重同步。历史结果仅供查看。
  - [隔离 Edge 测试](../../scripts/test_douyin_relations.py)已验列表、详情、主评论、直接父评论、页面缺失、冲突、重启和撤权。Go 定向及竞态测试已验账号不符、旧版本、通知重新授权、本人或其他人回复、错误楼层、撤权中断、图文面板和指定楼层展开。原工作站通知及回合、独立端通知分页和桌面浏览回归通过。相关包、全仓 vet、JS 语法和七项分包测试通过。网页接口与登录均为合成数据，未联网读取真实通知或操作真实账号。

- 2026-12-14，P4 · 干净源码 `5d075e0f` 构建 `dist/previews/App-douyin-0.2.9-Windows-x64-5d075e0f.zip`，11,195,850 字节，SHA-256 为 `04cbb1c4666b7fe35b865c6359d87d33d3cf648285265f000d2507a4398283b2`。四文件、说明、完整性、工具发现、离线评论和中文路径解压通过。测试构建以合成账号和网页数据核对通知与评论。解压原程序在临时用户目录、空 PATH 下重启，离线查看四项结果、撤销评论读取后隐藏原文均通过。截图 `dist/previews/douyin-0.2.9-5d075e0f/relations.png`。未实测真实平台、人工双击、全新 Windows 或线上下载，未部署或发布。

- 2026-12-14，P4 · 独立抖音 0.2.10 沿用原作品页按钮、角色及设置开关和执行回合。已同步的本人公开作品才在范围内。通知、评论、点赞分别授权后额外确认公开点赞与可能标已读。无需 AI。选择每 30 分钟检查一次，手动同步及继续读取也会触发，自动翻页不占用手动续读位置。开关只在本次登录和进程中有效。
  - [执行器](../../internal/workbench/douyindesktop/auto_windows.go)只接收本次开启后同步的通知，通知和评论平台秒级时间均须晚于开启，缺失、同秒、过早、未来或顺序不符时跳过。重新核对本人作品、账号、主评论和直接回复本人的楼中楼，提交前重读过滤词。复用单条提交和本机加密回执。平台结果不明时停止，换号、授权变化或关闭开关可中断，已提交的操作不撤回。
  - [Edge 合成账号测试](../../scripts/test_douyin_auto.py)已验未授权禁用、取消、确认、两处开关联动、四条通知中一条新增点赞、一条过滤、一条关系缺失、一条冲突，退出后只读回记录。Go 测试推进到期时间验证定时分页，未实际等待半小时。已验重复、异常时间、本人、作者缺失、历史回执、手动取消、临提交过滤词变化、断开、撤权和不明回执。原通知、评论链、点赞、过滤词与双来源审核回复回归通过。相关包、竞态、全仓 vet、JS 语法与分包测试通过。未读取真实账号通知或实际点赞，跨程序互斥仍待接入。

- 2026-12-14，P4 · 干净源码 `a1644504` 构建 `dist/previews/App-douyin-0.2.10-Windows-x64-a1644504.zip`，11,216,007 字节，SHA-256 为 `8c0ce305950b8408c0137d9ffb29a5db582ac75bdc35cfaf1be042629f235879`。中文路径解压、四文件、说明、完整性、工具发现与离线评论通过。自动执行使用测试构建和合成平台，随后用解压出的未替换程序在临时用户目录、空 PATH 和桌面测试入口离线启动，确认开关关闭、执行回合按条读回结果。截图位于 `dist/previews/douyin-0.2.10-a1644504/` 下的 `auto.png` 和 `auto-results.png`。未实测真实平台、人工双击、全新 Windows 或线上下载，未部署或发布。

- 2026-12-14，P4 · 独立抖音 0.2.11 接通原「作品与发布」和「角色及设置」的自动回复开关。仅在登录和评论、通知、回复授权齐备后单独确认。开启前显示已保存模型、人格范围、可能标已读、调用费用和直接公开发送。点赞与回复共用通知调度，可分别启停，每个开关按自身确认时间筛选。
  - [双来源模型](../../internal/workbench/assistant/douyin_auto_windows.go)核对本机设置和工作站模型、人格版本，独立配置使用自己的服务。目标、主评论和直接父评论命中过滤词或目标已有保存草稿（含清空记录）时跳过。[自动回复](../../internal/workbench/douyindesktop/auto_reply_windows.go)生成后重新联网核对关系和账号，复用单条提交与本机加密回执。执行回合显示结果、模型、正文及编号，待核对时停止。未保存的编辑及其他程序记录不在本次草稿保护范围。
  - [隔离 Edge 测试](../../scripts/test_douyin_auto_reply.py)使用临时账号、本机工作站程序和回环模拟模型，已验继承开与关、关站后独立运行、工作站退出、在途撤销授权、独立切换工作站、迟到回复不提交、主评论及楼中楼、重启离线读回。Go 测试已验预览失效、两开关组合、人工草稿、过滤、关系变化、重复通知、回执不明及定时触发前检查配置。自动点赞回归发现切页时会短暂沿用旧开关，已改为授权读取完成再启用，延迟响应测试通过。单条、批量审核和关键词回归、相关包、竞态、全仓 vet、JS 语法及七项分包测试通过。未使用真实账号、外部模型或发送真实回复。

- 2026-12-14，P4 · 干净源码 `63d35791` 构建 `dist/previews/App-douyin-0.2.11-Windows-x64-63d35791.zip`，11,236,727 字节，SHA-256 为 `3f2f2a6818b2955f24bc8591bddffcf8d8045f36340e528127d8f22d8ef62501`。四文件、说明、完整性、工具发现、离线评论及中文路径解压通过。测试构建和合成账号执行双来源自动回复。解压原程序在临时用户目录、空 PATH、桌面测试入口下重启，验证开关关闭、无联网读取、原回合可读回回复正文及编号，断连、撤销和切换的未提交项没有回复回执。截图 `dist/previews/douyin-0.2.11-63d35791/reply-{station,plain,independent}.png`。未实测真实账号、人工双击、全新 Windows 或线上下载，未部署或发布。

- 2026-12-14，P4 · 抖音 0.2.12 沿用原评论区。工作站和独立工作台无需 AI 连接，在同一 Windows 用户下通过[本机执行锁及加密记录](../../internal/workbench/douyincoord/coord.go)核对新提交。两端使用浏览器已登录创作者 UID 的同域摘要，按作品及评论编号处理，提交前先落待核对状态。只共享互动状态、手动取消标识、版本和编号。作品点赞不走评论锁。
  - [工作站提交](../../internal/station/local_douyin_coord.go)在浏览器提交前绑定实际账号，旧点赞表与新回执不一致时采用新状态。手动取消后批量和自动操作跳过，人工可以重新点赞。原列表显示回复编号或待核对提示。[独立端](../../internal/workbench/douyindesktop/interactions_windows.go)保留原草稿与本地正文摘要，审核清单按最新记录作废。已验证另一端先获得回执时，生成前跳过模型、生成中放弃提交。两端同时生成仍可能计费，建议同账号只在一处开启自动互动。
  - [双进程测试](../../internal/workbench/douyincoord/coord_windows_test.go)已验同账号跨作品争用、不同账号独立、子进程未解锁直接退出后的待核对、损坏拒绝和加密。工作站定向测试、Edge 合成网页的账号绑定和评论操作、独立端竞态、批量点赞与回复、自动点赞、模拟双来源自动回复、单条互动与重启、相关 Go 包、全仓 vet、JS 语法及七项分包测试通过。未跑全库 Go 测试，未实测真实账号、两个真实客户端同时提交、其他设备、整机断电或付费调用。正式运行目录未变。

- 2026-12-14，P4 · 干净源码 `0aebc262` 的独立抖音 `dist/previews/App-douyin-0.2.12-Windows-x64-0aebc262.zip`，11,248,568 字节，SHA-256 为 `313b98b39cbbde2701d9de3f417c38314aadc176b83ff18c38a1076e9f35fa11`。已验四文件、说明、完整性、工具发现、离线评论和中文含空格路径解压。[合成账号和测试程序](../../scripts/test_douyin_interaction.py)操作点赞、取消、核对及主子评论回复。解压原程序通过 `--desktop-stdio` 在临时用户目录和空 PATH 中离线重启，沿用创作者工作台，已核对回复编号、待核对提示、草稿和禁止重发，撤权后未发送。截图 `dist/previews/douyin-0.2.12-0aebc262/interactions.png`。配套工作站需含本次内置抖音代码，旧正式版不具备此协调能力。未人工双击、未验全新 Windows 或线上下载，未部署或发布。

- 2026-12-14，P4 · 抖音 0.2.13 在[原账号页](../../internal/stationui/static/creator-workbench-account.js)的「本机互动记录」加入「核对历史互动记录」。工作站和独立工作台分别读取自己持有的旧记录，显示同一账号标识、可合并和保留的评论数、待核对项及跳过原因。无需连接 AI，取消不写回执。确认时重新核对账号、权限、导入内容和共享记录，逐作品加密保存。[合并规则](../../internal/workbench/douyincoord/history.go)分别保护新版点赞和回复，旧记录保留手动取消及不明状态，回复编号冲突标为待核对。不恢复任务或导入正文、凭据和草稿。
  - [工作站](../../internal/station/local_douyin_history.go)按本机主人和账号摘要读取评论点赞表，分页验证不可变回复任务、通知与评论关系、提交检查点和完成回执。通知编号不能代替评论编号。已授权通知时额外统计当前通知范围内无法匹配任务的旧回合。未提交草稿、失败和已取消的任务不导入。[独立端](../../internal/workbench/douyindesktop/history_windows.go)仅按已同步公开作品查找本账号私有文件，按旧记录的回复编号和正文摘要映射核实成功。未同步、已删除或转私密作品无法枚举，无法对这些作品给出漏项总数。
  - [工作站接口测试](../../internal/station/local_douyin_history_windows_test.go)通过临时 SQLite、合成通知与实际本机任务存储验证受理、待核对、无效编号、跨账号排除、孤立回合、重复确认及过期版本。[桌面测试](../../scripts/test_douyin_interaction.py)已验同版模拟旧布局和 `--old-writer` 使用 `63d35791` 的 0.2.11 旧存储代码，两种方式均经原页面取消、确认和重复核对。另验先后顺序、并发变更、撤权、待核对保护。相关 Go 包及定向测试、竞态、全仓 vet、JS 语法和七项分包测试通过。未跑全库 Go 测试、未读取真实旧库或访问真实平台，未部署或发布。

- 2026-12-14，P4 · 干净源码 `288f8862` 构建 `dist/previews/App-douyin-0.2.13-Windows-x64-288f8862.zip`，11,263,225 字节，SHA-256 为 `979baa944cca79abe9299f13703d568fca7fe7bc4e607540128d1728229f8fc2`。已验四文件、说明、完整性、工具发现、离线评论和中文含空格路径解压。在临时目录用 0.2.11 的登录库、互动和自动回复存储代码配合合成浏览器生成私有文件，未预置共享回执。解压出的未修改程序在空 PATH 下通过 `--desktop-stdio` 启动，原账号页取消预览时无共享快照，确认后合并两件作品下三条评论，其中一条待核对，重复核对保留三条。作品页读回草稿及楼中楼回复编号，禁止重发待核对项，撤权后隐藏操作。截图 `dist/previews/douyin-0.2.13-288f8862/history.png` 和 `interactions.png`。未实测真实旧版整机升级、人工双击、全新 Windows 和线上下载。正式安装未更新。

- 2026-12-14，P4 · 抖音 0.2.14 在[现有创作者工作台](../../internal/stationui/static/creator-workbench.js)启用「制作与发布」，共用原草稿栏、任务列表和[发布审核弹窗](../../internal/stationui/static/publication-review.js)。导入本机成片后可预览、保存、编辑替换或取消。标题、简介、话题、可见范围可在审核时修改，默认仅自己可见。无需 AI 或评论授权。仅保存到本机，未开放发布授权、上传、提交和续传。
  - [成片存取](../../internal/workbench/publicationmedia/media_windows.go)与 B 站复用流式导入和摘要核对，B 站仍只接收 MP4。抖音按账号隔离，素材清单由当前 Windows 用户加密，视频副本和含标题、简介的 SQLite 任务库不加密，见[安装说明](../windows-release-layout.md)。[本机草稿](../../internal/workbench/douyindesktop/publication_windows.go)按登录版本、账号、任务版本和内容摘要核对修改，复用原任务编号，保存审核修改不产生发布许可。取消保留成片。
  - [接口测试](../../internal/workbench/douyindesktop/publication_windows_test.go)已验重复导入和保存、失效登录、同源分段预览、旧链接失效、切换账号再返回、旧版本修改与取消被拒、同大小视频替换后拒绝审核、发布请求被拒。[桌面测试](../../scripts/test_douyin_publication.py)用合成登录和两段本机生成的 2 秒视频，在 Edge 检查播放时长、审核修改、重启替换视频、取消保留文件及换号隔离。B 站合成投稿流程、相关 Go 包测试、定向竞态、全仓 vet、JS 语法和七项分包测试通过。未跑全库 Go 测试，未连接真实平台、调用付费模型、部署或发布。

- 2026-12-14，P4 · 干净源码 `a4805957` 构建 `dist/previews/App-douyin-0.2.14-Windows-x64-a4805957.zip`，11,407,134 字节，SHA-256 为 `7dd89d3b7ddaff701b3d4c0798b2a32df4e9c95f9894211b95eb2cd998c986bf`。四文件、说明、完整性、工具发现、离线评论及中文含空格路径解压均通过。先用带模拟浏览器的构建在临时账号导入 MP4，保存草稿和审核修改。再用解压出的未修改程序在空 PATH 下以 `--desktop-stdio` 离线重启，Edge 原工作台读回草稿，将成片换为 WebM，修改标题并保留话题及好友可见设置。原任务仍只有一条，取消后两段视频均保留且字节相同。换号隔离使用模拟浏览器。已核对本机截图 `dist/previews/douyin-0.2.14-a4805957/drafts.png` 和 `review.png`，草稿按钮完整可见，审核窗无空图标。未验人工双击、全新 Windows、真实登录、平台提交和线上下载。正式安装未更新。

- 2026-12-14，P4 · 抖音 0.2.15 在[原账号页](../../internal/stationui/static/creator-workbench-account.js)加入默认关闭的「允许发布作品」，和评论、通知、AI 权限分开。[原审核弹窗](../../internal/stationui/static/publication-review.js)保留本机保存，按可见范围显示提交操作，再次确认后才上传。发布账号标识沿用互动记录的前 12 位。审核凭据绑定登录、任务与版本、清单、目标账号及上次投稿记录。
  - [共用网页提交流程](../../internal/workbench/douyinpublication/engine.go)从工作站提取，保留提交前记录、平台拒绝、回执查询、按时间范围和文案查找原稿、迟到结果落盘。网页适配器兼容话题并校验合计字数。[独立端](../../internal/workbench/douyindesktop/publication_bridge_windows.go)使用专属浏览器目录及账号核对，短路径暂存上传副本，持有禁止写入和删除的 Windows 文件句柄，核对摘要后上传。关闭发布授权仍可查本账号原任务。工作站与独立端各自持有登录和业务记录。
  - [投稿记录](../../internal/workbench/publicationmedia/history_windows.go)按应用、当前 Windows 用户、账号及成片摘要加密标记。提交前先登记待核对，受理后更新。实测发现找回回执后重复提示仍显示不确定，已让[回执核对](../../internal/apphost/publication_history.go)只更新同一提交留下的标记，验证较早任务的迟到回执不会覆盖较新记录。重复使用同一成片需勾选确认。不同设备、重新编码及内置抖音的投稿不在此范围。
  - [独立端接口](../../internal/workbench/douyindesktop/publication_bridge_windows_test.go)与[Edge 桌面](../../scripts/test_douyin_publication.py)已验模拟登录、实际导入、关闭确认框不上传、上传中途停止并取消、继续发布、换号、撤权、过期凭据、锁定成片、平台拒绝、结果不明禁止重发、重启查找原稿、查询作品编号和重复投稿。工作站定向投稿、独立抖音和 B 站、宿主及抖音适配器相关 Go 测试、定向竞态、全仓 vet、JS 语法、七项分包测试、旧互动记录迁移及 B 站模拟投稿通过。未跑全库 Go 测试，未验真实网页或平台提交，未部署、付费调用或发布。

- 2026-12-14，P4 · 干净源码 `da6d0942` 构建 `dist/previews/App-douyin-0.2.15-Windows-x64-da6d0942.zip`，11,570,006 字节，SHA-256 为 `02bf07970805089ef8a793374bf2427f681f51a6f8202990869b30e8b58f8e2a`。已复核文件哈希、四文件清单、说明、完整性、中文含空格目录解压、工具发现和离线评论。Edge 在隔离目录验证两种程序。带模拟浏览器的测试构建负责合成登录、上传停止和取消、提交及丢失回执后重启核对，只记录一次模拟提交。解压出的未修改程序以空 PATH 和 `--desktop-stdio` 离线启动，读回草稿并替换成片，另一次启动读回已发布编号。同一 MP4 改标题新建草稿仍提示已受理，重复确认默认未勾选，保存审核修改未提交。截图 `dist/previews/douyin-0.2.15-da6d0942/approval.png` 和 `duplicate.png`。未实测人工双击、全新 Windows、真实账号或线上下载，未改正式安装。
  - 下一项微信原界面入口已定位。`internal/wechatui/assets.go` 注册现有 HTML 和 `/assets/wechat/` 资源，`bridge.js` 依赖连接编号、会话、画布、执行回合及工具目录。独立包需接入这些本机接口并沿用现有页面，保留工作站内嵌入口。现有微信预览仍为 0.1.15。

- 2026-12-14，P4 · 微信 0.2.0。纠正上次对 UI 入口的判断。应用卡片和工具目录均调用 `openLegacyWechatConsole`，Windows 经 `wechat-legacy-console-open` 启动 wechat-admin。独立程序以 `workbench_wechat` 标签直接使用 internal/admin 的 HTML、样式、脚本与管理器。未另建业务界面，未改工作站应用卡片。旧 scripts/test_wechat_rounds_ui.py 等待已移除的密码控件，未用它证明当前界面通过。首次离线运行缺少夜海背景和立绘，现共用这两项原图。
  - 私有目录为 `%LOCALAPPDATA%/AgentHome/Workbenches/wechat/Private`，互斥启动。独立进程清理继承的工作站环境变量，禁用兼容工具的默认地址，不挂载工作站首页。一次性随机启动凭据换取控制台会话，保留同源和 CSRF 检查。离线包未附带 wx.exe，扫码及启动 Agent 按钮禁用，服务端也明确拒绝。真实账号、收发、业务工具、工作站 AI 和独立 AI 切换均未验收。
  - 新增 `scripts/test_wechat_desktop.py`，用隔离 Edge 访问实际程序，验证无会话、错误来源、重放、缺 CSRF、重复启动、离线操作拒绝、原有页面、画布和重启。单组件 7 项、JS 语法、带标签的 Go 入口与桌面测试、管理端原桌面与画布用例、相关 vet 及 `go vet ./...` 通过。
  - 扩大管理端测试时有三项失败，使用 Go overlay 换回 `d37433ac` 管理端后单独复现相同结果。`TestCachedRecordingTranscriptionUsesAuthorizedStationAudio` 缺媒体运行时，`TestOwnerRequestIsAuthenticatedIdempotentAndUsesProductionInput` 预期文本与现有任务文案不符，`TestLocalAndLegacySessionsAreIndependentInOneBrowser` 旧工作站登录接口返回 405。保留待核，不计为本次通过。

- 2026-12-14，P4 · 干净源码 `52c1b3c6` 构建 `dist/previews/App-wechat-0.2.0-Windows-x64-52c1b3c6.zip`，21,088,321 字节，SHA-256 为 `edc27498f1e27835328b390a51834e1a245130cc0e1ab20076801d779ee077f6`。复核四文件、说明、清单与摘要，解压至中文含空格目录，未装公共工具时独立发现结果为空。空 PATH、临时 LOCALAPPDATA、`--desktop-stdio` 启动解压出的 WeChat.exe，隔离 Edge 通过六项导航、离线提示、会话和启动互斥、画布改名保存、关闭退出、重开恢复。截图在 `dist/previews/wechat-0.2.0-52c1b3c6/` 下的 overview.png、canvas.png、accounts.png。
  - 复查截图时快速离开工具页曾有一次 `/api/plugins` 返回 503。测试已明确等待工具配置读完，截图时结束过渡动画，原 ZIP 重新验收通过。另在同一包连续切换工具、角色、设置，8 次工具读取均为 200。原 503 原因未确定。未验人工双击、全新 Windows、微信原生服务、真实业务和线上下载。正式安装及登录未动。
  - 下次接微信原生服务时先核对 [WindowsRuntime](../../desktop/windows/WindowsRuntime.cs) 的包校验及 [WechatStationRuntime](../../connected-apps/wechat/adapter/windows/WechatStationRuntime.cs) 的启动和退出。使用独占进程、独立配置和随机本机端口，核实 PID、数据目录、服务实例和归属代次后再接管理端。不要连接或停止正式进程。

- 2026-12-14，P4 · 微信原生桌面 0.2.1。仅当微信应用构建同时指定 `-WithWeChatRuntime -WeChatRuntimeDirectory` 时打包原生程序。按独立摘要清单与运行时清单逐一校验 18 个文件，程序嵌入 wx.exe 和 10 个 DLL，7 份许可及声明附在 README，保留四文件结构。默认仍可单独构建离线 0.2.0。未提交任何第三方程序、登录或密钥。
  - 初次启动被原生服务拒绝，已改为创建时即限定当前用户和系统、显式指定所有者。使用独立数据目录、进程作业对象与随机回环端口，每次新连接在发送凭据前核对连接对端 PID，启动核对服务 ID、归属代次、PID 和数据目录，退出复核并带实例信息请求关闭。空白目录的账号列表正常返回，desktop 账号查询返回 `404 account_not_found`，仅控制台将该情况显示为未登录，业务调用仍返回错误。
  - 使用空 PATH、临时 LOCALAPPDATA、隔离 Edge 和真实原生程序验证未登录状态、导航、画布保存重启及正常退出。另在独立临时目录强制结束测试父进程，确认其 wx.exe 随之退出，同一测试目录重新启动并正常关闭。异常退出可能遗留解压的临时程序目录。正式进程未停。原生客户端测试、桌面入口和归属测试、管理端针对性测试、单组件 8 项、带标签 vet 及 `go vet ./...` 通过。未发起扫码、未触发真实微信收发、未调付费模型，未验全新 Windows。

- 2026-12-14，P4 · 干净源码 `56091fd7` 构建并验收两个 Windows x64 独立包。原生版 `dist/previews/App-wechat-0.2.1-Windows-x64-56091fd7.zip` 为 38,508,483 字节，SHA-256 `42f4059600b9efc944fc79a4d46dbb35dc07c6952949fbd1beef98ca26ee3c4e`。离线版 `dist/previews/App-wechat-0.2.0-Windows-x64-56091fd7.zip` 为 21,126,435 字节，SHA-256 `278cf35c015d0a83d110024ecbeba72626eedfd2e51a616eb1d7d1d1bc14377c`。
  - 各自在中文含空格目录解压，核对四文件、单组件摘要、原生许可和未装工具时的独立发现。实际解压程序用空 PATH、临时 LOCALAPPDATA 和 `--desktop-stdio` 接入隔离 Edge。原生版启动独立 wx.exe、建立私有注册库、显示未登录，扫码按钮可用但未点击。离线版未创建原生目录，明确禁用扫码及启动。两版均通过六项导航、重复启动互斥、会话保护、画布保存、关闭、重开和正常退出后回收临时程序。截图在 `dist/previews/wechat-0.2.1-56091fd7/` 和 `dist/previews/wechat-0.2.0-56091fd7/`。仍需人工双击及干净系统验收。正式进程、登录与配置未动，未发布。
  - 接续合成业务验收时可复用 `internal/admin/accounts_test.go`、`catalog_sync_test.go`、`internal/linuxnative/catalog_test.go` 和 `internal/bot/bot_test.go` 的合成数据。保留现有账号管理、会话与执行回合界面，测试替身不得进入正式包。

- 2026-12-14，P4 · 微信原生工作台 0.2.2。新增 `scripts/test_wechat_message_chain.py`，只在临时 Go overlay 中替换原生服务启动和模型端点。隔离 Edge 使用原控制台、真实管理器、微信客户端、消息队列和本地记录，平台和模型均为本机模拟。合成账号和 API 配置通过控制台接口设置，未测试扫码。未授权会话被跳过且未读取消息正文。允许的私聊和群聊各发起一次模型请求与一次模拟投递，核对会话、正文、独立幂等键、受理状态和持久化的模拟服务端编号 6001、6002。
  - 复现关闭角色引擎后同步生成阻塞取消的问题。旧版收到取消仍提交了第三条模拟消息。新增按会话和消息编号匹配的调用取消，工作线程在模型请求前后处理关闭请求，保留持久化责任。原「活动 → 执行回合」点取消时先收到成功响应，再放行模拟模型返回，未出现第三次投递。界面同步提示已取消后续处理，明确已提交的消息仍可能送达。重启后再启动 Agent，消费位置不变，既未重复调用模型也未补发。
  - 证据 `dist/previews/wechat-chain/rounds.png`、`cancelled.png`。通过直接模型迟到返回、同编号不同会话、持久化、接收和授权相关 Go 用例及针对性 `go test -race`，JS 语法、单组件 8 项、入口与管理端相关测试、带标签 vet 和 `go vet ./...`。不能据此确认真实微信受理、对端收到、角色引擎复杂任务、撤回已提交消息或付费模型可用。

- 2026-12-14，P4 · 使用干净源码 `1f0057cd` 构建 `dist/previews/App-wechat-0.2.2-Windows-x64-1f0057cd.zip`，38,513,011 字节，SHA-256 `a8ef63f95158cbc8822c041e9fadb468319a3b8ae59949c15519bab98e9452aa`。核对四文件、摘要、许可、使用说明、空工具发现及无测试令牌文件名。中文含空格目录解压，空 PATH、临时用户目录、`--desktop-stdio` 与隔离 Edge 实测独立原生服务未登录启动、账号列表、画布保存重开、关闭后回收。收发及取消使用前述临时测试构建，不计真实平台。未替换正式安装，未扫码、未发消息、未发布。
  - 下一项工作站 AI 需特别处理账号隔离。当前 `workbenchlink.BindFor` 和 `CurrentFor` 按应用保存一个修订值，微信主账号和小号可同时运行。设计时避免小号改设置使主账号失效或跨账号复用旧任务。微信控制台现有 `makeModel` 会写 provider-key，工作站代调不应走写本地密钥的路径。独立端仍走自己保存的配置，严禁回退或借用工作站会话。

- 2026-12-14，P4 · 微信 0.2.3 在原工作站设置添加微信授权，在原微信「设置 → 模型与语音」增加来源、检查连接、人格继承与微信角色引擎。修正原页面未加载的 Agent 设置阻塞保存，以及保存模型时自动开启角色引擎的问题。旧宿主保留原角色策略。新建独立小号使用空白默认配置，不复制主号密钥和授权。
  - 按账号目录摘要隔离授权版本。模型、授权或继承变化会停止旧任务，另建消费位置和工作站角色记忆，核对回复范围后再手动启动。切换到工作站时用 Windows DPAPI 暂存原独立密钥，切回时只向相同地址恢复，恢复后清理暂存。工作站密钥和主角色原文留在工作站。工作站端只接文字，拒绝其他应用请求、工具和媒体，生成及提交前核对授权。旧独立配置和本机历史仍保留。
  - `scripts/test_wechat_station_ai.py` 实跑临时工作站、微信控制台、Edge 和原收发队列。微信原生服务和模型均为本机模拟。先用工作站模型且不继承，再开启角色引擎和继承，第二次模型请求包含合成主角色、不含首条正文。重启后第三次生成期间从工作站撤权，未新增投递，连接检查提示重新授权。切回独立配置后只向独立模型发送新消息，未继承人格。截图 `dist/previews/wechat-station/model-source.png`。多账号测试另验主号、两个新增小号的配置、旧表单拒绝、密钥和独立版本，未验多号真实并发收发。
  - 原合成私聊群聊、未授权会话跳过、取消和重启复测通过。两份 JS 语法、8 项组件构建、微信标签入口及桌面测试、管理端与工作站定向测试、连接协议隔离、标签 vet 与 `go vet ./...` 通过。未跑全仓 Go 测试。无真实账号、付费调用、正式部署、外发或发布。

- 2026-12-14，P4 · 干净源码 `f1309bca` 构建配套 Windows x64 独立预览。`dist/previews/BaseStation-Windows-x64-f1309bca.zip` 为 24,192,087 字节，SHA-256 `c3fe6df0893d7612da018168cfdc0936193ec19da29ef33eb87d234f1eb551ee`。空组件目录、两次启动、主人身份、主页和离线草稿通过。`dist/previews/App-wechat-0.2.3-Windows-x64-f1309bca.zip` 为 38,562,581 字节，SHA-256 `bad218796995b715659a4acaaba44b287e41a38cfc899a3ae1da4b8ec4e4d59a`。四文件、摘要、空工具发现、许可、未登录原生服务、导航、画布、重启、关闭回收和无工作站授权提示通过。首次验包把预期的未授权 409 计为故障，验收脚本改为精确断言仅该次检查产生 409，其他错误仍拒绝，复测通过。
  - 中文含空格临时目录同时解压两包，隔离 Windows 用户数据和 Edge。使用包内工作站服务及微信 `--desktop-stdio`，只配置不可调用的回环模型地址和合成密钥。原设置页授权微信、检查连接、继承人格、保存、重开、撤权、切回独立及禁用继承均通过。截图 `dist/previews/wechat-0.2.3-f1309bca/paired.png`、`no-station.png`。未扫码、未操作正式配置，未用真实模型或平台，未验证人工双击、全新系统和线上下载。正式运行进程仍为 12 月 12 日启动的版本。

- 2026-12-14，P4 · 微信 0.2.4。`scripts/test_wechat_multi_account.py` 使用 `f1309bca` 基础工作站 ZIP、临时构建微信工作台、隔离 Edge 与合成原生服务及模型。两个账号用同一联系人、同一消息编号同时收发，主号通过工作站继承人格，小号独立调用。复现两账号的原文字投递键相同，未观察到实际串发。新键分别编码账号、会话、原消息和分段序号后取摘要，保留所有已经落盘的旧键。复测提交目标、模型密钥、提示内容、原账号选择器切换和启用状态重启。主号生成中撤权未再投递，小号仍继续完成两次独立回复。截图 `dist/previews/wechat-multi/main.png`、`second.png`。
  - 合成服务接收小号文字后返回 503。先核对同来源重开，再验证回执未明时切至工作站、切回独立、重开。两个新目录只保留文字回执核对所需信息，没有可重发任务、旧正文或旧消费位置。仅在关闭后的合成数据中提前一次查询期限，按原键查询一次，确认模拟服务端编号 `7201`，未补发或再次调用模型。旧授权失效、错误账号、会话、任务、类型或无服务端编号不能作为受理。核对器只读，独立记录结果，不改变新队列里同编号消息的处理状态。范围限当前仍待核对的已提交文字，需该账号重新启动且保有会话权限，暂停核对、媒体和历史重试键另验。
  - 在旧提交 `a178d419` 上复现了取消任务后漏核迟到回执和待发附件说明未响应明确更正两项失败。已让取消的投递继续只读查证，保留手动关闭回合边界。仅同一发送者对匹配说明的明确更正进入复核，不改变独立附件。针对性 bot、linuxnative、Go 竞态、管理端、工作站、微信入口、桌面、原合成收发取消、8 项组件构建、日志 JS、标签 vet 及 `go vet ./...` 通过。未跑全仓 Go 测试。无真实账号、真实模型或平台受理，未部署或发布。

- 2026-12-14，P4 · 使用干净源码 `a18a1592` 构建 `dist/previews/App-wechat-0.2.4-Windows-x64-a18a1592.zip`，38,568,647 字节，SHA-256 `d7f8b25d55fa1d5d72f937120076590b40ba7c2897b267fcf67e805a0cf64d8a`。核对四文件、清单摘要、使用说明、许可和空工具发现。中文含空格目录解压，空 PATH 和隔离数据，实跑未登录原生服务、原控制台导航、画布保存、无授权提示、重开和退出。与 `f1309bca` 的基础工作站包同目录独立解压，使用回环不可调用模型地址验证授权、保存、检查、重开、撤权和切回独立。证据 `dist/previews/wechat-0.2.4-a18a1592/paired.png`。账号混用和消息链使用前述合成环境，不计真实微信收发。未部署、未登录、未发布。
  - 下一项证据入口。`internal/workbench/wechatdesktop/server_windows.go` 已有独立目录的 `desktop.lock`，不能保护另一个程序目录内的同一微信身份。`cmd/wechat-admin/manager_windows.go` 和独立端最终都进入 `internal/admin/manager.go`。`internal/linuxnative/admin.go` 的 Status.AccountID 读取原生账号 id，需核对是否只是槽位。`internal/linuxnative/accounts.go` 的 DisplayName 从文件传输助手的已发消息取得自身发送者再查昵称，空历史、换号和旧资料均需另验，不能据昵称判定。禁止为获取标识而发送测试消息或读取正式账号资料。

- 2026-12-14，P4 · 微信 0.2.5。核实原生账号 id 只是本地槽位。[原生补丁](../../research/patches/native-client-local-integration.patch)只在本进程验证过的在线登录上，基于 UIN 与自身用户名计算摘要。[微信执行权](../../internal/admin/wechat_execution.go)在同一 Windows 用户下对摘要再散列并持有文件锁。原账号列表和状态栏提示占用或身份不明，未改布局。复核新事件、读取消息和提交前的身份。旧服务缺少身份时拒绝启动，旧管理端不参与互斥。正式版未更新。
  - [双进程测试](../../scripts/test_wechat_execution.py)用实际管理程序、隔离的模拟原生服务和本地模型。先复现旧端拿回账号重复处理，再验证修复。不同槽位同一身份只启动一个回复任务，不同身份并行，正常停止、接回、强制结束测试端再接管均不重复回复。生成期间换身份阻止提交，旧账号目录拒绝新身份。换端时从最新事件开始，本端仅迁移待核文字回执，不共享聊天记录。交接空档需人工查看。同端正常重启沿用检查点。只覆盖自动回复，不代表手动发送、其他任务、跨 Windows 用户或旧版能互斥。
  - 固定上游 `7095ef01`、累计补丁 `34a89eb7`，Windows GNU 工具链和静态 OpenSSL 3.6.3 构建 wx.exe，摘要 `cf51ccdd4444fc08f27f1a816366d0835a08079ace6ab527688fb026dd121d84`。Rust 身份单测、Go 原生包、管理端定向测试、微信标签入口、go vet、两份脚本语法、8 项分包单测、原合成消息链和双账号测试通过。未读取正式微信账号，未真实登录、调用付费模型或外发。

- 2026-12-14，P4 · `b972f6b1` 的微信 0.2.5 初包已验无登录启动、原控制台、画布、重开、退出和配套 `f1309bca` 授权、选择、重开、撤权与切回独立。合成占用截图发现长文字挤压 Agent 标签。改用原状态栏和说明行，1280、1440 宽度检查及双端切换回归通过。微信离线测试构建已核对原控制台 HTML（仅排除独立启动脚本）及六个样式和脚本文件逐字节一致。
  - B 站 0.2.38 打包后，抖音开发更新了共用的账号脚本、主脚本和样式。B 站 0.2.39 跟随当前共用资源重新打包。[两款入口共用测试](../../cmd/application-workbench/creator_ui_windows_test.go)核对页面、主脚本、账号、播放和样式五个文件。各应用保留数据适配器，界面随工作站源码更新。无新布局。

- 2026-12-14，P4 · 干净源码 `ed5cb10e`。以下文件在开发树 `dist/previews`，均为本机验证的开发包。以此处为准，未部署或发布。
  - `App-bilibili-0.2.39-Windows-x64-ed5cb10e.zip`，SHA-256 `03072ba26d2256d94db18fb1925d59f29a2744d72a060245dc897f08baeff811`。中文路径解压，CLI 离线评论和 Edge 桌面回归通过。复用 `App-douyin-0.2.15-Windows-x64-da6d0942.zip`，SHA-256 `02bf07970805089ef8a793374bf2427f681f51a6f8202990869b30e8b58f8e2a`。分开运行两款原包，逐字节比对当前创作者工作台页面、样式、主脚本、账号和播放器，均一致。原四项导航可见。两套标签的入口测试、vet 和 8 项分包测试通过。
  - `App-wechat-0.2.5-Windows-x64-ed5cb10e.zip`，SHA-256 `4e591b1979c09f9365c70bcfa0357b5cfe763926167b05ebb3b5e5d8a8c933e7`。已核对原控制台 HTML（排除独立启动脚本）、三份样式和三份脚本，已验空白用户目录下清空 PATH 后启动原生服务、导航、画布保存、重开和退出。搭配 `BaseStation-Windows-x64-f1309bca.zip` 已验授权、选择工作站、继承、检查连接、重开、撤权和切回独立。未登录、未调用模型。互斥和交接为配套新版双进程合成平台证据，不能推定正式旧版已有互斥。

- 2026-12-14，P4 · 微信 0.2.6。先复现工作站将 503 后的 429 转成普通错误、普通文字回复丢失重试计划。[模型请求](../../internal/deepseek/recovery.go)保留最终 HTTP 尝试的 Retry-After。[工作站](../../internal/station/workbench_ai_windows.go)复查授权后，只回传固定故障代码、状态、尝试次数和等待参数。原工作站不提供这些字段。普通文字和角色引擎共用原队列。工作站、账号绑定、模型或继承人格版本无法核对时停止，原状态栏提示重连。消息时效、回复范围和原有投递约束仍生效。
  - [执行回合](../../internal/admin/static/logs.js)沿用三类状态，增加等待模型重试的说明和下次时间。连接模式用“继续原回合”核对本来源队列，避免把重试写入独立任务库。人工操作不提前清除限流等待。用账号工作目录和来源版本的摘要绑定手动重试。无法证明来源的旧独立回合不能自动迁移或直接再试。
  - [合成回归](../../scripts/test_wechat_station_retry.py)在独立测试目录用实际 Windows 工作站进程、替代原生服务的微信构建、Edge 和本地 HTTP 模型。普通回复 503 后 429 要求等待 5 秒，重开后按原模型和原授权恢复，仅提交一次。401 不重试。等待期间撤权、重新授权、角色开启后等待 2 秒再恢复、90 秒限流时手动继续、切换到独立模式、拒绝旧回合手动转入独立任务、关闭测试工作站后拒绝回退均已验。曾出现角色步骤整体超时，分开观察排队、请求及提交后完整通过。未缩短服务商等待。Go 模型和连接包、定向管理端与消息队列、工作站、微信入口、vet、三份脚本语法及分包单测通过。无真实账号、外发或付费调用。

- 2026-12-14，P4 · 干净源码 `e751c4cb` 两份 Windows x64 预览，位于开发树 `dist/previews`。`BaseStation-Windows-x64-e751c4cb.zip`，SHA-256 `2b6cadd163178af4149b62437769e27a0327fb8f1e9910861b4f3aa1ab770c93`。`App-wechat-0.2.6-Windows-x64-e751c4cb.zip`，SHA-256 `f4ccb61c6892ee3df513094cc84b49711703bfdf080963213519c3ed453dda8a`。零可选组件工作站两次启动、身份持久化和离线草稿通过。微信空账号原生服务、原控制台资源、导航、流程画布和重开通过。中文路径同时解压，工作站授权、来源选择、继承、连接检查、重开、撤权及切回独立通过。未登录或调用真实模型。
  - 本轮另验合成平台的生成中撤权、人格选择和独立回复。使用本轮基础工作站 ZIP、微信测试构建、合成双账号和两套本地模型，原页面换号、重启、切换来源后按原键核对回执、主号撤权和独立小号继续回复均通过。 限流和重连截图在 `dist/previews/wechat-retry/`。正式目录和 Release 未更改。
  - 下一项证据入口。[引用读取](../../internal/bot/quoted_input.go)核对同账号和会话，但还需检查原消息的跨会话来源。[工作站微信](../../internal/station/station_wechat_worker.go)传入 `ProtectQuote`，管理端与独立端尚未找到同等接线。对照[提及上下文](../../internal/bot/mention_context.go)、[人工再试](../../internal/admin/round_actions.go)和角色记忆，用合成收发编号验证旧来源或外部会话内容是否传给模型。

- 2026-12-14，P4 · 微信 0.2.7。先复现同一会话从工作站切到独立 AI 后，引用工作站回复会把旧正文带入独立模型。新增[来源核对](../../internal/bot/scoped_history.go)，原队列仅增加接收摘要和回复限制标记。接收消息检查当前队列、账号、会话、方向、内容摘要和记忆清空代次。回复还需对应原接收记录及已受理文字回执，检查服务端编号、正文和任务来源。无法核实时仍处理当前新写的文字，不恢复旧上下文。旧版、交接前或已清理的记录缺证时也会跳过。
  - [双模型测试](../../scripts/test_wechat_history.py)使用 `e751c4cb` 基础工作站 ZIP、临时构建的微信原控制台、合成原生服务与本机模型。核对实际请求内容，验证本来源收发引用、切换独立 AI、重开、错误会话、伪造正文、切回工作站并继承合成人格。手动重试拒绝引用旧来源回复或将旧请求混入新批次。九条合成请求均只收到一次模拟提交。
  - [Go 测试](../../internal/bot/scoped_history_test.go)覆盖提及和普通群聊窗口、权限收回、清空记忆前后、受限回复标记落盘重读、引用锚点和重试队列保留。修正手动核对从磁盘读取时误用不持久化的 Input.TraceID。Go 原生服务接口包、消息及管理端定向测试、微信入口、vet 和 8 项分包测试通过。原界面未改。未验证真实账号、所有跨会话工具或媒体回执，未部署或外发。

- 2026-12-14，P4 · 干净源码 `01d12c2b` 构建 `dist/previews/App-wechat-0.2.7-Windows-x64-01d12c2b.zip`，37,898,414 字节，SHA-256 `72a2f7d742bde47bc0e3c757db38fd0c3e97c302cd01d5ce07f7655b83fc0b25`。中文路径解压后清空 PATH，核对目录、原控制台资源、未登录原生服务、流程画布、重启和退出。与 `e751c4cb` 基础工作站同时解压，已验原页面授权、选择来源和继承、重开、撤权、切回独立。真实业务仍待授权，不把合成引用测试记作线上收发。
  - 下一项已核对代码入口。`CarryTextReceiptChecks` 当前仅迁移等待中文字回执和投递的当前编号。`delivery.PreviousKeys` 与媒体队列未迁移。对照 `checkMediaReceipt` 现有只读路径，避免把旧正文、媒体资源和可提交任务转移到另一模型来源。测试原编号查询、错误账号、部分语音分片、中断后继续以及防重复提交。

- 2026-12-14，P4 · 微信 0.2.8。[换源后回执](../../internal/bot/previous_receipts.go)按原账号、服务、授权会话、发送编号和媒体来源摘要核对。文字保留每次已提交的编号，准备中的下一次发送不迁移。图片、视频、文件和语音只查询状态，未发现原任务时可按原键查证。旧正文、附件地址、可复用资源编号和执行队列留在原目录。只在原「活动 → 执行回合」提供结果，不会提交、取消、恢复发送或唤醒新对话。
  - [双账号测试](../../scripts/test_wechat_multi_account.py)在停用的合成小号加入早期尝试与图片记录，经原页面切换两次并重启。早期编号失败、文字原键成功、图片一次 GET 成功，核对期间无新模型调用或发送。主号撤权后小号仍能回复。采用临时测试构建、合成平台和本机模型，工作站为 `e751c4cb` 解压版。
  - Go 测试核对分段文字、未提交的下一次尝试、来源或账号不符、语音缺段和重复索引、取消后晚到回执与重启。只记录已确认语音的分段编号。跨会话附件、暂停和缺来源的记录仍待单独处理。未实际上传、未连接正式微信或验证手机播放。
  - 扩大测试发现原任务的进度文字可能使未完成群聊请求提前结束。已修正任务状态和文字统计，避免用文字回执宣称附件已获受理。原控制台的待复核项归入「待处理」。新增发送编号摘要使等待记录可与无正文回执关联，两条相同文字分别核对。`node scripts/test_admin_rounds.cjs` 54 项通过，双账号测试已检查摘要关联及旧回执无正文。
  - `TestCaptionReviewSeesAcceptedVideoAndKeepsTextForDelivery` 在 `15ec8e22` 的 bot 源码上复现旧样例未触发审核，直接访问空模型记录导致崩溃。按原有仅处理明确更正的规则，测试同时输入普通互聊和本人明确更正，检查只保留更正及审核和说明投递。未改变主动分享策略。

- 2026-12-14，P4 · 干净源码 `dc06427c` 构建 `dist/previews/App-wechat-0.2.8-Windows-x64-dc06427c.zip`，37,901,385 字节，SHA-256 `06670c70dce6e1822210473ee9f580b6a77483a992074d8552b5517741e62a82`。解压检查清单、原 UI、未登录原生服务、画布保存、重启退出。与 `e751c4cb` 基础工作站配对确认授权、继承、重开、撤权和独立模式。相关 Go 测试、Go vet（含微信构建标签）、两份 JS 语法、原回合投影 54 项、构建脚本 8 项及仓库检查通过。未重跑全仓 Go 测试。
- 2026-12-14，P4 · [四包混合测试](../../scripts/test_windows_workbenches_together.py)用实际 ZIP、空 PATH 的应用进程、隔离用户目录、本机 Edge 和回环模型。复用上列微信、基础站及 B 站 `ed5cb10e`、抖音 `da6d0942`。三应用在原页面同时连接，抖音改用独立 AI 后三应用重启，再撤销 B 站授权，微信连接仍有效。B 站改用独立来源，抖音连接且禁用继承，微信切回独立。退出测试工作站后，抖音未回退使用独立凭据，B 站独立聊天继续。两款创作者工作台共 7 次同名模型调用，已核对鉴权、角色与聊天隔离。微信原生包无平台登录，未发起 AI 消息。非干净系统和真实平台验收。

- 2026-12-14，P4 转 P5。微信原生 0.2.9 源码在原「会话」页复用当前 Agent 的本机记忆库。连接时按账号和运行目录共用打开的库，切回独立时恢复独立记录。会话引用绑定来源和接管代次，旧页面请求会被拒绝。独立模型和平台导入相关的手动操作在连接模式下明确提示不可用。`TestDesktopRoleMemoryFollowsWorker` 与两项相关来源、鉴权测试通过，涉及的 Go vet 与 JS 语法通过。待后续合包，已验微信 ZIP 仍为 0.2.8。依用户指示开始 P5，未关闭 P4 遗留项。

- 2026-12-14，P5 · 音频工坊 0.1.3。新增[独立工具入口](../../cmd/portable-tool/main_windows.go)、[本机 WAV 处理](../../cmd/portable-tool/audio-workshop.py)与单包构建，保留原 MCP 入口及授权参数。支持选择起点、时长、声道，按帧换算，输出文件存在时停止。校验单个组件时识别携带独立解释器的 MCP 包。空 PATH 下[同一合成音频](../../scripts/test_audio_standalone.py)从 0.25 秒起裁剪 0.125 秒，8 kHz 双声道转单声道。独立和 MCP 两种入口输出逐字节相同，逐帧核对 1000 帧，原件及已有输出未改动。Go vet 已通过。尚未手动操作文件对话框，未替换正式工具。

- 2026-12-14，P5 · 干净源码 `b4fe51ee` 构建 `Tool-audio-workshop-0.1.3-Windows-x64-b4fe51ee.zip`，12,422,233 字节，SHA-256 `02c97f93239b9ee9ae3891652b2846c93e42b333b13278672df4ad827d7c5c66`。中文路径解压独立处理及 MCP 对照通过，B 站原生 ZIP 从 publictools 识别为 standalone。
- 2026-12-14，P5 · [文档工坊](../../cmd/portable-tool/document-workshop.py) 0.1.15 基础包与音频工坊 0.1.4 共用 [本机文件选择](../../cmd/portable-tool/owner_io.py)。[基础文档测试](../../scripts/test_document_standalone.py)以 UTF-8 文本新建 DOCX，按偏移续读，调整主标题至 16.5 磅后从文档 XML 核对 33 半磅、原文及原件摘要，拒绝覆盖已有文件。MCP 读取原文一致。未接入排版渲染、OCR 或 PDF 转换。两包只验证工具进程，不表示工作站 Agent 已获授权。

- 2026-12-14，P5 · 干净源码 `675bfc97` 在 `dist/previews` 生成两个独立包。`Tool-audio-workshop-0.1.4-Windows-x64-675bfc97.zip` 为 12,422,646 字节，SHA-256 `d27e47c3f7f53133da7f06d883a01edf6a9cbf19bb22f23be5a1e797ff05f541`。`Tool-document-workshop-0.1.15-Windows-x64-675bfc97.zip` 为 12,456,439 字节，SHA-256 `535af1ab80c08fbc03fcc20f19e103ec0e723f2801b11b72ef567035d407071b`。两个包分别解压到隔离的 `publictools` 下，空 PATH 运行独立入口及受管协议测试。XLSX 已验共享字符串和公式缓存读取。B 站工作台 `ed5cb10e` 分别发现两个独立工具，无目录错误。手动文件对话框、实际宿主授权和 GitHub 下载仍待验。
  - 公开读取依赖入口已定位到 [公开分享请求](../../internal/admin/share_public_plugin.go)、[检索请求](../../internal/admin/service_plugin_tools.go)、[分享解析](../../plugins/share-reader/runtime/public_share.py)和[检索解析](../../plugins/web-search/runtime/main.py)。保留已有受管调用，先做独立的公开页面读取与参数、结果回传，账号专用授权和需密钥服务另列。

- 2026-12-14，P5 · [网络搜索](../../cmd/portable-tool/web-search.py)与[分享读取](../../cmd/portable-tool/share-reader.py)单独构建。双击按提示输入，命令行返回 JSON。复用原解析器和[匿名读取入口](../../cmd/public-reader/main.go)，沿用公开网络权限检查，不加载个人凭据，保留原受管 MCP 接口。
  - Windows 开发包实读 `https://example.com/` 返回 156 字符正文中的前 32 字符、来源、摘要和续读位置。回环地址被拒绝，视频号短链返回 `wechat_channels_requires_wechat`。[离线验证](../../scripts/test_public_standalone.py)用合成输入验证检索、订阅、正文摘要与分页。两个 Go 命令已编译和 vet。未调用真实搜索提供商、微信账号或付费接口。

- 2026-12-14，P5 · `4b5c2ce8` 干净源码生成 `dist/previews/Tool-web-search-0.3.9-Windows-x64-4b5c2ce8.zip`（SHA-256 `206028ecff20ab54de2b4c4d02b6ca94d9901970d7ab1daca4845d34106c710d`）和 `Tool-share-reader-0.1.14-Windows-x64-4b5c2ce8.zip`（`76abb8e40482aa004d3be60eb2939ec66947f3da1a584609c78278d65be7db5f`）。分别解压，空 PATH 下使用随包环境，B 站 `ed5cb10e` 均识别为独立工具。
- 2026-12-14，P5 · [外部工具连接](../../cmd/portable-tool/external-tools.md) 0.6.4。独立[本机宿主](../../cmd/external-host/main.go)读取明确指定的登记文件，复用原 HTTP 桥和 MCP 授权列表。工具返回解析结果，不调度平台投递。[本机合成服务](../../scripts/test_external_standalone.py)通过工具列表、同步请求、Job 提交、持票查询、取消请求应答、配置变更拒绝、HTTP MCP 列表过滤与文本调用，临时密钥未出现在输出和任务文件。Go 入口编译与 vet 通过。取消应答未证明服务终止。未连真实外部服务、未接旧式无 Job 轮询、MCP 媒体与 stdio，真实工作站接入另验。

- 2026-12-14，P5 · `62340c6c` 已构建 `dist/previews/Tool-external-tools-0.6.4-Windows-x64-62340c6c.zip`，SHA-256 `31c6d713f2cdcda7cadb791766e36ba69c5eb177a25bcc527c66ec154a26d1f7`。解压后空 PATH 本机合成服务测试通过，B 站识别该独立工具。
- 2026-12-14，P5 · [OBS 主人窗口](../../cmd/obs-preview/README.md) 0.1.2 共用[工作站面板](../../internal/stationui/static/obs-panel.js)、原样式、本机窗口服务与只读 OBS 协议。双击打开，按需读取节目画面和状态，停止或 60 秒空闲清除本次凭据与画面。只连接主人给出的本机端口。未附带 OBS，引擎启动脚本从独立预览包移除。
  - [独立入口检查](../../scripts/test_obs_standalone.py)在 Edge 用合成帧验证开始、刷新、读取状态、停止和清除密码。另跑原 Go 只读认证模拟、工作站静态路由测试、相关 vet 与脚本语法检查。未连接真实 OBS、未操作推流，真实多实例待验。

- 2026-12-14，P5 · `a330d9b8` 生成 `dist/previews/Tool-obs-preview-0.1.2-Windows-x64-a330d9b8.zip`，SHA-256 `98b41e61427cd8a2f195e6bfa375730ec030815a6f962831dcb5ee895b919367`，解压后独立预览面板模拟检查通过，B 站能够发现该工具，画面仍仅供主人使用。
- 2026-12-14，P5 穿插 P6 · 接入[本地预览分包](../../scripts/build_windows_preview_set.py)，限定干净源码、新建输出目录和已核验的微信运行组件，按程序清单收集文件并生成选择表、放置说明和摘要。已用 `e751c4cb` 原基础包检查允许的文件清单、基础版本识别和安装说明生成，整批运行待记录。

- 2026-12-14，P5、P6 · 干净源码 `c21ab7f5085e0660f2954fe7d9ae639ad9a338bd` 执行 `python -B -X utf8 scripts/build_windows_preview_set.py --wechat-runtime dist/previews/wechat-runtime-0.2.5 --output dist/previews/Windows-x64-c21ab7f5`，得到独立 ZIP 共 11 个、176,912,457 字节和 `安装说明.md`、`组件兼容性.json`、`SHA256SUMS.txt`。这些是本地构建产物，未提交 Git。
  - 基础工作站 API 0.1.0，B 站 0.2.39、抖音 0.2.15、微信原生 0.2.9，项目开发 0.1.20、音频工坊 0.1.4、文档工坊 0.1.15、网络搜索 0.3.9、分享读取 0.1.14、外部工具 0.6.4、OBS 预览 0.1.2。逐个核对摘要后组合解压至含空格与中文的临时目录。空 PATH 和独立用户目录下，三款工作台 `--list-tools` 各发现全部七个工具，均无目录问题。
  - 验证范围为构建、目录和工具发现。未重新全测每项业务，未证明所有宿主能调用全部工具。未在干净电脑、正式运行目录或真实微信账号上试用，未发布 Release。

- 2026-12-14，P5 · 从 `69b1529d` 增加 [ComfyUI 独立工具](../../cmd/comfy-tool/README.md) 0.1.4，工作站与独立工具使用同一[工作流登记与参数校验](../../internal/comfyui/workflow/registry.go)。离线列出 9 个内置模板，也能读取主人指定的工作流目录。提交前创建任务文件并核对本机监听进程，查询、取消与导出使用原任务及其后端。保留原工作站身份、授权与私有素材隔离。独立包不附引擎、模型、私人工作流或账号资料。
  - [Windows 独立工具实测](../../scripts/test_comfy_standalone.py)使用另起的本机 ComfyUI 0.45.0 CPU 实例，临时目录与内存数据库，禁用第三方节点。首次隐藏显卡导致依赖初始化失败，恢复设备识别并保持 CPU 模式后通过。EmptyImage 和 SaveImage 生成 96 × 64 PNG，重复使用同一任务文件未二次提交。真实队列清空、历史完成及导出与原文件逐字节一致，SHA-256 `2de1db7e39e23871d8554c3248d0943861b482c9baef88776015b0345031d7a9`。隔离实例已退出。工作站相关工作流、范围、模板测试与 vet 通过。定向取消使用原客户端模拟测试。未跑真实模型推理、视频导出或实际运行中任务取消。

- 2026-12-14，P5 · `499ae4a0` 已生成 `dist/previews/Tool-comfyui-0.1.4-Windows-x64-499ae4a0.zip`，SHA-256 `fb4bb340d626c137c5a64f9ffbec3f93c9fe0583fb63eb5d02b00eafc0ffba41`。解压后可离线列出 9 个内置模板，B 站工作台识别为独立工具。
- 2026-12-14，P5 · [媒体理解](../../cmd/portable-tool/media-understanding.md) 0.2.5 提供选文件和命令行入口，主人明确指定服务配置。图片观察支持多图、输出额度和思考参数，WAV 音频观察支持流式响应，语音转写提供原 JSON 与文件上传两种协议。只向指定服务发出请求，未接入工作站凭据。
  - [本机合成服务](../../scripts/test_media_standalone.py)使用空 PATH 运行工具包，核对两图输入、用量、截断状态、两种语音转写格式、音频流解析与反射密钥拒绝。此证据只覆盖协议和独立调用，未调用付费服务或实际模型，未验真实识别质量、人工选择文件和本机 ASR 引擎。

- 2026-12-14，P5、P6 · 干净源码 `d3b0fad9f4b67b52374cf12b4f1e149a351b9520` 生成 `dist/previews/Windows-x64-d3b0fad9`。本批 13 个 ZIP 共 192,338,034 字节，配中文安装说明、兼容性清单和 SHA-256。新增 ComfyUI 0.1.4 和媒体理解 0.2.5，其他 11 包均由同一源码重新构建。组合解压并核对摘要后，空 PATH 下 B 站、抖音、微信各发现全部 9 个工具，没有目录错误。发现不代表所有入口均已授权调用。未部署、未发布。
  - 下一项依据 [audio.cpp 启动脚本](../../plugins/audio-cpp/run-audio-cpp.ps1) 与[服务登记](../../internal/station/local_audio_cpp_service.go)继续。当前服务默认向上两级寻找工作站配置，旧本机模型清单含绝对路径。分包需要可移动的模型定位方式，不能携带本机路径和私人配置。独立运行环境按实际可用性验证。

- 2026-12-14，P5 · 从 `048d3a68` 接入 [audio.cpp 离线工具](../../cmd/audio-tool/README.md) 0.1.3。可双击或用命令行列出模型、合成和转写。引擎、发音器和模型可以随配置移动或分别指定，首次输出禁止覆盖。原 [PowerShell 入口](../../plugins/audio-cpp/run-audio-cpp.ps1) 0.1.2 不再自动查找上级工作站配置，服务器可显式传入配置路径。实际工作站管理的服务仍由宿主登记。
  - [真实本机验证](../../scripts/test_audio_cpp_standalone.py)在空 PATH 下使用现有 audio.cpp 0.9.4 CPU 引擎、Kokoro 与 SenseVoice GGUF，读取本机现有 eSpeak NG 发音器，未加载工作站账号和业务配置。合成“你好，今天是星期一。”得到 24000 Hz、3.475 秒的 PCM16 WAV，转写文字与输入一致。默认自动分段缺少 VAD 模型，现默认按时长分段，保留自选模式、时长和 VAD 路径。移动配置和示例模型目录后可列出相对文件。PowerShell 入口版本检查、Go 编译与 vet 通过。未验证其他模型、GPU、长音频、人工听感和整套资源跨盘移动。
  - [媒体理解](../../cmd/portable-tool/media-understanding.py) 0.2.6 可选择独立 audio.cpp 工具及本机配置，核对工具清单与 EXE 摘要后从同一份 WAV 快照离线转写。实测返回相同中文、素材哈希与本机来源。离线分支不调用在线端点。入口选择必须由主人指定可信程序和配置，本批未接工作站代调。

- 2026-12-14，P5 · 已从 `219e71db` 生成 `dist/previews/Tool-audio-cpp-0.1.3-Windows-x64-219e71db.zip`（SHA256 `06dbc1f1f108498655438b946d8dbf0a9fee2a707cf35ab70c2a9220d616c9cf`）和 `Tool-media-understanding-0.2.6-Windows-x64-219e71db.zip`（`cec83ddbc1473c2251770d20a1612d407eaa9d66a684a83ef2125fbc01556d13`）。解压后 B 站 0.2.39 可识别两包，已验相对路径迁移。此前 `d3b0fad9` 整套预览未覆盖更新。
- 2026-12-14，P5 · 旧 speech 0.3.6 只提供迁移指引。离线和管理端预览区分保留旧云配置与允许启用合成，MCP 实测列表为空、四个旧调用均提示迁移且无回调。管理端定向测试、vet 和 Python 三个语音迁移测试通过。保留 0.3.3 固定摘要测试样本，未迁移用户密钥、声线，未调用云服务。旧 speech 不另出包，实际合成由替代工具承担。

- 2026-12-14，P5 · 从 `2c7be0e0` 接入 [本机语音 0.1.3](../../cmd/speech-tool/README.md)。双击或命令行显式指定本人登记文件，兼容版本 1 字段，支持相对路径和生成资源摘要。语速、语言和等待时长可调。合成按精确声线校验资源、回执及 WAV，再交付到新文件。任务可跨进程查询或取消，与工作站任务隔离。已用开发构建运行 `scripts/test_station_speech_standalone.py`，原控制脚本配模拟 TTS 通过登记、迁移、合成、查询、取消和拒绝已变更样本。两个 Go 包编译、vet 通过。未接触用户声线，未验实际 GPT-SoVITS 推理，包不携带第三方环境和权重。

- 2026-12-14，P5、P6 · 干净提交 `1c0836d58d4e94f5ae8a4ff36717c161d00785cf` 输出 `dist/previews/Windows-x64-1c0836d5`，基础包、三个原 UI 工作台和 11 个工具共 15 个 ZIP，194,955,565 字节。含安装说明、兼容性清单与 SHA256。按清单解压后，B 站 0.2.39、抖音 0.2.15、微信 0.2.9 均发现 11 个工具，无识别错误。仅验证发现，不代表每个工具已获宿主授权或完成真实服务调用。
- 2026-12-14，P5 · 从 `1c0836d5` 为 [RVC 0.1.3](../../cmd/rvc-tool/README.md) 增加独立入口，可列声线、指定模型和索引版本、换声、人声分离、查任务、取消。按文件校验 PCM16 WAV，缺少分离模型时阻止当前 pymss CLI 自动下载。开发构建已通过 `scripts/test_rvc_standalone.py` 模拟后端的换声、版本变更拒绝、查询、双轨输出及缺件处理。Go 编译和 vet 通过。未使用私人声线，未验证真实 RVC 或分离模型。

- 2026-12-14，P5 · `9e2b9417` 单独生成 `dist/previews/Tool-rvc-0.1.3-Windows-x64-9e2b9417.zip`，1,375,738 字节，SHA256 `7598ea7b24224ff062cd295c028b7d374d3d539473803fc95d43ff42d7ac919b`。
- 2026-12-14，P5 · 新增 [YuE 作曲 0.1.2](../../cmd/yue-tool/README.md)，复用原作曲编译器和本机 ComfyUI 协议。预检不提交，提交保留独立任务文件，可查、定向取消及导出。已用开发构建运行 `scripts/test_yue_standalone.py`，模拟后端验证翻唱预检、原创提交、重复提交拒绝、查询、取消请求与导出，真实 FFmpeg 对 1 秒合成测试 FLAC 完成解码和时长核验。三个相关 Go 包编译与 vet 通过。未向实际服务上传参考音频，未验证真实作曲、取消完成或音乐质量。

- 2026-12-14，P5 · `323f16b7` 单独生成 `dist/previews/Tool-yue-0.1.2-Windows-x64-323f16b7.zip`，3,028,072 字节，SHA256 `5588ae466697c4f23683b3d6b571657a622f8200a626bda816fd9423aa31b3d1`。
- 2026-12-14，P5、P6 · 16 项去向为 13 个独立工具和 3 个兼容条目。构建参数、安装说明及兼容清单使用同一份映射，旧名对应到具体 ZIP。旧 speech 迁往本机语音或 audio.cpp。旧 music 保留原宿主内部准备、服务控制及协议处理，新任务按用途选 YuE 或 RVC。已验证模拟旧音乐任务历史、恢复与配置迁移，未转移实际任务。旧 visual-generation 无可执行实现，原工作站已引导本机生成使用 ComfyUI，`internal/plugins` 的视频 API 模板仍按原配置管理。已核对替代目标均在独立包清单中。未将兼容条目计成可下载工具，未发布。

- 2026-12-14，P6 · 干净提交 `e215b384af4a54e4230585710fb3a3774c5eca7c` 的 17 个 ZIP 共 199,359,508 字节。由 E 盘解压到 C 盘中文带空格目录，核对 SHA256、入口及三项旧名映射，空 PATH 下三款工作台分别发现全部 13 个独立工具。媒体理解 0.2.5 → 0.2.6 → 0.2.5 的手动程序目录切换已验，原临时数据标记不变。无真实账号或平台调用。
- 2026-12-14，P6 · 新增 [Windows 安装助手](../../cmd/component-installer/main_windows.go)，按构建时固定的清单摘要校验同批文件。在临时副本使用上述 ZIP 新装基础包、B 站与 RVC，再补装 YuE。重复补装、损坏 ZIP 均拒绝，损坏批次未留下半套安装。`go test` 与 `go vet` 在该命令包通过，覆盖错误层级和目标已存在。未验证真实新电脑、原地升级或发布下载。

- 2026-12-14，P6 · `edc1ed6270e62e61310c7abf98659badc267725c` 同批预览已生成到 `dist/previews/Windows-x64-edc1ed62`。17 个 ZIP 共 199,359,507 字节，另有 `安装组件.exe`（SHA256 `68bbfd431f483bc9f4be01abde341c95245f59bf0fff117788676e5e8408b026`）、`组件兼容性.json`、`安装说明.md`、`SHA256SUMS.txt`。已验该助手读取同批清单并列出 17 项。沿用上一批应用与工具发现结果，未重新跑平台业务。交付为本机开发预览，未替换正式版本、未发布。

- 2026-12-14，P6 · 从 `ec467fbf` 增加安装助手 `--inspect` 和 `--from`，双击菜单 3、4。构建清单按程序文件记录大小和 SHA256。复制只处理清单中的程序，补装先检查改名及跨目录同 ID。实际用 `edc1ed62` 的三个 ZIP 和临时新清单完成音频工坊目录复制、改名的 B 站 ZIP 补装、RVC 错位嵌套及重复版本提示；自加文件未复制，改动入口被拒。Go 定向测试和 vet 通过。未操作正式目录，原预览助手未覆盖。

- 2026-12-14，P6 · 从 `14abce39` 增加安装助手菜单 5 至 9，支持独立工作台和工具的更新、回退、恢复中断、移出与恢复。通过本机进程检查、按组件锁、历史目录和持久切换记录保护程序及原数据。使用两个既有 ZIP 和临时新清单实际切换媒体理解 0.2.5 → 0.2.6 → 0.2.5，临时数据标记不变。定向 Go 测试验证新目录切换失败自动复原、两次改名之间的中断恢复、必需依赖拒绝移除、移除再恢复、用户附加文件保护，vet 通过。未验真实断电、未结束的外部作业、真实账号和应用启动后的功能健康。基础站仍在新目录试用，非原位升级。

- 2026-12-14，P6 · 开发提交 `7ef2d694a69222e3824917cf61bff059f4db2d3b` 生成 `dist/previews/Windows-x64-7ef2d694`。含 17 个独立 ZIP 共 199,359,505 字节、带程序文件校验值的兼容清单、中文说明、SHA256 清单和 `安装组件.exe`（`c58c97670f896be0758869f731579af1ac7dd5758b3ba651963d980ba8ef8ac0`）。本批助手实测从 ZIP 安装 B 站与 RVC，检查目录均通过；移出 RVC 后 B 站 CLI 工具发现为零项，恢复后重新发现 RVC。临时数据标记保留，未操作登录、平台或正式安装。本批未重跑已验的其余业务和全套组合，未发布。

- 2026-12-14，P6 · 从 `e468d9c5` 增加助手选项 10 至 13。外部登记使用 Windows 当前用户保护，绑定组合目录，登记前按同批清单核对文件。独立入口与受管服务分开，发现不授予执行权限。新编译的 B 站 CLI 用临时文件实际调用外部项目工具计算摘要，停用后拒绝新提交，原任务 status、cancel 返回已完成回执。重新启用、原目录移走后拒绝发现、解除登记保留原文件均通过。定向 Go 测试覆盖工作站外部应用和工具登记、重复 ID、清单替换、停用和账号隔离，相关包 vet 通过。未证明活跃任务实际中止、旧受管服务停用、真实平台业务或跨用户迁移。旧预览未改。

- 2026-12-14，P6 · `29cf93709a1363bfe370544b30569a73c2fd69ed` 干净源码生成 `dist/previews/Windows-x64-29cf9370`，17 个独立 ZIP 合计 199426844 字节，安装助手 SHA-256 为 `984df5196cfeacf729b47e9bf093006e604f20778f66af3e6627ab269889e716`。`scripts/test_windows_component_links.py` 实际解压这批包，通过助手原位登记项目工具、B 站工作台发现和文件摘要、停用拒绝新请求、原已完成任务回执查询及取消、重新启用、移走拒绝发现和解除登记保留原件。仍未验证在途任务中止或干净系统。
- 2026-12-14，P7 · 在 `29cf9370` 上接通项目工具 0.1.21。沿用工作站原有本机授权页，工作站、B 站和抖音按入口、操作、文件与目录分别授予复制、移动、重命名。旧批准不扩权，递归另授。普通文件沿用摘要与版本，目录按 `server_copy_preview` 核对清单。可传 transfer、batch 续传并从原任务查回执，停用后复用旧暂存核对机制。修正只授复制权限时按通用新建权复核回执的问题。`TestNativeProjectTransfer` 通过临时主人工具授权和实际 Tool.exe 验证文件、非空目录各三种操作及最终内容，拒绝仅新建、仅目录和缺递归授权的越权请求。定向 Go 测试、相关包 vet、脚本构建检查和 JS 语法通过。工作站只允许入口自身的 projects，未验真实模型决策、界面手动点击、工作站复制中断续传及撤权清理。未部署、未发行。

- 2026-12-14，P7 · `49ca2fbca1a8aa6cbc62f34e363db38e0a6f75a2` 已推送开发分支并输出同版 Windows 预览，`dist/previews/Windows-x64-49ca2fbc` 的 17 个 ZIP 共 199449328 字节。含配套工作站、项目工具 0.1.21、三个工作台、其余十二个公共工具，另附安装助手、兼容表、校验值与说明。实际文件操作证据来自上一条等效代码的临时编译，未重复跑整批组合。main 为 `09f5cbce`，正式目录和发行未动。下一项接工作站项目隔离执行及输出，复用既有进程许可和当前会话核对，保持默认关闭。

- 2026-12-14，P7 · 从 `7847a0c3` 接入项目工具 0.1.22。保留工作站本机程序仅限主聊天的约束，执行权默认不勾选。工作站审批记录按程序与清单摘要、授权版本和会话核对。先递归预览子目录，实际运行前及运行中经私有管道核对授权。程序和参数分开，账本只存参数摘要，未确认的进程不能按文件恢复重跑。工作站私有目录下原先运行记录路径达 265 字符且无法形成退出结果，改用同一会话私有根下的 `runs` 后实测成功。未改独立包原有会话数据路径。
  - `TestNativeProjectRun` 通过临时工作站登录与实际 Tool.exe 执行合成 Python，确认副本写入不影响源项目。后续回合查原任务、分页读取 stdout 和 stderr、主人任务接口按偏移读取、创作者拒绝、关闭再开启进程授权后拒绝原输出均通过。已跑定向项目工具测试、相关包 vet、JS 语法与组件构建测试。未手动点击页面，未验工作站长进程在途撤权、异常断电清理、真实模型决策或正式部署。独立工作台的 CLI 逐会话进程授权保持原样。

- 2026-12-14，P6 / P7 · 隔离运行已推送 `4ae165e097c391105b74de924d000f3fdf940174`。安装助手新增 `--action rebind --from 原组合根目录 --to 新组合根目录`。同用户按原路径解密，写入前核对两组登记，外部程序复核同批文件。随组合搬迁的附加目录按原相对路径定位，其他路径不变。无法核对的外部登记停用，不改变原程序和用户数据。多层误放检查只在组件组内递进，遇到清单、已知数据目录和链接停止。定向 Go 测试覆盖原路径填错、两组记录、保留本地停用、随迁路径、外部文件变化拒绝启用、重复恢复及多层误放冲突，相关包 vet 通过。未验证跨盘搬迁中断或真实账户数据迁移。

- 2026-12-14，P7 / P6 · `01f4ff37a52bbbdb36ee3a1a9e36d30cf181a854` 干净源码已生成 `dist/previews/Windows-x64-01f4ff37`。17 个 ZIP 合计 199469979 字节，项目工具 0.1.22，安装助手 SHA-256 为 `3dc3246a787f7b73fc9e52777d93b3ef45b702271695cac530d4f4605af6621c`。`scripts/test_windows_component_links.py` 在临时目录实际解压 B 站工作台、登记外部项目工具，核对文件摘要并停用后执行组合根目录改名。使用旧路径恢复登记，核实工具仍停用，启用后重新发现，移动外部源后不再发现，解除登记未删原程序。首次退出后立即改名遇到 WinError 5，测试脚本仅对改名短时重试，原包复测通过。隔离运行证据见 `4ae165e0`，同批组合未重复执行全部工作台与平台业务。仅本机开发预览，正式安装、远端 main、登录和发行未改。

- 2026-12-14，P7 / P6 · 从 `b3367f01` 接续。安装助手 `--action tasks` 和选项 15 按组件读取已知 SQLite 任务状态及可选的 `--task-root`，不取消息、请求或结果正文。更新、回退与移出前复查。支持 `--wait`，原程序恢复保留核对旧任务的入口。指定的本机语音和 RVC 作业按任务编号确认取消，重查目录身份，等待最终回执。补装、切换与外部登记使用同组互斥锁。依赖按本批选择、本地目录、外部登记和历史清单核对，必需版本不符时拦截，停用由主人决定。
  - 安装助手 Go 测试及相关包 vet 通过。合成 SQLite 覆盖 WAL 与关闭状态、未结束任务阻止移出、指定项目数据目录。临时作业已验等待、取消和最终状态。覆盖依赖版本、缺失、重复、停用和移出后同 ID 外部登记冲突。未读取实际用户账本，未知目录、外部服务与平台任务须在原程序核对。未执行真实取消或平台操作。

- 2026-12-14，P7 / P6 · 开发分支已推送 `642d24e906ea23a5cfc65450066e347d2923bfe8`。`dist/previews/Windows-x64-642d24e9` 有 17 个独立 ZIP，共 199470001 字节，安装助手 SHA-256 为 `ad79b51ce70ed2946e0fb3165e7f1f2478c24f630a4fb2fd202cf83567d74dda`。已用本批 EXE 在临时中文路径新装项目开发工具。指定合成项目数据目录，有一条提交中记录时助手拒绝移出且原 EXE 保留。改为完成后任务检查、移出和恢复均通过。未重跑无关业务。仍为本机预览，main 为 `09f5cbce`，正式运行与发行未变。

- 2026-12-14，P7 / P6 · 从 `aa5cd6fc` 接续。安装助手新增 `--action health`、`--action update --verify-start`。核对本批文件并复制到临时目录，仅向样例任务提供临时数据和精简环境。已停用或外部登记不自动执行。自检失败使用切换前记录恢复程序，手动回退和中断恢复均不执行历史版本。OBS 预览和 YuE 分别增加资源与模板核对，两个独立包均升至 0.1.3。随包安装说明已更新。
  - 安装助手 Go 测试通过，OBS 与 YuE 命令构建和三个包 vet 通过。模拟升级测试覆盖摘要匹配但程序不能启动时的自动恢复、未结束记录清除和独立文件保留，并验证混批拒绝。离线自检仅验证所选程序的临时副本，安装位置下的系统策略、账号、模型、真实服务与业务任务另验。

- 2026-12-14，P6 / P7 · `c0c40095c634b0992f635333eff29fa229f35801` 已推送。`dist/previews/Windows-x64-c0c40095` 有 17 个 ZIP，共 199472448 字节，助手 SHA-256 为 `65c2673a7f11bf9ad8872b80bed7d8044dccb3acc532d5ed9e9ee8b72aff5a67`。临时组合实测 OBS 预览从 `642d24e9` 的 0.1.2 更新并自检到 0.1.3，核对升级后清单。其他 15 项分别在已安装目录调用本批助手自检。三应用按空工具目录返回各自标识，项目工具核对样例文件摘要，文档工坊创建并回读 DOCX，音频工坊裁剪 WAV，外部连接列举临时空登记。ComfyUI 读内置工作流，audio.cpp 发现样例文件，YuE 核对两份模板，RVC 与本机语音查询合成回执。检索、分享读取和媒体理解只验随包 Python 与命令加载。未连接平台或在线模型。
  - 选项 3 新增基础工作站入口与后台摘要核对、工作台两种 AI 配置说明、工具运行前提、登记与停用提示。对冲突、中断、移出目录不给出直接启动建议。定向安装助手测试和 vet 通过。旧版助手仍按原批次使用。

- 2026-12-14，P7 / P6 · 开发分支 `7a33df0230e88060990e46a10b644e90508c6e2e` 已推送。`dist/previews/Windows-x64-7a33df02` 共 17 个 ZIP，199472436 字节，安装助手 SHA-256 为 `50183b1d4ec66dbbd80986af5fe6bc6c19723fc8549b551a378fb20f2d92be3b`。本批实际安装到临时目录，`--inspect` 已识别基础工作站、B 站工作台两种 AI 来源、ComfyUI 配置提示及项目工具停用。自检代码未变，沿用 `c0c40095` 的 16 项离线证据。未替换正式运行，未发行。
  - 下一步见 2.1d。`cmd/application-workbench/project_windows.go` 的 CLI 已核对主人批准摘要、会话、权限和任务回执。`internal/workbench/assistant/chat_windows.go` 的 `ReadCache` 只授权作品评论，不能隐式引入项目目录。`archive_windows.go` 的 `chatScope` 已隔离应用、账号、登录、AI 来源、配置修订、工作站与人格。项目授权应独立绑定并在变更时隔离上下文，兼顾历史读取。同步核对 `internal/workbenchlink/chat_windows.go` 的提示与 `internal/station/workbench_chat_windows.go` 的转发约束。独立工作台桌面聊天尚未提供项目文件工具，命令行证据不能替代。

- 2026-12-14，P7 / 2.1d · 从 `6700fa9c` 接续。B 站 0.2.40、抖音 0.2.16 复用创作者工作台「总览与聊天」，新增「项目文件」。每应用一次一份桌面项目授权。按当前登录、AI 来源、配置、工作站、人格、作品权限和独立项目会话隔离。主人核对程序摘要、目录和逐项权限。默认仅勾选列目录、读取、搜索。可分别批准新建目录、创建文件、编辑、复制、移动、重命名、回收和恢复普通文件。聊天未开放执行、永久删除或整目录删除。切换授权不沿用旧对话。撤权保留已有文件和操作记录。
  - `internal/workbench/projectbridge` 与 CLI 共用程序审批和回执验证，桌面写入在提交前复查程序与权限。工作站只代调模型，不授予工作站目录。写任务按轮次与工具序号固定编号，本机按登录保存操作索引，不记录文件正文。暂未确认的任务须查原件和回执。项目会话保留原有历史对话归档，项目内容可能包含在模型回答中。
  - `scripts/test_workbench_project_chat.py` 实测 B 站独立模式真实 Tool.exe 新建、读取文件摘要、按摘要编辑及撤权后普通会话隔离。`--douyin` 实测抖音连接临时工作站并继承合成人格，实际读取、复制、回收、恢复文件及核对三项写操作记录。两者均为模拟登录与本机模拟模型，未操作真实平台。已跑项目授权与抖音代调定向 Go 测试、相关包 vet、脚本语法及两项构建清单测试。未逐个复测所有文件动作、实际服务决策、异常中断及在线账号。尚未改动独立微信聊天。

- 2026-12-14，P7 / P6 · 开发分支 `52e70dd72976849fc00311bf49e43ab9a28c26d6` 已推送，干净源码在 `dist/previews/Windows-x64-52e70dd7` 输出 17 个独立 ZIP 共 199594057 字节。已核对 B 站 0.2.40、抖音 0.2.16 和项目工具 0.1.22 的归档摘要、版本与两款工作台随包使用说明。该批 Tool.exe 的 SHA-256 为 `a2f492606ef1206d76295a32ed3eda7b66c9a78545b317e7468e8e53e5eee669`。端到端证据来自上一项的合成平台构建，最终 ZIP 未引入测试登录或模拟模型。远端 main 仍为 `09f5cbce`，未替换正式程序或发布。
  - 微信接续入口为 `internal/workbench/wechatdesktop/server_windows.go` 和 `internal/admin/desktop_ai.go`。当前由 `internal/admin/desktop_bridge_windows.go` 用 `wechat-text` 转发工作站文本回复。先核对现有独立模式、账号和私聊／群会话权限，再定位工具决策、回执与撤权。不要套用创作者授权，亦不复用工作站家目录或启动权限。

- 2026-12-14，P7 / 2.1d · 从 `f9bc9f54` 接续，微信原生 0.2.10 在原「模型与语音」增加「可信私聊的项目文件」。角色引擎开启后，主人暂停 Agent，核对项目工具程序与摘要，在已允许回复且有高权限的可信私聊中选一个，指定目录和读写权限。只读工作区不能批准写入。独立 AI 沿用原工具入口，连接工作站时本机只提供本次项目授权，模型仍走 `wechat-text`。工作站不取得文件系统权限。文件片段可能进入当前模型和微信答复，界面已提示。
  - 三个工作台复用 `internal/workbench/projectbridge` 的目录检查、操作定义、真实工具调用、写入核对和回执。微信另用当前执行身份、账号、授权后的消息时间、发送者、模型和权限配置核对。授权与写入记录分别加密存储，记录只含任务、相对路径、会话、时间和状态。撤权后保留记录和原文件。未向群聊、其他联系人或后台任务扩展此项授权。
  - `TestDesktopProjectSession` 用临时目录、模拟登录和两种来源的工具接口调用已出包的项目工具 0.1.22，均实际新建和读取普通文件。核对变更记录、旧消息、非本人、群聊、任务、模型与权限变更、未批删除、撤权后读取及旧回合失效。`AHS_TEST_PROJECT_TOOLS` 指向临时 publictools 时运行真实 CLI 部分。已通过相关 Go 定向测试和 vet、原控制台脚本语法检查。未替换正式程序，未使用真实账号、真实模型、付费服务或平台收发。完整 UI 到模型决策、跨重启实际登录及在途撤权仍需分项验证。

- 2026-12-14，P7 / P6 · 已推送 `328a82da60b1ee3f90eeb7a3111cea1f2a5bb910`，同源输出 `dist/previews/Windows-x64-328a82da` 的 17 个 ZIP 与安装助手，含微信 0.2.10。未发布。
- 2026-12-14，P7 / 4.1 · 微信原生 0.2.11 继续复用原「会话」按钮、摘要查看、历史分页和「全部记忆」。压缩请求绑定当前账号、来源、模型和会话，后台任务单独持有本次数据库，切换后旧窗口取状态、压缩和重建均拒绝。摘要按 source_event_id 绑定本次消息，保留可回看的压缩前原文。连接模式通过同一工作站授权整理记忆并补建本地索引，不加载独立模型密钥、维护模型或向量接口。工作站模型可能计费，使用范围已写入随包说明。
  - `TestDesktopRoleMemoryFollowsWorker` 以临时 SQLite、模拟工作站、合成会话检查重建任务完成、手动摘要落库、历史原文可读和换源后的拒绝及独立记录隔离。通过独立模式私有配置测试、相关 Go vet 与脚本语法检查。未接真实模型或平台，未验证重建任务跨重启恢复及真实摘要质量。下一项查看 `internal/admin/desktop_memory.go` 仍受限的记忆修复路由，只接本地操作，平台写入及外发另行授权。

- 2026-12-14，P7 / P6 · 开发分支已核对 `9af719252c72a01536ac5720f7acd488911a9936`，已从干净提交生成 `dist/previews/Windows-x64-9af71925`，同批 17 个 ZIP 和安装助手，微信原生 0.2.11。仅本地预览，未覆盖正式运行或发布。远端 main 仍为 `09f5cbce`。
  - 接续入口为 `internal/admin/source_repair_routes.go` 的 `source-conflicts`、`relationship-correction`。当前仍直接读独立库，连接模式被显式拒绝。先按 `roleScope`、`roleMemory` 和当前 token 绑定，沿用 `internal/admin/static/memory.js` 的原始来源弹窗和全部记忆面板。`internal/companion/source_identity.go` 的离线核查读取全部会话，应提供只查当前 scope 的入口。隔离保留原文、核对版本与摘要，关系更正仍须可信主人及证据。`reconcile-native-source` 的真实平台读取另列。

- 2026-12-14，P7 / 4.1 · 从 `064c5572` 接续。微信原生 0.2.12 沿用原「会话 → 全部记忆」和「原始来源」弹窗，按账号、AI 来源和会话逐页核查，列表只含身份与版本元数据。允许在 Agent 暂停时选中冲突记录，事务内复核版本、摘要、消息编号和冲突类型。批次有误则整批不生效。隔离保留原文，移除过期摘要，受影响的派生记忆停止作为有效内容使用。关系更正仍要求当前会话有高权限的可信主人、第一人称陈述和原始用户事件版本。
  - 「核对并恢复」需本机用户明确选择。通过原生服务核实单条消息。独立微信还需匹配原登录身份、当前来源收件记录与消息摘要。仅恢复旧数据编号复用造成的自动隔离，既不导入新的历史消息，也不解除人工隔离或遗忘。原有通用补录路由在连接模式保持关闭。
  - `TestDesktopMemoryRepairs` 和 `TestDesktopRestoreReviewedCollision` 覆盖临时 SQLite、模拟原生消息、跨来源旧窗口、会话分页、可信关系更正、版本过期、非冲突记录混入时回滚、重复隔离、收件记录缺失、身份或正文变动、误判恢复和重复恢复。相关管理端、收件及记忆 Go 定向测试与 vet、`memory.js` 语法通过。未接触正式登录和原生平台，未向模型请求、真实外发或发布。后续核对 `internal/admin/account_conversations.go`、`internal/admin/agent_tools.go` 的跨会话权限及 `internal/bot/scoped_history.go` 的来源记录。不能将其他模型来源或主人未许可的数据带入当前回合。

- 2026-12-14，P7 / P6 · 开发分支 `cf1d0677576faaadea24b853b2c79d19948ad422` 已推送并核对。同源输出 `dist/previews/Windows-x64-cf1d0677` 下的 17 个 ZIP 与安装助手。微信 0.2.12 包内有 `wechat/WeChat.exe` 和来源修复说明。未覆盖正式程序，未发布。
  - 接续时复用 `internal/admin/desktop_ai.go` 的当前工作站来源记忆库与角色引擎。现有 `storedAccountConversations` 合并独立记忆和账号目录，`wechat_read` 直接查原生目录，不能直接用来证明跨来源隔离。先提供基于当前来源、能分页的会话与消息查询，复核可信主人、读取和跨会话权限、允许的目标、群内披露限制和撤权，区分本地记录与平台完整历史。

- 2026-12-14，P7 / 4.1 · 从 `d99a02fe` 接续。微信原生 0.2.13 在原「高权限设置」开放会话读取开关。连接工作站时，角色引擎按可信用户、高权限会话、私聊及群观察范围、当前登录身份、工作站连接和模型版本开放 `wechat_conversations`、`wechat_read`、`wechat_message_read`。支持会话 ID 和群名、消息关键词、发送人、时间、锚点及附件类型筛选，按事件版本分段读取正文、已保存识别内容和摘录。长输出仅在当前请求内通过 `tool_output_read` 续读。重新生成时关闭原会话查询，避免再次带入被舍弃的回答。
  - 读取结果不进入普通工具重试记录。私聊回复写入回执记忆时保留本次请求限制，普通上下文和本查询排除这些回复。群内读取后只允许按原请求向该可信用户私聊投递，提交前复核来源和授权。投递记录保留摘要与进度，回执不明时不自动重发，禁止回落到群。沿用已有项目文件授权。
  - `TestStationHistoryAndPrivateRoute` 使用临时 SQLite 和模拟微信传输，覆盖可见会话、越权、附件识别分页、事件版本、请求内续读、身份和来源切换、撤权及私聊防重复。定向测试发现原生已收回执记忆漏存请求限制，已修正并复测通过。原项目授权、会话范围与回执身份定向测试、相关 Go vet 和管理页 JS 语法通过。未读取真实微信、调用真实模型或外发。尚未验证真实群聊、平台收件或桌面操作。当前只读本地已保存记录，不代表微信平台完整历史，也不开放附件原件下载。

- 2026-12-14，P7 / P6 · 开发分支 `c6caef21674215a053e16d38832928728f37d4a8` 已推送并核对。同源输出 `dist/previews/Windows-x64-c6caef21` 下的 17 个 ZIP 与安装助手。微信 0.2.13 包内已核对 `wechat/WeChat.exe` 和会话读取说明。未部署、未发布，`main` 仍为 `09f5cbce`。
  - 后续先接跨会话附件原件的授权及待发任务。现有 `internal/bot/queue_control.go` 管理当前会话已保留的附件队列。`internal/admin/wechat_media_host.go` 和 `cross_media.go` 依赖原有媒体及任务登记，不能将独立来源的队列和凭据直接交给工作站来源。沿用 `desktop_conversations.go` 和当前来源的请求身份、输出范围与私聊约束，在原界面补充操作。仅复测新增路径和明确失败处。

- 2026-12-14，P7 / 4.1 · 从 `20432010` 接续。微信 0.2.14 在连接工作站模式沿用「会话 → 全部记忆 → 搜索原始消息 → 查看完整来源」下载附件。登录管理端用户可直接发起下载，不需要把文件给模型。另在「高权限设置」新增默认关闭的「允许工作站模型读取微信附件」。可信用户需同时具备会话读取、跨会话权限和高权限会话，按回复范围查阅。沿用群内查询只回本人私聊的约束。
  - 收到附件时按需保留来源，不自动下载。`wechat_file_read` 按授权事件、版本和附件序号读取元数据、UTF-8 文字或 Base64 字节页，续读校验前一页摘要。核对工作站来源、账号、原生服务身份、本轮收件记录、可见性与遗忘状态，下载完成后重新核对消息和权限。临时文件使用后清理。支持文件、图片、语音和视频，按原生服务的 512 MiB 上限和实际版本说明结果，不处理视频号卡片、发件和冒用的引用附件。
  - `TestLinkedOriginalTransfer` 已验临时 SQLite、真实本地管理接口配合模拟微信文件、跨会话分段与摘要、未授权、缺少收件记录、换号、换源、传输中正文更换、校验失败及撤权。相关权限、私聊投递和历史作用范围定向测试、管理端和 bot 的 vet、三个改动脚本的语法检查通过。未验真实平台下载、图片语音视频内容、浏览器保存文件、真实模型和外发。延迟发送、暂停续办和附件转发继续单列。

- 2026-12-14，P7 / P6 · 开发分支 `77562d428d22933d8b1d9249d610b2acd7d60b19` 已推送并核对。同源输出 `dist/previews/Windows-x64-77562d42` 下的 17 个 ZIP 与安装助手。已核对微信 0.2.14 包内 `wechat/WeChat.exe` 和收件下载、模型授权说明。正式运行仍为工作站 1.1.0.0 和微信 0.1.68，未覆盖或发布。
  - 下一步在原「提醒任务」接通工作站来源的延迟发送、待发列表、修改时间、取消和回执核对。`internal/admin/manager.go` 的连接分支在 `runReminders` 前进入 `runStationText`。独立来源的 `agentControl` 持有既有任务，避免用它直接重放。按当前登录与工作站来源状态目录保存和恢复，检查原发起人、目标会话、授权、原始消息、发送键和回执。查阅 `internal/admin/reminders.go`、`reminder_edit.go`、`agent_control.go` 的任务路由及 `static/surf.js` 的提醒页，优先接通可实际操作的流程。

- 2026-12-14，P7 / 4.1 · 从 `bdb28628` 接续。微信 0.2.15 在原「提醒任务」增加「新建定时消息」，手动选择已授权的联系人或群聊和本机时间。可修改标题、时间与消息，支持暂停、恢复、取消、改期、查询回执和删除已结束记录。连接模式的可信用户通过 `agent_clock` 和 `agent_reminder` 管理自己的一次性文字提醒，群内请求也只投递到发起人的私聊。模型不能指定其他接收人或管理手动创建的消息。
  - `internal/admin/desktop_schedule*.go` 按登录归属及 AI 来源版本保存加密队列。工作站连接、角色引擎和 Agent 运行时才启动调度。切换来源或退出时停止，离线错过的任务需改期。提交前核对原消息、记忆及工具授权、私聊或群聊回复范围、当前登录和模型。按稳定请求编号保留提交状态，先落盘再调用原生发送。未知结果只查原键和任务编号，收到带服务编号的受理回执才标为完成。已提交任务不能修改或当作未发取消。
  - `TestStationReminderConsoleAndRecovery`、`TestStationScheduledOwnerMessage` 通过。覆盖本地 HTTP 控制台、加密队列重读、旧编辑版本拒绝、重复创建、取消、过期、切换来源、模拟提交遗失响应后恢复、定时器触发本人私聊、撤权拦截。原独立提醒编辑、账号设置和会话工具定向测试通过，管理端 vet 与 `surf.js` 语法通过。未验人工窗口操作、真实平台、付费模型及程序强制中断后的真实投递。连接模式未接每日执行、任意跨会话模型外发或附件队列。

- 2026-12-14，P7 / P6 · 开发分支 `e005dca9231216d37859c03315dd7e06a7fc2483` 已推送并核对。`dist/previews/Windows-x64-e005dca9` 已生成同批 17 个 ZIP 与安装助手。微信 0.2.15 已核对包内 `wechat/WeChat.exe` 和「新建定时消息」使用说明，未覆盖正式运行程序、未发布，`main` 仍为 `09f5cbce`。
  - 接续跨会话附件转发，优先在原「查看完整来源」和「提醒任务」实现指定目标、立即或定时转发、取消与回执查询。复用 `desktop_attachment.go`、`desktop_schedule*.go` 的原件核对和来源队列，参考 `connected-apps/wechat/adapter/forward.go` 的请求及 `internal/linuxnative/tools.go` 的 `UploadVerified`。只把校验完成的字节交给本账号原生服务。暂存不能当受理，提交前复查目标、权限及原件版本。真实微信操作另验。

- 2026-12-14，P7 / 4.1 · 从 `b0096a9d` 接续。微信 0.2.16 沿用「查看完整来源 → 转发…」选择已授权接收会话和发送时间，在原「提醒任务」查看、改期、暂停、恢复、取消和核对回执。手动转发与模型权限分开，可信用户需另开原件读取和转发开关。`wechat_forward_file` 的接收人由程序固定为请求者本人私聊，不能由模型指定其他目标。
  - 只从当前来源的收件记录定位文件、图片、视频或可播放语音。按原件校验结果调用 `UploadVerified`，原生暂存后保存上传编号和原件身份摘要到加密队列。任务提交前复查登录、来源、目标、版本及发送权限。回执还要匹配暂存编号和类型，结果不明只核对原任务。语音按已有分段核对，缺段或重复段不当作完整受理。
  - `TestStationAttachmentForward` 和 `TestStationForwardVoiceReceipt` 覆盖本地管理接口、模拟文件下载和校验暂存、越权目标、重复请求、定时取消、撤权、正文变化、未知提交、错误来源回执、本人私聊限制及分段回执。原件、文字待发任务定向测试、管理端 vet 和三个 JS 文件语法通过。未使用正式账号、真实上传、模型或外发。窗口操作、图片视频和语音实际传输、长期暂存有效期、平台受理及手机播放待验。

- 2026-12-14，P7 / P6 · 开发分支 `f76c9ef81c1237afeef8ab1605930e009d354d32` 已推送并核对。`dist/previews/Windows-x64-f76c9ef8` 已生成同批 17 个 ZIP 与安装助手，微信 0.2.16 包内已核对 `wechat/WeChat.exe` 和转发说明。未部署、未发布，`main` 仍为 `09f5cbce`。

- 2026-12-14，P7 / 4.1 · 抖音 0.2.17 和配套工作站沿用「制作与发布 → 核对旧投稿」及「审核作品」。工作站按应用分别登记 B 站和抖音的投稿锁。内置端从已核实的创作者身份生成和独立端相同的账号摘要，在同一 Windows 用户下按账号及视频字节摘要互斥，登录档案编号仍只用于本机任务隔离。旧版内置端升级后须先同步一次本人作品。已知账号变化、确认失效或记录正被占用时阻止提交。
  - 两端手动核对仅补当前登录下的旧任务，不读取另一端草稿或凭据。提交前写入待核标记，受理后更新，结果不明确时先核实原稿。再次投稿须由主人勾选确认，记录变化后旧确认失效。文件改名仍核对，重新编码后摘要不同。
  - `TestDouyinDesktopHistoryInStationReview` 使用独立端同一把锁和合成成片，覆盖内置端审核、待核转受理、缺失或过期确认以及草稿不补录。配套工作站模拟发布、独立端上传与恢复、B 站迟到回执和离线草稿定向回归通过。改动包 vet 和三个 JS 语法通过。未登录、未真实投稿、未运行双进程真实账号。微信下一步在原「提醒任务」接每日提醒，沿用登录、AI 来源和回执隔离，避免重启补发多份。

- 2026-12-14，P7 / P6 · 开发分支 `39b24a5df50cd94798ffb15d116ce23ceffa2923` 已推送并核对。`dist/previews/Windows-x64-39b24a5d` 已输出同批 17 个 ZIP 与安装助手。已核对抖音 0.2.17 的「核对旧投稿」说明和微信 0.2.16 的转发说明及程序。内置端要使用同批工作站。未覆盖正式运行目录、未发布，`main` 保持 `09f5cbce`。
  - 下批从微信 `internal/admin/desktop_schedule_routes.go` 中每日计划的入口、`desktop_schedule.go` 的加密队列、`desktop_schedule_worker.go` 的单次提交及核对接续。复用 `reminder_daily.go` 的时间规则和原 `static/surf.js` 的每日计划展示。每轮发送分开核对，不复用同一发送编号。离线错过的轮次不要集中补发。区分每日固定文字与需要模型参与的每日执行任务。

- 2026-12-14，P7 / 4.1 · 从 `6fee5822` 接续。微信 0.2.17 沿用原「提醒任务 → 新建定时消息」，默认单次固定文字，可选每日时间与 IANA 时区，另可明确选择使用工作站 AI 到时生成并发送文字。手动任务只使用任务指令，可信主人通过 `agent_reminder` 创建的执行任务可查询授权范围内的当前来源微信会话和消息，结果仅发本人私聊，不开放文件写入、转发或嵌套创建任务。附件转发仍为单次。
  - 计划与本次待发记录在同一份按账号和 AI 来源加密的队列中一起写入。按计划和日历日期分配发送编号。离线时段跳过，修改计划不重发已执行日期。暂停或取消会阻止未提交的当次任务，已经提交的轮次独立核对。生成前后复查来源和授权，取消时不投递迟到结果。生成中断不自动重复请求模型。每日执行记录可展开查看，结果不明按原任务查回执。
  - 通过 `TestStationDailyCalendarAndReceipts`、`TestStationScheduledExecution`、`TestStationDailyOwnerExecution` 和原单次文字、主人私聊、附件转发定向回归。合成模型按工具协议实际调用 `wechat_read`，模拟微信接收私聊结果。另验离线三日跳过、重复请求、下一轮发送编号、待核时取消后续计划、生成中取消。管理端 vet 与 `surf.js` 语法通过。未登录、未调用真实模型、未外发，真实跨日运行、人工窗口交互、受理和终端送达仍待验。下一批按 2.2 先做宿主项目复制分段续传，不等待平台授权。

- 2026-12-14，P7 / P6 · 开发分支 `89df1cb9078f4c392d024a47169781859233fd75` 已推送并核对。`dist/previews/Windows-x64-89df1cb9` 已生成同批 17 个 ZIP 与安装助手，微信 0.2.17 已核对包内 `wechat/WeChat.exe` 和定时 AI 执行说明。未覆盖正式运行目录、未发布，`main` 仍为 `09f5cbce`。
  - 2.2 的 `internal/station/native_change_windows.go` 已提供 `server_copy` 的 `transfer`、`batch`、`probe`、`abort` 与 `continuation` 参数。先沿 `native_transfer_windows_test.go` 及 `internal/projecttask` 查实际工具回执、原任务续接和取消，再补撤权后由主人核对、清理文件和目录暂存的缺口。保留独立端现有机制，不重复新建接口。

- 2026-12-14，P7 / 2.2 · 从 `95404394` 接续。工作站 `project_workspace_task` 新增 `continue_copy`、`probe_copy`、`abort_copy`。按当前入口、版本与来源可见的原分段回执重建请求，核对路径、摘要、目录清单、已确认进度和前缀。只允许调整相应批次大小，复制请求仍经过原授权和提交检查。沿用项目工具 0.1.22 的文件与目录协议。
  - 沿用工作站的「查询结果 → 核对复制进度」。撤权后从后续批次定位首次复制前，核对私有记录签名、同一授权与原会话可见性。只允许在首次任务另行确认清理，后续任务号、其他会话或失效确认不能代替。不会重开项目目录。
  - `TestNativeCopySteps` 用 `89df1cb9` 包内真实 `Tool.exe`、临时目录与合成会话。已验文件两次改批量后完成、按旧编号查当前进度、放弃文件复制、目录分批完成、跨入口拒绝、撤权后拒绝续传、后续目录批次转首次核对、文件与目录暂存清理及原件保留。工作站和项目工具 vet、`local-home.js` 语法通过。未使用真实模型或人工点击，异常断电、执行中撤权和工具异常退出的回收另验。

- 2026-12-14，P7 / P6 · 开发分支 `25621fd7380466fd1df880126ee3ee1a092de0cc` 已推送并核对。`dist/previews/Windows-x64-25621fd7` 下的 17 个 ZIP 和安装助手已生成，已核对工作站程序与项目工具 0.1.22 内的复制暂存说明。新增按任务号操作由配套工作站提供。未部署、未发布，`main` 保持 `09f5cbce`。
  - 下一批接续 2.2 隔离执行的撤权与中断处理。`internal/projecttask/process_windows.go` 已在运行中轮询任务与前台授权，`internal/station/native_change_windows.go` 负责确认。沿 `internal/station/native_run_windows_test.go` 的临时项目和真实工具核对执行中停用、停止后的状态、旧任务历史可见性与临时副本清理。保留禁止自动重跑规则，不因核对旧任务重新打开源目录。

- 2026-12-14，P7 / 2.2 · 从 `0eeea724` 接续。项目工具 0.1.23 将工作站新运行的临时副本身份绑定到任务和原授权，执行端与隔离运行器分别持锁。工作站「旧授权下的写入任务」可核对授权失效、取消、超时、退出码或结果未知。独立展示运行器结果，保留原账本状态，不展示参数或日志，不重跑。仅在任务来源仍可见、两把锁均空闲、原副本身份匹配、主人再次确认后清理该副本。旧版本缺记录时不猜目录。
  - `TestNativeProjectRun` 和 `TestNativeProjectRunRevoke` 使用新构建的真实 Windows 工具与合成项目，已验正常运行、输出与运行中停用批准、取消回执、原项目无新增文件和无残留副本。`TestRunCopyOwnerCleanup` 用模拟残留核对持锁、换会话、撤权、同名替换、正确清理和拒绝重放。两个 Go 包 vet 与 `local-home.js` 语法通过。未实测突发断电或强杀、人工点击、真实模型和平台业务。

- 2026-12-14，P7 / P6 · 开发分支 `495ce571fe79e74084adb617e6392cff8fc44d9f` 已推送并核对。`dist/previews/Windows-x64-495ce571` 下 17 个 ZIP 和安装助手已生成。已核对工作站程序和项目工具 0.1.23 包内的运行记录说明。未部署、未发布，`main` 保持 `09f5cbce`。
  - 下一批接续 2.2 的微信文件访问。`internal/admin/desktop_project_tools_windows.go` 已接独立工作台的 `projectbridge`。旧 `wechat/workspace_request` 有工作站 `internal/station/station_wechat_project.go` 和 `internal/admin/project_plugin.go` 两条路径，先核对实际可达入口与原会话、主人、项目目录授权。优先让工作站微信在不依赖旧插件的情况下按授权调用独立项目工具，沿用现有界面。保留旧数据、跨会话限制、写入审批和来源复查，不将主聊天权限自动授予微信。

- 2026-12-14，P7 / 2.2 · 从 `fe5b3478` 接续。工作站「项目开发 → 项目目录授权」新增工作站微信，微信原「项目文件授权」继续选择会话。不要求旧 Python 项目插件。按本人绑定、消息时间、来源事件、回复权限、会话读写和工具权限的交集开放 `wechat_project_*`。复用独立工作台的 `projectbridge` 和原微信会话的 `projects`，在写入前和回复使用时复核授权。只向主人显示微信写入时间、任务号、操作、相对位置与状态。没有开放永久删除、目录树修改、运行、跨会话和后台调用。旧插件仍用原入口和原权限，独立工具失败不会改调旧插件。
  - `TestWechatIndependentProject` 使用真实 Windows 项目工具 0.1.23、临时家目录与合成微信来源，已验新建目录、写、读、按摘要编辑、复制、改名、移动、回收、恢复和 8 条写入记录。已验批准前的旧消息、非本人、越权申请、只读群聊隔离和停用后拒绝调用及旧回复。旧授权测试原把微信视为无效入口，现用未知入口核对，`TestNativeProjectApproval` 复测通过。工作站 vet 和 `local-home.js` 语法通过。没有操作用户登录、真实 AI、平台收发和人工点击。旧管理端 `internal/admin/project_plugin.go` 的回调保留，未计为迁移完成。

- 2026-12-14，P7 / P6 · 开发分支 `b5d30231f48bc12fee92ed34d6a5cce36baab75f` 已推送并核对。`dist/previews/Windows-x64-b5d30231` 下已生成 17 个独立 ZIP 和安装助手，已核对工作站程序与项目工具 0.1.23 包内的微信接入说明。本批新增能力在工作站侧。正式运行仍是原 1.1.0.0，未部署、未发布，`main` 保持 `09f5cbce`。
  - 下一批沿 `internal/station/station_wechat_files_windows.go` 补原账号只读项目文件功能。`station_wechat_project.go` 中原 `global` 只在获准的本人私聊生效，根是当前账号的 `conversations`。沿用 `project_account_threads` 配置与消息来源核对，将账号只读和当前会话读写分开授权及调用，拒绝群聊、其他账号、后台、写入及失效回复。用 `TestWechatIndependentProject` 的临时目录和真实工具验证新路径。无需重跑其他平台。

- 2026-12-14，P7 / 2.1c、2.2 · 从 `88a688c8` 接续。沿用微信「只读此账号下所有会话的项目文件」。仅绑定本人在获准私聊的新消息可见 `wechat_project_account_*`，单独的只读目录和授权版本覆盖本账号 `conversations`。不把该目录加入会话写入工具，授权变化使查读结果与旧回复失效。
  - 微信 `wechat_project_sources` 分页列出本会话获准的已登记工具。`source_list/read/search` 由工作站按安装清单只读，`checkout` 复用按摘要核验的副本发布流程。授权前、源包停用或授权失效时不可调用。创建副本要求项目新建文件、微信会话写入和对应工具的复制授权。副本相对路径及写入记录仅指向本会话项目，编辑仍需独立授权。旧项目插件和兼容管理端不受替换。
  - `TestWechatIndependentProject` 用真实 0.1.23 工具、新建家目录、合成私聊和群聊、隔离登记的 web-search 包验证上述路径。账号搜索和读取使用 Tool.exe，原包清单核验与复制由工作站完成，副本读取和编辑使用 Tool.exe。已验跨会话隔离、越界路径和账号授权撤回、错误源码摘要拒绝、重开副本不覆盖编辑、源码撤回后不再提供原包、保留已复制文件。工作站 vet、`local-home.js` 语法通过。未使用真实模型、微信收发、其他真实账号或人工点击。

- 2026-12-14，P7 / P6 · 开发分支 `51a993b0cbef57f5994063024fdfaeaba762cca6` 已推送并核对。`dist/previews/Windows-x64-51a993b0` 下已生成 17 个独立 ZIP 和安装助手，已核对工作站程序、项目工具及账号只读说明。微信项目能力由配套工作站提供，未替换正式运行程序、未外发或发布，`main` 保持 `09f5cbce`。
  - 下一批优先推进 P5 文档工坊独立 PDF 功能。`cmd/portable-tool/document-workshop.py` 尚拒绝 PDF，`scripts/build_windows_component.py` 目前关闭 PDF 导出发现，`scripts/build_windows_preview_set.py` 有基础包说明。先核对 `scripts/prepare_document_runtime.py` 和已有文档处理代码，复用可分发组件。让用户双击和命令行可以实际处理 PDF，保留现有 DOCX/XLSX 流程，区分文本提取、导出、扫描件 OCR 和版式保真度。只验证发生变化的行为，未经允许不下载用户模型或使用真实文档。

- 2026-12-14，P5 / P7 · 从 `78c6a66d` 接续。独立文档工坊保留 0.1.16 基础构建，新增含 PDF 的 0.1.17。`cmd/portable-tool/document-workshop.py` 接入双击选页阅读、另存 TXT、DOCX 导出 PDF。命令行 `inspect` 可选页及按字符续读，`extract-text` 可按页另存，`export-pdf` 优先在同目录暂存，核对输入摘要与归一化正文后再改名，`verify` 可检查指定文字。无文字层、空页、加密、损坏、越界与同名输出分别处理。无 OCR，不保证 Word 复杂版式、分页或图片位置。MCP 的转换权限与宿主运行环境保持分离，未将独立入口当成工作站已授权。
  - 单包和整批脚本均新增 `--document-runtime`。使用 `prepare_document_runtime.verify_runtime` 及固定文件清单摘要，选取已审查的 ReportLab 4.4.9 离线版、pypdf 6.21.4、charset_normalizer、Noto Sans SC 字体和许可。模块合并到 `runtime/pdf/modules.zip`。不携带本机宋体、PyMuPDF、OCR、其他模型或私人配置。运行环境未入 Git。
  - `scripts/test_portable_document_pdf.py` 调用含 PDF 的真实 `Tool.exe`，多页中英文 DOCX 导出、回读末段和标题、首两字及后续位置、首段页码、选页 TXT 内容、越界与同名保护通过。未人工点击文件对话框，未验扫描件或版面。整组测试在独立模块和单 ZIP 两种布局分别约 38 秒和 36 秒，首次启动有等待，尚不能确认加速。使用合成资料，未读取用户文档。

- 2026-12-14，P5 / P6 · 开发分支 `7eca96d84e171c8b96c669c16bde0832d058cdeb` 已推送并核对。`dist/previews/Windows-x64-7eca96d8` 下的 17 个 ZIP 与安装助手已生成。已核对文档工坊 0.1.17 的 Tool.exe、230 个 Python 模块、中文字体与许可、使用说明。无本机宋体、PyMuPDF 或 OCR 数据。未部署、未发布，`main` 保持 `09f5cbce`。
  - 后续整批构建继续使用 `scripts/build_windows_preview_set.py --wechat-runtime dist/previews/wechat-runtime-0.2.5 --document-runtime E:/Agent/agent-home-workstation/temp/portable-tool-payloads/document-workshop/native` 和独立新输出目录。只读开发依赖缓存，脚本校验后按白名单复制，省略文档运行环境参数只会生成基础版。
  - 下一批 P5 接入离线 OCR。`plugins/document-workshop/runtime/document_runtime.py` 已有 TSV 识别与提取逻辑，`scripts/prepare_document_runtime.py` 已有运行环境校验。开发缓存 `E:/Agent/agent-home-workstation/temp/lpac-reportlab-nopil-runtime/tesseract` 可见程序、中文和英文资源，先核对版本、来源、依赖、可携带范围和许可，不整体复制或改动运行安装。先让单包双击和命令行识别图片、另存文字，再补可选扫描 PDF，真实识别质量与版面能力分开记录。保留缺少 OCR 时可读 DOCX、XLSX 和文字 PDF 的路径。

- 2026-12-14，P5 / P7 · 从 `75d7499f` 接续。独立文档工坊 0.1.18 双击可选 PNG、JPEG、BMP，打开 PDF 后输入 R 可按页识别。回车预览或输入 S 另存 UTF-8 文本。命令行 `ocr` 可选简体中文、英文、分割模式、页段、DPI、超时与位置数据。按原件摘要校验，临时文件回读后不覆盖同名目标。后续页处理失败时返回错误、已完成页和下一页，不发布残缺文件。保留基础版和 PDF 版，工作站权限与 MCP 能力未扩大。
  - 单包和整批脚本支持 `--document-runtime` 配合 `--document-ocr`。从开发环境核对清单和固定摘要，按白名单附加 Tesseract 5.4、简中及英文数据、PDFium 159、渲染脚本与随附许可。未复制训练程序、本机宋体或用户数据，运行环境未入 Git。正式发布前仍需核对第三方再分发条件。
  - `scripts/test_portable_document_ocr.py` 调用真实 `Tool.exe`，合成 PNG 中文及数字、位置与置信度、两页纯图 PDF 选第一页和 TXT 回读一致、越界、同名保护、伪图片拒绝通过。第二页过大时返回第一页和续读页 2，没有生成不完整的 TXT。重构中曾出现图片扩展名变量作用域错误，已修复并通过同一专项。未人工点击文件对话框，未测真实材料的正确率，未调用在线模型或平台。

- 2026-12-14，P5 / P6 · 开发分支 `164fe034b521d3025ebf58af04d90921695d5f52` 已推送并核对。`dist/previews/Windows-x64-164fe034` 已输出同批 17 个独立 ZIP 和安装助手。核对文档工坊 0.1.18 内 71 个 OCR 文件、语言数据、渲染程序、PDF 模块、字体与操作说明。未部署、未发布，`main` 保持 `09f5cbce`。
  - 后续整批构建使用 `scripts/build_windows_preview_set.py --wechat-runtime dist/previews/wechat-runtime-0.2.5 --document-runtime temp/document-6fbdb6ac/env/document-workshop --document-ocr` 并指定全新的 `--output`。该环境位于本机开发树忽略目录，清理临时目录前需保留或重备已核验的依赖。省略 OCR 参数会退到 0.1.17。
  - 下一项 P5 / P7 优先接工作站主聊天的独立文档只读调用。`internal/station/native_query_windows.go` 的 `nativeAccess` 已校验项目目录、当前主人、入口和授权版本。文档工坊含解释器与模块，需核对完整包并取得相应批准，不能沿用项目工具的程序批准。只传获准文件的只读副本，先支持 `inspect` 及 `ocr`，返回页段和续读位置。保留 `local_document_tool.go` 已登记文件和受管接口，避免把本地识别静默切换为发原件给外部模型。安装助手的 DOCX 样例检查只证明离线工具能运行。

- 2026-12-14，P5 / P7 · 从 `38d33166` 接续。原「项目工具 → 公共工具 → 文档工坊」增加主聊天查读授权，绑定当前项目授权、工具清单和随包 Python 清单，独立停用不影响项目读写任务。主聊天新增 `project_workspace_document`，按相对路径、当前主人、登录、项目目录和可选文件版本校验。支持 `inspect` 正文与 DOCX 版式、PDF 页段及 `ocr` 语言、页段、DPI、分割、超时、位置。仅复制获准文件和摘要相符的程序依赖至临时目录，输入固定为只读，Windows 作业对象管理子进程。调用中检查授权，结果校验原文摘要和权限，停用后拒绝继续使用。没有把文件原件交给外部模型，返回的文字进入当前模型上下文。保留受管接口。
  - `TestNativeProjectApproval` 和 `TestWorkspaceDocument` 使用 `164fe034` 的项目开发 0.1.23 和文档工坊 0.1.18 真实程序。第一次运行发现 Python 文件另有索引，已改为两份清单分别批准和校验。合成主人会话通过受保护接口批准、查询状态、真实 DOCX 前七字与后续读取、合成图片英文 OCR、停用后撤回生成来源及保留项目访问。旧回合、B 站越权、目录逃逸、过期文件版本被拒。`go vet ./internal/station ./internal/projecttask` 和 `node --check internal/stationui/static/local-home.js` 通过。未手点界面、未调用付费模型，未重跑全库。工作站接入层尚未实测 XLSX、扫描 PDF 及识别中途撤权。每次调用暂存经核验的工具环境，需要额外磁盘空间，尚未优化重复读取耗时。

- 2026-12-14，P5 / P6 / P7 · 开发分支 `034357520bd0782709c3d366c5b054dfacdbe497` 已推送并核对。`dist/previews/Windows-x64-03435752` 形成 17 个 ZIP、安装助手和更新后的中文说明。核对基础站、项目开发和文档工坊 ZIP 与兼容表的 SHA-256 一致，基础站服务端包含新工具名、授权路由及按钮文字。未部署，未发布。`main` 为 `09f5cbce`。
  - 下一项复用 `native_document_approval_windows.go` 和原文档工坊卡片，明确区分主聊天、工作站内 B 站和抖音的授权目标。现有单目标记录只对主聊天有效。按各自项目目录授权查读同名样例，确认撤销单个入口不扩大其他入口。单独运行的工作台和微信真实收件仍需各自接入，不因内置聊天通过而勾选。`local_chat_turn.go` 当前一轮共享 3 分钟超时，长文档先按页段读，勿把每步 OCR 超时当成会话总时长。

- 2026-12-14，P5 / P7 · 从 `6508aa80` 接续。原工作站文档工坊卡片增加 B 站和抖音入口，三者按各自项目目录、批准版本、工具和 Python 清单独立校验。旧记录仅用于主聊天。入口取自当前会话，模型只能提交项目内相对路径。单入口撤权不改其他入口或原项目工具任务。
  - `TestWorkspaceDocument` 以合成会话调用实际工具，三个同名 DOCX 各自读取本目录内容。B 站的批准参数不能用于抖音，旧会话不能自动取得新权限，主聊天的文件版本不能用于应用。停用 B 站后拒绝继续用该来源，主聊天和抖音仍有效。`go vet ./internal/station` 和 `node --check internal/stationui/static/local-home.js` 通过。未手点 UI、未使用真实账号或模型。本项为工作站内置聊天，未计为独立工作台已接入。

- 2026-12-14，P5 / P7 · 从已推送并核对的 `99b558586291c44a2084899b18035b8185a68cce` 接续。独立 B 站 0.2.41、抖音 0.2.18 共用原「总览与聊天 → 项目文件」。文档工坊作为可选工具，默认不勾选，需要读取权限与单独确认。授权记入本应用的项目会话，按登录、模型来源、项目目录、版本、清单及 Python 摘要校验。运行时不向工作站借用授权，工具返回内容标记为不可信资料。文档包变化时禁止直接续用原项目会话，可重新授权或撤销。读取代码与 Windows 进程管理抽到 `internal/documentbridge`，沿用文件版本、授权复查和中断保护。
  - `TestIndependentDocumentChat` 通过本机模拟兼容模型向两款应用发出工具调用。真实 `Tool.exe` 生成、查读各自合成 DOCX，模拟模型各收到本应用的正文并返回最终答复。缺少读取权限、Python 清单不符和撤权后复用均拒绝。`TestProjectGrantIsolation`、拆分后的 `TestWorkspaceDocument`、相关包 vet、共享聊天脚本语法和两项单包构建说明检查通过。未人工点击窗口，未使用真实账号或付费模型，独立工作台连接工作站代调此工具、图片 OCR 和 PDF 在应用内仍待实测。工作站主聊天及内置创作者入口证据另列。

- 2026-12-14，P5 / P6 / P7 · `9951970496e86805cc0c6256740b0291492362e5` 已推送并核对。`dist/previews/Windows-x64-99519704` 生成同批 17 个 ZIP、安装助手及中文说明。核对基础站、两个创作者应用、项目开发与文档工坊五个 ZIP 的 SHA-256，确认工作站服务端和独立应用内含授权界面文字与工具名，两个应用的说明已更新。开发分支已接入，`main` 仍为 `09f5cbce`，未部署或发布。
  - 下一项先接独立微信。`internal/admin/desktop_project_windows.go` 保存项目授权，`desktop_project_tools_windows.go` 以 `SetTrace` 限制主人授权之后收到的可信私聊，排除群聊、历史、后台任务与转发。沿用 `internal/admin/static/index.html` 和 `app.js` 原「可信私聊的项目文件」，复用 `internal/documentbridge`。只开放主动查读授权项目中的文档，显式提示文字会进入模型和当前会话，保留原有登录、执行权限、来源和撤权检查。用 `TestDesktopProjectSession` 和临时项目合成测试，不动真实登录与消息。

- 2026-12-14，P5 / P7 · 从 `278ef4c3` 接续。独立微信原生 0.2.18 在原「可信私聊的项目文件」增加可选文档工坊。勾选文件读取、确认目录、联系人、工具和 Python 清单后生效。更换目录或联系人清除勾选。`desktop_project_document` 以当前登录、执行身份、可信私聊新消息、模型来源、原项目授权和两个工具版本校验，只处理选定项目中的文件副本。文档结果排除在通用故障重试回执和工具输出归档之外。过期或缺失的文档包不接管普通项目文件操作。
  - `TestDesktopProjectSession` 用合成微信登录、私聊、独立来源和模拟工作站连接，真实调用项目工具 0.1.23 与文档工坊 0.1.18。读回合成 DOCX 正文，验证无读取权、错误解释器摘要、其他联系人、历史消息、换源、撤权拒绝。`go vet ./internal/admin` 和 `node --check internal/admin/static/app.js` 通过。未手点界面、未发送微信消息，未验实际模型选择工具、真实账号收发、微信内扫描 PDF 或 OCR。正式安装未动。

- 2026-12-14，P5 / P7 · 从已推送核对的独立微信变更 `c686d1dcaec43d7818672756af8f9f6148bbc8a6` 接续。工作站「文档工坊」单独批准「微信本人私聊」，按工作站项目工具原授权、当前微信本人绑定、会话和原消息时间、两份文档清单校验。`wechat_project_document` 只读本人私聊当前会话的项目副本，不借用群聊或账号级根目录，撤权后旧回复依据失效。微信项目文件原有普通读写授权保持独立。
  - `TestWechatProjectDocument` 用临时身份和私聊事件核对真实工具读取 DOCX。群聊有普通读取权限也不出现文档查读，账号级只读不能取得文档调用，旧消息无新授权，撤权后原结果失效且新消息仍可普通读取。`go vet ./internal/station` 和 `node --check internal/stationui/static/local-home.js` 通过。未操作正式登录、外发或调用模型。未手点界面，未重测微信内 OCR、跨端和运行中断。

- 2026-12-14，P5 / P6 / P7 · 开发分支 `2a71b97ac9fcfc1bbe115d396fd4cc942b8c9f57` 已推送并核对。`dist/previews/Windows-x64-2a71b97a` 生成同批 17 个 ZIP、安装助手及中文说明。基础站、微信 0.2.18、项目开发 0.1.23 和文档工坊 0.1.18 的压缩包 SHA-256 与清单一致。已核对基础站和独立微信内的授权界面文字、微信查读工具名及使用说明。未部署、未发布，`main` 保持 `09f5cbce`。
  - 下一项 P5 / P7 从独立 B 站和抖音现有「项目文件」接音频工坊。`cmd/portable-tool/audio-workshop.py` 可裁剪 PCM WAV 和转单声道，回读声道、帧数及摘要。抽取与文档工坊共用的受信任程序暂存和运行逻辑。由应用校验项目读权限、音频工具单独批准和目标新建权，工具只接收输入及临时输出。经 `internal/workbench/projectbridge/invoke_windows.go` 的项目工具授权和写入前复查保存新文件，保留原任务记录和不覆盖语义，不能把原文件或二进制成品放入模型上下文。复用原界面和已有证据，先完成一条实际音频处理链再接其余入口。

- 2026-12-14，P5 / P7 · 从 `23b37b56` 接续。独立 B 站 0.2.42、抖音 0.2.19 在原「总览与聊天 → 项目文件」加入默认关闭的音频剪辑。核对两个清单、目录及版本，还需同时允许读取和新建。旧会话检查授权与工具是否变化。支持整数 PCM WAV 起点、时长和声道选择，默认保留至结尾和原声道，另存 16 位 WAV，输入、输出各限 512 MiB。
  - `internal/portablebridge` 共用文档及音频工具暂存、双清单核对、进程退出和取消处理。`internal/audiobridge` 仅向工具交付输入副本和临时输出。应用核对输入和成品摘要、帧数与文件大小，调用项目开发工具 `server_write` 新建，按原权限在提交前复查，每批记入操作记录。超过 4 MiB 自动按偏移和前缀摘要分批，普通聊天参数不能指定上传。模型仅得到本次剪辑范围、相对成品名、版本、摘要、声道与任务信息，普通文件读取另计。
  - 使用 `2a71b97a` 解压的真实音频、文档和项目工具，本地模拟模型在两个工作台各裁剪合成 WAV，从 0.25 秒起保留 0.5 秒，核对单声道 4,000 帧、首样本和完成记录。缺少新建权、运行清单不符和撤权均被拒绝，另验抖音 4,200,000 字节分批写入。复用文档路径回归和项目授权隔离通过。已检查受影响 Go 包、共享 JS 和两款应用构建版本。未用真实账号或付费模型，未手点界面。暂未提供中断后从聊天续传音频的入口。

- 2026-12-14，P5 / P6 / P7 · 开发分支 `980fb4b3b58092e88cc11d4d3849c0baffa36f31` 已推送并核对。`dist/previews/Windows-x64-980fb4b3` 生成同批 17 个 ZIP、安装助手和中文说明。B 站 0.2.42、抖音 0.2.19、项目开发 0.1.23、音频工坊 0.1.4 的压缩包 SHA-256 与清单一致，已核对创作者应用内的剪辑入口、工具名和使用说明。未部署、未发布。

- 2026-12-14，P5 / P7 · 从 `980fb4b3` 接续。独立微信原生 0.2.19 在原「模型与语音 → 可信私聊的项目文件」接入音频工坊。授权时须暂停 Agent，限可写工作区、指定联系人、项目和工具版本，读取和新建缺一不可。换目录或联系人取消勾选。独立 AI 与连接工作站 AI 均在微信端执行，调用前和写入前检查当前账号、会话、AI 来源、授权和工具版本，结果不作后续重试资料。新文件只保存在本机项目，不自动发送。
  - `TestDesktopProjectSession` 以模拟登录、模拟工作站连接和真实独立工具分别走两种来源，合成 8 kHz 单声道 WAV 从 0.05 秒起保留到结尾，生成两个各 844 字节的新文件并核对操作记录。未授新建权、其他联系人和历史请求被拒。已检查 admin 包和原界面 JS。未操作正式微信、未调用真实模型、未在平台发送消息。

- 2026-12-14，P5 / P6 / P7 · 开发分支 `fba7b308442413903fe21aed89a545158c87d263` 已推送并核对。`dist/previews/Windows-x64-fba7b308` 生成同批 17 个 ZIP、安装助手和中文说明。核对 B 站 0.2.42、抖音 0.2.19、微信原生 0.2.19、项目开发 0.1.23 和音频工坊 0.1.4 的压缩包 SHA-256，三款独立应用有剪辑入口、工具名和使用说明。未部署、未发布，`main` 保持 `09f5cbce`。
  - 下一项 P5 / P7 接工作站的项目 WAV 处理。复用 `internal/audiobridge` 和 `internal/portablebridge`，参考 `internal/station/native_document_approval_windows.go` 的分入口批准，按主聊天、工作站内 B 站、抖音和微信本人私聊隔离。主聊天和创作者入口使用已有 `native_change_windows.go` 的项目写入、任务记录与提交前核对，工作站微信须保留本人和会话边界。复用项目工具的分批新建协议，保持文件本机处理。优先补齐功能，未变化部分沿用已有结果。

- 2026-12-14，P5 / P7 · 从 `517a6666` 接续。工作站原「公共工具 → 音频工坊」可按主聊天、内置 B 站、抖音及微信本人私聊分别批准和停用。文档与音频复用项目版本和工具双清单检查，授权文件分开，未授 `server_write` 的入口不开放剪辑。工作站微信还需本人私聊新消息及本会话的项目写权，不使用账号级读取目录。剪辑只向模型返回处理信息。
  - `internal/projecttask/product_windows.go` 为工作站和独立应用共用的分批新建逻辑。工作站主聊天和两个创作者入口沿用原写入前复查、任务记录和回读。微信沿用实际会话的授权记录和写入历史。未授予发送文件或原位覆盖权限。
  - `TestWorkspaceAudio` 与 `TestWechatProjectAudio` 在临时工作站目录，使用真实音频工坊 0.1.4 和项目开发 0.1.23，经四个入口把合成双声道样例从 0.05 秒起转成 400 帧单声道 WAV。核对首样本和文件大小，主聊天和两个创作者入口有项目变更记录。既有轮次、微信旧消息及群聊未得到新授权。文档共用路径两项回归、改动包 vet、原界面 JS 语法已通过。来源和会话为测试构造，未手点真实窗口、未调用真实模型或收发平台消息。

- 2026-12-14，P5 / P6 / P7 · 开发分支 `1c3a6892827283963262adaefb45a25e12154700` 已推送并核对，`dist/previews/Windows-x64-1c3a6892` 生成同批 17 个 ZIP、安装助手和中文说明。已核对工作站、项目开发及音频工坊的压缩包摘要、工作站入口文字与授权路由。未部署、未发布。

- 2026-12-14，P5 / P7 · 从 `1c3a6892` 接续。独立 B 站 0.2.43、抖音 0.2.20、微信原生 0.2.20 在项目授权页新增「允许另存新文件」，默认关闭。查读和另存分别选择，旧授权不升级。需项目读取和新建权。支持 UTF-8 TXT 或工坊 JSON 生成 DOCX、工坊 DOCX 主标题字号修改版、DOCX 导出 PDF、PDF 选页提取 TXT、图片和扫描 PDF 识别另存 TXT。只列出独立包实际带的功能。
  - `internal/documentbridge/output_windows.go` 限定输入、动作、输出格式和选项。调用者只接收范围、格式、摘要、大小等信息和任务号，工坊接触输入副本和临时输出。文档和音频共用 `internal/portablebridge/product_windows.go` 锁定成品并比对摘要后让项目工具新建。部分 OCR 返回页码和未保存状态，不把识别全文带进另存回执。
  - 本地模拟模型经两款创作者应用调用真实文档工坊 0.1.18 和项目开发 0.1.23 生成并读回 DOCX。B 站另验标题改为 20 磅、导出 PDF、第一页提取 TXT 后含原样例文字。微信用模拟登录、独立与连接两种来源验证工具生成和查读 DOCX。已通过 Go 定向测试与 vet、两处 JS 语法及创作者包版本测试。未验证新入口的 OCR 另存、复杂版式、真实模型、真实微信和手动桌面操作。

- 2026-12-14，P5 / P6 / P7 · 开发分支 `4e7f7894bedf709258ff2d8e48bc318f21d1f57f` 已推送并核对。`dist/previews/Windows-x64-4e7f7894` 已生成 17 个 ZIP、安装助手及中文说明。三款独立工作台、文档工坊和项目开发的压缩包摘要与清单一致，已核对应用内的文档另存工具名、界面文字与随包说明。未部署、未发布，`main` 保持 `09f5cbce`。
  - 下一项 P5 / P7 把 `internal/documentbridge/output_windows.go` 的文档另存接进工作站主聊天、内置 B 站、抖音和微信本人私聊。复用 `native_document_approval_windows.go` 的逐入口核准、`native_audio_windows.go` 的成品保存和 `station_wechat_files_windows.go` 的本人及会话约束。文档另存需要新建权和独立批准，不从旧查读或音频授权继承。沿用「公共工具」原界面和现有任务历史。优先继续实现，复用已经验证的文档转换和音频证据。

- 2026-12-14，P5 / P7 · 从 `f634a0aa` 接续。工作站原「公共工具 → 文档工坊」可在同一行分别批准或停用各入口的查读与另存。另存需项目新建权限，按入口独立保存批准版本，旧查读不会升级。主聊天、内置 B 站和抖音共用 `internal/station/native_product_windows.go`，按工坊版本和项目权限复查，通过已有项目任务新建。微信本人私聊从实际消息和项目授权取交集，不借用群聊或账号级读取权限。
  - `TestWorkspaceDocumentOutput` 和 `TestWechatProjectDocumentOutput` 用临时身份和真实文档工坊 0.1.18、项目开发 0.1.23 验证。工作站主聊天将合成图片英文 OCR 另存 TXT，含预期年份。B 站、抖音和微信各生成含 `word/document.xml` 的 DOCX。主聊天和创作者有写入记录。查读确认无法批准另存，单开另存时未列出工坊查读，微信旧消息和群聊未获授权。改动包 vet、JS 语法通过。未调用真实模型、未操作正式账号或手点桌面，复杂版式和 OCR 通用准确率未验。

- 2026-12-14，P5 / P7 · 从 `4f5e8ff7` 接续。独立 B 站 0.2.44 和抖音 0.2.21 在「总览与聊天」增加默认关闭的「公开联网」。可分别授权 `web-search` 0.3.9 和 `share-reader` 0.1.14。只装公开读取工具即可，不要求项目开发工具。核对工具、运行环境清单和版本，授权绑定应用、账号、AI 来源、人格与原会话范围，在内存中保存，联网记录单独存储。可与已有本机作品或项目许可组合，授权前提示公网请求和本机范围。关闭或切换后不从记录恢复授权。
  - `internal/publicbridge` 复用暂存和进程取消机制，向独立读取器传检索、网页、订阅或分享参数，支持分别翻页、字节上限、超时和续读摘要。公开内容标为不可信。连接工作站时由工作台执行，工作站代调模型不替工作台批准。已发出的请求不能撤回。
  - 仅解压两款读取工具，模拟模型通过 B 站和抖音聊天调用真实分享包，从视频号示例获得需微信处理的离线提示，未对外发请求。已检查版本不符拒绝、关闭后旧会话拒绝、历史隔离、参数传递、抖音连接请求允许列表，相关 Go 测试和 vet、共享 JS 语法、两款应用版本测试通过。公网成功返回、真实模型和手动界面未验。

- 2026-12-14，P5 / P6 / P7 · 开发分支 `a1e25c7065ae6068e694ade8c6e6c9157ba73cd9` 已推送并核对。`dist/previews/Windows-x64-a1e25c70` 生成同批 17 个 ZIP、安装助手和中文说明。核对基础工作站、B 站、抖音、项目开发、文档工坊、网络搜索与分享读取压缩包 SHA-256，以及工作站内文档另存路由、两款应用的公开联网入口和工具名。未部署、未发布，`main` 保持 `09f5cbce`，正式目录启动器文件版本为 1.1.0.0。
  - 下一项 P5 / P7 让独立微信按可信私聊批准公开读取。复用 `internal/publicbridge`，不要求项目工具、目录或文件访问。对照 `internal/admin/desktop_project_tools_windows.go` 的登录、来源、会话和消息时间检查，为独立 AI 及连接工作站两种来源接入单独开关，默认不授权，旧消息、群聊和后台任务不能使用。继续处理工作站逐入口联网授权和其余公共工具，保持原 UI，复用已有测试。

- 2026-12-14，P5 / P7 · 从 `9ab42817` 接续。独立微信原生版 0.2.21 在原「模型与语音」增加「可信私聊的公开联网」。在已登录账号保存 AI 来源、角色引擎、可信用户、高权限会话和私聊范围后，暂停 Agent，按联系人分别选择公开检索、网页与订阅读取或公开分享链接解析。默认关闭，无需文件权限或项目开发工具。运行时可按人撤销。授权加密存放，绑定登录、AI 来源、配置和所选工具版本与摘要。仅适用授权后的新私聊，检索词和网址会发往公网，结果交给当前 AI。已发出的请求无法收回。
  - 仅使用两款已解压的公共工具、合成账号及模拟工作站连接，关闭工作区权限后检查两位联系人的独立授权。独立 AI 和连接工作站两条工具调用路径均运行真实分享读取包，取得视频号需微信处理的离线提示。已检查旧消息、群聊、后台任务、历史回看、来源变化和逐人撤销，原项目会话测试、涉及包 vet 和 JS 语法通过。未经真实模型、微信收发、手动界面或公网请求验证。
  - 下一项接入工作站不同聊天入口的公开读取授权，复用读取工具和原管理界面。

- 2026-12-14，P5 / P7 · 从 `54c42c7e` 接续。工作站「项目工具 → 公共工具」原工具详情增加「公开联网 · 按入口授权」。网络搜索 0.3.9 和分享内容读取 0.1.14 分别允许主聊天、B 站、抖音和微信本人私聊使用，默认关闭。批准绑定主人、工具目录、清单和运行环境，只有批准之后的新消息可用。微信核对原消息、绑定的本人和当前私聊回复许可，独立于项目读写。仅此处的独立工具可用性受该开关控制，旧受管服务、第三方账号与各独立应用仍按自身授权。
  - 用只解压两款公开读取工具的目录，在合成环境跑通四入口授权。主聊天与微信本人私聊实际启动分享包，得到视频号须交给微信的离线提示，撤销后拒绝旧结果。B 站和抖音已验分别列出网络搜索且无分享读取权。微信未授项目读取权，旧消息和群聊拒绝。共用原消息校验路径的微信项目音频测试、工作站 vet 和原 UI 的 JS 语法通过。没有在真实微信上测试收发、调用付费模型或实际联网，未做手动界面验收。

- 2026-12-14，P5 / P6 / P7 · 独立原生微信 `54c42c7e` 和工作站 `b92f0491328b729854d2cb5a72a742ca0d6a8efe` 已推送并核对开发分支。`dist/previews/Windows-x64-b92f0491` 包含同源的 17 个 ZIP、安装助手和安装说明。已核对工作站、原生微信、网络搜索、分享内容读取四个包的 SHA-256，工作站及微信的联网入口与工具名，未部署或发布。`main` 仍为 `09f5cbce`，正式目录启动器文件版本 1.1.0.0。
  - 下一项 P5 / P7 接本机 WAV 语音转写。先在独立 B 站与抖音的原聊天和已有项目读取授权中接 `audio-cpp`，再接微信和工作站。复用 `cmd/audio-tool` 独立入口，以主人选定的引擎、模型、配置及项目音频为限，音频交给本机工具，文字返回当前模型。独立选择授权，不要求写入文件或安装音频工坊。复用此前本机 CPU 测试证据，只测新调用路径，继续处理其余公共工具、安装和组合缺口。真实平台外发、付费调用、正式部署和发布仍待授权。

- 2026-12-14，P5 / P7 · 从 `13d99170` 接续。独立 B 站 0.2.45 与抖音 0.2.22 的原「项目文件」、微信原生 0.2.22 的「可信私聊的项目文件」增加本机语音转写。只需授权读取及单独确认，不依赖音频工坊或写权限。主人选资源目录或 `audio.json`，核对工具、引擎与运行库、模型的路径和摘要。模型只能用相对路径选项目 WAV，不能替换引擎、模型或输出路径。工具只接输入副本，转写文字作为不可信资料交给当前 AI。支持后端、语言、线程、分段方式、分段秒数、超时和按字符续读，受当前聊天回合超时约束。
  - 只解压 `project-development` 和 `audio-cpp`，使用本机已有 CPU 引擎、Kokoro 和 SenseVoice 合成 3.475 秒测试音频。两个创作者工作台从模拟模型收到指令，经真实工具转写后模型请求中出现「星期一」。独立微信用模拟账号和工作站来源，经真实工具验证返回两字与续读位置、禁止更换模型、来源变化后失效。未向平台发消息，未用真实聊天模型，未手动操作原生窗口。
  - 下一项复用 `internal/asrbridge` 接工作站四个入口，按各自项目读取权和主人批准的本机资源控制。

- 2026-12-14，P5 / P7 · 从 `0d0b5c94` 接续。工作站「公共工具 → audio.cpp 语音引擎」增加「本机语音转写 · 按入口授权」。主聊天、B 站、抖音、微信本人私聊分别核对资源路径及摘要，依赖各自的项目读取权。不会把写入权限当成必要条件，未自动升级原有授权。微信仅限该私聊本项目中授权后的新消息，不允许群聊或跨会话项目。
  - 用本机 SenseVoice 及同一份合成样音走通主聊天和工作站微信本人私聊的实际工具调用。主聊天撤销后拒绝旧结果，B 站和抖音仍分别列出转写工具。已验微信旧消息和群聊拒绝。工作站、独立工作台、桥接包的相关 vet、JS 语法和两个创作者应用版本测试通过。未验证真实模型决策、真实微信收发、桌面手动交互和其他语种的识别质量。
  - 下一项接本机合成并按新建授权另存 WAV。与原始转写权限隔离，默认不打开。不触发平台发送。

- 2026-12-14，P5 / P6 / P7 · 独立工作台 `0d0b5c94`、工作站 `8fbb7ec7d9c7698cfa153e9c198b87bd36547e43` 已推送开发分支并核对。`dist/previews/Windows-x64-8fbb7ec7` 同源生成 17 个 ZIP、安装助手和说明。已核对工作站、三个应用、项目开发、audio.cpp 六包 SHA-256，程序中转写入口及独立工作台包内中文说明。未部署或发布，`main` 为 `09f5cbce`。第三方引擎和模型由使用者提供。
  - 下一项 P5 / P7 接本机文字合成 WAV，按入口单独授权主人选定的引擎、发音器和模型，通过项目开发的新建能力保存成品。先沿用独立 B 站和抖音原聊天 UI，再接微信与工作站。复用现有 `cmd/audio-tool`、`internal/asrbridge` 的资源核对及项目另存回执，不给模型引擎路径选择权。继续补其余工具、安装和混用缺口。真实平台外发、付费调用、正式部署及 Release 仍待授权。

- 2026-12-14，P5 / P7 · 从 `6b0c1b16` 接续。独立 B 站 0.2.46、抖音 0.2.23 和原生微信 0.2.23 在项目授权中单独选择「合成语音」。只需新建权限，无需项目读取、转写或音频工坊。核对 audio.cpp、引擎及运行库、Kokoro 模型和 eSpeak NG 发音器与数据摘要。资源路径由主人指定，支持资源目录或 `audio.json`。Agent 可提供文字、相对输出文件名、声线、语言、语速、后端、线程和超时。工具先在临时目录生成 WAV，应用核对摘要后通过项目开发新建文件并记录回执，不覆盖、不自动外发。
  - 使用原生音频和项目工具、CPU 引擎及本机模型。B 站与抖音模拟聊天模型只获合成和新建权限，1.1 倍语速均生成 24000 Hz、3.3 秒 PCM16 WAV，核实任务回执和文件。独立微信使用合成账号及模拟工作站来源，真实生成中文文件名 WAV，拒绝转写，切来源后旧授权失效。相关 Go 测试、vet、原 UI 的 JS 语法和两款创作者应用版本测试通过。无真实模型决策或微信收发，未手动操作桌面或试听。

- 2026-12-14，P5 / P7 · 从 `1ab1620c` 接续。工作站主聊天、B 站、抖音和微信本人私聊在「公共工具 → audio.cpp 语音引擎」按入口单独批准合成。在原有项目读取授权上要求新建权限，微信还需允许本人私聊写入。合成和转写分开核对资源、批准与停用。只为批准后的新消息提供，禁止借用跨会话项目。复用项目新建文件的分段写入和回执。合成文字由本机命令行传递，应避免输入机密。
  - 工作站主聊天和微信本人私聊以合成来源调用真实本机 Kokoro，生成中文名 WAV 并取得任务回执。已测越界输出拒绝、主聊天撤权、微信旧消息和群聊拒绝。工作站内 B 站和抖音核对合成工具可见且不自动启用转写，未重复执行引擎。共用代码改动后工作站转写定向测试、vet 和 JS 语法通过。未做手动 UI、试听、真实模型决策和平台发送。

- 2026-12-14，P5 / P6 / P7 · 独立应用 `1ab1620c` 和工作站 `a6d24bc57765b832837e24c523b1ada846fabf26` 已推送开发分支并核对。`dist/previews/Windows-x64-a6d24bc5` 同源生成 17 个 ZIP 和安装助手。已核对工作站、三款独立应用、项目开发及 audio.cpp 六包 SHA-256、四个程序的语音合成入口和中文安装说明。未部署或发布，`main` 保持 `09f5cbce`，正式目录启动器版本 1.1.0.0。
  - 下一项 P5 / P7 接独立 ComfyUI 工具。优先在独立 B 站、抖音原聊天里让主人核对本机端口和允许的工作流，Agent 可查看参数、提交、查询、定向取消，按项目权限导出成品。复用 `cmd/comfy-tool` 的任务文件协议，任务归属和回执由应用保存，切换账号或 AI 来源不能串用。继续接微信和工作站并处理其他组件、安装及组合缺口。只测新增路径，复用已验真实后端证据，真实平台外发、付费调用、正式部署和发布仍待授权。

- 2026-12-14，P5 / P7 · 从 `838ef2a2` 接续。独立 B 站 0.2.47 和抖音 0.2.24 沿用原「总览与聊天」与项目权限控件。主人确认本机端口、进程、工具清单与工作流指纹，逐项选择。与公开联网分开授权。两种 AI 来源共用工作台执行入口，工作站连接只转交工具决定。ComfyUI CLI 0.1.5 可在提交前复核指定进程及工作流。
  - [任务接口](../../internal/comfybridge/bridge_windows.go)按工作流返回参数，提交前登记任务。应用按账号、登录、AI 来源和配置版本、人格及工作站版本隔离加密回执，会话授权只在内存中有效。重新授权相同进程与工作流可查原编号。查询、定向取消和导出沿用私有回执。仅授权新建时可由项目开发工具验证摘要并写入新 PNG 或 MP4。撤权不等于取消，不自动重提。
  - [新增路径验证](../../internal/workbench/assistant/comfy_windows_test.go)使用本机模拟模型与模拟 ComfyUI，配合实际 ComfyUI CLI 和项目开发工具。两个应用均跑通授权和聊天提交，随后用原任务查询、定向取消未生效的回执、项目 PNG 新建及撤权。覆盖不同账号及 AI 来源隔离、重复登记拒绝、重新打开私有记录。相关 Go 测试与 vet、聊天脚本语法和两项构建计划检查通过。未在本轮验证真实模型决策、真实生成、MP4 导出、连接工作站端到端或桌面点击。保留此前单工具真实队列和 PNG 证据。
  - 下一项 P5 / P7 沿用微信原工作台接入可信私聊的本机工作流及回执，再接工作站各入口。复用现有任务接口，按联系人和 AI 来源隔离。继续处理组件混用、安装和其余业务缺口。正式部署、平台写入、付费调用及发布仍待授权。

- 2026-12-14，P6 · `4290f37e46b091729c5fe95c6cfbaf13afc11dac` 已核对开发分支。`dist/previews/Windows-x64-4290f37e` 同源生成 17 个 ZIP 和安装助手。核对工作站、独立 B 站和抖音、项目开发、ComfyUI 五包摘要及任务入口、组件安装说明。未部署或发布。下一项为独立微信的可信私聊工作流授权和任务管理。

- 2026-12-14，P5 / P7 · 从 `04fca321` 接续。独立微信原生 0.2.24 的原「模型与语音」新增「可信私聊的本机 ComfyUI」。暂停 Agent，按联系人核对工具、端口、进程和工作流指纹。允许新私聊列出参数、提交、查询、定向取消及查看任务记录。按同一联系人的项目新建权限另存 PNG 或 MP4，保存不会自动投递。群聊、后台任务、历史消息与私密引用不授予生成权限。切换登录、AI 配置、授权或后端后复核。应用加密保存授权和回执，撤权不会停止后端已接收的任务。
  - [微信接入](../../internal/admin/desktop_comfy_windows.go)和[定向测试](../../internal/admin/desktop_comfy_windows_test.go)使用合成登录、私聊输入、模拟工作站校验和本机模拟 ComfyUI。使用 `4290f37e` 预览内实际 ComfyUI 0.1.5 与项目开发 0.1.23 两个工具。在独立和连接模式执行参数查看、提交、任务查回与定向取消，后端未取消时保留原回执。检查跨联系人拒绝、旧消息隔离、AI 变更失效、撤权与无项目新建授权禁止导出。连接模式模拟入口实际写出项目 PNG。相关 Go 测试和 vet、JS 语法与原生包成员检查通过。未操作正式登录、发送微信、调用真实模型或核验桌面点击及 MP4。
  - 下一项 P5 / P7 接工作站主聊天、内置 B 站、抖音和微信本人私聊，沿用原 UI 和独立工具协议，分别核对授权、任务归属和项目新建权限。保留工作站原有受管的 ComfyUI 接口。继续补组件、安装及其余业务缺口。正式部署、平台写入、付费调用及发布仍待授权。

- 2026-12-14，P6 · 微信功能提交 `bcfd3d409e8cb3deba7fe1862fdbb6d8f9d7ca6b` 已在开发分支核对。仅重建本轮更新的独立微信原生包 `dist/previews/WeChat-x64-bcfd3d40/App-wechat-0.2.24-Windows-x64-bcfd3d40.zip`，已核对版本、源码提交、程序入口、中文说明和 SHA-256，见同目录 `SHA256SUMS.txt`。配套 ComfyUI 和项目开发工具沿用 `4290f37e`。未替换正式目录或旧整套预览。下一步接工作站四入口，接完后再同源分包。

- 2026-12-14，P5 / P7 · 从 `d2630efd` 接续。工作站在原「项目工具 → 公共工具」增加[独立 ComfyUI 授权](../../internal/station/native_comfy_approval_windows.go)。主聊天、内置 B 站、抖音和微信本人私聊分别确认本机进程、工具清单和允许的工作流。原受管服务保留。独立任务仅向已授权的新请求开放，按主人、入口及会话隔离加密回执。提交和查状态无需打开项目。关闭媒体权限后保留原任务的查询和定向取消。导出须按当前项目新建权限，经摘要核对后保存新文件。停用授权不代替取消任务。
  - [工作站定向测试](../../internal/station/native_comfy_windows_test.go)使用合成身份、本机模拟后端和 `4290f37e` 的 ComfyUI 0.1.5、项目开发 0.1.23 实际程序。四入口均核对工作流、提交、查询、定向取消未生效的回执和项目 PNG。另验无项目时不开放导出、跨入口拒绝、撤权、旧消息和微信群拒绝，微信本人私聊关闭媒体权限后旧任务可查且新提交被拒。独立微信共用加密任务存储后已复测。相关 Go 测试、vet 和静态 JS 语法通过。未实测桌面点击、真实模型决策、真实生成、平台收发或视频导出。此前独立工具真实 CPU 样图证据仍限对应版本。
  - 下一项 P5 / P7 沿用原项目文件授权页，先让独立 B 站和抖音按主人选定的服务及允许的素材类型调用 `media-understanding`。复用已有项目读权限和独立工具输入副本，明确哪些内容发往模型，不给 Agent 改端点或拿密钥。随后接独立微信和工作站四入口，继续补其余工具、组合与安装缺口。付费调用、平台写入、正式部署、Docker 和发布仍待授权。

- 2026-12-14，P6 · 工作站功能提交 `c73daba541ff0e15d978b1eac42e367b0aa477ed` 已推送并核实开发分支。`dist/previews/Windows-x64-c73daba5` 同源生成 17 个 ZIP 和安装助手。已核对工作站、三款工作台、项目开发、ComfyUI 六包 SHA-256、程序中的工作流入口、微信 0.2.24 版本及安装说明。未部署或发布，`main` 为 `09f5cbce`。下一项接独立 B 站和抖音原项目授权页的媒体理解能力，先补主人选定服务和素材类型、项目文件输入、模型返回与覆盖说明。只调用隔离的本机测试服务。

- 2026-12-14，P5 / P7 · 从 `b85149cd` 接续。独立 B 站 0.2.48、抖音 0.2.25 沿用「总览与聊天 → 项目文件」。主人提供项目外的媒体服务 JSON，核对工具、服务主机和模型，按图片分析、WAV 听辨和服务端转写分别授权。更新配置后需要复核。沿用既有独立和连接工作站的工具决策入口，工作台本地执行。媒体服务和聊天模型可能不同，服务可能收费。保留本机 audio.cpp 转写。
  - [媒体调用](../../internal/mediabridge/execute_windows.go)只接受项目内有读取权限的素材，支持多图比较和版本限定，逐份核对摘要并回传素材版本、覆盖范围、截断状态及工具提供的用量。模型不能设置服务 URL 或密钥。只把选定操作的配置和素材副本交给独立 CLI。
  - [两款工作台定向验证](../../internal/workbench/assistant/project_media_windows_test.go)使用合成素材、本机模拟聊天及媒体模型服务、`c73daba5` 预览中真实的项目开发和媒体理解程序。B 站经聊天提交两张图片，核对部分结果与用量。抖音经聊天听辨 WAV，再通过项目入口验证 multipart 转写。验证未授权服务类型、越界路径、错误素材版本、模型指定端点、缺少项目读取及配置变化被拒。Go 测试、vet、聊天 JS 语法及两项分包计划检查通过。未验证真实模型质量、远端服务、工作站连接端到端或桌面点击。
  - 下一项 P5 / P7 将同一 `internal/mediabridge` 接独立微信原「可信私聊的项目文件」，按账号、AI 来源、私聊、素材与服务授权控制。随后接工作站四入口并同源打包。复用已有媒体测试服务和实际工具，仅复测新链路。继续补其余业务、授权和安装缺口，真实付费、平台写入、正式部署、Docker 和 Release 仍待授权。

- 2026-12-14，P6 · `3b3a572d25d952200014d1f56a5d7efedff02509` 已核实开发分支。`dist/previews/Creators-x64-3b3a572d` 只重建 B 站 0.2.48 和抖音 0.2.25 的独立 ZIP，已核对源码提交、版本、媒体理解入口、说明和同目录 `SHA256SUMS.txt`。项目开发 0.1.23 与媒体理解 0.2.6 仍取自 `Windows-x64-c73daba5`。未部署、未发布，下一项按上条接微信原生包，再接工作站四入口。

- 2026-12-14，P5 / P7 · 从 `1cfecff0` 接续。独立微信原生版 0.2.25 在原「可信私聊的项目文件」新增「核对媒体服务」。主人在暂停状态选定联系人和项目，允许读取后按服务地址和模型逐项选择图片分析、音频听辨、服务端转写。提交前提示第三方服务可能计费。本机 audio.cpp 仍可另选。模型只传授权项目内的素材路径及请求参数。切换 AI、配置变化或撤权后原许可失效。
  - `TestDesktopProjectMedia` 复用项目开发 0.1.23 和媒体理解 0.2.6 实包，合成新私聊经独立 AI 工具入口验双图、截断与用量，经模拟工作站连接入口验 WAV 听辨和转写。检查缺读取权限、跨联系人、群聊、旧消息、私密引用、越权服务及配置或 AI 来源变化。定向测试、相关 vet、JS 语法和原生分包检查通过。未用真实账号、真实模型或付费服务，未验桌面点击、真实消息或外发。
  - 下一项将同一媒体授权接到工作站的本机、B 站、抖音和微信四个入口，复用模拟服务，随后刷新同源分包。旧版 `wechat/model_request` 仍由宿主管理。正式部署、平台写入、付费调用、Docker 和 Release 仍单列。

- 2026-12-14，P6 · 已核实独立微信功能提交 `53731df06fb4f47272e4b081880c011f0713cee2`。`dist/previews/WeChat-x64-53731df0` 生成原生 0.2.25 单包，核对源码提交、版本、媒体入口、使用说明和 SHA-256。原先 `c73daba5` 整套预览未变。

- 2026-12-14，P5 / P7 · 工作站原工具管理页的「媒体理解」增加按入口核对服务、模型和用途。主聊天、内置 B 站、抖音和微信本人私聊分别绑定项目读取权限和媒体服务配置，独立批准或停用。配置须在家目录及微信项目目录外。旧消息、群聊、私密引用和跨账号目录不继承微信媒体权限。旧宿主媒体设置和独立工作台授权各自保留。
  - `TestStationMedia` 和 `TestStationWechatMedia` 经管理接口授权，调用 0.2.6 媒体理解和本机模拟服务。主聊天、微信验双图，B 站验听辨，抖音验转写，四个入口均验未批准的用途被拒。撤销主聊天后旧回合复核失败，另外两个创作者入口仍可执行。工作站 vet、管理页 JS 语法通过。未使用真实模型、登录账号或付费服务，未验界面点击与平台收发。
  - 接续目标为同源 Windows 预览和独立工作台的 `station-speech` 本机语音服务，沿用原 UI，保留 audio.cpp 选项。真实平台写入、付费、正式部署、Docker 和 Release 仍待另行授权。

- 2026-12-14，P6 · 工作站媒体功能提交 `600e082269ab049a9f54d616265d5d80b297abb1` 已推送并核实开发分支。`dist/previews/Windows-x64-600e0822` 同源生成 17 个 ZIP 和安装助手，已核对兼容表来源、工作站、三个工作台、项目开发、媒体理解六包校验值、四个程序的媒体入口及安装说明。未覆盖正式运行目录。同步更正工具表内 OBS 和 YuE 的预览版本。下一项按当前进度接本机语音服务。

- 2026-12-14，P5 / P7 · 从 `95e613fe` 继续。独立 B 站 0.2.49、抖音 0.2.26 原「总览与聊天 → 项目文件」接入 `station-speech` 0.1.3。主人核对登记文件、程序和资源后按声线批准。只需新建文件权限。AI 仅取得所选声线编号、语言与语速范围，可指定文本、语种、语速、等待时间和 WAV 相对路径。合成与另存分别回传任务号，不覆盖或自动发送。保留 audio.cpp 和两种 AI 来源。连接模式需要同步更新支持新工具名的工作站。
  - CLI 与工作台复用 `internal/voiceregistry` 的登记文件校验。`TestProjectRegisteredVoiceChat` 使用 `600e0822` 的两个实包、合成声线和模拟模型与推理，经两个独立聊天入口生成并另存 16 kHz WAV。检查缺少新建权、资源重叠、未选声线、语速越界和路径越界。重编 CLI 的模拟合成、查询和取消，以及相关 vet、聊天 JS 和两项包计划通过。未测实际声线、连接模式端到端、界面点击或平台发送。下一项复用 `internal/voicebridge` 接独立微信原项目授权面板，随后接工作站。

- 2026-12-14，P6 · 开发分支已核实 `8670b141d64d68d51f07cd1b3612fc8127b6bc7f`。`dist/previews/Creators-x64-8670b141` 为 B 站 0.2.49 和抖音 0.2.26 的单包与校验表，核对版本、来源、登记声线入口及说明。项目开发 0.1.23 和本机语音 0.1.3 可沿用 `600e0822` 的 ZIP。

- 2026-12-14，P5 / P7 · 独立微信原生 0.2.26 在「可信私聊的项目文件」接入「核对登记声线」。主人按联系人、AI 来源和项目选择允许的声线。需工作区文件权限及项目新建权限。只允许新私聊请求，不使用群聊、其他联系人、旧消息、私密引用或后台任务。成品在项目中另存，未增加自动投递。
  - `TestDesktopProjectVoice` 经独立 AI 和模拟工作站的私聊工具入口调用实际工具，用模拟推理输出 WAV 和任务回执。未批准声线、权限不足与不适用消息被拒，切换 AI 后旧授权失效。相关 vet、管理页 JS 和原生包计划通过。未访问微信真实登录、真实声线或外部服务，未验桌面点击。下一项接工作站四入口并同步工作站端的创作者工具白名单和同源分包。

- 2026-12-14，P6 · `896d405f835667f5e7b55a0213fb491d3c362fa7` 微信功能提交已核实远端。`dist/previews/WeChat-x64-896d405f` 的原生 0.2.26 包已核对来源、入口、说明和 SHA-256。

- 2026-12-14，P5 / P7 · 工作站在原「本机语音」工具页按主聊天、B 站、抖音、微信本人私聊分别核对并批准 GPT-SoVITS 登记声线。需相应入口有项目新建文件权限，微信须另有本人私聊的项目写入权限。批准后只用于新请求。成品只另存到该入口的项目，保留项目写入记录和本机语音任务号。独立工作台使用自己的语音授权，连接模式下工作站只转发模型决策。
  - `TestStationRegisteredVoice` 和 `TestStationWechatRegisteredVoice` 经管理接口批准，实际调用项目开发 0.1.23 和本机语音 0.1.3。模拟推理在四个入口均成功另存合成 WAV，未选声线被拒，撤销主聊天不影响两款创作者工具。微信授权前的旧消息与群聊不列出工具。工作站 vet 与 JS 语法通过。未使用真实声线、真实账号或付费服务，未验桌面点击、跨进程连接模式端到端与平台投递。
  - 下一项按 `station-speech`、`project-development` 和应用的兼容关系刷新 17 包，再接独立创作者工作台的 RVC 项目素材换声和分离。沿用现有 UI，使用合成素材和模拟推理。平台写入、付费、正式部署、Docker、Release 仍单列。

- 2026-12-14，P6 · `8a556e82c5f383d45564eab03ffc14bb220bd1aa` 已推送并核实开发分支。`dist/previews/Windows-x64-8a556e82` 共 17 个同源 ZIP，含安装助手和中文说明。已核对清单来源、工作站和三个应用的登记声线入口、三款应用版本，以及这四包和本机语音、项目开发的 SHA-256。未部署、未发布。下一项接 RVC，先做创作者项目授权、素材和声线核对及另存。

- 2026-12-14，P5 / P7 · 从 `298aaed0` 继续。独立 B 站 0.2.50 和抖音 0.2.27 原「总览与聊天 → 项目文件」增加 RVC。复用 CLI 的配置与声线版本计算，按资源核对程序、模型和索引。只开放已选声线和分离模型，需项目读取与新建权限。支持半音、索引、重采样、响度、保护、设备、推理参数与超时。每轨独立写入、核对摘要，保留任务号。部分成功列出待核对的文件与剩余轨名。指定 `tracks` 补存时会重新分离。
  - `TestProjectRVCChat` 使用 `8a556e82` 的项目开发和 RVC 实包，B 站在模拟聊天中降两个半音换声，抖音分离出两条 WAV。模拟同名冲突保留旧文件，确认部分回执并单轨补存。已验缺少权限、未选声线和用途拒绝。独立 CLI 模拟推理、相关 vet、聊天 JS 和两项单包检查通过。未使用真实声线、真实平台或付费服务，未测桌面点击和跨进程工作站连接。
  - 下一项接独立微信和工作站四入口。保留每条轨道独立的写入任务号，不能对不同文件复用相同的上传编号。正式部署、平台写入、付费、Docker 和 Release 仍单列。

- 2026-12-14，P6 · `2446e8404d22232fcba95ccbfa0a0d2e5d957df8` 已核实开发分支。`dist/previews/Creators-x64-2446e840` 的 B 站 0.2.50、抖音 0.2.27 已核对程序入口、版本、说明和 SHA-256。沿用 `8a556e82` 项目开发 0.1.23 和 RVC 0.1.3。

- 2026-12-14，P5 / P7 · 独立微信原生 0.2.27 在「可信私聊的项目文件」按联系人、项目读写和 AI 来源批准 RVC 声线或分离模型。每条轨道使用自己的任务号。`TestDesktopProjectRVC` 使用合成消息和实际工具，独立 AI 路径换声、模拟连接路径分离双轨，覆盖未授权资源、消息来源、权限和 AI 切换。共用用例的登记声线回归、相关 vet、JS 和分包检查已过。未测真实推理、真实平台、界面点击。下一项接工作站四入口，随后同源分包。

- 2026-12-14，P6 · 独立微信功能提交 `a91e8f4a0990c2cd2ad73a104c1a5cef3a817b51` 已推送核实。`dist/previews/WeChat-x64-a91e8f4a` 的原生 0.2.27 包已核对来源、版本、程序入口、说明与校验值。

- 2026-12-14，P5 / P7 · 工作站原工具管理页增加 RVC 换声与人声分离。主聊天、B 站、抖音、微信本人私聊按入口核对配置和资源，项目须允许读取和新建，微信另核对会话写入范围。新请求才可使用，成品按轨另存，不自动发送。
  - `TestStationRVC` 和 `TestStationWechatRVC` 经管理接口按入口批准。使用实际工具、合成音频与模拟推理。主聊天、抖音和微信分别保存两轨，B 站换声，未批准用途被拒。主聊天撤权后旧回合复核失败，两个创作者入口继续可用。工作站 vet、JS 语法与差异检查通过。真实推理质量、桌面点击、跨进程工作站连接和平台收发仍待验。
  - 下一项同源 Windows 预览，随后在原工作台接入 YuE 本机音乐生成。继续优先实现功能，未授权的付费、平台写入、部署、Docker 与 Release 单列。

- 2026-12-14，P6 · `6a18b48721ee20da145ca6340b1925ae3811a19b` 已推送并核实开发分支。`dist/previews/Windows-x64-6a18b487` 同源构建 17 个 ZIP 和安装助手，已核对清单来源、工作站与三款应用的 RVC 入口、版本和说明，以及四包和 RVC、项目开发六包的 SHA-256。未部署、未发布。下一项接独立工作台 YuE，优先可操作的本机生成与任务管理。

- 2026-12-14，P7 · 独立 B 站 0.2.51、抖音和微信 0.2.28 沿用原 ComfyUI 授权和任务记录，可切换至独立 YuE 0.1.4。无需安装公共 ComfyUI 工具，需准备本机 YuE2 后端。原创与翻唱分开勾选，翻唱须有同一项目读取权限，预检不提交，提交会上传指定 PCM16 WAV 到本机。导出须有项目新建权限。模拟 AI、微信会话和本机服务，真实运行工具，B 站原创、抖音翻唱，两者预检、提交、查询、取消请求、FLAC 另存均通过。微信独立 AI 原创未授权导出被拒，连接模式翻唱导出通过，其他联系人无法查任务。已做相关 Go 测试、vet、脚本语法和应用构建清单检查。未调用真实模型、微信或外部平台。下一步接工作站四入口。

- 2026-12-14，P7 · 独立应用提交 `633a69da0b5593345c4e28c954652936da005c33` 已推送并核实。工作站工具管理已为 YuE 0.1.4 单列授权，在主聊天、B 站、抖音与微信本人私聊分别启用。沿用本机进程和模板核对、本人会话、媒体权限和项目范围。工作站在独立 YuE 任务记录中保存回执，不覆盖图片视频授权。定向测试中主聊天、B 站原创，抖音、微信翻唱，四入口均提交、查询并在各自项目另存 FLAC。前三者另验撤权。真实执行工具和解码，使用模拟服务和合成素材，无真实微信收发。已做 vet 与原界面脚本语法检查，下一步同源构建。

- 2026-12-14，P6 · `6d4480b70d0296dcd582117d06e4be821d76e826` 已推送并核实开发分支。`dist/previews/Windows-x64-6d4480b7` 同源构建 17 个 ZIP 和安装助手，已核对版本、清单来源、四个程序的 YuE 入口与安装说明，以及四包、YuE 和项目开发六包的 SHA-256。未部署、未发布。下批优先接通已登记外部工具，沿用原工作台界面。

- 2026-12-14，P5、P7 · 独立 B 站 0.2.52 和抖音 0.2.29 在原联网窗口增加「已登记的外部工具」。本地核对登记文件后逐项勾选，按用户选择逐页获取 HTTP MCP 目录。会话按账号、登录、AI 来源和项目隔离，模型只获得获准的条目和业务文本。任务记录由应用加密，能按任务号查询或请求取消。用 6d4480b7 的实际 external-tools 包、模拟模型及回环服务跑通 B 站 HTTP、Job 提交、取消回执和查询，抖音 MCP 翻页与第二页工具调用，拒绝重提同一请求、未授权工具和变更后的登记文件。Go 定向测试、vet、聊天脚本语法和两款应用版本检查通过。未连接真实外部服务或平台。下一步接独立微信与工作站。

- 2026-12-14，P5、P7 · 独立创作者工作台 `88feaef7704f9021269c5da7cad2d484467d7242` 已推送并核实。独立微信 0.2.29 在原「模型与语音」新增可信私聊外部工具权限，按联系人核对登记文件、选择工具与撤销。实际独立 external-tools 0.6.4 包在模拟私聊、回环服务下通过两种 AI 来源的 HTTP 调用，群聊、其他联系人、旧消息、私聊引用、切换 AI 和撤权均已定向检查。微信端 MCP 与异步任务复用公共执行逻辑，未单独实测。Go 定向测试、vet 与 JS 语法通过。未动正式登录或平台数据。

- 2026-12-14，P5、P7 · 独立微信 `91f4d432d16ab0b9c53fdd0bdb306c7f7d720bf6` 已推送并核实。工作站工具管理为独立 external-tools 0.6.4 增加按入口核对登记、HTTP MCP 目录翻页、逐项勾选和撤销。与原受管外部连接分开，按当前主人、调用入口及会话隔离工具和任务。主聊天、B 站、抖音和微信本人私聊均实际运行独立包并收到本机模拟 HTTP 服务结果，已验主聊天撤权和微信群聊不可用。JS 语法、Go 定向测试及 vet 通过。工作站的 MCP 与 Job 复用相同执行逻辑，未在每个入口重复验证，未用真实模型或平台。下一项同源打包并推进只读 OBS。

- 2026-12-14，P6 · `cc5a2a8aec239dd56e7a30f39a753145dc117b7d` 已推送并核实开发分支。`dist/previews/Windows-x64-cc5a2a8a` 同源构建 17 个独立 ZIP 和安装助手，已核对版本、清单来源、工作站与三款工作台的登记工具入口、安装说明，以及上述四包和 external-tools 共五包的 SHA-256。保留已验证的 RVC、YuE 和其他工具。未部署、未发布。

- 2026-12-14，P5、P7 · 工作站工具管理和独立创作者的原「角色及设置」接入 [OBS 独立预览](../../internal/obslaunch/launch_windows.go)。主人确认工具来源后复核清单和程序摘要，窗口首次建立有效会话才返回启动回执。各窗口复用原只读面板，分别显示端口、清除密码和画面，不接入 Agent。保留工具双击和工作站原受管预览。
  - 用实际包验证发现、来源变更拒绝、会话失效拒绝及启动目标，启动函数用替身。两个独立 Tool.exe 分别运行 `--serve`，无头 Edge 用不同模拟端口、密码和帧核对停止隔离及刷新、读状态。相关 Go 测试、vet、四份 JS 语法和两项工作台构建测试通过。未人工点击桌面启动、未连接实际 OBS，未开播。

- 2026-12-14，P6 · `3fab233bb348ce6988dc8bf856e05c0028cb6eb9` 已推送并核实开发分支。`dist/previews/Windows-x64-3fab233b` 同源构建 17 个独立 ZIP 和安装助手。核对清单版本、三个宿主的入口、安装说明及工作站、B 站、抖音、OBS 四包校验值。未部署、未发布。

- 2026-12-14，P7 · 1.9c 的旧回执部分。将 [B 站历史合并](../../internal/workbench/bilicoord/history_windows.go) 和 [抖音旧记录读取](../../internal/workbench/douyincoord/legacy.go) 移入工作台共享库，复用 [只读快照](../../internal/workbench/creatorledger/snapshot.go)。抖音核对旧点赞和未匹配通知不再执行建表、升级或旧任务清理。原授权与任务凭证继续由工作站核对。
  - 旧版工作站 B 站「角色及设置 → 管理账号与授权 → 本机互动记录」先列出本次将补齐几条评论，其中几条结果待核对。确认时检查账号、主人会话、实际变更和目标账本版本。未确认不合并，已有状态、草稿、登录和旧任务不随记录同步。基础包没有内置 B 站账号页，单独使用独立工作台无需迁移。
  - `scripts/test_bilibili_coordination.py` 在隔离工作站和独立工作台进程验证模拟迁移、草稿保留、过期确认和重复提交拦截。提取共用只读快照后，仅复测 B 站和抖音相应 Go 用例。相关 vet、JS 语法检查通过。没有使用真实账号或外发，未验用户旧库。

- 2026-12-14，P7 · 1.9c。独立 B 站 0.2.54、抖音 0.2.31 在原[账号页](../../internal/stationui/static/creator-workbench-account.js)显示待核对的点赞或取消、回复、删除。B 站用「核对互动记录」，抖音用「查看待核对记录」。仅返回作品、目标和操作类型，定位时重新核对当前登录和待核对状态，从原作品评论页读取缓存并展开楼层。抖音限授权且已同步的作品，提示目录不完整及未读出记录。弹幕单独标明。
  - `scripts/test_bilibili_delivery.py` 验证重启后定位楼中楼，`scripts/test_douyin_interaction.py` 验证历史合并后定位主评论。均用测试平台和无头 Edge，核对焦点和平台调用日志。相关 Go 用例、vet、JS 语法及两个构建用例通过。未验证真实平台结果，未自动重发或认定成功。

- 2026-12-14，P6 · `604a8dff40c713c64e2fd6bc172ec1d459d78e22` 已推送并核实开发分支。`dist/previews/Windows-x64-604a8dff` 同源构建 17 个独立 ZIP 和安装助手，已核对三包版本、界面资源、安装说明及工作站、B 站、抖音校验值。含 5ff88289 的旧账本改动。未部署、未发布。

- 2026-12-14，P7 · 1.9c。工作站兼容端的创作者回合账本已迁至 `internal/workbench/creatorledger`。保留原数据库位置、表结构、记录编号算法和原账号权限。兼容端 B 站和抖音「执行回合」可按天翻页，默认每页 200 条，按开始时间倒序和回合编号续读。筛选作用于当前页，轮询留在选中页。原生工作台仍按自己的方式加载回合。
  - `TestListSameSecondAndScopedAnchor` 覆盖同秒 202 条记录、隐藏翻页锚点、跨日期和账号拒绝。回合归集、手动优先、关键词、取消、旧清理任务退役、重试耗尽与历史回执等定向 Go 测试、vet 和 JS 语法通过。未人工操作工作站翻页，未使用真实旧库或平台。执行调度仍在工作站，1.9c 未全部完成。

- 2026-12-14，P6 · `a993888bb4e9b156160c3407d9d4fdfa1b2b8729` 已推送并核实开发分支。最新 `dist/previews/Windows-x64-a993888b` 含 17 个独立 ZIP 和安装助手，核对清单来源、工作站回合分页资源、待核对入口和安装说明，以及工作站、B 站与抖音三包的版本与 SHA-256。保留旧目录和正式安装，未发布。

- 2026-12-14，P7 · 1.9c。工作站兼容端的 B 站、抖音复用回合轮询、按账号锁定和重启接续。上次执行中断时保留动作状态、作业编号和下次允许检查的时间。普通失败、已有任务推进、平台退避和弹幕写入间隔分别处理。原「执行回合」详情显示下次检查时间及连续失败次数。
  - B 站在生成草稿前先查共享回执，保留提交时的账号锁和复核。抖音缺少通知时保留待核对的回复作业。取消时已关联作业又未收到明确回执的回复记为待核对，避免误报为未提交。
  - `TestSchedulerRecovery` 用子进程和同一临时 SQLite 账本验证互斥，用预置执行中记录模拟中断、重开账本验证退避和在途取消。`TestReceiptBeforeDraft`、`TestExistingJobSurvivesMissingNotice` 等定向用例、vet 与 JS 语法通过。未用真实平台或用户旧数据，未人工操作正式窗口。原生工作台保留自身队列，无权直接接管工作站旧任务。

- 2026-12-14，P7 · 1.9c。回合调度 `3f7a48b0` 已推送并核实。工作站反复读取相同抖音本人作品时，按授权、账号、页、作品内容和有序图文指纹复用临时编号。每次重新观察更新有效期，容量仍为 1000 条，超过 20 分钟未更新则失效。不保留封面、原图或实况签名地址。独立抖音 0.2.32 在原「作品与发布」保留单页读取，增加「同步剩余作品」及「本页后暂停」，接续每页已保存的目录，遇到读取错误停止。账号变更时舍弃过时结果。
  - 通过合成满索引、签名更新和图片变化、分页、换授权与过期、桌面作品与预览、工作站本人作品与图文等针对性 Go 用例及相关包 vet。通过前端语法与 Node 模拟按页暂停、继续、完成与换号。不代表真实抖音读取或桌面点击验收。

- 2026-12-14，P6 · 开发分支功能提交 `72e24caf29059e8044d04373afee625e3aafe380` 已核对远端。`dist/previews/Windows-x64-72e24caf` 内有 17 个独立 ZIP 和安装助手。核对来源、工作站回合下次检查时间和抖音索引、独立抖音连续同步和暂停入口、工作站与 B 站和抖音三包的版本和 SHA-256。未替换正式运行版本，未发布 Release。

- 2026-12-14，P7 · 1.9c。B 站工作站与独立端共用请求、响应大小检查、数字精度保留、错误码、限流时间解析和互动回执校验。评论回复需要新回复编号，返回的作品、账号、根评论、父评论及编号别名须一致。点赞、删除、回拉黑和弹幕核对接口返回的相应字段。空回复、响应残缺或目标矛盾不会作为成功，保留待核对状态。兼容端更新了原先用空数据代替成功回复的测试样例。
  - `TestReplyEvidence`、`TestLiveTargetAndReceipts`、`TestBiliWorkbenchUncertainLikeNeverReplays` 等通过，含重开工作站用同一请求编号读取无编号回执且没有第二次提交。相关工作站、独立 B 站及共享包的回复、清理、弹幕、限流等定向 Go 用例和 vet 通过。仅合成平台，无真实读写。

- 2026-12-14，P7 · 4.1。开发分支 `dca745fc` 已核对远端。独立 B 站沿用[空间清理设置](../../internal/stationui/static/creator-workbench-cleanup.js)，列出未获明确回执的删除或拉黑、已受理但尚未复核移除的记录。默认只读取本机，点「联网核对」复核当前登录后查询本人作品原楼层或本人主动拉黑关系。观察和备注随本机账号加密保存，按原记录及当前登录核验更新。不会修改原操作状态、解除防重或重启清理任务。
  - `TestCleanupPendingReview` 模拟删除时丢失回执、原评论仍在、原楼层不可见、本人主动拉黑、旧凭证及旧登录被拒绝。核对未增加平台写入。定向 Go 用例、独立端 vet 和页面脚本语法通过。无头 Edge 模拟接口验证打开、核对、备注、登录变化后清除窗口。未连接真实平台。

- 2026-12-14，P6 · 开发分支 `9bd53d2e7618c6806357829b7614a0fb309b70f5` 已推送并核实。`dist/previews/Windows-x64-9bd53d2e` 有 17 个 ZIP 和安装助手。核对工作站与独立 B 站共用提交代码、B 站清理核对入口和随包说明，核对来源、工作站、B 站和抖音包的版本及 SHA-256。未覆盖正式安装或发布 Release。

- 2026-12-14，P7 · 4.1。独立抖音 0.2.33 在原「账号与授权 → 本机互动记录 → 查看待核对记录」增加[逐条核对](../../internal/workbench/douyindesktop/receipt_review_windows.go)。默认只读本地。明确点击后确认本人作品、原评论或楼层，再查点赞标记和本人的直接回复。区分未提供点赞标记、未点赞和已点赞。楼中楼可按返回位置继续核对。不读取通知，不自动重发，不改变防重和提交回执。备注和观察按账号、作品与原回执分开加密保存。
  - 定向 Go 用例和 vet、页面语法通过。`TestDirectReplyAndMissingLikeFlag` 与 `TestPendingReviewObservationAndNote` 覆盖点赞标记缺失、楼层直接父级、本人回复其他人、续查、旧版本拒绝、撤权及不改共享回执。无头 Edge 模拟账号页查看、核对、续查及保留输入后保存备注。未使用真实登录或联网读取真实平台。

- 2026-12-14，P7 · 1.9c。抖音改动 `437027b7` 已推送并核对远端。工作站 B 站评论自动扫描从内存改用现有 SQLite 回合账本，账号和互动设置版本须匹配。先查最新作品，再轮询较早作品，每次完成一项后更新位置，同页顺序变化会按待查作品编号重新定位。平台暂停时保留上次位置。手动全量同步不改自动进度。执行回合页显示保存时间和下次起点。
  - `TestBiliScanResumes` 覆盖临时库关闭后重开、另一个账号、最新作品插入、限流后继续、手动同步及关闭设置。工作站相关定向 Go 用例、vet 和页面脚本语法通过。仅按合成作品和平台验证。跨页变动、真实登录与平台覆盖未验，进度位置不能证明全部评论已同步。

- 2026-12-14，P6 · 开发分支功能提交 `99b2bc769847ae86616a40957063c75ba77ac38e` 已核对远端。`dist/previews/Windows-x64-99b2bc76` 含 17 个 ZIP 和安装助手。核对清单来源、工作站自动扫描存储和进度入口、独立抖音逐条核对与续查入口及随包说明，核对工作站、B 站与抖音包的版本和 SHA-256。未部署、未发布。

- 2026-12-14，P7 · 1.9c、4.1。两端按主评论分页总数、楼层总数、所属作品、作者一致性和编号去重验证整批结果。单个楼层关闭不视为整部作品关闭。独立 B 站「刷新回复」在核对账号后读取所选楼层，更新该楼层和本机图片链接，保留整部作品和其他楼层的同步时间。合成请求覆盖提前结束后工作站仍读出上次 SQLite 列表、楼层不完整与错作品、第三方回复和人工选择、独立端单楼刷新未重拉主列表及失败保留。相关 Go 定向测试、vet、原界面 JS 语法通过。未访问真实账号，未做实机界面确认。

- 2026-12-14，P6 · 功能提交 `b92ac2d14134fafce4c077677091a351bdae2842` 已核对开发分支远端。`dist/previews/Windows-x64-b92ac2d1` 含 17 个 ZIP 和安装助手。已核对清单来源、工作站与 B 站的评论读取及回复筛选、单楼刷新入口和 B 站随包说明，以及工作站、B 站、抖音包的版本和 SHA-256。未部署、未发布。

- 2026-12-14，P7 · 1.9c、4.1。独立 B 站在原「作品与发布」增加「暂停同步」「继续同步作品」「从头刷新」。每页完成后保存加密进度。按登录版本、原作品列表版本和本页续读标记校验，全部读完才替换列表。自动任务仍需获得完整列表。合成 51 个作品验证首 50 个暂存、重开本机读取原列表、平台总数变化时拒绝合并、续读末页和过期请求拒绝。已验归属错配、动态外层作者、互动和清理等定向测试，相关 Go vet 及 JS 语法通过。未做真实平台同步、实际窗口点击或平台写入。

- 2026-12-14，P6 · 已核对开发分支功能提交 `5261bf5822b0f2d3b9c217748f413590e9e5efdc`。`dist/previews/Windows-x64-5261bf58` 内 17 个独立 ZIP 和安装助手已生成。核对清单来源、两端共用的视频归属和分页处理、B 站 0.2.57 暂停与续读入口、随包说明及工作站、B 站和抖音包版本和 SHA-256。未部署、未发布。

- 2026-12-14，P7 · 4.1、4.5。普通启动使用 Windows 会话内的命名事件。首次加载以短暂标题标记识别经认证的 Edge 窗口，标记独立于登录令牌。窗口关闭后释放事件。隔离 Windows 桌面与临时用户目录中分别启动 B 站、抖音、微信离线版，最小化再启动，确认第二进程退出、原进程继续、窗口句柄未变且已恢复，关闭后原进程正常退出。相关 Go 测试及 vet、JS 语法通过。工作站原应用页新增「切到独立窗口」，已验缺少 CSRF 和无窗口的拒绝路径。未实点工作站切换按钮，未使用正式微信原生登录。窗口单实例与跨宿主平台执行权分别验收。

- 2026-12-14，P6 · 已核对开发分支功能提交 `4af91d2652420fe6f83a97d49b6e63aa7cab3b5a`。`dist/previews/Windows-x64-4af91d26` 含 17 个独立 ZIP 和安装助手。核对清单来源、工作站切换入口、三款单实例入口及说明、四个包的版本和 SHA-256。微信实窗测试用离线构建，原生包仅核对打包内容。未部署、未发布。

- 2026-12-14，P7 · 4.1、4.5 及目标 03。工作站原生微信在登录后、消费队列前取得账号锁，定时任务和自动回复随进程停止，发送及相关操作在请求时核对身份并持锁到响应关闭。保留连接自己的显式计划。微信 UI 沿用原控制区，账号占用及身份不明时可核对后重新启动。合成登录覆盖跨槽位互斥、换号阻断、接管后新队列、原端重启、双账号暂停恢复及搬迁。搬迁用例暴露读路径仍固定旧目录，已同步修复当前任务、回执、投递查询和用例。启动与单次发送并发时，工作站先完成本端执行权登记或等已接收的操作结束。已验合成群操作、跨会话转发及附件路径，修正附件用例的本机会话登录及合成群历史授权。已做相关 Go 测试与 vet、前端语法及组件清单检查。没有登录真实账号或对外发送。跨设备、跨 Windows 用户、未升级程序及真实双端收发另验。

- 2026-12-14，P6 · 已核对开发分支功能提交 `ce27194514e2e8e92e24d614a81e549fc2f329da`。`dist/previews/Windows-x64-ce271945` 内有 17 个独立 ZIP 和安装助手。清单来源、工作站与三款工作台版本及 SHA-256 已核对。工作站服务与微信 0.2.31 可执行文件含同一套登录锁和交接实现。未以真实登录运行这套包，未部署、未发布。

- 2026-12-14，P7 · 1.9c、4.1、4.5 及目标 03。工作站微信连接的「投递记录」新增本端交接历史。按队列最后保存时间排序，批次由服务端识别，客户端只持不透明编号。无原生服务且当前队列为空仍可从本机历史识别连接。合成账号已验登录保护、历史与当前队列分离、两个批次分页、其他账号排除、只读和无工作进程。隔离 Edge 载入现有面板及样式，使用模拟接口验证两种入口、切换、翻页、清空旧行和历史行无写入按钮。账号接管迁入微信适配器后复测账号互斥、身份变化拦截及工作进程创建前的单次操作。相关 Go 测试、vet、JS 语法检查通过。未访问真实微信，未部署或发布。独立微信原有历史界面保持不变，未合并其他安装目录的队列。

- 2026-12-14，P6 · 开发分支功能提交 `196e9057ca45e98044cb1f8d3a5b6c04b4889644` 的 Windows 预览位于 `dist/previews/Windows-x64-196e9057`。已核对 17 个独立 ZIP 与安装助手、源码标识、工作站和三款工作台的版本及 SHA-256。工作站服务包含微信交接历史入口、界面文案及账号执行模块。独立微信仍为 0.2.31。未部署或发布。

- 2026-12-14，P7 · 1.9c、4.1 和目标 04。工作站 `biliWorkbench.write`、独立端 `Library.Submit` 及清理执行端共用评论操作参数与回执核对。校验平台返回的评论区类型。工作站识别到已有点赞或已取消时只同步观察结果，删除返回 12006 或 12022 时保留本次操作结果，不写本次成功删除记录。旧版 `already_deleted` 回执按目标已消失显示，未改写历史账本。Go 定向测试覆盖楼中楼、动态、超长编号、冲突回执、重复请求、旧操作重读和清理授权。相关 vet、三份 JS 语法及组件清单通过。Node 加载原界面的处理函数，以合成回执核对点赞数字、待核对状态与删除提示。未接真实平台，未验真实可见性，未部署或发布。

- 2026-12-14，P6 · 开发分支功能提交 `79bd0fb1472abc36b967b9d30b1cb885142933c1` 对应 `dist/previews/Windows-x64-79bd0fb1`。共 17 个独立 ZIP 和安装助手，核对清单来源、工作站与三款应用的版本和 SHA-256。工作站及 B 站 0.2.59 可执行文件均含共用评论表单、回执检查与删除状态文案。本批未部署、未发布。

- 2026-12-14，P7 · 1.9c、4.1、目标 04。B 站 0.2.60 与工作站共用分页校验。合成 21 条回复核对第二页缺少数据、计数变化、重复编号和作者缺失均未占用请求。恢复后同文跳过，不同内容使用新请求，回放只产生一次模拟提交。独立端沿用原编辑框和确认窗，手动单条可回复其他参与者，确认对象错配、单行批量冒用和原评论变化均未发送。跨程序已有受理、在队列或待核对记录仍拦截。已通过相关 Go 测试、vet、两份 JS 语法和 B 站分包单测。本批未重跑浏览器和全仓用例，未向真实平台发送请求。

- 2026-12-14，P6 · 功能提交 `6c61c887a2f89c9a8d885cda5046a5b164681722` 对应 `dist/previews/Windows-x64-6c61c887`。17 个独立 ZIP 和安装助手已构建。清单来源与提交一致，工作站与三款应用的版本和 SHA-256 已核对。工作站与 B 站 0.2.60 可执行文件含共用完整楼层核对，独立端包含单条指定回复确认文案和同文去重提示。未部署、未发布。

- 2026-12-14，P7 · 1.9c、4.1、目标 03 和 04。B 站 0.2.61 独立工作台沿用原页面新增「我的动态」。本机列表按账号保存续读位置，只有点刷新、继续读取时访问平台。同步详情和评论各自复核本人动态。动态正文与多图独立存储，图片请求不附带账号凭据。评论使用外层动态实际评论区编号及类型。手动编辑和独立 AI 文字建议沿用原草稿流程，按账号、动态和评论保存，不开放动态外发。
  - 隔离 Windows 进程和 Edge 使用合成账号、平台与模型。已验超过 JS 安全整数的动态编号、类型 17、内嵌视频不串区、正文和主子评论进入模拟请求、图片翻页、重启离线读取和草稿恢复、续读失败保留、续读成功与换号隔离。相关 Go 测试、vet、三份 JS 语法和 B 站分包单测通过。动态正文经工作站连接的加密传输已验封包读回，未实测工作站生成动态建议。未访问真实平台、调用付费模型或部署。

- 2026-12-14，P6 · 功能提交 `1e7ca63a4cbeae9d3f0f1e7d123db4c4335b03bf` 对应 `dist/previews/Windows-x64-1e7ca63a`。已生成 17 个独立 ZIP 与安装助手，核对清单来源、工作站与三款应用版本及 SHA-256。B 站 0.2.61 程序包含动态续读、配图处理和草稿正文传递。隔离窗口使用同一批源码及模拟平台构建，未登录正式账号、部署或发布。

- 2026-12-14，P7 · 1.9c、4.1、目标 03 和 04。B 站 0.2.62 的动态确认内容绑定外层评论区、账号、草稿、原评论与快照。工作站和独立端共用按账号互斥和 `dynamic-` 前缀的作品编号。独立工作台只接单条操作，视频自动互动保持原路径。
  - [隔离窗口](../../scripts/test_bilibili_dynamics.py)使用 Edge、本机模拟模型和合成平台。已验动态楼中楼图片显示、确认识别并带入草稿、返回修改不提交、指定子评论回复、点赞与取消、回执丢失后只读查询不重发。Go 定向验证覆盖跨端账号锁、旧记录导入、重复拦截以及[只读聊天工具](../../internal/workbench/bilidesktop/chat_windows_test.go)分页、换号、无平台访问与不返回图片地址。未跑新增动态工具的双来源模型调用。
  - 首轮宽筛选带出微信撤回、分享模拟失败。按原生登录核验契约补齐合成账号详情与 executionScope，两项定向复测通过。未改微信正式逻辑。相关 Go 测试、vet、四份 JS 语法和 B 站分包单测通过。未跑全仓测试，未登录真实平台或真实外发。

- 2026-12-14，P6 · `dist/previews/Windows-x64-604347ef` 来源为开发分支功能提交 `604347ef76aa458074485a2d1f8012fa0ad72350`。已生成 17 个独立 ZIP 与安装助手，清单版本、工作站和三款应用的 SHA-256 已核对。独立 B 站 0.2.62 程序包含动态评论区复核、执行回合定位和两个动态读取工具。桌面流程使用同批源码隔离构建和合成平台，未部署或发布。

- 2026-12-14，P7 · 1.9c、4.1。B 站登录、状态、作品、弹幕、回复和清理入口复用 `biliplatform/account.go`，核对本机 UID、凭据账号字段与平台 UID，冲突时不覆盖原登录。工作站已验证的旧记录可恢复离线浏览。原账号页区分本机保存和联网核验。修正 `creator-workbench.js` 批量互动控件引用循环内变量导致作品页打不开的问题。定向 Go 测试覆盖扫码、换号、旧登录、跨账号拒绝、本机浏览、互动与清理。Edge 拦截全部请求，原页面从合成 UID 42 切到 77，确认进入账号页仅查本机，显式核验后带新 UID 读取同一作品并切换评论。相关 vet、两份脚本语法和分包版本用例通过。未访问真实账号，跨设备及真实平台结果待验。

- 2026-12-14，P6 · `dist/previews/Windows-x64-73831147` 来源为开发分支功能提交 `73831147b5dd64be5079205400ea222ed9192000`。生成 17 个独立 ZIP 与安装助手。已核对清单版本、工作站和三款应用的 SHA-256，工作站和独立 B 站 0.2.63 均包含共享的身份核验。Edge 采用开发源码和合成请求，未部署、未发布。

- 2026-12-14，P5、P7 · 4.1。B 站 0.2.64、抖音 0.2.35、微信原生 0.2.32 共用本机工具清单。界面和 ZIP 内说明提供真实目标目录及刷新入口。目录由程序位置决定，不接受页面指定路径，不返回外部登记绝对路径。发现重复、停用、缺少依赖和包不完整时给出原因。抖音复用设置接口时也已挂接原有 OBS 按钮对应的受确认保护的接口，未开启 OBS 窗口。Edge 分别启动三款临时编译的空配置工作台，未连接工作站或平台。实测清单从零变为一个项目工具和一条不完整包提示，原工具 ZIP 取自 `73831147`，微信使用无原生服务的独立构建。相关 Go 测试、vet、两份 JS 语法及两项打包版本检查通过。

- 2026-12-14，P6 · `dist/previews/Windows-x64-d17e348c` 来源为开发分支功能提交 `d17e348c28449be41ef018d6030f2bce6a719e58`。已生成 17 个独立 ZIP 与安装助手，核对清单、工作站和三款应用的版本与 SHA-256，三款应用均含清单入口和工具安装说明。界面检查用隔离构建，未操作真实账号、部署或发行。

- 2026-12-14，P7 · 2.1d、2.2、4.1。原授权页增加目录操作和权限变化提示，创作者进入聊天等待本次账号历史核对后才能打开项目。项目调用区分普通文件和目录，需分别授权。用 `d17e348c` 的独立项目工具 0.1.23，在临时目录通过 `TestProjectDirectoryRoundTrip` 完成预览、复制、改名、移动、回收、恢复并核对嵌套文件。`TestProjectReapproval` 验两款创作者的旧窗口和授权变化。`TestDesktopProjectSession` 验微信两种 AI 来源收紧目录权限后停止列出项目操作，使用合成私聊。`scripts/test_workbench_project_chat.py` 的 B 站独立流程使用 Edge、合成账号和模拟模型，实际新建、读取、编辑及复制非空目录，查记录、重进会话、移走临时工具清单后撤权，普通聊天不沿用原工具。Windows 拒绝直接移动测试工具整目录，此项只验证缺少清单。相关 Go 测试和 vet、JS 语法和分包版本用例通过。未操作用户项目或平台。

- 2026-12-14，P6 · `dist/previews/Windows-x64-b770a7f8` 来源为功能提交 `b770a7f89929388ab0c84670c51e976461fda565`。共 17 个独立 ZIP 和安装助手。核对清单、工作站和三款应用的版本及 SHA-256，三款应用均包含目录授权与复核逻辑及包内说明。工具调用与界面证据见上条。未部署或发布。

- 2026-12-14，P7 · B 站 0.2.66 在原动态评论栏增加一键回复。复用审核、取消、继续补写和版本冲突处理。草稿列表新增视频和动态原评论定位，只查当前登录的本机缓存。`scripts/test_bilibili_dynamics.py` 的 `batch_review` 用隔离桌面和本机模拟模型验证两条生成、访客间对话跳过、编辑后全部保存、重启后从草稿返回楼中楼、打开单条确认再返回，生成至核对期间没有新增平台请求。已过针对审核、快照及草稿的 Go 测试、相关 vet、两个脚本语法和 B 站分包版本测试。未向平台提交，未用付费服务。视频草稿定位共用代码，未单独操作。

- 2026-12-14，P6 · `dist/previews/Windows-x64-cd38367e` 来源为功能提交 `cd38367e1cff0cf74ddb6e82defbd4b4603181ad`，包含 17 个独立 ZIP 和安装助手。已核对清单、工作站及三款应用的版本和校验值，B 站包含动态审核、逐条发送限制、草稿定位和中文说明。未部署或发布。

- 2026-12-14，P7 · 原执行回合接入定位。`scripts/test_bilibili_dynamics.py` 在动态模拟回复取得回执后定位到指定楼中楼，`scripts/test_douyin_likes.py` 在重启后从模拟点赞记录定位楼中楼。隔离 Edge 下两次定位的模拟平台日志均无新增请求。抖音历史和待核对项 Go 测试、相关 vet、两个脚本语法与两个组件版本测试通过。未验真实平台，未部署。

- 2026-12-14，P6 · `dist/previews/Windows-x64-457a0395` 来源为功能提交 `457a0395d1f2fd643acbe41953e4c79996cf3612`，共 17 个独立 ZIP 和安装助手。核对来源、工作站及三款应用版本和校验值。两款创作者工作台可执行文件和说明已包含回合定位。未部署或发布。

- 2026-12-14，P7 · 微信 0.2.34 的[原回执查询](../../internal/admin/desktop_schedule_receipt.go)支持 `waiting_delivery` 和 `needs_review`。此前手动核对只唤醒调度器，暂停 Agent 后可能无人执行。现在即时查原记录，缺少受理编号仍不计完成。每日计划取消后可单独核对已提交的那一轮。定向 Go 测试覆盖普通提醒、每日子任务、附件与语音分段。模拟附件只上传、提交各一次。`go vet ./internal/admin`、`node --check internal/admin/static/surf.js` 通过。隔离 Edge 加载原页面和脚本，用模拟接口验证筛选、查询指定轮次、显示结果和返回列表。未访问正式消息、真实模型或微信服务。

- 2026-12-14，P6 · `dist/previews/Windows-x64-e185fe9d` 来自功能提交 `e185fe9d31bd2df6b313bef3300db31d4c7a3185`，17 个独立 ZIP 和安装助手。核对清单、工作站与三款应用校验值及版本，微信原生 0.2.34 含待核筛选、登录检查和包内操作说明。未部署或发布。

## 一、十项缺口与验收目标

| 编号 | 原评估项 | 已有基础和缺口 | 完成标志 | 阶段 | 当前状态 |
| --- | --- | --- | --- | --- | --- |
| 01 | 工作站独立运行 | 桌面窗口与合成模型已通过重启和原文查读。干净机器普通启动及真实模型待验收 | 无应用、无选装工具也能初始化、聊天、使用家目录，重启保留身份和记忆 | 1、6 | 进行中 |
| 02 | 公共工具独立运行 | 16 个候选包原有 9 个 Python 入口、6 个受管服务适配器、1 个未绑定执行器。音频工坊已可独立裁剪 WAV 和混合声道。文档工坊基础包可读写 DOCX、读 XLSX。含 PDF 的 0.1.17 可选页提取文字和从 DOCX 导出 PDF。0.1.18 可离线识别图片和扫描 PDF，主聊天、工作站内 B 站和抖音已接独立版按项目授权读取和 OCR。独立创作者工作台和独立微信可信私聊可选用文档工坊，沿用本应用项目授权。工作站微信可另行批准本人私聊的文档查读。网络搜索、分享读取可独立运行，视频号依赖微信。外部工具可按主人登记调用 HTTP 与 MCP 服务。OBS 有主人专用预览窗口。ComfyUI 支持独立提交已登记工作流、查询、定向取消及导出。媒体理解支持独立指定图像和音频服务或调用独立 audio.cpp。audio.cpp 可直接处理离线语音。项目开发支持原生文件摘要、授权目录列表、搜索、分段读写和续传、建目录、新建、按摘要编辑、可恢复删除单个文件及同卷目录、原位恢复、另行授权的永久删除、清单核对、普通文件和目录跨根复制及续传、重命名、同卷和跨卷移动，以及在核验后的项目副本执行程序和分页回读。摘要与写任务按原程序、授权与调用方核对回执，写入最终改名中断后可按原任务恢复。宿主可区分已安装、授权、待迁移和依赖状态，原生项目工具已支持工作站按入口批准查读、建目录、新建及编辑，能查任务、请求取消与核对改名中断，主人可核对旧任务并清理失效暂存。工作站已验普通文件和同卷目录的可恢复删除与原位恢复、单独授权永久删除 | 每个对外提供的工具均能脱离工作站完成业务，也能被接入调用。逐项记录遗留包去向 | 3、6 | 进行中 |
| 03 | 应用工作台独立运行 | 三款原生入口能独立发现工具，原设置页可查看并刷新本机安装清单。工作站可识别预览并唤起已有独立窗口，不自动登记平台。B 站已能通过独立桌面及命令行阅读离线评论，独立账号、本人作品、视频播放、备注、评论读取、审核、人工回复、点赞与取消、关键词过滤、自动互动、聊天查询、图片评论、弹幕点赞和手动空间清理已用合成返回验证，同一 Windows 用户的配套程序可按 UID 协调视频评论和弹幕写入。独立投稿草稿、人工审核和发布回执已验合成平台，本人视频画面解读、创作兴趣及单条评论引用解读已验双来源模拟模型。音轨已验本机解码和模拟识别，成片生成已验模拟服务、实际解码和选入草稿，旧投稿标记、重复确认和候选稿件已验合成数据。旧会话、草稿、跨日记录和互动核对已验本机合成数据。其他业务待核对。已分项验证三个应用沿用工作站模型时的继承选择，B 站独立程序已共用现有创作者界面，验证两种来源、撤销、重启、记录和用量。抖音已复用同一套页面并通过合成账号与作品评论浏览验证，双来源评论草稿、聊天、只读查询和用量已验模拟模型。原播放器和图文组件已验合成封面、视频、图文和实况。原执行回合已验合成通知、离线筛选、指定评论链核对、通知触发的自动点赞及双来源自动回复。原评论区已验单条点赞、取消、确认回复、双来源批量审核、按作品批量点赞和关键词过滤的合成流程。已验同一 Windows 用户下按抖音账号协调新提交、核对及合并可验证的旧记录。已验抖音独立桌面导入 MP4 和 WebM、重启编辑、审核参数、取消和换号隔离。抖音独立授权、提交、回执恢复及防重复已验模拟平台。微信独立桌面沿用现有控制台，已验本机画布保存、重启与未接原生服务时禁用扫码和自动回复。可选原生版已验无登录启动、进程归属和退出。独立测试构建已验合成文本收发、取消、双来源 AI、可选人格、双账号混用、生成期间撤权、跨来源待核文字回执、新版跨程序同账号互斥、连接模式下文字回复限流后恢复、切换隔离、引用来源核对及多次文字和图片投递查证。工作站原生微信已接入同一执行锁并按交接分开接收队列。换端前的本机投递记录可按批次离线查看。连接模式定时发送在暂停 Agent 后仍能凭原登录核对回执。四包已同机验证来源切换和断连 | 三款工作台分别独立启动、配置、运行和退出，连接或断开工作站不破坏原有任务 | 4、6 | 进行中 |
| 04 | 各工作台自带应用内工具 | B 站应用模块拥有离线评论声明及执行逻辑，两端共用登录身份校验、完整楼层核对、手动回复去重、评论操作表单、清理后拉黑参数及互动回执校验，桌面端已独立持有登录、本人动态与图文详情、动态评论互动、批量草稿审核、从草稿和回合定位原评论与动态只读工具、按账号存储的浏览快照、播放器、作品备注、评论导出、图片缓存与识图、批量审核、回复与点赞回合、关键词、自动互动、弹幕补跑、手动空间清理、视频取样、本机视频生成及成片选用、可选本机音轨转写、作品解读与评论引用、创作兴趣及按账号隔离的发布素材、授权、投稿队列和候选稿件核对，已和配套工作站共享最少的互动和投稿状态，共用评论读取、回复筛选、互动接口及回执核对。独立端支持只刷新所选楼层和按页续读本人作品。视频归属、动态和整批作品读取已迁出工作站。旧会话、草稿和回合可在本机浏览，互动与空间清理回执不明可主动核对、单独保存人工备注。Agent 经确认可读本人视频与评论快照，聊天工具未开放平台写入。未登记应用不启动对应创作者任务。入口、Agent 工具与执行检查已接入登记和暂停状态，创作者聊天按所属应用隔离。抖音工作台已自行持有专属登录目录、按账号隔离的作品、评论和通知缓存，通知可人工同步并按条核对关联评论，单独确认自动点赞或回复后还可定时同步、核对及处理。人工提交的单条互动、批量回复和批量点赞已在独立端保存回执，批次按账号应用过滤关键词。待核对的互动可查当前状态、继续核对回复并保存本机备注。配套工作站和独立程序可核对新评论互动回执，也能各自确认并合并旧版记录，不共享登录或正文。独立端可按账号保存本机成片和发布草稿，审核修改不触发上传。发布授权与评论分开，原审核页确认提交，按创作者账号与成片核对独立端和配套内置端的投稿记录。Agent 经确认可用独立端工具读取抖音本机作品及已授权的主子评论。微信提醒与附件回执查询由应用管理，支持核对每日计划的单次发送。旧平台适配器仍编入主体，源码安装仍可返回 `source_only` | 平台专属工具、授权、队列和回执随应用交付，未装对应应用时主体不提供该平台操作 | 1、4 | 进行中 |
| 05 | Release 分模块下载 | 基础站、三款工作台、十三个公共工具已有同批本地 ZIP，另三个旧名称有替代说明，安装说明、兼容性清单和校验值已生成。发布及下载待验收 | 本地候选逐包验收。获准发布后逐项下载核验，分别记录两个里程碑 | 6 | 进行中 |
| 06 | 目录简洁明确 | 纯原生预览目录有四个文件，音频和文档工坊自带 runtime。工具登记、运行状态、环境仍有多处位置 | 根目录说明标明放包位置与数据保护范围，模型、配置和运行时各有明确归属 | 1、5 | 进行中 |
| 07 | 新手安装与更新 | 已支持同批 ZIP 安装、补装、已有程序目录复制、重复检查和单组件更新恢复。原位登记、停用和搬迁后恢复登记、任务与依赖检查、离线自检、失败恢复与目录状态引导已接入，外部服务待验 | 新用户只看随包说明即可选装、升级和移除组件，失败可恢复 | 5、6 | 进行中 |
| 08 | 公共工具职责独立 | 原生摘要操作只回传核验结果。音频工坊的独立入口处理指定 WAV，三款独立应用和工作站四个入口可按项目授权提交输入副本。成品由应用经项目工具新建。工作站选根、复核查询和写入回执，独立工具在提交前向宿主重新确认。旧适配器仍有微信专用回调和宿主业务逻辑 | 工具只处理获准输入并返回结果。平台选择、接收人、投递和回执在应用内完成 | 1、3、4 | 进行中 |
| 09 | Agent 访问授权目录 | 主聊天、两个创作者会话、微信兼容管理端及工作站原生微信已有授权目录查询。主聊天和两个创作者会话可按入口授权查读公共工具及对应应用包、创建开发副本。原生微信支持单独授权本人在指定会话查读和复制公共工具。兼容管理端已区分主人私聊原包与会话副本。ComfyUI 已区分当前工作区图、共享图及模型元数据。兼容微信任务、上传和取附件按账号、会话和发起人隔离。工作站工具状态和微信代查按公开字段返回。主聊天和创作者会话的 TTS、RVC、audio.cpp 已隔离任务、声线或模型查询和成品输入。已复核原生微信读声线、合成、换声和转写，本机与微信裁剪 WAV，以及兼容端工作站语音调用。本机与原生微信 YuE 已核验参考成品、原任务及取消。兼容端 YuE、RVC 已区分同会话进度查询和音频权限，私有声线目录已限定本人和指定任务。兼容端翻唱和换声已复核会话原件、曲库、语音任务和登记版本、底稿实际用到的文件及音乐任务列表。新歌曲缓存复用及模拟队列提交前授权已验，旧版无来源标记附件仍需迁移核对。微信自管工具状态和工作站代管操作已验角色变更及撤权。文档新任务按请求人和任务隔离，群原件与学习笔记仍共享。兼容端插件作业与服务查询、诊断和分页已分项核验。文档脚本 SDK 和依赖已按有效授权挂载，旧目录未迁移。工作站自定义节点由主人按版本单独授权，已验变更和撤权。兼容端已验共享资源只读、外置私有声线隔离及旧版朗读进程按文件授权。已验外部配置、主人查询余额、MCP 与 HTTP 已知凭据过滤、微信取用外部工具媒体前复核。工作站模型查询、应用角色和在途生成已分项核验。主聊天压缩、分区附件、文档原件输入及部分账单和诊断入口已验。已验视觉配置换址、代调与兼容语音部分授权。独立工具已核验单文件回执、目录授权、应用与会话交集、搜索与读取分权、分段读写、建目录和新建与编辑分权、跨进程续传、撤权及重试。恢复复查原授权，主人可按预览确认清理失效暂存。删除和恢复分别授权，已验跨会话、撤权、目录联接及过期授权下主人核对副本。目录操作要求列表与读取权，递归还需专门授权并明确选择。永久删除另验权限和预览确认值，撤权后仅主人能查原账。普通文件复制已验来源读取与目标创建分权，续传复查两端权限、来源版本和目标父目录。目录复制及续传另验来源列举、目标建目录与两端的递归权，撤销任一端会停止提交。重命名和移动分别验证来源操作权及目标创建权，不自动扩展旧授权。跨卷移动在移除每个来源条目前复查授权，接续时复核两侧清单。兼容端 Windows 进程按原工作区、执行权限和登记版本核验历史回执。工作站主聊天进程的正文与续办须匹配启动时的家目录及工具授权，创作者会话拒绝调用。独立项目进程需原根的执行、列举、读取和递归权限，已验跨会话拒绝及撤权停止。工作站前台查询与三项写入已绑定登录、应用和会话，已验撤权阻止提交，写任务控制已核对原会话来源和批准版本。文件与目录的删除权和恢复权已按入口分别核对，目录递归需额外批准，恢复还需原删除任务可见。永久删除文件、目录和递归操作另行授权，逐项复核。失效授权仅供主人查历史任务、核对已删文件副本与确认清理分段暂存，不恢复项目访问权。独立 B 站和抖音已按合成登录和模型版本绑定项目授权。独立微信已接可信私聊和执行身份核对，真实账号和其他写操作待验 | Agent 可查询可见目录与逐项权限，按当前授权直接操作，撤权立即生效 | 2 | 进行中 |
| 10 | 项目开发工具文件管理 | 工作站与独立工具已分项接入文件管理。独立命令行已验目录分页、文件名搜索、文本及二进制续查和分段读取、建目录、新建和按摘要编辑。多次请求分段写入、进程中断后续传及最终改名核对已验。普通文件已验跨盘备份后删除及按原路径恢复。目录已验按清单递归删除与恢复，目录回收区仍须与原件同卷。已验单独授权永久删除与逐项回执。普通文件和目录已验同根、跨根与跨盘复制。普通文件已验按字节续传，目录已验按清单续传。已验普通文件与目录的重命名、同卷与跨卷移动，跨卷移动已验部分完成后接续。临时副本隔离执行已验，原项目不自动接收改动。工作站已接入独立工具的查授权、列表、读取、搜索、建目录、新建、按摘要编辑和任务查询，已验分段新建与重启续写、分段编辑与放弃、在途取消和最终改名中断核对。已验更换批准后主人核对历史写入和清理旧暂存。已验工作站普通文件和同卷目录回收、恢复及停用后主人核对副本。已验工作站永久删除与按项查账，同一 projects 目录内普通文件和非空目录复制、改名与移动。主聊天已验隔离运行临时副本和分页读取输出。三端共用的项目调用已验非空目录复制、改名、移动、回收和恢复。B 站独立 AI 已验聊天中新建、读、编辑和复制目录，抖音连接工作站已验复制、回收和恢复，均为模拟模型和真实工具。独立微信在两种来源下已验合成私聊直接调用工具新建与读取。工作站微信已验独立项目工具会话内普通文件增删改查、整理和恢复 | Agent 可直接完成增删改查及文件整理，支持大文件、二进制、取消和恢复 | 2 | 进行中 |

### 六阶段验收索引

| 阶段 | 首要交付 | 该阶段的验收依据 | 当前状态 |
| --- | --- | --- | --- |
| 1 | 三类组件的接口、目录约定、空工作站和依赖清单 | 基础包可独立启动，能识别可用、缺失和不兼容组件 | 1.8a、1.9a、1.9b 已验，1.8b 待验，1.9c 随阶段 4 继续 |
| 2 | 统一目录授权与项目开发工具 | 不开工作站也能在主人选定的临时目录完成文件操作，接入后权限收紧有效 | 2.1a、2.1b 文件范围已验，2.1c 已验源码与 ComfyUI 资源的一部分，兼容微信 ComfyUI 任务隔离、工具状态及本机三项音频工具的会话授权已验，原生微信三项语音入口、兼容代调站内语音与音频工坊分项已验。YuE 本机及原生微信分项已验，兼容端音乐任务与下载分项已验，声线目录、翻唱和换声的输入分项已验，命名朗读文件、群内音乐任务和新歌曲缓存复用分项已验，已验歌曲入队后授权与模拟提交、微信自管工具状态与启停权限，已验文档任务挂载和 Windows 隔离处理，兼容插件作业、服务结果与诊断已分项核验，文档脚本与命令工具目录已分项核验，工作站 ComfyUI 节点单独授权已验，兼容端共享目录与外置声线已验，外部工具配置、余额、MCP 和 HTTP 回执分项已验。工作站模型查询、应用人格、压缩、附件、诊断与账单分项已验。视觉和语音专用配置及调用分项已验。2.1d 已验独立文件摘要回执、目录授权、工作台复核项目权限、工具丢失后创作者撤权和兼容微信端项目进程撤权与历史输出，2.2 已验独立目录列表、分段读、搜索、建目录、新建和按摘要编辑，已验多次请求写入、续传、最终改名中断恢复和主人清理暂存，已验普通文件和同卷目录的可恢复删除与恢复，以及单独授权的永久删除与中断查账，已验普通文件和目录复制、按字节和清单条目续传、重命名、同卷和跨卷移动，工作站主聊天进程输出及续办撤权已验，独立工具与三个工作台命令行已验临时项目副本隔离执行。工作站已验独立工具按入口批准、停用、版本复核与查询，以及建目录、新建、编辑、写入前复核、任务查账、分段新建和编辑、放弃暂存、取消与改名中断恢复。重批与停用后的主人核对与暂存清理已验，工作站普通文件及同卷目录的可恢复删除与原位恢复已验，永久删除已验单独授权、部分完成及中断核对，工作站同根复制、移动及重命名已验文件和非空目录，已验主聊天临时项目副本执行与输出隔离。B 站、抖音原聊天和微信可信私聊已接项目文件授权，见 2.1d |
| 3 | 公共工具逐包改造 | 完成下表逐包核对，未就绪能力明确列为待办且不能被误调用 | 进行中，优先独立包和实际功能 |
| 4 | 三款独立工作台、各自的应用内工具和 AI 选择 | 先验证 B 站，再复用到抖音，最后迁移微信。各应用既可单独运行，也能组合工作 | B 站独立离线窗口和 CLI 已验。三款应用连接工作站时的角色选择已分项核验，B 站沿用原界面，双来源草稿及用量已验模拟模型，账号与同步、媒体预览、备注、评论导出已验合成平台，双来源批量审核、人工回复、点赞、跨程序回执与互斥、过滤、自动互动、聊天、只读工具、图片评论、弹幕互动、空间清理、发布审核、防重复投稿、人工核对候选稿件、作品画面解读、按段音轨转写、评论引用、创作兴趣、成片生成、本机历史浏览及互动核对已分项验模拟，抖音独立桌面登录、浏览、媒体预览、通知授权、回合浏览、指定评论链核对、单条互动、批量审核回复、批量点赞、关键词过滤、自动点赞、自动回复、新互动记录协调及旧回执合并已验合成数据。抖音成片和草稿已验本机导入、编辑与审核，提交及回执已验模拟平台。抖音评论草稿、对话和本机查询已验工作站和独立模型、用量、撤权及重启。微信原版控制台已验独立离线打开、导航、流程画布和可选原生服务的未登录启动与退出。合成平台和模型已验授权私聊、群聊、执行回合、取消与回执。已验按账号配置双来源和合成私聊。已验两个合成账号同时启用、重开、单边撤权和待核文字回执。已验新版双进程合成身份互斥、正常和中断接管。已验微信文字回复限流与恢复、重试中撤权和工作站退出。文字引用跨来源隔离、合并再试拒绝及旧编号和同会话图片回执已验合成数据。三款原生包已同机切换和重开，微信记忆修复、跨会话查询、文件下载、定时文字和文件转发已验合成来源，真实登录与完整业务待验 |
| 5 | 目录整理、安装、升级、停用与回滚 | 原数据受保护，新手可按说明操作，无须编辑配置文件才能完成安装 | 已验 ZIP 新装、补装、同批目录复制、单项升级回退和可恢复移除。原位登记、停用和搬迁后恢复登记、任务与依赖检查、离线自检、失败恢复与目录状态引导已接入，外部服务待验 |
| 6 | 分包构建、干净环境验收和下载核验 | 每项报告注明已验证范围，实际发布另行授权 | 同一版本 17 个 ZIP 组合解压和工具发现已验，未发布 |

## 二、阶段 1　工作站、应用和工具的职责

| 组件 | 自己管理 | 对外提供 |
| --- | --- | --- |
| 工作站 | 主体 Agent、全局身份与记忆、调度、主人授权、工作区及组件登记 | 经授权的模型调用、工具发现、任务编排和应用连接 |
| 应用工作台 | 独立入口、界面、后台、账号、应用角色、私有数据、应用内工具、平台请求和回执 | 当前可用的动作及参数、授权状态、任务进度和已核实结果 |
| 公共工具 | 处理算法、必要运行环境、依赖探测及处理任务 | 受控输入、进度、取消、结果、错误与续办位置 |
| Agent | 理解目标，选择获准工具，核对处理结果，按任务要求请求应用执行 | 向用户说明实际完成的范围与下一步 |

### 阶段 1 实施清单

- [x] **1.1 构建选项解耦**　基础包允许空目录，单选微信不捆绑抖音及五个非必需工具，整包更新显式选择原组合。见 `ec7f8d77`。
- [x] **1.2 基础包服务冷启动**　在隔离目录用真实进程验证两次启动与退出、身份和离线原文保留。见 `90dd252a`。图形界面和完整聊天另列 1.8。
- [x] **1.3 目录识别**　区分源码、声明兼容性和安装状态，重复工具 ID 不任选一份，保留旧配置读取。见 `c916575e`。完整业务可用性另列 1.7。
- [x] **1.4a 构建与更新清单**　同一套生成逻辑记录稳定 ID、版本、Windows 架构、宿主与独立入口、协议版本、必需及可选工具依赖、权限、数据分区、文件索引摘要和更新策略。检查重复、缺件、循环、版本冲突及包内 Python 摘要。见[清单约定](../windows-release-layout.md#组件清单和离线检查)。
- [x] **1.4b 应用直接发现**　[原生工作台发现入口](../../cmd/application-workbench/main_windows.go)和[只读目录校验](../../internal/pluginhost/discovery_windows.go)可从指定公共工具目录发现并校验候选项，支持单独移动工具目录、无工作站、无全局 Python 的环境。重复 ID 均不选用，部分包无效时其他包仍可发现。清单检查不授予执行权限，实际启动与业务检验另列 1.6、1.7。
- [x] **1.5 调用与回执**　[统一约定](../windows-release-layout.md#本机任务协议-v1)已用文件摘要操作验证独立和工作台调用。各工具业务接入另列阶段 2、3。请求携带任务 ID、调用方、授权资源引用、参数和取消信息。结果返回实际生效参数、已处理范围、进度、成品引用及摘要、错误类别和继续位置。可调精度、范围、分页、批量和时间，不静默缩小显式请求。重复提交先核对原任务。
- [x] **1.6 独立构建目标**　[开发预览命令](../windows-release-layout.md#单独构建一个组件)。从[构建脚本](../../scripts/Build-Desktop.ps1)拆出基础工作站、单应用和单工具的独立构建目标。构建单组件时不强制附带工作站，必需依赖写进清单。
- [x] **1.7 业务可用性**　在[应用安装](../../internal/station/local_app_install.go)、[工具发现](../../internal/station/local_tool_directory_sync.go)和[工具管理](../../internal/station/local_project_tools.go)区分源码副本、已安装程序、已授权、依赖就绪和业务可用。缺失一个组件不阻止其他组件启动。已验证目录、登记及调用前状态，实际业务另按阶段 3、4、6 验收。
- [x] **1.8a 隔离桌面流程**　以本机合成模型验收 WebView2 首次设置、聊天、工作区、重启、记忆工具查读及退出。具体环境和边界见实施记录。
- [ ] **1.8b 基础包完整使用**　在干净 Windows 环境仅运行基础包，验证普通双击、可见窗口与单实例控制。由已获准使用的真实模型完成业务。首次设置 AI 后验证聊天、记忆与工作区，重启回读。无可选包时只提示缺失项。独立工作台和工具不可依赖工作站后台、旧盘符或开发机环境。共享代码可编译进各包。
- [ ] **1.9 平台模块边界**　新的平台逻辑归入应用模块，工作站仅保留通用连接及兼容转接。每次迁出后核对基础程序依赖、页面路由和实际调用路径，避免仅移动目录。
  - [x] **1.9a B 站离线评论与创作者启动隔离**　工作站缓存浏览与独立 B 站共用评论模块。只有 B 站程序构建该离线入口。空包不启动创作者任务，单平台只挂载自己的回合、用量和业务路由。
  - [x] **1.9b 应用可用范围**　核对应用目录、页面、Agent 工具清单和执行时授权，覆盖缺失、独立预览、登记、暂停与撤销。验证已有数据保留和跨应用隔离。
  - [x] **旧互动状态迁移**　B 站和抖音旧账本读取共用只读快照。工作站核对主人、账号和授权。B 站已有同步前预览和确认时复核，抖音保留原核对流程。仅按合成账本和任务验收。旧业务全量迁移仍在 1.9c。
  - [x] 微信应用模块的[原生账号执行管理](../../connected-apps/wechat/adapter/worker_execution.go)接管登录互斥、接收队列选择、发送核对和退出交接。工作站提供经安装和搬迁核对的目录及连接授权。历史投递由应用模块解析并按账号筛选，工作站只读路由复用原控制台。
  - [x] B 站[评论操作与清理参数](../../internal/workbench/biliplatform/comment_write.go)已接工作站和独立桌面实际提交入口。登录、授权和请求登记由各端负责。按账号串行执行与原有记录保持不变。
  - [x] B 站[完整楼层读取](../../internal/workbench/biliplatform/thread.go)用于工作站视频、动态和独立端视频评论。主评论未指定子目标也走同一核对入口，第二页报告不存在不能据此判定整楼已消失。
  - [x] B 站[动态浏览](../../internal/workbench/bilidesktop/dynamics_windows.go)已复用应用模块的列表、详情、评论区与楼层读取。独立端按登录账号加密保存动态列表、续读位置、完整详情、配图和评论。视频和动态的草稿分开寻址。
  - [x] B 站工作站与独立端使用同一登录账号的[动态操作锁与回执](../../internal/workbench/bilicoord/coord_windows.go)。既有动态操作文件可按账号预览、确认导入。动态与视频、弹幕分开登记，不为动态开放批量互动。
  - [x] B 站[身份解析与登录核验](../../internal/workbench/biliplatform/account.go)随应用库编译。两端共用扫码结果和手动导入的检查、在线身份核对、本机账号选择及写入凭据解析。保留各自的存储、权限、限流和登录切换流程。
  - [x] B 站独立包的动态草稿生成和审核由应用负责，视频和动态可从草稿列表回到本机原评论。未开放动态批量发送或自动互动。
  - [x] 两个独立创作者工作台的执行回合可以定位主评论与楼中楼，复用既有本机分页与授权检查。回执状态保留原值，查找不触发提交。
  - [x] 微信应用内定时发送的手动查询直接查原任务或原请求编号。当前账号、来源、原登录与任务版本一致才能更新结果。暂停 Agent 不需要重新启用自动回复。
  - [ ] **1.9c 平台迁移收尾**　随 4.1 分批迁出在线业务、账号、私有数据和任务执行，复核主体编译依赖和兼容入口。

## 三、阶段 2　统一 Agent 目录授权与文件管理

**2026-12-13 · 阶段 2 已验证范围。** 2.1a 本机目录和 2.1b 微信文件授权已验。2.1c 已分项核验源码与应用包、工具状态、ComfyUI 文件与模型清单、语音与音乐任务及其来源、歌曲缓存和模拟交付、微信自管工具启停。兼容端新增文档任务目录已与群共享目录分离，Windows 隔离进程已验证同群任务间拒绝读写、中文长路径 OCR、DOCX 重建和 PDF 导出。兼容微信后台插件作业、服务任务、诊断和结果分页已验证发起人隔离与分项撤权。文档 SDK 已从原包分离，Windows 隔离进程已验授权读取、只读挂载和停用后新进程拒绝读取。工作站 ComfyUI 自定义节点已按文件版本单独授权，已验私有副本、撤权及下载中途变更。兼容端已核对共享模型、项目登记、运行依赖与外置声线的访问范围，旧版命名朗读已收窄到选定资源。外部配置、公共工具余额、MCP 和 HTTP 回执已分项核验。微信取用外部服务媒体时复查工具与登记，上传前核验文件快照。已核验工作站模型目录、余额、用量与应用角色的部分访问边界，连接模式下三个应用可分别选择是否继承工作站人格。已验主聊天压缩与前台回复的登录复核、分工作区附件、直接媒体输入、兼容管理端部分模型诊断与账单。专用视觉设置、微信代调视觉、模型回复及兼容端语音测试和收到语音的转写已分项核验。旧任务目录及无来源标记附件仍需迁移核对。各入口的验收范围见 2.1c 明细和实施记录。2.1d 已核验独立项目摘要任务在不同程序、版本、配置与调用方之间的查询和取消隔离。独立项目工具和三款工作台命令行已按主人、应用与会话的权限交集完成目录分页和文件分段读取，2.2 查读部分已有 Windows 进程证据。2.1d 兼容微信端项目开发进程已验全局与普通会话隔离、撤权停止、历史分页、取消及进程记录重开。工作站进程已验主聊天正文授权、主人暂停后查状态和取消、旧记录隔离、创作者会话拒绝及后台续办撤权。2.2 已验独立文件名搜索、正文和二进制检索、跨页续查与按版本回读。独立命令行已验建目录、新建文件、按完整摘要修改、并发重试与取消。多请求分段新建和编辑已验跨进程续传、已确认前缀恢复、撤权与放弃暂存。2.2 已验有提交记录的最终改名中断恢复、撤权后的主人暂存清理。2.2 普通文件的可恢复删除、原位恢复及主人核对私有副本已验。同卷目录已验清单分页预览、显式递归、可恢复删除、原位恢复与中断核对。独立工具和三个工作台命令行已验永久删除单独授权、逐项回执、撤权后主人查账与中断核对。独立工具和工作台命令行已验普通文件和目录跨授权根复制。目录已验预览分页、目标暂存、整体验证与中断核对。普通文件已验按字节续传，目录已验按清单条目分批续传。已验普通文件和目录重命名、同卷和跨卷移动及中断核对。跨卷已验目标就位后取消、部分移除原件和接续。2.2 独立项目工具与三款工作台命令行已验在临时副本运行 Windows 隔离进程、进程退出、分段读取输出、权限交集和重开回查。直调和 B 站命令行另验运行中取消及撤权。工作站已接入独立项目工具的四项只读操作，主聊天与 B 站、抖音按入口分别批准。已验登录和版本复核、重启、撤权与回执核对。工作站对独立工具的建目录、新建和按原件摘要编辑已逐入口授权。已验写入前确认、原请求去重、重启后任务查账和二进制续写。已验同一批准下的任务分页、在途取消、分段编辑与放弃暂存，以及新旧文件最终改名时的中断核对。工作站重批和停用后，已验主人查旧写入任务及按预览清理失效分段暂存。工作站已按入口分别接入普通文件可恢复删除和原位恢复。已验原件和副本摘要、同名保护、撤权、取消、重启及中断核对。工作站已验同卷目录的分页预览、整目录回收和原位恢复，递归另行授权。工作站永久删除已验单独授权、按项取消与撤权、部分结果和中断核对。工作站已接项目工具 0.1.21 的文件和目录复制、跨父目录移动及同目录重命名。

开发分支为 `codex/creator-workbench-b-20261130`。1.1 至 1.7、1.8a、1.9a 和 1.9b 有对应验收。零组件基础包已在开发机隔离桌面流程中完成首次配置、模拟模型对话、重启后的原文检索和读取。工作站分别展示独立命令行预览、主人按入口批准的项目目录权限与原宿主安装状态，外部宿主包新增和更新由主人确认。基础工作站、三款工作台和项目开发工具都可独立构建。项目工具 0.1.20 支持文件摘要、授权目录、列表、搜索、分段读写、建目录、新建、编辑、目录删除清单预览、普通文件和同卷目录可恢复删除、原位恢复、按预览单独授权永久删除、普通文件和目录复制及续传、重命名、同卷和跨卷移动、显式核对文件操作中断结果、隔离执行及按页读取输出，抖音及微信 0.1.15、B 站 0.2.15 曾与工具 0.1.15 完成命令行组合验证。工具 0.1.16 支持工作站写入前确认，0.1.17 增加取消与核对中断前的确认，0.1.18 增加工作站普通文件可恢复删除与原位恢复，0.1.19 增加同卷目录回收和恢复，0.1.20 增加工作站永久删除的独立授权。未重跑三工作台完整命令行组合。现有 MCP 文件操作仍需宿主。B 站自 0.2.0 起的命令行预览已可单独阅读指定的评论快照。创作者路由和后台任务按应用登记挂载。应用预览、源码副本与运行登记分开显示，工作台聊天按所属应用限制平台工具和任务。B 站和抖音的宿主设置页按应用加载模型摘要，原生微信在本应用角色编辑区选择继承。三款工作台完整图形界面、在线业务及独立 AI 尚未验收。

### 2.1 Agent 如何知道能访问哪些目录

通过 `server_status` 或独立的目录查询入口，返回本次调用可见的根目录 ID、可用路径、来源、有效权限、授权版本及续页位置。登记的工具程序、隔离副本、配置、模型、工作目录须分开标识。工作站聊天、各工作台和独立项目开发工具采用相同的检查规则。独立使用由本机主人选择目录和权限，接入后取调用方、当前会话与工具授权的交集。

- [x] **2.1a 本机工作目录**　主聊天与 B 站、抖音创作者聊天按实际会话限定文件根。查询、读写、撤权与续页见实施记录。仅覆盖内置通用文件接口。
- [x] **2.1b 微信和项目资源**　兼容管理端按授权显示会话、账号全局、家目录及登记项目，并区分进程权限。原生微信仅开放单独授权的项目文件，不提供主聊天家目录或进程。进程在途撤权与历史回执隔离保留在 2.1d。
  - [x] 微信兼容管理端项目开发适配器。已验合成成员、主人、跨会话授权和 Windows 真实隔离进程的读写差异。
  - [x] 工作站原生微信。已验默认关闭、连接与会话隔离、微信本人绑定、授权后的可见工具、真实 MCP 读写与回执、撤权和重复请求。使用合成消息，不含线上收发。
- [ ] **2.1c 工具和资源目录**　按授权区分安装包、隔离副本、可见配置、模型、声线、工作流和自定义节点。接通本机及相关工作台。排除私有配置和无权访问的内容。
  - [x] 主聊天、B 站和抖音创作者聊天。按入口和当前安装版本分别授权查读宿主管理的公共工具，验证复制、修改、重启、在途撤权及链接拒绝。独立预览不走宿主安装接口。
  - [x] 应用包、应用内工具、已安装的应用源码副本与工作台开发目录。已验主聊天及对应创作者入口的清单内源码权限、旧副本保留和分区复制。微信应用包仅主聊天可单独授权。
  - [x] 微信原生入口。主人按账号、绑定人、会话和版本授权读取公共工具包与创建工作副本。账号范围不附带源码读取权。
  - [x] 微信兼容管理端。按原项目创作权限区分主人私聊可查的清单源码和会话开发副本。核对群内权限、账号范围、撤权和任务取消。
  - [x] ComfyUI 专用文件接口按当前主聊天或工作台目录分区。模型只读元数据，共享图只读，个人图按摘要修改和登记。原生微信公共调用不读取主聊天个人模板，兼容端不自动挂载可写节点和共享图。
  - [x] 微信兼容端 ComfyUI 的按编号和最近任务查询、取消、上传与附件取回。旧版任务只凭同一有效任务中可验证的原始提交回执续办。其他文件和进程通道按下项及 2.1d 继续核对。
  - [x] 工作站工具状态、启停及修复结果与微信代查。仅返回组件元数据、授权、依赖及后端配置状态，保留主人设置页和独立预览的能力信息。
  - [x] 主聊天、B 站和抖音工作台接入工作站的 TTS、RVC、audio.cpp 专用入口。按当前授权和原会话复核声线或模型、任务、成品和检查点。微信借用本机身份的公共入口限于代查 TTS 声线。
  - [x] 原生微信站内语音、RVC、audio.cpp。核验工具启用、媒体授权、声线或模型登记、会话和原请求。撤权后不凭缓存恢复交付，旧记录缺少授权依据时禁止取用。
  - [x] 音频工坊本机与原生微信入口。已验 Windows 隔离裁剪、来源、重复调用、撤权和本机重启恢复。兼容管理端调用工作站语音接口已核对会话和前后授权，旧 speech 包与当前退役包分开验证。
  - [x] YuE 本机和原生微信接入。已验本机主聊天与创作者任务隔离、翻唱参考成品、登记变化与撤权，微信合成请求及交付复核、取消确认和迟到结果。
  - [x] 兼容微信 YuE、RVC 的任务进度、恢复和成品下载授权。同会话普通成员查他人任务只返回编号和进度，已验原请求、管理员撤权、重复编号及父子任务限制。
  - [x] 兼容微信声线目录和文件准备。已验私有声线可见性、指定交付会话、撤权、路径字段、文件摘要及 Windows 目录联接拒绝。
  - [x] 兼容端 YuE 和 RVC 输入。核验会话缓存与账号曲库读取范围、登记声线变更、提交回执重开、撤权和换声底稿的原任务及安装版本。
  - [x] 兼容端命名朗读换声重新核验实际选择的两个权重、参考音频和文本。音乐任务在活动列表和历史里按发起人、会话及现有权限返回详情或进度，通用更新限制本人。
  - [x] 兼容端新生成歌曲的缓存分离与复用。覆盖已归档任务、相同音频、来源撤回、记忆索引、请求历史和暂存别名。公开录音可在有权会话复用，保留原会话的独立历史。
  - [x] 兼容端已标记歌曲的排队、重启、跨会话转发、补发与续传在提交前复核授权，模拟撤权后只核对已提交部分回执。此项只验本地控制逻辑。
  - [x] 微信自管工具状态不返回私有设置字段，音乐服务状态不返回默认声线名与原始错误；工作站代查后重新核验权限，账号内音乐包与音乐桥停止、重启和修复遵守主人权限。
  - [x] 微信兼容端文档工具的新任务。核对原件与当前发起人、记忆和处理器授权、输入副本摘要、检查缓存、输出文件类型和暂存前后权限。群内复用同一原件时任务目录分开。已在 Windows 验证项目开发 MCP、隔离进程、OCR、重建与导出。
  - [x] 旧微信文档任务从 artifact_workspace 继续时，按当前账号、会话、任务、发起人和来源核对旧输入摘要。仅从保留原件重建私有副本，忽略不匹配文件和其他任务，不迁移旧脚本与未确认成品。已验重复打开、损坏输入、同会话其他附件与更换发起人。
  - [ ] 无可靠任务关联的旧文档与中断处理器恢复，WPS 与外部模型实际读取及在途撤权。新布局不自动信任旧任务文件。
  - [x] 兼容微信后台插件作业的发起人校验、重复请求、活动与历史列表、取消、结果暂存撤权；服务插件任务返回字段与网页来源复核；普通群成员仅查看本人可归属的诊断行，模型配置仅限已授权主人。已验本地合成服务及 Windows 隔离进程。
  - [x] 兼容端文档脚本。SDK 从安装清单按摘要复制四个库文件，依赖只挂载字体和 Python 包子目录。已核验缺包、停用、版本变化、目录联接、缓存页撤权和 Windows 隔离进程的实际读写范围。命令索引只查询已挂载的指定工具目录。
  - [x] 工作站 ComfyUI 自定义节点按版本独立审核。已验旧路径、普通审批和过期摘要不能启用，私有副本与源文件分离，撤权或文件变更后拦截提交和成品读取。未执行第三方代码。
  - [x] 微信兼容端公共项目、登记、运行环境与模型的普通会话只读挂载。已验证外置私有声线与共享项目的父子目录冲突、跨账号拒绝、选定文件准备及旧版命名朗读进程的实际挂载。仅覆盖已加载账号和当前目录登记。训练依赖按操作分开，未运行真实模型。
  - [x] 已核验外部工具配置加载与失败保留、主人查询公共工具余额的会话和版本检查、MCP 回复在插件接收前的已知凭据过滤与历史结果读取检查。范围见实施记录。
  - [x] 外部 HTTP 同步与异步回执。已验提交、轮询、取消、历史结果和登记变化，微信模拟暂存外部媒体前复查授权及内容。旧数据按当前可识别凭据检查，不含真实平台交付。
  - [x] 工作站模型目录、余额与用量查询，B 站和抖音设置视图，原生微信的工作站模型及应用角色，连接模式下切换继承、在途改角色或换钥的部分调用路径。证据见实施记录。此项仅覆盖宿主内连接。
  - [x] 主聊天手动压缩、前台登录失效、附件按工作区与请求绑定、直接媒体输入的文档工具授权及模型上传。兼容管理端余额与目录查询、活动日志诊断字段、账本多实例写入已分项核验，详见实施记录。
  - [x] 视觉专用配置、微信代调绑定、媒体模型可识别的密钥回显、兼容端语音测试及收到语音的转写权限。未验真实服务，旧图片和表情缓存不在本项范围。
  - [ ] 旧微信完整接入、历史会话和旧附件迁移边界。旧运行凭据文件的保留与退出方案、独立 AI 与上下文分离按 4.2 至 4.6 验收。
  - [ ] 兼容端无标记旧素材迁移、真实最终交付、其他模型与声线、其余工具专用配置及日志接口。专用接口和通用目录权限逐一核对。
- [ ] **2.1d 独立与接入权限**　主人指定独立工具根和逐项权限，接入时取交集。核验跨入口拒绝、撤权、在途任务及重启，补齐工作台限定的进程和专用文件入口检查。
  - [x] 独立项目工具单文件摘要。核验同一程序的重启续查、调用方隔离、跨版本拒绝查询和取消、原程序仍可查回。模拟授权变化与待执行取消，独立工具和三款工作台用真实 Windows 进程读取临时文件。
  - [x] Windows 命令行独立目录授权、目录分页和查读，拒绝任务自带绝对路径和授权，隔离私有任务记录。独立工具及三款工作台已验证权限交集、撤权和跨进程重新读取授权。
  - [x] 独立项目进程的主人授权与应用会话交集。已验只读拒绝执行、隔离进程无原项目及私有数据挂载、同一会话重开回查、其他会话不能读取或取消、运行中撤权停止。此项只覆盖本机命令行身份。
  - [x] Windows 工作站前台只读调用。主人按版本和入口批准。主聊天、B 站及抖音限本入口的 projects。实测重启、未挂载拒绝、旧请求拒绝、停用、换清单与生成中撤权。见[接入步骤](../windows-release-layout.md#工作站批准独立项目开发工具)。
  - [x] Windows 工作站逐入口批准建目录、新建文件、按摘要编辑。核对旧版及只读授权拒绝升权、未批操作不发现、写入前登录失效与目录撤权、回执及原请求重启查账。范围见实施记录。
  - [x] 工作站独立项目工具普通文件删除和恢复分别授权，主聊天、B 站与抖音可独立选择。核对版本、原删除任务可见性、撤权、跨入口拒绝和重启。实际操作与模拟模型证据分开记录。
  - [x] 工作站按入口分别批准同卷目录可恢复删除、原位恢复和递归处理。已验旧版与普通文件权限不扩大、目录清单变化、跨入口拒绝、重启、撤权和中断核对。
  - [x] 工作站永久删除文件、目录、递归分别授权，已验跨入口拒绝及逐项撤权。
  - [x] 三端复用[项目授权核对](../../internal/workbench/projectbridge/review_windows.go)。原授权页核对工具位置、版本、清单与程序摘要，以及当前目录身份与生效的会话权限。B 站和抖音只向匹配的登录与配置显示旧目录，陈旧授权页不能覆盖新授权。微信可信私聊的项目范围变化后不再列出原项目工具。
  - [x] 三端聊天均已接[项目文件和目录操作](../../internal/workbench/projectbridge/schema_windows.go)，五项目录权限与普通文件分别勾选，非空目录另选，操作记录保留目录项数。共用调用入口已实测非空目录往返。B 站独立聊天验到复制目录与回执。抖音连接模式与微信双来源已验目录分批复制，其他目录操作尚未逐端验完。未开放永久删除或进程。
  - [x] B 站和抖音桌面原聊天的项目工具授权与独立会话。已用临时工作台、合成登录和模拟模型验证 B 站独立模式新建、读、改及撤权后上下文隔离，抖音接入模式复制、回收、恢复及操作记录。实际运行独立项目工具。
  - [x] 微信原「模型与语音」已接可信私聊的项目授权、撤权及本机操作记录。两种来源的合成私聊直接调用真实项目工具新建与读取，已验跨身份拒绝及撤权。没有开放群聊、后台任务、执行和永久删除权限。
  - [ ] 其余操作、独立微信的完整模型决策链和真实登录身份绑定。验证真实 Agent 的权限交集、会话切换、在途撤权和异常退出恢复。
  - [x] 兼容微信端经项目开发 MCP 使用的 Windows 进程。普通会话与全局范围分开，按原发起人、工作区和安装登记校验查询、结果分页、重复启动和跟踪任务。实测取消、移除只读挂载、鱼屋解绑与进程记录重开。详见实施记录。
  - [x] 工作站主聊天的进程历史、授权暂停与恢复、输出和续办授权、创作者工作台的进程限制。暂停家目录后主人可在新回合查状态或取消。无原授权凭据的旧进程仅提供状态，原生微信未增加执行权。
  - [ ] 专用文件入口继续按应用核对，包含旧任务及附件迁移。

| 资源 | 建议授权方式 | 需要验证 |
| --- | --- | --- |
| Agent 家目录、自有工作区和自制工具 | 在主人启用的范围内允许文件管理，执行单独授权 | 重启后能查回文件，暂停授权后旧任务不能继续写入 |
| 应用工作区、微信会话及账号全局目录 | 按应用、账号、会话隔离，跨会话单独授权 | 普通会话看不到其他会话的路径或内容 |
| 已登记外部项目 | 每个根分别控制浏览、读取、新建、修改、删除与执行 | 只读项目可检索，不能写入或通过进程绕过 |
| 已登记公共工具与应用内工具实际安装目录 | 按授权浏览和读取源码，修改默认在隔离副本进行，正式替换走校验与升级 | 能定位真实实现、复制指定版本并测试，正式版本不受试改影响 |
| 模型、声线、ComfyUI 工作流与自定义节点 | 区分只读资源、可编辑图和可执行代码，分别授权 | 可查看模型、按版本修改授权工作流，不能误删其他模型 |
| 登录会话、密钥、私有配置和无权访问的角色文件 | 通用目录与进程接口均排除 | 枚举、搜索、复制、链接跳转及错误信息均不泄露 |

### 2.2 直接提供给 Agent 的操作

- [x] Windows 独立工具和三款工作台命令行已验 `server_status`、`server_list`、`server_read`、`server_search`，详见 12 月 13 日实施记录。
- [x] Windows 独立工具和三款工作台命令行已验 `server_mkdir`、`server_write`、`server_edit`，含同名与摘要冲突、跨进程重试和撤权。运行中取消另用 Go 测试验证。
- [x] 多次请求分段新建、编辑和续传。独立程序与三款工作台已验跨进程写入、重新查询、重复分段及放弃。Go 用例已验实际子进程中断后按确认位置恢复、提交前取消和撤权。
- [x] 最终改名记录落盘后进程退出，用 `recover` 核对原件和新文件。独立命令行及三款工作台均已验。0.1.5 新传输已验主人撤权后按预览清理。未确认的任务保持待核对。
- [ ] 旧版无首次任务记录的暂存和写入提交记录前退出的残留仍需人工核对。整机断电恢复未验。
- [x] 独立工具和三款工作台命令行已验 `server_delete` 与 `server_restore` 单个普通文件。跨盘备份、恢复与冲突保护、撤权后主人核对私有副本及中断后显式核对见实施记录。
- [x] 独立工具与三款工作台命令行的同卷目录删除和恢复。`server_delete_preview` 分页核对整树，显式递归与单独授权，成功回执含实际清单。单次改名，移动前后中断可显式核对。跨卷返回 `same_volume_required`，可改用项目同卷的私有数据目录。
- [x] 独立工具和三款命令行工作台已验永久删除与单独授权。执行层已验整项或部分完成的准确回执、中断及撤权。未核实的移除保留结果不明。
- [x] `server_copy` 普通文件。工具直调和三款工作台命令行已验跨授权根、权限交集、摘要与版本、原件保留、同名保护及撤权。执行层另验同根、跨目录、取消和进程中断，独立程序已验跨盘双向复制。
- [x] `server_copy_preview` 和 `server_copy` 目录模式。工具直调和三个命令行工作台已验两页预览、跨根复制、同名保护、来源变化与撤权。另验目录重叠、临时目录异常、进程中断、取消和双向跨盘。清单核对不会自动续传。
- [x] 普通文件按已确认字节续传。工具直调和三个工作台命令行已验 `transfer`、核对位置、调节分段、重试与放弃。另验进程中断、撤权、取消和双向跨盘。见[操作示例](../windows-release-layout.md#分段复制普通文件)。
- [x] 目录按已核对清单续传。工具直调与三个工作台命令行已验 `batch`、调整每批项数、跨进程核对、重试与放弃。另验中断后按确认位置恢复、双端撤权与双向跨盘。见[批次示例](../windows-release-layout.md#按清单分批复制目录)。
- [x] 普通文件与目录的 `server_rename` 和同卷 `server_move`。独立工具和三款命令行工作台已验改名、跨授权根移动、重试及权限收窄，执行层另验同根跨目录、取消、撤权、中断核对和冲突。见[操作示例](../windows-release-layout.md#重命名和同卷移动)。
- [x] 跨卷 `server_move`。独立工具及三款工作台命令行已验 C、E 盘双向文件和目录移动。执行层已验核对副本后移除原件、取消、撤权、中断核对和部分移除后接续。见[跨卷移动和中断接续](../windows-release-layout.md#跨卷移动和中断接续)。
- [x] `server_windows_process` 与 `server_process_read` 独立工具和三款工作台命令行。临时副本运行，输出按字节核验回读。已验跨进程查询、重试、超时、取消与撤权，见[可运行示例](../windows-release-layout.md#在临时项目副本执行程序)。
- [x] 工作站 `project_workspace_query` 受限入口。只读状态、列目录、分段读取、检索已用真实 CLI 和合成会话验证。模型发现、读取和回复前撤权使用模拟模型验证。
- [x] 工作站 `project_workspace_change` 和 `project_workspace_task` 入口。真实进程验证建目录、新建、按完整摘要局部替换、二进制分段新建与重启续写、重查进度、重复请求和任务查询。模拟模型发现、写入和原消息去重已验。
- [x] 工作站在当前批准下查询与取消写任务、核对最终改名中断、分段编辑及放弃暂存。见[操作说明](../windows-release-layout.md#查询写入任务和处理意外退出)。
- [x] 工作站重新授权或停用后，主人核对来源仍有效的旧任务与按预览清理失效暂存。见[旧任务核对步骤](../windows-release-layout.md#更换授权后核对旧任务)。缺少归属证明时保留现场。
- [x] 工作站普通文件可恢复删除与原位恢复，已验原件、备份、回执和中断结果。若要让 Agent 恢复，须在删除前为同一入口同时批准恢复，见[操作说明](../windows-release-layout.md#通过工作站删除和恢复单个文件)。
- [x] 工作站同卷目录清单预览、目录可恢复删除和原位恢复。已验清单变化和中断结果，见[目录回收步骤](../windows-release-layout.md#通过工作站核对和回收目录)。
- [x] 工作站永久删除另行批准，已验预览、确认、取消、撤权、部分完成与中断结果。见[操作说明](../windows-release-layout.md#通过工作站预览和永久删除)。
- [x] 工作站同一 projects 内的文件和目录复制、重命名和跨父目录移动。原有本机授权页增加六项独立权限，非空目录另需递归。临时授权接实际工具进程已验。
- [x] 工作站主聊天单独勾选隔离运行和递归处理，另需家目录文件和启动本机程序权限。经 `project_workspace_run` 在临时副本中执行，`project_workspace_query` 下的 `server_process_read` 按原任务分页取回输出，主人可在「查看项目任务」中按页查看。
- [x] 工作站同一入口内按任务号继续一批文件或目录复制、核对进度和放弃文件暂存。已验撤权后拒绝续传、后续目录批次定位首次记录、主人按首次任务确认清理文件和目录暂存，保留源文件。见[分批复制](../windows-release-layout.md#通过工作站分批复制文件和目录)。
- [x] 接入项目工具 0.1.23 后，主聊天项目程序运行中停用批准，主人从旧授权任务查看取消结果。新记录可核对残留副本，双重确认后只清理对应运行副本，见[隔离运行](../windows-release-layout.md#通过工作站隔离运行项目程序)。
- [x] 工作站微信无需旧插件，可在「项目目录授权」选微信，再按微信会话授予项目文件读写。见[微信操作说明](../windows-release-layout.md#通过工作站微信处理会话项目文件)。会话内普通文件能力已验。
- [x] 工作站微信在已授权的本人私聊用独立工具查读同账号其他会话的项目文件。账号只读、当前会话读写的目录和任务独立。已验按文件名搜索和读取，群聊与越权写入拒绝，授权撤回后结果失效。
- [x] 工作站微信使用独立项目工具时，宿主按会话授权和安装清单列出可用工具源码、查读、建立或重开开发副本。原包只读。已验单独授权、旧消息和其他会话无权、错误摘要、重开保留修改、写入记录和撤权后仍可查读本会话内已复制的内容。
- [x] 项目开发宿主插件 0.2.7 与工作站、微信管理端按本次能力协商 station/workspace/read、write、execute。双端核对权限、原工具和参数，旧宿主未声明方法时兼容 wechat/workspace_request。拒绝后不降级重试。已验隔离进程、工作区、音频、文档、跨能力拒绝与旧入口。独立 CLI 版本与宿主插件分别维护。
- [ ] 其余文件管理。逐项核对其余操作的批准、模型可见范围、调用、撤权与真实 Agent 决策。当前主聊天进程和独立副本进程分开。异常杀死工具后的暂存清理、退出结果恢复待核验。

| 功能 | 接口或改动 | 结果与异常 |
| --- | --- | --- |
| 保留项目与文件查询 | `project_list`、`project_read`、`project_create`、`server_tools`、`server_status`、`server_list`、`server_read`、`server_search` | 返回授权范围、版本摘要和续查位置，区分无权、找不到与结果为空 |
| 新建和修改 | `server_write`、`server_edit` | 新建不覆盖，修改核对预期摘要。冲突保留原文件并提示重新读取 |
| 新建目录 | `server_mkdir` | 明确是否创建父目录，已有同名文件则停止 |
| 删除与恢复 | `server_delete`、`server_restore` | 核验目标、版本和删除授权，默认可恢复。目录递归和永久删除分别显式指定并授权。返回实际清单，仅可恢复删除返回恢复标识 |
| 复制、移动、重命名 | `server_copy`、`server_move`、`server_rename` | 同时校验源与目标，默认不覆盖。跨卷移动校验新副本后再处理原件，取消保留可恢复状态 |
| 大文件与二进制 | 分段读写、按字节复制、流式校验 | 将现有单次 64000 字符限制与整文件大小分开。支持大于单次限制的文本及图片、音视频，返回偏移、累计字节、摘要与继续位置 |
| 执行和隔离开发 | `server_windows_process`、`project_checkout_plugin` | 独立控制执行权，保留进程查询与取消。开发副本通过测试后再申请替换安装版本 |

**改动入口**　联动[工具声明](../../plugins/project-development/runtime/catalog.json)、[独立入口](../../plugins/project-development/runtime/main.py)、[文件执行层](../../internal/agenthost/host.go)、[本机工作区](../../internal/station/local_workspace_tools.go)、[微信侧代理](../../internal/admin/project_plugin.go)、[工具开发副本](../../internal/admin/project_checkout_plugin.go)、[操作记录](../../internal/admin/tool_effect.go)和[任务恢复](../../internal/station/local_tool_checkpoints.go)。新增操作必须同时进入模型可见清单、调度、权限复核、执行和结果回读。

**验收**　在授权临时根执行建目录、新建、读取、按摘要修改、检索、复制、重命名、跨目录移动、删除、恢复和内容比对。另测中文路径、同名冲突、过期摘要、越界、目录联接、执行中撤权、大文件取消续传和二进制摘要。分别记录独立调用、接入调用与真实 Agent 自主选用工具的结果。原有合成工作区测试只证明已覆盖的操作。

## 四、阶段 3　公共工具逐包拆分

**目标调用链**　例如微信收到作图需求，应用解析消息与来源，Agent 选择 ComfyUI 并提供授权素材，工具返回图片、状态和摘要。Agent 检查结果后请求微信应用内工具核对目的地并投递。工作站、B 站或抖音调用同一工具时，仅应用侧的后续动作改变。公共工具不选择收件人、不持有平台登录资料、不直接执行评论或投稿。

**独立入口**　现有项目开发包能完成 MCP 初始化和列出接口，缺宿主上下文时调用返回 `host_context_required`。为需要文件、网络、模型、密钥或进程代理的工具提供随包的本机授权与执行入口。接入时沿用授权代理。保留现有 MCP 或 HTTP 传输，逐一替换实际依赖。仅改 `wechat/*` 名称或提供启动脚本不足以通过验收。

### Windows 选装范围内 16 个目录的处理清单

开发分支还保留第 17 份源码清单 `plugins/mobile-control/plugin.json`。[Windows 构建脚本](../../scripts/Build-Desktop.ps1)已排除旧手机控制组件，保留退役检查。阶段 3 核实历史调用方和兼容去向，不自动恢复打包。

以下按安装目录盘点，含应用专用组合包、历史入口和迁移占位。每个拟发行的公共工具要分别从独立入口及工作站或工作台完成同一任务，核对输出。依赖缺失时验证错误和处理建议。旧包是否退役或合并需依据调用方清单确认。

| 工具 ID | 当前入口 | 要拆出的职责或依赖 | 单包代表任务与结果 |
| --- | --- | --- | --- |
| `project-development` | Python 宿主和原生 CLI 预览 | 原生 `project.digest`、`server_status`、`server_list`、`server_read`、`server_search`、`server_mkdir`、`server_write`、`server_edit`、`server_delete_preview`、`server_delete`、`server_restore`、`server_copy_preview`、普通文件与目录 `server_copy`、`server_rename`、同卷及跨卷 `server_move`、`server_windows_process` 和 `server_process_read` 已用独立工具及三款工作台命令行验证，可恢复删除与恢复覆盖普通文件和同卷目录，永久删除独立授权且主人可查账，含分段写入、普通文件分段复制、目录分批复制、续传和显式 `recover`。工作站通过 `project_workspace_query` 连接原生包的四项只读操作。0.1.16 可按工作站当前登录和入口批准建目录、新建、编辑和任务查询。0.1.17 已验取消和中断核对。工作站已验更换授权后的主人核对和旧分段暂存清理。0.1.18 已验工作站普通文件可恢复删除和原位恢复。0.1.19 已验工作站同卷目录清单预览、可恢复删除和原位恢复。0.1.20 已验工作站按项确认永久删除。0.1.21 已验工作站文件及目录复制移动和改名。0.1.22 已验工作站主聊天项目副本隔离运行与输出分页。0.1.23 已验主聊天执行中撤权与历史核查。工作站微信已接独立工具的会话项目读写、账号只读及宿主清单内源码查读与副本。其余文件管理及兼容管理端 `wechat/workspace_request` 迁移待办 | 仅用工具包和授权目录完成整套文件管理 |
| `audio-workshop` | Python | 0.1.3 起独立包自带 Tool.exe 和 Python，原 MCP 入口保留。双击选文件与命令行共用 audio.prepare。0.1.4 已由三个独立应用和工作站四个入口按项目授权实际剪辑，临时副本和新建成品由调用方控制。仍待真实模型选用 | 裁剪 WAV，核对时长、声道和新文件 |
| `document-workshop` | Python | 0.1.16 基础包独立读取 DOCX/XLSX、生成 DOCX、调整标题字号和校验。0.1.17 随包使用离线 PDF 模块与 Noto Sans SC，已验 PDF 选页、文字续读、另存 TXT、DOCX 导出及文字回读。0.1.18 已验合成图片及扫描 PDF 的本机 OCR、另存、中断提示和已完成页保留。主聊天、工作站内 B 站和抖音可分别批准独立包查读各自 projects 内的文档和识别图片，独立创作者工作台已验两个模拟模型会话读真实 DOCX，独立微信已验可信私聊经两种 AI 来源工具入口读合成 DOCX，工作站微信已验本人私聊项目 DOCX 和群聊拒绝，三款独立应用已用文档工坊和项目工具生成 DOCX，B 站已另存标题修改版、导出 PDF 和选页提取 TXT。工作站四个入口已接独立另存授权，主聊天实际保存图片 OCR 文字，另三处生成 DOCX。工作站受管 PDF 转换仍按宿主另行授权 | 读取并修改样例文档，回读标题。缺转换依赖时基础能力仍可用 |
| `external-tools` | Python | 0.6.4 按指定登记文件使用 HTTP、Job 和 HTTP MCP 文本工具。独立 B 站和抖音已接按会话勾选、目录翻页与任务查询。独立微信按可信联系人、工作站按四个入口分别授权。受管 `wechat/external_request`、旧式无 Job 轮询和 stdio 授权仍分开处理 | 对本机测试服务调用并查询、取消任务，确认凭据不出现在结果中 |
| `media-understanding` | Python | 0.2.6 支持指定图像、转写与音频服务，另可显式选择 audio.cpp 独立工具离线转写。独立 B 站和抖音可按项目读取与服务授权分析多张图片、听辨或转写 WAV。独立微信支持可信私聊项目媒体授权。三个独立应用和工作站四入口已接入，已验真实工具与本机模拟服务。`wechat/model_request` 仍由原宿主管理 | 识别样例图片并转写短音频，标明覆盖范围、截断和用量 |
| `web-search` | Python | 0.3.9 新增独立网页读取、公开检索和 RSS/Atom。独立创作者应用已接会话授权和调用，独立微信已接可信私聊授权，工作站四入口已接按工具批准联网，未实测公网返回。受管 `wechat/http_read` 和网络路由的统一授权待接 | 检索、读取公开测试页，回传来源和续读位置 |
| `share-reader` | Python | 0.1.14 可独立解析公开分享并分别续读正文与媒体候选，独立 B 站、抖音和微信及工作站四入口均已接入，已验视频号账号边界，`wechat/channels_bridge` 涉及的账号读取留在微信 | 可独立解析公开分享，未连接微信时明确提示视频号能力缺失 |
| `music` | Python | 0.5.5 原服务桥、组合任务和纯参数准备 `music.prepare` 保留给原宿主。新建作曲、换声分别用 YuE 和 RVC，投递归应用。旧云生成和训练不作为独立能力 | 旧组合任务可查原回执，独立音频处理不触发投递。确认保留或迁移的准备能力 |
| `speech` | Python | 0.3.6 已停止列出和执行四项旧能力，提示改用 station-speech 或 audio-cpp。旧云配置可按禁用状态留存。已验 0.3.3 原清单和模拟声线，未操作真实配置 | 用旧配置验证接续或给出明确迁移提示。未恢复的能力不列为可用 |
| `audio-cpp` | 受管服务 | 0.1.3 独立 CLI 直连本机引擎，支持相对配置和自选模型、发音器目录。已验 CPU 中文合成和转写，三个独立工作台和工作站四个入口已接按项目读取授权转写 WAV，三个独立工作台和工作站四入口均已接单独批准文字合成 WAV。未随包分发第三方引擎和模型 | 无工作站环境下合成与转写，核对音频和文本 |
| `comfyui` | 受管服务 | 0.1.5 支持核对进程和工作流指纹，按任务文件查询、定向取消和导出。三个独立工作台与工作站四入口均已接授权和任务回执，工作站四入口已用模拟服务和实际工具另存项目 PNG。0.1.4 已验真实本机 CPU 后端样图。引擎、节点和模型由本机后端提供，真实模型与视频待验 | 运行样例图，核对实际队列、历史和图片文件 |
| `obs-preview` | 受管服务 | 0.1.4 支持双击和工作站、独立 B 站与抖音发起预览。已验两个独立进程使用不同端口和临时密码，停止一个后另一个仍可刷新和读取状态。使用模拟帧，未验真实 OBS | 获取并刷新本地预览，停止预览不影响其他实例，不开播 |
| `rvc` | 受管服务 | 0.1.3 通过指定本机引擎、声线及索引换声或用 pymss 分离。三个独立工作台和工作站四入口按项目与资源授权，支持分轨另存与补存。已验模拟后端，实际授权声线和模型待验 | 用授权样例换声，核对声线版本及可播放输出 |
| `station-speech` | 受管服务 | 0.1.3 已接本地登记、列声线、合成、查询和取消。三个独立工作台及工作站四入口可逐条勾选声线，按新建权限另存 WAV。已验实际工具与模拟推理，真实授权模型待验 | 列出可用声线，合成测试音频并按任务 ID 查询 |
| `yue` | 受管服务 | 0.1.4 在模板核对基础上增加调用前的进程核对和导出字节数。独立 B 站、抖音、微信和工作站四个入口均可授权使用。模拟服务已收到合成 WAV，实际 FFmpeg 解码通过。真实模型与真实参考录音未验 | 生成短样例，查询进度和成品，验证取消不重复提交 |
| `visual-generation` | 未绑定 | 0.1.2 保留旧 ID。`visual.generate` 无执行器，本机图像和视频由 ComfyUI 工作流承接。外部 API 声明和历史不转入 | 绑定执行器后验证真实媒体和任务回执，未绑定时不作为发行成品 |

先迁移项目开发与低依赖的文件处理工具，再处理网络、模型、受管服务和兼容包。验证时分别记录包版本、依赖、运行位置、任务 ID、输出摘要和失败原因。对仍需 GPU、外部服务或许可证的工具，在下载前列明条件。追踪依据见[工具生命周期](../guide/public-tool-lifecycle.md)、[旧语音能力清单](../../plugins/speech/capabilities.json)及[视觉生成迁移说明](../../plugins/visual-generation/README.md)。

## 五、阶段 4　应用工作台与应用内工具

### 4.1 应用包拥有完整业务

1.7 的三款 0.1.0 预览只声明 `tools.list`。1.9a 起 B 站 0.2.0 增加 `bilibili.comments`，可脱离工作站读取指定文件。B 站 0.2.16 已提供独立离线窗口、合成示例、JSON 导入、排序与楼层分页。0.2.21 可在独立包或工作站导出离线评论。0.2.20 使用同一套账号页，独立包自行保存凭据、刷新本人视频与评论、按账号保存草稿和生成记录。工作站的登录、旧账本及授权不会自动迁入。抖音 0.2.0 增加创作者桌面与本人作品、评论浏览，微信 0.2.0 在命令行发现和授权委托之外增加原版管理控制台和本机画布，0.2.1 增加可选的独立原生服务，0.2.2 修正关闭角色引擎时模型生成期间取消仍可能发出回复的问题。三款预览均不自动登记为平台连接，B 站 0.2.19 已将双来源草稿和生成记录接入现有创作者工作台。抖音 0.2.1 已接通两种来源的评论草稿，0.2.2 增加应用内聊天、只读工具和本机历史，0.2.3 接入本人作品封面和媒体预览，0.2.4 接入互动通知与回合浏览，0.2.5 增加评论点赞、取消和回复，0.2.6 接入双来源批量起草和确认提交，0.2.7 增加按作品批量点赞，0.2.8 增加互动过滤关键词，0.2.9 增加通知关联评论核对，0.2.10 增加自动点赞，0.2.11 增加双来源自动回复，0.2.12 接入同机工作站新评论互动记录，0.2.13 增加两端历史互动记录核对与合并，0.2.14 接入本机成片和发布草稿，0.2.15 增加网页发布确认及回执核对，微信独立端 0.2.3 接入按账号选择的双来源文字回复，0.2.4 修正投递编号和切换来源时的文字回执衔接，0.2.5 沿用原状态栏显示同账号占用和身份待核对，0.2.6 在原执行回合中显示模型重试时间，连接模式继续原回合，0.2.7 核对文字引用、群聊上下文和手动重试来源，0.2.8 在原执行回合显示同会话附件与不同发送尝试的查证结果。

每款应用随包提供独立启动器、界面资源、后台服务、应用内工具、账号授权、任务与回执存储。工作站通过清单连接应用，展示已获授权的动作和状态。创作者共用的界面和回合调度可以复用同一份源码，构建后各应用有完整副本。未安装另一款应用也能运行。

| 迁移顺序 | 应用内要保留的功能 | 拆分验收 |
| --- | --- | --- |
| 1　B 站 | 登录与权限、本人作品、播放器、解读和备注、评论链、点赞回复、审核草稿、执行回合、弹幕、手动空间清理、用量、发布审核 | 只装 B 站即可管理账号、浏览、生成草稿并操作模拟评论。核对人工编辑、失效目标跳过、限频、取消和回执去重 |
| 2　抖音 | 独立网页登录、验证提示、本人作品、图文与实况、主子评论、通知、互动、用量与发布 | 只装抖音即可预览并处理回复链，平台要求验证时保留进度。卸载 B 站无影响 |
| 3　微信 | 原生服务及管理端、账号、联系人、群与私聊、引用、撤回、附件、分享、提醒、投递和回执 | 仅装微信无须抖音或工作站。先用隔离数据和合成消息验证接收、处理、投递请求与取消。真实登录、受理和终端播放另记 |

- [x] 独立抖音复用原创作者页面，专属 Edge 登录与网页验证、读取评论授权、公开作品分页、视频和图文的主评论与楼中楼、缓存读回和账号切换已在合成平台验证。测试控制台启动与人工双击分开记录。
- [x] 独立抖音用工作站或独立 AI 起草文字回复、改写和加密保存、按作品及来源统计用量。已验模拟模型、工作站人格开关、撤权及脱离工作站重启。
- [x] 独立抖音沿用现有总览及聊天组件。两种 AI 均已验证对话、经确认读取本机作品与评论、继续追问、历史只读、模型切换、账号隔离和用量。模型决策是合成返回，应用内工具实际读本机快照。
- [x] 独立抖音复用原播放器、图文和实况组件。已验合成封面缓存、按需读取、播放、暂停、进度拖动、翻页、验证归属和撤权。
- [x] 独立抖音通知单独授权、按批手动读取和加密保存、继续读取、回合展开和跳转。已验合成通知、断网、重启、撤权与换号。单独授权自动点赞或自动回复后可定时检查。
- [x] 原「执行回合」按通知核对主评论与直接回复本人楼中楼的评论。已验合成列表、详情、目标和父评论、图文指定楼层展开、缺失与冲突、断开授权、离线读回和撤权隐藏。只读核对不授权互动。
- [x] 抖音沿用作品页「自动点赞」与设置页开关。已验合成通知驱动、定时分页、同账号及评论链检查、关键词和手动取消、回执去重、关闭、撤权、重启默认关闭与历史读回。尚未验证多程序同时开启和真实平台。
- [x] 抖音原「自动回复」双来源、工作站人格开关、断连和迟到结果、通知与评论时间、直接父评论、关键词、已保存草稿和回执保护、与点赞单独启停、重启关闭及执行回合读回。已验合成平台与本机模拟模型，未接入的程序和其他设备仍需自行核对。
- [x] 同一 Windows 用户下，抖音按创作者账号摘要互斥写入，按作品和评论核对点赞、手动取消、回复编号和待核对状态。已验两个测试进程争用与退出恢复、工作站接口和独立工作台各自读写及生成期间另一端先回复。未验两个真实登录的程序同时运行。
- [x] 抖音两端分别核对升级前记录，按本机当前账号预览并确认合并。合成数据验证缺少凭据的记录和孤立回合单独计数、保护手动取消和新版状态、撤权拒绝、重复合并、旧版加密记录读回。独立端仅定位已同步公开作品，真实旧库规模和覆盖率未验证。
- [x] 抖音原「作品与发布」独立导入 MP4 和 WebM、在原列表编辑和取消草稿、在原审核弹窗保存话题与可见范围。已验合成账号、实际视频、本机重启、过期修改拒绝和换号隔离。
- [x] 抖音单独授权发布，人工确认后提交。合成平台已验账号变化、撤权、取消、拒绝、继续上传、回执恢复、同一独立端按账号和视频摘要防重复、再次投稿确认与迟到回执隔离。
- [x] 同一 Windows 用户下内置抖音和独立端共用账号与成片投稿记录。合成数据验证了独立端使用的锁和记录能阻止内置端同时审核、提醒重复并使过期确认失效。两端支持手动核对当前登录的旧任务。
- [ ] 真实双进程同账号并发、旧版已受理任务补录、真实网页控件、授权、平台受理和可见范围。不同 Windows 用户、设备、旧登录和重新编码的视频仍需人工核实。
- [x] 微信独立 Windows 桌面入口共用原控制台。隔离目录下已验六项导航、会话保护、流程画布编辑、保存、重开和关闭退出。
- [x] 微信独立原生服务包装、实例归属、未登录启动、控制台账号状态、重开和退出核对。未动正式登录。
- [x] 微信合成账号的联系人、群成员、群聊、私聊、执行回合、受理回执和生成中取消，核对未授权内容不读取和重启不补发。范围为关闭角色引擎、明确授权的纯文本、群模式 all。
- [x] 微信原控制台双来源配置，合成私聊已分别验证工作站模型、继承人格、角色引擎开关、重启、生成中撤权和独立模式禁用继承。账号配置和版本隔离已验。
- [x] 微信两个合成账号使用相同会话和消息编号，同时启用不同 AI 来源，原页面换号、启用状态重启、单边撤权与小号继续回复。已验当前待核文字回执按原键查证、换源隔离和拒绝错误身份。
- [x] 新版微信内置管理端与独立端在同一 Windows 用户下，用合成身份核对自动回复互斥、不同账号并行、交接不重复处理和登录身份变化时阻止提交。
- [x] 微信连接模式合成私聊的模型重试。已验 503 后再遇 429、按服务商等待时间跨重启恢复、401 不重试、角色开关、等待时撤权、新授权不续旧任务、切换独立模式和真实测试工作站进程退出。人工继续不能提前绕过等待。
- [x] 微信合成私聊核对本来源收发记录，重启可引用此前收到的消息，拒绝错误会话、换源旧消息、冒用回执的正文、旧引用再试和跨来源合并重试。Go 单测覆盖群聊提及与普通上下文、清空会话记忆及受限回执重载。
- [x] 微信同会话已提交且待核的回执。合成双账号测试覆盖旧尝试失败、文字和图片分别确认。Go 单测覆盖分段文字、下一次尝试尚未提交、语音逐段回执和中断后核对。
- [x] 微信原「会话」的列表、详情、笔记及清除按当前角色记忆库处理，换源前的旧会话编号不能修改新来源。合成测试覆盖关闭数据库再打开及切回独立模式。
- [x] 微信连接模式「压缩」「压缩前的消息」和「全部记忆 → 重新整理与补建索引」已接当前来源的模型与记忆库，合成会话通过。未使用独立向量服务，未验真实服务及跨重启的重建接续。
- [x] 微信原「全部记忆」核查当前会话的异常来源、批量隔离、恢复有独立收件证据的旧编号误判，原「原始来源」保存有依据的本人关系更正。已验合成数据、模拟原生服务及旧来源拒绝。真实登录、消息及人工窗口操作待验。
- [x] 微信连接模式的可信主人可按回复范围分页检索当前来源的本地会话和消息，分段读取正文和已存附件识别结果。群内查询强制本人私聊。仅验合成来源和模拟回执。
- [x] 工作站来源的微信附件按收件记录、登录、会话、版本和摘要查验。手动下载与 Agent 原件读取独立授权。临时本地服务和模拟文字文件验证了手动下载接口、跨会话分段读取和授权变更。
- [x] 微信连接模式的单次文字待发队列、授权会话手动定时消息、可信用户私聊提醒、编辑与改期、暂停恢复、取消、过期、按登录和来源隔离、待核期间防重发。已验本地管理接口、加密文件重载和模拟传输。
- [x] 微信连接模式的跨会话附件立即与定时转发、任务取消、仅本人私聊的 Agent 转发及回执核对。临时管理接口和模拟原生服务验证文件、授权隔离、超时与回执防重复。分段语音仅验回执判定。
- [x] 微信工作站模式的每日计划、每轮独立回执、离线跳过、暂停和取消、定时 AI 文字执行。已验合成模型调用本地会话查询工具，群内可信主人请求只回本人模拟私聊。
- [x] 原生微信 0.2.34 在工作站模式的「提醒任务」按待核对回执筛选，逐条列出每日记录。已验模拟文件提交超时后进入待核对、暂停 Agent、原附件缺失时查询成功，换登录、错误附件编号与过期操作均不能确认受理。原件在提交前变化则停止。停用微信连接或切换 AI 来源不允许从当前队列查原单。
- [ ] 微信跨会话工具完整调用、每日执行及延迟发送真实验收、历史摘要其他入口、角色记忆完整切换及记忆修复的真实业务、跨会话附件真实传输与转发、普通聊天和其他任务暂停及来源缺失时的历史回执。真实平台、手动重试完整矩阵、其他任务和超出消息有效期的恢复单列。
- [x] 独立抖音评论单条点赞、取消、当前状态核对、编辑后确认发送、去重和回执待核对。已验本机合成网页和测试账号，尚未核验真实控件与平台受理。
- [x] 独立抖音按作品批量起草、补写、逐条审核、选取确认、发送与历史。已验两种模拟模型、取消、换源、重启、合成提交与异常中止。范围限已同步文字，本人及其他渠道已回复内容需自行核对。
- [x] 独立抖音沿用原界面按作品批量点赞。合成数据已验归属核对、本人和未知项排除、手动取消保留、确认范围、逐条执行、取消、中断和历史读回。实际网页的作者字段覆盖与平台结果仍待验证。
- [x] 抖音「角色及设置」按账号保存互动过滤关键词。合成数据已验换号、重启、清空、主子评论分别过滤、批量点赞与回复范围、模型迟到、规则变更和单条手动点赞。
- [ ] 实际抖音创作者登录、真实作品覆盖、网页验证、真实媒体和可能标为已读的通知读取。真实旧库覆盖、实际审核结果及发布回执另验。
- [x] B 站 0.2.67、抖音 0.2.37 在回复或点赞回合可点击「定位原评论」。B 站要求回合中有主评论编号，弹幕除外。抖音从当前账号作品缓存查找，兼容已有本机回合，无需新增楼层字段。未同步、已移除或失去授权的内容不自动联网补齐。
- [x] 独立 B 站和抖音沿用账号页列出待核对操作，支持定位缓存内的原评论。无头 Edge 模拟 B 站楼中楼、抖音主评论，定位未新增平台请求。弹幕仅列出编号，不跳转到评论区。
- [x] [创作者回合账本](../../internal/workbench/creatorledger)已迁入可随应用编译的共享库，覆盖表结构、旧自动清理任务退役、设置、归集、排队、读取、状态和回执。工作站保留[目录选择和类型别名](../../internal/station/local_creator_ledger.go)。独立端继续使用各自原有的账号记录，不直接接管旧工作站任务。
- [x] [创作者调度](../../internal/workbench/creatorledger/scheduler.go)和[回合内的动作选择](../../internal/workbench/creatorledger/actions.go)已进入共享库。相同账本和账号下覆盖跨进程排他、重开退避、取消与已提交结果保护。工作站继续提供原平台的授权检查、识别、生成与提交适配。B 站自动扫描另按账号和设置版本保存位置。
- [x] [抖音作品索引与分页](../../internal/workbench/douyincatalog)已迁出。独立版和工作站共用跨页请求构造，独立版在作品、评论和媒体入口一致核对公开作品类型。工作站保留授权、浏览器调用和记忆写入。
- [x] B 站 0.2.61 沿用原「作品与发布」、图文预览、评论区和草稿编辑器。[隔离窗口](../../scripts/test_bilibili_dynamics.py)已验本人动态列表、搜索、恢复续读、详情、静图和 GIF 翻页、转发外层评论和楼中楼、文字 AI 建议、编辑保存、离线恢复和换号。真实平台和工作站连接模式下的动态建议待验。
- [x] B 站 0.2.66 用原评论审核栏批量起草动态回复。按账号、登录、AI 来源、动态正文、评论区及快照核对任务。跳过访客间对话和已有草稿，动态不引用视频解读或视频备注。重启后能从已保存草稿定位本机楼中楼。已验合成平台及独立模拟模型，未验真实平台和动态批量调用工作站模型。
- [x] B 站 0.2.63 和工作站分别核对本机与平台身份。工作站账号页先读本机，旧登录缺少 UID 时可用「刷新账号状态」补全。切换账号时清理原作品、评论和互动视图，按当前 UID 读新列表。已验合成账号和原工作站页面，未使用真实凭据。
- [x] B 站 0.2.62 沿用原确认窗口，支持单条动态点赞、取消点赞和确认回复。复核外层账号、评论区编号及类型，重新读取完整楼层。原回执不明时可查现状和记备注，不会自动重发。含图评论经确认识别后可生成建议。独立端与工作站已验同机锁、先登记再写、导入和去重，使用合成账号与平台。
- [x] 读取本机作品授权下增加 `bilibili_dynamics` 和 `bilibili_dynamic_comments`。已验本机动态摘要、详情、配图数量、主评论和子评论分页，不提供平台续读凭据或媒体链接。未以真实模型或连接工作站的模型执行本次动态工具。
- [x] B 站应用 0.2.60 允许在原编辑器指定其他参与者的楼中楼单条回复，绑定选中评论、草稿版本和确认内容。发送前复读完整楼层，核对身份及同文回复。批量审核即便只选一条，也不使用手动指定权限。保留跨进程回执拦截。已验合成平台。
- [x] B 站应用 0.2.59 与工作站共用回复、点赞、取消点赞和删除的参数。清理后拉黑单独核对关系和删除凭据。工作站读取实时点赞状态已匹配时跳过提交，原面板不重复增减点赞计数。手动删除遇到目标已消失时不计成功，旧操作回执重读也区分未确认删除。已受理和复核移除分别提示。已验合成平台，未执行真实互动。
- [x] B 站两端的[请求和解析](../../internal/workbench/biliplatform/api.go)以及[回执核对](../../internal/workbench/biliplatform/receipts.go)已共用。工作站继续负责登记、授权和兼容端任务，独立端使用自己的登录及记录。
- [x] [B 站作品轮询](../../internal/workbench/creatorledger/bili_scan.go)已迁出。工作站仍要核验当前账号和权限，自动互动设置变化后从首页开始，手动扫描不改自动位置。只记录作品位置，未接管其他进程的已提交任务。
- [x] B 站[评论分页与楼中楼归集](../../internal/workbench/biliplatform/comments.go)、[回复关系和上下文](../../internal/workbench/bilibili/replies.go)已迁出。两端读取不全均保留上一次快照，自动回复只选未回复的主评论或直接回复号主的追问。人工指定参与者和同文去重仍分别处理。独立端可从原界面单独刷新一个已缓存楼层。
- [x] 两端共用[作品归属和动态读取](../../internal/workbench/biliplatform/ownership.go)与[整批作品读取](../../internal/workbench/biliplatform/catalog.go)。工作站核对登录和权限，独立端在互动、清理、视频解读、播放、音频和弹幕入口复用归属判断。独立端手动刷新支持按页保存和恢复，同一登录下旧窗口的续读请求不能覆盖新结果。
- [x] 把评论目标、身份问答、模型草稿校验和分批保存移入[创作者账本](../../internal/workbench/creatorledger/drafts.go)。每批独立提交，生成期间撤回或人工编辑会使整批回滚，重试沿用已保存内容。抖音账号和公开视频复核移入应用库。项目授权排除停用、冲突或暂不可用的外部登记目录。
- [x] 两种启动模式共用 creatorassets 内嵌的创作者页面、样式、审核和播放资源，各自加载入口。评论草稿的作品证据、角色组合、重复目标检查和仅缺失项补写归入 creatorledger。工作站提供授权快照与模型调用，独立角色不读取工作站人设。
- [x] 本机完成[B 站动作核验](../../internal/workbench/creatorledger/bili_dispatch.go)、[评论读取](../../internal/workbench/biliplatform/browse.go)和[抖音在线作品流程](../../internal/workbench/douyincatalog/load.go)迁移。工作站继续提供登录与存储适配。模拟并发和撤权通过，升级前后只读核对旧账本、草稿及回执。跨设备互斥与真实受理另验。
- [x] 三款原生 ZIP 和基础工作站在同一临时用户目录共存。原界面混用来源和重启、B 站撤权后抖音继续对话及微信仍可连接、工作站退出后 B 站独立对话及抖音不自动回退。微信仅验证未登录时的设置与连接。
- [x] [Windows 工作台单实例](../../internal/workbench/desktop/instance_windows.go)先于平台资源初始化。同一 Windows 会话、用户数据目录、应用标识下，只由一个普通桌面进程负责运行。独立目录的命令行、测试用 `--desktop-stdio` 及原有业务锁保持不变。工作站应用列表刷新后，可经登录保护的接口唤起已登记的活动窗口，不读取独立端凭据，不启动未知程序。
- [x] 工作站[原生微信](../../internal/station/station_wechat_execution.go)与独立工作台、旧管理端使用[同一登录锁和交接记录](../../internal/workbench/wechatcoord/execution.go)。按实际账号区分执行者，工作站的单次写入也须持锁。正常重启续用原队列，换端接管不重放旧消息，只从本端旧队列提取待查回执。当前任务和投递查询跟随交接后的队列，原记录仍留在本端。已验 Windows 本机合成账号，需原生服务提供登录身份。
- [x] 工作站现有「投递记录」可切换至「换端前的投递」，在在线连接或无原生服务的离线模式按批次分页。微信应用模块[扫描本端历史队列](../../connected-apps/wechat/adapter/worker_history.go)，排除当前批次和其他账号，返回保存时的状态。只读入口不提供查单、撤回、重发、续发和停止操作。旧回执只表示本地快照，未按真实平台状态更新。
- [x] 启动后可独立发现公共工具。B 站和抖音「角色及设置」、微信「模型与语音」展开「本机公共工具」，[读取本机目录](../../internal/workbench/projectbridge/inventory_windows.go)，显示版本、用途和问题。已在三个隔离窗口分别验证空目录、解压项目工具和不完整文件夹后刷新。未启动工具或授权，不以清单代替实际可执行性检查。
- [x] df58ab07 的工作站、三个应用和项目工具在隔离用户目录通过五包联测。分别关闭微信、B 站、抖音或工作站后，项目工具均独立完成文件摘要。工作站重启不恢复旧授权，抖音重新授权后继续聊天，B 站独立模式可用。账号互斥另用合成身份跨进程验证，真实平台登录与跨设备行为待验。
- [x] B 站独立桌面用合成账号验证登录、本人视频目录与评论快照、相同作品和评论编号的账号隔离、断开重连、进程重启及同步失败。仅覆盖手动浏览与草稿。
- [x] B 站独立端已用合成账号在原作品页面验证封面本地读、按需联网播放、备注保存和换号、生成回复时带入本作品的已保存备注、导出评论不含备注。未验真实平台线路。
- [x] 独立 B 站按账号和作品筛选文字目标，原界面按批确认生成范围、显示进度、编辑与保存。已验单条与全部保存、取消、页面重载、模型拒绝、重启读回、只补缺项、切换 AI 来源不续跑旧任务。旧缓存缺作者编号时须手动刷新评论。
- [x] 独立 B 站使用模拟平台验证手写草稿预览、批量确认、过期确认拒绝、回合与取消、目标变化、平台限频、已受理和结果不明的去重。两个工作台实例使用相同用户数据目录时共享执行锁和记录。未验证真实写入。
- [x] 独立 B 站用合成平台验证主评论和楼中楼点赞、取消、批量跳过、回合查看、重启和刷新。已验证能从 0.2.23 格式的合成回合读取回复记录。旧工作站的 SQLite 账本另列。
- [x] 新版工作站内置 B 站与独立工作台在同一 Windows 用户下按 UID 串行提交视频评论。已用合成数据验证工作站旧账本和操作回执的按账号导入、手动取消保留、已受理和结果不明不重复回复、双进程过期确认及重复点赞拦截。
- [x] B 站独立端复用原评论互动控件，已验证按账号过滤、主动授权、自动点赞及文字回复、关闭、重启不续跑、手动例外和模型变更时拦截。Edge 采用缩短窗口和模拟平台，另用 Go 替身验证连接工作站时的自动回复。
- [x] B 站「总览与聊天」两种 AI 来源、本人视频和主子评论本机只读查询、历史范围、用量、停止、换号及撤权通过隔离验证。工具调用由模拟模型决策，无真实外发。
- [x] 原主评论和楼中楼已用合成图片和 GIF 验证显示、逐条授权、独立与工作站模型切换、禁用识图、撤权、缺图、用量、批量筛选和附件变化拦截。仅显式确认支持图像的兼容模型可用。
- [ ] 真实 CDN 格式、真实视觉模型、长动图语义、同步规模与自动互动实效尚未验证。
- [x] B 站沿用弹幕互动区与回合，合成平台已验按月补跑、停止和进度、自动点赞、断网、换号、已点赞、历史去重、限频和结果不明。未验真实平台可用性与覆盖率。
- [x] 复用原手动空间清理界面，用合成平台验证按条件预览、分页、单独确认整楼、逐项核验、已受理与复核移除、结果未知时拒绝重发、暂停继续、取消、换号和重启。进程退出后未完任务转暂停，手动继续时按原范围重新扫描。
- [x] 复用原制作与发布队列及发布审核，按账号隔离草稿与素材。合成平台已验审核、取消、重启手动续传、状态、丢失回执和重放拒绝。真实授权和投稿另验。
- [x] 复用原作品解读与创作兴趣入口，核验本人视频画面、双来源 AI、账号隔离、撤权和复用范围。仅验合成视频及本机模拟模型。
- [x] 评论草稿复用本人作品解读，覆盖单条、批量和自动回复，模拟平台和本机模拟模型验证。
- [x] 本人视频按授权选择本机音轨转写，标明范围、分段、继续位置和缺件情况。验证实际 FFmpeg 解码、两种模拟识别、独立确认使用文字及中断恢复。真实语音服务及效果另验。
- [x] 原制作面板提交本机文生视频任务，校验成片后手动选入投稿草稿。模拟 ComfyUI，真实 FFmpeg 和本机数据库。
- [x] 已核对同一 Windows 用户、同一经核验的开放平台授权和完全相同成片下，旧投稿记录补入、配套程序并发、过期审核、旧续传及再次投稿的确认。旧程序、不同 Client ID、重新编码和跨设备不覆盖。
- [x] 复用原投稿结果核对面板，最终投稿回执不明时按页读取候选稿件或核对 BV 号，验证重启、撤权及观察与正式回执分离。已验合成平台。
- [ ] 有合适的本机服务和许可时，另验真实 H3 节点、模型、生成和成片效果。
- [x] 复用现有聊天、执行回合和评论审核界面，独立 B 站本机历史会话、可匹配的已保存草稿、跨日回合与生成记录已验合成数据。只读回看不恢复旧授权。工作站原有私有聊天库和草稿未迁入。
- [x] 独立 B 站在执行回合内主动核对评论回复、评论点赞与取消、弹幕点赞，显示当前观察与本机备注。模拟平台和 Go 分项验证。未改变平台受理计数和原有防重判断。
- [x] B 站本机快照和恢复边界已分项核对。刷新失败保留旧内容，审核页面重载可以查看进度，重启读回已保存草稿，自动互动重启需重新确认，投稿按已保存分片和审核流程继续。未承诺所有任务重启自动恢复。
- [x] 独立 B 站支持[空间清理待核对记录](../../internal/workbench/bilidesktop/cleanup_review_windows.go)按账号分页查阅、明确点击后联网核对和本机备注。合成数据覆盖删除原评论和主动拉黑关系。不根据当前可见性推断原操作结果。
- [x] 独立抖音在[本机互动记录](../../internal/stationui/static/creator-workbench-account.js)中对账号授权范围内的待核对互动逐条查证、继续核对楼中楼和保存备注。仅按合成数据验收，观察不会回填为提交成功。
- [ ] 其他业务待核对回执的人工对账和分项复核。真实受理和平台可见性另验。未升级程序与其他设备不参与本机协调。
- [x] B 站 0.2.71、抖音 0.2.41 源码已补齐批量回复草稿的中断核对。调用模型前保存目标评论和预留版本，保存草稿时与取消、设置变更互斥。进程退出后只按匹配版本补记一次进度，保留取消状态、人工编辑和原审核流程。未完成项由用户点「继续补写」，不自动重调模型或发送。两端各 7 个模拟中断场景和隔离 Edge 审核流程通过，覆盖换源、取消、重启和补写。已纳入 df58ab07 预览包，未接真实平台。
- [ ] 保持浏览优先使用本地数据、显式刷新失败保留旧快照。把页面重载接续与进程重启恢复分开验收。后台任务持久化阶段、游标、账号、取消状态和配置版本后，才能承诺重启续跑。平台真实写入按已有授权和回执执行，发布仍需人工审核。

### 4.2 两种 AI 来源与人格继承

**已确定**　每个工作台分别选择 AI 来源。连接工作站时，只需在工作站配置一次 AI。工作台也可以独立配置 AI，使用独立配置时禁止继承工作站人格。

| 工作台设置 | AI 从哪里调用 | 人格来源 | 工作站退出后 |
| --- | --- | --- | --- |
| 连接工作站，开启继承 | 工作站代为调用，工作台无需填写密钥 | 工作站人格 + 当前工作台角色 | 暂停依赖工作站的 AI 任务，保留本地功能 |
| 连接工作站，关闭继承 | 仍由工作站代为调用 | 仅当前工作台角色 | 同上 |
| 独立配置 AI | 当前工作台保存并调用自己的模型配置 | 仅当前工作台角色，继承固定关闭 | AI 和已就绪的本地功能继续运行 |

**连接模式进度**　独立微信在原「模型与语音」按账号选择，工作站只接文字请求。检查连接不发消息或调用模型。模型授权会话变化后需重新保存，切换来源和继承选项会暂停 Agent。工作站文字模式不接入独立模型密钥、工作站工具、提醒或跨媒体任务。微信原生 0.2.10 的项目操作由本机微信侧核对、调用和收取回执，仅获准私聊的工具说明和结果随文字上下文发往模型。独立抖音的文字回复和应用内聊天使用抖音专属工作站授权。普通对话默认无工具，当前会话确认后可查本人作品，另有评论权限才可查主子评论。主评论仅传昵称和正文，楼中楼附带主评论。应用角色可编辑，工作站人格仅在连接并启用继承时参与，独立配置时禁用继承。已在宿主内分项验证 B 站、抖音与工作站原生微信的继承开关。原生微信沿用现有呼叫名及群规则。关闭继承时不加载主角色文档，原有聊天记录仍保留。B 站独立工作台可在主人允许后通过本机连接起草回复，使用工作站已保存的模型，工作台接收建议、模型名、版本与可用的用量信息。评论起草可带选中评论、主评论、角色及本作品已保存备注，不附带历史。新版应用内聊天单独带入当前会话的近期问答和获准的本轮工具结果。工作站退出、撤销或会话过期后需重新授权并在工作台保存连接。草稿及基本聊天已验，更多工具、队列和平台账号迁移仍待核对。未配置 AI 是初始或待配置状态，仍可登录平台、浏览本地作品和使用无需 AI 的手动功能。平台登录、自动互动、目录与工具授权分别管理，切换 AI 来源不增加权限。

例如，微信沿用工作站 AI 和人格，B 站沿用工作站 AI 但只用账号人设，抖音独立配置 AI。关闭工作站后，抖音仍能生成草稿。微信和 B 站保留原配置，提示重新连接。三个工作台的设置互不改变。

**独立模式进度**　B 站 0.2.17 提供独立设置与模型列表测试。后续版本另支持已授权的自动回复和应用内聊天。手动起草使用应用角色、所选评论及所属主评论和号主备注。独立配置拒绝继承，不带工作站上下文。应用将建议与正在编辑的草稿分开显示，采用后由用户保存。离线快照不含平台账号，草稿暂按本机 Windows 用户、示例或离线文件、作品和评论 ID 区分。登录后的作品、草稿和对话按账号隔离，换号已核验合成数据。

### 4.3 设置页面与调用规则

- 创作者工作台沿用“角色及设置”，微信沿用自己的设置页。提供“连接工作站”和“独立配置 AI”单选项，显示当前生效来源、模型、连接状态和测试结果。工作站普通聊天不添加应用角色选项。
- **连接工作站**　发现本机工作站并由主人授权该应用。显示工作站已配置的可用模型及能力，提供“继承工作站人格”开关和应用角色编辑框。工作站修改模型后，下一次新任务使用新配置。连接不要求复制密钥或重复填写 AI 参数。
- **独立配置 AI**　提供服务商、服务地址、模型、凭据、思考参数及连接测试。凭据按提供商需要填写，使用应用私有存储。界面明确显示“独立 AI 仅使用本工作台角色”，关闭继承且不加载主角色预览。工作站即使同时运行，也不影响该选择。
- **角色合成**　允许继承时，应用角色在本平台的身份表达、创作偏好上优先，主角色补足其余内容。继承关闭或独立配置时，应用角色留空采用中性任务说明。保留群规则、号主备注、真实回复链和本应用授权范围内的业务事实。角色文本不能授予权限。内容识别、结构化提取等无须扮演角色的任务保持中性。
- **能力缺失**　区分模型未配置、工作站离线、连接被撤销、服务商错误、缺少视觉能力和公共工具未安装。独立模式缺少某种模型能力时不调用工作站兜底。已有专用工具可按单独授权调用，界面说明依赖。测试连接默认只检查可用性，涉及真实模型费用时明确标识。
- **切换与返回**　保存前显示影响范围，可先测试候选配置。保存失败保持原配置，成功后刷新生效来源。切回工作站时展示此前的继承选择再确认，避免无提示恢复。独立密钥保留在本应用，允许主人主动清除，任何模式都不复制到另一端。

### 4.4 模型与人格改造入口

| 现有入口 | 需改动的行为 |
| --- | --- |
| [创作者设置](../../internal/stationui/static/creator-workbench.js) 与 [角色存储](../../internal/station/local_creator_persona.go) | 连接模式已改用应用摘要，继承关闭时不取主角色。旧角色文本与显式选择已区分。后续独立模式只读工作台本地配置。 |
| [工作台对话](../../internal/station/local_chat_turn.go)、[应用模型](../../internal/station/local_application_services.go)、[评论生成](../../internal/station/local_creator_automation.go) | 已按连接模式选择是否加载主角色，应用表达偏好优先。B 站独立桌面已在批量起草、自动回复、聊天及本机只读工具核对来源和版本。其他业务和旧会话恢复仍待核对。 |
| [内容理解](../../internal/station/local_creator_understanding.go)、[兴趣分析](../../internal/station/local_bilibili_interests.go)、[消耗统计](../../internal/station/local_creator_usage.go) | 分离模型选择和角色注入。按实际来源统计，独立模式不查询工作站余额，未知费用不按零元展示。 |
| [微信启动](../../desktop/windows/LocalStationRuntime.cs)、[旧配置初始化](../../internal/admin/station_legacy.go)、[目录映射](../../internal/admin/managed_workspace.go)、[微信角色读取](../../internal/admin/persona_document.go) | 旧初始化会在特定条件下由工作站配置创建微信配置，正式目录布局还会把角色路径映射到工作站家目录。独立模式改用微信私有配置、角色和执行环境，连接模式走调用接口。 |
| [应用安装](../../internal/station/local_app_install.go)、[页面路由](../../internal/stationui/assets.go)、[构建脚本](../../scripts/Build-Desktop.ps1) | 将源码安装与可执行包安装区分开。工作台拥有自己的界面、后台、应用内工具和启动入口。单选微信时不捆绑抖音。 |

### 4.5 AI 任务切换、数据与权限边界

1. **每个工作台持有自己的运行设置。** 按应用保存 AI 来源、独立模型配置引用、连接时的继承偏好、应用角色版本和设置版本。按账号隔离会话、任务和回执。密钥与程序包、导出清单、日志分开。连接模式通过经授权的本机接口调用工作站，应用只接收必要结果、用量和错误信息。
2. **所有入口共用同一判断。** 后端按工作台身份和已保存配置计算“实际继承 = 使用工作站 AI 且已授权连接且开启继承”。独立模式拒绝请求中强行开启继承的参数，历史开关也不能越过此判断。禁止通过工作站文件、工具读取、记忆检索、旧系统提示、缓存摘要或重试流程重新带入主角色。不能只隐藏复选框。
3. **分开处理历史与人格。** 原会话、人工草稿、群消息、作品、操作回执继续保留。切换来源后新建模型上下文，隔离带角色的系统消息、摘要和模型会话 ID。新请求按应用、账号和会话权限重新选择必要业务事实。未经授权不把旧工作站对话或私有记忆转交独立提供商。继承人格本身也不开放跨应用记忆。
4. **任务持有可检查的来源记录。** 记录应用、账号、任务 ID、模型来源、模型名、配置与角色版本、有效继承状态和进度，不保存密钥或主角色正文。切换时停止旧任务继续发起 AI 请求，允许取消。旧响应只归入原任务，不覆盖新草稿或触发新发送。断连仅在原连接及版本仍有效时续接未完成部分，否则提示确认。已确认的纯平台操作沿原授权与回执继续，结果未知先核实，禁止重放已成功发送。
5. **每个账号只有一个实际执行者。** 工作站连接已运行的工作台，重复启动只打开已有实例。平台登录、写入节奏、任务队列、发送与回执由应用掌管。工作站退出不结束独立运行的工作台。连接失效时停止新的工作站调用，保留非 AI 操作。工作站、应用和工具之间只交换任务所需数据。

**旧版迁移建议**　先在隔离副本演练，逐项记录原位置、版本、备份校验和恢复办法。创作者工作台默认维持原工作站模型与已有继承行为。微信已有独立配置可能来自用户编辑或早期初始化，不能凭是否存在配置文件判定来源。来源不明时保留原有可用状态，提示主人明确选择再迁移。独立模式不从工作站自动复制密钥或主角色。新模式验收通过后再切换正式入口，避免新旧服务并行处理同一账号。回退要保留切换后新增回执，禁止用旧账本覆盖新结果。

### 4.6 模型调用验收

| 场景 | 可核验结果 |
| --- | --- |
| 仅工作站配置 AI，三个工作台均连接 | 三者无需另填凭据。分别开关继承，合成主角色标记只出现在允许继承且需要角色的模型请求。 |
| 仅安装一个工作台 | 无工作站进程、配置、环境或主角色文件也可启动，使用独立 AI 完成对话和本应用代表任务。三款分别验证。 |
| 独立配置恰好与工作站使用同一个模型 | 仍按独立来源执行。旧继承标记、强制参数、角色预览、重试及记忆查询均不能带入主角色。 |
| 混合模式与断连 | 断开一个工作台不影响另外两个。退出工作站后独立 AI 继续运行，连接模式不向其他提供商发送内容。 |
| 生成中切换、取消、重启 | 原草稿和已接受回执保留，迟到结果不覆盖人工编辑。暂停或恢复有明确进度与原因，不重复提交。 |

2026-12-14 四包复验命令（从开发树执行，使用本机构建且已核对的包）：

```powershell
python -B -X utf8 scripts/test_windows_workbenches_together.py --station dist/previews/BaseStation-Windows-x64-e751c4cb.zip --bilibili dist/previews/App-bilibili-0.2.39-Windows-x64-ed5cb10e.zip --douyin dist/previews/App-douyin-0.2.15-Windows-x64-da6d0942.zip --wechat dist/previews/App-wechat-0.2.8-Windows-x64-dc06427c.zip
```

先用合成账号、模拟模型验证路由与权限，再按授权验证真实模型调用。分别记录工具执行、平台受理、公开可见和终端收到的证据。

## 六、阶段 5　目录、新手安装和更新

### 5.1 新手只需知道把包放在哪里

1. 需要主体时，下载基础包，解压后双击 `AgentHomeStation.exe`。只想用单个工作台或工具时，直接解压该组件，打开随包入口，按提示选择数据目录并授予所需权限。
2. 组合使用时，将工作台 ZIP 放入 `applications`，将公共工具 ZIP 放入 `publictools`。也可在“安装组件”中选包，或登记已有的独立程序目录，无须复制账号和模型。
3. 工作站自动发现并校验，显示用途、版本、目标目录、当前权限和缺失依赖。用户确认所需授权后自动解压、登记和检查。显示“可以使用”或具体待办，提供打开所在目录、重新扫描和查看失败原因的入口。

建议保留熟悉的安装路径，以下为目标示例。启动器名称是建议值。程序包不包含用户的运行数据。

```text
AgentHomeStation/
├── AgentHomeStation.exe
├── 使用说明.txt
├── applications/                     放工作台压缩包
│   ├── 放入应用工作台压缩包.txt
│   └── bilibili/
│       ├── Bilibili.exe
│       ├── app.json
│       ├── tools/                     平台专属工具
│       ├── runtime/
│       └── README.md
├── publictools/                      放公共工具压缩包
│   ├── 放入公共工具压缩包.txt
│   └── project-development-项目开发/
│       ├── Tool.exe
│       ├── plugin.json
│       ├── runtime/
│       └── README.md
├── env/                              仅工作站自身运行依赖
└── data/                             运行后生成，升级时保留
    ├── main_setting/                 工作站自身设置和状态
    ├── applications/<应用ID>/        私有账号、任务和回执
    ├── publictools/                  工具登记、配置和状态
    ├── workspaces/                   主体和各应用工作区
    ├── resources/                     共享素材和模型登记
    ├── voices/                        受管声线
    └── artifacts/                     成品与索引
```

### 5.2 现有目录如何过渡

| 当前容易混淆的位置 | 改造任务 | 迁移核验 |
| --- | --- | --- |
| `applications` 与 `data/applications` | 程序和专属工具放前者，登录、消息、回合、草稿放后者。外部独立安装可登记原数据根 | 仅替换应用程序后仍可访问原数据，卸载默认保留数据 |
| `publictools`、`data/publictools` 与 `data/tools` | 程序与登记分开。盘点历史配置、作业、快照和目录联接，逐项归入有明确用途的工具数据位置 | 清单摘要、启停状态与任务数一致，路径冲突保留双方并提示。未完成迁移前保留兼容读取 |
| `env`、各包的 `runtime`、旧绝对路径 | 清点启动命令、Python、媒体库和模型路径。必需运行依赖随包或明示安装，允许登记已有资源 | 换盘符且移除旧环境引用后冷启动。缺少已登记模型时引导重新定位，避免重复拷贝大型模型 |
| 工作区、成品、资源、声线和临时队列 | 保留成品、模板与临时文件分类。按生产者整理队列归属，运行中工作目录不移动 | 核对成品引用、模板、声线、任务游标与恢复记录。程序升级不覆盖任何原件 |

以[现有发行目录说明](../windows-release-layout.md)和[目录精简计划](../release-directory-simplification.md)为迁移依据。先生成只读引用清单，再对隔离副本演练。目录名称简化不能先于引用迁移和冷启动验证。

### 5.3 安装生命周期

- [x] Windows 同批 ZIP 安装助手。`安装组件.exe` 和 `组件兼容性.json` 放在一起，选择要下载的包，按编号安装到新位置或向已有根目录补装一项。核对清单、归档摘要、可用空间、路径、入口和目标冲突。解压到临时目录后整体切换，不启动或授权任何组件。当前独立包均无必需组件依赖，已支持按声明核对选装依赖，外部模型与服务按说明另备。仍可手动解压。
- [x] 开发机跨盘解压和单工具手动升级、回退演练。仅验程序版本发现及临时数据保留，实际用户数据及活动任务待验，切换故障另见下项。

- [x] 同批 ZIP、已解压目录和已有独立安装支持按清单核对后复制程序文件，检查根目录或单个组件。同 ID 以清单为准，识别标准位置、额外一层、放反目录和协议不兼容。
- [x] 组合根目录内单个工作台或公共工具按程序清单切换版本。检查本机相关进程和程序文件，保留备份，支持恢复前一版本、恢复切换中断、移出和恢复程序。只移动程序目录，不回写账号、配置或回执。切换前后按摘要核验，未启动业务。
- [x] 当前用户可登记同批外部程序目录、解除登记和停用或启用本组合内组件。主机与独立工作台按清单和来源核对。已有原生项目工具停用后拒绝新任务并保留原任务查询和取消。
- [x] 安装助手可识别多层解压误放。选项 14 按同一 Windows 用户、原组合路径恢复应用和工具的登记及停用记录。无法核实的外部项保持停用，未知来源不自动执行。跨账户迁移、登录及执行授权不在恢复范围内。
- [x] 按助手内置清单摘要、批次、文件摘要、可用空间与声明依赖核对，限制解压目录和链接，暂存后切换。选项 3 区分发现、安装、外部登记、停用、待移动、冲突及故障，提示仍需核对的配置。选项 16 单独返回离线自检结果。
- [ ] 真实服务的配置就绪、账号授权和业务可用性另验。目录扫描不读取私人配置，不能只凭安装成功判断可调用。
- [x] 安装助手选项 15 核对已知的本机任务与进程。更新、回退和移出时再次检查。可以等待、复查或稍后再做，已指定的语音与 RVC 本机作业支持确认取消，其他任务由原程序处理。保留手动停用状态。
- [x] 根据清单核对选装、补装和切换时的必需依赖与版本，提示可选依赖变化。恢复原程序前阻止同 ID 外部登记冲突。
- [x] 选项 16 按当前批次清单复制程序后做离线自检。选项 17 在确认更新前做同一检查，失败走原有恢复流程。已用可通过文件核对但不能启动的模拟 EXE 验证原程序、切换记录及独立回执保留。选项 5 仍只更新文件。
- [x] 安装助手支持追加多个工作站数据目录。在检查、更新、回退、移出时核对目录中的插件与项目账本。合成目录测试覆盖正在提交、找不到账本及版本不兼容。模拟切换中断后破坏备份，恢复操作保留切换记录并拒绝损坏文件。补回匹配程序后恢复，后写入的独立回执不变。
- [x] 外部工具、ComfyUI 和 YuE 在提交前登记本机切换保护，未结束时拦截更新、回退、移除及解除登记。原授权下读取旧任务列表时补登记有凭据的活动任务。取消请求不等于任务已结束。无法取得最终回执时，由用户在原服务核实后按完整编号归档，不改业务账本。
- [ ] 核对未打开过的旧任务、其他用户或设备及绕过工作台提交的服务任务。程序切换后验证真实环境与代表业务，涉及配置变化时核对兼容性和恢复，避免旧账本覆盖新增回执。
- [x] 外部工具、ComfyUI 和 YuE 停用后停止新调用，原授权有效时保留查询和服务支持的取消操作。移除前提示受影响的依赖，默认只移除程序或解除外部登记，清理私有数据须另行明确操作。
- [x] 安装助手用 Windows 子进程分别在写入切换记录、备份旧目录、切入新目录后直接退出。重新打开后核验并恢复原文件，保留新增回执。若新程序已经接单，阻止恢复覆盖。正式组合更新可指定 --require-native-login，切换前及重启后核验在线，重连超时按更新事务回退并再次核验。旧版默认仍允许无登录的服务启动。
- [ ] 在隔离机器补验实际断电。记录源位置、备份校验、切换和恢复步骤，不操作正在使用的微信账号。

## 七、阶段 6　Windows 分包和发行验收

### 6.1 候选交付物

| 文件名示例 | 包含内容 | 不随包分发 |
| --- | --- | --- |
| `AgentHomeStation-{版本}-Windows-x64.zip` | 主体、必需运行环境、清单、说明、许可证和安装目录提示 | 选装工作台、选装工具、开发机数据 |
| `App-{应用ID}-{版本}-Windows-x64.zip` | WeChat、Bilibili、Douyin 各一个包，含完整前后端、独立入口、应用内工具及所需运行组件 | 其他工作台、浏览器登录态、聊天数据库 |
| `Tool-{工具ID}-{版本}-Windows-x64.zip` | 每个已通过验收的公共工具单独一包，含入口、运行依赖、示例和资源要求 | 个人配置、凭据、私人声线、无分发授权的模型 |
| `安装说明.md`、`组件兼容性.json`、`SHA256SUMS.txt` | 下载选择表、放置路径、直接使用方法、组件 ID、兼容范围、依赖、大小和摘要 | 本机绝对路径和私有诊断信息 |

从明确的源码版本和允许分发的文件清单组装，禁止直接压缩正式运行目录。构建时校验缺件、意外捆绑、过期路径和私有文件。对照[便携包检查](../../scripts/check_portable_release.py)扩展单组件校验，并使[更新程序](../../scripts/update_windows_release.py)按目标组件选择健康条件，基础包不强制要求微信在线。

### 6.2 验收记录

每项记录包版本、Windows 环境、实际安装组合、步骤、预期、观察结果、证据位置和阻塞原因。未测、模拟通过、本地真实业务通过、平台受理和终端确认分开记录。仅保留合成夹具和脱敏结论进仓库。

| 场景 | 可核验结果 |
| --- | --- |
| 干净机器只装基础包 | 开发机隔离副本已过 1.8a。新机器上仍须验证不借用开发机目录或已有服务，能配置 AI、聊天、保存工作区并重启 |
| 只装工作台或只装工具 | 三款应用分别验证，所有发行工具逐个完成阶段 3 的任务。缺失可选能力不影响其余功能 |
| 组合调用 | 工作站和独立应用各调用同一个公共工具。核对输入授权、处理结果、成品登记与应用投递四个步骤。模拟投递不登记为真实平台成功 |
| 安装后再移除 B 站 | 工作站、微信、其他工具继续运行。B 站动作不再可调用，重新安装后可恢复原配置与回执 |
| 新手换机和更新失败 | 按说明选包、放包、授权、定位模型、更新和回退。至少覆盖含空格和中文的不同盘符路径 |
| 真实发布后的下载 | 另行获准发布后，用具备仓库访问权的账号逐项下载资产，核对文件名、版本、大小、SHA256 和解压启动结果，记录可下载范围 |

**交付边界**　本阶段先形成可复核的本地候选和检查报告。实际发布及下载验证单列待办，未完成之前不能标为已发行。本地隔离构建和验证可以开展。未经另行授权，不替换正式安装、不迁移正式数据、不真实外发或操作平台账号、不构建 Docker 镜像、不发布 Release。等待授权的验收项保持未完成。
