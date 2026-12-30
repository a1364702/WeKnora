# 06.S07 会话列表变更

v1.1 · 2026-12-26 · 1B 部分实现，双端待验收 · [总目录](../../../README.md) · [同步路线](../01-multi-platform-sync.md) · [创建与自动标题](06-create.md) · [客户端](05-client.md) · [断线恢复](10-recovery.md)

## 写入冲突与同步版本分开处理

网页改名提交 `PUT /api/v1/sessions/s7`，只传本次编辑的字段。详见[字段比较的取舍](../../../../../../.agents/notes/implemented/architecture/2026-12-22-session-field-conflicts.md)。示例：

```json
{"title":{"old":"周末计划","new":"周六出行"}}
```

[字段比较](../../../../../../internal/application/repository/field_update.go)分别处理 `title` 和 `description`。当前值等于 `old` 时可改，等于 `new` 时该字段无需重写，两者都不等则整次修改返回 HTTP 409。冲突字段的当前值在 `error.details.conflicts.<字段>.current`。提交的字段在同一条条件更新中复查，未提交的字段不被覆盖。

例如 A 改标题，B 改描述，两次操作可以分别成功。若 B 改的是同一标题且目标不同，[标题编辑器](../../../../../../frontend/src/components/sessionTitleEdit.ts)保留草稿，用户确认覆盖时以冲突响应中的当前值作为新的 `old`。不要用整行 `version` 或 `If-Match` 代替字段比较。

[HTTP 处理器](../../../../../../internal/handler/session/handler.go)仍接受旧客户端直接提交字符串。此时由服务端读取当前值作为 `old`，无法发现用户开始编辑至服务端读取之间的变化。需要检测这类冲突时必须提交编辑开始时看到的旧值。

## 各写入口的实际行为

以下路径以 `/api/v1/sessions` 为前缀。表中 `session.*` 均为提交后的**进程内信号**，由 [S04](04-server.md) 的适配逻辑决定是否对外投递。

| 入口 | 写入与通知 |
| --- | --- |
| `PUT /:id` | 标题或描述实际改变才递增一次版本并发 `session.updated`；手动改标题置 `title_manual`。自动标题走 `SetGeneratedTitle`。 |
| `POST /:session_id/pin`、`DELETE /:id/pin` | `SetPinned` 只在状态改变时写置顶标记、置顶时间和更新时间，发 `session.updated`。重复设置不刷新时间。 |
| `UpdateSessionLastRequestState` | 活跃时间和置顶一样影响排序，不递增内容版本。外发 `Invalidation` 时将版本置为 `0`，让客户端直接回查。 |
| `DELETE /:id`、`DELETE /batch` | 批量正文为 `{"ids":["s7","s8"]}` 或 `{"delete_all":true}`。按实际软删除行递增版本，分组发布 `session.deleted`，核权后逐条发送 `SessionDeleted`。 |
| `POST /:session_id/fork` | 校验源会话、分支点和忙碌状态；成功创建新会话后发 `session.created`，复制失败不得通知。 |

[删除仓储](../../../../../../internal/application/repository/session_delete.go)按归属和 ID 确定目标，排序去重、分批锁行，`deleteSessionsTx` 返回真实命中行。普通删除和带沙箱回收登记的路径都要验证。服务端根据删除回执和历史 IM 映射确定网页范围，不依赖删除后查询普通详情。

## 分页和迟到响应

`DELETE /api/v1/sessions/batch` 的两种成功回执都带 `deleted_ids` 字符串数组。只有已确认的 ID 才能删除草稿、取消活动标记和触发导航。全删以服务端普通会话快照为界，不推断其他类型、其他所有者或同时新建的会话也已删除。旧客户端可忽略新增字段，遇到没有该字段的旧服务端应重新查询，不靠页面缺行推断删除。

空所有者旧行命中查询不等于可以管理。指定操作要核对历史 IM 映射和渠道权限；全删先按归属和 `kind` 取候选，再批量核实范围。未授权的记录不得进入后台停止、清理和回执。来源查询失败时停止管理操作，不按普通网页会话放行。

本地操作和在线通知共享删除登记。同一访问范围内，同一 Key 的相同正版本可合并在途回查，不能根据时间窗口丢弃零版本排序通知。协议未提供关联写操作的编号，不保证每次写入只有一次 HTTP 查询。

`QueryPaged` 在置顶、置顶时间和更新时间之后按 `s.id DESC` 打破并列。[useWebSessionList](../../../../../../frontend/src/composables/useWebSessionList.ts) 对新建和修改按版本决定是否刷新；收到有效删除后记录 ID，阻止旧页和迟到的本地创建回执复活该行。删除集合属于当前访问上下文，不是持久化删除日志。

列表边界可能移动时，从第一页重读至已加载末页，以服务端顺序和总数为准。读取期间的新变化合并为补读，过期响应不得安装。例如删除第 30 行后，原第 31 行应补到首页末尾，不能只从当前页减掉一行。

## 待验收

加载 61 行，将末行置顶，跨页删两行，再放行删除前的旧响应。两端应各有 59 行，顺序、分组和总数一致。核对滚动锚点、搜索筛选与普通列表计数、当前会话被删时的提示及其他会话草稿。分别开关工作区清理，模拟分支写入失败，确认失败事务没有可见事件。
