# Windows 开发包目录

## 选择构建内容

在源码根目录运行下列命令。加 `-ShowComponentPlan` 只打印本次将随包构建的应用、工具与环境，不创建输出目录。去掉该参数，指定全新的 `-OutputDirectory` 后才开始构建。

~~~powershell
.\scripts\Build-Desktop.ps1 -ShowComponentPlan
.\scripts\Build-Desktop.ps1 -ShowComponentPlan -WithWeChatApp
.\scripts\Build-Desktop.ps1 -ShowComponentPlan -WithProjectDevelopment
.\scripts\Build-Desktop.ps1 -ShowComponentPlan -WithBilibiliApp -WithWebSearch
~~~

默认构建基础工作站，应用目录和公共工具目录可以为空。`-WithWeChatApp` 仅包含微信应用源码，`-WithWeChatRuntime` 追加原生运行时并自动选择微信适配器，实际构建仍需指定经过核验的运行时目录。抖音需显式指定 `-WithDouyinApp`。需要原有微信组合包时一并指定 `-WithShareReader -WithMediaUnderstanding -WithMusicBridge -WithLegacySpeech -WithWebSearch`。完整更新和旧开发包脚本已显式保留原组合。源码或兼容包入选不代表已经可以独立运行。

## 单独构建一个组件

以下命令在开发树根目录运行。每次使用新的输出目录。加 `-ShowComponentPlan` 可预览选择结果，不编译或写入目录。微信应用可选配 `-WithWeChatRuntime` 和 `-WeChatRuntimeDirectory`，两项必须同时指定。其余单组件命令不与旧组合参数混用。

~~~powershell
.\scripts\Build-Desktop.ps1 -Target BaseStation -OutputDirectory .\temp\preview\station
.\scripts\Build-Desktop.ps1 -Target Application -ComponentId bilibili -OutputDirectory .\temp\preview\applications\bilibili
.\scripts\Build-Desktop.ps1 -Target Application -ComponentId douyin -OutputDirectory .\temp\preview\applications\douyin
.\scripts\Build-Desktop.ps1 -Target Application -ComponentId wechat -OutputDirectory .\temp\preview\applications\wechat
.\scripts\Build-Desktop.ps1 -Target Tool -ComponentId project-development -OutputDirectory .\temp\preview\publictools\project-development
~~~

| 目标 | 入口 | 可实测范围 |
| --- | --- | --- |
| 基础工作站 | `AgentHomeStation.exe` | 工作站服务，应用和公共工具目录为空 |
| 单工作台 | `Bilibili.exe`、`Douyin.exe`、`WeChat.exe` 各自一包 | `--list-tools` 独立发现工具。B 站和抖音可双击打开与工作站共用界面的创作者工作台，微信沿用原有微信管理控制台。B 站也可用 `--comments`。另装并核准项目开发工具后可计算文件摘要，按应用和会话授权列目录、搜索、读取和整理文件，另授执行权后可在独立副本测试程序。B 站和抖音支持独立 AI、工作站 AI 和本机草稿，已接入账号登录，模拟账号通过，真实账号另验 |
| 单工具 | `Tool.exe` | `project.digest` 独立计算文件摘要，可登记项目目录并使用 `server_status`、`server_list`、`server_read`、`server_search`、`server_mkdir`、`server_write`、`server_edit`、`server_delete_preview`、`server_delete`、`server_restore`、`server_copy_preview`、`server_copy`、`server_rename`、`server_move`、`server_windows_process` 和 `server_process_read` |

独立应用和工具为 Windows x64 开发预览。四个文件分别是程序、`app.json` 或 `plugin.json`、`capabilities.json` 和 `README.md`。移动时保留整个文件夹。构建使用 Go 和 Python，预览运行无需全局 Python 或工作站。原生预览使用单独的版本序列，B 站为 `0.2.39`，抖音为 `0.2.15`，微信离线版为 `0.2.0`、原生版为 `0.2.6`，项目开发工具为 `0.1.20`，请勿覆盖正式安装目录或与同 ID 旧适配器混放。工具程序的批准摘要应从可信的构建结果单独取得。

**单独使用抖音创作者工作台**　解压后保留整个 `douyin` 文件夹，双击 `Douyin.exe`。进入「角色及设置 → 管理账号与授权」，在专属 Edge 窗口完成登录，保持窗口打开，回到工作台选择「确认登录并读取公开作品」。按需打开「读取作品评论」。

在「作品与发布」用「同步作品」从首页读取本人公开作品，点「继续同步作品」接着读取。选中作品后点「刷新评论」联网读取。「查看回复」「加载更多」优先读本机，使用「刷新回复」「同步更多」读取平台数据。平台要求验证时，在「账号与授权」打开网页验证，确认后回到原作品重试。该预览提供标题、简介和评论浏览，未开放互动写入或发布。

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

**避免重复投稿**　本机按当前账号和成片内容核对独立工作台的投稿记录。遇到重复提示先核实原稿，确认仍要重发时再勾选确认。内置工作台、其他设备和重新编码的成片不在本版核对范围。标记由当前 Windows 用户加密保存在 `douyin/PublicationHistory`。

上传时会临时再复制一份成片。视频副本和含标题、简介的任务库按账号保存在 `%LOCALAPPDATA%/AgentHome/Workbenches/douyin/Library/Publications`，未加密。请预留视频所需的磁盘空间，升级时保留该目录，不要随程序转发。

**升级与回退**　退出抖音工作台，把新包解压到另一个目录，保留旧版文件夹。使用同一个 Windows 用户打开新版，核对作品、草稿和模型设置。如需回退，先退出新版再打开旧版。0.2.1 可继续编辑评论草稿，查看聊天记录需要 0.2.2 或更新版本，编辑成片草稿需要 0.2.14 或更新版本。回退前先核对未完成的发布任务，关闭发布授权。回执核对需使用 0.2.15 或更新版本。不要移动或删除用户数据目录。

工作站模式的抖音聊天需要支持该功能的基础包。若能生成评论草稿但不能聊天，请在工作站「角色与模型」查看抖音授权说明。若只提到文字回复，请更新工作站，重新允许抖音连接，再到抖音「角色及设置」保存连接。独立 AI 无需更新工作站。

在「总览与聊天」输入消息。未登录时也可以讨论创作。选择「读取本机作品」并确认，当前模型才可查询本机已同步的公开作品。开启评论读取后，还可查询主评论和楼中楼。模型会收到查询结果，生成可能产生费用。要补充未同步内容，请到「作品与发布」手动刷新。

仅对话和允许查询的会话各自保留记录。切换模型来源或角色会开启新会话，旧会话可在「历史会话」只读查看，内容不会自动加入新对话。

点评论下的「回复」写草稿，或用「AI 回复」起草。生成会把评论昵称、正文、相关主评论和角色信息交给所选模型，可能产生费用。核对后点「采用到草稿」，修改并「保存草稿」。保存草稿只写入本机。只有点击「发送」并确认才会提交到抖音。可在「总览与聊天」按日期查看消耗，未计价的用量不代表免费。

AI 设置、对话、评论草稿和用量记录由当前 Windows 用户加密，放在 `%LOCALAPPDATA%/AgentHome/Workbenches/douyin/Private`。

账号状态、作品、评论、通知缓存及互动记录位于 `%LOCALAPPDATA%/AgentHome/Workbenches/douyin/Library`，由 Windows 当前用户加密。登录窗口使用其下独立的 `Profiles` 目录，浏览器资料由 Edge 管理。切换账号启用新目录，评论读取需重新授权。断开会解除工作台绑定，原浏览器资料和快照仍保留。请勿复制私有目录到程序包。

**单独使用 B 站创作者工作台**　解压本地预览 ZIP，保留整个 `bilibili` 文件夹。打开文件夹并双击 `Bilibili.exe`，会使用本机 Microsoft Edge 打开应用窗口。无需配置工作站或安装 Python。先点「查看示例」试用，或将独立版或新版工作站导出的离线评论 JSON 拖入窗口。进入「作品与发布」，左边选作品，右边按时间或热度查看评论。点「查看回复」展开楼中楼，点「加载更多」继续阅读。文件由本机读取，关闭后重新选择。可选中主评论或楼中楼撰写草稿，点「保存草稿」后再次打开同一评论可读回。离线快照无账号信息，当前按 Windows 用户、示例或离线文件、作品和评论 ID 保存。

**连接本人账号**　在「角色及设置 → 管理账号与授权」用哔哩哔哩 App 扫码并确认，或导入本人 Cookie。进入「作品与发布」，点「刷新作品」，选择视频后点「刷新评论」。重新打开、切换排序和展开回复只读取本机缓存。同步不完整时会提示并保留上次成功的结果。「刷新账号状态」可联网核验登录。
账号凭据及缓存正文由 Windows 当前用户加密保存在 `%LOCALAPPDATA%/AgentHome/Workbenches/bilibili/Library`，索引含 UID 和作品编号。断开账号会移除本机登录凭据，已同步内容和已保存草稿仍保留，重新连接同一账号可读回。离线评论文件和示例只能保存草稿。本版暂不发布作品。

点「刷新作品」会一并缓存可用封面。打开本人视频可查看简介、编辑「号主备注」并保存到本机。点「播放预览」才会联网读取视频，播放需要平台返回支持的 MP4，视频本身不保存在本机。断网时可查看已缓存封面、评论和备注。点「导出离线评论」可将评论另存为 JSON，文件不含备注或草稿。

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

**独立 AI**　打开「角色及设置」，选择 DeepSeek 或 OpenAI 兼容接口，填写服务基础地址、模型名称、密钥和本工作台角色。远端须用 HTTPS，本机免密服务可用 `http://127.0.0.1:端口/v1`。「测试连接」只访问模型列表。点「AI 回复」「生成建议」或确认批量生成时会将当前评论的昵称、内容、所属主评论正文、该作品已保存的号主备注和应用角色发给独立模型，可能产生费用。核对后点「采用到草稿」，修改并保存。草稿和密钥在当前用户的 `%LOCALAPPDATA%\AgentHome\Workbenches\bilibili\Private` 目录加密保存。切换地址不能自动沿用已有密钥。

**连接工作站**　使用支持「独立工作台连接」的 Windows 工作站，在「设置 → 角色与模型」保存模型和密钥，点击「允许 B 站连接」。同一 Windows 用户打开工作台，在「角色及设置 → AI 来源」选择「连接工作站」，按需勾选「继承工作站人格」并保存。工作台角色优先。测试只查询授权和模型名。主人撤销连接、会话失效或工作站退出后，重新授权并保存连接即可恢复。断开后可手写草稿。工作台不自动换用其他服务。此授权信任同一 Windows 账号下能读取连接凭据的本机程序，请只在可信环境开启。

~~~powershell
python -B -X utf8 scripts/check_portable_release.py --component-root .\temp\preview\applications\bilibili
python -B -X utf8 scripts/check_portable_release.py --component-root .\temp\preview\publictools\project-development
.\temp\preview\applications\bilibili\Bilibili.exe --list-tools
~~~

单工作台检查时，缺少可选的项目开发工具会显示警告。组合检查用 `python -B -X utf8 scripts/test_windows_component_tasks.py`，会在临时目录从源码构建四个预览，分别测试独立运行和移动后的组合调用。正式分发及平台业务另行验收。

## 组件清单和离线检查

新构建的 `manifest.json` 记录工作站启动器和服务端的 SHA-256。接入接口版本从 `0.1.0` 起，与宿主协议编号 1 分开维护。更新后必须核对两个程序都与候选一致。旧版缺失接入版本或程序摘要已变化时，依赖该版本的应用显示 `host_check: unknown`。该版本只描述接入接口，不代表发行版本。

应用和工具沿用包内的 `app.json` 或 `plugin.json`。根清单用相对路径和描述文件摘要引用完整文件索引。每项记录权限、所属数据分区、升级策略及从 `capabilities.json` 读取的各项实现和发现声明。升级按索引替换程序，保留私有数据。Python 工具另核对 `runtime/python/runtime-manifest.json` 及其索引文件。模型和用户配置不属于这个索引。

- `source_only` 表示工作台源码或未绑定入口。即使应用内已有适配器，也不能据此独立启动工作台。
- `host_adapter` 表示当前需要宿主提供接口。包内有 Python 也可能需要宿主授权或服务。
- `standalone` 需要描述文件显式声明，例如 `"standalone": {"mode": "cli", "entrypoint": "bin/tool.exe"}`。支持 `desktop`、`cli`、`stdio`，入口须列入文件索引并通过 Windows x64 程序头检查。此标记只说明交付形式。仍需验证权限、运行环境和真实业务。

`dependencies` 和 `optional_dependencies` 都按公共工具 ID 引用。每组可用旧式字符串数组或对象数组，例如 `[{"id":"project-development","version":">=0.2.5 <1.0.0"}]`。同一组不能混用两种格式。必需项缺件、版本不符或循环会阻止写入发行清单。可选项缺失或不兼容会报告警告。同类组件 ID 冲突时两份都不选。

在开发环境运行以下命令。第二条仅读取指定工具目录，不需要工作站进程或数据目录。报告含本地诊断路径，请保存在发行目录外。

~~~powershell
python -B -X utf8 scripts/check_portable_release.py --release-root <工作站目录>
python -B -X utf8 scripts/check_portable_release.py --tool-root <公共工具目录> --json <报告路径>
~~~

### 工作台原生工具发现

微信独立预览保留 `wechat` 整个目录，双击 `WeChat.exe`。使用本机 Edge 打开原有微信控制台。可在总览的流程画布编辑保存，重开继续使用。私有数据位于 `%LOCALAPPDATA%/AgentHome/Workbenches/wechat`，与正式账号分开。离线包不含微信原生服务，不能登录或收发消息。原生包内置独立服务，首次打开显示未登录。已核验空账号启动、账号状态和退出。使用模拟平台和模型验证了授权私聊、群聊、执行回合、投递回执和取消。关闭角色引擎时，在「活动 → 执行回合」内取消模型仍在生成的回复，可阻止其提交。已提交的消息仍可能送达。真实扫码登录和收发尚未核验。0.2.3 原生预览可在「设置 → 模型与语音」选择独立配置或连接工作站。先在配套工作站保存模型并允许微信连接，按账号检查连接、选择是否继承工作站人格、保存并应用。切换后核对回复范围，手动启动 Agent。工作站模式限文字回复，角色引擎记录单独保存。独立模式无法继承工作站人格。0.2.4 已在合成平台验证主号使用工作站、小号独立配置及同时重启。切换来源会暂停当前账号，重新启动 Agent 后可按原编号核对已提交、仍在等待回执的文字回复。只转移核对所需信息，旧正文留在原目录。未确定的回执不能当作发送失败，请先查「活动 → 执行回合」。旧版无法识别工作站授权，回退前先切回独立配置并暂停。升级或回退前关闭窗口并备份私有数据，不要覆盖正式微信目录。

0.2.6 搭配支持传回模型故障信息的新版基础工作站使用。文字回复遇限流或临时服务故障，可在「活动 → 执行回合」查看等待原因与下次重试时间。重启后沿用等待时间，仅在原账号、工作站授权、模型和人格版本仍有效时续接。认证失败请先检查模型配置。若出现“工作站待重连”，核对连接、授权和模型来源后重新保存并启动。更换授权或切换 AI 来源后，先人工核对旧回合，旧任务不会自动转给新来源。旧工作站无法提供模型重试信息。

0.2.5 沿用总览的状态栏。若提示另一工作台正在处理，请先停用另一端的 Agent，再在这里启动。两端都需要更新管理端和原生服务，且在同一 Windows 用户下运行。不同账号可同时启用。正常重启保留本端处理进度，跨端接管后仅自动处理新消息。请人工检查交接空档。身份无法确认时核对版本和登录，换号请使用新的账号目录。旧版无互斥保护，请勿与新版同时启用同一账号。

开发者可按[原生客户端说明](../components/native-client/README.md)准备已核验的 Windows x64 原生预览目录，包含 `windows-native-manifest.json`。示例中的路径替换为本机实际目录。

~~~powershell
.\scripts\Build-Desktop.ps1 -Target Application -ComponentId wechat -WithWeChatRuntime -WeChatRuntimeDirectory 'D:\已核验组件\windows-x64' -OutputDirectory .\temp\preview-native\applications\wechat
~~~

构建时按 `scripts/wechat_native_windows_x64.json` 和原生清单双重核对摘要。本版使用静态链接 OpenSSL 的 GNU 构建，程序内含 wx.exe，许可和声明见包内 README。只接受当前已核准版本。独立包不携带已有登录、工作站配置或旧 wechat-admin.exe。运行时只启动自己的服务，使用私有目录下的 `Private/native` 和临时回环端口。正常关闭回收展开的程序，异常中断可能在 Private 下留有 `wx-runtime-` 临时目录。请勿与旧版共用原生服务或复制登录文件。

在开发树单独编译 B 站入口可使用以下命令。抖音或微信需把 `-tags workbench_bilibili` 分别改成 `-tags workbench_douyin` 或 `-tags workbench_wechat`，将 `main.applicationID` 改成 `douyin` 或 `wechat` 并调整输出文件名。生成可移动目录请使用上文的单组件构建命令。

~~~powershell
go build -trimpath -tags workbench_bilibili -ldflags "-X main.applicationID=bilibili" -o .\temp\Bilibili.exe ./cmd/application-workbench
.\temp\Bilibili.exe --list-tools --tool-root "D:\我的工具\publictools"
~~~

省略 `--tool-root` 时，独立目录从 EXE 旁的 `publictools` 查找。放在 `applications/<应用目录>/` 时从与 `applications` 同级的 `publictools` 查找。默认目录不存在时返回空列表，明确指定的目录不存在时返回错误。移动后可以重新指定位置，不读取工作站登记库或系统 Python。

结果中的 `tools` 是通过索引和必需依赖检查的候选，包含交付形式、声明权限及能力状态。`issues` 按目录报告重复、损坏或依赖问题，`optional: true` 表示可选项。返回清单不意味着已授权执行。单个坏包不会使其他无关工具消失。

### 工作站批准独立项目开发工具

1. 把包含 `Tool.exe`、`plugin.json`、`capabilities.json`、`README.md` 的整个文件夹放进工作站的 `publictools`。同一个工具 ID 只保留一个目录。保留旧版时，将它移到扫描目录外。不要把私人数据放进工具包。
2. 主人登录工作站，在工具列表打开「项目开发」。核对当前版本及程序、清单的 SHA-256。请与可信构建记录比对。只批准你信任的本机程序，工作站以当前用户身份运行它。
3. 在「独立工具 · 项目目录授权」中勾选入口。主聊天使用家目录下的 `projects`，B 站和抖音分别使用 `Workbenches/bilibili/projects`、`Workbenches/douyin/projects`。应用还要完成登记并启用。未准备好时，先检查家目录和文件授权。
4. 默认只读。需要写入时，使用 `0.1.20` 工具，在相应入口分别勾选「建目录」「新建文件」「编辑文件」「可恢复删除文件」或「原位恢复文件」。处理目录需要另选目录权限，详见下文。例如只给 B 站勾选新建文件，B 站可在已有目录创建文件，不能通过这个工具覆盖原文件或建目录。确认信任后点击「批准只读接入」或「批准所选读写权限」。每次保存都会替换整份选择。换授权后可在「旧授权下的写入任务」核对原回执，无法继续写入或恢复原件。
5. 在已选入口新发起一次请求，例如「用独立项目开发工具列出 projects 中的文件」。有新建权限时，也可以试「用独立项目开发工具在 projects 中新建 测试.txt，内容写入 你好，再读取并比对」。已存在同名文件时换个名字。编辑必须提供原文件完整 SHA-256，冲突时重新读取。原有家目录工具与 Python 适配器的授权单独管理。微信和后台续办不使用这份批准。
6. 换包前先核对原任务及未完成上传，再点「停用独立工具」。缺件、同 ID 冲突、内容变更、目录被替换时会拒绝调用，仍可撤销旧批准。替换后刷新并重新核对版本。回退时也请先停用，移出新目录，放回完整的旧包后再重新核准。请勿用旧包打开新版私有任务目录。

工作站前台的 Agent 可按当前授权发现以下入口。

| 入口 | 用法 |
| --- | --- |
| `project_workspace_query` | 查授权、列目录、分段读取和搜索。编辑或删除前用 `server_read` 加 `include_sha256=true` 获取原文件完整摘要。用 `server_delete_preview` 核对目录回收清单或已获准的永久删除目标。 |
| `project_workspace_change` | 只列出本入口获准的写操作。参数格式沿用下文的 `server_mkdir`、`server_write`、`server_edit` 和文件或目录 `server_delete`、`server_restore`，传 `operation` 和 `parameters`。路径从本入口项目根开始。新建和编辑可传 `upload` 分段提交，按 `continuation` 续写。工作站绑定调用方和任务号。 |
| `project_workspace_task` | 用之前返回的 `task_id` 查看同一入口、同一批准版本下仍可见的任务回执。`action` 默认为 `status`。工具自 0.1.17 起还支持 `cancel` 和 `recover`。重启后仍可查询，恢复原请求不会重新写入。历史回执只说明原任务的结果，如需确认当前内容请重新读取。 |

工作站写入使用 `--station-commit` 双向确认。工具在提交目录、文件或已确认的分段进度前发起确认，工作站复查登录、来源、入口和授权后回答，工具在锁内复核目录登记。工作站接到回执后再核对任务账本和新成品。终端独立使用仍按以下单请求示例操作。异常中断后结果未确认时，请先查任务并检查目标，勿直接重做。

### 通过工作站删除和恢复单个文件

「可恢复删除文件」和「原位恢复文件」分别授权。0.1.17 及更早的项目工具不提供这两项工作站授权。若希望 Agent 能把文件恢复到原位，**请在删除前为同一入口同时勾选两项**。后续重新批准会换用新会话，旧任务号无法在新会话恢复。只授予新建或编辑不会获得删除权。

1. 确认要删除的普通文件。用 `project_workspace_query` 的 `server_read` 查询完整 SHA-256。将相对路径 `path` 和摘要 `expected_sha256` 交给 `project_workspace_change` 的 `server_delete`。工具在项目外保存并回读副本，确认无误后移除原件。此操作不需要授予永久删除权。
2. 保存删除成功的 `task_id`。也可在「查看写入任务 → 查询结果」查回原任务号、路径和摘要。恢复时用 `server_restore`，参数沿用原路径和摘要，`restore_id` 填原删除任务号。如果有人在原路径放入了同名文件，先核对并另行保存，恢复操作不会覆盖它。恢复成功后工具移除这份私有副本。
3. 进程中断且结果不明时，先确认原进程已退出，再点「核对中断」。核对不会再次删除文件。若原件和副本有冲突，请保留现场。
4. 停用或更换批准后，主人可按下方步骤核对旧删除记录。副本仍在且核验通过时，页面给出相对工作站数据目录的位置、大小和摘要。需要取回时，将该文件**复制**到空闲位置并核对摘要，保留私有副本。若将要清除来源会话，请先取回所需文件。

### 通过工作站核对和回收目录

从项目工具 0.1.19 开始，在同一入口勾选「可恢复删除目录」和「原位恢复目录」，再批准。文件权限不会扩展到目录。若只授权删除，后面改选恢复会换用新的批准，Agent 无法恢复旧任务。项目目录和工作站私有副本须在同一卷。跨卷时操作会停止，原目录保留。

1. 在 `projects` 下选择一个测试目录。默认只处理空目录。若要回收非空目录，先为这个入口勾选「允许递归处理目录」。请让 Agent 先列出要回收的目录和内容，等你核对后再删除。
2. 用 `project_workspace_query` 的 `server_delete_preview` 预览。例如空目录传 `{"path":"测试","recursive":false,"limit":20}`。处理整个目录树时明确传 `recursive=true`。用返回的 `continuation` 继续查到末页。清单包含目录本身。若文件有变动，请重新核对。
3. 将预览的 `path`、`directory` 和 `expected_sha256` 原样交给 `project_workspace_change` 的 `server_delete`。操作成功后保存回执的 `task_id`。恢复时沿用三个参数，增加 `restore_id` 填原删除任务号，调用 `server_restore`。原位置已被占用时先核对，恢复不会覆盖已有内容。
4. 中断后先确认进程已经退出，再用「核对中断」检查两处位置及完整清单。核对不会重做移动。若已更换批准，主人可从旧任务页查看核验通过的副本位置。需要取回时请将整个目录复制到空闲位置，再逐项核对内容。

### 通过工作站预览和永久删除

**永久删除后没有副本，无法用原任务恢复。** 日常清理请优先选可恢复删除。项目工具 0.1.20 起，主聊天、B 站和抖音可以分别授权。旧版、文件回收、目录回收和普通递归授权均不会启用永久删除。此处的权限会持续到停用或更换批准。

1. 在「项目目录授权」找到需要的入口，按需勾选「永久删除文件」或「永久删除目录」。目录权限默认只允许永久删除空目录。需要处理非空目录时，再勾选「允许递归永久删除」。核对所选入口并勾选「我了解永久删除无法恢复」，确认信任工具后保存。
2. 先让 Agent **只预览，列出路径、项目数和大小**。`project_workspace_query` 的 `server_delete_preview` 不修改目标。预览普通文件可用 `{"path":"测试.txt","permanent":true,"file":true,"recursive":false}`。预览整个目录可用 `{"path":"临时目录","permanent":true,"recursive":true,"limit":20}`。目录本身算一项，按 `continuation` 查到末页。
3. 确定不需要恢复后，明确告诉 Agent 要永久删除的目标。`project_workspace_change` 的 `server_delete` 必须传 `permanent=true` 和同一入口预览的 `path`、`expected_sha256`、`confirmation`。目录还要原样传入 `directory`。预览确认值用来核验目标和清单。执行时工作站逐项自动复查授权，不会逐个弹窗询问。
4. 在「查看写入任务」按原任务号查询结果。取消、撤权或中断不会还原已经移除的项目。只把回执 `manifest` 已确认的条目计为移除。部分完成时按提示重新预览余项，重新确认后再提交。状态不明时，等原进程退出后用「核对中断」，仍无法核实就保留现场。停用后可在旧任务中查询仍有来源记录的已确认清单。

### 查询写入任务和处理意外退出

进入「项目开发」的「项目目录授权」，在已批准写入的入口点「查看写入任务」。列表显示原请求时间，点「查询结果」查看操作、路径和处理进度。需要更早的记录时点「更早的任务」。清除来源会话、停用或重新批准后，原任务不再出现在当前授权的列表。建议先处理未完成的任务，再更换版本或调整授权。

- **停止在途写入**　点「请求取消」后继续查询，直到显示「已取消」或其他最终结果。已经提交的内容会保留。分段传输的已保存部分需要沿用原上传编号，按[分段写入说明](#跨进程分段写入)继续或放弃。
- **核对意外退出**　确认原工具进程已退出，且新建、编辑、删除或恢复仍显示结果待核对时，勾选确认并点「核对中断」。工具核验最终改名记录，可以恢复移开的原件或确认已就位的新文件。缺少记录、授权已变或目标冲突时，请保留现场，不要重发写入或手动删除备份。
- **使用旧工具**　0.1.16 支持查询。更换程序需要重新批准，请勿靠升级工具来处理上一版留下的任务。

### 更换授权后核对旧任务

1. 主人登录工作站，打开「项目开发 → 项目目录授权 → 旧授权下的写入任务」。选择主聊天、B 站或抖音对应的「查看旧任务」。同名文件也要先核对原入口、时间、工具版本和任务号。
2. 点「核对旧任务」，查看原操作、相对路径和当时记录的进度。这里不会启动旧程序、访问项目文件或向模型提供旧任务。若结果不明，保留原件、备份和任务数据。需要恢复原件时，应在停用前通过当前授权的「核对中断」处理。
3. 放弃旧的分段新建或编辑时，找**首次写入分段的任务**，核对私有暂存的实际字节数。确定不再续传，勾选后点「确认清理暂存」。仅清除这笔传输的暂存正文，保留历史记录。更换登录、变更授权或暂存内容后需重新预览。
4. 传输仍在运行、最终改名待核对、暂存不匹配或缺少首次任务证明时，不提供清理按钮。请勿手动删除临时文件。若已清空原会话、更换主人或家目录授权身份，可能无法查回。旧版已丢失批准依据的记录不会根据文件名自动认领。

### B 站离线评论

在独立版或支持导出的工作站中，进入 B 站工作台的「作品与发布」，同步本人作品列表与评论，选中作品，点击「导出离线评论」。文件中有昵称、正文、评论编号、时间和点赞状态，请保存在个人目录。文件不含账号凭据、头像、图片或草稿。它记录最近一次作品评论同步快照，并应用导出前本机已记录的删除和点赞变化。单独刷新某个楼层得到的增量不在其中。

单独打开 B 站程序所在目录，在 PowerShell 中把路径换成刚保存的文件。阅读无需工作站、登录或公共工具。

~~~powershell
.\Bilibili.exe --comments --input "D:\我的评论.json" --sort hot --page 1 --page-size 20
.\Bilibili.exe --comments --input "D:\我的评论.json" --root 12345
~~~

`replies` 是当页数据。默认主评论按时间倒序，`hot` 按点赞数排序。用主评论的 `rpid_str` 替换第二行的 `12345` 后按原序显示楼内回复。`page.count` 是当前列表的总条数，`page.next_page` 存在时可继续翻页。离线文件为普通 JSON，可被编辑，仅供本机阅读，不能据此证明平台账号、授予操作权限或确认平台回执。

### 本机任务协议 v1

独立入口从标准输入读取一个 JSON 请求，读到 EOF 后输出一个 JSON 回执。以下为开发验证命令。只对自己选定的样例文件执行，另选私有目录存放账本。

~~~powershell
go build -trimpath -o .\temp\Tool.exe ./cmd/project-tool
$request = '{"protocol":1,"task_id":"check-01","caller":"local-owner","tool":"project-development","action":"submit","operation":"project.digest","resources":["input"],"parameters":{"offset":0,"page_bytes":1048576}}'
$request | .\temp\Tool.exe --input "D:\样例\视频.mp4" --state "D:\工具数据"
'{"protocol":1,"task_id":"check-01","caller":"local-owner","tool":"project-development","action":"status"}' | .\temp\Tool.exe --input "D:\样例\视频.mp4" --state "D:\工具数据"
~~~

- `submit` 指定调用方、任务 ID、操作、资源引用和操作参数。计算单文件摘要时，主人在命令行显式选择文件，JSON 只能引用 `input`。此处 `caller` 是本机调用来源标签，用于隔离请求键，不授予账户权限。实际接入还须由调用方验证当前身份、账号和授权。
- `project.digest` 按字节计算 SHA-256。可指定非负 `offset` 和 `length`，默认从开头到文件末尾。越界会拒绝。正整数 `page_bytes` 控制本次处理量，`timeout_ms` 是处理时间预算，按块检查。默认处理整个请求范围。内部每 1 MiB 核对进度和取消状态，范围不随内部块大小改变。
- `effective_parameters` 记录生效参数。进度给出单位、起点、已处理量和请求总量。`artifacts` 中的字节数与摘要仅覆盖当次实际处理段。分段摘要不能拼接成整文件 SHA-256。需要完整摘要时不传分页参数。
- `partial` 表示本次有已核验的结果且还有剩余。新建任务 ID，把 `continuation` 整个对象作为下一次的 `parameters`。其中 `resource_version` 绑定本机路径、文件标识、大小和修改时间等元数据，变化后须重新选择范围。版本检查本身不能证明文件内容相同。
- `status` 和 `cancel` 只传协议、调用方、任务 ID、工具和动作。取消请求已登记时 `cancel_requested` 为真，收到 `cancelled` 才能确认停止。进程中断可能留下 `in_progress_or_unknown` 或 `needs_review`，应查看原任务及产物，避免再次提交副作用。
- 相同调用方和工具下，原 ID 绑定输入参数、授权版本、程序和配置。重试复用原账本，改变请求会报冲突。错误通过 `error_code` 区分。主人的选择和授权来自运行入口，摘要请求中不能指定程序路径、数据目录或任意文件名。
- 原生工作台入口支持 `--project-task --tool-root <目录> --approved-sha256 <主人独立核准的程序摘要> --input <样例文件> --state <私有目录>`。请求中的调用方应改为绑定的应用 ID。工具目录需要带 CLI 入口的项目开发包，旧源码包不适用。接入方会复核程序、任务、处理范围、续办位置和输入字节摘要。此命令用于本机主人直接操作，尚未接到平台账号、AI 调度或图形界面。

### 在项目目录内查询、搜索和分段读取

在 Windows 上将项目文件和私有数据分开放置。示例使用 `D:\示例项目` 与 `D:\工具数据`，目录不能相同或相互包含。只登记愿意让当前调用方读取的项目内容。私有状态目录中的 `project-grants.json` 存有真实路径与授权，移动或备份时请妥善保管。命令行由本机主人操作，不能用来防范能自行运行本机程序或改写授权文件的其他进程。

~~~powershell
$state = "D:\工具数据"
.\Tool.exe --state $state --grant work --directory "D:\示例项目" --allow list,read,search
[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)
$OutputEncoding = [Console]::OutputEncoding
$q = @{protocol=1; caller="local-owner"; task_id="query-1"; tool="project-development"; action="query"; operation="server_status"; parameters=@{}}
$q | ConvertTo-Json -Compress | .\Tool.exe --state $state
$q.resources = @("work")
$q.operation = "server_list"
$q.parameters = @{path="."; limit=20}
$q | ConvertTo-Json -Compress | .\Tool.exe --state $state
$q.operation = "server_read"
$q.parameters = @{path="文档/说明.txt"; page_bytes=65536; encoding="utf8"}
$q | ConvertTo-Json -Compress | .\Tool.exe --state $state
~~~

- `query` 即时查询，每次核对当前授权，使用相同 ID 也会重新查读。查询结果不进入任务账本。`server_status` 返回当前可用的根 ID、授权版本及操作。根内路径从 `.` 开始，子项用 `/` 分隔。`server_list` 需要 `list` 权限，`server_read` 需要 `read` 权限，互不附带。`server_search` 另需 `search` 授权。列表、读取、搜索都在 `resources` 传一个根 ID。明确禁止绝对路径、上跳、目录联接及硬链接文件。工具会跳过已识别的私有文件名，无法识别任意命名的敏感内容。
- 根列表默认每页 32 项，目录列表默认 200 项，可传正整数 `limit`。文件可指定非负 `offset`、`length` 和正整数 `page_bytes`，按字节计算。每次默认读 64 KiB，返回页内实际字节数及 `page_sha256`。正文默认按字节是否为有效 UTF-8 选择 `utf8` 或 `base64`。二进制建议指定 `base64`，文本指定 `utf8` 时分页避开不完整的末尾字符，页大小应足以放下一个字符。
- 收到 `partial` 后将 `continuation` 整体传入下次 `parameters`，保留原根 ID。授权、目录列表或源文件版本变更后请重新查询。可传 `--authorization-version` 固定本次操作的授权版本。`resource_changed`、`not_found`、`access_denied` 分别表示原版本失效、目标不存在和没有可用授权。响应页要在内存中编码，较大文件请分段查读。
- 让工作台访问前，先用 `.\Tool.exe --state $state --grant work --caller bilibili --session demo --allow list` 将目录授权给应用与指定会话。可换成 `douyin` 或 `wechat`。工作台以 `--project-task --approved-sha256 <核准摘要> --state <私有目录> --session demo` 调用，查询的 `caller` 改为工作台 ID，省略 `--input`。应用只接受已声明、已批准的程序，并按调用前的权限版本独立检查返回内容。当前会话代号由本机主人选择，尚未绑定在线身份。
- 运行 `.\Tool.exe --state $state --revoke work --caller bilibili --session demo` 撤销一个会话。运行 `.\Tool.exe --state $state --revoke work` 撤销整个根。主人收窄权限后再恢复，已清除的会话权限需要重新授予。

### 搜索文件名和内容

沿用上面的 `$state`、`$q` 和 `work` 目录代号。只想让工作台查文件名时，可以只给该会话 `--allow search`。查正文需要 `--allow read,search`。每次 `--grant` 都会替换对应范围的权限，已有的权限要一并列出。

~~~powershell
$q.operation = "server_search"
$q.parameters = @{path="."; mode="name"; content=".txt"}
$q | ConvertTo-Json -Compress | .\Tool.exe --state $state

$q.parameters = @{path="."; mode="content"; content="示例"; limit=20; exclude_dirs=@("node_modules")}
do {
    $page = $q | ConvertTo-Json -Depth 6 -Compress | .\Tool.exe --state $state | ConvertFrom-Json
    if ($page.state -eq "rejected") { throw $page.error_code }
    $page.result.matches | Format-Table path, line, offset, length
    if ($page.state -eq "partial") { $q.parameters = $page.continuation }
} while ($page.state -eq "partial")
~~~

- `path` 默认为根目录 `.`，递归查找。`mode=name` 只匹配文件名，返回相对路径。默认 `mode=content` 也可直接指定单个文件。按字节精确匹配，区分大小写，保留重叠结果。`content` 默认传 UTF-8 文字，搜索任意字节串时设置 `encoding=base64` 并传入标准 Base64。
- 正文命中给出从 1 开始的行号（按 LF 计数）、从 0 开始的字节偏移、长度和文件版本。将单个命中的 `path`、`offset`、`length`、`resource_version` 四个字段作为 `server_read` 的参数，可核对原版本对应内容。
- 默认每页最多返回 100 个匹配、检查 1000 个文件、扫描 8 MiB 正文。可改 `limit`、`max_files`、`page_bytes`，后两项设为 0 取消该项分段边界。`bytes_scanned` 表示本页已处理字节，`total_bytes` 和 `total_matches` 为累计值。空页也要按 `partial` 继续。保留路径、匹配内容、编码和目录过滤条件，允许调整分页大小。
- `exclude_dirs` 按目录名排除子树，不区分大小写。默认搜索全部可见文件，私有名称和链接仍受访问规则限制。检查 `coverage_complete`、`skipped_entries`、`excluded_directories` 判断覆盖情况。目录按当前内容遍历，已走过的子树不会被重新扫描。游标校验当前目录分支和正在续读的文件，项目在搜索期间有变动时建议从头重查。按 Ctrl+C 可中断，继续时重提交最后一个未完成页的参数。

### 建目录、新建文件和按摘要修改

在独立工具目录打开 PowerShell。下面的例子在临时目录新建一个项目和一份独立的授权记录，不会修改已有的项目授权。结束时会显示测试目录，方便核对文件。

~~~powershell
[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)
$OutputEncoding = [Console]::OutputEncoding
$demo = Join-Path ([IO.Path]::GetTempPath()) ([guid]::NewGuid().ToString())
$state = Join-Path $demo "工具数据"
$project = Join-Path $demo "示例项目"
New-Item -ItemType Directory -Path $project | Out-Null
.\Tool.exe --state $state --grant work --directory $project --allow read,mkdir,create,edit
$q = @{protocol=1; caller="local-owner"; task_id="dir"; tool="project-development"; action="submit"; resources=@("work"); operation="server_mkdir"; parameters=@{path="草稿/第一版"; parents=$true}}
$q | ConvertTo-Json -Compress | .\Tool.exe --state $state
$q.task_id = "new"
$q.operation = "server_write"
$q.parameters = @{path="草稿/第一版/说明.txt"; content="初稿"}
$r = $q | ConvertTo-Json -Compress | .\Tool.exe --state $state | ConvertFrom-Json
if ($r.state -ne "completed") { throw $r.error_code }
$q.task_id = "edit"
$q.operation = "server_edit"
$q.parameters = @{path="草稿/第一版/说明.txt"; expected_sha256=$r.artifacts[0].sha256; content="修订稿"}
$q | ConvertTo-Json -Compress | .\Tool.exe --state $state
@{protocol=1; caller="local-owner"; tool="project-development"; action="status"; task_id="edit"} | ConvertTo-Json -Compress | .\Tool.exe --state $state
$demo
~~~

| 操作 | 目录授权 | 参数及结果 |
| --- | --- | --- |
| `server_mkdir` | `mkdir` | 默认仅建最后一级。`parents=true` 时补上级，目标已存在返回 `already_exists`。失败时已建的上级目录可能保留。 |
| `server_write` | `create` | 仅新建，不覆盖同名文件。父目录应已存在。显式传入空字符串可建空文件。 |
| `server_edit` | `read` 和 `edit` | 必填原文件完整的 `expected_sha256`。默认替换全文，也可按从零开始的字节位置 `offset` 和替换字节数 `length` 编辑。省略长度替换至文件末尾，长度为零表示插入。 |

- `server_write` 和 `server_edit` 都传 `path` 与 `content`。默认 UTF-8，二进制设置 `encoding=base64`。不使用分段写入时，单次提交的内容需放进内存，进度按原文件扫描和输入处理的字节数合计，最终大小及 SHA-256 见 `artifacts[0]`。只有任务完成才表示已提交。
- 对于已有文件，用 `query` 调用 `server_read`，参数为 `{"path":"草稿/第一版/说明.txt","length":0,"include_sha256":true}`，从 `result.file_sha256` 取完整摘要。`page_sha256` 仅覆盖返回页。遇到 `resource_changed` 请先重读和核对修订内容，再用新任务编号提交。
- 工作台需要主人将相应权限另授给应用与会话。沿用目录查询的调用参数，省略 `--input`。工作台按获准程序和授权版本核对持久回执，首次完成时检查文件或目录，重试不重复写入。`reused=true` 的回执描述历史操作，文件当前内容须重新查询。
- 同一调用方、会话和工具程序使用原任务号与相同参数重试。查询或取消只提交 `protocol`、`caller`、`tool`、`task_id` 及 `action=status` 或 `action=cancel`。取消已完成的任务不会撤销文件修改。更换程序、撤权或更改授权后旧任务可能无法查回。私有账本包含项目内相对路径和内容摘要，不保存输入正文。
- 适用于普通项目文件。修改前会拒绝硬链接、附加数据流及所有者或访问权限与暂存文件不符的原件。修改时先在同目录写入暂存文件，短暂移开原件后再以不覆盖方式改名。意外退出时，保留目标及同目录的 `.ahs-pending-` 文件，后缀 `-original` 标识原件。按下文步骤核对原任务。

### 跨目录复制普通文件

项目开发工具自 0.1.15 起和配套工作台支持 `server_copy`。可以给来源目录只授 `read`，给目标目录只授 `create`。工作台还需分别取得当前会话的两项授权。**目标上级目录必须存在，已有文件不会被覆盖。**

| 复制范围 | `resources` 填法 | 示例 |
| --- | --- | --- |
| 同一授权根内 | 一个根 ID，须同时有两项权限 | `["work"]` |
| 两个授权根之间，可跨盘 | 依次填写来源根 ID、目标根 ID | `["src","dst"]` |

下面的 PowerShell 示例创建两个临时目录，读取原文件的版本与完整摘要，再用工具复制。可以在新版项目开发工具目录中直接运行。

~~~powershell
[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)
$OutputEncoding = [Console]::OutputEncoding
$demo = Join-Path ([IO.Path]::GetTempPath()) ([guid]::NewGuid().ToString())
$state = Join-Path $demo "工具数据"
$src = Join-Path $demo "资料"
$dst = Join-Path $demo "交付"
New-Item -ItemType Directory -Path $src,$dst -ErrorAction Stop | Out-Null
[IO.File]::WriteAllText((Join-Path $src "说明.txt"), "复制示例")
.\Tool.exe --state $state --grant src --directory $src --allow read
.\Tool.exe --state $state --grant dst --directory $dst --allow create
$q = @{protocol=1; caller="local-owner"; task_id="inspect-source"; tool="project-development"; action="query"; operation="server_read"; resources=@("src"); parameters=@{path="说明.txt"; length=0; include_sha256=$true}}
$info = $q | ConvertTo-Json -Depth 6 -Compress | .\Tool.exe --state $state | ConvertFrom-Json
if ($info.state -ne "completed") { throw "未取得原件版本" }
$q.task_id = "copy-file"
$q.action = "submit"
$q.operation = "server_copy"
$q.resources = @("src","dst")
$q.parameters = @{source="说明.txt"; path="说明副本.txt"; resource_version=$info.result.resource_version; expected_sha256=$info.result.file_sha256}
$copy = $q | ConvertTo-Json -Depth 6 -Compress | .\Tool.exe --state $state | ConvertFrom-Json
if ($copy.state -ne "completed" -or $copy.artifacts[0].sha256 -ne $info.result.file_sha256) { throw "副本未核实" }
if ([IO.File]::ReadAllText((Join-Path $dst "说明副本.txt")) -ne "复制示例") { throw "内容不符" }
$copy.artifacts | ConvertTo-Json
$demo
~~~

- `source` 和 `path` 分别是原件与副本的相对路径。`length=0` 配合 `include_sha256=true` 可以取得版本与完整摘要，不必把正文传给调用方。请用 `file_sha256`，不要用 `page_sha256`。遇到 `resource_changed` 时重新核对来源。
- 工具分块复制普通文件内容，回读核对暂存副本后才改名。新文件继承目标目录的权限。目录、链接和带附加数据流的文件不适用。`progress` 记录处理字节数，仅 `completed` 表示成功。
- 途中取消不会删除原件。进程中断后先用原任务号执行 `recover` 核对，详见[写入中断后如何核对](#写入中断后如何核对)。复制途中尚无改名记录时，系统会在进程退出后清理未完成的暂存文件，账本可能仍返回 `in_progress_or_unknown`。先核对原件和目标位置。需要重做时重新读取原件并使用新任务号，如需从已确认位置续传，首次请求时请按下节设置 `transfer`。

### 分段复制普通文件

从项目开发工具 0.1.11 起，给 `server_copy` 增加 `transfer` 即可分次复制普通文件。每次都用原工具、数据目录、调用方、会话、授权根和传输编号，**每个新步骤换一个任务号**。工具直接读取来源，不用通过聊天或命令行传文件正文。示例先复制 4 字节，再核对已保存的位置，最后一次复制剩余内容。

~~~powershell
[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)
$OutputEncoding = [Console]::OutputEncoding
$demo = Join-Path ([IO.Path]::GetTempPath()) ([guid]::NewGuid().ToString())
$state = Join-Path $demo "工具数据"
$src = Join-Path $demo "资料"
$dst = Join-Path $demo "交付"
New-Item -ItemType Directory -Path $src,$dst -ErrorAction Stop | Out-Null
[IO.File]::WriteAllText((Join-Path $src "说明.txt"), "复制示例")
.\Tool.exe --state $state --grant src --directory $src --allow read
.\Tool.exe --state $state --grant dst --directory $dst --allow create
$q = @{protocol=1; caller="local-owner"; task_id="inspect-source"; tool="project-development"; action="query"; operation="server_read"; resources=@("src"); parameters=@{path="说明.txt"; length=0; include_sha256=$true}}
$info = $q | ConvertTo-Json -Depth 6 -Compress | .\Tool.exe --state $state | ConvertFrom-Json
if ($info.state -ne "completed") { throw "未取得原件版本" }
$q.task_id = "copy-file"
$q.action = "submit"
$q.operation = "server_copy"
$q.resources = @("src","dst")
$q.parameters = @{source="说明.txt"; path="说明副本.txt"; resource_version=$info.result.resource_version; expected_sha256=$info.result.file_sha256}
$q.parameters.transfer = @{id="page-demo"; total_bytes=$info.result.file_bytes; page_bytes=4}
$part = $q | ConvertTo-Json -Depth 7 -Compress | .\Tool.exe --state $state | ConvertFrom-Json
if ($part.state -ne "partial" -or $part.progress.processed -ne 4) { throw "首段未确认" }
$q.task_id = [guid]::NewGuid().ToString()
$q.parameters.transfer.probe = $true
$position = $q | ConvertTo-Json -Depth 7 -Compress | .\Tool.exe --state $state | ConvertFrom-Json
if ($position.state -ne "partial" -or $position.continuation.transfer.offset -ne 4) { throw "请核对暂存" }
$q.task_id = [guid]::NewGuid().ToString()
$q.parameters = $position.continuation
$q.parameters.transfer.page_bytes = 64
$copy = $q | ConvertTo-Json -Depth 6 -Compress | .\Tool.exe --state $state | ConvertFrom-Json
if ($copy.state -ne "completed" -or $copy.artifacts[0].sha256 -ne $info.result.file_sha256) { throw "副本未核实" }
if ([IO.File]::ReadAllText((Join-Path $dst "说明副本.txt")) -ne "复制示例") { throw "内容不符" }
$copy.artifacts | ConvertTo-Json
$demo
~~~

- `transfer.id` 要为本次复制新选，避免和分段写入编号重复。`total_bytes` 用来源的 `file_bytes`。`page_bytes` 默认 8 MiB，续传时可调。收到 `partial` 时用整个 `continuation` 替换 `parameters`，原样保留偏移、前缀摘要、文件版本和路径。只在 `completed` 后使用副本。最后一步还需在目标目录组装、回读并核验整个文件，请留足空间。
- 中断后先确认原进程已停止，用原任务号执行 `recover` 核对最终改名结果。若在分段暂存时中断，原任务可能仍显示 `in_progress_or_unknown`。确认目标未发布后，用新任务号按示例提交 `probe=true`，重新核验已保存的前缀并舍弃未确认的尾部。最终改名结果存疑时先保留现场，不要重新复制。
- 取消当前任务会保留此前已确认的分段。如决定放弃，用新任务号提交最近一次确认的 `continuation` 并设置 `transfer.abort=true`，不要同时指定 `probe=true`。撤权后可由[主人核对并清理私有暂存](#主人如何放弃失效的分段暂存)。来源版本、暂存内容或目标父目录发生变化时，停止续传并核对原件与目标。

### 复制整个目录

从项目开发工具 0.1.10 起，可用 `server_copy_preview` 检查目录，再用 `server_copy` 复制。可以跨盘，**不覆盖、不合并、不改动来源**。请在已有的目标父目录下选一个新名字。不能把目录复制到自身、子目录或它的上级位置。

| 范围 | 来源根 | 目标根 |
| --- | --- | --- |
| 空目录 | `list,read` | `mkdir,create` |
| 非空目录 | `list,read,recursive` | `mkdir,create,recursive` |

同一授权根内复制，把两列权限合在一起授权，`resources` 只填一个根 ID。使用工作台时，主人还要将相应权限授给该工作台的当前会话。不要为复制授予删除权。

下面的例子在临时目录里新建一个文件和一个空目录，分两页核对清单后复制。实际使用时，先核对完整清单再提交。`.` 表示所选子目录本身，计入总数。目录包含已识别的私有条目、链接、附加数据流或无法核验的项目时，整个预览停止。

~~~powershell
[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)
$OutputEncoding = [Console]::OutputEncoding
$demo = Join-Path ([IO.Path]::GetTempPath()) ([guid]::NewGuid().ToString())
$state = Join-Path $demo "工具数据"
$src = Join-Path $demo "资料"
$dst = Join-Path $demo "交付"
New-Item -ItemType Directory -Path (Join-Path $src "作品\空目录"),$dst -ErrorAction Stop | Out-Null
[IO.File]::WriteAllText((Join-Path $src "作品\说明.txt"), "目录复制示例")
.\Tool.exe --state $state --grant src --directory $src --allow list,read,recursive
.\Tool.exe --state $state --grant dst --directory $dst --allow mkdir,create,recursive
$q = @{protocol=1; caller="local-owner"; task_id="scan"; tool="project-development"; action="query"; operation="server_copy_preview"; resources=@("src"); parameters=@{path="作品"; recursive=$true; limit=2}}
do {
    $page = $q | ConvertTo-Json -Depth 6 -Compress | .\Tool.exe --state $state | ConvertFrom-Json
    if ($page.state -notin "partial","completed") { throw "无法核对清单" }
    $page.result.manifest
    $q.parameters = $page.continuation
} while ($page.state -eq "partial")
$p = $page.result
$q.task_id = "copy-folder"
$q.action = "submit"
$q.operation = "server_copy"
$q.resources = @("src","dst")
$q.parameters = @{source=$p.source; path="作品副本"; resource_version=$p.resource_version; expected_sha256=$p.expected_sha256; directory=$p.directory}
$copy = $q | ConvertTo-Json -Depth 6 -Compress | .\Tool.exe --state $state | ConvertFrom-Json
if ($copy.state -ne "completed" -or $copy.artifacts[0].sha256 -ne $p.expected_sha256 -or $copy.manifest.Count -ne 3) { throw "请核对复制记录" }
if (!(Test-Path -LiteralPath (Join-Path $dst "作品副本\空目录") -PathType Container)) { throw "未找到空目录" }
if ([IO.File]::ReadAllText((Join-Path $dst "作品副本\说明.txt")) -ne "目录复制示例") { throw "内容不符" }
$copy.artifacts | ConvertTo-Json
$demo
~~~

- `limit` 控制预览每页显示的项数，每次仍核对整个来源目录。大目录会花费更长时间。`resource_version` 绑定实际来源和授权。`expected_sha256` 覆盖相对路径、目录或文件类型、大小和文件内容摘要。副本继承目标目录权限，文件身份与来源不同。
- 进度按已暂存的条目计数。只有 `completed` 表示已完成目标改名和副本核对，`manifest` 是副本清单。来源变化后请重新预览。遇到 `already_exists` 时选择新目标并换任务编号。
- 发生中断时用原任务号[核对写入结果](#写入中断后如何核对)。`recover` 只核对记录和实际内容，不会继续复制。已确认未改名时会尝试清理本任务暂存。若暂存或目标被其他程序改动、没有匹配记录或仍提示结果不明，请保留现场和 `.ahs-pending-` 开头的目录，避免直接删除或重复提交。

### 按清单分批复制目录

项目开发工具 0.1.12 起支持 `batch`。**预览分页和实际分批复制是两个步骤。** `server_copy_preview` 的 `limit` 决定每页显示几项。`server_copy` 的 `batch.page_entries` 决定这次最多复制几项，默认 200，可以逐批调整。普通文件按字节续传用 `transfer`，目录按条目续传用 `batch`，两者不能同时使用。

运行完上节的例子后，可在同一个 PowerShell 窗口继续。先把清单里的第一项存入工具私有目录，再核对进度，最后把其余条目复制到新的“分批副本”中。

~~~powershell
$q.task_id = [guid]::NewGuid().ToString()
$q.parameters.path = "分批副本"
$q.parameters.batch = @{id=[guid]::NewGuid().ToString(); page_entries=1}
$first = $q | ConvertTo-Json -Depth 7 -Compress | .\Tool.exe --state $state | ConvertFrom-Json
if ($first.state -ne "partial" -or $first.progress.processed -ne 1) { throw "请核对首批进度" }
if (Test-Path -LiteralPath (Join-Path $dst "分批副本")) { throw "目标已存在" }
$q.task_id = [guid]::NewGuid().ToString()
$q.parameters.batch.probe = $true
$position = $q | ConvertTo-Json -Depth 7 -Compress | .\Tool.exe --state $state | ConvertFrom-Json
if ($position.state -ne "partial" -or $position.continuation.batch.offset -ne 1) { throw "请核对暂存" }
$q.parameters = $position.continuation
do {
    $q.task_id = [guid]::NewGuid().ToString()
    $q.parameters.batch.page_entries = 2
    $copy = $q | ConvertTo-Json -Depth 7 -Compress | .\Tool.exe --state $state | ConvertFrom-Json
    if ($copy.state -eq "partial") { $q.parameters = $copy.continuation }
} while ($copy.state -eq "partial")
if ($copy.state -ne "completed" -or $copy.artifacts[0].sha256 -ne $p.expected_sha256) { throw "副本未核实" }
if (!(Test-Path -LiteralPath (Join-Path $dst "分批副本\空目录") -PathType Container)) { throw "缺少空目录" }
if ([IO.File]::ReadAllText((Join-Path $dst "分批副本\说明.txt")) -ne "目录复制示例") { throw "内容不符" }
$copy.artifacts | ConvertTo-Json
~~~

- 每个新步骤换 `task_id`，整个传输使用同一个 `batch.id`。编号不能与分段写入或普通文件续传重复。保留原程序、数据目录、调用方、会话、授权根与复制参数。收到 `partial` 时把完整 `continuation` 作为下一次的 `parameters`，不要手改条目位置或前缀摘要。
- 根目录、空目录和零字节文件各算一项。每批仍需核验整个来源目录的版本和内容。暂存占用工具数据盘，最后在目标盘组装并核对全量副本。大目录可调大批次，减少重复核验。单个大文件若需按字节续传，请使用[分段复制普通文件](#分段复制普通文件)。
- 中断后先确认旧进程已停止，用原任务号 `recover` 核对最终改名。私有暂存写入中断时，原任务可能仍显示 `in_progress_or_unknown`。确认尚未发布且没有待核对的目标盘暂存后，用新任务号、初始参数和 `batch.probe=true` 找回已确认的位置。不要在结果不明时重发整项复制。
- 取消只停止当前请求。决定放弃时，用新任务号及最近确认的 `continuation`，设置 `batch.abort=true`，不要同时指定 `probe`。撤权后由[主人核对并清理私有暂存](#主人如何放弃失效的分段暂存)。来源清单或目标父目录有变化时，先核对原件和目标，再用新编号重新预览和复制。

### 重命名和同卷移动

从项目工具 0.1.13 起，整理项目文件可以直接改名或移到另一个已授权的文件夹。**两种操作都会移走原名，请先核对来源和新位置。** 想保留原件时使用 `server_copy`。

| 需求 | 操作 | 授权及根 ID |
| --- | --- | --- |
| 在原文件夹改名 | `server_rename` | 一个根，授 `read,rename,create` |
| 移到同一卷的另一个文件夹，可以选新名字 | `server_move` | 来源授 `read,move`，目标授 `create`。跨根按来源、目标顺序传两个 ID，同根合并授权，只传一个 ID |

- 处理目录还要给来源授 `list`、目标授 `mkdir`。非空目录必须给两端授 `recursive`。工作台的当前会话也要取得相应授权。仅有复制、编辑或删除权限不能改名或移动。
- `source` 和 `path` 分别是原相对路径和包含新名字的目标相对路径。目标父目录必须存在。不会覆盖同名对象或合并目录。只改变大小写、移动到自身或子目录、带链接或私有条目的目录均不适用。当前同卷移动保留原对象及其访问权限。
- 普通文件用 `server_read` 取得 `resource_version` 和完整的 `file_sha256`。目录先用 [`server_copy_preview` 核对清单](#复制整个目录)，带回 `source`、`directory`、`resource_version` 和 `expected_sha256`。两种操作都不传 `transfer` 或 `batch`。每次改名后再移动，须重新核对新位置的版本。

在项目开发工具目录运行下面的 PowerShell 示例。它只操作本次新建的临时文件。先把“草稿”改成“定稿”，再将文件移到“交付”目录。

~~~powershell
[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)
$OutputEncoding = [Console]::OutputEncoding
$demo = Join-Path ([IO.Path]::GetTempPath()) ([guid]::NewGuid().ToString())
$state = Join-Path $demo "工具数据"
$src = Join-Path $demo "资料"
$dst = Join-Path $demo "交付"
New-Item -ItemType Directory -Path $src,$dst -ErrorAction Stop | Out-Null
[IO.File]::WriteAllText((Join-Path $src "草稿.txt"), "整理示例")
.\Tool.exe --state $state --grant src --directory $src --allow read,rename,move,create
.\Tool.exe --state $state --grant dst --directory $dst --allow create
$name = "草稿.txt"
foreach ($op in "server_rename","server_move") {
    $q = @{protocol=1; caller="local-owner"; task_id=[guid]::NewGuid().ToString(); tool="project-development"; action="query"; operation="server_read"; resources=@("src"); parameters=@{path=$name; length=0; include_sha256=$true}}
    $info = $q | ConvertTo-Json -Depth 6 -Compress | .\Tool.exe --state $state | ConvertFrom-Json
    if ($info.state -ne "completed") { throw "无法核对原件" }
    $q.action = "submit"
    $q.operation = $op
    $q.task_id = [guid]::NewGuid().ToString()
    if ($op -eq "server_move") { $q.resources = @("src","dst") }
    $q.parameters = @{source=$name; path="定稿.txt"; resource_version=$info.result.resource_version; expected_sha256=$info.result.file_sha256}
    $result = $q | ConvertTo-Json -Depth 6 -Compress | .\Tool.exe --state $state | ConvertFrom-Json
    if ($result.state -ne "completed" -or $result.artifacts[0].sha256 -ne $info.result.file_sha256) { throw "请按任务号核对位置 $($q.task_id)" }
    if (Test-Path -LiteralPath (Join-Path $src $name)) { throw "原位置仍有文件" }
    $name = "定稿.txt"
}
if ([IO.File]::ReadAllText((Join-Path $dst $name)) -ne "整理示例") { throw "文件内容不符" }
$result.artifacts | ConvertTo-Json
$demo
~~~

中断后用原任务号 [`recover` 核对位置](#写入中断后如何核对)。`completed` 表示已核实新位置，`not_moved` 表示已核实原件仍在旧位置。两处都存在、清单变化或父目录被替换时可能仍为结果不明，应保留两侧文件并核对。`recover` 不会重新移动。0.1.13 的移动仅限同卷，跨卷会返回 `same_volume_required`。

### 跨卷移动和中断接续

项目工具 0.1.14 和配套工作台会自动识别跨卷 `server_move`，例如从 C 盘移到 E 盘。参数、授权和同名冲突规则与上例相同。要试用，请先把 `$env:AHS_TEST_MOVE_ROOT` 设为另一卷上已有的可写测试目录，再把上例的 `$dst = Join-Path $demo "交付"` 一行替换为

~~~powershell
$dst = Join-Path $env:AHS_TEST_MOVE_ROOT ([guid]::NewGuid().ToString())
~~~

**允许移动就允许工具在核实目标副本后移除原件，原件不会进入工具回收区。** 若需保留原件，请用 `server_copy`。目标盘需能容纳整份内容。新文件使用目标卷分配的文件标识和目标位置的访问权限。目录很大时，核验期间会同时打开多个目标条目，文件占用或系统资源不足可能使任务中止。

工具先在目标盘暂存并核对内容，再把副本放到指定位置。它会重新核对两端、保持已核实的目标条目打开，逐项检查当前授权及来源版本，从子项到父目录移除原件。`manifest` 记录目标清单，`progress.processed` 只统计已确认移除的来源条目数，目录本身也算一项。

中断后先用原任务号执行 `recover`。它只核对结果或清理能确认归属的暂存内容，不会继续移除原件。取消后也要检查回执。

| 回执 | 处理方式 |
| --- | --- |
| `not_published` | 已核实原件完整，目标尚未就位。重新核对原件后可用新任务号重试。 |
| `move.target_verified=true` 且 `move.source_state=retained` 或 `partial` | 目标已核实，来源全部或部分保留。查看 `move.remaining_entries`。确认仍要完成移动时才接续。 |
| `completed` 且 `move.source_state=removed` | 已核实目标并确认原件全部移除。 |
| 结果不明或两侧内容与记录不符 | 保留两侧内容及任务数据，人工比对。即使原路径已消失也不能据此认定移动完成。 |

接续时沿用原程序、调用方、会话、授权及根 ID 顺序。用新 `task_id` 提交 `server_move`，把上一份回执的 `continuation` 原样放到 `parameters`，其中已包含 `resume_from`。工具会重新检查目标清单和剩余原件。缺少接续参数或检查失败时，先核对两侧内容，不要自行删除。

### 跨进程分段写入

用项目开发工具 0.1.16 和配套工作台。适用于 `server_write` 新建及 `server_edit` 全文或局部替换。只需把一个分段放进内存。项目中不会出现半成品目标，最后提交时才在目标目录生成临时文件并核对整份内容。

沿用上节的临时项目、授权和 `$state`。示例将上节生成的修订稿分成多个字节段写到另一个文件，每段都重新启动工具。写入大文件时可把 `$source` 换为有权使用的本机文件，按需要调整 `$chunkBytes`。示例中每段 4 字节仅用于验证跨中文字符边界的处理。

~~~powershell
[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)
$OutputEncoding = [Console]::OutputEncoding
$source = Join-Path $project "草稿\第一版\说明.txt"
$chunkBytes = 4
$total = (Get-Item -LiteralPath $source).Length
if ($total -eq 0) { throw "空文件请直接用 server_write 和空字符串" }
function Get-ProjectFileSHA256([string]$filePath) {
    $sha = [System.Security.Cryptography.SHA256]::Create()
    $inputFile = [IO.File]::OpenRead($filePath)
    try {
        return [BitConverter]::ToString($sha.ComputeHash($inputFile)).Replace("-", "").ToLowerInvariant()
    } finally {
        $inputFile.Dispose()
        $sha.Dispose()
    }
}
$digest = Get-ProjectFileSHA256 $source
$transfer = [guid]::NewGuid().ToString()
$name = "分段-$transfer.bin"
$argsForTool = @{ path=$name; upload=@{ id=$transfer; total_bytes=$total; sha256=$digest; offset=0 } }
$stream = [IO.File]::OpenRead($source)
try {
    $buffer = [byte[]]::new($chunkBytes)
    do {
        $stream.Position = $argsForTool.upload.offset
        $n = $stream.Read($buffer, 0, $buffer.Length)
        if ($n -eq 0) { throw "源文件长度已改变" }
        $q = @{ protocol=1; caller="local-owner"; task_id=[guid]::NewGuid().ToString(); tool="project-development"; action="submit"; resources=@("work"); operation="server_write"; parameters=$argsForTool }
        $q.parameters.encoding = "base64"
        $q.parameters.content = [Convert]::ToBase64String($buffer, 0, $n)
        $r = $q | ConvertTo-Json -Depth 8 -Compress | .\Tool.exe --state $state | ConvertFrom-Json
        if ($LASTEXITCODE -ne 0 -or $r.state -notin "partial","completed") { throw "写入未完成 $($r.error_code)" }
        if ($r.state -eq "partial") {
            $argsForTool = @{ path=$name; upload=$r.continuation.upload }
        }
    } while ($r.state -eq "partial")
} finally {
    $stream.Dispose()
}
if ((Get-ProjectFileSHA256 (Join-Path $project $name)) -ne $digest) { throw "输出摘要不符" }
$r.artifacts
~~~

- 每次传输用唯一的 `upload.id`，每段用新 `task_id`。同一段重试沿用原请求和任务号。`upload.total_bytes` 和 `upload.sha256` 是完整输入的字节数和 SHA-256。编辑时，外层 `expected_sha256` 指原文件，外层 `offset` 和 `length` 定义替换区间，`upload.offset` 只指替换内容已经传到哪里。不同段可用不同大小。
- `partial` 表示私有暂存已确认。下一段将 `continuation` 整体用作 `parameters`，补齐 `content` 和 `encoding`。`progress.processed` 和 `upload.offset` 是累计确认字节数，`prefix_sha256` 是已确认前缀的摘要。末段会重新校验完整输入，核对原件及权限后才提交。`completed` 的 `artifacts[0]` 指最终目标文件，编辑时可能与输入大小不同。
- **找回位置**　如果只丢了回执，先用原任务号查 `status`。如果进程中断，使用原根、操作、目标和首段参数，设 `content=""`、`upload.probe=true`，换新任务号提交。工具会重新计算已确认前缀的摘要，丢弃未确认尾部，返回最新 `continuation`。旧任务状态可能仍为 `in_progress_or_unknown`。遇到 `resource_changed` 先核对原件、授权、输入与偏移，不要直接覆盖目标。
- **取消或放弃**　`cancel` 只取消正在执行的那一段，可通过 `probe` 续办。要放弃整份暂存，把最新 `continuation` 作为参数，设 `content=""`、`upload.abort=true` 并换新任务号提交。收到 `cancelled` 后不再续写该传输。已结束的传输拒绝再次使用，返回 `upload_closed`。
- **私有数据**　未完成的内容和摘要计算状态保存在工具私有目录 `component-tasks/project-development/uploads`，完成或主动放弃时清理正文。授权版本、调用身份、会话或工具程序改变后不能沿用原传输，失效的暂存可能仍占用空间。最终改名阶段突然中断可能返回 `recovery_required`，需先核对原件和目标，不能假设已自动恢复。

### 可恢复删除一个文件

项目开发工具 0.1.6 和配套工作台支持普通文件的删除和原位恢复。这两项都要有 `read`，另分别需要 `delete` 和 `restore`。只授权编辑不能删除。单文件请求会拒绝目录、链接、附加数据流和无法按当前目录继承权限重建的文件。

以下示例会在临时目录新建一份测试文件。工具核对原件摘要，将内容写入私有目录并回读核验，成功后才移除原件。复制和回读各计一次字节进度，`artifacts[0].bytes` 是文件实际大小。请给工具数据所在盘留足空间。

~~~powershell
[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)
$OutputEncoding = [Console]::OutputEncoding
$demo = Join-Path ([IO.Path]::GetTempPath()) ([guid]::NewGuid().ToString())
$state = Join-Path $demo "工具数据"
$project = Join-Path $demo "临时项目"
New-Item -ItemType Directory -Path $project | Out-Null
$file = Join-Path $project "演示.txt"
[IO.File]::WriteAllText($file, "用于核对恢复的内容")
function Get-ProjectFileSHA256([string]$filePath) {
    $sha = [System.Security.Cryptography.SHA256]::Create()
    $inputFile = [IO.File]::OpenRead($filePath)
    try {
        return [BitConverter]::ToString($sha.ComputeHash($inputFile)).Replace("-", "").ToLowerInvariant()
    } finally {
        $inputFile.Dispose()
        $sha.Dispose()
    }
}
$sha = Get-ProjectFileSHA256 $file
.\Tool.exe --state $state --grant work --directory $project --allow read,delete,restore
$q = @{protocol=1; caller="local-owner"; task_id="remove-demo"; tool="project-development"; action="submit"; resources=@("work"); operation="server_delete"; parameters=@{path="演示.txt"; expected_sha256=$sha}}
$deleted = $q | ConvertTo-Json -Compress | .\Tool.exe --state $state | ConvertFrom-Json
if ($deleted.state -ne "completed" -or (Test-Path -LiteralPath $file)) { throw "删除未核实" }
$id = $deleted.effective_parameters.restore_id
.\Tool.exe --state $state --inspect-trash $id
$q.task_id = "restore-demo"
$q.operation = "server_restore"
$q.parameters.restore_id = $id
$restored = $q | ConvertTo-Json -Compress | .\Tool.exe --state $state | ConvertFrom-Json
if ($restored.state -ne "completed" -or (Get-ProjectFileSHA256 $file) -ne $sha) { throw "恢复未核实" }
$demo
~~~

- **恢复编号**来自删除成功回执的 `effective_parameters.restore_id`，等于原删除任务号。恢复要换新任务号，保留原目录 ID、相对路径和完整摘要。同名时返回 `already_exists`，先核对新文件并另存，再用新任务号恢复。恢复会重建文件和核对内容，文件 ID、创建和修改时间可能变化。
- **私有副本**按原始字节保存在工具数据的 `component-tasks/project-development/trash` 下。请保管整个私有目录。恢复成功后移除副本。本节仅使用可恢复删除。
- **授权变化**会使旧恢复编号无法由应用继续使用。改授权或换程序前请先恢复所需文件。变更后，主人仍可用 `.\Tool.exe --state $state --inspect-trash $id` 核对已完成删除的副本。工作台任务再带原来的 `--caller bilibili --session demo` 等参数。`relative_to_state` 给出相对于工具数据目录的副本位置，可由主人复制到安全的新位置。此命令只查验内容，不改项目，也不会给应用重新授权。
- **进程中断**时保留副本和原账本，按下节核对原任务。`not_deleted` 表示原件仍在，`not_published` 表示恢复未写入目标。状态未定时保留全部资料，尤其不要重发删除。

### 可恢复删除一个目录

项目开发工具 0.1.16 和配套工作台会把目录整体移入工具私有数据目录，恢复时再移回原位。**项目与工具数据目录须在同一卷**，例如都在 D 盘的不同文件夹。遇到 `same_volume_required` 时，给这个项目在同一卷单独选一个项目外的私有目录作为 `--state` 并登记权限。保留旧数据目录，以便查询旧任务。单文件的跨盘备份不受影响。

- 空目录的预览和删除要求 `list`、`read`、`delete`，恢复要求 `list`、`read`、`restore`。默认只允许空目录，遇到非空目录返回 `directory_not_empty`。
- 删除非空目录，还要在主人目录和所用会话分别授权 `recursive`，预览时明确传 `recursive=true`。恢复也检查递归权限。
- `server_delete_preview` 会完整核对文件和目录，`limit` 控制每页显示的条数。`manifest` 中 `.` 指目标目录本身，包含在总数里。分页时沿用 `continuation`。预览期间文件变化会使续页或提交失效，需要重新预览。
- 含私有条目、链接、附加数据流或无法核验的子项时，`directory_blocked` 表示整项停止。结果不会列出被拦截的私有文件名。
- 成功回执的 `manifest` 记录实际清单和逐项版本，文件还带字节数与 SHA-256。清单含相对路径，会保存在私有任务账本中。恢复时原位置被占用会返回 `already_exists`，不会合并或覆盖已有目录。

下面的演示只操作新建的临时项目。示例分两页查看清单，再删除和恢复刚创建的目录。用于真实项目时，请在提交删除前核对全部页面，并保存删除回执。

~~~powershell
[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)
$OutputEncoding = [Console]::OutputEncoding
$demo = Join-Path ([IO.Path]::GetTempPath()) ([guid]::NewGuid().ToString())
$state = Join-Path $demo "工具数据"
$project = Join-Path $demo "示例项目"
$folder = Join-Path $project "草稿"
New-Item -ItemType Directory -Path (Join-Path $folder "空目录") -Force | Out-Null
$file = Join-Path $folder "说明.txt"
[IO.File]::WriteAllText($file, "保留原件")
.\Tool.exe --state $state --grant work --directory $project --allow list,read,delete,restore,recursive
$q = @{protocol=1; caller="local-owner"; task_id="check-dir"; tool="project-development"; action="query"; resources=@("work"); operation="server_delete_preview"; parameters=@{path="草稿"; recursive=$true; limit=2}}
do {
    $page = $q | ConvertTo-Json -Depth 6 -Compress | .\Tool.exe --state $state | ConvertFrom-Json
    if ($page.state -notin "partial","completed") { throw "无法核对清单" }
    $page.result.manifest
    $q.parameters = $page.continuation
} while ($page.state -eq "partial")
$q.action = "submit"
$q.task_id = "remove-dir"
$q.operation = "server_delete"
$q.parameters = @{path="草稿"; expected_sha256=$page.result.expected_sha256; directory=$page.result.directory}
$deleted = $q | ConvertTo-Json -Depth 6 -Compress | .\Tool.exe --state $state | ConvertFrom-Json
if ($deleted.state -ne "completed" -or (Test-Path -LiteralPath $folder)) { throw "删除未核实" }
$id = $deleted.effective_parameters.restore_id
.\Tool.exe --state $state --inspect-trash $id
$q.task_id = "restore-dir"
$q.operation = "server_restore"
$q.parameters.restore_id = $id
$restored = $q | ConvertTo-Json -Depth 6 -Compress | .\Tool.exe --state $state | ConvertFrom-Json
if ($restored.state -ne "completed" -or [IO.File]::ReadAllText($file) -ne "保留原件" -or !(Test-Path -LiteralPath (Join-Path $folder "空目录"))) { throw "恢复未核实" }
$demo
~~~

提交中断后按原任务调用 `recover` 核对两侧的位置和清单。未发生移动时会返回 `not_deleted` 或 `not_published`。原位置和暂存位置都有内容，或清单无法匹配时，先保留两处数据，不要重复删除。主人可用 `--inspect-trash` 核验已完成删除且仍在私有目录中的原目录。

### 永久删除的独立授权

**默认删除可恢复。永久删除不保留副本，也没有恢复编号。** 这种操作直接移除文件或目录，不保证擦除磁盘上的每个数据块。请勿为了绕过同卷要求而开启它。

1. 只对确实允许永久删除的项目授予 `read,delete,permanent`。目录还要 `list`，非空目录还要 `recursive`。通过工作台调用时，主人目录和对应应用会话都要有这些权限。
2. 用 `query` 调用 `server_delete_preview`，传入相对路径 `path` 和 `permanent=true`。普通文件加 `file=true`，非空目录加 `recursive=true`。逐页核对清单。`confirmation` 绑定预览时的授权和对象版本，无法代替主人授权。
3. 用新任务号向 `server_delete` 提交 `submit`，带回 `path`、`expected_sha256`、`permanent` 和 `confirmation`，目录还要带回 `directory`。不要传入预览用的 `file`、`limit` 或 `cursor`。对象发生变化时，重新核对新清单。

下例只删除它刚在临时目录中创建的示例文件。在新版项目开发工具目录中打开 PowerShell 运行。

~~~powershell
[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)
$OutputEncoding = [Console]::OutputEncoding
$demo = Join-Path ([IO.Path]::GetTempPath()) ([guid]::NewGuid().ToString())
$state = Join-Path $demo "工具数据"
$project = Join-Path $demo "示例项目"
New-Item -ItemType Directory -Path $project -ErrorAction Stop | Out-Null
$file = Join-Path $project "临时.txt"
[IO.File]::WriteAllText($file, "仅用于演示")
.\Tool.exe --state $state --grant work --directory $project --allow read,delete,permanent
$q = @{protocol=1; caller="local-owner"; task_id="check-file"; tool="project-development"; action="query"; resources=@("work"); operation="server_delete_preview"; parameters=@{path="临时.txt"; file=$true; permanent=$true}}
$page = $q | ConvertTo-Json -Depth 6 -Compress | .\Tool.exe --state $state | ConvertFrom-Json
$sha = [System.Security.Cryptography.SHA256]::Create()
try { $expected = [BitConverter]::ToString($sha.ComputeHash([Text.Encoding]::UTF8.GetBytes("仅用于演示"))).Replace("-", "") }
finally { $sha.Dispose() }
if ($page.state -ne "completed" -or $page.result.expected_sha256 -ne $expected) { throw "预览不符" }
$page.result.manifest
$q.action = "submit"
$q.task_id = "purge-file"
$q.operation = "server_delete"
$q.parameters = @{path="临时.txt"; permanent=$true; expected_sha256=$page.result.expected_sha256; confirmation=$page.result.confirmation}
$deleted = $q | ConvertTo-Json -Depth 6 -Compress | .\Tool.exe --state $state | ConvertFrom-Json
if ($deleted.state -ne "completed" -or (Test-Path -LiteralPath $file)) { throw "请核对任务记录" }
.\Tool.exe --state $state --inspect-permanent purge-file
$demo
~~~

`manifest` 按移除顺序只列已确认的项目。出现 `partial` 或 `cancelled` 时，先核对剩余文件。`continuation` 只指向重新预览。中断后用原任务号调用 `recover`，它只核对进度，不继续删除。若移除后还没记账就退出，结果可能仍为 `in_progress_or_unknown`。请先检查原位置与记录，不要自动重试。

主人在撤权后也可按上例使用 `--inspect-permanent` 核对原任务的 `confirmed` 清单。查询工作台任务时还要带原来的 `--caller` 和 `--session`。查账不会恢复会话授权。

### 写入中断后如何核对

先用 `status` 查询原任务。查询、取消或重发任务都不会主动恢复文件。确认原进程已退出且结果仍为 `in_progress_or_unknown` 或 `needs_review` 时，保留原程序、数据目录和授权，用原任务号调用 `recover`。这里沿用前面修改说明文件的例子。工作台调用也要保持原应用、会话和批准的程序摘要。

~~~powershell
@{protocol=1; caller="local-owner"; tool="project-development"; action="recover"; task_id="edit"} | ConvertTo-Json -Compress | .\Tool.exe --state $state
~~~

- `completed` 表示已完成。按回执的字节数和 SHA-256 核对。已结束的任务仅返回原回执，不会覆盖后来修改的文件。
- `failed` 且 `error_code` 为 `not_published` 表示这次没有写入目标。新建的目标仍不存在，修改的原件已保留或恢复。分段任务先用 `probe` 查看已确认的前缀，再以新任务号续传。
- 仍然不确定时，保留目录和原始记录。没有最终改名记录、授权已变、其他程序占用或文件身份与摘要不符，都可能需要人工核对。不要把结果不明当作成功或直接删掉备份。本流程针对进程中断，未验证整机断电。

### 主人如何放弃失效的分段暂存

工具 0.1.5 起创建的传输支持主人本机清理，撤权后也能操作。用原来的工具数据目录和传输编号。下面以 B 站会话 `demo` 为例，先将 `$transfer` 设为该次传输的编号。直接调用产生的传输省略 `--caller bilibili --session demo`。

~~~powershell
$preview = .\Tool.exe --state $state --caller bilibili --session demo --cleanup-upload $transfer | ConvertFrom-Json
$preview
~~~

先核对编号和 `bytes`。确认要永久放弃这份暂存后，单独执行下一条。它只清理该传输的私有正文，项目文件不受影响。

~~~powershell
.\Tool.exe --state $state --caller bilibili --session demo --cleanup-upload $transfer --confirm-cleanup $preview.confirmation
~~~

成功时 `removed` 为真。工具会拒绝过期的确认值、正在传输或等待最终改名核对的暂存。旧版暂存缺少首次任务记录时也会拒绝清理。

### 在临时项目副本执行程序

项目开发工具 0.1.16 的 `server_windows_process` 适合跑测试、查看程序输出。工作站无需启动。**只对自己核对过的项目授予 `execute`。** 执行还需要 `list,read,recursive`。工作台要在同一根上另授对应应用和会话这四项权限。其余目录的文件权限保持不变。

工具按 `server_copy_preview` 返回的项目子目录版本和完整清单创建副本。Windows 隔离进程只挂载这份可写副本和只读运行时。项目原件、其他授权目录、任务账本均不挂载。副本改动不会写回原项目。需要把结果保存到项目时，先读取输出，再按目标目录的写入权限保存。

在项目工具目录打开 PowerShell，下面的示例会创建一个临时项目并运行程序。程序会在副本里创建一个文件。最后一行会显示临时项目和账本所在的位置。

~~~powershell
[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)
$OutputEncoding = [Console]::OutputEncoding
$demo = Join-Path ([IO.Path]::GetTempPath()) ([guid]::NewGuid().ToString())
$state = Join-Path $demo "工具数据"
$src = Join-Path $demo "项目"
$code = Join-Path $src "测试"
New-Item -ItemType Directory -Path $code -ErrorAction Stop | Out-Null
[IO.File]::WriteAllText((Join-Path $code "check.py"), 'from pathlib import Path; Path("copy.txt").touch(); print("测试通过")')
.\Tool.exe --state $state --grant demo --directory $src --allow list,read,recursive,execute
$q = @{protocol=1; caller="local-owner"; tool="project-development"; task_id="preview"; resources=@("demo"); action="query"; operation="server_copy_preview"; parameters=@{path="测试"; recursive=$true}}
$preview = $q | ConvertTo-Json -Depth 8 -Compress | .\Tool.exe --state $state | ConvertFrom-Json
if ($preview.state -ne "completed") { throw "请核对目录和清单" }
$i = $preview.result
$q.task_id = "check1"
$q.action = "submit"
$q.operation = "server_windows_process"
$q.parameters = @{source=$i.source; directory=$i.directory; resource_version=$i.resource_version; expected_sha256=$i.expected_sha256; program="check.py"; args=@(); timeout_seconds=60}
$done = $q | ConvertTo-Json -Depth 8 -Compress | .\Tool.exe --state $state | ConvertFrom-Json
if ($done.state -ne "completed" -or $done.process.exit_code -ne 0) { throw "请核对 check1 的回执和退出码" }
if (Test-Path -LiteralPath (Join-Path $code "copy.txt")) { throw "项目原件发生变化" }
$q.task_id = "read1"
$q.action = "query"
$q.operation = "server_process_read"
$q.parameters = @{process_task="check1"; stream="stdout"; encoding="utf8"}
$page = $q | ConvertTo-Json -Depth 8 -Compress | .\Tool.exe --state $state | ConvertFrom-Json
if ($page.state -ne "completed" -or $page.result.content.Trim() -ne "测试通过") { throw "未核实程序输出" }
$page.result.content
$demo
~~~

- `program` 填项目子目录内的相对路径，支持 `.py`、`.exe`。子目录用正斜杠分隔。`args` 是独立字符串数组，不接受 Shell 命令或宿主可执行文件路径作为入口。Python 可导入副本内的模块。依赖外部安装、网络、图形界面或特定系统权限的程序需单独验证。
- `timeout_seconds` 为正整数，默认 60 秒，从调用隔离运行器开始计时。提交终端等待进程结束。另开终端使用相同 `--state`，提交 `{"protocol":1,"caller":"local-owner","tool":"project-development","task_id":"check1","action":"status"}` 可查原任务，换成 `cancel` 可请求停止。仅收到取消请求不代表已经停止。`progress.processed` 依次表示副本核验、运行环境就绪和退出结果核验三个步骤。
- 同号提交相同内容不重复执行。`in_progress_or_unknown` 表示运行中或上次退出前未保存可靠结果，须核对后再决定是否新建任务。`process_timeout` 表示超时，`process_exit` 表示已确认非零退出码，可看 `process.exit_code` 和错误输出。
- 任务回执只带标准输出和错误输出的大小与摘要。`server_process_read` 使用同一根和原任务号，可选 `stdout` 或 `stderr`，支持 `offset`、`length`、`page_bytes`、`encoding`。默认每页 65536 字节，收到 `partial` 就用 `continuation` 作为下一次的 `parameters`。工具会核对完整日志摘要。更换程序、会话或变更授权后不能用旧回执读取正文。
- 运行时需容纳项目副本、运行环境及输出。正常结束清理临时副本和运行环境。私有目录 `component-tasks/project-development/process` 会保留输出日志和执行记录。`cleanup_pending` 为真或进程意外退出时可能有暂存残留。不要把密钥或账号材料放入参数、程序输出或待执行项目，不要共享私有目录。
- 开发构建通过 [prepare_windows_python.py](../scripts/prepare_windows_python.py) 核对固定版本的 Windows 嵌入式 Python，缓存缺失时需要联网下载。构建时把运行时、许可文件和隔离脚本嵌入 `Tool.exe`。直接运行 `go build` 生成的源码调试版没有该运行时，执行会返回 `runner_unavailable`。

## 主聊天的进程历史与暂停授权

本节适用于工作站主聊天的 `server_windows_process`。独立工具使用上节的[项目副本](#在临时项目副本执行程序)，两种入口不共享进程或历史。B 站和抖音工作台不能借用主聊天进程。

- 启动和读取输出需要家目录、文件和进程授权。`list` 和 `cancel` 仅返回状态。`status` 的 `output_included` 表示是否附带输出，`read` 在没有原授权时拒绝读取。
- 暂停家目录后，读过原文件或进程输出的回合失效。只要主人的进程权限仍然开启，可以在新回合查看状态或请求停止，随后按进程 ID 核对最终状态。
- 恢复家目录或重新保存工具授权后，旧版本授权下的进程仍可查状态，输出不会重新开放，依赖它的后台续办也会停止。没有启动授权凭据的旧记录同样只提供状态。请先核对原任务的实际结果，避免重复启动。

## 程序与数据

根目录只保留 AgentHomeStation.exe、manifest.json、许可证，以及 applications、publictools、env、data 四个目录。

- applications：应用包代码、清单、专用工具；应用包不附带空的 `config/`、`workspace/` 占位目录。微信、抖音等应用私有数据放 data/applications。
- publictools：公共工具包，每个工具一个带用途后缀的目录。包 ID 不随物理目录名变化；models/project/runtime 分别为模型、后端工程和执行入口，README.md 说明配置与用法。ComfyUI 工具包不存工作流或自定义节点数据。
- env：工作站自身的 Python、Windows Agent 运行器和媒体依赖；公共工具需要的运行环境以各自工具包中的入口为准。
- data/applications：应用登录、记忆、会话规则、回合、应用任务和媒体记录。
- data/publictools：工具配置、登记、任务、产物索引；catalog 存单一工作站工具登记和按内容摘要保存的安装版本。摘要目录是版本/完整性索引，不是多个大肥鱼。
- data/workspaces：大肥鱼的唯一工作区根；按应用分为 home、wechat、douyin、bilibili 等目录，内部资料由 Agent 自行整理。`home/works` 放成品，`home/templates` 放可复用模板，`home/Temp` 放过程草稿与日志。个人 ComfyUI 工作流在 `home/templates/comfyui`；旧 `home/workflows/comfyui` 校验复制后保留供回滚，模板列表只显示新目录。
- data/main_setting：工作站身份、管理密码、主记忆、日志、浏览器登录资料和桌面服务。
- data/tools：工具各自的运行状态和私有配置；`data/publictools` 存公共登记与目录索引，两个目录用途不同。
- data/resources：共享的音乐素材；`comfyui/workflows` 保存工作流图和登记，`comfyui/custom_nodes` 保存自定义节点。`data/voices` 保存声线模型；`data/artifacts/work-*` 保存不可变的受管产物原件与记录，`data/artifacts/标题` 保存独立展示标题，`data/artifacts/成品展示` 按需保存供资源管理器直接打开的带扩展名副本。展示副本不计入作品大全的新作品。

`applications` 与 `data/applications` 分别是应用程序和应用状态；`publictools` 与 `data/publictools` 分别是工具程序和工具登记。各工具自带的 Python/CUDA 运行环境有相同文件，但按各自入口独立运行，不能按哈希相同直接去重。`data/publictools/obs-preview/config` 是指向 `data/tools/obs-preview/config` 的目录联接，并未存第二份配置。

工作站临时任务目录归在 `data/main_setting/tmp`，本地视觉调用计数归在 `data/main_setting/local-vision-usage`；手工歌曲试验资料归在 `data/workspaces/home/works/music-experiments`。这些都不在 `data` 根部另开同级工作区。

`env/document-workshop` 仍由微信文档 OCR 与预览读取；`env/windows-station-rvc` 仍供工作站私有 RVC 控制使用；`env/windows-media`、`windows-agent-host` 和 `windows-python-cli` 是当前工作站依赖。旧 `env/windows-espeak-ng` 已归档，现用音频工具从自己的 `runtime/phonemizer` 读取。`env/windows-station-speech` 虽有包内等值的非缓存文件，仍待冷启动合成验证后再整理。

启动时将旧 fish_home/<身份>/home 原目录移入当前配置的工作区根下的 home；新构建和独立服务默认使用 `data/workspaces`。只有复数目录不存在时才沿用现有旧根 `data/workspace` 或 `data/managed-workspaces`。旧安装若仍配置旧根，需先核对并迁移资料再修改工作区根；两个非空根不能直接覆盖合并。旧工具登记的鱼身份目录移入 publictools/catalog。内部身份、工具登记内容、应用登录资料保持不变；目标冲突时保留双方内容并报告错误。空的旧容器仅在确认为普通空目录后逐层清理。

Build-Desktop 的 LocalStation 构建把经过清单验证的工具放入带用途后缀的 publictools。请使用独立 staging 目录构建，停止正式实例后部署，不直接合并真实模型和私有资料。

在 Windows 源码工作树执行以下命令，路径指向实际发行包。

~~~powershell
python -X utf8 scripts/update_windows_release.py --release E:\Agent\agent-home-workstation\dist\release
python -X utf8 scripts/update_windows_release.py --release E:\Agent\agent-home-workstation\dist\release --candidate <输出的候选目录> --apply
~~~

默认构建并校验候选。脚本复用经过清单验证的微信原生运行时并重新编译微信管理端、工作站 EXE 和服务。应用与工具按现有包 ID 更新程序清单所列文件。正式实例退出后，脚本逐文件进行同盘原子替换，更新发行与迁移清单，再启动工作站。健康门槛覆盖两个管理服务、原生就绪和账号在线状态。失败时有序退出候选进程并恢复程序文件及清单。证据和回滚清单留在脚本打印的事务目录。遇到意外断电时，保留锁和事务目录，先核对运行状态与回滚清单。

若启动器已退出但 8080、8082 或 6174 仍有监听，更新脚本会列出 PID、可执行文件路径及其是否属于当前发行包，然后在替换前停止。旧服务端没有可从脚本外部调用的优雅停机入口；脚本不会启动旧启动器来接管，也不会强制结束残留进程。由原实例正常关闭服务后再执行 `--apply`。单独构建候选不影响正在运行的发行包。

回合清理事务备份使用系统临时目录。YuE 中间文件归档在任务状态目录下，LPAC 退出后清理自身的空设备替代文件。音乐成品删除只核对仍处于活动资料目录的相关文件。待删除区中的历史文件由主人手动删除。

Clean-ReleaseDuplicates.ps1 在停机后核对旧无后缀工具的每个文件摘要，只整理有完全对应副本的目录；嵌套 env/env 保留外层环境，忽略旧运行清单差异；唯一/不同文件会使清理停止。所有冗余内容移到 E:\待删除，不直接删除。根目录历史服务 EXE 仅在规范服务文件存在且实例停止后移到待删除目录。

旧安装仍可能有 data/main_setting/runtime/runtimes。部分音乐配置直接引用此路径，因此必须同步迁移配置后才可整理；不得仅按同名判断可删除。当前服务已能从 release/env 发现公共工具运行环境；本机已同步音乐配置并将旧运行环境移到待删除目录。

权限页面通过当前通讯录分页读取可信账号昵称、微信号；原生身份 ID 保留在折叠管理区，不用昵称替换发送和鉴权主键。
