package session

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type committedDeleteStub struct {
	interfaces.SessionService // 仅模拟本次授权并提交的删除范围，不回显客户端传入的 ID。
}

func (committedDeleteStub) BatchDeleteSessions(context.Context, []string) ([]string, error) {
	return []string{"mine"}, nil
}

func (committedDeleteStub) DeleteAllSessions(context.Context) ([]string, error) {
	return nil, nil
}

func TestBatchDeleteSessionsReturnsOnlyCommittedIDs(t *testing.T) {
	h := Handler{sessionService: committedDeleteStub{}}
	r := gin.New()
	r.DELETE("/sessions/batch", h.BatchDeleteSessions)
	for body, want := range map[string]string{
		`{"ids":["mine","unavailable"]}`: `{"success":true,"message":"Sessions deleted successfully","deleted_ids":["mine"]}`,
		`{"delete_all":true}`:            `{"success":true,"message":"All sessions deleted successfully","deleted_ids":[]}`,
	} {
		req := httptest.NewRequest(http.MethodDelete, "/sessions/batch", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		require.Equal(t, http.StatusOK, w.Code)
		require.JSONEq(t, want, w.Body.String())
	}
}
