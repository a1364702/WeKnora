# 05.03 API 与通信协议

v1.0 · L2 目标设计 · [总目录](../README.md) · [原技术方案](../../multi-device-session-execution-technical-plan.md) · [同步详细协议](../06-roadmap/phases/sync/02-protocol.md)

用户按一次发送，断线重连三次，应看到同一轮结果。命令表达意图，查询读当前状态，事件告知变化，设备控制负责执行。每条通道独立鉴权。

```mermaid
sequenceDiagram
    participant A as 发起端
    participant S as 服务端
    participant B as 观察端
    B->>S: GET /api/v1/sync/events
    S-->>B: ready（data.connection_id）
    B->>S: 查询当前会话列表
    A->>S: 创建并携带本次请求标识
    S-->>B: 提交后通知，B 暂存 ID 与版本
    S-->>A: 已创建及正式 ID
    S-->>B: 返回列表，B 按 ID 和版本合并
    B->>S: 按需读取最新会话
    S-->>B: 当前可见状态
```

| 通道 | 合同与边界 |
| --- | --- |
| HTTP 操作 | 已有 `POST /api/v1/sessions`，拟加 `client_request_id`。同一租户、账号及动作下重试相同意图复用结果；同键不同参数返回 409。更新携带预期业务版本。 |
| HTTP 查询 | 复用 `GET /api/v1/sessions?source=web` 与 `GET /api/v1/sessions/:id`；返回对象版本和按权限裁剪的摘要。分页令牌只翻页。 |
| 公共 SSE | 每个客户端为每个登录账号自动建立一条 `GET /api/v1/sync/events`，默认接收个人变化。收到 `ready` 及 `data.connection_id` 后再查当前列表，查询期间缓存 `session.created`、`session.updated`、`session.deleted`，按 ID 和版本合并。 |
| 关注集 | 打开或关闭共享空间、增减高频资源时，客户端自动 `PUT /api/v1/sync/connections/:id/subscriptions`。`:id` 取自本次 `ready`，每次提交递增的 `revision` 和完整的 `workspaces`、`resources`。服务端校验连接归属与权限，旧修订不能覆盖新集合。新增关注生效后再查现状。模块只用本地 `on`。 |
| 会话 SSE（1C） | 按需独立连接 `GET /api/v1/sessions/:id/events`，收到该流的 `ready` 后再查 `GET /api/v1/sessions/:id/snapshot`。暂存查询期间的片段，按消息 ID、段 ID 和段序号合并；跳号重取快照。保留现有单轮流和按消息续流。 |
| 执行连接 | 后续使用独立设备 WebSocket，校验设备身份、租约和派发标识。用户看到的是服务端确认后的业务状态。 |

业务提交成功后发布轻量通知，例如：

```json
{
  "event_id": "e-17",
  "type": "session.updated",
  "schema_version": 1,
  "occurred_at": "2026-12-17T09:00:00Z",
  "subject": { "type": "session", "id": "s-3", "version": "12" },
  "data": {}
}
```

`schema_version` 描述通知格式，`subject.version` 是十进制字符串，按数值比较。`data` 只带必要信息。发送前复核租户、账号权限和订阅，同一连接命中多个范围按 `event_id` 去重。通知不持久化，不提供历史回放、事件游标或 `changes` 接口。

客户端用稳定的错误码区分认证失效、禁止访问、版本冲突和可重试故障。日志用 `request_id` 定位问题，响应不暴露无权访问的对象。新增可选字段保留旧语义；未知且相关的事件版本通过重取当前视图恢复，不能按旧格式覆盖数据。
