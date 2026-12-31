# 05.04 多平台客户端架构

v1.0 · L2 目标设计 · [总目录](../README.md) · [客户端同步](../06-roadmap/phases/sync/05-client.md) · [设备联动](../06-roadmap/phases/sync/11-platforms.md)

## 一次更新，不同呈现

电脑在显示会话侧栏，手机正在打开一张审批卡。两端所见内容不同，但操作的是同一次任务。浏览器页面没有挂载时，业务进度仍由服务器维护。

```mermaid
flowchart TB
    A[服务地址与认证上下文] --> B[统一请求和订阅]
    B --> C[按事件 ID 去重、按消息类型分发]
    C --> D[会话、消息和运行状态]
    C --> E[收件、任务和通知状态]
    D & E --> F[按权限生成页面视图]
    F --> G[网页与桌面侧栏]
    F --> H[手机与通知卡]
    L[设备本地状态] --> G & H
```

| 数据 | 生命周期 |
| --- | --- |
| 账号连接 | 网页 `useRealtime` 持有同源 Centrifuge WebSocket `/api/v1/realtime/connect`，仅接收账号和当前租户频道。切换账号或租户时停用旧连接，作废旧请求。 |
| 共享空间与资源（目标） | 客户端汇总已打开的空间和按需观察的资源，模块只在本地监听。当前没有关注集登记接口。 |
| 会话详情 SSE（1C 提案） | 打开会话时独立连接 `GET /api/v1/sessions/:id/events`，等该流 `ready` 后查 `GET /api/v1/sessions/:id/snapshot`。多个组件共享；最后一个观察者离开释放订阅，保留服务端运行。 |
| 会话列表 | 按 ID 归并，正版本判新旧，记录已删除 ID 以拦截迟到的回执和旧分页。已载入分页只是视图窗口。 |
| 设备状态 | 输入草稿、滚动、上传中的本地路径、麦克风许可只在设备上保存。 |

## 现有 Vue 接入顺序

1. `useWebSessionList` 用 `useInvalidation` 监听 `SessionInfoKey`，登录后即可查列表。首次连接和重连收到 `connected` 后重查已加载页，校准排序和总数，再处理初始化期间收到的回查提示。
2. `dispatcher.ts` 解码 Protobuf `Event`，按 `event_id` 去重，解包 `Any` 并按消息全名分发。侧栏按 `Invalidation` 的版本决定是否回查，远端创建不触发跳转。列表直接监听 `SessionDeleted`，立即登记有效删除。服务端接入见 [S04](../06-roadmap/phases/sync/04-server.md)。
3. `usePageRecovery` 合并网页唤醒。列表和当前会话各自按 [S10](../06-roadmap/phases/sync/10-recovery.md) 核对，`frontend/src/api/chat/streame.ts` 处理单轮 SSE。后续联网桌面代理需支持账号 WebSocket 升级和单轮 SSE 逐段转发；独立 Lite 与联网模式分开存储。

后续目标：回到前台和定期校准时重查当前视图，点击通知时重取详情。1C 只拼接同一消息、同一段的连续片段，跳号时重取快照。

检查：A 在原会话持续输入，B 创建并置顶另一会话，A 保持草稿和滚动位置；随后 A 切换空间，旧列表请求再返回也不改变当前侧栏。
