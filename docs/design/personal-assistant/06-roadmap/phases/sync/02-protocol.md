# 06.S02 同步协议设计

v1.3 · 2026-12-28 · 公共连接协议 · [总目录](../../../README.md) · [施工单](../01-multi-platform-sync.md) · [连接选型](../../../../../../.agents/notes/implemented/architecture/2026-12-18-centrifuge-resource-notifications.md) · [服务端](04-server.md) · [客户端](05-client.md)

## 账号连接

当前公共通道是 Centrifuge 的 Protobuf WebSocket，不是账号 SSE。现有单轮聊天 SSE 和 `ContinueStream` 保留。以下路径相对于部署前缀。

| 环节 | 现行约定 |
| --- | --- |
| 入口 | 顶层同源网页连接 `ws(s)://<同源服务>/api/v1/realtime/connect`，反向代理须支持 WebSocket 升级。使用 Centrifuge SDK，不直接发送业务 JSON。 |
| 身份 | SDK `setToken` 设置首帧 JWT，不能拼到 URL。`Connect.data` 可带当前租户 ID 的十进制 UTF-8 字节，不是用户 ID 或频道列表。 |
| 频道 | 服务端核实账号和令牌后分配 `account:<userID>`。指定租户时另查有效成员和 Viewer 权限，通过才分配 `account:<userID>:tenant:<tenantID>`；无权则拒绝连接。 |
| 就绪 | SDK `connected` 触发本地 `setReady(true)`；`connecting`、`disconnected` 令本轮信号失效。不是服务端另发 `ready` 业务帧。切换账号或租户时重建连接。 |
| 恢复 | 列表可在建连前按权限读取。首次连接及重连成功后重查已加载页。初始化期间暂存回查提示，立即登记有效删除。不按事件游标补收。 |

实现入口：[路由](../../../../../../internal/router/router.go)、[认证](../../../../../../internal/realtime/auth.go)、[网页连接](../../../../../../frontend/src/composables/useRealtime.ts)。

## 事件信封

Centrifuge `publication.data` 是序列化的 [weknora.realtime.v1.Event](../../../../../../proto/weknora/realtime/v1/event.proto)。`event_id` 由发布器生成，供客户端短期去重；`occurred_at` 是时间戳，不决定新旧；`payload` 是 `google.protobuf.Any`，按 `type_url` 中的完整消息名分发。未知或损坏的消息不阻塞后续投递。

本次换版保留 Go 进程内的 `Events` 和 `Event.payload` 的 `Any` 类型。前后端须按同一套 `.proto` 生成类型并同步发布，旧协议不再收发。

## 按强类型 Key 回查

业务为每个可独立回查的范围定义一种 Protobuf Key。`Event.payload = Any(Invalidation)` 提示客户端按当前权限回查，`Invalidation.target` 再用 `Any` 封装具体的 Key。客户端按 Key 的完整消息名匹配监听器，缺少 `target`、类型未知或解包失败时忽略该提示。

| 消息 | 字段与用途 |
| --- | --- |
| [weknora.sync.v1.Invalidation](../../../../../../proto/weknora/sync/v1/invalidation.proto) | `google.protobuf.Any target = 1; int64 version = 2;` 指明回查对象和版本。 |
| [weknora.session.v1.SessionInfoKey](../../../../../../proto/weknora/session/v1/session.proto) | `string session_id = 1;` 必须非空。只定位当前账号、租户下的网页会话摘要和列表排序，不含消息或运行状态。 |
| [weknora.session.v1.SessionDeleted](../../../../../../proto/weknora/session/v1/session.proto) | `SessionInfoKey key = 1; int64 version = 2;` 指明已删除的会话和删除时的版本。 |

本人租户频道可另发 [SessionRunState](../../../../../../proto/weknora/session/v1/session.proto)，携带会话 ID、本轮消息 ID、运行状态和独立的 `revision`。内部事件与外发消息共用生成的 `SessionRunStatus` 枚举，投递前拒绝 `UNSPECIFIED` 和未知编号。运行修订号与摘要的 `version` 不能混用。接入进度见 [S09](09-streaming.md)。

只有访问范围、Key 类型和键值都相同时才能比较正版本。收到 `Invalidation` 时，本地缺行或通知版本较新才回查；版本为 `0` 或省略时跳过比较，直接回查。负版本通知一律丢弃。

### 新业务接入顺序

1. 在 `proto/weknora/<模块>/v1/` 定义可独立回查的 `*Key`。复合定位用具名字段；集合要有明确的范围，不能把缺失的必填 ID 当作全量回查。根目录运行 `npm --prefix frontend run proto`，提交协议和两端生成物。
2. 在[同步服务](../../../../../../internal/application/service/sync.go)用 `Signal.On` 注册 `realtime.Handle` 返回的处理函数，见 [S04 注册示例](04-server.md)。业务回调确定接收者、核权并校验 Key 字段后，用 `return realtime.Invalidate(target, key, version)` 返回待投递的失效通知。`Invalidate` 只构造结果，不发送。`target` 指定接收者，Key 只定位数据。
3. 前端用 [useInvalidation](../../../../../../frontend/src/realtime/invalidation.ts) 注册生成的 Key Schema。`initialize(signal)` 在首次就绪和重连时校准；`invalidate(key, version, signal)` 校验业务字段并回查，写回前确认信号仍有效。参考[会话列表](../../../../../../frontend/src/composables/useWebSessionList.ts)。
4. 验证投递范围、Key 解包、版本判断及断线后旧响应的处理。新增 Key 无需修改公共失效协议或分发器。

## 首个模块：本人网页会话

[S04 会话适配](04-server.md)订阅[进程内事件](../../../04-framework/02-event.md)，只通知当前租户内仍有权的本人，不发送标题、正文或内部授权信息。

- **创建和更新。** 收到 `session.created` 或 `session.updated` 后，服务端发送 `Invalidation`，`target = Any(SessionInfoKey)`。创建和内容更新带正版本，见[通知示例](../../../05-engineering/03-api-contract.md)。HTTP 会话版本是十进制字符串，前端用 `BigInt` 比较。
- **仅排序变化。** 置顶、取消置顶和最近活跃时间变化不递增内容版本，服务端只在外发时将 `Invalidation.version` 置为 `0`。
- **删除。** 收到 `session.deleted` 后，服务端按会话单独发送 `Event.payload = Any(SessionDeleted)`。客户端核对访问范围、键和版本后立即登记有效删除，不等待初始化，防止旧分页或迟到的创建回执恢复该行。示例如下，已展开 `Any`：

```textproto
event_id: "e-18"
payload {
  [type.googleapis.com/weknora.session.v1.SessionDeleted] {
    key { session_id: "s-3" }
    version: 13
  }
}
```

以下是创建时序示例，回执与通知到达顺序不固定。

```mermaid
sequenceDiagram
    participant B as 浏览器 B
    participant R as 实时服务
    participant Q as 会话服务
    B->>B: 用 useInvalidation 监听 SessionInfoKey
    B->>R: WebSocket 建连并认证
    R-->>B: SDK connected
    B->>Q: GET /api/v1/sessions?source=web&page=1&page_size=30
    Q->>R: 另一端创建提交后触发 session.created
    R->>R: Handle 调用 sessionInfo，核权后取得 Delivery
    R-->>B: Invalidation，等待初始化结束
    Q-->>B: 当前可见行与总数
    B->>B: 判断 ID 和版本
    B->>Q: 必要时回查已加载页
```

`event_id`、会话 ID、[创建请求号](06-create.md)分别用于通知去重、列表合并和写入防重，不能互相替代。[修改冲突](07-list.md)比较用户编辑的字段，不以接收通知的顺序决定谁覆盖谁。

## 后续范围（未实施）

- 旧稿的 `GET /api/v1/sync/events` 和 `PUT /api/v1/sync/connections/:id/subscriptions` 不是现行路由。多空间及资源关注仍需明确登记协议：同一窗口共用观察，校验连接归属与权限，拒绝过期登记，断线后恢复仍需的范围。
- 权限失效应先隐藏旧内容、取消在途查询，再按剩余授权重查。`AccessChanged` 已有空消息定义，不代表撤权通知已接入。失权提示不得披露原件 ID。
- 1C 的[消息快照和详情流](08-messages.md)仍为提案。高频内容只走一条观察路径，不把现有列表事件当作消息正文或运行片段。故障验证见 [S10](10-recovery.md)。
