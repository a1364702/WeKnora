package service

import (
	"context"
	"strconv"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/event"
	sessionv1 "github.com/Tencent/WeKnora/internal/gen/weknora/session/v1"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type sessionEventMessageRepo struct {
	interfaces.MessageRepository          // 只模拟清空消息及关联知识查询。
	ids                          []string // 本次实际清空的消息，空列表表示没有命中。
	err                          error    // 模拟数据库提交失败，nil 表示成功。
}

type sessionSourceRepo struct {
	interfaces.SessionRepository     // 仅核实批次，不替代业务归属判断。
	lookups                      int // 统计来源查询轮次，不能随会话逐条增加。
}

func (r *sessionSourceRepo) GetIMSessionIDs(context.Context, uint64, []string) (map[string]bool, error) {
	r.lookups++
	return map[string]bool{"0": true}, nil
}

func TestSessionEventsGroupCommittedDeletesByOwner(t *testing.T) {
	events, err := event.NewEvents(event.NewEventBus())
	require.NoError(t, err)
	repo := &sessionSourceRepo{}
	svc := sessionService{events: events, sessionRepo: repo}
	var received [][]event.SessionEventData
	events.Session.Deleted.On(func(_ context.Context, batch []event.SessionEventData) error {
		received = append(received, batch)
		return nil
	})

	var rows []*types.Session
	for i := range 401 {
		rows = append(rows, &types.Session{
			ID: strconv.Itoa(i), TenantID: 7, UserID: "alice", OwnerAuthSource: types.AuthSourceWeb,
		})
	}
	rows = append(rows, &types.Session{ID: "other", TenantID: 7, UserID: "bob", OwnerAuthSource: types.AuthSourceWeb})
	svc.emitSessionsDeleted(t.Context(), rows)

	require.Len(t, received, 3)
	require.Equal(t, 3, repo.lookups)
	seen := make(map[string]bool)
	for _, batch := range received {
		require.LessOrEqual(t, len(batch), 400)
		for _, data := range batch {
			require.Equal(t, batch[0].OwnerID, data.OwnerID)
			require.Equal(t, data.SessionID != "0", data.Source == types.AuthSourceWeb)
			require.False(t, seen[data.SessionID])
			seen[data.SessionID] = true
		}
	}
	require.Len(t, seen, len(rows))
}

func (*sessionEventMessageRepo) GetKnowledgeIDsBySessionIDs(context.Context, []string) ([]string, error) {
	return nil, nil
}

func (r *sessionEventMessageRepo) DeleteMessagesBySessionID(context.Context, string) ([]string, []string, error) {
	return r.ids, nil, r.err
}

func TestSessionEventsPublishAfterSuccessfulWrites(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&types.Session{}, &testListSessionsIMChannelSession{}))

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
	ctx = types.WithPrincipalAuthSource(ctx, types.AuthSourceWeb)
	session, err := svc.CreateSession(ctx, &types.Session{TenantID: 1, UserID: "alice", Title: "Old title", Description: "Unchanged"})
	require.NoError(t, err)
	data := event.SessionEventData{
		SessionScope: event.SessionScope{
			SessionID: session.ID, TenantID: session.TenantID, OwnerID: "alice", Source: types.AuthSourceWeb,
		},
		Version: 1,
	}
	require.Len(t, received, 1)
	require.Equal(t, event.EventType("session.created"), received[0].Type)
	require.Equal(t, data, received[0].Data)

	update := types.SessionUpdate{
		ID: session.ID, TenantID: session.TenantID,
		Title:       &types.Change[string]{Old: "Old title", New: "New title"},
		Description: &types.Change[string]{Old: "Unchanged", New: "Unchanged"},
	}
	_, err = svc.UpdateSession(ctx, update)
	require.NoError(t, err)
	require.Len(t, received, 2)
	require.Equal(t, event.EventType("session.updated"), received[1].Type)
	data.Version = 2
	require.Equal(t, data, received[1].Data)
	_, err = svc.UpdateSession(ctx, update)
	require.NoError(t, err)
	require.Len(t, received, 2)

	messageRepo := &sessionEventMessageRepo{err: context.Canceled}
	messages := &messageService{sessionRepo: svc.sessionRepo, messageRepo: messageRepo, events: events}
	require.ErrorIs(t, messages.ClearSessionMessages(ctx, session.ID), context.Canceled)
	require.Len(t, received, 2)
	messageRepo.err = nil
	require.NoError(t, messages.ClearSessionMessages(ctx, session.ID))
	require.Len(t, received, 2)
	messageRepo.ids = []string{"m1", "m2"}
	require.NoError(t, messages.ClearSessionMessages(ctx, session.ID))
	require.Len(t, received, 3)
	require.Equal(t, event.EventType("session.message_cleared"), received[2].Type)
	require.Equal(t, event.MessageDeletedData{
		SessionID: session.ID, TenantID: session.TenantID, OwnerID: "alice", MessageIDs: messageRepo.ids,
	}, received[2].Data)

	_, err = svc.SetSessionPinned(ctx, session.ID, true)
	require.NoError(t, err)
	require.Len(t, received, 4)
	order := data
	order.OrderOnly = true
	require.Equal(t, order, received[3].Data)

	_, deleted, err := svc.deleteSessionBatch(ctx, session.TenantID, map[string][]string{session.UserID: {session.ID}})
	require.NoError(t, err)
	require.True(t, deleted[session.ID])
	require.Len(t, received, 5)
	require.Equal(t, event.EventType("session.deleted"), received[4].Type)
	data.Version = 3
	require.Equal(t, []event.SessionEventData{data}, received[4].Data)
}

func TestSessionEventWebScope(t *testing.T) {
	for name, row := range map[string]types.Session{
		"legacy":      {},
		"internal":    {OwnerAuthSource: types.AuthSourceInternal},
		"api":         {OwnerAuthSource: types.AuthSourceAPITenantKey},
		"embed":       {OwnerAuthSource: types.AuthSourceEmbed},
		"im":          {OwnerAuthSource: types.AuthSourceIM},
		"delegated":   {OwnerAuthSource: types.AuthSourceWeb, Kind: types.SessionKindAgentDelegated},
		"assistant":   {OwnerAuthSource: types.AuthSourceWeb, Kind: types.SessionKindAssistant},
		"maintenance": {OwnerAuthSource: types.AuthSourceWeb, Description: types.SkillMaintenanceSessionMarker},
		"embedMarker": {OwnerAuthSource: types.AuthSourceWeb, Description: types.EmbedSessionMarkerPrefix},
	} {
		row.ID, row.UserID, row.TenantID = name, "alice", 1
		data := sessionEventData(&row)
		require.NotEqual(t, types.SessionSourceWeb, data.Source, name)
		deliveries, err := (&syncService{}).sessionInfo(t.Context(), data)
		require.NoError(t, err, name)
		require.Empty(t, deliveries, name)
	}
}

func TestSessionEventRunStatus(t *testing.T) {
	svc := syncService{members: &collaborationMembers{active: true}}
	data := event.SessionRunEventData{
		SessionScope: event.SessionScope{
			SessionID: "s", TenantID: 1, OwnerID: "alice", Source: types.AuthSourceWeb,
		},
		AssistantMessageID: "assistant",
		Revision:           1,
	}

	for _, status := range []sessionv1.SessionRunStatus{sessionv1.SessionRunStatus_SESSION_RUN_STATUS_UNSPECIFIED, -1} {
		data.Status = status
		deliveries, err := svc.sessionRunStatusUpdate(t.Context(), data)
		require.Error(t, err)
		require.Empty(t, deliveries)
	}

	data.Status = sessionv1.SessionRunStatus_SESSION_RUN_STATUS_AWAITING_INPUT
	deliveries, err := svc.sessionRunStatusUpdate(t.Context(), data)
	require.NoError(t, err)
	require.Len(t, deliveries, 1)
	require.Equal(t, data.Status, deliveries[0].Message.(*sessionv1.SessionRunState).Status)
}

func TestActiveAssistantMessageID(t *testing.T) {
	web := func(tenantID uint64, userID string) context.Context {
		ctx := testSessionScopeContext(tenantID, userID)
		ctx = types.WithPrincipalAuthSource(ctx, types.AuthSourceWeb)
		ctx = types.WithPrincipal(ctx, types.Principal{Type: types.PrincipalWebUser, ID: userID})
		return types.WithCaller(ctx, types.Caller{TenantID: tenantID, UserID: userID})
	}
	ctx := web(1, "alice")
	row := &types.Session{ID: "s", UserID: "alice", TenantID: 1, OwnerAuthSource: types.AuthSourceWeb}
	events, err := event.NewEvents(event.NewEventBus())
	require.NoError(t, err)
	svc := &sessionService{events: events, sessionRepo: &sessionSourceRepo{}}
	start := func(ctx context.Context, session *types.Session, id string) func() {
		return svc.NotifyRunStatusChanged(ctx, session, event.SessionRunEventData{
			Status: sessionv1.SessionRunStatus_SESSION_RUN_STATUS_RUNNING, AssistantMessageID: id,
		})
	}
	for name, denied := range map[string]context.Context{
		"其他账号":   web(1, "bob"),
		"其他租户":   web(2, "alice"),
		"执行租户不符": types.WithExecutionTenant(ctx, 2),
		"身份不符":   types.WithPrincipal(ctx, types.Principal{Type: types.PrincipalWebUser, ID: "bob"}),
		"缺少认证":   testSessionScopeContext(1, "alice"),
		"代办":     types.WithPrincipal(ctx, types.Principal{Type: types.PrincipalWebUser, ID: "alice", ActingVia: "automation:1"}),
		"渠道":     types.WithPrincipalAuthSource(ctx, types.AuthSourceIM),
		"嵌入":     types.WithPrincipal(ctx, types.Principal{Type: types.PrincipalEmbedUser, ID: "alice"}),
		"密钥":     types.WithTenantAPIKeyScope(ctx, types.TenantAPIKeyScope{KeyID: 7}),
	} {
		t.Run(name, func(t *testing.T) {
			clear := start(ctx, row, "a")
			require.NotNil(t, clear)
			defer clear()
			require.Empty(t, svc.ActiveAssistantMessageID(denied, row.ID))
			require.Nil(t, start(denied, row, "b"))
			require.Equal(t, "a", svc.ActiveAssistantMessageID(ctx, row.ID))
		})
	}
	for _, session := range []types.Session{
		{ID: "s"}, {ID: "s", OwnerAuthSource: types.AuthSourceIM},
		{ID: "0", OwnerAuthSource: types.AuthSourceWeb}, // sessionSourceRepo 有历史 IM 映射。
		{ID: "s", OwnerAuthSource: types.AuthSourceWeb, Kind: types.SessionKindAssistant},
		{ID: "s", OwnerAuthSource: types.AuthSourceWeb, Description: types.SkillMaintenanceSessionMarker},
	} {
		session.TenantID, session.UserID = 1, "alice"
		require.Nil(t, start(ctx, &session, "a"))
	}

	// 收到开始通知后立即读最新页，标记必须已经可见。
	var observed string
	events.Session.RunStatusChanged.On(func(ctx context.Context, data event.SessionRunEventData) error {
		observed = svc.ActiveAssistantMessageID(ctx, data.SessionID)
		return nil
	})
	first := start(ctx, row, "a")
	require.Equal(t, "a", observed)
	require.Empty(t, svc.ActiveAssistantMessageID(ctx, "other"))
	require.Empty(t, (&sessionService{}).ActiveAssistantMessageID(ctx, row.ID))
	second := start(ctx, row, "b")
	first()
	require.Equal(t, "b", svc.ActiveAssistantMessageID(ctx, row.ID))
	resume := start(ctx, row, "b")
	second()
	require.Equal(t, "b", svc.ActiveAssistantMessageID(ctx, row.ID))
	resume()
	require.Empty(t, svc.ActiveAssistantMessageID(ctx, row.ID))
}

func TestSessionEventDeletedWithUnverifiedOrigin(t *testing.T) {
	svc, db := newTestSessionService(t)
	require.NoError(t, db.Migrator().DropTable(&testListSessionsIMChannelSession{}))
	pool, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { pool.Close() })
	svc.events, err = event.NewEvents(event.NewEventBus())
	require.NoError(t, err)
	var deleted []event.SessionEventData
	svc.events.Session.Deleted.On(func(_ context.Context, data []event.SessionEventData) error {
		deleted = append(deleted, data...)
		return nil
	})

	// 第一次缺少映射表，第二次存在 IM 历史映射。两种情况都须保留内部清理事件。
	for _, origin := range []string{"unavailable", "im"} {
		row := &types.Session{TenantID: 1, UserID: "alice", OwnerAuthSource: types.AuthSourceWeb}
		require.NoError(t, db.Create(row).Error)
		if origin == "im" {
			require.NoError(t, db.AutoMigrate(&testListSessionsIMChannelSession{}))
			require.NoError(t, db.Create(&testListSessionsIMChannelSession{SessionID: row.ID, Platform: "feishu"}).Error)
		}
		_, _, err := svc.deleteSessionBatch(t.Context(), 1, map[string][]string{"alice": {row.ID}})
		require.NoError(t, err)
	}
	require.Len(t, deleted, 2)
	for _, data := range deleted {
		require.Empty(t, data.Source, data.SessionID)
	}
}

func TestViewerCannotPinUnownedIMSession(t *testing.T) {
	svc, db := newTestSessionService(t)
	require.NoError(t, db.AutoMigrate(&testListSessionsIMChannelSession{}))
	row := &types.Session{TenantID: 1}
	require.NoError(t, db.Create(row).Error)
	require.NoError(t, db.Create(&testListSessionsIMChannelSession{SessionID: row.ID, Platform: "feishu"}).Error)
	count, err := svc.SetSessionPinned(testSessionScopeContext(1, "alice"), row.ID, true)
	require.NoError(t, err)
	require.Zero(t, count)
	require.NoError(t, db.First(row).Error)
	require.False(t, row.IsPinned)
}
