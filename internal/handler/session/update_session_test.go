package session

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

type editSessionService struct {
	interfaces.SessionService
	update types.SessionUpdate
	err    error
}

func (s *editSessionService) GetSession(context.Context, string) (*types.Session, error) {
	return &types.Session{Title: "服务端标题", Description: "描述"}, nil
}

func (s *editSessionService) UpdateSession(_ context.Context, update types.SessionUpdate) (*types.Session, error) {
	s.update = update
	return &types.Session{ID: update.ID}, s.err
}

func TestUpdateSessionRequest(t *testing.T) {
	svc := &editSessionService{}
	h := &Handler{sessionService: svc}
	r := gin.New()
	r.Use(middleware.ErrorHandler(), func(c *gin.Context) {
		c.Set(types.TenantIDContextKey.String(), uint64(7))
	})
	r.PUT("/sessions/:id", h.UpdateSession)
	put := func(body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/sessions/abc", strings.NewReader(body)))
		return w
	}
	for _, invalid := range []string{`{}`, `{"title":{"new":"a"}}`, `{"description":{"old":"a","new":null}}`} {
		require.Equal(t, http.StatusBadRequest, put(invalid).Code)
	}
	require.Empty(t, svc.update)
	w := put(`{"title":{"old":"原值","new":""},"id":"wrong","tenant_id":9}`)
	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, types.SessionUpdate{
		ID:       "abc",
		TenantID: 7,
		Title:    &types.Change[string]{Old: "原值", New: ""},
	}, svc.update)

	w = put(`{"title":"改名","description":""}`)
	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, &types.Change[string]{Old: "服务端标题", New: "改名"}, svc.update.Title)
	require.Equal(t, &types.Change[string]{Old: "描述", New: ""}, svc.update.Description)

	svc.err = apperrors.FieldConflicts{"title": {Current: "其他设备的标题"}}
	w = put(`{"title":{"old":"原值","new":"我的草稿"}}`)
	require.Equal(t, http.StatusConflict, w.Code)
	require.Contains(t, w.Body.String(), `"details":{"conflicts":{"title":{"current":"其他设备的标题"}}}`)
}
