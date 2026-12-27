package errors

import "errors"

var (
	// ErrSessionCreateConflict 表示同一账号在同一租户重复使用创建请求号，但创建参数不同。
	ErrSessionCreateConflict = errors.New("session creation request parameters differ")
	// ErrInvalidSessionCreateRequest 拒绝无效请求号或不适用防重的调用方，不静默降级为重复写入。
	ErrInvalidSessionCreateRequest = errors.New("client_request_id requires a UUID and an owned ordinary web session")
	// ErrSessionNotFound session not found error
	ErrSessionNotFound = errors.New("session not found")
	// ErrSessionExpired session expired error
	ErrSessionExpired = errors.New("session expired")
	// ErrSessionLimitExceeded session limit exceeded error
	ErrSessionLimitExceeded = errors.New("session limit exceeded")
	// ErrInvalidSessionID invalid session ID error
	ErrInvalidSessionID = errors.New("invalid session id")
	// ErrInvalidTenantID invalid tenant ID error
	ErrInvalidTenantID = errors.New("invalid tenant id")
)
