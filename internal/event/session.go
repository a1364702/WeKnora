package event

// 会话原件提交后的业务事件，与单轮回答中的 EventSessionTitle 分开。
const (
	EventSessionCreated EventType = "session.created"
	EventSessionUpdated EventType = "session.updated"
	EventSessionDeleted EventType = "session.deleted"
)

// SessionChange 保留会话来源线索，供业务适配判断是否通知网页端。
type SessionChange struct {
	ResourceChange
	Web    bool // 普通网页会话候选。
	Legacy bool // 来源字段为空，需核对历史渠道映射。
}
