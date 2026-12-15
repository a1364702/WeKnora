# 05.03 API 与通信协议

v1.0 · L2 目标设计 · [总目录](../README.md) · [原技术方案](../../multi-device-session-execution-technical-plan.md) · [同步详细协议](../06-roadmap/phases/sync/02-protocol.md)

用户按一次发送，断线重连三次，应看到同一轮结果。命令表达意图，查询读当前状态，事件告知变化，设备控制负责执行。每条通道独立鉴权。

```mermaid
sequenceDiagram
    participant A as 发起端
    participant S as 服务端
    participant B as 观察端
    B->>S: 列表查询
    S-->>B: 可见数据与游标
    B->>S: 续接工作空间订阅
    A->>S: 创建并携带本次请求标识
    S-->>B: 会话 ID 与版本
    S-->>A: 已创建及正式 ID
    B->>S: 读取最新会话
    S-->>B: 当前可见状态
```

| 通道 | 合同与边界 |
| --- | --- |
| HTTP 操作 | 已有 `POST /api/v1/sessions`，拟加 `client_request_id`。同一主体、空间及动作下重试相同意图复用结果；同键不同参数返回 409。更新携带预期业务版本。 |
| HTTP 查询 | 复用 `GET /api/v1/sessions?source=web` 与 `GET /api/v1/sessions/:id`；增加同视图游标、对象版本和按权限裁剪的摘要。分页令牌只翻页，不用来重连。 |
| 工作空间 SSE | 新增 `/api/v1/workspace/events`。`session.created`、`session.updated`、`session.deleted` 携带对象引用。收到变化后按 ID 读取，多条可合并。 |
| 会话 SSE | 新增 `/api/v1/sessions/:id/snapshot` 和 `/events` 子路径。片段有序、终态可重读。旧客户端仍走单轮请求。 |
| 执行连接 | 后续使用独立设备 WebSocket，校验设备身份、租约和派发标识。用户看到的是服务端确认后的业务状态。 |

内部序号和业务版本可用整数；新增同步协议中的大整数按十进制字符串传输，前端不能按字符串字典序比较。SSE `id` 作为不透明游标原样传回，和 `event_id` 分开。`schema_version` 描述事件格式。

客户端用稳定的错误码区分认证失效、禁止访问、版本冲突、过期游标和可重试故障。日志用 `request_id` 定位问题，响应不暴露其他空间对象。新增可选字段保留旧语义；未知且相关的事件版本通过重取当前视图恢复，不能按旧格式覆盖数据。
