# 04.02 业务事件机制

v1.2 · 2026-12-26 · 进程内机制已接入，可靠任务示例为目标 · [总目录](../README.md) · [状态同步](03-sync.md) · [触发器与规则](06-trigger.md)

## 当前实现：会话与消息建议

1. [事件目录](../../../../internal/event/event.go)由 `NewEvents` 绑定同一个 `EventBus`。[Signal](../../../../internal/event/signal.go) 通过 `wk_event` 标签确定事件名，`On` 校验载荷类型。单轮回答流与这里的应用级会话事件用途不同。
2. [会话事件](../../../../internal/event/session.go)有 `session.created`、`session.updated`、`session.deleted`、`session.message_cleared`。载荷 `SessionEventData` 只有 `SessionID`、`TenantID`、`OwnerID`。所有者来自实际记录，不用代为操作的身份替代。
3. [容器](../../../../internal/container/events.go)收集构造函数直接依赖 `event.Events` 的服务，在后台任务和 HTTP 入口启动前调用 `bindEvents`。由 [service.RegisterEvents](../../../../internal/application/service/events.go) 调用服务的 `registerEvents`。例如[消息建议服务](../../../../internal/application/service/message_suggestion_events.go)订阅删除和清空消息，不再由会话或消息服务直接调用建议仓储。
4. [EmitAfterCommit](../../../../internal/event/resource.go) 不会替调用方等待数据库提交。写入方须在提交成功后调用；无订阅者时直接返回，有订阅者时等待处理，失败记日志，不回滚已提交数据。进程退出后没有事件重放保证。

内部信号不是网络消息。通知客户端还需要单独的订阅者确定资源类型、可见性和版本，再交给实时发布器。当前缺口及删除事件的约束见 [S04](../06-roadmap/phases/sync/04-server.md)。

## 目标示例：一次保存有两种后果

小林分享一篇文章，电脑要及时显示新条目，后台要把文章解析成可搜索的内容。电脑离线时，下次打开收件箱直接查询最新列表。解析服务即使中途重启，仍要找到待处理工作。

```mermaid
sequenceDiagram
    participant S as 收件服务
    participant D as 数据库
    participant C as 在线客户端
    participant P as 解析服务
    S->>D: 同事务保存原件引用、条目版本和解析任务
    D-->>S: 提交成功
    S-->>C: 经同步框架发布 capture.created 引用
    P->>D: 领取尚未完成的任务
    P->>D: 核权后保存解析结果和处理状态
    P-->>C: 提交后通知相关在线端更新
```

## 发布与分工

用户、AI 和自动化修改同一资源时应共用写入口。业务记录保留必要的操作者与授权依据。在线通知按[协议](../06-roadmap/phases/sync/02-protocol.md)裁剪，连续变化可以合并成一次资源重查。实时发布时生成的 `event_id` 仅用于投递去重，不能替代业务操作的幂等键。

## 必须完成的业务工作

需要解析、投递或触发自动化时，在业务事务内可靠登记任务或必要的业务事实，保留来源事件 ID、规则和原件版本。例：`capture.created` 对应 `c7@2`，处理器按用途和来源版本去重。指定版本已清除就记来源失效。处理前与结果写入前都复查权限，防止删除后重建数据。

处理器只有在结果提交或后续任务可靠登记后才确认完成。服务重启可继续领取未完成项。业务历史、任务进度、审计和通知各有保留期限，详见[存储](10-storage.md)。

## 检查

提交后、通知前停掉服务。重启后收件箱能查到条目，解析任务只产出一份结果。再让事务失败，确认既无条目也无解析任务或在线通知。撤销一个空间的权限时，其他获权者仍能查询同一原件。
