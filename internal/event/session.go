package event

import sessionv1 "github.com/Tencent/WeKnora/internal/gen/weknora/session/v1"

type sessionEvents struct {
	Created Signal[SessionEventData] `wk_event:"session.created"`
	Updated Signal[SessionEventData] `wk_event:"session.updated"`
	// RunStatusChanged 只描述本轮运行进度，不修改会话摘要版本。
	RunStatusChanged Signal[SessionRunEventData] `wk_event:"session.run_status_changed"`
	// Deleted 按租户和实际所有者分批发布，单条也用同一入口。各订阅者只读共享切片。
	Deleted Signal[[]SessionEventData] `wk_event:"session.deleted"`
	// MessageCleared 仅发布清空时实际删除的非空消息批次，不代表会话来源或版本变化。
	MessageCleared Signal[MessageDeletedData] `wk_event:"session.message_cleared"`
}

// SessionScope 仅描述会话归属和来源，供不同事件共用同一套投递权限判断。
type SessionScope struct {
	SessionID string // 本次提交的会话 ID，分支使用新会话 ID。
	TenantID  uint64 // 会话所属租户，零值表示归属不明。
	OwnerID   string // 实际拥有者，不是代为操作的账号；历史行可能为空。
	Source    string // 普通会话的已核实来源；特殊会话、旧行或来源不明时为空。
}

// SessionEventData 描述会话创建、更新或删除后的摘要变化。
type SessionEventData struct {
	SessionScope       // 取自实际写入记录的会话范围。
	Version      int64 // 写入后的真实内容版本，置顶和活跃时间变更不递增。
	OrderOnly    bool  // 仅用于 Updated，表示本次只改变列表排序相关状态。
}

type SessionRunEventData struct {
	SessionScope                                  // 由会话服务核实，调用方提供的范围不参与投递。
	UserMessageID      string                     // 本轮用户消息 ID。
	AssistantMessageID string                     // 对应的助手消息 ID。
	Status             sessionv1.SessionRunStatus // 本轮运行状态，未指定或未知的值不能投递。
	Revision           int64                      // 会话运行状态版本。
}
