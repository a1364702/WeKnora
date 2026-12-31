# Agent Note: 会话观察与服务端运行分离

Status: proposed

## Problem

切换设备或关闭发起页后，另一端需要知道正在执行哪一轮、已显示哪些片段、是否存在待确认操作，不能重复执行任务。

## Proposal

当前网页已单独接入[在线跟随](../../implemented/architecture/2026-12-30-web-remote-turn.md)与[单实例重连恢复](../../implemented/architecture/2026-12-31-web-turn-recovery.md)。以下跨设备持久运行及完整快照恢复仍是提案。

[S08](../../../../docs/design/personal-assistant/06-roadmap/phases/sync/08-messages.md) 和 [S09](../../../../docs/design/personal-assistant/06-roadmap/phases/sync/09-streaming.md) 提议服务端持有运行，观察者通过授权快照恢复消息、片段和工具状态。独立详情 SSE 是候选方案；[公共账号通道](../../implemented/architecture/2026-12-18-centrifuge-resource-notifications.md)的选型不等于详情协议已经落地。

## Alternatives considered

**仅沿用单轮 SSE 和现有续流。** 可继续读取已知活跃回答，但不能单靠它发现其他端后续发起的新轮次，也不能据此保证恢复全部工具和确认状态。

## Acceptance criteria

A 发问后关页，B 能恢复同一轮并看到最终结果；乱序、重连或片段缺口不会跨轮拼接、重复发问或重复执行。撤权后无法读取受保护的快照和片段。

## Risks

保存运行进度和分段会增加写入量；观察请求的中断不能被当成运行取消。结果未知的外部动作不能盲目重试。
