package event

type messageEvents struct {
	// Deleted 仅用于单条删除和会话回退；清空整场会话仍发 Session.MessageCleared。
	Deleted Signal[MessageDeletedData] `wk_event:"message.deleted"`
}

// MessageDeletedData 标识同一会话中已提交的删除，不携带消息正文或知识引用。
type MessageDeletedData struct {
	TenantID   uint64   // 会话所属租户，不能用当前执行者的租户替代。
	SessionID  string   // 已校验归属的会话 ID，限定本批消息的清理范围。
	OwnerID    string   // 会话记录中的实际拥有者；旧会话可能为空。
	MessageIDs []string // 非空只读列表；回退时按消息从早到晚排列。
}
