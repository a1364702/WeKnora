package service

import (
	"context"
	"slices"
	"time"

	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
)

// 会话归属取自实际写入的记录，代为操作的用户可能与拥有者不同。
func sessionEventData(session *types.Session) event.SessionEventData {
	data := event.SessionEventData{
		SessionID: session.ID,
		TenantID:  session.TenantID,
		OwnerID:   session.UserID,
		Version:   session.Version,
	}
	if session.Kind == "" && !types.SessionRequiresAdminConsoleRead(session, session.IMPlatform) {
		data.Source = session.OwnerAuthSource
	}
	return data
}

// 更新和软删除的 RETURNING 不含 IM 关联。历史映射（包括已清除的）仍排除在网页列表之外。
// 查证失败只禁止网页通知，已提交的删除仍要通知其他业务订阅者。
func (s *sessionService) verifySessionSources(ctx context.Context, batch []event.SessionEventData) {
	var ids []string
	for _, data := range batch {
		if data.Source == types.AuthSourceWeb {
			ids = append(ids, data.SessionID)
		}
	}
	if len(ids) == 0 {
		return
	}

	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	im, err := s.sessionRepo.GetIMSessionIDs(ctx, batch[0].TenantID, ids)
	if err != nil {
		logger.Warnf(ctx, "Cannot verify committed session origin: %v", err)
	}
	for i, data := range batch {
		if data.Source == types.AuthSourceWeb && (err != nil || im[data.SessionID]) {
			batch[i].Source = ""
		}
	}
}

// 排序变化不是内容修改，保留实际版本，交给各订阅者判断是否需要处理。
func (s *sessionService) emitSessionUpdated(ctx context.Context, row *types.Session, orderOnly bool) {
	batch := []event.SessionEventData{sessionEventData(row)}
	s.verifySessionSources(ctx, batch)
	batch[0].OrderOnly = orderOnly
	s.events.Session.Updated.EmitAfterCommit(ctx, batch[0])
}

// 删除只能依据实际提交的记录。分组后供协作、消息建议和同步共用，避免逐条查来源与成员权限。
func (s *sessionService) emitSessionsDeleted(ctx context.Context, rows []*types.Session) {
	byOwner := make(map[string][]event.SessionEventData)
	for _, row := range rows {
		byOwner[row.UserID] = append(byOwner[row.UserID], sessionEventData(row))
	}
	for _, group := range byOwner {
		// 给批量清理中的租户、状态等绑定参数留出空间，不超过 SQLite 参数限制。
		for batch := range slices.Chunk(group, 400) {
			s.verifySessionSources(ctx, batch)
			s.events.Session.Deleted.EmitAfterCommit(ctx, batch)
		}
	}
}
