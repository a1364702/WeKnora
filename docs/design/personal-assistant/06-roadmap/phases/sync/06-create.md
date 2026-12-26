# 06.S06 会话创建与自动标题

v1.1 · 2026-12-26 · 1A 部分实现 · [总目录](../../../README.md) · [同步路线](../01-multi-platform-sync.md) · [存储](03-storage.md) · [服务端订阅](04-server.md) · [列表变更](07-list.md)

当前 `CreateSession` 成功后发出 `session.created` 内部信号，创建端按服务端回执更新本地列表。相同 ID 合并不等于服务端重试防重。以下请求号、回执表和跨端投递均为待完成的目标，不是当前接口保证。

## 一次创建只占一行（防重提案）

`frontend/src/views/creatChat/creatChat.vue` 的 `createNewSession` 在用户第一次提交时生成 `client_request_id`，随这次待创建操作保存。超时重发沿用原键，新建另一段对话才换键。更新 `frontend/src/api/chat/index.ts` 和 `internal/handler/session/types.go` 的 `CreateSessionRequest`。旧调用省略该字段仍走原创建流程，不保证跨请求去重。

```http
POST /api/v1/sessions HTTP/1.1
Authorization: Bearer <token>
Content-Type: application/json

{"client_request_id":"a82bb63b-1dac-42ab-a185-17921c4a9c14","kind":"","title":"","description":""}

HTTP/1.1 201 Created

{"success":true,"data":{"id":"s7","title":"","version":"1","created_at":"2026-12-15T08:00:00Z","updated_at":"2026-12-15T08:00:00Z"}}
```

`internal/handler/session/handler.go` 继续校验 `kind`、目录白名单和描述。用登录上下文确定当前空间与 `SessionOwnerIDFromContext`，沿用服务层 `StampSessionOwnerSource`。仅普通网页、明确归属且符合列表规则的会话进入这条流。助手、委派、维护、嵌入和 IM 创建不发网页事件。

```mermaid
sequenceDiagram
    participant A as 创建端
    participant G as 会话服务
    participant D as 数据库
    participant B as 另一端
    A->>G: POST 带稳定请求键
    G->>D: 同事务写请求回执、会话和版本
    D-->>G: 提交成功
    G-->>A: 201 和版本 1
    G-->>B: ResourceChanged，session / CREATED
    B->>G: 回查列表并按 ID 合并
    A->>G: 发首问
    G->>D: 标题仍可自动填写时才写入
    D-->>G: 成功变更后提交
    G-->>B: ResourceChanged，session / UPDATED
```

## 让重发拿到原结果

在两套迁移增加 `session_create_requests`，唯一键 `(tenant_id,user_id,client_request_id)`，存 `request_params,session_id,created_at`，按 `session_id` 建索引。`request_params` 仅存规范化后的 `kind,title,description,project_dir`，缺省值补齐后逐项比较。结合初始时间和 ID 重建创建回执，保留请求键直到会话清理策略允许释放。删除后保留防重标记并清除敏感内容，旧键不得复建会话。

1. 在 `internal/application/repository/session.go` 复用 `Create` 的事务和 `lockLiveWebUser`。按唯一键占位，使用 `ON CONFLICT DO NOTHING`。冲突时读取已提交记录，先核对当前权限。已删除返回 404，同参返回原 201，不再触发首问；异参返回 `409 {"code":"idempotency_conflict","request_id":"r2"}`。处理器须在通用 500 分支前识别冲突。
2. 首次占位成功后插入版本 1 的会话，将生成的 ID 和创建时间回填到请求记录。事务失败撤销占位，成功后发布 `session.created`，通知可能早于 HTTP 回包。创建端只在首次取得该操作的成功回执时执行 `navigateToSession`，另一端只更新侧栏。

创建和首问分别确认。`creatChat.vue` 在收到创建回执后把待发送内容关联正式会话 ID。聊天页确认首问被受理后才清理输入。明确未发送时在原会话中重试；结果未知先核对消息，保留输入供用户确认。1C 接入[运行请求号](09-streaming.md)后，按同一轮请求查询结果。

## 自动标题不能盖掉手动标题

`GenerateTitle` 在事务外调用模型。[SetGeneratedTitle](../../../../../../internal/application/repository/session.go) 按租户、会话和实际所有者条件更新，要求未删除、标题为空且 `title_manual = false`。写入成功才递增版本并发布 `session.updated`。未命中时不把候选标题发送到原单轮流。手动修改标题会设置 `title_manual`，只改描述不会。

例如模型开始时版本为 1，用户先置顶，内容版本仍为 1。自动命名成功后保留置顶并变为版本 2。若用户先改名为「周六出行」，迟到的模型结果不会再占一个版本。两次生成同时完成时由数据库条件决定哪次生效。

验证双击、提交后断网重发和两次生成竞争。让 B 先收到版本 2，再送达版本 1，侧栏只保留一个新标题。模型运行中手动改名或删除，确认迟到结果不覆盖、不复活，B 的当前路由和草稿不变。
