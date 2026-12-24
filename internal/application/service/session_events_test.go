package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type sessionEventMessageRepo struct {
	interfaces.MessageRepository
	err error
}

func (*sessionEventMessageRepo) GetKnowledgeIDsBySessionID(context.Context, string) ([]string, error) {
	return nil, nil
}

func (r *sessionEventMessageRepo) DeleteMessagesBySessionID(context.Context, string) error {
	return r.err
}

func TestSessionEventsPublishAfterSuccessfulWrites(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&types.Session{}))

	bus := event.NewEventBus()
	events, err := event.NewEvents(bus)
	require.NoError(t, err)
	svc := &sessionService{sessionRepo: repository.NewSessionRepository(db), events: events}
	var received []event.Event
	for _, kind := range []event.EventType{"session.created", "session.updated", "session.deleted", "session.message_cleared"} {
		bus.On(kind, func(_ context.Context, e event.Event) error {
			received = append(received, e)
			return nil
		})
	}
	ctx := context.WithValue(t.Context(), types.TenantIDContextKey, uint64(1))
	ctx = context.WithValue(ctx, types.UserIDContextKey, "alice")
	session, err := svc.CreateSession(ctx, &types.Session{TenantID: 1, UserID: "alice", Title: "Old title", Description: "Unchanged"})
	require.NoError(t, err)
	data := event.SessionEventData{SessionId: session.ID, TenantID: session.TenantID}
	require.Len(t, received, 1)
	require.Equal(t, events.Session.Created.EventType, received[0].Type)
	require.Equal(t, data, received[0].Data)

	update := types.SessionUpdate{
		ID: session.ID, TenantID: session.TenantID,
		Title:       &types.Change[string]{Old: "Old title", New: "New title"},
		Description: &types.Change[string]{Old: "Unchanged", New: "Unchanged"},
	}
	_, err = svc.UpdateSession(ctx, update)
	require.NoError(t, err)
	require.Len(t, received, 2)
	require.Equal(t, events.Session.Updated.EventType, received[1].Type)
	require.Equal(t, event.SessionEventUpdate{
		SessionEventData: data,
		ChangedFields:    []string{"title", "updated_at"},
		UpdateFields:     []types.Change[string]{*update.Title},
	}, received[1].Data)
	_, err = svc.UpdateSession(ctx, update)
	require.NoError(t, err)
	require.Len(t, received, 2)

	messageRepo := &sessionEventMessageRepo{err: context.Canceled}
	messages := &messageService{sessionRepo: svc.sessionRepo, messageRepo: messageRepo, events: events}
	require.ErrorIs(t, messages.ClearSessionMessages(ctx, session.ID), context.Canceled)
	require.Len(t, received, 2)
	messageRepo.err = nil
	require.NoError(t, messages.ClearSessionMessages(ctx, session.ID))
	require.Len(t, received, 3)
	require.Equal(t, events.Session.MessageCleared.EventType, received[2].Type)
	require.Equal(t, data, received[2].Data)

	_, deleted, err := svc.deleteSessionBatch(ctx, session.TenantID, map[string][]string{session.UserID: {session.ID}})
	require.NoError(t, err)
	require.True(t, deleted[session.ID])
	require.Len(t, received, 4)
	require.Equal(t, events.Session.Deleted.EventType, received[3].Type)
	require.Equal(t, data, received[3].Data)
}
