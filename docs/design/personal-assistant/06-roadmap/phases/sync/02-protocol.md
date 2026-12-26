# 06.S02 同步协议设计

v1.2 · 2026-12-26 · 公共连接协议 · [总目录](../../../README.md) · [施工单](../01-multi-platform-sync.md) · [选型依据](../../../../../../.agents/notes/implemented/architecture/2026-12-18-centrifuge-resource-notifications.md) · [服务端](04-server.md) · [客户端](05-client.md)

## 账号连接

当前公共通道是 Centrifuge 的 Protobuf WebSocket，不是账号 SSE。现有单轮聊天 SSE 和 `ContinueStream` 保留。以下路径相对于部署前缀。

| 环节 | 现行约定 |
| --- | --- |
| 入口 | 顶层同源网页连接 `ws(s)://<同源服务>/api/v1/realtime/connect`，反向代理须支持 WebSocket 升级。使用 Centrifuge SDK，不直接发送业务 JSON。 |
| 身份 | SDK `setToken` 设置首帧 JWT，不能拼到 URL。`Connect.data` 可带当前租户 ID 的十进制 UTF-8 字节，不是用户 ID 或频道列表。 |
| 频道 | 服务端核实账号和令牌后分配 `account:<userID>`。指定租户时另查有效成员和 Viewer 权限，通过才分配 `account:<userID>:tenant:<tenantID>`；无权则拒绝连接。 |
| 就绪 | SDK `connected` 触发本地 `setReady(true)`；`connecting`、`disconnected` 令本轮信号失效。不是服务端另发 `ready` 业务帧。切换账号或租户时重建连接。 |
| 恢复 | 列表可在建连前按权限读取。首次连接及重连成功后再查当前页范围，处理初始化期间到达的通知。不按事件游标补收。 |

实现入口：[路由](../../../../../../internal/router/router.go)、[认证](../../../../../../internal/realtime/auth.go)、[网页连接](../../../../../../frontend/src/composables/useRealtime.ts)。

## 事件信封

Centrifuge `publication.data` 是序列化的 [weknora.realtime.v1.Event](../../../../../../proto/weknora/realtime/v1/event.proto)。`event_id` 由发布器生成，供客户端短期去重；`occurred_at` 是时间戳，不决定新旧；`payload` 是 `google.protobuf.Any`，按 `type_url` 中的完整消息名分发。未知或损坏的消息不阻塞后续投递。

列表监听的是 [weknora.common.v1.ResourceChanged](../../../../../../proto/weknora/common/v1/resource.proto)。以下是解包后的 Protobuf 文本示例，不是 WebSocket 上的文本帧，也不代表生产环境已发出该通知。

```protobuf
resource_type: "session"
resource { id: "s7" version: 2 }
action: RESOURCE_ACTION_UPDATED
changed_fields: "title"
```

| 字段 | 语义 |
| --- | --- |
| `resource_type`、`resource.id` | 共同定位原件。会话只通知当前租户内有权的本人，不发送标题、正文或内部授权信息。 |
| `resource.version` | Protobuf `int64`。正数仅在比本地版本新时触发回查；省略或 `0` 表示不比较版本、直接回查；负数无效。HTTP 会话 `version` 为十进制字符串，前端用 `BigInt` 比较。 |
| `action` | `RESOURCE_ACTION_CREATED`、`RESOURCE_ACTION_UPDATED` 或 `RESOURCE_ACTION_DELETED`。删除后拦截该 ID 的迟到回执和分页行。 |
| `changed_fields` | 可选的公开字段名，不传新旧值；为空表示完整刷新。当前会话内部信号没有此字段，列表不依赖它做局部补丁。 |

## 首个模块：本人网页会话

本地 `session.created` 等是[进程内事件](../../../04-framework/02-event.md)，不是前端监听的消息名。以下为 [S04 会话适配](04-server.md)的验收时序，回执与通知到达顺序不固定。

```mermaid
sequenceDiagram
    participant B as 浏览器 B
    participant R as 实时服务
    participant Q as 会话服务
    B->>B: 注册 useResourceSync
    B->>R: WebSocket 建连并认证
    R-->>B: SDK connected
    B->>Q: GET /api/v1/sessions?source=web&page=1&page_size=30
    Q->>R: 另一端创建提交，适配并核权（待接入）
    R-->>B: ResourceChanged，等待初始化结束
    Q-->>B: 当前可见行与总数
    B->>B: 判断 ID 和版本
    B->>Q: 必要时回查已加载页
```

[创建请求防重](06-create.md)尚待实施。`event_id`、会话 ID、创建请求号分别用于通知去重、列表合并和写入防重，不能互相替代。[修改冲突](07-list.md)比较用户编辑的字段，不以接收通知的顺序决定谁覆盖谁。

## 后续范围（未实施）

- 旧稿的 `GET /api/v1/sync/events` 和 `PUT /api/v1/sync/connections/:id/subscriptions` 不是现行路由。多空间及资源关注仍需明确登记协议：同一窗口共用观察，校验连接归属与权限，拒绝过期登记，断线后恢复仍需的范围。
- 权限失效应先隐藏旧内容、取消在途查询，再按剩余授权重查。`AccessChanged` 已有空消息定义，不代表撤权通知已接入。失权提示不得披露原件 ID。
- 1C 的[消息快照和详情流](08-messages.md)仍为提案。高频内容只走一条观察路径，不把现有列表事件当作消息正文或运行片段。故障验证见 [S10](10-recovery.md)。
