package interfaces

import (
	"context"

	"github.com/Tencent/WeKnora/internal/types"
)

// MessageSuggestionRepository persists generated suggestions and their
// product-analytics events. AcquireGeneration serializes duplicate requests
// from reconnecting clients with an expiring lease.
type MessageSuggestionRepository interface {
	GetByCacheKey(
		ctx context.Context,
		tenantID uint64,
		assistantMessageID string,
		placement string,
		configHash string,
		locale string,
	) (*types.MessageSuggestionSet, error)
	GetByID(ctx context.Context, tenantID uint64, sessionID string, id string) (*types.MessageSuggestionSet, error)
	AcquireGeneration(
		ctx context.Context,
		set *types.MessageSuggestionSet,
		regenerate bool,
	) (*types.MessageSuggestionSet, bool, error)
	// FinishGeneration 仅在当前租约仍持有时更新结果，不得重建已删除或覆盖已被接管的建议。
	FinishGeneration(ctx context.Context, set *types.MessageSuggestionSet) error
	CreateEvent(ctx context.Context, event *types.MessageSuggestionEvent) error
	// DeleteByMessageIDs 仅清理指定租户、会话中已删除消息的建议，空列表不操作。
	DeleteByMessageIDs(ctx context.Context, tenantID uint64, sessionID string, messageIDs []string) error
	// DeleteBySessionIDs 批量清理同一租户内已删除会话的建议，空列表不操作。
	DeleteBySessionIDs(ctx context.Context, tenantID uint64, sessionIDs []string) error
}

type MessageSuggestionService interface {
	EnsureFollowUps(
		ctx context.Context,
		sessionID string,
		assistantMessageID string,
		regenerate bool,
	) (*types.MessageSuggestionSet, error)
	GetFollowUps(
		ctx context.Context,
		sessionID string,
		assistantMessageID string,
	) (*types.MessageSuggestionSet, error)
	RecordEvent(
		ctx context.Context,
		sessionID string,
		setID string,
		questionID string,
		eventType string,
	) error
	ValidateAttribution(ctx context.Context, sessionID string, query string, attribution *types.SuggestionAttribution) error
}
