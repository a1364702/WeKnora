# 06.S08 消息内容同步

v1.0 · 状态：1C 目标设计，待实现 · [总目录](../../../README.md) · [同步路线](../01-multi-platform-sync.md) · [协议](02-protocol.md) · [客户端](05-client.md) · [流式运行](09-streaming.md)

## 打开会话先取哪几条消息

1A 的创建与标题、1B 的列表变化都只通知会话引用。1C 在 `internal/router/routes_chat.go` 的 `RegisterSessionRoutes` 下增加 `GET /:id/snapshot`、`GET /:id/events` 和 `POST /:session_id/runs`。沿用各 HTTP 方法现有的 Gin 参数名。读接口检查 Viewer、当前成员资格和本人普通网页会话归属。发送另查写入权限、智能体及附件使用权，不能凭消息 ID 读取另一会话。

建议 `SessionSnapshot` 返回一页 `messages`、更早一页的 `next_page_token`、`active_run`、`segments`、`tools` 和 `prompts`。后四项用来恢复未结束的回复。顶层 `cursor` 只到这些数据共同覆盖的位置。以下示例省略时间和附件字段。

```http
GET /api/v1/sessions/s7/snapshot?limit=30 HTTP/1.1

HTTP/1.1 200 OK

{"success":true,"cursor":"mA","data":{"messages":[{"id":"u1","role":"user","content":"周末去哪","version":"1","is_completed":true},{"id":"a1","role":"assistant","content":"","version":"1","is_completed":false}],"next_page_token":null,"active_run":{"id":"r1","assistant_message_id":"a1","status":"queued"},"segments":[],"tools":[],"prompts":[]}}
```

在 `internal/types/message.go` 的 `Message` 上增加业务版本，旧行从 1 开始。对外 `MessageView` 保留上例字段及 `session_id,created_at`，关联本轮的 `run_id,client_request_id`。版本转十进制字符串。附件返回可见引用，下载单独鉴权。快照、历史页和事件共用这套字段筛选，空间流不传正文。

```mermaid
sequenceDiagram
    participant A as 发送页
    participant S as 会话服务
    participant B as 观察页
    B->>S: 取 s7 快照
    S-->>B: 历史和 m0
    A->>S: 提交请求 k1
    S->>S: 同事务写两条消息、运行和事件
    B->>S: 从 m0 订阅 s7
    S-->>B: 补发 u1 和 a1
    S-->>A: 会话流先到 u1 和 a1
    S-->>A: HTTP 回执关联原消息
    S-->>B: 更新 a1 最终正文
```

## 按写入、读取、合并的顺序接入

1. `internal/handler/session/qa.go` 的 `persistTurnMessages` 目前分开创建用户行和助手行。将两次写入移到会话服务的同一事务，和[运行](09-streaming.md)一起提交。按用户、助手顺序追加两帧 `message.created`，失败全部撤销。沿用[事件信封](02-protocol.md)，`subject` 指向消息和版本，`data.message` 带当前可见的完整行。
2. 在 `internal/application/repository/message.go` 复用 `ListMessagesBySessionBeforeCursor` 的查询条件。用同一读事务查消息、产物和会话进度，按 `created_at DESC,id DESC` 取最近 30 条，反转后返回。页令牌绑定主体、空间、会话和最早一行的时间与 ID。向上翻页传 `page_token`，不改实时游标。
3. `frontend/src/views/chat/index.vue` 先安装快照，再订阅 `GET /api/v1/sessions/s7/events?cursor=mA`。本地待发送行按会话和请求键匹配正式用户行，命中后原位替换。回执只补 ID 对应关系。`messagesList` 按消息 ID 合并，`message.updated` 的更高版本整行替换，最终全文覆盖临时片段。翻页前记住首个可见 ID 和偏移，插入后恢复。
4. 单删、清空和回退在事务内为受影响行追加 `message.updated`，用更高版本及 `data.removed=true` 表示移除，不附正文。收到后清掉对应片段并记删除版本。回放前复查可见性，已删正文不再下发。会话整体删除走[列表变更](07-list.md)。

## 完成条件

在查询和订阅之间发送首问，交换回执和事件的到达顺序，再重复投递。两端各有一问一答。让两条同刻消息分居两页，上翻无遗漏；清空后放行旧页，正文不再出现。换账号请求快照和事件，两处都读不到原内容。
