# 03.05 会话与消息

v1.0 · 目标设计 · 落地阶段：1A 至 1D、2 · [总目录](../README.md) · [上一篇：多设备管理](04-device.md) · [下一篇：项目与工作上下文](06-project.md) · [空间隔离](02-workspace.md)

## 先让另一端找到会话

电脑 A 发出第一条消息，手机 B 的侧栏出现一行占位标题，生成后原位改名。B 正在看的对话不跳页。打开这一行才加载消息和运行进度，能接着发问。草稿、滚动位置和窗口布局各端独立。第一步用两个浏览器登录同一服务、账号和空间，A 创建后 B 手动刷新确认可见，再做自动同步。

`internal/router/routes_chat.go` 的 `RegisterSessionRoutes` 已注册创建、详情、列表和 `continue-stream`。`internal/handler/session/handler.go` 的 `GetSessionsByTenant` 调用 `ListSessions`，返回分页数据，尚缺配套游标。`internal/application/repository/session.go` 的 `QueryPaged` 按空间、用户、类型及来源筛选。首步只取本人 `kind` 为空、`source=web` 的普通会话，排除助手、个人 IM、维护、委派等记录。旧行归属为空不能据此向全空间广播。

## 列表变化和消息输出分流

依照[技术方案第 5 节](../../multi-device-session-execution-technical-plan.md)，提议在 `internal/eventstore/` 补齐事务追加、回放和过期判断。空间流按空间分配递增序号，会话流按会话独立编号，跨轮不断号。写入时在事务内锁定对应进度，保证提交顺序，业务失败不留下通知。提交后才唤醒订阅，Redis 丢通知仍从数据库追读。

```mermaid
flowchart TB
    A[创建与改名] --> S[会话服务]
    S --> T[同一数据库事务]
    T --> L[(会话与业务版本)]
    T --> W[(空间变化记录)]
    W --> E[可见范围过滤与空间 SSE]
    E --> B[侧栏按 ID 拉取并合并]
    L --> B
    R[消息与运行] --> M[(消息快照与会话事件)]
    M --> V[会话 SSE 与聊天页]
```

空间主题用 `session.created`、`session.updated`、`session.deleted` 轻量通知。事件含事件编号、类型、协议版本、时间、会话 ID、业务版本和必要的变更字段名，正文按权限另取。SSE 的 `id` 携带续接游标，绑定账号、空间和主题，不能跨流复用。删除按删除前可见范围并结合当前成员资格投递。每次下发及按 ID 查询都复查权限，详情沿用列表可见性与摘要规则。

## 从首次加载到断线恢复

下图接口均以 `/api/v1` 为前缀。1A 先接创建和自动标题，1B 覆盖手动改名、置顶、分支、删除和批量删除。

```mermaid
sequenceDiagram
    participant B as 浏览器 B
    participant S as 会话与订阅服务
    participant D as 数据库
    participant A as 浏览器 A
    B->>S: GET /sessions?source=web
    S->>D: 同一读视图查列表和空间进度
    S-->>B: 列表与游标 C
    A->>S: POST /sessions，携带 client_request_id
    S->>D: 同事务创建会话和 session.created
    D-->>S: 提交成功
    S-->>A: 返回会话，创建端进入聊天页
    B->>S: GET /workspace/events?cursor=C
    S-->>B: 补发 session.created 和新游标
    B->>S: GET /sessions/:id
    S-->>B: 返回当前可见摘要和版本
    B->>B: 按 ID 合并后记录已应用游标
    S->>D: 条件写入自动标题并追加 session.updated
    S--xB: 连接中断
    B->>S: 从已应用游标重连
    alt 仍可回放
        S-->>B: 补发可见更新
        B->>S: 按 ID 重读
        S-->>B: 最新标题和版本
    else 游标过期
        S-->>B: cursor_expired
        B->>S: 重查可见列表
        S-->>B: 当前状态与新游标
        B->>S: 用新游标重新订阅
    end
    B->>B: 合并结果，保持当前页面并继续监听
```

创建重试返回原会话。`internal/application/service/session.go` 的 `GenerateTitle` 经仓储 `Update` 落库，须用条件更新保护手动标题，实际写入才递增版本。前端 `creatChat.vue` 与 `menu.vue` 将响应交给 `sessionSidebarBuckets.ts`，按事件编号去重、按对象版本拒绝旧值。确认删除才移除并记删除版本，超时保留重试；分页位移时重取受影响页。

收到与应用分开记。可见事件 101、102、103 中，102 拉取失败只能从 101 恢复；权限过滤造成的跳号按服务端进度游标推进。丢失本地配套数据则重查。切换账号或空间取消旧请求，丢弃晚到响应。

## 打开后接着聊

1C 提议先取 `GET /sessions/:id/snapshot`，再从快照进度订阅 `/sessions/:id/events`。`message.created` 建立消息，`answer.delta` 按消息、段和段内序号追加，确认与产物按各自编号更新。发送重试按会话和请求编号找到原运行；运行从排队到执行，可等待确认，再进入终态。终态与最终消息一起提交，关页只停止观察。

1D 验证手机休眠恢复，阶段 2 接按轮资料和内容卡。完成条件：列表返回与订阅间创建也只出现一次；离线删除不复现；两端同看一轮无重复文字，换账号收不到原私有编号。参考 [Zulip](https://github.com/zulip/zulip) 的初始状态和 [Matrix](https://github.com/matrix-org/synapse) 的增量恢复。待定：按离线时长和写入量确定保留期及批量读取阈值。
