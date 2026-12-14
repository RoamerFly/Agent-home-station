# 微信原生接入依赖

原生客户端来源、固定提交与本地累计补丁见 `source-manifest.json`。源码由原仓库获取并保留其许可证；本项目不包含微信账号、会话、原始协议样本或原生构建环境。

固定的旧源码提交早于上游根许可证的加入。本目录 `LICENSE.upstream` 保留上游提交 `7527cfc455be74b258cba34f75f38523b59ba1c7` 明确授予的 MIT 许可证；Windows 构建按固定哈希校验并附带该文件，第三方 SILK、协议与媒体声明分别保留。许可证来源独立记录，不把后来的实现混入固定源码构建。

`research/patches/native-client-local-integration.patch` 是当前本机原生客户端相对于固定上游的完整累计补丁，涵盖语音播放/分段恢复、分享卡片元数据与引用处理。它替代早期单独的 `native-voice-playback-fix.patch`，两者不要重复应用。

只读采集已审查的源码差异：

```powershell
python scripts/sync_native_patch.py --source '<agent-wechat 源码目录>'
```

新机器在固定上游提交应用累计补丁，再构建Rust客户端。当前已经运行的账号数据不属于此步骤，不要覆盖或重建。

## Windows 独立微信预览 0.2.5

本版配套的原生服务在当前进程已验证登录且处于连接状态时提供 `executionScope`。管理端据此在同一 Windows 用户下协调自动回复。旧版服务无法提供此标识，新管理端会暂停启动。正式安装未随开发预览变更。

在固定提交应用累计补丁，在 `packages/native-client-rust` 下使用 Windows GNU 工具链、MinGW 和静态 OpenSSL 3.6.3 编译。设置 `OPENSSL_DIR` 指向对应头文件与静态库目录，`OPENSSL_STATIC=1`、`OPENSSL_NO_VENDOR=1`。回到工作站源码根目录执行第二条命令，示例路径按实际修改。

~~~powershell
cargo +stable-x86_64-pc-windows-gnu build --locked --release -p wx-native --bin wx --target x86_64-pc-windows-gnu
python scripts/prepare_wechat_native_preview.py --source D:\src\agent-wechat --exe D:\target\x86_64-pc-windows-gnu\release\wx.exe --openssl-license D:\src\openssl\LICENSE.txt --output D:\已核验组件\windows-x64
~~~

仅接收 `scripts/wechat_native_windows_x64.json` 中已核验的程序及许可文本。工具链或构建路径变化可能产生不同摘要，需要重新审核产物及依赖。不要直接替换摘要跳过检查。后续步骤见 [Windows 分包说明](../../docs/windows-release-layout.md)。
