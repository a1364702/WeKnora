# 03.05 会话与消息

v1.1 · 目标设计 · 1A 至 1D、阶段 2 · [总目录](../README.md) · [上一篇：多设备管理](04-device.md) · [下一篇：项目与工作上下文](06-project.md) · [空间与成员](02-workspace.md)

## 第一个接入公共框架的业务

目标：电脑 A 创建会话，手机 B 的侧栏出现一行占位标题。生成后原位更新，不改变 B 正在看的页面、草稿和滚动位置。手机离线期间即使标题改过多次，重新联网后也只取当前列表。

`internal/router/routes_chat.go` 已注册创建、详情、列表和 `continue-stream`。首期同步限定本人 `kind` 为空、`source=web` 的普通会话。沿用现有租户隔离，列表、计数和摘要回查需要明确本人归属。助手、委派、维护、嵌入、API、IM 与旧空归属记录不进入本人推送。

```mermaid
flowchart LR
    A[创建或改名] --> B[保存原件与版本]
    B --> C[提交后发进程内信号]
    C -->|核权后推送引用| D[本地会话模块]
    D --> E[重查列表并按版本合并]
    F[打开会话] --> G[1C 提案：独立详情 SSE]
    G --> H[获取当前消息与运行快照]
```

## 在线发现与恢复

提交后的[业务信号](../04-framework/02-event.md)不是客户端通知。下图区分现有行为与目标，详见[阶段进度](../06-roadmap/phases/01-multi-platform-sync.md)和[同步协议](../06-roadmap/phases/sync/02-protocol.md)。

```mermaid
sequenceDiagram
    participant B as 浏览器 B
    participant S as 服务端
    participant A as 浏览器 A
    B->>B: 注册会话事件处理函数
    B->>S: 发起 Centrifuge WebSocket 连接
    B->>S: 可先查网页会话列表
    A->>S: 创建会话
    S->>S: 提交后发进程内创建信号
    S-->>A: 201 和正式 ID
    B->>B: SDK 触发 connected
    B->>S: 重查列表校准
    A->>S: 发送第一句话
    S->>S: 自动标题提交后发进程内更新信号
    opt 属于普通网页会话且仍有权限
        S-->>B: Invalidation 提示按 SessionInfoKey 回查
        B->>S: 按需重查已加载的列表页
        B->>B: 原位更新标题
    end
```

侧栏通过 `useWebSessionList` 在本地监听，按 ID 合并创建回执和分页结果。正版本用于去重、防止旧数据覆盖新标题；通知版本为 0 或缺省时回查。只有创建端跳转。

[普通网页会话创建](../06-roadmap/phases/sync/06-create.md)按请求号防重，创建失败保留输入，首问只交给目标会话。`GenerateTitle` 仅在标题为空且未手改时更新。手改标题或描述分别提交 `old`、`new`，当前值与两者都不同时返回 409，不用整行版本判冲突。1B 验证置顶、批量、分支和删除引起的分页变化。重连核权后清除失权数据并校准列表。

## 打开后接着聊

现有单轮 SSE 和 `continue-stream` 仍保留。1C 提案：用独立详情 SSE `GET /api/v1/sessions/:id/events` 观察会话，该流 `ready` 后查询 `/api/v1/sessions/:id/snapshot`，获取最近消息、当前片段、工具、确认和运行状态。按消息、段和段内序号合并；缺口或重连时重取快照。运行和最终结果由服务端保存，关页只停止观察。1D 验证手机休眠和联网桌面，阶段 2 接按轮资料与内容卡。

待验证：初始化时创建只出现一次，离线期间已删除的会话不再出现，换账号后旧响应无效，两端同看一轮无重复文字。见[平台联动](../06-roadmap/phases/sync/11-platforms.md)。
