# Windows 独立使用

完整解压后双击 `Tool.exe`，选择读网页、搜索或订阅源。搜索词会发送到公共搜索服务。不要输入隐私信息。独立入口无需工作站、账号或 AI 密钥。

在工具目录打开 PowerShell，以下命令输出 JSON。

- `.\Tool.exe read "https://example.com/" --limit 200` 读取正文。续读时把返回的 `next_offset` 和 `sha256` 分别传给 `--offset` 和 `--expected-sha256`。
- `.\Tool.exe search "公开关键词" --count 10 --limit 5` 查看首批结果。用 `--source bilibili` 限定 B 站视频。
- `.\Tool.exe discover "https://example.com/feed.xml"` 列出指定 RSS 或 Atom 订阅源条目。请换成真实订阅地址。

读取和检索可用 `--max-bytes`、`--timeout-seconds` 设置单次请求预算，公开读取协议最多 4 MiB。搜索结果或订阅摘要不能代替原文。以下为受管模式说明。
