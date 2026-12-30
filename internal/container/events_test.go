package container

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/dig"

	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

type suggestionCleanupRepo struct {
	interfaces.MessageSuggestionRepository
	calls int
}

func (r *suggestionCleanupRepo) DeleteByMessageIDs(context.Context, uint64, string, []string) error {
	r.calls++
	return nil
}

func (r *suggestionCleanupRepo) DeleteBySessionIDs(context.Context, uint64, []string) error {
	r.calls++
	return nil
}

func TestContainerBindsEventSubscribersOnce(t *testing.T) {
	c := &appContainer{Container: dig.New()}
	repo := &suggestionCleanupRepo{}
	require.NoError(t, c.Provide(event.NewEventBus))
	require.NoError(t, c.Provide(event.NewEvents))
	require.NoError(t, c.Provide(func() interfaces.MessageSuggestionRepository { return repo }))
	require.NoError(t, c.Provide(func() interfaces.MessageService { return nil }))
	require.NoError(t, c.Provide(func() interfaces.ModelService { return nil }))
	require.NoError(t, c.Provide(func() interfaces.CustomAgentService { return nil }))
	require.NoError(t, c.Provide(service.NewMessageSuggestionService))
	// 只发布事件的模块也可注入同一目录。
	require.NoError(t, c.Provide(func(events event.Events) *event.Events { return &events }))
	require.NoError(t, c.bindEvents())
	require.NoError(t, c.bindEvents())
	batch := event.MessageDeletedData{TenantID: 1, SessionID: "s", MessageIDs: []string{"m"}}
	require.NoError(t, c.Invoke(func(events *event.Events) {
		data := event.SessionEventData{SessionScope: event.SessionScope{TenantID: 1, SessionID: "s"}}
		events.Session.MessageCleared.EmitAfterCommit(t.Context(), batch)
		events.Session.Deleted.EmitAfterCommit(t.Context(), []event.SessionEventData{data})
	}))
	require.Equal(t, 2, repo.calls)
	require.NoError(t, c.Invoke(func(_ interfaces.MessageSuggestionService, events event.Events) {
		events.Message.Deleted.EmitAfterCommit(t.Context(), batch)
	}))
	require.Equal(t, 3, repo.calls)
}
