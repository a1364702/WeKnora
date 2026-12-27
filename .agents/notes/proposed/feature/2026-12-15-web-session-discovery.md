# Agent Note: 在线另一端发现本人普通网页会话

Status: proposed

## Problem

新会话的创建回执只到达发起页。另一端即使已连接，也无法仅靠续接已知消息发现新的会话。

## Proposal

按 [P01](../../../../docs/design/personal-assistant/06-roadmap/phases/01-multi-platform-sync.md) 将[提交后信号](../../implemented/architecture/2026-12-24-typed-session-signals.md)接到[账号通知](../../implemented/architecture/2026-12-18-centrifuge-resource-notifications.md)。确认实际所有者、租户成员资格和普通网页可见性后只发引用，另一端[回查列表](../../implemented/architecture/2026-12-17-online-state-refresh.md)。创建写入的[请求防重](../../implemented/feature/2026-12-15-session-create-idempotency.md)与列表去重分别验证。

[统一同步服务](../../implemented/architecture/2026-12-26-shared-sync-service.md)和创建防重已接入会话列表，真实双浏览器验收未完成。

## Alternatives considered

**只在刷新或重连时重新加载。** 能修正离线结果，却不能让一直在线的另一端及时发现新会话。只手动注入模拟通知也无法证明生产装配有效。

## Acceptance criteria

使用实际启动路径与两个独立浏览器，通过 [M0 演练](../../../../docs/design/personal-assistant/06-roadmap/03-milestones.md)。保持连接时，创建和自动标题无需刷新可见且只出现一次；不打断另一端输入。离线删除不复现，其他账号、其他租户和已失权连接收不到私有编号。

## Risks

删除后普通详情可能已不可查。不能把缺失的来源信息当作允许推送，也不能让投递失败触发业务重写。组件测试通过不代表端到端已验收。
