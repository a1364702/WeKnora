# 05.01 代码组织与分层

v1.0 · L2 工程约定 · [总目录](../README.md) · [边界](../02-architecture/03-module-boundaries.md) · [模块接入](../04-framework/01-module.md)

## 找到改动入口

从已有 `POST /api/v1/sessions` 出发，沿 [路由](../../../../internal/router/routes_chat.go)、[处理器](../../../../internal/handler/session/handler.go)、[服务](../../../../internal/application/service/session.go)、[仓储](../../../../internal/application/repository/session.go) 追踪一次。业务代码能决定哪些会话应出现在列表，公共事件层负责顺序与补收。不能把「数据库创建了一行」直接解释成「个人新建了一段聊天」，委派、维护任务也有会话。

```mermaid
flowchart LR
    C[依赖容器] --> H[路由与处理器]
    H --> S[业务服务]
    S --> R[仓储及事务]
    R --> D[会话表]
    R --> E[变化记录]
    S -->|提交后| N[范围唤醒]
    Q[订阅读取] --> E
    Q -->|鉴权和读取| S
```

| 位置 | 负责 | 禁止跨过的边界 |
| --- | --- | --- |
| `internal/container/container.go` | 组装仓储、服务、处理器和关闭逻辑 | 初始化期间不执行业务操作 |
| `internal/router`、`internal/handler` | 路由守卫、请求转换、错误码与流输出 | 不接收客户端指定的所有者作为授权依据 |
| `internal/application/service` | 判断意图、范围、版本冲突和操作重试 | 不依赖某个 Vue 组件是否挂载 |
| `internal/application/repository` | 使用同一个事务执行条件写入和追加事件 | 禁止在事务中等待模型、Redis 或客户端 |
| `internal/eventstore` | 按流追加、读取、清理和校验游标，当前已有类型草稿 | 不引用会话仓储来猜测对象权限 |
| `frontend/src` | API 负责请求，Store 合并数据，视图处理导航与展示 | 创建回执和事件不能各插一行 |

## 第二个业务怎样接入

先把会话创建和标题更新接入同一条事务追加路径，再让收件记录提供自己的对象 ID、归属、摘要读取和客户端合并方法。若两者确实重复组装，抽取最小的共同执行器。用构造函数注入依赖，启动时发现重名。现有 `internal/event` 继续承担进程内协作，持久事件可单独读取。

完成检查：让写入事件失败，会话也未保存；让唤醒失败，原记录仍可读；增加收件来源时，订阅层不需要增加页面分支。
