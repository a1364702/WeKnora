package event

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/types"
)

func TestSignalEmitStopsOnFirstError(t *testing.T) {
	bus := NewEventBus()
	events, err := NewEvents(bus)
	require.NoError(t, err)
	data := SessionEventData{SessionScope: SessionScope{SessionID: "s", TenantID: 1}}
	failure := errors.New("handler failed")
	var calls []int
	for i := range 3 {
		events.Session.Created.On(func(_ context.Context, got SessionEventData) error {
			require.Equal(t, data, got)
			calls = append(calls, i)
			if i == 1 {
				return failure
			}
			return nil
		})
	}

	require.ErrorIs(t, events.Session.Created.Emit(t.Context(), data), failure)
	require.Equal(t, []int{0, 1}, calls)
	require.ErrorContains(t, bus.Emit(t.Context(), Event{Type: "session.created", Data: "wrong"}), "数据类型错误")
}

func TestEmitAndWaitRecoversPanicAndWaitsForOtherHandlers(t *testing.T) {
	bus := NewEventBus()
	var completed bool
	bus.On(EventStop, func(context.Context, Event) error { panic("failed to stop") })
	bus.On(EventStop, func(context.Context, Event) error {
		completed = true
		return nil
	})

	err := bus.EmitAndWait(t.Context(), Event{Type: EventStop})
	require.ErrorContains(t, err, "failed to stop")
	require.True(t, completed)
}

func TestSignalAfterCommitIgnoresCancellationAndWaitsForSubscribers(t *testing.T) {
	events, err := NewEvents(NewEventBus())
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var received MessageDeletedData
	events.Message.Deleted.On(func(ctx context.Context, data MessageDeletedData) error {
		assert.NoError(t, ctx.Err())
		received = data
		return nil
	})
	events.Message.Deleted.On(func(context.Context, MessageDeletedData) error {
		return errors.New("cleanup failed")
	})

	data := MessageDeletedData{TenantID: 1, SessionID: "s", MessageIDs: []string{"m"}}
	events.Message.Deleted.EmitAfterCommit(ctx, data)
	require.Equal(t, data, received)
}

func TestChatPipelineForwardsToItsTurn(t *testing.T) {
	bus := NewEventBus()
	var received Event
	failure := errors.New("stream closed")
	bus.On(EventAgentFinalAnswer, func(_ context.Context, e Event) error {
		received = e
		return failure
	})
	data := AgentFinalAnswerData{Content: "answer", Done: true}
	err := bus.AsEventBusInterface().Emit(t.Context(), types.Event{
		ID: "answer-1", Type: types.EventType(EventAgentFinalAnswer), SessionID: "s", Data: data,
	})
	require.ErrorIs(t, err, failure)
	require.Equal(t, Event{ID: "answer-1", Type: EventAgentFinalAnswer, SessionID: "s", Data: data}, received)
}
