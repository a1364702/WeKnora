# 06.S04 服务端事件与订阅

v1.3 · 2026-12-27 · 网页会话已接入 · [总目录](../../../README.md) · [同步框架](../../../04-framework/03-sync.md) · [协议](02-protocol.md) · [存储](03-storage.md) · [客户端](05-client.md)

## 公共服务接入

`internal/router/router.go` 把 `/api/v1/realtime/connect` 交给 Centrifuge WebSocket 处理器。[节点](../../../../../../internal/realtime/node.go)在进程内运行，现有单轮 `ContinueStream` 独立保留。

| 职责 | 输入与结果 |
| --- | --- |
| `auth.go` | 在 `onConnecting` 校验协议、令牌、账号和可选的当前租户。刷新时复查账号与令牌，不等同于逐资源核权。 |
| `syncService` | 业务回调核权、确定接收者并裁剪消息，返回 `([]realtime.Delivery, error)`。每条 `Delivery` 包含投递目标 `Target` 和 Protobuf 消息 `Message`。 |
| [handle.go](../../../../../../internal/realtime/handle.go) | `realtime.Handle` 将业务回调适配为 `Signal.On` 接受的处理函数。核权和整批发布共用一个超时为两秒的上下文。 |
| [publisher.go](../../../../../../internal/realtime/publisher.go) | `Publisher.Publish(ctx, target, message)` 每次只把一条消息封入 `Event.payload`，发布到指定频道，不代替业务核权。 |

业务回调返回错误时，`Handle` 不发送任何消息，即使回调同时返回了部分结果。单条发布失败时，继续发送后续消息，最后汇总返回错误。上下文取消或超时后停止发送剩余消息。

## 1A 接入：本人普通网页会话

`registerRealtime` 在 `bindEvents` 之前提供节点、发布器与[统一同步服务](../../../../../../internal/application/service/sync.go)。`registerEvents` 沿用内部的 `Signal.On`，创建和更新共用一个处理函数，删除按批处理。清空消息不触发会话删除通知。

```go
info := realtime.Handle(s.publisher, s.sessionInfo)
deleted := realtime.Handle(s.publisher, s.sessionsDeleted)
runState := realtime.Handle(s.publisher, s.sessionRunStatusUpdate)

s.events.Session.Created.On(info)
s.events.Session.Updated.On(info)
s.events.Session.Deleted.On(deleted)
s.events.Session.RunStatusChanged.On(runState)
```

1. [写入方](../../../../../../internal/application/service/session_events.go)根据会话记录构造 `SessionScope`（会话 ID、租户、实际所有者和来源）。摘要和运行事件通过 `authorizeSession` 共用这份范围核权。更新、删除和 `NotifyRunStatusChanged` 还会复查历史 IM 映射。来源不明或查询失败时不推送，不阻止内部清理。
2. [会话策略](../../../../../../internal/application/service/sync_session.go)只保留同一租户、同一所有者的普通网页会话。遇到空会话 ID 或负版本时，若同批还有有效行，记录一次警告并跳过坏行；否则返回错误。对有有效行的批次，只复查一次实际所有者的租户成员资格和 Viewer 权限。无权或查询失败时整批不投递，核权通过后只投递到本人租户频道。
3. `sessionInfo` 用 `realtime.Invalidate(target, key, version)` 构造失效通知，将 `SessionInfoKey` 封入 `Invalidation.target`。置顶和活跃时间变化仅在外发时将版本置零。`sessionsDeleted` 为每条有效记录生成 `SessionDeleted` 消息，直接构造 `realtime.Delivery{Target: target, Message: message}`，按批返回。
4. [接入测试](../../../../../../internal/container/sync_test.go)复用生产注册函数和 `bindEvents`。其他业务的全量或增量载荷约束见[同步决策](../../../../../../.agents/notes/implemented/architecture/2026-12-26-shared-sync-service.md)。

## 共享路由目标（未实施）

```mermaid
flowchart TD
    A[原件提交成功] --> B[发布一次资源变化]
    B --> C[所有账号与直接授权]
    B --> D[关联空间中的关注者]
    B --> E[资源观察者]
    C & D & E --> F[合并候选连接]
    F --> G{当前路径允许接收吗}
    G -->|允许| H[裁剪后发送，回查仍核权]
    G -->|拒绝或无法核实| I[跳过受保护数据]
```

## 三个目标路由例子

1. 本人会话：`session.created` 和 `session.updated` 来自实际提交的普通网页会话。核对会话本人归属和现有租户隔离，按账号投递。侧栏收起时客户端仍可收到。其他账号或无关访问范围不能拿到私有编号。
2. 共享原件：小陈经研发空间修改小林的文档。以文档 ID 查原件的所有账号和有效共享关系，覆盖其他获权空间。多个入口命中同一连接只发一次轻量提示，正文由对应视图按自己的授权另取。固定版本的授权不会跟随原件升级。
3. 权限变化：对比变更前后的受影响账号，立即使失效路径停止服务。通过账号连接通知重查权限，包含未打开空间及刚失权的账号。失效提示不附敏感内容。仍有独立授权的路径继续有效。删除前保留必要的可见范围，无法安全发送编号时只提示刷新。

## 连接和故障

连接生命周期和心跳由 Centrifuge 管理。后续关注更新需要确认本次登录和连接归属，校验成功后再替换。撤权期间排队的帧需重新核权，慢端不能无限占用队列。等待期间不占用数据库连接。

当前节点未配置跨实例 Broker。多实例部署需另行验证分发和连接归属，不能假设配置了业务 Redis 就能跨节点推送。分发异常时应让受影响的连接重新初始化；服务端重启后业务查询仍能读到已提交结果。

验证提交失败、跨实例发送失败、同一连接多路径命中、授权刚撤销、慢端和实例重启。记录在线数、发送延迟、关闭原因和重新初始化结果，日志避开令牌、私人标题及正文。
