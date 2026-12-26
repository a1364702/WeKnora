package event

type sessionEvents struct {
	Created        Signal[SessionEventData] `wk_event:"session.created"`
	Updated        Signal[SessionEventData] `wk_event:"session.updated"`
	Deleted        Signal[SessionEventData] `wk_event:"session.deleted"`
	MessageCleared Signal[SessionEventData] `wk_event:"session.message_cleared"`
}

// SessionEventData 标识事件所属的会话和租户，不携带会话实体。
type SessionEventData struct {
	SessionID string // 会话ID
	TenantID  uint64 // 租户ID
	OwnerID   string // 会话拥有者
}
