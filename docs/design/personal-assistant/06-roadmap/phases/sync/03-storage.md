# 06.S03 数据库与变化记录

v1.0 · 状态：目标设计，待实现 · [总目录](../../../README.md) · [同步路线](../01-multi-platform-sync.md) · [协议](02-protocol.md) · [订阅](04-server.md)

## 两套迁移，一套顺序

在 `migrations/versioned/` 和 `migrations/sqlite/` 分别取下一个可用编号，成对编写 `session_sync.up.sql`、`session_sync.down.sql`。对照 PostgreSQL 的 `000039_session_user_id_and_pin.up.sql` 和 SQLite 的 `000039_session_kind.up.sql`，保留已有归属、置顶和类型索引。先扩表，再让所有写入实例接入，最后开放快照与订阅。混用旧写入端时无法保证每次修改都有事件。

| 表 | 字段、约束和读取方式 |
| --- | --- |
| `sessions` | 增加 `version BIGINT NOT NULL DEFAULT 1`。旧行从 1 开始，初始列表直接读取，无须补造创建事件。每次影响列表的有效写入递增一次，软删也递增。 |
| `event_stream_heads` | 主键 `(tenant_id,scope_type,scope_id)`，空间流取 `workspace` 和空间 ID，会话流取 `session` 和会话 ID。`last_seq` 为已提交上界，`floor_seq` 为已清掉的末位，初值都为 0。 |
| `workspace_events` | 主键 `(tenant_id,seq)`；`event_id` 唯一。存 `operation_id,type,schema_version,occurred_at,subject_type,subject_id,subject_version,visibility,user_id,data`。索引 `(tenant_id,subject_type,seq)` 支持单主题补收，`(tenant_id,occurred_at,seq)` 辅助清理。 |
| `session_events` | 主键 `(tenant_id,session_id,seq)`；`event_id` 唯一。复用事件元数据和对象引用，另存可空 `run_id`，建 `(tenant_id,session_id,run_id,seq)` 索引。1C 跨轮连续追加，1A 不写消息片段。 |

空间、会话和用户列沿用现表类型。PostgreSQL 用 `BIGINT`、`TIMESTAMPTZ`、`JSONB`；SQLite 用 64 位 `INTEGER`、统一 UTC 时间文本和 JSON 文本。Go 内部序号及版本用 `int64`，对外用十进制字符串。事件保留删除前的归属和可见范围，禁止级联删除抹掉补收依据。网页私有事件只存变动字段名，空归属不扩大可见范围。创建去重表见[会话创建](06-create.md)。

## 跟随业务事务分配序号

在 `internal/eventstore/store.go` 补齐现有 `EventStore`，复用 `event.go` 的 `Event`、`StreamScope`。建议签名如下，调用者传入业务事务，追加函数不自行提交。

```go
// Append 在调用方事务内推进流头并写入一条变化，返回流内序号。
func (s *EventStore) Append(ctx context.Context, tx *gorm.DB, e Event) (int64, error)

// ReadPage 只读取指定流在开闭区间内的连续记录，边界与记录共用视图。
func (s *EventStore) ReadPage(ctx context.Context, tx *gorm.DB, q EventQuery) (EventPage, error)
```

```mermaid
flowchart TD
    A[开启业务事务] --> B[校验归属并写会话版本]
    B --> C[初始化并更新本流流头]
    C --> D[用新序号插入事件]
    D --> E{提交成功}
    E -->|是| F[唤醒读者]
    E -->|否| G[行和流头一起撤销]
```

1. `internal/application/repository/session.go` 在写入前锁定目标，批量按 ID 排序。条件未命中或值不变时不占序号。需要同时写两条流时，先空间、再按会话 ID 排序，用同一 `operation_id` 关联，每条事件独立编号。
2. 在同一个 `tx` 内执行 `INSERT ... ON CONFLICT DO NOTHING` 确保流头存在，再按完整主键 `UPDATE ... SET last_seq=last_seq+1`，随后读回该值并插入事件。PostgreSQL 对同一个流头的更新互相等待直到提交。SQLite 在写事务开头取得写权，遇 `SQLITE_BUSY` 有限退避后重试整个事务。事务内不调用模型或网络。
3. 任一步失败都把错误交回外层。只有最外层 `Transaction` 成功返回才通知。验证两个并发写者：甲拿到 41 暂停，乙不能提前发布 42；甲放弃后乙应取得 41。关掉通知后仍能从 40 查到乙。

## 读取和清理

PostgreSQL 用只读 `REPEATABLE READ`，SQLite 在同一连接开启读事务。把 `QueryPaged` 内两次 `r.db` 查询改为使用传入的 `tx`，同时取流头，缺行视为 0。按 `seq > after AND seq <= upper ORDER BY seq` 读取，限制每批条数。

`retention.go` 只裁掉已过保留期的连续前缀，保护活跃与挂起会话。删除记录和推进 `floor_seq` 同事务完成。位置等于下界仍可读，小于下界返回 `410 cursor_expired`。在两种数据库分别验证旧库升级、空库首写、事件插入失败、清理与翻页并发。降级前停用新读写，逆序撤销新增索引、表和列，保留会话正文与归属。
