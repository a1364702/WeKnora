package service

import (
	"context"

	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/types"
)

// emitSessionUpdated 只为实际写入的文本字段提供前后值；回查通知不携带旧行。
func (s *sessionService) emitSessionUpdated(
	ctx context.Context, before, after *types.Session, fields ...string,
) {
	data := event.SessionEventUpdate{
		SessionEventData: event.SessionEventData{SessionId: after.ID, TenantID: after.TenantID},
		ChangedFields:    fields,
	}
	if before != nil {
		for _, field := range fields {
			switch field {
			case "title":
				data.UpdateFields = append(data.UpdateFields, types.Change[string]{Old: before.Title, New: after.Title})
			case "description":
				data.UpdateFields = append(data.UpdateFields, types.Change[string]{Old: before.Description, New: after.Description})
			}
		}
	}
	s.events.Session.Updated.EmitAfterCommit(ctx, data)
}
