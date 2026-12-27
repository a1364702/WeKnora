package service

import (
	"context"
	"errors"

	"github.com/Tencent/WeKnora/internal/event"
)

func (s *messageSuggestionService) registerEvents() {
	s.events.Message.Deleted.On(s.clearMessageSuggestions)
	s.events.Session.MessageCleared.On(s.clearMessageSuggestions)
	s.events.Session.Deleted.On(s.clearDeletedSessionSuggestions)
}

func (s *messageSuggestionService) clearMessageSuggestions(ctx context.Context, data event.MessageDeletedData) error {
	return s.repo.DeleteByMessageIDs(ctx, data.TenantID, data.SessionID, data.MessageIDs)
}

func (s *messageSuggestionService) clearDeletedSessionSuggestions(ctx context.Context, data []event.SessionEventData) error {
	if len(data) == 0 {
		return nil
	}
	// 建议表不存拥有者，合并查询前须确保整批归属一致；旧会话允许空拥有者。
	ids := make([]string, 0, len(data))
	for _, row := range data {
		if row.TenantID != data[0].TenantID || row.OwnerID != data[0].OwnerID {
			return errors.New("cannot clear suggestions for mixed session owners or tenants")
		}
		ids = append(ids, row.SessionID)
	}
	return s.repo.DeleteBySessionIDs(ctx, data[0].TenantID, ids)
}
