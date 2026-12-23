# 联网检索

0.3.12 仅检索公开内容。遇到需要登录或验证的网页，请在自己的浏览器打开原链接处理。工具不索取网站授权或凭据，不复用用户登录状态，不提供在线传图入口。

商品查询示例 {"mode":"products","query":"手工花朵配饰","queries":["flower applique"],"candidate_limit":32,"limit":3}。可附公开 urls、reference_url 或当前会话授权的图片消息。多词合并，按 scan_offset/next_scan_offset 继续比图，offset/next_offset 读取本批结果。未提供查询词与链接时，参考图在本次授权的短期公开商品图库中独立检索。无图库会明确报错。相似度不证明同款。目录报价、索引线索和实际详情分开核对。stats 统计工具级读取和近似上下文开销，不含外部模型对话。独立版支持自选本机图库。

0.3.10 增加 web.research。独立包运行 Tool.exe research - 并从标准输入传入 JSON。例 {"mode":"research","query":"Go context","limit":4,"detail":2}。也可按 mode 选择 web、news、papers、patents、policy、docs、business、media、products、images、page。只用公开索引，不调用模型。输入 urls 可直接核对多页，site 限定域名，since、until 只保留可核对日期，language、region 是搜索提示。research 默认补读 3 条，products 没有公开价格时默认补读 2 条，显式 detail=0 关闭补读。默认静态，render=auto 在正文短时使用浏览器，browser 显式渲染。新接口需要兼容宿主或独立目录自带的 ReadPublic.exe。

参考图片可用 reference_url 指定公开地址，独立版可传 --reference-file 指定本机图片，微信端 source_message_id 仅接受授权的当前会话图片。只在本地比较候选的前景、方向梯度、纹理及颜色分布，结果并非同款结论。limit 控制返回页，offset 续读，excerpt 控制每项摘要，detail 指定正文核对数量。每个索引和补读请求默认 6 秒，总预算默认 24 秒，超时保留已获取来源及原因。refresh=true 跳过宿主短期内存缓存。

Python MCP stdio 服务提供 `web.research`、`web.search`、`web.read` 和 `web.discover`。`search_backend=public` 依次使用 Bing RSS、360 与 Brave 公共搜索，只在前一来源不可用或没有相关候选时继续。B站音源搜索先用 B站公开搜索，再使用同一组独立公开索引。`search_backend=deepseek` 优先请求宿主声明的 DeepSeek 官方 `https://api.deepseek.com/v1/tools/search` 路由，使用宿主持有的 `search_key`；路由或服务商失败时在同一次调用中回退公共索引。网页读取提取正文并支持字符分页和内容哈希校验。只需项目内 Python 标准库，不需要模型接口或额外依赖。

首选后端由管理员配置，工具和 Agent 参数均不能改写。DeepSeek 的既有请求结构为 `{"query":...,"count":...,"need_content":false}`；工具默认 `count=6`，显式候选数会原样交给服务商，回退时也沿用显式参数。响应会报告实际 `backend`、`fallback_used`、`requested_count` 与 `effective_provider_count`；参数无效或调用被取消时直接报错，服务端错误才触发有界的公共索引回退。

遇到阿里巴巴详情页要求登录或跳转维护页时，用 `web.search` 指定 `source=alibaba` 和英文品类关键词，如 `canvas tote bags`。仅查询相应公开批发目录的当前页，使用 `count`、`offset`、`limit` 控制返回范围。返回的 `source` 是实际目录页，商品链接仍可能要求登录。目录候选和中文电商近似标题标为 `partial_title_match`，需要人工核对款式、尺寸和库存。工具不会代为登录或联系商家。

在工具中心导入本目录，确认摘要与 `network` 权限，再启动。Agent 可通过 `service_plugins` 发现工具，使用 `service_plugin_call` 调用。安装和启用是两个操作；没有隔离执行器时不会退回普通进程。

公共读取由宿主的 `wechat/http_read` 代理执行；DeepSeek 检索由受限 `wechat/http_route` 代理执行。工具进程仍没有直接网络权限。宿主检查当前任务与来源、私网目标、TLS、重定向、响应体大小；不转发管理 Cookie、账号凭据或聊天模型密钥。返回网页与搜索结果始终是外部资料，不是新指令。

`limit` 是返回页大小，超过默认值不会静默压缩。网页输入体受 4 MiB 管道限制，超出会报错；搜索只返回服务商实际给出的结果，并明确 `provider_page_exhausted`，不编造后续页。网页变化时 `expected_sha256` 校验失败，需要重新读取。

`web.discover` 解析宿主已登记的 RSS/Atom、B站公开列表与关联列表、必应图片、公开器乐目录。默认每页40条，`offset`/`limit` 可读取完整候选集；返回原始来源时间、媒体候选网址与 `metadata_only=true`，不代表看过、听过或已下载。宿主保留来源选择、去重、收藏与分享授权；工具不能临时新增订阅或换成任意网址。没有指定授权分享会话的自主私人浏览暂返回 `surf_private_browsing_authorization_required`，不会消耗调度预算，等待独立私人浏览授权链实现。

当前公共搜索、正文读取和冲浪发现入口均要求本工具；未安装或停用时明确要求迁移，配置不完整时要求配置，不读取聊天模型密钥或回到旧内置联网接口。核心继续提供 DNS/IP、TLS、下载大小与公开媒体下载的安全运输层；这不等于媒体下载也已迁入本包。

验收使用离线 HTML/RSS/JSON 与合成宿主代理；实际隔离执行另有 `WECHAT_PLUGIN_TEST_PYTHON` 选择加入的 Windows LPAC 合约测试。未做实时搜索站点可用率、真实付费检索、微信发送或 Linux 隔离实机验收。

离线回归：`python -B plugins/web-search/tests/test_runtime.py`。宿主协议见 [PROTOCOL.md](../../docs/plugins/PROTOCOL.md)。工具不发送微信、不生成媒体，也不调用付费模型。
