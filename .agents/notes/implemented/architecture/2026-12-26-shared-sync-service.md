# Agent Note: 共用同步服务，按业务选择通知内容

Status: implemented

## Problem

会话侧栏依赖当前筛选、排序和分页，收到一条新会话的全文也不能直接确定它该排在哪里。其他业务可能需要直接展示授权后的完整内容。两种需求共用连接和事件生命周期，但不能强制使用同一种业务载荷。

## Decision

一个 [syncService](../../../../internal/application/service/sync.go) 通过既有 `registerEvents` 接入。首个模块是[网页会话列表](../../proposed/feature/2026-12-15-web-session-discovery.md)。初版经 `RegisterResourceObserver` 复用成员复查和资源投递，注册及发布方式现由[强类型订阅与通用转发](2026-12-27-typed-sync-and-generic-publish.md)替代。单一服务和[业务信号](2026-12-24-typed-session-signals.md)不引入网络对象的约束不变。

后续确需全量或增量时，在同一服务注册对应强类型回调，按接收者授权裁剪成专用 Protobuf 消息。回调交给[统一投递入口](2026-12-28-realtime-handle.md)执行。不能直接序列化内部事件，也不能假定发布器会替调用方核权。本次没有新增此类消息协议或接收端。

## Alternatives considered

**按模块各建同步服务。** 重复装配生命周期和投递依赖。**预先建立策略接口和注册中心。** 现有强类型信号已经可以分别接入，新增框架没有实际调用需求。**统一推送实体。** 无法替代服务端的列表权限、排序和分页，也可能暴露内部字段。

## Consequences

同步服务不持有请求状态或会话仓储，写入方不依赖通信层。置顶与活跃时间用零版本提示回查，避免同版本被忽略。删除按批核实来源和授权，按行投递；处理器耗时计入提交后的等待，通知失败不回滚写入。

## Verification

[集成测试](../../../../internal/container/sync_test.go)通过生产注册函数和真实 WebSocket 验证会话变更。使用测试身份和成员服务，未替代双浏览器验收。
