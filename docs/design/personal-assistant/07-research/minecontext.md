# 07.03 MineContext：把观察整理成经历

v1.0 · 选型调研 · [总目录](../README.md) · [上下文理解](../03-business/09-context.md) · [时间线](../03-business/10-timeline.md)

## 如何少问一句「为什么收藏」

看 [MineContext 的原始与处理后对象](https://github.com/volcengine/MineContext/blob/main/opencontext/models/context.py)、[采集组件](https://github.com/volcengine/MineContext/blob/main/opencontext/context_capture/base.py) 和[上下文类型](https://github.com/volcengine/MineContext/blob/main/opencontext/models/enums.py)。采集器报告原始材料，处理器提取、合并并分类，日报和洞察使用处理后的记录。

| 观察材料 | 可以自动做的事 | 仍然未知 |
| --- | --- | --- |
| 连续阅读两个包的许可说明 | 归到同一研究轨迹 | 最终是否采用其中一个包 |
| 本人说「这个许可不适合发布」 | 将原话关联到对应选择 | 是否排除所有同类许可 |
| 在项目中删除依赖 | 记一次变更并关联可能原因 | 该决定是否带来长期收益 |

在 WeKnora 先用聊天和主动剪藏验证：让使用者重看昨日经历，记录关联正确、错误和不确定的数量；删除一条来源，再看依赖它的解释是否消失。只有桌面信息能明显改善找回率时，才增加用户选择开启的本地活动来源。

[上游项目](https://github.com/volcengine/MineContext)采用 Apache-2.0。借鉴记录分层，不要求持续录屏。导入前单独核对平台支持、采集可见性和模型处理位置。
