# 06.S02 同步协议设计

v1.0 · 状态：目标设计，待实现 · [总目录](../../../README.md) · [同步路线](../01-multi-platform-sync.md) · [现有代码](01-current.md) · [服务端订阅](04-server.md)

## 从同一份列表开始

1A 只订阅当前登录者在当前空间的普通网页会话。省略 `kind` 等价于空串。沿用 `internal/handler/session/handler.go` 的 `sessionListResponse`，新增顶层 `cursor`，保留数组和分页字段。服务端在同一读视图取行、总数和流头。初始请求不带搜索词或频道条件。后续翻页返回的游标不能直接覆盖订阅进度。

```http
GET /api/v1/sessions?source=web HTTP/1.1
Authorization: Bearer <token>

HTTP/1.1 200 OK

{"success":true,"data":[{"id":"s7","title":"","version":"1","is_pinned":false,"updated_at":"2026-12-15T08:00:00Z"}],"total":1,"page":1,"page_size":20,"cursor":"cA"}
```

示例缩写 ID、令牌和行字段。`POST /api/v1/sessions` 新增 `client_request_id`，同一主体和空间内同键同参返回原创建结果，异参返回 409，见[创建](06-create.md)。所有业务 `version` 和对外出现的 `seq` 用十进制字符串，客户端按整数比较。`schema_version` 是格式编号，用 JSON 整数。

```mermaid
sequenceDiagram
    participant C as 客户端
    participant S as 服务端
    C->>S: 查询普通网页会话
    S-->>C: 列表和 cA
    C->>S: 从 cA 订阅
    S-->>C: cB 会话更新
    C->>S: 按 ID 拉最新行
    S-->>C: 版本 2
    C->>C: 合并成功后保存 cB
    S-->>C: cC 过滤后进度
    C->>C: 前序均完成才保存 cC
```

## 在线只发引用

```http
GET /api/v1/workspace/events?cursor=cA HTTP/1.1
Accept: text/event-stream
Authorization: Bearer <token>

HTTP/1.1 200 OK
Content-Type: text/event-stream

id: cB
event: session.updated
data: {"event_id":"e2","type":"session.updated","schema_version":1,"occurred_at":"2026-12-15T08:00:05Z","subject":{"type":"session","id":"s7","version":"2"},"data":{"changed_fields":["title"]}}

id: cC
event: checkpoint
data: {}

```

`id` 是服务端签发的不透明游标，绑定登录主体、空间、流与主题范围。业务帧的 `event` 与 `type` 一致，另两种为 `session.created`、`session.deleted`。`event_id` 去重，`subject.version` 决定新旧。创建和删除的 `data` 可为 `{}`。不传标题、正文或归属。`checkpoint` 是控制帧，表示服务端已检查到该位置，隐藏项不留下对象标识。心跳注释不推进进度。

收到创建或更新后调用 `GET /api/v1/sessions/s7`，例如 `200 {"success":true,"data":{"id":"s7","title":"周末计划","version":"2"}}`。按列表口径复查可见性。版本不足则重试，未知格式重读状态。删除按版本移除。超时保留旧值；404 先隐藏并重新核对范围，不能编造删除版本。权限回收立即停流并清理旧范围缓存。

## 离线批量补收

```http
GET /api/v1/sync/changes?resource=session&since=cA&limit=100 HTTP/1.1

HTTP/1.1 200 OK

{"success":true,"data":{"cursor":"cD","upserts":[{"id":"s7","title":"周末计划","version":"2"}],"removed":[{"id":"s8","version":"4"}],"has_more":true,"next_page_token":"p1"}}
```

```http
GET /api/v1/sync/changes?resource=session&page_token=p1&limit=100 HTTP/1.1

HTTP/1.1 200 OK

{"success":true,"data":{"cursor":"cE","upserts":[],"removed":[],"has_more":false,"next_page_token":null}}
```

首请求固定上界。令牌绑定原范围、上界和本页已扫到的位置。每页只合并连续区间内同 ID 的变化，先应用整页再保存该页游标，空页也看 `has_more`。最后从 `cE` 接流。补收只推进会话主题；多主题连接保留原进度，分别补齐或从共同安全点重放。禁止用单主题结果越过项目事件。

例如数据库内的起点是 100，上界是 106。第一批扫到 103，其中 101 和 103 修改同一会话，102 属于项目。会话页只返回该会话一次，进度可以确认到 103；项目订阅仍从 100 继续。第二批若全部不可见，返回两个空数组和覆盖 106 的游标。翻页时写入的 107 由随后建立的订阅送达。即使回查已经读到 107 对应的新标题，也不能提前确认这条事件之前的其他对象。

同一时刻只允许一个恢复流程写入当前主题的进度。分页遇到网络中断时，使用原页令牌重试。若只保存了上一个成功游标，可从该处重新发起首请求，取得新的固定上界。客户端要一起保存行、删除版本和进度；本地记录不完整时重新拉列表。服务端拒绝同时提交起点和页令牌，防止两段历史拼在一起。

游标损坏返回 400，未登录 401，范围不符 403。过期在开流前返回 `HTTP 410 {"code":"cursor_expired","request_id":"r9"}`，丢弃旧分页令牌，重建列表。验证连续三帧中第二帧回查失败，即便第三帧和进度帧已到，也只能从第一帧恢复。分页期间新增的变化必须由末页之后的订阅收到。
