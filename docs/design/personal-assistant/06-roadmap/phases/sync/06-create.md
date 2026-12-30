# 06.S06 会话创建与自动标题

v1.2 · 2026-12-27 · 1A 创建防重已接入，双端待验收 · [总目录](../../../README.md) · [同步路线](../01-multi-platform-sync.md) · [存储](03-storage.md) · [服务端订阅](04-server.md) · [列表变更](07-list.md)

普通网页会话按请求号防止重复写入，首次提交后才发 `session.created`。创建端根据回执更新本地侧栏，[同步服务](04-server.md)通知有权的在线端。重放不会重新广播。

## 一次创建只占一行

[网页创建入口](../../../../../../frontend/src/composables/useWebSessionCreate.ts)为新对话及共享智能体入口的每次创建意图分配 `client_request_id`，同页同一意图超时重发沿用原 UUID，重复点击合并。明确新建、切换身份或路由会作废旧意图；页面刷新不恢复该键。助手、非网页或代为操作的调用不支持此字段，省略时仍走原创建流程，不保证跨请求去重。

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
    G-->>B: Invalidation，SessionInfoKey 指向 s7，版本 1
    B->>G: 回查列表并按 ID 合并
    A->>G: 发首问
    G->>D: 标题仍可自动填写时才写入
    D-->>G: 成功变更后提交
    G-->>B: Invalidation，同一 SessionInfoKey，版本 2
```

## 让重发拿到原结果

[回执仓储](../../../../../../internal/application/repository/session_create.go)以 `(tenant_id,user_id,client_request_id)` 唯一定位请求，保存规范化的 `kind,title,description,project_dir` 固定顺序 JSON 的 SHA-256 摘要、会话 ID 和创建时间。软删除或硬删除会话后，触发器只保留请求键，旧键不得复建会话。

1. `CreateOnce` 使用 `ON CONFLICT DO NOTHING` 占位并复用 `lockLiveWebUser`。重试先核对权限。已删除或不可见返回 404；同参返回最初的 201 和版本 1，而不是后续编辑后的状态；异参返回 `409 {"code":"idempotency_conflict","request_id":"r2"}`。格式或适用范围错误返回 400。
2. 首次插入版本 1 的会话，将 ID 和创建时间回填到请求记录。事务失败撤销占位。通知与 HTTP 回包顺序不固定，首问只由创建页交给指定会话；另一端只更新侧栏。

创建失败保留输入。创建成功后，本地首问交接与正式会话 ID 绑定。详情读取、附件上传或派发前校验失败时，在原会话保留文字、提及和附件供手动重试，不覆盖后续输入。已交给传输层的请求可能已被接受，断线时不自动再发。派发不等于后端确认受理；结果未知时核对消息及[运行请求号](09-streaming.md)属于后续工作。

## 自动标题不能盖掉手动标题

`GenerateTitle` 在事务外调用模型。[SetGeneratedTitle](../../../../../../internal/application/repository/session.go) 按租户、会话和实际所有者条件更新，要求未删除、标题为空且 `title_manual = false`。写入成功才递增版本并发布 `session.updated`。未命中时不把候选标题发送到原单轮流。手动修改标题会设置 `title_manual`，只改描述不会。

例如模型开始时版本为 1，用户先置顶，内容版本仍为 1。自动命名成功后保留置顶并变为版本 2。若用户先改名为「周六出行」，迟到的模型结果不会再占一个版本。两次生成同时完成时由数据库条件决定哪次生效。

验证双击、提交后断网重发和两次生成竞争。让 B 先收到版本 2，再送达版本 1，侧栏只保留一个新标题。模型运行中手动改名或删除，确认迟到结果不覆盖、不复活，B 的当前路由和草稿不变。
