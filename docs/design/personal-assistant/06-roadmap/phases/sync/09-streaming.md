# 06.S09 AI 流式运行同步

v1.0 · 状态：1C 目标设计，待实现 · [总目录](../../../README.md) · [同步路线](../01-multi-platform-sync.md) · [消息内容](08-messages.md) · [协议](02-protocol.md) · [断线恢复](10-recovery.md)

## 一次发送只启动一轮

1C 只接服务端对话。让 `internal/handler/session/qa.go` 的 `KnowledgeQA` 和 `AgentQA` 共用运行创建逻辑。建议在 `internal/application/service/session.go` 增加 `StartRun`，从登录上下文核对空间、会话归属和发送权限。模型调用放在事务外，观察页断开不能取消运行。

```http
POST /api/v1/sessions/s7/runs HTTP/1.1
Content-Type: application/json

{"client_request_id":"k1","query":"周末去哪","target":{"kind":"server"},"project_id":null}

HTTP/1.1 202 Accepted

{"success":true,"data":{"run_id":"r1","user_message_id":"u1","assistant_message_id":"a1","status":"queued"}}
```

先锁会话，查 `session_runs` 唯一键 `(session_id,client_request_id)`。同键同参返回原运行，改了输入或目标返回 `409 idempotency_conflict`。新键遇到未结束的轮次返回 `409 run_already_active`。空闲才写两条消息和运行，提交后通知观察者。执行者条件更新 `queued` 为 `running`，只有命中者启动。服务重启可再取排队项，已启动的轮次不能盲目重跑。

```mermaid
flowchart TD
    A[提交运行和助手占位] --> B[排队]
    B --> C[服务端执行]
    C --> D[保存片段并通知两端]
    D --> C
    C --> E[等待用户确认]
    E -->|首个有效决定| C
    C --> F[写最终消息、步骤和终态]
    F --> G[两端以正式全文替换临时段]
    C -->|观察页关闭| H[仅释放该订阅]
```

## 让两端拼出相同的回答

在 `internal/handler/session/agent_stream_handler.go` 的 `handleFinalAnswer` 和快答输出处，把同段连续文字合成小批，更新运行快照中的内容和末序号后再发送。遇到工具、确认或结束先提交缓冲文字。账号公共连接只发 `run.queued/started/waiting/finished` 摘要。会话详情流就绪后先查快照，重连时按当前状态初始化。以下会话帧的 `data` 使用 `AnswerDelta` 类型。

```text
event: answer.delta
data: {"event_id":"e8","type":"answer.delta","schema_version":1,"occurred_at":"2026-12-15T08:00:06Z","subject":{"type":"message","id":"a1","version":"1"},"data":{"run_id":"r1","message_id":"a1","segment_id":"p1","seq":"2","text":"公园"}}

```

1. `frontend/src/composables/useChatStreamHandler.ts` 接收已去重的帧。以消息、片段类型和段 ID 定位文字，段内 `seq` 从 `"1"` 开始，按整数比较。完整行的版本可在多帧间保持不变。已有「去」和序号 1 时，收到两次上例只显示「去公园」。直接收到 3 则暂停推进，从[快照](08-messages.md)恢复每段文字及末序号，再接流。
2. `thinking.delta` 只发策略允许展示的内容。`tool.started/progress/finished` 按 `tool_call_id` 更新一张卡。`prompt.raised` 进入 `awaiting_input`，两端提交时复查操作权限，只有首次从待处理转出的决定生效。`prompt.resolved` 关闭同一 `prompt_id`，继续原轮。状态变化发 `run.status_changed`，离开页面只停观察。
3. `handleComplete` 和快答的 `completeAssistantMessage` 共用收尾事务。按运行 ID 限定非终态行，提交步骤、助手全文、递增版本和运行终态，成功后发布 `message.updated` 和运行变化。成功为 `completed`，失败为 `failed`。沿用 `internal/handler/session/stream.go` 的 `StopSession`，新增 `run_id` 核对原轮，确认停止才记 `cancelled`，执行结果不明记 `interrupted`。

## 完成条件

先接运行占用，再接片段和确认，最后接收尾。A 发送后关页，B 在完成前看到首段。A 重开用 `GET /api/v1/runs/r1` 核对状态。重复确认、重发 `k1` 和重复收尾后仍只有一个 `a1`，两端全文与历史一致。设备执行留到[阶段 8](../08-execution.md)。
