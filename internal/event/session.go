package event

import "github.com/Tencent/WeKnora/internal/types"

type sessionEvents struct {
	Created        Signal[SessionEventData]   `wk_event:"session.created"`
	Updated        Signal[SessionEventUpdate] `wk_event:"session.updated"`
	Deleted        Signal[SessionEventData]   `wk_event:"session.deleted"`
	MessageCleared Signal[SessionEventData]   `wk_event:"session.message_cleared"`
}

// SessionEventData 标识事件所属的会话和租户，不携带会话实体。
type SessionEventData struct {
	SessionId string // 会话ID
	TenantID  uint64
}

// SessionEventUpdate 记录已写入的字段。UpdateFields 按 ChangedFields 中
// title、description 的顺序携带文本旧值和新值，其余字段只通知回查。
type SessionEventUpdate struct {
	SessionEventData
	ChangedFields []string
	UpdateFields  []types.Change[string]
}
