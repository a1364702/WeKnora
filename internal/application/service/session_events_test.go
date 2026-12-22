package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/config"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

func observeSessions() (sessionEvents, *[]event.Event) {
	bus := event.NewEventBus()
	var events []event.Event
	record := func(_ context.Context, e event.Event) error {
		events = append(events, e)
		return nil
	}
	source := SessionResourceSource(legacySessions{})
	bus.On(source.Created, record)
	bus.On(source.Updated, record)
	bus.On(source.Deleted, record)
	return sessionEvents{bus: bus}, &events
}

type legacySessions struct{ interfaces.SessionRepository }

func (legacySessions) GetIMPlatform(_ context.Context, tenantID uint64, id string) (string, error) {
	if tenantID != 1 {
		return "", errors.New("unexpected tenant")
	}
	switch id {
	case "private":
		return "feishu", nil
	case "web":
		return "", nil
	default:
		return "", errors.New("lookup failed")
	}
}

func TestSessionResourceSource(t *testing.T) {
	source := SessionResourceSource(legacySessions{})
	for _, tc := range []struct {
		row       types.Session
		visible   bool
		lookupErr bool
	}{
		{row: types.Session{ID: "private"}},
		{row: types.Session{ID: "web"}, visible: true},
		{row: types.Session{ID: "unavailable"}, lookupErr: true},
		// 已标记来源的记录不应查询历史映射。
		{row: types.Session{ID: "current", OwnerAuthSource: types.AuthSourceWeb}, visible: true},
		{row: types.Session{ID: "im", OwnerAuthSource: types.AuthSourceIM}},
		{row: types.Session{ID: "embed", OwnerAuthSource: types.AuthSourceEmbed}},
		{row: types.Session{ID: "api", OwnerAuthSource: types.AuthSourceAPITenantKey}},
		{row: types.Session{ID: "assistant", OwnerAuthSource: types.AuthSourceWeb, Kind: types.SessionKindAssistant}},
		{row: types.Session{ID: "channel", OwnerAuthSource: types.AuthSourceWeb, IMPlatform: "feishu"}},
	} {
		t.Run(tc.row.ID, func(t *testing.T) {
			signals, events := observeSessions()
			tc.row.TenantID, tc.row.UserID, tc.row.Version = 1, "alice", 1
			signals.Created(t.Context(), &tc.row)
			require.Len(t, *events, 1)
			change, visible, err := source.Resolve(t.Context(), (*events)[0])
			require.Equal(t, tc.lookupErr, err != nil)
			require.Equal(t, tc.visible, visible)
			if visible {
				require.Equal(t, "session", change.Type)
				require.Equal(t, tc.row.ID, change.ID)
			}
		})
	}
}

func TestSessionEventsCommitVersions(t *testing.T) {
	svc, db, _ := newSessionServiceForForkDeleteTest(t)
	ctx := types.WithPrincipalAuthSource(
		types.WithPrincipal(
			testSessionScopeContext(1, "alice"),
			types.Principal{Type: types.PrincipalWebUser, ID: "alice"},
		),
		types.AuthSourceWeb,
	)
	signals, events := observeSessions()
	svc.events = signals
	signals.bus.On(event.EventSessionCreated, func(context.Context, event.Event) error {
		return errors.New("observer unavailable")
	})
	row, err := svc.CreateSession(ctx, &types.Session{TenantID: 1, UserID: "alice", Description: "original"})
	require.NoError(t, err)
	before := *row
	patch := types.SessionUpdate{
		ID:       row.ID,
		TenantID: 1,
		Title:    &types.Change[string]{New: "用户标题"},
	}
	updated, err := svc.UpdateSession(ctx, patch)
	require.NoError(t, err)
	require.Equal(t, "original", updated.Description)
	repeated, err := svc.UpdateSession(ctx, patch)
	require.NoError(t, err)
	require.Equal(t, updated.Version, repeated.Version)
	require.Equal(t, updated.UpdatedAt, repeated.UpdatedAt)
	require.Len(t, *events, 2)

	// 手动清空后，即使模型持有旧快照，迟到的自动标题也不能写入或发布。
	patch.Title = &types.Change[string]{Old: "用户标题", New: ""}
	_, err = svc.UpdateSession(ctx, patch)
	require.NoError(t, err)
	svc.cfg = &config.Config{Conversation: &config.ConversationConfig{}}
	svc.modelService = &titleGenerationModels{model: &titleGenerationModel{content: "自动命名"}}
	question := []types.Message{{Role: "user", Content: "第一问"}}
	title, err := svc.GenerateTitle(ctx, &before, question, "qa-model")
	require.NoError(t, err)
	require.Empty(t, title)
	for _, pinned := range []bool{true, true, false} {
		rows, err := svc.SetSessionPinned(ctx, row.ID, pinned)
		require.NoError(t, err)
		require.EqualValues(t, 1, rows)
	}
	require.NoError(t, svc.UpdateSessionLastRequestState(ctx, row.ID, &types.SessionLastRequestState{
		AgentID: "private",
	}))
	require.NoError(t, svc.DeleteSession(ctx, row.ID))
	require.ErrorIs(t, svc.DeleteSession(ctx, row.ID), apperrors.ErrSessionNotFound)
	versions := []int64{1, 2, 3, 0, 0, 0, 4}
	require.Len(t, *events, len(versions))
	for i, e := range *events {
		change := e.Data.(event.SessionChange)
		require.True(t, change.Web)
		require.Equal(t, row.ID, e.SessionID)
		require.Equal(t, versions[i], change.Version)
		require.Equal(t, "alice", change.OwnerID)
		require.EqualValues(t, 1, change.TenantID)
	}
	require.Equal(t, event.EventSessionCreated, (*events)[0].Type)
	require.Equal(t, []string{"updated_at"}, (*events)[5].Data.(event.SessionChange).Fields)
	require.Equal(t, event.EventSessionDeleted, (*events)[6].Type)
	var deleted types.Session
	require.NoError(t, db.Unscoped().First(&deleted, "id = ?", row.ID).Error)
	require.Empty(t, deleted.Title)
	require.EqualValues(t, 4, deleted.Version)

	other, err := svc.CreateSession(ctx, &types.Session{TenantID: 1, UserID: "alice"})
	require.NoError(t, err)
	title, err = svc.GenerateTitle(ctx, other, question, "qa-model")
	require.NoError(t, err)
	require.Equal(t, "自动命名", title)
	require.Len(t, *events, 9)
	require.EqualValues(t, 2, (*events)[8].Data.(event.SessionChange).Version)
	require.Equal(t, []string{"title", "updated_at"}, (*events)[8].Data.(event.SessionChange).Fields)
}

func TestUpdateSessionFieldConflicts(t *testing.T) {
	svc, db := newTestSessionService(t)
	ctx := testSessionScopeContext(1, "alice")
	signals, events := observeSessions()
	svc.events = signals
	row := &types.Session{TenantID: 1, UserID: "alice", Title: "标题", Description: "描述"}
	require.NoError(t, db.Create(row).Error)
	_, err := svc.SetSessionPinned(ctx, row.ID, true)
	require.NoError(t, err)
	require.NoError(t, svc.UpdateSessionLastRequestState(ctx, row.ID, &types.SessionLastRequestState{}))
	edit := types.SessionUpdate{
		TenantID: 1,
		ID:       row.ID,
		Title:    &types.Change[string]{Old: "标题", New: "新版"},
	}
	updated, err := svc.UpdateSession(ctx, edit)
	require.NoError(t, err)
	require.True(t, updated.IsPinned)
	require.Equal(t, row.Version+1, updated.Version)

	edit.Title = &types.Change[string]{Old: "标题", New: "我的草稿"}
	edit.Description = &types.Change[string]{Old: "描述", New: "新描述"}
	_, err = svc.UpdateSession(ctx, edit)
	var conflicts apperrors.FieldConflicts
	require.ErrorAs(t, err, &conflicts)
	require.Equal(t, apperrors.FieldConflicts{"title": {Current: "新版"}}, conflicts)
	require.Len(t, *events, 3)
	stored, err := svc.sessionRepo.Get(ctx, 1, "alice", row.ID)
	require.NoError(t, err)
	require.Equal(t, "描述", stored.Description)

	edit.Title = &types.Change[string]{Old: "标题", New: "新版"}
	updated, err = svc.UpdateSession(ctx, edit)
	require.NoError(t, err)
	require.Equal(t, "新描述", updated.Description)
	require.Equal(t, stored.Version+1, updated.Version)
	require.Len(t, *events, 4)
	require.Equal(t, []string{"description", "updated_at"}, (*events)[3].Data.(event.SessionChange).Fields)
}

func TestSessionEventsForkCommit(t *testing.T) {
	for _, shared := range []bool{false, true} {
		for _, fail := range []bool{false, true} {
			port := &fakeForkSandboxPort{workspace: &fakeWorkspaceFork{id: "sb-1"}}
			history := []*types.Message{userForkPoint()}
			svc, store, _ := newForkFixture(t, port, history)
			if shared {
				svc, store, _, _ = newSharedMachineFork(t, port, history)
			}
			store.source.OwnerAuthSource = types.AuthSourceWeb
			signals, events := observeSessions()
			svc.events = signals
			if fail {
				store.createErr = errors.New("commit failed")
			}
			result, err := svc.Fork(t.Context(), 1, "u1", "src", "u-msg-2", "")
			if fail {
				require.Error(t, err)
				require.Empty(t, *events)
				continue
			}
			require.NoError(t, err)
			require.Len(t, *events, 1)
			require.Equal(t, result.SessionID, (*events)[0].SessionID)
			require.Equal(t, event.EventSessionCreated, (*events)[0].Type)
		}
	}
}
