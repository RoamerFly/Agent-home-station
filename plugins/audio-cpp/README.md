# audio.cpp 语音引擎

这是由工作站宿主接管的 Windows 本机 audio.cpp 适配器，提供登记模型的离线语音生成和语音识别。模型、运行目录和服务地址由主人登记，聊天工具只接收宿主核验后的结果。

Windows 安装包将可执行文件和 DLL 放在 `runtime/engine`，发音器放在 `runtime/phonemizer`，模型放在 `models`。使用 `./run-audio-cpp.ps1 -Mode cli -Arguments @('--help')` 查看引擎参数。使用 `./run-audio-cpp.ps1 -Mode server -ServerConfig "D:\个人配置\server.json"` 选择本机模型配置，省略时仅查找脚本同目录下的 `server.json`。支持 `-EngineDirectory`、`-PhonemizerDirectory` 覆盖默认资源目录。工作站管理的服务继续使用宿主独立登记的配置。
