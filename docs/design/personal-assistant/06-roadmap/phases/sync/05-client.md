# 06.S05 客户端同步管理

v1.2 · 2026-12-26 · 网页列表已接入客户端，双端待验收 · [总目录](../../../README.md) · [协议](02-protocol.md) · [服务端](04-server.md) · [断线恢复](10-recovery.md)

## 谁管理连接和视图

| 触发点 | 客户端动作 | 是否通知服务端 |
| --- | --- | --- |
| `App.vue` 登录态就绪 | 符合条件的顶层网页启动 `useRealtime` | 服务端根据已验证身份分配频道 |
| 会话模块初始化 | `useResourceSync('session', handlers)` 本地注册，卸载时解除 | 注册不发请求，初始化会查列表 |
| 当前租户切换 | 作废旧请求，按新的访问上下文重建列表与连接 | 在 `Connect.data` 声明当前租户 |
| 退出或换账号 | 作废旧代次，取消请求和重试，清理原账号数据 | 关闭旧连接 |
| 多空间关注与高频详情（目标） | 首个观察者建立，最后一个离开时释放 | 登记方式待实施 |

收起侧栏不销毁会话列表状态，不需要为每个组件建立新连接。

## 首次加载与重连

```mermaid
flowchart TD
    A[登录并注册本地处理] --> B[建立账号 WebSocket]
    A --> J[可先查网页列表]
    B --> C[SDK connected，触发本地 onReady]
    C --> D[取消旧读取并校准列表]
    D --> E[安装当前可见视图]
    E --> F[处理初始化期间收到的变化]
    F --> G[正常在线分发]
    G -->|断线| H[作废旧信号，重新核权]
    H --> B
    D -->|401 或 403| I[清空列表，拒绝旧响应]
```

1. [useRealtime](../../../../../../frontend/src/composables/useRealtime.ts) 监听身份、凭据和访问上下文。仅接收当前账号及其当前租户频道的二进制通知；旧连接卸载时解除监听并停止重连。
2. [Dispatcher](../../../../../../frontend/src/realtime/dispatcher.ts) 按 `Any` 消息全名分发，保留最近 1024 个已识别事件编号，重连保留，退出或换账号清空。每次就绪创建新的 `AbortSignal`，断开时取消旧信号。
3. [useResourceSync](../../../../../../frontend/src/realtime/resource.ts) 监听 `ResourceChanged`。默认等待初始化结束再复查信号。网页会话 ID 不复用，列表能拦截旧页，因此启用 `immediateDelete` 在断线前立即登记有效删除，不让迟到的创建回执复活该行。切换工作区后取消旧信号。
4. [useWebSessionList](../../../../../../frontend/src/components/useWebSessionList.ts) 允许先查，连接就绪后取消旧读取并校准。按 ID 和版本决定是否重查已加载页，删除后记录 ID。[useResourceRefresh](../../../../../../frontend/src/realtime/refresh.ts) 合并并发刷新，读取期间再有变化则丢弃过期结果并补读。
5. 本地创建回执由 `menu.vue` 传入 `createdLocally`；[远端通知](04-server.md)只更新列表，不替另一端跳页或发送首问。

## 完成条件

B 收起菜单，A 创建 `s7`。B 先取得版本 `2` 的「周末计划」，再收到版本 `1` 的旧页。展开后只有一行。让 B 断网，A 改名再删除，B 恢复后直接显示最终列表。后续共享场景还要验证两个组件同时看同一文档，关闭一个仍能更新；撤权后放行旧请求，原文不再出现。
