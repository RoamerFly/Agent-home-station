# B站工作台

入口为应用中心的哔哩哔哩工作台，分区包含「视频与评论」「批量互动」和原有「作品发布」。

## 当前功能

- 输入多行 BV 号或视频链接，去重后逐条读取标题、作者、时长、简介、播放和点赞统计。
- 列表多选、全选、批量点赞、取消点赞；逐项显示平台回执，可停止后续操作。
- 一级评论分页读取，回复直接绑定所选主评论。提交前检查该主评论属于当前视频，root 和 parent 使用同一主评论编号。
- 账号通过 Cookie 连接，先调用账号接口校验；已保存 Cookie 不返回页面。该账号连接独立于原有投稿 OAuth。
- 工作台 Cookie 与互动回执保存在 data/applications/bilibili/workbench，均为运行数据，不进入 Git。

## 接口

POST /api/local/apps/bilibili/workbench，通过本机主人登录与 CSRF 校验。

action 支持 status、login、logout、video、comments、thread、like、reply。

读取参数为 bvid、page、page_size；主评论每页为 B站协议要求的 1–30 条，楼中楼为 1–20 条。页面默认请求20条。视频列表逐项读取，不限制列表总数。

写操作需要 request_id；同编号同参数读取持久回执，变更参数或账号时拒绝复用。提交前持久化占位，网络结果不明时返回 unknown 并保留原操作，避免刷新或重启后重发。accepted 仅表示平台接口返回成功，不代表人工审核或客户端实际展示。

参考 BiliBox 私有源码中的 video.rs、comment.rs 的平台参数，使用本站 Go HTTP 客户端实现。平台数字以字符串传递，保留超过 JavaScript 安全整数范围的评论编号。

## 验证

2026-11-30：新后端定向测试、前端合成交互测试、JS语法、go vet、仓库检查及 Windows EXE 编译通过。真实公开视频详情、一级评论接口只读请求均返回 code=0。未执行真实点赞、评论回复、账号登录或桌面窗口视觉验收。

全量测试中的既有本机登录/投稿授权测试存在 Method Not Allowed 返回，撤下新路由后仍可复现；不视为全量测试通过。当前分支产物尚未替换正在运行的 release。
