# 06.S02 同步协议设计

v1.1 · 2026-12-17 · 目标协议，待实现 · [总目录](../../../README.md) · [施工单](../01-multi-platform-sync.md) · [存储](03-storage.md) · [订阅服务](04-server.md) · [客户端](05-client.md)

## 一条公共连接，三个服务端范围

每个客户端实例登录后建立账号 SSE。账号变化自动送达；空间页打开时登记关注；高频资源详情按需观察。普通业务模块在本地 `on` 注册，服务端不维护模块清单。1A 只需账号连接和本人普通网页会话。以下接口以 `/api/v1` 为前缀，新增接口均为设计提案。

```http
GET /api/v1/sync/events HTTP/1.1
Authorization: Bearer <token>
Accept: text/event-stream

HTTP/1.1 200 OK
Content-Type: text/event-stream
Cache-Control: no-cache
X-Accel-Buffering: no

event: ready
data: {"connection_id":"c7"}

```

服务器从认证上下文取得账号，登记在线连接后发 `ready`。`connection_id` 仅在本次连接内有效，不能凭它取得身份或资源权限。断开释放连接与关注。心跳采用 `: ping` 注释。重连取得新连接编号。

## 首个模块：本人网页会话

```mermaid
sequenceDiagram
    participant B as 浏览器 B
    participant S as 同步服务
    participant Q as 会话服务
    B->>B: 注册本地处理函数，开启暂存
    B->>S: GET /sync/events
    S-->>B: ready
    B->>Q: GET /sessions?source=web
    Q-->>S: 另一端创建会话并提交
    S-->>B: session.created，先暂存
    Q-->>B: 返回当前可见首页
    B->>B: 安装首页，再处理暂存变化
    B->>Q: 按需读取会话摘要
    Q-->>B: 已生成标题的最新行
    B->>B: 按 ID 和版本合并一次
```

复用 `GET /sessions?source=web&page=1&page_size=30` 的分页外形。同步视图明确限定本人、有效访问范围、`kind` 为空的普通网页会话。建议增加可选 `view=mine`，供列表、计数和 `GET /sessions/:id?view=mine` 回查共用严格条件与摘要字段；旧接口原有访问行为保持。示例省略无关字段。

```json
{"success":true,"data":[{"id":"s7","title":"周末计划","version":"2","is_pinned":false,"updated_at":"2026-12-17T08:00:00Z"}],"total":1,"page":1,"page_size":30}
```

创建用稳定的 `client_request_id`，同一意图重试返回原结果，见[创建与自动标题](06-create.md)。`version` 和段内序号用十进制字符串，按整数比较。`schema_version` 是格式编号。分页参数只用于查询历史。

```text
event: session.created
data: {"event_id":"e1","type":"session.created","schema_version":1,"occurred_at":"2026-12-17T08:00:00Z","subject":{"type":"session","id":"s7","version":"1"},"data":{}}

event: session.updated
data: {"event_id":"e2","type":"session.updated","schema_version":1,"occurred_at":"2026-12-17T08:00:05Z","subject":{"type":"session","id":"s7","version":"2"},"data":{"changed_fields":["title"]}}

```

业务帧的 `event` 与 `type` 一致。`event_id` 只用于短期去重，`subject.version` 决定新旧。`session.deleted` 使用更高版本和空 `data`。轻量通知不传标题、正文或内部权限信息。客户端以查询结果为准，确认移除时保留必要的删除版本防止旧响应恢复数据。

## 空间与资源登记

共享空间接入时，客户端合并仍在使用的关注，向当前连接提交完整集合。例：正在看 `w2`、`w3`，并观察从 `w2` 打开的 `d1`。同一窗口的多个观察者共用一次登记。

```http
PUT /api/v1/sync/connections/c7/subscriptions HTTP/1.1
Authorization: Bearer <token>
Content-Type: application/json

{"revision":3,"workspaces":["w2","w3"],"resources":[{"type":"document","id":"d1","workspace_id":"w2"}]}

HTTP/1.1 200 OK
Content-Type: application/json

{"success":true,"data":{"revision":3}}
```

服务端校验连接归属、成员资格和每项资源的访问依据。整组校验后替换，成功回执表示关注已生效，再初始化新视图。空集合只释放额外关注。`revision` 由客户端在一条连接内递增，同版同参重试返回成功，旧版或同版异参返回 409。多实例部署将控制请求送到持有该连接的实例。1C 会话详情独立开流，见[消息](08-messages.md)，同一高频内容只走一条路径。

## 权限变化与异常

邀请、成员变化和授权失效通过账号范围触达，包含刚失去访问权的在线账号。可用 `event: access.changed` 配合 `data: {}` 提醒重新核对可见范围；这是控制帧，不暴露原件 ID。先停用受影响的缓存，再重查当前权限，仍有其他授权的入口独立恢复。

| 情况 | 客户端动作 |
| --- | --- |
| 401、403 | 登录失效按现有流程续期并核对账号；失权立即清理相关关注与缓存，拒绝旧响应。 |
| 登记返回 404、409 | 连接已失效则重建；关注版本冲突时以当前窗口最新集合重新登记。 |
| 资源回查 404、错误格式、暂存溢出 | 隐藏不可访问项，按权限重新初始化对应模块。查询失败不伪造删除。 |
| 断线、重启、页面恢复 | 重新核权，恢复连接与仍需关注的范围，重新获取在用模块当前数据。其他模块下次使用再加载。 |

用同一资源在两个空间共享、同一连接命中多条路径、离线期间创建又删除、撤权后旧查询返回等场景验证。详见[恢复](10-recovery.md)。
