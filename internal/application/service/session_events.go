package service

import (
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/types"
)

// 会话归属取自实际写入的记录，代为操作的用户可能与拥有者不同。
func sessionEventData(session *types.Session) event.SessionEventData {
	return event.SessionEventData{
		SessionID: session.ID,
		TenantID:  session.TenantID,
		OwnerID:   session.UserID,
	}
}
