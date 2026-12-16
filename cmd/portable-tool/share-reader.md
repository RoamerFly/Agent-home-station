# Windows 独立使用

解压完整目录，双击 `Tool.exe` 并粘贴公开分享链接。只读公开信息，视频号需要在微信工作台授权。不会下载或播放媒体。

在工作站使用时，将本工具整个文件夹放进 `publictools`，在「项目工具 → 公共工具」打开本工具，核对清单后按聊天入口批准联网。独立 B 站和抖音在「总览与聊天」开启公开联网，独立原生微信在「模型与语音」为可信私聊授权。无需项目文件权限。只提交公开信息，结果会交给当前 AI。

在工具目录打开 PowerShell，可用 `.\Tool.exe resolve "https://example.com/" --limit 200` 输出 JSON。用 `--offset` 和 `--expected-sha256` 传入上次的 `next_offset` 和 `content_sha256` 续读。媒体候选可用 `--candidate-offset` 和 `--candidate-limit` 分页。`--video-required` 要求提供视频来源。命令行返回的媒体地址可能带临时签名，请勿转发或上传日志。

每次公开请求最多 4 MiB，可用 `--max-bytes`、`--timeout-seconds` 指定预算。网页内容来自外部，请自行判断。以下为接入宿主时的说明。
