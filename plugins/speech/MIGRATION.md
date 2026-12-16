# 从旧 speech 迁移

1. 保留原 `speech-config.json`、声线库、模型、参考素材与任务记录。先使用迁移预览核对来源和缺失项。
2. 旧云端字段可保留为停用配置。经管理员确认后才写入，旧密钥保留在宿主私密配置。`tts_endpoint`、`tts_model`、`default_voice` 和 `default_instruction` 只记录原设置，无法据此恢复服务。
3. 需要本机 GPT-SoVITS 声线时，在 `station-speech` 登记自己有权使用的资源，核对声线 ID 和文件摘要后再试用。旧 `local_profile_id` 或仅存在的项目清单不能证明资源获准使用。旧声线不可用时不发起其他合成请求。
4. 离线通用语音可选 `audio-cpp`。图片、音频观察和转写由 `media-understanding` 处理。音乐与换声由相应独立工具负责。

旧任务状态不确定时，请先查询原回执。不要重新提交合成或投递。回退前保留新旧数据副本，避免覆盖新增回执。
