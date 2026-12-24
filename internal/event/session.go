package event

type sessionEvents struct {
	Created        Signal[SessionChange] `wk_event:"session.created"`
	Updated        Signal[SessionChange] `wk_event:"session.updated"`
	Deleted        Signal[SessionChange] `wk_event:"session.deleted"`
	MessageCleared Signal[SessionChange] `wk_event:"session.message_cleared"`
}

// SessionChange 保留会话来源线索，供业务适配判断是否通知网页端。
type SessionChange struct {
	ResourceChange
	Web    bool // 普通网页会话候选。
	Legacy bool // 来源字段为空，需核对历史渠道映射。
}
