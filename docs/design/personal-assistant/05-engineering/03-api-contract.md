# 05.03 API 与通信协议

v1.0 · L2 目标设计 · [总目录](../README.md) · [原技术方案](../../multi-device-session-execution-technical-plan.md) · [同步详细协议](../06-roadmap/phases/sync/02-protocol.md) · [阶段进度](../06-roadmap/phases/01-multi-platform-sync.md)

用户按一次发送，断线重连三次，应看到同一轮结果。命令表达意图，查询读当前状态，事件告知变化，设备控制负责执行。每条通道独立鉴权。

```mermaid
sequenceDiagram
    participant A as 发起端
    participant S as 服务端
    participant B as 观察端
    B->>S: WebSocket /api/v1/realtime/connect
    B->>S: 可先查会话列表
    B->>B: SDK 触发 connected
    B->>S: 重查列表校准
    A->>S: POST /api/v1/sessions
    S->>S: 提交后发进程内会话信号
    S-->>A: 已创建及正式 ID
    opt 属于普通网页会话且仍有权限
        S-->>B: Event 携带 Invalidation，目标为 SessionInfoKey
        B->>S: 按需重查列表
        S-->>B: 当前可见状态
    end
```

| 通道 | 合同与边界 |
| --- | --- |
| HTTP 创建 | `POST /api/v1/sessions` 本人普通网页会话可带 `client_request_id`。同租户同账号同键同参重放原始 201，异参返回 409，原会话已删除返回 404。详见 [S06](../06-roadmap/phases/sync/06-create.md)。 |
| HTTP 编辑 | `PUT /api/v1/sessions/:id` 分别提交标题、描述的 `old` 和 `new`。当前值等于 `old` 才改，等于 `new` 无需改，否则返回 409 和冲突字段当前值。不用整行版本判冲突。 |
| HTTP 查询 | `GET /api/v1/sessions?source=web` 查列表，`GET /api/v1/sessions/:id` 查详情。会话 `version` 为十进制字符串，按整数比较。 |
| 网页回答恢复 | `GET /api/v1/messages/:session_id/load?limit=20` 的 `data` 仍是消息数组。最新页顶层 `active_assistant_message_id` 为字符串，仅返回本人当前租户普通网页会话中，本实例登记、本页可读、未完成且未等待确认的助手 ID。空串表示未命中，不能据此判定生成失败。带 `before_time` 的历史页省略该字段。旧客户端可忽略它；先更新服务端，再上线[重连核对](../06-roadmap/phases/sync/10-recovery.md)。 |
| 账号连接 | Centrifuge WebSocket `/api/v1/realtime/connect`。服务端仅订阅 `account:<userId>` 和核权后的 `account:<userId>:tenant:<tenantId>`。列表可先查，首次连接和重连收到 `connected` 后再校准。 |
| 关注集（目标） | 打开空间、按需观察资源时汇总关注范围，服务端核权后生效。当前没有提交关注集的 PUT 接口，模块只在本地监听。 |
| 会话详情 SSE（1C 提案） | 按需独立连接 `GET /api/v1/sessions/:id/events`，收到该流的 `ready` 后再查 `GET /api/v1/sessions/:id/snapshot`。按消息 ID、段 ID 和段序号合并，跳号重取快照。现有单轮 SSE 和按消息续流仍保留。 |
| 执行连接 | 后续使用独立设备 WebSocket，校验设备身份、租约和派发标识。用户看到的是服务端确认后的业务状态。 |

以下是会话更新的 Protobuf 示例，展开了两层 `Any`。接入状态见[施工单](../06-roadmap/phases/01-multi-platform-sync.md)。

```textproto
event_id: "e-17"
payload {
  [type.googleapis.com/weknora.sync.v1.Invalidation] {
    target {
      [type.googleapis.com/weknora.session.v1.SessionInfoKey] { session_id: "s-3" }
    }
    version: 12
  }
}
```

客户端按 [Event](../../../../proto/weknora/realtime/v1/event.proto) 的 `event_id` 短期去重，按 `payload` 的 `Any.type_url` 分发。创建和更新按 Key 回查，删除由 `payload` 直接携带 `SessionDeleted`。版本规则和删除示例见 [S02](../06-roadmap/phases/sync/02-protocol.md)。通知不提供历史回放、事件游标或 `changes` 接口。

客户端用稳定的错误码区分认证失效、禁止访问、字段冲突和可重试故障。日志用 `request_id` 定位问题，响应不暴露无权访问的对象。新增可选字段保留旧语义；未知消息或损坏帧直接忽略，不覆盖当前数据。
