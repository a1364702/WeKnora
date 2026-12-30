# Agent Note: 业务直接订阅强类型信号，发布器只转发协议消息

Status: implemented

## Problem

通用观察者取出信号的字符串名称再断言载荷，重复了 `Signal` 的工作，还假定每个模块都有增删改三种动作、向同一种接收者投递资源引用。旧全局总线与容器总线不是同一实例。

## Decision

保留[统一同步服务](2026-12-26-shared-sync-service.md)，用 `Signal.On` 替代 `ResourceSource`、观察者和按动作命名的发布方法。应用服务显式选择订阅、核权、投递内容；[统一投递入口](2026-12-28-realtime-handle.md)将回调结果交给[发布器](../../../../internal/realtime/publisher.go)封装并发送。网页会话的外发格式见[强类型 Key 失效通知](2026-12-28-typed-key-invalidation.md)，只有同步回调将 `OrderOnly` 翻译成零版本。保留主干的全局入口、异步总线、中间件、既有事件与聊天适配器，应用同步只使用容器绑定的信号，不重复监听全局或单轮事件。

## Alternatives considered

**保留增删改适配以减少回调。** 要求所有模块使用同一种载荷，且不能从类型上发现事件接错。**所有事件无条件透传。** 会跳过接收者和字段可见性判断，内部事件不等于网络契约。

**按当前生产引用数删除原始总线能力。** 同步只替代本分支的资源观察者，并未替代通用异步分发、适配器或其他业务扩展点。没有引用不足以证明可以移除这些已验证的能力和原测试。

## Consequences

无需为新业务修改通信层。移除仓内未接入的 `weknora.session.v1` 三个旧消息定义和双端生成物；使用这些生成类型的仓外源码须切换到[现行协议](../../../../docs/design/personal-assistant/06-roadmap/phases/sync/02-protocol.md)。没有新增消息全文协议，也不承诺跨节点投递。删除回执按[提交范围](../bug-fix/2026-12-27-committed-deletion-cleanup.md)核权，不跨批复用权限。
