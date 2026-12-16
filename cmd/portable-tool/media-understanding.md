# Windows 独立使用

完整解压后双击 `Tool.exe`，选择「图片观察」「语音转写」或「音频观察」。依次选择个人服务配置 JSON 和待处理文件，核对接收服务，确认后才会把所选文件的完整内容发送给该服务。请使用自己的可信服务并留意费用。没有设置工作站也能使用。工具不自动查找工作站密钥或聊天记录。

## 使用 audio.cpp 离线转写

可选装独立的 audio-cpp 包和本机 SenseVoice 资源。双击选择 4，依次选择可信的 audio-cpp 包内的 `Tool.exe`、该工具使用的资源配置 JSON、需要转写的 WAV。此模式只在本机运行，失败时不会切换到网络服务。资源配置示例见 audio-cpp 的 `README.md`。

```powershell
.\Tool.exe --config D:\语音资源\audio.json offline 试听.wav --audio-tool ..\audio-cpp\Tool.exe --chunk-seconds 30
```

## 在线或本机 HTTP 服务配置

只需填写要用的那一组。下面以本机接口为例，请按实际模型名称和完整接口地址修改。将配置保存在工具文件夹以外，例如 `D:\个人设置\media.json`，不要分享或上传到代码仓库。

```json
{
  "vision_endpoint": "http://127.0.0.1:8080/v1/chat/completions",
  "vision_model": "vision",
  "asr_endpoint": "http://127.0.0.1:8080/v1/audio/transcriptions",
  "asr_model": "whisper",
  "asr_format": "multipart",
  "audio_review_endpoint": "http://127.0.0.1:8080/v1/chat/completions",
  "audio_review_model": "audio"
}
```

服务需要 Bearer 密钥时按功能填写 `vision_key`、`asr_key` 或 `audio_review_key`。除本机回环 HTTP 外只接受 HTTPS，不跟随重定向。图片使用 OpenAI 兼容视觉接口，设置 `vision_backend` 为 `deepseek` 后可使用对应思考参数。转写接受单声道 16 kHz、16 位 PCM WAV，`multipart` 使用文件上传接口，`json` 使用原有的多模态转写协议。音频观察接口需要支持 WAV 输入与流式回复。

## 命令行

下面命令会直接发送指定文件。请先核对所用配置与文件。

```powershell
.\Tool.exe --config D:\个人设置\media.json image first.png second.jpg --prompt "两张图有哪些区别" --max-tokens 1024
.\Tool.exe --config D:\个人设置\media.json transcribe speech.wav --timeout-seconds 120
.\Tool.exe --config D:\个人设置\media.json audio music.wav --prompt "描述乐器和节奏"
```

图片支持 PNG、JPEG、GIF 和 WebP。结果包含输入摘要、覆盖范围和用量来源。`partial` 表示模型输出被截断，`unknown` 表示服务未提供可核对的用量。模型输出来自外部服务，请自行核实。以下为受管模式说明。
