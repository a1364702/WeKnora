# 06.S01 现有代码分析

v1.0 · 状态：现状已梳理，跨端同步待实现 · [总目录](../../../README.md) · [同步路线](../01-multi-platform-sync.md) · [同步协议](02-protocol.md)

## 先用两个浏览器定位断点

用两个独立浏览器 A、B 登录同一服务、账号和空间。B 打开普通网页历史，停在另一段对话。A 发第一句话，记录创建响应的 ID。B 手动刷新列表，按 ID 对照。以下是现有接口应有的形状，省略无关字段，示例 ID 缩写。

```http
POST /api/v1/sessions HTTP/1.1
Content-Type: application/json

{"kind":"","title":""}

HTTP/1.1 201 Created

{"success":true,"data":{"id":"s7","title":""}}
```

```http
GET /api/v1/sessions?source=web&page=1&page_size=30 HTTP/1.1

HTTP/1.1 200 OK

{"success":true,"data":[{"id":"s7","title":"周末计划"}],"total":1,"page":1,"page_size":30}
```

标题可能仍为空。先查两端服务地址、当前空间和登录主体，再排除搜索词、频道筛选和置顶挤出首页。用 `GET /api/v1/sessions/s7` 交叉检查。详情返回 404 时查归属或删除状态；详情有值、列表缺行时查列表过滤。只有手动刷新能看到时，才把问题定位到跨端通知。

```mermaid
sequenceDiagram
    participant A as 创建页 A
    participant G as Go 会话服务
    participant D as 数据库
    participant B as 侧栏 B
    A->>G: 创建普通会话
    G->>D: 锁定有效用户并插入
    G-->>A: 201 和会话 ID
    A->>G: 进入会话并发首问
    G->>D: 异步回写标题
    G-->>A: 本轮标题事件
    B->>G: 手动刷新网页列表
    G->>D: QueryPaged
    G-->>B: 分页行和总数
```

## 顺着一次请求读代码

1. `frontend/src/views/creatChat/creatChat.vue` 的 `createNewSession` 调用 `frontend/src/api/chat/index.ts` 的 `createSessions`。成功后 `navigateToSession` 用本机时间和占位标题更新菜单，保存首问并跳转。另一台设备没有执行这段代码。
2. `internal/router/routes_chat.go` 的 `RegisterSessionRoutes` 注册 Viewer 入口和 API Key 能力检查。`internal/handler/session/handler.go` 的 `CreateSession` 校验 `kind`、目录并清洗描述，从上下文取空间和归属。`types.go` 中的 `CreateSessionRequest` 接受类型、标题、描述和项目目录。前端传来的 `agent_config` 不决定创建权限，创建不要求知识库。
3. `internal/application/service/session.go` 调用 `internal/application/repository/session.go`。现有 `Create(ctx context.Context, session *types.Session) (*types.Session, error)` 已在事务内调用 `lockLiveWebUser` 和 `tx.Create`，可在此追加[变化记录](03-storage.md)。`internal/handler/session/qa.go` 触发 `GenerateTitleAsync`，`GenerateTitle` 在模型调用前检查空标题，随后 `Update` 同时写标题和描述。并发改名会被旧副本覆盖，见[创建与自动标题](06-create.md)。
4. `GetSessionsByTenant` 经 `ListSessions` 调 `QueryPaged`。它分开查总数和分页行。`kind=''`、未删除、同空间和用户条件先收窄范围，再排除维护记录。`webSessionPredicate` 排除嵌入、API 身份及有 IM 映射的行，已软删映射也算。旧空归属行可能可读，不能据此向全空间推送。详情的 `loadSessionForRead` 另有渠道规则，同步回查还须匹配网页列表。

## 怎么区分权限问题和分页问题

在开发库按创建响应的 ID 和当前空间查 `sessions`，对照 `user_id,owner_auth_source,kind,deleted_at`，再查 `im_channel_sessions` 是否曾绑定该 ID。只有管理员能看的渠道列表要单独核对。若数据库已有标题而网页还显示占位，先比较网络面板里的列表行与侧栏行，判断旧值留在服务端还是浏览器。若前后两次翻页期间恰好有新会话插入，记录两页交界处的 ID；重复行被去重后，缺失的一行仍须重新取回。

## 接入位置和验证

`frontend/src/components/menu.vue` 按来源取历史。`sessionSidebarBuckets.ts` 的 `mergeBucketPage` 跳过已有 ID，`prependSessionToWebBucket` 也不替换旧行。建议将创建回包、分页和通知回查交给同一版本合并函数，验证晚到空标题不会盖住新标题，详见[列表变更](07-list.md)。

`internal/handler/session/stream.go` 的 `ContinueStream` 续接已知会话的活跃回复。工作树中 `internal/eventstore/event.go` 已定义事件，`store.go`、`cursor.go` 仍是类型骨架。先补事务追加，再接[工作空间订阅](04-server.md)。用不同账号及同账号另一空间重复以上步骤，两边都不应收到私有 ID。把列表返回与建连之间的创建留作第一条补收用例。记录创建端请求时间、另一端首见时间和最终标题，区分模型生成耗时与通知延迟。
