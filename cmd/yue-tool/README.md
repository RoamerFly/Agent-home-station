# YuE 作曲 · Windows 独立版

解压整个 `yue` 文件夹。准备只监听 `127.0.0.1` 的本机 ComfyUI，安装 YuE2 工作流需要的节点和模型并启动后端。双击 `Tool.exe` 可预检、提交、查询、取消或导出。此工具带有原创和翻唱两套 API 工作流，不含后端、模型和 FFmpeg，无需工作站。

## 原创

新建 `song.json`，保存为 UTF-8。以下是可编辑的参数示例。

```json
{
  "mode": "original",
  "style": "acoustic guitar, soft drums",
  "lyrics": "[Verse]\n清晨的风吹过小巷\n一扇窗迎来阳光",
  "duration_seconds": 50,
  "min_duration_seconds": 40,
  "seed": 7,
  "vocal_gender": "female",
  "planning_mode": "full",
  "sampling": {"render": {"steps": 32}}
}
```

在工具目录打开 PowerShell，依次执行。预检只读取节点参数。提交前请核对返回的实际参数。端口默认 8188，可改成自己的端口。生成耗时取决于模型和硬件。

```powershell
.\Tool.exe plan --inputs song.json --port 8188
.\Tool.exe run --inputs song.json --port 8188 --ticket first.json
.\Tool.exe status --ticket first.json
.\Tool.exe export --ticket first.json --output 完成.flac --ffmpeg "D:\FFmpeg\bin\ffmpeg.exe"
```

- 提交会先新建任务文件，请保留它。结果不明时只查询原任务，避免重复生成。若要停止，用 `.\Tool.exe cancel --ticket first.json` 后再查状态。请保持原 ComfyUI 实例运行。
- 导出时请将示例路径换成可信的本机 FFmpeg。程序检查成品来源、摘要、解码结果和时长，再保存到新文件。`--timeout 5m` 可调整本次命令的等待时长。
- `planning_mode` 可用 off、melody 或 full。`text_guidance_scale`、`sampling` 可依节点实际范围指定。声别提示 female 或 male 不选择特定声线。

## 翻唱

仅使用有权处理的录音。将 `mode` 改为 `cover`，删除 `planning_mode` 或设为 `reference`，增加 `"reference_mode": "melody"` 或 `"reference_mode": "full"`。在预检和提交命令后都加 `--reference "参考.wav"`，提交使用新的任务文件。参考须为 64 MiB 以内的 PCM16 WAV。仅提交时会把该录音复制到本机后端输入目录，请自行管理该目录、历史和成品。工具不会发送消息或调用工作站人格。
