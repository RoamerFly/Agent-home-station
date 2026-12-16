# RVC 换声与人声分离

解压 `rvc` 文件夹，双击 `Tool.exe`，拖入自己的配置 JSON。按回车查看声线，输入 1 换声或 2 分离。独立入口只处理本机文件，无需工作站，不发送成品。

## 准备配置

请自备可信的 RVC 工程、专用 Python 和所需模型。工具使用支持 `infer.cli` 的工程，分离使用同一工程下的 `tools/pymss/cli.py`。只使用有权使用的录音和声线。配置中的程序和模型以本人身份加载，请自行核实来源。独立配置与工作站的受管服务登记分开保存。

在工具包外创建私人目录，把以下内容保存为 `rvc.json` 并改成自己的位置。相对路径以配置文件为准，也支持绝对路径。仅换声时可省略 `separation_models`，仅分离可省略 `profiles`。

```json
{
  "python": "engine/python.exe",
  "project": "project/rvc-upstream",
  "separation_models": "models/separation",
  "profiles": [
    {"id": "demo", "model": "voices/demo.pth", "index": "voices/added_demo.index", "speaker_id": 0}
  ]
}
```

## 从 PowerShell 使用

在工具包目录运行。示例中的私人目录是与工具包并列的 `mine`。输出的父文件夹要已存在，工具不会替换已有文件或目录。

```powershell
.\Tool.exe voices --config ..\mine\rvc.json
.\Tool.exe separate --config ..\mine\rvc.json --input ..\mine\歌曲.wav --output ..\mine\分轨 --device cpu
.\Tool.exe convert --config ..\mine\rvc.json --voice demo --input ..\mine\人声.wav --output ..\mine\换声.wav --pitch 0
```

- 分离使用已安装的 `MGM_MAIN_v4.pth`，可用 `--model` 更换，`--param key=value` 可多次传入。请先准备好模型及配套文件。输出为新文件夹，每个分轨的文件名和摘要见结果。换声时把示例的输入换成实际人声文件。
- 没有索引可在配置中省略 `index`，换声时明确传入 `--index-rate 0`。需要索引时直接指定 added 文件。说话人编号从 0 开始，默认 0。
- `voices` 返回模型、索引和说话人编号共同决定的版本。加 `--version` 指定已核对的版本。`convert --help` 可查看音高、重采样、响度和保护参数。
- 运行中显示 `job_id`。另开终端运行 `.\Tool.exe status --config ..\mine\rvc.json --job 编号`，将 `status` 改成 `cancel` 可请求取消。可用 `--timeout 20m` 指定等待时长。配置旁的 `.jobs` 保存任务状态，不会向工作站提交任务。
