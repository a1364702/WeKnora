# 06.S08 消息内容同步

v1.1 · 1C 目标设计，待实现 · [总目录](../../../README.md) · [同步路线](../01-multi-platform-sync.md) · [协议](02-protocol.md) · [客户端](05-client.md) · [流式运行](09-streaming.md)

`messages.source_platform` 已有模型和迁移，尚未确认各发送入口完整写入。当前网页用[消息历史和单轮续流恢复](10-recovery.md)。下文的详情流、快照和运行接口均为 1C 提案，独立于 [S02 账号 WebSocket](02-protocol.md)。

## 打开会话先观察，再取当前消息

1A、1B 的账号连接只通知会话引用。1C 在 `internal/router/routes_chat.go` 的 `RegisterSessionRoutes` 下增加 `GET /:id/snapshot`、`GET /:id/events` 和 `POST /:session_id/runs`。沿用对应 HTTP 方法现有的 Gin 参数名。读接口检查 Viewer、有效成员资格和本人普通网页会话归属。发送另查写入权限、智能体及附件使用权。消息 ID 必须属于本会话。

`SessionSnapshot` 返回一页 `messages`、更早一页的 `next_page_token`、`active_run`、`segments`、`tools` 和 `prompts`。后四项用来恢复未结束的回复，片段含段内末序号。以下示例省略时间和附件字段。

```http
GET /api/v1/sessions/s7/snapshot?limit=30 HTTP/1.1
Authorization: Bearer <token>

HTTP/1.1 200 OK
Content-Type: application/json

{"success":true,"data":{"messages":[{"id":"u1","role":"user","content":"周末去哪","version":"1","is_completed":true},{"id":"a1","role":"assistant","content":"","version":"1","is_completed":false}],"next_page_token":null,"active_run":{"id":"r1","assistant_message_id":"a1","status":"queued"},"segments":[],"tools":[],"prompts":[]}}
```

在 `internal/types/message.go` 的 `Message` 上增加业务版本，旧行从 1 开始。对外 `MessageView` 保留上例字段及 `session_id,created_at`，关联本轮的 `run_id,client_request_id`。版本转十进制字符串。附件返回可见引用，下载单独鉴权。快照、历史页和事件共用这套字段筛选。

```mermaid
sequenceDiagram
    participant A as 发送页
    participant S as 会话服务
    participant B as 观察页
    B->>S: GET /sessions/s7/events
    S-->>B: ready
    B->>S: 查询 s7 快照
    A->>S: 提交请求 k1
    S->>S: 同事务提交两条消息和运行
    S-->>B: 暂存 u1 和 a1 的创建通知
    S-->>B: 返回快照，按消息 ID 合并
    S-->>A: HTTP 回执关联原消息
    S-->>B: 更新 a1 最终正文
```

## 按写入、读取、合并的顺序接入

1. `internal/handler/session/qa.go` 的 `persistTurnMessages` 目前分开创建用户行和助手行。移到会话服务同一事务，和[运行](09-streaming.md)一起提交。成功后按用户、助手顺序发送两帧 `message.created`。详情提案中 `subject` 指向消息和版本，`data.message` 带当前可见的完整行；账号通道的 `Invalidation` 只带回查目标和版本。
2. 在 `internal/application/repository/message.go` 复用 `ListMessagesBySessionBeforeCursor` 的查询条件。用同一读事务查消息、产物和会话进度，按 `created_at DESC,id DESC` 取最近 30 条，反转后返回。页令牌仅用于历史翻页，绑定主体、访问范围、会话和最早一行的时间与 ID。
3. `frontend/src/views/chat/index.vue` 在详情流 `ready` 后查询快照，暂存查询期间的变化。待发送行按会话和请求键匹配正式用户行，回执只补 ID 对应关系。`messagesList` 按消息 ID 合并，更高版本整行替换，最终全文覆盖临时片段。翻页前记住首个可见 ID 和偏移，插入后恢复。
4. 单删、清空和回退在事务内更新受影响行的版本，提交后发布 `message.updated`，用更高版本及 `data.removed=true` 表示移除，不附正文。收到后清掉对应片段并记删除版本。重连后重读当前快照，旧页失效。会话整体删除走[列表变更](07-list.md)。

## 完成条件

在观察就绪和快照返回之间发送首问，交换回执和事件的到达顺序，再重复投递。两端各有一问一答。让两条同刻消息分居两页，上翻无遗漏；清空后放行旧页，正文不再出现。换账号请求快照和事件，两处都读不到原内容。
