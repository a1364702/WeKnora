package service

import (
	"context"

	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// sessionEvents 只在会话写入提交后使用，普通新建和分支共用同一条通知路径。
type sessionEvents struct {
	bus *event.EventBus
}

func (s sessionEvents) Created(ctx context.Context, session *types.Session) {
	s.emit(ctx, event.EventSessionCreated, session, session.Version, nil)
}

func (s sessionEvents) Updated(ctx context.Context, session *types.Session, fields ...string) {
	s.emit(ctx, event.EventSessionUpdated, session, session.Version, fields)
}

// Invalidate 通知客户端回查置顶和活跃时间等影响列表排序的属性。
func (s sessionEvents) Invalidate(ctx context.Context, session *types.Session, fields ...string) {
	s.emit(ctx, event.EventSessionUpdated, session, 0, fields)
}

func (s sessionEvents) Deleted(ctx context.Context, session *types.Session) {
	s.emit(ctx, event.EventSessionDeleted, session, session.Version, nil)
}

func (s sessionEvents) emit(
	ctx context.Context, action event.EventType, session *types.Session, version int64, fields []string,
) {
	legacy := session.OwnerAuthSource == ""
	change := event.SessionChange{
		ResourceChange: event.ResourceChange{
			Resource: event.Resource{
				Type:     "session",
				ID:       session.ID,
				Version:  version,
				TenantID: session.TenantID,
				OwnerID:  session.UserID,
			},
			Fields: fields,
		},
		Legacy: legacy,
		Web: session.Kind == "" &&
			(session.OwnerAuthSource == types.AuthSourceWeb || legacy) &&
			!types.SessionRequiresAdminConsoleRead(session, session.IMPlatform),
	}
	s.bus.EmitAfterCommit(ctx, event.Event{Type: action, SessionID: session.ID, Data: change})
}

// SessionResourceSource 只向网页端同步普通会话。历史记录可能没有来源标记，查询失败时停止投递。
func SessionResourceSource(sessions interfaces.SessionRepository) event.ResourceSource {
	return event.ResourceSource{
		Created: event.EventSessionCreated,
		Updated: event.EventSessionUpdated,
		Deleted: event.EventSessionDeleted,
		Resolve: func(ctx context.Context, e event.Event) (event.ResourceChange, bool, error) {
			change, ok := e.Data.(event.SessionChange)
			if !ok || !change.Web || change.OwnerID == "" || change.TenantID == 0 {
				return event.ResourceChange{}, false, nil
			}
			if change.Legacy {
				platform, err := sessions.GetIMPlatform(ctx, change.TenantID, change.ID)
				if err != nil || platform != "" {
					return event.ResourceChange{}, false, err
				}
			}
			return change.ResourceChange, true, nil
		},
	}
}
