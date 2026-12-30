# Agent Note: 同步回调返回已核权的通知，由 Handle 统一投递

Status: implemented

## Problem

会话摘要和批量删除共用一个发送循环，业务的接收范围、消息类型与发送错误处理混在一起，阅读时要跟踪删除标记和授权状态。

## Decision

沿用[统一同步服务](2026-12-26-shared-sync-service.md)与[强类型信号](2026-12-27-typed-sync-and-generic-publish.md)。在 `Signal.On` 注册处用 [realtime.Handle](../../../../internal/realtime/handle.go) 适配业务函数。业务只返回已核权的目标与消息，框架负责两秒上下文和逐条投递。接入约定见 [S04](../../../../docs/design/personal-assistant/06-roadmap/phases/sync/04-server.md)。

## Alternatives considered

在 `Signal` 增加同步方法会让内部事件层依赖投递约定；扫描标签仍要另行关联事件与业务函数。现有 `On` 已经能在编译期检查两者的载荷类型。

## Consequences

业务核权出错时整批停止。单条发布失败时继续发送并汇总错误，超时后停止后续投递。混合删除批次在业务层跳过并记录无效行，保留其他有效通知。已提交的写入不受通知失败影响。

## Verification

[发布器用例](../../../../internal/realtime/publisher_test.go)检查业务返回错误、取消、单条失败与后续送达。[容器集成用例](../../../../internal/container/sync_test.go)核对账号和租户隔离、删除顺序及每批只复查一次成员权限。
