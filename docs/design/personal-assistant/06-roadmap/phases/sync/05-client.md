# 06.S05 客户端同步管理

v1.0 · 状态：目标设计，待实现 · [总目录](../../../README.md) · [同步路线](../01-multi-platform-sync.md) · [协议](02-protocol.md) · [服务端订阅](04-server.md) · [断线恢复](10-recovery.md)

## 谁来维持连接

用户收起侧栏，另一端仍可能创建会话。建议在 `frontend/src/stores/sessionSync.ts` 新增 Pinia 仓库，由 `frontend/src/App.vue` 在登录信息就绪后启动。每个窗口、每个有效范围只开一条空间流。`frontend/src/components/menu.vue` 读取仓库中的网页列表，展开和收起都不重新订阅。1C 打开聊天页再建独立的[会话流](08-messages.md)，离开时只释放该会话。

参照 `frontend/src/stores/sessionActivity.ts` 监听 `auth.user?.id` 和 `auth.effectiveTenantId`。建议提供以下接口，连接、队列和进度留在仓库内。

```ts
interface SessionSync {
  // 服务地址、登录用户、有效空间共同定位普通网页会话。相同范围复用连接。
  start(server: string, userId: string, tenantId: string): Promise<void>
  // 返回当前观察者的释放函数，最后一人离开才关会话流。
  observe(sessionId: string): () => void
  // 退出或切换范围时取消请求，清除该范围的数据和进度。
  stop(): void
}
```

每条流按范围、主题集和流标识分别记 `generation`、`appliedCursor`、`seen`。三者分别用于拒绝旧回调、记录已应用位置、暂存最近成功的事件 ID。切换账号或空间时先递增代次，再取消请求和重试计时器，清空行、删除记录及消息。每次异步返回都核对代次，即使用户已经切回原空间也要丢弃旧响应。

```mermaid
flowchart TD
    A[登录范围就绪] --> B[读取网页首页和游标]
    B --> C[安装列表并开空间流]
    C --> D[依次取出完整帧]
    D --> E{帧的用途}
    E -->|创建或更新| F[查详情并合并]
    E -->|删除| G[移除并记录版本]
    E -->|已处理或进度帧| H[保存本帧游标]
    F -->|成功| H
    G --> H
    F -->|失败| I[从上次成功处恢复]
    H --> D
    I --> C
```

## 先安装列表，再接事件

1. 1A 在 `frontend/src/api/chat/index.ts` 给 `SessionSummary` 补字符串 `version`，让 `getSessionsList(1, 30, 'web')` 返回顶层 `cursor`。首页与 `total` 安装成功才用 `cA` 请求 `GET /api/v1/workspace/events?cursor=cA`。翻页、搜索、创建回包均无权推进订阅。
2. 参照 `frontend/src/api/chat/streame.ts` 使用 `fetchEventSource`，携带 Bearer 和已选空间的 `X-Tenant-ID`。只接本人普通网页会话。开流前检查状态码和内容类型，设 `openWhenHidden: true`，由仓库管理暂停。`onerror` 抛错退出库内重试，意外 `onclose` 也交给仓库恢复，避免库按最后收到的 ID 跳过未完成请求。
3. `onmessage` 只入队，每条流串行处理。核对 `event`、`type` 和 `schema_version`，关注的格式未知时重读快照。创建或更新用 `getSession(id)` 回查，以 `BigInt` 比较版本。详情低于事件版本就重试；已被更高版本覆盖则算完成。成功后记 `event_id` 和 SSE `id`。`checkpoint` 排队等待前帧，心跳不入队。
4. 1B 把分页、[创建回包](06-create.md)和回查结果交给 `frontend/src/components/sessionSidebarBuckets.ts` 同一合并入口。删除版本挡住迟到行，位置变化按[列表变更](07-list.md)重取受影响页。重载窗口丢了内存列表，就从首页重新开始。

## 完成条件

让 B 收起菜单，A 创建 `s7`。B 先查到版本 `"2"` 的「周末计划」，再收到版本 `"1"` 的旧页。展开后只有一行，B 的路由和草稿未变。让下一次回查停住，再送入 `checkpoint`，断线仍从上一次成功处接续。切换空间后放行旧请求，新列表里看不到 `s7`。
