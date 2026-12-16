# 本机语音 · Windows 独立工具

解压 `station-speech` 文件夹。双击 `Tool.exe`，拖入登记文件，回车查看声线，或选择合成。无需登录、工作站或云端密钥。输出目录要已存在，工具不会覆盖文件或发送音频。

## 第一次登记

包里有控制程序和 `runtime/control/gpt_sovits.py`。请自备可信的 GPT-SoVITS v2 项目、专用 Python 与依赖、基座模型、FFmpeg、NLTK 数据和有权使用的声线。项目和运行器会以当前用户身份执行，只使用自己核实过的程序和配置。

1. 在工具目录外新建私人文件夹，例如与 `station-speech` 并列的 `voices`。在里面保存 UTF-8 文件 `draft.json`，照下方示例修改。路径可用绝对路径，或相对该 JSON 的路径。`packages` 可选，填写单独的依赖目录。
2. 运行下方登记命令，工具核对资源并写入运行器、权重、参考音频和参考文本的 SHA256。登记文件和草稿须放在同一文件夹。已有版本 1 登记且路径有效时，可直接使用自己的副本。
3. 查看声线并用精确的编号合成。示例语速 1，范围按照登记值，默认 0.5 至 2。可加 `--language all_zh` 和 `--timeout 10m`，等待时长默认 5 分钟，0 表示一直等。

```json
{
  "schema_version": 1, "enabled": true, "device": "cpu",
  "project": "project", "base_models": "models", "python": "engine/python/python.exe",
  "media": "media", "nltk_data": "engine/nltk", "packages": "engine",
  "runner": "../station-speech/runtime/control/gpt_sovits.py",
  "voices": [{
    "id": "demo", "label": "我的声线", "gpt": "demo/gpt.ckpt", "sovits": "demo/sovits.pth",
    "reference": "demo/sample.wav", "prompt": "demo/sample.txt",
    "prompt_language": "all_zh", "text_language": "all_zh"
  }]
}
```

在工具文件夹打开 PowerShell，依次运行以下命令。

```powershell
.\Tool.exe register --config ..\voices\draft.json --output ..\voices\mine.json
.\Tool.exe voices --config ..\voices\mine.json
.\Tool.exe synthesize --config ..\voices\mine.json --voice demo --text "你好" --speed 1 --output ..\voices\试听.wav
```

## 查询和取消

合成开始时终端会显示 `job_id`。另开 PowerShell，把下方的编号换成实际值。任务结束后仍能查状态和成品摘要。取消只作用于尚未交付的本机任务。

```powershell
.\Tool.exe status --config ..\voices\mine.json --job 编号
.\Tool.exe cancel --config ..\voices\mine.json --job 编号
```

登记文件旁的 `.jobs` 文件夹保存状态，不保存合成文字和音频。进程中断后可查到 `interrupted`，不会自动重试。升级时保留私人目录，更换运行器或声线后请核实来源并从草稿登记到新文件。请勿分享私人目录。工作站授权、任务与聊天发送仍由工作站管理。
