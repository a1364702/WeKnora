package event

type sessionEvents struct {
	Created Signal[SessionEventData] `wk_event:"session.created"`
	Updated Signal[SessionEventData] `wk_event:"session.updated"`
	// Deleted 按租户和实际所有者分批发布，单条也用同一入口。各订阅者只读共享切片。
	Deleted Signal[[]SessionEventData] `wk_event:"session.deleted"`
	// MessageCleared 仅发布清空时实际删除的非空消息批次，不代表会话来源或版本变化。
	MessageCleared Signal[MessageDeletedData] `wk_event:"session.message_cleared"`
}

// SessionEventData 标识事件所属的会话和租户，不携带会话实体。
type SessionEventData struct {
	SessionID string // 本次提交的会话 ID，分支使用新会话 ID。
	TenantID  uint64 // 会话所属租户，零值表示归属不明。
	OwnerID   string // 实际拥有者，不是代为操作的账号；历史行可能为空。
	Version   int64  // 写入后的真实内容版本，置顶和活跃时间变更不递增。
	OrderOnly bool   // 仅用于 Updated，表示本次只改变列表排序相关状态。
	Source    string // 普通会话的已核实来源；特殊会话、旧行或来源不明时为空。
}
