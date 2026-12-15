# 06.S04 服务端事件与订阅

v1.0 · 状态：目标设计，待实现 · [总目录](../../../README.md) · [同步路线](../01-multi-platform-sync.md) · [存储](03-storage.md) · [协议](02-protocol.md) · [客户端](05-client.md)

## 接到现有入口

在 `internal/router/routes_chat.go` 的 `RegisterSessionRoutes` 里，从传入的 `/api/v1` 路由组挂 `GET /workspace/events` 和 `GET /sync/changes`。两者沿用 Viewer 检查，1A 还要求有效网页用户和当前空间成员资格，拒绝匿名、API Key 和渠道身份。保留 `internal/handler/session/stream.go` 的 `ContinueStream` 供单轮回复使用。

`internal/handler/session/session_events.go` 负责参数、状态码和刷流。`internal/application/service/` 负责鉴权、过滤和查询。`internal/eventstore/` 只读写流与游标。建议接入以下方法：

```go
// WorkspaceEvents 先校验起点，再建立当前主体的工作空间流。
func (h *Handler) WorkspaceEvents(c *gin.Context)

// SyncChanges 返回会话主题的一页最新可见状态。
func (h *Handler) SyncChanges(c *gin.Context)

// Subscribe 按提交顺序调用 emit，连接取消或写失败即退出。
func (s *sessionService) Subscribe(ctx context.Context, from eventstore.Cursor, emit func(eventstore.Event, string) error) error
```

`cursor.go` 的 `CursorManager` 应签发可跨实例校验的不透明令牌。内容绑定用途、主体、空间、流标识、主题集、已扫描位置和期限。分页令牌另带固定上界。校验后与登录上下文逐项核对，拒绝换人、换空间、换主题或把页令牌当作流游标。校验当前权限优先于读取历史。

```mermaid
flowchart TD
    A[认证并核对游标] --> B{仍在保留范围内}
    B -->|否| C[开流前返回 410]
    B -->|是| D[登记唤醒并按序查库]
    D --> E{有待扫描记录}
    E -->|有| F[核对当前权限和事件归属]
    F --> G[逐帧发送或过滤后发 checkpoint]
    G --> D
    E -->|无| H[等待唤醒或定时追读]
    H --> D
    H -->|取消或撤权| I[注销并释放连接]
```

## 建连和持续读取

```http
GET /api/v1/workspace/events?cursor=cA HTTP/1.1
Authorization: Bearer <token>
Accept: text/event-stream

HTTP/1.1 200 OK
Content-Type: text/event-stream
Cache-Control: no-cache
X-Accel-Buffering: no

id: cB
event: session.created
data: {"event_id":"e1","type":"session.created","schema_version":1,"occurred_at":"2026-12-15T08:00:00Z","subject":{"type":"session","id":"s7","version":"1"},"data":{}}

id: cC
event: checkpoint
data: {}

```

1. 在发送 200 前核对流头，坏参数返回 400，登录失效 401，越界访问 403，过期返回 `410 {"code":"cursor_expired","request_id":"r9"}`。先登记唤醒，再从游标之后读首批，覆盖列表返回至建连之间的写入。每批结束释放读事务，等待期间不占数据库连接。
2. 按 `seq` 升序扫描。先匹配事件可见范围和所属人，再按当前网页列表规则批量核对。删除按删除前范围和现有授权判断。发帧前再查登录和撤权状态，失权立即关闭，禁止发出待写 ID。查询失败与无权分开处理，失败不能推进。映射 `event.go` 到[协议帧](02-protocol.md)，只暴露引用，版本转字符串。
3. 每个业务帧的 `id` 只覆盖已检查的前缀。尾部还有过滤项时发送 `checkpoint`，全批不可见也能推进。帧以空行结束并 `Flush`。写入超时、请求取消或流中发现过期时断开，重连再返回 HTTP 错误。客户端用最后成功应用的位置续接。
4. 提交后本机唤醒，跨实例用 Redis 通知流标识。每条连接只保留一个待唤醒信号。空闲时建议每 15 秒发 `: ping` 并查流头，信号丢失仍能追读。限制每人连接数及写超时，慢连接断开后按库中记录补收。

## 批量恢复与验证

`GET /api/v1/sync/changes?resource=session&since=cA&limit=100` 首次固定上界，后续用 `page_token`。限制单页扫描量，按连续原始区间过滤后再按 ID 合并。一次读取最新授权行及删除依据。行可比上界新，但游标只到本页扫描末位。无法确认移除时中止该页并重试，禁止跳过。会话页不能替其他主题确认进度。

验证断开 Redis、服务重启、连续隐藏两批和发送中途退出。对照事件 ID、发送延迟、追读落后量和关闭原因，确认无授权泄露、无连接残留。日志不记录令牌或会话内容。
