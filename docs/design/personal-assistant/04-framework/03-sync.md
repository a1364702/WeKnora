# 04.03 全平台状态同步

v1.0 · 目标设计 · [总目录](../README.md) · [原技术方案](../../multi-device-session-execution-technical-plan.md) · [业务事件](02-event.md)

## 换端继续对话

电脑创建会话，手机侧栏应出现一次，自动标题原位更新，手机仍停在正在看的页面。现有[会话仓储](../../../../internal/application/repository/session.go)的 `QueryPaged` 按来源分页，[侧栏分组](../../../../frontend/src/components/sessionSidebarBuckets.ts)维护各组条目和数量。先用两个浏览器确认刷新可见，再接以下目标协议。

## 列表与订阅

接口以 `/api/v1` 为前缀。`GET /sessions?source=web` 在同一读视图返回列表和游标。首期只取当前账号、当前空间、`kind` 为空的普通网页会话。归属为空不能推给全空间。客户端用 `GET /workspace/events?cursor=C` 先补收再持续监听，游标限定账号、空间和主题。

```mermaid
sequenceDiagram
    participant A as 电脑
    participant S as 服务端
    participant B as 手机
    B->>S: 查询列表
    S-->>B: 列表与游标 C
    A->>S: 创建会话
    B->>S: 从 C 订阅
    S-->>B: session.created，ID 与版本
    B->>S: 按 ID 查询最新状态
    B->>B: 合并成功后保存进度
```

业务写入和事件同事务提交。按工作空间锁定进度行直到提交，串行推进 `seq`。`session.created`、`session.updated`、`session.deleted` 带 ID 引用和版本，更新可带变动字段名，见[协议帧](../06-roadmap/phases/sync/02-protocol.md)。删除按删除前可见范围和当前授权投递。手机收到更新后查 `GET /sessions/:id`，按 ID 合并，拒绝旧版本。确认删除后记住删除版本，避免迟到响应恢复旧项；分页移位时重取受影响页。

电脑调用 `POST /sessions` 时携带稳定的 `client_request_id`，重试返回原会话。[首次自动标题](../06-roadmap/phases/sync/06-create.md)只在标题仍为空且未手改时写入，期间置顶不妨碍命名。创建响应、历史分页和订阅拉取都进入同一合并入口，只有创建端跳转。积压较多时固定本次补收上界，分页读取并合并同一对象的查询。

## 断线与消息

SSE 的 `id` 表示送达位置。若可见事件 `101`、`103` 成功，`102` 拉取超时，保留旧值，从 `101` 续接。只推进已成功处理的连续可见进度，权限过滤造成的跳号按服务端游标处理。游标过期或缓存丢失就重查。切换空间或撤权时关流、清缓存并丢弃旧响应。

打开会话后单独读 `GET /sessions/:id/snapshot`，用快照自身游标接 `GET /sessions/:id/events`。按消息、段和段内序号补片段，跨轮延续。观察断开不停止任务，草稿和滚动位置留在本机。

## 实施与完成条件

先做创建和标题，再做改名、置顶、删除与分页，随后接消息，最后验证手机休眠和联网桌面。列表与订阅之间发生的创建能补到，重复片段不重显，其他账号看不到私有 ID，独立 Lite 保持本地数据。
