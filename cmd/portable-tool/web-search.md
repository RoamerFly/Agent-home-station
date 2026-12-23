# Windows 独立使用

完整解压后双击 `Tool.exe`，选择读网页、搜索、订阅源或联合检索。搜索词会发送到公共搜索服务。不要输入隐私信息。独立入口无需工作站、账号或 AI 密钥。

在工作站使用时，将本工具整个文件夹放进 `publictools`，在「项目工具 → 公共工具」打开本工具，核对清单后按聊天入口批准联网。独立 B 站和抖音在「总览与聊天」开启公开联网，独立原生微信在「模型与语音」为可信私聊授权。无需项目文件权限。只提交公开信息，结果会交给当前 AI。

在工具目录打开 PowerShell，以下命令输出 JSON。

- `.\Tool.exe read "https://example.com/" --limit 200` 读取正文。续读时把返回的 `next_offset` 和 `sha256` 分别传给 `--offset` 和 `--expected-sha256`。
- `.\Tool.exe search "公开关键词" --count 10 --limit 5` 查看首批结果。用 `--source bilibili` 限定 B 站视频。
- `.\Tool.exe discover "https://example.com/feed.xml"` 列出指定 RSS 或 Atom 订阅源条目。请换成真实订阅地址。

- `'{"mode":"products","query":"canvas tote bags","limit":4}' | .\Tool.exe research -` 查公开商品目录。可在命令末尾加 `--reference-file .\sample.png` 进行本地图片比较。不要将个人照片路径写进检索词。
- `'{"mode":"research","query":"Go context","detail":2,"limit":3}' | .\Tool.exe research -` 搜索并核对正文。读指定公开动态页面可传 `{"mode":"page","urls":["https://example.com/"],"render":"auto"}`。PowerShell 使用中文检索词时请用 UTF-8 管道或双击交互输入。
- 联合检索续查时，将上一次的 `next_offset` 作为 JSON 中的 `offset`。按 `sources` 核查未完成的来源，用 `body_read` 区分读到的网页和仅有标题的索引。独立工具退出后不保留检索缓存。

原有读取和检索可用 `--max-bytes`、`--timeout-seconds` 设置单次请求预算，公开读取协议最多 4 MiB。搜索结果或订阅摘要不能代替原文。以下为受管模式说明。
