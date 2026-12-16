# 音频工坊 · Windows x64

解压后保留整个 `audio-workshop` 文件夹。双击 **Tool.exe**，选择整数 PCM WAV，输入起点秒数、保留秒数及是否转为单声道，再选择一个新文件名。按回车可用默认值。原文件和已有输出均保留。

**示例**　从第 5 秒开始保留 10 秒，混合为单声道。依次输入 `5`、`10`、`y`。可以输入小数。时长留空将处理到末尾。结果为原采样率的 16 位 PCM WAV。

需要让工作站发现时，将整个文件夹放入 `publictools`，确保 `publictools/audio-workshop/plugin.json` 存在。工作站仍按任务授权输入与输出。独立运行无需工作站、微信、全局 Python 或模型。

## 命令行

在工具文件夹内打开 PowerShell，按实际位置更改两个文件路径。

```powershell
.\Tool.exe --input "D:\素材\录音.wav" --output "D:\素材\片段.wav" --start 5 --duration 10 --channels mono
```

默认从开头处理到末尾，声道参数默认 `preserve`。成功返回 JSON，其中 `coverage` 标明实际覆盖范围，`outputs` 列出路径、大小、SHA-256、采样率、声道和帧数。输出文件名需以 `.wav` 结尾，所在文件夹须已存在。遇到 `audio_output_exists` 请另选文件名。当前单次输入和输出各限 512 MiB。

## 受管接口
