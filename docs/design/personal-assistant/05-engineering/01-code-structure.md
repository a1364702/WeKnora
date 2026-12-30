# 05.01 代码组织与分层

v1.0 · L2 工程约定 · [总目录](../README.md) · [边界](../02-architecture/03-module-boundaries.md) · [模块接入](../04-framework/01-module.md)

## 找到改动入口

从已有 `POST /api/v1/sessions` 出发，沿 [路由](../../../../internal/router/routes_chat.go)、[处理器](../../../../internal/handler/session/handler.go)、[服务](../../../../internal/application/service/session.go)、[仓储](../../../../internal/application/repository/session.go) 追踪一次。业务服务决定哪些会话应出现在列表，公共层管理连接和通知分发。委派、维护任务也有会话，不能仅凭插入一行就通知个人侧栏。

```mermaid
flowchart LR
    C[依赖容器] --> H[路由与处理器]
    H --> S[业务服务]
    S --> R[仓储及事务]
    R --> D[会话表]
    S -->|EmitAfterCommit| N[进程内会话信号]
    N -->|realtime.Handle| Q[syncService 核权并返回 Delivery]
    Q --> P[Handle 逐条调用 Publisher.Publish]
    P -->|Invalidation 或 SessionDeleted| C1[在线客户端去重]
    C1 -->|查询现状| H
```

| 位置 | 负责 | 禁止跨过的边界 |
| --- | --- | --- |
| `internal/container/container.go` | 组装仓储、服务、处理器和关闭逻辑 | 初始化期间不执行业务操作 |
| `internal/router`、`internal/handler` | 路由守卫、请求转换、错误码与流输出 | 不接收客户端指定的所有者作为授权依据 |
| `internal/application/service` | 判断意图、范围、字段冲突和操作重试 | 不依赖某个 Vue 组件是否挂载 |
| `internal/application/repository` | 在事务内按条件更新业务对象、版本及相关幂等记录 | 禁止在事务中等待模型、Redis 或客户端 |
| 公共在线框架 | 服务端按账号和当前租户分频道，客户端按 `event_id` 去重；空间与资源关注待实现 | 订阅不能授予访问权，通知不写入同步日志 |
| `frontend/src` | API 负责请求，Store 合并数据，视图处理导航与展示 | 创建回执和事件不能各插一行 |

## 前端目录分工

在 `frontend/src/` 下，先看文件负责什么，再决定放在哪里。以会话侧栏为例：

| 目录 | 职责与示例 |
| --- | --- |
| `components/` | Vue 组件和组件私有的展示辅助逻辑，例如 `SessionSidebarRow.vue`、`sessionGrouping.ts`。 |
| `composables/` | 独立的 Vue 组合式函数，按 `useXxx.ts` 命名。例如 [useWebSessionList](../../../../frontend/src/composables/useWebSessionList.ts) 管理列表加载和订阅，页面或组件决定何时启用。 |
| `stores/` | 多处共同读写的业务状态及其更新规则，例如 `sessionActivity.ts`。 |
| `realtime/` | 跨业务共用的协议分发、失效监听和刷新调度，例如 `dispatcher.ts`、`invalidation.ts`。 |
| `utils/` | 与具体业务无关的通用工具，例如 `requestContext.ts` 中的请求取消判断。 |

## 第二个业务怎样接入

`internal/container/events.go` 统一绑定[业务事件](../04-framework/02-event.md)。实时发布器的构造与业务订阅是两件事，接入点见 [S04](../06-roadmap/phases/sync/04-server.md)。

先接通会话创建和标题更新推送，再让收件记录提供自己的 Key、归属、摘要读取和客户端合并方法。客户端用 `useInvalidation` 按 Key 类型在本地监听。若两者确实重复组装，抽取最小的共同执行器。用构造函数注入依赖，启动时发现重名。

完成检查：事务失败不发通知；发布失败时仍能查到已提交的会话；增加收件来源时，订阅层不需要增加页面分支。
