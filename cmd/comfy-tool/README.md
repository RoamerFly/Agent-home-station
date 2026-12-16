# Windows 独立版 · ComfyUI 图像与视频生成

完整解压后双击 `Tool.exe`。选择「查看工作流」即可离线查看模板与可调整参数。选择「提交」前，请先启动自己的 ComfyUI，并确认对应模型和节点已经安装。此包只提供工具，未附带推理引擎或模型，无需工作站或微信。

- 使用仅监听 `127.0.0.1` 的 ComfyUI，默认端口 8188，也可以填写自己的端口。当前协议兼容 0.37.2、0.44.0 和 0.45.0。
- 工作流目录留空时使用内置模板。使用自己的登记文件时，选择含 `registry.json` 和对应 API 图文件的目录。只使用你审核过的工作流。图的 SHA-256 必须与登记一致。
- 查看输出里的 `parameters`。把所需参数按 ID 写进 UTF-8 JSON 文件，数值和布尔值请保持原类型。图像参数使用该后端输入目录已有的文件名。工具不上传本机文件。
- 提交时给出一个全新的任务文件路径，例如 `first.json`。查询、取消、导出时选择同一文件。请勿编辑任务文件。若连接中断，先查询原任务，避免重复排队。重启工具仍可查询，重启后端或端口易主后需到原后端核对历史。

## 命令行

在工具目录打开 PowerShell。先查看可用模板，按实际情况替换端口、工作流 ID 和输入文件。把 `{"prompt":"一只蓝色的纸船"}` 保存为 `inputs.json`，再按模板的必填项补齐其他参数。

```powershell
.\Tool.exe list
.\Tool.exe run --workflow qwen21-text-to-image-hq --inputs inputs.json --port 8188 --ticket first.json
.\Tool.exe status --ticket first.json
.\Tool.exe export --ticket first.json --output first.png --index 0
```

用自己的工作流时，给 `list` 和 `run` 同时加上 `--workflows "D:\我的工作流"`。每个请求可用 `--timeout 3m` 设置超时。`submitted` 表示后端已接收。等 `status` 返回 `completed` 后再导出，图片编号从 0 开始，视频使用 `.mp4`。导出不会覆盖已有文件。视频回读只核对来源和基础容器，未验证播放质量。

确需取消时执行 `.\Tool.exe cancel --ticket first.json`。只向对应任务发出请求，随后再用 `status` 核对结果。工具不操作其他队列，不代替应用发布或发送成品。
