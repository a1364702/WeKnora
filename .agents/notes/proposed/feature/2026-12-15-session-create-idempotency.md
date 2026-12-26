# Agent Note: 用稳定请求号区分会话创建重试与新意图

Status: proposed

## Problem

服务端写入成功但客户端未收到响应时，同一用户重试可能创建两个不同 ID 的会话。

## Proposal

按 [S06](../../../../docs/design/personal-assistant/06-roadmap/phases/sync/06-create.md) 将请求键限定在租户和本人范围，与创建同事务保存回执。创建和提交首问分别确认。该设计尚未提供服务端幂等保证。

## Alternatives considered

**只在[双端列表](2026-12-15-web-session-discovery.md)按会话 ID 合并。** 能消除同一条回执和通知的重复显示，但两次写入产生不同 ID，列表不能推断用户意图。

## Acceptance criteria

重放同键同参请求只创建一次，异参返回冲突，跨账号不能读取回执。删除后的旧键不能重建会话；超时重试不自动重复发首问。

## Risks

回执有保留期限和隐私成本，删除时要同时考虑参数清理与旧键防重。旧调用未传请求号时无法获得相同保证。
