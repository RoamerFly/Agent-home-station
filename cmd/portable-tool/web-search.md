# Windows 独立使用

完整解压后双击 `Tool.exe`，选择读网页、搜索、订阅源或联合检索。搜索词会发送到公共搜索服务。不要输入隐私信息。独立入口无需工作站、账号或 AI 密钥。

在工作站使用时，将本工具整个文件夹放进 `publictools`，在「项目工具 → 公共工具」打开本工具，核对清单后按聊天入口批准联网。独立 B 站和抖音在「总览与聊天」开启公开联网，独立原生微信在「模型与语音」为可信私聊授权。无需项目文件权限。只提交公开信息，结果会交给当前 AI。

在工具目录打开 PowerShell，以下命令输出 JSON。

- `.\Tool.exe read "https://example.com/" --limit 200` 读取正文。续读时把返回的 `next_offset` 和 `sha256` 分别传给 `--offset` 和 `--expected-sha256`。
- `.\Tool.exe search "公开关键词" --count 10 --limit 5` 查看首批结果。用 `--source bilibili` 限定 B 站视频。
- `.\Tool.exe discover "https://example.com/feed.xml"` 列出指定 RSS 或 Atom 订阅源条目。请换成真实订阅地址。

- `'{"mode":"products","query":"canvas tote bags","limit":4}' | .\Tool.exe research -` 查公开商品目录。可在命令末尾加 `--reference-file .\sample.png` 进行本地图片比较。不要将个人照片路径写进检索词。
- `'{"mode":"research","query":"Go context","detail":2,"limit":3}' | .\Tool.exe research -` 搜索并核对正文。读指定公开动态页面可传 `{"mode":"page","urls":["https://example.com/"],"render":"auto"}`。PowerShell 使用中文检索词时请用 UTF-8 管道或双击交互输入。
- 联合检索续查时，将上一次的 `next_offset` 作为 JSON 中的 `offset`。按 `sources` 核查未完成的来源，用 `body_read` 区分读到的网页和仅有标题的索引。默认退出后不保留检索缓存。

## 查商品和本地以图搜图

在 PowerShell 7 中，先把公开商品特征存入自选图库，再换图查相似项。请将示例图片换成本机文件。

~~~powershell
'{"mode":"products","query":"帆布包","queries":["canvas tote bags"],"candidate_limit":32,"limit":3}' | .\Tool.exe research - --gallery bags --reference-file .\sample.png
'{"mode":"products"}' | .\Tool.exe research - --gallery bags --reference-file .\another.png
~~~

- 第一步也可省去参考图，只建库。第二步只搜索图库，不联网。可用英文、数字、短横线、下划线命名，最长 48 字符。每库最多 256 条，24 小时后过期。可手动删除 %LOCALAPPDATA%\AgentHomeStation\web-search 中对应的 catalog-名称.json。图库保存公开商品记录及特征，不保存参考图或它的特征。
- 商品检索默认比对前 32 个候选，只返回 3 个。翻看当前批用 next_offset。查下一批用 next_scan_offset 填入 scan_offset，同时将 offset 归零，保持其他条件不变。明确尺寸可写入 query，例如 20×30cm。视觉相近仍需核对规格、商家和起订量。
- stats 中 reads 是受控读取调用数，包含 image_reads，重定向和内部重试不另计。cache_hits 是缓存命中数，compared 是已比对条目数。estimated_input_tokens、estimated_output_tokens 是 JSON 粗估值，不含图片二进制、聊天历史和模型提示词。工具本身不调用模型。

## 本人单次授权

双击选择第 5 项，或运行 ` .\Tool.exe session 1688 --seconds 180 `。可换为 taobao、alibaba、lens 或支持的商品详情链接。只在本人控制的交互终端使用。

1. 核对网站，输入 OPEN。浏览器使用独立临时配置。本人可自行登录或通过网站识图入口选择图片，这会将信息交给网站。请勿上传未授权的图片。
2. 在识图结果页输入 MATCHES 获取最多三条商城线索，或只打开一个商品页，输入 READ 读取商品字段。
3. 核对提示后输入 YES 确认。回车取消，超时退出。工具不会自动登录、上传、下单或联系商家。

原有读取和检索可用 `--max-bytes`、`--timeout-seconds` 设置单次请求预算，公开读取协议最多 4 MiB。搜索结果或订阅摘要不能代替原文。以下为受管模式说明。
