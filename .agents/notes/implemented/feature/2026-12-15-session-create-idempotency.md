# Agent Note: 用稳定请求号区分会话创建重试与新意图

Status: implemented

## Problem

服务端写入成功但客户端未收到响应时，同一用户重试可能创建两个不同 ID 的会话。

## Decision

按 [S06](../../../../docs/design/personal-assistant/06-roadmap/phases/sync/06-create.md) 将普通网页会话创建请求键限定在租户和本人范围，创建时同事务保存参数摘要、会话 ID 和首次时间。重放先核实当前可见范围，再用相同入参重建最初回执，不重复投递事件。软删与硬删后保留防重键，不允许原请求复建会话。

## Alternatives considered

**只在[双端列表](../../proposed/feature/2026-12-15-web-session-discovery.md)按会话 ID 合并。** 能消除同一条回执和通知的重复显示，但两次写入产生不同 ID，列表不能推断用户意图。

**另存请求参数明文。** 仅需判断是否同参并恢复首份回执，不必重复保存标题、描述和目录。参数摘要用于比较，不提供加密保护。

## Consequences

保留键有持续存储成本，撤回数据库迁移会丢失防重记录。旧调用不传请求号时行为不变。网页只在当前页面内保留待重试意图，刷新后不恢复。创建与首问是不同操作，派发前失败的首问可以在原会话手动重试，已派发后不自动重复发送。本地单次交接不是服务器运行防重。

## Verification

[仓储测试](../../../../internal/application/repository/session_create_test.go)覆盖并发、冲突、跨账号和删除重试；[实时集成](../../../../internal/container/sync_test.go)验证重放不再发布创建通知。SQLite 已实测，PostgreSQL 尚未进行真实并发验收。
