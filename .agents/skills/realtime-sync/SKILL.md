---
name: realtime-sync
description: 为 WeKnora 接入、修改或排查多端实时同步时使用。覆盖 Protobuf Key 失效通知、状态推送、SSE 增量或续流、事件投递权限、客户端订阅与重连。仅本地响应式更新或普通 HTTP 调用不需要此流程。
---

# WeKnora 实时同步接入

可单独使用，也可承接业务开发中的同步步骤。先按[仓库规则](../../../AGENTS.md)查业务实现、用例和活跃决策。只排查时，沿下列路径找到第一个不符合预期的环节；遵守用户指定的只读范围。

## 1. 定义用户应看到的结果

用一个具体场景确定触发操作、权威数据、允许接收的账号和空间、另一端是否正在查看、漏收后从哪里恢复。按[同步框架](../../../docs/design/personal-assistant/04-framework/03-sync.md)和 [S02 协议](../../../docs/design/personal-assistant/06-roadmap/phases/sync/02-protocol.md)核对现行能力。以能独立读取或更新的数据为单位选择表达方式：

| 接收端要做什么 | 方式 | 已有实现与边界 |
| --- | --- | --- |
| 重新查询当前可见内容 | 失效通知 `Invalidation` | [会话列表](../../../frontend/src/composables/useWebSessionList.ts)按 Key 回查。列表缺行可能来自排序或筛选，不能推断已删除。 |
| 用收到的值直接更新状态 | 状态推送 `State` | [会话运行状态](../../../frontend/src/composables/useSessionActivitySync.ts)按助手消息 ID 识别轮次。已确认的删除用 `SessionDeleted` 立即拦截旧回执。 |
| 依赖已有内容继续追加或合并 | 增量传输 `Delta` | [远端跟随](../../../frontend/src/composables/useRemoteSessionStream.ts)用 GET 读取[已有回答流](../../../internal/handler/session/stream.go)，观察端不能重新提交生成请求。 |

同一功能可以组合使用。在线通知可能丢失，重要业务以已保存的记录为准。明确哪些数据能回查，哪些仍缺恢复手段。[S09](../../../docs/design/personal-assistant/06-roadmap/phases/sync/09-streaming.md) 中的独立运行记录与片段协议包含待实施内容。

## 2. 确定协议与事件

1. **定位数据。** `realtime.Target` 指定接收账号和租户；`Invalidation.target` 封装[业务 Key](../../../proto/weknora/session/v1/session.proto)。复合键使用具名字段。校验必填 ID，集合失效需明确范围。客户端查询还须隔离账号、空间、授权和筛选条件。
2. **定义契约。** 查 `proto/weknora/<模块>/v1/`，按需复用或新增消息。跨端含义一致的枚举直接复用生成类型，外发前拒绝无效值。协议变更核对字段编号、默认值、版本兼容及两端部署顺序；在仓库根目录运行 `npm --prefix frontend run proto`，检查 `internal/gen/` 与 `frontend/src/gen/` 的生成差异，禁止手改生成物。
3. **发布业务事实。** 优先复用已有 `Signal[T]`。参考[事件定义](../../../internal/event/session.go)和[会话发布](../../../internal/application/service/session_events.go)，用可信记录确定归属。依赖写入结果的通知在成功提交后调用 `EmitAfterCommit`，该方法本身不提交事务。流开始通知要核对接流所需的记录是否已就绪。

## 3. 服务端核权与投递

按 [S04](../../../docs/design/personal-assistant/06-roadmap/phases/sync/04-server.md) 接入。参考[注册入口](../../../internal/application/service/sync.go)及[业务回调](../../../internal/application/service/sync_session.go)：

```go
info := realtime.Handle(s.publisher, s.sessionInfo)
s.events.Session.Created.On(info)
s.events.Session.Updated.On(info)
```

- 回调签名为 `func(context.Context, T) ([]realtime.Delivery, error)`。先核对来源、归属和可见范围，再按目标裁剪消息。账号级投递只适用于确实跨租户可见的数据。共享业务必须复查具体授权，不能照搬个人会话的拥有者规则。
- 无权或无需投递时返回空结果；授权查询失败时返回错误。批次只能在确认授权范围一致后复用判断。删除后无法再读原件时，用已提交删除记录核实原归属并检查当前接收资格。
- 失效回调返回 `realtime.Invalidate(target, key, version)`；状态回调返回包含 `Target`、`Message` 的 `Delivery` 列表。由 [Handle](../../../internal/realtime/handle.go) 处理超时和发送。回调返回错误会取消整批；发送单条失败时继续处理其他目标并汇总错误。
- 业务不直接序列化内部事件，不在公共发布器或分发器增加业务分支，不依赖在线投递保证必须完成的操作。

## 4. 客户端接收与恢复

按 [S05](../../../docs/design/personal-assistant/06-roadmap/phases/sync/05-client.md) 复用现有连接和 [Dispatcher](../../../frontend/src/realtime/dispatcher.ts)。业务使用生成的 Schema，按页面或工作空间的生命周期注册一次。

- **失效。** 用 [useInvalidation](../../../frontend/src/realtime/invalidation.ts)`(KeySchema, { initialize, invalidate })`。首次就绪和重连时校准；校验 Key，按需合并请求。只在同一访问范围、Key 类型和键值内比较版本。`0n` 直接回查，负值丢弃。写回前核对 `signal` 和当前访问范围。
- **状态。** 用 `const off = realtime.on(StateSchema, onState)` 和 `onScopeDispose(off)`。复用 Store 已有更新方法。先防本机回声和旧轮次覆盖，再处理未读、完成和取消。会话当前的 `revision` 只区分本轮开始与结束，不能充当跨轮版本。
- **增量。** 指定本轮 ID，明确回放起点、合并规则、缺口处理及终止条件。页面离开只终止本地读取。主动停止、失败、等待确认、正常完成要分别处理。重连或切换页面时丢弃过期结果。

## 5. 验证并交付

选与本次变更匹配的用例。新业务要覆盖自己的授权和消费逻辑，不能只跑公共框架用例。仓库根目录可运行以下已有参考用例：

```sh
go test -tags sqlite_fts5 ./internal/realtime ./internal/container -run '^(TestHandleDelivery|TestHandleCancellation|TestSyncServiceWebSessionPublication)$' -count=1
npm --prefix frontend test -- src/realtime/invalidation.test.ts src/composables/useSessionActivitySync.test.ts src/views/chat/sessionLoad.test.ts
```

重点核对允许接收、越权或撤权、重复与迟到、关闭或切换工作空间。涉及增量时再验证回放、停止和断线。条件允许时用两个独立客户端检查用户可见结果。按 [doc-standards](../doc-standards/SKILL.md) 更新必要说明，明确已验证路径和仍未覆盖的恢复场景。
