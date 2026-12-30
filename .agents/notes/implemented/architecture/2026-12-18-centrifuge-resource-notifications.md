# Agent Note: 账号连接用 Centrifuge 传递可扩展的资源通知

Status: implemented

## Problem

一次聊天请求结束后，其他页面仍需发现资源变化。不同模块需要独立接入，且接收资源编号本身也有权限要求。

## Decision

`1e0af7a`、`0a4dd82` 建立的[公共协议](../../../../docs/design/personal-assistant/06-roadmap/phases/sync/02-protocol.md)使用 Centrifuge WebSocket，服务端根据已验证账号和可选租户分配频道。[发布器](../../../../internal/realtime/publisher.go)把 Protobuf 消息装入 `Event.payload`，列表用[强类型 Key 失效通知](2026-12-28-typed-key-invalidation.md)提示[回查当前状态](2026-12-17-online-state-refresh.md)。接收者按完整消息名在本地注册，不为每个组件另开连接。

## Alternatives considered

**独立实现账号 SSE 和 JSON 事件信封。** 原设计需要自行约定连接就绪、事件类型和编码。现行方案复用 SDK 的连接生命周期和两端生成类型。替代范围只限公共账号连接，不包括单轮回答 SSE，也不预先决定详情流传输。

## Consequences

代理须支持升级，客户端和服务端共享消息定义。频道不能代替资源核权；[进程内信号](2026-12-24-typed-session-signals.md)不能直接外发。进程内节点不保证跨实例投递，通道测试也不能证明[真实会话已接通](../../proposed/feature/2026-12-15-web-session-discovery.md)。
