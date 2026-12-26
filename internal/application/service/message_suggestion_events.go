package service

import (
	"context"

	"github.com/Tencent/WeKnora/internal/event"
)

func (s *messageSuggestionService) registerEvents() {
	s.events.Session.MessageCleared.On(s.clearSessionSuggestions)
	s.events.Session.Deleted.On(s.clearSessionSuggestions)
}

func (s *messageSuggestionService) clearSessionSuggestions(
	ctx context.Context, data event.SessionEventData,
) error {
	return s.repo.DeleteBySessionID(ctx, data.TenantID, data.SessionID)
}
