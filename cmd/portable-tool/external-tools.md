# Windows 外部工具连接

完整解压，双击 `Tool.exe`，输入自己信任的登记 JSON 文件路径查看可用名称。无需启动工作站。独立入口不会自动加载任何工作站配置。

登记文件沿用工作站的 `connections` 和 `mcp_servers` 结构。下面的例子假设你已经有一个接收 JSON 的本机服务，返回 `{"text":"结果"}`。把示例另存为 `services.json`，按实际服务调整网址、方法和字段。密钥应放在个人配置的 `secrets` 中，用模板引用，勿放在参数、网址、命令行或分享包里。

```json
{"connections":[{"enabled":true,"manifest":{"id":"local","name":"本机服务","tools":[
  {"name":"echo","description":"回显","input_schema":{"type":"object"},"url":"http://127.0.0.1:8080/echo","method":"POST","body_template":{"text":"{{arg.text}}"},"text_path":"text"}
]}}]}
```

在工具目录打开 PowerShell，将 `{"text":"你好"}` 另存为 UTF-8 文件 `input.json`，然后运行以下命令。

```powershell
.\Tool.exe --config services.json list
.\Tool.exe --config services.json call local__echo --input input.json
```

仅对自己登记且有权限的服务操作。以下命令需换成实际登记名称，任务需同时声明 `job` 和 `poll`。`start` 会创建新任务文件，不覆盖已有文件。`poll` 每次查询一次。只有服务配置了取消接口且确实需要取消时才执行 `cancel`。`cancel_ack` 仅表示接口已响应，请再查询实际状态。发生连接中断、提交结果不明或任务文件为空时，请先在服务端核实，避免重复提交。登记文件改变后旧任务会拒绝跨配置操作。

```powershell
.\Tool.exe --config services.json start local__render --input input.json --ticket first.json
.\Tool.exe --config services.json poll first.json
.\Tool.exe --config services.json cancel first.json
.\Tool.exe --config services.json mcp-list localmcp
.\Tool.exe --config services.json mcp-call localmcp echo --input input.json
```

MCP 支持 HTTP 服务的目录分页（`--cursor`）与允许的文本工具调用，调用时填写原始工具名。独立入口不启动任意 stdio 命令，不处理仅有 poll 的旧任务或平台投递。以下说明适用于宿主接入。
