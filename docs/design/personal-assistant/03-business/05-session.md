# 03.05 会话与消息

v1.1 · 目标设计 · 1A 至 1D、阶段 2 · [总目录](../README.md) · [上一篇：多设备管理](04-device.md) · [下一篇：项目与工作上下文](06-project.md) · [空间与成员](02-workspace.md)

## 第一个接入公共框架的业务

电脑 A 创建会话，手机 B 的侧栏出现一行占位标题。生成后原位更新，不改变 B 正在看的页面、草稿和滚动位置。手机离线期间即使标题改过多次，重新联网后也只取当前列表。

`internal/router/routes_chat.go` 已注册创建、详情、列表和 `continue-stream`。首期同步限定本人 `kind` 为空、`source=web` 的普通会话。沿用现有租户隔离，列表、计数和摘要回查需要明确本人归属。助手、委派、维护、嵌入、API、IM 与旧空归属记录不进入本人推送。

```mermaid
flowchart LR
    A[创建或改名] --> B[保存原件与版本]
    B --> C[提交后通知账号在线端]
    C --> D[本地会话模块]
    D --> E[查摘要并按版本合并]
    F[打开会话] --> G[观察高频详情]
    G --> H[获取当前消息与运行快照]
```

## 在线发现与恢复

```mermaid
sequenceDiagram
    participant B as 浏览器 B
    participant S as 服务端
    participant A as 浏览器 A
    B->>B: 注册会话事件处理函数
    B->>S: GET /api/v1/sync/events
    S-->>B: ready
    B->>S: 查询本人网页会话列表
    A->>S: 创建，附本次请求号
    S-->>B: 提交后发送 session.created
    S-->>A: 201 和正式 ID
    S-->>B: 当前列表
    B->>B: 合并列表和暂存变化
    A->>S: 发送第一句话
    S-->>B: 自动标题写入后发送 session.updated
    B->>S: 按需获取最新摘要
    B->>B: 原位更新标题
```

[同步协议](../06-roadmap/phases/sync/02-protocol.md)负责在线投递，侧栏只在本地注册处理函数。1A 即将 `creatChat.vue` 的回执、`menu.vue` 的分页、单轮标题和通知回查交给 `sessionSidebarBuckets.ts` 同一合并入口。版本低的迟到数据不得覆盖新标题。无版本提示触发重新查询。只有创建端跳转。

[会话创建](../06-roadmap/phases/sync/06-create.md)复用稳定请求号。首问未发送时保留输入和原会话。`GenerateTitle` 仅在标题为空且未手改时更新。1B 增加置顶、批量、分支和删除，分页位移时重取受影响页。断线后核对账号与访问范围，重新建连并初始化列表，清除旧分页和失去权限的数据。

## 打开后接着聊

1C 用 `GET /api/v1/sessions/:id/events` 观察当前会话。收到 `ready` 后查询 `/api/v1/sessions/:id/snapshot`，安装最近消息、当前片段、工具、确认和运行状态。按消息、段和段内序号合并；缺口或重连时重取快照。运行和最终结果由服务端保存，关页只停止观察。1D 验证手机休眠和联网桌面，阶段 2 接按轮资料与内容卡。

完成演练：初始化时创建只出现一次，离线期间已删除的会话不再出现，换账号后旧响应无效，两端同看一轮无重复文字。见[平台联动](../06-roadmap/phases/sync/11-platforms.md)。
