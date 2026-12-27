package session

import (
	"context"
	"net/http"
	"testing"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type createOnceStub struct {
	interfaces.SessionService       // 不提供普通创建实现，避免测试漏掉错误降级。
	err                       error // 指定服务返回的防重错误，nil 表示成功。
}

func (s createOnceStub) CreateSessionOnce(_ context.Context, row *types.Session, key string) (*types.Session, error) {
	row.ID = key
	return row, s.err
}

func TestCreateSessionOnceHTTP(t *testing.T) {
	const body = `{"client_request_id":"a82bb63b-1dac-42ab-a185-17921c4a9c14"}`
	for status, serviceErr := range map[int]error{
		http.StatusCreated:    nil,
		http.StatusConflict:   apperrors.ErrSessionCreateConflict,
		http.StatusBadRequest: apperrors.ErrInvalidSessionCreateRequest,
		http.StatusNotFound:   apperrors.ErrSessionNotFound,
	} {
		h := handlerWithApprovedDirs()
		h.sessionService = createOnceStub{err: serviceErr}
		res := postSession(t, h, body)
		require.Equal(t, status, res.Code, res.Body.String())
		if status == http.StatusConflict {
			require.JSONEq(t, `{"code":"idempotency_conflict","request_id":""}`, res.Body.String())
		}
	}
}
