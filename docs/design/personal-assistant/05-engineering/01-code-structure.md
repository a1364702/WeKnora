# 05.01 代码组织与分层

v1.0 · L2 工程约定 · [总目录](../README.md) · [边界](../02-architecture/03-module-boundaries.md) · [模块接入](../04-framework/01-module.md)

## 找到改动入口

先设计公共在线框架，会话第一个接入。从已有 `POST /api/v1/sessions` 出发，沿 [路由](../../../../internal/router/routes_chat.go)、[处理器](../../../../internal/handler/session/handler.go)、[服务](../../../../internal/application/service/session.go)、[仓储](../../../../internal/application/repository/session.go) 追踪一次。业务服务决定哪些会话应出现在列表，公共层管理连接、关注集和通知分发。委派、维护任务也有会话，不能仅凭插入一行就通知个人侧栏。

```mermaid
flowchart LR
    C[依赖容器] --> H[路由与处理器]
    H --> S[业务服务]
    S --> R[仓储及事务]
    R --> D[会话表]
    S -->|提交成功后| N[轻量通知]
    N --> Q[复核权限与订阅并去重]
    Q --> C1[在线客户端]
    C1 -->|查询现状| H
```

| 位置 | 负责 | 禁止跨过的边界 |
| --- | --- | --- |
| `internal/container/container.go` | 组装仓储、服务、处理器和关闭逻辑 | 初始化期间不执行业务操作 |
| `internal/router`、`internal/handler` | 路由守卫、请求转换、错误码与流输出 | 不接收客户端指定的所有者作为授权依据 |
| `internal/application/service` | 判断意图、范围、版本冲突和操作重试 | 不依赖某个 Vue 组件是否挂载 |
| `internal/application/repository` | 在事务内按条件更新业务对象、版本及相关幂等记录 | 禁止在事务中等待模型、Redis 或客户端 |
| 公共在线框架 | 按租户和登录账号隔离连接，发送前复核权限与关注范围，同一连接按 `event_id` 去重 | 订阅不能授予访问权，通知不写入同步日志 |
| `frontend/src` | API 负责请求，Store 合并数据，视图处理导航与展示 | 创建回执和事件不能各插一行 |

## 第二个业务怎样接入

先让会话创建和标题更新在提交成功后发布通知，再让收件记录提供自己的对象 ID、归属、摘要读取和客户端合并方法。客户端模块只用本地 `on` 监听。若两者确实重复组装，抽取最小的共同执行器。用构造函数注入依赖，启动时发现重名。现有 `internal/event` 继续承担进程内协作。

完成检查：事务失败不发通知；发布失败时仍能查到已提交的会话；增加收件来源时，订阅层不需要增加页面分支。
