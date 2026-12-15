# 06.S07 会话列表变更

v1.0 · 状态：1B 目标设计，待实现 · [总目录](../../../README.md) · [同步路线](../01-multi-platform-sync.md) · [创建与自动标题](06-create.md) · [客户端](05-client.md) · [断线恢复](10-recovery.md)

## 把每个写入口接到变化记录

1A 跑通后，沿用 `internal/router/routes_chat.go` 和 `internal/handler/session/handler.go`。服务层从上下文取空间、主体，沿用 `loadSessionForManage` 或对应操作的校验。写入时按实际归属、未删除条件复查，返回事件还须满足普通网页列表权限。下表路径均以 `/api/v1/sessions` 开头。

| 请求 | 写入和通知 |
| --- | --- |
| `PUT /s7`，正文 `{"title":"出行","version":"2"}` | `UpdateSession` 保留未提交的描述并清洗提交值，仓储 `Update` 按版本更新，标记手动命名。返回最新行并记录 `session.updated`。 |
| `POST /s7/pin`、`DELETE /s7/pin` | `SetPinned` 同时维护 `is_pinned,pinned_at,updated_at`，取消时清空置顶时间。重复设置同一状态返回成功，不刷新时间或发事件。 |
| `DELETE /s7`、`DELETE /batch` | 批量正文为 `{"ids":["s7","s8"]}` 或 `{"delete_all":true}`。按权限确定实际删除行，逐条写 `session.deleted`。 |
| `POST /s7/fork`，正文 `{"message_id":"m3"}` | 校验源会话、分支点及忙碌状态。成功如 `200 {"success":true,"data":{"session_id":"s9","degraded":false}}`，新 ID 从版本 1 发 `session.created`。 |

改名示例返回 `200 {"success":true,"data":{"id":"s7","title":"出行","version":"3"}}`。置顶与单删可用 `If-Match: "3"` 传预期版本。先核权再比较版本，旧值返回 `409 {"code":"revision_conflict","request_id":"r7"}`，重读后保留未提交的编辑。批量空参数返回 400，无可见目标返回 404。禁止在错误中列出他人 ID。

## 找到真正提交的事务

`internal/application/repository/session.go` 的 `UpdateLastRequestState` 也会改 `updated_at`，影响排序时要递增版本并写更新事件，载荷不含配置。分支走 `CreateForkedWithAssignment`，跳过了创建钩子。要显式设置版本，在复制消息、产物及可选分配成功后统一追加，覆盖无分配时提前返回的路径。源会话忙返回 409，无新行和事件。

单删、批删和全部删除沿 `internal/application/service/session.go` 查到两条路径。普通仓储使用 `Delete`、`BatchDelete` 等；启用 `sandboxalloc/cleanup.go` 时走 `internal/application/repository/sandbox_allocation.go` 的 `DeleteSessionsRetiring`。建议两边共用事务内方法：

```go
// DeleteSessionsTx 在调用方事务内锁定可删行，返回实际删掉的 ID 和删除版本。
func DeleteSessionsTx(ctx context.Context, tx *gorm.DB, tenantID uint64, ownerID string, ids []string) (map[string]int64, error)
```

先去重并按 ID 锁行，记下删除前可见范围。软删、版本加一、写删除事件和已有清理登记一起提交。只对实际命中行发事件，提交后再唤醒。清理目录失败由原任务重试。补收返回如 `"removed":[{"id":"s7","version":"4"}]`。

```mermaid
flowchart TD
    A[操作回包或补收结果] --> B{版本高于本地行和删除记录}
    B -->|否| C[忽略重复或迟到结果]
    B -->|是| D{已确认删除}
    D -->|是| E[移除并保存删除版本]
    D -->|否| F[按 ID 合并最新行]
    E --> G[刷新受影响页和总数]
    F --> G
    G --> H[重排分组并恢复滚动锚点]
```

## 处理分页位移

`QueryPaged` 在 `is_pinned DESC,pinned_at DESC,updated_at DESC` 后补 `id DESC` 打破同刻并列。PostgreSQL 保留 `NULLS LAST`，SQLite 沿用降序空值靠后。`frontend/src/components/sessionGrouping.ts` 补 `version,pinned_at`，`sessionSidebarBuckets.ts` 合并时按整数比较版本，删除记录挡住晚到旧页。

`menu.vue` 每页 30 行。置顶、删除或新建使边界移动时，从最早受影响页顺序重取到已加载末页，位置不明从首页开始。用请求代次丢弃旧页，按服务端 `total` 校准，保留首个可见 ID 和偏移。当前会话被删时停止该会话订阅并提示，不自动打开别的会话。

例如删除第 30 行后，原第 31 行应补到首页末尾。若只从当前页减掉一行，继续向下翻就会漏掉它。重取期间再有变动，合并成一次待刷新请求。用户正在搜索时，改名可能让会话进入或离开结果集，按原关键词重查，搜索页的总数不能覆盖普通列表总数。

验证加载 61 行后把第 61 行置顶，批删跨页两行，再回放删除前的旧响应。两端应各有 59 行，顺序、分组和总数一致。分别开关工作区清理并模拟分支写入失败，确认失败事务没有可见事件。
