# Agent Note: 用业务 Key 定位需要回查的数据

Status: implemented

## Problem

网页会话的创建和修改都需要校准列表。单一字符串 ID 难以表达复合定位，两端手写类别名也容易不一致。删除还要阻止已发出的分页请求和创建回执恢复同一行。

## Decision

保留[公共连接](2026-12-18-centrifuge-resource-notifications.md)和[强类型内部订阅](2026-12-27-typed-sync-and-generic-publish.md)，仅替换两者之间的网络通知约定。每个可独立回查的范围用 Protobuf Key 定位。[同步服务](../../../../internal/application/service/sync_session.go)核权后发送 `Invalidation`，`target` 携带 `Any(SessionInfoKey)`。创建和改名带提交版本，排序变化带零版本。已确认的删除用 `SessionDeleted` 传同一类 Key 和删除版本，客户端立即拦截旧结果。

## Alternatives considered

沿用 `ResourceChanged` 的字符串类别和动作会要求两端另行约定定位字段。只发回查提示则无法从某一页缺行判定会话已经删除。业务独立定义定位键，让生成器维护字段和类型名称。

## Consequences

按 [S02](../../../../docs/design/personal-assistant/06-roadmap/phases/sync/02-protocol.md) 同步更新服务端和客户端。外层 `Any` 分发消息，内层 `Any` 匹配 Key，需要分别解包；业务仍需校验具体字段。版本只在同一授权范围和同一键下比较。内部信号、HTTP 查询与单轮回答流保持原有职责。

## Verification

[服务端集成](../../../../internal/container/sync_test.go)覆盖写入、授权、投递和两层解包。[前端监听](../../../../frontend/src/realtime/invalidation.test.ts)与[列表用例](../../../../frontend/src/composables/useWebSessionList.test.ts)覆盖未知和损坏的 Key、初始化、重连、版本与迟到的删除回声。双浏览器换版后的实际联动仍待验证。
