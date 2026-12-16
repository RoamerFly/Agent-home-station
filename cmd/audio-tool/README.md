# audio.cpp 离线语音工具 · Windows x64

双击 `Tool.exe`，输入 1 查看模型，2 朗读文字，3 将 WAV 转为文字。无需打开工作站或启动网络服务。工具只处理本次指定的文本和音频，不负责发送。

## 准备本机资源

这个 ZIP 提供工具入口。引擎、模型和发音器需要自行准备。只使用你信任且有权使用的文件。可使用下列任一方式。

1. **已有资源**　把下面的示例保存为 `audio.json`，根据实际目录修改。双击工具后输入配置文件的路径。相对路径从配置文件所在位置开始，整个资源目录可一起移动。
2. **放在工具旁**　按下面的目录放置，双击时配置路径直接回车。要将工具放入工作站的 `publictools` 时，建议使用第一种方式，将大文件与工具程序分开，升级程序无需重装资源。

```text
audio-cpp/
  Tool.exe
  runtime/
    engine/            audiocpp_cli.exe、配套 DLL 与 model_specs 目录
    phonemizer/        libespeak-ng.dll 和 espeak-ng-data 目录
  models/
    Kokoro-82M-GGUF/   语音合成 GGUF 文件
    SenseVoice-Small-GGUF/   语音识别 GGUF 文件
```

```json
{
  "engine": "runtime/engine",
  "phonemizer": "runtime/phonemizer",
  "models": "models",
  "tts_model": "Kokoro-82M-GGUF/kokoro-82m-q8_0.gguf",
  "asr_model": "SenseVoice-Small-GGUF/sensevoice-small-q8-audiocpp-v1.gguf"
}
```

若模型目录里只有一个 `kokoro-*.gguf` 或 `sensevoice-*.gguf`，可省略对应模型项。两个模型分别选装。Kokoro 需要发音器，SenseVoice 的定长分段无需额外模型。

## 命令行

在工具目录打开 PowerShell。未指定 `--config` 时使用上述默认布局。也可分别使用 `--engine`、`--phonemizer` 和 `--models` 覆盖资源位置，命令行目录从当前工作目录解析。`--model` 可指定绝对路径或相对模型目录的文件。

```powershell
.\Tool.exe models --config D:\语音资源\audio.json
.\Tool.exe synthesize --config D:\语音资源\audio.json --text "你好，今天是星期一。" --voice zf_xiaobei --speed 1 --output 试听.wav
.\Tool.exe transcribe --config D:\语音资源\audio.json --input 试听.wav --output 结果.txt
```

- 默认使用 CPU、4 个线程，超时 5 分钟。可设置 `--backend`、`--threads`、`--timeout 10m`、`--language` 和 `--family`。已验证的模型家族为 `kokoro_tts` 和 `sense_asr`。其他模型需提供对应的引擎和参数支持。
- 合成时可指定内置声线和正数语速，默认中文声线 `zf_xiaobei`。结果为 PCM16 WAV。
- 转写默认按 30 秒定长分段。可用 `--chunk-seconds 20` 更改，或用 `--chunk-mode none` 处理整段。`--chunk-mode vad` 或 `auto` 依赖语音活动检测模型，可通过 `--vad-model` 指定。未提供输出路径时直接返回 JSON 中的 `text`。
- 使用新的输出文件名，工具不会覆盖已有文件。模型目录列表只能证明文件存在，实际兼容性以运行结果为准。
